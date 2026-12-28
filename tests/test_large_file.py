"""TC-FILE-027 超大文件（默认 5GiB / 5.5GiB）Share 流式上传下载与完整性实测。

纯标准库脚本，可本机 Windows 运行，也可上传到 Linux 远端直接对本机 Manager 运行。
覆盖：/share/upload 流式 multipart 上传 → /tftp/md5 → /share/<path> 与 /tftp/download 流式下载
SHA-256/MD5 比对 → 上传期间 /health 并发探活 → Manager RSS 采样 → 断连半成品清理 →
/tftp/upload 超 33,553,920 限制拒绝 → /tftp/delete 清理。
"""
from __future__ import annotations

import argparse
import hashlib
import http.client
import json
import os
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse

CHUNK = 1 << 20
BOUNDARY = "----sbv5largefileboundary5GiB"


def free_port() -> int:
    # 固定使用 39850–39950 测试专用端口段（避开 39450–39705 的 4h 长稳端口与 39xxx 其他套件）
    for p in range(39850, 39951):
        s = socket.socket()
        try:
            s.bind(("127.0.0.1", p))
            s.close()
            return p
        except OSError:
            s.close()
    return 39950


def wait_health(port: int, timeout: float = 15) -> None:
    end = time.time() + timeout
    last = ""
    while time.time() < end:
        try:
            c = http.client.HTTPConnection("127.0.0.1", port, timeout=1)
            c.request("GET", "/health")
            r = c.getresponse()
            body = r.read()
            c.close()
            if r.status == 200 and json.loads(body).get("ok") is True:
                return
            last = f"{r.status} {body[:100]}"
        except Exception as e:  # noqa: BLE001
            last = str(e)
        time.sleep(0.05)
    raise RuntimeError(f"manager not ready: {last}")


def http_json(port: int, method: str, path: str, body=None, timeout: float = 60):
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
    headers = {"X-Agent-Session": "large-file-test"}
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    c.request(method, path, body=data, headers=headers)
    r = c.getresponse()
    raw = r.read()
    c.close()
    try:
        parsed = json.loads(raw) if raw else None
    except Exception:  # noqa: BLE001
        parsed = None
    return r.status, parsed, raw


def read_rss_kb(pid: int) -> int:
    if os.name == "nt":
        try:
            out = subprocess.check_output(
                ["tasklist", "/FI", f"PID eq {pid}", "/FO", "CSV", "/NH"],
                stderr=subprocess.DEVNULL, timeout=5,
            ).decode("gbk", "replace")
            m = re.search(r'"([\d.,]+)\s*K"', out)
            if m:
                return int(m.group(1).replace(",", "").replace(".", ""))
        except Exception:  # noqa: BLE001
            return 0
        return 0
    try:
        with open(f"/proc/{pid}/status", "r", encoding="utf-8") as f:
            for line in f:
                if line.startswith("VmRSS:"):
                    return int(line.split()[1])
    except OSError:
        pass
    return 0


def build_chunk(base: bytes, idx: int, n: int) -> bytes:
    # 1MiB 随机底 + 每块头部写入唯一序号：非全零、可检测截断/错位，且不引入大内存放大
    c = bytearray(base[:n])
    if n >= 32:
        c[0:16] = struct.pack("<QQ", idx, idx ^ (n << 8))
        c[-16:] = struct.pack("<QQ", idx + 1, 0x5A5A5A5A)
    return bytes(c)


def stream_upload(port: int, size: int, name: str, health_stats: dict):
    preamble = (
        f"--{BOUNDARY}\r\n"
        f'Content-Disposition: form-data; name="file"; filename="{name}"\r\n'
        f"Content-Type: application/octet-stream\r\n\r\n"
    ).encode()
    epilogue = f"\r\n--{BOUNDARY}--\r\n".encode()
    total_len = len(preamble) + size + len(epilogue)
    md5 = hashlib.md5()
    sha = hashlib.sha256()
    base = os.urandom(CHUNK)
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=600)
    conn.putrequest("POST", "/share/upload", skip_host=True)
    conn.putheader("Host", f"127.0.0.1:{port}")
    conn.putheader("Content-Type", f"multipart/form-data; boundary={BOUNDARY}")
    conn.putheader("Content-Length", str(total_len))
    conn.putheader("X-Agent-Session", "large-file-test")
    conn.endheaders()
    conn.send(preamble)
    sent = 0
    idx = 0
    t0 = time.time()
    while sent < size:
        n = min(CHUNK, size - sent)
        c = build_chunk(base, idx, n)
        conn.send(c)
        md5.update(c)
        sha.update(c)
        sent += n
        idx += 1
    conn.send(epilogue)
    r = conn.getresponse()
    raw = r.read()
    conn.close()
    dur = time.time() - t0
    if r.status != 200:
        raise AssertionError(f"upload failed {r.status} {raw[:500]!r}")
    body = json.loads(raw)
    assert body.get("ok") is True and body.get("count") == 1, body
    item = body["files"][0]
    assert item["name"] == name and item["size"] == size, item
    assert item["md5"] == md5.hexdigest(), (item["md5"], md5.hexdigest())
    return {"md5": md5.hexdigest(), "sha256": sha.hexdigest(), "upload_sec": round(dur, 2),
            "mbps": round(size / 1e6 / max(dur, 0.001), 1)}


def stream_download(port: int, path: str, size: int):
    md5 = hashlib.md5()
    sha = hashlib.sha256()
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=600)
    c.request("GET", path, headers={"X-Agent-Session": "large-file-test"})
    r = c.getresponse()
    if r.status != 200:
        raw = r.read(500)
        raise AssertionError(f"download {path} failed {r.status} {raw!r}")
    if path.startswith("/share/"):
        cd = r.getheader("Content-Disposition") or ""
        assert "attachment" in cd.lower(), cd
        assert (r.getheader("X-Content-Type-Options") or "").lower() == "nosniff"
    n = 0
    t0 = time.time()
    while True:
        b = r.read(CHUNK)
        if not b:
            break
        md5.update(b)
        sha.update(b)
        n += len(b)
    c.close()
    dur = time.time() - t0
    assert n == size, (n, size)
    return {"md5": md5.hexdigest(), "sha256": sha.hexdigest(), "download_sec": round(dur, 2),
            "mbps": round(size / 1e6 / max(dur, 0.001), 1)}


def abort_partial_upload(port: int, share_abs: str, name: str):
    preamble = (
        f"--{BOUNDARY}\r\n"
        f'Content-Disposition: form-data; name="file"; filename="{name}"\r\n'
        f"Content-Type: application/octet-stream\r\n\r\n"
    ).encode()
    c = socket.create_connection(("127.0.0.1", port), timeout=10)
    body = preamble + os.urandom(CHUNK)
    head = (
        f"POST /share/upload HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\n"
        f"Content-Type: multipart/form-data; boundary={BOUNDARY}\r\n"
        f"Content-Length: {len(body) + 4 * CHUNK}\r\n"
        f"X-Agent-Session: large-file-test\r\nConnection: close\r\n\r\n"
    ).encode()
    c.sendall(head + body)
    time.sleep(0.3)
    c.close()
    time.sleep(0.8)
    target = os.path.join(share_abs, name)
    assert not os.path.exists(target), f"断连后不应留下目标文件 {target}"
    leftovers = [x for x in os.listdir(share_abs) if x.startswith(".upload-") or x.endswith(".tmp")]
    assert not leftovers, f"断连后残留临时文件: {leftovers}"
    return {"aborted_target_absent": True, "tmp_clean": True}


def run_one(port: int, pid: int, share_abs: str, size_bytes: int, name: str) -> dict:
    base_rss = read_rss_kb(pid)
    health_stats = {"count": 0, "fails": 0, "max_ms": 0.0}
    stop = threading.Event()

    def health_loop():
        while not stop.is_set():
            t0 = time.time()
            try:
                s, b, _ = http_json(port, "GET", "/health", timeout=5)
                dt = (time.time() - t0) * 1000
                health_stats["count"] += 1
                health_stats["max_ms"] = max(health_stats["max_ms"], round(dt, 2))
                if s != 200 or not (isinstance(b, dict) and b.get("ok") is True):
                    health_stats["fails"] += 1
            except Exception:  # noqa: BLE001
                health_stats["fails"] += 1
            time.sleep(0.15)

    rss_samples = [base_rss]
    stop_rss = threading.Event()

    def rss_loop():
        while not stop_rss.is_set():
            rss_samples.append(read_rss_kb(pid))
            time.sleep(0.5)

    th = threading.Thread(target=health_loop, daemon=True)
    tr = threading.Thread(target=rss_loop, daemon=True)
    th.start()
    tr.start()
    try:
        up = stream_upload(port, size_bytes, name, health_stats)
        stop_rss.set()
        tr.join(timeout=2)
        # 落盘 MD5/大小核对
        s, md5j, _ = http_json(port, "GET", "/tftp/md5?path=" + urllib.parse.quote(name), timeout=300)
        assert s == 200 and md5j.get("md5") == up["md5"] and md5j.get("size") == size_bytes, (s, md5j)
        # 两个下载端点流式回读校验
        d1 = stream_download(port, "/share/" + urllib.parse.quote(name), size_bytes)
        assert d1["md5"] == up["md5"] and d1["sha256"] == up["sha256"], (d1, up)
        d2 = stream_download(port, "/tftp/download?path=" + urllib.parse.quote(name), size_bytes)
        assert d2["md5"] == up["md5"] and d2["sha256"] == up["sha256"], (d2, up)
        # /tftp/upload 超过默认 blksize 单文件上限的偏移请求应被可读拒绝
        s, b, _ = http_json(port, "POST", "/tftp/upload?path=too-large.bin&offset=33553921", body=None)
        assert s == 400 and b.get("error") == "file too large" and "limit_hint" in b, (s, b)
        time.sleep(1.0)
        after_rss = read_rss_kb(pid)
        peak_rss = max(rss_samples + [after_rss])
        assert after_rss <= base_rss + 150 * 1024, f"RSS 疑似泄漏: base={base_rss}KB after={after_rss}KB"
        assert health_stats["fails"] == 0 and health_stats["count"] > 0, health_stats
        # 删除并确认清理
        s, b, _ = http_json(port, "POST", "/tftp/delete", {"path": name})
        assert s == 200 and b.get("ok") is True, (s, b)
        assert not os.path.exists(os.path.join(share_abs, name))
        return {
            "size": size_bytes, "name": name, "md5": up["md5"], "sha256": up["sha256"],
            "upload": up, "share_download": d1, "tftp_download": d2,
            "health": health_stats, "rss_base_kb": base_rss, "rss_peak_kb": peak_rss,
            "rss_after_kb": after_rss, "tftp_limit_rejected": True, "deleted": True,
        }
    finally:
        stop.set()
        stop_rss.set()
        th.join(timeout=1)
        tr.join(timeout=1)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--manager", required=True)
    ap.add_argument("--work-base", required=True)
    ap.add_argument("--sizes", default="5,5.5", help="comma GiB sizes")
    ap.add_argument("--result", default="")
    args = ap.parse_args()
    sizes = [int(float(x) * (1 << 30)) for x in args.sizes.split(",") if x.strip()]
    os.makedirs(args.work_base, exist_ok=True)
    wd = tempfile.mkdtemp(prefix="large-file-", dir=args.work_base)
    os.makedirs(os.path.join(wd, "share"), exist_ok=True)
    port = free_port()
    logf = open(os.path.join(wd, "manager.log"), "ab")
    proc = subprocess.Popen(
        [args.manager, "--work-dir", wd, "--host", "127.0.0.1", "--port", str(port)],
        stdout=logf, stderr=subprocess.STDOUT,
    )
    results = {"ok": False, "port": port, "workdir": wd, "files": []}
    try:
        wait_health(port)
        # Manager 默认 share enable=true
        share_abs = os.path.join(wd, "share")
        results["abort_cleanup"] = abort_partial_upload(port, share_abs, "aborted-large.bin")
        for size in sizes:
            name = f"big-{size // (1 << 30) or 'x'}g.bin"
            if size % (1 << 30):
                name = f"big-{size / (1 << 30):.1f}g.bin".replace(".", "_", 1)
            res = run_one(port, proc.pid, share_abs, size, name)
            results["files"].append(res)
            print(f"PASS TC-FILE-027 {name} size={size} md5={res['md5']} sha256={res['sha256'][:16]}... "
                  f"up={res['upload']['mbps']}MB/s share_dl={res['share_download']['mbps']}MB/s "
                  f"rss={res['rss_base_kb']}->{res['rss_after_kb']}KB peak={res['rss_peak_kb']}KB", flush=True)
        results["ok"] = True
        if args.result:
            with open(args.result, "w", encoding="utf-8") as f:
                json.dump(results, f, ensure_ascii=False, indent=2)
        return 0
    except Exception:
        try:
            with open(os.path.join(wd, "manager.log"), "rb") as f:
                sys.stderr.write("\n--- manager.log tail ---\n" + f.read()[-3000:].decode("utf-8", "replace") + "\n")
        except OSError:
            pass
        # 失败保留现场便于定位
        results["workdir"] = wd
        print("FAIL debug dir kept:", wd, file=sys.stderr)
        raise
    finally:
        try:
            proc.terminate()
            proc.wait(timeout=8)
        except Exception:  # noqa: BLE001
            try:
                proc.kill()
            except Exception:  # noqa: BLE001
                pass
        logf.close()
        if results.get("ok"):
            shutil.rmtree(wd, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
