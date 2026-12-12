package management

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/storage/driver"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// HelmRelease describes a Helm release to install or upgrade.
type HelmRelease struct {
	// Name is the release name.
	Name string
	// Namespace is the namespace the release is installed in.
	Namespace string
	// RepoURL is either an HTTP(S) chart repository URL or an oci:// registry reference
	// under which Chart lives.
	RepoURL string
	// Chart is the chart name within RepoURL.
	Chart string
	// Version is the chart version.
	Version string
	// Values are the Helm values for the release.
	Values map[string]interface{}
	// MaxHistory is the number of release revisions kept on upgrade (0 keeps all of them).
	MaxHistory int
}

// HelmInstaller installs Helm releases.
type HelmInstaller interface {
	// UpgradeInstall installs the release if missing, upgrades it otherwise.
	UpgradeInstall(ctx context.Context, req HelmRelease) error
}

// SDKHelmInstaller is the HelmInstaller backed by the Helm SDK. It talks to the cluster through
// the Helm environment's default client configuration (in-cluster when running in a Pod).
type SDKHelmInstaller struct{}

var _ HelmInstaller = SDKHelmInstaller{}

// UpgradeInstall implements HelmInstaller.
func (SDKHelmInstaller) UpgradeInstall(ctx context.Context, req HelmRelease) error {
	helmSettings, cleanup, err := setupHelmEnvironment()
	if err != nil {
		return err
	}
	defer cleanup()

	actionConfig, err := initHelmActionConfig(ctx, helmSettings, req.Namespace)
	if err != nil {
		return err
	}

	// Use action.NewInstall to get a ChartPathOptions with the registry client initialized.
	// We only use it to locate and load the chart here.
	c := action.NewInstall(actionConfig)
	c.Version = req.Version
	chartName, repoURL := chartReference(req.RepoURL, req.Chart)
	c.RepoURL = repoURL

	ch, err := locateAndLoadChart(chartName, &c.ChartPathOptions, helmSettings)
	if err != nil {
		return err
	}

	return runHelmUpgradeInstall(ctx, actionConfig, req, ch)
}

// chartReference returns the chart name and repository URL to hand to Helm's LocateChart.
// OCI registries need the full chart reference and no repository URL; HTTP(S) repositories
// take the bare chart name plus the repository URL.
func chartReference(repoURL, chartName string) (name, repo string) {
	if strings.HasPrefix(repoURL, "oci://") {
		return strings.TrimSuffix(repoURL, "/") + "/" + chartName, ""
	}
	return chartName, repoURL
}

// setupHelmEnvironment creates a temporary directory for Helm's cache, config, and data,
// and returns a configured EnvSettings pointing at it. Paths are set explicitly on the settings
// rather than through process-global HELM_* environment variables, so concurrent callers cannot race.
// The caller must defer the returned cleanup function to remove the directory.
func setupHelmEnvironment() (*cli.EnvSettings, func(), error) {
	tmpDir, err := os.MkdirTemp("", "superphenix-helm-*")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create temporary directory for Helm: %w", err)
	}

	cacheDir := filepath.Join(tmpDir, "cache")
	configDir := filepath.Join(tmpDir, "config")
	dataDir := filepath.Join(tmpDir, "data")

	for _, dir := range []string{filepath.Join(cacheDir, "repository"), configDir, dataDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, nil, fmt.Errorf("failed to create Helm directory %s: %w", dir, err)
		}
	}

	helmSettings := cli.New()
	helmSettings.KubeConfig = "" // Use in-cluster config; never load from a kubeconfig file.
	helmSettings.RepositoryCache = filepath.Join(cacheDir, "repository")
	helmSettings.RepositoryConfig = filepath.Join(configDir, "repositories.yaml")
	helmSettings.RegistryConfig = filepath.Join(configDir, "registry", "config.json")

	cleanup := func() {
		_ = os.RemoveAll(tmpDir)
	}

	return helmSettings, cleanup, nil
}

// initHelmActionConfig initialises a Helm action.Configuration for the given namespace.
func initHelmActionConfig(ctx context.Context, helmSettings *cli.EnvSettings, namespace string) (*action.Configuration, error) {
	log := logf.FromContext(ctx)

	actionConfig := new(action.Configuration)
	if err := actionConfig.Init(helmSettings.RESTClientGetter(), namespace, "secret", func(format string, v ...interface{}) {
		log.Info(fmt.Sprintf(format, v...))
	}); err != nil {
		return nil, fmt.Errorf("failed to initialize Helm action configuration: %w", err)
	}

	// Initialize the registry client to support OCI repositories.
	registryClient, err := registry.NewClient(
		registry.ClientOptDebug(helmSettings.Debug),
		registry.ClientOptEnableCache(true),
		registry.ClientOptWriter(os.Stdout),
		registry.ClientOptCredentialsFile(helmSettings.RegistryConfig),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create registry client: %w", err)
	}
	actionConfig.RegistryClient = registryClient

	return actionConfig, nil
}

// locateAndLoadChart resolves, downloads, and loads a Helm chart into memory.
func locateAndLoadChart(chartName string, chartPathOptions *action.ChartPathOptions, helmSettings *cli.EnvSettings) (*chart.Chart, error) {
	cp, err := chartPathOptions.LocateChart(chartName, helmSettings)
	if err != nil {
		return nil, fmt.Errorf("failed to locate chart %s: %w", chartName, err)
	}

	ch, err := loader.Load(cp)
	if err != nil {
		return nil, fmt.Errorf("failed to load chart %s: %w", chartName, err)
	}

	return ch, nil
}

// runHelmUpgradeInstall executes the Helm upgrade or install for the given chart and values.
// It explicitly checks for release existence because action.Upgrade with Install=true does not
// trigger an install when the release is missing.
func runHelmUpgradeInstall(ctx context.Context, actionConfig *action.Configuration, req HelmRelease, ch *chart.Chart) error {
	log := logf.FromContext(ctx)

	// Check if the release already exists to decide between Install and Upgrade.
	histClient := action.NewHistory(actionConfig)
	histClient.Max = 1
	_, err := histClient.Run(req.Name)
	if err != nil && (errors.Is(err, driver.ErrReleaseNotFound) || strings.Contains(err.Error(), "not found")) {
		log.Info("Helm release not found, performing initial install", "release", req.Name)
		clientInstall := action.NewInstall(actionConfig)
		clientInstall.ReleaseName = req.Name
		clientInstall.Namespace = req.Namespace
		clientInstall.Wait = false

		if _, err := clientInstall.Run(ch, req.Values); err != nil {
			return fmt.Errorf("failed to install Helm release %s: %w", req.Name, err)
		}
		return nil
	} else if err != nil {
		return fmt.Errorf("failed to check Helm release history: %w", err)
	}

	log.Info("Helm release found, performing upgrade", "release", req.Name)
	clientUpgrade := action.NewUpgrade(actionConfig)
	clientUpgrade.Namespace = req.Namespace
	clientUpgrade.Wait = false
	clientUpgrade.MaxHistory = req.MaxHistory

	if _, err := clientUpgrade.Run(req.Name, ch, req.Values); err != nil {
		return fmt.Errorf("failed to upgrade Helm release %s: %w", req.Name, err)
	}

	return nil
}
