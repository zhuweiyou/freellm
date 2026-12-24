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
		p.mu.Lock()
		p.probeReady = make(chan struct{})
		entries := append([]model.Dialer(nil), p.entries...)
		p.mu.Unlock()
		go p.probeAll(entries)
	})
}

// startHealthLoop 启动定时健康检查：死节点冷却到期后重试，健康节点定期复检。
func (p *Pool) startHealthLoop() {
	if p.skipProbe || p.healthInterval <= 0 {
		return
	}
	p.healthOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(p.healthInterval)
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

// probeDue 挑出「冷却已到期的死节点 + 超过复检周期的健康节点 + 还没测过的节点」重测。
func (p *Pool) probeDue() {
	now := time.Now()
	p.mu.Lock()
	var targets []model.Dialer
	for _, d := range p.entries {
		st := p.states[d.Key()]
		if st == nil || !st.known {
			targets = append(targets, d)
			continue
		}
		if st.healthy {
			if now.Sub(st.lastCheck) >= healthyRecheck {
				targets = append(targets, d)
			}
			continue
		}
		// 死节点每轮都重试（冷却只影响“被选中服务”，不影响探测）。
		targets = append(targets, d)
	}
	p.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	p.logger.Printf("[proxypool] health check start: targets=%d", len(targets))
	healthy := p.probeBatch(targets, false)
	p.logger.Printf("[proxypool] health check done: scanned=%d healthy=%d", len(targets), healthy)
}

// waitProbe 让第一次请求最多等 probeWait，看能不能等到健康节点消息。
func (p *Pool) waitProbe(ctx context.Context) {
	if p.skipProbe || p.firstWait <= 0 {
		return
	}
	p.mu.Lock()
	ch := p.probeReady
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

func (p *Pool) probeAll(entries []model.Dialer) {
	started := time.Now()
	healthy := p.probeBatch(entries, true)
	p.probeReadyOnce.Do(func() { close(p.probeReady) })
	p.logger.Printf("[proxypool] probe done: total=%d healthy=%d dead=%d in %s",
		len(entries), healthy, len(entries)-healthy, time.Since(started).Round(time.Second))
}

// probeBatch 并发探测一批节点，返回健康数量。initial 为真时，一旦出现第一个健康
// 节点就关闭 probeReady，让第一次请求能尽快放行。
func (p *Pool) probeBatch(entries []model.Dialer, initial bool) int {
	if !p.probeRunMu.TryLock() {
		return 0 // 上一轮还没跑完，跳过这一轮，避免叠加
	}
	defer p.probeRunMu.Unlock()

	jobs := make(chan model.Dialer)
	var wg sync.WaitGroup
	var mu sync.Mutex
	healthy := 0

	for i := 0; i < probeWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range jobs {
				ok, latency := p.probeNode(p.baseCtx, d)
				p.mu.Lock()
				st := p.states[d.Key()]
				if st == nil {
					st = &nodeState{}
					p.states[d.Key()] = st
				}
				st.known = true
				st.latency = latency
				st.lastCheck = time.Now()
				if ok {
					st.healthy = true
					delete(p.cooling, d.Key())
				} else {
					st.healthy = false
					p.coolLocked(d.Key(), failureCooldown)
				}
				p.mu.Unlock()
				if ok {
					mu.Lock()
					healthy++
					if initial && healthy == 1 {
						p.probeReadyOnce.Do(func() { close(p.probeReady) })
					}
					mu.Unlock()
				}
			}
		}()
	}

	for _, d := range entries {
		jobs <- d
	}
	close(jobs)
	wg.Wait()
	return healthy
}

// defaultProbeTargets keeps the historic single-target behavior for callers that
// never call SetProbeTargets (e.g. unit tests exercising the pool directly).
var defaultProbeTargets = []model.ProbeTarget{{Addr: "opencode.ai:443", ServerName: "opencode.ai"}}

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

// probeNode 先做真实 TLS 握手：1.1.1.1 验隧道，再对每个已启用渠道的上游验目标
// 可达；随后对带主动探测（ActiveProbe）的目标，经该节点发一次真实的最小推理
// 请求，只有上游 2xx 才算这个节点健康。任一检查不通过即判该节点不健康。
func (p *Pool) probeNode(ctx context.Context, d model.Dialer) (bool, time.Duration) {
	started := time.Now()
	if err := tlsProbe(ctx, d, "1.1.1.1:443", "1.1.1.1", true); err != nil {
		return false, 0
	}
	for _, target := range p.targets() {
		if err := tlsProbe(ctx, d, target.Addr, target.ServerName, target.Insecure); err != nil {
			return false, 0
		}
		if target.Active != nil {
			if err := activeProbe(ctx, d, target); err != nil {
				p.logger.Printf("[proxypool] active probe failed: node=%s err=%v", d.Label(), err)
				return false, 0
			}
		}
	}
	return true, time.Since(started)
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
