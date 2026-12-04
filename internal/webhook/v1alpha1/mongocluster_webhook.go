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

// log is for logging in this package.
var mongoclusterlog = logf.Log.WithName("mongocluster-resource")

// SetupMongoClusterWebhookWithManager registers the webhook for MongoCluster in the manager.
func SetupMongoClusterWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &mongoprovisioningv1alpha1.MongoCluster{}).
		WithValidator(&MongoClusterCustomValidator{}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-mongo-provisioning-tapclap-com-v1alpha1-mongocluster,mutating=false,failurePolicy=fail,sideEffects=None,groups=mongo-provisioning.tapclap.com,resources=mongoclusters,verbs=create;update,versions=v1alpha1,name=vmongocluster-v1alpha1.kb.io,admissionReviewVersions=v1

// MongoClusterCustomValidator validates a MongoCluster.
// +kubebuilder:object:generate=false
type MongoClusterCustomValidator struct{}

func (v *MongoClusterCustomValidator) ValidateCreate(_ context.Context, obj *mongoprovisioningv1alpha1.MongoCluster) (admission.Warnings, error) {
	mongoclusterlog.Info("Validation for MongoCluster upon creation", "name", obj.GetName())
	return nil, validate.Cluster(obj)
}

func (v *MongoClusterCustomValidator) ValidateUpdate(_ context.Context, _, newObj *mongoprovisioningv1alpha1.MongoCluster) (admission.Warnings, error) {
	mongoclusterlog.Info("Validation for MongoCluster upon update", "name", newObj.GetName())
	return nil, validate.Cluster(newObj)
}

func (v *MongoClusterCustomValidator) ValidateDelete(_ context.Context, obj *mongoprovisioningv1alpha1.MongoCluster) (admission.Warnings, error) {
	mongoclusterlog.Info("Validation for MongoCluster upon deletion", "name", obj.GetName())
	return nil, nil
}
