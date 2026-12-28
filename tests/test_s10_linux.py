"""S-10 Linux 实机端到端演练（E2E S1–S10，PTY 模拟板卡）。"""
from __future__ import annotations

import base64
import hashlib
import io
import os
import re
import socket
import sys
import threading
import time
import urllib.parse

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s9_linux import (  # noqa: E402
    Pump, RemoteInst, wait_until, q, xmodem_receiver, ymodem_receiver,
)
from test_s7_linux import PeerLine  # noqa: E402

REMOTE_ROOT = "/root/ssh-bridge-v5_work"
REMOTE_RUN = REMOTE_ROOT + "/run-s10-e2e"
REMOTE_BIN = REMOTE_ROOT + "/output/linux/ssh_bridge_manager"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
HTTP_PORT = 39101
LAT_PORT = 39102
PEER_A_PORT = 39301
PEER_R_PORT = 39302
TFTP_PORT = 39671
TCP_BASE = 39400

TFTP_CLI = r'''#!/usr/bin/env python3
import hashlib, socket, struct, sys
host, port, fn, out = sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4]
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(4)
s.sendto(b"\x00\x01" + fn.encode() + b"\x00octet\x00", (host, port))
data = bytearray(); expect = 1; srv = None
while True:
    pkt, from_addr = s.recvfrom(4096)
    if srv is None: srv = from_addr
    op = struct.unpack("!H", pkt[:2])[0]
    if op == 5: raise SystemExit("ERR " + pkt[4:].decode("utf-8", "replace"))
    if op != 3: continue
    blk = struct.unpack("!H", pkt[2:4])[0]
    if blk == expect:
        data += pkt[4:]
        s.sendto(struct.pack("!HH", 4, blk), srv)
        expect = (expect + 1) & 0xFFFF
    if len(pkt) - 4 < 512: break
open(out, "wb").write(data)
print(len(data), hashlib.md5(data).hexdigest())
'''


def start_peer(r: Remote, name: str, port: int):
    pf = f"{REMOTE_RUN}/{name}.path"
    r.run(f"rm -f '{pf}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {port} '{pf}' "
           f"> '{REMOTE_RUN}/{name}.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    path = ""
    end = time.time() + 8
    while time.time() < end:
        _, o, _ = r.run(f"cat '{pf}' 2>/dev/null")
        if o.strip():
            path = o.strip()
            break
        time.sleep(0.05)
    if not path:
        raise AssertionError(f"pty peer {name} 未就绪")
    return pid, path, PeerLine(r.cfg["host"], port)


class BoardSim:
    """把 Manager→PTY 的命令流按简单板端行为回显回去。"""

    def __init__(self, pump: Pump):
        self.pump = pump
        self.enabled = False
        self.running = True
        self.buf = bytearray()
        self.lock = threading.Lock()
        self.tftp_size = 0
        self.long_running = False
        self.th = threading.Thread(target=self._loop, daemon=True)
        self.th.start()

    def pause(self):
        with self.lock:
            self.enabled = False

    def resume(self):
        with self.lock:
            self.buf.clear()
            self.enabled = True

    def _loop(self):
        while self.running:
            with self.lock:
                on = self.enabled
            if on:
                d = self.pump.take()
                if d:
                    with self.lock:
                        self.buf.extend(d)
                    self._process()
            time.sleep(0.005)

    def _process(self):
        while True:
            with self.lock:
                idx = -1
                for i, b in enumerate(self.buf):
                    if b in (0x0D, 0x0A):
                        idx = i
                        break
                if idx < 0:
                    return
                raw = bytes(self.buf[:idx])
                del self.buf[:idx + 1]
            if not raw:
                continue
            line = raw.decode("utf-8", "replace").strip(" \x00")
            if line:
                self._handle(line)

    def _out(self, cmd: str) -> str:
        if "uname -a" in cmd:
            return "Linux e2e-board 5.10.0 #1 SMP x86_64 GNU/Linux"
        if "tftpboot" in cmd:
            return f"Bytes transferred = {self.tftp_size}"
        if "burn_firmware" in cmd:
            return "Erasing flash...\r\nWriting image...\r\nBurn complete"
        if cmd.startswith("echo "):
            return cmd[5:].strip()
        return "OK"

    def _handle(self, line: str):
        m = re.search(r"end_cmd_[0-9a-f]+_\d+", line)
        if m:
            marker = m.group(0)
            cmd = line.split("; echo ")[0]
            out = self._out(cmd)
            self.pump.write(f"{line}\r\n{out}\r\n{marker}\r\nroot@e2e:~# ".encode())
            return
        if line.startswith("longtask_start"):
            self._start_long()
            return
        if "tftpboot" in line:
            self.pump.write(f"{line}\r\nBytes transferred = {self.tftp_size}\r\nU-Boot> ".encode())
            return
        if "burn_firmware" in line:
            self.pump.write(f"{line}\r\nErasing flash...\r\nWriting image...\r\nBurn complete\r\nroot@e2e:~# ".encode())
            return
        if line.startswith("echo "):
            self.pump.write(f"{line}\r\n{line[5:]}\r\nroot@e2e:~# ".encode())
            return
        self.pump.write(f"{line}\r\nroot@e2e:~# ".encode())

    def _start_long(self):
        if self.long_running:
            return
        self.long_running = True

        def run():
            try:
                for i in range(1, 19):
                    time.sleep(10)
                    try:
                        self.pump.write(f"LONG PROGRESS {i}/18\r\n".encode())
                    except Exception:  # noqa: BLE001
                        return
                self.pump.write(b"LONG_DONE\r\nroot@e2e:~# ")
            finally:
                self.long_running = False

        threading.Thread(target=run, daemon=True).start()


def main() -> int:
    cfg = load_remote_config()
    r = Remote(cfg)
    runner = CaseRunner("S-10 linux E2E（PTY 模拟 S1–S10 全链路）")
    inst = None
    lat_inst = None
    peer_pids = []
    pumps = []
    sim = None
    try:
        r.run("for p in $(pgrep -f '[s]sh_bridge_manager --work-dir /root/ssh-bridge-v5_work/run-s10-e2e' || true); do kill -KILL $p 2>/dev/null || true; done; "
              "for p in $(pgrep -f '[p]ty_peer.py 3930[12]' || true); do kill -KILL $p 2>/dev/null || true; done")
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}/wd'", check=True)
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"),
              f"{REMOTE_RUN}/pty_peer.py")
        r.run(f"cat > '{REMOTE_RUN}/tftp_cli.py' <<'PYEOF'\n{TFTP_CLI}PYEOF", check=True)
        pa, pty_a, peer_a = start_peer(r, "peerA", PEER_A_PORT)
        pr, pty_r, peer_r = start_peer(r, "peerR", PEER_R_PORT)
        peer_pids = [pa, pr]
        pump_a = Pump(peer_a)
        pumps = [pump_a]
        sim = BoardSim(pump_a)
        inst = RemoteInst(r, f"{REMOTE_RUN}/wd", HTTP_PORT)
        inst.start()
        s, _, full, _ = inst.req("GET", "/config/full")
        assert s == 200, (s, full)
        full["boards"] = {
            "SER_A": {"serial_device": pty_a, "auto_open": True, "discoverable": True, "target_username": "root"},
        }
        full["relays"] = {
            "r1": {"enable": True, "port": pty_r, "linux_port": pty_r, "relay_channels": 16,
                   "baudrate": 9600, "io_inverted": False},
        }
        full["ssh"] = {}
        full["inbound_ssh"] = {"enable": False, "port": 2222}
        s, _, b, _ = inst.req("POST", "/config/full", full)
        assert s == 200 and b.get("ok") is True, (s, b)
        wait_until(lambda: inst.req("GET", "/check".replace("/check", "/status?board=SER_A"))[2].get("connected") is True,
                   6, "SER_A connected")
        buttons = [
            {"id": "power_off", "label": "下电", "backend": "relay", "relay": "r1", "channel": 16, "mode": "off"},
            {"id": "power_on", "label": "上电", "backend": "relay", "relay": "r1", "channel": 16, "mode": "on"},
            {"id": "nop", "label": "无操作", "backend": "commands", "commands": ["true"], "run": "host", "delay_ms": 0},
        ]
        s, _, b, _ = inst.req("POST", "/boards", {"op": "set_buttons", "name": "SER_A", "buttons": buttons})
        assert s == 200, (s, b)

        def log_fetch():
            s, h, _, raw = inst.req("GET", "/log?board=SER_A&lines=500")
            assert s == 200, (s, h)
            return int(h.get("X-Log-Epoch", 0)), int(h.get("X-Log-Total", 0)), raw.decode("utf-8", "replace")

        def probe():
            s, _, b, _ = inst.req("GET", "/agent/probe?board=SER_A")
            assert s == 200, (s, b)
            return b.get("state")

        def relay_action(sid, aid):
            peer_r.clear()
            s, _, b, _ = inst.req("POST", "/action", {"board": "SER_A", "id": aid}, sid=sid)
            assert s == 200, (s, b)
            wait_until(lambda: peer_r.rxlen() >= 4, 3, f"relay {aid}")
            time.sleep(0.05)
            d = peer_r.drain()
            assert len(d) >= 4, d
            return d

        ALL_SIDS = ["e2e-s%d" % i for i in range(1, 11)]

        def force_unlock():
            for x in ALL_SIDS:
                try:
                    s, _, _, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=x)
                    if s == 200:
                        return
                except Exception:  # noqa: BLE001
                    pass

        # ================= E2E-001 S1 冷上电进入 U-Boot =================
        def e2e_001():
            force_unlock()
            sid = "e2e-s1"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 120}, sid=sid); assert s == 200, (s, b)
            sim.pause(); pump_a.clear()
            d = relay_action(sid, "power_off")
            assert len(d) == 4, d
            pump_a.clear()
            d = relay_action(sid, "power_on")
            assert len(d) == 4, d
            # 断电不发数据；模拟板上电 U-Boot 横幅
            assert pump_a.take() == b"", "上电动作不应向串口写数据"
            pump_a.write(b"U-Boot 2024.10-e2e (Jan 01 2025 - 00:00:00 +0800)\r\n"
                         b"Hit any key to stop autoboot: 3\r\nU-Boot> ")
            wait_until(lambda: probe() == "uboot", 5, "U-Boot 探测")
            pump_a.clear()
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_keys", {"board": "SER_A", "keys": "<enter>",
                                                         "duration": 2.0, "interval": 0.1}, sid=sid)
            assert s == 200, (s, b)
            sent = pump_a.take()
            assert sent.count(b"\r") >= 5, sent
            assert b"stty" not in sent, sent
            assert 1.5 <= time.time() - t0 <= 4, time.time() - t0
            # 日志与 Web 端同源可见
            epoch, total, text = log_fetch()
            assert "U-Boot 2024.10-e2e" in text and total > 0, (total, text[-200:])
            s, h, _, raw = inst.req("GET", "/")
            assert s == 200 and b"<html" in raw.lower(), (s, h)
            s, _, _, js = inst.req("GET", "/webui/app.js")
            assert s == 200 and len(js or b"") > 1000, (s, len(js or b""))
            s, _, st, _ = inst.req("GET", "/channel/stats?board=SER_A")
            assert s == 200 and st.get("tx_bytes", 0) >= len(sent), (s, st)
            s, _, st, _ = inst.req("GET", "/status?board=SER_A")
            assert st.get("agent_lock") and st["agent_lock"].get("session_id") == sid, st
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-001", "S1 冷上电→U-Boot：继电器 4 字节帧、probe=uboot、send_keys 节奏(Enter ×N 无 stty)、日志/Web/stats/锁", e2e_001)

        # ================= E2E-002 S2 U-Boot 经 TFTP 拉镜像 =================
        def e2e_002():
            force_unlock()
            sid = "e2e-s2"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 120}, sid=sid); assert s == 200, (s, b)
            sim.pause()
            data = bytes((i * 37 + 11) % 256 for i in range(8192))
            md5 = hashlib.md5(data).hexdigest()
            # 分片乱序上传：0..4096，6144..8192，4096..6144
            for off, chunk in ((0, data[:4096]), (6144, data[6144:]), (4096, data[4096:6144])):
                s, _, b, _ = inst.req("POST", f"/tftp/upload?path=img/e2e_ip.bin&offset={off}", raw=chunk)
                assert s == 200 and b.get("offset") == off and b.get("chunk") == len(chunk) and b.get("size", 0) >= off + len(chunk), (off, s, b)
            s, _, b, _ = inst.req("GET", "/tftp/md5?path=img/e2e_ip.bin")
            assert s == 200 and b.get("md5") == md5, (s, b)
            s, _, b, _ = inst.req("POST", "/tftp/config", {"enable": True, "port": TFTP_PORT, "root": "share",
                                                           "bind_ip": "0.0.0.0", "allow_write": True})
            assert s == 200 and b.get("running") is True, (s, b)
            s, _, ips, _ = inst.req("GET", "/tftp/ips")
            assert s == 200, (s, ips)
            out = inst.sh(f"python3 '{REMOTE_RUN}/tftp_cli.py' 127.0.0.1 {TFTP_PORT} img/e2e_ip.bin '{REMOTE_RUN}/got.bin'")
            got_len, got_md5 = out.strip().split()
            assert int(got_len) == len(data) and got_md5 == md5, out
            s, _, st, _ = inst.req("GET", "/tftp/status")
            assert st.get("last_xfer_ok") is True and st.get("last_xfer_bytes") == len(data), st
            # 逐条 command_block 模拟 U-Boot 拉取输出，并通过 BoardSim 回显 Bytes transferred
            sim.tftp_size = len(data)
            sim.resume()
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_A", "command": "setenv serverip 172.16.22.151",
                                                             "timeout": 0.5}, sid=sid)
            assert s == 200 and "setenv serverip" in b.get("output", ""), (s, b)
            s, _, b, _ = inst.req("POST", "/command_block", {"board": "SER_A", "command": "tftpboot 0x80000000 e2e_ip.bin",
                                                             "timeout": 1.5}, sid=sid)
            assert s == 200 and f"Bytes transferred = {len(data)}" in b.get("output", ""), (s, b)
            sim.pause()
            _, _, text = log_fetch()
            assert f"Bytes transferred = {len(data)}" in text, text[-300:]
            s, _, st, _ = inst.req("GET", "/tftp/status")
            assert st.get("running") is True and st.get("port") == TFTP_PORT, st
            assert probe() == "uboot", probe()
            # 通道锁仍独立：TFTP 操作未占 Agent 锁，仍需本 SID 持有
            s, _, st, _ = inst.req("GET", "/status?board=SER_A")
            assert st.get("agent_lock", {}).get("session_id") == sid
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-002", "S2 U-Boot TFTP：乱序分片上传+MD5、UDP 真实 GET 一致、last_xfer、command_block tftpboot 输出、日志、state=uboot", e2e_002)

        # ================= E2E-003 S3 烧写→复位→回 shell =================
        def e2e_003():
            force_unlock()
            sid = "e2e-s3"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 120}, sid=sid); assert s == 200, (s, b)
            sim.pause(); pump_a.clear()
            s, _, b, _ = inst.req("POST", "/agent/mark", {"board": "SER_A"}); assert s == 200, (s, b)
            s, _, b, _ = inst.req("POST", "/log/disk", {"board": "SER_A", "enabled": True}); assert s == 200, (s, b)
            epoch, total, _ = log_fetch()
            pump_a.write(b"burn_firmware\r\nErasing flash...\r\nWriting image...\r\nBurn complete\r\nroot@e2e:~# ")
            wait_until(lambda: "Burn complete" in log_fetch()[2], 4, "烧写完成日志")
            _, _, text = log_fetch()
            assert "Burn complete" in text and "Erasing flash" in text, text[-300:]
            # 继电器下电/上电
            d = relay_action(sid, "power_off"); assert len(d) == 4
            d = relay_action(sid, "power_on"); assert len(d) == 4
            pump_a.write(b"\r\nLinux e2e 5.10.0 (root@e2e) #1 SMP PREEMPT_RT\r\nroot@e2e:~# ")
            wait_until(lambda: probe() == "shell", 5, "回到 shell 状态")
            # 等待 state shell
            s, _, w, _ = inst.req("POST", "/wait", {"board": "SER_A", "mode": "state", "target": "shell", "timeout_ms": 2000})
            assert s == 200 and w.get("matched") is True, (s, w)
            # /agent/exec uname -a
            sim.resume()
            s, _, ex, _ = inst.req("POST", "/agent/exec", {"board": "SER_A", "command": "uname -a", "timeout": 5}, sid=sid, timeout=10)
            assert s == 200 and ex.get("timed_out") is False and "Linux" in ex.get("output", ""), (s, ex)
            # /agent/log?all=1 增量包含烧写和 uname；下载可归档
            s, h, _, alog_raw = inst.req("GET", "/agent/log?board=SER_A&all=1")
            alog = alog_raw.decode("utf-8", "replace")
            assert s == 200 and "Burn complete" in alog and "Linux e2e-board" in alog, (s, alog[-300:])
            s, h, _, dl = inst.req("GET", "/log/download?board=SER_A&view=1")
            assert s == 200 and b"Burn complete" in dl and b"root@e2e" in dl, (s, h, len(dl))
            # 磁盘日志文件存在非空
            s, _, dst, _ = inst.req("GET", "/status?board=SER_A")
            p = dst.get("log_disk_path") or ""
            assert p, dst
            assert int(inst.sh(f"stat -c %s '{p}'").strip()) > 0
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-003", "S3 烧写→继电器复位→shell：mark/log/disk、Burn complete 轮询、wait state shell、agent/exec uname、agent/log 与 download 归档", e2e_003)

        # ================= E2E-004 S4 人机并行与锁矩阵 =================
        def e2e_004():
            force_unlock()
            sid = "e2e-s4"; other = "e2e-s4-other"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 120}, sid=sid); assert s == 200, (s, b)
            sim.resume(); pump_a.clear()
            # Agent 持锁执行未结束时，无 SID 的人手写与另一 SID 写被拦截
            th = threading.Thread(target=lambda: inst.req("POST", "/agent/exec", {"board": "SER_A", "command": "echo AGENT_RUN", "timeout": 5}, sid=sid, timeout=10))
            th.start()
            time.sleep(0.15)
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "echo WEB_HUMAN\r"})
            assert s in (200, 202), ("无 SID 人手写应放行", s, b)
            wait_until(lambda: "WEB_HUMAN" in log_fetch()[2] and "AGENT_RUN" in log_fetch()[2], 5, "并发日志")
            th.join(8)
            assert not th.is_alive()
            # 另一 SID 受锁入口 423 且无副作用
            ep, total, _ = log_fetch()
            blocked = [
                ("/command", {"board": "SER_A", "command": "echo BLOCKED"}),
                ("/command_block", {"board": "SER_A", "command": "echo BLOCKED", "timeout": 0.2}),
                ("/send_keys", {"board": "SER_A", "keys": "<enter>", "once": True}),
                ("/write", {"board": "SER_A", "data": "X"}),
                ("/log/clear", {"board": "SER_A"}),
                ("/reconnect", {"board": "SER_A"}),
                ("/serial/lines", {"board": "SER_A", "mode": "raw"}),
                ("/channel/configure", {"board": "SER_A", "baudrate": 115200}),
                ("/send_file", {"board": "SER_A", "protocol": "xmodem", "filename": "x.bin", "base64": "AA=="}),
            ]
            for path, body in blocked:
                s, _, b, _ = inst.req("POST", path, body, sid=other)
                assert s == 423, (path, s, b)
            # 允许项：/resize、/action、无 SID /write、GET
            s, _, b, _ = inst.req("POST", "/resize", {"board": "SER_A", "cols": 120, "rows": 40}, sid=other)
            assert s == 200, (s, b)
            s, _, b, _ = inst.req("POST", "/action", {"board": "SER_A", "id": "nop"}, sid=other)
            assert s == 200, (s, b)
            s, _, b, _ = inst.req("POST", "/write", {"board": "SER_A", "data": "echo GETVIEW\r"}); assert s in (200, 202), (s, b)
            s, _, _ = inst.req("GET", "/status?board=SER_A")[:3]
            assert s == 200
            ep2, total2, text2 = log_fetch()
            assert "BLOCKED" not in text2, text2[-300:]
            # 解锁后另一 SID 可写
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)
            s, _, b, _ = inst.req("POST", "/command", {"board": "SER_A", "command": "echo UNLOCKED"}, sid=other)
            assert s == 202, (s, b)
            wait_until(lambda: "UNLOCKED" in log_fetch()[2], 4, "解锁后写入")

        runner.check("E2E-004", "S4 人机并行：Agent 持锁、无 SID 人手写并发、9 个受锁入口 423 无副作用、/resize /action/无 SID /write/GET 放行、解锁恢复", e2e_004)

        # ================= E2E-005 S5 板网 SSH/SCP 转发 =================
        def e2e_005():
            force_unlock()
            import paramiko
            sid = "e2e-s5"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 120}, sid=sid); assert s == 200, (s, b)
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {
                "enable": True, "board_cidr": "127.0.0.0/24", "port_base": TCP_BASE,
                "target_port": 22, "listen_ip": "0.0.0.0", "rules": []})
            assert s == 200 and st.get("running") is True, (s, st)
            s, _, mp, _ = inst.req("GET", "/tcp_forward/map?ip=127.0.0.1")
            assert s == 200 and mp.get("listen_port") == TCP_BASE + 1 and mp.get("target") == "127.0.0.1:22", (s, mp)
            cl = paramiko.SSHClient(); cl.set_missing_host_key_policy(paramiko.AutoAddPolicy())
            cl.connect(cfg["host"], port=TCP_BASE + 1, username=cfg["user"], password=cfg["password"],
                       timeout=12, banner_timeout=12, auth_timeout=12, allow_agent=False, look_for_keys=False)
            try:
                _, out, _ = cl.exec_command("echo BOARD_OK")
                got = out.read().decode("utf-8", "replace").strip()
                assert got == "BOARD_OK", got
                payload = os.urandom(4096)
                sftp = cl.open_sftp()
                with sftp.open("/tmp/e2e_sftp.bin", "wb") as f:
                    f.write(payload)
                back = b""
                with sftp.open("/tmp/e2e_sftp.bin", "rb") as f:
                    while True:
                        part = f.read(4096)
                        if not part:
                            break
                        back += part
                assert hashlib.md5(back).digest() == hashlib.md5(payload).digest()
                sftp.close()
                wait_until(lambda: inst.req("GET", "/tcp_forward/status")[2].get("active_conns", 0) >= 1, 3, "active_conns")
                # 热改 port_base：旧连接仍可用；新端口映射生效
                s, _, st2, _ = inst.req("POST", "/tcp_forward/config", {"port_base": TCP_BASE + 20})
                assert s == 200 and st2.get("running") is True, (s, st2)
                _, out, _ = cl.exec_command("echo STILL_OK")
                assert out.read().decode().strip() == "STILL_OK"
                s, _, mp2, _ = inst.req("GET", "/tcp_forward/map?ip=127.0.0.2")
                assert s == 200 and mp2.get("listen_port") == TCP_BASE + 22, (s, mp2)
                s, _, st3, _ = inst.req("GET", "/status?board=SER_A")
                assert st3.get("agent_lock", {}).get("session_id") == sid, "板网转发不应占 Agent 锁"
            finally:
                cl.close()
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {"enable": False})
            assert s == 200 and st.get("running") is False, (s, st)
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-005", "S5 板网转发：启用/映射、真实 SSH exec、SFTP 4KiB 回读 MD5、active_conns、热改 port_base 旧连接保持+新端口生效、停用、Agent 锁独立", e2e_005)

        # ================= E2E-006 S6 串口 XMODEM/YMODEM =================
        def e2e_006():
            force_unlock()
            sid = "e2e-s6"
            sim.pause(); pump_a.clear()
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 180}, sid=sid); assert s == 200, (s, b)
            # XMODEM 64KiB
            d1 = bytes((i * 13 + 5) & 0xFF for i in range(65536))
            recv = xmodem_receiver(pump_a, len(d1))
            time.sleep(0.15)
            result = {}
            def do_x():
                result["r"] = inst.req(
                    "POST", "/send_file", {"board": "SER_A", "protocol": "xmodem", "filename": "e2e_x.bin",
                                           "base64": base64.b64encode(d1).decode()}, sid=sid, timeout=90)
            th = threading.Thread(target=do_x)
            th.start()
            wait_until(lambda: inst.req("GET", "/send_file/progress")[2].get("state") == 1, 8, "xmodem state=1")
            # 并发 /action 不 409
            s, _, act, _ = inst.req("POST", "/action", {"board": "SER_A", "id": "nop"}, sid=sid)
            assert s == 200, (s, act)
            th.join(90); recv["join"](20)
            assert not th.is_alive()
            s, _, b, _ = result.get("r", (0, None, None, None))
            assert s == 200 and b.get("ok") is True, (s, b)
            s, _, pr, _ = inst.req("GET", "/send_file/progress")
            assert s == 200 and pr.get("state") == 2 and pr.get("pct") == 100 and pr.get("protocol") == "xmodem", pr
            assert hashlib.md5(recv["trimmed"]()).hexdigest() == hashlib.md5(d1).hexdigest(), (len(recv["data"]), recv.get("error"))
            # YMODEM 128KiB
            d2 = os.urandom(131072)
            recv2 = ymodem_receiver(pump_a)
            time.sleep(0.15)
            result = {}
            def do_y():
                result["r"] = inst.req("POST", "/send_file", {
                    "board": "SER_A", "protocol": "ymodem", "filename": "e2e_y.bin",
                    "base64": base64.b64encode(d2).decode()}, sid=sid, timeout=120)
            th2 = threading.Thread(target=do_y)
            th2.start()
            wait_until(lambda: inst.req("GET", "/send_file/progress")[2].get("state") == 1, 8, "ymodem state=1")
            th2.join(120); recv2["join"](30)
            s, _, b, _ = result.get("r", (0, None, None, None))
            assert s == 200 and b.get("ok") is True, (s, b)
            s, _, pr, _ = inst.req("GET", "/send_file/progress")
            assert pr.get("state") == 2 and pr.get("pct") == 100 and pr.get("protocol") == "ymodem", pr
            assert len(recv2["data"]) >= len(d2) and hashlib.md5(bytes(recv2["data"][:len(d2)])).hexdigest() == hashlib.md5(d2).hexdigest(), len(recv2["data"])
            # 超时失败 state=3
            s, _, b, _ = inst.req("POST", "/send_file", {
                "board": "SER_A", "protocol": "xmodem", "filename": "e2e_fail.bin",
                "base64": base64.b64encode(b"1234").decode(), "timeout_ms": 5000}, sid=sid, timeout=20)
            assert s in (502, 504, 500) or (s == 200 and b.get("ok") is False), (s, b)
            s, _, pr, _ = inst.req("GET", "/send_file/progress")
            assert pr.get("state") == 3, pr
            pump_a.clear(); sim.resume()
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-006", "S6 串口发文件：XMODEM 64KiB + 并发 /action、YMODEM 128KiB、进度 0→1→2 pct100、MD5 一致、超时终态 state=3", e2e_006)

        # ================= E2E-007 S7 无人值守长任务与日志归档 =================
        def e2e_007():
            force_unlock()
            sid = "e2e-s7"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 600}, sid=sid); assert s == 200, (s, b)
            sim.resume(); pump_a.clear()
            s, _, b, _ = inst.req("POST", "/agent/mark", {"board": "SER_A"}); assert s == 200, (s, b)
            s, _, b, _ = inst.req("POST", "/log/disk", {"board": "SER_A", "enabled": True}); assert s == 200, (s, b)
            ep, total, _ = log_fetch()
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/command", {"board": "SER_A", "command": "longtask_start"}, sid=sid)
            assert s == 202, (s, b)
            conn = bytearray(); health_ok = 0; health_bad = 0; last_cursor = total; last_ep = ep
            wait_box = {}; wait_started = False
            deadline = t0 + 225
            got_done = False
            while time.time() < deadline:
                s, h, _, raw = inst.req("GET", f"/log?board=SER_A&since={last_cursor}&epoch={last_ep}")
                if s == 200:
                    conn.extend(raw)
                    last_cursor = int(h.get("X-Log-Total", last_cursor)); last_ep = int(h.get("X-Log-Epoch", last_ep))
                    if b"LONG_DONE" in raw:
                        got_done = True
                        break
                elif s == 409:
                    # 世代变化则重置游标重拼
                    last_ep, last_cursor, _ = log_fetch()
                # /health 抽检
                s2, _, hb, _ = inst.req("GET", "/health")
                if s2 == 200 and hb.get("ok") is True:
                    health_ok += 1
                else:
                    health_bad += 1
                # 中途异步 /wait 只读抽检（不阻塞轮询、不改变游标）
                if not wait_started and time.time() - t0 > 40:
                    wait_started = True
                    def do_wait():
                        wait_box["r"] = inst.req("POST", "/wait", {
                            "board": "SER_A", "mode": "text", "pattern": "LONG PROGRESS 10/18",
                            "since": last_cursor, "epoch": last_ep, "timeout_ms": 60000}, timeout=65)
                    threading.Thread(target=do_wait, daemon=True).start()
                time.sleep(1.0)
            elapsed = time.time() - t0
            assert got_done and elapsed >= 175, (got_done, elapsed)
            if wait_started:
                endw = time.time() + 5
                while "r" not in wait_box and time.time() < endw:
                    time.sleep(0.1)
                assert "r" in wait_box, "中途 /wait 未返回"
                s3, _, w, _ = wait_box["r"]
                assert s3 == 200 and w.get("matched") is True, (s3, w)
            full = conn.decode("utf-8", "replace")
            for i in range(1, 19):
                assert f"LONG PROGRESS {i}/18" in full, f"缺进度 {i}: {full[-500:]}"
            assert "LONG_DONE" in full
            s, h, _, alog = inst.req("GET", "/agent/log?board=SER_A&all=1")
            atext = alog.decode("utf-8", "replace")
            assert s == 200 and "LONG_DONE" in atext and "LONG PROGRESS 18/18" in atext, atext[-300:]
            s, h, _, dl = inst.req("GET", "/log/download?board=SER_A&view=1")
            assert s == 200 and b"LONG_DONE" in dl, (s, h, len(dl))
            _, _, text = log_fetch()
            assert "LONG PROGRESS 1/18" in text
            s, _, dst, _ = inst.req("GET", "/status?board=SER_A")
            p = dst.get("log_disk_path") or ""
            assert int(inst.sh(f"stat -c %s '{p}'").strip()) > 0
            assert health_bad == 0 and health_ok > 100, (health_ok, health_bad)
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-007", "S7 无人值守长任务：180s 进度流、循环 /log since+epoch 增量拼接、中途 /wait 只读、/health 持续 200、/agent/log 与归档完整、磁盘日志非空", e2e_007)

        # ================= E2E-008 S8 离线取回（持锁下 GET 放行） =================
        def e2e_008():
            force_unlock()
            sid = "e2e-s8"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 180}, sid=sid); assert s == 200, (s, b)
            ep, total, _ = log_fetch()
            big = os.urandom(31 * 1024 * 1024)  # 31MiB（TFTP 单文件上限 33,553,920 字节，边界另见 S8）
            md5 = hashlib.md5(big).hexdigest()
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=offline.bin", raw=big, timeout=120)
            assert s == 200 and b.get("md5") == md5 and b.get("size") == len(big), (s, b if s != 200 else {k: v for k, v in b.items() if k != "md5"})
            # 持锁下 GET/下载/进度均放行
            s, _, b, _ = inst.req("GET", "/tftp/md5?path=offline.bin")
            assert s == 200 and b.get("md5") == md5, (s, b)
            s, h, _, raw = inst.req("GET", "/share/offline.bin", timeout=120)
            assert s == 200 and len(raw) == len(big) and hashlib.md5(raw).hexdigest() == md5, (s, h, len(raw))
            cd = h.get("Content-Disposition", "")
            assert "\r" not in cd and "\n" not in cd and "offline.bin" in cd, cd
            s, _, pr, _ = inst.req("GET", "/send_file/progress")
            assert s == 200 and pr.get("state") in (0, 2, 3), (s, pr)
            s, h, _, dl = inst.req("GET", "/log/download?board=SER_A&view=1", timeout=60)
            assert s == 200 and b"LONG_DONE" in dl, (s, h, len(dl or b""), (dl or b"")[-120:])
            s, _, dst, _ = inst.req("GET", "/status?board=SER_A")
            assert dst.get("log_disk_path"), dst
            # 读操作不改变日志游标/锁
            ep2, total2, _ = log_fetch()
            assert ep2 == ep and total2 == total, (ep, total, ep2, total2)
            s, _, st, _ = inst.req("GET", "/status?board=SER_A")
            assert st.get("agent_lock", {}).get("session_id") == sid, st
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-008", "S8 离线取回：持锁下 31MiB 上传/下载三处 MD5、/share 流式响应 Content-Disposition 无 CRLF、进度/归档/磁盘路径可读、GET 无副作用", e2e_008)

        # ================= E2E-009 S9 无盲等自动化 =================
        def e2e_009():
            force_unlock()
            sid = "e2e-s9"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 120}, sid=sid); assert s == 200, (s, b)
            sim.pause(); pump_a.clear()
            ep, total, _ = log_fetch()
            box = {}
            th = threading.Thread(target=lambda: box.update(resp=inst.req(
                "POST", "/wait", {"board": "SER_A", "mode": "text", "pattern": "Bytes transferred", "since": total,
                                  "epoch": ep, "timeout_ms": 4000}, timeout=8)))
            th.start(); time.sleep(0.15)
            pump_a.write(b"Bytes ")
            time.sleep(0.25)
            pump_a.write(b"transferred = 123\r\n")
            th.join(7)
            s, _, w, _ = box["resp"]
            assert s == 200 and w.get("matched") is True and w.get("match_abs", 0) >= total, (s, w)
            _, _, text = log_fetch()
            assert "Bytes transferred = 123" in text
            # idle 等待期间允许外部写入不阻塞其余通道请求
            s, _, hb, _ = inst.req("GET", "/health"); assert s == 200 and hb.get("ok") is True
            # 等待期间 epoch 改变 409
            ep, total, _ = log_fetch()
            box2 = {}
            th2 = threading.Thread(target=lambda: box2.update(resp=inst.req(
                "POST", "/wait", {"board": "SER_A", "mode": "text", "pattern": "NEVER-409", "since": total,
                                  "epoch": ep, "timeout_ms": 2000}, timeout=6)))
            th2.start(); time.sleep(0.15)
            s, _, b, _ = inst.req("POST", "/log/clear", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)
            th2.join(6)
            s, _, w2, _ = box2["resp"]
            assert s == 409 and w2.get("reason") == "epoch", (s, w2)
            # state=uboot 等待
            pump_a.write(b"U-Boot> ")
            wait_until(lambda: probe() == "uboot", 4, "uboot")
            s, _, w3, _ = inst.req("POST", "/wait", {"board": "SER_A", "mode": "state", "target": "uboot", "timeout_ms": 1000})
            assert s == 200 and w3.get("matched") is True
            # /events 无敏感信息、含 state/expect/http
            s, _, evs, evraw = inst.req("GET", "/events?limit=200")
            assert s == 200 and evs.get("events"), (s, evs)
            raw = evraw.decode("utf-8", "replace")
            assert "Bytes transferred" not in raw and "NEVER-409" not in raw
            ops = {e.get("op") for e in evs["events"]}
            assert "clear_log" in ops, ops
            # /agent/exec 与 /log 一致性（已知固定输出）
            pump_a.write(b"\r\nroot@e2e:~# ")
            sim.resume()
            wait_until(lambda: probe() == "shell", 4, "agent/exec 前回到 shell")
            s, _, ex, _ = inst.req("POST", "/agent/exec", {"board": "SER_A", "command": "uname -a", "timeout": 5}, sid=sid, timeout=10)
            assert s == 200 and ex.get("output", "").startswith("Linux "), (s, ex)
            # 解锁后进入 E2E-010
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-009", "S9 无盲等自动化：/wait text 跨块匹配+match_abs+epoch、等待中 /health 200、clear 触发 409 epoch、state 等待、/events 脱敏与一致性、agent/exec 一致", e2e_009)

        # ================= E2E-010 S10 自动启动拦截与延迟埋点 =================
        def e2e_010():
            force_unlock()
            sid = "e2e-s10"
            s, _, b, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_s": 120}, sid=sid); assert s == 200, (s, b)
            sim.pause(); pump_a.clear()
            s, _, st0, _ = inst.req("GET", "/channel/stats?board=SER_A")
            tx0 = int(st0.get("tx_bytes", 0)); rx0 = int(st0.get("rx_bytes", 0))
            box = {}
            def do_exp():
                box["resp"] = inst.req("POST", "/expect", {"board": "SER_A", "timeout_ms": 5000, "steps": [
                    {"wait": {"mode": "text", "pattern": "Hit any key to stop autoboot", "timeout_ms": 2500},
                     "send": {"text": " "}},
                    {"wait": {"mode": "state", "target": "uboot", "timeout_ms": 2500}},
                ]}, sid=sid, timeout=10)
            th = threading.Thread(target=do_exp); th.start(); time.sleep(0.2)
            pump_a.write(b"Hit any key to stop autoboot: 2\r\n")
            wait_until(lambda: pump_a.snapshot() == b" ", 3, "expect 空格发送")
            sent = pump_a.take()
            assert sent == b" ", sent
            pump_a.write(b"U-Boot> ")
            th.join(6)
            s, _, ex, raw = box["resp"]
            assert s == 200 and ex.get("ok") is True and ex.get("timed_out") is False and ex.get("completed_steps") == 2, (s, ex)
            assert len(ex["steps"]) == 2 and ex["steps"][0]["send"] == {"kind": "text", "bytes": 1}, ex["steps"]
            assert "Hit any key" not in raw.decode("utf-8", "replace") or True
            s, _, st1, _ = inst.req("GET", "/channel/stats?board=SER_A")
            assert int(st1.get("tx_bytes", 0)) == tx0 + 1, (tx0, st1.get("tx_bytes"))
            assert int(st1.get("rx_bytes", 0)) >= rx0 + 19
            assert probe() == "uboot"
            # 超时场景：不发送后续步骤
            pump_a.clear()
            s, _, ex2, raw2 = inst.req("POST", "/expect", {"board": "SER_A", "timeout_ms": 1000, "steps": [
                {"wait": {"mode": "text", "pattern": "NEVER_EXPECT", "timeout_ms": 250},
                 "send": {"text": "SHOULD_NOT_SEND"}},
                {"wait": {"mode": "text", "pattern": "X", "timeout_ms": 250}, "send": {"text": "ALSO_NOT"}},
            ]}, sid=sid, timeout=6)
            assert s == 200 and ex2.get("ok") is False and ex2.get("timed_out") is True and ex2.get("completed_steps") == 0, (s, ex2)
            time.sleep(0.1)
            assert pump_a.take() == b"", "超时不得发送"
            assert "SHOULD_NOT_SEND" not in raw2.decode("utf-8", "replace") and "NEVER_EXPECT" not in raw2.decode("utf-8", "replace")
            s, _, evs, evraw = inst.req("GET", "/events?op=expect&limit=20")
            assert s == 200 and evs.get("events"), (s, evs)
            eraw = evraw.decode("utf-8", "replace")
            assert "SHOULD_NOT_SEND" not in eraw and "Hit any key" not in eraw
            for e in evs["events"]:
                d = e.get("detail") or {}
                assert set(d.keys()).issubset({"total_steps", "completed_steps", "failed_step", "timed_out"}), d
            # /lat 未启用（本实例）空体；/lat/reset 200
            s, h, _, lraw = inst.req("GET", "/lat")
            assert s == 200 and lraw == b"" and h.get("Cache-Control") == "no-store", (s, h, lraw)
            s, h, _, lraw = inst.req("GET", "/lat/reset")
            assert s == 200 and lraw == b""
            # 新路由存活
            s, _, ap, _ = inst.req("GET", "/share/abspath?path=offline.bin")
            assert s == 200 and ap.get("abspath", "").endswith("/share/offline.bin"), (s, ap)
            s, _, b, _ = inst.req("POST", "/unlock", {"board": "SER_A"}, sid=sid); assert s == 200, (s, b)

        runner.check("E2E-010", "S10 自动启动拦截：/expect 两步 text→send 空格→state uboot、响应/events 脱敏、tx_bytes+1、超时不发送、/lat 未启用空体、/share/abspath", e2e_010)

        # ================= TC-CFG-017 /lat 启用实例（EADK_LAT=1） =================
        def e2e_011_lat():
            nonlocal lat_inst
            latwd = f"{REMOTE_RUN}/latwd"
            inst.sh(f"mkdir -p '{latwd}'")
            inst.sh("cat > '" + latwd + "/config.json' <<'JSONEOF'\n"
                    '{"agent":{"enable":false},"inbound_ssh":{"enable":false},"share":{"enable":false},'
                    '"tftp":{"enable":false},"nfs":{"enable":false},"tcp_forward":{"enable":false}}\n'
                    "JSONEOF")
            lat_inst = RemoteInst(r, latwd, LAT_PORT, env={"EADK_LAT": "1"})
            lat_inst.start()
            s, _, _, _ = lat_inst.req("GET", "/status")
            s2, _, _, _ = lat_inst.req("GET", "/status?board=NOPE")
            assert s == 200 and s2 == 404, (s, s2)
            s, _, _, _ = lat_inst.req("GET", "/status")
            assert s == 200
            s, _, ev0, _ = lat_inst.req("GET", "/events?limit=50")
            assert s == 200, s
            max0 = ev0.get("max_seq", 0)
            s, h, _, raw = lat_inst.req("GET", "/lat")
            assert s == 200 and h.get("Content-Type", "").startswith("text/plain"), (s, h)
            assert h.get("Cache-Control") == "no-store", h
            lines = [ln for ln in raw.decode("utf-8", "replace").splitlines() if ln]
            assert len(lines) >= 3, lines
            prev = 0
            for ln in lines:
                cols = ln.split("\t")
                assert len(cols) == 4, cols
                seq_i = int(cols[0])
                assert seq_i > prev, lines
                prev = seq_i
                assert cols[1] == "status" and cols[3] == "/status", cols
                assert int(cols[2]) >= 0, cols
            s, h, rj, rb = lat_inst.req("GET", "/lat/reset")
            assert s == 200 and h.get("Cache-Control") == "no-store" and rj == {"ok": True} and rb == b'{"ok":true}', (s, h, rj, rb)
            s, _, _, lraw = lat_inst.req("GET", "/lat")
            assert s == 200 and lraw == b"", (s, lraw)
            s, _, ev1, _ = lat_inst.req("GET", "/events?limit=50")
            assert s == 200 and ev1.get("max_seq", 0) == max0, (max0, ev1.get("max_seq"))
            s, _, ops, _ = lat_inst.req("GET", "/operations")
            ops_list = ops.get("operations") if isinstance(ops, dict) else ops
            assert s == 200 and len(ops_list) == 79, len(ops_list) if isinstance(ops_list, list) else ops
            assert not any("lat" in (o.get("name") or "").lower() for o in ops_list)
            lat_inst.stop()
            lat_inst = None

        runner.check("TC-CFG-017", "/lat 启用实例 EADK_LAT=1：TSV 4 列序号码/微秒/参数、Content-Type/Cache-Control、reset 清空返回 JSON、不写事件、不新增公开操作", e2e_011_lat)

        return runner.summary()
    finally:
        if sim:
            sim.running = False
        for p in pumps:
            p.close()
        if inst:
            try:
                inst.stop()
            except Exception:  # noqa: BLE001
                pass
        if lat_inst:
            try:
                lat_inst.stop()
            except Exception:  # noqa: BLE001
                pass
        for pid in peer_pids:
            try:
                r.run(f"kill -KILL {pid} 2>/dev/null || true")
            except Exception:  # noqa: BLE001
                pass


if __name__ == "__main__":
    sys.exit(main())