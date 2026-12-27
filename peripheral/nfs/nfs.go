// Package nfs 管理用户态 NFS 导出子进程（Linux 优先 eadk-nfsd，Windows 优先 WinNFSd.exe）。
package nfs

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Config 为 NFS 配置。
type Config struct {
	Enable      bool
	Root        string
	ExportAlias string
	UID         int
	GID         int
}

// Manager 管理 NFS 服务进程。
type Manager struct {
	mu         sync.Mutex
	cfg        Config
	workDir    string
	exeDir     string
	hostIP     string
	rootAbs    string
	running    bool
	error      string
	clients    []any
	cmd        *exec.Cmd
	job        uintptr
	restarts   int
	stopCh     chan struct{}
	generation uint64
}

// New 创建 Manager。
func New(workDir, exeDir string) *Manager {
	return &Manager{workDir: workDir, exeDir: exeDir, clients: []any{}}
}

func (m *Manager) findBinary() string {
	// 显式 EADK_NFSD 覆盖为权威路径：仅当该路径存在可用时使用，不再静默回退默认目录，
	// 便于部署/测试时强制验证“缺失服务程序”的可读错误。
	if v := strings.TrimSpace(os.Getenv("EADK_NFSD")); v != "" {
		if st, err := os.Stat(v); err == nil && !st.IsDir() {
			if runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
				return ""
			}
			return v
		}
		return ""
	}
	candidates := []string{}
	names := []string{"eadk-nfsd"}
	if runtime.GOOS == "windows" {
		names = []string{"eadk-nfsd.exe", "eadk-nfsd", "WinNFSd.exe"}
	}
	for _, d := range []string{m.exeDir, m.workDir} {
		if d == "" {
			continue
		}
		for _, n := range names {
			candidates = append(candidates, filepath.Join(d, n))
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			if runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
				continue
			}
			return c
		}
	}
	return ""
}

func nfsPort() string {
	if v := strings.TrimSpace(os.Getenv("EADK_NFSD_PORT")); v != "" {
		return v
	}
	return "2049"
}

func nfsBind() string {
	if v := strings.TrimSpace(os.Getenv("EADK_NFSD_BIND")); v != "" {
		return v
	}
	return "0.0.0.0"
}

func nfsArgs(bin, rootAbs string, cfg Config) []string {
	base := strings.ToLower(filepath.Base(bin))
	if base == "winnfsd.exe" {
		return []string{rootAbs, cfg.ExportAlias}
	}
	return []string{
		"-root", rootAbs,
		"-alias", cfg.ExportAlias,
		"-uid", fmt.Sprint(cfg.UID),
		"-gid", fmt.Sprint(cfg.GID),
		"-port", nfsPort(),
		"-bind", nfsBind(),
	}
}

func resolveRoot(workDir, root string) string {
	if root == "" {
		root = "share"
	}
	if !filepath.IsAbs(root) {
		root = filepath.Join(workDir, root)
	}
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

// Apply 应用配置；启动失败只写入 status.error，不阻塞 Manager 其他服务。
func (m *Manager) Apply(cfg Config, hostIP string) {
	m.mu.Lock()
	m.generation++
	gen := m.generation
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
	}
	closeChildJob(m.job)
	m.job = 0
	if m.stopCh != nil {
		close(m.stopCh)
		m.stopCh = nil
	}
	m.cmd = nil
	m.running = false
	m.error = ""
	m.restarts = 0
	m.cfg = cfg
	m.hostIP = hostIP
	m.clients = []any{}
	if cfg.ExportAlias == "" {
		cfg.ExportAlias = "/share"
		m.cfg = cfg
	}
	rootAbs := resolveRoot(m.workDir, cfg.Root)
	m.rootAbs = rootAbs
	if !cfg.Enable {
		m.mu.Unlock()
		return
	}
	if st, err := os.Stat(rootAbs); err != nil || !st.IsDir() {
		m.error = fmt.Sprintf("nfs root directory not found: %s", rootAbs)
		m.mu.Unlock()
		return
	}
	bin := m.findBinary()
	if bin == "" {
		name := "eadk-nfsd"
		if runtime.GOOS == "windows" {
			name = "eadk-nfsd.exe"
		}
		m.error = fmt.Sprintf("nfs server binary not found: %s", name)
		m.mu.Unlock()
		return
	}
	args := nfsArgs(bin, rootAbs, cfg)
	cmd := exec.Command(bin, args...)
	cmd.Dir = m.workDir
	logbuf := &capWriter{}
	cmd.Stdout = logbuf
	cmd.Stderr = logbuf
	if err := cmd.Start(); err != nil {
		m.error = fmt.Sprintf("nfs start failed: %v", err)
		m.mu.Unlock()
		return
	}
	m.cmd = cmd
	m.job = attachChildJob(cmd)
	m.running = true
	stopCh := make(chan struct{})
	m.stopCh = stopCh
	m.mu.Unlock()
	go m.watch(cmd, gen, stopCh, logbuf)
}

type capWriter struct {
	mu sync.Mutex
	b  strings.Builder
}

func (w *capWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.b.Len() < 4096 {
		w.b.Write(p)
	}
	w.mu.Unlock()
	return len(p), nil
}

func (w *capWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.TrimSpace(w.b.String())
}

func (m *Manager) watch(cmd *exec.Cmd, gen uint64, stopCh chan struct{}, logbuf *capWriter) {
	err := cmd.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.generation != gen {
		return
	}
	select {
	case <-stopCh:
		return
	default:
	}
	m.running = false
	m.cmd = nil
	msg := logbuf.String()
	if msg == "" {
		msg = fmt.Sprintf("nfs process exited: %v", err)
	}
	if m.restarts < 3 {
		m.restarts++
		m.error = fmt.Sprintf("%s (restart %d/3)", msg, m.restarts)
		cfg := m.cfg
		rootAbs := m.rootAbs
		bin := m.findBinary()
		if bin != "" {
			args := nfsArgs(bin, rootAbs, cfg)
			nc := exec.CommandContext(context.Background(), bin, args...)
			nc.Dir = m.workDir
			lb := &capWriter{}
			nc.Stdout = lb
			nc.Stderr = lb
			if e := nc.Start(); e == nil {
				closeChildJob(m.job)
				m.job = attachChildJob(nc)
				m.cmd = nc
				m.running = true
				// 继续下一次等待；旧 stopCh 属于已经退出的旧进程，直接替换避免重复关闭
				ch := make(chan struct{})
				m.stopCh = ch
				ng := m.generation
				go m.watch(nc, ng, ch, lb)
			} else {
				m.error = fmt.Sprintf("nfs restart failed: %v", e)
			}
		}
	} else {
		m.error = msg
	}
}

// Status 返回 /nfs/status 字段。
func (m *Manager) Status() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	export := ""
	host := m.hostIP
	if host == "" {
		host = "127.0.0.1"
	}
	if m.cfg.ExportAlias != "" {
		export = host + ":" + m.cfg.ExportAlias
	}
	note := ""
	if runtime.GOOS == "windows" {
		note = "Windows 忽略 uid/gid（由内嵌 eadk-nfsd 用户态导出服务处理）"
	}
	return map[string]any{
		"enable":   m.cfg.Enable,
		"running":  m.running,
		"export":   export,
		"root":     m.rootAbs,
		"alias":    m.cfg.ExportAlias,
		"clients":  m.clients,
		"uid":      m.cfg.UID,
		"gid":      m.cfg.GID,
		"error":    m.error,
		"note":     note,
		"restarts": m.restarts,
	}
}

// Close 停止子进程。
func (m *Manager) Close() {
	m.mu.Lock()
	m.generation++
	if m.stopCh != nil {
		close(m.stopCh)
		m.stopCh = nil
	}
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
	}
	closeChildJob(m.job)
	m.job = 0
	m.cmd = nil
	m.running = false
	m.mu.Unlock()
	time.Sleep(10 * time.Millisecond)
}
