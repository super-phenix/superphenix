package authentication

import (
	"crypto/subtle"
	"net/http"
)

// SecretAuth refuses a request whose Secret header is not authSecret. An empty authSecret matches nothing.
func SecretAuth(authSecret string) func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if authSecret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Secret")), []byte(authSecret)) != 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
