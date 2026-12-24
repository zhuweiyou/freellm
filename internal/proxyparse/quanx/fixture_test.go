package quanx

import (
	"os"
	"strings"
	"testing"
)

func TestParseQuanXFixtureFile(t *testing.T) {
	body, err := os.ReadFile("testdata/sample.conf")
	if err != nil {
		t.Fatal(err)
	}
	nodes, skipped, ok := Parse(string(body))
	if !ok {
		t.Fatal("quanx.Parse ok=false")
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1 (socks unsupported)", skipped)
	}
	wantKinds := []string{"ss", "ssr", "vmess", "trojan", "http", "socks5"}
	got := nodeKinds(nodes)
	if len(got) != len(wantKinds) {
		t.Fatalf("kinds = %v, want %v", got, wantKinds)
	}
	for i, want := range wantKinds {
		if got[i] != want {
			t.Errorf("node[%d] kind = %q, want %q", i, got[i], want)
		}
	}
	wantNames := []string{"QX-SS", "QX-SSR", "QX-VMess", "QX-Trojan", "QX-HTTP", "QX-SOCKS5"}
	for i, want := range wantNames {
		if label := nodes[i].Label(); !strings.Contains(label, want) {
			t.Errorf("node[%d] label = %q, want contains %q", i, label, want)
		}
	}
}
