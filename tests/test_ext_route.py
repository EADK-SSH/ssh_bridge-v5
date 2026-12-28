"""扩展遍历：测试文档 §25.8 全量 119 路由基线、错误方法矩阵、越界与鉴权遍历。"""
from __future__ import annotations

import base64
import http.client
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import http_json, http_request  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s9_linux import RemoteInst  # noqa: E402
from ws_client import WSClient  # noqa: E402

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DOC = os.path.join(ROOT, "docs", "spec", "测试文档.md")
PORT = 39151
AUTH_PORT = 39152
TOK = "EXT-ROUTE-TOKEN-9f3a"

QUERY = {
    "/log": "?board=SER_A",
    "/log/download": "?board=SER_A&view=1",
    "/agent/log": "?board=SER_A&all=1",
    "/agent/probe": "?board=SER_A",
    "/agent/state": "?board=SER_A",
    "/relay-actions": "?board=SER_A",
    "/send_file/progress": "?board=SER_A",
    "/tcp_forward/map": "?ip=192.168.1.10",
    "/tcp-forward/map": "?ip=192.168.1.10",
    "/tftp/abspath": "?path=test.txt",
    "/tftp/download": "?path=test.txt",
    "/tftp/md5": "?path=test.txt",
    "/tftp/files": "?path=/",
    "/share/abspath": "?path=test.txt",
    "/events": "?limit=1",
    "/agent-help/SER_A": "",
    "/help/SER_A": "",
    "/docs/SER_A": "",
}

# 页面壳（登录页所需）与健康/版本：require_token=true 时免鉴权。
PAGE_PATHS = {
    "/", "/config", "/tftp", "/share", "/nfs", "/tcp-forward", "/tcp_forward",
    "/tunnel", "/relay", "/board-actions", "/button-script",
}
PAGE_ALIASES = {
    "/tftp/", "/share/", "/nfs/", "/tcp-forward/", "/tcp_forward/", "/relay/",
    "/board-actions/", "/button-script/", "/button-script.html", "/tunnel/",
}
EXEMPT = PAGE_PATHS | PAGE_ALIASES | {"/health", "/version"}


def parse_routes():
    txt = open(DOC, encoding="utf-8").read()
    sec = txt.split("### 25.8 ")[1].split("**动态路径处理器")[0]
    rows = []
    for line in sec.splitlines():
        m = re.match(r"^\|\s*(\d+)\s*\|\s*([^|]+?)\s*\|\s*`([^`]+)`\s*\|", line)
        if m:
            rows.append((int(m.group(1)), m.group(2).strip(), m.group(3).strip()))
    return rows


def seed_config(r: Remote, wd: str, auth: bool = False):
    cfg = {
        "web": {"enable": True, "require_token": auth, "token": TOK if auth else "", "port": 18081},
        "default": {"baudrate": 115200, "databits": 8, "parity": "none", "stopbits": "1", "flowcontrol": "none",
                    "auto_open": False, "baudrate": 115200},
        "boards": {
            "SER_A": {"serial_device": "/dev/ttyS99", "baudrate": 115200, "auto_open": False, "enable": True}
        },
        "inbound_ssh": {"enable": False},
        "share": {"enable": True, "root": "share", "port": 18082},
        "tftp": {"enable": False, "root": "share", "port": 69},
        "nfs": {"enable": False, "root": "share"},
        "discovery": {"enable": False},
    }
    b64 = base64.b64encode(json.dumps(cfg).encode()).decode()
    r.run(f"mkdir -p '{wd}/share' && printf test-share > '{wd}/share/test.txt' && echo {b64} | base64 -d > '{wd}/config.json'", check=True)


def raw_http(host, port, method, path, headers=None, body=None):
    c = http.client.HTTPConnection(host, port, timeout=10)
    try:
        c.putrequest(method, path, skip_host=True, skip_accept_encoding=True)
        c.putheader("Host", f"{host}:{port}")
        for k, v in (headers or {}).items():
            c.putheader(k, v)
        if body is not None:
            c.putheader("Content-Length", str(len(body)))
        c.endheaders(body)
        resp = c.getresponse()
        data = resp.read()
        return resp.status, dict(resp.getheaders()), data
    finally:
        c.close()


def main():
    routes = parse_routes()
    assert len(routes) == 114, f"文档路由行数 {len(routes)} != 114"
    assert [n for n, _, _ in routes] == list(range(1, 115))
    assert len({p for _, _, p in routes}) == 114
    fails = []
    notes = []

    def ok(cond, label, detail=""):
        if cond:
            print(f"PASS {label}" + (f" :: {detail}" if detail else ""))
        else:
            print(f"FAIL {label}" + (f" :: {detail}" if detail else ""))
            fails.append(f"{label} :: {detail}")

    r = Remote(load_remote_config())
    wd = "/root/ssh-bridge-v5_work/run-ext-route"
    awd = "/root/ssh-bridge-v5_work/run-ext-route-auth"
    for d in (wd, awd):
        r.run(f"rm -rf '{d}' && mkdir -p '{d}/share'", check=True)
    seed_config(r, wd, auth=False)
    seed_config(r, awd, auth=True)
    r.run(f"printf test-share > '{wd}/share/test.txt'; printf test-share > '{awd}/share/test.txt'", check=True)

    inst = RemoteInst(r, wd, PORT)
    ainst = RemoteInst(r, awd, AUTH_PORT)
    try:
        inst.start()
        # ---- 1. 正向可达：全部 114 固定路由 ----
        bad_positive = []
        status_map = {}
        # 正向探针不实际触发升级或外部 Tunnel 连接；其路由存在性由错误方法返回 405 与专门套件验证。
        SKIP_POSITIVE_POST = {"/system/update", "/tunnel/start"}
        BAD_POSITIVE_PATHS = {"/share/upload"}
        for n, method, path in routes:
            allowed = ["GET", "POST"] if method == "GET+POST" else (["WS"] if method == "GET(WS)" else [method])
            if allowed == ["WS"]:
                w = WSClient(r.cfg["host"], PORT, "/ws/log?board=SER_A&since=0&epoch=0")
                good = w.status == 101
                if good:
                    w.close()
                status_map[n] = w.status
                if not good:
                    bad_positive.append((n, method, path, w.status))
                continue
            if "GET" in allowed:
                q = QUERY.get(path, "")
                if path == "/" or path in PAGE_PATHS or path in PAGE_ALIASES:
                    q = ""
                s, h, b, raw = http_json("GET", inst.base + path + q, timeout=15)
                status_map[n] = s
                # 允许合理的 400（例如无参数动作?），但不得 404/405/5xx
                good = s < 500 and s not in (404, 405)
                if path.startswith("/share/") and path not in ("/share/", "/share/upload", "/share/abspath"):
                    good = s == 200
                if not good:
                    bad_positive.append((n, "GET", path + q, s, raw[:120].decode("utf-8","replace")))
                if "POST" in allowed and path not in SKIP_POSITIVE_POST:
                    s2, _, _, raw2 = http_json("POST", inst.base + path + q, body=b"{", headers={"Content-Type": "application/json"}, timeout=15)
                    if s2 >= 500 or s2 in (404, 405):
                        bad_positive.append((n, "POST", path, s2, raw2[:120].decode("utf-8","replace")))
            else:  # POST only
                s, h, b, raw = http_json("POST", inst.base + path, body=b"{", headers={"Content-Type": "application/json"}, timeout=15)
                status_map[n] = s
                # /reload 可能不解析 body 返回 200；其余 malformed JSON 应 400/422
                good = s < 500 and s not in (404, 405)
                if path in SKIP_POSITIVE_POST:
                    good = True
                if not good:
                    bad_positive.append((n, "POST", path, s, raw[:120].decode("utf-8","replace")))
        ok(not bad_positive, "ROUTE-01 114 固定路由正向探针（无 404/405/5xx）", json.dumps(bad_positive[:12], ensure_ascii=False))

        # 重点路由状态细节（按路径查表，不按行号猜）
        st_by_path = {p: status_map.get(n) for n, _, p in routes}
        ok(st_by_path.get("/operations") == 200, "ROUTE-02 /operations 200", str(st_by_path.get("/operations")))
        ok(st_by_path.get("/status") == 200, "ROUTE-03 /status 200", str(st_by_path.get("/status")))
        ok(st_by_path.get("/health") == 200 and st_by_path.get("/version") == 200, "ROUTE-04 /health /version 200")
        ok(all(status_map.get(i) == 200 for i, _, p in routes if p in PAGE_PATHS or p in PAGE_ALIASES),
           "ROUTE-05 全部页面壳与别名 200")

        # ---- 2. /operations 与设计/文档 79 操作用运行结果对账 ----
        s, _, opsb, _ = http_json("GET", inst.base + "/operations")
        got_ops = (opsb or {}).get("operations") or []
        doc = open(DOC, encoding="utf-8").read()
        dsec = doc.split("### 4.2 公开操作表")[1].split("### 4.3")[0] if "### 4.2 公开操作表" in doc else ""
        design_doc = open(os.path.join(ROOT, "docs", "spec", "设计文档.md"), encoding="utf-8").read()
        dsec = design_doc.split("### 4.2 公开操作表")[1].split("### 4.3")[0]
        drows = []
        for line in dsec.splitlines():
            m = re.match(r"^\|\s*(\d+)\s*\|\s*([^|]+?)\s*\|\s*([^|]+?)\s*\|\s*`([^`]+)`[^|]*\|", line)
            if m:
                dpath = m.group(4).strip().split("?", 1)[0]
                drows.append((m.group(2).strip(), m.group(3).strip(), dpath))
        ok(len(got_ops) == 79 and len(drows) == 79, "ROUTE-06 /operations 条数=79 且设计文档=79", f"ops={len(got_ops)} doc={len(drows)}")
        gm = {o.get("name"): (o.get("method"), o.get("path")) for o in got_ops}
        mism = [(n, m, p, gm.get(n)) for n, m, p in drows if gm.get(n) != (m, p)]
        ok(not mism, "ROUTE-07 /operations 与设计 79 操作逐项 name/method/path 一致", str(mism[:5]))
        # 每个公开操作的 path 都在 119 固定路由或动态处理器里（动态帮助与共享文件按前缀归入 D2/D3）
        fixed_paths = {p for _, _, p in routes}
        missing_ops_paths = [o for o in got_ops
                             if o.get("path") not in fixed_paths
                             and not str(o.get("path", "")).startswith(("/share/", "/agent-help/"))]
        ok(not missing_ops_paths, "ROUTE-08 79 操作 path 均落在固定路由清单或动态前缀内", str(missing_ops_paths[:3]))

        # ---- 3. 错误方法矩阵 ----
        bad_method = []
        for n, method, path in routes:
            allowed = ["GET", "POST"] if method == "GET+POST" else (["WS"] if method == "GET(WS)" else [method])
            if method == "GET+POST":
                wrong = "DELETE"
            elif method == "GET(WS)":
                wrong = "POST"
            elif "GET" in allowed:
                wrong = "POST"
            else:
                wrong = "GET"
            s, h, b, raw = http_json(wrong, inst.base + path, body=b"{}" if wrong == "POST" else None,
                                     headers={"Content-Type": "application/json"}, timeout=15)
            if s != 405:
                bad_method.append((n, method, path, wrong, s))
        ok(not bad_method, "ROUTE-09 全部 114 路由错误方法返回 405", json.dumps(bad_method[:12], ensure_ascii=False))

        # ---- 4. 未知路径、动态处理器与穿越拒绝 ----
        h = r.cfg["host"]
        s0, _, _ = raw_http(h, PORT, "GET", "/does-not-exist-xyz")
        ok(s0 == 404, "ROUTE-10 未知路径 404", str(s0))
        for p in ("/webui/../config/full", "/webui/%2e%2e/config/full", "/webui/..%2fconfig/full",
                  "/share/../config.json", "/share/%2e%2e/config.json",
                  "/agent-help/..%2fconfig", "/help/..%2fconfig", "/docs/..%2fconfig"):
            s, _, raw = raw_http(h, PORT, "GET", p)
            ok(s in (400, 403, 404) and b"require_token" not in raw and b"\"boards\"" not in raw,
               f"ROUTE-11 穿越拒绝 {p}", f"status={s} len={len(raw)}")
        s, _, raw = raw_http(h, PORT, "GET", "/share/test.txt")
        ok(s == 200 and raw == b"test-share", "ROUTE-12 D2 /share/<path> 直取", f"status={s} body={raw[:20]!r}")
        for p in ("/agent-help/SER_A", "/agent-help/SER_A/", "/help/SER_A", "/docs/SER_A"):
            s, hh, b, raw = http_json("GET", inst.base + p)
            ok(s == 200 and len(raw) > 100, f"ROUTE-13 动态帮助 {p}", f"status={s} ct={hh.get('Content-Type')} len={len(raw)}")
        for p in ("/agent-help/a/b", "/webui/nope.js"):
            s, _, _ = raw_http(h, PORT, "GET", p)
            ok(s in (400, 404), f"ROUTE-14 动态拒绝 {p}", str(s))

        # ---- 5. 内容类型 / 压缩 / 缓存 / 安全头 ----
        s, hh, raw = raw_http(h, PORT, "GET", "/", {"Accept-Encoding": "gzip"})
        ok(s == 200 and "text/html" in hh.get("Content-Type", "") and "Content-Security-Policy" in hh,
           "ROUTE-15 页面 HTML/CSP", f"ct={hh.get('Content-Type')} csp={'Content-Security-Policy' in hh}")
        s, hh, raw = raw_http(h, PORT, "GET", "/webui/app.js", {"Accept-Encoding": "gzip"})
        ok(s == 200 and "javascript" in hh.get("Content-Type", ""), "ROUTE-16 JS MIME", str(hh.get("Content-Type")))
        notes.append(f"app.js headers: ce={hh.get('Content-Encoding')} cc={hh.get('Cache-Control')} etag={hh.get('ETag')} len={len(raw)}")
        ok(hh.get("Content-Encoding") == "gzip" or bool(hh.get("Cache-Control")), "ROUTE-17 静态资源压缩/缓存头", notes[-1])
        s, hh, _, raw = http_json("GET", inst.base + "/status")
        ok(s == 200 and "application/json" in hh.get("Content-Type", ""), "ROUTE-18 JSON API Content-Type", str(hh.get("Content-Type")))
        s, hh, raw = raw_http(h, PORT, "GET", "/log?board=SER_A")
        ok(s == 200 and "text/plain" in hh.get("Content-Type", ""), "ROUTE-19 /log text/plain", f"s={s} ct={hh.get('Content-Type')}")

        # ---- 6. E-AUTH 鉴权全路由 ----
        ainst.start()
        bad_auth, bad_exempt = [], []
        for n, method, path in routes:
            allowed = ["GET", "POST"] if method == "GET+POST" else (["WS"] if method == "GET(WS)" else [method])
            if path == "/ws/log":
                w = WSClient(h, AUTH_PORT, "/ws/log?board=SER_A&since=0&epoch=0")
                if w.status != 401:
                    bad_auth.append((n, path, "ws", w.status))
                w.close()
                continue
            m = "GET" if "GET" in allowed else "POST"
            exempt = path in EXEMPT
            q = QUERY.get(path, "") if m == "GET" else ""
            if path in ("/", "/webui/app.js") or path in PAGE_PATHS or path in PAGE_ALIASES:
                q = ""
            s, _, _, _ = http_json(m, ainst.base + path + q, body=b"{}" if m == "POST" else None,
                                   headers={"Content-Type": "application/json"}, timeout=10)
            if exempt:
                if s != 200:
                    bad_exempt.append((n, path, s))
            else:
                if s != 401:
                    bad_auth.append((n, m, path + q, s))
        ok(not bad_exempt, "ROUTE-20 require_token 免鉴权页面/health/version 均 200", str(bad_exempt[:6]))
        ok(not bad_auth, "ROUTE-21 require_token=true 其余全部固定路由无 Token 均 401", json.dumps(bad_auth[:12], ensure_ascii=False))
        # 错 token 401 / 正确 token 放行 / query token / 静态资源
        for hdr in ({"Authorization": "Bearer WRONG"}, {"Authorization": "Bearer " + TOK + "x"}):
            s, _, _, _ = http_json("GET", ainst.base + "/status", headers=hdr)
            ok(s == 401, "ROUTE-22 错误 Token 401", f"hdr={hdr} s={s}")
        s, _, _, _ = http_json("GET", ainst.base + "/status?token=" + TOK)
        ok(s == 200, "ROUTE-23 query token 放行", str(s))
        s, _, _, _ = http_json("GET", ainst.base + "/status", headers={"Authorization": "Bearer " + TOK})
        ok(s == 200, "ROUTE-24 Bearer token 放行", str(s))
        s, _, _ = raw_http(h, AUTH_PORT, "GET", "/webui/app.js")
        ok(s == 200, "ROUTE-25 /webui/* 匿名静态可访问", str(s))
        s, _, _ = raw_http(h, AUTH_PORT, "GET", "/share/test.txt")
        ok(s == 401, "ROUTE-26 /share/<path> 匿名 401", str(s))
        w = WSClient(h, AUTH_PORT, "/ws/log?board=SER_A&since=0&epoch=0&token=" + TOK)
        ok(w.status == 101, "ROUTE-27 WS query token 101", str(w.status))
        w.close()
        w = WSClient(h, AUTH_PORT, "/ws/log?board=SER_A&since=0&epoch=0&token=WRONG")
        ok(w.status == 401, "ROUTE-28 WS 错误 token 401", str(w.status))
        w.close()
        # 带正确 token 访问每类错误方法仍返回 405 而非 401
        s, _, _, _ = http_json("DELETE", ainst.base + "/config/full", headers={"Authorization": "Bearer " + TOK})
        ok(s == 405, "ROUTE-29 鉴权通过后错误方法 405", str(s))

        print("NOTE " + " | ".join(notes))
    finally:
        try:
            inst.stop()
        except Exception:
            pass
        try:
            ainst.stop()
        except Exception:
            pass
    print(f"\n===== EXT ROUTE: {'ALL PASS' if not fails else str(len(fails)) + ' FAIL'} =====")
    for f in fails:
        print("FAILED:", f)
    return 0 if not fails else 1


if __name__ == "__main__":
    sys.exit(main())