package version

import (
	"testing"
	"time"
)

func TestDevBuildNeverExpires(t *testing.T) {
	if !IsDev() {
		t.Fatalf("默认应为开发构建")
	}
	if BuildEpoch() != 0 || ExpireEpoch() != 0 {
		t.Fatalf("开发构建 BuildEpoch/ExpireEpoch 应为 0")
	}
	if Expired(time.Unix(4102444800, 0)) { // 2100 年
		t.Fatalf("开发构建永不过期")
	}
	if BuildUTCString() != "" || ExpireUTCString() != "" {
		t.Fatalf("开发构建的构建/过期时间应为空串")
	}
}

func TestInjectedBuildExpiresAfter180Days(t *testing.T) {
	oldVer, oldUTC, oldEpoch := Version, BuildUTC, BuildEpochRaw
	defer func() { Version, BuildUTC, BuildEpochRaw = oldVer, oldUTC, oldEpoch }()

	Version = "20261227-093015"
	BuildUTC = "2026-12-27T09:30:15Z"
	BuildEpochRaw = "1798363815"
	if IsDev() {
		t.Fatalf("注入后不应为开发构建")
	}
	want := int64(1798363815) + 180*86400
	if ExpireEpoch() != want {
		t.Fatalf("ExpireEpoch=%d want=%d", ExpireEpoch(), want)
	}
	if Expired(time.Unix(want, 0)) {
		t.Fatalf("恰好到期时刻不应算过期")
	}
	if !Expired(time.Unix(want+1, 0)) {
		t.Fatalf("到期之后应算过期")
	}
	if BuildUTCString() != "2026-12-27T09:30:15Z" {
		t.Fatalf("BuildUTCString=%q", BuildUTCString())
	}
	if ExpireUTCString() == "" {
		t.Fatalf("ExpireUTCString 不应为空")
	}
}

func TestInvalidEpochFallsBackToDev(t *testing.T) {
	old := BuildEpochRaw
	defer func() { BuildEpochRaw = old }()
	BuildEpochRaw = "abc"
	if BuildEpoch() != 0 || !IsDev() {
		t.Fatalf("非法 BuildEpochRaw 应回退为开发构建")
	}
}
