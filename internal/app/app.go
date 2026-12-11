// Package app wires the proxy pool, the opencode2api gateway and the local
// HTTP server together. The cmd entry point only parses flags and signals.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	appconfig "github.com/zhuweiyou/freellm/internal/config"
	"github.com/zhuweiyou/freellm/internal/kilo"
	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/opencode"
	"github.com/zhuweiyou/freellm/internal/proxypool"
	api "opencode2api/pkg/ocproxy"
)

// gatewayBuildMu guards the process-wide transport factory while each
// gateway instance builds its own clients.
var gatewayBuildMu sync.Mutex

// Run loads config, starts the node pool and gateway, and serves until ctx is
// cancelled.
func Run(ctx context.Context, configPath string) error {
	cfg, err := appconfig.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	return RunConfig(ctx, cfg)
}

// RunConfig runs the same gateway from an already loaded and normalized
// configuration. cmd/magpie-freellm-sidecar uses it directly so the sidecar
// and the normal binary share every piece of startup behavior.
func RunConfig(ctx context.Context, cfg appconfig.Config) error {
	logger := newLogger(cfg.LogLevel)
	store := newStatsStore()

	// Which channels this instance mounts: empty cfg.Channels means all.
	channels := cfg.Channels
	if len(channels) == 0 {
		channels = appconfig.AllChannels
	}
	wantOpencode, wantKilo := channelSet(channels)

	pool := proxypool.New(
		cfg.Subscriptions,
		time.Duration(cfg.HealthIntervalSec)*time.Second,
		time.Duration(cfg.RefreshIntervalSec)*time.Second,
		model.ParseStrategy(cfg.Strategy),
		store,
		printfLogger{},
	)
	pool.SetRetry(cfg.Retry)
	// Health-probe only the upstreams of the channels this instance mounts, so a
	// kilo-only server probes the kilo upstream (not opencode.ai) and vice versa.
	pool.SetProbeTargets(channelProbeTargets(cfg, wantOpencode, wantKilo))
	if err := pool.Start(ctx); err != nil {
		return fmt.Errorf("subscription load: %w", err)
	}
	defer pool.Shutdown()

	internalKey, err := randomInternalKey()
	if err != nil {
		return fmt.Errorf("generate internal key: %w", err)
	}

	var opencodeHandler http.Handler
	var kiloGateway *kilo.Gateway
	if wantOpencode {
		// opencode2api installs its custom proxy transport factory process-wide,
		// but gateway.New consumes it while the gateway is being built. Serialize
		// setter + construction so several sidecar-hosted gateways can coexist in
		// one process with their own node pools.
		gatewayBuildMu.Lock()
		api.SetProxyTransportFactory(func(name string, responseHeaderTimeout time.Duration) (*http.Client, *http.Client, error) {
			regular, bun := opencode.NewClients(pool, time.Duration(cfg.ConnectTimeoutMS)*time.Millisecond)
			return regular, bun, nil
		})
		gw, err := api.New(api.Config{
			Listen:            cfg.Listen,
			ServerKeys:        []string{internalKey},
			UpstreamAnonymous: cfg.UpstreamAnonymous,
			Retry:             cfg.Retry,
			LogLevel:          cfg.LogLevel,
		}, logger)
		gatewayBuildMu.Unlock()
		if err != nil {
			return fmt.Errorf("gateway initialization: %w", err)
		}
		gw.Start(ctx)
		opencodeHandler = withBuiltinOpencodeModels(gw.Handler())
	}
	if wantKilo {
		kiloGateway = kilo.New(
			cfg.UpstreamKilo,
			pool,
			time.Duration(cfg.ConnectTimeoutMS)*time.Millisecond,
			logger,
		)
	}

	// Per-instance in-memory model cache (never shared across sidecar instances).
	modelCache := newModelCache()

	var upstreamHandler http.Handler
	pluginChannel := ""
	switch {
	case wantOpencode && wantKilo:
		upstreamHandler = newMergedHandler(opencodeHandler, kiloGateway, internalKey, modelCache)
	case wantKilo:
		upstreamHandler = kiloGateway
		pluginChannel = appconfig.ChannelKilo
	default:
		upstreamHandler = opencodeHandler
		pluginChannel = appconfig.ChannelOpencode
	}

	// /magpie/models serves the magpie-shaped model table from Go so the plugin
	// stays a thin fetch. Only meaningful for single-channel (sidecar) instances.
	upstreamHandler = withPluginModels(upstreamHandler, pluginChannel, internalKey, modelCache)

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           newHandler(upstreamHandler, pool, len(cfg.Subscriptions), cfg.ServerKeys, internalKey),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("freellm listening", "address", cfg.Listen, "channels", channels, "strategy", pool.Strategy())
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-errCh:
		return fmt.Errorf("server: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

func channelSet(channels []string) (opencodeOn, kiloOn bool) {
	for _, channel := range channels {
		switch channel {
		case appconfig.ChannelKilo:
			kiloOn = true
		case appconfig.ChannelOpencode:
			opencodeOn = true
		}
	}
	return
}

// channelProbeTargets returns the upstream endpoints a node must reach for the
// channels this instance mounts: opencode uses cfg.UpstreamAnonymous's host,
// kilo uses cfg.UpstreamKilo's host. Empty means the pool falls back to its
// default target.
func channelProbeTargets(cfg appconfig.Config, wantOpencode, wantKilo bool) []proxypool.ProbeTarget {
	var targets []proxypool.ProbeTarget
	if wantOpencode {
		if t, ok := probeTargetFromURL(cfg.UpstreamAnonymous); ok {
			targets = append(targets, t)
		}
	}
	if wantKilo {
		if t, ok := probeTargetFromURL(cfg.UpstreamKilo); ok {
			targets = append(targets, t)
		}
	}
	return targets
}

func probeTargetFromURL(raw string) (proxypool.ProbeTarget, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return proxypool.ProbeTarget{}, false
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return proxypool.ProbeTarget{Addr: net.JoinHostPort(u.Hostname(), port), ServerName: u.Hostname()}, true
}

func newLogger(level string) *slog.Logger {
	l := slog.LevelInfo
	if level == "debug" {
		l = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

type printfLogger struct{}

func (printfLogger) Printf(format string, args ...any) { log.Printf(format, args...) }
