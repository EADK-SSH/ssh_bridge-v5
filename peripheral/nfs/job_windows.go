//go:build windows

package nfs

import (
	"os/exec"
	"syscall"
	"unsafe"
)

var (
	modKernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = modKernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = modKernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = modKernel32.NewProc("AssignProcessToJobObject")
)

const (
	jobObjectExtendedLimitInformationClass = 9
	jobObjectLimitKillOnJobClose           = 0x00002000
	processSetQuota                        = 0x0100
	processTerminate                       = 0x0001
	processQueryInformation                = 0x0400
)

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// attachChildJob 把子进程放入 KILL_ON_JOB_CLOSE 的 Job Object，
// 保证 Manager 被强杀/崩溃时（无法执行 Close）eadk-nfsd 也不会残留占用端口。
// 返回 Job 句柄，生命周期由调用方随子进程管理；失败时返回 0（退化为普通子进程）。
func attachChildJob(cmd *exec.Cmd) uintptr {
	if cmd.Process == nil {
		return 0
	}
	job, _, _ := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return 0
	}
	var info jobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r1, _, _ := procSetInformationJobObject.Call(
		job,
		uintptr(jobObjectExtendedLimitInformationClass),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r1 == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return 0
	}
	h, err := syscall.OpenProcess(processSetQuota|processTerminate|processQueryInformation, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return 0
	}
	defer syscall.CloseHandle(h)
	r1, _, _ = procAssignProcessToJobObject.Call(job, uintptr(h))
	if r1 == 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
		return 0
	}
	return job
}

func closeChildJob(job uintptr) {
	if job != 0 {
		_ = syscall.CloseHandle(syscall.Handle(job))
	}
}
