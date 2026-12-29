# 板卡 `{{CHANNEL}}` 控制方法（可直接复制）

当前通道：`{{CHANNEL}}` · 当前通道上下文：{{CHANNEL}}（`{{KEY}}={{CHANNEL}}`）· 运行平台 **{{OS_NAME}}**

**只读本页「抄作业」**；下面命令已填真名。全局页 `{{BASE}}/agent-help` 仅作补充。
**铁律**：① 参数键只用 `{{KEY}}=` ② 按钮只用本页列出的 id（`+` 才可用，`−` 禁止猜） ③ 登录先 `GET /agent/probe`，禁止 `/command` 盲发用户名密码 ④ 清完再读：`/log/clear` → `/log` ⑤ 写通道前 `POST /lock`，结束 `POST /unlock`（同一 SID）。

## 0. 这是谁

| 项 | 值 |
|----|-----|
| Base | `{{BASE}}` |
| 通道名 | `{{CHANNEL}}` |
| 类型 | `{{KIND}}`（{{KIND_DESC}}） |
| **参数键** | **`{{KEY}}`** |
| 设备目标 | `{{DEVICE}}` |
| 用户（配置的） | `{{USER}}` |
| 按钮 | {{BUTTONS_SUMMARY}} |
| state | `{{STATE}}`（发写命令前再 `/agent/probe` 确认） |

## 抄作业（只做这些）

### 1) 状态

注：查本通道状态
{{CURL}} -s "{{BASE}}/status?{{KEY}}={{CHANNEL}}&view=agent"

注：探测终端态（`connected` / `state` / `key`）
{{CURL}} -s "{{BASE}}/agent/probe?{{KEY}}={{CHANNEL}}"

查看 `state` 对应的动作：`shell` 可直接发命令；`login` 发用户名；`password` 发密码（**须用户授权且不能当普通 `/command` 盲发**）；`uboot` 在 U-Boot 提示符；`unknown` 继续等或读 log；`disconnected` 先 `/serial/open` 或 `/reconnect`。

### 2) 发命令看输出（已填名）

注：先取锁（后面的写接口都带同一 `X-Agent-Session`）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","ttl_ms":3600000}' {{BASE}}/lock

注：清掉旧日志
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}"}' {{BASE}}/log/clear

注：下发命令
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","command":"uname -a"}' {{BASE}}/command

注：等输出（优先 `/wait`，或 sleep 2 秒）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"{{KEY}}":"{{CHANNEL}}","mode":"idle","idle_ms":300,"min_bytes":1,"timeout_ms":30000}' {{BASE}}/wait

注：读日志（只读 clear 后新输出）
{{CURL}} -s "{{BASE}}/log?{{KEY}}={{CHANNEL}}"

注：显示最后几行（短命令更省字）
{{CURL}} -s "{{BASE}}/log?{{KEY}}={{CHANNEL}}&lines=80"

注：解锁（任务结束必须解锁）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}"}' {{BASE}}/unlock

### 3) 进 shell（先 `probe` 看 `state`，再按提示符单发按键）

先 `GET /agent/probe`：`state=shell` 直接执行；`login` / `password` 按提示符用 `/send_keys` 单发（`"once":true`），**不要**把候选密码当普通 `/command` 连发。需要提交用户名/密码时先让用户确认。

{{CLI_SECTION}}

注：已确认在 shell —— 一次 HTTP 执行并拿输出（推荐）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","command":"uname -a","timeout":30}' {{BASE}}/agent/exec

### 4) 已在 shell：用 `/agent/exec` 直接拿输出（不靠 sleep）

注：执行并取输出（`output` 已去回显与 marker；`timed_out:true` 表示超时未等到结束标记）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","command":"ls -l /boot","timeout":60}' {{BASE}}/agent/exec

### 5) 按钮 / 重启

{{BUTTON_ACTIONS}}

{{CAPABILITY_TABLE}}

补充（可跳过；日常只做上面抄作业）：

{{SUPPLEMENT_SECTION}}

## 2. 状态 / 探测 / 锁

注：状态（只读）
{{CURL}} -s "{{BASE}}/status?{{KEY}}={{CHANNEL}}&view=agent"

注：探测终端态（只读）
{{CURL}} -s "{{BASE}}/agent/probe?{{KEY}}={{CHANNEL}}"

注：可用按钮（只读）
{{CURL}} -s "{{BASE}}/actions?{{KEY}}={{CHANNEL}}&view=agent"

注：读日志（只读）
{{CURL}} -s "{{BASE}}/log?{{KEY}}={{CHANNEL}}&chars=8192"

注：下载完整日志（只读）
{{CURL}} -s -OJ "{{BASE}}/log/download?{{KEY}}={{CHANNEL}}"

注：取锁（Agent 独占）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}","ttl_ms":3600000}' {{BASE}}/lock

注：解锁（同一 SID）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"{{KEY}}":"{{CHANNEL}}"}' {{BASE}}/unlock

## 3. 典型流程

{{TYPICAL_FLOWS}}

## 4. 文件上板（本通道已填名）

{{FILE_SECTION}}

## 5. 登录账号写回

{{LOGIN_WRITEBACK}}
