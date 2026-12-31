package group

import (
	"context"
	"encoding/json"
	"strconv"

	httpModel "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/publicHttp/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/quota"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	v1 "github.com/super-phenix/superphenix/pkg/permify-wrapper/pkg/base/v1"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func Save(group model.Group) (model.Group, error) {
	result := db.Client.Save(&group)
	return group, result.Error
}

func DeleteById(groupId uuid.UUID) error {
	result := db.Client.Delete(&model.Group{}, groupId)
	return result.Error
}

func DeleteAllByOrgaId(orgaId string) error {
	orgaUuid, _ := uuid.Parse(orgaId)
	result := db.Client.Where("orga_id = ?", orgaUuid).Delete(&model.Group{})
	return result.Error
}

func FindAllByOrgaId(orgaId string) ([]httpModel.APIGroup, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	return crud.FindAll[model.Group, httpModel.APIGroup](model.Group{
		OrgaId: orgaUuid,
	})
}

// FindByPredefinedKey returns the group holding the given catalog key in the organization. A
// partial unique index guarantees the pair is unique.
func FindByPredefinedKey(orgaId uuid.UUID, key string) (model.Group, error) {
	var group model.Group
	result := db.Client.Where("orga_id = ? AND predefined_key = ?", orgaId, key).First(&group)
	return group, result.Error
}

func FindOwnerGroup(orgId string) (model.Group, error) {
	orgUuid, _ := uuid.Parse(orgId)

	return FindByPredefinedKey(orgUuid, v1.PredefinedGroupOwner)
}

func FindAllByOrgaIdExceptOwner(orgaId string) ([]httpModel.APIGroup, error) {
	orgaUuid, _ := uuid.Parse(orgaId)

	modelGroup := model.Group{
		OrgaId: orgaUuid,
	}

	query := db.Client.Model(&modelGroup).Where(&modelGroup).
		Where("predefined_key IS NULL OR predefined_key <> ?", v1.PredefinedGroupOwner)

	var list []model.Group
	result := query.Find(&list)

	cast := make([]httpModel.APIGroup, 0)
	if result.RowsAffected == 0 {
		return cast, result.Error
	}

	temporaryVariable, err := json.Marshal(list)
	err = json.Unmarshal(temporaryVariable, &cast)
	return cast, err
}

func FindAllByOrgaIdAndAllProjects(orgaId string) ([]model.Group, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	return crud.FindAll[model.Group, model.Group](model.Group{
		OrgaId:      orgaUuid,
		AllProjects: true,
	})
}

func FindById(groupId string) (model.Group, error) {
	groupUuid, _ := uuid.Parse(groupId)
	return crud.Find[model.Group, model.Group](model.Group{
		Model: model.Model{
			ID: groupUuid,
		},
	})
}

// FindByIdAndOrgaId returns the group only when it belongs to the given organization. GORM drops
// zero values from the condition, so an invalid id would widen the lookup.
func FindByIdAndOrgaId(groupId, orgaId string) (httpModel.APIGroup, error) {
	groupUuid, err := uuid.Parse(groupId)
	if err != nil || groupUuid == uuid.Nil {
		return httpModel.APIGroup{}, gorm.ErrRecordNotFound
	}
	orgaUuid, err := uuid.Parse(orgaId)
	if err != nil || orgaUuid == uuid.Nil {
		return httpModel.APIGroup{}, gorm.ErrRecordNotFound
	}
	return crud.Find[model.Group, httpModel.APIGroup](model.Group{
		Model: model.Model{
			ID: groupUuid,
		},
		OrgaId: orgaUuid,
	})
}

func FindAllByIdsAndOrgaId(groupIds []string, orgaId string) ([]httpModel.APIGroup, error) {
	orgaUuid, _ := uuid.Parse(orgaId)
	var list []httpModel.APIGroup
	res := db.Client.Model(&model.Group{}).Where(&model.Group{OrgaId: orgaUuid}).Find(&list, groupIds)
	return list, res.Error
}

func CountUserAssignedToGroup(groupId, orgaId string) (int64, error) {
	groupUuid, _ := uuid.Parse(groupId)
	orgaUuid, _ := uuid.Parse(orgaId)
	sample := model.UserOrganization{
		GroupId:        groupUuid,
		OrganizationId: orgaUuid,
	}

	var count int64
	res := db.Client.Model(&sample).Where(&sample).Count(&count)
	return count, res.Error
}

// IsQuotaCreationReached compare quota with number of project inside the organization
// Return true if the quota is reached
func IsQuotaCreationReached(ctx context.Context, orgaId uuid.UUID) (bool, error) {
	log := logger.GetLogger(ctx)
	limitQuota, err := quota.GetQuotaValue(quota.OrgaLimitIAMGroup, orgaId, quota.MapQuotaEntityType[quota.OrgaLimitIAMGroup])
	if err != nil {
		log.Err(err).Str("orgaId", orgaId.String()).Msg("failed to get quota")
		return false, err
	}

	// Only custom groups count, otherwise adding a predefined group would shrink the allowance.
	var count int64
	res := db.Client.Model(&model.Group{}).Where(&model.Group{OrgaId: orgaId}).
		Where("predefined_key IS NULL").Count(&count)
	if res.Error != nil {
		log.Err(err).Str("orgaId", orgaId.String()).Msg("failed to count projects")
		return false, err
	}

	limit, err := strconv.ParseInt(limitQuota.Value, 10, 64)
	if err != nil {
		log.Err(err).Any("limitQuota", limitQuota).Msg("failed to parse quota value")
		return false, err
	}

	return count >= limit, nil
}
