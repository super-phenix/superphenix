package project

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	httpModel "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/publicHttp/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/quota"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func FindAllByOrgaId(orgaId string) ([]model.Project, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	return crud.FindAll[model.Project, model.Project](model.Project{
		OrgaId: orgaUuid,
	})
}

func FindById(projectId string) (httpModel.APIProject, error) {
	projectUuid, _ := uuid.Parse(projectId)
	return crud.Find[model.Project, httpModel.APIProject](model.Project{
		Model: model.Model{
			ID: projectUuid,
		},
	})
}

// DeleteById deletes the project only when it belongs to the given
// organization. It returns gorm.ErrRecordNotFound when no row matches.
//
// Its quotas (project and AZ quotas) and deactivations are removed in the same transaction; the
// ResourceQuotas in the AZs are left to the garbage collector.
func DeleteById(projectId, orgaId uuid.UUID) error {
	return db.Client.Transaction(func(tx *gorm.DB) error {
		// First, as it takes the organization lock the quota writes take. A project of another
		// organization rolls everything back below.
		if err := quota.DeleteForProject(tx, orgaId, projectId); err != nil {
			if errors.Is(err, quota.ErrOrganizationNotFound) {
				return gorm.ErrRecordNotFound
			}
			return err
		}
		result := tx.
			Where("id = ? AND orga_id = ?", projectId, orgaId).
			Delete(&model.Project{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Where("project_id = ?", projectId).Delete(&model.ProjectDeactivation{}).Error
	})
}

// FindByIdAndOrgaId returns the project only when it belongs to the given
// organization. It is the authorization guard used before any destructive
// operation on a project, so that a project of another organization cannot be
// addressed by id alone.
//
// The query is explicit on purpose: GORM struct conditions drop zero-value
// fields, so a nil id would otherwise match any project of the organization.
func FindByIdAndOrgaId(projectId, orgaId uuid.UUID) (model.Project, error) {
	var p model.Project
	err := db.Client.
		Where("id = ? AND orga_id = ?", projectId, orgaId).
		First(&p).Error
	return p, err
}

// FindIdsInOrga returns, among projectIds, the ones that belong to the given
// organization. Unknown ids and ids of another organization are left out.
func FindIdsInOrga(projectIds []uuid.UUID, orgaId uuid.UUID) ([]uuid.UUID, error) {
	found := []uuid.UUID{}
	if len(projectIds) == 0 {
		return found, nil
	}
	err := db.Client.
		Model(&model.Project{}).
		Where("orga_id = ? AND id IN ?", orgaId, projectIds).
		Pluck("id", &found).Error
	return found, err
}

// CreateProject create a new project into the database
//
// DO NOT USE OUTSIDE OF PROJECT INITIALIZATION - data.InitializeProject
func CreateProject(ctx context.Context, orgaId uuid.UUID, name string) (model.Project, error) {
	log := logger.GetLogger(ctx)
	newProject := model.Project{
		Name:   name,
		OrgaId: orgaId,
	}

	result := db.Client.Create(&newProject)
	if result.Error != nil {
		log.Error().Ctx(ctx).Err(result.Error).Str("orgaId", orgaId.String()).Str("projectName", name).Any("project", newProject).Msg("Failed to create project in database")
		return model.Project{}, result.Error
	}
	return newProject, nil
}

func UpdateProject(ctx context.Context, orgaId uuid.UUID, projectId, name string) (httpModel.APIProject, error) {
	log := logger.GetLogger(ctx)
	projectUuid, err := uuid.Parse(projectId)
	if err != nil {
		log.Err(err).Ctx(ctx).Str("projectId", projectId).Msg("Failed to parse project id")
		return httpModel.APIProject{}, err
	}

	p, err := crud.Find[model.Project, model.Project](model.Project{
		Model: model.Model{
			ID: projectUuid,
		},
		OrgaId: orgaId,
	})
	if err != nil {
		log.Err(err).Ctx(ctx).Str("orgaId", orgaId.String()).Str("projectId", projectId).Msg("Failed to find project")
		return httpModel.APIProject{}, err
	}

	p.Name = name
	result := db.Client.Save(&p)

	var cast httpModel.APIProject
	temporaryVariable, err := json.Marshal(p)
	err = json.Unmarshal(temporaryVariable, &cast)
	return cast, result.Error
}

// IsQuotaCreationReached compare quota with number of project inside the organization
// Return true if the quota is reached
func IsQuotaCreationReached(ctx context.Context, orgaId uuid.UUID) (bool, error) {
	log := logger.GetLogger(ctx)
	limitQuota, err := quota.GetQuotaValue(quota.OrgaLimitProject, orgaId, quota.MapQuotaEntityType[quota.OrgaLimitProject])
	if err != nil {
		log.Err(err).Any("orgaId", orgaId).Msg("failed to get quota")
		return false, err
	}

	var count int64
	res := db.Client.Model(&model.Project{}).Where(&model.Project{OrgaId: orgaId}).Count(&count)
	if res.Error != nil {
		log.Err(err).Any("orgaId", orgaId).Msg("failed to count projects")
		return false, err
	}

	limit, err := strconv.ParseInt(limitQuota.Value, 10, 64)
	if err != nil {
		log.Err(err).Any("limitQuota", limitQuota).Msg("failed to parse quota value")
		return false, err
	}

	return count >= limit, nil
}

// FindByIdIncludingDeleted returns the project with the given id, soft-deleted or not, whatever
// its organization.
func FindByIdIncludingDeleted(ctx context.Context, projectId uuid.UUID) (model.Project, error) {
	var p model.Project
	err := db.Client.WithContext(ctx).Unscoped().Where("id = ?", projectId).First(&p).Error
	return p, err
}

// CreateProjectWithID inserts a new project, keeping the id set by the caller.
//
// DO NOT USE OUTSIDE OF PROJECT INITIALIZATION - data.InitializeProjectWithID
func CreateProjectWithID(ctx context.Context, projectId, orgaId uuid.UUID, name string) (model.Project, error) {
	newProject := model.Project{
		Model:  model.Model{ID: projectId},
		Name:   name,
		OrgaId: orgaId,
	}
	err := db.Client.WithContext(ctx).Create(&newProject).Error
	return newProject, err
}

// RestoreProject revives a soft-deleted project of the given organization with a new name. It
// returns gorm.ErrRecordNotFound when no soft-deleted project of this organization has this id.
//
// DO NOT USE OUTSIDE OF PROJECT INITIALIZATION - data.InitializeProjectWithID
func RestoreProject(ctx context.Context, projectId, orgaId uuid.UUID, name string) (model.Project, error) {
	result := db.Client.WithContext(ctx).Unscoped().Model(&model.Project{}).
		Where("id = ? AND orga_id = ? AND deleted_at IS NOT NULL", projectId, orgaId).
		Updates(map[string]any{"deleted_at": nil, "name": name})
	if result.Error != nil {
		return model.Project{}, result.Error
	}
	if result.RowsAffected == 0 {
		return model.Project{}, gorm.ErrRecordNotFound
	}
	return FindByIdIncludingDeleted(ctx, projectId)
}
