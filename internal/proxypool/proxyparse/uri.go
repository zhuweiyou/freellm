package proxyparse

import (
	"strings"

	mh "github.com/metacubex/mihomo/adapter"
	convert "github.com/metacubex/mihomo/common/convert"

	"github.com/zhuweiyou/freellm/internal/model"
)

// parseURISubscription 解析 base64 或明文的 URI 列表订阅：
//   - http/https/socks5/socks5h 行继续走自有 Entry（避免 ConvertsV2Ray 对
//     userinfo 再做一次 base64 解码）；
//   - 其余 v2ray 风格 URI（vless/vmess/trojan/ss/hysteria2/tuic/anytls 等）交给
//     mihomo 的 ConvertsV2Ray 转成 Clash 配置，再走 mh.ParseProxy。
//
// 没有 v2ray 风格 URI 或正文是结构化配置时返回 ok=false，交回 ParseContent。
func parseURISubscription(body []byte) (nodes []model.Dialer, skipped int, ok bool) {
	content := normalize(string(body))
	if decoded, decodedOK := decodeWholeBase64(content); decodedOK {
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
		if scheme == "" || supported[scheme] {
			plainLines = append(plainLines, line)
			continue
		}
		v2rayLines = append(v2rayLines, line)
	}
	if len(v2rayLines) == 0 {
		return nil, 0, false
	}

	for _, line := range plainLines {
		e, lineOK := parseLine(line)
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
		proxy, err := mh.ParseProxy(raw)
		if err != nil {
			skipped++
			continue
		}
		name, _ := raw["name"].(string)
		kind, _ := raw["type"].(string)
		nodes = append(nodes, &mihomoNode{name: name, kind: kind, key: clashKey(raw), proxy: proxy})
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
