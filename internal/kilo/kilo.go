// Package kilo is a lightweight OpenAI-compatible gateway that proxies the
// Kilo AI Gateway (ai-gateway.kilo.ai) through a freellm node pool.
//
// It reproduces the request/response shaping of zhuweiyou/kilo2api so that a
// magpie/OpenCode client sees the same wire format whether it uses the
// freellm-opencode channel or the freellm-kilo channel:
//
//   - anonymous free tier: Authorization: Bearer anonymous + Kilo client headers
//   - request shaping: messages[].reasoning_content -> reasoning, stream_options
//   - non-stream SSE aggregation and reasoning -> reasoning_content mirroring
//   - model list filtered to the free tier, with slash-free public ids
//
// Unlike the opencode channel, model ids that contain "/" (e.g. kilo-auto/free)
// are exposed to clients with the slash replaced by "-" (kilo-auto-free) and
// translated back to the real upstream id when the chat request is forwarded.
package kilo

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zhuweiyou/freellm/internal/opencode"
	"github.com/zhuweiyou/freellm/internal/proxypool"
)

const (
	anonymousToken = "anonymous"
	userAgent      = "opencode-kilo-provider/7.0.0"
	editorName     = "Kilo CLI 7.0.0"
	chatPath       = "/chat/completions"
	modelsPath     = "/models"

	modelCacheTTL = 10 * time.Minute
	maxBodyBytes  = 32 << 20
)

// Gateway implements http.Handler for the Kilo channel.
type Gateway struct {
	baseURL   string
	client    *http.Client
	logger    *slog.Logger
	machineID string

	mu          sync.Mutex
	models      []ModelInfo
	aliasToReal map[string]string
	fetchedAt   time.Time
}

// New builds a Kilo gateway that dials every upstream request through pool.
func New(baseURL string, pool *proxypool.Pool, connectTimeout time.Duration, logger *slog.Logger) *Gateway {
	if logger == nil {
		logger = slog.Default()
	}
	regular, _ := opencode.NewClients(pool, connectTimeout)
	return &Gateway{
		baseURL:     strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:      regular,
		logger:      logger,
		machineID:   randomHex(16),
		aliasToReal: map[string]string{},
	}
}

// ServeHTTP routes the OpenAI-compatible surface used by magpie.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz", "/health":
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "channel": "kilo"})
	case "/v1/models", "/models":
		g.handleModels(w, r)
	case "/v1/chat/completions", "/chat/completions":
		g.handleChat(w, r)
	default:
		writeError(w, http.StatusNotFound, "not found", "not_found")
	}
}

func (g *Gateway) headers() map[string]string {
	return map[string]string{
		"authorization":         "Bearer " + anonymousToken,
		"content-type":          "application/json",
		"accept":                "application/json",
		"user-agent":            userAgent,
		"http-referer":          "https://kilo.ai/",
		"x-title":               "Kilo Code",
		"x-kilocode-editorname": editorName,
		"x-kilocode-machineid":  g.machineID,
		"x-kilocode-taskid":     uuidV4(),
		"x-kilocode-projectid":  randomHex(20),
	}
}

func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	data, err := g.Models(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream error: "+err.Error(), "upstream_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// Models returns the free-model rows for the kilo channel as OpenAI-style model
// objects (public slash-free ids). It is used both by the kilo handler and by
// the merged server that concatenates channel catalogs.
func (g *Gateway) Models(ctx context.Context) ([]map[string]any, error) {
	list, err := g.modelList(ctx, false)
	if err != nil {
		return nil, err
	}
	data := make([]map[string]any, 0, len(list))
	for _, m := range list {
		if !m.free {
			continue
		}
		data = append(data, map[string]any{
			"id":             publicID(m.ID),
			"object":         "model",
			"created":        m.Created,
			"owned_by":       "kilo",
			"name":           m.displayName(),
			"context_window": m.ContextLength,
			"max_output":     m.MaxCompletionTokens,
			"modalities":     m.InputModalities,
			"metadata": map[string]any{
				"context_window":   m.ContextLength,
				"max_output":       m.MaxCompletionTokens,
				"input_modalities": m.InputModalities,
				"reasoning":        m.hasReasoning(),
				"tool_call":        true,
			},
			"supported_parameters": m.SupportedParameters,
		})
	}
	return data, nil
}

// HasModel reports whether id belongs to the kilo channel (public alias or real
// upstream id). Unknown ids trigger one catalog refresh before returning false.
func (g *Gateway) HasModel(ctx context.Context, id string) bool {
	if g.lookupModel(id) {
		return true
	}
	if _, err := g.modelList(ctx, true); err == nil {
		return g.lookupModel(id)
	}
	return false
}

func (g *Gateway) lookupModel(id string) bool {
	g.mu.Lock()
	_, aliasHit := g.aliasToReal[id]
	models := append([]ModelInfo(nil), g.models...)
	g.mu.Unlock()
	if aliasHit {
		return true
	}
	for _, m := range models {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (g *Gateway) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed", "method_not_allowed")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "cannot read body", "invalid_request")
		return
	}
	if len(raw) > maxBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large", "payload_too_large")
		return
	}

	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body", "invalid_json")
		return
	}
	model, _ := payload["model"].(string)
	if strings.TrimSpace(model) == "" {
		writeError(w, http.StatusBadRequest, "model is required", "invalid_request")
		return
	}
	realModel := g.resolveModel(r.Context(), model)
	shaped := buildPayload(payload, realModel)

	body, err := json.Marshal(shaped)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request", "invalid_request")
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.baseURL+chatPath, bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusBadGateway, "Upstream error: "+err.Error(), "upstream_error")
		return
	}
	for k, v := range g.headers() {
		req.Header.Set(k, v)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Upstream error: "+err.Error(), "upstream_error")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		writeJSON(w, resp.StatusCode, upstreamErrorBody(resp.StatusCode, string(errBody)))
		return
	}

	if stream, _ := shaped["stream"].(bool); stream {
		g.streamSSE(w, resp.Body)
		return
	}
	g.nonStream(w, resp)
}

func (g *Gateway) streamSSE(w http.ResponseWriter, body io.Reader) {
	w.Header().Set("content-type", "text/event-stream; charset=utf-8")
	w.Header().Set("cache-control", "no-cache, no-transform")
	w.Header().Set("x-accel-buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)

	mirror := newSSEMirror()
	buf := make([]byte, 8192)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if out := mirror.push(buf[:n]); len(out) > 0 {
				_, _ = w.Write(out)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
		if err != nil {
			if tail := mirror.finish(); len(tail) > 0 {
				_, _ = w.Write(tail)
				if flusher != nil {
					flusher.Flush()
				}
			}
			return
		}
	}
}

func (g *Gateway) nonStream(w http.ResponseWriter, resp *http.Response) {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if strings.Contains(resp.Header.Get("content-type"), "text/event-stream") {
		collector := newSSECollector()
		collector.feedText(string(data))
		writeJSON(w, http.StatusOK, collector.intoValue())
		return
	}
	out := decorateJSON(data)
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// modelList returns the cached model catalog, refreshing when stale or forced.
func (g *Gateway) modelList(ctx context.Context, force bool) ([]ModelInfo, error) {
	g.mu.Lock()
	if !force && len(g.models) > 0 && time.Since(g.fetchedAt) < modelCacheTTL {
		list := g.models
		g.mu.Unlock()
		return list, nil
	}
	g.mu.Unlock()

	fetched, err := g.fetchModels(ctx)
	if err != nil {
		g.mu.Lock()
		stale := g.models
		g.mu.Unlock()
		if len(stale) > 0 {
			return stale, nil
		}
		return nil, err
	}

	alias := make(map[string]string, len(fetched))
	for _, m := range fetched {
		alias[publicID(m.ID)] = m.ID
	}
	g.mu.Lock()
	g.models = fetched
	g.aliasToReal = alias
	g.fetchedAt = time.Now()
	g.mu.Unlock()
	return fetched, nil
}

func (g *Gateway) fetchModels(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.baseURL+modelsPath, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range g.headers() {
		req.Header.Set(k, v)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return parseModels(body)
}

// resolveModel maps a public (slash-free) model id back to the real upstream id.
func (g *Gateway) resolveModel(ctx context.Context, id string) string {
	g.mu.Lock()
	real, ok := g.aliasToReal[id]
	g.mu.Unlock()
	if ok {
		return real
	}
	// Already a real upstream id (contains "/") — pass through unchanged.
	if strings.Contains(id, "/") {
		return id
	}
	if _, err := g.modelList(ctx, true); err == nil {
		g.mu.Lock()
		real, ok = g.aliasToReal[id]
		g.mu.Unlock()
		if ok {
			return real
		}
	}
	return id
}

// publicID exposes a slash-free model id to clients.
func publicID(real string) string {
	return strings.ReplaceAll(real, "/", "-")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message, code string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "invalid_request_error",
			"code":    code,
		},
	})
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return strings.Repeat("0", n*2)
	}
	return hex.EncodeToString(buf)
}

func uuidV4() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}
