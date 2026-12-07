package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/router"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtraProvidersRunAfterOSS(t *testing.T) {
	const ossBody = "oss"
	reply := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
	}
	oss := func(_ *config.Config, reg *router.Registry) {
		reg.Register(router.Module{Name: "oss", Routes: []router.Route{router.Get("/readyz", reply(ossBody))}})
	}
	tests := []struct {
		name     string
		extra    []RegisterFunc
		wantCode int
		wantBody string
	}{
		{name: "no extra", wantCode: http.StatusOK, wantBody: ossBody},
		{name: "nil extra is skipped", extra: []RegisterFunc{nil}, wantCode: http.StatusOK, wantBody: ossBody},
		{
			name: "extra overrides an OSS route",
			extra: []RegisterFunc{func(_ *config.Config, reg *router.Registry) {
				reg.OverrideRoute(http.MethodGet, "/readyz", router.Get("/readyz", reply("edition")))
			}},
			wantCode: http.StatusOK, wantBody: "edition",
		},
		{
			name: "extra removes an OSS route",
			extra: []RegisterFunc{func(_ *config.Config, reg *router.Registry) {
				reg.RemoveRoute(http.MethodGet, "/readyz")
			}},
			wantCode: http.StatusNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, err := InitializeHealthServerWith(&config.Config{}, Providers{Health: oss, ExtraHealth: tt.extra})
			require.NoError(t, err)
			rec := httptest.NewRecorder()
			srv.health.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			assert.Equal(t, tt.wantCode, rec.Code)
			if tt.wantBody != "" {
				assert.Equal(t, tt.wantBody, rec.Body.String())
			}
		})
	}
}
