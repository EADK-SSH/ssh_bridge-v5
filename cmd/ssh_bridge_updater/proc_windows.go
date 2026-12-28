//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func platformWhitelist() []string { return whitelistWindows }

func platformManagerName() string { return "ssh_bridge_manager.exe" }

func platformCopyPerm(string, os.FileMode) os.FileMode { return 0644 }

func platformChmod(string, os.FileMode) {}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

func startManager(mgr string, args []string, app, wd, unit string) error {
	_ = unit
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
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: 0x00000008 | 0x00000200 | 0x08000000,
		HideWindow:    true,
	}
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
