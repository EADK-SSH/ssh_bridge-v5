"""S-6 Linux 实机验证（M5 共享入站 SSH 网关）。

运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_s6_linux.py
"""
from __future__ import annotations

import json
import logging
import os
import shutil
import socket
import sys
import threading
import time

import paramiko

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, mk_temp_dir, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402

logging.getLogger("paramiko").setLevel(logging.CRITICAL)

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s6"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
HTTP_PORT = 39097
INBOUND_PORT = 39622
PEER1_PORT = 18501
PEER2_PORT = 18502
SLOW_NOTICE = b"[output skipped: slow reader]\r\n"


class Inst:
    def __init__(self, r: Remote, wd_name: str = "wd-main", http_port: int = HTTP_PORT):
        self.r = r
        self.wd = f"{REMOTE_RUN}/{wd_name}"
        self.port = http_port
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
        raise AssertionError(f"远程实例 {self.wd} 未就绪: {last}")

    def stop(self) -> None:
        if not self.pid:
            return
        self.r.run(f"kill -TERM {self.pid} 2>/dev/null")
        for _ in range(50):
            _, out, _ = self.r.run(f"ps -p {self.pid} -o pid= 2>/dev/null | wc -l")
            if out.strip() == "0":
                break
            time.sleep(0.1)
        else:
            self.r.run(f"kill -KILL {self.pid} 2>/dev/null; true")
        self.pid = None

    def req(self, method: str, path: str, body=None, tc: str = "S6-L", timeout: float = 15):
        return http_json(method, self.base + path, body=body,
                         headers={"X-Agent-Session": tcsession(tc)}, timeout=timeout)

    def req_h(self, method: str, path: str, body=None, headers=None, timeout: float = 15):
        return http_json(method, self.base + path, body=body, headers=headers or {}, timeout=timeout)


class PeerLine:
    def __init__(self, host: str, port: int):
        self.sock = socket.create_connection((host, port), timeout=8)
        self.f = self.sock.makefile("rwb")
        self.lock = threading.Lock()

    def call(self, **req):
        with self.lock:
            self.f.write((json.dumps(req) + "\n").encode())
            self.f.flush()
            line = self.f.readline()
            if not line:
                raise RuntimeError("pty peer closed")
            return json.loads(line.decode())

    def drain(self) -> bytes:
        return bytes.fromhex(self.call(op="drain").get("hex", ""))

    def rxlen(self) -> int:
        return int(self.call(op="rxlen").get("len", 0))

    def write(self, data: bytes) -> None:
        r = self.call(op="write", hex=data.hex())
        if not r.get("ok"):
            raise AssertionError("peer write failed")

    def clear(self) -> None:
        self.call(op="clear")

    def close(self) -> None:
        try:
            self.sock.close()
        except OSError:
            pass


def wait_until(cond, timeout: float = 5.0, what: str = "condition"):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(0.03)
    raise AssertionError(f"等待超时: {what}")


def start_peer(r: Remote, name: str, port: int) -> tuple[int, str, PeerLine]:
    path_file = f"{REMOTE_RUN}/{name}.path"
    r.run(f"rm -f '{path_file}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {port} '{path_file}' "
           f"> '{REMOTE_RUN}/{name}.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    path = ""
    for _ in range(160):
        _, o, _ = r.run(f"cat '{path_file}' 2>/dev/null")
        if o.strip():
            path = o.strip()
            break
        time.sleep(0.05)
    if not path:
        _, log, _ = r.run(f"cat '{REMOTE_RUN}/{name}.log' 2>/dev/null")
        raise AssertionError(f"pty peer {name} 未就绪: {log}")
    return pid, path, PeerLine(r.cfg["host"], port)


def tcp_connectable(host: str, port: int, timeout: float = 0.6) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout):
            return True
    except OSError:
        return False


def ssh_connect(host: str, port: int, user: str, password: str | None = None,
                none_auth: bool = False) -> paramiko.Transport:
    t = paramiko.Transport((host, port))
    t.start_client(timeout=8)
    if none_auth:
        t.auth_none(user)
    else:
        t.auth_password(user, password or "")
    if not t.is_authenticated():
        raise AssertionError(f"SSH 认证未通过: {user}")
    return t


def close_quiet(t: paramiko.Transport | None, ch: paramiko.Channel | None = None) -> None:
    try:
        if ch is not None:
            ch.close()
    except Exception:  # noqa: BLE001
        pass
    try:
        if t is not None:
            t.close()
    except Exception:  # noqa: BLE001
        pass


def open_shell(t: paramiko.Transport, w: int = 120, h: int = 40, **kw) -> paramiko.Channel:
    ch = t.open_session(**kw)
    ch.get_pty(term="xterm", width=w, height=h)
    ch.invoke_shell()
    time.sleep(0.15)
    return ch


def ssh_recv_until(ch: paramiko.Channel, pred, timeout: float = 4.0, max_bytes: int = 2 << 20,
                   initial: bytes = b"") -> bytes:
    buf = bytearray(initial)
    end = time.time() + timeout
    ch.settimeout(0.15)
    while time.time() < end:
        if pred(bytes(buf)):
            return bytes(buf)
        try:
            d = ch.recv(65536)
        except socket.timeout:
            continue
        if not d:
            break
        buf.extend(d)
        if len(buf) > max_bytes:
            break
    if pred(bytes(buf)):
        return bytes(buf)
    raise AssertionError(f"SSH 未收到期望数据（已收 {len(buf)} 字节）: {bytes(buf[-300:])!r}")


def ssh_recv_drain(ch: paramiko.Channel, timeout: float = 4.0, idle: float = 0.25) -> bytes:
    buf = bytearray()
    end = time.time() + timeout
    last = time.time()
    ch.settimeout(0.1)
    while time.time() < end:
        try:
            d = ch.recv(65536)
        except socket.timeout:
            if buf and time.time() - last >= idle:
                break
            continue
        if not d:
            break
        buf.extend(d)
        last = time.time()
    return bytes(buf)


def main() -> int:
    cfg = load_remote_config()
    host = cfg["host"]
    r = Remote(cfg)
    runner = CaseRunner("S-6 linux 实机（M5 入站 SSH 网关）")
    inst = Inst(r)
    p1 = p2 = None
    pids: list[int] = []
    try:
        r.run("pkill -f '[s]sh_bridge_manager.*run-s6' 2>/dev/null; pkill -f '[p]ty_peer.py 1850' 2>/dev/null; true")
        time.sleep(0.2)
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
        for f in ("pty_peer.py",):
            r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), f), f"{REMOTE_RUN}/{f}")
        pid1, path1, p1 = start_peer(r, "peer1", PEER1_PORT)
        pid2, path2, p2 = start_peer(r, "peer2", PEER2_PORT)
        pids = [pid1, pid2]
        print(f"PTY 对端: SER_A={path1} SER_B={path2}")
        inst.start()

        def make_full(pw_a: str, default_pw: str) -> dict:
            return {
                "default": {"password": default_pw},
                "inbound_ssh": {"enable": True, "port": INBOUND_PORT},
                "boards": {
                    "SER_A": {"serial_device": path1, "auto_open": True, "password": pw_a,
                              "buffer_size": 65536},
                    "SER_B": {"serial_device": path2, "auto_open": True, "buffer_size": 65536},
                },
            }

        def apply_full(pw_a: str = "pa", default_pw: str = "defpass", tc: str = "S6-L-CFG"):
            s, _, b, _ = inst.req("POST", "/config/full", make_full(pw_a, default_pw), tc=tc)
            assert s == 200 and b.get("ok") is True, f"config/full: {s} {b}"

        apply_full()
        # inbound_ssh.port 按设计需重启生效：重启一次让 39622 测试端口真正监听（旧 2222 不再占用）
        inst.stop()
        inst.start()
        for nm in ("SER_A", "SER_B"):
            wait_until(lambda nm=nm: inst.req("GET", f"/status?board={nm}")[2].get("connected") is True,
                       6, f"{nm} 连接")

        # ---------- L01 启动/共享监听/健康暴露 ----------
        def l01_startup():
            s, _, h, _ = inst.req("GET", "/health")
            assert s == 200 and h["inbound_ssh_shared"] is True and h["inbound_ssh_port"] == INBOUND_PORT, h
            assert isinstance(h["host_ip"], str) and h["host_ip"], h
            s, _, basic, _ = inst.req("GET", "/config/basic")
            assert s == 200 and basic["inbound_ssh"] == {"enable": True, "port": INBOUND_PORT}, basic
            _, ss, _ = r.run("ss -ltnp 2>/dev/null | grep ':39622 ' || true")
            assert "pid=%d" % inst.pid in ss and "ssh_bridge_mana" in ss and "sshd" not in ss, ss
            # 同一端口接受两个不同通道（SER_A / SER_B）的 SSH 会话
            t1 = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            t2 = ssh_connect(host, INBOUND_PORT, "SER_B", "defpass")
            assert t1.is_authenticated() and t2.is_authenticated()
            close_quiet(t1)
            close_quiet(t2)
            # 进程自身监听，不依赖系统 sshd
            _, out, _ = r.run(f"ls -l /proc/{inst.pid}/fd 2>/dev/null | grep -c socket || true")
            assert int(out.strip() or "0") >= 1
            _, log, _ = r.run(f"head -5 '{inst.log}'")
            assert "入站 SSH 共享网关已启动" in log, log

        runner.check("S6-L01", "启动：/health 与 /config/basic 暴露共享网关；:39622 监听归属 Manager 自身；单端口接受 SER_A/SER_B 两通道", l01_startup)

        # ---------- L02 认证密码链/未知通道/失败次数 ----------
        def l02_auth_chain():
            # 通道密码优先于 default.password；SER_B 无通道密码回退 default.password
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            close_quiet(t)
            t = ssh_connect(host, INBOUND_PORT, "SER_B", "defpass")
            close_quiet(t)
            for user, wrong in (("SER_A", "defpass"), ("SER_B", "pa")):
                t = paramiko.Transport((host, INBOUND_PORT))
                t.start_client(timeout=8)
                try:
                    t.auth_password(user, wrong)
                    raise AssertionError(f"{user} 错误密码不应通过")
                except paramiko.AuthenticationException:
                    pass
                close_quiet(t)
            # 未知通道：拒绝并提示 unknown channel（真实 OpenSSH 验证见 L07；paramiko 至少认证失败且连接关闭）
            t = paramiko.Transport((host, INBOUND_PORT))
            t.start_client(timeout=8)
            try:
                t.auth_password("NOPE", "pa")
                raise AssertionError("未知通道不应通过")
            except paramiko.AuthenticationException:
                pass
            wait_until(lambda: not t.is_active(), 3, "未知通道连接应关闭")
            close_quiet(t)
            # 三次错误密码后断开
            t = paramiko.Transport((host, INBOUND_PORT))
            t.start_client(timeout=8)
            for _ in range(3):
                try:
                    t.auth_password("SER_A", "bad")
                except paramiko.AuthenticationException:
                    pass
                if not t.is_active():
                    break
            wait_until(lambda: not t.is_active(), 3, "三次错误密码应断开")
            close_quiet(t)
            # 两者都为空 → 免密（none 与 password 方法均通过）
            apply_full(pw_a="", default_pw="", tc="S6-L02")
            time.sleep(0.15)
            t = ssh_connect(host, INBOUND_PORT, "SER_A", none_auth=True)
            close_quiet(t)
            t = ssh_connect(host, INBOUND_PORT, "SER_B", none_auth=True)
            close_quiet(t)
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "any-pass")
            close_quiet(t)
            # 恢复密码链
            apply_full(tc="S6-L02R")
            time.sleep(0.15)
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            close_quiet(t)

        runner.check("S6-L02", "认证：通道密码→default.password→免密；未知通道拒绝并断开；错误密码 3 次断开", l02_auth_chain)

        # ---------- L03 shell 原始字节双向 + 与 HTTP/共享环一致 ----------
        def l03_shell_raw():
            p1.clear()
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch = open_shell(t)
            p1.clear()
            # 串口 → SSH：原样输出（含 ANSI、CRLF、中文）
            rx = b"\x1b[32mRX_OK\x1b[0m\r\n\xe4\xb8\xad\xe6\x96\x87\r\n"
            p1.write(rx)
            got = ssh_recv_until(ch, lambda b: rx in b, 4)
            assert rx in got, got
            # SSH 键入 → 串口：不重编码/不加行尾（含回车、方向键、Ctrl+C、中文）
            payload = b"echo IN_A\r\x1b[A\x1b[B\x03\xe4\xb8\xad\xe6\x96\x87"
            p1.clear()
            ch.sendall(payload)
            wait_until(lambda: p1.rxlen() >= len(payload), 3, "串口收到 SSH 键入")
            time.sleep(0.05)
            got = p1.drain()
            assert got == payload, f"SSH 输入字节不应改动: {got!r} != {payload!r}"
            # HTTP /write（无 SID 人类键入豁免）与 SSH 共享发送队列
            p1.clear()
            s, _, b, _ = inst.req_h("POST", "/write", {"board": "SER_A", "data": "HTTP_IN\r"})
            assert s == 202 and b.get("queued") is True, (s, b)
            wait_until(lambda: p1.rxlen() >= len(b"HTTP_IN\r"), 3, "串口收到 HTTP 键入")
            time.sleep(0.05)
            assert p1.drain() == b"HTTP_IN\r"
            # 共享环：对端输出同时出现在 SSH 与 HTTP 日志
            p1.write(b"FROM_PEER_6\r\n")
            got = ssh_recv_until(ch, lambda b: b"FROM_PEER_6" in b, 4)
            assert b"FROM_PEER_6" in got
            s, _, log, _ = inst.req("GET", "/log?board=SER_A")
            assert s == 200
            _, _, _, raw = inst.req("GET", "/log?board=SER_A")
            assert b"FROM_PEER_6" in raw, raw[-200:]
            close_quiet(t, ch)

        runner.check("S6-L03", "shell：串口→SSH 原样（ANSI/中文），SSH 键入→串口字节原样（回车/方向键/Ctrl+C/中文），HTTP 与 SSH 共享队列与日志", l03_shell_raw)

        # ---------- L04 新会话不回放 + 双会话独立游标共享输出 ----------
        def l04_sessions():
            p1.clear()
            t1 = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch1 = open_shell(t1)
            p1.write(b"HIST_BEFORE_S2\r\n")
            ssh_recv_until(ch1, lambda b: b"HIST_BEFORE_S2" in b, 4)
            close_quiet(t1, ch1)
            time.sleep(0.1)
            # 新会话不回放历史
            t2 = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch2 = open_shell(t2)
            p1.write(b"ONLY_AFTER_S2\r\n")
            got2 = ssh_recv_until(ch2, lambda b: b"ONLY_AFTER_S2" in b, 4)
            assert b"HIST_BEFORE_S2" not in got2, got2
            # 再开两会话并行：各自游标，都收到后续输出；后开的 C 不含此前 B1
            t3 = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch3 = open_shell(t3)
            p1.write(b"BROADCAST_B1\r\n")
            got2b = ssh_recv_until(ch2, lambda b: b"BROADCAST_B1" in b, 4)
            got3b = ssh_recv_until(ch3, lambda b: b"BROADCAST_B1" in b, 4)
            assert b"BROADCAST_B1" in got2b and b"BROADCAST_B1" in got3b
            assert b"ONLY_AFTER_S2" not in got3b, got3b
            p1.write(b"BROADCAST_B2\r\n")
            got2c = ssh_recv_until(ch2, lambda b: b"BROADCAST_B2" in b, 4, initial=got2b)
            got3c = ssh_recv_until(ch3, lambda b: b"BROADCAST_B2" in b, 4, initial=got3b)
            assert b"HIST_BEFORE_S2" not in got2c and b"BROADCAST_B2" in got2c
            assert b"BROADCAST_B2" in got3c and b"BROADCAST_B1" in got3c
            close_quiet(t2, ch2)
            close_quiet(t3, ch3)

        runner.check("S6-L04", "会话：新会话从当前 total 开始不回放历史；多会话共享输出、各自游标互不干扰", l04_sessions)

        # ---------- L05 exec 固定 2 秒 + 关闭仅 exec 会话 + 尺寸不被客户端改动 ----------
        def l05_exec_and_resize():
            p1.clear()
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch = t.open_session()
            t0 = time.time()
            ch.exec_command("uname -a")
            wait_until(lambda: p1.rxlen() >= len(b"uname -a\r"), 2, "exec 写入命令+CR")
            time.sleep(0.05)
            assert p1.drain() == b"uname -a\r"
            time.sleep(0.4)
            p1.write(b"Linux s6 6.6\r\n")
            out = ssh_recv_drain(ch, timeout=5, idle=0.3)
            status = ch.recv_exit_status()
            elapsed = time.time() - t0
            assert b"Linux s6 6.6" in out, out
            assert status == 0, status
            assert 1.7 <= elapsed <= 3.4, f"exec 应固定等待约 2 秒，实际 {elapsed:.2f}s"
            close_quiet(t, ch)
            # exec 不影响共享通道
            st = inst.req("GET", "/status?board=SER_A")[2]
            assert st["connected"] is True and st["running"] is True, st
            t2 = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch2 = t2.open_session()
            ch2.exec_command("noop")
            wait_until(lambda: p1.rxlen() >= len(b"noop\r"), 2, "exec2 写入")
            p1.drain()
            t0 = time.time()
            out2 = ssh_recv_drain(ch2, timeout=5, idle=0.3)
            status2 = ch2.recv_exit_status()
            el2 = time.time() - t0
            assert status2 == 0 and out2 == b"", (status2, out2)
            assert 1.2 <= el2 <= 3.0, f"无输出 exec 耗时应约 2s（此后计时)，实际 {el2:.2f}s"
            close_quiet(t2, ch2)
            # pty-req / window-change 不修改共享通道尺寸
            st0 = inst.req("GET", "/status?board=SER_A")[2]
            assert (st0["width"], st0["height"]) == (80, 24), st0
            t3 = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch3 = open_shell(t3, w=177, h=55)
            time.sleep(0.1)
            st1 = inst.req("GET", "/status?board=SER_A")[2]
            assert (st1["width"], st1["height"]) == (80, 24), "pty-req 不应修改共享尺寸"
            ch3.resize_pty(width=201, height=66)
            time.sleep(0.15)
            st2 = inst.req("GET", "/status?board=SER_A")[2]
            assert (st2["width"], st2["height"]) == (80, 24), "window-change 不应修改共享尺寸"
            close_quiet(t3, ch3)

        runner.check("S6-L05", "exec：发命令+CR、固定约 2 秒返回环增量、exit-status=0、仅关本会话不影响共享通道；pty-req/window-change 不改共享尺寸", l05_exec_and_resize)

        # ---------- L06 慢读者提示不断开 + 事件 + 锁不挡人工 SSH ----------
        def l06_slow_events_lock():
            # 事件：session.open/close protocol=ssh
            s, _, ev0, _ = inst.req("GET", "/events?limit=1")
            mx0 = ev0["max_seq"]
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch0 = open_shell(t)
            wait_until(lambda: any(e["kind"] == "session" and e["op"] == "session.open"
                                   and e["channel"] == "SER_A" and e["actor"]["type"] == "human"
                                   and e["detail"].get("protocol") == "ssh"
                                   for e in inst.req("GET", f"/events?after_seq={mx0}&limit=100")[2]["events"]),
                       3, "session.open 事件")
            close_quiet(t, ch0)
            wait_until(lambda: any(e["kind"] == "session" and e["op"] == "session.close"
                                   and e["channel"] == "SER_A" and e["detail"].get("protocol") == "ssh"
                                   for e in inst.req("GET", f"/events?after_seq={mx0}&limit=100")[2]["events"]),
                       3, "session.close 事件")
            # 锁只约束 Agent，不阻挡入站 SSH 人类键入
            p1.clear()
            s, _, lb, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_ms": 30000}, tc="S6-LOCK")
            assert s == 200 and lb.get("held") is True, (s, lb)
            sid = lb.get("session_id") or lb.get("holder", {}).get("session_id")
            assert sid, lb
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch = open_shell(t)
            ch.sendall(b"HUMAN_LOCK_BYPASS\r")
            wait_until(lambda: p1.rxlen() >= len(b"HUMAN_LOCK_BYPASS\r"), 3, "持锁时 SSH 人类输入应到达串口")
            time.sleep(0.05)
            assert p1.drain() == b"HUMAN_LOCK_BYPASS\r"
            s, _, sb, _ = inst.req("GET", "/status?board=SER_A")
            assert sb["agent_lock"] and sb["agent_lock"]["held"] is True, sb["agent_lock"]
            close_quiet(t, ch)
            s, _, ub, _ = inst.req_h("POST", "/unlock", {"board": "SER_A"}, headers={"X-Agent-Session": sid})
            assert s == 200, (s, ub)
            # 慢读者：客户端初始窗口 4096 且暂不 recv，串口灌入 > 环容量，恢复读后出现跳过提示并继续
            p1.clear()
            t = ssh_connect(host, INBOUND_PORT, "SER_A", "pa")
            ch = t.open_session(window_size=4096, max_packet_size=2048)
            ch.get_pty(term="xterm", width=80, height=24)
            ch.invoke_shell()
            time.sleep(0.2)
            p1.clear()
            chunk = b"SLOW-A-0123456789abcdefghijklmnopqrstuvwxyz-" * 160  # 8000 字节
            for i in range(24):
                p1.write(chunk)
            p1.write(b"TAILMARK_END_6\r\n")
            time.sleep(0.5)
            got = ssh_recv_drain(ch, timeout=6, idle=0.4)
            assert SLOW_NOTICE in got, f"未出现慢读者提示（len={len(got)}）: {got[:200]!r}"
            assert b"TAILMARK_END_6" in got, f"慢读者后续数据未送达（len={len(got)}）"
            assert t.is_active() and not ch.closed, "慢读者不应被断开"
            # 仍可输入
            ch.sendall(b"AFTER_SLOW\r")
            wait_until(lambda: p1.rxlen() >= len(b"AFTER_SLOW\r"), 3, "慢读者后仍可写入")
            time.sleep(0.05)
            assert p1.drain() == b"AFTER_SLOW\r"
            close_quiet(t, ch)
            # 会话事件不泄漏密码
            s, _, all_ev, _ = inst.req("GET", f"/events?after_seq={mx0}&limit=200")
            raw_ev = json.dumps(all_ev, ensure_ascii=False)
            assert '"pa"' not in raw_ev.replace('"pass"', '') and "defpass" not in raw_ev, "事件不应含密码"
            assert all(e["detail"].get("protocol") != "ssh" or "password" not in e["detail"] for e in all_ev["events"])

        runner.check("S6-L06", "慢读者：跳过提示+后续数据+不断开；事件 session.open/close protocol=ssh 无密码；Agent 持锁不挡入站 SSH 人类输入", l06_slow_events_lock)

        # ---------- L07 真实 OpenSSH + 端口/开关重启生效 + 未知通道提示 ----------
        def l07_openssh_and_ports():
            nonlocal inst
            apply_full(pw_a="pa", default_pw="defpass", tc="S6-L07")
            wait_until(lambda: inst.req("GET", "/status?board=SER_A")[2].get("connected") is True, 5, "SER_A 连接")
            # 真实 OpenSSH 9.3 客户端：exec 输出注入
            p1.clear()
            d = mk_temp_dir("sbv5-s6-")
            try:
                sh = os.path.join(d, "s6_openssh.sh")
                inject_py = os.path.join(d, "s6_inject.py")
                with open(inject_py, "w", encoding="utf-8") as f:
                    f.write("import json,socket,sys\n"
                            "s=socket.create_connection(('127.0.0.1', int(sys.argv[1])), timeout=5)\n"
                            "s.sendall((json.dumps({'op':'write','hex':sys.argv[2]})+'\\n').encode())\n"
                            "print(s.recv(65536).decode())\n")
                hex_out = b"OPENSSH_EXEC_OK\r\n".hex()
                with open(sh, "w", encoding="utf-8", newline="\n") as f:
                    f.write("#!/bin/bash\n"
                            "set -u\n"
                            "cat > /tmp/s6_ask.sh <<'EOF'\n"
                            "#!/bin/sh\n"
                            "echo pa\n"
                            "EOF\n"
                            "chmod +x /tmp/s6_ask.sh\n"
                            "export SSH_ASKPASS=/tmp/s6_ask.sh SSH_ASKPASS_REQUIRE=force DISPLAY=:0\n"
                            f"( sleep 0.8; for i in 1 2 3 4 5 6 7 8; do python3 '{r.rewrite(REMOTE_RUN)}/s6_inject.py' {PEER1_PORT} {hex_out} >/dev/null 2>&1; sleep 0.25; done ) &\n"
                            "t0=$(date +%s%N)\n"
                            "ssh -tt -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "
                            "-o PreferredAuthentications=password -o PubkeyAuthentication=no "
                            "-p 39622 SER_A@127.0.0.1 'uname -a' < /dev/null 2>&1\n"
                            "rc=$?\n"
                            "t1=$(date +%s%N)\n"
                            "echo \"OPENSSH_RC=$rc ELAPSED_MS=$(( (t1-t0)/1000000 ))\"\n"
                            "echo '---UNKNOWN---'\n"
                            "setsid -w ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "
                            "-o PreferredAuthentications=password -o PubkeyAuthentication=no "
                            "-p 39622 NOPE@127.0.0.1 true < /dev/null 2>&1\n"
                            "echo \"UNKNOWN_RC=$?\"\n")
                r.put(inject_py, f"{REMOTE_RUN}/s6_inject.py")
                r.put(sh, f"{REMOTE_RUN}/s6_openssh.sh")
                rc, out, err = r.run(f"bash '{REMOTE_RUN}/s6_openssh.sh'", timeout=25)
                assert rc == 0, (rc, out, err)
                assert "OPENSSH_EXEC_OK" in out, out
                assert "OPENSSH_RC=0" in out, out
                import re
                m = re.search(r"ELAPSED_MS=(\d+)", out)
                assert m and 1700 <= int(m.group(1)) <= 5000, out
                assert "unknown channel: NOPE" in out, out
                assert "UNKNOWN_RC=255" in out, out
            finally:
                shutil.rmtree(d, ignore_errors=True)
            # inbound 端口修改需重启：运行期旧端口继续服务
            s, _, rb, _ = inst.req("POST", "/config/basic", {"inbound_ssh": {"enable": True, "port": 39623}}, tc="S6-L07")
            assert s == 200 and "inbound_ssh.port" in rb.get("restart_required", []) and "重启" in rb.get("reload_hint", ""), rb
            assert tcp_connectable(host, INBOUND_PORT), "改端口后运行期旧端口应继续服务"
            inst.stop()
            wait_until(lambda: not tcp_connectable(host, INBOUND_PORT, 0.3), 3, "停止后 39622 应释放")
            inst.start()
            assert tcp_connectable(host, 39623), "重启后应监听新端口 39623"
            assert not tcp_connectable(host, INBOUND_PORT, 0.3), "重启后旧端口 39622 应关闭"
            _, ss, _ = r.run("ss -ltnp 2>/dev/null | grep ':39623 ' || true")
            assert "pid=%d" % inst.pid in ss and "ssh_bridge_mana" in ss, ss
            t = ssh_connect(host, 39623, "SER_A", "pa")
            close_quiet(t)
            # 禁用后重启：不监听
            s, _, rb, _ = inst.req("POST", "/config/basic", {"inbound_ssh": {"enable": False, "port": 39624}}, tc="S6-L07")
            assert s == 200 and "inbound_ssh.port" in rb.get("restart_required", []), rb
            assert tcp_connectable(host, 39623), "禁用后运行期旧端口应继续服务直至重启"
            inst.stop()
            wait_until(lambda: not tcp_connectable(host, 39623, 0.3), 3, "停止后 39623 应释放")
            inst.start()
            assert not tcp_connectable(host, 39624, 0.3), "enable=false 重启后不应监听"
            assert not tcp_connectable(host, 39623, 0.3), "旧端口不应恢复"
            s, _, h, _ = inst.req("GET", "/health")
            assert s == 200 and h["ok"] is True and h["inbound_ssh_port"] == 39624, h

        runner.check("S6-L07", "独立实现：真实 OpenSSH exec 成功（约 2s）且未知通道提示 unknown channel；改端口/禁用重启生效、旧端口释放", l07_openssh_and_ports)

    finally:
        try:
            inst.stop()
        except Exception:  # noqa: BLE001
            pass
        for pid in pids:
            r.run(f"kill -TERM {pid} 2>/dev/null; true")
        for p in (p1, p2):
            if p:
                p.close()
        try:
            r.close()
        except Exception:  # noqa: BLE001
            pass
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())


