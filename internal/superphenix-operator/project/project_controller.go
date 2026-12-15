package project

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/super-phenix/superphenix/pkg/argocd"

	argov1alpha1 "github.com/argoproj/argo-cd/v3/pkg/apis/application/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/apiclient"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/metrics"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"
	"github.com/super-phenix/superphenix/pkg/utils/appproject"
)

const (
	// FinalizerName is the name of the finalizer used to clean up the project when it is deleted.
	FinalizerName             = "operator.superphenix.net/finalizer"
	repositorySecretPrefix    = "repository-"
	repositorySecretTypeLabel = "argocd.argoproj.io/secret-type"
	// inClusterDestination is the name Argo CD gives the cluster it runs in.
	inClusterDestination = "in-cluster"
	// platformValuesKey is the sfs-gitops value holding the platform values.
	platformValuesKey = "superphenix"
)

// +kubebuilder:rbac:groups=operator.superphenix.net,resources=projects,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=projects/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=projects/finalizers,verbs=update
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=organizations,verbs=get;list;watch
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=argoproj.io,resources=applications;appprojects,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch

// Reconciler reconciles a Project object.
type Reconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// OperatorNamespace is the namespace the operator watches. When empty, all
	// namespaces are reconciled.
	OperatorNamespace string

	// GitOpsConfig is the default GitOps configuration for projects.
	GitOpsConfig GitOpsConfig

	// API checks that the projects exist in Superphenix. A nil API is treated as not configured.
	API apiclient.Provider

	// PlatformConfigMap is the name of the ConfigMap, in OperatorNamespace, configuring the GitOps
	// platform: the availability zones and the products of the GitOps resources.
	PlatformConfigMap string

	// ResyncPeriod is how often a bound Project is checked again, so that a project deleted
	// through the API is reported. Zero uses 10 minutes.
	ResyncPeriod time.Duration
}

// Defaults of the chart of the projects' GitOps Application: the sfs-gitops chart published with
// Superphenix.
const (
	DefaultGitOpsRepoURL      = "ghcr.io/super-phenix/charts"
	DefaultGitOpsChart        = "sfs-gitops"
	DefaultGitOpsChartVersion = "0.2.0"
)

// GitOpsConfig is the default chart of the projects' GitOps Application: Chart in a Helm or OCI
// repository, or Path in a Git repository. Empty fields are defaulted by resolveManifestLocation.
type GitOpsConfig struct {
	RepoURL        string
	Chart          string
	Path           string
	TargetRevision string
}

// SetupWithManager registers the controller with the Manager.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&operatorv1alpha1.Project{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// Restore the repository Secret if it is modified or deleted out of band. Metadata-only
		// so it shares the operator's existing Secret informer instead of caching Secret data.
		Watches(
			&metav1.PartialObjectMetadata{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"}},
			handler.EnqueueRequestsFromMapFunc(r.findProjectsForSecret),
		).
		// Every project uses the platform configuration.
		Watches(
			&corev1.ConfigMap{},
			handler.EnqueueRequestsFromMapFunc(r.findProjectsForPlatform),
			builder.WithPredicates(predicate.NewPredicateFuncs(func(obj client.Object) bool { return r.isPlatformConfigMap(obj) })),
		).
		Named("project").
		Complete(r)
}

// findProjectsForSecret maps a repository Secret to the Project it belongs to.
func (r *Reconciler) findProjectsForSecret(ctx context.Context, obj client.Object) []reconcile.Request {
	if !strings.HasPrefix(obj.GetName(), repositorySecretPrefix) {
		return nil
	}
	if obj.GetNamespace() != r.OperatorNamespace {
		return nil
	}

	projects := &operatorv1alpha1.ProjectList{}
	if err := r.List(ctx, projects, client.InNamespace(obj.GetNamespace())); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list Projects for repository Secret", "secret", obj.GetName())
		return nil
	}
	for i := range projects.Items {
		if repositorySecretName(&projects.Items[i]) == obj.GetName() {
			return []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(&projects.Items[i])}}
		}
	}
	return nil
}

// findProjectsForPlatform maps the platform ConfigMap to every Project.
func (r *Reconciler) findProjectsForPlatform(ctx context.Context, obj client.Object) []reconcile.Request {
	if !r.isPlatformConfigMap(obj) {
		return nil
	}
	projects := &operatorv1alpha1.ProjectList{}
	if err := r.List(ctx, projects, client.InNamespace(r.OperatorNamespace)); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list Projects for the platform ConfigMap")
		return nil
	}
	requests := make([]reconcile.Request, 0, len(projects.Items))
	for i := range projects.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&projects.Items[i])})
	}
	return requests
}

// Reconcile reconciles the state of a Project resource.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	res, err := r.reconcile(ctx, req)
	metrics.ObserveReconcile("project", start, metrics.Result(res, err, r.resyncPeriod()))
	return res, err
}

func (r *Reconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if r.OperatorNamespace != "" && req.Namespace != r.OperatorNamespace {
		return ctrl.Result{}, nil
	}

	proj := &operatorv1alpha1.Project{}
	if err := r.Get(ctx, req.NamespacedName, proj); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	log.V(1).Info("Reconciling Project", "name", proj.Name, "namespace", proj.Namespace)

	// Handle Finalizers
	stop, res, err := r.reconcileFinalizers(ctx, proj)
	if err != nil || stop {
		return res, err
	}

	// Reconcile Organization reference
	org, err := r.reconcileOrganization(ctx, proj)
	if err != nil || org == nil {
		return r.notBound(ctx, proj, err)
	}

	// Reconcile Availability Zones
	targets, err := r.reconcileAvailabilityZones(ctx, proj)
	if err != nil {
		return ctrl.Result{}, err
	}

	// Reconcile the binding to the Superphenix API
	if !r.reconcileAPIBinding(ctx, proj, org) {
		log.Info("Project is not bound to Superphenix, skipping business logic", "name", proj.Name)
		setGitOpsReady(proj, metav1.ConditionFalse, operatorv1alpha1.ReasonGitOpsProjectNotBound, "Project is not bound to Superphenix")
		return r.notBound(ctx, proj, nil)
	}

	// Reconcile GitOps
	if err := r.reconcileGitOps(ctx, proj, org, targets); err != nil {
		log.Error(err, "Failed to reconcile GitOps")
		// Surface the failure reason set by reconcileGitOps.
		if statusErr := r.updateStatus(ctx, proj); statusErr != nil {
			log.Error(statusErr, "Failed to update Project status")
		}
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: r.resyncPeriod()}, r.updateStatus(ctx, proj)
}

func (r *Reconciler) resyncPeriod() time.Duration {
	return cmp.Or(r.ResyncPeriod, 10*time.Minute)
}

// updateStatus writes the Project status, refreshing the fields derived from the spec.
func (r *Reconciler) updateStatus(ctx context.Context, proj *operatorv1alpha1.Project) error {
	proj.Status.ObservedGeneration = proj.Generation
	proj.Status.DisplayName = cmp.Or(proj.Spec.Name, proj.Name)
	return r.Status().Update(ctx, proj)
}

// notBound persists the status of a Project that cannot be bound yet and retries later. A
// non-nil err is returned as is, without touching the status.
func (r *Reconciler) notBound(ctx context.Context, proj *operatorv1alpha1.Project, err error) (ctrl.Result, error) {
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.updateStatus(ctx, proj); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *Reconciler) reconcileFinalizers(ctx context.Context, proj *operatorv1alpha1.Project) (bool, ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if !proj.DeletionTimestamp.IsZero() {
		if !controllerutil.ContainsFinalizer(proj, FinalizerName) {
			return true, ctrl.Result{}, nil
		}

		// Deleting a Project never deletes it in Superphenix, only its GitOps resources.
		reason, message, err := r.cleanupGitOps(ctx, proj)
		if reason != "" {
			log.Info("Project deletion pending", "reason", reason, "message", message)
			changed := setGitOpsReady(proj, metav1.ConditionFalse, operatorv1alpha1.ReasonGitOpsProjectDeleting, "Project is being deleted")
			changed = meta.SetStatusCondition(&proj.Status.Conditions, metav1.Condition{
				Type:               operatorv1alpha1.ConditionTypeDeleting,
				Status:             metav1.ConditionTrue,
				Reason:             reason,
				Message:            message,
				ObservedGeneration: proj.Generation,
			}) || changed
			if changed {
				if statusErr := r.Status().Update(ctx, proj); statusErr != nil {
					log.Error(statusErr, "Failed to update Project status")
				}
			}
			if err != nil {
				return true, ctrl.Result{}, err
			}
			return true, ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}

		controllerutil.RemoveFinalizer(proj, FinalizerName)
		if err := r.Update(ctx, proj); err != nil {
			return true, ctrl.Result{}, err
		}
		return true, ctrl.Result{}, nil
	}

	if !controllerutil.ContainsFinalizer(proj, FinalizerName) {
		controllerutil.AddFinalizer(proj, FinalizerName)
		if err := r.Update(ctx, proj); err != nil {
			return true, ctrl.Result{}, err
		}
		return false, ctrl.Result{}, nil
	}

	return false, ctrl.Result{}, nil
}

// cleanupGitOps deletes the project's ArgoCD Application, then, once it is gone, its repository Secret.
// It returns an empty reason once both are confirmed gone; otherwise the Deleting condition reason and
// message describing what deletion is waiting on, and the error if a step failed.
func (r *Reconciler) cleanupGitOps(ctx context.Context, proj *operatorv1alpha1.Project) (string, string, error) {
	appKey := gitopsApplicationKey(proj)

	app := &argov1alpha1.Application{}
	if err := r.Get(ctx, appKey, app); err == nil {
		if app.DeletionTimestamp.IsZero() {
			if err := r.Delete(ctx, app); client.IgnoreNotFound(err) != nil {
				return operatorv1alpha1.ReasonApplicationDeletionFailed,
					fmt.Sprintf("Failed to delete ArgoCD Application %s: %v", appKey, err), err
			}
		}
		var message strings.Builder
		fmt.Fprintf(&message, "Waiting for ArgoCD Application %s to be deleted", appKey)
		for _, cond := range app.Status.Conditions {
			if cond.Type == argov1alpha1.ApplicationConditionDeletionError {
				message.WriteString(": " + cond.Message)
			}
		}
		// Keep the repository Secret around (recreating it if lost) until the Application is gone.
		if valuesLocation := getValuesLocation(proj); valuesLocation != nil {
			if err := r.ensureRepositorySecret(ctx, proj, valuesLocation); err != nil {
				return operatorv1alpha1.ReasonRepositorySecretReconcileFailed, err.Error(), err
			}
		}
		return operatorv1alpha1.ReasonWaitingForApplication, message.String(), nil
	} else if !apierrors.IsNotFound(err) {
		return operatorv1alpha1.ReasonApplicationDeletionFailed,
			fmt.Sprintf("Failed to get ArgoCD Application %s: %v", appKey, err), err
	}

	// Only delete the repository Secret once the Application is gone.
	remaining, err := r.deleteRepositorySecret(ctx, proj)
	if err != nil {
		return operatorv1alpha1.ReasonRepositorySecretDeletionFailed, err.Error(), err
	}
	if remaining != nil {
		message := fmt.Sprintf("Waiting for repository Secret %s/%s to be deleted", remaining.Namespace, remaining.Name)
		if len(remaining.Finalizers) > 0 {
			message += fmt.Sprintf(" (blocked by finalizers: %s)", strings.Join(remaining.Finalizers, ", "))
		}
		return operatorv1alpha1.ReasonWaitingForRepositorySecret, message, nil
	}
	return "", "", nil
}

// setGitOpsReady sets the GitOpsReady condition and reports whether it changed.
func setGitOpsReady(proj *operatorv1alpha1.Project, status metav1.ConditionStatus, reason, message string) bool {
	return meta.SetStatusCondition(&proj.Status.Conditions, metav1.Condition{
		Type:               operatorv1alpha1.ConditionTypeGitOpsReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: proj.Generation,
	})
}

// reconcileOrganization returns the Project's Organization when it exists and is bound. Otherwise
// it records why on the Bound and GitOpsReady conditions and returns nil.
func (r *Reconciler) reconcileOrganization(ctx context.Context, proj *operatorv1alpha1.Project) (*operatorv1alpha1.Organization, error) {
	log := logf.FromContext(ctx)
	key := proj.Spec.OrganizationRef.Key(proj.Namespace)

	notBound := func(reason, message string) {
		meta.SetStatusCondition(&proj.Status.Conditions, metav1.Condition{
			Type:               operatorv1alpha1.ConditionTypeBound,
			Status:             metav1.ConditionFalse,
			Reason:             reason,
			Message:            message,
			ObservedGeneration: proj.Generation,
		})
		setGitOpsReady(proj, metav1.ConditionFalse, operatorv1alpha1.ReasonGitOpsProjectNotBound, message)
	}

	org := &operatorv1alpha1.Organization{}
	if err := r.Get(ctx, key, org); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("Referenced Organization not found", "organization", key)
			notBound(operatorv1alpha1.ReasonOrganizationNotFound, "Referenced Organization not found")
			return nil, nil
		}
		return nil, err
	}

	if !meta.IsStatusConditionTrue(org.Status.Conditions, operatorv1alpha1.ConditionTypeBound) {
		log.Info("Referenced Organization is not bound to Superphenix", "organization", key)
		notBound(operatorv1alpha1.ReasonOrganizationNotBound, "Referenced Organization is not bound to Superphenix")
		return nil, nil
	}

	return org, nil
}

// reconcileAvailabilityZones records the availability zones of the project in its status, and
// returns the clusters its GitOps resources deploy to. Several clusters can share a region and an
// availability zone: zones are told apart by cluster.
func (r *Reconciler) reconcileAvailabilityZones(ctx context.Context, proj *operatorv1alpha1.Project) ([]zoneTarget, error) {
	var availableZones []operatorv1alpha1.AvailableZoneStatus
	var targets []zoneTarget
	var invalidZones []string
	var notFoundZones []string

	for _, azRef := range proj.Spec.AvailabilityZones {
		cluster := &operatorv1alpha1.Cluster{}
		if err := r.Get(ctx, azRef.Key(proj.Namespace), cluster); err != nil {
			if apierrors.IsNotFound(err) {
				notFoundZones = append(notFoundZones, azRef.Name)
				continue
			}
			return nil, err
		}

		// Projects run on workload capacity: hyperconverged clusters or decoupled workload clusters.
		spec := cluster.Spec
		hostsWorkloads := spec.DeploymentTopology == operatorv1alpha1.DeploymentTopologyHyperconverged ||
			(spec.DeploymentTopology == operatorv1alpha1.DeploymentTopologyDecoupled &&
				spec.Type != nil && *spec.Type == operatorv1alpha1.ClusterTypeWorkload)
		if !hostsWorkloads {
			invalidZones = append(invalidZones, azRef.Name)
			continue
		}

		if slices.ContainsFunc(targets, func(target zoneTarget) bool { return target.Cluster == cluster.Name }) {
			continue
		}
		destination := cluster.Name
		if spec.Connection != nil && spec.Connection.Mode == operatorv1alpha1.ConnectionModeLocal {
			destination = inClusterDestination
		}
		targets = append(targets, zoneTarget{Cluster: cluster.Name, Destination: destination, Version: cluster.Status.SuperphenixVersion})
		availableZones = append(availableZones, operatorv1alpha1.AvailableZoneStatus{
			Name: fmt.Sprintf("%s-%s", spec.Region, spec.AvailabilityZone), ClusterName: cluster.Name,
		})
	}

	proj.Status.AvailableZones = availableZones
	proj.Status.AvailableAZsCount = len(availableZones)

	if len(invalidZones) > 0 || len(notFoundZones) > 0 {
		var messages []string
		if len(notFoundZones) > 0 {
			messages = append(messages, fmt.Sprintf("Clusters not found: %s", strings.Join(notFoundZones, ", ")))
		}
		if len(invalidZones) > 0 {
			messages = append(messages, fmt.Sprintf("Clusters with invalid type: %s", strings.Join(invalidZones, ", ")))
		}

		meta.SetStatusCondition(&proj.Status.Conditions, metav1.Condition{
			Type:               operatorv1alpha1.ConditionTypeAvailabilityZonesReady,
			Status:             metav1.ConditionFalse,
			Reason:             operatorv1alpha1.ReasonAvailabilityZonesInvalid,
			Message:            strings.Join(messages, "; "),
			ObservedGeneration: proj.Generation,
		})
	} else {
		meta.SetStatusCondition(&proj.Status.Conditions, metav1.Condition{
			Type:               operatorv1alpha1.ConditionTypeAvailabilityZonesReady,
			Status:             metav1.ConditionTrue,
			Reason:             operatorv1alpha1.ReasonAvailabilityZonesValid,
			Message:            "All availability zones are valid",
			ObservedGeneration: proj.Generation,
		})
	}
	return targets, nil
}

// reconcileAPIBinding checks that the project exists in its organization in Superphenix, and records
// the outcome in the Bound condition. It reports whether the project is bound. The operator never
// creates projects: they are created through the Superphenix API or console.
func (r *Reconciler) reconcileAPIBinding(ctx context.Context, proj *operatorv1alpha1.Project, org *operatorv1alpha1.Organization) bool {
	log := logf.FromContext(ctx)
	setBound := func(status metav1.ConditionStatus, reason, message string) bool {
		meta.SetStatusCondition(&proj.Status.Conditions, metav1.Condition{
			Type:               operatorv1alpha1.ConditionTypeBound,
			Status:             status,
			Reason:             reason,
			Message:            message,
			ObservedGeneration: proj.Generation,
		})
		return status == metav1.ConditionTrue
	}
	failed := func(err error) bool {
		log.Error(err, "Failed to bind the Project to the Superphenix API")
		return setBound(metav1.ConditionFalse, apiclient.Reason(err), err.Error())
	}

	if r.API == nil {
		return failed(apiclient.ErrNotConfigured)
	}
	api, err := r.API.Client(ctx)
	if err != nil {
		return failed(err)
	}

	orgaID, projectID := org.Spec.OrganizationID, proj.Spec.ProjectID
	_, err = api.GetProject(ctx, orgaID, projectID)
	switch {
	case err == nil:
		return setBound(metav1.ConditionTrue, operatorv1alpha1.ReasonBoundFound, "Project is bound to Superphenix")
	case errors.Is(err, adminclient.ErrNotFound):
		return setBound(metav1.ConditionFalse, operatorv1alpha1.ReasonBoundNotFound,
			fmt.Sprintf("Project %s does not exist in the Superphenix organization %s", projectID, orgaID))
	default:
		return failed(err)
	}
}

// reconcileGitOps ensures the project namespace, repository Secret and Argo CD Application,
// recording the outcome in the GitOpsReady condition. The caller persists the status.
func (r *Reconciler) reconcileGitOps(ctx context.Context, proj *operatorv1alpha1.Project, org *operatorv1alpha1.Organization, targets []zoneTarget) error {
	appKey := gitopsApplicationKey(proj)
	namespaceName, appName := appKey.Namespace, appKey.Name

	fail := func(reason string, err error) error {
		setGitOpsReady(proj, metav1.ConditionFalse, reason, err.Error())
		return err
	}

	// The namespace and the AppProject of the project's Applications. The Superphenix API creates
	// the same ones for the resources it deploys.
	if err := r.ensureNamespace(ctx, namespaceName, org.Spec.OrganizationID, proj.Spec.ProjectID); err != nil {
		return fail(operatorv1alpha1.ReasonNamespaceReconcileFailed, err)
	}
	if err := r.ensureAppProject(ctx, org.Spec.OrganizationID, proj.Spec.ProjectID); err != nil {
		return fail(operatorv1alpha1.ReasonAppProjectReconcileFailed, err)
	}

	// The repository Secret must exist before the Application references it.
	valuesLocation := getValuesLocation(proj)
	if valuesLocation != nil {
		if err := r.ensureRepositorySecret(ctx, proj, valuesLocation); err != nil {
			return fail(operatorv1alpha1.ReasonRepositorySecretReconcileFailed, err)
		}
	}

	// The platform gives the zones and the charts of the products. Without it, the Application
	// is left as it is.
	platform, err := r.platformConfig(ctx)
	if err != nil {
		return fail(platformReason(err), err)
	}
	zones, unavailable := platform.zones(org.Spec.OrganizationID, targets)
	values, err := helmValues(proj, org, zones)
	if err != nil {
		return fail(operatorv1alpha1.ReasonHelmValuesFailed, fmt.Errorf("failed to build the platform values: %w", err))
	}

	if err := r.ensureArgoApplication(ctx, proj, appKey, r.resolveManifestLocation(proj), values); err != nil {
		return fail(operatorv1alpha1.ReasonApplicationReconcileFailed, err)
	}

	message := fmt.Sprintf("ArgoCD Application %s/%s is configured", namespaceName, appName)
	if valuesLocation != nil {
		message += fmt.Sprintf(" with values repository Secret %s", r.repositorySecretKey(proj))
	} else if _, err := r.deleteRepositorySecret(ctx, proj); err != nil {
		// The values repository was removed: the Application no longer references it, drop its credentials.
		return fail(operatorv1alpha1.ReasonRepositorySecretReconcileFailed, err)
	}
	if len(unavailable) > 0 {
		message += "; clusters not available to GitOps: " + strings.Join(unavailable, ", ")
	}
	setGitOpsReady(proj, metav1.ConditionTrue, operatorv1alpha1.ReasonGitOpsReconciled, message)
	return nil
}

// helmValues returns the Helm values the operator sets on the sfs-gitops chart: the platform values,
// under "superphenix". Argo CD gives them precedence over the values repository, and since every value
// sfs-gitops reads in them is a scalar or inside a list, the values repository can neither change
// nor extend them.
func helmValues(proj *operatorv1alpha1.Project, org *operatorv1alpha1.Organization, zones []platformZone) ([]byte, error) {
	type named struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	return json.Marshal(map[string]any{platformValuesKey: struct {
		Organization      named          `json:"organization"`
		Project           named          `json:"project"`
		Namespace         string         `json:"namespace"`
		AppProject        string         `json:"appProject"`
		AvailabilityZones []platformZone `json:"availabilityZones"`
	}{
		Organization:      named{ID: org.Spec.OrganizationID, Name: cmp.Or(org.Spec.Name, org.Name)},
		Project:           named{ID: proj.Spec.ProjectID, Name: cmp.Or(proj.Spec.Name, proj.Name)},
		Namespace:         spxId.ToSPXID(proj.Spec.ProjectID),
		AppProject:        appproject.Name(proj.Spec.ProjectID),
		AvailabilityZones: zones,
	}})
}

// ensureAppProject creates or updates the AppProject of the project's Applications, in the Argo CD
// namespace. Its definition is shared with the Superphenix API, which creates it too.
func (r *Reconciler) ensureAppProject(ctx context.Context, orgaID, projectID string) error {
	if r.OperatorNamespace == "" {
		return errors.New("operator namespace is not configured, cannot create the AppProject")
	}
	project := &unstructured.Unstructured{}
	project.SetGroupVersionKind(argocd.AppProjectGVK)
	project.SetName(appproject.Name(projectID))
	project.SetNamespace(r.OperatorNamespace)

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, project, func() error {
		labels := project.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		maps.Copy(labels, appproject.Labels(orgaID, projectID))
		project.SetLabels(labels)
		controllerutil.AddFinalizer(project, argocd.ResourcesFinalizer)
		return unstructured.SetNestedMap(project.Object, appproject.Spec(projectID), "spec")
	})
	if err != nil {
		return fmt.Errorf("failed to reconcile AppProject %s: %w", project.GetName(), err)
	}
	return nil
}

// gitopsApplicationKey locates the project's GitOps Application, which lives in the project namespace.
func gitopsApplicationKey(proj *operatorv1alpha1.Project) types.NamespacedName {
	projectSPXID := spxId.ToSPXID(proj.Spec.ProjectID)
	return types.NamespacedName{Name: "gitops-" + projectSPXID, Namespace: projectSPXID}
}

// getValuesLocation returns the project's values repository, or nil if none is configured.
func getValuesLocation(proj *operatorv1alpha1.Project) *operatorv1alpha1.ProjectValuesLocationSpec {
	if proj.Spec.GitOps == nil || proj.Spec.GitOps.ValuesLocation == nil || proj.Spec.GitOps.ValuesLocation.RepoURL == "" {
		return nil
	}
	return proj.Spec.GitOps.ValuesLocation
}

func repositorySecretName(proj *operatorv1alpha1.Project) string {
	return repositorySecretPrefix + proj.Spec.ProjectID
}

// repositorySecretKey locates the project's repository Secret. It always lives in the
// operator namespace, the only one where ArgoCD reads repository Secrets.
func (r *Reconciler) repositorySecretKey(proj *operatorv1alpha1.Project) types.NamespacedName {
	return types.NamespacedName{Name: repositorySecretName(proj), Namespace: r.OperatorNamespace}
}

// ensureRepositorySecret creates or restores the ArgoCD repository Secret for the values repository.
// It deliberately has no owner reference nor finalizer: only the operator deletes it, after the
// Application is gone, and the Secret watch recreates it if it is lost or modified meanwhile.
func (r *Reconciler) ensureRepositorySecret(ctx context.Context, proj *operatorv1alpha1.Project, valuesLocation *operatorv1alpha1.ProjectValuesLocationSpec) error {
	if r.OperatorNamespace == "" {
		return errors.New("operator namespace is not configured, cannot create the repository Secret")
	}
	key := r.repositorySecretKey(proj)
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		if secret.Labels == nil {
			secret.Labels = make(map[string]string)
		}
		secret.Labels[repositorySecretTypeLabel] = "repository"

		secret.Type = corev1.SecretTypeOpaque
		secret.Data = map[string][]byte{
			"name": []byte(secret.Name),
			"type": []byte("git"),
			"url":  []byte(valuesLocation.RepoURL),
		}
		if credentials := valuesLocation.Credentials; credentials != nil {
			if credentials.Username != "" {
				secret.Data["username"] = []byte(credentials.Username)
			}
			if credentials.Password != "" {
				secret.Data["password"] = []byte(credentials.Password)
			}
			if credentials.Insecure {
				secret.Data["insecure"] = []byte("true")
			}
			if credentials.ForceHttpBasicAuth {
				secret.Data["forceHttpBasicAuth"] = []byte("true")
			}
			if credentials.EnableLfs {
				secret.Data["enableLfs"] = []byte("true")
			}
			if credentials.SshPrivateKey != "" {
				secret.Data["sshPrivateKey"] = []byte(credentials.SshPrivateKey)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to reconcile repository secret %s/%s: %w", secret.Namespace, secret.Name, err)
	}
	return nil
}

// deleteRepositorySecret deletes the project's repository Secret. It returns nil once the
// Secret is confirmed gone, otherwise the Secret as last seen (confirmed on the next pass).
func (r *Reconciler) deleteRepositorySecret(ctx context.Context, proj *operatorv1alpha1.Project) (*corev1.Secret, error) {
	if r.OperatorNamespace == "" {
		// The Secret is never created without an operator namespace.
		return nil, nil
	}
	secret := &corev1.Secret{}
	key := r.repositorySecretKey(proj)
	if err := r.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return secret, fmt.Errorf("failed to get repository Secret %s: %w", key, err)
	}

	if err := r.Delete(ctx, secret); client.IgnoreNotFound(err) != nil {
		return secret, fmt.Errorf("failed to delete repository Secret %s: %w", key, err)
	}
	return secret, nil
}

func (r *Reconciler) ensureNamespace(ctx context.Context, namespaceName, organizationID, projectID string) error {
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: namespaceName,
		},
	}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, ns, func() error {
		if ns.Labels == nil {
			ns.Labels = make(map[string]string)
		}
		ns.Labels[version.ManagedLabel] = "true"
		ns.Labels[spxId.SpxLabelOrganizationID] = spxId.ToSPXID(organizationID)
		ns.Labels[spxId.SpxLabelProjectID] = spxId.ToSPXID(projectID)
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to reconcile namespace %s: %w", namespaceName, err)
	}
	return nil
}

// manifestLocation is the chart of the project's GitOps Application.
type manifestLocation struct {
	RepoURL, Chart, Path, TargetRevision string
}

// resolveManifestLocation returns the chart of the project's GitOps Application: the operator
// default, overridden by the fields the project sets.
func (r *Reconciler) resolveManifestLocation(proj *operatorv1alpha1.Project) manifestLocation {
	location := manifestLocation(r.GitOpsConfig)
	location.RepoURL = cmp.Or(location.RepoURL, DefaultGitOpsRepoURL)
	if proj.Spec.GitOps != nil && proj.Spec.GitOps.ManifestLocation != nil {
		override := proj.Spec.GitOps.ManifestLocation
		if override.RepoURL != "" && override.RepoURL != location.RepoURL {
			// Another repository: the chart, path and revision of the default one do not apply to it.
			location = manifestLocation{RepoURL: override.RepoURL}
		}
		location.Chart = cmp.Or(override.Chart, location.Chart)
		location.Path = cmp.Or(override.Path, location.Path)
		location.TargetRevision = cmp.Or(override.TargetRevision, location.TargetRevision)
	}
	return location.withDefaults()
}

// withDefaults completes a chart location. Without a chart nor a path, the default repository holds
// the sfs-gitops chart, and any other repository is a Git repository with the chart at its root.
func (l manifestLocation) withDefaults() manifestLocation {
	if l.Chart == "" && l.Path == "" {
		if l.RepoURL == DefaultGitOpsRepoURL {
			l.Chart = DefaultGitOpsChart
		} else {
			l.Path = "."
		}
	}
	if l.Chart != "" {
		l.Path = ""
		if l.RepoURL == DefaultGitOpsRepoURL && l.Chart == DefaultGitOpsChart {
			l.TargetRevision = cmp.Or(l.TargetRevision, DefaultGitOpsChartVersion)
		}
	} else {
		l.TargetRevision = cmp.Or(l.TargetRevision, "HEAD")
	}
	return l
}

// ensureArgoApplication creates or updates the project's GitOps Application. It renders the chart
// with the values of the values repository, when the project has one, and the given values in
// valuesObject, which take precedence over them.
func (r *Reconciler) ensureArgoApplication(ctx context.Context, proj *operatorv1alpha1.Project, key types.NamespacedName, location manifestLocation, values []byte) error {
	app := &argov1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      key.Name,
			Namespace: key.Namespace,
		},
	}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, app, func() error {
		if app.Labels == nil {
			app.Labels = make(map[string]string)
		}
		app.Labels[version.ManagedLabel] = "true"

		controllerutil.AddFinalizer(app, argocd.ResourcesFinalizer)

		source := argov1alpha1.ApplicationSource{
			RepoURL:        location.RepoURL,
			Chart:          location.Chart,
			Path:           location.Path,
			TargetRevision: location.TargetRevision,
			Helm: &argov1alpha1.ApplicationSourceHelm{
				ValuesObject: &runtime.RawExtension{Raw: values},
			},
		}
		if location.Chart != "" {
			source.Path = ""
		}

		valuesLocation := getValuesLocation(proj)
		if valuesLocation != nil {
			source.Helm.ValueFiles = []string{"$values/**/*.yaml", "$values/**/*.yml"}
			source.Helm.IgnoreMissingValueFiles = true

			app.Spec.Source = nil
			app.Spec.Sources = []argov1alpha1.ApplicationSource{
				source,
				{
					RepoURL:        valuesLocation.RepoURL,
					TargetRevision: cmp.Or(valuesLocation.TargetRevision, "HEAD"),
					Ref:            "values",
				},
			}
		} else {
			app.Spec.Source = &source
			app.Spec.Sources = nil
		}

		app.Spec.Destination = argov1alpha1.ApplicationDestination{
			Name:      inClusterDestination, // the child Applications live next to this one
			Namespace: key.Namespace,
		}

		app.Spec.Project = "default"
		// Not synced automatically: the users of the project sync it, and prune the Applications of
		// the resources removed from the values repository, in Argo CD.
		app.Spec.SyncPolicy = nil
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to reconcile argo application %s: %w", key.Name, err)
	}

	return nil
}
