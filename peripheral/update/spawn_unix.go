//go:build !windows

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// spawnUpdater 启动独立升级器：优先 systemd-run 脱离当前服务 cgroup，否则 setsid 脱离会话。
func spawnUpdater(path string, args []string, workDir string) error {
	_ = os.MkdirAll(filepath.Join(workDir, "work"), 0755)
	envWork := "SSH_BRIDGE_WORK_DIR=" + workDir
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		if srd, err := exec.LookPath("systemd-run"); err == nil {
			// 通过 /bin/sh 包装启动：部分 SELinux enforcing 主机禁止 PID1 直接 exec
			// /root、/tmp 等Label 下的文件；由 shell 域 exec 可避免 203/EXEC，同时保持参数原样传递。
			sargs := []string{"--collect", "--quiet", "--unit=ssh-bridge-updater", "--property=KillMode=process",
				"--setenv=" + envWork, "--setenv=SSH_BRIDGE_LOG_FILE=" + filepath.Join(workDir, "work", "updater.log")}
			// systemd-run 不继承 Manager 环境；显式透传 SSH_BRIDGE_*，保证重启后的新 Manager 仍能看到
			// 测试/部署覆盖项（如 SSH_BRIDGE_UPDATE_BASE）与其他桥接环境变量。
			for _, kv := range os.Environ() {
				if strings.HasPrefix(kv, "SSH_BRIDGE_") &&
					!strings.HasPrefix(kv, "SSH_BRIDGE_WORK_DIR=") &&
					!strings.HasPrefix(kv, "SSH_BRIDGE_LOG_FILE=") {
					sargs = append(sargs, "--setenv="+kv)
				}
			}
			sargs = append(sargs, "--", "/bin/sh", "-c", `exec "$0" "$@"`, path)
			sargs = append(sargs, args...)
			cmd := exec.Command(srd, sargs...)
			cmd.Env = append(os.Environ(), envWork)
			if out, err := cmd.CombinedOutput(); err == nil {
				return nil
			} else {
				_ = out
			}
		}
	}
	logf, err := os.OpenFile(filepath.Join(workDir, "work", "updater.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		logf = nil
	}
	cmd := exec.Command(path, args...)
	cmd.Env = append(os.Environ(), envWork, "SSH_BRIDGE_LOG_FILE="+filepath.Join(workDir, "work", "updater.log"))
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		if logf != nil {
			logf.Close()
		}
		return err
	}
	_ = cmd.Process.Release()
	if logf != nil {
		logf.Close()
	}
	return nil
}

func hostOSName() string { return runtime.GOOS }

func hostExeName(name string) string { return name }

// hostExecutableMode 对 Unix 更新包中的固定可执行文件强制 0755，避免 zip 丢失可执行位。
func hostExecutableMode(name string, mode os.FileMode) os.FileMode {
	switch name {
	case "ssh_bridge_manager", "ssh_bridge_updater", "eadk-tunnel":
		return 0755
	}
	return mode
}
