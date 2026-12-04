package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/metrics"
	db "github.com/tapclap/mongo-provisioning-operator/internal/mongo"
	"github.com/tapclap/mongo-provisioning-operator/internal/password"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

// MongoUserReconciler reconciles a MongoUser object.
type MongoUserReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	Recorder          events.EventRecorder
	APIReader         client.Reader
	Opener            db.Opener
	OperatorNamespace string
	Now               func() time.Time
}

// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongousers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongousers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongousers/finalizers,verbs=update
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongoclusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongotenants,verbs=get;list;watch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongodatabases,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile creates the admin account on the primary and publishes its Secret.
func (r *MongoUserReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var user mongov1alpha1.MongoUser
	if err := r.Get(ctx, req.NamespacedName, &user); err != nil {
		return ctrl.Result{}, ignoreNotFound(err)
	}
	if !user.DeletionTimestamp.IsZero() {
		return r.finalize(ctx, &user)
	}
	if !controllerutil.ContainsFinalizer(&user, mongov1alpha1.UserFinalizer) {
		controllerutil.AddFinalizer(&user, mongov1alpha1.UserFinalizer)
		if err := r.Update(ctx, &user); err != nil {
			return ctrl.Result{}, err
		}
	}
	return r.reconcile(ctx, &user)
}

func (r *MongoUserReconciler) reconcile(ctx context.Context, user *mongov1alpha1.MongoUser) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	original := user.DeepCopy()
	if err := validate.User(ctx, r.Client, r.OperatorNamespace, user, nil, false); err != nil {
		log.Error(err, "User is not authorized")
		metrics.ReconcileErrors.WithLabelValues("mongouser").Inc()
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionAuthorized, metav1.ConditionFalse, "Denied", err.Error())
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "Denied", err.Error())
		return r.finish(ctx, original, user, requeueObject)
	}
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionAuthorized, metav1.ConditionTrue, "Allowed", authorizedMessage(sameNamespace(user.Namespace, r.OperatorNamespace, user.Spec.ClusterRef), "user"))
	target, err := r.access().resolve(ctx, user.Namespace, user.Spec.ClusterRef)
	if err != nil {
		return r.fail(ctx, original, user, err)
	}
	secret, err := r.readAppSecret(ctx, user)
	if err != nil {
		return r.fail(ctx, original, user, err)
	}
	suffix, err := suffixLength(user)
	if err != nil {
		return r.fail(ctx, original, user, err)
	}
	retention, rotateEvery, err := passwordWindow(user, suffix > 0)
	if err != nil {
		return r.fail(ctx, original, user, err)
	}
	plan, err := password.Plan(password.Input{
		Now:              r.now(),
		Suffix:           suffix > 0,
		SpecGeneration:   user.Spec.Password.Generation,
		StatusGeneration: user.Status.Password.Generation,
		Retention:        retention,
		RotateEvery:      rotateEvery,
		RotatedAt:        timePtr(user.Status.Password.RotatedAt),
		RetainedUntil:    secretRetained(secret, user),
		SecretPassword:   secret.password,
		SecretPrevious:   secret.previous,
		AppliedHash:      user.Status.Password.Hash,
		StatusUsername:   user.Status.Username,
		PendingUsername:  secret.pendingUsername,
	})
	if err != nil {
		return r.fail(ctx, original, user, err)
	}
	if plan.SecretMissing || plan.SecretDrift {
		reason := "SecretMissing"
		message := "application Secret has no password for the existing account"
		cond := mongov1alpha1.ConditionSecretMissing
		if plan.SecretDrift {
			reason = "SecretDrift"
			message = "application Secret password does not match the account and was not changed"
			cond = mongov1alpha1.ConditionSecretSynced
		}
		setCondition(&user.Status.Conditions, user.Generation, cond, metav1.ConditionFalse, reason, message)
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, reason, message)
		return r.finish(ctx, original, user, requeueObject)
	}
	conn, err := r.access().openPrimary(ctx, target)
	if err != nil {
		return r.fail(ctx, original, user, err)
	}
	defer func() { _ = conn.Close(ctx) }()

	username, previous, pending, result, done, err := r.applyAccountPlan(ctx, original, user, target, conn, secret, &plan, suffix)
	if done {
		return result, err
	}
	if err := r.syncRoles(ctx, conn, username, previous, user.Spec.Roles); err != nil {
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionRolesDrift, metav1.ConditionTrue, "RolesDrift", err.Error())
		return r.fail(ctx, original, user, err)
	}
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionRolesDrift, metav1.ConditionFalse, "RolesMatched", "roles match")
	rendered, err := renderSecret(user, target, plan, username, previousName(previous, plan))
	if err != nil {
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionSecretSynced, metav1.ConditionFalse, "TemplateFailed", err.Error())
		return r.fail(ctx, original, user, err)
	}
	if err := r.writeAppSecret(ctx, user, rendered, plan.Hash, pending, plan.RetainedUntil); err != nil {
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionSecretSynced, metav1.ConditionFalse, "SecretFailed", err.Error())
		return r.fail(ctx, original, user, err)
	}
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionSecretSynced, metav1.ConditionTrue, "SecretSynced", "application Secret updated")
	user.Status.Username = username
	user.Status.PreviousUsername = previousName(previous, plan)
	user.Status.AppliedOn = []string{target.Primary.Name}
	user.Status.Members = clusterEndpoints(target.Cluster)
	user.Status.MemberNames = memberNameList(user.Status.Members)
	user.Status.Primary = primaryEndpoint(target.Primary)
	user.Status.Password.Generation = plan.Generation
	user.Status.Password.Hash = plan.Hash
	user.Status.Password.RotatedAt = metaTime(plan.RotatedAt)
	user.Status.Password.RetainedUntil = metaTime(plan.RetainedUntil)
	if user.Status.PreviousUsername != "" {
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionRotationInProgress, metav1.ConditionTrue, "Retained", "previous account is still accepted")
	} else {
		setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionRotationInProgress, metav1.ConditionFalse, "Current", "only the current account is accepted")
	}
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionDegraded, metav1.ConditionFalse, "Applied", "account exists on the primary")
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionApplied, metav1.ConditionTrue, "Applied", "account exists on the primary")
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionReady, metav1.ConditionTrue, "Applied", "account exists on the primary")
	r.countRetained(ctx)
	return r.finish(ctx, original, user, r.requeueAfter(user, plan))
}

func (r *MongoUserReconciler) applyAccountPlan(
	ctx context.Context,
	original, user *mongov1alpha1.MongoUser,
	target resolved,
	conn db.Client,
	secret appSecret,
	plan *password.Output,
	suffix int,
) (username, previous, pending string, result ctrl.Result, done bool, err error) {
	username = user.Status.Username
	previous = user.Status.PreviousUsername
	switch {
	case secret.pendingUsername != "" && secret.pendingUsername != user.Status.Username:
		username = secret.pendingUsername
		previous = user.Status.Username
		pending = username
		if err = r.ensureUser(ctx, conn, username, plan.Password, user); err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
	case plan.Create && user.Status.Username == "" && !plan.Rotate:
		username, err = nextAccountName(accountPrefix(user), suffix)
		if err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
		if err = r.ensureUser(ctx, conn, username, plan.Password, user); err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
	case plan.Rotate:
		if plan.DropPrevious && previous != "" {
			if err = conn.DropUser(ctx, previous); err != nil {
				result, err = r.fail(ctx, original, user, err)
				return username, previous, pending, result, true, err
			}
		}
		username, err = nextAccountName(accountPrefix(user), suffix, user.Status.Username, user.Status.PreviousUsername)
		if err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
		previous = user.Status.Username
		pending = username
		var rendered map[string]string
		rendered, err = renderSecret(user, target, *plan, username, previousName(previous, *plan))
		if err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
		if err = r.writeAppSecret(ctx, user, rendered, plan.Hash, pending, plan.RetainedUntil); err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
		if err = r.ensureUser(ctx, conn, username, plan.Password, user); err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
	case plan.DropPrevious && previous != "":
		if err = conn.DropUser(ctx, previous); err != nil {
			result, err = r.fail(ctx, original, user, err)
			return username, previous, pending, result, true, err
		}
		previous = ""
		plan.PreviousPassword = ""
	default:
		if username == "" {
			result, err = r.fail(ctx, original, user, fmt.Errorf("account name is empty"))
			return username, previous, pending, result, true, err
		}
	}
	return username, previous, pending, ctrl.Result{}, false, nil
}

func previousName(previous string, plan password.Output) string {
	if plan.PreviousPassword == "" {
		return ""
	}
	return previous
}

func (r *MongoUserReconciler) ensureUser(ctx context.Context, conn db.Client, name, pwd string, user *mongov1alpha1.MongoUser) error {
	mechanism := user.Spec.AuthMechanism
	if mechanism == "" {
		mechanism = mongov1alpha1.AuthSCRAMSHA256
	}
	return conn.CreateUser(ctx, db.Account{Name: name, Password: pwd, Mechanism: mechanism, Roles: user.Spec.Roles})
}

func (r *MongoUserReconciler) syncRoles(ctx context.Context, conn db.Client, current, previous string, roles []mongov1alpha1.RoleSpec) error {
	for _, name := range []string{current, previous} {
		if name == "" {
			continue
		}
		exists, got, err := conn.UserRoles(ctx, name)
		if err != nil {
			return err
		}
		if !exists || db.SameRoles(got, roles) {
			continue
		}
		if err := conn.UpdateRoles(ctx, name, roles); err != nil {
			return err
		}
	}
	return nil
}

func (r *MongoUserReconciler) finalize(ctx context.Context, user *mongov1alpha1.MongoUser) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(user, mongov1alpha1.UserFinalizer) {
		return ctrl.Result{}, nil
	}
	if err := r.dropAccounts(ctx, user); err != nil {
		if apierrors.IsNotFound(err) {
			r.event(user, corev1.EventTypeWarning, "ClusterGone", "MongoCluster was not found, accounts were not dropped")
		} else {
			return ctrl.Result{}, err
		}
	}
	if err := r.deleteAppSecret(ctx, user); err != nil {
		return ctrl.Result{}, err
	}
	controllerutil.RemoveFinalizer(user, mongov1alpha1.UserFinalizer)
	return ctrl.Result{}, r.Update(ctx, user)
}

func (r *MongoUserReconciler) dropAccounts(ctx context.Context, user *mongov1alpha1.MongoUser) error {
	target, err := r.access().resolve(ctx, user.Namespace, user.Spec.ClusterRef)
	if err != nil {
		return err
	}
	conn, err := r.access().openPrimary(ctx, target)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	for _, name := range []string{user.Status.Username, user.Status.PreviousUsername} {
		if name == "" {
			continue
		}
		if err := conn.DropUser(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

func (r *MongoUserReconciler) fail(ctx context.Context, original, user *mongov1alpha1.MongoUser, err error) (ctrl.Result, error) {
	logf.FromContext(ctx).Error(err, "Failed to ensure user")
	metrics.ReconcileErrors.WithLabelValues("mongouser").Inc()
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionDegraded, metav1.ConditionTrue, "ApplyFailed", err.Error())
	setCondition(&user.Status.Conditions, user.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "ApplyFailed", err.Error())
	return r.finish(ctx, original, user, requeueObject)
}

func (r *MongoUserReconciler) finish(ctx context.Context, original, user *mongov1alpha1.MongoUser, after time.Duration) (ctrl.Result, error) {
	if equality.Semantic.DeepEqual(original.Status, user.Status) {
		return ctrl.Result{RequeueAfter: after}, nil
	}
	if err := updateStatus(ctx, r.Client, user); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: after}, nil
}

func (r *MongoUserReconciler) requeueAfter(user *mongov1alpha1.MongoUser, plan password.Output) time.Duration {
	after := requeueObject
	now := r.now()
	if !plan.RetainedUntil.IsZero() {
		if d := plan.RetainedUntil.Sub(now); d > 0 && d < after {
			after = d
		}
	}
	if user.Spec.UsernameSuffix != nil && user.Spec.Password.RotateEvery != "" && !plan.RotatedAt.IsZero() {
		every, err := validate.ParseRotateEvery(user.Spec.Password.RotateEvery, time.Hour)
		if err == nil && every > 0 {
			if d := plan.RotatedAt.Add(every).Sub(now); d > 0 && d < after {
				after = d
			}
		}
	}
	if after < time.Second {
		after = time.Second
	}
	return after
}

func (r *MongoUserReconciler) countRetained(ctx context.Context) {
	var list mongov1alpha1.MongoUserList
	if err := r.List(ctx, &list); err != nil {
		return
	}
	count := 0
	for i := range list.Items {
		if list.Items[i].Status.PreviousUsername != "" {
			count++
		}
	}
	metrics.RetainedAccounts.Set(float64(count))
}

func (r *MongoUserReconciler) event(obj runtime.Object, eventType, reason, message string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(obj, nil, eventType, reason, reason, "%s", message)
	}
}

func (r *MongoUserReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *MongoUserReconciler) access() clusterAccess {
	return clusterAccess{Client: r.Client, APIReader: r.APIReader, Opener: r.Opener, OperatorNamespace: r.OperatorNamespace}
}

func passwordWindow(user *mongov1alpha1.MongoUser, suffix bool) (time.Duration, time.Duration, error) {
	if !suffix {
		return 0, 0, nil
	}
	retention, err := validate.ParseRetention(user.Spec.Password.Retention)
	if err != nil {
		return 0, 0, err
	}
	every, err := validate.ParseRotateEvery(user.Spec.Password.RotateEvery, retention)
	if err != nil {
		return 0, 0, err
	}
	return retention, every, nil
}

func secretRetained(secret appSecret, user *mongov1alpha1.MongoUser) time.Time {
	if !secret.retainedUntil.IsZero() {
		return secret.retainedUntil
	}
	return timePtr(user.Status.Password.RetainedUntil)
}

func timePtr(value *metav1.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return value.Time
}

func metaTime(value time.Time) *metav1.Time {
	if value.IsZero() {
		return nil
	}
	t := metav1.NewTime(value)
	return &t
}

// SetupWithManager sets up the controller with the Manager.
func (r *MongoUserReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&mongov1alpha1.MongoUser{}).
		Watches(&mongov1alpha1.MongoCluster{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
			return mapByCluster(ctx, r.Client, r.OperatorNamespace, obj, false)
		})).
		Watches(&mongov1alpha1.MongoTenant{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
			return mapByTenant(ctx, r.Client, obj, false)
		})).
		Named("mongouser").
		Complete(r)
}
