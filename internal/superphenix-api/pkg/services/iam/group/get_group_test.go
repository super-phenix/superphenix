package group

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	httpModel "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/publicHttp/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestGetOrganizationGroup(t *testing.T) {
	orgaId, groupId := uuid.New(), uuid.New()

	tests := []struct {
		name     string
		orgaId   string
		groupId  string
		found    bool
		queryErr error
		wantCode int
	}{
		{name: "group of the organization", orgaId: orgaId.String(), groupId: groupId.String(), found: true, wantCode: http.StatusOK},
		{name: "group not found in the organization", orgaId: orgaId.String(), groupId: groupId.String(), wantCode: http.StatusNotFound},
		{name: "lookup error", orgaId: orgaId.String(), groupId: groupId.String(), queryErr: errors.New("connection lost"),
			wantCode: http.StatusInternalServerError},
		{name: "malformed group id", orgaId: orgaId.String(), groupId: "not-a-uuid", wantCode: http.StatusNotFound},
		{name: "nil group id", orgaId: orgaId.String(), groupId: uuid.Nil.String(), wantCode: http.StatusNotFound},
		{name: "malformed organization id", orgaId: "not-a-uuid", groupId: groupId.String(), wantCode: http.StatusNotFound},
		{name: "nil organization id", orgaId: uuid.Nil.String(), groupId: groupId.String(), wantCode: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock, cleanup := setupMockDB(t)
			defer cleanup()

			// An invalid id never reaches the database.
			if tt.orgaId == orgaId.String() && tt.groupId == groupId.String() {
				rows := sqlmock.NewRows([]string{"id", "name", "orga_id", "project_ids", "permission_sets"})
				if tt.found {
					rows.AddRow(groupId, "custom", orgaId, `[]`, `[]`)
				}
				query := mock.ExpectQuery(`SELECT \* FROM "groups" WHERE \("groups"\."id" = \$1 AND "groups"\."orga_id" = \$2\)`).
					WithArgs(groupId, orgaId, groupId, 1)
				if tt.queryErr != nil {
					query.WillReturnError(tt.queryErr)
				} else {
					query.WillReturnRows(rows)
				}
			}

			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("orgaId", tt.orgaId)
			rctx.URLParams.Add("groupId", tt.groupId)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
			rec := httptest.NewRecorder()

			New(&config.Config{}).GetOrganizationGroup(rec, req)

			assert.Equal(t, tt.wantCode, rec.Code)
			if tt.found {
				var got httpModel.APIGroup
				assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
				assert.Equal(t, groupId, got.ID)
			}
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
