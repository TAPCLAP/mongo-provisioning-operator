package controller

import (
	"context"
	"net/url"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	db "github.com/tapclap/mongo-provisioning-operator/internal/mongo"
)

const (
	operatorNamespace = "mongo-provisioning-system"
	appNamespace      = "payments"
)

var _ = Describe("Mongo provisioning", func() {
	BeforeEach(func() {
		ensureNamespace(operatorNamespace)
		ensureNamespace(appNamespace)
	})

	It("publishes one primary and rejects mongos and split brain", func() {
		store := newFakeMongo()
		store.probes["only"] = db.Probe{Reachable: true, WritablePrimary: true}
		cluster := newCluster("standalone", "", []mongov1alpha1.MongoMember{{Name: "only", Host: "mongo.internal", Port: 27017}})
		Expect(k8sClient.Create(ctx, adminSecret("standalone-admin"))).To(Succeed())
		cluster.Spec.CredentialsSecret.Name = "standalone-admin"
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())

		reconciler := &MongoClusterReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := reconciler.Reconcile(ctx, request(operatorNamespace, "standalone"))
		Expect(err).NotTo(HaveOccurred())

		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: operatorNamespace, Name: "standalone"}, cluster)).To(Succeed())
		Expect(cluster.Status.Primary).NotTo(BeNil())
		Expect(cluster.Status.Primary.Name).To(Equal("only"))
		Expect(cluster.Status.MemberNames).To(Equal("only"))
		Expect(meta.IsStatusConditionTrue(cluster.Status.Conditions, mongov1alpha1.ConditionReady)).To(BeTrue())

		store.probes["router"] = db.Probe{Reachable: true, Mongos: true, Message: "mongos is not supported"}
		mongos := newCluster("router", "", []mongov1alpha1.MongoMember{{Name: "router", Host: "mongos.internal", Port: 27017}})
		Expect(k8sClient.Create(ctx, adminSecret("router-admin"))).To(Succeed())
		mongos.Spec.CredentialsSecret.Name = "router-admin"
		Expect(k8sClient.Create(ctx, mongos)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request(operatorNamespace, "router"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: operatorNamespace, Name: "router"}, mongos)).To(Succeed())
		Expect(mongos.Status.Primary).To(BeNil())
		ready := meta.FindStatusCondition(mongos.Status.Conditions, mongov1alpha1.ConditionReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal("Mongos"))

		store.probes["a"] = db.Probe{Reachable: true, WritablePrimary: true, SetName: "rs0"}
		store.probes["b"] = db.Probe{Reachable: true, WritablePrimary: true, SetName: "rs0"}
		split := newCluster("split", "rs0", []mongov1alpha1.MongoMember{
			{Name: "a", Host: "a.internal", Port: 27017},
			{Name: "b", Host: "b.internal", Port: 27017},
		})
		Expect(k8sClient.Create(ctx, adminSecret("split-admin"))).To(Succeed())
		split.Spec.CredentialsSecret.Name = "split-admin"
		Expect(k8sClient.Create(ctx, split)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request(operatorNamespace, "split"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: operatorNamespace, Name: "split"}, split)).To(Succeed())
		Expect(split.Status.Primary).To(BeNil())
		Expect(split.Status.MemberNames).To(Equal("a,b"))
		Expect(meta.IsStatusConditionTrue(split.Status.Conditions, mongov1alpha1.ConditionSplitBrain)).To(BeTrue())
	})

	It("creates a database on the primary and keeps it after the object is deleted", func() {
		store := provisionCluster(newFakeMongo(), "db-keep")
		database := &mongov1alpha1.MongoDatabase{}
		database.Name = "payments-app"
		database.Namespace = appNamespace
		database.Spec.ClusterRef.Name = "db-keep"
		database.Spec.Name = "payments_app"
		Expect(k8sClient.Create(ctx, database)).To(Succeed())

		reconciler := &MongoDatabaseReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := reconciler.Reconcile(ctx, request(appNamespace, "payments-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(store.databaseNames()).To(ContainElement("payments_app"))

		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-app"}, database)).To(Succeed())
		database.Finalizers = []string{"test/hold"}
		Expect(k8sClient.Update(ctx, database)).To(Succeed())
		Expect(k8sClient.Delete(ctx, database)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request(appNamespace, "payments-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(store.databaseNames()).To(ContainElement("payments_app"))
	})

	It("rotates by creating a second user and never leaves a third", func() {
		store := provisionCluster(newFakeMongo(), "db-rotate")
		user := newUser("payments-app", "db-rotate")
		Expect(k8sClient.Create(ctx, user)).To(Succeed())
		now := metav1.Now().Time
		reconciler := &MongoUserReconciler{
			Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace,
			Now: func() time.Time { return now },
		}
		_, err := reconciler.Reconcile(ctx, request(appNamespace, "payments-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-app"}, user)).To(Succeed())
		Expect(user.Status.Username).To(HavePrefix("payments_app"))
		Expect(user.Status.Username).To(HaveLen(len("payments_app") + 4))
		Expect(store.userNames()).To(ConsistOf(user.Status.Username))

		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "app"}, secret)).To(Succeed())
		parsed, err := url.Parse(string(secret.Data[mongov1alpha1.SecretKeyTLSURI]))
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Query().Get("tls")).To(Equal("true"))
		Expect(parsed.Query().Get("tlsCAFile")).To(Equal(mongov1alpha1.DefaultCAFile))
		Expect(parsed.Query().Get("authSource")).To(Equal("admin"))
		Expect(parsed.Query().Get("replicaSet")).To(BeEmpty())
		Expect(string(secret.Data["PRIMARY_HOST"])).To(Equal("mongo.internal"))

		first := user.Status.Username
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-app"}, user)).To(Succeed())
		user.Spec.Password.Generation = 2
		Expect(k8sClient.Update(ctx, user)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request(appNamespace, "payments-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-app"}, user)).To(Succeed())
		second := user.Status.Username
		Expect(second).NotTo(Equal(first))
		Expect(user.Status.PreviousUsername).To(Equal(first))
		Expect(store.userNames()).To(ConsistOf(first, second))
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "app"}, secret)).To(Succeed())
		Expect(string(secret.Data[mongov1alpha1.SecretKeyUsernamePrevious])).To(Equal(first))

		_, err = reconciler.Reconcile(ctx, request(appNamespace, "payments-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "app"}, secret)).To(Succeed())
		Expect(secret.Annotations).NotTo(HaveKey(mongov1alpha1.AnnotationPendingUsername))

		now = now.Add(time.Minute)
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-app"}, user)).To(Succeed())
		user.Spec.Password.Generation = 3
		Expect(k8sClient.Update(ctx, user)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request(appNamespace, "payments-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-app"}, user)).To(Succeed())
		third := user.Status.Username
		Expect(store.userNames()).To(ConsistOf(second, third))
		Expect(user.Status.PreviousUsername).To(Equal(second))

		now = user.Status.Password.RetainedUntil.Add(time.Second)
		_, err = reconciler.Reconcile(ctx, request(appNamespace, "payments-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(store.userNames()).To(ConsistOf(third))
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-app"}, user)).To(Succeed())
		Expect(user.Status.PreviousUsername).To(BeEmpty())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "app"}, secret)).To(Succeed())
		Expect(secret.Data).NotTo(HaveKey(mongov1alpha1.SecretKeyUsernamePrevious))
	})

	It("exposes connection strings without credentials to templates", func() {
		store := provisionCluster(newFakeMongo(), "no-creds")
		user := newUser("payments-nocreds", "no-creds")
		user.Spec.Secret.Name = "no-creds"
		user.Spec.Secret.Data = map[string]string{
			"PLAIN": "{{ .URINoCreds }}",
			"TLS":   "{{ .TLS_URINoCreds }}",
		}
		Expect(k8sClient.Create(ctx, user)).To(Succeed())
		reconciler := &MongoUserReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := reconciler.Reconcile(ctx, request(appNamespace, "payments-nocreds"))
		Expect(err).NotTo(HaveOccurred())

		var secret corev1.Secret
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "no-creds"}, &secret)).To(Succeed())
		for _, key := range []string{"PLAIN", "TLS"} {
			parsed, err := url.Parse(string(secret.Data[key]))
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.Scheme).To(Equal("mongodb"))
			Expect(parsed.User).To(BeNil())
			Expect(parsed.Query().Has("authMechanism")).To(BeFalse())
			Expect(parsed.Query().Has("tls")).To(Equal(key == "TLS"))
		}
	})

	It("writes secret.uri.dbName into URI and TLS_URI path", func() {
		store := provisionCluster(newFakeMongo(), "db-uri-path")
		user := newUser("payments-uri", "db-uri-path")
		user.Spec.Secret.Name = "uri-path"
		user.Spec.Secret.URI = &mongov1alpha1.SecretURI{DBName: "payments_app"}
		Expect(k8sClient.Create(ctx, user)).To(Succeed())
		reconciler := &MongoUserReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := reconciler.Reconcile(ctx, request(appNamespace, "payments-uri"))
		Expect(err).NotTo(HaveOccurred())

		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "uri-path"}, secret)).To(Succeed())
		for _, key := range []string{mongov1alpha1.SecretKeyURI, mongov1alpha1.SecretKeyTLSURI} {
			parsed, parseErr := url.Parse(string(secret.Data[key]))
			Expect(parseErr).NotTo(HaveOccurred(), key)
			Expect(parsed.Path).To(Equal("/payments_app"), key)
			Expect(parsed.Query().Get("authSource")).To(Equal("admin"), key)
		}
	})

	It("drops the current and retained accounts when the user is deleted", func() {
		store := provisionCluster(newFakeMongo(), "db-final")
		user := newUser("payments-final", "db-final")
		user.Spec.Secret.Name = "final"
		Expect(k8sClient.Create(ctx, user)).To(Succeed())
		reconciler := &MongoUserReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := reconciler.Reconcile(ctx, request(appNamespace, "payments-final"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "payments-final"}, user)).To(Succeed())
		user.Spec.Password.Generation = 2
		Expect(k8sClient.Update(ctx, user)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request(appNamespace, "payments-final"))
		Expect(err).NotTo(HaveOccurred())
		Expect(store.userNames()).To(HaveLen(2))

		Expect(k8sClient.Delete(ctx, user)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request(appNamespace, "payments-final"))
		Expect(err).NotTo(HaveOccurred())
		Expect(store.userNames()).To(BeEmpty())
	})

	It("rejects tenant objects outside the allowed patterns", func() {
		store := provisionCluster(newFakeMongo(), "db-tenant")
		database := &mongov1alpha1.MongoDatabase{}
		database.Name = "shop-app"
		database.Namespace = appNamespace
		database.Spec.ClusterRef.Name = "db-tenant"
		database.Spec.Name = "shop_app"
		Expect(k8sClient.Create(ctx, database)).To(Succeed())

		databaseReconciler := &MongoDatabaseReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := databaseReconciler.Reconcile(ctx, request(appNamespace, "shop-app"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "shop-app"}, database)).To(Succeed())
		Expect(meta.IsStatusConditionTrue(database.Status.Conditions, mongov1alpha1.ConditionAuthorized)).To(BeFalse())
		Expect(store.databaseNames()).NotTo(ContainElement("shop_app"))

		user := newUser("bad-role", "db-tenant")
		user.Spec.Secret.Name = "bad-role"
		user.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleDBOwner}}
		Expect(k8sClient.Create(ctx, user)).To(Succeed())
		userReconciler := &MongoUserReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err = userReconciler.Reconcile(ctx, request(appNamespace, "bad-role"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "bad-role"}, user)).To(Succeed())
		Expect(meta.IsStatusConditionTrue(user.Status.Conditions, mongov1alpha1.ConditionAuthorized)).To(BeFalse())
		Expect(store.userNames()).To(BeEmpty())
	})

	It("copies member attributes into user status and the application Secret", func() {
		store := newFakeMongo()
		store.probes["only"] = db.Probe{Reachable: true, WritablePrimary: true}
		Expect(k8sClient.Create(ctx, adminSecret("db-attr-admin"))).To(Succeed())
		cluster := newCluster("db-attr", "", []mongov1alpha1.MongoMember{{
			Name: "only", Host: "mongo.internal", Port: 27017,
			Attributes: map[string]string{"publicHost": "db.example.com"},
		}})
		cluster.Spec.CredentialsSecret.Name = "db-attr-admin"
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
		Expect(k8sClient.Create(ctx, newTenant("db-attr"))).To(Succeed())
		clusterReconciler := &MongoClusterReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := clusterReconciler.Reconcile(ctx, request(operatorNamespace, "db-attr"))
		Expect(err).NotTo(HaveOccurred())

		user := newUser("attr-user", "db-attr")
		user.Spec.Secret.Name = "attr-user"
		user.Spec.Secret.Data["PUBLIC_HOST"] = "{{ .Primary.Attributes.publicHost }}"
		Expect(k8sClient.Create(ctx, user)).To(Succeed())
		userReconciler := &MongoUserReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err = userReconciler.Reconcile(ctx, request(appNamespace, "attr-user"))
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "attr-user"}, user)).To(Succeed())
		Expect(user.Status.Primary).NotTo(BeNil())
		Expect(user.Status.Primary.Attributes).To(HaveKeyWithValue("publicHost", "db.example.com"))
		Expect(user.Status.MemberNames).To(Equal("only"))

		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: appNamespace, Name: "attr-user"}, secret)).To(Succeed())
		Expect(string(secret.Data["PUBLIC_HOST"])).To(Equal("db.example.com"))
		Expect(secret.Labels[mongov1alpha1.ManagedByLabel]).To(Equal(mongov1alpha1.ManagedByValue))
	})

	It("reports orphan databases and does not drop them", func() {
		store := provisionCluster(newFakeMongo(), "db-orphan")
		store.mu.Lock()
		store.dbs["payments_extra"] = struct{}{}
		store.dbs["admin"] = struct{}{}
		store.dbs["other"] = struct{}{}
		store.mu.Unlock()
		database := &mongov1alpha1.MongoDatabase{}
		database.Name = "payments-known"
		database.Namespace = appNamespace
		database.Spec.ClusterRef.Name = "db-orphan"
		database.Spec.Name = "payments_app"
		Expect(k8sClient.Create(ctx, database)).To(Succeed())
		dbReconciler := &MongoDatabaseReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err := dbReconciler.Reconcile(ctx, request(appNamespace, "payments-known"))
		Expect(err).NotTo(HaveOccurred())

		reconciler := &MongoTenantReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
		_, err = reconciler.Reconcile(ctx, request(operatorNamespace, "db-orphan"))
		Expect(err).NotTo(HaveOccurred())
		tenant := &mongov1alpha1.MongoTenant{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: operatorNamespace, Name: "db-orphan"}, tenant)).To(Succeed())
		Expect(tenant.Status.OrphanDatabases).To(ConsistOf("payments_extra"))
		Expect(store.databaseNames()).To(ContainElement("payments_extra"))
	})
})

func provisionCluster(store *fakeMongo, name string) *fakeMongo {
	store.probes["only"] = db.Probe{Reachable: true, WritablePrimary: true}
	Expect(k8sClient.Create(ctx, adminSecret(name+"-admin"))).To(Succeed())
	cluster := newCluster(name, "", []mongov1alpha1.MongoMember{{Name: "only", Host: "mongo.internal", Port: 27017}})
	cluster.Spec.CredentialsSecret.Name = name + "-admin"
	Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
	Expect(k8sClient.Create(ctx, newTenant(name))).To(Succeed())
	reconciler := &MongoClusterReconciler{Client: k8sClient, Scheme: scheme.Scheme, Opener: store, OperatorNamespace: operatorNamespace}
	_, err := reconciler.Reconcile(ctx, request(operatorNamespace, name))
	Expect(err).NotTo(HaveOccurred())
	return store
}

func newCluster(name, replicaSet string, members []mongov1alpha1.MongoMember) *mongov1alpha1.MongoCluster {
	cluster := &mongov1alpha1.MongoCluster{}
	cluster.Name = name
	cluster.Namespace = operatorNamespace
	cluster.Spec.ReplicaSet = replicaSet
	cluster.Spec.Members = members
	cluster.Spec.CredentialsSecret.Name = "admin"
	return cluster
}

func newTenant(clusterName string) *mongov1alpha1.MongoTenant {
	tenant := &mongov1alpha1.MongoTenant{}
	tenant.Name = clusterName
	tenant.Namespace = operatorNamespace
	tenant.Spec.Namespaces = []string{appNamespace}
	tenant.Spec.Access = []mongov1alpha1.TenantAccess{{
		Cluster:   clusterName,
		Databases: mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
		Users:     mongov1alpha1.PatternRule{Patterns: []string{"payments_*"}},
		Roles:     []mongov1alpha1.BuiltInRole{mongov1alpha1.RoleReadWrite},
	}}
	return tenant
}

func newUser(name, clusterName string) *mongov1alpha1.MongoUser {
	user := &mongov1alpha1.MongoUser{}
	user.Name = name
	user.Namespace = appNamespace
	user.Spec.ClusterRef.Name = clusterName
	user.Spec.Username = "payments_app"
	user.Spec.UsernameSuffix = &mongov1alpha1.UsernameSuffix{Length: 4}
	user.Spec.AuthMechanism = mongov1alpha1.AuthSCRAMSHA256
	user.Spec.Password.Retention = "5m"
	user.Spec.Roles = []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleReadWrite}}
	user.Spec.Secret.Name = "app"
	user.Spec.Secret.Data = map[string]string{
		"URI":          "{{ .URI }}",
		"TLS_URI":      "{{ .TLS_URI }}",
		"PRIMARY_HOST": "{{ .Primary.Host }}",
	}
	return user
}

func adminSecret(name string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: operatorNamespace},
		Data: map[string][]byte{
			"username": []byte("root"),
			"password": []byte("secret"),
		},
	}
}

func ensureNamespace(name string) {
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	err := k8sClient.Create(ctx, namespace)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		Expect(err).NotTo(HaveOccurred())
	}
}

func request(namespace, name string) reconcile.Request {
	return reconcile.Request{NamespacedName: types.NamespacedName{Namespace: namespace, Name: name}}
}

type fakeMongo struct {
	mu     sync.Mutex
	probes map[string]db.Probe
	dbs    map[string]struct{}
	users  map[string][]mongov1alpha1.RoleSpec
}

func newFakeMongo() *fakeMongo {
	return &fakeMongo{
		probes: map[string]db.Probe{},
		dbs:    map[string]struct{}{},
		users:  map[string][]mongov1alpha1.RoleSpec{},
	}
}

func (f *fakeMongo) Open(_ context.Context, member mongov1alpha1.MongoMember, _ db.Session) (db.Client, error) {
	return &fakeConn{store: f, member: member.Name}, nil
}

func (f *fakeMongo) databaseNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.dbs))
	for name := range f.dbs {
		names = append(names, name)
	}
	return names
}

func (f *fakeMongo) userNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.users))
	for name := range f.users {
		names = append(names, name)
	}
	return names
}

type fakeConn struct {
	store  *fakeMongo
	member string
}

func (c *fakeConn) Probe(context.Context) (db.Probe, error) {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	return c.store.probes[c.member], nil
}

func (c *fakeConn) EnsureDatabase(_ context.Context, name string) error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	c.store.dbs[name] = struct{}{}
	return nil
}

func (c *fakeConn) ListDatabases(context.Context) ([]string, error) {
	return c.store.databaseNames(), nil
}

func (c *fakeConn) CreateUser(_ context.Context, account db.Account) error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	if _, ok := c.store.users[account.Name]; ok {
		return nil
	}
	c.store.users[account.Name] = append([]mongov1alpha1.RoleSpec(nil), account.Roles...)
	return nil
}

func (c *fakeConn) UpdateRoles(_ context.Context, name string, roles []mongov1alpha1.RoleSpec) error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	c.store.users[name] = append([]mongov1alpha1.RoleSpec(nil), roles...)
	return nil
}

func (c *fakeConn) UserRoles(_ context.Context, name string) (bool, []mongov1alpha1.RoleSpec, error) {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	roles, ok := c.store.users[name]
	if !ok {
		return false, nil, nil
	}
	return true, append([]mongov1alpha1.RoleSpec(nil), roles...), nil
}

func (c *fakeConn) DropUser(_ context.Context, name string) error {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	delete(c.store.users, name)
	return nil
}

func (c *fakeConn) Close(context.Context) error { return nil }
