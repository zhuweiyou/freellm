package proxyparse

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

// 回归：base64 字母表本身含 '/'，旧的 ContainsAny(compact, "://") 会把它误判
// 成 URL 而不解码。
func TestParseContentBase64WithSlash(t *testing.T) {
	encoded := "aHR0cDovLzEyNy4wLjAuMTo4MDgwCnNvY2tzNTovLzEyNy4wLjAuMToxMDgwCiMgbjEwIGE/fg=="
	if !strings.Contains(encoded, "/") {
		t.Fatal("fixture base64 does not contain '/', regression not covered")
	}
	entries, skipped := ParseContent(encoded)
	if len(entries) != 2 || skipped != 0 {
		t.Fatalf("ParseContent entries=%d skipped=%d, want 2/0", len(entries), skipped)
	}
	if entries[0].Scheme != "http" || entries[1].Scheme != "socks5" {
		t.Errorf("schemes = %q/%q", entries[0].Scheme, entries[1].Scheme)
	}
}

func TestParseSubscriptionBase64V2RayURIs(t *testing.T) {
	raw := strings.Join([]string{
		"vless://11111111-1111-1111-1111-111111111111@vless.example.com:443?encryption=none&security=tls&sni=vless.example.com&fp=chrome&type=tcp#vless-jp",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"vmess-us","add":"vmess.example.com","port":"443","id":"11111111-1111-1111-1111-111111111111","aid":"0","scy":"auto","net":"ws","type":"none","host":"cdn.example.com","path":"/ws","tls":"tls","sni":"cdn.example.com"}`)),
		"trojan://secret@trojan.example.com:443?sni=trojan.example.com&type=tcp#trojan-sg",
		"hysteria2://secret@hy2.example.com:443?sni=hy2.example.com#hy2-us",
		"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:password")) + "@ss.example.com:8388#ss-jp",
		"anytls://secret@anytls.example.com:443?sni=anytls.example.com#anytls-hk",
	}, "\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(raw))

	nodes, skipped := ParseSubscription([]byte(encoded))
	if skipped != 0 {
		t.Errorf("skipped = %d, want 0", skipped)
	}
	wantKinds := []string{"vless", "vmess", "trojan", "hysteria2", "ss", "anytls"}
	gotKinds := nodeKinds(nodes)
	if len(gotKinds) != len(wantKinds) {
		t.Fatalf("kinds = %v, want %v", gotKinds, wantKinds)
	}
	for i, want := range wantKinds {
		if gotKinds[i] != want {
			t.Errorf("node[%d] kind = %q, want %q", i, gotKinds[i], want)
		}
	}
	for i, want := range []string{"vless-jp", "vmess-us", "trojan-sg", "hy2-us", "ss-jp", "anytls-hk"} {
		if label := nodes[i].Label(); !strings.Contains(label, want) {
			t.Errorf("node[%d] label = %q, want contains %q", i, label, want)
		}
	}
}

func TestParseSubscriptionMixedURIsKeepsCredentials(t *testing.T) {
	raw := strings.Join([]string{
		"http://user:pass@http.example.com:8080",
		"socks5://user:pass@127.0.0.1:1080",
		"trojan://secret@trojan.example.com:443?sni=trojan.example.com#trojan-sg",
	}, "\n")
	for name, body := range map[string]string{
		"plaintext": raw,
		"base64":    base64.StdEncoding.EncodeToString([]byte(raw)),
	} {
		t.Run(name, func(t *testing.T) {
			nodes, skipped := ParseSubscription([]byte(body))
			if skipped != 0 || len(nodes) != 3 {
				t.Fatalf("nodes=%d skipped=%d, want 3/0", len(nodes), skipped)
			}
			httpEntry, ok := nodes[0].(*Entry)
			if !ok || httpEntry.Scheme != "http" || httpEntry.User != "user" || httpEntry.Pass != "pass" {
				t.Errorf("http entry = %#v", nodes[0])
			}
			socksEntry, ok := nodes[1].(*Entry)
			if !ok || socksEntry.Scheme != "socks5" || socksEntry.User != "user" || socksEntry.Pass != "pass" {
				t.Errorf("socks entry = %#v", nodes[1])
			}
			if k := nodeKinds(nodes); k[2] != "trojan" {
				t.Errorf("third node kind = %q, want trojan", k[2])
			}
		})
	}
}

func TestParseSubscriptionSkipsUnsupportedV2RayURI(t *testing.T) {
	body := "foo://unknown.example.com:1234\ntrojan://secret@trojan.example.com:443#trojan-sg\n"
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 1 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 1/1", len(nodes), skipped)
	}
	if got := nodeKinds(nodes); got[0] != "trojan" {
		t.Errorf("kind = %q, want trojan", got[0])
	}
}

func TestParseSubscriptionInvalidV2RayURIs(t *testing.T) {
	nodes, skipped := ParseSubscription([]byte("vless://bad\n"))
	if len(nodes) != 0 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 0/1", len(nodes), skipped)
	}
}

func TestParseSubscriptionHTTPSAndSOCKS5HKeepEntryScheme(t *testing.T) {
	body := "https://user:pass@https.example.com:8443\nsocks5h://user:pass@socksh.example.com:1080\n"
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 2 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 2/0", len(nodes), skipped)
	}
	httpsEntry, ok := nodes[0].(*Entry)
	if !ok || httpsEntry.Scheme != "https" || httpsEntry.Port != "8443" || httpsEntry.User != "user" || httpsEntry.Pass != "pass" {
		t.Errorf("https entry = %#v", nodes[0])
	}
	sockshEntry, ok := nodes[1].(*Entry)
	if !ok || sockshEntry.Scheme != "socks5h" || sockshEntry.Port != "1080" {
		t.Errorf("socks5h entry = %#v", nodes[1])
	}
}

func TestParseSubscriptionMoreV2RaySchemes(t *testing.T) {
	cases := []struct {
		name     string
		uri      string
		wantKind string
		wantName string
	}{
		{
			name:     "vmess xray uri",
			uri:      "vmess://11111111-1111-1111-1111-111111111111@vmess-uri.example.com:443?encryption=auto&type=ws&path=/ws&host=cdn.example.com&tls=tls&sni=cdn.example.com&security=auto#vmess-uri",
			wantKind: "vmess",
			wantName: "vmess-uri",
		},
		{
			name:     "hy2 alias",
			uri:      "hy2://secret@hy2.example.com:443?sni=hy2.example.com#hy2-alias",
			wantKind: "hysteria2",
			wantName: "hy2-alias",
		},
		{
			name:     "hysteria v1",
			uri:      "hysteria://hysteria.example.com:443?auth=secret&peer=hysteria.example.com&upmbps=10&downmbps=50#hy1",
			wantKind: "hysteria",
			wantName: "hy1",
		},
		{
			name:     "tuic",
			uri:      "tuic://11111111-1111-1111-1111-111111111111:secret@tuic.example.com:443?congestion_control=bbr&alpn=h3&sni=tuic.example.com#tuic-us",
			wantKind: "tuic",
			wantName: "tuic-us",
		},
		{
			name:     "ss legacy unpadded",
			uri:      "ss://YWVzLTI1Ni1nY206cGFzc3dvcmRAc3MtbGVnYWN5LmV4YW1wbGUuY29tOjgzODg#ss-legacy",
			wantKind: "ss",
			wantName: "ss-legacy",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes, skipped := ParseSubscription([]byte(tc.uri))
			if len(nodes) != 1 || skipped != 0 {
				t.Fatalf("nodes=%d skipped=%d, want 1/0", len(nodes), skipped)
			}
			if got := nodeKinds(nodes)[0]; got != tc.wantKind {
				t.Errorf("kind = %q, want %q", got, tc.wantKind)
			}
			if label := nodes[0].Label(); !strings.Contains(label, tc.wantName) {
				t.Errorf("label = %q, want contains %q", label, tc.wantName)
			}
		})
	}
}

func TestParseSubscriptionSkipsMalformedLineAmongValid(t *testing.T) {
	body := "vless://bad\ntrojan://secret@trojan.example.com:443#trojan-sg\n"
	nodes, skipped := ParseSubscription([]byte(body))
	if len(nodes) != 1 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 1/1", len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "trojan" {
		t.Errorf("kind = %q, want trojan", kinds[0])
	}
}
