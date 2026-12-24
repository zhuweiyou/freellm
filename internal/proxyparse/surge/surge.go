package surge

import (
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/clashnode"
	"github.com/zhuweiyou/freellm/internal/proxyparse/parseutil"
)

// surgeSupportedTypes 是我们要从 Surge [Proxy] 里解析的常见协议；其它类型
// （wireguard / masque / ssh / trust-tunnel 等）计入 skipped。
var surgeSupportedTypes = map[string]bool{
	"ss": true, "custom": true, "vmess": true, "vless": true, "trojan": true,
	"hysteria2": true, "hysteria": true, "tuic": true, "tuic-v5": true,
	"snell": true, "socks5": true, "socks5-tls": true, "http": true, "https": true,
	"anytls": true, "ssh": true,
}

// looksLikeSurge 判断正文是否像 Surge 配置或 [Proxy] 行列表：有 [Proxy] 段，
// 或者（无分段的纯列表里）出现 `name = <已知类型>, host, port`。
func looksLikeSurge(text string) bool {
	hasSection := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") || strings.HasPrefix(t, "//") {
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			hasSection = true
			if strings.EqualFold(strings.TrimSpace(t[1:len(t)-1]), "proxy") {
				return true
			}
			continue
		}
		if hasSection {
			continue
		}
		_, rest, found := strings.Cut(t, "=")
		if !found {
			continue
		}
		tokens := parseutil.SplitCSV(rest)
		if len(tokens) < 3 {
			continue
		}
		if surgeSupportedTypes[strings.ToLower(strings.TrimSpace(parseutil.UnquoteValue(tokens[0])))] {
			if _, ok := parseutil.ParsePort(tokens[2]); ok {
				return true
			}
		}
	}
	return false
}

// Parse 解析 Surge .conf（只取 [Proxy] 段）或裸 [Proxy] 行。
func Parse(text string) (nodes []model.Dialer, skipped int, ok bool) {
	if !looksLikeSurge(text) {
		return nil, 0, false
	}
	lines := strings.Split(text, "\n")
	hasSection := false
	for _, l := range lines {
		if t := strings.TrimSpace(strings.TrimRight(l, "\r")); strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			hasSection = true
			break
		}
	}
	inProxy := !hasSection
	for _, line := range lines {
		t := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") || strings.HasPrefix(t, "//") {
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			sec := strings.TrimSpace(t[1 : len(t)-1])
			inProxy = strings.EqualFold(sec, "proxy")
			continue
		}
		if !inProxy {
			continue
		}
		d, lineOK := parseSurgeLine(t)
		if !lineOK {
			skipped++
			continue
		}
		nodes = append(nodes, d)
	}
	return nodes, skipped, true
}

func parseSurgeLine(line string) (model.Dialer, bool) {
	name, rest, found := strings.Cut(line, "=")
	if !found {
		return nil, false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, false
	}
	tokens := parseutil.SplitCSV(rest)
	if len(tokens) < 3 {
		return nil, false
	}
	typ := strings.ToLower(strings.TrimSpace(parseutil.UnquoteValue(tokens[0])))
	if !surgeSupportedTypes[typ] {
		return nil, false
	}
	server := strings.TrimSpace(parseutil.UnquoteValue(tokens[1]))
	port, portOK := parseutil.ParsePort(tokens[2])
	if server == "" || !portOK {
		return nil, false
	}

	params := map[string]string{}
	var positional []string
	for _, tok := range tokens[3:] {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if k, v, hasKV := strings.Cut(tok, "="); hasKV {
			params[strings.ToLower(strings.TrimSpace(k))] = parseutil.UnquoteValue(v)
		} else {
			positional = append(positional, parseutil.UnquoteValue(tok))
		}
	}

	// 经另一个策略中转（underlying-proxy）的节点无法在本池里复现链路，跳过。
	if _, chained := params["underlying-proxy"]; chained {
		return nil, false
	}

	raw := map[string]any{
		"name":   name,
		"server": server,
		"port":   port,
	}
	udp := parseutil.BoolishText(params["udp-relay"]) || parseutil.BoolishText(params["udp"])
	skipCert := parseutil.BoolishText(params["skip-cert-verify"])

	switch typ {
	case "ss", "custom":
		raw["type"] = "ss"
		cipher, password := params["encrypt-method"], params["password"]
		if typ == "custom" {
			if len(positional) > 0 {
				cipher = positional[0]
			}
			if len(positional) > 1 {
				password = positional[1]
			}
		}
		if cipher == "" || password == "" {
			return nil, false
		}
		raw["cipher"] = cipher
		raw["password"] = password
		if udp {
			raw["udp"] = true
		}
		if used, ok := applySurgeShadowTLS(raw, params); used {
			if !ok {
				return nil, false
			}
		} else if obfs := params["obfs"]; obfs != "" {
			raw["plugin"] = "obfs"
			opts := map[string]any{"mode": obfs}
			if h := params["obfs-host"]; h != "" {
				opts["host"] = h
			}
			raw["plugin-opts"] = opts
		}

	case "vmess":
		raw["type"] = "vmess"
		uuid := parseutil.FirstNonEmpty(params["username"], params["uuid"])
		if uuid == "" {
			return nil, false
		}
		raw["uuid"] = uuid
		raw["cipher"] = "auto"
		raw["alterId"] = 0
		if udp {
			raw["udp"] = true
		}
		if parseutil.BoolishText(params["tls"]) || params["sni"] != "" {
			raw["tls"] = true
			if sni := params["sni"]; sni != "" {
				raw["servername"] = sni
			}
			if skipCert {
				raw["skip-cert-verify"] = true
			}
		}
		applySurgeWS(raw, params)

	case "vless":
		raw["type"] = "vless"
		uuid := parseutil.FirstNonEmpty(params["username"], params["uuid"])
		if uuid == "" {
			return nil, false
		}
		raw["uuid"] = uuid
		if flow := params["flow"]; flow != "" {
			raw["flow"] = flow
		}
		if udp {
			raw["udp"] = true
		}
		pbk := parseutil.FirstNonEmpty(params["reality-public-key"], params["public-key"])
		sid := parseutil.FirstNonEmpty(params["reality-short-id"], params["short-id"])
		if parseutil.BoolishText(params["reality"]) || pbk != "" {
			raw["tls"] = true
			ro := map[string]any{}
			if pbk != "" {
				ro["public-key"] = pbk
			}
			if sid != "" {
				ro["short-id"] = sid
			}
			if len(ro) > 0 {
				raw["reality-opts"] = ro
			}
			if fp := parseutil.FirstNonEmpty(params["client-fingerprint"], params["fingerprint"]); fp != "" {
				raw["client-fingerprint"] = fp
			}
		} else if parseutil.BoolishText(params["tls"]) || params["sni"] != "" {
			raw["tls"] = true
		}
		if sni := params["sni"]; sni != "" {
			raw["sni"] = sni
		}
		if skipCert {
			raw["skip-cert-verify"] = true
		}
		switch {
		case parseutil.BoolishText(params["grpc"]):
			raw["network"] = "grpc"
			if sn := params["grpc-service-name"]; sn != "" {
				raw["grpc-opts"] = map[string]any{"grpc-service-name": sn}
			}
		case parseutil.BoolishText(params["xhttp"]):
			raw["network"] = "xhttp"
			opts := map[string]any{}
			if v := params["xhttp-path"]; v != "" {
				opts["path"] = v
			}
			if v := params["xhttp-host"]; v != "" {
				opts["host"] = v
			}
			if v := params["xhttp-mode"]; v != "" {
				opts["mode"] = v
			}
			if len(opts) > 0 {
				raw["xhttp-opts"] = opts
			}
		default:
			applySurgeWS(raw, params)
		}

	case "trojan":
		raw["type"] = "trojan"
		if params["password"] == "" {
			return nil, false
		}
		raw["password"] = params["password"]
		raw["tls"] = true
		if udp {
			raw["udp"] = true
		}
		if sni := params["sni"]; sni != "" {
			raw["sni"] = sni
		}
		if skipCert {
			raw["skip-cert-verify"] = true
		}
		applySurgeWS(raw, params)

	case "hysteria2":
		raw["type"] = "hysteria2"
		if params["password"] == "" {
			return nil, false
		}
		raw["password"] = params["password"]
		if sni := params["sni"]; sni != "" {
			raw["sni"] = sni
		}
		if skipCert {
			raw["skip-cert-verify"] = true
		}
		if key := params["salamander-password"]; key != "" {
			raw["obfs"] = "salamander"
			raw["obfs-password"] = key
		} else if key := params["obfs-password"]; key != "" {
			obfs := params["obfs"]
			if obfs == "" {
				obfs = "salamander"
			}
			raw["obfs"] = obfs
			raw["obfs-password"] = key
		}

	case "hysteria":
		raw["type"] = "hysteria"
		if auth := params["auth"]; auth != "" {
			raw["auth-str"] = auth
		}
		if up := params["upmbps"]; up != "" {
			raw["up"] = up
		}
		if down := params["downmbps"]; down != "" {
			raw["down"] = down
		}
		if peer := parseutil.FirstNonEmpty(params["peer"], params["sni"]); peer != "" {
			raw["sni"] = peer
		}
		if obfs := params["obfs"]; obfs != "" {
			raw["obfs"] = obfs
		}
		if proto := params["protocol"]; proto != "" {
			raw["protocol"] = proto
		}
		if alpn := params["alpn"]; alpn != "" {
			raw["alpn"] = parseutil.SplitCommaList(alpn)
		}
		if skipCert {
			raw["skip-cert-verify"] = true
		}

	case "tuic", "tuic-v5":
		raw["type"] = "tuic"
		uuid := parseutil.FirstNonEmpty(params["uuid"], params["user"], params["username"])
		if uuid != "" {
			raw["uuid"] = uuid
			if pw := params["password"]; pw != "" {
				raw["password"] = pw
			}
		} else if token := parseutil.FirstNonEmpty(params["token"], params["password"]); token != "" {
			raw["token"] = token
		} else {
			return nil, false
		}
		if sni := params["sni"]; sni != "" {
			raw["sni"] = sni
		}
		if alpn := params["alpn"]; alpn != "" {
			raw["alpn"] = parseutil.SplitCommaList(alpn)
		}
		if skipCert {
			raw["skip-cert-verify"] = true
		}

	case "snell":
		raw["type"] = "snell"
		psk := params["psk"]
		if psk == "" {
			return nil, false
		}
		raw["psk"] = psk
		if v := params["version"]; v != "" {
			if ver, ok := parseutil.ParsePort(v); ok {
				raw["version"] = ver
			}
		}
		if obfs := params["obfs"]; obfs != "" {
			opts := map[string]any{"mode": obfs}
			if h := params["obfs-host"]; h != "" {
				opts["host"] = h
			}
			raw["obfs-opts"] = opts
		}

	case "anytls":
		raw["type"] = "anytls"
		if params["password"] == "" {
			return nil, false
		}
		raw["password"] = params["password"]
		if sni := params["sni"]; sni != "" {
			raw["sni"] = sni
		}
		if alpn := params["alpn"]; alpn != "" {
			raw["alpn"] = parseutil.SplitCommaList(alpn)
		}
		if skipCert {
			raw["skip-cert-verify"] = true
		}
		if udp {
			raw["udp"] = true
		}

	case "socks5", "socks5-tls":
		raw["type"] = "socks5"
		if len(positional) > 0 {
			raw["username"] = positional[0]
		}
		if len(positional) > 1 {
			raw["password"] = positional[1]
		}
		if u := params["username"]; u != "" {
			raw["username"] = u
		}
		if pw := params["password"]; pw != "" {
			raw["password"] = pw
		}
		if typ == "socks5-tls" || parseutil.BoolishText(params["tls"]) {
			raw["tls"] = true
			if skipCert {
				raw["skip-cert-verify"] = true
			}
		}
		if udp {
			raw["udp"] = true
		}

	case "ssh":
		raw["type"] = "ssh"
		username := parseutil.FirstNonEmpty(params["username"], params["user"])
		if username == "" {
			username = ""
		}
		raw["username"] = username
		if pw := params["password"]; pw != "" {
			raw["password"] = pw
		}

	case "http", "https":
		raw["type"] = "http"
		if len(positional) > 0 {
			raw["username"] = positional[0]
		}
		if len(positional) > 1 {
			raw["password"] = positional[1]
		}
		if u := params["username"]; u != "" {
			raw["username"] = u
		}
		if pw := params["password"]; pw != "" {
			raw["password"] = pw
		}
		if typ == "https" || parseutil.BoolishText(params["tls"]) {
			raw["tls"] = true
			if sni := params["sni"]; sni != "" {
				raw["sni"] = sni
			}
			if skipCert {
				raw["skip-cert-verify"] = true
			}
		}

	default:
		return nil, false
	}

	return clashnode.Dialer(raw)
}

// applySurgeWS 把 Surge 的 ws 参数映射成 Clash 的 ws-opts。
func applySurgeWS(raw map[string]any, params map[string]string) {
	if !parseutil.BoolishText(params["ws"]) {
		return
	}
	wsOpts := map[string]any{}
	if path := params["ws-path"]; path != "" {
		wsOpts["path"] = path
	}
	if headers := params["ws-headers"]; headers != "" {
		hs := map[string]string{}
		for _, part := range strings.Split(headers, "|") {
			if k, v, ok := strings.Cut(part, ":"); ok {
				if k = strings.TrimSpace(k); k != "" {
					hs[k] = strings.TrimSpace(v)
				}
			}
		}
		if len(hs) > 0 {
			wsOpts["headers"] = hs
		}
	}
	if parseutil.BoolishText(params["ws-http-upgrade"]) {
		wsOpts["v2ray-http-upgrade"] = true
	}
	raw["network"] = "ws"
	raw["ws-opts"] = wsOpts
}

// applySurgeShadowTLS 把 Surge 的 shadow-tls-* 参数映射成 ss 的 shadow-tls 插件。
// used=false 表示没有 ShadowTLS 参数；ok=false 表示参数不完整（节点计 skipped）。
func applySurgeShadowTLS(raw map[string]any, params map[string]string) (used, ok bool) {
	pass := params["shadow-tls-password"]
	version := params["shadow-tls-version"]
	sni := params["shadow-tls-sni"]
	if pass == "" && version == "" && sni == "" {
		return false, true
	}
	if pass == "" {
		return true, false
	}
	opts := map[string]any{"password": pass}
	if sni != "" {
		opts["host"] = sni
	}
	if ver, verOK := parseutil.ParsePort(version); verOK {
		opts["version"] = ver
	}
	raw["plugin"] = "shadow-tls"
	raw["plugin-opts"] = opts
	return true, true
}
