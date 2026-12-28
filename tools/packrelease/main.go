// packrelease 把构建好的二进制目录与预置板卡 CLI 文件打成发布 zip（设计文档 §12.1）。
//
// 用法：
//
//	go run ./tools/packrelease -dir <staging> -platform windows|linux -arch x64 -version <YYYYMMDD-HHMMSS> -out <zip>
package main

import (
	"archive/zip"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	httpapi "ssh-bridge-v5/api/http"
)

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "packrelease: "+format+"\n", a...)
	os.Exit(1)
}

func addFile(zw *zip.Writer, name string, r io.Reader, mode os.FileMode) error {
	h := &zip.FileHeader{Name: filepath.ToSlash(name), Method: zip.Deflate, Modified: time.Now().UTC()}
	h.SetMode(mode)
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

func main() {
	dir := flag.String("dir", "", "staging directory containing built binaries")
	platform := flag.String("platform", "", "windows or linux")
	arch := flag.String("arch", "x64", "release arch label (x64/arm64)")
	version := flag.String("version", "", "build version YYYYMMDD-HHMMSS")
	out := flag.String("out", "", "output zip path")
	flag.Parse()

	if *dir == "" || *platform == "" || *version == "" || *out == "" {
		fail("-dir, -platform, -version and -out are required")
	}
	if *platform != "windows" && *platform != "linux" {
		fail("unsupported platform %q (want windows or linux)", *platform)
	}
	ext := ""
	if *platform == "windows" {
		ext = ".exe"
	}
	required := []string{"ssh_bridge_manager" + ext, "ssh_bridge_updater" + ext, "eadk-tunnel" + ext, "eadk-nfsd" + ext}
	if *platform == "windows" {
		required = append(required, "ssh_bridge_desktop.exe")
	}
	for _, n := range required {
		st, err := os.Stat(filepath.Join(*dir, n))
		if err != nil || st.IsDir() || st.Size() == 0 {
			fail("missing required binary %s in %s", n, *dir)
		}
	}

	var rels []string
	if err := filepath.Walk(*dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(*dir, p)
		if err != nil {
			return err
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		fail("walk staging: %v", err)
	}
	sort.Strings(rels)

	md, py := httpapi.BoardCLIAssets()
	assets := map[string]string{
		"share/tools/eadk_board.md": md,
		"share/tools/eadk_board.py": py,
	}
	for name := range assets {
		found := false
		for _, r := range rels {
			if r == name {
				found = true
				break
			}
		}
		if !found {
			rels = append(rels, name)
		}
	}
	sort.Strings(rels)

	tmp := *out + ".tmp"
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fail("mkdir out: %v", err)
	}
	f, err := os.Create(tmp)
	if err != nil {
		fail("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for _, rel := range rels {
		var r io.ReadCloser
		var mode os.FileMode = 0o644
		if content, ok := assets[rel]; ok {
			r = io.NopCloser(strings.NewReader(content))
		} else {
			fp := filepath.Join(*dir, filepath.FromSlash(rel))
			fh, err := os.Open(fp)
			if err != nil {
				zw.Close()
				f.Close()
				os.Remove(tmp)
				fail("open %s: %v", fp, err)
			}
			r = fh
			if !strings.HasSuffix(rel, ".md") && !strings.HasSuffix(rel, ".txt") {
				mode = 0o755
			}
		}
		if err := addFile(zw, rel, r, mode); err != nil {
			r.Close()
			zw.Close()
			f.Close()
			os.Remove(tmp)
			fail("write %s: %v", rel, err)
		}
		r.Close()
	}
	if err := zw.Close(); err != nil {
		f.Close()
		os.Remove(tmp)
		fail("close zip: %v", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		fail("close file: %v", err)
	}
	if err := os.Rename(tmp, *out); err != nil {
		os.Remove(tmp)
		fail("rename zip: %v", err)
	}
	fmt.Printf("[pack] %s (%s-%s-%s, %d files)\n", *out, "ssh_bridge_manager", *platform, *arch, len(rels))
	for _, rel := range rels {
		fmt.Println("  " + rel)
	}
	fmt.Println("[pack] version", *version)
}
