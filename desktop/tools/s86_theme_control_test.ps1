# S86：主窗控件可操作性 + 15 套精选主题 + 原生主题回归
# 依赖：应用以 UI bridge 18086 启动；串行调用 /action（协议 1.1 只允许一个在途）。
# 请用 PowerShell 7（pwsh -File ...）运行；Windows PowerShell 5.1 的 JSON/数组语义会让部分断言误报。
$ErrorActionPreference = 'Stop'
$base = 'http://127.0.0.1:18086'
$root = 'C:\code\ssh-bridge-v4'
$pass = 0; $fail = 0
$records = @()
function Check([string]$name, [bool]$ok, [string]$detail = '') {
  if ($ok) { $script:pass++; Write-Output "PASS  $name  $detail" }
  else { $script:fail++; Write-Output "FAIL  $name  $detail" }
}
function State { return (Invoke-RestMethod -Uri "$base/state" -TimeoutSec 4).state }
function Tree { return (Invoke-RestMethod -Uri "$base/ui-tree" -TimeoutSec 4).controls }
function Act([string]$id, [string]$action, $text = $null, $value = $null) {
  $body = @{ id = $id; action = $action }
  if ($null -ne $text) { $body.text = $text }
  if ($null -ne $value) { $body.value = $value }
  $r = Invoke-RestMethod -Method Post -Uri "$base/action" -ContentType 'application/json' `
       -Body ($body | ConvertTo-Json -Compress) -TimeoutSec 6
  Start-Sleep -Milliseconds 220
  return $r
}
function Control([string]$id) { return (Invoke-RestMethod -Uri "$base/control?id=$id" -TimeoutSec 4).control }

$t = Tree
$ids = @($t | ForEach-Object id)
$dups = @($ids | Group-Object | Where-Object Count -gt 1)
$autos = @($t | Where-Object { $_.id -like 'auto/*' })
$unknown = @($t | Where-Object { $_.role -eq 'unknown' })
$noact = @($t | Where-Object { -not $_.actions -or $_.actions.Count -eq 0 })
Check '控件树非空' ($t.Count -gt 0) "count=$($t.Count)"
Check '稳定 ID 全覆盖（无 auto/）' ($autos.Count -eq 0) "auto=$($autos.Count)"
Check 'ID 全局唯一' ($dups.Count -eq 0) "dups=$($dups.Count)"
Check '全部控件有动作白名单' ($noact.Count -eq 0) "noactions=$($noact.Count)"
Check '全部 role 可识别（无 unknown）' ($unknown.Count -eq 0) "unknown=$($unknown.Count)"
foreach ($id in 'menu.bar','tab.main.overflow','list.channels.head','list.files.head','list.devices.head','edit.dev.range') {
  Check "稳定 ID 存在 $id" (@($t | Where-Object id -eq $id).Count -eq 1)
}

$st = State
Check '原生主题之外正好 15 套精选' ([int]$st.theme_count -eq 16) "theme_count=$($st.theme_count)"
Check '初始焦点为稳定 window.main' ((Invoke-RestMethod -Uri "$base/state" -TimeoutSec 4).focus_id -eq 'window.main')

$themes = @($t | Where-Object { $_.id -like 'menu.view.theme.*' } | Sort-Object order)
Check '主题菜单 16 项' ($themes.Count -eq 16) "items=$($themes.Count)"
Check '主题菜单均带风格标签' (@($themes | Where-Object { $_.text -like '*·*' }).Count -eq 16)
$names = @('墨夜','深海','松林','落日','星云','赛博','冰川','纸墨','樱粉','薄荷','岩灰','午夜霓虹','紫曜奢夜','驾驶舱琥珀','蓝图工台','默认')
for ($i=0; $i -lt 16; $i++) {
  $null = Act "menu.view.theme.$i" 'click'
  $s = State
  $ok = ([int]$s.theme -eq $i) -and ($s.theme_name -like "*$($names[$i])*")
  Check "主题切换 $($i+1)/16 $($names[$i])" $ok "theme=$($s.theme) name=$($s.theme_name)"
  $records += [pscustomobject]@{index=$i;name=$names[$i];state=$s.theme_name;ok=$ok}
}

# 代表性真实操作：输入→状态、页签、下拉、列表、复选、滑条/UpDown、按钮
$null = Act 'edit.search' 'set_text' 'S85-probe'
$s = State
Check '输入框 set_text → state.search' ($s.search -eq 'S85-probe') "search=$($s.search)"
$null = Act 'edit.search' 'clear'
Check '输入框 clear → state.search 空' ((State).search -eq '')

$null = Act 'tab.main' 'select' $null 1
Check '页签 select 1 → state.tab' ((State).tab -eq 1) "tab=$((State).tab)"
$null = Act 'tab.main' 'select' $null 0

$null = Act 'combo.host' 'select' $null 2
Check '下拉 select 2 → state.host_sel' ((State).host_sel -eq 2) "host=$((State).host_sel)"
$null = Act 'combo.host' 'select' $null 0

$null = Act 'tab.main' 'select' $null 1
$null = Act 'list.files' 'select' $null 0
$s = State
Check '文件列表 select 0 → state.file_sel' ([int]$s.file_sel -eq 0) "file_sel=$($s.file_sel) rows=$($s.file_rows)"
$null = Act 'tab.main' 'select' $null 0

$null = Act 'check.ser.timestamp' 'check'
$c = Control 'check.ser.timestamp'
Check '复选 check → control.checked' ([bool]$c.checked) "checked=$($c.checked)"
$null = Act 'check.ser.timestamp' 'uncheck'
Check '复选 uncheck → control.checked=false' (-not [bool](Control 'check.ser.timestamp').checked)

$null = Act 'tab.main' 'select' $null 2
$null = Act 'combo.dev.range' 'select' $null 2
$s = State
Check '网络范围下拉 select 2 → state.dev_range' ($s.dev_range -eq 'self') "dev_range=$($s.dev_range)"
$null = Act 'combo.dev.range' 'select' $null 0
$null = Act 'tab.main' 'select' $null 0

$null = Act 'tab.main.overflow' 'set_value' $null 0
$c = Control 'tab.main.overflow'
Check '隐藏分页 spinner set_value → control.value' ($null -ne $c.value) "value=$($c.value)"

$before = (State).left_collapsed
$null = Act 'btn.collapse_left' 'click'
$after = (State).left_collapsed
Check '按钮 click → state.left_collapsed 变化' ($after -ne $before) "before=$before after=$after"
$null = Act 'btn.collapse_left' 'click'
Check '按钮复位 → left_collapsed 回到初值' ((State).left_collapsed -eq $before)

# 恢复当前用户主题（星云 4）
$null = Act 'menu.view.theme.4' 'click'
Check '主题恢复为用户当前「星云」' ((State).theme -eq 4)

$summary = [pscustomobject]@{passed=$pass;failed=$fail;controls=$t.Count;themes=$themes.Count;records=$records}
New-Item -ItemType Directory -Force -Path (Join-Path $root 'devlog\S86') | Out-Null
$summary | ConvertTo-Json -Depth 5 | Set-Content (Join-Path $root 'devlog\S86\control_probe.json') -Encoding utf8
Write-Output "SUMMARY passed=$pass failed=$fail controls=$($t.Count)"
if ($fail -gt 0) { exit 1 }

