//go:build windows

package nfs

import "os"

func hostFileExecutable(os.FileInfo) bool { return true }
func hostServerBinaryNames() []string {
	return []string{"eadk-nfsd.exe", "eadk-nfsd", "WinNFSd.exe"}
}
func hostServerBinaryName() string { return "eadk-nfsd.exe" }
func hostStatusNote() string {
	return "Windows 忽略 uid/gid（由内嵌 eadk-nfsd 用户态导出服务处理）"
}
