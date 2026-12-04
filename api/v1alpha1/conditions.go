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

const (
	// ConditionReady is True when the object is fully applied.
	ConditionReady = "Ready"
	// ConditionApplied is True when the desired state has been written on the primary.
	ConditionApplied = "Applied"
	// ConditionRolesDrift is True when roles could not be converged.
	ConditionRolesDrift = "RolesDrift"
	// ConditionSecretSynced is True when the application Secret matches the template.
	ConditionSecretSynced = "SecretSynced"
	// ConditionNoPrimary is True when no member is a writable primary.
	ConditionNoPrimary = "NoPrimary"
	// ConditionSplitBrain is True when more than one member looks like the primary.
	ConditionSplitBrain = "SplitBrain"
	// ConditionRotationInProgress is True while a previous account is still retained.
	ConditionRotationInProgress = "RotationInProgress"
	// ConditionDegraded is True when a required write failed.
	ConditionDegraded = "Degraded"
	// ConditionAuthorized is True when the object may use its cluster.
	// OperatorNamespace references pass MongoTenant. SameNamespace references do not use a tenant.
	ConditionAuthorized = "Authorized"
	// ConditionSecretMissing is True when an existing account has no password in the Secret.
	ConditionSecretMissing = "SecretMissing"

	// UserFinalizer drops MongoDB accounts before the MongoUser object is removed.
	UserFinalizer = "mongo-provisioning.tapclap.com/user-cleanup"

	// AnnotationPasswordHash stores the SHA-256 of the password written by the operator.
	AnnotationPasswordHash = "mongo-provisioning.tapclap.com/password-hash"
	// AnnotationPreviousDiscardAfter is the RFC3339 time when the retained account is dropped.
	AnnotationPreviousDiscardAfter = "mongo-provisioning.tapclap.com/previous-discard-after"
	// AnnotationPendingUsername is the account name being created during a rotation.
	AnnotationPendingUsername = "mongo-provisioning.tapclap.com/pending-username"

	// SecretKeyUsername is the reserved Secret key that holds the current account name.
	SecretKeyUsername = "USERNAME"
	// SecretKeyPassword is the reserved Secret key that holds the current password.
	SecretKeyPassword = "PASSWORD"
	// SecretKeyURI is the reserved Secret key that holds the current connection URI.
	SecretKeyURI = "URI"
	// SecretKeyTLSURI is the reserved Secret key that holds the current TLS connection URI.
	SecretKeyTLSURI = "TLS_URI"
	// SecretKeyUsernamePrevious is the reserved Secret key that holds the retained account name.
	SecretKeyUsernamePrevious = "USERNAME_PREVIOUS"
	// SecretKeyPasswordPrevious is the reserved Secret key that holds the retained password.
	SecretKeyPasswordPrevious = "PASSWORD_PREVIOUS"
	// SecretKeyURIPrevious is the reserved Secret key that holds the retained connection URI.
	SecretKeyURIPrevious = "URI_PREVIOUS"
	// SecretKeyTLSURIPrevious is the reserved Secret key that holds the retained TLS connection URI.
	SecretKeyTLSURIPrevious = "TLS_URI_PREVIOUS"

	// ManagedByLabel marks Secrets written by the operator.
	ManagedByLabel = "app.kubernetes.io/managed-by"
	// ManagedByValue is the managed-by label value.
	ManagedByValue = "mongo-provisioning-operator"

	// DefaultPasswordRetention is used when a rotating user omits spec.password.retention.
	DefaultPasswordRetention = "24h"
	// MinPasswordRetention is the shortest allowed retention window.
	MinPasswordRetention = "5m"
	// DefaultUsernameSuffixLength is used when usernameSuffix omits length.
	DefaultUsernameSuffixLength = 4
	// MaxAccountLength is the maximum full MongoDB user name.
	MaxAccountLength = 64
	// DefaultCAFile is the in-pod CA bundle written into TLS_URI when caFile is empty.
	DefaultCAFile = "/etc/ssl/certs/ca-certificates.crt"
	// MarkerCollection is created so a new database appears in listDatabases.
	MarkerCollection = "_mongo_provisioning"
	// AuthDatabase is the database that stores provisioned users.
	AuthDatabase = "admin"
	// DefaultPort is the MongoDB port.
	DefaultPort int32 = 27017
)
