"""S-2 Windows 本机验证（M1 通道核心与串口基础）。

不向用户开发板（COM7 kede-hi3095 / COM35 zk-hi3095）发送任何字节，也不打开它们；
只验证枚举形状、不可用端口（COM250~COM252）的 503/重试/状态语义、队列/校验/配置热应用。
运行：py -3 tests/test_s2_windows.py
"""
from __future__ import annotations

import json
import os
import re
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, Manager, free_port, http_json, tcsession  # noqa: E402

TIME_RE = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$")


def main() -> int:
    runner = CaseRunner("S-2 Windows 本机（M1 通道核心与串口基础）")
    port = free_port()
    with Manager(port=port, host="127.0.0.1") as m:
        m.start()

        def req(method, path, body=None, tc="S2-W", timeout=15):
            return http_json(method, m.base_url + path, body=body,
                             headers={"X-Agent-Session": tcsession(tc)}, timeout=timeout)

        def status(name, tc="S2-W-ST") -> dict:
            s, _, b, _ = req("GET", f"/status?board={name}", tc=tc)
            assert s == 200 and isinstance(b, dict), f"status {name}: {s} {b}"
            return b

        def stats(name, tc="S2-W-SS") -> dict:
            s, _, b, _ = req("GET", f"/channel/stats?board={name}", tc=tc)
            assert s == 200 and isinstance(b, dict), f"stats {name}: {s} {b}"
            return b

        def disk() -> dict:
            with open(os.path.join(m.work_dir, "config.json"), "r", encoding="utf-8") as f:
                return json.load(f)

        def wait_until(cond, timeout=5.0, what="condition"):
            end = time.time() + timeout
            while time.time() < end:
                if cond():
                    return
                time.sleep(0.05)
            raise AssertionError(f"等待超时: {what}")

        def boards(off_over=None, bad_over=None, q_over=None, include=("SER_BAD", "SER_OFF", "SER_Q")) -> dict:
            out = {}
            if "SER_BAD" in include:
                b = {"serial_device": "COM250", "auto_open": True}
                b.update(bad_over or {})
                out["SER_BAD"] = b
            if "SER_OFF" in include:
                o = {"serial_device": "COM251", "auto_open": False}
                o.update(off_over or {})
                out["SER_OFF"] = o
            if "SER_Q" in include:
                q = {"serial_device": "COM252", "auto_open": False}
                q.update(q_over or {})
                out["SER_Q"] = q
            return out

        def set_full(tc="S2-W-CFG", **kw) -> dict:
            s, _, b, _ = req("POST", "/config/full", {"boards": boards(**kw)}, tc=tc)
            assert s == 200 and isinstance(b, dict) and b.get("ok") is True, f"config/full: {s} {b}"
            return b

        # ---------- W01 初始化 ----------
        def w01_setup():
            set_full(tc="S2-W01")
            wait_until(lambda: stats("SER_BAD", "S2-W01")["connect_failures"] >= 1, 5, "SER_BAD 首次失败计数")
            st = status("SER_BAD", "S2-W01")
            assert st["running"] is True and st["connected"] is False and st["want_open"] is True, st
            assert st["device"] == "COM250" and st["baudrate"] == 115200, st
            assert isinstance(st["last_serial_error"], str) and st["last_serial_error"] != "", st
            st_off = status("SER_OFF", "S2-W01")
            assert st_off["running"] is True and st_off["connected"] is False and st_off["want_open"] is False, st_off
            s, _, h, _ = req("GET", "/health", tc="S2-W01")
            assert s == 200 and h["bridge_count"] == 3, h
            assert disk()["boards"]["SER_BAD"]["serial_device"] == "COM250"

        runner.check("S2-W01", "config/full 建 3 路：COM250 自动打开失败并记 last_serial_error、COM251/252 关闭态", w01_setup)

        # ---------- 枚举 ----------
        def w02_serial_ports():
            s, _, b, _ = req("GET", "/serial/ports", tc="TC-STAT-009")
            assert s == 200 and isinstance(b, list) and len(b) > 0, f"{s} {b}"
            devs = []
            for it in b:
                assert set(it.keys()) == {"device", "path"}, it
                assert re.match(r"^COM\d+$", it["device"]), it
                assert it["path"] == "\\Device\\" + it["device"], it
                devs.append(it["device"])
            assert len(devs) == len(set(devs)), "不应重复"
            # 用户开发板串口（只枚举不打开）：kede-hi3095=COM7、zk-hi3095=COM35
            assert "COM7" in devs and "COM35" in devs, f"未枚举到开发板串口: {devs}"

        runner.check("TC-STAT-009-W", "Windows /serial/ports 裸数组 {device:COMn, path:\\Device\\COMn}，不含重复，含 COM7/COM35", w02_serial_ports)

        # ---------- status/operations/health ----------
        def w03_status_operations():
            s, _, b, _ = req("GET", "/status", tc="TC-STAT-001")
            assert s == 200 and set(b.keys()) >= {"http_port", "bridge_count", "boards", "bridges"}, b
            assert b["http_port"] == port and b["bridge_count"] == 3, b
            assert b["boards"] == ["SER_BAD", "SER_OFF", "SER_Q"], b["boards"]
            assert isinstance(b["bridges"], list) and len(b["bridges"]) == 3
            assert [x["name"] for x in b["bridges"]] == b["boards"]
            need = {"name", "type", "channel_type", "running", "connected", "serial_connected", "want_open",
                    "device", "baudrate", "databits", "parity", "stopbits", "flowcontrol", "timestamp",
                    "log_enabled", "log_disk_active", "log_disk_path", "log_disk_dropped", "log_bytes",
                    "pending_commands", "encoding", "view_abs", "epoch", "width", "height",
                    "last_serial_error", "agent_lock"}
            st = status("SER_OFF", "TC-STAT-001")
            assert set(st.keys()) == need, f"字段差异: {set(st.keys()) ^ need}"
            assert st["type"] == "serial" and st["channel_type"] == "board" and st["epoch"] == 0
            assert (st["width"], st["height"]) == (80, 24) and st["agent_lock"] is None
            for path, code, key in (("/status?board=NOPE", 404, "channel not found"),
                                    ("/status?link=X", 404, "channel not found"),
                                    ("/status?board=SER_OFF&link=X", 400, "board or link required")):
                s, _, b, _ = req("GET", path, tc="TC-STAT-001")
                assert s == code and key in json.dumps(b), f"{path}: {s} {b}"
            s, _, ops, _ = req("GET", "/operations", tc="TC-STAT-002")
            names = [o["name"] for o in ops["operations"]]
            assert len(names) == 74, names
            for need_op in ("serial_ports", "serial_open", "serial_close", "serial_break", "serial_configure",
                            "serial_lines", "channel_configure", "reconnect", "write", "command",
                            "command_block", "channel_stats"):
                assert need_op in names
            s, _, hp, _ = req("GET", "/api/help", tc="TC-STAT-002")
            assert s == 200 and hp["operations"] == ops["operations"] and len(hp["examples"]) == 74
            base = hp["base_url"]
            assert base.startswith("http://") and base.endswith(f":{port}"), base
            assert all(ex["curl"].startswith("curl ") and base in ex["curl"] for ex in hp["examples"]), hp["examples"][0]

        runner.check("TC-STAT-001/002-W", "/status 无参总览与单通道字段、寻址错误；/operations 74 条与 /api/help 同源", w03_status_operations)

        # ---------- /write 校验 ----------
        def w04_write_validation():
            bad = [
                ({"board": "SER_OFF"}, 400, "data, hex or base64 required"),
                ({"board": "SER_OFF", "data": ""}, 400, "data, hex or base64 required"),
                ({"board": "SER_OFF", "data": 123}, 400, "invalid data"),
                ({"board": "SER_OFF", "hex": "0x41"}, 400, "invalid hex"),
                ({"board": "SER_OFF", "hex": "414"}, 400, "invalid hex"),
                ({"board": "SER_OFF", "hex": ""}, 400, "invalid hex"),
                ({"board": "SER_OFF", "hex": 1234}, 400, "invalid hex"),
                ({"board": "SER_OFF", "base64": "!!!"}, 400, "invalid base64"),
                ({"board": "SER_OFF", "data": "X", "base64": "===="}, 400, "invalid base64"),
                ({"board": "SER_OFF", "data": "X", "hex": "0x41"}, 400, "invalid hex"),
                ({"board": "NOPE", "data": "x"}, 404, "channel not found"),
                ({"link": "SSH_A", "data": "x"}, 404, "channel not found"),
                ({"board": "SER_OFF", "link": "X", "data": "x"}, 400, "board or link required"),
                ({}, 400, "board or link required"),
            ]
            for body, code, key in bad:
                s, _, b, _ = req("POST", "/write", body, tc="TC-LOG-002")
                assert s == code and key in json.dumps(b), f"{body}: {s} {b}"
            st = stats("SER_OFF", "TC-LOG-002")
            assert st["tx_queue_bytes"] == 0, "非法 /write 不应入队"
            for body in ({"board": "SER_OFF", "data": " "},
                         {"board": "SER_OFF", "hex": "00 0d 0a"},
                         {"board": "SER_OFF", "base64": "QQ=="},
                         {"board": "SER_OFF", "data": "IGN", "hex": "41 54"}):
                s, _, b, _ = req("POST", "/write", body, tc="TC-LOG-002")
                assert s == 202 and b == {"queued": True}, f"{body}: {s} {b}"
            st = stats("SER_OFF", "TC-LOG-002")
            assert st["tx_queue_bytes"] == 1 + 3 + 1 + 2, f"入队字节={st['tx_queue_bytes']}"

        runner.check("TC-LOG-002-W", "/write 校验矩阵（400/404，零入队）、202 queued:true 与入队字节计数", w04_write_validation)

        # ---------- 队列满 ----------
        def w05_queue_full():
            big = "a" * 65536
            s, _, b, _ = req("POST", "/write", {"board": "SER_Q", "data": big}, tc="TC-LOG-019", timeout=20)
            assert s == 202 and b == {"queued": True}, f"{s} {b}"
            s, _, b, _ = req("POST", "/write", {"board": "SER_Q", "data": "b"}, tc="TC-LOG-019")
            assert s == 503 and "send queue full" in json.dumps(b), f"{s} {b}"
            st = stats("SER_Q", "TC-LOG-019")
            assert st["tx_queue_bytes"] == 65536 and st["tx_queue_high_water"] == 65536, (st["tx_queue_bytes"], st["tx_queue_high_water"])
            s, _, b, _ = req("POST", "/command", {"board": "SER_Q", "command": "x"}, tc="TC-LOG-019")
            assert s == 503 and "send queue full" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = req("POST", "/command_block", {"board": "SER_Q", "command": "x", "timeout": 0}, tc="TC-LOG-019")
            assert s == 503 and "send queue full" in json.dumps(b), f"{s} {b}"
            sts = status("SER_Q", "TC-LOG-019")
            assert sts["pending_commands"] == 0 and sts["log_bytes"] == 0 and sts["connected"] is False

        runner.check("TC-LOG-019-W", "Windows 队列满 64KiB：/write、/command、/command_block 均 503 send queue full，计数正确", w05_queue_full)

        # ---------- /command ----------
        def w06_command():
            for body, key in (({"board": "SER_OFF"}, "command is required"),
                              ({"board": "SER_OFF", "command": ""}, "command is required"),
                              ({"board": "SER_OFF", "command": 123}, "command is required"),
                              ({"board": "SER_OFF", "command": "x", "raw": "yes"}, "invalid raw"),
                              ({"link": "SSH_A", "command": "x"}, "channel not found")):
                s, _, b, _ = req("POST", "/command", body, tc="TC-LOG-004")
                assert s in (400, 404) and key in json.dumps(b), f"{body}: {s} {b}"
            s, _, b, _ = req("POST", "/command", {"board": "SER_OFF", "command": "echo HI"}, tc="TC-LOG-004")
            assert s == 202 and b == {"queued": True, "board": "SER_OFF", "command": "echo HI", "pending_commands": 1}, f"{s} {b}"
            s, _, b, _ = req("POST", "/command", {"board": "SER_OFF", "command": "\\x03", "raw": True}, tc="TC-LOG-005")
            assert s == 202 and b["pending_commands"] == 2, f"{s} {b}"
            assert status("SER_OFF", "TC-LOG-004")["pending_commands"] == 2
            st = stats("SER_OFF", "TC-LOG-004")
            # 之前 w04 入队 7 字节 + echo HI\n(8) + 0x03(1) = 16
            assert st["tx_queue_bytes"] == 16, st["tx_queue_bytes"]

        runner.check("TC-LOG-004/005-W", "/command 校验 400、202 响应结构、pending_commands 递增、raw 控制字符 1 字节入队", w06_command)

        # ---------- /command_block ----------
        def w07_command_block():
            for body, code, key in (
                ({"board": "SER_OFF"}, 400, "command is required"),
                ({"board": "SER_OFF", "command": "", "timeout": 1}, 400, "command is required"),
                ({"board": "SER_OFF", "command": "x", "timeout": "abc"}, 400, "invalid timeout"),
                ({"board": "SER_OFF", "command": "x", "timeout": "1"}, 400, "invalid timeout"),
                ({"link": "SSH_A", "command": "x"}, 404, "channel not found"),
                ({"board": "NOPE", "command": "x"}, 404, "channel not found"),
            ):
                s, _, b, _ = req("POST", "/command_block", body, tc="TC-LOG-006")
                assert s == code and key in json.dumps(b), f"{body}: {s} {b}"
            t0 = time.time()
            s, _, b, _ = req("POST", "/command_block", {"board": "SER_OFF", "command": "now", "timeout": 0}, tc="TC-LOG-006")
            el = time.time() - t0
            assert s == 200 and b == {"board": "SER_OFF", "command": "now", "timeout": 0, "output": ""} and el < 0.2, f"{s} {b} el={el:.3f}"
            t0 = time.time()
            s, _, b, _ = req("POST", "/command_block", {"board": "SER_OFF", "command": "q", "timeout": 0.2}, tc="TC-LOG-006")
            el = time.time() - t0
            assert s == 200 and b["timeout"] == 0.2 and b["output"] == "" and 0.15 <= el <= 1.0, f"{s} {b} el={el:.3f}"
            assert status("SER_OFF", "TC-LOG-006")["pending_commands"] == 4
            st = stats("SER_OFF", "TC-LOG-006")
            assert st["tx_queue_bytes"] == 16 + 4 + 2, st["tx_queue_bytes"]

        runner.check("TC-LOG-006-W", "/command_block 校验矩阵；timeout=0 立即返回；0.2s 窗口计时；pending/队列字节累计", w07_command_block)

        # ---------- open/close/reconnect ----------
        def w08_open_close_reconnect():
            # 关闭态 reconnect：200 无操作
            s, _, b, _ = req("POST", "/reconnect", {"board": "SER_OFF"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is False and b["want_open"] is False, f"{s} {b}"
            # 打开不存在的 COM251 → 503
            s, _, b, _ = req("POST", "/serial/open", {"board": "SER_OFF"}, tc="TC-STAT-010")
            assert s == 503 and "serial control failed" in json.dumps(b), f"{s} {b}"
            st = status("SER_OFF", "TC-STAT-010")
            assert st["connected"] is False and st["want_open"] is True and st["running"] is True, st
            assert isinstance(st["last_serial_error"], str) and st["last_serial_error"] != "", st
            wait_until(lambda: stats("SER_OFF", "TC-STAT-010")["connect_failures"] >= 1, 3, "connect_failures")
            # want_open 且失败时 reconnect → 503（再次尝试打开失败）
            s, _, b, _ = req("POST", "/reconnect", {"board": "SER_OFF"}, tc="TC-STAT-011")
            assert s == 503 and "serial control failed" in json.dumps(b), f"{s} {b}"
            # close → want_open false, 重试停止
            s, _, b, _ = req("POST", "/serial/close", {"board": "SER_OFF"}, tc="TC-STAT-010")
            assert s == 200 and b["want_open"] is False and b["connected"] is False, b
            s, _, b, _ = req("POST", "/serial/close", {"board": "SER_OFF"}, tc="TC-STAT-010")
            assert s == 200 and b["want_open"] is False, b
            cf1 = stats("SER_OFF", "TC-STAT-011")["connect_failures"]
            time.sleep(0.6)
            assert stats("SER_OFF", "TC-STAT-011")["connect_failures"] <= cf1 + 1, "close 后不应继续重试"
            # 寻址
            for body, code, key in (
                ({"board": "NOPE"}, 404, "channel not found"),
                ({"link": "SSH_A"}, 400, "serial channel required"),
                ({"board": "SER_OFF", "link": "X"}, 400, "board or link required"),
                ({}, 400, "board or link required"),
            ):
                s, _, b, _ = req("POST", "/serial/open", body, tc="TC-STAT-010")
                assert s == code and key in json.dumps(b), f"open {body}: {s} {b}"
                s, _, b, _ = req("POST", "/serial/close", body, tc="TC-STAT-010")
                assert s == code and key in json.dumps(b), f"close {body}: {s} {b}"
            s, _, b, _ = req("POST", "/reconnect", {"board": "NOPE"}, tc="TC-STAT-011")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = req("POST", "/reconnect", {"link": "X"}, tc="TC-STAT-011")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"

        runner.check("TC-STAT-010/011-W", "不存在串口：open 503 置 want_open 并记错、reconnect 503、close 幂等并停止重试；寻址矩阵", w08_open_close_reconnect)

        # ---------- break / lines ----------
        def w09_break_lines():
            for body in ({"board": "SER_OFF"}, {"board": "SER_BAD"}, {"board": "SER_BAD", "ms": 100}):
                s, _, b, _ = req("POST", "/serial/break", body, tc="TC-STAT-012")
                assert s == 503 and "serial control failed" in json.dumps(b), f"break {body}: {s} {b}"
            for body, code, key in (
                ({"link": "SSH_A"}, 400, "serial channel required"),
                ({"board": "NOPE"}, 404, "channel not found"),
                ({"board": "SER_OFF", "link": "X"}, 400, "board or link required"),
            ):
                s, _, b, _ = req("POST", "/serial/break", body, tc="TC-STAT-012")
                assert s == code and key in json.dumps(b), f"break {body}: {s} {b}"
            for body in ({"board": "SER_OFF", "dtr": True}, {"board": "SER_BAD", "rts": False},
                         {"board": "SER_BAD", "dtr": True, "rts": False}):
                s, _, b, _ = req("POST", "/serial/lines", body, tc="TC-STAT-014")
                assert s == 503 and "serial control failed" in json.dumps(b), f"lines {body}: {s} {b}"
            for body, code, key in (
                ({"board": "SER_BAD", "dtr": "hold"}, 400, "invalid dtr"),
                ({"board": "SER_BAD", "rts": 1}, 400, "invalid rts"),
                ({"board": "SER_BAD"}, 400, "dtr or rts required"),
                ({"board": "SER_BAD", "dtr": None, "rts": None}, 400, "dtr or rts required"),
                ({"link": "SSH_A", "dtr": True}, 400, "serial channel required"),
                ({"board": "NOPE", "dtr": True}, 404, "channel not found"),
            ):
                s, _, b, _ = req("POST", "/serial/lines", body, tc="TC-STAT-014")
                assert s == code and key in json.dumps(b), f"lines {body}: {s} {b}"

        runner.check("TC-STAT-012/014-W", "未连接/关闭端口 /serial/break 与 /serial/lines 503 serial control failed；非法参数与寻址矩阵", w09_break_lines)

        # ---------- /serial/configure ----------
        def w10_serial_configure():
            for body in (
                {"board": "SER_OFF", "baudrate": 49}, {"board": "SER_OFF", "baudrate": 10000001},
                {"board": "SER_OFF", "baudrate": "9600"}, {"board": "SER_OFF", "databits": 4},
                {"board": "SER_OFF", "databits": 9}, {"board": "SER_OFF", "databits": "8"},
                {"board": "SER_OFF", "parity": "foo"}, {"board": "SER_OFF", "parity": "NONE"},
                {"board": "SER_OFF", "stopbits": "3"}, {"board": "SER_OFF", "stopbits": 2},
                {"board": "SER_OFF", "stopbits": "1.5", "databits": 8},
                {"board": "SER_OFF", "flowcontrol": "rts"}, {"board": "SER_OFF", "timestamp": "yes"},
                {"board": "SER_OFF", "dtr": 1}, {"board": "SER_OFF", "persist": "yes"},
            ):
                s, _, b, _ = req("POST", "/serial/configure", body, tc="TC-STAT-015")
                assert s == 400, f"{body}: {s} {b}"
            st = status("SER_OFF", "TC-STAT-015")
            assert (st["baudrate"], st["databits"], st["parity"], st["stopbits"], st["flowcontrol"]) == (115200, 8, "none", "1", "none")
            assert st["epoch"] == 0
            # 合法（未连接通道仅更新期望参数）
            s, _, b, _ = req("POST", "/serial/configure",
                             {"board": "SER_OFF", "baudrate": 9600, "databits": 7, "parity": "even",
                              "stopbits": "2", "flowcontrol": "rtscts", "timestamp": True}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 9600 and b["databits"] == 7 and b["parity"] == "even", f"{s} {b}"
            assert b["stopbits"] == "2" and b["flowcontrol"] == "rtscts" and b["timestamp"] is True, b
            assert b["epoch"] == 0 and b["connected"] is False
            # persist:true 8 字段写回
            s, _, b, _ = req("POST", "/serial/configure", {"board": "SER_OFF", "baudrate": 57600, "persist": True}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 57600, f"{s} {b}"
            entry = disk()["boards"]["SER_OFF"]
            for k, v in (("baudrate", 57600), ("databits", 7), ("parity", "even"), ("stopbits", "2"),
                         ("flowcontrol", "rtscts"), ("timestamp", True), ("dtr", True), ("rts", True)):
                assert entry.get(k) == v, f"persist {k}: {entry.get(k)!r} != {v!r}"
            assert status("SER_OFF", "TC-STAT-013")["epoch"] == 0, "persist 不应重建"
            # 恢复
            s, _, b, _ = req("POST", "/serial/configure",
                             {"board": "SER_OFF", "baudrate": 115200, "databits": 8, "parity": "none",
                              "stopbits": "1", "flowcontrol": "none", "timestamp": False, "persist": True}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 115200 and b["databits"] == 8, f"{s} {b}"
            entry = disk()["boards"]["SER_OFF"]
            assert entry["baudrate"] == 115200 and entry["timestamp"] is False, entry
            # 未知字段忽略；奇偶组合 5 位 + 1.5 停止位合法
            s, _, b, _ = req("POST", "/serial/configure", {"board": "SER_OFF", "future_opt": 1}, tc="TC-STAT-015")
            assert s == 200 and b["baudrate"] == 115200, f"{s} {b}"
            s, _, b, _ = req("POST", "/serial/configure", {"board": "SER_OFF", "databits": 5, "stopbits": "1.5"}, tc="TC-STAT-015")
            assert s == 200 and b["databits"] == 5 and b["stopbits"] == "1.5", f"{s} {b}"
            s, _, b, _ = req("POST", "/serial/configure", {"board": "SER_OFF", "databits": 8, "stopbits": "1"}, tc="TC-STAT-015")
            assert s == 200 and b["databits"] == 8 and b["stopbits"] == "1", b
            for body, code, key in (
                ({"link": "X", "baudrate": 9600}, 400, "serial channel required"),
                ({"board": "NOPE", "baudrate": 9600}, 404, "channel not found"),
            ):
                s, _, b, _ = req("POST", "/serial/configure", body, tc="TC-STAT-015")
                assert s == code and key in json.dumps(b), f"{body}: {s} {b}"

        runner.check("TC-STAT-013/015-W", "/serial/configure 非法值 400 状态不变、合法值生效不重建、persist 写回 8 字段、5 位+1.5 停止位合法", w10_serial_configure)

        # ---------- /channel/configure ----------
        def w11_channel_configure():
            s, _, b, _ = req("POST", "/channel/configure",
                             {"board": "SER_OFF", "timestamp": True, "discoverable": False, "encoding": "gbk"}, tc="TC-STAT-018")
            assert s == 200 and b["timestamp"] is True and b["encoding"] == "gbk" and b["epoch"] == 0, f"{s} {b}"
            s, _, b, _ = req("POST", "/channel/configure",
                             {"board": "SER_OFF", "timestamp": False, "encoding": "gbk", "persist": True}, tc="TC-STAT-018")
            assert s == 200, b
            entry = disk()["boards"]["SER_OFF"]
            assert entry.get("timestamp") is False and entry.get("encoding") == "gbk", entry
            assert "discoverable" not in entry, f"discoverable 不应写回: {entry}"
            for body, code, key in (
                ({"board": "SER_OFF", "encoding": "utf16"}, 400, "encoding"),
                ({"board": "SER_OFF", "timestamp": "yes"}, 400, "invalid timestamp"),
                ({"board": "SER_OFF", "discoverable": 1}, 400, "invalid discoverable"),
                ({"board": "NOPE", "timestamp": True}, 404, "channel not found"),
                ({"link": "X", "timestamp": True}, 404, "channel not found"),
                ({"board": "SER_OFF", "link": "X", "timestamp": True}, 400, "board or link required"),
            ):
                s, _, b, _ = req("POST", "/channel/configure", body, tc="TC-STAT-018")
                assert s == code and key in json.dumps(b), f"{body}: {s} {b}"
            s, _, b, _ = req("POST", "/channel/configure", {"board": "SER_OFF", "encoding": "utf-8", "persist": True}, tc="TC-STAT-018")
            assert s == 200 and b["encoding"] == "utf-8", b
            assert disk()["boards"]["SER_OFF"].get("encoding") == "utf-8"
            assert status("SER_OFF", "TC-STAT-018")["epoch"] == 0

        runner.check("TC-STAT-018-W", "/channel/configure 运行期生效不重建；persist 仅写 timestamp/encoding；非法 400/404", w11_channel_configure)

        # ---------- /channel/stats ----------
        def w12_channel_stats():
            need = {"ok", "board", "channel_type", "type", "connected", "connected_since", "rx_bytes", "tx_bytes",
                    "tx_queue_bytes", "tx_queue_high_water", "last_rx_at", "last_tx_at", "reconnects",
                    "connect_failures", "write_errors", "serial", "ssh"}
            ss = stats("SER_BAD", "TC-STAT-006")
            assert need <= set(ss.keys()), f"缺字段: {need - set(ss.keys())}"
            assert ss["ok"] is True and ss["board"] == "SER_BAD" and ss["channel_type"] == "board" and ss["type"] == "serial"
            assert ss["connected"] is False and ss["connected_since"] is None, ss
            assert ss["serial"] == {"modem_lines": None, "errors": None}, f"未连接必须 null: {ss['serial']}"
            assert ss["ssh"] is None
            assert isinstance(ss["connect_failures"], int) and ss["connect_failures"] >= 1, ss["connect_failures"]
            assert ss["reconnects"] == 0 and ss["last_rx_at"] is None and ss["last_tx_at"] is None
            for k in ("rx_bytes", "tx_bytes", "tx_queue_bytes", "tx_queue_high_water", "write_errors"):
                assert isinstance(ss[k], int) and ss[k] >= 0, (k, ss[k])
            # 只读：连续查询不改变任何计数（SER_BAD 后台若正好重试可能 +1，比较时允许 connect_failures 之外字段严格不变）
            base = stats("SER_Q", "TC-STAT-016")
            for _ in range(5):
                x = stats("SER_Q", "TC-STAT-016")
                for k in ("rx_bytes", "tx_bytes", "tx_queue_bytes", "tx_queue_high_water", "reconnects",
                          "connect_failures", "write_errors", "connected", "connected_since", "last_rx_at", "last_tx_at"):
                    assert x[k] == base[k], f"stats 只读失败 {k}: {base[k]} -> {x[k]}"
            for path, code, key in (
                ("/channel/stats?board=NOPE", 404, "channel not found"),
                ("/channel/stats?link=X", 404, "channel not found"),
                ("/channel/stats", 400, "board or link required"),
                ("/channel/stats?board=SER_Q&link=X", 400, "board or link required"),
                ("/channel/stats?board=SER_Q&board=SER_OFF", 400, "board or link required"),
            ):
                s, _, b, _ = req("GET", path, tc="TC-STAT-007")
                assert s == code and key in json.dumps(b), f"{path}: {s} {b}"
            s, _, b, _ = req("POST", "/channel/stats?board=SER_Q", {}, tc="TC-STAT-007")
            assert s == 405, f"POST stats 应 405: {s}"
            # 本机回环 150 次延迟（复用长连接，避免 Windows 每次新建 TCP 的 ~20ms 握手抖动混入服务端耗时）
            import http.client
            from harness import tcsession as _tcs
            conn = http.client.HTTPConnection("127.0.0.1", port, timeout=5)

            def one_stat() -> float:
                t0 = time.perf_counter()
                conn.request("GET", "/channel/stats?board=SER_Q", headers={"X-Agent-Session": _tcs("TC-STAT-017")})
                r = conn.getresponse()
                body = json.loads(r.read().decode("utf-8"))
                el = (time.perf_counter() - t0) * 1000.0
                assert r.status == 200 and body.get("ok") is True
                return el

            for _ in range(10):
                one_stat()
            lat = [one_stat() for _ in range(150)]
            conn.close()
            lat.sort()
            p99 = lat[int(len(lat) * 0.99)]
            print(f"  Windows 本机回环 stats 延迟 n=150 p50={lat[75]:.3f}ms p99={p99:.3f}ms max={lat[-1]:.3f}ms")
            assert p99 < 20.0, f"p99={p99:.3f}ms 应 <20ms"

        runner.check("TC-STAT-006/007/016/017-W", "/channel/stats 字段完整、未连接 modem_lines/errors=null、只读、寻址矩阵、本机回环 p99<20ms", w12_channel_stats)

        # ---------- 配置热应用 / 启用禁用 ----------
        def w13_reload_rebuild_enable():
            # 改连接字段（baudrate）→ 重建 epoch 1
            set_full(off_over={"baudrate": 19200}, tc="TC-STAT-019")
            st = status("SER_OFF", "TC-STAT-019")
            assert st["epoch"] == 1 and st["baudrate"] == 19200 and st["running"] is True, st
            assert st["log_bytes"] == 0 and st["pending_commands"] == 0 and st["connected"] is False, st
            assert st["timestamp"] is False and st["encoding"] == "utf-8", "重建后配置应按新条目缺省"
            # 同值 /reload → 不重建
            s, _, b, _ = req("POST", "/reload", {}, tc="TC-STAT-019")
            assert s == 200 and b["ok"] is True, f"{s} {b}"
            time.sleep(0.1)
            assert status("SER_OFF", "TC-STAT-019")["epoch"] == 1, "/reload 无变化不应重建"
            # enable=false → 停用
            set_full(off_over={"baudrate": 19200, "enable": False}, tc="TC-STAT-019")
            st = status("SER_OFF", "TC-STAT-019")
            assert st["running"] is False and st["connected"] is False and st["want_open"] is False and st["epoch"] == 1, st
            for path, body, key in (
                ("/write", {"board": "SER_OFF", "data": "x"}, "bridge is not running"),
                ("/command", {"board": "SER_OFF", "command": "x"}, "bridge is not running"),
                ("/command_block", {"board": "SER_OFF", "command": "x", "timeout": 0}, "bridge is not running"),
                ("/serial/open", {"board": "SER_OFF"}, "bridge is not running"),
                ("/serial/break", {"board": "SER_OFF"}, "serial control failed"),
                ("/serial/lines", {"board": "SER_OFF", "dtr": True}, "serial control failed"),
            ):
                s, _, b, _ = req("POST", path, body, tc="TC-STAT-019")
                assert s == 503 and key in json.dumps(b), f"禁用后 {path}: {s} {b}"
            # 重新启用 → 原地恢复 running（连接字段未变，不重建）
            set_full(off_over={"baudrate": 19200, "enable": True}, tc="TC-STAT-019")
            st = status("SER_OFF", "TC-STAT-019")
            assert st["running"] is True and st["epoch"] == 1 and st["want_open"] is False, st
            s, _, b, _ = req("POST", "/write", {"board": "SER_OFF", "data": "ok"}, tc="TC-STAT-019")
            assert s == 202, f"{s} {b}"
            # 删除通道 → 404；再次加回 → epoch=历史+1=2
            s, _, b, _ = req("POST", "/config/full", {"boards": boards(include=("SER_BAD", "SER_OFF"))}, tc="TC-STAT-019")
            assert s == 200
            s, _, b, _ = req("GET", "/status?board=SER_Q", tc="TC-STAT-019")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = req("GET", "/status", tc="TC-STAT-019")
            assert b["boards"] == ["SER_BAD", "SER_OFF"] and b["bridge_count"] == 2, b
            set_full(tc="TC-STAT-019")
            s, _, b, _ = req("GET", "/health", tc="TC-STAT-019")
            assert b["bridge_count"] == 3, b
            st = status("SER_Q", "TC-STAT-019")
            assert st["epoch"] == 1 and st["running"] is True and st["connected"] is False, f"删除再建 epoch 应=历史+1: {st}"

        runner.check("TC-STAT-019-W", "Windows 配置热应用：重建 epoch+1、同值 reload 不重建、enable=false 停用 503、重新启用原地恢复、删除再建 epoch=历史+1", w13_reload_rebuild_enable)

    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())

