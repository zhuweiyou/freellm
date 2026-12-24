package ssd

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

func TestParseSubscriptionSSD(t *testing.T) {
	doc := `{"airport":"TestAir","port":8388,"encryption":"aes-256-gcm","password":"pwd","servers":[` +
		`{"server":"1.2.3.4","port":8388,"remarks":"ssd-a"},` +
		`{"server":"1.2.3.5","encryption":"chacha20-ietf-poly1305","password":"pwd2","remarks":"ssd-b"}]}`
	body := "ssd://" + base64.StdEncoding.EncodeToString([]byte(doc))
	nodes, skipped := func() ([]model.Dialer, int) {
		n, s, ok := Parse(body)
		if !ok {
			t.Fatal("ssd.Parse ok=false")
		}
		return n, s
	}()
	if len(nodes) != 2 || skipped != 0 {
		t.Fatalf("nodes=%d skipped=%d, want 2/0", len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "ss" || kinds[1] != "ss" {
		t.Errorf("kinds = %v, want ss/ss", kinds)
	}
	if label := nodes[0].Label(); !strings.Contains(label, "ssd-a") {
		t.Errorf("label = %q, want contains ssd-a", label)
	}
	if label := nodes[1].Label(); !strings.Contains(label, "ssd-b") {
		t.Errorf("label = %q, want contains ssd-b", label)
	}
}

func TestParseSubscriptionSSDSkipsInvalidServer(t *testing.T) {
	doc := `{"airport":"TestAir","port":8388,"encryption":"aes-256-gcm","password":"pwd","servers":[` +
		`{"server":"","port":8388,"remarks":"bad"},` +
		`{"server":"1.2.3.4","remarks":"ok"}]}`
	body := "ssd://" + base64.StdEncoding.EncodeToString([]byte(doc))
	nodes, skipped := func() ([]model.Dialer, int) {
		n, s, ok := Parse(body)
		if !ok {
			t.Fatal("ssd.Parse ok=false")
		}
		return n, s
	}()
	if len(nodes) != 1 || skipped != 1 {
		t.Fatalf("nodes=%d skipped=%d, want 1/1", len(nodes), skipped)
	}
}

func TestParseSSDPluginsAndDefaults(t *testing.T) {
	doc := `{
  "airport": "TestAir",
  "port": 8388,
  "encryption": "aes-256-gcm",
  "password": "pwd",
  "udp": true,
  "servers": [
    {"server": "192.0.2.1", "remarks": "obfs", "plugin": "obfs-local", "plugin_options": "obfs=http;obfs-host=cdn.example.com"},
    {"server": "192.0.2.2", "remarks": "v2ray", "plugin": "v2ray-plugin", "plugin_options": "mode=websocket;tls;host=cdn.example.com;path=/ws"}
  ]
}`
	nodes, skipped, ok := Parse(encodeSSD(doc))
	if !ok || len(nodes) != 2 || skipped != 0 {
		t.Fatalf("ok=%v nodes=%d skipped=%d, want true/2/0", ok, len(nodes), skipped)
	}
	if kinds := nodeKinds(nodes); kinds[0] != "ss" || kinds[1] != "ss" {
		t.Errorf("kinds = %v", kinds)
	}
}

func TestParseSSDErrorsAndUnsupportedPlugin(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"bad base64", "ssd://!!!", 1},
		{"bad json", "ssd://" + base64.StdEncoding.EncodeToString([]byte("not json")), 1},
		{"unsupported plugin", encodeSSD(`{"servers":[{"server":"192.0.2.1","port":8388,"encryption":"aes-256-gcm","password":"pwd","plugin":"unknown-plugin"}]}`), 1},
		{"empty servers", encodeSSD(`{"servers":[]}`), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes, skipped, ok := Parse(tc.body)
			if !ok {
				t.Fatal("ssd.Parse ok=false")
			}
			if len(nodes) != 0 || skipped != tc.want {
				t.Fatalf("nodes=%d skipped=%d, want 0/%d", len(nodes), skipped, tc.want)
			}
		})
	}
}

func encodeSSD(doc string) string {
	return "ssd://" + base64.StdEncoding.EncodeToString([]byte(doc))
}
