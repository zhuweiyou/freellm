// Package clashnode 把 Clash.Meta 风格的节点 map 交给 mihomo 内核，并包成
// model.Dialer；Surge / Quantumult X / sing-box / ssd 解析共用这一条路径。
package clashnode

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	mh "github.com/metacubex/mihomo/adapter"
	C "github.com/metacubex/mihomo/constant"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/parseutil"
)

// node 把一个 Clash 节点包成 Dialer：ss / vmess / vless / trojan /
// hysteria / hysteria2 / tuic / snell / http / socks5 等都由 mihomo 内核
// 负责，我们只负责取节点、拨号。
type node struct {
	name  string
	kind  string
	key   string
	proxy C.Proxy
}

var _ model.Dialer = (*node)(nil)

func (n *node) Label() string {
	if n.name == "" {
		return n.kind
	}
	return n.kind + ":" + n.name
}

// Key 返回跨订阅刷新的稳定标识：节点配置（去掉会变的显示名）的哈希。
func (n *node) Key() string { return n.key }

// Kind 返回协议类型（ss/vmess/vless/trojan/hysteria2 等）。
func (n *node) Kind() string { return n.kind }

func (n *node) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, fmt.Errorf("mihomo node %s only supports tcp, got %q", n.Label(), network)
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("invalid port %q", portText)
	}
	metadata := &C.Metadata{NetWork: C.TCP, Type: C.SOCKS5, DstPort: uint16(port)}
	if ip, err := netip.ParseAddr(host); err == nil {
		metadata.DstIP = ip
	} else {
		metadata.Host = host
	}
	conn, err := n.proxy.DialContext(ctx, metadata)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

// Dialer 解析一个 Clash.Meta 节点 map 并包成 model.Dialer；失败返回 false。
func Dialer(raw map[string]any) (model.Dialer, bool) {
	typ, _ := raw["type"].(string)
	typ = strings.ToLower(strings.TrimSpace(typ))
	if typ == "" {
		return nil, false
	}
	raw["type"] = typ
	if typ == "vmess" {
		if _, ok := raw["alterId"]; !ok {
			raw["alterId"] = 0
		}
		if c, _ := raw["cipher"].(string); c == "" {
			raw["cipher"] = "auto"
		}
	}
	name, _ := raw["name"].(string)
	if strings.TrimSpace(name) == "" {
		server, _ := raw["server"].(string)
		raw["name"] = server + ":" + parseutil.AnyToString(raw["port"])
		name, _ = raw["name"].(string)
	}
	proxy, err := mh.ParseProxy(raw)
	if err != nil {
		return nil, false
	}
	return &node{name: name, kind: typ, key: clashKey(raw), proxy: proxy}, true
}

// clashKey 用去掉 name 的节点配置生成稳定 key；显示名变了不算新节点。
func clashKey(raw map[string]any) string {
	identity := make(map[string]any, len(raw))
	for key, value := range raw {
		if key == "name" {
			continue
		}
		identity[key] = value
	}
	encoded, err := json.Marshal(identity)
	if err != nil {
		return fmt.Sprint(raw["type"], "|", raw["server"], "|", raw["port"])
	}
	return parseutil.HashKey(string(encoded))
}
