"""Minimal NFSv3 + MOUNTv3 + portmapper v2 raw RPC client for tests.

Used to verify the self-contained eadk-nfsd protocol implementation over real
TCP sockets on both Linux and Windows without requiring a kernel NFS mount
capability in the test environment.
"""
from __future__ import annotations

import socket
import struct
import time

PROG_PORTMAP = 100000
PROG_NFS = 100003
PROG_MOUNT = 100005


def _pad(n: int) -> bytes:
    return b"\x00" * ((4 - n % 4) % 4)


def x_u32(v: int) -> bytes:
    return struct.pack(">I", v & 0xFFFFFFFF)


def x_u64(v: int) -> bytes:
    return struct.pack(">Q", v & 0xFFFFFFFFFFFFFFFF)


def x_bool(v: bool) -> bytes:
    return x_u32(1 if v else 0)


def x_opaque(b: bytes) -> bytes:
    return x_u32(len(b)) + b + _pad(len(b))


def x_str(s: str) -> bytes:
    return x_opaque(s.encode("utf-8"))


class XDR:
    def __init__(self, data: bytes):
        self.b = data
        self.o = 0

    def u32(self) -> int:
        if self.o + 4 > len(self.b):
            raise ValueError("short xdr u32")
        v = struct.unpack_from(">I", self.b, self.o)[0]
        self.o += 4
        return v

    def u64(self) -> int:
        if self.o + 8 > len(self.b):
            raise ValueError("short xdr u64")
        v = struct.unpack_from(">Q", self.b, self.o)[0]
        self.o += 8
        return v

    def boolean(self) -> bool:
        return self.u32() != 0

    def opaque(self) -> bytes:
        n = self.u32()
        if self.o + n > len(self.b):
            raise ValueError("short xdr opaque")
        v = self.b[self.o:self.o + n]
        self.o += n + (4 - n % 4) % 4
        return v

    def string(self) -> str:
        return self.opaque().decode("utf-8", "replace")


class NFSRPC:
    def __init__(self, host: str, port: int = 2049, timeout: float = 5.0):
        self.host = host
        self.port = port
        self.timeout = timeout
        self.xid = 100

    def _call(self, prog: int, vers: int, proc: int, args: bytes = b"") -> bytes:
        self.xid += 1
        xid = self.xid
        msg = (x_u32(xid) + x_u32(0) + x_u32(2) + x_u32(prog) + x_u32(vers) + x_u32(proc)
               + x_u32(0) + x_u32(0) + x_u32(0) + x_u32(0) + args)
        with socket.create_connection((self.host, self.port), timeout=self.timeout) as s:
            s.settimeout(self.timeout)
            s.sendall(struct.pack(">I", 0x80000000 | len(msg)) + msg)
            hdr = b""
            while len(hdr) < 4:
                b = s.recv(4 - len(hdr))
                if not b:
                    raise AssertionError("EOF reading RPC record header")
                hdr += b
            n = struct.unpack(">I", hdr)[0] & 0x7FFFFFFF
            buf = b""
            while len(buf) < n:
                b = s.recv(n - len(buf))
                if not b:
                    raise AssertionError("EOF reading RPC record body")
                buf += b
        d = XDR(buf)
        rxid = d.u32()
        if rxid != xid:
            raise AssertionError(f"xid mismatch {rxid}!={xid}")
        if d.u32() != 1 or d.u32() != 0:
            raise AssertionError("RPC reply not accepted")
        d.u32()  # verf flavor
        d.opaque()
        acc = d.u32()
        if acc != 0:
            raise AssertionError(f"RPC accept_stat={acc} prog={prog} proc={proc}")
        return d.b[d.o:]

    def getport(self, prog: int, vers: int, prot: int = 6) -> int:
        body = self._call(PROG_PORTMAP, 2, 3, x_u32(prog) + x_u32(vers) + x_u32(prot) + x_u32(0))
        return XDR(body).u32()

    def mount(self, alias: str) -> bytes:
        body = self._call(PROG_MOUNT, 3, 1, x_str(alias))
        d = XDR(body)
        st = d.u32()
        if st != 0:
            raise AssertionError(f"MNT {alias} status={st}")
        fh = d.opaque()
        n = d.u32()
        for _ in range(n):
            d.u32()
        return fh

    def _diropargs(self, fh: bytes, name: str) -> bytes:
        return x_opaque(fh) + x_str(name)

    def _sattr(self, mode: int = 0) -> bytes:
        return (x_bool(bool(mode)) + (x_u32(mode) if mode else b"") + x_bool(False) + x_bool(False)
                + x_bool(False) + x_u32(0) + x_u32(0))

    def getattr(self, fh: bytes) -> dict:
        d = XDR(self._call(PROG_NFS, 3, 1, x_opaque(fh)))
        st = d.u32()
        if st != 0:
            return {"status": st}
        return {"status": 0, "type": d.u32(), "mode": d.u32(), "nlink": d.u32(), "uid": d.u32(),
                "gid": d.u32(), "size": d.u64()}

    def lookup(self, dir_fh: bytes, name: str):
        d = XDR(self._call(PROG_NFS, 3, 3, self._diropargs(dir_fh, name)))
        st = d.u32()
        if st != 0:
            return st, None, None
        fh = d.opaque()
        attr = None
        if d.boolean():
            attr = {"type": d.u32(), "mode": d.u32(), "nlink": d.u32(), "uid": d.u32(),
                    "gid": d.u32(), "size": d.u64()}
        return st, fh, attr

    def read(self, fh: bytes, offset: int = 0, count: int = 65536) -> bytes:
        d = XDR(self._call(PROG_NFS, 3, 6, x_opaque(fh) + x_u64(offset) + x_u32(count)))
        st = d.u32()
        if st != 0:
            raise AssertionError(f"READ status={st}")
        if d.boolean():
            for _ in range(21):
                d.u32()
        n = d.u32()
        d.boolean()
        data = d.opaque()
        if len(data) != n:
            raise AssertionError(f"READ len mismatch {len(data)}!={n}")
        return data

    def write(self, fh: bytes, offset: int, data: bytes):
        args = x_opaque(fh) + x_u64(offset) + x_u32(len(data)) + x_u32(0) + x_opaque(data)
        d = XDR(self._call(PROG_NFS, 3, 7, args))
        st = d.u32()
        if st != 0:
            return st, 0
        if d.boolean():
            d.u64()
            for _ in range(4):
                d.u32()
        if d.boolean():
            for _ in range(21):
                d.u32()
        n = d.u32()
        return st, n

    def create(self, dir_fh: bytes, name: str, mode: int = 0o644):
        args = self._diropargs(dir_fh, name) + x_u32(0) + self._sattr(mode)
        d = XDR(self._call(PROG_NFS, 3, 8, args))
        st = d.u32()
        if st != 0:
            return st, None
        fh = d.opaque()
        return st, fh

    def mkdir(self, dir_fh: bytes, name: str, mode: int = 0o755):
        args = self._diropargs(dir_fh, name) + self._sattr(mode)
        d = XDR(self._call(PROG_NFS, 3, 9, args))
        st = d.u32()
        if st != 0:
            return st, None
        fh = d.opaque()
        return st, fh

    def rename(self, from_dir: bytes, from_name: str, to_dir: bytes, to_name: str) -> int:
        args = self._diropargs(from_dir, from_name) + self._diropargs(to_dir, to_name)
        return XDR(self._call(PROG_NFS, 3, 14, args)).u32()

    def remove(self, dir_fh: bytes, name: str, rmdir: bool = False) -> int:
        return XDR(self._call(PROG_NFS, 3, 13 if rmdir else 12, self._diropargs(dir_fh, name))).u32()

    def readdir(self, dir_fh: bytes, count: int = 4096):
        args = x_opaque(dir_fh) + x_u64(0) + b"\x00" * 8 + x_u32(count)
        d = XDR(self._call(PROG_NFS, 3, 16, args))
        st = d.u32()
        if st != 0:
            raise AssertionError(f"READDIR status={st}")
        if d.boolean():
            for _ in range(21):
                d.u32()
        d.o += 8
        names = []
        while d.boolean():
            d.u64()
            names.append(d.string())
            d.u64()
        return names, d.boolean()

    def commit(self, fh: bytes) -> int:
        args = x_opaque(fh) + x_u64(0) + x_u32(0)
        d = XDR(self._call(PROG_NFS, 3, 21, args))
        return d.u32()


def wait_port(host: str, port: int, timeout: float = 5.0) -> None:
    end = time.time() + timeout
    while time.time() < end:
        try:
            with socket.create_connection((host, port), timeout=0.3):
                return
        except OSError:
            time.sleep(0.1)
    raise AssertionError(f"port {host}:{port} not listening")