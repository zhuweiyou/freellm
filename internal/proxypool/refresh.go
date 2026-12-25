package proxypool

import (
	"context"
	"sync"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

type nodeProbeResult struct {
	healthy         bool
	latency         time.Duration
	activeAttempted bool
}

// startRefreshLoop 定时重新拉取订阅。默认策略是「先把新节点探测完，再整体切换」，
// 这样刷新过程中旧节点一直可用，也不会把请求打到未验证的新节点上。
func (p *Pool) startRefreshLoop() {
	if p.skipProbe || p.refreshEvery <= 0 {
		return
	}
	p.refreshOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(p.refreshEvery)
			defer ticker.Stop()
			for {
				select {
				case <-p.stop:
					return
				case <-ticker.C:
					p.refreshSubscription(p.baseCtx)
				}
			}
		}()
	})
}

// refreshSubscription 拉取新订阅，先探测所有新增节点，再整体替换节点池。
// 拉取失败、解析为空、或新池在任一启用渠道下没有任何健康节点时，完整保留旧节点池。
func (p *Pool) refreshSubscription(ctx context.Context) {
	dialers, groups, skipped, err := p.fetchDialers(ctx)
	if err != nil {
		p.logger.Printf("[proxypool] subscription refresh failed, keeping existing nodes: %v", err)
		return
	}

	p.mu.Lock()
	oldStates := p.states
	oldCooling := p.cooling
	oldCount := len(p.entries)
	channels := p.channelsLocked()
	oldKeys := make(map[string]bool, oldCount)
	for _, d := range p.entries {
		oldKeys[d.Key()] = true
	}
	var newDialers []model.Dialer
	for _, d := range dialers {
		if !oldKeys[d.Key()] {
			newDialers = append(newDialers, d)
		}
	}
	p.mu.Unlock()

	// 关键：新节点先在旧池之外探测完，再切换。
	results := map[stateKey]nodeProbeResult{}
	if len(newDialers) > 0 {
		p.logger.Printf("[proxypool] refresh probing %d new nodes before switching", len(newDialers))
		results = p.probeCandidates(newDialers)
	}

	now := time.Now()
	p.mu.Lock()
	states := make(map[stateKey]*nodeState, len(dialers)*len(channels))
	cooling := make(map[stateKey]time.Time)
	channelHealthy := make(map[string]int, len(channels))
	for _, d := range dialers {
		key := d.Key()
		for _, ch := range channels {
			k := stateKey{channel: ch, key: key}
			if st, ok := oldStates[k]; ok {
				states[k] = st
				if st.healthy {
					channelHealthy[ch]++
				}
			} else {
				st := &nodeState{known: true, lastCheck: now}
				if result, ok := results[k]; ok {
					st.healthy = result.healthy
					st.latency = result.latency
					if result.activeAttempted {
						st.lastActive = now
					}
				}
				states[k] = st
				if st.healthy {
					channelHealthy[ch]++
				} else {
					cooling[k] = now.Add(failureCooldown)
				}
			}
			if until, ok := oldCooling[k]; ok && until.After(now) {
				cooling[k] = until
			}
		}
	}
	for _, ch := range channels {
		if channelHealthy[ch] == 0 {
			p.mu.Unlock()
			p.logger.Printf("[proxypool] refresh produced 0 healthy nodes for channel %s, keeping existing %d nodes", ch, oldCount)
			return
		}
	}

	validKeys := make(map[string]bool, len(dialers))
	for _, d := range dialers {
		validKeys[d.Key()] = true
	}
	p.entries = dialers
	p.next = make(map[string]int)
	p.states = states
	p.groups = groups
	p.cooling = cooling
	for ch, cur := range p.current {
		if cur != nil && !validKeys[cur.Key()] {
			delete(p.current, ch)
		}
	}
	p.mu.Unlock()

	p.logger.Printf("[proxypool] subscription refreshed: %d -> %d nodes (added=%d healthy=%v skipped=%d)",
		oldCount, len(dialers), len(newDialers), channelHealthy, skipped)
}

// probeCandidates 在切换前探测一批新节点，只返回每节点每渠道的结果，不改动当前节点池。
func (p *Pool) probeCandidates(entries []model.Dialer) map[stateKey]nodeProbeResult {
	results := make(map[stateKey]nodeProbeResult, len(entries))
	if p.skipProbe {
		return results
	}
	p.probeRunMu.Lock()
	defer p.probeRunMu.Unlock()

	gate := p.candidateActiveGate()
	jobs := make(chan model.Dialer)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < probeWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range jobs {
				for _, r := range p.probeNodeWith(p.baseCtx, d, gate) {
					mu.Lock()
					results[stateKey{channel: r.channel, key: d.Key()}] = nodeProbeResult{
						healthy:         r.healthy,
						latency:         r.latency,
						activeAttempted: r.activeAttempted,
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
	return results
}
