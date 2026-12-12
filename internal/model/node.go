package model

import (
	"context"
	"net"
)

// Dialer 是一个可轮换的出口：能拨号，有展示标签，也有跨刷新稳定的 Key。
// 订阅解析（生产方）与节点池/网关（消费方）都通过这个共享接口协作，
// 双方无需互相 import。
type Dialer interface {
	Dial(ctx context.Context, network, addr string) (net.Conn, error)
	Label() string
	// Key 是节点的稳定标识：订阅刷新后同一个节点仍是同一个 Key，
	// 用来保留健康/冷却状态。不能包含会变的显示名。
	Key() string
}

// NodeInfo 是节点在领域层的可见视图（纯实体，不含任何序列化/传输标记）。
// 对外 JSON 结构由 gateway/catalog 负责，避免传输关注点污染模型。
type NodeInfo struct {
	Label        string
	Kind         string
	Group        string
	Healthy      bool
	Known        bool
	Cooling      bool
	LatencyMS    int64
	LastCheck    string
	SessionCalls int64
	TotalCalls   int64
}
