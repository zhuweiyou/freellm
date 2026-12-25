// Command freellm also hosts the magpie-freellm sidecar mode. The same binary
// runs as the normal gateway by default, or as the magpie plugin control
// server when started with -magpie-sidecar. Keeping one composition root means
// the npm platform packages ship a single reusable freellm binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/zhuweiyou/freellm/internal/config"
	"github.com/zhuweiyou/freellm/internal/kilo"
	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/opencode"
	"github.com/zhuweiyou/freellm/internal/proxypool"
	"github.com/zhuweiyou/freellm/internal/sidecar"
)

// runMagpieSidecar runs the magpie plugin control server. The same binary is
// reused for this mode via -magpie-sidecar; future sidecar scenarios can add
// their own flag and entry function here.
func runMagpieSidecar(listen, key string) {
	if key == "" {
		log.Fatal("freellm: -magpie-sidecar requires -key")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	control := sidecar.NewServer(ctx, key, gatewayFactory{})
	server := &http.Server{
		Addr:              listen,
		Handler:           control.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	control.SetHTTPServer(server)

	errCh := make(chan error, 1)
	go func() {
		log.Printf("freellm: magpie sidecar control listening on %s", listen)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-errCh:
		log.Printf("freellm: magpie sidecar: %v", err)
	}
	control.Shutdown()
}

type gatewayFactory struct{}

func (gatewayFactory) Start(ctx context.Context, spec sidecar.Spec) (sidecar.Instance, error) {
	cfg := config.Default()
	cfg.Listen = fmt.Sprintf("127.0.0.1:%d", spec.Port)
	cfg.Channels = []string{spec.Channel}
	cfg.ServerKeys = []string{spec.Key}
	cfg.Subscriptions = []string{spec.Subscription}
	cfg.Strategy = spec.Strategy
	cfg.ActiveProbeInterval = spec.ActiveProbeInterval
	cfg.LogLevel = "info"
	normalized, err := config.Normalize(cfg)
	if err != nil {
		return nil, err
	}
	return startInstance(ctx, normalized)
}

func (gatewayFactory) Models(channel string) ([]model.ModelInfo, error) {
	name, ok := config.ParseChannel(channel)
	if !ok {
		return nil, fmt.Errorf("unknown channel %q", channel)
	}
	switch name {
	case config.ChannelOpencode:
		return opencode.BuiltinModels(), nil
	case config.ChannelKilo:
		return kilo.BuiltinModels(), nil
	default:
		return nil, fmt.Errorf("unknown channel %q", channel)
	}
}

type instanceRuntime struct {
	server *http.Server
	pool   *proxypool.Pool

	mu  sync.Mutex
	err error
}

func (i *instanceRuntime) Shutdown() {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = i.server.Shutdown(shutdownCtx)
	i.pool.Shutdown()
}

func (i *instanceRuntime) Error() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.err
}

func (i *instanceRuntime) setError(err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.err == nil {
		i.err = err
	}
}

func startInstance(ctx context.Context, cfg config.Config) (*instanceRuntime, error) {
	handler, pool, _, err := assemble(ctx, cfg, newLogger(cfg.LogLevel), false)
	if err != nil {
		return nil, err
	}

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	runtime := &instanceRuntime{server: server, pool: pool}
	errCh := make(chan error, 1)
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	if err := waitReady(cfg.Listen, errCh, 30*time.Second); err != nil {
		runtime.Shutdown()
		return nil, err
	}
	go func() {
		if err := <-errCh; err != nil {
			runtime.setError(err)
		}
	}()
	return runtime, nil
}

func waitReady(addr string, errCh <-chan error, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 800 * time.Millisecond}
	url := "http://" + addr + "/freellm/health"
	for time.Now().Before(deadline) {
		select {
		case err := <-errCh:
			return fmt.Errorf("gateway startup: %w", err)
		default:
		}
		resp, err := client.Get(url)
		if err == nil && resp.StatusCode == http.StatusOK {
			_ = resp.Body.Close()
			return nil
		}
		if resp != nil {
			_ = resp.Body.Close()
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("gateway startup timed out")
}
