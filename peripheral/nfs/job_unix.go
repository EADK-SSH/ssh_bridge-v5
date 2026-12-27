//go:build !windows

package nfs

import "os/exec"

func attachChildJob(_ *exec.Cmd) uintptr { return 0 }

func closeChildJob(_ uintptr) {}
