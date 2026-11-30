package app

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
)

// authMiddleware authenticates the client-facing server keys before the
// request reaches the opencode2api gateway. The gateway itself only sees a
// per-process internal key, so route handlers never perform key checks.
func authMiddleware(clientKeys []string, internalKey string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !validClientKey(r, clientKeys) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="ocproxy"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			r.Header.Set("Authorization", "Bearer "+internalKey)
			r.Header.Set("x-api-key", internalKey)
			next.ServeHTTP(w, r)
		})
	}
}

func validClientKey(r *http.Request, keys []string) bool {
	candidates := []string{strings.TrimSpace(r.Header.Get("x-api-key"))}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		candidates = append(candidates, strings.TrimSpace(auth[7:]))
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		for _, key := range keys {
			if subtle.ConstantTimeCompare([]byte(candidate), []byte(key)) == 1 {
				return true
			}
		}
	}
	return false
}

func randomInternalKey() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "ocproxy-internal-" + hex.EncodeToString(buf), nil
}
