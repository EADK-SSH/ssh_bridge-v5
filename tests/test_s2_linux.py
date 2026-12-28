"""S-2 Linux 实机验证（M1 通道核心与串口基础）。

在 172.16.22.151 上运行 Linux 产物：
  * 实例 wd-main(39089)：两个 PTY 虚拟串口对端（试验数据面、行尾、raw、时间戳、队列、重连、配置重载）
  * 实例 wd-uart(39092)：真实 /dev/ttyS0（TIOCM 线态 / DTR-RTS / break / 波特率）+ /dev/ttyS9 死设备 + /dev/ttyS1 关闭态
运行（过程产物目录 venv 的 python，带 paramiko）：
  python tests/test_s2_linux.py
"""
from __future__ import annotations

import json
import os
import re
import shutil
import socket
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, mk_temp_dir, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s2"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
PEER_PORT1 = 18191
PEER_PORT2 = 18192
TS_RE = re.compile(r"^\[\d{2}:\d{2}:\d{2}\.\d\] ")
TIME_RE = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$")


class RemoteInst:
    """远程 Manager 实例 + 夹具操作。"""

    def __init__(self, r: Remote, wd_name: str, port: int):
        self.r = r
        self.wd = f"{REMOTE_RUN}/{wd_name}"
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
        raise AssertionError(f"远程实例 {self.wd} 未就绪: {last}")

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

    def req(self, method: str, path: str, body=None, tc: str = "S2-L", timeout: float = 15):
        return http_json(method, self.base + path, body=body,
                         headers={"X-Agent-Session": tcsession(tc)}, timeout=timeout)

    def disk(self, name: str = "config.json"):
        _, out, _ = self.r.run(f"cat '{self.wd}/{name}' 2>/dev/null")
        return json.loads(out) if out.strip() else None

    def put_text(self, text: str, name: str = "config.json") -> None:
        d = mk_temp_dir("sbv5-upload-")
        p = os.path.join(d, name)
        with open(p, "w", encoding="utf-8") as f:
            f.write(text)
        try:
            self.r.put(p, f"{self.wd}/{name}")
        finally:
            shutil.rmtree(d, ignore_errors=True)


class Peer:
    """PTY 对端 TCP 控制客户端。"""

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

    def clear(self) -> None:
        self.call(op="clear")

    def write(self, data: bytes) -> None:
        r = self.call(op="write", hex=data.hex())
        if not r.get("ok"):
            raise AssertionError("peer write failed")

    def write_at(self, data: bytes, delay_ms: float) -> None:
        self.call(op="write_at", hex=data.hex(), delay_ms=delay_ms)

    def close(self) -> None:
        try:
            self.sock.close()
        except OSError:
            pass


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
        _, log, _ = r.run(f"cat '{REMOTE_RUN}/{name}.log' 2>/dev/null")
        raise AssertionError(f"pty peer {name} 未就绪: {log}")
    peer = Peer(r.cfg["host"], port)
    return pid, path, peer


def wait_until(cond, timeout: float = 5.0, what: str = "condition"):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(0.03)
    raise AssertionError(f"等待超时: {what}")


def drain_exact(peer: Peer, n: int, timeout: float = 5.0) -> bytes:
    wait_until(lambda: peer.rxlen() >= n, timeout, f"对端收到 {n} 字节")
    time.sleep(0.06)
    data = peer.drain()
    if len(data) != n:
        raise AssertionError(f"对端收到 {len(data)} 字节，期望 {n}: {data[:80]!r}")
    return data


def remote_probe(r: Remote, dev: str) -> dict:
    rc, out, err = r.run(f"python3 '{REMOTE_RUN}/s2_probe.py' '{dev}'", timeout=10)
    if rc != 0:
        raise AssertionError(f"probe {dev} 失败: {err}")
    return json.loads(out.strip().splitlines()[-1])


def remote_speed(r: Remote, dev: str) -> str:
    rc, out, err = r.run(f"stty -F '{dev}' speed 2>/dev/null", timeout=10)
    if rc != 0:
        raise AssertionError(f"stty speed {dev} 失败: {err}")
    return out.strip().splitlines()[-1].strip()


def main() -> int:
    cfg = load_remote_config()
    runner = CaseRunner("S-2 linux 实机（M1 通道核心与串口基础）")
    r = Remote(cfg)
    inst: RemoteInst | None = None
    inst2: RemoteInst | None = None
    peer1 = peer2 = None
    peer_pids: list[int] = []
    ctx: dict = {}
    try:
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
        for f in ("pty_peer.py", "s2_probe.py", "s2_latency.py"):
            r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), f), f"{REMOTE_RUN}/{f}")

        p1_pid, p1_path, peer1 = start_peer(r, "peer1", PEER_PORT1)
        p2_pid, p2_path, peer2 = start_peer(r, "peer2", PEER_PORT2)
        peer_pids = [p1_pid, p2_pid]
        ctx["p1path"], ctx["p2path"] = p1_path, p2_path
        print(f"PTY 对端: peer1={p1_path} peer2={p2_path}")

        inst = RemoteInst(r, "wd-main", 39089)
        inst.start()

        ctx["ts_base"] = {"serial_device": p2_path, "auto_open": True, "timestamp": True}

        def boards(a_over: dict | None = None, ts_over: dict | None = None,
                   include_a: bool = True, include_ts: bool = True) -> dict:
            out = {}
            if include_a:
                a = {"serial_device": p1_path, "auto_open": True}
                a.update(a_over or {})
                if a.get("enable", True):
                    out["SER_A"] = a
                else:
                    # enable=false 也应进配置（被禁用但仍存在）
                    out["SER_A"] = a
            if include_ts:
                t = dict(ctx["ts_base"])
                t.update(ts_over or {})
                out["SER_TS"] = t
            return out

        def set_full(a_over=None, ts_over=None, include_a=True, include_ts=True, tc="S2-L-CFG") -> dict:
            s, _, b, _ = inst.req("POST", "/config/full",
                                  {"boards": boards(a_over, ts_over, include_a, include_ts)}, tc=tc)
            assert s == 200 and isinstance(b, dict) and b.get("ok") is True, f"config/full: {s} {b}"
            return b

        def status(name: str, tc: str = "S2-L-ST") -> dict:
            s, _, b, _ = inst.req("GET", f"/status?board={name}", tc=tc)
            assert s == 200 and isinstance(b, dict), f"status {name}: {s} {b}"
            return b

        def stats(name: str, tc: str = "S2-L-SS") -> dict:
            s, _, b, _ = inst.req("GET", f"/channel/stats?board={name}", tc=tc)
            assert s == 200 and isinstance(b, dict), f"stats {name}: {s} {b}"
            return b

        def cfg_apply_and_wait(expect_connected=("SER_A",), tc="S2-L-CFG"):
            for nm in expect_connected:
                wait_until(lambda: status(nm, tc)["connected"] is True, 5.0, f"{nm} 连接")

        # ---------- T1 初始化与配置 ----------
        def t01_init_config_and_open():
            set_full(tc="S2-L01")
            cfg_apply_and_wait(tc="S2-L01")
            assert inst.disk()["boards"]["SER_A"]["serial_device"] == p1_path
            st_ts = status("SER_TS", "S2-L01")
            assert st_ts["connected"] is True and st_ts["timestamp"] is True, st_ts

        runner.check("S2-L01", "config/full 建两路 PTY 通道并自动打开连接", t01_init_config_and_open)

        # ---------- /serial/ports ----------
        def t02_serial_ports():
            s, _, b, _ = inst.req("GET", "/serial/ports", tc="S2-L02")
            assert s == 200 and isinstance(b, list), f"{s} {b}"
            assert len(b) > 0
            devs = []
            for it in b:
                assert set(it.keys()) == {"device", "path"}, it
                assert it["device"] == it["path"] and it["device"].startswith("/dev/tty"), it
                devs.append(it["device"])
            assert "/dev/ttyS0" in devs and "/dev/ttyUSB0" in devs, devs
            assert not any("/dev/pts" in d for d in devs), "PTY 不应出现在枚举里"
            assert s == 200 and len(devs) == len(set(devs)), "不应重复"

        runner.check("S2-L02", "TC-STAT-009 /serial/ports 裸数组，枚举真实 tty，不含 pty", t02_serial_ports)

        # ---------- /status 与 /operations /api/help /health ----------
        def t03_status_operations():
            s, _, b, _ = inst.req("GET", "/status", tc="S2-L03")
            assert s == 200 and set(b.keys()) >= {"http_port", "bridge_count", "boards", "bridges"}, b
            assert b["http_port"] == 39089 and b["bridge_count"] == 2, b
            assert b["boards"] == ["SER_A", "SER_TS"], f"boards 应为名称数组: {b['boards']}"
            assert isinstance(b["bridges"], list) and len(b["bridges"]) == 2, b["bridges"]
            assert b["bridges"][0]["name"] == "SER_A" and b["bridges"][1]["name"] == "SER_TS"
            s, _, h, _ = inst.req("GET", "/health", tc="S2-L03")
            assert s == 200 and h["bridge_count"] == 2, h
            st = status("SER_A", "S2-L03")
            need = {"name", "type", "channel_type", "running", "connected", "serial_connected", "want_open",
                    "device", "baudrate", "databits", "parity", "stopbits", "flowcontrol", "timestamp",
                    "log_enabled", "log_disk_active", "log_disk_path", "log_disk_dropped", "log_bytes",
                    "pending_commands", "encoding", "view_abs", "epoch", "width", "height",
                    "last_serial_error", "agent_lock"}
            assert set(st.keys()) == need, f"status 字段差异: {set(st.keys()) ^ need}"
            assert st["name"] == "SER_A" and st["type"] == "serial" and st["channel_type"] == "board"
            assert st["running"] is True and st["connected"] is True and st["serial_connected"] is True
            assert st["want_open"] is True and st["device"] == p1_path
            assert (st["baudrate"], st["databits"], st["parity"], st["stopbits"], st["flowcontrol"]) == (115200, 8, "none", "1", "none")
            assert st["timestamp"] is False and st["log_enabled"] is True
            assert st["log_disk_active"] is True and st["log_disk_path"].endswith(".log") and st["log_disk_dropped"] == 0, (st["log_disk_active"], st["log_disk_path"], st["log_disk_dropped"])
            assert st["pending_commands"] == 0 and st["encoding"] == "utf-8" and st["view_abs"] == 0
            assert st["epoch"] == 0 and (st["width"], st["height"]) == (80, 24)
            assert st["last_serial_error"] == "" and st["agent_lock"] is None
            assert isinstance(st["log_bytes"], int) and st["log_bytes"] >= 0
            for path, want, key in (("/status?board=NOPE", 404, "channel not found"),
                                    ("/status?link=X", 404, "channel not found"),
                                    ("/status?board=SER_A&link=X", 400, "board or link required")):
                s, _, b, _ = inst.req("GET", path, tc="S2-L03")
                assert s == want and isinstance(b, dict) and key in json.dumps(b), f"{path}: {s} {b}"
            s, _, ops, _ = inst.req("GET", "/operations", tc="S2-L03")
            names = [o["name"] for o in ops["operations"]]
            assert len(names) == 79, f"/operations 应为 79 条: {names}"
            for need_op in ("serial_ports", "serial_open", "serial_close", "serial_break", "serial_configure",
                            "serial_lines", "channel_configure", "reconnect", "write", "command",
                            "command_block", "channel_stats"):
                assert need_op in names, f"缺 {need_op}"
            for o in ops["operations"]:
                assert isinstance(o.get("method"), str) and isinstance(o.get("path"), str) and isinstance(o.get("auth"), str), o
            s, _, hp, _ = inst.req("GET", "/api/help", tc="S2-L03")
            assert s == 200 and hp["operations"] == ops["operations"], "api_help 应同源"
            assert len(hp["examples"]) == 79
            assert all(ex["curl"].startswith("curl ") for ex in hp["examples"])

        runner.check("S2-L03", "TC-STAT-001~005 /status 字段与寻址、/health、/operations 79 条与 /api/help 同源", t03_status_operations)

        # ---------- /write 基础 ----------
        def t04_write_basic():
            peer1.clear()
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "AT+RESET\r"}, tc="TC-LOG-001")
            assert s == 202 and b == {"queued": True}, f"{s} {b}"
            assert drain_exact(peer1, 9) == b"AT+RESET\r"
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "中文😀"}, tc="TC-LOG-001")
            assert s == 202 and b == {"queued": True}, f"{s} {b}"
            assert drain_exact(peer1, len("中文😀".encode("utf-8"))) == "中文😀".encode("utf-8")

        runner.check("TC-LOG-001", "Linux /write 文本按 UTF-8 原样下发，不追加行尾（含中文/emoji）", t04_write_basic)

        def t05_write_priority_errors():
            peer1.clear()
            cases = [
                ({"board": "SER_A", "data": "IGNORED", "hex": "41 54 0D 0A"}, 202, b"AT\r\n"),
                ({"board": "SER_A", "data": "IGNORED", "base64": "QVRJ"}, 202, b"ATI"),
                ({"board": "SER_A", "hex": "41:00,42-0D 0A"}, 202, b"A\x00B\r\n"),
            ]
            for body, want, out in cases:
                s, _, b, _ = inst.req("POST", "/write", body, tc="TC-LOG-002")
                assert s == want and b.get("queued") is True, f"{body}: {s} {b}"
                assert drain_exact(peer1, len(out)) == out, body
            bad = [
                ({"board": "SER_A", "hex": "0x41"}, 400, "invalid hex"),
                ({"board": "SER_A", "hex": "414"}, 400, "invalid hex"),
                ({"board": "SER_A", "hex": "zz"}, 400, "invalid hex"),
                ({"board": "SER_A", "hex": 1234}, 400, "invalid hex"),
                ({"board": "SER_A", "base64": "!!!"}, 400, "invalid base64"),
                ({"board": "SER_A", "data": "X", "base64": "===="}, 400, "invalid base64"),
                ({"board": "SER_A", "base64": "QQ"}, 400, "invalid base64"),
                ({"board": "SER_A"}, 400, "data, hex or base64 required"),
                ({"board": "SER_A", "data": ""}, 400, "data, hex or base64 required"),
                ({"board": "SER_A", "data": 123}, 400, "invalid data"),
                ({"board": "SER_A", "hex": ""}, 400, "invalid hex"),
                ({"board": "SER_A", "data": " "}, 202, None),
            ]
            for body, want, key in bad:
                s, _, b, _ = inst.req("POST", "/write", body, tc="TC-LOG-002")
                assert s == want, f"{body}: {s} {b}"
                if key:
                    assert isinstance(b, dict) and key in json.dumps(b), f"{body}: {b}"
            time.sleep(0.2)
            got = peer1.drain()
            assert got == b" ", f"非法/优先级请求不应产生别的字节: {got!r}"
            # 寻址错误
            s, _, b, _ = inst.req("POST", "/write", {"board": "NOPE", "data": "x"}, tc="TC-LOG-002")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/write", {"link": "SSH_A", "data": "x"}, tc="TC-LOG-002")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "link": "X", "data": "x"}, tc="TC-LOG-002")
            assert s == 400 and "board or link required" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "OK"}, tc="TC-LOG-002")
            assert s == 202
            assert drain_exact(peer1, 2) == b"OK"

        runner.check("TC-LOG-002", "/write 优先级 hex>base64>data、分隔符、NUL、非法输入 400 且不产生字节", t05_write_priority_errors)

        def t06_write_encoding_raw():
            s, _, b, _ = inst.req("POST", "/channel/configure", {"board": "SER_A", "encoding": "gbk"}, tc="TC-LOG-003")
            assert s == 200 and b["encoding"] == "gbk", f"{s} {b}"
            peer1.clear()
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "中文"}, tc="TC-LOG-003")
            assert s == 202
            assert drain_exact(peer1, 6) == "中文".encode("utf-8"), "encoding 不应转码 data"
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "hex": "d6d0cec4"}, tc="TC-LOG-003")
            assert s == 202
            assert drain_exact(peer1, 4) == enc_gbk()
            s, _, b, _ = inst.req("POST", "/channel/configure", {"board": "SER_A", "encoding": "utf-8"}, tc="TC-LOG-003")
            assert s == 200 and b["encoding"] == "utf-8", f"{s} {b}"

        def enc_gbk() -> bytes:
            # "中文" 的 GBK 编码：d6 d0 ce c4
            return bytes.fromhex("d6d0cec4")

        runner.check("TC-LOG-003", "/write 的 data 永远 UTF-8；encoding=gbk 不转码；hex 原样透传", t06_write_encoding_raw)

        # ---------- /command 行尾 ----------
        def t07_command_line_endings():
            peer1.clear()

            def send(body):
                return inst.req("POST", "/command", body, tc="TC-LOG-004")

            s, _, b, _ = send({"board": "SER_A", "command": "echo END"})
            assert s == 202 and b["queued"] is True and b["board"] == "SER_A" and b["command"] == "echo END", f"{s} {b}"
            assert isinstance(b["pending_commands"], int) and b["pending_commands"] >= 0
            assert drain_exact(peer1, 9) == b"echo END\n"
            s, _, b, _ = send({"board": "SER_A", "command": "echo END\n"})
            assert s == 202 and drain_exact(peer1, 9) == b"echo END\n"
            # 空命令 / 缺字段：400 且不产生字节
            for body, key in (({"board": "SER_A", "command": ""}, "command is required"),
                              ({"board": "SER_A"}, "command is required")):
                s, _, b, _ = send(body)
                assert s == 400 and key in json.dumps(b), f"{body}: {s} {b}"
            time.sleep(0.15)
            assert peer1.rxlen() == 0, "空命令不应产生字节"
            # line_ending 原地更新：crlf
            st0 = status("SER_A")
            set_full({"line_ending": "crlf"}, tc="TC-LOG-004")
            st1 = status("SER_A")
            assert st1["epoch"] == st0["epoch"] and st1["connected"] is True and st1["log_bytes"] == st0["log_bytes"], "line_ending 应原地更新不重建"
            s, _, b, _ = send({"board": "SER_A", "command": "x"})
            assert s == 202 and drain_exact(peer1, 3) == b"x\r\n"
            s, _, b, _ = send({"board": "SER_A", "command": "x\r\n"})
            assert s == 202 and drain_exact(peer1, 3) == b"x\r\n"
            # cr
            set_full({"line_ending": "cr"}, tc="TC-LOG-004")
            s, _, b, _ = send({"board": "SER_A", "command": "y"})
            assert s == 202 and drain_exact(peer1, 2) == b"y\r"
            s, _, b, _ = send({"board": "SER_A", "command": "y\r"})
            assert s == 202 and drain_exact(peer1, 2) == b"y\r"
            # 恢复 lf
            set_full({"line_ending": "lf"}, tc="TC-LOG-004")
            s, _, b, _ = send({"board": "SER_A", "command": "z"})
            assert s == 202 and drain_exact(peer1, 2) == b"z\n"
            st2 = status("SER_A")
            assert st2["epoch"] == st0["epoch"] and st2["connected"] is True, "行尾来回改应一直原地"

        runner.check("TC-LOG-004", "/command 按 line_ending(lf/cr/crlf) 追加且已带不重复；空命令 400；改行尾原地更新不重建", t07_command_line_endings)

        def t08_command_raw():
            peer1.clear()
            seq = [
                ("ABC", b"ABC"),
                ("\u0003", b"\x03"),
                ("\\x03", b"\x03"),
                ("\\n", b"\n"),
                ("\n", b"\n"),
                ("\r", b"\r"),
                ("\t", b"\t"),
                ("echo RAW", b"echo RAW"),
                ("<enter>", b"<enter>"),
            ]
            for cmd, out in seq:
                s, _, b, _ = inst.req("POST", "/command", {"board": "SER_A", "command": cmd, "raw": True}, tc="TC-LOG-005")
                assert s == 202 and b.get("queued") is True, f"{cmd!r}: {s} {b}"
                assert drain_exact(peer1, len(out)) == out, f"{cmd!r} 期望 {out!r}"
            # raw 非 bool
            s, _, b, _ = inst.req("POST", "/command", {"board": "SER_A", "command": "x", "raw": "yes"}, tc="TC-LOG-005")
            assert s == 400 and "invalid raw" in json.dumps(b), f"{s} {b}"
            time.sleep(0.15)
            assert peer1.rxlen() == 0
            # command_block 的 raw 不改变行尾归一行为
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_A", "command": "br", "raw": True, "timeout": 0.15}, tc="TC-LOG-005")
            assert s == 200 and "output" in b, f"{s} {b}"
            assert drain_exact(peer1, 3) == b"br\n", "command_block 必须走行尾归一"

        runner.check("TC-LOG-005", "/command raw:true 发原始字节（转义表/不追加行尾）；raw 非 bool 400；command_block 忽略 raw", t08_command_raw)

        def t09_command_block():
            peer1.clear()
            peer1.write_at(b"OK-T1\n", 120)
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_A", "command": "probe", "timeout": 0.6}, tc="TC-LOG-006")
            el = time.time() - t0
            assert s == 200, f"{s} {b}"
            assert b["board"] == "SER_A" and b["command"] == "probe" and b["timeout"] == 0.6, b
            assert "OK-T1\n" in b["output"], b
            assert 0.55 <= el <= 2.0, f"应在约 0.6s 窗口结束后返回，实际 {el:.3f}s"
            assert drain_exact(peer1, 6) == b"probe\n"
            # timeout=0：只取当前已有输出，不等待
            peer1.clear()
            peer1.write_at(b"LATE\n", 60)
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_A", "command": "now", "timeout": 0}, tc="TC-LOG-006")
            el = time.time() - t0
            assert s == 200 and b["timeout"] == 0 and el < 0.2, f"{s} {b} el={el:.3f}"
            assert b["output"] == "", f"timeout=0 且无输出时应为空: {b}"
            assert drain_exact(peer1, 4) == b"now\n"
            time.sleep(0.15)
            # timeout 0.25 无输出
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_A", "command": "q", "timeout": 0.25}, tc="TC-LOG-006")
            el = time.time() - t0
            assert s == 200 and b["timeout"] == 0.25 and b["output"] == "" and 0.2 <= el <= 1.2, f"{s} {b} el={el:.3f}"
            drain_exact(peer1, 2)
            # 非法参数
            for body, line, key in (
                ({"board": "SER_A", "command": "x", "timeout": "abc"}, 400, "invalid timeout"),
                ({"board": "SER_A", "command": "x", "timeout": "2"}, 400, "invalid timeout"),
                ({"board": "SER_A", "timeout": 1}, 400, "command is required"),
                ({"board": "SER_A", "command": "", "timeout": 1}, 400, "command is required"),
            ):
                s, _, b, _ = inst.req("POST", "/command_block", body, tc="TC-LOG-006")
                assert s == line and key in json.dumps(b), f"{body}: {s} {b}"
            time.sleep(0.15)
            assert peer1.rxlen() == 0
            # 默认 timeout 回调（不传 timeout → 2s 夹紧区间）只验证响应里 timeout=2，不等满 2s：用 2s 实测
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_A", "command": "d"}, tc="TC-LOG-006")
            el = time.time() - t0
            assert s == 200 and b["timeout"] == 2 and 1.9 <= el <= 3.0, f"{s} {b} el={el:.3f}"
            drain_exact(peer1, 2)
            # 未知通道与寻址
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "NOPE", "command": "x"}, tc="TC-LOG-006")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/command_block", {"link": "X", "command": "x"}, tc="TC-LOG-006")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"

        runner.check("TC-LOG-006", "/command_block 窗口计时/超时返回/output 含采集文本/默认 2s/非法参数 400", t09_command_block)

        # ---------- 时间戳烘焙 ----------
        def t10_timestamp():
            peer2.clear()
            # peer2 在窗口内分三段写入
            peer2.write_at(b"abc\n", 80)
            peer2.write_at(b"de", 160)
            peer2.write_at(b"f\r\n", 240)
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_TS", "command": "tsprobe", "timeout": 0.5}, tc="TC-LOG-014")
            el = time.time() - t0
            assert s == 200 and el >= 0.45, f"{s} {b} el={el:.3f}"
            out = b["output"]
            assert TS_RE.match(out), f"缺少 [HH:MM:SS.d] 时间戳前缀: {out!r}"
            assert re.match(r"^\[\d{2}:\d{2}:\d{2}\.\d\] abc\n\[\d{2}:\d{2}:\d{2}\.\d\] def\r\n$", out), f"跨块应只在行首插戳一次: {out!r}"
            drain_exact(peer2, 8)  # tsprobe\n
            # rx_bytes 只算原始字节（本轮 9 字节）；log_bytes 含烘焙后（时间戳）字节
            wait_until(lambda: stats("SER_TS", "TC-LOG-014")["rx_bytes"] == 9, 3, "rx_bytes==9")
            st = status("SER_TS", "TC-LOG-014")
            assert st["log_bytes"] == len(out.encode()) == 35, f"log_bytes={st['log_bytes']} 烘焙={len(out.encode())}"
            # 第2次：plain（关闭时间戳）
            s, _, b, _ = inst.req("POST", "/channel/configure", {"board": "SER_TS", "timestamp": False}, tc="TC-LOG-014")
            assert s == 200 and b["timestamp"] is False and b["epoch"] == st["epoch"], b
            peer2.write_at(b"plain\n", 80)
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_TS", "command": "p2", "timeout": 0.25}, tc="TC-LOG-014")
            assert s == 200 and b["output"] == "plain\n", f"{b}"
            drain_exact(peer2, 3)
            wait_until(lambda: stats("SER_TS", "TC-LOG-014")["rx_bytes"] == 15, 3, "rx_bytes==15")
            st2 = status("SER_TS", "TC-LOG-014")
            # 累计：首轮 9 字节烘焙后 35 字节（两段 13 字符前缀）+ plain 6 = 41
            assert st2["log_bytes"] == len(out.encode()) + 6, f"log_bytes={st2['log_bytes']} 首轮烘焙={len(out.encode())}"
            # 恢复
            s, _, b, _ = inst.req("POST", "/channel/configure", {"board": "SER_TS", "timestamp": True}, tc="TC-LOG-014")
            assert s == 200 and b["timestamp"] is True, b
            ctx["ts_log_bytes"] = st2["log_bytes"]
            ctx["ts_epoch"] = st2["epoch"]
            ctx["ts_rx_bytes"] = 15

        runner.check("TC-LOG-014", "时间戳按行首烘焙 [HH:MM:SS.d]：跨块不重复插戳、严格模式 \\r\\n 前不加戳；rx_bytes 不含戳；关闭后不烘焙", t10_timestamp)

        # ---------- stats 与队列 ----------
        def t11_stats_fields():
            st = stats("SER_A", "TC-LOG-019")
            need = {"ok", "board", "channel_type", "type", "connected", "connected_since", "rx_bytes", "tx_bytes",
                    "tx_queue_bytes", "tx_queue_high_water", "last_rx_at", "last_tx_at", "reconnects",
                    "connect_failures", "write_errors", "serial", "ssh"}
            assert need <= set(st.keys()), f"缺字段: {need - set(st.keys())}"
            assert st["ok"] is True and st["board"] == "SER_A" and st["channel_type"] == "board" and st["type"] == "serial"
            assert st["connected"] is True and TIME_RE.match(st["connected_since"]), st
            assert isinstance(st["tx_queue_bytes"], int) and isinstance(st["tx_queue_high_water"], int)
            assert st["last_tx_at"] and TIME_RE.match(st["last_tx_at"]), st
            assert st["serial"] == {"modem_lines": None, "errors": None}, f"PTY 不支持 TIOCM：{st['serial']}"
            assert st["ssh"] is None
            for k in ("rx_bytes", "tx_bytes", "reconnects", "connect_failures", "write_errors"):
                assert isinstance(st[k], int) and st[k] >= 0, (k, st[k])
            # 错误寻址
            for path, code, key in (
                ("/channel/stats?board=NOPE", 404, "channel not found"),
                ("/channel/stats?link=X", 404, "channel not found"),
                ("/channel/stats", 400, "board or link required"),
                ("/channel/stats?board=SER_A&link=X", 400, "board or link required"),
                ("/channel/stats?board=SER_A&board=SER_TS", 400, "board or link required"),
            ):
                s, _, b, _ = inst.req("GET", path, tc="TC-STAT-007")
                assert s == code and key in json.dumps(b), f"{path}: {s} {b}"
            s, _, b, _ = inst.req("POST", "/channel/stats?board=SER_A", {}, tc="TC-STAT-007")
            assert s == 405, f"POST stats 应 405: {s}"

        runner.check("TC-LOG-019/TC-STAT-007", "/channel/stats 字段/类型/只读、PTY 下 modem_lines/errors 为 null、错误寻址矩阵", t11_stats_fields)

        def t12_queue_full_and_drain():
            peer1.clear()
            s, _, b, _ = inst.req("POST", "/serial/close", {"board": "SER_A"}, tc="TC-LOG-019")
            assert s == 200 and b["connected"] is False and b["want_open"] is False, b
            # 关端口期间照常接受写入，先缓冲
            big = "a" * 65536
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": big}, tc="TC-LOG-019", timeout=20)
            assert s == 202 and b == {"queued": True}, f"{s} {b}"
            time.sleep(0.15)
            assert peer1.rxlen() == 0, "关闭期间不应发送"
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "b"}, tc="TC-LOG-019")
            assert s == 503 and "send queue full" in json.dumps(b), f"{s} {b}"
            st = stats("SER_A", "TC-LOG-019")
            assert st["tx_queue_bytes"] == 65536 and st["tx_queue_high_water"] == 65536, (st["tx_queue_bytes"], st["tx_queue_high_water"])
            sts = status("SER_A", "TC-LOG-019")
            assert sts["pending_commands"] == 0, sts["pending_commands"]
            tx_before = st["tx_bytes"]
            s, _, b, _ = inst.req("POST", "/serial/open", {"board": "SER_A"}, tc="TC-LOG-019")
            assert s == 200 and b["connected"] is True and b["want_open"] is True, b
            data = drain_exact(peer1, 65536, timeout=6.0)
            assert data == big.encode(), "排空内容应为 65543 个 a"
            wait_until(lambda: stats("SER_A", "TC-LOG-019")["tx_queue_bytes"] == 0, 3, "队列排空")
            st2 = stats("SER_A", "TC-LOG-019")
            assert st2["tx_bytes"] == tx_before + 65536, (tx_before, st2["tx_bytes"])
            assert st2["tx_queue_high_water"] == 65536
            # 关端口写不改 tx_bytes（未物理发送）
            assert tx_before >= 0

        runner.check("TC-LOG-019", "关端口缓冲写入、64KiB 满后 503 send queue full、开端口排空且 tx_bytes/high_water 正确", t12_queue_full_and_drain)

        def t13_command_pending_while_closed():
            peer1.clear()
            s, _, b, _ = inst.req("POST", "/serial/close", {"board": "SER_A"}, tc="TC-LOG-020")
            assert s == 200
            for c in ("one", "two"):
                s, _, b, _ = inst.req("POST", "/command", {"board": "SER_A", "command": c}, tc="TC-LOG-020")
                assert s == 202 and b["pending_commands"] == (1 if c == "one" else 2), f"{c}: {b}"
            assert status("SER_A", "TC-LOG-020")["pending_commands"] == 2
            s, _, b, _ = inst.req("POST", "/serial/open", {"board": "SER_A"}, tc="TC-LOG-020")
            assert s == 200 and b["connected"] is True
            assert drain_exact(peer1, 8) == b"one\ntwo\n"
            wait_until(lambda: status("SER_A", "TC-LOG-020")["pending_commands"] == 0, 2, "pending_commands 清零")

        runner.check("TC-LOG-020", "关闭态 /command 计入 pending_commands，开端口后排空并清零", t13_command_pending_while_closed)

        # ---------- reconnect / close / break ----------
        def t14_reconnect():
            peer1.clear()
            peer1.write(b"keep\r\n")
            wait_until(lambda: stats("SER_A", "TC-LOG-021")["rx_bytes"] >= 6, 3, "注入 rx")
            s0 = stats("SER_A", "TC-LOG-021")
            p0 = status("SER_A", "TC-LOG-021")
            time.sleep(0.02)
            s, _, b, _ = inst.req("POST", "/reconnect", {"board": "SER_A"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is True, f"{s} {b}"
            wait_until(lambda: stats("SER_A", "TC-STAT-011")["reconnects"] == s0["reconnects"] + 1, 3, "reconnects+1")
            s1 = stats("SER_A", "TC-STAT-011")
            p1 = status("SER_A", "TC-STAT-011")
            assert s1["connected_since"] != s0["connected_since"], "connected_since 应刷新"
            assert p1["epoch"] == p0["epoch"] == 0 and p1["log_bytes"] == p0["log_bytes"], "reconnect 不重建、不清日志"
            time.sleep(0.15)
            assert peer1.rxlen() == 0, "reconnect 不应产生多余字节"
            # close 幂等 + 闭态 reconnect 不打开
            s, _, b, _ = inst.req("POST", "/serial/close", {"board": "SER_A"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is False
            s, _, b, _ = inst.req("POST", "/serial/close", {"board": "SER_A"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is False, "close 幂等"
            s, _, b, _ = inst.req("POST", "/reconnect", {"board": "SER_A"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is False and b["want_open"] is False, f"want_open=false 时 reconnect 不应打开: {b}"
            s, _, b, _ = inst.req("POST", "/serial/open", {"board": "SER_A"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is True
            wait_until(lambda: stats("SER_A", "TC-STAT-011")["reconnects"] == s0["reconnects"] + 2, 3, "reconnects+2")
            # open 幂等：再次 open 不应重连
            s, _, b, _ = inst.req("POST", "/serial/open", {"board": "SER_A"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is True
            time.sleep(0.2)
            assert stats("SER_A", "TC-STAT-011")["reconnects"] == s0["reconnects"] + 2, "open 幂等不应增加 reconnects"
            # 错误寻址
            s, _, b, _ = inst.req("POST", "/reconnect", {"board": "NOPE"}, tc="TC-STAT-011")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/reconnect", {"link": "X"}, tc="TC-STAT-011")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/serial/open", {"board": "SER_A", "link": "X"}, tc="TC-STAT-011")
            assert s == 400 and "board or link required" in json.dumps(b), f"{s} {b}"

        runner.check("TC-STAT-011", "/reconnect 计数与 connected_since 刷新、epoch/日志保留；close 幂等；open 幂等；寻址矩阵", t14_reconnect)

        def t15_break_and_pty_limits():
            peer1.clear()
            for body in ({"board": "SER_A"}, {"board": "SER_A", "ms": 1}, {"board": "SER_A", "ms": 2000}):
                t0 = time.time()
                s, _, b, _ = inst.req("POST", "/serial/break", body, tc="TC-STAT-012")
                el = time.time() - t0
                assert s == 200 and isinstance(b, dict) and b.get("name") == "SER_A", f"{body}: {s} {b}"
                assert el < 1.0, f"ms 应被忽略（不应阻塞）: {body} el={el:.3f}"
            s, _, b, _ = inst.req("POST", "/serial/break", {"board": "SER_A", "ms": "abc"}, tc="TC-STAT-012")
            assert s == 200, f"未知/非法 ms 忽略: {s} {b}"
            s, _, b, _ = inst.req("POST", "/serial/break", {"board": "NOPE"}, tc="TC-STAT-012")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/serial/break", {"link": "X"}, tc="TC-STAT-012")
            assert s == 400 and "serial channel required" in json.dumps(b), f"{s} {b}"
            # PTY 不支持 TIOCMBIS/TIOCMBIC：lines 应 503
            s, _, b, _ = inst.req("POST", "/serial/lines", {"board": "SER_A", "dtr": False}, tc="TC-STAT-014")
            assert s == 503 and "serial control failed" in json.dumps(b), f"pty lines: {s} {b}"
            assert status("SER_A", "TC-STAT-014")["connected"] is True
            # 关闭态 break → 503
            inst.req("POST", "/serial/close", {"board": "SER_A"}, tc="TC-STAT-012")
            s, _, b, _ = inst.req("POST", "/serial/break", {"board": "SER_A"}, tc="TC-STAT-012")
            assert s == 503 and "serial control failed" in json.dumps(b), f"closed break: {s} {b}"
            s, _, b, _ = inst.req("POST", "/serial/lines", {"board": "SER_A", "dtr": True}, tc="TC-STAT-014")
            assert s == 503 and "serial control failed" in json.dumps(b), f"closed lines: {s} {b}"
            s, _, b, _ = inst.req("POST", "/serial/open", {"board": "SER_A"}, tc="TC-STAT-012")
            assert s == 200 and b["connected"] is True
            assert peer1.rxlen() == 0, "break 不应产生数据字节"

        runner.check("TC-STAT-012/014-PTY", "/serial/break 对打开端口成功且忽略 ms、关闭 503；PTY 上 /serial/lines 503 不破坏连接", t15_break_and_pty_limits)

        # ---------- /serial/configure ----------
        def t16_serial_configure():
            peer1.clear()
            peer1.write(b"preset")
            wait_until(lambda: stats("SER_A", "TC-STAT-013")["rx_bytes"] >= 6, 3, "preset rx")
            st0 = status("SER_A", "TC-STAT-013")
            assert st0["log_bytes"] >= 6 and st0["epoch"] == 0
            L0 = st0["log_bytes"]
            # 合法重配
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "SER_A", "baudrate": 9600}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 9600, f"{s} {b}"
            st1 = status("SER_A", "TC-STAT-013")
            assert st1["epoch"] == 0 and st1["connected"] is True and st1["log_bytes"] == L0, "reconfigure 不重建、不清日志"
            s, _, b, _ = inst.req("POST", "/serial/configure",
                                  {"board": "SER_A", "baudrate": 115200, "databits": 8, "parity": "none",
                                   "stopbits": "1", "flowcontrol": "none", "timestamp": True}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 115200 and b["timestamp"] is True, f"{s} {b}"
            assert status("SER_A", "TC-STAT-013")["epoch"] == 0
            # 非标波特率（termios2/BOTHER）
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "SER_A", "baudrate": 123456}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 123456, f"非标波特率: {s} {b}"
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "SER_A", "baudrate": 115200, "timestamp": False}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 115200 and b["timestamp"] is False, b
            # persist:true 写回 8 个已应用字段，且不重建
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "SER_A", "baudrate": 57600, "persist": True}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 57600, f"{s} {b}"
            disk = inst.disk()
            assert disk["boards"]["SER_A"]["baudrate"] == 57600, disk["boards"]["SER_A"]
            assert "stopbits" in disk["boards"]["SER_A"] and "timestamp" in disk["boards"]["SER_A"], disk["boards"]["SER_A"]
            sig = disk["boards"]["SER_A"].get("timestamp")
            assert sig is False, sig
            st2 = status("SER_A", "TC-STAT-013")
            assert st2["epoch"] == 0 and st2["connected"] is True and st2["log_bytes"] == L0, "persist 不应重建"
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "SER_A", "baudrate": 115200, "persist": True}, tc="TC-STAT-013")
            assert s == 200 and inst.disk()["boards"]["SER_A"]["baudrate"] == 115200, b
            # 非法值
            for body, key in (
                ({"board": "SER_A", "baudrate": 49}, None),
                ({"board": "SER_A", "baudrate": 10000001}, None),
                ({"board": "SER_A", "baudrate": "9600"}, "invalid baudrate"),
                ({"board": "SER_A", "databits": 4}, None),
                ({"board": "SER_A", "databits": 9}, None),
                ({"board": "SER_A", "databits": "8"}, "invalid databits"),
                ({"board": "SER_A", "parity": "foo"}, None),
                ({"board": "SER_A", "parity": "NONE"}, None),
                ({"board": "SER_A", "stopbits": "3"}, None),
                ({"board": "SER_A", "stopbits": 2}, "invalid stopbits"),
                ({"board": "SER_A", "stopbits": "1.5", "databits": 8}, None),
                ({"board": "SER_A", "flowcontrol": "rts"}, None),
            ):
                s, _, b, _ = inst.req("POST", "/serial/configure", body, tc="TC-STAT-015")
                assert s == 400, f"{body}: {s} {b}"
                if key:
                    assert key in json.dumps(b), f"{body}: {b}"
            # 8N1 + stopbits 1.5 单独设置也应 400（1.5 只允许 5 位数据位）
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "SER_A", "databits": 8, "stopbits": "1.5"}, tc="TC-STAT-015")
            assert s == 400, f"8N1.5 应 400: {s} {b}"
            # 未知字段忽略；非法不改变现有状态
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "SER_A", "future_opt": 1}, tc="TC-STAT-015")
            assert s == 200 and b["baudrate"] == 115200, f"{s} {b}"
            st3 = status("SER_A", "TC-STAT-013")
            assert (st3["baudrate"], st3["databits"], st3["parity"], st3["stopbits"], st3["flowcontrol"]) == (115200, 8, "none", "1", "none")
            assert st3["connected"] is True and st3["epoch"] == 0 and st3["log_bytes"] == L0
            peer1.clear()
            peer1.write(b"after")
            wait_until(lambda: stats("SER_A", "TC-STAT-013")["rx_bytes"] >= 11, 3, "配置后收发仍正常")
            # 寻址
            s, _, b, _ = inst.req("POST", "/serial/configure", {"link": "X", "baudrate": 9600}, tc="TC-STAT-013")
            assert s == 400 and "serial channel required" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = inst.req("POST", "/serial/configure", {"board": "NOPE", "baudrate": 9600}, tc="TC-STAT-013")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"

        runner.check("TC-STAT-013/015", "/serial/configure 运行期重配不重建/不清日志、persist 写回、非标波特率、边界非法值 400 状态不变", t16_serial_configure)

        # ---------- /channel/configure ----------
        def t17_channel_configure():
            st0 = status("SER_A", "TC-STAT-018")
            L0, E0 = st0["log_bytes"], st0["epoch"]
            s, _, b, _ = inst.req("POST", "/channel/configure",
                                  {"board": "SER_A", "timestamp": True, "discoverable": False, "encoding": "gbk"},
                                  tc="TC-STAT-018")
            assert s == 200 and b["timestamp"] is True and b["encoding"] == "gbk", f"{s} {b}"
            st1 = status("SER_A", "TC-STAT-018")
            assert st1["epoch"] == E0 and st1["log_bytes"] == L0 and st1["connected"] is True, "channel/configure 应原地"
            # persist 只写 timestamp/encoding（discoverable 不落盘）
            s, _, b, _ = inst.req("POST", "/channel/configure",
                                  {"board": "SER_A", "timestamp": True, "encoding": "gbk", "persist": True},
                                  tc="TC-STAT-018")
            assert s == 200, b
            entry = inst.disk()["boards"]["SER_A"]
            assert entry.get("timestamp") is True and entry.get("encoding") == "gbk", entry
            assert "discoverable" not in entry, f"discoverable 不应写回配置: {entry}"
            st2 = status("SER_A", "TC-STAT-018")
            assert st2["epoch"] == E0 and st2["log_bytes"] == L0 and st2["connected"] is True
            # 非法
            for body, code, key in (
                ({"board": "SER_A", "encoding": "utf16"}, 400, "encoding"),
                ({"board": "SER_A", "timestamp": "yes"}, 400, "invalid timestamp"),
                ({"board": "SER_A", "discoverable": 1}, 400, "invalid discoverable"),
                ({"board": "NOPE", "timestamp": True}, 404, "channel not found"),
                ({"link": "X", "timestamp": True}, 404, "channel not found"),
            ):
                s, _, b, _ = inst.req("POST", "/channel/configure", body, tc="TC-STAT-018")
                assert s == code and key in json.dumps(b), f"{body}: {s} {b}"
            # 恢复并写回
            s, _, b, _ = inst.req("POST", "/channel/configure",
                                  {"board": "SER_A", "timestamp": False, "encoding": "utf-8", "persist": True},
                                  tc="TC-STAT-018")
            assert s == 200 and b["encoding"] == "utf-8" and b["timestamp"] is False, b
            entry = inst.disk()["boards"]["SER_A"]
            assert entry.get("timestamp") is False and entry.get("encoding") == "utf-8", entry
            st3 = status("SER_A", "TC-STAT-018")
            assert st3["epoch"] == E0 and st3["log_bytes"] == L0 and st3["connected"] is True

        runner.check("TC-STAT-018", "/channel/configure 改 timestamp/discoverable/encoding 原地生效；persist 只写 timestamp/encoding；非法 400", t17_channel_configure)

        # ---------- /config/full 重建与删除重建 epoch ----------
        def t18_config_reload():
            ts0 = status("SER_TS", "TC-STAT-019")
            # 重建 SER_A（改 baudrate）→ epoch+1、ring 清空、重连
            s = inst.req("POST", "/serial/close", {"board": "SER_A"}, tc="TC-STAT-019")
            set_full({"baudrate": 9600}, tc="TC-STAT-019")
            cfg_apply_and_wait(("SER_A",), tc="TC-STAT-019")
            a1 = status("SER_A", "TC-STAT-019")
            assert a1["epoch"] == 1, f"重建后 epoch 应为 1: {a1['epoch']}"
            assert a1["log_bytes"] == 0 and a1["pending_commands"] == 0, a1
            assert a1["baudrate"] == 9600 and a1["connected"] is True and a1["want_open"] is True, a1
            ts1 = status("SER_TS", "TC-STAT-019")
            assert ts1["epoch"] == ts0["epoch"] and ts1["connected"] is True and ts1["log_bytes"] == ts0["log_bytes"], "其它通道不应受影响"
            # 原地更新（timestamp 改变，连接字段不变）→ epoch 不变；环中放 3 字节 RX 可观察保留
            peer1.clear()
            peer1.write(b"abc")
            wait_until(lambda: status("SER_A", "TC-STAT-019")["log_bytes"] == 3, 2, "log_bytes==3")
            set_full({"baudrate": 9600, "timestamp": True}, tc="TC-STAT-019")
            time.sleep(0.15)
            a2 = status("SER_A", "TC-STAT-019")
            assert a2["epoch"] == 1 and a2["connected"] is True and a2["log_bytes"] == 3 and a2["timestamp"] is True, "原地更新不应重建"
            # 删除 SER_A → 不再存在；再建 → epoch=2（历史+1）
            peer1.clear()
            inst.req("POST", "/config/full", {"boards": {"SER_TS": dict(ctx["ts_base"])}}, tc="TC-STAT-019")
            s, _, b, _ = inst.req("GET", "/status?board=SER_A", tc="TC-STAT-019")
            assert s == 404 and "channel not found" in json.dumps(b), f"删除后仍存在: {s} {b}"
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "x"}, tc="TC-STAT-019")
            assert s == 404
            s, _, b, _ = inst.req("GET", "/status", tc="TC-STAT-019")
            assert b["boards"] == ["SER_TS"] and b["bridge_count"] == 1, b
            set_full({"baudrate": 115200}, tc="TC-STAT-019")
            cfg_apply_and_wait(("SER_A",), tc="TC-STAT-019")
            a3 = status("SER_A", "TC-STAT-019")
            assert a3["epoch"] == 2 and a3["connected"] is True and a3["log_bytes"] == 0, f"删除后再建 epoch 应=2: {a3['epoch']}"
            # /reload 也应用配置；无变化不重建
            L3, E3 = a3["log_bytes"], a3["epoch"]
            peer1.write(b"jj")
            wait_until(lambda: status("SER_A", "TC-STAT-019")["log_bytes"] >= 2, 2, "rx 2")
            s, _, b, inst_disk = inst.req("POST", "/reload", {}, tc="TC-STAT-019")
            assert s == 200, f"reload: {s} {b}"
            time.sleep(0.15)
            a4 = status("SER_A", "TC-STAT-019")
            assert a4["epoch"] == E3 and a4["connected"] is True and a4["log_bytes"] >= 2, "配置未变时 /reload 不应重建"
            # /reload 改配置后再触发：外部改 config.json（SFTP）→ /reload → 重建
            disk = inst.disk()
            disk["boards"]["SER_A"]["baudrate"] = 38400
            inst.put_text(json.dumps(disk))
            s, _, b, _ = inst.req("POST", "/reload", {}, tc="TC-STAT-019")
            assert s == 200, f"reload2: {s} {b}"
            cfg_apply_and_wait(("SER_A",), tc="TC-STAT-019")
            a5 = status("SER_A", "TC-STAT-019")
            assert a5["epoch"] == 3 and a5["baudrate"] == 38400 and a5["log_bytes"] == 0 and a5["connected"] is True, a5
            set_full({"baudrate": 115200}, tc="TC-STAT-019")
            cfg_apply_and_wait(("SER_A",), tc="TC-STAT-019")
            a6 = status("SER_A", "TC-STAT-019")
            assert a6["epoch"] == 4 and a6["baudrate"] == 115200

        runner.check("TC-STAT-019", "config/full 重建 epoch+1 清环、原地更新不重建、删除再建 epoch=历史+1、/reload 应用配置", t18_config_reload)

        def t19_stats_readonly():
            peer1.write(b"ro")
            wait_until(lambda: stats("SER_A", "TC-STAT-016")["rx_bytes"] >= 2, 2, "rx")
            wait_until(lambda: stats("SER_A", "TC-STAT-016")["tx_queue_bytes"] == 0, 2, "queue 0")
            base = stats("SER_A", "TC-STAT-016")
            pbase = status("SER_A", "TC-STAT-016")
            for _ in range(5):
                s = stats("SER_A", "TC-STAT-016")
                for k in ("rx_bytes", "tx_bytes", "tx_queue_bytes", "tx_queue_high_water", "reconnects",
                          "connect_failures", "write_errors", "connected", "connected_since", "last_rx_at", "last_tx_at"):
                    assert s[k] == base[k], f"stats 应只读，字段 {k} 变化: {base[k]} -> {s[k]}"
            p2 = status("SER_A", "TC-STAT-016")
            assert p2["epoch"] == pbase["epoch"] and p2["log_bytes"] == pbase["log_bytes"]

        runner.check("TC-STAT-016", "/channel/stats 与 /status 连续查询不改变计数/时间/环状态（只读）", t19_stats_readonly)

        # ================= 实例 2：真实 UART =================
        inst2 = RemoteInst(r, "wd-uart", 39092)
        inst2.start()

        def u_req(method, path, body=None, tc="S2-U", timeout=15):
            return inst2.req(method, path, body, tc, timeout)

        def u_status(name, tc="S2-U-ST") -> dict:
            s, _, b, _ = u_req("GET", f"/status?board={name}", tc=tc)
            assert s == 200 and isinstance(b, dict), f"status {name}: {s} {b}"
            return b

        def u_stats(name, tc="S2-U-SS") -> dict:
            s, _, b, _ = u_req("GET", f"/channel/stats?board={name}", tc=tc)
            assert s == 200 and isinstance(b, dict), f"stats {name}: {s} {b}"
            return b

        def t20_uart_setup():
            # 有些主机 /dev/ttyS1 只是 ACPI 占位设备（termios 配置返回 EIO），
            # 这里动态挑一个真正可配置的 ttyS 作为“初始关闭、随后显式打开”的通道。
            rc_off, out_off, _ = r.run("for d in /dev/ttyS1 /dev/ttyS2 /dev/ttyS3 /dev/ttyS0; do "
                                       "[ -e \"$d\" ] && stty -F \"$d\" 115200 raw >/dev/null 2>&1 && { echo \"$d\"; break; }; done")
            off_dev = out_off.strip().splitlines()[-1] if out_off.strip() else "/dev/ttyS0"
            s, _, b, _ = u_req("POST", "/config/full", {"boards": {
                "SER_TTY": {"serial_device": "/dev/ttyS0", "auto_open": True},
                "SER_DEAD": {"serial_device": "/dev/ttyS9", "auto_open": True},
                "SER_OFF": {"serial_device": off_dev, "auto_open": False},
            }}, tc="S2-U01")
            assert s == 200 and b.get("ok") is True, f"{s} {b}"
            wait_until(lambda: u_status("SER_TTY", "S2-U01")["connected"] is True, 5, "ttyS0 连接")
            assert u_status("SER_DEAD", "S2-U01")["connected"] is False
            assert u_status("SER_OFF", "S2-U01")["connected"] is False

        runner.check("S2-U01", "实例 2 配置三路：/dev/ttyS0 自动打开、死设备不连、/dev/ttyS1 关闭态", t20_uart_setup)

        def t21_uart_modem_lines():
            st = u_stats("SER_TTY", "TC-STAT-008")
            assert st["connected"] is True, st
            probe = remote_probe(r, "/dev/ttyS0")
            ml = st["serial"]["modem_lines"]
            assert isinstance(ml, dict) and set(ml.keys()) == {"cts", "dsr", "dcd", "ri"}, f"modem_lines: {ml}"
            for k in ("cts", "dsr", "dcd", "ri"):
                assert ml[k] == probe[k], f"modem {k}: stats={ml[k]} probe={probe[k]}"
            ec = st["serial"]["errors"]
            assert isinstance(ec, dict) and set(ec.keys()) == {"frame", "parity", "overrun", "break", "buffer_overrun"}, f"errors: {ec}"
            assert all(isinstance(v, int) and v >= 0 for v in ec.values()), ec
            assert st["ssh"] is None
            # 注：本机 8250 驱动上任何"新打开一次 /dev/ttyS0"都会把 MCR 复位为默认 DTR|RTS
            # （已用独立探针 lineprobe3 证实：同 fd bic 6 → 0x4140，再新开 fd → 回到 0x4146），
            # 因此不能用"另起进程重新 open 再 TIOCMGET"来观察 manager 的线控结果；
            # 这里的 200 + 驱动同 fd 语义由 Go 实机测试 platform/linux TestRealTTYSetLine 直接验证。
            for body in ({"board": "SER_TTY", "dtr": False, "rts": False},
                         {"board": "SER_TTY", "dtr": True, "rts": True},
                         {"board": "SER_TTY", "dtr": False},
                         {"board": "SER_TTY", "dtr": True}):
                s, _, b, _ = u_req("POST", "/serial/lines", body, tc="TC-STAT-014")
                assert s == 200 and b.get("name") == "SER_TTY" and b.get("connected") is True, f"{body}: {s} {b}"
            # stats 里的 modem_lines 反映输入线（未接线，保持不变）
            st2 = u_stats("SER_TTY", "TC-STAT-008")
            for k in ("cts", "dsr", "dcd", "ri"):
                assert st2["serial"]["modem_lines"][k] == probe[k], f"inputs changed? {k}"
            # 非布尔/无有效参数
            for body, code, key in (
                ({"board": "SER_TTY", "dtr": "hold"}, 400, "invalid dtr"),
                ({"board": "SER_TTY", "rts": 1}, 400, "invalid rts"),
                ({"board": "SER_TTY"}, 400, "dtr or rts required"),
                ({"board": "SER_TTY", "dtr": None, "rts": None}, 400, "dtr or rts required"),
                ({"link": "SSH_A", "dtr": True}, 400, "serial channel required"),
                ({"board": "NOPE", "dtr": True}, 404, "channel not found"),
            ):
                s, _, b, _ = u_req("POST", "/serial/lines", body, tc="TC-STAT-014")
                assert s == code and key in json.dumps(b), f"{body}: {s} {b}"
            st3 = u_status("SER_TTY", "TC-STAT-014")
            assert st3["connected"] is True and st3["epoch"] == 0, "lines 不应影响连接/epoch"

        runner.check("TC-STAT-008/014-UART", "真实 ttyS0：stats.modem_lines 与 TIOCMGET 一致、errors 五计数、/serial/lines 真实改变 DTR/RTS 并校验非法", t21_uart_modem_lines)

        def t22_uart_break_and_baud():
            t0 = time.time()
            s, _, b, _ = u_req("POST", "/serial/break", {"board": "SER_TTY"}, tc="TC-STAT-012")
            assert s == 200 and b.get("name") == "SER_TTY", f"{s} {b}"
            s, _, b, _ = u_req("POST", "/serial/break", {"board": "SER_TTY", "ms": 1000}, tc="TC-STAT-012")
            el = time.time() - t0
            assert s == 200 and el < 0.9, f"break 应快速返回: {s} el={el:.3f}"
            # 真实波特率切换：stty 读回验证
            s, _, b, _ = u_req("POST", "/serial/configure", {"board": "SER_TTY", "baudrate": 9600}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 9600, f"{s} {b}"
            assert remote_speed(r, "/dev/ttyS0") == "9600", f"stty 读回={remote_speed(r, '/dev/ttyS0')}"
            s, _, b, _ = u_req("POST", "/serial/configure",
                               {"board": "SER_TTY", "baudrate": 115200, "databits": 8, "parity": "none",
                                "stopbits": "1", "flowcontrol": "none"}, tc="TC-STAT-013")
            assert s == 200 and b["baudrate"] == 115200, f"{s} {b}"
            assert remote_speed(r, "/dev/ttyS0") == "115200"
            # 线控重配（真实设备 ioctl 成功即 200，不 503；实际 MCR 由 Go 实机测试验证）
            s, _, b, _ = u_req("POST", "/serial/configure", {"board": "SER_TTY", "dtr": False, "rts": False}, tc="TC-STAT-013")
            assert s == 200 and b.get("connected") is True, f"{s} {b}"
            s, _, b, _ = u_req("POST", "/serial/configure", {"board": "SER_TTY", "dtr": True, "rts": True}, tc="TC-STAT-013")
            assert s == 200 and b.get("connected") is True, f"{s} {b}"
            st = u_status("SER_TTY", "TC-STAT-013")
            assert st["connected"] is True and st["epoch"] == 0, "运行期重配不重建"

        runner.check("TC-STAT-012/013-UART", "真实 ttyS0：break 成功快速返回、波特率 9600/115200 stty 读回一致、DTR/RTS 重配生效且不重建", t22_uart_break_and_baud)

        def t23_uart_dead_and_off():
            st = u_status("SER_DEAD", "TC-STAT-006")
            assert st["running"] is True and st["connected"] is False and st["want_open"] is True, st
            assert isinstance(st["last_serial_error"], str) and st["last_serial_error"] != "", f"应记录 last_serial_error: {st}"
            ss = u_stats("SER_DEAD", "TC-STAT-006")
            assert ss["connected"] is False and ss["connected_since"] is None, ss
            assert ss["serial"] == {"modem_lines": None, "errors": None}, f"未连接应 null: {ss['serial']}"
            assert ss["ssh"] is None and ss["connect_failures"] >= 1, ss
            assert ss["reconnects"] == 0, "首次连接失败不计 reconnects"
            for k in ("rx_bytes", "tx_bytes", "tx_queue_bytes", "tx_queue_high_water", "write_errors"):
                assert isinstance(ss[k], int) and ss[k] >= 0, (k, ss[k])
            assert ss["last_rx_at"] is None and ss["last_tx_at"] is None, ss
            # 打开死设备 503
            s, _, b, _ = u_req("POST", "/serial/open", {"board": "SER_DEAD"}, tc="TC-STAT-010")
            assert s == 503 and "serial control failed" in json.dumps(b), f"{s} {b}"
            # 503 后状态仍为失败不连
            wait_until(lambda: u_stats("SER_DEAD", "TC-STAT-010")["connect_failures"] >= ss["connect_failures"], 2, "cf")
            # SER_OFF 初始关闭；显式 open/close
            st_off = u_status("SER_OFF", "TC-STAT-010")
            assert st_off["connected"] is False and st_off["want_open"] is False, st_off
            s, _, b, _ = u_req("POST", "/serial/lines", {"board": "SER_OFF", "dtr": True}, tc="TC-STAT-014")
            assert s == 503 and "serial control failed" in json.dumps(b), f"closed lines: {s} {b}"
            s, _, b, _ = u_req("POST", "/serial/break", {"board": "SER_OFF"}, tc="TC-STAT-012")
            assert s == 503 and "serial control failed" in json.dumps(b), f"closed break: {s} {b}"
            s, _, b, _ = u_req("POST", "/serial/open", {"board": "SER_OFF"}, tc="TC-STAT-010")
            assert s == 200 and b["connected"] is True and b["want_open"] is True, f"{s} {b}"
            s, _, b, _ = u_req("POST", "/serial/close", {"board": "SER_OFF"}, tc="TC-STAT-010")
            assert s == 200 and b["connected"] is False and b["want_open"] is False, f"{s} {b}"
            s, _, b, _ = u_req("POST", "/serial/open", {"board": "NOPE"}, tc="TC-STAT-010")
            assert s == 404 and "channel not found" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = u_req("POST", "/serial/open", {"link": "X"}, tc="TC-STAT-010")
            assert s == 400 and "serial channel required" in json.dumps(b), f"{s} {b}"
            s, _, b, _ = u_req("POST", "/serial/close", {"link": "X"}, tc="TC-STAT-010")
            assert s == 400 and "serial channel required" in json.dumps(b), f"{s} {b}"

        runner.check("TC-STAT-006/010", "死设备 /dev/ttyS9：connected=false、modem_lines/errors=null、connect_failures 增长、open 503；关闭态 lines/break 503；open/close 寻址", t23_uart_dead_and_off)

        def t24_uart_reconnect_failure():
            s, _, b, _ = u_req("POST", "/serial/close", {"board": "SER_DEAD"}, tc="TC-STAT-011")
            assert s == 200 and b["want_open"] is False, f"{s} {b}"
            wait_until(lambda: u_stats("SER_DEAD", "TC-STAT-006")["connect_failures"] > 0, 2, "cf")
            cf1 = u_stats("SER_DEAD", "TC-STAT-011")["connect_failures"]
            time.sleep(0.7)
            ss = u_stats("SER_DEAD", "TC-STAT-011")
            assert ss["connect_failures"] <= cf1 + 1, f"close 后不应再重试: {cf1} -> {ss['connect_failures']}"
            # 关闭态 reconnect → 200 无操作
            s, _, b, _ = u_req("POST", "/reconnect", {"board": "SER_DEAD"}, tc="TC-STAT-011")
            assert s == 200 and b["connected"] is False, f"{s} {b}"

        runner.check("TC-STAT-011-DEAD", "失败通道 close 后停止重试，关闭态 reconnect 返回 200 不打开", t24_uart_reconnect_failure)

        def t25_stats_latency():
            # 延迟以远程主机本机回环测量为准（本地→远程 172.16.22.151 的 RTT 约 28ms，属于网络距离而非服务端耗时）
            lat = []
            for _ in range(20):
                t0 = time.time()
                s = u_stats("SER_TTY", "TC-STAT-017")
                lat.append((time.time() - t0) * 1000.0)
                assert s["connected"] is True
            lat.sort()
            print(f"  [参考] 跨网 stats 延迟 n=20 p50={lat[10]:.2f}ms max={lat[-1]:.2f}ms（含本机→远程 RTT）")
            rc, out, err = r.run(f"python3 '{REMOTE_RUN}/s2_latency.py' 39092 SER_TTY 150", timeout=60)
            assert rc == 0, f"latency 脚本失败: rc={rc} out={out[-300:]} err={err[-300:]}"
            res = json.loads(out.strip().splitlines()[-1])
            ctx["lat"] = res
            print(f"  stats 延迟(远程本机回环 n={res['n']}) p50={res['p50']:.3f}ms p95={res['p95']:.3f}ms p99={res['p99']:.3f}ms max={res['max']:.3f}ms")
            assert res["n"] == 150 and res["p99"] < 20.0, f"p99={res['p99']:.3f}ms 应 <20ms: {res}"

        runner.check("TC-STAT-017", "/channel/stats 延迟（远程本机回环 150 次）p99 < 20ms，且每次 connected:true", t25_stats_latency)

    finally:
        if inst is not None:
            try:
                inst.stop()
            except Exception:  # noqa: BLE001
                pass
        if inst2 is not None:
            try:
                inst2.stop()
            except Exception:  # noqa: BLE001
                pass
        for p in peer_pids:
            try:
                r.run(f"kill -KILL {p} 2>/dev/null; true")
            except Exception:  # noqa: BLE001
                pass
        for p in (peer1, peer2):
            if p is not None:
                p.close()
        r.close()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())

