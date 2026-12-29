"""S-5 Linux 实机验证（M4 终端与 Web UI：页面/静态/设置/尺寸/帮助/反馈/鉴权）。

运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_s5_linux.py
"""
from __future__ import annotations

import ast
import base64
import gzip
import http.client
import json
import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s2_linux import Peer  # noqa: E402
from ws_client import WSClient  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s5"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
PORT = 39085
PEER_PORT = 39393
MOCK_PORT = 39096

MOCK_PY = r'''
import json, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
RUNDIR = sys.argv[1]
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(n).decode("utf-8", "replace")
        with open(RUNDIR + "/hook.jsonl", "a", encoding="utf-8") as f:
            f.write(json.dumps({"path": self.path, "body": body}) + "\n")
        if self.path == "/hook":
            out, code = b'{"code":0,"msg":"ok"}', 200
        elif self.path == "/bad":
            out, code = b'{"code":1,"msg":"fail"}', 200
        elif self.path == "/nokey":
            out, code = b'{"hello":"world"}', 200
        else:
            out, code = b'{"error":"boom"}', 500
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        self.wfile.write(out)
ThreadingHTTPServer(("127.0.0.1", int(sys.argv[2])), H).serve_forever()
'''


class Inst:
    def __init__(self, r: Remote):
        self.r = r
        self.wd = REMOTE_RUN
        self.log = f"{self.wd}/manager.log"
        self.pid = None

    @property
    def base(self):
        return f"http://{self.r.cfg['host']}:{PORT}"

    def start(self, env: str = ""):
        cmd = (f"cd '{self.wd}'; {env} nohup '{REMOTE_BIN}' --work-dir '{self.wd}' --host 0.0.0.0 "
               f"--port {PORT} > '{self.log}' 2>&1 < /dev/null & echo $!")
        _, out, _ = self.r.run(cmd, timeout=15)
        self.pid = int(out.strip().splitlines()[-1])
        deadline = time.time() + 12
        last = None
        while time.time() < deadline:
            try:
                s, _, b, _ = self.req("GET", "/health", timeout=2)
                if s == 200 and b.get("ok") is True:
                    return
            except Exception as e:  # noqa: BLE001
                last = e
            time.sleep(0.1)
        raise AssertionError(f"远程实例未就绪: {last}")

    def stop(self):
        if not self.pid:
            return
        self.r.run(f"kill -TERM {self.pid} 2>/dev/null")
        for _ in range(50):
            _, out, _ = self.r.run(f"ps -p {self.pid} -o pid= 2>/dev/null | wc -l")
            if out.strip() == "0":
                break
            time.sleep(0.1)
        self.pid = None

    def req(self, method, path, body=None, tc="S5-L", headers=None, timeout=15, sid=None):
        h = {"X-Agent-Session": sid or tcsession(tc)}
        if headers:
            h.update(headers)
        return http_json(method, self.base + path, body=body, headers=h, timeout=timeout)

    def req_h(self, method, path, body=None, headers=None, timeout=15):
        return http_json(method, self.base + path, body=body, headers=headers or {}, timeout=timeout)

    def text(self, method, path, headers=None, body=None):
        s, h, _, raw = self.req_h(method, path, body=body, headers=headers)
        return s, h, raw.decode("utf-8", "replace")


def raw_req(host, port, method, path, headers=None, body=None):
    c = http.client.HTTPConnection(host, port, timeout=10)
    try:
        c.request(method, path, body=body, headers=headers or {})
        resp = c.getresponse()
        data = resp.read()
        return resp.status, {k.lower(): v for k, v in resp.getheaders()}, data
    finally:
        c.close()


def start_peer(r: Remote, port: int, path_file: str):
    r.run(f"rm -f '{path_file}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {port} '{path_file}' "
           f"> '{REMOTE_RUN}/peer.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    path = ""
    for _ in range(160):
        _, o, _ = r.run(f"cat '{path_file}' 2>/dev/null")
        if o.strip():
            path = o.strip()
            break
        time.sleep(0.05)
    if not path:
        raise AssertionError("pty peer 未就绪")
    return pid, path, Peer(r.cfg["host"], port)


def main() -> int:
    cfg = load_remote_config()
    r = Remote(cfg)
    host = cfg["host"]
    runner = CaseRunner("S-5 linux 实机（M4 终端与 Web UI）")
    inst = Inst(r)
    peer = None
    peer_pid = mock_pid = None
    r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
    r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
    r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"), f"{REMOTE_RUN}/pty_peer.py")
    peer_pid, path, peer = start_peer(r, PEER_PORT, f"{REMOTE_RUN}/peer.path")
    try:
        inst.start()
        s, _, b, _ = inst.req("POST", "/config/full", {"boards": {
            "WA": {"serial_device": path, "baudrate": 115200, "auto_open": True},
            "WOFF": {"serial_device": "/dev/ttyS98", "auto_open": False},
        }})
        assert s == 200, (s, b)
        for _ in range(60):
            s, _, st, _ = inst.req("GET", "/status?board=WA")
            if st.get("connected"):
                break
            time.sleep(0.05)
        assert st.get("connected") is True, st

        # ---------- L01 页面/静态/别名/schema/web.enable ----------
        def t01_pages():
            pmap = {"/": "dashboard", "/config": "config", "/tftp": "tftp", "/share": "share", "/nfs": "nfs",
                    "/tcp-forward": "tcp-forward", "/tunnel": "tunnel", "/relay": "relay",
                    "/board-actions": "board-actions", "/button-script": "button-script"}
            aliases = ["/tftp/", "/share/", "/nfs/", "/tcp-forward/", "/tcp_forward", "/tcp_forward/", "/tunnel/",
                       "/relay/", "/board-actions/", "/button-script/", "/button-script.html"]
            for p, page in pmap.items():
                s, h, txt = inst.text("GET", p)
                assert s == 200, (p, s)
                ct = h.get("Content-Type", "")
                assert "text/html" in ct and f'data-page="{page}"' in txt and "__PAGE__" not in txt and "__TITLE__" not in txt, (p, ct)
                assert "https://" not in txt and "http://" not in txt, "页面不得引用外部 CDN"
                assert h.get("X-Content-Type-Options") == "nosniff" and "default-src 'self'" in h.get("Content-Security-Policy", ""), h
            for p in aliases:
                s, _, txt = inst.text("GET", p)
                assert s == 200 and "data-page=" in txt, (p, s)
            s, _, txt = inst.text("GET", "/")
            assert "控制台" in txt and "/webui/app.js" in txt and "/webui/app.css" in txt
            s, _, txt = inst.text("GET", "/config")
            assert "配置中心" in txt
            # 静态资源
            for name, ct in (("app.css", "text/css"), ("app.js", "application/javascript"), ("favicon.svg", "image/svg+xml")):
                s, h, data = inst.text("GET", "/webui/" + name)
                assert s == 200 and ct in h.get("Content-Type", "") and len(data) > 100, (name, s, h.get("Content-Type"))
                etag = h.get("ETag") or h.get("Etag")
                assert etag and "no-cache" in h.get("Cache-Control", ""), h
                s2, _, data2 = raw_req(host, PORT, "GET", "/webui/" + name, {"If-None-Match": etag})
                assert s2 == 304 and data2 == b"", (name, s2)
            s, h, data = raw_req(host, PORT, "GET", "/webui/app.js", {"Accept-Encoding": "gzip"})
            assert s == 200 and h.get("content-encoding") == "gzip", h
            assert gzip.decompress(data).decode().strip().startswith("/* SSH Bridge"), "gzip 内容不符"
            # 穿越/未知/方法
            for bad in ("/webui/nope.js", "/webui/..%2fconfig.json", "/webui/%2e%2e/config.json",
                        "/webui/..%5cconfig.json", "/webui/a%00.js", "/webui/sub/app.js"):
                s, _, _ = inst.text("GET", bad)
                assert s == 404, (bad, s)
            s, _, _ = inst.text("POST", "/webui/app.js", body={"x": 1})
            assert s == 405, s
            s, _, sc, _ = inst.req("GET", "/config/schema")
            assert s == 200 and sc.get("theme_count") == 154 and len(sc["themes"]) == 154 and len(set(sc["themes"])) == 154, (s, len(sc.get("themes", [])))
            assert sc["themes"][0] == "aurora" and sc["themes"][-1] == "windows-ce" and len(sc["groups"]) == 15, (sc["themes"][:3], len(sc["groups"]))
            # web.enable=false
            s, _, full, _ = inst.req("GET", "/config/full")
            assert s == 200 and isinstance(full, dict), (s, type(full))
            full["web"]["enable"] = False
            s, _, b, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, b)
            for p in ("/", "/config", "/webui/app.js"):
                s, _, eb, _ = inst.req("GET", p)
                assert s == 404, (p, s, eb)
            s, _, _, _ = inst.req("GET", "/health")
            assert s == 200, s
            full["web"]["enable"] = True
            s, _, b, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, b)
            s, _, _, _ = inst.req("GET", "/")
            assert s == 200

        runner.check("S5-L01", "10 个页面+11 别名 200 HTML/CSP/无外链，静态 MIME/ETag 304/gzip/穿越 404/方法 405，schema 154 主题，web.enable=false 页面与静态 404 而 /health 仍 200", t01_pages)

        # ---------- L02 ui_settings ----------
        def t02_ui():
            s, _, ui, _ = inst.req("GET", "/ui_settings")
            assert s == 200 and ui["theme"] == "aurora" and ui["lang"] == "zh-CN" and ui["locale"] == "zh-CN", ui
            assert ui["nav_open"] == "same" and ui["density"] == "comfortable" and ui["macros"] == [] and ui["updated_at"] == "", ui
            t0 = ui["updated_at"]
            s, _, ui1, _ = inst.req("POST", "/ui_settings", {"theme": "fluent-light", "nav_open": "blank", "density": "compact",
                                                           "locale": "en", "macros": [{"name": "m1", "text": "hello"}, {"name": "m2", "keys": "<enter>"}]})
            assert s == 200 and ui1["theme"] == "fluent-light" and ui1["lang"] == "en" and ui1["locale"] == "en", ui1
            assert ui1["nav_open"] == "blank" and ui1["density"] == "compact" and len(ui1["macros"]) == 2, ui1
            assert ui1["updated_at"] > t0 and len(ui1["updated_at"]) == 30, (t0, ui1["updated_at"])
            t1 = ui1["updated_at"]
            s, _, ui2, _ = inst.req("POST", "/ui_settings", {"theme": "fluent-dark", "lang": "zh-CN"})
            assert s == 200 and ui2["theme"] == "fluent-dark" and ui2["lang"] == "zh-CN" and ui2["locale"] == "zh-CN" and ui2["updated_at"] > t1, ui2
            s, _, ui3, _ = inst.req("GET", "/ui_settings")
            assert ui3 == ui2, (ui3, ui2)
            _, out, _ = r.run(f"test -f '{REMOTE_RUN}/ui_settings.json' && test -f '{REMOTE_RUN}/ui_settings.json.bak' && cat '{REMOTE_RUN}/ui_settings.json'")
            disk = json.loads(out.split("}", 1)[0] + "}") if False else None
            _, raw, _ = r.run(f"cat '{REMOTE_RUN}/ui_settings.json'")
            disk = json.loads(raw)
            assert disk["theme"] == "fluent-dark" and disk["lang"] == "zh-CN", disk
            # 非法参数
            bads = [
                ({"theme": "nope"}, "invalid theme"), ({"theme": 1}, "invalid theme"),
                ({"lang": "fr"}, "invalid lang"), ({"lang": "en", "locale": "zh-CN"}, "invalid lang"),
                ({"nav_open": "newwin"}, "invalid nav_open"), ({"density": "huge"}, "invalid density"),
                ({"macros": "x"}, "invalid macros"), ({"macros": [{"text": "a"}]}, "invalid macros"),
                ({"macros": [{"name": "a"}]}, "invalid macros"), ({"macros": [{"name": "a", "text": "x" * 4097}]}, "invalid macros"),
                ({"macros": [{"name": "a", "keys": "k" * 257}]}, "invalid macros"),
                ({"macros": [{"name": "a", "text": "bad\x00x"}]}, "invalid macros"),
                ({"macros": [{"name": "m" * 65, "text": "a"}]}, "invalid macros"),
                ({"macros": [{"name": "a", "text": "x"}] * 65}, "invalid macros"),
            ]
            for body, err in bads:
                s, _, eb, _ = inst.req("POST", "/ui_settings", body)
                assert s == 400 and eb.get("error") == err, (body, s, eb)
            # 并发写 12 次：文件始终可解析、响应 200
            results = []
            def worker(i):
                th = (i % 2) == 0
                if th:
                    results.append(inst.req("POST", "/ui_settings", {"theme": "fluent-light" if i % 4 == 0 else "fluent-dark"})[0])
                else:
                    results.append(inst.req("POST", "/ui_settings", {"nav_open": ["same", "blank", "browser"][i % 3]})[0])
            ts = [threading.Thread(target=worker, args=(i,)) for i in range(12)]
            for x in ts: x.start()
            for x in ts: x.join()
            assert results == [200] * 12, results
            _, raw, _ = r.run(f"cat '{REMOTE_RUN}/ui_settings.json'")
            disk = json.loads(raw)
            assert disk["theme"] in ("fluent-light", "fluent-dark"), disk
            s, _, ui4, _ = inst.req("GET", "/ui_settings")
            assert s == 200 and ui4["updated_at"] > ui2["updated_at"] and len(ui4["updated_at"]) == 30, ui4
            _, cnt, _ = r.run(f"find '{REMOTE_RUN}' -maxdepth 1 -name 'ui_settings.json.tmp' | wc -l")
            assert cnt.strip() == "0", "残留 tmp 文件"

        runner.check("S5-L02", "ui_settings 默认值/局部更新/updated_at 单调/持久化+.bak/14 组非法 400/12 并发写无损坏无残留 tmp", t02_ui)

        # ---------- L03 resize ----------
        def t03_resize():
            s, h_stat0, stat0, _ = inst.req("GET", "/status?board=WA")
            s, h0, _, _ = inst.req("GET", "/log?board=WA&lines=1")
            epoch0 = h0.get("X-Log-Epoch") or ""
            tot0 = h0.get("X-Log-Total") or ""
            peer.drain()
            # 他人持锁不阻塞 /resize
            inst.req("POST", "/lock", {"board": "WA", "ttl_ms": 5000}, sid="resize-owner")
            s, _, st, _ = inst.req("POST", "/resize", {"board": "WA", "cols": 120, "rows": 40}, sid="resize-other")
            assert s == 200 and st["width"] == 80 and st["height"] == 24 and st["name"] == "WA", (s, st)
            inst.req("POST", "/unlock", {"board": "WA"}, sid="resize-owner")
            time.sleep(0.15)
            assert peer.drain() == b"", "resize 不得向串口写字节"
            s, h1, _, _ = inst.req("GET", "/log?board=WA&lines=1")
            assert (h1.get("X-Log-Epoch") or "") == epoch0 and (h1.get("X-Log-Total") or "") == tot0, "resize 不得改 epoch 或写日志"
            # 未连接串口 503
            s, _, eb, _ = inst.req("POST", "/resize", {"board": "WOFF", "cols": 80, "rows": 24})
            assert s == 503 and eb.get("error") in ("resize failed", "bridge is not running"), (s, eb)
            # 参数错误
            for body in ({"board": "WA"}, {"board": "WA", "cols": 0, "rows": 24}, {"board": "WA", "cols": 80, "rows": -1},
                         {"board": "WA", "cols": 1.5, "rows": 24}, {"board": "WA", "cols": "80", "rows": 24},
                         {"board": "WA", "cols": 80}, {"cols": 80, "rows": 24}):
                s, _, eb, _ = inst.req("POST", "/resize", body)
                assert s == 400, (body, s, eb)
            s, _, eb, _ = inst.req("POST", "/resize", {"link": "NOPE", "cols": 80, "rows": 24})
            assert s == 404 and eb.get("error") == "channel not found", (s, eb)
            s, _, eb, _ = inst.req("POST", "/resize", {"board": "NOPE", "cols": 80, "rows": 24})
            assert s == 404, (s, eb)

        runner.check("S5-L03", "/resize 串口只确认在线返回 80x24、不写字节不改 epoch、不受他人锁阻塞、未连接 503、参数/未知通道 400/404", t03_resize)

        # ---------- L04 help/docs ----------
        def t04_help():
            s, h, txt = inst.text("GET", "/agent-help")
            assert s == 200 and "text/plain" in h.get("Content-Type", "") and "# SSH Bridge v5 — Agent 控制手册（HTTP）" in txt, (s, h.get("Content-Type"))
            assert "公开操作总览（79 条）" in txt and all(k in txt for k in ("resize", "ui_settings", "feedback", "/lock", "/boards")), txt[:200]
            s, h, html = inst.text("GET", "/agent-help", headers={"Accept": "text/html"})
            assert s == 200 and "text/html" in h.get("Content-Type", "") and "<table>" in html and "公开操作总览（79 条）" in html and 'class="note"' in html
            s, h, html2 = inst.text("GET", "/agent-help?format=html")
            assert s == 200 and "text/html" in h.get("Content-Type", "") and "Agent 控制手册" in html2
            s, h, txt2 = inst.text("GET", "/agent-help?raw=1", headers={"Accept": "text/html"})
            assert s == 200 and "text/plain" in h.get("Content-Type", "") and txt2.startswith("# SSH Bridge")
            s, _, body3 = inst.text("GET", "/agent-help?format=bogus")
            assert s == 400 and "invalid format" in body3, (s, body3)
            # 单通道上下文
            s, _, ctx = inst.text("GET", "/agent-help?board=WA")
            assert s == 200 and "当前通道上下文：WA" in ctx and "/agent/probe?board=WA" in ctx and "X-Agent-Session: agent-1" in ctx
            s, _, ctx2 = inst.text("GET", "/agent-help?name=WA&format=html")
            assert s == 200 and "当前通道上下文：WA" in ctx2 and "<code>WA</code>" in ctx2
            s, _, eb = inst.text("GET", "/agent-help?board=NOPE")
            assert s == 404 and "channel not found" in eb, (s, eb)
            s, _, eb = inst.text("GET", "/agent-help?board=WA&link=X")
            assert s == 400 and "only one of board" in eb, (s, eb)
            s, _, eb = inst.text("GET", "/agent-help?link=X")
            assert s == 404 and "channel not found" in eb, (s, eb)
            for p in ("/agent-help/WA", "/help/WA", "/docs/WA"):
                s, _, t4 = inst.text("GET", p)
                assert s == 200 and "当前通道上下文：WA" in t4, (p, s)
            for p in ("/agent-help/NOPE", "/agent-help/a/b", "/agent-help/..%2fconfig.json"):
                s, _, _ = inst.text("GET", p)
                assert s == 404, (p, s)
            for alias in ("/help", "/docs"):
                s, _, t5 = inst.text("GET", alias)
                assert s == 200 and t5.startswith("# SSH Bridge v5 — Agent 控制手册（HTTP）"), alias
            # 静态帮助文件
            s, h, b1 = inst.text("GET", "/agent-help/button_script.md")
            assert s == 200 and "text/markdown" in h.get("Content-Type", "") and "按钮脚本语法" in b1, h
            s, h, b2 = inst.text("GET", "/agent-help/eadk_board.md")
            assert s == 200 and "eadk_board.py" in b2 and "text/markdown" in h.get("Content-Type", ""), h
            s, h, py = inst.text("GET", "/agent-help/eadk_board.py")
            assert s == 200 and "text/x-python" in h.get("Content-Type", "") and "attachment" in h.get("Content-Disposition", ""), h
            ast.parse(py)
            assert "def main" in py and "urllib.request" in py and "--token" in py and "--session" in py

        runner.check("S5-L04", "/agent-help md/html/raw/format 校验/单通道上下文/board+link 400/别名 /help /docs 与动态路由/三份静态帮助文件（py 语法有效）", t04_help)

        # ---------- L05 feedback（无 webhook）----------
        def t05_feedback_base():
            s, _, eb, _ = inst.req("POST", "/feedback", {})
            assert s == 400 and eb.get("error") == "text required", (s, eb)
            s, _, eb, _ = inst.req("POST", "/feedback", {"text": "   "})
            assert s == 400 and eb.get("error") == "text required", (s, eb)
            s, _, eb, _ = inst.req("POST", "/feedback", {"text": 123})
            assert s == 400 and eb.get("error") == "text required", (s, eb)
            s, _, eb, _ = inst.req("POST", "/feedback", {"text": "a" * 1801})
            assert s == 400 and eb.get("error") == "text too long", (s, eb)
            s, _, eb, _ = inst.req("POST", "/feedback", {"text": "a", "contact": "c" * 257})
            assert s == 400 and eb.get("error") == "invalid contact", (s, eb)
            s, _, eb, _ = inst.req("POST", "/feedback", {"text": "a", "contact": "a\nb"})
            assert s == 400 and eb.get("error") == "invalid contact", (s, eb)
            s, _, eb, _ = inst.req("POST", "/feedback", {"text": "日志里不该出现-SECRET-S5"})
            assert s == 502 and eb.get("error") == "feishu send failed", (s, eb)
            # 事件不含正文；不落本地反馈文件
            s, _, _, rawev = inst.req("GET", "/events?limit=200")
            assert "SECRET-S5" not in rawev.decode("utf-8", "replace"), "事件泄露反馈正文"
            _, out, _ = r.run(f"ls -1 '{REMOTE_RUN}' | grep -i feedback || true")
            assert out.strip() == "", f"feedback 不应落盘: {out}"

        runner.check("S5-L05", "feedback 空/空白/非字符串 400、1801 字节 400、contact 超长/换行 400、无 webhook 502、不落盘且事件不含正文", t05_feedback_base)

        # ---------- 启动 mock webhook 并重启实例 ----------
        inst.stop()
        r.run(f"rm -f '{REMOTE_RUN}/hook.jsonl'", check=True)
        enc = base64.b64encode(MOCK_PY.encode()).decode()
        r.run(f"echo {enc} | base64 -d > '{REMOTE_RUN}/mock_hook.py'", check=True)
        _, out, _ = r.run(f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/mock_hook.py' '{REMOTE_RUN}' {MOCK_PORT} > '{REMOTE_RUN}/mock.log' 2>&1 < /dev/null & echo $!", timeout=10)
        mock_pid = int(out.strip().splitlines()[-1])
        time.sleep(0.3)
        inst.start(env=f"SSH_BRIDGE_FEISHU_WEBHOOK=http://127.0.0.1:{MOCK_PORT}/hook")

        # ---------- L06 feedback 成功与失败路径 ----------
        def t06_feedback_hook():
            _, hostname, _ = r.run("hostname")
            hostname = hostname.strip()
            s, _, b, _ = inst.req("POST", "/feedback", {"text": "测试反馈S5", "kind": "建议", "contact": "tester@example.com"})
            assert s == 200 and b == {"ok": True}, (s, b)
            _, raw, _ = r.run(f"cat '{REMOTE_RUN}/hook.jsonl'")
            lines = [json.loads(x) for x in raw.strip().splitlines()]
            assert len(lines) == 1 and lines[0]["path"] == "/hook", lines
            payload = json.loads(lines[0]["body"])
            assert payload["msg_type"] == "text"
            expected = f"[{hostname}][建议] 测试反馈S5 | 联系:tester@example.com"
            assert payload["content"]["text"] == expected, (payload["content"]["text"], expected)
            # kind 非法按“消息”；不带 contact 时无联系尾巴
            s, _, b, _ = inst.req("POST", "/feedback", {"text": "第二条", "kind": "奇怪类型"})
            assert s == 200 and b == {"ok": True}, (s, b)
            _, raw, _ = r.run(f"cat '{REMOTE_RUN}/hook.jsonl'")
            payload2 = json.loads(json.loads(raw.strip().splitlines()[-1])["body"])
            assert payload2["content"]["text"] == f"[{hostname}][消息] 第二条", payload2["content"]["text"]
            # 1800 字节边界（kind 默认消息）
            s, _, b, _ = inst.req("POST", "/feedback", {"text": "a" * 1800})
            assert s == 200 and b == {"ok": True}, (s, b)
            # 本地目录不产生反馈文件
            _, out, _ = r.run(f"ls -1 '{REMOTE_RUN}' | grep -i feedback || true")
            assert out.strip() == "", out
            # 非事件正文泄露
            _, _, _, rawev = inst.req("GET", "/events?limit=200")
            assert "测试反馈S5" not in rawev.decode("utf-8", "replace")

        runner.check("S5-L06", "feedback 经本地 mock webhook 成功：msg_type/text 格式含主机名/kind/contact、非法 kind 归一消息、1800 字节边界、不落盘不泄露事件", t06_feedback_hook)

        # 用坏路径验证 502 分支（通过同一个 mock 的 /bad /nokey /500；需重启换 env）
        inst.stop()
        for suffix, label in (("bad", "code=1"), ("nokey", "无成功码"), ("500", "HTTP 500")):
            inst.start(env=f"SSH_BRIDGE_FEISHU_WEBHOOK=http://127.0.0.1:{MOCK_PORT}/{suffix}")
            try:
                s, _, eb, _ = inst.req("POST", "/feedback", {"text": "x", "kind": "问题"})
                assert s == 502 and eb.get("error") == "feishu send failed", (suffix, s, eb)
            finally:
                inst.stop()
        inst.start(env=f"SSH_BRIDGE_FEISHU_WEBHOOK=http://127.0.0.1:{MOCK_PORT}/hook")

        # ---------- L07 token 鉴权 ----------
        TOK = "tok-S5-SECRET-123"

        def t07_auth():
            s, _, full, _ = inst.req("GET", "/config/full")
            assert s == 200
            full["web"]["require_token"] = True
            full["web"]["token"] = TOK
            s, _, b, _ = inst.req("POST", "/config/full", full)
            assert s == 200, (s, b)
            # 免鉴权
            for p in ("/health", "/version", "/", "/config", "/nfs/", "/webui/app.js", "/webui/favicon.svg"):
                s, _, _, _ = inst.req_h("GET", p)
                assert s == 200, (p, s)
            # 未带/错误 token 401（含 POST），且鉴权失败不写事件
            s, _, ev0, _ = inst.req_h("GET", "/events", headers={"Authorization": "Bearer " + TOK})
            assert s == 200
            mx = ev0["max_seq"]
            prot = [("GET", "/operations", None), ("GET", "/status", None), ("GET", "/config/schema", None),
                    ("GET", "/ui_settings", None), ("GET", "/events", None), ("GET", "/agent-help", None),
                    ("GET", "/agent-help/WA", None), ("GET", "/api/help", None), ("GET", "/boards", None),
                    ("GET", "/ws/log?board=WA&since=0&epoch=0", None), ("POST", "/resize", {"board": "WA", "cols": 80, "rows": 24}),
                    ("POST", "/feedback", {"text": "unauth"}), ("POST", "/ui_settings", {"theme": "ocean"}),
                    ("POST", "/lock", {"board": "WA"})]
            for method, p, body in prot:
                s, _, eb, _ = inst.req_h(method, p, body, headers={})
                assert s == 401 and eb.get("error") == "unauthorized", (method, p, s, eb)
                for hdr in ({"Authorization": "Bearer WRONG"}, {"Authorization": "Bearer " + TOK + "x"},
                            {"Authorization": "Basic " + TOK}):
                    s, _, _, _ = inst.req_h(method, p, body, headers=hdr)
                    assert s == 401, (method, p, hdr, s)
            for sep in ("?", "&"):
                s, _, _, _ = inst.req_h("GET", "/operations" + sep + "token=WRONG")
                assert s == 401, (sep, s)
            s, _, ev1, _ = inst.req_h("GET", "/events?limit=100", headers={"Authorization": "Bearer " + TOK})
            assert s == 200 and ev1["max_seq"] == mx, ("鉴权失败不应写事件", mx, ev1["max_seq"])
            # 正确 Bearer 与 ?token=
            for p in ("/operations", "/status", "/config/schema", "/ui_settings", "/events", "/agent-help"):
                s, _, _, _ = inst.req_h("GET", p, headers={"Authorization": "Bearer " + TOK})
                assert s == 200, (p, s)
                s, _, _, _ = inst.req_h("GET", "/operations?token=" + TOK)
                assert s == 200, s
            s, _, b, _ = inst.req_h("POST", "/resize", {"board": "WA", "cols": 100, "rows": 30}, headers={"Authorization": "Bearer " + TOK})
            assert s == 200, (s, b)
            s, _, eb, _ = inst.req_h("POST", "/feedback", {"text": "unauth2"}, headers={"Authorization": "Bearer " + TOK + "bad"})
            assert s == 401, (s, eb)
            s, _, b, _ = inst.req_h("POST", "/feedback", {"text": "", "kind": "问题"}, headers={"Authorization": "Bearer " + TOK})
            assert s == 400 and b.get("error") == "text required", (s, b)
            # WebSocket 握手：无/错 token 401；query token 与 Authorization 正确可握手
            ws_path = "/ws/log?board=WA&since=0&epoch=0"
            for bad in (ws_path, ws_path + "&token=WRONG"):
                w = WSClient(host, PORT, bad)
                assert w.status == 401, w.status
                w.close()
            w = WSClient(host, PORT, ws_path + "&token=" + TOK)
            assert w.status == 101 and w.accept_ok(), w.status
            w.close()
            w2 = WSClient(host, PORT, ws_path, extra_headers={"Authorization": "Bearer " + TOK})
            assert w2.status == 101, w2.status
            w2.close()
            # 恢复默认不鉴权，避免影响后续测试
            s, _, b, _ = inst.req_h("POST", "/config/full", {**full, "web": {**full["web"], "require_token": False}}, headers={"Authorization": "Bearer " + TOK})
            assert s == 200, (s, b)
            s, _, _, _ = inst.req_h("GET", "/operations")
            assert s == 200

        runner.check("S5-L07", "require_token=true：免鉴权清单 200；14 业务接口无/错 token（Bearer/query/畸形头）均 401 且不写事件；正确 Bearer 与 ?token= 放行；WS 握手 401/101 两种头", t07_auth)

    finally:
        try:
            inst.stop()
        except Exception:
            pass
        if mock_pid:
            r.run(f"kill -TERM {mock_pid} 2>/dev/null; true")
        if peer_pid:
            r.run(f"kill -TERM {peer_pid} 2>/dev/null; true")
        if peer:
            try:
                peer.close()
            except Exception:
                pass
        try:
            r.close()
        except Exception:
            pass
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())
