// Package parseutil 提供订阅解析各格式共享的小工具（端口/布尔/CSV/base64 等）。
package parseutil

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
)

// HashKey 返回稳定短 hash（节点 Key / 去重用）。
func HashKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:12])
}

// AnyToString 把常见数字/字符串转成字符串。
func AnyToString(v any) string {
	switch t := v.(type) {
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.Itoa(int(t))
	case string:
		return t
	default:
		return ""
	}
}

// ParsePort 解析 1..65535 的端口。
func ParsePort(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

// SplitCSV 按逗号切分一行，忽略双引号内的逗号，并去掉每个字段两端空白。
func SplitCSV(s string) []string {
	var out []string
	var b strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			inQuote = !inQuote
		case ',':
			if inQuote {
				b.WriteByte(c)
				continue
			}
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	out = append(out, strings.TrimSpace(b.String()))
	return out
}

// UnquoteValue 去掉值两端成对的单/双引号。
func UnquoteValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// BoolishText 判断字符串形式的布尔值。
func BoolishText(s string) bool {
	switch strings.ToLower(strings.TrimSpace(UnquoteValue(s))) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}

// FirstNonEmpty 返回第一个非空字符串。
func FirstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// SplitCommaList 切分逗号分隔的列表（如 alpn）。
func SplitCommaList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// SplitHostPortLoose 解析 host:port / [v6]:port。
func SplitHostPortLoose(s string) (host, port string, ok bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return "", "", false
		}
		host = s[1:end]
		port = strings.TrimPrefix(s[end+1:], ":")
		return host, port, host != "" && port != ""
	}
	i := strings.LastIndex(s, ":")
	if i <= 0 || i == len(s)-1 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// DecodeBase64Any 按四种常见 base64 变体尝试解码（容忍空白）。
func DecodeBase64Any(s string) (string, bool) {
	compact := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if compact == "" {
		return "", false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(compact); err == nil {
			return string(b), true
		}
	}
	return "", false
}

// BoolishAny 判断 JSON 里的 bool/数字/字符串布尔值。
func BoolishAny(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return BoolishText(t)
	default:
		return false
	}
}
