package clash

import (
	"testing"

	"github.com/zhuweiyou/freellm/internal/model"
)

func nodeKinds(nodes []model.Dialer) []string {
	kinds := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if k, ok := n.(interface{ Kind() string }); ok {
			kinds = append(kinds, k.Kind())
		} else {
			kinds = append(kinds, "")
		}
	}
	return kinds
}

func TestParseClashYAML(t *testing.T) {
	body := `proxies:
  - name: clash-http
    type: http
    server: 127.0.0.1
    port: 8080
    username: u
    password: p
  - name: clash-vless
    type: vless
    server: example.com
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    network: tcp
    tls: true
    servername: example.com
`
	nodes, skipped, ok := Parse(body)
	if !ok || len(nodes) != 2 || skipped != 0 {
		t.Fatalf("ok=%v nodes=%d skipped=%d, want true/2/0", ok, len(nodes), skipped)
	}
	kinds := nodeKinds(nodes)
	if kinds[0] != "http" || kinds[1] != "vless" {
		t.Errorf("kinds = %v, want [http vless]", kinds)
	}
	if nodes[0].Label() != "http:clash-http" || nodes[1].Label() != "vless:clash-vless" {
		t.Errorf("labels = %q/%q", nodes[0].Label(), nodes[1].Label())
	}
}

func TestParseClashSkipsDialerProxy(t *testing.T) {
	body := `proxies:
  - name: chained
    type: http
    server: 127.0.0.1
    port: 8080
    dialer-proxy: another
`
	nodes, skipped, ok := Parse(body)
	if !ok || len(nodes) != 0 || skipped != 1 {
		t.Fatalf("ok=%v nodes=%d skipped=%d, want true/0/1", ok, len(nodes), skipped)
	}
}
