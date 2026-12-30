# SSH Bridge v5 — Agent 控制手册（HTTP）

运行平台：**{{OS_NAME}}** · 本页由运行中的桥实时生成：通道名、IP、端口取当前配置。**同一种功能只保留一条指令示例**，参数变体写在该条下面，不再重复堆相同命令。

## 先读

**控板最短路径（弱模型必遵）**：

1. 打开 `GET /agent-help/<板名>`（命令已填真名；串口用 `board=`，SSH Link 用 `link=`）。
2. 只使用该页能力表里的 **`+`**；**`−` 禁止猜按钮 id**。
3. 写通道前先取锁：`POST /lock`（带 `X-Agent-Session`）→ 执行 → `POST /unlock`（同一 SID）；日常写通道：`POST /command` → `/wait` 或 `sleep` → `GET /log`；或 `/command_block` / `/agent/exec`。
4. 要「清完再读」：先 `POST /log/clear`，再 `GET /log`（只见新输出；环里旧内容用 `?full=1`）。
5. 进 Linux shell：先 `GET /agent/probe` 看 `state`（`shell`/`login`/`password`/`uboot`）；**不要**把候选密码当普通 `/command` 连发；写回账密仅用户明确要求持久化时才写配置。
6. 接口名以本页和 `/operations` 为准：V5 没有旧版别名；不要猜未列出的路径或字段。单发按键一律 `"once":true`，持续轮询才用 `duration` + `interval`。

**优先**用 `eadk_board.py`（说明见同目录 `eadk_board.md`；与 V5 HTTP 同名封装：`list/scan/status/log/log_clear/mark/command/command_block/agent_exec/send_keys/write/timestamp/reconnect/serial/probe/health/state/login/ensure/soft-reboot/uboot/bootlog/action/put/ls/mkdir/md5/abspath/rm/download/discover/help-url/feedback`；**CLI 未封装 `/lock` `/unlock` `/wait` `/expect` `/resize`**，这些直接用 HTTP；`-B` 桥地址、`-b` 通道名，`--session`/`EADK_SESSION` 传 SID（CLI 会自动补 `<本机主机名>-` 前缀，如 `agent-1` 实际发 `<主机名>-agent-1`，与 HTTP 共用锁时 HTTP 需用同一完整 SID），`--token`/`EADK_TOKEN` 传访问令牌）。`login`/`ensure` 会按候选提交账密，执行前必须得到用户明确确认。

注：下载 CLI 脚本
{{CURL}} -s -OJ "{{BASE}}/share/tools/eadk_board.py"

注：下载 CLI 说明
{{CURL}} -s -OJ "{{BASE}}/share/tools/eadk_board.md"

控板前先列 share 下 **skills** / **docs**，看有无本板 skill 与使用说明；命中后用 `/share/<相对路径>` 下载再跟做。列目录只保留下面这一条接口示例，`path=skills` 换成 `path=docs` / 板目录 / `common` 即可：

注：列 skills（换 `path=` 看 docs / 板目录 / common）
{{CURL}} -s "{{BASE}}/tftp/files?path=skills"

| 路径 | 内容 |
|------|------|
| `GET /agent-help` | 本手册：全局原理 + 可复制 curl 模板 |
| `GET /agent-help/<板名>` | **该板专用操作页**：命令里已填好板名（`board` 或 `link`）；优先打开此页再控板 |
| `GET /tftp/files?path=skills` | 列 `share/skills`：板相关 skill（如 ok3562/hi3095） |
| `GET /tftp/files?path=docs` | 列 `share/docs`：使用说明文档 |
| `GET /share/skills/<文件>` | 下载 skill；docs 同理 `/share/docs/<文件>` |
| `GET /api/help` | **机器可读** JSON：`operations[]` 路径/方法/参数清单，给脚本/Skill 枚举接口用 |
| `GET /operations` | 公开操作全集（与 `/api/help` 同源） |

---

## 1. 接入点（运行时）

{{ACCESS_TABLE}}

**TFTP / NFS / HTTP share**：服务监听本机**全部网卡**，连到桥的任一可达 IP 都能访问同一 `{{SHARE_ROOT}}` 根目录。

| 谁访问 | 默认连哪个 IP |
|--------|----------------|
| 板（含 U-Boot） | 桥在板网的本机 IP（当前 `{{BOARD_HOST_IP}}`；TFTP `serverip={{SERVERIP}}`） |
| Agent | 外网/本机可达 IP（当前 `{{AGENT_IP}}`） |

全部通道精简状态用 `GET /status?view=agent`（单通道示例见 §3.8，本节不重复列命令）。

注：扫描全板（含网段、登录候选）
{{CURL}} -s {{BASE}}/agent/scan

---

## 2. 当前通道（运行时）

| 类型 | 参数键 | 含义 |
|------|--------|------|
| serial | **`board=`** | 串口中继 |
| ssh | **`link=`** | 出站 SSH 中继（与 board 互斥） |

{{CHANNEL_TABLE}}

注：拉取该板已填名命令
{{CURL}} -s "{{BASE}}/agent-help/{{EXAMPLE_CHANNEL}}"

---

## 3. 终端通道：HTTP 控串口 / SSH-Link

日常看 log、下命令、抢 U-Boot，走这里。模板里把板名换成真实名；SSH-Link 把 `board`/`board=` 换成 `link`/`link=`。已填板名命令见 `/agent-help/<板名>`。

```text
  Agent              桥（一通道 = 一个 board/link）           板/主机
 ┌──────┐           ┌──────────────────────────┐         ┌────────┐
 │      │  POST     │ cmdq 待发队列            │ 串口或  │        │
 │      │ ────────► │   └─► TX/PTY 写口 ───────────────► │ 串口板 │
 │      │ 立刻202   │                          │ 出站SSH │  或    │
 │      │           │ RX 收口 ◄───────────────────────── │ 目标机 │
 │      │  GET/log  │   └─► ring 环形日志      │ 对端输出│        │
 │      │ ◄──────── │      （满则覆盖最旧）     │         │        │
 └──────┘  读ring   └──────────────────────────┘         └────────┘
```

| | 串口 | SSH-Link |
|--|------|----------|
| 对端 | COM/tty → 板 UART | 一条出站 SSH+PTY → 目标主机 |
| 参数 | `board=名` | `link=名` |
| 写路径 | HTTP → **cmdq** → TX/PTY | 相同 |
| 读路径 | 对端 RX → **ring** → `/log` | 相同 |

**关键**：`POST /command` 只进 cmdq 就返回（异步）。节奏：发命令 → `sleep` 或 `/wait` → `GET /log` 读 ring。一次 HTTP 带回输出见 `/command_block`、`/agent/exec`。

### 3.0 当前通道上下文（已填真名）

{{CURRENT_CONTEXT}}

### 3.1 POST `/log/clear` — 清除日志视图

执行后，再 `GET /log` 只看到 clear **之后**的新输出。（实现上只递增默认视图 epoch，不清 ring；要看环里旧内容用 `?full=1`。）

注：清除（之后 /log 从新输出起）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"board":"<板名>"}' {{BASE}}/log/clear

### 3.2 GET `/log` — 读日志（读 ring）

- `chars`：末尾多少字符；`lines`：末尾多少行；二者互斥；都不给则全文。
- 增量：读响应头 `X-Log-Epoch` 与 `X-Log-Total`，下一次只带 `since=<total>&epoch=<epoch>`（成对使用，不要自己造；**增量时不能再带 `chars`/`lines`/`full`，只带 `since` 不给 `epoch` 会返回 400**）。
- 精确取「从现在开始的新输出」：先 `POST /agent/mark`，动作后 `GET /agent/log?all=1`（读 `[mark,total)`）。
- 磁盘日志运行期开关：`POST /log/disk`，`enabled` 缺省 `true`。
- AI 命名日志：`POST /log/named`（不过 Agent 锁、不受 `/agent/pause` 影响）。执行一段操作前发 `action:"start"` + `name` + `description`，此后本通道输出独立写入 `<log_dir>/named/` 文件（头部是名称/描述/起始游标，随后 `===== LOG =====` 与清洗后的日志）；结束后发 `action:"finish"` + `result`（`id` 可省略）追加到尾部 `===== RESULT =====` 并关闭文件；`action:"archive"` + `id` 把已完成日志移到 `<log_dir>/archive/`。每通道同时只允许 1 个活动命名日志，重复 start 返回 409 并带 `active_id`。

注：读末尾 8192 字符（换 `lines=200` 读最近 200 行；不带参数读全文；增量按上面的响应头 `since=&epoch=` 成对带）
{{CURL}} -s "{{BASE}}/log?board=<板名>&chars=8192"

注：设标记（之后只读新输出）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"board":"<板名>"}' {{BASE}}/agent/mark

注：读标记后增量
{{CURL}} -s "{{BASE}}/agent/log?board=<板名>&all=1"

注：开启 AI 命名日志（之后输出写入独立文件；结束时用同一路径 `action:"finish"` + `result`）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"board":"<板名>","action":"start","name":"启动测试","description":"记录本次启动测试全过程"}' {{BASE}}/log/named

### 3.3 POST `/command` — 异步下发

把命令写入通道，立刻返回 202；输出进 ring，自己再 `GET /log` 看。自动处理行尾，命令里不要再写 `\r`。这是受锁写接口：通道被其它 SID 持锁时返回 423；多 Agent/并发写之前先 `/lock`，之后同一 `X-Agent-Session` 全程携带（无锁时请求也会放行，但不建议依赖）。若人类在网页点击「暂停 Agent」（见 §3.11.1），通道暂停期间本接口返回 423 `error:"agent_paused"`，不会进入 cmdq；按响应 `retry_after_seconds` 或 `message` 等待后重试。

注：异步下发（立刻 202）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","command":"uname -a"}' {{BASE}}/command

### 3.4 阻塞执行：`/command_block` 与 `/agent/exec`

一次 HTTP 就把输出带回，省掉自己 sleep + `/log`。

**`/command_block`** = 服务端：`/command` → 等 `timeout` 秒 → 读这段时间 ring 增量。适合短命令；**到点就返回**（不等命令真正结束）。

| 字段 | 含义 |
|------|------|
| `board` / `command` / `timeout` | 板名、原命令、等待秒数 |
| `output` | 这段时间内 ring 增量文本 |

注：阻塞短命令（timeout 秒）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","command":"uname -a","timeout":3}' {{BASE}}/command_block

**`/agent/exec`**（推荐 Agent，适合 Linux shell）

1. 下发前把 ring 游标推到末尾。
2. 实际下发：`命令; echo; echo end_cmd_xxxxxxxx_0001`（`marker` 服务端生成；`echo;` 负责先补换行，命令输出无结尾换行如 `base64 -w0` 时也能完整截取）。
3. 只读游标之后增量，直到出现 **marker 整行**，或等到 `timeout`（1–600 秒，默认 60）。
4. `output` = 截取到的命令输出（**去掉命令回显与 marker 行**）。

| 字段 | 类型 | 含义 |
|------|------|------|
| `command` | string | 你请求里的原命令（不含自动追加的 echo marker） |
| `marker` | string | 本次结束标记，如 `end_cmd_1b246a6e_0001` |
| `timeout` | number | 最长等待秒数 |
| `timed_out` | bool | **`true`**=在 timeout 内没等到 marker 行（命令可能还在跑/卡死/`output` 可能空或不完整）；**超时不会终止远端命令**，远端可能仍在继续输出，继续下命令前先 `/wait` 等它结束或确认状态；`false`=已见到 marker，正常结束 |
| `state` | string | 结束时终端态摘要（如 `shell` / `uboot` / `login`） |
| `output` | string | 捕获到的文本（已去回显与 marker） |
| `board` | string | 通道名 |

成功时 JSON 形如：

```json
{"board":"<板名>","command":"uname -a","marker":"end_cmd_1b246a6e_0001","timeout":20,"timed_out":false,"state":"shell","output":"Linux ..."}
```

注：标记阻塞执行
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","command":"uname -a","timeout":60}' {{BASE}}/agent/exec

### 3.5 POST `/send_keys` — 按键

`keys`（兼容字段 `char`）= **一整段按键序列**：普通字符按字面发；`<…>` 是命名键/组合键；字面 `<` 写成 `<<`。**限制**：请求的 `keys` 原文超过 256 字节会先被截断到 256 字节；随后按 token 解析，**token 总数超过 128 返回 400 `too many key tokens (max 128)`**（普通 ASCII 每字符 1 token，所以一次最多约 128 个 ASCII 字符；中文按 UTF-8 字节先受 256 字节限制）。**超长字符串必须分段发送**，每段 ≤128 token 且原文 ≤256 字节。

| chord | 发出 |
|-------|------|
| `<c-c>` / `<c-a>` / `<c-x>` … | 对应控制字节（V5 推荐 `c-` 写法；**同时兼容 V4 的 `<ctrl+c>`**） |
| `<up>` `<down>` `<left>` `<right>` | CSI 方向键（`ESC [ A/B/D/C`） |
| `<enter>` `<tab>` `<esc>` `<bs>` `<home>` `<end>` `<del>` `<pgup>` `<pgdn>` | 常用键 |
| `<s-tab>` / `<a-up>` / `<s-del>` | 反向 Tab / 组合方向键（修饰可叠加） |

| 模式 | 参数 | 含义 |
|------|------|------|
| **单发（只发一次）** | `"once":true` | 序列整轮只写出 **1 遍** |
| 持续轮询 | `duration=5` + `interval=0.2` | 在 duration 秒内按 interval **重复整段序列**（默认 7s / 0.1s） |

交互菜单（`nmtui` / `menuconfig`）**必须用单发**，见 §3.7。抢 U-Boot / 盲打断才用持续轮询；轮询只改模式参数，不再重复列命令。**注意**：在 shell 命令行里 `keys` 含 `<up>` 会召回历史命令、`<enter>` 会执行当前输入；演示/误发后若留下半截命令行，补发 `<c-c>` 清行。

注：只发一轮 Ctrl+C（换成 `<enter>`、方向键或普通长串即可；普通长串需分段）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","keys":"<c-c>","once":true}' {{BASE}}/send_keys

### 3.6 POST `/write` — 写原始字节

不自动加回车；需换行时在 `data` 里自己写 `\n`（或传 `base64`/`hex`，优先级 hex > base64 > data）。方向键也可用 hex：上 `\x1b[A`（一般优先 `/send_keys` 的 `<up>`）。无 `X-Agent-Session` 的 `/write` 是人工路径，不被 Agent 锁拦。

注：写原始字节
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"board":"<板名>","data":"hello\n"}' {{BASE}}/write

### 3.7 操作交互界面（`nmtui` / `menuconfig`）

全屏 curses：按 §3.3 的 `/command` 启动（把 `command` 换成 `nmtui`）→ 按 §3.5 的 `/send_keys` **单发**导航（把 `keys` 换成 `<down>`/`<enter>`/`<esc>` 等）→ 按 §3.2 的 `/log` 看变化。单发用 `"once":true`（默认轮询模式会连发乱跳）。本节不再重复列这些命令。

| 键 | chord |
|----|-------|
| 上/下/左/右 | `<up>` `<down>` `<left>` `<right>` |
| 确认 / 返回 / 强退 | `<enter>` / `<esc>` / `<c-c>` |
| Tab / 反向 Tab | `<tab>` / `<s-tab>` |

流程：`/log/clear` →（可选 `stty cols 100 rows 35`，对齐网页）→ `/command` 开 `nmtui` → 每次只发一个键 → sleep 或 `/wait` 再 `/log`。网页若色块错位：PTY 与 xterm 尺寸不一致，Agent 以 `/log` 为准。

### 3.8 状态 / 下载 / 探测

**`GET /status?board=…&view=agent`** 精简字段：

| 字段 | 含义 |
|------|------|
| `name` / `type` | 通道名；`serial` 或 `ssh` |
| `channel_type` | 寻址键：`board` 或 `link` |
| `device` / `baudrate` / `serial_connected` | 串口参数（serial） |
| `target_host` / `target_port` / `target_username` | SSH-Link 目标 |
| `running` / `connected` | 通道在跑 / 当前已连（probe 里也有 `connected`） |
| `pending_commands` / `log_bytes` | 待发队列长度 / ring 字节数 |
| `agent_lock` | `{held,session_id,host,expires_in_ms}`；未占用为 `null` |
| `agent_pause` | 人类暂停 Agent 的状态；未暂停为 `null`，暂停中为 `{paused:true, remaining_ms, remaining_seconds, retry_after_seconds, duration_seconds, until}` |
| `timestamp` / `encoding` | 日志是否加行前时间戳 / 编码 |
| `last_shell_error` / `last_serial_error` | 最近 SSH / 串口错误（可空） |

**`GET /agent/probe`**：`connected`、`state`（终端态：`shell`/`uboot`/`login`/`password`/`unknown`/`disconnected`）、`terminal`（如 `80x24`）；`key` 是通道内部数字标识（如 `6385`），**不是终端态**，不要拿 `key` 判断是否在 shell。

**`GET /agent/state`**：probe + 按钮摘要 + `log_bytes`。

**`GET /log/download`**：把 ring 存成文件；默认去 ANSI；`?raw=1` 原样。AI 执行过程的独立命名日志用 `POST /log/named`（文件位于 `<log_dir>/named/`，归档后位于 `<log_dir>/archive/`），不进入 ring 下载。

注：查通道状态
{{CURL}} -s "{{BASE}}/status?board=<板名>&view=agent"

注：下载 ring（加 `&raw=1` 原样下载）
{{CURL}} -s -OJ "{{BASE}}/log/download?board=<板名>"

注：探测终端态
{{CURL}} -s "{{BASE}}/agent/probe?board=<板名>"

### 3.9 POST `/channel/configure` — 通道配置

- 串口：`timestamp` / `encoding` / `discoverable`；`persist=true` 只写回 `timestamp`/`encoding`（`discoverable` 仅运行期）。
- SSH Link：另支持 `term` / `width` / `height` / `connect_timeout` / `keepalive` / `target_username` / `target_password`；`persist=true` 只写回 `timestamp`/`encoding`/`target_username`/`target_password`，`term`/`width`/`height`/`connect_timeout`/`keepalive`/`discoverable` 均为运行期。
- `target_password`/`target_username` 变化会重建 SSH Link（新日志环、epoch+1）；不传或空密码=不改密。

注：日志行前加时间戳（`persist=true/false` 是否写回 config；常用于查看启动时间）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","timestamp":true,"persist":true}' {{BASE}}/channel/configure

### 3.10 串口开关、重连与控制线

注：打开串口（仅 serial）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>"}' {{BASE}}/serial/open

注：关闭串口（仅 serial）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>"}' {{BASE}}/serial/close

注：强制重连（串口重开 / SSH-Link 重拨）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>"}' {{BASE}}/reconnect

注：串口运行期重配（baudrate/databits/parity/stopbits/flowcontrol/timestamp/dtr/rts）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","baudrate":115200,"persist":true}' {{BASE}}/serial/configure

注：控制线 DTR/RTS（只改给出的线；可能复位/进 Maskrom，先确认接线）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","dtr":false,"rts":false}' {{BASE}}/serial/lines

注：发送 BREAK（Windows 约 200ms；Linux tcsendbreak）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>"}' {{BASE}}/serial/break

### 3.11 Agent 锁（独占通道）

**挡什么**：持锁期间其它 SID（或未带 SID）调用 Agent 类写接口——`/command` `/command_block` `/agent/exec` `/expect` `/send_keys` `/write`（带 SID）`/log/clear` `/reconnect` `/serial/*` `/channel/configure` `/link/configure` `/send_file` 等会收到 423（须带同一 SID 才写得进）。无锁时这些接口不强制先取锁，但并发/长任务前应先取锁。

**不挡**：网页/桌面按键（`/ws/log` 或无 SID 的 `/write`）、`/resize`、`/wait`（只读等待）、`/log/disk`、`/log/named`、`/config/*`、入站 SSH（`ssh -p {{INBOUND_PORT}} 板名@桥IP`）、`/action`（按钮）**不过 Agent 锁**。`/expect` 会发送且过锁，必须带同一 SID 或等锁释放；`/action` 执行前必须确认用户授权。

**SID**：约定 `<agent主机名>-<后缀>`（1–95 字符），例 `DESKTOP-4CNEDNT-7f3a`。可通过头 `X-Agent-Session`、query/body `session_id` 传入；V5 以头优先。

**取消锁**：① `POST /unlock`（须同一 SID）；② `ttl_ms` 到期（默认 60000ms）；③ 同 SID 再 `/lock` 续期。网页/桌面可看锁状态并一键解锁（防 Agent 锁死后其它 Agent HTTP 写不进）。

查锁：`GET /status?view=agent` → `agent_lock`（`held` / `session_id` / `expires_in_ms`）。

注：加锁 1 小时（按任务时长调整 ttl_ms，不要长时间占用）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","ttl_ms":3600000}' {{BASE}}/lock

注：解锁（须同一 SID，指令执行完后必须解锁，禁止长时间占用通道）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>"}' {{BASE}}/unlock

### 3.11.1 人类暂停 Agent（倒计时）

人类在网页会话顶条点击「暂停 Agent」时，前端调用 `POST /agent/pause`（`{board|link}`；按当前通道开始或重置倒计时，时长取配置 `agent.pause_seconds`，1–3600 秒，默认 10 秒）。**暂停是人的临时优先权，不修改 `agent_lock`**：

- **拦截行为**：暂停期间该通道（不影响其它通道）的 Agent 写/控制请求——`/command` `/command_block` `/agent/exec` `/send_keys` `/expect` `/write`（带 SID）、`/send_file` `/action`、`/log/clear` `/reconnect` `/serial/*` `/channel/configure` `/link/configure` `/log/disk` `/resize` 等——直接返回 **423**，响应含 `error:"agent_paused"`、`paused:true`、`message:"当前人在使用，暂停一会儿，还有 N 秒可以继续使用"`、`remaining_ms`、`remaining_seconds`、`retry_after_seconds`、`duration_seconds`，并带 `Retry-After` 响应头；请求**不会进入 cmdq**，可等待 `retry_after_seconds` 后重试。
- **不拦截**：只读接口（`/status` `/log` `/agent/log` `/agent/probe` `/agent/state` `/channel/stats` `/events` `/wait` 等）、命名日志簿记 `/log/named`、网页人工操作（前端请求带 `X-Human-UI: 1` 或旧版 `web-` 前缀 SID，后端放行）、无 SID 的 `/write`、`/ws/log` 键入与入站 SSH。`/agent/pause` 本身也不受暂停拦截；倒计时到期自动恢复，再次点击重新计时。
- **查询**：`GET /status?board=<名>` → `agent_pause`（未暂停 `null`；暂停中 `{paused:true, remaining_ms, remaining_seconds, retry_after_seconds, duration_seconds, until}`）。

### 3.12 SSH-Link 换键与配置

SSH-Link 的异步命令、读日志、交互按键等直接复用 §3.3 `/command`、§3.2 `/log`、§3.5 `/send_keys`：把 `"board":"…"` / `board=…` 换成 `"link":"<link名>"` / `link=<link名>` 即可，本节不再重复列。

注：改 SSH-Link 远端目标（不传 password 或空=不改密；写回密码在同一 JSON 加 `target_password`）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"link":"<link名>","target_host":"192.168.0.10","target_port":22,"target_username":"root"}' {{BASE}}/link/configure

注：同步窗口尺寸到远端 PTY（仅 SSH-Link 发 window-change；串口通道调用只确认在线，不改板端列宽）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"link":"<link名>","cols":120,"rows":36}' {{BASE}}/resize

说明：串口通道没有远端 PTY 窗口协议；需要板端 shell 对齐时，经 `/command_block` 下发 `stty cols 100 rows 35`（板端 busybox/coreutils 支持时）。

### 3.13 POST `/wait` 与 `/expect` — 等待与期望序列

V5 能力，优先用它代替固定 `sleep`。**`/wait` 只读等待、不取锁；`/expect` 会按步骤发送文本/按键并过锁校验（通道被其它 SID 持锁返回 423，须先带同一 SID 取锁或等待解锁）**：

| 用途 | 方法与路径 | 关键字段 | 说明 |
|------|------------|----------|------|
| 等文本/静默/状态 | `POST /wait` | `mode=text`+`pattern`；`mode=idle`+`idle_ms`/`min_bytes`；`mode=state`+`target`；`timeout_ms` | 超时仍 200 且 `timed_out:true`；并发上限 64 |
| 期望序列 | `POST /expect` | `steps:[{wait:{...},send?:{text\|keys}}]`，1–16 步，可选 `timeout_ms`（总超时 100–120000ms，默认 60000） | **每步严格先 wait，命中后才执行该步 send**（从第 1 步起逐步入队、不预发、不回滚）；任一步 wait 超时立即停止且**不执行超时步 send、不执行后续步骤**；超时返回 200 `ok:false`+`timed_out:true`；响应 `steps[]` 只回报 `send:{kind,bytes}` 不回显内容；**409 只表示日志游标失效**（`since`/`epoch`）；并发上限 32 |

注：等输出静默 300ms（至少 1 字节；`/wait` 的 `mode` 换成 `text` 配 `pattern`，或 `state` 配 `target:"shell"`，不再重复列命令；`text` 只扫描请求受理后的**新增**输出，已存在的旧提示符不会命中，除非顶层传 `since+epoch`；**`text` 也会命中命令回显行**，例如刚下发 `echo OK` 时模式 `OK` 会先匹配回显，建议等输出里的唯一标记/提示符，别直接写命令本身）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"board":"<板名>","mode":"idle","idle_ms":300,"min_bytes":1,"timeout_ms":30000}' {{BASE}}/wait

注：等待→发送交互序列（两步：先等当前已经是 shell 态 → 发送回车 → 等回车后出现的新提示符；U-Boot 倒计时把第 1 步 wait 改为 `{mode:"text",pattern:"Hit any key to stop autoboot",timeout_ms:5000}`、send 改为空格，第 2 步 wait 改为 `{mode:"state",target:["uboot"],timeout_ms:5000}`）
{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","timeout_ms":30000,"steps":[{"wait":{"mode":"state","target":"shell","timeout_ms":5000},"send":{"text":"\r"}},{"wait":{"mode":"text","pattern":"# ","timeout_ms":5000}}]}' {{BASE}}/expect

注意：JSON 里的 `\r` 是转义序列，由服务端 JSON 解析为真实回车 CR；shell 单引号内保留反斜杠和 `r`，不要写成真实换行。`/expect` 的 JSON 键顺序无关，语义固定是**先 wait 后 send**：上例第 1 步 wait 命中 shell 后发 `\r`，第 2 步从该次发送入队前的 total 开始只匹配新出现的 `# `。Windows CMD 请用双引号包裹 JSON 并转义内部双引号，或用 `--data-binary @file.json`。

---

## 4. 连板 sshd（真 SSH）

这里是 Agent 本机用 **OpenSSH 客户端**连板上 `sshd:22`，执行非交互命令；不是 §3 的串口/SSH-Link 中继。板用户一般 **`root`**。传文件见 §6。

**鉴权（Agent → 板）**：先试通道/`login_credentials` 密码（§8.2）；不行再密钥（私钥在 Agent，公钥进板 `authorized_keys`）。

### 4.1 Agent 与板同网（优先）

板 IP 对 Agent 可达时，直接连 22。

注：非交互执行（验通）
ssh -o BatchMode=yes -o ConnectTimeout=5 root@<板IP> uname -a

有密码、无密钥时去掉 `BatchMode`，按提示输入；或先配好密钥。

### 4.2 系统 SSH 跳板（`~/.ssh/config`）

Agent 到不了板网时，用本机 OpenSSH 跳板。

1. **先读** `~/.ssh/config`：是否已有该板 `Host`，或其它条目已含可用 `ProxyJump`/跳板账密。
2. **已有** → 直接 `ssh 该Host uname -a`。
3. **没有** → Agent 自行补一条（可模仿已有跳板写法）；**需要跳板机时必须已知跳板账号/密码或密钥**。
4. 用户没给跳板凭据、config 里也拼不出通路 → **走 §4.3**（或 §3 串口 / §6 share）。

### 4.3 本工具端口映射 `tcp_forward`

外网进板 sshd 时用。对应关系（N=板 IP 末字节）：

```text
板 a.b.c.N:22  →  桥外网IP:(port_base+N)
```

{{TCP_FORWARD_SECTION}}

---

## 5. 板控按钮 / 继电器（action）

上电、断电、重启、进 U-Boot 等是配置好的**按钮**（继电器或脚本），**不是**往串口打字。

**两步用法**

1. `GET /actions?board=名&view=agent` → 读 `buttons[].id`
2. `POST /action` 带同一 `id` 执行

`view=agent` 精简 JSON。SSH-Link 用 `link=`。无按钮不要猜 `reboot`。注意：V5 的 `/action` **不检查 enable、不过 Agent 锁**，执行前必须确认用户授权。

注：查按钮 / 点 reboot
{{CURL}} -s "{{BASE}}/actions?board=<板名>&view=agent"

{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"board":"<板名>","id":"reboot"}' {{BASE}}/action

**增改按钮**：网页 `/board-actions`；或 `POST /boards` `{"op":"set_buttons","name":"板名","buttons":[…]}`。同 `id` 再提交 = **覆盖**原脚本/参数。Agent 也可先试通进 U-Boot 流程，再落成 `enter_uboot` 按钮。

**继电器极性 / `enter_uboot` 按钮实测要点**：先看 `GET /relays` 的 `io_inverted`。若点 `power_on` 板子无反应、点 `power_off` 反而出现冷启动日志，就是极性反了：把该继电器 `io_inverted` 取反后分别实测 `power_on` / `power_off` / `reboot`（`reboot` 后应保持上电）。`enter_uboot` 脚本按钮不要只发固定按键：先 `channel.mark()`，按启动日志匹配真实阶段（如 `U-Boot`、`HiBoot FW Start`）或提示符后再发 `<c-c>` / `<c-b>` / 空格，最后检测 `=>` 或 `[hiboot console]#` 判定成功。完整模板见 `share/skills/ssh-bridge-relay-uboot-buttons.md`。

说明下载：

{{CURL}} -s -OJ "{{BASE}}/agent-help/button_script.md"

---

## 6. 传文件怎么选

| 场景 | 做法 |
|------|------|
| 同网 scp | Agent：`scp ./Image root@<板IP>:/tmp/Image` |
| 板主动拉 | 串口 `/command` 下发板上 `scp root@桥板网IP:… /tmp/…`（要密码则按 §3.5 单发输入，需用户授权） |
| 需跳板 | §4.2 后再 `scp` |
| 无跳板、不同网 | §4.3 后 `scp -P (port_base+N)` |
| 大目录、不占板空间 | **NFS**：Agent 与板都挂本工具 **同一 {{SHARE_ROOT}}**；Agent 往挂载点（或 HTTP 上传）拷文件，板直接读 |
| 先放到桥上（兜底） | HTTP 上传 share，板再用 wget/nfs/tftp 取 |
| U-Boot | TFTP（`serverip={{SERVERIP}}`） |
| 串口发小文件（≤10KB） | 板端 `base64 -w0 文件`，再 `echo '<B64>' | base64 -d > 文件` 两条命令 |
| 串口协议传输 | `POST /send_file`（xmodem/ymodem/kermit/srec/zmodem/raw），进度 `GET /send_file/progress` |

注：同网推文件
scp ./Image root@<板IP>:/tmp/Image

注：经串口让板 scp 拉文件（主机用板网 IP）：用 §3.3 的 `/command` 把 command 换成下面这条，再按 §3.2 读 `/log` 看输出；要密码时按 §3.5 用 `/send_keys` 单发（须用户明确授权），不要用 `/command` 盲发密码
scp root@{{BOARD_HOST_IP}}:/path/Image /tmp/Image

### 6.1 NFS

NFS 监听全网卡，导出的就是工具 **{{SHARE_ROOT}} 根**。Agent（外网 IP）与板（板网 IP）挂的是**同一目录树**；Agent 拷进 share 后板立刻可见。当前：{{NFS_STATUS_LINE}}。

注：查 / 开 NFS
{{CURL}} -s {{BASE}}/nfs/status

{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"enable":true,"export_alias":"/share"}' {{BASE}}/nfs/config

注：挂载同一个导出（板端用板可达的桥 IP，Agent 端用外网 IP；两端命令相同，不重复列）
mount -t nfs -o nolock,vers=3,tcp {{NFS_EXPORT}} /mnt

注：若板端 mount 报 `bad option; ... mount.<type> helper program`（如 QSemOS 没有 /sbin/mount.nfs），改用 busybox 内置 NFS 挂载（TL3588/QSemOS 实测通过）
mkdir -p /mnt && busybox mount -t nfs -o vers=3,tcp,nolock {{NFS_EXPORT}} /mnt

### 6.2 HTTP → share

注意：上传、`/tftp/mkdir`、`/tftp/rename`、`/tftp/delete` 都要求 `tftp.allow_write=true`，否则 403 `{"error":"write not allowed"}`（先用 `GET /tftp/config` 查看，必要时 `POST /tftp/config` 传 `{"allow_write":true}`；该接口只改给出的字段）。`GET /tftp/files?path=<板名>` 若目录尚不存在返回 404，先 `/tftp/mkdir` 建目录（或开启 `create_board_dirs`）。

注：上传到 share/<板名>/（Agent 用外网 Base；裸 body；分片用 `?path=&offset=&md5=`）
{{CURL}} -s -X POST -H "Content-Type: application/octet-stream" --data-binary "@./Image" "{{BASE}}/tftp/upload?path={{EXAMPLE_CHANNEL}}/Image"

注：或 multipart 上传（表单字段 dir，不要用 ?dir=；可带多个文件字段）
{{CURL}} -s -X POST -F "dir={{EXAMPLE_CHANNEL}}" -F "file=@./Image" "{{BASE}}/share/upload"

注：板上 wget（默认板网 IP）
wget http://{{BOARD_HOST_IP}}:{{HTTP_PORT}}/share/{{EXAMPLE_CHANNEL}}/Image

### 6.3 TFTP

TFTP UDP 监听全网卡；`bind_ip`/`serverip` 是**板侧宣告地址**（默认板网本机 IP）。当前：{{TFTP_STATUS_LINE}}。

注：查 / 开 TFTP
{{CURL}} -s {{BASE}}/tftp/status

{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"enable":true,"port":{{TFTP_PORT}},"bind_ip":"{{SERVERIP}}"}' {{BASE}}/tftp/config

注意：默认 `blksize=512` 时单文件上限 33,553,920 字节（约 32MiB）；更大须协商更大 blksize（上限 65464）或改用 NFS/HTTP，或分片上传。

### 6.4 share 目录操作（与 TFTP/NFS 同根）

当前根目录：`{{SHARE_ROOT}}`。约定：

| 路径 | 用途 |
|------|------|
| `<板名>/` | **每块板自己的目录**（按通道名自动/手动建） |
| `common/` | 多板共用（如通用 ramdisk、工具包） |
| `tools/` / `skills/` / `docs/` | CLI 与 Skill 文档（只读播种或用户自放） |

下列 path 均为相对 share 的路径；需要本机绝对路径时用 `/tftp/abspath`。列目录统一用开头的 `GET /tftp/files` 示例（换 `path=` 即可），本节不再重复列。

注：建板目录
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"path":"{{EXAMPLE_CHANNEL}}"}' {{BASE}}/tftp/mkdir

注：相对路径 → 主机绝对路径（任意相对路径同参替换）
{{CURL}} -s "{{BASE}}/tftp/abspath?path={{EXAMPLE_CHANNEL}}/Image"

注：md5 / 删 / 下载
{{CURL}} -s "{{BASE}}/tftp/md5?path={{EXAMPLE_CHANNEL}}/Image"

{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"path":"{{EXAMPLE_CHANNEL}}/old.bin"}' {{BASE}}/tftp/delete

{{CURL}} -s -OJ "{{BASE}}/share/{{EXAMPLE_CHANNEL}}/Image"

### 6.5 串口发文件（`/send_file`）

**请求体必须带 `base64` 或 `hex` 文件内容，没有本地 `path` 字段**（`hex` 优先于 `base64`）。`protocol` 可取 `xmodem`（默认）/`ymodem`/`kermit`/`srec`/`zmodem`/`raw`；`zmodem` 必填 `filename`；`timeout_ms` 默认 300000（夹在 5000–1800000）。请求阻塞到传输完成，失败/超时返回 504；发前须先取锁并在同一 `X-Agent-Session` 下请求。**注意：`xmodem`/`ymodem`/`kermit`/`srec`/`zmodem` 要求板端先进入对应接收模式（如 `loady`/`rx`），否则协议字节会直接灌进 shell 输入行污染终端；`raw` 也直接写入终端输入。失败或误发后先发 `<c-c>` 清行。**

注：看状态 / 发文件（把 `<BASE64>` 换成文件内容的 base64；Linux `base64 -w0 file`，PowerShell `[Convert]::ToBase64String([IO.File]::ReadAllBytes('file'))`）
{{CURL}} -s {{BASE}}/send_file/progress

{{CURL}} -s -X POST -H "Content-Type: application/json" -H "X-Agent-Session: agent-1" -d '{"board":"<板名>","base64":"<文件内容的BASE64>","filename":"payload.bin","protocol":"ymodem","timeout_ms":300000}' {{BASE}}/send_file

成功返回 `{"ok":true,"board":"…","protocol":"ymodem","filename":"payload.bin","bytes":N}`。

### 6.6 板上取小文件（≤10KB，走串口）

板端两条命令（不要在一条命令里塞超长 base64）：

```sh
base64 -w0 /etc/os-release
# 把输出填入下一条命令的 <B64>
echo '<B64>' | base64 -d > /tmp/os-release
```

---

## 7. 典型步骤

具体 curl 见 `/agent-help/<板>`；本节只列顺序，不重复上面的命令。

| 场景 | 步骤 |
|------|------|
| 发命令看输出 | `/lock` → `/command` → `/wait` 或 sleep → `/log` → `/unlock`（或直接 `/command_block` / `/agent/exec`，它们不自动取锁） |
| 抓启动 log | 有 `reboot` 按钮：`/log/clear` → `/action` reboot → sleep → `/log`；无按钮勿猜 id；SSH-Link 不要为抓 log 发 reboot |
| 进 U-Boot | **有** `enter_uboot` 按钮 → 只 `POST /action` 该 id；否则重启 + `/send_keys` 轮询空格/`<c-c>`/其它字符 |
| 继电器/按钮 | ① `GET /actions?board=<名>&view=agent`（SSH 用 `link=`）取 `buttons[].id` → ② `POST /action` 带该 `id`；无按钮禁止猜 |
| 传文件（兜底） | HTTP 上传到 share → 板用 wget / NFS / TFTP 取（§6.2–§6.4） |
| U-Boot + TFTP 调内核 | 上传 Image/dtb → 确认 TFTP → 抢 U-Boot → 设 IP/`tftp`/`boot`；可选 `bootcmd`+`saveenv` 后**直接重启**即 TFTP 启 |
| TFTP 进 ramdisk 烧写 | 同上；ramdisk 先板目录，没有再 `common/`；进内存壳后再 NFS/dd |

### 7.1 U-Boot + TFTP 调内核

1. **先上传**：HTTP 把内核、设备树放到 share 下该板目录（用 §6.2 的同一条 `/tftp/upload`，把文件和 `path=` 换成 Image、dtb 即可，不重复列命令）。
2. **确认 TFTP 已开**：用 §6.3 的 `/tftp/status` 看 `running=true`；未开则按 §6.3 的 `/tftp/config` enable。
3. 重启 + 按 §3.5 的 `/send_keys` 抢进 U-Boot。
4. U-Boot 侧设 IP 后拉文件启动（经 §3.3 `/command` 逐行下发；镜像和地址名因板而异）：

```text
setenv serverip {{SERVERIP}}
setenv ipaddr {{BOARD_EXAMPLE_IP}}
ping ${serverip}                    # 可选：通了再 tftp
tftp ${kernel_addr_r} {{EXAMPLE_CHANNEL}}/Image
tftp ${fdt_addr_r} {{EXAMPLE_CHANNEL}}/board.dtb
booti ${kernel_addr_r} - ${fdt_addr_r}
```

5. **可选：把环境存下来，下次只要重启就会自动 TFTP 启**，推荐先备份一下 `bootcmd`：把上面这组 `tftp`/`booti` 命令写成一行放进 `setenv bootcmd '…'`，再 `saveenv`；不必每次手敲（不重复列相同 tftp 命令）。

说明：`ping` / 改 `bootcmd` 均为可选；`kernel_addr_r` / `loadaddr` / `bootm`/`booti` 以该板 U-Boot 为准；恢复原启动需改回原 `bootcmd` 再 `saveenv`。**板子 U-Boot 的网口不一定在 `tftp.bind_ip` 所在网段**：`ping ${serverip}` 不通时，先在系统/Linux 侧确认板子网卡 IP 网段，再把 `serverip` 改成桥在该网段的 IP（`bind_ip` 为空时 TFTP 监听所有网卡）；先 `ping` 通再 `tftp`。

### 7.2 TFTP 进 ramdisk 再烧写

与 §7.1 的差别：**多加载一份 ramdisk**，进内存根文件系统（常用于 NFS/`dd` 烧 rootfs）。§7.1 的 serverip/ipaddr、`tftp` Image/dtb 完全复用，这里只列差异，不重复。

**ramdisk 路径**：与 Image/dtb 一样先放 **`share/<板名>/`**；板目录没有该文件时，再去 **`share/common/`** 找（各板共用兜底）。

1. 上传：用 §6.2 的 `/tftp/upload` 把文件换成 ramdisk，路径依次试 `{{EXAMPLE_CHANNEL}}/rootfs.cpio.gz`、`common/rootfs.cpio.gz`（不重复列命令）。
2. 确认 TFTP 已开、按 §3.5 抢进 U-Boot（同 §7.1）。
3. 拉三件套后带 ramdisk 启动；在 §7.1 的 U-Boot 命令里把下面几行插进去（`SIZE` 用 tftp 打印的 hex；板目录没有再改 `common/…`）：

```text
tftp ${ramdisk_addr_r} {{EXAMPLE_CHANNEL}}/rootfs.cpio.gz   # 若失败再试 common/rootfs.cpio.gz
setenv bootargs 'console=ttyS0 rdinit=/bin/sh'   # console 按板改；可选
booti ${kernel_addr_r} ${ramdisk_addr_r}:${SIZE} ${fdt_addr_r}
```

4. 进 ramdisk shell 后：挂 NFS（§6.1）或用已上传的镜像 `dd` 到 eMMC/闪存；细节因板而异，见 `share/skills/*ramdisk*`。
5. **可选**同样可改 `bootcmd`+`saveenv`，下次重启自动 TFTP 进 ramdisk。

### 7.3 实测板卡流程（只列差异，通用命令见 §7.1）

- **TL3588（真 U-Boot 2024.07，已实测）**：Linux shell 发 `reboot` 后约 0.5s 起连续 `/send_keys` `<c-c>`（如 `duration=15, interval=0.05`；空格不能打断，`bootdelay=0`）。U-Boot 只有 `ethernet@fe1b0000`，网口可能在 `172.16.22.x` 网段而非 `192.168.0.x`：`setenv ipaddr 172.16.22.120`、`setenv serverip 172.16.22.151`（用桥在该网段 IP，先 `ping ${serverip}`），`tftpboot 0x02000000 <板目录>/boot.itb`，`iminfo 0x02000000` 应见 FIT（fdt/kernel/resource），设 `bootargs` 含 `root=/dev/mmcblk0p5 rw rootwait` 后 `bootm 0x02000000`。实测 22,669,280 字节/1.6s 拉完并启动到 QSemOS 登录。文件较大时优先传 `boot.itb`（22MB）；U-Boot 会自动协商 TFTP blksize（实测 1468）。完整步骤见 `share/skills/tl3588-uboot-tftp-itb.md`。
- **kede-hi3095（无标准 U-Boot）**：启动链是 L1FW → HiBoot → Linux，`HiBoot FW Start` 后按 `<c-b>` 进入的是 `[hiboot console]#`，**不是 U-Boot**；其 `help` 只有 `tftp`/`bootm`/`net_env` 等命令（无 `setenv`/`tftpboot`），不要套用本页 `tftpboot`/`booti` 命令。详见 `share/skills/kede-hi3095-hiboot-tftp.md`。
- **OK3562**：标准 U-Boot，`reboot` 后轮询空格；TFTP 流程见 `share/skills/ok3562-uboot-tftp-ramdisk.md`。

---

## 8. 附录

### 8.1 常用路径

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/agent-help` `/agent-help/<名>` | 本手册 / 单板命令（`/docs` `/help` 是兼容别名，Agent 只用 `/agent-help`） |
| GET | `/api/help` `/operations` | JSON operations |
| GET | `/status?view=agent` `/agent/scan` `/agent/probe` | 状态 / 扫描 / 终端态 |
| POST | `/command` | 异步下发 |
| POST | `/command_block` `/agent/exec` | 短阻塞 / 标记阻塞 |
| GET | `/log` | 读 ring |
| POST | `/send_keys` `/write` `/action` `/resize` | 按键 / 原始字节 / 继电器 / 同步窗口尺寸 |
| POST | `/lock` `/unlock` | 独占 |
| POST | `/wait` `/expect` | 等待 / 期望序列 |
| POST | `/feedback` | 建议 / 问题 / 功能 → 飞书（需配置环境变量） |
| POST | `/boards` `/channel/configure` | 增改通道 / timestamp·encoding·凭据 |
| * | `/tftp/*` `/share/*` `/nfs/*` `/tcp_forward/*` | 文件与映射 |

### 8.2 登录账号候选

**进 shell**：先 `GET /agent/probe` 看 `state`；`login`/`password` 时按提示符单发按键（`POST /send_keys` + `"once":true`）。**不要**用普通 `POST /command` 盲发用户名/密码；写回账密仅用户明确要求持久化时。

**候选顺序**：① 通道自己的 `target_username` / `target_password`；② `default.login_credentials`（靠前优先）；③ 仅当用户要求持久化时才写回配置。V5 不提供自动提交候选密码的 HTTP 接口；`eadk_board.py login`/`ensure` 会按候选提交账密，执行前必须得到用户明确确认，只读探测用 `probe`；也可按 `probe` 状态用 `/send_keys` 单发按键输入。

{{LOGIN_CANDIDATES}}

### 8.3 通道管理（HTTP）

注：新增串口板（同名则合并/覆盖；已有字段保留；SSH-Link 用 `"op":"add","type":"ssh","name":"link-x","target_host":"…","target_port":22,"target_username":"root"` 同参替换）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"op":"add","type":"board","name":"board-x","serial_device":"COM1","baudrate":115200}' {{BASE}}/boards

通道 `timestamp` 写回复用 §3.9 的同一条 `/channel/configure`，本节不再重复列。

---

## 9. 反馈（鼓励）

使用本桥时若卡住、缺功能或怀疑 **工具本身的 bug**，请反馈（Agent 可直接 POST，无需用户另开渠道）。

**先判断**：确认是本工具行为异常（接口报错、手册与实现不符、通道失控等），而不是板侧环境/网线/账密问题，再标 bug。不确定时可标「建议」，把现象与期望写清。

| 字段 | 约定 |
|------|------|
| `text` | **必填**：现象与期望（不要塞本机名；服务端会加前缀）；≤1800 字节 |
| `kind` | `建议` / `问题` / `功能` / `消息`（其它值按「消息」） |
| `contact` | 可选联系方式（≤256 字节） |
| 本机名 | 跑 Agent 的**主机名**（不是板名）；由服务端写入 `[主机][kind]` |

注：提交反馈（kind=问题 示例；需服务端配置 webhook 环境变量，否则返回 502）
{{CURL}} -s -X POST -H "Content-Type: application/json" -d '{"text":"现象与期望","kind":"问题","contact":""}' {{BASE}}/feedback

{{OPS_SECTION}}