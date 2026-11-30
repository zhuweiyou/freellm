package model

// StatusClass 把一次上游响应的 HTTP 状态码归类。它是跨节点池与网关共享的
// 业务规则：「哪些状态算健康、哪些要冷却、哪些值得换节点重试」，
// 避免把 403/429/5xx 这类魔法数字散落在各处。
type StatusClass int

const (
	// StatusSuccess 2xx：健康，清除冷却。
	StatusSuccess StatusClass = iota
	// StatusQuotaExhausted 403/429：额度耗尽或限流，短期冷却并可换节点重试。
	StatusQuotaExhausted
	// StatusServerError 5xx：上游故障，长期冷却并可重试。
	StatusServerError
	// StatusClientError 其他 4xx：请求本身有问题，不冷却、不重试。
	StatusClientError
)

// ClassifyStatus 依据状态码返回其策略分类。
func ClassifyStatus(status int) StatusClass {
	switch {
	case status >= 200 && status < 300:
		return StatusSuccess
	case status == 403 || status == 429:
		return StatusQuotaExhausted
	case status >= 500:
		return StatusServerError
	default:
		return StatusClientError
	}
}

// Healthy 表示该分类应视为健康节点。
func (c StatusClass) Healthy() bool { return c == StatusSuccess }

// Retryable 表示该分类值得换一个节点重试。
func (c StatusClass) Retryable() bool {
	return c == StatusQuotaExhausted || c == StatusServerError
}
