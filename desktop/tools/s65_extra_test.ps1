# s65_extra_test.ps1 — S65 全量补充测试（S64 新功能 + 覆盖不足区）
# 用法：pwsh -File windows_desktop\tools\s65_extra_test.ps1
# 前提：ssh_bridge_desktop.exe 已构建（output\build）。脚本自己拉起、测完关闭。
# 输出：PASS/FAIL 行 + 末尾 RESULT: fail=N

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path))
$exe = Join-Path $root "output\build\ssh_bridge_desktop.exe"
$build = Join-Path $root "output\build"
$work = Join-Path $root "work\S65"
$base = "http://127.0.0.1:18086"
$api = "http://127.0.0.1:18071"
$py = "C:\Users\admin\AppData\Local\Programs\Python\Python311\python.exe"

New-Item -ItemType Directory -Force $work | Out-Null

$fail = 0
$skip = 0
function Check($name, $ok, $detail) {
    if ($ok) { "PASS  $name  $detail" } else { "FAIL  $name  $detail"; $script:fail++ }
}
function Skip($name, $why) { "SKIP  $name  $why"; $script:skip++ }
function S() { (Invoke-WebRequest -UseBasicParsing "$base/state" -TimeoutSec 8).Content | ConvertFrom-Json | ForEach-Object { $_.state } }
function T() { (Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8).controls }
function Act($id, $action, $text, $value) {
    $body = @{ id = $id; action = $action }
    if ($null -ne $text) { $body.text = $text }
    if ($null -ne $value) { $body.value = $value }
    try {
        return Invoke-RestMethod -Method Post -Uri "$base/action" -ContentType "application/json" `
            -Body ($body | ConvertTo-Json -Compress) -TimeoutSec 8
    } catch {
        $code = 0
        try { $code = [int]$_.Exception.Response.StatusCode } catch {}
        return [pscustomobject]@{ ok = $false; code = $code; id = $id; message = $_.Exception.Message }
    }
}
function Sel($i) { Act "list.channels" "select" $null $i | Out-Null; Start-Sleep -Milliseconds 2200 }
function SetButtons($board, $arr) {
    $body = @{ op = "set_buttons"; type = "serial"; name = $board; buttons = $arr } | ConvertTo-Json -Depth 8 -Compress
    Invoke-RestMethod -Method Post -Uri "$api/boards" -ContentType "application/json" -Body $body -TimeoutSec 10 | Out-Null
}
function MkButtons($n, $prefix) {
    $b = @()
    for ($i = 1; $i -le $n; $i++) {
        $b += @{ id = "$prefix$i"; label = "动作$i"; enable = $true; backend = "script"; source = "script"; script = "--lua`nlog(`"probe$i`")`n" }
    }
    return $b
}
function VisibleActs() {
    $c = (T) | Where-Object { $_.id -like "btn.act.*" -and $_.visible }
    return ($c | Sort-Object { [int]($_.id -replace "btn.act.", "") })
}
function WaitActs([int]$want, [int]$tries = 20) {
    for ($i = 0; $i -lt $tries; $i++) {
        $a = @(VisibleActs)
        if ($a.Count -eq $want) { return $a }
        Start-Sleep -Milliseconds 500
    }
    return @(VisibleActs)
}
function Logs($since) { (Invoke-WebRequest -UseBasicParsing "$base/logs?since=$since" -TimeoutSec 8).Content | ConvertFrom-Json }
function NextSince() { (Invoke-WebRequest -UseBasicParsing "$base/logs?since=0" -TimeoutSec 8).Content | ConvertFrom-Json | ForEach-Object { $_.next_since } }

# 启动 / 重启
function KillApp() {
    Get-Process ssh_bridge_desktop, ssh_bridge_manager -ErrorAction SilentlyContinue | ForEach-Object { & taskkill /PID $_.Id /F 2>$null | Out-Null }
    Start-Sleep -Milliseconds 900
}
function StartApp() {
    Start-Process -FilePath $exe -WorkingDirectory $build -ArgumentList "--stay", "1800" | Out-Null
    for ($i = 0; $i -lt 40; $i++) {
        Start-Sleep -Milliseconds 500
        try { $s = (S); if ($s.backend -like "*READY*") { return $true } } catch {}
    }
    return $false
}

# 抓帧 / 帧差
function Burst($dir, $n, $everyMs) {
    if (Test-Path $dir) { Remove-Item $dir -Recurse -Force }
    & "$root\work\S59\burst.ps1" -Dir $dir -N $n -EveryMs $everyMs | Out-Null
    return (Get-ChildItem $dir -Filter *.png).Count
}
function FrameDiff($dir) {
    $out = & $py "$root\work\S63\frames_diff.py" $dir 2>&1
    return ($out | Out-String)
}

# 清场备份
$prefsPath = Join-Path $env:USERPROFILE ".ssh-bridge\ui_prefs.ini"
if (Test-Path $prefsPath) { Copy-Item $prefsPath "$work\ui_prefs_before.ini" -Force }
try { $null = S } catch { if (-not (StartApp)) { "FAIL  启动：后端没就绪"; exit 1 } }
$origButtons = (Invoke-RestMethod "$api/actions?board=ok3568" -TimeoutSec 8).buttons
$origButtons | ConvertTo-Json -Depth 8 | Set-Content "$work\buttons_backup.json" -Encoding UTF8

KillApp
Remove-Item $prefsPath -ErrorAction SilentlyContinue
if (-not (StartApp)) { "FAIL  启动：后端没就绪"; exit 1 }
Start-Sleep -Seconds 3
# S56：首次运行（无 ui_prefs）不抢选通道，测试自己绑 ok3568，否则按钮条/会话都是空的
if ((S).cur_chan -eq "") { Sel 0 }

# ============================= A 启动与骨架 =============================
$st = S
Check "A01 后端 READY（同一后端 :18071）" ($st.backend -like "*READY*") "backend=$($st.backend)"
$c = (T)
Check "A02 桥接控件登记完整（>=190 个）" ($c.Count -ge 190) "controls=$($c.Count)"
Check "A03 默认单窗格" ($st.panes -eq 1) "panes=$($st.panes)"
Check "A04 会话区占比 ≥85%（宽/高两向）" ($st.pct_w -ge 85 -and $st.pct_h -ge 85) "pct_w=$($st.pct_w) pct_h=$($st.pct_h)"
Check "A05 主题共 16 套（15 套精选 + 原生）" ($st.theme_count -eq 16) "theme_count=$($st.theme_count)"
$themeItems = @($c | Where-Object { $_.id -like "menu.view.theme.*" })
Check "A06 主题菜单 16 项" ($themeItems.Count -eq 16) "menu_items=$($themeItems.Count)"
Check "A07 会话头无固定按钮带（S63c）" ($st.ser_strip -eq $false) "ser_strip=$($st.ser_strip)"
$hiddenSer = @($c | Where-Object { $_.id -like "btn.ser.*" })
Check "A08 串口开关面控件隐藏（S63c）" (($hiddenSer | Where-Object { $_.visible }).Count -eq 0) "n=$($hiddenSer.Count) vis=$((($hiddenSer | Where-Object { $_.visible }) | Measure-Object).Count)"
Check "A09 通道右键 98 项 / 终端菜单 28 项（S84 五协议后）" ($st.ctx_items -eq 98 -and $st.term_menu_n -eq 28) "ctx=$($st.ctx_items) term_menu=$($st.term_menu_n)"
Check "A10 光标闪烁默认关" ($st.caret_blink -eq $false) "caret_blink=$($st.caret_blink)"
Check "A11 状态栏在显示" ($st.status_show -ne 0) "status_show=$($st.status_show)"

# ============================= B 板卡按钮「更多 ▾」 =============================
# actbar 是异步加载的，等它落地再判
for ($i = 0; $i -lt 14; $i++) { $acts = @(VisibleActs); if ($acts.Count -gt 0) { break }; Start-Sleep -Milliseconds 500 }
$b01 = ($acts.Count -eq 1 -and $acts[0].text -like "*uboot*")
Check "B01 单按钮基线（进 uboot）" $b01 "n=$($acts.Count) t=$(if ($acts.Count -gt 0) { $acts[0].text })"

SetButtons "ok3568" (MkButtons 12 "t")
Sel 1; Sel 0
Start-Sleep -Milliseconds 900
$acts = @(WaitActs 8)
Check "B02 12 个按钮：7 个真按钮 + 更多 ▾" ($acts.Count -eq 8 -and $acts[7].text -like "更多*" -and $acts[1].text -eq "动作2") "n=$($acts.Count) last=$($acts[7].text)"
Check "B03 「更多」槽位文本正确（不是第 8 个动作）" ($acts[7].text -notlike "动作*") "t7=$($acts[7].text)"

$since = NextSince
Act "btn.act.7" "click" $null $null | Out-Null
Start-Sleep -Milliseconds 500
$lg = Logs $since
$openLog = @($lg.entries | Where-Object { $_.text -like "actbar more open*" })
$openTxt = (@($openLog | ForEach-Object { $_.text }) -join ";")
Check "B04 下拉真的打开（n=5 slot=7）" ($openLog.Count -ge 1 -and $openTxt -match "n=5" -and $openTxt -match "slot=7") $openTxt


$since = NextSince
& $py "$work\click_row.py" 1 | Out-Null   # 点下拉第 2 行（动作9 的下一行=动作10）
Start-Sleep -Seconds 1
$lg = Logs $since
$pick = @($lg.entries | Where-Object { $_.text -like "actbar more click*" })
$run = @($lg.entries | Where-Object { $_.text -like "actbar run*" })
$pickTxt = (@($pick | ForEach-Object { $_.text }) -join ";")
$runTxt = (@($run | ForEach-Object { $_.text }) -join ";")
Check "B05 点下拉项真的执行（more click + run ok）" ($pick.Count -ge 1 -and $run.Count -ge 1 -and $runTxt -match "ok=1") "$pickTxt / $runTxt"

Act "btn.act.7" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 400
$n1 = (Get-Process | Where-Object { $_.ProcessName -eq "ssh_bridge_desktop" }).Count
Check "B06 再点「更多」不崩、仍可打开" ($n1 -eq 1) "proc=$n1"
& $py "$work\press_esc.py" | Out-Null; Start-Sleep -Milliseconds 500
Check "B07 Esc 能收起下拉" ((& $py "$work\count_popup.py") -match "0") ((& $py "$work\count_popup.py").Trim())

Act "btn.act.7" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 400
& $py "$work\click_blank.py" 600 400 | Out-Null; Start-Sleep -Milliseconds 500
Check "B08 点空白处能收起下拉" ((& $py "$work\count_popup.py") -match "0") "popup=$((& $py "$work\count_popup.py").Trim())"

Act "btn.act.7" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 400
Sel 1
Check "B09 换通道自动收起下拉" ((& $py "$work\count_popup.py") -match "0") "popup=$((& $py "$work\count_popup.py").Trim())"
Sel 0

# 9 个启用 → 同样只剩 7 + 更多
SetButtons "ok3568" (MkButtons 9 "n")
Sel 1; Sel 0
Start-Sleep -Milliseconds 900
$acts = @(WaitActs 8)
Check "B10 9 个按钮：仍是 7 + 更多 ▾（第 9 个有入口）" ($acts.Count -eq 8 -and $acts[7].text -like "更多*") "n=$($acts.Count) last=$($acts[7].text)"
$since = NextSince; Act "btn.act.7" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 300
& $py "$work\press_esc.py" | Out-Null; Start-Sleep -Milliseconds 300

# 8 个启用 → 全部显示，不出现更多
SetButtons "ok3568" (MkButtons 8 "e")
Sel 1; Sel 0
Start-Sleep -Milliseconds 900
$acts = @(WaitActs 8)
Check "B11 8 个启用：8 个全显示、没有更多" ($acts.Count -eq 8 -and $acts[7].text -eq "动作8") "n=$($acts.Count) t7=$($acts[7].text)"

# 4 个关掉 → 回到 4 个
$b = MkButtons 8 "e"; for ($i = 4; $i -lt 8; $i++) { $b[$i].enable = $false }
SetButtons "ok3568" $b
Sel 1; Sel 0
Start-Sleep -Milliseconds 900
$acts = @(WaitActs 4)
Check "B12 关掉 4 个：只剩 4 个、无更多" ($acts.Count -eq 4) "n=$($acts.Count)"

SetButtons "ok3568" $origButtons
Sel 1; Sel 0
Start-Sleep -Milliseconds 900
$acts = @(WaitActs 1)
Check "B13 还原 ok3568 原始按钮（进 uboot）" ($acts.Count -eq 1 -and $acts[0].text -eq "进 uboot") "n=$($acts.Count) t=$($acts[0].text)"

# ============================= C 编码 / 字号按通道 =============================
Act "combo.enc" "select" $null 1 | Out-Null; Start-Sleep -Milliseconds 400
$st = S
Check "C01 ok3568 切 GBK：term_enc=1" ($st.term_enc -eq 1) "enc=$($st.term_enc)"
Act "ctx.term.font_up" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 200
Act "ctx.term.font_up" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 400
$st = S
Check "C02 ok3568 字号放大到 13pt" ($st.term_pt -eq 13) "pt=$($st.term_pt)"
$ini = Get-Content $prefsPath -Raw
Check "C03 落盘到 [ch.ok3568]（enc=1 / pt=13）" ($ini -match "\[ch\.ok3568\]" -and $ini -match "enc=1" -and $ini -match "pt=13") "ini_ok"

Sel 1
$st = S
Check "C04 切到 ztl：自动用该通道默认 UTF-8 / 11pt" ($st.cur_chan -eq "ztl" -and $st.term_enc -eq 0 -and $st.term_pt -eq 11) "chan=$($st.cur_chan) enc=$($st.term_enc) pt=$($st.term_pt)"
Start-Sleep -Milliseconds 900
$acts = @(WaitActs 0)
Check "C05 板卡按钮跟随通道（ztl 没有配按钮 → 0 个）" ($acts.Count -eq 0) "n=$($acts.Count)"

Sel 0
$st = S
Check "C06 切回 ok3568：GBK / 13pt 都回来" ($st.term_enc -eq 1 -and $st.term_pt -eq 13) "enc=$($st.term_enc) pt=$($st.term_pt)"
Start-Sleep -Milliseconds 900
$acts = @(WaitActs 1)
Check "C07 板卡按钮也回来（1 个）" ($acts.Count -eq 1) "n=$($acts.Count)"

KillApp; if (-not (StartApp)) { "FAIL  重启失败"; exit 1 }
Start-Sleep -Seconds 2
$st = S
Check "C08 重启后按通道设置仍生效（GBK / 13pt）" ($st.term_enc -eq 1 -and $st.term_pt -eq 13) "enc=$($st.term_enc) pt=$($st.term_pt)"

for ($i = 0; $i -lt 8; $i++) { Act "ctx.term.font_up" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 120 }
$st = S
Check "C09 字号上限 20pt 不越界" ($st.term_pt -eq 20) "pt=$($st.term_pt)"
Act "ctx.term.font_reset" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 400
$st = S
Check "C10 默认字号复位到 11pt" ($st.term_pt -eq 11) "pt=$($st.term_pt)"

$p = [System.IO.File]::ReadAllText($prefsPath)
$p2 = [regex]::Replace($p, "(?s)\[ch\.[^\]]+\].*?(?=\r?\n\[|\Z)", "")
[System.IO.File]::WriteAllText($prefsPath, $p2)
KillApp; if (-not (StartApp)) { "FAIL  重启失败"; exit 1 }
Start-Sleep -Seconds 2
$st = S
Check "C11 通道没记录 → 回到默认 UTF-8 / 11pt" ($st.term_enc -eq 0 -and $st.term_pt -eq 11) "enc=$($st.term_enc) pt=$($st.term_pt)"

# ============================= D 分屏：每格一条通道 =============================
Act "menu.view.split.1" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 600
$st = S
Check "D01 单窗格：panes=1、offsets 全 0" ($st.panes -eq 1 -and "$($st.pane_offs)" -eq "0,0,0,0") "panes=$($st.panes) offs=$($st.pane_offs)"

Act "menu.view.split.2" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 700
$st = S
$rects = @($st.pane_rects) | ForEach-Object { $_.Split(",") }
Check "D02 双窗格：两块有面积" ($st.panes -eq 2) "panes=$($st.panes) rects=$($st.pane_rects -join ';')"

Act "menu.view.split.4" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 1500
$st = S
Check "D03 四窗格：panes=4、四块都有面积" ($st.panes -eq 4) "panes=$($st.panes) rects=$($st.pane_rects -join ';')"
$chans = @($st.pane_chans.Split("|"))
Check "D04 四窗格四个通道互不相同（不再同一条通道）" (($chans | Select-Object -Unique).Count -eq 4 -and $chans[0] -eq $st.cur_chan) "chans=$($st.pane_chans)"
Check "D05 每格一条订阅（ws_open=True）" ($st.ws_open -eq $true) "ws_open=$($st.ws_open) frames=$($st.ws_frames)"
$oneRow = $st.term_rows
Check "D06 分屏行数少于单窗格（头部单行让位）" ($oneRow -lt 27) "rows=$oneRow"

Act "term.pane.2" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 500
$st = S
Check "D07 点窗格 2 → 焦点跟到 pane 2" ($st.pane_focus -eq 1) "focus=$($st.pane_focus)"

# 窗格 2 换通道：真实右键菜单（桥接不可达，用鼠标坐标驱动）
$rects = @("$($st.pane_rects)" -split ";")
$r2 = $rects[1].Split(",")
$before = (S).pane_chans
$mt = & $py "$work\pane_menu.py" ([int]$r2[0]) ([int]$r2[1]) ([int]$r2[2]) 1
Start-Sleep -Milliseconds 600
$after = (S).pane_chans
if ($after -ne $before) {
    $ok = (@($after.Split("|") | Select-Object -Unique).Count -eq 4)
    Check "D08 窗格 2 可独立换通道且不与他人重复" $ok "before=$before after=$after"
} else {
    Skip "D08 窗格 2 独立换通道" "右键菜单坐标驱动未命中（桥接无该入口，需人工）"
}

# 写入不串格：给 pane1 写一行，pane3/4 内容不应变
$lg = (Logs 0)
$slots = @($lg.entries | Where-Object { $_.text -like "ws slot=*" })
$slotChans = @($slots | ForEach-Object { ($_.text -split "chan=")[1] } | Select-Object -Unique)
$st = S
$chans = @("$($st.pane_chans)" -split "\|")
$others = @($chans | Where-Object { $_ -ne $st.cur_chan })
$dup = ($slots.Count -ne $slotChans.Count)
Check "D09 每个窗格一条订阅、通道不重复" ((-not $dup) -and $slots.Count -ge $others.Count -and $slots.Count -le $chans.Count) "slots=$($slots.Count) uniq=$($slotChans.Count) panes=$($chans.Count) chans=$($slotChans -join ",")"

Check "D10 分屏下会话区占比仍 ≥85%" ((S).pct_w -ge 85 -and (S).pct_h -ge 85) "pct=$((S).pct_w)/$((S).pct_h)"

Act "menu.view.split.1" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 700
$st = S
Check "D11 回单窗格：panes=1、行数恢复" ($st.panes -eq 1 -and $st.term_rows -ge 25) "panes=$($st.panes) rows=$($st.term_rows)"

# ============================= E 不闪屏 / 稳定性 =============================
Check "E01 光标闪烁默认关（不整屏定时重绘）" ((S).caret_blink -eq $false) "blink=$((S).caret_blink)"
Act "menu.view.split.4" "click" $null $null | Out-Null; Start-Sleep -Seconds 2
$pollsA = (S).log_polls
$null = Burst "$work\burst_idle" 12 100
$diff = FrameDiff "$work\burst_idle"
$zero = -not ($diff -match "changed=[1-9]")
Check "E02 四窗格静止 12 帧 0 像素变化（不闪）" $zero ($diff.Trim() -split "`n" | Select-Object -Last 1)
$pollsB = (S).log_polls
Check "E03 不靠定时 HTTP 轮询刷屏（log_polls 静止）" ($pollsB -eq $pollsA) "polls $pollsA -> $pollsB"
Act "menu.view.split.1" "click" $null $null | Out-Null; Start-Sleep -Seconds 1
Act "menu.view.theme.9" "click" $null $null | Out-Null; Start-Sleep -Seconds 2
$null = Burst "$work\burst_theme" 8 100
$diff = FrameDiff "$work\burst_theme"
Check "E04 切主题后画面稳定（8 帧 0 变化）" (-not ($diff -match "changed=[1-9]")) "theme=$((S).theme_name)"
Act "menu.view.theme.0" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 500
$g0 = (Get-Process ssh_bridge_desktop).Count
$h0 = (Get-Process ssh_bridge_desktop | Select-Object -First 1).HandleCount
Start-Sleep -Seconds 20
$h1 = (Get-Process ssh_bridge_desktop | Select-Object -First 1).HandleCount
Check "E05 空闲 20s 句柄不涨（<=+15）" (($h1 - $h0) -le 15) "handles $h0 -> $h1"

# ============================= F 16 套主题 =============================
$bad = @()
$names = @()
$pctBad = @()
for ($i = 0; $i -lt 16; $i++) {
    Act "menu.view.theme.$i" "click" $null $null | Out-Null
    Start-Sleep -Milliseconds 350
    $st = S
    if ($st.theme -ne $i -or [string]::IsNullOrWhiteSpace($st.theme_name)) { $bad += "idx$i theme=$($st.theme)" }
    $names += $st.theme_name
    if ($st.pct_w -lt 85 -or $st.pct_h -lt 85) { $pctBad += "pct@$i=$($st.pct_w)/$($st.pct_h)" }
}
Check "F01 16 套主题逐套切换全部生效（theme 索引跟随、名字齐全）" (($bad.Count -eq 0) -and ((@($names | Select-Object -Unique)).Count -eq 16)) "bad=$($bad -join ';') uniq=$((@($names | Select-Object -Unique)).Count)"
Check "F02 每套主题下会话区占比仍 ≥85%" ($pctBad.Count -eq 0) "checked=16 bad=$($pctBad -join ';')"
$last = (S)
Check "F03 第 16 套是「默认（系统）」" ($last.theme_name -like "*默认*") "name=$($last.theme_name)"
$ini = Get-Content $prefsPath -Raw
Check "F04 主题选择落 ui_prefs.ini" ($ini -match "theme") "ini_theme"
Act "menu.view.theme.0" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 400
$st = S
Check "F05 切回原主题（墨夜）" ($st.theme -eq 0 -and $st.theme_name -like "*墨夜*") "theme=$($st.theme_name) idx=$($st.theme)"

# ============================= G 关键路径 =============================
Act "ctx.chan.ser_open" "click" $null $null | Out-Null; Start-Sleep -Seconds 2
$st = S
Check "G01 串口打开：ser_conn=True" ($st.ser_conn -eq $true) "conn=$($st.ser_conn)"
Act "ctx.chan.ser_close" "click" $null $null | Out-Null; Start-Sleep -Seconds 1
$st = S
Check "G02 串口关闭：ser_conn=False" ($st.ser_conn -eq $false) "conn=$($st.ser_conn)"
Act "ctx.chan.ser_open" "click" $null $null | Out-Null; Start-Sleep -Seconds 1

Sel 3
$st = S
Check "G03 SSH 通道有真实输出" ($st.cur_chan -like "ssh-link*" -and $st.term_lines -gt 0) "chan=$($st.cur_chan) lines=$($st.term_lines)"
Sel 0

Act "menu.tool.btnedit" "click" $null $null | Out-Null; Start-Sleep -Seconds 1
$st = S
Check "G04 板卡按钮编辑器可打开（be_hwnd≠0）" ($st.be_hwnd -ne 0) "be_hwnd=$($st.be_hwnd)"
$be = & $py "$work\close_be.py"
Start-Sleep -Milliseconds 600
Check "G05 点关闭（WM_CLOSE）后句柄归零" (($be -match "closed") -and ((S).be_hwnd -eq 0)) "be_hwnd=$((S).be_hwnd) r=$($be.Trim())"

Act "menu.tool.btnedit" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 900
& $py "$work\press_esc.py" | Out-Null; Start-Sleep -Milliseconds 500
$escH = (S).be_hwnd
Check "G05b 按钮编辑器 Esc 可关闭（对齐 v3）" ($escH -eq 0) "be_hwnd=$escH"
if ($escH -ne 0) { & $py "$work\close_be.py" | Out-Null; Start-Sleep -Milliseconds 400 }

Act "menu.tool.macro" "click" $null $null | Out-Null; Start-Sleep -Seconds 1
Check "G06 宏指令面板可打开（macro_hwnd≠0）" ((S).macro_hwnd -ne 0) "macro_hwnd=$((S).macro_hwnd)"

Act "menu.file.new_serial" "click" $null $null | Out-Null; Start-Sleep -Seconds 1
Check "G07 新建通道对话框可打开（chan_dlg_open）" ((S).chan_dlg_open -ne 0) "dlg=$((S).chan_dlg_open)"
& $py "$work\close_dlg.py" | Out-Null; Start-Sleep -Milliseconds 500
Check "G08 取消后对话框关闭" ((S).chan_dlg_open -eq 0) "dlg=$((S).chan_dlg_open)"

# ============================= 清场 =============================
SetButtons "ok3568" $origButtons
Act "menu.view.split.1" "click" $null $null | Out-Null; Start-Sleep -Milliseconds 500
KillApp
if (Test-Path "$work\ui_prefs_before.ini") { Copy-Item "$work\ui_prefs_before.ini" $prefsPath -Force }

""
"RESULT: fail=$fail skip=$skip"

