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

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	webv1 "github.com/imyashkale/web-operator/api/v1"
)

// configHashAnnotation records a hash of the ConfigMap data on the pod template,
// so that changing the data rolls out new pods.
const configHashAnnotation = "web.imyashkale.com/config-hash"

// WebAppReconciler reconciles a WebApp object
type WebAppReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=web.imyashkale.com,resources=webapps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=web.imyashkale.com,resources=webapps/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=web.imyashkale.com,resources=webapps/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=configmaps;services,verbs=get;list;watch;create;update;patch;delete

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the WebApp object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/reconcile
func (r *WebAppReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	_ = logf.FromContext(ctx)

	var web webv1.WebApp
	if err := r.Get(ctx, req.NamespacedName, &web); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	labels := map[string]string{"app": web.Name}
	meta := metav1.ObjectMeta{Name: web.Name, Namespace: web.Namespace}

	cm := &corev1.ConfigMap{ObjectMeta: meta}

	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		cm.Name = web.Name
		cm.Labels = labels
		cm.Data = map[string]string{
			"Content": "From Controller",
		}
		return ctrl.SetControllerReference(&web, cm, r.Scheme)
	}); err != nil {
		return ctrl.Result{}, err
	}

	// Environment variables are only read at container start, so hash the data
	// to restart pods when it changes. JSON map keys are sorted: the hash is stable.
	data, err := json.Marshal(cm.Data)
	if err != nil {
		return ctrl.Result{}, err
	}
	configHash := fmt.Sprintf("%x", sha256.Sum256(data))

	// Deployment
	dep := &appsv1.Deployment{ObjectMeta: meta}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, dep, func() error {
		dep.Spec.Replicas = web.Spec.Replicas
		if dep.CreationTimestamp.IsZero() { // selector is immutable
			dep.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
		}
		// Merge rather than replace: the immutable selector of an existing
		// Deployment may require labels that are no longer set here.
		if dep.Spec.Template.Labels == nil {
			dep.Spec.Template.Labels = map[string]string{}
		}
		maps.Copy(dep.Spec.Template.Labels, labels)
		if dep.Spec.Template.Annotations == nil {
			dep.Spec.Template.Annotations = map[string]string{}
		}
		dep.Spec.Template.Annotations[configHashAnnotation] = configHash
		if len(dep.Spec.Template.Spec.Containers) == 0 {
			dep.Spec.Template.Spec.Containers = []corev1.Container{{}}
		}
		c := &dep.Spec.Template.Spec.Containers[0]
		c.Name = "nginx"
		c.Image = web.Spec.Image
		c.Ports = []corev1.ContainerPort{{ContainerPort: 80, Protocol: corev1.ProtocolTCP}}
		c.EnvFrom = []corev1.EnvFromSource{{
			ConfigMapRef: &corev1.ConfigMapEnvSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: cm.Name},
			},
		}}
		return ctrl.SetControllerReference(&web, dep, r.Scheme)
	}); err != nil {
		return ctrl.Result{}, err
	}

	// Service
	svc := &corev1.Service{ObjectMeta: meta}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		svc.Spec.Selector = labels
		svc.Spec.Ports = []corev1.ServicePort{{
			Port: 80, TargetPort: intstr.FromInt32(80), Protocol: corev1.ProtocolTCP,
		}}
		return ctrl.SetControllerReference(&web, svc, r.Scheme)
	}); err != nil {
		return ctrl.Result{}, err
	}

	// Status
	base := web.DeepCopy()
	web.Status.ReadyReplicas = dep.Status.ReadyReplicas
	web.Status.ReadyConfigMap = true // the ConfigMap was written above
	if err := r.Status().Patch(ctx, &web, client.MergeFrom(base)); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *WebAppReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&webv1.WebApp{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ConfigMap{}).
		Complete(r)
}
