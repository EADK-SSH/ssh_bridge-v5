"""S-0 Linux 实机验证：把 Linux 产物上传到 172.16.22.151，在测试专用端口 39089 实跑并验证。

前置：远程 v4 服务已停止；测试使用专用端口 39089，不占用正式发行版默认 18081。
运行（用过程产物目录的 venv python，带 paramiko）：
  python tests/test_s0_linux.py
"""
from __future__ import annotations

import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import (  # noqa: E402
    CaseRunner, OUTPUT_DIR, ROOT, ensure_exe, exe_version, http_json, tcsession,
)
from remote import Remote, load_remote_config  # noqa: E402

BASE_KEYS = sorted([
    "ok", "tool", "product", "api_enabled", "expired", "display_name", "version",
    "build_utc", "expire_utc", "expire_days", "releases", "contact", "http_port",
    "inbound_ssh_shared", "inbound_ssh_port", "host_ip", "bridge_count",
])
REMOTE_BIN = "/root/ssh-bridge-v5_work/output/linux/ssh_bridge_manager"
REMOTE_RUN = "/root/ssh-bridge-v5_work/run-s0"
REMOTE_LOG = REMOTE_RUN + "/manager.log"


def main() -> int:
    local_linux = ensure_exe(os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager"))
    cfg = load_remote_config()
    host = cfg["host"]
    base = f"http://{host}:39089"
    want_version = ""  # 远端 Linux 二进制自身版本（在 put 后由远端 --version 解析）
    runner = CaseRunner("S-0 linux 实机")

    r = Remote(cfg)
    pid = None
    try:
        r.put(local_linux, REMOTE_BIN, mode=0o755)
        rc, vout, verr = r.run(f"'{REMOTE_BIN}' --version")
        parts = vout.strip().split()
        assert rc == 0 and len(parts) >= 2, f"远端 Linux 二进制 --version 失败: rc={rc} out={vout!r} err={verr!r}"
        want_version = parts[1]

        def l01_default_port_health():
            """Linux 测试专用端口 39089 启动；/health 与 /version 同构、字段/类型正确、版本与构建一致。"""
            nonlocal pid
            rc, out, err = r.run(f"ss -ltn '( sport = :39089 )' | tail -n +2 | wc -l")
            assert out.strip() == "0", f"远程 39089 仍被占用（测试端口被占？）: {out!r}"
            r.run(f"rm -rf '{REMOTE_RUN}' && mkdir -p '{REMOTE_RUN}'", check=True)
            rc, out, err = r.run(f"cd '{REMOTE_RUN}'; nohup '{REMOTE_BIN}' --work-dir '{REMOTE_RUN}' --host 0.0.0.0 --port 39089 > '{REMOTE_LOG}' 2>&1 < /dev/null & echo $!", timeout=15)
            pid = int(out.strip().splitlines()[-1])
            deadline = time.time() + 15
            last = None
            while time.time() < deadline:
                try:
                    s1, h1, b1, _ = http_json("GET", base + "/health", headers={"X-Agent-Session": tcsession("BAS-L01")}, timeout=2)
                    if s1 == 200 and isinstance(b1, dict) and b1.get("version") == want_version:
                        break
                except Exception as e:  # noqa: BLE001
                    last = e
                time.sleep(0.1)
            else:
                rc, log, _ = r.run(f"cat '{REMOTE_LOG}' 2>/dev/null; ps -p {pid} -o pid,cmd 2>/dev/null")
                raise AssertionError(f"远程 instance 未就绪: {last}; log={log!r}")
            s2, _, b2, _ = http_json("GET", base + "/version", headers={"X-Agent-Session": tcsession("BAS-L01")}, timeout=5)
            assert s2 == 200 and isinstance(b2, dict) and b2 == b1, "/version 与 /health 应完全一致"
            assert sorted(b1.keys()) == BASE_KEYS, f"字段不符: {sorted(b1.keys())}"
            for k in ("ok", "api_enabled", "expired", "inbound_ssh_shared"):
                assert isinstance(b1[k], bool), f"{k} 应为布尔: {b1[k]!r}"
            for k in ("http_port", "inbound_ssh_port", "expire_days", "bridge_count"):
                assert isinstance(b1[k], int) and not isinstance(b1[k], bool), f"{k} 应为整数: {b1[k]!r}"
            assert b1["ok"] is True and b1["api_enabled"] is True and b1["expired"] is False, b1
            assert b1["tool"] == "ssh-bridge" and b1["http_port"] == 39089, b1
            assert b1["inbound_ssh_shared"] is True and b1["inbound_ssh_port"] == 2222 and b1["bridge_count"] == 0, b1
            assert b1["expire_days"] == 180 and b1["version"] == want_version, b1
            assert b1["host_ip"].count(".") == 3 and not b1["host_ip"].startswith("127."), f"host_ip 应为非回环 IPv4: {b1['host_ip']}"
            assert h1.get("Content-Type", "").startswith("application/json"), h1.get("Content-Type")
            rc, log, _ = r.run(f"cat '{REMOTE_LOG}'")
            assert "[manager]" in log and "EADK SSH Bridge v5" in log, f"启动日志: {log!r}"

        def l02_404_405():
            s, _, b, raw = http_json("GET", base + "/no-such", headers={"X-Agent-Session": tcsession("BAS-L02")})
            assert s == 404 and isinstance(b, dict) and b.get("error"), f"404: {s} {raw!r}"
            s, h, b, raw = http_json("POST", base + "/health", body={}, headers={"X-Agent-Session": tcsession("BAS-L02")})
            assert s == 405 and isinstance(b, dict) and b.get("error") and "GET" in h.get("Allow", ""), f"405: {s} {raw!r} {h}"

        def l03_cli_flags():
            rc, out, err = r.run(f"'{REMOTE_BIN}' --version")
            assert rc == 0 and want_version in out and "dev-unknown" not in out, f"--version: {rc} {out!r} {err!r}"
            rc, out, err = r.run(f"'{REMOTE_BIN}' --help")
            assert rc == 0 and "work-dir" in (out + err) and "用法" in (out + err), f"--help: {rc} {out!r} {err!r}"

        def l04_static_linkage():
            rc, out, err = r.run(f"ldd '{REMOTE_BIN}' 2>&1; file '{REMOTE_BIN}' 2>/dev/null | head -1; uname -m")
            assert ("not a dynamic executable" in out) or ("statically linked" in out) or ("静态链接" in out), f"ldd: {out!r} {err!r}"
            rc, out, _ = r.run(f"readelf -d '{REMOTE_BIN}' 2>&1 | grep -c NEEDED || true")
            assert out.strip() in ("0", ""), f"不应有 NEEDED: {out!r}"

        def l05_resource_budget():
            rc, out, _ = r.run(f"stat -c %s '{REMOTE_BIN}'; ps -p {pid} -o rss=; getconf CLK_TCK")
            lines = [x.strip() for x in out.strip().splitlines() if x.strip()]
            size, rss_kb, hz = int(lines[0]), int(lines[1]), int(lines[2])

            def cpu_ticks():
                rc2, o, _ = r.run(f"awk '{{print $14+$15}}' /proc/{pid}/stat")
                return int(o.strip())
            t0 = cpu_ticks()
            time.sleep(3.0)
            t1 = cpu_ticks()
            used = max(0, t1 - t0) / hz
            print(f"[info] Linux 二进制 {size / 1024 / 1024:.2f} MB, 空载 RSS {rss_kb / 1024:.2f} MB, 3s CPU 时间 {used * 1000:.1f} ms")
            assert size <= 20 * 1024 * 1024, f"Linux 二进制 {size} 超过 20MB"
            assert rss_kb <= 20 * 1024, f"空载 RSS {rss_kb} KB 超过 20MB"
            assert used < 0.03, f"空载 3 秒 CPU 时间 {used:.3f}s（应 <0.03s）"

        def l06_graceful_sigterm():
            """SIGTERM 优雅退出：5 秒内退出，日志含退出提示，端口 39089 释放。"""
            nonlocal pid
            r.run(f"kill -TERM {pid}")
            deadline = time.time() + 5
            while time.time() < deadline:
                rc, out, _ = r.run(f"ps -p {pid} -o pid= 2>/dev/null | wc -l")
                if out.strip() == "0":
                    break
                time.sleep(0.1)
            else:
                raise AssertionError(f"SIGTERM 后进程 {pid} 未在 5 秒内退出")
            rc, log, _ = r.run(f"cat '{REMOTE_LOG}'")
            assert "正在退出" in log, f"日志缺少优雅退出提示: {log!r}"
            deadline = time.time() + 5
            while time.time() < deadline:
                rc, out, _ = r.run("ss -ltn '( sport = :39089 )' | tail -n +2 | wc -l")
                if out.strip() == "0":
                    break
                time.sleep(0.1)
            assert out.strip() == "0", "退出后 39089 未释放"
            # 把远程日志取回过程产物目录留档
            try:
                r.get(REMOTE_LOG, os.path.join(os.path.dirname(OUTPUT_DIR), "logs", "s0-linux-manager.log"))
            except Exception:  # noqa: BLE001
                pass

        cases = [
            ("TC-BAS-L01", "远程 Linux 实机：测试专用端口 39089 启动，/health 与 /version 同构且字段/类型/版本正确", l01_default_port_health),
            ("TC-BAS-L02", "远程 Linux：未知路径 404 / 错误方法 405 JSON error", l02_404_405),
            ("TC-BAS-L03", "远程 Linux：--version / --help 正常退出 0", l03_cli_flags),
            ("TC-BAS-L04", "远程 Linux：ldd 确认非动态可执行、无 NEEDED（纯静态实机验证）", l04_static_linkage),
            ("TC-RES-L01", "远程 Linux 资源预算：二进制 ≤20MB、空载 RSS ≤20MB、空载 CPU <1%", l05_resource_budget),
            ("TC-BAS-L05", "远程 Linux：SIGTERM 优雅退出，日志提示并释放端口", l06_graceful_sigterm),
        ]
        for cid, name, fn in cases:
            runner.check(cid, name, fn)
    finally:
        if pid:
            r.run(f"kill -TERM {pid} 2>/dev/null; sleep 0.5; kill -KILL {pid} 2>/dev/null; true")
        r.close()
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())