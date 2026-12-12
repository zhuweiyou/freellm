package model

import "strings"

// Strategy is the node selection strategy used by the proxy pool.
type Strategy string

const (
	// StrategyFillFirst keeps using the current node until it fails.
	StrategyFillFirst Strategy = "fill-first"
	// StrategyRoundRobin rotates nodes on every request.
	StrategyRoundRobin Strategy = "round-robin"
)

// String returns the canonical config spelling.
func (s Strategy) String() string {
	if s == StrategyRoundRobin {
		return string(StrategyRoundRobin)
	}
	return string(StrategyFillFirst)
}

// ParseStrategy parses the canonical config values. Unknown values fall back
// to fill-first; no legacy aliases are accepted.
func ParseStrategy(value string) Strategy {
	if Strategy(strings.TrimSpace(value)) == StrategyRoundRobin {
		return StrategyRoundRobin
	}
	return StrategyFillFirst
}
