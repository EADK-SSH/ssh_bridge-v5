#!/usr/bin/env python3
"""S-10 长稳测试 worker（在远程 Linux 本机运行，纯标准库）。

强制 duration >= 14400 秒（4h）；默认 14400。
用法：
  python3 test_s10_long.py --duration 14400
产物（远程 run-s10-long/）：
  metrics.csv         每 5 秒采样（RSS/FD/线程/CPU/日志/事件/磁盘/TCP 连接）
  long-progress.log   每 60 秒进度与关键事件
  long-summary.json   结束一致性校验与计数
"""
import argparse
import base64
import hashlib
import http.client
import json
import os
import random
import re
import shutil
import signal
import socket
import subprocess
import sys
import threading
import time
import urllib.parse

ROOT = os.environ.get("SBV5_REMOTE_ROOT", "/root/ssh-bridge-v5_work")
RUN = ROOT + "/run-s10-long"
BIN = ROOT + "/output/linux/ssh_bridge_manager"
PTY_PY = RUN + "/pty_peer.py"
HTTP_PORT = 39103
PEER_PORT = 39381
TFTP_PORT = 39672
TCP_BASE = 39450


def log(msg):
    line = "[%s] %s" % (time.strftime("%Y-%m-%d %H:%M:%S"), msg)
    print(line, flush=True)


class Http:
    def __init__(self, port):
        self.port = port
        self.lock = threading.Lock()
        self.counts = {"ok": 0, "4xx": 0, "5xx": 0, "err": 0, "total": 0}

    def req(self, method, path, body=None, sid=None, raw=None, headers=None, timeout=10):
        h = {"Connection": "close"}
        h.update(headers or {})
        if sid:
            h["X-Agent-Session"] = sid
        if body is not None and raw is None:
            raw = json.dumps(body).encode("utf-8")
            h.setdefault("Content-Type", "application/json")
        try:
            c = http.client.HTTPConnection("127.0.0.1", self.port, timeout=timeout)
            c.request(method, path, body=raw, headers=h)
            r = c.getresponse()
            data = r.read()
            status = r.status
            hdr = {k.lower(): v for k, v in r.getheaders()}
            c.close()
        except Exception as e:  # noqa: BLE001
            with self.lock:
                self.counts["err"] += 1
                self.counts["total"] += 1
            return 0, {}, b"", repr(e)
        with self.lock:
            self.counts["total"] += 1
            if 200 <= status < 400:
                self.counts["ok"] += 1
            elif 400 <= status < 500:
                self.counts["4xx"] += 1
            else:
                self.counts["5xx"] += 1
        parsed = None
        if "application/json" in hdr.get("content-type", ""):
            try:
                parsed = json.loads(data.decode("utf-8"))
            except Exception:  # noqa: BLE001
                parsed = None
        return status, hdr, data, parsed


class PeerCtl:
    def __init__(self, port):
        self.sock = socket.create_connection(("127.0.0.1", port), timeout=8)
        self.f = self.sock.makefile("rwb")
        self.lock = threading.Lock()

    def call(self, **kw):
        with self.lock:
            self.f.write((json.dumps(kw) + "\n").encode())
            self.f.flush()
            line = self.f.readline()
            if not line:
                raise RuntimeError("peer closed")
            return json.loads(line.decode())

    def drain(self):
        return bytes.fromhex(self.call(op="drain").get("hex", ""))

    def write(self, data):
        self.call(op="write", hex=data.hex())

    def clear(self):
        self.call(op="clear")


class BoardEcho(threading.Thread):
    """模拟 shell 板端：普通命令回显，agent/exec 标记命令按 marker 返回。"""

    def __init__(self, peer):
        super().__init__(daemon=True)
        self.peer = peer
        self.alive = True
        self.buf = bytearray()
        self.lines = 0
        self.markers = 0
        self.lock = threading.Lock()

    def run(self):
        while self.alive:
            try:
                d = self.peer.drain()
            except Exception:  # noqa: BLE001
                time.sleep(0.05)
                continue
            if d:
                self.buf.extend(d)
                self._process()
            else:
                time.sleep(0.01)

    def _process(self):
        while True:
            idx = -1
            for i, b in enumerate(self.buf):
                if b in (13, 10):
                    idx = i
                    break
            if idx < 0:
                if len(self.buf) > 8192:
                    del self.buf[:4096]
                return
            raw = bytes(self.buf[:idx])
            del self.buf[:idx + 1]
            try:
                line = raw.decode("utf-8", "replace").strip("\x00 ")
            except Exception:  # noqa: BLE001
                continue
            if not line or not all(32 <= ord(ch) < 127 for ch in line):
                continue
            self.lines += 1
            m = re.search(r"end_cmd_[0-9a-f]+_\d+", line)
            try:
                if m:
                    marker = m.group(0)
                    self.markers += 1
                    cmd = line.split("; echo ")[0]
                    out = "OK"
                    if "echo " in cmd:
                        out = cmd.split("echo ", 1)[1].strip()
                    self.peer.write(("%s\r\n%s\r\n%s\r\nroot@long:~# " % (line, out, marker)).encode())
                elif line.startswith("echo "):
                    self.peer.write(("%s\r\n%s\r\nroot@long:~# " % (line, line[5:].strip())).encode())
                else:
                    self.peer.write(("%s\r\nroot@long:~# " % line).encode())
            except Exception:  # noqa: BLE001
                return


def wait_http(http, timeout=20):
    end = time.time() + timeout
    while time.time() < end:
        s, _, _, b = http.req("GET", "/health", timeout=2)
        if s == 200 and isinstance(b, dict) and b.get("ok") is True:
            return
        time.sleep(0.1)
    raise RuntimeError("manager not ready")


def read_proc(pid):
    rss = 0
    threads = 0
    try:
        for ln in open("/proc/%d/status" % pid, "r"):
            if ln.startswith("VmRSS:"):
                rss = int(ln.split()[1])
            elif ln.startswith("Threads:"):
                threads = int(ln.split()[1])
    except OSError:
        pass
    fds = 0
    try:
        fds = len(os.listdir("/proc/%d/fd" % pid))
    except OSError:
        pass
    ticks = 0
    try:
        parts = open("/proc/%d/stat" % pid).read().split()
        ticks = int(parts[13]) + int(parts[14])
    except Exception:  # noqa: BLE001
        pass
    return rss, fds, threads, ticks


def dir_size_mb(path):
    total = 0
    for root, _, files in os.walk(path):
        for name in files:
            try:
                total += os.path.getsize(os.path.join(root, name))
            except OSError:
                pass
    return round(total / 1048576.0, 2)


def disk_info(path):
    st = os.statvfs(path)
    free_mb = round(st.f_bavail * st.f_frsize / 1048576.0, 1)
    total_mb = round(st.f_blocks * st.f_frsize / 1048576.0, 1)
    return free_mb, total_mb


class Sampler(threading.Thread):
    def __init__(self, http, pid, out_dir, stop_evt, counters):
        super().__init__(daemon=True)
        self.http = http
        self.pid = pid
        self.out_dir = out_dir
        self.stop_evt = stop_evt
        self.counters = counters
        self.rows = []

    def run(self):
        t0 = time.time()
        fp = open(self.out_dir + "/metrics.csv", "w", encoding="utf-8")
        fp.write("ts,elapsed_s,rss_kb,fds,threads,cpu_ticks,log_epoch,log_total,events_max_seq,req_ok,req_4xx,req_5xx,req_err,health_ok,health_ms,active_tcp_conns,log_disk_bytes,workdir_mb,disk_free_mb\n")
        fp.flush()
        while not self.stop_evt.is_set():
            ts = time.time()
            rss, fds, threads, ticks = read_proc(self.pid)
            t0h = time.time()
            hs, hh, _, hb = self.http.req("GET", "/health", timeout=3)
            hms = round((time.time() - t0h) * 1000, 2)
            health_ok = 1 if (hs == 200 and isinstance(hb, dict) and hb.get("ok") is True) else 0
            ls, lh, _, _ = self.http.req("GET", "/log?board=SER_A&lines=1", timeout=3)
            log_epoch = int(lh.get("x-log-epoch", 0) or 0)
            log_total = int(lh.get("x-log-total", 0) or 0)
            es, _, _, eb = self.http.req("GET", "/events?limit=1", timeout=3)
            evseq = (eb or {}).get("max_seq", 0) if es == 200 else 0
            tcp_active = 0
            ts_, _, _, tb = self.http.req("GET", "/tcp_forward/status", timeout=3)
            if ts_ == 200 and isinstance(tb, dict):
                tcp_active = int(tb.get("active_conns", 0))
            log_bytes = 0
            st_, _, _, sb = self.http.req("GET", "/status?board=SER_A", timeout=3)
            ldp = (sb or {}).get("log_disk_path", "") if st_ == 200 and isinstance(sb, dict) else ""
            if ldp:
                try:
                    log_bytes = os.path.getsize(ldp)
                except OSError:
                    pass
            free_mb, _ = disk_info(self.out_dir)
            wd_mb = dir_size_mb(self.out_dir)
            cc = self.http.counts
            row = [round(ts, 2), round(ts - t0, 1), rss, fds, threads, ticks, log_epoch, log_total,
                   evseq, cc["ok"], cc["4xx"], cc["5xx"], cc["err"], health_ok, hms, tcp_active,
                   log_bytes, wd_mb, free_mb]
            self.rows.append(row)
            fp.write(",".join(str(x) for x in row) + "\n")
            fp.flush()
            self.stop_evt.wait(5.0)
        fp.close()


class BannerServer(threading.Thread):
    """本机 127.0.0.1:39625 的 SSH banner 模拟服务，配合热切换 target_port 22/39625。"""

    def __init__(self):
        super().__init__(daemon=True)
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.sock.bind(("127.0.0.1", 39625))
        self.sock.listen(32)
        self.sock.settimeout(0.5)
        self.stop_evt = threading.Event()

    def run(self):
        while not self.stop_evt.is_set():
            try:
                c, _ = self.sock.accept()
            except socket.timeout:
                continue
            except OSError:
                break
            try:
                c.sendall(b"SSH-2.0-SBV5Long\r\n")
            except OSError:
                pass
            finally:
                try:
                    c.close()
                except OSError:
                    pass

    def stop(self):
        self.stop_evt.set()
        try:
            self.sock.close()
        except OSError:
            pass


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--duration", type=int, default=14400)
    ap.add_argument("--preflight", action="store_true", help="仅用于短时冒烟预检，正式长稳不得使用")
    args = ap.parse_args()
    if args.duration < 14400 and not args.preflight:
        raise SystemExit("duration must be >= 14400 seconds (4h)")
    os.makedirs(RUN, exist_ok=True)
    progress_path = RUN + "/long-progress.log"
    prog = open(progress_path, "w", encoding="utf-8")

    def plog(msg):
        line = "[%s] %s" % (time.strftime("%Y-%m-%d %H:%M:%S"), msg)
        prog.write(line + "\n")
        prog.flush()
        log(msg)

    # 清理旧残留
    subprocess.run("for p in $(pgrep -f '[s]sh_bridge_manager --work-dir %s' || true); do kill -KILL $p; done; "
                   "for p in $(pgrep -f '[p]ty_peer.py %d' || true); do kill -KILL $p; done" % (RUN, PEER_PORT),
                   shell=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(0.3)
    if not os.path.isfile(PTY_PY):
        raise SystemExit("missing pty peer: %s" % PTY_PY)
    shutil.rmtree(RUN + "/wd", ignore_errors=True)
    os.makedirs(RUN + "/wd", exist_ok=True)
    for old in ("metrics.csv", "long-summary.json", "manager.log", "peer.log", "peer.path"):
        try:
            os.remove(RUN + "/" + old)
        except OSError:
            pass
    peer_proc = subprocess.Popen(["python3", PTY_PY, str(PEER_PORT), RUN + "/peer.path"],
                                 stdout=open(RUN + "/peer.log", "w"), stderr=subprocess.STDOUT,
                                 stdin=subprocess.DEVNULL)
    peer_path = ""
    for _ in range(120):
        if os.path.exists(RUN + "/peer.path"):
            peer_path = open(RUN + "/peer.path").read().strip()
            if peer_path:
                break
        time.sleep(0.05)
    if not peer_path:
        raise SystemExit("pty peer not ready")
    banner_srv = BannerServer()
    banner_srv.start()
    mgr_log = open(RUN + "/manager.log", "w")
    mgr = subprocess.Popen([BIN, "--work-dir", RUN + "/wd", "--host", "0.0.0.0", "--port", str(HTTP_PORT)],
                           stdout=mgr_log, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL, cwd=RUN + "/wd")
    http = Http(HTTP_PORT)
    try:
        wait_http(http)
        http.counts = {"ok": 0, "4xx": 0, "5xx": 0, "err": 0, "total": 0}
    except Exception:
        mgr.kill()
        raise
    s, _, _, ver = http.req("GET", "/version")
    version = (ver or {}).get("version", "?") if s == 200 else "?"
    plog("start manager pid=%d version=%s peer=%s" % (mgr.pid, version, peer_path))

    s, _, _, full = http.req("GET", "/config/full")
    if s != 200 or not isinstance(full, dict):
        raise SystemExit("config/full failed: %s" % s)
    full["default"] = {"line_ending": "lf", "timestamp": False}
    full["inbound_ssh"] = {"enable": False}
    full["boards"] = {"SER_A": {"serial_device": peer_path, "auto_open": True, "buffer_size": 65536}}
    full["relays"] = {}
    s, _, _, b = http.req("POST", "/config/full", full)
    if s != 200:
        raise SystemExit("config/full post failed: %s %s" % (s, b))
    for _ in range(80):
        s, _, _, st = http.req("GET", "/status?board=SER_A")
        if s == 200 and st.get("connected"):
            break
        time.sleep(0.1)
    s, _, _, b = http.req("POST", "/boards", {"op": "set_buttons", "name": "SER_A", "buttons": [
        {"id": "nop", "label": "nop", "backend": "commands", "commands": ["true"], "run": "host", "delay_ms": 0}]})
    if s != 200:
        raise SystemExit("set_buttons failed: %s %s" % (s, b))
    s, _, _, b = http.req("POST", "/tftp/config", {"enable": True, "port": TFTP_PORT, "root": "share",
                                                   "bind_ip": "0.0.0.0", "allow_write": True})
    if s != 200 or not b.get("running"):
        raise SystemExit("tftp config failed: %s %s" % (s, b))
    s, _, _, b = http.req("POST", "/log/disk", {"board": "SER_A", "enabled": True})
    if s != 200:
        raise SystemExit("log/disk failed: %s %s" % (s, b))
    s, _, _, b = http.req("POST", "/tcp_forward/config", {
        "enable": True, "board_cidr": "127.0.0.0/24", "port_base": TCP_BASE,
        "target_port": 22, "listen_ip": "0.0.0.0", "rules": []})
    if s != 200 or not b.get("running"):
        raise SystemExit("tcp_forward config failed: %s %s" % (s, b))
    # 预置大文件用于周期下载校验
    big = (b"LONG-BIG-" * 131072)  # 1 MiB
    big_md5 = hashlib.md5(big).hexdigest()
    s, _, _, b = http.req("POST", "/tftp/upload?path=long/big.bin", raw=big, timeout=30)
    if s != 200 or b.get("md5") != big_md5:
        raise SystemExit("prefill big failed: %s" % s)

    peer = PeerCtl(PEER_PORT)
    echo = BoardEcho(peer)
    echo.start()
    start = time.time()
    start_wall = time.strftime("%Y-%m-%d %H:%M:%S %z")
    counters = {"write": 0, "command": 0, "exec": 0, "raw_file": 0, "tftp": 0, "share_dl": 0,
                "bad_requests": 0, "events": 0, "tcp_probe": 0, "config_updates": 0,
                "lock_cycles": 0, "wait": 0, "downloads": 0}
    stop_evt = threading.Event()
    sampler = Sampler(http, mgr.pid, RUN, stop_evt, counters)
    sampler.start()
    failures = []
    last_epoch, last_total = 0, 0
    last_seq = -1
    last_progress = 0
    target = args.duration
    cycle = 0
    final_smoke = {"ok": False}
    rnd = random.Random(20261227)

    def expect_status(cond, tag, detail=""):
        if not cond:
            failures.append("%s %s" % (tag, detail))
            plog("FAIL %s %s" % (tag, detail))

    while time.time() - start < target:
        cycle += 1
        el = time.time() - start
        # 1) 状态/健康/版本/统计（样本自身已做一部分，这里额外请求）
        st, _, _, sb = http.req("GET", "/status?board=SER_A")
        expect_status(st == 200 and isinstance(sb, dict) and sb.get("connected") is True, "status", st)
        st, _, _, sb = http.req("GET", "/channel/stats?board=SER_A")
        expect_status(st == 200 and "tx_bytes" in (sb or {}), "stats", st)
        # 2) 写入与日志游标
        tag = "L%06d" % cycle
        st, _, _, _ = http.req("POST", "/write", {"board": "SER_A", "data": "echo %s\r" % tag})
        expect_status(st in (200, 202), "write", st)
        counters["write"] += 1
        ls, lh, lraw, _ = http.req("GET", "/log?board=SER_A&lines=200")
        if ls == 200:
            le = int(lh.get("x-log-epoch", 0) or 0)
            lt = int(lh.get("x-log-total", 0) or 0)
            if le != last_epoch or lt < last_total - 100000:
                last_epoch, last_total = le, lt
            last_total = lt
        # 3) 命令（异步）每 2 周期
        if cycle % 2 == 0:
            st, _, _, _ = http.req("POST", "/command", {"board": "SER_A", "command": "echo C%06d" % cycle})
            expect_status(st == 202, "command", st)
            counters["command"] += 1
        # 4) command_block 每 10 周期
        if cycle % 10 == 0:
            st, _, _, b = http.req("POST", "/command_block", {"board": "SER_A", "command": "echo CB%06d" % cycle, "timeout": 0.1})
            expect_status(st == 200, "command_block", st)
        # 5) 锁周期 每 30 周期
        if cycle % 30 == 0:
            sid = "long-lock-%d" % cycle
            st, _, _, _ = http.req("POST", "/lock", {"board": "SER_A", "ttl_s": 20}, sid=sid)
            expect_status(st == 200, "lock", st)
            st, _, _, _ = http.req("POST", "/write", {"board": "SER_A", "data": "echo LOCKED\r"}, sid="other-sid")
            expect_status(st == 423, "lock_423", st)
            _ = st
            st, _, _, _ = http.req("POST", "/unlock", {"board": "SER_A"}, sid=sid)
            expect_status(st == 200, "unlock", st)
            counters["lock_cycles"] += 1
        # 6) /agent/exec 每 35 周期（需板端回 marker）
        if cycle % 35 == 0:
            st, _, _, b = http.req("POST", "/agent/exec", {"board": "SER_A", "command": "echo EX%06d" % cycle, "timeout": 5}, timeout=8)
            expect_status(st == 200 and isinstance(b, dict) and b.get("timed_out") is False and "EX%06d" % cycle in b.get("output", ""),
                          "exec", "%s %s" % (st, b))
            counters["exec"] += 1
        # 7) /send_file raw 每 15 周期（512B）
        if cycle % 15 == 0:
            payload = bytes(rnd.randrange(256) for _ in range(512))
            st, _, _, b = http.req("POST", "/send_file", {
                "board": "SER_A", "protocol": "raw", "filename": "long_raw.bin",
                "base64": base64.b64encode(payload).decode()}, timeout=15)
            expect_status(st == 200 and (b or {}).get("ok") is True, "send_file_raw", "%s %s" % (st, b))
            counters["raw_file"] += 1
        # 8) TFTP 上传/MD5/Share 下载 每 20 周期
        if cycle % 20 == 0:
            payload = bytes(rnd.randrange(256) for _ in range(1024))
            pmd5 = hashlib.md5(payload).hexdigest()
            st, _, _, b = http.req("POST", "/tftp/upload?path=long/c.bin", raw=payload, timeout=10)
            expect_status(st == 200 and b.get("md5") == pmd5, "tftp_upload", "%s %s" % (st, b))
            st, _, _, b = http.req("GET", "/tftp/md5?path=long/c.bin")
            expect_status(st == 200 and b.get("md5") == pmd5, "tftp_md5", "%s %s" % (st, b))
            st, _, raw, _ = http.req("GET", "/share/long/c.bin", timeout=10)
            expect_status(st == 200 and hashlib.md5(raw).hexdigest() == pmd5, "share_dl", st)
            counters["tftp"] += 1
            counters["share_dl"] += 1
        # 9) 1MiB 下载 每 300 周期
        if cycle % 300 == 0:
            st, _, raw, _ = http.req("GET", "/share/long/big.bin", timeout=30)
            expect_status(st == 200 and len(raw) == len(big) and hashlib.md5(raw).hexdigest() == big_md5, "big_dl", "%s %s" % (st, len(raw)))
            counters["downloads"] += 1
        # 10) 网络：TCP 转发真实连一次 每 60 周期
        if cycle % 60 == 0:
            try:
                sk = socket.create_connection(("127.0.0.1", TCP_BASE + 1), timeout=4)
                sk.settimeout(2)
                banner = sk.recv(128)
                sk.close()
                expect_status(b"SSH-" in banner, "tcp_fwd_ssh_banner", repr(banner[:40]))
            except Exception as e:  # noqa: BLE001
                expect_status(False, "tcp_fwd_connect", repr(e))
            counters["tcp_probe"] += 1
        # 11) 设备/配置/动作 每 50 周期
        if cycle % 50 == 0:
            st, _, _, b = http.req("POST", "/action", {"board": "SER_A", "id": "nop"})
            expect_status(st == 200, "action", "%s %s" % (st, b))
            st, _, _, b = http.req("GET", "/config/full")
            expect_status(st == 200 and isinstance(b, dict) and "SER_A" in b.get("boards", {}), "config_get", st)
            st, _, _, b = http.req("POST", "/tcp_forward/config", {"target_port": 22 if (cycle // 50) % 2 else 39625})
            expect_status(st == 200 and b.get("running") is True, "config_tcp", "%s %s" % (st, b))
            counters["config_updates"] += 1
        # 12) /wait 每 100 周期（即时匹配 state shell，只读）
        if cycle % 100 == 0:
            st, _, _, w = http.req("POST", "/wait", {"board": "SER_A", "mode": "state", "target": "shell", "timeout_ms": 1500})
            expect_status(st == 200 and (w or {}).get("matched") is True, "wait_state", "%s %s" % (st, w))
            counters["wait"] += 1
        # 13) 异常请求 每 25 周期
        if cycle % 25 == 0:
            st, _, _, _ = http.req("GET", "/api/not-exist-%d" % cycle)
            expect_status(st in (404, 405), "bad_get", st)
            st, _, _, _ = http.req("POST", "/write", raw=b"{bad-json", headers={"Content-Type": "application/json"})
            expect_status(st == 400, "bad_json", st)
            st, _, _, _ = http.req("POST", "/command", {"board": "SER_A"})
            expect_status(st == 400, "bad_command", st)
            st, _, _, _ = http.req("POST", "/wait", {"board": "SER_A", "mode": "bogus"})
            expect_status(st == 400, "bad_wait", st)
            st, _, _, _ = http.req("GET", "/share/not-exist-%d.bin" % cycle)
            expect_status(st == 404, "bad_share", st)
            st, _, _, _ = http.req("POST", "/tftp/upload?path=../escape.bin", raw=b"x")
            expect_status(st == 400, "bad_tftp_path", st)
            counters["bad_requests"] += 1
        # 14) 事件/页面/延迟/归档 每 150 周期
        if cycle % 150 == 0:
            st, _, _, ev = http.req("GET", "/events?limit=20")
            expect_status(st == 200 and isinstance(ev, dict), "events", st)
            if isinstance(ev, dict):
                ms = ev.get("max_seq", 0)
                if ms < last_seq:
                    expect_status(False, "events_seq_regress", "%s<%s" % (ms, last_seq))
                last_seq = ms
                counters["events"] += 1
            st, h, raw, _ = http.req("GET", "/")
            expect_status(st == 200 and b"<html" in raw.lower(), "web_root", st)
            st, _, raw, _ = http.req("GET", "/webui/app.js")
            expect_status(st == 200 and len(raw) > 1000, "web_js", st)
            st, h, raw, _ = http.req("GET", "/lat")
            expect_status(st == 200 and raw == b"", "lat_disabled", st)
            st, h, raw, _ = http.req("GET", "/log/download?board=SER_A&view=1", timeout=20)
            expect_status(st == 200 and b"L0" in raw, "log_download", "%s %s" % (st, len(raw)))
        # 15) 采样失败检测/进度
        if mgr.poll() is not None:
            failures.append("manager exited code=%s cycle=%d" % (mgr.returncode, cycle))
            plog("FAIL manager exited code=%s" % mgr.returncode)
            break
        if cycle % 200 == 0:
            # 避免请求过快，按节拍控制（长稳不做满负载打爆）
            time.sleep(0.05)
        time.sleep(0.3)
        if time.time() - last_progress >= 60:
            last_progress = time.time()
            c = http.counts
            plog("progress elapsed=%.0fs/%.0fs cycle=%d req=%d ok=%d 4xx=%d 5xx=%d err=%d failures=%d echo_lines=%d markers=%d rss_kb=%d"
                 % (time.time() - start, target, cycle, c["total"], c["ok"], c["4xx"], c["5xx"], c["err"],
                    len(failures), echo.lines, echo.markers, read_proc(mgr.pid)[0]))

    # ---------- 结束一致性校验 / 冒烟 ----------
    actual = time.time() - start
    plog("loop finished actual=%.1fs cycles=%d failures=%d" % (actual, cycle, len(failures)))
    st, _, _, hb = http.req("GET", "/health")
    st2, _, _, vb = http.req("GET", "/version")
    st3, _, _, sb = http.req("GET", "/status?board=SER_A")
    st4, h4, raw4, _ = http.req("GET", "/log?board=SER_A&lines=200")
    final_tag = "FINAL_SMOKE_%d" % int(time.time())
    st5, _, _, _ = http.req("POST", "/write", {"board": "SER_A", "data": "echo %s\r" % final_tag})
    found = False
    end = time.time() + 8
    while time.time() < end:
        st6, _, raw6, _ = http.req("GET", "/log?board=SER_A&lines=100")
        if final_tag.encode() in raw6:
            found = True
            break
        time.sleep(0.2)
    st7, _, dl, _ = http.req("GET", "/log/download?board=SER_A&view=1", timeout=20)
    final_smoke = {
        "health": st == 200 and isinstance(hb, dict) and hb.get("ok") is True,
        "version": st2 == 200 and (vb or {}).get("version") == version,
        "status_connected": st3 == 200 and (sb or {}).get("connected") is True,
        "log_ok": st4 == 200,
        "write_accepted": st5 in (200, 202),
        "final_echo_seen": found,
        "download_contains_echo": st7 == 200 and final_tag.encode() in dl,
        "manager_same_pid": (mgr.poll() is None),
    }
    if not all(final_smoke.values()):
        failures.append("final_smoke failed: %s" % final_smoke)

    # 资源趋势快照
    rows = sampler.rows
    def col(i):
        return [r[i] for r in rows if isinstance(r[i], (int, float))]
    rss0 = rows[0][2] if rows else 0
    rss_end = rows[-1][2] if rows else 0
    fd0 = rows[0][3] if rows else 0
    fd_end = rows[-1][3] if rows else 0
    th0 = rows[0][4] if rows else 0
    th_end = rows[-1][4] if rows else 0
    rss_max = max(col(2) or [0]); fd_max = max(col(3) or [0]); th_max = max(col(4) or [0])
    c = http.counts
    summary = {
        "ok": len(failures) == 0 and all(final_smoke.values()) and actual >= target - 5,
        "preflight": bool(args.preflight),
        "version": version,
        "start_wall": start_wall,
        "end_wall": time.strftime("%Y-%m-%d %H:%M:%S %z"),
        "target_seconds": target,
        "actual_seconds": round(actual, 1),
        "cycles": cycle,
        "counters": counters,
        "http_counts": c,
        "samples": len(rows),
        "rss_kb": {"start": rss0, "end": rss_end, "max": rss_max},
        "fds": {"start": fd0, "end": fd_end, "max": fd_max},
        "threads": {"start": th0, "end": th_end, "max": th_max},
        "echo": {"lines": echo.lines, "markers": echo.markers},
        "final_smoke": final_smoke,
        "failures": failures[:100],
        "failure_count": len(failures),
    }
    with open(RUN + "/long-summary.json", "w", encoding="utf-8") as fp:
        json.dump(summary, fp, ensure_ascii=False, indent=2)
    plog("summary ok=%s failures=%d samples=%d req=%d ok=%d 4xx=%d 5xx=%d err=%d rss=%d->%dKB(max %d) fds=%d->%d(max %d) threads=%d->%d(max %d)"
         % (summary["ok"], len(failures), len(rows), c["total"], c["ok"], c["4xx"], c["5xx"], c["err"],
            rss0, rss_end, rss_max, fd0, fd_end, fd_max, th0, th_end, th_max))
    # 停止与清理
    stop_evt.set()
    sampler.join(10)
    try:
        peer.clear()
    except Exception:  # noqa: BLE001
        pass
    echo.alive = False
    try:
        mgr.terminate()
        mgr.wait(timeout=10)
    except Exception:  # noqa: BLE001
        mgr.kill()
    try:
        peer_proc.kill()
    except Exception:  # noqa: BLE001
        pass
    banner_srv.stop()
    prog.close()
    return 0 if summary["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())