package nfsd

import (
	"os"
)

const (
	nf3reg  = 1
	nf3dir  = 2
	nf3blk  = 3
	nf3chr  = 4
	nf3lnk  = 5
	nf3sock = 6
	nf3fifo = 7

	modeDir     = 0040000
	modeReg     = 0100000
	modeSymlink = 0120000
)

type nfsTime struct {
	Sec  uint32
	Nsec uint32
}

type fattr3 struct {
	Type   uint32
	Mode   uint32
	Nlink  uint32
	UID    uint32
	GID    uint32
	Size   uint64
	Used   uint64
	Rdev1  uint32
	Rdev2  uint32
	Fsid   uint64
	FileID uint64
	Atime  nfsTime
	Mtime  nfsTime
	Ctime  nfsTime
}

func timeToNFS(sec, nsec int64) nfsTime {
	if sec < 0 {
		sec = 0
	}
	return nfsTime{Sec: uint32(sec), Nsec: uint32(nsec)}
}

func ftypeFromMode(m os.FileMode) uint32 {
	switch {
	case m.IsDir():
		return nf3dir
	case m&os.ModeSymlink != 0:
		return nf3lnk
	case m&os.ModeSocket != 0:
		return nf3sock
	case m&os.ModeNamedPipe != 0:
		return nf3fifo
	case m&os.ModeCharDevice != 0:
		return nf3chr
	case m&os.ModeDevice != 0:
		return nf3blk
	default:
		return nf3reg
	}
}

func posixMode(m os.FileMode, t uint32) uint32 {
	out := uint32(m.Perm())
	switch t {
	case nf3dir:
		out |= modeDir
	case nf3lnk:
		out |= modeSymlink
	default:
		out |= modeReg
	}
	return out
}

func (f fattr3) encode(e *xdrEnc) {
	e.u32(f.Type)
	e.u32(f.Mode)
	e.u32(f.Nlink)
	e.u32(f.UID)
	e.u32(f.GID)
	e.u64(f.Size)
	e.u64(f.Used)
	e.u32(f.Rdev1)
	e.u32(f.Rdev2)
	e.u64(f.Fsid)
	e.u64(f.FileID)
	e.u32(f.Atime.Sec)
	e.u32(f.Atime.Nsec)
	e.u32(f.Mtime.Sec)
	e.u32(f.Mtime.Nsec)
	e.u32(f.Ctime.Sec)
	e.u32(f.Ctime.Nsec)
}

func encodePostAttr(e *xdrEnc, attr *fattr3) {
	if attr == nil {
		e.bool(false)
		return
	}
	e.bool(true)
	attr.encode(e)
}

// encodeWCC writes wcc_data with an optionally available pre-op attribute blob.
func encodeWCC(e *xdrEnc, pre *fattr3, post *fattr3) {
	if pre == nil {
		e.bool(false)
	} else {
		e.bool(true)
		e.u64(pre.Size)
		e.u32(pre.Mtime.Sec)
		e.u32(pre.Mtime.Nsec)
		e.u32(pre.Ctime.Sec)
		e.u32(pre.Ctime.Nsec)
	}
	encodePostAttr(e, post)
}
