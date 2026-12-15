package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"os"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	argov1alpha1 "github.com/argoproj/argo-cd/v3/pkg/apis/application/v1alpha1"
	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/apiclient"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/cluster"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/management"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/metrics"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/organization"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/project"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/telemetry"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/webhooks"
	"github.com/super-phenix/superphenix/pkg/argocd"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(operatorv1alpha1.AddToScheme(scheme))
	utilruntime.Must(argov1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// nolint:gocyclo
func main() {
	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var argocdChartURL string
	var argocdChartVersion string
	var valuesConfigMapName string
	var clustersConfigMapName string
	var operatorNamespace string
	var tlsOpts []func(*tls.Config)
	var argocdDefaultConfig string
	var argocdHAConfig string
	var haEnabled bool
	var systemChartURL string
	var systemChartName string
	var systemChartVersion string
	var syncPeriod time.Duration
	var syncTimeout time.Duration
	var talosManagerChartURL string
	var talosManagerChartVersion string
	var disableTelemetry bool
	var telemetryEndpoint string
	var disableVersionValidation bool
	var installWithoutCNI bool
	var apiCfg apiConfig
	var resyncPeriod time.Duration
	var toolboxEnabled bool
	var gitopsRepoURL string
	var gitopsChart string
	var gitopsPath string
	var gitopsTargetRevision string
	var gitopsPlatformConfigMap string
	var allowInsecureClusterConnections bool
	var redfishInsecureSkipVerify bool
	var enableWebhooks bool
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", true,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager. "+
			"Use --leader-elect=false to disable it (single replica only).")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	flag.StringVar(&argocdChartURL, "argocd-chart-url", "https://argoproj.github.io/argo-helm",
		"The URL of the ArgoCD chart repository")
	flag.StringVar(&argocdChartVersion, "argocd-chart-version", "10.18.0", "The version of the ArgoCD chart")
	flag.StringVar(&valuesConfigMapName, "values-configmap-name", "superphenix-mgmt-values",
		"The name of the general management ConfigMap holding Helm values for each component under "+
			"dedicated sub-keys")
	// Deprecated: the clusters ConfigMap is no longer written, only deleted at startup (see
	// cluster.LegacyClustersConfigMapName). The flag can be removed in a future version.
	flag.StringVar(&clustersConfigMapName, "clusters-configmap-name", cluster.LegacyClustersConfigMapName,
		"Deprecated: the name of the legacy clusters ConfigMap, deleted when the operator starts")
	flag.StringVar(&argocdDefaultConfig, "argocd-default-config", "/etc/superphenix/argocd/default/values.yaml",
		"Path to the default ArgoCD configuration file")
	flag.StringVar(&argocdHAConfig, "argocd-ha-config", "/etc/superphenix/argocd/ha/values.yaml",
		"Path to the HA ArgoCD configuration file")
	flag.BoolVar(&haEnabled, "ha-enabled", false, "Whether to enable HA for ArgoCD")
	flag.StringVar(&systemChartURL, "system-chart-url", "oci://ghcr.io/super-phenix/charts",
		"The URL of the Superphenix system chart repository")
	flag.StringVar(&systemChartName, "system-chart-name", "superphenix-system",
		"The name of the Superphenix system chart")
	flag.StringVar(&systemChartVersion, "system-chart-version", "0.0.0", "The version of the Superphenix system chart")
	flag.DurationVar(&syncPeriod, "sync-period", 5*time.Minute,
		"The interval at which to periodically resync sub-applications")
	flag.DurationVar(&syncTimeout, "sync-timeout", 15*time.Minute,
		"The duration after which an in-progress sub-application sync is considered stuck, aborted, and "+
			"restarted")
	flag.StringVar(&talosManagerChartURL, "talos-manager-chart-url", "ghcr.io/super-phenix/charts",
		"The repository URL for the talos-manager chart")
	flag.StringVar(&talosManagerChartVersion, "talos-manager-chart-version", "0.1.0",
		"The version for the talos-manager chart")
	flag.StringVar(&operatorNamespace, "operator-namespace", defaultOperatorNamespace(),
		"The namespace where the operator is deployed (defaults to $OPERATOR_NAMESPACE, then "+
			"\"superphenix-system\")")
	flag.BoolVar(&disableTelemetry, "disable-telemetry", false,
		"Disable sending anonymous telemetry to the Superphenix open-source project")
	flag.StringVar(&telemetryEndpoint, "telemetry-endpoint", telemetry.DefaultEndpoint,
		"URL of the telemetry ingest endpoint")
	flag.BoolVar(&disableVersionValidation, "disable-version-validation", false,
		"Disable validation of versions entirely")
	flag.BoolVar(&installWithoutCNI, "install-without-cni", false,
		"Whether to install components without a CNI. Necessary when deploying the operator on a cluster "+
			"without a CNI.")
	flag.StringVar(&apiCfg.URL, "api-admin-url", os.Getenv("SUPERPHENIX_API_ADMIN_URL"),
		"Root URL of the Superphenix API admin server, used to bind the Organizations and Projects "+
			"(defaults to http://superphenix-api.<operator-namespace>.svc:7000)")
	flag.StringVar(&apiCfg.SecretName, "api-admin-secret-name", "superphenix-api-admin",
		"Name of the Secret, in the operator namespace, holding the Superphenix API admin secret. It "+
			"may be created after the operator starts.")
	flag.StringVar(&apiCfg.SecretKey, "api-admin-secret-key", "admin-secret",
		"Key of the Superphenix API admin secret in its Secret")
	flag.StringVar(&apiCfg.Secret, "api-admin-secret", os.Getenv("SUPERPHENIX_API_ADMIN_SECRET"),
		"Superphenix API admin secret. When set, it is used instead of the Secret.")
	flag.DurationVar(&resyncPeriod, "organization-resync-period", 10*time.Minute,
		"How often bound Organizations and Projects are checked again against the Superphenix API, "+
			"to report those deleted there")
	flag.BoolVar(&toolboxEnabled, "toolbox-enabled", false,
		"Enable the toolbox deployment and reconcile kubeconfig secrets for all managed clusters")
	flag.StringVar(&gitopsRepoURL, "gitops-repo-url", os.Getenv("GITOPS_REPO_URL"),
		"Default repository of the chart of project GitOps applications (default "+project.DefaultGitOpsRepoURL+")")
	flag.StringVar(&gitopsChart, "gitops-chart", os.Getenv("GITOPS_CHART"),
		"Default chart of project GitOps applications, in a Helm or OCI repository "+
			"(default "+project.DefaultGitOpsChart+" in the default repository)")
	flag.StringVar(&gitopsPath, "gitops-path", os.Getenv("GITOPS_PATH"),
		"Default path of the chart of project GitOps applications, in a Git repository (default . in other repositories)")
	flag.StringVar(&gitopsTargetRevision, "gitops-target-revision", os.Getenv("GITOPS_TARGET_REVISION"),
		"Default version of the chart of project GitOps applications, or Git revision "+
			"(default "+project.DefaultGitOpsChartVersion+" for the default chart, HEAD in a Git repository)")
	flag.StringVar(&gitopsPlatformConfigMap, "gitops-platform-configmap", "superphenix-gitops-platform",
		"ConfigMap, in the operator namespace, configuring the availability zones and products of the "+
			"project GitOps resources (key "+project.PlatformConfigMapKey+")")
	flag.BoolVar(&allowInsecureClusterConnections, "allow-insecure-cluster-connections", false,
		"Allow cluster connection Secrets to set insecure=true, which disables TLS verification of the "+
			"remote cluster. Not recommended.")
	flag.BoolVar(&redfishInsecureSkipVerify, "redfish-insecure-skip-verify", false,
		"Skip TLS verification of Redfish (BMC) endpoints during PXE setup. Not recommended.")
	flag.BoolVar(&enableWebhooks, "enable-webhooks", false,
		"Serve the validating admission webhooks for Clusters and Projects. Requires --webhook-cert-path "+
			"and a ValidatingWebhookConfiguration pointing at the operator.")
	// Production defaults: JSON logs, info level, stack traces on errors only.
	// Use --zap-devel to switch to development mode.
	opts := zap.Options{
		Development: false,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// The context is cancelled on SIGINT/SIGTERM and stops the manager and the background goroutines.
	ctx := ctrl.SetupSignalHandler()

	cfg := ctrl.GetConfigOrDie()

	// The Superphenix API is deployed by the operator itself: its admin secret is read in the
	// background, and the Organizations and Projects stay unbound until it is available.
	apiProvider := &apiclient.SecretProvider{
		URL:          cmp.Or(apiCfg.URL, fmt.Sprintf("http://superphenix-api.%s.svc:7000", operatorNamespace)),
		Secret:       types.NamespacedName{Name: apiCfg.SecretName, Namespace: operatorNamespace},
		SecretKey:    apiCfg.SecretKey,
		StaticSecret: apiCfg.Secret,
	}
	setupLog.Info("Using the Superphenix API admin server", "url", apiProvider.URL, "secret", apiProvider.Secret)

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts
	webhookServerOptions := webhook.Options{
		TLSOpts: webhookTLSOpts,
	}

	if len(webhookCertPath) > 0 {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		webhookServerOptions.CertDir = webhookCertPath
		webhookServerOptions.CertName = webhookCertName
		webhookServerOptions.KeyName = webhookCertKey
	}

	webhookServer := webhook.NewServer(webhookServerOptions)

	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.23.1/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// If the certificate is not specified, controller-runtime will automatically
	// generate self-signed certificates for the metrics server. While convenient for development and testing,
	// this setup is not recommended for production.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	// On a brand new cluster the ArgoCD CRDs are not yet installed, so we cannot
	// register a ByObject filter for Applications (controller-runtime would fail
	// to look up the type's REST scope during manager construction). Skip the
	// filter for now; a background goroutine polls for the CRDs and exits the
	// process when they appear so Kubernetes restarts us with the filter applied.
	argoCDCRDs := argoCDCRDsPresent(cfg)
	if !argoCDCRDs {
		setupLog.Info("ArgoCD CRDs not yet installed; starting without the ArgoCD Application cache filter. " +
			"The operator will restart once the CRDs are available.")
		go waitForArgoCDCRDsThenExit(ctx, cfg)
	}
	cacheOpts, err := cacheOptions(operatorNamespace, argoCDCRDs)
	if err != nil {
		setupLog.Error(err, "Failed to build cache options")
		os.Exit(1)
	}

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                        scheme,
		Metrics:                       metricsServerOptions,
		WebhookServer:                 webhookServer,
		HealthProbeBindAddress:        probeAddr,
		LeaderElection:                enableLeaderElection,
		LeaderElectionID:              "d19ca498.superphenix.net",
		LeaderElectionNamespace:       operatorNamespace,
		Cache:                         cacheOpts,
		Client:                        managerClientOptions(),
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	// Uncached: the operator does not cache Secrets.
	apiProvider.Reader = mgr.GetAPIReader()
	go apiProvider.MonitorHealth(ctx, 30*time.Second, 5*time.Second)
	if err := metrics.RegisterAPIReachable(apiProvider.Healthy); err != nil {
		setupLog.Error(err, "Failed to register Superphenix API metrics")
		os.Exit(1)
	}

	if err := (&cluster.Reconciler{
		Client:                   mgr.GetClient(),
		Scheme:                   mgr.GetScheme(),
		OperatorNamespace:        operatorNamespace,
		SystemChartURL:           systemChartURL,
		SystemChartName:          systemChartName,
		SystemChartVersion:       systemChartVersion,
		SyncPeriod:               syncPeriod,
		SyncTimeout:              syncTimeout,
		TalosManagerChartURL:     talosManagerChartURL,
		TalosManagerChartVersion: talosManagerChartVersion,
		DisableVersionValidation: disableVersionValidation,
		ToolboxEnabled:           toolboxEnabled,

		AllowInsecureClusterConnections: allowInsecureClusterConnections,
		RedfishInsecureSkipVerify:       redfishInsecureSkipVerify,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "Cluster")
		os.Exit(1)
	}
	legacyCleanup := cluster.LegacyClustersConfigMapCleanup(mgr.GetClient(), operatorNamespace, clustersConfigMapName)
	if err := mgr.Add(legacyCleanup); err != nil {
		setupLog.Error(err, "Failed to add the legacy clusters ConfigMap cleanup")
		os.Exit(1)
	}

	if err := (&organization.Reconciler{
		Client:            mgr.GetClient(),
		Scheme:            mgr.GetScheme(),
		OperatorNamespace: operatorNamespace,
		API:               apiProvider,
		ResyncPeriod:      resyncPeriod,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "Organization")
		os.Exit(1)
	}

	if err := (&project.Reconciler{
		Client:            mgr.GetClient(),
		Scheme:            mgr.GetScheme(),
		OperatorNamespace: operatorNamespace,
		GitOpsConfig: project.GitOpsConfig{
			RepoURL:        gitopsRepoURL,
			Chart:          gitopsChart,
			Path:           gitopsPath,
			TargetRevision: gitopsTargetRevision,
		},
		API:               apiProvider,
		PlatformConfigMap: gitopsPlatformConfigMap,
		ResyncPeriod:      resyncPeriod,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "Project")
		os.Exit(1)
	}

	setupLog.Info("Setting up management components reconciler")
	if err := (&management.Reconciler{
		Client:              mgr.GetClient(),
		Scheme:              mgr.GetScheme(),
		Config:              mgr.GetConfig(),
		OperatorNamespace:   operatorNamespace,
		ValuesConfigMapName: valuesConfigMapName,
		HAEnabled:           haEnabled,
		ArgoCDChartURL:      argocdChartURL,
		ArgoCDChartVersion:  argocdChartVersion,
		ArgoCDDefaultConfig: argocdDefaultConfig,
		ArgoCDHAConfig:      argocdHAConfig,
		InstallWithoutCNI:   installWithoutCNI,
		Helm:                management.SDKHelmInstaller{},
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create management controller")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if enableWebhooks {
		webhookOpts := webhooks.Options{DisableVersionValidation: disableVersionValidation}
		if err := webhooks.SetupWithManager(mgr, webhookOpts); err != nil {
			setupLog.Error(err, "Failed to set up webhooks")
			os.Exit(1)
		}
	}

	if !disableTelemetry {
		if err := telemetry.ValidateEndpoint(telemetryEndpoint); err != nil {
			setupLog.Error(err, "Invalid telemetry endpoint")
			os.Exit(1)
		}
		runner := &telemetry.Runner{
			Collector: &telemetry.Collector{
				Client:          mgr.GetClient(),
				OperatorVersion: version.OperatorVersion,
				Namespace:       operatorNamespace,
				ArgoCDVersion:   argocdChartVersion,
			},
			Client: telemetry.NewClient(telemetryEndpoint),
		}

		// Register the telemetry runner. Since it implements LeaderElectionRunnable,
		// it will only start when the manager is elected leader.
		if err := mgr.Add(runner); err != nil {
			setupLog.Error(err, "Failed to register telemetry runner")
			os.Exit(1)
		}
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}
	if enableWebhooks {
		// Not ready until the webhook server serves, so the API server is not sent to a pod that cannot answer.
		if err := mgr.AddReadyzCheck("webhook", mgr.GetWebhookServer().StartedChecker()); err != nil {
			setupLog.Error(err, "Failed to set up webhook ready check")
			os.Exit(1)
		}
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctx); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}

// cacheOptions scopes the informers. Watch predicates only filter events: without
// these settings each informer LIST/WATCHes its type cluster-wide, Helm release
// Secrets included, which costs gigabytes of memory.
//   - Secrets: Helm release Secrets excluded. Only watched as metadata.
//   - ConfigMaps: operator namespace only.
//   - Applications: only those labelled managed, in any namespace (Project GitOps
//     Apps live in per-project namespaces). Only watched as metadata.
func cacheOptions(operatorNamespace string, withApplications bool) (cache.Options, error) {
	notHelmRelease, err := labels.Parse("owner!=helm")
	if err != nil {
		return cache.Options{}, err
	}
	managed, err := labels.Parse(version.ManagedLabel + "=true")
	if err != nil {
		return cache.Options{}, err
	}

	configMaps := cache.ByObject{}
	if operatorNamespace != "" {
		configMaps.Namespaces = map[string]cache.Config{operatorNamespace: {}}
	}

	opts := cache.Options{
		DefaultTransform: cache.TransformStripManagedFields(),
		ByObject: map[client.Object]cache.ByObject{
			&corev1.Secret{}:    {Label: notHelmRelease},
			&corev1.ConfigMap{}: configMaps,
		},
	}
	if withApplications {
		opts.ByObject[argocd.ApplicationMetadata()] = cache.ByObject{Label: managed}
	}
	return opts, nil
}

// managerClientOptions sends Secret and unstructured reads (Applications, AppProjects,
// TalosMachines, …) to the API server. The Secret and Application informers are
// metadata-only and label-filtered, so cached reads would miss data and objects;
// other unstructured kinds would each get an extra cluster-wide informer.
func managerClientOptions() client.Options {
	return client.Options{
		Cache: &client.CacheOptions{
			DisableFor: []client.Object{&corev1.Secret{}},
		},
	}
}

// argoCDCRDsPresent reports whether the ArgoCD Application and AppProject CRDs
// are already registered on the API server.
func argoCDCRDsPresent(cfg *rest.Config) bool {
	mapper, err := newRESTMapper(cfg)
	if err != nil {
		setupLog.Error(err, "Failed to build REST mapper for ArgoCD CRD check")
		return false
	}
	return argocd.CheckCRDs(context.Background(), mapper) == nil
}

// apiConfig holds the Superphenix API admin access flags.
type apiConfig struct {
	URL                   string
	SecretName, SecretKey string
	Secret                string
}

// sleep waits for d and reports false if ctx was cancelled first.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// waitForArgoCDCRDsThenExit polls until the ArgoCD CRDs become available,
// then exits so that Kubernetes restarts the pod with the ArgoCD Application
// cache filter properly applied.
func waitForArgoCDCRDsThenExit(ctx context.Context, cfg *rest.Config) {
	const pollInterval = 30 * time.Second
	for sleep(ctx, pollInterval) {
		mapper, err := newRESTMapper(cfg)
		if err != nil {
			continue
		}
		if err := argocd.CheckCRDs(ctx, mapper); err == nil {
			setupLog.Info("ArgoCD CRDs are now available, exiting so the pod restarts with the Application cache filter applied")
			os.Exit(0)
		}
	}
}

// newRESTMapper builds a fresh REST mapper against the API server. A new mapper
// is created for each check so cached negative lookups do not mask CRDs that
// were installed after the previous attempt.
func newRESTMapper(cfg *rest.Config) (meta.RESTMapper, error) {
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	return apiutil.NewDynamicRESTMapper(cfg, httpClient)
}

// defaultOperatorNamespace returns $OPERATOR_NAMESPACE, or superphenix-system when unset (e.g. host runs).
func defaultOperatorNamespace() string {
	if ns := os.Getenv("OPERATOR_NAMESPACE"); ns != "" {
		return ns
	}
	return "superphenix-system"
}
