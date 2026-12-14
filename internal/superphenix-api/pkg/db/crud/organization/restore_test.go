package organization

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
)

func TestRestore(t *testing.T) {
	const update = `UPDATE "organizations" SET "deleted_at"=$1,"name"=$2,"owner_id"=$3,"predefined_catalog_version"=$4,"updated_at"=$5 WHERE id = $6 AND deleted_at IS NOT NULL`
	orgaID, ownerID := uuid.New(), uuid.New()
	orga := model.Organization{Model: model.Model{ID: orgaID}, Name: "acme", OwnerId: ownerID}

	t.Run("restores the deleted organization", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(update)).
			WithArgs(nil, "acme", ownerID, 0, sqlmock.AnyArg(), orgaID).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "organizations" WHERE id = $1`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "owner_id"}).AddRow(orgaID, "acme", ownerID))

		got, err := Restore(context.Background(), orga)
		require.NoError(t, err)
		assert.Equal(t, ownerID, got.OwnerId)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("not deleted", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(update)).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		_, err := Restore(context.Background(), orga)
		assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
