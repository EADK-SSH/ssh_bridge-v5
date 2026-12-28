# S89：四分屏逐窗格功能 + 轮转压力测试
#
# 目的：
#   1) 每个分屏窗格是否真的把输入送到「它自己绑定的通道」，而不是主通道/别的屏；
#   2) 分屏通道是否有重复、离线/未分配窗格是否如实提示；
#   3) 多窗格交替高速输入（压力）时，是否丢字、串通道、产生 write_fail。
#
# 前置：
#   ssh-bridge_desktop.exe 已启动，UI bridge 默认 18086，后端默认 18081；当前为 4 窗格。
#   仅使用 WM_CHAR 直投 term.pane.N 的 HWND，不依赖真实键盘焦点，和 UI bridge 的
#   /action focus 配合验证焦点归属。
#
# 用法：
#   pwsh -File windows_desktop/tools/s89_split_pane_test.ps1
#   pwsh -File windows_desktop/tools/s89_split_pane_test.ps1 -StressPerPane 50
#   pwsh -File windows_desktop/tools/s89_split_pane_test.ps1 -RequireAllPanes
#
# 退出码：0=全部通过（可能含“在线通道不足、部分窗格未分配”的 WARN）；
#         1=有 FAIL；2=脚本/环境前置失败。

param(
    [string]$UiBase = 'http://127.0.0.1:18086',
    [string]$BackendBase = 'http://127.0.0.1:18081',
    [int]$StressPerPane = 20,
    [int]$TimeoutSec = 8,
    [int]$SelectionSettleSec = 7,
    [string]$ReportDir = 'C:\code\ssh-bridge-v4\work\S89',
    [switch]$RequireAllPanes
)

$ErrorActionPreference = 'Stop'
$runId = (Get-Date -Format 'MMddHHmmss')
$failures = New-Object System.Collections.Generic.List[string]
$warnings = New-Object System.Collections.Generic.List[string]
$baselines = New-Object System.Collections.Generic.List[object]
$blankResults = New-Object System.Collections.Generic.List[object]
$selectionResults = New-Object System.Collections.Generic.List[object]

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class S89PaneSend {
    [DllImport("user32.dll", CharSet=CharSet.Unicode)]
    public static extern IntPtr SendMessage(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam);
}
'@

function Get-State {
    (Invoke-RestMethod -Uri "$UiBase/state" -TimeoutSec $TimeoutSec).state
}

function Get-Tree {
    Invoke-RestMethod -Uri "$UiBase/ui-tree" -TimeoutSec $TimeoutSec
}

function Focus-Pane([string]$id) {
    $body = @{ id = $id; action = 'focus' } | ConvertTo-Json -Compress
    $r = Invoke-RestMethod -Uri "$UiBase/action" -Method Post -ContentType 'application/json' `
        -Body $body -TimeoutSec $TimeoutSec
    if (-not $r.ok) { throw "focus $id failed: $($r | ConvertTo-Json -Compress)" }
}

function Send-Chars([int64]$hwnd, [string]$text, [bool]$enter) {
    $h = [intptr]$hwnd
    foreach ($ch in $text.ToCharArray()) {
        [void][S89PaneSend]::SendMessage($h, 0x0102, [intptr][int][char]$ch, [intptr]1)
        Start-Sleep -Milliseconds 8
    }
    if ($enter) {
        [void][S89PaneSend]::SendMessage($h, 0x0102, [intptr]13, [intptr]1)
    }
}

function Get-BoardLog([string]$board) {
    if ([string]::IsNullOrWhiteSpace($board)) { return '' }
    $u = "$BackendBase/log?board=$([uri]::EscapeDataString($board))&chars=200000"
    (Invoke-WebRequest -Uri $u -TimeoutSec $TimeoutSec -UseBasicParsing).Content
}

function Wait-Marker([string]$board, [string]$marker, [int]$timeoutSec = $TimeoutSec) {
    $esc = [regex]::Escape($marker)
    $deadline = (Get-Date).AddSeconds($timeoutSec)
    while ((Get-Date) -lt $deadline) {
        $log = Get-BoardLog $board
        if ($log -match $esc) { return $true }
        Start-Sleep -Milliseconds 150
    }
    $false
}

function Get-PaneTreeMap {
    $tree = Get-Tree
    $map = @{}
    foreach ($c in $tree.controls) {
        if ($c.id -match '^term\.pane\.(\d+)$') { $map[[int]$Matches[1]] = $c }
    }
    $map
}

function Get-PaneTx($state) {
    $tx = @{}
    $parts = [regex]::Split([string]$state.pane_io, '\|')
    for ($i = 0; $i -lt 4; $i++) {
        if ($i -ge $parts.Count) { break }
        $f = [regex]::Split([string]$parts[$i], ':')
        if ($f.Count -ge 3) {
            $tx[$i] = [pscustomobject]@{
                chan = $f[0]; ok = [int]$f[1]; fail = [int]$f[2];
                online = if ($f.Count -ge 4) { [int]$f[3] } else { 0 };
                ws = if ($f.Count -ge 5) { [int]$f[4] } else { 0 }
            }
        }
    }
    $tx
}

try {
    $state = Get-State
    $paneCount = [int]$state.panes
    $chans = [regex]::Split([string]$state.pane_chans, '\|')
    while ($chans.Count -lt 4) { $chans += '' }
    $paneMap = Get-PaneTreeMap

    if ($paneCount -ne 4) {
        throw "当前 panes=$paneCount，不是 4；请先把终端切到四分屏再跑本测试"
    }

    $assigned = @()
    for ($slot = 0; $slot -lt 4; $slot++) {
        if (-not $chans[$slot].Trim()) { continue }
        $id = "term.pane.$($slot + 1)"
        if (-not $paneMap.ContainsKey($slot + 1)) { throw "UI 树缺少 $id" }
        $assigned += [pscustomobject]@{
            slot = $slot; pane_id = $id; chan = $chans[$slot].Trim();
            hwnd = [int64]$paneMap[$slot + 1].hwnd
        }
    }

    # 通道唯一性：同一个通道不能同时占两个屏
    $names = @($assigned | ForEach-Object { $_.chan })
    if (($names | Select-Object -Unique).Count -ne $names.Count) {
        $failures.Add("分屏通道重复：$($state.pane_chans)")
    }

    # 1) 逐窗格单次功能：每个有通道的窗格发唯一 echo 命令，确认只出现在自己的后端日志
    foreach ($p in $assigned) {
        $before = Get-State
        $beforeTx = Get-PaneTx $before
        Focus-Pane $p.pane_id
        $afterFocus = Get-State
        if ([int]$afterFocus.pane_focus -ne $p.slot) {
            $failures.Add("$($p.pane_id) 聚焦后 pane_focus=$($afterFocus.pane_focus)，期望 $($p.slot)")
        }

        $marker = "S89_${runId}_S$($p.slot)_MARK"
        Send-Chars $p.hwnd "echo $marker" $true
        $found = Wait-Marker $p.chan $marker
        $after = Get-State
        $afterTx = Get-PaneTx $after

        # 同一标记不能出现在别的板卡日志里
        $foreign = @()
        foreach ($q in $assigned) {
            if ($q.slot -eq $p.slot -or $q.chan -eq $p.chan) { continue }
            $otherLog = Get-BoardLog $q.chan
            if ($otherLog -match [regex]::Escape($marker)) { $foreign += $q.chan }
        }

        $okDelta = [int]$after.write_ok - [int]$before.write_ok
        $failDelta = [int]$after.write_fail - [int]$before.write_fail
        $txOkDelta = 0; $txFailDelta = 0
        if ($beforeTx.ContainsKey($p.slot) -and $afterTx.ContainsKey($p.slot)) {
            $txOkDelta = [int]$afterTx[$p.slot].ok - [int]$beforeTx[$p.slot].ok
            $txFailDelta = [int]$afterTx[$p.slot].fail - [int]$beforeTx[$p.slot].fail
        }
        # 判定“输入确实交到了这个屏自己的发送路径”：优先看该屏 tx_ok/tx_fail；
        # 后端是否回显取决于通道状态（例如串口停在 login 提示符时不回显），只作为额外证据。
        $routeOk = if ($txOkDelta -gt 0 -or $okDelta -gt 0) { $true } else { $false }
        $expectedTx = ("echo $marker").Length + 1
        $ok = $routeOk -and ($foreign.Count -eq 0) -and ($failDelta -eq 0) -and ($txFailDelta -eq 0)
        if (-not $routeOk) { $failures.Add("$($p.pane_id) [$($p.chan)] 没有产生任何发送成功计数") }
        if ($txOkDelta -gt 0 -and $txOkDelta -ne $expectedTx) {
            $failures.Add("$($p.pane_id) 发送成功计数 tx_ok=$txOkDelta，期望 $expectedTx（有字符未进入发送路径）")
            $ok = $false
        }
        if (-not $found) { $warnings.Add("$($p.pane_id) [$($p.chan)] 已发送但后端日志暂未回显标记 $marker（登录提示符/无回显通道属正常）") }
        if ($foreign.Count -gt 0) { $failures.Add("$($p.pane_id) 标记串到别的通道：$($foreign -join ',')") }
        if ($failDelta -ne 0) { $failures.Add("$($p.pane_id) 输入出现 write_fail=$failDelta") }
        if ($txFailDelta -ne 0) { $failures.Add("$($p.pane_id) 屏内发送失败计数 tx_fail=$txFailDelta") }

        $baselines.Add([pscustomobject]@{
            slot = $p.slot; pane = $p.pane_id; chan = $p.chan; marker = $marker;
            found = $found; foreign = ($foreign -join ','); write_ok_delta = $okDelta;
            write_fail_delta = $failDelta; tx_ok_delta = $txOkDelta; tx_fail_delta = $txFailDelta;
            expected_tx = $expectedTx; route_ok = $routeOk; pass = $ok
        })
    }

    # 2) 未分配窗格：必须明确提示“未选通道”，不能假装写成功
    for ($slot = 0; $slot -lt 4; $slot++) {
        if ($chans[$slot].Trim()) { continue }
        $id = "term.pane.$($slot + 1)"
        if (-not $paneMap.ContainsKey($slot + 1)) { continue }
        $before = Get-State
        Focus-Pane $id
        $marker = "S89_${runId}_S${slot}_EMPTY"
        Send-Chars ([int64]$paneMap[$slot + 1].hwnd) $marker $false
        Start-Sleep -Milliseconds 500
        $after = Get-State
        $failDelta = [int]$after.write_fail - [int]$before.write_fail
        $noteOk = [string]$after.note -match '未选通道'
        $pass = $noteOk -and ($failDelta -eq 0)
        if (-not $noteOk) { $warnings.Add("$id 未分配通道，但提示里没有「未选通道」：$($after.note)") }
        if ($failDelta -ne 0) { $failures.Add("$id 未分配通道却产生了 write_fail=$failDelta") }
        $blankResults.Add([pscustomobject]@{
            slot = $slot; pane = $id; note = [string]$after.note;
            write_fail_delta = $failDelta; pass = $pass
        })
    }

    # 3) 左栏选中行稳定：分屏时 5s 列表刷新不能把选中行拉回主通道/别的屏。
    #    每个窗格聚焦后等一次刷新周期，比较 ch_sel；这是“左栏定时上下跳”的回归断言。
    if ($SelectionSettleSec -gt 0) {
        foreach ($slot in @(0, 1, 2, 3)) {
            $id = "term.pane.$($slot + 1)"
            if (-not $paneMap.ContainsKey($slot + 1)) { continue }
            Focus-Pane $id
            Start-Sleep -Milliseconds 300
            $beforeSel = Get-State
            Start-Sleep -Seconds $SelectionSettleSec
            $afterSel = Get-State
            $same = ([int]$beforeSel.ch_sel -eq [int]$afterSel.ch_sel) -and
                    ([int]$beforeSel.pane_focus -eq [int]$afterSel.pane_focus)
            if (-not $same) {
                $failures.Add("$id 左栏选中行在 $SelectionSettleSec s 内跳动：ch_sel $($beforeSel.ch_sel) -> $($afterSel.ch_sel), focus $($beforeSel.pane_focus) -> $($afterSel.pane_focus)")
            }
            $selectionResults.Add([pscustomobject]@{
                slot = $slot; pane = $id; ch_sel_before = [int]$beforeSel.ch_sel;
                ch_sel_after = [int]$afterSel.ch_sel; focus_before = [int]$beforeSel.pane_focus;
                focus_after = [int]$afterSel.pane_focus; pass = $same
            })
        }
    }

    # 4) 轮转压力：不逐条切焦点，直接向各窗格交替投递，模拟多通道并发敲字。
    #    每个命令带唯一标记；结束后逐板卡核对：自己的标记必须到齐，别人的不能串进来。
    $stress = $null
    if ($assigned.Count -ge 2) {
        $stressMarkers = @{}
        foreach ($p in $assigned) { $stressMarkers[$p.slot] = New-Object System.Collections.Generic.List[string] }
        $before = Get-State
        $beforeTx = Get-PaneTx $before
        $sw = [Diagnostics.Stopwatch]::StartNew()
        for ($round = 1; $round -le $StressPerPane; $round++) {
            foreach ($p in $assigned) {
                # 压力阶段每轮先聚焦目标窗格，再投递不带 Enter 的唯一文本：
                # 既模拟用户在多屏之间切换输入，又不会在串口 login 提示符上反复尝试密码。
                Focus-Pane $p.pane_id
                $marker = "S89_${runId}_S$($p.slot)_R$round"
                $stressMarkers[$p.slot].Add($marker)
                Send-Chars $p.hwnd $marker $false
            }
        }
        $sw.Stop()

        # 串口/SSH 日志不是本地回显，写入后还要等后端把 bytes 追加进 /log；
        # 压力包刚发完就立刻断言会看到“漏标记”，这里先按超时窗口轮询到齐。
        $missing = New-Object System.Collections.Generic.List[string]
        $deadline = (Get-Date).AddSeconds($TimeoutSec)
        $logs = @{}
        do {
            $missing.Clear()
            foreach ($p in $assigned) {
                $logs[$p.chan] = Get-BoardLog $p.chan
                foreach ($m in $stressMarkers[$p.slot]) {
                    if ($logs[$p.chan] -notmatch [regex]::Escape($m)) { $missing.Add("$($p.chan):$m") }
                }
            }
            if ($missing.Count -eq 0) { break }
            Start-Sleep -Milliseconds 250
        } while ((Get-Date) -lt $deadline)

        $stressPass = $true
        $foreign = New-Object System.Collections.Generic.List[string]
        $missing.Clear()
        foreach ($p in $assigned) {
            if (-not $logs.ContainsKey($p.chan)) { $logs[$p.chan] = Get-BoardLog $p.chan }
            $log = $logs[$p.chan]
            foreach ($m in $stressMarkers[$p.slot]) {
                if ($log -notmatch [regex]::Escape($m)) { $missing.Add("$($p.chan):$m") }
            }
            foreach ($q in $assigned) {
                if ($q.slot -eq $p.slot -or $q.chan -eq $p.chan) { continue }
                $otherLog = $logs[$q.chan]
                foreach ($m in $stressMarkers[$p.slot]) {
                    if ($otherLog -match [regex]::Escape($m)) { $foreign.Add("$($p.chan):$m->$($q.chan)") }
                }
            }
        }
        $after = Get-State
        $afterTx = Get-PaneTx $after
        $failDelta = [int]$after.write_fail - [int]$before.write_fail
        $missingCount = $missing.Count
        $paneTx = New-Object System.Collections.Generic.List[object]
        foreach ($p in $assigned) {
            $txOk = 0; $txFail = 0
            if ($beforeTx.ContainsKey($p.slot) -and $afterTx.ContainsKey($p.slot)) {
                $txOk = [int]$afterTx[$p.slot].ok - [int]$beforeTx[$p.slot].ok
                $txFail = [int]$afterTx[$p.slot].fail - [int]$beforeTx[$p.slot].fail
            }
            $expectedStress = 0
            foreach ($m in $stressMarkers[$p.slot]) { $expectedStress += $m.Length }
            if ($txOk -le 0) {
                $failures.Add("压力测试中 $($p.pane_id) [$($p.chan)] 没有任何发送成功计数") ; $stressPass = $false
            } elseif ($txOk -ne $expectedStress) {
                $failures.Add("压力测试中 $($p.pane_id) [$($p.chan)] tx_ok=$txOk，期望 $expectedStress（有字符丢失）") ; $stressPass = $false
            }
            if ($txFail -gt 0) {
                $failures.Add("压力测试中 $($p.pane_id) [$($p.chan)] tx_fail=$txFail") ; $stressPass = $false
            }
            $paneTx.Add([pscustomobject]@{ slot = $p.slot; pane = $p.pane_id; chan = $p.chan; tx_ok_delta = $txOk; tx_fail_delta = $txFail; expected_tx = $expectedStress })
        }
        if ($missingCount -gt 0) {
            $warnings.Add("压力测试有 $missingCount 个标记未在超时窗口内回显（已用 per-pane tx_ok 计数确认发送路径）")
        }
        if ($foreign.Count -gt 0) { $failures.Add("压力测试串通道 $($foreign.Count) 次：$($foreign[0])") ; $stressPass = $false }
        if ($failDelta -ne 0) { $failures.Add("压力测试 write_fail=$failDelta（期望 0）") ; $stressPass = $false }

        $stress = [pscustomobject]@{
            per_pane = $StressPerPane; assigned_panes = $assigned.Count;
            commands = $StressPerPane * $assigned.Count; elapsed_ms = $sw.ElapsedMilliseconds;
            write_ok_delta = [int]$after.write_ok - [int]$before.write_ok;
            write_fail_delta = $failDelta; missing = $missingCount; foreign = $foreign.Count;
            pane_tx = $paneTx; pass = $stressPass
        }
    } else {
        $warnings.Add("有通道的分屏少于 2 个，无法做轮转压力测试")
        $stress = [pscustomobject]@{ per_pane = 0; assigned_panes = $assigned.Count; pass = $false; skipped = $true }
    }

    # 4) 全窗格要求：如果用户明确要求 4 个屏都能用，未分配就是失败而不是告警
    $blankCount = 4 - $assigned.Count
    if ($blankCount -gt 0) {
        $msg = "4 分屏中有 $blankCount 个窗格未分配到在线通道（pane_chans=$($state.pane_chans)）"
        if ($RequireAllPanes) { $failures.Add($msg) } else { $warnings.Add($msg) }
    }

    $result = [ordered]@{
        ts = (Get-Date).ToString('s'); run_id = $runId; ui = $UiBase; backend = $BackendBase;
        panes = $paneCount; pane_chans = $state.pane_chans; assigned = $assigned.Count;
        baselines = $baselines; blank = $blankResults; selection = $selectionResults; stress = $stress;
        failures = $failures; warnings = $warnings;
        pass = ($failures.Count -eq 0)
    }

    New-Item -ItemType Directory -Force -Path $ReportDir | Out-Null
    $jsonPath = Join-Path $ReportDir "s89_split_pane_test_$runId.json"
    $mdPath = Join-Path $ReportDir "s89_split_pane_test_$runId.md"
    $result | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $jsonPath -Encoding UTF8

    $lines = @(
        "# S89 四分屏逐格 + 压力测试 $runId",
        '',
        "- 时间：$($result.ts)",
        "- 分屏：$($result.panes) 格；通道：``$($result.pane_chans)``",
        "- 结论：$(if ($result.pass) { 'PASS' } else { 'FAIL' })（失败 $($failures.Count) / 警告 $($warnings.Count)）",
        '',
        '## 逐格功能',
        '',
        '| 屏 | 通道 | 标记收到 | 串到别的通道 | write_fail 增量 | 结果 |',
        '|---|---|---|---|---|---|'
    )
    foreach ($b in $baselines) {
        $lines += "| $($b.slot + 1) | $($b.chan) | $($b.found) | $($b.foreign) | $($b.write_fail_delta) | $(if ($b.pass) { 'PASS' } else { 'FAIL' }) |"
    }
    $lines += @('', '## 左栏选中行稳定性', '')
    if ($selectionResults.Count -eq 0) {
        $lines += '- 未执行（SelectionSettleSec=0）'
    } else {
        $lines += '| 屏 | 刷新前 ch_sel | 刷新后 ch_sel | 焦点变化 | 结果 |'
        $lines += '|---|---|---|---|---|'
        foreach ($s in $selectionResults) {
            $lines += "| $($s.slot + 1) | $($s.ch_sel_before) | $($s.ch_sel_after) | $($s.focus_before) -> $($s.focus_after) | $(if ($s.pass) { 'PASS' } else { 'FAIL' }) |"
        }
    }
    $lines += @('', '## 压力测试', '')
    if ($stress.skipped) {
        $lines += '- 未执行（有通道的分屏少于 2 个）'
    } else {
        $lines += "- 每屏 $($stress.per_pane) 条命令，共 $($stress.commands) 条；耗时 $($stress.elapsed_ms) ms"
        $lines += "- write_ok 增量 $($stress.write_ok_delta)，write_fail 增量 $($stress.write_fail_delta)，漏标记 $($stress.missing)，串通道 $($stress.foreign)"
    }
    if ($warnings.Count -gt 0) { $lines += @('', '## 警告', '') + ($warnings | ForEach-Object { "- $_" }) }
    if ($failures.Count -gt 0) { $lines += @('', '## 失败', '') + ($failures | ForEach-Object { "- $_" }) }
    $lines | Set-Content -LiteralPath $mdPath -Encoding UTF8

    Write-Host "S89 split pane test: $(if ($result.pass) { 'PASS' } else { 'FAIL' })"
    Write-Host "  panes=$paneCount chans=$($state.pane_chans) assigned=$($assigned.Count)"
    Write-Host "  reports: $jsonPath"
    Write-Host "           $mdPath"
    if ($failures.Count -gt 0) { $failures | ForEach-Object { Write-Host "  FAIL: $_" } }
    if ($warnings.Count -gt 0) { $warnings | ForEach-Object { Write-Host "  WARN: $_" } }

    if (-not $result.pass) { exit 1 }
    exit 0
} catch {
    Write-Host "S89 split pane test: PRECONDITION FAILED"
    Write-Host "  $($_.Exception.Message)"
    exit 2
}
