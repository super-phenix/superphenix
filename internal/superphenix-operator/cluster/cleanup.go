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

// deletionPollInterval is how often a Cluster being deleted is checked again while some of its
// ArgoCD objects are still present. The operator deletes them without ArgoCD finalizers, so they
// usually disappear at once; waiting only happens when something else still holds them.
const deletionPollInterval = 5 * time.Second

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
	log.Info("Cluster removed from ArgoCD; the workloads running on it were left in place", "cluster", cluster.Name)
	return ctrl.Result{}, nil
}

// cleanupCluster removes, in order, the cluster's root Application, its child Applications and
// talos-manager Application, its AppProject and its ArgoCD cluster Secret, then its entry in the
// clusters ConfigMap. It never deletes anything deployed by those Applications: every ArgoCD
// finalizer is removed before an Application is deleted, so ArgoCD only drops the object.
//
// It returns a non-nil pendingDeletion while an object is still present.
func (r *Reconciler) cleanupCluster(ctx context.Context, cluster *operatorv1alpha1.Cluster) (*pendingDeletion, error) {
	// 1. Root Application. It goes first: while it exists, its self-heal re-applies the child
	// Applications, finalizers included, and would undo step 2.
	root, err := r.getArgoObject(ctx, argocd.ApplicationGVK, cluster.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to get root Application %s: %w", cluster.Name, err)
	}
	if root != nil {
		gone, err := r.deleteArgoObject(ctx, root, true)
		if err != nil {
			return nil, fmt.Errorf("failed to delete root Application %s: %w", root.GetName(), err)
		}
		if !gone {
			return &pendingDeletion{
				reason:  operatorv1alpha1.ReasonDeletingApplications,
				message: fmt.Sprintf("Waiting for root Application %s to be deleted%s", root.GetName(), heldBy(root)),
			}, nil
		}
	}

	// 2. Child Applications (created by the root Application) and talos-manager.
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
		gone, err := r.deleteArgoObject(ctx, &apps[i], true)
		if err != nil {
			return nil, fmt.Errorf("failed to delete Application %s: %w", apps[i].GetName(), err)
		}
		if !gone {
			remaining = append(remaining, apps[i].GetName()+heldBy(&apps[i]))
		}
	}
	if len(remaining) > 0 {
		return &pendingDeletion{
			reason:  operatorv1alpha1.ReasonDeletingApplications,
			message: "Waiting for Applications to be deleted: " + strings.Join(remaining, ", "),
		}, nil
	}

	// 3. AppProject. Its ArgoCD finalizer is kept: ArgoCD removes it once no Application uses the
	// project, which protects Applications created outside the operator that still use it.
	project, err := r.getArgoObject(ctx, argocd.AppProjectGVK, cluster.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to get AppProject %s: %w", cluster.Name, err)
	}
	if project != nil && metav1.IsControlledBy(project, cluster) {
		gone, err := r.deleteArgoObject(ctx, project, false)
		if err != nil {
			return nil, fmt.Errorf("failed to delete AppProject %s: %w", project.GetName(), err)
		}
		if !gone {
			return &pendingDeletion{
				reason: operatorv1alpha1.ReasonDeletingAppProject,
				message: fmt.Sprintf("Waiting for AppProject %s to be deleted (ArgoCD releases it once no Application uses it)%s",
					project.GetName(), heldBy(project)),
			}, nil
		}
	}

	// 4. ArgoCD cluster Secret, last: ArgoCD no longer needs to reach the cluster.
	if err := r.deleteArgoCDSecret(ctx, cluster); err != nil {
		return nil, err
	}

	// 5. Clusters ConfigMap entry.
	if err := r.removeClusterFromConfigMap(ctx, cluster); err != nil {
		return nil, fmt.Errorf("failed to remove cluster from configmap: %w", err)
	}
	return nil, nil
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

// deleteArgoObject deletes obj and reports whether it is gone.
//
// With orphan set, the ArgoCD finalizers are removed first, so ArgoCD drops the object without
// deleting what it deployed. The delete is then conditioned on the resourceVersion that was checked
// to carry no ArgoCD finalizer: if anything adds one back in between (a sync of a parent Application),
// the delete is rejected and retried on the next pass instead of cascading.
func (r *Reconciler) deleteArgoObject(ctx context.Context, obj *unstructured.Unstructured, orphan bool) (bool, error) {
	if orphan {
		if kept := argocd.WithoutFinalizers(obj.GetFinalizers()); len(kept) != len(obj.GetFinalizers()) {
			patch := client.MergeFromWithOptions(obj.DeepCopy(), client.MergeFromWithOptimisticLock{})
			obj.SetFinalizers(kept)
			if err := r.Patch(ctx, obj, patch); err != nil {
				return deletionOutcome(err)
			}
		}
	}

	if obj.GetDeletionTimestamp() == nil {
		opts := []client.DeleteOption{client.PropagationPolicy(metav1.DeletePropagationBackground)}
		if orphan {
			rv := obj.GetResourceVersion()
			opts = append(opts, client.Preconditions{ResourceVersion: &rv})
		}
		if err := r.Delete(ctx, obj, opts...); err != nil {
			return deletionOutcome(err)
		}
	}

	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(obj.GroupVersionKind())
	if err := r.Get(ctx, client.ObjectKeyFromObject(obj), current); err != nil {
		return deletionOutcome(err)
	}
	obj.SetFinalizers(current.GetFinalizers())
	return false, nil
}

// deletionOutcome maps an API error met while deleting an object: NotFound means it is gone, a
// Conflict means it changed meanwhile and is retried on the next pass.
func deletionOutcome(err error) (bool, error) {
	switch {
	case apierrors.IsNotFound(err):
		return true, nil
	case apierrors.IsConflict(err):
		return false, nil
	default:
		return false, err
	}
}

// heldBy describes the finalizers still holding obj, if any.
func heldBy(obj client.Object) string {
	if len(obj.GetFinalizers()) == 0 {
		return ""
	}
	return fmt.Sprintf(" (held by finalizers: %s)", strings.Join(obj.GetFinalizers(), ", "))
}

// deleteArgoCDSecret deletes the Secret registering the cluster in ArgoCD, if the cluster owns it.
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
