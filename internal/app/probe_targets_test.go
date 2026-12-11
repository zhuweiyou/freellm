package app

import (
	"testing"

	"github.com/zhuweiyou/freellm/internal/config"
)

func TestChannelProbeTargets(t *testing.T) {
	cfg := config.Default()
	// Default() builds defaults but does not Normalize; fill the upstreams so the
	// test does not depend on Normalize order.
	if cfg.UpstreamAnonymous == "" {
		cfg.UpstreamAnonymous = config.DefaultOpencodeBaseURL
	}
	if cfg.UpstreamKilo == "" {
		cfg.UpstreamKilo = config.DefaultKiloBaseURL
	}

	both := channelProbeTargets(cfg, true, true)
	if len(both) != 2 {
		t.Fatalf("both channels: want 2 targets, got %d (%+v)", len(both), both)
	}
	if both[0].ServerName != "opencode.ai" || both[0].Addr != "opencode.ai:443" {
		t.Errorf("opencode target wrong: %+v", both[0])
	}
	if both[1].ServerName != "ai-gateway.kilo.ai" || both[1].Addr != "ai-gateway.kilo.ai:443" {
		t.Errorf("kilo target wrong: %+v", both[1])
	}

	kiloOnly := channelProbeTargets(cfg, false, true)
	if len(kiloOnly) != 1 || kiloOnly[0].ServerName != "ai-gateway.kilo.ai" {
		t.Errorf("kilo-only should probe only the kilo upstream, got %+v", kiloOnly)
	}

	opencodeOnly := channelProbeTargets(cfg, true, false)
	if len(opencodeOnly) != 1 || opencodeOnly[0].ServerName != "opencode.ai" {
		t.Errorf("opencode-only should probe only the opencode upstream, got %+v", opencodeOnly)
	}
}
