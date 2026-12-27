// Package share 实现共享根目录的路径安全校验、文件 CRUD 与分片/流式传输。
package share

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	BlksizeDefault       = 512
	BlksizeMax           = 65464
	MaxBytesDefaultBlock = BlksizeDefault * 65535 // 33,553,920
	LimitHint            = "TFTP 单文件上限为 blksize×65535（默认 blksize=512 时 33,553,920 字节）；更大文件请分片或改用 NFS/Share"
)

var ErrInvalidPath = errors.New("invalid path")

// FS 表示一个共享根目录。所有路径参数为根内相对路径。
type FS struct {
	WorkDir        string
	Root           string // 配置原始值（相对工作目录或绝对路径）
	AllowWrite     bool
	CreateBoardDir bool
	Boards         []string
	absRoot        string
	realRoot       string
}

// New 创建并确保共享根存在。
func New(workDir, root string, allowWrite, createBoardDirs bool, boards []string) (*FS, error) {
	f := &FS{WorkDir: workDir, Root: root, AllowWrite: allowWrite, CreateBoardDir: createBoardDirs, Boards: boards}
	if err := f.init(); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *FS) init() error {
	if strings.TrimSpace(f.Root) == "" || strings.ContainsRune(f.Root, 0) {
		return ErrInvalidPath
	}
	root := f.Root
	if !filepath.IsAbs(root) {
		root = filepath.Join(f.WorkDir, root)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return ErrInvalidPath
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		real = abs
	}
	f.absRoot = filepath.Clean(abs)
	f.realRoot = filepath.Clean(real)
	return nil
}

// AbsRoot 返回根目录的绝对路径。
func (f *FS) AbsRoot() string { return f.absRoot }

// EffectiveRoot 返回生效根（符号链接解析后的真实路径）。
func (f *FS) EffectiveRoot() string { return f.realRoot }

// Normalize 规范化根内相对路径；拒绝空串、绝对路径、..、.、NUL 与超长路径。
// encodedTraversal 识别多重 URL 编码的穿越/分隔符（如 %2e%2e%2f、%252e%252e）。
// HTTP 层已解码一次，这里最多再解两轮，防止双重编码绕过。
func encodedTraversal(rel string) bool {
	cur := rel
	for i := 0; i < 2; i++ {
		un, err := url.PathUnescape(cur)
		if err != nil || un == cur {
			break
		}
		if strings.ContainsAny(un, "/\\\x00") || un == "." || un == ".." {
			return true
		}
		cur = un
	}
	return false
}

// windowsBadSegment 判断单个路径段是否触发 Windows 保留设备名、ADS/非法字符、
// 尾点/尾空格等 Win32 路径归一化绕过。由 Normalize / SafeUploadName 在 Windows 平台调用。
func windowsBadSegment(seg string) bool {
	if seg == "" || strings.ContainsAny(seg, ":<>\"|?*") {
		return true
	}
	for _, r := range seg {
		if r < 0x20 {
			return true
		}
	}
	if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
		return true
	}
	base := seg
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	up := strings.ToUpper(strings.TrimRight(base, " "))
	if up == "CON" || up == "PRN" || up == "AUX" || up == "NUL" {
		return true
	}
	if len(up) == 4 && (strings.HasPrefix(up, "COM") || strings.HasPrefix(up, "LPT")) && up[3] >= '1' && up[3] <= '9' {
		return true
	}
	return false
}

func Normalize(rel string) (string, error) {
	if rel == "" || len(rel) > 4096 || strings.ContainsRune(rel, 0) || encodedTraversal(rel) {
		return "", ErrInvalidPath
	}
	s := strings.ReplaceAll(rel, "\\", "/")
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") {
		return "", ErrInvalidPath
	}
	if len(s) >= 2 && s[1] == ':' {
		return "", ErrInvalidPath
	}
	parts := strings.Split(s, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrInvalidPath
		}
		if runtime.GOOS == "windows" && windowsBadSegment(seg) {
			return "", ErrInvalidPath
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return "", ErrInvalidPath
	}
	return strings.Join(out, "/"), nil
}

// within 判断 p 是否位于 root 内（含 root 本身）。
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Resolve 把根内相对路径解析为绝对路径并做符号链接逃逸校验；
// allowRoot=true 时允许空串表示根目录。
func (f *FS) Resolve(rel string, allowRoot bool) (string, error) {
	if rel == "" {
		if !allowRoot {
			return "", ErrInvalidPath
		}
		return f.absRoot, nil
	}
	norm, err := Normalize(rel)
	if err != nil {
		return "", err
	}
	full := filepath.Join(f.absRoot, filepath.FromSlash(norm))
	if !within(f.absRoot, full) {
		return "", ErrInvalidPath
	}
	// 从最深存在的路径向上找，校验真实路径仍在根内（防符号链接逃逸）
	cur := full
	for {
		if _, err := os.Lstat(cur); err == nil {
			real, e := filepath.EvalSymlinks(cur)
			if e != nil {
				return "", ErrInvalidPath
			}
			if !within(f.realRoot, real) {
				return "", ErrInvalidPath
			}
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
		if !within(f.absRoot, cur) {
			return "", ErrInvalidPath
		}
	}
	return full, nil
}

// EnsureBoardDirs 在 create_board_dirs=true 时为已配置通道创建同名子目录。
func (f *FS) EnsureBoardDirs() {
	if !f.CreateBoardDir {
		return
	}
	for _, b := range f.Boards {
		if b == "" {
			continue
		}
		if n, err := Normalize(b); err == nil {
			_ = os.MkdirAll(filepath.Join(f.absRoot, filepath.FromSlash(n)), 0o755)
		}
	}
}

// Entry 描述目录项。
type Entry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	IsSymlink bool   `json:"is_symlink,omitempty"`
	Size      int64  `json:"size"`
	Mtime     string `json:"mtime"`
}

// List 列出目录（rel 为空表示根）。符号链接仍列出但不跟随。
func (f *FS) List(rel string) ([]Entry, error) {
	f.EnsureBoardDirs()
	dir, err := f.Resolve(rel, true)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("not a directory")
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	base := ""
	if rel != "" {
		base, _ = Normalize(rel)
	}
	out := make([]Entry, 0, len(ents))
	for _, de := range ents {
		info, e := de.Info()
		if e != nil {
			continue
		}
		relp := de.Name()
		if base != "" {
			relp = base + "/" + de.Name()
		}
		out = append(out, Entry{
			Name:      de.Name(),
			Path:      relp,
			IsDir:     de.IsDir(),
			IsSymlink: de.Type()&os.ModeSymlink != 0,
			Size:      info.Size(),
			Mtime:     info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Mkdir 创建目录（允许递归）。
func (f *FS) Mkdir(rel string) (string, error) {
	if !f.AllowWrite {
		return "", errors.New("write not allowed")
	}
	p, err := f.Resolve(rel, false)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		return "", err
	}
	n, _ := Normalize(rel)
	return n, nil
}

// MD5File 计算文件 md5 与大小。
func (f *FS) MD5File(rel string) (string, int64, error) {
	p, err := f.Resolve(rel, false)
	if err != nil {
		return "", 0, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", 0, err
	}
	if st.IsDir() {
		return "", 0, errors.New("is a directory")
	}
	fd, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer fd.Close()
	h := md5.New()
	n, err := io.Copy(h, fd)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// MD5Path 返回已解析好的绝对路径的 md5。
func MD5Path(p string) (string, error) {
	fd, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer fd.Close()
	h := md5.New()
	if _, err := io.Copy(h, fd); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// WriteChunk 以 offset 语义写入分片（offset=0 截断重写，offset>0 定位写）。
func (f *FS) WriteChunk(rel string, offset int64, body io.Reader, maxBytes int64) (chunk int64, size int64, fullPath string, err error) {
	if !f.AllowWrite {
		return 0, 0, "", errors.New("write not allowed")
	}
	p, err := f.Resolve(rel, false)
	if err != nil {
		return 0, 0, "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return 0, 0, "", err
	}
	if st, e := os.Stat(p); e == nil && st.IsDir() {
		return 0, 0, "", errors.New("is a directory")
	}
	flags := os.O_CREATE | os.O_WRONLY
	if offset == 0 {
		flags |= os.O_TRUNC
	}
	fd, err := os.OpenFile(p, flags, 0o644)
	if err != nil {
		return 0, 0, "", err
	}
	defer fd.Close()
	if offset > 0 {
		if _, err := fd.Seek(offset, io.SeekStart); err != nil {
			return 0, 0, "", err
		}
	}
	if maxBytes > 0 && offset > maxBytes {
		return 0, 0, "", errors.New("file too large")
	}
	var r io.Reader = body
	if maxBytes > 0 {
		r = io.LimitReader(body, maxBytes-offset+1)
	}
	n, err := io.Copy(fd, r)
	if err != nil {
		return 0, 0, "", err
	}
	if maxBytes > 0 && offset+n > maxBytes {
		_ = fd.Truncate(offset)
		return 0, 0, "", errors.New("file too large")
	}
	st, e := fd.Stat()
	if e != nil {
		return n, 0, "", nil
	}
	return n, st.Size(), p, nil
}

// Delete 删除文件或空目录。
func (f *FS) Delete(rel string) error {
	if !f.AllowWrite {
		return errors.New("write not allowed")
	}
	p, err := f.Resolve(rel, false)
	if err != nil {
		return err
	}
	st, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if st.IsDir() {
		ents, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		if len(ents) > 0 {
			return errors.New("directory not empty")
		}
	}
	return os.Remove(p)
}

// Rename 重命名（from/to 均须在根内）。
func (f *FS) Rename(from, to string) error {
	if !f.AllowWrite {
		return errors.New("write not allowed")
	}
	src, err := f.Resolve(from, false)
	if err != nil {
		return err
	}
	dst, err := f.Resolve(to, false)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(src); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

// RelPath 返回绝对路径在根内的相对斜杠路径。
func (f *FS) RelPath(abs string) (string, error) {
	rel, err := filepath.Rel(f.absRoot, abs)
	if err != nil || !within(f.absRoot, abs) {
		return "", ErrInvalidPath
	}
	return filepath.ToSlash(rel), nil
}

// SafeUploadName 净化上传文件名：只取基名并拒绝路径片段。
func SafeUploadName(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) || encodedTraversal(name) {
		return "", ErrInvalidPath
	}
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if base == "." || base == ".." || base == "/" || base == "" || base != name {
		// 允许去掉 Windows 客户端可能带的路径前缀？设计允许“拒绝或净化到目录内”，这里统一拒绝路径片段。
		if base == "" || base == "." || base == ".." || strings.ContainsAny(name, "/\\") {
			return "", ErrInvalidPath
		}
	}
	if strings.ContainsAny(base, "/\\") {
		return "", ErrInvalidPath
	}
	if runtime.GOOS == "windows" && windowsBadSegment(base) {
		return "", ErrInvalidPath
	}
	return base, nil
}
