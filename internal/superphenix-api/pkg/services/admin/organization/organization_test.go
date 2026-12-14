package organization

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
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
	r.Put("/organization/{orgaId}", svc.CreateOrganization)
	r.Get("/organization/{orgaId}/project/{projectId}", svc.GetProject)
	r.Put("/organization/{orgaId}/project/{projectId}", svc.CreateProject)
	r.Get("/user", svc.FindUser)
	return r
}

func serve(method, target, body string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	newRouter().ServeHTTP(rr, httptest.NewRequest(method, target, strings.NewReader(body)))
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
		"/admin/user?email=a@b.c",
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
		{http.MethodPut, "/organization/" + uuid.Nil.String()},
		{http.MethodGet, "/organization/" + valid + "/project/" + uuid.Nil.String()},
		{http.MethodPut, "/organization/" + uuid.Nil.String() + "/project/" + valid},
	} {
		assert.Equal(t, http.StatusBadRequest, serve(tc.method, tc.target, `{"name":"x"}`).Code, tc.method+" "+tc.target)
	}
}

func TestGetOrganization(t *testing.T) {
	orgID, ownerID := uuid.New(), uuid.New()

	t.Run("found", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "organizations"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "owner_id"}).AddRow(orgID, "Acme", ownerID))

		rr := serve(http.MethodGet, "/organization/"+orgID.String(), "")
		require.Equal(t, http.StatusOK, rr.Code)
		var got adminclient.Organization
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		assert.Equal(t, adminclient.Organization{ID: orgID.String(), Name: "Acme", OwnerID: ownerID.String()}, got)
	})

	t.Run("not found", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "organizations"`)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		assert.Equal(t, http.StatusNotFound, serve(http.MethodGet, "/organization/"+orgID.String(), "").Code)
	})
}

func TestCreateOrganization(t *testing.T) {
	orgID, ownerID := uuid.New(), uuid.New()
	target := "/organization/" + orgID.String()
	body := `{"name":"acme","ownerId":"` + ownerID.String() + `"}`

	expectOwner := func(mock sqlmock.Sqlmock, count int) {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "users" WHERE id = $1`)).
			WithArgs(ownerID).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
	}

	t.Run("missing name", func(t *testing.T) {
		setupMockDB(t)
		assert.Equal(t, http.StatusBadRequest, serve(http.MethodPut, target, `{"ownerId":"`+ownerID.String()+`"}`).Code)
	})

	t.Run("name too long", func(t *testing.T) {
		setupMockDB(t)
		long := strings.Repeat("a", 64)
		assert.Equal(t, http.StatusBadRequest, serve(http.MethodPut, target, `{"name":"`+long+`","ownerId":"`+ownerID.String()+`"}`).Code)
	})

	t.Run("missing owner", func(t *testing.T) {
		setupMockDB(t)
		assert.Equal(t, http.StatusBadRequest, serve(http.MethodPut, target, `{"name":"acme"}`).Code)
	})

	t.Run("invalid owner", func(t *testing.T) {
		setupMockDB(t)
		assert.Equal(t, http.StatusBadRequest, serve(http.MethodPut, target, `{"name":"acme","ownerId":"jane"}`).Code)
		assert.Equal(t, http.StatusBadRequest, serve(http.MethodPut, target, `{"name":"acme","ownerId":"`+uuid.Nil.String()+`"}`).Code)
	})

	t.Run("unknown owner", func(t *testing.T) {
		mock := setupMockDB(t)
		expectOwner(mock, 0)
		assert.Equal(t, http.StatusUnprocessableEntity, serve(http.MethodPut, target, body).Code)
	})

	t.Run("already exists", func(t *testing.T) {
		mock := setupMockDB(t)
		expectOwner(mock, 1)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "organizations" WHERE id = $1`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "deleted_at"}).AddRow(orgID, "acme", nil))
		assert.Equal(t, http.StatusConflict, serve(http.MethodPut, target, body).Code)
	})

	t.Run("created concurrently", func(t *testing.T) {
		mock := setupMockDB(t)
		expectOwner(mock, 1)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "organizations" WHERE id = $1`)).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectBegin()
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "organizations"`)).
			WillReturnError(&pgconn.PgError{Code: "23505"})
		mock.ExpectRollback()
		assert.Equal(t, http.StatusConflict, serve(http.MethodPut, target, body).Code)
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

		rr := serve(http.MethodGet, target, "")
		require.Equal(t, http.StatusOK, rr.Code)
		var got adminclient.Project
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		assert.Equal(t, adminclient.Project{ID: projectID.String(), OrganizationID: orgID.String(), Name: "web"}, got)
	})

	t.Run("not in organization", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "projects"`)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		assert.Equal(t, http.StatusNotFound, serve(http.MethodGet, target, "").Code)
	})
}

func TestCreateProject(t *testing.T) {
	orgID, otherOrgID, projectID := uuid.New(), uuid.New(), uuid.New()
	target := "/organization/" + orgID.String() + "/project/" + projectID.String()

	expectOrga := func(mock sqlmock.Sqlmock, found bool) {
		rows := sqlmock.NewRows([]string{"id"})
		if found {
			rows.AddRow(orgID)
		}
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "organizations"`)).WillReturnRows(rows)
	}
	expectProject := func(mock sqlmock.Sqlmock, orga uuid.UUID, deleted bool) {
		var deletedAt any
		if deleted {
			deletedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "projects" WHERE id = $1`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "orga_id", "deleted_at"}).AddRow(projectID, orga, deletedAt))
	}

	t.Run("missing name", func(t *testing.T) {
		setupMockDB(t)
		assert.Equal(t, http.StatusBadRequest, serve(http.MethodPut, target, `{}`).Code)
	})

	t.Run("unknown organization", func(t *testing.T) {
		mock := setupMockDB(t)
		expectOrga(mock, false)
		assert.Equal(t, http.StatusNotFound, serve(http.MethodPut, target, `{"name":"web"}`).Code)
	})

	t.Run("exists in this organization", func(t *testing.T) {
		mock := setupMockDB(t)
		expectOrga(mock, true)
		expectProject(mock, orgID, false)
		assert.Equal(t, http.StatusConflict, serve(http.MethodPut, target, `{"name":"web"}`).Code)
	})

	t.Run("exists in another organization", func(t *testing.T) {
		mock := setupMockDB(t)
		expectOrga(mock, true)
		expectProject(mock, otherOrgID, false)
		assert.Equal(t, http.StatusConflict, serve(http.MethodPut, target, `{"name":"web"}`).Code)
	})

	t.Run("deleted from another organization", func(t *testing.T) {
		mock := setupMockDB(t)
		expectOrga(mock, true)
		expectProject(mock, otherOrgID, true)
		assert.Equal(t, http.StatusConflict, serve(http.MethodPut, target, `{"name":"web"}`).Code)
	})
}

func TestFindUser(t *testing.T) {
	userID := uuid.New()
	expectUsers := func(mock sqlmock.Sqlmock, ids ...uuid.UUID) {
		rows := sqlmock.NewRows([]string{"id", "email"})
		for _, id := range ids {
			rows.AddRow(id, "Jane@Example.com")
		}
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "users" WHERE LOWER(email) = LOWER($1)`)).
			WithArgs("jane@example.com").WillReturnRows(rows)
	}

	t.Run("missing email", func(t *testing.T) {
		setupMockDB(t)
		assert.Equal(t, http.StatusBadRequest, serve(http.MethodGet, "/user", "").Code)
	})

	t.Run("found", func(t *testing.T) {
		mock := setupMockDB(t)
		expectUsers(mock, userID)
		rr := serve(http.MethodGet, "/user?email=jane@example.com", "")
		require.Equal(t, http.StatusOK, rr.Code)
		var got adminclient.User
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		assert.Equal(t, adminclient.User{ID: userID.String(), Email: "Jane@Example.com"}, got)
	})

	t.Run("not found", func(t *testing.T) {
		mock := setupMockDB(t)
		expectUsers(mock)
		assert.Equal(t, http.StatusNotFound, serve(http.MethodGet, "/user?email=jane@example.com", "").Code)
	})

	t.Run("ambiguous", func(t *testing.T) {
		mock := setupMockDB(t)
		expectUsers(mock, userID, uuid.New())
		assert.Equal(t, http.StatusConflict, serve(http.MethodGet, "/user?email=jane@example.com", "").Code)
	})
}
