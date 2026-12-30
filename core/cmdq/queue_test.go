package cmdq

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFIFOAndWrap(t *testing.T) {
	q := New(16)
	if q.Cap() != 16 || q.Len() != 0 || q.HighWater() != 0 || q.PendingCommands() != 0 {
		t.Fatalf("new queue state bad: %+v", q)
	}
	if err := q.TryEnqueue([]byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, 4)
	if n := q.Peek(dst); n != 4 || string(dst) != "0123" {
		t.Fatalf("peek=%d %q", n, dst)
	}
	q.Consume(6)                                               // 队列内部右移 6 字节
	if err := q.TryEnqueue([]byte("abcdefghij")); err != nil { // 跨越缓冲回绕
		t.Fatal(err)
	}
	if q.Len() != 14 || q.HighWater() != 14 {
		t.Fatalf("len=%d hw=%d", q.Len(), q.HighWater())
	}
	big := make([]byte, 32)
	n := q.Peek(big)
	if got, want := string(big[:n]), "6789abcdefghij"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	q.Consume(14)
	if q.Len() != 0 || q.HighWater() != 14 {
		t.Fatalf("after drain len=%d hw=%d", q.Len(), q.HighWater())
	}
	if n := q.Peek(big); n != 0 {
		t.Fatalf("empty peek=%d", n)
	}
}

func TestAtomicRejectWhenFull(t *testing.T) {
	q := New(8)
	if err := q.TryEnqueue([]byte("123456")); err != nil {
		t.Fatal(err)
	}
	if err := q.TryEnqueue([]byte("abcd")); err != ErrFull {
		t.Fatalf("want ErrFull, got %v", err)
	}
	if q.Len() != 6 {
		t.Fatalf("rejected enqueue must not change queue: len=%d", q.Len())
	}
	if err := q.EnqueueCommand([]byte("abc")); err != ErrFull {
		t.Fatalf("command full err=%v", err)
	}
	if q.PendingCommands() != 0 {
		t.Fatalf("rejected command must not count: %d", q.PendingCommands())
	}
	if err := q.TryEnqueue([]byte("xy")); err != nil { // 恰好填满
		t.Fatal(err)
	}
	if q.Len() != 8 {
		t.Fatalf("len=%d", q.Len())
	}
	q.Consume(2)
	q.Consume(4)
	q.Consume(2)
	if q.Len() != 0 {
		t.Fatalf("len=%d", q.Len())
	}
}

func TestPendingCommandsBoundaries(t *testing.T) {
	q := New(64)
	if err := q.EnqueueCommand([]byte("cmd1\n")); err != nil { // 5 字节
		t.Fatal(err)
	}
	if err := q.TryEnqueue([]byte("raw")); err != nil { // 3 字节
		t.Fatal(err)
	}
	if err := q.EnqueueCommand([]byte("cmd2\n")); err != nil { // 5 字节，位于 8..13
		t.Fatal(err)
	}
	if q.PendingCommands() != 2 || q.Len() != 13 {
		t.Fatalf("pending=%d len=%d", q.PendingCommands(), q.Len())
	}
	q.Consume(4)
	if q.PendingCommands() != 2 {
		t.Fatalf("partial cmd1 still pending: %d", q.PendingCommands())
	}
	q.Consume(1) // cmd1 恰好消费完
	if q.PendingCommands() != 1 {
		t.Fatalf("cmd1 done -> pending=%d", q.PendingCommands())
	}
	q.Consume(3) // raw 消费完，cmd2 未开始
	if q.PendingCommands() != 1 {
		t.Fatalf("raw consumed -> pending=%d", q.PendingCommands())
	}
	q.Consume(5) // cmd2 消费完
	if q.PendingCommands() != 0 {
		t.Fatalf("all done -> pending=%d", q.PendingCommands())
	}
}

func TestWaitChanNotifies(t *testing.T) {
	q := New(16)
	ch := q.WaitChan()
	if err := q.TryEnqueue([]byte("a")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("WaitChan not closed after enqueue")
	}
	ch2 := q.WaitChan()
	if ch2 == ch {
		t.Fatal("WaitChan should be renewed after notify")
	}
	if err := q.TryEnqueue(make([]byte, 16)); err != ErrFull {
		t.Fatalf("want ErrFull got %v", err)
	}
	select {
	case <-ch2:
		t.Fatal("rejected enqueue must not notify")
	default:
	}
}

func TestSpaceChanNotifiesOnConsume(t *testing.T) {
	q := New(8)
	space := q.SpaceChan()
	if err := q.TryEnqueue([]byte("12345678")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-space:
		t.Fatal("enqueue must not notify space waiter")
	default:
	}
	q.Consume(4)
	select {
	case <-space:
	default:
		t.Fatal("consume should close SpaceChan")
	}
	next := q.SpaceChan()
	if next == space {
		t.Fatal("SpaceChan should be renewed after notify")
	}
	q.Consume(0)
	select {
	case <-next:
		t.Fatal("zero consume must not notify")
	default:
	}
}

func TestConcurrentEnqueueNeverLostOrOverCap(t *testing.T) {
	// 阶段一：无消费者时并发入队，容量 4096 只能接受 4096/8=512 条，其余必须被整次拒绝。
	q := New(4096)
	var wg sync.WaitGroup
	var accepted atomic.Int64
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				if err := q.TryEnqueue([]byte(fmt.Sprintf("%08d", i))); err == nil {
					accepted.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if got := accepted.Load(); got != 512 {
		t.Fatalf("saturated queue accepted=%d, want 512", got)
	}
	if q.Len() != 4096 || q.HighWater() != 4096 {
		t.Fatalf("queue len=%d highwater=%d, want 4096", q.Len(), q.HighWater())
	}
	buf := make([]byte, 64)
	for {
		n := q.Peek(buf)
		if n == 0 {
			break
		}
		q.Consume(n)
	}
	if q.Len() != 0 {
		t.Fatalf("residual len=%d", q.Len())
	}

	// 阶段二：并发生产+消费，入队成功字节数必须与最终消费字节数完全一致，且峰值不超容量。
	q2 := New(4096)
	accepted.Store(0)
	var consumed atomic.Int64
	done := make(chan struct{})
	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		for {
			select {
			case <-done:
				return
			default:
			}
			if n := q2.Peek(buf); n > 0 {
				q2.Consume(n)
				consumed.Add(int64(n))
			}
		}
	}()
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				if err := q2.TryEnqueue([]byte(fmt.Sprintf("%08d", i))); err == nil {
					accepted.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	close(done)
	<-consumerDone
	for {
		n := q2.Peek(buf)
		if n == 0 {
			break
		}
		q2.Consume(n)
		consumed.Add(int64(n))
	}
	if q2.Len() != 0 {
		t.Fatalf("residual len=%d", q2.Len())
	}
	if q2.HighWater() > 4096 {
		t.Fatalf("high water exceeded cap: %d", q2.HighWater())
	}
	if got, want := consumed.Load(), accepted.Load()*8; got != want {
		t.Fatalf("consumed bytes=%d, accepted bytes=%d", got, want)
	}
}
