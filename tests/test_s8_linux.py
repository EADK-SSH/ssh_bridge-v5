"""S-8 Linux 实机验证（M7 文件与网络服务：Share/TFTP/NFS/TCP 转发/发现）。

运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_s8_linux.py
"""
from __future__ import annotations

import base64
import shlex
import itertools
import hashlib
import json
import os
import socket
import struct
import sys
import threading
import time
import urllib.parse

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_NFSD = "/root/ssh-bridge-v5_work/output/linux/eadk-nfsd"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s8"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
NFSD_LOCAL = os.path.join(OUTPUT_DIR, "linux", "eadk-nfsd")
HTTP_PORT = 39088
TFTP_PORT = 39669
DISCOVERY_PORT = 39071
DISCOVERY_SSHBM_PORT = 39472
CANARY = "S8-CANARY-DO-NOT-LEAK-9f3a"


class Inst:
    def __init__(self, r: Remote):
        self.r = r
        self.host = r.cfg["host"]
        self.wd = f"{REMOTE_RUN}/wd"
        self.port = HTTP_PORT
        self.log = f"{self.wd}/manager.log"
        self.pid = None

    @property
    def base(self) -> str:
        return f"http://{self.host}:{self.port}"

    @property
    def share_abs(self) -> str:
        return f"{self.wd}/share"

    def start(self):
        self.r.run(f"mkdir -p '{self.wd}'", check=True)
        cmd = (f"cd '{self.wd}'; EADK_NFSD_PORT=39649 nohup '{REMOTE_BIN}' --work-dir '{self.wd}' --host 0.0.0.0 "
               f"--port {self.port} > '{self.log}' 2>&1 < /dev/null & echo $!")
        _, out, _ = self.r.run(cmd, timeout=15)
        self.pid = int(out.strip().splitlines()[-1])
        end = time.time() + 12
        while time.time() < end:
            try:
                s, _, b, _ = http_json("GET", self.base + "/health", timeout=2)
                if s == 200 and b.get("ok") is True:
                    return
            except Exception:  # noqa: BLE001
                pass
            time.sleep(0.1)
        _, log, _ = self.r.run(f"tail -20 '{self.log}'")
        raise AssertionError(f"manager 未就绪: {log}")

    def stop(self):
        if not self.pid:
            return
        self.r.run(f"kill -TERM {self.pid} 2>/dev/null; true")
        for _ in range(50):
            _, out, _ = self.r.run(f"ps -p {self.pid} -o pid= 2>/dev/null | wc -l")
            if out.strip() == "0":
                break
            time.sleep(0.1)
        self.pid = None

    def req(self, method, path, body=None, raw=None, headers=None, timeout=90):
        if raw is not None:
            return http_json(method, self.base + path, body=raw, headers=headers, timeout=timeout)
        return http_json(method, self.base + path, body=body, headers=headers, timeout=timeout)

    def sh(self, cmd, timeout=30):
        rc, out, err = self.r.run(cmd, timeout=timeout)
        if rc != 0:
            raise AssertionError(f"remote cmd failed rc={rc}: {cmd}\nOUT:{out}\nERR:{err}")
        return out


def wait_for(cond, timeout=5.0, what="condition", step=0.05):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(step)
    raise AssertionError(f"等待超时: {what}")


def q(s: str) -> str:
    return urllib.parse.quote(s, safe="")


def multipart_body(parts):
    boundary = "----sbv5s8boundary7MA4YWxkTrZu0gW"
    out = bytearray()
    for name, fname, content in parts:
        out += b"--" + boundary.encode() + b"\r\n"
        disp = f'form-data; name="{name}"'
        if fname is not None:
            esc = fname.replace("\\", "\\\\").replace('"', '\\"')
            disp += f'; filename="{esc}"'
        out += f"Content-Disposition: {disp}\r\n".encode("utf-8")
        if fname is not None:
            out += b"Content-Type: application/octet-stream\r\n"
        out += b"\r\n" + content + b"\r\n"
    out += b"--" + boundary.encode() + b"--\r\n"
    return bytes(out), f"multipart/form-data; boundary={boundary}"


class TftpErr(Exception):
    def __init__(self, code, msg):
        super().__init__(f"tftp error {code}: {msg}")
        self.code = code
        self.msg = msg


def _tftp_parse_opts(payload: bytes) -> dict:
    parts = payload.split(b"\x00")
    out = {}
    for i in range(0, len(parts) - 1, 2):
        k = parts[i].decode("ascii", "replace").lower()
        if not k:
            continue
        out[k] = parts[i + 1].decode("ascii", "replace")
    return out


# TFTP 协议应答从服务端新建的临时端口 (TID) 返回；Windows 防火墙会丢弃这类
# 非原端口回包（实测本机→远程 39669 能到，回包被本机丢弃），因此把 UDP 客户端
# 放到远程 Linux 本机执行，仍走真实 UDP 链路验证服务端协议。
TFTP_CLI_PY = r'''#!/usr/bin/env python3
import json, socket, struct, sys, time

class TftpErr(Exception):
    def __init__(self, code, msg):
        super().__init__("tftp error %s: %s" % (code, msg))
        self.code = code
        self.msg = msg

def parse_opts(payload):
    parts = payload.split(b"\x00")
    out = {}
    for i in range(0, len(parts) - 1, 2):
        k = parts[i].decode("ascii", "replace").lower()
        if not k:
            continue
        out[k] = parts[i + 1].decode("ascii", "replace")
    return out

def make_req(op, filename, opts):
    pkt = bytearray(struct.pack("!H", op))
    pkt += filename.encode("utf-8") + b"\x00" + b"octet" + b"\x00"
    for k, v in opts.items():
        pkt += str(k).encode() + b"\x00" + str(v).encode() + b"\x00"
    return bytes(pkt)

def check_err(raw):
    op = struct.unpack("!H", raw[:2])[0]
    if op == 5:
        code = struct.unpack("!H", raw[2:4])[0]
        raise TftpErr(code, raw[4:].split(b"\x00")[0].decode("utf-8", "replace"))
    return op

def do_get(spec):
    opts = {}
    if spec.get("blksize") is not None:
        opts["blksize"] = str(spec["blksize"])
    opts.update(spec.get("extra_opts") or {})
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(float(spec.get("timeout", 5.0)))
    try:
        s.sendto(make_req(1, spec["filename"], opts), ("127.0.0.1", int(spec["port"])))
        raw, srv = s.recvfrom(70000)
        op = check_err(raw)
        negotiated = 512
        oack_opts = {}
        expect = 1
        if op == 6:
            oack_opts = parse_opts(raw[2:])
            negotiated = int(oack_opts.get("blksize", spec.get("blksize") or 512))
            s.sendto(struct.pack("!HH", 4, 0), srv)
            raw, srv = s.recvfrom(70000)
            op = check_err(raw)
        elif spec.get("blksize") is not None:
            negotiated = int(spec["blksize"])
        data = bytearray()
        while True:
            op = check_err(raw)
            if op != 3:
                raise AssertionError("TFTP GET 非 DATA 包 op=%s" % op)
            blk = struct.unpack("!H", raw[2:4])[0]
            payload = raw[4:]
            if blk == expect:
                data += payload
                s.sendto(struct.pack("!HH", 4, blk), srv)
                expect = (expect + 1) & 0xFFFF
                if len(payload) < negotiated:
                    break
            raw, srv = s.recvfrom(70000)
        with open(spec["out"], "wb") as f:
            f.write(bytes(data))
        return {"negotiated": negotiated, "oack": oack_opts}
    finally:
        s.close()

def do_put(spec):
    data = open(spec["in"], "rb").read()
    opts = {}
    if spec.get("blksize") is not None:
        opts["blksize"] = str(spec["blksize"])
    opts.update(spec.get("extra_opts") or {})
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(float(spec.get("timeout", 5.0)))
    try:
        s.sendto(make_req(2, spec["filename"], opts), ("127.0.0.1", int(spec["port"])))
        raw, srv = s.recvfrom(70000)
        op = check_err(raw)
        negotiated = 512
        oack_opts = {}
        if op == 6:
            oack_opts = parse_opts(raw[2:])
            negotiated = int(oack_opts.get("blksize", spec.get("blksize") or 512))
        elif op == 4:
            if struct.unpack("!H", raw[2:4])[0] != 0:
                raise AssertionError("WRQ 初始 ACK 块号非 0")
            negotiated = int(spec["blksize"]) if spec.get("blksize") is not None else 512
        else:
            raise AssertionError("WRQ 收到非预期 op=%s" % op)
        chunks = [data[i:i + negotiated] for i in range(0, len(data), negotiated)]
        if not chunks or len(data) % negotiated == 0:
            chunks.append(b"")
        for i, chunk in enumerate(chunks, start=1):
            blk = i & 0xFFFF
            s.sendto(struct.pack("!HH", 3, blk) + chunk, srv)
            while True:
                raw, srv = s.recvfrom(70000)
                op2 = check_err(raw)
                if op2 == 4 and struct.unpack("!H", raw[2:4])[0] == blk:
                    break
        return {"negotiated": negotiated, "oack": oack_opts}
    finally:
        s.close()

def do_abandon(spec):
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(float(spec.get("timeout", 3.0)))
    try:
        opts = {}
        if spec.get("blksize") is not None:
            opts["blksize"] = str(spec["blksize"])
        s.sendto(make_req(2, spec["filename"], opts), ("127.0.0.1", int(spec["port"])))
        raw, srv = s.recvfrom(4096)
        op = struct.unpack("!H", raw[:2])[0]
        time.sleep(float(spec.get("wait", 1.6)))
        return {"first_op": op}
    finally:
        s.close()

def main():
    spec = json.loads(sys.argv[1])
    try:
        op = spec["op"]
        fn = {"get": do_get, "put": do_put, "abandon": do_abandon}[op]
        res = fn(spec)
        res["ok"] = True
        print(json.dumps(res))
    except TftpErr as e:
        print(json.dumps({"error": e.code, "message": e.msg}))
    except socket.timeout:
        print(json.dumps({"error": "timeout", "message": "timed out"}))

if __name__ == "__main__":
    main()
'''

TFTP_INST = None
_TFTP_SEQ = itertools.count(1)


def _tftp_run(spec: dict) -> dict:
    inst = TFTP_INST
    if inst is None:
        raise RuntimeError("TFTP_INST 未初始化")
    spec = dict(spec)
    spec.setdefault("port", TFTP_PORT)
    spec["host"] = "127.0.0.1"
    cmd = "python3 '%s/tftp_cli.py' %s" % (REMOTE_RUN, shlex.quote(json.dumps(spec)))
    rc, out, err = inst.r.run(cmd, timeout=90)
    lines = [ln for ln in out.splitlines() if ln.strip()]
    if not lines:
        raise AssertionError(f"tftp 远程客户端无输出 rc={rc} err={err!r}")
    try:
        obj = json.loads(lines[-1])
    except Exception as e:  # noqa: BLE001
        raise AssertionError(f"tftp 远程客户端输出异常: {lines[-1]!r} err={err!r}") from e
    if obj.get("error") == "timeout":
        raise TimeoutError("timed out")
    if "error" in obj:
        raise TftpErr(int(obj["error"]), obj.get("message", ""))
    return obj


HTTP_CLI_PY = r'''#!/usr/bin/env python3
import base64, json, sys, urllib.request, urllib.error

spec = json.loads(sys.argv[1])
body = base64.b64decode(spec["body_b64"]) if spec.get("body_b64") else None
headers = dict(spec.get("headers") or {})
req = urllib.request.Request(spec["url"], data=body, method=spec["method"], headers=headers)
try:
    with urllib.request.urlopen(req, timeout=60) as r:
        code, h, out = r.status, dict(r.headers), r.read()
except urllib.error.HTTPError as e:
    code, h, out = e.code, dict(e.headers), e.read()
print(json.dumps({"status": code, "headers": h, "body_b64": base64.b64encode(out).decode()}))
'''


def remote_http_json(inst, method, path, body=None, raw=None, headers=None):
    hdrs = dict(headers or {})
    if raw is not None:
        data = raw
    elif body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    else:
        data = None
    spec = {"method": method, "url": f"http://127.0.0.1:{inst.port}{path}", "headers": hdrs}
    if data is not None:
        spec["body_b64"] = base64.b64encode(data).decode("ascii")
    cmd = "python3 '%s/http_cli.py' %s" % (REMOTE_RUN, shlex.quote(json.dumps(spec)))
    rc, out, err = inst.r.run(cmd, timeout=90)
    lines = [ln for ln in out.splitlines() if ln.strip()]
    if not lines:
        raise AssertionError(f"远端回环请求无输出 rc={rc} err={err!r} spec={method} {path}")
    obj = json.loads(lines[-1])
    rawb = base64.b64decode(obj.get("body_b64", ""))
    try:
        parsed = json.loads(rawb.decode("utf-8")) if rawb else None
    except Exception:  # noqa: BLE001
        parsed = None
    return int(obj["status"]), obj.get("headers", {}), parsed, rawb


def tftp_get(host, port, filename, blksize=None, extra_opts=None, timeout=5.0):
    inst = TFTP_INST
    tmp = inst.r.rewrite(f"{REMOTE_RUN}/.tftp-get-{next(_TFTP_SEQ)}.bin")
    spec = {"op": "get", "port": port, "filename": filename, "out": tmp, "timeout": timeout}
    if blksize is not None:
        spec["blksize"] = blksize
    if extra_opts:
        spec["extra_opts"] = extra_opts
    try:
        res = _tftp_run(spec)
        with inst.r.sftp().open(tmp, "rb") as f:
            data = f.read()
        return data, int(res["negotiated"]), res.get("oack") or {}
    finally:
        try:
            inst.r.sftp().remove(tmp)
        except OSError:
            pass


def tftp_put(host, port, filename, data: bytes, blksize=None, extra_opts=None, timeout=5.0):
    inst = TFTP_INST
    tmp = inst.r.rewrite(f"{REMOTE_RUN}/.tftp-put-{next(_TFTP_SEQ)}.bin")
    spec = {"op": "put", "port": port, "filename": filename, "in": tmp, "timeout": timeout}
    if blksize is not None:
        spec["blksize"] = blksize
    if extra_opts:
        spec["extra_opts"] = extra_opts
    try:
        with inst.r.sftp().open(tmp, "wb") as f:
            f.write(data)
        res = _tftp_run(spec)
        return int(res["negotiated"]), res.get("oack") or {}
    finally:
        try:
            inst.r.sftp().remove(tmp)
        except OSError:
            pass


def tcp_connect(host, port, timeout=3.0):
    return socket.create_connection((host, port), timeout=timeout)


def tcp_exchange(sock, payload: bytes, timeout=3.0) -> bytes:
    sock.settimeout(timeout)
    sock.sendall(payload)
    out = bytearray()
    end = time.time() + timeout
    while time.time() < end and len(out) < len(payload):
        try:
            b = sock.recv(4096)
        except socket.timeout:
            break
        if not b:
            break
        out += b
    return bytes(out)


def main() -> int:
    cfg = load_remote_config()
    r = Remote(cfg)
    runner = CaseRunner("S-8 linux 实机（M7 文件与网络服务）")
    inst = Inst(r)
    echo_pids = []
    try:
        r.run("pkill -f '[s]sh_bridge_manager.*run-s8' 2>/dev/null; pkill -f '[e]cho_srv.py 127.0.0.' 2>/dev/null; pkill -KILL -x eadk-nfsd 2>/dev/null; true")
        time.sleep(0.2)
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.put(NFSD_LOCAL, REMOTE_NFSD, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
        with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "nfs_rpc.py"), "rb") as f:
            with r.sftp().open(r.rewrite(f"{REMOTE_RUN}/nfs_rpc.py"), "wb") as dst:
                dst.write(f.read())
        with r.sftp().open(r.rewrite(f"{REMOTE_RUN}/tftp_cli.py"), "w") as f:
            f.write(TFTP_CLI_PY)
        with r.sftp().open(r.rewrite(f"{REMOTE_RUN}/http_cli.py"), "w") as f:
            f.write(HTTP_CLI_PY)
        global TFTP_INST
        TFTP_INST = inst
        inst.start()
        r.run(f"printf '%s' '{CANARY}' > '{inst.wd}/secret-share-canary.txt'", check=True)
        r.run(f"mkdir -p '{inst.share_abs}' && ln -sfn ../secret-share-canary.txt '{inst.share_abs}/link-out'", check=True)

        # ---------- L01 状态/操作/页面/扫描/工具文档 ----------
        def l01_basics():
            s, _, ops, _ = inst.req("GET", "/operations")
            assert s == 200 and ops["count"] == 79 and len(ops["operations"]) == 79, (s, ops.get("count"))
            names = {o["name"] for o in ops["operations"]}
            need = {"agent_scan", "tftp_status", "tftp_ips", "tftp_config", "tftp_files", "tftp_abspath",
                    "tftp_mkdir", "tftp_upload", "tftp_download", "tftp_md5", "tftp_delete", "tftp_rename",
                    "share_upload", "share_file", "nfs_status", "nfs_config", "tcp_forward_status",
                    "tcp_forward_config", "tcp_forward_map", "cli_wrap_doc", "cli_wrap_py"}
            assert need <= names, need - names
            s, _, hp, _ = inst.req("GET", "/api/help")
            assert s == 200 and hp["operations"] == ops["operations"] and len(hp["examples"]) == 79, (s, len(hp.get("examples", [])))

            s, _, st, _ = inst.req("GET", "/tftp/status")
            assert s == 200 and st["ok"] is True and st["running"] is False and st["enable"] is False, st
            for k in ("port", "root", "bind_ip", "blksize_default", "blksize_max", "max_bytes_default_blksize",
                      "last_xfer_at", "last_xfer_op", "last_xfer_path", "last_xfer_bytes", "last_xfer_blksize",
                      "last_xfer_ok", "last_xfer_error", "limit_hint", "error"):
                assert k in st, f"/tftp/status 缺字段 {k}: {st}"
            assert st["blksize_default"] == 512 and st["blksize_max"] == 65464 and st["max_bytes_default_blksize"] == 33553920, st
            assert "33,553,920" in st["limit_hint"] and "NFS/Share" in st["limit_hint"], st
            assert st["error"] == "" and st["root"].endswith("/share") and st["bind_ip"] == "", st

            s, _, ips, _ = inst.req("GET", "/tftp/ips")
            assert s == 200 and ips["ok"] is True and len(ips["ips"]) >= 1, ips
            assert all(isinstance(x, str) and x.count(".") == 3 for x in ips["ips"]), ips
            assert isinstance(ips["interfaces"], list) and ips["recommended"], ips

            s, _, sc, _ = inst.req("GET", "/agent/scan")
            assert s == 200 and sc["ok"] is True, (s, sc)
            for k in ("host_ip", "alias", "http_port", "local_ips", "interfaces", "channels", "candidates",
                      "login_candidates", "discovery", "capabilities"):
                assert k in sc, f"/agent/scan 缺字段 {k}: {sc}"
            assert sc["http_port"] == HTTP_PORT and isinstance(sc["channels"], list) and isinstance(sc["candidates"], list), sc
            assert sc["discovery"]["running"] is True and sc["discovery"]["listen_count"] == 2, sc["discovery"]
            assert sc["capabilities"].get("share") is True and sc["capabilities"].get("tftp") is True, sc["capabilities"]

            for p in ("/tftp", "/share", "/nfs", "/tcp-forward", "/tcp_forward"):
                s, h, raw, _ = inst.req("GET", p)
                assert s == 200 and "text/html" in h.get("Content-Type", ""), (p, s, h)
            s, _, b1, _ = inst.req("GET", "/tcp-forward/status")
            s2, _, b2, _ = inst.req("GET", "/tcp_forward/status")
            assert s == 200 and s2 == 200 and b1 == b2, (b1, b2)

            s, h, _, raw = inst.req("GET", "/share/tools/eadk_board.md")
            txt = raw.decode("utf-8", "replace")
            assert s == 200 and "curl" in txt and "eadk_board.py" in txt and "Authorization" in txt, (s, h, txt[:300])
            s, h, _, raw = inst.req("GET", "/share/tools/eadk_board.py")
            assert s == 200 and "attachment" in h.get("Content-Disposition", "") and len(raw) <= 32768 and len(raw) > 100, (s, h, len(raw))
            compile(raw.decode("utf-8"), "eadk_board.py", "exec")
            s, h, _, raw = inst.req("GET", "/share/tools/../secret-share-canary.txt")
            assert s in (400, 403, 404) and CANARY.encode() not in raw, (s, raw[:100])

        runner.check("S8-L01", "TC-FILE-019/021、TC-NET-006/009：/operations 79、/tftp 状态字段、/tftp/ips、/agent/scan、页面/别名、工具下载与 py 语法、工具路径穿越拒绝", l01_basics)

        # ---------- L02 路径安全矩阵 ----------
        def l02_path_security():
            remote_hits = []

            def rq(method, path, body=None, raw=None, headers=None):
                try:
                    return inst.req(method, path, body=body, raw=raw, headers=headers)
                except ConnectionResetError:
                    # 明文 HTTP 中携带绝对路径/盘符等攻击串时，中间网络设备会直接
                    # RST 本机连接（远端 127.0.0.1 回环实测服务端正常返回 400）。
                    # 这类请求改由远端本机回环复测，仍然验证被测服务端逻辑。
                    remote_hits.append((method, path))
                    return remote_http_json(inst, method, path, body=body, raw=raw, headers=headers)

            s, _, _, _ = rq("POST", "/tftp/upload?path=s8_safe_canary.txt", raw=b"safe-data")
            assert s == 200
            before = inst.sh(f"cat '{inst.wd}/secret-share-canary.txt'")
            assert before == CANARY
            attacks = [
                "..", "../secret-share-canary.txt", "..\\..\\secret-share-canary.txt",
                "/etc/passwd", "C:\\Windows\\win.ini", "\\\\server\\share", ".", "a\x00b", "a" * 4200,
                "link-out", "link-out/secret",
            ]
            encoded = ["%2e%2e%2fsecret-share-canary.txt", "%252e%252e%252f", "%2e%2e%2f%2e%2e%2fetc%2fpasswd"]
            endpoints_q = [
                ("GET", "/tftp/files?path={}"),
                ("GET", "/tftp/abspath?path={}"),
                ("GET", "/tftp/download?path={}"),
                ("GET", "/tftp/md5?path={}"),
            ]
            for atk in attacks:
                for method, tmpl in endpoints_q:
                    s, _, b, raw = rq(method, tmpl.format(q(atk)))
                    assert s in (400, 403, 404), f"{method} {tmpl} atk={atk!r} -> {s} {b}"
                    assert CANARY.encode() not in raw, f"响应泄漏 canary atk={atk!r}"
            for pre in encoded:
                for method, tmpl in endpoints_q:
                    s, _, b, raw = rq(method, tmpl.format(pre))
                    assert s in (400, 403, 404), f"{method} pre={pre} atk -> {s} {b}"
                    assert CANARY.encode() not in raw

            # JSON 端点（空串单独测；files?path= 空串合法表示根）
            for atk in attacks + ["", "%2e%2e%2fsecret-share-canary.txt"]:
                for path, body in (("/tftp/mkdir", {"path": atk}), ("/tftp/delete", {"path": atk}),
                                   ("/tftp/rename", {"from": atk, "to": "renamed-x"}),
                                   ("/tftp/rename", {"from": "s8_safe_canary.txt", "to": atk})):
                    s, _, b, _ = rq("POST", path, body=body)
                    assert s in (400, 403, 404), f"{path} {body!r} -> {s} {b}"
                s, _, b, _ = rq("POST", "/tftp/upload?path=" + q(atk), raw=b"pwn")
                assert s in (400, 403, 404), f"upload atk={atk!r} -> {s} {b}"
            for pre in encoded:
                s, _, b, _ = rq("POST", "/tftp/upload?path=" + pre, raw=b"pwn")
                assert s in (400, 403, 404), f"upload pre={pre} -> {s} {b}"

            # /share/upload 注入 dir 与 filename（dir 允许根内相对子目录，filename 不允许路径片段）
            for atk in attacks + ["../secret-share-canary.txt"]:
                raw_body, ct = multipart_body([("dir", None, atk.encode()), ("file", "a.txt", b"pwn")])
                s, _, b, _ = rq("POST", "/share/upload", raw=raw_body, headers={"Content-Type": ct})
                assert s in (400, 403, 404), f"share upload dir={atk!r} -> {s} {b}"
            for atk in attacks + ["../secret-share-canary.txt", "sub/evil"]:
                raw_body, ct = multipart_body([("file", atk, b"pwn")])
                s, _, b, _ = rq("POST", "/share/upload", raw=raw_body, headers={"Content-Type": ct})
                assert s in (400, 403, 404), f"share upload filename={atk!r} -> {s} {b}"

            # GET /share/<path> 直取注入
            for atk in attacks + ["../secret-share-canary.txt", "link-out", "link-out/secret"]:
                s, _, _, raw = rq("GET", "/share/" + q(atk))
                assert s in (400, 403, 404), f"GET /share/{atk!r} -> {s} {raw[:80]!r}"
                assert CANARY.encode() not in raw
            for pre in encoded:
                s, _, _, raw = rq("GET", "/share/" + pre)
                assert s in (400, 403, 404) and CANARY.encode() not in raw, (pre, s)
            if remote_hits:
                print(f"  [L02] 本机跨网请求被中间设备直接 RST {len(remote_hits)} 次，已由远端回环复测（示例 {remote_hits[0][0]} {remote_hits[0][1][:60]!r}）")

            after = inst.sh(f"cat '{inst.wd}/secret-share-canary.txt'")
            assert after == CANARY, (before, after)
            assert inst.sh(f"test -f '{inst.share_abs}/s8_safe_canary.txt' && echo YES").strip() == "YES"
            assert inst.sh(f"test ! -e '{inst.wd}/renamed-x' && test ! -e '{inst.wd}/pwn' && test ! -e '{inst.share_abs}/renamed-x' && echo CLEAN").strip() == "CLEAN"
            assert inst.sh(f"find '{inst.share_abs}' -name '.upload-*' | wc -l").strip() == "0"
            assert inst.sh(f"test -f '{inst.share_abs}/s8_safe_canary.txt' && test ! -e '{inst.share_abs}/sub/evil' && echo OK").strip() == "OK"

        runner.check("S8-L02", "TC-FILE-013：路径穿越/编码/绝对路径/盘符/NUL/超长/符号链接越界矩阵（files/abspath/download/md5/mkdir/delete/rename/upload/share upload/share 直取）全部拒绝且 canary/目录树不变", l02_path_security)

        # ---------- L03 CRUD 正常流程 ----------
        def l03_crud():
            s, _, b, _ = inst.req("POST", "/tftp/config", {"enable": False, "create_board_dirs": False, "allow_write": True})
            assert s == 200 and b["enable"] is False and b["running"] is False, (s, b)
            s, _, b, _ = inst.req("POST", "/tftp/mkdir", {"path": "sub"})
            assert s == 200 and b["path"] == "sub", (s, b)
            payload = b"\x00\x01abc\r\n\xff\xfe"
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=sub/a.bin", raw=payload)
            assert s == 200 and b["ok"] and b["path"] == "sub/a.bin" and b["size"] == len(payload) and b["md5"] == hashlib.md5(payload).hexdigest(), (s, b)
            s, _, b, _ = inst.req("GET", "/tftp/files?path=sub")
            assert s == 200 and b["path"] == "sub" and len(b["entries"]) == 1, (s, b)
            e = b["entries"][0]
            assert e["name"] == "a.bin" and e["is_dir"] is False and e["size"] == len(payload) and e["mtime"], e
            s, _, b, _ = inst.req("GET", "/tftp/files")
            assert s == 200 and any(x["name"] == "sub" and x["is_dir"] for x in b["entries"]), b
            assert not any(x["name"] in ("SER_A", "SSH_A") for x in b["entries"]), "create_board_dirs=false 不应自动建通道目录"
            s, _, b, _ = inst.req("GET", "/tftp/abspath?path=" + q("sub/a.bin"))
            assert s == 200 and b["abspath"] == f"{inst.r.rewrite(inst.share_abs)}/sub/a.bin" and b["abspath"].startswith("/"), b
            s, _, b, _ = inst.req("GET", "/tftp/md5?path=" + q("sub/a.bin"))
            assert s == 200 and b["md5"] == hashlib.md5(payload).hexdigest() and b["size"] == len(payload), b
            s, _, _, raw = inst.req("GET", "/tftp/download?path=" + q("sub/a.bin"))
            assert s == 200 and raw == payload
            s, _, b, _ = inst.req("POST", "/tftp/rename", {"from": "sub/a.bin", "to": "sub/b.bin"})
            assert s == 200 and b["from"] == "sub/a.bin" and b["to"] == "sub/b.bin", (s, b)
            assert inst.req("GET", "/tftp/md5?path=" + q("sub/a.bin"))[0] == 404
            assert inst.req("GET", "/tftp/md5?path=" + q("sub/b.bin"))[0] == 200
            s, _, b, _ = inst.req("POST", "/tftp/delete", {"path": "sub"})
            assert s == 409 and b.get("error") == "directory not empty", (s, b)
            assert inst.req("GET", "/tftp/files?path=sub")[1].get("Content-Type") is not None
            s, _, b, _ = inst.req("POST", "/tftp/delete", {"path": "sub/b.bin"})
            assert s == 200 and b["ok"] is True, (s, b)
            s, _, b, _ = inst.req("POST", "/tftp/delete", {"path": "sub"})
            assert s == 200 and b["ok"] is True, (s, b)
            # 不存在路径
            for method, path in (("GET", "/tftp/md5?path=nope.bin"), ("GET", "/tftp/download?path=nope.bin"),
                                 ("GET", "/tftp/files?path=nope"), ("POST", "/tftp/delete")):
                body = {"path": "nope.bin"} if method == "POST" else None
                s, _, b, _ = inst.req(method, path, body=body)
                assert s == 404, (method, path, s, b)
            # /share 直取内容与安全头；反斜杠路径规范化
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=" + q("sub2\\c.txt"), raw=b"hello-share")
            assert s == 200 and b["path"] == "sub2/c.txt", (s, b)
            s, h, _, raw = inst.req("GET", "/share/sub2/c.txt")
            assert s == 200 and raw == b"hello-share" and h.get("X-Content-Type-Options") == "nosniff" and "sandbox" in h.get("Content-Security-Policy", ""), (s, h)
            # html 不允许被当页面执行
            inst.req("POST", "/tftp/upload?path=x.html", raw=b"<script>1</script>")
            s, h, _, raw = inst.req("GET", "/share/x.html")
            assert s == 200 and h.get("Content-Type", "").startswith("application/octet-stream") and "sandbox" in h.get("Content-Security-Policy", ""), (s, h)
            # 空串删除
            assert inst.req("POST", "/tftp/delete", {"path": ""})[0] == 400

        runner.check("S8-L03", "TC-FILE-014/023：mkdir、上传、列表、abspath、md5、下载、rename、非空目录拒绝、删除、不存在 404、/share 直取与安全头、反斜杠规范化", l03_crud)

        # ---------- L04 分片上传与 MD5 规则 ----------
        def l04_fragments():
            full10 = bytes((i * 7 + 3) % 256 for i in range(10240))
            first5 = full10[:5120]
            first3 = full10[:3072]
            body5 = full10[3072:8192]
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=frag.bin", raw=first5)
            assert s == 200 and b["offset"] == 0 and b["chunk"] == 5120 and b["size"] == 5120, b
            assert b.get("md5") == hashlib.md5(first5).hexdigest(), b
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=frag.bin&offset=0", raw=first3)
            assert s == 200 and b["offset"] == 0 and b["size"] == 3072 and "md5" not in b, b
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=frag.bin&offset=3", raw=body5)
            assert s == 200 and b["offset"] == 3 and b["size"] == 3 + len(body5) and "md5" not in b, b
            expected = bytearray(first3[:3] + body5)
            s, _, _, raw = inst.req("GET", "/tftp/download?path=frag.bin")
            assert s == 200 and raw == bytes(expected), (s, len(raw), hashlib.md5(raw).hexdigest())
            # 乱序跳写（文件内区间覆盖）
            tail = b"\xaa\xbb\xcc\xdd" * 512
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=frag.bin&offset=8", raw=tail)
            assert s == 200 and b["size"] == len(expected) and "md5" not in b, (s, b)
            expected[8:8 + len(tail)] = tail
            # 越界 offset 写入产生零洞
            hole_off = 10000
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=frag.bin&offset=%d" % hole_off, raw=b"END")
            assert s == 200 and b["size"] == hole_off + 3 and "md5" not in b, (s, b)
            expected = expected + bytearray(hole_off - len(expected)) + b"END"
            s, _, _, raw = inst.req("GET", "/tftp/download?path=frag.bin")
            assert s == 200 and raw == bytes(expected) and raw[hole_off - 4:hole_off] == b"\x00\x00\x00\x00", (s, len(raw))
            # 非法 offset
            snap = inst.req("GET", "/tftp/md5?path=frag.bin")[2]
            for ov in ("-1", "abc", "1.5", ""):
                s, _, b, _ = inst.req("POST", f"/tftp/upload?path=frag.bin&offset={ov}", raw=b"xx")
                assert s == 400 and "invalid offset" in str(b.get("error", "")), (ov, s, b)
            assert inst.req("GET", "/tftp/md5?path=frag.bin")[2] == snap, "非法 offset 不应改动文件"
            # md5=1 / md5=0
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=frag.bin&offset=0&md5=1", raw=b"hello-md5")
            assert s == 200 and b["md5"] == hashlib.md5(b"hello-md5").hexdigest(), b
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=frag.bin&md5=0", raw=b"no-md5")
            assert s == 200 and "md5" not in b and b["size"] == 6, b
            s, _, b, _ = inst.req("GET", "/tftp/md5?path=frag.bin")
            assert s == 200 and b["md5"] == hashlib.md5(b"no-md5").hexdigest(), b
            # 空 body
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=empty.bin", raw=b"")
            assert s == 200 and b["size"] == 0 and b["md5"] == hashlib.md5(b"").hexdigest(), (s, b)
            # 非法 md5 选项
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=x.bin&md5=maybe", raw=b"x")
            assert s == 400, (s, b)

            # allow_write=false 只读边界
            s, _, b, _ = inst.req("POST", "/tftp/config", {"allow_write": False})
            assert s == 200, (s, b)
            assert inst.req("POST", "/tftp/upload?path=ro.bin", raw=b"x")[0] == 403
            assert inst.req("POST", "/tftp/mkdir", {"path": "ro"})[0] == 403
            assert inst.req("POST", "/tftp/delete", {"path": "x.html"})[0] == 403
            assert inst.req("POST", "/tftp/rename", {"from": "x.html", "to": "y.html"})[0] == 403
            assert inst.req("GET", "/tftp/md5?path=ro.bin")[0] == 404
            inst.req("POST", "/tftp/config", {"allow_write": True})

            # 并发分片写同文件不同 offset
            payload_a = b"A" * 8192
            payload_b = b"B" * 4096
            res = [None, None]
            def do_up(i, path, payload):
                res[i] = inst.req("POST", "/tftp/upload?path=" + path, raw=payload)
            t1 = threading.Thread(target=do_up, args=(0, "conc_tftp.bin&offset=0", payload_a))
            t2 = threading.Thread(target=do_up, args=(1, "conc_tftp.bin&offset=4096", payload_b))
            t1.start(); t2.start(); t1.join(15); t2.join(15)
            for rr in res:
                assert rr[0] == 200, rr
            s, _, mb, _ = inst.req("GET", "/tftp/md5?path=conc_tftp.bin")
            assert s == 200 and mb["size"] in (4096, 8192), mb
            s, _, _, raw = inst.req("GET", "/tftp/download?path=conc_tftp.bin")
            assert s == 200 and len(raw) == mb["size"] and hashlib.md5(raw).hexdigest() == mb["md5"]

        runner.check("S8-L04", "TC-FILE-015/016/022：分片 offset=0 截断、offset 定位零洞、乱序、非法 offset 不写、md5 1/0 规则、空 body、allow_write=false、并发分片无 500", l04_fragments)

        # ---------- L05 大文件/二进制/超限 ----------
        def l05_large_binary():
            big = bytes(((i * 131 + (i >> 8)) % 256) for i in range(1024 * 1024))
            big = big[:100] + b"\x00\r\n\xff\xfe" + big[105:]
            src_md5 = hashlib.md5(big).hexdigest()
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=big.bin", raw=big)
            assert s == 200 and b["size"] == len(big) and b["md5"] == src_md5, (s, b.get("size"), b.get("md5"))
            s, h, _, raw = inst.req("GET", "/tftp/download?path=big.bin")
            assert s == 200 and len(raw) == len(big) and hashlib.md5(raw).hexdigest() == src_md5, (s, len(raw))
            assert h.get("Content-Type", "").startswith("application/octet-stream"), h
            s, _, _, raw = inst.req("GET", "/share/big.bin")
            assert s == 200 and len(raw) == len(big) and hashlib.md5(raw).hexdigest() == src_md5, (s, len(raw))
            s, _, mb, _ = inst.req("GET", "/tftp/md5?path=big.bin")
            assert s == 200 and mb["md5"] == src_md5 and mb["size"] == len(big), mb

            too_big = b"\x5a" * (32 * 1024 * 1024)
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=too_big.bin", raw=too_big)
            assert s == 400 and b.get("error") == "file too large" and "limit_hint" in b and b.get("limit") == 33553920, (s, b)
            assert "33,553,920" in b["limit_hint"] and "NFS/Share" in b["limit_hint"], b
            assert inst.req("GET", "/tftp/md5?path=too_big.bin")[0] == 404, "超限文件不应留下半成品"
            assert inst.req("GET", "/share/too_big.bin")[0] == 404

        runner.check("S8-L05", "TC-FILE-017：1MiB 含 NUL/CRLF/非 UTF-8 二进制上传下载三处 MD5 一致；32MiB 超 33,553,920 上限拒绝并带 limit_hint、无半成品", l05_large_binary)

        # ---------- L06 Multipart 上传 ----------
        def l06_multipart():
            b1 = bytes(range(256)) * 4096
            b2 = b"second file " * 1000
            raw_body, ct = multipart_body([
                ("dir", None, b"up"),
                ("file", "one.bin", b1),
                ("file", "two.txt", b2),
            ])
            s, _, b, _ = inst.req("POST", "/share/upload", raw=raw_body, headers={"Content-Type": ct})
            assert s == 200 and b["ok"] and b["dir"] == "up" and b["count"] == 2, (s, b)
            names = {x["name"]: x for x in b["files"]}
            assert set(names) == {"one.bin", "two.txt"}, names
            assert names["one.bin"]["md5"] == hashlib.md5(b1).hexdigest() and names["one.bin"]["size"] == len(b1), names
            assert names["two.txt"]["md5"] == hashlib.md5(b2).hexdigest() and names["two.txt"]["size"] == len(b2), names
            assert inst.req("GET", "/share/up/one.bin")[3] == b1
            s, _, fl, _ = inst.req("GET", "/tftp/files?path=up")
            assert s == 200 and {x["name"] for x in fl["entries"]} == {"one.bin", "two.txt"}, fl

            raw_body, ct = multipart_body([("file", "1970.txt", b"\x00" * 1970)])
            s, _, b, _ = inst.req("POST", "/share/upload", raw=raw_body, headers={"Content-Type": ct})
            assert s == 200 and b["dir"] == "" and b["files"][0]["path"] == "1970.txt", (s, b)
            assert inst.req("GET", "/tftp/md5?path=1970.txt")[2]["md5"] == hashlib.md5(b"\x00" * 1970).hexdigest()

            cn_name = '报告 "最终" 1.txt'
            raw_body, ct = multipart_body([("dir", None, "中文 目录".encode()), ("file", cn_name, "内容-ok".encode())])
            s, _, b, _ = inst.req("POST", "/share/upload", raw=raw_body, headers={"Content-Type": ct})
            assert s == 200 and b["files"][0]["name"] == cn_name and b["dir"] == "中文 目录", (s, b)
            url = "/share/" + q("中文 目录/" + cn_name)
            s, _, _, raw = inst.req("GET", url)
            assert s == 200 and raw == "内容-ok".encode(), (s, raw)

            # 非法 multipart / 无文件 / 非法文件名
            s, _, b, _ = inst.req("POST", "/share/upload", raw=b"not multipart", headers={"Content-Type": "multipart/form-data; boundary=xyz"})
            assert s == 400, (s, b)
            raw_body, ct = multipart_body([("dir", None, b"onlydir")])
            s, _, b, _ = inst.req("POST", "/share/upload", raw=raw_body, headers={"Content-Type": ct})
            assert s == 400 and b.get("error") == "no files", (s, b)
            for bad in ("../evil", "sub/evil", "..\\evil"):
                raw_body, ct = multipart_body([("file", bad, b"pwn")])
                s, _, b, _ = inst.req("POST", "/share/upload", raw=raw_body, headers={"Content-Type": ct})
                assert s == 400 and b.get("error") == "invalid path", (bad, s, b)
                assert inst.sh(f"test ! -e '{inst.wd}/evil' && test ! -e '{inst.share_abs}/evil' && echo CLEAN").strip() == "CLEAN"
            assert inst.sh(f"find '{inst.share_abs}' -name '.upload-*' | wc -l").strip() == "0"

        runner.check("S8-L06", "TC-FILE-018：multipart dir+两文件、缺省落根、中文/空格/引号文件名、非法 multipart/缺文件拒绝、filename 路径片段拒绝、无临时残留", l06_multipart)

        # ---------- L07 TFTP 配置/板目录/IP ----------
        state = {}
        def l07_tftp_config():
            s, _, b, _ = inst.req("GET", "/tftp/config")
            assert s == 200 and b["ok"] is True and b["port"] == 69 and b["root"] == "share", (s, b)
            # 添加两个通道并设默认登录候选
            s, _, full, _ = inst.req("GET", "/config/full")
            assert s == 200
            full["default"]["login_credentials"] = [{"username": "root", "password": "pw-one"}, {"username": "admin", "password": "pw-two"}]
            full["boards"] = {
                "SER_A": {"serial_device": "/dev/ttyS99", "auto_open": False, "discoverable": True,
                          "target_username": "root", "buttons": [{"id": "btn_reset", "label": "Reset", "enable": True}]},
                "SER_HIDDEN": {"serial_device": "/dev/ttyS98", "auto_open": False, "discoverable": False},
            }
            full["ssh"] = {"SSH_A": {"host": "127.0.0.1", "port": 2222, "auto_open": False, "discoverable": False,
                                     "buttons": [{"id": "ssh_btn", "label": "SSHBtn", "enable": True}]}}
            s, _, res, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, res)

            s, _, st, _ = inst.req("POST", "/tftp/config", {"enable": True, "port": TFTP_PORT, "root": "share",
                                                           "bind_ip": "", "create_board_dirs": True, "allow_write": True})
            assert s == 200 and st["ok"] and st["running"] and st["enable"] and st["port"] == TFTP_PORT and st["error"] == "", (s, st)
            assert st["bind_ip"] == "" and st["root"].endswith("/share"), st
            # 监听端口确认
            ss = inst.sh("ss -lun 2>/dev/null | grep -E ':%d\\b' || true" % TFTP_PORT)
            assert f":{TFTP_PORT}" in ss, f"UDP {TFTP_PORT} 未监听: {ss!r}"
            # 首次列目录建通道目录
            s, _, fl, _ = inst.req("GET", "/tftp/files")
            dirs = {x["name"] for x in fl["entries"] if x["is_dir"]}
            assert {"SER_A", "SER_HIDDEN", "SSH_A"} <= dirs, dirs
            # 非法配置不写盘
            _, _, good, _ = inst.req("GET", "/tftp/config")
            for bad in ({"port": 0}, {"port": 65536}, {"port": "abc"}, {"root": ""}, {"root": "../x"},
                        {"root": "a/../b"}, {"root": "a\x00b"}, {"bind_ip": "999.1.1.1"},
                        {"enable": "yes"}, {"root": 123}):
                s, _, b, _ = inst.req("POST", "/tftp/config", bad)
                assert s == 400, (bad, s, b)
            _, _, now, _ = inst.req("GET", "/tftp/config")
            for k in ("enable", "port", "root", "bind_ip", "create_board_dirs", "allow_write"):
                assert now[k] == good[k], (k, now[k], good[k])

            # create_board_dirs=false 不自动建
            s, _, b, _ = inst.req("POST", "/tftp/config", {"create_board_dirs": False})
            assert s == 200 and b["running"] is True, (s, b)
            inst.sh(f"rm -rf '{inst.share_abs}/SER_A' '{inst.share_abs}/SSH_A' '{inst.share_abs}/SER_HIDDEN'")
            s, _, fl, _ = inst.req("GET", "/tftp/files")
            assert not ({"SER_A", "SSH_A"} & {x["name"] for x in fl["entries"]}), fl["entries"]
            s, _, b, _ = inst.req("POST", "/tftp/config", {"create_board_dirs": True})
            s, _, fl, _ = inst.req("GET", "/tftp/files")
            assert {"SER_A", "SSH_A", "SER_HIDDEN"} <= {x["name"] for x in fl["entries"]}, fl["entries"]

            # 改 bind_ip 与 root
            s, _, b, _ = inst.req("POST", "/tftp/config", {"bind_ip": "127.0.0.1"})
            assert s == 200 and b["bind_ip"] == "127.0.0.1" and b["running"], (s, b)
            s, _, b, _ = inst.req("POST", "/tftp/config", {"root": "altroot"})
            assert s == 200 and b["root"].endswith("/altroot") and b["running"], (s, b)
            s, _, fl, _ = inst.req("GET", "/tftp/files")
            assert fl["root"].endswith("/altroot"), fl
            s, _, b, _ = inst.req("POST", "/tftp/config", {"root": "share", "bind_ip": ""})
            assert s == 200 and b["root"].endswith("/share") and b["bind_ip"] == "" and b["running"], (s, b)

            # 停/启幂等
            for _ in range(2):
                s, _, b, _ = inst.req("POST", "/tftp/config", {"enable": False})
                assert s == 200 and b["running"] is False and b["enable"] is False and b["error"] == "", (s, b)
                ss = inst.sh("ss -lun 2>/dev/null | grep -E ':%d\\b' || true" % TFTP_PORT)
                assert f":{TFTP_PORT}" not in ss, ss
            for _ in range(2):
                s, _, b, _ = inst.req("POST", "/tftp/config", {"enable": True, "port": TFTP_PORT})
                assert s == 200 and b["running"] is True and b["enable"] is True and b["error"] == "", (s, b)
            state["enabled"] = True

        runner.check("S8-L07", "TC-FILE-019/023：TFTP 配置/状态/监听、通道目录自动创建开关、非法 port/root/bind_ip 400 不写盘、bind_ip/root 切换、启停幂等", l07_tftp_config)

        # ---------- L08 UDP TFTP 真实 GET/PUT ----------
        def l08_tftp_udp():
            get_data = bytes(((i * 29 + 11) % 256) for i in range(1024 * 1024))
            get_md5 = hashlib.md5(get_data).hexdigest()
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=tftp_get.bin", raw=get_data)
            assert s == 200 and b["md5"] == get_md5, (s, b.get("size"))
            # 带 blksize=1468 与 tsize/timeout（忽略）
            t0 = time.time()
            got, neg, oack = tftp_get(inst.host, TFTP_PORT, "tftp_get.bin", blksize=1468,
                                      extra_opts={"tsize": str(len(get_data)), "timeout": "3"})
            assert len(got) == len(get_data) and hashlib.md5(got).hexdigest() == get_md5, (len(got), neg)
            assert neg == 1468 and oack.get("blksize") == "1468" and "tsize" not in oack and "timeout" not in oack, (neg, oack)
            assert time.time() - t0 < 15, "1MiB TFTP GET 耗时异常"
            s, _, st, _ = inst.req("GET", "/tftp/status")
            assert st["last_xfer_op"] == "rrq" and st["last_xfer_path"] == "tftp_get.bin" and st["last_xfer_bytes"] == len(get_data), st
            assert st["last_xfer_blksize"] == 1468 and st["last_xfer_ok"] is True and st["last_xfer_error"] == "" and st["last_xfer_at"], st

            # 默认 blksize 512，小文件
            small = bytes(range(256)) * 5 + b"tail"
            inst.req("POST", "/tftp/upload?path=tftp_small.bin", raw=small)
            got, neg, oack = tftp_get(inst.host, TFTP_PORT, "tftp_small.bin")
            assert got == small and neg == 512 and oack == {}, (len(got), neg, oack)

            # blksize 夹紧 8（请求 4）
            got, neg, oack = tftp_get(inst.host, TFTP_PORT, "tftp_small.bin", blksize=4)
            assert got == small and neg == 8 and oack.get("blksize") == "8", (neg, oack)

            # PUT blksize=1024
            put_data = bytes(((i * 17 + 5) % 256) for i in range(3000))
            neg, oack = tftp_put(inst.host, TFTP_PORT, "tftp_put.bin", put_data, blksize=1024,
                                 extra_opts={"tsize": "3000", "timeout": "2"})
            assert neg == 1024 and oack.get("blksize") == "1024" and "tsize" not in oack, (neg, oack)
            s, _, mb, _ = inst.req("GET", "/tftp/md5?path=tftp_put.bin")
            assert s == 200 and mb["md5"] == hashlib.md5(put_data).hexdigest() and mb["size"] == 3000, mb
            s, _, st, _ = inst.req("GET", "/tftp/status")
            assert st["last_xfer_op"] == "wrq" and st["last_xfer_path"] == "tftp_put.bin" and st["last_xfer_ok"] is True and st["last_xfer_bytes"] == 3000, st

            # 整块倍数（512*2=1024）PUT 测试 0 字节结束块
            exact = bytes(range(256)) * 4
            tftp_put(inst.host, TFTP_PORT, "tftp_exact.bin", exact)
            assert inst.req("GET", "/tftp/md5?path=tftp_exact.bin")[2]["md5"] == hashlib.md5(exact).hexdigest()

            # allow_write=false PUT 被拒绝且不写文件
            inst.req("POST", "/tftp/config", {"allow_write": False})
            try:
                tftp_put(inst.host, TFTP_PORT, "tftp_ro.bin", b"should-not-write")
                raise AssertionError("只读时 PUT 应返回 ERROR")
            except TftpErr as e:
                assert "write not allowed" in e.msg and e.code == 2, e
            assert inst.req("GET", "/tftp/md5?path=tftp_ro.bin")[0] == 404
            inst.req("POST", "/tftp/config", {"allow_write": True})

            # 超 blksize×65535 拒绝（blksize=8 → 524,280B 上限，1MiB 超限）
            try:
                tftp_get(inst.host, TFTP_PORT, "tftp_get.bin", blksize=8)
                raise AssertionError("TFTP 超限应返回 ERROR")
            except TftpErr as e:
                assert e.code == 3 and "file too large" in e.msg and "33,553,920" in e.msg, e
            s, _, st, _ = inst.req("GET", "/tftp/status")
            assert st["last_xfer_ok"] is False and "file too large" in st["last_xfer_error"], st

            # 超时/取消：WRQ 后不发 DATA，约 1s 超时并清理半成品
            ab = _tftp_run({"op": "abandon", "port": TFTP_PORT, "filename": "tftp_timeout.bin",
                            "blksize": 512, "wait": 1.6})
            assert ab["first_op"] == 6, ab
            wait_for(lambda: inst.req("GET", "/tftp/status")[2]["last_xfer_ok"] is False
                     and "timeout" in str(inst.req("GET", "/tftp/status")[2]["last_xfer_error"]), 3, "TFTP timeout 记录")
            assert inst.req("GET", "/tftp/md5?path=tftp_timeout.bin")[0] == 404, "超时 WRQ 不应留下半成品"
            assert inst.sh(f"find '{inst.share_abs}' -name '.tftp-*' | wc -l").strip() == "0"
            # 超时后下一次传输正常
            got, _, _ = tftp_get(inst.host, TFTP_PORT, "tftp_small.bin")
            assert got == small
            s, _, st, _ = inst.req("GET", "/tftp/status")
            assert st["last_xfer_ok"] is True and st["last_xfer_error"] == "", st

        runner.check("S8-L08", "TC-FILE-020：UDP TFTP 真实 GET(blksize=1468+忽略 tsize/timeout，1MiB MD5)、默认 512、夹紧 8、PUT(1024/整块零结束块/只读拒绝/超时清理)、超限 ERROR+last_xfer 字段", l08_tftp_udp)

        # ---------- L09 TCP 转发配置/校验/映射 ----------
        def l09_tcp_config_map():
            s, _, c, _ = inst.req("GET", "/tcp_forward/config")
            assert s == 200 and c["ok"] is True and "board_net" in c and "tcp_forward" in c, (s, c)
            tf = c["tcp_forward"]
            assert tf["enable"] is False and tf["port_base"] == 22000 and tf["target_port"] == 22 and tf["listen_ip"] == "0.0.0.0" and tf["rules"] == [], tf
            s, _, st, _ = inst.req("GET", "/tcp_forward/status")
            assert s == 200 and st["ok"] is True and st["enable"] is False and st["running"] is False, st
            for k in ("listen_count", "active_conns", "listen_ip", "port_base", "target_port", "board_cidr",
                      "board_host_ip", "rules", "rule_count", "enabled_rule_count", "listen_capacity",
                      "agent_policy", "error"):
                assert k in st, f"/tcp_forward/status 缺字段 {k}: {st}"
            assert st["listen_count"] == 0 and st["active_conns"] == 0 and st["listen_capacity"] == 0 and st["rules"] == [], st

            # 启用主规则
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {"enable": True, "board_cidr": "192.168.10.0/24",
                                                                  "port_base": 39400, "target_port": 22})
            assert s == 200 and st["ok"] and st["running"] and st["listen_count"] == 256, (s, st)
            assert st["rule_count"] == 1 and st["enabled_rule_count"] == 1 and st["listen_capacity"] == 256, st
            r0 = st["rules"][0]
            assert r0["cidr"] == "192.168.10.0/24" and r0["port_base"] == 39400 and r0["port_end"] == 39655, r0
            assert r0["target_port"] == 22 and r0["enable"] is True and r0["listening"] is True and len(r0["ports"]) == 256, r0

            # 只更新单个字段保留旧值；未知字段丢弃
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {"target_port": 2222, "bogus": 1, "tcp_forward": {"bogus2": 2}})
            assert s == 200 and st["target_port"] == 2222 and st["port_base"] == 39400 and st["board_cidr"] == "192.168.10.0/24" and st["enable"] is True, st
            s, _, c, _ = inst.req("GET", "/tcp_forward/config")
            assert "bogus" not in c["tcp_forward"] and "bogus2" not in c["tcp_forward"], c
            assert c["tcp_forward"]["target_port"] == 2222 and c["tcp_forward"]["port_base"] == 39400, c

            # 扁平 cidr 覆盖 board_net.cidr
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {"board_net": {"cidr": "10.9.0.0/24"}, "cidr": "10.10.0.0/24"})
            assert s == 200, (s, st)
            c = inst.req("GET", "/tcp_forward/config")[2]
            assert c["board_net"]["cidr"] == "10.10.0.0/24", c

            # 主规则 + 额外规则
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {
                "enable": True, "board_cidr": "192.168.10.0/24", "port_base": 39400, "target_port": 22, "listen_ip": "0.0.0.0",
                "rules": [{"cidr": "10.20.30.0/24", "port_base": 39660, "target_port": 2222, "unknown": "dropme"}]})
            assert s == 200 and st["rule_count"] == 2 and st["enabled_rule_count"] == 2 and st["listen_count"] == 512 and st["listen_capacity"] == 512, (s, st)
            assert st["rules"][1]["cidr"] == "10.20.30.0/24" and st["rules"][1]["port_base"] == 39660 and st["rules"][1]["target_port"] == 2222, st["rules"]
            c = inst.req("GET", "/tcp_forward/config")[2]
            assert "unknown" not in c["tcp_forward"]["rules"][0], c["tcp_forward"]["rules"]

            # map 查询
            cases = [("192.168.10.5", 39405, "192.168.10.5:22"), ("192.168.10.1", 39401, "192.168.10.1:22"),
                     ("192.168.10.254", 39654, "192.168.10.254:22"), ("10.20.30.77", 39737, "10.20.30.77:2222")]
            for ip, port, target in cases:
                for prefix in ("/tcp_forward/map", "/tcp-forward/map"):
                    s, _, b, _ = inst.req("GET", prefix + "?ip=" + ip)
                    assert s == 200 and b["ok"] and b["ip"] == ip and b["listen_port"] == port and b["target"] == target, (prefix, ip, s, b)
            for ip, want_sub in (("192.168.10.255", ""), ("192.168.11.5", ""), ("999.1.1.1", "")):
                s, _, b, _ = inst.req("GET", "/tcp_forward/map?ip=" + ip)
                assert s == 400 and b.get("error"), (ip, s, b)
            s, _, b, _ = inst.req("GET", "/tcp_forward/map")
            assert s == 400 and b.get("error") == "ip required", (s, b)

            # 校验失败保留旧配置
            good = inst.req("GET", "/tcp_forward/config")[2]
            def must_400(body):
                s, _, b, _ = inst.req("POST", "/tcp_forward/config", body)
                assert s == 400 and b.get("error"), (body, s, b)
                now = inst.req("GET", "/tcp_forward/config")[2]
                assert now["tcp_forward"]["port_base"] == good["tcp_forward"]["port_base"], (body, now)
                assert now["tcp_forward"]["target_port"] == good["tcp_forward"]["target_port"], body
                assert now["tcp_forward"]["board_cidr"] == good["tcp_forward"]["board_cidr"], body
            must_400({"enable": True, "cidr": "", "board_cidr": "", "rules": []})
            for pb in (0, 65281, 65500, "abc"):
                must_400({"port_base": pb})
            for tp in (0, 65536, -1, "abc"):
                must_400({"target_port": tp})
            for bad_cidr in ("192.168.10.0/23", "192.168.10.1/24", "999.1.1.0/24", "not-cidr"):
                must_400({"board_cidr": bad_cidr})
            must_400({"listen_ip": "not-an-ip"})
            # 合法边界（enable=false 避免真的绑定边界端口）
            for ok_body in ({"enable": False, "board_cidr": "192.168.10.0/24", "port_base": 1},
                            {"enable": False, "board_cidr": "192.168.10.0/24", "port_base": 65280},
                            {"enable": False, "board_cidr": "192.168.10.128/25", "port_base": 39400, "target_port": 1},
                            {"enable": False, "board_cidr": "192.168.10.0/24", "port_base": 39400, "target_port": 65535}):
                s, _, b, _ = inst.req("POST", "/tcp_forward/config", ok_body)
                assert s == 200 and b["running"] is False and b["listen_count"] == 0, (ok_body, s, b)
            # 规则数：主规则 + 7 = 8 允许；+8 = 9 拒绝
            seven = [{"cidr": "10.0.%d.0/24" % i, "port_base": 30000 + i * 10, "target_port": 22} for i in range(1, 8)]
            s, _, b, _ = inst.req("POST", "/tcp_forward/config", {"enable": False, "board_cidr": "192.168.10.0/24", "rules": seven})
            assert s == 200 and b["rule_count"] == 8, (s, b.get("error"))
            good = inst.req("GET", "/tcp_forward/config")[2]
            must_400({"enable": False, "board_cidr": "192.168.10.0/24", "port_base": 39400, "target_port": 22, "rules": seven + [{"cidr": "10.0.9.0/24", "port_base": 30100, "target_port": 22}]})
            # 清理到禁用默认
            s, _, b, _ = inst.req("POST", "/tcp_forward/config", {"enable": False, "cidr": "", "board_cidr": "", "port_base": 22000, "target_port": 22, "rules": []})
            assert s == 200 and b["running"] is False and b["rule_count"] == 0 and b["listen_count"] == 0, (s, b)

        runner.check("S8-L09", "TC-NET-001/002/003/006：默认值、启用 256 监听、单字段更新+白名单、扁平/嵌套优先级、双规则 512、map 命中/边界/400/别名、非法端口/网段/listen_ip/规则数 400 且旧配置保留", l09_tcp_config_map)

        # ---------- L10 TCP 转发真实中继 + 热应用 ----------
        def l10_tcp_relay():
            echo_py = (
                "import socket,sys,threading\n"
                "h=sys.argv[1];p=int(sys.argv[2]);tag=sys.argv[3].encode()\n"
                "s=socket.socket();s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)\n"
                "s.bind((h,p));s.listen(128)\n"
                "def hd(c):\n"
                "  try:\n"
                "    while True:\n"
                "      d=c.recv(65536)\n"
                "      if not d: break\n"
                "      c.sendall(tag+d)\n"
                "  except Exception: pass\n"
                "  finally:\n"
                "    try: c.close()\n"
                "    except Exception: pass\n"
                "while True:\n"
                "  c,_=s.accept(); threading.Thread(target=hd,args=(c,),daemon=True).start()\n"
            )
            inst.sh(f"cat > '{REMOTE_RUN}/echo_srv.py' <<'PYEOF'\n{echo_py}PYEOF")
            for addr, tag in (("127.0.0.5", "E5:"), ("127.0.0.6", "E6:")):
                pid = inst.sh(f"cd '{REMOTE_RUN}'; nohup python3 echo_srv.py {addr} 39300 {tag} > echo_{addr}.log 2>&1 < /dev/null & echo $!").strip()
                echo_pids.append(int(pid))
            time.sleep(0.5)
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {
                "enable": True, "board_cidr": "127.0.0.0/24", "port_base": 39700, "target_port": 39300,
                "listen_ip": "0.0.0.0", "rules": []})
            assert s == 200 and st["running"] and st["listen_count"] == 256 and st["listen_capacity"] == 256, (s, st)
            assert st["rule_count"] == 1 and st["enabled_rule_count"] == 1 and st["active_conns"] == 0, st
            assert st["rules"][0]["ports"][0] == 39700 and st["rules"][0]["ports"][255] == 39955 and len(st["rules"][0]["ports"]) == 256, st["rules"][0]
            assert st["agent_policy"] and "ProxyJump" in st["agent_policy"], st

            # 基础转发
            c5 = tcp_connect(inst.host, 39705)
            assert tcp_exchange(c5, b"hello5") == b"E5:hello5"
            assert tcp_exchange(c5, b"again5") == b"E5:again5"
            c6 = tcp_connect(inst.host, 39706)
            assert tcp_exchange(c6, b"hello6") == b"E6:hello6"
            wait_for(lambda: inst.req("GET", "/tcp_forward/status")[2]["active_conns"] >= 2, 3, "active_conns>=2")

            # 并发连接互不串流
            errs = []
            def worker(idx, port, tag):
                try:
                    c = tcp_connect(inst.host, port)
                    for k in range(5):
                        msg = f"w{idx}-k{k}".encode()
                        got = tcp_exchange(c, msg)
                        assert got == tag + msg, (idx, k, got)
                    c.close()
                except Exception as e:  # noqa: BLE001
                    errs.append((idx, repr(e)))
            ths = [threading.Thread(target=worker, args=(i, 39705 if i % 2 == 0 else 39706, b"E5:" if i % 2 == 0 else b"E6:")) for i in range(6)]
            for th in ths: th.start()
            for th in ths: th.join(15)
            assert not errs, errs
            wait_for(lambda: inst.req("GET", "/tcp_forward/status")[2]["active_conns"] <= 2, 4, "worker 连接回收")

            # N=0 / 255：监听存在但无板目标，快速关闭
            for port in (39700, 39955):
                t0 = time.time()
                c = tcp_connect(inst.host, port)
                c.settimeout(2.0)
                try:
                    c.sendall(b"x")
                    data = c.recv(16)
                except (ConnectionResetError, socket.timeout, OSError):
                    data = b""
                c.close()
                assert data == b"" and time.time() - t0 < 1.5, (port, data, time.time() - t0)

            # 无目标 N=10：800ms 内失败关闭
            t0 = time.time()
            c = tcp_connect(inst.host, 39710)
            c.settimeout(2.5)
            try:
                c.sendall(b"x")
                data = c.recv(16)
            except (ConnectionResetError, socket.timeout, OSError):
                data = b""
            c.close()
            elapsed = time.time() - t0
            assert data == b"" and elapsed < 2.0, (data, elapsed)

            # 热应用：重建监听，既有长连接 A 保持
            c5.close(); c6.close()
            wait_for(lambda: inst.req("GET", "/tcp_forward/status")[2]["active_conns"] == 0, 4, "active_conns 归零")
            a = tcp_connect(inst.host, 39705)
            assert tcp_exchange(a, b"A0") == b"E5:A0"
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {"port_base": 39800})
            assert s == 200 and st["port_base"] == 39800 and st["listen_count"] == 256 and st["running"] is True, (s, st)
            # 旧端口拒绝新连接
            old_rejected = False
            try:
                c = tcp_connect(inst.host, 39705, timeout=1.5)
                c.close()
            except OSError:
                old_rejected = True
            assert old_rejected, "热应用后旧端口 39705 应拒绝新连接"
            bconn = tcp_connect(inst.host, 39806)
            assert tcp_exchange(bconn, b"B0") == b"E6:B0"
            # 长连接 A 继续收发
            assert tcp_exchange(a, b"A1") == b"E5:A1"
            assert inst.req("GET", "/tcp_forward/status")[2]["active_conns"] >= 2
            bconn.close()
            # 关闭服务后监听全停，但 A 仍可收发
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {"enable": False})
            assert s == 200 and st["running"] is False and st["listen_count"] == 0 and st["enable"] is False, (s, st)
            assert st["active_conns"] >= 1, st
            assert tcp_exchange(a, b"A2") == b"E5:A2"
            try:
                c = tcp_connect(inst.host, 39806, timeout=1.5)
                c.close()
                raise AssertionError("禁用后 39806 应拒绝新连接")
            except OSError:
                pass
            a.close()
            wait_for(lambda: inst.req("GET", "/tcp_forward/status")[2]["active_conns"] == 0, 4, "A 关闭后 active 归零")

            # 恢复默认禁用
            s, _, st, _ = inst.req("POST", "/tcp_forward/config", {"enable": False, "cidr": "", "board_cidr": "",
                                                                   "port_base": 22000, "target_port": 22, "rules": []})
            assert s == 200 and st["running"] is False and st["listen_count"] == 0 and st["rule_count"] == 0, (s, st)
            # 其他服务不受影响
            assert inst.req("GET", "/health")[0] == 200 and inst.req("GET", "/tftp/status")[0] == 200

        runner.check("S8-L10", "TC-NET-004/005：回环回显双目标转发、并发不串流、active_conns、N=0/255 快速关闭、无目标 <800ms 级失败关闭、热改端口旧连接保持、禁用停监听仍保长连接", l10_tcp_relay)

        # ---------- L11 NFS 配置/状态/失败隔离 ----------
        def l11_nfs():
            s, _, st, _ = inst.req("GET", "/nfs/status")
            assert s == 200 and st["ok"] is True and st["enable"] is False and st["running"] is False, st
            for k in ("export", "root", "alias", "clients", "uid", "gid", "error", "note", "restarts"):
                assert k in st, f"/nfs/status 缺字段 {k}: {st}"
            assert st["alias"] == "/share" and st["error"] == "" and st["clients"] == [], st
            s, _, c, _ = inst.req("GET", "/nfs/config")
            assert s == 200 and c["ok"] is True and c["enable"] is False and c["root"] == "share" and c["export_alias"] == "/share", (s, c)
            good = inst.req("GET", "/nfs/config")[2]
            for bad in ({"export_alias": "share"}, {"export_alias": "/my share"}, {"export_alias": "/../x"},
                        {"uid": -1}, {"gid": -1}, {"uid": "abc"}):
                s, _, b, _ = inst.req("POST", "/nfs/config", bad)
                assert s == 400, (bad, s, b)
            now = inst.req("GET", "/nfs/config")[2]
            assert now["export_alias"] == good["export_alias"] and now["uid"] == good["uid"], now
            s, _, st, _ = inst.req("POST", "/nfs/config", {"enable": False, "root": "share", "export_alias": "/share-test", "uid": 1000, "gid": 1000})
            assert s == 200 and st["enable"] is False and st["running"] is False and st["alias"] == "/share-test" and st["uid"] == 1000 and st["gid"] == 1000, (s, st)
            assert st["export"].endswith(":/share-test"), st
            # 启用真实内嵌 eadk-nfsd：进程运行 + 原始 NFSv3/MOUNTv3 RPC 读写导出
            inst.sh(f"mkdir -p '{inst.share_abs}' && printf 'nfs-hello-1' > '{inst.share_abs}/nfs-hello.txt'")
            s, _, st, _ = inst.req("POST", "/nfs/config", {"enable": True})
            assert s == 200 and st["enable"] is True and st["running"] is True and st["error"] == "", (s, st)
            wait_for(lambda: "39649" in inst.sh("ss -lnt 2>/dev/null | grep ':39649' || true"), timeout=5, what="NFS 39649 listener")
            rpc_script = r'''
import sys
sys.path.insert(0, "__RUN__")
from nfs_rpc import NFSRPC
c = NFSRPC("127.0.0.1", 39649)
assert c.getport(100003, 3, 6) == 39649
assert c.getport(100005, 3, 6) == 39649
bad = False
try:
    c.mount("/wrong-alias")
except AssertionError:
    bad = True
assert bad, "wrong alias should be rejected"
root = c.mount("/share-test")
st, hfh, attr = c.lookup(root, "nfs-hello.txt")
assert st == 0 and attr["size"] == 11 and attr["uid"] == 1000 and attr["gid"] == 1000, (st, attr)
assert c.read(hfh) == b"nfs-hello-1"
st, nfh = c.create(root, "nfs-new.txt", 0o644)
assert st == 0, st
assert c.write(nfh, 0, b"written-over-nfs")[1] == 16
assert c.read(nfh) == b"written-over-nfs"
assert c.commit(nfh) == 0
st, dfh = c.mkdir(root, "nfs-dir", 0o755)
assert st == 0, st
assert c.rename(root, "nfs-new.txt", dfh, "moved.txt") == 0
assert c.lookup(dfh, "moved.txt")[0] == 0
names, eof = c.readdir(root)
assert eof and {"nfs-hello.txt", "nfs-dir"} <= set(names) and "nfs-new.txt" not in names, names
assert c.remove(dfh, "moved.txt") == 0
assert c.remove(root, "nfs-dir", rmdir=True) == 0
assert c.lookup(root, "nfs-new.txt")[0] != 0
assert c.lookup(root, "../secret-share-canary.txt")[0] != 0
print("LINUX_NFS_RPC_OK")
'''.replace("__RUN__", REMOTE_RUN)
            out = inst.sh("python3 - <<'PY'\n" + rpc_script + "\nPY")
            assert "LINUX_NFS_RPC_OK" in out, out
            assert inst.sh(f"cat '{inst.share_abs}/nfs-hello.txt'").strip() == "nfs-hello-1"
            assert "nfs-new.txt" not in inst.sh(f"ls '{inst.share_abs}'")
            # root 不存在
            s, _, st, _ = inst.req("POST", "/nfs/config", {"root": "no-such-nfs-root-xyz"})
            assert s == 200 and st["running"] is False and "root directory not found" in st["error"], (s, st)
            # 启停幂等
            for _ in range(2):
                s, _, st, _ = inst.req("POST", "/nfs/config", {"enable": False, "root": "share", "export_alias": "/share", "uid": 0, "gid": 0})
                assert s == 200 and st["enable"] is False and st["running"] is False and st["error"] == "", (s, st)
            time.sleep(0.3)
            assert "39649" not in inst.sh("ss -lnt 2>/dev/null | grep ':39649' || true"), "NFS 停止后端口未释放"
            # 其他服务正常
            assert inst.req("GET", "/health")[0] == 200 and inst.req("GET", "/tftp/status")[0] == 200
            assert inst.req("GET", "/agent/scan")[0] == 200

        runner.check("S8-L11", "TC-NET-007：NFS 默认字段、非法 alias/uid/gid 400 不写盘、合法保存、真实 eadk-nfsd 启停+原始 NFSv3 RPC 读写/创建/重命名/删除与越界拒绝、根不存在 error、启停幂等与端口释放", l11_nfs)

        # ---------- L12 发现与 /agent/scan ----------
        def l12_discovery_scan():
            s, _, sc, _ = inst.req("GET", "/agent/scan")
            assert s == 200 and sc["ok"] is True, (s, sc)
            ch = {c["name"]: c for c in sc["channels"]}
            assert {"SER_A", "SER_HIDDEN", "SSH_A"} <= set(ch), ch.keys()
            assert ch["SER_A"]["discoverable"] is True and ch["SER_HIDDEN"]["discoverable"] is False and ch["SSH_A"]["discoverable"] is False, ch
            assert ch["SER_A"]["capabilities"]["serial"] is True and ch["SSH_A"]["capabilities"]["ssh_link"] is True, ch
            assert any(b["id"] == "btn_reset" and b["label"] == "Reset" for b in ch["SER_A"]["buttons"]), ch["SER_A"]["buttons"]
            assert ch["SER_A"]["login_credentials"] and ch["SER_A"]["login_credentials"][0]["username"] == "root", ch["SER_A"]["login_credentials"]
            assert len(sc["login_candidates"]) == 2 and {x["username"] for x in sc["login_candidates"]} == {"root", "admin"}, sc["login_candidates"]
            cand_names = {x["name"] for x in sc["candidates"]}
            assert "SER_A" in cand_names and "SER_HIDDEN" not in cand_names and "SSH_A" not in cand_names, sc["candidates"]
            assert sc["host_ip"] and sc["local_ips"], sc

            def udp_discover(port, payload, timeout=2.0):
                u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
                u.settimeout(timeout)
                try:
                    u.sendto(payload, (inst.host, port))
                    data, _ = u.recvfrom(65535)
                    return json.loads(data.decode("utf-8").strip())
                finally:
                    u.close()
            for port, proto in ((DISCOVERY_PORT, "EADK1"), (DISCOVERY_SSHBM_PORT, "SSHBM1")):
                d = udp_discover(port, proto.encode())
                assert d["proto"] == proto and d["http_port"] == HTTP_PORT, (port, d)
                assert d["alias"] == sc["alias"] and d["host_ip"] == sc["host_ip"], d
                bnames = {b["name"] for b in d["boards"]}
                assert "SER_A" in bnames and "SER_HIDDEN" not in bnames and "SSH_A" not in bnames, (port, bnames)
                assert d["inbound_ssh_shared"] is True and d["version"], d

            # 关闭 discovery：停止监听、其余服务不受影响
            full = inst.req("GET", "/config/full")[2]
            full["discovery"]["enable"] = False
            s, _, res, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, res)
            wait_for(lambda: inst.req("GET", "/agent/scan")[2]["discovery"]["running"] is False, 3, "discovery 关闭")
            sc2 = inst.req("GET", "/agent/scan")[2]
            assert sc2["discovery"]["listen_count"] == 0, sc2["discovery"]
            closed_ok = True
            for port in (DISCOVERY_PORT, DISCOVERY_SSHBM_PORT):
                try:
                    udp_discover(port, b"EADK1", timeout=0.6)
                    closed_ok = False
                except (socket.timeout, ConnectionRefusedError, OSError):
                    pass
            assert closed_ok, "discovery 关闭后仍响应 UDP"
            assert inst.req("GET", "/tftp/status")[2]["running"] is True

            # 非法 discovery 端口 400 不写盘
            full["discovery"]["port"] = 0
            s, _, b, _ = inst.req("POST", "/config/full", full)
            assert s == 400, (s, b)
            full["discovery"]["port"] = 18071
            full["discovery"]["enable"] = True
            s, _, res, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, res)
            wait_for(lambda: inst.req("GET", "/agent/scan")[2]["discovery"]["running"] is True, 3, "discovery 重新启用")
            d = udp_discover(DISCOVERY_PORT, b"EADK1")
            assert d["proto"] == "EADK1", d

        runner.check("S8-L12", "TC-NET-009：/agent/scan 本机 IP/通道按钮/登录候选/能力摘要/discoverable 过滤；UDP 39071(EADK1) 与 39472(SSHBM1) 应答只含可发现通道；关闭停监听不拖累 TFTP；非法端口 400；重新启用恢复", l12_discovery_scan)

        # ---------- L13 并发 multipart + 热改根不中断 ----------
        def l13_concurrency_hotroot():
            data_a = b"A" * (256 * 1024)
            data_b = b"B" * (256 * 1024)
            out = [None, None]
            def up(idx, payload, name):
                body, ct = multipart_body([("dir", None, b"conc"), ("file", name, payload)])
                out[idx] = inst.req("POST", "/share/upload", raw=body, headers={"Content-Type": ct})
            t1 = threading.Thread(target=up, args=(0, data_a, "same.bin"))
            t2 = threading.Thread(target=up, args=(1, data_b, "same.bin"))
            t1.start(); t2.start(); t1.join(20); t2.join(20)
            assert all(o and o[0] == 200 for o in out), out
            s, _, _, raw = inst.req("GET", "/share/conc/same.bin")
            assert s == 200 and raw in (data_a, data_b), (s, len(raw))
            assert inst.sh(f"find '{inst.share_abs}' -name '.upload-*' | wc -l").strip() == "0"

            # 热改共享根：TFTP 仍监听，新根可写，切回后旧文件仍在
            s, _, st, _ = inst.req("POST", "/tftp/config", {"root": "hotroot"})
            assert s == 200 and st["running"] is True and st["root"].endswith("/hotroot"), (s, st)
            s, _, b, _ = inst.req("POST", "/tftp/upload?path=in_hot.txt", raw=b"hot-data")
            assert s == 200, (s, b)
            got, _, _ = tftp_get(inst.host, TFTP_PORT, "in_hot.txt")
            assert got == b"hot-data"
            s, _, st, _ = inst.req("POST", "/tftp/config", {"root": "share"})
            assert s == 200 and st["running"] is True, (s, st)
            assert inst.req("GET", "/share/up/one.bin")[0] == 200
            assert inst.req("GET", "/tftp/md5?path=in_hot.txt")[0] == 404
            # 并发期间服务健康
            assert inst.req("GET", "/health")[0] == 200

        runner.check("S8-L13", "TC-FILE-022/025：并发 multipart 同名覆盖无 500/无临时残留、最终文件为两者之一；TFTP 热改共享根不中断当前服务且切回旧根可读", l13_concurrency_hotroot)

        # ---------- L14 文件接口鉴权边界 ----------
        def l14_auth():
            full = inst.req("GET", "/config/full")[2]
            full["web"]["require_token"] = True
            full["web"]["token"] = "s8-token-123456"
            s, _, res, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, res)
            try:
                # 页面静态资源可加载；业务接口 401
                for p in ("/tftp", "/share", "/nfs", "/tcp-forward"):
                    s, h, _, _ = inst.req("GET", p)
                    assert s == 200 and "text/html" in h.get("Content-Type", ""), (p, s)
                for method, p, body in (("GET", "/tftp/status", None), ("GET", "/tftp/files", None),
                                        ("GET", "/tftp/download?path=big.bin", None), ("GET", "/share/up/one.bin", None),
                                        ("POST", "/tftp/upload?path=noauth.bin", b"pwn"),
                                        ("GET", "/agent/scan", None), ("GET", "/tcp_forward/status", None)):
                    raw = body if body is not None else None
                    s, _, b, _ = inst.req(method, p, raw=raw)
                    assert s == 401 and b.get("error") == "unauthorized", (method, p, s, b)
                assert inst.req("GET", "/tftp/md5?path=noauth.bin")[0] == 401
                # 错误 token 401
                s, _, b, _ = inst.req("GET", "/tftp/status", headers={"Authorization": "Bearer wrong-token"})
                assert s == 401, (s, b)
                # Bearer 正确通过
                hdr = {"Authorization": "Bearer s8-token-123456"}
                s, _, b, _ = inst.req("GET", "/tftp/status", headers=hdr)
                assert s == 200 and b["ok"] is True, (s, b)
                s, _, _, raw = inst.req("GET", "/share/up/one.bin", headers=hdr)
                assert s == 200 and len(raw) > 0, s
                # query token 通过
                s, _, b, _ = inst.req("GET", "/tcp_forward/status?token=s8-token-123456")
                assert s == 200 and b["ok"] is True, (s, b)
                # 无 token 上传/上传 multipart 未写文件
                body, ct = multipart_body([("file", "auth.bin", b"pwn")])
                s, _, b, _ = inst.req("POST", "/share/upload", raw=body, headers={"Content-Type": ct})
                assert s == 401, (s, b)
                assert inst.req("GET", "/tftp/md5?path=noauth.bin", headers=hdr)[0] == 404
                assert inst.req("GET", "/tftp/md5?path=auth.bin", headers=hdr)[0] == 404
                # 正确 token multipart 上传成功
                s, _, b, _ = inst.req("POST", "/share/upload", raw=body, headers={"Content-Type": ct, **hdr})
                assert s == 200 and b["count"] == 1, (s, b)
            finally:
                full["web"]["require_token"] = False
                full["web"]["token"] = ""
                s, _, res, _ = inst.req("POST", "/config/full", full, headers=hdr)
                assert s == 200, (s, res)
            assert inst.req("GET", "/tftp/status")[0] == 200

        runner.check("S8-L14", "TC-FILE-024：require_token=true 时业务接口无/错 Token 401 且不写文件；页面静态可加载；Bearer 与 query token 通过；上传鉴权失败无落盘", l14_auth)

        # ---------- 收尾核对 ----------
        def l15_final_integrity():
            assert inst.sh(f"cat '{inst.wd}/secret-share-canary.txt'") == CANARY
            assert inst.sh(f"find '{inst.share_abs}' -name '*.tmp' -o -name '.upload-*' -o -name '.tftp-*' | wc -l").strip() == "0"
            # 配置文件中没有临时/未知脏数据
            raw = inst.sh(f"cat '{inst.wd}/config.json'")
            cfg = json.loads(raw)
            assert "bogus" not in json.dumps(cfg), "配置不应保存未知键"
            assert cfg["tcp_forward"]["enable"] is False and cfg["nfs"]["enable"] is False, cfg
            assert cfg["tftp"]["enable"] is True and cfg["tftp"]["port"] == TFTP_PORT, cfg
            assert cfg["tftp"]["root"] == "share" and cfg["tftp"]["allow_write"] is True, cfg
            assert cfg["discovery"]["enable"] is True and cfg["discovery"]["port"] == 18071, cfg
            assert cfg["web"]["require_token"] is False, cfg
            assert inst.req("GET", "/health")[2]["ok"] is True

        runner.check("S8-L15", "收尾完整性：canary 未变、共享根无临时文件、config.json 无未知脏键、默认服务状态正确、/health 正常", l15_final_integrity)

    finally:
        for pid in echo_pids:
            try:
                r.run(f"kill -TERM {pid} 2>/dev/null; true")
            except Exception:  # noqa: BLE001
                pass
        try:
            inst.stop()
        except Exception:  # noqa: BLE001
            pass
        try:
            r.close()
        except Exception:  # noqa: BLE001
            pass
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())

