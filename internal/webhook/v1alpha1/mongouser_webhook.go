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
	"context"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	mongoprovisioningv1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/runtimeconfig"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

var mongouserlog = logf.Log.WithName("mongouser-resource")

// SetupMongoUserWebhookWithManager registers the webhook for MongoUser in the manager.
func SetupMongoUserWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &mongoprovisioningv1alpha1.MongoUser{}).
		WithValidator(&MongoUserCustomValidator{Client: mgr.GetClient()}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-mongo-provisioning-tapclap-com-v1alpha1-mongouser,mutating=false,failurePolicy=fail,sideEffects=None,groups=mongo-provisioning.tapclap.com,resources=mongousers,verbs=create;update,versions=v1alpha1,name=vmongouser-v1alpha1.kb.io,admissionReviewVersions=v1

// MongoUserCustomValidator validates a MongoUser.
// +kubebuilder:object:generate=false
type MongoUserCustomValidator struct {
	Client client.Client
}

func (v *MongoUserCustomValidator) ValidateCreate(ctx context.Context, obj *mongoprovisioningv1alpha1.MongoUser) (admission.Warnings, error) {
	mongouserlog.Info("Validation for MongoUser upon creation", "name", obj.GetName())
	return nil, validate.User(ctx, v.Client, runtimeconfig.OperatorNamespace, obj, nil, true)
}

func (v *MongoUserCustomValidator) ValidateUpdate(ctx context.Context, oldObj, newObj *mongoprovisioningv1alpha1.MongoUser) (admission.Warnings, error) {
	mongouserlog.Info("Validation for MongoUser upon update", "name", newObj.GetName())
	return nil, validate.User(ctx, v.Client, runtimeconfig.OperatorNamespace, newObj, oldObj, false)
}

func (v *MongoUserCustomValidator) ValidateDelete(_ context.Context, obj *mongoprovisioningv1alpha1.MongoUser) (admission.Warnings, error) {
	mongouserlog.Info("Validation for MongoUser upon deletion", "name", obj.GetName())
	return nil, nil
}
