package parseutil

import (
	"encoding/base64"
	"testing"
)

func TestParsePortAndHashAndBool(t *testing.T) {
	if n, ok := ParsePort(" 8388 "); !ok || n != 8388 {
		t.Errorf("ParsePort = %d, %v", n, ok)
	}
	if _, ok := ParsePort("0"); ok {
		t.Error("port 0 should be invalid")
	}
	if _, ok := ParsePort("70000"); ok {
		t.Error("port 70000 should be invalid")
	}
	a1, a2, b := HashKey("a"), HashKey("a"), HashKey("b")
	if a1 == b || a1 != a2 {
		t.Error("HashKey unstable")
	}
	for s, want := range map[string]bool{"true": true, "1": true, "on": true, "false": false, "": false} {
		if got := BoolishText(s); got != want {
			t.Errorf("BoolishText(%q) = %v, want %v", s, got, want)
		}
	}
	if BoolishAny(true) != true || BoolishAny(float64(1)) != true || BoolishAny("yes") != true || BoolishAny(nil) != false {
		t.Error("BoolishAny wrong")
	}
	if AnyToString(float64(42)) != "42" || AnyToString("x") != "x" {
		t.Error("AnyToString wrong")
	}
}

func TestSplitCSVAndUnquote(t *testing.T) {
	parts := SplitCSV(`ss, host, 443, ws-headers="Host:a.com,X-Token:b"`)
	if len(parts) != 4 {
		t.Fatalf("parts = %#v", parts)
	}
	if parts[1] != "host" || parts[3] != `ws-headers=Host:a.com,X-Token:b` {
		t.Errorf("parts = %#v", parts)
	}
	if UnquoteValue(`"abc"`) != "abc" || UnquoteValue(`'abc'`) != "abc" || UnquoteValue("abc") != "abc" {
		t.Error("UnquoteValue wrong")
	}
	if got := SplitCommaList("h3, h2, "); len(got) != 2 || got[0] != "h3" || got[1] != "h2" {
		t.Errorf("SplitCommaList = %#v", got)
	}
	if FirstNonEmpty("", " ", "x") != "x" {
		t.Error("FirstNonEmpty wrong")
	}
}

func TestSplitHostPortAndBase64(t *testing.T) {
	if h, p, ok := SplitHostPortLoose("example.com:443"); !ok || h != "example.com" || p != "443" {
		t.Errorf("SplitHostPortLoose host:port = %q %q %v", h, p, ok)
	}
	if h, p, ok := SplitHostPortLoose("[2001:db8::1]:8443"); !ok || h != "2001:db8::1" || p != "8443" {
		t.Errorf("SplitHostPortLoose v6 = %q %q %v", h, p, ok)
	}
	if _, _, ok := SplitHostPortLoose("no-port"); ok {
		t.Error("SplitHostPortLoose should reject no-port")
	}
	raw := "hello:world"
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		got, ok := DecodeBase64Any(enc.EncodeToString([]byte(raw)))
		if !ok || got != raw {
			t.Errorf("DecodeBase64Any(%v) = %q, %v", enc, got, ok)
		}
	}
	if _, ok := DecodeBase64Any("!!!"); ok {
		t.Error("DecodeBase64Any should fail on invalid input")
	}
}
