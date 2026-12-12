// Package gateway owns the public HTTP surface: routing, auth middleware,
// model aggregation and health endpoints. It knows channels only through the
// Channel interface and is wired by main.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/zhuweiyou/freellm/internal/catalog"
	"github.com/zhuweiyou/freellm/internal/httpx"
	"github.com/zhuweiyou/freellm/internal/model"
)

// Channel is the narrow contract the gateway needs from a channel module.
// opencode and kilo implement it structurally without importing this package.
type Channel interface {
	Name() string
	Models(context.Context) []model.ModelInfo
	Handler() http.Handler
}

// StatsProvider is the node-pool snapshot used by /freellm/health.
type StatsProvider interface {
	Stats() (total, healthy, cooling, unknown int)
	Strategy() string
}

// Options are the gateway's dependencies, all supplied by main.
type Options struct {
	Channels      []Channel
	Stats         StatsProvider
	Subscriptions int
	ServerKeys    []string
	InternalKey   string
}

// Gateway is the public HTTP handler.
type Gateway struct {
	channels      []Channel
	stats         StatsProvider
	subscriptions int
	serverKeys    []string
	internalKey   string
	models        map[string][]model.ModelInfo
	handler       http.Handler
}

// New builds the gateway and its chi router.
func New(opts Options) *Gateway {
	g := &Gateway{
		channels:      opts.Channels,
		stats:         opts.Stats,
		subscriptions: opts.Subscriptions,
		serverKeys:    append([]string(nil), opts.ServerKeys...),
		internalKey:   opts.InternalKey,
		models:        make(map[string][]model.ModelInfo, len(opts.Channels)),
	}
	for _, channel := range opts.Channels {
		g.models[channel.Name()] = channel.Models(context.Background())
	}
	g.handler = g.routes()
	return g
}

// Handler returns the configured chi router.
func (g *Gateway) Handler() http.Handler { return g.handler }

func (g *Gateway) routes() http.Handler {
	router := chi.NewRouter()

	// Public health checks.
	router.Get("/healthz", g.handleHealth)
	router.Get("/freellm/health", g.handlePoolHealth)

	// Everything under the inference/management surface requires a client key.
	router.Group(func(router chi.Router) {
		router.Use(authMiddleware(g.serverKeys, g.internalKey))
		router.Get("/v1/models", g.handleModels)
		router.Post("/v1/chat/completions", g.handleChat)
		router.Get("/magpie/models", g.handleMagpieModels)
		router.Handle("/v1/*", http.HandlerFunc(g.handleFallback))
	})
	return router
}

func (g *Gateway) handleHealth(w http.ResponseWriter, _ *http.Request) {
	names := make([]string, 0, len(g.channels))
	for _, channel := range g.channels {
		names = append(names, channel.Name())
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "channels": names})
}

func (g *Gateway) handlePoolHealth(w http.ResponseWriter, _ *http.Request) {
	total, healthy, cooling, unknown := g.stats.Stats()
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"strategy":      g.stats.Strategy(),
		"subscriptions": g.subscriptions,
		"nodes": map[string]int{
			"total":   total,
			"healthy": healthy,
			"cooling": cooling,
			"unknown": unknown,
		},
	})
}

func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	data := make([]map[string]any, 0)
	seen := make(map[string]bool)
	for _, channel := range g.channels {
		for _, row := range catalog.OpenAIRows(g.models[channel.Name()]) {
			id, _ := row["id"].(string)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			data = append(data, row)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (g *Gateway) handleChat(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request body too large", "payload_too_large")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "cannot read body", "invalid_request")
		return
	}
	_ = r.Body.Close()

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		g.handleFallback(w, r)
		return
	}
	modelID, _ := payload["model"].(string)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	channel := g.channelFor(modelID)
	if channel == nil {
		http.NotFound(w, r)
		return
	}
	channel.Handler().ServeHTTP(w, r)
}

func (g *Gateway) handleMagpieModels(w http.ResponseWriter, _ *http.Request) {
	table := make(map[string]any)
	for _, channel := range g.channels {
		for id, entry := range catalog.MagpieRows(g.models[channel.Name()]) {
			if _, exists := table[id]; !exists {
				table[id] = entry
			}
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"models": table})
}

func (g *Gateway) handleFallback(w http.ResponseWriter, r *http.Request) {
	if len(g.channels) == 0 {
		http.NotFound(w, r)
		return
	}
	g.channels[0].Handler().ServeHTTP(w, r)
}

func (g *Gateway) channelFor(modelID string) Channel {
	if modelID != "" {
		for _, channel := range g.channels {
			for _, info := range g.models[channel.Name()] {
				if info.ID == modelID {
					return channel
				}
			}
		}
	}
	if len(g.channels) == 0 {
		return nil
	}
	return g.channels[0]
}
