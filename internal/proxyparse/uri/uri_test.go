package uri

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/entry"
)

func parseURI(t *testing.T, body string) ([]model.Dialer, int) {
	t.Helper()
	nodes, skipped, ok := Parse(body)
	if !ok {
		t.Fatalf("uri.Parse ok=false for %q", body)
	}
	return nodes, skipped
}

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

	nodes, skipped := parseURI(t, encoded)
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
			nodes, skipped := parseURI(t, body)
			if skipped != 0 || len(nodes) != 3 {
				t.Fatalf("nodes=%d skipped=%d, want 3/0", len(nodes), skipped)
			}
			httpEntry, ok := nodes[0].(*entry.Entry)
			if !ok || httpEntry.Scheme != "http" || httpEntry.User != "user" || httpEntry.Pass != "pass" {
				t.Errorf("http entry = %#v", nodes[0])
			}
			socksEntry, ok := nodes[1].(*entry.Entry)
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
	nodes, skipped := parseURI(t, body)
	if len(nodes) != 1 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 1/1", len(nodes), skipped)
	}
	if got := nodeKinds(nodes); got[0] != "trojan" {
		t.Errorf("kind = %q, want trojan", got[0])
	}
}

func TestParseSubscriptionInvalidV2RayURIs(t *testing.T) {
	nodes, skipped := parseURI(t, "vless://bad\n")
	if len(nodes) != 0 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 0/1", len(nodes), skipped)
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
			nodes, skipped := parseURI(t, tc.uri)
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
	nodes, skipped := parseURI(t, body)
	if len(nodes) != 1 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 1/1", len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "trojan" {
		t.Errorf("kind = %q, want trojan", kinds[0])
	}
}

func TestParseSubscriptionLegacySSVariants(t *testing.T) {
	plain := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:pass@ss-legacy.example.com:8388"))
	padded := "ss://" + plain + "#legacy-pad"
	nodes, skipped := parseURI(t, padded)
	if len(nodes) != 1 || skipped != 0 {
		t.Fatalf("padded legacy: nodes=%d skipped=%d, want 1/0", len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "ss" {
		t.Errorf("kind = %q, want ss", kinds[0])
	}
	if label := nodes[0].Label(); !strings.Contains(label, "legacy-pad") {
		t.Errorf("label = %q, want contains legacy-pad", label)
	}

	// 标准 base64 里含 '/' 的 legacy 输入，确认不会被 URL 解析截断。
	raw := "aes-256-gcm:p2?LYfs@ss-slash.example.com:8388"
	enc := base64.StdEncoding.EncodeToString([]byte(raw))
	if !strings.Contains(enc, "/") {
		t.Fatalf("fixture base64 %q has no '/'", enc)
	}
	uri := "ss://" + enc + "#legacy-slash"
	nodes, skipped = parseURI(t, uri)
	if len(nodes) != 1 || skipped != 0 {
		t.Fatalf("slash legacy: nodes=%d skipped=%d, want 1/0", len(nodes), skipped)
	}
	if label := nodes[0].Label(); !strings.Contains(label, "legacy-slash") {
		t.Errorf("label = %q, want contains legacy-slash", label)
	}
}

func TestParseMoreKernelProtocols(t *testing.T) {
	ssrBody := "1.2.3.4:8388:origin:aes-256-cfb:plain:" +
		base64.RawURLEncoding.EncodeToString([]byte("pwd")) +
		"/?remarks=" + base64.RawURLEncoding.EncodeToString([]byte("ssr-node"))
	cases := []struct {
		name     string
		uri      string
		wantKind string
		wantName string
	}{
		{
			name:     "ssr",
			uri:      "ssr://" + base64.RawURLEncoding.EncodeToString([]byte(ssrBody)),
			wantKind: "ssr",
			wantName: "ssr-node",
		},
		{
			name:     "hysteria2 realm",
			uri:      "hy2+realm://TOKEN@realm.example.com:443/REALM?stun=stun.example.com:3478&sni=realm.example.com#realm-node",
			wantKind: "hysteria2",
			wantName: "realm-node",
		},
		{
			name:     "mieru",
			uri:      "mierus://user:pass@mieru.example.com?port=2999&protocol=TCP&profile=mieru-node",
			wantKind: "mieru",
			wantName: "mieru-node",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes, skipped := parseURI(t, tc.uri)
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
