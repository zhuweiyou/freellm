// Package sidecar implements the magpie control API and instance lifecycle.
// It is independent of the gateway/channel modules; main supplies a Factory.
package sidecar

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zhuweiyou/freellm/internal/catalog"
	"github.com/zhuweiyou/freellm/internal/config"
	"github.com/zhuweiyou/freellm/internal/httpx"
	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/randid"
)

// Spec is one gateway instance to launch.
type Spec struct {
	Channel             string
	Subscription        string
	Strategy            model.Strategy
	ActiveProbeInterval time.Duration
	Port                int
	Key                 string
}

// Instance is the runtime handle returned by a Factory.
type Instance interface {
	Shutdown()
	Error() error
}

// Factory is implemented by main using the concrete business modules.
type Factory interface {
	Start(ctx context.Context, spec Spec) (Instance, error)
	Models(channel string) ([]model.ModelInfo, error)
}

// InstanceResponse is the control API's public instance shape.
type InstanceResponse struct {
	ID                  string         `json:"id"`
	Channel             string         `json:"channel"`
	Subscription        string         `json:"subscription"`
	Strategy            model.Strategy `json:"strategy"`
	ActiveProbeInterval string         `json:"active_probe_interval"`
	Port                int            `json:"port"`
	Key                 string         `json:"key"`
	Status              string         `json:"status"`
}

type instance struct {
	id     string
	spec   Spec
	cancel context.CancelFunc
	impl   Instance
}

// Server is the magpie control API.
type Server struct {
	ctx     context.Context
	key     string
	factory Factory

	mu    sync.Mutex
	bySub map[string]*instance
	byID  map[string]*instance

	http      *http.Server
	closeOnce sync.Once
}

// NewServer builds a control server.
func NewServer(ctx context.Context, key string, factory Factory) *Server {
	return &Server{
		ctx:     ctx,
		key:     key,
		factory: factory,
		bySub:   make(map[string]*instance),
		byID:    make(map[string]*instance),
	}
}

// Handler returns the chi router for the control API.
func (s *Server) Handler() http.Handler {
	router := chi.NewRouter()
	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	router.Group(func(router chi.Router) {
		router.Use(s.auth)
		router.Get("/models", s.models)
		router.Get("/instances", s.list)
		router.Post("/instances", s.create)
		router.Delete("/instances/{id}", s.remove)
	})
	return router
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	channel, ok := config.ParseChannel(r.URL.Query().Get("channel"))
	if !ok {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown channel"})
		return
	}
	list, err := s.factory.Models(channel)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"models": catalog.MagpieRows(list)})
}

// SetHTTPServer stores the outer http.Server for graceful shutdown.
func (s *Server) SetHTTPServer(server *http.Server) { s.http = server }

// Shutdown stops all instances and the control HTTP server.
func (s *Server) Shutdown() {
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
			inst.impl.Shutdown()
		}
		if s.http != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = s.http.Shutdown(shutdownCtx)
		}
	})
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimSpace(r.Header.Get("x-magpie-key"))
		if got == "" {
			got = httpx.BearerToken(r)
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.key)) != 1 {
			httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) list(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	out := make([]InstanceResponse, 0, len(s.bySub))
	for _, inst := range s.bySub {
		out = append(out, inst.public())
	}
	s.mu.Unlock()
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"instances": out})
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel             string         `json:"channel"`
		Subscription        string         `json:"subscription"`
		Strategy            model.Strategy `json:"strategy"`
		ActiveProbeInterval *string        `json:"active_probe_interval"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON"})
		return
	}
	subscription := strings.TrimSpace(req.Subscription)
	if subscription == "" {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "subscription is required"})
		return
	}
	channel, ok := config.ParseChannel(req.Channel)
	if !ok {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "unknown channel"})
		return
	}
	activeProbeInterval := config.Default().ActiveProbeInterval
	if req.ActiveProbeInterval != nil {
		raw := strings.TrimSpace(*req.ActiveProbeInterval)
		if raw == "" {
			// Explicit empty means off (0); only an omitted field keeps the default.
			activeProbeInterval = 0
		} else {
			parsed, err := time.ParseDuration(raw)
			if err != nil || parsed < 0 {
				httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid active_probe_interval"})
				return
			}
			activeProbeInterval = parsed
		}
	}
	inst, err := s.ensure(channel, subscription, config.NormalizeStrategy(req.Strategy), activeProbeInterval)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	resp := inst.public()
	s.mu.Unlock()
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.mu.Lock()
	inst := s.byID[id]
	if inst != nil {
		delete(s.byID, id)
		delete(s.bySub, instanceKey(inst.spec.Channel, inst.spec.Subscription))
	}
	s.mu.Unlock()
	if inst == nil {
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "instance not found"})
		return
	}
	inst.cancel()
	inst.impl.Shutdown()
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "removed"})
}

func (s *Server) ensure(channel, subscription string, strategy model.Strategy, activeProbeInterval time.Duration) (*instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	subKey := instanceKey(channel, subscription)
	if existing := s.bySub[subKey]; existing != nil {
		if existing.spec.Strategy == strategy &&
			existing.spec.ActiveProbeInterval == activeProbeInterval &&
			existing.impl.Error() == nil && healthy(existing.spec.Port) {
			return existing, nil
		}
		existing.cancel()
		existing.impl.Shutdown()
		delete(s.bySub, subKey)
		delete(s.byID, existing.id)
	}

	port, err := freePort()
	if err != nil {
		return nil, fmt.Errorf("find port: %w", err)
	}
	spec := Spec{
		Channel:             channel,
		Subscription:        subscription,
		Strategy:            strategy,
		ActiveProbeInterval: activeProbeInterval,
		Port:                port,
		Key:                 "sk-" + randid.RandomHex(24),
	}
	ctx, cancel := context.WithCancel(s.ctx)
	impl, err := s.factory.Start(ctx, spec)
	if err != nil {
		cancel()
		return nil, err
	}
	inst := &instance{id: randid.RandomHex(8), spec: spec, cancel: cancel, impl: impl}
	s.bySub[subKey] = inst
	s.byID[inst.id] = inst
	return inst, nil
}

func (i *instance) public() InstanceResponse {
	status := "ready"
	if i.impl.Error() != nil {
		status = "failed"
	}
	return InstanceResponse{
		ID:                  i.id,
		Channel:             i.spec.Channel,
		Subscription:        i.spec.Subscription,
		Strategy:            i.spec.Strategy,
		ActiveProbeInterval: i.spec.ActiveProbeInterval.String(),
		Port:                i.spec.Port,
		Key:                 i.spec.Key,
		Status:              status,
	}
}

func instanceKey(channel, subscription string) string {
	return channel + "\x00" + subscription
}

func healthy(port int) bool {
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/freellm/health", port))
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode == http.StatusOK
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().(*net.TCPAddr).Port, nil
}
