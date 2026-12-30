# Skill: 继电器上下电 / 重启

```bash
curl -s "$BASE/actions?board=$BOARD"
curl -s -X POST -H 'Content-Type: application/json' \
  -d "{\"board\":\"$BOARD\",\"id\":\"power_on\"}" $BASE/action
curl -s -X POST -H 'Content-Type: application/json' \
  -d "{\"board\":\"$BOARD\",\"id\":\"power_off\"}" $BASE/action
curl -s -X POST -H 'Content-Type: application/json' \
  -d "{\"board\":\"$BOARD\",\"id\":\"reboot\"}" $BASE/action
```
抢 U-Boot：reboot 后立刻 `send_keys` 空格 `duration≈8~10 interval=0.05`（TL3588 必须 `<c-c>`，空格无效；无标准 U-Boot 的 kede-hi3095 进入的是 HiBoot console）。

**先校准极性**：点 `power_on` 无输出、`power_off` 反而冷启动 = `io_inverted` 反了，先改正并实测 `power_on`/`power_off`/`reboot`。完整按钮创建模板见 `ssh-bridge-relay-uboot-buttons.md`。
