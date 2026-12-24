// Package uri 解析 base64 或明文的 URI 列表订阅（vless/vmess/trojan/ss/...）。
package uri

import (
	"encoding/base64"
	"strings"

	convert "github.com/metacubex/mihomo/common/convert"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/clashnode"
	"github.com/zhuweiyou/freellm/internal/proxyparse/parseutil"
	"github.com/zhuweiyou/freellm/internal/proxyparse/plain"
)

// parseURISubscription 解析 base64 或明文的 URI 列表订阅：
//   - http/https/socks5/socks5h 行继续走自有 Entry（避免 ConvertsV2Ray 对
//     userinfo 再做一次 base64 解码）；
//   - 其余 v2ray 风格 URI（vless/vmess/trojan/ss/hysteria2/tuic/anytls 等）交给
//     mihomo 的 ConvertsV2Ray 转成 Clash 配置，再走 mh.ParseProxy。
//
// 没有 v2ray 风格 URI 或正文是结构化配置时返回 ok=false，交回 ParseContent。
func Parse(text string) (nodes []model.Dialer, skipped int, ok bool) {
	content := plain.Normalize(text)
	if decoded, decodedOK := plain.DecodeWholeBase64(content); decodedOK {
		content = decoded
	}
	if looksStructured(content) {
		return nil, 0, false
	}

	var plainLines, v2rayLines []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") {
			continue
		}
		scheme := uriScheme(line)
		if scheme == "" || plain.Supported(scheme) {
			plainLines = append(plainLines, line)
			continue
		}
		if scheme == "ss" {
			line = normalizeSSLegacy(line)
		}
		v2rayLines = append(v2rayLines, line)
	}
	if len(v2rayLines) == 0 {
		return nil, 0, false
	}

	for _, line := range plainLines {
		e, lineOK := plain.ParseLine(line)
		if !lineOK {
			skipped++
			continue
		}
		nodes = append(nodes, &e)
	}

	raws, err := convert.ConvertsV2Ray([]byte(strings.Join(v2rayLines, "\n")))
	if err != nil {
		skipped += len(v2rayLines)
		return nodes, skipped, true
	}
	if extra := len(v2rayLines) - len(raws); extra > 0 {
		skipped += extra
	}
	for _, raw := range raws {
		if _, chained := raw["dialer-proxy"]; chained {
			skipped++
			continue
		}
		d, dialOK := clashnode.Dialer(raw)
		if !dialOK {
			skipped++
			continue
		}
		nodes = append(nodes, d)
	}
	return nodes, skipped, true
}

// uriScheme 返回 URI 行的 scheme（小写）；没有 "://" 时返回 ""。
func uriScheme(line string) string {
	i := strings.Index(line, "://")
	if i <= 0 {
		return ""
	}
	return strings.ToLower(line[:i])
}

// normalizeSSLegacy 处理老式 ss://base64(method:password@host:port)#name 链接
// （尤其带 padding 或标准 base64 里有 '/' 的）：解码后重建成 SIP002 形状
// （base64url(method:password)@host:port#name），再交给 ConvertsV2Ray。
func normalizeSSLegacy(line string) string {
	if !strings.HasPrefix(strings.ToLower(line), "ss://") {
		return line
	}
	body := line[len("ss://"):]
	fragment := ""
	if i := strings.Index(body, "#"); i >= 0 {
		fragment = body[i:]
		body = body[:i]
	}
	if i := strings.Index(body, "?"); i >= 0 {
		body = body[:i]
	}
	if strings.Contains(body, "@") {
		return line
	}
	decoded, ok := parseutil.DecodeBase64Any(body)
	if !ok {
		decoded, ok = parseutil.DecodeBase64Any(strings.TrimSuffix(body, "/"))
	}
	if !ok {
		return line
	}
	at := strings.LastIndex(decoded, "@")
	if at < 0 {
		return line
	}
	userinfo, hostport := decoded[:at], decoded[at+1:]
	if !strings.Contains(userinfo, ":") {
		return line
	}
	if _, _, hpOK := parseutil.SplitHostPortLoose(hostport); !hpOK {
		return line
	}
	return "ss://" + base64.RawURLEncoding.EncodeToString([]byte(userinfo)) + "@" + hostport + fragment
}

func looksStructured(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") ||
		strings.HasPrefix(t, "proxies:") || strings.Contains(t, "\nproxies:")
}
