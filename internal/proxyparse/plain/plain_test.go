package plain

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseContentPlainAndURI(t *testing.T) {
	content := "127.0.0.1:8080:user:pass\nsocks5://u:p@127.0.0.1:1080\n# comment\n"
	entries, skipped := parseContent(content)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, skipped = %d, want 2/0", len(entries), skipped)
	}
	if entries[0].Scheme != "http" || entries[0].Host != "127.0.0.1" || entries[0].Port != "8080" {
		t.Errorf("plain entry = %+v", entries[0])
	}
	if entries[0].User != "user" || entries[0].Pass != "pass" {
		t.Errorf("plain credentials = %+v", entries[0])
	}
	if entries[1].Scheme != "socks5" || entries[1].Host != "127.0.0.1" || entries[1].Port != "1080" {
		t.Errorf("uri entry = %+v", entries[1])
	}
}

func TestParseContentBase64(t *testing.T) {
	raw := "http://127.0.0.1:8080\nsocks5://127.0.0.1:1080"
	encoded := base64.StdEncoding.EncodeToString([]byte(raw))
	entries, skipped := parseContent(encoded)
	if len(entries) != 2 || skipped != 0 {
		t.Fatalf("entries = %d, skipped = %d", len(entries), skipped)
	}
	if entries[0].Scheme != "http" || entries[1].Scheme != "socks5" {
		t.Errorf("schemes = %q/%q", entries[0].Scheme, entries[1].Scheme)
	}
}

// 回归：base64 字母表本身含 '/'，旧的 ContainsAny(compact, "://") 会把它误判
// 成 URL 而不解码。
func TestParseContentBase64WithSlash(t *testing.T) {
	encoded := "aHR0cDovLzEyNy4wLjAuMTo4MDgwCnNvY2tzNTovLzEyNy4wLjAuMToxMDgwCiMgbjEwIGE/fg=="
	if !strings.Contains(encoded, "/") {
		t.Fatal("fixture base64 does not contain '/', regression not covered")
	}
	entries, skipped := parseContent(encoded)
	if len(entries) != 2 || skipped != 0 {
		t.Fatalf("ParseContent entries=%d skipped=%d, want 2/0", len(entries), skipped)
	}
	if entries[0].Scheme != "http" || entries[1].Scheme != "socks5" {
		t.Errorf("schemes = %q/%q", entries[0].Scheme, entries[1].Scheme)
	}
}

func TestParseContentPlainText(t *testing.T) {
	body := "127.0.0.1:8080:user:pass\n127.0.0.2:3128\n"
	entries, skipped := parseContent(body)
	if len(entries) != 2 || skipped != 0 {
		t.Fatalf("entries=%d skipped=%d, want 2/0", len(entries), skipped)
	}
	if entries[0].Scheme != "http" || entries[0].Host != "127.0.0.1" || entries[0].User != "user" || entries[0].Pass != "pass" {
		t.Errorf("first entry = %#v", entries[0])
	}
	if entries[1].Host != "127.0.0.2" || entries[1].Port != "3128" || entries[1].User != "" {
		t.Errorf("second entry = %#v", entries[1])
	}
}

func TestParseContentBase64Variants(t *testing.T) {
	raw := "http://127.0.0.1:8080\nsocks5://127.0.0.1:1080"
	for name, enc := range map[string]*base64.Encoding{
		"std":    base64.StdEncoding,
		"rawstd": base64.RawStdEncoding,
		"url":    base64.URLEncoding,
		"rawurl": base64.RawURLEncoding,
	} {
		t.Run(name, func(t *testing.T) {
			entries, skipped := parseContent(enc.EncodeToString([]byte(raw)))
			if len(entries) != 2 || skipped != 0 {
				t.Fatalf("entries=%d skipped=%d, want 2/0", len(entries), skipped)
			}
			if entries[0].Scheme != "http" || entries[1].Scheme != "socks5" {
				t.Errorf("schemes = %q/%q", entries[0].Scheme, entries[1].Scheme)
			}
		})
	}
}

func TestParseContentIPv6Plain(t *testing.T) {
	entries, skipped := parseContent("[2001:db8::1]:8080:user:pass\n")
	if len(entries) != 1 || skipped != 0 {
		t.Fatalf("entries=%d skipped=%d, want 1/0", len(entries), skipped)
	}
	if e := entries[0]; e.Scheme != "http" || e.Host != "2001:db8::1" || e.Port != "8080" || e.User != "user" || e.Pass != "pass" {
		t.Errorf("entry = %#v", e)
	}
}
