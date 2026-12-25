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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	webv1 "github.com/imyashkale/web-operator/api/v1"
)

var _ = Describe("WebApp Controller", func() {
	Context("When reconciling a resource", func() {
		const (
			resourceName      = "test-resource"
			resourceNamespace = "default"
		)

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: resourceNamespace,
		}
		webapp := &webv1.WebApp{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind WebApp")
			err := k8sClient.Get(ctx, typeNamespacedName, webapp)
			if err != nil && errors.IsNotFound(err) {
				resource := &webv1.WebApp{
					ObjectMeta: metav1.ObjectMeta{
						Name:      resourceName,
						Namespace: resourceNamespace,
					},
					// TODO(user): Specify other spec details if needed.
				}
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			}
		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &webv1.WebApp{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance WebApp")
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
		It("should successfully reconcile the resource", func() {
			By("Reconciling the created resource")
			controllerReconciler := &WebAppReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("Checking the status reports the ConfigMap")
			Expect(k8sClient.Get(ctx, typeNamespacedName, webapp)).To(Succeed())
			Expect(webapp.Status.ReadyConfigMap).To(BeTrue())
		})

		It("should update a Deployment whose selector has additional labels", func() {
			// envtest runs no garbage collector, so remove any Deployment left by another spec
			existing := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
				Name: resourceName, Namespace: resourceNamespace,
			}}
			err := k8sClient.Delete(ctx, existing)
			if !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())
			}

			By("Creating a Deployment with an older label set")
			oldLabels := map[string]string{"app": resourceName, "operator": "weboperator"}
			dep := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: resourceName, Namespace: resourceNamespace},
				Spec: appsv1.DeploymentSpec{
					Selector: &metav1.LabelSelector{MatchLabels: oldLabels},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: oldLabels},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{{Name: "nginx", Image: "nginx:old"}},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, dep)).To(Succeed())
			DeferCleanup(func() {
				Expect(k8sClient.Delete(ctx, dep)).To(Succeed())
			})

			By("Reconciling the WebApp")
			r := &WebAppReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
			_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())

			Expect(k8sClient.Get(ctx, typeNamespacedName, dep)).To(Succeed())
			Expect(dep.Spec.Template.Labels).To(Equal(oldLabels))
			Expect(dep.Spec.Template.Spec.Containers[0].Image).To(Equal("nginx:1.28"))

			By("Checking the Deployment references the ConfigMap")
			envFrom := dep.Spec.Template.Spec.Containers[0].EnvFrom
			Expect(envFrom).To(HaveLen(1))
			Expect(envFrom[0].ConfigMapRef).NotTo(BeNil())
			Expect(envFrom[0].ConfigMapRef.Name).To(Equal(resourceName))
			Expect(k8sClient.Get(ctx, typeNamespacedName, &corev1.ConfigMap{})).To(Succeed())
			Expect(dep.Spec.Template.Annotations).To(HaveKey(configHashAnnotation))
		})
	})
})
