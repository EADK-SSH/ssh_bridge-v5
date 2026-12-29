package share

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

//go:embed assets/tools/* assets/skills/*
var bundleAssets embed.FS

// BundleFile 是一项随包分发的预置文件。
type BundleFile struct {
	Rel  string // 相对 share 根，如 tools/eadk_board.py、skills/xxx.md
	Data []byte
}

// BundleFiles 返回按相对路径排序的内嵌预置文件副本。
func BundleFiles() []BundleFile {
	var out []BundleFile
	_ = fs.WalkDir(bundleAssets, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, e := bundleAssets.ReadFile(p)
		if e != nil {
			return nil
		}
		out = append(out, BundleFile{Rel: p[len("assets/"):], Data: b})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out
}

// BundleRead 读取一项内嵌预置文件（rel 为相对 share 根的路径）。
func BundleRead(rel string) ([]byte, bool) {
	b, err := bundleAssets.ReadFile("assets/" + filepath.ToSlash(rel))
	if err != nil {
		return nil, false
	}
	return b, true
}

// SeedBundle 在 shareRoot 下补齐缺失的预置文件，绝不覆盖已有文件。返回新写入的相对路径。
func SeedBundle(shareRoot string) []string {
	if shareRoot == "" {
		return nil
	}
	var wrote []string
	for _, f := range BundleFiles() {
		dst := filepath.Join(shareRoot, filepath.FromSlash(f.Rel))
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			continue
		}
		if err := os.WriteFile(dst, f.Data, 0o644); err != nil {
			continue
		}
		wrote = append(wrote, f.Rel)
	}
	return wrote
}
