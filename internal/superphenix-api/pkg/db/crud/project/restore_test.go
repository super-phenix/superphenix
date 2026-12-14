package project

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
)

func TestRestoreProject(t *testing.T) {
	const update = `UPDATE "projects" SET "deleted_at"=$1,"name"=$2,"updated_at"=$3 WHERE id = $4 AND orga_id = $5 AND deleted_at IS NOT NULL`
	projectID, orgaID := uuid.New(), uuid.New()

	t.Run("restores the deleted project", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(update)).
			WithArgs(nil, "web", sqlmock.AnyArg(), projectID, orgaID).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "projects" WHERE id = $1`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "orga_id", "name"}).AddRow(projectID, orgaID, "web"))

		p, err := RestoreProject(context.Background(), projectID, orgaID, "web")
		require.NoError(t, err)
		assert.Equal(t, "web", p.Name)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("no deleted project in this organization", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(update)).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		_, err := RestoreProject(context.Background(), projectID, orgaID, "web")
		assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestCreateProjectWithIDKeepsTheID(t *testing.T) {
	projectID, orgaID := uuid.New(), uuid.New()
	mock := setupMockDB(t)
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "projects"`)).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), nil, "web", orgaID, projectID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(projectID))
	mock.ExpectCommit()

	p, err := CreateProjectWithID(context.Background(), projectID, orgaID, "web")
	require.NoError(t, err)
	assert.Equal(t, projectID, p.ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}
