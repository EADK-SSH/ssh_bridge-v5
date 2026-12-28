"""ssh-bridge-v5 集成测试公共夹具（只用 Python 标准库，无第三方依赖）。

用法（在工程根目录）：
    py -3 tests/test_s0_smoke.py

约定（测试文档 §0 总则）：
  * 每个业务请求带 X-Agent-Session: tc-<用例编号>-<随机后缀>；
  * 每条用例独立判定 PASS / FAIL，不重试到过；
  * 测试结束进程退出码：0=全过，1=有失败。
"""
from __future__ import annotations

import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import uuid

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(TESTS_DIR)
# 所有构建/测试过程产物都在源码仓库之外：<项目根>/ssh-bridge-v5_work（可用 SBV5_WORK 覆盖）。
# 源码目录只保留源码与归档文档（docs/spec、docs/进度台账.md 等）。
WORK_ROOT = os.environ.get("SBV5_WORK") or os.path.join(os.path.dirname(ROOT), "ssh-bridge-v5_work")
OUTPUT_DIR = os.path.join(WORK_ROOT, "output")
TEST_TMP = os.path.join(WORK_ROOT, "test-tmp")
REPORT_DIR = os.path.join(WORK_ROOT, "test-reports")
for _d in (OUTPUT_DIR, TEST_TMP, REPORT_DIR):
    os.makedirs(_d, exist_ok=True)
IS_WIN = os.name == "nt"
EXE_NAME = "ssh_bridge_manager.exe" if IS_WIN else "ssh_bridge_manager"
DEFAULT_EXE = os.path.join(OUTPUT_DIR, EXE_NAME)


# 测试专用端口段（与正式发行版 18081/18087/7321/7322/2222 全隔离；固定服务用 39082-39099（39081 在本机被其他应用占用，避开），动态端子在 39100-39499/39700-39999）。
_TEST_PORT_RANGES = (range(39100, 39500), range(39700, 39999))
_TEST_PORT_CURSOR = [39100]


def free_port() -> int:
    """在测试专用端口段内分配一个当前空闲的本地端口（避开正式发行版默认端口段）。"""
    flat = list(_TEST_PORT_RANGES[0]) + list(_TEST_PORT_RANGES[1])
    cur = _TEST_PORT_CURSOR[0]
    try:
        idx = flat.index(cur)
    except ValueError:
        idx = 0
    for k in range(len(flat)):
        p = flat[(idx + k) % len(flat)]
        if port_free(p, "127.0.0.1"):
            _TEST_PORT_CURSOR[0] = flat[(idx + k + 1) % len(flat)]
            return p
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def mk_temp_dir(prefix: str = "sbv5-") -> str:
    """在过程产物目录的 test-tmp 下建一个临时目录（不落在源码仓库里）。"""
    os.makedirs(TEST_TMP, exist_ok=True)
    return tempfile.mkdtemp(prefix=prefix, dir=TEST_TMP)


def exe_version(exe: str | None = None) -> str:
    """执行 `exe --version` 取构建版本号（第二列）。"""
    r = subprocess.run([exe or DEFAULT_EXE, "--version"], capture_output=True, text=True, timeout=10)
    if r.returncode != 0:
        raise RuntimeError(f"--version 失败 rc={r.returncode}: {r.stdout} {r.stderr}")
    parts = r.stdout.strip().split()
    return parts[1] if len(parts) >= 2 else ""


def port_free(port: int, host: str = "0.0.0.0") -> bool:
    """端口是否真的空闲：0.0.0.0 与 127.0.0.1 都能真正绑定。
    （Windows 上别的进程只监听 127.0.0.1 时，0.0.0.0 仍可能绑定成功，所以必须两个都测。）"""
    for h in (host, "127.0.0.1"):
        s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        try:
            if not IS_WIN:
                s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.bind((h, port))
        except OSError:
            return False
        finally:
            s.close()
    return True


def tcsession(tc_id: str) -> str:
    """生成符合总则要求的测试会话号。"""
    return f"tc-{tc_id}-{uuid.uuid4().hex[:8]}"


def http_request(method: str, url: str, body=None, headers: dict | None = None, timeout: float = 10.0):
    """发一个 HTTP 请求，返回 (status, headers_dict, raw_bytes)。HTTP 错误码不抛异常。"""
    hdrs = dict(headers or {})
    data = None
    if body is not None:
        if isinstance(body, (dict, list)):
            data = json.dumps(body).encode("utf-8")
            hdrs.setdefault("Content-Type", "application/json")
        elif isinstance(body, str):
            data = body.encode("utf-8")
        else:
            data = body
    req = urllib.request.Request(url, data=data, method=method, headers=hdrs)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, dict(resp.headers), resp.read()
    except urllib.error.HTTPError as e:
        return e.code, dict(e.headers), e.read()


def http_json(method: str, url: str, body=None, headers: dict | None = None, timeout: float = 10.0):
    """返回 (status, headers_dict, parsed_json_or_None, raw_bytes)。"""
    status, hdrs, raw = http_request(method, url, body, headers, timeout)
    try:
        parsed = json.loads(raw.decode("utf-8")) if raw else None
    except Exception:
        parsed = None
    return status, hdrs, parsed, raw


def wait_port(host: str, port: int, deadline: float = 15.0) -> bool:
    end = time.time() + deadline
    while time.time() < end:
        try:
            with socket.create_connection((host, port), timeout=0.3):
                return True
        except OSError:
            time.sleep(0.05)
    return False


def wait_http(url: str, deadline: float = 15.0) -> bool:
    end = time.time() + deadline
    while time.time() < end:
        try:
            status, _, _ = http_request("GET", url, timeout=1.0)
            if status == 200:
                return True
        except Exception:
            pass
        time.sleep(0.05)
    return False


class Manager:
    """管理一个被测 ssh_bridge_manager 子进程及其独立工作目录。"""

    def __init__(self, exe: str | None = None, work_dir: str | None = None, port: int = 39082,
                 host: str = "127.0.0.1", extra_args: list[str] | None = None, keep_dir: bool = False):
        self.exe = exe or DEFAULT_EXE
        self.port = port
        self.host = host
        self.extra_args = list(extra_args or [])
        self._own_dir = work_dir is None
        self.work_dir = work_dir or tempfile.mkdtemp(prefix="sbv5-test-", dir=TEST_TMP)
        self.keep_dir = keep_dir
        self.proc: subprocess.Popen | None = None
        self.log_path = os.path.join(self.work_dir, "manager_stdout.log")
        self._log_fh = None

    @property
    def base_url(self) -> str:
        return f"http://{self.host}:{self.port}"

    def start(self, wait: bool = True, timeout: float = 15.0) -> "Manager":
        """启动进程并等待就绪。就绪判据：本进程仍存活 且 /health 返回的 version 等于本 exe 的 --version。
        （防止端口上已有别的旧实例时误把别的服务当作自己已就绪。）"""
        want = exe_version(self.exe)
        args = [self.exe, "--work-dir", self.work_dir, "--host", self.host, "--port", str(self.port)] + self.extra_args
        self._log_fh = open(self.log_path, "wb")
        self.proc = subprocess.Popen(args, stdout=self._log_fh, stderr=subprocess.STDOUT,
                                     stdin=subprocess.DEVNULL, cwd=self.work_dir)
        if not wait:
            return self
        end = time.time() + timeout
        while time.time() < end:
            if self.proc.poll() is not None:
                raise RuntimeError(f"manager 提前退出 rc={self.proc.returncode}: {self.stdout()}")
            try:
                status, _, body, _ = http_json("GET", self.base_url + "/health", timeout=1.0)
                if status == 200 and isinstance(body, dict) and body.get("version") == want:
                    return self
            except Exception:
                pass
            time.sleep(0.05)
        raise RuntimeError(f"manager 未在 {timeout}s 内就绪: {self.stdout()}")

    def stdout(self) -> str:
        try:
            with open(self.log_path, "rb") as f:
                return f.read().decode("utf-8", errors="replace")
        except OSError:
            return ""

    def stop(self) -> None:
        if self.proc is not None and self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait(timeout=5)
        if self._log_fh:
            self._log_fh.close()
            self._log_fh = None

    def cleanup(self) -> None:
        self.stop()
        if self._own_dir and not self.keep_dir:
            shutil.rmtree(self.work_dir, ignore_errors=True)

    def __enter__(self) -> "Manager":
        return self

    def __exit__(self, *exc) -> None:
        self.cleanup()


class CaseRunner:
    """极简断言/统计器：逐条打印 PASS/FAIL，最后汇总。"""

    def __init__(self, suite: str):
        self.suite = suite
        self.total = 0
        self.failed = 0
        self.failures: list[str] = []

    def check(self, case_id: str, name: str, fn) -> bool:
        only = os.environ.get("SBV5_ONLY", "").strip()
        if only and not any(tok.strip() in case_id for tok in only.split(",") if tok.strip()):
            print(f"SKIP {case_id} {name}")
            return True
        self.total += 1
        try:
            fn()
            print(f"PASS {case_id} {name}")
            return True
        except AssertionError as e:
            self.failed += 1
            self.failures.append(f"{case_id} {name}: {e}")
            print(f"FAIL {case_id} {name}: {e}")
            if os.environ.get("SBV5_TRACE"):
                import traceback
                traceback.print_exc()
            return False
        except Exception as e:  # noqa: BLE001
            self.failed += 1
            self.failures.append(f"{case_id} {name}: {type(e).__name__}: {e}")
            print(f"FAIL {case_id} {name}: {type(e).__name__}: {e}")
            if os.environ.get("SBV5_TRACE"):
                import traceback
                traceback.print_exc()
            return False

    def summary(self) -> int:
        print(f"\n===== {self.suite}: {self.total - self.failed}/{self.total} 通过, {self.failed} 失败 =====")
        for f in self.failures:
            print("  FAILED:", f)
        return 0 if self.failed == 0 else 1


def ensure_exe(path: str | None = None) -> str:
    exe = path or DEFAULT_EXE
    if not os.path.isfile(exe):
        raise SystemExit(f"找不到被测程序 {exe}，请先执行 build\\build.bat")
    return exe


if __name__ == "__main__":
    print("harness 仅作库使用；请运行 tests/test_*.py")
    sys.exit(0)


