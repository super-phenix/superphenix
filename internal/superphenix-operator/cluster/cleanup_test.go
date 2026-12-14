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
	"sigs.k8s.io/controller-runtime/pkg/client"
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
	// otherFinalizer stands for the finalizer of another controller.
	const otherFinalizer = "example.com/other"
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

	// markRootSynced sets the status ArgoCD writes once it compared the root Application with its
	// current source, with the given child Application statuses.
	markRootSynced := func(name string, resources ...any) {
		root, err := get(argocd.ApplicationGVK, name)
		Expect(err).NotTo(HaveOccurred())
		source, _, _ := unstructured.NestedMap(root.Object, "spec", "source")
		destination, _, _ := unstructured.NestedMap(root.Object, "spec", "destination")
		Expect(unstructured.SetNestedMap(root.Object, source, "status", "sync", "comparedTo", "source")).To(Succeed())
		Expect(unstructured.SetNestedMap(root.Object, destination, "status", "sync", "comparedTo", "destination")).To(Succeed())
		Expect(unstructured.SetNestedField(root.Object, "Synced", "status", "sync", "status")).To(Succeed())
		Expect(unstructured.SetNestedSlice(root.Object, resources, "status", "resources")).To(Succeed())
		Expect(k8sClient.Update(ctx, root)).To(Succeed())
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
		// The child carries a stale ArgoCD finalizer, from an earlier cleanupOnDeletion=true.
		cluster, key := setup("deletion-default", false, argocd.ResourcesFinalizer)
		createApp(cluster, talosManagerAppName(cluster), map[string]string{version.ManagedLabel: "true"}, true)
		createApp(cluster, "unrelated", map[string]string{version.ClusterLabel: "another-cluster"}, false)
		DeferCleanup(func() {
			if app, err := get(argocd.ApplicationGVK, "unrelated"); err == nil {
				_ = k8sClient.Delete(ctx, app)
			}
		})

		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, types.NamespacedName{Name: LegacyClustersConfigMapName, Namespace: ns},
			&corev1.ConfigMap{}))).To(BeTrue(), "the clusters ConfigMap is no longer created")

		markRootSynced(cluster.Name)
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

		By("deleting the remaining child and talos-manager Applications without the ArgoCD finalizer once ArgoCD released the root")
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
		markRootSynced(cluster.Name)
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

	It("deletes the legacy clusters ConfigMap when the operator starts", func() {
		key := types.NamespacedName{Name: LegacyClustersConfigMapName, Namespace: ns}
		Expect(k8sClient.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: ns},
			Data:       map[string]string{"legacy-a": "", "legacy-b": ""},
		})).To(Succeed())

		cleanup := LegacyClustersConfigMapCleanup(k8sClient, ns, key.Name)
		Expect(cleanup.Start(ctx)).To(Succeed())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &corev1.ConfigMap{}))).To(BeTrue())

		By("doing nothing once it is gone")
		Expect(cleanup.Start(ctx)).To(Succeed())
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

		By("re-creating it in the same reconcile when only the operator finalizer holds it")
		Expect(k8sClient.Delete(ctx, secret)).To(Succeed())
		Expect(r().reconcileArgoCDSecret(ctx, cluster)).To(Succeed())
		Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
		Expect(secret.UID).NotTo(Equal(oldUID), "the Secret should be re-created")
		Expect(secret.DeletionTimestamp).To(BeNil())
		oldUID = secret.UID

		By("waiting for the finalizers of other controllers before re-creating it")
		controllerutil.AddFinalizer(secret, otherFinalizer)
		Expect(k8sClient.Update(ctx, secret)).To(Succeed())
		Expect(k8sClient.Delete(ctx, secret)).To(Succeed())
		Expect(r().reconcileArgoCDSecret(ctx, cluster)).To(MatchError(errSecretTerminating))
		Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
		Expect(secret.UID).To(Equal(oldUID))
		Expect(secret.DeletionTimestamp).NotTo(BeNil())
		Expect(secret.Finalizers).To(Equal([]string{otherFinalizer}))

		By("re-creating it once released")
		controllerutil.RemoveFinalizer(secret, otherFinalizer)
		Expect(k8sClient.Update(ctx, secret)).To(Succeed())
		Expect(r().reconcileArgoCDSecret(ctx, cluster)).To(Succeed())

		Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
		Expect(secret.UID).NotTo(Equal(oldUID), "the Secret should be re-created")
		Expect(secret.DeletionTimestamp).To(BeNil())
		Expect(secret.Finalizers).To(ContainElement(FinalizerName))
		DeferCleanup(func() {
			gone, err := r().deleteArgoCDSecret(ctx, cluster)
			Expect(err).NotTo(HaveOccurred())
			Expect(gone).To(BeTrue())
		})
	})

	It("keeps the Cluster until other finalizers release its ArgoCD cluster Secret", func() {
		cluster, key := setup("deletion-held-secret", false)
		secretKey := types.NamespacedName{Name: argoCDSecretName(cluster), Namespace: ns}
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, secretKey, secret)).To(Succeed())
		controllerutil.AddFinalizer(secret, otherFinalizer)
		Expect(k8sClient.Update(ctx, secret)).To(Succeed())

		markRootSynced(cluster.Name)
		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())
		reconcileDeleting(key)
		release(argocd.ApplicationGVK, cluster.Name)
		reconcileDeleting(key)
		release(argocd.AppProjectGVK, cluster.Name)

		By("waiting while the Secret is held, with the operator finalizer removed")
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletingClusterSecret))
		Expect(k8sClient.Get(ctx, secretKey, secret)).To(Succeed())
		Expect(secret.DeletionTimestamp).NotTo(BeNil())
		Expect(secret.Finalizers).To(Equal([]string{otherFinalizer}))

		By("releasing the Cluster once the Secret is gone")
		controllerutil.RemoveFinalizer(secret, otherFinalizer)
		Expect(k8sClient.Update(ctx, secret)).To(Succeed())
		res, err := r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(BeZero())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})

	It("does not delete an Application named after the Cluster but controlled by another owner", func() {
		owner := &operatorv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "deletion-foreign-owner", Namespace: ns},
			Spec: operatorv1alpha1.ClusterSpec{
				DeploymentTopology: operatorv1alpha1.DeploymentTopologyHyperconverged,
				Region:             "eu-west-1",
				AvailabilityZone:   "eu-west-1a",
				Connection:         &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeLocal},
			},
		}
		Expect(k8sClient.Create(ctx, owner)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, owner))).To(Succeed()) })
		// For instance the talos-manager Application of another Cluster: talos-manager-<name>.
		// Cleanups run in reverse order: it is deleted before its owner.
		createApp(owner, "deletion-foreign-root", nil, true)
		DeferCleanup(func() {
			if app, err := get(argocd.ApplicationGVK, "deletion-foreign-root"); err == nil {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, app))).To(Succeed())
			}
		})

		cluster := &operatorv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "deletion-foreign-root", Namespace: ns, Finalizers: []string{FinalizerName}},
			Spec: operatorv1alpha1.ClusterSpec{
				DeploymentTopology: operatorv1alpha1.DeploymentTopologyHyperconverged,
				Region:             "eu-west-1",
				AvailabilityZone:   "eu-west-1a",
				Version:            "1.0.0",
				Connection:         &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeLocal},
			},
		}
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
		key := client.ObjectKeyFromObject(cluster)
		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())

		res, err := r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(BeZero())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())

		app, err := get(argocd.ApplicationGVK, "deletion-foreign-root")
		Expect(err).NotTo(HaveOccurred())
		Expect(app.GetDeletionTimestamp()).To(BeNil())
		Expect(app.GetFinalizers()).NotTo(ContainElement(argocd.ResourcesFinalizer))
	})

	It("waits for the cluster to be unpaused, and tells the user, before deleting the root Application", func() {
		cluster, key := setup("deletion-paused", false)
		cluster.Spec.Lifecycle.Pause = true
		Expect(k8sClient.Update(ctx, cluster)).To(Succeed())
		_, err := r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		markRootSynced(cluster.Name)
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())

		By("blocking the deletion while paused")
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletionBlockedByPause))
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		Expect(cluster.Status.Phase).To(Equal(operatorv1alpha1.ClusterPhaseDeletionBlocked))
		Expect(meta.FindStatusCondition(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeDeleting).Message).
			To(ContainSubstring("spec.lifecycle.pause"))
		root, err := get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).To(BeNil())

		By("lifting the sync window and waiting for ArgoCD once unpaused, even on an AppProject being deleted")
		// As the garbage collector does with a foreground deletion: its ArgoCD finalizer holds it.
		project, err := get(argocd.AppProjectGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Delete(ctx, project)).To(Succeed())
		cluster.Spec.Lifecycle.Pause = false
		Expect(k8sClient.Update(ctx, cluster)).To(Succeed())
		reconcileDeleting(key)
		project, err = get(argocd.AppProjectGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(project.GetDeletionTimestamp()).NotTo(BeNil())
		_, found, _ := unstructured.NestedSlice(project.Object, "spec", "syncWindows")
		Expect(found).To(BeFalse())
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		Expect(cluster.Status.Phase).To(Equal(operatorv1alpha1.ClusterPhaseDeleting))

		By("deleting the root Application once ArgoCD synced it")
		markRootSynced(cluster.Name)
		reconcileDeleting(key)
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).NotTo(BeNil())

		release(argocd.ApplicationGVK, cluster.Name)
		reconcileDeleting(key)
		release(argocd.AppProjectGVK, cluster.Name)
		_, err = r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})

	It("applies a cleanupOnDeletion changed with the deletion before deleting the Applications", func() {
		cluster, key := setup("deletion-policy-change", false)
		createApp(cluster, talosManagerAppName(cluster), nil, true)
		markRootSynced(cluster.Name)
		cluster.Spec.Lifecycle.CleanupOnDeletion = true
		Expect(k8sClient.Update(ctx, cluster)).To(Succeed())
		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())

		By("updating the root Application with the new value first")
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonApplyingDeletionPolicy))
		root, err := get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).To(BeNil())
		cleanup, _, _ := unstructured.NestedBool(root.Object, "spec", "source", "helm", "valuesObject", "cleanupOnDeletion")
		Expect(cleanup).To(BeTrue())

		By("waiting while ArgoCD has not compared the root Application with its new source")
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonApplyingDeletionPolicy))

		By("blocking while ArgoCD cannot compare the root Application, telling the user")
		markRootSynced(cluster.Name)
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(unstructured.SetNestedSlice(root.Object, []any{map[string]any{
			"type": "ComparisonError", "message": "chart revision not found",
		}}, "status", "conditions")).To(Succeed())
		Expect(k8sClient.Update(ctx, root)).To(Succeed())
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletionBlockedBySyncFailure))
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		Expect(meta.FindStatusCondition(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeDeleting).Message).
			To(ContainSubstring("chart revision not found"))

		By("terminating a sync running for longer than SyncTimeout")
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		unstructured.RemoveNestedField(root.Object, "status", "conditions")
		Expect(unstructured.SetNestedMap(root.Object, map[string]any{
			"phase":     "Running",
			"startedAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
			"operation": map[string]any{"sync": map[string]any{}},
		}, "status", "operationState")).To(Succeed())
		Expect(k8sClient.Update(ctx, root)).To(Succeed())
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonApplyingDeletionPolicy))
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).To(BeNil())
		phase, _, _ := unstructured.NestedString(root.Object, "status", "operationState", "phase")
		Expect(phase).To(Equal("Terminating"))

		By("blocking on a failed sync of an out-of-sync child, telling the user")
		child := map[string]any{"group": "argoproj.io", "kind": "Application", "name": cluster.Name + "-rook", "status": "OutOfSync"}
		markRootSynced(cluster.Name, child)
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(unstructured.SetNestedMap(root.Object, map[string]any{
			"phase":     "Failed",
			"message":   "boom",
			"startedAt": time.Now().UTC().Format(time.RFC3339),
			"operation": map[string]any{"sync": map[string]any{}},
		}, "status", "operationState")).To(Succeed())
		Expect(k8sClient.Update(ctx, root)).To(Succeed())
		reconcileDeleting(key)
		Expect(deletingReason(key)).To(Equal(operatorv1alpha1.ReasonDeletionBlockedBySyncFailure))
		Expect(k8sClient.Get(ctx, key, cluster)).To(Succeed())
		Expect(cluster.Status.Phase).To(Equal(operatorv1alpha1.ClusterPhaseDeletionBlocked))
		Expect(meta.FindStatusCondition(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeDeleting).Message).
			To(And(ContainSubstring("boom"), ContainSubstring(cluster.Name+"-rook")))

		By("going on once only pruning is left, with the new finalizer set on the child to prune")
		child["status"], child["requiresPruning"] = "OutOfSync", true
		markRootSynced(cluster.Name, child)
		reconcileDeleting(key)
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).NotTo(BeNil())
		pruned, err := get(argocd.ApplicationGVK, cluster.Name+"-rook")
		Expect(err).NotTo(HaveOccurred())
		Expect(pruned.GetFinalizers()).To(ContainElement(argocd.ResourcesFinalizer))

		By("setting the talos-manager finalizer to the new value before deleting it")
		release(argocd.ApplicationGVK, cluster.Name)
		reconcileDeleting(key)
		talosManager, err := get(argocd.ApplicationGVK, talosManagerAppName(cluster))
		Expect(err).NotTo(HaveOccurred())
		Expect(talosManager.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(talosManager.GetFinalizers()).To(ContainElement(argocd.ResourcesFinalizer))

		release(argocd.ApplicationGVK, talosManagerAppName(cluster))
		release(argocd.ApplicationGVK, cluster.Name+"-rook")
		reconcileDeleting(key)
		release(argocd.AppProjectGVK, cluster.Name)
		_, err = r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})

	It("removes the Cluster owner reference set on the root Application by earlier versions", func() {
		cluster, key := setup("deletion-legacy-owner", false)
		root, err := get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetOwnerReferences()).To(BeEmpty())
		Expect(controllerutil.SetControllerReference(cluster, root, k8sClient.Scheme())).To(Succeed())
		Expect(k8sClient.Update(ctx, root)).To(Succeed())

		_, err = r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetOwnerReferences()).To(BeEmpty())
		Expect(root.GetLabels()).To(HaveKeyWithValue(version.ClusterLabel, cluster.Name))

		markRootSynced(cluster.Name)
		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())
		reconcileDeleting(key)
		release(argocd.ApplicationGVK, cluster.Name)
		reconcileDeleting(key)
		release(argocd.AppProjectGVK, cluster.Name)
		_, err = r().Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &operatorv1alpha1.Cluster{}))).To(BeTrue())
	})

	It("adds the ArgoCD finalizer to a root Application created without it before deleting it", func() {
		cluster, key := setup("deletion-legacy-root", false)
		root, err := get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		root.SetFinalizers(nil)
		Expect(k8sClient.Update(ctx, root)).To(Succeed())
		markRootSynced(cluster.Name)

		Expect(k8sClient.Delete(ctx, cluster)).To(Succeed())
		By("adding the finalizer, then deleting the root Application")
		reconcileDeleting(key)
		root, err = get(argocd.ApplicationGVK, cluster.Name)
		Expect(err).NotTo(HaveOccurred())
		Expect(root.GetDeletionTimestamp()).To(BeNil())
		Expect(root.GetFinalizers()).To(ContainElement(argocd.ResourcesFinalizer))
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
