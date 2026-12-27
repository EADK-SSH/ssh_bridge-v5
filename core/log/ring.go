// Package logbuf 实现每通道的环形日志缓冲与时间戳烘焙状态机（设计文档 §2.4、§2.5，附录 E.1）。
//
// 零依赖叶子：只使用标准库，可脱离其他模块单独编译与单测。
// 语义要点：
//   - 容量为 2 的幂且 65536–1073741824 字节；
//   - total 为 64 位只增写头；有效区间 [max(0,total-cap), total)；
//   - view_abs 默认视图起点（软清时置为 total）；epoch 在软清/重建时递增；
//   - 软清只改 view_abs/epoch/notify_seq，不动环内字节、total 与 mark；
//   - 增量读取：epoch 不符返回当前默认视图；同 epoch 且 since 被覆盖返回恰好 cap 字节并计 truncated/dropped；
//   - 标记读取：被覆盖返回恰好 cap 字节，dropped = (total-cap)-mark。
package logbuf

import (
	"errors"
	"sync"
)

const (
	// MinCap 环形缓冲最小容量 64KiB。
	MinCap = 65536
	// MaxCap 环形缓冲最大容量 1GiB。
	MaxCap = 1 << 30
)

var (
	// ErrBadCap 容量不是 2 的幂或超出 65536–1073741824 范围。
	ErrBadCap = errors.New("logbuf: cap 必须是 2 的幂且在 65536–1073741824 之间")
	// ErrSinceExceedsTotal since 大于当前 total。
	ErrSinceExceedsTotal = errors.New("since exceeds total")
)

// Ring 是单通道环形日志缓冲。写者为 RX 执行体（单写者），读取可并发；
// 内部用读写锁保护，写路径只做内存拷贝与通知，不做 I/O。
type Ring struct {
	mu        sync.RWMutex
	buf       []byte
	cap       uint32
	total     uint64
	viewAbs   uint64
	hasMark   bool
	mark      uint64
	epoch     uint32
	notifySeq uint64
	notifyCh  chan struct{}
}

// New 创建环形缓冲。cap 必须是 2 的幂且位于 [65536, 1073741824]。
func New(cap int) (*Ring, error) {
	if cap < MinCap || cap > MaxCap || cap&(cap-1) != 0 {
		return nil, ErrBadCap
	}
	return &Ring{
		buf:      make([]byte, cap),
		cap:      uint32(cap),
		notifyCh: make(chan struct{}),
	}, nil
}

// Cap 返回容量（字节）。
func (r *Ring) Cap() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return int(r.cap)
}

// Total 返回写头（历史累计写入字节数，单调不减）。
func (r *Ring) Total() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.total
}

// Epoch 返回世代号。
func (r *Ring) Epoch() uint32 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.epoch
}

// ViewAbs 返回默认视图起点。
func (r *Ring) ViewAbs() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.viewAbs
}

// NotifySeq 返回通知序号（每次新字节入环或软清时递增，重建归零）。
func (r *Ring) NotifySeq() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.notifySeq
}

// WaitChan 返回一个在下次入环或软清时关闭的通道（广播唤醒用）。
func (r *Ring) WaitChan() <-chan struct{} {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.notifyCh
}

// Append 追加写：超出容量自动覆盖最旧字节；total += n；通知序号递增并唤醒等待者。
func (r *Ring) Append(p []byte) {
	if len(p) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	start := r.total % uint64(r.cap)
	first := int(uint64(r.cap) - start)
	if first > len(p) {
		first = len(p)
	}
	copy(r.buf[start:], p[:first])
	if first < len(p) {
		copy(r.buf[0:], p[first:])
	}
	r.total += uint64(len(p))
	r.notifySeq++
	r.broadcastLocked()
}

func (r *Ring) broadcastLocked() {
	close(r.notifyCh)
	r.notifyCh = make(chan struct{})
}

// floorLocked 返回环内有效区间起点 max(0, total-cap)。
func (r *Ring) floorLocked() uint64 {
	if r.total > uint64(r.cap) {
		return r.total - uint64(r.cap)
	}
	return 0
}

// readRangeLocked 复制绝对坐标 [from, to) 的字节（调用方保证已被环覆盖）。
func (r *Ring) readRangeLocked(from, to uint64) []byte {
	if from >= to {
		return []byte{}
	}
	n := int(to - from)
	out := make([]byte, n)
	start := int(from % uint64(r.cap))
	first := int(r.cap) - start
	if first > n {
		first = n
	}
	copy(out, r.buf[start:start+first])
	if first < n {
		copy(out[first:], r.buf[:n-first])
	}
	return out
}

// ViewBounds 返回默认视图与环的交集区间 [max(view_abs, total-cap), total)。
func (r *Ring) ViewBounds() (start, end uint64) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	start = r.floorLocked()
	if r.viewAbs > start {
		start = r.viewAbs
	}
	return start, r.total
}

// ReadView 读取默认视图数据（full=true 时忽略 view_abs，读取整环有效区）。
func (r *Ring) ReadView(full bool) []byte {
	r.mu.RLock()
	defer r.mu.RUnlock()
	start := r.floorLocked()
	if !full && r.viewAbs > start {
		start = r.viewAbs
	}
	return r.readRangeLocked(start, r.total)
}

// ReadFrom 按游标增量读取（§2.4）：
//   - epoch 与当前不符：返回当前默认视图、epochOK=false、truncated=false、dropped=0；
//   - epoch 一致且 since < total-cap：返回恰好 cap 字节，truncated=true，dropped=(total-cap)-since；
//   - epoch 一致且 since ≤ total：返回 [since, total)；
//   - epoch 一致但 since > total：返回 ErrSinceExceedsTotal。
func (r *Ring) ReadFrom(since uint64, epoch uint32) (data []byte, truncated bool, dropped uint64, epochOK bool, err error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if epoch != r.epoch {
		start := r.floorLocked()
		if r.viewAbs > start {
			start = r.viewAbs
		}
		return r.readRangeLocked(start, r.total), false, 0, false, nil
	}
	floor := r.floorLocked()
	if since < floor {
		return r.readRangeLocked(floor, r.total), true, floor - since, true, nil
	}
	if since > r.total {
		return nil, false, 0, true, ErrSinceExceedsTotal
	}
	return r.readRangeLocked(since, r.total), false, 0, true, nil
}

// SoftClear 软清：只更新 view_abs=total、epoch++、notify_seq++ 并唤醒等待者；
// 不改变环内字节、total、cap 与 mark。返回被清出默认视图的字节数（cleared_bytes）。
func (r *Ring) SoftClear() (clearedBytes uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := r.floorLocked()
	if r.viewAbs > start {
		start = r.viewAbs
	}
	clearedBytes = r.total - start
	r.viewAbs = r.total
	r.epoch++
	r.notifySeq++
	r.broadcastLocked()
	return clearedBytes
}

// SetMark 把 Agent 标记置为当前 total；返回之前的标记值及是否存在。
func (r *Ring) SetMark() (prev uint64, hadPrev bool, mark uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev, hadPrev = r.mark, r.hasMark
	r.mark = r.total
	r.hasMark = true
	return prev, hadPrev, r.mark
}

// Mark 返回当前标记（无标记时 ok=false）。
func (r *Ring) Mark() (mark uint64, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.mark, r.hasMark
}

// ReadMark 从 Agent 标记读到当前 total（不修改标记）。
// 无标记返回 hasMark=false；标记被覆盖时返回恰好 cap 字节与 dropped=(total-cap)-mark。
func (r *Ring) ReadMark() (data []byte, truncated bool, dropped uint64, mark uint64, hasMark bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.hasMark {
		return nil, false, 0, 0, false
	}
	floor := r.floorLocked()
	if r.mark < floor {
		return r.readRangeLocked(floor, r.total), true, floor - r.mark, r.mark, true
	}
	return r.readRangeLocked(r.mark, r.total), false, 0, r.mark, true
}

// ResetForRebuild 通道重建时重置环：新环从空开始，epoch 取旧值 +1（不复用旧值），
// 清空标记、通知序号归零。oldEpoch 由调用方传入历史世代计数（Manager 按通道名保存）。
func (r *Ring) ResetForRebuild(oldEpoch uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.total = 0
	r.viewAbs = 0
	r.hasMark = false
	r.mark = 0
	r.notifySeq = 0
	r.epoch = oldEpoch + 1
	clear(r.buf)
	r.broadcastLocked()
}

// SetEpoch 设置世代号（仅用于新建通道继承该通道名的历史世代计数，不改变环内数据）。
func (r *Ring) SetEpoch(e uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch = e
}

// AppendBaked 是便捷方法：对 p 追加写（等价于 Append）。
func (r *Ring) AppendBaked(p []byte) { r.Append(p) }

// ViewSnapshot 是一次加锁内取得的整环/默认视图快照（供 /log 默认读取与下载使用）。
type ViewSnapshot struct {
	Data      []byte
	Epoch     uint32
	Total     uint64
	ViewAbs   uint64
	Cap       int
	Mark      uint64
	HasMark   bool
	Truncated bool
	Dropped   uint64
}

// Snapshot 在单把锁内复制默认视图（full=false：从 max(view_abs,total-cap) 起；
// full=true：整环有效区 [max(0,total-cap),total)），并返回同一时刻的 epoch/total/view_abs/cap/mark。
// 不改变写头、视图起点与标记。
func (r *Ring) Snapshot(full bool) ViewSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	start := r.floorLocked()
	if !full && r.viewAbs > start {
		start = r.viewAbs
	}
	return ViewSnapshot{
		Data:    r.readRangeLocked(start, r.total),
		Epoch:   r.epoch,
		Total:   r.total,
		ViewAbs: r.viewAbs,
		Cap:     int(r.cap),
		Mark:    r.mark,
		HasMark: r.hasMark,
	}
}

// CursorResult 是增量游标读取（/log?since&epoch 与 WebSocket 补发）的完整结果。
type CursorResult struct {
	Data      []byte
	Truncated bool
	Dropped   uint64
	EpochOK   bool
	Epoch     uint32
	Total     uint64
	Cap       int
	Mark      uint64
	HasMark   bool
}

// CursorRead 在单把锁内执行 §2.4 增量读取并附带同一时刻的 epoch/total/mark（字段语义同 ReadFrom）。
func (r *Ring) CursorRead(since uint64, epoch uint32) (CursorResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := CursorResult{Epoch: r.epoch, Total: r.total, Cap: int(r.cap), Mark: r.mark, HasMark: r.hasMark}
	if epoch != r.epoch {
		start := r.floorLocked()
		if r.viewAbs > start {
			start = r.viewAbs
		}
		res.Data = r.readRangeLocked(start, r.total)
		return res, nil
	}
	res.EpochOK = true
	floor := r.floorLocked()
	if since < floor {
		res.Data = r.readRangeLocked(floor, r.total)
		res.Truncated = true
		res.Dropped = floor - since
		return res, nil
	}
	if since > r.total {
		return res, ErrSinceExceedsTotal
	}
	res.Data = r.readRangeLocked(since, r.total)
	return res, nil
}

// MarkResult 是 ReadMark 的完整结果快照。
type MarkResult struct {
	Data      []byte
	Truncated bool
	Dropped   uint64
	Mark      uint64
	HasMark   bool
	Epoch     uint32
	Total     uint64
	Cap       int
}

// MarkSnapshot 在单把锁内执行标记读取并附带 epoch/total（供 /agent/log 使用；不修改标记）。
func (r *Ring) MarkSnapshot() MarkResult {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := MarkResult{Epoch: r.epoch, Total: r.total, Cap: int(r.cap)}
	if !r.hasMark {
		return out
	}
	out.HasMark = true
	out.Mark = r.mark
	floor := r.floorLocked()
	if r.mark < floor {
		out.Data = r.readRangeLocked(floor, r.total)
		out.Truncated = true
		out.Dropped = floor - r.mark
		return out
	}
	out.Data = r.readRangeLocked(r.mark, r.total)
	return out
}
