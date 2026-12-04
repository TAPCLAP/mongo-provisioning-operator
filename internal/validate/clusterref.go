package validate

import (
	"fmt"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

// ClusterBinding is the MongoCluster a database or user reads.
type ClusterBinding struct {
	Name          string
	Namespace     string
	SameNamespace bool
}

// ResolveCluster returns the cluster name and namespace for one object.
// SameNamespace looks only in the object namespace. There is no fallback.
func ResolveCluster(objectNamespace, operatorNamespace string, ref mongov1alpha1.ClusterRef) (ClusterBinding, error) {
	if ref.Name == "" {
		return ClusterBinding{}, fmt.Errorf("clusterRef.name is required")
	}
	switch namespaceFrom(ref) {
	case mongov1alpha1.NamespaceFromOperator:
		return ClusterBinding{Name: ref.Name, Namespace: operatorNamespace}, nil
	case mongov1alpha1.NamespaceFromSame:
		if objectNamespace == "" {
			return ClusterBinding{}, fmt.Errorf("object namespace is required for SameNamespace")
		}
		return ClusterBinding{Name: ref.Name, Namespace: objectNamespace, SameNamespace: true}, nil
	default:
		return ClusterBinding{}, fmt.Errorf("unsupported namespaceFrom %q", ref.NamespaceFrom)
	}
}

// CountsTowardQuota reports whether the object consumes a MongoTenant quota.
func CountsTowardQuota(ref mongov1alpha1.ClusterRef) bool {
	return namespaceFrom(ref) != mongov1alpha1.NamespaceFromSame
}

func namespaceFrom(ref mongov1alpha1.ClusterRef) mongov1alpha1.NamespaceFrom {
	if ref.NamespaceFrom == "" {
		return mongov1alpha1.NamespaceFromOperator
	}
	return ref.NamespaceFrom
}
