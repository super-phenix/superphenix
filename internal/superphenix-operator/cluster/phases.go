package cluster

import (
	"context"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/metrics"
	"github.com/super-phenix/superphenix/pkg/argocd"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

// inClusterDestination is the name ArgoCD gives the cluster it runs in.
const inClusterDestination = "in-cluster"

// phase identifies one stage of the Cluster reconciliation. It is also the "phase" label of the
// superphenix_operator_cluster_phase_duration_seconds metric.
type phase string

const (
	// phaseConnection prepares cluster credentials (ArgoCD cluster Secret, toolbox kubeconfig)
	// and checks that the cluster API server can be reached.
	phaseConnection phase = "connection"
	// phaseArgo reconciles the ArgoCD AppProject, validates the spec, reconciles the root
	// Application and the shared clusters ConfigMap.
	phaseArgo phase = "argo"
	// phaseTalos reconciles (or removes) the talos-manager Application and the connection
	// Secret generated from the talos-operator kubeconfig.
	phaseTalos phase = "talos"
	// phasePXE configures PXE boot through Redfish on nodes that still need it (Full mode only).
	phasePXE phase = "pxe"
)

// clusterHealth is what the connection phase observed on a reachable cluster.
type clusterHealth struct {
	KubernetesVersion string
	NodeCount         int
	CephClusters      map[string]apiextensionsv1.JSON
}

// connectionResult is the outcome of the connection phase.
type connectionResult struct {
	// Health is only meaningful when Err is nil.
	Health clusterHealth
	Err    error
}

// argoResult is the outcome of the ArgoCD phase.
type argoResult struct {
	// App is the root Application as last read from the API server. It is nil when the phase
	// did not get as far as reconciling it.
	App *unstructured.Unstructured
	Err error
}

// talosResult is the outcome of the Talos phase, PXE setup included. Err wraps errTalos.
type talosResult struct {
	Err error
}

// errTalos marks the errors of the Talos phase, so they are reported with ReasonTalosManagerFailed.
var errTalos = errors.New("talos-manager")

func talosError(err error) talosResult {
	if err == nil {
		return talosResult{}
	}
	return talosResult{Err: fmt.Errorf("%w: %w", errTalos, err)}
}

// timePhase records how long a phase took.
func timePhase(p phase, start time.Time) {
	metrics.ClusterPhaseDuration.WithLabelValues(string(p)).Observe(time.Since(start).Seconds())
}

// runConnectionPhase reconciles the credentials the operator and ArgoCD use to talk to the
// cluster, then checks that the cluster is reachable. The health check is skipped when the
// credentials could not be reconciled.
func (r *Reconciler) runConnectionPhase(ctx context.Context, cluster *operatorv1alpha1.Cluster) connectionResult {
	defer timePhase(phaseConnection, time.Now())
	log := logf.FromContext(ctx)

	var err error
	if err = r.reconcileArgoCDSecret(ctx, cluster); err != nil {
		log.Error(err, "Failed to reconcile ArgoCD connection secret")
	}

	// The toolbox kubeconfig covers every cluster, so it is reconciled even when this
	// cluster's ArgoCD Secret failed.
	if r.ToolboxEnabled {
		if tbErr := r.reconcileToolboxKubeconfigSecret(ctx); tbErr != nil {
			log.Error(tbErr, "Failed to reconcile toolbox kubeconfig secret")
			if err == nil {
				err = tbErr
			}
		}
	}
	if err != nil {
		return connectionResult{Err: err}
	}

	health, err := r.reconcileHealth(ctx, cluster)
	return connectionResult{Health: health, Err: err}
}

// runArgoPhase reconciles the cluster's ArgoCD resources.
//
// The AppProject is reconciled even when the connection phase failed, so that its destination
// is ready by the time the cluster becomes reachable. Everything after it (spec validation, root
// Application, clusters ConfigMap) only runs on a healthy, valid cluster.
func (r *Reconciler) runArgoPhase(ctx context.Context, cluster *operatorv1alpha1.Cluster, connErr error) argoResult {
	defer timePhase(phaseArgo, time.Now())
	log := logf.FromContext(ctx)

	if err := r.reconcileAppProject(ctx, cluster); err != nil {
		log.Error(err, "Failed to reconcile ArgoCD AppProject")
		return argoResult{Err: firstError(connErr, err)}
	}
	if connErr != nil {
		return argoResult{Err: connErr}
	}

	if err := r.validate(ctx, cluster); err != nil {
		return argoResult{Err: err}
	}

	app, err := r.reconcileApplication(ctx, cluster)
	if err != nil {
		return argoResult{Err: err}
	}
	// Re-read the Application: its status may have been filled in since we wrote it.
	_ = r.Get(ctx, types.NamespacedName{Name: app.GetName(), Namespace: app.GetNamespace()}, app)

	if err := r.reconcileClustersConfigMap(ctx, cluster); err != nil {
		log.Error(err, "Failed to reconcile clusters ConfigMap")
		return argoResult{App: app, Err: fmt.Errorf("failed to reconcile clusters ConfigMap: %w", err)}
	}

	return argoResult{App: app}
}

// runTalosPhase reconciles talos-manager for the cluster. It is independent of the earlier phases:
// a cluster being installed by talos-operator is not reachable yet, and generating its connection
// Secret here is what eventually makes it reachable.
func (r *Reconciler) runTalosPhase(ctx context.Context, cluster *operatorv1alpha1.Cluster) talosResult {
	defer timePhase(phaseTalos, time.Now())
	log := logf.FromContext(ctx)

	if cluster.Spec.TalosManagementMode == operatorv1alpha1.TalosManagementUnmanaged {
		return talosError(r.removeTalosManager(ctx, cluster))
	}

	var err error
	if tmErr := r.reconcileTalosManager(ctx, cluster); tmErr != nil {
		log.Error(tmErr, "Failed to reconcile talos-manager Application")
		err = tmErr
	}

	if cluster.Spec.Connection != nil && cluster.Spec.Connection.Mode == operatorv1alpha1.ConnectionModeRemote {
		if csErr := r.generateConnectionSecret(ctx, cluster); csErr != nil {
			log.Error(csErr, "Failed to create cluster connection secret")
			err = csErr
		}
	}
	return talosError(err)
}

// runPXEPhase configures PXE boot on the nodes that still need it.
func (r *Reconciler) runPXEPhase(ctx context.Context, config TalosManagerConfigurationSpec, cluster *operatorv1alpha1.Cluster) error {
	defer timePhase(phasePXE, time.Now())
	return r.pxeSetup(ctx, config, cluster)
}

// removeTalosManager deletes the cluster's talos-manager Application, if any. It is used when the
// cluster switched to the Unmanaged Talos mode. An Application with that name that is not controlled
// by the cluster is left alone.
func (r *Reconciler) removeTalosManager(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	log := logf.FromContext(ctx)
	name := fmt.Sprintf("%s-%s", TalosManagerApp, cluster.Name)

	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(argocd.ApplicationGVK)
	if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: r.OperatorNamespace}, existing); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		log.Error(err, "Failed to get ArgoCD Application", "name", name)
		return err
	}
	if !metav1.IsControlledBy(existing, cluster) {
		log.Info("Not deleting talos-manager Application controlled by another owner", "name", name)
		return nil
	}

	if err := r.Delete(ctx, existing); err != nil && !apierrors.IsNotFound(err) {
		log.Error(err, "Failed to delete ArgoCD Application", "name", name)
		return err
	}
	return nil
}

// firstError returns the first non-nil error.
func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
