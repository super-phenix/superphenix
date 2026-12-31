package dbaas

import (
	"context"
	"errors"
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

// TestUpdateDBaaSLookup checks the status of an update refused by the product lookup, before Argo CD is reached
func TestUpdateDBaaSLookup(t *testing.T) {
	const user = "admin"
	orgaID, projectID := uuid.New(), uuid.New()
	productType := model.ProductTypeDBaaS.Name

	tests := []struct {
		name        string
		project     uuid.UUID
		az          string
		productType string
		lookupErr   error
		wantStatus  int
	}{
		{"another project", uuid.New(), "az1", productType, nil, http.StatusNotFound},
		{"another product type", projectID, "az1", model.ProductTypeVPC.Name, nil, http.StatusNotFound},
		{"another AZ", projectID, "az2", productType, nil, http.StatusNotFound},
		{"database error", projectID, "az1", productType, errors.New("connection lost"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			config.Global.AZs = map[string]config.AZConfig{"az1": {Code: "az1"}}

			product := func() *sqlmock.Rows {
				return sqlmock.NewRows([]string{"id", "effective_id", "project_id", "code_az", "product_type_id"}).
					AddRow(uuid.New(), "spx-product", tt.project, tt.az, tt.productType)
			}
			mock.ExpectQuery(`SELECT .* FROM "organizations"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(orgaID))
			mock.ExpectQuery(`SELECT .* FROM "projects"`).WillReturnRows(sqlmock.NewRows([]string{"id", "orga_id"}).AddRow(projectID, orgaID))
			mock.ExpectQuery(`SELECT .* FROM "products"`).WillReturnRows(product())
			switch {
			case tt.lookupErr != nil:
				mock.ExpectQuery(`SELECT .* FROM "products"`).WillReturnError(tt.lookupErr)
			case tt.az != "az1":
				mock.ExpectQuery(`SELECT .* FROM "products"`).WillReturnRows(product())
			}

			cfg := &config.Config{}
			cfg.PublicHTTP.MaxBodySize = 1 << 20
			router := chi.NewRouter()
			router.Post("/{orgaId}/api/spx-ctrl/{az}/{projectId}/dbaas/{effectiveId}", New(cfg, nil, nil).UpdateDBaaS)
			req := httptest.NewRequest(http.MethodPost, "/"+orgaID.String()+"/api/spx-ctrl/az1/"+projectID.String()+"/dbaas/spx-product",
				strings.NewReader(`{"general":{"productName":"new"},"spec":{}}`))
			req = req.WithContext(context.WithValue(req.Context(), consts.ContextUserId, user)) //nolint:staticcheck // SA1029: the API's user ID key is a plain string
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
