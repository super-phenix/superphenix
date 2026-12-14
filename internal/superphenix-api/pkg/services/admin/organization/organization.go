package organization

import (
	"encoding/json"
	"errors"
	"net/http"

	crudOrganization "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/organization"
	crudProject "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/project"
	crudUser "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/user"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	organizationService "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/organization"
	projectService "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/project/project"
	"github.com/super-phenix/superphenix/pkg/utils/decoder"
	httpError "github.com/super-phenix/superphenix/pkg/utils/error"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// maxBodySizeMB bounds the request bodies of the admin organization endpoints.
const maxBodySizeMB = 1

// GetOrganization returns an organization.
//
//	@Summary		Get an Organization
//	@Description	Get an Organization by id
//	@Tags			Admin endpoint, Organization
//	@Produce		json
//	@Param			orgaId	path		string			true	"Organization ID"
//	@Success		200		{object}	adminclient.Organization	"Organization"
//	@Failure		400
//	@Failure		404
//	@Failure		500
//	@Router			/admin/organization/{orgaId} [get]
func (h *Service) GetOrganization(w http.ResponseWriter, r *http.Request) {
	orgaId, ok := parseID(w, r, "orgaId")
	if !ok {
		return
	}

	orga, err := crudOrganization.FindById(orgaId.String())
	if err != nil {
		writeFindError(w, r, err, "organization")
		return
	}
	writeJSON(w, http.StatusOK, toOrganization(orga))
}

// CreateOrganization creates an organization with the given id, its permissions, default groups
// and default project. An organization deleted with this id is restored and initialized again.
//
//	@Summary		Create an Organization
//	@Description	Create an Organization with the given id, or restore the deleted one
//	@Tags			Admin endpoint, Organization
//	@Accept			json
//	@Produce		json
//	@Param			orgaId	path		string					true	"Organization ID"
//	@Param			Body	body		adminclient.CreateOrganizationRequest	true	"Organization"
//	@Success		201		{object}	adminclient.Organization			"Created Organization"
//	@Failure		400
//	@Failure		409		"An organization with this id exists"
//	@Failure		422		"The owner is not a known user"
//	@Failure		500
//	@Router			/admin/organization/{orgaId} [put]
func (h *Service) CreateOrganization(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	orgaId, ok := parseID(w, r, "orgaId")
	if !ok {
		return
	}

	var body adminclient.CreateOrganizationRequest
	if err := decoder.HandleHTTPJSON(w, r, &body, maxBodySizeMB); err != nil {
		return
	}
	ownerId, err := uuid.Parse(body.OwnerID)
	if err != nil || ownerId == uuid.Nil {
		httpError.Http(w, r, http.StatusBadRequest).Msg("invalid ownerId")
		return
	}

	orga, err := organizationService.Initialize(r.Context(), organizationService.InitParams{
		ID:      orgaId,
		Name:    body.Name,
		OwnerID: ownerId,
	})
	switch {
	case errors.Is(err, organizationService.ErrOrganizationExists):
		httpError.Http(w, r, http.StatusConflict).Msg("organization already exists")
		return
	case errors.Is(err, organizationService.ErrOwnerNotFound):
		httpError.Http(w, r, http.StatusUnprocessableEntity).Msg("owner not found")
		return
	case err != nil:
		log.Error().Err(err).Str("orgaId", orgaId.String()).Msg("Failed to create organization")
		httpError.Http(w, r, http.StatusInternalServerError).Msg(http.StatusText(http.StatusInternalServerError))
		return
	}

	log.Info().Str("orgaId", orga.ID.String()).Str("ownerId", orga.OwnerId.String()).Msg("Organization created by an admin")
	writeJSON(w, http.StatusCreated, toOrganization(orga))
}

// GetProject returns a project of an organization.
//
//	@Summary		Get a Project
//	@Description	Get a Project of an Organization by id
//	@Tags			Admin endpoint, Project
//	@Produce		json
//	@Param			orgaId		path		string	true	"Organization ID"
//	@Param			projectId	path		string	true	"Project ID"
//	@Success		200			{object}	adminclient.Project	"Project"
//	@Failure		400
//	@Failure		404			"No such project in this organization"
//	@Failure		500
//	@Router			/admin/organization/{orgaId}/project/{projectId} [get]
func (h *Service) GetProject(w http.ResponseWriter, r *http.Request) {
	orgaId, ok := parseID(w, r, "orgaId")
	if !ok {
		return
	}
	projectId, ok := parseID(w, r, "projectId")
	if !ok {
		return
	}

	p, err := crudProject.FindByIdAndOrgaId(projectId, orgaId)
	if err != nil {
		writeFindError(w, r, err, "project")
		return
	}
	writeJSON(w, http.StatusOK, toProject(p))
}

// CreateProject creates a project with the given id in an organization, with its permissions and
// quota. A project of this organization deleted with this id is restored and initialized again.
// The project creation quota of the organization is not checked.
//
//	@Summary		Create a Project
//	@Description	Create a Project with the given id in an Organization, or restore the deleted one
//	@Tags			Admin endpoint, Project
//	@Accept			json
//	@Produce		json
//	@Param			orgaId		path		string				true	"Organization ID"
//	@Param			projectId	path		string				true	"Project ID"
//	@Param			Body		body		adminclient.CreateProjectRequest	true	"Project"
//	@Success		201			{object}	adminclient.Project				"Created Project"
//	@Failure		400
//	@Failure		404			"The organization does not exist"
//	@Failure		409			"A project with this id exists, in this organization or another one"
//	@Failure		500
//	@Router			/admin/organization/{orgaId}/project/{projectId} [put]
func (h *Service) CreateProject(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	orgaId, ok := parseID(w, r, "orgaId")
	if !ok {
		return
	}
	projectId, ok := parseID(w, r, "projectId")
	if !ok {
		return
	}

	var body adminclient.CreateProjectRequest
	if err := decoder.HandleHTTPJSON(w, r, &body, maxBodySizeMB); err != nil {
		return
	}

	p, err := projectService.InitializeProjectWithID(r.Context(), orgaId, projectId, body.Name)
	switch {
	case errors.Is(err, projectService.ErrOrganizationNotFound):
		httpError.Http(w, r, http.StatusNotFound).Msg("organization not found")
		return
	case errors.Is(err, projectService.ErrProjectExists):
		httpError.Http(w, r, http.StatusConflict).Msg("project already exists")
		return
	case err != nil:
		log.Error().Err(err).Str("orgaId", orgaId.String()).Str("projectId", projectId.String()).Msg("Failed to create project")
		httpError.Http(w, r, http.StatusInternalServerError).Msg(http.StatusText(http.StatusInternalServerError))
		return
	}

	log.Info().Str("orgaId", orgaId.String()).Str("projectId", p.ID.String()).Msg("Project created by an admin")
	writeJSON(w, http.StatusCreated, adminclient.Project{ID: p.ID.String(), OrganizationID: orgaId.String(), Name: p.Name})
}

// FindUser returns the user with the given email, compared case-insensitively.
//
//	@Summary		Find a User
//	@Description	Find a User by email
//	@Tags			Admin endpoint, User
//	@Produce		json
//	@Param			email	query		string	true	"User email"
//	@Success		200		{object}	adminclient.User	"User"
//	@Failure		400
//	@Failure		404		"No user has this email"
//	@Failure		409		"Several users have this email"
//	@Failure		500
//	@Router			/admin/user [get]
func (h *Service) FindUser(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	email := r.URL.Query().Get("email")
	if email == "" {
		httpError.Http(w, r, http.StatusBadRequest).Msg("email is required")
		return
	}

	users, err := crudUser.FindAllByEmail(r.Context(), email)
	if err != nil {
		log.Error().Err(err).Msg("Failed to find user by email")
		httpError.Http(w, r, http.StatusInternalServerError).Msg(http.StatusText(http.StatusInternalServerError))
		return
	}
	switch len(users) {
	case 0:
		httpError.Http(w, r, http.StatusNotFound).Msg("user not found")
	case 1:
		writeJSON(w, http.StatusOK, adminclient.User{ID: users[0].ID.String(), Email: users[0].Email})
	default:
		httpError.Http(w, r, http.StatusConflict).Msg("several users have this email")
	}
}

// parseID parses a UUID path parameter, answering 400 when it is invalid. The nil UUID is
// rejected: GORM struct conditions drop zero values, so it would match any row.
func parseID(w http.ResponseWriter, r *http.Request, param string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, param))
	if err != nil || id == uuid.Nil {
		httpError.Http(w, r, http.StatusBadRequest).Msgf("invalid %s", param)
		return uuid.Nil, false
	}
	return id, true
}

// writeFindError answers 404 for a missing row and 500 otherwise.
func writeFindError(w http.ResponseWriter, r *http.Request, err error, resource string) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpError.Http(w, r, http.StatusNotFound).Msgf("%s not found", resource)
		return
	}
	log := logger.GetLogger(r.Context())
	log.Error().Err(err).Msgf("Failed to find %s", resource)
	httpError.Http(w, r, http.StatusInternalServerError).Msg(http.StatusText(http.StatusInternalServerError))
}

// Ping answers 204, so that a client can check that the server answers and accepts its secret.
//
//	@Summary		Ping
//	@Description	Check that the admin server answers and accepts the secret
//	@Tags			Admin endpoint
//	@Success		204
//	@Failure		401
//	@Router			/admin/ping [get]
func (h *Service) Ping(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func toOrganization(o model.Organization) adminclient.Organization {
	return adminclient.Organization{ID: o.ID.String(), Name: o.Name, OwnerID: o.OwnerId.String()}
}

func toProject(p model.Project) adminclient.Project {
	return adminclient.Project{ID: p.ID.String(), OrganizationID: p.OrgaId.String(), Name: p.Name}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
