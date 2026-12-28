#!/usr/bin/env python3
"""OK3568 实板测试（Ubuntu 主机，39xxx 隔离端口）。

前置条件（由本脚本自行检查/准备）：
  * Ubuntu 主机（remote.json 指向 yanggan@172.16.38.96）上旧正式版 ssh_bridge_manager 仍在运行，
    且 /etc/ssh-bridge/ssh_bridge_config.json 配置了 OK3568_A（/dev/ttyUSB0）与继电器 OK3568-PWR；
  * 本脚本开始前临时通过旧正式版自己的 POST /serial/close 释放 /dev/ttyUSB0（避免两个读线程抢走
    串口输出），结束后无论成功失败都会 POST /serial/open 恢复；不改旧正式版配置/进程/端口；
  * 被测版本使用独立工作目录与 39098 端口；不占用 18081/2222/UDP 18071/38472 等旧版端口。
  * OK3568 只使用 OK3568_A 对应的 /dev/ttyUSB0 与继电器 /dev/ttyUSB2；不触发进升级模式按钮。

运行（在工程根目录）：
  <work>/venv/Scripts/python.exe tests/test_ok3568_linux.py
"""
from __future__ import annotations

import base64
import hashlib
import json
import os
import re
import secrets
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import (  # noqa: E402
    CaseRunner,
    REPORT_DIR,
    TEST_TMP,
    http_json,
    tcsession,
)
from remote import Remote, load_remote_config  # noqa: E402

TEST_PORT = 39098
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-ok3568-test"
REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
OLD_BASE_PORT = 18081
BOARD_USER = "root"
BOARD_PASS = os.environ.get("SBV5_OK3568_PASSWORD", "Ncti2023")
REPORT_PATH = os.path.join(REPORT_DIR, "ok3568_linux_latest.txt")


def _ansi_strip(s: str) -> str:
    return re.sub(r"\x1b\[[0-9;?]*[ -/]*[@-~]", "", s)


def _hget(h: dict, name: str) -> str | None:
    for k, v in (h or {}).items():
        if k.lower() == name.lower():
            return v
    return None


def _wait(pred, timeout: float, desc: str, interval: float = 0.1):
    end = time.time() + timeout
    last = None
    while time.time() < end:
        try:
            last = pred()
            if last:
                return last
        except Exception as e:  # noqa: BLE001
            last = e
        time.sleep(interval)
    raise AssertionError(f"等待 {desc} 超时（{timeout}s），最后结果: {last!r}")


class OldOfficial:
    """旧正式版只读观测 + 用其公开 API 临时释放/恢复串口。"""

    def __init__(self, cfg: dict, board: str):
        self.base = f"http://{cfg['host']}:{OLD_BASE_PORT}"
        self.board = board
        self.closed_by_us = False
        self.orig_connected = None
        self.orig_health = None
        self.orig_config_hash = None

    def req(self, method: str, path: str, body=None, timeout: float = 5.0):
        return http_json(method, self.base + path, body=body, timeout=timeout)

    def snapshot(self):
        s, _, h, raw = self.req("GET", "/health")
        assert s == 200 and h.get("ok") is True, f"旧正式版不可用: {s} {raw[:200]}"
        self.orig_health = dict(h)
        s, _, st, raw = self.req("GET", f"/status?board={self.board}")
        assert s == 200 and isinstance(st, dict), f"旧正式版 status 失败: {s} {raw[:200]}"
        self.orig_connected = bool(st.get("serial_connected"))
        return st

    def release_serial(self):
        st = self.snapshot()
        if self.orig_connected:
            s, _, b, raw = self.req("POST", "/serial/close", {"board": self.board})
            assert s == 200, f"旧正式版 serial_close 失败: {s} {raw[:200]}"
            self.closed_by_us = True
            _wait(
                lambda: self.req("GET", f"/status?board={self.board}")[2].get("serial_connected") is False,
                3.0,
                "旧正式版释放串口",
            )
        return st

    def restore_serial(self):
        if not self.closed_by_us:
            return
        for _ in range(3):
            try:
                s, _, b, raw = self.req("POST", "/serial/open", {"board": self.board})
                if s == 200:
                    break
            except OSError:
                pass
            time.sleep(0.3)
        self.closed_by_us = False

        def cur_st():
            s, _, st, _ = self.req("GET", f"/status?board={self.board}")
            return st if s == 200 else None

        _wait(lambda: (cur_st() or {}).get("serial_connected") is True, 6.0, "旧正式版重新打开串口")


class Inst:
    """一个运行在 Ubuntu 上的 v5 Manager 测试实例。"""

    def __init__(self, r: Remote, cfg: dict, board: str, config: dict, run_dir: str, port: int):
        self.r = r
        self.cfg = cfg
        self.host = cfg["host"]
        self.board = board
        self.port = port
        self.config = config
        self.run_dir = r.rewrite(run_dir)
        self.wd = self.run_dir + "/wd"
        self.pid: int | None = None
        self.base = f"http://{self.host}:{self.port}"
        self.version = ""
        self._sids: dict[str, str] = {}

    def req(self, method: str, path: str, body=None, sid: str = "OK-GENERIC", timeout: float = 20.0):
        headers = {}
        if sid:
            # 同一测试标签复用同一个稳定 X-Agent-Session（锁持有/释放必须是同一个 SID）
            if sid not in self._sids:
                self._sids[sid] = tcsession(sid)
            headers["X-Agent-Session"] = self._sids[sid]
        attempts = 2 if method == "GET" else 1
        last_err = None
        for i in range(attempts):
            try:
                return http_json(method, self.base + path, body=body, headers=headers, timeout=timeout)
            except OSError as e:  # Windows→Ubuntu 远端链路偶发 reset：GET 重试一次
                last_err = e
                if i + 1 >= attempts:
                    raise
                time.sleep(0.25)
        raise last_err  # type: ignore[misc]

    def start(self):
        self.r.run(f"rm -rf '{self.run_dir}' && mkdir -p '{self.wd}'", check=True)
        local_cfg = os.path.join(TEST_TMP, f"ok3568-config-{int(time.time())}.json")
        with open(local_cfg, "w", encoding="utf-8") as f:
            json.dump(self.config, f, ensure_ascii=False, indent=1)
        self.r.put(local_cfg, self.wd + "/config.json", mode=0o600)
        cmd = (
            f"mkdir -p '{self.wd}'; nohup '{self.r.rewrite(REMOTE_BIN)}' --work-dir '{self.wd}' "
            f"--host 0.0.0.0 --port {self.port} >> '{self.wd}/manager.log' 2>&1 < /dev/null & echo PID=$!"
        )
        rc, out, err = self.r.run(cmd, timeout=15)
        m = re.search(r"PID=(\d+)", out + err)
        assert m, f"启动 v5 实例未拿到 PID: rc={rc} out={out!r} err={err!r}"
        self.pid = int(m.group(1))
        self.version = _wait(self._health_version, 15.0, "v5 实例 /health 就绪")
        assert self.version, "健康检查版本为空"
        return self

    def _health_version(self):
        s, _, b, raw = self.req("GET", "/health", sid=None, timeout=3)
        if s == 200 and isinstance(b, dict):
            if b.get("http_port") != self.port:
                raise AssertionError(f"端口串味: /health http_port={b.get('http_port')}")
            return b.get("version", "")
        return ""

    def stop(self):
        if not self.pid:
            return
        self.r.run(
            f"kill {self.pid} 2>/dev/null || true; "
            f"for i in $(seq 1 30); do kill -0 {self.pid} 2>/dev/null || break; sleep 0.1; done; "
            f"kill -9 {self.pid} 2>/dev/null || true",
            timeout=10,
        )
        self.pid = None

    def health(self) -> dict:
        s, _, b, raw = self.req("GET", "/health", sid=None, timeout=5)
        assert s == 200 and isinstance(b, dict), f"/health 失败 {s} {raw[:200]}"
        return b

    def status(self) -> dict:
        s, _, b, raw = self.req("GET", f"/status?board={self.board}", sid="OK-STATUS", timeout=8)
        assert s == 200 and isinstance(b, dict), f"/status 失败 {s} {raw[:300]}"
        return b

    def stats(self) -> dict:
        s, _, b, raw = self.req("GET", f"/channel/stats?board={self.board}", sid="OK-STATS", timeout=8)
        assert s == 200 and isinstance(b, dict), f"/channel/stats 失败 {s} {raw[:300]}"
        return b

    def log_raw(self, full: bool = True, chars: int = 200000, timeout: float = 10.0):
        extra = f"&full=1&chars={chars}" if full else f"&chars={chars}"
        s, h, b, raw = self.req("GET", f"/log?board={self.board}{extra}", sid="OK-LOG", timeout=timeout)
        assert s == 200, f"/log 失败 {s} {raw[:200]}"
        return h, raw

    def log_text(self, full: bool = True, chars: int = 200000) -> str:
        _, raw = self.log_raw(full=full, chars=chars)
        return raw.decode("utf-8", errors="replace")

    def write(self, data: bytes | None = None, text: str | None = None, sid: str = "OK-WRITE"):
        body = {"board": self.board}
        if data is not None:
            body["hex"] = data.hex()
        else:
            body["data"] = text or ""
        s, _, b, raw = self.req("POST", "/write", body, sid=sid, timeout=8)
        assert s in (200, 202), f"/write 失败 {s} {raw[:200]}"
        return s, b

    def probe(self) -> dict:
        s, _, b, raw = self.req("GET", f"/agent/probe?board={self.board}", sid="OK-PROBE", timeout=8)
        assert s == 200 and isinstance(b, dict), f"/agent/probe 失败 {s} {raw[:200]}"
        return b

    def exec(self, command: str, timeout: float = 15.0, sid: str = "OK-EXEC"):
        s, _, b, raw = self.req(
            "POST", "/agent/exec", {"board": self.board, "command": command, "timeout": timeout}, sid=sid, timeout=timeout + 10
        )
        assert s == 200 and isinstance(b, dict), f"/agent/exec 失败 {s} {raw[:300]}"
        return b

    def command_block(self, command: str, timeout: float = 2.0, sid: str = "OK-CMD-BLOCK"):
        s, _, b, raw = self.req(
            "POST", "/command_block", {"board": self.board, "command": command, "timeout": timeout}, sid=sid, timeout=timeout + 8
        )
        assert s == 200 and isinstance(b, dict), f"/command_block 失败 {s} {raw[:300]}"
        return b

    def wait_log_contains(self, needle: str, timeout: float = 8.0, desc: str | None = None) -> str:
        def hit():
            t = self.log_text()
            return t if needle in t else None

        return _wait(hit, timeout, desc or f"日志出现 {needle!r}", interval=0.12)


def _tail_text(s: str, n: int = 1200) -> str:
    return _ansi_strip(s)[-n:]


def ensure_shell(inst: Inst, timeout: float = 18.0):
    """把 OK3568 控制台带到 root shell；兼容 login/Password/首次 expired 改密残留。"""
    deadline = time.time() + timeout
    last_probe = None
    while time.time() < deadline:
        try:
            p = inst.probe()
            last_probe = p
        except AssertionError:
            p = {}
        if p.get("state") == "shell":
            return p
        tail = _tail_text(inst.log_text(chars=12000), 2500)
        if "New password:" in tail:
            inst.write(text=BOARD_PASS + "\r", sid="OK-LOGIN")
            time.sleep(0.4)
            continue
        if "Retype new password:" in tail:
            inst.write(text=BOARD_PASS + "\r", sid="OK-LOGIN")
            time.sleep(0.7)
            continue
        if re.search(r"Password:\s*$", tail):
            inst.write(text=BOARD_PASS + "\r", sid="OK-LOGIN")
            time.sleep(0.8)
            continue
        if re.search(r"login:\s*$", tail) or not tail or p.get("state") in ("unknown", "login"):
            # 新打开的串口可能错过 getty 初始 login: 横幅；直接输用户名
            inst.write(text=BOARD_USER + "\r", sid="OK-LOGIN")
            time.sleep(0.45)
            continue
        # 卡在续行/异常提示先 Ctrl+C，再回车
        if re.search(r"(^|\n)> ", tail):
            inst.write(data=b"\x03", sid="OK-LOGIN")
        inst.write(data=b"\r", sid="OK-LOGIN")
        time.sleep(0.35)
    p = inst.probe()
    raise AssertionError(f"无法进入 shell，当前 probe={p} log_tail={_tail_text(inst.log_text(chars=12000), 1500)!r}")


def wait_connected(inst: Inst, timeout: float = 8.0):
    return _wait(lambda: inst.status().get("serial_connected") is True, timeout, "OK3568 串口连通")


def log_hdr(inst: Inst):
    _, h, _, _ = inst.req("GET", f"/log?board={inst.board}&full=1&chars=1", sid="OK-CURSOR", timeout=8)
    return int(_hget(h, "X-Log-Epoch") or 0), int(_hget(h, "X-Log-Total") or 0)


def spawn(fn):
    box = {}

    def runner():
        try:
            box["value"] = fn()
        except Exception as e:  # noqa: BLE001
            box["error"] = e

    th = threading.Thread(target=runner, daemon=True)
    th.start()
    return th, box


def join(box, th, timeout: float = 15.0):
    th.join(timeout)
    assert not th.is_alive(), "后台请求线程未在预期时间内结束"
    if "error" in box:
        raise box["error"]
    return box["value"]


def build_config(old_cfg: dict, board_name: str, board_cfg: dict, work_dir: str):
    buttons = board_cfg.get("buttons") or []
    old_relays = old_cfg.get("relays") or {}
    relays = {}
    for name, rl in old_relays.items():
        if not isinstance(rl, dict):
            continue
        port = rl.get("linux_port") or rl.get("port") or ""
        if not port.startswith("/dev/ttyUSB"):
            continue
        relays[name] = {
            "enable": True,
            "linux_port": port,
            "relay_channels": int(rl.get("relay_channels", 2)),
            "baudrate": int(rl.get("baudrate", 9600)),
            "io_inverted": bool(rl.get("io_inverted", False)),
            "post_write_delay_ms": int(rl.get("post_write_delay_ms", 100)),
        }
    assert relays, f"旧配置里没有 /dev/ttyUSB* 继电器: {old_relays}"
    cfg = {
        "eadk": {"tool": "ssh-bridge"},
        "default": {
            "username": BOARD_USER,
            "password": "",
            "buffer_size": 1048576,
            "log_enabled": True,
            "work_dir": work_dir,
            "log_dir": work_dir + "/logs",
            "http_port": TEST_PORT,
            "alias": "ok3568-v5-test",
            "auto_discover_serial": False,
            "auto_follow_active": False,
        },
        "boards": {
            board_name: {
                "enable": True,
                "port": 39222,
                "serial_device": board_cfg.get("serial_device", "/dev/ttyUSB0"),
                "baudrate": int(board_cfg.get("baudrate", 115200)),
                "databits": 8,
                "parity": "none",
                "stopbits": "1",
                "flowcontrol": "none",
                "line_ending": board_cfg.get("line_ending", "lf"),
                "encoding": "utf-8",
                "dtr": bool(board_cfg.get("dtr", True)),
                "rts": bool(board_cfg.get("rts", True)),
                "timestamp": False,
                "discoverable": False,
                "target_username": BOARD_USER,
                "target_password": "",
                "auto_open": True,
                "buttons": buttons,
            }
        },
        "ssh": {},
        "relays": relays,
        "inbound_ssh": {"enable": False, "port": 39223},
        "tftp": {
            "enable": False,
            "port": 39669,
            "bind_ip": "0.0.0.0",
            "root": work_dir + "/share",
            "create_board_dirs": False,
            "allow_write": True,
        },
        "tunnel": {
            "server_addr": "sshbridge.online",
            "token": "",
            "dashboard_user": "",
            "dashboard_password": "",
            "exe_path": "",
            "map_inbound_ssh": False,
            "map_http": True,
            "remote_port": 0,
            "inbound_ssh_remote_port": 0,
            "server_port": 7321,
            "dashboard_port": 7322,
            "http_port": 18087,
            "local_port": TEST_PORT,
            "last_remote_port": 0,
            "last_inbound_ssh_remote_port": 0,
        },
        "nfs": {"uid": 0, "gid": 0, "enable": False, "export_alias": "/share"},
        "board_net": {"cidr": "", "host_ip": ""},
        "agent_net": {"cidr": "", "host_ip": ""},
        "tcp_forward": {"enable": False},
    }
    return cfg


def main() -> int:
    remote_cfg = load_remote_config()
    runner = CaseRunner("OK3568 实板测试（Ubuntu /dev/ttyUSB0）")
    r = Remote(remote_cfg)
    old = None
    inst = None
    ctx: dict = {}
    try:
        # 读取旧配置并临时释放串口（只调用旧正式版公开 API，不改配置）
        rc, out, err = r.run("cat /etc/ssh-bridge/ssh_bridge_config.json", check=True)
        old_cfg = json.loads(out)
        board_name = "OK3568_A" if "OK3568_A" in old_cfg.get("boards", {}) else None
        if board_name is None:
            for k, v in old_cfg.get("boards", {}).items():
                dev = (v or {}).get("serial_device", "")
                if dev.startswith("/dev/ttyUSB"):
                    board_name = k
                    break
        assert board_name, f"旧配置中找不到 /dev/ttyUSB* 板卡: {list(old_cfg.get('boards', {}))}"
        board_cfg = old_cfg["boards"][board_name]
        serial_dev = board_cfg.get("serial_device", "")
        assert serial_dev.startswith("/dev/ttyUSB"), f"板卡串口不是 USB 串口: {serial_dev}"
        ctx["board"] = board_name
        ctx["serial_dev"] = serial_dev
        ctx["buttons"] = [b.get("id") for b in (board_cfg.get("buttons") or [])]
        assert "reboot" in ctx["buttons"], f"配置缺少 reboot 按钮: {ctx['buttons']}"
        rc, out, _ = r.run(
            "md5sum /etc/ssh-bridge/ssh_bridge_config.json; "
            "pgrep -f '^/usr/bin/ssh_bridge_manager -c /etc/ssh-bridge/ssh_bridge_config.json$' || true; "
            "ls -l /dev/ttyUSB* 2>&1"
        )
        ctx["old_hash"] = out.strip().splitlines()[0].split()[0]
        ctx["old_pid"] = out.strip().splitlines()[1].strip() if len(out.strip().splitlines()) > 1 else ""
        print("环境:", json.dumps({"remote": remote_cfg["host"], "board": board_name,
                                    "serial": serial_dev, "old_pid": ctx["old_pid"]}, ensure_ascii=False))

        old = OldOfficial(remote_cfg, board_name)
        old.release_serial()
        print("旧正式版已临时释放串口 -> 由 v5 测试实例独占读取")

        local_cfg = build_config(old_cfg, board_name, board_cfg, r.rewrite(REMOTE_RUN) + "/wd")
        inst = Inst(r, remote_cfg, board_name, local_cfg, REMOTE_RUN, TEST_PORT)
        inst.start()
        print(f"v5 测试实例已启动: version={inst.version} port={TEST_PORT}")
        wait_connected(inst)

        # ---------------- L01 启动/同机隔离/真实串口与 agent 基础 ----------------
        def l01_env_and_board():
            assert inst.version, "版本号为空"
            h = inst.health()
            assert h["http_port"] == TEST_PORT and h["bridge_count"] == 1, h
            st = inst.status()
            assert st["serial_connected"] is True and st["want_open"] is True, st
            assert st["device"] == serial_dev and st["baudrate"] == 115200, st
            assert st["channel_type"] == "board" and st["type"] == "serial", st
            assert st["log_enabled"] is True and st["log_disk_active"] is True, st
            disk = st["log_disk_path"]
            assert disk.endswith(".log"), disk
            # 旧正式版仍在自身 18081 端口存活，配置/进程未动
            s, _, oh, _ = old.req("GET", "/health")
            assert s == 200 and oh["ok"] is True, oh
            assert oh["version"] == old.orig_health["version"], (oh, old.orig_health)
            assert oh["http_port"] == OLD_BASE_PORT, oh
            rc2, out2, _ = r.run(
                "md5sum /etc/ssh-bridge/ssh_bridge_config.json; "
                "pgrep -f '^/usr/bin/ssh_bridge_manager -c /etc/ssh-bridge/ssh_bridge_config.json$' || true"
            )
            lines = out2.strip().splitlines()
            assert lines[0].split()[0] == ctx["old_hash"], "旧正式版配置文件被改动了"
            if ctx["old_pid"]:
                assert lines[1].strip() == ctx["old_pid"], "旧正式版 PID 发生变化"
            # 端口枚举与统计
            s, _, ports, _ = inst.req("GET", "/serial/ports", sid="OK-L01")
            assert s == 200 and any((p.get("device") == serial_dev or p.get("path") == serial_dev) for p in ports), ports
            stt = inst.stats()
            assert stt["connected"] is True and stt["channel_type"] == "board", stt
            assert isinstance(stt["serial"]["errors"], dict), stt
            for k in ("break", "buffer_overrun", "frame", "overrun", "parity"):
                assert isinstance(stt["serial"]["errors"][k], int), stt
            for k in ("cts", "dcd", "dsr", "ri"):
                assert isinstance(stt["serial"]["modem_lines"][k], bool), stt
            ctx["stats0"] = stt
            # 继电器枚举
            s, _, rl, _ = inst.req("GET", "/relays", sid="OK-L01")
            assert s == 200 and rl.get("count", 0) >= 1, rl
            assert any(x.get("effective_port") == "/dev/ttyUSB2" for x in rl["relays"]), rl
            # 动作按钮
            s, _, acts, _ = inst.req("GET", f"/actions?board={board_name}", sid="OK-L01")
            assert s == 200, acts
            ids = [b.get("id") for b in acts.get("buttons", [])]
            assert "reboot" in ids and "enter_upgrade_mode" in ids, ids
            # 串口实板登录与 agent
            p = ensure_shell(inst)
            assert p["state"] == "shell" and p["channel_type"] == "board", p
            ctx["uptime_before"] = None
            tok = "OK_L01_" + secrets.token_hex(3)
            b = inst.exec(f"echo {tok}; hostname; uname -m; grep -m1 Linux /proc/version; cat /proc/uptime", timeout=15)
            assert b["timed_out"] is False and b["state"] == "shell", b
            out = b["output"]
            assert tok in out and "ok3568" in out and "aarch64" in out, out
            assert "5.10.0-openeuler" in out, out
            m = re.search(r"(\d+\.\d+)", out.splitlines()[-1])
            assert m, out
            ctx["uptime_before"] = float(m.group(1))
            ctx["host_state"] = inst.probe()
            assert ctx["host_state"]["state"] == "shell", ctx["host_state"]
            print("  板端:", ctx["host_state"], "uptime_before=", ctx["uptime_before"])

        runner.check("OK-L01", "39xxx 同机隔离启动、旧正式版未动、/dev/ttyUSB0 实板连接/枚举/继电器/按钮、root shell agent 基础", l01_env_and_board)

        # ---------------- L02 串口写/命令/阻塞/UTF-8/日志游标/时间戳 ----------------
        def l02_serial_and_log():
            ensure_shell(inst)
            tok = secrets.token_hex(3)
            # /write 原文
            inst.write(text=f"echo OK_W_{tok}\n", sid="OK-L02")
            inst.wait_log_contains(f"OK_W_{tok}", 6, "/write echo")
            # /command 异步入队
            c_tok = f"OK_C_{tok}"
            s, _, cb, raw = inst.req("POST", "/command", {"board": board_name, "command": f"echo {c_tok}"}, sid="OK-L02", timeout=8)
            assert s == 202 and isinstance(cb, dict), (s, raw[:200])
            inst.wait_log_contains(c_tok, 6, "/command")
            # /command_block 同步取窗 + 中文 UTF-8
            b_tok = f"OK_B_{tok}"
            cb = inst.command_block(f"printf '%s\\n' '{b_tok}中文测试'; echo BLOCK_DONE_{tok}", timeout=1.5, sid="OK-L02")
            assert cb["timeout"] == 1.5 and b_tok in cb["output"] and "中文测试" in cb["output"], cb
            assert f"{b_tok}中文测试" in cb["output"], cb["output"]  # 板端真实输出（前方还会回显命令行）
            # 非 ASCII 命令写 + 回显
            u_tok = f"OK_中文_{tok}"
            inst.write(text=f"echo '{u_tok}'\n", sid="OK-L02")
            inst.wait_log_contains(u_tok, 6, "UTF-8 串口回显")
            # 统计递增
            stt = inst.stats()
            s0 = ctx["stats0"]
            assert stt["tx_bytes"] > s0["tx_bytes"] and stt["rx_bytes"] > s0["rx_bytes"], (s0, stt)
            assert stt["last_rx_at"] and stt["last_tx_at"], stt
            for k in ("break", "buffer_overrun", "frame", "overrun", "parity"):
                assert stt["serial"]["errors"][k] == s0["serial"]["errors"][k] or stt["serial"]["errors"][k] >= 0
            # /log 游标增量 + 头字段
            epoch, total = log_hdr(inst)
            inc_tok = f"INC_{tok}"
            s, _, _, _ = inst.req("POST", "/command", {"board": board_name, "command": f"echo {inc_tok}"}, sid="OK-L02", timeout=8)
            assert s == 202
            _wait(lambda: log_hdr(inst)[1] > total, 6, "日志总量增长")
            epoch2, total2 = log_hdr(inst)
            assert epoch2 == epoch and total2 > total, (epoch, total, epoch2, total2)
            s, h, _, raw = inst.req("GET", f"/log?board={board_name}&since={total}&epoch={epoch}", sid="OK-L02", timeout=8)
            assert s == 200 and inc_tok.encode() in raw, (s, raw[:300])
            assert _hget(h, "X-Log-Total") == str(total2) and _hget(h, "X-Log-Epoch") == str(epoch), h
            assert int(_hget(h, "X-Log-Truncated") or 0) == 0, h
            # /log/download 保留 marker
            s, h, _, raw = inst.req("GET", f"/log/download?board={board_name}", sid="OK-L02", timeout=10)
            assert s == 200 and inc_tok.encode() in raw and "attachment" in (_hget(h, "Content-Disposition") or ""), raw[-300:]
            # 时间戳烘焙开启/关闭（不落盘）
            s, _, tb, _ = inst.req("POST", "/channel/configure", {"board": board_name, "timestamp": True}, sid="OK-L02", timeout=8)
            assert s == 200 and tb.get("timestamp") is True, tb
            st_ts = inst.status()
            assert st_ts["timestamp"] is True, st_ts
            ts_tok = f"TS_{tok}"
            cb = inst.command_block(f"echo {ts_tok}", timeout=1.0, sid="OK-L02")
            assert re.search(r"\[\d{2}:\d{2}:\d{2}\.\d\]", cb["output"]), cb["output"]
            assert ts_tok in cb["output"], cb["output"]
            s, _, tb, _ = inst.req("POST", "/channel/configure", {"board": board_name, "timestamp": False}, sid="OK-L02", timeout=8)
            assert s == 200 and tb.get("timestamp") is False, tb
            s, _, full, _ = inst.req("GET", "/config/full", sid="OK-L02", timeout=8)
            assert s == 200 and full["boards"][board_name].get("timestamp") is False, "非持久化配置写盘了"

        runner.check("OK-L02", "实板 /write /command /command_block /UTF-8、日志游标/增量/download、时间戳烘焙与不落盘", l02_serial_and_log)

        # ---------------- L03 Agent 控制面：锁/send_keys/wait/expect/resize ----------------
        def l03_agent_control():
            ensure_shell(inst)
            tok = secrets.token_hex(3)
            owner, other = "ok-owner-" + tok, "ok-other-" + tok
            # lock
            s, _, lk, _ = inst.req("POST", "/lock", {"board": board_name, "ttl_ms": 30000}, sid=owner, timeout=8)
            assert s == 200 and lk.get("held") is True, (s, lk)
            s, _, eb, _ = inst.req("POST", "/command", {"board": board_name, "command": "echo LOCK_DENIED_" + tok}, sid=other, timeout=8)
            assert s == 423 and eb.get("error") == "agent_lock", (s, eb)
            # 无 SID /write 放行（只发空回车不破坏 shell）
            s, _ = inst.write(data=b"\r", sid="")
            assert s in (200, 202)
            # 同 SID 放行
            s, _, _, _ = inst.req("POST", "/command", {"board": board_name, "command": "echo LOCK_OWN_" + tok}, sid=owner, timeout=8)
            assert s == 202
            inst.wait_log_contains("LOCK_OWN_" + tok, 6)
            # /action 不受锁影响：不存在的 id 返回 404 而不是 423
            s, _, eb2, _ = inst.req("POST", "/action", {"board": board_name, "id": "no_such_action"}, sid=other, timeout=8)
            assert s == 404, (s, eb2)
            # 解锁后 other 放行
            s, _, ub, _ = inst.req("POST", "/unlock", {"board": board_name}, sid=owner, timeout=8)
            assert s == 200 and ub.get("held") is False, (s, ub)
            s, _, _, _ = inst.req("POST", "/command", {"board": board_name, "command": "echo LOCK_FREE_" + tok}, sid=other, timeout=8)
            assert s == 202
            inst.wait_log_contains("LOCK_FREE_" + tok, 6)

            # /send_keys：先写半条命令，再按 <enter> 提交
            key_tok = "KEY_" + tok
            inst.write(text=f"echo {key_tok}", sid="OK-L03")
            time.sleep(0.25)
            s, _, sk, _ = inst.req("POST", "/send_keys", {"board": board_name, "keys": "<enter>", "once": True, "interval": 0}, sid="OK-L03", timeout=8)
            assert s == 200 and sk["token_count"] == 1 and sk["sent_count"] == 1, sk
            inst.wait_log_contains(key_tok, 6, "send_keys 提交命令行")

            # /wait state 即时命中 & 超时
            s, _, w, _ = inst.req("POST", "/wait", {"board": board_name, "mode": "state", "target": "shell", "timeout_ms": 1000}, sid="OK-L03", timeout=8)
            assert s == 200 and w["matched"] is True and w["timed_out"] is False and w["elapsed_ms"] == 0 and w["state"] == "shell", w
            s, _, w, _ = inst.req("POST", "/wait", {"board": board_name, "mode": "state", "target": "login", "timeout_ms": 250}, sid="OK-L03", timeout=8)
            assert s == 200 and w["matched"] is False and w["timed_out"] is True, w

            # /wait text：后台启动后由实板输出触发
            wtok = "WAIT_" + tok
            th, box = spawn(lambda: inst.req("POST", "/wait", {"board": board_name, "mode": "text", "pattern": wtok, "timeout_ms": 5000}, sid="OK-L03", timeout=10))
            time.sleep(0.2)
            inst.req("POST", "/command", {"board": board_name, "command": f"echo {wtok}"}, sid="OK-L03", timeout=8)
            s, _, w, _ = join(box, th, 12)
            assert s == 200 and w["matched"] is True and w["timed_out"] is False and w["matched_text"] == wtok, w
            assert w["cursor"] == w["match_end"] == w["match_abs"] + len(wtok), w

            # /wait idle：先有两段输出，静默后命中
            th, box = spawn(lambda: inst.req("POST", "/wait", {"board": board_name, "mode": "idle", "idle_ms": 250, "min_bytes": 1, "timeout_ms": 5000}, sid="OK-L03", timeout=10))
            time.sleep(0.15)
            inst.req("POST", "/command", {"board": board_name, "command": "echo IDLE_A_" + tok}, sid="OK-L03", timeout=8)
            time.sleep(0.12)
            inst.req("POST", "/command", {"board": board_name, "command": "echo IDLE_B_" + tok}, sid="OK-L03", timeout=8)
            s, _, w, _ = join(box, th, 12)
            assert s == 200 and w["matched"] is True and w["timed_out"] is False and w["bytes"] >= 1, w
            assert w["elapsed_ms"] >= 300, w

            # /expect：等待实板 echo 回显后发送真实命令
            ptok = "EXP_" + tok
            atok = "AFTER_" + tok
            th, box = spawn(lambda: inst.req("POST", "/expect", {"board": board_name, "timeout_ms": 8000, "steps": [
                {"wait": {"mode": "text", "pattern": ptok, "timeout_ms": 4000}, "send": {"text": f"echo {atok}\n"}, "delay_ms": 0}
            ]}, sid="OK-L03", timeout=12))
            time.sleep(0.2)
            inst.req("POST", "/command", {"board": board_name, "command": f"echo {ptok}"}, sid="OK-L03", timeout=8)
            s, _, ex, _ = join(box, th, 14)
            assert s == 200 and ex["ok"] is True and ex["timed_out"] is False and ex["completed_steps"] == 1, ex
            assert ex["total_steps"] == 1 and ex["failed_step"] is None, ex
            inst.wait_log_contains(atok, 6, "expect 发送的命令执行结果")
            assert inst.probe()["state"] == "shell", "expect 后 shell 状态异常"

            # /resize：串口固定 80x24，不发送控制字节
            st0 = inst.status()
            l0 = log_hdr(inst)[1]
            s, _, rz, _ = inst.req("POST", "/resize", {"board": board_name, "cols": 100, "rows": 40}, sid="OK-L03", timeout=8)
            assert s == 200 and rz.get("width") == 80 and rz.get("height") == 24, (s, rz)
            time.sleep(0.2)
            assert inst.status()["width"] == 80 and inst.status()["height"] == 24, inst.status()
            assert log_hdr(inst)[1] == l0, "串口 /resize 不应向板端发送字节"
            # 保护：并发 /agent/exec 取 exec_mutex（串行不交错）
            out = []
            errs = []

            def one(i):
                try:
                    b = inst.exec(f"echo PAR_{tok}_{i}", timeout=12, sid="OK-L03")
                    out.append((i, b["output"].strip(), b["timed_out"]))
                except Exception as e:  # noqa: BLE001
                    errs.append(repr(e))

            ts = [threading.Thread(target=one, args=(i,)) for i in range(2)]
            [t.start() for t in ts]
            [t.join(20) for t in ts]
            assert not errs and len(out) == 2 and all(not to and o == f"PAR_{tok}_{i}" for i, o, to in out), (out, errs)
            assert inst.probe()["state"] == "shell", "并发 exec 后状态异常"

        runner.check("OK-L03", "实板 Agent 锁 423/放行、send_keys <enter>、wait text/idle/state、expect 实板应答、resize 1 字节不发、并发 exec 串行", l03_agent_control)

        # ---------------- L04 日志落盘、marker/agent log、日志清理、重连 ----------------
        def l04_logs_marks_reconnect():
            ensure_shell(inst)
            tok = secrets.token_hex(3)
            st = inst.status()
            disk = st["log_disk_path"]
            # disk 日志增长
            rc, out0, _ = r.run(f"wc -c < '{disk}'")
            size0 = int(out0.strip() or 0)
            mtok = "DISK_" + tok
            inst.exec(f"echo {mtok}", timeout=10, sid="OK-L04")
            _wait(lambda: int(r.run(f"wc -c < '{disk}'")[1].strip() or 0) > size0, 4, "磁盘日志增长")
            rc, outg, _ = r.run(f"grep -ac '{mtok}' '{disk}' || true")
            assert int(outg.strip() or 0) >= 1, f"磁盘日志未包含 {mtok}"
            # /agent/mark 与 /agent/log
            s, _, mk, _ = inst.req("POST", "/agent/mark", {"board": board_name}, sid="OK-L04", timeout=8)
            assert s == 200 and mk.get("ok") is True and isinstance(mk.get("mark"), int), mk
            mark_tok = "MARK_" + tok
            inst.exec(f"echo {mark_tok}", timeout=10, sid="OK-L04")
            s, h, _, raw = inst.req("GET", f"/agent/log?board={board_name}", sid="OK-L04", timeout=8)
            assert s == 400, s
            s, h, _, raw = inst.req("GET", f"/agent/log?board={board_name}&all=1", sid="OK-L04", timeout=8)
            assert s == 200 and mark_tok.encode() in raw, (s, raw[-200:])
            assert _hget(h, "X-Log-Mark") == str(mk["mark"]), h
            # /log/clear：视图清空，epoch+1，新输出仍可见
            e0, t0 = log_hdr(inst)
            s, _, _, _ = inst.req("POST", "/log/clear", {"board": board_name}, sid="OK-L04", timeout=8)
            assert s == 200
            e1, t1 = log_hdr(inst)
            assert e1 == e0 + 1 and t1 >= t0, (e0, t0, e1, t1)
            s, _, _, raw = inst.req("GET", f"/log?board={board_name}&full=0&chars=500", sid="OK-L04", timeout=8)
            assert s == 200 and len(raw) <= 500, len(raw)
            ctok = "CLEAR_" + tok
            inst.exec(f"echo {ctok}", timeout=10, sid="OK-L04")
            # 清除后 view_abs 之前的不可见，但 /log 默认应能看到新输出
            _wait(lambda: ctok.encode() in inst.log_raw(full=False, chars=4000)[1], 5, "clean 后新输出可见")
            # /reconnect 串口：重开设备后 shell 仍可执行
            s, _, rcbody, raw = inst.req("POST", "/reconnect", {"board": board_name}, sid="OK-L04", timeout=10)
            assert s in (200, 202), (s, raw[:200])
            wait_connected(inst, 10)
            _wait(lambda: inst.probe().get("state") in ("shell", "login", "unknown"), 8, "reconnect 后 probe")
            ensure_shell(inst)
            r_tok = "RECON_" + tok
            b = inst.exec(f"echo {r_tok}", timeout=12, sid="OK-L04")
            assert b["timed_out"] is False and b["output"].strip() == r_tok, b
            assert inst.probe()["state"] == "shell", inst.probe()
            st_r = inst.stats()
            assert st_r["reconnects"] >= 1 and st_r["connected"] is True, st_r

        runner.check("OK-L04", "磁盘日志增长、/agent/mark /agent/log、/log/clear epoch+1 新输出、/reconnect 后 shell/命令恢复", l04_logs_marks_reconnect)

        # ---------------- L05 实板文件传输：raw / XMODEM / 无 rz 的 ZMODEM 恢复 / base64 ----------------
        def l05_files():
            ensure_shell(inst)
            tok = secrets.token_hex(3)
            # 1) base64 内联命令（<=2KiB）
            data_b64 = os.urandom(1024)
            b64 = base64.b64encode(data_b64).decode()
            # 拆成 3 段，验证长命令/串口吞吐，不触发单行过长
            # 直接一条完整 base64 命令（1368 字符），并 md5sum 校验
            cmd = f"echo '{b64}' | base64 -d > /tmp/ok_b64.bin; md5sum /tmp/ok_b64.bin"
            b = inst.exec(cmd, timeout=20, sid="OK-L05")
            assert b["timed_out"] is False and hashlib.md5(data_b64).hexdigest() in b["output"], b
            # 2) raw：stty raw -echo + head -c，板端精确收 N 字节，末尾附带命令验证
            data_raw = os.urandom(4096)
            raw_token = "RAWOK_" + tok
            raw_md5 = hashlib.md5(data_raw).hexdigest()
            s, _, _, _ = inst.req("POST", "/command", {
                "board": board_name,
                "command": f"stty raw -echo; head -c {len(data_raw)} > /tmp/ok_raw.bin; stty sane",
            }, sid="OK-L05", timeout=8)
            assert s == 202
            time.sleep(0.45)
            payload = data_raw + b"\necho " + raw_token.encode() + b"\n"
            s, _, sf, raw = inst.req("POST", "/send_file", {
                "board": board_name, "protocol": "raw",
                "base64": base64.b64encode(payload).decode(), "filename": "ok_raw.bin",
            }, sid="OK-L05", timeout=20)
            assert s == 200 and sf.get("ok") is True and sf.get("protocol") == "raw", (s, sf, raw[:200])
            inst.wait_log_contains(raw_token, 8, "raw 传输完成命令回显")
            b = inst.exec(f"md5sum /tmp/ok_raw.bin; wc -c /tmp/ok_raw.bin", timeout=10, sid="OK-L05")
            assert raw_md5 in b["output"] and str(len(data_raw)) in b["output"], b
            # 3) XMODEM：板端 BusyBox rx FILE（实测板端只有 rx，无 rz/sz）
            data_x = os.urandom(4096)
            x_md5 = hashlib.md5(data_x).hexdigest()
            s, _, cb, raw = inst.req("POST", "/command", {
                "board": board_name, "command": f"cd /tmp; rm -f ok_x.bin; rx ok_x.bin; echo RX_DONE_{tok}",
            }, sid="OK-L05", timeout=8)
            assert s == 202, (s, raw[:200])
            time.sleep(0.55)
            s, _, sx, raw = inst.req("POST", "/send_file", {
                "board": board_name, "protocol": "xmodem",
                "base64": base64.b64encode(data_x).decode(), "filename": "ok_x.bin", "timeout_ms": 30000,
            }, sid="OK-L05", timeout=45)
            assert s == 200 and sx.get("ok") is True and sx.get("bytes") == len(data_x), (s, sx, raw[:500])
            inst.wait_log_contains(f"RX_DONE_{tok}", 10, "rx 接收完成并回到 shell")
            _wait(lambda: inst.probe().get("state") == "shell", 6, "rx 后 shell 提示符")
            b = inst.exec("md5sum /tmp/ok_x.bin; wc -c /tmp/ok_x.bin", timeout=10, sid="OK-L05")
            assert x_md5 in b["output"] and str(len(data_x)) in b["output"], b
            # 4) ZMODEM：板端无 rz（仅 rx），验证无接收端时可控超时不挂死、Ctrl+C 后恢复 shell
            s, _, sz, raw = inst.req("POST", "/send_file", {
                "board": board_name, "protocol": "zmodem",
                "base64": base64.b64encode(b"no-rz-on-board").decode(),
                "filename": "ok_z.bin", "timeout_ms": 2500,
            }, sid="OK-L05", timeout=10)
            assert s in (408, 504), (s, sz, raw[:200])
            # 清理可能落到 shell 的协议头，回到干净 shell
            inst.write(data=b"\x03\r", sid="OK-L05")
            time.sleep(0.3)
            inst.write(text="stty sane\r", sid="OK-L05")
            time.sleep(0.35)
            ensure_shell(inst)
            rec = "ZREC_" + tok
            b = inst.exec(f"echo {rec}; rm -f /tmp/ok_b64.bin /tmp/ok_raw.bin /tmp/ok_x.bin", timeout=12, sid="OK-L05")
            assert b["timed_out"] is False and rec in b["output"], b
            assert inst.probe()["state"] == "shell", inst.probe()

        runner.check("OK-L05", "实板 base64 文件、raw 4KiB、XMODEM/BusyBox rx 4KiB MD5、ZMODEM 无 rz 可控超时并恢复", l05_files)

        # ---------------- L06 继电器真实重启按钮 / 断电重启 / 重新登录 ----------------
        def l06_relay_reboot():
            ensure_shell(inst)
            # 先确认 uptime 与按钮配置
            uptime_before = float(inst.exec("cat /proc/uptime", timeout=10, sid="OK-L06")["output"].split()[0])
            s, _, acts, _ = inst.req("GET", f"/actions?board={board_name}", sid="OK-L06", timeout=8)
            assert s == 200, acts
            reboot_buttons = [b for b in acts.get("buttons", []) if b.get("id") == "reboot"]
            assert reboot_buttons and reboot_buttons[0].get("backend") == "relay", acts
            # 清空日志视图，触发真实继电器脉冲（A0 01 01 A2 -> 1s -> A0 01 00 A1）
            s, _, _, _ = inst.req("POST", "/log/clear", {"board": board_name}, sid="OK-L06", timeout=8)
            assert s == 200
            s, _, ab, raw = inst.req("POST", "/action", {"board": board_name, "id": "reboot"}, sid="OK-L06", timeout=20)
            assert s == 200 and isinstance(ab, dict) and ab.get("ok") is True, (s, ab, raw[:300])
            rs = ab.get("results") or []
            assert len(rs) == 1 and rs[0].get("cmd") == "relay" and rs[0].get("ok") is True, ab
            # 等待板端重新出登录提示（最多 75s），期间串口应持续 connected
            def got_login():
                t = inst.log_text(chars=400000)
                return t if re.search(r"login:\s*$", _tail_text(t, 600)) else None
            _wait(got_login, 75, "继电器重启后板端 login: 提示", interval=0.3)
            time.sleep(0.3)
            assert inst.status()["serial_connected"] is True, inst.status()
            ensure_shell(inst, timeout=15)
            uptime_after = float(inst.exec("cat /proc/uptime", timeout=10, sid="OK-L06")["output"].split()[0])
            assert uptime_after < uptime_before, f"板端未真正重启: before={uptime_before} after={uptime_after}"
            assert uptime_after < 180, f"重启后 uptime 偏大: {uptime_after}"
            tok = "BOOT_" + secrets.token_hex(3)
            b = inst.exec(f"echo {tok}; hostname", timeout=12, sid="OK-L06")
            assert tok in b["output"] and "ok3568" in b["output"] and b["timed_out"] is False, b
            # 启动日志里应有内核/登录痕迹
            logtxt = inst.log_text(chars=400000)
            assert ("Linux version" in logtxt or "openeuler" in logtxt) and "ok3568" in logtxt, "重启日志缺少板端启动痕迹"

        runner.check("OK-L06", "真实继电器 reboot 按钮脉冲重启 OK3568、串口不掉、重新登录 root 并执行命令、uptime 复位", l06_relay_reboot)

        # ---------------- L07 实板串口压力：50 轮 agent exec + 健康检查 ----------------
        def l07_real_serial_load():
            ensure_shell(inst)
            tok = secrets.token_hex(3)
            n = 50
            ok = 0
            t0 = time.time()
            for i in range(n):
                b = inst.exec(f"echo LOAD_{tok}_{i}", timeout=12, sid="OK-L07")
                assert b["timed_out"] is False, (i, b)
                assert b["output"].strip() == f"LOAD_{tok}_{i}", (i, b["output"][:200])
                ok += 1
                if i % 10 == 0:
                    h = inst.health()
                    assert h["ok"] is True and h["http_port"] == TEST_PORT, h
            el = time.time() - t0
            st = inst.stats()
            assert st["connected"] is True and st["tx_queue_bytes"] == 0, st
            assert st["reconnects"] >= 0 and isinstance(st["rx_bytes"], int), st
            # 清理板端 /tmp
            b = inst.exec("rm -f /tmp/ok_b64.bin /tmp/ok_raw.bin /tmp/ok_x.bin; echo CLEAN_DONE", timeout=10, sid="OK-L07")
            assert b["timed_out"] is False and "CLEAN_DONE" in b["output"], b
            print(f"  实板压力: {ok}/{n} 轮成功，用时 {el:.2f}s，rx={st['rx_bytes']} tx={st['tx_bytes']} queue={st['tx_queue_bytes']}")
            ctx["load_rate"] = ok / max(el, 0.001)

        runner.check("OK-L07", "实板串口 50 轮 /agent/exec 压力无丢字/超时/队列堆积，期间 /health 正常，清理板端临时文件", l07_real_serial_load)

        # ---------------- L08 收尾：板端退出登录、停 v5、恢复旧正式版串口 ----------------
        def l08_cleanup_restore():
            ensure_shell(inst)
            inst.write(text="exit\r", sid="OK-L08")
            # openEuler 的 serial getty 退出后约 6~8s 才重新打印 issue/login，留足 20s
            _wait(lambda: re.search(r"login:\s*$", _tail_text(inst.log_text(chars=16000), 1000)), 20, "板端退出到 login:")
            assert inst.probe()["state"] == "login", inst.probe()
            # 停 v5 测试实例
            inst.stop()
            time.sleep(0.4)
            rc, out, _ = r.run("pgrep -af '[s]sh_bridge_manager --work-dir /root/ssh-bridge-v5_work/run-ok3568-test/wd' || true")
            assert out.strip() == "", f"v5 测试实例未退净: {out!r}"
            # 恢复旧正式版串口占用
            old.restore_serial()
            s, _, oh, _ = old.req("GET", "/health")
            assert s == 200 and oh["version"] == old.orig_health["version"], oh
            rc2, out2, _ = r.run(
                "md5sum /etc/ssh-bridge/ssh_bridge_config.json; "
                "pgrep -f '^/usr/bin/ssh_bridge_manager -c /etc/ssh-bridge/ssh_bridge_config.json$' || true"
            )
            lines = out2.strip().splitlines()
            assert lines[0].split()[0] == ctx["old_hash"], "收尾时旧正式版配置被改"
            if ctx["old_pid"]:
                assert lines[1].strip() == ctx["old_pid"], "收尾时旧正式版 PID 改变"
            ctx["restored"] = True

        runner.check("OK-L08", "退出板端登录、停止 v5 测试实例、恢复旧正式版 /serial/open、配置/PID 未变", l08_cleanup_restore)

    finally:
        try:
            if inst is not None:
                inst.stop()
        except Exception:
            pass
        try:
            if old is not None:
                old.restore_serial()
        except Exception as e:  # noqa: BLE001
            print(f"WARN: 恢复旧正式版串口失败: {e}")
        r.close()

    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())