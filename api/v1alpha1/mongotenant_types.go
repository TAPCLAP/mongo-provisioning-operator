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

// TenantQuotas limits how many objects a namespace may create.
type TenantQuotas struct {
	// maxDatabases is the maximum number of MongoDatabase objects in each subject namespace
	// that reference a cluster in the operator namespace. SameNamespace objects are not counted.
	// +kubebuilder:validation:Minimum=0
	// +optional
	MaxDatabases *int32 `json:"maxDatabases,omitempty"`

	// maxUsers is the maximum number of MongoUser objects in each subject namespace
	// that reference a cluster in the operator namespace. SameNamespace objects are not counted.
	// +kubebuilder:validation:Minimum=0
	// +optional
	MaxUsers *int32 `json:"maxUsers,omitempty"`
}

// TenantAccess grants one namespace set a slice of one cluster.
type TenantAccess struct {
	// cluster is the MongoCluster name in the operator namespace.
	// +kubebuilder:validation:MinLength=1
	Cluster string `json:"cluster"`

	// databases names this access entry may create or grant.
	// +required
	Databases PatternRule `json:"databases"`

	// users names this access entry may create. The pattern matches spec.username, before any suffix.
	// +required
	Users PatternRule `json:"users"`

	// roles are the only built-in roles a user may grant.
	// +optional
	// +kubebuilder:validation:MaxItems=5
	Roles []BuiltInRole `json:"roles,omitempty"`
}

// MongoTenantSpec binds namespaces to clusters and name patterns.
type MongoTenantSpec struct {
	// namespaces are the only namespaces that may use this policy.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	Namespaces []string `json:"namespaces"`

	// quotas limit object counts. An omitted quota is unlimited.
	// +optional
	Quotas *TenantQuotas `json:"quotas,omitempty"`

	// access lists the clusters and name patterns this tenant may use.
	// +kubebuilder:validation:MinItems=1
	Access []TenantAccess `json:"access"`
}

// MongoTenantStatus reports databases that match the policy but have no MongoDatabase.
type MongoTenantStatus struct {
	// orphanDatabases are database names that match a pattern and have no MongoDatabase.
	// The operator never drops them.
	// +optional
	OrphanDatabases []string `json:"orphanDatabases,omitempty"`

	// conditions represent the current state of the MongoTenant resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=mgtenant
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// MongoTenant is the Schema for the mongotenants API.
type MongoTenant struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of MongoTenant
	// +required
	Spec MongoTenantSpec `json:"spec"`

	// status defines the observed state of MongoTenant
	// +optional
	Status MongoTenantStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// MongoTenantList contains a list of MongoTenant.
type MongoTenantList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []MongoTenant `json:"items"`
}

func init() {
	SchemeBuilder.Register(&MongoTenant{}, &MongoTenantList{})
}
