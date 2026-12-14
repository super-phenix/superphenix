package cluster

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/metrics"
	"github.com/super-phenix/superphenix/pkg/argocd"
)

// deletionPollInterval is how often a Cluster being deleted is checked again while ArgoCD is
// still deleting some of its objects.
const deletionPollInterval = 5 * time.Second

// argoCDDeletionErrorCondition is the Application condition ArgoCD sets when it fails to delete
// what the Application deployed.
const argoCDDeletionErrorCondition = "DeletionError"

// pendingDeletion describes what the deletion of a Cluster is waiting on.
type pendingDeletion struct {
	reason  string
	message string
}

// argoCDSecretName is the name of the Secret registering a remote cluster in ArgoCD.
func argoCDSecretName(cluster *operatorv1alpha1.Cluster) string {
	return "argocd-secret-" + cluster.Name
}

// talosManagerAppName is the name of the cluster's talos-manager Application.
func talosManagerAppName(cluster *operatorv1alpha1.Cluster) string {
	return fmt.Sprintf("%s-%s", TalosManagerApp, cluster.Name)
}

// reconcileDeletion removes what the operator registered in ArgoCD for a Cluster being deleted,
// then releases the Cluster. Progress is reported in the Deleting condition.
func (r *Reconciler) reconcileDeletion(ctx context.Context, cluster *operatorv1alpha1.Cluster) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if !controllerutil.ContainsFinalizer(cluster, FinalizerName) {
		metrics.DeleteCluster(cluster.Namespace, cluster.Name)
		return ctrl.Result{}, nil
	}

	pending, err := r.cleanupCluster(ctx, cluster)
	if err != nil {
		r.setDeletingCondition(ctx, cluster, operatorv1alpha1.ReasonDeletionFailed, err.Error())
		return ctrl.Result{}, err
	}
	if pending != nil {
		log.Info("Cluster deletion pending", "reason", pending.reason, "message", pending.message)
		r.setDeletingCondition(ctx, cluster, pending.reason, pending.message)
		return ctrl.Result{RequeueAfter: deletionPollInterval}, nil
	}

	if err := r.removeFinalizer(ctx, cluster); err != nil {
		return ctrl.Result{}, err
	}
	metrics.DeleteCluster(cluster.Namespace, cluster.Name)
	log.Info("Cluster removed from ArgoCD", "cluster", cluster.Name, "cleanupOnDeletion", lifecycleOf(cluster).CleanupOnDeletion)
	return ctrl.Result{}, nil
}

// cleanupCluster deletes, in order, the cluster's root Application (which makes ArgoCD delete the
// child Applications), the remaining child Applications and the talos-manager Application, the
// AppProject and the ArgoCD cluster Secret, then cleans up the legacy clusters ConfigMap.
//
// Whether anything running on the cluster is deleted only depends on the finalizers of the child
// and talos-manager Applications, which are only set when cleanupOnDeletion is requested.
//
// It returns a non-nil pendingDeletion while an object is still present.
func (r *Reconciler) cleanupCluster(ctx context.Context, cluster *operatorv1alpha1.Cluster) (*pendingDeletion, error) {
	// 1. Root Application. It always carries the ArgoCD resources finalizer, so ArgoCD deletes the
	// child Applications before releasing it. It goes first: while it exists, it re-creates them.
	root, err := r.getArgoObject(ctx, argocd.ApplicationGVK, cluster.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to get root Application %s: %w", cluster.Name, err)
	}
	if root != nil {
		if err := r.deleteRootApplication(ctx, root); err != nil {
			return nil, err
		}
		return &pendingDeletion{
			reason: operatorv1alpha1.ReasonDeletingApplications,
			message: fmt.Sprintf("Waiting for ArgoCD to delete the root Application %s and its child Applications%s",
				root.GetName(), deletionDetails(root)),
		}, nil
	}

	// 2. Child Applications the root Application did not delete (e.g. no longer part of its chart,
	// or the root was removed without its finalizer) and talos-manager. They are deleted with their
	// own finalizers, if any.
	apps, err := r.listSubApplications(ctx, cluster)
	if err != nil {
		return nil, err
	}
	talosManager, err := r.getArgoObject(ctx, argocd.ApplicationGVK, talosManagerAppName(cluster))
	if err != nil {
		return nil, fmt.Errorf("failed to get talos-manager Application: %w", err)
	}
	if talosManager != nil && metav1.IsControlledBy(talosManager, cluster) {
		apps = append(apps, *talosManager)
	}

	var remaining []string
	for i := range apps {
		gone, err := r.deleteArgoObject(ctx, &apps[i])
		if err != nil {
			return nil, fmt.Errorf("failed to delete Application %s: %w", apps[i].GetName(), err)
		}
		if !gone {
			remaining = append(remaining, apps[i].GetName()+deletionDetails(&apps[i]))
		}
	}
	if len(remaining) > 0 {
		return &pendingDeletion{
			reason:  operatorv1alpha1.ReasonDeletingApplications,
			message: "Waiting for ArgoCD to delete Applications: " + strings.Join(remaining, ", "),
		}, nil
	}

	// 3. AppProject. ArgoCD releases it once no Application uses it.
	project, err := r.getArgoObject(ctx, argocd.AppProjectGVK, cluster.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to get AppProject %s: %w", cluster.Name, err)
	}
	if project != nil && metav1.IsControlledBy(project, cluster) {
		gone, err := r.deleteArgoObject(ctx, project)
		if err != nil {
			return nil, fmt.Errorf("failed to delete AppProject %s: %w", project.GetName(), err)
		}
		if !gone {
			return &pendingDeletion{
				reason: operatorv1alpha1.ReasonDeletingAppProject,
				message: fmt.Sprintf("Waiting for ArgoCD to release AppProject %s once no Application uses it%s",
					project.GetName(), deletionDetails(project)),
			}, nil
		}
	}

	// 4. ArgoCD cluster Secret, last: ArgoCD needed it to reach the cluster until now.
	if err := r.deleteArgoCDSecret(ctx, cluster); err != nil {
		return nil, err
	}

	// 5. Legacy clusters ConfigMap, no longer written. This step can be removed in a future version
	// (see legacyClustersConfigMapName).
	if err := r.removeClusterFromLegacyConfigMap(ctx, cluster); err != nil {
		return nil, fmt.Errorf("failed to clean up the legacy clusters ConfigMap: %w", err)
	}
	return nil, nil
}

// deleteRootApplication deletes the root Application with the ArgoCD resources finalizer, adding it
// first if it is missing (Applications created by earlier versions only had it with cleanupOnDeletion).
// A root Application already being deleted cannot get new finalizers and is left as is.
func (r *Reconciler) deleteRootApplication(ctx context.Context, root *unstructured.Unstructured) error {
	if root.GetDeletionTimestamp() != nil {
		return nil
	}
	if !controllerutil.ContainsFinalizer(root, argocd.ResourcesFinalizer) {
		patch := client.MergeFromWithOptions(root.DeepCopy(), client.MergeFromWithOptimisticLock{})
		controllerutil.AddFinalizer(root, argocd.ResourcesFinalizer)
		if err := r.Patch(ctx, root, patch); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("failed to add the ArgoCD finalizer to root Application %s: %w", root.GetName(), err)
		}
	}
	if err := r.Delete(ctx, root); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to delete root Application %s: %w", root.GetName(), err)
	}
	return nil
}

// getArgoObject reads an ArgoCD object of the operator namespace, returning nil if it does not exist.
func (r *Reconciler) getArgoObject(ctx context.Context, gvk schema.GroupVersionKind, name string) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(gvk)
	if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: r.OperatorNamespace}, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return obj, nil
}

// deleteArgoObject deletes obj, keeping its finalizers, and reports whether it is gone: an object
// without finalizers is removed at once, otherwise it stays until ArgoCD releases it.
func (r *Reconciler) deleteArgoObject(ctx context.Context, obj *unstructured.Unstructured) (bool, error) {
	if obj.GetDeletionTimestamp() != nil {
		return false, nil
	}
	if err := r.Delete(ctx, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}
	return len(obj.GetFinalizers()) == 0, nil
}

// deletionDetails describes why obj is not deleted yet: the finalizers holding it and the errors
// ArgoCD reported while deleting what it deployed.
func deletionDetails(obj *unstructured.Unstructured) string {
	var details []string
	if finalizers := obj.GetFinalizers(); len(finalizers) > 0 {
		details = append(details, "held by finalizers: "+strings.Join(finalizers, ", "))
	}
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conditions {
		cond, ok := c.(map[string]any)
		if !ok || cond["type"] != argoCDDeletionErrorCondition {
			continue
		}
		if message, ok := cond["message"].(string); ok && message != "" {
			details = append(details, "ArgoCD deletion error: "+message)
		}
	}
	if len(details) == 0 {
		return ""
	}
	return " (" + strings.Join(details, "; ") + ")"
}

// deleteArgoCDSecret deletes the Secret registering the cluster in ArgoCD, if the cluster owns it,
// removing the operator finalizer that kept it while the cluster was being deleted.
func (r *Reconciler) deleteArgoCDSecret(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: argoCDSecretName(cluster), Namespace: r.OperatorNamespace}
	if err := r.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("failed to get ArgoCD cluster Secret %s: %w", key, err)
	}
	if !metav1.IsControlledBy(secret, cluster) {
		logf.FromContext(ctx).Info("Not deleting ArgoCD cluster Secret controlled by another owner", "secret", key)
		return nil
	}
	if controllerutil.ContainsFinalizer(secret, FinalizerName) {
		patch := client.MergeFromWithOptions(secret.DeepCopy(), client.MergeFromWithOptimisticLock{})
		controllerutil.RemoveFinalizer(secret, FinalizerName)
		if err := r.Patch(ctx, secret, patch); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("failed to release ArgoCD cluster Secret %s: %w", key, err)
		}
	}
	if err := r.Delete(ctx, secret); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to delete ArgoCD cluster Secret %s: %w", key, err)
	}
	return nil
}

// removeFinalizer releases the Cluster. It re-reads the Cluster on conflicts: the garbage collector
// may concurrently remove its own foregroundDeletion finalizer.
func (r *Reconciler) removeFinalizer(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &operatorv1alpha1.Cluster{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(cluster), latest); err != nil {
			return client.IgnoreNotFound(err)
		}
		if !controllerutil.RemoveFinalizer(latest, FinalizerName) {
			return nil
		}
		return r.Update(ctx, latest)
	})
}

// setDeletingCondition reports the progress of the deletion. Failing to write it does not block
// the deletion, so errors are only logged.
func (r *Reconciler) setDeletingCondition(ctx context.Context, cluster *operatorv1alpha1.Cluster, reason, message string) {
	patch := client.MergeFrom(cluster.DeepCopy())
	if !meta.SetStatusCondition(&cluster.Status.Conditions, metav1.Condition{
		Type:               operatorv1alpha1.ConditionTypeDeleting,
		Status:             metav1.ConditionTrue,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: cluster.Generation,
	}) {
		return
	}
	if err := r.Status().Patch(ctx, cluster, patch); client.IgnoreNotFound(err) != nil {
		logf.FromContext(ctx).Error(err, "Failed to update Cluster deletion status")
	}
}
