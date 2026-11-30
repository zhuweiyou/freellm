package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthMiddleware(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if got := r.Header.Get("Authorization"); got != "Bearer internal" {
			t.Fatalf("Authorization = %q, want internal key", got)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := authMiddleware([]string{"client-key"}, "internal")(next)

	for _, tc := range []struct {
		name   string
		header http.Header
		want   int
	}{
		{"missing", http.Header{}, http.StatusUnauthorized},
		{"wrong", http.Header{"Authorization": {"Bearer wrong"}}, http.StatusUnauthorized},
		{"bearer", http.Header{"Authorization": {"Bearer client-key"}}, http.StatusNoContent},
		{"x-api-key", http.Header{"X-Api-Key": {"client-key"}}, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
			req.Header = tc.header
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if called != (tc.want == http.StatusNoContent) {
				t.Fatalf("next called = %v", called)
			}
		})
	}
}
