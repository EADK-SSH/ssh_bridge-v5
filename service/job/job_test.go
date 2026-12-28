package job

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestJobSuccessAndResult(t *testing.T) {
	j := Submit(context.Background(), time.Second, func(ctx context.Context) error {
		time.Sleep(10 * time.Millisecond)
		return nil
	})
	err, timedOut := j.Wait(2 * time.Second)
	if err != nil || timedOut {
		t.Fatalf("unexpected wait result err=%v timedOut=%v", err, timedOut)
	}
	if !j.Finished() {
		t.Fatalf("job should be finished")
	}
}

func TestJobTimeoutIncludesContextDeadline(t *testing.T) {
	j := Submit(context.Background(), 30*time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	err, timedOut := j.Wait(2 * time.Second)
	if timedOut || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected job deadline error, err=%v timedOut=%v", err, timedOut)
	}
}

func TestJobCancelOnParentDisconnect(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	j := Submit(parent, 2*time.Second, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	<-started
	cancel()
	err, _ := j.Wait(500 * time.Millisecond)
	if !errors.Is(err, ErrCanceled) && !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled, got %v", err)
	}
}

func TestJobWaitTimeoutDoesNotBlockLaterFinish(t *testing.T) {
	release := make(chan struct{})
	j := Submit(context.Background(), 2*time.Second, func(ctx context.Context) error {
		<-release
		return nil
	})
	err, timedOut := j.Wait(10 * time.Millisecond)
	if !timedOut || err != nil {
		t.Fatalf("expected wait timeout, err=%v timedOut=%v", err, timedOut)
	}
	close(release)
	if err, timedOut = j.Wait(time.Second); err != nil || timedOut {
		t.Fatalf("expected finish after release, err=%v timedOut=%v", err, timedOut)
	}
}
