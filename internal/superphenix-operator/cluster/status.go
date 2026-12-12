package cluster

import (
	"context"
	"fmt"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
)

/*
Cluster State Machine:

Phases:
- "": Initial state, set to Deploying on first reconcile.
- Deploying: Cluster is being provisioned or Superphenix stack is being deployed/updated.
- Deployed: ArgoCD Application is Synced and Health is Healthy (or at least not Degraded).
- OutOfSync: ArgoCD Application is OutOfSync.
- Error: Health check failed, ArgoCD sync failed, or ArgoCD health is Degraded.
- Paused: Synchronization is paused (Pause: true).
- Unknown: ArgoCD sync status is Unknown, or health is Suspended/Missing.

Transitions:
1. Any -> Deploying:
   - When Status.Phase is empty.
   - When a version update is triggered (SuperphenixVersion != Spec.Version).
2. Deploying -> Deployed:
   - When Spec.Version == SuperphenixVersion AND ArgoCD sync status is "Synced".
3. Any -> Paused:
   - When Spec.Pause is true.
4. Paused -> Any:
   - When Spec.Pause is false (returns to previous state on next reconcile).
5. Deployed -> OutOfSync:
   - When ArgoCD sync status becomes "OutOfSync".
6. Any -> Error:
   - When cluster is unreachable.
   - When ArgoCD health is "Degraded".
   - When ArgoCD sync status is anything other than Synced, OutOfSync, Syncing, or Unknown.
*/

// setCondition adds or updates a condition in the status conditions slice.
// If a condition of the same type already exists, it is updated only if the status, reason, or message has changed.
func (r *Reconciler) setCondition(conditions *[]metav1.Condition, newCondition metav1.Condition) {
	for i, c := range *conditions {
		if c.Type == newCondition.Type {
			if c.Status == newCondition.Status && c.Reason == newCondition.Reason && c.Message == newCondition.Message {
				return
			}
			(*conditions)[i] = newCondition
			return
		}
	}
	*conditions = append(*conditions, newCondition)
}

// isSynced checks if the Cluster's ArgoCDSynced condition is True.
func (r *Reconciler) isSynced(cluster *operatorv1alpha1.Cluster) bool {
	for _, c := range cluster.Status.Conditions {
		if c.Type == operatorv1alpha1.ConditionTypeArgoCDSynced && c.Status == metav1.ConditionTrue {
			return true
		}
	}
	return false
}

// statusUpdate carries the outcome of the reconciliation phases into syncStatus.
type statusUpdate struct {
	// App is the cluster's root ArgoCD Application, if it was reconciled.
	App *unstructured.Unstructured
	// Health is what the connection phase observed. Zero values leave the status untouched.
	Health clusterHealth
	// Err is the first error of the connection and argo phases.
	Err error
	// LastSync, when set, replaces Status.LastSync.
	LastSync *metav1.Time
}

// syncStatus centralizes the cluster status and phase management.
// It determines the final status based on the connectivity, ArgoCD application status, and spec.
// It also updates versions, conditions, phase, and handles the status patch to the Kubernetes API.
func (r *Reconciler) syncStatus(ctx context.Context, cluster *operatorv1alpha1.Cluster, update statusUpdate) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	oldStatus := cluster.Status.DeepCopy()
	patch := client.MergeFrom(cluster.DeepCopy())
	paused := cluster.Spec.Lifecycle != nil && cluster.Spec.Lifecycle.Pause

	// 1. Observed versions and inventory.
	applyHealth(cluster, update.Health)
	if update.Err == nil {
		r.refreshSuperphenixVersion(ctx, cluster)
	}
	r.updateAppsStatus(ctx, cluster)

	// 2. Conditions.
	r.updateCompatibilityCondition(ctx, cluster)
	if update.Err != nil {
		r.applyReconcileError(cluster, update.Err)
	}
	if update.App != nil && !paused {
		r.applyApplicationStatus(cluster, update.App)
	}
	if paused {
		r.setCondition(&cluster.Status.Conditions, metav1.Condition{
			Type:    operatorv1alpha1.ConditionTypePaused,
			Status:  metav1.ConditionTrue,
			Reason:  operatorv1alpha1.ReasonPaused,
			Message: "Synchronization is paused",
		})
	}

	// 3. Phase.
	if phase := r.nextPhase(cluster, update.Err, paused); cluster.Status.Phase != phase {
		log.Info("Updating Cluster phase", "oldPhase", cluster.Status.Phase, "newPhase", phase, "cluster", cluster.Name)
		cluster.Status.Phase = phase
	}

	// 4. Aggregate Ready condition.
	r.updateReadyCondition(cluster, update.Err)

	// 5. ObservedGeneration, LastSync and condition timestamps.
	cluster.Status.ObservedGeneration = cluster.Generation
	if update.LastSync != nil {
		cluster.Status.LastSync = update.LastSync
	} else {
		cluster.Status.LastSync = oldStatus.LastSync
	}
	stampConditions(cluster.Status.Conditions, oldStatus.Conditions, cluster.Generation)

	// 6. Patch.
	if err := r.Status().Patch(ctx, cluster, patch); err != nil {
		log.Error(err, "Failed to patch Cluster status")
		return ctrl.Result{RequeueAfter: time.Minute}, err
	}

	return ctrl.Result{}, nil
}

// applyHealth copies what the connection phase observed into the status. Zero values (nothing
// observed) leave the previous values in place.
func applyHealth(cluster *operatorv1alpha1.Cluster, health clusterHealth) {
	if health.KubernetesVersion != "" {
		cluster.Status.KubernetesVersion = health.KubernetesVersion
	}
	if health.NodeCount > 0 {
		cluster.Status.NodeCount = health.NodeCount
	}
	if health.CephClusters != nil {
		cluster.Status.CephClusters = health.CephClusters
	}
}

// refreshSuperphenixVersion sets SuperphenixVersion from the deployed superphenix-system chart.
func (r *Reconciler) refreshSuperphenixVersion(ctx context.Context, cluster *operatorv1alpha1.Cluster) {
	log := logf.FromContext(ctx)
	currentVersion, err := version.GetCurrentClusterVersion(ctx, r, cluster.Name, r.OperatorNamespace)
	if err != nil {
		log.Error(err, "Failed to get current cluster version")
		return
	}
	if currentVersion != "" && cluster.Status.SuperphenixVersion != currentVersion {
		log.Info("Updating superphenix version from deployed chart",
			"oldVersion", cluster.Status.SuperphenixVersion, "newVersion", currentVersion)
		cluster.Status.SuperphenixVersion = currentVersion
	}
}

// classifyReconcileError maps a reconcile error to the condition it should be reported on and the
// reason to use.
func classifyReconcileError(err error) (condType, reason string) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not supported"):
		return operatorv1alpha1.ConditionTypeReady, operatorv1alpha1.ReasonInvalidVersion
	case strings.Contains(msg, "connection.secretRef is required"):
		return operatorv1alpha1.ConditionTypeReachable, operatorv1alpha1.ReasonConnectionConfigError
	case strings.Contains(msg, "invalid secret"):
		return operatorv1alpha1.ConditionTypeReachable, operatorv1alpha1.ReasonInvalidSecret
	case apierrors.IsNotFound(err) || strings.Contains(msg, "not found"):
		// This covers both SecretNotFound and other 404s during reconciliation.
		return operatorv1alpha1.ConditionTypeReachable, operatorv1alpha1.ReasonSecretNotFound
	case strings.Contains(msg, "failed to reconcile clusters ConfigMap"):
		return operatorv1alpha1.ConditionTypeReady, operatorv1alpha1.ReasonConfigMapReconcileFailed
	case strings.Contains(msg, "failed to remove cluster from configmap"):
		return operatorv1alpha1.ConditionTypeReady, operatorv1alpha1.ReasonConfigMapCleanupFailed
	default:
		return operatorv1alpha1.ConditionTypeReady, operatorv1alpha1.ReasonHealthCheckFailed
	}
}

// applyReconcileError records a reconcile error on the condition it belongs to. Reachability
// failures also mark the cluster not Ready.
func (r *Reconciler) applyReconcileError(cluster *operatorv1alpha1.Cluster, err error) {
	condType, reason := classifyReconcileError(err)
	r.setCondition(&cluster.Status.Conditions, metav1.Condition{
		Type:    condType,
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: err.Error(),
	})
	if condType == operatorv1alpha1.ConditionTypeReachable {
		r.setCondition(&cluster.Status.Conditions, metav1.Condition{
			Type:    operatorv1alpha1.ConditionTypeReady,
			Status:  metav1.ConditionFalse,
			Reason:  reason,
			Message: err.Error(),
		})
	}
}

// nextPhase computes the cluster phase. cluster.Status.Phase may already have been updated from the
// ArgoCD Application by applyApplicationStatus.
func (r *Reconciler) nextPhase(cluster *operatorv1alpha1.Cluster, reconcileErr error, paused bool) string {
	phase := cluster.Status.Phase
	switch {
	case reconcileErr != nil:
		phase = operatorv1alpha1.ClusterPhaseError
	case paused:
		phase = operatorv1alpha1.ClusterPhasePaused
	case r.isSynced(cluster):
		phase = operatorv1alpha1.ClusterPhaseDeployed
	case phase == "":
		phase = operatorv1alpha1.ClusterPhaseDeploying
	}

	// Synced, but the deployed version is not the requested one yet.
	deployed := cluster.Status.SuperphenixVersion
	if phase == operatorv1alpha1.ClusterPhaseDeployed && deployed != "" && deployed != cluster.Spec.Version {
		phase = operatorv1alpha1.ClusterPhaseDeploying
	}
	return phase
}

// stampConditions sets ObservedGeneration on every condition and keeps the LastTransitionTime of
// conditions that did not change since the previous status.
func stampConditions(conditions, previous []metav1.Condition, generation int64) {
	now := metav1.Now()
	for i := range conditions {
		c := &conditions[i]
		c.ObservedGeneration = generation
		c.LastTransitionTime = now
		for _, old := range previous {
			if old.Type != c.Type {
				continue
			}
			if old.Status == c.Status && old.Reason == c.Reason && old.Message == c.Message && !old.LastTransitionTime.IsZero() {
				c.LastTransitionTime = old.LastTransitionTime
			}
			break
		}
	}
}

// applyApplicationStatus propagates the status of the ArgoCD Application to the Cluster resource.
// It maps ArgoCD sync and health statuses to Cluster conditions and phases.
func (r *Reconciler) applyApplicationStatus(cluster *operatorv1alpha1.Cluster, app *unstructured.Unstructured) {
	healthStatus, _, _ := unstructured.NestedString(app.Object, "status", "health", "status")
	syncStatus, _, _ := unstructured.NestedString(app.Object, "status", "sync", "status")

	var status metav1.ConditionStatus
	var reason string
	var message string
	var phase string

	switch syncStatus {
	case "Synced":
		status = metav1.ConditionTrue
		reason = operatorv1alpha1.ReasonArgoCDSynced
		message = "ArgoCD Application is synced"
		phase = operatorv1alpha1.ClusterPhaseDeployed
	case "OutOfSync":
		status = metav1.ConditionFalse
		reason = operatorv1alpha1.ReasonArgoCDOutOfSync
		message = "ArgoCD Application is out of sync"
		phase = operatorv1alpha1.ClusterPhaseOutOfSync
	case "Unknown":
		status = metav1.ConditionUnknown
		reason = operatorv1alpha1.ReasonArgoCDUnknown
		message = "ArgoCD Application status is unknown"
		phase = operatorv1alpha1.ClusterPhaseUnknown
	case "Syncing":
		status = metav1.ConditionFalse
		reason = operatorv1alpha1.ReasonArgoCDSyncing
		message = "ArgoCD Application is syncing"
		phase = operatorv1alpha1.ClusterPhaseDeploying
	case "":
		status = metav1.ConditionUnknown
		reason = operatorv1alpha1.ReasonArgoCDUnknown
		message = "ArgoCD Application sync status is not yet available"
		phase = cluster.Status.Phase
		if phase == "" {
			phase = operatorv1alpha1.ClusterPhaseUnknown
		}
	default:
		status = metav1.ConditionFalse
		reason = operatorv1alpha1.ReasonArgoCDSyncFailed
		message = fmt.Sprintf("ArgoCD Application sync status: %s", syncStatus)
		phase = operatorv1alpha1.ClusterPhaseError
	}

	switch healthStatus {
	case "Degraded":
		phase = operatorv1alpha1.ClusterPhaseError
		message = fmt.Sprintf("%s (Health: %s)", message, healthStatus)
		status = metav1.ConditionFalse
		reason = operatorv1alpha1.ReasonHealthCheckFailed
	case "Suspended", "Missing":
		phase = operatorv1alpha1.ClusterPhaseUnknown
		message = fmt.Sprintf("%s (Health: %s)", message, healthStatus)
		status = metav1.ConditionUnknown
	}

	r.setCondition(&cluster.Status.Conditions, metav1.Condition{
		Type:    operatorv1alpha1.ConditionTypeArgoCDSynced,
		Status:  status,
		Reason:  reason,
		Message: message,
	})
	cluster.Status.Phase = phase
}

// updateReadyCondition calculates the aggregate Ready condition for the Cluster.
// It considers reachability, ArgoCD synchronization status, compatibility, and any reconciliation errors.
func (r *Reconciler) updateReadyCondition(cluster *operatorv1alpha1.Cluster, reconcileErr error) {
	reachable := false
	var reachableCond *metav1.Condition
	for i := range cluster.Status.Conditions {
		if cluster.Status.Conditions[i].Type == operatorv1alpha1.ConditionTypeReachable {
			reachableCond = &cluster.Status.Conditions[i]
			if reachableCond.Status == metav1.ConditionTrue {
				reachable = true
			}
			break
		}
	}

	var argoSyncedCond *metav1.Condition
	for i := range cluster.Status.Conditions {
		if cluster.Status.Conditions[i].Type == operatorv1alpha1.ConditionTypeArgoCDSynced {
			argoSyncedCond = &cluster.Status.Conditions[i]
			break
		}
	}

	var compatibleCond *metav1.Condition
	for i := range cluster.Status.Conditions {
		if cluster.Status.Conditions[i].Type == operatorv1alpha1.ConditionTypeCompatibleVersion {
			compatibleCond = &cluster.Status.Conditions[i]
			break
		}
	}

	// Use existing Ready condition if set by syncStatus (e.g. for errors)
	var readyCond *metav1.Condition
	for i := range cluster.Status.Conditions {
		if cluster.Status.Conditions[i].Type == operatorv1alpha1.ConditionTypeReady {
			readyCond = &cluster.Status.Conditions[i]
			break
		}
	}

	readyStatus := metav1.ConditionTrue
	readyReason := operatorv1alpha1.ReasonReconcileSuccess
	readyMessage := "Cluster is ready"

	// If we have an error from the current reconciliation pass, use it.
	if reconcileErr != nil && readyCond != nil && readyCond.Status == metav1.ConditionFalse {
		readyStatus = readyCond.Status
		readyReason = readyCond.Reason
		readyMessage = readyCond.Message
	}

	if !reachable {
		readyStatus = metav1.ConditionFalse
		readyReason = operatorv1alpha1.ReasonConnectionFailed
		readyMessage = "Cluster is unreachable"
		if reachableCond != nil && reachableCond.Message != "" {
			readyMessage = fmt.Sprintf("Cluster is unreachable: %s", reachableCond.Message)
		}
	} else if compatibleCond != nil && compatibleCond.Status == metav1.ConditionFalse {
		readyStatus = metav1.ConditionFalse
		readyReason = compatibleCond.Reason
		readyMessage = compatibleCond.Message
	} else if argoSyncedCond != nil && argoSyncedCond.Status != metav1.ConditionTrue {
		// Only override if not already in Error/False state from reconcileErr
		if readyStatus != metav1.ConditionFalse {
			readyStatus = argoSyncedCond.Status
			readyReason = argoSyncedCond.Reason
			readyMessage = argoSyncedCond.Message
		}
	}

	r.setCondition(&cluster.Status.Conditions, metav1.Condition{
		Type:    operatorv1alpha1.ConditionTypeReady,
		Status:  readyStatus,
		Reason:  readyReason,
		Message: readyMessage,
	})
}

// updateCompatibilityCondition ensures the cluster version is supported by the management version.
func (r *Reconciler) updateCompatibilityCondition(ctx context.Context, cluster *operatorv1alpha1.Cluster) {
	mgmtVersion, err := version.GetCurrentManagementVersion(ctx, r, r.OperatorNamespace)
	if err != nil {
		r.setCondition(&cluster.Status.Conditions, metav1.Condition{
			Type:    operatorv1alpha1.ConditionTypeCompatibleVersion,
			Status:  metav1.ConditionUnknown,
			Reason:  "ManagementVersionUnknown",
			Message: fmt.Sprintf("Failed to get management version: %v", err),
		})
		return
	}

	if mgmtVersion == "" {
		// Management version not found.
		r.setCondition(&cluster.Status.Conditions, metav1.Condition{
			Type:    operatorv1alpha1.ConditionTypeCompatibleVersion,
			Status:  metav1.ConditionTrue,
			Reason:  operatorv1alpha1.ReasonCompatibleVersion,
			Message: "Management version could not be determined, assuming compatible",
		})
		return
	}

	err = version.IsClusterCompatibleWithOperator(cluster.Spec.Version, mgmtVersion)
	status := metav1.ConditionTrue
	reason := operatorv1alpha1.ReasonCompatibleVersion
	message := "Cluster version is compatible with management version"
	if err != nil {
		status = metav1.ConditionFalse
		reason = operatorv1alpha1.ReasonIncompatibleVersion
		message = err.Error()
	}

	r.setCondition(&cluster.Status.Conditions, metav1.Condition{
		Type:    operatorv1alpha1.ConditionTypeCompatibleVersion,
		Status:  status,
		Reason:  reason,
		Message: message,
	})
}

// updateAppsStatus refreshes cluster.Status.Apps with one entry per ArgoCD Application handled
// by the cluster's root app-of-apps. The root Application itself is excluded so the map reflects
// only the components it manages. Listing errors are non-fatal: the previous map is preserved so
// a transient failure does not blank out the reported state.
func (r *Reconciler) updateAppsStatus(ctx context.Context, cluster *operatorv1alpha1.Cluster) {
	log := logf.FromContext(ctx)

	subApps, err := r.listSubApplications(ctx, cluster)
	if err != nil {
		log.Error(err, "Failed to list sub-applications, preserving existing Apps status")
		return
	}

	apps := make(map[string]operatorv1alpha1.ClusterApp, len(subApps))
	for i := range subApps {
		app := &subApps[i]
		name := app.GetName()
		if name == "" || name == cluster.Name {
			continue
		}
		apps[name] = buildClusterApp(app)
	}

	if len(apps) == 0 {
		cluster.Status.Apps = nil
		return
	}
	cluster.Status.Apps = apps
}

// buildClusterApp extracts the observable fields the operator reports for a single ArgoCD
// Application. Missing or unparseable fields are left at their zero value rather than causing
// the whole entry to be dropped.
func buildClusterApp(app *unstructured.Unstructured) operatorv1alpha1.ClusterApp {
	entry := operatorv1alpha1.ClusterApp{Name: app.GetName()}

	if healthStatus, _, _ := unstructured.NestedString(app.Object, "status", "health", "status"); healthStatus != "" {
		entry.Status = healthStatus
	}

	entry.Version = applicationTargetRevision(app)

	if reconciledAt, _, _ := unstructured.NestedString(app.Object, "status", "reconciledAt"); reconciledAt != "" {
		if t, err := time.Parse(time.RFC3339, reconciledAt); err == nil {
			mt := metav1.NewTime(t)
			entry.LastRefresh = &mt
		}
	}

	if finishedAt, _, _ := unstructured.NestedString(app.Object, "status", "operationState", "finishedAt"); finishedAt != "" {
		if t, err := time.Parse(time.RFC3339, finishedAt); err == nil {
			mt := metav1.NewTime(t)
			entry.LastSync = &mt
		}
	}

	return entry
}

// applicationTargetRevision returns the target revision of the Application, handling both the
// single-source (spec.source.targetRevision) and multi-source (spec.sources[0].targetRevision)
// layouts. Returns an empty string when neither is set.
func applicationTargetRevision(app *unstructured.Unstructured) string {
	if rev, found, _ := unstructured.NestedString(app.Object, "spec", "source", "targetRevision"); found && rev != "" {
		return rev
	}
	sources, found, _ := unstructured.NestedSlice(app.Object, "spec", "sources")
	if !found || len(sources) == 0 {
		return ""
	}
	first, ok := sources[0].(map[string]any)
	if !ok {
		return ""
	}
	rev, _, _ := unstructured.NestedString(first, "targetRevision")
	return rev
}
