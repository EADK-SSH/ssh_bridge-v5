# -*- coding: utf-8 -*-
"""把 v3 格式配置（boards/ssh 是数组）转成 v4 格式（boards/ssh 是对象字典），
输出到 output/build/ssh_bridge_config.json（manager 以该目录为 cwd，优先读 .\ssh_bridge_config.json）。"""
import io
import json

SRC = r'C:\Users\admin\.ssh-bridge\ssh_bridge_config.json'
DST = r'C:\code\ssh-bridge-v4\output\build\ssh_bridge_config.json'

d = json.load(io.open(SRC, encoding='utf-8'))

def to_map(items):
    out = {}
    for it in items or []:
        name = it.get('name')
        if not name:
            continue
        body = dict(it)
        body.pop('name', None)
        out[name] = body
    return out

d['boards'] = to_map(d.get('boards'))
d['ssh'] = to_map(d.get('ssh') if isinstance(d.get('ssh'), list) else d.get('ssh', []))

# 本机 18081 被 v3 占着：v4 走 18071
d.setdefault('web', {})['port'] = 18071
d.setdefault('default', {})['http_port'] = 18071
# v3 可能占着 2222 / 69：v4 换端口避免抢
d.setdefault('inbound_ssh', {})['port'] = 2223
tftp = d.setdefault('tftp', {})
tftp.setdefault('enable', True)
tftp['port'] = 6969
tftp['root'] = r'C:\code\ssh-bridge-v4\output\build\work\share'
# 串口先不自启，避免与 v3 抢 COM3/COM5
for b in d['boards'].values():
    b['auto_open'] = False

# S40：后端 config.c 对每个 board/link 是「只要 JSON 里有 log_dir 键就按它解析，空串不会回落到
# default.log_dir」→ v3 配置里普遍带着 "log_dir": ""，转过来会让该通道 /log/disk 永远 500
# （目录为空 → ensure_dir 失败）。这里把空的 log_dir / work_dir 键删掉，让它回落到全局默认。
def drop_empty_paths(body):
    for k in ('log_dir', 'work_dir'):
        if k in body and (body[k] is None or str(body[k]).strip() == ''):
            body.pop(k, None)
    return body

for b in d['boards'].values():
    drop_empty_paths(b)
for s in d['ssh'].values():
    drop_empty_paths(s)
drop_empty_paths(d.setdefault('default', {}))

io.open(DST, 'w', encoding='utf-8', newline='\n').write(json.dumps(d, ensure_ascii=False, indent=2))
print('written', DST)
print('boards=', list(d['boards'].keys()))
print('ssh=', list(d['ssh'].keys()))
print('http_port=', d['default']['http_port'])
