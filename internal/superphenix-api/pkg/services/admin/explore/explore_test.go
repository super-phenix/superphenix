package explore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/authentication/jwt"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/router"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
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

// Every route is served by the admin API for the admin secret only, and the refused requests read nothing.
func TestRoutesNeedTheAdminSecret(t *testing.T) {
	const secret = "s3cret"
	access, err := jwt.CreateAccessToken(time.Hour, "kratos-id")
	require.NoError(t, err)
	tests := []struct {
		name          string
		configured    string
		secret        string
		authorization string
		wantStatus    int // of the routes with an ID, sent malformed
	}{
		{name: "right secret", configured: secret, secret: secret, wantStatus: http.StatusBadRequest},
		{name: "wrong secret", configured: secret, secret: "nope", wantStatus: http.StatusUnauthorized},
		{name: "no secret", configured: secret, wantStatus: http.StatusUnauthorized},
		{name: "access token", configured: secret, authorization: "Bearer " + access, wantStatus: http.StatusUnauthorized},
		{name: "secret as a token", configured: secret, authorization: "Bearer " + secret, wantStatus: http.StatusUnauthorized},
		{name: "no secret configured", secret: secret, wantStatus: http.StatusUnauthorized},
		{name: "none configured, none sent", wantStatus: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		cfg := &config.Config{}
		cfg.AdminHTTP.AuthSecret = tt.configured
		reg := router.New()
		ProvideService(cfg, reg)
		root := chi.NewRouter()
		reg.Build(root)
		require.Len(t, reg.Declared(), 6)
		for _, info := range reg.Declared() {
			if tt.wantStatus == http.StatusBadRequest && !strings.Contains(info.Pattern, "{") {
				continue // a list reads the database
			}
			t.Run(tt.name+" "+info.Method+" "+info.Pattern, func(t *testing.T) {
				setupMockDB(t)
				r := httptest.NewRequest(info.Method, info.Pattern, nil)
				r.Header.Set("Secret", tt.secret)
				r.Header.Set("Authorization", tt.authorization)
				rec := httptest.NewRecorder()
				root.ServeHTTP(rec, r)
				assert.Equal(t, tt.wantStatus, rec.Code)
			})
		}
	}
}

// The routes only read, and say so.
func TestRoutesAreReadOnly(t *testing.T) {
	for _, info := range Routes(New()) {
		t.Run(info.Method+" "+info.Pattern, func(t *testing.T) {
			assert.Equal(t, http.MethodGet, info.Method)
			require.NotNil(t, info.Audit)
			assert.True(t, info.Audit.Skip)
		})
	}
}

// A malformed ID is refused before any database access.
func TestDetailsRejectMalformedID(t *testing.T) {
	tests := []struct {
		name    string
		param   string
		handler http.HandlerFunc
	}{
		{name: "organization", param: paramOrganization, handler: New().GetOrganization},
		{name: "project", param: paramProject, handler: New().GetProject},
		{name: "resource", param: paramResource, handler: New().GetResource},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add(tt.param, "1; DROP TABLE users")
			r := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(context.WithValue(context.Background(), chi.RouteCtxKey, rctx))
			rec := httptest.NewRecorder()
			tt.handler(rec, r)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}

func TestToOrganization(t *testing.T) {
	owner := &model.User{Model: model.Model{ID: uuid.MustParse("00000000-0000-0000-0000-000000000001")}, Email: "owner@example.com"}
	ada := &model.User{Model: model.Model{ID: uuid.MustParse("00000000-0000-0000-0000-00000000000a")}, Email: "ada@example.com"}
	bob := &model.User{Model: model.Model{ID: uuid.MustParse("00000000-0000-0000-0000-00000000000b")}, Email: "bob@example.com"}
	billing := "billing@example.com"
	tests := []struct {
		name        string
		org         model.Organization
		want        Organization
		wantMembers []Member
	}{
		{
			name:        "owner gone, no guest",
			org:         model.Organization{OwnerId: owner.ID},
			want:        Organization{OwnerID: owner.ID, Members: 1, MemberIDs: []uuid.UUID{}},
			wantMembers: []Member{},
		},
		{
			name: "guests once per group, owner also in user_organizations",
			org: model.Organization{OwnerId: owner.ID, Owner: owner, Users: []*model.User{bob, owner, ada, bob},
				Projects: []*model.Project{{}, {}}, BillingContact: &billing},
			want: Organization{OwnerID: owner.ID, OwnerEmail: owner.Email, Members: 3, MemberIDs: []uuid.UUID{ada.ID, bob.ID},
				Projects: 2, Contacts: Contacts{Billing: &billing}},
			wantMembers: []Member{{UserID: owner.ID, Email: owner.Email, Role: roleOwner},
				{UserID: bob.ID, Email: bob.Email, Role: roleGuest}, {UserID: ada.ID, Email: ada.Email, Role: roleGuest}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, toOrganization(tt.org))
			assert.Equal(t, tt.wantMembers, toMembers(tt.org))
		})
	}
}

func TestToProject(t *testing.T) {
	orgaId := uuid.New()
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		project model.Project
		want    Project
	}{
		{
			name:    "active, organization gone",
			project: model.Project{Name: "default", OrgaId: orgaId},
			want:    Project{Name: "default", OrganizationID: orgaId, Active: true, Deactivations: []Deactivation{}, Resources: 4},
		},
		{
			name: "deactivated",
			project: model.Project{OrgaId: orgaId, Organization: &model.Organization{Name: "Acme"},
				Deactivations: []model.ProjectDeactivation{{Reason: "quota", Message: "over", CreatedAt: at}}},
			want: Project{OrganizationID: orgaId, OrganizationName: "Acme", Resources: 4,
				Deactivations: []Deactivation{{Reason: "quota", Message: "over", CreatedAt: at}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, toProject(tt.project, 4))
		})
	}
}

func TestToResource(t *testing.T) {
	projectId, orgaId := uuid.New(), uuid.New()
	tests := []struct {
		name    string
		product model.Product
		want    Resource
	}{
		{
			name:    "project gone",
			product: model.Product{ProductName: "vm", ProjectId: projectId},
			want:    Resource{Name: "vm", ProjectID: projectId},
		},
		{
			name: "organization gone",
			product: model.Product{ProductName: "vm", ProductTypeId: "instance", CodeAZ: "az1", ProjectId: projectId,
				Project: model.Project{Model: model.Model{ID: projectId}, Name: "default", OrgaId: orgaId}},
			want: Resource{Name: "vm", Type: "instance", AZ: "az1", ProjectID: projectId, ProjectName: "default", OrganizationID: &orgaId},
		},
		{
			name: "in a project",
			product: model.Product{ProductName: "vm", ProjectId: projectId, Project: model.Project{Model: model.Model{ID: projectId},
				Name: "default", OrgaId: orgaId, Organization: &model.Organization{Name: "Acme"}}},
			want: Resource{Name: "vm", ProjectID: projectId, ProjectName: "default", OrganizationID: &orgaId, OrganizationName: "Acme"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, toResource(tt.product))
		})
	}
}
