package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func modelRowsHandler(ids ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := make([]any, 0, len(ids))
		for _, id := range ids {
			data = append(data, map[string]any{"id": id})
		}
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	})
}

func TestModelRowID(t *testing.T) {
	if got := modelRowID(map[string]any{"id": "x"}); got != "x" {
		t.Errorf("modelRowID=%q", got)
	}
	if got := modelRowID("not-a-map"); got != "" {
		t.Errorf("expected empty for non-map, got %q", got)
	}
}

func TestMergedServeModelsNoPrefix(t *testing.T) {
	h := &mergedHandler{
		opencode:    modelRowsHandler("a", "b"),
		kilo:        modelRowsHandler("b", "c"),
		internalKey: "k",
		cache:       newModelCache(),
	}
	rec := httptest.NewRecorder()
	h.serveModels(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))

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
	joined := strings.Join(ids, ",")
	if joined != "a,b,c" {
		t.Errorf("merged ids = %q, want a,b,c (deduped, no prefix)", joined)
	}
	for _, id := range ids {
		if strings.Contains(id, "/") {
			t.Errorf("id %q must not have a channel prefix", id)
		}
	}
}

func TestMergedServeChatRoutesByMembership(t *testing.T) {
	var hit string
	opencode := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			modelRowsHandler("o1", "dup").ServeHTTP(w, r)
			return
		}
		hit = "opencode"
	})
	kilo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			modelRowsHandler("k1", "dup").ServeHTTP(w, r)
			return
		}
		hit = "kilo"
	})
	h := &mergedHandler{opencode: opencode, kilo: kilo, internalKey: "k", cache: newModelCache()}

	post := func(model string) string {
		hit = ""
		body := `{"model":"` + model + `","messages":[]}`
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		h.serveChat(httptest.NewRecorder(), req)
		return hit
	}
	if got := post("k1"); got != "kilo" {
		t.Errorf("model k1 routed to %q, want kilo", got)
	}
	if got := post("o1"); got != "opencode" {
		t.Errorf("model o1 routed to %q, want opencode", got)
	}
	// An id present in both channels goes to opencode (consistent with display dedupe).
	if got := post("dup"); got != "opencode" {
		t.Errorf("collision id routed to %q, want opencode", got)
	}
}
