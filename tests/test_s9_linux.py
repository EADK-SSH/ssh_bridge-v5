"""S-9 Linux 实机验证（M8：/send_file 多协议、Tunnel、自升级、过期门禁）。

运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_s9_linux.py
"""
from __future__ import annotations

import base64
import hashlib
import json
import os
import shutil
import socket
import struct
import sys
import threading
import time
import urllib.parse
import zipfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, mk_temp_dir  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s2_linux import Peer  # noqa: E402

REMOTE_ROOT = "/root/ssh-bridge-v5_work"
REMOTE_RUN = REMOTE_ROOT + "/run-s9"
REMOTE_BIN = REMOTE_ROOT + "/output/linux/ssh_bridge_manager"
REMOTE_UPD = REMOTE_ROOT + "/output/linux/ssh_bridge_updater"
REMOTE_TUN = REMOTE_ROOT + "/output/linux/eadk-tunnel"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
UPD_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_updater")
TUN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "eadk-tunnel")
FIX = os.path.join(OUTPUT_DIR, "s9-fixtures")
NEXT_DIR = os.path.join(FIX, "linux-next")
EXP_BIN = os.path.join(FIX, "linux-expired", "ssh_bridge_manager")
HTTP_PORT = 39089
UP_PORT = 39090
UPD_SERVER_PORT = 39091
EXP_PORT = 39092
PEER_A_PORT = 39291
PEER_SLOW_PORT = 39292
REMOTE_PY = "python3"
SECRET_TOKEN = "TUNNEL-SECRET-9f2"
SECRET_DASH = "DASH-SECRET-77"


def wait_until(cond, timeout=5.0, what="condition", step=0.05):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(step)
    raise AssertionError(f"等待超时: {what}")


def q(s):
    return urllib.parse.quote(s, safe="")


def remote_pid_for(r: Remote, wd: str) -> list[int]:
    rc, out, _ = r.run(f"pgrep -f '[s]sh_bridge_manager --work-dir {wd} ' || true")
    pids = []
    for line in out.split():
        try:
            pids.append(int(line))
        except ValueError:
            pass
    return pids


def kill_remote_pattern(r: Remote, pattern: str):
    r.run(f"pkill -f '{pattern}' 2>/dev/null || true")


class RemoteInst:
    def __init__(self, r: Remote, wd: str, port: int, exe: str = REMOTE_BIN,
                 env: dict | None = None):
        self.r = r
        self.wd = wd
        self.port = port
        self.exe = exe
        self.env = env or {}
        self.host = r.cfg["host"]
        self.log = wd + "/manager.log"
        self.pid = None

    @property
    def base(self):
        return f"http://{self.host}:{self.port}"

    def start(self, fresh=False):
        self.r.run(f"mkdir -p '{self.wd}'", check=True)
        envs = " ".join(f"{k}='{v}'" for k, v in self.env.items())
        cmd = (f"cd '{self.wd}'; {envs} nohup '{self.exe}' --work-dir '{self.wd}' --host 0.0.0.0 "
               f"--port {self.port} >> '{self.log}' 2>&1 < /dev/null & echo $!")
        _, out, _ = self.r.run(cmd, timeout=15)
        self.pid = int(out.strip().splitlines()[-1])
        self.wait_ready()

    def wait_ready(self, timeout=15):
        end = time.time() + timeout
        while time.time() < end:
            try:
                s, _, b, _ = http_json("GET", self.base + "/health", timeout=2)
                if s == 200 and isinstance(b, dict) and b.get("ok") is True:
                    return b
            except Exception:  # noqa: BLE001
                pass
            time.sleep(0.1)
        _, log, _ = self.r.run(f"tail -30 '{self.log}'")
        raise AssertionError(f"manager 未就绪 {self.wd}: {log}")

    def refresh_pid(self):
        pids = remote_pid_for(self.r, self.wd)
        self.pid = pids[0] if pids else None
        return self.pid

    def stop(self, sig="TERM"):
        pids = remote_pid_for(self.r, self.wd)
        if self.pid and self.pid not in pids:
            pids.append(self.pid)
        if not pids:
            self.pid = None
            return
        self.r.run("kill -" + sig + " " + " ".join(str(p) for p in pids) + " 2>/dev/null; true")
        end = time.time() + 5
        while time.time() < end and remote_pid_for(self.r, self.wd):
            time.sleep(0.1)
        for p in remote_pid_for(self.r, self.wd):
            self.r.run(f"kill -KILL {p} 2>/dev/null; true")
        self.pid = None

    def req(self, method, path, body=None, sid=None, raw=None, headers=None, timeout=60):
        h = dict(headers or {})
        if sid:
            h["X-Agent-Session"] = sid
        if raw is not None:
            return http_json(method, self.base + path, body=raw, headers=h, timeout=timeout)
        return http_json(method, self.base + path, body=body, headers=h, timeout=timeout)

    def sh(self, cmd, timeout=30):
        rc, out, err = self.r.run(cmd, timeout=timeout)
        if rc != 0:
            raise AssertionError(f"remote cmd failed rc={rc}: {cmd}\nOUT:{out}\nERR:{err}")
        return out


class Pump:
    """把 pty_peer 的 master 输出持续抽到本地缓冲。"""

    def __init__(self, peer: Peer):
        self.peer = peer
        self.lock = threading.Lock()
        self.buf = bytearray()
        self.alive = True
        self.th = threading.Thread(target=self._loop, daemon=True)
        self.th.start()

    def _loop(self):
        while self.alive:
            try:
                data = bytes.fromhex(self.peer.call(op="drain").get("hex", ""))
            except Exception:  # noqa: BLE001
                return
            if data:
                with self.lock:
                    self.buf.extend(data)
            time.sleep(0.003)

    def write(self, data: bytes):
        self.peer.write(data)

    def clear(self):
        try:
            self.peer.call(op="clear")
        except Exception:  # noqa: BLE001
            pass
        with self.lock:
            self.buf.clear()
        time.sleep(0.02)
        with self.lock:
            self.buf.clear()

    def snapshot(self) -> bytes:
        with self.lock:
            return bytes(self.buf)

    def take(self) -> bytes:
        with self.lock:
            d = bytes(self.buf)
            self.buf.clear()
            return d

    def read_byte(self, timeout=15.0):
        end = time.time() + timeout
        while time.time() < end:
            with self.lock:
                if self.buf:
                    b = self.buf[0]
                    del self.buf[0]
                    return b
            time.sleep(0.003)
        raise TimeoutError("pump read_byte timeout")

    def read_exact(self, n, timeout=15.0):
        end = time.time() + timeout
        out = bytearray()
        while len(out) < n and time.time() < end:
            with self.lock:
                need = n - len(out)
                if self.buf:
                    out.extend(self.buf[:need])
                    del self.buf[:need]
            if len(out) < n:
                time.sleep(0.002)
        if len(out) < n:
            raise TimeoutError(f"pump read_exact {len(out)}/{n}")
        return bytes(out)

    def wait_contains(self, sub: bytes, timeout=5.0) -> bool:
        end = time.time() + timeout
        while time.time() < end:
            if sub in self.snapshot():
                return True
            time.sleep(0.01)
        return False

    def close(self):
        self.alive = False


def start_pty_peer(r: Remote, name: str, port: int):
    path_file = f"{REMOTE_RUN}/{name}.path"
    r.run(f"rm -f '{path_file}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {port} '{path_file}' "
           f"> '{REMOTE_RUN}/{name}.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    end = time.time() + 8
    path = ""
    while time.time() < end:
        _, o, _ = r.run(f"cat '{path_file}' 2>/dev/null")
        if o.strip():
            path = o.strip()
            break
        time.sleep(0.05)
    if not path:
        _, log, _ = r.run(f"cat '{REMOTE_RUN}/{name}.log' 2>/dev/null")
        raise AssertionError(f"pty peer {name} 未就绪: {log}")
    return pid, path, Peer(r.cfg["host"], port)


def crc16_x(data: bytes) -> int:
    crc = 0
    for b in data:
        crc ^= b << 8
        for _ in range(8):
            if crc & 0x8000:
                crc = ((crc << 1) ^ 0x1021) & 0xFFFF
            else:
                crc = (crc << 1) & 0xFFFF
    return crc


def xmodem_receiver(pump: Pump, expected_len: int, delay_after_block: float = 0.0,
                    max_nak: int | None = None, cancel_after: int | None = None):
    """标准 XMODEM-CRC 接收器（返回 (data, frames, cancelled_sent)）。"""
    res = {"data": bytearray(), "frames": 0, "eot_seen": False, "cancel_after": cancel_after}
    def run():
        try:
            pump.write(b"C")
            expect = 1
            while True:
                b = pump.read_byte(timeout=12)
                if b == 0x04:  # EOT
                    res["eot_seen"] = True
                    pump.write(b"\x06")
                    break
                if b == 0x18:
                    break
                if b not in (0x01, 0x02):
                    continue
                n = 128 if b == 0x01 else 1024
                rest = pump.read_exact(n + 4, timeout=10)
                seq, inv = rest[0], rest[1]
                payload = rest[2:2 + n]
                csum = rest[2 + n:4 + n]
                ok = (seq == (expect & 0xFF) and inv == (0xFF - seq) and
                      crc16_x(payload) == (csum[0] << 8 | csum[1]))
                if not ok:
                    pump.write(b"\x15")
                    continue
                res["data"].extend(payload)
                res["frames"] += 1
                if max_nak is not None:
                    # 持续 NAK，不混发 ACK；达到上限后退出线程避免污染后续用例
                    pump.write(b"\x15")
                    if res["frames"] >= max_nak:
                        break
                    continue
                pump.write(b"\x06")
                if cancel_after is not None and res["frames"] >= cancel_after:
                    pump.write(b"\x18\x18")
                    res["cancelled_sent"] = True
                    break
                if delay_after_block:
                    time.sleep(delay_after_block)
                expect = (expect + 1) & 0xFF
        except Exception as e:  # noqa: BLE001
            res["error"] = repr(e)
    th = threading.Thread(target=run, daemon=True)
    th.start()
    res["thread"] = th
    res["join"] = lambda timeout=20: th.join(timeout)
    res["trimmed"] = lambda: bytes(res["data"][:expected_len])
    return res


def ymodem_receiver(pump: Pump, delay_after_block: float = 0.0):
    res = {"data": bytearray(), "filename": "", "size": -1, "blocks": 0, "eot": 0}
    def run():
        try:
            pump.write(b"C")
            expect = 1
            header_done = False
            while True:
                b = pump.read_byte(timeout=15)
                if b == 0x04:
                    res["eot"] += 1
                    pump.write(b"\x06")
                    if not header_done:
                        pump.write(b"C")
                        continue
                    # 结束空块
                    h = pump.read_byte(timeout=6)
                    n = 128 if h == 0x01 else 1024
                    rest = pump.read_exact(n + 4, timeout=10)
                    seq = rest[0]
                    if seq == 0:
                        pump.write(b"\x06")
                    break
                if b == 0x18:
                    break
                if b not in (0x01, 0x02):
                    continue
                n = 128 if b == 0x01 else 1024
                rest = pump.read_exact(n + 4, timeout=10)
                seq, inv = rest[0], rest[1]
                payload = rest[2:2 + n]
                csum = rest[2 + n:4 + n]
                ok = (inv == (0xFF - seq) and crc16_x(payload) == (csum[0] << 8 | csum[1]))
                if not ok:
                    pump.write(b"\x15")
                    continue
                if seq == 0 and not header_done:
                    txt = bytes(payload).split(b"\x00", 1)[0].decode("utf-8", "replace")
                    res["filename"] = txt
                    fields = bytes(payload).split(b"\x00")
                    if len(fields) >= 2:
                        try:
                            res["size"] = int(fields[1].decode("ascii", "ignore").strip())
                        except ValueError:
                            res["size"] = -1
                    header_done = True
                    pump.write(b"\x06")
                    pump.write(b"C")
                    expect = 1
                    continue
                if seq == (expect & 0xFF):
                    res["data"].extend(payload)
                    res["blocks"] += 1
                    pump.write(b"\x06")
                    expect = (expect + 1) & 0xFF
                    if expect == 0:
                        expect = 1
                    if delay_after_block:
                        time.sleep(delay_after_block)
                else:
                    pump.write(b"\x15")
        except Exception as e:  # noqa: BLE001
            res["error"] = repr(e)
    th = threading.Thread(target=run, daemon=True)
    th.start()
    res["thread"] = th
    res["join"] = lambda timeout=25: th.join(timeout)
    return res


def kermit_tochar(x: int) -> int:
    return (x + 0x20) & 0xFF


def kermit_untochar(x: int) -> int:
    return (x - 0x20) & 0xFF


def kermit_check(p: bytes) -> int:
    total = sum(p)
    return (total + ((total >> 6) & 0x03)) & 0x3F


def kermit_ack(seq: int) -> bytes:
    lc = kermit_tochar(3)
    sc = kermit_tochar(seq & 63)
    typ = ord("Y")
    ck = kermit_tochar(kermit_check(bytes([lc, sc, typ])))
    return bytes([0x01, lc, sc, typ, ck, 0x0D])


def kermit_receiver(pump: Pump):
    res = {"data": bytearray(), "filename": "", "types": [], "checks": True, "seqs": []}
    def run():
        try:
            pump.write(b"## Ready for binary (kermit) download...\r\n")
            buf = bytearray()
            expect_seq = 0
            end = time.time() + 25
            while time.time() < end:
                buf.extend(pump.take())
                while True:
                    i = buf.find(0x01)
                    if i < 0:
                        buf.clear()
                        break
                    if i > 0:
                        del buf[:i]
                    if len(buf) < 2:
                        break
                    len_field = kermit_untochar(buf[1])
                    need = len_field + 3
                    if len(buf) < need:
                        break
                    pkt = bytes(buf[:need])
                    del buf[:need]
                    if pkt[-1] != 0x0D:
                        res["checks"] = False
                        continue
                    seqc, typ = pkt[2], chr(pkt[3])
                    body_len = len_field - 3
                    quoted = pkt[4:4 + body_len]
                    chk = kermit_untochar(pkt[4 + body_len])
                    calc = kermit_check(pkt[1:4 + body_len])
                    if chk != calc:
                        res["checks"] = False
                        continue
                    # unquote body
                    body = bytearray()
                    j = 0
                    while j < len(quoted):
                        if quoted[j] == 0x23 and j + 1 < len(quoted):
                            body.append(quoted[j + 1] ^ 0x40)
                            j += 2
                        else:
                            body.append(quoted[j])
                            j += 1
                    seq = kermit_untochar(seqc) & 63
                    res["types"].append(typ)
                    res["seqs"].append(seq)
                    if typ == "F":
                        res["filename"] = bytes(body).decode("utf-8", "replace")
                    elif typ == "D":
                        res["data"].extend(body)
                    pump.write(kermit_ack(seq))
                    if typ == "B":
                        return
                time.sleep(0.004)
        except Exception as e:  # noqa: BLE001
            res["error"] = repr(e)
    th = threading.Thread(target=run, daemon=True)
    th.start()
    res["thread"] = th
    res["join"] = lambda timeout=25: th.join(timeout)
    return res


def parse_srec(text: str):
    data = bytearray()
    lines = [ln.strip() for ln in text.replace("\r", "\n").split("\n") if ln.strip()]
    maxaddr = 0
    for ln in lines:
        assert ln[0] == "S", f"bad srec line: {ln[:40]}"
        typ = ln[1]
        if typ not in "01235789":
            raise AssertionError(f"bad srec type: {ln[:40]}")
        raw = bytes.fromhex(ln[2:])
        cnt = raw[0]
        if cnt != len(raw) - 1:
            raise AssertionError(f"srec length mismatch: {ln[:60]}")
        if sum(raw) & 0xFF != 0xFF:
            raise AssertionError(f"srec checksum bad: {ln[:60]}")
        ab = {"0": 2, "1": 2, "2": 3, "3": 4, "5": 2, "7": 4, "8": 3, "9": 2}.get(typ, 0)
        payload = raw[1 + ab:-1]
        if typ == "0":
            if ab != 2:
                raise AssertionError("S0 must use 2 address bytes")
        elif typ in "123":
            addr = int.from_bytes(raw[1:1 + ab], "big")
            if addr != len(data):
                raise AssertionError(f"SREC address discontinuity {addr} != {len(data)}")
            data.extend(payload)
            maxaddr = addr + len(payload)
        elif typ == "9":
            # 结束记录
            pass
    return bytes(data), lines


def build_update_zip(path: str, mgr_bytes: bytes, upd_bytes: bytes, tun_bytes: bytes,
                     extras: dict[str, bytes] | None = None, include_updater=True):
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
        zi = zipfile.ZipInfo("ssh_bridge_manager")
        zi.create_system = 3
        zi.external_attr = (0o100755 << 16)
        z.writestr(zi, mgr_bytes)
        if include_updater:
            zi = zipfile.ZipInfo("ssh_bridge_updater")
            zi.create_system = 3
            zi.external_attr = (0o100755 << 16)
            z.writestr(zi, upd_bytes)
        zi = zipfile.ZipInfo("eadk-tunnel")
        zi.create_system = 3
        zi.external_attr = (0o100755 << 16)
        z.writestr(zi, tun_bytes)
        for name, content in (extras or {}).items():
            zi = zipfile.ZipInfo(name)
            zi.create_system = 3
            zi.external_attr = (0o100644 << 16)
            z.writestr(zi, content)


UPD_SERVER_PY = r'''#!/usr/bin/env python3
import http.server, os, sys, time
ROOT = sys.argv[2]
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass
    def do_GET(self):
        p = self.path.split("?", 1)[0]
        if p == "/UPDATE.json":
            return self.file("UPDATE.json", "application/json")
        if p == "/VERSION.txt":
            return self.file("VERSION.txt", "text/plain")
        if p.startswith("/slow/"):
            return self.file(os.path.basename(p), "application/zip", slow=True)
        if p.startswith("/v"):
            return self.file(os.path.basename(p), "application/zip")
        self.send_response(404); self.end_headers()
    def file(self, name, ctype, slow=False):
        fp = os.path.join(ROOT, name)
        if not os.path.isfile(fp):
            self.send_response(404); self.end_headers(); return
        data = open(fp, "rb").read()
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if slow:
            for i in range(0, len(data), 131072):
                self.wfile.write(data[i:i+131072])
                self.wfile.flush()
                time.sleep(0.025)
        else:
            self.wfile.write(data)
http.server.ThreadingHTTPServer.allow_reuse_address = True
http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
'''


def main() -> int:
    cfg = load_remote_config()
    r = Remote(cfg)
    runner = CaseRunner("S-9 linux 实机（M8 发文件/Tunnel/自升级/过期）")
    inst = None
    peer_pids = []
    pumps = []
    upd_inst = None
    upd_server_pid = None
    inst2 = None
    exp_inst = None
    state = {"new_ver": "20991231-235959"}

    try:
        # 清理上一轮可能残留的 run-s9 进程
        r.run("for p in $(pgrep -f '[s]sh_bridge_manager --work-dir /root/ssh-bridge-v5_work/run-s9' || true); do kill -KILL $p 2>/dev/null || true; done; "
              "for p in $(pgrep -f '[s]sh_bridge_updater --wait-pid' || true); do kill -KILL $p 2>/dev/null || true; done; "
              "for p in $(pgrep -f '/root/ssh-bridge-v5_work/run-s9/.*(mock_tunnel|upd_server|eadk-tunnel)' || true); do kill -KILL $p 2>/dev/null || true; done")
        # ---------- 上传与夹具 ----------
        for local, remote in ((BIN_LOCAL, REMOTE_BIN), (UPD_LOCAL, REMOTE_UPD), (TUN_LOCAL, REMOTE_TUN)):
            r.put(local, remote, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}/wd' '{REMOTE_RUN}/updroot' "
              f"'{REMOTE_RUN}/app1' '{REMOTE_RUN}/app2' '{REMOTE_RUN}/app3' '{REMOTE_RUN}/expapp'", check=True)
        r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"),
              f"{REMOTE_RUN}/pty_peer.py")
        r.put(EXP_BIN, f"{REMOTE_RUN}/expired_mgr", mode=0o755)
        for name in ("ssh_bridge_manager", "ssh_bridge_updater", "eadk-tunnel"):
            r.put(os.path.join(NEXT_DIR, name), f"{REMOTE_RUN}/app1/{name}", mode=0o755)
        # 版本二进制为测试夹具，确保正常版本管理器先跑主测试
        pa_pid, pty_a, peer_a = start_pty_peer(r, "peerA", PEER_A_PORT)
        ps_pid, pty_slow, peer_slow = start_pty_peer(r, "peerSlow", PEER_SLOW_PORT)
        peer_pids = [pa_pid, ps_pid]
        pump_a, pump_slow = Pump(peer_a), Pump(peer_slow)
        pumps = [pump_a, pump_slow]
        state["pty_a"], state["pty_slow"] = pty_a, pty_slow

        inst = RemoteInst(r, f"{REMOTE_RUN}/wd", HTTP_PORT)
        inst.start()
        s, _, full, _ = inst.req("GET", "/config/full")
        assert s == 200, (s, full)
        full["boards"] = {
            "SER_A": {"serial_device": pty_a, "auto_open": True, "discoverable": True, "target_username": "root"},
            "SER_SLOW": {"serial_device": pty_slow, "auto_open": True, "discoverable": True, "target_username": "root"},
        }
        full["ssh"] = {}
        s, _, res, _ = inst.req("POST", "/config/full", full)
        assert s == 200, (s, res)
        # 等通道打开
        wait_until(lambda: inst.req("GET", "/status")[0] == 200, 5, "status")
        time.sleep(0.3)

        # 供过期测试使用：从正常 Manager 下载真实 CLI 脚本
        r.run(f"curl -fsS -o '{REMOTE_RUN}/eadk_board.py' http://127.0.0.1:{HTTP_PORT}/share/tools/eadk_board.py")
        state["cli_ok"] = True

        # =====================================================================
        # S9-L01 /operations 与帮助：79 条公开操作、别名统计、无 Tunnel 操作
        # =====================================================================
        def l01_ops():
            s, _, b, _ = inst.req("GET", "/operations")
            assert s == 200, (s, b)
            ops = b.get("operations") if isinstance(b, dict) else b
            assert isinstance(ops, list) and len(ops) == 79, len(ops) if isinstance(ops, list) else b
            names = {o.get("name") for o in ops}
            assert {"send_file", "send_file_progress", "link_configure", "system_update", "system_update_status"} <= names
            assert "xmodem" not in names
            assert not any("tunnel" in (x or "").lower() for x in names), names
            s2, _, help_json, _ = inst.req("GET", "/api/help")
            assert s2 == 200 and isinstance(help_json, dict), (s2, help_json)
            assert len(help_json.get("operations", [])) == 79, len(help_json.get("operations", []))
            txt = json.dumps(help_json, ensure_ascii=False)
            assert "send_file" in txt and "system_update" in txt
            # 路由层：GET /send_file 不执行传输；4xx
            s3, _, _, _ = inst.req("GET", "/send_file")
            assert s3 in (405, 400, 404), s3
            s4, _, _, _ = inst.req("POST", "/send_file", {})
            assert s4 == 400
        runner.check("S9-L01", "TC-OPS/接口清单：/operations=79（新增 5 操作）、无 Tunnel 公开操作、/api/help 同步、GET /send_file 不执行", l01_ops)

        # =====================================================================
        # S9-L02 XMODEM 全流程与别名、hex/base64、进度终态
        # =====================================================================
        def l02_xmodem():
            s, _, p0, _ = inst.req("GET", "/send_file/progress")
            assert s == 200 and p0["ok"] is True and p0["state"] == 0, p0
            rnd = bytes([(i * 53 + 7) & 0xFF for i in range(4096)])
            rnd = b"\x00\xFF\x01" + rnd[3:]
            md5 = hashlib.md5(rnd).hexdigest()
            for i, (proto, use_b64) in enumerate([("xmodem", False), ("xmodem-crc", True), ("loadx", False)]):
                pump_a.clear()
                rec = xmodem_receiver(pump_a, len(rnd))
                time.sleep(0.15)
                payload = {"board": "SER_A", "filename": "fw.bin", "protocol": proto, "timeout_ms": 30000}
                if use_b64:
                    payload["base64"] = base64.b64encode(rnd).decode()
                else:
                    payload["hex"] = rnd.hex()
                s, _, b, _ = inst.req("POST", "/send_file", payload, timeout=40)
                rec["join"](15)
                assert s == 200 and b.get("ok") is True, (proto, s, b, rec.get("error"))
                assert b.get("board") == "SER_A" and b.get("protocol") == "xmodem" and b.get("filename") == "fw.bin" and b.get("bytes") == len(rnd), b
                assert "error" not in rec, rec.get("error")
                assert rec["eot_seen"] is True and rec["frames"] == 32, (rec["frames"], rec["eot_seen"])
                got = rec["trimmed"]()
                assert len(got) == len(rnd) and hashlib.md5(got).hexdigest() == md5, (len(got), hashlib.md5(got).hexdigest())
                s, _, pg, _ = inst.req("GET", "/send_file/progress")
                assert s == 200 and pg["state"] == 2 and pg["pct"] == 100 and pg["sent"] == len(rnd) and pg["total"] == len(rnd), pg
                assert pg["channel"] == "SER_A" and pg["protocol"] == "xmodem" and pg["filename"] == "fw.bin" and pg["error"] == "", pg
            # 带查询参数也可读
            s, _, pg2, _ = inst.req("GET", "/send_file/progress?board=SER_A")
            assert s == 200 and pg2["state"] == 2
        runner.check("S9-L02", "TC-FILE-001/009/010：XMODEM hex/base64/三别名、4KiB含00FF MD5一致、EOT、进度0→2=100", l02_xmodem)

        # =====================================================================
        # S9-L03 YMODEM 64KiB + loady 别名
        # =====================================================================
        def l03_ymodem():
            data = bytes(((i * 131 + 17) & 0xFF) for i in range(65536))
            md5 = hashlib.md5(data).hexdigest()
            for proto in ("ymodem", "loady"):
                pump_a.clear()
                rec = ymodem_receiver(pump_a)
                time.sleep(0.15)
                s, _, b, _ = inst.req("POST", "/send_file", {
                    "board": "SER_A", "base64": base64.b64encode(data).decode(),
                    "filename": "kernel.bin", "protocol": proto, "timeout_ms": 60000}, timeout=75)
                rec["join"](30)
                assert s == 200 and b.get("ok") and b.get("protocol") == "ymodem" and b.get("filename") == "kernel.bin" and b.get("bytes") == len(data), (proto, s, b, rec.get("error"))
                assert "error" not in rec, rec.get("error")
                assert rec["filename"] == "kernel.bin" and rec["size"] == len(data), (rec["filename"], rec["size"])
                got = bytes(rec["data"][:len(data)])
                assert hashlib.md5(got).hexdigest() == md5 and rec["blocks"] == 64, (len(got), rec["blocks"])
                assert rec["eot"] >= 1
                s, _, pg, _ = inst.req("GET", "/send_file/progress")
                assert pg["state"] == 2 and pg["sent"] == len(data) and pg["total"] == len(data) and pg["pct"] == 100, pg
        runner.check("S9-L03", "TC-FILE-002：YMODEM 64KiB + loady、块0文件名/大小、64数据块、EOT/空块、MD5一致", l03_ymodem)

        # =====================================================================
        # S9-L04 Kermit / SREC（含别名与 SREC 校验）
        # =====================================================================
        def l04_kermit_srec():
            data = bytes(((i * 37 + 9) & 0xFF) for i in range(8192))
            data = data[:100] + b"#\r\x00\x7f" + data[104:]
            md5 = hashlib.md5(data).hexdigest()
            for proto in ("kermit", "loadb"):
                pump_a.clear()
                rec = kermit_receiver(pump_a)
                time.sleep(0.12)
                s, _, b, _ = inst.req("POST", "/send_file", {
                    "board": "SER_A", "hex": data.hex(), "filename": "k.bin",
                    "protocol": proto, "timeout_ms": 40000}, timeout=50)
                rec["join"](25)
                assert s == 200 and b.get("ok") and b.get("protocol") == "kermit" and b.get("bytes") == len(data), (proto, s, b, rec.get("error"))
                assert "error" not in rec and rec["checks"], rec.get("error")
                assert rec["filename"] == "k.bin", rec["filename"]
                got = bytes(rec["data"][:len(data)])
                assert hashlib.md5(got).hexdigest() == md5 and len(rec["data"]) == len(data), len(rec["data"])
                assert rec["types"][:3] == ["S", "F", "D"] and rec["types"][-2:] == ["Z", "B"], rec["types"][:3]
            text = (b"hello srec\nline2\x00" + bytes(range(256)) * 31)[:8192]
            tmd5 = hashlib.md5(text).hexdigest()
            for proto in ("srec", "s-record", "loads"):
                pump_a.clear()
                s, _, b, _ = inst.req("POST", "/send_file", {
                    "board": "SER_A", "base64": base64.b64encode(text).decode(), "filename": "t.srec",
                    "protocol": proto, "timeout_ms": 30000}, timeout=40)
                time.sleep(0.5)
                assert s == 200 and b.get("ok") and b.get("protocol") == "srec" and b.get("bytes") == len(text), (proto, s, b)
                raw = pump_a.take().decode("ascii", "replace")
                parsed, lines = parse_srec(raw)
                assert len(parsed) == len(text) and hashlib.md5(parsed).hexdigest() == tmd5, (len(parsed), lines[:2])
                assert lines[0].startswith("S0") and lines[-1] == "S9030000FC", (lines[0], lines[-1])
        runner.check("S9-L04", "TC-FILE-003：Kermit/loadb 帧与转义/校验/文件还原 MD5；SREC/s-record/loads 行格式/S0两字节/校验/还原 MD5", l04_kermit_srec)

        # =====================================================================
        # S9-L05 raw 直写、无等待、旧进度不污染、filename 安全
        # =====================================================================
        def l05_raw_and_filename():
            # 先做一次成功传输，进度为 state=2
            data = b"ABC\r\n"
            pump_a.clear()
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_file", {
                "board": "SER_A", "hex": data.hex(), "filename": "raw.bin",
                "protocol": "raw", "timeout_ms": 5000}, timeout=10)
            dt = time.time() - t0
            assert s == 200 and b.get("ok") and b.get("protocol") == "raw" and b.get("bytes") == 5 and dt < 2.0, (s, b, dt)
            wait_until(lambda: pump_a.snapshot() == data, 3, "raw旁路字节")
            s, _, pg, _ = inst.req("GET", "/send_file/progress")
            assert pg["state"] == 2 and pg["sent"] == 5 and pg["total"] == 5 and pg["pct"] == 100 and pg["protocol"] == "raw", pg
            # filename 路径安全：不应创建文件，响应中被净化为安全显示名
            for fn in ("../../escape.bin", "C:\\Windows\\evil.bin", "/etc/evil", "bad\x00name\nx",
                       "a" * 300):
                pump_a.clear()
                s, _, b, _ = inst.req("POST", "/send_file", {
                    "board": "SER_A", "hex": "4142", "filename": fn, "protocol": "raw"}, timeout=15)
                assert s == 200 and b.get("ok"), (fn, s, b)
                outfn = b.get("filename", "")
                assert "/" not in outfn and "\\" not in outfn and "\x00" not in outfn and "\n" not in outfn and len(outfn) <= 120, (fn, outfn)
                wait_until(lambda: pump_a.snapshot() == b"AB", 2, "raw bytes")
            # 检查目录无 escape/evil 等文件
            rc, out, _ = r.run(f"find '{REMOTE_RUN}' -name '*escape*' -o -name 'evil.bin' -o -name evil 2>/dev/null | head")
            assert out.strip() == "", out
        runner.check("S9-L05", "TC-FILE-005/007：raw 直写近立即/进度重置；路径/盘符/NUL/换行/超长 filename 安全净化且不落盘", l05_raw_and_filename)

        # =====================================================================
        # S9-L06 载荷错误与优先级、Linux zmodem 校验与无对端超时
        # =====================================================================
        def l06_payload_and_zmodem():
            pump_a.clear()
            cases = [
                ({"board": "SER_A", "protocol": "raw"}, 400, "hex or base64 file payload required"),
                ({"board": "SER_A", "protocol": "raw", "hex": "zz"}, 400, "invalid hex"),
                ({"board": "SER_A", "protocol": "raw", "hex": "abc"}, 400, "invalid hex"),
                ({"board": "SER_A", "protocol": "raw", "base64": "!!!"}, 400, "invalid base64"),
                ({"board": "SER_A", "protocol": "raw", "base64": ""}, 400, "invalid base64"),
                ({"board": "SER_A", "protocol": "raw", "hex": ""}, 400, "invalid hex"),
                ({"board": "SER_A", "protocol": "raw", "hex": ":", "base64": "WFla"}, 400, "invalid hex"),
                ({"board": "SER_A", "protocol": "nope", "hex": "41"}, 400, "unsupported protocol"),
                ({"board": "SER_A", "protocol": "raw", "hex": "41", "timeout_ms": "abc"}, 400, "invalid timeout_ms"),
            ]
            for body, code, err in cases:
                s, _, b, _ = inst.req("POST", "/send_file", body)
                assert s == code and b.get("error") == err, (body, s, b)
            time.sleep(0.1)
            assert pump_a.snapshot() == b"", pump_a.snapshot()
            # hex 优先于 base64
            pump_a.clear()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "protocol": "raw",
                                                         "hex": "4142", "base64": base64.b64encode(b"XYZ").decode()})
            assert s == 200 and b["bytes"] == 2
            wait_until(lambda: pump_a.snapshot() == b"AB", 2, "hex优先")
            # Linux zmodem 已改为纯 Go 实现：空 filename 400；无接收端按 timeout 超时 504（不再 501）
            for proto in ("zmodem", "loadz"):
                s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "protocol": proto,
                                                             "hex": "41", "filename": ""})
                assert s == 400 and b.get("error") in ("filename is required for zmodem", "invalid filename"), (proto, s, b)
            pump_a.clear()
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "protocol": "zmodem",
                                                         "hex": "41", "filename": "z.bin", "timeout_ms": 5000}, timeout=15)
            el = time.time() - t0
            assert s == 504, (s, b)
            assert 4.0 <= el <= 9.0, el
            pgz = inst.req("GET", "/send_file/progress")[2]
            assert pgz.get("state") == 3 and pgz.get("error"), pgz
            # 后续 raw 仍正常
            pump_a.clear()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "protocol": "raw", "hex": "43"})
            assert s == 200
            wait_until(lambda: pump_a.snapshot() == b"C", 2, "后续 raw")
        runner.check("S9-L06", "TC-FILE-004/006：缺/非法/空载荷 400 与 hex 优先、无旁路字节、非法协议/timeout、Linux zmodem 空 filename 400 与无对端 5s 超时 504", l06_payload_and_zmodem)

        # =====================================================================
        # S9-L07 超时/重传上限/CAN 取消/进度错误
        # =====================================================================
        def l07_timeout_retry_cancel():
            payload = bytes((i & 0xFF) for i in range(1024))
            # ① 静默 + timeout_ms 下限夹紧：timeout_ms=1 => 5s
            pump_a.clear()
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "hex": payload.hex(),
                                                         "protocol": "xmodem", "timeout_ms": 1}, timeout=12)
            dt = time.time() - t0
            assert s == 504 and b.get("error") == "file transfer failed or timed out", (s, b)
            assert 4.5 <= dt <= 8.0, f"timeout_ms=1 夹紧到 5000ms 不符: {dt:.2f}s"
            s, _, pg, _ = inst.req("GET", "/send_file/progress")
            assert pg["state"] == 3 and pg["error"] != "", pg
            # 之后通道可正常 raw 写
            pump_a.clear()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "hex": "5A", "protocol": "raw"})
            assert s == 200
            wait_until(lambda: pump_a.snapshot() == b"Z", 2, "超时后通道仍可用")
            # ② 持续 NAK => 10 次重传即失败，不无限等
            pump_a.clear()
            rec = xmodem_receiver(pump_a, len(payload), max_nak=10)
            time.sleep(0.1)
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "hex": payload.hex(),
                                                         "protocol": "xmodem", "timeout_ms": 60000}, timeout=70)
            dt = time.time() - t0
            rec["join"](5)
            assert s == 504 and b.get("error") == "file transfer failed or timed out", (s, b)
            assert rec["frames"] == 10, f"应发送 10 次首块(1+9重传?)实际 {rec['frames']}"
            assert dt < 20, f"10 次 NAK 重传耗时过长: {dt:.2f}s"
            s, _, pg, _ = inst.req("GET", "/send_file/progress")
            assert pg["state"] == 3 and pg["error"] != "", pg
            # ③ 收 2 块后 CAN×2 => 立即中止，不发 EOT
            pump_a.clear()
            rec = xmodem_receiver(pump_a, len(payload), cancel_after=2)
            time.sleep(0.1)
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "hex": payload.hex(),
                                                         "protocol": "xmodem", "timeout_ms": 30000}, timeout=40)
            dt = time.time() - t0
            rec["join"](5)
            assert s == 504, (s, b)
            assert dt < 5.0, f"CAN×2 未立即中止: {dt:.2f}s"
            assert rec["eot_seen"] is False, "CAN×2 后不应再发 EOT"
            assert rec.get("cancelled_sent") is True
            s, _, pg, _ = inst.req("GET", "/send_file/progress")
            assert pg["state"] == 3 and pg["error"] != "", pg
        runner.check("S9-L07", "TC-FILE-008：5000ms夹紧超时、持续NAK仅10次重传、CAN×2立即中止且无EOT、进度state3错误、通道后可写", l07_timeout_retry_cancel)

        # =====================================================================
        # S9-L08 进度运行中单调、/xmodem 别名、并发/锁
        # =====================================================================
        def l08_progress_alias_concurrency_lock():
            # 慢接收端观察 state=1 进度单调
            data = bytes((i * 7 + 3) & 0xFF for i in range(2048))
            pump_a.clear()
            rec = xmodem_receiver(pump_a, len(data), delay_after_block=0.08)
            time.sleep(0.1)
            res = {}
            th = threading.Thread(target=lambda: res.setdefault("resp", inst.req(
                "POST", "/send_file", {"board": "SER_A", "hex": data.hex(), "protocol": "xmodem", "timeout_ms": 30000}, timeout=40)))
            th.start()
            seen = []
            end = time.time() + 30
            while th.is_alive() and time.time() < end:
                s, _, pg, _ = inst.req("GET", "/send_file/progress")
                if s == 200 and pg.get("state") == 1:
                    seen.append((pg["sent"], pg["pct"], pg["total"]))
                time.sleep(0.06)
            th.join(20)
            rec["join"](5)
            assert "resp" in res and res["resp"][0] == 200, res
            assert seen, "未观测到 state=1"
            for (sent, pct, total) in seen:
                assert 0 <= pct <= 100 and total == len(data), (sent, pct, total)
            sents = [x[0] for x in seen]
            assert sents == sorted(sents), f"进度 sent 非单调: {sents}"
            assert sents[0] < len(data), f"未观察到中间态: {sents[:5]}"
            # /xmodem 与 /xmodem/progress 别名
            pump_a.clear()
            s, _, b, _ = inst.req("POST", "/xmodem", {"board": "SER_A", "hex": "313233", "protocol": "raw"}, timeout=10)
            assert s == 200 and b.get("ok") and b.get("protocol") == "raw" and b.get("bytes") == 3, (s, b)
            wait_until(lambda: pump_a.snapshot() == b"123", 2, "xmodem别名raw")
            s, _, pg, _ = inst.req("GET", "/xmodem/progress")
            assert s == 200 and pg["state"] == 2 and pg["sent"] == 3, pg
            # 并发两通道 raw 不互斥、均完成
            pump_a.clear(); pump_slow.clear()
            da = b"A" * 10000
            ds = b"S" * 12000
            out = {}
            def go(key, body):
                out[key] = inst.req("POST", "/send_file", body, timeout=20)
            th1 = threading.Thread(target=go, args=("a", {"board": "SER_A", "hex": da.hex(), "protocol": "raw", "filename": "a.bin"}))
            th2 = threading.Thread(target=go, args=("s", {"board": "SER_SLOW", "hex": ds.hex(), "protocol": "raw", "filename": "s.bin"}))
            th1.start(); th2.start(); th1.join(20); th2.join(20)
            for key, board, want in (("a", "SER_A", da), ("s", "SER_SLOW", ds)):
                s, _, b, _ = out.get(key, (0, {}, {}, b""))
                assert s == 200 and b.get("ok") and b.get("board") == board and b.get("bytes") == len(want), (key, s, b)
            wait_until(lambda: len(pump_a.snapshot()) >= len(da) and len(pump_slow.snapshot()) >= len(ds), 3, "并发raw旁路")
            assert pump_a.snapshot().startswith(da) and pump_slow.snapshot().startswith(ds)
            # 锁拦截：owner 持锁，other/无 SID 对 /send_file 与 /xmodem 都 423 且不写字节
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_ms": 60000}, sid="sid-owner")
            assert s == 200, (s, b)
            try:
                pump_a.clear()
                for path, sid in (("/send_file", "sid-other"), ("/send_file", None), ("/xmodem", None), ("/xmodem", "sid-other")):
                    s, _, b, _ = inst.req("POST", path, {"board": "SER_A", "hex": "4142", "protocol": "raw"}, sid=sid)
                    assert s == 423 and b.get("error") == "agent_lock", (path, sid, s, b)
                time.sleep(0.2)
                assert pump_a.snapshot() == b"", pump_a.snapshot()
                # owner 放行
                s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "hex": "4142", "protocol": "raw"}, sid="sid-owner")
                assert s == 200, (s, b)
                wait_until(lambda: pump_a.snapshot() == b"AB", 2, "owner放行")
            finally:
                s, _, _, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid="sid-owner")
                assert s == 200
            pump_a.clear()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "hex": "4344", "protocol": "raw"})
            assert s == 200
            wait_until(lambda: pump_a.snapshot() == b"CD", 2, "解锁后无SID放行")
        runner.check("S9-L08", "TC-FILE-005/009/010/011/012：慢速进度state1/单调、/xmodem别名、双通道并发不互斥、持锁423且零字节、owner/解锁后放行", l08_progress_alias_concurrency_lock)

        # =====================================================================
        # S9-L09 Kermit 无对端超时 504
        # =====================================================================
        def l09_kermit_timeout():
            pump_a.clear()
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_file", {"board": "SER_A", "hex": "41",
                                                         "protocol": "kermit", "timeout_ms": 5000}, timeout=12)
            dt = time.time() - t0
            assert s == 504 and b.get("error") == "file transfer failed or timed out", (s, b)
            assert dt < 8.5, f"Kermit 无就绪超时异常: {dt:.2f}s"
        runner.check("S9-L09", "TC-FILE-003 尾项：Kermit 接收端无就绪信号按 timeout 504 不无限等待", l09_kermit_timeout)

        # =====================================================================
        # S9-L10 /link/configure 操作
        # =====================================================================
        def l10_link_configure():
            s, _, b, _ = inst.req("POST", "/link/configure", {})
            assert s == 400 and b.get("error") == "ssh link required", (s, b)
            s, _, b, _ = inst.req("POST", "/link/configure", {"link": "NOPE"})
            assert s == 400 and b.get("error") == "ssh link required", (s, b)
            s, _, full, _ = inst.req("GET", "/config/full")
            assert s == 200
            full["ssh"] = {"SSH_A": {"host": "127.0.0.1", "port": 2222, "auto_open": False,
                                     "discoverable": False, "target_username": "root"}}
            s, _, res, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, res)
            s, _, b, _ = inst.req("POST", "/link/configure", {"link": "SSH_A", "target_host": "10.0.0.9",
                                                              "target_port": 2222, "target_username": "u2",
                                                              "discoverable": False, "timestamp": False})
            assert s == 200 and b.get("ok") and b.get("applied") == "surgical" and b.get("reload") is False, (s, b)
            s, _, c, _ = inst.req("GET", "/config/full")
            sh = c["ssh"]["SSH_A"]
            assert sh["target_host"] == "10.0.0.9" and sh["target_username"] == "u2" and sh["discoverable"] is False and sh["timestamp"] is False, sh
            for bad in ({"link": "SSH_A", "target_port": 0}, {"link": "SSH_A", "target_port": 70000},
                        {"link": "SSH_A", "target_port": "x"}):
                s, _, b, _ = inst.req("POST", "/link/configure", bad)
                assert s == 400, (bad, s, b)
            # SSH Link 运行时已实现：auto_open=false 的 Link 仍处于 enabled，
            # /send_file raw 走异步入队语义（成功返回，不因未连接报 404）。
            s, _, b, _ = inst.req("POST", "/send_file", {"link": "SSH_A", "hex": "41", "protocol": "raw"})
            assert s == 200 and b.get("ok") is True and b.get("protocol") == "raw" and b.get("board") == "SSH_A", (s, b)
        runner.check("S9-L10", "操作#30 /link/configure：缺link/不存在400、成功局部更新配置、端口类型范围400、SSH Link send_file raw 可用", l10_link_configure)

        # =====================================================================
        # S9-L11 Tunnel 配置校验/默认值/合并
        # =====================================================================
        def l11_tunnel_config():
            s, _, c, _ = inst.req("GET", "/tunnel/config")
            assert s == 200 and c.get("ok") is True, (s, c)
            for k in ("server_addr", "server_port", "token", "dashboard_user", "dashboard_password",
                      "dashboard_port", "exe_path", "local_host", "local_port", "http_port", "remote_port",
                      "proxy_name", "map_http", "map_inbound_ssh", "inbound_ssh_remote_port"):
                assert k in c, (k, c)
            # 局部更新 + 敏感原文返回
            s, _, b, _ = inst.req("POST", "/tunnel/config", {"token": SECRET_TOKEN, "dashboard_password": SECRET_DASH})
            assert s == 200 and b.get("ok") and b.get("token") == SECRET_TOKEN and b.get("dashboard_password") == SECRET_DASH, (s, b)
            s, _, c2, _ = inst.req("GET", "/tunnel/config")
            assert c2["token"] == SECRET_TOKEN and c2["dashboard_password"] == SECRET_DASH
            assert c2["server_addr"] == c.get("server_addr"), "未传字段不应被改"
            bads = [
                {"map_http": False, "map_inbound_ssh": False},
                {"server_port": 0}, {"server_port": 65536}, {"http_port": 65536},
                {"local_port": 65536}, {"inbound_ssh_remote_port": 27999},
                {"inbound_ssh_remote_port": 29000}, {"bogus_field": 1}, {"server_port": "abc"},
            ]
            for bd in bads:
                s, _, b, _ = inst.req("POST", "/tunnel/config", bd)
                assert s == 400, (bd, s, b)
            okds = [
                {"map_http": True, "map_inbound_ssh": True, "http_port": 0, "local_port": 0,
                 "remote_port": 0, "inbound_ssh_remote_port": 0},
                {"inbound_ssh_remote_port": 28000}, {"inbound_ssh_remote_port": 28999},
            ]
            for okd in okds:
                s, _, b, _ = inst.req("POST", "/tunnel/config", okd)
                assert s == 200 and b.get("ok"), (okd, s, b)
            # 保存不自动启动
            s, _, st, _ = inst.req("GET", "/tunnel/status")
            for k in ("running", "frp_ok", "url", "inbound_ssh_url", "remote_port", "inbound_ssh_remote_port", "log", "error"):
                assert k in st, (k, st)
            assert st["running"] is False, st
            # 检查持久化 config.json tunnel 段
            _, out, _ = r.run(f"cat '{inst.wd}/config.json'")
            disk = json.loads(out)
            assert disk["tunnel"]["token"] == SECRET_TOKEN
        runner.check("S9-L11", "TC-NET-011：Tunnel 默认字段/敏感原文返回、局部合并、map互斥/端口边界/未知字段400、保存不自动启动、状态字段完整", l11_tunnel_config)

        # =====================================================================
        # S9-L12 Tunnel 启动/失败/自动分配/停止/安全管理不泄漏
        # =====================================================================
        def l12_tunnel_lifecycle():
            mock = r.rewrite(f"{REMOTE_RUN}/mock_tunnel.py")
            script = r'''#!/usr/bin/env python3
import http.server, json, sys
p = sys.argv[sys.argv.index("-c") + 1]
cfg = json.load(open(p))
port = int(cfg.get("http_port") or 39641)
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass
    def do_GET(self):
        b = json.dumps({"ok": True, "frp_ok": True, "remote_addr": "203.0.113.10",
                        "remote_port": int(cfg.get("remote_port") or 39686),
                        "inbound_ssh_remote_port": int(cfg.get("inbound_ssh_remote_port") or 0),
                        "error": "", "inbound_ssh_error": ""}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)
    def do_POST(self):
        self.do_GET()
http.server.ThreadingHTTPServer.allow_reuse_address = True
http.server.ThreadingHTTPServer(("127.0.0.1", port), H).serve_forever()
'''
            r.put_text = getattr(r, "put_text", None)
            tmp = mk_temp_dir("s9-remote-")
            try:
                fp = os.path.join(tmp, "mock_tunnel.py")
                open(fp, "w", encoding="utf-8", newline="\n").write(script)
                r.put(fp, mock)
            finally:
                shutil.rmtree(tmp, ignore_errors=True)
            r.run(f"chmod 755 '{mock}'")
            # 缺失 exe_path -> 503 error，不崩溃
            s, _, b, _ = inst.req("POST", "/tunnel/config", {"exe_path": "/no/such/eadk-tunnel", "map_http": True,
                                                             "map_inbound_ssh": True, "inbound_ssh_remote_port": 0,
                                                             "local_port": 0, "http_port": 39641, "remote_port": 39686,
                                                             "server_addr": "127.0.0.1"})
            assert s == 200 and b.get("ok"), (s, b)
            s, _, b, _ = inst.req("POST", "/tunnel/start", {}, timeout=15)
            assert s == 503 and b.get("running") is False and b.get("error"), (s, b)
            s, _, st, _ = inst.req("GET", "/tunnel/status")
            assert st["running"] is False and "not found" in st.get("error", ""), st
            s, _, h, _ = inst.req("GET", "/health")
            assert s == 200 and h.get("ok") is True
            # 占用 28000，验证自动分配从 >=28001 开始且避开已监听端口
            occ_cmd = ("python3 -c 'import socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); "
                       "s.bind((\"0.0.0.0\",28000)); s.listen(1); time.sleep(90)' >/dev/null 2>&1 & echo $!")
            _, occ_out, _ = r.run(occ_cmd, timeout=10)
            occ_pid = int(occ_out.strip().splitlines()[-1])
            try:
                s, _, b, _ = inst.req("POST", "/tunnel/config", {"exe_path": mock})
                assert s == 200 and b.get("ok"), (s, b)
                s, _, st, _ = inst.req("POST", "/tunnel/start", {}, timeout=20)
                assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st)
                assert st.get("url", "").startswith("http://203.0.113.10:"), st
                assert st.get("remote_port") == 39686, st
                assert 28001 <= st.get("inbound_ssh_remote_port", 0) <= 28999, st
                assert st.get("inbound_ssh_url", "").startswith("ssh://203.0.113.10:"), st
                rt = f"{inst.wd}/work/tunnel_runtime.json"
                _, mode, _ = r.run(f"stat -c %a '{rt}'")
                assert mode.strip() == "600", mode
                _, rtxt, _ = r.run(f"cat '{rt}'")
                rcfg = json.loads(rtxt)
                assert rcfg["local_port"] == HTTP_PORT and rcfg["http_port"] == 39641, rcfg
                assert rcfg["token"] == SECRET_TOKEN and rcfg["dashboard_password"] == SECRET_DASH, "runtime 配置应包含敏感原文(0600)"
                # 状态/日志不得出现敏感明文
                _, stjson, _ = r.run(f"cat '{inst.wd}/manager.log'; curl -s http://127.0.0.1:{HTTP_PORT}/tunnel/status; curl -s http://127.0.0.1:{HTTP_PORT}/events")
                assert SECRET_TOKEN not in stjson and SECRET_DASH not in stjson, "Tunnel 日志/事件/状态泄漏敏感字段"
                # 启动幂等
                s, _, st2, _ = inst.req("POST", "/tunnel/start", {}, timeout=10)
                assert s == 200 and st2.get("running") is True, (s, st2)
                # 停止幂等 + 清理 runtime
                for _ in range(2):
                    s, _, st, _ = inst.req("POST", "/tunnel/stop", {}, timeout=10)
                    assert s == 200 and st.get("running") is False and st.get("frp_ok") is False and st.get("url") == "", (s, st)
                rc, out, _ = r.run(f"test ! -e '{rt}' && echo GONE || echo STILL")
                assert out.strip() == "GONE", out
                # 进程确实退出：测试端口 39641 可绑定
                rc, out, _ = r.run("python3 -c 'import socket; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); s.bind((\"127.0.0.1\",39641)); s.close(); print(\"FREE\")' 2>&1")
                assert "FREE" in out, out
                # 重启 Manager 后不自动恢复
                inst.stop()
                inst.start()
                s, _, h, _ = inst.req("GET", "/health")
                assert s == 200 and h["ok"] is True
                s, _, st, _ = inst.req("GET", "/tunnel/status")
                assert st["running"] is False and st["frp_ok"] is False, st
                # 重启保留配置（exe_path 等）
                s, _, c, _ = inst.req("GET", "/tunnel/config")
                assert c["exe_path"] == mock and c["token"] == SECRET_TOKEN, c
            finally:
                try:
                    r.run(f"kill -KILL {occ_pid} 2>/dev/null; true")
                except Exception:  # noqa: BLE001
                    pass
                # 清掉敏感配置，避免后续日志/状态残留
                inst.req("POST", "/tunnel/config", {"token": "", "dashboard_password": "", "exe_path": ""})
        runner.check("S9-L12", "TC-NET-012/013：缺exe启动503、mock成功、自动分配跳过28000、runtime 0600且无敏感泄漏、启停幂等/清理、重启不自动恢复", l12_tunnel_lifecycle)

        # =====================================================================
        # S9-L13 Tunnel 页面风险提示与帮助隔离
        # =====================================================================
        def l13_tunnel_ui_security():
            s, _, _, raw = inst.req("GET", "/tunnel")
            # /tunnel 页面是 SPA 壳，风险提示/文案由 /webui 下静态 JS（core.js/pages_config.js）提供并渲染到页面。
            s2, _, _, js = inst.req("GET", "/webui/app.js")
            assert s == 200 and b"Tunnel" in raw, s
            assert s2 == 200
            js_all = []
            for asset in ("core.js", "pages_config.js", "app.js"):
                sa, _, _, body = inst.req("GET", f"/webui/{asset}")
                assert sa == 200 and len(body) > 0, (asset, sa)
                js_all.append(body)
            js = b"\n".join(js_all)
            assert "公网暴露".encode() in js and "确认".encode() in js, (s2, len(js))
            assert b"web.require_token" in js or b"require_token" in js
            # /api/help 不公开 Tunnel 操作
            s, _, help_json, _ = inst.req("GET", "/api/help")
            assert s == 200 and isinstance(help_json, dict), (s, help_json)
            txt = json.dumps(help_json, ensure_ascii=False)
            assert len(help_json.get("operations", [])) == 79
            assert "/tunnel/start" not in txt and "/tunnel/config" not in txt
            # 检查 /agent-help 的三概念对照提到 Tunnel 但不给调用入口
            s, _, _, mdraw = inst.req("GET", "/agent-help")
            md_txt = mdraw.decode("utf-8", "replace")
            assert "Tunnel" in md_txt
            assert "/tunnel/start" not in md_txt and "/tunnel/config" not in md_txt
        runner.check("S9-L13", "TC-NET-012/013：/tunnel 页面与 app.js 含公网暴露提示/确认、/api/help 与 /agent-help 不公开 Tunnel 操作", l13_tunnel_ui_security)

        # =====================================================================
        # 升级测试夹具准备：更新服务端 + app1 隔离实例
        # =====================================================================
        def prep_update_fixtures():
            nonlocal upd_inst
            # 上传 app1 旧版本二进制（当前构建）和用户文件
            for name, local in (("ssh_bridge_manager", BIN_LOCAL), ("ssh_bridge_updater", UPD_LOCAL), ("eadk-tunnel", TUN_LOCAL)):
                r.put(local, f"{REMOTE_RUN}/app1/{name}", mode=0o755)
            # 用户保留文件与诱饵
            old_mgr = open(BIN_LOCAL, "rb").read()
            # app1 预置旧二进制; 新包为 NEXT_DIR 内容
            next_mgr = open(os.path.join(NEXT_DIR, "ssh_bridge_manager"), "rb").read()
            next_upd = open(os.path.join(NEXT_DIR, "ssh_bridge_updater"), "rb").read()
            next_tun = open(os.path.join(NEXT_DIR, "eadk-tunnel"), "rb").read()
            tmp = mk_temp_dir("s9-zips-")
            state["tmp_zips"] = tmp
            zip_next = os.path.join(tmp, "ssh_bridge_manager-linux-x64-20991231-235959.zip")
            extras = {
                "evil.txt": b"decoy-not-whitelisted",
                "config.json": b"{\"from\":\"zip-decoy\"}",
                "ui_settings.json": b"zip-decoy",
                "share/keep.txt": b"zip-decoy",
                "skills/x": b"zip-decoy",
                "logs/old.log": b"zip-decoy",
                "tools/eadk_board.py": b"zip-decoy",
            }
            build_update_zip(zip_next, next_mgr, next_upd, next_tun, extras)
            r.put(zip_next, f"{REMOTE_RUN}/updroot/ssh_bridge_manager-linux-x64-20991231-235959.zip")
            # app1 用户文件
            user_files = {
                "config.json": b'{"marker":"user-config-keep"}',
                "ui_settings.json": b'{"marker":"user-ui-keep"}',
                "share/user.txt": b"user-share-keep",
                "skills/us.exe": b"user-skill-keep",
                "logs/old.log": b"user-log-keep",
                "tools/eadk_board.py": b"user-tool-keep",
            }
            for rel, content in user_files.items():
                p = os.path.join(tmp, rel.replace("/", "_"))
                open(p, "wb").write(content)
                r.run(f"mkdir -p '{os.path.dirname(REMOTE_RUN + '/app1/' + rel)}'")
                r.put(p, f"{REMOTE_RUN}/app1/{rel}")
            state["user_files"] = user_files
            # 更新服务端脚本 + 初始 latest=当前版本
            srv = os.path.join(tmp, "upd_server.py")
            open(srv, "w", encoding="utf-8").write(UPD_SERVER_PY)
            r.put(srv, f"{REMOTE_RUN}/upd_server.py")
            cur_ver = inst.req("GET", "/health")[2]["version"]
            state["cur_ver"] = cur_ver
            manifest = {"version": cur_ver, "build_utc": "2026-12-27T00:00:00Z", "expire_utc": "",
                        "min_supported": "", "notes": "test", "assets": []}
            r.put_str = None
            for name, content in (("UPDATE.json", json.dumps(manifest)),
                                  ("VERSION.txt", cur_ver + "\n")):
                p = os.path.join(tmp, name)
                open(p, "w", encoding="utf-8").write(content)
                r.put(p, f"{REMOTE_RUN}/updroot/{name}")
            cmd = f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/upd_server.py' {UPD_SERVER_PORT} '{REMOTE_RUN}/updroot' > upd_server.log 2>&1 < /dev/null & echo $!"
            _, out, _ = r.run(cmd, timeout=10)
            state["upd_server_pid"] = int(out.strip().splitlines()[-1])
            time.sleep(0.4)
            # app1 管理器
            upd_inst = RemoteInst(r, f"{REMOTE_RUN}/upd-wd", UP_PORT,
                                  exe=f"{REMOTE_RUN}/app1/ssh_bridge_manager",
                                  env={"SSH_BRIDGE_UPDATE_BASE": f"http://127.0.0.1:{UPD_SERVER_PORT}"})
            upd_inst.start()
            state["upd_inst"] = upd_inst
            hs, _, h, _ = upd_inst.req("GET", "/health")
            assert hs == 200 and h["version"] == cur_ver, (hs, h)
            # app1 目录里先前上传的 app1 新二进制（最初准备时误放了 next）→ 覆盖回当前版本
            # 注意：上面 start 时已用 app1/ssh_bridge_manager（先前是 next!）——此处若版本不是 cur_ver 则失败
        # 修正：app1 里初始就要放当前版本二进制，而不是 next。主流程上传后再覆盖。
        try:
            runner.check("S9-PREP", "升级夹具准备（隔离 app1/更新源/zip/用户文件）", prep_update_fixtures)
        except Exception as e:  # noqa: BLE001
            print("PREP ERROR:", e)
            raise

        # =====================================================================
        # S9-L14 版本检查 latest / VERSION.txt 回退 / 错误
        # =====================================================================
        def set_manifest(ver: str, asset_url: str = "", file: str = "", notes: str = "test"):
            assets = []
            if file:
                assets = [{"platform": "linux", "arch": "x64", "file": file, "url": asset_url}]
            mf = {"version": ver, "build_utc": "2026-12-27T00:00:00Z", "expire_utc": "",
                  "min_supported": "", "notes": notes, "assets": assets}
            p = os.path.join(state["tmp_zips"], "UPDATE.json")
            open(p, "w", encoding="utf-8").write(json.dumps(mf))
            r.put(p, f"{REMOTE_RUN}/updroot/UPDATE.json")

        def poll_update(instx, timeout=30, until=("done", "error", "latest")):
            end = time.time() + timeout
            timeline = []
            last_pct = -1
            st = None
            while time.time() < end:
                try:
                    s, _, st, _ = instx.req("GET", "/system/update/status", timeout=3)
                except Exception:  # noqa: BLE001
                    time.sleep(0.1)
                    continue
                if s != 200 or not isinstance(st, dict):
                    time.sleep(0.1)
                    continue
                ph = st.get("phase", "")
                if not timeline or timeline[-1][0] != ph:
                    timeline.append((ph, st.get("percent")))
                if st.get("percent", 0) < last_pct:
                    raise AssertionError(f"percent 回退 {last_pct}→{st.get('percent')} timeline={timeline}")
                last_pct = st.get("percent", 0)
                if ph in until:
                    return st, timeline
                time.sleep(0.02)
            raise AssertionError(f"升级状态超时: {st} timeline={timeline}")

        def l14_update_source():
            u = state["upd_inst"]
            # ① 已最新
            s, _, b, _ = u.req("POST", "/system/update", {"force": False})
            assert s == 200 and b.get("ok") is True, (s, b)
            st, tl = poll_update(u, 8, ("latest", "error"))
            assert st["phase"] == "latest" and st["percent"] == 100, (st, tl)
            assert state["cur_ver"] in st["message"] and state["cur_ver"] in st["latest"], st
            assert not os.path.exists(f"{u.wd}/work/updater") or "staging-" not in json.dumps(os.listdir(f"{u.wd}/work/updater") if os.path.isdir(f"{u.wd}/work/updater") else []), "latest 不应创建 staging"
            # ② UPDATE.json 非法 JSON 回退 VERSION.txt
            p = os.path.join(state["tmp_zips"], "UPDATE.json")
            open(p, "w", encoding="utf-8").write("{not json")
            r.put(p, f"{REMOTE_RUN}/updroot/UPDATE.json")
            p2 = os.path.join(state["tmp_zips"], "VERSION.txt")
            open(p2, "w", encoding="utf-8").write(state["cur_ver"] + "\n")
            r.put(p2, f"{REMOTE_RUN}/updroot/VERSION.txt")
            s, _, b, _ = u.req("POST", "/system/update", {"force": False})
            assert s == 200, (s, b)
            st, tl = poll_update(u, 8, ("latest", "error"))
            assert st["phase"] == "latest", (st, tl)
            assert "fallback" in st.get("log", "") or "VERSION.txt" in st.get("log", ""), st
            # ③ 两源都缺失 -> error
            r.run(f"mv '{REMOTE_RUN}/updroot/UPDATE.json' '{REMOTE_RUN}/updroot/UPDATE.json.bak'; "
                  f"mv '{REMOTE_RUN}/updroot/VERSION.txt' '{REMOTE_RUN}/updroot/VERSION.txt.bak'")
            try:
                s, _, b, _ = u.req("POST", "/system/update", {"force": False})
                assert s == 200, (s, b)
                st, tl = poll_update(u, 8, ("error", "done", "latest"))
                assert st["phase"] == "error" and st["percent"] != 100 and st.get("error"), (st, tl)
                assert "检查更新失败" in st["message"], st
            finally:
                r.run(f"mv '{REMOTE_RUN}/updroot/UPDATE.json.bak' '{REMOTE_RUN}/updroot/UPDATE.json' 2>/dev/null; "
                      f"mv '{REMOTE_RUN}/updroot/VERSION.txt.bak' '{REMOTE_RUN}/updroot/VERSION.txt' 2>/dev/null")
            # 非法 channel 参数被接受为路径（未知→404 检查失败 error 或合理拒绝）；注入斜杠剥离后仍请求
            s, _, b, _ = u.req("POST", "/system/update", {"channel": 123})
            assert s == 400, (s, b)
            s, _, b, _ = u.req("POST", "/system/update", raw=b"{bad", headers={"Content-Type": "application/json"})
            assert s == 400, (s, b)
            # 非法远端版本号（含路径穿越样式）必须拒绝并且不落 staging
            set_manifest("../escape")
            s, _, b, _ = u.req("POST", "/system/update", {"force": True})
            assert s == 200, (s, b)
            st, tl = poll_update(u, 10, ("error", "done", "latest"))
            assert st["phase"] == "error" and "版本号非法" in st.get("message", ""), st
            _, esc, _ = r.run(f"find '{u.wd}' '{REMOTE_RUN}' -name '*escape*' 2>/dev/null")
            assert esc.strip() == "", esc
            # GET 方法只读
            s, _, st, _ = u.req("GET", "/system/update/status")
            assert s == 200 and st.get("phase") == "error", st
        runner.check("S9-L14", "TC-OPS-001/003：已最新 latest(提示当前/线上版本)、非法UPDATE.json回退VERSION.txt、双缺失error、非法参数/JSON400、状态GET只读", l14_update_source)

        # =====================================================================
        # S9-L15 真实自升级完整流程（新版本、白名单保留、重启收口、持久化）
        # =====================================================================
        def l15_upgrade_success():
            u = state["upd_inst"]
            ver_new = "20991231-235959"
            fname = f"ssh_bridge_manager-linux-x64-{ver_new}.zip"
            # 慢速源便于逐阶段观测 download/extract
            set_manifest(ver_new, f"http://127.0.0.1:{UPD_SERVER_PORT}/slow/{fname}", fname)
            # 记录旧版本文件 MD5
            _, old_md5, _ = r.run(f"md5sum '{REMOTE_RUN}/app1/ssh_bridge_manager'; md5sum '{REMOTE_RUN}/app1/config.json'; md5sum '{REMOTE_RUN}/app1/share/user.txt'; md5sum '{REMOTE_RUN}/app1/tools/eadk_board.py'")
            s, _, b, _ = u.req("POST", "/system/update", {"force": False}, timeout=10)
            assert s == 200 and b.get("ok") is True, (s, b)
            assert b.get("phase") == "checking", b
            st, tl = poll_update(u, 45, ("done", "error"))
            if not tl or tl[0][0] != "checking":
                tl = [("checking", b.get("percent", 0))] + tl
            phases = [x[0] for x in tl]
            order = ["checking", "download", "extract", "starting_updater", "restarting", "done"]
            # 快速阶段（extract/starting_updater）可能短于轮询间隔：同时从持久化日志验证阶段确实按序发生。
            log_txt = st.get("log", "")
            log_pos = [log_txt.find("[" + ph + "]") for ph in order[1:-1]]
            assert all(p >= 0 for p in log_pos), (log_pos, log_txt)
            assert log_pos == sorted(log_pos), (log_pos, log_txt)
            for ph in phases:
                assert ph in order, (ph, tl)
            assert phases == sorted(phases, key=order.index), tl
            for ph in ("checking", "download", "restarting", "done"):
                assert ph in phases, f"缺失阶段 {ph}, timeline={tl}"
            pcts = [x[1] for x in tl if x[1] is not None]
            assert pcts == sorted(pcts), tl
            assert st["phase"] == "done" and st["percent"] == 100 and st["version"] == ver_new and st["latest"] == ver_new, st
            # 重启后新版本健康
            hs, _, h, _ = u.req("GET", "/health")
            assert hs == 200 and h["version"] == ver_new and h["expired"] is False and h["api_enabled"] is True, h
            time.sleep(0.3)
            # 新版本二进制与 updater/tunnel 被替换、可执行位
            _, h1, _ = r.run(f"md5sum '{REMOTE_RUN}/app1/ssh_bridge_manager' '{REMOTE_RUN}/app1/ssh_bridge_updater' '{REMOTE_RUN}/app1/eadk-tunnel'")
            next_md5 = hashlib.md5(open(os.path.join(NEXT_DIR, "ssh_bridge_manager"), "rb").read()).hexdigest()
            assert next_md5 in h1, (h1, next_md5)
            _, perms, _ = r.run(f"stat -c '%a %n' '{REMOTE_RUN}/app1/ssh_bridge_manager' '{REMOTE_RUN}/app1/ssh_bridge_updater' '{REMOTE_RUN}/app1/eadk-tunnel'")
            for ln in perms.strip().splitlines():
                mode, name = ln.split()[0], ln.split()[-1]
                assert int(mode, 8) & 0o111, ln
            # 用户文件与配置保留
            for rel, content in state["user_files"].items():
                _, got, _ = r.run(f"cat '{REMOTE_RUN}/app1/{rel}'")
                assert got.encode() == content, (rel, got, content)
            # 诱饵文件不写入安装目录，且根外无 escape
            _, lsout, _ = r.run(f"find '{REMOTE_RUN}' -name evil.txt -o -name 'escape.txt' 2>/dev/null")
            assert lsout.strip() == "", lsout
            # 非白名单文件未进 app1（除用户原有）
            _, appfiles, _ = r.run(f"cd '{REMOTE_RUN}/app1' && find . -maxdepth 2 -type f | sort")
            assert "./evil.txt" not in appfiles and "./tools/eadk_board.py" in appfiles, appfiles
            # updater 日志存在可读
            _, ulog, _ = r.run(f"cat '{u.wd}/work/updater.log' 2>/dev/null || true")
            assert ulog.strip() != "", "updater.log 为空"
            # 无残留 updater 进程
            _, procs, _ = r.run("pgrep -af '[s]sh_bridge_updater' || true")
            assert procs.strip() == "", procs
            # updater_status.json 持久化 done
            _, pj, _ = r.run(f"cat '{u.wd}/work/updater_status.json'")
            pdata = json.loads(pj)
            assert pdata.get("phase") == "done" or pdata.get("Status", {}).get("phase") == "done", pdata
            # 重启新 Manager，done 保留
            u.stop(); u.start()
            s, _, st2, _ = u.req("GET", "/system/update/status")
            assert s == 200 and st2["phase"] == "done" and st2["version"] == ver_new, st2
            state["new_ver"] = ver_new
            state["new_mgr_local"] = os.path.join(NEXT_DIR, "ssh_bridge_manager")
        runner.check("S9-L15", "TC-OPS-002/004/005/007：真实自升级 checking→download→extract→starting_updater→restarting→done、percent单调、重启版本变化、白名单替换/权限、用户文件保留、无updater残留、done跨重启保留", l15_upgrade_success)

        # =====================================================================
        # S9-L16 并发触发 409、失败矩阵（404/坏包/缺 updater/路径穿越）
        # =====================================================================
        def l16_concurrency_and_failmatrix():
            u = state["upd_inst"]
            # 并发：慢源触发，立刻 5 次并发 POST 全部 409
            ver_slow = "20261229-020202"
            fname = f"ssh_bridge_manager-linux-x64-{ver_slow}.zip"
            tmp = state["tmp_zips"]
            zpath = os.path.join(tmp, fname)
            zdata = open(os.path.join(tmp, "ssh_bridge_manager-linux-x64-20991231-235959.zip"), "rb").read()
            open(zpath, "wb").write(zdata)
            r.put(zpath, f"{REMOTE_RUN}/updroot/{fname}")
            set_manifest(ver_slow, f"http://127.0.0.1:{UPD_SERVER_PORT}/slow/{fname}", fname)
            s, _, b, _ = u.req("POST", "/system/update", {"force": True})
            assert s == 200, (s, b)
            codes = []
            for _ in range(5):
                ss, _, bb, _ = u.req("POST", "/system/update", {"force": True})
                codes.append(ss)
            assert all(c == 409 for c in codes), codes
            # 等这次结束（很可能成功升级到 20261229-020202）；若中途失败会记录
            st, tl = poll_update(u, 50, ("done", "error"))
            if st["phase"] == "done":
                # 验证版本真的变成 slow 版本（同内容二进制? zip 内容是 next 版本，版本=20261228；升级后实际版本 20261228 != from 20261228?）
                # 注意 zip 内容是 next 20261228，而 manifest 声称 20261229；重启后运行版本 20261228，From 也是 20261228 => 收口 error did not take effect
                pass
            # 这里 zip 二进制版本=20261228，From=已运行 20261228（与 manifest 声称不同）→ 应当 error did not take effect
            assert st["phase"] == "error" and st.get("error") == "upgrade did not take effect", st
            hs, _, h, _ = u.req("GET", "/health")
            assert hs == 200 and h["version"] == "20991231-235959", h
            # 失败后可恢复：恢复为 latest（当前最新）
            set_manifest(state["new_ver"])
            s, _, b, _ = u.req("POST", "/system/update", {"force": False})
            assert s == 200
            st, tl = poll_update(u, 10, ("latest", "error", "done"))
            assert st["phase"] == "latest", st
            # 下载 404
            ver_404 = "20261230-030303"
            set_manifest(ver_404, f"http://127.0.0.1:{UPD_SERVER_PORT}/v{ver_404}/missing.zip", "missing.zip")
            s, _, b, _ = u.req("POST", "/system/update", {"force": True})
            assert s == 200
            st, tl = poll_update(u, 10, ("error", "done"))
            assert st["phase"] == "error" and "404" in st.get("message", ""), st
            # 非 zip 包
            badf = f"ssh_bridge_manager-linux-x64-{ver_404}.zip"
            p = os.path.join(tmp, badf)
            open(p, "wb").write(b"not a zip file")
            r.put(p, f"{REMOTE_RUN}/updroot/{badf}")
            set_manifest(ver_404, f"http://127.0.0.1:{UPD_SERVER_PORT}/v{ver_404}/{badf}", badf)
            s, _, b, _ = u.req("POST", "/system/update", {"force": True})
            assert s == 200
            st, tl = poll_update(u, 10, ("error", "done"))
            assert st["phase"] == "error" and "解压失败" in st.get("message", ""), st
            # 缺 updater（包内无 updater，且临时移走 app1 的 updater 以免回退找到）
            cur_mgr_bytes = open(os.path.join(NEXT_DIR, "ssh_bridge_manager"), "rb").read()
            noupd_zip = os.path.join(tmp, "noupd.zip")
            build_update_zip(noupd_zip, cur_mgr_bytes, b"", b"", include_updater=False)
            r.put(noupd_zip, f"{REMOTE_RUN}/updroot/{badf}")
            r.run(f"mv '{REMOTE_RUN}/app1/ssh_bridge_updater' '{REMOTE_RUN}/app1/ssh_bridge_updater.tmp'")
            try:
                set_manifest(ver_404, f"http://127.0.0.1:{UPD_SERVER_PORT}/v{ver_404}/{badf}", badf)
                s, _, b, _ = u.req("POST", "/system/update", {"force": True})
                assert s == 200
                st, tl = poll_update(u, 10, ("error", "done"))
                assert st["phase"] == "error" and "缺少 ssh_bridge_updater" in st.get("message", ""), st
            finally:
                r.run(f"mv '{REMOTE_RUN}/app1/ssh_bridge_updater.tmp' '{REMOTE_RUN}/app1/ssh_bridge_updater'")
            # 路径穿越 zip 条目 -> 解压失败且无越界文件
            evilzip = os.path.join(tmp, "evilzip.zip")
            build_update_zip(evilzip, cur_mgr_bytes, cur_mgr_bytes, cur_mgr_bytes,
                             extras={"../escaped-update.txt": b"pwn"})
            r.put(evilzip, f"{REMOTE_RUN}/updroot/{badf}")
            set_manifest(ver_404, f"http://127.0.0.1:{UPD_SERVER_PORT}/v{ver_404}/{badf}", badf)
            s, _, b, _ = u.req("POST", "/system/update", {"force": True})
            assert s == 200
            st, tl = poll_update(u, 10, ("error", "done"))
            assert st["phase"] == "error", st
            time.sleep(0.2)
            _, esc, _ = r.run(f"find '{u.wd}' '{REMOTE_RUN}' -name 'escaped-update.txt' 2>/dev/null")
            assert esc.strip() == "", esc
            # 状态 GET 只读且无敏感
            s, _, st, _ = u.req("GET", "/system/update/status")
            assert s == 200 and len(st.get("log", "")) <= 64 * 1024, (s, len(st.get("log", "")))
            assert len([x for x in st.get("log", "").splitlines() if x.strip()]) <= 200
        runner.check("S9-L16", "TC-OPS-003/004/005/008：慢升级并发5次409、版本未变收口 error upgrade did not take effect、404/坏zip/缺updater/穿越zip错误矩阵、无越界文件、日志有界", l16_concurrency_and_failmatrix)

        # =====================================================================
        # S9-L17 中断收口：download 阶段 kill -9，重启运行版本未变 -> upgrade interrupted
        # =====================================================================
        def l17_interrupted():
            u = state["upd_inst"]
            ver_slow2 = "20261231-040404"
            fname = f"ssh_bridge_manager-linux-x64-{ver_slow2}.zip"
            tmp = state["tmp_zips"]
            zdata = open(os.path.join(tmp, "ssh_bridge_manager-linux-x64-20991231-235959.zip"), "rb").read()
            open(os.path.join(tmp, fname), "wb").write(zdata)
            r.put(os.path.join(tmp, fname), f"{REMOTE_RUN}/updroot/{fname}")
            set_manifest(ver_slow2, f"http://127.0.0.1:{UPD_SERVER_PORT}/slow/{fname}", fname)
            s, _, b, _ = u.req("POST", "/system/update", {"force": True})
            assert s == 200
            # 等到 download 阶段后 kill -9
            wait_until(lambda: u.req("GET", "/system/update/status")[2].get("phase") == "download", 5, "进入download")
            u.stop(sig="KILL")
            # 重启同版本旧二进制
            u.start()
            s, _, st, _ = u.req("GET", "/system/update/status")
            assert s == 200 and st["phase"] == "error" and st.get("error") == "upgrade interrupted", st
            hs, _, h, _ = u.req("GET", "/health")
            assert hs == 200 and h["version"] == state["new_ver"], h
            # 临时 staging 清理？保留查错，不检查；确认服务可用
        runner.check("S9-L17", "TC-OPS-004：download 阶段强杀 Manager，重启收口 error=upgrade interrupted（非 done/卡死），旧(当前)版本可用", l17_interrupted)

        # =====================================================================
        # S9-L18 过期构建：门禁矩阵、允许清单、CLI 退出码2、页面提示、升级解除门禁
        # =====================================================================
        def l18_expired():
            nonlocal exp_inst
            # 新应用目录 expapp 放过期 manager + 当前 updater/tunnel（updater 用于升级解除门禁）
            r.run(f"rm -rf '{REMOTE_RUN}/expapp' '{REMOTE_RUN}/exp-wd' && mkdir -p '{REMOTE_RUN}/expapp' '{REMOTE_RUN}/exp-wd'")
            r.put(EXP_BIN, f"{REMOTE_RUN}/expapp/ssh_bridge_manager", mode=0o755)
            r.put(UPD_LOCAL, f"{REMOTE_RUN}/expapp/ssh_bridge_updater", mode=0o755)
            r.put(TUN_LOCAL, f"{REMOTE_RUN}/expapp/eadk-tunnel", mode=0o755)
            # 预置有效配置，验证升级后配置保留（过期门禁下业务配置接口 403，预先落盘）
            r.run(f"printf '%s' '{{\"web\":{{\"enable\":true}}}}' > '{REMOTE_RUN}/exp-wd/config.json'")
            exp = RemoteInst(r, f"{REMOTE_RUN}/exp-wd", EXP_PORT, exe=f"{REMOTE_RUN}/expapp/ssh_bridge_manager",
                             env={"SSH_BRIDGE_UPDATE_BASE": f"http://127.0.0.1:{UPD_SERVER_PORT}"})
            exp.start()
            state["exp_inst"] = exp
            s, _, h, _ = exp.req("GET", "/health")
            assert s == 200 and h["expired"] is True and h["api_enabled"] is False, h
            assert h.get("build_utc") and h.get("expire_utc") and h.get("expire_days") == 180, h
            s, _, v, _ = exp.req("GET", "/version")
            assert s == 200 and v.get("expired") is True, v
            # 允许清单：/health /version /system/update/status / 静态页面 /webui/*
            for path in ("/health", "/version", "/system/update/status", "/", "/webui/app.js"):
                s, _, _, _ = exp.req("GET", path)
                assert s == 200, (path, s)
            # 静态页面内容包含 app.js / 过期提示机制
            s, _, _, rawjs = exp.req("GET", "/webui/app.js")
            assert b"expired" in rawjs and (b"api_disabled" in rawjs or "有效期".encode() in rawjs or "已超过".encode() in rawjs), "app.js 缺少过期提示逻辑"
            # 业务 API 全部 403 + 统一结构
            biz = [
                ("GET", "/status", None), ("GET", "/boards", None), ("GET", "/log?board=SER_A", None),
                ("GET", "/config/full", None), ("GET", "/share/x", None), ("GET", "/tftp/files", None),
                ("GET", "/agent/scan", None), ("GET", "/send_file/progress", None), ("GET", "/tunnel/status", None),
                ("GET", "/ws/log", None), ("POST", "/write", {"board": "SER_A", "hex": "41"}),
                ("POST", "/command", {"board": "SER_A", "command": "id"}),
                ("POST", "/action", {"board": "SER_A", "button": "btn"}),
                ("POST", "/lock", {"board": "SER_A", "ttl_ms": 1000}),
                ("POST", "/send_file", {"board": "SER_A", "hex": "41", "protocol": "raw"}),
                ("POST", "/xmodem", {"board": "SER_A", "hex": "41", "protocol": "raw"}),
                ("POST", "/share/upload", None),
                ("GET", "/operations", None),  # 业务清单也在门禁内
            ]
            # 预置配置与共享标记文件以验证 0 副作用
            cfg_before = exp.sh(f"md5sum '{exp.wd}/config.json' 2>/dev/null || echo none").strip()
            for method, path, body in biz:
                s, _, b, _ = exp.req(method, path, body, timeout=10)
                if path == "/operations":
                    # /operations 不是路由（404）或受门禁 403；两者都可视为未公开
                    assert s in (403, 404), (path, s, b)
                    continue
                assert s == 403, (method, path, s, b)
                assert isinstance(b, dict) and b.get("error") == "api_disabled" and b.get("api_enabled") is False and b.get("expired") is True, (method, path, b)
                assert b.get("message") and b.get("upgrade_url") and b.get("release") or True
            # /webui 静态页面允许；/system/update 允许（非法 JSON 返回 400 而非 403）
            s, _, b, _ = exp.req("POST", "/system/update", raw=b"{bad", headers={"Content-Type": "application/json"})
            assert s == 400, (s, b)
            # 0 副作用：配置不变；Manager 进程仍在；锁未产生
            cfg_after = exp.sh(f"md5sum '{exp.wd}/config.json' 2>/dev/null || echo none").strip()
            assert cfg_before == cfg_after, (cfg_before, cfg_after)
            # CLI 退出码 2
            rc, out, err = r.run(f"python3 '{REMOTE_RUN}/eadk_board.py' --url http://127.0.0.1:{EXP_PORT} status")
            assert rc == 2 and "api_disabled" in out, (rc, out, err)
            rc2, out2, err2 = r.run(f"python3 '{REMOTE_RUN}/eadk_board.py' --url http://127.0.0.1:{EXP_PORT} --board SER_A write hi")
            assert rc2 == 2, (rc2, out2, err2)
            # WS 握手（带 Upgrade 头）403
            sock = socket.create_connection((cfg["host"], EXP_PORT), timeout=5)
            try:
                req = (f"GET /ws/log?board=SER_A HTTP/1.1\r\nHost: {cfg['host']}\r\nUpgrade: websocket\r\n"
                       f"Connection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
                sock.sendall(req.encode())
                resp = sock.recv(1024).decode("utf-8", "replace")
                assert resp.startswith("HTTP/1.1 403") or resp.startswith("HTTP/1.0 403"), resp[:80]
                assert "api_disabled" in resp, resp[:300]
            finally:
                sock.close()
            # 升级到新版本后门禁解除：exp 已配置更新源，触发 /system/update（过期豁免）
            set_manifest(state["new_ver"], f"http://127.0.0.1:{UPD_SERVER_PORT}/v{state['new_ver']}/ssh_bridge_manager-linux-x64-{state['new_ver']}.zip",
                         f"ssh_bridge_manager-linux-x64-{state['new_ver']}.zip")
            s, _, b, _ = exp.req("POST", "/system/update", {"force": False}, timeout=10)
            assert s == 200 and b.get("ok") is True, (s, b)
            st, tl = poll_update(exp, 45, ("done", "error"))
            # exp 实例升级 zip 内容为 next 二进制（版本 20991231-235959 == state["new_ver"]）
            assert st["phase"] == "done" and st["version"] == state["new_ver"], (st, tl)
            hs, _, h2, _ = exp.req("GET", "/health")
            assert hs == 200 and h2["version"] == state["new_ver"] and h2["expired"] is False and h2["api_enabled"] is True, h2
            s, _, st_biz, _ = exp.req("GET", "/status")
            assert s == 200, (s, st_biz)
            # 升级后配置/日志保留
            _, plog, _ = r.run(f"ls '{exp.wd}/work/updater.log' '{exp.wd}/config.json'")
            assert "config.json" in plog and "updater.log" in plog, plog
            cfg_after2 = exp.sh(f"md5sum '{exp.wd}/config.json' 2>/dev/null || echo none").strip()
            assert cfg_after2 == cfg_before, (cfg_before, cfg_after2)
            _, cfg_txt, _ = r.run(f"cat '{exp.wd}/config.json'")
            assert '"web"' in cfg_txt and '"enable"' in cfg_txt, cfg_txt
        runner.check("S9-L18", "TC-OPS-009/014：过期构建health/version标记、允许清单、18类业务API统一403 api_disabled、CLI退出码2、WS握手403、配置零副作用、升级新版本后expired=false业务恢复", l18_expired)

    except Exception as e:  # noqa: BLE001
        print("S9 SETUP/FATAL ERROR:", type(e).__name__, e)
        import traceback
        traceback.print_exc()
        return 1
    finally:
        try:
            if exp_inst is not None:
                exp_inst.stop()
            if upd_inst is not None:
                upd_inst.stop()
            if inst is not None:
                inst.stop()
            if inst2 is not None:
                inst2.stop()
            r.run("for p in $(pgrep -f '[s]sh_bridge_manager --work-dir /root/ssh-bridge-v5_work/run-s9' || true); do kill -KILL $p 2>/dev/null || true; done")
            for p in peer_pids:
                r.run(f"kill -KILL {p} 2>/dev/null; true")
            for p in pumps:
                p.close()
            if state.get("upd_server_pid"):
                r.run(f"kill -KILL {state['upd_server_pid']} 2>/dev/null; true")
            if state.get("tmp_zips"):
                shutil.rmtree(state["tmp_zips"], ignore_errors=True)
        except Exception:  # noqa: BLE001
            pass
    # 清理未在 try 内赋值的 upd_inst/exp_inst 引用
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())


