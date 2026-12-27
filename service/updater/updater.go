// Package updater 实现 Manager 侧自升级状态机：查版 → 下载 → 解压 → 启动独立 updater → 重启后收口。
// 状态持久化到 <workdir>/work/updater_status.json；敏感信息（token/密码）不进入状态与日志。
package updater

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"ssh-bridge-v5/core/version"
)

// 阶段常量（设计文档 §11.7）。
const (
	PhaseIdle            = "idle"
	PhaseChecking        = "checking"
	PhaseLatest          = "latest"
	PhaseDownload        = "download"
	PhaseExtract         = "extract"
	PhaseStartingUpdater = "starting_updater"
	PhaseRestarting      = "restarting"
	PhaseDone            = "done"
	PhaseError           = "error"
)

// Status 是 /system/update/status 的公开状态。
type Status struct {
	Phase   string `json:"phase"`
	Percent int    `json:"percent"`
	Message string `json:"message"`
	Log     string `json:"log"`
	Version string `json:"version"`
	Latest  string `json:"latest"`
	Error   string `json:"error"`
	Notes   string `json:"notes,omitempty"`
}

// persisted 是落盘结构，额外保存收口所需的 from/target。
type persisted struct {
	Status
	From   string `json:"from,omitempty"`
	Target string `json:"target,omitempty"`
}

// Options 构造升级服务。
type Options struct {
	WorkDir     string
	ExeDir      string
	RequestExit func()
	// BaseURL 覆盖更新源（默认读版本发布站点；环境变量 SSH_BRIDGE_UPDATE_BASE 也会覆盖）。
	BaseURL string
	Client  *http.Client
}

// Service 管理一次升级任务与持久化状态。
type Service struct {
	opts Options
	mu   sync.Mutex
	st   persisted
	logb []string
	busy bool
}

func New(opts Options) *Service {
	if opts.WorkDir == "" {
		opts.WorkDir = "."
	}
	if opts.ExeDir == "" {
		if exe, err := os.Executable(); err == nil {
			opts.ExeDir = filepath.Dir(exe)
		}
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: 60 * time.Second}
	}
	s := &Service{opts: opts}
	s.st = persisted{Status: Status{Phase: PhaseIdle, Percent: 0, Version: version.Version}}
	return s
}

// Init 在进程真正启动时调用：记录启动参数并读取持久化状态完成重启收口。
// 单元测试直接 New 时不产生任何文件副作用。
func (s *Service) Init() {
	s.saveArgs()
	s.load()
}

func (s *Service) statusPath() string {
	return filepath.Join(s.opts.WorkDir, "work", "updater_status.json")
}

func (s *Service) saveDir() string {
	return filepath.Join(s.opts.WorkDir, "work", "updater")
}

func (s *Service) saveArgs() {
	dir := filepath.Join(s.opts.WorkDir, "work")
	_ = os.MkdirAll(dir, 0755)
	b, err := json.Marshal(os.Args[1:])
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "manager_args.json"), b, 0644)
}

// load 读取持久化状态并收口上次未完成的升级。
func (s *Service) load() {
	s.saveArgs()
	s.st = persisted{Status: Status{Phase: PhaseIdle, Percent: 0, Message: "", Version: version.Version}}
	b, err := os.ReadFile(s.statusPath())
	if err != nil {
		return
	}
	var p persisted
	if json.Unmarshal(b, &p) != nil || p.Phase == "" {
		return
	}
	p.Version = version.Version
	s.logb = splitLog(p.Log)
	switch p.Phase {
	case PhaseStartingUpdater, PhaseRestarting:
		from := p.From
		target := p.Target
		if target == "" {
			target = p.Latest
		}
		if target != "" && version.Version != from && (version.Version == target || version.Version != from) {
			p.Phase = PhaseDone
			p.Percent = 100
			p.Error = ""
			p.Message = "升级完成：当前版本 " + version.Version + "（目标 " + target + "）"
			s.appendLog("restart detected, version changed " + from + " -> " + version.Version)
		} else {
			p.Phase = PhaseError
			p.Error = "upgrade did not take effect"
			p.Message = "upgrade did not take effect"
			s.appendLog("upgrade did not take effect: current " + version.Version + " target " + target)
		}
	case PhaseDone, PhaseLatest, PhaseError:
		// 保留
	default:
		// checking/download/extract 中途被打断
		p.Phase = PhaseError
		p.Error = "upgrade interrupted"
		p.Message = "upgrade interrupted"
		s.appendLog("upgrade interrupted in phase, marked error")
	}
	s.st = p
	s.st.Version = version.Version
	s.st.Log = s.logString()
	if p.Phase == PhaseDone || p.Phase == PhaseError {
		name := p.Target
		if name == "" {
			name = p.Latest
		}
		if validVersion(name) {
			_ = os.RemoveAll(filepath.Join(s.saveDir(), "staging-"+name))
		}
	}
	s.persistLocked()
}

// validVersion 校验更新版本号：仅允许字母数字与 ._-，禁止路径分隔、.. 与超长值，
// 既防止拼 staging 目录时路径穿越，也拒绝明显非法的远端版本号。
func validVersion(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 64 || strings.Contains(v, "..") || strings.HasPrefix(v, ".") {
		return false
	}
	for _, r := range v {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func splitLog(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func (s *Service) appendLog(line string) {
	line = fmt.Sprintf("%s %s", time.Now().Format("15:04:05"), line)
	s.logb = append(s.logb, line)
	// 最多保留最近 200 行 / 64KiB
	if len(s.logb) > 200 {
		s.logb = s.logb[len(s.logb)-200:]
	}
	for len(strings.Join(s.logb, "\n")) > 64*1024 && len(s.logb) > 1 {
		s.logb = s.logb[1:]
	}
}

func (s *Service) logString() string {
	return strings.Join(s.logb, "\n")
}

func (s *Service) persistLocked() {
	s.st.Version = version.Version
	s.st.Log = s.logString()
	_ = os.MkdirAll(filepath.Dir(s.statusPath()), 0755)
	b, _ := json.MarshalIndent(s.st, "", "  ")
	_ = os.WriteFile(s.statusPath(), b, 0644)
}

// Status 返回当前公开状态快照。
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st.Status
	st.Version = version.Version
	st.Log = s.logString()
	return st
}

func (s *Service) setLocked(phase string, percent int, msg string) {
	if percent < s.st.Percent {
		percent = s.st.Percent // percent 单调递增
	}
	s.st.Phase = phase
	s.st.Percent = percent
	s.st.Message = msg
	if phase == PhaseError {
		s.st.Error = msg
	} else if phase != PhaseError {
		s.st.Error = ""
	}
	if msg != "" {
		s.appendLog("[" + phase + "] " + msg)
	}
	s.persistLocked()
}

// Start 发起一次升级（异步）；正在执行时返回错误 update in progress。
func (s *Service) Start(force bool, channel string) (Status, error) {
	s.mu.Lock()
	if s.busy || s.st.Phase == PhaseChecking || s.st.Phase == PhaseDownload || s.st.Phase == PhaseExtract || s.st.Phase == PhaseStartingUpdater || s.st.Phase == PhaseRestarting {
		st := s.st.Status
		s.mu.Unlock()
		return st, errors.New("update in progress")
	}
	s.busy = true
	s.saveArgs()
	s.st = persisted{Status: Status{Phase: PhaseChecking, Percent: 0, Message: "检查更新…", Version: version.Version}, From: version.Version}
	s.logb = nil
	s.appendLog("start update check force=" + fmt.Sprint(force) + " channel=" + channel)
	s.persistLocked()
	st := s.st.Status
	s.mu.Unlock()
	go s.run(force, channel)
	return st, nil
}

func normArch(a string) string {
	switch a {
	case "amd64":
		return "x64"
	case "386":
		return "x86"
	case "arm64":
		return "arm64"
	}
	return a
}

func (s *Service) baseURL(channel string) string {
	base := strings.TrimSpace(s.opts.BaseURL)
	if base == "" {
		base = strings.TrimSpace(os.Getenv("SSH_BRIDGE_UPDATE_BASE"))
	}
	if base == "" {
		base = version.Releases
	}
	base = strings.TrimRight(base, "/")
	if c := strings.Trim(strings.TrimSpace(channel), "/"); c != "" {
		base += "/" + c
	}
	return base
}

func versionLess(a, b string) bool {
	if a == b {
		return false
	}
	if a == "dev-unknown" {
		return b != "dev-unknown"
	}
	if b == "dev-unknown" {
		return false
	}
	return a < b
}

type manifest struct {
	Version      string `json:"version"`
	BuildUTC     string `json:"build_utc"`
	ExpireUTC    string `json:"expire_utc"`
	MinSupported string `json:"min_supported"`
	Notes        string `json:"notes"`
	Assets       []struct {
		Platform string `json:"platform"`
		Arch     string `json:"arch"`
		File     string `json:"file"`
		URL      string `json:"url"`
	} `json:"assets"`
}

func (s *Service) fetchText(url string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ssh-bridge-v5/"+version.Version)
	resp, err := s.opts.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func (s *Service) run(force bool, channel string) {
	finish := func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}
	defer finish()
	var cleanupStaging string
	fail := func(msg string) {
		if cleanupStaging != "" {
			_ = os.RemoveAll(cleanupStaging)
			cleanupStaging = ""
		}
		s.mu.Lock()
		s.setLocked(PhaseError, s.st.Percent, msg)
		s.mu.Unlock()
	}

	base := s.baseURL(channel)
	// 1. 检查版本：UPDATE.json，失败回退 VERSION.txt
	var mf manifest
	var latest string
	updateErr := error(nil)
	ub, err := s.fetchText(base + "/UPDATE.json")
	if err == nil {
		if jerr := json.Unmarshal(ub, &mf); jerr != nil {
			updateErr = fmt.Errorf("invalid UPDATE.json: %v", jerr)
		} else if strings.TrimSpace(mf.Version) == "" {
			updateErr = errors.New("UPDATE.json version empty")
		} else {
			latest = strings.TrimSpace(mf.Version)
		}
	} else {
		updateErr = err
	}
	if latest == "" {
		if vb, verr := s.fetchText(base + "/VERSION.txt"); verr == nil {
			v := strings.TrimSpace(string(vb))
			if i := strings.IndexAny(v, "\r\n"); i >= 0 {
				v = strings.TrimSpace(v[:i])
			}
			if v != "" {
				latest = v
				mf = manifest{Version: v}
				s.mu.Lock()
				s.appendLog("UPDATE.json unavailable, fallback VERSION.txt")
				s.mu.Unlock()
				updateErr = nil
			} else {
				updateErr = errors.New("VERSION.txt empty")
			}
		} else if updateErr == nil {
			updateErr = verr
		}
	}
	if latest == "" {
		msg := "检查更新失败"
		if updateErr != nil {
			msg += "：" + updateErr.Error()
		}
		fail(msg)
		return
	}
	if !validVersion(latest) {
		fail("更新版本号非法：" + latest)
		return
	}
	s.mu.Lock()
	s.st.Latest = latest
	s.st.Notes = mf.Notes
	s.setLocked(PhaseChecking, 5, "已检查线上版本 "+latest+"（当前 "+version.Version+"）")
	s.mu.Unlock()

	// 最低支持版本
	if mf.MinSupported != "" && versionLess(version.Version, mf.MinSupported) {
		fail("当前版本 " + version.Version + " 低于最低支持版本 " + mf.MinSupported + "，请手动下载完整安装包")
		return
	}
	// 版本比较
	if !force && (latest == version.Version || versionLess(latest, version.Version)) {
		s.mu.Lock()
		s.st.Latest = latest
		s.setLocked(PhaseLatest, 100, fmt.Sprintf("当前已是最新：当前版本 %s，线上版本 %s", version.Version, latest))
		s.mu.Unlock()
		return
	}
	// 公告/notes
	notesLog := ""
	if strings.TrimSpace(mf.Notes) != "" {
		notesLog = "更新说明：" + strings.ReplaceAll(strings.TrimSpace(mf.Notes), "\n", " ")
	}

	// 2. 解析 asset
	plat := runtime.GOOS
	arch := normArch(runtime.GOARCH)
	file := ""
	assetURL := ""
	for _, a := range mf.Assets {
		if strings.EqualFold(a.Platform, plat) && (strings.EqualFold(a.Arch, arch) || strings.EqualFold(a.Arch, runtime.GOARCH)) {
			file = strings.TrimSpace(a.File)
			assetURL = strings.TrimSpace(a.URL)
			break
		}
	}
	if file == "" {
		file = fmt.Sprintf("ssh_bridge_manager-%s-%s-%s.zip", plat, arch, latest)
	}
	if filepath.Base(file) != file || strings.ContainsAny(file, `/\`) {
		fail("更新包文件名非法")
		return
	}
	dlURL := assetURL
	if dlURL == "" {
		dlURL = base + "/v" + latest + "/" + file
	}

	// 3. 下载到 staging
	stagingBase := filepath.Join(s.saveDir(), "staging-"+latest)
	cleanupStaging = stagingBase
	_ = os.RemoveAll(stagingBase)
	if err := os.MkdirAll(stagingBase, 0755); err != nil {
		fail("无法创建 staging 目录: " + err.Error())
		return
	}
	zipPath := filepath.Join(stagingBase, file)
	s.mu.Lock()
	if notesLog != "" {
		s.appendLog(notesLog)
	}
	s.setLocked(PhaseDownload, 10, "开始下载 "+file)
	s.mu.Unlock()
	req, err := http.NewRequest("GET", dlURL, nil)
	if err != nil {
		fail("下载失败: " + err.Error())
		return
	}
	req.Header.Set("User-Agent", "ssh-bridge-v5/"+version.Version)
	resp, err := s.opts.Client.Do(req)
	if err != nil {
		fail("下载失败: " + err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fail(fmt.Sprintf("下载失败: http %d", resp.StatusCode))
		return
	}
	out, err := os.Create(zipPath)
	if err != nil {
		fail("下载失败: " + err.Error())
		return
	}
	const maxPkg = 512 << 20
	total := resp.ContentLength
	var written int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxPkg {
				out.Close()
				fail("更新包过大")
				return
			}
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				fail("下载写入失败: " + werr.Error())
				return
			}
			if total > 0 {
				pct := 10 + int(float64(written)*50/float64(total))
				if pct > 60 {
					pct = 60
				}
				s.mu.Lock()
				if pct > s.st.Percent {
					s.st.Percent = pct
					s.st.Message = fmt.Sprintf("下载中 %d/%d 字节", written, total)
					s.persistLocked()
				}
				s.mu.Unlock()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			fail("下载失败: " + rerr.Error())
			return
		}
	}
	if err := out.Close(); err != nil {
		fail("下载失败: " + err.Error())
		return
	}
	s.mu.Lock()
	s.setLocked(PhaseDownload, 60, fmt.Sprintf("下载完成 %d 字节", written))
	s.mu.Unlock()

	// 4. 解压
	s.mu.Lock()
	s.setLocked(PhaseExtract, 65, "解压更新包…")
	s.mu.Unlock()
	extractDir := filepath.Join(stagingBase, "extract")
	if err := os.MkdirAll(extractDir, 0755); err != nil {
		fail("解压失败: " + err.Error())
		return
	}
	root, err := extractZip(zipPath, extractDir, func(done, all int) {
		pct := 65
		if all > 0 {
			pct = 65 + int(float64(done)*20/float64(all))
		}
		if pct > 85 {
			pct = 85
		}
		s.mu.Lock()
		if pct > s.st.Percent {
			s.st.Percent = pct
			s.st.Message = fmt.Sprintf("解压中 %d/%d", done, all)
			s.persistLocked()
		}
		s.mu.Unlock()
	})
	if err != nil {
		fail("解压失败: " + err.Error())
		return
	}
	staging := findStagingRoot(root)
	mgrName := "ssh_bridge_manager"
	updName := "ssh_bridge_updater"
	if runtime.GOOS == "windows" {
		mgrName += ".exe"
		updName += ".exe"
	}
	if _, err := os.Stat(filepath.Join(staging, mgrName)); err != nil {
		fail("更新包缺少 " + mgrName)
		return
	}
	s.mu.Lock()
	s.st.Phase = PhaseExtract
	s.st.Percent = 85
	s.st.Message = "解压完成"
	s.st.Target = latest
	s.appendLog("extracted to staging, files ready")
	s.persistLocked()
	s.mu.Unlock()

	// 5. 启动 updater
	updaterPath := filepath.Join(staging, updName)
	if st, err := os.Stat(updaterPath); err != nil || st.IsDir() {
		updaterPath = filepath.Join(s.opts.ExeDir, updName)
	}
	if st, err := os.Stat(updaterPath); err != nil || st.IsDir() {
		fail("缺少 " + updName + "（安装目录 " + s.opts.ExeDir + "）")
		return
	}
	s.mu.Lock()
	s.setLocked(PhaseStartingUpdater, 90, "启动升级进程…")
	s.mu.Unlock()
	pid := os.Getpid()
	args := []string{"--wait-pid", fmt.Sprint(pid), "--from", staging, "--app", s.opts.ExeDir}
	if err := spawnUpdater(updaterPath, args, s.opts.WorkDir); err != nil {
		fail("无法启动 updater: " + err.Error())
		return
	}
	s.mu.Lock()
	s.setLocked(PhaseRestarting, 95, "升级进程已启动，即将重启服务")
	s.mu.Unlock()
	cleanupStaging = "" // 已交接给独立 updater，由新 Manager 收口后清理 staging
	if s.opts.RequestExit != nil {
		go func() {
			time.Sleep(400 * time.Millisecond)
			s.opts.RequestExit()
		}()
	}
}

// findStagingRoot：若压缩包只有一个顶层目录且其中包含管理器，则下钻到该目录。
func findStagingRoot(root string) string {
	mgr := "ssh_bridge_manager"
	if runtime.GOOS == "windows" {
		mgr += ".exe"
	}
	if _, err := os.Stat(filepath.Join(root, mgr)); err == nil {
		return root
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return root
	}
	dirs := 0
	only := ""
	for _, e := range ents {
		if e.IsDir() {
			dirs++
			only = e.Name()
		}
	}
	if dirs == 1 {
		sub := filepath.Join(root, only)
		if _, err := os.Stat(filepath.Join(sub, mgr)); err == nil {
			return sub
		}
	}
	return root
}

func extractZip(zipPath, dest string, progress func(done, all int)) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	if len(zr.File) > 4000 {
		return "", errors.New("zip contains too many entries")
	}
	all := len(zr.File)
	var totalUncompressed uint64
	const maxUncompressed = 1 << 30
	for i, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		name = strings.TrimPrefix(name, "./")
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(name))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("illegal zip path: %s", f.Name)
		}
		target := filepath.Join(dest, clean)
		rel, err := filepath.Rel(dest, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("illegal zip path: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0755)
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink not allowed in update package: %s", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			rc.Close()
			return "", err
		}
		mode := os.FileMode(0644)
		if f.Mode().Perm()&0111 != 0 {
			mode = 0755
		}
		// Windows 上打的 zip 可能没有保留 Unix 可执行位；Linux 更新包中的固定可执行文件强制 0755。
		if runtime.GOOS != "windows" {
			switch filepath.Base(clean) {
			case "ssh_bridge_manager", "ssh_bridge_updater", "eadk-tunnel":
				mode = 0755
			}
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			rc.Close()
			return "", err
		}
		_, cerr := io.Copy(out, io.LimitReader(rc, maxUncompressed-int64(totalUncompressed)+1))
		if cerr == nil {
			st, _ := out.Stat()
			if st != nil {
				totalUncompressed += uint64(st.Size())
			}
		}
		oerr := out.Close()
		rc.Close()
		if cerr != nil {
			return "", cerr
		}
		if oerr != nil {
			return "", oerr
		}
		if totalUncompressed > maxUncompressed {
			return "", errors.New("update package expands too large")
		}
		if progress != nil {
			progress(i+1, all)
		}
	}
	return dest, nil
}

// Result 描述一次升级任务结果（主要供测试/日志使用）。
type Result struct {
	Phase string
	Err   error
}

var _ = exec.Command

// ErrInProgress 表示已有升级任务执行中。
var ErrInProgress = errors.New("update in progress")
