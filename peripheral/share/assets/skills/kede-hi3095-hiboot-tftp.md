# Skill: kede-hi3095（HiBoot，不是标准 U-Boot）+ TFTP 说明

## 关键结论（实测）

- 启动链：`L1FW` → `HiBoot FW Start!`（HiBoot 0.209.0.0）→ `Boot from Area 0` → 直接加载 Linux 5.10（`boot from atf`）。**全程没有 U-Boot 横幅/`U-Boot>`/`=>` 提示符**。
- `HiBoot FW Start` 后持续发送 `<c-b>` 进入的是 `[hiboot console]#`，**不是 U-Boot**。`L1FW` 阶段也有一处 `Press 'ctrl + b' skip autoboot`，那是 L1FW Tiny-Console，不是 HiBoot。
- HiBoot console `help` 的 15 条命令：`help`、`reg_rd`、`reg_wr`、`dump`、`go`、`sfc_probe`、`bdinfo_show`、`bootm {dtb_addr} {kernel_addr} {intrd_addr}`、`ping`、`tftp {addr} {filename}`、`phyread`、`phywrite`、`net_env`、`net_debug`、`net_list`、`ext4load`。没有 `setenv` / `tftpboot` / `booti`，不要照抄标准 U-Boot 命令。
- 服务器 `build.sh` 中的 `tftpboot`/`bootm 0x8b980000 ...` 是标准 U-Boot 命令，无法直接用于当前 HiBoot console；需改用 HiBoot 的 `net_env`/`tftp`/`bootm {dtb} {kernel} {initrd}` 语法。

## 继电器（Windows COM3，24V，ch1）

- 该板继电器 `relays.24V.io_inverted` 必须为 `true`（实测：`false` 时点 `power_on` 无输出、点 `power_off` 反而出现 Cold boot；改 `true` 后 `power_on`/`reboot` 都出现冷启动日志，重复 `power_on` 不再冷启动）。
- Windows V5 按钮定义见 `ssh-bridge-relay-uboot-buttons.md` 模板；`enter_uboot` 脚本会等待 `HiBoot FW Start` 再发 `<c-b>` 并检测 `[hiboot console]#`。

## HiBoot 下 TFTP（当前未打通，留给后续排查）

- `net_env`：默认 `ethdev:01` 调 `ping` 报 `[net_init 117] failed to get device info`；设 `net_env ethdev 0` 后 eth0 `linked: yes active: yes`。
- 尝试设置 `ipaddr 192.168.0.50`、`netmask 255.255.255.0`、`gatewayip 192.168.0.1`、`serverip 192.168.0.1`、`tftpdstp 3969` 后 `tftp 0x8a000000 WIN_HI3095/hello.txt` 仍报 `Cmd Exec Err-14` 超时；Windows 主机 ARP 表可见板 MAC `08-08-08-08-08-00`，但主机 ping `192.168.0.50` 超时，V5 TFTP `last_xfer` 为空。
- 在打通 HiBoot TFTP 前，**不要宣称 kede-hi3095 已可 TFTP 启动内核**；需要继续排查板端网口/交换/VLAN 或改用可进标准 U-Boot 的板卡验证 TFTP 链路。
