package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
)

// mergedHandler serves every channel from one HTTP handler:
//
//   - GET  /v1/models           → merged catalog (opencode rows + kilo rows, deduped by id)
//   - POST /v1/chat/completions → routed to the channel that owns the model
//   - anything else             → forwarded to the opencode gateway surface
//
// No channel prefix is added: model ids are passed through as the upstream
// returns them. A chat request is routed to kilo when its model id appears in
// the kilo catalog, otherwise to opencode.
type mergedHandler struct {
	opencode    http.Handler
	kilo        http.Handler
	internalKey string
	cache       *modelCache
}

func newMergedHandler(opencode http.Handler, kiloGateway http.Handler, internalKey string, cache *modelCache) http.Handler {
	return &mergedHandler{opencode: opencode, kilo: kiloGateway, internalKey: internalKey, cache: cache}
}

func (h *mergedHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz", "/health":
		writeJSON(w, map[string]any{"status": "ok", "channels": []string{"opencode", "kilo"}})
	case "/v1/models", "/models":
		h.serveModels(w, r)
	case "/v1/chat/completions", "/chat/completions":
		h.serveChat(w, r)
	default:
		h.opencode.ServeHTTP(w, r)
	}
}

func (h *mergedHandler) serveModels(w http.ResponseWriter, r *http.Request) {
	// Each channel's real /v1/models (through the proxy nodes, cached in memory);
	// no local fallback, no channel prefix.
	var ocRows, kiloRows []any
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		ocRows = h.cache.rows("opencode", h.opencode, h.internalKey, r.Context())
	}()
	go func() {
		defer wg.Done()
		kiloRows = h.cache.rows("kilo", h.kilo, h.internalKey, r.Context())
	}()
	wg.Wait()

	data := make([]any, 0, len(ocRows)+len(kiloRows))
	seen := make(map[string]bool)
	for _, rows := range [][]any{ocRows, kiloRows} {
		for _, item := range rows {
			id := modelRowID(item)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			data = append(data, item)
		}
	}
	writeJSON(w, map[string]any{"object": "list", "data": data})
}

func (h *mergedHandler) serveChat(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		h.opencode.ServeHTTP(w, r)
		return
	}
	_ = r.Body.Close()

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		resetBody(r, body)
		h.opencode.ServeHTTP(w, r)
		return
	}

	model, _ := payload["model"].(string)
	resetBody(r, body)
	if h.chatChannel(r.Context(), model) == "kilo" {
		h.kilo.ServeHTTP(w, r)
		return
	}
	h.opencode.ServeHTTP(w, r)
}

// chatChannel picks the channel that serves a model id. It checks opencode
// first: an id present in both channels goes to opencode, which matches the
// merged /v1/models dedupe (opencode wins on a collision). Unknown → opencode.
func (h *mergedHandler) chatChannel(ctx context.Context, model string) string {
	if model == "" {
		return "opencode"
	}
	if rowsContain(h.cache.rows("opencode", h.opencode, h.internalKey, ctx), model) {
		return "opencode"
	}
	if rowsContain(h.cache.rows("kilo", h.kilo, h.internalKey, ctx), model) {
		return "kilo"
	}
	return "opencode"
}

func rowsContain(rows []any, model string) bool {
	for _, item := range rows {
		if modelRowID(item) == model {
			return true
		}
	}
	return false
}

func modelRowID(item any) string {
	object, ok := item.(map[string]any)
	if !ok {
		return ""
	}
	id, _ := object["id"].(string)
	return id
}

func resetBody(r *http.Request, body []byte) {
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
}
