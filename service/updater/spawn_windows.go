//go:build windows

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func spawnUpdater(path string, args []string, workDir string) error {
	_ = os.MkdirAll(filepath.Join(workDir, "work"), 0755)
	logf, err := os.OpenFile(filepath.Join(workDir, "work", "updater.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		logf = nil
	}
	cmd := exec.Command(path, args...)
	cmd.Env = append(os.Environ(), "SSH_BRIDGE_WORK_DIR="+workDir, "SSH_BRIDGE_LOG_FILE="+filepath.Join(workDir, "work", "updater.log"))
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: 0x00000008 | 0x00000200 | 0x08000000, // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW
		HideWindow:    true,
	}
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
