package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	// ReconcileErrors counts failed reconciles by controller.
	ReconcileErrors = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "mongo_provisioning_reconcile_errors_total",
		Help: "Number of reconcile errors.",
	}, []string{"controller"})

	// UnreachableMembers is the latest number of members that failed a probe.
	UnreachableMembers = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "mongo_provisioning_unreachable_members",
		Help: "Members that failed the last probe.",
	}, []string{"cluster"})

	// TenantObjects is the number of databases or users in a tenant namespace.
	TenantObjects = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "mongo_provisioning_tenant_objects",
		Help: "Databases and users visible to a tenant.",
	}, []string{"tenant", "namespace", "kind"})

	// RetainedAccounts is the number of users that still keep a previous account.
	RetainedAccounts = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "mongo_provisioning_retained_accounts",
		Help: "Users whose previous account has not been dropped yet.",
	})
)

func init() {
	metrics.Registry.MustRegister(ReconcileErrors, UnreachableMembers, TenantObjects, RetainedAccounts)
}
