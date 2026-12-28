// ssh_bridge_updater 独立自升级执行器：
//
//	--wait-pid <Manager PID> --from <staging> --app <安装目录>
//
// 等待旧 Manager 退出后按白名单覆盖文件（缺失跳过、单文件失败记录并继续），最后重启 Manager。
// 永不覆盖 config.json/ui_settings.json/logs/share/skills 等用户文件；不做 .old 备份与回滚。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var whitelistWindows = []string{
	"ssh_bridge_manager.exe",
	"ssh_bridge_desktop.exe",
	"windows_manager.exe",
	"eadk-tunnel.exe",
	"ssh_bridge_updater.exe",
	"WebView2Loader.dll",
	"Microsoft.Web.WebView2.Core.dll",
	"Microsoft.Web.WebView2.WinForms.dll",
	"Microsoft.Web.WebView2.Wpf.dll",
}

var whitelistLinux = []string{
	"ssh_bridge_manager",
	"ssh_bridge_updater",
	"eadk-tunnel",
}

// 永不覆盖清单（白名单机制下仅用于明确拒绝与自检，不参与复制）。
var protectedNames = map[string]bool{
	"config.json": true, "config.json.bak": true, "ui_settings.json": true,
	"logs": true, "share": true, "skills": true, "work": true,
	"run.sh": true,
}

var logFile *os.File

func logf(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05 ") + fmt.Sprintf(format, args...) + "\n"
	fmt.Fprint(os.Stderr, line)
	if logFile != nil {
		_, _ = logFile.WriteString(line)
	}
}

func workDir() string {
	if d := strings.TrimSpace(os.Getenv("SSH_BRIDGE_WORK_DIR")); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return "."
}

func main() {
	var waitPID int
	var from, app, restartUnit string
	flag.IntVar(&waitPID, "wait-pid", 0, "Manager PID to wait for")
	flag.StringVar(&from, "from", "", "staging directory")
	flag.StringVar(&app, "app", "", "install directory")
	flag.StringVar(&restartUnit, "unit", "", "optional systemd unit to restart (Linux)")
	flag.Parse()
	if strings.TrimSpace(from) == "" || strings.TrimSpace(app) == "" {
		fmt.Fprintln(os.Stderr, "usage: ssh_bridge_updater --wait-pid <pid> --from <staging> --app <install-dir>")
		os.Exit(2)
	}
	from, _ = filepath.Abs(from)
	app, _ = filepath.Abs(app)
	wd := workDir()
	lf := strings.TrimSpace(os.Getenv("SSH_BRIDGE_LOG_FILE"))
	if lf == "" {
		_ = os.MkdirAll(filepath.Join(wd, "work"), 0755)
		lf = filepath.Join(wd, "work", "updater.log")
	}
	if f, err := os.OpenFile(lf, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
		logFile = f
		defer f.Close()
	}
	logf("updater start pid=%d wait_pid=%d from=%s app=%s", os.Getpid(), waitPID, from, app)

	// 1. 等待旧 Manager 退出（最多 60 秒）
	if waitPID > 0 {
		deadline := time.Now().Add(60 * time.Second)
		for processAlive(waitPID) {
			if !time.Now().Before(deadline) {
				logf("wait-pid timeout: %d still alive", waitPID)
				os.Exit(1)
			}
			time.Sleep(100 * time.Millisecond)
		}
		logf("old manager exited: pid=%d", waitPID)
	}
	time.Sleep(150 * time.Millisecond)

	// 2. 白名单覆盖
	wl := whitelistLinux
	if runtime.GOOS == "windows" {
		wl = whitelistWindows
	}
	copied := 0
	for _, name := range wl {
		if protectedNames[name] {
			continue
		}
		src := filepath.Join(from, name)
		dst := filepath.Join(app, name)
		st, err := os.Stat(src)
		if err != nil || st.IsDir() {
			continue // 缺失跳过
		}
		if err := copyAtomic(src, dst, st.Mode()); err != nil {
			logf("failed %s: %v", name, err)
			continue
		}
		logf("updated %s", name)
		copied++
	}
	logf("whitelist copy done: %d files", copied)

	// 3. 重启 Manager
	mgrName := "ssh_bridge_manager"
	if runtime.GOOS == "windows" {
		mgrName += ".exe"
	}
	mgr := filepath.Join(app, mgrName)
	if st, err := os.Stat(mgr); err != nil || st.IsDir() {
		logf("restart failed: %s not found", mgr)
		os.Exit(1)
	}
	args := []string{}
	if b, err := os.ReadFile(filepath.Join(wd, "work", "manager_args.json")); err == nil {
		_ = json.Unmarshal(b, &args)
	}
	if len(args) == 0 {
		if wd != "" {
			args = []string{"--work-dir", wd}
		}
	}
	if err := startManager(mgr, args, app, wd, restartUnit); err != nil {
		logf("restart failed: %v", err)
		os.Exit(1)
	}
	logf("restarted %s (args=%v)", mgr, args)
	os.Exit(0)
}

func copyAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".upd-new"
	perm := os.FileMode(0644)
	if runtime.GOOS != "windows" && (mode.Perm()&0111 != 0 || strings.HasPrefix(filepath.Base(dst), "ssh_bridge_") || strings.HasPrefix(filepath.Base(dst), "eadk-tunnel")) {
		perm = 0755
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmp, perm)
	}
	if err := os.Rename(tmp, dst); err != nil {
		// Windows 上覆盖正在运行的 updater 自身会失败：记录并保留旧文件
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
