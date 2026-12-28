// Package job 实现长任务执行器（设计文档 §3.7 / Appendix E.7）。
//
// 每个任务运行在独立 goroutine 中，不阻塞 HTTP 主循环；支持：
//   - 总超时（从提交开始计时，包含等锁时间）；
//   - 断连取消（调用方 Cancel 或父 context 取消，任务 context 随之取消）；
//   - 等待结果或超时（调用方决定回投内容）。
package job

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrCanceled 表示任务被取消（断连或显式 Cancel）。
var ErrCanceled = errors.New("job canceled")

// ErrTimeout 表示 Wait 等待超过指定时间（任务仍可能在运行直至自身超时/取消）。
var ErrTimeout = errors.New("job wait timeout")

// Job 表示一个已提交的后台长任务。
type Job struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once

	mu       sync.Mutex
	err      error
	finished bool
}

// Submit 提交一个任务。fn 在独立 goroutine 中执行，ctx 会带总超时并在父 ctx 取消时取消。
// timeout <= 0 表示不额外设置超时。
func Submit(parent context.Context, timeout time.Duration, fn func(ctx context.Context) error) *Job {
	if parent == nil {
		parent = context.Background()
	}
	base := parent
	var cancel context.CancelFunc
	if timeout > 0 {
		base, cancel = context.WithTimeout(parent, timeout)
	} else {
		base, cancel = context.WithCancel(parent)
	}
	j := &Job{ctx: base, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(j.done)
		defer cancel()
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = errors.New("job panic")
				}
			}()
			err = fn(base)
		}()
		j.mu.Lock()
		if err != nil && contextError(base) != nil && errors.Is(err, context.Canceled) {
			err = ErrCanceled
		}
		j.err = err
		j.finished = true
		j.mu.Unlock()
	}()
	return j
}

func contextError(ctx context.Context) error { return ctx.Err() }

// Done 返回任务结束通知通道。
func (j *Job) Done() <-chan struct{} { return j.done }

// Cancel 取消任务（幂等）。任务函数需监听 ctx.Done() 才能及时退出。
func (j *Job) Cancel() {
	if j == nil {
		return
	}
	j.cancel()
}

// Finished 报告任务函数是否已经返回。
func (j *Job) Finished() bool {
	if j == nil {
		return true
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.finished
}

// Err 返回任务函数返回值（已结束时有效）。
func (j *Job) Err() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.err
}

// Wait 等待任务结束或等待超时。wait <= 0 表示一直等到任务结束或父 context 结束。
// 返回 (任务错误, 是否等待超时)。
func (j *Job) Wait(wait time.Duration) (error, bool) {
	if j == nil {
		return nil, false
	}
	if wait <= 0 {
		select {
		case <-j.done:
			return j.Err(), false
		case <-j.ctx.Done():
			// 总超时/取消已触发；再给任务函数一点时间收尾，但不无限阻塞。
			select {
			case <-j.done:
				return j.Err(), j.ctx.Err() == context.DeadlineExceeded
			case <-time.After(500 * time.Millisecond):
				return j.Err(), true
			}
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-j.done:
		return j.Err(), false
	case <-timer.C:
		return j.Err(), true
	}
}

// WaitContext 等待任务结束；ctx 取消时立即返回 (ctx.Err(), true)。
func (j *Job) WaitContext(ctx context.Context, wait time.Duration) (error, bool) {
	if j == nil {
		return nil, false
	}
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	select {
	case <-j.done:
		return j.Err(), false
	case <-ctx.Done():
		if j.Finished() {
			return j.Err(), false
		}
		return j.Err(), true
	}
}
