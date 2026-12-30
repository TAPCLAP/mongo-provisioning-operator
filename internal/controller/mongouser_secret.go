package controller

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	db "github.com/tapclap/mongo-provisioning-operator/internal/mongo"
	"github.com/tapclap/mongo-provisioning-operator/internal/password"
	"github.com/tapclap/mongo-provisioning-operator/internal/secrettpl"
)

type appSecret struct {
	found           bool
	password        string
	previous        string
	pendingUsername string
	retainedUntil   time.Time
	resource        *corev1.Secret
}

func (r *MongoUserReconciler) readAppSecret(ctx context.Context, user *mongov1alpha1.MongoUser) (appSecret, error) {
	var secret corev1.Secret
	err := r.access().reader().Get(ctx, types.NamespacedName{Namespace: user.Namespace, Name: user.Spec.Secret.Name}, &secret)
	if apierrors.IsNotFound(err) {
		return appSecret{}, nil
	}
	if err != nil {
		return appSecret{}, err
	}
	out := appSecret{
		found:           true,
		password:        string(secret.Data[mongov1alpha1.SecretKeyPassword]),
		previous:        string(secret.Data[mongov1alpha1.SecretKeyPasswordPrevious]),
		pendingUsername: secret.Annotations[mongov1alpha1.AnnotationPendingUsername],
		resource:        secret.DeepCopy(),
	}
	if raw := secret.Annotations[mongov1alpha1.AnnotationPreviousDiscardAfter]; raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			out.retainedUntil = parsed
		}
	}
	return out, nil
}

func (r *MongoUserReconciler) writeAppSecret(ctx context.Context, user *mongov1alpha1.MongoUser, rendered map[string]string, hash, pending string, retainedUntil time.Time) error {
	key := types.NamespacedName{Namespace: user.Namespace, Name: user.Spec.Secret.Name}
	var secret corev1.Secret
	err := r.access().reader().Get(ctx, key, &secret)
	create := apierrors.IsNotFound(err)
	if err != nil && !create {
		return err
	}
	renderedData := make(map[string][]byte, len(rendered))
	for name, value := range rendered {
		renderedData[name] = []byte(value)
	}
	discard := ""
	if !retainedUntil.IsZero() {
		discard = retainedUntil.UTC().Format(time.RFC3339)
	}
	if !create && secretMatches(&secret, renderedData, hash, pending, discard) {
		return nil
	}
	if create {
		secret = corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}}
	}
	if err := controllerutil.SetControllerReference(user, &secret, r.Scheme); err != nil {
		return err
	}
	if secret.Labels == nil {
		secret.Labels = map[string]string{}
	}
	secret.Labels[mongov1alpha1.ManagedByLabel] = mongov1alpha1.ManagedByValue
	if secret.Annotations == nil {
		secret.Annotations = map[string]string{}
	}
	secret.Annotations[mongov1alpha1.AnnotationPasswordHash] = hash
	if pending == "" {
		delete(secret.Annotations, mongov1alpha1.AnnotationPendingUsername)
	} else {
		secret.Annotations[mongov1alpha1.AnnotationPendingUsername] = pending
	}
	if retainedUntil.IsZero() {
		delete(secret.Annotations, mongov1alpha1.AnnotationPreviousDiscardAfter)
	} else {
		secret.Annotations[mongov1alpha1.AnnotationPreviousDiscardAfter] = discard
	}
	secret.Type = corev1.SecretTypeOpaque
	secret.Data = renderedData
	if create {
		return r.Create(ctx, &secret)
	}
	return r.Update(ctx, &secret)
}

func secretMatches(secret *corev1.Secret, data map[string][]byte, hash, pending, discard string) bool {
	if secret.Annotations[mongov1alpha1.AnnotationPasswordHash] != hash {
		return false
	}
	if secret.Annotations[mongov1alpha1.AnnotationPendingUsername] != pending {
		return false
	}
	if secret.Annotations[mongov1alpha1.AnnotationPreviousDiscardAfter] != discard {
		return false
	}
	if len(secret.Data) != len(data) {
		return false
	}
	for key, value := range data {
		if string(secret.Data[key]) != string(value) {
			return false
		}
	}
	return true
}

func (r *MongoUserReconciler) deleteAppSecret(ctx context.Context, user *mongov1alpha1.MongoUser) error {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: user.Spec.Secret.Name, Namespace: user.Namespace}}
	return ignoreNotFound(r.Delete(ctx, secret))
}

func renderSecret(user *mongov1alpha1.MongoUser, target resolved, plan password.Output, username, previousUsername string) (map[string]string, error) {
	mechanism := user.Spec.AuthMechanism
	if mechanism == "" {
		mechanism = mongov1alpha1.AuthSCRAMSHA256
	}
	arbiters := db.Arbiters(target.Cluster.Status.Members)
	dbName := ""
	if user.Spec.Secret.URI != nil {
		dbName = user.Spec.Secret.URI.DBName
	}
	currentURI := db.BuildURI(username, plan.Password, target.Cluster.Spec.Members, arbiters, target.Cluster.Spec.ReplicaSet, mechanism, dbName, user.Spec.Secret.TLS, false)
	currentTLS := db.BuildURI(username, plan.Password, target.Cluster.Spec.Members, arbiters, target.Cluster.Spec.ReplicaSet, mechanism, dbName, user.Spec.Secret.TLS, true)
	uriNoCreds := db.BuildURI("", "", target.Cluster.Spec.Members, arbiters, target.Cluster.Spec.ReplicaSet, mechanism, dbName, user.Spec.Secret.TLS, false)
	tlsNoCreds := db.BuildURI("", "", target.Cluster.Spec.Members, arbiters, target.Cluster.Spec.ReplicaSet, mechanism, dbName, user.Spec.Secret.TLS, true)
	var previousURI, previousTLS string
	if previousUsername != "" && plan.PreviousPassword != "" {
		previousURI = db.BuildURI(previousUsername, plan.PreviousPassword, target.Cluster.Spec.Members, arbiters, target.Cluster.Spec.ReplicaSet, mechanism, dbName, user.Spec.Secret.TLS, false)
		previousTLS = db.BuildURI(previousUsername, plan.PreviousPassword, target.Cluster.Spec.Members, arbiters, target.Cluster.Spec.ReplicaSet, mechanism, dbName, user.Spec.Secret.TLS, true)
	}
	data := secrettpl.Data{
		Username:         username,
		Password:         plan.Password,
		PreviousUsername: previousUsername,
		PreviousPassword: plan.PreviousPassword,
		AuthDatabase:     mongov1alpha1.AuthDatabase,
		AuthMechanism:    string(mechanism),
		ReplicaSet:       target.Cluster.Spec.ReplicaSet,
		Cluster:          target.Cluster.Name,
		Primary:          endpointFromMember(target.Primary, target.Cluster),
		Members:          memberEndpoints(target.Cluster),
		URI:              currentURI,
		TLS_URI:          currentTLS,
		PreviousURI:      previousURI,
		PreviousTLS_URI:  previousTLS,
		URINoCreds:       uriNoCreds,
		TLS_URINoCreds:   tlsNoCreds,
	}
	entries := make([]secrettpl.Entry, 0, len(user.Spec.Secret.Entries))
	for _, entry := range user.Spec.Secret.Entries {
		entries = append(entries, secrettpl.Entry{ForEach: entry.ForEach, Key: entry.Key, Value: entry.Value})
	}
	rendered, err := secrettpl.Render(user.Spec.Secret.Data, entries, data)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{
		mongov1alpha1.SecretKeyUsername,
		mongov1alpha1.SecretKeyPassword,
		mongov1alpha1.SecretKeyURI,
		mongov1alpha1.SecretKeyTLSURI,
		mongov1alpha1.SecretKeyUsernamePrevious,
		mongov1alpha1.SecretKeyPasswordPrevious,
		mongov1alpha1.SecretKeyURIPrevious,
		mongov1alpha1.SecretKeyTLSURIPrevious,
	} {
		delete(rendered, key)
	}
	rendered[mongov1alpha1.SecretKeyUsername] = username
	rendered[mongov1alpha1.SecretKeyPassword] = plan.Password
	rendered[mongov1alpha1.SecretKeyURI] = currentURI
	rendered[mongov1alpha1.SecretKeyTLSURI] = currentTLS
	if previousUsername != "" && plan.PreviousPassword != "" {
		rendered[mongov1alpha1.SecretKeyUsernamePrevious] = previousUsername
		rendered[mongov1alpha1.SecretKeyPasswordPrevious] = plan.PreviousPassword
		rendered[mongov1alpha1.SecretKeyURIPrevious] = previousURI
		rendered[mongov1alpha1.SecretKeyTLSURIPrevious] = previousTLS
	}
	return rendered, nil
}

func memberEndpoints(cluster *mongov1alpha1.MongoCluster) []secrettpl.Endpoint {
	out := make([]secrettpl.Endpoint, 0, len(cluster.Spec.Members))
	for i, member := range cluster.Spec.Members {
		out = append(out, secrettpl.Endpoint{
			Name:       member.Name,
			Host:       member.Host,
			Port:       member.AddressPort(),
			Index:      i + 1,
			Attributes: member.AttributesCopy(),
		})
	}
	return out
}

func endpointFromMember(member *mongov1alpha1.MongoMember, cluster *mongov1alpha1.MongoCluster) secrettpl.Endpoint {
	if member == nil {
		return secrettpl.Endpoint{}
	}
	index := 0
	for i, item := range cluster.Spec.Members {
		if item.Name == member.Name {
			index = i + 1
			break
		}
	}
	return secrettpl.Endpoint{
		Name:       member.Name,
		Host:       member.Host,
		Port:       member.AddressPort(),
		Index:      index,
		Attributes: member.AttributesCopy(),
	}
}
