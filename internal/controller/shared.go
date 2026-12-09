package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	db "github.com/tapclap/mongo-provisioning-operator/internal/mongo"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

const (
	requeueCluster = 30 * time.Second
	requeueObject  = time.Minute
)

type clusterAccess struct {
	Client            client.Client
	APIReader         client.Reader
	Opener            db.Opener
	OperatorNamespace string
}

func (c clusterAccess) reader() client.Reader {
	if c.APIReader != nil {
		return c.APIReader
	}
	return c.Client
}

func (c clusterAccess) opener() db.Opener {
	if c.Opener != nil {
		return c.Opener
	}
	return db.Dialer{}
}

type resolved struct {
	Cluster *mongov1alpha1.MongoCluster
	Primary *mongov1alpha1.MongoMember
	Auth    db.Session
}

func (c clusterAccess) resolve(ctx context.Context, objectNamespace string, ref mongov1alpha1.ClusterRef) (resolved, error) {
	var out resolved
	binding, err := validate.ResolveCluster(objectNamespace, c.OperatorNamespace, ref)
	if err != nil {
		return out, err
	}
	cluster, err := c.loadCluster(ctx, binding.Namespace, binding.Name)
	if err != nil {
		return out, err
	}
	out.Cluster = cluster
	auth, err := readSession(ctx, c.reader(), cluster)
	if err != nil {
		return out, err
	}
	out.Auth = auth
	primary, err := primaryFromStatus(cluster)
	if err != nil {
		return out, err
	}
	if primary == nil {
		return out, fmt.Errorf("cluster has no selected primary")
	}
	out.Primary = primary
	return out, nil
}

func primaryFromStatus(cluster *mongov1alpha1.MongoCluster) (*mongov1alpha1.MongoMember, error) {
	if cluster.Status.Primary == nil || cluster.Status.Primary.Name == "" {
		return nil, nil
	}
	name := cluster.Status.Primary.Name
	for i := range cluster.Spec.Members {
		if cluster.Spec.Members[i].Name != name {
			continue
		}
		member := cluster.Spec.Members[i]
		return &member, nil
	}
	return nil, fmt.Errorf("cluster primary %q is not a member", name)
}

func (c clusterAccess) loadCluster(ctx context.Context, namespace, name string) (*mongov1alpha1.MongoCluster, error) {
	var cluster mongov1alpha1.MongoCluster
	key := types.NamespacedName{Namespace: namespace, Name: name}
	if err := c.Client.Get(ctx, key, &cluster); err != nil {
		return nil, fmt.Errorf("get cluster %s/%s: %w", namespace, name, err)
	}
	return &cluster, nil
}

func (c clusterAccess) openPrimary(ctx context.Context, target resolved) (db.Client, error) {
	return c.opener().Open(ctx, *target.Primary, target.Auth)
}

func readSession(ctx context.Context, reader client.Reader, cluster *mongov1alpha1.MongoCluster) (db.Session, error) {
	var session db.Session
	user, password, err := readAdminSecret(ctx, reader, cluster.Namespace, cluster.Spec.CredentialsSecret)
	if err != nil {
		return session, err
	}
	session.User = user
	session.Password = password
	session.TLS = cluster.Spec.TLS
	session.Majority = cluster.Spec.ReplicaSet != ""
	if session.TLS == nil || !session.TLS.Enabled() {
		return session, nil
	}
	ca, err := readCA(ctx, reader, cluster.Namespace, session.TLS)
	if err != nil {
		return session, err
	}
	session.CA = ca
	if session.TLS.ClientSecret != nil {
		cert, err := readSecretKey(ctx, reader, cluster.Namespace, session.TLS.ClientSecret.Name, "tls.crt")
		if err != nil {
			return session, err
		}
		key, err := readSecretKey(ctx, reader, cluster.Namespace, session.TLS.ClientSecret.Name, "tls.key")
		if err != nil {
			return session, err
		}
		session.ClientCert = cert
		session.ClientKey = key
	}
	return session, nil
}

func readCA(ctx context.Context, reader client.Reader, namespace string, tlsConfig *mongov1alpha1.ClusterTLS) ([]byte, error) {
	switch {
	case tlsConfig.CASecret != nil && tlsConfig.CAConfigMap != nil:
		return nil, fmt.Errorf("tls.caSecret and tls.caConfigMap are mutually exclusive")
	case tlsConfig.CASecret != nil:
		return readSecretKey(ctx, reader, namespace, tlsConfig.CASecret.Name, tlsConfig.CASecret.KeyOrDefault("ca.crt"))
	case tlsConfig.CAConfigMap != nil:
		return readConfigMapKey(ctx, reader, namespace, tlsConfig.CAConfigMap.Name, tlsConfig.CAConfigMap.KeyOrDefault("ca.crt"))
	default:
		return nil, nil
	}
}

func readConfigMapKey(ctx context.Context, reader client.Reader, namespace, name, key string) ([]byte, error) {
	var configMap corev1.ConfigMap
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &configMap); err != nil {
		return nil, fmt.Errorf("get configmap %s/%s: %w", namespace, name, err)
	}
	if value := configMap.Data[key]; value != "" {
		return []byte(value), nil
	}
	if value := configMap.BinaryData[key]; len(value) > 0 {
		return value, nil
	}
	return nil, fmt.Errorf("configmap %s/%s must contain %s", namespace, name, key)
}

func readSecretKey(ctx context.Context, reader client.Reader, namespace, name, key string) ([]byte, error) {
	var secret corev1.Secret
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &secret); err != nil {
		return nil, fmt.Errorf("get secret %s/%s: %w", namespace, name, err)
	}
	value := secret.Data[key]
	if len(value) == 0 {
		return nil, fmt.Errorf("secret %s/%s must contain %s", namespace, name, key)
	}
	return value, nil
}

func readAdminSecret(ctx context.Context, reader client.Reader, namespace string, ref mongov1alpha1.AdminSecretRef) (string, string, error) {
	var secret corev1.Secret
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: ref.Name}, &secret); err != nil {
		return "", "", fmt.Errorf("get admin secret %s/%s: %w", namespace, ref.Name, err)
	}
	userKey := ref.UsernameKeyOrDefault()
	passwordKey := ref.PasswordKeyOrDefault()
	user := string(secret.Data[userKey])
	password := string(secret.Data[passwordKey])
	if user == "" || password == "" {
		return "", "", fmt.Errorf("admin secret %s/%s must contain %s and %s", namespace, ref.Name, userKey, passwordKey)
	}
	return user, password, nil
}

func setCondition(conditions *[]metav1.Condition, generation int64, condType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: generation,
	})
}

func clusterEndpoints(cluster *mongov1alpha1.MongoCluster) []mongov1alpha1.EndpointStatus {
	if cluster == nil {
		return nil
	}
	out := make([]mongov1alpha1.EndpointStatus, 0, len(cluster.Spec.Members))
	for _, member := range cluster.Spec.Members {
		out = append(out, mongov1alpha1.EndpointStatus{
			Name:       member.Name,
			Host:       member.Host,
			Port:       member.AddressPort(),
			Attributes: member.AttributesCopy(),
		})
	}
	return out
}

func primaryEndpoint(member *mongov1alpha1.MongoMember) *mongov1alpha1.EndpointStatus {
	if member == nil {
		return nil
	}
	status := mongov1alpha1.EndpointStatus{
		Name:       member.Name,
		Host:       member.Host,
		Port:       member.AddressPort(),
		Attributes: member.AttributesCopy(),
	}
	return &status
}

func memberNameList(members []mongov1alpha1.EndpointStatus) string {
	names := make([]string, 0, len(members))
	for _, member := range members {
		if member.Name != "" {
			names = append(names, member.Name)
		}
	}
	return strings.Join(names, ",")
}

func clusterMemberNameList(members []mongov1alpha1.MemberStatus) string {
	names := make([]string, 0, len(members))
	for _, member := range members {
		if member.Name != "" {
			names = append(names, member.Name)
		}
	}
	return strings.Join(names, ",")
}

func authorizedMessage(sameNamespace bool, kind string) string {
	if sameNamespace {
		return "same-namespace cluster does not use a tenant"
	}
	return "tenant policy allows this " + kind
}

func sameNamespace(objectNamespace, operatorNamespace string, ref mongov1alpha1.ClusterRef) bool {
	binding, err := validate.ResolveCluster(objectNamespace, operatorNamespace, ref)
	return err == nil && binding.SameNamespace
}

func mapByCluster(ctx context.Context, c client.Client, operatorNamespace string, obj client.Object, database bool) []reconcile.Request {
	cluster, ok := obj.(*mongov1alpha1.MongoCluster)
	if !ok {
		return nil
	}
	if database {
		var list mongov1alpha1.MongoDatabaseList
		if err := c.List(ctx, &list); err != nil {
			return nil
		}
		var requests []reconcile.Request
		for i := range list.Items {
			item := &list.Items[i]
			if !clusterMatches(item.Namespace, operatorNamespace, item.Spec.ClusterRef, cluster) {
				continue
			}
			requests = append(requests, requestFor(item))
		}
		return requests
	}
	var list mongov1alpha1.MongoUserList
	if err := c.List(ctx, &list); err != nil {
		return nil
	}
	var requests []reconcile.Request
	for i := range list.Items {
		item := &list.Items[i]
		if !clusterMatches(item.Namespace, operatorNamespace, item.Spec.ClusterRef, cluster) {
			continue
		}
		requests = append(requests, requestFor(item))
	}
	return requests
}

func clusterMatches(objectNamespace, operatorNamespace string, ref mongov1alpha1.ClusterRef, cluster *mongov1alpha1.MongoCluster) bool {
	binding, err := validate.ResolveCluster(objectNamespace, operatorNamespace, ref)
	if err != nil {
		return false
	}
	return binding.Name == cluster.Name && binding.Namespace == cluster.Namespace
}

func mapByTenant(ctx context.Context, c client.Client, obj client.Object, database bool) []reconcile.Request {
	tenant, ok := obj.(*mongov1alpha1.MongoTenant)
	if !ok {
		return nil
	}
	var requests []reconcile.Request
	for _, namespace := range tenant.Spec.Namespaces {
		requests = append(requests, requestsInNamespace(ctx, c, namespace, database)...)
	}
	return requests
}

func requestsInNamespace(ctx context.Context, c client.Client, namespace string, database bool) []reconcile.Request {
	if database {
		var list mongov1alpha1.MongoDatabaseList
		if err := c.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return nil
		}
		requests := make([]reconcile.Request, 0, len(list.Items))
		for i := range list.Items {
			requests = append(requests, requestFor(&list.Items[i]))
		}
		return requests
	}
	var list mongov1alpha1.MongoUserList
	if err := c.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil
	}
	requests := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		requests = append(requests, requestFor(&list.Items[i]))
	}
	return requests
}

func requestFor(obj client.Object) reconcile.Request {
	return reconcile.Request{NamespacedName: types.NamespacedName{Namespace: obj.GetNamespace(), Name: obj.GetName()}}
}

func updateStatus(ctx context.Context, c client.Client, obj client.Object) error {
	return c.Status().Update(ctx, obj)
}

func ignoreNotFound(err error) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
