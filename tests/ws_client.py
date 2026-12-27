"""极简 WebSocket 客户端夹具（只用 Python 标准库，测试 /ws/log 用）。

支持：握手、解析服务端帧（不带掩码）、发送带掩码的文本/二进制/分片/Ping/Close 帧、等待 Close 码。
"""
from __future__ import annotations

import base64
import hashlib
import os
import socket
import struct
import time

WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"


class WSClient:
    def __init__(self, host: str, port: int, path: str, timeout: float = 8.0, extra_headers: dict | None = None):
        self.sock = socket.create_connection((host, port), timeout=timeout)
        self.sock.settimeout(timeout)
        key = base64.b64encode(os.urandom(16)).decode()
        self.key = key
        lines = [
            f"GET {path} HTTP/1.1",
            f"Host: {host}:{port}",
            "Upgrade: websocket",
            "Connection: Upgrade",
            f"Sec-WebSocket-Key: {key}",
            "Sec-WebSocket-Version: 13",
        ]
        for k, v in (extra_headers or {}).items():
            lines.append(f"{k}: {v}")
        req = "\r\n".join(lines) + "\r\n\r\n"
        self.sock.sendall(req.encode())
        self.f = self.sock.makefile("rb")
        status_line = self.f.readline().decode("latin1").strip()
        parts = status_line.split()
        self.status = int(parts[1]) if len(parts) >= 2 else 0
        self.headers: dict[str, str] = {}
        while True:
            line = self.f.readline()
            if line in (b"\r\n", b"\n", b""):
                break
            k, _, v = line.decode("latin1").partition(":")
            self.headers[k.strip().lower()] = v.strip()
        self.error_body = b""
        if self.status != 101:
            cl = int(self.headers.get("content-length", "0") or 0)
            if cl:
                self.error_body = self.f.read(cl)

    def accept_ok(self) -> bool:
        want = base64.b64encode(hashlib.sha1((self.key + WS_GUID).encode()).digest()).decode()
        return self.headers.get("sec-websocket-accept") == want

    def _recv_exact(self, n: int, timeout: float) -> bytes:
        self.sock.settimeout(timeout)
        out = b""
        while len(out) < n:
            chunk = self.f.read(n - len(out))
            if not chunk:
                raise EOFError("socket closed")
            out += chunk
        return out

    def read_frame(self, timeout: float = 5.0) -> tuple[int, bytes]:
        hdr = self._recv_exact(2, timeout)
        op = hdr[0] & 0x0F
        masked = (hdr[1] & 0x80) != 0
        ln = hdr[1] & 0x7F
        if ln == 126:
            ln = struct.unpack(">H", self._recv_exact(2, timeout))[0]
        elif ln == 127:
            ln = struct.unpack(">Q", self._recv_exact(8, timeout))[0]
        payload = self._recv_exact(ln, timeout) if ln else b""
        if masked:
            mask = self._recv_exact(4, timeout)
            payload = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        return op, payload

    def write_frame(self, op: int, payload: bytes, fin: bool = True) -> None:
        mask = os.urandom(4)
        b0 = (0x80 if fin else 0) | (op & 0x0F)
        n = len(payload)
        out = bytearray([b0])
        if n < 126:
            out.append(0x80 | n)
        elif n <= 0xFFFF:
            out.append(0x80 | 126)
            out += struct.pack(">H", n)
        else:
            out.append(0x80 | 127)
            out += struct.pack(">Q", n)
        out += mask
        out += bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        self.sock.sendall(bytes(out))

    def send_text(self, s: str) -> None:
        self.write_frame(0x1, s.encode("utf-8"))

    def send_binary(self, b: bytes) -> None:
        self.write_frame(0x2, b)

    def send_ping(self, b: bytes = b"") -> None:
        self.write_frame(0x9, b)

    def send_close(self, code: int = 1000, reason: str = "") -> None:
        self.write_frame(0x8, struct.pack(">H", code) + reason.encode("utf-8"))

    def wait_close(self, timeout: float = 5.0) -> tuple[int, str, bytes]:
        """读到 Close 帧为止，返回 (code, reason, 期间收到的 BINARY 数据拼接)。"""
        end = time.time() + timeout
        data = b""
        while True:
            remain = end - time.time()
            if remain <= 0:
                raise TimeoutError("wait_close timeout")
            op, payload = self.read_frame(timeout=remain)
            if op == 0x2:
                data += payload
            elif op == 0x8:
                code = struct.unpack(">H", payload[:2])[0] if len(payload) >= 2 else 0
                reason = payload[2:].decode("utf-8", errors="replace") if len(payload) > 2 else ""
                return code, reason, data
            elif op == 0x9:
                self.write_frame(0xA, payload)
            # 其他帧忽略继续等

    def read_data(self, want: int, timeout: float = 5.0) -> bytes:
        """读满 want 字节的 BINARY 数据帧（忽略 Pong）。"""
        end = time.time() + timeout
        data = b""
        while len(data) < want:
            remain = end - time.time()
            if remain <= 0:
                raise TimeoutError(f"read_data timeout: got {len(data)}/{want}")
            op, payload = self.read_frame(timeout=remain)
            if op == 0x2:
                data += payload
            elif op == 0xA:
                continue
        return data

    def is_closed(self, timeout: float = 0.5) -> bool:
        """探测连接是否已被服务端关闭（不消费意外数据：仅用于断连确认）。"""
        try:
            self.sock.settimeout(timeout)
            b = self.f.peek(1) if hasattr(self.f, "peek") else b""
            if b == b"":
                # peek 可能因缓冲为空阻塞到超时；再尝试 read(1)
                return False
            return False
        except (socket.timeout, TimeoutError):
            return False
        except (EOFError, OSError):
            return True

    def close(self) -> None:
        try:
            self.f.close()
        except Exception:  # noqa: BLE001
            pass
        try:
            self.sock.close()
        except Exception:  # noqa: BLE001
            pass