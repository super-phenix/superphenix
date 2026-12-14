package cluster

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
	"github.com/super-phenix/superphenix/pkg/argocd"
)

// envtest runs no garbage collector and no ArgoCD: owned objects are only removed if the operator
// deletes them, and an object keeps any finalizer the operator does not remove. An Application that
// disappears was therefore deleted by the operator without its ArgoCD finalizer, i.e. without ArgoCD
// deleting what it deployed.
var _ = Describe("Cluster deletion", func() {
	const ns = "default"
	ctx := context.Background()

	var oldMinClusterVersion string
	BeforeEach(func() {
		oldMinClusterVersion = version.MinClusterVersion
		version.MinClusterVersion = "1.0.0"
	})
	AfterEach(func() { version.MinClusterVersion = oldMinClusterVersion })

	newReconciler := func() *Reconciler {
		return &Reconciler{
			Client:             k8sClient,
			Scheme:             k8sClient.Scheme(),
			OperatorNamespace:  ns,
			SystemChartURL:     "https://example.com/charts",
			SystemChartName:    "superphenix-system",
			SystemChartVersion: "1.0.0",
			SyncPeriod:         5 * time.Minute,
			SyncTimeout:        15 * time.Minute,
		}
	}

	newApp := func(name string, labels map[string]string, finalizers ...string) *unstructured.Unstructured {
		app := &unstructured.Unstructured{}
		app.SetGroupVersionKind(argocd.ApplicationGVK)
		app.SetName(name)
		app.SetNamespace(ns)
		app.SetLabels(labels)
		app.SetFinalizers(finalizers)
		Expect(unstructured.SetNestedMap(app.Object, map[string]any{
			"project":     "default",
			"destination": map[string]any{"name": "in-cluster", "namespace": ns},
			"source":      map[string]any{"repoURL": "https://example.com/repo", "path": ".", "targetRevision": "HEAD"},
		}, "spec")).To(Succeed())
		return app
	}

	getArgo := func(gvkKind, name string) (*unstructured.Unstructured, error) {
		obj := &unstructured.Unstructured{}
		if gvkKind == "AppProject" {
			obj.SetGroupVersionKind(argocd.AppProjectGVK)
		} else {
			obj.SetGroupVersionKind(argocd.ApplicationGVK)
		}
		err := k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: ns}, obj)
		return obj, err
	}

	It("removes the Applications, AppProject and ArgoCD Secret without cascading, then releases the Cluster", func() {
		const name = "deletion-cluster"
		key := types.NamespacedName{Name: name, Namespace: ns}
		cluster := &operatorv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: operatorv1alpha1.ClusterSpec{
				DeploymentTopology: operatorv1alpha1.DeploymentTopologyHyperconverged,
				Region:             "eu-west-1",
				AvailabilityZone:   "eu-west-1a",
				Version:            "1.0.0",
				Connection:         &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeLocal},
				Lifecycle:          &operatorv1alpha1.ClusterLifecycleSpec{CleanupOnDeletion: true},
			},
		}
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())

		r := newReconciler()
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		Expect(cluster.Finalizers).To(ContainElement(FinalizerName))

		By("simulating a root Application created by an earlier version, with the ArgoCD finalizer")
		root, err := getArgo("Application", name)
		Expect(err).NotTo(HaveOccurred())
		root.SetFinalizers(append(root.GetFinalizers(), argocd.ResourcesFinalizer))
		Expect(k8sClient.Update(ctx, root)).To(Succeed())

		By("adding a child Application and a talos-manager Application, both with ArgoCD finalizers")
		child := newApp(name+"-rook", map[string]string{version.ClusterLabel: name},
			argocd.ResourcesFinalizer, "post-delete-finalizer.argocd.argoproj.io")
		Expect(k8sClient.Create(ctx, child)).To(Succeed())

		talos := newApp(talosManagerAppName(cluster), map[string]string{version.ManagedLabel: "true"},
			argocd.ResourcesFinalizer+"/foreground")
		Expect(controllerutil.SetControllerReference(cluster, talos, k8sClient.Scheme())).To(Succeed())
		Expect(k8sClient.Create(ctx, talos)).To(Succeed())

		By("adding an unrelated Application, which must be left alone")
		other := newApp("someone-else", map[string]string{version.ClusterLabel: "another-cluster"}, argocd.ResourcesFinalizer)
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		DeferCleanup(func() {
			o, err := getArgo("Application", "someone-else")
			if err == nil {
				o.SetFinalizers(nil)
				_ = k8sClient.Update(ctx, o)
				_ = k8sClient.Delete(ctx, o)
			}
		})

		By("adding the ArgoCD cluster Secret owned by the Cluster")
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: argoCDSecretName(cluster), Namespace: ns}}
		Expect(controllerutil.SetControllerReference(cluster, secret, k8sClient.Scheme())).To(Succeed())
		Expect(k8sClient.Create(ctx, secret)).To(Succeed())

		By("deleting the Cluster with the default (background) propagation")
		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())

		res, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(Equal(deletionPollInterval))

		for _, n := range []string{name, name + "-rook", talosManagerAppName(cluster)} {
			_, err := getArgo("Application", n)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "Application %s should be deleted", n)
		}
		o, err := getArgo("Application", "someone-else")
		Expect(err).NotTo(HaveOccurred())
		Expect(o.GetDeletionTimestamp()).To(BeNil())

		By("waiting on the AppProject, whose ArgoCD finalizer is left to ArgoCD")
		project, err := getArgo("AppProject", name)
		Expect(err).NotTo(HaveOccurred())
		Expect(project.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(project.GetFinalizers()).To(ContainElement(argocd.ResourcesFinalizer))

		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		cond := meta.FindStatusCondition(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeDeleting)
		Expect(cond).NotTo(BeNil())
		Expect(cond.Reason).To(Equal(operatorv1alpha1.ReasonDeletingAppProject))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(secret), &corev1.Secret{})).To(Succeed(),
			"the ArgoCD Secret is removed only after the AppProject")

		By("letting ArgoCD release the AppProject")
		project.SetFinalizers(nil)
		Expect(k8sClient.Update(ctx, project)).To(Succeed())

		res, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(BeZero())

		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(secret), &corev1.Secret{}))).To(BeTrue())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})

	It("does not delete an Application that got an ArgoCD finalizer back after it was checked", func() {
		app := newApp("readded-finalizer", nil)
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		DeferCleanup(func() {
			o, err := getArgo("Application", "readded-finalizer")
			if err == nil {
				o.SetFinalizers(nil)
				_ = k8sClient.Update(ctx, o)
				_ = k8sClient.Delete(ctx, o)
			}
		})
		checked := app.DeepCopy()

		By("having a sync of the parent re-add the finalizer after the operator read the Application")
		live, err := getArgo("Application", "readded-finalizer")
		Expect(err).NotTo(HaveOccurred())
		live.SetFinalizers([]string{argocd.ResourcesFinalizer})
		Expect(k8sClient.Update(ctx, live)).To(Succeed())

		gone, err := newReconciler().deleteArgoObject(ctx, checked, true)
		Expect(err).NotTo(HaveOccurred())
		Expect(gone).To(BeFalse())

		live, err = getArgo("Application", "readded-finalizer")
		Expect(err).NotTo(HaveOccurred())
		Expect(live.GetDeletionTimestamp()).To(BeNil(), "the delete must be rejected, not cascade")
	})
})
