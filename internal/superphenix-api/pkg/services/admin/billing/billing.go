package billing

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/consts"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	httpError "github.com/super-phenix/superphenix/pkg/utils/error"
	"gorm.io/gorm"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	ch "github.com/super-phenix/superphenix/pkg/chi-helper"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

type OrganizationInfo struct {
	OwnerName             string `json:"ownerName"`
	OwnerEmail            string `json:"ownerEmail"`
	AdministrativeContact string `json:"administrativeContact"`
	BillingContact        string `json:"billingContact"`
	TechnicalContact      string `json:"technicalContact"`
}

// GetProjectName retrieve the project name by spx ID
//
//	@Summary		Get Project Name
//	@Description	Get Project Name by SPX Project ID
//	@Tags			Admin endpoint, Billing, v1
//	@Produce		plain
//	@Param			code	path		string	true	"AZ Code to delete"
//	@Success		200		string		"Project Name"
//	@Failure		400		{string}	string	"Error"
//	@Failure		404		{string}	string	"Error"
//
//	@Router			/billing/project/{projectId} [get]
//	@Security		AdminSecret
func (h *Service) GetProjectName(w http.ResponseWriter, r *http.Request) {
	spxProjectId := chi.URLParam(r, "projectId")
	projectId, _ := strings.CutPrefix(spxProjectId, fmt.Sprintf("%s-", spxId.FrameworkPrefix()))

	projectUuid, err := uuid.Parse(projectId)
	if err != nil {
		log.Error().Err(err).Str("projectId", projectId).Msg("Failed to parse projectId")
		httpError.Http(w, r, http.StatusBadRequest).Msg(consts.SpxWrongPathParam)
		return
	}
	project, err := crud.FindUnscoped[model.Project, model.Project](model.Project{
		Model: model.Model{
			ID: projectUuid,
		},
	})
	if err != nil {
		log.Error().Err(err).Str("projectId", projectId).Msg(consts.SpxProjectNotFound)
		httpError.Http(w, r, http.StatusNotFound).Msg(consts.SpxProjectNotFound)
		return
	}
	ch.String(w, http.StatusOK, project.Name)
}

// GetOrgaName retrieve the organization name by SPX Organization ID
//
//	@Summary		Get Organization Name
//	@Description	Get Organization Name by SPX Organization ID
//	@Tags			Admin endpoint, Billing, v1
//	@Produce		plain
//	@Param			orgaId	path		string	true	"Organization ID"
//	@Success		200		string		"Organization Name"
//	@Failure		400		{string}	string	"Error"
//	@Failure		500		{string}	string	"Error"
//
//	@Router			/billing/organization/{orgaId} [get]
//	@Security		AdminSecret
func (h *Service) GetOrgaName(w http.ResponseWriter, r *http.Request) {
	spxOrgaId := chi.URLParam(r, "orgaId")
	orgaId, _ := strings.CutPrefix(spxOrgaId, fmt.Sprintf("%s-", spxId.FrameworkPrefix()))

	orgaUuid, err := uuid.Parse(orgaId)
	if err != nil || orgaUuid == uuid.Nil {
		log.Error().Err(err).Str("orgaId", orgaId).Msg("Failed to parse Orga Id")
		httpError.Http(w, r, http.StatusBadRequest).Msg(consts.SpxWrongPathParam)
		return
	}
	orga, err := crud.FindUnscoped[model.Organization, model.Organization](model.Organization{
		Model: model.Model{
			ID: orgaUuid,
		},
	})

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			log.Error().Err(err).Str("orgaId", orgaId).Msg(consts.SpxOrgNotFound)
			httpError.Http(w, r, http.StatusNotFound).Msg(consts.SpxOrgNotFound)
		} else {
			log.Error().Err(err).Str("orgaId", orgaId).Msg(consts.SpxOrgFailed)
			httpError.Http(w, r, http.StatusInternalServerError).Msg(consts.SpxOrgFailed)
		}
		return
	}
	ch.String(w, http.StatusOK, orga.Name)
}

// GetResourceName retrieve the resource name by Resource ID
//
//	@Summary		Get Resource Name
//	@Description	Get Resource Name by Resource ID
//	@Tags			Admin endpoint, Billing, v1
//	@Produce		plain
//	@Param			resourceId	path		string	true	"Resource ID"
//	@Success		200			string		"Resource Name"
//	@Failure		400			{string}	string	"Error"
//	@Failure		404			{string}	string	"Error"
//
//	@Router			/billing/resource/{resourceId} [get]
//	@Security		AdminSecret
func (h *Service) GetResourceName(w http.ResponseWriter, r *http.Request) {
	resourceId := chi.URLParam(r, "resourceId")

	resourceUuid, err := uuid.Parse(resourceId)
	if err != nil {
		log.Error().Err(err).Str("resourceId", resourceId).Msg("Failed to parse resourceId")
		httpError.Http(w, r, http.StatusBadRequest).Msg(consts.SpxWrongPathParam)
		return
	}
	product, err := crud.FindUnscoped[model.Product, model.Product](model.Product{
		Model: model.Model{
			ID: resourceUuid,
		},
	})
	if err != nil {
		log.Error().Err(err).Str("resourceId", resourceId).Msg(consts.SpxResourceNotFound)
		httpError.Http(w, r, http.StatusNotFound).Msg(consts.SpxResourceNotFound)
		return
	}
	ch.String(w, http.StatusOK, product.ProductName)
}

// GetOrgaInfo retrieve the organization owner and contacts information
//
//	@Summary		Get Organization Information
//	@Description	Get Organization owner and contacts information
//	@Tags			Admin endpoint, Billing, v1
//	@Produce		json
//	@Param			orgaId	path		string				true	"Organization ID"
//	@Success		200		{object}	OrganizationInfo	"Organization Info"
//	@Failure		400		{string}	string				"Error"
//	@Failure		500		{string}	string				"Error"
//
//	@Router			/billing/organization/{orgaId}/info [get]
//	@Security		AdminSecret
func (h *Service) GetOrgaInfo(w http.ResponseWriter, r *http.Request) {
	spxOrgaId := chi.URLParam(r, "orgaId")
	orgaId, _ := strings.CutPrefix(spxOrgaId, fmt.Sprintf("%s-", spxId.FrameworkPrefix()))

	orgaUuid, err := uuid.Parse(orgaId)
	if err != nil || orgaUuid == uuid.Nil {
		log.Error().Err(err).Str("orgaId", orgaId).Msg("Failed to parse Orga Id")
		httpError.Http(w, r, http.StatusBadRequest).Msg(consts.SpxWrongPathParam)
		return
	}
	orga, err := crud.FindUnscoped[model.Organization, model.Organization](model.Organization{
		Model: model.Model{
			ID: orgaUuid,
		},
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			log.Error().Err(err).Str("orgaId", orgaId).Msg(consts.SpxOrgNotFound)
			httpError.Http(w, r, http.StatusNotFound).Msg(consts.SpxOrgNotFound)
		} else {
			log.Error().Err(err).Str("orgaId", orgaId).Msg(consts.SpxOrgFailed)
			httpError.Http(w, r, http.StatusInternalServerError).Msg(consts.SpxOrgFailed)
		}
		return
	}

	// get owner
	owner, err := crud.FindUnscoped[model.User, model.User](model.User{
		Model: model.Model{
			ID: orga.OwnerId,
		},
	})
	if err != nil {
		log.Error().Err(err).Str("orgaId", orgaId).Str("owner", orga.OwnerId.String()).Msg(consts.SpxOwnerNotFound)
		httpError.Http(w, r, http.StatusNotFound).Msg(consts.SpxOwnerNotFound)
		return
	}

	// Names and contacts are nullable in the database.
	valueOrEmpty := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}

	result := OrganizationInfo{
		OwnerName:             strings.TrimSpace(valueOrEmpty(owner.Firstname) + " " + valueOrEmpty(owner.Lastname)),
		OwnerEmail:            owner.Email,
		AdministrativeContact: valueOrEmpty(orga.AdministrativeContact),
		BillingContact:        valueOrEmpty(orga.BillingContact),
		TechnicalContact:      valueOrEmpty(orga.TechnicalContact),
	}

	d, _ := json.Marshal(result)

	ch.Data(w, http.StatusOK, ch.MIMEJSON, d)
}
