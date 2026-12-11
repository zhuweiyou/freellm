package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/zhuweiyou/freellm/internal/catalog"
	"github.com/zhuweiyou/freellm/internal/opencode"
)

// modelFetchTimeout bounds each in-process /v1/models lookup on a cache miss.
const modelFetchTimeout = 5 * time.Second

// modelCache memoizes each channel's /v1/models rows for one gateway instance.
// The rows come from the channel's built-in model table (opencode.BuiltinModelRows
// / kilo builtinModels) served by the channel handler in-process — there is no
// upstream network call. It is per-instance because one sidecar process hosts
// several instances with different channels.
type modelCache struct {
	mu     sync.Mutex
	byChan map[string][]any
}

func newModelCache() *modelCache {
	return &modelCache{byChan: make(map[string][]any)}
}

// rows returns the in-memory rows for a channel, filling them on first use by
// calling the channel handler's /v1/models in-process (built-in table, no
// network). An empty result is not cached, so a later request retries.
func (c *modelCache) rows(channel string, next http.Handler, internalKey string, ctx context.Context) []any {
	c.mu.Lock()
	rows, ok := c.byChan[channel]
	c.mu.Unlock()
	if ok {
		return rows
	}
	fetched := fetchRows(next, internalKey, ctx, modelFetchTimeout)
	if len(fetched) > 0 {
		c.mu.Lock()
		c.byChan[channel] = fetched
		c.mu.Unlock()
	}
	return fetched
}

// withBuiltinOpencodeModels serves the opencode channel's /v1/models from the
// opencode package's built-in model table (opencode.BuiltinModelRows) instead of
// asking the upstream. All other paths are forwarded to the opencode gateway
// unchanged.
func withBuiltinOpencodeModels(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" || r.URL.Path == "/models" {
			writeJSON(w, map[string]any{"object": "list", "data": opencode.BuiltinModelRows()})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// withPluginModels adds GET /magpie/models to a channel handler. It returns the
// magpie-shaped model table to the plugin, which only fetches it.
func withPluginModels(next http.Handler, channel, internalKey string, cache *modelCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/magpie/models" {
			next.ServeHTTP(w, r)
			return
		}
		rows := cache.rows(channel, next, internalKey, r.Context())
		writeJSON(w, map[string]any{"models": catalog.TableRows(rows)})
	})
}

// fetchRows asks a channel handler for its /v1/models rows in-process using the
// internal server key the auth middleware would have injected.
func fetchRows(next http.Handler, internalKey string, ctx context.Context, timeout time.Duration) []any {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+internalKey)
	req.Header.Set("x-api-key", internalKey)
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		return nil
	}
	var payload struct {
		Data []any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		return nil
	}
	return payload.Data
}
