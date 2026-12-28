"""S-4 Linux 实机验证（M3 锁/探测/等待/交互序列/诊断/时间线/按键/exec/boards）。

在 172.16.22.151 上运行 Linux 产物 + 两个 PTY 虚拟串口对端。
运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_s4_linux.py
"""
from __future__ import annotations

import json
import os
import re
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s2_linux import Peer  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s4"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
PORT = 39084
PEER_PORT1 = 39391
PEER_PORT2 = 39392


class S4Inst:
    def __init__(self, r: Remote, port: int = PORT):
        self.r = r
        self.wd = REMOTE_RUN
        self.port = port
        self.log = f"{self.wd}/manager.log"
        self.pid: int | None = None

    @property
    def base(self) -> str:
        return f"http://{self.r.cfg['host']}:{self.port}"

    def start(self) -> None:
        self.r.run(f"mkdir -p '{self.wd}'", check=True)
        cmd = (f"cd '{self.wd}'; nohup '{REMOTE_BIN}' --work-dir '{self.wd}' --host 0.0.0.0 "
               f"--port {self.port} > '{self.log}' 2>&1 < /dev/null & echo $!")
        _, out, _ = self.r.run(cmd, timeout=15)
        self.pid = int(out.strip().splitlines()[-1])
        deadline = time.time() + 12
        last = None
        while time.time() < deadline:
            try:
                s, _, b, _ = self.req("GET", "/health", timeout=2)
                if s == 200 and isinstance(b, dict) and b.get("ok") is True:
                    return
            except Exception as e:  # noqa: BLE001
                last = e
            time.sleep(0.1)
        raise AssertionError(f"远程实例未就绪: {last}")

    def stop(self) -> None:
        if not self.pid:
            return
        self.r.run(f"kill -TERM {self.pid} 2>/dev/null")
        deadline = time.time() + 5
        while time.time() < deadline:
            _, out, _ = self.r.run(f"ps -p {self.pid} -o pid= 2>/dev/null | wc -l")
            if out.strip() == "0":
                break
            time.sleep(0.1)
        else:
            self.r.run(f"kill -KILL {self.pid} 2>/dev/null; true")
        self.pid = None

    def req(self, method: str, path: str, body=None, tc: str = "S4-L", timeout: float = 15, sid: str | None = None, headers: dict | None = None):
        h = {"X-Agent-Session": sid or tcsession(tc)}
        if headers:
            h.update(headers)
        return http_json(method, self.base + path, body=body, headers=h, timeout=timeout)

    def req_h(self, method: str, path: str, body=None, headers: dict | None = None, timeout: float = 15):
        return http_json(method, self.base + path, body=body, headers=headers or {}, timeout=timeout)


def start_peer(r: Remote, name: str, port: int) -> tuple[int, str, Peer]:
    path_file = f"{REMOTE_RUN}/{name}.path"
    r.run(f"rm -f '{path_file}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {port} '{path_file}' "
           f"> '{REMOTE_RUN}/{name}.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    deadline = time.time() + 8
    path = ""
    while time.time() < deadline:
        _, o, _ = r.run(f"cat '{path_file}' 2>/dev/null")
        if o.strip():
            path = o.strip()
            break
        time.sleep(0.05)
    if not path:
        raise AssertionError(f"pty peer {name} 未就绪")
    return pid, path, Peer(r.cfg["host"], port)


def wait_until(cond, timeout: float = 6.0, what: str = "condition"):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(0.03)
    raise AssertionError(f"等待超时: {what}")


def gh(h: dict, name: str):
    for k, v in h.items():
        if k.lower() == name.lower():
            return v
    return None


def spawn(fn):
    box = {}

    def run():
        try:
            box["res"] = fn()
        except Exception as e:  # noqa: BLE001
            box["err"] = e

    t = threading.Thread(target=run, daemon=True)
    t.start()
    return t, box


def join(box, timeout: float = 12.0):
    deadline = time.time() + timeout
    while time.time() < deadline and "res" not in box and "err" not in box:
        time.sleep(0.03)
    if "err" in box:
        raise box["err"]
    if "res" not in box:
        raise AssertionError("后台请求超时未返回")
    return box["res"]


def main() -> int:
    cfg = load_remote_config()
    r = Remote(cfg)
    runner = CaseRunner("S-4 linux 实机（M3 锁/探测/等待/序列/时间线）")
    inst = S4Inst(r)
    peer1 = peer2 = None
    peer_pids: list[int] = []
    try:
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
        r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"), f"{REMOTE_RUN}/pty_peer.py")
        p1, path1, peer1 = start_peer(r, "peer1", PEER_PORT1)
        p2, path2, peer2 = start_peer(r, "peer2", PEER_PORT2)
        peer_pids = [p1, p2]
        inst.start()

        boards_cfg = {
            "WA": {"serial_device": path1, "auto_open": True},
            "WB": {"serial_device": path2, "auto_open": True},
        }
        s, _, b, _ = inst.req("POST", "/config/full", {"default": {"timestamp": False}, "boards": boards_cfg}, tc="S4-CFG")
        assert s == 200 and b.get("ok") is True, (s, b)
        wait_until(lambda: inst.req("GET", "/status?board=WA")[2].get("connected") and inst.req("GET", "/status?board=WB")[2].get("connected"), 8, "WA/WB 连接")

        def clear_peers():
            try:
                peer1.clear()
            except Exception:
                pass
            try:
                peer2.clear()
            except Exception:
                pass

        def log_hdr(name: str = "WA"):
            s, h, _, _ = inst.req("GET", f"/log?board={name}&lines=1")
            assert s == 200
            return int(gh(h, "X-Log-Epoch")), int(gh(h, "X-Log-Total"))

        def events_raw(query: str = "limit=500"):
            s, _, b, raw = inst.req("GET", "/events?" + query)
            assert s == 200, (s, b)
            return b, raw.decode("utf-8", "replace")

        # ================= T01 锁/续租/423 清单/状态/窗口 =================
        def t01_lock():
            s, _, pr, _ = inst.req("GET", "/agent/probe?board=WA")
            assert s == 200 and set(["board", "name", "channel_type", "type", "key", "connected", "state", "terminal"]).issubset(pr), pr
            assert pr["connected"] is True and pr["state"] == "unknown", pr
            s, _, st, _ = inst.req("GET", "/status?board=WA")
            assert s == 200 and st.get("agent_lock") is None, st.get("agent_lock")
            s, _, b, _ = inst.req("POST", "/lock", {"board": "WA", "ttl_ms": 3000}, sid="owner-111", headers={"X-Agent-Host": "host-a"})
            assert s == 200 and b["held"] is True and b["session_id"] == "owner-111" and b["agent_host"] == "host-a" and b["ttl_ms"] == 3000 and b["expires_in_ms"] > 0, (s, b)
            s, _, st, _ = inst.req("GET", "/status?board=WA")
            al = st.get("agent_lock")
            assert isinstance(al, dict) and al["held"] is True and al["session_id"] == "owner-111" and al["agent_host"] == "host-a", al
            # 同 SID 续租
            s, _, b2, _ = inst.req("POST", "/lock", {"board": "WA", "ttl_ms": 5000}, sid="owner-111")
            assert s == 200 and b2["ttl_ms"] == 5000 and b2["agent_host"] == "host-a", b2
            # 他人/无 SID 受检入口 423
            for path, body in (
                ("/command", {"board": "WA", "command": "ls"}),
                ("/command_block", {"board": "WA", "command": "ls", "timeout": 0.1}),
                ("/write", {"board": "WA", "data": "x"}),
                ("/log/clear", {"board": "WA"}),
                ("/serial/open", {"board": "WA"}),
                ("/serial/close", {"board": "WA"}),
                ("/serial/break", {"board": "WA"}),
                ("/serial/configure", {"board": "WA", "baudrate": 115200}),
                ("/serial/lines", {"board": "WA", "dtr": True}),
                ("/channel/configure", {"board": "WA", "timestamp": True}),
                ("/reconnect", {"board": "WA"}),
                ("/send_keys", {"board": "WA", "keys": "<enter>", "once": True}),
                ("/expect", {"board": "WA", "steps": [{"wait": {"mode": "state", "target": "unknown"}}]}),
            ):
                s, _, eb, _ = inst.req("POST", path, body, sid="other-999")
                assert s == 423 and eb.get("error") == "agent_lock" and eb.get("session_id") == "owner-111" and "expires_in_ms" in eb, (path, s, eb)
                if path != "/write":
                    s, _, eb, _ = inst.req_h("POST", path, body)
                    assert s == 423 and eb.get("error") == "agent_lock", (path, s, eb)
            # 无 SID /write 豁免；同 SID 放行
            clear_peers()
            s, _, b, _ = inst.req_h("POST", "/write", {"board": "WA", "data": "human"})
            assert s == 202 and b.get("queued") is True, (s, b)
            s, _, b, _ = inst.req("POST", "/command", {"board": "WA", "command": "ls"}, sid="owner-111")
            assert s == 202 and b.get("queued") is True, (s, b)
            # /unlock 缺 SID 400；非持有者 423；持有者成功
            s, _, eb, _ = inst.req_h("POST", "/unlock", {"board": "WA"})
            assert s == 400 and eb.get("error") == "session_id required", (s, eb)
            s, _, eb, _ = inst.req("POST", "/unlock", {"board": "WA"}, sid="other-999")
            assert s == 423 and eb.get("error") == "agent_lock", (s, eb)
            s, _, ub, _ = inst.req("POST", "/unlock", {"board": "WA"}, sid="owner-111")
            assert s == 200 and ub == {"ok": True, "held": False}, (s, ub)
            # TTL 过期 + lock.expire 事件
            s, _, b, _ = inst.req("POST", "/lock", {"board": "WB", "ttl_ms": 250}, sid="exp-1")
            assert s == 200, (s, b)
            time.sleep(0.5)
            s, _, st, _ = inst.req("GET", "/status?board=WB")
            assert st.get("agent_lock") is None, st.get("agent_lock")
            ev, _ = events_raw("kind=lock&op=lock.expire&channel=WB")
            assert any(e["detail"].get("session_id") == "exp-1" for e in ev["events"]), ev["events"]
            # 参数校验
            s, _, eb, _ = inst.req_h("POST", "/lock", {"board": "WA"}, {"X-Agent-Session": ""})
            assert s == 400 and eb.get("error") == "session_id required", (s, eb)
            s, _, eb, _ = inst.req_h("POST", "/lock", {"board": "WA", "session_id": "x" * 96})
            assert s == 400 and eb.get("error") == "session_id too long", (s, eb)
            s, _, eb, _ = inst.req("POST", "/lock", {"board": "WA", "ttl_ms": 0})
            assert s == 400 and eb.get("error") == "invalid ttl_ms", (s, eb)
            s, _, eb, _ = inst.req("POST", "/lock", {"link": "L1"}, sid="a-b")
            assert s == 404 and eb.get("error") == "channel not found", (s, eb)

        runner.check("S4-L01", "Agent 锁：获取/续租/status 字段/423 受检清单/无 SID write 豁免/TTL 过期与事件/参数 400/404", t01_lock)

        # ================= T02 探测与 /wait 三模式 =================
        def t02_probe_wait():
            peer1.write(b"U-Boot 2024.01\r\n=> ")
            wait_until(lambda: inst.req("GET", "/agent/probe?board=WA")[2].get("state") == "uboot", 4, "uboot 探测")
            s, _, pr, _ = inst.req("GET", "/agent/probe?board=WA")
            assert pr["state"] == "uboot" and pr["terminal"], pr
            s, _, st, _ = inst.req("GET", "/agent/state?board=WA")
            assert s == 200 and st["state"] == "uboot" and "buttons" in st and "log_bytes" in st, st
            s, _, allst, _ = inst.req("GET", "/agent/state")
            assert s == 200 and len(allst["channels"]) >= 2, allst
            # state 即时命中
            t0 = time.time()
            s, _, w, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "state", "target": "uboot", "timeout_ms": 3000})
            assert s == 200 and w["matched"] is True and w["timed_out"] is False and w["elapsed_ms"] == 0 and w["state"] == "uboot" and w["initial_state"] == "uboot", w
            assert time.time() - t0 < 0.5
            # state 超时 200
            s, _, w, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "state", "target": ["login", "password"], "timeout_ms": 250})
            assert s == 200 and w["matched"] is False and w["timed_out"] is True and w["target"] == ["login", "password"], w
            # text 跨块匹配
            clear_peers()
            epoch, total = log_hdr()
            th, box = spawn(lambda: inst.req("POST", "/wait", {"board": "WA", "mode": "text", "pattern": "U-Boot>", "timeout_ms": 3000}, timeout=8))
            time.sleep(0.15)
            peer1.write(b"xxU-Boo")
            time.sleep(0.12)
            peer1.write(b"t>yy")
            s, _, w, _ = join(box)
            assert s == 200 and w["matched"] is True and w["matched_text"] == "U-Boot>" and w["cursor"] == w["match_end"] == w["match_abs"] + 7, w
            assert w["match_abs"] >= total and "U-Boot>" in w["output"] and w["output_truncated"] is False, w
            # text 超时
            t0 = time.time()
            s, _, w, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "text", "pattern": "NEVER-XYZ", "timeout_ms": 300})
            assert s == 200 and w["matched"] is False and w["timed_out"] is True and w["match_abs"] is None and w["match_end"] is None, w
            assert 0.25 <= time.time() - t0 <= 1.2, time.time() - t0
            # 历史 since/epoch 命中与 409 边界
            epoch, total = log_hdr()
            s, _, w, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "text", "pattern": "U-Boot>", "since": 0, "epoch": epoch, "timeout_ms": 1500})
            assert s == 200 and w["matched"] is True and w["match_abs"] > 0 and w["elapsed_ms"] == 0, w
            s, _, eb, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "text", "pattern": "x", "since": 0})
            assert s == 400 and eb["error"] == "since and epoch required together", (s, eb)
            s, _, eb, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "text", "pattern": "x", "since": total + 5, "epoch": epoch})
            assert s == 409 and eb.get("error") == "log cursor invalid" and eb.get("reason") == "since", (s, eb)
            s, _, eb, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "text", "pattern": "x", "since": 0, "epoch": epoch + 1})
            assert s == 409 and eb.get("reason") == "epoch", (s, eb)
            s, _, eb, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "state", "target": "unknown", "since": 0, "epoch": epoch})
            assert s == 400 and eb["error"] == "since/epoch only valid for text mode", (s, eb)
            # 等待期间 epoch 变化 → 409
            th, box = spawn(lambda: inst.req("POST", "/wait", {"board": "WA", "mode": "text", "pattern": "NEVER-409", "since": total, "epoch": epoch, "timeout_ms": 3000}, timeout=8, sid="waiter-1"))
            time.sleep(0.15)
            s, _, _, _ = inst.req("POST", "/log/clear", {"board": "WA"}, sid="clearer-1")
            assert s == 200
            s, _, eb, _ = join(box)
            assert s == 409 and eb.get("reason") == "epoch", (s, eb)
            # idle：两段输出打断静默
            epoch, total = log_hdr()
            clear_peers()
            th, box = spawn(lambda: inst.req("POST", "/wait", {"board": "WA", "mode": "idle", "idle_ms": 200, "min_bytes": 1, "timeout_ms": 3000}, timeout=8))
            time.sleep(0.12)
            peer1.write(b"A")
            time.sleep(0.1)
            peer1.write(b"B")
            s, _, w, _ = join(box)
            assert s == 200 and w["matched"] is True and w["bytes"] >= 2 and w["elapsed_ms"] >= 320 and w["since"] == total, w
            # idle 超时
            s, _, w, _ = inst.req("POST", "/wait", {"board": "WB", "mode": "idle", "idle_ms": 200, "min_bytes": 1, "timeout_ms": 300})
            assert s == 200 and w["matched"] is False and w["timed_out"] is True and w["bytes"] == 0, w
            # 参数校验
            for body, err in (
                ({"board": "WA", "mode": "xx"}, "invalid wait mode"),
                ({"board": "WA", "pattern": ""}, "pattern is required"),
                ({"board": "WA", "pattern": "a" * 4097}, "pattern too long"),
                ({"board": "WA", "mode": "state", "target": []}, "invalid target state"),
                ({"board": "WA", "mode": "state", "target": "bogus"}, "invalid target state"),
                ({"board": "WA", "mode": "idle", "idle_ms": 0}, "invalid idle_ms"),
                ({"board": "WA", "mode": "idle", "min_bytes": 0}, "invalid min_bytes"),
                ({"board": "WA", "timeout_ms": 99}, "invalid timeout_ms"),
            ):
                s, _, eb, _ = inst.req("POST", "/wait", body)
                assert s == 400 and eb.get("error") == err, (body.get("mode"), body.get("pattern", "")[:8], s, eb)
            s, _, eb, _ = inst.req("POST", "/wait", {"link": "NOPE"})
            assert s == 404 and eb.get("error") == "channel not found", (s, eb)

        runner.check("S4-L02", "probe/agent_state 字段与状态；/wait text（跨块/超时/历史/409/等待中 clear 409）、state 即时/超时、idle 静默与超时、参数 400/404", t02_probe_wait)

        # ================= T03 /expect =================
        def t03_expect():
            clear_peers()
            # 基本两步（实际 1 步）：READY → 发送 go 无行尾
            sentinel = "SENTINEL-EXPECT-9f3a"
            th, box = spawn(lambda: inst.req("POST", "/expect", {"board": "WA", "timeout_ms": 5000, "steps": [
                {"wait": {"mode": "text", "pattern": "READY", "timeout_ms": 3000}, "send": {"text": "go"}, "delay_ms": 0}]}, timeout=10))
            time.sleep(0.15)
            peer1.write(b"READY")
            wait_until(lambda: peer1.rxlen() >= 2, 3, "对端收到 go")
            time.sleep(0.05)
            got = peer1.drain()
            assert got == b"go", got
            peer1.write(b"OK")
            s, _, ex, raw = join(box)
            assert s == 200 and ex["ok"] is True and ex["timed_out"] is False and ex["completed_steps"] == 1 and ex["total_steps"] == 1 and ex["failed_step"] is None, (s, ex)
            assert len(ex["steps"]) == 1 and ex["steps"][0]["index"] == 1 and ex["steps"][0]["send"] == {"kind": "text", "bytes": 2}, ex["steps"]
            st0 = ex["steps"][0]
            assert st0["wait"] == {"mode": "text", "timeout_ms": 3000} and st0["matched"] is True and st0["matched_text"] == "READY", st0
            assert ex["cursor"] == st0["match_end"] and ex["total"] >= ex["cursor"], (ex["cursor"], st0["match_end"], ex["total"])
            assert raw is not None
            # 超时不发送
            clear_peers()
            t0 = time.time()
            s, _, ex, _ = inst.req("POST", "/expect", {"board": "WA", "timeout_ms": 5000, "steps": [
                {"wait": {"mode": "text", "pattern": "NEVER", "timeout_ms": 250}, "send": {"text": "SHOULD_NOT_SEND"}},
                {"wait": {"mode": "text", "pattern": "X", "timeout_ms": 250}, "send": {"text": "ALSO_NOT"}}]})
            assert s == 200 and ex["ok"] is False and ex["timed_out"] is True and ex["completed_steps"] == 0 and ex["failed_step"] == 1, ex
            assert len(ex["steps"]) == 1 and ex["steps"][0]["matched"] is False and ex["steps"][0]["timed_out"] is True and ex["steps"][0]["send"] is None, ex["steps"]
            assert 0.2 <= time.time() - t0 <= 1.5, time.time() - t0
            time.sleep(0.1)
            assert peer1.rxlen() == 0, "超时步不得发送"
            # 多步混合 state/text + 发送后扫描重置
            peer1.write(b"U-Boot>")
            wait_until(lambda: inst.req("GET", "/agent/probe?board=WA")[2]["state"] == "uboot", 4, "uboot")
            clear_peers()
            th, box = spawn(lambda: inst.req("POST", "/expect", {"board": "WA", "timeout_ms": 15000, "steps": [
                {"wait": {"mode": "state", "target": "uboot", "timeout_ms": 2000}, "send": {"keys": "<enter>"}},
                {"wait": {"mode": "text", "pattern": "login:", "timeout_ms": 4000}, "send": {"text": "root"}},
                {"wait": {"mode": "state", "target": "password", "timeout_ms": 4000}, "send": {"text": "secret"}, "delay_ms": 100},
            ]}, timeout=18))
            wait_until(lambda: peer1.rxlen() >= 1, 4, "步骤1 收到 CR")
            assert peer1.drain() == b"\r"
            time.sleep(0.1)
            peer1.write(b"login:")
            wait_until(lambda: peer1.rxlen() >= 4, 4, "步骤2 收到 root")
            assert peer1.drain() == b"root"
            time.sleep(0.15)
            peer1.write(b"Password: ")
            wait_until(lambda: peer1.rxlen() >= 6, 4, "步骤3 收到 secret")
            assert peer1.drain() == b"secret"
            s, _, ex, _ = join(box)
            assert s == 200 and ex["ok"] is True and ex["completed_steps"] == 3 and ex["total_steps"] == 3, ex
            assert [st["send"] for st in ex["steps"]] == [{"kind": "keys", "bytes": 1}, {"kind": "text", "bytes": 4}, {"kind": "text", "bytes": 6}], ex["steps"]
            assert ex["steps"][0]["state"] == "uboot" and ex["steps"][2]["state"] == "password", ex["steps"]
            # 中途 epoch 变化 409
            clear_peers()
            ep, tot = log_hdr()
            th, box = spawn(lambda: inst.req("POST", "/expect", {"board": "WA", "timeout_ms": 5000, "steps": [
                {"wait": {"mode": "text", "pattern": "GO-NOW", "timeout_ms": 3000}, "send": {"text": "A"}},
                {"wait": {"mode": "text", "pattern": "NEXT-NOW", "timeout_ms": 4000}, "send": {"text": "B"}},
            ]}, timeout=10))
            time.sleep(0.15)
            peer1.write(b"GO-NOW")
            wait_until(lambda: peer1.rxlen() >= 1, 3, "步骤1 发送 A")
            assert peer1.drain() == b"A"
            time.sleep(0.1)
            s, _, _, _ = inst.req("POST", "/log/clear", {"board": "WA"}, sid="expect-clear")
            assert s == 200
            s, _, eb, _ = join(box)
            assert s == 409 and eb.get("error") == "log cursor invalid" and eb.get("reason") == "epoch" and eb.get("step") == 2 and eb.get("completed_steps") == 1, (s, eb)
            time.sleep(0.1)
            assert peer1.rxlen() == 0, "409 后步骤2 不得发送"
            # 校验
            for body, sub in (
                ({"board": "WA", "steps": []}, "invalid steps"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x"}}] * 17}, "too many steps"),
                ({"board": "WA", "steps": [{}]}, "wait"),
                ({"board": "WA", "steps": [{"wait": {"mode": "foo"}}]}, "invalid wait mode"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": ""}}]}, "pattern is required"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x" * 4097}}]}, "pattern too long"),
                ({"board": "WA", "steps": [{"wait": {"mode": "state", "target": []}}]}, "invalid target state"),
                ({"board": "WA", "steps": [{"wait": {"mode": "idle", "idle_ms": 0}}]}, "invalid idle_ms"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x", "timeout_ms": 49}}]}, "invalid step timeout"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x"}, "send": {}}]}, "invalid step send"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x"}, "send": {"text": "a", "keys": "b"}}]}, "invalid step send"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x"}, "send": {"keys": "<bogus>"}}]}, "invalid step send"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x"}, "send": {"text": "a"}, "delay_ms": 5001}]}, "invalid delay_ms"),
                ({"board": "WA", "steps": [{"wait": {"mode": "text", "pattern": "x"}, "delay_ms": 0}]}, "delay_ms requires send"),
                ({"board": "WA", "timeout_ms": 99, "steps": [{"wait": {"mode": "text", "pattern": "x"}}]}, "invalid timeout_ms"),
                ({"board": "WA", "since": 0, "steps": [{"wait": {"mode": "text", "pattern": "x"}}]}, "since and epoch required together"),
                ({"board": "WA", "since": 0, "epoch": 0, "steps": [{"wait": {"mode": "state", "target": "unknown"}}]}, "since/epoch only valid when first wait mode is text"),
            ):
                s, _, eb, _ = inst.req("POST", "/expect", body)
                assert s == 400 and sub in eb.get("error", ""), (sub, s, eb)

        runner.check("S4-L03", "/expect 基本等待→发送无行尾、超时不发、多步 state/text 混合与延迟、中途 epoch 409 附 step、17 组校验 400 零发送", t03_expect)

        # ================= T04 /send_keys =================
        def t04_send_keys():
            clear_peers()
            s, _, sk, _ = inst.req("POST", "/send_keys", {"board": "WA", "keys": "<up><a-x><c-c><nul>中", "char": "ZZ", "once": True, "interval": 0.02, "duration": 99})
            assert s == 200 and sk["token_count"] == 5 and sk["sent_count"] == 5 and sk["char"] == "<up><a-x><c-c><nul>中", sk
            wait_until(lambda: peer1.rxlen() >= 10, 3, "按键字节")
            time.sleep(0.05)
            got = peer1.drain()
            assert got == b"\x1b[A\x1bx\x03\x00\xe4\xb8\xad", got
            # char 回退、keys 优先
            clear_peers()
            s, _, sk, _ = inst.req("POST", "/send_keys", {"board": "WA", "char": "ab", "once": True, "interval": 0})
            assert s == 200 and sk["token_count"] == 2 and sk["sent_count"] == 2 and sk["char"] == "ab", sk
            wait_until(lambda: peer1.rxlen() >= 2, 3, "char ab")
            time.sleep(0.05)
            assert peer1.drain() == b"ab"
            clear_peers()
            s, _, sk, _ = inst.req("POST", "/send_keys", {"board": "WA", "keys": "A", "char": "B", "once": True})
            assert s == 200 and sk["sent_count"] == 1
            wait_until(lambda: peer1.rxlen() >= 1, 3, "keys A")
            time.sleep(0.05)
            assert peer1.drain() == b"A"
            # 循环时序
            clear_peers()
            t0 = time.time()
            s, _, sk, _ = inst.req("POST", "/send_keys", {"board": "WA", "keys": "ab", "once": False, "interval": 0.1, "duration": 0.35})
            el = time.time() - t0
            assert s == 200 and 2 <= sk["sent_count"] <= 7 and sk["token_count"] == 2 and el >= 0.28, (sk, el)
            wait_until(lambda: peer1.rxlen() >= sk["sent_count"], 3, "循环字节")
            time.sleep(0.05)
            got = peer1.drain()
            assert got == (b"ab" * (sk["sent_count"] // 2 + 1))[:sk["sent_count"]], got
            # duration=0 至少一轮
            clear_peers()
            s, _, sk, _ = inst.req("POST", "/send_keys", {"board": "WA", "keys": "<enter>", "once": False, "duration": 0, "interval": 0.1})
            assert s == 200 and sk["sent_count"] == 1, sk
            # 词法与限制
            clear_peers()
            for body, err in (
                ({"board": "WA"}, "char/keys is required"),
                ({"board": "WA", "keys": ""}, "char/keys is required"),
                ({"board": "WA", "keys": "a<bogus>c"}, "unknown key token: <bogus>"),
                ({"board": "WA", "keys": "a" * 129, "once": True}, "too many key tokens (max 128)"),
                ({"board": "WA", "keys": "a" * 300, "once": True}, "too many key tokens (max 128)"),
            ):
                s, _, eb, _ = inst.req("POST", "/send_keys", body)
                assert s == 400 and eb.get("error") == err, (err, s, eb)
            time.sleep(0.05)
            assert peer1.rxlen() == 0, "400 不得发送字节"
            # 128 token 恰好允许
            s, _, sk, _ = inst.req("POST", "/send_keys", {"board": "WA", "keys": "a" * 128, "once": True, "interval": 0})
            assert s == 200 and sk["token_count"] == 128 and sk["sent_count"] == 128, (s, sk.get("token_count"), sk.get("sent_count"))
            wait_until(lambda: peer1.rxlen() >= 128, 3, "128 tokens")
            time.sleep(0.05)
            assert peer1.drain() == b"a" * 128

        runner.check("S4-L04", "/send_keys 组合键/UTF-8 字节、keys 优先级、once/循环时序/duration=0、128 token/未知 token/截断 400 零发送", t04_send_keys)

        # ================= T05 事件时间线与脱敏 =================
        def t05_events():
            secret = "SECRET-EVT-7Q"
            inst.req("POST", "/command", {"board": "WA", "command": "echo " + secret}, sid="evt-agent-1")
            inst.req("POST", "/write", {"board": "WA", "data": secret}, sid="evt-agent-1")
            inst.req("POST", "/send_keys", {"board": "WA", "keys": secret, "once": True, "interval": 0}, sid="evt-agent-1")
            inst.req("POST", "/log/clear", {"board": "WA"}, sid="evt-agent-1")
            inst.req("POST", "/expect", {"board": "WA", "timeout_ms": 1000, "steps": [
                {"wait": {"mode": "text", "pattern": secret, "timeout_ms": 150}, "send": {"text": secret}}]}, sid="evt-agent-1")
            before, _ = events_raw()
            inst.req("POST", "/wait", {"board": "WA", "mode": "state", "target": "unknown", "timeout_ms": 1000}, sid="evt-wait")
            inst.req("GET", "/channel/stats?board=WA")
            inst.req("GET", "/status?board=WA")
            after, raw = events_raw()
            assert after["max_seq"] == before["max_seq"], (before["max_seq"], after["max_seq"])
            assert secret not in raw, "事件中出现请求哨兵"
            assert after["capacity"] == 2048 and "dropped_total" in after and "min_seq" in after and "max_seq" in after, after.keys()
            evs = after["events"]
            seqs = [e["seq"] for e in evs]
            assert seqs == sorted(seqs) and len(seqs) == len(set(seqs)), "seq 必须严格递增"
            def find(kind=None, op=None):
                for e in reversed(evs):
                    if (kind is None or e["kind"] == kind) and (op is None or e["op"] == op):
                        return e
                return None
            assert find(op="write") and find(op="command") and find(op="clear_log") and find(op="expect"), [e["op"] for e in evs[-20:]]
            assert find("lock", "lock.acquire") and find("lock", "lock.release") and find("lock", "lock.expire")
            assert find("state", "state.change") is not None, "缺少状态观察事件"
            for e in evs:
                for k in ("seq", "ts", "kind", "op", "channel", "actor", "method", "path", "status", "ok", "error", "duration_ms", "detail"):
                    assert k in e, (k, e)
            # expect 超时事件
            s, _, exev, _ = inst.req("GET", "/events?kind=http&op=expect&limit=50")
            timeout_ev = None
            for e in exev["events"]:
                if e["status"] == 200 and e["ok"] is False and e["error"] == "timed_out":
                    timeout_ev = e
            assert timeout_ev is not None, exev["events"][-3:]
            assert set(timeout_ev["detail"].keys()).issubset({"total_steps", "completed_steps", "failed_step", "timed_out"}), timeout_ev["detail"]
            assert timeout_ev["detail"].get("failed_step") == 1 and timeout_ev["detail"].get("timed_out") is True, timeout_ev["detail"]
            # 过滤与分页
            s, _, fl, _ = inst.req("GET", "/events?kind=lock&op=lock.acquire&channel=WA&session_id=owner-111&actor=agent&limit=10")
            assert s == 200 and len(fl["events"]) >= 1 and all(e["kind"] == "lock" and e["op"] == "lock.acquire" and e["channel"] == "WA" and e["actor"]["session_id"] == "owner-111" for e in fl["events"]), fl
            first = fl["events"][0]["seq"]
            s, _, pg, _ = inst.req("GET", f"/events?after_seq={first}&limit=1")
            assert s == 200 and len(pg["events"]) == 1 and pg["events"][0]["seq"] > first and pg["has_more"] is True and pg["next_after_seq"] == pg["events"][0]["seq"], pg
            s, _, tail, _ = inst.req("GET", f"/events?after_seq={after['max_seq']}")
            assert s == 200 and tail["events"] == [] and tail["has_more"] is False and tail["truncated"] is False, tail
            for q, err in (("limit=0", "invalid limit"), ("limit=501", "invalid limit"), ("limit=abc", "invalid limit"),
                           ("after_seq=-1", "invalid after_seq"), ("after_seq=abc", "invalid after_seq"),
                           ("kind=bogus", "invalid event kind"), ("actor=bogus", "invalid actor")):
                s, _, eb, _ = inst.req("GET", "/events?" + q)
                assert s == 400 and eb.get("error") == err, (q, s, eb)

        runner.check("S4-L05", "/events 脱敏、拒绝 /wait 与只读、seq 递增、expect 超时摘要、lock/state 事件、过滤分页与 400", t05_events)

        # ================= T06 /agent/exec 标记截取与超时 =================
        def t06_exec():
            clear_peers()
            done = threading.Event()

            def responder():
                deadline = time.time() + 6
                buf = b""
                while time.time() < deadline and not done.is_set():
                    if peer1.rxlen() > 0:
                        buf += peer1.drain()
                        m = re.search(rb"end_cmd_[0-9a-f]+_\d+", buf)
                        if m:
                            marker = m.group(0).decode()
                            text = buf.decode("utf-8", "replace")
                            cmd_echo = text.split("; echo ")[0].split("\r")[0].split("\n")[-1]
                            resp = f"{cmd_echo}; echo {marker}\r\nLinux test 6.6 #{2*3}\r\n{marker}\r\n".encode()
                            peer1.write(resp)
                            return
                    time.sleep(0.02)

            rt = threading.Thread(target=responder, daemon=True)
            rt.start()
            s, _, ex, _ = inst.req("POST", "/agent/exec", {"board": "WA", "command": "uname -a", "timeout": 5}, timeout=8)
            done.set()
            assert s == 200 and ex["timed_out"] is False and ex["marker"].startswith("end_cmd_") and ex["output"] == "Linux test 6.6 #6", (s, ex)
            assert ex["command"] == "uname -a" and ex["board"] == "WA" and ex["state"] in ("unknown", "shell", "uboot", "login", "password", "disconnected"), ex
            # 超时
            clear_peers()
            t0 = time.time()
            s, _, ex, _ = inst.req("POST", "/agent/exec", {"board": "WB", "command": "sleep 9", "timeout": 1}, timeout=6)
            assert s == 200 and ex["timed_out"] is True and 0.8 <= time.time() - t0 <= 2.5, (s, ex, time.time() - t0)
            # 空命令 400
            s, _, eb, _ = inst.req("POST", "/agent/exec", {"board": "WA", "command": ""})
            assert s == 400 and eb.get("error") == "command is required", (s, eb)

        runner.check("S4-L06", "/agent/exec 标记截取输出准确（跳过命令回显）、超时 timed_out、空命令 400", t06_exec)

        # ================= T07 /boards GET/POST =================
        def t07_boards():
            s, _, bl, _ = inst.req("GET", "/boards")
            assert s == 200 and bl["count"] >= 2 and any(b["name"] == "WA" for b in bl["boards"]), bl
            s, _, one, _ = inst.req("GET", "/boards?name=WA")
            assert s == 200 and one["name"] == "WA" and one.get("serial_device") == path1, one
            s, _, eb, _ = inst.req("GET", "/boards?name=NOPE")
            assert s == 404 and eb.get("error") == "channel not found", (s, eb)
            s, _, b, _ = inst.req("POST", "/boards", {"op": "add", "type": "board", "name": "S4_TMP", "serial_device": "/dev/ttyS98", "auto_open": False})
            assert s == 200 and b.get("ok") is True and b.get("replaced") is False, (s, b)
            s, _, b, _ = inst.req("POST", "/boards", {"op": "add", "type": "board", "name": "S4_TMP", "serial_device": "/dev/ttyS99", "auto_open": False})
            assert s == 200 and b.get("replaced") is True, (s, b)
            s, _, eb, _ = inst.req("POST", "/boards", {"op": "add", "type": "ssh", "name": "WA", "target_host": "1.2.3.4"})
            assert s == 409 and eb.get("error") == "name conflict across sections", (s, eb)
            s, _, eb, _ = inst.req("POST", "/boards", {"op": "add", "type": "bad", "name": "X"})
            assert s == 400, (s, eb)
            s, _, b, _ = inst.req("POST", "/boards", {"op": "set_buttons", "name": "WA", "buttons": [{"id": "b1", "label": "启动"}]})
            assert s == 200, (s, b)
            s, _, one, _ = inst.req("GET", "/boards?name=WA")
            assert len(one["buttons"]) == 1 and one["buttons"][0]["id"] == "b1", one
            s, _, eb, _ = inst.req("POST", "/boards", {"op": "set_buttons", "name": "WA", "buttons": [{"id": "b1"}, {"id": "b1"}]})
            assert s == 400, (s, eb)
            # 持锁删除 409；解锁后删除成功
            inst.req("POST", "/lock", {"board": "WA", "ttl_ms": 5000}, sid="bd-owner")
            s, _, eb, _ = inst.req("POST", "/boards", {"op": "delete", "name": "WA"})
            assert s == 409 and eb.get("error") == "channel busy", (s, eb)
            inst.req("POST", "/unlock", {"board": "WA"}, sid="bd-owner")
            s, _, b, _ = inst.req("POST", "/boards", {"op": "delete", "name": "S4_TMP"})
            assert s == 200 and b.get("deleted") is True, (s, b)
            s, _, eb, _ = inst.req("GET", "/boards?name=S4_TMP")
            assert s == 404, (s, eb)
            s, _, eb, _ = inst.req("POST", "/boards", {"op": "bogus", "name": "WA"})
            assert s == 400, (s, eb)

        runner.check("S4-L07", "/boards GET 列表/单查/404、add upsert/跨段 409、set_buttons、持锁 delete 409、删除与未知 op 400", t07_boards)

    finally:
        inst.stop()
        for pid in peer_pids:
            r.run(f"kill -TERM {pid} 2>/dev/null; true")
        for p in (peer1, peer2):
            if p:
                p.close()
        try:
            r.close()
        except Exception:
            pass
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())