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
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
	"github.com/super-phenix/superphenix/pkg/argocd"
)

// envtest runs neither the garbage collector nor ArgoCD: an object with a finalizer stays until the
// test removes it, which stands for ArgoCD finishing its deletion. The Cluster is deleted with the
// default (background) propagation, under which nothing is deleted unless the operator deletes it.
var _ = Describe("Cluster deletion", func() {
	const ns = "default"
	ctx := context.Background()

	var oldMinClusterVersion string
	BeforeEach(func() {
		oldMinClusterVersion = version.MinClusterVersion
		version.MinClusterVersion = "1.0.0"
	})
	AfterEach(func() { version.MinClusterVersion = oldMinClusterVersion })

	r := func() *Reconciler {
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

	get := func(gvk schema.GroupVersionKind, name string) (*unstructured.Unstructured, error) {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		return obj, k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: ns}, obj)
	}

	// release removes the finalizers of an object, as ArgoCD does once it is done deleting it.
	release := func(gvk schema.GroupVersionKind, name string) {
		obj, err := get(gvk, name)
		Expect(err).NotTo(HaveOccurred())
		obj.SetFinalizers(nil)
		Expect(k8sClient.Update(ctx, obj)).To(Succeed())
	}

	createApp := func(cluster *operatorv1alpha1.Cluster, name string, labels map[string]string, controlled bool, finalizers ...string) {
		app := &unstructured.Unstructured{}
		app.SetGroupVersionKind(argocd.ApplicationGVK)
		app.SetName(name)
		app.SetNamespace(ns)
		app.SetLabels(labels)
		app.SetFinalizers(finalizers)
		Expect(unstructured.SetNestedMap(app.Object, map[string]any{
			"project":     cluster.Name,
			"destination": map[string]any{"name": "in-cluster", "namespace": ns},
			"source":      map[string]any{"repoURL": "https://example.com/repo", "path": ".", "targetRevision": "HEAD"},
		}, "spec")).To(Succeed())
		if controlled {
			Expect(controllerutil.SetControllerReference(cluster, app, k8sClient.Scheme())).To(Succeed())
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
	}

	// setup creates and reconciles a Cluster, then adds the objects ArgoCD and the system chart would
	// have created: a child Application and the ArgoCD cluster Secret.
	setup := func(name string, cleanupOnDeletion bool, childFinalizers ...string) (*operatorv1alpha1.Cluster, types.NamespacedName) {
		key := types.NamespacedName{Name: name, Namespace: ns}
		cluster := &operatorv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: operatorv1alpha1.ClusterSpec{
				DeploymentTopology: operatorv1alpha1.DeploymentTopologyHyperconverged,
				Region:             "eu-west-1",
				AvailabilityZone:   "eu-west-1a",
				Version:            "1.0.0",
				Connection:         &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeLocal},
				Lifecycle:          &operatorv1alpha1.ClusterLifecycleSpec{CleanupOnDeletion: cleanupOnDeletion},
			},
		}
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
		_, err := r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())

		createApp(cluster, name+"-rook", map[string]string{version.ClusterLabel: name}, false, childFinalizers...)

		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Name: argoCDSecretName(cluster), Namespace: ns, Finalizers: []string{FinalizerName},
		}}
		Expect(controllerutil.SetControllerReference(cluster, secret, k8sClient.Scheme())).To(Succeed())
		Expect(k8sClient.Create(ctx, secret)).To(Succeed())
		return cluster, key
	}

	deletingReason := func(key types.NamespacedName) string {
		cluster := &operatorv1alpha1.Cluster{}
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		cond := meta.FindStatusCondition(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeDeleting)
		Expect(cond).NotTo(BeNil())
		return cond.Reason
	}

	reconcileDeleting := func(key types.NamespacedName) {
		res, err := r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(Equal(deletionPollInterval))
	}

	It("removes the ArgoCD objects in order and leaves the cluster's workloads when cleanupOnDeletion is false", func() {
		cluster, key := setup("deletion-default", false)
		createApp(cluster, talosManagerAppName(cluster), map[string]string{version.ManagedLabel: "true"}, true)
		createApp(cluster, "unrelated", map[string]string{version.ClusterLabel: "another-cluster"}, false)
		DeferCleanup(func() {
			if app, err := get(argocd.ApplicationGVK, "unrelated"); err == nil {
				_ = k8sClient.Delete(ctx, app)
			}
		})

		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, types.NamespacedName{Name: legacyClustersConfigMapName, Namespace: ns},
			&corev1.ConfigMap{}))).To(BeTrue(), "the clusters ConfigMap is no longer created")

		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())

		By("deleting the root Application first, with its ArgoCD finalizer, and nothing else yet")
		reconcileDeleting(key)
		root, err := get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(root.GetFinalizers()).To(ContainElement(argocd.ResourcesFinalizer))
		child, err := get(argocd.ApplicationGVK, cluster.Name+"-rook")
		Expect(err).NotTo(HaveOccurred())
		Expect(child.GetDeletionTimestamp()).To(BeNil())
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletingApplications))

		By("deleting the remaining child and talos-manager Applications once ArgoCD released the root")
		release(argocd.ApplicationGVK, cluster.Name)
		reconcileDeleting(key)
		for _, n := range []string{cluster.Name + "-rook", talosManagerAppName(cluster)} {
			_, err := get(argocd.ApplicationGVK, n)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "Application %s should be deleted", n)
		}
		unrelated, err := get(argocd.ApplicationGVK, "unrelated")
		Expect(err).NotTo(HaveOccurred())
		Expect(unrelated.GetDeletionTimestamp()).To(BeNil())

		By("waiting for ArgoCD to release the AppProject, keeping the ArgoCD Secret meanwhile")
		project, err := get(argocd.AppProjectGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(project.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletingAppProject))
		secretKey := types.NamespacedName{Name: argoCDSecretName(cluster), Namespace: ns}
		Expect(k8sClient.Get(ctx, secretKey, &corev1.Secret{})).To(Succeed())

		By("deleting the ArgoCD Secret and releasing the Cluster")
		release(argocd.AppProjectGVK, cluster.Name)
		res, err := r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(BeZero())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, secretKey, &corev1.Secret{}))).To(BeTrue())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})

	It("keeps the children's ArgoCD finalizers so their workloads are cleaned up when cleanupOnDeletion is true", func() {
		cluster, key := setup("deletion-cleanup", true, argocd.ResourcesFinalizer)
		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())

		reconcileDeleting(key)
		release(argocd.ApplicationGVK, cluster.Name)

		By("deleting the child Application without removing its finalizer")
		reconcileDeleting(key)
		child, err := get(argocd.ApplicationGVK, cluster.Name+"-rook")
		Expect(err).NotTo(HaveOccurred())
		Expect(child.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(child.GetFinalizers()).To(ContainElement(argocd.ResourcesFinalizer))
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletingApplications))

		By("going on once ArgoCD cleaned up the cluster and released the child")
		release(argocd.ApplicationGVK, cluster.Name+"-rook")
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletingAppProject))
		release(argocd.AppProjectGVK, cluster.Name)
		_, err = r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})

	It("removes deleted clusters from the legacy clusters ConfigMap, then deletes it once empty", func() {
		key := types.NamespacedName{Name: legacyClustersConfigMapName, Namespace: ns}
		Expect(k8sClient.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: ns},
			Data:       map[string]string{"legacy-a": "", "legacy-b": ""},
		})).To(Succeed())
		clusterNamed := func(name string) *operatorv1alpha1.Cluster {
			return &operatorv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
		}

		Expect(r().removeClusterFromLegacyConfigMap(ctx, clusterNamed("legacy-a"))).To(Succeed())
		cm := &corev1.ConfigMap{}
		Expect(k8sClient.Get(ctx, key, cm)).To(Succeed())
		Expect(cm.Data).To(Equal(map[string]string{"legacy-b": ""}))

		Expect(r().removeClusterFromLegacyConfigMap(ctx, clusterNamed("legacy-b"))).To(Succeed())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &corev1.ConfigMap{}))).To(BeTrue())

		Expect(r().removeClusterFromLegacyConfigMap(ctx, clusterNamed("legacy-b"))).To(Succeed())
	})

	It("releases and re-creates an ArgoCD cluster Secret deleted while the Cluster is managed", func() {
		conn := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "secret-redelete-conn", Namespace: ns},
			Data:       map[string][]byte{"bearerToken": []byte("token")},
		}
		Expect(k8sClient.Create(ctx, conn)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, conn) })
		cluster := &operatorv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "secret-redelete", Namespace: ns},
			Spec: operatorv1alpha1.ClusterSpec{
				DeploymentTopology: operatorv1alpha1.DeploymentTopologyHyperconverged,
				Region:             "eu-west-1",
				AvailabilityZone:   "eu-west-1a",
				Version:            "1.0.0",
				Connection: &operatorv1alpha1.ClusterConnectionSpec{
					Mode:      operatorv1alpha1.ConnectionModeRemote,
					URL:       "https://cluster.example.com:6443",
					SecretRef: &operatorv1alpha1.SecretReference{Name: conn.Name},
				},
			},
		}
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, cluster) })

		Expect(r().reconcileArgoCDSecret(ctx, cluster)).To(Succeed())
		key := types.NamespacedName{Name: argoCDSecretName(cluster), Namespace: ns}
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
		Expect(secret.Finalizers).To(ContainElement(FinalizerName))
		oldUID := secret.UID

		Expect(k8sClient.Delete(ctx, secret)).To(Succeed())
		Expect(r().reconcileArgoCDSecret(ctx, cluster)).To(Succeed())

		Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
		Expect(secret.UID).NotTo(Equal(oldUID), "the Secret should be re-created")
		Expect(secret.DeletionTimestamp).To(BeNil())
		Expect(secret.Finalizers).To(ContainElement(FinalizerName))
		DeferCleanup(func() { Expect(r().deleteArgoCDSecret(ctx, cluster)).To(Succeed()) })
	})

	It("adds the ArgoCD finalizer to a root Application created without it before deleting it", func() {
		cluster, key := setup("deletion-legacy-root", false)
		root, err := get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		root.SetFinalizers(nil)
		Expect(k8sClient.Update(ctx, root)).To(Succeed())

		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())
		reconcileDeleting(key)

		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(root.GetFinalizers()).To(ContainElement(argocd.ResourcesFinalizer))

		release(argocd.ApplicationGVK, cluster.Name)
		reconcileDeleting(key)
		release(argocd.AppProjectGVK, cluster.Name)
		_, err = r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})
})
