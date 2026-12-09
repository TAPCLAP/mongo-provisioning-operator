package controller

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/metrics"
	db "github.com/tapclap/mongo-provisioning-operator/internal/mongo"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

// MongoClusterReconciler reconciles a MongoCluster object.
type MongoClusterReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	APIReader         client.Reader
	Opener            db.Opener
	OperatorNamespace string
}

// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongoclusters,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongoclusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongoclusters/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

// Reconcile probes members and publishes the selected primary.
func (r *MongoClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	var cluster mongov1alpha1.MongoCluster
	if err := r.Get(ctx, req.NamespacedName, &cluster); err != nil {
		return ctrl.Result{}, ignoreNotFound(err)
	}
	original := cluster.DeepCopy()
	if err := validate.Cluster(&cluster); err != nil {
		setCondition(&cluster.Status.Conditions, cluster.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "Invalid", err.Error())
		return r.finish(ctx, original, &cluster)
	}
	access := r.access()
	auth, err := readSession(ctx, access.reader(), &cluster)
	if err != nil {
		log.Error(err, "Failed to read cluster credentials")
		metrics.ReconcileErrors.WithLabelValues("mongocluster").Inc()
		setCondition(&cluster.Status.Conditions, cluster.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "AdminSecret", err.Error())
		return r.finish(ctx, original, &cluster)
	}
	probes := map[string]db.Probe{}
	for _, member := range cluster.Spec.Members {
		probes[member.Name] = probeMember(ctx, access.opener(), member, auth)
	}
	selection := db.Select(&cluster, probes)
	r.writeStatus(&cluster, selection)
	return r.finish(ctx, original, &cluster)
}

func probeMember(ctx context.Context, opener db.Opener, member mongov1alpha1.MongoMember, auth db.Session) db.Probe {
	conn, err := opener.Open(ctx, member, auth)
	if err != nil {
		return db.Probe{Message: err.Error()}
	}
	defer func() { _ = conn.Close(ctx) }()
	probe, err := conn.Probe(ctx)
	if err != nil && probe.Message == "" {
		probe.Message = err.Error()
	}
	return probe
}

func (r *MongoClusterReconciler) access() clusterAccess {
	return clusterAccess{
		Client:            r.Client,
		APIReader:         r.APIReader,
		Opener:            r.Opener,
		OperatorNamespace: r.OperatorNamespace,
	}
}

func (r *MongoClusterReconciler) writeStatus(cluster *mongov1alpha1.MongoCluster, selection db.Selection) {
	cluster.Status.Members = db.MemberStatus(cluster, selection)
	cluster.Status.MemberNames = clusterMemberNameList(cluster.Status.Members)
	unreachable := 0
	for _, member := range cluster.Status.Members {
		if !member.Reachable {
			unreachable++
		}
	}
	metrics.UnreachableMembers.WithLabelValues(cluster.Name).Set(float64(unreachable))
	if selection.Mongos {
		cluster.Status.Primary = nil
		clearPrimaryProblems(&cluster.Status.Conditions, cluster.Generation)
		setCondition(&cluster.Status.Conditions, cluster.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "Mongos", "mongos is not supported")
		return
	}
	if selection.Primary == nil {
		cluster.Status.Primary = nil
		cond := mongov1alpha1.ConditionNoPrimary
		reason := "NoPrimary"
		if selection.SplitBrain {
			cond = mongov1alpha1.ConditionSplitBrain
			reason = "SplitBrain"
		}
		setCondition(&cluster.Status.Conditions, cluster.Generation, cond, metav1.ConditionTrue, reason, "primary was not selected")
		other := mongov1alpha1.ConditionSplitBrain
		if selection.SplitBrain {
			other = mongov1alpha1.ConditionNoPrimary
		}
		setCondition(&cluster.Status.Conditions, cluster.Generation, other, metav1.ConditionFalse, reason, "primary was not selected")
		setCondition(&cluster.Status.Conditions, cluster.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, reason, "primary was not selected")
		return
	}
	primary := selection.Primary
	cluster.Status.Primary = &mongov1alpha1.PrimaryStatus{
		Name: primary.Name,
		Host: primary.Host,
		Port: primary.AddressPort(),
	}
	clearPrimaryProblems(&cluster.Status.Conditions, cluster.Generation)
	message := fmt.Sprintf("primary %s selected", primary.Name)
	setCondition(&cluster.Status.Conditions, cluster.Generation, mongov1alpha1.ConditionReady, metav1.ConditionTrue, "PrimarySelected", message)
}

func clearPrimaryProblems(conditions *[]metav1.Condition, generation int64) {
	for _, cond := range []string{mongov1alpha1.ConditionNoPrimary, mongov1alpha1.ConditionSplitBrain} {
		setCondition(conditions, generation, cond, metav1.ConditionFalse, "PrimarySelected", "a single primary is selected")
	}
}

func (r *MongoClusterReconciler) finish(ctx context.Context, original, cluster *mongov1alpha1.MongoCluster) (ctrl.Result, error) {
	if equality.Semantic.DeepEqual(original.Status, cluster.Status) {
		return ctrl.Result{RequeueAfter: requeueCluster}, nil
	}
	if err := updateStatus(ctx, r.Client, cluster); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: requeueCluster}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *MongoClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&mongov1alpha1.MongoCluster{}).
		Named("mongocluster").
		Complete(r)
}
