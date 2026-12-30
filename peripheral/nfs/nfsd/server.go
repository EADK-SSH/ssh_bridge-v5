package nfsd

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	progPortmap = 100000
	progNFS     = 100003
	progMount   = 100005
	nfsVersion  = 3
	mountVer    = 3

	rpcSuccess      = 0
	rpcProgUnavail  = 1
	rpcProgMismatch = 2
	rpcProcUnavail  = 3
	rpcGarbageArgs  = 4

	nfs3OK          = 0
	nfs3NoEnt       = 2
	nfs3IO          = 5
	nfs3Acces       = 13
	nfs3Exist       = 17
	nfs3NotDir      = 20
	nfs3IsDir       = 21
	nfs3Inval       = 22
	nfs3NameTooLong = 63
	nfs3NotEmpty    = 66
	nfs3NotSupp     = 10004
	nfs3BadCookie   = 10003
	nfs3NotSync     = 10002
)

const handleMagic = "EADKNF01"

// Config configures the embedded NFSv3 server.
type Config struct {
	Root        string
	Alias       string
	UID         int
	GID         int
	Bind        string
	Port        int
	PortmapPort int
}

type handleTable struct {
	mu     sync.Mutex
	byID   map[uint64]string
	byPath map[string]uint64
	next   uint64
}

func newHandleTable() *handleTable {
	t := &handleTable{byID: map[uint64]string{}, byPath: map[string]uint64{"": 1}, next: 2}
	t.byID[1] = ""
	return t
}

func (t *handleTable) idFor(rel string) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if id, ok := t.byPath[rel]; ok {
		return id
	}
	id := t.next
	t.next++
	t.byPath[rel] = id
	t.byID[id] = rel
	return id
}

func (t *handleTable) pathFor(id uint64) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rel, ok := t.byID[id]
	return rel, ok
}

func (t *handleTable) renamed(oldRel, newRel string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	prefix := oldRel + "/"
	for id, p := range t.byID {
		var np string
		if p == oldRel {
			np = newRel
		} else if strings.HasPrefix(p, prefix) {
			np = newRel + "/" + strings.TrimPrefix(p, prefix)
		} else {
			continue
		}
		delete(t.byPath, p)
		t.byPath[np] = id
		t.byID[id] = np
	}
}

// Server is one NFSv3 + MOUNTv3 + portmapper instance.
type Server struct {
	cfg     Config
	rootAbs string
	handles *handleTable
}

// New validates and builds a server.
func New(cfg Config) (*Server, error) {
	if cfg.Alias == "" {
		cfg.Alias = "/share"
	}
	if !strings.HasPrefix(cfg.Alias, "/") || strings.Contains(cfg.Alias, "..") || strings.ContainsAny(cfg.Alias, " \t\r\n") {
		return nil, fmt.Errorf("invalid export alias: %q", cfg.Alias)
	}
	if cfg.Bind == "" {
		cfg.Bind = "0.0.0.0"
	}
	if cfg.Port == 0 {
		cfg.Port = 2049
	}
	if cfg.PortmapPort == 0 {
		cfg.PortmapPort = 111
	}
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, err
	}
	if ev, err := filepath.EvalSymlinks(root); err == nil {
		root = ev
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("nfs root directory not found: %s", root)
	}
	cfg.Alias = path.Clean(cfg.Alias)
	return &Server{cfg: cfg, rootAbs: root, handles: newHandleTable()}, nil
}

func encodeHandle(id uint64) []byte {
	b := make([]byte, 16)
	copy(b[:8], handleMagic)
	binary.BigEndian.PutUint64(b[8:], id)
	return b
}

func (s *Server) rootHandle() []byte { return encodeHandle(1) }

func (s *Server) handleFor(rel string) []byte { return encodeHandle(s.handles.idFor(rel)) }

func (s *Server) relOfHandle(h []byte) (string, bool) {
	if len(h) != 16 || !bytes.Equal(h[:8], []byte(handleMagic)) {
		return "", false
	}
	return s.handles.pathFor(binary.BigEndian.Uint64(h[8:]))
}

func cleanRel(rel string) (string, error) {
	if rel == "" {
		return "", nil
	}
	if strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") {
		return "", fs.ErrPermission
	}
	rel = strings.ReplaceAll(rel, "\\", "/")
	parts := strings.Split(rel, "/")
	out := parts[:0]
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return "", fs.ErrPermission
		}
		out = append(out, p)
	}
	return strings.Join(out, "/"), nil
}

func validName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	for _, r := range name {
		if r < 0x20 {
			return false
		}
	}
	if !validPlatformName(name) {
		return false
	}

	return true
}

func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func (s *Server) rawAbs(rel string) string {
	if rel == "" {
		return s.rootAbs
	}
	return filepath.Join(s.rootAbs, filepath.FromSlash(rel))
}

func (s *Server) safeExisting(rel string) (string, error) {
	rel, err := cleanRel(rel)
	if err != nil {
		return "", err
	}
	abs := s.rawAbs(rel)
	ev, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if !within(s.rootAbs, ev) {
		return "", fs.ErrPermission
	}
	return ev, nil
}

func (s *Server) safeNew(rel string) (string, error) {
	rel, err := cleanRel(rel)
	if err != nil {
		return "", err
	}
	if rel == "" {
		return "", fs.ErrPermission
	}
	abs := s.rawAbs(rel)
	name := filepath.Base(abs)
	if !validName(name) {
		return "", fs.ErrInvalid
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	if !within(s.rootAbs, parent) {
		return "", fs.ErrPermission
	}
	out := filepath.Join(parent, name)
	if !within(s.rootAbs, out) {
		return "", fs.ErrPermission
	}
	return out, nil
}

var (
	errNotDirSentinel = errors.New("not a directory")
	errIsDirSentinel  = errors.New("is a directory")
)

func statusFromErr(err error) uint32 {
	if err == nil {
		return nfs3OK
	}
	if errors.Is(err, errNotDirSentinel) {
		return nfs3NotDir
	}
	if errors.Is(err, errIsDirSentinel) {
		return nfs3IsDir
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nfs3NoEnt
	}
	if errors.Is(err, fs.ErrPermission) {
		return nfs3Acces
	}
	if errors.Is(err, fs.ErrExist) {
		return nfs3Exist
	}
	if errors.Is(err, fs.ErrInvalid) {
		return nfs3Inval
	}
	if code, ok := errnoCode(err); ok {
		switch code {
		case 20:
			return nfs3NotDir
		case 21:
			return nfs3IsDir
		case 22:
			return nfs3Inval
		case 28:
			return 28
		case 30:
			return 30
		case 36:
			return nfs3NameTooLong
		case 39:
			return nfs3NotEmpty
		case 63:
			return nfs3NameTooLong
		case 66:
			return nfs3NotEmpty
		}
	}
	return nfs3IO
}

func (s *Server) makeAttr(rel string) (*fattr3, error) {
	abs, err := s.safeExisting(rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	f := attrFromInfo(rel, info)
	if s.cfg.UID >= 0 {
		f.UID = uint32(s.cfg.UID)
	}
	if s.cfg.GID >= 0 {
		f.GID = uint32(s.cfg.GID)
	}
	return &f, nil
}

func (s *Server) attrOrNil(rel string) *fattr3 {
	a, err := s.makeAttr(rel)
	if err != nil {
		return nil
	}
	return a
}

func (s *Server) childRel(dir, name string) (string, error) {
	if dir != "" {
		d, err := cleanRel(dir)
		if err != nil {
			return "", err
		}
		dir = d
	}
	if !validName(name) {
		return "", fs.ErrInvalid
	}
	if dir == "" {
		return name, nil
	}
	return dir + "/" + name, nil
}

func (s *Server) checkDir(rel string) error {
	abs, err := s.safeExisting(rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errNotDirSentinel
	}
	return nil
}

// -------- RPC framing and dispatch --------

type rpcRequest struct {
	xid, prog, vers, proc uint32
	args                  []byte
}

func parseRPC(msg []byte) (*rpcRequest, error) {
	d := &xdrDec{b: msg}
	xid, err := d.u32()
	if err != nil {
		return nil, err
	}
	mt, err := d.u32()
	if err != nil {
		return nil, err
	}
	if mt != 0 {
		return nil, errors.New("not an RPC call")
	}
	rpcv, err := d.u32()
	if err != nil || rpcv != 2 {
		return nil, errors.New("unsupported rpc version")
	}
	prog, err := d.u32()
	if err != nil {
		return nil, err
	}
	vers, err := d.u32()
	if err != nil {
		return nil, err
	}
	proc, err := d.u32()
	if err != nil {
		return nil, err
	}
	if _, err := d.u32(); err != nil { // cred flavor
		return nil, err
	}
	if _, err := d.opaque(); err != nil { // cred body
		return nil, err
	}
	if _, err := d.u32(); err != nil { // verf flavor
		return nil, err
	}
	if _, err := d.opaque(); err != nil { // verf body
		return nil, err
	}
	return &rpcRequest{xid: xid, prog: prog, vers: vers, proc: proc, args: d.b[d.off:]}, nil
}

func acceptedReply(xid uint32, acceptStat uint32, extra []byte, body []byte) []byte {
	e := &xdrEnc{b: make([]byte, 0, 32+len(extra)+len(body))}
	e.u32(xid)
	e.u32(1) // REPLY
	e.u32(0) // MSG_ACCEPTED
	e.u32(0) // AUTH_NULL flavor
	e.u32(0) // verifier length
	e.u32(acceptStat)
	e.fixed(extra)
	e.fixed(body)
	return e.b
}

// HandleRPC processes one RPC message and returns the reply bytes (nil if no reply).
func (s *Server) HandleRPC(msg []byte) []byte {
	req, err := parseRPC(msg)
	if err != nil {
		return nil
	}
	switch req.prog {
	case progPortmap:
		if req.vers != 2 {
			extra := &xdrEnc{}
			extra.u32(2)
			extra.u32(2)
			return acceptedReply(req.xid, rpcProgMismatch, extra.b, nil)
		}
		body, stat := s.handlePortmap(req.proc, req.args)
		return acceptedReply(req.xid, stat, nil, body)
	case progMount:
		if req.vers != mountVer {
			extra := &xdrEnc{}
			extra.u32(mountVer)
			extra.u32(mountVer)
			return acceptedReply(req.xid, rpcProgMismatch, extra.b, nil)
		}
		body, stat := s.handleMount(req.proc, req.args)
		return acceptedReply(req.xid, stat, nil, body)
	case progNFS:
		if req.vers != nfsVersion {
			extra := &xdrEnc{}
			extra.u32(nfsVersion)
			extra.u32(nfsVersion)
			return acceptedReply(req.xid, rpcProgMismatch, extra.b, nil)
		}
		body, stat := s.handleNFS(req.proc, req.args)
		return acceptedReply(req.xid, stat, nil, body)
	default:
		return acceptedReply(req.xid, rpcProgUnavail, nil, nil)
	}
}

func (s *Server) handlePortmap(proc uint32, args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	e := &xdrEnc{}
	switch proc {
	case 0: // NULL
		return nil, rpcSuccess
	case 1, 2: // SET / UNSET
		if _, err := d.u32(); err != nil { // prog, vers, prot, port
			return nil, rpcGarbageArgs
		}
		if _, err := d.u32(); err != nil {
			return nil, rpcGarbageArgs
		}
		if _, err := d.u32(); err != nil {
			return nil, rpcGarbageArgs
		}
		if _, err := d.u32(); err != nil {
			return nil, rpcGarbageArgs
		}
		e.bool(true)
		return e.b, rpcSuccess
	case 3: // GETPORT
		prog, err := d.u32()
		if err != nil {
			return nil, rpcGarbageArgs
		}
		vers, err := d.u32()
		if err != nil {
			return nil, rpcGarbageArgs
		}
		prot, err := d.u32()
		if err != nil {
			return nil, rpcGarbageArgs
		}
		if _, err := d.u32(); err != nil {
			return nil, rpcGarbageArgs
		}
		port := uint32(0)
		if (prog == progNFS && vers == nfsVersion || prog == progMount && vers == mountVer) && (prot == 6 || prot == 17) {
			port = uint32(s.cfg.Port)
		}
		e.u32(port)
		return e.b, rpcSuccess
	case 4: // DUMP
		e.bool(false)
		return e.b, rpcSuccess
	default:
		return nil, rpcProcUnavail
	}
}

func (s *Server) handleMount(proc uint32, args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	e := &xdrEnc{}
	switch proc {
	case 0:
		return nil, rpcSuccess
	case 1: // MNT
		dirpath, err := d.str()
		if err != nil {
			return nil, rpcGarbageArgs
		}
		dh, status := s.mountPath(dirpath)
		e.u32(status)
		if status == nfs3OK {
			e.opaque(dh)
			e.u32(2) // auth flavors
			e.u32(0) // AUTH_NULL
			e.u32(1) // AUTH_UNIX
		}
		return e.b, rpcSuccess
	case 2: // DUMP
		e.bool(false)
		return e.b, rpcSuccess
	case 3, 4: // UMNT / UMNTALL
		return nil, rpcSuccess
	case 5: // EXPORT
		e.bool(true)
		e.str(s.cfg.Alias)
		e.bool(false) // groups
		e.bool(false) // next export
		return e.b, rpcSuccess
	default:
		return nil, rpcProcUnavail
	}
}

func (s *Server) mountPath(dirpath string) ([]byte, uint32) {
	alias := s.cfg.Alias
	clean := path.Clean("/" + dirpath)
	if clean == alias {
		return s.rootHandle(), nfs3OK
	}
	if !strings.HasPrefix(clean, alias+"/") {
		return nil, nfs3Acces
	}
	rel := strings.TrimPrefix(clean, alias+"/")
	if _, err := cleanRel(rel); err != nil {
		return nil, nfs3Acces
	}
	if err := s.checkDir(rel); err != nil {
		return nil, statusFromErr(err)
	}
	return s.handleFor(rel), nfs3OK
}

// -------- NFSv3 --------

func (s *Server) handleNFS(proc uint32, args []byte) ([]byte, uint32) {
	switch proc {
	case 0: // NULL
		return nil, rpcSuccess
	case 1:
		return s.nfsGetattr(args)
	case 2:
		return s.nfsSetattr(args)
	case 3:
		return s.nfsLookup(args)
	case 4:
		return s.nfsAccess(args)
	case 5: // READLINK
		return s.nfsReadlink(args)
	case 6:
		return s.nfsRead(args)
	case 7:
		return s.nfsWrite(args)
	case 8:
		return s.nfsCreate(args)
	case 9:
		return s.nfsMkdir(args)
	case 10, 11, 15: // SYMLINK, MKNOD, LINK unsupported
		return encodeStatusOnly(nfs3NotSupp), rpcSuccess
	case 12:
		return s.nfsRemove(args, false)
	case 13:
		return s.nfsRemove(args, true)
	case 14:
		return s.nfsRename(args)
	case 16:
		return s.nfsReaddir(args, false)
	case 17:
		return s.nfsReaddir(args, true)
	case 18:
		return s.nfsFsstat(args)
	case 19:
		return s.nfsFsinfo(args)
	case 20:
		return s.nfsPathconf(args)
	case 21:
		return s.nfsCommit(args)
	default:
		return nil, rpcProcUnavail
	}
}

func encodeStatusOnly(status uint32) []byte {
	e := &xdrEnc{}
	e.u32(status)
	return e.b
}

func decodeFH(d *xdrDec) ([]byte, error) { return d.opaque() }

func decodeDiropargs(d *xdrDec) ([]byte, string, error) {
	fh, err := decodeFH(d)
	if err != nil {
		return nil, "", err
	}
	name, err := d.str()
	if err != nil {
		return nil, "", err
	}
	return fh, name, nil
}

type sattr3 struct {
	mode  *uint32
	uid   *uint32
	gid   *uint32
	size  *uint64
	atime uint32
	at    nfsTime
	mtime uint32
	mt    nfsTime
}

func decodeSattr(d *xdrDec) (sattr3, error) {
	var s sattr3
	if b, err := d.bool(); err != nil {
		return s, err
	} else if b {
		v, err := d.u32()
		if err != nil {
			return s, err
		}
		s.mode = &v
	}
	if b, err := d.bool(); err != nil {
		return s, err
	} else if b {
		v, err := d.u32()
		if err != nil {
			return s, err
		}
		s.uid = &v
	}
	if b, err := d.bool(); err != nil {
		return s, err
	} else if b {
		v, err := d.u32()
		if err != nil {
			return s, err
		}
		s.gid = &v
	}
	if b, err := d.bool(); err != nil {
		return s, err
	} else if b {
		v, err := d.u64()
		if err != nil {
			return s, err
		}
		s.size = &v
	}
	how, err := d.u32()
	if err != nil {
		return s, err
	}
	s.atime = how
	if how == 2 {
		sec, err := d.u32()
		if err != nil {
			return s, err
		}
		nsec, err := d.u32()
		if err != nil {
			return s, err
		}
		s.at = nfsTime{Sec: sec, Nsec: nsec}
	}
	how, err = d.u32()
	if err != nil {
		return s, err
	}
	s.mtime = how
	if how == 2 {
		sec, err := d.u32()
		if err != nil {
			return s, err
		}
		nsec, err := d.u32()
		if err != nil {
			return s, err
		}
		s.mt = nfsTime{Sec: sec, Nsec: nsec}
	}
	return s, nil
}

func (s *Server) applySattr(abs string, sa sattr3) error {
	if sa.uid != nil || sa.gid != nil {
		uid, gid := -1, -1
		if sa.uid != nil {
			uid = int(*sa.uid)
		}
		if sa.gid != nil {
			gid = int(*sa.gid)
		}
		// Never allow clients to change ownership away from configured export identity.
		_ = uid
		_ = gid
	}
	if sa.mode != nil {
		if err := chmodMode(abs, os.FileMode(*sa.mode&0777)); err != nil {
			return err
		}
	}
	if sa.size != nil {
		if err := os.Truncate(abs, int64(*sa.size)); err != nil {
			return err
		}
	}
	if sa.atime != 0 || sa.mtime != 0 {
		var at, mt time.Time
		info, err := os.Stat(abs)
		if err != nil {
			return err
		}
		at = atimeOf(info)
		mt = info.ModTime()
		now := time.Now()
		switch sa.atime {
		case 1:
			at = now
		case 2:
			at = time.Unix(int64(sa.at.Sec), int64(sa.at.Nsec))
		}
		switch sa.mtime {
		case 1:
			mt = now
		case 2:
			mt = time.Unix(int64(sa.mt.Sec), int64(sa.mt.Nsec))
		}
		if err := os.Chtimes(abs, at, mt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) nfsGetattr(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001) // BADHANDLE
		return e.b, rpcSuccess
	}
	attr, err := s.makeAttr(rel)
	if err != nil {
		e.u32(statusFromErr(err))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	attr.encode(e)
	return e.b, rpcSuccess
}

func (s *Server) nfsSetattr(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	sa, err := decodeSattr(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	guard, err := d.bool()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	var guardTime nfsTime
	if guard {
		sec, err := d.u32()
		if err != nil {
			return nil, rpcGarbageArgs
		}
		nsec, err := d.u32()
		if err != nil {
			return nil, rpcGarbageArgs
		}
		guardTime = nfsTime{Sec: sec, Nsec: nsec}
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	pre := s.attrOrNil(rel)
	abs, err := s.safeExisting(rel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, pre, nil)
		return e.b, rpcSuccess
	}
	if guard && pre != nil && (pre.Mtime.Sec != guardTime.Sec || pre.Mtime.Nsec != guardTime.Nsec) {
		e.u32(nfs3NotSync)
		encodeWCC(e, pre, pre)
		return e.b, rpcSuccess
	}
	if err := s.applySattr(abs, sa); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, pre, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	encodeWCC(e, pre, s.attrOrNil(rel))
	return e.b, rpcSuccess
}

func (s *Server) nfsLookup(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, name, err := decodeDiropargs(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	dirRel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	if err := s.checkDir(dirRel); err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	child, err := s.childRel(dirRel, name)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	attr, err := s.makeAttr(child)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	e.opaque(s.handleFor(child))
	encodePostAttr(e, attr)
	encodePostAttr(e, s.attrOrNil(dirRel))
	return e.b, rpcSuccess
}

func (s *Server) nfsAccess(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	requested, err := d.u32()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	attr, err := s.makeAttr(rel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	encodePostAttr(e, attr)
	e.u32(requested & 0x3f)
	return e.b, rpcSuccess
}

func (s *Server) nfsReadlink(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	abs := s.rawAbs(rel)
	info, err := os.Lstat(abs)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	if info.Mode()&os.ModeSymlink == 0 {
		e.u32(nfs3Inval)
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	target, err := os.Readlink(abs)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	encodePostAttr(e, s.attrOrNil(rel))
	e.str(target)
	return e.b, rpcSuccess
}

func (s *Server) nfsRead(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	offset, err := d.u64()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	count, err := d.u32()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	abs, err := s.safeExisting(rel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	f, err := os.Open(abs)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	defer f.Close()
	info, err := f.Stat()
	if err == nil && info.IsDir() {
		e.u32(nfs3IsDir)
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	if count > 1<<20 {
		count = 1 << 20
	}
	buf := make([]byte, int(count))
	n, rerr := f.ReadAt(buf, int64(offset))
	if rerr != nil && !errors.Is(rerr, io.EOF) {
		e.u32(statusFromErr(rerr))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	attr := s.attrOrNil(rel)
	e.u32(nfs3OK)
	encodePostAttr(e, attr)
	e.u32(uint32(n))
	e.bool(errors.Is(rerr, io.EOF) || (n < int(count) && (attr == nil || offset+uint64(n) >= attr.Size)))
	e.opaque(buf[:n])
	return e.b, rpcSuccess
}

func (s *Server) nfsWrite(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	offset, err := d.u64()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	if _, err := d.u32(); err != nil { // count
		return nil, rpcGarbageArgs
	}
	if _, err := d.u32(); err != nil { // stable
		return nil, rpcGarbageArgs
	}
	data, err := d.opaque()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	pre := s.attrOrNil(rel)
	abs, err := s.safeExisting(rel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, pre, nil)
		return e.b, rpcSuccess
	}
	info, err := os.Stat(abs)
	if err == nil && info.IsDir() {
		e.u32(nfs3IsDir)
		encodeWCC(e, pre, pre)
		return e.b, rpcSuccess
	}
	f, err := os.OpenFile(abs, os.O_WRONLY, 0)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, pre, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	n, werr := f.WriteAt(data, int64(offset))
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		e.u32(statusFromErr(werr))
		encodeWCC(e, pre, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	encodeWCC(e, pre, s.attrOrNil(rel))
	e.u32(uint32(n))
	e.u32(2) // FILE_SYNC
	e.fixed(make([]byte, 8))
	return e.b, rpcSuccess
}

func (s *Server) createFile(dirRel, name string, sa *sattr3, exclusive bool, how uint32) (string, error) {
	if err := s.checkDir(dirRel); err != nil {
		return "", err
	}
	child, err := s.childRel(dirRel, name)
	if err != nil {
		return "", err
	}
	abs, err := s.safeNew(child)
	if err != nil {
		return "", err
	}
	if _, statErr := os.Lstat(abs); statErr == nil {
		if how == 1 || exclusive { // GUARDED / EXCLUSIVE
			return "", fs.ErrExist
		}
		st, err := os.Stat(abs)
		if err != nil {
			return "", err
		}
		if st.IsDir() {
			return "", errIsDirSentinel
		}
	} else {
		mode := os.FileMode(0644)
		if sa != nil && sa.mode != nil {
			mode = os.FileMode(*sa.mode & 0777)
			if mode == 0 {
				mode = 0644
			}
		}
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_RDWR, mode)
		if err != nil {
			return "", err
		}
		_ = f.Close()
		_ = chownPath(abs, s.cfg.UID, s.cfg.GID)
	}
	if sa != nil {
		_ = s.applySattr(abs, *sa)
	}
	// Ensure identity matches the export configuration where the platform allows it.
	_ = chownPath(abs, s.cfg.UID, s.cfg.GID)
	return child, nil
}

func (s *Server) nfsCreate(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, name, err := decodeDiropargs(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	how, err := d.u32()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	var sa *sattr3
	exclusive := false
	switch how {
	case 0, 1: // UNCHECKED, GUARDED
		v, err := decodeSattr(d)
		if err != nil {
			return nil, rpcGarbageArgs
		}
		sa = &v
	case 2: // EXCLUSIVE
		exclusive = true
		if _, err := d.fixed(8); err != nil {
			return nil, rpcGarbageArgs
		}
	default:
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	dirRel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	child, err := s.createFile(dirRel, name, sa, exclusive, how)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	e.bool(true) // post_op_fh3.handle_follows
	e.opaque(s.handleFor(child))
	encodePostAttr(e, s.attrOrNil(child))
	encodeWCC(e, nil, s.attrOrNil(dirRel))
	return e.b, rpcSuccess
}

func (s *Server) nfsMkdir(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, name, err := decodeDiropargs(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	sa, err := decodeSattr(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	dirRel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	if err := s.checkDir(dirRel); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	child, err := s.childRel(dirRel, name)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	abs, err := s.safeNew(child)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	mode := os.FileMode(0755)
	if sa.mode != nil {
		mode = os.FileMode(*sa.mode&0777) | 0700
	}
	if err := os.Mkdir(abs, mode); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	_ = chownPath(abs, s.cfg.UID, s.cfg.GID)
	e.u32(nfs3OK)
	e.bool(true) // post_op_fh3.handle_follows
	e.opaque(s.handleFor(child))
	encodePostAttr(e, s.attrOrNil(child))
	encodeWCC(e, nil, s.attrOrNil(dirRel))
	return e.b, rpcSuccess
}

func (s *Server) nfsRemove(args []byte, rmdir bool) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, name, err := decodeDiropargs(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	dirRel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	if err := s.checkDir(dirRel); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	child, err := s.childRel(dirRel, name)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	abs, err := s.safeExisting(child)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	st, err := os.Lstat(abs)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	if rmdir && !st.IsDir() {
		e.u32(nfs3NotDir)
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	if !rmdir && st.IsDir() {
		e.u32(nfs3IsDir)
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	if err := os.Remove(abs); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(dirRel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	encodeWCC(e, nil, s.attrOrNil(dirRel))
	return e.b, rpcSuccess
}

func (s *Server) nfsRename(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fromFH, fromName, err := decodeDiropargs(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	toFH, toName, err := decodeDiropargs(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	fromDir, ok := s.relOfHandle(fromFH)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	toDir, ok := s.relOfHandle(toFH)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	if err := s.checkDir(fromDir); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, nil)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	if err := s.checkDir(toDir); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, nil)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	oldRel, err := s.childRel(fromDir, fromName)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(fromDir))
		encodeWCC(e, nil, s.attrOrNil(toDir))
		return e.b, rpcSuccess
	}
	newRel, err := s.childRel(toDir, toName)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(fromDir))
		encodeWCC(e, nil, s.attrOrNil(toDir))
		return e.b, rpcSuccess
	}
	oldAbs, err := s.safeExisting(oldRel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(fromDir))
		encodeWCC(e, nil, s.attrOrNil(toDir))
		return e.b, rpcSuccess
	}
	newAbs, err := s.safeNew(newRel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(fromDir))
		encodeWCC(e, nil, s.attrOrNil(toDir))
		return e.b, rpcSuccess
	}
	if err := os.Rename(oldAbs, newAbs); err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, s.attrOrNil(fromDir))
		encodeWCC(e, nil, s.attrOrNil(toDir))
		return e.b, rpcSuccess
	}
	s.handles.renamed(oldRel, newRel)
	e.u32(nfs3OK)
	encodeWCC(e, nil, s.attrOrNil(fromDir))
	encodeWCC(e, nil, s.attrOrNil(toDir))
	return e.b, rpcSuccess
}

func (s *Server) nfsReaddir(args []byte, plus bool) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	cookie, err := d.u64()
	if err != nil {
		return nil, rpcGarbageArgs
	}
	if _, err := d.fixed(8); err != nil { // cookieverf
		return nil, rpcGarbageArgs
	}
	var count uint32
	if plus {
		if _, err := d.u32(); err != nil { // dircount
			return nil, rpcGarbageArgs
		}
		count, err = d.u32()
		if err != nil {
			return nil, rpcGarbageArgs
		}
	} else {
		count, err = d.u32()
		if err != nil {
			return nil, rpcGarbageArgs
		}
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	dirAbs, err := s.safeExisting(rel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	st, err := os.Stat(dirAbs)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	if !st.IsDir() {
		e.u32(nfs3NotDir)
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	ents, err := os.ReadDir(dirAbs)
	if err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	if cookie > uint64(len(ents)) {
		e.u32(nfs3BadCookie)
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	attr := s.attrOrNil(rel)
	e.u32(nfs3OK)
	encodePostAttr(e, attr)
	e.fixed(make([]byte, 8)) // cookieverf
	limit := int(count)
	if limit < 64 {
		limit = 64
	}
	if limit > 1<<20 {
		limit = 1 << 20
	}
	base := len(e.b)
	sent := 0
	eof := true
	for i := int(cookie); i < len(ents); i++ {
		ent := ents[i]
		child := rel
		if child != "" {
			child += "/"
		}
		child += ent.Name()
		ci, ierr := ent.Info()
		fileID := uint64(i + 1)
		var cattrs *fattr3
		if ierr == nil {
			ca := attrFromInfo(child, ci)
			if s.cfg.UID >= 0 {
				ca.UID = uint32(s.cfg.UID)
			}
			if s.cfg.GID >= 0 {
				ca.GID = uint32(s.cfg.GID)
			}
			cattrs = &ca
			fileID = ca.FileID
		}
		// Estimate encoded size before appending.
		est := 4 + 8 + 4 + len(ent.Name()) + 4 + 8
		if plus {
			est += 4 + 84 + 4 + 16
		}
		if sent > 0 && len(e.b)-base+est > limit {
			eof = false
			break
		}
		e.bool(true)
		e.u64(fileID)
		e.str(ent.Name())
		e.u64(uint64(i + 1))
		if plus {
			encodePostAttr(e, cattrs)
			eh := s.handleFor(child)
			e.bool(true) // post_op_fh3.handle_follows
			e.opaque(eh)
		}
		sent++
	}
	e.bool(false)
	e.bool(eof)
	return e.b, rpcSuccess
}

func (s *Server) nfsFsstat(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	if _, err := s.safeExisting(rel); err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	total, free, avail := diskSpace(s.rootAbs)
	e.u32(nfs3OK)
	encodePostAttr(e, s.attrOrNil(rel))
	e.u64(total)
	e.u64(free)
	e.u64(avail)
	e.u64(1 << 20)
	e.u64(1 << 20)
	e.u64(1 << 20)
	e.u32(0) // invarsec
	return e.b, rpcSuccess
}

func (s *Server) nfsFsinfo(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	if _, err := s.safeExisting(rel); err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	encodePostAttr(e, s.attrOrNil(rel))
	e.u32(1 << 20) // rtmax
	e.u32(1 << 20) // rtpref
	e.u32(1 << 20) // rtmult
	e.u32(1 << 20) // wtmax
	e.u32(1 << 20) // wtpref
	e.u32(1 << 20) // wtmult
	e.u32(4096)    // dtpref
	e.u64(1 << 62) // maxfilesize
	e.u32(0)       // time_delta.seconds
	e.u32(1)       // time_delta.nseconds
	e.u32(0x18)    // FSF3_HOMOGENEOUS | FSF3_CANSETTIME
	return e.b, rpcSuccess
}

func (s *Server) nfsPathconf(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodePostAttr(e, nil)
		return e.b, rpcSuccess
	}
	if _, err := s.safeExisting(rel); err != nil {
		e.u32(statusFromErr(err))
		encodePostAttr(e, s.attrOrNil(rel))
		return e.b, rpcSuccess
	}
	e.u32(nfs3OK)
	encodePostAttr(e, s.attrOrNil(rel))
	e.u32(1)   // linkmax
	e.u32(255) // name_max
	e.bool(true)
	e.bool(false)
	e.bool(false)
	e.bool(true)
	return e.b, rpcSuccess
}

func (s *Server) nfsCommit(args []byte) ([]byte, uint32) {
	d := &xdrDec{b: args}
	fh, err := decodeFH(d)
	if err != nil {
		return nil, rpcGarbageArgs
	}
	if _, err := d.u64(); err != nil {
		return nil, rpcGarbageArgs
	}
	if _, err := d.u32(); err != nil {
		return nil, rpcGarbageArgs
	}
	e := &xdrEnc{}
	rel, ok := s.relOfHandle(fh)
	if !ok {
		e.u32(10001)
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	abs, err := s.safeExisting(rel)
	if err != nil {
		e.u32(statusFromErr(err))
		encodeWCC(e, nil, nil)
		return e.b, rpcSuccess
	}
	if f, err := os.OpenFile(abs, os.O_RDWR, 0); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
	e.u32(nfs3OK)
	encodeWCC(e, nil, s.attrOrNil(rel))
	e.fixed(make([]byte, 8))
	return e.b, rpcSuccess
}

// -------- listeners --------

func readRecord(r io.Reader) ([]byte, error) {
	var out []byte
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return nil, err
		}
		n := binary.BigEndian.Uint32(hdr[:])
		last := n&0x80000000 != 0
		n &^= 0x80000000
		if n > 16<<20 {
			return nil, errors.New("rpc record too large")
		}
		buf := make([]byte, int(n))
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		out = append(out, buf...)
		if last {
			return out, nil
		}
	}
}

func writeRecord(w io.Writer, msg []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], 0x80000000|uint32(len(msg)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(msg)
	return err
}

func (s *Server) serveTCPConn(c net.Conn) {
	defer c.Close()
	for {
		msg, err := readRecord(c)
		if err != nil {
			return
		}
		rep := s.HandleRPC(msg)
		if rep == nil {
			continue
		}
		if err := writeRecord(c, rep); err != nil {
			return
		}
	}
}

func (s *Server) serveTCP(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go s.serveTCPConn(c)
	}
}

func (s *Server) serveUDPConn(c *net.UDPConn) {
	buf := make([]byte, 65535)
	for {
		n, addr, err := c.ReadFromUDP(buf)
		if err != nil {
			return
		}
		rep := s.HandleRPC(append([]byte(nil), buf[:n]...))
		if rep != nil && len(rep) <= 65507 {
			_, _ = c.WriteToUDP(rep, addr)
		}
	}
}

// ListenAndServe starts TCP+UDP for NFS/MOUNT on Config.Port and best-effort
// portmapper on Config.PortmapPort. It blocks until stop is closed or a fatal
// listener error occurs.
func (s *Server) ListenAndServe(stop <-chan struct{}) error {
	addr := net.JoinHostPort(s.cfg.Bind, fmt.Sprint(s.cfg.Port))
	tcpLn, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen tcp %s: %w", addr, err)
	}
	defer tcpLn.Close()
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return fmt.Errorf("resolve udp %s: %w", addr, err)
	}
	udpConn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return fmt.Errorf("listen udp %s: %w", addr, err)
	}
	defer udpConn.Close()

	var closers []io.Closer
	if s.cfg.PortmapPort > 0 && s.cfg.PortmapPort != s.cfg.Port {
		pmAddr := net.JoinHostPort(s.cfg.Bind, fmt.Sprint(s.cfg.PortmapPort))
		if pmTCP, e := net.Listen("tcp", pmAddr); e == nil {
			closers = append(closers, pmTCP)
			go s.serveTCP(pmTCP)
		} else if s.cfg.PortmapPort == 111 {
			fmt.Fprintf(os.Stderr, "eadk-nfsd: portmapper tcp %s not started: %v\n", pmAddr, e)
		}
		if pmUDP, e := net.ListenUDP("udp", mustUDPAddr(pmAddr)); e == nil {
			closers = append(closers, pmUDP)
			go s.serveUDPConn(pmUDP)
		}
	}
	defer func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}()

	go s.serveTCP(tcpLn)
	go s.serveUDPConn(udpConn)
	fmt.Fprintf(os.Stderr, "eadk-nfsd listening tcp/udp %s root=%s alias=%s uid=%d gid=%d\n",
		addr, s.rootAbs, s.cfg.Alias, s.cfg.UID, s.cfg.GID)
	<-stop
	return nil
}

func mustUDPAddr(addr string) *net.UDPAddr {
	a, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return &net.UDPAddr{}
	}
	return a
}
