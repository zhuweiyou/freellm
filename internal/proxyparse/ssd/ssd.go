package ssd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/clashnode"
	"github.com/zhuweiyou/freellm/internal/proxyparse/parseutil"
)

// ssdDoc 是 ShadowSocksDroid 订阅（ssd://base64-json）的文档结构。
type ssdDoc struct {
	Airport    string `json:"airport"`
	Port       int    `json:"port"`
	Encryption string `json:"encryption"`
	Password   string `json:"password"`
	UDP        any    `json:"udp"`
	Servers    []struct {
		Server        string `json:"server"`
		Port          int    `json:"port"`
		Encryption    string `json:"encryption"`
		Password      string `json:"password"`
		Plugin        string `json:"plugin"`
		PluginOptions string `json:"plugin_options"`
		Remarks       string `json:"remarks"`
		UDP           any    `json:"udp"`
	} `json:"servers"`
}

func looksLikeSSD(text string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "ssd://")
}

// Parse 解析 ssd://<base64 JSON> 订阅。
func Parse(text string) (nodes []model.Dialer, skipped int, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !looksLikeSSD(trimmed) {
		return nil, 0, false
	}
	decoded, decodedOK := parseutil.DecodeBase64Any(trimmed[len("ssd://"):])
	if !decodedOK {
		return nil, 1, true
	}
	var doc ssdDoc
	if err := json.Unmarshal([]byte(decoded), &doc); err != nil {
		return nil, 1, true
	}
	airport := strings.TrimSpace(doc.Airport)
	for i, s := range doc.Servers {
		name := strings.TrimSpace(s.Remarks)
		if name == "" {
			if airport != "" {
				name = fmt.Sprintf("%s %d", airport, i+1)
			} else {
				name = fmt.Sprintf("%s:%d", s.Server, s.Port)
			}
		}
		port := s.Port
		if port == 0 {
			port = doc.Port
		}
		cipher := parseutil.FirstNonEmpty(s.Encryption, doc.Encryption)
		password := parseutil.FirstNonEmpty(s.Password, doc.Password)
		if strings.TrimSpace(s.Server) == "" || port <= 0 || cipher == "" || password == "" {
			skipped++
			continue
		}
		raw := map[string]any{
			"type":     "ss",
			"name":     name,
			"server":   strings.TrimSpace(s.Server),
			"port":     port,
			"cipher":   cipher,
			"password": password,
		}
		if parseutil.BoolishAny(s.UDP) || (s.UDP == nil && parseutil.BoolishAny(doc.UDP)) {
			raw["udp"] = true
		}
		if s.Plugin != "" {
			if !applySSPlugin(raw, s.Plugin, s.PluginOptions) {
				skipped++
				continue
			}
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

// applySSPlugin 把 ss 的 plugin/plugin_options 映射成 Clash 的 obfs /
// v2ray-plugin 字段；不支持的插件返回 false（整条节点计 skipped）。
func applySSPlugin(raw map[string]any, plugin, options string) bool {
	lower := strings.ToLower(plugin)
	switch {
	case lower == "obfs-local" || lower == "obfs" || lower == "simple-obfs":
		opts := map[string]any{}
		for _, part := range strings.Split(options, ";") {
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "obfs":
				opts["mode"] = strings.TrimSpace(v)
			case "obfs-host":
				opts["host"] = strings.TrimSpace(v)
			}
		}
		raw["plugin"] = "obfs"
		raw["plugin-opts"] = opts
		return true
	case strings.HasPrefix(lower, "v2ray-plugin"):
		opts := map[string]any{"mode": "websocket"}
		parts := strings.Split(options, ";")
		if i := strings.Index(lower, ";"); i >= 0 {
			parts = append(strings.Split(plugin[i+1:], ";"), parts...)
		}
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "tls" {
				opts["tls"] = true
				continue
			}
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "mode":
				opts["mode"] = strings.TrimSpace(v)
			case "host":
				opts["host"] = strings.TrimSpace(v)
			case "path":
				opts["path"] = strings.TrimSpace(v)
			case "tls":
				opts["tls"] = parseutil.BoolishText(v)
			}
		}
		raw["plugin"] = "v2ray-plugin"
		raw["plugin-opts"] = opts
		return true
	default:
		return false
	}
}
