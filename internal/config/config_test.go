package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

func TestNormalizeCanonicalizesStrategyAndChannels(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{" key "}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.Channels = []string{"KILO", "kilo"}
	cfg.Strategy = "round-robin"
	normalized, err := Normalize(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(normalized.Channels) != 1 || normalized.Channels[0] != ChannelKilo {
		t.Fatalf("channels = %v", normalized.Channels)
	}
	if normalized.Strategy != model.StrategyRoundRobin {
		t.Fatalf("strategy = %q", normalized.Strategy)
	}
	if normalized.ServerKeys[0] != "key" {
		t.Fatalf("server key = %q", normalized.ServerKeys[0])
	}
}

func TestNormalizeRejectsUnknownChannel(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.Channels = []string{"unknown"}
	if _, err := Normalize(cfg); err == nil {
		t.Fatal("expected unknown channel error")
	}
}

func TestParseChannelStrict(t *testing.T) {
	for _, value := range []string{"opencode", "KILO"} {
		if _, ok := ParseChannel(value); !ok {
			t.Errorf("ParseChannel(%q) failed", value)
		}
	}
	if _, ok := ParseChannel("unknown"); ok {
		t.Fatal("ParseChannel accepted unknown channel")
	}
}

func TestLoadTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `listen = "127.0.0.1:9999"
server_keys = ["key"]
subscriptions = ["file:///tmp/sub.yaml"]
channels = ["kilo"]
strategy = "round-robin"
retry = 2
health_check_interval = "5m"
subscription_refresh_interval = "15m"
connect_timeout = "7s"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:9999" || cfg.Retry != 2 || cfg.Strategy != model.StrategyRoundRobin {
		t.Fatalf("loaded config = %+v", cfg)
	}
	if cfg.HealthCheckInterval != 5*time.Minute || cfg.SubscriptionRefreshInterval != 15*time.Minute || cfg.ConnectTimeout != 7*time.Second {
		t.Fatalf("durations = %s/%s/%s", cfg.HealthCheckInterval, cfg.SubscriptionRefreshInterval, cfg.ConnectTimeout)
	}
}

func TestDefaultsUse30MinuteHealthAndActiveProbeIntervals(t *testing.T) {
	cfg := Default()
	if cfg.HealthCheckInterval != 30*time.Minute {
		t.Fatalf("health check interval = %s, want 30m", cfg.HealthCheckInterval)
	}
	if cfg.ActiveProbeInterval != 30*time.Minute {
		t.Fatalf("active probe interval = %s, want 30m", cfg.ActiveProbeInterval)
	}
}

func TestLoadTOMLIntervals(t *testing.T) {
	cases := []struct {
		name       string
		extra      string
		wantHealth time.Duration
		wantActive time.Duration
	}{
		{name: "defaults when omitted", wantHealth: 30 * time.Minute, wantActive: 30 * time.Minute},
		{name: "custom durations", extra: "health_check_interval = \"1h\"\nactive_probe_interval = \"1h30m\"\n", wantHealth: time.Hour, wantActive: 90 * time.Minute},
		{name: "zero disables active probe", extra: "active_probe_interval = \"0s\"\n", wantHealth: 30 * time.Minute, wantActive: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			content := "server_keys = [\"key\"]\nsubscriptions = [\"file:///tmp/sub.yaml\"]\n" + tc.extra
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.HealthCheckInterval != tc.wantHealth || cfg.ActiveProbeInterval != tc.wantActive {
				t.Fatalf("health=%s active=%s, want %s/%s", cfg.HealthCheckInterval, cfg.ActiveProbeInterval, tc.wantHealth, tc.wantActive)
			}
		})
	}
}

func TestLoadTOMLRejectsInvalidActiveProbeInterval(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `server_keys = ["key"]
subscriptions = ["file:///tmp/sub.yaml"]
active_probe_interval = "not-a-duration"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected invalid duration error")
	}
}

func TestLoadTOMLRejectsUnknownKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `listen = "127.0.0.1:9999"
server_keys = ["key"]
subscriptions = ["file:///tmp/sub.yaml"]
unknown_key = true
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected unknown key error")
	}
}
