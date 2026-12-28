package stats

import (
	"testing"
	"time"
)

func TestLatencyDisabledNoop(t *testing.T) {
	Reset()
	Add("op", 10*time.Millisecond, "p")
	if Dump() != "" {
		t.Fatalf("disabled latency should not record samples: %q", Dump())
	}
}

func TestNilChannelSnapshot(t *testing.T) {
	if got := Snapshot(nil); len(got) != 0 {
		t.Fatalf("nil channel snapshot should be empty, got %v", got)
	}
}
