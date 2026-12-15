// Package adminclient holds the contract of the Superphenix API admin endpoints the operator uses to
// bind its Organization and Project resources, and a client for them. The API serves these types,
// the operator consumes them.
package adminclient

// Organization is an organization as returned by the admin endpoints.
type Organization struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OwnerID string `json:"ownerId"`
}

// Project is a project as returned by the admin endpoints.
type Project struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organizationId"`
	Name           string `json:"name"`
}

// SecretHeader is the header holding the admin secret.
const SecretHeader = "Secret"

// Paths of the admin endpoints, relative to the admin server root.
const (
	PingPath         = "/admin/ping"
	OrganizationPath = "/admin/organization/%s"
	ProjectPath      = "/admin/organization/%s/project/%s"
)
