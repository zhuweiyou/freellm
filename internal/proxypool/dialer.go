package proxypool

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/zhuweiyou/ocproxy/internal/model"
)

var _ model.Dialer = (*Entry)(nil)

// Label 实现 model.Dialer。
func (e Entry) Label() string { return e.HostPort() }

// Key 用「协议 + 地址 + 认证」做稳定标识；凭据变了就视为新节点。
func (e Entry) Key() string {
	return hashKey(e.Scheme + "|" + e.Host + "|" + e.Port + "|" + e.User + "|" + e.Pass)
}

func hashKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:12])
}
