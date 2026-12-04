package validate

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

// Database checks tenant policy before a database is created.
func Database(ctx context.Context, c client.Client, operatorNamespace string, obj *mongov1alpha1.MongoDatabase, creating bool) error {
	if !ValidName(obj.Spec.Name, 64) || DatabaseDenied(obj.Spec.Name) {
		return fmt.Errorf("invalid database name %q", obj.Spec.Name)
	}
	binding, err := ResolveCluster(obj.Namespace, operatorNamespace, obj.Spec.ClusterRef)
	if err != nil {
		return err
	}
	cluster, err := loadCluster(ctx, c, binding.Namespace, binding.Name)
	if err != nil {
		return err
	}
	if err := Cluster(cluster); err != nil {
		return err
	}
	if binding.SameNamespace {
		return nil
	}
	tenants, err := loadTenants(ctx, c, operatorNamespace)
	if err != nil {
		return err
	}
	if err := authorizeDatabase(tenants, obj.Namespace, binding.Name, obj.Spec.Name); err != nil {
		return err
	}
	return checkQuota(ctx, c, tenants, obj.Namespace, binding.Name, true, creating)
}

// User checks tenant policy before an account is created or changed.
func User(ctx context.Context, c client.Client, operatorNamespace string, obj, old *mongov1alpha1.MongoUser, creating bool) error {
	if !ValidName(obj.Spec.Username, 64) {
		return fmt.Errorf("invalid username %q", obj.Spec.Username)
	}
	suffix, err := UsernameSuffixLength(obj.Spec.UsernameSuffix)
	if err != nil {
		return err
	}
	if suffix > 0 && len(obj.Spec.Username)+suffix > mongov1alpha1.MaxAccountLength {
		return fmt.Errorf("username plus usernameSuffix.length must be at most %d characters", mongov1alpha1.MaxAccountLength)
	}
	if obj.Spec.Secret.Name == "" {
		return fmt.Errorf("secret.name is required")
	}
	if err := SecretTLS(obj.Spec.Secret.TLS); err != nil {
		return err
	}
	mechanism := obj.Spec.AuthMechanism
	if mechanism == "" {
		mechanism = mongov1alpha1.AuthSCRAMSHA256
	}
	if mechanism != mongov1alpha1.AuthSCRAMSHA256 && mechanism != mongov1alpha1.AuthSCRAMSHA1 {
		return fmt.Errorf("unsupported auth mechanism %q", mechanism)
	}
	if suffix == 0 {
		if obj.Spec.Password.RotateEvery != "" || obj.Spec.Password.Retention != "" || obj.Spec.Password.Generation > 1 {
			return fmt.Errorf("password rotation requires usernameSuffix")
		}
	} else {
		retention, err := ParseRetention(obj.Spec.Password.Retention)
		if err != nil {
			return err
		}
		if _, err := ParseRotateEvery(obj.Spec.Password.RotateEvery, retention); err != nil {
			return err
		}
	}
	if old != nil {
		if err := immutableUser(old, obj); err != nil {
			return err
		}
	}
	for _, role := range obj.Spec.Roles {
		if !ValidName(role.Database, 64) || DatabaseDenied(role.Database) {
			return fmt.Errorf("invalid role database %q", role.Database)
		}
		if !RoleAllowed(role.Role) {
			return fmt.Errorf("role %q is forbidden", role.Role)
		}
	}
	binding, err := ResolveCluster(obj.Namespace, operatorNamespace, obj.Spec.ClusterRef)
	if err != nil {
		return err
	}
	cluster, err := loadCluster(ctx, c, binding.Namespace, binding.Name)
	if err != nil {
		return err
	}
	if err := Cluster(cluster); err != nil {
		return err
	}
	if binding.SameNamespace {
		return nil
	}
	tenants, err := loadTenants(ctx, c, operatorNamespace)
	if err != nil {
		return err
	}
	if err := authorizeUser(tenants, obj, binding.Name); err != nil {
		return err
	}
	return checkQuota(ctx, c, tenants, obj.Namespace, binding.Name, false, creating)
}

func immutableUser(old, obj *mongov1alpha1.MongoUser) error {
	if old.Spec.Username != obj.Spec.Username {
		return fmt.Errorf("username is immutable")
	}
	oldSuffix, err := UsernameSuffixLength(old.Spec.UsernameSuffix)
	if err != nil {
		return err
	}
	newSuffix, err := UsernameSuffixLength(obj.Spec.UsernameSuffix)
	if err != nil {
		return err
	}
	if (old.Spec.UsernameSuffix == nil) != (obj.Spec.UsernameSuffix == nil) || oldSuffix != newSuffix {
		return fmt.Errorf("usernameSuffix is immutable")
	}
	if mechanism(old.Spec.AuthMechanism) != mechanism(obj.Spec.AuthMechanism) {
		return fmt.Errorf("authMechanism is immutable")
	}
	if obj.Spec.Password.Generation < old.Spec.Password.Generation {
		return fmt.Errorf("password.generation cannot decrease")
	}
	if old.Spec.UsernameSuffix == nil && obj.Spec.Password.Generation != old.Spec.Password.Generation {
		return fmt.Errorf("password generation changes require usernameSuffix")
	}
	return nil
}

func mechanism(value mongov1alpha1.AuthMechanism) mongov1alpha1.AuthMechanism {
	if value == "" {
		return mongov1alpha1.AuthSCRAMSHA256
	}
	return value
}

func loadCluster(ctx context.Context, c client.Client, namespace, name string) (*mongov1alpha1.MongoCluster, error) {
	var cluster mongov1alpha1.MongoCluster
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &cluster); err != nil {
		return nil, fmt.Errorf("get cluster %s/%s: %w", namespace, name, err)
	}
	return &cluster, nil
}

func loadTenants(ctx context.Context, c client.Client, operatorNamespace string) ([]mongov1alpha1.MongoTenant, error) {
	var list mongov1alpha1.MongoTenantList
	if err := c.List(ctx, &list, client.InNamespace(operatorNamespace)); err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	return list.Items, nil
}

func authorizeDatabase(tenants []mongov1alpha1.MongoTenant, namespace, cluster, name string) error {
	for _, tenant := range tenants {
		if !slices.Contains(tenant.Spec.Namespaces, namespace) {
			continue
		}
		for _, access := range tenant.Spec.Access {
			if access.Cluster != cluster {
				continue
			}
			ok, err := Match(access.Databases, name)
			if err != nil {
				return err
			}
			if ok {
				return nil
			}
		}
	}
	return fmt.Errorf("namespace %s cannot create database %s on cluster %s", namespace, name, cluster)
}

func authorizeUser(tenants []mongov1alpha1.MongoTenant, obj *mongov1alpha1.MongoUser, clusterName string) error {
	var matched []mongov1alpha1.TenantAccess
	for _, tenant := range tenants {
		if !slices.Contains(tenant.Spec.Namespaces, obj.Namespace) {
			continue
		}
		for _, access := range tenant.Spec.Access {
			if access.Cluster != clusterName {
				continue
			}
			ok, err := Match(access.Users, obj.Spec.Username)
			if err != nil {
				return err
			}
			if ok {
				matched = append(matched, access)
			}
		}
	}
	if len(matched) == 0 {
		return fmt.Errorf("namespace %s cannot create user %s on cluster %s", obj.Namespace, obj.Spec.Username, clusterName)
	}
	for _, role := range obj.Spec.Roles {
		if err := authorizeRole(matched, role); err != nil {
			return err
		}
	}
	return nil
}

func authorizeRole(matched []mongov1alpha1.TenantAccess, role mongov1alpha1.RoleSpec) error {
	for _, access := range matched {
		ok, err := Match(access.Databases, role.Database)
		if err != nil {
			return err
		}
		if !ok || !slices.Contains(access.Roles, role.Role) {
			continue
		}
		return nil
	}
	return fmt.Errorf("role %s on %s is not allowed", role.Role, role.Database)
}

func checkQuota(ctx context.Context, c client.Client, tenants []mongov1alpha1.MongoTenant, namespace, cluster string, database bool, creating bool) error {
	unlimited := false
	var max *int32
	for _, tenant := range tenants {
		if !slices.Contains(tenant.Spec.Namespaces, namespace) || !tenantAllowsCluster(tenant, cluster) {
			continue
		}
		var ptr *int32
		if tenant.Spec.Quotas != nil {
			if database {
				ptr = tenant.Spec.Quotas.MaxDatabases
			} else {
				ptr = tenant.Spec.Quotas.MaxUsers
			}
		}
		if ptr == nil {
			unlimited = true
			continue
		}
		if max == nil || *ptr > *max {
			value := *ptr
			max = &value
		}
	}
	if unlimited || max == nil {
		return nil
	}
	count, err := countObjects(ctx, c, namespace, database)
	if err != nil {
		return err
	}
	if creating && count >= int(*max) {
		return fmt.Errorf("quota exceeded")
	}
	if !creating && count > int(*max) {
		return fmt.Errorf("quota exceeded")
	}
	return nil
}

func countObjects(ctx context.Context, c client.Client, namespace string, database bool) (int, error) {
	if database {
		var list mongov1alpha1.MongoDatabaseList
		if err := c.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return 0, err
		}
		count := 0
		for i := range list.Items {
			if CountsTowardQuota(list.Items[i].Spec.ClusterRef) {
				count++
			}
		}
		return count, nil
	}
	var list mongov1alpha1.MongoUserList
	if err := c.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return 0, err
	}
	count := 0
	for i := range list.Items {
		if CountsTowardQuota(list.Items[i].Spec.ClusterRef) {
			count++
		}
	}
	return count, nil
}

func tenantAllowsCluster(tenant mongov1alpha1.MongoTenant, cluster string) bool {
	for _, access := range tenant.Spec.Access {
		if access.Cluster == cluster {
			return true
		}
	}
	return false
}
