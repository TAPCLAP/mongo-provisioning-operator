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
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	mongoprovisioningv1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

var mongotenantlog = logf.Log.WithName("mongotenant-resource")

// SetupMongoTenantWebhookWithManager registers the webhook for MongoTenant in the manager.
func SetupMongoTenantWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &mongoprovisioningv1alpha1.MongoTenant{}).
		WithValidator(&MongoTenantCustomValidator{}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-mongo-provisioning-tapclap-com-v1alpha1-mongotenant,mutating=false,failurePolicy=fail,sideEffects=None,groups=mongo-provisioning.tapclap.com,resources=mongotenants,verbs=create;update,versions=v1alpha1,name=vmongotenant-v1alpha1.kb.io,admissionReviewVersions=v1

// MongoTenantCustomValidator validates a MongoTenant.
// +kubebuilder:object:generate=false
type MongoTenantCustomValidator struct{}

func (v *MongoTenantCustomValidator) ValidateCreate(_ context.Context, obj *mongoprovisioningv1alpha1.MongoTenant) (admission.Warnings, error) {
	mongotenantlog.Info("Validation for MongoTenant upon creation", "name", obj.GetName())
	return nil, validate.Tenant(obj)
}

func (v *MongoTenantCustomValidator) ValidateUpdate(_ context.Context, _, newObj *mongoprovisioningv1alpha1.MongoTenant) (admission.Warnings, error) {
	mongotenantlog.Info("Validation for MongoTenant upon update", "name", newObj.GetName())
	return nil, validate.Tenant(newObj)
}

func (v *MongoTenantCustomValidator) ValidateDelete(_ context.Context, obj *mongoprovisioningv1alpha1.MongoTenant) (admission.Warnings, error) {
	mongotenantlog.Info("Validation for MongoTenant upon deletion", "name", obj.GetName())
	return nil, nil
}
