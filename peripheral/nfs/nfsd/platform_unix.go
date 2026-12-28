//go:build !windows

package nfsd

import (
	"hash/crc64"
	"os"
	"syscall"
	"time"
)

func fileIDFromStat(rel string, st *syscall.Stat_t) uint64 {
	if st != nil && st.Ino != 0 {
		return st.Ino
	}
	return crc64.Checksum([]byte(rel), crc64.MakeTable(crc64.ISO))
}

func chownPath(path string, uid, gid int) error {
	return os.Chown(path, uid, gid)
}

func errnoCode(err error) (uint32, bool) {
	if err == nil {
		return 0, false
	}
	if pe, ok := err.(*os.PathError); ok {
		err = pe.Err
	}
	if le, ok := err.(*os.LinkError); ok {
		err = le.Err
	}
	if e, ok := err.(syscall.Errno); ok {
		return uint32(e), true
	}
	return 0, false
}

func attrFromInfo(rel string, info os.FileInfo) fattr3 {
	f := fattr3{Type: ftypeFromMode(info.Mode()), Nlink: 1, Size: uint64(info.Size()), Used: uint64(info.Size()), Fsid: 1}
	f.Mode = posixMode(info.Mode(), f.Type)
	mt := info.ModTime()
	f.Mtime = timeToNFS(mt.Unix(), int64(mt.Nanosecond()))
	f.Atime = f.Mtime
	f.Ctime = f.Mtime
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		f.Nlink = uint32(st.Nlink)
		f.Fsid = uint64(st.Dev)
		f.FileID = fileIDFromStat(rel, st)
		f.Used = uint64(st.Blocks) * 512
		f.Rdev1 = uint32(st.Rdev >> 8)
		f.Rdev2 = uint32(st.Rdev & 0xff)
		f.Atime = timeToNFS(st.Atim.Sec, st.Atim.Nsec)
		f.Ctime = timeToNFS(st.Ctim.Sec, st.Ctim.Nsec)
	}
	if f.FileID == 0 {
		f.FileID = fileIDFromStat(rel, nil)
	}
	return f
}

func atimeOf(info os.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return time.Unix(st.Atim.Sec, st.Atim.Nsec)
	}
	return info.ModTime()
}

func diskSpace(path string) (total, free, avail uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 1 << 40, 512 << 30, 512 << 30
	}
	bs := uint64(st.Bsize)
	return st.Blocks * bs, st.Bfree * bs, st.Bavail * bs
}

func validPlatformName(string) bool { return true }

func chmodMode(path string, mode os.FileMode) error { return os.Chmod(path, mode) }
