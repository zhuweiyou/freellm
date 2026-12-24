// Package entry 定义轻协议出口（http / https / socks5 / socks5h）与拨号。
package entry

import (
	"net"
	"net/url"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse/parseutil"
)

// Entry 是一个可直接用于拨号的代理出口。
type Entry struct {
	Scheme string // http | https | socks5 | socks5h
	Host   string
	Port   string
	User   string
	Pass   string
}

var _ model.Dialer = (*Entry)(nil)

// URL 还原成 net/url.URL，供拨号层使用。
func (e Entry) URL() *url.URL {
	u := &url.URL{Scheme: e.Scheme, Host: net.JoinHostPort(e.Host, e.Port)}
	if e.User != "" {
		if e.Pass != "" {
			u.User = url.UserPassword(e.User, e.Pass)
		} else {
			u.User = url.User(e.User)
		}
	}
	return u
}

// HostPort 返回不含凭据的 host:port，用于日志与诊断展示。
func (e Entry) HostPort() string { return net.JoinHostPort(e.Host, e.Port) }

// Kind 返回协议类型（http/socks5 等），用于节点列表展示。
func (e Entry) Kind() string { return e.Scheme }

// Label 实现 model.Dialer。
func (e Entry) Label() string { return e.HostPort() }

// Key 用「协议 + 地址 + 认证」做稳定标识；凭据变了就视为新节点。
func (e Entry) Key() string {
	return parseutil.HashKey(e.Scheme + "|" + e.Host + "|" + e.Port + "|" + e.User + "|" + e.Pass)
}
