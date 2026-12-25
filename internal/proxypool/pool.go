// Package proxypool 是「节点」的池层：装载订阅、健康探测、冷却与定时刷新，
// 并按策略挑节点。订阅正文到 model.Dialer 的解析在共享包 internal/proxyparse。
// 本包只依赖 model、proxyparse 子包与标准库；统计存储与日志通过包内最小接口
// 由 app 注入。
package proxypool

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

// Logger 是输出运行日志的最小依赖。
type Logger interface {
	Printf(format string, args ...any)
}

type nopLogger struct{}

func (nopLogger) Printf(string, ...any) {}

var (
	// ErrNotConfigured 表示没有配置订阅地址。
	ErrNotConfigured = errors.New("proxy subscription URL is empty")
	// ErrEmpty 表示订阅里没有可用的出口。
	ErrEmpty = errors.New("no usable node in subscription")
)

const (
	maxSubscriptionBytes = 8 << 20
	quotaCooldown        = 60 * time.Second
	failureCooldown      = 10 * time.Minute
	probeWait            = 8 * time.Second
	// loadRetryCooldown 是「加载失败后的重试间隔」：避免坏订阅导致每个转发请求
	// 都在热路径上重新下载订阅（最多每 30s 重试一次）。
	loadRetryCooldown = 30 * time.Second
)

// stateKey 把节点健康/冷却状态按「渠道 + 节点」隔离。
type stateKey struct {
	channel string
	key     string
}

type nodeState struct {
	healthy   bool
	known     bool
	latency   time.Duration
	lastCheck time.Time
	// lastActive 是最近一次真正发出主动探测（2xx 校验）的时间；间隔未到
	// 时只做 TLS 复检，不改写已有健康判定。
	lastActive time.Time
}

func normalizeChannel(channel string) string {
	if channel == "" {
		return model.ChannelOpencode
	}
	return channel
}

func targetChannel(t model.ProbeTarget) string { return normalizeChannel(t.Channel) }

// Pool 是「一个或多个订阅地址 → 合并去重的节点池 → 每次取一个」的实现。
// 节点健康与冷却按 (channel, Dialer.Key()) 存；调用计数按 Dialer.Key() 存，
// 订阅刷新后未变的节点能保留状态。
type Pool struct {
	urls   []string
	client *http.Client
	logger Logger

	loadMu  sync.Mutex
	loaded  bool
	loadErr error
	loadAt  time.Time

	stop       chan struct{}
	stopOnce   sync.Once
	baseCtx    context.Context
	baseCancel context.CancelFunc

	probeOnce      sync.Once
	probeReady     map[string]chan struct{}
	probeReadyDone map[string]bool
	probeTargets   []model.ProbeTarget
	// activeProbeInterval 是同一节点同一渠道两次主动探测的最小间隔；
	// 0 表示不做主动探测（只做 TLS 探测）。
	activeProbeInterval time.Duration
	probeRunMu          sync.Mutex
	firstWait           time.Duration
	skipProbe           bool
	healthOnce          sync.Once
	healthInterval      time.Duration
	refreshOnce         sync.Once
	refreshEvery        time.Duration

	mu           sync.Mutex
	entries      []model.Dialer
	next         map[string]int
	current      map[string]model.Dialer
	strategy     model.Strategy
	retry        int
	cooling      map[stateKey]time.Time
	states       map[stateKey]*nodeState
	sessionCalls map[string]int64
	// groups 记录每个节点来自哪个订阅（展示用，按订阅分组）。
	groups map[string]string
	// totals is the lifetime call count per node key (process lifetime).
	totals map[string]int64
}

// New 只保存订阅地址、健康检查/刷新间隔、策略与统计存储，不做任何网络请求。
func New(urls []string, healthInterval, refreshInterval time.Duration, strategy model.Strategy, logger Logger) *Pool {
	strategy = model.ParseStrategy(string(strategy))
	if logger == nil {
		logger = nopLogger{}
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &Pool{
		urls:           append([]string(nil), urls...),
		client:         &http.Client{Timeout: 30 * time.Second},
		logger:         logger,
		cooling:        make(map[stateKey]time.Time),
		states:         make(map[stateKey]*nodeState),
		next:           make(map[string]int),
		current:        make(map[string]model.Dialer),
		sessionCalls:   make(map[string]int64),
		groups:         make(map[string]string),
		totals:         make(map[string]int64),
		firstWait:      probeWait,
		healthInterval: healthInterval,
		refreshEvery:   refreshInterval,
		strategy:       strategy,
		retry:          3,
		stop:           make(chan struct{}),
		baseCtx:        baseCtx,
		baseCancel:     baseCancel,
	}
}

// SetRetry 设置单次请求最多尝试的节点数（含首次）。
func (p *Pool) SetRetry(n int) {
	if n < 1 {
		n = 1
	}
	p.retry = n
}

// Retry 返回单次请求最多尝试的节点数。
func (p *Pool) Retry() int {
	if p.retry < 1 {
		return 1
	}
	return p.retry
}

// SetActiveProbeInterval 设置同一节点同一渠道两次主动探测的最小间隔；0 表示
// 不做主动探测（只做 TLS 探测）。请在 Start 之前调用。
func (p *Pool) SetActiveProbeInterval(d time.Duration) {
	if d < 0 {
		d = 0
	}
	p.mu.Lock()
	p.activeProbeInterval = d
	p.mu.Unlock()
}

// Shutdown 停止健康检查/订阅刷新等后台循环，并取消在途探测（幂等）。
func (p *Pool) Shutdown() {
	p.stopOnce.Do(func() {
		close(p.stop)
		p.baseCancel()
	})
}

// Start 在启动阶段加载订阅并触发健康探测，之后定时健康检查与订阅刷新。
func (p *Pool) Start(ctx context.Context) error { return p.load(ctx) }

// Take 取指定渠道可用的节点；优先健康节点，其次未探测过的，最后才是还在冷却里的。
func (p *Pool) Take(ctx context.Context, channel string) (model.Dialer, error) {
	channel = normalizeChannel(channel)
	if err := p.load(ctx); err != nil {
		return nil, err
	}
	p.waitProbe(ctx, channel)

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.entries) == 0 {
		return nil, ErrEmpty
	}
	now := time.Now()

	if p.strategy == model.StrategyFillFirst {
		if cur := p.current[channel]; cur != nil {
			if p.usableLocked(channel, cur, now) {
				return cur, nil
			}
			delete(p.current, channel)
		}
	}

	e := p.pickLocked(channel, now)
	if e == nil {
		return nil, ErrEmpty
	}
	if p.strategy == model.StrategyFillFirst {
		p.current[channel] = e
	}
	return e, nil
}

// RecordCall 记录一次「该节点被用于一次请求」：
// 累加本次启动计数，并写入跨重启的持久化总计数（节点级，不分渠道）。
func (p *Pool) RecordCall(e model.Dialer) {
	if e == nil {
		return
	}
	key := e.Key()
	p.mu.Lock()
	p.sessionCalls[key]++
	p.totals[key]++
	p.mu.Unlock()
}

func (p *Pool) usableLocked(channel string, e model.Dialer, now time.Time) bool {
	k := stateKey{channel: channel, key: e.Key()}
	if p.coolingActiveLocked(k, now) {
		return false
	}
	if st := p.states[k]; st != nil && st.known && !st.healthy {
		return false
	}
	return true
}

func (p *Pool) pickLocked(channel string, now time.Time) model.Dialer {
	n := len(p.entries)
	idx := p.next[channel]
	step := func() model.Dialer {
		e := p.entries[idx%n]
		idx = (idx + 1) % n
		return e
	}
	for i := 0; i < n; i++ {
		e := step()
		k := stateKey{channel: channel, key: e.Key()}
		if p.coolingActiveLocked(k, now) {
			continue
		}
		if st := p.states[k]; st != nil && st.healthy {
			p.next[channel] = idx
			return e
		}
	}
	for i := 0; i < n; i++ {
		e := step()
		k := stateKey{channel: channel, key: e.Key()}
		if p.coolingActiveLocked(k, now) {
			continue
		}
		if st := p.states[k]; st == nil || !st.known {
			p.next[channel] = idx
			return e
		}
	}
	for i := 0; i < n; i++ {
		e := step()
		k := stateKey{channel: channel, key: e.Key()}
		if p.coolingActiveLocked(k, now) {
			continue
		}
		p.next[channel] = idx
		return e
	}
	p.next[channel] = idx
	var best model.Dialer
	var bestUntil time.Time
	for _, e := range p.entries {
		until := p.cooling[stateKey{channel: channel, key: e.Key()}]
		if best == nil || until.Before(bestUntil) {
			best, bestUntil = e, until
		}
	}
	return best
}

// Report 把指定渠道的结果反馈给池子：2xx 标健康，429/403 短期冷却，
// 传输错误/5xx 长期冷却；其它渠道的节点状态不受影响。
func (p *Pool) Report(e model.Dialer, channel string, status int) {
	if e == nil {
		return
	}
	channel = normalizeChannel(channel)
	k := stateKey{channel: channel, key: e.Key()}
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.states[k]
	if st == nil {
		st = &nodeState{}
		p.states[k] = st
	}
	switch classifyStatus(status) {
	case statusSuccess:
		st.healthy = true
		st.known = true
		delete(p.cooling, k)
	case statusQuotaExhausted:
		p.coolLocked(k, quotaCooldown)
		if cur := p.current[channel]; cur != nil && cur.Key() == e.Key() {
			delete(p.current, channel)
		}
	case statusServerError:
		st.healthy = false
		st.known = true
		p.coolLocked(k, failureCooldown)
		if cur := p.current[channel]; cur != nil && cur.Key() == e.Key() {
			delete(p.current, channel)
		}
	}
}

func (p *Pool) coolLocked(k stateKey, d time.Duration) {
	until := time.Now().Add(d)
	if existing, ok := p.cooling[k]; ok && !until.After(existing) {
		return
	}
	p.cooling[k] = until
}

func (p *Pool) coolingActiveLocked(k stateKey, now time.Time) bool {
	until, ok := p.cooling[k]
	if !ok {
		return false
	}
	if until.After(now) {
		return true
	}
	delete(p.cooling, k)
	return false
}

// channelsLocked 返回当前启用的渠道（来自探测目标；调用方需持有 p.mu）。
func (p *Pool) channelsLocked() []string {
	targets := p.probeTargets
	if len(targets) == 0 {
		targets = defaultProbeTargets
	}
	seen := make(map[string]bool, len(targets))
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		ch := targetChannel(t)
		if !seen[ch] {
			seen[ch] = true
			out = append(out, ch)
		}
	}
	if len(out) == 0 {
		out = append(out, model.ChannelOpencode)
	}
	return out
}

func (p *Pool) targetChannels() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.channelsLocked()
}

// Stats 返回聚合健康度：healthy 为「对所有启用渠道都健康」的节点数，
// cooling/unknown 为任一渠道处于冷却/未探测的节点数。
func (p *Pool) Stats() (total, healthy, coolingCount, unknown int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	channels := p.channelsLocked()
	total = len(p.entries)
	for _, e := range p.entries {
		allHealthy := true
		anyUnknown := false
		key := e.Key()
		for _, ch := range channels {
			st := p.states[stateKey{channel: ch, key: key}]
			if st == nil || !st.known {
				anyUnknown = true
				allHealthy = false
				continue
			}
			if !st.healthy {
				allHealthy = false
			}
		}
		if allHealthy {
			healthy++
		}
		if anyUnknown {
			unknown++
		}
		for _, ch := range channels {
			if until, ok := p.cooling[stateKey{channel: ch, key: key}]; ok && until.After(now) {
				coolingCount++
				break
			}
		}
	}
	return
}

// ChannelStats 返回每个启用渠道各自的健康度统计。
func (p *Pool) ChannelStats() map[string]model.HealthStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	channels := p.channelsLocked()
	out := make(map[string]model.HealthStats, len(channels))
	for _, ch := range channels {
		hs := model.HealthStats{Total: len(p.entries)}
		for _, e := range p.entries {
			k := stateKey{channel: ch, key: e.Key()}
			if st := p.states[k]; st != nil && st.healthy {
				hs.Healthy++
			}
			if st := p.states[k]; st == nil || !st.known {
				hs.Unknown++
			}
			if until, ok := p.cooling[k]; ok && until.After(now) {
				hs.Cooling++
			}
		}
		out[ch] = hs
	}
	return out
}

// Strategy 返回当前的节点选择策略（对外用规范写法 fill-first / round-robin）。
func (p *Pool) Strategy() string { return p.strategy.String() }

// Nodes 返回节点列表的聚合视图（跨渠道）；state 支持 healthy（默认）、
// unhealthy、cooling、all。
func (p *Pool) Nodes(state string) []model.NodeInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	channels := p.channelsLocked()
	out := make([]model.NodeInfo, 0, len(p.entries))
	for _, e := range p.entries {
		info := p.nodeInfoLocked(e, channels, state, now)
		if info == nil {
			continue
		}
		out = append(out, *info)
	}
	return out
}

// NodesForChannel 返回指定渠道视图下的节点列表。
func (p *Pool) NodesForChannel(channel, state string) []model.NodeInfo {
	channel = normalizeChannel(channel)
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	out := make([]model.NodeInfo, 0, len(p.entries))
	for _, e := range p.entries {
		info := p.nodeInfoLocked(e, []string{channel}, state, now)
		if info == nil {
			continue
		}
		out = append(out, *info)
	}
	return out
}

// nodeInfoLocked 按给定渠道集合聚合一个节点的视图；不满足 state 过滤时返回 nil。
func (p *Pool) nodeInfoLocked(e model.Dialer, channels []string, state string, now time.Time) *model.NodeInfo {
	key := e.Key()
	info := model.NodeInfo{
		Label:        e.Label(),
		Group:        p.groups[key],
		TotalCalls:   p.totals[key],
		SessionCalls: p.sessionCalls[key],
	}
	if kinded, ok := e.(interface{ Kind() string }); ok {
		info.Kind = kinded.Kind()
	}
	allHealthy := len(channels) > 0
	allKnown := true
	anyCooling := false
	var lastCheck time.Time
	var latency time.Duration
	for _, ch := range channels {
		k := stateKey{channel: ch, key: key}
		st := p.states[k]
		if st == nil || !st.known {
			allHealthy = false
			allKnown = false
		} else {
			if !st.healthy {
				allHealthy = false
			}
			if st.lastCheck.After(lastCheck) {
				lastCheck = st.lastCheck
			}
			if st.latency > latency {
				latency = st.latency
			}
		}
		if until, ok := p.cooling[k]; ok && until.After(now) {
			anyCooling = true
		}
	}
	info.Healthy = allHealthy
	info.Known = allKnown
	info.Cooling = anyCooling
	info.LatencyMS = latency.Milliseconds()
	if !lastCheck.IsZero() {
		info.LastCheck = lastCheck.Format(time.RFC3339)
	}
	switch state {
	case "healthy":
		if !info.Healthy {
			return nil
		}
	case "unhealthy":
		if !info.Known || info.Healthy {
			return nil
		}
	case "cooling":
		if !info.Cooling {
			return nil
		}
	}
	return &info
}
