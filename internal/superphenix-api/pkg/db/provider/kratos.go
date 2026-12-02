package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/organization"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/project/project"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/consts"

	"github.com/google/uuid"
	kratos "github.com/ory/kratos-client-go"

	"github.com/rs/zerolog/log"
	"gorm.io/gorm/clause"
)

type Traits struct {
	Email string `json:"email"`
	Name  struct {
		First string `json:"first"`
		Last  string `json:"last"`
	} `json:"name"`
}

// InitializeKratosUser creates or updates a DB User from a Kratos User.
// Matches by email; creates if new (and initialize a default org and project), updates name/email if existing.
func InitializeKratosUser(r *http.Request, session *kratos.Session) *http.Request {

	var traits Traits
	tmp, err := json.Marshal(session.Identity.Traits)
	if err == nil {
		err = json.Unmarshal(tmp, &traits)
	}
	if err != nil {
		log.Error().Ctx(r.Context()).Any("traits", session.Identity.Traits).Msg("Couldn't cast traits")
		return r
	}

	userId, err := ProvisionUser(r.Context(), model.User{
		ProviderId: session.Identity.Id,
		Email:      traits.Email,
		Firstname:  &traits.Name.First,
		Lastname:   &traits.Name.Last,
		IsActive:   config.Global.UserSettings.UserIsActiveOnCreate,
	})
	if err != nil {
		log.Error().Ctx(r.Context()).Err(err).Str("providerId", session.Identity.Id).Msg("Failed to provision user")
		if userId == uuid.Nil {
			return r
		}
	}

	return r.WithContext(context.WithValue(r.Context(), consts.ContextUserId, userId.String()))
}

// ProvisionUser creates the Kratos user identified by user.ProviderId on first use, with its personal organization
// and default project, or refreshes its names and email, and returns its ID. user.IsActive only applies to a new
// user. It runs on every authenticated request, so it does not read the user back. When the user was created but its
// organization or project failed to initialize, the ID is returned with the error.
func ProvisionUser(ctx context.Context, user model.User) (uuid.UUID, error) {
	firstname, lastname, email := user.Firstname, user.Lastname, user.Email
	user.Provider = db.KratosProvider
	user.PersonalOrg = []model.Organization{{Name: "Personal Org"}}
	result := db.Client.WithContext(ctx).
		Where(model.User{Provider: db.KratosProvider, ProviderId: user.ProviderId}).
		Preload(clause.Associations).
		FirstOrCreate(&user)
	if result.Error != nil {
		return uuid.Nil, fmt.Errorf("failed to provision user %s: %w", user.ProviderId, result.Error)
	}

	if result.RowsAffected == 1 {
		if err := organization.InitOrganization(ctx, user.PersonalOrg[0], user.ID); err != nil {
			return user.ID, fmt.Errorf("failed to initialize personal organization of user %s: %w", user.ID, err)
		}
		if _, err := project.InitializeProject(ctx, user.ID, user.PersonalOrg[0].ID, "default"); err != nil {
			return user.ID, fmt.Errorf("failed to initialize default project of user %s: %w", user.ID, err)
		}
		return user.ID, nil
	}

	user.Firstname, user.Lastname, user.Email = firstname, lastname, email
	if err := db.Client.WithContext(ctx).Omit(clause.Associations).Save(&user).Error; err != nil {
		return user.ID, fmt.Errorf("failed to refresh user %s: %w", user.ID, err)
	}
	return user.ID, nil
}
