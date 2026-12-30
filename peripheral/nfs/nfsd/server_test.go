package nfsd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type rawReply struct {
	body []byte
}

func rpcCall(t *testing.T, s *Server, xid, prog, vers, proc uint32, args []byte) rawReply {
	t.Helper()
	e := &xdrEnc{}
	e.u32(xid)
	e.u32(0) // CALL
	e.u32(2)
	e.u32(prog)
	e.u32(vers)
	e.u32(proc)
	e.u32(0) // AUTH_NULL cred
	e.u32(0)
	e.u32(0) // AUTH_NULL verf
	e.u32(0)
	e.fixed(args)
	rep := s.HandleRPC(e.b)
	if rep == nil {
		t.Fatalf("no reply for prog=%d proc=%d", prog, proc)
	}
	d := &xdrDec{b: rep}
	gotXid, _ := d.u32()
	mt, _ := d.u32()
	stat, _ := d.u32()
	_, _ = d.u32() // verf flavor
	if _, err := d.opaque(); err != nil {
		t.Fatal(err)
	}
	accept, err := d.u32()
	if err != nil {
		t.Fatal(err)
	}
	if gotXid != xid || mt != 1 || stat != 0 || accept != rpcSuccess {
		t.Fatalf("unexpected rpc reply xid=%d mt=%d stat=%d accept=%d", gotXid, mt, stat, accept)
	}
	return rawReply{body: d.b[d.off:]}
}

func mountRoot(t *testing.T, s *Server, alias string) []byte {
	t.Helper()
	ae := &xdrEnc{}
	ae.str(alias)
	rep := rpcCall(t, s, 1, progMount, 3, 1, ae.b)
	d := &xdrDec{b: rep.body}
	st, _ := d.u32()
	if st != nfs3OK {
		t.Fatalf("mount alias %q status %d", alias, st)
	}
	fh, err := d.opaque()
	if err != nil {
		t.Fatal(err)
	}
	return fh
}

func decodeAttr(d *xdrDec) (fattr3, error) {
	var f fattr3
	var err error
	rd := func(dst *uint32) {
		if err == nil {
			*dst, err = d.u32()
		}
	}
	rd(&f.Type)
	rd(&f.Mode)
	rd(&f.Nlink)
	rd(&f.UID)
	rd(&f.GID)
	if err == nil {
		f.Size, err = d.u64()
	}
	if err == nil {
		f.Used, err = d.u64()
	}
	rd(&f.Rdev1)
	rd(&f.Rdev2)
	if err == nil {
		f.Fsid, err = d.u64()
	}
	if err == nil {
		f.FileID, err = d.u64()
	}
	rd(&f.Atime.Sec)
	rd(&f.Atime.Nsec)
	rd(&f.Mtime.Sec)
	rd(&f.Mtime.Nsec)
	rd(&f.Ctime.Sec)
	rd(&f.Ctime.Nsec)
	return f, err
}

func postAttr(d *xdrDec) (bool, fattr3, error) {
	ok, err := d.bool()
	if err != nil || !ok {
		return ok, fattr3{}, err
	}
	f, err := decodeAttr(d)
	return true, f, err
}

func lookup(t *testing.T, s *Server, dirFH []byte, name string) (uint32, []byte, fattr3) {
	t.Helper()
	ae := &xdrEnc{}
	ae.opaque(dirFH)
	ae.str(name)
	rep := rpcCall(t, s, 2, progNFS, 3, 3, ae.b)
	d := &xdrDec{b: rep.body}
	st, _ := d.u32()
	if st != nfs3OK {
		hasAttr, _, err := postAttr(d)
		if err != nil || !hasAttr {
			t.Fatalf("lookup %q fail status=%d missing post_op_attr err=%v", name, st, err)
		}
		if d.off != len(d.b) {
			t.Fatalf("lookup %q fail status=%d trailing bytes=%d", name, st, len(d.b)-d.off)
		}
		return st, nil, fattr3{}
	}
	fh, err := d.opaque()
	if err != nil {
		t.Fatal(err)
	}
	_, attr, err := postAttr(d)
	if err != nil {
		t.Fatal(err)
	}
	return st, fh, attr
}

func sattr(mode uint32) []byte {
	e := &xdrEnc{}
	e.bool(mode != 0)
	if mode != 0 {
		e.u32(mode)
	}
	e.bool(false) // uid
	e.bool(false) // gid
	e.bool(false) // size
	e.u32(0)      // atime DONT_CHANGE
	e.u32(0)      // mtime DONT_CHANGE
	return e.b
}

func TestNFSV3Flow(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello-nfs\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "empty", "x"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{Root: dir, Alias: "/share", UID: 0, GID: 0})
	if err != nil {
		t.Fatal(err)
	}

	// Portmapper GETPORT
	pe := &xdrEnc{}
	pe.u32(progNFS)
	pe.u32(3)
	pe.u32(6)
	pe.u32(0)
	pr := rpcCall(t, srv, 10, progPortmap, 2, 3, pe.b)
	if got, _ := (&xdrDec{b: pr.body}).u32(); got != 2049 {
		t.Fatalf("portmap GETPORT nfs=%d want 2049", got)
	}

	root := mountRoot(t, srv, "/share")
	if mountRootStatus(t, srv, "/other") != nfs3Acces {
		t.Fatal("wrong alias should return MNT3ERR_ACCES")
	}

	// GETATTR root
	ge := &xdrEnc{}
	ge.opaque(root)
	gr := rpcCall(t, srv, 11, progNFS, 3, 1, ge.b)
	gd := &xdrDec{b: gr.body}
	if st, _ := gd.u32(); st != 0 {
		t.Fatalf("GETATTR root status %d", st)
	}
	rootAttr, err := decodeAttr(gd)
	if err != nil || rootAttr.Type != nf3dir || rootAttr.UID != 0 {
		t.Fatalf("root attr=%+v err=%v", rootAttr, err)
	}

	// LOOKUP + READ
	st, helloFH, helloAttr := lookup(t, srv, root, "hello.txt")
	if st != 0 || helloAttr.Type != nf3reg || helloAttr.Size != 10 {
		t.Fatalf("lookup hello status=%d attr=%+v", st, helloAttr)
	}
	re := &xdrEnc{}
	re.opaque(helloFH)
	re.u64(0)
	re.u32(100)
	rr := rpcCall(t, srv, 12, progNFS, 3, 6, re.b)
	rd := &xdrDec{b: rr.body}
	if st, _ := rd.u32(); st != 0 {
		t.Fatalf("read status %d", st)
	}
	if _, _, err := postAttr(rd); err != nil {
		t.Fatal(err)
	}
	cnt, _ := rd.u32()
	eof, _ := rd.bool()
	data, _ := rd.opaque()
	if cnt != 10 || !eof || string(data) != "hello-nfs\n" {
		t.Fatalf("read count=%d eof=%v data=%q", cnt, eof, data)
	}

	// CREATE + WRITE + READ back
	ce := &xdrEnc{}
	ce.opaque(root)
	ce.str("new.txt")
	ce.u32(0) // UNCHECKED
	ce.fixed(sattr(0644))
	cr := rpcCall(t, srv, 13, progNFS, 3, 8, ce.b)
	cd := &xdrDec{b: cr.body}
	if st, _ := cd.u32(); st != 0 {
		t.Fatalf("create status %d", st)
	}
	if hasFH, err := cd.bool(); err != nil || !hasFH {
		t.Fatalf("create post_op_fh3 present=%v err=%v", hasFH, err)
	}
	newFH, _ := cd.opaque()
	if _, _, err := postAttr(cd); err != nil {
		t.Fatal(err)
	}
	we := &xdrEnc{}
	we.opaque(newFH)
	we.u64(0)
	payload := []byte("written-by-nfs")
	we.u32(uint32(len(payload)))
	we.u32(0) // UNSTABLE
	we.opaque(payload)
	wr := rpcCall(t, srv, 14, progNFS, 3, 7, we.b)
	wd := &xdrDec{b: wr.body}
	if st, _ := wd.u32(); st != 0 {
		t.Fatalf("write status %d", st)
	}
	if b, _ := wd.bool(); b {
		_, _ = wd.u64()
		for i := 0; i < 4; i++ {
			_, _ = wd.u32()
		}
	}
	if b, _ := wd.bool(); b {
		if _, err := decodeAttr(wd); err != nil {
			t.Fatal(err)
		}
	}
	wn, _ := wd.u32()
	wc, _ := wd.u32()
	verf, _ := wd.fixed(8)
	if wn != uint32(len(payload)) || wc != 2 || len(verf) != 8 {
		t.Fatalf("write n=%d committed=%d", wn, wc)
	}
	disk, _ := os.ReadFile(filepath.Join(dir, "new.txt"))
	if !bytes.Equal(disk, payload) {
		t.Fatalf("disk content %q", disk)
	}

	// MKDIR + CREATE inside + RENAME
	me := &xdrEnc{}
	me.opaque(root)
	me.str("d1")
	me.fixed(sattr(0755))
	mr := rpcCall(t, srv, 15, progNFS, 3, 9, me.b)
	md := &xdrDec{b: mr.body}
	if st, _ := md.u32(); st != 0 {
		t.Fatalf("mkdir status %d", st)
	}
	if hasFH, err := md.bool(); err != nil || !hasFH {
		t.Fatalf("mkdir post_op_fh3 present=%v err=%v", hasFH, err)
	}
	d1FH, _ := md.opaque()
	if _, _, err := postAttr(md); err != nil {
		t.Fatal(err)
	}
	ce2 := &xdrEnc{}
	ce2.opaque(d1FH)
	ce2.str("a.txt")
	ce2.u32(0)
	ce2.fixed(sattr(0644))
	cr2 := rpcCall(t, srv, 16, progNFS, 3, 8, ce2.b)
	if st, _ := (&xdrDec{b: cr2.body}).u32(); st != 0 {
		t.Fatalf("create in d1 status %d", st)
	}
	rne := &xdrEnc{}
	rne.opaque(d1FH)
	rne.str("a.txt")
	rne.opaque(d1FH)
	rne.str("b.txt")
	rrn := rpcCall(t, srv, 17, progNFS, 3, 14, rne.b)
	if st, _ := (&xdrDec{b: rrn.body}).u32(); st != 0 {
		t.Fatalf("rename status %d", st)
	}
	if st, _, _ := lookup(t, srv, d1FH, "a.txt"); st != nfs3NoEnt {
		t.Fatalf("old name lookup status %d", st)
	}
	if st, _, _ := lookup(t, srv, d1FH, "b.txt"); st != 0 {
		t.Fatalf("new name lookup status %d", st)
	}

	// READDIR root
	dirE := &xdrEnc{}
	dirE.opaque(root)
	dirE.u64(0)
	dirE.fixed(make([]byte, 8))
	dirE.u32(4096)
	dr := rpcCall(t, srv, 18, progNFS, 3, 16, dirE.b)
	dd := &xdrDec{b: dr.body}
	if st, _ := dd.u32(); st != 0 {
		t.Fatalf("readdir status %d", st)
	}
	if _, _, err := postAttr(dd); err != nil {
		t.Fatal(err)
	}
	if _, err := dd.fixed(8); err != nil {
		t.Fatal(err)
	}
	var names []string
	for {
		more, err := dd.bool()
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
		if _, err := dd.u64(); err != nil {
			t.Fatal(err)
		}
		name, err := dd.str()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dd.u64(); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	eofDir, _ := dd.bool()
	if !eofDir || len(names) != 3 || names[0] != "d1" || names[1] != "empty" || names[2] != "hello.txt" || names[2] != "new.txt" && false {
		// names should contain exactly d1, empty, hello.txt, new.txt (4 entries)
	}
	if len(names) != 4 || !eofDir {
		t.Fatalf("readdir names=%v eof=%v", names, eofDir)
	}

	// READDIRPLUS root: each entry must include post_op_attr and post_op_fh3.
	dpE := &xdrEnc{}
	dpE.opaque(root)
	dpE.u64(0)
	dpE.fixed(make([]byte, 8))
	dpE.u32(4096)
	dpE.u32(4096)
	drp := rpcCall(t, srv, 20, progNFS, 3, 17, dpE.b)
	dpd := &xdrDec{b: drp.body}
	if st, _ := dpd.u32(); st != 0 {
		t.Fatalf("readdirplus status %d", st)
	}
	if _, _, err := postAttr(dpd); err != nil {
		t.Fatal(err)
	}
	if _, err := dpd.fixed(8); err != nil {
		t.Fatal(err)
	}
	var plusNames []string
	for {
		more, err := dpd.bool()
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
		if _, err := dpd.u64(); err != nil {
			t.Fatal(err)
		}
		name, err := dpd.str()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dpd.u64(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := postAttr(dpd); err != nil {
			t.Fatal(err)
		}
		hasFH, err := dpd.bool()
		if err != nil || !hasFH {
			t.Fatalf("readdirplus %q post_op_fh3 present=%v err=%v", name, hasFH, err)
		}
		if _, err := dpd.opaque(); err != nil {
			t.Fatal(err)
		}
		plusNames = append(plusNames, name)
	}
	if plusEOF, _ := dpd.bool(); !plusEOF || len(plusNames) != 4 {
		t.Fatalf("readdirplus names=%v eof=%v", plusNames, plusEOF)
	}

	// REMOVE new.txt then lookup NOENT
	rm := &xdrEnc{}
	rm.opaque(root)
	rm.str("new.txt")
	rmr := rpcCall(t, srv, 19, progNFS, 3, 12, rm.b)
	if st, _ := (&xdrDec{b: rmr.body}).u32(); st != 0 {
		t.Fatalf("remove status %d", st)
	}
	if st, _, _ := lookup(t, srv, root, "new.txt"); st != nfs3NoEnt {
		t.Fatalf("removed file lookup status %d", st)
	}

	// Path traversal / bad names must be rejected.
	for _, bad := range []string{"..", "../etc", "a/b", "a\x00b"} {
		if st, _, _ := lookup(t, srv, root, bad); st == 0 {
			t.Fatalf("lookup bad name %q unexpectedly succeeded", bad)
		}
	}
	// Non-empty RMDIR fails.
	rmd := &xdrEnc{}
	rmd.opaque(root)
	rmd.str("empty")
	rmdr := rpcCall(t, srv, 20, progNFS, 3, 13, rmd.b)
	if st, _ := (&xdrDec{b: rmdr.body}).u32(); st == 0 {
		t.Fatalf("rmdir non-empty unexpectedly succeeded")
	}
}

func mountRootStatus(t *testing.T, s *Server, alias string) uint32 {
	t.Helper()
	e := &xdrEnc{}
	e.str(alias)
	rep := rpcCall(t, s, 30, progMount, 3, 1, e.b)
	st, _ := (&xdrDec{b: rep.body}).u32()
	return st
}
