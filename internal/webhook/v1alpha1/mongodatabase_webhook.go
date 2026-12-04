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

var mongodatabaselog = logf.Log.WithName("mongodatabase-resource")

// SetupMongoDatabaseWebhookWithManager registers the webhook for MongoDatabase in the manager.
func SetupMongoDatabaseWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &mongoprovisioningv1alpha1.MongoDatabase{}).
		WithValidator(&MongoDatabaseCustomValidator{Client: mgr.GetClient()}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-mongo-provisioning-tapclap-com-v1alpha1-mongodatabase,mutating=false,failurePolicy=fail,sideEffects=None,groups=mongo-provisioning.tapclap.com,resources=mongodatabases,verbs=create;update,versions=v1alpha1,name=vmongodatabase-v1alpha1.kb.io,admissionReviewVersions=v1

// MongoDatabaseCustomValidator validates a MongoDatabase.
// +kubebuilder:object:generate=false
type MongoDatabaseCustomValidator struct {
	Client client.Client
}

func (v *MongoDatabaseCustomValidator) ValidateCreate(ctx context.Context, obj *mongoprovisioningv1alpha1.MongoDatabase) (admission.Warnings, error) {
	mongodatabaselog.Info("Validation for MongoDatabase upon creation", "name", obj.GetName())
	return nil, validate.Database(ctx, v.Client, runtimeconfig.OperatorNamespace, obj, true)
}

func (v *MongoDatabaseCustomValidator) ValidateUpdate(ctx context.Context, _, newObj *mongoprovisioningv1alpha1.MongoDatabase) (admission.Warnings, error) {
	mongodatabaselog.Info("Validation for MongoDatabase upon update", "name", newObj.GetName())
	return nil, validate.Database(ctx, v.Client, runtimeconfig.OperatorNamespace, newObj, false)
}

func (v *MongoDatabaseCustomValidator) ValidateDelete(_ context.Context, obj *mongoprovisioningv1alpha1.MongoDatabase) (admission.Warnings, error) {
	mongodatabaselog.Info("Validation for MongoDatabase upon deletion", "name", obj.GetName())
	return nil, nil
}
