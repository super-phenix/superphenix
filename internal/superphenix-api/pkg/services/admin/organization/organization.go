package organization

import (
	"encoding/json"
	"errors"
	"net/http"

	crudOrganization "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/organization"
	crudProject "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/project"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	httpError "github.com/super-phenix/superphenix/pkg/utils/error"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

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
