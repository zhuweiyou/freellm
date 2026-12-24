package kilo

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/randid"
)

// ProbeModel 是 kilo 节点健康主动探测请求的免费模型。
const ProbeModel = "kilo-auto/free"

// NewActiveProbe 返回 kilo 渠道的节点主动健康探测：经被探测节点向上游发一次
// 最小的 kilo-auto/free 匿名 chat completion。请求头与真实流量同款（匿名 Bearer、
// 固定 user-agent / x-kilocode-*；machineid 进程内稳定，taskid / projectid 每请求
// 随机），body 走 buildPayload 整形（补 stream_options.include_usage 等）。
// kilo 不按客户端指纹限流，不需要 Bun 传输，由 activeProbe 的普通 HTTP 传输发出。
func NewActiveProbe(upstream string) model.ActiveProbe {
	base := strings.TrimRight(strings.TrimSpace(upstream), "/")
	machineID := randid.RandomHex(16)
	return func(ctx context.Context) (*http.Request, error) {
		payload := map[string]any{
			"model":      ProbeModel,
			"stream":     true,
			"max_tokens": 64,
			"messages": []any{
				map[string]any{"role": "user", "content": "Reply with OK."},
			},
		}
		shaped := buildPayload(payload, ProbeModel)
		body, err := json.Marshal(shaped)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+chatPath, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		for k, v := range kiloHeaders(machineID) {
			req.Header.Set(k, v)
		}
		return req, nil
	}
}
