// Package proxyparse 把订阅正文（纯文本 / URI / base64 / Clash YAML / sing-box）
// 解析成可拨号的 model.Dialer 实现：轻协议（http/https/socks5/socks5h）用自研
// Entry，Clash 里的 ss/vmess/vless/trojan/hysteria2 等交给 mihomo 内核（mihomoNode）。
package proxyparse

import "github.com/zhuweiyou/freellm/internal/model"

// ParseSubscription 把订阅正文变成出口列表：
//  1. 先按 Clash YAML（proxies:）交给 mihomo 解析（整段 base64 包裹的也解一次），
//     支持 ss/vmess/vless/trojan/hysteria2/http/socks5 等；
//  2. 不是 Clash 配置时，按 URI 列表解析：http/socks 走 Entry，vless/vmess/
//     trojan/ss/hysteria2 等交给 mihomo ConvertsV2Ray（支持 base64 或明文）；
//  3. 都不是时，退回纯文本/base64/sing-box 解析（只支持 http/socks）。
func ParseSubscription(body []byte) ([]model.Dialer, int) {
	if decoded, ok := decodeWholeBase64(normalize(string(body))); ok {
		body = []byte(decoded)
	}
	if nodes, skipped, ok := parseClash(body); ok {
		return nodes, skipped
	}
	if nodes, skipped, ok := parseURISubscription(body); ok {
		return nodes, skipped
	}
	entries, skipped := ParseContent(string(body))
	dialers := make([]model.Dialer, 0, len(entries))
	for i := range entries {
		dialers = append(dialers, &entries[i])
	}
	return dialers, skipped
}
