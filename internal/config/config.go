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
// There is intentionally no "channel" switch: a freellm server serves every
// channel at once (opencode + kilo) on the same port, merging their model
// catalogs and routing each request by model. The `Channels` field is internal
// (json:"-") and only used by the magpie sidecar to host a single-channel
// instance per provider; it is never read from the config file.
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

	// Channels restricts which channels a gateway instance mounts. Empty means
	// "all channels". Not serialized; set by the sidecar for per-provider
	// instances.
	Channels []string `json:"-"`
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
	cfg.Channels = normalizeChannels(cfg.Channels)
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

// normalizeChannels maps an internal channel restriction to the canonical set;
// empty input stays empty (meaning "all channels").
func normalizeChannels(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		channel := ParseChannel(raw)
		if seen[channel] {
			continue
		}
		seen[channel] = true
		out = append(out, channel)
	}
	return out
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
