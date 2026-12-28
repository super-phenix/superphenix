package vpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/consts"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// TestUpdateVPCRenamesOnceAccepted checks that the product keeps its name when the controller refuses the update
func TestUpdateVPCRenamesOnceAccepted(t *testing.T) {
	const user = "admin"
	orgaID, projectID := uuid.New(), uuid.New()

	tests := []struct {
		name             string
		controllerStatus int
		wantStatus       int
		wantRename       bool
	}{
		{"accepted", http.StatusOK, http.StatusOK, true},
		{"invalid peering", http.StatusBadRequest, http.StatusBadRequest, false},
		{"not found", http.StatusNotFound, http.StatusNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.controllerStatus)
			}))
			defer ctrl.Close()

			sqlDB, mock, err := sqlmock.New()
			require.NoError(t, err)
			gormDB, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
			require.NoError(t, err)
			oldClient, oldAdmins, oldAZs := db.Client, config.Global.SuperAdmins, config.Global.AZs
			t.Cleanup(func() {
				db.Client, config.Global.SuperAdmins, config.Global.AZs = oldClient, oldAdmins, oldAZs
				_ = sqlDB.Close()
			})
			db.Client = gormDB
			config.Global.SuperAdmins = []string{user}
			config.Global.AZs = map[string]config.AZConfig{"az1": {Code: "az1", ControllerUrl: ctrl.URL}}

			mock.ExpectQuery(`SELECT .* FROM "organizations"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(orgaID))
			mock.ExpectQuery(`SELECT .* FROM "projects"`).WillReturnRows(sqlmock.NewRows([]string{"id", "orga_id"}).AddRow(projectID, orgaID))
			mock.ExpectQuery(`SELECT .* FROM "products"`).WillReturnRows(
				sqlmock.NewRows([]string{"id", "effective_id", "project_id", "code_az", "product_type_id", "product_name"}).
					AddRow(uuid.New(), "spx-vpc", projectID, "az1", model.ProductTypeVPC.Name, "old"))
			if tt.wantRename {
				mock.ExpectBegin()
				mock.ExpectExec(`UPDATE "products"`).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			}

			cfg := &config.Config{}
			cfg.PublicHTTP.MaxBodySize = 1 << 20
			router := chi.NewRouter()
			router.Post("/{orgaId}/api/spx-ctrl/{az}/{projectId}/vpc/{effectiveId}", New(cfg).UpdateVPC)
			req := httptest.NewRequest(http.MethodPost, "/"+orgaID.String()+"/api/spx-ctrl/az1/"+projectID.String()+"/vpc/spx-vpc",
				strings.NewReader(`{"general":{"productName":"new"},"peerings":[]}`))
			req = req.WithContext(context.WithValue(req.Context(), consts.ContextUserId, user)) //nolint:staticcheck // SA1029: the API's user ID key is a plain string
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
			// An unexpected rename fails the request, and a missing one is reported here
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
