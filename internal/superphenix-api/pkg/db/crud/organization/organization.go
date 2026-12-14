package organization

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	httpModel "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/publicHttp/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/group"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/quota"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func Save(orga model.Organization) (model.Organization, error) {
	result := db.Client.Save(&orga)
	return orga, result.Error
}

// Delete deletes the organization with its projects and user roles. Its quotas (organization,
// project and AZ quotas) and the deactivations of its projects are removed in the same
// transaction; the ResourceQuotas in the AZs are left to the garbage collector.
func Delete(id string) error {
	orgaUuid, _ := uuid.Parse(id)
	err := db.Client.Transaction(func(tx *gorm.DB) error {
		if err := quota.DeleteForOrganization(tx, orgaUuid); err != nil && !errors.Is(err, quota.ErrOrganizationNotFound) {
			return err
		}
		allProjectIds := tx.Session(&gorm.Session{NewDB: true}).Unscoped().Model(&model.Project{}).Select("id").Where("orga_id = ?", orgaUuid)
		if err := tx.Where("project_id IN (?)", allProjectIds).Delete(&model.ProjectDeactivation{}).Error; err != nil {
			return err
		}
		return tx.Select("Projects", "UserRoles").Delete(&model.Organization{
			Model: model.Model{
				ID: orgaUuid,
			},
		}).Error
	})
	if err != nil {
		return err
	}
	return group.DeleteAllByOrgaId(id)
}

// SetPredefinedCatalogVersion is written once every predefined group of the organization has been
// reconciled.
func SetPredefinedCatalogVersion(orgaId uuid.UUID, version int) error {
	return db.Client.Model(&model.Organization{}).
		Where("id = ?", orgaId).
		Update("predefined_catalog_version", version).Error
}

// FindStaleForPredefinedCatalog returns the organizations behind the given catalog version, or
// every organization when all is set.
func FindStaleForPredefinedCatalog(version int, all bool) ([]model.Organization, error) {
	var list []model.Organization
	query := db.Client.Model(&model.Organization{})
	if !all {
		query = query.Where("predefined_catalog_version < ?", version)
	}
	result := query.Find(&list)
	return list, result.Error
}

func FindById(orgaId string) (model.Organization, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	return crud.Find[model.Organization, model.Organization](model.Organization{
		Model: model.Model{
			ID: orgaUuid,
		},
	})
}

func FindAPIOrgaById(orgaId string) (httpModel.APIOrganization, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	return crud.Find[model.Organization, httpModel.APIOrganization](model.Organization{
		Model: model.Model{
			ID: orgaUuid,
		},
	})
}

func FindCompleteOrgById(orgaId string) (httpModel.APIOrganization, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	org, err := crud.Find[model.Organization, model.Organization](model.Organization{
		Model: model.Model{
			ID: orgaUuid,
		},
	}, "Users", "UserRoles", "Projects", "Projects.Deactivations")

	if err != nil {
		return httpModel.APIOrganization{}, err
	}

	return castToAPIOrganization(org)
}

func CountOrgaByUser(userUuid uuid.UUID) (int64, error) {
	var count int64
	res := db.Client.Model(&model.Organization{}).Where(&model.Organization{OwnerId: userUuid}).Count(&count)
	return count, res.Error
}

func IsOwner(orgaId, userId string) (bool, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	userUuid, _ := uuid.Parse(userId)

	org := model.Organization{
		Model:   model.Model{ID: orgaUuid},
		OwnerId: userUuid,
	}

	var count int64
	res := db.Client.Model(&org).Where(&org).Count(&count)
	return count > 0, res.Error
}

func FindWithUsers(orgaId string) (httpModel.APIOrganization, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	org, err := crud.Find[model.Organization, model.Organization](model.Organization{
		Model: model.Model{
			ID: orgaUuid,
		},
	}, "Users", "UserRoles")

	if err != nil {
		return httpModel.APIOrganization{}, err
	}

	return castToAPIOrganization(org)
}

func FindWithProjects(orgaId string) (httpModel.APIOrganization, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	return crud.Find[model.Organization, httpModel.APIOrganization](model.Organization{
		Model: model.Model{
			ID: orgaUuid,
		},
	}, "Projects")
}

func InviteUserToOrg(ctx context.Context, orgaId, userToInvite string, groups []uuid.UUID) ([]model.UserOrganization, error) {
	log := logger.GetLogger(ctx)

	userUuid, _ := uuid.Parse(userToInvite)
	orgaUuid, _ := uuid.Parse(orgaId)

	userOrgList := make([]model.UserOrganization, 0)
	for _, groupUuid := range groups {
		userOrg := model.UserOrganization{
			UserId:         userUuid,
			OrganizationId: orgaUuid,
			GroupId:        groupUuid,
		}

		userOrgList = append(userOrgList, userOrg)
	}

	result := db.Client.Where(model.UserOrganization{
		UserId:         userUuid,
		OrganizationId: orgaUuid,
	}).Delete(model.UserOrganization{})

	if result.Error != nil {
		log.Err(result.Error).Msg("failed to remove previous groups")
		return []model.UserOrganization{}, result.Error
	}

	result = db.Client.Save(&userOrgList)

	if result.Error != nil {
		log.Err(result.Error).Msg("failed to update groups")
		return []model.UserOrganization{}, result.Error
	}
	return userOrgList, nil
}

func RemoveUserFromOrg(ctx context.Context, orgaId, userToRemove string) error {
	log := logger.GetLogger(ctx)

	userUuid, _ := uuid.Parse(userToRemove)
	orgaUuid, _ := uuid.Parse(orgaId)

	result := db.Client.Where(model.UserOrganization{
		UserId:         userUuid,
		OrganizationId: orgaUuid,
	}).Delete(model.UserOrganization{})

	if result.Error != nil {
		log.Err(result.Error).Msg("failed to delete")
		return result.Error
	}

	return nil
}

// IsQuotaCreationReached compare quota with number of owned organization
// Return if the quota is reached
func IsQuotaCreationReached(ctx context.Context, userUuid uuid.UUID) (bool, error) {
	log := logger.GetLogger(ctx)
	userQuota, err := quota.GetQuotaValue(quota.UserLimitOrganization, userUuid, quota.MapQuotaEntityType[quota.UserLimitOrganization])
	if err != nil {
		log.Err(err).Any("userId", userUuid).Msg("failed to get quota")
		return false, err
	}

	count, err := CountOrgaByUser(userUuid)
	if err != nil {
		log.Err(err).Any("userId", userUuid).Msg("failed to count organization")
		return false, err
	}

	orgaLimit, err := strconv.ParseInt(userQuota.Value, 10, 64)
	if err != nil {
		log.Err(err).Any("userQuota", userQuota).Msg("failed to parse quota value")
		return false, err
	}

	return count >= orgaLimit, nil
}

func castToAPIOrganization(org model.Organization) (httpModel.APIOrganization, error) {
	var cast httpModel.APIOrganization
	temporaryVariable, err := json.Marshal(org)
	err = json.Unmarshal(temporaryVariable, &cast)

	if err == nil {
		cast.Users = convertUserAndRoleToUserRole(org.Users, org.UserRoles)
	}
	return cast, err
}

func convertUserAndRoleToUserRole(users []*model.User, roles []*model.UserOrganization) []*httpModel.APIUserGroup {
	var result []*httpModel.APIUserGroup
	// As we have one line by role for each user, we potentially have duplicated users
	// We want to remove them
	seen := make(map[uuid.UUID]bool, len(users))
	for _, user := range users {
		if !seen[user.ID] {
			groups := make([]uuid.UUID, 0)

			for _, role := range roles {
				if user.ID == role.UserId {
					groups = append(groups, role.GroupId)
				}
			}

			result = append(result, &httpModel.APIUserGroup{
				User: &httpModel.APIUserReduce{
					APIModel:   httpModel.APIModel{ID: user.ID},
					Firstname:  user.Firstname,
					Lastname:   user.Lastname,
					Email:      user.Email,
					InviteCode: user.InviteCode,
				},
				Groups: groups,
			})
			seen[user.ID] = true
		}
	}
	return result
}

// SetAuditRetentionDays stores the audit log retention override. Nil goes back to the default.
func SetAuditRetentionDays(orgaId uuid.UUID, days *int) error {
	return db.Client.Model(&model.Organization{}).
		Where("id = ?", orgaId).
		Update("audit_retention_days", days).Error
}

// FindAllWithAuditRetention returns the organizations holding a retention override, deleted
// ones included.
func FindAllWithAuditRetention(ctx context.Context) ([]model.Organization, error) {
	var list []model.Organization
	result := db.Client.WithContext(ctx).Unscoped().Model(&model.Organization{}).
		Where("audit_retention_days IS NOT NULL").
		Find(&list)
	return list, result.Error
}

// FindByIdIncludingDeleted returns the organization with the given id, soft-deleted or not. The
// query is explicit on purpose: GORM struct conditions drop zero-value fields.
func FindByIdIncludingDeleted(ctx context.Context, id uuid.UUID) (model.Organization, error) {
	var orga model.Organization
	err := db.Client.WithContext(ctx).Unscoped().Where("id = ?", id).First(&orga).Error
	return orga, err
}

// Create inserts a new organization, keeping the id set by the caller.
func Create(ctx context.Context, orga model.Organization) (model.Organization, error) {
	err := db.Client.WithContext(ctx).Create(&orga).Error
	return orga, err
}

// Restore revives a soft-deleted organization with a new name and owner. Its other fields (such
// as the contacts) are kept; the predefined catalog version is reset as its groups are recreated.
// It returns gorm.ErrRecordNotFound when no soft-deleted organization has this id.
func Restore(ctx context.Context, orga model.Organization) (model.Organization, error) {
	result := db.Client.WithContext(ctx).Unscoped().Model(&model.Organization{}).
		Where("id = ? AND deleted_at IS NOT NULL", orga.ID).
		Updates(map[string]any{
			"deleted_at":                 nil,
			"name":                       orga.Name,
			"owner_id":                   orga.OwnerId,
			"predefined_catalog_version": 0,
		})
	if result.Error != nil {
		return model.Organization{}, result.Error
	}
	if result.RowsAffected == 0 {
		return model.Organization{}, gorm.ErrRecordNotFound
	}
	return FindByIdIncludingDeleted(ctx, orga.ID)
}
