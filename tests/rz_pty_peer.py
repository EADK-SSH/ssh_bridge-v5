#!/usr/bin/env python3
"""Linux 远程测试夹具：为真实 lrzsz `rz` 提供 PTY 对端并按 TCP JSON 指令启停。

PTY master 由本进程持有并作为子进程 rz 的 stdin/stdout；slave 路径写入文件，供
ssh-bridge Manager 作为串口设备打开。这样 Manager 写到 slave 的字节由 rz 从 master 读到，
rz 写到 master 的字节由 Manager 从 slave 读到。

用法：python3 rz_pty_peer.py <tcp_port> <path_file> <rz_bin> <log_dir>
协议（每行一个 JSON）：
  {"op":"start","cwd":"/tmp/recv","args":["-y"]} -> {"ok":true,"pid":..,"slave":"/dev/pts/N"}
  {"op":"stop"} -> {"ok":true}
  {"op":"status"} -> {"ok":true,"alive":bool,"rc":int|null,"log":"..."}
"""
import json
import os
import pty
import signal
import socket
import subprocess
import sys
import threading
import time
import tty

PORT = int(sys.argv[1])
PATH_FILE = sys.argv[2]
RZ_BIN = sys.argv[3]
LOG_DIR = sys.argv[4]

master, slave = pty.openpty()
slave_path = os.ttyname(slave)
tty.setraw(master)
try:
    tty.setraw(slave)
except OSError:
    pass
os.makedirs(LOG_DIR, exist_ok=True)
with open(PATH_FILE, "w") as f:
    f.write(slave_path)

lock = threading.Lock()
state = {"proc": None, "logfile": os.path.join(LOG_DIR, "rz.log"), "seq": 0}


def kill_current():
    proc = state.get("proc")
    if proc is None:
        return
    if proc.poll() is None:
        try:
            proc.terminate()
        except OSError:
            pass
        try:
            proc.wait(timeout=1.0)
        except subprocess.TimeoutExpired:
            try:
                proc.kill()
            except OSError:
                pass
    state["proc"] = None


def flush_pty():
    import termios
    for fn in (termios.TCIFLUSH, termios.TCOFLUSH):
        try:
            termios.tcflush(master, fn)
        except Exception:  # noqa: BLE001
            pass


def start(req):
    with lock:
        kill_current()
        flush_pty()
        cwd = req.get("cwd") or LOG_DIR
        os.makedirs(cwd, exist_ok=True)
        args = req.get("args") or ["-y"]
        state["seq"] += 1
        logpath = os.path.join(LOG_DIR, "rz.log")
        logf = open(logpath, "ab", buffering=0)
        try:
            proc = subprocess.Popen([RZ_BIN] + [str(a) for a in args], cwd=cwd,
                                    stdin=master, stdout=master, stderr=logf,
                                    close_fds=False)
        finally:
            logf.close()
        state["proc"] = proc
        state["logfile"] = logpath
        return {"ok": True, "pid": proc.pid, "slave": slave_path}


def status():
    with lock:
        proc = state.get("proc")
        alive = proc is not None and proc.poll() is None
        rc = proc.returncode if proc is not None else None
        try:
            with open(state["logfile"], "rb") as f:
                log = f.read()[-4000:].decode("utf-8", "replace")
        except OSError:
            log = ""
        return {"ok": True, "alive": alive, "rc": rc, "log": log}


def handle(conn):
    f = conn.makefile("rwb")
    for line in f:
        try:
            req = json.loads(line.decode("utf-8"))
        except Exception:
            f.write(b'{"ok":false,"error":"bad json"}\n')
            f.flush()
            continue
        op = req.get("op")
        try:
            if op == "start":
                resp = start(req)
            elif op == "stop":
                with lock:
                    kill_current()
                    flush_pty()
                resp = {"ok": True}
            elif op == "status":
                resp = status()
            elif op == "ping":
                resp = {"ok": True, "slave": slave_path}
            else:
                resp = {"ok": False, "error": "unknown op"}
        except Exception as exc:  # noqa: BLE001
            resp = {"ok": False, "error": repr(exc)}
        f.write((json.dumps(resp) + "\n").encode("utf-8"))
        f.flush()


def main():
    srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    srv.bind(("0.0.0.0", PORT))
    srv.listen(4)
    while True:
        conn, _ = srv.accept()
        threading.Thread(target=handle, args=(conn,), daemon=True).start()


if __name__ == "__main__":
    main()