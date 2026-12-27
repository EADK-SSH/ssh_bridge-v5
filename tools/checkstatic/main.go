// checkstatic 校验 Linux ELF 产物是否为「零动态依赖」的纯静态单文件。
//
// 这是「零系统依赖、复制到任何地方独立运行」红线的构建期硬检查：
// 只要存在 DT_NEEDED（依赖任何 .so，包括 glibc）或 PT_INTERP（动态链接器）即判失败。
//
// 用法: go run ./tools/checkstatic output/linux/ssh_bridge_manager [更多文件...]
// 退出码: 0=全部通过; 1=存在动态依赖; 2=参数或读取错误。
package main

import (
	"debug/elf"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "用法: checkstatic <elf文件>...")
		os.Exit(2)
	}
	failed := false
	for _, path := range os.Args[1:] {
		if !checkOne(path) {
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

func checkOne(path string) bool {
	f, err := elf.Open(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR %s: 无法作为 ELF 打开: %v\n", path, err)
		os.Exit(2)
	}
	defer f.Close()

	needed, _ := f.DynString(elf.DT_NEEDED)
	hasInterp := false
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			hasInterp = true
			break
		}
	}
	if len(needed) > 0 || hasInterp {
		fmt.Printf("FAIL %s: NEEDED=%v PT_INTERP=%v（违反零动态依赖红线）\n", path, needed, hasInterp)
		return false
	}
	fmt.Printf("PASS %s: 纯静态 ELF（无 NEEDED、无 PT_INTERP，架构=%v）\n", path, f.Machine)
	return true
}
