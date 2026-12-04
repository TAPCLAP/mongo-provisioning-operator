package controller

import (
	"context"
	"sort"
	"time"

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

// MongoTenantReconciler reconciles a MongoTenant object.
type MongoTenantReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	APIReader         client.Reader
	Opener            db.Opener
	OperatorNamespace string
}

// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongotenants,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongotenants/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongotenants/finalizers,verbs=update
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongoclusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongodatabases,verbs=get;list;watch
// +kubebuilder:rbac:groups=mongo-provisioning.tapclap.com,resources=mongousers,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

// Reconcile lists databases that match the tenant and have no MongoDatabase.
// It never drops them.
func (r *MongoTenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var tenant mongov1alpha1.MongoTenant
	if err := r.Get(ctx, req.NamespacedName, &tenant); err != nil {
		return ctrl.Result{}, ignoreNotFound(err)
	}
	if tenant.Namespace != r.OperatorNamespace {
		return ctrl.Result{}, nil
	}
	original := tenant.DeepCopy()
	if err := validate.Tenant(&tenant); err != nil {
		setCondition(&tenant.Status.Conditions, tenant.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "Invalid", err.Error())
		return r.finish(ctx, original, &tenant, requeueObject)
	}
	orphans, err := r.orphans(ctx, &tenant)
	if err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list orphan databases")
		metrics.ReconcileErrors.WithLabelValues("mongotenant").Inc()
		setCondition(&tenant.Status.Conditions, tenant.Generation, mongov1alpha1.ConditionDegraded, metav1.ConditionTrue, "ListFailed", err.Error())
		setCondition(&tenant.Status.Conditions, tenant.Generation, mongov1alpha1.ConditionReady, metav1.ConditionFalse, "ListFailed", err.Error())
		return r.finish(ctx, original, &tenant, requeueObject)
	}
	sort.Strings(orphans)
	tenant.Status.OrphanDatabases = orphans
	r.recordCounts(ctx, &tenant)
	setCondition(&tenant.Status.Conditions, tenant.Generation, mongov1alpha1.ConditionDegraded, metav1.ConditionFalse, "Listed", "orphan report refreshed")
	setCondition(&tenant.Status.Conditions, tenant.Generation, mongov1alpha1.ConditionReady, metav1.ConditionTrue, "Listed", "orphan report refreshed")
	return r.finish(ctx, original, &tenant, 5*requeueObject)
}

func (r *MongoTenantReconciler) orphans(ctx context.Context, tenant *mongov1alpha1.MongoTenant) ([]string, error) {
	seen := map[string]struct{}{}
	var orphans []string
	for _, entry := range tenant.Spec.Access {
		names, err := r.databases(ctx, entry.Cluster)
		if err != nil {
			return nil, err
		}
		managed, err := r.managed(ctx, tenant, entry.Cluster)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if validate.DatabaseDenied(name) {
				continue
			}
			ok, err := validate.Match(entry.Databases, name)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if _, exists := managed[name]; exists {
				continue
			}
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			orphans = append(orphans, name)
		}
	}
	return orphans, nil
}

func (r *MongoTenantReconciler) databases(ctx context.Context, clusterName string) ([]string, error) {
	target, err := r.access().resolve(ctx, r.OperatorNamespace, mongov1alpha1.ClusterRef{Name: clusterName})
	if err != nil {
		return nil, err
	}
	conn, err := r.access().openPrimary(ctx, target)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close(ctx) }()
	return conn.ListDatabases(ctx)
}

func (r *MongoTenantReconciler) managed(ctx context.Context, tenant *mongov1alpha1.MongoTenant, clusterName string) (map[string]struct{}, error) {
	managed := map[string]struct{}{}
	for _, namespace := range tenant.Spec.Namespaces {
		var list mongov1alpha1.MongoDatabaseList
		if err := r.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		for i := range list.Items {
			item := &list.Items[i]
			binding, err := validate.ResolveCluster(item.Namespace, r.OperatorNamespace, item.Spec.ClusterRef)
			if err != nil || binding.SameNamespace || binding.Name != clusterName {
				continue
			}
			managed[item.Spec.Name] = struct{}{}
		}
	}
	return managed, nil
}

func (r *MongoTenantReconciler) recordCounts(ctx context.Context, tenant *mongov1alpha1.MongoTenant) {
	for _, namespace := range tenant.Spec.Namespaces {
		var databases mongov1alpha1.MongoDatabaseList
		if err := r.List(ctx, &databases, client.InNamespace(namespace)); err == nil {
			count := 0
			for i := range databases.Items {
				if validate.CountsTowardQuota(databases.Items[i].Spec.ClusterRef) {
					count++
				}
			}
			metrics.TenantObjects.WithLabelValues(tenant.Name, namespace, "database").Set(float64(count))
		}
		var users mongov1alpha1.MongoUserList
		if err := r.List(ctx, &users, client.InNamespace(namespace)); err == nil {
			count := 0
			for i := range users.Items {
				if validate.CountsTowardQuota(users.Items[i].Spec.ClusterRef) {
					count++
				}
			}
			metrics.TenantObjects.WithLabelValues(tenant.Name, namespace, "user").Set(float64(count))
		}
	}
}

func (r *MongoTenantReconciler) finish(ctx context.Context, original, tenant *mongov1alpha1.MongoTenant, after time.Duration) (ctrl.Result, error) {
	if equality.Semantic.DeepEqual(original.Status, tenant.Status) {
		return ctrl.Result{RequeueAfter: after}, nil
	}
	if err := updateStatus(ctx, r.Client, tenant); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: after}, nil
}

func (r *MongoTenantReconciler) access() clusterAccess {
	return clusterAccess{Client: r.Client, APIReader: r.APIReader, Opener: r.Opener, OperatorNamespace: r.OperatorNamespace}
}

// SetupWithManager sets up the controller with the Manager.
func (r *MongoTenantReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&mongov1alpha1.MongoTenant{}).
		Named("mongotenant").
		Complete(r)
}
