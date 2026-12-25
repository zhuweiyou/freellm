// Command freellm runs either the normal gateway or the magpie sidecar.
// main.go parses flags, dispatches to the two run modes, holds the shared
// logger helpers and the shared gateway assembly (pool + channels + gateway)
// used by server.go and magpiesidecar.go.
package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/zhuweiyou/freellm/internal/config"
	"github.com/zhuweiyou/freellm/internal/gateway"
	"github.com/zhuweiyou/freellm/internal/kilo"
	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/opencode"
	"github.com/zhuweiyou/freellm/internal/proxypool"
	"github.com/zhuweiyou/freellm/internal/randid"
	"github.com/zhuweiyou/freellm/internal/transport"
)

func main() {
	magpieSidecar := flag.Bool("magpie-sidecar", false, "run as the magpie plugin sidecar control server")
	configPath := flag.String("config", "config.toml", "path to freellm config.toml (server mode)")
	listen := flag.String("listen", "127.0.0.1:8090", "control API listen address (magpie sidecar mode)")
	key := flag.String("key", "", "control API key (magpie sidecar mode)")
	flag.Parse()

	if *magpieSidecar {
		runMagpieSidecar(*listen, *key)
		return
	}
	if err := runServer(*configPath); err != nil {
		log.Fatalf("freellm: %v", err)
	}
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

// assemble builds the node pool, the channels enabled by cfg and the gateway
// handler. prefixModels turns on channel-qualified model ids (server mode). It
// returns the resolved channel names so callers can log what was mounted.
func assemble(ctx context.Context, cfg config.Config, logger *slog.Logger, prefixModels bool) (http.Handler, *proxypool.Pool, []string, error) {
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
	pool.SetProbeTargets(probeTargets(cfg, channels))
	pool.SetActiveProbeInterval(cfg.ActiveProbeInterval)
	if err := pool.Start(ctx); err != nil {
		return nil, nil, nil, err
	}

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
			pool.Shutdown()
			return nil, nil, nil, err
		}
		oc.Start(ctx)
		channelList = append(channelList, oc)
	}
	if wantKilo {
		channelList = append(channelList, kilo.New(
			cfg.UpstreamKilo,
			transport.NewHTTPClient(pool, cfg.ConnectTimeout, model.ChannelKilo),
			logger,
		))
	}

	handler := gateway.New(gateway.Options{
		Channels:      channelList,
		Stats:         pool,
		Subscriptions: len(cfg.Subscriptions),
		ServerKeys:    cfg.ServerKeys,
		InternalKey:   internalKey,
		PrefixModels:  prefixModels,
	}).Handler()
	return handler, pool, channels, nil
}

// probeTargets 返回各已挂载渠道的上游 TLS 探测目标：每个渠道取各自配置的
// 上游 base URL。active_probe_interval > 0 时目标带主动探测（opencode 用
// big-pickle，kilo 用 kilo-auto/free），节点要上游真的回 2xx 才算健康；
// 间隔为 0 时只做 TLS 探测。
func probeTargets(cfg config.Config, channels []string) []model.ProbeTarget {
	active := cfg.ActiveProbeInterval > 0
	var targets []model.ProbeTarget
	for _, channel := range channels {
		switch channel {
		case config.ChannelOpencode:
			if target, ok := probeTargetFromURL(cfg.UpstreamOpencode); ok {
				target.Channel = config.ChannelOpencode
				if active {
					target.Active = opencode.NewActiveProbe(cfg.UpstreamOpencode)
					target.Transport = opencode.NewProbeTransport
				}
				targets = append(targets, target)
			}
		case config.ChannelKilo:
			if target, ok := probeTargetFromURL(cfg.UpstreamKilo); ok {
				target.Channel = config.ChannelKilo
				if active {
					target.Active = kilo.NewActiveProbe(cfg.UpstreamKilo)
				}
				targets = append(targets, target)
			}
		}
	}
	return targets
}

func probeTargetFromURL(raw string) (model.ProbeTarget, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return model.ProbeTarget{}, false
	}
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	return model.ProbeTarget{Addr: net.JoinHostPort(parsed.Hostname(), port), ServerName: parsed.Hostname()}, true
}
