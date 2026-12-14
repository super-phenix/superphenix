package organization

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/apiclient"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/metrics"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

const (
	// FinalizerName is the name of the finalizer used to prevent deletion of Organizations that are still referenced by Projects.
	FinalizerName = "operator.superphenix.net/finalizer"
)

// +kubebuilder:rbac:groups=operator.superphenix.net,resources=organizations,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=organizations/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=organizations/finalizers,verbs=update
// +kubebuilder:rbac:groups=operator.superphenix.net,resources=projects,verbs=get;list;watch

// Reconciler reconciles an Organization object.
type Reconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// OperatorNamespace is the namespace the operator watches. When empty, all
	// namespaces are reconciled.
	OperatorNamespace string

	// API creates the Organizations in Superphenix and checks they exist. A nil API is treated as
	// not configured.
	API apiclient.Provider

	// ResyncPeriod is how often a bound Organization is checked again, so that an organization
	// deleted through the API is created again. Zero uses 10 minutes.
	ResyncPeriod time.Duration
}

// SetupWithManager registers the controller with the Manager.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&operatorv1alpha1.Organization{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(
			&operatorv1alpha1.Project{},
			handler.EnqueueRequestsFromMapFunc(r.findOrganizationsForProject),
			// Updates only matter when the organization reference changes or deletion starts.
			builder.WithPredicates(predicate.Funcs{
				UpdateFunc: func(e event.UpdateEvent) bool {
					oldProj, ok1 := e.ObjectOld.(*operatorv1alpha1.Project)
					newProj, ok2 := e.ObjectNew.(*operatorv1alpha1.Project)
					return ok1 && ok2 && (oldProj.Spec.OrganizationRef != newProj.Spec.OrganizationRef ||
						oldProj.DeletionTimestamp.IsZero() != newProj.DeletionTimestamp.IsZero())
				},
			}),
		).
		Named("organization").
		Complete(r)
}

func (r *Reconciler) findOrganizationsForProject(ctx context.Context, obj client.Object) []ctrl.Request {
	project, ok := obj.(*operatorv1alpha1.Project)
	if !ok {
		return nil
	}

	return []ctrl.Request{{NamespacedName: project.Spec.OrganizationRef.Key(project.Namespace)}}
}

// Reconcile reconciles the state of an Organization resource.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	res, err := r.reconcile(ctx, req)
	metrics.ObserveReconcile("organization", start, metrics.Result(res, err, r.resyncPeriod()))
	return res, err
}

func (r *Reconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if r.OperatorNamespace != "" && req.Namespace != r.OperatorNamespace {
		return ctrl.Result{}, nil
	}

	org := &operatorv1alpha1.Organization{}
	if err := r.Get(ctx, req.NamespacedName, org); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	log.V(1).Info("Reconciling Organization", "name", org.Name, "namespace", org.Namespace)

	// Handle Finalizers. Deleting an Organization never deletes it in Superphenix.
	stop, res, err := r.reconcileFinalizers(ctx, org)
	if err != nil || stop {
		return res, err
	}

	if err := apiclient.EnsureRestoreStatus(ctx, r.Client, org); err != nil {
		return ctrl.Result{}, err
	}

	// The id is persisted before the organization is created, so that a retry after a failure
	// does not create a second organization.
	if org.ID() == "" {
		org.Status.OrganizationID = uuid.NewString()
		if err := r.Status().Update(ctx, org); err != nil {
			return ctrl.Result{}, err
		}
		log.Info("Generated an organization id", "organizationID", org.Status.OrganizationID)
	}
	org.Status.OrganizationID = org.ID()

	// Reconcile the binding to the Superphenix API
	bound := r.reconcileAPIBinding(ctx, org)

	org.Status.ObservedGeneration = org.Generation
	org.Status.DisplayName = displayName(org)
	if err := r.Status().Update(ctx, org); err != nil {
		return ctrl.Result{}, err
	}

	if !bound {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	return ctrl.Result{RequeueAfter: r.resyncPeriod()}, nil
}

func (r *Reconciler) resyncPeriod() time.Duration {
	return cmp.Or(r.ResyncPeriod, 10*time.Minute)
}

func (r *Reconciler) reconcileFinalizers(ctx context.Context, org *operatorv1alpha1.Organization) (bool, ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if !org.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(org, FinalizerName) {
			// Check if any Project references this Organization
			projectList := &operatorv1alpha1.ProjectList{}
			if err := r.List(ctx, projectList); err != nil {
				return true, ctrl.Result{}, err
			}

			orgKey := client.ObjectKeyFromObject(org)
			referenced := slices.ContainsFunc(projectList.Items, func(p operatorv1alpha1.Project) bool {
				return p.Spec.OrganizationRef.Key(p.Namespace) == orgKey
			})

			if referenced {
				log.Info("Organization is still referenced by one or more Projects, blocking deletion", "name", org.Name)
				return true, ctrl.Result{RequeueAfter: time.Minute}, nil
			}

			controllerutil.RemoveFinalizer(org, FinalizerName)
			if err := r.Update(ctx, org); err != nil {
				return true, ctrl.Result{}, err
			}
		}
		return true, ctrl.Result{}, nil
	}

	if !controllerutil.ContainsFinalizer(org, FinalizerName) {
		controllerutil.AddFinalizer(org, FinalizerName)
		if err := r.Update(ctx, org); err != nil {
			return true, ctrl.Result{}, err
		}
		return false, ctrl.Result{}, nil
	}

	return false, ctrl.Result{}, nil
}

// reconcileAPIBinding creates the organization in Superphenix when it does not exist, and
// records the outcome in the Bound condition. It reports whether the organization is bound.
func (r *Reconciler) reconcileAPIBinding(ctx context.Context, org *operatorv1alpha1.Organization) bool {
	log := logf.FromContext(ctx)
	setBound := func(status metav1.ConditionStatus, reason, message string) bool {
		meta.SetStatusCondition(&org.Status.Conditions, metav1.Condition{
			Type:               operatorv1alpha1.ConditionTypeBound,
			Status:             status,
			Reason:             reason,
			Message:            message,
			ObservedGeneration: org.Generation,
		})
		return status == metav1.ConditionTrue
	}
	failed := func(err error) bool {
		log.Error(err, "Failed to bind the Organization to the Superphenix API")
		return setBound(metav1.ConditionFalse, apiclient.Reason(err), err.Error())
	}

	if r.API == nil {
		return failed(apiclient.ErrNotConfigured)
	}
	api, err := r.API.Client(ctx)
	if err != nil {
		return failed(err)
	}

	id := org.ID()
	remote, err := api.GetOrganization(ctx, id)
	if err == nil {
		org.Status.OwnerID = remote.OwnerID
		return setBound(metav1.ConditionTrue, operatorv1alpha1.ReasonBoundFound, "Organization is bound to Superphenix")
	}
	if !errors.Is(err, adminclient.ErrNotFound) {
		return failed(err)
	}

	// The organization does not exist, or was deleted through the API: create it.
	ownerID, reason, message, err := r.resolveOwner(ctx, api, org)
	if err != nil {
		return failed(err)
	}
	if reason != "" {
		return setBound(metav1.ConditionFalse, reason, message)
	}

	created, err := api.CreateOrganization(ctx, id, adminclient.CreateOrganizationRequest{
		Name:    displayName(org),
		OwnerID: ownerID,
	})
	switch {
	case errors.Is(err, adminclient.ErrOwnerNotFound):
		return setBound(metav1.ConditionFalse, operatorv1alpha1.ReasonOwnerNotFound,
			fmt.Sprintf("Owner %s is not a Superphenix user", ownerID))
	case errors.Is(err, adminclient.ErrConflict):
		// Created concurrently: bound on the next reconcile.
		return setBound(metav1.ConditionFalse, operatorv1alpha1.ReasonIDConflict, "Organization was created concurrently")
	case err != nil:
		return failed(err)
	}

	log.Info("Created the organization in Superphenix", "organizationID", id, "ownerID", created.OwnerID)
	org.Status.OwnerID = created.OwnerID
	return setBound(metav1.ConditionTrue, operatorv1alpha1.ReasonBoundCreated, "Organization was created in Superphenix")
}

// resolveOwner returns the id of the user to create the organization for: spec.owner, an email or
// a user id, or else the owner recorded when the organization was last bound. When the owner is
// missing or unknown, it returns the Bound reason and message to report instead.
func (r *Reconciler) resolveOwner(ctx context.Context, api apiclient.Client, org *operatorv1alpha1.Organization) (ownerID, reason, message string, err error) {
	owner := org.Spec.Owner
	if owner == "" {
		if org.Status.OwnerID != "" {
			return org.Status.OwnerID, "", "", nil
		}
		return "", operatorv1alpha1.ReasonOwnerRequired,
			"Organization does not exist in Superphenix: spec.owner is required to create it", nil
	}
	if _, err := uuid.Parse(owner); err == nil {
		return owner, "", "", nil
	}

	user, err := api.FindUserByEmail(ctx, owner)
	switch {
	case errors.Is(err, adminclient.ErrNotFound):
		return "", operatorv1alpha1.ReasonOwnerNotFound, fmt.Sprintf("Owner %s is not a Superphenix user", owner), nil
	case errors.Is(err, adminclient.ErrConflict):
		return "", operatorv1alpha1.ReasonOwnerNotFound,
			fmt.Sprintf("Several Superphenix users have the email %s: set spec.owner to a user id", owner), nil
	case err != nil:
		return "", "", "", err
	}
	return user.ID, "", "", nil
}

// displayName is the name of the organization in the GitOps resources, and its initial name in
// Superphenix.
func displayName(org *operatorv1alpha1.Organization) string {
	return cmp.Or(org.Spec.Name, org.Name)
}
