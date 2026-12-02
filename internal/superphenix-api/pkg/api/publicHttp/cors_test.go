package publicHttp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"

	"github.com/stretchr/testify/assert"
)

// Every method the router can declare (router.Get, Post, Put, Patch, Delete) must pass the browser preflight.
func TestSessionCorsAllowsRouterMethods(t *testing.T) {
	const console = "http://localhost:4300"
	cfg := &config.Config{}
	cfg.Session.Cors.AllowedOrigins = []string{console}
	handler := sessionCorsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))

	tests := []struct {
		method string
		origin string
		want   bool
	}{
		{method: http.MethodGet, origin: console, want: true},
		{method: http.MethodPost, origin: console, want: true},
		{method: http.MethodPut, origin: console, want: true},
		{method: http.MethodPatch, origin: console, want: true},
		{method: http.MethodDelete, origin: console, want: true},
		{method: http.MethodPatch, origin: "http://evil.example", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.method+" from "+tt.origin, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodOptions, "/v1/admin/users/x", nil)
			r.Header.Set("Origin", tt.origin)
			r.Header.Set("Access-Control-Request-Method", tt.method)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			assert.Equal(t, tt.want, rec.Header().Get("Access-Control-Allow-Origin") == tt.origin)
		})
	}
}
