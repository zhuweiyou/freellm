package surge

import (
	"os"
	"strings"
	"testing"
)

func TestParseSurgeFixtureFile(t *testing.T) {
	body, err := os.ReadFile("testdata/sample.conf")
	if err != nil {
		t.Fatal(err)
	}
	nodes, skipped, ok := Parse(string(body))
	if !ok {
		t.Fatal("surge.Parse ok=false")
	}
	// 13 个可解析节点；Chained（underlying-proxy）与 WG（wireguard）各计 1 skipped。
	if skipped != 2 {
		t.Errorf("skipped = %d, want 2", skipped)
	}
	wantKinds := []string{"ss", "ss", "vmess", "vless", "trojan", "hysteria2", "tuic", "snell", "anytls", "ssh", "http", "http", "socks5"}
	got := nodeKinds(nodes)
	if len(got) != len(wantKinds) {
		t.Fatalf("kinds = %v, want %v", got, wantKinds)
	}
	for i, want := range wantKinds {
		if got[i] != want {
			t.Errorf("node[%d] kind = %q, want %q", i, got[i], want)
		}
	}
	wantNames := []string{"SS-Obfs", "SS-ShadowTLS", "VMess-WS", "VLESS-Reality", "Trojan", "HY2", "TUIC", "Snell", "AnyTLS", "SSH", "HTTP-Proxy", "HTTPS-Proxy", "SOCKS5-TLS"}
	for i, want := range wantNames {
		if label := nodes[i].Label(); !strings.Contains(label, want) {
			t.Errorf("node[%d] label = %q, want contains %q", i, label, want)
		}
	}
}
