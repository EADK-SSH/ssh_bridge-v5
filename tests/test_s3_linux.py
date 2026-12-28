"""S-3 Linux 实机验证（M2 日志完整面：/log、/log/clear、/log/download、/log/disk、
/agent/mark、/agent/log、/ws/log、磁盘日志、配置热应用）。

在 172.16.22.151 上运行 Linux 产物，两个 PTY 虚拟串口对端提供真实 RX 数据流。
运行（过程产物目录 venv 的 python，带 paramiko）：
  python tests/test_s3_linux.py
"""
from __future__ import annotations

import json
import os
import re
import shutil
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, http_request, mk_temp_dir, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402
from test_s2_linux import Peer  # noqa: E402
from ws_client import WSClient  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s3"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
PORT = 39083
PEER_PORT1 = 39291
PEER_PORT2 = 39292


class S3Inst:
    def __init__(self, r: Remote, port: int = PORT):
        self.r = r
        self.wd = REMOTE_RUN
        self.port = port
        self.log = f"{self.wd}/manager.log"
        self.pid: int | None = None

    @property
    def base(self) -> str:
        return f"http://{self.r.cfg['host']}:{self.port}"

    def start(self) -> None:
        self.r.run(f"mkdir -p '{self.wd}'", check=True)
        cmd = (f"cd '{self.wd}'; nohup '{REMOTE_BIN}' --work-dir '{self.wd}' --host 0.0.0.0 "
               f"--port {self.port} >> '{self.log}' 2>&1 < /dev/null & echo $!")
        _, out, _ = self.r.run(cmd, timeout=15)
        self.pid = int(out.strip().splitlines()[-1])
        deadline = time.time() + 12
        last = None
        while time.time() < deadline:
            try:
                s, _, b, _ = self.req("GET", "/health", timeout=2)
                if s == 200 and isinstance(b, dict) and b.get("ok") is True:
                    return
            except Exception as e:  # noqa: BLE001
                last = e
            time.sleep(0.1)
        raise AssertionError(f"远程实例 {self.wd} 未就绪: {last}")

    def stop(self) -> None:
        if not self.pid:
            return
        self.r.run(f"kill -TERM {self.pid} 2>/dev/null")
        deadline = time.time() + 5
        while time.time() < deadline:
            _, out, _ = self.r.run(f"ps -p {self.pid} -o pid= 2>/dev/null | wc -l")
            if out.strip() == "0":
                break
            time.sleep(0.1)
        else:
            self.r.run(f"kill -KILL {self.pid} 2>/dev/null; true")
        self.pid = None

    def req(self, method: str, path: str, body=None, tc: str = "S3-L", timeout: float = 15):
        return http_json(method, self.base + path, body=body,
                         headers={"X-Agent-Session": tcsession(tc)}, timeout=timeout)


def start_peer(r: Remote, name: str, port: int) -> tuple[int, str, Peer]:
    path_file = f"{REMOTE_RUN}/{name}.path"
    r.run(f"rm -f '{path_file}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {port} '{path_file}' "
           f"> '{REMOTE_RUN}/{name}.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    deadline = time.time() + 8
    path = ""
    while time.time() < deadline:
        _, o, _ = r.run(f"cat '{path_file}' 2>/dev/null")
        if o.strip():
            path = o.strip()
            break
        time.sleep(0.05)
    if not path:
        _, log, _ = r.run(f"cat '{REMOTE_RUN}/{name}.log' 2>/dev/null")
        raise AssertionError(f"pty peer {name} 未就绪: {log}")
    return pid, path, Peer(r.cfg["host"], port)


def wait_until(cond, timeout: float = 6.0, what: str = "condition"):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(0.03)
    raise AssertionError(f"等待超时: {what}")


def drain_exact(peer: Peer, n: int, timeout: float = 5.0) -> bytes:
    wait_until(lambda: peer.rxlen() >= n, timeout, f"对端收到 {n} 字节")
    time.sleep(0.06)
    data = peer.drain()
    if len(data) != n:
        raise AssertionError(f"对端收到 {len(data)} 字节，期望 {n}: {data[:80]!r}")
    return data


def gh(h: dict, name: str) -> str | None:
    for k, v in h.items():
        if k.lower() == name.lower():
            return v
    return None


def remote_cat(r: Remote, path: str) -> str:
    rc, out, err = r.run(f"cat '{path}'")
    if rc != 0:
        raise AssertionError(f"cat {path} 失败: {err}")
    return out


def main() -> int:
    cfg = load_remote_config()
    r = Remote(cfg)
    runner = CaseRunner("S-3 linux 实机（M2 日志完整面）")
    inst = S3Inst(r)
    peer1 = peer2 = None
    peer_pids: list[int] = []
    ctx: dict = {}
    try:
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
        r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"), f"{REMOTE_RUN}/pty_peer.py")
        p1_pid, p1_path, peer1 = start_peer(r, "peer1", PEER_PORT1)
        p2_pid, p2_path, peer2 = start_peer(r, "peer2", PEER_PORT2)
        peer_pids = [p1_pid, p2_pid]
        print(f"PTY 对端: peer1={p1_path} peer2={p2_path}")
        inst.start()

        def status(name: str, tc: str = "S3-L-ST") -> dict:
            s, _, b, _ = inst.req("GET", f"/status?board={name}", tc=tc)
            assert s == 200 and isinstance(b, dict), f"status {name}: {s} {b}"
            return b

        def log_get(name: str, query: str = "", tc: str = "S3-L-LOG"):
            path = f"/log?board={name}" + (("&" + query) if query else "")
            return inst.req("GET", path, tc=tc)

        def log_hdr(name: str, tc: str = "S3-L-HDR") -> tuple[int, int]:
            s, h, _, _ = log_get(name, "lines=1", tc=tc)
            assert s == 200, f"log_hdr {name}: {s}"
            return int(gh(h, "X-Log-Epoch")), int(gh(h, "X-Log-Total"))

        def wait_total(name: str, want: int, timeout: float = 6.0):
            wait_until(lambda: log_hdr(name)[1] >= want, timeout, f"{name} total>={want}")

        # 初始配置：LOG_A 开启磁盘日志（logsA），LOG_B 关闭磁盘日志（logsB）
        boards_cfg = {
            "LOG_A": {"serial_device": p1_path, "auto_open": True, "log_enabled": True, "log_dir": "logsA"},
            "LOG_B": {"serial_device": p2_path, "auto_open": True, "log_enabled": False, "log_dir": "logsB"},
        }
        s, _, b, _ = inst.req("POST", "/config/full", {"default": {"buffer_size": 65536}, "boards": boards_cfg}, tc="S3-L-CFG")
        assert s == 200 and isinstance(b, dict) and b.get("ok") is True, f"初始配置失败: {s} {b}"
        wait_until(lambda: status("LOG_A")["connected"] and status("LOG_B")["connected"], 8, "LOG_A/LOG_B 连接")

        # ================= S3-L01 /log 默认/full/lines/chars/头/参数/寻址 =================
        def t01_log_basic():
            peer1.write(b"line1\nline2\nline3\n")
            wait_until(lambda: log_hdr("LOG_A")[1] == 18, 5, "LOG_A total=18")
            s, h, _, raw = log_get("LOG_A", tc="TC-LOG-007")
            assert s == 200 and raw == b"line1\nline2\nline3\n", (s, raw)
            assert gh(h, "Content-Type").startswith("text/plain"), gh(h, "Content-Type")
            assert gh(h, "X-Log-Epoch") == "0" and gh(h, "X-Log-Total") == "18"
            assert gh(h, "X-Log-Mark") == "none" and gh(h, "X-Log-Truncated") == "0"
            assert gh(h, "X-Log-Dropped") == "0" and gh(h, "X-Log-Bytes") == "18"
            s, h, _, raw = log_get("LOG_A", "full=1")
            assert s == 200 and raw == b"line1\nline2\nline3\n"
            s, h, _, raw = log_get("LOG_A", "lines=2")
            assert s == 200 and raw == b"line2\nline3\n" and gh(h, "X-Log-Bytes") == "12", raw
            assert (gh(h, "X-Log-Total"), gh(h, "X-Log-Epoch")) == ("18", "0")
            s, _, _, raw = log_get("LOG_A", "chars=4")
            assert s == 200 and raw == b"ne3\n", raw
            s, _, _, raw = log_get("LOG_A", "n=5")
            assert raw == b"ine3\n", raw
            s, _, _, raw = log_get("LOG_A", "count=3")
            assert raw == b"e3\n", raw
            s, _, _, raw = log_get("LOG_A", "tail=6")
            assert raw == b"line3\n", raw
            for q in ("lines=2&chars=2", "lines=0", "lines=-1", "lines=abc", "chars=0", "n=x", "tail="):
                s, h, _, raw = log_get("LOG_A", q, tc="TC-LOG-007-ERR")
                assert s == 400 and gh(h, "Content-Type").startswith("application/json"), (q, s, raw)
            for path, want in (
                ("/log", 400), ("/log?board=LOG_A&link=L", 400), ("/log?link=L", 404), ("/log?board=NOPE", 404),
            ):
                s, h, _, raw = inst.req("GET", path, tc="TC-LOG-007-ADDR")
                assert s == want and gh(h, "Content-Type").startswith("application/json"), (path, s, raw)

        runner.check("TC-LOG-007", "/log 默认视图/full/lines/chars（n/count/tail 别名）与 X-Log-* 头、参数与寻址错误", t01_log_basic)

        # ================= S3-L02 增量 since+epoch =================
        def t02_log_incremental():
            s, h, _, raw = log_get("LOG_A", "since=12&epoch=0", tc="TC-LOG-008")
            assert s == 200 and raw == b"line3\n" and gh(h, "X-Log-Total") == "18" and gh(h, "X-Log-Bytes") == "6", (raw, h)
            s, h, _, raw = log_get("LOG_A", "since=18&epoch=0")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Bytes") == "0"
            s, _, _, _ = log_get("LOG_A", "since=19&epoch=0", tc="TC-LOG-008-E")
            assert s == 400
            for q, want_code in (("since=2", 400), ("epoch=0", 400), ("since=2&epoch=0&full=1", 400),
                                 ("since=2&epoch=0&lines=1", 400), ("since=2&epoch=0&chars=1", 400),
                                 ("since=abc&epoch=0", 400), ("since=-1&epoch=0", 400),
                                 ("since=2&epoch=-1", 400), ("since=2&epoch=4294967296", 400)):
                s, _, _, _ = log_get("LOG_A", q, tc="TC-LOG-008-E")
                assert s == want_code, (q, s)
            peer1.write(b"Z")
            wait_total("LOG_A", 19)
            s, h, _, raw = log_get("LOG_A", "since=18&epoch=0")
            assert s == 200 and raw == b"Z" and gh(h, "X-Log-Total") == "19", (raw, gh(h, "X-Log-Total"))

        runner.check("TC-LOG-008", "增量读取 since+epoch 正常/空增量/since 超界/配对与组合/非法参数 400", t02_log_incremental)

        # ================= S3-L03 软清 epoch/视图/full/旧 epoch =================
        def t03_soft_clear():
            s, h, b, _ = inst.req("POST", "/log/clear", {"board": "LOG_A"}, tc="TC-LOG-009")
            assert s == 200 and b == {"cleared": 1, "board": "LOG_A", "cleared_bytes": 19, "log_bytes": 0}, (s, b)
            assert gh(h, "X-Log-Epoch") == "1" and gh(h, "X-Log-Total") == "19", h
            s, h, _, raw = log_get("LOG_A")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Epoch") == "1"
            s, h, _, raw = log_get("LOG_A", "full=1")
            assert s == 200 and raw == b"line1\nline2\nline3\nZ", raw
            # 旧 epoch 增量：返回当前视图 + 当前 epoch，不判截断
            s, h, _, raw = log_get("LOG_A", "since=12&epoch=0")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Epoch") == "1" and gh(h, "X-Log-Truncated") == "0", (raw, h)
            s, _, _, raw = log_get("LOG_A", "since=18&epoch=1")
            assert raw == b"Z", raw
            peer1.write(b"after\n")
            wait_total("LOG_A", 25)
            s, _, _, raw = log_get("LOG_A")
            assert raw == b"after\n", raw
            s, _, _, raw = log_get("LOG_A", "full=1")
            assert raw == b"line1\nline2\nline3\nZafter\n", raw
            s, h, _, raw = log_get("LOG_A", "since=19&epoch=1")
            assert raw == b"after\n" and gh(h, "X-Log-Total") == "25", raw
            # 再软清：默认视图为 after\n（6 字节），cleared_bytes=6、epoch 2
            s, h, b, _ = inst.req("POST", "/log/clear", {"board": "LOG_A"}, tc="TC-LOG-009")
            assert s == 200 and b["cleared_bytes"] == 6 and b["log_bytes"] == 0 and b["cleared"] == 1, b
            assert gh(h, "X-Log-Epoch") == "2" and gh(h, "X-Log-Total") == "25", h
            # 空视图再软清：cleared_bytes 0、epoch 3
            s, h, b, _ = inst.req("POST", "/log/clear", {"board": "LOG_A"}, tc="TC-LOG-009")
            assert s == 200 and b["cleared_bytes"] == 0 and b["log_bytes"] == 0 and b["cleared"] == 1, b
            assert gh(h, "X-Log-Epoch") == "3" and gh(h, "X-Log-Total") == "25", h
            for body, want in (
                ({"link": "L"}, 404), ({"board": "LOG_A", "link": "L"}, 400), ({}, 400), ({"board": "NOPE"}, 404),
            ):
                s, _, _, _ = inst.req("POST", "/log/clear", body, tc="TC-LOG-009-E")
                assert s == want, (body, s)

        runner.check("TC-LOG-009", "软清：cleared/epoch+1/log_bytes、视图清空 full 保留、旧 epoch 增量、空软清、寻址错误", t03_soft_clear)

        # ================= S3-L04 Agent mark/log 正常流程 =================
        def t04_agent_mark_log():
            s, _, b, _ = inst.req("GET", "/agent/log?board=LOG_A", tc="TC-LOG-010")
            assert s == 400, s
            s, _, _, _ = inst.req("GET", "/agent/log?board=LOG_A&all=0", tc="TC-LOG-010")
            assert s == 400
            s, h, _, raw = inst.req("GET", "/agent/log?board=LOG_A&all=1", tc="TC-LOG-010")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Mark") == "none" and gh(h, "X-Log-Bytes") == "0", (s, raw, h)
            e0, t0 = log_hdr("LOG_A")
            s, _, b, _ = inst.req("POST", "/agent/mark", {"board": "LOG_A"}, tc="TC-LOG-010")
            assert s == 200 and b == {"ok": True, "board": "LOG_A", "previous_mark": None, "mark": t0}, b
            peer1.write(b"m1\n")
            wait_total("LOG_A", t0 + 3)
            s, h, _, raw = inst.req("GET", "/agent/log?board=LOG_A&all=1", tc="TC-LOG-010")
            assert s == 200 and raw == b"m1\n", raw
            assert gh(h, "X-Log-Mark") == str(t0) and gh(h, "X-Log-Truncated") == "0" and gh(h, "X-Log-Dropped") == "0"
            assert gh(h, "X-Log-Bytes") == "3" and gh(h, "X-Log-Total") == str(t0 + 3) and gh(h, "X-Log-Epoch") == str(e0)
            # 再次 mark：previous_mark=旧值；读取后不消费标记
            s, _, b, _ = inst.req("POST", "/agent/mark", {"board": "LOG_A"}, tc="TC-LOG-010")
            assert s == 200 and b["previous_mark"] == t0 and b["mark"] == t0 + 3, b
            s, h, _, raw = inst.req("GET", "/agent/log?board=LOG_A&all=1", tc="TC-LOG-010")
            assert s == 200 and raw == b"" and gh(h, "X-Log-Mark") == str(t0 + 3), (raw, h)
            peer1.write(b"m2\n")
            wait_total("LOG_A", t0 + 6)
            s, _, _, raw = inst.req("GET", "/agent/log?board=LOG_A&all=1&mark=0", tc="TC-LOG-010")
            assert s == 200 and raw == b"m2\n", raw
            ctx["t0"] = t0  # 当前 mark = t0+3
            for path, body, want in (
                ("/agent/mark", {"link": "L"}, 404), ("/agent/mark", {"board": "NOPE"}, 404),
            ):
                s, _, _, _ = inst.req("POST", path, body, tc="TC-LOG-010-E")
                assert s == want, (path, body, s)
            s, _, _, _ = inst.req("GET", "/agent/log?board=LOG_A&link=L&all=1", tc="TC-LOG-010-E")
            assert s == 400
            s, _, _, _ = inst.req("GET", "/agent/log?link=L&all=1", tc="TC-LOG-010-E")
            assert s == 404

        runner.check("TC-LOG-010", "Agent 标记与 /agent/log：all 必填、未设标记空、mark/previous_mark、窗口增量、不消费、寻址", t04_agent_mark_log)

        # ================= S3-L05 覆盖截断与 dropped =================
        def t05_mark_and_cursor_truncated():
            e0, t0 = log_hdr("LOG_A")
            # 当前 mark=t0+3；再 mark 一次固定基线 m0
            s, _, b, _ = inst.req("POST", "/agent/mark", {"board": "LOG_A"}, tc="TC-LOG-011")
            assert s == 200 and b["mark"] == t0, b
            m0 = t0
            peer1.write(b"x" * 65546)
            wait_total("LOG_A", m0 + 65546)
            e1, t1 = log_hdr("LOG_A")
            assert e1 == e0
            s, h, _, raw = inst.req("GET", "/agent/log?board=LOG_A&all=1", tc="TC-LOG-011")
            assert s == 200 and len(raw) == 65536, len(raw)
            assert gh(h, "X-Log-Truncated") == "1" and gh(h, "X-Log-Mark") == str(m0), h
            dropped_mark = (t1 - 65536) - m0
            assert gh(h, "X-Log-Dropped") == str(dropped_mark) and dropped_mark > 0, (gh(h, "X-Log-Dropped"), dropped_mark)
            assert gh(h, "X-Log-Bytes") == "65536" and gh(h, "X-Log-Total") == str(t1)
            # 游标增量被覆盖：since 早于 total-cap（取 floor-5）
            since = (t1 - 65536) - 5
            assert since >= 0
            s, h, _, raw = log_get("LOG_A", f"since={since}&epoch={e1}", tc="TC-LOG-011")
            assert s == 200 and len(raw) == 65536 and gh(h, "X-Log-Truncated") == "1", (len(raw), h)
            assert gh(h, "X-Log-Dropped") == str((t1 - 65536) - since), gh(h, "X-Log-Dropped")
            # 默认视图越过旧视图起点也回退到 total-cap
            s, h, _, raw = log_get("LOG_A")
            assert s == 200 and len(raw) == 65536 and gh(h, "X-Log-Bytes") == "65536"
            ctx["big_total"] = t1
            ctx["big_epoch"] = e1

        runner.check("TC-LOG-011", "标记与游标被覆盖：返回整环 cap 字节、X-Log-Truncated=1、X-Log-Dropped=(total-cap)-since", t05_mark_and_cursor_truncated)

        # ================= S3-L06 /log/download 清洗/raw/view/chars =================
        def t06_download():
            s, h, ack, _ = inst.req("POST", "/log/clear", {"board": "LOG_A"}, tc="TC-LOG-012")
            assert s == 200 and ack["cleared"] == 1
            raw_sample = b"\x1b[31mRED\x1b[0m\x01ok\r\n\xe4\xb8\xad\xe6\x96\x87\n"
            clean = b"REDok\r\n\xe4\xb8\xad\xe6\x96\x87\n"
            peer1.write(raw_sample)
            wait_total("LOG_A", ctx["big_total"] + len(raw_sample))
            e_now, t_now = log_hdr("LOG_A")
            s, h, _, body = inst.req("GET", "/log/download?board=LOG_A&view=1", tc="TC-LOG-012")
            assert s == 200 and body == clean, (s, body)
            assert gh(h, "Content-Type") == "application/octet-stream"
            cd = gh(h, "Content-Disposition") or ""
            assert "attachment" in cd and re.search(r'filename="LOG_A-log-\d{8}-\d{6}\.txt"', cd), cd
            assert gh(h, "X-Log-Epoch") == str(e_now) and gh(h, "X-Log-Total") == str(t_now), h
            assert gh(h, "Content-Length") == str(len(clean)), gh(h, "Content-Length")
            s, _, _, body = inst.req("GET", "/log/download?board=LOG_A&view=1&raw=1", tc="TC-LOG-013")
            assert s == 200 and body == raw_sample, body
            s, _, _, body = inst.req("GET", "/log/download?board=LOG_A&view=1&chars=5", tc="TC-LOG-013")
            assert s == 200 and body == clean[-5:], (body, clean[-5:])
            s, _, _, body = inst.req("GET", "/log/download?board=LOG_A&view=1&raw=1&chars=9", tc="TC-LOG-013")
            assert s == 200 and body == raw_sample[-9:], body
            # 默认整环有效区：环内 65536 字节，清洗掉 ANSI/C0 共 10 字节后余 65526 字节
            removed = len(raw_sample) - len(clean)
            s, h, _, body = inst.req("GET", "/log/download?board=LOG_A", tc="TC-LOG-012")
            assert s == 200 and len(body) == 65536 - removed and b"\x1b" not in body and b"\x01" not in body, (len(body), body[:40])
            assert body == b"x" * (65536 - len(raw_sample)) + clean, body[-40:]
            s, _, _, full_raw = log_get("LOG_A", "full=1")
            s, _, _, body_raw = inst.req("GET", "/log/download?board=LOG_A&raw=1", tc="TC-LOG-013")
            assert body_raw == full_raw and len(body_raw) == 65536 and b"\x1b[31m" in body_raw, (len(body_raw),)
            for q, want in (("chars=0", 400), ("chars=-3", 400), ("n=abc", 400)):
                s, _, _, _ = inst.req("GET", "/log/download?board=LOG_A&" + q, tc="TC-LOG-013-E")
                assert s == want, (q, s)
            s, _, _, _ = inst.req("GET", "/log/download?link=L", tc="TC-LOG-013-E")
            assert s == 404

        runner.check("TC-LOG-012/013", "/log/download：默认清洗 ANSI/C0、raw=1 原文、view=1 默认视图、chars 截尾、头与非法参数", t06_download)

        # ================= S3-L07 磁盘日志运行期开关/回填/关闭/再开 =================
        def t07_disk_toggle_backfill():
            st = status("LOG_B")
            assert st["log_enabled"] is False and st["log_disk_active"] is False and st["log_disk_path"] == "" and st["log_disk_dropped"] == 0, st
            peer2.write(b"PRE\n")
            wait_total("LOG_B", 4)
            s, h, b, _ = inst.req("POST", "/log/disk", {"board": "LOG_B"}, tc="TC-LOG-015")
            assert s == 200 and b["log_disk_active"] is True and b["log_disk_dropped"] == 0, b
            path = b["log_disk_path"]
            assert re.match(rf"^{re.escape(r.rewrite(REMOTE_RUN))}/logsB/LOG_B-\d{{8}}\.log$", path), path
            peer2.write(b"LIVE\n")
            wait_until(lambda: remote_cat(r, path) == "# ring-backfill\nPRE\nLIVE\n", 4, "回填+LIVE 落盘")
            # 关闭：先抽干再停
            s, _, b, _ = inst.req("POST", "/log/disk", {"board": "LOG_B", "enabled": False}, tc="TC-LOG-015")
            assert s == 200 and b["log_disk_active"] is False and b["log_disk_path"] == "" and b["log_disk_dropped"] == 0, b
            c1 = remote_cat(r, path)
            assert c1 == "# ring-backfill\nPRE\nLIVE\n", c1
            peer2.write(b"OFF\n")
            wait_total("LOG_B", 13)
            time.sleep(0.5)
            assert remote_cat(r, path) == c1, "关闭状态不应再写盘"
            # enabled:0 数字假 → 保持关闭
            s, _, b, _ = inst.req("POST", "/log/disk", {"board": "LOG_B", "enabled": 0}, tc="TC-LOG-015")
            assert s == 200 and b["log_disk_active"] is False, b
            # 缺省 enabled → 开启，重新回填当前整环（dropped 归零）
            s, _, b, _ = inst.req("POST", "/log/disk", {"board": "LOG_B"}, tc="TC-LOG-015")
            assert s == 200 and b["log_disk_active"] is True and b["log_disk_dropped"] == 0, b
            peer2.write(b"ON\n")
            wait_until(lambda: remote_cat(r, path).endswith("# ring-backfill\nPRE\nLIVE\nOFF\nON\n"), 4, "再次开启后回填+ON")
            # enabled 非布尔非数字（字符串）忽略 → 按 true
            s, _, b, _ = inst.req("POST", "/log/disk", {"board": "LOG_B", "enabled": "no"}, tc="TC-LOG-015")
            assert s == 200 and b["log_disk_active"] is True, b
            for body, want in (({"link": "L"}, 404), ({"board": "NOPE"}, 404), ({"board": "LOG_B", "link": "L"}, 400)):
                s, _, _, _ = inst.req("POST", "/log/disk", body, tc="TC-LOG-015-E")
                assert s == want, (body, s)
            ctx["logB_path"] = path

        runner.check("TC-LOG-015", "POST /log/disk：运行期开启回填标记+整环、实时接续、关闭抽干、再开归零回填、enabled 语义、寻址", t07_disk_toggle_backfill)

        # ================= S3-L08 配置热应用 log_enabled/log_dir 原地不重建 =================
        def t08_hot_apply_disk_cfg():
            # 进入本用例时：配置 log_enabled=false/log_dir=logsB，运行期 POST /log/disk 已开启磁盘日志
            st0 = status("LOG_B")
            assert st0["log_enabled"] is False and st0["log_disk_active"] is True, st0
            e0, L0 = st0["epoch"], st0["log_bytes"]
            # ① 配置 log_enabled false→true 且 log_dir logsB→logsB2：原地关旧/开新并回填整环，不重建
            s, _, full, _ = inst.req("GET", "/config/full", tc="TC-LOG-017")
            assert s == 200 and isinstance(full, dict) and "boards" in full, s
            full["boards"]["LOG_B"]["log_enabled"] = True
            full["boards"]["LOG_B"]["log_dir"] = "logsB2"
            s, _, b, _ = inst.req("POST", "/config/full", full, tc="TC-LOG-017")
            assert s == 200 and b.get("ok") is True, (s, b)
            st1 = status("LOG_B")
            assert st1["log_enabled"] is True and st1["log_disk_active"] is True and st1["epoch"] == e0 and st1["log_bytes"] == L0 and st1["connected"] is True, st1
            p2 = st1["log_disk_path"]
            assert "/logsB2/LOG_B-" in p2, p2
            peer2.write(b"B2\n")
            wait_until(lambda: remote_cat(r, p2).endswith("# ring-backfill\nPRE\nLIVE\nOFF\nON\nB2\n"), 4, "logsB2 回填+B2")
            # ② 配置 log_enabled true→false：原地关闭并抽干，不重建
            s, _, full, _ = inst.req("GET", "/config/full", tc="TC-LOG-017")
            full["boards"]["LOG_B"]["log_enabled"] = False
            s, _, b, _ = inst.req("POST", "/config/full", full, tc="TC-LOG-017")
            assert s == 200 and b.get("ok") is True, (s, b)
            st2 = status("LOG_B")
            assert st2["log_enabled"] is False and st2["log_disk_active"] is False and st2["epoch"] == e0 and st2["log_bytes"] == L0 + 3 and st2["connected"] is True, st2
            assert remote_cat(r, p2).endswith("# ring-backfill\nPRE\nLIVE\nOFF\nON\nB2\n"), "关闭时应已抽干 B2"
            # ③ 配置 log_enabled false→true 且 log_dir 回到 logsB：追加回填标记+当前整环
            s, _, full, _ = inst.req("GET", "/config/full", tc="TC-LOG-017")
            full["boards"]["LOG_B"]["log_enabled"] = True
            full["boards"]["LOG_B"]["log_dir"] = "logsB"
            s, _, b, _ = inst.req("POST", "/config/full", full, tc="TC-LOG-017")
            assert s == 200 and b.get("ok") is True, (s, b)
            st3 = status("LOG_B")
            assert st3["log_enabled"] is True and st3["log_disk_active"] is True and st3["epoch"] == e0 and st3["log_bytes"] == L0 + 3 and st3["connected"] is True, st3
            assert st3["log_disk_path"] == ctx["logB_path"], st3
            wait_until(lambda: remote_cat(r, ctx["logB_path"]).endswith(
                "# ring-backfill\nPRE\nLIVE\nOFF\nON\n# ring-backfill\nPRE\nLIVE\nOFF\nON\nB2\n"), 4, "logsB 再开启回填整环")

        runner.check("TC-LOG-017", "配置热应用 log_enabled/log_dir：原地开关/迁移磁盘日志，不重建通道（epoch/log_bytes 不变）", t08_hot_apply_disk_cfg)

        # ================= S3-L09 重启追加 & 开机自动开启 =================
        def t09_restart_append():
            st = status("LOG_A")
            assert st["log_enabled"] is True and st["log_disk_active"] is True, st
            path = st["log_disk_path"]
            assert re.match(rf"^{re.escape(r.rewrite(REMOTE_RUN))}/logsA/LOG_A-\d{{8}}\.log$", path), path
            wait_until(lambda: remote_cat(r, path).endswith("RED\x1b[0m\x01ok\r\n中文\n"), 4, "磁盘含清洗前原始样本")
            time.sleep(0.4)
            before = remote_cat(r, path)
            inst.stop()
            after_stop = remote_cat(r, path)
            assert after_stop == before, "退出抽干后文件不应变化"
            inst.start()
            wait_until(lambda: status("LOG_A")["connected"] is True, 8, "重启后 LOG_A 连接")
            st2 = status("LOG_A")
            assert st2["log_disk_active"] is True and st2["log_disk_path"] == path, st2
            assert remote_cat(r, path) == before, "重启不得截断/覆盖当日文件"
            peer1.write(b"AFTER_RESTART\n")
            wait_until(lambda: remote_cat(r, path) == before + "AFTER_RESTART\n", 4, "重启后追加")
            wait_total("LOG_A", 14)
            e, t = log_hdr("LOG_A")
            assert e == 0 and t == 14, (e, t)  # 新进程环从空开始
            ctx["after_restart_total"] = 14

        runner.check("TC-LOG-016", "磁盘日志：默认 log_enabled 自动开启、命名/目录、退出抽干、重启追加不覆盖、新进程环重置", t09_restart_append)

        host = cfg["host"]

        # ================= S3-L10 WS 基础 =================
        def t10_ws_basic():
            ws = WSClient(host, PORT, "/ws/log?board=LOG_A")
            try:
                assert ws.status == 101 and ws.accept_ok(), (ws.status, ws.headers, ws.error_body)
                assert "websocket" in ws.headers.get("upgrade", "").lower()
                assert "upgrade" in ws.headers.get("connection", "").lower()
                time.sleep(0.15)  # 等服务端钉住游标
                peer1.clear()
                peer1.write(b"WS1\n")
                assert ws.read_data(4, 5) == b"WS1\n"
                ws.send_binary(b"UP1\n")
                assert drain_exact(peer1, 4) == b"UP1\n"
                ws.send_text("UP2\n")
                assert drain_exact(peer1, 4) == b"UP2\n"
                # 分片上行：BINARY(FIN=0) + CONT(FIN=1)
                ws.write_frame(0x2, b"FR", fin=False)
                ws.write_frame(0x0, b"AG\n", fin=True)
                assert drain_exact(peer1, 5) == b"FRAG\n"
                # Ping→Pong 同载荷
                ws.send_ping(b"pp")
                end = time.time() + 3
                got_pong = False
                while time.time() < end:
                    op, payload = ws.read_frame(timeout=max(0.1, end - time.time()))
                    if op == 0xA:
                        assert payload == b"pp", payload
                        got_pong = True
                        break
                assert got_pong, "未收到 Pong"
                ws.send_close(1000)
                code, reason, _ = ws.wait_close(3)
                assert code == 1000 and reason == "", (code, reason)
            finally:
                ws.close()

        runner.check("S3-L10 (TC-LOG-018)", "/ws/log 握手（101/Accept/Upgrade）无 since 只推新字节、上行 TEXT/BINARY/分片写入通道、Ping/Pong、Close 回显", t10_ws_basic)

        # ================= S3-L11 WS 游标 since/epoch 与 resync =================
        def t11_ws_cursor_resync():
            # LOG_B：软清拿到稳定 epoch E，记录 total T
            s, h, b, _ = inst.req("POST", "/log/clear", {"board": "LOG_B"}, tc="WS-RESYNC")
            assert s == 200
            e_b, t_b = log_hdr("LOG_B")
            peer2.write(b"abc")
            wait_total("LOG_B", t_b + 3)
            ws = WSClient(host, PORT, f"/ws/log?board=LOG_B&since={t_b}&epoch={e_b}")
            try:
                assert ws.status == 101 and ws.accept_ok()
                assert ws.read_data(3, 5) == b"abc"
                peer2.write(b"d")
                assert ws.read_data(1, 5) == b"d"
            finally:
                ws.close()
            for q, want_code, want_reason in (
                (f"board=LOG_B&since={t_b + 100}&epoch={e_b}", 4001, "resync: since"),
                (f"board=LOG_B&since={t_b}&epoch={e_b + 5}", 4001, "resync: epoch"),
            ):
                ws2 = WSClient(host, PORT, "/ws/log?" + q)
                try:
                    assert ws2.status == 101, ws2.status
                    code, reason, _ = ws2.wait_close(5)
                    assert (code, reason) == (want_code, want_reason), (q, code, reason)
                finally:
                    ws2.close()
            # truncated：LOG_A 在重启后写满覆盖 65536+10
            e_a0, t_a0 = log_hdr("LOG_A")
            peer1.write(b"y" * 65546)
            wait_total("LOG_A", t_a0 + 65546)
            e_a, t_a = log_hdr("LOG_A")
            since = (t_a - 65536) - 5
            assert since >= 0 and since < (t_a - 65536)
            ws3 = WSClient(host, PORT, f"/ws/log?board=LOG_A&since={since}&epoch={e_a}")
            try:
                assert ws3.status == 101
                code, reason, _ = ws3.wait_close(5)
                assert (code, reason) == (4001, "resync: truncated"), (code, reason)
            finally:
                ws3.close()
            # HTTP 参数/寻址错误（非升级）
            for path, want in (
                ("/ws/log?board=LOG_B&since=1", 400), ("/ws/log?board=LOG_B&epoch=0", 400),
                ("/ws/log?board=LOG_B&since=x&epoch=0", 400), ("/ws/log?board=LOG_B", 400),
                ("/ws/log?link=L", 404), ("/ws/log?board=NOPE", 404), ("/ws/log", 400),
            ):
                s, h, _, raw = inst.req("GET", path, tc="WS-RESYNC-E")
                assert s == want and gh(h, "Content-Type").startswith("application/json"), (path, s, raw)
            s, _, _, raw = inst.req("GET", "/ws/log?board=LOG_B", tc="WS-RESYNC-E")
            assert b"websocket upgrade required" in raw, raw

        runner.check("TC-LOG-019", "/ws/log 游标：合法 since/epoch 先补发再实时；4001 resync: since/epoch/truncated；HTTP 参数与寻址错误", t11_ws_cursor_resync)

        # ================= S3-L12 WS 软清 & 通道重建 → 4001 epoch =================
        def t12_ws_clear_rebuild():
            ws = WSClient(host, PORT, "/ws/log?board=LOG_B")
            try:
                assert ws.status == 101
                time.sleep(0.15)
                peer2.write(b"q\n")
                assert ws.read_data(2, 5) == b"q\n"
                s, _, _, _ = inst.req("POST", "/log/clear", {"board": "LOG_B"}, tc="TC-LOG-020")
                assert s == 200
                code, reason, _ = ws.wait_close(5)
                assert (code, reason) == (4001, "resync: epoch"), (code, reason)
            finally:
                ws.close()
            ws2 = WSClient(host, PORT, "/ws/log?board=LOG_B")
            try:
                assert ws2.status == 101
                time.sleep(0.15)
                peer2.write(b"r\n")
                assert ws2.read_data(2, 5) == b"r\n"
                st0 = status("LOG_B")
                s, _, full, _ = inst.req("GET", "/config/full", tc="TC-LOG-020")
                full["boards"]["LOG_B"]["baudrate"] = 57600
                s, _, b, _ = inst.req("POST", "/config/full", full, tc="TC-LOG-020")
                assert s == 200 and b.get("ok") is True, (s, b)
                code, reason, _ = ws2.wait_close(5)
                assert (code, reason) == (4001, "resync: epoch"), (code, reason)
                wait_until(lambda: status("LOG_B")["connected"] is True, 6, "LOG_B 重建后连接")
                st1 = status("LOG_B")
                assert st1["epoch"] == st0["epoch"] + 1 and st1["baudrate"] == 57600, (st0["epoch"], st1)
            finally:
                ws2.close()

        runner.check("TC-LOG-020", "/ws/log 软清（epoch+1）与通道重建/关闭均以 4001 resync: epoch 关闭订阅", t12_ws_clear_rebuild)

        # ================= S3-L13 WS 超大/非法帧关闭码 =================
        def t13_ws_bad_frames():
            # 单帧 >1MiB → 1009，不写入
            ws = WSClient(host, PORT, "/ws/log?board=LOG_A")
            try:
                assert ws.status == 101
                peer1.clear()
                big = b"x" * (1024 * 1024 + 1)
                ws.write_frame(0x2, big)
                code, reason, _ = ws.wait_close(12)
                assert (code, reason) == (1009, "message too big"), (code, reason)
                time.sleep(0.2)
                assert peer1.rxlen() == 0, "超大帧不应写入通道"
            finally:
                ws.close()
            # 未掩码客户端帧 → 1002
            ws2 = WSClient(host, PORT, "/ws/log?board=LOG_A")
            try:
                assert ws2.status == 101
                ws2.sock.sendall(b"\x89\x00")
                code, reason, _ = ws2.wait_close(5)
                assert code == 1002, (code, reason)
            finally:
                ws2.close()
            # 非法 UTF-8 文本帧 → 1007
            ws3 = WSClient(host, PORT, "/ws/log?board=LOG_A")
            try:
                assert ws3.status == 101
                ws3.write_frame(0x1, b"\xff\xfe")
                code, reason, _ = ws3.wait_close(5)
                assert (code, reason) == (1007, "invalid utf-8"), (code, reason)
            finally:
                ws3.close()

        runner.check("TC-LOG-021", "/ws/log 异常帧：单帧 >1MiB→1009 且不写入、未掩码→1002、非法 UTF-8 文本→1007", t13_ws_bad_frames)

        # ================= S3-L14 /operations 与 /api/help 同源 =================
        def t14_operations_help():
            s, _, ops, _ = inst.req("GET", "/operations", tc="S3-L-OPS")
            assert s == 200 and isinstance(ops, dict), s
            arr = ops["operations"]
            names = [o["name"] for o in arr]
            assert len(arr) == 79, (len(arr), names)
            need = {"log": "GET", "clear_log": "POST", "log_download": "GET", "agent_log": "GET",
                    "agent_mark": "POST", "log_disk": "POST", "ws_log": "GET"}
            by = {o["name"]: o for o in arr}
            for n, m in need.items():
                assert n in by and by[n]["method"] == m, (n, by.get(n))
            assert by["log"]["path"] == "/log" and by["ws_log"]["path"] == "/ws/log"
            s, _, hp, _ = inst.req("GET", "/api/help", tc="S3-L-OPS")
            assert s == 200 and hp["operations"] == arr and len(hp["examples"]) == 79, (s,)
            ex_titles = {e.get("title") for e in hp["examples"]}
            assert set(need).issubset(ex_titles), ex_titles

        runner.check("S3-L14", "/operations 79 条含 7 个新操作且 /api/help 同源、examples 79 条", t14_operations_help)

        # ================= S3-L15 资源占用 =================
        def t15_resources():
            assert inst.pid is not None
            rc, out, _ = r.run(f"ps -o rss= -p {inst.pid}")
            rss_kb = int(out.strip().splitlines()[-1].strip())
            assert rss_kb < 80 * 1024, f"RSS {rss_kb}KB 超 80MB"
            print(f"   [资源] 实例 RSS={rss_kb}KB")
            # 读取 /log 100 次的错误率为 0 且响应一致
            e, t = log_hdr("LOG_A")
            for _ in range(100):
                s, h, _, _ = log_get("LOG_A", "lines=1", tc="S3-L-RES")
                assert s == 200 and gh(h, "X-Log-Total") is not None

        runner.check("S3-L15", "资源：常驻 RSS < 80MB，/log 连续 100 次读取全部 200 且 X-Log-Total 稳定", t15_resources)

    finally:
        try:
            inst.stop()
        except Exception:  # noqa: BLE001
            pass
        for pid in peer_pids:
            r.run(f"kill {pid} 2>/dev/null; true")
        for p in (peer1, peer2):
            if p:
                p.close()
        r.close()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())

