package proxypool

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

const (
	probeWorkers = 16
	probeTimeout = 7 * time.Second
	// activeProbeTimeout 是一次主动推理探测的总时限：经节点建连、TLS 握手，
	// 到拿到上游响应头为止。
	activeProbeTimeout = 20 * time.Second
	// activeProbeDrain 限定主动探测最多读多少响应体再关闭；响应体只用来拼
	// 失败信息。
	activeProbeDrain = int64(4 << 10)
	// activeProbeErrorSnippet 是主动探测失败信息里最多带多少字节的响应文本。
	activeProbeErrorSnippet = 200
	// healthyRecheck 是健康节点的复检周期：定时健康检查里，超过这个时间没测过的
	// 健康节点会再测一次，防止节点悄悄失效。
	healthyRecheck = 30 * time.Minute
)

// Recheck 立即触发一次健康复检（异步，不阻塞调用方）。
func (p *Pool) Recheck() { go p.probeDue() }

// startProbe 在订阅加载完成后后台并发探测所有节点，不阻塞第一次请求。
func (p *Pool) startProbe() {
	if p.skipProbe {
		return
	}
	p.probeOnce.Do(func() {
		channels := p.targetChannels()
		p.mu.Lock()
		p.probeReady = make(map[string]chan struct{}, len(channels))
		p.probeReadyDone = make(map[string]bool, len(channels))
		for _, ch := range channels {
			p.probeReady[ch] = make(chan struct{})
		}
		entries := append([]model.Dialer(nil), p.entries...)
		p.mu.Unlock()
		go p.probeAll(entries)
	})
}

// startHealthLoop 启动定时健康检查：死节点按间隔重试，健康节点定期复检。
func (p *Pool) startHealthLoop() {
	if p.skipProbe {
		return
	}
	p.healthOnce.Do(func() {
		tick := p.probeLoopInterval()
		if tick <= 0 {
			return
		}
		go func() {
			ticker := time.NewTicker(tick)
			defer ticker.Stop()
			for {
				select {
				case <-p.stop:
					return
				case <-ticker.C:
					p.probeDue()
				}
			}
		}()
	})
}

// probeLoopInterval 返回健康检查循环的 tick：由 health_check_interval 和
// active_probe_interval 中较小的非零值决定（两者都关闭时为 0）。tick 再按
// 该周期切细到最多 1 分钟，避免到期时刻和粗粒度 tick 对不齐时整轮被跳过。
func (p *Pool) probeLoopInterval() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	base := p.healthInterval
	if p.activeProbeInterval > 0 && (base <= 0 || p.activeProbeInterval < base) {
		base = p.activeProbeInterval
	}
	if base <= 0 {
		return 0
	}
	tick := base / 10
	if tick > time.Minute {
		tick = time.Minute
	}
	if tick < time.Second {
		tick = time.Second
	}
	return tick
}

// needsProbeLocked 判断一个节点是否有任一渠道需要本轮复检（调用方持有 p.mu）。
func (p *Pool) needsProbeLocked(d model.Dialer, now time.Time) bool {
	return p.needsProbeInChannelsLocked(d, now, p.channelsLocked(), p.activeChannelsLocked())
}

// needsProbeInChannelsLocked 是 needsProbeLocked 的主体，channels/activeChannels
// 由调用方预先算好，避免每节点重复分配。启用主动探测的渠道里，不健康节点也
// 按 active_probe_interval 限速重试（lastCheck 每次探测都会更新，TLS 失败也
// 算一次尝试）；未启用主动探测的渠道按 health_check_interval 复检。
func (p *Pool) needsProbeInChannelsLocked(d model.Dialer, now time.Time, channels []string, activeChannels map[string]bool) bool {
	key := d.Key()
	for _, ch := range channels {
		st := p.states[stateKey{channel: ch, key: key}]
		if st == nil || !st.known {
			return true
		}
		if !st.healthy {
			if activeChannels[ch] {
				if intervalDue(now, st.lastCheck, p.activeProbeInterval) {
					return true
				}
				continue
			}
			if p.healthInterval > 0 && intervalDue(now, st.lastCheck, p.healthInterval) {
				return true
			}
			continue
		}
		if p.healthInterval > 0 {
			recheck := healthyRecheck
			if p.healthInterval > recheck {
				recheck = p.healthInterval
			}
			if intervalDue(now, st.lastCheck, recheck) {
				return true
			}
		}
		if activeChannels[ch] && intervalDue(now, st.lastActive, p.activeProbeInterval) {
			return true
		}
	}
	return false
}

// activeChannelsLocked 返回配置了主动探测的渠道集合（调用方持有 p.mu）。
func (p *Pool) activeChannelsLocked() map[string]bool {
	if p.activeProbeInterval <= 0 {
		return nil
	}
	targets := p.probeTargets
	if len(targets) == 0 {
		targets = defaultProbeTargets
	}
	out := make(map[string]bool, len(targets))
	for _, t := range targets {
		if t.Active != nil {
			out[targetChannel(t)] = true
		}
	}
	return out
}

// intervalDue 判断距上次时间是否已过一个间隔。计时点由调用方记录为实际探测
// 完成时刻，tick 已切细到最多 1 分钟，所以这里不再提前容忍。
func intervalDue(now, last time.Time, interval time.Duration) bool {
	if interval <= 0 {
		return false
	}
	if last.IsZero() {
		return true
	}
	return now.Sub(last) >= interval
}

// probeDue 挑出「冷却已到期的死节点 + 超过复检周期的健康节点 + 还没测过的节点」重测。
func (p *Pool) probeDue() {
	now := time.Now()
	p.mu.Lock()
	channels := p.channelsLocked()
	activeChannels := p.activeChannelsLocked()
	var targets []model.Dialer
	for _, d := range p.entries {
		if p.needsProbeInChannelsLocked(d, now, channels, activeChannels) {
			targets = append(targets, d)
		}
	}
	p.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	p.logger.Printf("[proxypool] health check start: targets=%d", len(targets))
	healthy, ran := p.probeBatch(targets, false)
	if !ran {
		// 初始探测或订阅刷新的候选探测还在跑；tick 最多 1 分钟，下一轮会重试。
		p.logger.Printf("[proxypool] health check skipped: another probe batch is running")
		return
	}
	p.logger.Printf("[proxypool] health check done: scanned=%d healthy=%v", len(targets), healthy)
}

// waitProbe 让第一次请求最多等 probeWait，看能不能等到该渠道的健康节点消息。
func (p *Pool) waitProbe(ctx context.Context, channel string) {
	if p.skipProbe || p.firstWait <= 0 {
		return
	}
	p.mu.Lock()
	ch := p.probeReady[channel]
	p.mu.Unlock()
	if ch == nil {
		return
	}
	timer := time.NewTimer(p.firstWait)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	case <-p.stop:
	case <-ctx.Done():
	}
}

// closeProbeReadyLocked 关闭某渠道的首次探测等待信号（幂等，调用方持有 p.mu）。
func (p *Pool) closeProbeReadyLocked(channel string) {
	if p.probeReadyDone[channel] {
		return
	}
	if ch := p.probeReady[channel]; ch != nil {
		close(ch)
		p.probeReadyDone[channel] = true
	}
}

func (p *Pool) probeAll(entries []model.Dialer) {
	started := time.Now()
	healthy, _ := p.probeBatch(entries, true)
	p.mu.Lock()
	for _, ch := range p.channelsLocked() {
		p.closeProbeReadyLocked(ch)
	}
	p.mu.Unlock()
	p.logger.Printf("[proxypool] probe done: total=%d healthy=%v in %s",
		len(entries), healthy, time.Since(started).Round(time.Second))
}

// probeBatch 并发探测一批节点，按目标渠道写状态；返回各渠道的健康数量。
// 上一轮探测还没跑完时返回 ran=false，由调用方决定是否稍后重试。
// initial 为真时，某渠道一旦出现第一个健康节点就关闭该渠道的 probeReady，
// 让第一次请求能尽快放行。
func (p *Pool) probeBatch(entries []model.Dialer, initial bool) (map[string]int, bool) {
	if !p.probeRunMu.TryLock() {
		return nil, false
	}
	defer p.probeRunMu.Unlock()

	jobs := make(chan model.Dialer)
	var wg sync.WaitGroup
	healthy := map[string]int{}
	var mu sync.Mutex

	for i := 0; i < probeWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range jobs {
				gate := p.activeProbeGateFor(d.Key(), time.Now())
				results := p.probeNodeWith(p.baseCtx, d, gate)
				finishedAt := time.Now()
				p.mu.Lock()
				for _, res := range results {
					k := stateKey{channel: res.channel, key: d.Key()}
					st := p.states[k]
					if st == nil {
						st = &nodeState{}
						p.states[k] = st
					}
					st.known = true
					st.lastCheck = finishedAt
					if res.activeAttempted {
						st.lastActive = finishedAt
					}
					if res.skippedActive && res.healthy {
						// 主动探测间隔未到：只确认了 TLS，保持原有健康判定。
						if st.healthy {
							mu.Lock()
							healthy[res.channel]++
							mu.Unlock()
						}
						continue
					}
					st.latency = res.latency
					if res.healthy {
						st.healthy = true
						delete(p.cooling, k)
						if initial {
							mu.Lock()
							healthy[res.channel]++
							if healthy[res.channel] == 1 {
								p.closeProbeReadyLocked(res.channel)
							}
							mu.Unlock()
						} else {
							mu.Lock()
							healthy[res.channel]++
							mu.Unlock()
						}
					} else {
						st.healthy = false
						p.coolLocked(k, failureCooldown)
					}
				}
				p.mu.Unlock()
			}
		}()
	}

	for _, d := range entries {
		jobs <- d
	}
	close(jobs)
	wg.Wait()
	return healthy, true
}

// defaultProbeTargets keeps the historic single-target behavior for callers that
// never call SetProbeTargets (e.g. unit tests exercising the pool directly).
var defaultProbeTargets = []model.ProbeTarget{{
	Channel: model.ChannelOpencode, Addr: "opencode.ai:443", ServerName: "opencode.ai",
}}

// SetProbeTargets 设置节点要被判定为健康必须连到的上游端点。服务端传入它挂载
// 的渠道对应的目标，所以只开 kilo 的服务端只探 kilo 上游（不探 opencode）。
// 目标可以带 Active 主动探测；带了之后，节点还必须对那次真实请求返回 2xx 才算
// 健康。空列表回退到默认目标。请在 Start 之前调用，让首轮探测就用上正确的目标。
func (p *Pool) SetProbeTargets(targets []model.ProbeTarget) {
	p.mu.Lock()
	p.probeTargets = targets
	p.mu.Unlock()
}

func (p *Pool) targets() []model.ProbeTarget {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.probeTargets) == 0 {
		return defaultProbeTargets
	}
	return p.probeTargets
}

type probeTargetResult struct {
	channel         string
	healthy         bool
	latency         time.Duration
	activeAttempted bool
	skippedActive   bool
}

// activeProbeGate 控制这一轮探测里哪些渠道要发主动探测：enabled 为 false
// （总开关关闭 / 目标没有 Active）时只做 TLS；due 为 nil 表示所有渠道都到期。
type activeProbeGate struct {
	enabled bool
	due     map[string]bool
}

func (g activeProbeGate) activeDue(channel string) bool {
	if !g.enabled {
		return false
	}
	if g.due == nil {
		return true
	}
	return g.due[channel]
}

// activeProbeGateFor 按节点各渠道的 lastActive 决定本轮是否到期（调用方不持锁）。
func (p *Pool) activeProbeGateFor(key string, now time.Time) activeProbeGate {
	p.mu.Lock()
	defer p.mu.Unlock()
	activeChannels := p.activeChannelsLocked()
	if len(activeChannels) == 0 {
		return activeProbeGate{}
	}
	due := make(map[string]bool, len(activeChannels))
	for ch := range activeChannels {
		st := p.states[stateKey{channel: ch, key: key}]
		due[ch] = st == nil || intervalDue(now, st.lastActive, p.activeProbeInterval)
	}
	return activeProbeGate{enabled: true, due: due}
}

// candidateActiveGate 用于订阅刷新里的新节点：没有历史状态，到期即全探。
func (p *Pool) candidateActiveGate() activeProbeGate {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.activeChannelsLocked()) == 0 {
		return activeProbeGate{}
	}
	return activeProbeGate{enabled: true}
}

// probeNode 先做一次 1.1.1.1 隧道 TLS 握手（失败则所有渠道都判失败），再对每个
// 探测目标独立做 TLS 可达性 + 可选主动探测，返回每个目标（渠道）各自的结果。
func (p *Pool) probeNode(ctx context.Context, d model.Dialer) []probeTargetResult {
	return p.probeNodeWith(ctx, d, activeProbeGate{enabled: true})
}

func (p *Pool) probeNodeWith(ctx context.Context, d model.Dialer, gate activeProbeGate) []probeTargetResult {
	targets := p.targets()
	results := make([]probeTargetResult, len(targets))
	for i, target := range targets {
		results[i].channel = targetChannel(target)
	}
	if err := tlsProbe(ctx, d, "1.1.1.1:443", "1.1.1.1", true); err != nil {
		return results
	}
	for i, target := range targets {
		ch := targetChannel(target)
		started := time.Now()
		res := probeTargetResult{channel: ch, healthy: true}
		if err := tlsProbe(ctx, d, target.Addr, target.ServerName, target.Insecure); err != nil {
			res.healthy = false
		} else if target.Active != nil && gate.enabled {
			if !gate.activeDue(ch) {
				res.skippedActive = true
			} else {
				res.activeAttempted = true
				if err := activeProbe(ctx, d, target); err != nil {
					p.logger.Printf("[proxypool] active probe failed: channel=%s node=%s err=%v", ch, d.Label(), err)
					res.healthy = false
				}
			}
		}
		if res.healthy && !res.skippedActive {
			res.latency = time.Since(started)
		}
		results[i] = res
	}
	return results
}

// activeProbe 经节点发出目标提供的真实请求，并要求上游返回 2xx。流式响应体
// 最多读到 activeProbeDrain 就立即关闭：判定只看响应状态码。
func activeProbe(ctx context.Context, d model.Dialer, target model.ProbeTarget) error {
	probeCtx, cancel := context.WithTimeout(ctx, activeProbeTimeout)
	defer cancel()
	req, err := target.Active(probeCtx)
	if err != nil {
		return err
	}
	var rt http.RoundTripper
	if target.Transport != nil {
		built, err := target.Transport(d)
		if err != nil {
			return fmt.Errorf("active probe transport: %w", err)
		}
		rt = built
	} else {
		plain := &http.Transport{
			DialContext:           d.Dial,
			TLSHandshakeTimeout:   probeTimeout,
			ResponseHeaderTimeout: activeProbeTimeout,
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: target.Insecure},
			DisableKeepAlives:     true,
		}
		defer plain.CloseIdleConnections()
		rt = plain
	}
	if closer, ok := rt.(interface{ CloseIdleConnections() }); ok {
		defer closer.CloseIdleConnections()
	}
	client := &http.Client{
		Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, activeProbeDrain))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > activeProbeErrorSnippet {
			snippet = snippet[:activeProbeErrorSnippet]
		}
		return fmt.Errorf("active probe: upstream status %d: %s", resp.StatusCode, snippet)
	}
	return nil
}

func tlsProbe(ctx context.Context, d model.Dialer, addr, serverName string, insecure bool) error {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	conn, err := d.Dial(probeCtx, "tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := probeCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	tlsConn := tls.Client(conn, &tls.Config{
		ServerName:         serverName,
		NextProtos:         []string{"http/1.1"},
		InsecureSkipVerify: insecure,
	})
	return tlsConn.HandshakeContext(probeCtx)
}
