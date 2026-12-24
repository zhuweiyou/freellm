// Package plain 解析纯文本 / 轻协议 URI / 整段 base64 订阅正文（http/https/socks5/socks5h）。
package plain

import (
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/entry"
)

// Supported 判断是否为轻协议（http/https/socks5/socks5h）。
func Supported(scheme string) bool { return supported[scheme] }

var supported = map[string]bool{
	"http": true, "https": true, "socks5": true, "socks5h": true,
}

// Parse 解析纯文本 / 轻协议 URI / base64 包裹的轻协议列表，返回 dialers。
func Parse(text string) ([]model.Dialer, int, bool) {
	entries, skipped := parseContent(text)
	if len(entries) == 0 && skipped == 0 {
		return nil, 0, false
	}
	dialers := make([]model.Dialer, 0, len(entries))
	for i := range entries {
		dialers = append(dialers, &entries[i])
	}
	return dialers, skipped, true
}

func parseContent(raw string) ([]entry.Entry, int) {
	content := Normalize(raw)
	if decoded, ok := DecodeWholeBase64(content); ok {
		content = decoded
	}

	var entries []entry.Entry
	skipped := 0
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") {
			continue
		}
		e, ok := ParseLine(line)
		if !ok {
			skipped++
			continue
		}
		entries = append(entries, e)
	}
	return entries, skipped
}

// Normalize 统一换行与 BOM。
func Normalize(s string) string {
	s = strings.TrimPrefix(s, "\uFEFF")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimSpace(s)
}

// DecodeWholeBase64 尝试把整段 base64 订阅解成文本。
func DecodeWholeBase64(s string) (string, bool) {
	compact := strings.Join(strings.Fields(s), "")
	if compact == "" || strings.Contains(compact, "://") {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(compact); err == nil {
			text := string(b)
			if strings.Contains(text, "://") || strings.Count(text, ":") >= 1 {
				if isMostlyPrintable(text) {
					return text, true
				}
			}
		}
	}
	return "", false
}

func isMostlyPrintable(s string) bool {
	if s == "" {
		return false
	}
	printable := 0
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || (r >= 0x20 && r < 0x7f) {
			printable++
		}
	}
	return float64(printable)/float64(len(s)) > 0.9
}

// ParseLine 解析单行纯文本出口或轻协议 URI。
func ParseLine(line string) (entry.Entry, bool) {
	if strings.Contains(line, "://") {
		u, err := url.Parse(line)
		if err != nil {
			return entry.Entry{}, false
		}
		scheme := strings.ToLower(u.Scheme)
		if !supported[scheme] {
			return entry.Entry{}, false
		}
		host := u.Hostname()
		port := u.Port()
		if host == "" || port == "" {
			return entry.Entry{}, false
		}
		e := entry.Entry{Scheme: scheme, Host: host, Port: port}
		if u.User != nil {
			e.User = u.User.Username()
			e.Pass, _ = u.User.Password()
		}
		return e, true
	}

	// 纯文本：IP:PORT 或 IP:PORT:USER:PASS（IPv6 用 [addr]:port 形式）
	parts := splitPlain(line)
	if len(parts) != 2 && len(parts) != 4 {
		return entry.Entry{}, false
	}
	e := entry.Entry{Scheme: "http", Host: parts[0], Port: parts[1]}
	if len(parts) == 4 {
		e.User, e.Pass = parts[2], parts[3]
	}
	return e, true
}

func splitPlain(line string) []string {
	if strings.HasPrefix(line, "[") {
		// [v6]:port[:user:pass]
		end := strings.Index(line, "]")
		if end < 0 {
			return nil
		}
		host := line[1:end]
		rest := strings.TrimPrefix(line[end+1:], ":")
		parts := strings.Split(rest, ":")
		out := append([]string{host}, parts...)
		return out
	}
	return strings.Split(line, ":")
}
