package provider

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestProvisionUser(t *testing.T) {
	userId := uuid.New()
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	errDB := errors.New("db down")
	firstname, lastname := "Ada", "Lovelace"
	user := model.User{ProviderId: "kratos-1", Email: "ada@example.com", Firstname: &firstname, Lastname: &lastname, IsActive: true}
	userCols := []string{"id", "created_at", "updated_at", "deleted_at", "firstname", "lastname", "email", "provider",
		"provider_id", "invite_code", "invite_code_regenerated_at", "is_active"}
	tests := []struct {
		name    string
		mock    func(sqlmock.Sqlmock)
		wantId  uuid.UUID
		wantErr bool
	}{
		{
			name: "existing user is refreshed from the identity",
			mock: func(m sqlmock.Sqlmock) {
				m.MatchExpectationsInOrder(false)
				m.ExpectQuery(`SELECT \* FROM "users" WHERE \("users"."provider" = \$1 AND "users"."provider_id" = \$2\)`).
					WillReturnRows(sqlmock.NewRows(userCols).
						AddRow(userId, now, now, nil, "Old", "Name", "old@example.com", "Kratos", "kratos-1", uuid.New(), nil, true))
				m.ExpectQuery(`FROM "organizations"`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
				m.ExpectQuery(`FROM "user_organizations"`).WillReturnRows(sqlmock.NewRows([]string{"user_id"}))
				m.ExpectBegin()
				m.ExpectExec(`UPDATE "users" SET .*"firstname"=\$\d+,"lastname"=\$\d+,"email"=\$\d+`).
					WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), firstname, lastname, user.Email,
						sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
					WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			},
			wantId: userId,
		},
		{
			name: "database error",
			mock: func(m sqlmock.Sqlmock) {
				m.ExpectQuery(`SELECT \* FROM "users"`).WillReturnError(errDB)
			},
			wantId:  uuid.Nil,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sqlDB, mock, err := sqlmock.New()
			require.NoError(t, err)
			gormDB, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
			require.NoError(t, err)
			oldClient := db.Client
			db.Client = gormDB
			t.Cleanup(func() {
				db.Client = oldClient
				_ = sqlDB.Close()
			})

			tt.mock(mock)
			got, err := ProvisionUser(context.Background(), user)
			if tt.wantErr {
				require.ErrorIs(t, err, errDB)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantId, got)
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
