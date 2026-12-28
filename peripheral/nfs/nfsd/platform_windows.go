//go:build windows

package nfsd

import (
	"hash/crc64"
	"os"
	"strings"
	"time"
)

func fileIDFromStat(rel string, _ any) uint64 {
	return crc64.Checksum([]byte(rel), crc64.MakeTable(crc64.ISO))
}

func chownPath(string, int, int) error { return nil }

func errnoCode(error) (uint32, bool) { return 0, false }

func attrFromInfo(rel string, info os.FileInfo) fattr3 {
	f := fattr3{
		Type:   ftypeFromMode(info.Mode()),
		Nlink:  1,
		Size:   uint64(info.Size()),
		Used:   uint64(info.Size()),
		Fsid:   1,
		FileID: fileIDFromStat(rel, nil),
	}
	f.Mode = posixMode(info.Mode(), f.Type)
	mt := info.ModTime()
	f.Mtime = timeToNFS(mt.Unix(), int64(mt.Nanosecond()))
	f.Atime = f.Mtime
	f.Ctime = f.Mtime
	return f
}

func atimeOf(info os.FileInfo) time.Time { return info.ModTime() }

func diskSpace(string) (total, free, avail uint64) {
	return 1 << 40, 512 << 30, 512 << 30
}

func validPlatformName(name string) bool {
	if strings.ContainsAny(name, `<>:"|?*`) {
		return false
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	base := strings.ToUpper(name)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false
	}
	return true
}

// chmodMode 在 Windows 上 chmod 可能失败且无语义，忽略错误以保持与旧行为一致。
func chmodMode(path string, mode os.FileMode) error {
	_ = os.Chmod(path, mode)
	return nil
}
