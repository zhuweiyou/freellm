// Package httpx contains pure HTTP response helpers shared by business modules.
package httpx

import (
	"encoding/json"
	"net/http"
	"strings"
)

// WriteJSON writes value as a JSON response with the given status.
func WriteJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// WriteError writes the OpenAI-style error envelope used by the gateway.
func WriteError(w http.ResponseWriter, status int, message, code string) {
	WriteJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "invalid_request_error",
			"code":    code,
		},
	})
}

// BearerToken returns the client key from x-api-key or Authorization: Bearer.
func BearerToken(r *http.Request) string {
	if value := strings.TrimSpace(r.Header.Get("x-api-key")); value != "" {
		return value
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}
