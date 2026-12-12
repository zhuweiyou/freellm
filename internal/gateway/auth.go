package gateway

import (
	"crypto/subtle"
	"net/http"

	"github.com/zhuweiyou/freellm/internal/httpx"
)

// authMiddleware authenticates client keys before handing the request to the
// inference gateway. It rewrites client credentials to the per-process
// internal key so channel handlers never perform key checks themselves.
func authMiddleware(clientKeys []string, internalKey string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			candidate := httpx.BearerToken(r)
			if !validKey(candidate, clientKeys) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="freellm"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			r.Header.Set("Authorization", "Bearer "+internalKey)
			r.Header.Set("x-api-key", internalKey)
			next.ServeHTTP(w, r)
		})
	}
}

func validKey(candidate string, keys []string) bool {
	if candidate == "" {
		return false
	}
	for _, key := range keys {
		if subtle.ConstantTimeCompare([]byte(candidate), []byte(key)) == 1 {
			return true
		}
	}
	return false
}
