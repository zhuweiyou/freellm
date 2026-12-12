package proxypool

// statusClass classifies an upstream HTTP status for pool health handling.
type statusClass int

const (
	statusSuccess statusClass = iota
	statusQuotaExhausted
	statusServerError
	statusClientError
)

func classifyStatus(status int) statusClass {
	switch {
	case status >= 200 && status < 300:
		return statusSuccess
	case status == 403 || status == 429:
		return statusQuotaExhausted
	case status >= 500:
		return statusServerError
	default:
		return statusClientError
	}
}
