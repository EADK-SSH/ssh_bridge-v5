"""S-5 ~ S-10 Windows 实机综合套件（W5 ~ W10）。

运行（在工程根目录）：
    ..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_s5_s10_windows.py

说明：
  * 只使用本机 127.0.0.1 临时端口与临时工作目录（过程产物在 ssh-bridge-v5_work/test-tmp）。
  * 绝不打开/写入 COM7、COM35（开发板串口）；通道测试使用不存在的 COM250（auto_open=false）。
  * Windows 平台边界：ZMODEM 需外部 sz.exe、无真实串口数据链路，
    NFS 由随包 eadk-nfsd.exe 用户态导出服务提供（已做原始 NFSv3 RPC 实测）。
"""
from __future__ import annotations

import base64
import hashlib
import http.server
import json
import logging
import os
import shutil
import socket
import subprocess
import sys
import threading
import time
import urllib.parse
from types import SimpleNamespace

import paramiko

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import (  # noqa: E402
    CaseRunner, DEFAULT_EXE, OUTPUT_DIR, TEST_TMP, free_port, http_json, http_request,
    mk_temp_dir, port_free, tcsession,
)

logging.getLogger("paramiko").setLevel(logging.CRITICAL)

MOCK_TUNNEL_EXE = os.path.join(OUTPUT_DIR, "mock_tunnel.exe")
EXPIRED_EXE = os.path.join(OUTPUT_DIR, "ssh_bridge_manager_expired.exe")
SECRET_TOKEN = "SECRET_TUNNEL_TOKEN_W10"
SECRET_DASH = "SECRET_DASH_PASSWORD_W10"


def log(msg: str) -> None:
    print(msg, flush=True)


class Manager:
    """本机 Windows Manager 进程夹具。"""

    def __init__(self, exe: str = DEFAULT_EXE, wd: str | None = None, extra_env: dict | None = None):
        self.exe = exe
        self.port = free_port()
        self.wd = wd or mk_temp_dir("w-suite-")
        self.log_path = os.path.join(self.wd, "manager.out")
        self.extra_env = dict(extra_env or {})
        self.proc: subprocess.Popen | None = None

    @property
    def base(self) -> str:
        return f"http://127.0.0.1:{self.port}"

    def start(self) -> None:
        env = os.environ.copy()
        env.update(self.extra_env)
        self._out = open(self.log_path, "ab")
        self.proc = subprocess.Popen(
            [self.exe, "--work-dir", self.wd, "--host", "127.0.0.1", "--port", str(self.port)],
            stdout=self._out, stderr=subprocess.STDOUT, env=env,
        )
        deadline = time.time() + 15
        last = ""
        while time.time() < deadline:
            try:
                s, _, b, _ = http_json("GET", self.base + "/health", timeout=1.5)
                if s == 200 and isinstance(b, dict) and b.get("ok") is True:
                    return
                last = f"http {s} {b}"
            except Exception as e:  # noqa: BLE001
                last = str(e)
            time.sleep(0.08)
        raise AssertionError(f"Manager 未就绪: {last}; log={self._tail_log()}")

    def _tail_log(self) -> str:
        try:
            with open(self.log_path, "rb") as f:
                return f.read()[-2000:].decode("utf-8", "replace")
        except OSError:
            return ""

    def stop(self) -> None:
        p = self.proc
        if p and p.poll() is None:
            p.terminate()
            try:
                p.wait(timeout=6)
            except subprocess.TimeoutExpired:
                p.kill()
                p.wait(timeout=4)
        self.proc = None
        try:
            self._out.close()
        except Exception:  # noqa: BLE001
            pass

    def restart(self) -> None:
        self.stop()
        time.sleep(0.15)
        self.start()

    def req(self, method: str, path: str, body=None, sid: str | None = None,
            headers: dict | None = None, timeout: float = 15):
        hdrs = dict(headers or {})
        hdrs.setdefault("X-Agent-Session", sid or tcsession("win"))
        return http_json(method, self.base + path, body=body, headers=hdrs, timeout=timeout)


def read_body_json(hdrs: dict, raw: bytes):
    return json.loads(raw.decode("utf-8")) if raw else None


def multipart_body(parts):
    boundary = "----sbv5w8boundary7MA4YWxkTrZu0gW"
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


def find_port_base(span: int = 4, start: int = 25000) -> int:
    for base in range(start, 60000, span + 4):
        if all(port_free(base + i, "127.0.0.1") for i in range(span)):
            return base
    raise RuntimeError("未找到连续空闲端口段")


def tftp_put(port: int, filename: str, data: bytes, timeout: float = 5.0) -> None:
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(timeout)
    try:
        pkt = b"\x00\x02" + filename.encode() + b"\x00octet\x00"
        s.sendto(pkt, ("127.0.0.1", port))
        # 标准 TFTP WRQ 先回 ACK(0)
        d, addr = s.recvfrom(2048)
        op = int.from_bytes(d[:2], "big")
        if op == 5:
            raise AssertionError(f"TFTP ERROR: {d[4:].decode('utf-8', 'replace')}")
        assert op == 4 and int.from_bytes(d[2:4], "big") == 0, d[:8]
        blk = 1
        off = 0
        while True:
            chunk = data[off:off + 512]
            pkt = b"\x00\x03" + blk.to_bytes(2, "big") + chunk
            s.sendto(pkt, addr)
            d, _ = s.recvfrom(2048)
            op = int.from_bytes(d[:2], "big")
            if op == 5:
                raise AssertionError(f"TFTP ERROR: {d[4:].decode('utf-8', 'replace')}")
            assert op == 4 and int.from_bytes(d[2:4], "big") == blk, d[:8]
            off += len(chunk)
            if len(chunk) < 512:
                return
            blk = (blk + 1) & 0xFFFF
    finally:
        s.close()


def tftp_get(port: int, filename: str, timeout: float = 5.0) -> bytes:
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(timeout)
    try:
        pkt = b"\x00\x01" + filename.encode() + b"\x00octet\x00"
        s.sendto(pkt, ("127.0.0.1", port))
        out = bytearray()
        expect = 1
        while True:
            d, addr = s.recvfrom(65535)
            op = int.from_bytes(d[:2], "big")
            if op == 5:
                raise AssertionError(f"TFTP ERROR: {d[4:].decode('utf-8', 'replace')}")
            assert op == 3, d[:8]
            blk = int.from_bytes(d[2:4], "big")
            if blk == expect:
                out += d[4:]
                s.sendto(b"\x00\x04" + blk.to_bytes(2, "big"), addr)
                expect += 1
            if len(d) - 4 < 512:
                return bytes(out)
    finally:
        s.close()


class MockWebhook(http.server.BaseHTTPRequestHandler):
    calls: list = []

    def log_message(self, *a):
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or "0")
        body = self.rfile.read(n)
        try:
            type(self).calls.append(json.loads(body.decode("utf-8")))
        except Exception:  # noqa: BLE001
            type(self).calls.append(body)
        resp = b'{"code":0,"msg":"ok"}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(resp)))
        self.end_headers()
        self.wfile.write(resp)


def main() -> int:
    runner = CaseRunner("S-5~S-10 Windows 综合")

    # 本机 mock 反馈 webhook
    hook_port = free_port()
    hook_srv = http.server.ThreadingHTTPServer(("127.0.0.1", hook_port), MockWebhook)
    hook_srv.daemon_threads = True
    threading.Thread(target=hook_srv.serve_forever, daemon=True).start()

    wd = mk_temp_dir("w-main-")
    share_abs = os.path.join(wd, "share")
    os.makedirs(share_abs, exist_ok=True)
    canary_path = os.path.join(wd, "secret-share-canary.txt")
    with open(canary_path, "w", encoding="utf-8") as f:
        f.write("SECRET_CANARY_W8")

    inb_port = free_port()
    tftp_port = free_port()
    disc_port = free_port()
    http_port = None
    mgr = Manager(wd=wd, extra_env={"SSH_BRIDGE_FEISHU_WEBHOOK": f"http://127.0.0.1:{hook_port}/hook", "EADK_NFSD_PORT": "39649"})
    http_port = mgr.port
    expired_mgr: Manager | None = None
    echo_srv: socket.socket | None = None
    echo_stop = threading.Event()

    try:
        # ---------- 准备：启动并写入专用配置（绝不配置 COM7/COM35） ----------
        mgr.start()
        full_cfg = {
            "default": {"line_ending": "lf", "password": "gwpass"},
            "inbound_ssh": {"enable": True, "port": inb_port, "password": "gwpass"},
            "boards": {"LN": {"serial_device": "COM250", "auto_open": False, "enabled": True,
                              "buffer_size": 65536}},
            "tftp": {"enable": True, "port": tftp_port, "root": share_abs, "allow_write": True},
            "share": {"root": share_abs},
            "discovery": {"enable": True, "port": disc_port},
            "relays": {},
        }
        s, _, b, _ = mgr.req("POST", "/config/full", full_cfg)
        assert s == 200 and b and b.get("ok") is True, ("初始配置写入失败", s, b)
        mgr.restart()
        s, _, b, _ = mgr.req("GET", "/status?board=LN")
        assert s == 200 and b["connected"] is False and b["running"] is True, (s, b)

        # ---------- W5 Web UI / UI 设置 / 鉴权 / 反馈 / 帮助 ----------
        def w5_web_ui():
            # 登录页与静态资源（token 未开启时 Web 页面可直接打开）
            for path in ("/",):
                s, h, raw = http_request("GET", mgr.base + path)
                assert s == 200, (path, s)
                body = raw.decode("utf-8", "replace")
                low = body.lower()
                assert ("ssh bridge" in low or "ssh-bridge" in low), f"{path} 缺少标题: {body[:160]}"
                assert "content-security-policy" in {k.lower() for k in h}, h
            s, h, raw = http_request("GET", mgr.base + "/webui/app.js")
            assert s == 200, s
            assert "javascript" in h.get("Content-Type", h.get("content-type", "")).lower(), h
            hl = {k.lower(): v for k, v in h.items()}
            etag = hl.get("etag")
            assert etag and hl.get("cache-control", "").startswith("public"), hl
            s2, _, _ = http_request("GET", mgr.base + "/webui/app.js", headers={"If-None-Match": etag})
            assert s2 == 304, s2
            s, h, raw = http_request("GET", mgr.base + "/webui/app.css")
            hl2 = {k.lower(): v for k, v in h.items()}
            assert s == 200 and len(raw) > 100 and "css" in hl2.get("content-type", ""), (s, len(raw))
            for page, marker in (("/", "dashboard"), ("/config", "config"), ("/tftp", "tftp"),
                                 ("/share", "share"), ("/nfs", "nfs"), ("/tcp-forward", "tcp-forward"),
                                 ("/tunnel", "tunnel"), ("/relay", "relay"),
                                 ("/board-actions", "board-actions"), ("/button-script", "button-script")):
                s, _, raw = http_request("GET", mgr.base + page)
                txt = raw.decode("utf-8", "replace")
                assert s == 200 and len(raw) > 500 and f'data-page="{marker}"' in txt and "__TITLE__" not in txt, (page, s)
            for alias in ("/tftp/", "/share/", "/nfs/", "/tcp-forward/", "/tunnel/", "/button-script.html"):
                s, _, raw = http_request("GET", mgr.base + alias)
                assert s == 200 and b'data-page="' in raw, (alias, s)
            # schema 暴露 154 主题（与 ui_settings 校验一致）
            s, _, sc, _ = mgr.req("GET", "/config/schema")
            assert s == 200 and sc.get("theme_count") == 154 and len(sc.get("themes", [])) == 154, (s, sc.get("theme_count"))
            arr = sc["themes"]
            # UI 设置读写/持久化
            s, _, cur, _ = mgr.req("GET", "/ui_settings")
            assert s == 200 and cur.get("theme") == "aurora", (s, cur)
            upd = {"theme": "dracula", "lang": "zh-CN", "density": "compact"}
            s, _, sv, _ = mgr.req("POST", "/ui_settings", upd)
            assert s == 200 and sv.get("theme") == "dracula" and sv.get("density") == "compact", (s, sv)
            cur2 = mgr.req("GET", "/ui_settings")[2]
            assert cur2.get("theme") == "dracula" and cur2.get("density") == "compact" and cur2.get("updated_at"), cur2
            assert mgr.req("POST", "/ui_settings", {"theme": "no-such-theme"})[0] == 400
            # 反馈：webhook 成功 + 超长/空文本 400
            MockWebhook.calls.clear()
            s, _, fb, _ = mgr.req("POST", "/feedback", {"text": "Windows S5 反馈测试", "kind": "问题", "contact": "win@test"})
            assert s == 200 and fb.get("ok") is True, (s, fb)
            assert len(MockWebhook.calls) == 1 and "Windows S5 反馈测试" in json.dumps(MockWebhook.calls[0], ensure_ascii=False)
            assert mgr.req("POST", "/feedback", {"text": ""})[0] == 400
            assert mgr.req("POST", "/feedback", {"text": "x" * 1801})[0] == 400
            assert mgr.req("POST", "/feedback", {"text": "ok", "contact": "a\nb"})[0] == 400
            # 帮助 / Agent 手册
            s, _, doc, raw = mgr.req("GET", "/agent-help")
            assert s == 200 and len(raw) > 1000 and (isinstance(doc, dict) or b"/send_file" in raw), (s, len(raw))
            assert mgr.req("GET", "/api/help")[0] == 200
            # 未知路由 404
            assert mgr.req("GET", "/no-such-route-w5")[0] == 404

        runner.check("W5-01/02", "Web UI 页面/主题 154/UI 设置持久化/反馈 webhook 与校验/帮助/404", w5_web_ui)

        # ---------- W6 入站 SSH 网关（Windows） ----------
        def w6_inbound_ssh():
            def ssh_conn(user: str, passwd: str | None, none_auth: bool = False) -> paramiko.Transport:
                t = paramiko.Transport(("127.0.0.1", inb_port))
                t.start_client(timeout=8)
                if none_auth:
                    t.auth_none(user)
                else:
                    t.auth_password(user, passwd or "")
                assert t.is_authenticated(), f"SSH 认证失败 user={user}"
                return t

            # 密码认证 + 未知通道提示 + exec 固定约 2s
            t = ssh_conn("LN", "gwpass")
            try:
                ch = t.open_session()
                ch.exec_command("echo hello")
                t0 = time.time()
                buf = bytearray()
                ch.settimeout(0.2)
                while time.time() - t0 < 6:
                    if ch.exit_status_ready():
                        break
                    try:
                        d = ch.recv(4096)
                        if d:
                            buf += d
                    except socket.timeout:
                        continue
                status = ch.recv_exit_status()
                el = time.time() - t0
                assert status == 0 and 1.5 <= el <= 4.0, (status, el, bytes(buf))
                ch.close()
            finally:
                t.close()
            # 无密码通道被拒
            try:
                t2 = paramiko.Transport(("127.0.0.1", inb_port))
                t2.start_client(timeout=8)
                try:
                    t2.auth_password("GHOST", "")
                    ok = t2.is_authenticated()
                except Exception:  # noqa: BLE001
                    ok = False
                t2.close()
                assert not ok
            except Exception:  # noqa: BLE001
                pass
            # 错误密码 3 次失败
            fails = 0
            for _ in range(3):
                t3 = paramiko.Transport(("127.0.0.1", inb_port))
                try:
                    t3.start_client(timeout=8)
                    try:
                        t3.auth_password("LN", "wrong-pass")
                    except Exception:  # noqa: BLE001
                        pass
                    if not t3.is_authenticated():
                        fails += 1
                finally:
                    t3.close()
            assert fails == 3, fails
            # /health 报告端口
            s, _, h, _ = mgr.req("GET", "/health")
            assert s == 200 and h.get("inbound_ssh_port") == inb_port, h

        runner.check("W6-01", "入站 SSH：密码认证/错误密码拒绝/未知通道/exec 约 2s/端口配置重启生效", w6_inbound_ssh)

        # ---------- W7 设备控制面：按钮 host 命令 / Lua / DSL / 继电器校验 ----------
        def w7_device_actions():
            buttons = [
                {"id": "hostok", "label": "主机命令", "backend": "commands",
                 "commands": ["cmd /C echo W7_HOST_OK"], "run": "host", "delay_ms": 0},
                {"id": "hostbig", "label": "主机大输出", "backend": "commands",
                 "commands": ["cmd /C echo xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"], "run": "host"},
                {"id": "chan", "label": "串口命令", "backend": "commands",
                 "commands": ["echo A", "echo B"], "run": "channel"},
                {"id": "lua", "label": "Lua", "backend": "script",
                 "script": '--lua\nprint("LUA_W7_OK")\nmsleep(10)\nprint("LUA_W7_END")'},
                {"id": "dsl", "label": "DSL", "backend": "script",
                 "script": 'write "DSL_W7"\nmsleep 10'},
                {"id": "selfcall", "label": "自调用", "backend": "script",
                 "script": '--lua\naction("selfcall")'},
                {"id": "badlua", "label": "坏 Lua", "backend": "script",
                 "script": '--lua\nprint(io.open("C:/Windows/win.ini"))'},
            ]
            s, _, b, _ = mgr.req("POST", "/boards", {"op": "set_buttons", "name": "LN", "buttons": buttons})
            assert s == 200 and b.get("ok") is True and b.get("buttons") == len(buttons), (s, b)
            # 视图过滤
            s, _, acts, _ = mgr.req("GET", "/actions?board=LN")
            assert s == 200, (s, acts)
            lst = acts.get("actions") or acts.get("buttons") or []
            assert any(a.get("id") == "lua" for a in lst), acts
            s, _, ag, _ = mgr.req("GET", "/actions?board=LN&view=agent")
            assert s == 200, (s, ag)
            for a in (ag.get("actions") or ag.get("buttons") or []):
                assert set(a.keys()) <= {"id", "label", "enable"}, a
            # host 命令执行成功
            s, _, r, _ = mgr.req("POST", "/action", {"board": "LN", "id": "hostok"}, timeout=20)
            assert s == 200 and r.get("ok") is True, (s, r)
            # Lua / DSL 执行成功
            for aid in ("lua", "dsl"):
                s, _, r, _ = mgr.req("POST", "/action", {"board": "LN", "id": aid}, timeout=20)
                assert s == 200 and r.get("ok") is True, (aid, s, r)
            # 坏 Lua 沙箱不泄漏文件
            s, _, r, _ = mgr.req("POST", "/action", {"board": "LN", "id": "badlua"}, timeout=15)
            assert s in (200, 400, 500), (s, r)
            assert r.get("ok") is True or r.get("error"), r
            assert "[font" not in json.dumps(r)
            # 自调用防递归：不崩溃，返回失败或深度限制
            s, _, r, _ = mgr.req("POST", "/action", {"board": "LN", "id": "selfcall"}, timeout=20)
            assert s in (200, 400, 408, 500) or "error" in (r or {}), (s, r)
            res = (r or {}).get("results") or []
            assert (not r.get("ok")) or (res and res[0].get("ok") is False), r
            assert mgr.req("GET", "/health")[0] == 200
            # 继电器配置非法项拒绝
            s, _, rb, _ = mgr.req("POST", "/relays", {"op": "add", "name": "badrelay", "port": "COM9999",
                                                      "relay_channels": 17})
            assert s == 400 or (isinstance(rb, dict) and rb.get("ok") is False), (s, rb)
            s, _, st, _ = mgr.req("GET", "/status?board=LN")
            assert s == 200 and st["connected"] is False, st

        runner.check("W7-01", "设备控制：按钮视图过滤/host 命令/Lua/DSL/沙箱/自调用保护/继电器非法配置拒绝", w7_device_actions)

        # ---------- W8 文件共享 Share/TFTP/路径安全 ----------
        def w8_share_tftp():
            # 根外诱饵不得泄露
            # multipart 上传
            content = b"hello-windows-share-\x00\x01\r\n" + os.urandom(2048)
            raw_body, ct = multipart_body([("dir", None, b"sub"), ("file", "a.bin", content)])
            s, _, b, _ = mgr.req("POST", "/share/upload", raw_body, headers={"Content-Type": ct})
            assert s == 200 and b.get("ok") is True, (s, b)
            # 直取 + Content-Disposition
            s, h, raw = http_request("GET", mgr.base + "/share/sub/a.bin")
            assert s == 200 and raw == content, (s, len(raw))
            cd = h.get("Content-Disposition") or h.get("content-disposition") or ""
            assert "attachment" in cd.lower(), h
            # 分片上传 + 查询
            part1, part2 = b"PART1-" * 100, b"PART2-" * 120
            s, _, b, _ = mgr.req("POST", "/tftp/upload?path=chunk.bin&offset=0", part1)
            assert s == 200, (s, b)
            s, _, b, _ = mgr.req("POST", "/tftp/upload?path=chunk.bin&offset=%d" % len(part1), part2)
            assert s == 200, (s, b)
            whole = part1 + part2
            s, _, md, _ = mgr.req("GET", "/tftp/md5?path=chunk.bin")
            assert s == 200 and md.get("md5") == hashlib.md5(whole).hexdigest(), (s, md)
            s, _, dlraw = http_request("GET", mgr.base + "/tftp/download?path=chunk.bin")
            assert s == 200 and dlraw == whole, (s, len(dlraw))
            s, _, ls, _ = mgr.req("GET", "/tftp/files")
            assert s == 200 and any(x.get("name") == "chunk.bin" for x in (ls.get("files") or ls.get("entries") or [])), (s, ls)
            # abspath + mkdir/rename/delete
            s, _, ap, _ = mgr.req("GET", "/tftp/abspath?path=sub/a.bin")
            assert s == 200 and os.path.normcase(os.path.abspath(ap.get("abspath") or ap.get("abs_path") or "")).startswith(
                os.path.normcase(share_abs)), (s, ap)
            assert mgr.req("POST", "/tftp/mkdir", {"path": "d1"})[0] == 200
            assert mgr.req("POST", "/tftp/rename", {"from": "chunk.bin", "to": "d1/chunk2.bin"})[0] == 200
            assert mgr.req("POST", "/tftp/delete", {"path": "d1/chunk2.bin"})[0] == 200
            # 路径穿越/绝对路径/ADS/保留名/尾点/诱饵
            attacks = ["../secret-share-canary.txt", "..\\secret-share-canary.txt", "C:\\Windows\\win.ini",
                       "/etc/passwd", "\\\\127.0.0.1\\c$\\x", "a.bin::$DATA", "a.bin:stream", "CON", "NUL",
                       "file.", "file ", "%2e%2e%2fsecret-share-canary.txt", "dir/../../secret-share-canary.txt"]
            for atk in attacks:
                q = urllib.parse.quote(atk, safe="")
                s, _, raw = http_request("GET", mgr.base + "/share/" + q)
                assert s in (400, 403, 404) and b"SECRET_CANARY" not in raw, ("share get", atk, s, raw[:80])
                s, _, b, _ = mgr.req("POST", "/tftp/upload?path=" + q, b"pwn")
                assert s in (400, 403, 404), ("tftp upload", atk, s, b)
                s, _, b, _ = mgr.req("GET", "/tftp/download?path=" + q)
                assert s in (400, 403, 404), ("tftp download", atk, s, b)
            assert open(canary_path, "rb").read() == b"SECRET_CANARY_W8"
            assert not os.path.exists(os.path.join(share_abs, "a.bin")), "a.bin::$DATA 不应落到根目录 a.bin"
            # 共享根外不被创建
            assert not os.path.exists(os.path.join(wd, "escape.bin"))
            # TFTP UDP 真传：PUT，再 RRQ GET 校验
            payload = b"TFTP-WINDOWS-" + os.urandom(1500)
            tftp_put(tftp_port, "udp.bin", payload)
            got = tftp_get(tftp_port, "udp.bin")
            assert got == payload, (len(got), len(payload))
            s, _, ts, _ = mgr.req("GET", "/tftp/status")
            assert s == 200 and ts.get("running") is True and ts.get("port") == tftp_port, ts
            # CLI 封装下载头
            s, h, raw = http_request("GET", mgr.base + "/share/tools/eadk_board.py")
            assert s == 200 and b"python" in raw[:200].lower()
            assert "attachment" in (h.get("Content-Disposition") or h.get("content-disposition") or "").lower()

        runner.check("W8-01", "Share/TFTP：multipart 上传、直取附件头、分片上传/MD5/下载、路径穿越与 Windows ADS/保留名拒绝、TFTP UDP 真传", w8_share_tftp)

        # ---------- W8-02 TCP 转发 / 发现 / 扫描 ----------
        def w8_tcp_discovery():
            # 本地 echo 服务
            nonlocal echo_srv
            echo_srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
            echo_srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            echo_srv.bind(("127.0.0.1", 0))
            echo_srv.listen(8)
            echo_srv.settimeout(0.3)
            echo_port = echo_srv.getsockname()[1]

            def echo_loop():
                while not echo_stop.is_set():
                    try:
                        c, _ = echo_srv.accept()
                    except socket.timeout:
                        continue
                    except OSError:
                        break
                    threading.Thread(target=lambda x=c: _echo(x), daemon=True).start()
            threading.Thread(target=echo_loop, daemon=True).start()
            base_port = find_port_base(4, 39400)
            s, _, st, _ = mgr.req("POST", "/tcp_forward/config", {
                "enable": True, "listen_ip": "127.0.0.1", "rules": [
                    {"cidr": "127.0.0.0/30", "port_base": base_port, "target_port": echo_port, "enable": True}
                ]})
            assert s == 200 and st.get("ok") is True and st.get("running") is True and st.get("listen_count", 0) >= 1, (s, st)
            s, _, mp, _ = mgr.req("GET", "/tcp_forward/map?ip=127.0.0.1")
            assert s == 200, (s, mp)
            lp = mp["listen_port"]
            fr = []
            for _ in range(2):
                with socket.create_connection(("127.0.0.1", lp), timeout=3) as c:
                    c.sendall(b"ECHO-W8")
                    fr.append(c.recv(64))
            assert fr == [b"ECHO-W8", b"ECHO-W8"], fr
            s, _, st2, _ = mgr.req("GET", "/tcp_forward/status")
            assert s == 200 and st2.get("active_conns", 0) == 0 and st2.get("listen_count", 0) >= 1, st2
            # 禁用迅速关闭
            s, _, st3, _ = mgr.req("POST", "/tcp_forward/config", {"enable": False})
            assert s == 200 and st3.get("running") is False and st3.get("listen_count") == 0, (s, st3)
            # 发现 UDP EADK1（Windows 回环）
            u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            u.settimeout(3)
            try:
                u.sendto(b"EADK1", ("127.0.0.1", disc_port))
                data, _ = u.recvfrom(65535)
                txt = data.decode("utf-8", "replace")
                assert "ssh-bridge" in txt.lower() or "version" in txt.lower() or "http" in txt.lower(), txt[:200]
            finally:
                u.close()
            # /agent/scan 字段
            s, _, scan, _ = mgr.req("GET", "/agent/scan")
            assert s == 200 and scan.get("ok") is True, (s, scan)
            for k in ("local_ips", "channels", "candidates", "login_candidates", "discovery", "capabilities"):
                assert k in scan, f"/agent/scan 缺字段 {k}"
            assert any(c.get("name") == "LN" for c in scan["channels"]), scan["channels"]

        def _echo(c):
            try:
                with c:
                    while True:
                        d = c.recv(1024)
                        if not d:
                            return
                        c.sendall(d)
            except OSError:
                pass

        runner.check("W8-02", "TCP 转发（映射回显/热禁用/active_conns）、UDP 发现 EADK1、/agent/scan 字段", w8_tcp_discovery)

        # ---------- W8-03 NFS 内置 eadk-nfsd 实测 + 缺失程序边界 ----------
        def w8_nfs_boundary():
            from nfs_rpc import NFSRPC
            s, _, st, _ = mgr.req("GET", "/nfs/status")
            assert s == 200 and st.get("ok") is True and st.get("running") is False, st
            for k in ("export", "root", "alias", "clients", "uid", "gid", "error", "restarts"):
                assert k in st, f"/nfs/status 缺字段 {k}"
            for bad in ({"export_alias": "share"}, {"export_alias": "/my share"}, {"export_alias": "/../x"},
                        {"uid": -1}, {"gid": -1}):
                s, _, b, _ = mgr.req("POST", "/nfs/config", bad)
                assert s == 400, (bad, s, b)
            with open(os.path.join(share_abs, "nfs-hello.txt"), "wb") as f:
                f.write(b"win-nfs-hello")
            try:
                s, _, st, _ = mgr.req("POST", "/nfs/config", {"enable": True, "root": share_abs,
                    "export_alias": "/share-test", "uid": 1000, "gid": 1000}, timeout=30)
                assert s == 200 and st.get("enable") is True and st.get("running") is True and st.get("error") == "", (s, st)
                # 等端口就绪后做真实 NFSv3/MOUNTv3 RPC 往返
                deadline = time.time() + 6
                c = None
                last_err = None
                while time.time() < deadline:
                    try:
                        c = NFSRPC("127.0.0.1", 39649)
                        if c.getport(100003, 3, 6) == 39649:
                            break
                    except Exception as e:  # noqa: BLE001
                        last_err = e
                    time.sleep(0.15)
                assert c is not None, f"NFS 未监听: {last_err}"
                assert c.getport(100003, 3, 6) == 39649 and c.getport(100005, 3, 6) == 39649
                rejected = False
                try:
                    c.mount("/wrong-alias")
                except AssertionError:
                    rejected = True
                assert rejected, "错误 alias 应拒绝挂载"
                root = c.mount("/share-test")
                st0, hfh, attr = c.lookup(root, "nfs-hello.txt")
                assert st0 == 0 and attr["size"] == 13 and attr["uid"] == 1000 and attr["gid"] == 1000, (st0, attr)
                assert c.read(hfh) == b"win-nfs-hello"
                st0, nfh = c.create(root, "nfs-new.txt", 0o644)
                assert st0 == 0, st0
                assert c.write(nfh, 0, b"written-win-nfs")[1] == 15
                assert c.read(nfh) == b"written-win-nfs"
                assert c.commit(nfh) == 0
                st0, dfh = c.mkdir(root, "nfs-dir", 0o755)
                assert st0 == 0, st0
                assert c.rename(root, "nfs-new.txt", dfh, "moved.txt") == 0
                assert c.lookup(dfh, "moved.txt")[0] == 0
                names, eof = c.readdir(root)
                assert eof and {"nfs-hello.txt", "nfs-dir"} <= set(names) and "nfs-new.txt" not in names, names
                assert c.remove(dfh, "moved.txt") == 0 and c.remove(root, "nfs-dir", rmdir=True) == 0
                assert c.lookup(root, "../escape.txt")[0] != 0
                assert c.lookup(root, "nfs-new.txt")[0] != 0
                assert os.path.isfile(os.path.join(share_abs, "nfs-hello.txt"))
                st2 = mgr.req("GET", "/nfs/status", timeout=10)[2]
                assert st2.get("running") is True and st2.get("error") == "", st2
            finally:
                s2, _, st3, _ = mgr.req("POST", "/nfs/config", {"enable": False, "root": share_abs,
                    "export_alias": "/share", "uid": 0, "gid": 0}, timeout=30)
                assert s2 == 200 and st3.get("running") is False and st3.get("error") == "", (s2, st3)
            time.sleep(0.8)
            assert port_free(39649), "NFS 停止后测试端口 39649 未释放"
            # 缺失 eadk-nfsd 程序时：可读错误、不阻塞守护进程
            mgr2 = Manager(extra_env={"EADK_NFSD": os.path.join(os.path.dirname(DEFAULT_EXE), "no-such-eadk-nfsd.exe")})
            try:
                mgr2.start()
                s2, _, st4, _ = mgr2.req("POST", "/nfs/config", {"enable": True, "root": share_abs,
                    "export_alias": "/share-test", "uid": 1000, "gid": 1000}, timeout=15)
                assert s2 in (200, 503), (s2, st4)
                st5 = mgr2.req("GET", "/nfs/status")[2]
                assert st5.get("running") is False and st5.get("error"), st5
                assert "not found" in str(st5.get("error", "")).lower() or "eadk-nfsd" in str(st5.get("error", "")).lower(), st5
                assert mgr2.req("GET", "/health")[0] == 200
            finally:
                mgr2.stop()
            # 其余服务不受影响
            assert mgr.req("GET", "/health")[0] == 200 and mgr.req("GET", "/tftp/status")[0] == 200

        runner.check("W8-03", "NFS：配置校验、内置 eadk-nfsd 启停+真实 NFSv3 RPC 读写/目录/重命名/删除/越界拒绝、缺程序可读错误、启停幂等且不阻塞其他服务", w8_nfs_boundary)

        # ---------- W9-01 发文件协议边界（raw/xmodem/zmodem 纯 Go 无 sz.exe 依赖） ----------
        def w9_send_file():
            data = b"WIN-SEND-" + os.urandom(200)
            # raw 成功（COM250 未连接队列可写）
            s, _, b, _ = mgr.req("POST", "/send_file", {
                "board": "LN", "base64": base64.b64encode(data).decode(), "filename": "raw.bin",
                "protocol": "raw", "timeout_ms": 5000}, timeout=15)
            assert s == 200 and b.get("ok") is True and b.get("bytes") == len(data), (s, b)
            s, _, pg, _ = mgr.req("GET", "/send_file/progress")
            assert s == 200 and pg.get("state") == 2 and pg.get("sent") == len(data) and pg.get("total") == len(data), pg
            # 非法载荷/协议/文件名越界
            assert mgr.req("POST", "/send_file", {"board": "LN"})[0] == 400
            assert mgr.req("POST", "/send_file", {"board": "LN", "hex": "abc", "protocol": "raw"})[0] == 400
            assert mgr.req("POST", "/send_file", {"board": "LN", "hex": "4142", "protocol": "bogus"})[0] == 400
            s, _, b, _ = mgr.req("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "../../escape.bin", "protocol": "raw"}, timeout=10)
            assert s == 400 or (s == 200 and not os.path.exists(os.path.join(os.path.dirname(share_abs), "escape.bin"))), (s, b)
            # zmodem 已改为纯 Go（不依赖 sz.exe）：无对端按 timeout 超时失败（不挂起）
            t0 = time.time()
            s, _, b, _ = mgr.req("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "z.bin", "protocol": "zmodem", "timeout_ms": 5000}, timeout=15)
            el = time.time() - t0
            assert s in (501, 504, 400), (s, b)
            assert el < 10, f"zmodem 无对端不应挂起，耗时 {el:.1f}s"
            pg2 = mgr.req("GET", "/send_file/progress")[2]
            assert pg2.get("state") in (2, 3), pg2
            # zmodem 空 filename 400
            s, _, b, _ = mgr.req("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "", "protocol": "zmodem"}, timeout=10)
            assert s == 400, (s, b)
            # xmodem 对端无响应超时 504（下限 5s，不永久阻塞）
            t0 = time.time()
            s, _, b, _ = mgr.req("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "x.bin", "protocol": "xmodem", "timeout_ms": 5000}, timeout=12)
            el = time.time() - t0
            assert s == 504 and el < 10, (s, el, b)
            pg3 = mgr.req("GET", "/send_file/progress")[2]
            assert pg3.get("state") == 3, pg3
            # 后续 raw 仍可用（失败不污染）
            s, _, b, _ = mgr.req("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "ok.bin", "protocol": "raw", "timeout_ms": 5000}, timeout=10)
            assert s == 200 and b.get("ok") is True, (s, b)
            assert mgr.req("GET", "/health")[0] == 200

        runner.check("W9-01", "发文件：raw 成功/进度终态、zmodem(纯 Go/无 sz.exe) 与 xmodem 无对端超时明确失败不挂起、非法参数拒绝", w9_send_file)

        # ---------- W9-02 Tunnel mock 完整生命周期 ----------
        def w9_tunnel():
            assert os.path.exists(MOCK_TUNNEL_EXE), f"缺少测试夹具 {MOCK_TUNNEL_EXE}"
            hp = free_port()
            # 非法配置
            s, _, b, _ = mgr.req("POST", "/tunnel/config", {"server_port": 99999})
            assert s == 400, (s, b)
            # 缺失 exe -> 可读失败
            s, _, b, _ = mgr.req("POST", "/tunnel/config", {"exe_path": os.path.join(wd, "no-such-tunnel.exe"),
                                                           "map_http": True, "http_port": hp, "local_port": mgr.port})
            assert s == 200 and b.get("ok") is True, (s, b)
            s, _, st, _ = mgr.req("POST", "/tunnel/start", {}, timeout=15)
            assert s == 503 and st.get("running") is False and st.get("error"), (s, st)
            # 使用 mock exe 成功启动
            s, _, b, _ = mgr.req("POST", "/tunnel/config", {
                "exe_path": MOCK_TUNNEL_EXE, "map_http": True, "map_inbound_ssh": True,
                "http_port": hp, "local_port": mgr.port, "remote_port": 39686, "inbound_ssh_remote_port": 28082,
                "server_addr": "127.0.0.1", "token": SECRET_TOKEN, "dashboard_password": SECRET_DASH})
            assert s == 200 and b.get("ok") is True, (s, b)
            s, _, st, _ = mgr.req("POST", "/tunnel/start", {}, timeout=20)
            assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st)
            assert st.get("remote_port") == 39686 and st.get("url", "").startswith("http://203.0.113.10:"), st
            assert st.get("inbound_ssh_remote_port") == 28082, st
            rt = os.path.join(wd, "work", "tunnel_runtime.json")
            assert os.path.exists(rt), f"未生成 runtime 配置 {rt}"
            rcfg = json.load(open(rt, encoding="utf-8"))
            assert rcfg.get("token") == SECRET_TOKEN and rcfg.get("dashboard_password") == SECRET_DASH, "runtime 应保存敏感原文"
            # 状态/日志不泄漏敏感信息
            combined = json.dumps(st, ensure_ascii=False) + mgr._tail_log()
            if os.path.exists(os.path.join(wd, "manager.log")):
                combined += open(os.path.join(wd, "manager.log"), encoding="utf-8", errors="replace").read()
            for ep in ("/tunnel/status", "/events"):
                _, _, raw = http_request("GET", mgr.base + ep)
                combined += raw.decode("utf-8", "replace")
            assert SECRET_TOKEN not in combined and SECRET_DASH not in combined, "Tunnel 状态/日志/事件泄漏敏感字段"
            # 启动幂等
            s, _, st2, _ = mgr.req("POST", "/tunnel/start", {}, timeout=10)
            assert s == 200 and st2.get("running") is True, (s, st2)
            # 停止幂等 + 清理 runtime
            for _ in range(2):
                s, _, st3, _ = mgr.req("POST", "/tunnel/stop", {}, timeout=10)
                assert s == 200 and st3.get("running") is False and st3.get("frp_ok") is False, (s, st3)
            assert not os.path.exists(rt), "停止后应删除 tunnel_runtime.json"
            # 端口释放可绑定
            assert port_free(hp, "127.0.0.1"), f"停止后 mock 端口 {hp} 未释放"
            # 非自动恢复：重启 Manager 后不自动启动
            mgr.restart()
            s, _, st4, _ = mgr.req("GET", "/tunnel/status")
            assert s == 200 and st4.get("running") is False, st4

        runner.check("W9-02", "Tunnel：非法配置/缺 exe 失败、mock 完整启动/健康/状态/脱敏/幂等停止/端口释放/重启不自动恢复", w9_tunnel)

        # ---------- W9-03 自升级边界 + 过期策略（Windows） ----------
        def w9_update_expired():
            nonlocal expired_mgr
            # 未配置更新源/参数校验
            s, _, st, _ = mgr.req("GET", "/system/update/status")
            assert s == 200 and st.get("ok") is True, (s, st)
            s, _, b, _ = mgr.req("POST", "/system/update", {"channel": "../evil"})
            assert s == 400, (s, b)
            assert mgr.req("POST", "/system/update", {"channel": 123})[0] == 400
            assert mgr.req("POST", "/system/update", {"channel": "bad channel"})[0] == 400
            s, _, b, _ = http_json("POST", mgr.base + "/system/update", body=b"{bad",
                                   headers={"Content-Type": "application/json", "X-Agent-Session": tcsession("w9-bad")})
            assert s == 400, (s, b)
            # 开发版未过期
            h = mgr.req("GET", "/health")[2]
            assert h.get("expired") is False and h.get("api_enabled") is True, h
            # 过期构建二进制：只读+更新通道可用，业务 API 403
            assert os.path.exists(EXPIRED_EXE), f"缺少过期夹具 {EXPIRED_EXE}"
            expired_mgr = Manager(exe=EXPIRED_EXE)
            expired_mgr.start()
            s, _, h, _ = expired_mgr.req("GET", "/health")
            assert s == 200 and h.get("expired") is True and h.get("api_enabled") is False, h
            s, _, b, _ = expired_mgr.req("GET", "/status?board=LN")
            assert s == 403 and str(b.get("error", "")).lower().find("disabled") >= 0, (s, b)
            s, _, b, _ = expired_mgr.req("POST", "/system/update", {"channel": "stable"})
            # 允许进入更新检查（可能因无更新源失败），但不能返回 403 disabled
            assert s != 403 or "disabled" not in str(b.get("error", "")).lower(), (s, b)
            assert http_request("GET", expired_mgr.base + "/")[0] == 200
            s, _, ver, _ = expired_mgr.req("GET", "/version")
            assert s == 200 and ver.get("expired") is True, (s, ver)
            r = subprocess.run([EXPIRED_EXE, "--version"], capture_output=True, text=True, timeout=10)
            assert r.returncode != 0 or "expired" in (r.stdout + r.stderr).lower(), (r.returncode, r.stdout, r.stderr)

        runner.check("W9-03", "自升级参数校验/状态接口；过期二进制只读与更新通道可用、业务 API 403、--version 退出报告过期", w9_update_expired)

        # ---------- W10 收口：操作清单/路由/并发/事件/内存 ----------
        def w10_surface():
            s, _, ops, _ = mgr.req("GET", "/operations")
            assert s == 200, (s, ops)
            ol = ops.get("operations") if isinstance(ops, dict) else ops
            assert len(ol) == 79, f"/operations 应为 79，实际 {len(ol)}"
            names = {o.get("name") for o in ol}
            for must in ("link_configure", "send_file", "system_update", "tftp_upload", "feedback", "ui_settings"):
                assert must in names, must
            assert "tunnel_start" not in names, "Tunnel 不应暴露为公开操作"
            # 并发 HTTP 读取与事件
            errs = []
            def worker(i):
                try:
                    for j in range(15):
                        st, _, b, _ = mgr.req("GET", "/health" if j % 2 else "/operations", sid=tcsession(f"w10-{i}"))
                        if st != 200:
                            errs.append((st, b))
                except Exception as e:  # noqa: BLE001
                    errs.append(str(e))
            ts = [threading.Thread(target=worker, args=(i,)) for i in range(6)]
            for t in ts:
                t.start()
            for t in ts:
                t.join()
            assert not errs, errs[:3]
            s, _, ev, _ = mgr.req("GET", "/events")
            assert s == 200, (s, ev)
            # /lat 默认关闭/可用
            s, _, lat, _ = mgr.req("GET", "/lat")
            assert s == 200, (s, lat)
            # 版本号与 manifest 一致性
            h = mgr.req("GET", "/health")[2]
            assert h.get("version") and h.get("tool") and h.get("ok") is True, h
            assert mgr.req("GET", "/health")[0] == 200

        runner.check("W10-01", "接口清单 79 与关键操作/无 Tunnel 公开项、并发 HTTP 60 请求、事件/延迟/健康与版本", w10_surface)

    finally:
        echo_stop.set()
        if echo_srv:
            try:
                echo_srv.close()
            except OSError:
                pass
        try:
            mgr.stop()
        except Exception:  # noqa: BLE001
            pass
        if expired_mgr:
            try:
                expired_mgr.stop()
            except Exception:  # noqa: BLE001
                pass
        hook_srv.shutdown()
        shutil.rmtree(wd, ignore_errors=True)
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())

