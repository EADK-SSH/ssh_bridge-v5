#!/usr/bin/env python3
"""远程 Linux 测试夹具：在远程主机本机回环上串行请求 /channel/stats 测服务端延迟。

用法：python3 s2_latency.py <http_port> <board> [n]
输出最后一行 JSON：{"n":..,"min":..,"p50":..,"p95":..,"p99":..,"max":..}（毫秒）
"""
import json
import sys
import time
import urllib.request

port = int(sys.argv[1])
board = sys.argv[2]
n = int(sys.argv[3]) if len(sys.argv) > 3 else 150
url = f"http://127.0.0.1:{port}/channel/stats?board={board}"
lat = []
for i in range(n):
    req = urllib.request.Request(url, headers={"X-Agent-Session": f"tc-TC-STAT-017-{i:04d}"})
    t0 = time.perf_counter()
    with urllib.request.urlopen(req, timeout=5) as resp:
        body = json.loads(resp.read().decode("utf-8"))
        if resp.status != 200 or body.get("connected") is not True:
            raise SystemExit(f"bad response at {i}: {resp.status} {str(body)[:200]}")
    lat.append((time.perf_counter() - t0) * 1000.0)
lat.sort()
print(json.dumps({
    "n": n,
    "min": lat[0],
    "p50": lat[n // 2],
    "p95": lat[int(n * 0.95)],
    "p99": lat[int(n * 0.99)],
    "max": lat[-1],
}))