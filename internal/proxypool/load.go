package proxypool

// 本文件负责节点池的加载：拉取订阅、解析为拨号出口、合并去重并初始化状态。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/proxyparse"
)

func (p *Pool) load(ctx context.Context) error {
	p.mu.Lock()
	if p.loaded {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()

	p.loadMu.Lock()
	defer p.loadMu.Unlock()
	p.mu.Lock()
	if p.loaded {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()

	// 加载失败后冷却期内不重复拉取：避免每个转发请求都在热路径上下载订阅。
	if p.loadErr != nil && time.Since(p.loadAt) < loadRetryCooldown {
		return p.loadErr
	}
	p.loadAt = time.Now()

	if err := p.reload(ctx); err != nil {
		p.loadErr = err
		return err
	}
	p.loadErr = nil
	p.mu.Lock()
	p.loaded = true
	p.mu.Unlock()
	p.startProbe()
	p.startHealthLoop()
	p.startRefreshLoop()
	return nil
}

func (p *Pool) reload(ctx context.Context) error {
	dialers, groups, skipped, err := p.fetchDialers(ctx)
	if err != nil {
		return err
	}
	channels := p.targetChannels()
	states := make(map[stateKey]*nodeState, len(dialers)*len(channels))
	for _, d := range dialers {
		for _, ch := range channels {
			states[stateKey{channel: ch, key: d.Key()}] = &nodeState{}
		}
	}
	p.mu.Lock()
	p.entries = dialers
	p.next = make(map[string]int)
	p.current = make(map[string]model.Dialer)
	p.cooling = make(map[stateKey]time.Time)
	p.states = states
	p.groups = groups
	p.mu.Unlock()
	p.logger.Printf("[proxypool] subscriptions loaded: %d nodes (skipped %d)", len(dialers), skipped)
	return nil
}

// fetchDialers 拉取所有订阅地址并合并去重（按 Key）；同时记录每个节点来自哪个订阅。
func (p *Pool) fetchDialers(ctx context.Context) ([]model.Dialer, map[string]string, int, error) {
	if len(p.urls) == 0 {
		return nil, nil, 0, ErrNotConfigured
	}
	var (
		merged   []model.Dialer
		groups   = map[string]string{}
		seen     = map[string]bool{}
		skipped  int
		firstErr error
	)
	for i, rawURL := range p.urls {
		label := subscriptionLabel(i, rawURL)
		dialers, skip, err := p.fetchOne(ctx, rawURL)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		skipped += skip
		for _, d := range dialers {
			if seen[d.Key()] {
				continue
			}
			seen[d.Key()] = true
			groups[d.Key()] = label
			merged = append(merged, d)
		}
	}
	if len(merged) == 0 {
		if firstErr != nil {
			return nil, groups, skipped, firstErr
		}
		return nil, groups, skipped, fmt.Errorf("%w", ErrEmpty)
	}
	return merged, groups, skipped, nil
}

// subscriptionLabel 生成订阅的展示名：序号 + 主机名（不暴露完整 URL/令牌）。
func subscriptionLabel(index int, rawURL string) string {
	label := fmt.Sprintf("订阅 %d", index+1)
	if parsed, err := url.Parse(rawURL); err == nil && parsed.Host != "" {
		label += " · " + parsed.Host
	}
	return label
}

func (p *Pool) fetchOne(ctx context.Context, rawURL string) ([]model.Dialer, int, error) {
	if path, ok := localSubscriptionPath(rawURL); ok {
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, 0, p.redact(err, rawURL)
		}
		dialers, skipped := proxyparse.ParseSubscription(body)
		if len(dialers) == 0 {
			return nil, skipped, fmt.Errorf("%w (skipped %d unsupported entries)", ErrEmpty, skipped)
		}
		return dialers, skipped, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, p.redact(err, rawURL)
	}
	req.Header.Set("User-Agent", "ocbase-proxypool/1")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, 0, p.redact(err, rawURL)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("fetch subscription: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionBytes))
	if err != nil {
		return nil, 0, err
	}
	dialers, skipped := proxyparse.ParseSubscription(body)
	if len(dialers) == 0 {
		return nil, skipped, fmt.Errorf("%w (skipped %d unsupported entries)", ErrEmpty, skipped)
	}
	return dialers, skipped, nil
}

// redact 把错误信息里的订阅地址替换掉，避免把带 token 的 URL 写进日志。
// localSubscriptionPath accepts file:// URLs and plain filesystem paths.
// Bare http(s) URLs are fetched over the network instead.
func localSubscriptionPath(raw string) (string, bool) {
	if strings.HasPrefix(raw, "file://") {
		return strings.TrimPrefix(raw, "file://"), true
	}
	if strings.Contains(raw, "://") {
		return "", false
	}
	if info, err := os.Stat(raw); err == nil && !info.IsDir() {
		return raw, true
	}
	return "", false
}

func (p *Pool) redact(err error, rawURL string) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	if rawURL != "" {
		message = strings.ReplaceAll(message, rawURL, "<subscription>")
	}
	return errors.New(message)
}
