package validate

import (
	"fmt"
	"regexp"
	"unicode/utf8"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

const (
	maxAttributes           = 16
	maxAttributeValueLength = 253
)

var (
	serverNamePattern    = regexp.MustCompile(`^[A-Za-z0-9.:_-]+$`)
	attributeKeyPattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)
	secretDataKeyPattern = regexp.MustCompile(`^[-._a-zA-Z0-9]+$`)
)

// Cluster checks structural rules that do not need other objects.
func Cluster(obj *mongov1alpha1.MongoCluster) error {
	if err := checkAdminSecret(obj.Spec.CredentialsSecret); err != nil {
		return err
	}
	if len(obj.Spec.Members) == 0 {
		return fmt.Errorf("at least one member is required")
	}
	if obj.Spec.ReplicaSet == "" && len(obj.Spec.Members) != 1 {
		return fmt.Errorf("a standalone cluster has exactly one member")
	}
	names := map[string]struct{}{}
	for _, member := range obj.Spec.Members {
		if _, ok := names[member.Name]; ok {
			return fmt.Errorf("duplicate member name %q", member.Name)
		}
		names[member.Name] = struct{}{}
		if member.Host == "" {
			return fmt.Errorf("member %q host is required", member.Name)
		}
		if err := checkAttributes(member); err != nil {
			return err
		}
	}
	return checkClusterTLS(obj.Spec.TLS)
}

func checkAdminSecret(ref mongov1alpha1.AdminSecretRef) error {
	if ref.Name == "" {
		return fmt.Errorf("credentialsSecret.name is required")
	}
	if err := checkSecretDataKey("credentialsSecret.usernameKey", ref.UsernameKey); err != nil {
		return err
	}
	if err := checkSecretDataKey("credentialsSecret.passwordKey", ref.PasswordKey); err != nil {
		return err
	}
	if ref.UsernameKeyOrDefault() == ref.PasswordKeyOrDefault() {
		return fmt.Errorf("credentialsSecret.usernameKey and credentialsSecret.passwordKey must name different keys")
	}
	return nil
}

func checkSecretDataKey(field, key string) error {
	if key == "" {
		return nil
	}
	if len(key) > 253 || !secretDataKeyPattern.MatchString(key) {
		return fmt.Errorf("%s is invalid", field)
	}
	return nil
}

func checkAttributes(member mongov1alpha1.MongoMember) error {
	if len(member.Attributes) > maxAttributes {
		return fmt.Errorf("member %q has more than %d attributes", member.Name, maxAttributes)
	}
	for key, value := range member.Attributes {
		if !attributeKeyPattern.MatchString(key) {
			return fmt.Errorf("member %q attribute key %q is invalid", member.Name, key)
		}
		if utf8.RuneCountInString(value) > maxAttributeValueLength {
			return fmt.Errorf("member %q attribute %q exceeds %d characters", member.Name, key, maxAttributeValueLength)
		}
	}
	return nil
}

func checkClusterTLS(tlsConfig *mongov1alpha1.ClusterTLS) error {
	if tlsConfig == nil || !tlsConfig.Enabled() {
		if tlsConfig != nil && (tlsConfig.CASecret != nil || tlsConfig.CAConfigMap != nil || tlsConfig.ClientSecret != nil || tlsConfig.ServerName != "") {
			return fmt.Errorf("tls caSecret, caConfigMap, clientSecret, and serverName require mode Required or SkipVerify")
		}
		return nil
	}
	if tlsConfig.Mode != mongov1alpha1.TLSModeRequired && tlsConfig.Mode != mongov1alpha1.TLSModeSkipVerify {
		return fmt.Errorf("tls.mode must be Disabled, Required, or SkipVerify")
	}
	if tlsConfig.CASecret != nil && tlsConfig.CAConfigMap != nil {
		return fmt.Errorf("tls.caSecret and tls.caConfigMap are mutually exclusive")
	}
	if err := checkCARef("tls.caSecret", tlsConfig.Mode, tlsConfig.CASecret); err != nil {
		return err
	}
	if err := checkCARef("tls.caConfigMap", tlsConfig.Mode, tlsConfig.CAConfigMap); err != nil {
		return err
	}
	if tlsConfig.ClientSecret != nil && tlsConfig.ClientSecret.Name == "" {
		return fmt.Errorf("tls.clientSecret.name is required")
	}
	if tlsConfig.ServerName != "" && !serverNamePattern.MatchString(tlsConfig.ServerName) {
		return fmt.Errorf("tls.serverName is invalid")
	}
	return nil
}

func checkCARef(field string, mode mongov1alpha1.TLSMode, ref *mongov1alpha1.ObjectKeyRef) error {
	if ref == nil {
		return nil
	}
	if mode != mongov1alpha1.TLSModeRequired {
		return fmt.Errorf("%s is only used when mode is Required", field)
	}
	if ref.Name == "" {
		return fmt.Errorf("%s.name is required", field)
	}
	if ref.Key != "" && !serverNamePattern.MatchString(ref.Key) {
		return fmt.Errorf("%s.key is invalid", field)
	}
	return nil
}

// Tenant checks patterns and the built-in role allowlist.
func Tenant(obj *mongov1alpha1.MongoTenant) error {
	if len(obj.Spec.Namespaces) == 0 {
		return fmt.Errorf("at least one namespace is required")
	}
	if len(obj.Spec.Access) == 0 {
		return fmt.Errorf("at least one access entry is required")
	}
	for i, access := range obj.Spec.Access {
		if access.Cluster == "" {
			return fmt.Errorf("access[%d].cluster is required", i)
		}
		if err := checkPatterns(access.Databases); err != nil {
			return fmt.Errorf("access[%d].databases: %w", i, err)
		}
		if err := checkPatterns(access.Users); err != nil {
			return fmt.Errorf("access[%d].users: %w", i, err)
		}
		for _, role := range access.Roles {
			if !RoleAllowed(role) {
				return fmt.Errorf("access[%d] role %q is forbidden", i, role)
			}
		}
	}
	return nil
}

func checkPatterns(rule mongov1alpha1.PatternRule) error {
	if len(rule.Patterns) == 0 {
		return fmt.Errorf("at least one pattern is required")
	}
	for _, pattern := range rule.Patterns {
		if _, err := Match(mongov1alpha1.PatternRule{Type: rule.NormalizedType(), Patterns: []string{pattern}}, "placeholder"); err != nil {
			return err
		}
	}
	return nil
}

// SecretTLS checks that insecure is not combined with the allowInvalid flags.
func SecretTLS(tlsSpec *mongov1alpha1.SecretTLS) error {
	if tlsSpec == nil || !boolValue(tlsSpec.Insecure) {
		return nil
	}
	if boolValue(tlsSpec.AllowInvalidCertificates) || boolValue(tlsSpec.AllowInvalidHostnames) {
		return fmt.Errorf("secret.tls.insecure cannot be combined with allowInvalidCertificates or allowInvalidHostnames")
	}
	return nil
}

func boolValue(v *bool) bool {
	return v != nil && *v
}
