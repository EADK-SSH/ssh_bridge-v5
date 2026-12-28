//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func platformWhitelist() []string { return whitelistLinux }

func platformManagerName() string { return "ssh_bridge_manager" }

func platformCopyPerm(dst string, srcMode os.FileMode) os.FileMode {
	if srcMode.Perm()&0111 != 0 || strings.HasPrefix(filepath.Base(dst), "ssh_bridge_") || strings.HasPrefix(filepath.Base(dst), "eadk-tunnel") {
		return 0755
	}
	return 0644
}

func platformChmod(path string, mode os.FileMode) { _ = os.Chmod(path, mode) }

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil || errors.Is(err, syscall.EPERM) {
		return true
	}
	return false
}

func startManager(mgr string, args []string, app, wd, unit string) error {
	if unit == "" {
		unit = os.Getenv("SSH_BRIDGE_RESTART_UNIT")
	}
	if unit != "" {
		cmd := exec.Command("systemctl", "start", unit)
		if out, err := cmd.CombinedOutput(); err != nil {
			return errors.New(err.Error() + ": " + string(out))
		}
		return nil
	}
	logPath := filepath.Join(wd, "work", "manager_restart.log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0755)
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		lf = nil
	}
	cmd := exec.Command(mgr, args...)
	cmd.Dir = app
	cmd.Env = os.Environ()
	cmd.Stdout = lf
	cmd.Stderr = lf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		if lf != nil {
			lf.Close()
		}
		return err
	}
	_ = cmd.Process.Release()
	if lf != nil {
		lf.Close()
	}
	return nil
}
