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
func (fakeStats) ChannelStats() map[string]model.HealthStats {
	return map[string]model.HealthStats{
		"opencode": {Total: 3, Healthy: 2, Cooling: 1},
		"kilo":     {Total: 3, Healthy: 3},
	}
}
func (fakeStats) Strategy() string { return "round-robin" }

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

func TestPrefixedModelsAndChatRouting(t *testing.T) {
	var hit, gotModel string
	handler := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hit = name
			var payload struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			gotModel = payload.Model
		})
	}
	g := New(Options{
		Channels: []Channel{
			fakeChannel{name: "opencode", models: []model.ModelInfo{{ID: "o1"}}, handler: handler("opencode")},
			fakeChannel{name: "kilo", models: []model.ModelInfo{{ID: "k1"}, {ID: "kilo-auto/free"}}, handler: handler("kilo")},
		},
		Stats:        fakeStats{},
		ServerKeys:   []string{"client-key"},
		InternalKey:  "internal-key",
		PrefixModels: true,
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer client-key")
	rec := httptest.NewRecorder()
	g.Handler().ServeHTTP(rec, req)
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
	if got := strings.Join(ids, ","); got != "opencode/o1,kilo/k1,kilo/kilo-auto/free" {
		t.Fatalf("prefixed ids=%q", got)
	}

	post := func(modelID string) {
		hit, gotModel = "", ""
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"`+modelID+`"}`))
		req.Header.Set("x-api-key", "client-key")
		g.Handler().ServeHTTP(httptest.NewRecorder(), req)
	}
	post("kilo/kilo-auto/free")
	if hit != "kilo" || gotModel != "kilo-auto/free" {
		t.Errorf("kilo prefixed routed to %q model %q", hit, gotModel)
	}
	post("opencode/o1")
	if hit != "opencode" || gotModel != "o1" {
		t.Errorf("opencode prefixed routed to %q model %q", hit, gotModel)
	}
	post("k1")
	if hit != "kilo" || gotModel != "k1" {
		t.Errorf("backward-compatible k1 routed to %q model %q", hit, gotModel)
	}
}

func TestPoolHealthIncludesPerChannelStats(t *testing.T) {
	var hit string
	g := testGateway(t, &hit)
	rec := httptest.NewRecorder()
	g.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/freellm/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status=%d", rec.Code)
	}
	var body struct {
		Nodes    map[string]int            `json:"nodes"`
		Channels map[string]map[string]int `json:"channels"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Nodes["total"] != 3 || body.Nodes["healthy"] != 2 {
		t.Errorf("nodes = %v", body.Nodes)
	}
	oc := body.Channels["opencode"]
	if oc["total"] != 3 || oc["healthy"] != 2 || oc["cooling"] != 1 {
		t.Errorf("opencode channel = %v", oc)
	}
	kilo := body.Channels["kilo"]
	if kilo["total"] != 3 || kilo["healthy"] != 3 {
		t.Errorf("kilo channel = %v", kilo)
	}
}
