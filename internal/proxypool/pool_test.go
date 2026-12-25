package proxypool

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"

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

	first, err := pool.Take(context.Background(), model.ChannelOpencode)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pool.Take(context.Background(), model.ChannelOpencode)
	if err != nil {
		t.Fatal(err)
	}
	if first.Key() != second.Key() {
		t.Fatalf("fill-first switched nodes: %s -> %s", first.Key(), second.Key())
	}

	pool.Report(first, model.ChannelOpencode, 429)
	next, err := pool.Take(context.Background(), model.ChannelOpencode)
	if err != nil {
		t.Fatal(err)
	}
	if next.Key() == first.Key() {
		t.Fatalf("cooling node was selected again: %s", next.Key())
	}
}

func TestPoolRoundRobin(t *testing.T) {
	pool := startTestPool(t, writeSubscription(t, "127.0.0.1:9001\n127.0.0.1:9002\n"), model.StrategyRoundRobin)

	first, err := pool.Take(context.Background(), model.ChannelOpencode)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pool.Take(context.Background(), model.ChannelOpencode)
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

	node, err := pool.Take(context.Background(), model.ChannelOpencode)
	if err != nil {
		t.Fatal(err)
	}
	pool.RecordCall(node)
	pool.RecordCall(node)
	pool.Report(node, model.ChannelOpencode, 200)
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

func TestPoolReportIsolatesChannels(t *testing.T) {
	pool := New([]string{writeSubscription(t, "127.0.0.1:9001\n127.0.0.1:9002\n")}, 0, 0, model.StrategyFillFirst, nil)
	pool.skipProbe = true
	pool.SetProbeTargets([]model.ProbeTarget{
		{Channel: model.ChannelOpencode},
		{Channel: model.ChannelKilo},
	})
	if err := pool.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Shutdown)

	first, err := pool.Take(context.Background(), model.ChannelOpencode)
	if err != nil {
		t.Fatal(err)
	}
	pool.Report(first, model.ChannelOpencode, 429)
	cs := pool.ChannelStats()
	if cs[model.ChannelOpencode].Cooling != 1 || cs[model.ChannelKilo].Cooling != 0 {
		t.Fatalf("after opencode 429: opencode=%+v kilo=%+v", cs[model.ChannelOpencode], cs[model.ChannelKilo])
	}
	// 另一渠道不受影响：Take(kilo) 仍可拿到节点。
	if _, err := pool.Take(context.Background(), model.ChannelKilo); err != nil {
		t.Fatalf("Take(kilo) failed: %v", err)
	}
	// opencode 冷却后应换另一个节点。
	next, err := pool.Take(context.Background(), model.ChannelOpencode)
	if err != nil {
		t.Fatal(err)
	}
	if next.Key() == first.Key() {
		t.Fatalf("opencode picked cooling node again: %s", next.Key())
	}
	// kilo 成功只影响 kilo。
	pool.Report(first, model.ChannelKilo, 200)
	cs = pool.ChannelStats()
	if cs[model.ChannelKilo].Healthy != 1 || cs[model.ChannelOpencode].Healthy != 0 {
		t.Fatalf("after kilo 200: opencode=%+v kilo=%+v", cs[model.ChannelOpencode], cs[model.ChannelKilo])
	}
}

func TestRefreshPreservesExistingNodeProbeTimers(t *testing.T) {
	path := writeSubscription(t, "127.0.0.1:9001\n")
	pool := startTestPool(t, path, model.StrategyFillFirst)
	key := pool.entries[0].Key()
	k := stateKey{channel: model.ChannelOpencode, key: key}
	lastActive := time.Now().Add(-5 * time.Minute)
	lastCheck := time.Now().Add(-2 * time.Minute)
	pool.mu.Lock()
	pool.states[k] = &nodeState{known: true, healthy: true, lastActive: lastActive, lastCheck: lastCheck}
	pool.mu.Unlock()

	if err := os.WriteFile(path, []byte("127.0.0.1:9001\n127.0.0.1:9002\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pool.refreshSubscription(context.Background())

	pool.mu.Lock()
	st := pool.states[k]
	pool.mu.Unlock()
	if st == nil || !st.healthy {
		t.Fatalf("existing node state after refresh = %+v", st)
	}
	if !st.lastActive.Equal(lastActive) || !st.lastCheck.Equal(lastCheck) {
		t.Fatalf("probe timers changed across refresh: active=%s check=%s", st.lastActive, st.lastCheck)
	}
}

func TestRefreshRequiresHealthyForEveryChannel(t *testing.T) {
	path := writeSubscription(t, "127.0.0.1:9001\n")
	pool := New([]string{path}, 0, 0, model.StrategyFillFirst, nil)
	pool.skipProbe = true
	pool.SetProbeTargets([]model.ProbeTarget{
		{Channel: model.ChannelOpencode},
		{Channel: model.ChannelKilo},
	})
	if err := pool.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Shutdown)

	node := pool.entries[0]
	key := node.Key()
	pool.mu.Lock()
	pool.states[stateKey{channel: model.ChannelOpencode, key: key}] = &nodeState{healthy: true, known: true}
	pool.states[stateKey{channel: model.ChannelKilo, key: key}] = &nodeState{known: true}
	pool.mu.Unlock()

	if err := os.WriteFile(path, []byte("127.0.0.1:9001\n127.0.0.1:9002\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// kilo 下没有健康节点（新增节点 skipProbe 不能探测）→ 保留旧池。
	pool.refreshSubscription(context.Background())
	if len(pool.entries) != 1 {
		t.Fatalf("refresh should keep old pool when one channel has 0 healthy, got %d entries", len(pool.entries))
	}

	// 让 kilo 也有健康节点后，刷新应切换到 2 个节点。
	pool.mu.Lock()
	pool.states[stateKey{channel: model.ChannelKilo, key: key}] = &nodeState{healthy: true, known: true}
	pool.mu.Unlock()
	pool.refreshSubscription(context.Background())
	if len(pool.entries) != 2 {
		t.Fatalf("refresh should switch after all channels healthy, got %d entries", len(pool.entries))
	}
	cs := pool.ChannelStats()
	if cs[model.ChannelOpencode].Healthy < 1 || cs[model.ChannelKilo].Healthy < 1 {
		t.Fatalf("channel stats after refresh = %+v", cs)
	}
}
