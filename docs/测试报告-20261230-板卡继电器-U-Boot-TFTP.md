# 测试报告：板卡继电器 / U-Boot / TFTP（2026-12-30）

> 测试环境：Windows 主机（V5 `http://127.0.0.1:39281`，板 `WIN_HI3095`=COM7 115200）；Linux 主机 `.151`（V5 `http://172.16.22.151:39251`，版本 `20261230-101938`，板 `LIN_TL3588`=`/dev/ttyUSB0` 115200）；构建机 `.96`（`yanggan@172.16.38.96`）。
> 原则：只记录本轮实际观测；未执行项明确列为未测，不伪造通过。

## 0. 已测 / 未测清单（直接结论）

### 0.1 已测清单

| 检查点 | 实际结果 | 结论 |
|---|---|---|
| Windows `kede-hi3095` 继电器 COM3/24V/ch1 极性 | `io_inverted=false` 时 `power_on` 无冷启动、`power_off` 反而 Cold boot；改为 `io_inverted=true` 后 `power_on`/`reboot` 出现启动日志，重复 `power_on` 不再冷启动 | **通过** |
| Windows `kede-hi3095` 四按钮（上电/下电/重启/进 HiBoot） | `win-hi3095-buttons.json` 经 `/boards op=set_buttons` 写入；脚本等待 `HiBoot FW Start` 后发 `<c-b>`，检测到 `[hiboot console]#` | **通过**（进入的是 HiBoot console，不是 U-Boot） |
| `.151` `TL3588` `enter_uboot` 脚本按钮 | 新版本重启后 `POST /action {"id":"enter_uboot"}` 返回 `ok:true, output:"uboot prompt detected"`；`/agent/probe` 为 `state:"uboot"`；日志见 `U-Boot 2024.07` 与 `=>` | **通过** |
| `.151` `TL3588` TFTP 加载 `boot.itb` | `tftpboot 0x02000000 TL3588/boot.itb` → `Bytes transferred = 22669280 (159e7e0 hex)`；`/tftp/status` 显示 `last_xfer_ok:true, last_xfer_blksize:1468, last_xfer_path:"TL3588/boot.itb"` | **通过** |
| `.151` `TL3588` TFTP 启动内核 | `setenv bootargs ... root=/dev/mmcblk0p5 rw rootwait` + `bootm 0x02000000`；日志出现 `QSemOS(QSemOS Reference Distro) V1.0.2507 opt-tl3588-ab ttyFIQ0` 与 `opt-tl3588-ab login:`；root/Ncti2023 登录成功，`uptime` 0 min，`uptime; echo FINAL_OK` 输出 `FINAL_OK` | **通过** |
| `TL3588` U-Boot 网络可达性 | U-Boot 只有 `ethernet@fe1b0000`；`setenv ipaddr 172.16.22.120` + `serverip 172.16.22.151` 后 `ping 172.16.22.151` 返回 `host ... is alive` | **通过** |
| `agent-help` 更新 | 新版本 `/agent-help?format=md` 含 `7.3 实测板卡流程` 与 `tl3588-uboot-tftp-itb.md`/`kede-hi3095-hiboot-tftp.md` 引用；`/agent-help/LIN_TL3588?format=md` 含 `boot.itb` 与 `serverip` 网段提示 | **通过** |
| share skill 下载 | `.151` 原 `share.enable=false` 导致 `/share/skills/*` 404；通过 `POST /config/full` 开启后 `tl3588-uboot-tftp-itb.md`（2916 B）、`ssh-bridge-relay-uboot-buttons.md`（3671 B）、`ssh-bridge-relay.md`（863 B）均 200 | **通过**（需 `share.enable=true`） |
| Go 全量测试 | `go test ./...` 全部包通过 | **通过** |

### 0.2 不通过清单（按三类口径）

| 类别 | 项目 | 结论 |
|---|---|---|
| **② 当前环境/硬件无法测试（ENV-BLOCKED）** | `kede-hi3095` 进标准 U-Boot：启动链为 L1FW → HiBoot → Linux，无 `U-Boot` 提示符；`<c-b>` 进入 `[hiboot console]#`（HiBoot 0.209.0.0，仅 15 条命令，无 `setenv`/`tftpboot`） | **不通过（硬件启动链限制）**；已改用 TL3588 验证真 U-Boot + TFTP 全链路 |
| **② 当前环境/硬件无法测试（ENV-BLOCKED）** | `kede-hi3095` HiBoot 下 TFTP：`net_env ethdev 0` 后 eth0 linked/active，设 IP 192.168.0.50/serverip 192.168.0.1/tftpdstp 3969 后 `tftp 0x8a000000 WIN_HI3095/hello.txt` 仍 `Cmd Exec Err-14` 超时；主机 ARP 可见板 MAC 但 ping 192.168.0.50 超时，V5 TFTP `last_xfer` 为空 | **不通过（网络/硬件问题未定位）** |
| **② 当前环境/硬件无法测试（ENV-BLOCKED）** | `.151` 用继电器控制 `TL3588` 上下电/重启：`.151` 仅 CH340（ttyUSB0=TL3588 控制台）与 USB Dual_Serial（ACM0/ACM1），无继电器 USB 设备；V4 的 `tl3588-power.linux_port=/dev/ttyUSB0` 与控制台设备冲突 | **未测（无硬件）**；本轮 TL3588 用 Linux `reboot` 软件重启配合 `enter_uboot` 已验证 |

### 0.3 未测清单

- `.151` 上 `TL3588` 的 `Image`（43MB）直接 TFTP（本轮只传 `boot.itb` 22MB；实测协商 blksize=1468，理论可传但未实传）。
- `OK3562` 本轮未重新执行 U-Boot/TFTP 实测（已有 `share/skills/ok3562-uboot-tftp-ramdisk.md` 参考资料，未作为本轮通过项）。
- `.151` `TL3588` 继电器上下电（硬件缺失，见 0.2）。
- Windows V5 桌面端/托盘与 `.151` 以外其他实例的更新二进制部署（本轮只把新 Linux 管理进程部署到 `.151` 并实测；Windows 侧仅复用此前已实测的 COM3 继电器/按钮结果）。
- `agent-help` 全文所有命令逐条重新执行（本轮只验证与 U-Boot/TFTP/按钮相关的新增及改动段落，其余沿用既有测试报告）。

## 1. 关键证据

- TL3588 最终 TFTP 启动日志：`C:\code\ssh-bridge-v5\ssh-bridge-v5_work\tl3588-final-tftp-boot.log`（约 94KB，包含 `QSemOS`、`opt-tl3588-ab login:`）。
- 首次 TL3588 TFTP 启动日志：`C:\code\ssh-bridge-v5\ssh-bridge-v5_work\tl3588-tftp-boot.log`。
- kede-hi3095 启动日志：`C:\code\ssh-bridge-v5\ssh-bridge-v5_work\kede-hi3095-boot-full.log`（27586 字节，证明无标准 U-Boot）。
- Windows 按钮定义：`C:\code\ssh-bridge-v5\ssh-bridge-v5_work\win-hi3095-buttons.json`。
- `.151` 共享目录已放入：`share/TL3588/boot.itb`（22,669,280 B）、`share/TL3588/tl3588-evm.dtb`（280,142 B）、`share/TL3588/Image`（43,252,224 B）；文件来源 `.96:/home/yanggan/share2/auto-workspace/oee_build/rockchip/tl3588/output/`。
- `.151` 配置改动：`tftp.enable=true, port=69, root=share, bind_ip=""`；`share.enable=true`（原为 false）；`boards.LIN_TL3588.buttons` 新增脚本按钮 `enter_uboot`。V5 新版本二进制 `20261230-101938` 已部署，旧二进制已备份为同目录 `.bak.*`。

## 2. 重要结论

1. TL3588 是当前可验证的真 U-Boot 板卡：必须用 `<c-c>` 打断（空格无效），U-Boot 网口在 172.16.22.x（不是 192.168.0.x），TFTP 传 `boot.itb` 到 0x02000000 后 `bootm 0x02000000` 可启动到 QSemOS 登录。
2. kede-hi3095 没有标准 U-Boot；HiBoot console 只能进 `[hiboot console]#`，不能按标准 U-Boot 命令 `tftpboot`/`setenv` 操作；其继电器上下电/重启已在 Windows COM3 实测可用，但 TFTP 网络尚未打通。
3. V5 的 `POST /boards op=set_buttons`、Lua `enter_uboot` 按钮、`/action`、`/agent/probe` 状态检测在 TL3588 上实测通过；已补充 share skills 与用户 skill `ssh-bridge-relay-uboot-buttons`。
