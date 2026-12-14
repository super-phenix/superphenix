// Package adminclient holds the contract of the Superphenix API admin endpoints that create the
// organizations and projects declared by the operator's Organization and Project resources, and
// a client for them. The API serves these types, the operator consumes them.
package adminclient

// Organization is an organization as returned by the admin endpoints.
type Organization struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OwnerID string `json:"ownerId"`
}

// CreateOrganizationRequest is the body of the organization creation.
type CreateOrganizationRequest struct {
	// Name is the initial name of the organization; the API owns it afterwards.
	Name string `json:"name" validate:"required,max=63"`
	// OwnerID is the id of an existing user.
	OwnerID string `json:"ownerId" validate:"required,uuid"`
}

// Project is a project as returned by the admin endpoints.
type Project struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organizationId"`
	Name           string `json:"name"`
}

// CreateProjectRequest is the body of the project creation.
type CreateProjectRequest struct {
	// Name is the initial name of the project; the API owns it afterwards.
	Name string `json:"name" validate:"required,max=63"`
}

// User is a user as returned by the admin endpoints.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// SecretHeader is the header holding the admin secret.
const SecretHeader = "Secret"

// Paths of the admin endpoints, relative to the admin server root.
const (
	PingPath         = "/admin/ping"
	OrganizationPath = "/admin/organization/%s"
	ProjectPath      = "/admin/organization/%s/project/%s"
	UserPath         = "/admin/user"
)
