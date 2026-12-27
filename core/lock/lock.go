// Package lock 实现按通道的 Agent 租约锁（设计文档 §2.10，零依赖叶子包）。
// 锁只约束 Agent 之间的互斥；人类输入与未列出的接口永不经过此包。
package lock

import (
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	DefaultTTLMs int64 = 60000
	MaxTTLMs     int64 = 86400000
	MaxSession   int   = 95
)

var (
	ErrSessionRequired = errors.New("session_id required")
	ErrSessionTooLong  = errors.New("session_id too long")
	ErrInvalidTTL      = errors.New("invalid ttl_ms")
	ErrAgentLock       = errors.New("agent_lock")
)

// Holder 是一次锁持有的快照。
type Holder struct {
	SessionID   string
	AgentHost   string
	TTLms       int64
	Expires     time.Time
	ExpiresInMs int64
}

// Expired 是一次 TTL 到期清除的记录（供事件时间线写 lock.expire）。
type Expired struct {
	Channel string
	Holder  Holder
}

// Manager 是通道名 → 当前持有者的锁表。
type Manager struct {
	mu    sync.Mutex
	now   func() time.Time
	locks map[string]*Holder
}

// New 创建锁表；now 为 nil 时使用 time.Now。
func New(now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	return &Manager{now: now, locks: map[string]*Holder{}}
}

func (m *Manager) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// ValidateSession 校验会话标识：非空白、≤95 字符。
func ValidateSession(sid string) error {
	if strings.TrimSpace(sid) == "" {
		return ErrSessionRequired
	}
	if utf8.RuneCountInString(sid) > MaxSession {
		return ErrSessionTooLong
	}
	return nil
}

// NormalizeTTL 校验 TTL（毫秒）：nil 用默认 60000，范围 1..86400000。
func NormalizeTTL(ttlMs *int64) (int64, error) {
	if ttlMs == nil {
		return DefaultTTLMs, nil
	}
	if *ttlMs <= 0 || *ttlMs > MaxTTLMs {
		return 0, ErrInvalidTTL
	}
	return *ttlMs, nil
}

// CleanHost 去除控制字符并裁剪空白，防止把换行/控制注入写入事件或状态。
func CleanHost(h string) string {
	h = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, h)
	return strings.TrimSpace(h)
}

// InferHost 按 §2.10 推断 agent_host：header > body > session_id 最后一个 '-' 前半段。
func InferHost(header, body, sid string) string {
	if h := CleanHost(header); h != "" {
		return h
	}
	if h := CleanHost(body); h != "" {
		return h
	}
	if i := strings.LastIndex(sid, "-"); i > 0 {
		return CleanHost(sid[:i])
	}
	return ""
}

// Acquire 获取或续租通道锁。返回持有者快照、是否续租；被其他 SID 持有时返回 ErrAgentLock。
func (m *Manager) Acquire(channel, sid, agentHost string, ttlMs int64) (Holder, bool, error) {
	if err := ValidateSession(sid); err != nil {
		return Holder{}, false, err
	}
	if ttlMs <= 0 || ttlMs > MaxTTLMs {
		return Holder{}, false, ErrInvalidTTL
	}
	now := m.clock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if h, ok := m.locks[channel]; ok {
		if !now.Before(h.Expires) {
			delete(m.locks, channel)
		} else if h.SessionID != sid {
			return m.holderView(h, now), false, ErrAgentLock
		} else {
			h.TTLms = ttlMs
			if agentHost != "" {
				h.AgentHost = agentHost
			}
			h.Expires = now.Add(time.Duration(ttlMs) * time.Millisecond)
			return m.holderView(h, now), true, nil
		}
	}
	if agentHost == "" {
		agentHost = InferHost("", "", sid)
	} else {
		agentHost = CleanHost(agentHost)
	}
	h := &Holder{SessionID: sid, AgentHost: agentHost, TTLms: ttlMs, Expires: now.Add(time.Duration(ttlMs) * time.Millisecond)}
	m.locks[channel] = h
	return m.holderView(h, now), false, nil
}

func (m *Manager) holderView(h *Holder, now time.Time) Holder {
	rem := h.Expires.Sub(now).Milliseconds()
	if rem < 0 {
		rem = 0
	}
	v := *h
	v.ExpiresInMs = rem
	v.Expires = now.Add(time.Duration(rem) * time.Millisecond)
	return v
}

// Check 判断某 SID 是否可操作通道：返回当前持有者与是否放行（无锁或同 SID 放行）。
func (m *Manager) Check(channel, sid string) (Holder, bool) {
	now := m.clock()
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.locks[channel]
	if !ok {
		return Holder{}, true
	}
	if !now.Before(h.Expires) {
		delete(m.locks, channel)
		return Holder{}, true
	}
	if sid != "" && h.SessionID == sid {
		return m.holderView(h, now), true
	}
	return m.holderView(h, now), false
}

// Snapshot 返回通道当前锁（未持有返回 ok=false）；会惰性清除已过期锁但不触发回调。
func (m *Manager) Snapshot(channel string) (Holder, bool) {
	now := m.clock()
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.locks[channel]
	if !ok {
		return Holder{}, false
	}
	if !now.Before(h.Expires) {
		delete(m.locks, channel)
		return Holder{}, false
	}
	return m.holderView(h, now), true
}

// Release 释放锁：持有者同 SID 返回 released=true；已过期或不存在返回 ok（held=false）。
// 他人持有返回 ErrAgentLock 且锁不变。
func (m *Manager) Release(channel, sid string) (Holder, bool, error) {
	if err := ValidateSession(sid); err != nil {
		return Holder{}, false, err
	}
	now := m.clock()
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.locks[channel]
	if !ok {
		return Holder{}, false, nil
	}
	if !now.Before(h.Expires) {
		delete(m.locks, channel)
		return m.holderView(h, now), false, nil
	}
	if h.SessionID != sid {
		return m.holderView(h, now), false, ErrAgentLock
	}
	v := m.holderView(h, now)
	delete(m.locks, channel)
	return v, true, nil
}

// Delete 强制清除通道锁（随通道删除）：返回原持有者与是否存在；不区分 SID。
func (m *Manager) Delete(channel string) (Holder, bool) {
	now := m.clock()
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.locks[channel]
	if !ok {
		return Holder{}, false
	}
	delete(m.locks, channel)
	return m.holderView(h, now), true
}

// Expire 清除全部已过期锁并返回记录（供后台观察器写 lock.expire 事件）。
func (m *Manager) Expire() []Expired {
	now := m.clock()
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Expired
	for ch, h := range m.locks {
		if !now.Before(h.Expires) {
			out = append(out, Expired{Channel: ch, Holder: m.holderView(h, now)})
			delete(m.locks, ch)
		}
	}
	return out
}
