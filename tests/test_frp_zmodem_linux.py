"""Linux 实机：纯 Go ZMODEM 与真实 frp 隧道端到端验证。

端口均为测试专用段（39xxx），与正式发行版默认端口（18081/18087/7321/7322 等）隔离：
  Manager HTTP 39089 / 入站 SSH 本地 39622 / Tunnel 健康检查 39641 / Tunnel dashboard 39623
  测试 frps 39600 / HTTP 代理远端 39688 / 入站 SSH 代理远端 28000（产品允许的 frps 侧自动分配段）
运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_frp_zmodem_linux.py
"""
from __future__ import annotations

import hashlib
import json
import os
import socket
import sys
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, mk_temp_dir, wait_port  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402

REMOTE_ROOT = "/root/ssh-bridge-v5_work"
REMOTE_RUN = REMOTE_ROOT + "/run-fz"
LOCAL_RUN = mk_temp_dir("fz-")
HTTP_PORT = 39889
TUN_HEALTH_PORT = 39841
TUN_DASH_PORT = 39823
FRPS_PORT = 39800
FRP_HTTP_REMOTE = 39888
INBOUND_LOCAL = 39822
INBOUND_REMOTE = 28100
RZ_CTRL_PORT = 39891
TOKEN = "FZ-SECRET-TOKEN-77aa"
DASH_SECRET = "FZ-DASH-SECRET-99bb"


def wait_until(cond, timeout=10.0, what="condition", step=0.1):
    end = time.time() + timeout
    while time.time() < end:
        try:
            if cond():
                return
        except Exception:  # noqa: BLE001
            pass
        time.sleep(step)
    raise AssertionError(f"等待超时: {what}")


def tcp_json(host: str, port: int, req: dict, timeout: float = 5.0) -> dict:
    with socket.create_connection((host, port), timeout=timeout) as s:
        s.settimeout(timeout)
        s.sendall((json.dumps(req) + "\n").encode())
        buf = b""
        while not buf.endswith(b"\n"):
            chunk = s.recv(65536)
            if not chunk:
                break
            buf += chunk
        return json.loads(buf.decode("utf-8", "replace"))


class Inst:
    def __init__(self, r: Remote, wd: str, port: int):
        self.r = r
        self.wd = wd
        self.port = port
        self.host = r.cfg["host"]
        self.base = f"http://{self.host}:{port}"
        self.log = wd + "/manager.log"
        self.pid = 0

    def start(self):
        self.r.run(f"mkdir -p '{self.wd}'", check=True)
        cmd = (f"cd '{self.wd}'; nohup '{REMOTE_RUN}/ssh_bridge_manager' --work-dir '{self.wd}' "
               f"--host 0.0.0.0 --port {self.port} >> '{self.log}' 2>&1 < /dev/null & echo $!")
        _, out, _ = self.r.run(cmd, timeout=15)
        self.pid = int(out.strip().splitlines()[-1])
        wait_until(lambda: http_json("GET", self.base + "/health", timeout=2)[0] == 200, 15, "manager ready")

    def req(self, method, path, body=None, timeout=30):
        return http_json(method, self.base + path, body=body, timeout=timeout)

    def stop(self):
        self.r.run(f"pkill -f '[s]sh_bridge_manager --work-dir {self.wd} ' 2>/dev/null; true")
        time.sleep(0.3)
        self.r.run(f"pkill -9 -f '[s]sh_bridge_manager --work-dir {self.wd} ' 2>/dev/null; true")


def recv_file_md5(r: Remote, path: str):
    rc, out, _ = r.run(f"if [ -f '{path}' ]; then md5sum '{path}' | awk '{{print $1}}'; fi")
    return out.strip()


def main() -> int:
    r = Remote(load_remote_config())
    runner = CaseRunner("Linux 实机：纯 Go ZMODEM + 真实 FRP 隧道")
    inst = Inst(r, f"{REMOTE_RUN}/wd", HTTP_PORT)
    rz_alive_pid = None
    frps_pid = None
    echo_pid = None
    http_pid = None
    try:
        # 清理旧进程与目录
        r.run("pkill -f '[r]un-fz' 2>/dev/null || true; pkill -f 'rz_pty_peer.py 39891' 2>/dev/null || true; "
              "pkill -f 'tmp-frps-fz|frps-fz' 2>/dev/null || true; pkill -f 'http.server 39681' 2>/dev/null || true; "
              "pkill -f 'echo_server_fz' 2>/dev/null || true; sleep 0.3")
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}/wd' '{REMOTE_RUN}/recv' '{REMOTE_RUN}/log' '{REMOTE_RUN}/front' '{REMOTE_RUN}/backend'", check=True)
        for local, remote, mode in (
            (os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager"), f"{REMOTE_RUN}/ssh_bridge_manager", 0o755),
            (os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_updater"), f"{REMOTE_RUN}/ssh_bridge_updater", 0o755),
            (os.path.join(OUTPUT_DIR, "linux", "eadk-tunnel"), f"{REMOTE_RUN}/eadk-tunnel", 0o755),
            (os.path.join(OUTPUT_DIR, "linux", "eadk-nfsd"), f"{REMOTE_RUN}/eadk-nfsd", 0o755),
            (os.path.join(os.path.dirname(os.path.abspath(__file__)), "rz_pty_peer.py"), f"{REMOTE_RUN}/rz_pty_peer.py", 0o644),
            (os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"), f"{REMOTE_RUN}/pty_peer.py", 0o644),
        ):
            r.put(local, remote, mode=mode)
        # 真实 lrzsz rz（已在远端从 lrzsz 源码编译）与 frps 测试服务端
        r.run(f"if [ -x '{REMOTE_ROOT}/rz-src/rz' ]; then cp '{REMOTE_ROOT}/rz-src/rz' '{REMOTE_RUN}/rz'; "
              f"else cp \"$(command -v rz)\" '{REMOTE_RUN}/rz'; fi && chmod 755 '{REMOTE_RUN}/rz'", check=True)
        frps_local = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "..", "ssh-bridge-v5_work", "tmp-frps")
        frps_local = os.path.abspath(frps_local)
        if os.path.isfile(frps_local):
            r.put(frps_local, f"{REMOTE_RUN}/frps-fz", mode=0o755)

        # 启动 rz_pty_peer 控制服务
        _, out, _ = r.run(f"cd '{REMOTE_RUN}'; nohup python3 rz_pty_peer.py {RZ_CTRL_PORT} '{REMOTE_RUN}/rzslave.path' "
                          f"'{REMOTE_RUN}/rz' '{REMOTE_RUN}/log' > '{REMOTE_RUN}/rzpeer.log' 2>&1 < /dev/null & echo $!", timeout=15)
        rz_peer_pid = int(out.strip().splitlines()[-1])
        wait_until(lambda: bool(r.run(f"cat '{REMOTE_RUN}/rzslave.path' 2>/dev/null")[1].strip()), 8, "rz peer ready")
        _, pty_path, _ = r.run(f"cat '{REMOTE_RUN}/rzslave.path'")
        pty_path = pty_path.strip()
        print("[fz] pty path:", pty_path)

        inst.start()
        s, _, full, _ = inst.req("GET", "/config/full")
        assert s == 200, (s, full)
        full["boards"] = {"SER_ZM": {"serial_device": pty_path, "auto_open": True, "discoverable": True,
                                     "target_username": "root"}}
        full["ssh"] = {}
        full["inbound_ssh"] = {"enable": False, "port": INBOUND_LOCAL}
        s, _, res, _ = inst.req("POST", "/config/full", full)
        assert s == 200, (s, res)
        wait_until(lambda: inst.req("GET", "/status")[0] == 200, 5, "status")
        time.sleep(0.4)

        def rz_start(cwd, args=None):
            resp = tcp_json(r.cfg["host"], RZ_CTRL_PORT, {"op": "start", "cwd": r.rewrite(cwd), "args": args or ["-y"]})
            assert resp.get("ok"), resp
            time.sleep(0.25)
            return resp

        def rz_status():
            return tcp_json(r.cfg["host"], RZ_CTRL_PORT, {"op": "status"})

        def rz_stop():
            return tcp_json(r.cfg["host"], RZ_CTRL_PORT, {"op": "stop"})

        def wait_rz_exit(timeout=10):
            end = time.time() + timeout
            while time.time() < end:
                st = rz_status()
                if not st.get("alive"):
                    return st
                time.sleep(0.1)
            raise AssertionError(f"rz 未退出: {rz_status()}")

        # ==================================================================
        # ZM-L01 4096 字节二进制（含全部特殊转义字节）真实 rz 接收
        # ==================================================================
        def zm_l01_basic():
            cwd = f"{REMOTE_RUN}/recv/zm1"
            rz_start(cwd)
            data = bytes([(i * 53 + 7) & 0xFF for i in range(4096)])
            data = b"\x00\x18\x11\x13\x10\x90\r@\r\xff\x8d\x91\x93\x7f" + data[14:]
            md5 = hashlib.md5(data).hexdigest()
            s, _, b, _ = inst.req("POST", "/send_file", {
                "board": "SER_ZM", "protocol": "zmodem", "filename": "zm-basic.bin",
                "base64": __import__("base64").b64encode(data).decode(), "timeout_ms": 30000}, timeout=40)
            assert s == 200 and b.get("ok") is True, (s, b, rz_status())
            st = wait_rz_exit(10)
            assert st.get("rc") == 0, st
            got_md5 = recv_file_md5(r, f"{cwd}/zm-basic.bin")
            assert got_md5 == md5, (got_md5, md5, st)
            s, _, pg, _ = inst.req("GET", "/send_file/progress")
            assert s == 200 and pg["state"] == 2 and pg["sent"] == len(data) and pg["total"] == len(data) and pg["pct"] == 100, pg
            assert pg["protocol"] == "zmodem" and pg["filename"] == "zm-basic.bin" and pg["channel"] == "SER_ZM", pg
        runner.check("ZM-L01", "Linux 真实 lrzsz rz：ZMODEM 4096B 二进制（含 00/18/11/13/10/90/CR/@/FF 转义）MD5 一致、rz rc=0、进度 100%", zm_l01_basic)

        # ==================================================================
        # ZM-L02 128KiB 多子包 + base64 大载荷
        # ==================================================================
        def zm_l02_large():
            cwd = f"{REMOTE_RUN}/recv/zm2"
            rz_start(cwd)
            data = bytes([(i * 131 + 19) & 0xFF for i in range(131072)])
            md5 = hashlib.md5(data).hexdigest()
            s, _, b, _ = inst.req("POST", "/send_file", {
                "board": "SER_ZM", "protocol": "zmodem", "filename": "zm-large.bin",
                "base64": __import__("base64").b64encode(data).decode(), "timeout_ms": 90000}, timeout=100)
            assert s == 200 and b.get("ok") is True, (s, b, rz_status())
            st = wait_rz_exit(15)
            assert st.get("rc") == 0, st
            assert recv_file_md5(r, f"{cwd}/zm-large.bin") == md5
            s, _, pg, _ = inst.req("GET", "/send_file/progress")
            assert pg["state"] == 2 and pg["sent"] == 131072 and pg["pct"] == 100, pg
        runner.check("ZM-L02", "Linux 真实 lrzsz rz：ZMODEM 128KiB 多子包传输 MD5 一致、rz rc=0、进度 100%", zm_l02_large)

        # ==================================================================
        # ZM-L03 1 字节文件 + 特殊文件名（空格/中文）
        # ==================================================================
        def zm_l03_edge():
            cwd = f"{REMOTE_RUN}/recv/zm3"
            rz_start(cwd)
            s, _, b, _ = inst.req("POST", "/send_file", {
                "board": "SER_ZM", "protocol": "zmodem", "filename": "单字节-zm.bin",
                "hex": "5a", "timeout_ms": 20000}, timeout=30)
            assert s == 200 and b.get("ok") is True, (s, b, rz_status())
            st = wait_rz_exit(10)
            assert st.get("rc") == 0, st
            rc, out, err = r.run(f"ls -la '{cwd}'")
            # 找到接收文件并校验内容
            rc, listing, _ = r.run(f"find '{cwd}' -maxdepth 1 -type f -print")
            files = [x for x in listing.strip().splitlines() if x.strip()]
            assert files, (out, err, st)
            rc, content, _ = r.run(f"od -An -tx1 '{files[0]}' | tr -d ' \\n'")
            assert content.strip() == "5a", (files, content, st)
        runner.check("ZM-L03", "Linux 真实 lrzsz rz：ZMODEM 1B 小文件与中文文件名接收成功、内容 0x5A", zm_l03_edge)

        # ==================================================================
        # ZM-L04 无接收端超时 + 恢复
        # ==================================================================
        def zm_l04_timeout_recover():
            rz_stop()
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/send_file", {
                "board": "SER_ZM", "protocol": "zmodem", "filename": "no-recv.bin",
                "hex": "41" * 16, "timeout_ms": 5000}, timeout=20)
            dt = time.time() - t0
            assert s == 504, (s, b)
            assert 4.0 <= dt <= 9.0, dt
            s, _, pg, _ = inst.req("GET", "/send_file/progress")
            assert s == 200 and pg["state"] == 3 and pg["error"] != "", pg
            # 重启 rz 后同通道仍可正常发送
            cwd = f"{REMOTE_RUN}/recv/zm4"
            rz_start(cwd)
            data = b"after-timeout-ok\x00\x18\x11" * 100
            md5 = hashlib.md5(data).hexdigest()
            s, _, b, _ = inst.req("POST", "/send_file", {
                "board": "SER_ZM", "protocol": "zmodem", "filename": "recover.bin",
                "base64": __import__("base64").b64encode(data).decode(), "timeout_ms": 30000}, timeout=40)
            assert s == 200 and b.get("ok"), (s, b, rz_status())
            assert wait_rz_exit(10).get("rc") == 0
            assert recv_file_md5(r, f"{cwd}/recover.bin") == md5
        runner.check("ZM-L04", "Linux ZMODEM：无接收端 5s 超时返回 504/进度错误，重启真实 rz 后恢复传输 MD5 一致", zm_l04_timeout_recover)

        # ==================================================================
        # FZ-L01 真实 frps + eadk-tunnel HTTP 映射
        # ==================================================================
        frps_cfg = f'''bindAddr = "0.0.0.0"
bindPort = {FRPS_PORT}
proxyBindAddr = "0.0.0.0"
auth.method = "token"
auth.token = "{TOKEN}"
log.to = "console"
log.level = "info"
allowPorts = [{{ start = 28100, end = 28999 }}, {{ single = {FRP_HTTP_REMOTE} }}]
'''
        with open(os.path.join(LOCAL_RUN, "frps.toml"), "w", encoding="utf-8") as f:
            f.write(frps_cfg)
        r.put(os.path.join(LOCAL_RUN, "frps.toml"), f"{REMOTE_RUN}/frps.toml")

        def fz_l01_http_tunnel():
            nonlocal frps_pid, http_pid, echo_pid
            assert os.path.isfile(os.path.join(LOCAL_RUN, "frps.toml"))
            _, out, _ = r.run(f"cd '{REMOTE_RUN}'; nohup '{REMOTE_RUN}/frps-fz' -c '{REMOTE_RUN}/frps.toml' "
                              f"> '{REMOTE_RUN}/log/frps.log' 2>&1 < /dev/null & echo $!", timeout=15)
            frps_pid = int(out.strip().splitlines()[-1])
            assert wait_port(r.cfg["host"], FRPS_PORT, 8), "frps 未监听"


            # 配隧道参数：HTTP 映射 + 入站 SSH 映射，全部走测试端口
            cfg = {
                "server_addr": "127.0.0.1", "server_port": FRPS_PORT, "token": TOKEN,
                "dashboard_user": "admin", "dashboard_password": DASH_SECRET,
                "dashboard_port": TUN_DASH_PORT, "exe_path": r.rewrite(f"{REMOTE_RUN}/eadk-tunnel"),
                "local_host": "127.0.0.1", "local_port": HTTP_PORT, "http_port": TUN_HEALTH_PORT,
                "remote_port": FRP_HTTP_REMOTE, "proxy_name": "sbv5-fz-linux",
                "map_http": True, "map_inbound_ssh": True, "inbound_ssh_remote_port": INBOUND_REMOTE,
            }
            s, _, b, _ = inst.req("POST", "/tunnel/config", cfg)
            assert s == 200 and b.get("ok"), (s, b)
            # 入站 SSH 本地目标：启动一个回显服务（Manager 入站 SSH 已关闭，端口不冲突）
            echo_py = ("import socket,threading\n"
                       "s=socket.socket();s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)\n"
                       f"s.bind(('0.0.0.0',{INBOUND_LOCAL}));s.listen(8)\n"
                       "def h(c):\n"
                       "  while True:\n"
                       "    d=c.recv(4096)\n"
                       "    if not d: break\n"
                       "    c.sendall(b'ECHO:'+d)\n"
                       "  c.close()\n"
                       "while True:\n"
                       "  c,_=s.accept();threading.Thread(target=h,args=(c,),daemon=True).start()\n")
            with open(os.path.join(LOCAL_RUN, "echo_server_fz.py"), "w", encoding="utf-8") as f:
                f.write(echo_py)
            r.put(os.path.join(LOCAL_RUN, "echo_server_fz.py"), f"{REMOTE_RUN}/echo_server_fz.py")
            _, out, _ = r.run(f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/echo_server_fz.py' "
                              f"> '{REMOTE_RUN}/log/echo.log' 2>&1 < /dev/null & echo $!", timeout=15)
            echo_pid = int(out.strip().splitlines()[-1])
            assert wait_port(r.cfg["host"], INBOUND_LOCAL, 6), "echo 后端未监听"

            t0 = time.time()
            s, _, st, _ = inst.req("POST", "/tunnel/start", {}, timeout=25)
            dt = time.time() - t0
            assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st, dt)
            assert st.get("url") == f"http://127.0.0.1:{FRP_HTTP_REMOTE}", st
            assert st.get("remote_port") == FRP_HTTP_REMOTE, st
            assert st.get("inbound_ssh_remote_port") == INBOUND_REMOTE, st
            assert st.get("inbound_ssh_url") == f"ssh://127.0.0.1:{INBOUND_REMOTE}", st

            # HTTP 映射目标即 Manager 自身 local_port=39089：经 frps 远端端口访问 /health
            wait_until(lambda: "frp http via tunnel" and (
                "ok" in r.run(f"curl -fsS --max-time 3 http://127.0.0.1:{FRP_HTTP_REMOTE}/health 2>/dev/null || true")[1]),
                8, "frp http via tunnel")
            rc, out, _ = r.run(f"curl -fsS --max-time 3 http://127.0.0.1:{FRP_HTTP_REMOTE}/health 2>/dev/null || true")
            body = json.loads(out)
            assert body.get("ok") is True and body.get("http_port") == HTTP_PORT, body
            # 从测试机跨主机访问远端 frps HTTP 映射端口
            with urllib.request.urlopen(f"http://{r.cfg['host']}:{FRP_HTTP_REMOTE}/health", timeout=5) as resp:
                body2 = json.loads(resp.read())
            assert body2.get("ok") is True and body2.get("http_port") == HTTP_PORT, body2
            # 真实 frps 日志确认登录与代理注册
            _, flog, _ = r.run(f"cat '{REMOTE_RUN}/log/frps.log' 2>/dev/null")
            assert "login" in flog.lower() and str(FRP_HTTP_REMOTE) in flog, flog[-800:]
        runner.check("FZ-L01", "Linux 真实 frp：Manager 启动 eadk-tunnel 登录 frps，注册 HTTP 代理，远端/跨主机访问 /health 成功", fz_l01_http_tunnel)

        # ==================================================================
        # FZ-L02 真实 frps + 入站 SSH TCP 映射（测试端口 28000 → 本地 39622 回显）
        # ==================================================================
        def fz_l02_inbound_tunnel():
            with socket.create_connection((r.cfg["host"], INBOUND_REMOTE), timeout=5) as s:
                s.settimeout(5)
                s.sendall(b"ping-through-frp")
                got = s.recv(4096)
                assert got == b"ECHO:ping-through-frp", got
            # 远程本机回环也验证一次
            rc, out, _ = r.run(
                "python3 - <<'PY'\n"
                "import socket\n"
                f"s=socket.create_connection(('127.0.0.1',{INBOUND_REMOTE}),timeout=4)\n"
                "s.sendall(b'loopback-ok');print(s.recv(128).decode())\n"
                "PY")
            assert "ECHO:loopback-ok" in out, out
        runner.check("FZ-L02", "Linux 真实 frp：入站 SSH TCP 代理远端 28000 透传到本地 39622 回显服务（跨主机+回环）", fz_l02_inbound_tunnel)

        # ==================================================================
        # FZ-L03 脱敏与状态字段
        # ==================================================================
        def fz_l03_secrets():
            s, _, st, _ = inst.req("GET", "/tunnel/status")
            assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st)
            blob = json.dumps(st, ensure_ascii=False)
            assert TOKEN not in blob and DASH_SECRET not in blob, "status 泄漏敏感字段"
            _, out, _ = r.run(f"cat '{inst.wd}/manager.log' 2>/dev/null | tail -80")
            assert TOKEN not in out and DASH_SECRET not in out, "manager 日志泄漏敏感字段"
            runtime_file = f"{inst.wd}/work/tunnel_runtime.json"
            rc, perms, _ = r.run(f"stat -c '%a' '{runtime_file}' 2>/dev/null")
            assert perms.strip() == "600", (rc, perms)
            rc, rt, _ = r.run(f"cat '{runtime_file}' 2>/dev/null")
            rtj = json.loads(rt)
            assert rtj["server_port"] == FRPS_PORT and rtj["remote_port"] == FRP_HTTP_REMOTE, rtj
            assert rtj["inbound_ssh_local_port"] == INBOUND_LOCAL, rtj
            # dashboard 由真实 frp 启动并带认证（未认证 401）
            rc, code, _ = r.run(f"curl -s -o /dev/null -w '%{{http_code}}' --max-time 3 http://127.0.0.1:{TUN_DASH_PORT}/ || true")
            assert code.strip() in ("401", "403"), (rc, code)
        runner.check("FZ-L03", "Linux 真实 frp：status/日志不泄漏 token/dashboard 密码、runtime 0600 且字段正确、dashboard 需认证", fz_l03_secrets)

        # ==================================================================
        # FZ-L04 错 token 快速失败 + 修正后恢复
        # ==================================================================
        def fz_l04_bad_token():
            s, _, st, _ = inst.req("POST", "/tunnel/stop", {}, timeout=15)
            assert s == 200 and st.get("running") is False, (s, st)
            s, _, b, _ = inst.req("POST", "/tunnel/config", {"token": "wrong-token-xyz"})
            assert s == 200, (s, b)
            t0 = time.time()
            s, _, b, _ = inst.req("POST", "/tunnel/start", {}, timeout=20)
            dt = time.time() - t0
            assert s == 503, (s, b)
            assert dt < 10.0, dt
            assert "token" in json.dumps(b, ensure_ascii=False).lower() or "login" in json.dumps(b, ensure_ascii=False).lower(), b
            s, _, st, _ = inst.req("GET", "/tunnel/status")
            assert st.get("running") is False and st.get("frp_ok") is False and st.get("error"), st
            # 恢复正确 token 并再次启动
            s, _, b, _ = inst.req("POST", "/tunnel/config", {"token": TOKEN})
            assert s == 200, (s, b)
            s, _, st, _ = inst.req("POST", "/tunnel/start", {}, timeout=25)
            assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st)
            wait_until(lambda: '"ok":true' in r.run(
                f"curl -fsS --max-time 3 http://127.0.0.1:{FRP_HTTP_REMOTE}/health 2>/dev/null || true")[1].replace(" ", ""),
                8, "frp http after token recover")
        runner.check("FZ-L04", "Linux 真实 frp：错误 token 启动 503 快速失败且 error 可读；恢复 token 后重启成功并恢复转发", fz_l04_bad_token)

        # ==================================================================
        # FZ-L05 停止清理：runtime 删除、端口释放、无残留进程
        # ==================================================================
        def fz_l05_stop_cleanup():
            s, _, st, _ = inst.req("POST", "/tunnel/stop", {}, timeout=15)
            assert s == 200 and st.get("running") is False and st.get("frp_ok") is False, (s, st)
            assert st.get("url") in ("", None) and st.get("inbound_ssh_url") in ("", None), st
            rc, out, _ = r.run(f"test -e '{inst.wd}/work/tunnel_runtime.json' && echo exists || echo removed")
            assert out.strip() == "removed", out
            _, pids, _ = r.run("pgrep -f '[r]un-fz/eadk-tunnel' || true")
            assert pids.strip() == "", pids
            wait_until(lambda: r.run(f"ss -ltn '( sport = :{TUN_HEALTH_PORT} or sport = :{FRP_HTTP_REMOTE} or sport = :{INBOUND_REMOTE} )' | tail -n +2")[1].strip() == "", 5, "ports released")
        runner.check("FZ-L05", "Linux 真实 frp：停止后 runtime 删除、eadk-tunnel 无残留、健康检查/代理远端端口释放", fz_l05_stop_cleanup)
    finally:
        try:
            inst.stop()
        except Exception:  # noqa: BLE001
            pass
        try:
            if frps_pid:
                r.run(f"kill {frps_pid} 2>/dev/null; true")
        except Exception:  # noqa: BLE001
            pass
        r.run("pkill -f '[r]un-fz' 2>/dev/null || true; pkill -f 'rz_pty_peer.py 39891' 2>/dev/null || true; "
              "pkill -f 'http.server 39681' 2>/dev/null || true; pkill -f 'echo_server_fz' 2>/dev/null || true; true")
        r.close()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())

