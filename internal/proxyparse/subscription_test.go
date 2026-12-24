package proxyparse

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

func TestParseSubscriptionHTTPSAndSOCKS5HKeepEntryScheme(t *testing.T) {
	body := "https://user:pass@https.example.com:8443\nsocks5h://user:pass@socksh.example.com:1080\n"
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 2 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 2/0", len(nodes), skipped)
	}
	httpsEntry, ok := nodes[0].(*entry.Entry)
	if !ok || httpsEntry.Scheme != "https" || httpsEntry.Port != "8443" || httpsEntry.User != "user" || httpsEntry.Pass != "pass" {
		t.Errorf("https entry = %#v", nodes[0])
	}
	sockshEntry, ok := nodes[1].(*entry.Entry)
	if !ok || sockshEntry.Scheme != "socks5h" || sockshEntry.Port != "1080" {
		t.Errorf("socks5h entry = %#v", nodes[1])
	}
}

func TestParseSubscriptionBase64ClashYAML(t *testing.T) {
	body := `proxies:
  - name: b64-vless
    type: vless
    server: example.com
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    network: tcp
    tls: true
    servername: example.com
`
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	nodes, skipped := ParseSubscription([]byte(encoded))
	if len(nodes) != 1 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 1/0", len(nodes), skipped)
	}
	if k := nodeKinds(nodes); k[0] != "vless" {
		t.Errorf("kind = %q, want vless", k[0])
	}
	if label := nodes[0].Label(); label != "vless:b64-vless" {
		t.Errorf("label = %q", label)
	}
}

func TestParseSubscriptionSingBox(t *testing.T) {
	body := `{"outbounds":[{"type":"socks","server":"127.0.0.1","server_port":1080,"username":"u","password":"p"}]}`
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 1 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 1/0", len(nodes), skipped)
	}
	e, ok := nodes[0].(*entry.Entry)
	if !ok || e.Scheme != "socks5" || e.Host != "127.0.0.1" || e.Port != "1080" || e.User != "u" || e.Pass != "p" {
		t.Errorf("node = %#v", nodes[0])
	}
}

func TestParseSubscriptionBase64Variants(t *testing.T) {
	raw := "http://127.0.0.1:8080\nsocks5://127.0.0.1:1080"
	encodings := map[string]*base64.Encoding{
		"std":    base64.StdEncoding,
		"rawstd": base64.RawStdEncoding,
		"url":    base64.URLEncoding,
		"rawurl": base64.RawURLEncoding,
	}
	for name, enc := range encodings {
		t.Run(name, func(t *testing.T) {
			encoded := enc.EncodeToString([]byte(raw))
			nodes, skipped := ParseSubscription([]byte(encoded))
			if len(nodes) != 2 || skipped != 0 {
				t.Fatalf("nodes=%d skipped=%d, want 2/0", len(nodes), skipped)
			}
			if kinds := nodeKinds(nodes); kinds[0] != "http" || kinds[1] != "socks5" {
				t.Errorf("kinds = %v", kinds)
			}
		})
	}
}

func TestParseSubscriptionDispatchesAllFormats(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantKind string
	}{
		{"clash", "proxies:\n  - {name: c, type: http, server: 127.0.0.1, port: 8080}\n", "http"},
		{"surge", "[Proxy]\nA = ss, 1.2.3.4, 8388, encrypt-method=aes-256-gcm, password=pwd\n", "ss"},
		{"quanx", "[server_local]\nshadowsocks=1.2.3.4:8388, method=aes-256-gcm, password=pwd, tag=A\n", "ss"},
		{"singbox", `{"outbounds":[{"type":"socks","tag":"s","server":"1.2.3.4","server_port":1080}]}`, "socks5"},
		{"ssd", "ssd://" + base64.StdEncoding.EncodeToString([]byte(`{"airport":"A","servers":[{"server":"1.2.3.4","port":8388,"encryption":"aes-256-gcm","password":"pwd"}]}`)), "ss"},
		{"uri", "trojan://secret@t.example.com:443#t\n", "trojan"},
		{"plain", "127.0.0.1:8080:user:pass\n", "http"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes, _ := ParseSubscription([]byte(tc.body))
			if len(nodes) == 0 {
				t.Fatalf("no nodes parsed for %s", tc.name)
			}
			if kinds := nodeKinds(nodes); kinds[0] != tc.wantKind {
				t.Errorf("kind = %q, want %q", kinds[0], tc.wantKind)
			}
		})
	}
}
