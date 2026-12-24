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
