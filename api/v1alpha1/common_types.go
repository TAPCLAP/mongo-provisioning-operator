/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import "maps"

// NamespaceFrom selects the namespace of a referenced MongoCluster.
type NamespaceFrom string

const (
	// NamespaceFromOperator reads the MongoCluster from the operator namespace.
	NamespaceFromOperator NamespaceFrom = "OperatorNamespace"
	// NamespaceFromSame reads the MongoCluster from the same namespace as the object.
	NamespaceFromSame NamespaceFrom = "SameNamespace"
)

// ClusterRef names a MongoCluster and where to find it.
type ClusterRef struct {
	// name is the MongoCluster name.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// namespaceFrom is OperatorNamespace or SameNamespace.
	// OperatorNamespace reads the cluster from the operator namespace and applies MongoTenant.
	// SameNamespace reads the cluster from the same namespace as this object and does not apply MongoTenant.
	// Defaults to OperatorNamespace. The other namespace is not searched.
	// +kubebuilder:validation:Enum=OperatorNamespace;SameNamespace
	// +kubebuilder:default=OperatorNamespace
	// +optional
	NamespaceFrom NamespaceFrom `json:"namespaceFrom,omitempty"`
}

// AuthMechanism is the SCRAM mechanism stored for an account.
type AuthMechanism string

const (
	// AuthSCRAMSHA256 is SCRAM-SHA-256.
	AuthSCRAMSHA256 AuthMechanism = "SCRAM-SHA-256"
	// AuthSCRAMSHA1 is SCRAM-SHA-1.
	AuthSCRAMSHA1 AuthMechanism = "SCRAM-SHA-1"
)

// BuiltInRole is a database-scoped MongoDB role the operator can grant.
type BuiltInRole string

const (
	// RoleRead is the built-in read role.
	RoleRead BuiltInRole = "read"
	// RoleReadWrite is the built-in readWrite role.
	RoleReadWrite BuiltInRole = "readWrite"
	// RoleDBAdmin is the built-in dbAdmin role.
	RoleDBAdmin BuiltInRole = "dbAdmin"
	// RoleDBOwner is the built-in dbOwner role.
	RoleDBOwner BuiltInRole = "dbOwner"
	// RoleUserAdmin is the built-in userAdmin role.
	RoleUserAdmin BuiltInRole = "userAdmin"
)

// PatternType selects how tenant name rules are matched.
type PatternType string

const (
	// PatternGlob matches with * and ?.
	PatternGlob PatternType = "Glob"
	// PatternRegex matches a Go RE2 expression against the whole name.
	PatternRegex PatternType = "Regex"
)

// MongoMember is one server in a MongoDB deployment.
type MongoMember struct {
	// name is a stable identifier used in status and secret templates.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_.-]+$`
	Name string `json:"name"`

	// host is the DNS name or address the operator dials.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Host string `json:"host"`

	// port is the MongoDB port. Defaults to 27017.
	// +kubebuilder:default=27017
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port int32 `json:"port,omitempty"`

	// attributes are named values copied into secret templates and status.
	// A key matches ^[A-Za-z][A-Za-z0-9]{0,63}$. A value is at most 253 characters.
	// +kubebuilder:validation:MaxProperties=16
	// +kubebuilder:validation:XValidation:rule="self.all(k, k.matches('^[A-Za-z][A-Za-z0-9]{0,63}$') && size(self[k]) <= 253)",message="attribute keys must match ^[A-Za-z][A-Za-z0-9]{0,63}$ and values must be at most 253 characters"
	// +optional
	Attributes map[string]string `json:"attributes,omitempty"`
}

// AddressPort returns the configured port or 27017.
func (m MongoMember) AddressPort() int32 {
	if m.Port == 0 {
		return DefaultPort
	}
	return m.Port
}

// AttributesCopy returns a copy of attributes. It is nil when none are set.
func (m MongoMember) AttributesCopy() map[string]string {
	if len(m.Attributes) == 0 {
		return nil
	}
	out := make(map[string]string, len(m.Attributes))
	maps.Copy(out, m.Attributes)
	return out
}

// EndpointStatus is a member address recorded on a database or user.
type EndpointStatus struct {
	// name is the member name.
	Name string `json:"name"`

	// host is the member host.
	// +optional
	Host string `json:"host,omitempty"`

	// port is the member port. 27017 when the cluster omits it.
	// +optional
	Port int32 `json:"port,omitempty"`

	// attributes are copied from the cluster member.
	// +optional
	Attributes map[string]string `json:"attributes,omitempty"`
}

// CredentialsSecretRef points at a Secret in the same namespace as the MongoCluster.
type CredentialsSecretRef struct {
	// name is the Secret in the same namespace as the MongoCluster.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

const (
	// DefaultAdminUsernameKey is the Secret data key used when usernameKey is empty.
	DefaultAdminUsernameKey = "username"
	// DefaultAdminPasswordKey is the Secret data key used when passwordKey is empty.
	DefaultAdminPasswordKey = "password"
)

// AdminSecretRef points at the admin username and password in a Secret
// in the same namespace as the MongoCluster.
type AdminSecretRef struct {
	// name is the Secret in the same namespace as the MongoCluster.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// usernameKey is the data key for the admin username.
	// Empty means username.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[-._a-zA-Z0-9]+$`
	// +optional
	UsernameKey string `json:"usernameKey,omitempty"`

	// passwordKey is the data key for the admin password.
	// Empty means password.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[-._a-zA-Z0-9]+$`
	// +optional
	PasswordKey string `json:"passwordKey,omitempty"`
}

// UsernameKeyOrDefault returns usernameKey, or username when it is empty.
func (r AdminSecretRef) UsernameKeyOrDefault() string {
	if r.UsernameKey == "" {
		return DefaultAdminUsernameKey
	}
	return r.UsernameKey
}

// PasswordKeyOrDefault returns passwordKey, or password when it is empty.
func (r AdminSecretRef) PasswordKeyOrDefault() string {
	if r.PasswordKey == "" {
		return DefaultAdminPasswordKey
	}
	return r.PasswordKey
}

// ObjectKeyRef selects one key in a namespaced object next to the MongoCluster.
type ObjectKeyRef struct {
	// name is the object in the same namespace as the MongoCluster.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// key is the data key. Defaults to ca.crt.
	// +kubebuilder:default=ca.crt
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Key string `json:"key,omitempty"`
}

// KeyOrDefault returns key, or fallback when key is empty.
func (r *ObjectKeyRef) KeyOrDefault(fallback string) string {
	if r == nil || r.Key == "" {
		return fallback
	}
	return r.Key
}

// TLSMode controls the operator's own connection to MongoDB.
type TLSMode string

const (
	// TLSModeDisabled connects without TLS.
	TLSModeDisabled TLSMode = "Disabled"
	// TLSModeRequired requires TLS and verifies the server certificate.
	TLSModeRequired TLSMode = "Required"
	// TLSModeSkipVerify requires TLS and does not verify the server certificate.
	TLSModeSkipVerify TLSMode = "SkipVerify"
)

// ClusterTLS is the operator's TLS configuration for one MongoDB deployment.
type ClusterTLS struct {
	// mode is Disabled, Required, or SkipVerify. Defaults to Disabled.
	// +kubebuilder:validation:Enum=Disabled;Required;SkipVerify
	// +kubebuilder:default=Disabled
	// +optional
	Mode TLSMode `json:"mode,omitempty"`

	// caSecret holds a PEM bundle. key defaults to ca.crt.
	// It is trusted in addition to the system pool.
	// Allowed only when mode is Required. Mutually exclusive with caConfigMap.
	// +optional
	CASecret *ObjectKeyRef `json:"caSecret,omitempty"`

	// caConfigMap holds a PEM bundle in data or binaryData. key defaults to ca.crt.
	// It is trusted in addition to the system pool.
	// Allowed only when mode is Required. Mutually exclusive with caSecret.
	// +optional
	CAConfigMap *ObjectKeyRef `json:"caConfigMap,omitempty"`

	// clientSecret holds tls.crt and tls.key for mutual TLS.
	// Allowed when mode is Required or SkipVerify.
	// +optional
	ClientSecret *CredentialsSecretRef `json:"clientSecret,omitempty"`

	// serverName is the certificate name used for verification and SNI.
	// Empty uses each member host.
	// +kubebuilder:validation:MaxLength=253
	// +optional
	ServerName string `json:"serverName,omitempty"`
}

// Enabled reports whether the operator must open a TLS session.
func (t *ClusterTLS) Enabled() bool {
	return t != nil && t.Mode != "" && t.Mode != TLSModeDisabled
}

// PatternRule matches database or user names.
type PatternRule struct {
	// type is Glob or Regex. Defaults to Glob.
	// +kubebuilder:validation:Enum=Glob;Regex
	// +kubebuilder:default=Glob
	// +optional
	Type PatternType `json:"type,omitempty"`

	// patterns are tested until one matches.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	Patterns []string `json:"patterns"`
}

// NormalizedType returns Glob when type is empty.
func (p PatternRule) NormalizedType() PatternType {
	if p.Type == "" {
		return PatternGlob
	}
	return p.Type
}

// SecretURI controls how reserved URI and TLS_URI values are built.
type SecretURI struct {
	// dbName is the MongoDB URI path (default database for the driver).
	// Empty omits the path. Same pattern as role and database names.
	// Does not change authSource (always admin).
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_-]*$`
	DBName string `json:"dbName,omitempty"`
}

// SecretTLS selects which TLS query parameters are written into TLS_URI.
// Paths are locations inside the application pod, not operator Secret keys.
type SecretTLS struct {
	// caFile is the in-pod path written as tlsCAFile.
	// Empty uses /etc/ssl/certs/ca-certificates.crt.
	// +kubebuilder:default="/etc/ssl/certs/ca-certificates.crt"
	// +kubebuilder:validation:MaxLength=4096
	// +optional
	CAFile string `json:"caFile,omitempty"`

	// allowInvalidCertificates writes tlsAllowInvalidCertificates=true when true.
	// False or empty omits the parameter, so the driver verifies the server certificate.
	// +optional
	AllowInvalidCertificates *bool `json:"allowInvalidCertificates,omitempty"`

	// allowInvalidHostnames writes tlsAllowInvalidHostnames=true when true.
	// False or empty omits the parameter.
	// +optional
	AllowInvalidHostnames *bool `json:"allowInvalidHostnames,omitempty"`

	// insecure writes tlsInsecure=true and omits the allowInvalid parameters.
	// +optional
	Insecure *bool `json:"insecure,omitempty"`

	// certificateKeyFile is the in-pod client PEM written as tlsCertificateKeyFile.
	// Empty omits the parameter. The key password is never written into the URI.
	// +kubebuilder:validation:MaxLength=4096
	// +optional
	CertificateKeyFile string `json:"certificateKeyFile,omitempty"`
}

// CAFileOrDefault returns caFile or the default bundle path.
func (t *SecretTLS) CAFileOrDefault() string {
	if t == nil || t.CAFile == "" {
		return DefaultCAFile
	}
	return t.CAFile
}

// UsernameSuffix appends random characters to spec.username.
// The operator changes the suffix when it rotates the password.
type UsernameSuffix struct {
	// length is how many random characters are appended. Default 4.
	// The full account name stays within 64 characters.
	// +kubebuilder:default=4
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=60
	// +optional
	Length int32 `json:"length,omitempty"`
}
