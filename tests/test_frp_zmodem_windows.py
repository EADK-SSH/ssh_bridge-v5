"""Windows 本机：纯 Go ZMODEM（无 sz.exe 依赖）与真实 frp 隧道端到端验证。

端口全部为测试专用段（39xxx / 28900），与正式发行版默认端口
（18081/18087/7321/7322/2222 等）隔离，可与旧正式发行版同机共存：
  Manager HTTP 39082 / Tunnel 健康 39641 / Tunnel dashboard 39623
  测试 frps 39600 / HTTP 代理远端 39686
  入站 SSH 本地回显 39624 / 入站 SSH 代理远端 28900（产品允许的 frps 侧段）
Windows 侧不打开/写入 COM7、COM35；ZMODEM 传输层用 COM250 仅验证无外部 sz.exe 的超时边界，
协议正确性由 `go test ./service/sendfile -run TestZmodem` 在 Windows 上完整覆盖。

运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_frp_zmodem_windows.py
"""
from __future__ import annotations

import json
import os
import shutil
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
import uuid

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import (CaseRunner, DEFAULT_EXE, OUTPUT_DIR, ROOT, WORK_ROOT,  # noqa: E402
                     Manager, http_json, mk_temp_dir, port_free, wait_port)

HTTP_PORT = 39082
TUN_HEALTH_PORT = 39641
TUN_DASH_PORT = 39623
FRPS_PORT = 39600
FRP_HTTP_REMOTE = 39686
INBOUND_LOCAL = 39624
INBOUND_REMOTE = 28900
TOKEN = "FZ-SECRET-TOKEN-WIN-77aa"
DASH_SECRET = "FZ-DASH-SECRET-WIN-99bb"
TUNNEL_EXE = os.path.join(OUTPUT_DIR, "eadk-tunnel.exe")
GO_EXE = os.environ.get("GO_EXE") or r"C:\tools\go\bin\go.exe"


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


def ensure_frps(path: str) -> None:
    if os.path.isfile(path):
        return
    r = subprocess.run([GO_EXE, "build", "-tags", "noweb", "-o", path,
                        "github.com/fatedier/frp/cmd/frps"], cwd=ROOT,
                       capture_output=True, text=True, timeout=300)
    if r.returncode != 0 or not os.path.isfile(path):
        raise RuntimeError(f"构建 frps 失败 rc={r.returncode}: {r.stdout} {r.stderr}")


class EchoServer:
    def __init__(self, host: str, port: int):
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.sock.bind((host, port))
        self.sock.listen(16)
        self.sock.settimeout(0.3)
        self.stop_ev = threading.Event()
        self.threads: list[threading.Thread] = []
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()

    @staticmethod
    def _handle(c: socket.socket):
        try:
            c.settimeout(5)
            while True:
                d = c.recv(4096)
                if not d:
                    break
                c.sendall(b"ECHO:" + d)
        except OSError:
            pass
        finally:
            try:
                c.close()
            except OSError:
                pass

    def _serve(self):
        while not self.stop_ev.is_set():
            try:
                c, _ = self.sock.accept()
            except socket.timeout:
                continue
            except OSError:
                break
            t = threading.Thread(target=self._handle, args=(c,), daemon=True)
            t.start()

    def close(self):
        self.stop_ev.set()
        try:
            self.sock.close()
        except OSError:
            pass


def http_get(url: str, timeout: float = 4.0):
    with urllib.request.urlopen(url, timeout=timeout) as resp:
        return resp.status, resp.read()


def main() -> int:
    runner = CaseRunner("Windows 本机：纯 Go ZMODEM + 真实 FRP 隧道")
    run_dir = mk_temp_dir("fz-win-")
    mgr = Manager(port=HTTP_PORT)
    session = f"tc-fzwin-{uuid.uuid4().hex[:8]}"

    def api(method, path, body=None, timeout=15):
        return http_json(method, mgr.base_url + path, body=body,
                         headers={"X-Agent-Session": session}, timeout=timeout)
    frps_exe = os.path.join(WORK_ROOT, "tmp-frps.exe")
    ensure_frps(frps_exe)
    frps_proc: subprocess.Popen | None = None
    frps_log_path = os.path.join(run_dir, "frps.log")
    frps_log = None
    echo = EchoServer("127.0.0.1", INBOUND_LOCAL)
    mgr_work = mgr.work_dir
    try:
        # ---------- 准备：Manager 测试端口 + 本地真实 frps + 回显后端 ----------
        frps_cfg = f'''bindAddr = "0.0.0.0"
bindPort = {FRPS_PORT}
proxyBindAddr = "0.0.0.0"
auth.method = "token"
auth.token = "{TOKEN}"
log.to = "console"
log.level = "info"
allowPorts = [{{ start = 28000, end = 28999 }}, {{ single = {FRP_HTTP_REMOTE} }}]
'''
        frps_cfg_path = os.path.join(run_dir, "frps.toml")
        with open(frps_cfg_path, "w", encoding="utf-8") as f:
            f.write(frps_cfg)
        frps_log = open(frps_log_path, "wb")
        frps_proc = subprocess.Popen([frps_exe, "-c", frps_cfg_path], cwd=run_dir,
                                     stdout=frps_log, stderr=subprocess.STDOUT,
                                     stdin=subprocess.DEVNULL)
        assert wait_port("127.0.0.1", FRPS_PORT, 8), "测试 frps 未监听"

        mgr.start()
        s, _, full, _ = api("GET", "/config/full")
        assert s == 200, (s, full)
        full["boards"] = {"LN": {"serial_device": "COM250", "auto_open": False,
                                 "enabled": True, "buffer_size": 65536}}
        full["ssh"] = {}
        full["inbound_ssh"] = {"enable": False, "port": INBOUND_LOCAL}
        s, _, res, _ = api("POST", "/config/full", full)
        assert s == 200, (s, res)
        # 确保回显后端在入站 SSH 本地目标端口
        assert wait_port("127.0.0.1", INBOUND_LOCAL, 5), "echo 后端未监听"

        def frps_log_text() -> str:
            try:
                with open(frps_log_path, "rb") as f:
                    return f.read().decode("utf-8", "replace")
            except OSError:
                return ""

        # ==================================================================
        # WFRP-01 真实 frps + eadk-tunnel HTTP 映射（39xxx 测试端口）
        # ==================================================================
        def wfrp_01_http_tunnel():
            cfg = {
                "server_addr": "127.0.0.1", "server_port": FRPS_PORT, "token": TOKEN,
                "dashboard_user": "admin", "dashboard_password": DASH_SECRET,
                "dashboard_port": TUN_DASH_PORT, "exe_path": TUNNEL_EXE,
                "local_host": "127.0.0.1", "local_port": HTTP_PORT, "http_port": TUN_HEALTH_PORT,
                "remote_port": FRP_HTTP_REMOTE, "proxy_name": "sbv5-fz-win",
                "map_http": True, "map_inbound_ssh": True, "inbound_ssh_remote_port": INBOUND_REMOTE,
            }
            s, _, b, _ = api("POST", "/tunnel/config", cfg)
            assert s == 200 and b.get("ok"), (s, b)
            t0 = time.time()
            s, _, st, _ = api("POST", "/tunnel/start", {}, timeout=35)
            dt = time.time() - t0
            assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st, dt)
            assert st.get("url") == f"http://127.0.0.1:{FRP_HTTP_REMOTE}", st
            assert st.get("remote_port") == FRP_HTTP_REMOTE, st
            assert st.get("inbound_ssh_remote_port") == INBOUND_REMOTE, st
            assert st.get("inbound_ssh_url") == f"ssh://127.0.0.1:{INBOUND_REMOTE}", st
            wait_until(lambda: http_get(f"http://127.0.0.1:{FRP_HTTP_REMOTE}/health")[0] == 200,
                       10, "frp http via tunnel")
            code, raw = http_get(f"http://127.0.0.1:{FRP_HTTP_REMOTE}/health")
            body = json.loads(raw.decode("utf-8"))
            assert code == 200 and body.get("ok") is True and body.get("http_port") == HTTP_PORT, body
            flog = frps_log_text().lower()
            assert "login" in flog and str(FRP_HTTP_REMOTE) in flog and ("new proxy" in flog or "start proxy success" in flog), flog[-1000:]
        runner.check("WFRP-01", "Windows 真实 frp：Manager 启动 eadk-tunnel 登录 frps，注册 HTTP 代理，经远端测试端口访问 /health 成功", wfrp_01_http_tunnel)

        # ==================================================================
        # WFRP-02 真实 frps + 入站 SSH TCP 映射（28900 → 本地 39624 回显）
        # ==================================================================
        def wfrp_02_inbound_tunnel():
            for msg in (b"ping-win-frp", b"second-connection"):
                with socket.create_connection(("127.0.0.1", INBOUND_REMOTE), timeout=5) as s:
                    s.settimeout(5)
                    s.sendall(msg)
                    got = s.recv(4096)
                    assert got == b"ECHO:" + msg, (msg, got)
        runner.check("WFRP-02", "Windows 真实 frp：入站 SSH TCP 代理远端 28900 透传到本地 39624 回显服务（多次连接）", wfrp_02_inbound_tunnel)

        # ==================================================================
        # WFRP-03 脱敏与 runtime 配置
        # ==================================================================
        def wfrp_03_secrets():
            s, _, st, _ = api("GET", "/tunnel/status")
            assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st)
            blob = json.dumps(st, ensure_ascii=False)
            assert TOKEN not in blob and DASH_SECRET not in blob, "status 泄漏敏感字段"
            mlog = os.path.join(mgr_work, "manager.log")
            logs = mgr.stdout()
            if os.path.exists(mlog):
                logs += open(mlog, encoding="utf-8", errors="replace").read()
            for ep in ("/events",):
                _, _, _, raw = api("GET", ep, timeout=5)
                logs += raw.decode("utf-8", "replace")
            assert TOKEN not in logs and DASH_SECRET not in logs, "manager 日志/事件泄漏敏感字段"
            runtime_file = os.path.join(mgr_work, "work", "tunnel_runtime.json")
            assert os.path.isfile(runtime_file), f"缺少 runtime 配置 {runtime_file}"
            rtj = json.load(open(runtime_file, encoding="utf-8"))
            assert rtj["server_port"] == FRPS_PORT and rtj["remote_port"] == FRP_HTTP_REMOTE, rtj
            assert rtj["inbound_ssh_local_port"] == INBOUND_LOCAL, rtj
            assert rtj["token"] == TOKEN and rtj["dashboard_password"] == DASH_SECRET, rtj
            # dashboard 由真实 frp 启动并带认证：未认证 401/403
            code = 0
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{TUN_DASH_PORT}/", timeout=4) as resp:
                    code = resp.status
            except urllib.error.HTTPError as e:
                code = e.code
            assert code in (401, 403), code
        runner.check("WFRP-03", "Windows 真实 frp：status/日志不泄漏 token/dashboard 密码、runtime 字段正确且包含敏感原文、dashboard 未认证 401/403", wfrp_03_secrets)

        # ==================================================================
        # WFRP-04 错误 token 快速失败 + 恢复 token 后重启转发
        # ==================================================================
        def wfrp_04_bad_token():
            s, _, st, _ = api("POST", "/tunnel/stop", {}, timeout=15)
            assert s == 200 and st.get("running") is False, (s, st)
            s, _, b, _ = api("POST", "/tunnel/config", {"token": "wrong-token-xyz"})
            assert s == 200, (s, b)
            t0 = time.time()
            s, _, b, _ = api("POST", "/tunnel/start", {}, timeout=25)
            dt = time.time() - t0
            assert s == 503, (s, b)
            assert dt < 12.0, dt
            assert "token" in json.dumps(b, ensure_ascii=False).lower() or "login" in json.dumps(b, ensure_ascii=False).lower(), b
            s, _, st, _ = api("GET", "/tunnel/status")
            assert st.get("running") is False and st.get("frp_ok") is False and st.get("error"), st
            s, _, b, _ = api("POST", "/tunnel/config", {"token": TOKEN})
            assert s == 200, (s, b)
            s, _, st, _ = api("POST", "/tunnel/start", {}, timeout=35)
            assert s == 200 and st.get("running") is True and st.get("frp_ok") is True, (s, st)
            wait_until(lambda: http_get(f"http://127.0.0.1:{FRP_HTTP_REMOTE}/health")[0] == 200,
                       10, "frp http after token recover")
        runner.check("WFRP-04", "Windows 真实 frp：错误 token 启动 503 快速失败且 error 可读；恢复 token 后重启成功并恢复转发", wfrp_04_bad_token)

        # ==================================================================
        # WFRP-05 停止清理：runtime 删除、端口释放、无残留 eadk-tunnel
        # ==================================================================
        def wfrp_05_stop_cleanup():
            s, _, st, _ = api("POST", "/tunnel/stop", {}, timeout=15)
            assert s == 200 and st.get("running") is False and st.get("frp_ok") is False, (s, st)
            assert st.get("url") in ("", None) and st.get("inbound_ssh_url") in ("", None), st
            runtime_file = os.path.join(mgr_work, "work", "tunnel_runtime.json")
            assert not os.path.exists(runtime_file), "停止后应删除 tunnel_runtime.json"
            wait_until(lambda: port_free(TUN_HEALTH_PORT, "127.0.0.1")
                       and port_free(FRP_HTTP_REMOTE, "127.0.0.1")
                       and port_free(INBOUND_REMOTE, "127.0.0.1"), 8, "ports released")
            ps = ("Get-CimInstance Win32_Process -Filter \"Name='eadk-tunnel.exe'\" | "
                  f"Where-Object {{ $_.CommandLine -like '*{mgr_work}*' -or $_.CommandLine -like '*sbv5-fz-win*' }} | "
                  "Select-Object -ExpandProperty ProcessId")
            r = subprocess.run(["powershell", "-NoProfile", "-Command", ps],
                               capture_output=True, text=True, timeout=15)
            assert r.stdout.strip() == "", f"残留 eadk-tunnel 进程: {r.stdout}"
        runner.check("WFRP-05", "Windows 真实 frp：停止后 runtime 删除、健康检查/代理远端/入站端口释放、无残留 eadk-tunnel", wfrp_05_stop_cleanup)

        # ==================================================================
        # WZM-W01 Windows 侧 ZMODEM 协议单测（纯 Go，不依赖 sz.exe）
        # ==================================================================
        def wzm_01_go_protocol():
            zmodem_src = os.path.join(ROOT, "service", "sendfile", "zmodem.go")
            sendfile_src = os.path.join(ROOT, "service", "sendfile", "sendfile.go")
            assert os.path.isfile(zmodem_src) and os.path.getsize(zmodem_src) > 8000, zmodem_src
            for fp in (zmodem_src, sendfile_src):
                txt = open(fp, encoding="utf-8").read()
                assert "sz.exe" not in txt.lower(), f"{fp} 仍引用 sz.exe"
            for name in ("sendfile_zmodem_windows.go", "sendfile_zmodem_other.go"):
                assert not os.path.exists(os.path.join(ROOT, "service", "sendfile", name)), name
            r = subprocess.run([GO_EXE, "test", "./service/sendfile", "-run", "TestZmodem", "-count=1", "-v"],
                               cwd=ROOT, capture_output=True, text=True, timeout=180)
            assert r.returncode == 0, (r.returncode, r.stdout[-2000:], r.stderr[-1000:])
            assert "PASS" in r.stdout and "FAIL" not in r.stdout, r.stdout[-2000:]
        runner.check("WZM-W01", "Windows 纯 Go ZMODEM：源码无 sz.exe 依赖、旧外部实现文件已移除、go test TestZmodem 全通过", wzm_01_go_protocol)

        # ==================================================================
        # WZM-W02 Windows Manager HTTP ZMODEM 边界（COM250，无外部接收端）
        # ==================================================================
        def wzm_02_http_boundary():
            # 空 filename 400
            s, _, b, _ = api("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "", "protocol": "zmodem"}, timeout=10)
            assert s == 400, (s, b)
            # 无外部接收端：按 timeout 明确超时 504，不依赖/不寻找 sz.exe、不挂起
            t0 = time.time()
            s, _, b, _ = api("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "z.bin", "protocol": "zmodem",
                "timeout_ms": 3000}, timeout=15)
            el = time.time() - t0
            assert s == 504, (s, b)
            assert 2.0 <= el <= 9.0, el
            s, _, pg, _ = api("GET", "/send_file/progress")
            assert s == 200 and pg.get("state") == 3 and pg.get("error"), pg
            # 失败后 raw 仍可用
            s, _, b, _ = api("POST", "/send_file", {
                "board": "LN", "hex": "4142", "filename": "ok.bin", "protocol": "raw",
                "timeout_ms": 5000}, timeout=10)
            assert s == 200 and b.get("ok") is True, (s, b)
            assert api("GET", "/health")[0] == 200
        runner.check("WZM-W02", "Windows Manager HTTP ZMODEM（COM250）：空 filename 400、无接收端 3s 超时 504/进度错误、后续 raw 恢复可用", wzm_02_http_boundary)

    finally:
        try:
            api("POST", "/tunnel/stop", {}, timeout=10)
        except Exception:  # noqa: BLE001
            pass
        try:
            mgr.stop()
        except Exception:  # noqa: BLE001
            pass
        try:
            echo.close()
        except Exception:  # noqa: BLE001
            pass
        if frps_proc is not None and frps_proc.poll() is None:
            frps_proc.terminate()
            try:
                frps_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                frps_proc.kill()
        if frps_log:
            frps_log.close()
        # 清理本测试残留隧道进程（按唯一 proxy/工作目录匹配，不碰旧发行版）
        try:
            ps = ("Get-CimInstance Win32_Process -Filter \"Name='eadk-tunnel.exe'\" | "
                  f"Where-Object {{ $_.CommandLine -like '*{mgr_work}*' -or $_.CommandLine -like '*sbv5-fz-win*' }} | "
                  "ForEach-Object { Stop-Process -Id $_.ProcessId -Force }")
            subprocess.run(["powershell", "-NoProfile", "-Command", ps],
                           capture_output=True, text=True, timeout=10)
        except Exception:  # noqa: BLE001
            pass
        try:
            mgr.cleanup()
        except Exception:  # noqa: BLE001
            pass
        shutil.rmtree(run_dir, ignore_errors=True)
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())


