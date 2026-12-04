package validate

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

const (
	testOperatorNamespace = "mongo-provisioning-system"
	testPaymentsNamespace = "payments"
)

func TestClusterCredentialKeys(t *testing.T) {
	cluster := &mongov1alpha1.MongoCluster{Spec: mongov1alpha1.MongoClusterSpec{
		CredentialsSecret: mongov1alpha1.AdminSecretRef{Name: "admin", UsernameKey: "user", PasswordKey: "pass"},
		Members:           []mongov1alpha1.MongoMember{{Name: "a", Host: "a"}},
	}}
	if err := Cluster(cluster); err != nil {
		t.Fatal(err)
	}
	cluster.Spec.CredentialsSecret.PasswordKey = "user"
	if err := Cluster(cluster); err == nil {
		t.Fatal("identical credential keys were accepted")
	}
	cluster.Spec.CredentialsSecret.PasswordKey = "pass"
	cluster.Spec.CredentialsSecret.UsernameKey = "bad key"
	if err := Cluster(cluster); err == nil {
		t.Fatal("usernameKey with a space was accepted")
	}
}

func TestClusterAttributes(t *testing.T) {
	ok := baseCluster()
	ok.Spec.Members[0].Attributes = map[string]string{"publicHost": "db.example.com"}
	if err := Cluster(ok); err != nil {
		t.Fatal(err)
	}
	badKey := baseCluster()
	badKey.Spec.Members[0].Attributes = map[string]string{"public-host": "db.example.com"}
	if err := Cluster(badKey); err == nil {
		t.Fatal("invalid attribute key was accepted")
	}
	tooLong := baseCluster()
	tooLong.Spec.Members[0].Attributes = map[string]string{"publicHost": strings.Repeat("a", 254)}
	if err := Cluster(tooLong); err == nil {
		t.Fatal("oversized attribute value was accepted")
	}
}

func TestNamesRolesAndTLS(t *testing.T) {
	if !DatabaseDenied("Admin") || !DatabaseDenied("local") || DatabaseDenied("payments_app") {
		t.Fatal("system database check failed")
	}
	if RoleAllowed("root") || RoleAllowed("readAnyDatabase") || !RoleAllowed(mongov1alpha1.RoleReadWrite) {
		t.Fatal("role allowlist check failed")
	}
	insecure := true
	allow := true
	if err := SecretTLS(&mongov1alpha1.SecretTLS{Insecure: &insecure, AllowInvalidCertificates: &allow}); err == nil {
		t.Fatal("insecure combined with allowInvalid was accepted")
	}
	if err := Cluster(&mongov1alpha1.MongoCluster{Spec: mongov1alpha1.MongoClusterSpec{
		CredentialsSecret: mongov1alpha1.AdminSecretRef{Name: "admin"},
		Members: []mongov1alpha1.MongoMember{
			{Name: "a", Host: "a"},
			{Name: "b", Host: "b"},
		},
	}}); err == nil {
		t.Fatal("standalone with two members was accepted")
	}
}

func TestUserRotationRequiresSuffix(t *testing.T) {
	c := testClient(t)
	user := testUser()
	user.Spec.Password.RotateEvery = "48h"
	if err := User(context.Background(), c, testOperatorNamespace, user, nil, true); err == nil {
		t.Fatal("rotation without usernameSuffix was accepted")
	}
	user.Spec.Password.RotateEvery = ""
	user.Spec.Password.Generation = 2
	if err := User(context.Background(), c, testOperatorNamespace, user, nil, true); err == nil {
		t.Fatal("generation bump without usernameSuffix was accepted")
	}
}

func TestUserWithSuffixIsAllowed(t *testing.T) {
	c := testClient(t)
	user := testUser()
	user.Spec.UsernameSuffix = &mongov1alpha1.UsernameSuffix{Length: 4}
	user.Spec.Password.Retention = "5m"
	user.Spec.Password.RotateEvery = "48h"
	if err := User(context.Background(), c, testOperatorNamespace, user, nil, true); err != nil {
		t.Fatal(err)
	}
}

func TestDatabaseReservedName(t *testing.T) {
	c := testClient(t)
	database := &mongov1alpha1.MongoDatabase{Spec: mongov1alpha1.MongoDatabaseSpec{
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
		Name:       "admin",
	}}
	database.Namespace = testPaymentsNamespace
	if err := Database(context.Background(), c, testOperatorNamespace, database, true); err == nil {
		t.Fatal("admin database was accepted")
	}
}

func TestResolveCluster(t *testing.T) {
	op := testOperatorNamespace
	binding, err := ResolveCluster(testPaymentsNamespace, op, mongov1alpha1.ClusterRef{Name: "db1"})
	if err != nil || binding.Namespace != op || binding.SameNamespace || binding.Name != "db1" {
		t.Fatalf("default namespaceFrom %#v err %v", binding, err)
	}
	binding, err = ResolveCluster(testPaymentsNamespace, op, mongov1alpha1.ClusterRef{Name: "app", NamespaceFrom: mongov1alpha1.NamespaceFromSame})
	if err != nil || binding.Namespace != testPaymentsNamespace || !binding.SameNamespace || binding.Name != "app" {
		t.Fatalf("SameNamespace %#v err %v", binding, err)
	}
	if _, err := ResolveCluster(testPaymentsNamespace, op, mongov1alpha1.ClusterRef{}); err == nil {
		t.Fatal("empty name was accepted")
	}
	if !CountsTowardQuota(mongov1alpha1.ClusterRef{Name: "db1"}) {
		t.Fatal("OperatorNamespace should count toward quota")
	}
	if CountsTowardQuota(mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame}) {
		t.Fatal("SameNamespace should not count toward quota")
	}
}

func TestTenantPatternBoundary(t *testing.T) {
	c := testClient(t)

	okDB := &mongov1alpha1.MongoDatabase{}
	okDB.Name = "payments-app"
	okDB.Namespace = testPaymentsNamespace
	okDB.Spec.ClusterRef.Name = "db1"
	okDB.Spec.Name = "payments_app"
	if err := Database(context.Background(), c, testOperatorNamespace, okDB, true); err != nil {
		t.Fatal(err)
	}

	wrongPrefix := okDB.DeepCopy()
	wrongPrefix.Spec.Name = "shop_app"
	if err := Database(context.Background(), c, testOperatorNamespace, wrongPrefix, true); err == nil {
		t.Fatal("database outside tenant patterns was accepted")
	}

	foreignNS := okDB.DeepCopy()
	foreignNS.Namespace = "shop"
	if err := Database(context.Background(), c, testOperatorNamespace, foreignNS, true); err == nil {
		t.Fatal("foreign namespace was accepted without a tenant grant")
	}

	user := testUser()
	if err := User(context.Background(), c, testOperatorNamespace, user, nil, true); err != nil {
		t.Fatal(err)
	}

	badUser := user.DeepCopy()
	badUser.Spec.Username = "shop_app"
	if err := User(context.Background(), c, testOperatorNamespace, badUser, nil, true); err == nil {
		t.Fatal("user outside tenant patterns was accepted")
	}

	forbiddenRole := user.DeepCopy()
	forbiddenRole.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleDBOwner}}
	if err := User(context.Background(), c, testOperatorNamespace, forbiddenRole, nil, true); err == nil {
		t.Fatal("role outside tenant allowlist was accepted")
	}

	roleOnOtherDB := user.DeepCopy()
	roleOnOtherDB.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "shop_app", Role: mongov1alpha1.RoleReadWrite}}
	if err := User(context.Background(), c, testOperatorNamespace, roleOnOtherDB, nil, true); err == nil {
		t.Fatal("role on a database outside tenant patterns was accepted")
	}
}

func TestTenantRegexPatterns(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := mongov1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cluster := baseCluster()
	tenant := baseTenant()
	tenant.Spec.Access[0].Databases = mongov1alpha1.PatternRule{Type: mongov1alpha1.PatternRegex, Patterns: []string{`payments_[a-z]+`}}
	tenant.Spec.Access[0].Users = mongov1alpha1.PatternRule{Type: mongov1alpha1.PatternRegex, Patterns: []string{`payments_[a-z]+`}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cluster, tenant).Build()

	ok := &mongov1alpha1.MongoDatabase{}
	ok.Namespace = testPaymentsNamespace
	ok.Name = "payments-app"
	ok.Spec.ClusterRef.Name = "db1"
	ok.Spec.Name = "payments_app"
	if err := Database(context.Background(), c, testOperatorNamespace, ok, true); err != nil {
		t.Fatal(err)
	}
	bad := ok.DeepCopy()
	bad.Spec.Name = "payments_app1"
	if err := Database(context.Background(), c, testOperatorNamespace, bad, true); err == nil {
		t.Fatal("regex pattern allowed a non-matching name")
	}
}

func TestClusterRefTenantBoundary(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := mongov1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := testOperatorNamespace
	operatorCluster := baseCluster()
	localCluster := baseCluster()
	localCluster.Namespace = testPaymentsNamespace
	userTenant := baseTenant()
	userTenant.Namespace = testPaymentsNamespace
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(operatorCluster, localCluster, userTenant).Build()

	shared := &mongov1alpha1.MongoDatabase{}
	shared.Name = "payments-main"
	shared.Namespace = testPaymentsNamespace
	shared.Spec.ClusterRef = mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromOperator}
	shared.Spec.Name = "payments_main"
	if err := Database(context.Background(), cl, op, shared, true); err == nil {
		t.Fatal("OperatorNamespace was allowed without a tenant in the operator namespace")
	}

	local := shared.DeepCopy()
	local.Spec.ClusterRef = mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame}
	if err := Database(context.Background(), cl, op, local, true); err != nil {
		t.Fatal(err)
	}
	missingLocal := local.DeepCopy()
	missingLocal.Namespace = "shop"
	if err := Database(context.Background(), cl, op, missingLocal, true); err == nil || !strings.Contains(err.Error(), "shop/db1") {
		t.Fatalf("SameNamespace opened another namespace: %v", err)
	}
	system := local.DeepCopy()
	system.Spec.Name = "admin"
	if err := Database(context.Background(), cl, op, system, true); err == nil {
		t.Fatal("SameNamespace allowed the admin database")
	}

	localUser := &mongov1alpha1.MongoUser{}
	localUser.Name = "app"
	localUser.Namespace = testPaymentsNamespace
	localUser.Spec.Username = "payments_app"
	localUser.Spec.ClusterRef = mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame}
	localUser.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "payments_main", Role: "root"}}
	localUser.Spec.Secret.Name = "payments-app"
	if err := User(context.Background(), cl, op, localUser, nil, true); err == nil {
		t.Fatal("SameNamespace allowed a forbidden role")
	}
	localUser.Spec.Roles[0].Role = mongov1alpha1.RoleReadWrite
	if err := User(context.Background(), cl, op, localUser, nil, true); err != nil {
		t.Fatal(err)
	}

	operatorTenant := baseTenant()
	withTenant := fake.NewClientBuilder().WithScheme(scheme).WithObjects(operatorCluster, localCluster, userTenant, operatorTenant).Build()
	operatorUser := localUser.DeepCopy()
	operatorUser.Spec.ClusterRef = mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromOperator}
	if err := User(context.Background(), withTenant, op, operatorUser, nil, true); err != nil {
		t.Fatal(err)
	}
}

func TestSameNamespaceSkipsTenantQuota(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := mongov1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	op := testOperatorNamespace
	tenant := baseTenant()
	limit := int32(1)
	tenant.Spec.Quotas = &mongov1alpha1.TenantQuotas{MaxDatabases: &limit, MaxUsers: &limit}
	operatorCluster := baseCluster()
	localCluster := baseCluster()
	localCluster.Namespace = testPaymentsNamespace
	localDB := &mongov1alpha1.MongoDatabase{ObjectMeta: metav1.ObjectMeta{Name: "local-db", Namespace: testPaymentsNamespace}, Spec: mongov1alpha1.MongoDatabaseSpec{
		Name: "payments_local", ClusterRef: mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame},
	}}
	localUser := &mongov1alpha1.MongoUser{ObjectMeta: metav1.ObjectMeta{Name: "local-user", Namespace: testPaymentsNamespace}, Spec: mongov1alpha1.MongoUserSpec{
		Username: "payments_local", ClusterRef: mongov1alpha1.ClusterRef{Name: "db1", NamespaceFrom: mongov1alpha1.NamespaceFromSame},
		Secret:   mongov1alpha1.SecretTemplate{Name: "local"},
		Roles:    []mongov1alpha1.RoleSpec{{Database: "payments_local", Role: mongov1alpha1.RoleReadWrite}},
	}}
	onlyLocal := fake.NewClientBuilder().WithScheme(scheme).WithObjects(operatorCluster, localCluster, tenant, localDB, localUser).Build()
	shared := &mongov1alpha1.MongoDatabase{ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: testPaymentsNamespace}, Spec: mongov1alpha1.MongoDatabaseSpec{
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"}, Name: "payments_shared",
	}}
	if err := Database(context.Background(), onlyLocal, op, shared, true); err != nil {
		t.Fatal(err)
	}
	sharedUser := &mongov1alpha1.MongoUser{ObjectMeta: metav1.ObjectMeta{Name: "shared-user", Namespace: testPaymentsNamespace}, Spec: mongov1alpha1.MongoUserSpec{
		ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"}, Username: "payments_app",
		Roles:  []mongov1alpha1.RoleSpec{{Database: "payments_main", Role: mongov1alpha1.RoleReadWrite}},
		Secret: mongov1alpha1.SecretTemplate{Name: "payments-app"},
	}}
	if err := User(context.Background(), onlyLocal, op, sharedUser, nil, true); err != nil {
		t.Fatal(err)
	}

	existingDB := shared.DeepCopy()
	existingDB.Name = "existing-db"
	existingUser := sharedUser.DeepCopy()
	existingUser.Name = "existing-user"
	atQuota := fake.NewClientBuilder().WithScheme(scheme).WithObjects(operatorCluster, localCluster, tenant, existingDB, existingUser, localDB, localUser).Build()
	second := shared.DeepCopy()
	second.Name = "second-db"
	second.Spec.Name = "payments_second"
	if err := Database(context.Background(), atQuota, op, second, true); err == nil {
		t.Fatal("quota was not enforced for OperatorNamespace databases")
	}
	secondUser := sharedUser.DeepCopy()
	secondUser.Name = "second-user"
	secondUser.Spec.Username = "payments_second"
	if err := User(context.Background(), atQuota, op, secondUser, nil, true); err == nil {
		t.Fatal("quota was not enforced for OperatorNamespace users")
	}
}

func TestMatchGlobAndRegex(t *testing.T) {
	ok, err := Match(mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}}, "payments_app")
	if err != nil || !ok {
		t.Fatalf("glob match failed: %v %v", ok, err)
	}
	ok, err = Match(mongov1alpha1.PatternRule{Type: mongov1alpha1.PatternRegex, Patterns: []string{`^payments_[a-z]+$`}}, "payments_app")
	if err != nil || !ok {
		t.Fatalf("regex match failed: %v %v", ok, err)
	}
	ok, err = Match(mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}}, "shop_app")
	if err != nil || ok {
		t.Fatalf("glob should not match: %v %v", ok, err)
	}
}

func testClient(t *testing.T) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := mongov1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(baseCluster(), baseTenant()).Build()
}

func baseCluster() *mongov1alpha1.MongoCluster {
	cluster := &mongov1alpha1.MongoCluster{}
	cluster.Name = "db1"
	cluster.Namespace = testOperatorNamespace
	cluster.Spec.CredentialsSecret.Name = "admin"
	cluster.Spec.Members = []mongov1alpha1.MongoMember{{Name: "only", Host: "mongo.internal"}}
	return cluster
}

func baseTenant() *mongov1alpha1.MongoTenant {
	tenant := &mongov1alpha1.MongoTenant{}
	tenant.Name = "payments"
	tenant.Namespace = testOperatorNamespace
	tenant.Spec.Namespaces = []string{testPaymentsNamespace}
	tenant.Spec.Access = []mongov1alpha1.TenantAccess{{
		Cluster:   "db1",
		Databases: mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
		Users:     mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
		Roles:     []mongov1alpha1.BuiltInRole{mongov1alpha1.RoleReadWrite},
	}}
	return tenant
}

func testUser() *mongov1alpha1.MongoUser {
	user := &mongov1alpha1.MongoUser{}
	user.Name = "app"
	user.Namespace = testPaymentsNamespace
	user.Spec.ClusterRef.Name = "db1"
	user.Spec.Username = "payments_app"
	user.Spec.Secret.Name = "app"
	user.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleReadWrite}}
	return user
}
