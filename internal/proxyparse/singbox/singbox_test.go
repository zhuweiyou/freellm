package singbox

import (
	"encoding/base64"
	"testing"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/entry"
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

const singboxTestDoc = `{
  "outbounds": [
    {"type": "selector", "tag": "select", "outbounds": ["socks", "direct"]},
    {"type": "direct", "tag": "direct"},
    {"type": "socks", "tag": "socks", "server": "1.2.3.4", "server_port": 1080, "username": "u", "password": "p"},
    {"type": "http", "tag": "http", "server": "1.2.3.5", "server_port": 8080, "username": "u", "password": "p"},
    {"type": "shadowsocks", "tag": "ss", "server": "ss.example.com", "server_port": 8388, "method": "aes-256-gcm", "password": "pwd"},
    {"type": "vmess", "tag": "vmess", "server": "vmess.example.com", "server_port": 443, "uuid": "11111111-1111-1111-1111-111111111111", "security": "auto", "alter_id": 0, "tls": {"enabled": true, "server_name": "vmess.example.com", "insecure": true}, "transport": {"type": "ws", "path": "/ws", "headers": {"Host": "cdn.example.com"}}},
    {"type": "vless", "tag": "vless", "server": "vless.example.com", "server_port": 443, "uuid": "11111111-1111-1111-1111-111111111111", "flow": "xtls-rprx-vision", "tls": {"enabled": true, "server_name": "vless.example.com"}},
    {"type": "trojan", "tag": "trojan", "server": "trojan.example.com", "server_port": 443, "password": "secret", "tls": {"enabled": true, "server_name": "trojan.example.com"}},
    {"type": "hysteria2", "tag": "hy2", "server": "hy2.example.com", "server_port": 443, "password": "secret", "tls": {"enabled": true, "server_name": "hy2.example.com"}},
    {"type": "tuic", "tag": "tuic", "server": "tuic.example.com", "server_port": 443, "uuid": "11111111-1111-1111-1111-111111111111", "password": "secret", "tls": {"enabled": true, "server_name": "tuic.example.com", "alpn": ["h3"]}},
    {"type": "wireguard", "tag": "wg", "server": "wg.example.com", "server_port": 51820}
  ]
}`

func TestParseSubscriptionSingBoxOutbounds(t *testing.T) {
	nodes, skipped := func() ([]model.Dialer, int) {
		n, s, ok := Parse(singboxTestDoc)
		if !ok {
			t.Fatal("singbox.Parse ok=false")
		}
		return n, s
	}()
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1 (wireguard)", skipped)
	}
	wantKinds := []string{"socks5", "http", "ss", "vmess", "vless", "trojan", "hysteria2", "tuic"}
	got := nodeKinds(nodes)
	if len(got) != len(wantKinds) {
		t.Fatalf("kinds = %v, want %v", got, wantKinds)
	}
	for i, want := range wantKinds {
		if got[i] != want {
			t.Errorf("node[%d] kind = %q, want %q", i, got[i], want)
		}
	}
	socks, ok := nodes[0].(*entry.Entry)
	if !ok || socks.Scheme != "socks5" || socks.Host != "1.2.3.4" || socks.Port != "1080" || socks.User != "u" || socks.Pass != "p" {
		t.Errorf("socks node = %#v", nodes[0])
	}
	httpEntry, ok := nodes[1].(*entry.Entry)
	if !ok || httpEntry.Scheme != "http" || httpEntry.Host != "1.2.3.5" {
		t.Errorf("http node = %#v", nodes[1])
	}
}

func TestParseSubscriptionSingBoxArrayAndBase64(t *testing.T) {
	body := `[{"type":"vless","tag":"v1","server":"vless.example.com","server_port":443,"uuid":"11111111-1111-1111-1111-111111111111","tls":{"enabled":true,"server_name":"vless.example.com"}}]`
	nodes, skipped, ok := Parse(body)
	if !ok {
		t.Fatal("singbox.Parse ok=false")
	}
	if len(nodes) != 1 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 1/0", len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "vless" {
		t.Errorf("kind = %q, want vless", kinds[0])
	}
	decoded, err := base64.StdEncoding.DecodeString(base64.StdEncoding.EncodeToString([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	nodes, skipped, ok = Parse(string(decoded))
	if !ok || len(nodes) != 1 || skipped != 0 {
		t.Fatalf("base64 decoded: ok=%v nodes=%d skipped=%d", ok, len(nodes), skipped)
	}
}
