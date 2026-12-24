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
		Addr:       server.Listener.Addr().String(),
		ServerName: host,
		Insecure:   true,
		Active:     active,
	}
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

			healthy, _ := pool.probeNode(context.Background(), node)
			if healthy != tc.wantHealth {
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

	healthy, _ := pool.probeNode(context.Background(), node)
	if !healthy {
		t.Fatal("TLS-only target reported unhealthy")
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
	pool.SetProbeTargets([]model.ProbeTarget{probeTargetFor(server, probeRequest())})

	if healthy := pool.probeBatch([]model.Dialer{node}, false); healthy != 0 {
		t.Fatalf("probeBatch healthy = %d, want 0", healthy)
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

			healthy, _ := pool.probeNode(context.Background(), node)
			if healthy != tc.wantHealth {
				t.Fatalf("probeNode healthy = %v, want %v", healthy, tc.wantHealth)
			}
			if got := rt.calls.Load(); got != 1 {
				t.Fatalf("target transport calls = %d, want 1", got)
			}
		})
	}
}
