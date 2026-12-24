package entry

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestEntryURLHostPortKind(t *testing.T) {
	e := Entry{Scheme: "socks5h", Host: "127.0.0.1", Port: "1080", User: "u", Pass: "p"}
	u := e.URL()
	if u.Scheme != "socks5h" || u.Host != "127.0.0.1:1080" || u.User.Username() != "u" {
		t.Errorf("url = %s", u)
	}
	if e.HostPort() != "127.0.0.1:1080" || e.Label() != "127.0.0.1:1080" || e.Kind() != "socks5h" {
		t.Errorf("HostPort=%q Label=%q Kind=%q", e.HostPort(), e.Label(), e.Kind())
	}
	if e.Key() == (Entry{Scheme: "socks5h", Host: "127.0.0.1", Port: "1080", User: "u", Pass: "p2"}).Key() {
		t.Error("Key should change with credentials")
	}
}

func startListener(t *testing.T, handle func(net.Conn)) (string, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		handle(conn)
	}()
	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func TestEntryDialHTTPConnect(t *testing.T) {
	host, port := startListener(t, func(conn net.Conn) {
		br := bufio.NewReader(conn)
		reqLine, err := br.ReadString('\n')
		if err != nil {
			return
		}
		if !strings.HasPrefix(reqLine, "CONNECT example.com:443 HTTP/1.1") {
			return
		}
		wantAuth := "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("user:pass"))
		foundAuth := false
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(line, "Proxy-Authorization:") {
				foundAuth = strings.TrimSpace(line) == wantAuth
			}
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		if !foundAuth {
			_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
			return
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
		buf := make([]byte, 4)
		if _, err := io.ReadFull(br, buf); err != nil {
			return
		}
		_, _ = conn.Write(buf)
	})
	e := &Entry{Scheme: "http", Host: host, Port: port, User: "user", Pass: "pass"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := e.Dial(ctx, "tcp", "example.com:443")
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

func TestEntryDialHTTPConnectRejected(t *testing.T) {
	host, port := startListener(t, func(conn net.Conn) {
		br := bufio.NewReader(conn)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
	})
	e := &Entry{Scheme: "http", Host: host, Port: port}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := e.Dial(ctx, "tcp", "example.com:443"); err == nil {
		t.Fatal("expected CONNECT error")
	}
}

func TestEntryDialSOCKS5WithAuth(t *testing.T) {
	host, port := startListener(t, func(conn net.Conn) {
		br := bufio.NewReader(conn)
		greeting := make([]byte, 2)
		if _, err := io.ReadFull(br, greeting); err != nil {
			return
		}
		methods := make([]byte, int(greeting[1]))
		if _, err := io.ReadFull(br, methods); err != nil {
			return
		}
		// 选择用户名/密码认证
		_, _ = conn.Write([]byte{5, 2})
		auth := make([]byte, 2)
		if _, err := io.ReadFull(br, auth); err != nil {
			return
		}
		user := make([]byte, int(auth[1]))
		if _, err := io.ReadFull(br, user); err != nil {
			return
		}
		pwLen := make([]byte, 1)
		if _, err := io.ReadFull(br, pwLen); err != nil {
			return
		}
		pw := make([]byte, int(pwLen[0]))
		if _, err := io.ReadFull(br, pw); err != nil {
			return
		}
		if string(user) != "user" || string(pw) != "pass" {
			_, _ = conn.Write([]byte{1, 1})
			return
		}
		_, _ = conn.Write([]byte{1, 0})
		header := make([]byte, 4)
		if _, err := io.ReadFull(br, header); err != nil {
			return
		}
		switch header[3] {
		case 1:
			_, _ = io.ReadFull(br, make([]byte, 4+2))
		case 3:
			l := make([]byte, 1)
			_, _ = io.ReadFull(br, l)
			_, _ = io.ReadFull(br, make([]byte, int(l[0])+2))
		case 4:
			_, _ = io.ReadFull(br, make([]byte, 16+2))
		}
		_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		buf := make([]byte, 4)
		if _, err := io.ReadFull(br, buf); err != nil {
			return
		}
		_, _ = conn.Write(buf)
	})
	e := &Entry{Scheme: "socks5h", Host: host, Port: port, User: "user", Pass: "pass"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := e.Dial(ctx, "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "pong" {
		t.Errorf("echo = %q", buf)
	}
}

func TestEntryDialUnsupportedScheme(t *testing.T) {
	e := &Entry{Scheme: "ftp", Host: "127.0.0.1", Port: "21"}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := e.Dial(ctx, "tcp", "example.com:443"); err == nil {
		t.Fatal("expected unsupported scheme error")
	}
}
