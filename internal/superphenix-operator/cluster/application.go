package cluster

import (
	"cmp"
	"context"
	"fmt"
	"maps"

	"github.com/super-phenix/superphenix/pkg/argocd"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kjson "k8s.io/apimachinery/pkg/util/json"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
)

// reconcileApplication ensures an ArgoCD Application exists for each cluster.
// This application is used as the root of all the deployments done on each cluster.
// It uses the App of Apps pattern to deploy in cascade the entire Superphenix stack.
func (r *Reconciler) reconcileApplication(ctx context.Context, cluster *operatorv1alpha1.Cluster) (*unstructured.Unstructured, error) {
	log := logf.FromContext(ctx)

	spec, err := r.buildApplicationSpec(cluster)
	if err != nil {
		return nil, err
	}
	// The root Application always cascades: it only deploys the child Applications, so deleting it
	// deletes them. Whether that reaches the cluster depends on the children's own finalizers, which
	// the system chart only sets when cleanupOnDeletion is requested.
	app, err := r.applyApplication(ctx, cluster, cluster.Name, map[string]string{
		version.ClusterLabel:         cluster.Name,
		version.ManagedLabel:         "true",
		version.RootApplicationLabel: "true",
	}, spec, true)
	if err != nil {
		log.Error(err, "Failed to reconcile ArgoCD Application")
		return nil, err
	}

	log.Info("Successfully reconciled ArgoCD Application", "Application.Name", app.GetName())
	return app, nil
}

// applyApplication creates or updates an ArgoCD Application of the cluster in the operator
// namespace, with the given labels (other labels are kept) and spec. It is tied to the cluster by
// the ClusterLabel, without owner reference (see claimApplication). With cascade set, it carries
// the ArgoCD resources finalizer: deleting it deletes what it deployed.
func (r *Reconciler) applyApplication(
	ctx context.Context, cluster *operatorv1alpha1.Cluster, name string, labels map[string]string, spec map[string]any,
	cascade bool,
) (*unstructured.Unstructured, error) {
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(argocd.ApplicationGVK)
	app.SetName(name)
	app.SetNamespace(r.OperatorNamespace)

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, app, func() error {
		if err := claimApplication(app, cluster); err != nil {
			return err
		}
		merged := app.GetLabels()
		if merged == nil {
			merged = map[string]string{}
		}
		maps.Copy(merged, labels)
		merged[version.ClusterLabel] = cluster.Name
		app.SetLabels(merged)

		argocd.SetResourcesFinalizer(app, cascade)
		return unstructured.SetNestedMap(app.Object, spec, "spec")
	})
	return app, err
}

// lifecycleOf returns the cluster's lifecycle settings, all disabled when unset.
func lifecycleOf(cluster *operatorv1alpha1.Cluster) operatorv1alpha1.ClusterLifecycleSpec {
	if cluster.Spec.Lifecycle == nil {
		return operatorv1alpha1.ClusterLifecycleSpec{}
	}
	return *cluster.Spec.Lifecycle
}

// systemChartVersion returns the superphenix-system chart version to deploy on the cluster.
func (r *Reconciler) systemChartVersion(cluster *operatorv1alpha1.Cluster) string {
	return cmp.Or(cluster.Spec.Version, r.SystemChartVersion)
}

// buildApplicationSpec creates the specs of the cluster application.
func (r *Reconciler) buildApplicationSpec(cluster *operatorv1alpha1.Cluster) (map[string]any, error) {
	repoURL, chartName := r.SystemChartURL, r.SystemChartName
	if loc := cluster.Spec.SystemLocation; loc != nil {
		repoURL = cmp.Or(loc.RepoURL, repoURL)
		chartName = cmp.Or(loc.ChartName, chartName)
	}
	lifecycle := lifecycleOf(cluster)

	// The root Application syncs automatically, manual mode included: it only deploys the child
	// Applications, which forceManual keeps manual. Keeping them up to date is what keeps their
	// finalizers matching cleanupOnDeletion. In manual mode, child Applications removed from the
	// chart are only pruned by a manual sync, as pruning one with the ArgoCD finalizer deletes its
	// workloads. While paused, auto-sync is disabled in the same write as the new spec, on top of
	// the AppProject's sync window, which ArgoCD may only see after the new spec.
	syncPolicy := map[string]any{
		"automated": map[string]any{
			"enabled":  !lifecycle.Pause,
			"prune":    !lifecycle.Manual,
			"selfHeal": true,
		},
		"syncOptions": []any{
			"CreateNamespace=true",
			"PrunePropagationPolicy=foreground",
			"PruneLast=true",
			"SkipDryRunOnMissingResource=true",
		},
		"retry": map[string]any{
			"limit": int64(5),
			"backoff": map[string]any{
				"duration":    "30s",
				"factor":      int64(2),
				"maxDuration": "3m",
			},
		},
	}

	values, err := r.generateApplicationValues(cluster)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"project": cluster.Name,
		"source": map[string]any{
			"repoURL":        repoURL,
			"chart":          chartName,
			"targetRevision": r.systemChartVersion(cluster),
			"helm": map[string]any{
				"valuesObject": values,
			},
		},
		"destination": map[string]any{
			"name":      inClusterDestination,
			"namespace": r.OperatorNamespace,
		},
		"syncPolicy": syncPolicy,
	}, nil
}

// generateApplicationValues generates the values for the cluster application Helm chart.
func (r *Reconciler) generateApplicationValues(cluster *operatorv1alpha1.Cluster) (map[string]any, error) {
	values := map[string]any{}

	// User-provided system configuration goes first so that it can never override the
	// operator-owned keys set below.
	if cluster.Spec.SystemConfiguration != nil {
		var systemConfig map[string]any
		if err := kjson.Unmarshal(cluster.Spec.SystemConfiguration.Raw, &systemConfig); err != nil {
			return nil, fmt.Errorf("invalid systemConfiguration: %w", err)
		}
		maps.Copy(values, systemConfig)
	}

	clusterValues := map[string]any{
		"name":               cluster.Name,
		"local":              cluster.Spec.Connection.Mode == operatorv1alpha1.ConnectionModeLocal,
		"region":             cluster.Spec.Region,
		"availabilityZone":   cluster.Spec.AvailabilityZone,
		"deploymentTopology": string(cluster.Spec.DeploymentTopology),
		"version":            r.systemChartVersion(cluster),
	}
	if cluster.Spec.Type != nil {
		clusterValues["type"] = string(*cluster.Spec.Type)
	}

	// Operator-owned values. A user-provided "cluster" or "argocd" map is merged key by key so
	// additional user keys are kept but operator keys always win.
	values["cluster"] = mergeOwned(values["cluster"], clusterValues)
	values["argocd"] = mergeOwned(values["argocd"], map[string]any{
		"namespace": r.OperatorNamespace,
		"project":   cluster.Name,
	})
	values["forceManual"] = lifecycleOf(cluster).Manual
	values["cleanupOnDeletion"] = lifecycleOf(cluster).CleanupOnDeletion

	return values, nil
}

// mergeOwned returns user's map (if it is one) overlaid with the operator-owned keys.
func mergeOwned(user any, owned map[string]any) map[string]any {
	merged := map[string]any{}
	if m, ok := user.(map[string]any); ok {
		maps.Copy(merged, m)
	}
	maps.Copy(merged, owned)
	return merged
}
