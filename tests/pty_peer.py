#!/usr/bin/env python3
"""E-LOOP 虚拟串口对端（Linux 远程测试夹具，仅标准库）。

在远程 Linux 主机上创建 PTY 对（/dev/pts/N），把 slave 路径写入文件，并起一个 TCP
控制端口与本地测试脚本交互：
  {"op":"drain"}                 取出并清空对端收到的字节 → {"ok":true,"hex":"..."}
  {"op":"rxlen"}                 当前未取字节数
  {"op":"clear"}                 清空接收缓冲
  {"op":"write","hex":"..."}     向 master 写字节（通道 RX 收到）
  {"op":"write_at","hex":"...","delay_ms":N}  延迟 N 毫秒后写入
  {"op":"echo","on":true}        自动回显收到的字节（可选 delay_ms）
  {"op":"ping"}                  存活检查

用法：python3 pty_peer.py <tcp_port> <path_file>
"""
import json
import os
import pty
import select
import socket
import sys
import threading
import time
import tty

PORT = int(sys.argv[1])
PATH_FILE = sys.argv[2]

master, slave = pty.openpty()
tty.setraw(master)
slave_path = os.ttyname(slave)
with open(PATH_FILE, "w") as f:
    f.write(slave_path)

lock = threading.Lock()
rx = bytearray()
echo_state = {"on": False, "delay_ms": 0}
stop = False


def reader_loop():
    while not stop:
        try:
            r, _, _ = select.select([master], [], [], 0.05)
        except OSError:
            time.sleep(0.02)
            continue
        if not r:
            continue
        try:
            data = os.read(master, 4096)
        except OSError:
            # slave 未打开或刚关闭：稍等再试，不退出
            time.sleep(0.02)
            continue
        if not data:
            continue
        with lock:
            rx.extend(data)
            on = echo_state["on"]
            delay = echo_state["delay_ms"]
        if on:
            if delay:
                time.sleep(delay / 1000.0)
            try:
                os.write(master, data)
            except OSError:
                pass


def write_master(data: bytes):
    try:
        os.write(master, data)
        return True
    except OSError:
        return False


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
        resp = {"ok": True}
        if op == "drain":
            with lock:
                data = bytes(rx)
                rx.clear()
            resp["hex"] = data.hex()
        elif op == "rxlen":
            with lock:
                resp["len"] = len(rx)
        elif op == "clear":
            with lock:
                rx.clear()
        elif op == "write":
            data = bytes.fromhex(req.get("hex", ""))
            resp["ok"] = write_master(data)
        elif op == "write_at":
            data = bytes.fromhex(req.get("hex", ""))
            delay = float(req.get("delay_ms", 0)) / 1000.0
            threading.Timer(delay, write_master, args=(data,)).start()
        elif op == "echo":
            with lock:
                echo_state["on"] = bool(req.get("on", False))
                echo_state["delay_ms"] = float(req.get("delay_ms", 0))
        elif op == "ping":
            resp["path"] = slave_path
        else:
            resp = {"ok": False, "error": "unknown op"}
        f.write((json.dumps(resp) + "\n").encode("utf-8"))
        f.flush()


def main():
    threading.Thread(target=reader_loop, daemon=True).start()
    srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    srv.bind(("0.0.0.0", PORT))
    srv.listen(4)
    while True:
        conn, _ = srv.accept()
        threading.Thread(target=handle, args=(conn,), daemon=True).start()


if __name__ == "__main__":
    main()