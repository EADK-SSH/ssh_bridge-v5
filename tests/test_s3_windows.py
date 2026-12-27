"""S-3 Windows 本机验证（M2 日志完整面）。

不触碰开发板串口 COM7(kede-hi3095)/COM35(zk-hi3095)：只用不存在的 COM250/COM251/COM252，
Windows 侧无真实 RX 注入（数据面/推送由 Linux PTY 实机覆盖），本机验证 HTTP 契约、磁盘日志、
配置热应用、WebSocket 握手与关闭码、重启追加。
运行：py -3 tests/test_s3_windows.py
"""
from __future__ import annotations

import json
import os
import re
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, Manager, ensure_exe, free_port, http_request, mk_temp_dir, tcsession  # noqa: E402
from ws_client import WSClient  # noqa: E402


def gh(h: dict, name: str) -> str | None:
    for k, v in h.items():
        if k.lower() == name.lower():
            return v
    return None


def wait_until(cond, timeout: float = 5.0, what: str = "condition"):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(0.03)
    raise AssertionError(f"等待超时: {what}")


def make_req(base: str):
    def req(method: str, path: str, body=None, tc: str = "S3-W"):
        data = None
        headers = {"X-Agent-Session": tcsession(tc)}
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            headers["Content-Type"] = "application/json"
        st, hd, raw = http_request(method, base + path, body=data, headers=headers, timeout=10)
        parsed = None
        try:
            parsed = json.loads(raw.decode("utf-8")) if raw else None
        except Exception:  # noqa: BLE001
            parsed = None
        return st, hd, parsed, raw
    return req


def main() -> int:
    exe = ensure_exe()
    runner = CaseRunner("S-3 windows 本机（M2 日志完整面）")
    port = free_port()
    wd = mk_temp_dir("sbv5-s3-win-")
    blocker = os.path.join(wd, "blocker")
    with open(blocker, "w", encoding="utf-8") as f:
        f.write("x")
    m = Manager(exe=exe, work_dir=wd, port=port, host="127.0.0.1")
    req = None
    try:
        m.start()
        base = m.base_url
        req = make_req(base)
        cfg = {
            "default": {"buffer_size": 65536},
            "boards": {
                "WIN_A": {"serial_device": "COM250", "auto_open": False, "enable": True,
                          "log_enabled": True, "log_dir": "logsA"},
                "WIN_B": {"serial_device": "COM251", "auto_open": False, "enable": True,
                          "log_enabled": False, "log_dir": "logsB"},
                "WIN_BAD": {"serial_device": "COM252", "auto_open": False, "enable": True,
                            "log_enabled": True, "log_dir": os.path.join(blocker, "sub")},
            },
        }
        s, _, b, _ = req("POST", "/config/full", cfg, tc="S3-W-CFG")
        assert s == 200 and b.get("ok") is True, (s, b)

        def status(name: str) -> dict:
            s, _, b, _ = req("GET", f"/status?board={name}", tc="S3-W-ST")
            assert s == 200 and isinstance(b, dict), (name, s, b)
            return b

        # ---------- S3-W01 operations/help ----------
        def w01_ops():
            s, _, ops, _ = req("GET", "/operations", tc="S3-W01")
            assert s == 200 and isinstance(ops, dict)
            arr = ops["operations"]
            names = [o["name"] for o in arr]
            assert len(arr) == 74, (len(arr), names)
            need = {"log", "clear_log", "log_download", "agent_log", "agent_mark", "log_disk", "ws_log"}
            assert need.issubset(set(names)), names
            s, _, hp, _ = req("GET", "/api/help", tc="S3-W01")
            assert s == 200 and hp["operations"] == arr and len(hp["examples"]) == 74
            titles = {e.get("title") for e in hp["examples"]}
            assert need.issubset(titles), titles

        runner.check("S3-W01", "/operations 74 条含 7 个新操作，/api/help 同源 examples 74", w01_ops)

        # ---------- S3-W02 状态字段与默认开启磁盘日志 ----------
        def w02_status_disk_fields():
            st = status("WIN_A")
            assert st["log_enabled"] is True and st["log_disk_active"] is True, st
            p = st["log_disk_path"]
            assert re.match(rf"^{re.escape(wd)}\\logsA\\WIN_A-\d{{8}}\.log$".replace("\\\\", "\\\\"), p), p
            assert st["log_disk_dropped"] == 0
            assert os.path.isfile(p), p
            stb = status("WIN_B")
            assert stb["log_enabled"] is False and stb["log_disk_active"] is False and stb["log_disk_path"] == "", stb
            stbad = status("WIN_BAD")
            assert stbad["log_enabled"] is True and stbad["log_disk_active"] is False, stbad

        runner.check("S3-W02", "/status：WIN_A 默认 log_enabled 自动开启磁盘日志（logsA 目录、路径存在），WIN_B/WIN_BAD 未启用", w02_status_disk_fields)

        # ---------- S3-W03 /log 空环契约/参数矩阵/寻址 ----------
        def w03_log_basic_and_errors():
            s, h, _, raw = req("GET", "/log?board=WIN_A", tc="S3-W03")
            assert s == 200 and raw == b""
            assert gh(h, "Content-Type").startswith("text/plain")
            assert gh(h, "X-Log-Epoch") == "0" and gh(h, "X-Log-Total") == "0" and gh(h, "X-Log-Mark") == "none"
            assert gh(h, "X-Log-Truncated") == "0" and gh(h, "X-Log-Dropped") == "0" and gh(h, "X-Log-Bytes") == "0"
            # /write 是 TX，不进 RX 日志环
            s, _, b, _ = req("POST", "/write", {"board": "WIN_A", "data": "abc\n"}, tc="S3-W03")
            assert s == 202 and b.get("queued") is True
            s, h, _, raw = req("GET", "/log?board=WIN_A", tc="S3-W03")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Total") == "0"
            for q in ("full=1", "lines=1", "chars=1", "lines=2&chars=2", "lines=0", "lines=-1", "chars=0", "n=x", "lines=abc"):
                s, h, _, raw = req("GET", "/log?board=WIN_A&" + q, tc="S3-W03-E")
                want = 400 if ("lines=2&chars=2" in q or "=0" in q or "=-1" in q or "=x" in q or "=abc" in q) else 200
                assert s == want, (q, s, raw)
                if s == 400:
                    assert gh(h, "Content-Type").startswith("application/json")
            for q, want in (("since=1", 400), ("epoch=0", 400), ("since=abc&epoch=0", 400),
                            ("since=1&epoch=0&full=1", 400), ("since=1&epoch=0&lines=1", 400),
                            ("since=1&epoch=0&chars=1", 400)):
                s, _, _, _ = req("GET", "/log?board=WIN_A&" + q, tc="S3-W03-E")
                assert s == want, (q, s)
            s, _, _, _ = req("GET", "/log?board=WIN_A&since=1&epoch=0", tc="S3-W03-E")
            assert s == 400
            for path, want in (("/log", 400), ("/log?board=WIN_A&link=L", 400), ("/log?link=L", 404), ("/log?board=NOPE", 404)):
                s, h, _, _ = req("GET", path, tc="S3-W03-A")
                assert s == want and gh(h, "Content-Type").startswith("application/json"), (path, s)

        runner.check("S3-W03", "/log 空环默认/full/lines/chars 契约与 X-Log-* 头；/write 为 TX 不进环；参数/寻址错误矩阵", w03_log_basic_and_errors)

        # ---------- S3-W04 软清/增量/Agent mark/log ----------
        def w04_clear_mark_agent():
            s, h, _, raw = req("GET", "/log?board=WIN_A&since=0&epoch=0", tc="S3-W04")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Total") == "0"
            s, h, b, _ = req("POST", "/log/clear", {"board": "WIN_A"}, tc="S3-W04")
            assert s == 200 and b == {"cleared": 1, "board": "WIN_A", "cleared_bytes": 0, "log_bytes": 0}, b
            assert gh(h, "X-Log-Epoch") == "1" and gh(h, "X-Log-Total") == "0"
            s, h, _, raw = req("GET", "/log?board=WIN_A&since=0&epoch=0", tc="S3-W04")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Epoch") == "1" and gh(h, "X-Log-Truncated") == "0"
            for body, want in (({"link": "L"}, 400), ({"board": "WIN_A", "link": "L"}, 400), ({}, 400), ({"board": "NOPE"}, 404)):
                s, _, _, _ = req("POST", "/log/clear", body, tc="S3-W04-E")
                assert s == want, (body, s)
            # Agent mark：空环 total=0
            s, _, b, _ = req("POST", "/agent/mark", {"board": "WIN_A"}, tc="S3-W04")
            assert s == 200 and b == {"ok": True, "board": "WIN_A", "previous_mark": None, "mark": 0}, b
            s, h, _, raw = req("GET", "/log?board=WIN_A", tc="S3-W04")
            assert gh(h, "X-Log-Mark") == "0", h
            s, h, _, raw = req("GET", "/agent/log?board=WIN_A&all=1", tc="S3-W04")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Mark") == "0" and gh(h, "X-Log-Truncated") == "0" and gh(h, "X-Log-Dropped") == "0"
            s, _, b, _ = req("POST", "/agent/mark", {"board": "WIN_A"}, tc="S3-W04")
            assert b == {"ok": True, "board": "WIN_A", "previous_mark": 0, "mark": 0}, b
            for q, want in (("", 400), ("&all=0", 400), ("&all=1&mark=0", 200)):
                s, _, _, _ = req("GET", "/agent/log?board=WIN_A" + q, tc="S3-W04-E")
                assert s == want, (q, s)
            for body, want in (({"link": "L"}, 400), ({"board": "NOPE"}, 404)):
                s, _, _, _ = req("POST", "/agent/mark", body, tc="S3-W04-E")
                assert s == want, (body, s)
            s, _, _, _ = req("GET", "/agent/log?board=WIN_A&link=L&all=1", tc="S3-W04-E")
            assert s == 400
            s, _, _, _ = req("GET", "/agent/log?link=L&all=1", tc="S3-W04-E")
            assert s == 404

        runner.check("S3-W04", "软清 epoch/cleared/log_bytes、旧 epoch 增量；Agent mark/log 空环流程与寻址", w04_clear_mark_agent)

        # ---------- S3-W05 /log/download 空环/参数/头 ----------
        def w05_download_empty():
            s, h, _, body = req("GET", "/log/download?board=WIN_A", tc="S3-W05")
            assert s == 200 and body == b""
            assert gh(h, "Content-Type") == "application/octet-stream"
            cd = gh(h, "Content-Disposition") or ""
            assert "attachment" in cd and re.search(r'filename="WIN_A-log-\d{8}-\d{6}\.txt"', cd), cd
            assert gh(h, "X-Log-Epoch") == "1" and gh(h, "X-Log-Total") == "0"
            assert gh(h, "Content-Length") == "0"
            for q, want in (("raw=1", 200), ("view=1", 200), ("chars=5", 200), ("chars=0", 400), ("n=abc", 400)):
                s, _, _, _ = req("GET", "/log/download?board=WIN_A&" + q, tc="S3-W05")
                assert s == want, (q, s)
            s, _, _, _ = req("GET", "/log/download?link=L", tc="S3-W05-E")
            assert s == 404
            s, _, _, _ = req("GET", "/log/download", tc="S3-W05-E")
            assert s == 400

        runner.check("S3-W05", "/log/download 空环响应、Content-Type/Disposition/X-Log-* 头与参数/寻址", w05_download_empty)

        # ---------- S3-W06 /log/disk 开关/回填/失败/热应用 ----------
        def w06_disk_toggle_hot_apply():
            s, _, b, _ = req("POST", "/log/disk", {"board": "WIN_B"}, tc="S3-W06")
            assert s == 200 and b["log_disk_active"] is True, b
            p = b["log_disk_path"]
            assert re.match(rf"^{re.escape(wd)}\\logsB\\WIN_B-\d{{8}}\.log$", p), p
            assert os.path.isfile(p)
            s, _, b, _ = req("POST", "/log/disk", {"board": "WIN_B", "enabled": False}, tc="S3-W06")
            assert s == 200 and b["log_disk_active"] is False and b["log_disk_path"] == "" and b["log_disk_dropped"] == 0, b
            with open(p, "rb") as f:
                assert f.read() == b"# ring-backfill\n", "空环开启应只写回填标记"
            s, _, b, _ = req("POST", "/log/disk", {"board": "WIN_B", "enabled": 0}, tc="S3-W06")
            assert s == 200 and b["log_disk_active"] is False
            s, _, b, _ = req("POST", "/log/disk", {"board": "WIN_B", "enabled": "no"}, tc="S3-W06")
            assert s == 200 and b["log_disk_active"] is True, b
            s, _, b, _ = req("POST", "/log/disk", {"board": "WIN_B", "enabled": False}, tc="S3-W06")
            assert s == 200 and b["log_disk_active"] is False
            # 目录不可用 → 400 固定文案且状态不变
            s, _, b, raw = req("POST", "/log/disk", {"board": "WIN_BAD"}, tc="S3-W06")
            assert s == 400 and b"log disk toggle failed: log_dir empty or cannot open" in raw, (s, raw)
            assert status("WIN_BAD")["log_disk_active"] is False
            for body, want in (({"link": "L"}, 400), ({"board": "NOPE"}, 404), ({"board": "WIN_B", "link": "L"}, 400)):
                s, _, _, _ = req("POST", "/log/disk", body, tc="S3-W06-E")
                assert s == want, (body, s)
            # 热应用 log_enabled/log_dir：不重建、不清环
            st0 = status("WIN_B")
            e0, L0, ep0 = st0["epoch"], st0["log_bytes"], st0["log_disk_path"]
            s, _, full, _ = req("GET", "/config/full", tc="S3-W06")
            full["boards"]["WIN_B"]["log_enabled"] = True
            full["boards"]["WIN_B"]["log_dir"] = "logsB2"
            s, _, b, _ = req("POST", "/config/full", full, tc="S3-W06")
            assert s == 200 and b.get("ok") is True, (s, b)
            st1 = status("WIN_B")
            assert st1["log_disk_active"] is True and st1["epoch"] == e0 and st1["log_bytes"] == L0, st1
            assert "\\logsB2\\" in st1["log_disk_path"] and st1["log_disk_path"] != ep0, st1
            assert os.path.isfile(st1["log_disk_path"])
            s, _, full, _ = req("GET", "/config/full", tc="S3-W06")
            full["boards"]["WIN_B"]["log_enabled"] = False
            s, _, b, _ = req("POST", "/config/full", full, tc="S3-W06")
            st2 = status("WIN_B")
            assert st2["log_disk_active"] is False and st2["epoch"] == e0 and st2["log_bytes"] == L0, st2

        runner.check("S3-W06", "POST /log/disk 开关/空环回填标记/失败固定文案/寻址；配置热应用 log_enabled/log_dir 原地不重建", w06_disk_toggle_hot_apply)

        # ---------- S3-W07 WebSocket 握手/参数/关闭码（Windows） ----------
        def w07_ws_windows():
            for path, want in (("/ws/log?board=WIN_A", 400), ("/ws/log?board=WIN_A&since=1", 400),
                               ("/ws/log?board=WIN_A&epoch=0", 400), ("/ws/log?board=WIN_A&since=x&epoch=0", 400),
                               ("/ws/log?link=L", 404), ("/ws/log?board=NOPE", 404), ("/ws/log", 400)):
                s, h, _, raw = req("GET", path, tc="S3-W07-E")
                assert s == want and gh(h, "Content-Type").startswith("application/json"), (path, s, raw)
            s, _, _, raw = req("GET", "/ws/log?board=WIN_A", tc="S3-W07-E")
            assert b"websocket upgrade required" in raw
            # 合法握手 + Ping/Pong + 客户端 Close 回显 1000
            ws = WSClient("127.0.0.1", port, "/ws/log?board=WIN_A")
            try:
                assert ws.status == 101 and ws.accept_ok(), (ws.status, ws.headers, ws.error_body)
                ws.send_ping(b"win")
                op, payload = ws.read_frame(timeout=3)
                assert op == 0xA and payload == b"win", (op, payload)
                ws.send_close(1000)
                code, reason, _ = ws.wait_close(3)
                assert code == 1000 and reason == "", (code, reason)
            finally:
                ws.close()
            # since>total → 4001 resync: since；epoch 不符 → 4001 resync: epoch
            for q, want_code, want_reason in (
                ("board=WIN_A&since=5&epoch=1", 4001, "resync: since"),
                ("board=WIN_A&since=0&epoch=9", 4001, "resync: epoch"),
            ):
                ws2 = WSClient("127.0.0.1", port, "/ws/log?" + q)
                try:
                    assert ws2.status == 101, ws2.status
                    code, reason, _ = ws2.wait_close(3)
                    assert (code, reason) == (want_code, want_reason), (q, code, reason)
                finally:
                    ws2.close()
            # 单帧 >1MiB → 1009
            ws3 = WSClient("127.0.0.1", port, "/ws/log?board=WIN_A")
            try:
                assert ws3.status == 101
                ws3.write_frame(0x2, b"x" * (1024 * 1024 + 1))
                code, reason, _ = ws3.wait_close(8)
                assert (code, reason) == (1009, "message too big"), (code, reason)
            finally:
                ws3.close()

        runner.check("S3-W07", "/ws/log Windows：HTTP 参数/寻址错误、101 握手 Accept、Ping/Pong、Close 1000 回显、4001 since/epoch、1009 超大帧", w07_ws_windows)

        # ---------- S3-W08 重启磁盘日志不截断 ----------
        def w08_restart_append():
            st = status("WIN_A")
            p = st["log_disk_path"]
            assert os.path.isfile(p)
            time.sleep(0.3)
            with open(p, "rb") as f:
                before = f.read()
            m.stop()
            with open(p, "rb") as f:
                assert f.read() == before, "停止后文件不应变化"
            m.start()
            st2 = status("WIN_A")
            assert st2["log_disk_active"] is True and st2["log_disk_path"] == p, st2
            with open(p, "rb") as f:
                assert f.read() == before, "重启不得截断/覆盖当日文件"
            assert st2["epoch"] == 0 and st2["log_bytes"] == 0, st2

        runner.check("S3-W08", "重启后磁盘日志文件保持追加不截断、自动重新开启、环从空开始", w08_restart_append)

    finally:
        m.cleanup()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())

