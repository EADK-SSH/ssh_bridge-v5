"""Linux 实机：用 Ubuntu 主机上的 v5 Manager 通过 SSH Link 连接真实公网 SSH demo 主机。

资源：
  ssh-demo-1  sshbridge.online:52222  demo / 12345678
  ssh-demo-2  sshbridge.online:52223  demo / 12345678
测试端口：Manager HTTP 39095（39xxx 测试段，不占用正式版 18081/2222 等）。

运行：
  ..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_ssh_demo_linux.py
"""
from __future__ import annotations

import base64
import os
import sys
import threading
import time
import uuid

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s9_linux import RemoteInst  # noqa: E402

REMOTE_ROOT = "/root/ssh-bridge-v5_work"
REMOTE_BIN = REMOTE_ROOT + "/ssh-demo-bin/ssh_bridge_manager"
BASE_RUN = REMOTE_ROOT + "/run-ssh-demo"
HTTP_PORT = 39095
SSH_HOST = "sshbridge.online"
SSH_USER = "demo"
SSH_PASS = "12345678"
TARGETS = (
    ("DEMO1", 52222, "ssh-demo-1"),
    ("DEMO2", 52223, "ssh-demo-2"),
)


def wait_until(cond, timeout=10.0, what="condition", step=0.1):
    end = time.time() + timeout
    last = None
    while time.time() < end:
        try:
            v = cond()
            if v:
                return v
        except Exception as e:  # noqa: BLE001
            last = e
        time.sleep(step)
    raise AssertionError(f"等待超时: {what} (last={last})")


def main() -> int:
    r = Remote(load_remote_config())
    runner = CaseRunner("SSH Link 真实公网 demo 主机（Linux 实机）")
    try:
        local_bin = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
        r.put(local_bin, REMOTE_BIN, mode=0o755)
        inst = RemoteInst(r, BASE_RUN, port=HTTP_PORT, exe=REMOTE_BIN)
        inst.stop()
        r.run(f"rm -rf '{BASE_RUN}'")
        inst.start()
        try:
            # ---------- 初始化配置：两条真实 SSH Link ----------
            s, _, full, _ = inst.req("GET", "/config/full")
            assert s == 200 and isinstance(full, dict) and "ssh" in full, (s, full)
            full["boards"] = {}
            full["inbound_ssh"] = {"enable": False, "port": 39622}
            full["discovery"] = {"enable": False, "port": 18071}
            full["ssh"] = {
                name: {
                    "target_host": SSH_HOST, "target_port": port,
                    "target_username": SSH_USER, "target_password": SSH_PASS,
                    "auto_open": True, "width": 100, "height": 30, "keepalive": 10,
                }
                for name, port, _ in TARGETS
            }
            s, _, res, _ = inst.req("POST", "/config/full", full)
            assert s == 200 and isinstance(res, dict) and res.get("ok") is True, (s, res)

            def wait_connected(name: str, timeout: float = 25.0) -> dict:
                def cond():
                    st = inst.req("GET", f"/status?link={name}")[2]
                    if isinstance(st, dict) and st.get("connected") is True:
                        return st
                    return None
                return wait_until(cond, timeout, f"{name} connected")

            def log_text(name: str) -> str:
                s, _, _, raw = inst.req("GET", f"/log?link={name}")
                assert s == 200, s
                return raw.decode("utf-8", "replace")

            def wait_log(name: str, sub: str, timeout: float = 8.0) -> str:
                def cond():
                    txt = log_text(name)
                    return txt if sub in txt else None
                return wait_until(cond, timeout, f"{name} log contains {sub!r}")

            def agent_exec(name: str, command: str, timeout_ms: int = 8000, sid: str | None = None) -> dict:
                s, _, ex, _ = inst.req("POST", "/agent/exec", {
                    "link": name, "command": command, "timeout": max(1.0, timeout_ms / 1000.0),
                }, sid=sid or tcsession("demo-exec"), timeout=20)
                assert s == 200 and isinstance(ex, dict), (s, ex)
                assert ex.get("timed_out") is False, (command, ex)
                return ex

            # ---------- D01 配置/自动连接/状态/统计 ----------
            def d01_connect_status():
                s, _, h, _ = inst.req("GET", "/health")
                assert s == 200 and h.get("ok") is True and h.get("http_port") == HTTP_PORT, h
                states = []
                for name, port, _ in TARGETS:
                    st = wait_connected(name, 25)
                    assert st.get("channel_type") == "link" and st.get("type") == "ssh", st
                    assert st.get("target_host") == SSH_HOST and st.get("target_port") == port, st
                    assert st.get("target_username") == SSH_USER and st.get("want_open") is True, st
                    s, _, ss, _ = inst.req("GET", f"/channel/stats?link={name}")
                    assert s == 200 and ss.get("connected") is True and ss.get("channel_type") == "link", ss
                    assert ss.get("serial") is None and isinstance(ss.get("ssh"), dict), ss
                    assert "auth_failures" in ss["ssh"] and "keepalive_failures" in ss["ssh"], ss
                    states.append((name, st, ss))
                s, _, allst, _ = inst.req("GET", "/status")
                names = {b.get("name") for b in allst.get("bridges", [])}
                assert {"DEMO1", "DEMO2"} <= names, names
                return states

            d01_state = {}
            def run_d01():
                d01_state["v"] = d01_connect_status()
            runner.check("DEMO-L01", "配置两条真实 SSH Link（sshbridge.online:52222/52223），自动连接、/status 与 /channel/stats 正确", run_d01)

            # ---------- D02 真实远程主机信息与 exec ----------
            def d02_real_exec():
                for name, port, hostname in TARGETS:
                    marker = f"DEMO_{name}_" + uuid.uuid4().hex[:6]
                    ex = agent_exec(name, f"echo {marker}; hostname; whoami")
                    out = ex.get("output", "")
                    assert marker in out and hostname in out and SSH_USER in out, (name, hostname, out[-600:])
                    # 串口专属接口对 Link 名称仍返回 serial channel required
                    s, _, eb, _ = inst.req("POST", "/serial/lines", {"board": name, "dtr": True})
                    assert s == 400 and eb.get("error") == "serial channel required", (s, eb)
            runner.check("DEMO-L02", "真实远程 exec：DEMO1=ssh-demo-1 / DEMO2=ssh-demo-2，hostname/whoami 均为远端结果", d02_real_exec)

            # ---------- D03 command_block / write / log ----------
            def d03_data_plane():
                for name, _, _ in TARGETS:
                    m1 = "CB_" + name + "_" + uuid.uuid4().hex[:6]
                    s, _, cb, _ = inst.req("POST", "/command_block", {
                        "link": name, "command": f"echo {m1}", "timeout": 2.0,
                    }, timeout=15)
                    assert s == 200 and m1 in cb.get("output", ""), (name, s, cb)
                    wait_log(name, m1)
                    m2 = "WR_" + name + "_" + uuid.uuid4().hex[:6]
                    s, _, b, _ = inst.req("POST", "/write", {"link": name, "data": f"echo {m2}\n"})
                    assert s == 202, (name, s, b)
                    wait_log(name, m2, 8)
                # 两条 Link 同时执行不同命令，结果不串流
                m1 = "PAR1_" + uuid.uuid4().hex[:6]
                m2 = "PAR2_" + uuid.uuid4().hex[:6]
                out = {}
                def run_one(k, cmd):
                    out[k] = agent_exec("DEMO1" if k == 1 else "DEMO2", cmd)
                th1 = threading.Thread(target=run_one, args=(1, f"sleep 0.3; echo {m1}; hostname"))
                th2 = threading.Thread(target=run_one, args=(2, f"sleep 0.3; echo {m2}; hostname"))
                th1.start(); th2.start(); th1.join(15); th2.join(15)
                assert m1 in out[1]["output"] and "ssh-demo-2" not in out[1]["output"], out[1]
                assert m2 in out[2]["output"] and "ssh-demo-1" not in out[2]["output"], out[2]
            runner.check("DEMO-L03", "/command_block、/write、/log 增量真实远端回显；两条 Link 并发 exec 输出不串流", d03_data_plane)

            # ---------- D04 resize / PTY size ----------
            def d04_resize():
                for name, _, _ in TARGETS:
                    s, _, st, _ = inst.req("POST", "/resize", {"link": name, "cols": 93, "rows": 27})
                    assert s == 200 and st.get("width") == 93 and st.get("height") == 27, (name, s, st)
                    time.sleep(0.3)
                    ex = agent_exec(name, "stty size")
                    assert "27 93" in ex.get("output", ""), (name, ex.get("output", "")[-300:])
                for body in ({"link": "DEMO1", "cols": 0, "rows": 24},
                             {"link": "DEMO1", "cols": 80},
                             {"link": "NOPE", "cols": 80, "rows": 24}):
                    s, _, eb, _ = inst.req("POST", "/resize", body)
                    assert s in (400, 404), (body, s, eb)
            runner.check("DEMO-L04", "/resize 改变真实远端 PTY 尺寸（stty size 读回 27 93），非法/未知 Link 拒绝", d04_resize)

            # ---------- D05 /agent/probe、state、wait、expect、send_keys ----------
            def d05_agent_control():
                s, _, pr, _ = inst.req("GET", "/agent/probe?link=DEMO1")
                assert s == 200 and pr.get("channel_type") == "link" and pr.get("type") == "ssh" and pr.get("connected") is True, pr
                s, _, st, _ = inst.req("GET", "/agent/state?link=DEMO2")
                assert s == 200 and st.get("board") == "DEMO2" and st.get("connected") is True, st
                m = "WAIT_DEMO_" + uuid.uuid4().hex[:6]
                s, _, rb, _ = inst.req("POST", "/command", {"link": "DEMO1", "command": f"sleep 0.5; echo {m}"})
                assert s == 202, (s, rb)
                s, _, w, _ = inst.req("POST", "/wait", {
                    "link": "DEMO1", "mode": "text", "pattern": m, "timeout_ms": 6000,
                }, timeout=15)
                assert s == 200 and w.get("matched") is True and w.get("timed_out") is False, w
                m2 = "EXP_DEMO_" + uuid.uuid4().hex[:6]
                s, _, ex, _ = inst.req("POST", "/expect", {
                    "link": "DEMO2", "timeout_ms": 8000, "steps": [
                        {"wait": {"mode": "state", "target": "shell", "timeout_ms": 4000},
                         "send": {"text": f"echo {m2}\n"}},
                        {"wait": {"mode": "text", "pattern": m2, "timeout_ms": 5000}},
                    ],
                }, timeout=15)
                assert s == 200 and ex.get("ok") is True and ex.get("completed_steps") == 2, (s, ex)
                m3 = "KEY_DEMO_" + uuid.uuid4().hex[:6]
                s, _, kb, _ = inst.req("POST", "/send_keys", {"link": "DEMO2", "keys": f"echo {m3}<enter>"})
                assert s == 200, (s, kb)
                wait_log("DEMO2", m3, 8)
            runner.check("DEMO-L05", "/agent/probe、/agent/state、/wait text、两步 /expect、/send_keys 在真实远端链路可用", d05_agent_control)

            # ---------- D06 /send_file raw + Agent 锁 ----------
            def d06_sendfile_and_lock():
                sid_a, sid_b = tcsession("demo-lk-a"), tcsession("demo-lk-b")
                fpath = "/tmp/sbv5_demo_raw_" + uuid.uuid4().hex[:8] + ".txt"
                mark = "RAWSF_" + uuid.uuid4().hex[:8]
                payload = f"cat > {fpath} <<'EOF'\n{mark}\nline-two\nEOF\n"
                s, _, b, _ = inst.req("POST", "/send_file", {
                    "link": "DEMO1", "protocol": "raw",
                    "base64": base64.b64encode(payload.encode()).decode(),
                })
                assert s == 200 and b.get("ok") is True and b.get("link", b.get("board")) == "DEMO1", (s, b)
                time.sleep(0.3)
                ex = agent_exec("DEMO1", f"cat {fpath}; rm -f {fpath}")
                assert mark in ex.get("output", "") and "line-two" in ex.get("output", ""), ex
                # Agent 锁：他人命令 423；无 SID 人手 write 放行；正确 SID 解锁
                s, _, lk, _ = inst.req("POST", "/lock", {"link": "DEMO2", "ttl_ms": 30000}, sid=sid_a)
                assert s == 200 and lk.get("held") is True and lk.get("board") == "DEMO2", (s, lk)
                try:
                    s, _, eb, _ = inst.req("POST", "/command", {"link": "DEMO2", "command": "echo blocked"}, sid=sid_b)
                    assert s == 423 and eb.get("error") == "agent_lock", (s, eb)
                    s, _, eb, _ = inst.req("POST", "/send_file", {"link": "DEMO2", "hex": "41", "protocol": "raw"}, sid=sid_b)
                    assert s == 423, (s, eb)
                    hm = "HUMAN_WRITE_" + uuid.uuid4().hex[:6]
                    s, _, wb, _ = inst.req("POST", "/write", {"link": "DEMO2", "data": f"echo {hm}\n"})
                    assert s == 202, (s, wb)
                    wait_log("DEMO2", hm, 8)
                    s, _, ub, _ = inst.req("POST", "/unlock", {"link": "DEMO2"}, sid=sid_b)
                    assert s == 423, (s, ub)
                finally:
                    s, _, ur, _ = inst.req("POST", "/unlock", {"link": "DEMO2"}, sid=sid_a)
                    assert s == 200 and ur.get("held") is False, (s, ur)
                am = "AFTER_UNLOCK_" + uuid.uuid4().hex[:6]
                s, _, cb, _ = inst.req("POST", "/command", {"link": "DEMO2", "command": f"echo {am}"}, sid=sid_b)
                assert s == 202, (s, cb)
                wait_log("DEMO2", am, 8)
            runner.check("DEMO-L06", "/send_file raw 在真实远端落盘回读；Agent 锁对 DEMO2 命令/发文件 423、无 SID write 放行、解锁恢复", d06_sendfile_and_lock)

            # ---------- D07 /reconnect 与重连后可用 ----------
            def d07_reconnect():
                st0 = inst.req("GET", "/status?link=DEMO1")[2]
                rc0 = int(st0.get("reconnect_count", 0))
                ep0 = st0.get("epoch", 0)
                s, _, st, _ = inst.req("POST", "/reconnect", {"link": "DEMO1"})
                assert s == 200, (s, st)
                wait_connected("DEMO1", 20)
                wait_until(lambda: int(inst.req("GET", "/status?link=DEMO1")[2].get("reconnect_count", 0)) > rc0,
                           8, "reconnect_count 增长")
                st = inst.req("GET", "/status?link=DEMO1")[2]
                assert st.get("epoch") == ep0 and st.get("connected") is True, st
                mark = "RECONNECT_" + uuid.uuid4().hex[:6]
                ex = agent_exec("DEMO1", f"echo {mark}; hostname")
                assert mark in ex.get("output", "") and "ssh-demo-1" in ex.get("output", ""), ex
            runner.check("DEMO-L07", "/reconnect 后 DEMO1 自动重连成功、epoch 不变、重连后 exec 仍返回 ssh-demo-1", d07_reconnect)

            # ---------- D08 WebSocket /ws/log?link= 真实推送 ----------
            def d08_ws_log():
                import socket as _socket
                host = r.cfg["host"]
                sk = _socket.create_connection((host, HTTP_PORT), timeout=5)
                try:
                    key = base64.b64encode(os.urandom(16)).decode()
                    reqs = (f"GET /ws/log?link=DEMO2 HTTP/1.1\r\nHost: {host}:{HTTP_PORT}\r\n"
                            f"Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {key}\r\n"
                            f"Sec-WebSocket-Version: 13\r\n\r\n")
                    sk.sendall(reqs.encode())
                    buf = b""
                    end = time.time() + 5
                    while b"\r\n\r\n" not in buf and time.time() < end:
                        buf += sk.recv(4096)
                    assert b"101 Switching Protocols" in buf, buf[:200]
                    mark = "WS_DEMO_" + uuid.uuid4().hex[:6]
                    s, _, b, _ = inst.req("POST", "/command", {"link": "DEMO2", "command": f"echo {mark}"})
                    assert s == 202, (s, b)
                    sk.settimeout(0.5)
                    end = time.time() + 8
                    while mark.encode() not in buf and time.time() < end:
                        try:
                            chunk = sk.recv(4096)
                            if not chunk:
                                break
                            buf += chunk
                        except _socket.timeout:
                            pass
                    assert mark.encode() in buf, f"WS 未推送远端日志: {buf[-300:]!r}"
                finally:
                    sk.close()
            runner.check("DEMO-L08", "/ws/log?link=DEMO2 WebSocket 升级 101 并推送真实远端命令输出", d08_ws_log)
        finally:
            inst.stop()
    finally:
        r.close()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())