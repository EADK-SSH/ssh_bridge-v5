# 板卡 `{{CHANNEL}}` 控制方法（可直接复制）

当前通道：`{{CHANNEL}}` · 当前通道上下文：{{CHANNEL}}（`{{KEY}}={{CHANNEL}}`）· 运行平台 **{{OS_NAME}}**

**只读本页**：下面命令已填真名；**同一种功能只保留一条指令示例**，参数变体写在该条下面，不重复堆相同命令。全局页 `{{BASE}}/agent-help` 仅作补充。
**铁律**：① 参数键只用 `{{KEY}}=`（不要混用 `board`/`link`） ② 按钮只用本页列出的 id（`+` 才可用，`−` 禁止猜） ③ 登录先 `GET /agent/probe`，禁止 `/command` 盲发用户名密码；`login`/`ensure` 提交账密前须用户明确确认 ④ 清完再读：`/log/clear` → `/log` ⑤ 写通道前 `POST /lock`，结束 `POST /unlock`（同一 `X-Agent-Session`）；被别的 SID 持锁返回 423 ⑥ 交互/光标移动用 `/send_keys` + `"once":true`；`keys` 原文超 256 字节先截断、token 超 128 返回 400 `too many key tokens (max 128)`，超长字符串分段发。

## 0. 这是谁

| 项 | 值 |
|----|-----|
| Base | `{{BASE}}` |
| 通道名 | `{{CHANNEL}}` |
| 类型 | `{{KIND}}`（{{KIND_DESC}}） |
| **参数键** | **`{{KEY}}`** |
| 设备目标 | `{{DEVICE}}` |
| 用户（配置的） | `{{USER}}` |
| 终端尺寸 | `{{TERM}}` |
| 按钮 | {{BUTTONS_SUMMARY}} |
| state | `{{STATE}}`（发写命令前再 `/agent/probe` 确认） |

查看 `state` 对应的动作：`shell` 可直接发命令；`login` 发用户名；`password` 发密码（**须用户授权且不能当普通 `/command` 盲发**）；`uboot` 在 U-Boot 提示符（用 `/command_block`）；`unknown` 继续等或读 log；`disconnected` 串口先 `/serial/open`、SSH-Link 先 `/reconnect`。

## 1. 状态 / 探测 / 日志 / 事件（只读，每种接口一条）

{{LOG_SECTION}}

## 2. 发命令 / 交互 / 等待（写通道，统一先取锁、结束解锁）

{{WRITE_SECTION}}

## 3. 通道控制（本通道，每种接口一条）

{{CHANNEL_CONTROL_SECTION}}

## 4. 按钮 / 重启 / 能力表

{{BUTTON_ACTIONS}}

{{CAPABILITY_TABLE}}

## 5. 板卡 CLI 与脚本

{{CLI_SECTION}}

## 6. 文件上板 / 发文件

{{FILE_SECTION}}

## 7. 登录账号写回

{{LOGIN_WRITEBACK}}

## 8. 典型流程（顺序速查；命令统一见上文，不重复列出）

{{TYPICAL_FLOWS}}