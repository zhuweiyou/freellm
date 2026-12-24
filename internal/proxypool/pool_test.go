package proxypool

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhuweiyou/freellm/internal/model"
)

func writeSubscription(t *testing.T, lines string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub.txt")
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func startTestPool(t *testing.T, path string, strategy model.Strategy) *Pool {
	t.Helper()
	pool := New([]string{path}, 0, 0, strategy, nil)
	// Unit tests do not dial real proxy nodes; skip the network probe.
	pool.skipProbe = true
	if err := pool.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Shutdown)
	return pool
}

// 本地 .txt 文件里是整段 base64 的 URI 列表（混合 http 与 vless）也要能加载。
func TestPoolLoadsBase64TxtSubscriptionFile(t *testing.T) {
	raw := "http://user:pass@127.0.0.1:8080\n" +
		"vless://11111111-1111-1111-1111-111111111111@example.com:443?encryption=none&security=tls&sni=example.com&type=tcp#jp"
	encoded := base64.StdEncoding.EncodeToString([]byte(raw))
	pool := startTestPool(t, writeSubscription(t, encoded), model.StrategyFillFirst)

	total, _, _, unknown := pool.Stats()
	if total != 2 || unknown != 2 {
		t.Fatalf("stats total=%d unknown=%d, want 2/2", total, unknown)
	}
	nodes := pool.Nodes("all")
	if len(nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(nodes))
	}
	kinds := map[string]int{}
	for _, n := range nodes {
		kinds[n.Kind]++
	}
	if kinds["http"] != 1 || kinds["vless"] != 1 {
		t.Errorf("kinds = %v, want http=1 vless=1", kinds)
	}
}

func TestPoolFillFirstAndCooldown(t *testing.T) {
	pool := startTestPool(t, writeSubscription(t, "127.0.0.1:9001\n127.0.0.1:9002\n"), model.StrategyFillFirst)

	first, err := pool.Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := pool.Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Key() != second.Key() {
		t.Fatalf("fill-first switched nodes: %s -> %s", first.Key(), second.Key())
	}

	pool.Report(first, 429)
	next, err := pool.Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if next.Key() == first.Key() {
		t.Fatalf("cooling node was selected again: %s", next.Key())
	}
}

func TestPoolRoundRobin(t *testing.T) {
	pool := startTestPool(t, writeSubscription(t, "127.0.0.1:9001\n127.0.0.1:9002\n"), model.StrategyRoundRobin)

	first, err := pool.Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := pool.Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Key() == second.Key() {
		t.Fatalf("round-robin selected the same node twice: %s", first.Key())
	}
}

func TestPoolStatsAndNodes(t *testing.T) {
	pool := startTestPool(t, writeSubscription(t, "127.0.0.1:9001\n127.0.0.1:9002\n"), model.StrategyFillFirst)

	total, healthy, cooling, unknown := pool.Stats()
	if total != 2 || healthy != 0 || cooling != 0 || unknown != 2 {
		t.Fatalf("initial stats = %d/%d/%d/%d", total, healthy, cooling, unknown)
	}

	node, err := pool.Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pool.RecordCall(node)
	pool.RecordCall(node)
	pool.Report(node, 200)
	total, healthy, _, unknown = pool.Stats()
	if total != 2 || healthy != 1 || unknown != 1 {
		t.Fatalf("stats after success = %d/%d/%d/%d", total, healthy, 0, unknown)
	}
	nodes := pool.Nodes("healthy")
	if len(nodes) != 1 {
		t.Fatalf("healthy nodes = %d, want 1", len(nodes))
	}
	if nodes[0].TotalCalls != 2 {
		t.Fatalf("total calls = %d, want 2", nodes[0].TotalCalls)
	}
}
