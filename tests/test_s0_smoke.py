"""S-0 冒烟测试：工程骨架、构建产物、/health 与 /version（对应测试文档 TC-BAS-001 等基础项 + 资源预算）。

运行：py -3 tests/test_s0_smoke.py
端口选择：优先用默认端口 18081；若本机 18081 已被别的进程占用（开发机上旧 v4 实例），
自动改用临时空闲端口，并在输出中注明（默认端口 18081 的绑定在 Linux 测试机 tests/test_s0_linux.py 覆盖）。
环境变量 SBV5_TEST_PORT 可强制指定端口。
"""
from __future__ import annotations

import os
import shutil
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import (  # noqa: E402
    CaseRunner, Manager, OUTPUT_DIR, ROOT, ensure_exe, exe_version, free_port, http_json,
    mk_temp_dir, port_free, tcsession, wait_http,
)

BASE_KEYS = sorted([
    "ok", "tool", "product", "api_enabled", "expired", "display_name", "version",
    "build_utc", "expire_utc", "expire_days", "releases", "contact", "http_port",
    "inbound_ssh_shared", "inbound_ssh_port", "host_ip", "bridge_count",
])


def pick_test_port() -> tuple[int, str]:
    forced = os.environ.get("SBV5_TEST_PORT")
    if forced:
        return int(forced), f"环境变量指定端口 {forced}"
    if port_free(18081):
        return 18081, "默认端口 18081（空闲）"
    return free_port(), "默认端口 18081 被本机其他进程占用，改用临时空闲端口"


def main() -> int:
    exe = ensure_exe()
    port, port_note = pick_test_port()
    print(f"[info] 被测程序: {exe} 版本: {exe_version(exe)} 测试端口: {port}（{port_note}）")
    runner = CaseRunner("S-0 smoke")

    def check_health_body(body: dict, expected_port: int) -> None:
        assert sorted(body.keys()) == BASE_KEYS, f"字段不符: {sorted(body.keys())}"
        for k in ("ok", "api_enabled", "expired", "inbound_ssh_shared"):
            assert isinstance(body[k], bool), f"{k} 应为布尔: {body[k]!r}"
        for k in ("http_port", "inbound_ssh_port", "expire_days", "bridge_count"):
            assert isinstance(body[k], int) and not isinstance(body[k], bool), f"{k} 应为整数: {body[k]!r}"
        for k in ("tool", "product", "display_name", "version", "build_utc", "expire_utc",
                  "releases", "contact", "host_ip"):
            assert isinstance(body[k], str) and body[k] != "", f"{k} 应为非空字符串: {body[k]!r}"
        assert body["ok"] is True and body["api_enabled"] is True and body["expired"] is False, body
        assert body["tool"] == "ssh-bridge", body["tool"]
        assert body["http_port"] == expected_port, f"http_port={body['http_port']} want={expected_port}"
        assert body["inbound_ssh_shared"] is True and body["inbound_ssh_port"] == 2222, body
        assert body["bridge_count"] == 0, body["bridge_count"]
        assert body["expire_days"] == 180, body["expire_days"]
        assert body["version"] != "dev-unknown", f"正式构建版本号异常: {body['version']}"
        assert body["build_utc"].endswith("Z") and body["expire_utc"].endswith("Z"), body
        assert body["expire_utc"] > body["build_utc"], f"过期时间应晚于构建时间: {body['expire_utc']} vs {body['build_utc']}"
        assert body["host_ip"].count(".") == 3, body["host_ip"]

    def tc001_health_version():
        """TC-BAS-001：/health 与 /version 同构、字段与类型完整。"""
        with Manager(exe, port=port, host="127.0.0.1") as m:
            m.start()
            s1, h1, b1, r1 = http_json("GET", m.base_url + "/health",
                                       headers={"X-Agent-Session": tcsession("BAS-001")})
            s2, h2, b2, r2 = http_json("GET", m.base_url + "/version",
                                       headers={"X-Agent-Session": tcsession("BAS-001")})
            assert s1 == 200 and s2 == 200, f"状态码 {s1}/{s2}: {r1!r} {r2!r}"
            assert isinstance(b1, dict) and isinstance(b2, dict), f"非 JSON 对象: {r1!r} {r2!r}"
            check_health_body(b1, port)
            assert sorted(b2.keys()) == BASE_KEYS, f"/version 字段不符: {sorted(b2.keys())}"
            assert b1 == b2, "/health 与 /version 内容应完全一致"
            assert b1["version"] == exe_version(exe), "响应版本号应与 --version 一致"
            ct = h1.get("Content-Type", "")
            assert ct.startswith("application/json"), f"Content-Type 应为 JSON: {ct!r}"
            out = m.stdout()
            assert "[manager]" in out and "EADK SSH Bridge v5" in out, f"启动日志缺少启动行: {out!r}"

    def tc002_unknown_path_and_method():
        """未知路径 404 JSON error；已知路径错误方法 405 JSON error + Allow 头。"""
        with Manager(exe, port=port, host="127.0.0.1") as m:
            m.start()
            s, h, b, raw = http_json("GET", m.base_url + "/no-such-endpoint",
                                     headers={"X-Agent-Session": tcsession("BAS-002")})
            assert s == 404, f"未知路径应 404，实际 {s} {raw!r}"
            assert isinstance(b, dict) and isinstance(b.get("error"), str) and b["error"], f"404 体不符: {raw!r}"
            s, h, b, raw = http_json("POST", m.base_url + "/health", body={},
                                     headers={"X-Agent-Session": tcsession("BAS-002")})
            assert s == 405, f"POST /health 应 405，实际 {s} {raw!r}"
            assert isinstance(b, dict) and b.get("error"), f"405 体不符: {raw!r}"
            assert "GET" in h.get("Allow", ""), f"405 应带 Allow: GET，实际 {h.get('Allow')!r}"
            # HEAD 复用 GET：应 200 且无 body
            s, h, raw = 0, None, None
            import urllib.request
            req = urllib.request.Request(m.base_url + "/health", method="HEAD")
            with urllib.request.urlopen(req, timeout=5) as resp:
                assert resp.status == 200 and resp.read() == b"", "HEAD /health 应 200 且空 body"

    def tc003_version_flag():
        """--version 打印版本号并以 0 退出。"""
        r = subprocess.run([exe, "--version"], capture_output=True, text=True, timeout=10)
        assert r.returncode == 0, f"exit={r.returncode} stderr={r.stderr}"
        parts = r.stdout.strip().split()
        assert len(parts) == 3 and parts[0] == "ssh_bridge_manager", f"输出: {r.stdout!r}"
        assert len(parts[1]) == 15 and parts[1][8] == "-" and parts[1][:8].isdigit() and parts[1][9:].isdigit(), \
            f"版本号格式应为 YYYYMMDD-HHMMSS: {parts[1]!r}"
        assert parts[2].startswith("build=") and parts[2].endswith("Z"), f"输出: {r.stdout!r}"
        assert "dev-unknown" not in r.stdout, f"正式构建不应为 dev-unknown: {r.stdout!r}"

    def tc004_help_flag():
        """--help 打印用法并以 0 退出。"""
        r = subprocess.run([exe, "--help"], capture_output=True, text=True, timeout=10)
        assert r.returncode == 0, f"exit={r.returncode}"
        text = r.stdout + r.stderr
        for token in ("ssh_bridge_manager", "EADK SSH Bridge v5", "work-dir", "port", "host", "version", "console", "用法"):
            assert token in text, f"帮助文本缺少 {token!r}: {text!r}"

    def tc005_custom_port_and_empty_dir():
        """拷到全新空目录、默认工作目录=exe 所在目录启动，自定义端口生效，退出后端口释放。"""
        tmp = mk_temp_dir("sbv5-portable-")
        try:
            name = "ssh_bridge_manager.exe" if os.name == "nt" else "ssh_bridge_manager"
            exe2 = os.path.join(tmp, name)
            shutil.copy2(exe, exe2)
            p2 = free_port()
            p = subprocess.Popen([exe2, "--port", str(p2), "--host", "127.0.0.1"],
                                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL, cwd=tmp)
            try:
                assert wait_http(f"http://127.0.0.1:{p2}/health", 15), "新目录实例未就绪"
                s, _, b, _ = http_json("GET", f"http://127.0.0.1:{p2}/health",
                                       headers={"X-Agent-Session": tcsession("BAS-005")})
                assert s == 200 and b["http_port"] == p2, f"自定义端口未生效: {b}"
                assert b["version"] == exe_version(exe2), "版本不一致（可能连到了别的进程）"
            finally:
                p.terminate()
                try:
                    p.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait(timeout=5)
            out = p.stdout.read().decode("utf-8", errors="replace") if p.stdout else ""
            assert f"work-dir={os.path.realpath(tmp)}" in out or tmp in out, f"默认工作目录应为 exe 所在目录: {out!r}"
            # 退出后端口应被释放
            for _ in range(50):
                if port_free(p2):
                    break
                import time as _t
                _t.sleep(0.1)
            assert port_free(p2), f"进程退出后端口 {p2} 未释放"
        finally:
            shutil.rmtree(tmp, ignore_errors=True)

    def tc006_port_conflict():
        """端口被占用时进程快速失败（非 0 退出）并给出错误信息。"""
        p2 = free_port()
        with Manager(exe, port=p2, host="127.0.0.1") as m:
            m.start()
            tmp = mk_temp_dir("sbv5-conflict-")
            try:
                r = subprocess.run([exe, "--work-dir", tmp, "--host", "127.0.0.1", "--port", str(p2)],
                                   capture_output=True, text=True, timeout=15)
                assert r.returncode != 0, f"端口冲突应以非 0 退出，实际 {r.returncode}"
                out = r.stdout + r.stderr
                assert "fatal" in out and ("失败" in out or "bind" in out.lower()), f"应输出错误信息: {out!r}"
            finally:
                shutil.rmtree(tmp, ignore_errors=True)

    def tc007_linux_binary_is_static():
        """Linux 产物存在、是 ELF、由 checkstatic 判定纯静态。"""
        linux_bin = os.path.join(OUTPUT_DIR, "linux", "ssh_bridge_manager")
        assert os.path.isfile(linux_bin), f"缺少 Linux 产物 {linux_bin}"
        with open(linux_bin, "rb") as f:
            magic = f.read(4)
        assert magic == b"\x7fELF", f"Linux 产物不是 ELF: {magic!r}"
        go = os.environ.get("GOEXE") or r"C:\Tools\go\bin\go.exe"
        env = dict(os.environ, CGO_ENABLED="0")
        env.pop("GOOS", None)
        env.pop("GOARCH", None)
        r = subprocess.run([go, "run", "./tools/checkstatic", linux_bin], cwd=ROOT, capture_output=True,
                           text=True, timeout=120, env=env)
        assert r.returncode == 0 and "PASS" in r.stdout, f"checkstatic 失败 rc={r.returncode}: {r.stdout} {r.stderr}"

    def tc008_resource_budget():
        """资源预算：Windows 二进制 ≤20MB；空载 RSS ≤20MB；空载 CPU 占用 <1%（3 秒内 CPU 时间增量 <30ms）。"""
        size = os.path.getsize(exe)
        assert size <= 20 * 1024 * 1024, f"二进制体积 {size} 超过 20MB"
        with Manager(exe, port=port, host="127.0.0.1") as m:
            m.start()
            import time as _t
            _t.sleep(0.5)  # 让启动期抖动结束
            rss_kb = ps_rss_kb(m.proc.pid)
            assert rss_kb is not None, "读取 RSS 失败"
            assert rss_kb <= 20 * 1024, f"空载 RSS {rss_kb} KB 超过 20MB"
            cpu0 = ps_cpu_seconds(m.proc.pid)
            _t.sleep(3.0)
            cpu1 = ps_cpu_seconds(m.proc.pid)
            used = max(0.0, cpu1 - cpu0)
            assert used < 0.03, f"空载 3 秒 CPU 时间 {used:.3f}s（应 <0.03s，即 <1%）"
            print(f"[info] Windows 二进制 {size / 1024 / 1024:.2f} MB, 空载 RSS {rss_kb / 1024:.2f} MB, 3s CPU 时间 {used * 1000:.1f} ms")

    cases = [
        ("TC-BAS-001", f"/health 与 /version 同构、字段/类型/取値完整（端口 {port}）", tc001_health_version),
        ("TC-BAS-002", "未知路径 404 / 错误方法 405 / HEAD 复用 GET", tc002_unknown_path_and_method),
        ("TC-BAS-003", "--version 打印版本并退出 0（版本号格式 YYYYMMDD-HHMMSS）", tc003_version_flag),
        ("TC-BAS-004", "--help 打印用法并退出 0", tc004_help_flag),
        ("TC-BAS-005", "复制到空目录便携启动：默认工作目录=exe 所在目录，自定义端口生效，退出释放端口", tc005_custom_port_and_empty_dir),
        ("TC-BAS-006", "端口冲突快速失败并报错", tc006_port_conflict),
        ("TC-BAS-007", "Linux 产物为纯静态 ELF（checkstatic 通过）", tc007_linux_binary_is_static),
        ("TC-RES-001", "资源预算：二进制 ≤20MB、空载 RSS ≤20MB、空载 CPU <1%", tc008_resource_budget),
    ]
    for cid, name, fn in cases:
        runner.check(cid, name, fn)
    return runner.summary()


def ps_rss_kb(pid: int) -> int | None:
    r = subprocess.run(["powershell", "-NoProfile", "-Command",
                        f"(Get-Process -Id {pid}).WorkingSet64"],
                       capture_output=True, text=True, timeout=20)
    try:
        return int(r.stdout.strip()) // 1024
    except ValueError:
        return None


def ps_cpu_seconds(pid: int) -> float:
    r = subprocess.run(["powershell", "-NoProfile", "-Command",
                        f"(Get-Process -Id {pid}).TotalProcessorTime.TotalSeconds"],
                       capture_output=True, text=True, timeout=20)
    return float(r.stdout.strip())


if __name__ == "__main__":
    sys.exit(main())