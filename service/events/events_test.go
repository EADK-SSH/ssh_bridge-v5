package events

import (
	"testing"
	"time"
)

func mkEvent(op string, ch string) Event {
	chp := ch
	actor := Actor{Type: "human"}
	if ch == "" {
		chp = ""
	}
	return Event{Kind: "http", Op: op, Channel: &chp, Actor: actor, OK: true, Detail: map[string]any{"bytes": 1, "secret": "x"}}
}

func TestQueryPaginationAndOverflow(t *testing.T) {
	now := time.Unix(1000, 0)
	r := New(func() time.Time { return now })
	for i := 0; i < 5; i++ {
		r.Add(mkEvent("write", "main"))
	}
	res := r.Query(Filter{Limit: 2})
	if len(res.Events) != 2 || res.Events[0].Seq != 4 || res.Events[1].Seq != 5 || res.HasMore || res.NextAfterSeq != 5 {
		t.Fatalf("tail query: %+v", res)
	}
	if _, ok := res.Events[0].Detail["secret"]; ok {
		t.Fatal("http detail should be sanitized")
	}
	after := uint64(1)
	res = r.Query(Filter{AfterSeq: &after, Limit: 2})
	if len(res.Events) != 2 || res.Events[0].Seq != 2 || !res.HasMore || res.NextAfterSeq != 3 || res.Truncated {
		t.Fatalf("after query: %+v", res)
	}
	after = 5
	res = r.Query(Filter{AfterSeq: &after})
	if len(res.Events) != 0 || res.HasMore || res.Truncated || res.NextAfterSeq != 5 {
		t.Fatalf("at max: %+v", res)
	}
	after = 99
	res = r.Query(Filter{AfterSeq: &after})
	if len(res.Events) != 0 || !res.Truncated || res.NextAfterSeq != 5 {
		t.Fatalf("ahead: %+v", res)
	}
	for i := 0; i < Capacity+10; i++ {
		r.Add(mkEvent("write", "main"))
	}
	res = r.Query(Filter{Limit: 500})
	if res.Capacity != 2048 || res.DroppedTotal != 15 || res.MinSeq != 16 || res.MaxSeq != uint64(5+Capacity+10) {
		t.Fatalf("overflow: min=%d max=%d dropped=%d cap=%d", res.MinSeq, res.MaxSeq, res.DroppedTotal, res.Capacity)
	}
	after = 0
	res = r.Query(Filter{AfterSeq: &after, Limit: 5})
	if !res.Truncated || len(res.Events) != 5 || res.Events[0].Seq != 16 {
		t.Fatalf("truncated query: %+v", res)
	}
}
