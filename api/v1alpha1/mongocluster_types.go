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

// MongoClusterSpec defines one existing standalone or replica set.
// An empty replicaSet means standalone and requires exactly one member.
// The operator finds the writable primary itself. Members are not marked primary in spec.
// +kubebuilder:validation:XValidation:rule="has(self.replicaSet) && size(self.replicaSet) > 0 || size(self.members) == 1",message="a standalone cluster has exactly one member"
type MongoClusterSpec struct {
	// members are the mongod servers the operator dials.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	Members []MongoMember `json:"members"`

	// replicaSet is the replica set name. Empty means a standalone with one member.
	// The operator checks hello.setName against this value.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9._-]+$`
	// +optional
	ReplicaSet string `json:"replicaSet,omitempty"`

	// credentialsSecret names the Secret with the admin username and password.
	// usernameKey and passwordKey select the data keys. They default to username and password.
	// The account authenticates against admin.
	// +required
	CredentialsSecret AdminSecretRef `json:"credentialsSecret"`

	// tls configures the operator connection to MongoDB. Omitted or Disabled is plaintext.
	// This does not change the URI written for applications.
	// +optional
	TLS *ClusterTLS `json:"tls,omitempty"`
}

// PrimaryStatus is the member currently selected as primary.
type PrimaryStatus struct {
	// name is the member name.
	// +optional
	Name string `json:"name,omitempty"`
	// host is the member host.
	// +optional
	Host string `json:"host,omitempty"`
	// port is the member port.
	// +optional
	Port int32 `json:"port,omitempty"`
}

// MemberStatus is the last hello probe of one member.
type MemberStatus struct {
	// name is the member name.
	Name string `json:"name"`
	// reachable is true when the probe connected.
	Reachable bool `json:"reachable"`
	// writablePrimary is hello.isWritablePrimary.
	// +optional
	WritablePrimary bool `json:"writablePrimary,omitempty"`
	// secondary is hello.secondary.
	// +optional
	Secondary bool `json:"secondary,omitempty"`
	// arbiter is hello.arbiterOnly.
	// +optional
	Arbiter bool `json:"arbiter,omitempty"`
	// setName is hello.setName.
	// +optional
	SetName string `json:"setName,omitempty"`
	// mongos is true when hello reports isdbgrid.
	// +optional
	Mongos bool `json:"mongos,omitempty"`
	// message explains a probe failure.
	// +optional
	Message string `json:"message,omitempty"`
}

// MongoClusterStatus is the observed primary and member health.
type MongoClusterStatus struct {
	// primary is the selected writable member, when one could be chosen.
	// +optional
	Primary *PrimaryStatus `json:"primary,omitempty"`

	// members contains one entry per spec member.
	// +optional
	// +listType=map
	// +listMapKey=name
	Members []MemberStatus `json:"members,omitempty"`

	// memberNames is the comma-separated member names from members.
	// +optional
	MemberNames string `json:"memberNames,omitempty"`

	// conditions represent the current state of the MongoCluster resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=mgcluster
// +kubebuilder:printcolumn:name="Primary",type=string,JSONPath=`.status.primary.name`
// +kubebuilder:printcolumn:name="Members",type=string,JSONPath=`.status.memberNames`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// MongoCluster is the Schema for the mongoclusters API.
type MongoCluster struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of MongoCluster
	// +required
	Spec MongoClusterSpec `json:"spec"`

	// status defines the observed state of MongoCluster
	// +optional
	Status MongoClusterStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// MongoClusterList contains a list of MongoCluster.
type MongoClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []MongoCluster `json:"items"`
}
