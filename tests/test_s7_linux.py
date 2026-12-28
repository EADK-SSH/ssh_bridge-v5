"""S-7 Linux 实机验证（M6 设备控制面：按钮 / 继电器 / Lua 与 DSL 脚本）。

运行：..\\ssh-bridge-v5_work\\venv\\Scripts\\python.exe tests\\test_s7_linux.py
"""
from __future__ import annotations

import json
import os
import socket
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s7"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
HTTP_PORT = 39087
P1, P2, PR = 39511, 39512, 39513
LOCK_SID = "tc-S7-owner-12345678"


class Inst:
    def __init__(self, r: Remote):
        self.r = r
        self.wd = f"{REMOTE_RUN}/wd"
        self.port = HTTP_PORT
        self.log = f"{self.wd}/manager.log"
        self.pid = None

    @property
    def base(self):
        return f"http://{self.r.cfg['host']}:{self.port}"

    def start(self):
        self.r.run(f"mkdir -p '{self.wd}'", check=True)
        cmd = (f"cd '{self.wd}'; nohup '{REMOTE_BIN}' --work-dir '{self.wd}' --host 0.0.0.0 "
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
        _, log, _ = self.r.run(f"tail -5 '{self.log}'")
        raise AssertionError(f"manager 未就绪: {log}")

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

    def req(self, method, path, body=None, sid=None, timeout=30):
        h = {}
        if sid:
            h["X-Agent-Session"] = sid
        return http_json(method, self.base + path, body=body, headers=h, timeout=timeout)


class PeerLine:
    def __init__(self, host, port):
        self.sock = socket.create_connection((host, port), timeout=8)
        self.f = self.sock.makefile("rwb")
        self.lock = threading.Lock()

    def call(self, **req):
        with self.lock:
            self.f.write((json.dumps(req) + "\n").encode())
            self.f.flush()
            line = self.f.readline()
            if not line:
                raise RuntimeError("pty peer closed")
            return json.loads(line.decode())

    def drain(self) -> bytes:
        return bytes.fromhex(self.call(op="drain").get("hex", ""))

    def rxlen(self) -> int:
        return int(self.call(op="rxlen").get("len", 0))

    def write(self, data: bytes):
        r = self.call(op="write", hex=data.hex())
        if not r.get("ok"):
            raise AssertionError("peer write failed")

    def clear(self):
        self.call(op="clear")

    def close(self):
        try:
            self.sock.close()
        except OSError:
            pass


def wait_until(cond, timeout=5.0, what="condition", step=0.02):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(step)
    raise AssertionError(f"等待超时: {what}")


def start_peer(r: Remote, name: str, port: int):
    pf = f"{REMOTE_RUN}/{name}.path"
    r.run(f"rm -f '{pf}'", check=True)
    cmd = (f"cd '{REMOTE_RUN}'; nohup python3 '{REMOTE_RUN}/pty_peer.py' {port} '{pf}' "
           f"> '{REMOTE_RUN}/{name}.log' 2>&1 < /dev/null & echo $!")
    _, out, _ = r.run(cmd, timeout=15)
    pid = int(out.strip().splitlines()[-1])
    path = ""
    for _ in range(160):
        _, o, _ = r.run(f"cat '{pf}' 2>/dev/null")
        if o.strip():
            path = o.strip()
            break
        time.sleep(0.05)
    if not path:
        raise AssertionError(f"peer {name} 未就绪")
    return pid, path, PeerLine(r.cfg["host"], port)


def peer_drain_at_least(p: PeerLine, n: int, timeout=4.0) -> bytes:
    wait_until(lambda: p.rxlen() >= n, timeout, f"peer 收到 {n} 字节")
    time.sleep(0.05)
    return p.drain()


def peer_wait_bytes(p: PeerLine, needle: bytes, timeout=5.0) -> bytes:
    end = time.time() + timeout
    acc = bytearray()
    while time.time() < end:
        if p.rxlen() > 0:
            acc.extend(p.drain())
            if needle in acc:
                return bytes(acc)
        time.sleep(0.05)
    raise AssertionError(f"peer 未收到 {needle!r}，已收 {bytes(acc)!r}")


def parse_ok(body) -> dict:
    assert body.get("ok") is True, body
    return body


def main() -> int:
    cfg = load_remote_config()
    host = cfg["host"]
    r = Remote(cfg)
    runner = CaseRunner("S-7 linux 实机（M6 设备控制面）")
    inst = Inst(r)
    p1 = p2 = pr = None
    pids = []
    try:
        r.run("pkill -f '[s]sh_bridge_manager.*run-s7' 2>/dev/null; pkill -f '[p]ty_peer.py 1851' 2>/dev/null; true")
        time.sleep(0.2)
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
        r.put(os.path.join(os.path.dirname(os.path.abspath(__file__)), "pty_peer.py"), f"{REMOTE_RUN}/pty_peer.py")
        pid1, path1, p1 = start_peer(r, "peerA", P1)
        pid2, path2, p2 = start_peer(r, "peerB", P2)
        pid3, relay_path, pr = start_peer(r, "peerR", PR)
        pids = [pid1, pid2, pid3]
        inst.start()
        print(f"PTY: A={path1} B={path2} relay={relay_path}")

        dsl_script = 'write "A\\nB\\tC\\\\D\\q"\nsend <enter>\nwrite "x\\r\\ny"\nkeys "<tab>"\nsend_keys <tab> duration=0.25 interval=0.1\naction ron'
        lua_core = '\n'.join([
            "--lua",
            "local s = 0",
            "for i=1,5 do s = s + 6 end",
            'print("sum", s)',
            'print("fmt", string.format("%s=%d", "v", 7))',
            "local t = {1, 2}",
            "table.insert(t, 3)",
            'print("len", #t, table.concat(t, ","))',
        ])
        buttons = [
            {"id": "cbtn", "label": "命令", "backend": "commands", "commands": ["echo A", "echo B"], "run": "channel"},
            {"id": "hbtn", "backend": "commands", "commands": ["printf H1", "printf H2"], "run": "host", "delay_ms": 60},
            {"id": "hstop", "backend": "commands", "commands": ["printf T1", "false", "printf T2"], "run": "host", "stop_on_error": True, "delay_ms": 0},
            {"id": "hcont", "backend": "commands", "commands": ["printf F1", "false", "printf F2"], "run": "host", "stop_on_error": False, "delay_ms": 0},
            {"id": "hbig", "backend": "commands", "commands": ["head -c 100000 /dev/zero | tr '\\0' 'x'"], "run": "host", "delay_ms": 0},
            {"id": "h17", "backend": "commands", "commands": [f"printf {i};" for i in range(1, 18)], "run": "host", "delay_ms": 0},
            {"id": "rpulse", "backend": "relay", "relay": "r1", "channel": 1, "mode": "pulse", "hold_seconds": 1.0},
            {"id": "ron", "backend": "relay", "relay": "r1", "channel": 16, "mode": "on"},
            {"id": "roff", "backend": "relay", "relay": "r1", "channel": 16, "mode": "off"},
            {"id": "rinv", "backend": "relay", "relay": "r1", "channel": 2, "mode": "pulse", "hold_seconds": 1.0, "polarity_inverted": True},
            {"id": "rmissing", "backend": "relay", "relay": "ghost", "channel": 1, "mode": "on"},
            {"id": "rdis", "backend": "relay", "relay": "roff", "channel": 1, "mode": "on"},
            {"id": "rnoport", "backend": "relay", "relay": "rnoport", "channel": 1, "mode": "on"},
            {"id": "rbadch", "backend": "relay", "relay": "r1", "channel": 17, "mode": "on"},
            {"id": "dsl", "backend": "script", "script": dsl_script},
            {"id": "baddsl", "backend": "script", "script": 'write "before"\nfoo 1\nwrite "after"'},
            {"id": "nowrite", "backend": "script", "script": 'write "before"\nwrite\nwrite "after"'},
            {"id": "luacore", "backend": "script", "script": lua_core},
            {"id": "luaerr", "backend": "script", "script": '--lua\nprint(io.open("/etc/passwd"))'},
            {"id": "luasandbox", "backend": "script", "script": "--lua\nprint(io, os, require, load, package, debug, coroutine, dofile)"},
            {"id": "luaglob", "backend": "script", "script": '--lua\nprint("P1")\nprint("P2")\nmsleep(10)\nrelay("r1", 2, "on")\nchannel.write("GW")'},
            {"id": "luabadrelay", "backend": "script", "script": '--lua\nrelay("ghost", 1, "on")'},
            {"id": "luaaction", "backend": "script", "script": '--lua\nchannel.write("ACT")\naction("ron")\naction("cbtn")'},
            {"id": "luaactionscript", "backend": "script", "script": '--lua\naction("dsl")'},
            {"id": "luaactionhost", "backend": "script", "script": '--lua\naction("hbtn")'},
            {"id": "luaactionmissing", "backend": "script", "script": '--lua\naction("missing")'},
            {"id": "luachan", "backend": "script", "script": '\n'.join([
                "--lua",
                'print("start")',
                'local m = channel.mark()',
                'local t, err = channel.wait_mark(m, "MARK-XYZ", 2.0)',
                'print("wait", t ~= nil, err)',
                'print("read", channel.read_since(m) ~= "")',
                'channel.write("W")',
                'channel.send("S")',
                'channel.keys("<tab>")',
                'local n = channel.send_keys("<tab>", 0.25, 0.1)',
                'print("sent", n)',
                'local a, b = channel.wait_mark(channel.mark(), "NEVER-XX", 0.25)',
                'print("to", a == nil, b)',
                'print("clear", channel.clear_log())',
            ])},
            {"id": "luawaitidle", "backend": "script", "script": '\n'.join([
                "--lua",
                'channel.write("WAITIDLE")',
                'local m = channel.mark()',
                'local u, e = channel.wait_idle(m, 150, 3.0)',
                'print("idle", u ~= nil, e)',
            ])},
            {"id": "logincall", "backend": "script", "script": "--lua\nprint(channel.login())"},
            {"id": "slow", "backend": "script", "script": '--lua\nmsleep(1500)\nprint("slow-done")'},
            {"id": "selfcall", "backend": "script", "script": '--lua\naction("selfcall")'},
        ]

        def full_cfg():
            return {
                "default": {"line_ending": "lf"},
                "inbound_ssh": {"enable": False, "port": 2222},
                "boards": {
                    "SER_A": {"serial_device": path1, "auto_open": True, "buffer_size": 65536,
                              "target_username": "root", "target_password": "secret"},
                    "SER_B": {"serial_device": path2, "auto_open": True, "buffer_size": 65536,
                              "target_username": "root", "target_password": "secret"},
                },
                "relays": {
                    "r1": {"enable": True, "port": relay_path, "linux_port": relay_path,
                           "relay_channels": 16, "baudrate": 9600, "io_inverted": False,
                           "post_write_delay_ms": 100},
                    "r2": {"enable": True, "port": relay_path, "linux_port": relay_path,
                           "relay_channels": 4, "baudrate": 9600, "io_inverted": True,
                           "post_write_delay_ms": 100},
                    "roff": {"enable": False, "port": relay_path, "linux_port": relay_path,
                             "relay_channels": 1, "baudrate": 9600},
                    "rnoport": {"enable": True, "port": "", "linux_port": "", "relay_channels": 1, "baudrate": 9600},
                },
            }

        s, _, b, _ = inst.req("POST", "/config/full", full_cfg())
        assert s == 200 and b.get("ok") is True, (s, b)
        for nm in ("SER_A", "SER_B"):
            wait_until(lambda nm=nm: inst.req("GET", f"/status?board={nm}")[2].get("connected") is True, 6, f"{nm} 连接")

        def do_action(board, aid, sid=None, timeout=60):
            return inst.req("POST", "/action", {"board": board, "id": aid}, sid=sid, timeout=timeout)

        # ---------- L01 配置/视图/管理 ----------
        def l01_config_views():
            s, _, rb, _ = inst.req("POST", "/boards", {"op": "set_buttons", "name": "SER_A", "buttons": buttons})
            assert s == 200 and rb.get("ok") is True and rb.get("buttons") == len(buttons), (s, rb)
            # 重复 id / 非法 id / 未知 backend / 脚本超限 400 不写盘
            before = inst.req("GET", "/actions?board=SER_A")[2]
            bad_cases = [
                ([{"id": "x"}, {"id": "x"}], "duplicate"),
                ([{"id": "bad id"}], "id"),
                ([{"id": "bad\x01"}], "id"),
                ([{"id": "bb", "backend": "bogus"}], "backend"),
                ([{"id": "big", "backend": "script", "script": "x" * 32769}], "script too large"),
                ([{"id": "norelay", "backend": "relay"}], "relay"),
            ]
            for arr, needle in bad_cases:
                s, _, eb, _ = inst.req("POST", "/boards", {"op": "set_buttons", "name": "SER_A", "buttons": arr})
                assert s == 400 and needle in str(eb.get("error", "")).lower(), (needle, s, eb)
            after = inst.req("GET", "/actions?board=SER_A")[2]
            assert len(after["buttons"]) == len(before["buttons"]), "失败保存不应改配置"
            # 默认值规范化
            s, _, _, _ = inst.req("POST", "/boards", {"op": "set_buttons", "name": "SER_B", "buttons": [
                {"id": "s1", "backend": "commands", "commands": ["x", 5]},
                {"id": "r1b", "relay": "r1", "channel": 2, "mode": "bogus", "hold_seconds": 0},
                {"id": "sc1", "backend": "script", "script": "msleep 0"},
            ]})
            assert s == 200
            sb = inst.req("GET", "/actions?board=SER_B")[2]
            byid = {x["id"]: x for x in sb["buttons"]}
            assert byid["s1"]["delay_ms"] == 200 and byid["s1"]["run"] == "channel" and byid["s1"]["commands"] == ["x", ""]
            assert byid["r1b"]["backend"] == "relay" and byid["r1b"]["hold_seconds"] == 1.0 and byid["r1b"]["channel"] == 2
            assert byid["r1b"]["mode"] == "pulse"
            # view=agent 仅 id/label/enable
            ag = inst.req("GET", "/actions?board=SER_A&view=agent")[2]
            assert ag["view"] == "agent" and len(ag["buttons"]) == len(buttons)
            for it in ag["buttons"]:
                assert set(it.keys()) == {"id", "label", "enable"}, it
            full = inst.req("GET", "/actions?board=SER_A")[2]
            assert set(["actions", "relay_actions", "buttons"]).issubset(full.keys())
            fu = {x["id"]: x for x in full["buttons"]}
            assert fu["rpulse"]["relay"] == "r1" and fu["rpulse"]["hold_seconds"] == 1.0 and fu["rpulse"]["mode"] == "pulse"
            assert fu["cbtn"]["label"] == "命令" and fu["cbtn"]["enable"] is True
            # 缺参/未知
            assert inst.req("GET", "/actions")[0] == 400
            assert inst.req("GET", "/actions?board=NOPE")[0] == 404
            assert inst.req("GET", "/relay-actions?board=SER_A")[2]["relay_actions"][0]["id"] == "rpulse"
            ra = inst.req("GET", "/relay-actions?board=SER_A")[2]["relay_actions"]
            assert all(x["backend"] == "relay" for x in ra) and len(ra) == 8, ra
            # /relays 管理：GET 含实际波特率/端口；add 重复 400；非法值 400；set/enable/delete
            g = inst.req("GET", "/relays")[2]
            rm = {x["name"]: x for x in g["relays"]}
            assert rm["r1"]["actual_baudrate"] == 9600 and rm["r1"]["effective_port"] == relay_path and rm["r1"]["relay_channels"] == 16, rm["r1"]
            s, _, eb, _ = inst.req("POST", "/relays", {"op": "add", "name": "r1", "config": {"linux_port": relay_path}})
            assert s == 400 and "exists" in str(eb), (s, eb)
            s, _, eb, _ = inst.req("POST", "/relays", {"op": "add", "name": "bad1", "config": {"linux_port": relay_path, "baudrate": 10}})
            assert s == 400, (s, eb)
            s, _, eb, _ = inst.req("POST", "/relays", {"op": "add", "name": "bad2", "config": {"linux_port": relay_path, "relay_channels": 17}})
            assert s == 400, (s, eb)
            s, _, eb, _ = inst.req("POST", "/relays", {"op": "add", "name": "bad3", "config": {"linux_port": relay_path, "post_write_delay_ms": 60001}})
            assert s == 400, (s, eb)
            assert "bad1" not in {x["name"] for x in inst.req("GET", "/relays")[2]["relays"]}
            s, _, b, _ = inst.req("POST", "/relays", {"op": "add", "name": "r3", "config": {"linux_port": relay_path, "relay_channels": 2, "baudrate": 12345, "post_write_delay_ms": 0}})
            assert s == 200 and b.get("ok") is True, (s, b)
            r3 = {x["name"]: x for x in inst.req("GET", "/relays")[2]["relays"]}["r3"]
            assert r3["actual_baudrate"] == 9600, "Linux 非标准波特率应回退 9600"
            assert inst.req("POST", "/relays", {"op": "enable", "name": "r3", "enable": False})[0] == 200
            assert {x["name"]: x for x in inst.req("GET", "/relays")[2]["relays"]}["r3"]["enable"] is False
            assert inst.req("POST", "/relays", {"op": "set", "name": "r3", "config": {"relay_channels": 1}})[0] == 200
            assert {x["name"]: x for x in inst.req("GET", "/relays")[2]["relays"]}["r3"]["relay_channels"] == 1
            assert inst.req("POST", "/relays", {"op": "delete", "name": "r3"})[0] == 200
            assert "r3" not in {x["name"] for x in inst.req("GET", "/relays")[2]["relays"]}

        runner.check("S7-L01", "按钮配置校验/默认值/agent 视图字段白名单/relay-actions；/relays 增删改查与非法值 400 不写盘、Linux 波特率回退", l01_config_views)

        # ---------- L02 commands channel/host + 锁豁免 ----------
        def l02_commands():
            p1.clear()
            s, _, lb, _ = inst.req("POST", "/lock", {"board": "SER_A", "ttl_ms": 30000}, sid=LOCK_SID)
            assert s == 200 and lb.get("held") is True, (s, lb)
            t0 = time.time()
            s, _, b, _ = do_action("SER_A", "cbtn")
            el = time.time() - t0
            assert s == 200 and b["ok"] is True and b["id"] == "cbtn", (s, b)
            rs = b["results"]
            assert len(rs) == 2 and all(r["ok"] and r.get("pending") is True for r in rs), rs
            assert rs[0]["cmd"] == "echo A" and rs[1]["cmd"] == "echo B"
            assert el < 1.0, f"channel commands 应近立即返回: {el:.3f}s"
            got = peer_drain_at_least(p1, len(b"echo A\necho B\n"))
            assert got == b"echo A\necho B\n", got
            assert inst.req("POST", "/unlock", {"board": "SER_A"}, sid=LOCK_SID)[0] == 200
            # host 模式：顺序 + 默认/自定义 delay + stop_on_error
            t0 = time.time()
            s, _, b, _ = do_action("SER_A", "hbtn")
            el = time.time() - t0
            assert s == 200 and b["results"][0]["ok"] and b["results"][0]["output"] == "H1" and b["results"][1]["output"] == "H2", b
            assert el >= 0.05, f"delay_ms=60 应等待: {el:.3f}"
            s, _, b, _ = do_action("SER_A", "hstop")
            rs = b["results"]
            assert len(rs) == 2 and rs[0]["ok"] is True and rs[1]["ok"] is False and "T2" not in json.dumps(rs), rs
            s, _, b, _ = do_action("SER_A", "hcont")
            rs = b["results"]
            assert len(rs) == 3 and rs[0]["ok"] and not rs[1]["ok"] and rs[2]["ok"], rs
            assert rs[0]["output"] == "F1" and rs[2]["output"] == "F2"
            # 大输出截断 64KiB
            s, _, b, _ = do_action("SER_A", "hbig")
            r0 = b["results"][0]
            assert r0["ok"] is True and len(r0["output"].encode()) == 65536 and r0.get("truncated") is True, (len(r0["output"]), r0.get("truncated"))
            # 17 条只执行前 16 条并标注截断
            s, _, b, _ = do_action("SER_A", "h17")
            rs = b["results"]
            assert len(rs) == 16 and rs[-1].get("truncated") is True and b.get("truncated") is True, (len(rs), b.get("truncated"), rs[-1])
            assert "".join(x["output"] for x in rs) == "".join(str(i) for i in range(1, 17))
            # 错误矩阵：缺参/未知 id/不存在通道/畸形 JSON；enable:false 仍执行
            assert inst.req("POST", "/action", {"board": "SER_A"})[0] == 400
            assert inst.req("POST", "/action", {"id": "cbtn"})[0] == 400
            s, _, eb, _ = inst.req("POST", "/action", {"board": "SER_A", "id": "nope"})
            assert s == 404 and eb.get("error") == "action id not found", (s, eb)
            assert inst.req("POST", "/action", {"board": "NOPE", "id": "x"})[0] == 404
            assert inst.req("POST", "/action", {"board": "SER_A", "link": "X", "id": "cbtn"})[0] == 400

        runner.check("S7-L02", "commands channel 同步入队近立即返回且不受 Agent 锁影响；host 顺序/delay/stop_on_error/64KiB 截断/17 条截断；/action 错误矩阵", l02_commands)

        # ---------- L03 继电器帧/模式/极性/错误/串行化 ----------
        def l03_relays():
            pr.clear()
            # pulse 默认 1.0s + post delay 100ms
            def pulse_async():
                res[0] = do_action("SER_A", "rpulse")
            res = [None]
            t0 = time.time()
            th = threading.Thread(target=pulse_async)
            th.start()
            first = peer_drain_at_least(pr, 4, 2.0)
            t_first = time.time()
            # v4 兼容 pulse：默认先发脉冲线电平 0（OFF 态），保持后回到稳态线电平 1（ON 态）
            assert first == bytes([0xA0, 0x01, 0x00, 0xA1]), first.hex()
            second = peer_drain_at_least(pr, 4, 3.0)
            t_second = time.time()
            assert second == bytes([0xA0, 0x01, 0x01, 0xA2]), second.hex()
            th.join(5)
            s, _, b, _ = res[0]
            assert s == 200 and b["results"] == [{"cmd": "relay", "ok": True, "output": "ok"}], (s, b)
            assert 0.95 <= (t_second - t_first) <= 1.5, f"OFF→ON 间隔应约 1.0s+post: {t_second - t_first:.2f}"
            # on/off 单帧 + 通道 16
            pr.clear()
            assert do_action("SER_A", "ron")[2]["results"][0]["ok"] is True
            assert peer_drain_at_least(pr, 4) == bytes([0xA0, 0x10, 0x01, 0xB1])
            assert do_action("SER_A", "roff")[2]["results"][0]["ok"] is True
            assert peer_drain_at_least(pr, 4) == bytes([0xA0, 0x10, 0x00, 0xB0])
            # 按钮级 polarity_inverted=true 脉冲：首帧线值 1（A3），回稳态线值 0（A2）
            pr.clear()
            res = [None]
            def inv_async():
                res[0] = do_action("SER_A", "rinv")
            th = threading.Thread(target=inv_async)
            th.start()
            first = peer_drain_at_least(pr, 4, 2.0)
            second = peer_drain_at_least(pr, 4, 3.0)
            th.join(5)
            assert first == bytes([0xA0, 0x02, 0x01, 0xA3]), first.hex()
            assert second == bytes([0xA0, 0x02, 0x00, 0xA2]), second.hex()
            # 错误矩阵：HTTP 200 ok:true results[0].ok false 可读文本，不写串口
            pr.clear()
            for aid, needle in (("rmissing", "relay 'ghost' not found"), ("rdis", "relay 'roff' disabled"),
                                ("rnoport", "relay port not configured"), ("rbadch", "channel out of range")):
                s, _, b, _ = do_action("SER_A", aid)
                assert s == 200 and b["ok"] is True, (aid, s, b)
                r0 = b["results"][0]
                assert r0["cmd"] == "relay" and r0["ok"] is False and needle in r0["output"], (aid, r0)
            time.sleep(0.15)
            assert pr.rxlen() == 0, "错误矩阵不应写继电器串口"
            # 同继电器并发串行化：两个 pulse 不交错（OFF1 ON1 OFF2 ON2）
            pr.clear()
            outs = []
            def one():
                outs.append(do_action("SER_A", "rpulse"))
            t1 = threading.Thread(target=one); t2 = threading.Thread(target=one)
            t1.start(); time.sleep(0.1); t2.start()
            allb = bytearray()
            end = time.time() + 6
            while time.time() < end and len(allb) < 16:
                if pr.rxlen() > 0:
                    allb.extend(pr.drain())
                time.sleep(0.05)
            t1.join(6); t2.join(6)
            assert len(allb) == 16, bytes(allb).hex()
            frames = [bytes(allb[i:i+4]).hex() for i in range(0, 16, 4)]
            assert frames == ["a00100a1", "a00101a2", "a00100a1", "a00101a2"], frames

        runner.check("S7-L03", "继电器帧 A0/极性/脉冲约 1s/on-off 单帧/错误矩阵不写串口/同继电器并发串行化", l03_relays)

        # ---------- L04 DSL 脚本 ----------
        def l04_dsl():
            p1.clear(); pr.clear()
            s, _, b, _ = do_action("SER_A", "dsl")
            assert s == 200 and b["ok"] is True and len(b["results"]) == 1, (s, b)
            r0 = b["results"][0]
            assert r0["cmd"] == "script" and r0["ok"] is True and r0.get("line", 0) == 0, r0
            time.sleep(0.1)
            got = p1.drain()
            prefix = b"A\nB\tC\\Dq\rx\r\ny\t"
            assert got.startswith(prefix), got
            tabs = got[len(prefix):]
            assert len(tabs) >= 3 and set(tabs) == {9}, (len(tabs), tabs)
            relay_frame = pr.drain()
            assert relay_frame == bytes([0xA0, 0x10, 0x01, 0xB1]), relay_frame.hex()
            # 未知指令精确错误并失败即停
            s, _, b, _ = do_action("SER_A", "baddsl")
            r0 = b["results"][0]
            assert b["ok"] is True and r0["ok"] is False and r0["line"] == 2 and r0["output"] == "line 2: unknown op (relay/msleep/write/send/keys/send_keys/login/action)", r0
            assert peer_drain_at_least(p1, len(b"before")) == b"before"
            time.sleep(0.15)
            assert p1.rxlen() == 0, "失败后不应继续执行 after"
            # 缺参数错误行号
            s, _, b, _ = do_action("SER_A", "nowrite")
            r0 = b["results"][0]
            assert r0["ok"] is False and r0["line"] == 2 and "write requires text" in r0["output"], r0

        runner.check("S7-L04", "DSL：write 转义/send/keys/send_keys/action/注释与行号/未知指令精确文本失败即停/缺参数", l04_dsl)

        # ---------- L05 Lua 核心/沙箱/全局/action/relay ----------
        def l05_lua_core():
            s, _, b, _ = do_action("SER_A", "luacore")
            r0 = b["results"][0]
            assert r0["cmd"] == "lua" and r0["ok"] is True, r0
            assert "sum\t30" in r0["output"] and "fmt\tv=7" in r0["output"] and "len\t3\t1,2,3" in r0["output"], r0["output"]
            # 沙箱：io/os/require/load/package/debug/coroutine/dofile 全 nil
            s, _, b, _ = do_action("SER_A", "luasandbox")
            r0 = b["results"][0]
            assert r0["ok"] is True and r0["output"].strip() == "\t".join(["nil"] * 8), r0
            s, _, b, _ = do_action("SER_A", "luaerr")
            r0 = b["results"][0]
            assert r0["ok"] is False and r0["line"] == 2 and "line 2" in r0["output"], r0
            # 全局 print/msleep/relay/write
            pr.clear(); p1.clear()
            s, _, b, _ = do_action("SER_A", "luaglob")
            r0 = b["results"][0]
            assert r0["ok"] is True and r0["output"] == "P1\nP2\n", r0
            assert pr.drain() == bytes([0xA0, 0x02, 0x01, 0xA3]), "relay r1 ch2 on 帧"
            assert peer_drain_at_least(p1, 2) == b"GW"
            s, _, b, _ = do_action("SER_A", "luabadrelay")
            r0 = b["results"][0]
            assert r0["ok"] is False and "relay 'ghost' not found" in r0["output"] and r0["line"] == 2, r0
            # action：relay + channel commands 允许；script/host/missing 报错；自调用不递归
            pr.clear(); p1.clear()
            s, _, b, _ = do_action("SER_A", "luaaction")
            r0 = b["results"][0]
            assert r0["ok"] is True, r0
            assert pr.drain() == bytes([0xA0, 0x10, 0x01, 0xB1])
            got = peer_drain_at_least(p1, len(b"ACTecho A\necho B\n"))
            assert got == b"ACTecho A\necho B\n", got
            for aid, needle in (("luaactionscript", "action cannot nest script"), ("selfcall", "action cannot nest script"),
                                ("luaactionhost", "action host commands not supported in lua"),
                                ("luaactionmissing", "action 'missing' not found")):
                s, _, b, _ = do_action("SER_A", aid)
                r0 = b["results"][0]
                assert s == 200 and b["ok"] is True and r0["ok"] is False and needle in r0["output"], (aid, r0)

        runner.check("S7-L05", "Lua 核心求值/沙箱禁用库为 nil/运行期错误行号/print/msleep/relay/action（嵌套与 host/不存在错误）", l05_lua_core)

        # ---------- L06 Lua 通道 API 与 clear_log ----------
        def l06_lua_channel():
            p1.clear()
            # 记录 Agent mark 验证脚本 clear_log 不清 Agent 标记
            inst.req("POST", "/agent/mark", {"board": "SER_A"})
            st0 = inst.req("GET", "/status?board=SER_A")[2]
            ep0 = st0["epoch"]
            outbox = [None]
            def run_chan():
                outbox[0] = do_action("SER_A", "luachan")
            th = threading.Thread(target=run_chan)
            th.start()
            # 等脚本开始并出现 mark 后，对端注入 MARK-XYZ
            time.sleep(0.5)
            p1.write(b"MARK-XYZ\r\n")
            # 等脚本写到 W S，再注入 IDLE-DATA 触发 wait_idle
            seen_bytes = b""
            end = time.time() + 3
            while time.time() < end:
                if b"WS\t" in seen_bytes:
                    break
                if p1.rxlen() > 0:
                    seen_bytes += p1.drain()
                time.sleep(0.02)
            p1.write(b"IDLE-DATA\r\n")
            th.join(10)
            s, _, b, _ = outbox[0]
            r0 = b["results"][0]
            assert r0["cmd"] == "lua" and r0["ok"] is True, r0
            out = r0["output"]
            assert "start" in out and "wait\ttrue\tnil" in out, out
            assert any(f"sent\t{n}" in out for n in range(3, 10)), out
            assert "to\ttrue\ttimeout" in out, out
            assert "clear\t1" in out, out
            # 串口收到的字节：W S tab... (wait_idle 期间 peer 写入不进 RX->TX)
            more = p1.drain()
            allrx = seen_bytes + more
            assert b"WS" in allrx and allrx.count(b"\t") >= 3, allrx
            st1 = inst.req("GET", "/status?board=SER_A")[2]
            assert st1["epoch"] == ep0 + 1 and st1["log_bytes"] == 0, (ep0, st1)
            # Agent mark 不受影响（/agent/log all=1 仍按原 mark 返回，未报错）
            s, _, _, _ = http_json("GET", inst.base + "/agent/log?board=SER_A&all=1")
            assert s == 200
            # wait_idle 真实等待路径
            p1.clear()
            out2 = [None]
            def run_idle():
                out2[0] = do_action("SER_A", "luawaitidle")
            th = threading.Thread(target=run_idle)
            th.start()
            got = peer_wait_bytes(p1, b"WAITIDLE", 3)
            p1.write(b"IDLE-OK\r\n")
            th.join(6)
            r0 = out2[0][2]["results"][0]
            assert r0["ok"] is True and "idle\ttrue\tnil" in r0["output"], r0

        runner.check("S7-L06", "Lua channel API：mark/read_since/wait_mark/wait_idle/write/send/keys/send_keys/超时 nil+timeout/clear_log 软清 epoch+1 不清 Agent 标记", l06_lua_channel)

        # ---------- L07 login 自动登录与失败路径 ----------
        def l07_login():
            # 成功：对端已显示 login: → 发用户名 → 收到 Password: → 发密码 → 收到 shell 提示
            p1.drain()
            p1.write(b"login: ")
            time.sleep(0.1)
            out = [None]
            def run_login():
                out[0] = do_action("SER_A", "logincall")
            th = threading.Thread(target=run_login)
            th.start()
            got = peer_wait_bytes(p1, b"root\r", 4)
            assert b"secret" not in got, got
            p1.write(b"Password: ")
            got2 = peer_wait_bytes(p1, b"secret\r", 4)
            assert got2.endswith(b"secret\r"), got2
            p1.write(b"root@host:~# ")
            th.join(8)
            s, _, b, _ = out[0]
            r0 = b["results"][0]
            assert r0["ok"] is True and r0["output"].strip() == "true", r0
            # 凭据写回配置
            snap = inst.req("GET", "/config/full")[2]
            ent = snap["boards"]["SER_A"]
            assert ent.get("target_username") == "root" and ent.get("target_password") == "secret", ent
            # 失败 1：无 login: 提示 → 不发密码/用户名；等待 5s 超时
            p2.clear()
            # 确保 SER_B 已有 logincall 按钮？在 SER_A 用 SER_B 需按钮；用 SER_B 配置按钮
            s, _, _, _ = inst.req("POST", "/boards", {"op": "set_buttons", "name": "SER_B", "buttons": [
                {"id": "logincall", "backend": "script", "script": "--lua\nprint(channel.login())"}]})
            assert s == 200
            s, _, b, _ = do_action("SER_B", "logincall", timeout=20)
            r0 = b["results"][0]
            assert r0["ok"] is False and "login prompt not found" in r0["output"], r0
            assert p2.drain() == b"", "未识别 login: 不应发送任何字节（含密码）"
            # 失败 2：出现 login: 但无 Password: → 发用户名，绝不发密码
            p2.write(b"login: ")
            time.sleep(0.1)
            out2 = [None]
            def run_login2():
                out2[0] = do_action("SER_B", "logincall", timeout=20)
            th = threading.Thread(target=run_login2)
            th.start()
            got = peer_wait_bytes(p2, b"root\r", 4)
            assert got.endswith(b"root\r")
            th.join(9)
            r0 = out2[0][2]["results"][0]
            assert r0["ok"] is False and "password prompt not found" in r0["output"], r0
            time.sleep(0.1)
            rest = p2.drain() if p2.rxlen() else b""
            assert b"secret" not in rest and b"secret" not in got, (rest, got)
            # 命令未包含密码泄漏
            assert "secret" not in json.dumps(inst.req("GET", "/events?limit=200")[2])

        runner.check("S7-L07", "Lua login：识别 login:/Password:/shell 提示后成功并写回 target_*；缺提示/缺 Password 绝不发送密码；事件不泄漏密码", l07_login)

        # ---------- L08 运行中删除 409 + 并发脚本 + 事件 ----------
        def l08_busy_and_concurrency():
            out = [None]
            def run_slow():
                out[0] = do_action("SER_A", "slow")
            th = threading.Thread(target=run_slow)
            th.start()
            time.sleep(0.3)
            s, _, eb, _ = inst.req("POST", "/boards", {"op": "delete", "name": "SER_A"})
            assert s == 409 and "busy" in str(eb.get("error", "")), (s, eb)
            th.join(8)
            s, _, b, _ = out[0]
            r0 = b["results"][0]
            assert r0["ok"] is True and "slow-done" in r0["output"], r0
            # 并发两个同通道脚本均成功且各自输出对应
            res = [None, None]
            def run_i(i, aid):
                res[i] = do_action("SER_A", aid)
            t1 = threading.Thread(target=run_i, args=(0, "luacore"))
            t2 = threading.Thread(target=run_i, args=(1, "luacore"))
            t1.start(); t2.start(); t1.join(6); t2.join(6)
            for rr in res:
                assert rr[0] == 200 and rr[2]["results"][0]["ok"] is True and "sum\t30" in rr[2]["results"][0]["output"], rr
            # 事件有 /action 的 http 记录
            ev = inst.req("GET", "/events?op=action&limit=100")[2]["events"]
            assert len(ev) > 0 and all(e["kind"] == "http" for e in ev), ev[:2]

        runner.check("S7-L08", "脚本运行中删除通道 409 channel busy；同通道并发脚本均成功；/action 写入事件时间线", l08_busy_and_concurrency)

    finally:
        try:
            inst.stop()
        except Exception:  # noqa: BLE001
            pass
        for pid in pids:
            r.run(f"kill -TERM {pid} 2>/dev/null; true")
        for p in (p1, p2, pr):
            if p:
                p.close()
        try:
            r.close()
        except Exception:  # noqa: BLE001
            pass
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())