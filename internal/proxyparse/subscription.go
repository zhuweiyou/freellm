// Package proxyparse 把订阅正文（纯文本 / URI / base64 / Clash YAML / Surge /
// Quantumult X / sing-box / ssd）解析成可拨号的 model.Dialer 实现。
//
// 结构：每种格式一个子包（clash / uri / surge / quanx / singbox / ssd，以及
// 轻协议的 entry、面向 mihomo 的 clashnode、共享的 parseutil、轻量兜底的
// plain），统一签名返回 (nodes, skipped, ok)，由 subscriptionParsers 按固定
// 顺序尝试。
package proxyparse

import (
	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/clash"
	"github.com/zhuweiyou/freellm/internal/proxyparse/entry"
	"github.com/zhuweiyou/freellm/internal/proxyparse/plain"
	"github.com/zhuweiyou/freellm/internal/proxyparse/quanx"
	"github.com/zhuweiyou/freellm/internal/proxyparse/singbox"
	"github.com/zhuweiyou/freellm/internal/proxyparse/ssd"
	"github.com/zhuweiyou/freellm/internal/proxyparse/surge"
	"github.com/zhuweiyou/freellm/internal/proxyparse/uri"
)

// Entry 保持旧的导出名；实现见 entry 子包（http/https/socks5/socks5h 出口）。
type Entry = entry.Entry

type formatParser struct {
	name  string
	parse func(text string) (nodes []model.Dialer, skipped int, ok bool)
}

// subscriptionParsers 的顺序就是格式识别优先级：结构化文档在前，分享链接列表
// 在后，纯文本 / 旧版轻量格式兜底。
var subscriptionParsers = []formatParser{
	{"clash", clash.Parse},
	{"ssd", ssd.Parse},
	{"surge", surge.Parse},
	{"quanx", quanx.Parse},
	{"singbox", singbox.Parse},
	{"uri", uri.Parse},
	{"legacy", parseContentText},
}

// ParseSubscription 把订阅正文变成出口列表。
func ParseSubscription(body []byte) ([]model.Dialer, int) {
	text := plain.Normalize(string(body))
	if decoded, ok := plain.DecodeWholeBase64(text); ok {
		text = decoded
	}
	for _, p := range subscriptionParsers {
		if nodes, skipped, ok := p.parse(text); ok {
			return nodes, skipped
		}
	}
	return nil, 0
}

// ParseContent 保留旧的导出入口：只解析轻协议（http/https/socks5/socks5h）。
func ParseContent(raw string) ([]Entry, int) {
	return plain.ParseContent(raw)
}

func parseContentText(text string) ([]model.Dialer, int, bool) {
	entries, skipped := plain.ParseContent(text)
	if len(entries) == 0 && skipped == 0 {
		return nil, 0, false
	}
	dialers := make([]model.Dialer, 0, len(entries))
	for i := range entries {
		dialers = append(dialers, &entries[i])
	}
	return dialers, skipped, true
}
