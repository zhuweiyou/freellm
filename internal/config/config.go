// Package config loads the freellm configuration.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/zhuweiyou/freellm/internal/model"
)

// Supported channels (upstream APIs a subscription can be proxied to). The
// canonical names live in the shared model package; these aliases keep the
// config-facing spelling in one place.
const (
	// ChannelOpencode proxies the opencode.ai gateway through opencode2api.
	ChannelOpencode = model.ChannelOpencode
	// ChannelKilo proxies the Kilo AI Gateway (OpenAI-compatible, anonymous tier).
	ChannelKilo = model.ChannelKilo

	// DefaultKiloBaseURL is the OpenAI-compatible entry of the Kilo AI Gateway.
	DefaultKiloBaseURL = "https://ai-gateway.kilo.ai/api/v1"
	// DefaultOpencodeBaseURL is the anonymous upstream of opencode.ai.
	DefaultOpencodeBaseURL = "https://opencode.ai/inference"
)

// AllChannels is the full set of channels the gateway serves by default.
var AllChannels = []string{ChannelOpencode, ChannelKilo}

// Config is the on-disk freellm configuration.
//
// A freellm server can mount every channel at once (opencode + kilo, the default)
// or be restricted to a subset via the "channels" field. Within an instance all
// mounted channels share one port, one key and one merged model catalog; each
// request is routed by model. The magpie sidecar sets Channels programmatically
// to host a single-channel instance per provider.
type Config struct {
	Listen                      string         `toml:"listen"`
	ServerKeys                  []string       `toml:"server_keys"`
	Subscriptions               []string       `toml:"subscriptions"`
	Strategy                    model.Strategy `toml:"strategy"`
	Retry                       int            `toml:"retry"`
	HealthCheckInterval         time.Duration  `toml:"health_check_interval"`
	SubscriptionRefreshInterval time.Duration  `toml:"subscription_refresh_interval"`
	ConnectTimeout              time.Duration  `toml:"connect_timeout"`
	UpstreamOpencode            string         `toml:"upstream_opencode,omitempty"`
	UpstreamKilo                string         `toml:"upstream_kilo,omitempty"`
	LogLevel                    string         `toml:"log_level"`

	// WarpEnabled routes the opencode anonymous free lane through the userspace
	// WARP egress pool instead of the subscription's proxy nodes. Leave it off
	// (the default) to keep the old behaviour: every request leaves through a
	// proxy node of the subscription.
	WarpEnabled bool `toml:"warp_enabled,omitempty"`
	// WarpPoolSize bounds the number of WARP exits kept registered. Zero means
	// the opencode2api default (2).
	WarpPoolSize int `toml:"warp_pool_size,omitempty"`
	// WarpStack is the tunnel address family: "ipv6" (default) or "ipv4".
	WarpStack string `toml:"warp_stack,omitempty"`
	// WarpSourceIPv6 is an outer IPv6 prefix (usually a routed /64) each WARP
	// exit binds its WireGuard socket to. Rotating the source is what gives a
	// replacement exit a new public egress instead of reusing a spent one.
	WarpSourceIPv6 string `toml:"warp_source_ipv6,omitempty"`

	// Channels restricts which channels this gateway mounts. Empty (or omitted)
	// means all channels. A server sets it from the config file, e.g.
	// channels = ["opencode"] or ["kilo"]; the magpie sidecar also sets it
	// programmatically to a single channel per provider instance.
	Channels []string `toml:"channels,omitempty"`
}

// Default returns a configuration with the documented defaults.
func Default() Config {
	return Config{
		Listen:                      "127.0.0.1:8090",
		Strategy:                    model.StrategyFillFirst,
		Retry:                       3,
		HealthCheckInterval:         10 * time.Minute,
		SubscriptionRefreshInterval: 30 * time.Minute,
		ConnectTimeout:              60 * time.Second,
		UpstreamOpencode:            DefaultOpencodeBaseURL,
		UpstreamKilo:                DefaultKiloBaseURL,
		LogLevel:                    "info",
	}
}

// ParseChannel maps a configured channel name to its canonical constant.
func ParseChannel(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ChannelOpencode:
		return ChannelOpencode, true
	case ChannelKilo:
		return ChannelKilo, true
	default:
		return "", false
	}
}

// NormalizeStrategy canonicalizes the strategy values accepted by config.
func NormalizeStrategy(value model.Strategy) model.Strategy {
	return model.ParseStrategy(string(value))
}

// Load reads and normalizes a TOML configuration file. Unknown keys are
// rejected so a typo does not silently change the running configuration.
func Load(path string) (Config, error) {
	cfg := Default()
	metadata, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if undecoded := metadata.Undecoded(); len(undecoded) > 0 {
		return Config{}, fmt.Errorf("parse %s: unknown keys: %s", path, undecoded)
	}
	return Normalize(cfg)
}

// Normalize validates values and applies fallbacks.
func Normalize(cfg Config) (Config, error) {
	defaults := Default()
	if strings.TrimSpace(cfg.Listen) == "" {
		cfg.Listen = defaults.Listen
	}
	channels, err := normalizeChannels(cfg.Channels)
	if err != nil {
		return Config{}, err
	}
	cfg.Channels = channels
	cfg.ServerKeys = cleanList(cfg.ServerKeys)
	if len(cfg.ServerKeys) == 0 {
		return Config{}, errors.New("server_keys must contain at least one local key")
	}
	cfg.Subscriptions = cleanList(cfg.Subscriptions)
	if len(cfg.Subscriptions) == 0 {
		return Config{}, errors.New("subscriptions must contain at least one subscription URL or file:// path")
	}
	cfg.Strategy = NormalizeStrategy(cfg.Strategy)
	if cfg.Retry < 1 {
		cfg.Retry = defaults.Retry
	}
	if cfg.Retry > 20 {
		cfg.Retry = 20
	}
	if cfg.HealthCheckInterval < 0 {
		cfg.HealthCheckInterval = 0
	}
	if cfg.SubscriptionRefreshInterval < 0 {
		cfg.SubscriptionRefreshInterval = 0
	}
	if cfg.ConnectTimeout < time.Second {
		cfg.ConnectTimeout = defaults.ConnectTimeout
	}
	if strings.TrimSpace(cfg.UpstreamOpencode) == "" {
		cfg.UpstreamOpencode = defaults.UpstreamOpencode
	}
	cfg.UpstreamOpencode = strings.TrimRight(strings.TrimSpace(cfg.UpstreamOpencode), "/")
	if strings.TrimSpace(cfg.UpstreamKilo) == "" {
		cfg.UpstreamKilo = defaults.UpstreamKilo
	}
	cfg.UpstreamKilo = strings.TrimRight(strings.TrimSpace(cfg.UpstreamKilo), "/")

	// WARP tuning is only meaningful with the switch on, but validate it either
	// way so a typo is reported instead of silently ignored once it is enabled.
	cfg.WarpStack = strings.ToLower(strings.TrimSpace(cfg.WarpStack))
	switch cfg.WarpStack {
	case "", "ipv6", "ipv4":
	default:
		return Config{}, fmt.Errorf("warp_stack: unknown stack %q (valid: ipv6, ipv4)", cfg.WarpStack)
	}
	if cfg.WarpPoolSize < 0 {
		return Config{}, errors.New("warp_pool_size must not be negative")
	}
	if cfg.WarpPoolSize > 32 {
		cfg.WarpPoolSize = 32
	}
	cfg.WarpSourceIPv6 = strings.TrimSpace(cfg.WarpSourceIPv6)
	if cfg.WarpSourceIPv6 != "" {
		if _, err := netip.ParsePrefix(cfg.WarpSourceIPv6); err != nil {
			return Config{}, fmt.Errorf("warp_source_ipv6: %w", err)
		}
	}
	return cfg, nil
}

// normalizeChannels validates a channel restriction to the canonical set; empty
// input stays nil (meaning "all channels"). Unknown names are an error so a typo
// in "channels" does not silently change which channels are served.
func normalizeChannels(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		channel, ok := strictChannel(value)
		if !ok {
			return nil, fmt.Errorf("channels: unknown channel %q (valid: %s, %s)", value, ChannelOpencode, ChannelKilo)
		}
		if seen[channel] {
			continue
		}
		seen[channel] = true
		out = append(out, channel)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// strictChannel normalizes a channel name and reports whether it is valid.
func strictChannel(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ChannelOpencode:
		return ChannelOpencode, true
	case ChannelKilo:
		return ChannelKilo, true
	default:
		return "", false
	}
}

func cleanList(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
