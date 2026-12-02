// Package app wires the proxy pool, the opencode2api gateway and the local
// HTTP server together. The cmd entry point only parses flags and signals.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	appconfig "github.com/zhuweiyou/ocproxy/internal/config"
	"github.com/zhuweiyou/ocproxy/internal/model"
	"github.com/zhuweiyou/ocproxy/internal/proxypool"
	"github.com/zhuweiyou/ocproxy/internal/upstream"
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
// configuration. cmd/magpie-ocproxy-sidecar uses it directly so the sidecar
// and the normal binary share every piece of startup behavior.
func RunConfig(ctx context.Context, cfg appconfig.Config) error {
	logger := newLogger(cfg.LogLevel)
	store := newStatsStore()
	pool := proxypool.New(
		cfg.Subscriptions,
		time.Duration(cfg.HealthIntervalSec)*time.Second,
		time.Duration(cfg.RefreshIntervalSec)*time.Second,
		model.ParseStrategy(cfg.Strategy),
		store,
		printfLogger{},
	)
	pool.SetRetry(cfg.Retry)
	if err := pool.Start(ctx); err != nil {
		return fmt.Errorf("subscription load: %w", err)
	}
	defer pool.Shutdown()

	internalKey, err := randomInternalKey()
	if err != nil {
		return fmt.Errorf("generate internal key: %w", err)
	}
	// opencode2api installs its custom proxy transport factory process-wide,
	// but gateway.New consumes it while the gateway is being built. Serialize
	// setter + construction so several sidecar-hosted gateways can coexist in
	// one process with their own node pools.
	gatewayBuildMu.Lock()
	api.SetProxyTransportFactory(func(name string, responseHeaderTimeout time.Duration) (*http.Client, *http.Client, error) {
		regular, bun := upstream.NewClients(pool, time.Duration(cfg.ConnectTimeoutMS)*time.Millisecond)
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

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           newHandler(gw.Handler(), pool, len(cfg.Subscriptions), cfg.ServerKeys, internalKey),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("ocproxy listening", "address", cfg.Listen, "strategy", pool.Strategy())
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

func newLogger(level string) *slog.Logger {
	l := slog.LevelInfo
	if level == "debug" {
		l = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

type printfLogger struct{}

func (printfLogger) Printf(format string, args ...any) { log.Printf(format, args...) }
