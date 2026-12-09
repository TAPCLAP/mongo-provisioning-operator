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

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PasswordSpec controls how the operator rotates an account by creating a second user.
// Retention is how long the previous user stays. It is valid only together with usernameSuffix.
// +kubebuilder:validation:XValidation:rule="!has(self.retention) || size(self.retention) == 0 || duration(self.retention) >= duration('5m')",message="retention must be at least 5m"
// +kubebuilder:validation:XValidation:rule="!has(self.rotateEvery) || size(self.rotateEvery) == 0 || duration(self.rotateEvery) > duration(has(self.retention) && size(self.retention) > 0 ? self.retention : '24h')",message="rotateEvery must be longer than retention"
type PasswordSpec struct {
	// retention is how long the previous user stays. Default 24h when usernameSuffix is set, minimum 5m.
	// +optional
	Retention string `json:"retention,omitempty"`

	// generation is incremented to rotate the password once.
	// Rotation requires usernameSuffix.
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=0
	// +optional
	Generation int32 `json:"generation,omitempty"`

	// rotateEvery rotates on a schedule. Empty means only generation bumps rotate.
	// Rotation requires usernameSuffix.
	// +optional
	RotateEvery string `json:"rotateEvery,omitempty"`
}

// RoleSpec is one built-in role on a database.
type RoleSpec struct {
	// database is the database that receives the role.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_-]*$`
	Database string `json:"database"`

	// role is read, readWrite, dbAdmin, dbOwner, or userAdmin.
	// +kubebuilder:validation:Enum=read;readWrite;dbAdmin;dbOwner;userAdmin
	Role BuiltInRole `json:"role"`
}

// SecretEntry expands one template for each cluster member.
type SecretEntry struct {
	// forEach is the collection to iterate. Only "members" is supported.
	// Inside the template, .Item.Index is the 1-based position in spec.members.
	// +kubebuilder:validation:Enum=members
	ForEach string `json:"forEach"`

	// key is a Go template that renders the Secret key.
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`

	// value is a Go template that renders the Secret value.
	// +optional
	Value string `json:"value"`
}

// SecretTemplate renders the application Secret next to the MongoUser.
type SecretTemplate struct {
	// name is the Secret name in the same namespace as the MongoUser.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// data maps Secret keys to Go templates.
	// USERNAME, PASSWORD, URI, TLS_URI and the *_PREVIOUS keys are reserved.
	// +optional
	Data map[string]string `json:"data,omitempty"`

	// entries expand additional keys for each cluster member.
	// +optional
	Entries []SecretEntry `json:"entries,omitempty"`

	// uri controls how reserved URI and TLS_URI are built.
	// +optional
	URI *SecretURI `json:"uri,omitempty"`

	// tls selects query parameters for .TLS_URI.
	// +optional
	TLS *SecretTLS `json:"tls,omitempty"`
}

// MongoUserSpec defines an account, its roles, and the Secret that publishes the password.
// Users are created in the admin database. Password rotation creates a second user with a new suffix.
// +kubebuilder:validation:XValidation:rule="has(self.usernameSuffix) || !has(self.password) || !has(self.password.rotateEvery) || size(self.password.rotateEvery) == 0",message="rotateEvery requires usernameSuffix"
// +kubebuilder:validation:XValidation:rule="has(self.usernameSuffix) || !has(self.password) || !has(self.password.retention) || size(self.password.retention) == 0",message="retention requires usernameSuffix"
// +kubebuilder:validation:XValidation:rule="has(self.usernameSuffix) || !has(self.password) || !has(self.password.generation) || self.password.generation <= 1",message="password generation changes require usernameSuffix"
// +kubebuilder:validation:XValidation:rule="!has(self.usernameSuffix) || size(self.username) + (self.usernameSuffix.length > 0 ? self.usernameSuffix.length : 4) <= 64",message="username plus the random suffix must be at most 64 characters"
// +kubebuilder:validation:XValidation:rule="(!has(self.usernameSuffix) && !has(oldSelf.usernameSuffix)) || (has(self.usernameSuffix) && has(oldSelf.usernameSuffix) && self.usernameSuffix.length == oldSelf.usernameSuffix.length)",message="usernameSuffix is immutable"
type MongoUserSpec struct {
	// clusterRef names the MongoCluster and the namespace to read it from.
	// +required
	ClusterRef ClusterRef `json:"clusterRef"`

	// username is the MongoDB account name, or the prefix when usernameSuffix is set.
	// It is immutable.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_-]*$`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="username is immutable"
	Username string `json:"username"`

	// usernameSuffix appends random letters and digits to username.
	// Omit it to use username as the account name. The password of that account is not rotated.
	// When set, a password rotation creates a new account with a different suffix.
	// +optional
	UsernameSuffix *UsernameSuffix `json:"usernameSuffix,omitempty"`

	// authMechanism is SCRAM-SHA-256 or SCRAM-SHA-1. Defaults to SCRAM-SHA-256.
	// It is immutable.
	// +kubebuilder:validation:Enum=SCRAM-SHA-256;SCRAM-SHA-1
	// +kubebuilder:default=SCRAM-SHA-256
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="authMechanism is immutable"
	// +optional
	AuthMechanism AuthMechanism `json:"authMechanism,omitempty"`

	// password configures generation and rotation. The password itself is never stored here.
	// +optional
	Password PasswordSpec `json:"password,omitempty"`

	// roles are reconciled to the account on admin.
	// +optional
	// +listType=atomic
	Roles []RoleSpec `json:"roles,omitempty"`

	// secret is the template for the application Secret.
	// +required
	Secret SecretTemplate `json:"secret"`
}

// PasswordStatus records rotation bookkeeping. It never contains the password.
type PasswordStatus struct {
	// generation is the spec.password.generation last applied.
	// +optional
	Generation int32 `json:"generation,omitempty"`

	// hash is the SHA-256 of the password applied to the current account.
	// +optional
	Hash string `json:"hash,omitempty"`

	// rotatedAt is the time of the last account rotation.
	// +optional
	RotatedAt *metav1.Time `json:"rotatedAt,omitempty"`

	// retainedUntil is when the previous account is dropped.
	// +optional
	RetainedUntil *metav1.Time `json:"retainedUntil,omitempty"`
}

// MongoUserStatus reports accounts and password rotation.
type MongoUserStatus struct {
	// username is the MongoDB account name chosen for this object.
	// +optional
	Username string `json:"username,omitempty"`

	// previousUsername is the account kept until retention expires.
	// +optional
	PreviousUsername string `json:"previousUsername,omitempty"`

	// appliedOn lists the primary name where the account was applied.
	// +optional
	AppliedOn []string `json:"appliedOn,omitempty"`

	// members lists cluster members with host, port, and attributes.
	// +optional
	// +listType=map
	// +listMapKey=name
	Members []EndpointStatus `json:"members,omitempty"`

	// memberNames is the comma-separated member names from members.
	// +optional
	MemberNames string `json:"memberNames,omitempty"`

	// primary is the selected primary at the last reconcile.
	// +optional
	Primary *EndpointStatus `json:"primary,omitempty"`

	// password holds rotation bookkeeping.
	// +optional
	Password PasswordStatus `json:"password,omitempty"`

	// conditions represent the current state of the MongoUser resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=mguser
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.clusterRef.name`
// +kubebuilder:printcolumn:name="User",type=string,JSONPath=`.status.username`
// +kubebuilder:printcolumn:name="Secret",type=string,JSONPath=`.spec.secret.name`
// +kubebuilder:printcolumn:name="Primary",type=string,JSONPath=`.status.primary.name`
// +kubebuilder:printcolumn:name="Members",type=string,JSONPath=`.status.memberNames`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// MongoUser is the Schema for the mongousers API.
type MongoUser struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of MongoUser
	// +required
	Spec MongoUserSpec `json:"spec"`

	// status defines the observed state of MongoUser
	// +optional
	Status MongoUserStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// MongoUserList contains a list of MongoUser.
type MongoUserList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []MongoUser `json:"items"`
}
