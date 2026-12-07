package authentication

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/consts"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"

	"github.com/stretchr/testify/assert"
)

// withUserID stores the user ID the way the authentication middlewares do.
func withUserID(ctx context.Context, userId any) context.Context {
	return context.WithValue(ctx, consts.ContextUserId, userId) //nolint:staticcheck // SA1029: the API's user ID key is a plain string
}

func TestSuperAdmin(t *testing.T) {
	const admin = "admin"
	oldAdmins := config.Global.SuperAdmins
	defer func() { config.Global.SuperAdmins = oldAdmins }()

	tests := []struct {
		name        string
		superAdmins []string
		userId      any
		wantStatus  int
	}{
		{name: "super admin passes", superAdmins: []string{admin}, userId: admin, wantStatus: http.StatusOK},
		{name: "other user gets 404", superAdmins: []string{admin}, userId: "user", wantStatus: http.StatusNotFound},
		{name: "no user in context gets 404", superAdmins: []string{admin}, userId: nil, wantStatus: http.StatusNotFound},
		{name: "empty whitelist denies everyone", superAdmins: nil, userId: admin, wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config.Global.SuperAdmins = tt.superAdmins
			ctx := context.Background()
			if tt.userId != nil {
				ctx = withUserID(ctx, tt.userId)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)

			SuperAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})).ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

func TestUserID(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{name: "authenticated", ctx: withUserID(context.Background(), "user-1"), want: "user-1"},
		{name: "not authenticated", ctx: context.Background(), want: ""},
		{name: "wrong type", ctx: withUserID(context.Background(), 42), want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, UserID(tt.ctx))
		})
	}
}
