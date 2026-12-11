// Package proxypool 是「节点」内聚模块，内部分两层：
//
//   - 构造层（subscription.go / parser.go / dial.go / dialer.go / mihomo.go）：
//     把订阅正文（纯文本 / base64 / Clash / sing-box）解析成可拨号的
//     model.Dialer，并实现 HTTP/SOCKS5 与 mihomo 内核节点拨号。
//   - 池层（load.go / pool.go / probe.go / refresh.go / factory.go）：
//     装载订阅、健康探测、冷却与定时刷新，并按策略挑节点。
//
// 两层共享同一个包，便于复用 model.Dialer；本包只依赖 model 与标准库，
// 统计存储与日志通过包内最小接口由 app 注入。
package proxypool

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

// StatsStore 是节点池需要的统计读写子集。
type StatsStore interface {
	Get(key string) int64
	Add(key string, n int64)
}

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

type nodeState struct {
	healthy      bool
	known        bool
	latency      time.Duration
	lastCheck    time.Time
	sessionCalls int64 // 本次服务启动后被选中用于请求的次数
}

// Pool 是「一个或多个订阅地址 → 合并去重的节点池 → 每次取一个」的实现。
// 节点状态与调用计数按 Dialer.Key() 存，订阅刷新后未变的节点能保留状态。
type Pool struct {
	urls   []string
	client *http.Client
	store  StatsStore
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
	probeReady     chan struct{}
	probeReadyOnce sync.Once
	probeTargets   []ProbeTarget
	probeRunMu     sync.Mutex
	firstWait      time.Duration
	skipProbe      bool
	healthOnce     sync.Once
	healthInterval time.Duration
	refreshOnce    sync.Once
	refreshEvery   time.Duration

	mu       sync.Mutex
	entries  []model.Dialer
	next     int
	current  model.Dialer
	strategy model.Strategy
	retry    int
	cooling  map[string]time.Time
	states   map[string]*nodeState
	// groups 记录每个节点来自哪个订阅（展示用，按订阅分组）。
	groups map[string]string
}

// New 只保存订阅地址、健康检查/刷新间隔、策略与统计存储，不做任何网络请求。
func New(urls []string, healthInterval, refreshInterval time.Duration, strategy model.Strategy, store StatsStore, logger Logger) *Pool {
	if logger == nil {
		logger = nopLogger{}
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &Pool{
		urls:           append([]string(nil), urls...),
		client:         &http.Client{Timeout: 30 * time.Second},
		store:          store,
		logger:         logger,
		cooling:        make(map[string]time.Time),
		states:         make(map[string]*nodeState),
		groups:         make(map[string]string),
		firstWait:      probeWait,
		healthInterval: healthInterval,
		refreshEvery:   refreshInterval,
		strategy:       strategy, // 已由调用方（factory）用 model.ParseStrategy 归一化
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

// Shutdown 停止健康检查/订阅刷新等后台循环，并取消在途探测（幂等）。
func (p *Pool) Shutdown() {
	p.stopOnce.Do(func() {
		close(p.stop)
		p.baseCancel()
	})
}

// Start 在启动阶段加载订阅并触发健康探测，之后定时健康检查与订阅刷新。
func (p *Pool) Start(ctx context.Context) error { return p.load(ctx) }

// Take 取一个可用节点；优先健康节点，其次未探测过的，最后才是还在冷却里的。
func (p *Pool) Take(ctx context.Context) (model.Dialer, error) {
	if err := p.load(ctx); err != nil {
		return nil, err
	}
	p.waitProbe(ctx)

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.entries) == 0 {
		return nil, ErrEmpty
	}
	now := time.Now()

	if p.strategy == model.StrategySticky {
		if p.current != nil {
			if p.usableLocked(p.current, now) {
				return p.current, nil
			}
			p.current = nil
		}
	}

	e := p.pickLocked(now)
	if e == nil {
		return nil, ErrEmpty
	}
	if p.strategy == model.StrategySticky {
		p.current = e
	}
	return e, nil
}

// RecordCall 记录一次「该节点被用于一次请求」：
// 累加本次启动计数，并写入跨重启的持久化总计数。
func (p *Pool) RecordCall(e model.Dialer) {
	if e == nil {
		return
	}
	key := e.Key()
	p.mu.Lock()
	st := p.states[key]
	if st == nil {
		st = &nodeState{}
		p.states[key] = st
	}
	st.sessionCalls++
	p.mu.Unlock()
	p.store.Add(key, 1)
}

func (p *Pool) usableLocked(e model.Dialer, now time.Time) bool {
	if p.coolingActiveLocked(e.Key(), now) {
		return false
	}
	if st := p.states[e.Key()]; st != nil && st.known && !st.healthy {
		return false
	}
	return true
}

func (p *Pool) pickLocked(now time.Time) model.Dialer {
	n := len(p.entries)
	for i := 0; i < n; i++ {
		e := p.entries[p.next%n]
		p.next = (p.next + 1) % n
		if p.coolingActiveLocked(e.Key(), now) {
			continue
		}
		if st := p.states[e.Key()]; st != nil && st.healthy {
			return e
		}
	}
	for i := 0; i < n; i++ {
		e := p.entries[p.next%n]
		p.next = (p.next + 1) % n
		if p.coolingActiveLocked(e.Key(), now) {
			continue
		}
		if st := p.states[e.Key()]; st == nil || !st.known {
			return e
		}
	}
	for i := 0; i < n; i++ {
		e := p.entries[p.next%n]
		p.next = (p.next + 1) % n
		if p.coolingActiveLocked(e.Key(), now) {
			continue
		}
		return e
	}
	var best model.Dialer
	var bestUntil time.Time
	for _, e := range p.entries {
		until := p.cooling[e.Key()]
		if best == nil || until.Before(bestUntil) {
			best, bestUntil = e, until
		}
	}
	return best
}

// Report 把结果反馈给池子：2xx 标健康，429/403 短期冷却，传输错误/5xx 长期冷却。
func (p *Pool) Report(e model.Dialer, status int) {
	if e == nil {
		return
	}
	key := e.Key()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.states[key]
	if st == nil {
		st = &nodeState{}
		p.states[key] = st
	}
	switch model.ClassifyStatus(status) {
	case model.StatusSuccess:
		st.healthy = true
		st.known = true
		delete(p.cooling, key)
	case model.StatusQuotaExhausted:
		p.coolLocked(key, quotaCooldown)
		if p.current != nil && p.current.Key() == key {
			p.current = nil
		}
	case model.StatusServerError:
		st.healthy = false
		st.known = true
		p.coolLocked(key, failureCooldown)
		if p.current != nil && p.current.Key() == key {
			p.current = nil
		}
	}
}

func (p *Pool) coolLocked(key string, d time.Duration) {
	until := time.Now().Add(d)
	if existing, ok := p.cooling[key]; ok && !until.After(existing) {
		return
	}
	p.cooling[key] = until
}

func (p *Pool) coolingActiveLocked(key string, now time.Time) bool {
	until, ok := p.cooling[key]
	if !ok {
		return false
	}
	if until.After(now) {
		return true
	}
	delete(p.cooling, key)
	return false
}

// Stats 返回池子的健康度快照。
func (p *Pool) Stats() (total, healthy, coolingCount, unknown int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	total = len(p.entries)
	for _, e := range p.entries {
		st := p.states[e.Key()]
		if st != nil && st.healthy {
			healthy++
		}
		if st == nil || !st.known {
			unknown++
		}
		if until, ok := p.cooling[e.Key()]; ok && until.After(now) {
			coolingCount++
		}
	}
	return
}

// Strategy 返回当前的节点选择策略（对外用规范写法 fill-first / round-robin）。
func (p *Pool) Strategy() string { return p.strategy.ConfigValue() }

// Nodes 返回节点列表；state 支持 healthy（默认）、unhealthy、cooling、all。
func (p *Pool) Nodes(state string) []model.NodeInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	out := make([]model.NodeInfo, 0, len(p.entries))
	for _, e := range p.entries {
		st := p.states[e.Key()]
		info := model.NodeInfo{Label: e.Label(), Group: p.groups[e.Key()], TotalCalls: p.store.Get(e.Key())}
		if kinded, ok := e.(interface{ Kind() string }); ok {
			info.Kind = kinded.Kind()
		}
		if st != nil {
			info.Healthy = st.healthy
			info.Known = st.known
			info.LatencyMS = st.latency.Milliseconds()
			info.SessionCalls = st.sessionCalls
			if !st.lastCheck.IsZero() {
				info.LastCheck = st.lastCheck.Format(time.RFC3339)
			}
		}
		if until, ok := p.cooling[e.Key()]; ok && until.After(now) {
			info.Cooling = true
		}
		switch state {
		case "healthy":
			if !info.Healthy {
				continue
			}
		case "unhealthy":
			if !info.Known || info.Healthy {
				continue
			}
		case "cooling":
			if !info.Cooling {
				continue
			}
		}
		out = append(out, info)
	}
	return out
}
