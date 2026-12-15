package apiclient

import (
	"errors"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

// Reason returns the Bound condition reason for an error of the admin API: APIError when the API
// answered, APIUnavailable when it could not be reached or is not configured.
func Reason(err error) string {
	var apiErr *adminclient.Error
	if errors.As(err, &apiErr) {
		return operatorv1alpha1.ReasonAPIError
	}
	return operatorv1alpha1.ReasonAPIUnavailable
}
