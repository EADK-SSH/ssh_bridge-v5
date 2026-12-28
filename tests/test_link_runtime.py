"""SSH Link 全链路验收（Linux 远机 / Windows 本机均可运行）。

运行：
  Windows: venv\\Scripts\\python.exe tests\\test_link_runtime.py
  Linux  : venv\\Scripts\\python.exe tests\\test_link_runtime.py --linux
"""
from __future__ import annotations

import json
import os
import re
import socket
import sys
import threading
import time
import urllib.parse
import uuid

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, Manager, free_port, http_json, tcsession  # noqa: E402

SSH_HOST = os.environ.get("SBV5_LINK_SSH_HOST", "172.16.22.151")
SSH_PORT = int(os.environ.get("SBV5_LINK_SSH_PORT", "22"))
# 专用非 root 账号：测试机 PAM faillock 配置 deny=3 even_deny_root，
# 故意用错密码测试认证失败时绝不能打锁 root（否则后续正确登录被 PAM 拒绝 60s）。
SSH_USER = os.environ.get("SBV5_LINK_SSH_USER", "sbv5test")
SSH_PASS = os.environ.get("SBV5_LINK_SSH_PASS", "Sbv5Test!2026")
SSH_ROOT_PASS = os.environ.get("SBV5_LINK_SSH_ROOT_PASS", "Ncti2023")


def reset_faillock():
    """清掉测试账号的 PAM 失败记录（在 Link 目标机上用独立 root 会话执行）。"""
    try:
        import paramiko
        c = paramiko.SSHClient()
        c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
        c.connect(SSH_HOST, SSH_PORT, "root", SSH_ROOT_PASS, timeout=5)
        _, out, err = c.exec_command(f"faillock --user {SSH_USER} --reset")
        out.read()
        e = err.read().decode("utf-8", "replace").strip()
        c.close()
        if e and "not found" not in e.lower():
            print(f"WARN reset_faillock: {e}")
    except Exception as e:  # noqa: BLE001
        print(f"WARN reset_faillock: {e}")


def gh(h, k):
    for kk, vv in (h or {}).items():
        if kk.lower() == k.lower():
            return vv
    return ""


def wait_until(cond, timeout=8.0, what="condition", step=0.05):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(step)
    raise AssertionError(f"等待超时: {what}")


def strip_ansi(s: str) -> str:
    return re.sub(r"\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07]*(?:\x07|\x1b\\)|\x1b[=>]", "", s)


def run_suite(req, raw_get, close_fn, runner: CaseRunner, tag: str, base_url: str):
    """req(method, path, body=None, sid=None) -> (status, headers, parsed, raw);
    raw_get(path) -> (status, headers, bytes)."""

    state = {}
    reset_faillock()

    def log_text(name="LIVE"):
        s, h, raw = raw_get(f"/log?link={name}")
        assert s == 200, (s, raw[:200])
        return raw.decode("utf-8", "replace")

    def wait_log(sub, name="LIVE", timeout=8.0):
        end = time.time() + timeout
        last = ""
        while time.time() < end:
            last = log_text(name)
            if sub in last:
                return last
            time.sleep(0.08)
        raise AssertionError(f"日志未出现 {sub!r}: {last[-500:]}")

    def wait_connected(name="LIVE", want=True, timeout=12.0):
        last = {}

        def cond():
            nonlocal last
            s, _, b, _ = req("GET", f"/status?link={name}")
            last = b if isinstance(b, dict) else {"raw": b, "s": s}
            return s == 200 and bool(last.get("connected")) is want and bool(last.get("running"))
        end = time.time() + timeout
        while time.time() < end:
            if cond():
                return last
            time.sleep(0.1)
        raise AssertionError(f"等待超时: {name} connected={want} last={last}")

    def set_link(name, **kw):
        s, _, full, _ = req("GET", "/config/full")
        assert s == 200 and isinstance(full, dict), (s, full)
        ent = {"target_host": SSH_HOST, "target_port": SSH_PORT, "target_username": SSH_USER,
               "target_password": SSH_PASS, "auto_open": True}
        ent.update(kw)
        ssh = dict(full.get("ssh") or {})
        ssh[name] = ent
        full["ssh"] = ssh
        s2, _, res, _ = req("POST", "/config/full", full)
        assert s2 == 200 and res.get("ok") is True, (s2, res)

    # ---------------- 1. 配置/自动连接/状态/统计 ----------------
    def c01_connect_status():
        set_link("LIVE", width=80, height=24, keepalive=5)
        st = wait_connected("LIVE")
        assert st.get("channel_type") == "link" and st.get("type") == "ssh", st
        assert st.get("target_host") == SSH_HOST and st.get("target_port") == SSH_PORT, st
        assert st.get("target_username") == SSH_USER and st.get("term") == "xterm", st
        assert st.get("width") == 80 and st.get("height") == 24, st
        assert "last_shell_error" in st and "reconnect_count" in st and "next_retry_ms" in st, st
        assert "agent_lock" in st, st
        s, _, allst, _ = req("GET", "/status")
        assert s == 200 and "LIVE" in allst.get("boards", []), allst
        br = [b for b in allst.get("bridges", []) if b.get("name") == "LIVE"]
        assert len(br) == 1 and br[0].get("channel_type") == "link", allst.get("bridges")
        s, _, stats, _ = req("GET", "/channel/stats?link=LIVE")
        assert s == 200 and stats.get("channel_type") == "link" and stats.get("type") == "ssh", stats
        assert stats.get("serial") is None and isinstance(stats.get("ssh"), dict), stats
        assert "auth_failures" in stats["ssh"] and "keepalive_failures" in stats["ssh"], stats
        assert stats.get("ok") is True and stats.get("tx_bytes", -1) >= 0 and stats.get("rx_bytes", -1) >= 0, stats
        # 串口专属接口对 link 名（作为 board）仍按 serial channel required
        s, _, eb, _ = req("POST", "/serial/lines", {"board": "LIVE", "dtr": True})
        assert s == 400 and eb.get("error") == "serial channel required", (s, eb)
        # 未知 link 404
        for method, path, body in (("GET", "/status?link=NOPE", None), ("GET", "/log?link=NOPE", None),
                                    ("GET", "/channel/stats?link=NOPE", None),
                                    ("POST", "/command", {"link": "NOPE", "command": "x"})):
            s, _, b, _ = req(method, path, body)
            assert s == 404 and (b or {}).get("error") == "channel not found", (method, path, s, b)
        state["epoch0"] = st.get("epoch", 0)

    # ---------------- 2. command / command_block / write / 日志面 ----------------
    def c02_data_plane_log():
        marker = "LINK_CMD_" + uuid.uuid4().hex[:8]
        s, _, b, _ = req("POST", "/command", {"link": "LIVE", "command": f"echo {marker}"})
        assert s == 202 and b.get("queued") is True and b.get("board") == "LIVE" and "pending_commands" in b, (s, b)
        wait_until(lambda: log_text().count(marker) >= 2, 6, "命令回显与输出各出现一次")
        text = log_text()
        assert text.count(marker) >= 2, f"命令回显+输出应各一次: {text.count(marker)}"
        marker2 = "LINK_CB_" + uuid.uuid4().hex[:8]
        s, _, cb, _ = req("POST", "/command_block", {"link": "LIVE", "command": f"echo {marker2}", "timeout": 1.5})
        assert s == 200 and cb.get("board") == "LIVE" and cb.get("command") == f"echo {marker2}", (s, cb)
        assert marker2 in cb.get("output", ""), cb
        # raw=true 与自动换行：/command 固定 \n，已带 \n 不重复追加
        marker3 = "LINK_RAW_" + uuid.uuid4().hex[:8]
        s, _, b, _ = req("POST", "/command", {"link": "LIVE", "command": f"echo {marker3}\n", "raw": True})
        assert s == 202, (s, b)
        wait_log(marker3)
        # 连续两条命令各只执行一次，不串行粘连
        m4, m5 = "LINK_A_" + uuid.uuid4().hex[:6], "LINK_B_" + uuid.uuid4().hex[:6]
        assert req("POST", "/write", {"link": "LIVE", "data": f"echo {m4}\n"})[0] == 202
        assert req("POST", "/write", {"link": "LIVE", "base64": "QQ"})[0] == 400
        hexcmd = f"echo {m5}\n".encode().hex()
        assert req("POST", "/write", {"link": "LIVE", "hex": hexcmd})[0] == 202
        wait_log(m5)
        text = log_text()
        assert m4 in text and m5 in text, "write 命令未执行"
        # 日志头/增量/since+epoch
        s, h, raw = raw_get("/log?link=LIVE")
        assert s == 200 and gh(h, "X-Log-Epoch").isdigit() and gh(h, "X-Log-Total").isdigit(), h
        total, epoch = int(gh(h, "X-Log-Total")), int(gh(h, "X-Log-Epoch"))
        assert total >= len(raw), (total, len(raw))
        since = total
        s, _, b, _ = req("POST", "/command", {"link": "LIVE", "command": "echo LINK_TAIL_7788"})
        assert s == 202
        wait_until(lambda: len(raw_get(f"/log?link=LIVE&since={since}&epoch={epoch}")[2]) > 0, 6, "增量日志")
        s2, h2, raw2 = raw_get(f"/log?link=LIVE&since={since}&epoch={epoch}")
        assert s2 == 200 and b"LINK_TAIL_7788" in raw2, raw2
        # 下载响应头
        s, h, raw = raw_get("/log/download?link=LIVE")
        assert s == 200 and b"LINK_TAIL_7788" in raw and "attachment" in gh(h, "Content-Disposition").lower(), (s, h, raw[:100])
        # 磁盘日志状态
        s, _, d, _ = req("POST", "/log/disk", {"link": "LIVE", "enabled": True})
        assert s == 200 and isinstance(d, dict) and "log_disk_active" in d, (s, d)
        # agent mark + /agent/log
        s, _, b, _ = req("POST", "/agent/mark", {"link": "LIVE"})
        assert s == 200, (s, b)
        m6 = "LINK_AGENTLOG_" + uuid.uuid4().hex[:6]
        assert req("POST", "/command", {"link": "LIVE", "command": f"echo {m6}"})[0] == 202
        wait_log(m6)
        s, h, raw = raw_get("/agent/log?link=LIVE&all=1")
        assert s == 200 and m6.encode() in raw and gh(h, "X-Log-Mark") != "", (s, h, raw[:200])
        # 软清：epoch 递增、环内容清空
        ep0 = int(gh(raw_get("/log?link=LIVE")[1], "X-Log-Epoch"))
        s, _, b, _ = req("POST", "/log/clear", {"link": "LIVE"})
        assert s == 200, (s, b)
        s, h, raw = raw_get("/log?link=LIVE")
        ep1 = int(gh(h, "X-Log-Epoch"))
        assert ep1 == ep0 + 1, (ep0, ep1)
        assert len(raw) <= 200, f"软清后不应保留旧日志: {raw[:200]!r}"

    # ---------------- 3. resize + stty size + timestamp 13 列 ----------------
    def c03_resize_timestamp():
        def stty_size():
            s, _, cb, _ = req("POST", "/command_block", {"link": "LIVE", "command": "stty size", "timeout": 1.2})
            assert s == 200, (s, cb)
            out = strip_ansi(cb.get("output", "")).replace("\r", "")
            # 更稳妥：匹配 "33 101" 形式（输出行）
            nums = re.findall(r"(?m)^(?:\[[0-9:.]+\]\s*)*(\d+)\s+(\d+)\s*$", out)
            assert nums, f"stty size 输出未找到: {out[-400:]!r}"
            return int(nums[-1][0]), int(nums[-1][1])

        s, _, st, _ = req("POST", "/resize", {"link": "LIVE", "cols": 101, "rows": 33})
        assert s == 200 and st.get("width") == 101 and st.get("height") == 33, (s, st)
        r, c = stty_size()
        assert (r, c) == (33, 101), (r, c)
        # 开启时间戳不改变现有 PTY 尺寸
        s, _, st, _ = req("POST", "/channel/configure", {"link": "LIVE", "timestamp": True})
        assert s == 200 and st.get("timestamp") is True and st.get("width") == 101 and st.get("height") == 33, (s, st)
        r, c = stty_size()
        assert (r, c) == (33, 101), (r, c)
        # 开启时间戳后 /resize：cols-13
        s, _, st, _ = req("POST", "/resize", {"link": "LIVE", "cols": 101, "rows": 33})
        assert s == 200 and st.get("width") == 88 and st.get("height") == 33, (s, st)
        r, c = stty_size()
        assert (r, c) == (33, 88), (r, c)
        # 时间戳下限 20 列
        s, _, st, _ = req("POST", "/resize", {"link": "LIVE", "cols": 30, "rows": 12})
        assert s == 200 and st.get("width") == 20 and st.get("height") == 12, (s, st)
        r, c = stty_size()
        assert (r, c) == (12, 20), (r, c)
        # 夹紧上限 500/300
        s, _, st, _ = req("POST", "/resize", {"link": "LIVE", "cols": 9999, "rows": 9999})
        assert s == 200 and st.get("width") == 487 and st.get("height") == 300, (s, st)
        # /channel/configure width/height 是实际 PTY 尺寸，不再扣 13；校验 20–500/5–300
        s, _, st, _ = req("POST", "/channel/configure", {"link": "LIVE", "width": 122, "height": 37})
        assert s == 200 and st.get("width") == 122 and st.get("height") == 37 and st.get("timestamp") is True, (s, st)
        r, c = stty_size()
        assert (r, c) == (37, 122), (r, c)
        for bad in ({"width": 10}, {"width": 501}, {"height": 4}, {"height": 301}, {"width": "x"},
                    {"height": 24.5}, {"encoding": "bad"}, {"connect_timeout": 0.01},
                    {"connect_timeout": 3601}, {"keepalive": -1}, {"keepalive": 86401}, {"term": ""}):
            body = {"link": "LIVE"}
            body.update(bad)
            s, _, eb, _ = req("POST", "/channel/configure", body)
            assert s == 400, (bad, s, eb)
        # 关闭时间戳 + 还原 resize 100x30
        s, _, st, _ = req("POST", "/channel/configure", {"link": "LIVE", "timestamp": False})
        assert s == 200 and st.get("timestamp") is False and st.get("width") == 122, (s, st)
        s, _, st, _ = req("POST", "/resize", {"link": "LIVE", "cols": 100, "rows": 30})
        assert s == 200 and st.get("width") == 100 and st.get("height") == 30, (s, st)
        r, c = stty_size()
        assert (r, c) == (30, 100), (r, c)
        # 参数校验
        for body in ({"link": "LIVE", "cols": 0, "rows": 24}, {"link": "LIVE", "cols": 80},
                     {"link": "LIVE", "cols": "x", "rows": 24}):
            s, _, eb, _ = req("POST", "/resize", body)
            assert s == 400, (body, s, eb)
        # 非持久化 timestamp 不写盘；persist:true 只写 timestamp/target_username/target_password/encoding
        s, _, full, _ = req("GET", "/config/full")
        before = dict(full["ssh"]["LIVE"])
        s, _, st, _ = req("POST", "/channel/configure", {"link": "LIVE", "timestamp": True, "width": 133, "height": 44,
                                                          "persist": True})
        assert s == 200 and st.get("timestamp") is True, (s, st)
        s, _, full, _ = req("GET", "/config/full")
        after = full["ssh"]["LIVE"]
        assert after.get("timestamp") is True and after.get("encoding") == "utf-8", after
        assert after.get("target_username") == SSH_USER and after.get("target_password") == SSH_PASS, after
        assert after.get("width") == before.get("width") and after.get("height") == before.get("height"), (
            "persist 不应写 width/height", before, after)
        # 还原运行期 timestamp 并刷新 PTY
        assert req("POST", "/channel/configure", {"link": "LIVE", "timestamp": False})[0] == 200
        assert req("POST", "/resize", {"link": "LIVE", "cols": 100, "rows": 30})[0] == 200

    # ---------------- 4. /agent/probe、/agent/state、exec、wait、expect、send_keys ----------------
    def c04_agent_control():
        s, _, pr, _ = req("GET", "/agent/probe?link=LIVE")
        assert s == 200 and pr.get("channel_type") == "link" and pr.get("type") == "ssh", (s, pr)
        assert pr.get("connected") is True and pr.get("state") in ("shell", "unknown"), pr
        assert pr.get("board") == "LIVE" or pr.get("name") == "LIVE", pr
        s, _, st, _ = req("GET", "/agent/state?link=LIVE")
        assert s == 200 and st.get("board") == "LIVE", (s, st)
        s, _, allst, _ = req("GET", "/agent/state")
        assert s == 200 and any(x.get("board") == "LIVE" for x in allst.get("channels", [])), allst
        # /agent/exec
        sid = tcsession("link-exec")
        s, _, ex, _ = req("POST", "/agent/exec", {"link": "LIVE", "command": "echo EXEC_LINK_OK", "timeout": 5}, sid=sid)
        assert s == 200 and ex.get("timed_out") is False and "EXEC_LINK_OK" in ex.get("output", ""), (s, ex)
        assert ex.get("board") == "LIVE", ex
        # /wait text mode（先发命令再等；/wait 不写通道）
        m = "WAIT_LINK_" + uuid.uuid4().hex[:6]
        th = threading.Thread(target=lambda: req("POST", "/command", {"link": "LIVE", "command": f"sleep 0.4; echo {m}"}))
        th.start()
        th.join()
        s, _, w, _ = req("POST", "/wait", {"link": "LIVE", "mode": "text", "pattern": m, "timeout_ms": 4000})
        assert s == 200 and w.get("matched") is True and w.get("timed_out") is False, (s, w)
        # /expect 两步：等提示符后发送 echo、再等输出
        m2 = "EXP_LINK_" + uuid.uuid4().hex[:6]
        s, _, ex, _ = req("POST", "/expect", {"link": "LIVE", "timeout_ms": 6000, "steps": [
            {"wait": {"mode": "state", "target": "shell", "timeout_ms": 3000},
             "send": {"text": f"echo {m2}\n"}},
            {"wait": {"mode": "text", "pattern": m2, "timeout_ms": 3000}},
        ]}, timeout=10)
        assert s == 200 and ex.get("ok") is True and ex.get("completed_steps") == 2, (s, ex)
        # /send_keys 字面文本+回车
        m3 = "KEY_LINK_" + uuid.uuid4().hex[:6]
        s, _, kb, _ = req("POST", "/send_keys", {"link": "LIVE", "keys": f"echo {m3}<enter>"})
        assert s == 200, (s, kb)
        wait_log(m3)

    # ---------------- 5. Agent 锁与 423 ----------------
    def c05_lock():
        sid_a, sid_b = tcsession("lk-a"), tcsession("lk-b")
        s, _, lk, _ = req("POST", "/lock", {"link": "LIVE", "ttl_ms": 30000}, sid=sid_a)
        assert s == 200 and lk.get("held") is True and lk.get("board") == "LIVE", (s, lk)
        try:
            s, _, st, _ = req("GET", "/status?link=LIVE")
            assert isinstance(st.get("agent_lock"), dict) and st["agent_lock"].get("session_id") == sid_a, st.get("agent_lock")
            s, _, eb, _ = req("POST", "/command", {"link": "LIVE", "command": "echo blocked"}, sid=sid_b)
            assert s == 423 and eb.get("error") == "agent_lock", (s, eb)
            s, _, eb, _ = req("POST", "/send_file", {"link": "LIVE", "hex": "41", "protocol": "raw"}, sid=sid_b)
            assert s == 423, (s, eb)
            s, _, b, _ = req("POST", "/write", {"link": "LIVE", "data": "echo NO_SID_WRITE_OK\n"})
            assert s == 202, (s, b)
            wait_log("NO_SID_WRITE_OK")
            s, _, b, _ = req("POST", "/write", {"link": "LIVE", "data": "echo blocked\n"}, sid=sid_b)
            assert s == 423, (s, b)
            s, _, r, _ = req("POST", "/resize", {"link": "LIVE", "cols": 100, "rows": 30}, sid=sid_b)
            assert s == 200, (s, r)
            s, _, r, _ = req("POST", "/unlock", {"link": "LIVE"}, sid=sid_b)
            assert s == 423, (s, r)
        finally:
            req("POST", "/unlock", {"link": "LIVE"}, sid=sid_a)
        s, _, r, _ = req("POST", "/unlock", {"link": "LIVE"}, sid=sid_a)
        assert s == 200 and r.get("held") is False, (s, r)
        s, _, r, _ = req("POST", "/command", {"link": "LIVE", "command": "echo after_unlock"}, sid=sid_b)
        assert s == 202, (s, r)

    # ---------------- 6. 凭据错误/重建/持久化 ----------------
    def c06_auth_and_rebuild():
        # /channel/configure 运行期改错密码 -> 重建 epoch+1、新环空、auth_failures≥1、不狂刷重试
        s, _, st0, _ = req("GET", "/status?link=LIVE")
        ep0 = st0.get("epoch", 0)
        s, _, st, _ = req("POST", "/channel/configure", {"link": "LIVE", "target_password": "WRONG_PASSWORD_XYZ"})
        assert s == 200, (s, st)
        assert st.get("epoch") == ep0 + 1 and st.get("log_bytes", 0) <= 200, (ep0, st)
        assert st.get("connected") is False, st
        end = time.time() + 6
        auth = 0
        while time.time() < end:
            s, _, st, _ = req("GET", "/status?link=LIVE")
            auth = st.get("auth_failures", 0)
            if auth >= 1:
                break
            time.sleep(0.1)
        assert auth >= 1, st
        # 认证失败退避 ≥10s：2.2 秒内不应连续刷多次
        time.sleep(2.2)
        s, _, st2, _ = req("GET", "/status?link=LIVE")
        assert st2.get("auth_failures", 0) == auth, ("auth 重试过于频繁", auth, st2.get("auth_failures"), st2)
        assert st2.get("connected") is False and st2.get("next_retry_ms", 0) > 0, st2
        s, _, stats, _ = req("GET", "/channel/stats?link=LIVE")
        assert stats.get("ssh", {}).get("auth_failures", 0) >= 1, stats
        # 清掉本阶段故意失败留下的 PAM 计数，再恢复正确密码（重建 epoch+2、连接恢复）
        reset_faillock()
        s, _, st, _ = req("POST", "/channel/configure", {"link": "LIVE", "target_password": SSH_PASS})
        assert s == 200 and st.get("epoch") == ep0 + 2, (ep0, st)
        st = wait_connected("LIVE", True, 10)
        assert st.get("auth_failures", 0) == 0, st
        # 持久化重建：persist:true 写 target_password，/config 中同步，且不重复重建
        s, _, st, _ = req("POST", "/channel/configure", {"link": "LIVE", "target_password": "WRONG2", "persist": True})
        assert s == 200 and st.get("epoch") == ep0 + 3, st
        s, _, full, _ = req("GET", "/config/full")
        assert full["ssh"]["LIVE"]["target_password"] == "WRONG2", full["ssh"]["LIVE"]
        s, _, stc, _ = req("GET", "/status?link=LIVE")
        assert stc.get("epoch") == ep0 + 3, stc
        # 用 /link/configure 恢复密码（空串不改）
        s, _, r, _ = req("POST", "/link/configure", {"link": "LIVE", "target_password": ""})
        assert s == 200 and r.get("ok") is True, (s, r)
        s, _, full, _ = req("GET", "/config/full")
        assert full["ssh"]["LIVE"]["target_password"] == "WRONG2", full["ssh"]["LIVE"]
        reset_faillock()
        s, _, r, _ = req("POST", "/link/configure", {"link": "LIVE", "target_password": SSH_PASS})
        assert s == 200 and r.get("ok") is True and r.get("applied") == "surgical" and r.get("reload") is False, (s, r)
        st = wait_connected("LIVE", True, 10)
        assert st.get("epoch") == ep0 + 4, st
        # 仅 timestamp 变化不重建、不清环（生成一些日志后切换）
        s, _, r, _ = req("POST", "/command_block", {"link": "LIVE", "command": "echo KEEP_RING_MARK", "timeout": 1.0})
        assert r.get("output", "").count("KEEP_RING_MARK") >= 1, r
        s, _, r, _ = req("POST", "/link/configure", {"link": "LIVE", "timestamp": True})
        assert s == 200, (s, r)
        s, _, st, _ = req("GET", "/status?link=LIVE")
        assert st.get("epoch") == ep0 + 4 and st.get("timestamp") is True, st
        assert "KEEP_RING_MARK" in log_text(), "仅 timestamp 配置不应清环"
        assert req("POST", "/link/configure", {"link": "LIVE", "timestamp": False})[0] == 200
        # 初始错误密码（auto_open true）：auth_failures、不频繁重连、修复后连接
        set_link("BADAUTH", target_password="DEFINITELY_WRONG")
        end = time.time() + 6
        badst = {}
        while time.time() < end:
            s, _, badst, _ = req("GET", "/status?link=BADAUTH")
            if badst.get("auth_failures", 0) >= 1:
                break
            time.sleep(0.1)
        assert badst.get("auth_failures", 0) >= 1 and badst.get("connected") is False, badst
        time.sleep(1.5)
        s, _, st2, _ = req("GET", "/status?link=BADAUTH")
        assert st2.get("auth_failures", 0) == badst.get("auth_failures", 0), ("初始错误密码重试过快", badst, st2)
        # /link/configure 改回正确密码 → 重建 epoch+1 并连接
        reset_faillock()
        s, _, r, _ = req("POST", "/link/configure", {"link": "BADAUTH", "target_password": SSH_PASS})
        assert s == 200, (s, r)
        stb = wait_connected("BADAUTH", True, 10)
        assert stb.get("epoch", 0) >= 1 and stb.get("auth_failures", 0) == 0, stb

    # ---------------- 7. /reconnect 与 shell 被杀后自动重连 ----------------
    def c07_reconnect():
        s, _, st0, _ = req("GET", "/status?link=LIVE")
        rc0 = st0.get("reconnect_count", 0)
        ep0 = st0.get("epoch", 0)
        # 主动 /reconnect
        s, _, st, _ = req("POST", "/reconnect", {"link": "LIVE"})
        assert s == 200, (s, st)
        st = wait_connected("LIVE", True, 8)
        wait_until(lambda: req("GET", "/status?link=LIVE")[2].get("reconnect_count", 0) > rc0, 5, "reconnect_count")
        assert st.get("epoch") == ep0, st
        # 远端 shell 自杀 -> 读端断线 -> 自动重连；日志环保留（不重建）
        keeper = "RING_KEEP_" + uuid.uuid4().hex[:8]
        assert req("POST", "/command_block", {"link": "LIVE", "command": f"echo {keeper}", "timeout": 1.0})[0] == 200
        s, _, stx, _ = req("GET", "/status?link=LIVE")
        rc1 = stx.get("reconnect_count", 0)
        assert req("POST", "/command", {"link": "LIVE", "command": "kill -9 $$"})[0] == 202
        # 等待重连计数增加且再次连通
        wait_until(lambda: req("GET", "/status?link=LIVE")[2].get("reconnect_count", 0) > rc1 or
                   not req("GET", "/status?link=LIVE")[2].get("connected"), 3, "检测断线/重连")
        st = wait_connected("LIVE", True, 10)
        wait_until(lambda: req("GET", "/status?link=LIVE")[2].get("reconnect_count", 0) > rc1, 8, "自动重连计数")
        st = req("GET", "/status?link=LIVE")[2]
        assert st.get("epoch") == ep0, "重连不应重建清环"
        assert keeper in log_text(), "重连后历史环应保留"
        # 重连后能执行命令
        s, _, cb, _ = req("POST", "/command_block", {"link": "LIVE", "command": "echo AFTER_RECONNECT_OK", "timeout": 1.5})
        assert s == 200 and "AFTER_RECONNECT_OK" in cb.get("output", ""), (s, cb)

    # ---------------- 8. auto_open=false + 现场启用 + 排队消费 ----------------
    def c08_auto_open_false():
        set_link("OFFLINK", auto_open=False, width=90, height=26)
        time.sleep(0.4)
        s, _, st, _ = req("GET", "/status?link=OFFLINK")
        assert s == 200 and st.get("connected") is False and st.get("want_open") is False, st
        m = "OFF_QUEUED_" + uuid.uuid4().hex[:6]
        s, _, b, _ = req("POST", "/command", {"link": "OFFLINK", "command": f"echo {m}"})
        # enabled Link 未 auto_open 时允许入队（异步语义）
        assert s in (202, 503), (s, b)
        s, _, st2, _ = req("POST", "/reconnect", {"link": "OFFLINK"})
        assert s == 200 and st2.get("connected") is True, (s, st2)
        if s == 202:
            end = time.time() + 6
            seen = False
            while time.time() < end:
                if m in raw_get("/log?link=OFFLINK")[2].decode("utf-8", "replace"):
                    seen = True
                    break
                time.sleep(0.1)
            assert seen, "reconnect 后应消费离线期间排队的命令"
        s, _, st3, _ = req("POST", "/resize", {"link": "OFFLINK", "cols": 90, "rows": 26})
        assert s == 200 and st3.get("connected") is True, (s, st3)

    # ---------------- 9. /send_file raw over Link + /actions ----------------
    def c09_sendfile_actions():
        fpath = "/tmp/sbv5_link_raw_" + uuid.uuid4().hex[:6] + ".txt"
        m = "RAW_SF_" + uuid.uuid4().hex[:8]
        payload = f"cat > {fpath} <<'EOF'\n{m}\nline2\nEOF\n"
        s, _, b, _ = req("POST", "/send_file", {"link": "LIVE", "protocol": "raw",
                                                "base64": __import__("base64").b64encode(payload.encode()).decode()})
        assert s == 200 and b.get("ok") is True and b.get("board") == "LIVE" and b.get("protocol") == "raw", (s, b)
        s, _, cb, _ = req("POST", "/command_block", {"link": "LIVE", "command": f"cat {fpath}; rm -f {fpath}", "timeout": 1.5})
        assert s == 200 and m in cb.get("output", "") and "line2" in cb.get("output", ""), (s, cb)
        # 按钮：给 Link 设置 commands 按钮并执行
        btn_mark = "BTN_LINK_" + uuid.uuid4().hex[:6]
        s, _, rb, _ = req("POST", "/boards", {"op": "set_buttons", "name": "LIVE", "buttons": [
            {"id": "pinglink", "label": "Ping Link", "backend": "commands",
             "commands": [f"echo {btn_mark}"], "delay_ms": 150}]})
        assert s == 200 and rb.get("ok") is True, (s, rb)
        s, _, acts, _ = req("GET", "/actions?link=LIVE")
        assert s == 200 and any(x.get("id") == "pinglink" for x in acts.get("buttons", [])), (s, acts)
        s, _, ar, _ = req("POST", "/action", {"link": "LIVE", "id": "pinglink"})
        assert s == 200 and ar.get("ok") is True, (s, ar)
        wait_log(btn_mark)

    # ---------------- 10. WebSocket /ws/log?link= ----------------
    def c10_ws():
        # 用原始 socket 连接管理端，验证 /ws/log?link=LIVE 升级 101 并收到后续日志
        base = base_url
        hostport = base.split("//", 1)[1]
        host, port_s = hostport.split(":")
        sk = socket.create_connection((host, int(port_s)), timeout=5)
        try:
            key = "dGhlIHNhbXBsZSBub25jZQ=="
            reqs = (f"GET /ws/log?link=LIVE HTTP/1.1\r\nHost: {hostport}\r\nUpgrade: websocket\r\n"
                    f"Connection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n")
            sk.sendall(reqs.encode())
            buf = b""
            end = time.time() + 4
            while b"\r\n\r\n" not in buf and time.time() < end:
                buf += sk.recv(4096)
            assert b"101 Switching Protocols" in buf, buf[:200]
            m = "WS_LINK_" + uuid.uuid4().hex[:8]
            assert req("POST", "/command", {"link": "LIVE", "command": f"echo {m}"})[0] == 202
            got = buf
            sk.settimeout(0.5)
            end = time.time() + 6
            while m.encode() not in got and time.time() < end:
                try:
                    chunk = sk.recv(4096)
                    if not chunk:
                        break
                    got += chunk
                except socket.timeout:
                    pass
            assert m.encode() in got, f"WS 未收到日志: {got[-300:]!r}"
        finally:
            sk.close()

    cases = [
        (f"{tag}-L01", "Link 配置/自动连接/状态与统计/未知 404/串口接口拒绝", c01_connect_status),
        (f"{tag}-L02", "/command//command_block//write（hex/base64）/日志/增量/下载/磁盘/mark/软清", c02_data_plane_log),
        (f"{tag}-L03", "/resize 与 stty size 联动、时间戳扣 13 下限 20、channel/configure 校验与持久化边界", c03_resize_timestamp),
        (f"{tag}-L04", "/agent/probe、/agent/state、/agent/exec、/wait、/expect、/send_keys 支持 Link", c04_agent_control),
        (f"{tag}-L05", "Agent 锁对 Link 的 423 拦截与无 SID write/resize 豁免", c05_lock),
        (f"{tag}-L06", "凭据错误计数与退避、重建 epoch+1/新环空、persist 边界、/link/configure 热重建", c06_auth_and_rebuild),
        (f"{tag}-L07", "/reconnect 与远端 shell 退出自动重连、环保留", c07_reconnect),
        (f"{tag}-L08", "auto_open=false 状态与 /reconnect 启用、离线排队命令消费", c08_auto_open_false),
        (f"{tag}-L09", "/send_file raw over Link、/actions 按钮配置与执行", c09_sendfile_actions),
        (f"{tag}-L10", "/ws/log?link= 升级 101 并推送二进制日志", c10_ws),
    ]
    for cid, desc, fn in cases:
        runner.check(cid, desc, fn)


def main() -> int:
    linux = "--linux" in sys.argv
    if linux:
        from remote import Remote, load_remote_config
        from test_s9_linux import RemoteInst
        r = Remote(load_remote_config())
        wd = "/root/ssh-bridge-v5_work/run-link"
        inst = RemoteInst(r, wd, port=39095)
        inst.stop()
        inst.start()
        tag = "LINK-L"
        runner = CaseRunner(f"SSH Link Linux 实机（{tag}）")

        def req(method, path, body=None, sid=None, timeout=60):
            return inst.req(method, path, body, sid=sid, timeout=timeout)

        def raw_get(path):
            s, h, _, raw = inst.req("GET", path)
            return s, h, raw
        state_base = f"http://{r.cfg['host']}:{inst.port}"
        run_suite(req, raw_get, inst.stop, runner, tag, state_base)
        inst.stop()
    else:
        runner = CaseRunner("SSH Link Windows 本机")
        port = free_port()
        mgr = Manager(port=port, host="127.0.0.1")
        mgr.start()
        try:
            def req(method, path, body=None, sid=None, timeout=60):
                h = {}
                if sid:
                    h["X-Agent-Session"] = sid
                return http_json(method, mgr.base_url + path, body=body, headers=h, timeout=timeout)

            def raw_get(path):
                s, h, _, raw = http_json("GET", mgr.base_url + path, timeout=60)
                return s, h, raw
            run_suite(req, raw_get, mgr.stop, runner, "LINK-W", mgr.base_url)
        finally:
            mgr.stop()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())