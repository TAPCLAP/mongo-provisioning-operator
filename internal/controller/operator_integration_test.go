//go:build integration

package controller

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	db "github.com/tapclap/mongo-provisioning-operator/internal/mongo"
	"github.com/tapclap/mongo-provisioning-operator/internal/mongotest"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

func TestOperatorMongoSecretsAndTenancy(t *testing.T) {
	logf.SetLogger(zap.New(zap.UseDevMode(true)))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	k8s := startEnvtest(t)
	server := mongotest.StartStandalone(t, ctx)
	const operatorNS = "mongo-provisioning-system"
	ensureNamespaceT(t, ctx, k8s, operatorNS)
	ensureNamespaceT(t, ctx, k8s, "payments")
	ensureNamespaceT(t, ctx, k8s, "shop")

	if err := k8s.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "db1-admin", Namespace: operatorNS},
		Data: map[string][]byte{
			"username": []byte(mongotest.AdminUser),
			"password": []byte(mongotest.AdminPassword),
		},
	}); err != nil {
		t.Fatal(err)
	}
	member := server.Member
	member.Attributes = map[string]string{"publicHost": "db.example.com"}
	if err := k8s.Create(ctx, &mongov1alpha1.MongoCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "db1", Namespace: operatorNS},
		Spec: mongov1alpha1.MongoClusterSpec{
			Members:           []mongov1alpha1.MongoMember{member},
			CredentialsSecret: mongov1alpha1.AdminSecretRef{Name: "db1-admin"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	limit := int32(1)
	if err := k8s.Create(ctx, &mongov1alpha1.MongoTenant{
		ObjectMeta: metav1.ObjectMeta{Name: "payments", Namespace: operatorNS},
		Spec: mongov1alpha1.MongoTenantSpec{
			Namespaces: []string{"payments"},
			Quotas:     &mongov1alpha1.TenantQuotas{MaxDatabases: &limit, MaxUsers: &limit},
			Access: []mongov1alpha1.TenantAccess{{
				Cluster:   "db1",
				Databases: mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
				Users:     mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
				Roles:     []mongov1alpha1.BuiltInRole{mongov1alpha1.RoleReadWrite},
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	clusterReconciler := &MongoClusterReconciler{Client: k8s, Scheme: scheme.Scheme, APIReader: k8s, Opener: db.Dialer{}, OperatorNamespace: operatorNS}
	databaseReconciler := &MongoDatabaseReconciler{Client: k8s, Scheme: scheme.Scheme, APIReader: k8s, Opener: db.Dialer{}, OperatorNamespace: operatorNS}
	userReconciler := &MongoUserReconciler{Client: k8s, Scheme: scheme.Scheme, APIReader: k8s, Opener: db.Dialer{}, OperatorNamespace: operatorNS}

	clusterKey := types.NamespacedName{Name: "db1", Namespace: operatorNS}
	mustReconcile(t, ctx, clusterReconciler, clusterKey)
	var cluster mongov1alpha1.MongoCluster
	if err := k8s.Get(ctx, clusterKey, &cluster); err != nil {
		t.Fatal(err)
	}
	if !meta.IsStatusConditionTrue(cluster.Status.Conditions, mongov1alpha1.ConditionReady) || cluster.Status.Primary == nil || cluster.Status.Primary.Name != member.Name {
		t.Fatalf("cluster status: primary=%v conditions=%v", cluster.Status.Primary, cluster.Status.Conditions)
	}

	deniedDB := &mongov1alpha1.MongoDatabase{
		ObjectMeta: metav1.ObjectMeta{Name: "shop-app", Namespace: "shop"},
		Spec: mongov1alpha1.MongoDatabaseSpec{
			ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
			Name:       "payments_shop",
		},
	}
	if err := validate.Database(ctx, k8s, operatorNS, deniedDB, true); err == nil {
		t.Fatal("tenant allowed a namespace that is not listed")
	}
	deniedPattern := &mongov1alpha1.MongoDatabase{
		ObjectMeta: metav1.ObjectMeta{Name: "wrong-prefix", Namespace: "payments"},
		Spec: mongov1alpha1.MongoDatabaseSpec{
			ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
			Name:       "shop_app",
		},
	}
	if err := validate.Database(ctx, k8s, operatorNS, deniedPattern, true); err == nil {
		t.Fatal("tenant allowed a database outside the pattern")
	}

	if err := k8s.Create(ctx, &mongov1alpha1.MongoDatabase{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-app", Namespace: "payments"},
		Spec: mongov1alpha1.MongoDatabaseSpec{
			ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
			Name:       "payments_app",
		},
	}); err != nil {
		t.Fatal(err)
	}
	databaseKey := types.NamespacedName{Name: "payments-app", Namespace: "payments"}
	mustReconcile(t, ctx, databaseReconciler, databaseKey)
	requireReady(t, ctx, k8s, databaseKey, &mongov1alpha1.MongoDatabase{})

	secondDB := &mongov1alpha1.MongoDatabase{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-extra", Namespace: "payments"},
		Spec: mongov1alpha1.MongoDatabaseSpec{
			ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
			Name:       "payments_extra",
		},
	}
	if err := validate.Database(ctx, k8s, operatorNS, secondDB, true); err == nil {
		t.Fatal("database quota was not enforced")
	}

	admin := server.Open(t, ctx, server.Admin)
	defer admin.Close(ctx)
	names, err := admin.ListDatabases(ctx)
	if err != nil || !containsName(names, "payments_app") {
		t.Fatalf("database missing on mongo: %v err=%v", names, err)
	}

	if err := k8s.Create(ctx, &mongov1alpha1.MongoUser{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-app", Namespace: "payments"},
		Spec: mongov1alpha1.MongoUserSpec{
			ClusterRef:     mongov1alpha1.ClusterRef{Name: "db1"},
			Username:       "payments_app",
			UsernameSuffix: &mongov1alpha1.UsernameSuffix{Length: 4},
			AuthMechanism:  mongov1alpha1.AuthSCRAMSHA256,
			Password:       mongov1alpha1.PasswordSpec{Retention: "5m", Generation: 1},
			Roles:          []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleReadWrite}},
			Secret: mongov1alpha1.SecretTemplate{
				Name: "payments-app",
				URI:  &mongov1alpha1.SecretURI{DBName: "payments_app"},
				Data: map[string]string{
					"PRIMARY_HOST": "{{ .Primary.Host }}",
					"PUBLIC_HOST":  "{{ .Primary.Attributes.publicHost }}",
					"CUSTOM_URI":   "{{ .URI }}",
					"NO_CREDS_URI": "{{ .URINoCreds }}",
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	userKey := types.NamespacedName{Name: "payments-app", Namespace: "payments"}
	var password, username string
	for range 5 {
		mustReconcile(t, ctx, userReconciler, userKey)
		password = secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyPassword)
		username = secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyUsername)
		if password != "" && username != "" {
			break
		}
	}
	if password == "" || username == "" {
		t.Fatal("application secret was not created with USERNAME and PASSWORD")
	}
	requireReady(t, ctx, k8s, userKey, &mongov1alpha1.MongoUser{})

	uri := secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyURI)
	tlsURI := secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyTLSURI)
	publicHost := secretValue(t, ctx, k8s, "payments", "payments-app", "PUBLIC_HOST")
	primaryHost := secretValue(t, ctx, k8s, "payments", "payments-app", "PRIMARY_HOST")
	if uri == "" || tlsURI == "" || publicHost != "db.example.com" || primaryHost != member.Host {
		t.Fatalf("secret keys incomplete uri=%q tls=%q public=%q primary=%q", uri, tlsURI, publicHost, primaryHost)
	}
	parsedURI, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("parse URI: %v", err)
	}
	if parsedURI.Path != "/payments_app" {
		t.Fatalf("URI path = %q, want /payments_app", parsedURI.Path)
	}
	if parsedURI.Query().Get("authSource") != "admin" {
		t.Fatalf("authSource = %q", parsedURI.Query().Get("authSource"))
	}
	parsedTLS, err := url.Parse(tlsURI)
	if err != nil {
		t.Fatalf("parse TLS_URI: %v", err)
	}
	if parsedTLS.Path != "/payments_app" {
		t.Fatalf("TLS_URI path = %q, want /payments_app", parsedTLS.Path)
	}
	assertManagedSecret(t, ctx, k8s, "payments", "payments-app", "payments-app")
	assertLogin(t, ctx, server, username, password)
	noCredsURI := secretValue(t, ctx, k8s, "payments", "payments-app", "NO_CREDS_URI")
	assertSeparateLogin(t, ctx, noCredsURI, username, password)

	secondUser := &mongov1alpha1.MongoUser{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-extra", Namespace: "payments"},
		Spec: mongov1alpha1.MongoUserSpec{
			ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
			Username:   "payments_extra",
			Roles:      []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleReadWrite}},
			Secret:     mongov1alpha1.SecretTemplate{Name: "payments-extra"},
		},
	}
	if err := validate.User(ctx, k8s, operatorNS, secondUser, nil, true); err == nil {
		t.Fatal("user quota was not enforced")
	}
	deniedRole := &mongov1alpha1.MongoUser{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-owner", Namespace: "payments"},
		Spec: mongov1alpha1.MongoUserSpec{
			ClusterRef: mongov1alpha1.ClusterRef{Name: "db1"},
			Username:   "payments_owner",
			Roles:      []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleDBOwner}},
			Secret:     mongov1alpha1.SecretTemplate{Name: "payments-owner"},
		},
	}
	if err := validate.User(ctx, k8s, operatorNS, deniedRole, nil, true); err == nil {
		t.Fatal("tenant allowed a role outside the allowlist")
	}

	var user mongov1alpha1.MongoUser
	if err := k8s.Get(ctx, userKey, &user); err != nil {
		t.Fatal(err)
	}
	user.Spec.Password.Generation = 2
	if err := k8s.Update(ctx, &user); err != nil {
		t.Fatal(err)
	}
	mustReconcile(t, ctx, userReconciler, userKey)
	rotatedUser := secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyUsername)
	rotated := secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyPassword)
	previousUser := secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyUsernamePrevious)
	previous := secretValue(t, ctx, k8s, "payments", "payments-app", mongov1alpha1.SecretKeyPasswordPrevious)
	if rotated == "" || previous == "" || rotated == previous || rotatedUser == "" || previousUser == "" || rotatedUser == previousUser {
		t.Fatalf("rotation did not publish both accounts: current=%s/%s previous=%s/%s", rotatedUser, rotated, previousUser, previous)
	}
	if previous != password || previousUser != username {
		t.Fatal("previous secret values are not the original account")
	}
	assertLogin(t, ctx, server, previousUser, previous)
	assertLogin(t, ctx, server, rotatedUser, rotated)
	assertManagedSecret(t, ctx, k8s, "payments", "payments-app", "payments-app")

	if err := k8s.Delete(ctx, &mongov1alpha1.MongoUser{ObjectMeta: metav1.ObjectMeta{Name: userKey.Name, Namespace: userKey.Namespace}}); err != nil {
		t.Fatal(err)
	}
	mustReconcile(t, ctx, userReconciler, userKey)
	if _, err := server.TryOpen(ctx, accountSession(rotatedUser, rotated)); err == nil {
		t.Fatal("dropped current account can still connect")
	}
	if _, err := server.TryOpen(ctx, accountSession(previousUser, previous)); err == nil {
		t.Fatal("dropped previous account can still connect")
	}
	var secret corev1.Secret
	err = k8s.Get(ctx, types.NamespacedName{Namespace: "payments", Name: "payments-app"}, &secret)
	if err == nil || !apierrors.IsNotFound(err) {
		t.Fatalf("application secret should be deleted with the user: err=%v", err)
	}

	var database mongov1alpha1.MongoDatabase
	if err := k8s.Get(ctx, databaseKey, &database); err != nil {
		t.Fatal(err)
	}
	if err := k8s.Delete(ctx, &database); err != nil {
		t.Fatal(err)
	}
	mustReconcile(t, ctx, databaseReconciler, databaseKey)
	names, err = admin.ListDatabases(ctx)
	if err != nil || !containsName(names, "payments_app") {
		t.Fatalf("deleting MongoDatabase dropped the database: %v err=%v", names, err)
	}

	t.Run("sameNamespace", func(t *testing.T) {
		if err := k8s.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "local-admin", Namespace: "payments"},
			Data: map[string][]byte{
				"username": []byte(mongotest.AdminUser),
				"password": []byte(mongotest.AdminPassword),
			},
		}); err != nil {
			t.Fatal(err)
		}
		localMember := server.Member
		localMember.Name = "local"
		if err := k8s.Create(ctx, &mongov1alpha1.MongoCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "local-db", Namespace: "payments"},
			Spec: mongov1alpha1.MongoClusterSpec{
				Members:           []mongov1alpha1.MongoMember{localMember},
				CredentialsSecret: mongov1alpha1.AdminSecretRef{Name: "local-admin"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		mustReconcile(t, ctx, clusterReconciler, types.NamespacedName{Name: "local-db", Namespace: "payments"})
		if err := k8s.Create(ctx, &mongov1alpha1.MongoDatabase{
			ObjectMeta: metav1.ObjectMeta{Name: "local-app", Namespace: "payments"},
			Spec: mongov1alpha1.MongoDatabaseSpec{
				ClusterRef: mongov1alpha1.ClusterRef{Name: "local-db", NamespaceFrom: mongov1alpha1.NamespaceFromSame},
				Name:       "local_app",
			},
		}); err != nil {
			t.Fatal(err)
		}
		localDBKey := types.NamespacedName{Name: "local-app", Namespace: "payments"}
		mustReconcile(t, ctx, databaseReconciler, localDBKey)
		requireReady(t, ctx, k8s, localDBKey, &mongov1alpha1.MongoDatabase{})
		if err := k8s.Create(ctx, &mongov1alpha1.MongoUser{
			ObjectMeta: metav1.ObjectMeta{Name: "local-app", Namespace: "payments"},
			Spec: mongov1alpha1.MongoUserSpec{
				ClusterRef: mongov1alpha1.ClusterRef{Name: "local-db", NamespaceFrom: mongov1alpha1.NamespaceFromSame},
				Username:   "local_app",
				Roles:      []mongov1alpha1.RoleSpec{{Database: "local_app", Role: mongov1alpha1.RoleReadWrite}},
				Secret:     mongov1alpha1.SecretTemplate{Name: "local-app"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		localUserKey := types.NamespacedName{Name: "local-app", Namespace: "payments"}
		mustReconcile(t, ctx, userReconciler, localUserKey)
		requireReady(t, ctx, k8s, localUserKey, &mongov1alpha1.MongoUser{})
		localPassword := secretValue(t, ctx, k8s, "payments", "local-app", mongov1alpha1.SecretKeyPassword)
		localUsername := secretValue(t, ctx, k8s, "payments", "local-app", mongov1alpha1.SecretKeyUsername)
		if localPassword == "" || localUsername != "local_app" {
			t.Fatalf("SameNamespace secret missing: user=%q pass empty=%v", localUsername, localPassword == "")
		}
		assertLogin(t, ctx, server, localUsername, localPassword)
	})
}

func startEnvtest(t *testing.T) client.Client {
	t.Helper()
	if err := mongov1alpha1.AddToScheme(scheme.Scheme); err != nil {
		t.Fatal(err)
	}
	testEnv := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		if dir := getFirstFoundEnvTestBinaryDir(); dir != "" {
			testEnv.BinaryAssetsDirectory = dir
		}
	}
	cfg, err := testEnv.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := testEnv.Stop(); err != nil {
			t.Errorf("stop envtest: %v", err)
		}
	})
	k8s, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatal(err)
	}
	return k8s
}

func ensureNamespaceT(t *testing.T, ctx context.Context, k8s client.Client, name string) {
	t.Helper()
	if err := k8s.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}); err != nil {
		t.Fatal(err)
	}
}

type reconciler interface {
	Reconcile(context.Context, reconcile.Request) (reconcile.Result, error)
}

func mustReconcile(t *testing.T, ctx context.Context, r reconciler, key types.NamespacedName) {
	t.Helper()
	if _, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
}

func requireReady(t *testing.T, ctx context.Context, k8s client.Client, key types.NamespacedName, obj client.Object) {
	t.Helper()
	if err := k8s.Get(ctx, key, obj); err != nil {
		t.Fatal(err)
	}
	conditions := statusConditions(obj)
	if !meta.IsStatusConditionTrue(conditions, mongov1alpha1.ConditionReady) {
		t.Fatalf("%s is not Ready: %v", key, conditions)
	}
}

func statusConditions(obj client.Object) []metav1.Condition {
	switch item := obj.(type) {
	case *mongov1alpha1.MongoDatabase:
		return item.Status.Conditions
	case *mongov1alpha1.MongoUser:
		return item.Status.Conditions
	default:
		return nil
	}
}

func secretValue(t *testing.T, ctx context.Context, k8s client.Client, namespace, name, key string) string {
	t.Helper()
	var secret corev1.Secret
	if err := k8s.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, &secret); err != nil {
		return ""
	}
	return string(secret.Data[key])
}

func assertManagedSecret(t *testing.T, ctx context.Context, k8s client.Client, namespace, name, owner string) {
	t.Helper()
	var secret corev1.Secret
	if err := k8s.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, &secret); err != nil {
		t.Fatal(err)
	}
	if secret.Labels[mongov1alpha1.ManagedByLabel] != mongov1alpha1.ManagedByValue {
		t.Fatalf("secret missing managed-by label: %#v", secret.Labels)
	}
	if secret.Annotations[mongov1alpha1.AnnotationPasswordHash] == "" {
		t.Fatal("secret missing password hash annotation")
	}
	foundOwner := false
	for _, ref := range secret.OwnerReferences {
		if ref.Kind == "MongoUser" && ref.Name == owner && ref.Controller != nil && *ref.Controller {
			foundOwner = true
		}
	}
	if !foundOwner {
		t.Fatalf("secret owner reference missing: %#v", secret.OwnerReferences)
	}
}

// assertSeparateLogin connects with a URI that has no credentials and passes them as driver options.
func assertSeparateLogin(t *testing.T, ctx context.Context, uri, username, password string) {
	t.Helper()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri).SetAuth(options.Credential{
		Username: username,
		Password: password,
	}))
	if err != nil {
		t.Fatalf("connect with %s: %v", uri, err)
	}
	defer func() { _ = client.Disconnect(ctx) }()
	if err := client.Ping(ctx, nil); err != nil {
		t.Fatalf("ping with %s: %v", uri, err)
	}
}

func assertLogin(t *testing.T, ctx context.Context, server *mongotest.Server, username, password string) {
	t.Helper()
	client, err := server.TryOpen(ctx, accountSession(username, password))
	if err != nil {
		t.Fatalf("login as %s: %v", username, err)
	}
	_ = client.Close(ctx)
}

func accountSession(username, password string) db.Session {
	return db.Session{User: username, Password: password}
}

func containsName(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
