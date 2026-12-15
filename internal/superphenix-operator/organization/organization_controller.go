package organization

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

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

	// API checks that the organizations exist in Superphenix. A nil API is treated as not
	// configured.
	API apiclient.Provider

	// ResyncPeriod is how often a bound Organization is checked again, so that an organization
	// deleted through the API is reported. Zero uses 10 minutes.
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

// reconcileAPIBinding checks that the organization exists in Superphenix, and records the outcome
// in the Bound condition. It reports whether the organization is bound. The operator never creates
// organizations: they are created through the Superphenix API or console.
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

	id := org.Spec.OrganizationID
	_, err = api.GetOrganization(ctx, id)
	switch {
	case err == nil:
		return setBound(metav1.ConditionTrue, operatorv1alpha1.ReasonBoundFound, "Organization is bound to Superphenix")
	case errors.Is(err, adminclient.ErrNotFound):
		return setBound(metav1.ConditionFalse, operatorv1alpha1.ReasonBoundNotFound,
			fmt.Sprintf("Organization %s does not exist in Superphenix", id))
	default:
		return failed(err)
	}
}

// displayName is the name of the organization in the GitOps resources.
func displayName(org *operatorv1alpha1.Organization) string {
	return cmp.Or(org.Spec.Name, org.Name)
}
