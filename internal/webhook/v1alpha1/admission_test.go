package v1alpha1

import (
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

var _ = Describe("Admission", func() {
	const (
		operatorNamespace = "mongo-provisioning-system"
		appNamespace      = "payments"
	)

	BeforeEach(func() {
		ensureNamespace(operatorNamespace)
		ensureNamespace(appNamespace)
		secret := &corev1.Secret{}
		secret.Name = "db1-admin"
		secret.Namespace = operatorNamespace
		secret.Data = map[string][]byte{"username": []byte("root"), "password": []byte("secret")}
		expectCreate(secret)

		cluster := &mongov1alpha1.MongoCluster{}
		cluster.Name = "db1"
		cluster.Namespace = operatorNamespace
		cluster.Spec.CredentialsSecret.Name = "db1-admin"
		cluster.Spec.Members = []mongov1alpha1.MongoMember{{Name: "only", Host: "mongo.internal"}}
		expectCreate(cluster)

		tenant := &mongov1alpha1.MongoTenant{}
		tenant.Name = "payments"
		tenant.Namespace = operatorNamespace
		tenant.Spec.Namespaces = []string{appNamespace}
		tenant.Spec.Access = []mongov1alpha1.TenantAccess{{
			Cluster:   "db1",
			Databases: mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
			Users:     mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
			Roles:     []mongov1alpha1.BuiltInRole{mongov1alpha1.RoleReadWrite},
		}}
		expectCreate(tenant)
	})

	It("rejects a reserved database name", func() {
		database := &mongov1alpha1.MongoDatabase{}
		database.Name = "admin-db"
		database.Namespace = appNamespace
		database.Spec.ClusterRef.Name = "db1"
		database.Spec.Name = "admin"
		Expect(k8sClient.Create(ctx, database)).NotTo(Succeed())
	})

	It("rejects password rotation without a username suffix", func() {
		user := admittedUser("no-suffix")
		user.Spec.Password.RotateEvery = "48h"
		Expect(k8sClient.Create(ctx, user)).NotTo(Succeed())
	})

	It("admits a user that omits password without a username suffix", func() {
		// CRD CEL must guard has(self.password.*) so omitting password is not "no such key".
		Eventually(func() error {
			return k8sClient.Create(ctx, admittedUser(fmt.Sprintf("no-password-%d", time.Now().UnixNano())))
		}, 15*time.Second, time.Second).Should(Succeed())
	})

	It("admits a user that rotates through a username suffix", func() {
		Eventually(func() error {
			user := admittedUser(fmt.Sprintf("with-suffix-%d", time.Now().UnixNano()))
			user.Spec.UsernameSuffix = &mongov1alpha1.UsernameSuffix{Length: 4}
			user.Spec.Password.Retention = "5m"
			return k8sClient.Create(ctx, user)
		}, 15*time.Second, time.Second).Should(Succeed())
	})

	It("rejects a database outside the tenant patterns", func() {
		database := &mongov1alpha1.MongoDatabase{}
		database.Name = "shop-app"
		database.Namespace = appNamespace
		database.Spec.ClusterRef.Name = "db1"
		database.Spec.Name = "shop_app"
		Expect(k8sClient.Create(ctx, database)).NotTo(Succeed())
	})

	It("rejects a user role outside the tenant allowlist", func() {
		user := admittedUser(fmt.Sprintf("bad-role-%d", time.Now().UnixNano()))
		user.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleDBOwner}}
		Expect(k8sClient.Create(ctx, user)).NotTo(Succeed())
	})

	It("rejects a user from a namespace that is not in the tenant", func() {
		ensureNamespace("shop")
		user := admittedUser(fmt.Sprintf("foreign-%d", time.Now().UnixNano()))
		user.Namespace = "shop"
		Expect(k8sClient.Create(ctx, user)).NotTo(Succeed())
	})

	It("allows SameNamespace without a tenant and does not open the operator cluster", func() {
		localSecret := &corev1.Secret{}
		localSecret.Name = "local-admin"
		localSecret.Namespace = appNamespace
		localSecret.Data = map[string][]byte{"username": []byte("root"), "password": []byte("secret")}
		expectCreate(localSecret)

		localCluster := &mongov1alpha1.MongoCluster{}
		localCluster.Name = "local-db"
		localCluster.Namespace = appNamespace
		localCluster.Spec.CredentialsSecret.Name = "local-admin"
		localCluster.Spec.Members = []mongov1alpha1.MongoMember{{Name: "only", Host: "mongo.local"}}
		expectCreate(localCluster)

		database := &mongov1alpha1.MongoDatabase{}
		database.Name = fmt.Sprintf("local-db-%d", time.Now().UnixNano())
		database.Namespace = appNamespace
		database.Spec.ClusterRef = mongov1alpha1.ClusterRef{Name: "local-db", NamespaceFrom: mongov1alpha1.NamespaceFromSame}
		database.Spec.Name = "local_app"
		Expect(k8sClient.Create(ctx, database)).To(Succeed())

		missing := &mongov1alpha1.MongoDatabase{}
		missing.Name = fmt.Sprintf("missing-local-%d", time.Now().UnixNano())
		missing.Namespace = appNamespace
		missing.Spec.ClusterRef = mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame}
		missing.Spec.Name = "local_missing"
		Expect(k8sClient.Create(ctx, missing)).NotTo(Succeed())

		shared := &mongov1alpha1.MongoDatabase{}
		shared.Name = fmt.Sprintf("shared-ref-%d", time.Now().UnixNano())
		shared.Namespace = appNamespace
		shared.Spec.ClusterRef = mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromOperator}
		shared.Spec.Name = "payments_shared"
		Expect(k8sClient.Create(ctx, shared)).To(Succeed())
	})
})

func admittedUser(name string) *mongov1alpha1.MongoUser {
	user := &mongov1alpha1.MongoUser{}
	user.Name = name
	user.Namespace = "payments"
	user.Spec.ClusterRef.Name = "db1"
	user.Spec.Username = "payments_app"
	user.Spec.Secret.Name = "app"
	user.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleReadWrite}}
	return user
}

func ensureNamespace(name string) {
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	err := k8sClient.Create(ctx, namespace)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		Expect(err).NotTo(HaveOccurred())
	}
}

func expectCreate(obj client.Object) {
	err := k8sClient.Create(ctx, obj)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		Expect(err).NotTo(HaveOccurred())
	}
}
