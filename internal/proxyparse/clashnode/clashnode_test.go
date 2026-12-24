package clashnode

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestDialerLabelKeyAndReject(t *testing.T) {
	raw := map[string]any{"name": "p1", "type": "http", "server": "127.0.0.1", "port": 8080, "username": "u", "password": "p"}
	d, ok := Dialer(raw)
	if !ok {
		t.Fatal("Dialer failed")
	}
	if d.Label() != "http:p1" {
		t.Errorf("Label = %q", d.Label())
	}
	key := d.Key()
	// 名字变了 key 不变
	raw2 := map[string]any{"name": "p2", "type": "http", "server": "127.0.0.1", "port": 8080, "username": "u", "password": "p"}
	d2, ok := Dialer(raw2)
	if !ok || d2.Key() != key {
		t.Errorf("Key changed when only name changed: %q vs %q", d2.Key(), key)
	}
	if _, ok := Dialer(map[string]any{"type": "no-such-type", "server": "x", "port": 1}); ok {
		t.Error("Dialer should reject unknown type")
	}
	if _, ok := Dialer(map[string]any{"type": ""}); ok {
		t.Error("Dialer should reject empty type")
	}
}

func TestDialerNormalizesVMessDefaults(t *testing.T) {
	d, ok := Dialer(map[string]any{
		"name": "v", "type": "vmess", "server": "example.com", "port": 443,
		"uuid": "11111111-1111-1111-1111-111111111111",
	})
	if !ok {
		t.Fatal("vmess without alterId/cipher should be normalized and accepted")
	}
	if d.Label() != "vmess:v" {
		t.Errorf("Label = %q", d.Label())
	}
}

func TestDialerDialHTTPProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		if n == 0 {
			return
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
		m := make([]byte, 4)
		if _, err := io.ReadFull(conn, m); err == nil {
			_, _ = conn.Write(m)
		}
	}()
	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port := 0
	for _, c := range portText {
		port = port*10 + int(c-'0')
	}
	d, ok := Dialer(map[string]any{"name": "p", "type": "http", "server": host, "port": port})
	if !ok {
		t.Fatal("Dialer failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := d.Dial(ctx, "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping" {
		t.Errorf("echo = %q", buf)
	}
}
