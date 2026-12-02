// Command magpie-ocproxy-sidecar is the Go backend for the magpie-ocproxy
// provider plugin.
//
// One sidecar process hosts many subscriptions. Each subscription gets an
// independent ocproxy gateway instance (its own node pool, fill-first routing,
// health checks and refresh loop) inside this process; the Node plugin only
// asks the sidecar's loopback control API to ensure/remove a subscription and
// forwards magpie requests to the returned gateway port.
//
// All real proxy behavior is reused from internal/app and internal/proxypool,
// exactly as cmd/ocproxy uses it.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zhuweiyou/ocproxy/internal/app"
	appconfig "github.com/zhuweiyou/ocproxy/internal/config"
	"github.com/zhuweiyou/ocproxy/internal/model"
)

type instanceResponse struct {
	ID           string `json:"id"`
	Subscription string `json:"subscription"`
	Strategy     string `json:"strategy"`
	Port         int    `json:"port"`
	Key          string `json:"key"`
	Status       string `json:"status"`
}

type instance struct {
	id           string
	subscription string
	strategy     string
	port         int
	key          string
	cancel       context.CancelFunc
	err          error
}

type controlServer struct {
	ctx       context.Context
	key       string
	mu        sync.Mutex
	bySub     map[string]*instance
	byID      map[string]*instance
	http      *http.Server
	closeOnce sync.Once
}

func newControlServer(ctx context.Context, key string) *controlServer {
	return &controlServer{
		ctx:   ctx,
		key:   key,
		bySub: make(map[string]*instance),
		byID:  make(map[string]*instance),
	}
}

func (s *controlServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("GET /instances", s.auth(s.list))
	mux.HandleFunc("POST /instances", s.auth(s.create))
	mux.HandleFunc("DELETE /instances/{id}", s.auth(s.remove))
	return mux
}

func (s *controlServer) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimSpace(r.Header.Get("x-magpie-key"))
		if got == "" {
			if value := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(value), "bearer ") {
				got = strings.TrimSpace(value[7:])
			}
		}
		if got != s.key {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func (s *controlServer) list(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	out := make([]instanceResponse, 0, len(s.bySub))
	for _, inst := range s.bySub {
		out = append(out, inst.public())
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"instances": out})
}

func (s *controlServer) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Subscription string `json:"subscription"`
		Strategy     string `json:"strategy"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON"})
		return
	}
	subscription := strings.TrimSpace(req.Subscription)
	if subscription == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "subscription is required"})
		return
	}
	inst, err := s.ensure(subscription, strategyValue(req.Strategy))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	resp := inst.public()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func (s *controlServer) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	inst := s.byID[id]
	if inst != nil {
		delete(s.byID, id)
		delete(s.bySub, inst.subscription)
	}
	s.mu.Unlock()
	if inst == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "instance not found"})
		return
	}
	inst.cancel()
	writeJSON(w, http.StatusOK, map[string]any{"status": "removed"})
}

func (s *controlServer) ensure(subscription, strategy string) (*instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if existing := s.bySub[subscription]; existing != nil {
		if existing.strategy == strategy && s.healthy(existing) {
			return existing, nil
		}
		// A changed strategy needs a new pool: the old gateway would keep its
		// selection behavior.
		existing.cancel()
		delete(s.bySub, subscription)
		delete(s.byID, existing.id)
	}

	port, err := freePort()
	if err != nil {
		return nil, fmt.Errorf("find port: %w", err)
	}
	key, err := randomKey()
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	cfg := appconfig.Default()
	cfg.Listen = fmt.Sprintf("127.0.0.1:%d", port)
	cfg.ServerKeys = []string{key}
	cfg.Subscriptions = []string{subscription}
	cfg.Strategy = strategy
	cfg.LogLevel = "info"
	normalized, err := appconfig.Normalize(cfg)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(s.ctx)
	inst := &instance{
		id:           randomID(),
		subscription: subscription,
		strategy:     strategy,
		port:         port,
		key:          key,
		cancel:       cancel,
	}
	errCh := make(chan error, 1)
	go func() {
		err := app.RunConfig(ctx, normalized)
		if err != nil {
			select {
			case errCh <- err:
			default:
			}
		}
		s.mu.Lock()
		if inst.err == nil {
			inst.err = err
		}
		s.mu.Unlock()
	}()

	if err := waitReady(inst.port, errCh, 30*time.Second); err != nil {
		cancel()
		return nil, err
	}
	s.bySub[subscription] = inst
	s.byID[inst.id] = inst
	return inst, nil
}

func (s *controlServer) healthy(inst *instance) bool {
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/ocproxy/health", inst.port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s *controlServer) shutdown() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		instances := make([]*instance, 0, len(s.bySub))
		for _, inst := range s.bySub {
			instances = append(instances, inst)
		}
		s.bySub = make(map[string]*instance)
		s.byID = make(map[string]*instance)
		s.mu.Unlock()
		for _, inst := range instances {
			inst.cancel()
		}
		if s.http != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = s.http.Shutdown(shutdownCtx)
		}
	})
}

func (i *instance) public() instanceResponse {
	status := "ready"
	if i.err != nil {
		status = "failed"
	}
	return instanceResponse{
		ID:           i.id,
		Subscription: i.subscription,
		Strategy:     i.strategy,
		Port:         i.port,
		Key:          i.key,
		Status:       status,
	}
}

func strategyValue(value string) string {
	switch model.ParseStrategy(strings.TrimSpace(value)) {
	case model.StrategyRoundRobin:
		return model.ConfigStrategyRoundRobin
	default:
		return model.ConfigStrategyFillFirst
	}
}

func waitReady(port int, errCh <-chan error, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 800 * time.Millisecond}
	for time.Now().Before(deadline) {
		select {
		case err := <-errCh:
			return fmt.Errorf("gateway startup: %w", err)
		default:
		}
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/ocproxy/health", port))
		if err == nil && resp.StatusCode == http.StatusOK {
			resp.Body.Close()
			return nil
		}
		if resp != nil {
			resp.Body.Close()
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("gateway startup timed out")
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func randomKey() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "sk-" + hex.EncodeToString(buf), nil
}

func randomID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8090", "control API listen address")
	key := flag.String("key", "", "control API key")
	flag.Parse()

	if *key == "" {
		log.Fatal("magpie-ocproxy-sidecar: -key is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	control := newControlServer(ctx, *key)
	server := &http.Server{
		Addr:              *listen,
		Handler:           control.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	control.http = server

	errCh := make(chan error, 1)
	go func() {
		log.Printf("magpie-ocproxy-sidecar control listening on %s", *listen)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-errCh:
		log.Printf("magpie-ocproxy-sidecar: %v", err)
	}
	control.shutdown()
}
