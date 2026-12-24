package quanx

import (
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/clashnode"
	"github.com/zhuweiyou/freellm/internal/proxyparse/parseutil"
)

var quanxTypes = map[string]bool{
	"shadowsocks": true, "shadowsocksr": true, "vmess": true,
	"trojan": true, "http": true, "socks5": true,
}

var quanxServerSections = map[string]bool{
	"server_local": true, "server_remote": true, "server": true,
}

// looksLikeQuanX 判断正文是否是 Quantumult X 资源：server 段内或裸列表里
// 出现 `type=host:port, ...` 行。
func looksLikeQuanX(text string) bool {
	hasSection := false
	section := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			hasSection = true
			section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			continue
		}
		if hasSection && !quanxServerSections[section] {
			continue
		}
		typ, rest, ok := quanxLine(trimmed)
		if ok && quanxTypes[typ] && quanxHostPort(rest) {
			return true
		}
	}
	return false
}

func quanxLine(line string) (typ, rest string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "[") {
		return "", "", false
	}
	key, value, found := strings.Cut(line, "=")
	if !found {
		return "", "", false
	}
	return strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value), true
}

func quanxHostPort(rest string) bool {
	first, _, _ := strings.Cut(rest, ",")
	_, port, ok := parseutil.SplitHostPortLoose(first)
	if !ok || port == "" {
		return false
	}
	_, ok = parseutil.ParsePort(port)
	return ok
}

// Parse 解析 Quantumult X 资源文件（有 section 时只看 server 段）
// 或裸的节点行。
func Parse(text string) (nodes []model.Dialer, skipped int, ok bool) {
	if !looksLikeQuanX(text) {
		return nil, 0, false
	}
	sectioned := false
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(strings.TrimRight(line, "\r")); strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			sectioned = true
			break
		}
	}

	section := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			continue
		}
		if sectioned && !quanxServerSections[section] {
			continue
		}
		typ, rest, lineOK := quanxLine(trimmed)
		if !lineOK {
			if !sectioned {
				skipped++
			}
			continue
		}
		if !quanxTypes[typ] {
			skipped++
			continue
		}
		d, nodeOK := parseQuanXLine(typ, rest)
		if !nodeOK {
			skipped++
			continue
		}
		nodes = append(nodes, d)
	}
	return nodes, skipped, true
}

func parseQuanXLine(typ, rest string) (model.Dialer, bool) {
	fields := parseutil.SplitCSV(rest)
	host, portText, hpOK := parseutil.SplitHostPortLoose(fields[0])
	port, portOK := parseutil.ParsePort(portText)
	if !hpOK || !portOK {
		return nil, false
	}
	params := map[string]string{}
	for _, raw := range fields[1:] {
		if k, v, ok := strings.Cut(raw, "="); ok {
			params[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(parseutil.UnquoteValue(v))
		}
	}
	name := parseutil.FirstNonEmpty(params["tag"], host+":"+portText)
	skipCert := strings.EqualFold(params["tls-verification"], "false") || parseutil.BoolishText(params["skip-cert-verify"])
	udp := parseutil.BoolishText(params["udp-relay"]) || parseutil.BoolishText(params["udp"])

	raw := map[string]any{
		"name":   name,
		"server": host,
		"port":   port,
	}

	switch typ {
	case "shadowsocks":
		raw["type"] = "ss"
		cipher, password := params["method"], params["password"]
		if cipher == "" || password == "" {
			return nil, false
		}
		raw["cipher"] = cipher
		raw["password"] = password
		if udp {
			raw["udp"] = true
		}
		if obfs := params["obfs"]; obfs != "" {
			opts := map[string]any{"mode": obfs}
			if h := params["obfs-host"]; h != "" {
				opts["host"] = h
			}
			raw["plugin"] = "obfs"
			raw["plugin-opts"] = opts
		}

	case "shadowsocksr":
		raw["type"] = "ssr"
		cipher, password := params["method"], params["password"]
		if cipher == "" || password == "" {
			return nil, false
		}
		raw["cipher"] = cipher
		raw["password"] = password
		if v := params["protocol"]; v != "" {
			raw["protocol"] = v
		}
		if v := params["protocol-param"]; v != "" {
			raw["protocol-param"] = v
		}
		if v := params["obfs"]; v != "" {
			raw["obfs"] = v
		}
		if v := params["obfs-param"]; v != "" {
			raw["obfs-param"] = v
		}
		if udp {
			raw["udp"] = true
		}

	case "vmess":
		raw["type"] = "vmess"
		uuid := params["password"]
		if uuid == "" {
			return nil, false
		}
		raw["uuid"] = uuid
		raw["cipher"] = quanxVmessCipher(params["method"])
		raw["alterId"] = 0
		if udp {
			raw["udp"] = true
		}
		tls := false
		switch strings.ToLower(params["obfs"]) {
		case "ws":
			raw["network"] = "ws"
		case "wss":
			raw["network"] = "ws"
			tls = true
		case "over-tls":
			tls = true
		}
		if host := params["obfs-host"]; host != "" && raw["network"] == "ws" {
			wsOpts := map[string]any{
				"path":    parseutil.FirstNonEmpty(params["obfs-uri"], "/"),
				"headers": map[string]string{"Host": host},
			}
			raw["ws-opts"] = wsOpts
		}
		if tlsHost := params["tls-host"]; tlsHost != "" {
			raw["servername"] = tlsHost
		}
		if tls {
			raw["tls"] = true
			if skipCert {
				raw["skip-cert-verify"] = true
			}
		}

	case "trojan":
		raw["type"] = "trojan"
		if params["password"] == "" {
			return nil, false
		}
		raw["password"] = params["password"]
		raw["tls"] = true
		if sni := params["tls-host"]; sni != "" {
			raw["sni"] = sni
		}
		if skipCert {
			raw["skip-cert-verify"] = true
		}
		if udp {
			raw["udp"] = true
		}

	case "http":
		raw["type"] = "http"
		if u := params["username"]; u != "" {
			raw["username"] = u
		}
		if pw := params["password"]; pw != "" {
			raw["password"] = pw
		}
		if parseutil.BoolishText(params["over-tls"]) {
			raw["tls"] = true
			if sni := params["tls-host"]; sni != "" {
				raw["sni"] = sni
			}
			if skipCert {
				raw["skip-cert-verify"] = true
			}
		}

	case "socks5":
		raw["type"] = "socks5"
		if u := params["username"]; u != "" {
			raw["username"] = u
		}
		if pw := params["password"]; pw != "" {
			raw["password"] = pw
		}
		if parseutil.BoolishText(params["over-tls"]) {
			raw["tls"] = true
			if skipCert {
				raw["skip-cert-verify"] = true
			}
		}
		if udp {
			raw["udp"] = true
		}

	default:
		return nil, false
	}
	return clashnode.Dialer(raw)
}

func quanxVmessCipher(method string) string {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "", "auto":
		return "auto"
	case "chacha20-ietf-poly1305", "chacha20-poly1305":
		return "chacha20-poly1305"
	case "aes-128-gcm":
		return "aes-128-gcm"
	case "none":
		return "none"
	case "zero":
		return "zero"
	default:
		return "auto"
	}
}
