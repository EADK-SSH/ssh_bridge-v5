// checkdeps 静态校验仓库内部包依赖是否落在设计文档 §3.9 允许范围内。
// 用法：在仓库根目录运行 `go run ./tools/checkdeps`。
package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type pkg struct {
	ImportPath string
	Imports    []string
}

const module = "ssh-bridge-v5/"

func allowed(imp string) map[string]bool {
	m := map[string]bool{}
	add := func(p ...string) {
		for _, x := range p {
			m[x] = true
		}
	}
	switch {
	case imp == "ssh-bridge-v5/core/bridge":
		add("core/log", "core/cmdq", "core/keys", "platform/common")
	case imp == "ssh-bridge-v5/core/inbound":
		add("core/bridge", "core/log", "core/lock")
	case imp == "ssh-bridge-v5/service/job":
		add("core/bridge")
	case imp == "ssh-bridge-v5/service/wait":
		add("core/log", "core/bridge", "service/job")
	case imp == "ssh-bridge-v5/service/device":
		add("core/bridge", "core/keys", "core/cmdq", "service/job", "platform/common")
	case imp == "ssh-bridge-v5/service/events":
		add("core/lock", "core/bridge")
	case imp == "ssh-bridge-v5/service/stats":
		add("core/bridge", "platform/common")
	case strings.HasPrefix(imp, "ssh-bridge-v5/api/http"):
		m["peripheral"] = true
		for _, c := range []string{"core", "service", "peripheral"} {
			for _, d := range externalTree[c] {
				m[c+"/"+d] = true
			}
		}
		add("platform/common", "api/schema", "api/help")
	case imp == "ssh-bridge-v5/api/help":
		add("api/schema", "core/version")
	case strings.HasPrefix(imp, "ssh-bridge-v5/peripheral/"):
		add("core/bridge", "core/version", "service/job", "platform/common")
		if imp == "ssh-bridge-v5/peripheral/tftp" {
			add("peripheral/share")
		}
	case strings.HasPrefix(imp, "ssh-bridge-v5/peripheral"):
		add("core/bridge", "core/version", "service/job", "platform/common")
		for _, d := range externalTree["peripheral"] {
			if imp == "ssh-bridge-v5/peripheral" || strings.HasPrefix(imp, "ssh-bridge-v5/peripheral/"+d) {
				m["peripheral/"+d] = true
			}
		}
	case imp == "ssh-bridge-v5/web":
		add("api/http")
	case imp == "ssh-bridge-v5/desktop" || strings.HasPrefix(imp, "ssh-bridge-v5/desktop/"):
		add("api/http")
	case strings.HasPrefix(imp, "ssh-bridge-v5/platform/"):
		add("platform/common")
	}
	return m
}

var externalTree = map[string][]string{
	"core":       {"bridge", "log", "cmdq", "inbound", "lock", "keys", "version"},
	"service":    {"job", "wait", "device", "events", "stats"},
	"peripheral": {"tftp", "nfs", "share", "tcp_forward", "tunnel", "discovery", "xfer", "update"},
}

var goosBranch = regexp.MustCompile(`\bruntime\.GOOS\b`)

// checkPlatformIsolation 校验设计文档 §3.7：core/service/api/web 不出现平台构建标签；
// core/service/api/peripheral/cmd/web 的共享 .go 文件不得写 runtime.GOOS 分支（只能放 *_windows.go/*_unix.go）。
func checkPlatformIsolation() int {
	bad := 0
	for _, root := range []string{"core", "service", "api", "peripheral", "cmd", "web"} {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			rel := filepath.ToSlash(path)
			head := string(b)
			if i := strings.IndexByte(head, '\n'); i >= 0 {
				head = head[:i]
			}
			hasBuildTag := strings.HasPrefix(head, "//go:build ")
			sharedLayer := strings.HasPrefix(rel, "core/") || strings.HasPrefix(rel, "service/") || strings.HasPrefix(rel, "api/") || strings.HasPrefix(rel, "web/")
			if sharedLayer && hasBuildTag {
				fmt.Printf("platform violation: %s uses build tags in shared layer\n", rel)
				bad++
				return nil
			}
			if !hasBuildTag && goosBranch.Match(b) {
				fmt.Printf("platform violation: %s uses runtime.GOOS in shared file\n", rel)
				bad++
			}
			return nil
		})
	}
	return bad
}

func main() {
	cmd := exec.Command("go", "list", "-json", "./...")
	out, err := cmd.Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go list failed:", err)
		os.Exit(2)
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	bad := 0
	for dec.More() {
		var p pkg
		if err := dec.Decode(&p); err != nil {
			fmt.Fprintln(os.Stderr, "decode:", err)
			os.Exit(2)
		}
		if !strings.HasPrefix(p.ImportPath, module) {
			continue
		}
		if strings.HasPrefix(p.ImportPath, module+"cmd/") || strings.HasPrefix(p.ImportPath, module+"tools/") || p.ImportPath == module+"web" {
			continue
		}
		if p.ImportPath == module+"platform/windows" || p.ImportPath == module+"platform/linux" || p.ImportPath == module+"platform/macos" {
			continue
		}
		for _, im := range p.Imports {
			if !strings.HasPrefix(im, module) || strings.HasPrefix(im, module+"cmd/") || strings.HasPrefix(im, module+"tools/") {
				continue
			}
			rel := strings.TrimPrefix(im, module)
			if allowed(p.ImportPath)[rel] {
				continue
			}
			fmt.Printf("violation: %s imports %s\n", strings.TrimPrefix(p.ImportPath, module), rel)
			bad++
		}
	}
	bad += checkPlatformIsolation()
	if bad > 0 {
		fmt.Printf("%d dependency/platform violation(s)\n", bad)
		os.Exit(1)
	}
	fmt.Println("deps OK: internal imports and platform isolation match design §3.9/§3.7")
}
