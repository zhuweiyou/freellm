// Package config loads the freellm configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
)

// Supported channels (upstream APIs a subscription can be proxied to).
const (
	// ChannelOpencode proxies the opencode.ai gateway through opencode2api.
	ChannelOpencode = "opencode"
	// ChannelKilo proxies the Kilo AI Gateway (OpenAI-compatible, anonymous tier).
	ChannelKilo = "kilo"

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
	Listen             string   `json:"listen"`
	ServerKeys         []string `json:"server_keys"`
	Subscriptions      []string `json:"subscriptions"`
	Strategy           string   `json:"strategy"`
	Retry              int      `json:"retry"`
	HealthIntervalSec  int      `json:"health_interval_sec"`
	RefreshIntervalSec int      `json:"refresh_interval_sec"`
	ConnectTimeoutMS   int      `json:"connect_timeout_ms"`
	UpstreamAnonymous  string   `json:"upstream_anonymous,omitempty"`
	UpstreamKilo       string   `json:"upstream_kilo,omitempty"`
	LogLevel           string   `json:"log_level"`

	// Channels restricts which channels this gateway mounts. Empty (or omitted)
	// means all channels. A server sets it from the config file, e.g.
	// "channels": ["opencode"] or ["kilo"]; the magpie sidecar also sets it
	// programmatically to a single channel per provider instance.
	Channels []string `json:"channels,omitempty"`
}

// Default returns a configuration with the documented defaults.
func Default() Config {
	return Config{
		Listen:             "127.0.0.1:8090",
		Strategy:           "fill-first",
		Retry:              3,
		HealthIntervalSec:  600,
		RefreshIntervalSec: 1800,
		ConnectTimeoutMS:   60000,
		UpstreamAnonymous:  DefaultOpencodeBaseURL,
		UpstreamKilo:       DefaultKiloBaseURL,
		LogLevel:           "info",
	}
}

// ParseChannel normalizes a channel value; unknown values fall back to opencode.
func ParseChannel(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), ChannelKilo) {
		return ChannelKilo
	}
	return ChannelOpencode
}

// Load reads and normalizes a JSON configuration file.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	}
	cfg := Default()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if decoder.More() {
		return Config{}, errors.New("configuration contains trailing data")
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
	switch model.ParseStrategy(cfg.Strategy) {
	case model.StrategyRoundRobin:
		cfg.Strategy = model.ConfigStrategyRoundRobin
	default:
		cfg.Strategy = model.ConfigStrategyFillFirst
	}
	if cfg.Retry < 1 {
		cfg.Retry = defaults.Retry
	}
	if cfg.Retry > 20 {
		cfg.Retry = 20
	}
	if cfg.HealthIntervalSec < 0 {
		cfg.HealthIntervalSec = 0
	}
	if cfg.RefreshIntervalSec < 0 {
		cfg.RefreshIntervalSec = 0
	}
	if cfg.ConnectTimeoutMS < 1000 {
		cfg.ConnectTimeoutMS = defaults.ConnectTimeoutMS
	}
	if strings.TrimSpace(cfg.UpstreamAnonymous) == "" {
		cfg.UpstreamAnonymous = defaults.UpstreamAnonymous
	}
	cfg.UpstreamAnonymous = strings.TrimRight(strings.TrimSpace(cfg.UpstreamAnonymous), "/")
	if strings.TrimSpace(cfg.UpstreamKilo) == "" {
		cfg.UpstreamKilo = defaults.UpstreamKilo
	}
	cfg.UpstreamKilo = strings.TrimRight(strings.TrimSpace(cfg.UpstreamKilo), "/")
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
