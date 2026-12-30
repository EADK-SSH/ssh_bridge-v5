# Skill: TL3588 进 U-Boot + TFTP 启动 boot.itb（实测）

实测环境：Linux 主机 `172.16.22.151`，通道 `LIN_TL3588`（`/dev/ttyUSB0@115200`），2026-12-30 实测通过。

## 1. 进 U-Boot（真 U-Boot 2024.07）

- Linux root shell 发 `reboot`，约 0.5 秒后开始连续发送 `<c-c>`（例如 `duration=15, interval=0.05`）。
- TL3588 的 `bootdelay=0`，**空格不能打断**，必须 `Ctrl+C`。
- 成功标志：日志出现 `U-Boot 2024.07 ...`、`Press ctrl+c to abort autoboot in 0 seconds`，最后停在 `=>`。

## 2. U-Boot 里配网（先 ping 通再传）

TL3588 的 U-Boot 只有 `ethernet@fe1b0000`。本机网线实际在 `172.16.22.x` 网段（不是 192.168.0.x）：

```text
setenv ipaddr 172.16.22.120
setenv netmask 255.255.255.0
setenv gatewayip 172.16.22.1
setenv serverip 172.16.22.151
ping 172.16.22.151
```

`host ... is alive` 后再做 TFTP。若桥的 TFTP `bind_ip` 为空则监听所有网卡；若只绑定某块网卡，改成板子能到达的桥 IP。

## 3. TFTP 加载 boot.itb 并启动

文件来自构建机 `/home/yanggan/share2/auto-workspace/oee_build/rockchip/tl3588/output/`（`boot.itb`、`tl3588-evm.dtb`、`Image`），放到 V5 的 `share/TL3588/`：

```text
tftpboot 0x02000000 TL3588/boot.itb
iminfo 0x02000000
```

`iminfo` 应显示 FIT：`fdt`（load 0x12000000）、`kernel`（lz4，load 0x02000000）、`resource`。然后：

```text
setenv bootargs earlycon=uart8250,mmio32,0xfeb50000 console=ttyFIQ0 irqchip.gicv3_pseudo_nmi=0 memmap=exactmap memmap=510M@2M,16M@521M,192M@1600M,1840M@2000M,256M@7936M root=/dev/mmcblk0p5 rw rootwait
bootm 0x02000000
```

预期：Linux 5.10 启动，出现 `QSemOS(QSemOS Reference Distro) ... ttyFIQ0` 与 `opt-tl3588-ab login:`；`root / Ncti2023` 可登录，`uptime` 0 min，`end0=172.16.22.8`、`end1=192.168.0.100`。

## 4. 实测结果

- `tftpboot 0x02000000 TL3588/boot.itb`：22,669,280 字节，约 1.6 s（17.7 MiB/s），TFTP 状态 `last_xfer_ok=true`、`last_xfer_blksize=1468`。
- `bootm 0x02000000` 校验 `sha256` 通过，成功启动到 QSemOS 登录并 root 登录成功。
- U-Boot 环境变量未 `saveenv`，重启后恢复原环境；不要盲目覆盖 `bootcmd`。

## 5. `enter_uboot` 按钮（Lua 脚本，已实测）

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

提交方式：`POST /boards` `{"op":"set_buttons","name":"<板名>","buttons":[{"id":"enter_uboot","label":"进 U-Boot","enable":true,"backend":"script","script":"..."}]}`，再 `POST /action` 执行；实测返回 `uboot prompt detected`，`/agent/probe` 为 `state:"uboot"`。
