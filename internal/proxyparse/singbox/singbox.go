// Package singbox 解析 sing-box JSON 配置 / outbounds 数组里的节点。
package singbox

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/clashnode"
	"github.com/zhuweiyou/freellm/internal/proxyparse/entry"
	"github.com/zhuweiyou/freellm/internal/proxyparse/parseutil"
)

// 不产生出口节点的内部 outbound 类型，跳过且不计 skipped。
var nonProxyTypes = map[string]bool{
	"direct": true, "block": true, "dns": true, "selector": true,
	"urltest": true, "load_balance": true, "tor": true,
}

// Parse 解析 sing-box JSON（{outbounds:[...]} 或 outbounds 数组）。
// 不是 sing-box 文档时返回 ok=false。
func Parse(text string) (nodes []model.Dialer, skipped int, ok bool) {
	t := strings.TrimSpace(text)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return nil, 0, false
	}
	var outbounds []map[string]any
	if t[0] == '[' {
		if err := json.Unmarshal([]byte(t), &outbounds); err != nil || len(outbounds) == 0 {
			return nil, 0, false
		}
	} else {
		var doc struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if err := json.Unmarshal([]byte(t), &doc); err != nil || len(doc.Outbounds) == 0 {
			return nil, 0, false
		}
		outbounds = doc.Outbounds
	}
	typed := false
	for _, ob := range outbounds {
		if typ, _ := ob["type"].(string); typ != "" {
			typed = true
			break
		}
	}
	if !typed {
		return nil, 0, false
	}

	for _, ob := range outbounds {
		typ, _ := ob["type"].(string)
		typ = strings.ToLower(strings.TrimSpace(typ))
		if typ == "" || nonProxyTypes[typ] {
			continue
		}
		d, ok := convert(ob, typ)
		if !ok {
			skipped++
			continue
		}
		nodes = append(nodes, d)
	}
	return nodes, skipped, true
}

func convert(ob map[string]any, typ string) (model.Dialer, bool) {
	server := strings.TrimSpace(strAt(ob, "server"))
	port := intField(ob["server_port"])

	switch typ {
	case "http", "socks", "socks5", "socks5h":
		if server == "" || port <= 0 {
			return nil, false
		}
		scheme := "socks5"
		switch typ {
		case "http":
			scheme = "http"
			if tls := mapAt(ob, "tls"); tls != nil && boolField(tls["enabled"]) {
				scheme = "https"
			}
		case "socks5h":
			scheme = "socks5h"
		}
		return &entry.Entry{
			Scheme: scheme,
			Host:   server,
			Port:   fmt.Sprint(port),
			User:   strAt(ob, "username"),
			Pass:   strAt(ob, "password"),
		}, true
	}

	if server == "" || port <= 0 {
		return nil, false
	}
	raw := map[string]any{
		"name":   strAt(ob, "tag"),
		"server": server,
		"port":   port,
	}

	switch typ {
	case "shadowsocks", "ss":
		raw["type"] = "ss"
		cipher := parseutil.FirstNonEmpty(strAt(ob, "method"), strAt(ob, "cipher"))
		password := strAt(ob, "password")
		if cipher == "" || password == "" {
			return nil, false
		}
		raw["cipher"] = cipher
		raw["password"] = password
		if plugin := strAt(ob, "plugin"); plugin != "" {
			if !applySSPlugin(raw, plugin, strAt(ob, "plugin_opts")) {
				return nil, false
			}
		}

	case "vmess":
		raw["type"] = "vmess"
		uuid := strAt(ob, "uuid")
		if uuid == "" {
			return nil, false
		}
		raw["uuid"] = uuid
		raw["cipher"] = vmessCipher(strAt(ob, "security"))
		raw["alterId"] = intField(ob["alter_id"])
		if !applyTLS(raw, ob, "servername") {
			return nil, false
		}
		if !applyTransport(raw, ob) {
			return nil, false
		}

	case "vless":
		raw["type"] = "vless"
		uuid := strAt(ob, "uuid")
		if uuid == "" {
			return nil, false
		}
		raw["uuid"] = uuid
		if flow := strAt(ob, "flow"); flow != "" {
			raw["flow"] = flow
		}
		if enc := strAt(ob, "encryption"); enc != "" {
			raw["encryption"] = enc
		}
		if !applyTLS(raw, ob, "sni") {
			return nil, false
		}
		if !applyTransport(raw, ob) {
			return nil, false
		}

	case "trojan":
		raw["type"] = "trojan"
		password := strAt(ob, "password")
		if password == "" {
			return nil, false
		}
		raw["password"] = password
		raw["tls"] = true
		if tls := mapAt(ob, "tls"); tls != nil {
			if sni := strAt(tls, "server_name"); sni != "" {
				raw["sni"] = sni
			}
			if boolField(tls["insecure"]) {
				raw["skip-cert-verify"] = true
			}
		}
		if !applyTransport(raw, ob) {
			return nil, false
		}

	case "hysteria2", "hy2":
		raw["type"] = "hysteria2"
		password := strAt(ob, "password")
		if password == "" {
			return nil, false
		}
		raw["password"] = password
		if tls := mapAt(ob, "tls"); tls != nil {
			if sni := strAt(tls, "server_name"); sni != "" {
				raw["sni"] = sni
			}
			if boolField(tls["insecure"]) {
				raw["skip-cert-verify"] = true
			}
		}
		if obfs := mapAt(ob, "obfs"); obfs != nil {
			if kind := strAt(obfs, "type"); kind != "" {
				raw["obfs"] = kind
				if pw := strAt(obfs, "password"); pw != "" {
					raw["obfs-password"] = pw
				}
			}
		}

	case "tuic":
		raw["type"] = "tuic"
		uuid := strAt(ob, "uuid")
		password := strAt(ob, "password")
		if uuid == "" || password == "" {
			return nil, false
		}
		raw["uuid"] = uuid
		raw["password"] = password
		if tls := mapAt(ob, "tls"); tls != nil {
			if sni := strAt(tls, "server_name"); sni != "" {
				raw["sni"] = sni
			}
			if boolField(tls["insecure"]) {
				raw["skip-cert-verify"] = true
			}
			if alpn := stringList(tls["alpn"]); len(alpn) > 0 {
				raw["alpn"] = alpn
			}
		}
		if v := strAt(ob, "congestion_control"); v != "" {
			raw["congestion-controller"] = v
		}
		if v := strAt(ob, "udp_relay_mode"); v != "" {
			raw["udp-relay-mode"] = v
		}

	case "anytls":
		raw["type"] = "anytls"
		password := strAt(ob, "password")
		if password == "" {
			return nil, false
		}
		raw["password"] = password
		if !applyTLS(raw, ob, "sni") {
			return nil, false
		}

	default:
		return nil, false
	}

	return clashnode.Dialer(raw)
}

// applyTLS 把 sing-box 的 tls 对象映射到 Clash 字段；sniKey 区分 vmess 的
// servername 与其它协议的 sni。没有 tls 对象的协议直接返回 true。
func applyTLS(raw, ob map[string]any, sniKey string) bool {
	tls := mapAt(ob, "tls")
	if tls == nil {
		return true
	}
	enabled := boolField(tls["enabled"])
	reality := mapAt(tls, "reality")
	realityOn := reality != nil && boolField(reality["enabled"])
	if !enabled && !realityOn {
		return true
	}
	raw["tls"] = true
	if sni := strAt(tls, "server_name"); sni != "" {
		raw[sniKey] = sni
	}
	if boolField(tls["insecure"]) {
		raw["skip-cert-verify"] = true
	}
	if alpn := stringList(tls["alpn"]); len(alpn) > 0 {
		raw["alpn"] = alpn
	}
	if realityOn {
		ro := map[string]any{}
		if pk := strAt(reality, "public_key"); pk != "" {
			ro["public-key"] = pk
		}
		if sid := strAt(reality, "short_id"); sid != "" {
			ro["short-id"] = sid
		}
		if len(ro) > 0 {
			raw["reality-opts"] = ro
		}
		if utls := mapAt(tls, "utls"); utls != nil && boolField(utls["enabled"]) {
			if fp := strAt(utls, "fingerprint"); fp != "" {
				raw["client-fingerprint"] = fp
			}
		}
	}
	return true
}

// applyTransport 把 sing-box 的 transport 映射到 Clash network/ws-opts/grpc-opts。
// 不认识的 transport 返回 false（该节点计 skipped）。
func applyTransport(raw, ob map[string]any) bool {
	tr := mapAt(ob, "transport")
	if tr == nil {
		return true
	}
	typ := strings.ToLower(strings.TrimSpace(strAt(tr, "type")))
	switch typ {
	case "", "tcp":
		return true
	case "ws", "httpupgrade":
		wsOpts := map[string]any{}
		if path := strAt(tr, "path"); path != "" {
			wsOpts["path"] = path
		}
		if host := strAt(tr, "host"); host != "" {
			wsOpts["headers"] = map[string]string{"Host": host}
		} else if headers := mapAt(tr, "headers"); headers != nil {
			hs := map[string]string{}
			for k, v := range headers {
				switch tv := v.(type) {
				case string:
					hs[k] = tv
				case []any:
					if len(tv) > 0 {
						if s, ok := tv[0].(string); ok {
							hs[k] = s
						}
					}
				}
			}
			if len(hs) > 0 {
				wsOpts["headers"] = hs
			}
		}
		if typ == "httpupgrade" {
			wsOpts["v2ray-http-upgrade"] = true
		}
		raw["network"] = "ws"
		raw["ws-opts"] = wsOpts
		return true
	case "grpc":
		raw["network"] = "grpc"
		if sn := strAt(tr, "service_name"); sn != "" {
			raw["grpc-opts"] = map[string]any{"grpc-service-name": sn}
		}
		return true
	default:
		return false
	}
}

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
		for _, part := range strings.Split(options, ";") {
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
			}
		}
		raw["plugin"] = "v2ray-plugin"
		raw["plugin-opts"] = opts
		return true
	default:
		return false
	}
}

func vmessCipher(security string) string {
	switch strings.ToLower(strings.TrimSpace(security)) {
	case "", "auto":
		return "auto"
	case "aes-128-gcm":
		return "aes-128-gcm"
	case "chacha20-poly1305", "chacha20-ietf-poly1305":
		return "chacha20-poly1305"
	case "none":
		return "none"
	case "zero":
		return "zero"
	default:
		return "auto"
	}
}

func strAt(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func mapAt(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

func intField(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, ok := parseutil.ParsePort(t)
		if ok {
			return n
		}
	}
	return 0
}

func boolField(v any) bool {
	b, _ := v.(bool)
	return b
}

func stringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range arr {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
