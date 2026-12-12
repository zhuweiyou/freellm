package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhuweiyou/freellm/internal/model"
)

type fakeChannel struct {
	name    string
	models  []model.ModelInfo
	handler http.Handler
}

func (f fakeChannel) Name() string { return f.name }
func (f fakeChannel) Models(context.Context) []model.ModelInfo {
	return f.models
}
func (f fakeChannel) Handler() http.Handler { return f.handler }

type fakeStats struct{}

func (fakeStats) Stats() (total, healthy, cooling, unknown int) { return 3, 2, 1, 0 }
func (fakeStats) Strategy() string                              { return "round-robin" }

func testGateway(t *testing.T, hit *string) *Gateway {
	t.Helper()
	opencode := fakeChannel{
		name:   "opencode",
		models: []model.ModelInfo{{ID: "o1"}, {ID: "dup"}},
		handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*hit = "opencode"
		}),
	}
	kilo := fakeChannel{
		name:   "kilo",
		models: []model.ModelInfo{{ID: "k1"}, {ID: "dup"}},
		handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*hit = "kilo"
		}),
	}
	return New(Options{
		Channels:    []Channel{opencode, kilo},
		Stats:       fakeStats{},
		ServerKeys:  []string{"client-key"},
		InternalKey: "internal-key",
	})
}

func TestPublicHealthAndAuth(t *testing.T) {
	var hit string
	g := testGateway(t, &hit)

	health := httptest.NewRecorder()
	g.Handler().ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("health status=%d", health.Code)
	}

	unauthorized := httptest.NewRecorder()
	g.Handler().ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", unauthorized.Code)
	}
}

func TestModelsAndChatRouting(t *testing.T) {
	var hit string
	g := testGateway(t, &hit)

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer client-key")
	rec := httptest.NewRecorder()
	g.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("models status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	ids := make([]string, 0, len(payload.Data))
	for _, item := range payload.Data {
		ids = append(ids, item["id"].(string))
	}
	if got := strings.Join(ids, ","); got != "o1,dup,k1" {
		t.Fatalf("merged ids=%q, want o1,dup,k1", got)
	}

	post := func(modelID string) string {
		hit = ""
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"`+modelID+`"}`))
		req.Header.Set("x-api-key", "client-key")
		g.Handler().ServeHTTP(httptest.NewRecorder(), req)
		return hit
	}
	if got := post("k1"); got != "kilo" {
		t.Errorf("k1 routed to %q", got)
	}
	if got := post("o1"); got != "opencode" {
		t.Errorf("o1 routed to %q", got)
	}
	if got := post("dup"); got != "opencode" {
		t.Errorf("duplicate routed to %q", got)
	}
}
