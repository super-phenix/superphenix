// Package webhooks contains the validating admission webhooks of the Superphenix operator.
//
// Static checks (required fields, formats, immutability) live in the CRD schema as CEL rules.
// The webhooks only cover checks CEL cannot express on every supported API server: semantic
// version ordering and references to other objects.
package webhooks

import (
	ctrl "sigs.k8s.io/controller-runtime"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
)

// Options configures the webhooks.
type Options struct {
	// DisableVersionValidation skips the Cluster version checks.
	DisableVersionValidation bool
}

// SetupWithManager registers the validating webhooks on the manager's webhook server.
func SetupWithManager(mgr ctrl.Manager, opts Options) error {
	if err := ctrl.NewWebhookManagedBy(mgr, &operatorv1alpha1.Cluster{}).
		WithValidator(&ClusterValidator{DisableVersionValidation: opts.DisableVersionValidation}).
		Complete(); err != nil {
		return err
	}
	return ctrl.NewWebhookManagedBy(mgr, &operatorv1alpha1.Project{}).
		WithValidator(&ProjectValidator{Reader: mgr.GetAPIReader()}).
		Complete()
}
