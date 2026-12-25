package proxypool

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

// dialToServer 把每次拨号（不管调用方请求的是哪个地址）都连到测试用的 TLS
// 服务上，用来顶替一个代理节点。
type dialToServer struct {
	label string
	addr  string
}

func (d *dialToServer) Dial(ctx context.Context, network, _ string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	return dialer.DialContext(ctx, "tcp", d.addr)
}

func (d *dialToServer) Label() string { return d.label }
func (d *dialToServer) Key() string   { return d.label }

func newProbeServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func probeTargetFor(server *httptest.Server, active model.ActiveProbe) model.ProbeTarget {
	host, _, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		panic(err)
	}
	return model.ProbeTarget{
		Channel:    model.ChannelOpencode,
		Addr:       server.Listener.Addr().String(),
		ServerName: host,
		Insecure:   true,
		Active:     active,
	}
}

func probeTargetForChannel(server *httptest.Server, channel string, active model.ActiveProbe) model.ProbeTarget {
	target := probeTargetFor(server, active)
	target.Channel = channel
	return target
}

func probeRequest() model.ActiveProbe {
	return func(ctx context.Context) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://opencode.test/inference/openai/v1/chat/completions", strings.NewReader(`{"model":"big-pickle"}`))
		if err != nil {
			return nil, err
		}
		req.Header.Set("content-type", "application/json")
		return req, nil
	}
}

func TestProbeNodeRequiresActiveProbe2xx(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		wantHealth bool
	}{
		{name: "ok", status: http.StatusOK, wantHealth: true},
		{name: "rate limited", status: http.StatusTooManyRequests, wantHealth: false},
		{name: "server error", status: http.StatusServiceUnavailable, wantHealth: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			var gotPath atomic.Value
			server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				gotPath.Store(r.URL.Path)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte("data: ok\n\n"))
			})
			node := &dialToServer{label: "node-a", addr: server.Listener.Addr().String()}
			pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
			t.Cleanup(pool.Shutdown)
			pool.SetProbeTargets([]model.ProbeTarget{probeTargetFor(server, probeRequest())})

			results := pool.probeNode(context.Background(), node)
			if len(results) != 1 || results[0].channel != model.ChannelOpencode {
				t.Fatalf("probeNode results = %+v", results)
			}
			if healthy := results[0].healthy; healthy != tc.wantHealth {
				t.Fatalf("probeNode healthy = %v, want %v", healthy, tc.wantHealth)
			}
			if got := hits.Load(); got != 1 {
				t.Fatalf("active probe requests = %d, want 1", got)
			}
			if got, _ := gotPath.Load().(string); got != "/inference/openai/v1/chat/completions" {
				t.Fatalf("probe path = %q", got)
			}
		})
	}
}

func TestProbeNodeWithoutActiveProbeKeepsTLSOnlyBehaviour(t *testing.T) {
	var hits atomic.Int32
	server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	node := &dialToServer{label: "node-a", addr: server.Listener.Addr().String()}
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.SetProbeTargets([]model.ProbeTarget{probeTargetFor(server, nil)})

	results := pool.probeNode(context.Background(), node)
	if len(results) != 1 || !results[0].healthy {
		t.Fatalf("TLS-only target reported unhealthy: %+v", results)
	}
	if hits.Load() != 0 {
		t.Fatalf("TLS-only target sent %d HTTP requests, want 0", hits.Load())
	}
}

func TestProbeBatchMarksNodeUnhealthyWhenActiveProbeFails(t *testing.T) {
	server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})
	node := &dialToServer{label: "node-a", addr: server.Listener.Addr().String()}
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.entries = []model.Dialer{node}
	pool.SetActiveProbeInterval(30 * time.Minute)
	pool.SetProbeTargets([]model.ProbeTarget{probeTargetFor(server, probeRequest())})

	if healthy, _ := pool.probeBatch([]model.Dialer{node}, false); healthy[model.ChannelOpencode] != 0 {
		t.Fatalf("probeBatch healthy = %v, want opencode 0", healthy)
	}
	total, healthy, cooling, unknown := pool.Stats()
	if total != 1 || healthy != 0 || cooling != 1 || unknown != 0 {
		t.Fatalf("stats = total %d healthy %d cooling %d unknown %d", total, healthy, cooling, unknown)
	}
	if nodes := pool.Nodes("unhealthy"); len(nodes) != 1 {
		t.Fatalf("unhealthy nodes = %d, want 1", len(nodes))
	}
}

// stubRoundTripper 顶替目标自带的传输（生产是 Bun 指纹传输）：不连网，直接
// 返回指定状态码，用来确认 activeProbe 走的是 target.Transport 而不是退回普通传输。
type stubRoundTripper struct {
	calls  atomic.Int32
	status int
}

func (s *stubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	s.calls.Add(1)
	return &http.Response{
		StatusCode: s.status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("{}")),
		Request:    req,
	}, nil
}

func TestProbeNodeUsesTargetTransport(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		wantHealth bool
	}{
		{name: "2xx", status: http.StatusOK, wantHealth: true},
		{name: "429", status: http.StatusTooManyRequests, wantHealth: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) {
				t.Error("active probe fell back to the plain transport")
			})
			node := &dialToServer{label: "node-a", addr: server.Listener.Addr().String()}
			pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
			t.Cleanup(pool.Shutdown)
			rt := &stubRoundTripper{status: tc.status}
			target := probeTargetFor(server, probeRequest())
			target.Transport = func(model.Dialer) (http.RoundTripper, error) { return rt, nil }
			pool.SetProbeTargets([]model.ProbeTarget{target})

			results := pool.probeNode(context.Background(), node)
			if len(results) != 1 || results[0].channel != model.ChannelOpencode {
				t.Fatalf("probeNode results = %+v", results)
			}
			if healthy := results[0].healthy; healthy != tc.wantHealth {
				t.Fatalf("probeNode healthy = %v, want %v", healthy, tc.wantHealth)
			}
			if got := rt.calls.Load(); got != 1 {
				t.Fatalf("target transport calls = %d, want 1", got)
			}
		})
	}
}

// 双渠道：opencode 主动探测 429 只影响 opencode；kilo 的 TLS 通过仍算健康。
func TestProbeBatchIsolatesChannels(t *testing.T) {
	server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"FreeUsageLimitError"}}`))
	})
	node := &dialToServer{label: "node-a", addr: server.Listener.Addr().String()}
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.entries = []model.Dialer{node}
	pool.loaded = true
	pool.SetActiveProbeInterval(30 * time.Minute)
	pool.SetProbeTargets([]model.ProbeTarget{
		probeTargetForChannel(server, model.ChannelKilo, nil),
		probeTargetForChannel(server, model.ChannelOpencode, probeRequest()),
	})

	healthy, _ := pool.probeBatch([]model.Dialer{node}, false)
	if healthy[model.ChannelKilo] != 1 || healthy[model.ChannelOpencode] != 0 {
		t.Fatalf("probeBatch healthy = %v", healthy)
	}
	cs := pool.ChannelStats()
	oc, kilo := cs[model.ChannelOpencode], cs[model.ChannelKilo]
	if oc.Total != 1 || oc.Healthy != 0 || oc.Cooling != 1 || oc.Unknown != 0 {
		t.Fatalf("opencode stats = %+v", oc)
	}
	if kilo.Total != 1 || kilo.Healthy != 1 || kilo.Cooling != 0 || kilo.Unknown != 0 {
		t.Fatalf("kilo stats = %+v", kilo)
	}
	total, aggHealthy, aggCooling, aggUnknown := pool.Stats()
	if total != 1 || aggHealthy != 0 || aggCooling != 1 || aggUnknown != 0 {
		t.Fatalf("aggregate stats = %d/%d/%d/%d", total, aggHealthy, aggCooling, aggUnknown)
	}
	// kilo 仍可选到这个节点；opencode 视图下它是不健康的。
	if got, err := pool.Take(context.Background(), model.ChannelKilo); err != nil || got.Key() != node.Key() {
		t.Fatalf("Take(kilo) = %v, %v", got, err)
	}
	if nodes := pool.NodesForChannel(model.ChannelOpencode, "unhealthy"); len(nodes) != 1 {
		t.Fatalf("opencode unhealthy nodes = %d, want 1", len(nodes))
	}
	if nodes := pool.NodesForChannel(model.ChannelKilo, "healthy"); len(nodes) != 1 {
		t.Fatalf("kilo healthy nodes = %d, want 1", len(nodes))
	}
}

func TestProbeBatchSkipsActiveProbeUntilIntervalDue(t *testing.T) {
	var hits atomic.Int32
	server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	node := &dialToServer{label: "node-a", addr: server.Listener.Addr().String()}
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.SetActiveProbeInterval(30 * time.Minute)
	pool.SetProbeTargets([]model.ProbeTarget{probeTargetFor(server, probeRequest())})

	now := time.Now()
	k := stateKey{channel: model.ChannelOpencode, key: node.Key()}
	pool.states[k] = &nodeState{known: true, healthy: true, lastCheck: now, lastActive: now}

	healthy, _ := pool.probeBatch([]model.Dialer{node}, false)
	if hits.Load() != 0 {
		t.Fatalf("active probe requests = %d before interval due, want 0", hits.Load())
	}
	if healthy[model.ChannelOpencode] != 1 {
		t.Fatalf("skipped TLS-only healthy count = %v, want opencode 1", healthy)
	}
	pool.mu.Lock()
	st := pool.states[k]
	if !st.healthy {
		t.Error("TLS-only recheck cleared an existing healthy state")
	}
	st.lastActive = now.Add(-31 * time.Minute)
	st.lastCheck = now
	pool.mu.Unlock()

	pool.probeBatch([]model.Dialer{node}, false)
	if hits.Load() != 1 {
		t.Fatalf("active probe requests = %d after interval due, want 1", hits.Load())
	}
}

func TestProbeBatchActiveDisabledWhenIntervalZero(t *testing.T) {
	var hits atomic.Int32
	server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	node := &dialToServer{label: "node-a", addr: server.Listener.Addr().String()}
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.SetActiveProbeInterval(0)
	pool.SetProbeTargets([]model.ProbeTarget{probeTargetFor(server, probeRequest())})

	healthy, _ := pool.probeBatch([]model.Dialer{node}, false)
	if healthy[model.ChannelOpencode] != 1 {
		t.Fatalf("TLS-only healthy = %v, want opencode 1", healthy)
	}
	if hits.Load() != 0 {
		t.Fatalf("active probe requests = %d with interval 0, want 0", hits.Load())
	}
}

func TestProbeBatchSkipsWhenAnotherBatchIsRunning(t *testing.T) {
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.probeRunMu.Lock()
	defer pool.probeRunMu.Unlock()
	if _, ran := pool.probeBatch(nil, false); ran {
		t.Fatal("probeBatch ran while another batch held the lock")
	}
}

func TestProbeLoopInterval(t *testing.T) {
	cases := []struct {
		health time.Duration
		active time.Duration
		want   time.Duration
	}{
		{health: 0, active: 0, want: 0},
		{health: 30 * time.Minute, active: 0, want: time.Minute},
		{health: 0, active: 30 * time.Minute, want: time.Minute},
		{health: 10 * time.Minute, active: time.Hour, want: time.Minute},
		{health: 0, active: 30 * time.Second, want: 3 * time.Second},
		{health: 0, active: 5 * time.Second, want: time.Second},
	}
	for _, tc := range cases {
		pool := New(nil, tc.health, 0, model.StrategyFillFirst, nil)
		pool.SetActiveProbeInterval(tc.active)
		if got := pool.probeLoopInterval(); got != tc.want {
			t.Errorf("health=%s active=%s: tick=%s, want %s", tc.health, tc.active, got, tc.want)
		}
		pool.Shutdown()
	}
}

func TestNeedsProbeTracksActiveProbeInterval(t *testing.T) {
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.SetActiveProbeInterval(30 * time.Minute)
	pool.SetProbeTargets([]model.ProbeTarget{{
		Channel: model.ChannelOpencode,
		Active:  probeRequest(),
	}})
	node := &dialToServer{label: "node-a", addr: "127.0.0.1:1"}
	k := stateKey{channel: model.ChannelOpencode, key: node.Key()}
	now := time.Now()
	pool.states[k] = &nodeState{known: true, healthy: true, lastCheck: now, lastActive: now.Add(-time.Minute)}
	if pool.needsProbeLocked(node, now) {
		t.Fatal("healthy node with fresh active probe should not be due")
	}
	pool.states[k].lastActive = now.Add(-31 * time.Minute)
	if !pool.needsProbeLocked(node, now) {
		t.Fatal("healthy node with expired active probe should be due")
	}
	// health_check_interval=0 时不能按健康检查周期复检健康节点。
	pool.states[k].lastActive = now.Add(-time.Minute)
	pool.states[k].lastCheck = now.Add(-31 * time.Minute)
	if pool.needsProbeLocked(node, now) {
		t.Fatal("health_check_interval=0 should not recheck healthy nodes by health interval")
	}
	// 不健康节点按 active 间隔限速；TLS 失败没有 lastActive，也不能每 tick 重试。
	pool.states[k] = &nodeState{known: true, healthy: false, lastCheck: now.Add(-time.Minute), lastActive: time.Time{}}
	if pool.needsProbeLocked(node, now) {
		t.Fatal("unhealthy node with fresh lastCheck should wait for the active probe interval")
	}
	pool.states[k].lastCheck = now.Add(-31 * time.Minute)
	if !pool.needsProbeLocked(node, now) {
		t.Fatal("unhealthy node with expired lastCheck should be due")
	}
}

func TestNeedsProbeHealthyUsesHealthInterval(t *testing.T) {
	pool := New(nil, 10*time.Minute, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.SetActiveProbeInterval(0)
	pool.SetProbeTargets([]model.ProbeTarget{{Channel: model.ChannelOpencode}})
	node := &dialToServer{label: "node-a", addr: "127.0.0.1:1"}
	k := stateKey{channel: model.ChannelOpencode, key: node.Key()}
	now := time.Now()
	pool.states[k] = &nodeState{known: true, healthy: true, lastCheck: now.Add(-9 * time.Minute)}
	if pool.needsProbeLocked(node, now) {
		t.Fatal("healthy node should not be due before health_check_interval")
	}
	pool.states[k].lastCheck = now.Add(-11 * time.Minute)
	if !pool.needsProbeLocked(node, now) {
		t.Fatal("healthy node should be due after health_check_interval")
	}
}

func TestNeedsProbeUnhealthyUsesHealthIntervalWhenActiveDisabled(t *testing.T) {
	pool := New(nil, 30*time.Minute, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	pool.SetActiveProbeInterval(0)
	pool.SetProbeTargets([]model.ProbeTarget{{Channel: model.ChannelOpencode}})
	node := &dialToServer{label: "node-a", addr: "127.0.0.1:1"}
	k := stateKey{channel: model.ChannelOpencode, key: node.Key()}
	now := time.Now()
	pool.states[k] = &nodeState{known: true, healthy: false, lastCheck: now.Add(-time.Minute)}
	if pool.needsProbeLocked(node, now) {
		t.Fatal("unhealthy TLS-only node should not be due on every tick")
	}
	pool.states[k].lastCheck = now.Add(-31 * time.Minute)
	if !pool.needsProbeLocked(node, now) {
		t.Fatal("unhealthy TLS-only node should be due after health_check_interval")
	}
}

func TestProbeNodeTunnelFailureAffectsAllChannels(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	node := &dialToServer{label: "dead", addr: addr}
	pool := New(nil, 0, 0, model.StrategyFillFirst, nil)
	t.Cleanup(pool.Shutdown)
	server := newProbeServer(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	pool.SetProbeTargets([]model.ProbeTarget{
		probeTargetForChannel(server, model.ChannelKilo, nil),
		probeTargetForChannel(server, model.ChannelOpencode, probeRequest()),
	})
	results := pool.probeNode(context.Background(), node)
	if len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	for _, r := range results {
		if r.healthy {
			t.Errorf("channel %s unexpectedly healthy on tunnel failure", r.channel)
		}
	}
}
