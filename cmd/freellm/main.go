// Command freellm exposes an OpenAI/Anthropic-compatible gateway backed by a
// pool of Clash subscription nodes. This file is the only composition root for
// the server: all business packages stay independent.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zhuweiyou/freellm/internal/config"
	"github.com/zhuweiyou/freellm/internal/gateway"
	"github.com/zhuweiyou/freellm/internal/kilo"
	"github.com/zhuweiyou/freellm/internal/opencode"
	"github.com/zhuweiyou/freellm/internal/proxypool"
	"github.com/zhuweiyou/freellm/internal/randid"
	"github.com/zhuweiyou/freellm/internal/transport"
)

func main() {
	configPath := flag.String("config", "config.toml", "path to freellm config.toml")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("freellm: load config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg); err != nil {
		stop()
		log.Fatalf("freellm: %v", err)
	}
}

func run(ctx context.Context, cfg config.Config) error {
	logger := newLogger(cfg.LogLevel)

	channels := cfg.Channels
	if len(channels) == 0 {
		channels = config.AllChannels
	}
	wantOpencode := config.HasChannel(channels, config.ChannelOpencode)
	wantKilo := config.HasChannel(channels, config.ChannelKilo)

	pool := proxypool.New(
		cfg.Subscriptions,
		cfg.HealthCheckInterval,
		cfg.SubscriptionRefreshInterval,
		cfg.Strategy,
		printfLogger{},
	)
	pool.SetRetry(cfg.Retry)
	pool.SetProbeTargets(config.ProbeTargets(cfg, channels))
	if err := pool.Start(ctx); err != nil {
		return err
	}
	defer pool.Shutdown()

	internalKey := "freellm-internal-" + randid.RandomHex(32)

	var channelList []gateway.Channel
	if wantOpencode {
		oc, err := opencode.New(opencode.Config{
			Listen:           cfg.Listen,
			ServerKeys:       []string{internalKey},
			UpstreamOpencode: cfg.UpstreamOpencode,
			Retry:            cfg.Retry,
			LogLevel:         cfg.LogLevel,
		}, pool, cfg.ConnectTimeout, logger)
		if err != nil {
			return err
		}
		oc.Start(ctx)
		channelList = append(channelList, oc)
	}
	if wantKilo {
		channelList = append(channelList, kilo.New(
			cfg.UpstreamKilo,
			transport.NewHTTPClient(pool, cfg.ConnectTimeout),
			logger,
		))
	}

	handler := gateway.New(gateway.Options{
		Channels:      channelList,
		Stats:         pool,
		Subscriptions: len(cfg.Subscriptions),
		ServerKeys:    cfg.ServerKeys,
		InternalKey:   internalKey,
	}).Handler()

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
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
		return err
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

func newLogger(level string) *slog.Logger {
	logLevel := slog.LevelInfo
	if level == "debug" {
		logLevel = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel}))
}

type printfLogger struct{}

func (printfLogger) Printf(format string, args ...any) { log.Printf(format, args...) }
