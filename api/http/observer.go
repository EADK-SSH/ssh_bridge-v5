package httpapi

import (
	"time"

	"ssh-bridge-v5/service/events"
)

// startObserver 启动后台观察器：
//   - 每 100ms 清理到期 Agent 锁并写 lock.expire 事件；
//   - 每 100ms 探测各通道状态，变化持续 ≥250ms 才写 state.change 事件（初始状态不记）。
func (s *Server) startObserver() {
	s.observerStop = make(chan struct{})
	go func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		type pending struct {
			state string
			since time.Time
		}
		last := map[string]string{}
		pend := map[string]pending{}
		for {
			select {
			case <-s.observerStop:
				return
			case now := <-tick.C:
				if s.locks != nil {
					for _, exp := range s.locks.Expire() {
						s.emitLock("lock.expire", exp.Channel, exp.Holder, "expired")
					}
				}
				if s.opts.Bridge == nil {
					continue
				}
				names := s.opts.Bridge.Names()
				alive := map[string]bool{}
				for _, n := range names {
					alive[n] = true
					ch, err := s.opts.Bridge.SerialChannel(n)
					if err != nil {
						continue
					}
					cur := ch.ProbeState()
					prev, seen := last[n]
					if !seen {
						last[n] = cur
						delete(pend, n)
						continue
					}
					if cur == prev {
						delete(pend, n)
						continue
					}
					p := pend[n]
					if p.state != cur {
						pend[n] = pending{state: cur, since: now}
						continue
					}
					if now.Sub(p.since) < 250*time.Millisecond {
						continue
					}
					last[n] = cur
					delete(pend, n)
					ring := ch.Ring()
					s.emit(events.Event{
						Kind:    "state",
						Op:      "state.change",
						Channel: events.StrPtr(n),
						Actor:   events.Actor{Type: "system"},
						OK:      true,
						Detail: map[string]any{
							"from":  prev,
							"to":    cur,
							"total": ring.Total(),
							"epoch": ring.Epoch(),
						},
					})
				}
				for n := range last {
					if !alive[n] {
						delete(last, n)
						delete(pend, n)
					}
				}
			}
		}
	}()
}
