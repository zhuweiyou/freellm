package config

import (
	"net"
	"net/url"
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
)

// HasChannel reports whether channels contains the given channel name.
func HasChannel(channels []string, target string) bool {
	for _, channel := range channels {
		if strings.EqualFold(strings.TrimSpace(channel), target) {
			return true
		}
	}
	return false
}

// ProbeTargets returns the upstream TLS probe targets for the mounted channels.
func ProbeTargets(cfg Config, channels []string) []model.ProbeTarget {
	var targets []model.ProbeTarget
	for _, channel := range channels {
		switch channel {
		case ChannelOpencode:
			if target, ok := probeTargetFromURL(cfg.UpstreamOpencode); ok {
				targets = append(targets, target)
			}
		case ChannelKilo:
			if target, ok := probeTargetFromURL(cfg.UpstreamKilo); ok {
				targets = append(targets, target)
			}
		}
	}
	return targets
}

func probeTargetFromURL(raw string) (model.ProbeTarget, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return model.ProbeTarget{}, false
	}
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	return model.ProbeTarget{Addr: net.JoinHostPort(parsed.Hostname(), port), ServerName: parsed.Hostname()}, true
}
