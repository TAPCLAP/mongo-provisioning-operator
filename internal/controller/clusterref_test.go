package controller

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

func TestMapByClusterKeepsNamespacesApart(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := mongov1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := "mongo-provisioning-system"
	localCluster := &mongov1alpha1.MongoCluster{ObjectMeta: metav1.ObjectMeta{Name: "db1", Namespace: "payments"}}
	sharedCluster := &mongov1alpha1.MongoCluster{ObjectMeta: metav1.ObjectMeta{Name: "db1", Namespace: op}}
	same := &mongov1alpha1.MongoDatabase{ObjectMeta: metav1.ObjectMeta{Name: "local", Namespace: "payments"}, Spec: mongov1alpha1.MongoDatabaseSpec{
		Name:       "payments_local",
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame},
	}}
	shared := &mongov1alpha1.MongoDatabase{ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: "payments"}, Spec: mongov1alpha1.MongoDatabaseSpec{
		Name:       "payments_shared",
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
	}}
	otherNamespace := &mongov1alpha1.MongoDatabase{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "shop"}, Spec: mongov1alpha1.MongoDatabaseSpec{
		Name:       "shop_main",
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame},
	}}
	defaultRef := &mongov1alpha1.MongoUser{ObjectMeta: metav1.ObjectMeta{Name: "default-ref", Namespace: "payments"}, Spec: mongov1alpha1.MongoUserSpec{
		Username:   "payments_app",
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
	}}
	localUser := &mongov1alpha1.MongoUser{ObjectMeta: metav1.ObjectMeta{Name: "local-user", Namespace: "payments"}, Spec: mongov1alpha1.MongoUserSpec{
		Username:   "payments_local",
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame},
	}}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(same, shared, otherNamespace, defaultRef, localUser).Build()

	if got := requestNames(mapByCluster(context.Background(), cl, op, localCluster, true)); !sameNames(got, []string{"payments/local"}) {
		t.Fatalf("local cluster databases %#v", got)
	}
	if got := requestNames(mapByCluster(context.Background(), cl, op, sharedCluster, true)); !sameNames(got, []string{"payments/shared"}) {
		t.Fatalf("operator cluster databases %#v", got)
	}
	if got := requestNames(mapByCluster(context.Background(), cl, op, localCluster, false)); !sameNames(got, []string{"payments/local-user"}) {
		t.Fatalf("local cluster users %#v", got)
	}
	if got := requestNames(mapByCluster(context.Background(), cl, op, sharedCluster, false)); !sameNames(got, []string{"payments/default-ref"}) {
		t.Fatalf("operator cluster users %#v", got)
	}
}

func requestNames(requests []reconcile.Request) map[string]struct{} {
	out := make(map[string]struct{}, len(requests))
	for _, request := range requests {
		out[request.Namespace+"/"+request.Name] = struct{}{}
	}
	return out
}

func sameNames(got map[string]struct{}, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for _, name := range want {
		if _, ok := got[name]; !ok {
			return false
		}
	}
	return true
}
