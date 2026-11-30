package model

// Strategy 决定多个节点之间怎么选。
type Strategy string

const (
	ConfigStrategyFillFirst  = "fill-first"
	ConfigStrategyRoundRobin = "round-robin"

	// StrategySticky（默认，填充）：一直用同一个节点，直到它不可用（429/403/传输失败）
	// 才换下一个。
	StrategySticky Strategy = "sticky"
	// StrategyRoundRobin（轮询）：每次请求都换下一个健康节点。
	StrategyRoundRobin Strategy = "round_robin"
)

// ConfigValue 返回该策略对外的规范字符串（写回配置、暴露给前端展示用），
// 与 Config.Strategy 的取值保持一致，避免同一概念出现 "sticky" / "round_robin"
// 与 "fill-first" / "round-robin" 两套写法导致的跨层契约不一致。
func (s Strategy) ConfigValue() string {
	if s == StrategyRoundRobin {
		return ConfigStrategyRoundRobin
	}
	return ConfigStrategyFillFirst
}

// ParseStrategy 把配置里的写法归一化；未知值回落到默认的 sticky。
func ParseStrategy(value string) Strategy {
	switch value {
	case "sticky", "fill", "sticky-until-failure", ConfigStrategyFillFirst:
		return StrategySticky
	case "round_robin", "round-robin", "rr", "polling", "roundrobin":
		return StrategyRoundRobin
	default:
		return StrategySticky
	}
}
