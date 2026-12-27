// Package nfsd implements a self-contained user-space NFSv3 server (RPC over
// TCP/UDP) with MOUNTv3 and a minimal portmapper v2, using only the Go standard
// library. It is embedded in the eadk-nfsd helper process managed by Manager.
package nfsd

import (
	"encoding/binary"
	"errors"
	"strings"
)

var errShort = errors.New("short xdr buffer")

type xdrDec struct {
	b   []byte
	off int
}

func (d *xdrDec) remaining() int { return len(d.b) - d.off }

func (d *xdrDec) u32() (uint32, error) {
	if d.off+4 > len(d.b) {
		return 0, errShort
	}
	v := binary.BigEndian.Uint32(d.b[d.off : d.off+4])
	d.off += 4
	return v, nil
}

func (d *xdrDec) u64() (uint64, error) {
	if d.off+8 > len(d.b) {
		return 0, errShort
	}
	v := binary.BigEndian.Uint64(d.b[d.off : d.off+8])
	d.off += 8
	return v, nil
}

func (d *xdrDec) bool() (bool, error) {
	v, err := d.u32()
	if err != nil {
		return false, err
	}
	return v != 0, nil
}

func (d *xdrDec) fixed(n int) ([]byte, error) {
	if n < 0 || d.off+n > len(d.b) {
		return nil, errShort
	}
	v := d.b[d.off : d.off+n]
	d.off += n
	return v, nil
}

func (d *xdrDec) opaque() ([]byte, error) {
	n, err := d.u32()
	if err != nil {
		return nil, err
	}
	if int(n) < 0 || int(n) > d.remaining() {
		return nil, errShort
	}
	v, err := d.fixed(int(n))
	if err != nil {
		return nil, err
	}
	pad := (4 - (int(n) % 4)) % 4
	if pad > 0 {
		if _, err := d.fixed(pad); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (d *xdrDec) str() (string, error) {
	v, err := d.opaque()
	if err != nil {
		return "", err
	}
	return string(v), nil
}

type xdrEnc struct {
	b []byte
}

func (e *xdrEnc) u32(v uint32) {
	var tmp [4]byte
	binary.BigEndian.PutUint32(tmp[:], v)
	e.b = append(e.b, tmp[:]...)
}

func (e *xdrEnc) u64(v uint64) {
	var tmp [8]byte
	binary.BigEndian.PutUint64(tmp[:], v)
	e.b = append(e.b, tmp[:]...)
}

func (e *xdrEnc) bool(v bool) {
	if v {
		e.u32(1)
	} else {
		e.u32(0)
	}
}

func (e *xdrEnc) fixed(v []byte) {
	e.b = append(e.b, v...)
}

func (e *xdrEnc) opaque(v []byte) {
	e.u32(uint32(len(v)))
	e.b = append(e.b, v...)
	pad := (4 - (len(v) % 4)) % 4
	for i := 0; i < pad; i++ {
		e.b = append(e.b, 0)
	}
}

func (e *xdrEnc) str(s string) {
	e.opaque([]byte(s))
}

func (e *xdrEnc) padTo4() {
	for len(e.b)%4 != 0 {
		e.b = append(e.b, 0)
	}
}

func xdrString(b []byte) string { return strings.Clone(string(b)) }
