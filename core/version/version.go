// Package version 提供构建时注入的版本信息，是 /health、/version、帮助页与更新检查的唯一来源
// （设计文档 §12.2）。
//
// 以下变量由 build/ 脚本通过
// -ldflags "-X ssh-bridge-v5/core/version.<Var>=..." 注入。
// 未经构建脚本（直接 go build / go run）时为开发构建：Version="dev-unknown"、
// BuildEpochRaw="0"，表示永不过期（不得把 0 当作 1970 年已过期）。
package version

import (
	"strconv"
	"time"
)

var (
	// Product 产品名。
	Product = "EADK SSH Bridge"
	// DisplayName 显示名。
	DisplayName = "EADK SSH Bridge v5"
	// Releases 发布站点地址。
	Releases = "https://sshbridge.online/releases"
	// Contact 联系邮箱。
	Contact = "support@sshbridge.online"
	// Version 构建版本号（UTC 时间戳 YYYYMMDD-HHMMSS）；开发构建为 dev-unknown。
	Version = "dev-unknown"
	// BuildUTC 构建 UTC 时间（RFC3339）；开发构建为空。
	BuildUTC = ""
	// BuildEpochRaw 构建 Unix 秒的字符串形式（供 -X 注入）；"0" 表示开发构建。
	BuildEpochRaw = "0"
)

// ExpireDays 应用授权期（天）。
const ExpireDays = 180

// BuildEpoch 返回构建 Unix 秒；0 表示开发构建（永不过期）。
func BuildEpoch() int64 {
	n, err := strconv.ParseInt(BuildEpochRaw, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// IsDev 是否为开发构建。
func IsDev() bool { return BuildEpoch() == 0 }

// ExpireEpoch 返回过期 Unix 秒；开发构建返回 0。
func ExpireEpoch() int64 {
	b := BuildEpoch()
	if b == 0 {
		return 0
	}
	return b + ExpireDays*86400
}

// Expired 判断给定时刻是否已过期；开发构建永不过期。
func Expired(now time.Time) bool {
	e := ExpireEpoch()
	if e == 0 {
		return false
	}
	return now.Unix() > e
}

// BuildUTCString 返回构建 UTC 时间文本（RFC3339）。
func BuildUTCString() string {
	if BuildUTC != "" {
		return BuildUTC
	}
	if b := BuildEpoch(); b > 0 {
		return time.Unix(b, 0).UTC().Format("2006-01-02T15:04:05Z")
	}
	return ""
}

// ExpireUTCString 返回过期 UTC 时间文本；开发构建返回空串。
func ExpireUTCString() string {
	e := ExpireEpoch()
	if e == 0 {
		return ""
	}
	return time.Unix(e, 0).UTC().Format("2006-01-02T15:04:05Z")
}
