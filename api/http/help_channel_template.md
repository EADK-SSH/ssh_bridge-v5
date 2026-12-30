# 板卡 `{{CHANNEL}}` 控制方法（可直接复制）

当前通道：`{{CHANNEL}}` · 当前通道上下文：{{CHANNEL}}（`{{KEY}}={{CHANNEL}}`）· 运行平台 **{{OS_NAME}}**

**只读本页「抄作业」**；下面命令已填真名。全局页 `{{BASE}}/agent-help` 仅作补充。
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

## 抄作业（只做这些）

### 1) 状态 / 探测 / 日志

注：查本通道状态（agent 精简视图）
{{CURL}} -s "{{BASE}}/status?{{KEY}}={{CHANNEL}}&view=agent"

注：探测终端态（`connected` / `state` / `key`）
{{CURL}} -s "{{BASE}}/agent/probe?{{KEY}}={{CHANNEL}}"

注：终端态 + 日志字节 + 按钮摘要
{{CURL}} -s "{{BASE}}/agent/state?{{KEY}}={{CHANNEL}}"

注：通道健康快照（收发字节/队列水位/重连/错误计数/串口线态）
{{CURL}} -s "{{BASE}}/channel/stats?{{KEY}}={{CHANNEL}}"

注：读日志末尾 8192 字符（`chars`/`lines` 互斥；增量看响应头 `X-Log-Epoch`/`X-Log-Total`）
{{CURL}} -s "{{BASE}}/log?{{KEY}}={{CHANNEL}}&chars=8192"

查看 `state` 对应的动作：`shell` 可直接发命令；`login` 发用户名；`password` 发密码（**须用户授权且不能当普通 `/command` 盲发**）；`uboot` 在 U-Boot 提示符（用 `/command_block`）；`unknown` 继续等或读 log；`disconnected` 串口先 `/serial/open`、SSH-Link 先 `/reconnect`。

### 2) 发命令看输出（已填名）

注：先取锁（后面的写接口都带同一个 `X-Agent-Session`）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","ttl_ms":3600000}' {{BASE}}/lock

注：清掉旧日志视图（不清 ring；旧内容仍可用 `?full=1` 看）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}"}' {{BASE}}/log/clear

注：异步下发命令（立刻 202；输出进 ring，自己读 /log）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","command":"uname -a"}' {{BASE}}/command

注：等输出（优先 `/wait`；或 sleep 1–2 秒）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"{{KEY}}":"{{CHANNEL}}","mode":"idle","idle_ms":300,"min_bytes":1,"timeout_ms":30000}' {{BASE}}/wait

注：读日志（只读 clear 后新输出）
{{CURL}} -s "{{BASE}}/log?{{KEY}}={{CHANNEL}}"

注：读最后几行（短命令更省字）
{{CURL}} -s "{{BASE}}/log?{{KEY}}={{CHANNEL}}&lines=80"

注：更省事：短阻塞一条命令直接带输出回来（timeout 秒；到点就返回，不等命令真正结束；`shell` 态推荐；U-Boot 等非 shell 态也用它而不要用 `/agent/exec`）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","command":"uname -a","timeout":3}' {{BASE}}/command_block

注：解锁（任务结束必须解锁；须同一 SID）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}"}' {{BASE}}/unlock

### 3) 按键 / 特殊键 / 原始输入（方向键、功能键、长串）

{{SUPPLEMENT_SECTION}}

### 4) 已在 shell：用 `/agent/exec` 直接拿输出

注：一次 HTTP 执行并拿输出（`output` 已去回显与 marker；`timed_out:true` 表示超时未等到结束标记；须在 `shell` 态）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","command":"uname -a","timeout":30}' {{BASE}}/agent/exec

注：批量/较长命令示例
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","command":"ls -l /boot","timeout":60}' {{BASE}}/agent/exec

### 5) 进 shell 与板卡 CLI

先 `GET /agent/probe`：`state=shell` 直接执行；`login` / `password` 按提示符用 `/send_keys` 单发（`"once":true`），**不要**把候选密码当普通 `/command` 连发。需要提交用户名/密码时先让用户确认。

{{CLI_SECTION}}

### 6) 等待与期望（用 `/wait`、`/expect` 代替固定 sleep）

注：等 shell 提示符出现（`mode=text`）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"{{KEY}}":"{{CHANNEL}}","mode":"text","pattern":"# ","timeout_ms":10000}' {{BASE}}/wait

注：等终端进入 shell 态（`mode=state`，target 可为字符串或数组）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"{{KEY}}":"{{CHANNEL}}","mode":"state","target":"shell","timeout_ms":10000}' {{BASE}}/wait

注：等待→发送（每步严格先 wait 命中，才执行该步 send；超时步不发送也不执行后续；本例第 1 步等当前已是 shell 态→发回车，第 2 步等回车后新出现的提示符；当前不是 shell 时按实际改 target/pattern 或改用 U-Boot 倒计时提示词；旧提示符不属于新增输出）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","timeout_ms":30000,"steps":[{"wait":{"mode":"state","target":"shell","timeout_ms":5000},"send":{"text":"\r"}},{"wait":{"mode":"text","pattern":"# ","timeout_ms":5000}}]}' {{BASE}}/expect

### 7) 按钮 / 重启 / 能力表

{{BUTTON_ACTIONS}}

{{CAPABILITY_TABLE}}

## 2. 状态 / 探测 / 日志 / 锁

{{LOG_SECTION}}

注：取锁（Agent 独占；默认 60000ms，可续期）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","ttl_ms":3600000}' {{BASE}}/lock

注：解锁（同一 SID）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}"}' {{BASE}}/unlock

## 3. 通道控制（本通道）

{{CHANNEL_CONTROL_SECTION}}

## 4. 典型流程

{{TYPICAL_FLOWS}}

## 5. 文件上板 / 发文件（本通道已填名）

{{FILE_SECTION}}

## 6. 登录账号写回

{{LOGIN_WRITEBACK}}