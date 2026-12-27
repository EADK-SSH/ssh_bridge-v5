//go:build windows

package nfsd

import (
	"hash/crc64"
	"os"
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
