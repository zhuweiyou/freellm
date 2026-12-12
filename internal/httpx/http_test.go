package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBearerTokenPrecedence(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer auth-key")
	req.Header.Set("x-api-key", "x-key")
	if got := BearerToken(req); got != "x-key" {
		t.Fatalf("token = %q", got)
	}
	req.Header.Del("x-api-key")
	if got := BearerToken(req); got != "auth-key" {
		t.Fatalf("token = %q", got)
	}
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, map[string]string{"ok": "yes"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q", rec.Header().Get("Content-Type"))
	}
}
