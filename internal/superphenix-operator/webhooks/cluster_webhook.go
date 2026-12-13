package webhooks

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
)

// +kubebuilder:webhook:path=/validate-operator-superphenix-net-v1alpha1-cluster,mutating=false,failurePolicy=fail,sideEffects=None,groups=operator.superphenix.net,resources=clusters,verbs=update,versions=v1alpha1,name=vcluster-v1alpha1.operator.superphenix.net,admissionReviewVersions=v1,timeoutSeconds=5

// ClusterValidator validates Cluster updates that cannot be expressed in CEL
// (semantic version ordering needs the CEL semver library, which older API servers lack).
//
// Rules, all skipped when DisableVersionValidation is set:
//   - spec.version must be a valid semantic version and must not decrease compared to the
//     previous object (an unparseable previous version can be replaced by any valid one).
//   - spec.version must not be cleared once set: an empty version falls back to the
//     operator default, which may be lower than the version currently requested.
//
// The comparison is old spec vs new spec. The deployed version is still checked by the
// controller during reconciliation (see cluster/validation.go).
type ClusterValidator struct {
	// DisableVersionValidation mirrors the operator --disable-version-validation flag.
	DisableVersionValidation bool
}

var _ admission.Validator[*operatorv1alpha1.Cluster] = &ClusterValidator{}

// ValidateCreate accepts every Cluster: CEL rules in the CRD cover creation.
func (v *ClusterValidator) ValidateCreate(_ context.Context, _ *operatorv1alpha1.Cluster) (admission.Warnings, error) {
	return nil, nil
}

// ValidateUpdate rejects version downgrades and clearing a previously set version.
func (v *ClusterValidator) ValidateUpdate(_ context.Context, oldObj, newObj *operatorv1alpha1.Cluster) (admission.Warnings, error) {
	if v.DisableVersionValidation {
		return nil, nil
	}

	oldVersion, newVersion := oldObj.Spec.Version, newObj.Spec.Version
	if oldVersion == newVersion {
		return nil, nil
	}

	path := field.NewPath("spec", "version")
	var errs field.ErrorList

	if newVersion == "" {
		errs = append(errs, field.Forbidden(path, fmt.Sprintf(
			"version cannot be cleared once set (was %q): an empty version falls back to the operator default, which could downgrade the cluster; set it explicitly",
			oldVersion)))
	} else if err := version.Validate(newVersion); err != nil {
		errs = append(errs, field.Invalid(path, newVersion, err.Error()))
	} else if version.Validate(oldVersion) == nil {
		// An unparseable stored version can only be replaced by a valid one, never compared.
		if downgrade, _ := version.IsDowngrade(oldVersion, newVersion); downgrade {
			errs = append(errs, field.Forbidden(path, fmt.Sprintf(
				"downgrading from %s to %s is not supported", oldVersion, newVersion)))
		}
	}

	if len(errs) == 0 {
		return nil, nil
	}
	return nil, apierrors.NewInvalid(operatorv1alpha1.GroupVersion.WithKind("Cluster").GroupKind(), newObj.Name, errs)
}

// ValidateDelete accepts every deletion.
func (v *ClusterValidator) ValidateDelete(_ context.Context, _ *operatorv1alpha1.Cluster) (admission.Warnings, error) {
	return nil, nil
}
