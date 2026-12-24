// Package clash 解析 Clash YAML 订阅（proxies:），交给 mihomo 内核。
package clash

import (
	"gopkg.in/yaml.v3"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/clashnode"
)

// Parse 解析 Clash YAML；不是 Clash 配置时返回 ok=false。
func Parse(text string) (nodes []model.Dialer, skipped int, ok bool) {
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil || len(doc.Proxies) == 0 {
		return nil, 0, false
	}
	for _, raw := range doc.Proxies {
		// 带 dialer-proxy 的节点需要经另一个节点链式中转，单节点池无法安全复现，跳过。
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
