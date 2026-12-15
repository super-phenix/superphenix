package explore

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/admin/superadmin"
	v1 "github.com/super-phenix/superphenix/pkg/permify-wrapper/pkg/base/v1"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// URL params. Not {orgaId}: an edition that audits these routes would file them in that organization's own audit log.
const (
	paramOrganization = "organizationId"
	paramProject      = "projectId"
	paramResource     = "resourceId"
)

// Roles of a member.
const (
	roleOwner = "owner"
	roleGuest = "guest"
)

// Contacts are the contacts of an organization.
type Contacts struct {
	Administrative *string `json:"administrative"`
	Billing        *string `json:"billing"`
	Technical      *string `json:"technical"`
}

// Organization is an organization with its counters.
type Organization struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	OwnerID    uuid.UUID `json:"ownerId"`
	OwnerEmail string    `json:"ownerEmail"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
	// Members counts the owner and the guests.
	Members int64 `json:"members"`
	// MemberIDs are the guests, without the owner.
	MemberIDs []uuid.UUID `json:"memberIds"`
	Projects  int64       `json:"projects"`
	Contacts  Contacts    `json:"contacts"`
}

// Member is a user of an organization.
type Member struct {
	UserID uuid.UUID `json:"userId"`
	Email  string    `json:"email"`
	// Role is "owner" or "guest".
	Role string `json:"role"`
}

// Group is a group of an organization, other than its owner group.
type Group struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// PredefinedKey is "admin", "billing" or "developer"; nil for a custom group.
	PredefinedKey *string `json:"predefinedKey"`
}

// OrganizationDetails is an organization with its members, projects and groups.
type OrganizationDetails struct {
	Organization Organization `json:"organization"`
	Members      []Member     `json:"members"`
	Projects     []Project    `json:"projects"`
	Groups       []Group      `json:"groups"`
}

// Deactivation is a reason why a project is deactivated.
type Deactivation struct {
	Reason    string    `json:"reason"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

// Project is a project with its counters. It is active when it has no deactivation.
type Project struct {
	ID               uuid.UUID      `json:"id"`
	Name             string         `json:"name"`
	OrganizationID   uuid.UUID      `json:"organizationId"`
	OrganizationName string         `json:"organizationName"`
	CreatedAt        time.Time      `json:"createdAt"`
	UpdatedAt        time.Time      `json:"updatedAt"`
	Active           bool           `json:"active"`
	Deactivations    []Deactivation `json:"deactivations"`
	Resources        int64          `json:"resources"`
}

// ProjectDetails is a project with its resources.
type ProjectDetails struct {
	Project   Project    `json:"project"`
	Resources []Resource `json:"resources"`
}

// Resource is a product deployed in an AZ. A resource whose project is gone is kept, with an empty projectName and
// organizationName, and a null organizationId.
type Resource struct {
	ID             uuid.UUID  `json:"id"`
	EffectiveID    string     `json:"effectiveId"`
	Name           string     `json:"name"`
	Type           string     `json:"type"`
	AZ             string     `json:"az"`
	ProjectID      uuid.UUID  `json:"projectId"`
	ProjectName    string     `json:"projectName"`
	OrganizationID *uuid.UUID `json:"organizationId"`
	// OrganizationName is empty when the organization is gone.
	OrganizationName string    `json:"organizationName"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// ListOrganizations answers every organization, by name.
//
//	@Summary	List every organization
//	@Tags		Admin endpoint, Explore
//	@Produce	json
//	@Success	200	{array}	Organization
//	@Failure	401
//	@Failure	500
//	@Router		/explore/organizations [get]
//	@Security	AdminSecret
func (*Service) ListOrganizations(w http.ResponseWriter, r *http.Request) {
	var orgs []model.Organization
	err := db.Client.WithContext(r.Context()).Preload("Owner").Preload("Users").Preload("Projects").
		Order("name").Find(&orgs).Error
	body := make([]Organization, len(orgs))
	for i := range orgs {
		body[i] = toOrganization(orgs[i])
	}
	respond(w, r, body, err)
}

// GetOrganization answers an organization with its members, projects and groups.
//
//	@Summary		Get an organization
//	@Description	The organization with its members, projects and groups.
//	@Tags			Admin endpoint, Explore
//	@Produce		json
//	@Param			organizationId	path		string	true	"Organization ID"
//	@Success		200				{object}	OrganizationDetails
//	@Failure		400
//	@Failure		401
//	@Failure		404
//	@Failure		500
//	@Router			/explore/organizations/{organizationId} [get]
//	@Security		AdminSecret
func (*Service) GetOrganization(w http.ResponseWriter, r *http.Request) {
	id, ok := superadmin.IDParam(w, r, paramOrganization)
	if !ok {
		return
	}
	details, err := findOrganization(r.Context(), id)
	respond(w, r, details, err)
}

func findOrganization(ctx context.Context, id uuid.UUID) (OrganizationDetails, error) {
	var org model.Organization
	err := db.Client.WithContext(ctx).Preload("Owner").Preload("Projects").
		Preload("Users", func(tx *gorm.DB) *gorm.DB { return tx.Order("email") }).
		First(&org, "id = ?", id).Error
	if err != nil {
		return OrganizationDetails{}, err
	}
	projects, err := findProjects(ctx, "projects.orga_id = ?", id)
	if err != nil {
		return OrganizationDetails{}, err
	}
	var groups []model.Group
	err = db.Client.WithContext(ctx).Where("orga_id = ? AND (predefined_key IS NULL OR predefined_key <> ?)",
		id, v1.PredefinedGroupOwner).Order("name").Find(&groups).Error
	if err != nil {
		return OrganizationDetails{}, fmt.Errorf("failed to list groups: %w", err)
	}
	details := OrganizationDetails{Organization: toOrganization(org), Members: toMembers(org), Projects: projects,
		Groups: make([]Group, len(groups))}
	for i, g := range groups {
		details.Groups[i] = Group{ID: g.ID, Name: g.Name, PredefinedKey: g.PredefinedKey}
	}
	return details, nil
}

// ListProjects answers every project, by organization then name.
//
//	@Summary	List every project
//	@Tags		Admin endpoint, Explore
//	@Produce	json
//	@Success	200	{array}	Project
//	@Failure	401
//	@Failure	500
//	@Router		/explore/projects [get]
//	@Security	AdminSecret
func (*Service) ListProjects(w http.ResponseWriter, r *http.Request) {
	body, err := findProjects(r.Context())
	respond(w, r, body, err)
}

// GetProject answers a project with its resources.
//
//	@Summary		Get a project
//	@Description	The project with its resources.
//	@Tags			Admin endpoint, Explore
//	@Produce		json
//	@Param			projectId	path		string	true	"Project ID"
//	@Success		200			{object}	ProjectDetails
//	@Failure		400
//	@Failure		401
//	@Failure		404
//	@Failure		500
//	@Router			/explore/projects/{projectId} [get]
//	@Security		AdminSecret
func (*Service) GetProject(w http.ResponseWriter, r *http.Request) {
	id, ok := superadmin.IDParam(w, r, paramProject)
	if !ok {
		return
	}
	projects, err := findProjects(r.Context(), "projects.id = ?", id)
	if err == nil && len(projects) == 0 {
		err = gorm.ErrRecordNotFound
	}
	if err != nil {
		superadmin.WriteError(w, r, err)
		return
	}
	resources, err := findResources(r.Context(), "products.project_id = ?", id)
	respond(w, r, ProjectDetails{Project: projects[0], Resources: resources}, err)
}

// ListResources answers every resource, newest first.
//
//	@Summary		List every resource
//	@Description	Newest first.
//	@Tags			Admin endpoint, Explore
//	@Produce		json
//	@Success		200	{array}	Resource
//	@Failure		401
//	@Failure		500
//	@Router			/explore/resources [get]
//	@Security		AdminSecret
func (*Service) ListResources(w http.ResponseWriter, r *http.Request) {
	body, err := findResources(r.Context())
	respond(w, r, body, err)
}

// GetResource answers a resource.
//
//	@Summary	Get a resource
//	@Tags		Admin endpoint, Explore
//	@Produce	json
//	@Param		resourceId	path		string	true	"Resource ID"
//	@Success	200			{object}	Resource
//	@Failure	400
//	@Failure	401
//	@Failure	404
//	@Failure	500
//	@Router		/explore/resources/{resourceId} [get]
//	@Security	AdminSecret
func (*Service) GetResource(w http.ResponseWriter, r *http.Request) {
	id, ok := superadmin.IDParam(w, r, paramResource)
	if !ok {
		return
	}
	resources, err := findResources(r.Context(), "products.id = ?", id)
	if err == nil && len(resources) == 0 {
		err = gorm.ErrRecordNotFound
	}
	if err != nil {
		superadmin.WriteError(w, r, err)
		return
	}
	superadmin.WriteJSON(w, r, resources[0])
}

// findProjects answers the projects matching conds, with their organization, deactivations and resource count.
func findProjects(ctx context.Context, conds ...any) ([]Project, error) {
	var projects []model.Project
	err := db.Client.WithContext(ctx).Joins("Organization").
		Preload("Deactivations", func(tx *gorm.DB) *gorm.DB { return tx.Order("created_at") }).
		Order(`"Organization"."name", projects.name`).Find(&projects, conds...).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list projects: %w", err)
	}
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	counts, err := superadmin.CountResources(ctx, ids)
	if err != nil {
		return nil, err
	}
	body := make([]Project, len(projects))
	for i := range projects {
		body[i] = toProject(projects[i], counts[projects[i].ID])
	}
	return body, nil
}

// findResources answers the resources matching conds, newest first.
func findResources(ctx context.Context, conds ...any) ([]Resource, error) {
	var products []model.Product
	err := db.Client.WithContext(ctx).Joins("Project").Joins("Project.Organization").
		Order("products.created_at DESC").Find(&products, conds...).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list resources: %w", err)
	}
	body := make([]Resource, len(products))
	for i := range products {
		body[i] = toResource(products[i])
	}
	return body, nil
}

func toOrganization(org model.Organization) Organization {
	guests := superadmin.Guests(org)
	guestIds := make([]uuid.UUID, len(guests))
	for i, guest := range guests {
		guestIds[i] = guest.ID
	}
	slices.SortFunc(guestIds, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	result := Organization{
		ID: org.ID, Name: org.Name, OwnerID: org.OwnerId, CreatedAt: org.CreatedAt, UpdatedAt: org.UpdatedAt,
		Members: int64(len(guests)) + 1, MemberIDs: guestIds, Projects: int64(len(org.Projects)),
		Contacts: Contacts{Administrative: org.AdministrativeContact, Billing: org.BillingContact, Technical: org.TechnicalContact},
	}
	if org.Owner != nil {
		result.OwnerEmail = org.Owner.Email
	}
	return result
}

// toMembers lists the owner, then the guests in the order of org.Users. A deleted owner is left out.
func toMembers(org model.Organization) []Member {
	members := make([]Member, 0, len(org.Users)+1)
	if org.Owner != nil {
		members = append(members, Member{UserID: org.Owner.ID, Email: org.Owner.Email, Role: roleOwner})
	}
	for _, guest := range superadmin.Guests(org) {
		members = append(members, Member{UserID: guest.ID, Email: guest.Email, Role: roleGuest})
	}
	return members
}

func toProject(project model.Project, resources int64) Project {
	result := Project{
		ID: project.ID, Name: project.Name, OrganizationID: project.OrgaId, CreatedAt: project.CreatedAt,
		UpdatedAt: project.UpdatedAt, Active: len(project.Deactivations) == 0,
		Deactivations: make([]Deactivation, len(project.Deactivations)), Resources: resources,
	}
	if project.Organization != nil {
		result.OrganizationName = project.Organization.Name
	}
	for i, d := range project.Deactivations {
		result.Deactivations[i] = Deactivation{Reason: d.Reason, Message: d.Message, CreatedAt: d.CreatedAt}
	}
	return result
}

// toResource leaves projectName and organizationName empty, and organizationId null, when the project is gone.
func toResource(product model.Product) Resource {
	result := Resource{
		ID: product.ID, EffectiveID: product.EffectiveID, Name: product.ProductName, Type: product.ProductTypeId,
		AZ: product.CodeAZ, ProjectID: product.ProjectId, ProjectName: product.Project.Name,
		CreatedAt: product.CreatedAt, UpdatedAt: product.UpdatedAt,
	}
	if product.Project.ID != uuid.Nil {
		result.OrganizationID = &product.Project.OrgaId
	}
	if product.Project.Organization != nil {
		result.OrganizationName = product.Project.Organization.Name
	}
	return result
}

func respond(w http.ResponseWriter, r *http.Request, body any, err error) {
	if err != nil {
		superadmin.WriteError(w, r, err)
		return
	}
	superadmin.WriteJSON(w, r, body)
}
