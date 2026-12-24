// Package kilo is a lightweight OpenAI-compatible gateway that proxies the
// Kilo AI Gateway (ai-gateway.kilo.ai) through an injected HTTP client.
package kilo

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/zhuweiyou/freellm/internal/catalog"
	"github.com/zhuweiyou/freellm/internal/httpx"
	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/randid"
)

const (
	anonymousToken = "anonymous"
	userAgent      = "opencode-kilo-provider/7.0.0"
	editorName     = "Kilo CLI 7.0.0"
	chatPath       = "/chat/completions"
	maxBodyBytes   = 32 << 20
)

// Gateway implements the kilo channel HTTP surface.
type Gateway struct {
	baseURL   string
	client    *http.Client
	logger    *slog.Logger
	machineID string
}

// New builds a Kilo gateway with an externally constructed HTTP client.
func New(baseURL string, client *http.Client, logger *slog.Logger) *Gateway {
	if logger == nil {
		logger = slog.Default()
	}
	return &Gateway{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:    client,
		logger:    logger,
		machineID: randid.RandomHex(16),
	}
}

// Name identifies the channel in the gateway.
func (g *Gateway) Name() string { return model.ChannelKilo }

// BuiltinModels returns the built-in Kilo free-model catalog. It needs no
// gateway runtime.
func BuiltinModels() []model.ModelInfo {
	out := make([]model.ModelInfo, 0, len(builtinModels))
	for _, item := range builtinModels {
		if !item.Free {
			continue
		}
		if item.OwnedBy == "" {
			item.OwnedBy = model.ChannelKilo
		}
		item.ToolCall = true
		item.Reasoning = hasReasoning(item.SupportedParameters)
		out = append(out, item)
	}
	return out
}

// Models returns the built-in Kilo free-model catalog.
func (g *Gateway) Models(context.Context) []model.ModelInfo { return BuiltinModels() }

func hasReasoning(parameters []string) bool {
	for _, parameter := range parameters {
		lower := strings.ToLower(parameter)
		if lower == "reasoning" || strings.HasPrefix(lower, "reasoning") || lower == "include_reasoning" {
			return true
		}
	}
	return false
}

// Handler returns the channel's chi router.
func (g *Gateway) Handler() http.Handler {
	router := chi.NewRouter()
	router.Get("/v1/models", g.handleModels)
	router.Post("/v1/chat/completions", g.handleChat)
	return router
}

func (g *Gateway) headers() map[string]string { return kiloHeaders(g.machineID) }

// kiloHeaders 生成真实 kilo 请求与主动探测共用的请求头；machineID 进程内
// 稳定，taskid / projectid 每个请求随机。
func kiloHeaders(machineID string) map[string]string {
	return map[string]string{
		"authorization":         "Bearer " + anonymousToken,
		"content-type":          "application/json",
		"accept":                "application/json",
		"user-agent":            userAgent,
		"http-referer":          "https://kilo.ai/",
		"x-title":               "Kilo Code",
		"x-kilocode-editorname": editorName,
		"x-kilocode-machineid":  machineID,
		"x-kilocode-taskid":     randid.UUIDv4(),
		"x-kilocode-projectid":  randid.RandomHex(20),
	}
}

func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   catalog.OpenAIRows(g.Models(r.Context())),
	})
}

func (g *Gateway) handleChat(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "cannot read body", "invalid_request")
		return
	}
	if len(raw) > maxBodyBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request body too large", "payload_too_large")
		return
	}

	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "Invalid JSON body", "invalid_json")
		return
	}
	modelID, _ := payload["model"].(string)
	if strings.TrimSpace(modelID) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "model is required", "invalid_request")
		return
	}
	shaped := buildPayload(payload, modelID)

	body, err := json.Marshal(shaped)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid request", "invalid_request")
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.baseURL+chatPath, bytes.NewReader(body))
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Upstream error: "+err.Error(), "upstream_error")
		return
	}
	for k, v := range g.headers() {
		req.Header.Set(k, v)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "Upstream error: "+err.Error(), "upstream_error")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		httpx.WriteJSON(w, resp.StatusCode, upstreamErrorBody(resp.StatusCode, string(errBody)))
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
		httpx.WriteJSON(w, http.StatusOK, collector.intoValue())
		return
	}
	out := decorateJSON(data)
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
