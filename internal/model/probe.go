package model

import (
	"context"
	"net/http"
)

// ProbeTarget 是一个节点要被判定为「对某个已启用渠道健康」必须能连到的上游端点。
type ProbeTarget struct {
	Channel    string // 所属渠道（model.ChannelOpencode / model.ChannelKilo）
	Addr       string // host:port
	ServerName string // TLS SNI
	Insecure   bool

	// Active 不为 nil 时，会在 TLS 可达性检查通过后经该节点发一次真实推理请求；
	// 只有上游对该请求返回 2xx 才算健康：隧道能通但上游不肯服务（限流、封禁、
	// 上游故障）的节点会被判成不健康。为 nil 时只做 TLS 探测。
	Active ActiveProbe

	// Transport 为 Active 请求构造经该节点发请求用的 RoundTripper。匿名免费层
	// 按客户端指纹判断请求来源，普通 Go 传输会被当成非官方客户端直接回
	// 429 FreeUsageLimitError，所以 opencode 目标要传入与真实流量相同的 Bun
	// 指纹传输。为 nil 时 activeProbe 退回普通 http.Transport（测试用）。
	Transport func(Dialer) (http.RoundTripper, error)
}

// ActiveProbe 为节点健康探测的主动部分生成一个新的 HTTP 请求。每个被探测的
// 节点都会调用一次，所以每次都要现做请求头和请求体。
type ActiveProbe func(ctx context.Context) (*http.Request, error)
