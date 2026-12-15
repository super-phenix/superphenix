package organization

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/router"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

func setupMockDB(t *testing.T) sqlmock.Sqlmock {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	gormDB, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)

	oldClient := db.Client
	db.Client = gormDB
	t.Cleanup(func() {
		assert.NoError(t, mock.ExpectationsWereMet())
		db.Client = oldClient
		_ = sqlDB.Close()
	})
	return mock
}

func newRouter() chi.Router {
	svc := New(&config.Global)
	r := chi.NewRouter()
	r.Get("/organization/{orgaId}", svc.GetOrganization)
	r.Get("/organization/{orgaId}/project/{projectId}", svc.GetProject)
	return r
}

func serve(method, target string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	newRouter().ServeHTTP(rr, httptest.NewRequest(method, target, nil))
	return rr
}

func TestModuleRequiresAdminSecret(t *testing.T) {
	cfg := &config.Config{}
	cfg.AdminHTTP.AuthSecret = "s3cret"
	reg := router.New()
	reg.Register(Module(cfg, New(cfg)))
	root := chi.NewRouter()
	reg.Build(root)

	for _, target := range []string{
		"/admin/organization/" + uuid.NewString(),
		"/admin/organization/" + uuid.NewString() + "/project/" + uuid.NewString(),
		"/admin/ping",
	} {
		rr := httptest.NewRecorder()
		root.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, target, nil))
		assert.Equal(t, http.StatusUnauthorized, rr.Code, target)
	}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/ping", nil)
	req.Header.Set(adminclient.SecretHeader, "s3cret")
	root.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusNoContent, rr.Code)
}

func TestInvalidIDs(t *testing.T) {
	setupMockDB(t) // no query expected
	valid := uuid.NewString()
	for _, tc := range []struct{ method, target string }{
		{http.MethodGet, "/organization/not-a-uuid"},
		{http.MethodGet, "/organization/" + uuid.Nil.String()},
		{http.MethodGet, "/organization/" + valid + "/project/" + uuid.Nil.String()},
		{http.MethodGet, "/organization/" + uuid.Nil.String() + "/project/" + valid},
	} {
		assert.Equal(t, http.StatusBadRequest, serve(tc.method, tc.target).Code, tc.method+" "+tc.target)
	}
}

func TestGetOrganization(t *testing.T) {
	orgID, ownerID := uuid.New(), uuid.New()

	t.Run("found", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "organizations"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "owner_id"}).AddRow(orgID, "Acme", ownerID))

		rr := serve(http.MethodGet, "/organization/"+orgID.String())
		require.Equal(t, http.StatusOK, rr.Code)
		var got adminclient.Organization
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		assert.Equal(t, adminclient.Organization{ID: orgID.String(), Name: "Acme", OwnerID: ownerID.String()}, got)
	})

	t.Run("not found", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "organizations"`)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		assert.Equal(t, http.StatusNotFound, serve(http.MethodGet, "/organization/"+orgID.String()).Code)
	})
}

func TestGetProject(t *testing.T) {
	orgID, projectID := uuid.New(), uuid.New()
	target := "/organization/" + orgID.String() + "/project/" + projectID.String()

	t.Run("found", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "projects" WHERE (id = $1 AND orga_id = $2)`)).
			WithArgs(projectID, orgID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "orga_id", "name"}).AddRow(projectID, orgID, "web"))

		rr := serve(http.MethodGet, target)
		require.Equal(t, http.StatusOK, rr.Code)
		var got adminclient.Project
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		assert.Equal(t, adminclient.Project{ID: projectID.String(), OrganizationID: orgID.String(), Name: "web"}, got)
	})

	t.Run("not in organization", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "projects"`)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		assert.Equal(t, http.StatusNotFound, serve(http.MethodGet, target).Code)
	})
}
