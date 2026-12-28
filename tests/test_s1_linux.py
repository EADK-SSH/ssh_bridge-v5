"""S-1 Linux 实机验证：在 172.16.22.151 上运行 Linux 产物，验证 M0 配置与骨架的完整面。

前置：远程 v4 服务已停止；运行使用测试专用端口 39089/39093，与正式发行版默认 18081 隔离；远程工作目录 /root/ssh-bridge-v5_work/。
运行（过程产物目录 venv 的 python，带 paramiko）：
  python tests/test_s1_linux.py
"""
from __future__ import annotations

import json
import os
import shutil
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import CaseRunner, OUTPUT_DIR, http_json, mk_temp_dir, tcsession  # noqa: E402
from remote import Remote, load_remote_config  # noqa: E402

REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s1"
BIN_LOCAL = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")


class RemoteInst:
    """远程 Manager 实例：启动、等待就绪、停止。"""

    def __init__(self, r: Remote, wd_name: str, port: int, extra_args: str = ""):
        self.r = r
        self.wd = f"{REMOTE_RUN}/{wd_name}"
        self.port = port
        self.log = f"{self.wd}/manager.log"
        self.pid: int | None = None
        self.extra = extra_args

    @property
    def base(self) -> str:
        return f"http://{self.r.cfg['host']}:{self.port}"

    def start(self) -> None:
        self.r.run(f"mkdir -p '{self.wd}'", check=True)
        cmd = (f"cd '{self.wd}'; nohup '{REMOTE_BIN}' --work-dir '{self.wd}' --host 0.0.0.0 "
               f"--port {self.port} {self.extra} > '{self.log}' 2>&1 < /dev/null & echo $!")
        rc, out, err = self.r.run(cmd, timeout=15)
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
        _, log, _ = self.r.run(f"cat '{self.log}' 2>/dev/null")
        raise AssertionError(f"远程实例未就绪: {last}; log={log!r}")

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

    def req(self, method: str, path: str, body=None, tc: str = "CFG-L", timeout: float = 15):
        return http_json(method, self.base + path, body=body,
                         headers={"X-Agent-Session": tcsession(tc)}, timeout=timeout)

    def log_text(self) -> str:
        _, out, _ = self.r.run(f"cat '{self.log}' 2>/dev/null")
        return out

    def disk(self, name: str = "config.json"):
        _, out, _ = self.r.run(f"cat '{self.wd}/{name}' 2>/dev/null")
        return json.loads(out) if out.strip() else None

    def ls(self) -> list[str]:
        _, out, _ = self.r.run(f"ls -1 '{self.wd}'")
        return [x.strip() for x in out.splitlines() if x.strip()]

    def write_disk(self, text: str, name: str = "config.json") -> None:
        """把文本经 SFTP 写到实例工作目录（避免远程 shell heredoc 引号/换行的不确定性）。"""
        d = mk_temp_dir("sbv5-upload-")
        p = os.path.join(d, name)
        with open(p, "w", encoding="utf-8") as f:
            f.write(text)
        try:
            self.r.put(p, f"{self.wd}/{name}")
        finally:
            shutil.rmtree(d, ignore_errors=True)


def main() -> int:
    cfg = load_remote_config()
    runner = CaseRunner("S-1 linux 实机（M0 配置与骨架）")
    r = Remote(cfg)
    inst: RemoteInst | None = None
    inst2: RemoteInst | None = None
    try:
        r.put(BIN_LOCAL, REMOTE_BIN, mode=0o755)
        r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)

        def l01_fresh_defaults_and_contract():
            """Linux 实机：全新目录默认配置不落盘；/config/schema 15 组 129 字段；/config/full、/config/basic、/health 同源。"""
            nonlocal inst
            inst = RemoteInst(r, "wd-main", 39089)
            inst.start()
            # 只读请求前先确认目录里没有 config.json；先查 schema/full/health/basic 再验证未落盘
            s, _, sch, _ = inst.req("GET", "/config/schema", tc="CFG-L01")
            assert s == 200 and len(sch["groups"]) == 15, f"schema: {s} {str(sch)[:200]}"
            total = sum(len(g["fields"]) for g in sch["groups"])
            assert total == 129, f"字段数={total}"
            s, _, full, _ = inst.req("GET", "/config/full", tc="CFG-L01")
            assert s == 200 and isinstance(full, dict) and "default" in full and "web" in full, str(full)[:200]
            # 默认值核对：schema 默认值与 /config/full 一致（字典组 boards/ssh/relays 无固定默认）
            checked = 0
            for g in sch["groups"]:
                if g["group"] in ("boards", "ssh", "relays"):
                    continue
                sec = full[g["group"]]
                for f in g["fields"]:
                    key = f["path"][len(g["group"]) + 1:]
                    assert sec[key] == f["default"], f"默认值不一致 {f['path']}: schema={f['default']!r} full={sec[key]!r}"
                    checked += 1
            assert checked >= 70, f"默认值核对过少: {checked}"
            s, _, basic, _ = inst.req("GET", "/config/basic", tc="CFG-L01")
            assert s == 200 and basic["http_port"] == 18081 and basic["inbound_ssh"] == {"enable": True, "port": 2222}, str(basic)[:300]
            assert basic["nav_open"] == "same" and basic["alias"] == "", str(basic)[:300]
            s, _, h, _ = inst.req("GET", "/health", tc="CFG-L01")
            assert s == 200 and h["http_port"] == 39089 and h["inbound_ssh_port"] == 2222 and h["version"] != "dev-unknown", h
            s, _, ops, _ = inst.req("GET", "/operations", tc="CFG-L01")
            names = {o["name"] for o in ops["operations"]}
            for need in ("status", "operations", "config_full", "config_basic", "reload", "api_help", "health"):
                assert need in names, f"/operations 缺 {need}: {names}"
            s, _, hp, _ = inst.req("GET", "/api/help", tc="CFG-L01")
            assert s == 200 and hp.get("ok") is True and hp["operations"] == ops["operations"], "api_help 与 operations 应同源"
            exp_base = f"http://{cfg['host']}:39089"
            assert hp["base_url"] == exp_base, f"base_url={hp.get('base_url')!r} expect {exp_base}"
            assert len(hp["examples"]) == len(hp["operations"]), "examples 数应与 operations 一致"
            for ex in hp["examples"]:
                assert ex["curl"].startswith("curl ") and exp_base in ex["curl"], ex["curl"]
            assert not os.path.exists(f"{inst.wd}/config.json"), "只读请求后不应落盘 config.json"
            assert "config.json" not in inst.ls(), f"全新目录不应有配置文件: {inst.ls()}"

        def l02_full_and_invalid():
            """Linux 实机：/config/full 往返（{raw} 包装、未知键保留、校验失败 400 不写盘、合法边界与 buffer 取整）。"""
            assert inst is not None
            s, _, full, _ = inst.req("GET", "/config/full", tc="CFG-L02")
            full["default"]["alias"] = "linux-roundtrip"
            full["x_custom"] = {"keep": 1}
            full["boards"] = {"b1": {"name": "b1", "serial_device": "/dev/ttyUSB0", "buffer_size": 100000}}
            s, _, resp, _ = inst.req("POST", "/config/full", body=full, tc="CFG-L02")
            assert s == 200 and resp.get("ok") is True, f"{s} {resp}"
            s, _, got, _ = inst.req("GET", "/config/full", tc="CFG-L02")
            assert got["default"]["alias"] == "linux-roundtrip" and got["x_custom"] == {"keep": 1}, "往返丢数据"
            assert got["boards"]["b1"]["buffer_size"] == 131072, f"buffer_size 应向上取 2 的幂: {got['boards']['b1']['buffer_size']}"
            disk = inst.disk()
            assert disk["default"]["alias"] == "linux-roundtrip" and disk["x_custom"] == {"keep": 1}, "磁盘与提交不一致"
            # {raw} 字符串包装
            s, _, resp, _ = inst.req("POST", "/config/full", body={"raw": json.dumps(full)}, tc="CFG-L02")
            assert s == 200 and resp.get("ok") is True, f"{s} {resp}"
            # 非法：语法错误 / 类型错误 / 范围 / 枚举 / 字典限制 → 400 带字段名；磁盘不变
            bads = [
                ({"default": {"http_port": "abc"}}, "default.http_port"),
                ({"default": {"http_port": 0}}, "default.http_port"),
                ({"nfs": {"export_alias": "share"}}, "nfs.export_alias"),
                ({"inbound_ssh": {"enable": True, "port": 70000}}, "inbound_ssh.port"),
            ]
            for body, field in bads:
                s, _, resp, _ = inst.req("POST", "/config/full", body=body, tc="CFG-L02")
                assert s == 400 and resp.get("error"), f"{body} → {s} {resp}"
                if field:
                    assert resp.get("field") == field, f"{body} field={resp.get('field')} expect {field}"
            assert inst.disk()["default"]["alias"] == "linux-roundtrip", "非法请求不应写盘改变 alias"
            # 合法的最小全量提交：缺章节/缺字段按默认补齐（全量语义），成功落盘
            s2, _, resp, _ = inst.req("POST", "/config/full", body={"default": {"alias": "linux-minimal"}}, tc="CFG-L02")
            assert s2 == 200 and resp.get("ok") is True, f"{s2} {resp}"
            disk2 = inst.disk()
            assert disk2["default"]["alias"] == "linux-minimal" and disk2["default"]["http_port"] == 18081, "最小全量提交应按默认补齐并落盘"
            assert "web" in disk2 and disk2["web"]["port"] == 18081 and disk2["boards"] == {}, "缺章节应按默认补齐"

        def l03_basic_and_port_switch():
            """Linux 实机：/config/basic 字段集与部分更新；改 http_port 后重启（不带 --port）监听新端口。"""
            nonlocal inst, inst2
            assert inst is not None
            s, _, resp, _ = inst.req("POST", "/config/basic", body={"alias": "linux-basic", "inbound_ssh": {"enable": False}}, tc="CFG-L03")
            assert s == 200 and resp.get("ok") is True, f"{s} {resp}"
            s, _, b, _ = inst.req("GET", "/config/basic", tc="CFG-L03")
            assert b["alias"] == "linux-basic" and b["inbound_ssh"] == {"enable": False, "port": 2222}, str(b)[:300]
            s, _, full, _ = inst.req("GET", "/config/full", tc="CFG-L03")
            assert full["default"]["alias"] == "linux-basic" and full["inbound_ssh"]["enable"] is False
            # 非法 nav_open 整单拒绝，其他字段不生效
            s, _, resp, _ = inst.req("POST", "/config/basic", body={"alias": "should-not-apply", "nav_open": "weird"}, tc="CFG-L03")
            assert s == 400 and resp.get("field") == "nav_open", f"{s} {resp}"
            s, _, b, _ = inst.req("GET", "/config/basic", tc="CFG-L03")
            assert b["alias"] == "linux-basic" and b["nav_open"] == "same", "非法请求不应部分生效"
            # 改 http_port → restart_required/reload_hint，重启后不带 --port 生效
            s, _, resp, _ = inst.req("POST", "/config/basic", body={"http_port": 39093}, tc="CFG-L03")
            assert s == 200 and resp.get("restart_required") == ["default.http_port"] and "重启" in resp.get("reload_hint", ""), resp
            inst.stop()
            inst2 = RemoteInst(r, "wd-main", 39093)
            inst2.start()
            s, _, h, _ = inst2.req("GET", "/health", tc="CFG-L03")
            assert s == 200 and h["http_port"] == 39093 and h["inbound_ssh_port"] == 2222, h
            s, _, b, _ = inst2.req("GET", "/config/basic", tc="CFG-L03")
            assert b["http_port"] == 39093 and b["alias"] == "linux-basic"
            # 切回默认配置 18081（运行仍走测试端口 39089）
            s, _, resp, _ = inst2.req("POST", "/config/basic", body={"http_port": 18081}, tc="CFG-L03")
            assert s == 200
            inst2.stop()
            inst = RemoteInst(r, "wd-main", 39089)
            inst.start()

        def l04_reload_and_atomic():
            """Linux 实机：/reload 重读磁盘/坏 JSON 保持旧配置/405；原子写 10 次 .bak 为上一版且无 .tmp 残留。"""
            assert inst is not None
            # 连续 10 次 basic 保存，检查 .bak 为上一版
            prev_alias = inst.disk()["default"]["alias"]
            for i in range(10):
                alias = f"atomic-{i}"
                s, _, resp, _ = inst.req("POST", "/config/basic", body={"alias": alias}, tc="CFG-L04")
                assert s == 200 and resp.get("ok") is True, f"{s} {resp}"
                bak = inst.disk("config.json.bak")
                assert bak["default"]["alias"] == prev_alias, f"第 {i} 次 .bak 应为上一版 {prev_alias}: {bak['default']['alias']}"
                assert inst.disk()["default"]["alias"] == alias
                prev_alias = alias
            files = inst.ls()
            assert "config.json.tmp" not in files and not any(f.endswith(".tmp") for f in files), f"残留临时文件: {files}"
            # 外部改磁盘 → /reload 生效
            disk = inst.disk()
            disk["default"]["alias"] = "edited-on-disk"
            inst.write_disk(json.dumps(disk, ensure_ascii=False))
            s, _, resp, _ = inst.req("POST", "/reload", body={}, tc="CFG-L04")
            assert s == 200 and resp.get("ok") is True and resp.get("applied") == ["default"], f"{s} {resp}"
            s, _, full, _ = inst.req("GET", "/config/full", tc="CFG-L04")
            assert full["default"]["alias"] == "edited-on-disk"
            # 磁盘写坏 JSON → /reload 400，内存保持旧配置
            inst.write_disk('{"default": {"alias": "trunc')
            s, _, resp, _ = inst.req("POST", "/reload", body={}, tc="CFG-L04")
            assert s == 400 and resp.get("error"), f"{s} {resp}"
            s, _, full, _ = inst.req("GET", "/config/full", tc="CFG-L04")
            assert full["default"]["alias"] == "edited-on-disk", "坏 JSON reload 后内存配置不应改变"
            # 字段非法 → /reload 400 带字段名；内存保持旧配置
            disk_bad = dict(disk)
            disk_bad["default"] = dict(disk["default"], http_port=0)
            inst.write_disk(json.dumps(disk_bad, ensure_ascii=False))
            s, _, resp, _ = inst.req("POST", "/reload", body={}, tc="CFG-L04")
            assert s == 400 and resp.get("field") == "default.http_port", f"{s} {resp}"
            s, _, _, _ = inst.req("GET", "/reload", tc="CFG-L04")
            assert s == 405, f"GET /reload 应 405: {s}"
            s, _, full, _ = inst.req("GET", "/config/full", tc="CFG-L04")
            assert full["default"]["http_port"] == 18081 and full["default"]["alias"] == "edited-on-disk", "字段非法 reload 后内存配置不应改变"
            # 恢复磁盘合法并 reload 成功
            inst.write_disk(json.dumps(disk, ensure_ascii=False))
            s, _, resp, _ = inst.req("POST", "/reload", body={}, tc="CFG-L04")
            assert s == 200, f"{s} {resp}"

        def l05_corrupt_recovery():
            """Linux 实机：配置损坏重启回退 .bak 优先；无 .bak 回退内置默认，日志诊断带字段名不泄漏配置值；SIGTERM 释放端口。"""
            nonlocal inst, inst2
            assert inst is not None
            inst.stop()
            inst = None
            wd = f"{REMOTE_RUN}/wd-corrupt"
            r.run(f"rm -rf '{wd}' && mkdir -p '{wd}'", check=True)
            inst2 = RemoteInst(r, "wd-corrupt", 39089)
            inst2.write_disk(json.dumps({"default": {"alias": "from-bak", "http_port": 18081}}), "config.json.bak")
            inst2.write_disk("not json at all")
            inst2.start()
            log = inst2.log_text()
            assert "配置诊断" in log and "config.json.bak" in log, f"日志应提示回退备份: {log!r}"
            s, _, full, _ = inst2.req("GET", "/config/full", tc="CFG-L05")
            assert s == 200 and full["default"]["alias"] == "from-bak", f"应回退 .bak: {full['default']['alias']}"
            inst2.stop()
            # 无 .bak，字段非法 → 内置默认；日志暴露字段名但不泄漏配置值
            r.run(f"rm -f '{wd}/config.json.bak'", check=True)
            inst2.write_disk(json.dumps({"web": {"require_token": True, "token": "   "}, "default": {"alias": "SECRET_ALIAS_999"}}))
            inst2 = RemoteInst(r, "wd-corrupt", 39089)
            inst2.start()
            log = inst2.log_text()
            assert "配置诊断" in log and "内置默认" in log and "web.token" in log, f"日志应带字段名: {log!r}"
            assert "SECRET_ALIAS_999" not in log, "诊断日志不应泄漏配置内容"
            s, _, full, _ = inst2.req("GET", "/config/full", tc="CFG-L05")
            assert s == 200 and full["default"]["alias"] == "" and full["default"]["http_port"] == 18081, "应回退内置默认配置"
            inst2.stop()
            # SIGTERM 优雅退出，39089 释放
            inst2.start()
            inst2.stop()
            deadline = time.time() + 5
            while time.time() < deadline:
                _, out, _ = r.run("ss -ltn '( sport = :39089 )' | tail -n +2 | wc -l")
                if out.strip() == "0":
                    break
                time.sleep(0.1)
            assert out.strip() == "0", "退出后 39089 未释放"
            inst2 = None
            # 恢复主实例供后续并发用例使用
            inst = RemoteInst(r, "wd-main", 39089)
            inst.start()

        def l06_concurrent_linux():
            """Linux 实机：并发 basic 写 + reload + full/status 读 3 秒，无 500、磁盘始终合法、无 .tmp 残留、内存磁盘最终一致。"""
            assert inst is not None
            s, _, _, _ = inst.req("POST", "/config/basic", body={"alias": "conc-0"}, tc="CFG-L06")
            assert s == 200
            stop = threading.Event()
            errors: list[str] = []
            counts = {"basic": 0, "reload": 0, "full": 0, "status": 0}
            cfg_path = f"{inst.wd}/config.json"

            def writer():
                i = 0
                while not stop.is_set():
                    i += 1
                    try:
                        s, _, b, raw = inst.req("POST", "/config/basic", body={"alias": f"lconc-{i}"}, tc="CFG-L06", timeout=10)
                        counts["basic"] += 1
                        if s != 200:
                            errors.append(f"basic → {s} {raw[:120]!r}")
                    except Exception as e:  # noqa: BLE001
                        errors.append(f"basic exc {e}")

            def reloader():
                while not stop.is_set():
                    try:
                        s, _, b, raw = inst.req("POST", "/reload", body={}, tc="CFG-L06", timeout=10)
                        counts["reload"] += 1
                        if s != 200:
                            errors.append(f"reload → {s} {raw[:120]!r}")
                    except Exception as e:  # noqa: BLE001
                        errors.append(f"reload exc {e}")

            def reader():
                while not stop.is_set():
                    try:
                        s, _, b, raw = inst.req("GET", "/config/full", tc="CFG-L06", timeout=10)
                        counts["full"] += 1
                        if s != 200 or "default" not in b:
                            errors.append(f"full → {s} {raw[:120]!r}")
                        s, _, b, raw = inst.req("GET", "/status", tc="CFG-L06", timeout=10)
                        counts["status"] += 1
                        if s != 200:
                            errors.append(f"status → {s}")
                    except Exception as e:  # noqa: BLE001
                        errors.append(f"read exc {e}")

            def disk_checker():
                while not stop.is_set():
                    try:
                        _, out, _ = r.run(f"cat '{cfg_path}'")
                        json.loads(out)
                    except Exception as e:  # noqa: BLE001
                        errors.append(f"disk unparsable: {e}")
                    time.sleep(0.05)

            threads = [threading.Thread(target=fn, daemon=True) for fn in (writer, writer, reloader, reader, disk_checker)]
            for t in threads:
                t.start()
            time.sleep(3.0)
            stop.set()
            for t in threads:
                t.join(timeout=20)
            assert not errors, f"并发错误（{len(errors)}）: {errors[:5]}"
            print(f"[info] Linux 并发 3s 计数: {counts}")
            files = inst.ls()
            left = [f for f in files if f.startswith("config.json") and f not in ("config.json", "config.json.bak")]
            assert left == [], f"并发后残留临时文件: {left}"
            s, _, resp, _ = inst.req("POST", "/reload", body={}, tc="CFG-L06")
            assert s == 200, resp
            s, _, mem, _ = inst.req("GET", "/config/full", tc="CFG-L06")
            disk = inst.disk()
            assert mem["default"]["alias"] == disk["default"]["alias"], f"内存={mem['default']['alias']} 磁盘={disk['default']['alias']}"

        cases = [
            ("TC-CFG-L01", "Linux 实机：全新目录默认配置不落盘、schema 15 组 129 字段、full/basic/health/operations/api_help 同源", l01_fresh_defaults_and_contract),
            ("TC-CFG-L02", "Linux 实机：/config/full 往返与 {raw} 包装、未知键保留、buffer 取整、非法值 400 字段级且不写盘", l02_full_and_invalid),
            ("TC-CFG-L03", "Linux 实机：/config/basic 部分更新与非法 nav_open 整单拒绝、改端口重启（不带 --port）生效", l03_basic_and_port_switch),
            ("TC-CFG-L04", "Linux 实机：/reload 重读/坏 JSON 保旧/字段非法 400/405；10 次原子写 .bak 为上一版且无 .tmp", l04_reload_and_atomic),
            ("TC-CFG-L05", "Linux 实机：损坏配置重启回退 .bak/内置默认，诊断带字段名不泄漏密码，SIGTERM 释放端口", l05_corrupt_recovery),
            ("TC-CFG-L06", "Linux 实机：并发 basic 写 + reload + 读 3 秒无 500/无异常，磁盘合法无残留，内存磁盘最终一致", l06_concurrent_linux),
        ]
        for cid, name, fn in cases:
            runner.check(cid, name, fn)
    finally:
        for x in (inst, inst2):
            if x is not None:
                try:
                    x.stop()
                except Exception:  # noqa: BLE001
                    pass
        try:
            r.get(f"{REMOTE_RUN}/wd-main/manager.log", os.path.join(os.path.dirname(OUTPUT_DIR), "logs", "s1-linux-manager.log"))
        except Exception:  # noqa: BLE001
            pass
        r.close()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())