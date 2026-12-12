package webhooks

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
)

// +kubebuilder:webhook:path=/validate-operator-superphenix-net-v1alpha1-project,mutating=false,failurePolicy=fail,sideEffects=None,groups=operator.superphenix.net,resources=projects,verbs=create;update,versions=v1alpha1,name=vproject-v1alpha1.operator.superphenix.net,admissionReviewVersions=v1,timeoutSeconds=5

// ProjectValidator validates Project references against the objects present in the API server.
//
//   - Every spec.availabilityZones[*] entry must reference an existing Cluster (the namespace
//     defaults to the Project namespace). A missing Cluster rejects the request.
//   - spec.organizationRef pointing to a missing Organization only produces a warning, so that
//     GitOps tools applying an Organization and its Projects in one batch are not blocked.
//
// On update, only references that changed are checked, and objects being deleted are not
// checked at all, so a Cluster deleted later never blocks metadata updates such as finalizer
// removal on existing Projects.
//
// Note: when a Cluster and a Project referencing it are applied in the same batch, the Project
// may be rejected if it is admitted before the Cluster exists; the apply must then be retried
// (GitOps tools do this automatically on the next sync) or ordered (e.g. ArgoCD sync waves).
type ProjectValidator struct {
	// Reader is used to look up referenced objects. Prefer an uncached reader (mgr.GetAPIReader())
	// so that freshly created Clusters are seen immediately.
	Reader client.Reader
}

var _ admission.Validator[*operatorv1alpha1.Project] = &ProjectValidator{}

// ValidateCreate checks every availability zone and the organization reference.
func (v *ProjectValidator) ValidateCreate(ctx context.Context, obj *operatorv1alpha1.Project) (admission.Warnings, error) {
	return v.validate(ctx, nil, obj)
}

// ValidateUpdate checks references added or changed by the update.
func (v *ProjectValidator) ValidateUpdate(ctx context.Context, oldObj, newObj *operatorv1alpha1.Project) (admission.Warnings, error) {
	if newObj.DeletionTimestamp != nil {
		return nil, nil
	}
	return v.validate(ctx, oldObj, newObj)
}

// ValidateDelete accepts every deletion.
func (v *ProjectValidator) ValidateDelete(_ context.Context, _ *operatorv1alpha1.Project) (admission.Warnings, error) {
	return nil, nil
}

func (v *ProjectValidator) validate(ctx context.Context, oldObj, newObj *operatorv1alpha1.Project) (admission.Warnings, error) {
	var warnings admission.Warnings

	// Organization reference: warning only.
	if oldObj == nil || oldObj.Spec.OrganizationRef != newObj.Spec.OrganizationRef {
		ref := newObj.Spec.OrganizationRef
		key := types.NamespacedName{Name: ref.Name, Namespace: defaultNamespace(ref.Namespace, newObj.Namespace)}
		err := v.Reader.Get(ctx, key, &operatorv1alpha1.Organization{})
		switch {
		case apierrors.IsNotFound(err):
			warnings = append(warnings, fmt.Sprintf(
				"spec.organizationRef: Organization %s does not exist (yet); the Project will not be bound until it is created", key))
		case err != nil:
			return nil, apierrors.NewInternalError(fmt.Errorf("failed to get Organization %s: %w", key, err))
		}
	}

	// Availability zones: rejection.
	existing := map[types.NamespacedName]bool{}
	if oldObj != nil {
		for _, az := range oldObj.Spec.AvailabilityZones {
			existing[types.NamespacedName{Name: az.Name, Namespace: defaultNamespace(az.Namespace, oldObj.Namespace)}] = true
		}
	}

	var errs field.ErrorList
	azPath := field.NewPath("spec", "availabilityZones")
	for i, az := range newObj.Spec.AvailabilityZones {
		key := types.NamespacedName{Name: az.Name, Namespace: defaultNamespace(az.Namespace, newObj.Namespace)}
		if existing[key] {
			continue
		}
		err := v.Reader.Get(ctx, key, &operatorv1alpha1.Cluster{})
		switch {
		case apierrors.IsNotFound(err):
			errs = append(errs, field.NotFound(azPath.Index(i), fmt.Sprintf(
				"Cluster %s (create the Cluster before the Project, or retry once it exists)", key)))
		case err != nil:
			return warnings, apierrors.NewInternalError(fmt.Errorf("failed to get Cluster %s: %w", key, err))
		}
	}

	if len(errs) > 0 {
		return warnings, apierrors.NewInvalid(operatorv1alpha1.GroupVersion.WithKind("Project").GroupKind(), newObj.Name, errs)
	}
	return warnings, nil
}

func defaultNamespace(ns, fallback string) string {
	if ns == "" {
		return fallback
	}
	return ns
}
