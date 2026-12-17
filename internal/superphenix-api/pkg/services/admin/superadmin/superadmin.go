// Package superadmin holds what the admin modules that expose platform-wide data share: the super admin access of the
// public API (/v1/admin), and the request and response helpers.
package superadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/publicHttp/authentication"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/publicHttp/authentication/jwt"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/router"
	httpError "github.com/super-phenix/superphenix/pkg/utils/error"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Mount is the prefix of every super admin route.
const Mount = "/v1/admin"

// maxBodySize bounds a request body, in bytes.
const maxBodySize = 1 << 20

// Middlewares authenticate the access token, from the Authorization header only, and answer 404 to anyone but a super
// admin. Responses carry personal data, so they are never cached.
func Middlewares() []router.Middleware {
	return []router.Middleware{
		authentication.Authenticate(jwt.JwtHeaderAuth),
		authentication.SuperAdmin,
		NoStore,
	}
}

// NoStore forbids caching the responses, for those with personal data.
func NoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// Module mounts routes under Mount, behind Middlewares. It is on only when super admins are configured: nobody
// could use it otherwise.
func Module(cfg *config.Config, name string, routes ...router.Route) router.Module {
	return router.Module{
		Name:        name,
		Mount:       Mount,
		Enabled:     func() bool { return len(cfg.SuperAdmins) > 0 },
		Middlewares: Middlewares(),
		Routes:      routes,
	}
}

// WriteJSON answers body as JSON, with 200.
func WriteJSON(w http.ResponseWriter, r *http.Request, body any) {
	WriteJSONStatus(w, r, http.StatusOK, body)
}

// WriteJSONStatus answers body as JSON, with status.
func WriteJSONStatus(w http.ResponseWriter, r *http.Request, status int, body any) {
	raw, err := json.Marshal(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

// WriteError answers 404 for anything not found, and 500 otherwise. Details are logged, never sent.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpError.Http(w, r, http.StatusNotFound).Msg(http.StatusText(http.StatusNotFound))
		return
	}
	log := logger.GetLogger(r.Context())
	log.Error().Err(err).Str("path", r.URL.Path).Msg("Admin request failed")
	httpError.Http(w, r, http.StatusInternalServerError).Msg(http.StatusText(http.StatusInternalServerError))
}

// WriteConflict answers 409 with reason in the context.
func WriteConflict(w http.ResponseWriter, r *http.Request, reason string) {
	httpError.Http(w, r, http.StatusConflict).Str("reason", reason).Msg(http.StatusText(http.StatusConflict))
}

// WriteBadRequest answers 400 naming the field at fault.
func WriteBadRequest(w http.ResponseWriter, r *http.Request, field, msg string) {
	httpError.Http(w, r, http.StatusBadRequest).Str("field", field).Msg(msg)
}

// DecodeBody decodes a JSON body, refusing unknown fields. On failure it answers 413 when the body is too large, else
// 400, and returns false.
func DecodeBody(w http.ResponseWriter, r *http.Request, body any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httpError.Http(w, r, http.StatusRequestEntityTooLarge).Str("field", "body").Msg("Body too large")
		return false
	}
	if err != nil {
		WriteBadRequest(w, r, "body", "Malformed body")
		return false
	}
	return true
}

// IDParam parses the UUID URL param name. On failure it answers 400 and returns false.
func IDParam(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		httpError.Http(w, r, http.StatusBadRequest).Str("field", name).Msg("Malformed ID")
		return uuid.Nil, false
	}
	return id, true
}

// Guests are the distinct members of an organization with its Users loaded, without the owner, in the order of Users.
// A user is in user_organizations once per group, so the preloaded Users repeat.
func Guests(org model.Organization) []*model.User {
	guests := make([]*model.User, 0, len(org.Users))
	seen := map[uuid.UUID]bool{org.OwnerId: true}
	for _, user := range org.Users {
		if !seen[user.ID] {
			seen[user.ID] = true
			guests = append(guests, user)
		}
	}
	return guests
}

// CountResources counts the resources of each project.
func CountResources(ctx context.Context, projectIds []uuid.UUID) (map[uuid.UUID]int64, error) {
	counts := make(map[uuid.UUID]int64, len(projectIds))
	if len(projectIds) == 0 {
		return counts, nil
	}
	var rows []struct {
		ProjectId uuid.UUID
		Count     int64
	}
	err := db.Client.WithContext(ctx).Model(&model.Product{}).Select("project_id, count(*) AS count").
		Where("project_id IN ?", projectIds).Group("project_id").Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to count resources: %w", err)
	}
	for _, row := range rows {
		counts[row.ProjectId] = row.Count
	}
	return counts, nil
}
