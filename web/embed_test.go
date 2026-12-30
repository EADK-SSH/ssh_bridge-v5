package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// 对齐设计 §8.10 与主题清单：156 套独立主题 CSS、配置中心 13 个选项卡与 3 个功能模块分组。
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
	if css != 156 {
		t.Fatalf("内嵌主题 CSS 应为 156 套，实际 %d", css)
	}

	js, err := fs.ReadFile(Static(), "pages_config_center.js")
	if err != nil {
		t.Fatalf("读取配置中心脚本失败: %v", err)
	}
	jsText := string(js)
	block := regexp.MustCompile(`(?s)var CONFIG_TABS = \[(.*?)\n  \];`).FindStringSubmatch(jsText)
	if block == nil {
		t.Fatal("未找到 CONFIG_TABS 定义")
	}
	tabMatches := regexp.MustCompile(`\{ id: "([^"]+)"`).FindAllStringSubmatch(block[1], -1)
	if len(tabMatches) != 13 {
		t.Fatalf("配置中心选项卡应为 13 个，实际 %d", len(tabMatches))
	}
	defined := map[string]bool{}
	for _, m := range tabMatches {
		defined[m[1]] = true
	}

	groupBlock := regexp.MustCompile(`(?s)var CONFIG_GROUPS = \[(.*?)\n  \];`).FindStringSubmatch(jsText)
	if groupBlock == nil {
		t.Fatal("未找到 CONFIG_GROUPS 功能模块分组定义")
	}
	groups := regexp.MustCompile(`\{ id: "[^"]+", zh: "([^"]+)", en: "[^"]+", tabs: \[([^\]]*)\]`).FindAllStringSubmatch(groupBlock[1], -1)
	if len(groups) != 3 {
		t.Fatalf("配置中心顶部功能模块应为 3 组，实际 %d", len(groups))
	}
	wantGroups := []struct {
		zh  string
		ids []string
	}{
		{"系统与维护", []string{"overview", "default", "ui", "raw", "feedback", "update"}},
		{"通道管理", []string{"boards", "ssh", "relays"}},
		{"网络与服务", []string{"network", "files", "access", "tunnel"}},
	}
	grouped := map[string]bool{}
	idRe := regexp.MustCompile(`"([^"]+)"`)
	for i, want := range wantGroups {
		if groups[i][1] != want.zh {
			t.Fatalf("第 %d 个功能模块标题应为 %q，实际 %q", i+1, want.zh, groups[i][1])
		}
		ids := idRe.FindAllStringSubmatch(groups[i][2], -1)
		if len(ids) != len(want.ids) {
			t.Fatalf("功能模块 %q 应包含 %d 个选项卡，实际 %d", want.zh, len(want.ids), len(ids))
		}
		for j, id := range want.ids {
			if ids[j][1] != id {
				t.Fatalf("功能模块 %q 第 %d 个选项卡应为 %q，实际 %q", want.zh, j+1, id, ids[j][1])
			}
			if grouped[id] {
				t.Fatalf("选项卡 %q 被重复加入多个功能模块", id)
			}
			grouped[id] = true
		}
	}
	for id := range defined {
		if !grouped[id] {
			t.Fatalf("选项卡 %q 未归入任何功能模块", id)
		}
	}
}

// 对齐设计 §2.11/§8.2/§8.11：会话“更多”与右键菜单的「同步当前窗口大小到对端」同时支持
// SSH Link（POST /resize）与串口显式救援（先探测 shell、无未提交行缓冲、面板已排版，再发 stty cols 80 rows N）。
// 会话右键菜单不再显示无实际动作的「编辑」分组标题。
func TestDashboardMenuSyncSizeAndNoEditGroup(t *testing.T) {
	dash, err := fs.ReadFile(Static(), "dashboard.js")
	if err != nil {
		t.Fatalf("读取 dashboard.js 失败: %v", err)
	}
	js := string(dash)
	if !strings.Contains(js, `moreFold(t("tool_channel"), [btnSyncSize, btnDelete])`) {
		t.Fatal("会话“更多”菜单的通道折叠目录缺少同步当前窗口大小到对端按钮")
	}
	if !strings.Contains(js, `id: "btn-sync-size"`) {
		t.Fatal("缺少同步当前窗口大小到对端按钮定义")
	}
	if strings.Contains(js, "ctx_group_edit") {
		t.Fatal("会话右键菜单不应再显示「编辑」分组标题")
	}
	for _, want := range []string{
		`function serialSyncReadiness`,
		`stty cols 80 rows `,
		`/agent/probe?`,
		`if (linePending(name))`,
		`< 3000`,
		`recordSizeDecision`,
		`localStorage.setItem("sb_size_decision_`,
		`syncTermSize("context")`,
		`syncTermSize("more")`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("同步窗口大小实现缺少: %s", want)
		}
	}
	if strings.Contains(js, "else if (r.status === 503)") || strings.Contains(js, "r.status === 200 || r.status === 503") {
		t.Fatal("同步窗口大小不应把 503 离线/失败当作成功提示")
	}
	if strings.Contains(js, `disabled: !isLink(ch), title: isLink(ch)`) {
		t.Fatal("同步窗口大小按钮不应再因通道是串口而永久禁用")
	}
	syncTop := `add(m, t("ctx_sync_size"), function () { syncTermSize("context"); }, { disabled: !serialSyncInfo.ok, title: serialSyncInfo.reason });`
	if strings.Count(js, `syncTermSize("context")`) != 1 || !strings.Contains(js, syncTop) {
		t.Fatal("同步当前窗口大小到对端必须在终端右键菜单一级目录出现且只出现一次")
	}
	if strings.Index(js, syncTop) > strings.Index(js, `add(m, t("ctx_sub_logs")`) {
		t.Fatal("同步当前窗口大小到对端必须位于终端右键菜单一级目录，不得藏在日志二级菜单内")
	}
	logsStart := strings.Index(js, `add(m, t("ctx_sub_logs")`)
	if logsStart < 0 {
		t.Fatal("未找到终端右键菜单「日志与缓存…」二级菜单")
	}
	logsEnd := strings.Index(js[logsStart:], `add(m, t("ctx_sub_send")`)
	if logsEnd < 0 || strings.Contains(js[logsStart:logsStart+logsEnd], "ctx_sync_size") {
		t.Fatal("右键「日志与缓存…」二级菜单不应再包含同步当前窗口大小到对端")
	}

	core, err := fs.ReadFile(Static(), "core.js")
	if err != nil {
		t.Fatalf("读取 core.js 失败: %v", err)
	}
	if !strings.Contains(string(core), `ctx_sync_size: "同步当前窗口大小到对端"`) {
		t.Fatal("缺少同步当前窗口大小到对端中文文案")
	}
	for _, key := range []string{"sync_size_shell_only:", "sync_size_linebuf:", "sync_size_not_ready:", "sync_size_throttle:", "sync_size_offline:", "sync_size_sent:", "sync_size_serial_sent:"} {
		if !strings.Contains(string(core), key) {
			t.Fatalf("缺少同步窗口大小提示文案: %s", key)
		}
	}
	if strings.Contains(string(core), "sync_size_link_only") {
		t.Fatal("不应再保留仅 SSH Link 支持的旧提示文案")
	}
}

// 对齐设计 §6.3.1：终端网格按真实单元格尺寸计算并贴底，resize/write 后保持回贴底部。
func TestTerminalLayoutUsesActualCellAndBottomAnchor(t *testing.T) {
	term, err := fs.ReadFile(Static(), "term.js")
	if err != nil {
		t.Fatalf("读取 term.js 失败: %v", err)
	}
	tjs := string(term)
	for _, want := range []string{
		"FallbackTerminal.prototype.getCellSize",
		"XtermAdapter.prototype.getCellSize",
		"this.term.resize(this.cols, this.rows);",
		"afterWrite();",
		"if (this._disposed || this._resizing) return;",
		"XtermAdapter.prototype.resumeAutoScroll",
		"self._stickUntil && Date.now() <= self._stickUntil",
		"self.scrollBottom();",
	} {
		if !strings.Contains(tjs, want) {
			t.Fatalf("term.js 缺少终端尺寸/贴底实现: %s", want)
		}
	}
	if strings.Contains(tjs, "this.autoScroll = near;\n      if (self.onScroll)") && !strings.Contains(tjs, "if (self._resizing) return;") {
		t.Fatal("term.js resize 触发的滚动事件不应清除自动贴底状态")
	}

	dash, err := fs.ReadFile(Static(), "dashboard.js")
	if err != nil {
		t.Fatalf("读取 dashboard.js 失败: %v", err)
	}
	djs := string(dash)
	for _, want := range []string{
		"function termViewportSize()",
		"Math.floor(view.h / cell.height)",
		"view.host.style.paddingTop = (view.basePadTop + residual)",
		"function changeFont(delta)",
		"function scheduleTermFit(closeMenu)",
		"resizeObs = new ResizeObserver(function () { scheduleTermFit(); });",
		"screen.getBoundingClientRect().bottom > clientBottom + 0.5",
		"rowCap = rows - 1",
	} {
		if !strings.Contains(djs, want) {
			t.Fatalf("dashboard.js 缺少终端贴底尺寸计算: %s", want)
		}
	}
	if strings.Contains(djs, "resizeObs = new ResizeObserver(SB.debounce(setTermSizes, 80))") {
		t.Fatal("ResizeObserver 不应使用 80ms 防抖导致拖拽期间终端网格滞后与底部裁切")
	}
	if strings.Contains(djs, "fs * 1.35)") && strings.Contains(djs, "var rows = Math.max(5, Math.floor(Math.max(120, h - 8)") {
		t.Fatal("dashboard.js 仍在用固定 1.35 倍行高估算终端行数")
	}
	if strings.Count(djs, `removeEventListener("resize", window._sbResize)`) != 1 {
		t.Fatal("resize 监听只能在页面 cleanup 时移除一次，切换通道/改编码不得移除")
	}
	css, err := fs.ReadFile(Static(), "app.css")
	if err != nil {
		t.Fatalf("读取 app.css 失败: %v", err)
	}
	if !strings.Contains(string(css), ".term-wrap .xterm-host{position:absolute;inset:0;padding:4px 6px;overflow-x:auto;overflow-y:hidden;overscroll-behavior:contain}") {
		t.Fatal("xterm-host 必须支持串口 80 列窄窗横向滚动，不能 overflow:hidden 裁掉右侧")
	}
}

// 对齐右键菜单二级目录：子菜单内部项悬停不得触发 scheduleCtxSubHide，否则鼠标移入子菜单后会自动隐藏。
func TestContextSubmenuChildHoverDoesNotHideSelf(t *testing.T) {
	app, err := fs.ReadFile(Static(), "app.js")
	if err != nil {
		t.Fatalf("读取 app.js 失败: %v", err)
	}
	js := string(app)
	want := `if (cm.id === "ctx-menu") b.addEventListener("mouseenter", function () { if (ctxSubBtn) scheduleCtxSubHide(); });`
	if !strings.Contains(js, want) {
		t.Fatal("右键菜单子菜单内部项不能注册“悬停收起自身子菜单”的处理")
	}
	if strings.Contains(js, `if (b.addEventListener) b.addEventListener("mouseenter", function () { if (ctxSubBtn) scheduleCtxSubHide(); });`) {
		t.Fatal("app.js 仍存在子菜单内部项悬停触发自身隐藏的旧逻辑")
	}
}

// 对齐设计 §8.6：主题 CSS 除基础变量外支持扩展 hooks 与 html[data-theme] 作用域装饰规则，
// 新增「未来世界」「3D 桌面」两套完整主题，且基础 .quick-toggle.on 使用保证可读性的前景/面板色。
func TestThemeExtensionHooksAndNewThemes(t *testing.T) {
	app, err := fs.ReadFile(Static(), "app.css")
	if err != nil {
		t.Fatalf("读取 app.css 失败: %v", err)
	}
	css := string(app)
	for _, hook := range []string{
		"--page-bg-image", "--topbar-bg", "--sidebar-bg", "--surface-bg",
		"--btn-bg", "--input-border", "--term-border", "--menu-shadow", "--heading-family",
		"background-image:var(--page-bg-image", "background:var(--surface-bg",
		"box-shadow:var(--surface-shadow", "border-radius:var(--surface-radius",
	} {
		if !strings.Contains(css, hook) {
			t.Fatalf("app.css 缺少主题扩展 hook: %s", hook)
		}
	}
	if strings.Contains(css, ".quick-toggle.on{border-color:var(--ok);color:var(--ok);background:var(--bg-hover)}") {
		t.Fatal(".quick-toggle.on 仍使用旧的高风险绿色前景+悬停底色组合")
	}

	for _, id := range []string{"future-world", "desktop-3d"} {
		b, err := fs.ReadFile(Static(), "themes/"+id+".css")
		if err != nil {
			t.Fatalf("缺少新主题 %s.css: %v", id, err)
		}
		tcss := string(b)
		if !strings.Contains(tcss, ":root") || !strings.Contains(tcss, `html[data-theme="`+id+`"]`) {
			t.Fatalf("新主题 %s 缺少 :root 变量或 html[data-theme] 作用域装饰规则", id)
		}
		if !strings.Contains(tcss, "color-scheme") || !strings.Contains(tcss, "--page-bg-image") {
			t.Fatalf("新主题 %s 未声明 color-scheme 或页面背景扩展变量", id)
		}
	}
}

// 终端自动置底解锁后的空闲自动恢复：可配置秒数、按住滚动条/触摸期间暂停、输出不得重置倒计时。
func TestAutoBottomIdleRestoreLogic(t *testing.T) {
	read := func(name string) string {
		b, err := fs.ReadFile(Static(), name)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		return string(b)
	}
	dash := read("dashboard.js")
	for _, want := range []string{
		"auto_bottom_idle_seconds",
		"AUTO_BOTTOM_IDLE_DEFAULT_SECONDS = 60",
		"function scheduleAutoBottomIdle()",
		"function noteAutoBottomUserActivity()",
		"function endAutoBottomPointerHold()",
		"autoBottomPointerHeld = true; clearAutoBottomIdle();",
		"window.addEventListener(\"pointerup\", endAutoBottomPointerHold, true)",
		"addEventListener(\"wheel\", function () { noteAutoBottomUserActivity(); }",
	} {
		if !strings.Contains(dash, want) {
			t.Fatalf("dashboard.js 缺少空闲自动回底逻辑: %s", want)
		}
	}
	if !strings.Contains(dash, "function noteAutoBottomUserActivity() {\n    if (!S.term || S.term.autoScroll) return;\n    scheduleAutoBottomIdle();\n  }") {
		t.Fatal("noteAutoBottomUserActivity 只应在解锁状态重置倒计时")
	}
	core := read("core.js")
	for _, want := range []string{
		"auto_bottom_idle_seconds: \"终端空闲自动回底\"",
		"auto_bottom_idle_seconds: 60",
	} {
		if !strings.Contains(core, want) {
			t.Fatalf("core.js 缺少空闲自动回底界面偏好: %s", want)
		}
	}
	cfg := read("pages_config_center.js")
	for _, want := range []string{
		"S.ui.auto_bottom_idle_seconds",
		"auto_bottom_idle_seconds: nextIdle",
		"idleSel = SB.select",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("pages_config_center.js 缺少空闲自动回底配置控件: %s", want)
		}
	}
	term := read("term.js")
	if !strings.Contains(term, "FallbackTerminal.prototype.resumeAutoScroll") {
		t.Fatal("term.js 缺少 fallback 自动回底恢复实现")
	}
}

// Agent 输入来源着色：人=默认色，Agent 每次输入=不同轻微随机微调色（仅显示层，不改原始日志）。
func TestAgentInputColorLogicPresent(t *testing.T) {
	read := func(name string) string {
		b, err := fs.ReadFile(Static(), name)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		return string(b)
	}
	term := read("term.js")
	for _, want := range []string{
		"function agentInputColor(id, baseColor)",
		"function agentTagSgr(tag)",
		"function tintTerminalText(text, tag)",
		"\\x1b[38;2;",
		"\\x1b[39m",
		"this.lineFg",
		"SB.Term = {",
		"agentInputColor: agentInputColor",
		"tintTerminalText: tintTerminalText",
	} {
		if !strings.Contains(term, want) {
			t.Fatalf("term.js 缺少 Agent 输入着色逻辑: %s", want)
		}
	}
	dash := read("dashboard.js")
	for _, want := range []string{
		"function b64ToU8(b64)",
		"function feedTaggedChunked(",
		"function feedTaggedBytesNow(",
		"&tags=1",
		"msg.type === \"input_tag\"",
		"function feedTaggedText(text, tag)",
		"loadHistory(false)",
	} {
		if !strings.Contains(dash, want) {
			t.Fatalf("dashboard.js 缺少输入来源标签接线: %s", want)
		}
	}
	core := read("core.js")
	if !strings.Contains(core, "activeTag: null") {
		t.Fatal("core.js 缺少 activeTag 状态")
	}
}

// 可选日志高亮：error/fail 整行标红、warning 标黄，设置可保存，xterm 与 fallback 均支持。
func TestLogHighlightLogicPresent(t *testing.T) {
	read := func(name string) string {
		b, err := fs.ReadFile(Static(), name)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		return string(b)
	}
	term := read("term.js")
	for _, want := range []string{
		"function highlightLevel(text)",
		"function terminalHighlightColors()",
		"XtermAdapter.prototype.setHighlight",
		"XtermAdapter.prototype.refreshHighlightColors",
		"XtermAdapter.prototype._scanHighlights",
		"term.registerDecoration",
		"layer: \"top\"",
		"FallbackTerminal.prototype.setHighlight",
		"FallbackTerminal.prototype.refreshHighlightColors",
		"term-hl-error",
		"term-hl-warn",
	} {
		if !strings.Contains(term, want) {
			t.Fatalf("term.js 缺少日志高亮逻辑: %s", want)
		}
	}
	dash := read("dashboard.js")
	for _, want := range []string{
		"highlight: S.ui.log_highlight !== false",
		"function applyHighlightSettings()",
		"S.term.refreshHighlightColors()",
		"applyHighlightSettings: applyHighlightSettings",
	} {
		if !strings.Contains(dash, want) {
			t.Fatalf("dashboard.js 缺少日志高亮接线: %s", want)
		}
	}
	core := read("core.js")
	for _, want := range []string{
		"log_highlight: \"错误/警告日志高亮\"",
		"log_highlight: true",
		"SB.Dash.applyHighlightSettings",
	} {
		if !strings.Contains(core, want) {
			t.Fatalf("core.js 缺少日志高亮偏好: %s", want)
		}
	}
	cfg := read("pages_config_center.js")
	for _, want := range []string{
		"t(\"log_highlight\")",
		"hlSeg = SB.segmented",
		"log_highlight: nextHighlight",
		"nextHighlight === origHighlight",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("pages_config_center.js 缺少日志高亮配置控件: %s", want)
		}
	}
	css := read("app.css")
	for _, want := range []string{".term-line.term-hl-error", ".term-line.term-hl-warn", ".xterm-decoration-top"} {
		if !strings.Contains(css, want) {
			t.Fatalf("app.css 缺少日志高亮样式: %s", want)
		}
	}
}
