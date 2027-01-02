package opencode

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zhuweiyou/freellm/internal/catalog"
	"github.com/zhuweiyou/freellm/internal/httpx"
	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/transport"
	api "opencode2api/pkg/ocproxy"
)

// Config is the opencode channel configuration.
type Config struct {
	Listen           string
	ServerKeys       []string
	UpstreamOpencode string
	Retry            int
	LogLevel         string

	// WarpEnabled carries the anonymous free lane over the userspace WARP
	// egress pool instead of the subscription's proxy nodes. The upstream free
	// tier refuses an egress address permanently once it is spent, so a fixed
	// subscription runs out; WARP can mint replacement exits.
	WarpEnabled bool
	// WarpPoolSize is the upper bound on WARP exits; zero means the opencode2api
	// default.
	WarpPoolSize int
	// WarpStack is "ipv6" (default) or "ipv4".
	WarpStack string
	// WarpSourceIPv6 is the outer IPv6 prefix each exit binds to. Rotating it is
	// what gives a replacement exit a new public egress.
	WarpSourceIPv6 string
}

// gatewayBuildMu serializes the process-wide transport factory installation
// while an opencode2api gateway is being constructed.
var gatewayBuildMu sync.Mutex

// Gateway is the opencode channel handler.
type Gateway struct {
	inner   *api.Gateway
	handler http.Handler
}

// New builds an opencode channel backed by the injected node pool.
func New(cfg Config, pool transport.NodePool, connectTimeout time.Duration, logger *slog.Logger) (*Gateway, error) {
	gatewayBuildMu.Lock()
	defer gatewayBuildMu.Unlock()
	api.SetProxyTransportFactory(func(string, time.Duration) (*http.Client, *http.Client, error) {
		regular, bun := NewClients(pool, connectTimeout)
		return regular, bun, nil
	})
	inner, err := api.New(api.Config{
		Listen:            cfg.Listen,
		ServerKeys:        cfg.ServerKeys,
		UpstreamAnonymous: cfg.UpstreamOpencode,
		Retry:             cfg.Retry,
		LogLevel:          cfg.LogLevel,
		WarpEnabled:       cfg.WarpEnabled,
		WarpPoolSize:      cfg.WarpPoolSize,
		WarpStack:         cfg.WarpStack,
		WarpSourceIPv6:    cfg.WarpSourceIPv6,
	}, logger)
	if err != nil {
		return nil, fmt.Errorf("opencode gateway initialization: %w", err)
	}

	g := &Gateway{inner: inner}
	router := chi.NewRouter()
	router.Get("/v1/models", g.handleModels)
	router.Handle("/v1/*", g.inner.Handler())
	g.handler = router
	return g, nil
}

// Name identifies the channel in the gateway.
func (g *Gateway) Name() string { return model.ChannelOpencode }

// Models returns the built-in opencode catalog.
func (g *Gateway) Models(context.Context) []model.ModelInfo {
	out := make([]model.ModelInfo, len(builtinModels))
	copy(out, builtinModels)
	for i := range out {
		if out[i].OwnedBy == "" {
			out[i].OwnedBy = model.ChannelOpencode
		}
		out[i].Free = true
	}
	return out
}

// Handler returns the channel's chi router.
func (g *Gateway) Handler() http.Handler { return g.handler }

// Start launches opencode2api background loops.
func (g *Gateway) Start(ctx context.Context) { g.inner.Start(ctx) }

func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   catalog.OpenAIRows(g.Models(r.Context())),
	})
}
