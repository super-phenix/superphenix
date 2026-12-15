package authentication

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSecretAuth(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		sent       string
		wantStatus int
	}{
		{name: "right secret", configured: "s3cret", sent: "s3cret", wantStatus: http.StatusOK},
		{name: "wrong secret", configured: "s3cret", sent: "s3cre", wantStatus: http.StatusUnauthorized},
		{name: "no secret sent", configured: "s3cret", wantStatus: http.StatusUnauthorized},
		{name: "no secret configured", sent: "s3cret", wantStatus: http.StatusUnauthorized},
		{name: "none configured, none sent", wantStatus: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.Header.Set("Secret", tt.sent)
			rec := httptest.NewRecorder()
			SecretAuth(tt.configured)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, r)
			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}
