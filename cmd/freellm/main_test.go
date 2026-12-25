package main

import (
	"context"
	"testing"

	"github.com/zhuweiyou/freellm/internal/config"
)

func TestProbeTargetsByChannel(t *testing.T) {
	cfg := config.Default()
	both := probeTargets(cfg, []string{config.ChannelOpencode, config.ChannelKilo})
	if len(both) != 2 {
		t.Fatalf("both channels: want 2 targets, got %d (%+v)", len(both), both)
	}
	if both[0].ServerName != "opencode.ai" || both[0].Addr != "opencode.ai:443" || both[0].Channel != config.ChannelOpencode {
		t.Errorf("opencode target wrong: %+v", both[0])
	}
	if both[1].ServerName != "ai-gateway.kilo.ai" || both[1].Channel != config.ChannelKilo {
		t.Errorf("kilo target wrong: %+v", both[1])
	}
	kiloOnly := probeTargets(cfg, []string{config.ChannelKilo})
	if len(kiloOnly) != 1 || kiloOnly[0].ServerName != "ai-gateway.kilo.ai" {
		t.Errorf("kilo-only targets wrong: %+v", kiloOnly)
	}
}

func TestProbeTargetsCarryActiveProbes(t *testing.T) {
	cfg := config.Default()
	both := probeTargets(cfg, []string{config.ChannelOpencode, config.ChannelKilo})
	if both[0].Active == nil {
		t.Error("opencode target has no active probe")
	}
	if both[0].Transport == nil {
		t.Error("opencode target has no probe transport")
	}
	if both[1].Active == nil {
		t.Error("kilo target has no active probe")
	}
	if both[1].Transport != nil {
		t.Error("kilo target unexpectedly has a probe transport (should use plain HTTP)")
	}
	req, err := both[0].Active(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := req.URL.String(); got != "https://opencode.ai/inference/openai/v1/chat/completions" {
		t.Errorf("opencode active probe url = %s", got)
	}
	kreq, err := both[1].Active(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := kreq.URL.String(); got != "https://ai-gateway.kilo.ai/api/v1/chat/completions" {
		t.Errorf("kilo active probe url = %s", got)
	}
}

func TestProbeTargetsDisabledWhenIntervalIsZero(t *testing.T) {
	cfg := config.Default()
	cfg.ActiveProbeInterval = 0
	both := probeTargets(cfg, []string{config.ChannelOpencode, config.ChannelKilo})
	if len(both) != 2 {
		t.Fatalf("want 2 targets, got %d", len(both))
	}
	for _, target := range both {
		if target.Active != nil {
			t.Errorf("%s target still has an active probe when interval is 0", target.Channel)
		}
		if target.Transport != nil {
			t.Errorf("%s target still has a probe transport when interval is 0", target.Channel)
		}
	}
}
