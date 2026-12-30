# Skill: 生成上电/下电/重启/进 U-Boot 按钮

适用 V5 的 `POST /boards` `op=set_buttons` 与 `POST /action`。不要照搬 V4 的 UI 或旧字段；按钮 id 固定可用 `power_on` / `power_off` / `reboot` / `enter_uboot`。

## 1. 先核对继电器与极性

1. `GET /relays` 看继电器名、串口、通道数、`io_inverted`。
2. 先用 `POST /relays` `op=set` 单独点通道验证：`power_on` 后日志应出现板子启动/Cold boot，`power_off` 后应无输出；若相反就是极性反了，改 `io_inverted`（或按钮的 `polarity_inverted`）后重测。
3. 实测顺序：`power_off`（无冷启动）→ `power_on`（出现启动）→ `reboot`（出现启动且最终保持上电）→ 重复 `power_on`（不应再次冷启动）。

## 2. 继电器按钮 JSON（提交到 `POST /boards`）

```json
{
  "op": "set_buttons",
  "name": "<板名>",
  "buttons": [
    {"id":"power_on","label":"上电","enable":true,"backend":"relay","mode":"hold_on","relay":"<继电器名>","channel":1,"hold_seconds":1,"polarity_inverted":false},
    {"id":"power_off","label":"下电","enable":true,"backend":"relay","mode":"hold_off","relay":"<继电器名>","channel":1,"hold_seconds":1,"polarity_inverted":false},
    {"id":"reboot","label":"重启","enable":true,"backend":"relay","mode":"pulse","relay":"<继电器名>","channel":1,"hold_seconds":1,"polarity_inverted":false}
  ]
}
```

## 3. `enter_uboot` 脚本按钮

用 Lua（首行 `--lua`）。常用 API：`channel.clear_log()`、`channel.mark()`、`channel.read_since(mark)`、`channel.write("...")`、`channel.send("<c-c>")` / `channel.send_keys("<c-c>", 15, 0.05)`、`msleep(ms)`、`relay(name, ch, "on"|"off")`、`action("reboot")`。脚本墙钟上限 180 秒，不要死循环。

### 3.1 TL3588（真 U-Boot，实测）

```lua
--lua
channel.clear_log()
local m = channel.mark()
channel.write("reboot\r")
msleep(500)
for i = 1, 240 do
  channel.send("<c-c>")
  msleep(50)
  local out = channel.read_since(m) or ""
  if string.find(out, "U-Boot", 1, true) and string.find(out, "=>", 1, true) then
    print("uboot prompt detected")
    return
  end
end
error("U-Boot prompt not found")
```

### 3.2 kede-hi3095（继电器 + HiBoot console；不是 U-Boot）

```lua
--lua
channel.clear_log()
relay("24V", 1, "off")
msleep(500)
relay("24V", 1, "on")
local m = channel.mark()
local seen = false
for i = 1, 120 do
  msleep(250)
  local out = channel.read_since(m) or ""
  if string.find(out, "HiBoot FW Start", 1, true) then seen = true; break end
end
if not seen then error("HiBoot FW Start not found") end
for i = 1, 80 do
  channel.send("<c-b>")
  msleep(100)
  local out = channel.read_since(m) or ""
  if string.find(out, "Enter hiboot console", 1, true) or string.find(out, "[hiboot console]#", 1, true) then
    print("hiboot console detected")
    return
  end
end
error("hiboot console prompt not found")
```

### 3.3 OK3562（标准 U-Boot，空格）

`reboot` 后从早期开始循环发送空格（`channel.send_keys(" ", 15, 0.05)`），匹配 `=>` 或 `U-Boot` 提示符后返回；TFTP 步骤见 `ok3562-uboot-tftp-ramdisk.md`。

## 4. 提交与实测（人工节奏）

```text
POST /boards  {"op":"set_buttons","name":"<板名>","buttons":[...]}
GET  /actions?board=<板名>&view=agent
POST /action  {"board":"<板名>","id":"power_on"}
GET  /log?board=<板名>          # 看冷启动日志
POST /action  {"board":"<板名>","id":"enter_uboot"}
GET  /agent/probe?board=<板名>   # 期望 state=uboot
```

注意：`/action` 不检查 enable、不过 Agent 锁；执行前确认用户授权。不要操作正在运行的 V4 进程或占用 V4 的端口/串口。
