package model

import "testing"

func TestParseStrategyOnlyAcceptsCanonicalValues(t *testing.T) {
	if ParseStrategy("fill-first") != StrategyFillFirst {
		t.Fatal("fill-first not parsed")
	}
	if ParseStrategy("round-robin") != StrategyRoundRobin {
		t.Fatal("round-robin not parsed")
	}
	for _, old := range []string{"round_robin", "rr", "polling", "roundrobin"} {
		if ParseStrategy(old) != StrategyFillFirst {
			t.Errorf("legacy value %q should fall back to fill-first", old)
		}
	}
}
