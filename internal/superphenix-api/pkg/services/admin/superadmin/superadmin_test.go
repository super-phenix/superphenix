package superadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// A module is served to super admins only, with an access token in the header, and not at all without super admins.
func TestModule(t *testing.T) {
	superAdmin, user := uuid.New(), uuid.New()
	access, err := jwt.CreateAccessToken(time.Hour, "kratos-id")
	require.NoError(t, err)
	refresh, err := jwt.NewRefreshToken(time.Hour, "kratos-id").SignedString(jwt.Secret)
	require.NoError(t, err)

	tests := []struct {
		name          string
		noSuperAdmins bool
		query         string
		header        string
		// signedIn is the user of a token that is accepted.
		signedIn   uuid.UUID
		wantStatus int
	}{
		{name: "super admin", header: "Bearer " + access, signedIn: superAdmin, wantStatus: http.StatusOK},
		{name: "not a super admin", header: "Bearer " + access, signedIn: user, wantStatus: http.StatusNotFound},
		{name: "no token", wantStatus: http.StatusUnauthorized},
		{name: "invalid token", header: "Bearer nope", wantStatus: http.StatusUnauthorized},
		{name: "refresh token", header: "Bearer " + refresh, wantStatus: http.StatusUnauthorized},
		{name: "API token", header: "api-token 0123456789", wantStatus: http.StatusUnauthorized},
		{name: "token in the URL", query: "?bearer=" + access, wantStatus: http.StatusUnauthorized},
		{name: "token in the URL and the header", query: "?bearer=" + access, header: "Bearer " + access, wantStatus: http.StatusUnauthorized},
		{name: "no super admins: no route", noSuperAdmins: true, header: "Bearer " + access, wantStatus: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldAdmins, oldClient := config.Global.SuperAdmins, db.Client
			t.Cleanup(func() { config.Global.SuperAdmins, db.Client = oldAdmins, oldClient })
			config.Global.SuperAdmins = []string{superAdmin.String()}
			if tt.noSuperAdmins {
				config.Global.SuperAdmins = nil
			}
			sqlDB, mock, err := sqlmock.New()
			require.NoError(t, err)
			db.Client, err = gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
			require.NoError(t, err)
			if tt.signedIn != uuid.Nil {
				for range 2 { // by provider ID, then its active state
					mock.ExpectQuery(`SELECT .* FROM "users"`).
						WillReturnRows(sqlmock.NewRows([]string{"id", "is_active"}).AddRow(tt.signedIn, true))
				}
			}

			reg := router.New()
			reg.Register(Module(&config.Global, "test", router.Get("/test", func(http.ResponseWriter, *http.Request) {})))
			root := chi.NewRouter()
			reg.Build(root)
			r := httptest.NewRequest(http.MethodGet, Mount+"/test"+tt.query, nil)
			r.Header.Set("Authorization", tt.header)
			rec := httptest.NewRecorder()
			root.ServeHTTP(rec, r)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.NoError(t, mock.ExpectationsWereMet())
			if tt.wantStatus == http.StatusOK {
				assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestWriteError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "not found", err: gorm.ErrRecordNotFound, wantStatus: http.StatusNotFound},
		{name: "wrapped not found", err: fmt.Errorf("lookup: %w", gorm.ErrRecordNotFound), wantStatus: http.StatusNotFound},
		{name: "anything else", err: errors.New("pq: connection refused"), wantStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), tt.err)
			assert.Equal(t, tt.wantStatus, rec.Code)
			var body struct{ Message string }
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.NotContains(t, body.Message, "pq:", "internal errors never reach the client")
		})
	}
}

func TestDecodeBody(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantOk     bool
		wantStatus int
	}{
		{name: "valid", body: `{"name":"a"}`, wantOk: true, wantStatus: http.StatusOK},
		{name: "malformed", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", body: `{"name":"a","admin":true}`, wantStatus: http.StatusBadRequest},
		{name: "too large", body: `{"name":"` + strings.Repeat("a", maxBodySize) + `"}`, wantStatus: http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			var body struct{ Name string }
			assert.Equal(t, tt.wantOk, DecodeBody(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)), &body))
			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

func TestIDParam(t *testing.T) {
	id := uuid.New()
	tests := []struct {
		name       string
		value      string
		wantOk     bool
		wantStatus int
	}{
		{name: "uuid", value: id.String(), wantOk: true, wantStatus: http.StatusOK},
		{name: "malformed", value: "not-a-uuid", wantStatus: http.StatusBadRequest},
		{name: "empty", value: "", wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("projectId", tt.value)
			r := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(context.WithValue(context.Background(), chi.RouteCtxKey, rctx))
			rec := httptest.NewRecorder()

			got, ok := IDParam(rec, r, "projectId")
			assert.Equal(t, tt.wantOk, ok)
			assert.Equal(t, tt.wantStatus, rec.Code)
			if tt.wantOk {
				assert.Equal(t, id, got)
			}
		})
	}
}

func TestMiddlewaresSetNoStore(t *testing.T) {
	mws := Middlewares()
	noStore := mws[len(mws)-1]
	rec := httptest.NewRecorder()
	noStore(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, httptest.NewRequest(http.MethodGet, "/", nil), []string{})
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `[]`, rec.Body.String())
}

func TestGuests(t *testing.T) {
	owner := &model.User{Model: model.Model{ID: uuid.New()}}
	ada := &model.User{Model: model.Model{ID: uuid.New()}}
	bob := &model.User{Model: model.Model{ID: uuid.New()}}
	tests := []struct {
		name  string
		users []*model.User
		want  []*model.User
	}{
		{name: "no member", users: nil, want: []*model.User{}},
		{name: "owner only", users: []*model.User{owner}, want: []*model.User{}},
		{name: "one row per group, in order", users: []*model.User{ada, owner, bob, ada, bob}, want: []*model.User{ada, bob}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Guests(model.Organization{OwnerId: owner.ID, Users: tt.users}))
		})
	}
}
