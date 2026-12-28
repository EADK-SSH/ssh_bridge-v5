"""远程 Linux 测试机轻量封装（paramiko）。仅测试阶段使用，被测程序本身不依赖它。

连接配置读取顺序：
  1. 环境变量 SBV5_REMOTE_HOST / SBV5_REMOTE_PORT / SBV5_REMOTE_USER / SBV5_REMOTE_PASS
  2. 过程产物目录下的 remote.json（<work>/remote.json，不进 git）
     默认值为 {"host":"172.16.22.151","port":22,"user":"root","password":"Ncti2023"}

命令行用法（在工程根目录用过程产物目录的 venv python 运行）：
  python tests/remote.py "ps aux | grep ssh_bridge"
  python tests/remote.py put  <本地文件> <远端路径>
"""
from __future__ import annotations

import json
import os
import sys

from harness import WORK_ROOT


DEFAULT_ROOT = "/root/ssh-bridge-v5_work"


def load_remote_config() -> dict:
    cfg = {"host": "172.16.22.151", "port": 22, "user": "root", "password": "Ncti2023",
           "root": DEFAULT_ROOT}
    try:
        with open(os.path.join(WORK_ROOT, "remote.json"), "r", encoding="utf-8") as f:
            cfg.update(json.load(f))
    except OSError:
        pass
    for key, env in (("host", "SBV5_REMOTE_HOST"), ("port", "SBV5_REMOTE_PORT"),
                     ("user", "SBV5_REMOTE_USER"), ("password", "SBV5_REMOTE_PASS"),
                     ("root", "SBV5_REMOTE_ROOT"), ("key_filename", "SBV5_REMOTE_KEY")):
        if os.environ.get(env):
            cfg[key] = int(os.environ[env]) if key == "port" else os.environ[env]
    return cfg


class Remote:
    """一次 SSH 连接；可执行命令、上传/下载文件。"""

    def __init__(self, cfg: dict | None = None):
        import paramiko  # 延迟导入：本机跑 mock/单测时不强依赖 paramiko

        self.cfg = cfg or load_remote_config()
        self.remote_root = self.cfg.get("root") or DEFAULT_ROOT
        self._ssh = paramiko.SSHClient()
        self._ssh.set_missing_host_key_policy(paramiko.AutoAddPolicy())
        key_filename = self.cfg.get("key_filename") or None
        password = self.cfg.get("password") or None
        self._ssh.connect(self.cfg["host"], port=int(self.cfg["port"]), username=self.cfg["user"],
                          password=password, key_filename=key_filename,
                          look_for_keys=not key_filename, allow_agent=not key_filename,
                          timeout=15, banner_timeout=15, auth_timeout=15)
        self._sftp = None

    def rewrite(self, path: str) -> str:
        """把脚本里固定的 /root/ssh-bridge-v5_work 根目录映射到 remote.json 指定目录。"""
        if path.startswith(DEFAULT_ROOT):
            return self.remote_root.rstrip("/") + path[len(DEFAULT_ROOT):]
        return path

    def run(self, cmd: str, timeout: float = 60.0, check: bool = False, get_pty: bool = False) -> tuple[int, str, str]:
        """执行远端命令，返回 (exit_code, stdout, stderr)。"""
        cmd = cmd.replace(DEFAULT_ROOT, self.remote_root.rstrip("/"))
        # Linux 测试版本端口隔离：发现服务两族 UDP 端口也避开旧正式版的 18071/38472。
        cmd = "export EADK_DISCOVERY_PORT=39071 EADK_DISCOVERY_SSHBM_PORT=39472; " + cmd
        transport = self._ssh.get_transport()
        chan = transport.open_session(timeout=15)
        chan.settimeout(timeout)
        if get_pty:
            chan.get_pty()
        chan.exec_command(cmd)
        out, err = bytearray(), bytearray()
        import select
        import time as _t
        deadline = _t.time() + timeout
        while True:
            moved = False
            while chan.recv_ready():
                out += chan.recv(65536)
                moved = True
            while chan.recv_stderr_ready():
                err += chan.recv_stderr(65536)
                moved = True
            if chan.exit_status_ready() and not chan.recv_ready() and not chan.recv_stderr_ready():
                break
            if _t.time() > deadline:
                chan.close()
                raise TimeoutError(f"远端命令超时 {timeout}s: {cmd}")
            if not moved:
                _t.sleep(0.02)
        rc = chan.recv_exit_status()
        chan.close()
        stdout = out.decode("utf-8", errors="replace")
        stderr = err.decode("utf-8", errors="replace")
        if check and rc != 0:
            raise RuntimeError(f"远端命令失败 rc={rc}: {cmd}\nstdout: {stdout}\nstderr: {stderr}")
        return rc, stdout, stderr

    def sftp(self):
        if self._sftp is None:
            self._sftp = self._ssh.open_sftp()
        return self._sftp

    def put(self, local: str, remote: str, mode: int | None = None) -> None:
        remote = self.rewrite(remote)
        sftp = self.sftp()
        self.run(f"mkdir -p '{os.path.dirname(remote)}'", check=True)
        sftp.put(local, remote)
        if mode is not None:
            sftp.chmod(remote, mode)

    def get(self, remote: str, local: str) -> None:
        remote = self.rewrite(remote)
        os.makedirs(os.path.dirname(os.path.abspath(local)), exist_ok=True)
        self.sftp().get(remote, local)

    def close(self) -> None:
        if self._sftp is not None:
            self._sftp.close()
            self._sftp = None
        self._ssh.close()

    def __enter__(self) -> "Remote":
        return self

    def __exit__(self, *exc) -> None:
        self.close()


def main(argv: list[str]) -> int:
    with Remote() as r:
        if len(argv) >= 4 and argv[1] == "put":
            r.put(argv[2], argv[3], mode=0o755)
            print("uploaded", argv[3])
            return 0
        if len(argv) >= 2:
            rc, out, err = r.run(" ".join(argv[1:]), timeout=120)
            sys.stdout.write(out)
            sys.stderr.write(err)
            return rc
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))