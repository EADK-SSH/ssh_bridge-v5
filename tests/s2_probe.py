#!/usr/bin/env python3
"""远程 Linux 测试夹具：读真实串口的调制解调器线状态（TIOCMGET），输出一行 JSON。

用法：python3 s2_probe.py <device>
"""
import fcntl
import json
import os
import struct
import sys

dev = sys.argv[1]
fd = os.open(dev, os.O_RDWR | os.O_NOCTTY | os.O_NONBLOCK)
bits = struct.unpack("i", fcntl.ioctl(fd, 0x5415, b"\x00\x00\x00\x00"))[0]
os.close(fd)
print(json.dumps({
    "bits": bits,
    "cts": bool(bits & 0x020),
    "dcd": bool(bits & 0x040),
    "ri": bool(bits & 0x080),
    "dsr": bool(bits & 0x100),
    "dtr": bool(bits & 0x002),
    "rts": bool(bits & 0x004),
}))