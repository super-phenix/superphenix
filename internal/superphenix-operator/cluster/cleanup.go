package cluster

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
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
// AppProject and the ArgoCD cluster Secret.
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
	// An Application of that name that belongs to another owner (e.g. the talos-manager Application
	// of a Cluster named "foo", for a Cluster named "talos-manager-foo") is left alone.
	if root != nil && !belongsToCluster(root, cluster) {
		logf.FromContext(ctx).Info("Not deleting root Application of another owner", "application", root.GetName())
		root = nil
	}
	if root != nil {
		if root.GetDeletionTimestamp() == nil {
			pending, err := r.applyDeletionPolicy(ctx, cluster, root)
			if err != nil || pending != nil {
				return pending, err
			}
		}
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
	// or the root was removed without its finalizer) and talos-manager. They are deleted with the
	// ArgoCD finalizer only when cleanupOnDeletion is set.
	apps, err := r.listSubApplications(ctx, cluster)
	if err != nil {
		return nil, err
	}
	talosManager, err := r.getArgoObject(ctx, argocd.ApplicationGVK, talosManagerAppName(cluster))
	if err != nil {
		return nil, fmt.Errorf("failed to get talos-manager Application: %w", err)
	}
	if talosManager != nil && belongsToCluster(talosManager, cluster) {
		apps = append(apps, *talosManager)
	}

	var remaining []string
	for i := range apps {
		// No chart renders these Applications any more: the operator makes their finalizer match
		// cleanupOnDeletion, which may have changed since they were created.
		if err := r.setCascadeFinalizer(ctx, &apps[i], lifecycleOf(cluster).CleanupOnDeletion); err != nil {
			return nil, err
		}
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
	gone, err := r.deleteArgoCDSecret(ctx, cluster)
	if err != nil {
		return nil, err
	}
	if !gone {
		return &pendingDeletion{
			reason:  operatorv1alpha1.ReasonDeletingClusterSecret,
			message: fmt.Sprintf("Waiting for the ArgoCD cluster Secret %s to be released by its other finalizers", argoCDSecretName(cluster)),
		}, nil
	}
	return nil, nil
}

// deleteRootApplication deletes the root Application, unless it is already being deleted. It carries
// the ArgoCD resources finalizer: applyDeletionPolicy adds it to Applications created by earlier
// versions, which only had it with cleanupOnDeletion.
func (r *Reconciler) deleteRootApplication(ctx context.Context, root *unstructured.Unstructured) error {
	if root.GetDeletionTimestamp() != nil {
		return nil
	}
	if err := r.Delete(ctx, root); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to delete root Application %s: %w", root.GetName(), err)
	}
	return nil
}

// applyDeletionPolicy makes ArgoCD bring the child Applications up to date with the Cluster before
// the root Application is deleted, so their finalizers match the current cleanupOnDeletion: a child
// keeping a stale finalizer would have its workloads deleted although cleanupOnDeletion is false,
// or left in place although it is true. It returns a non-nil pendingDeletion until it is done.
//
// The root Application and the AppProject are updated first, as the Cluster may have changed since
// the last reconcile (e.g. it was unpaused or cleanupOnDeletion was changed with the deletion).
func (r *Reconciler) applyDeletionPolicy(
	ctx context.Context, cluster *operatorv1alpha1.Cluster, root *unstructured.Unstructured,
) (*pendingDeletion, error) {
	lc := lifecycleOf(cluster)
	if lc.Pause {
		return &pendingDeletion{
			reason: operatorv1alpha1.ReasonDeletionBlockedByPause,
			message: fmt.Sprintf("The cluster is paused, so ArgoCD cannot apply cleanupOnDeletion=%t to its Applications "+
				"before deleting them. Set spec.lifecycle.pause to false to go on with the deletion.", lc.CleanupOnDeletion),
		}, nil
	}

	if err := r.updateAppProjectForDeletion(ctx, cluster); err != nil {
		return nil, err
	}
	updated, err := r.updateRootApplicationForDeletion(ctx, cluster, root)
	if err != nil {
		return nil, err
	}
	if updated {
		return &pendingDeletion{
			reason: operatorv1alpha1.ReasonApplyingDeletionPolicy,
			message: fmt.Sprintf("Applying the current spec to the root Application %s, then waiting for ArgoCD to sync it with cleanupOnDeletion=%t",
				root.GetName(), lc.CleanupOnDeletion),
		}, nil
	}
	return r.rootSyncPending(ctx, cluster, root)
}

// updateAppProjectForDeletion updates the spec of the cluster's AppProject, if it exists, so it no
// longer blocks syncs once the cluster is unpaused. It is not created if missing, and is updated
// even when terminating (deleted by the garbage collector with a foreground Cluster deletion).
func (r *Reconciler) updateAppProjectForDeletion(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	project, err := r.getArgoObject(ctx, argocd.AppProjectGVK, cluster.Name)
	if err != nil {
		return fmt.Errorf("failed to get AppProject %s: %w", cluster.Name, err)
	}
	if project == nil || !metav1.IsControlledBy(project, cluster) {
		return nil
	}
	spec := r.buildAppProjectSpec(cluster)
	if current, _, _ := unstructured.NestedMap(project.Object, "spec"); equality.Semantic.DeepEqual(current, spec) {
		return nil
	}
	if err := unstructured.SetNestedMap(project.Object, spec, "spec"); err != nil {
		return err
	}
	if err := r.Update(ctx, project); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to update AppProject %s: %w", project.GetName(), err)
	}
	return nil
}

// updateRootApplicationForDeletion updates the spec of the root Application to the current Cluster
// and reports whether it changed. The update is guarded by the resourceVersion of root, so a root
// Application deleted meanwhile is never re-created.
func (r *Reconciler) updateRootApplicationForDeletion(
	ctx context.Context, cluster *operatorv1alpha1.Cluster, root *unstructured.Unstructured,
) (bool, error) {
	spec, err := r.buildApplicationSpec(cluster)
	if err != nil {
		return false, err
	}
	current, _, _ := unstructured.NestedMap(root.Object, "spec")
	if controllerutil.ContainsFinalizer(root, argocd.ResourcesFinalizer) && equality.Semantic.DeepEqual(current, spec) {
		return false, nil
	}
	resourceVersion := root.GetResourceVersion()
	controllerutil.AddFinalizer(root, argocd.ResourcesFinalizer)
	if err := unstructured.SetNestedMap(root.Object, spec, "spec"); err != nil {
		return false, err
	}
	if err := r.Update(ctx, root); err != nil {
		if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
			// Changed meanwhile: it is read again on the next attempt.
			return true, nil
		}
		return false, fmt.Errorf("failed to update root Application %s: %w", root.GetName(), err)
	}
	return root.GetResourceVersion() != resourceVersion, nil
}

// argoCDSpecErrorConditions are the Application conditions ArgoCD sets when it cannot compare the
// Application with its source (e.g. an unavailable chart revision): its status no longer tells
// whether the child Applications match the current spec.
var argoCDSpecErrorConditions = []string{"ComparisonError", "InvalidSpecError"}

// rootSyncPending reports whether ArgoCD still has to sync the root Application with its current
// spec. It is done once ArgoCD successfully compared the root with its current source and every
// child Application is in sync, apart from those only waiting to be pruned: the chart no longer
// renders them, so the operator sets their finalizer itself (setCascadeFinalizer) before the root
// deletion cascades to them.
//
// A sync running for longer than SyncTimeout is terminated, as the periodic sync does: deletion
// then waits for the next one.
func (r *Reconciler) rootSyncPending(
	ctx context.Context, cluster *operatorv1alpha1.Cluster, root *unstructured.Unstructured,
) (*pendingDeletion, error) {
	cleanupOnDeletion := lifecycleOf(cluster).CleanupOnDeletion
	waiting := func(what string) *pendingDeletion {
		return &pendingDeletion{
			reason: operatorv1alpha1.ReasonApplyingDeletionPolicy,
			message: fmt.Sprintf("Waiting for ArgoCD to %s the root Application %s with cleanupOnDeletion=%t",
				what, root.GetName(), cleanupOnDeletion),
		}
	}
	blocked := func(problem, details string) *pendingDeletion {
		return &pendingDeletion{
			reason: operatorv1alpha1.ReasonDeletionBlockedBySyncFailure,
			message: fmt.Sprintf("ArgoCD failed to %s the root Application %s with cleanupOnDeletion=%t (%s). "+
				"Fix the error, or sync the root Application, to go on with the deletion.",
				problem, root.GetName(), cleanupOnDeletion, details),
		}
	}

	phase, _, _ := unstructured.NestedString(root.Object, "status", "operationState", "phase")
	switch phase {
	case operationPhaseTerminating:
		return waiting("terminate a stale sync of"), nil
	case operationPhaseRunning:
		if !r.operationStale(root) {
			return waiting("sync"), nil
		}
		if err := r.terminateOperation(ctx, root); client.IgnoreNotFound(err) != nil && !apierrors.IsConflict(err) {
			return nil, fmt.Errorf("failed to terminate the stale sync of root Application %s: %w", root.GetName(), err)
		}
		logf.FromContext(ctx).Info("Requested termination of stale sync", "name", root.GetName(), "syncTimeout", r.SyncTimeout)
		return waiting("terminate a stale sync of"), nil
	}

	conditions, _, _ := unstructured.NestedSlice(root.Object, "status", "conditions")
	for _, c := range conditions {
		cond, ok := c.(map[string]any)
		if ok && slices.Contains(argoCDSpecErrorConditions, fmt.Sprint(cond["type"])) {
			return blocked("compare", fmt.Sprintf("%v: %v", cond["type"], cond["message"])), nil
		}
	}

	source, _, _ := unstructured.NestedMap(root.Object, "spec", "source")
	compared, found, _ := unstructured.NestedMap(root.Object, "status", "sync", "comparedTo", "source")
	if !found || !equality.Semantic.DeepEqual(source, compared) {
		return waiting("refresh"), nil
	}

	var outOfSync []string
	resources, _, _ := unstructured.NestedSlice(root.Object, "status", "resources")
	for _, res := range resources {
		resource, ok := res.(map[string]any)
		if !ok || resource["status"] == "Synced" {
			continue
		}
		if resource["requiresPruning"] == true {
			if err := r.setPrunedChildFinalizer(ctx, cluster, resource); err != nil {
				return nil, err
			}
			continue
		}
		outOfSync = append(outOfSync, fmt.Sprintf("%v/%v", resource["kind"], resource["name"]))
	}
	if len(outOfSync) == 0 {
		return nil, nil
	}

	if phase == operationPhaseFailed || phase == operationPhaseError {
		message, _, _ := unstructured.NestedString(root.Object, "status", "operationState", "message")
		return blocked("sync", message+". Out of sync: "+strings.Join(outOfSync, ", ")), nil
	}
	return &pendingDeletion{
		reason: operatorv1alpha1.ReasonApplyingDeletionPolicy,
		message: fmt.Sprintf("Waiting for ArgoCD to sync the root Application %s with cleanupOnDeletion=%t. Out of sync: %s",
			root.GetName(), cleanupOnDeletion, strings.Join(outOfSync, ", ")),
	}, nil
}

// setPrunedChildFinalizer sets the ArgoCD finalizer of a child Application the root Application only
// waits to prune according to cleanupOnDeletion. Other resources are ignored, and so is an
// Application of that name that does not belong to the cluster (e.g. the root Application of a
// Cluster named like the removed child, "<cluster>-<app>").
func (r *Reconciler) setPrunedChildFinalizer(
	ctx context.Context, cluster *operatorv1alpha1.Cluster, resource map[string]any,
) error {
	if resource["group"] != argocd.ApplicationGVK.Group || resource["kind"] != argocd.ApplicationGVK.Kind {
		return nil
	}
	name, _ := resource["name"].(string)
	if namespace, _ := resource["namespace"].(string); name == "" || (namespace != "" && namespace != r.OperatorNamespace) {
		return nil
	}
	app, err := r.getArgoObject(ctx, argocd.ApplicationGVK, name)
	if err != nil {
		return fmt.Errorf("failed to get Application %s: %w", name, err)
	}
	if app == nil || !belongsToCluster(app, cluster) {
		return nil
	}
	return r.setCascadeFinalizer(ctx, app, lifecycleOf(cluster).CleanupOnDeletion)
}

// setCascadeFinalizer adds or removes the ArgoCD finalizer of an Application, unless it is already
// being deleted.
func (r *Reconciler) setCascadeFinalizer(ctx context.Context, app *unstructured.Unstructured, cascade bool) error {
	if app.GetDeletionTimestamp() != nil || controllerutil.ContainsFinalizer(app, argocd.ResourcesFinalizer) == cascade {
		return nil
	}
	patch := client.MergeFromWithOptions(app.DeepCopy(), client.MergeFromWithOptimisticLock{})
	argocd.SetResourcesFinalizer(app, cascade)
	if err := r.Patch(ctx, app, patch); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to set the ArgoCD finalizer of Application %s: %w", app.GetName(), err)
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
	// Another controller may have added a finalizer since obj was read: only a live read (ArgoCD
	// objects are not cached) tells it is gone.
	live, err := r.getArgoObject(ctx, obj.GroupVersionKind(), obj.GetName())
	if err != nil {
		return false, fmt.Errorf("failed to get %s %s: %w", obj.GetKind(), obj.GetName(), err)
	}
	return live == nil, nil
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
// removing the operator finalizer that kept it while the cluster was being deleted. It reports
// whether the Secret is gone: it is not while finalizers of other controllers still hold it. A
// Secret the cluster does not own is left alone and reported as gone.
func (r *Reconciler) deleteArgoCDSecret(ctx context.Context, cluster *operatorv1alpha1.Cluster) (bool, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: argoCDSecretName(cluster), Namespace: r.OperatorNamespace}
	if err := r.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, fmt.Errorf("failed to get ArgoCD cluster Secret %s: %w", key, err)
	}
	if !metav1.IsControlledBy(secret, cluster) {
		logf.FromContext(ctx).Info("Not deleting ArgoCD cluster Secret controlled by another owner", "secret", key)
		return true, nil
	}
	if controllerutil.ContainsFinalizer(secret, FinalizerName) {
		patch := client.MergeFromWithOptions(secret.DeepCopy(), client.MergeFromWithOptimisticLock{})
		controllerutil.RemoveFinalizer(secret, FinalizerName)
		if err := r.Patch(ctx, secret, patch); err != nil {
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			return false, fmt.Errorf("failed to release ArgoCD cluster Secret %s: %w", key, err)
		}
	}
	if secret.DeletionTimestamp == nil {
		if err := r.Delete(ctx, secret); err != nil {
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			return false, fmt.Errorf("failed to delete ArgoCD cluster Secret %s: %w", key, err)
		}
	}
	// Another controller may have added a finalizer meanwhile: only a live read tells it is gone.
	if err := r.Get(ctx, key, &corev1.Secret{}); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, fmt.Errorf("failed to get ArgoCD cluster Secret %s: %w", key, err)
	}
	return false, nil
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

// setDeletingCondition reports the progress of the deletion in the Deleting condition and the phase:
// DeletionBlocked when the user has to act, Deleting otherwise. Failing to write it does not block
// the deletion, so errors are only logged.
func (r *Reconciler) setDeletingCondition(ctx context.Context, cluster *operatorv1alpha1.Cluster, reason, message string) {
	patch := client.MergeFrom(cluster.DeepCopy())
	phase := operatorv1alpha1.ClusterPhaseDeleting
	if reason == operatorv1alpha1.ReasonDeletionBlockedByPause || reason == operatorv1alpha1.ReasonDeletionBlockedBySyncFailure {
		phase = operatorv1alpha1.ClusterPhaseDeletionBlocked
	}
	phaseChanged := cluster.Status.Phase != phase
	cluster.Status.Phase = phase
	if !meta.SetStatusCondition(&cluster.Status.Conditions, metav1.Condition{
		Type:               operatorv1alpha1.ConditionTypeDeleting,
		Status:             metav1.ConditionTrue,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: cluster.Generation,
	}) && !phaseChanged {
		return
	}
	if err := r.Status().Patch(ctx, cluster, patch); client.IgnoreNotFound(err) != nil {
		logf.FromContext(ctx).Error(err, "Failed to update Cluster deletion status")
	}
}
