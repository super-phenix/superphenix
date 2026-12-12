package cluster

import (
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

	app := r.initApplication(cluster)

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, app, func() error {
		// Ensure labels are up to date
		r.setApplicationLabels(app, cluster)

		// Set ownership and finalizers
		if err := r.setApplicationOwnership(cluster, app); err != nil {
			return err
		}

		// Handle finalizers based on CleanupOnDeletion
		// This finalizer propagates the deletion of the app to the resources it manages
		argocd.SetResourcesFinalizer(app, cluster.Spec.Lifecycle != nil && cluster.Spec.Lifecycle.CleanupOnDeletion)

		// Define and set Application Spec
		spec, err := r.buildApplicationSpec(cluster)
		if err != nil {
			return err
		}
		return unstructured.SetNestedMap(app.Object, spec, "spec")
	})

	if err != nil {
		log.Error(err, "Failed to reconcile ArgoCD Application")
		return nil, err
	}

	log.Info("Successfully reconciled ArgoCD Application", "Application.Name", app.GetName())

	return app, nil
}

// initApplication creates the template of the cluster application.
func (r *Reconciler) initApplication(cluster *operatorv1alpha1.Cluster) *unstructured.Unstructured {
	app := &unstructured.Unstructured{}
	app.SetName(cluster.Name)
	app.SetNamespace(r.OperatorNamespace)
	app.SetGroupVersionKind(argocd.ApplicationGVK)

	return app
}

// setApplicationLabels sets the required labels on the ArgoCD Application.
func (r *Reconciler) setApplicationLabels(app *unstructured.Unstructured, cluster *operatorv1alpha1.Cluster) {
	labels := app.GetLabels()
	if labels == nil {
		labels = make(map[string]string)
	}

	labels[version.ClusterLabel] = cluster.Name
	labels[version.ManagedLabel] = "true"
	labels[version.RootApplicationLabel] = "true"
	app.SetLabels(labels)
}

// setApplicationOwnership ensures the application is owned by the Cluster CRD.
func (r *Reconciler) setApplicationOwnership(cluster *operatorv1alpha1.Cluster, app *unstructured.Unstructured) error {
	// Set the ownership reference back to the Cluster CRD
	if err := controllerutil.SetControllerReference(cluster, app, r.Scheme); err != nil {
		return err
	}

	return nil
}

// buildApplicationSpec creates the specs of the cluster application.
func (r *Reconciler) buildApplicationSpec(cluster *operatorv1alpha1.Cluster) (map[string]any, error) {
	repoURL := r.SystemChartURL
	if cluster.Spec.SystemLocation != nil && cluster.Spec.SystemLocation.RepoURL != "" {
		repoURL = cluster.Spec.SystemLocation.RepoURL
	}

	chartName := r.SystemChartName
	if cluster.Spec.SystemLocation != nil && cluster.Spec.SystemLocation.ChartName != "" {
		chartName = cluster.Spec.SystemLocation.ChartName
	}

	targetRevision := r.SystemChartVersion
	if cluster.Spec.Version != "" {
		targetRevision = cluster.Spec.Version
	}

	enabled := true
	if cluster.Spec.Lifecycle != nil {
		enabled = !cluster.Spec.Lifecycle.Pause && !cluster.Spec.Lifecycle.Manual
	}

	syncPolicy := map[string]any{
		"automated": map[string]any{
			"enabled":  enabled,
			"prune":    true,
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
			"targetRevision": targetRevision,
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

	chartVersion := r.SystemChartVersion
	if cluster.Spec.Version != "" {
		chartVersion = cluster.Spec.Version
	}

	clusterValues := map[string]any{
		"name":               cluster.Name,
		"local":              cluster.Spec.Connection.Mode == operatorv1alpha1.ConnectionModeLocal,
		"region":             cluster.Spec.Region,
		"availabilityZone":   cluster.Spec.AvailabilityZone,
		"deploymentTopology": string(cluster.Spec.DeploymentTopology),
		"chartVersion":       chartVersion,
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
	values["forceManual"] = cluster.Spec.Lifecycle != nil && cluster.Spec.Lifecycle.Manual
	values["cleanupOnDeletion"] = cluster.Spec.Lifecycle != nil && cluster.Spec.Lifecycle.CleanupOnDeletion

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
