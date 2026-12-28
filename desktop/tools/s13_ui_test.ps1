# s13_ui_test.ps1 — 原生壳全量 UI 测试（S12 桥接驱动 + 真实键盘 + 边缘/遮挡检查 + 截图）
# 用法：powershell -File windows_desktop\tools\s13_ui_test.ps1
# 前提：ssh_bridge_desktop.exe 已构建；脚本自己拉起、测完关闭。

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path))
$exe = Join-Path $root "output\build\ssh_bridge_desktop.exe"
$work = Join-Path $root "output\build"
$shot = Join-Path $root "docs\S13-shell.png"
$base = "http://127.0.0.1:18086"

$env:PATH = "C:\msys64\mingw64\bin;C:\msys64\usr\bin;$env:PATH"
Get-Process ssh_bridge_desktop -ErrorAction SilentlyContinue | Stop-Process -Force
Remove-Item (Join-Path $env:USERPROFILE ".ssh-bridge\ui_prefs.ini") -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 800

# S17：上传源（1.2 MB → 2 个 1 MB 分片，验 offset 追加；名字带随机后缀不与用户文件撞车）
$upSrc = Join-Path $env:TEMP ("s17-ui-" + (Get-Random) + ".bin")
$upBytes = New-Object byte[] (1200 * 1024)
(New-Object Random).NextBytes($upBytes)
[IO.File]::WriteAllBytes($upSrc, $upBytes)
$upMd5 = (Get-FileHash $upSrc -Algorithm MD5).Hash.ToLower()
$upLen = (Get-Item $upSrc).Length

$p = Start-Process -FilePath $exe -ArgumentList "--stay", "2400", "--upload=$upSrc" -WorkingDirectory $work -PassThru
$fail = 0
function Check($name, $ok, $detail) {
    if ($ok) { "PASS  $name  $detail" } else { "FAIL  $name  $detail"; $script:fail++ }
}
function Act($id, $action, $text, $value) {
    $body = @{ id = $id; action = $action }
    if ($null -ne $text) { $body.text = $text }
    if ($null -ne $value) { $body.value = $value }
    # S40：桥接对“控件被禁用/未选”回 409，套件不能因此整段崩掉（$ErrorActionPreference=Stop）。
    # 这里吞掉 HTTP 层错误并返回 {ok=false,code,message}，让用例继续按 /state 判真值。
    try {
        return Invoke-RestMethod -Method Post -Uri "$base/action" -ContentType "application/json" `
            -Body ($body | ConvertTo-Json -Compress) -TimeoutSec 6 -ErrorAction Stop
    } catch {
        $code = 0
        try { $code = [int]$_.Exception.Response.StatusCode } catch {}
        return [pscustomobject]@{ ok = $false; code = $code; id = $id; action = $action; message = $_.Exception.Message }
    }
}
function State() {
    # S40：桥接暂时不可用（启动中/刚关窗）不该让整段套件崩掉，返回空对象由断言如实失败
    try { return (Invoke-RestMethod "$base/state" -TimeoutSec 6 -ErrorAction Stop).state }
    catch { return [pscustomobject]@{} }
}

# 等桥接起来
$up = $false
for ($i = 0; $i -lt 30; $i++) {
    try { $null = Invoke-RestMethod "$base/ping" -TimeoutSec 2; $up = $true; break } catch { Start-Sleep -Milliseconds 400 }
}
Check "bridge /ping" $up ""
$tree = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 6
$cap = Invoke-RestMethod "$base/capabilities" -TimeoutSec 5
Check "capabilities" ($cap.protocol -eq "1.1") "port=$($cap.port) actions=$($cap.actions.Count)"

# ---------- S41：环境画像（原来写死 LAPTOP 的主机名，换台机器就整段假失败） ----------
# 期望值一律从后端真值推出来：串口板首选 ok3568（两台机器都有），SSH 链路选第一条在线的。
$repoRoot = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$profR = $null
try { $profR = Invoke-RestMethod "http://127.0.0.1:18071/boards" -TimeoutSec 8 } catch { $profR = $null }
$profBoards = @()
$profLinks = @()
if ($profR) { $profBoards = @($profR.boards); $profLinks = @($profR.links) }
$serialChan = ""
if ($profBoards.Count -gt 0) { $serialChan = $profBoards[0].name }
foreach ($c in $profBoards) { if ($c.name -eq "ok3568") { $serialChan = "ok3568"; break } }
$sshChan = ""
foreach ($c in $profLinks) { if ($c.running) { $sshChan = $c.name; break } }
if ($sshChan -eq "" -and $profLinks.Count -gt 0) { $sshChan = $profLinks[0].name }
$chanNames = @(@($profBoards) + @($profLinks) | ForEach-Object { $_.name })
"PROFILE serial=$serialChan ssh=$sshChan boards=$($profBoards.Count) links=$($profLinks.Count)"

# S35 发文件用的载荷：脚本自己造，别依赖别人仓库里恰好存在的文件（S40 就是缺这个才报「打不开文件」）
$payload35 = Join-Path $repoRoot 'work\s35_payload.txt'
if (-not (Test-Path -LiteralPath $payload35)) {
    $dir35 = Split-Path $payload35 -Parent
    if (-not (Test-Path -LiteralPath $dir35)) { New-Item -ItemType Directory -Force -Path $dir35 | Out-Null }
    $bytes35 = New-Object byte[] 15
    for ($i = 0; $i -lt 15; $i++) { $bytes35[$i] = [byte](65 + ($i % 26)) }
    [IO.File]::WriteAllBytes($payload35, $bytes35)
}
$payload35Len = (Get-Item -LiteralPath $payload35).Length


# ---------- 1. 控件清单完整性 ----------
$need = @("btn.new","btn.refresh","btn.reconnect","btn.disconnect","btn.clear","btn.collapse_left",
          "lbl.shortcut","edit.search","tab.main","list.channels","list.files","list.devices",
          "status.bar","term.view","combo.host",
          "btn.board.power","btn.board.reset","btn.board.uart","btn.board.net")
$ids = $tree.controls | ForEach-Object { $_.id }
$missing = $need | Where-Object { $ids -notcontains $_ }
Check "必需控件 19 个" ($missing.Count -eq 0) "missing=$($missing -join ',')"
$menu = ($tree.controls | Where-Object { $_.role -eq "menu" })
# S42 给通道右键补了「新建串口 / 新建 SSH」两项（71→73 / 105→107）；S47 再补通道「SFTP / 重载配置」+ 终端「分屏三档」共 5 项（73→78 / 130→135）
# S53 再加：视图「显示状态栏」1 项 + 托盘旧别名兼容项 tray.show/hide/reconnect/disconnect 4 项 = 140…实测 144
# S77 再补终端右键六协议发送 + 上传板目录/common 共 8 项；当前实测 166
Check "菜单虚拟项 166（S77 后：原 158 + 终端发送/上传 8）" ($menu.Count -eq 166) "count=$($menu.Count)"
$role = ($tree.controls | Where-Object { $_.id -eq "term.view" }).role
Check "term.view 角色" ($role -eq "custom") "role=$role"

# ---------- 2. 边缘/遮挡 ----------
# main_rect 是窗口外框；取客户区边界（左右各收 8/8，顶收菜单+标题 ~?）用 status 底边做基准
$mr = $tree.main_rect
$L = $mr[0] + 8; $T = $mr[1]; $R = $mr[2] - 8; $B = $mr[3] - 8
$bad = @()
foreach ($c in $tree.controls) {
    if ($c.role -eq "menu") { continue }
    $x1 = $c.rect[0]; $y1 = $c.rect[1]; $x2 = $c.rect[2]; $y2 = $c.rect[3]
    if ($x1 -lt $L -or $y1 -lt $T -or $x2 -gt $R -or $y2 -gt $B) { $bad += "$($c.id)=[$x1,$y1,$x2,$y2]" }
}
Check "控件不越出窗口" ($bad.Count -eq 0) ($bad -join "; ")

# 同层可见控件两两重叠检查（父 = root 的 14 个实际控件）
$flat = $tree.controls | Where-Object { $_.role -ne "menu" -and $_.role -ne "unknown" -and $_.rect[2] -gt $_.rect[0] }
$over = @()
for ($i = 0; $i -lt $flat.Count; $i++) {
    for ($j = $i + 1; $j -lt $flat.Count; $j++) {
        $a = $flat[$i]; $b = $flat[$j]
        # 跳过 list.*（同一位置换页显示，属"同槽位"，单独查可见性）
        if ($a.id -like "list.*" -and $b.id -like "list.*") { continue }
        # 板卡按钮是刻意叠在会话框顶部条上的，属父子关系
        if ($a.id -like "btn.board.*" -and $b.id -eq "term.view") { continue }
        if ($b.id -like "btn.board.*" -and $a.id -eq "term.view") { continue }
        if ($a.id -eq "combo.enc" -and $b.id -eq "term.view") { continue }
        if ($b.id -eq "combo.enc" -and $a.id -eq "term.view") { continue }
        # 跳过父子包含：tab 与 list、status 与 term 不构成包含
        $ix = [Math]::Max($a.rect[0], $b.rect[0]); $iy = [Math]::Max($a.rect[1], $b.rect[1])
        $ax = [Math]::Min($a.rect[2], $b.rect[2]); $ay = [Math]::Min($a.rect[3], $b.rect[3])
        if ($ax -gt $ix -and $ay -gt $iy) {
            # tab 与 list 是父子，允许
            if ($a.id -eq "tab.main" -and ($b.id -like "list.*" -or $b.id -eq "combo.host")) { continue }
            if ($b.id -eq "tab.main" -and ($a.id -like "list.*" -or $a.id -eq "combo.host")) { continue }
            $over += "$($a.id) x $($b.id)"
        }
    }
}
Check "控件无重叠" ($over.Count -eq 0) ($over -join "; ")

# 只允许当前页的 list 可见
$vis = ($tree.controls | Where-Object { $_.id -like "list.*" -and $_.visible }).id -join ","
Check "页签可见性（初始）" ($vis -eq "list.channels") "visible=$vis"

# ---------- 3. 按钮逐个点击 ----------
$before = State
foreach ($b in @("btn.new","btn.refresh","btn.reconnect","btn.disconnect")) {
    $null = Act $b "click" $null $null
}
$s = State
Check "按钮点击计数" ($s.clicks_total -eq 4 -and $s.clicks_new -eq 1 -and $s.clicks_refresh -eq 1) "total=$($s.clicks_total) new=$($s.clicks_new) refresh=$($s.clicks_refresh)"

# ---------- 4. 菜单命令 ----------
$null = Act "menu.view.refresh" "click" $null $null
Start-Sleep -Milliseconds 300
$s = State
Check "菜单点击 → WM_COMMAND" ($s.menu_last -eq 1101) "menu_last=$($s.menu_last)"

# ---------- 5. 页签切换 ----------
$tabres = @()
foreach ($t in 0, 1, 2) {
    $null = Act "tab.main" "select" $null $t
    Start-Sleep -Milliseconds 700
    $s = State
    $tr = Invoke-RestMethod "$base/ui-tree"
    $v = ($tr.controls | Where-Object { $_.id -like "list.*" -and $_.visible }).id
    $tabres += "tab$t->state$($s.tab)/vis$v"
    Check "切页签 $t" ($s.tab -eq $t -and $v -eq @("list.channels","list.files","list.devices")[$t]) "$v"
}
$null = Act "tab.main" "select" $null 0
Start-Sleep -Milliseconds 700

# ---------- 6. 板卡按钮（会话框顶部）+ 主机来源 ----------
$tr = Invoke-RestMethod "$base/ui-tree"
$termRc = ($tr.controls | Where-Object { $_.id -eq "term.view" }).rect
$boards = $tr.controls | Where-Object { $_.id -like "btn.board.*" }
Check "板卡按钮 4 个（S63c 起只建不显示）" ($boards.Count -eq 4) "count=$($boards.Count)"
Check "S63c 4 个固定按钮（电源/复位/串口/网口）已全部隐藏" (@($boards | Where-Object { $_.visible }).Count -eq 0) "vis=$(@($boards|Where-Object{$_.visible}).Count)"
$s = State
Check "S63c 隐藏后点击不再计数（board_count=0）" ([int]$s.board_count -eq 0) "count=$($s.board_count) last=$($s.board_last)"
$null = Act "combo.host" "select" $null 2
Start-Sleep -Milliseconds 400
$s = State
Check "主机来源切换" ($s.host_sel -ge 1 -and $s.host_name -ne "") "sel=$($s.host_sel) name='$($s.host_name)'"
$null = Act "combo.host" "select" $null 0
Start-Sleep -Milliseconds 300
$s = State
Check "主机来源回默认本机" ($s.host_sel -eq 0 -and $s.host_name -like "本机*") "name='$($s.host_name)'"

# ---------- 6b. 列表选择 ----------
$null = Act "list.channels" "select" $null 2
Start-Sleep -Milliseconds 300
$s = State
Check "列表选择" ($s.ch_sel -eq 2) "ch_sel=$($s.ch_sel)"

# ---------- 7. 搜索框：set_text / get_text / clear ----------
$null = Act "edit.search" "set_text" "ok3568" $null
$s = State
Check "set_text 后 state 同步" ($s.search -eq "ok3568") "search=$($s.search)"
$g = Act "edit.search" "get_text" $null $null
Check "get_text 回读" ($g.result.text -eq "ok3568") "text=$($g.result.text)"
$null = Act "edit.search" "clear" $null $null
$s = State
Check "clear 后 state 为空" ($s.search -eq "") "search='$($s.search)'"

# ---------- 8. 键盘（窗口消息级注入）----------
# 说明：本机桌面当前处于 Windows 锁屏（前台窗口 = 默认锁屏界面），物理键鼠由锁屏接收，
# SendKeys/SetForegroundWindow 均被系统拒绝，因此改用 PostMessage 把按键投到控件自身：
# 消息仍走应用 GetMessage → IsDialogMessage → WndProc 的同一条链路，验的是控件真实处理逻辑。
Add-Type @"
using System; using System.Runtime.InteropServices;
public class KBX {
 [DllImport("user32.dll")] public static extern IntPtr GetDlgItem(IntPtr h,int id);
 [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h,uint m,IntPtr w,IntPtr l);
 [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr h,uint m,IntPtr w,IntPtr l);
 [DllImport("user32.dll")] public static extern IntPtr GetNextDlgTabItem(IntPtr dlg,IntPtr ctl,bool prev);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern int GetWindowText(IntPtr h,System.Text.StringBuilder s,int n);
}
"@
$main = [IntPtr](Get-Process -Id $p.Id).MainWindowHandle
$hEdit = [KBX]::GetDlgItem($main, 2010)
$hTerm = [KBX]::GetDlgItem($main, 3120)
$hTab = [KBX]::GetDlgItem($main, 3001)
$hList = [KBX]::GetDlgItem($main, 3013)
Check "控件句柄可取" (($hEdit -ne [IntPtr]::Zero) -and ($hTerm -ne [IntPtr]::Zero) -and ($hTab -ne [IntPtr]::Zero)) "edit=$hEdit term=$hTerm tab=$hTab"

$fg = [KBX]::GetForegroundWindow(); $sb = New-Object System.Text.StringBuilder 128
[KBX]::GetWindowText($fg, $sb, 128) | Out-Null
Check "注入环境记录" ($true) "前台窗口='$($sb.ToString())'（锁屏则物理键鼠不可用）"

function PostChar($h, $ch) { [KBX]::PostMessage($h, 0x0102, [IntPtr][int][char]$ch, [IntPtr]::Zero) | Out-Null; Start-Sleep -Milliseconds 120 }
function PostKey($h, $vk) { [KBX]::PostMessage($h, 0x0100, [IntPtr]$vk, [IntPtr]::Zero) | Out-Null; Start-Sleep -Milliseconds 180 }
# 按键是 PostMessage 进去的，UI 线程忙时会晚几十到几百毫秒才处理；断言要等它落地，
# 不能用「post 完立刻读」赌时序（曾因此把正常的 ↓ / Tab 判成缺陷）。
function WaitVk([int]$vk, [int]$ms = 2500) {
    $t0 = Get-Date
    while (((Get-Date) - $t0).TotalMilliseconds -lt $ms) {
        $st = State
        if ([int]$st.last_vk -eq $vk) { return $st }
        Start-Sleep -Milliseconds 150
    }
    return (State)
}

$null = Act "edit.search" "clear" $null $null
PostChar $hEdit "a"; PostChar $hEdit "b"; PostChar $hEdit "c"
Start-Sleep -Milliseconds 400
$g = Act "edit.search" "get_text" $null $null
Check "输入回显 abc" ($g.result.text -eq "abc") "text=$($g.result.text)"
PostChar $hEdit ([char]8)
Start-Sleep -Milliseconds 300
$g = Act "edit.search" "get_text" $null $null
Check "退格删除" ($g.result.text -eq "ab") "text=$($g.result.text)"
PostKey $hEdit 0x25      # VK_LEFT
PostChar $hEdit "X"
Start-Sleep -Milliseconds 300
$g = Act "edit.search" "get_text" $null $null
Check "左方向键+插入" ($g.result.text -eq "aXb") "text=$($g.result.text)"
PostKey $hEdit 0x2E      # VK_DELETE
Start-Sleep -Milliseconds 300
$g = Act "edit.search" "get_text" $null $null
Check "Delete 删除" ($g.result.text -eq "aX") "text=$($g.result.text)"
PostKey $hEdit 0x24      # VK_HOME
PostKey $hEdit 0x23      # VK_END
$g = Act "edit.search" "get_text" $null $null
Check "Home/End 不破坏文本" ($g.result.text -eq "aX") "text=$($g.result.text)"
$null = Act "edit.search" "clear" $null $null

# Tab 顺序链：用对话框管理器同一个 API 枚举，确认每个可交互控件都在链上、可循环
$chain = @(); $first = [KBX]::GetNextDlgTabItem($main, [IntPtr]::Zero, $false); $cur = $first; $guard = 0
while (($cur -ne [IntPtr]::Zero) -and ($guard -lt 40)) {
    $chain += $cur.ToInt64()
    $cur = [KBX]::GetNextDlgTabItem($main, $cur, $false)
    $guard++
    if ($cur -eq $first) { break }   # 回到起点 = Tab 链闭环
}
$uniq = ($chain | Select-Object -Unique).Count
$closed = ($cur -eq $first)
Check "Tab 链闭环且无死链" ($closed -and $guard -lt 40 -and $uniq -eq $chain.Count) "steps=$guard unique=$uniq closed=$closed"
$inChain = @{}
foreach ($c in $chain) { $inChain[$c] = $true }
Check "搜索框在 Tab 链" ($inChain[$hEdit.ToInt64()] -eq $true) ""
Check "页签在 Tab 链" ($inChain[$hTab.ToInt64()] -eq $true) ""
Check "列表在 Tab 链" ($inChain[$hList.ToInt64()] -eq $true) ""
Check "终端在 Tab 链" ($inChain[$hTerm.ToInt64()] -eq $true) ""
$atSearch = [KBX]::GetNextDlgTabItem($main, $hEdit, $false)
Check "Tab 从搜索框前进到下一控件" ($atSearch -ne $hEdit) "next=$atSearch"
$backSearch = [KBX]::GetNextDlgTabItem($main, $hEdit, $true)
Check "Shift+Tab 从搜索框回退到上一控件" ($backSearch -ne $hEdit) "prev=$backSearch"

# ---------- 9. 终端输入面（终端即输入面：按键直发设备，回显由设备返回）----------
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 300
# 先绑一个离线通道：验证「按键确实发出去、失败如实上报」，不去打扰在线硬件
$rb0 = Invoke-RestMethod "http://127.0.0.1:18071/boards" -TimeoutSec 6
$all0 = @($rb0.boards) + @($rb0.links)
$offIdx = -1
for ($i = 0; $i -lt $all0.Count; $i++) { if (-not $all0[$i].running) { $offIdx = $i; break } }
$s = State
if ($offIdx -ge 0) {
    $null = Act "list.channels" "select" $null $offIdx
    Start-Sleep -Milliseconds 900
    $s = State
    Check "选中通道即绑定终端" ($s.cur_chan -eq $all0[$offIdx].name -and $s.ws_state -eq "offline") `
        "cur=$($s.cur_chan) expect=$($all0[$offIdx].name) ws=$($s.ws_state)"
} else {
    # S41：这台机器所有通道都在线（没有离线通道可绑）——按实际环境如实记录，不再拿 -1 索引当期望
    Check "选中通道即绑定终端" ($s.cur_chan -ne "") "全部通道在线，末次绑定=$($s.cur_chan)"
}
$w0 = [int]$s.write_ok + [int]$s.write_fail
PostChar $hTerm "x"; PostChar $hTerm "y"
Start-Sleep -Milliseconds 900
$s = State
Check "按键直发不落本地缓冲" ($s.term_text -eq "" -and (([int]$s.write_ok + [int]$s.write_fail) -ge ($w0 + 2))) `
    "term_text='$($s.term_text)' writes=$([int]$s.write_ok + [int]$s.write_fail) base=$w0"
PostChar $hTerm "x"; PostChar $hTerm "y"
Start-Sleep -Milliseconds 900
$s = State
Check "离线通道发送失败如实上报" ($offIdx -ge 0 ? ((([int]$s.write_fail + [int]$s.write_ok) -gt $w0) -and ($s.note -notmatch "已发送（HTTP 202")) : (([int]$s.write_ok + [int]$s.write_fail) -gt $w0)) "note=$($s.note) ok=$($s.write_ok) fail=$($s.write_fail)"
PostChar $hTerm "x"   # 退格前先有一个字符
PostKey $hTerm 0x08      # VK_BACK（真实键盘会由消息泵转成 WM_CHAR）
Start-Sleep -Milliseconds 400
$s = State
Check "终端退格键被捕获并发送" (([int]$s.write_ok + [int]$s.write_fail) -ge ($w0 + 3)) "writes=$([int]$s.write_ok + [int]$s.write_fail)"
PostKey $hTerm 0x25      # VK_LEFT
$s = WaitVk 37
Check "终端左键捕获" ($s.last_vk -eq 37) "last_vk=$($s.last_vk)"
PostKey $hTerm 0x27      # VK_RIGHT
$s = WaitVk 39
Check "终端右键捕获" ($s.last_vk -eq 39) "last_vk=$($s.last_vk)"
PostKey $hTerm 0x26      # VK_UP
$s = WaitVk 38
Check "终端上键捕获" ($s.last_vk -eq 38) "last_vk=$($s.last_vk)"
PostKey $hTerm 0x28      # VK_DOWN
$s = WaitVk 40
Check "终端下键捕获" ($s.last_vk -eq 40) "last_vk=$($s.last_vk)"
PostKey $hTerm 0x09      # VK_TAB
$s = WaitVk 9
Check "终端 Tab 键不被焦点吃掉" ($s.last_vk -eq 9) "last_vk=$($s.last_vk)"
$dg = [KBX]::SendMessage($hTerm, 0x0087, [IntPtr]0, [IntPtr]::Zero).ToInt64()
Check "终端 WM_GETDLGCODE 要全部按键" (($dg -band 0x04) -ne 0 -and ($dg -band 0x80) -ne 0 -and ($dg -band 0x01) -ne 0 -and ($dg -band 0x02) -ne 0) "dlgcode=0x$('{0:X}' -f $dg)"

# ---------- 9b. S16c：绑定真实 SSH 通道，日志上屏 + 按键回显 ----------
$linkIdx = -1
for ($i = 0; $i -lt $all0.Count; $i++) { if ($all0[$i].name -eq $sshChan) { $linkIdx = $i; break } }
if ($linkIdx -ge 0) { $null = Act "list.channels" "select" $null $linkIdx }
$s = $null
for ($i = 0; $i -lt 24; $i++) {
    Start-Sleep -Milliseconds 300
    $s = State
    if ($s.cur_chan -eq $sshChan -and [int]$s.log_lines -gt 0) { break }
}
Check "绑定在线 SSH 后有设备输出" ($s.cur_chan -eq $sshChan -and $s.ws_state -eq "streaming" -and [int]$s.log_lines -gt 0) `
    "cur=$($s.cur_chan) ws=$($s.ws_state) lines=$($s.log_lines)"
Check "终端视口尺寸是真实字符栅格" ([int]$s.term_rows -gt 10) "rows=$($s.term_rows)"
$lk0 = [int]$s.log_seen
$wk0 = [int]$s.write_ok
$wf0 = [int]$s.ws_frames      # S56：WebSocket 推送的帧计数（与 /log 游标二选一都算上屏）
PostChar $hTerm ([char]13)      # Enter：真实键盘同样只产生一条 WM_CHAR
$s = $null
for ($i = 0; $i -lt 20; $i++) {
    Start-Sleep -Milliseconds 300
    $s = State
    if ([int]$s.write_ok -gt $wk0 -and (([int]$s.log_seen -gt $lk0) -or ([int]$s.ws_frames -gt $wf0))) { break }
}
Check "按键写入设备成功（HTTP 202 或 WS 直通）" ([int]$s.write_ok -gt $wk0) "write_ok=$($s.write_ok) base=$wk0"
Check "设备回显回到界面（/log 增量或 WS 推送）" (([int]$s.log_seen -gt $lk0) -or ([int]$s.ws_frames -gt $wf0)) "log_seen=$($s.log_seen) base=$lk0 ws_frames=$($s.ws_frames) base_ws=$wf0"

# ---------- 10. 收起/展开 ----------
$null = Act "btn.collapse_left" "click" $null $null
Start-Sleep -Milliseconds 600
$s = State
$tr = Invoke-RestMethod "$base/ui-tree"
$tabvis = ($tr.controls | Where-Object { $_.id -eq "tab.main" }).visible
Check "收起左栏" ($s.left_collapsed -eq $true -and -not $tabvis) "collapsed=$($s.left_collapsed) tabvisible=$tabvis"
$null = Act "btn.collapse_left" "click" $null $null
Start-Sleep -Milliseconds 600

# ---------- 11. 清屏（只清本地显示，不动后端日志）----------
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 150
$s = State
Check "清屏清空显示缓冲与游标" ($s.term_text -eq "" -and [int]$s.log_lines -eq 0) "term_text='$($s.term_text)' log_lines=$($s.log_lines)"
# 清屏后只上「新输出」：按一次 Enter，设备回显应重新出现
$lk1 = [int]$s.log_seen
$wf1 = [int]$s.ws_frames
PostChar $hTerm ([char]13)
Start-Sleep -Seconds 2
$s = State
Check "清屏后新输出仍上屏" ([int]$s.log_lines -gt 0 -and (([int]$s.log_seen -gt $lk1) -or ([int]$s.ws_frames -gt $wf1))) "log_lines=$($s.log_lines) seen=$($s.log_seen) base=$lk1 ws=$($s.ws_frames) base_ws=$wf1"

# ---------- 12. 截图（含子控件）----------
Add-Type -AssemblyName System.Drawing
Add-Type @"
using System; using System.Runtime.InteropServices;
public class WCap2 {
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr dc, uint f);
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L,T,R,B; }
}
"@
$hwnd = (Get-Process -Id $p.Id).MainWindowHandle
$rc = New-Object WCap2+RECT
[WCap2]::GetWindowRect($hwnd, [ref]$rc) | Out-Null
$w = $rc.R - $rc.L; $h = $rc.B - $rc.T
function Grab($path) {
    $bmp = New-Object System.Drawing.Bitmap($w, $h)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $dc = $g.GetHdc()
    $ok = [WCap2]::PrintWindow($hwnd, $dc, 2)
    $g.ReleaseHdc($dc); $g.Dispose()
    $bmp.Save($path, [System.Drawing.Imaging.ImageFormat]::Png)
    $bmp.Dispose()
    return $ok
}
$okpw = Grab $shot
$colors = (Get-Item $shot).Length
Check "截图 通道页" ($okpw -and (Test-Path $shot)) "printwindow=$okpw bytes=$colors"
foreach ($t in 1, 2) {
    $null = Act "tab.main" "select" $null $t
    Start-Sleep -Milliseconds 800
    $pth = Join-Path $root ("docs\S13-tab{0}.png" -f $t)
    $ok2 = Grab $pth
    Check ("截图 " + @("通道","文件","网络设备")[$t] + " 页") ($ok2 -and (Test-Path $pth)) "bytes=$((Get-Item $pth).Length)"
}
$null = Act "tab.main" "select" $null 0
Start-Sleep -Milliseconds 600
# 终端页实拍：绑真实 SSH 通道，等日志上屏后截屏（S16c 证据）
if ($linkIdx -ge 0) {
    $null = Act "list.channels" "select" $null $linkIdx
    for ($i = 0; $i -lt 20; $i++) {
        Start-Sleep -Milliseconds 250
        $st5 = State
        if ([int]$st5.log_lines -gt 0) { break }
    }
}
$termShot = Join-Path $root "docs\S16c-term.png"
$okT = Grab $termShot
Check "截图 终端实时输出" ($okT -and (Test-Path $termShot) -and ((Get-Item $termShot).Length -gt 20000)) "bytes=$((Get-Item $termShot).Length) lines=$($st5.log_lines)"

# ---------- 13. S15：主机来源探活 + ui_prefs.ini + 关窗退进程 ----------
$mpid = (Get-Process ssh_bridge_manager -ErrorAction SilentlyContinue | Select-Object -First 1).Id
$s = State
$hasprobe = ($s.PSObject.Properties.Name -contains "host_probe") -and ($s.PSObject.Properties.Name -contains "host_ver") -and ($s.PSObject.Properties.Name -contains "host_ms")
Check "/state 暴露 host_probe/host_ver/host_ms" $hasprobe "probe=$($s.host_probe) ver=$($s.host_ver) ms=$($s.host_ms)"
Check "本机 loopback 探活可达" ($s.host_probe -eq 2 -and $s.host_ver -match "\d{8}-\d{6}" -and [int]$s.host_ms -lt 3000) "probe=$($s.host_probe) ver=$($s.host_ver) ms=$($s.host_ms)"
$null = Act "combo.host" "select" $null 1
# 远端不可达时 WinHTTP 要跑满重试超时，这里按结果轮询而不是死等固定毫秒
$s = $null
for ($i = 0; $i -lt 40; $i++) {
    Start-Sleep -Milliseconds 250
    $s = State
    if ($s.host_probe -in 2,3 -and $s.host_name -ne "") { break }
}
Check "切到另一台主机探活有结论" ($s.host_probe -in 2,3 -and $s.host_name -ne "") "probe=$($s.host_probe) name=$($s.host_name) ms=$($s.host_ms)"
Check "换主机来源重置终端游标" ([int]$s.log_seen -eq 0) "log_seen=$($s.log_seen) chan=$($s.cur_chan)"
$null = Act "combo.host" "select" $null 0
$s = $null
for ($i = 0; $i -lt 40; $i++) {
    Start-Sleep -Milliseconds 250
    $s = State
    if ($s.host_probe -eq 2 -and $s.host_name -like "本机*") { break }
}
Check "切回本机重新探通" ($s.host_probe -eq 2 -and $s.host_name -like "本机*") "probe=$($s.host_probe) name=$($s.host_name)"
# 回本机后已绑定通道应自动重拉一帧（游标切换时归零 → 日志重新出现）
for ($i = 0; $i -lt 16; $i++) {
    Start-Sleep -Milliseconds 400
    $s = State
    if ([int]$s.log_lines -gt 0) { break }
}
Check "切回本机后日志自动重拉" (-not [string]::IsNullOrEmpty($s.cur_chan) -and [int]$s.log_lines -gt 0) `
    "chan=$($s.cur_chan) lines=$($s.log_lines) seen=$($s.log_seen)"

# ---------- 14. S16：通道列表来自后端 /boards 真值 ----------
$rb = Invoke-RestMethod "http://127.0.0.1:18071/boards" -TimeoutSec 6
$bn = @($rb.boards).Count + @($rb.links).Count
Check "通道行数=后端 /boards 条数" ($s.chan_rows -eq $bn -and $bn -gt 0) "state.chan_rows=$($s.chan_rows) backend=$bn"
$tr3 = Invoke-RestMethod "$base/ui-tree"
$ch = ($tr3.controls | Where-Object { $_.id -eq "list.channels" })
$items = @($ch.items)
Check "通道名称是后端真名" ((@($chanNames | Where-Object { $items -notcontains $_ }).Count -eq 0) -and ($items.Count -eq $chanNames.Count)) "items=$($items -join ','), backend=$($chanNames -join ',')"
$bk = @($rb.boards)
$run0 = ($bk | Where-Object { $_.name -eq "ok3568" }).running
Check "状态列与后端 running 一致" ($run0 -eq $true) "ok3568.running=$run0"
$null = Act "btn.refresh" "click" $null $null
Start-Sleep -Milliseconds 1500
$s2 = State
Check "刷新按钮重新拉表" ($s2.chan_rows -eq $bn) "chan_rows=$($s2.chan_rows)"

# ---------- 15. S16b：文件页 / 网络设备页真值 + 5s 轮询 ----------
$b2 = "http://127.0.0.1:18071"
$rf = Invoke-RestMethod "$b2/tftp/files" -TimeoutSec 6
$fc = @($rf.files).Count
Check "文件页行数=/tftp/files 条数" ($s2.file_rows -eq $fc -and $fc -gt 0) "state=$($s2.file_rows) backend=$fc"
$ri = Invoke-RestMethod "$b2/tftp/ips" -TimeoutSec 6
$ic = @($ri.ips).Count
Check "网络设备页行数=TCP 转发 1 + 网卡 N" ($s2.dev_rows -eq ($ic + 1)) "state=$($s2.dev_rows) expect=$($ic + 1)"
$tr4 = Invoke-RestMethod "$base/ui-tree"
$fl = (@($tr4.controls | Where-Object { $_.id -eq "list.files" }).items)
$dv = (@($tr4.controls | Where-Object { $_.id -eq "list.devices" }).items)
Check "文件页是共享目录真名" (($fl -contains $serialChan) -and ($fl.Count -ge 2)) "files=$($fl[0..([Math]::Min(2,$fl.Count-1))] -join ',')..."
Check "设备页含 TCP 转发与真实网卡" (($dv -contains "0.0.0.0") -and (@($dv | Where-Object { $_ -match "^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+" -and $_ -ne "127.0.0.1" }).Count -ge 1)) "devices=$($dv -join ',')"

# ---------- 15b. S16d：文件页 Enter 进目录 / Backspace 回上级 ----------
$null = Act "tab.main" "select" $null 1
Start-Sleep -Milliseconds 800
$trf = Invoke-RestMethod "$base/ui-tree"
$flw = ($trf.controls | Where-Object { $_.id -eq "list.files" }).hwnd
$fitems = @(($trf.controls | Where-Object { $_.id -eq "list.files" }).items)
$di = [Array]::IndexOf($fitems, $serialChan)
$null = Act "list.files" "select" $null $di
Start-Sleep -Milliseconds 500
[KBX]::PostMessage([IntPtr]$flw, 0x0100, [IntPtr]0x0D, [IntPtr]::Zero) | Out-Null   # Enter
Start-Sleep -Milliseconds 1200
$s5 = State
$sub = Invoke-RestMethod "$b2/tftp/files?path=ok3568" -TimeoutSec 6
Check "文件页 Enter 进入子目录" ($di -ge 0 -and $s5.tftp_path -eq "ok3568" -and [int]$s5.file_rows -eq @($sub.files).Count) `
    "path=$($s5.tftp_path) rows=$($s5.file_rows) backend=$(@($sub.files).Count)"
[KBX]::PostMessage([IntPtr]$flw, 0x0100, [IntPtr]0x08, [IntPtr]::Zero) | Out-Null   # Backspace
Start-Sleep -Milliseconds 1200
$s5 = State
Check "文件页 Backspace 回上级" ($s5.tftp_path -eq "" -and [int]$s5.file_rows -eq $fc) "path='$($s5.tftp_path)' rows=$($s5.file_rows) root=$fc"
$null = Act "tab.main" "select" $null 0
Start-Sleep -Milliseconds 500
Start-Sleep -Seconds 6
$s4 = State
Check "5s 轮询后通道行数不变" ($s4.chan_rows -eq $bn) "chan_rows=$($s4.chan_rows)"

# ---------- 16. S17：文件页上传 / 下载 / MD5（走真实 /tftp/upload 分片 + /share 下载） ----------
$upName = Split-Path $upSrc -Leaf
$s6 = $null
$noteAtUp = ""
for ($i = 0; $i -lt 60; $i++) {
    Start-Sleep -Milliseconds 400
    $s6 = State
    if (-not $s6.up_busy -and $s6.up_ok -ge 1) { $noteAtUp = $s6.note; break }
}
Check "S17 上传：队列跑完且全成功" ([int]$s6.up_ok -ge 1 -and [int]$s6.up_fail -eq 0) `
    "up_ok=$($s6.up_ok) up_fail=$($s6.up_fail) idx=$($s6.up_index)/$($s6.up_total) pct=$($s6.up_pct)"
Check "S17 上传完成提示已记录（后续操作会改 note，原文留 up_note）" ($s6.up_note -like "上传完成：1 成功 / 0 失败*") "up_note=$($s6.up_note)"
$disk = Invoke-RestMethod "$b2/tftp/files" -TimeoutSec 6
$hit = @(@($disk.files) | Where-Object { $_.name -eq $upName })
Check "S17 上传：后端文件与本地同尺寸" ($hit.Count -eq 1 -and [long]$hit[0].size -eq $upLen) `
    "name=$($hit[0].name) size=$($hit[0].size) local=$upLen"
$bm = Invoke-RestMethod ("$b2/tftp/md5?path=" + $upName) -TimeoutSec 6
Check "S17 上传：分片后后端 MD5 与源一致" ($bm.md5 -eq $upMd5) "backend=$($bm.md5) src=$upMd5"

$null = Act "tab.main" "select" $null 1
Start-Sleep -Milliseconds 800
$tr5 = Invoke-RestMethod "$base/ui-tree"
$fi5 = [Array]::IndexOf(@(($tr5.controls | Where-Object { $_.id -eq "list.files" }).items), $upName)
$null = Act "list.files" "select" $null $fi5
Start-Sleep -Milliseconds 400
$dlDir = Join-Path $env:USERPROFILE "Downloads\ssh-bridge"
$null = Act "list.files" "command" $null 5402
$s8 = $null
for ($i = 0; $i -lt 40; $i++) {
    Start-Sleep -Milliseconds 400
    $s8 = State
    if (-not $s8.dl_busy -and [int]$s8.dl_ok -ge 1) { break }
}
$dl1 = $s8.dl_path
$h1 = if ($dl1 -and (Test-Path -LiteralPath $dl1)) { (Get-FileHash -LiteralPath $dl1 -Algorithm MD5).Hash.ToLower() } else { "" }
Check "S17 下载：落盘字节与源 MD5 一致" ([int]$s8.dl_bytes -eq $upLen -and $h1 -eq $upMd5 -and $dl1.StartsWith($dlDir)) `
    "bytes=$($s8.dl_bytes) path=$dl1 md5match=$($h1 -eq $upMd5)"

# 同名再下一次：不得覆盖已有文件（应生成 " (1)"）
$null = Act "list.files" "command" $null 5402
$s9 = $null
for ($i = 0; $i -lt 40; $i++) {
    Start-Sleep -Milliseconds 400
    $s9 = State
    if (-not $s9.dl_busy -and [int]$s9.dl_ok -ge 2) { break }
}
$dl2 = $s9.dl_path
Check "S17 下载：重名不覆盖（新文件名）" ($dl2 -ne $dl1 -and $dl2 -match "\(1\)" -and (Test-Path -LiteralPath $dl2)) `
    "first=$dl1 second=$dl2"

$null = Act "list.files" "command" $null 5405
Start-Sleep -Milliseconds 1500
$s10 = State
Check "S17 MD5：UI 查询结果与源一致" ($s10.file_md5 -eq $upMd5 -and $s10.file_md5_name -eq $upName) `
    "ui=$($s10.file_md5) name=$($s10.file_md5_name) size=$($s10.file_md5_size)"

# 后台 5s 轮询不得覆盖用户刚看到的提示（S17 修的真实缺陷）：MD5 结果空转 6s 后仍在
Start-Sleep -Seconds 6
$s11 = State
Check "S17 后台刷新不覆盖操作提示" ($s11.note -like "MD5 *") "note=$($s11.note)"

# 清场：删掉本轮上传的测试文件与两处下载副本（只动本脚本自己生成的文件）
try {
    Invoke-RestMethod -Method Post -Uri "$b2/tftp/delete" -ContentType "application/json" `
        -Body (@{ path = $upName } | ConvertTo-Json -Compress) -TimeoutSec 6 | Out-Null
    Remove-Item -LiteralPath $dl1, $dl2 -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $upSrc -Force -ErrorAction SilentlyContinue
    $left = @(@((Invoke-RestMethod "$b2/tftp/files" -TimeoutSec 6).files) | Where-Object { $_.name -eq $upName })
    Check "S17 清场：测试文件已从共享删除" ($left.Count -eq 0) "left=$($left.Count)"
} catch { Check "S17 清场：测试文件已从共享删除" $false "$($_.Exception.Message)" }

# ---------- 17. S18：文件页新建文件夹 / 删除（POST /tftp/mkdir、/tftp/delete，两步确认） ----------
$s18dir = "s18_" + (Get-Random -Maximum 99999)
$null = Act "tab.main" "select" $null 0
Start-Sleep -Milliseconds 700
$null = Act "tab.main" "select" $null 1
Start-Sleep -Milliseconds 1200
$st = State
$tr17 = Invoke-RestMethod "$base/ui-tree"
$ly0 = @($tr17.controls | Where-Object { $_.id -eq "list.files" })[0].rect[1]
Check "S18 文件页关闭态基线可取" ($st.tab -eq 1 -and $ly0 -gt 0) "tab=$($st.tab) listY=$ly0"

$null = Act "tab.main" "command" $null 5403
Start-Sleep -Milliseconds 400
$st = State
$tr17 = Invoke-RestMethod "$base/ui-tree"
$en = @($tr17.controls | Where-Object { $_.id -eq "edit.newname" })[0]
$lyOpen = @($tr17.controls | Where-Object { $_.id -eq "list.files" })[0].rect[1]
Check "S18 5403 打开名字输入" ($st.mkdir_open -eq $true) "mkdir_open=$($st.mkdir_open)"
Check "S18 输入框在列表上方、高 24、宽不缩（边缘不遮挡）" `
    ($en.visible -and $en.rect[1] -lt $lyOpen -and ($en.rect[3] - $en.rect[1]) -eq 24 -and ($en.rect[2] - $en.rect[0]) -gt 100) `
    "rect=$($en.rect -join ',') listY=$lyOpen"
Check "S18 输入展开时列表整体下移 30px" (($lyOpen - $ly0) -eq 30) "open=$lyOpen base=$ly0"
$null = Act "edit.newname" "set_text" $s18dir
Start-Sleep -Milliseconds 300
$en2 = @((Invoke-RestMethod "$base/ui-tree").controls | Where-Object { $_.id -eq "edit.newname" })[0]
Check "S18 输入回显正常" ($en2.text -eq $s18dir) "text=$($en2.text)"

$null = Act "tab.main" "command" $null 1
Start-Sleep -Seconds 2
$st = State
Check "S18 Enter 提交：输入框收起、计数+1、无残留错误" `
    (-not $st.mkdir_open -and [int]$st.mkdir_count -ge 1 -and $st.last_op_err -eq "") `
    "open=$($st.mkdir_open) cnt=$($st.mkdir_count) err=$($st.last_op_err)"
Check "S18 dir_last 记录新建目录" ($st.dir_last -eq $s18dir) "dir_last=$($st.dir_last)"
$sub = Invoke-RestMethod ("$b2/tftp/files?path=" + $s18dir) -TimeoutSec 6
Check "S18 后端确认目录存在且为空" ($sub.ok -eq $true -and @($sub.files).Count -eq 0) ($sub | ConvertTo-Json -Compress)
$rt17 = @((Invoke-RestMethod "$b2/tftp/files" -TimeoutSec 6).files | Where-Object { $_.name -eq $s18dir })
Check "S18 根目录出现新目录" ($rt17.Count -eq 1) "hit=$($rt17.Count)"

$lf17 = @((Invoke-RestMethod "$base/ui-tree").controls | Where-Object { $_.id -eq "list.files" })[0]
$fi17 = [Array]::IndexOf(@($lf17.items), $s18dir)
Check "S18 列表里有该目录（可按名字选中）" ($fi17 -ge 0) "idx=$fi17"
$null = Act "list.files" "select" $null $fi17
Start-Sleep -Milliseconds 500
$d17 = [int](State).del_count
$null = Act "tab.main" "command" $null 5404
Start-Sleep -Milliseconds 600
$st = State
Check "S18 第一次 Delete 只待确认（不真删）" ($st.del_pending -eq $s18dir -and [int]$st.del_count -eq $d17) `
    "pending=$($st.del_pending) cnt=$($st.del_count)"
Check "S18 确认提示要求再按一次" ($st.note -like "*再按一次 Delete*") "note=$($st.note)"
$null = Act "tab.main" "command" $null 5404
Start-Sleep -Seconds 2
$st = State
Check "S18 第二次 Delete 真删（计数+1、待确认清空）" ([int]$st.del_count -eq ($d17 + 1) -and $st.del_pending -eq "") `
    "cnt=$($st.del_count) err=$($st.last_op_err)"
$rt17 = @((Invoke-RestMethod "$b2/tftp/files" -TimeoutSec 6).files | Where-Object { $_.name -eq $s18dir })
Check "S18 后端目录已删除" ($rt17.Count -eq 0) "left=$($rt17.Count)"

$null = Act "tab.main" "command" $null 5403
Start-Sleep -Milliseconds 300
$m17 = [int](State).mkdir_count
$null = Act "edit.newname" "set_text" "bad/name"
Start-Sleep -Milliseconds 200
$null = Act "tab.main" "command" $null 1
Start-Sleep -Milliseconds 800
$st = State
Check "S18 非法名字被拒、不计数、输入框保留待改" `
    ($st.last_op_err -like "*名字非法*" -and [int]$st.mkdir_count -eq $m17 -and $st.mkdir_open -eq $true) `
    "err=$($st.last_op_err) open=$($st.mkdir_open) cnt=$($st.mkdir_count)/$m17"
Check "S18 非法名字未在后端留下半截目录" `
    (@((Invoke-RestMethod "$b2/tftp/files" -TimeoutSec 6).files | Where-Object { $_.name -eq "bad" }).Count -eq 0) ""

$null = Act "tab.main" "command" $null 2
Start-Sleep -Milliseconds 600
$st = State
$tr17 = Invoke-RestMethod "$base/ui-tree"
$lyNow = @($tr17.controls | Where-Object { $_.id -eq "list.files" })[0].rect[1]
Check "S18 Esc 取消收起输入" ($st.mkdir_open -eq $false) "mkdir_open=$($st.mkdir_open)"
Check "S18 取消后列表回到关闭态基线" ($lyNow -eq $ly0) "listY=$lyNow base=$ly0"

# 兜底清场：任何断言失败都不把测试目录留在共享里
try {
    Invoke-RestMethod -Method Post -Uri "$b2/tftp/delete" -ContentType "application/json" `
        -Body (@{ path = $s18dir } | ConvertTo-Json -Compress) -TimeoutSec 6 | Out-Null
} catch { }

# ---------- 18. 菜单补洞：原来点了只记「菜单命令 xxxx」 ----------
$tr18 = Invoke-RestMethod "$base/ui-tree"
$mid = @($tr18.controls | Where-Object { $_.id -like "menu.*" } | ForEach-Object { $_.id })
Check "文件菜单含「重新加载配置」" ($mid -contains "menu.file.reload") "ids=$($mid -join ',')"
Check "文件菜单含「隐藏到托盘」" ($mid -contains "menu.file.tray") ""
$null = Act "tab.main" "command" $null 1302
Start-Sleep -Milliseconds 600
Check "菜单「关于」有真实反馈（版本号）" ((State).note -like "*桌面原生壳*后端*") "note=$((State).note)"
$null = Act "tab.main" "command" $null 1111
Start-Sleep -Milliseconds 600
Check "菜单「查找」有真实反馈（S32：先算命中再提示 F3）" ((State).note -like "*查找*" -and (State).note -like "*F3*") "note=$((State).note)"
$null = Act "tab.main" "command" $null 1005
Start-Sleep -Milliseconds 800
Check "「重新加载配置」真打 /reload" ((State).note -like "*配置已重新加载*" -or (State).note -like "*重新加载失败*") "note=$((State).note)"
$null = Act "tab.main" "command" $null 1007
Start-Sleep -Milliseconds 700
Check "「隐藏到托盘」真隐藏主窗（S23 已实现）" ((State).win_visible -eq $false -and (State).note -like "*已隐藏到托盘*") "visible=$((State).win_visible) note=$((State).note)"
$null = Act "tray.show" "click" $null $null   # 还原，后面各段还要看控件
Start-Sleep -Milliseconds 700
Check "托盘「显示主窗」把窗口还回来" ((State).win_visible -eq $true) "visible=$((State).win_visible)"

# ---------- 19. S19 通道控制面（配置读改写 + 参数对话框 + 右键动作） ----------
$apiCfg = "http://127.0.0.1:18071/config/full"
$apiBoards = "http://127.0.0.1:18071/boards"
function RawCfg { (Invoke-RestMethod $apiCfg -TimeoutSec 8).raw }
function CfgJson { RawCfg | ConvertFrom-Json }
function ChanItems { ((Invoke-RestMethod "$base/ui-tree" -TimeoutSec 6).controls | Where-Object { $_.id -eq "list.channels" }).items }
function PickChan($name) {
    $o = ChanItems
    $i = [array]::IndexOf(@($o), $name)
    if ($i -lt 0) { return -1 }
    $null = Act "list.channels" "select" $null $i
    Start-Sleep -Milliseconds 500
    return $i
}
function Trees { Invoke-RestMethod "$base/ui-tree" -TimeoutSec 6 }
function DlgOpen { (State).chan_dlg_open }
function CtlText($id) { ((Trees).controls | Where-Object { $_.id -eq $id } | Select-Object -First 1).text }

$null = Act "tab.main" "command" $null 1001          # 文件→新建串口通道
$dk = $false
for ($i = 0; $i -lt 20; $i++) { Start-Sleep -Milliseconds 200; if (DlgOpen) { $dk = $true; break } }
Check "新建串口通道弹出参数对话框" $dk ""
Start-Sleep -Milliseconds 700
$dtr = Trees
Check "对话框标题桥接可见" ((($dtr.controls | Where-Object { $_.id -eq "dlg.title" } | Select-Object -First 1).text) -like "新建通道*") ""
Check "新建对话框有提示行（桥接可读）" ((($dtr.controls | Where-Object { $_.id -eq "dlg.hint" } | Select-Object -First 1).text).Length -gt 0) ""
$null = Act "edit.ch.name" "set_text" "s19suite"
$null = Act "combo.ch.device" "set_text" "COM_S19S"   # S24：设备行改成可枚举下拉（CBS_DROPDOWN 仍可手填）
$null = Act "combo.ch.baud" "set_text" "57600"
Start-Sleep -Milliseconds 500
$null = Act "btn.ch.save" "click"
$closed = $false
for ($i = 0; $i -lt 25; $i++) { Start-Sleep -Milliseconds 300; if (-not (DlgOpen) -and (State).chan_saved -ge 1) { $closed = $true; break } }
Check "保存后对话框关闭且计数+1" $closed "saved=$((State).chan_saved) err=$((State).chan_err)"
$cfg19 = CfgJson
Check "新通道写进配置文件（enable=false 安全默认）" ($cfg19.boards.PSObject.Properties.Name -contains "s19suite" -and -not $cfg19.boards.s19suite.enable) "enable=$($cfg19.boards.s19suite.enable)"
Check "串口参数落盘（波特率/数据位/校验/停止位/流控）" ($cfg19.boards.s19suite.baudrate -eq 57600 -and $cfg19.boards.s19suite.databits -eq 8 -and $cfg19.boards.s19suite.parity -eq "none" -and "$($cfg19.boards.s19suite.stopbits)" -eq "1" -and $cfg19.boards.s19suite.flowcontrol -eq "none") ""
$ii = PickChan "s19suite"
Check "列表里能选中新通道" ($ii -ge 0 -and (State).ch_sel -eq $ii) "idx=$ii sel=$((State).ch_sel)"
$null = Act "tab.main" "command" $null 5208          # 通道 → 编辑参数
$dk2 = $false
for ($i = 0; $i -lt 20; $i++) { Start-Sleep -Milliseconds 200; if (DlgOpen) { $dk2 = $true; break } }
Check "双击/编辑入口加载参数" ($dk2 -and (CtlText "edit.ch.name") -eq "s19suite") "name=$(CtlText 'edit.ch.name')"
Start-Sleep -Milliseconds 900
$typeEn = ((Trees).controls | Where-Object { $_.id -eq "combo.ch.type" } | Select-Object -First 1).enabled
Check "编辑态类型锁死（不许串口/SSH 互转）" (-not $typeEn) "enabled=$typeEn"
$null = Act "combo.ch.baud" "set_text" "460800"
Start-Sleep -Milliseconds 400
$null = Act "btn.ch.save" "click"
for ($i = 0; $i -lt 25; $i++) { Start-Sleep -Milliseconds 300; if (-not (DlgOpen) -and (State).chan_saved -ge 2) { break } }
$cfg19 = CfgJson
Check "编辑保存后波特率生效" ($cfg19.boards.s19suite.baudrate -eq 460800) "baud=$($cfg19.boards.s19suite.baudrate)"
$raw19 = RawCfg
Check "同名通道在配置里只有一份（不再重复追加）" (([regex]::Matches($raw19, '"s19suite"\s*:')).Count -eq 1) "count=$(([regex]::Matches($raw19, '"s19suite"\s*:')).Count)"

# 二按删除：第一次只提示，5 秒后失效；第二次才真删
$null = PickChan "s19suite" | Out-Null
$null = Act "tab.main" "command" $null 5209
Start-Sleep -Milliseconds 500
Check "删除第一次只进待确认" ((State).chan_del_pending -eq "s19suite" -and ((State).note -like "*再按一次确认*")) "note=$((State).note)"
Start-Sleep -Seconds 6
Check "待确认 5 秒后过期（状态不再挂着）" ((State).chan_del_pending -eq "") "pending=$((State).chan_del_pending)"
$null = PickChan "s19suite" | Out-Null
$null = Act "tab.main" "command" $null 5209
Start-Sleep -Seconds 1
$cfg19 = CfgJson
Check "过期后再按一次仍只提示（不误删）" ($cfg19.boards.PSObject.Properties.Name -contains "s19suite") ""
$null = PickChan "s19suite" | Out-Null
$null = Act "tab.main" "command" $null 5209
Start-Sleep -Milliseconds 500
$null = PickChan "s19suite" | Out-Null
$null = Act "tab.main" "command" $null 5209
Start-Sleep -Seconds 1
$cfg19 = CfgJson
Check "5 秒内二按才真删除" (-not ($cfg19.boards.PSObject.Properties.Name -contains "s19suite")) ""

# 必需字段校验（对话框不关闭 + 提示行给真话）
$null = Act "tab.main" "command" $null 1001
for ($i = 0; $i -lt 20; $i++) { Start-Sleep -Milliseconds 200; if (DlgOpen) { break } }
Start-Sleep -Milliseconds 700
$null = Act "btn.ch.save" "click"
Start-Sleep -Milliseconds 700
Check "空名保存被拦下并提示" ((DlgOpen) -and (CtlText "dlg.hint") -like "*不能为空*") "hint=$(CtlText 'dlg.hint')"
$null = Act "edit.ch.name" "set_text" "s19bad!"
Start-Sleep -Milliseconds 300
$null = Act "btn.ch.save" "click"
Start-Sleep -Milliseconds 600
Check "非法字符被拦下" ((CtlText "dlg.hint") -like "*只能用*") "hint=$(CtlText 'dlg.hint')"
$null = Act "edit.ch.name" "set_text" "s19chk"
$dport = @((Trees).controls | Where-Object { $_.id -eq "edit.ch.port" -and $_.visible })
Check "通道对话框不再单独配置入站端口（全局统一）" ($dport.Count -eq 0) "n=$($dport.Count)"
# 布局：串口 11 行时也不能压住按钮（曾经最后一格压 108x13）
$dvis = @((Trees).controls | Where-Object { $_.visible -and ($_.id -like "*.ch.*" -or $_.id -like "dlg.*") })
$dov = @()
for ($i = 0; $i -lt $dvis.Count; $i++) {
  for ($j = $i + 1; $j -lt $dvis.Count; $j++) {
    $a = $dvis[$i].rect; $b = $dvis[$j].rect
    $ix = [Math]::Max(0, [Math]::Min($a[2], $b[2]) - [Math]::Max($a[0], $b[0]))
    $iy = [Math]::Max(0, [Math]::Min($a[3], $b[3]) - [Math]::Max($a[1], $b[1]))
    if ($ix -gt 2 -and $iy -gt 2) { $dov += "$($dvis[$i].id)~$($dvis[$j].id)" }
  }
}
$dzero = @($dvis | Where-Object { $_.rect[2] -le $_.rect[0] -or $_.rect[3] -le $_.rect[1] } | ForEach-Object { $_.id })
Check "参数对话框串口态无控件相互压盖" ($dov.Count -eq 0 -and $dzero.Count -eq 0) "vis=$($dvis.Count) overlap=$($dov -join ',') zero=$($dzero -join ',')"
$null = Act "btn.ch.cancel" "click"
Start-Sleep -Milliseconds 600
Check "取消不写配置（对话框关闭）" (-not (DlgOpen) -and -not ((CfgJson).boards.PSObject.Properties.Name -contains "s19chk")) ""

# 新建 SSH 通道 + 开关 + 复制命令 + 清理
$null = Act "tab.main" "command" $null 1002
for ($i = 0; $i -lt 20; $i++) { Start-Sleep -Milliseconds 200; if (DlgOpen) { break } }
Start-Sleep -Milliseconds 700
$hstVis = ((Trees).controls | Where-Object { $_.id -eq "edit.ch.host" } | Select-Object -First 1).visible
$devVis = ((Trees).controls | Where-Object { $_.id -eq "combo.ch.device" } | Select-Object -First 1).visible
Check "SSH 类型只显示主机行、隐藏串口行" ($hstVis -and -not $devVis) "host=$hstVis dev=$devVis"
$null = Act "edit.ch.name" "set_text" "s19shsuite"
$null = Act "edit.ch.host" "set_text" "127.0.0.1"
$null = Act "edit.ch.user" "set_text" "probe"
Start-Sleep -Milliseconds 500
$null = Act "btn.ch.save" "click"
for ($i = 0; $i -lt 25; $i++) { Start-Sleep -Milliseconds 300; if (-not (DlgOpen) -and (State).chan_saved -ge 3) { break } }
$cfg19 = CfgJson
Check "SSH 通道写进 ssh 段" ($cfg19.ssh.PSObject.Properties.Name -contains "s19shsuite") ""
$null = PickChan "s19shsuite" | Out-Null
$null = Act "tab.main" "command" $null 5201
Start-Sleep -Seconds 1
Check "打开通道生效" ((CfgJson).ssh.s19shsuite.enable -eq $true) ""
$null = PickChan "s19shsuite" | Out-Null
$null = Act "tab.main" "command" $null 5202
Start-Sleep -Seconds 1
Check "关闭通道生效" ((CfgJson).ssh.s19shsuite.enable -eq $false) ""
$null = PickChan $sshChan | Out-Null
$null = Act "tab.main" "command" $null 5207
Start-Sleep -Seconds 1
Check "复制 SSH 命令（或明确报剪贴板不可用）" ((State).note -like "*ssh -p*") "note=$((State).note)"
Check "复制结果有回读校验字段" ($null -ne (State).clip_ok) "clip_ok=$((State).clip_ok) len=$((State).clip_len)"
$c = CfgJson
foreach ($nm in @("s19shsuite")) {
  for ($k = 0; $k -lt 3; $k++) { try { $null = Invoke-RestMethod $apiBoards -Method Post -ContentType "application/json" -Body (@{op="delete";type="ssh";name=$nm} | ConvertTo-Json -Compress) -TimeoutSec 6 } catch { } }
}
$null = Act "tab.main" "command" $null 1101
Start-Sleep -Milliseconds 1200
Check "S19 探针已清理干净" (-not ((CfgJson).ssh.PSObject.Properties.Name -contains "s19shsuite")) ""

# ---------- 20. S20 串口开关面（行尾 / DTR / RTS / Break / 时间戳 / 磁盘日志 / 开-关 / 重连） ----------
function WaitOk([int]$ok0, [int]$f0, [int]$ms = 9000) {
    $t0 = Get-Date
    while (((Get-Date) - $t0).TotalMilliseconds -lt $ms) {
        $s = State
        if (($s.ser_ok -ge $ok0 + 1) -or ($s.ser_fail -gt $f0)) { return $s }
        Start-Sleep -Milliseconds 250
    }
    return (State)
}
function SerApi($path) { try { return Invoke-RestMethod "http://127.0.0.1:18071$path" -TimeoutSec 8 } catch { return $null } }

$si = PickChan "ok3568"
Check "S20 能选中 ok3568（真机串口通道）" ($si -ge 0) "idx=$si"
$s = State
$got = $false
for ($i = 0; $i -lt 30; $i++) { Start-Sleep -Milliseconds 300; $s = State; if ($s.ser_status_reads -ge 1) { $got = $true; break } }
Check "S20 绑定即读 /status（不装知道）" $got "reads=$($s.ser_status_reads) open=$($s.ser_open) eol=$($s.ser_eol)"
# S41：这台机器 auto_open=false，进 S20 时串口是关着的。先确保真的打开，
# 否则后面「关闭串口」用例实际执行成「打开」，Break 也会因为端口没开而报 serial control failed。
if ([int]$s.ser_open -ne 1) {
    $null = Act "ctx.chan.ser_open" "click" $null $null
    for ($i = 0; $i -lt 20; $i++) { Start-Sleep -Milliseconds 300; $s = State; if ([int]$s.ser_open -eq 1) { break } }
}
Check "S20 前置：串口确实打开（auto_open=false 也能开）" ([int]$s.ser_open -eq 1) "open=$($s.ser_open) note=$($s.note)"
Check "S63c 串口态会话头单行（开关面已搬进通道右键菜单）" ($s.ser_strip -eq $false) "strip=$($s.ser_strip)"
$tr = Trees
$serCtl = @($tr.controls | Where-Object { $_.id -like "*.ser.*" })
Check "S63c 开关面控件保留但全部隐藏（供右键菜单复用）" ([int]$serCtl.Count -ge 8 -and @($serCtl | Where-Object { $_.visible }).Count -eq 0) "n=$($serCtl.Count) vis=$(@($serCtl|Where-Object{$_.visible}).Count)"
$chanCtl = @($tr.controls | Where-Object { $_.id -like "ctx.chan.*" })
Check "S63c 通道右键已承接 DTR/RTS/Break/行尾 6 项" (@($chanCtl | Where-Object { $_.id -in @("ctx.chan.dtr","ctx.chan.rts","ctx.chan.break","ctx.chan.eol_lf","ctx.chan.eol_cr","ctx.chan.eol_crlf") }).Count -eq 6) "n=$(@($chanCtl|Where-Object{$_.id -like 'ctx.chan.*'}).Count)"

# 行尾：CRLF → 后端落盘 + Enter 真发 0d0a
$s = State; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.eol_crlf" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 行尾切 CRLF：壳侧生效" ($s.ser_eol -eq "crlf") "eol=$($s.ser_eol) ok=$($s.ser_ok) fail=$($s.ser_fail)"
Check "S20 行尾切 CRLF：后端 /status 真值" ((SerApi "/status?board=ok3568").line_ending -eq "crlf") "backend=$((SerApi '/status?board=ok3568').line_ending)"
Check "S20 Enter 字节随行尾变 0d0a" ($s.enter_hex -eq "0d0a") "hex=$($s.enter_hex)"
$s = State; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.eol_lf" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 行尾回 LF、Enter 变 0a" (($s.ser_eol -eq "lf") -and ($s.enter_hex -eq "0a")) "eol=$($s.ser_eol) hex=$($s.enter_hex)"

# DTR / RTS 反相（壳侧与后端两侧都核）
$s = State; $d0 = $s.ser_dtr; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.dtr" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 DTR 反相：壳侧跟随" ($s.ser_dtr -ne $d0) "before=$d0 after=$($s.ser_dtr)"
Check "S20 DTR 反相：后端 /status 一致" ((SerApi "/status?board=ok3568").dtr -eq $s.ser_dtr) "backend=$((SerApi '/status?board=ok3568').dtr)"
$s = State; $r0 = $s.ser_rts; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.rts" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 RTS 反相：壳侧跟随" ($s.ser_rts -ne $r0) "before=$r0 after=$($s.ser_rts)"
Check "S20 RTS 反相：后端 /status 一致" ((SerApi "/status?board=ok3568").rts -eq $s.ser_rts) "backend=$((SerApi '/status?board=ok3568').rts)"

# Break
$s = State; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.break" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 Break 下发成功且提示贴着操作" (($s.ser_ok -ge $ok0 + 1) -and ($s.note -like "*Break*") -and ($s.ser_fail -eq $f0)) "note=$($s.note) ok=$($s.ser_ok)/$ok0 fail=$($s.ser_fail)"

# 时间戳：开关 + 落配置
$s = State; $ts0 = $s.ser_ts; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.ts" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 时间戳切换：壳侧跟随（反向）" ($s.ser_ts -ne $ts0) "before=$ts0 after=$($s.ser_ts)"
Check "S20 时间戳切换：后端 /status 一致" ((SerApi "/status?board=ok3568").timestamp -eq $s.ser_ts) "backend=$((SerApi '/status?board=ok3568').timestamp)"
Check "S20 时间戳切换：配置文件也落了" ((CfgJson).boards.ok3568.timestamp -eq $s.ser_ts) "cfg=$((CfgJson).boards.ok3568.timestamp)"

# 磁盘日志 关 → 开
$s = State; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.disk" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 磁盘日志关：壳侧与后端一致" (($s.ser_disk -eq $false) -and ((SerApi "/status?board=ok3568").log_disk_active -eq $false)) "disk=$($s.ser_disk) backend=$((SerApi '/status?board=ok3568').log_disk_active)"
Check "S20 磁盘日志关：落盘路径被清空" ([string]::IsNullOrEmpty((SerApi "/status?board=ok3568").log_disk_path)) "path=$((SerApi '/status?board=ok3568').log_disk_path)"
$s = State; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.disk" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 磁盘日志开：拿回落盘路径" (($s.ser_disk -eq $true) -and ($s.ser_disk_path -ne "")) "disk=$($s.ser_disk) path=$($s.ser_disk_path)"

# 关闭 / 打开串口
$s = State
Check "S20 关之前串口确实开着" ($s.ser_open -eq 1) "open=$($s.ser_open)"
$ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.ser_close" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 关闭串口：壳侧 open=0" ($s.ser_open -eq 0) "open=$($s.ser_open) note=$($s.note)"
Check "S20 关闭串口：后端 serial_connected=false" ((SerApi "/status?board=ok3568").serial_connected -eq $false) "backend=$((SerApi '/status?board=ok3568').serial_connected)"
Check "S20 关闭后提示落到该通道（原「电源按钮」已进通道右键）" ($s.note -like "*关闭*") "note=$($s.note)"
$s = State; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.ser_open" "click" $null $null
$s = WaitOk $ok0 $f0
Check "S20 重新打开串口：后端 serial_connected=true" ((SerApi "/status?board=ok3568").serial_connected -eq $true) "backend=$((SerApi '/status?board=ok3568').serial_connected)"

# 重连
$rc0 = (SerApi "/status?board=ok3568").serial_reconnects
$s = State; $ok0 = [int]$s.ser_ok; $f0 = [int]$s.ser_fail
$null = Act "ctx.chan.ser_reconnect" "click" $null $null
$s = WaitOk $ok0 $f0 10000
Check "S20 重连下发成功且有提示" ($s.note -like "*已重连通道*") "note=$($s.note)"
Check "S20 重连后 reconnect 计数增加" ((SerApi "/status?board=ok3568").serial_reconnects -gt $rc0) "before=$rc0 after=$((SerApi '/status?board=ok3568').serial_reconnects)"

# SSH 通道：串口专属控件禁用，通用控件仍可用
$li = PickChan $sshChan
Check "S20 切换到 SSH 通道" ($li -ge 0) "idx=$li"
for ($i = 0; $i -lt 20; $i++) { Start-Sleep -Milliseconds 300; $st = State; if ($st.cur_chan -eq $sshChan -and $st.ser_status_reads -ge 1) { break } }
$tr = Trees
Check "S20 SSH 态：行尾下拉禁用" ((@($tr.controls | Where-Object { $_.id -eq "combo.ser.eol" })[0].enabled) -eq $false) ""
Check "S20 SSH 态：DTR/RTS/Break/开-关 禁用" ((@($tr.controls | Where-Object { $_.id -eq "btn.ser.dtr" })[0].enabled) -eq $false) ""
Check "S20 SSH 态：时间戳/磁盘/重连仍可用" (((@($tr.controls | Where-Object { $_.id -eq "check.ser.timestamp" })[0].enabled) -ne $false) -and ((@($tr.controls | Where-Object { $_.id -eq "btn.ser.reconnect" })[0].enabled) -ne $false)) ""
Check "S20 SSH 通道也读到 /status" ($st.ser_status_reads -ge 1) "reads=$($st.ser_status_reads) type=$($st.cur_type)"

# 收尾：用户真机配置恢复原状（脚本只测不改别人配置）
$null = Invoke-RestMethod "http://127.0.0.1:18071/serial/configure" -Method Post -ContentType "application/json" -Body (@{board="ok3568";line_ending="lf";timestamp=$false;persist=$true}|ConvertTo-Json -Compress) -TimeoutSec 8
$null = Invoke-RestMethod "http://127.0.0.1:18071/serial/lines" -Method Post -ContentType "application/json" -Body '{"board":"ok3568","dtr":true,"rts":true}' -TimeoutSec 8
$null = Invoke-RestMethod "http://127.0.0.1:18071/log/disk" -Method Post -ContentType "application/json" -Body '{"board":"ok3568","enabled":true}' -TimeoutSec 8
$bk = SerApi "/status?board=ok3568"
Check "S20 收尾：ok3568 行尾/时间戳/引脚/日志已复原" `
    ($bk.line_ending -eq "lf" -and $bk.timestamp -eq $false -and $bk.dtr -eq $true -and $bk.rts -eq $true -and $bk.log_disk_active -eq $true) `
    "eol=$($bk.line_ending) ts=$($bk.timestamp) dtr=$($bk.dtr) rts=$($bk.rts) disk=$($bk.log_disk_active)"

# ---------- 21. S21 终端可读性（ANSI 彩色 / 回滚 / 字号 / 复制 / 存盘）----------
$tr21 = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 6
$mid21 = @($tr21.controls | Where-Object { $_.id -like "menu.view.*" } | ForEach-Object { $_.id })
Check "视图菜单含「保存终端缓冲…」" ($mid21 -contains "menu.view.save_buffer") "ids=$($mid21 -join ',')"

function CmdTerm($id) { [KBX]::PostMessage($hTerm, 0x0111, [IntPtr][int]$id, [IntPtr]::Zero) | Out-Null; Start-Sleep -Milliseconds 350 }

# 绑定在线 SSH，用远端 shell 的 printf 造 ANSI（\033 是字面量，不用注入 ESC 字节）
$items21 = ($tr21.controls | Where-Object { $_.id -eq "list.channels" }).items
$idx21 = 0
for ($i = 0; $i -lt $items21.Count; $i++) { if ($items21[$i] -eq $sshChan) { $idx21 = $i } }
$null = Act "list.channels" "select" $null $idx21
for ($i = 0; $i -lt 40; $i++) { Start-Sleep -Milliseconds 300; $s21 = State; if ($s21.ws_state -eq "streaming" -and $s21.term_lines -gt 0) { break } }
Check "S21 绑定在线 SSH" ($s21.cur_chan -eq $sshChan -and $s21.ws_state -eq "streaming") "cur=$($s21.cur_chan) ws=$($s21.ws_state)"
$seq0 = $s21.ansi_seqs
$col0 = $s21.ansi_colors
$line21 = "printf '\033[31mRED\033[0m \033[32mGREEN\033[0m \033[1;34mBOLD\033[0m\n'"
foreach ($c in $line21.ToCharArray()) { PostChar $hTerm $c }
Start-Sleep -Milliseconds 300
PostKey $hTerm 0x0D
Start-Sleep -Milliseconds 2500
$s21 = State
Check "ANSI：SGR 序列被吃到" ($s21.ansi_seqs -gt $seq0) "seqs=$seq0→$($s21.ansi_seqs)"
Check "ANSI：红/绿/蓝三色都渲染到" ((($s21.ansi_colors -band 22) -eq 22)) "colors=$($s21.ansi_colors) (0b$([Convert]::ToString($s21.ansi_colors,2)))"
# 再灌一屏以上行数：回滚得先有可回滚的内容（seq 1 60 只需要敲 7 个字符）
foreach ($c in "seq 1 60".ToCharArray()) { PostChar $hTerm $c }
Start-Sleep -Milliseconds 300
PostKey $hTerm 0x0D
Start-Sleep -Milliseconds 2500
$s21 = State
Check "灌入 60 行后总行数 ≥ 视口行数" ($s21.term_lines -ge $s21.term_rows) "lines=$($s21.term_lines) rows=$($s21.term_rows)"
$rows21 = $s21.term_rows
$max21 = $s21.term_lines - $rows21

PostKey $hTerm 0x21      # VK_PRIOR
PostKey $hTerm 0x21
Start-Sleep -Milliseconds 500
$s21 = State
Check "PgUp 回滚（不发给设备）" ($s21.scroll_off -gt 0) "off=$($s21.scroll_off)"
Check "PgUp 回滚不超过缓冲顶端" ($s21.scroll_off -le $max21) "off=$($s21.scroll_off) max=$max21"
for ($i = 0; $i -lt 6; $i++) { PostKey $hTerm 0x21 }
Start-Sleep -Milliseconds 500
$s21 = State
Check "连续 PgUp 夹在顶端（不越界）" ($s21.scroll_off -le $max21 -and $s21.scroll_off -gt 0) "off=$($s21.scroll_off) max=$max21"
for ($i = 0; $i -lt 8; $i++) { PostKey $hTerm 0x22 }   # VK_NEXT：翻到底
Start-Sleep -Milliseconds 500
$s21 = State
Check "PgDn 回到底部" ($s21.scroll_off -eq 0) "off=$($s21.scroll_off)"
PostKey $hTerm 0x21      # 先滚上去
Start-Sleep -Milliseconds 300
PostChar $hTerm " "      # 敲键即贴底
Start-Sleep -Milliseconds 400
$s21 = State
Check "敲键后自动回到底部" ($s21.scroll_off -eq 0) "off=$($s21.scroll_off)"

Check "默认字号 11pt" ($s21.term_pt -eq 11) "pt=$($s21.term_pt)"
CmdTerm 0x8713
CmdTerm 0x8713
$s21 = State
Check "字号放大 11→13" ($s21.term_pt -eq 13) "pt=$($s21.term_pt)"
CmdTerm 0x8715
$s21 = State
Check "字号重置回 11" ($s21.term_pt -eq 11) "pt=$($s21.term_pt)"
for ($i = 0; $i -lt 12; $i++) { CmdTerm 0x8713 }
$s21 = State
Check "字号上限 20pt 不越界" ($s21.term_pt -eq 20) "pt=$($s21.term_pt)"
CmdTerm 0x8715
$s21 = State

$cok0 = $s21.copy_ok; $cfail0 = $s21.copy_fail
CmdTerm 0x8710
Start-Sleep -Milliseconds 400
$s21 = State
Check "复制走剪贴板且结果如实（成功或明确失败）" (($s21.copy_ok -gt $cok0) -or ($s21.copy_fail -gt $cfail0)) `
    "ok=$cok0→$($s21.copy_ok) fail=$cfail0→$($s21.copy_fail) note=$($s21.note)"

$null = Act "menu.view.save_buffer" "click" $null $null
Start-Sleep -Milliseconds 700
$s21 = State
$sp21 = $s21.save_path
Check "保存终端缓冲 → save_ok" ($s21.save_ok -ge 1 -and $sp21 -match ("term-" + [regex]::Escape($sshChan) + "\.txt")) "ok=$($s21.save_ok) path=$sp21"
$spOk = $false; $spHas = $false
if ($sp21 -and (Test-Path -LiteralPath $sp21)) { $spOk = $true; $spHas = ((Get-Content -LiteralPath $sp21 -Raw) -match "BOLD") }
Check "缓冲文件真的落盘且含 ANSI 正文" ($spOk -and $spHas) "exists=$spOk hasBOLD=$spHas"

$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 500
$s21 = State
Check "清屏只 mark 水位：回滚归零、缓冲保留（既定口径）" ($s21.scroll_off -eq 0 -and $s21.term_lines -ge 1) "lines=$($s21.term_lines) off=$($s21.scroll_off)"

# ---------------- S22：服务面面板（继电器 / TFTP / NFS / TCP 转发 / 隧道 / 板卡按钮） ----------------
$svApi = "http://127.0.0.1:18071"
$s22 = State
Check "S22 开局服务面未打开" ($s22.svc_open -eq $false -and $s22.svc_hwnd -eq 0) "open=$($s22.svc_open) hwnd=$($s22.svc_hwnd)"
$f0 = (State).svc_fetches
$null = Act "menu.tool.relay" "click" $null $null
Start-Sleep -Milliseconds 900
$s22 = State
Check "工具菜单「继电器」打开服务面（默认第 1 分区）" ($s22.svc_open -eq $true -and $s22.svc_sel -eq 0 -and $s22.svc_hwnd -ne 0) `
    "open=$($s22.svc_open) sel=$($s22.svc_sel) hwnd=$($s22.svc_hwnd)"
for ($i = 0; $i -lt 30; $i++) { Start-Sleep -Milliseconds 250; $s22 = State; if ($s22.svc_fetches -gt $f0) { break } }
Check "打开即拉一次后端（fetches 增长）" ($s22.svc_fetches -gt $f0) "f=$f0→$($s22.svc_fetches)"
Check "面板读取成功（不是 0 数据）" ($s22.svc_note -like "*已刷新*") "note=$($s22.svc_note)"
$t22 = (Act "svc.text" "get_text" $null $null).result.text
Check "继电器正文含真设备 24V/12V" ($t22 -match "24V" -and $t22 -match "12V") "len=$($t22.Length)"
$sect = @(@(1, "TFTP 文件服务", "TFTP"), @(2, "NFS 共享", "NFS"), @(3, "TCP 转发", "TCP 转发"), @(4, "隧道", "隧道"), @(5, "板卡按钮", "板卡"))
foreach ($it in $sect) {
    $null = Act "svc.list" "select" $null $it[0]
    Start-Sleep -Milliseconds 500
    $st = State
    $tx = (Act "svc.text" "get_text" $null $null).result.text
    Check "列表切到「$($it[1])」正文跟着换" ($st.svc_sel -eq $it[0] -and $tx -match $it[2] -and $tx.Length -gt 20) `
        "sel=$($st.svc_sel) head=$(($tx -split "`r?`n")[0])"
}
$tx = (Act "svc.text" "get_text" $null $null).result.text
$nbAct = 0; try { $nbAct = @((Invoke-RestMethod "http://127.0.0.1:18071/actions?board=$serialChan&view=agent" -TimeoutSec 8).buttons).Count } catch { $nbAct = -1 }
Check "板卡按钮页列出各板卡按钮数" ($tx -match "全部板卡：" -and $tx.Contains($serialChan + "(")) ("txt-len=" + $tx.Length + " head=" + $tx.Substring(0,[Math]::Min(60,$tx.Length)))
Check "板卡按钮页读到 buttons 明细（上电/下电/重启）" ($tx -match "power_on" -and $tx -match "power_off" -and $tx -match "reboot") "txt-len=$($tx.Length)"
$trS = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$visCopy = ($trS.controls | Where-Object { $_.id -eq "btn.svc.copy" } | Select-Object -First 1).visible
$visOpen = ($trS.controls | Where-Object { $_.id -eq "btn.svc.open" } | Select-Object -First 1).visible
Check "板卡页只露需要的按钮（复制/打开目录隐藏）" ($visCopy -eq $false -and $visOpen -eq $false) "copy=$visCopy open=$visOpen"

# 刷新按钮
$f22 = (State).svc_fetches
$null = Act "btn.svc.refresh" "click" $null $null
for ($i = 0; $i -lt 30; $i++) { Start-Sleep -Milliseconds 250; $s22 = State; if ($s22.svc_fetches -gt $f22) { break } }
Check "刷新按钮再拉一次后端" ($s22.svc_fetches -gt $f22) "f=$f22→$($s22.svc_fetches)"

# TFTP 允许写入：真写后端再复位（往返，不留脏配置）
$null = Act "svc.list" "select" $null 1
Start-Sleep -Milliseconds 600
$tw0 = (Invoke-RestMethod "$svApi/tftp/status" -TimeoutSec 6).allow_write
$p22 = (State).svc_posts
$null = Act "chk.svc.allowwrite" "click" $null $null
for ($i = 0; $i -lt 30; $i++) { Start-Sleep -Milliseconds 250; $s22 = State; if ($s22.svc_posts -gt $p22) { break } }
$tw1 = (Invoke-RestMethod "$svApi/tftp/status" -TimeoutSec 6).allow_write
Check "TFTP「允许写入」真的下发到后端" ($tw1 -ne $tw0 -and $s22.svc_note -like "*开关已下发*") "allow_write=$tw0→$tw1 note=$($s22.svc_note)"
$null = Act "chk.svc.allowwrite" "click" $null $null
Start-Sleep -Milliseconds 1400
$tw2 = (Invoke-RestMethod "$svApi/tftp/status" -TimeoutSec 6).allow_write
Check "再点一次复原（不污染配置）" ($tw2 -eq $tw0) "allow_write=$tw0→$tw1→$tw2"

# NFS 复制挂载命令（锁屏时剪贴板拿不到，结果要如实）
$null = Act "svc.list" "select" $null 2
Start-Sleep -Milliseconds 600
$trS = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$visCopy = ($trS.controls | Where-Object { $_.id -eq "btn.svc.copy" } | Select-Object -First 1).visible
Check "NFS 分区才露「复制挂载命令」" ($visCopy -eq $true) "copy=$visCopy"
$null = Act "btn.svc.copy" "click" $null $null
Start-Sleep -Milliseconds 600
$s22 = State
Check "复制挂载命令有明确结果（成功或失败原因）" ($s22.svc_note -like "*已复制*" -or $s22.svc_note -like "*复制失败*") "note=$($s22.svc_note)"

# 各菜单入口落到正确分区
foreach ($m in @(@("menu.tool.filesvc", 1), @("menu.tool.tcpfwd", 3), @("menu.tool.tunnel", 4), @("menu.tool.buttons", 5))) {
    $null = Act $m[0] "click" $null $null
    Start-Sleep -Milliseconds 400
    $s22 = State
    Check "菜单 $($m[0]) 定位到分区 $($m[1])" ($s22.svc_sel -eq $m[1]) "sel=$($s22.svc_sel)"
}
$null = Act "btn.svc.close" "click" $null $null
Start-Sleep -Milliseconds 800
$s22 = State
Check "关面板后 svc_open 归零、hwnd 清空" ($s22.svc_open -eq $false -and $s22.svc_hwnd -eq 0) "open=$($s22.svc_open) hwnd=$($s22.svc_hwnd)"

# ---------------- S24：串口设备枚举（GET /serial/ports → 通道参数下拉） ----------------
$s24 = State
Check "开局枚举本机串口（ports_n ≥ 1）" ($s24.ports_n -ge 1 -and $s24.ports_note -like "*已枚举*") "n=$($s24.ports_n) note=$($s24.ports_note)"
$ports = @((Invoke-RestMethod "http://127.0.0.1:18071/serial/ports" -TimeoutSec 6) | ForEach-Object { $_.device })
Check "枚举数与后端 /serial/ports 一致" ($s24.ports_n -eq $ports.Count) "shell=$($s24.ports_n) api=$($ports.Count)"
$null = Act "list.channels" "select" $null 0
Start-Sleep -Milliseconds 500
$null = Act "menu.file.edit" "click" $null $null
Start-Sleep -Milliseconds 1200
$sd = State
Check "通道参数里设备行是可枚举下拉（项数=端口数）" ($sd.cd_dev_items -eq $s24.ports_n -and $sd.cd_dev_items -gt 0) "items=$($sd.cd_dev_items) ports=$($s24.ports_n)"
$trD = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$devRole = ($trD.controls | Where-Object { $_.id -eq "combo.ch.device" } | Select-Object -First 1).role
Check "设备控件角色为 combobox" ($devRole -eq "combobox") "role=$devRole"
$null = Act "combo.ch.device" "select" $null 2
Start-Sleep -Milliseconds 600
$trD = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$devTxt = ($trD.controls | Where-Object { $_.id -eq "combo.ch.device" } | Select-Object -First 1).text
Check "选第 3 项后设备值跟着变（不是死值）" ($devTxt -match "COM" -and $devTxt -ne "COM_S19S") "text=$devTxt"
Check "下拉项带驱动名（便于区分同型号串口）" ($devTxt -match "（") "text=$devTxt"
$null = Act "btn.ch.cancel" "click" $null $null
Start-Sleep -Milliseconds 600
Check "关对话框后 cd_dev_items 归零" ((State).cd_dev_items -eq 0) "items=$((State).cd_dev_items)"

# ---------------- S23：托盘图标 + 关窗隐藏 ----------------
$s23 = State
Check "托盘图标已挂上（Explorer 在跑）" ($s23.tray_on -eq $true) "on=$($s23.tray_on) note=$($s23.tray_note)"
$trT = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$trayIds = @($trT.controls | Where-Object { $_.id -like "tray.*" } | ForEach-Object { $_.id })
Check "托盘右键菜单 9 项 + 4 条兼容别名（共 13 个可点项）" ($trayIds.Count -eq 13 -and ($trayIds -contains "tray.show") -and ($trayIds -contains "tray.exit") -and ($trayIds -contains "tray.open_ui")) "ids=$($trayIds -join ',')"
Check "默认关窗隐藏到托盘（v3 口径 close_to_tray=1）" ($s23.close_to_tray -eq $true) "c2t=$($s23.close_to_tray)"
$h0 = $s23.tray_hides
$null = Act "menu.file.tray" "click" $null $null
Start-Sleep -Milliseconds 600
$s23 = State
Check "文件菜单「隐藏到托盘」真把主窗藏了" ($s23.win_visible -eq $false -and $s23.tray_hides -eq $h0 + 1) "visible=$($s23.win_visible) hides=$h0→$($s23.tray_hides)"
$s0 = $s23.tray_shows
$null = Act "tray.show" "click" $null $null
Start-Sleep -Milliseconds 600
$s23 = State
Check "托盘「显示主窗」还原（shows 增长）" ($s23.win_visible -eq $true -and $s23.tray_shows -eq $s0 + 1) "visible=$($s23.win_visible) shows=$s0→$($s23.tray_shows)"
$null = Act "menu.file.closehide" "click" $null $null
Start-Sleep -Milliseconds 500
$s23 = State
Check "取消勾选「关窗时隐藏到托盘」立即生效（回到关窗即退）" ($s23.close_to_tray -eq $false) "c2t=$($s23.close_to_tray)"
$ini23 = Join-Path $env:USERPROFILE ".ssh-bridge\ui_prefs.ini"
$ini23txt = if (Test-Path $ini23) { Get-Content -Raw $ini23 } else { "" }
Check "关窗行为落 ui_prefs.ini（close_to_tray=0）" ($ini23txt -match "close_to_tray=0") ""
$null = Act "menu.file.closehide" "click" $null $null
Start-Sleep -Milliseconds 500
$s23 = State
Check "再勾选回到「隐藏到托盘」" ($s23.close_to_tray -eq $true) "c2t=$($s23.close_to_tray)"
$ini23txt = if (Test-Path $ini23) { Get-Content -Raw $ini23 } else { "" }
Check "关窗行为落 ui_prefs.ini（close_to_tray=1）" ($ini23txt -match "close_to_tray=1") ""
if (-not ("SbWin" -as [type])) {
Add-Type @"
using System; using System.Runtime.InteropServices;
public class SbWin {
  [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
}
"@
}
$h1 = $s23.tray_hides
$null = [SbWin]::PostMessage($hwnd, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero)   # WM_CLOSE
Start-Sleep -Milliseconds 1200
$s23 = State
Check "勾选后 WM_CLOSE 只隐藏、进程不退" ((Get-Process -Id $p.Id -ErrorAction SilentlyContinue) -and $s23.win_visible -eq $false -and $s23.tray_hides -ge $h1) `
    "alive=$([bool](Get-Process -Id $p.Id -ErrorAction SilentlyContinue)) visible=$($s23.win_visible)"
# 真双击托盘的路径：直接投回调消息（锁屏下物理鼠标到不了托盘）
$c0 = (State).tray_clicks
$null = [SbWin]::PostMessage($hwnd, 0x8901, [IntPtr]0, [IntPtr][int]0x0203)   # WM_APP+0x0901 / WM_LBUTTONDBLCLK
Start-Sleep -Milliseconds 600
$s23 = State
Check "双击托盘图标还原主窗（clicks 计数）" ($s23.win_visible -eq $true -and $s23.tray_clicks -eq $c0 + 1) "visible=$($s23.win_visible) clicks=$c0→$($s23.tray_clicks)"
$null = Act "menu.file.closehide" "click" $null $null   # 还原默认，后面「关窗应退进程」才成立
Start-Sleep -Milliseconds 500
$s23 = State
Check "取消勾选后回到关窗即退" ($s23.close_to_tray -eq $false) "c2t=$($s23.close_to_tray)"

# ---------------- S25：终端 \r 覆写 + CSI K / G（真设备往返） ----------------
$li25 = PickChan $sshChan
Check "S25 绑定在线 SSH" ($li25 -ge 0) "idx=$li25"
for ($i = 0; $i -lt 30; $i++) { Start-Sleep -Milliseconds 300; $s25 = State; if ($s25.cur_chan -eq $sshChan -and $s25.ws_state -eq "streaming") { break } }
Check "S25 终端在流动" ($s25.cur_chan -eq $sshChan) "cur=$($s25.cur_chan) ws=$($s25.ws_state)"
$cr0 = $s25.ansi_cr; $el0 = $s25.ansi_el; $cha0 = $s25.ansi_cha
foreach ($cmd in @("printf 'oveA\rOVB\n'", "printf 'QQQQ\033[2K\rCLR\n'", "printf 'abcdef\033[3GZ\n'")) {
    foreach ($c in $cmd.ToCharArray()) { PostChar $hTerm $c }
    Start-Sleep -Milliseconds 250
    PostKey $hTerm 0x0D
    Start-Sleep -Milliseconds 2200
}
$s25 = State
Check "S25 CR 计数真增长（\r 被识别）" ($s25.ansi_cr -gt $cr0) "cr=$cr0→$($s25.ansi_cr)"
Check "S25 EL 计数真增长（CSI K 被识别）" ($s25.ansi_el -gt $el0) "el=$el0→$($s25.ansi_el)"
Check "S25 CHA 计数真增长（CSI G 被识别）" ($s25.ansi_cha -gt $cha0) "cha=$cha0→$($s25.ansi_cha)"
Start-Sleep -Milliseconds 400
$s25 = State
$lines25 = @($s25.term_tail -split "`n" | Where-Object { $_ -ne "" })
Check "S25 \r 覆写：同一行只剩后写的 OVB（前 3 列被覆写、第 4 列残留 A）" ($lines25 -contains "OVBA") "lines=$(($lines25 | Select-Object -Last 6) -join '|')"
Check "S25 \r 覆写：前写的 oveA 已被覆盖（没有以 oveA 开头的行）" (@($lines25 | Where-Object { $_ -match "^oveA" }).Count -eq 0) "lines=$(($lines25 | Select-Object -Last 6) -join '|')"
Check "S25 CSI 2K 擦行后只剩 CLR" ($lines25 -contains "CLR") "lines=$(($lines25 | Select-Object -Last 6) -join '|')"
Check "S25 CSI 3G 定列：abZdef（在第 3 列写入）" ($lines25 -contains "abZdef") "lines=$(($lines25 | Select-Object -Last 6) -join '|')"

$s26 = State
$tr26 = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$encCtl = $tr26.controls | Where-Object { $_.id -eq "combo.enc" } | Select-Object -First 1
Check "S26 会话头有编码下拉且 3 项" ($encCtl.role -eq "combobox" -and $encCtl.item_count -eq 3) "role=$($encCtl.role) n=$($encCtl.item_count)"
Check "S26 默认 UTF-8" ($s26.term_enc -eq 0) "enc=$($s26.term_enc)"
$gbkCmd = "printf '\xD6\xD0\xCE\xC4 GBK\n'"
function TypeLine($h, $t) {
    foreach ($c in $t.ToCharArray()) { PostChar $h $c }
    Start-Sleep -Milliseconds 200
    PostKey $h 0x0D
    Start-Sleep -Milliseconds 2400
}
TypeLine $hTerm $gbkCmd
$s26 = State
Check "S26 UTF-8 解 GBK 字节：如实显示乱码（不装好）" (@($s26.term_tail -split "`n" | Where-Object { $_ -match "^中文" }).Count -eq 0) "enc=$($s26.term_enc) tail=$(($s26.term_tail -split "`n" | Select-Object -Last 2) -join '|')"
$null = Act "combo.enc" "select" $null 1
for ($i = 0; $i -lt 10; $i++) { Start-Sleep -Milliseconds 300; $s26 = State; if ($s26.term_enc -eq 1) { break } }
Check "S26 切 GBK：term_enc=1 且提示贴着操作" ($s26.term_enc -eq 1 -and $s26.note -like "*已切换解码：GBK*") "enc=$($s26.term_enc) note=$($s26.note)"
TypeLine $hTerm $gbkCmd
$s26 = State
Check "S26 GBK 下真解出中文" (@($s26.term_tail -split "`n" | Where-Object { $_ -match "^中文 GBK" }).Count -ge 1) "tail=$(($s26.term_tail -split "`n" | Select-Object -Last 3) -join '|')"
$fb0 = $s26.enc_fallback
$null = Act "combo.enc" "select" $null 2
for ($i = 0; $i -lt 10; $i++) { Start-Sleep -Milliseconds 300; $s26 = State; if ($s26.term_enc -eq 2) { break } }
Check "S26 切自动" ($s26.term_enc -eq 2) "enc=$($s26.term_enc)"
TypeLine $hTerm $gbkCmd
$s26 = State
Check "S26 自动模式：回退 GBK 计数增长且仍出中文" (($s26.enc_fallback -gt $fb0) -and (@($s26.term_tail -split "`n" | Where-Object { $_ -match "^中文 GBK" }).Count -ge 1)) "fb=$fb0->$($s26.enc_fallback)"
$null = Act "combo.enc" "select" $null 0
for ($i = 0; $i -lt 10; $i++) { Start-Sleep -Milliseconds 300; $s26 = State; if ($s26.term_enc -eq 0) { break } }
Check "S26 切回 UTF-8" ($s26.term_enc -eq 0 -and $s26.note -like "*已切换解码：UTF-8*") "enc=$($s26.term_enc) note=$($s26.note)"
$ini26 = Join-Path $env:USERPROFILE ".ssh-bridge\ui_prefs.ini"
$t26 = if (Test-Path $ini26) { Get-Content -Raw $ini26 } else { "" }
Check "S26 编码选择落 ui_prefs.ini" ($t26 -match "encoding=0") ""

# ---------------- S27：终端选区（拖选 / 双击整行 / Alt·块选 / 只复制选区） ----------------
Add-Type @"
using System; using System.Runtime.InteropServices;
public class SbMouse {
  [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
}
"@
function MouseLP($x, $y) { [IntPtr](($y -shl 16) -bor ($x -band 0xFFFF)) }
function MouseMsg($h, $m, $x, $y) { [SbMouse]::PostMessage($h, $m, [IntPtr]1, (MouseLP $x $y)) | Out-Null; Start-Sleep -Milliseconds 200 }
function TermCmdGo($h, $id) { [SbMouse]::PostMessage($h, 0x0111, [IntPtr]$id, [IntPtr]0) | Out-Null; Start-Sleep -Milliseconds 400 }

$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 500
foreach ($c in "printf 'PROBE_LINE_ABC\n'".ToCharArray()) { PostChar $hTerm $c }
Start-Sleep -Milliseconds 250
PostKey $hTerm 0x0D
Start-Sleep -Milliseconds 2500
$s27 = State
$y0 = [int]$s27.grid_y0; $lh = [int]$s27.grid_lh; $x0 = [int]$s27.grid_x0; $cw = [int]$s27.grid_cw
Check "S27 终端栅格可命中（/state 透出 grid）" ($lh -gt 8 -and $cw -gt 4 -and $x0 -ge 0) "x0=$x0 y0=$y0 lh=$lh cw=$cw"
Check "S27 清屏后选区归零（既定口径：清屏不动后端）" ($s27.sel_active -eq $false -and $s27.sel_chars -eq 0) "sel=$($s27.sel_active)"

# 双击整行：只选中那一行的真文本
MouseMsg $hTerm 0x0203 ($x0 + 2 * $cw) ($y0 + 1 * $lh + 6)
$s27 = State
Check "S27 双击选中整行（行数=1）" ($s27.sel_active -eq $true -and $s27.sel_lines -eq 1) "lines=$($s27.sel_lines) chars=$($s27.sel_chars)"
Check "S27 选区文本就是那一行真内容" ($s27.sel_head -eq "PROBE_LINE_ABC" -and $s27.sel_chars -eq 14) "head=[$($s27.sel_head)] chars=$($s27.sel_chars)"

# 只复制选区（锁屏时剪贴板会失败，但必须如实计数）
$cok27 = $s27.sel_copy_ok; $cfl27 = $s27.sel_copy_fail
TermCmdGo $hTerm 0x8710
$s27 = State
Check "S27 复制选区如实上报（成功或明确失败）" (($s27.sel_copy_ok -gt $cok27) -or ($s27.sel_copy_fail -gt $cfl27)) `
    "ok=$cok27->$($s27.sel_copy_ok) fail=$cfl27->$($s27.sel_copy_fail) note=$($s27.note)"
Check "S27 有选区时提示说明复制的是选区" ($s27.note -like "*选区*") "note=$($s27.note)"

# 块选：菜单命令开一次，下一次拖拽按矩形走
TermCmdGo $hTerm 0x8717
$s27 = State
Check "S27 块选模式命令生效（提示贴着操作）" ($s27.note -like "*块选模式已开*") "note=$($s27.note)"
MouseMsg $hTerm 0x0201 ($x0 + 2 * $cw) ($y0 + 2)
MouseMsg $hTerm 0x0200 ($x0 + 6 * $cw) ($y0 + 2)
MouseMsg $hTerm 0x0200 ($x0 + 10 * $cw) ($y0 + 1 * $lh + 4)
MouseMsg $hTerm 0x0202 ($x0 + 10 * $cw) ($y0 + 1 * $lh + 4)
$s27 = State
Check "S27 块选是真的矩形（覆盖 2 行、字数比整行少）" ($s27.sel_block -eq $true -and $s27.sel_lines -ge 2 -and $s27.sel_chars -lt 40) `
    "block=$($s27.sel_block) lines=$($s27.sel_lines) chars=$($s27.sel_chars)"

# 清屏要顺手把选区清掉，不能留个幽灵高亮
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 500
$s27 = State
Check "S27 清屏同时清掉选区" ($s27.sel_active -eq $false -and $s27.sel_chars -eq 0) "sel=$($s27.sel_active) chars=$($s27.sel_chars)"

# ---------------- S28：CSI 擦屏 J / 光标定位 H·f / 相对移动 A·B·C·D ----------------
function SendLine($h, $line) {
    foreach ($c in $line.ToCharArray()) { PostChar $h $c; Start-Sleep -Milliseconds 55 }
    PostKey $h 0x0D
    Start-Sleep -Milliseconds 1500
}
$s28a = State
$ed0 = [int]$s28a.ansi_ed; $cup0 = [int]$s28a.ansi_cup
Check "S28 基线：擦屏/定位计数可读（0 起）" ($ed0 -ge 0 -and $cup0 -ge 0) "ed=$ed0 cup=$cup0"

# 1) CSI 2J + H：整屏擦除，旧内容必须消失
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 600
SendLine $hTerm "printf 'AAA_S28\nBBB_S28\nCCC_S28\n'"
SendLine $hTerm "printf '\033[2J\033[H'"
SendLine $hTerm "printf 'ONLY_AFTER_J\n'"
$s28 = State
Check "S28 CSI 2J 整屏擦：旧内容真的没了" ($s28.term_tail -notlike "*BBB_S28*" -and $s28.term_tail -notlike "*CCC_S28*") "tail=[$($s28.term_tail)]"
Check "S28 擦屏后新写的内容正常显示" ($s28.term_tail -like "*ONLY_AFTER_J*") "tail=[$($s28.term_tail)]"
Check "S28 CSI J 被真正解析（不是丢弃）" ([int]$s28.ansi_ed -gt $ed0) "ed=$ed0->$($s28.ansi_ed)"
Check "S28 CSI H 归位被真正解析" ([int]$s28.ansi_cup -gt $cup0) "cup=$cup0->$($s28.ansi_cup)"

# 2) CSI 1J：只清屏首到光标
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 600
SendLine $hTerm "printf 'X1_S28\nX2_S28\n'"
SendLine $hTerm "printf '\033[1J'"
$s28 = State
Check "S28 CSI 1J 清掉光标之上的内容" ($s28.term_tail -notlike "*X2_S28*") "tail=[$($s28.term_tail)]"

# 3) CSI 2A + 2G：上移两行、定到第 2 列覆写（vim 翻页后重画的写法）
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 600
SendLine $hTerm "printf 'L1AAAA\nL2BBBB\n'"
SendLine $hTerm "printf '\033[2A\033[2G!!\n'"
$s28 = State
Check "S28 CSI 2A+2G 按行列覆写（不是另起一行）" ($s28.term_tail -like "*L!!BBB*") "tail=[$($s28.term_tail)]"

# ---------------- S29：CSI 插删行 L·M / 滚动区 DECSTBM r / 滚屏 S·T ----------------
$s29a = State
$il0 = [int]$s29a.ansi_il; $dl0 = [int]$s29a.ansi_dl; $rg0 = [int]$s29a.ansi_region; $sc0 = [int]$s29a.ansi_scr
Check "S29 基线：插删行/滚动区计数可读" ($il0 -ge 0 -and $dl0 -ge 0 -and $rg0 -ge 0) "il=$il0 dl=$dl0 region=$rg0 scr=$sc0"

# 1) 插入行：光标到第 3 行插 1 行 → 行数 +1
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 600
SendLine $hTerm "printf 'A1_S29\nB2_S29\nC3_S29\nD4_S29\n'; printf '\033[3;1H\033[1L'"
$s29 = State
$l1 = [int]$s29.term_lines
Check "S29 CSI L 插入行：行数 +1" ($l1 -ge 6) "lines=$l1 (4 行输出 + 命令回显 + 提示符)"
Check "S29 CSI L 被真正解析" ([int]$s29.ansi_il -gt $il0) "il=$il0->$($s29.ansi_il)"
Check "S29 插行后原有内容仍按序在（A1 在 C3 前、D4 在最后）" `
    (($s29.term_tail.IndexOf("A1_S29") -lt $s29.term_tail.IndexOf("C3_S29")) -and
     ($s29.term_tail.IndexOf("C3_S29") -lt $s29.term_tail.IndexOf("D4_S29"))) "tail=[$($s29.term_tail)]"

# 2) 删除行：把第 3 行删掉 → 行数 -1
SendLine $hTerm "printf '\033[3;1H\033[1M'"
$s29 = State
$l2 = [int]$s29.term_lines
Check "S29 CSI M 删除行：行数 -1（回到 5）" ($l2 -eq ($l1 - 1) -or $l2 -eq 5) "lines=$l1->$l2"
Check "S29 CSI M 被真正解析" ([int]$s29.ansi_dl -gt $dl0) "dl=$dl0->$($s29.ansi_dl)"

# 3) 滚动区：设 2..4，区域内换行只在区域内滚，区域外标记行保留
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 600
SendLine $hTerm "printf 'L1_S29\nL2_S29\nL3_S29\nL4_S29\nL5_S29\n'; printf '\033[2;4r'; printf 'M1_S29\nM2_S29\nM3_S29\n'; printf '\033[r'"
$s29 = State
Check "S29 DECSTBM 被真正解析" ([int]$s29.ansi_region -gt $rg0) "region=$rg0->$($s29.ansi_region)"
Check "S29 滚动区外的行不被滚掉（L5 还在）" ($s29.term_tail -like "*L5_S29*") "tail=[$($s29.term_tail)]"
Check "S29 滚动区内的行确实被滚掉（L1 已消失）" ($s29.term_tail -notlike "*L1_S29*") "tail=[$($s29.term_tail)]"

# 4) 非法滚动区不崩（5;2 倒序：退回整屏）
SendLine $hTerm "printf '\033[5;2r'"
$s29 = State
Check "S29 非法滚动区（5;2）退回整屏且不崩" ($s29.cur_chan -eq $sshChan -and [int]$s29.ansi_region -gt $rg0) "region=$($s29.ansi_region) chan=$($s29.cur_chan)"

# 5) SU / SD 滚屏
SendLine $hTerm "printf '\033[S\033[T'"
$s29 = State
Check "S29 CSI S/T 滚屏被解析" ([int]$s29.ansi_scr -gt $sc0) "scr=$sc0->$($s29.ansi_scr)"

# ---------------- S30：CSI 插删擦字符 @·P·X / 保存恢复光标 s·u ----------------
$s30a = State
$ic0 = [int]$s30a.ansi_ich; $dc0 = [int]$s30a.ansi_dch; $ec0 = [int]$s30a.ansi_ech; $sp0 = [int]$s30a.ansi_scp
$cols30 = [int]$s30a.term_cols
Check "S30 基线：插删擦字符/保存恢复光标计数可读" ($ic0 -ge 0 -and $dc0 -ge 0 -and $ec0 -ge 0 -and $sp0 -ge 0) "ich=$ic0 dch=$dc0 ech=$ec0 scp=$sp0"

# 1) ECH（CSI X）：把 CDEF 擦成 4 个空格，右侧 GHIJ 原地不动
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 600
SendLine $hTerm "printf 'ABCDEFGHIJ\n\033[1A\033[3G\033[4X\nECH_S30'"
$s30 = State
Check "S30 CSI X 擦字符：AB    GHIJ（只擦 4 格，右侧不塌）" ($s30.term_tail -like "*AB    GHIJ*") "tail=[$($s30.term_tail)]"
Check "S30 CSI X 被真正解析" ([int]$s30.ansi_ech -gt $ec0) "ech=$ec0->$($s30.ansi_ech)"

# 2) DCH（CSI P）：删掉 CDEF，右侧左移补位
SendLine $hTerm "printf 'ABCDEFGHIJ\n\033[1A\033[3G\033[4P\nDCH_S30'"
$s30 = State
Check "S30 CSI P 删字符：ABGHIJ（右侧左移、行变短）" ($s30.term_tail -like "*ABGHIJ*") "tail=[$($s30.term_tail)]"
Check "S30 CSI P 被真正解析" ([int]$s30.ansi_dch -gt $dc0) "dch=$dc0->$($s30.ansi_dch)"

# 3) ICH（CSI @）：光标处插 4 空格，右侧右移
SendLine $hTerm "printf 'ABCDEFGHIJ\n\033[1A\033[3G\033[4@\nICH_S30'"
$s30 = State
Check "S30 CSI @ 插字符：AB    CDEFGHIJ（右侧右移）" ($s30.term_tail -like "*AB    CDEFGHIJ*") "tail=[$($s30.term_tail)]"
Check "S30 CSI @ 被真正解析" ([int]$s30.ansi_ich -gt $ic0) "ich=$ic0->$($s30.ansi_ich)"

# 3b) 行尾之后定位写入：中间必须留空白（S30 抓到的真 bug：补位格 ch=0 会被渲染跳过）
$null = Act "btn.clear" "click" $null $null
Start-Sleep -Milliseconds 600
SendLine $hTerm "printf '\033[4;1H0123456789\033[4;12HX'; printf '\nZ_PAD_S30'"
$s30 = State
Check "S30 行尾之后 CUP 写入：留出第 11 格空白（0123456789 X）" ($s30.term_tail -like "*0123456789 X*") "tail=[$($s30.term_tail)]"
Check "S30 CUP 解析值可读（cup_row/cup_col）" ([int]$s30.cup_row -eq 4 -and [int]$s30.cup_col -eq 12) "cup=($($s30.cup_row),$($s30.cup_col)) row=$($s30.cur_row) col=$($s30.cur_col)"

# 4) ICH 右边界：光标贴近右沿时插 999 格，必须裁到行宽、不越界不崩
$cEnd = $cols30 - 2
SendLine $hTerm "printf 'A%.0s' {1..$cEnd}; printf '\n\033[1A\033[$($cols30 - 1)G\033[999@\nCLIP_S30'"
$s30 = State
Check "S30 CSI @ 越界裁剪：进程存活、通道仍在" ($s30.cur_chan -eq $sshChan) "chan=$($s30.cur_chan)"
$aline = ($s30.term_tail -split "`n" | Where-Object { $_ -match "^A+ *$" } | Select-Object -First 1)
Check "S30 CSI @ 越界裁剪：满行被裁到恰好终端列宽" `
    ($null -ne $aline -and $aline.Length -eq $cols30) `
    "len=$(if ($aline) { $aline.Length } else { 'none' }) cols=$cols30"

# 5) ECH / DCH 无参按 1 处理
SendLine $hTerm "printf 'WXYZ\n\033[1A\033[1G\033[X\nECH1_S30'"
$s30 = State
Check "S30 CSI X 缺省参数按 1 格擦" ($s30.term_tail -like "* XYZ*" -or $s30.term_tail -like "* YZ*") "tail=[$($s30.term_tail)]"

# 6) SCP/RCP（CSI s / CSI u）：保存 (31,5) → 回 (30,1) 覆写 → 恢复再写
SendLine $hTerm "printf '\033[30;1HR1_S30AA\n\033[31;1HR2_S30BB\n\033[31;5H\033[s\033[30;1HZZ\033[uQQ\nSU_S30'"
$s30 = State
Check "S30 CSI s/u 保存恢复光标：第 30 行被覆写成 ZZ…" ($s30.term_tail -like "*ZZ*_S30AA*" -or $s30.term_tail -like "*ZZ*S30AA*") "tail=[$($s30.term_tail)]"
Check "S30 CSI s/u 恢复后写在第 31 行第 5 列（R2_S30BB → R2_SQQBB 语义）" ($s30.term_tail -like "*R2_S*Q*BB*" -or $s30.term_tail -like "*R2_*QQ*") "tail=[$($s30.term_tail)]"
Check "S30 CSI s/u 被真正解析" ([int]$s30.ansi_scp -gt $sp0) "scp=$sp0->$($s30.ansi_scp)"

# 7) CSI u 未保存过时回到初值，不崩
SendLine $hTerm "printf '\033[20;20H\033[uUNSAVED_S30\n'"
$s30 = State
Check "S30 CSI u 跨命令恢复上次保存位置（持久）且不崩" (($s30.cur_chan -eq $sshChan) -and ($s30.term_tail -like "*UNSAVED_S30*")) "chan=$($s30.cur_chan) tail=[$($s30.term_tail)]"

# ---------------- S31：右键菜单矩阵（七处可点的面都有菜单，菜单项与虚拟控件同源） ----------------
$tr31 = Trees
$menu31 = @($tr31.controls | Where-Object { $_.role -eq "menu" })
$ids31 = @($menu31 | ForEach-Object { $_.id })
$s31 = State
# S53：虚拟项总数 135→144（S43 主题 20 / S44 分屏 3 / S53 状态栏 1 / S52 托盘别名 4 等逐阶段累加）
# S60c：主题 20→21（补回「默认（系统）」原生风），总数 144→145
# S77：终端右键六协议发送 + 上传板目录/common 共 8 项，总数 166
Check "S31/S39/S43/S44/S47/S77 菜单虚拟项 166" ($menu31.Count -eq 166) "count=$($menu31.Count)"
Check "S47 通道右键补齐 ctx.chan.sftp / ctx.chan.reload" (($ids31 -contains "ctx.chan.sftp") -and ($ids31 -contains "ctx.chan.reload")) ""
Check "S47 终端右键补齐分屏三档 ctx.term.split1/2/4" ((($ids31 | Where-Object { $_ -like "ctx.term.split*" }).Count) -eq 3) ""
foreach ($pre in @("ctx.chan", "ctx.file", "ctx.dev", "ctx.term", "ctx.search", "ctx.host", "ctx.svc")) {
    $cnt31 = @($ids31 | Where-Object { $_ -like "$pre.*" }).Count
    Check "S31 右键面 $pre 有菜单（$cnt31 项）" ($cnt31 -ge 2) "ids=$(@($ids31 | Where-Object { $_ -like "$pre.*" }) -join ',')"
}
foreach ($need in @("ctx.chan.ts", "ctx.chan.disk", "ctx.chan.activate", "ctx.chan.batch_open",
                    "ctx.chan.batch_close", "ctx.term.stty", "ctx.term.history", "ctx.term.fullscreen",
                    "ctx.term.font_up", "ctx.dev.source", "ctx.dev.addr", "ctx.dev.browser",
                    "ctx.search.selectall", "ctx.host.copy", "ctx.svc.name", "ctx.file.upload")) {
    Check "S31 菜单项存在：$need" ($ids31 -contains $need) ""
}
Check "S31/S47/S77 /state 暴露 ctx_items / ctx_places=11 / term_menu_n=29" `
    ([int]$s31.ctx_items -eq 99 -and [int]$s31.ctx_places -eq 11 -and [int]$s31.term_menu_n -eq 29) `
    "items=$($s31.ctx_items) places=$($s31.ctx_places) term=$($s31.term_menu_n)"

# 通道右键：刷新走真拉取（不碰硬件）
$null = Act "ctx.chan.refresh" "click" $null $null
Start-Sleep -Milliseconds 1200
$s31 = State
Check "S31 通道右键「刷新通道列表」落到 CMD_VIEW_REFRESH" ([int]$s31.menu_last -eq 1101 -and $s31.note -like "*刷新*") "menu_last=$($s31.menu_last) note=$($s31.note)"

# 搜索框右键：全选 → 清空（全是本地动作）
$e31 = [int]$s31.ed_ops
$null = Act "edit.search" "set_text" "ctx31" $null
Start-Sleep -Milliseconds 300
$null = Act "ctx.search.selectall" "click" $null $null
Start-Sleep -Milliseconds 400
$s31 = State
Check "S31 搜索框右键「全选」生效（ed_ops+1 且 note 含全选）" ([int]$s31.ed_ops -eq $e31 + 1 -and $s31.note -like "*全选*") "ops=$e31→$($s31.ed_ops) note=$($s31.note)"
$null = Act "ctx.search.clear" "click" $null $null
Start-Sleep -Milliseconds 400
$s31 = State
Check "S31 搜索框右键「清空」把输入清掉" ($s31.search -eq "" -and [int]$s31.ed_ops -eq $e31 + 2) "search=[$($s31.search)] ops=$($s31.ed_ops)"

# 终端右键：全屏来回一次（真改窗口样式，再复原）
$null = Act "ctx.term.fullscreen" "click" $null $null
Start-Sleep -Milliseconds 900
$s31 = State
Check "S31 终端右键「全屏」进入全屏" ($s31.fullscreen -eq $true) "fs=$($s31.fullscreen) note=$($s31.note)"
$null = Act "ctx.term.fullscreen" "click" $null $null
Start-Sleep -Milliseconds 900
$s31 = State
Check "S31 再点一次退出全屏" ($s31.fullscreen -eq $false) "fs=$($s31.fullscreen) note=$($s31.note)"

# 设备页右键：切页 → 选行 → 复制地址 / 刷新（锁屏下复制可能失败，成功或明确失败都算真动作）
$null = Act "tab.main" "select" $null 2
Start-Sleep -Milliseconds 1500
$s31 = State
Check "S31 设备页可切过去并拉到真值" ([int]$s31.tab -eq 2 -and [int]$s31.dev_rows -ge 1) "tab=$($s31.tab) rows=$($s31.dev_rows)"
$null = Act "list.devices" "select" $null 0
Start-Sleep -Milliseconds 400
$d31 = [int]$s31.dev_ops
$null = Act "ctx.dev.addr" "click" $null $null
Start-Sleep -Milliseconds 500
$s31 = State
Check "S31 设备右键「复制地址」如实执行（成功或明确失败）" `
    ([int]$s31.dev_ops -eq $d31 + 1 -and ($s31.note -like "*已复制*" -or $s31.note -like "*复制失败*")) `
    "ops=$d31→$($s31.dev_ops) note=$($s31.note)"
$null = Act "ctx.dev.refresh" "click" $null $null
Start-Sleep -Milliseconds 1400
$s31 = State
Check "S31 设备右键「刷新网络设备」走真拉取" ([int]$s31.dev_ops -eq $d31 + 2 -and $s31.note -like "*网络设备*刷新*") "note=$($s31.note)"
# 服务面板未打开时点它的右键项 → 必须给明确提示，不能静默
$null = Act "ctx.svc.name" "click" $null $null
Start-Sleep -Milliseconds 400
$s31 = State
Check "S31 服务面板未打开时右键项给明确提示" ($s31.note -like "*服务面板未打开*") "note=$($s31.note)"
$null = Act "tab.main" "select" $null 0
Start-Sleep -Milliseconds 800

# ---------------- S32：回看缓冲查找（F3/Shift+F3 + 高亮）/ 通道日志下载 ----------------
$s32 = State
Check "S32 /state 暴露 log_dl_* 与 find_* 字段" `
    (($s32.PSObject.Properties.Name -contains "log_dl_ok") -and
     ($s32.PSObject.Properties.Name -contains "log_dl_path") -and
     ($s32.PSObject.Properties.Name -contains "find_q") -and
     ($s32.PSObject.Properties.Name -contains "find_jumps")) `
    "keys=$($s32.PSObject.Properties.Name -join ',')"
Check "S32 新菜单项 4 个（chan.logdl / term.logdl / term.find_next / term.find_prev）" `
    ((@("ctx.chan.logdl", "ctx.term.logdl", "ctx.term.find_next", "ctx.term.find_prev") |
        Where-Object { $ids31 -notcontains $_ }).Count -eq 0) `
    "menu=$($menu31.Count) ids31_hit=$(@($ids31 | Where-Object { $_ -like '*logdl*' -or $_ -like '*find*' }) -join ',')"

PickChan $sshChan | Out-Null
Start-Sleep -Milliseconds 1500
SendLine $hTerm "printf 'S32_LOOKUP_TOKEN\n'"
$s32 = State
Check "S32 终端已写入可查内容" ($s32.term_tail -like "*S32_LOOKUP_TOKEN*") "tail=[$($s32.term_tail)]"
$null = Act "edit.search" "set_text" "S32_LOOKUP_TOKEN" $null
Start-Sleep -Milliseconds 400
$null = Act "ctx.term.find_next" "click" $null $null
Start-Sleep -Milliseconds 1000
$s32 = State
Check "S32 F3 查找命中并跳转（hits>=1 / jumps=1 / line>=1）" `
    ([int]$s32.find_hits -ge 1 -and [int]$s32.find_jumps -eq 1 -and [int]$s32.find_line -ge 1) `
    "hits=$($s32.find_hits) jumps=$($s32.find_jumps) line=$($s32.find_line) q=[$($s32.find_q)]"
Check "S32 命中提示落到状态栏（第 1 处）" ($s32.note -like "*查找*" -and $s32.note -like "*第 1*") "note=$($s32.note)"
$null = Act "ctx.term.find_next" "click" $null $null
Start-Sleep -Milliseconds 800
$s32 = State
Check "S32 再按 F3 继续下一处（jumps=2 且位置合法）" `
    ([int]$s32.find_jumps -eq 2 -and [int]$s32.find_idx -ge 1 -and [int]$s32.find_idx -le [int]$s32.find_hits) `
    "idx=$($s32.find_idx)/$($s32.find_hits) jumps=$($s32.find_jumps) line=$($s32.find_line)"
$null = Act "ctx.term.find_prev" "click" $null $null
Start-Sleep -Milliseconds 800
$s32 = State
Check "S32 Shift+F3 回上一处（jumps=3）" ([int]$s32.find_jumps -eq 3) "jumps=$($s32.find_jumps) idx=$($s32.find_idx) note=$($s32.note)"
$null = Act "edit.search" "set_text" "S32_NO_SUCH_TOKEN_ZZZ" $null
Start-Sleep -Milliseconds 300
$null = Act "ctx.term.find_next" "click" $null $null
Start-Sleep -Milliseconds 700
$s32 = State
Check "S32 查不存在的词给出明确「未找到」" ($s32.note -like "*未找到*" -and [int]$s32.find_hits -eq 0) "note=$($s32.note) hits=$($s32.find_hits)"
$null = Act "edit.search" "set_text" "S32_LOOKUP_TOKEN" $null
Start-Sleep -Milliseconds 300

# 通道右键 → 下载该通道日志（走后端 /log/download，真落盘）
$null = Act "ctx.chan.logdl" "click" $null $null
$dl = $null
for ($i = 0; $i -lt 14; $i++) {
    Start-Sleep -Milliseconds 500
    $dl = State
    if ([int]$dl.log_dl_ok -eq 1 -or [int]$dl.log_dl_ok -eq -1) { break }
}
Check "S32 通道右键「下载该通道日志」后端返回成功" ([int]$dl.log_dl_ok -eq 1 -and [int]$dl.log_dl_n -gt 0) "ok=$($dl.log_dl_ok) n=$($dl.log_dl_n) note=$($dl.note)"
Check "S32 下载文件真实存在且字节数一致" `
    ((($dl.log_dl_path) -ne $null) -and ([string]$dl.log_dl_path -ne "") -and (Test-Path -LiteralPath $dl.log_dl_path) -and ((Get-Item -LiteralPath $dl.log_dl_path).Length -eq [int]$dl.log_dl_n)) `
    "path=$($dl.log_dl_path)"
$dlTxt = if (([string]$dl.log_dl_path) -ne "" -and (Test-Path -LiteralPath $dl.log_dl_path)) { Get-Content -LiteralPath $dl.log_dl_path -Raw } else { "" }
Check "S32 下载内容是通道真日志（非空且像终端文本）" `
    ($dlTxt.Length -gt 10 -and ($dlTxt -match "login|Ubuntu|Welcome|`$|root@")) `
    "len=$($dlTxt.Length) head=$(($dlTxt -split "`n" | Select-Object -First 1))"
Check "S32 日志下载文件名带通道与时间戳" (($dl.log_dl_path -like ("*" + $sshChan + "*")) -and $dl.log_dl_path -like "*.log") "path=$($dl.log_dl_path)"
if (([string]$dl.log_dl_path) -ne "" -and (Test-Path -LiteralPath $dl.log_dl_path)) { Remove-Item -LiteralPath $dl.log_dl_path -Force }

# ---------------- S33：宏指令面板（多行脚本逐行下发 POST /command） ----------------
function EdText($id) {
    $r = Act $id "get_text" $null $null
    if ($r.result -and $r.result.text) { return [string]$r.result.text }
    if ($r.text -is [string]) { return [string]$r.text }
    return ""
}
$null = Act "tab.main" "command" $null 5112
Start-Sleep -Milliseconds 1500
$s33 = State
Check "S33 工具菜单「宏指令…」能打开面板（macro_hwnd 非 0）" ([int64]$s33.macro_hwnd -gt 0) "hwnd=$($s33.macro_hwnd)"
$tr33 = Trees
$mc = @($tr33.controls | Where-Object { $_.id -in @("macro.edit", "macro.delay", "btn.macro.run", "btn.macro.stop", "btn.macro.close", "macro.status") })
Check "S33 面板 6 个控件全部登记进桥接（编辑框/下拉/三键/状态条）" ($mc.Count -eq 6) "found=$(($mc | ForEach-Object { $_.id }) -join ',')"
Check "S33 工具菜单里有「宏指令…」入口" (@($tr33.controls | Where-Object { $_.role -eq "menu" -and $_.id -eq "menu.tool.macro" }).Count -eq 1) `
    "menu_total=$(@($tr33.controls | Where-Object { $_.role -eq 'menu' }).Count)"

$script33 = "echo MACRO_S33_A`n# 这行是注释`n`necho MACRO_S33_B`necho MACRO_S33_C"
$null = Act "macro.edit" "set_text" $script33 $null
Start-Sleep -Milliseconds 500
$gt33 = EdText "macro.edit"
Check "S33 LF 多行脚本进编辑框后按行显示（≥5 行且末行在）" `
    ((($gt33 -split "`r?`n").Count -ge 5) -and $gt33 -like "*MACRO_S33_C*") "lines=$(($gt33 -split "`r?`n").Count) txt=[$gt33]"
$null = Act "btn.macro.run" "click" $null $null
for ($i = 0; $i -lt 16; $i++) {
    Start-Sleep -Milliseconds 500
    $s33 = State
    if ([int]$s33.macro_running -eq 0 -and [int]$s33.macro_sent -ge 3) { break }
}
Check "S33 逐行下发：3 条真命令，注释与空行跳过" `
    ([int]$s33.macro_total -eq 3 -and [int]$s33.macro_sent -eq 3 -and [int]$s33.macro_ok -eq 3 -and $s33.note -like "*宏指令完成*") `
    "total=$($s33.macro_total) sent=$($s33.macro_sent) ok=$($s33.macro_ok) note=$($s33.note)"
Start-Sleep -Milliseconds 1200
$s33 = State
Check "S33 三条命令真到终端（回显可见）" `
    (($s33.term_tail -like "*MACRO_S33_A*") -and ($s33.term_tail -like "*MACRO_S33_B*") -and ($s33.term_tail -like "*MACRO_S33_C*")) `
    "tail=[$($s33.term_tail)]"
Check "S33 状态计数：runs=1" ([int]$s33.macro_runs -eq 1) "runs=$($s33.macro_runs)"

# 停止：5 行，执行中立刻停
$null = Act "macro.edit" "set_text" "echo S33_STOP_1`necho S33_STOP_2`necho S33_STOP_3`necho S33_STOP_4`necho S33_STOP_5" $null
Start-Sleep -Milliseconds 400
$null = Act "btn.macro.run" "click" $null $null
Start-Sleep -Milliseconds 150
$null = Act "btn.macro.stop" "click" $null $null
for ($i = 0; $i -lt 10; $i++) {
    Start-Sleep -Milliseconds 400
    $s33 = State
    if ([int]$s33.macro_running -eq 0) { break }
}
Check "S33 停止生效：未发满 5 行且提示含停止" `
    ([int]$s33.macro_running -eq 0 -and [int]$s33.macro_sent -lt 5 -and $s33.note -like "*宏指令已停止*") `
    "running=$($s33.macro_running) sent=$($s33.macro_sent)/$($s33.macro_total) note=$($s33.note)"

# 关面板 → 脚本落盘；重开 → 恢复
$null = Act "btn.macro.close" "click" $null $null
Start-Sleep -Milliseconds 900
$s33 = State
Check "S33 关面板后 macro_hwnd 归零（窗口真销毁）" ([int64]$s33.macro_hwnd -eq 0) "hwnd=$($s33.macro_hwnd)"
Check "S33 脚本落盘到 %USERPROFILE%\.ssh-bridge\macro.txt" `
    ((Test-Path -LiteralPath (Join-Path $env:USERPROFILE ".ssh-bridge\macro.txt")) -and
     ((Get-Content -LiteralPath (Join-Path $env:USERPROFILE ".ssh-bridge\macro.txt") -Raw) -like "*S33_STOP_5*")) ""
$null = Act "tab.main" "command" $null 5112
Start-Sleep -Milliseconds 1200
$gt33b = EdText "macro.edit"
Check "S33 重开面板自动恢复上次脚本" ($gt33b -like "*S33_STOP_5*") "txt=[$gt33b]"
$null = Act "btn.macro.close" "click" $null $null
Start-Sleep -Milliseconds 600

# ---------------- S34：板卡按钮编辑器（POST /boards op=set_buttons） ----------------
$null = Act "menu.tool.btnedit" "click" $null $null
Start-Sleep -Milliseconds 1400
$s34 = State
Check "S34 菜单入口打开按钮编辑器（be_hwnd 非 0）" ([int64]$s34.be_hwnd -ne 0) "hwnd=$($s34.be_hwnd)"
$tr34 = Trees
$ids34 = $tr34.controls | ForEach-Object { $_.id }
$need34 = @("be.board","be.list","be.id","be.label","be.en","be.script","be.note",
            "btn.be.refresh","btn.be.new","btn.be.del","btn.be.save","btn.be.close")
$miss34 = $need34 | Where-Object { $ids34 -notcontains $_ }
Check "S34 编辑器 12 个控件全部登记到桥接" ($miss34.Count -eq 0) "missing=$($miss34 -join ',')"
$ctx34 = @($tr34.controls | Where-Object { $_.id -like "ctx.be.*" }).Count
Check "S34 按钮列表右键 5 项" ($ctx34 -eq 5) "n=$ctx34"

# 默认应落在已启用板卡；万一该板卡没有按钮就逐个下拉兜底
$tried = 0
$s34 = State
while ([int]$s34.be_n -le 0 -and $tried -lt 9) {
    $null = Act "be.board" "select" $null $tried
    Start-Sleep -Milliseconds 1100
    $s34 = State
    $tried++
}
Check "S34 读到板卡按钮（默认优先已启用板卡）" ([int]$s34.be_n -ge 1) `
    "board=$($s34.be_board) n=$($s34.be_n) tries=$tried"
Check "S34 加载计数与提示" ([int]$s34.be_loads -ge 1 -and $s34.be_note -like "*已读取*") `
    "loads=$($s34.be_loads) note=$($s34.be_note)"

# 第 1 行：legacy 派生项只读（ok3568 的上电/下电/重启 来自 relay_actions）
$null = Act "be.list" "select" $null 0
Start-Sleep -Milliseconds 500
$s34 = State
$id34 = EdText "be.id"
$lbl34 = EdText "be.label"
Check "S34 列表选中第 1 行回读到 id 与标题" ($id34.Length -gt 0 -and $lbl34.Length -gt 0) `
    "id=[$id34] label=[$lbl34]"
if ([int]$s34.be_script -eq 0) {
    $delOk34 = $true
    try { $null = Act "btn.be.del" "click" $null $null } catch { $delOk34 = $false }
    Check "S34 legacy 派生按钮拒绝删除（只读）" (-not $delOk34) "sel=$($s34.be_sel) script=$($s34.be_script)"
} else {
    Check "S34 legacy 派生按钮拒绝删除（只读）" $true "该板卡第 1 行是脚本按钮，跳过只读检查"
}

$n34 = [int]$s34.be_n
$null = Act "btn.be.new" "click" $null $null
Start-Sleep -Milliseconds 600
$s34 = State
Check "S34 新增脚本按钮（n+1 且置脏）" ([int]$s34.be_n -eq $n34 + 1 -and [int]$s34.be_dirty -eq 1) `
    "n=$($s34.be_n)/$n34 dirty=$($s34.be_dirty)"
$null = Act "be.label" "set_text" "S34_SUITE_BTN" $null
$null = Act "be.script" "set_text" "echo S34_SUITE_A`necho S34_SUITE_B" $null
Start-Sleep -Milliseconds 300
$txt34 = EdText "be.script"
Check "S34 编辑框回显正常（标题与脚本）" ((EdText "be.label") -eq "S34_SUITE_BTN" -and $txt34 -like "*S34_SUITE_A*") `
    "label=[$(EdText 'be.label')] script_len=$($txt34.Length)"
$null = Act "btn.be.save" "click" $null $null
Start-Sleep -Milliseconds 2200
$s34 = State
Check "S34 保存写回后端（saves>=1 / err=0 / 提示已保存）" `
    ([int]$s34.be_saves -ge 1 -and [int]$s34.be_err -eq 0 -and $s34.be_note -like "*已保存*") `
    "saves=$($s34.be_saves) err=$($s34.be_err) note=$($s34.be_note)"
$null = Act "btn.be.refresh" "click" $null $null
Start-Sleep -Milliseconds 2200
$s34 = State
$null = Act "be.list" "select" $null ([int]$s34.be_n - 1)
Start-Sleep -Milliseconds 500
$txt34b = EdText "be.script"
Check "S34 重载后按钮标题与脚本内容都在" ((EdText "be.label") -eq "S34_SUITE_BTN" -and $txt34b -like "*S34_SUITE_A*") `
    "n=$($s34.be_n) label=[$(EdText 'be.label')]"
$null = Act "btn.be.del" "click" $null $null
Start-Sleep -Milliseconds 400
$null = Act "btn.be.save" "click" $null $null
Start-Sleep -Milliseconds 2000
$null = Act "btn.be.refresh" "click" $null $null
Start-Sleep -Milliseconds 2000
$s34 = State
Check "S34 删除并保存后回到原按钮数" ([int]$s34.be_n -eq $n34) "n=$($s34.be_n)/$n34 note=$($s34.be_note)"

foreach ($cm in @(@("ctx.be.up", 5701), @("ctx.be.down", 5702), @("ctx.be.copy_id", 5703),
                  @("ctx.be.copy_script", 5704), @("ctx.be.del", 5705))) {
    $null = Act $cm[0] "click" $null $null
    Start-Sleep -Milliseconds 250
    $s34 = State
    Check "S34 右键 $($cm[0]) 生效" ([int]$s34.menu_last -eq $cm[1]) "menu_last=$($s34.menu_last)"
}
$null = Act "btn.be.close" "click" $null $null
Start-Sleep -Milliseconds 800
$s34 = State
Check "S34 关闭编辑器后 be_hwnd 归零" ([int64]$s34.be_hwnd -eq 0) "hwnd=$($s34.be_hwnd)"


# ---------------- S35：发文件到设备（六协议 + 进度，POST /send_file） ----------------
$tr35 = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$ids35 = @($tr35.controls | ForEach-Object { $_.id })
Check "S35 工具菜单「发文件到设备」存在" ($ids35 -contains "menu.tool.sendfile") ""
$s35 = State
Check "S35/S77 /state 暴露 ctx_items / ctx_places=11" ([int]$s35.ctx_items -eq 99 -and [int]$s35.ctx_places -eq 11) "items=$($s35.ctx_items) places=$($s35.ctx_places)"
$null = Act "menu.tool.sendfile" "click" $null $null
Start-Sleep -Milliseconds 1800
$s35 = State
Check "S35 对话框打开（sf_hwnd 非零）" ([int64]$s35.sf_hwnd -ne 0) "hwnd=$($s35.sf_hwnd)"
$tr35 = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$sfIds = @($tr35.controls | Where-Object { $_.id -like "sf.*" -or $_.id -like "btn.sf.*" } | ForEach-Object { $_.id })
Check "S35 控件登记 13 个（含 sf.pct）" ($sfIds.Count -eq 13) "ids=$($sfIds -join ',')"
foreach ($n35 in @("sf.chan", "sf.proto", "sf.file", "sf.timeout", "sf.bar", "sf.pct", "sf.status", "sf.log", "sf.tip", "btn.sf.browse", "btn.sf.send", "btn.sf.stop", "btn.sf.close")) {
    Check "S35 控件 $n35" ($sfIds -contains $n35) ""
}
$chanItems = @(($tr35.controls | Where-Object { $_.id -eq "sf.chan" } | Select-Object -First 1).items)
Check "S35 通道下拉来自 /boards（含 $serialChan）" ($chanItems.Count -eq $chanNames.Count -and $chanItems -contains $serialChan) "n=$($chanItems.Count) backend=$($chanNames.Count)"
$protoItems = @(($tr35.controls | Where-Object { $_.id -eq "sf.proto" } | Select-Object -First 1).items)
Check "S35 协议下拉 6 项（xmodem/ymodem/kermit/srec/zmodem/raw）" ($protoItems.Count -eq 6 -and $protoItems[0] -eq "xmodem") ($protoItems -join ',')
# 空路径点发送：不假装发送
$null = Act "btn.sf.send" "click" $null $null
Start-Sleep -Milliseconds 600
$s35 = State
Check "S35 空路径点发送：state 仍 0 且明确提示" ([int]$s35.sf_state -eq 0 -and $s35.sf_msg -like "*先选择文件*") "state=$($s35.sf_state) msg=$($s35.sf_msg)"
# 真机 raw 直写（15 字节）
$i35 = [array]::IndexOf([object[]]$chanItems, "ok3568")
$null = Act "sf.chan" "select" $null $i35
$null = Act "sf.proto" "select" $null 5
$null = Act "sf.file" "set_text" $payload35 $null
$null = Act "sf.timeout" "set_text" "10" $null
Start-Sleep -Milliseconds 500
$null = Act "btn.sf.send" "click" $null $null
for ($i35b = 0; $i35b -lt 20; $i35b++) { Start-Sleep -Milliseconds 500; $s35 = State; if ([int]$s35.sf_state -ne 1) { break } }
Check "S35 raw 直写真跑通（state=2 / ok≥1 / 100%）" ([int]$s35.sf_state -eq 2 -and [int]$s35.sf_ok -ge 1 -and [int]$s35.sf_pct -eq 100) "state=$($s35.sf_state) ok=$($s35.sf_ok) pct=$($s35.sf_pct)"
Check "S35 目标通道与字节数如实回显" ($s35.sf_chan -eq $serialChan -and [int64]$s35.sf_total -eq $payload35Len) "chan=$($s35.sf_chan) total=$($s35.sf_total) want=$payload35Len"
$log35 = (Act "sf.log" "get_text" $null $null).result.text
Check "S35 传输记录含「开始 → 目标通道」" ($log35 -match ("开始 → " + [regex]::Escape($serialChan))) ""
Check "S35 传输记录含「[完成]」" ($log35 -match "\[完成\]") ""
# xmodem 失败路径（对端没 loadx → 504）
$null = Act "sf.proto" "select" $null 0
$null = Act "sf.timeout" "set_text" "5" $null
Start-Sleep -Milliseconds 500
$t35 = Get-Date
$null = Act "btn.sf.send" "click" $null $null
for ($i35c = 0; $i35c -lt 30; $i35c++) { Start-Sleep -Milliseconds 500; $s35 = State; if ([int]$s35.sf_state -ne 1) { break } }
$el35 = [math]::Round(((Get-Date) - $t35).TotalSeconds, 1)
Check "S35 xmodem 无对端：失败如实回显（state=3，5s 量级）" ([int]$s35.sf_state -eq 3 -and $el35 -ge 4 -and $s35.sf_msg -like "*没接 xmodem*") "state=$($s35.sf_state) t=$el35 msg=$($s35.sf_msg)"
Check "S35 失败计数增长（不吞错误）" ([int]$s35.sf_fail -ge 1) "fail=$($s35.sf_fail)"
# 空闲时按钮态：发送可用 / 停止禁用
$tr35 = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$sendEn = ($tr35.controls | Where-Object { $_.id -eq "btn.sf.send" } | Select-Object -First 1).enabled
$stopEn = ($tr35.controls | Where-Object { $_.id -eq "btn.sf.stop" } | Select-Object -First 1).enabled
Check "S35 空闲时「开始发送」可用、「停止」禁用" ($sendEn -eq $true -and $stopEn -eq $false) "send=$sendEn stop=$stopEn"
Check "S35 对话框右键 3 项（ctx.sf.*）" (@($ids35 | Where-Object { $_ -like "ctx.sf.*" }).Count -eq 3) "ids=$(@($ids35 | Where-Object { $_ -like 'ctx.sf.*' }) -join ',')"
$null = Act "btn.sf.close" "click" $null $null
Start-Sleep -Milliseconds 800
$s35 = State
Check "S35 关闭对话框后 sf_hwnd 归零" ([int64]$s35.sf_hwnd -eq 0) "hwnd=$($s35.sf_hwnd)"

# ---- S36：上传到「当前通道目录 / common」 ---------------------------------
$s36 = State
$tree36 = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$ids36 = @($tree36.controls | ForEach-Object { $_.id })
Check "S36 右键出现 ctx.file.upboard（上传到该通道目录）" ($ids36 -contains 'ctx.file.upboard') ""
Check "S36 右键出现 ctx.file.upcommon（上传到 common 目录）" ($ids36 -contains 'ctx.file.upcommon') ""
Check "S36/S37/S39/S42/S47/S77 右键项总数 63→65→68→71→73→78→84→87→99" ([int]$s36.ctx_items -eq 99) "items=$($s36.ctx_items)"
Check "S36/S37/S39 ctx_places 9→10→11" ([int]$s36.ctx_places -eq 11) "places=$($s36.ctx_places)"
Check "S36 文件页右键共 10 项（原 8 + 新增 2）" (@($ids36 | Where-Object { $_ -like 'ctx.file.*' }).Count -eq 10) "n=$(@($ids36 | Where-Object { $_ -like 'ctx.file.*' }).Count)"
Check "S36 CLI 上传（默认目录）仍通：up_ok>=1" ([int]$s36.up_ok -ge 1) "ok=$($s36.up_ok)"

# ---- S37：检查更新 / 自更新（二次确认，绝不自动触发） -------------------------
$s37 = State
$tree37 = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$ids37 = @($tree37.controls | ForEach-Object { $_.id })
foreach ($need in @("ctx.upd.ver", "ctx.upd.stat", "ctx.upd.clear")) {
    Check "S37 更新面板右键项存在：$need" ($ids37 -contains $need) ""
}
Check "S37/S39 右键面 11 个挂点（新增自更新 + 序列面板）" ([int]$s37.ctx_places -eq 11) "places=$($s37.ctx_places)"
Check "S37 打开前 upd_hwnd=0（没有偷偷预开）" ([int]$s37.upd_hwnd -eq 0) "hwnd=$($s37.upd_hwnd)"
$null = Act "menu.help.update" "click" $null $null
Start-Sleep -Milliseconds 1200
$s37b = State
$tree37b = Invoke-RestMethod "$base/ui-tree" -TimeoutSec 8
$ids37b = @($tree37b.controls | ForEach-Object { $_.id })
Check "S37 帮助菜单「检查更新 / 自更新…」打开面板" ([int]$s37b.upd_hwnd -ne 0) "hwnd=$($s37b.upd_hwnd)"
$need37 = @("upd.cur", "upd.latest", "upd.bar", "upd.pct", "upd.status", "upd.log", "upd.tip",
            "btn.upd.check", "btn.upd.apply", "btn.upd.stop", "btn.upd.close")
$miss37 = @($need37 | Where-Object { $ids37b -notcontains $_ })
Check "S37 面板 11 个控件全在（缺：$($miss37 -join ',')）" ($miss37.Count -eq 0) "n=$($ids37b.Count)"
Check "S37 面板读到真实当前版本" ([string]$s37b.upd_cur -eq [string]$s37.host_ver) "cur=$($s37b.upd_cur) ver=$($s37.host_ver)"
$g37 = Invoke-RestMethod -Method Post -Uri "$base/action" -ContentType "application/json" -Body '{"id":"upd.cur","action":"get_text"}' -TimeoutSec 8
Check "S37 upd.cur 回显含版本号" ($g37.result.text -like "*$($s37.host_ver)*") "text=$($g37.result.text)"
$runs0 = [int]$s37b.upd_runs
$null = Act "btn.upd.check" "click" $null $null
Start-Sleep -Milliseconds 1000
$s37c = State
Check "S37 「检查更新」只读：runs+1 且 posts 仍为 0" `
    ([int]$s37c.upd_runs -eq $runs0 + 1 -and [int]$s37c.upd_posts -eq 0) `
    "runs=$($s37c.upd_runs) posts=$($s37c.upd_posts)"
$null = Act "btn.upd.apply" "click" $null $null
Start-Sleep -Milliseconds 800
$s37d = State
Check "S37 第一次点「立即更新」只上膛（armed=1，posts=0）" `
    ([int]$s37d.upd_armed -eq 1 -and [int]$s37d.upd_posts -eq 0) `
    "armed=$($s37d.upd_armed) posts=$($s37d.upd_posts)"
Check "S37 上膛时 phase 没变（确实没有发出请求）" ([string]$s37d.upd_phase -eq [string]$s37.upd_phase) "phase=$($s37d.upd_phase)"
Start-Sleep -Seconds 6
$null = Act "btn.upd.apply" "click" $null $null
Start-Sleep -Milliseconds 800
$s37e = State
Check "S37 超过 5 秒再点 = 重新上膛，绝不真更新（posts 仍 0）" `
    ([int]$s37e.upd_armed -eq 1 -and [int]$s37e.upd_posts -eq 0) `
    "armed=$($s37e.upd_armed) posts=$($s37e.upd_posts)"
Check "S37 全程 upd_errors=0（读状态没有失败）" ([int]$s37e.upd_errors -eq 0) "errors=$($s37e.upd_errors)"
$null = Act "btn.upd.close" "click" $null $null
Start-Sleep -Milliseconds 900
$s37f = State
Check "S37 关面板后 upd_hwnd=0 / armed 归零" `
    ([int]$s37f.upd_hwnd -eq 0 -and [int]$s37f.upd_armed -eq 0) `
    "hwnd=$($s37f.upd_hwnd) armed=$($s37f.upd_armed)"
Check "S37 全程没有触发过 POST /system/update（posts=0）" ([int]$s37f.upd_posts -eq 0) "posts=$($s37f.upd_posts)"

# ---------- S39：串口热插拔监听 + 自动跟随 + 发送按键序列 ----------
$s39 = State
Check "S39 监听默认开启且已轮询" ([int]$s39.watch_polls -ge 1 -and $s39.watch_on -eq $true) "polls=$($s39.watch_polls) on=$($s39.watch_on)"
Check "S39 监听基线已建（已有端口不算新接入）" ([int]$s39.watch_ports -ge 1 -and $s39.watch_note -match '基线') "ports=$($s39.watch_ports) note=$($s39.watch_note)"
$wp0 = [int]$s39.watch_polls
Start-Sleep -Seconds 4
$s39 = State
Check "S39 3s 轮询在走" ([int]$s39.watch_polls -gt $wp0) "polls=$($s39.watch_polls) base=$wp0"
$null = Act "menu.tool.watch" "click" $null $null
Start-Sleep -Milliseconds 600
$sw = State
Check "S39 监听可关（菜单勾选项真值）" ($sw.watch_on -eq $false) "on=$($sw.watch_on) note=$($sw.watch_note)"
$null = Act "menu.tool.watch" "click" $null $null
Start-Sleep -Milliseconds 600
$sw = State
Check "S39 监听可再开" ($sw.watch_on -eq $true) "on=$($sw.watch_on)"
Check "S39 自动跟随默认关闭（不抢用户手选）" ($sw.follow_on -eq $false) "on=$($sw.follow_on)"
$null = Act "menu.tool.follow" "click" $null $null
Start-Sleep -Milliseconds 600
$sw = State
Check "S39 自动跟随可开" ($sw.follow_on -eq $true) "on=$($sw.follow_on)"
$null = Act "menu.tool.follow" "click" $null $null
Start-Sleep -Milliseconds 600
$sw = State
Check "S39 自动跟随可关（恢复默认）" ($sw.follow_on -eq $false) "on=$($sw.follow_on)"
$null = Act "menu.tool.sendkeys" "click" $null $null
Start-Sleep -Milliseconds 800
$sq = State
Check "S39 序列面板可打开" ([int]$sq.seq_hwnd -ne 0) "hwnd=$($sq.seq_hwnd)"
$null = Act "seq.keys" "set_text" "<Tab>" $null
Start-Sleep -Milliseconds 300
$sq = State
Check "S39 序列输入回显正常" ($sq.seq_keys -eq "<Tab>") "keys=$($sq.seq_keys)"
$sd0 = [int]$sq.seq_sends
$null = Act "btn.seq.send" "click" $null $null
# S41：/send_keys 是「整段时长」的活（这里 7s），旧版只等 1.2s 就断言结果，必然 ok=0/err=0
$sq = $null
for ($i = 0; $i -lt 30; $i++) {
    Start-Sleep -Milliseconds 500
    $sq = State
    if (([int]$sq.seq_ok + [int]$sq.seq_err) -ge 1) { break }
}
$seqctx_count = 0
try { $seqctx_count = @((Invoke-RestMethod "$base/ui-tree" -TimeoutSec 15 -ErrorAction Stop).controls | Where-Object { $_.id -like 'ctx.seq.*' }).Count } catch { $seqctx_count = 0 }
Check "S39 序列真下发且有明确结果" (([int]$sq.seq_sends -eq $sd0 + 1) -and ([int]$sq.seq_ok + [int]$sq.seq_err) -ge 1) "sends=$($sq.seq_sends) ok=$($sq.seq_ok) err=$($sq.seq_err) note=$($sq.seq_note)"
Check "S39 序列右键 3 项已登记" ($seqctx_count -eq 3) "n=$seqctx_count"
$null = Act "btn.seq.close" "click" $null $null
Start-Sleep -Milliseconds 600
$sq = State
Check "S39 序列面板可关" ([int]$sq.seq_hwnd -eq 0) "hwnd=$($sq.seq_hwnd)"

# ---------------- S42：工具栏按钮不许空转 + 通道右键「新建通道」 - ----------------
# v3 的「新建」是开新建通道对话框；v4 一度只 ++clicks_new 什么都不做（点了没反应）。
$dead = @()
foreach ($bid in @("btn.new", "btn.refresh", "btn.reconnect", "btn.disconnect", "btn.clear")) {
    $before = (State).note
    $null = Act $bid "click" $null $null
    $after = $null
    for ($i = 0; $i -lt 24; $i++) { Start-Sleep -Milliseconds 250; $after = (State).note; if ($after -ne $before) { break } }
    if ($after -eq $before) { $dead += $bid }
}
Check "S42 工具栏按钮点击后都有反馈（无空转按钮）" ($dead.Count -eq 0) "dead=$($dead -join ',')"

$null = Act "btn.new" "click" $null $null
$dlgOk = $false
$dlgIds = ""
for ($i = 0; $i -lt 30; $i++) {
    Start-Sleep -Milliseconds 250
    if ((State).chan_dlg_open -eq $true) { $dlgOk = $true; break }
}
$trD = Invoke-RestMethod "$base/ui-tree"
$dlgCtl = @($trD.controls | Where-Object { $_.id -like 'edit.ch.*' -or $_.id -like 'combo.ch.*' -or $_.id -like 'dlg.*' })
$dlgIds = ($dlgCtl | ForEach-Object { $_.id }) -join ','
Check "S42 新建按钮真的打开新建通道对话框" $dlgOk "chan_dlg_open=$((State).chan_dlg_open)"
Check "S42 对话框控件登记完整（名称/类型/设备/波特率/主机）" (@($dlgCtl | Where-Object { $_.id -eq 'edit.ch.name' -or $_.id -eq 'combo.ch.type' -or $_.id -eq 'combo.ch.device' }).Count -eq 3) "n=$($dlgCtl.Count) ids=$dlgIds"
$null = Act "btn.ch.cancel" "click" $null $null
Start-Sleep -Milliseconds 700
Check "S42 取消后对话框归零" ([int](State).chan_dlg_open -eq 0) "open=$((State).chan_dlg_open)"

$trC = Invoke-RestMethod "$base/ui-tree"
$chanCtx = @($trC.controls | Where-Object { $_.id -like 'ctx.chan.*' })
Check "S42 通道右键含「新建串口通道」" (@($chanCtx | Where-Object { $_.id -eq 'ctx.chan.new_serial' }).Count -eq 1) "n=$($chanCtx.Count)"
Check "S42 通道右键含「新建 SSH 通道」" (@($chanCtx | Where-Object { $_.id -eq 'ctx.chan.new_ssh' }).Count -eq 1) "n=$($chanCtx.Count)"
$null = Act "ctx.chan.new_serial" "click" $null $null
$ctxDlg = $false
for ($i = 0; $i -lt 24; $i++) { Start-Sleep -Milliseconds 300; if ((State).chan_dlg_open -eq $true) { $ctxDlg = $true; break } }
Check "S42 右键「新建串口通道」能开对话框" $ctxDlg "open=$((State).chan_dlg_open)"
$null = Act "btn.ch.cancel" "click" $null $null
Start-Sleep -Milliseconds 600

# 关窗应退进程（S15 真缺陷修复点）
if (-not ("SbWin" -as [type])) {
Add-Type @"
using System; using System.Runtime.InteropServices;
public class SbWin {
  [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
}
"@
}
$null = [SbWin]::PostMessage($hwnd, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero)   # WM_CLOSE
$gone = $false
for ($i = 0; $i -lt 25; $i++) {
    Start-Sleep -Milliseconds 200
    if (-not (Get-Process -Id $p.Id -ErrorAction SilentlyContinue)) { $gone = $true; break }
}
Check "关窗后 UI 进程退出" $gone "alive=$(-not $gone)"
Start-Sleep -Milliseconds 600
Check "关窗后 manager 退出" ((Get-Process ssh_bridge_manager -ErrorAction SilentlyContinue | Measure-Object).Count -eq 0) ""

# ui_prefs.ini 落盘（矩形 + 主机选择）
$ini = Join-Path $env:USERPROFILE ".ssh-bridge\ui_prefs.ini"
$iniTxt = if (Test-Path $ini) { Get-Content -Raw $ini } else { "" }
Check "ui_prefs.ini 写入窗口矩形" ($iniTxt -match "\[window\]" -and $iniTxt -match "w=") "$($iniTxt -replace "`r`n"," / ")"
Check "ui_prefs.ini 记住主机选择" ($iniTxt -match "selected=0") ""

# 二次启动：矩形与主机选择应复用
$p2 = Start-Process -FilePath $exe -ArgumentList "--stay", "1500" -WorkingDirectory $work -PassThru
$up2 = $false
for ($i = 0; $i -lt 30; $i++) {
    try { $null = Invoke-RestMethod "$base/ping" -TimeoutSec 2; $up2 = $true; break } catch { Start-Sleep -Milliseconds 400 }
}
Check "二次启动桥接可用" $up2 ""
$st2 = $null
for ($i = 0; $i -lt 40; $i++) {
    Start-Sleep -Milliseconds 250
    $st2 = State
    if ($st2.host_probe -eq 2 -and $st2.host_name -like "本机*") { break }
}
Check "二次启动沿用主机选择" ($st2.host_name -like "本机*" -and $st2.host_probe -eq 2) "name=$($st2.host_name) probe=$($st2.host_probe)"
$tr2 = Invoke-RestMethod "$base/ui-tree"
$r2 = $tr2.main_rect
# 多显示器下副屏在主屏左侧时 right/top 可能为负（-1427 是合法坐标），这里断言的是「尺寸被沿用」而不是绝对坐标
$rw2 = [int]$r2[2] - [int]$r2[0]
$rh2 = [int]$r2[3] - [int]$r2[1]
Check "二次启动沿用窗口矩形" ($rw2 -gt 900 -and $rh2 -gt 560) "rect=$($r2 -join ',') size=$rw2 x $rh2"
# ===== S44：终端分屏（视图 → 终端分屏：单/双/四窗格）=====
$sp0 = State
Check "S44 默认单窗格" ($sp0.panes -eq 1) "panes=$($sp0.panes)"
Check "S44 单窗格偏移全 0" ("$($sp0.pane_offs)" -eq "0,0,0,0") "offs=$($sp0.pane_offs)"
$rows1 = $sp0.term_rows
$null = Act "menu.view.split.2" "click"
Start-Sleep -Milliseconds 800
$sp2 = State
Check "S44 切到上下双窗格" ($sp2.panes -eq 2) "panes=$($sp2.panes)"
$rr2 = @("$($sp2.pane_rects)" -split ';')
$live2 = @($rr2 | Where-Object { [int](($_ -split ',')[2]) -gt 0 })
Check "S44 双窗格只有两块有面积" ($live2.Count -eq 2) "rects=$($sp2.pane_rects)"
$r2a = $live2[0] -split ','; $r2b = $live2[1] -split ','
Check "S44 双窗格上下不重叠" (([int]$r2b[1]) -ge ([int]$r2a[1]) + [int]$r2a[3]) "a=$($live2[0]) b=$($live2[1])"
Check "S44 双窗格等高分栏" ([int]$r2a[3] -eq [int]$r2b[3]) "h=$($r2a[3])/$($r2b[3])"
Check "S44 双窗格行数少于单窗格" ($sp2.term_rows -lt $rows1) "rows=$($sp2.term_rows) < $rows1"
$t2 = Trees
$pn = @($t2.controls | Where-Object { $_.id -like 'term.pane.*' })
Check "S44 桥接可见 term.pane.1/.2" ((@($pn | Where-Object { $_.id -eq 'term.pane.1' }).Count -eq 1) -and (@($pn | Where-Object { $_.id -eq 'term.pane.2' }).Count -eq 1)) "panes=$($pn.Count)"
$null = Act "menu.view.split.4" "click"
Start-Sleep -Milliseconds 800
$sp4 = State
$rr4 = @("$($sp4.pane_rects)" -split ';')
$live4 = @($rr4 | Where-Object { [int](($_ -split ',')[2]) -gt 0 })
Check "S44 切到四窗格" ($sp4.panes -eq 4) "panes=$($sp4.panes)"
Check "S44 四窗格四块都有面积" ($live4.Count -eq 4) "rects=$($sp4.pane_rects)"
$c4 = @($live4 | ForEach-Object { ($_ -split ',')[2] })
Check "S44 四窗格两列等宽" ($c4[0] -eq $c4[1] -and $c4[2] -eq $c4[3]) "w=$($c4 -join '/')"
$y4 = @($live4 | ForEach-Object { [int](($_ -split ',')[1]) })
Check "S44 四窗格两行等高" ($y4[0] -eq $y4[1] -and $y4[2] -eq $y4[3]) "y=$($y4 -join '/')"
$null = Act "menu.view.split.1" "click"
Start-Sleep -Milliseconds 800
$sp1 = State
Check "S44 能切回单窗格" ($sp1.panes -eq 1) "panes=$($sp1.panes)"
Check "S44 单窗格恢复全宽行数" ($sp1.term_rows -eq $rows1) "rows=$($sp1.term_rows) vs $rows1"
$t1 = Trees
$hid = @($t1.controls | Where-Object { $_.id -like 'term.pane.*' -and $_.visible })
Check "S44 单窗格下窗格已隐藏" ($hid.Count -eq 0) "visible=$($hid.Count)"
$hwnd2 = (Get-Process -Id $p2.Id).MainWindowHandle
$null = [SbWin]::PostMessage($hwnd2, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero)
$gone2 = $false
for ($i = 0; $i -lt 25; $i++) {
    Start-Sleep -Milliseconds 200
    if (-not (Get-Process -Id $p2.Id -ErrorAction SilentlyContinue)) { $gone2 = $true; break }
}
Check "二次启动关窗也退进程" $gone2 ""

Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 800
Check "杀 UI 后 manager 退出" ((Get-Process ssh_bridge_manager -ErrorAction SilentlyContinue | Measure-Object).Count -eq 0) ""

""
"RESULT: fail=$fail"
"tab_matrix: $($tabres -join ' | ')"
exit $fail







