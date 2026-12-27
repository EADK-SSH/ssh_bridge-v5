// Package latency 实现轻量延迟埋点（仅 EADK_LAT=1 时启用）。
package latency

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

const maxSamples = 4096

type sample struct {
	seq    uint64
	kind   string
	micros int64
	param  string
}

var (
	mu      sync.Mutex
	enabled = os.Getenv("EADK_LAT") == "1"
	samples []sample
	seq     uint64
)

// Enabled 报告是否开启了延迟埋点。
func Enabled() bool { return enabled }

// Add 追加一条原始样本；未启用时不产生开销。
func Add(kind string, d time.Duration, param string) {
	if !enabled {
		return
	}
	param = strings.NewReplacer("\t", "_", "\r", "_", "\n", "_").Replace(param)
	if len(param) > 200 {
		param = param[:200]
	}
	if d < 0 {
		d = 0
	}
	mu.Lock()
	seq++
	samples = append(samples, sample{seq: seq, kind: kind, micros: d.Microseconds(), param: param})
	if len(samples) > maxSamples {
		samples = samples[len(samples)-maxSamples:]
	}
	mu.Unlock()
}

// Dump 返回 TSV 原始样本行（序号\t类型\t耗时微秒\t参数）。
func Dump() string {
	mu.Lock()
	defer mu.Unlock()
	var b strings.Builder
	for _, s := range samples {
		fmt.Fprintf(&b, "%d\t%s\t%d\t%s\n", s.seq, s.kind, s.micros, s.param)
	}
	return b.String()
}

// Reset 清空样本与序号。
func Reset() {
	mu.Lock()
	samples = nil
	seq = 0
	mu.Unlock()
}
