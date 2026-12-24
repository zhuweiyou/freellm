// Package plain 解析纯文本 / 单行 http(s)/socks URI / 整段 base64 / 旧版
// Clash-http/socks / sing-box(http/socks) 这些轻量订阅正文。
package plain

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/zhuweiyou/freellm/internal/proxyparse/entry"
)

// Supported 判断是否为轻协议（http/https/socks5/socks5h）。
func Supported(scheme string) bool { return supported[scheme] }

var supported = map[string]bool{
	"http": true, "https": true, "socks5": true, "socks5h": true,
}

// ParseContent 从订阅正文里解析出可用的 HTTP/SOCKS5 出口，返回 (entries, skipped)。
// 支持：纯文本 IP:PORT[(:USER:PASS)]、URI 行、base64 包裹、Clash YAML、sing-box JSON。
func ParseContent(raw string) ([]entry.Entry, int) {
	content := Normalize(raw)
	if decoded, ok := DecodeWholeBase64(content); ok {
		content = decoded
	}

	// Clash YAML / sing-box JSON 都交给 yaml 解析（yaml 是 json 的超集）。
	if LooksStructured(content) {
		if entries, ok := parseStructured(content); ok {
			return entries, 0
		}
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

// decodeWholeBase64 处理整段被 base64 包裹的订阅。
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

// LooksStructured 判断正文是否像 Clash YAML / sing-box JSON。
func LooksStructured(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") ||
		strings.HasPrefix(t, "proxies:") || strings.Contains(t, "\nproxies:")
}

type clashDoc struct {
	Proxies []struct {
		Name     string `yaml:"name"`
		Type     string `yaml:"type"`
		Server   string `yaml:"server"`
		Port     any    `yaml:"port"`
		Username string `yaml:"username"`
		Password string `yaml:"password"`
	} `yaml:"proxies"`
}

type singboxDoc struct {
	Outbounds []struct {
		Type       string `json:"type" yaml:"type"`
		Server     string `json:"server" yaml:"server"`
		ServerPort any    `json:"server_port" yaml:"server_port"`
		Username   string `json:"username" yaml:"username"`
		Password   string `json:"password" yaml:"password"`
	} `json:"outbounds" yaml:"outbounds"`
}

func parseStructured(s string) ([]entry.Entry, bool) {
	var clash clashDoc
	if err := yaml.Unmarshal([]byte(s), &clash); err == nil && len(clash.Proxies) > 0 {
		entries := make([]entry.Entry, 0, len(clash.Proxies))
		for _, p := range clash.Proxies {
			scheme := normalizeScheme(p.Type)
			if scheme == "" || p.Server == "" {
				continue
			}
			entries = append(entries, entry.Entry{Scheme: scheme, Host: p.Server, Port: anyPort(p.Port), User: p.Username, Pass: p.Password})
		}
		return entries, true
	}

	var sb singboxDoc
	if err := json.Unmarshal([]byte(s), &sb); err == nil && len(sb.Outbounds) > 0 {
		entries := make([]entry.Entry, 0, len(sb.Outbounds))
		for _, o := range sb.Outbounds {
			scheme := normalizeScheme(o.Type)
			if scheme == "" || o.Server == "" {
				continue
			}
			entries = append(entries, entry.Entry{Scheme: scheme, Host: o.Server, Port: anyPort(o.ServerPort), User: o.Username, Pass: o.Password})
		}
		return entries, true
	}
	return nil, false
}

func normalizeScheme(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "http":
		return "http"
	case "https":
		return "https"
	case "socks", "socks5":
		return "socks5"
	case "socks5h":
		return "socks5h"
	default:
		return ""
	}
}

func anyPort(v any) string {
	switch t := v.(type) {
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		return strconv.Itoa(int(t))
	case string:
		return strings.TrimSpace(t)
	default:
		return ""
	}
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
			return entry.Entry{}, false // vmess/vless/trojan/ss 等先跳过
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
