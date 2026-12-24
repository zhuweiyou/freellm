package proxyparse

import (
	"encoding/base64"
	"testing"
)

func TestParseSubscriptionClashYAML(t *testing.T) {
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
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 2 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 2/0", len(nodes), skipped)
	}
	kinds := nodeKinds(nodes)
	if kinds[0] != "http" || kinds[1] != "vless" {
		t.Errorf("kinds = %v, want [http vless]", kinds)
	}
	if nodes[0].Label() != "http:clash-http" || nodes[1].Label() != "vless:clash-vless" {
		t.Errorf("labels = %q/%q", nodes[0].Label(), nodes[1].Label())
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

func TestParseSubscriptionClashSkipsDialerProxy(t *testing.T) {
	body := `proxies:
  - name: chained
    type: http
    server: 127.0.0.1
    port: 8080
    dialer-proxy: another
`
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 0 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 0/1", len(nodes), skipped)
	}
}

func TestParseSubscriptionSingBox(t *testing.T) {
	body := `{"outbounds":[{"type":"socks","server":"127.0.0.1","server_port":1080,"username":"u","password":"p"}]}`
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 1 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 1/0", len(nodes), skipped)
	}
	e, ok := nodes[0].(*Entry)
	if !ok || e.Scheme != "socks5" || e.Host != "127.0.0.1" || e.Port != "1080" || e.User != "u" || e.Pass != "p" {
		t.Errorf("node = %#v", nodes[0])
	}
}

func TestParseSubscriptionPlainText(t *testing.T) {
	body := "127.0.0.1:8080:user:pass\n127.0.0.2:3128\n"
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 2 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 2/0", len(nodes), skipped)
	}
	first, ok := nodes[0].(*Entry)
	if !ok || first.Scheme != "http" || first.Host != "127.0.0.1" || first.User != "user" || first.Pass != "pass" {
		t.Errorf("first node = %#v", nodes[0])
	}
	second, ok := nodes[1].(*Entry)
	if !ok || second.Host != "127.0.0.2" || second.Port != "3128" || second.User != "" {
		t.Errorf("second node = %#v", nodes[1])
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
