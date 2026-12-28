"""测试文档缺口补充：并发上限、20 WS 客户端、SIGKILL 恢复、异常输入无 5xx。

运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_gap_linux.py
"""
from __future__ import annotations

import concurrent.futures
import json
import os
import random
import socket
import sys
import time
import http.client
import urllib.parse

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import OUTPUT_DIR, http_json, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s2_linux import Peer  # noqa: E402
from ws_client import WSClient  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-gap"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
PORT = 39085
PEER_PORT = 39393


class Inst:
    def __init__(self, r: Remote):
        self.r = r
        self.wd = REMOTE_RUN
        self.pid = None

    @property
    def base(self):
        return f"http://{self.r.cfg['host']}:{PORT}"

    def start(self):
        cmd = (f"cd '{self.wd}'; nohup '{REMOTE_BIN}' --work-dir '{self.wd}' --host 0.0.0.0 "
               f"--port {PORT} > '{self.wd}/manager.log' 2>&1 < /dev/null & echo $!")
        _, out, _ = self.r.run(cmd, timeout=15)
        self.pid = int(out.strip().splitlines()[-1])
        end = time.time() + 12
        while time.time() < end:
            try:
                s, _, b, _ = self.req("GET", "/health", timeout=2)
                if s == 200 and b.get("ok") is True:
                    return
            except Exception:
                pass
            time.sleep(0.1)
        raise AssertionError("manager 未就绪")

    def stop(self, sig="TERM"):
        if self.pid:
            self.r.run(f"kill -{sig} {self.pid} 2>/dev/null; true")
            time.sleep(0.5)
        self.pid = None

    def req(self, method, path, body=None, timeout=10, sid="gap"):
        return http_json(method, self.base + path, body=body,
                         headers={"X-Agent-Session": sid}, timeout=timeout)


def start_peer(r: Remote):
    path_file = f"{REMOTE_RUN}/peer.path"
    r.run(f"rm -f '{path_file}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {PEER_PORT} '{path_file}' "
           f"> '{REMOTE_RUN}/peer.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    end = time.time() + 8
    while time.time() < end:
        _, o, _ = r.run(f"cat '{path_file}' 2>/dev/null")
        if o.strip():
            return pid, o.strip(), Peer(r.cfg["host"], PEER_PORT)
        time.sleep(0.05)
    raise AssertionError("pty peer 未就绪")


def main() -> int:
    r = Remote(load_remote_config())
    runner = _Runner()
    inst = Inst(r)
    peer = None
    peer_pid = None
    try:
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
        r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"), f"{REMOTE_RUN}/pty_peer.py")
        peer_pid, path, peer = start_peer(r)
        inst.start()
        s, _, b, _ = inst.req("POST", "/config/full",
                              {"boards": {"WA": {"serial_device": path, "auto_open": True}}})
        assert s == 200 and b.get("ok") is True, (s, b)
        end = time.time() + 8
        while time.time() < end:
            if inst.req("GET", "/status?board=WA")[2].get("connected"):
                break
            time.sleep(0.05)
        assert inst.req("GET", "/status?board=WA")[2].get("connected") is True

        def t_wait_expect_caps():
            def call_wait(_):
                return inst.req("POST", "/wait", {"board": "WA", "mode": "text",
                                                  "pattern": "NEVER-GAP", "timeout_ms": 2500}, timeout=6)
            with concurrent.futures.ThreadPoolExecutor(max_workers=65) as ex:
                futs = [ex.submit(call_wait, i) for i in range(64)]
                time.sleep(0.35)
                s65, _, b65, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "text",
                                                            "pattern": "X", "timeout_ms": 500}, timeout=3)
                assert s65 == 429, (s65, b65)
                res = [f.result(timeout=8) for f in futs]
                assert all(x[0] in (200, 504) for x in res), [x[0] for x in res]

            def call_expect(_):
                return inst.req("POST", "/expect", {"board": "WA", "timeout_ms": 2500, "steps": [
                    {"wait": {"mode": "text", "pattern": "NEVER-EXP", "timeout_ms": 2500}}]}, timeout=6)
            with concurrent.futures.ThreadPoolExecutor(max_workers=33) as ex:
                futs = [ex.submit(call_expect, i) for i in range(32)]
                time.sleep(0.35)
                s33, _, b33, _ = inst.req("POST", "/expect", {"board": "WA", "timeout_ms": 500, "steps": [
                    {"wait": {"mode": "text", "pattern": "X", "timeout_ms": 500}}]}, timeout=3)
                assert s33 == 429, (s33, b33)
                res = [f.result(timeout=8) for f in futs]
                assert all(x[0] in (200, 504) for x in res), [x[0] for x in res]
            time.sleep(0.4)
            s, _, b, _ = inst.req("POST", "/wait", {"board": "WA", "mode": "state",
                                                    "target": "unknown", "timeout_ms": 150}, timeout=3)
            assert s in (200, 504), (s, b)

        runner.run("GAP-01", "64 并发 /wait 与 32 并发 /expect 上限：第 65/33 个立即 429，超时回收后可继续", t_wait_expect_caps)

        def t_ws20():
            clients = []
            try:
                for _ in range(20):
                    c = WSClient(r.cfg["host"], PORT, "/ws/log?board=WA", timeout=4)
                    assert c.accept_ok(), c.status
                    clients.append(c)
                marker = b"WSGAP20-LINE-20261229"
                peer.write(marker + b"\r\n")
                # 每个客户端应在日志推送中收到同一行（二进制或文本帧）
                got = 0
                for c in clients:
                    deadline = time.time() + 4
                    buf = b""
                    while time.time() < deadline and marker not in buf:
                        try:
                            op, payload = c.read_frame(timeout=max(0.1, deadline - time.time()))
                        except (socket.timeout, TimeoutError):
                            break
                        if op in (1, 2):
                            buf += payload
                        elif op == 8:
                            break
                    if marker in buf:
                        got += 1
                assert got == 20, f"20 个 WS 客户端中仅 {got} 个收到日志"
            finally:
                for c in clients:
                    try:
                        c.close()
                    except Exception:
                        pass

        runner.run("GAP-02", "20 个并发 /ws/log 客户端均收到同一通道新增日志且连接可清理", t_ws20)

        def t_crash_sigkill():
            old_pid = inst.pid
            inst.stop("KILL")
            assert inst.pid is None
            # 直接重启同一工作目录，验证配置仍可解析、通道自动恢复、健康正常
            inst.start()
            assert inst.pid and inst.pid != old_pid
            s, _, full, _ = inst.req("GET", "/config/full")
            assert s == 200 and "WA" in (full.get("boards") or {}), (s, full.get("boards"))
            end = time.time() + 8
            while time.time() < end:
                if inst.req("GET", "/status?board=WA")[2].get("connected"):
                    break
                time.sleep(0.05)
            st = inst.req("GET", "/status?board=WA")[2]
            assert st.get("connected") is True and st.get("log_disk_path"), st
            assert inst.req("GET", "/health")[0] == 200

        runner.run("GAP-03", "SIGKILL 强杀后同目录重启：配置无损坏、通道自动重连、磁盘日志字段/健康正常", t_crash_sigkill)

        def t_bad_inputs_no5xx():
            rnd = random.Random(20261229)
            paths = ["/write", "/boards", "/send_keys", "/wait", "/expect", "/tftp/upload?path=../x",
                     "/share/upload?path=../x", "/config/full", "/actions", "/agent/exec"]
            bad_status = []
            for i in range(240):
                path = paths[i % len(paths)]
                if i % 3 == 0:
                    raw = bytes(rnd.randrange(0, 256) for _ in range(rnd.randrange(0, 64)))
                    hdr = {"Content-Type": "application/json"}
                elif i % 3 == 1:
                    raw = json.dumps({"board": "../" + "x" * 100, "data": {"bad": [1, None]},
                                      "steps": [{"wait": {"mode": "text", "pattern": "x" * 300}}]}).encode()
                    hdr = {"Content-Type": "application/json"}
                else:
                    raw = json.dumps({"board": "WA", "timeout_ms": -1, "keys": "<bad>" * 100}).encode()
                    hdr = {"Content-Type": "application/json"}
                c = http.client.HTTPConnection(r.cfg["host"], PORT, timeout=4)
                try:
                    c.request("POST", path, body=raw, headers=hdr)
                    resp = c.getresponse()
                    resp.read()
                    if resp.status >= 500 or resp.status == 0:
                        bad_status.append((i, path, resp.status))
                except Exception as e:
                    bad_status.append((i, path, repr(e)))
                finally:
                    c.close()
            assert not bad_status, bad_status[:10]
            assert inst.req("GET", "/health")[0] == 200

        runner.run("GAP-04", "240 次畸形/恶意 JSON 与路径输入：无 5xx/断连，结束后健康正常", t_bad_inputs_no5xx)
    finally:
        try:
            inst.stop("TERM")
        except Exception:
            pass
        if peer_pid:
            r.run(f"kill -TERM {peer_pid} 2>/dev/null; true")
        if peer:
            try:
                peer.close()
            except Exception:
                pass
    return runner.finish()


class _Runner:
    def __init__(self):
        self.ok = 0
        self.fail = 0

    def run(self, cid, title, fn):
        try:
            fn()
            print(f"PASS {cid} {title}")
            self.ok += 1
        except Exception as e:
            print(f"FAIL {cid} {title}: {e!r}")
            self.fail += 1

    def finish(self):
        print(f"\n===== 测试文档缺口补充（并发上限/WS20/崩溃恢复/异常输入）: {self.ok}/{self.ok + self.fail} 通过, {self.fail} 失败 =====")
        return 0 if self.fail == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
