// Package cmdq 实现每通道的发送（TX）字节队列（设计文档 §2.2.2）。
//
// 零依赖叶子：只使用标准库，可脱离其他模块单独编译与单测。
// 语义要点：
//   - 固定容量（默认 64KiB）FIFO 字节环形队列；
//   - 入队整次原子检查：剩余空间不足时整次拒绝（ErrFull），不写入任何字节；
//   - 命令单元（/command、/command_block 等）入队时登记字节边界，待这些字节全部被
//     TX 执行体消费后 pending_commands 才减 1；
//   - HighWater 单调不减，记录队列长度达到过的最大值；
//   - WaitChan 返回下次入队成功时被关闭的通道（广播唤醒用）。
package cmdq

import (
	"errors"
	"sync"
)

// DefaultCap 是每通道 TX 队列默认容量（64KiB）。
const DefaultCap = 65536

// ErrFull 队列剩余空间不足以容纳整次入队。
var ErrFull = errors.New("send queue full")

// Queue 是单通道 FIFO 字节队列，可被 HTTP 协程并发入队、被 TX 执行体单读者消费。
type Queue struct {
	mu        sync.Mutex
	buf       []byte
	head      int // buf 中第一个有效字节的下标
	n         int // 当前有效字节数
	enqTotal  uint64
	deqTotal  uint64
	cmdEnds   []uint64 // 待完成命令单元的绝对结束偏移（升序）
	pending   int
	highWater int
	notifyCh  chan struct{}
	spaceCh   chan struct{}
}

// New 创建容量为 capacity 字节的队列（capacity<=0 时用 DefaultCap）。
func New(capacity int) *Queue {
	if capacity <= 0 {
		capacity = DefaultCap
	}
	return &Queue{
		buf:      make([]byte, capacity),
		notifyCh: make(chan struct{}),
		spaceCh:  make(chan struct{}),
	}
}

// Cap 返回队列容量（字节）。
func (q *Queue) Cap() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.buf)
}

// Len 返回当前排队字节数（不含 TX 执行体正在写出的在途字节）。
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.n
}

// HighWater 返回队列长度历史峰值（单调不减）。
func (q *Queue) HighWater() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.highWater
}

// PendingCommands 返回尚未全部消费完的命令单元数。
func (q *Queue) PendingCommands() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pending
}

// WaitChan 返回下次入队成功时关闭的通道。
func (q *Queue) WaitChan() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.notifyCh
}

// SpaceChan 返回下次消费腾出空间时关闭的通道。
func (q *Queue) SpaceChan() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.spaceCh
}

// TryEnqueue 尝试把 p 整次入队（非命令单元）。空间不足返回 ErrFull 且队列不变。
func (q *Queue) TryEnqueue(p []byte) error {
	return q.enqueue(p, false)
}

// EnqueueCommand 把命令单元整次入队：消费完对应字节后 pending_commands 减 1。
func (q *Queue) EnqueueCommand(p []byte) error {
	if len(p) == 0 {
		return errors.New("empty command")
	}
	return q.enqueue(p, true)
}

func (q *Queue) enqueue(p []byte, isCmd bool) error {
	if len(p) == 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(p) > len(q.buf)-q.n {
		return ErrFull
	}
	tail := (q.head + q.n) % len(q.buf)
	first := len(q.buf) - tail
	if first > len(p) {
		first = len(p)
	}
	copy(q.buf[tail:], p[:first])
	if first < len(p) {
		copy(q.buf[0:], p[first:])
	}
	q.n += len(p)
	q.enqTotal += uint64(len(p))
	if q.n > q.highWater {
		q.highWater = q.n
	}
	if isCmd {
		q.cmdEnds = append(q.cmdEnds, q.enqTotal)
		q.pending++
	}
	close(q.notifyCh)
	q.notifyCh = make(chan struct{})
	return nil
}

// Peek 把队头至多 len(dst) 字节复制到 dst（不消费），返回实际复制字节数。
func (q *Queue) Peek(dst []byte) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := q.n
	if n > len(dst) {
		n = len(dst)
	}
	if n == 0 {
		return 0
	}
	first := len(q.buf) - q.head
	if first > n {
		first = n
	}
	copy(dst[:first], q.buf[q.head:q.head+first])
	if first < n {
		copy(dst[first:n], q.buf[:n-first])
	}
	return n
}

// Consume 消费队头 n 字节（n<=Len），推进命令单元完成计数。
func (q *Queue) Consume(n int) {
	if n <= 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if n > q.n {
		n = q.n
	}
	if n <= 0 {
		return
	}
	q.head = (q.head + n) % len(q.buf)
	q.n -= n
	q.deqTotal += uint64(n)
	close(q.spaceCh)
	q.spaceCh = make(chan struct{})
	done := 0
	for done < len(q.cmdEnds) && q.cmdEnds[done] <= q.deqTotal {
		done++
	}
	if done > 0 {
		q.cmdEnds = append(q.cmdEnds[:0], q.cmdEnds[done:]...)
		q.pending -= done
	}
}
