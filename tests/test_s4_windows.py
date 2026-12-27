"""S-4 Windows 本机验证（锁/探测/等待/事件/按键/expect/exec/boards，不触碰 COM7/COM35）。

运行：py -3 tests\\test_s4_windows.py
"""
from __future__ import annotations

import json
import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, Manager, free_port, http_json, tcsession  # noqa: E402


def spawn(fn):
    box = {}

    def run():
        try:
            box["res"] = fn()
        except Exception as e:  # noqa: BLE001
            box["err"] = e

    t = threading.Thread(target=run, daemon=True)
    t.start()
    return box


def join(box, timeout=8.0):
    end = time.time() + timeout
    while time.time() < end and "res" not in box and "err" not in box:
        time.sleep(0.03)
    if "err" in box:
        raise box["err"]
    if "res" not in box:
        raise AssertionError("后台请求超时")
    return box["res"]


def main() -> int:
    runner = CaseRunner("S-4 Windows 本机（M3 锁/探测/等待/事件/序列）")
    port = free_port()
    with Manager(port=port, host="127.0.0.1") as m:
        m.start()

        def req(method, path, body=None, tc="S4-W", timeout=15, sid=None, headers=None):
            h = {"X-Agent-Session": sid or tcsession(tc)}
            if headers:
                h.update(headers)
            return http_json(method, m.base_url + path, body=body, headers=h, timeout=timeout)

        def req_h(method, path, body=None, headers=None, timeout=15):
            return http_json(method, m.base_url + path, body=body, headers=headers or {}, timeout=timeout)

        s, _, b, _ = req("POST", "/config/full", {"boards": {
            "SER_A": {"serial_device": "COM251", "auto_open": False},
            "SER_B": {"serial_device": "COM252", "auto_open": False},
        }}, tc="S4-W-CFG")
        assert s == 200 and b.get("ok") is True, (s, b)

        def log_total(name="SER_A"):
            s, h, _, _ = req("GET", f"/log?board={name}&lines=1")
            assert s == 200
            return int(h.get("X-Log-Total") or 0)

        # ---------- W01 operations / lock 基础 ----------
        def w01_lock():
            s, _, ops, _ = req("GET", "/operations")
            arr = ops["operations"]
            names = [o["name"] for o in arr]
            assert s == 200 and len(arr) == 79, (len(arr), names)
            need = ["lock", "unlock", "agent_probe", "agent_state", "agent_exec", "send_keys", "wait", "expect", "events", "boards"]
            assert all(n in names for n in need), [n for n in need if n not in names]
            s, _, hp, _ = req("GET", "/api/help")
            assert s == 200 and hp["operations"] == arr and len(hp["examples"]) == 79
            s, _, st, _ = req("GET", "/status?board=SER_A")
            assert s == 200 and st.get("agent_lock") is None, st.get("agent_lock")
            s, _, b, _ = req("POST", "/lock", {"board": "SER_A", "ttl_ms": 4000}, sid="win-owner-1", headers={"X-Agent-Host": "winhost"})
            assert s == 200 and b["held"] is True and b["session_id"] == "win-owner-1" and b["agent_host"] == "winhost" and b["ttl_ms"] == 4000, (s, b)
            s, _, st, _ = req("GET", "/status?board=SER_A")
            assert st["agent_lock"]["session_id"] == "win-owner-1" and st["agent_lock"]["held"] is True, st["agent_lock"]
            s, _, b2, _ = req("POST", "/lock", {"board": "SER_A", "ttl_ms": 5000}, sid="win-owner-1")
            assert s == 200 and b2["agent_host"] == "winhost" and b2["ttl_ms"] == 5000, b2
            for path, body in (
                ("/command", {"board": "SER_A", "command": "ls"}),
                ("/command_block", {"board": "SER_A", "command": "ls", "timeout": 0}),
                ("/write", {"board": "SER_A", "data": "x"}),
                ("/log/clear", {"board": "SER_A"}),
                ("/serial/open", {"board": "SER_A"}),
                ("/serial/configure", {"board": "SER_A", "baudrate": 115200}),
                ("/channel/configure", {"board": "SER_A", "timestamp": True}),
                ("/reconnect", {"board": "SER_A"}),
                ("/send_keys", {"board": "SER_A", "keys": "<enter>", "once": True}),
                ("/expect", {"board": "SER_A", "steps": [{"wait": {"mode": "state", "target": "disconnected"}}]}),
                ("/agent/exec", {"board": "SER_A", "command": "x", "timeout": 1}),
            ):
                s, _, eb, _ = req("POST", path, body, sid="win-other")
                assert s == 423 and eb.get("error") == "agent_lock" and eb.get("session_id") == "win-owner-1" and eb.get("expires_in_ms", 0) > 0, (path, s, eb)
            # 无 SID /write 豁免；同 SID /command 放行
            s, _, b, _ = req_h("POST", "/write", {"board": "SER_A", "data": "h"})
            assert s == 202 and b.get("queued") is True, (s, b)
            s, _, b, _ = req("POST", "/command", {"board": "SER_A", "command": "ls"}, sid="win-owner-1")
            assert s == 202 and b.get("queued") is True, (s, b)
            s, _, eb, _ = req_h("POST", "/unlock", {"board": "SER_A"})
            assert s == 400 and eb.get("error") == "session_id required", (s, eb)
            s, _, eb, _ = req("POST", "/unlock", {"board": "SER_A"}, sid="win-other")
            assert s == 423, (s, eb)
            s, _, b, _ = req("POST", "/unlock", {"board": "SER_A"}, sid="win-owner-1")
            assert s == 200 and b == {"ok": True, "held": False}, (s, b)
            # TTL 过期
            s, _, b, _ = req("POST", "/lock", {"board": "SER_B", "ttl_ms": 250}, sid="win-exp-1")
            assert s == 200
            time.sleep(0.5)
            s, _, st, _ = req("GET", "/status?board=SER_B")
            assert st.get("agent_lock") is None, st.get("agent_lock")
            s, _, ev, _ = req("GET", "/events?kind=lock&op=lock.expire&channel=SER_B")
            assert any(e["detail"].get("session_id") == "win-exp-1" for e in ev["events"]), ev["events"]
            # 参数校验
            s, _, eb, _ = req_h("POST", "/lock", {"board": "SER_A", "session_id": "x" * 96})
            assert s == 400 and eb.get("error") == "session_id too long", (s, eb)
            s, _, eb, _ = req("POST", "/lock", {"board": "SER_A", "ttl_ms": 86400001})
            assert s == 400 and eb.get("error") == "invalid ttl_ms", (s, eb)

        runner.check("S4-W01", "/operations 79 含 10 新操作；锁获取/续租/status/423 清单/无 SID write 豁免/TTL 过期事件/参数校验", w01_lock)

        # ---------- W02 probe / state / wait ----------
        def w02_probe_wait():
            s, _, pr, _ = req("GET", "/agent/probe?board=SER_A")
            assert s == 200 and set(["board", "name", "channel_type", "type", "key", "connected", "state", "terminal"]).issubset(pr), pr
            assert pr["connected"] is False and pr["state"] == "disconnected" and pr["channel_type"] == "board", pr
            s, _, ast, _ = req("GET", "/agent/state?board=SER_A")
            assert s == 200 and ast["state"] == "disconnected" and ast["buttons"] == [] and "log_bytes" in ast, ast
            s, _, allst, _ = req("GET", "/agent/state")
            assert s == 200 and len(allst["channels"]) == 2, allst
            s, _, eb, _ = req("GET", "/agent/probe?board=NOPE")
            assert s == 404 and eb.get("error") == "channel not found", (s, eb)
            # state 即时命中 disconnected
            s, _, w, _ = req("POST", "/wait", {"board": "SER_A", "mode": "state", "target": "disconnected", "timeout_ms": 1000})
            assert s == 200 and w["matched"] is True and w["timed_out"] is False and w["elapsed_ms"] == 0 and w["state"] == "disconnected", w
            # state 超时
            s, _, w, _ = req("POST", "/wait", {"board": "SER_A", "mode": "state", "target": "shell", "timeout_ms": 250})
            assert s == 200 and w["matched"] is False and w["timed_out"] is True and w["target"] == ["shell"], w
            # text 超时与结构
            t0 = time.time()
            s, _, w, _ = req("POST", "/wait", {"board": "SER_A", "mode": "text", "pattern": "NEVER", "timeout_ms": 300})
            assert s == 200 and w["matched"] is False and w["timed_out"] is True and w["match_abs"] is None and w["match_end"] is None and w["pattern"] == "NEVER", w
            assert 0.25 <= time.time() - t0 <= 1.2, time.time() - t0
            # 历史游标 409
            tot = log_total("SER_A")
            s, _, eb, _ = req("POST", "/wait", {"board": "SER_A", "mode": "text", "pattern": "AB", "since": tot + 5, "epoch": 0})
            assert s == 409 and eb.get("error") == "log cursor invalid" and eb.get("reason") == "since", (s, eb)
            s, _, eb, _ = req("POST", "/wait", {"board": "SER_A", "mode": "text", "pattern": "AB", "since": 0})
            assert s == 400 and eb.get("error") == "since and epoch required together", (s, eb)
            s, _, eb, _ = req("POST", "/wait", {"board": "SER_A", "mode": "idle", "idle_ms": 0})
            assert s == 400 and eb.get("error") == "invalid idle_ms", (s, eb)
            s, _, eb, _ = req("POST", "/wait", {"board": "SER_A", "mode": "state", "target": "bogus"})
            assert s == 400 and eb.get("error") == "invalid target state", (s, eb)
            s, _, eb, _ = req("POST", "/wait", {"board": "SER_A", "timeout_ms": 99})
            assert s == 400 and eb.get("error") == "invalid timeout_ms", (s, eb)
            # idle 超时（无新字节）
            s, _, w, _ = req("POST", "/wait", {"board": "SER_A", "mode": "idle", "idle_ms": 200, "min_bytes": 1, "timeout_ms": 300})
            assert s == 200 and w["matched"] is False and w["timed_out"] is True and w["bytes"] == 0, w

        runner.check("S4-W02", "Windows probe/agent_state disconnected 字段、/wait state 即时与超时、text 超时结构、409/400 参数", w02_probe_wait)

        # ---------- W03 send_keys / expect / exec 校验与超时 ----------
        def w03_keys_expect_exec():
            s, _, sk, _ = req("POST", "/send_keys", {"board": "SER_A", "keys": "<enter>", "once": True, "interval": 0})
            assert s == 200 and sk["token_count"] == 1 and sk["sent_count"] == 1 and sk["char"] == "<enter>" and sk["board"] == "SER_A", sk
            for body, err in (
                ({"board": "SER_A"}, "char/keys is required"),
                ({"board": "SER_A", "keys": "a<bogus>"}, "unknown key token: <bogus>"),
                ({"board": "SER_A", "keys": "a" * 129, "once": True}, "too many key tokens (max 128)"),
                ({"board": "SER_A", "keys": "a" * 300, "once": True}, "too many key tokens (max 128)"),
            ):
                s, _, eb, _ = req("POST", "/send_keys", body)
                assert s == 400 and eb.get("error") == err, (err, s, eb)
            # expect 超时（200 且不发送）
            t0 = time.time()
            s, _, ex, _ = req("POST", "/expect", {"board": "SER_A", "timeout_ms": 2000, "steps": [
                {"wait": {"mode": "text", "pattern": "NEVER-WIN", "timeout_ms": 220}, "send": {"text": "X"}}]})
            assert s == 200 and ex["ok"] is False and ex["timed_out"] is True and ex["completed_steps"] == 0 and ex["failed_step"] == 1, ex
            assert len(ex["steps"]) == 1 and ex["steps"][0]["matched"] is False and ex["steps"][0]["send"] is None, ex["steps"]
            assert 0.18 <= time.time() - t0 <= 1.5
            # expect 校验
            for body, sub in (
                ({"board": "SER_A", "steps": []}, "invalid steps"),
                ({"board": "SER_A", "steps": [{"wait": {"mode": "text", "pattern": "x", "timeout_ms": 49}}]}, "invalid step timeout"),
                ({"board": "SER_A", "steps": [{"wait": {"mode": "text", "pattern": "x"}, "send": {"text": "a", "keys": "b"}}]}, "invalid step send"),
                ({"board": "SER_A", "steps": [{"wait": {"mode": "text", "pattern": "x"}, "delay_ms": 0}]}, "delay_ms requires send"),
            ):
                s, _, eb, _ = req("POST", "/expect", body)
                assert s == 400 and sub in eb.get("error", ""), (sub, s, eb)
            # agent_exec 超时（不连接通道，无输出）
            t0 = time.time()
            s, _, ex, _ = req("POST", "/agent/exec", {"board": "SER_A", "command": "echo hi", "timeout": 1}, timeout=6)
            assert s == 200 and ex["timed_out"] is True and ex["marker"].startswith("end_cmd_") and 0.8 <= time.time() - t0 <= 2.5, (s, ex)
            s, _, eb, _ = req("POST", "/agent/exec", {"board": "SER_A", "command": ""})
            assert s == 400 and eb.get("error") == "command is required", (s, eb)

        runner.check("S4-W03", "/send_keys once 与 400 限制；/expect 超时 200 不执行 send 与校验 400；/agent/exec 超时与空命令 400", w03_keys_expect_exec)

        # ---------- W04 事件脱敏与分页 ----------
        def w04_events():
            secret = "SECRET-EVT-WIN-7Q"
            req("POST", "/command", {"board": "SER_A", "command": "echo " + secret}, sid="win-evt")
            req("POST", "/write", {"board": "SER_A", "data": secret}, sid="win-evt")
            req("POST", "/send_keys", {"board": "SER_A", "keys": secret, "once": True, "interval": 0}, sid="win-evt")
            req("POST", "/expect", {"board": "SER_A", "timeout_ms": 600, "steps": [
                {"wait": {"mode": "text", "pattern": secret, "timeout_ms": 150}, "send": {"text": secret}}]}, sid="win-evt")
            s, _, ev0, raw0 = req("GET", "/events?limit=500")
            assert s == 200 and secret not in raw0.decode("utf-8", "replace"), "事件中出现哨兵"
            assert ev0["capacity"] == 2048 and "dropped_total" in ev0 and "min_seq" in ev0, ev0.keys()
            max0 = ev0["max_seq"]
            req("POST", "/wait", {"board": "SER_A", "mode": "state", "target": "disconnected", "timeout_ms": 1000})
            req("GET", "/channel/stats?board=SER_A")
            s, _, ev1, _ = req("GET", "/events?limit=500")
            assert ev1["max_seq"] == max0, (max0, ev1["max_seq"])
            seqs = [e["seq"] for e in ev1["events"]]
            assert seqs == sorted(seqs) and len(seqs) == len(set(seqs)), "seq 非严格递增"
            for e in ev1["events"]:
                for k in ("seq", "ts", "kind", "op", "channel", "actor", "method", "path", "status", "ok", "error", "duration_ms", "detail"):
                    assert k in e, (k, e)
            s, _, exev, _ = req("GET", "/events?kind=http&op=expect&limit=100")
            tev = [e for e in exev["events"] if e["status"] == 200 and e["ok"] is False and e["error"] == "timed_out"]
            assert tev, "缺少 expect 超时事件"
            assert set(tev[-1]["detail"].keys()).issubset({"total_steps", "completed_steps", "failed_step", "timed_out"}), tev[-1]["detail"]
            assert tev[-1]["detail"]["timed_out"] is True
            # 分页/过滤/400
            s, _, flt, _ = req("GET", "/events?op=send_keys&channel=SER_A&actor=agent&limit=10")
            assert s == 200 and len(flt["events"]) >= 1, flt
            first = flt["events"][0]["seq"]
            s, _, pg, _ = req("GET", f"/events?after_seq={first}&limit=1")
            assert s == 200 and len(pg["events"]) == 1 and pg["events"][0]["seq"] > first and pg["has_more"] is True, pg
            s, _, tail, _ = req("GET", f"/events?after_seq={ev1['max_seq']}")
            assert s == 200 and tail["events"] == [] and tail["has_more"] is False and tail["truncated"] is False, tail
            for q, err in (("limit=0", "invalid limit"), ("limit=501", "invalid limit"), ("limit=x", "invalid limit"),
                           ("after_seq=-1", "invalid after_seq"), ("kind=bad", "invalid event kind"), ("actor=bad", "invalid actor")):
                s, _, eb, _ = req("GET", "/events?" + q)
                assert s == 400 and eb.get("error") == err, (q, s, eb)

        runner.check("S4-W04", "/events 脱敏（哨兵 0 命中）、/wait 与只读不记事件、expect 超时摘要、过滤分页与 400", w04_events)

        # ---------- W05 boards 增删改查 ----------
        def w05_boards():
            s, _, bl, _ = req("GET", "/boards")
            assert s == 200 and bl["count"] == 2 and [b["name"] for b in bl["boards"]] == ["SER_A", "SER_B"], bl
            s, _, one, _ = req("GET", "/boards?name=SER_A")
            assert s == 200 and one["serial_device"] == "COM251" and one["buttons"] == [], one
            s, _, eb, _ = req("GET", "/boards?name=NOPE")
            assert s == 404 and eb.get("error") == "channel not found", (s, eb)
            s, _, b, _ = req("POST", "/boards", {"op": "add", "type": "board", "name": "W_TMP", "serial_device": "COM250", "auto_open": False})
            assert s == 200 and b["replaced"] is False, (s, b)
            s, _, b, _ = req("POST", "/boards", {"op": "add", "type": "board", "name": "W_TMP", "serial_device": "COM249", "auto_open": False})
            assert s == 200 and b["replaced"] is True, (s, b)
            s, _, eb, _ = req("POST", "/boards", {"op": "add", "type": "ssh", "name": "SER_A", "target_host": "1.2.3.4"})
            assert s == 409 and eb.get("error") == "name conflict across sections", (s, eb)
            s, _, b, _ = req("POST", "/boards", {"op": "set_buttons", "name": "SER_A", "buttons": [{"id": "start", "label": "启动"}]})
            assert s == 200, (s, b)
            s, _, one, _ = req("GET", "/boards?name=SER_A")
            assert len(one["buttons"]) == 1 and one["buttons"][0]["id"] == "start", one
            s, _, eb, _ = req("POST", "/boards", {"op": "set_buttons", "name": "SER_A", "buttons": [{"id": "a"}, {"id": "a"}]})
            assert s == 400, (s, eb)
            req("POST", "/lock", {"board": "SER_A", "ttl_ms": 5000}, sid="w-bd-owner")
            s, _, eb, _ = req("POST", "/boards", {"op": "delete", "name": "SER_A"})
            assert s == 409 and eb.get("error") == "channel busy", (s, eb)
            req("POST", "/unlock", {"board": "SER_A"}, sid="w-bd-owner")
            s, _, b, _ = req("POST", "/boards", {"op": "delete", "name": "W_TMP"})
            assert s == 200 and b.get("deleted") is True, (s, b)
            s, _, eb, _ = req("GET", "/boards?name=W_TMP")
            assert s == 404, (s, eb)
            s, _, eb, _ = req("POST", "/boards", {"op": "oops", "name": "SER_A"})
            assert s == 400, (s, eb)

        runner.check("S4-W05", "/boards GET 列表/单查/404、add upsert/跨段 409、set_buttons、持锁 delete 409、删除与未知 op 400", w05_boards)

    # 重启后事件环清空：复用同一工作目录（配置持久化）
    port2 = free_port()
    import shutil
    saved_dir = m.work_dir if os.path.isdir(m.work_dir) else None
    if saved_dir is not None:
        with Manager(port=port2, host="127.0.0.1", work_dir=saved_dir, keep_dir=False) as m2:
            m2.start()
            s, _, ev, _ = http_json("GET", m2.base_url + "/events", headers={"X-Agent-Session": tcsession("S4-W-RESTART")})

            def w06_restart():
                assert s == 200 and ev["events"] == [] and ev["max_seq"] == 0 and ev["capacity"] == 2048, ev
                s, _, bl, _ = http_json("GET", m2.base_url + "/boards", headers={"X-Agent-Session": tcsession("S4-W-RESTART")})
                assert s == 200 and sorted(b["name"] for b in bl["boards"]) == ["SER_A", "SER_B"], bl

            runner.check("S4-W06", "重启后事件环为空、seq 重置、capacity 2048，boards 配置持久化", w06_restart)
    else:
        def w06_restart():
            s, _, ev, _ = http_json("GET", m2.base_url + "/events", headers={"X-Agent-Session": tcsession("S4-W-RESTART")})
            assert s == 200 and ev["events"] == [] and ev["max_seq"] == 0, ev

        with Manager(port=port2, host="127.0.0.1") as m2:
            m2.start()
            runner.check("S4-W06", "独立工作目录重启后事件环为空、seq 重置、capacity 2048", w06_restart)

    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())
