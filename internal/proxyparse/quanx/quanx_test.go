package quanx

import (
	"encoding/base64"
	"strings"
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

const quanxTestConf = `
[general]
server_check_url = http://www.gstatic.com/generate_204

[server_local]
shadowsocks=1.2.3.4:8388, method=aes-256-gcm, password=pwd, tag=QX_SS
shadowsocksr=1.2.3.5:8388, method=aes-256-cfb, password=pwd, protocol=origin, obfs=plain, tag=QX_SSR
vmess=vmess.example.com:443, method=chacha20-ietf-poly1305, password=11111111-1111-1111-1111-111111111111, obfs=wss, obfs-host=cdn.example.com, obfs-uri=/ws, tls-host=cdn.example.com, tag=QX_VMESS
trojan=trojan.example.com:443, password=secret, tls-host=example.com, tag=QX_TROJAN
http=1.2.3.6:8080, username=user, password=pass, tag=QX_HTTP
socks5=1.2.3.7:1080, username=user, password=pass, tag=QX_SOCKS

[filter_local]
host, example.com, reject
`

func TestParseSubscriptionQuanXResource(t *testing.T) {
	nodes, skipped := func() ([]model.Dialer, int) {
		n, s, ok := Parse(quanxTestConf)
		if !ok {
			t.Fatal("quanx.Parse ok=false")
		}
		return n, s
	}()
	if skipped != 0 {
		t.Errorf("skipped = %d, want 0", skipped)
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
	for i, want := range []string{"QX_SS", "QX_SSR", "QX_VMESS", "QX_TROJAN", "QX_HTTP", "QX_SOCKS"} {
		if label := nodes[i].Label(); !strings.Contains(label, want) {
			t.Errorf("node[%d] label = %q, want contains %q", i, label, want)
		}
	}
}

func TestParseSubscriptionQuanXBase64AndSkipped(t *testing.T) {
	body := "[server_local]\nshadowsocks=1.2.3.4:8388, method=aes-256-gcm, password=pwd, tag=A\nsocks=1.2.3.5:1080, tag=Unsupported\n"
	decoded, err := base64.StdEncoding.DecodeString(base64.StdEncoding.EncodeToString([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	nodes, skipped, ok := Parse(string(decoded))
	if !ok {
		t.Fatal("quanx.Parse ok=false")
	}
	if len(nodes) != 1 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 1/1", len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "ss" {
		t.Errorf("kind = %q, want ss", kinds[0])
	}
}

func TestParseQuanXMoreBranches(t *testing.T) {
	body := strings.Join([]string{
		"[server_local]",
		"http=192.0.2.30:8443, username=u, password=p, over-tls=true, tls-host=proxy.example.com, tls-verification=false, tag=QX-HTTPS",
		"socks5=192.0.2.31:1080, username=u, password=p, over-tls=true, tls-verification=false, tag=QX-SOCKS-TLS",
		"trojan=192.0.2.32:443, password=secret, tls-host=t.example.com, tls-verification=false",
		"[server_remote]",
		"shadowsocks=192.0.2.33:8388, method=aes-256-gcm, password=pwd, tag=QX-REMOTE",
	}, "\n")
	nodes, skipped, ok := Parse(body)
	if !ok {
		t.Fatal("quanx.Parse ok=false")
	}
	if skipped != 0 {
		t.Errorf("skipped = %d, want 0", skipped)
	}
	wantKinds := []string{"http", "socks5", "trojan", "ss"}
	got := nodeKinds(nodes)
	if len(got) != len(wantKinds) {
		t.Fatalf("kinds = %v, want %v", got, wantKinds)
	}
	for i, want := range wantKinds {
		if got[i] != want {
			t.Errorf("node[%d] kind = %q, want %q", i, got[i], want)
		}
	}
	if label := nodes[2].Label(); !strings.Contains(label, "192.0.2.32:443") {
		t.Errorf("untagged node label = %q, want host:port fallback", label)
	}
}
