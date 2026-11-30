// Package config loads the ocproxy configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zhuweiyou/ocproxy/internal/model"
)

// Config is the on-disk ocproxy configuration.
type Config struct {
	Listen             string   `json:"listen"`
	ServerKeys         []string `json:"server_keys"`
	Subscriptions      []string `json:"subscriptions"`
	Strategy           string   `json:"strategy"`
	Retry              int      `json:"retry"`
	HealthIntervalSec  int      `json:"health_interval_sec"`
	RefreshIntervalSec int      `json:"refresh_interval_sec"`
	ConnectTimeoutMS   int      `json:"connect_timeout_ms"`
	UpstreamAnonymous  string   `json:"upstream_anonymous"`
	LogLevel           string   `json:"log_level"`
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
		UpstreamAnonymous:  "https://opencode.ai/inference",
		LogLevel:           "info",
	}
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
	return cfg, nil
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
