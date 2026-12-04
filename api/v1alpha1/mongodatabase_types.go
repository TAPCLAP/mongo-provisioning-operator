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

// MongoDatabaseSpec defines a database to create on the current primary.
// The operator never drops the database.
type MongoDatabaseSpec struct {
	// clusterRef names the MongoCluster and the namespace to read it from.
	// +required
	ClusterRef ClusterRef `json:"clusterRef"`

	// name is the MongoDB database name. It is immutable.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_-]*$`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="name is immutable"
	Name string `json:"name"`
}

// MongoDatabaseStatus reports where the database was ensured.
type MongoDatabaseStatus struct {
	// appliedOn lists the primary name where the database was observed.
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

	// conditions represent the current state of the MongoDatabase resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=mgdb
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.clusterRef.name`
// +kubebuilder:printcolumn:name="Database",type=string,JSONPath=`.spec.name`
// +kubebuilder:printcolumn:name="Primary",type=string,JSONPath=`.status.primary.name`
// +kubebuilder:printcolumn:name="Members",type=string,JSONPath=`.status.memberNames`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// MongoDatabase is the Schema for the mongodatabases API.
type MongoDatabase struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of MongoDatabase
	// +required
	Spec MongoDatabaseSpec `json:"spec"`

	// status defines the observed state of MongoDatabase
	// +optional
	Status MongoDatabaseStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// MongoDatabaseList contains a list of MongoDatabase.
type MongoDatabaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []MongoDatabase `json:"items"`
}

func init() {
	SchemeBuilder.Register(&MongoDatabase{}, &MongoDatabaseList{})
}
