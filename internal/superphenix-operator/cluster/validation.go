package cluster

import (
	"context"
	"fmt"

	"github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
)

// validate runs all the validation logic for the cluster.
func (r *Reconciler) validate(ctx context.Context, cluster *v1alpha1.Cluster) error {
	// Validate topology and type constraints
	if err := r.validateTopology(cluster); err != nil {
		return err
	}

	// Bypass checks entirely
	if r.DisableVersionValidation {
		return nil
	}

	// Validate compatibility with management cluster
	if err := r.validateManagementCompatibility(ctx, cluster); err != nil {
		return err
	}

	// Validate version upgrade
	if err := r.validateUpgradePath(ctx, cluster); err != nil {
		return err
	}

	return nil
}

// validateTopology ensures the cluster type is compatible with the deployment topology.
func (r *Reconciler) validateTopology(cluster *v1alpha1.Cluster) error {
	topology := cluster.Spec.DeploymentTopology
	clusterType := cluster.Spec.Type

	switch topology {
	case "":
		if clusterType == nil || *clusterType != v1alpha1.ClusterTypeManagement {
			return fmt.Errorf("cluster type must be Management when topology is empty")
		}
	case v1alpha1.DeploymentTopologyDecoupled:
		if clusterType == nil || (*clusterType != v1alpha1.ClusterTypeStorage && *clusterType != v1alpha1.ClusterTypeWorkload) {
			return fmt.Errorf("cluster type must be Storage or Workload when topology is Decoupled")
		}
	}

	return nil
}

// validateManagementCompatibility ensures the management cluster can handle the cluster version.
func (r *Reconciler) validateManagementCompatibility(ctx context.Context, cluster *v1alpha1.Cluster) error {
	if cluster.Spec.Type != nil && *cluster.Spec.Type == v1alpha1.ClusterTypeManagement {
		return nil
	}

	mgmtVersion, err := version.GetCurrentManagementVersion(ctx, r, r.OperatorNamespace)
	if err != nil {
		return fmt.Errorf("failed to get management version: %w", err)
	}

	if mgmtVersion == "" {
		// Management version not found, maybe first install or not using the standard chart.
		return nil
	}

	return version.IsClusterCompatibleWithOperator(cluster.Spec.Version, mgmtVersion)
}

// validateUpgradePath ensures the upgrade path is possible and safe.
func (r *Reconciler) validateUpgradePath(ctx context.Context, cluster *v1alpha1.Cluster) error {
	specVersion := cluster.Spec.Version
	currentVersion, err := version.GetCurrentClusterVersion(ctx, r, cluster.Name, r.OperatorNamespace)
	if err != nil {
		return fmt.Errorf("failed to get current cluster version: %w", err)
	}

	if cluster.Spec.Type != nil && *cluster.Spec.Type == v1alpha1.ClusterTypeManagement {
		return version.IsOperatorUpgradeSupported(currentVersion, specVersion)
	}

	return version.IsClusterUpgradeSupported(currentVersion, specVersion)
}
