package cluster

import (
	"context"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/metrics"
	"github.com/super-phenix/superphenix/pkg/argocd"
)

const (
	// FinalizerName is the name of the finalizer used to clean up the cluster when it is deleted.
	FinalizerName = "operator.superphenix.net/finalizer"
)

var (
	errConfig        = fmt.Errorf("configuration error")
	errPhaseFailed   = errors.New("reconciliation phase failed")
	errInvalidSecret = fmt.Errorf("invalid secret")

	errInsecureDenied = "insecure=true is not allowed (TLS verification cannot be disabled); provide caData or start the operator with --allow-insecure-cluster-connections"
)

// +kubebuilder:rbac:groups=operator.superphenix.net,resources=clusters,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=clusters/finalizers,verbs=update
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=projects,verbs=get;list;watch
// +kubebuilder:rbac:groups=argoproj.io,resources=applications;appprojects,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets;configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch

// Reconciler reconciles a Cluster object.
type Reconciler struct {
	client.Client
	Scheme                *runtime.Scheme
	OperatorNamespace     string
	ClustersConfigMapName string
	SystemChartURL        string
	SystemChartName       string
	SystemChartVersion    string
	SyncPeriod            time.Duration
	SyncTimeout           time.Duration

	// ArgoCDWatcher handles dynamic watching of ArgoCD Applications.
	ArgoCDWatcher *argocd.Watcher

	// talos-manager chart configuration.
	TalosManagerChartURL     string
	TalosManagerChartVersion string

	// DisableVersionValidation disables validation of versions entirely.
	DisableVersionValidation bool

	// AllowInsecureClusterConnections allows connection Secrets to request `insecure: "true"`,
	// which disables TLS verification of the remote cluster. Disabled by default.
	AllowInsecureClusterConnections bool

	// RedfishInsecureSkipVerify disables TLS verification when talking to Redfish/BMC endpoints
	// during PXE setup. Disabled by default.
	RedfishInsecureSkipVerify bool

	// ToolboxEnabled controls whether the toolbox kubeconfig secrets are reconciled.
	ToolboxEnabled bool
}

// SetupWithManager sets up the controller with the Manager.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	c, err := ctrl.NewControllerManagedBy(mgr).
		For(&operatorv1alpha1.Cluster{}, // Status updates do not bump the generation: skipping them avoids reconcile loops.
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(
			&metav1.PartialObjectMetadata{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "v1",
					Kind:       "Secret",
				},
			},
			handler.EnqueueRequestsFromMapFunc(r.findClustersForSecret),
		).
		Named("cluster").
		Build(r)
	if err != nil {
		return err
	}
	r.ArgoCDWatcher = argocd.NewWatcher(r.Client, r.Scheme, r.RESTMapper(), c, mgr.GetCache())
	return nil
}

func (r *Reconciler) findClustersForSecret(ctx context.Context, secret client.Object) []reconcile.Request {
	clusterList := &operatorv1alpha1.ClusterList{}
	listOpts := []client.ListOption{}
	if r.OperatorNamespace != "" {
		listOpts = append(listOpts, client.InNamespace(r.OperatorNamespace))
	}
	err := r.List(ctx, clusterList, listOpts...)
	if err != nil {
		return nil
	}

	var requests []reconcile.Request
	for i := range clusterList.Items {
		cluster := &clusterList.Items[i]
		if cluster.Spec.Connection == nil || cluster.Spec.Connection.SecretRef == nil {
			continue
		}
		if cluster.Spec.Connection.SecretRef.Key(cluster.Namespace) == client.ObjectKeyFromObject(secret) {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(cluster)})
		}
	}
	return requests
}

// Reconcile is used to reconcile the state of Superphenix clusters with their definition.
// It is called on creations, updates, deletions, and re-queuing.
// This function handles retrieving the cluster object and the finalizer logic.
// It then defers the actual reconciliation/cleanup to other functions.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	res, err := r.reconcile(ctx, req)
	result := metrics.Result(res, err, r.SyncPeriod)
	if errors.Is(err, errPhaseFailed) {
		// Already recorded in the status and retried on RequeueAfter, not through controller-runtime's backoff.
		result, err = metrics.ResultRequeue, nil
	}
	metrics.ObserveReconcile("cluster", start, result)
	return res, err
}

func (r *Reconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	// Only sync clusters that are in the namespace of the controller
	if r.OperatorNamespace != "" && req.Namespace != r.OperatorNamespace {
		return ctrl.Result{}, nil
	}

	// Fetch the Cluster instance
	cluster := &operatorv1alpha1.Cluster{}
	err := r.Get(ctx, req.NamespacedName, cluster)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// Check if ArgoCD CRDs are installed, as we can't proceed without them.
	if err := argocd.CheckCRDs(ctx, r.RESTMapper()); err != nil {
		logf.FromContext(ctx).Info("ArgoCD is not installed, skipping reconciliation")
		return ctrl.Result{RequeueAfter: time.Minute}, nil
	}

	// Examine DeletionTimestamp to determine if the cluster is under deletion
	if !cluster.DeletionTimestamp.IsZero() {
		// The cluster is being deleted and the finalizer is present, so clean it up
		if controllerutil.ContainsFinalizer(cluster, FinalizerName) {
			if err := r.cleanupCluster(ctx, cluster); err != nil {
				// Update status with the cleanup error
				if _, syncErr := r.syncStatus(ctx, cluster, statusUpdate{Err: err}); syncErr != nil {
					logf.FromContext(ctx).Error(syncErr, "Failed to update status after cleanup failure")
				}
				return ctrl.Result{RequeueAfter: time.Minute}, err
			}

			controllerutil.RemoveFinalizer(cluster, FinalizerName)
			if err := r.Update(ctx, cluster); err != nil {
				return ctrl.Result{RequeueAfter: time.Minute}, err
			}
		}
		metrics.DeleteCluster(cluster.Namespace, cluster.Name)

		return ctrl.Result{}, nil
	}

	// Add the finalizer if it doesn't exist to prevent the cluster from being deleted without cleaning up
	if !controllerutil.ContainsFinalizer(cluster, FinalizerName) {
		controllerutil.AddFinalizer(cluster, FinalizerName)
		if err := r.Update(ctx, cluster); err != nil {
			return ctrl.Result{RequeueAfter: time.Minute}, err
		}
	}

	// Handle the reconciling logic for the cluster
	return r.reconcileCluster(ctx, cluster)
}

// reconcileCluster checks that the cluster can be reached and administered, then deploys the
// Superphenix stack on it. It runs every SyncPeriod to correct drift and re-check reachability.
//
// The work is split into phases, each returning its own result:
//  1. connection: credentials and reachability;
//  2. argo: AppProject, spec validation, root Application, clusters ConfigMap;
//  3. talos (and pxe): talos-manager Application and generated connection Secret;
//  4. status: conditions and phase are written from the results above, then sub-applications
//     are periodically re-synced.
//
// A failed phase is recorded in the status and the cluster is retried after a minute. Reconcile
// does not return it to controller-runtime (errPhaseFailed only classifies the metric).
func (r *Reconciler) reconcileCluster(ctx context.Context, cluster *operatorv1alpha1.Cluster) (ctrl.Result, error) {
	conn := r.runConnectionPhase(ctx, cluster)
	argo := r.runArgoPhase(ctx, cluster, conn.Err)
	talos := r.runTalosPhase(ctx, cluster)

	// Try to start the ArgoCD Application watch if not already started.
	r.ArgoCDWatcher.EnsureWatch(ctx, &operatorv1alpha1.Cluster{})

	update := statusUpdate{App: argo.App, Health: conn.Health, Err: firstError(argo.Err, talos.Err)}
	if res, err := r.syncStatus(ctx, cluster, update); err != nil || !res.IsZero() {
		return res, err
	}
	r.recordClusterMetrics(cluster, argo.App)

	r.periodicSync(ctx, cluster, update)

	if update.Err != nil {
		return ctrl.Result{RequeueAfter: time.Minute}, fmt.Errorf("%w: %w", errPhaseFailed, update.Err)
	}
	return ctrl.Result{RequeueAfter: r.SyncPeriod}, nil
}

// periodicSync re-syncs the cluster's ArgoCD Applications to correct drift, unless the cluster is
// paused or in manual mode. It runs after a successful reconcile, and also while the cluster is not
// Ready (ArgoCD drift, health issues, connectivity errors) since a sync may be what fixes it.
func (r *Reconciler) periodicSync(ctx context.Context, cluster *operatorv1alpha1.Cluster, update statusUpdate) {
	if lc := lifecycleOf(cluster); lc.Pause || lc.Manual {
		return
	}
	if update.Err != nil && meta.IsStatusConditionTrue(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeReady) {
		return
	}
	if !r.runPeriodicSync(ctx, cluster) {
		return
	}

	now := metav1.Now()
	update.LastSync = &now
	if _, err := r.syncStatus(ctx, cluster, update); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to update LastSync in status")
	}
}

// recordClusterMetrics exports the cluster's health and root Application sync time.
func (r *Reconciler) recordClusterMetrics(cluster *operatorv1alpha1.Cluster, app *unstructured.Unstructured) {
	metrics.SetClusterHealth(cluster.Namespace, cluster.Name,
		meta.IsStatusConditionTrue(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeReady),
		meta.IsStatusConditionTrue(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeReachable))
	if app != nil {
		if lastSync := buildClusterApp(app).LastSync; lastSync != nil {
			metrics.SetClusterLastSync(cluster.Namespace, cluster.Name, lastSync.Time)
		}
	}
}
