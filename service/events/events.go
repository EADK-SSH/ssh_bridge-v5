// Package events 实现 Manager 级内存操作时间线（设计文档 §4.4.8）。
// 固定 2048 条环形存储；写入 O(1)，查询只复制快照后在锁外过滤。
package events

import (
	"sync"
	"time"
)

const Capacity = 2048

// Actor 是事件主体。
type Actor struct {
	Type      string  `json:"type"`
	SessionID *string `json:"session_id"`
	Host      *string `json:"host"`
	Remote    *string `json:"remote"`
}

// Event 是固定顶层字段的事件对象（字段只增不减，§4.4.8）。
type Event struct {
	Seq        int64          `json:"seq"`
	TS         string         `json:"ts"`
	Kind       string         `json:"kind"`
	Op         string         `json:"op"`
	Channel    *string        `json:"channel"`
	Actor      Actor          `json:"actor"`
	Method     *string        `json:"method"`
	Path       *string        `json:"path"`
	Status     *int           `json:"status"`
	OK         bool           `json:"ok"`
	Error      string         `json:"error"`
	DurationMs *int64         `json:"duration_ms"`
	Detail     map[string]any `json:"detail"`
}

// Filter 是 /events 查询过滤条件。
type Filter struct {
	AfterSeq  *uint64
	Limit     int
	Kind      string
	Channel   string
	Op        string
	Actor     string
	SessionID string
}

// Result 是 /events 的完整响应体。
type Result struct {
	Events       []Event `json:"events"`
	MinSeq       uint64  `json:"min_seq"`
	MaxSeq       uint64  `json:"max_seq"`
	NextAfterSeq uint64  `json:"next_after_seq"`
	HasMore      bool    `json:"has_more"`
	Truncated    bool    `json:"truncated"`
	DroppedTotal uint64  `json:"dropped_total"`
	Capacity     int     `json:"capacity"`
}

// Ring 是事件环。
type Ring struct {
	mu           sync.Mutex
	now          func() time.Time
	items        []Event // 最多 Capacity 条，seq 升序
	nextSeq      uint64
	droppedTotal uint64
}

// New 创建空事件环（seq 从 1 开始）。
func New(now func() time.Time) *Ring {
	if now == nil {
		now = time.Now
	}
	return &Ring{now: now, nextSeq: 1, items: make([]Event, 0, Capacity)}
}

// Add 追加一条事件（自动填写 seq/ts 与默认 detail），返回 seq。
func (r *Ring) Add(e Event) uint64 {
	ts := r.now().Format("2006-01-02T15:04:05.000Z07:00")
	r.mu.Lock()
	defer r.mu.Unlock()
	e.Seq = int64(r.nextSeq)
	r.nextSeq++
	e.TS = ts
	if e.Detail == nil {
		e.Detail = map[string]any{}
	} else {
		e.Detail = SanitizeDetail(e.Kind, e.Detail)
	}
	if len(r.items) >= Capacity {
		copy(r.items, r.items[1:])
		r.items[len(r.items)-1] = e
		r.droppedTotal++
	} else {
		r.items = append(r.items, e)
	}
	return uint64(e.Seq)
}

// Query 执行查询：锁内复制快照，锁外过滤/分页。
func (r *Ring) Query(f Filter) Result {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	r.mu.Lock()
	snap := make([]Event, len(r.items))
	copy(snap, r.items)
	nextSeq := r.nextSeq - 1
	if r.nextSeq == 0 {
		nextSeq = 0
	}
	dropped := r.droppedTotal
	r.mu.Unlock()

	res := Result{Events: []Event{}, Capacity: Capacity, DroppedTotal: dropped, NextAfterSeq: nextSeq}
	if len(snap) == 0 {
		return res
	}
	res.MinSeq = uint64(snap[0].Seq)
	res.MaxSeq = uint64(snap[len(snap)-1].Seq)
	match := func(e Event) bool {
		if f.Kind != "" && e.Kind != f.Kind {
			return false
		}
		if f.Channel != "" && (e.Channel == nil || *e.Channel != f.Channel) {
			return false
		}
		if f.Op != "" && e.Op != f.Op {
			return false
		}
		if f.Actor != "" && e.Actor.Type != f.Actor {
			return false
		}
		if f.SessionID != "" && (e.Actor.SessionID == nil || *e.Actor.SessionID != f.SessionID) {
			return false
		}
		return true
	}
	if f.AfterSeq == nil {
		var matched []Event
		for _, e := range snap {
			if match(e) {
				matched = append(matched, e)
			}
		}
		if len(matched) > f.Limit {
			matched = matched[len(matched)-f.Limit:]
		}
		if matched == nil {
			matched = []Event{}
		}
		res.Events = matched
		res.NextAfterSeq = res.MaxSeq
		res.HasMore = false
		res.Truncated = false
		return res
	}
	after := *f.AfterSeq
	if after > res.MaxSeq {
		res.NextAfterSeq = res.MaxSeq
		res.Truncated = true
		return res
	}
	if after+1 < res.MinSeq {
		res.Truncated = true
	}
	var page []Event
	hasMore := false
	for _, e := range snap {
		if uint64(e.Seq) <= after || !match(e) {
			continue
		}
		if len(page) < f.Limit {
			page = append(page, e)
		} else {
			hasMore = true
			break
		}
	}
	if page == nil {
		page = []Event{}
	}
	res.Events = page
	res.HasMore = hasMore
	if hasMore && len(page) > 0 {
		res.NextAfterSeq = uint64(page[len(page)-1].Seq)
	} else {
		res.NextAfterSeq = res.MaxSeq
	}
	return res
}

// HasEvents 返回当前事件数量（测试/诊断）。
func (r *Ring) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items)
}

var httpAllowed = map[string]bool{
	"action_id": true, "protocol": true, "bytes": true, "offset": true, "size": true,
	"ok_count": true, "error_count": true, "total_steps": true, "completed_steps": true,
	"failed_step": true, "timed_out": true,
}

var globalAllowed = map[string]bool{
	"action_id": true, "protocol": true, "bytes": true, "offset": true, "size": true,
	"ok_count": true, "error_count": true, "total_steps": true, "completed_steps": true,
	"failed_step": true, "timed_out": true,
	"session_id": true, "agent_host": true, "ttl_ms": true, "reason": true,
	"from": true, "to": true, "total": true, "epoch": true,
	"phase": true, "close_code": true,
	"service": true, "action": true, "ok": true, "error": true,
}

// SanitizeDetail 按 kind 的白名单裁剪 detail，绝不保留请求体/命令/密钥等载荷。
func SanitizeDetail(kind string, in map[string]any) map[string]any {
	out := map[string]any{}
	allowed := globalAllowed
	if kind == "http" {
		allowed = httpAllowed
	}
	for k, v := range in {
		if allowed[k] {
			out[k] = v
		}
	}
	return out
}

// StrPtr 返回字符串指针（事件可选字段）。
func StrPtr(s string) *string { return &s }

// IntPtr 返回 int 指针。
func IntPtr(v int) *int { return &v }

// Int64Ptr 返回 int64 指针。
func Int64Ptr(v int64) *int64 { return &v }

// NowMs 返回当前毫秒时间戳（测试/耗时计算用）。
func NowMs(t time.Time) int64 { return t.UnixNano() / int64(time.Millisecond) }
