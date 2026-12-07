package authentication

import (
	"context"
	"net/http"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/authorization"
	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/consts"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"
)

// UserID returns the ID of the authenticated user, or "" when the request is not authenticated.
func UserID(ctx context.Context) string {
	userId, _ := ctx.Value(consts.ContextUserId).(string)
	return userId
}

// SuperAdmin answers 404 to users that are not super admins, so that they cannot discover the endpoint.
// It must run after Authenticate.
func SuperAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log := logger.GetLogger(r.Context())
		userId := UserID(r.Context())
		if !authorization.IsSuperAdminUser(userId) {
			log.Warn().Str("userId", userId).Str("path", r.URL.Path).Msg("User not allowed to discover this endpoint")
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}
