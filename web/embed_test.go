package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// 对齐设计 §8.10 与主题清单：154 套独立主题 CSS、配置中心 13 个选项卡。
func TestEmbeddedThemeAndConfigTabBaseline(t *testing.T) {
	themes, err := fs.ReadDir(Static(), "themes")
	if err != nil {
		t.Fatalf("读取内嵌主题目录失败: %v", err)
	}
	css := 0
	for _, ent := range themes {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".css") {
			continue
		}
		css++
		b, err := fs.ReadFile(Static(), "themes/"+ent.Name())
		if err != nil || !strings.Contains(string(b), ":root") {
			t.Fatalf("主题 %s 缺少 :root 独立变量定义 (err=%v)", ent.Name(), err)
		}
	}
	if css != 154 {
		t.Fatalf("内嵌主题 CSS 应为 154 套，实际 %d", css)
	}

	js, err := fs.ReadFile(Static(), "pages_config_center.js")
	if err != nil {
		t.Fatalf("读取配置中心脚本失败: %v", err)
	}
	block := regexp.MustCompile(`(?s)var CONFIG_TABS = \[(.*?)\n  \];`).FindStringSubmatch(string(js))
	if block == nil {
		t.Fatal("未找到 CONFIG_TABS 定义")
	}
	tabs := regexp.MustCompile(`\{ id: "`).FindAllStringIndex(block[1], -1)
	if len(tabs) != 13 {
		t.Fatalf("配置中心选项卡应为 13 个，实际 %d", len(tabs))
	}
}
