# 桌面端回归测试必测项

本清单是发布前固定检查项，**每次改动终端/分屏/通道绑定/WS 逻辑后必须执行**。
测试结果不能只看“窗口能打开”，必须有可复核的计数与日志证据。

## D-SPLIT：分屏逐格功能 + 压力测试（S89 起固定项）

| 编号 | 必测内容 | 通过标准 |
| --- | --- | --- |
| D-SPLIT-01 | 4 窗格前置 | `panes=4`，`pane_chans` 有 4 个槽位，屏与通道一一对应，不重复 |
| D-SPLIT-02 | 每格独立输入 | 对每个已分配窗格投递唯一标记，`pane_tx.tx_ok_delta = expected_tx`，标记只出现在本通道后端日志 |
| D-SPLIT-03 | 未分配窗格 | 不崩溃、不误发；提示“未选通道，按键已暂存”，`write_fail` 不增加 |
| D-SPLIT-04 | 轮转压力 | `-StressPerPane 20` 起步；每个窗格 `tx_ok_delta = expected_tx`、`tx_fail_delta=0`、`write_fail_delta=0`、`foreign=0` |
| D-SPLIT-05 | 单窗格回归 | 从 4 屏切回单屏，主通道输入/回显正常，再切回 4 屏通道仍正确 |
| D-SPLIT-06 | 状态真值 | `/state` 的 `pane_io` 与 `cur_online`、`ws_open` 跟随 `/log`/WS 更新，不能停在旧值 |
| D-SPLIT-07 | 左栏选中行稳定 | 聚焦任一屏后跨过一次 5s 列表刷新，`ch_sel` 与 `pane_focus` 不变；空窗格保持无选中，不能跳回主通道 |

执行命令：

```powershell
pwsh -File windows_desktop\tools\s89_split_pane_test.ps1 -StressPerPane 20
```

4 条在线通道都具备时，发布门禁加 `-RequireAllPanes`；在线通道不足时允许 WARN，但必须记录缺哪条通道、为什么缺（例如后端 auth 失败），不能把“留空”当成通过 4 屏验收。

报告默认写入 `work/S89/s89_split_pane_test_<runid>.json/.md`。判定以 JSON 为准：

- `pass=true`
- `failures=[]`
- 每个 `pane_tx[*].tx_ok_delta == expected_tx`
- `foreign=0`、`write_fail_delta=0`
- 允许的 WARN 只有两类：后端登录提示符/无回显导致标记晚到；在线通道不足导致个别窗格未分配。

## 相关旧项

- `s13_ui_test.ps1`：S44 只验窗格数量/面积，**不能替代** D-SPLIT-02/04。
- `s65_extra_test.ps1`：D 段只验窗格几何/通道互斥，**不能替代** D-SPLIT-02/04。
- 分屏代码改动后，必须同时跑 D-SPLIT 与单窗格回归；只跑单窗格通过不算完成。
