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

func TestNormalizeWarpDefaults(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	normalized, err := Normalize(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.WarpEnabled {
		t.Fatal("warp_enabled must default to false so the proxy path is unchanged")
	}
	if normalized.WarpStack != "" {
		t.Fatalf("warp_stack = %q, want empty default", normalized.WarpStack)
	}
	if normalized.WarpPoolSize != 0 {
		t.Fatalf("warp_pool_size = %d, want 0 meaning the opencode2api default", normalized.WarpPoolSize)
	}
	if normalized.WarpSourceIPv6 != "" {
		t.Fatalf("warp_source_ipv6 = %q, want empty", normalized.WarpSourceIPv6)
	}
}

func TestNormalizeWarpStackIsCaseInsensitive(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.WarpStack = "  IPv6 "
	normalized, err := Normalize(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.WarpStack != "ipv6" {
		t.Fatalf("warp_stack = %q", normalized.WarpStack)
	}
}

func TestNormalizeWarpRejectsUnknownStack(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.WarpStack = "ipv7"
	if _, err := Normalize(cfg); err == nil {
		t.Fatal("expected unknown warp stack error")
	}
}

func TestNormalizeWarpRejectsNegativePoolSize(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.WarpPoolSize = -1
	if _, err := Normalize(cfg); err == nil {
		t.Fatal("expected negative warp_pool_size error")
	}
}

func TestNormalizeWarpClampsPoolSize(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.WarpPoolSize = 999
	normalized, err := Normalize(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.WarpPoolSize != 32 {
		t.Fatalf("warp_pool_size = %d, want clamp to 32", normalized.WarpPoolSize)
	}
}

func TestNormalizeWarpRejectsBadSourcePrefix(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.WarpSourceIPv6 = "not-a-prefix"
	if _, err := Normalize(cfg); err == nil {
		t.Fatal("expected warp_source_ipv6 parse error")
	}
}

func TestNormalizeWarpAcceptsSourcePrefix(t *testing.T) {
	cfg := Default()
	cfg.ServerKeys = []string{"key"}
	cfg.Subscriptions = []string{"file:///tmp/sub.yaml"}
	cfg.WarpSourceIPv6 = " 2a09:bac5:4304:dc::/64 "
	normalized, err := Normalize(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.WarpSourceIPv6 != "2a09:bac5:4304:dc::/64" {
		t.Fatalf("warp_source_ipv6 = %q", normalized.WarpSourceIPv6)
	}
}

func TestLoadTOMLWarpKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `listen = "127.0.0.1:9999"
server_keys = ["key"]
subscriptions = ["file:///tmp/sub.yaml"]
warp_enabled = true
warp_pool_size = 6
warp_stack = "ipv6"
warp_source_ipv6 = "2a09:bac5:4304:dc::/64"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.WarpEnabled {
		t.Fatal("warp_enabled not loaded")
	}
	if cfg.WarpPoolSize != 6 {
		t.Fatalf("warp_pool_size = %d", cfg.WarpPoolSize)
	}
	if cfg.WarpStack != "ipv6" {
		t.Fatalf("warp_stack = %q", cfg.WarpStack)
	}
	if cfg.WarpSourceIPv6 != "2a09:bac5:4304:dc::/64" {
		t.Fatalf("warp_source_ipv6 = %q", cfg.WarpSourceIPv6)
	}
}

func TestLoadTOMLWarpDefaultsOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `server_keys = ["key"]
subscriptions = ["file:///tmp/sub.yaml"]
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WarpEnabled {
		t.Fatal("warp_enabled must stay off when the key is absent")
	}
}
