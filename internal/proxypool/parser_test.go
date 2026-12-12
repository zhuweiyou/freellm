package proxypool

import (
	"encoding/base64"
	"testing"
)

func TestParseContentPlainAndURI(t *testing.T) {
	content := "127.0.0.1:8080:user:pass\nsocks5://u:p@127.0.0.1:1080\n# comment\n"
	entries, skipped := ParseContent(content)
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
	entries, skipped := ParseContent(encoded)
	if len(entries) != 2 || skipped != 0 {
		t.Fatalf("entries = %d, skipped = %d", len(entries), skipped)
	}
	if entries[0].Scheme != "http" || entries[1].Scheme != "socks5" {
		t.Errorf("schemes = %q/%q", entries[0].Scheme, entries[1].Scheme)
	}
}

func TestParseContentSingBox(t *testing.T) {
	content := `{"outbounds":[{"type":"socks","server":"127.0.0.1","server_port":1080,"username":"u","password":"p"}]}`
	entries, skipped := ParseContent(content)
	if len(entries) != 1 || skipped != 0 {
		t.Fatalf("entries = %d, skipped = %d", len(entries), skipped)
	}
	if entries[0].Scheme != "socks5" || entries[0].Host != "127.0.0.1" || entries[0].Port != "1080" {
		t.Errorf("entry = %+v", entries[0])
	}
}
