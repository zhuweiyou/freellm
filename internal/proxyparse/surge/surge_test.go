package surge

import (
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

func mustParse(t *testing.T, body string) ([]model.Dialer, int) {
	t.Helper()
	nodes, skipped, ok := Parse(body)
	if !ok {
		t.Fatalf("surge.Parse ok=false")
	}
	return nodes, skipped
}

const surgeTestConf = `
[General]
loglevel = notify

[Proxy]
SS1 = ss, ss.example.com, 8388, encrypt-method=aes-256-gcm, password=pwd, udp-relay=true, obfs=http, obfs-host=example.com
VMESS1 = vmess, vmess.example.com, 443, username=11111111-1111-1111-1111-111111111111, tls=true, ws=true, ws-path=/ws, ws-headers=Host:cdn.example.com|X-Token:abc, sni=example.com
VLESS1 = vless, vless.example.com, 443, username=11111111-1111-1111-1111-111111111111, tls=true, sni=example.com, flow=xtls-rprx-vision, ws=true, ws-path=/vl
TROJAN1 = trojan, trojan.example.com, 443, password=secret, sni=example.com
HY2 = hysteria2, hy2.example.com, 443, password=secret, sni=example.com
HTTP1 = http, 1.2.3.4, 8080, user, pass
HTTPS1 = https, 1.2.3.5, 8443, user, pass, sni=example.com
SOCKS1 = socks5, 1.2.3.6, 1080, user, pass
SNELL1 = snell, 1.2.3.7, 8000, psk=pwd, version=5
ANYTLS1 = anytls, anytls.example.com, 443, password=secret, sni=example.com
TUIC1 = tuic-v5, tuic.example.com, 443, uuid=11111111-1111-1111-1111-111111111111, password=secret, sni=example.com
WG1 = wireguard, section-name=wg1

[Proxy Group]
Proxy = select, SS1, VMESS1, DIRECT

[Rule]
DOMAIN-SUFFIX,example.com,Proxy
`

func TestParseSubscriptionSurgeConf(t *testing.T) {
	nodes, skipped := mustParse(t, surgeTestConf)
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1 (wireguard)", skipped)
	}
	wantKinds := []string{"ss", "vmess", "vless", "trojan", "hysteria2", "http", "http", "socks5", "snell", "anytls", "tuic"}
	gotKinds := nodeKinds(nodes)
	if len(gotKinds) != len(wantKinds) {
		t.Fatalf("kinds = %v (len %d), want %v", gotKinds, len(gotKinds), wantKinds)
	}
	for i, want := range wantKinds {
		if gotKinds[i] != want {
			t.Errorf("node[%d] kind = %q, want %q", i, gotKinds[i], want)
		}
	}
	wantNames := []string{"SS1", "VMESS1", "VLESS1", "TROJAN1", "HY2", "HTTP1", "HTTPS1", "SOCKS1", "SNELL1", "ANYTLS1", "TUIC1"}
	for i, want := range wantNames {
		if label := nodes[i].Label(); !strings.Contains(label, want) {
			t.Errorf("node[%d] label = %q, want contains %q", i, label, want)
		}
	}
}

func TestParseSubscriptionSurgeRawLines(t *testing.T) {
	body := "A = ss, 1.2.3.4, 8388, encrypt-method=aes-256-gcm, password=pwd\n" +
		"B = trojan, trojan.example.com, 443, password=secret\n"
	nodes, skipped := mustParse(t, body)
	if len(nodes) != 2 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 2/0", len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "ss" || kinds[1] != "trojan" {
		t.Errorf("kinds = %v", kinds)
	}
}

func TestParseSurgeMoreBranches(t *testing.T) {
	body := strings.Join([]string{
		"Custom = custom, legacy.example.com, 8388, aes-256-gcm, pwd, https://example.com/module.js, obfs=http, obfs-host=cdn.example.com",
		"VLESS-GRPC = vless, vless.example.com, 443, username=11111111-1111-1111-1111-111111111111, tls=true, sni=vless.example.com, grpc=true, grpc-service-name=svc",
		"VLESS-XHTTP = vless, vless.example.com, 443, username=11111111-1111-1111-1111-111111111111, tls=true, sni=vless.example.com, xhttp=true, xhttp-path=/xh, xhttp-host=cdn.example.com, xhttp-mode=auto",
		"VMESS-UP = vmess, vmess.example.com, 443, username=11111111-1111-1111-1111-111111111111, ws=true, ws-http-upgrade=true, ws-path=/up, tls=true, sni=cdn.example.com",
		"SS-BAD-SHADOWTLS = ss, 192.0.2.20, 8388, encrypt-method=aes-256-gcm, password=pwd, shadow-tls-sni=www.example.com",
		"QUOTED = vmess, q.example.com, 443, username=11111111-1111-1111-1111-111111111111, ws-headers=\"Host:a.com, b\"",
	}, "\n")
	nodes, skipped, ok := Parse(body)
	if !ok {
		t.Fatal("surge.Parse ok=false")
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1", skipped)
	}
	wantKinds := []string{"ss", "vless", "vless", "vmess", "vmess"}
	got := nodeKinds(nodes)
	if len(got) != len(wantKinds) {
		t.Fatalf("kinds = %v, want %v", got, wantKinds)
	}
	for i, want := range wantKinds {
		if got[i] != want {
			t.Errorf("node[%d] kind = %q, want %q", i, got[i], want)
		}
	}
}
