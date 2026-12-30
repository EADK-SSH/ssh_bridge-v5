package web

import (
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type rgbColor struct {
	r, g, b, a float64
}

func parseThemeColor(raw string) (rgbColor, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return rgbColor{}, false
	}
	if strings.Contains(s, "gradient") {
		re := regexp.MustCompile(`#[0-9a-fA-F]{3,6}\b|rgba?\([^)]+\)`)
		ms := re.FindAllString(s, -1)
		if len(ms) == 0 {
			return rgbColor{}, false
		}
		var sum rgbColor
		for _, m := range ms {
			c, ok := parseThemeColor(m)
			if !ok {
				return rgbColor{}, false
			}
			sum.r += c.r
			sum.g += c.g
			sum.b += c.b
			sum.a += 1
		}
		n := float64(len(ms))
		return rgbColor{sum.r / n, sum.g / n, sum.b / n, sum.a / n}, true
	}
	if strings.HasPrefix(s, "#") {
		h := strings.TrimPrefix(s, "#")
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if len(h) != 6 {
			return rgbColor{}, false
		}
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return rgbColor{}, false
		}
		return rgbColor{
			r: float64((v>>16)&0xff) / 255,
			g: float64((v>>8)&0xff) / 255,
			b: float64(v&0xff) / 255,
			a: 1,
		}, true
	}
	if strings.HasPrefix(s, "rgb") {
		re := regexp.MustCompile(`rgba?\(([^)]+)\)`)
		m := re.FindStringSubmatch(s)
		if m == nil {
			return rgbColor{}, false
		}
		parts := strings.Split(m[1], ",")
		if len(parts) != 3 && len(parts) != 4 {
			return rgbColor{}, false
		}
		vals := [4]float64{0, 0, 0, 1}
		for i := 0; i < len(parts); i++ {
			p := strings.TrimSpace(parts[i])
			if strings.HasSuffix(p, "%") {
				v, err := strconv.ParseFloat(strings.TrimSuffix(p, "%"), 64)
				if err != nil {
					return rgbColor{}, false
				}
				if i < 3 {
					vals[i] = v / 100
				} else {
					vals[i] = v / 100
				}
			} else {
				v, err := strconv.ParseFloat(p, 64)
				if err != nil {
					return rgbColor{}, false
				}
				if i < 3 {
					vals[i] = v / 255
				} else {
					vals[i] = v
				}
			}
		}
		return rgbColor{vals[0], vals[1], vals[2], vals[3]}, true
	}
	return rgbColor{}, false
}

func compositeOver(fg, bg rgbColor) rgbColor {
	a := fg.a
	if a < 0 {
		a = 0
	}
	if a > 1 {
		a = 1
	}
	return rgbColor{
		r: fg.r*a + bg.r*(1-a),
		g: fg.g*a + bg.g*(1-a),
		b: fg.b*a + bg.b*(1-a),
		a: 1,
	}
}

func relativeLuminance(c rgbColor) float64 {
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.r) + 0.7152*lin(c.g) + 0.0722*lin(c.b)
}

func contrastRatio(a, b rgbColor) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func minContrast(c rgbColor, surfaces []rgbColor) float64 {
	min := math.MaxFloat64
	for _, s := range surfaces {
		fg := c
		if fg.a < 1 {
			fg = compositeOver(fg, s)
		} else {
			fg.a = 1
		}
		if v := contrastRatio(fg, s); v < min {
			min = v
		}
	}
	return min
}

// 主题可读性回归：任何主题都必须保证正文、次级文字、强调色、状态色、
// 危险按钮、终端文字、下拉弹层以及 color-scheme 与明暗表面一致。
func TestAllThemesReadableContrast(t *testing.T) {
	themes, err := fs.ReadDir(Static(), "themes")
	if err != nil {
		t.Fatalf("读取内嵌主题目录失败: %v", err)
	}
	varRe := regexp.MustCompile(`--([a-zA-Z0-9-]+)\s*:\s*([^;]+);`)
	schemeRe := regexp.MustCompile(`color-scheme\s*:\s*([a-zA-Z-]+)\s*;`)
	solidHexRe := regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	required := []string{
		"bg", "bg-panel", "bg-side", "bg-hover", "bg-term", "fg", "fg-dim",
		"border", "accent", "accent-fg", "term-fg", "input-bg", "menu-bg",
		"ok", "warn", "err", "err-fg",
	}
	checked := 0
	for _, ent := range themes {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".css") {
			continue
		}
		checked++
		name := ent.Name()
		b, err := fs.ReadFile(Static(), "themes/"+name)
		if err != nil {
			t.Fatalf("读取主题 %s 失败: %v", name, err)
		}
		text := string(b)
		vars := map[string]string{}
		for _, m := range varRe.FindAllStringSubmatch(text, -1) {
			vars[m[1]] = strings.TrimSpace(m[2])
		}
		for _, k := range required {
			if strings.TrimSpace(vars[k]) == "" {
				t.Fatalf("主题 %s 缺少变量 --%s", name, k)
			}
		}
		if !solidHexRe.MatchString(vars["menu-bg"]) {
			t.Fatalf("主题 %s 的 --menu-bg 必须为实色 #rrggbb，实际 %q", name, vars["menu-bg"])
		}
		sm := schemeRe.FindStringSubmatch(text)
		if sm == nil {
			t.Fatalf("主题 %s 缺少 color-scheme", name)
		}
		get := func(k string) rgbColor {
			c, ok := parseThemeColor(vars[k])
			if !ok {
				t.Fatalf("主题 %s 变量 --%s 颜色无法解析: %q", name, k, vars[k])
			}
			return c
		}
		bg := get("bg")
		panel0 := get("bg-panel")
		side0 := get("bg-side")
		hov0 := get("bg-hover")
		inp0 := get("input-bg")
		panel := compositeOver(panel0, bg)
		side := compositeOver(side0, bg)
		inpP := compositeOver(inp0, panel)
		inpB := compositeOver(inp0, bg)
		hovP := compositeOver(hov0, panel)
		hovS := compositeOver(hov0, side)
		all := []rgbColor{bg, panel, side, inpP, inpB, hovP, hovS}
		textSurfaces := []rgbColor{panel, side, inpP, inpB, hovP, hovS}

		check := func(label string, c rgbColor, surfaces []rgbColor, min float64) {
			if got := minContrast(c, surfaces); got+0.005 < min {
				t.Errorf("主题 %s 的 %s 最低对比度 %.2f 低于 %.2f", name, label, got, min)
			}
		}
		check("正文 --fg", get("fg"), all, 4.5)
		check("次级文字 --fg-dim", get("fg-dim"), all, 4.5)
		check("强调色 --accent", get("accent"), textSurfaces, 4.5)
		check("成功色 --ok", get("ok"), textSurfaces, 4.5)
		check("警告色 --warn", get("warn"), textSurfaces, 4.5)
		check("错误色 --err", get("err"), textSurfaces, 4.5)
		check("主按钮文字 --accent-fg/--accent", get("accent-fg"), []rgbColor{get("accent")}, 4.5)
		check("危险按钮文字 --err-fg/--err", get("err-fg"), []rgbColor{get("err")}, 4.5)
		check("终端文字 --term-fg/--bg-term", get("term-fg"), []rgbColor{compositeOver(get("bg-term"), panel)}, 4.5)
		check("下拉弹层文字 --fg/--menu-bg", get("fg"), []rgbColor{get("menu-bg")}, 4.5)

		wantScheme := "light"
		if relativeLuminance(panel) <= relativeLuminance(get("fg")) {
			wantScheme = "dark"
		}
		if sm[1] != wantScheme {
			t.Errorf("主题 %s 的 color-scheme=%s，但面板/文字明暗关系要求 %s", name, sm[1], wantScheme)
		}
	}
	if checked != 156 {
		t.Fatalf("应检查 156 套主题，实际 %d", checked)
	}
}

func TestAppCSSCriticalThemeRules(t *testing.T) {
	b, err := fs.ReadFile(Static(), "app.css")
	if err != nil {
		t.Fatalf("读取 app.css 失败: %v", err)
	}
	css := string(b)
	for _, want := range []string{
		"select option,select optgroup{background-color:var(--menu-bg,var(--input-bg));color:var(--fg)}",
		"select option:checked{background-color:var(--accent);color:var(--accent-fg)}",
		".btn.danger:hover{background:var(--err);color:var(--err-fg)}",
		".cfg-tab-btn.active{background:var(--accent);color:var(--accent-fg);border-color:var(--accent);font-weight:650}",
		"background:var(--bg-term);color:var(--term-fg)",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css 缺少关键主题可读性规则: %s", want)
		}
	}
}
