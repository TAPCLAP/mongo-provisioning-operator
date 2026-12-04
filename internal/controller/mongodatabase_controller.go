package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/metrics"
	db "github.com/tapclap/mongo-provisioning-operator/internal/mongo"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

// MongoDatabaseReconciler reconciles a MongoDatabase object.
type MongoDatabaseReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	Recorder          events.EventRecorder
	APIReader         client.Reader
	Opener            db.Opener
	OperatorNamespace string
}

// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongodatabases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongodatabases/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongodatabases/finalizers,verbs=update
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongoclusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongotenants,verbs=get;list;watch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongousers,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile creates a database on the primary and never drops it.
func (r *MongoDatabaseReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	var database mongov1alpha1.MongoDatabase
	if err := r.Get(ctx, req.NamespacedName, &database); err != nil {
		return ctrl.Result{}, ignoreNotFound(err)
	}
	if !database.DeletionTimestamp.IsZero() {
		r.event(&database, corev1.EventTypeNormal, "DatabaseRetained", "MongoDB database was retained and was not dropped")
		return ctrl.Result{}, nil
	}
	original := database.DeepCopy()
	if err := validate.Database(ctx, r.Client, r.OperatorNamespace, &database, false); err != nil {
		log.Error(err, "Database is not authorized")
		metrics.ReconcileErrors.WithLabelValues("mongodatabase").Inc()
		setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionAuthorized, metav1.ConditionFalse, "Denied", err.Error())
		setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "Denied", err.Error())
		return r.finish(ctx, original, &database)
	}
	setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionAuthorized, metav1.ConditionTrue, "Allowed", authorizedMessage(sameNamespace(database.Namespace, r.OperatorNamespace, database.Spec.ClusterRef), "database"))
	target, err := r.access().resolve(ctx, database.Namespace, database.Spec.ClusterRef)
	if err != nil {
		return r.fail(ctx, original, &database, err)
	}
	conn, err := r.access().openPrimary(ctx, target)
	if err != nil {
		return r.fail(ctx, original, &database, err)
	}
	err = conn.EnsureDatabase(ctx, database.Spec.Name)
	_ = conn.Close(ctx)
	database.Status.AppliedOn = nil
	database.Status.Members = clusterEndpoints(target.Cluster)
	database.Status.MemberNames = memberNameList(database.Status.Members)
	database.Status.Primary = primaryEndpoint(target.Primary)
	if err != nil {
		return r.fail(ctx, original, &database, err)
	}
	database.Status.AppliedOn = []string{target.Primary.Name}
	setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionDegraded, metav1.ConditionFalse, "Applied", "database exists on the primary")
	setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionApplied, metav1.ConditionTrue, "Applied", "database exists on the primary")
	setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionReady, metav1.ConditionTrue, "Applied", "database exists on the primary")
	return r.finish(ctx, original, &database)
}

func (r *MongoDatabaseReconciler) fail(ctx context.Context, original, database *mongov1alpha1.MongoDatabase, err error) (ctrl.Result, error) {
	logf.FromContext(ctx).Error(err, "Failed to ensure database")
	metrics.ReconcileErrors.WithLabelValues("mongodatabase").Inc()
	setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionDegraded, metav1.ConditionTrue, "ApplyFailed", err.Error())
	setCondition(&database.Status.Conditions, database.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "ApplyFailed", err.Error())
	return r.finish(ctx, original, database)
}

func (r *MongoDatabaseReconciler) finish(ctx context.Context, original, database *mongov1alpha1.MongoDatabase) (ctrl.Result, error) {
	if equality.Semantic.DeepEqual(original.Status, database.Status) {
		return ctrl.Result{RequeueAfter: requeueObject}, nil
	}
	if err := updateStatus(ctx, r.Client, database); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: requeueObject}, nil
}

func (r *MongoDatabaseReconciler) access() clusterAccess {
	return clusterAccess{Client: r.Client, APIReader: r.APIReader, Opener: r.Opener, OperatorNamespace: r.OperatorNamespace}
}

func (r *MongoDatabaseReconciler) event(obj runtime.Object, eventType, reason, message string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(obj, nil, eventType, reason, reason, "%s", message)
	}
}

// SetupWithManager sets up the controller with the Manager.
func (r *MongoDatabaseReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&mongov1alpha1.MongoDatabase{}).
		Watches(&mongov1alpha1.MongoCluster{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
			return mapByCluster(ctx, r.Client, r.OperatorNamespace, obj, true)
		})).
		Watches(&mongov1alpha1.MongoTenant{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
			return mapByTenant(ctx, r.Client, obj, true)
		})).
		Watches(&mongov1alpha1.MongoDatabase{}, handler.Funcs{
			DeleteFunc: func(_ context.Context, e event.TypedDeleteEvent[client.Object], _ workqueue.TypedRateLimitingInterface[reconcile.Request]) {
				if database, ok := e.Object.(*mongov1alpha1.MongoDatabase); ok {
					r.event(database, corev1.EventTypeNormal, "DatabaseRetained", "MongoDB database was retained and was not dropped")
				}
			},
		}).
		Named("mongodatabase").
		Complete(r)
}
