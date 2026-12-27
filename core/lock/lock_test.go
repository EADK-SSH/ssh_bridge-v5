package lock

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAcquireRenewRelease(t *testing.T) {
	now := time.Unix(1000, 0)
	m := New(func() time.Time { return now })
	h, renewed, err := m.Acquire("main", "host-a-111", "host-a", 3000)
	if err != nil || renewed || h.SessionID != "host-a-111" || h.AgentHost != "host-a" {
		t.Fatalf("acquire: %+v renewed=%v err=%v", h, renewed, err)
	}
	if _, held := m.Check("main", "other"); held {
		t.Fatal("other should be blocked")
	}
	if _, held := m.Check("main", "host-a-111"); !held {
		t.Fatal("owner should pass")
	}
	now = now.Add(time.Second)
	h2, renewed, err := m.Acquire("main", "host-a-111", "", 5000)
	if err != nil || !renewed || h2.AgentHost != "host-a" {
		t.Fatalf("renew: %+v renewed=%v err=%v", h2, renewed, err)
	}
	if _, _, err := m.Release("main", "other"); !errors.Is(err, ErrAgentLock) {
		t.Fatalf("release other err=%v", err)
	}
	if _, released, err := m.Release("main", "host-a-111"); err != nil || !released {
		t.Fatalf("release owner: released=%v err=%v", released, err)
	}
	if _, ok := m.Snapshot("main"); ok {
		t.Fatal("lock should be gone")
	}
}

func TestExpireAndValidation(t *testing.T) {
	now := time.Unix(1000, 0)
	m := New(func() time.Time { return now })
	if _, _, err := m.Acquire("main", "  ", "", 1000); !errors.Is(err, ErrSessionRequired) {
		t.Fatalf("blank sid err=%v", err)
	}
	if _, _, err := m.Acquire("main", strings.Repeat("x", 96), "", 1000); !errors.Is(err, ErrSessionTooLong) {
		t.Fatalf("long sid err=%v", err)
	}
	if _, _, err := m.Acquire("main", "sid-a", "", 0); !errors.Is(err, ErrInvalidTTL) {
		t.Fatalf("ttl 0 err=%v", err)
	}
	if _, _, err := m.Acquire("main", "sid-a", "", MaxTTLMs+1); !errors.Is(err, ErrInvalidTTL) {
		t.Fatalf("ttl max+1 err=%v", err)
	}
	if _, _, err := m.Acquire("main", "sid-a", "", 600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(800 * time.Millisecond)
	exp := m.Expire()
	if len(exp) != 1 || exp[0].Channel != "main" || exp[0].Holder.SessionID != "sid-a" {
		t.Fatalf("expire=%+v", exp)
	}
	if _, released, err := m.Release("main", "sid-b"); err != nil || released {
		t.Fatalf("release after expire: released=%v err=%v", released, err)
	}
	if got := InferHost("hdr", "body", "myhost-xyz"); got != "hdr" {
		t.Fatalf("infer header=%q", got)
	}
	if got := InferHost("", "body", "myhost-xyz"); got != "body" {
		t.Fatalf("infer body=%q", got)
	}
	if got := InferHost("", "", "myhost-xyz"); got != "myhost" {
		t.Fatalf("infer sid=%q", got)
	}
}
