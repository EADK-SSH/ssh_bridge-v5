//go:build !windows

package nfs

import "os"

func hostFileExecutable(st os.FileInfo) bool { return st.Mode()&0o111 != 0 }
func hostServerBinaryNames() []string        { return []string{"eadk-nfsd"} }
func hostServerBinaryName() string           { return "eadk-nfsd" }
func hostStatusNote() string                 { return "" }
