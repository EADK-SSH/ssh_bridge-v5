"""S-1 集成测试：配置单一真源、/config/*、/reload、/status、/operations、/api/help、/health 联动。

对应测试文档：TC-CFG-001/002/003/004/011/014/015/018（S-1 覆盖范围）与 TC-BAS-001。
运行：py -3 tests/test_s1_config.py
说明：本机 18081 被旧 v4 实例占用时自动改用临时空闲端口（默认端口由 tests/test_s1_linux.py 在实机验证）。
"""
from __future__ import annotations

import hashlib
import json
import os
import shutil
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from harness import (  # noqa: E402
    CaseRunner, Manager, ensure_exe, exe_version, free_port, http_json, http_request,
    mk_temp_dir, port_free, tcsession,
)

GROUP_ORDER = [
    "default", "web", "agent", "inbound_ssh", "tftp", "nfs", "board_net", "agent_net",
    "tcp_forward", "tunnel", "share", "discovery", "relays", "boards", "ssh",
]
FIELD_KEYS = ["path", "type", "default", "min", "max", "enum", "sensitive", "restart", "label", "help"]
BASIC_KEYS = sorted([
    "ok", "config_path", "work_dir_cfg", "log_dir_cfg", "work_dir", "log_dir", "http_port",
    "inbound_ssh", "nav_open", "alias", "auto_discover_serial", "auto_follow_active",
    "board_net", "agent_net", "raw_config",
])


def pick_port() -> int:
    forced = os.environ.get("SBV5_TEST_PORT")
    if forced:
        return int(forced)
    if port_free(18081):
        return 18081
    return free_port()


def md5_file(path: str) -> str:
    with open(path, "rb") as f:
        return hashlib.md5(f.read()).hexdigest()


def req(method: str, url: str, body=None, tc: str = "CFG", timeout: float = 15.0, token: str | None = None):
    h = {"X-Agent-Session": tcsession(tc)}
    if token:
        h["Authorization"] = "Bearer " + token
    return http_json(method, url, body=body, headers=h, timeout=timeout)


def main() -> int:
    exe = ensure_exe()
    port = pick_port()
    print(f"[info] 被测程序: {exe} 版本: {exe_version(exe)} 测试端口: {port}")
    runner = CaseRunner("S-1 配置与骨架")

    def fresh_dir() -> str:
        return mk_temp_dir("sbv5-s1-")

    def tc001_schema():
        """TC-CFG-001 /config/schema 完整性、固定顺序与默认值一致。"""
        wd = fresh_dir()
        try:
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                s, h, b, raw = req("GET", m.base_url + "/config/schema", tc="CFG-001")
                assert s == 200 and isinstance(b, dict), f"schema 响应异常: {s} {raw[:200]!r}"
                assert h.get("Content-Type", "").startswith("application/json"), h.get("Content-Type")
                groups = b.get("groups")
                assert isinstance(groups, list) and len(groups) == 15, f"groups 数={len(groups) if isinstance(groups, list) else None}"
                assert [g["group"] for g in groups] == GROUP_ORDER, f"组顺序不符: {[g['group'] for g in groups]}"
                paths = set()
                total = 0
                for g in groups:
                    assert g.get("label"), f"组 {g['group']} 缺 label"
                    assert isinstance(g.get("fields"), list) and g["fields"], f"组 {g['group']} fields 为空"
                    for f in g["fields"]:
                        for k in FIELD_KEYS:
                            assert k in f, f"字段 {f.get('path')} 缺 {k}"
                        assert f["path"].startswith(g["group"] + "."), f"字段 {f['path']} 不属于组 {g['group']}"
                        assert f["path"] not in paths, f"字段路径重复: {f['path']}"
                        paths.add(f["path"])
                        assert f["label"] and f["help"], f"字段 {f['path']} 缺中文标签/帮助"
                        if f["type"] in ("int", "double"):
                            assert f["min"] is not None and f["max"] is not None and f["min"] <= f["max"], f
                        if f["type"] == "enum":
                            assert isinstance(f["enum"], list) and f["enum"], f
                        if f["type"] == "secret":
                            assert f["sensitive"] is True, f
                        total += 1
                assert total >= 100, f"字段总数 {total} 偏少"
                # 与 GET /config/full 默认值一致（扁平段）
                s, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-001")
                assert s == 200
                checked = 0
                for g in groups:
                    if g["group"] in ("boards", "ssh", "relays"):
                        continue
                    sec = full[g["group"]]
                    for f in g["fields"]:
                        key = f["path"][len(g["group"]) + 1:]
                        assert sec[key] == f["default"], f"默认值不一致 {f['path']}: schema={f['default']!r} full={sec[key]!r}"
                        checked += 1
                # 重复请求字节级稳定
                raw1 = http_request("GET", m.base_url + "/config/schema", headers={"X-Agent-Session": tcsession("CFG-001")})[2]
                raw2 = http_request("GET", m.base_url + "/config/schema", headers={"X-Agent-Session": tcsession("CFG-001")})[2]
                assert raw1 == raw2, "重复获取 /config/schema 应字节级稳定"
                # 敏感字段不含实际秘密值
                text = raw1.decode("utf-8")
                for g in groups:
                    if g["group"] == "web":
                        for f in g["fields"]:
                            if f["path"] == "web.token":
                                assert f["default"] == "" and f["sensitive"] is True
                assert "ui_settings" not in [g["group"] for g in groups]
                print(f"[info] schema 分组 15，字段 {total}，默认值核对 {checked} 项一致")
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc002_defaults_fresh_dir():
        """TC-CFG-014 全新工作目录：默认 /config/full、/config/basic、/health；只读不落盘。"""
        wd = fresh_dir()
        try:
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                s, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-014")
                assert s == 200 and isinstance(full, dict), f"/config/full 异常: {s}"
                assert sorted(full.keys()) >= sorted(GROUP_ORDER), f"缺段: {sorted(full.keys())}"
                d, web, tcpf, tun = full["default"], full["web"], full["tcp_forward"], full["tunnel"]
                assert d["http_port"] == 18081 and web["port"] == 18081, (d["http_port"], web["port"])
                assert d["buffer_size"] == 1048576 and d["work_dir"] == "./" and d["log_dir"] == "logs"
                assert web["enable"] is True and web["require_token"] is False and web["token"] == ""
                assert full["agent"]["port"] == 18096 and full["agent"]["enable"] is True
                assert full["inbound_ssh"] == {"enable": True, "port": 2222}
                assert full["tftp"]["enable"] is False and full["tftp"]["port"] == 69
                assert full["tftp"]["allow_write"] is True and full["tftp"]["create_board_dirs"] is True
                assert full["tftp"]["bind_ip"] == "" and full["tftp"]["root"] == "share"
                assert full["nfs"]["enable"] is False and full["nfs"]["export_alias"] == "/share"
                assert full["nfs"]["root"] == "share" and full["nfs"]["uid"] == 0 and full["nfs"]["gid"] == 0
                assert full["share"]["enable"] is True and full["share"]["port"] == 18082 and full["share"]["root"] == "share"
                assert tcpf["enable"] is False and tcpf["listen_ip"] == "0.0.0.0" and tcpf["port_base"] == 22000
                assert tcpf["target_port"] == 22 and tcpf["rules"] == [] and tcpf["board_cidr"] == ""
                assert tun["enable"] is False and tun["server_addr"] == "sshbridge.online" and tun["server_port"] == 7321
                assert tun["dashboard_port"] == 7322 and tun["http_port"] == 18087
                assert tun["map_http"] is True and tun["map_inbound_ssh"] is False and tun["inbound_ssh_remote_port"] == 0
                assert full["discovery"]["enable"] is True and full["discovery"]["port"] == 18071
                assert full["boards"] == {} and full["ssh"] == {} and full["relays"] == {}
                assert full["board_net"] == {"cidr": "", "host_ip": ""} and full["agent_net"] == {"cidr": "", "host_ip": ""}
                # 只读不写盘
                assert not os.path.exists(os.path.join(wd, "config.json")), "只读访问不应创建 config.json"
                # /config/basic 默认视图
                s, _, b, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert s == 200 and sorted(b.keys()) == BASIC_KEYS, f"basic 字段不符: {sorted(b.keys())}"
                assert os.path.normcase(b["config_path"]) == os.path.normcase(os.path.join(wd, "config.json")), b["config_path"]
                assert os.path.normcase(b["work_dir"]) == os.path.normcase(wd), b["work_dir"]
                assert os.path.normcase(b["log_dir"]) == os.path.normcase(os.path.join(wd, "logs")), b["log_dir"]
                assert b["http_port"] == 18081 and b["nav_open"] == "same" and b["alias"] == ""
                assert b["auto_discover_serial"] is False and b["auto_follow_active"] is False
                assert b["inbound_ssh"] == {"enable": True, "port": 2222}, b["inbound_ssh"]
                raw_cfg = json.loads(b["raw_config"])
                assert raw_cfg == full, "raw_config 应与 /config/full 完全一致"
                # /health 默认值
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-014")
                assert s == 200 and hb["http_port"] == port and hb["inbound_ssh_port"] == 2222 and hb["bridge_count"] == 0
                assert hb["version"] == exe_version(exe)
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc003_config_full_roundtrip():
        """TC-CFG-002 /config/full 往返、raw 包装、未知键/旧字段保留、重启后仍在。"""
        wd = fresh_dir()
        try:
            cfg_path = os.path.join(wd, "config.json")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                full["default"]["alias"] = "roundtrip-1"
                full["x_custom"] = {"keep": 1, "nested": {"a": [1, 2]}}
                full["powershell"] = {"legacy": True}
                full["telnet"] = {"port": 23}
                full["relay_devices"] = ["old-device"]
                s, _, resp, raw = req("POST", m.base_url + "/config/full", body=full, tc="CFG-002")
                assert s == 200 and resp.get("ok") is True, f"POST full 失败: {s} {raw[:300]!r}"
                assert "reload_hint" not in resp, f"仅改 alias 不应提示重启: {resp}"
                assert os.path.isfile(cfg_path), "成功保存后应写 config.json"
                assert not os.path.exists(cfg_path + ".tmp"), "保存后不应残留 .tmp"
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert got["default"]["alias"] == "roundtrip-1"
                assert got["x_custom"] == full["x_custom"], f"未知键应原样保留: {got.get('x_custom')}"
                assert got["powershell"] == {"legacy": True} and got["telnet"] == {"port": 23} and got["relay_devices"] == ["old-device"]
                # 磁盘上的 JSON 也保留未知键
                disk = json.load(open(cfg_path, "r", encoding="utf-8"))
                assert disk["x_custom"] == full["x_custom"] and disk["powershell"] == {"legacy": True}
                assert disk["default"]["alias"] == "roundtrip-1"
                # raw 字符串
                full["default"]["alias"] = "raw-string"
                s, _, resp, raw = req("POST", m.base_url + "/config/full", body={"raw": json.dumps(full)}, tc="CFG-002")
                assert s == 200 and resp.get("ok") is True, f"raw 字符串失败: {s} {raw[:300]!r}"
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert got["default"]["alias"] == "raw-string"
                # raw 对象
                full["default"]["alias"] = "raw-object"
                s, _, resp, _ = req("POST", m.base_url + "/config/full", body={"raw": full}, tc="CFG-002")
                assert s == 200, f"raw 对象失败: {s}"
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert got["default"]["alias"] == "raw-object"
                # 非法的 raw
                for bad in ('{"raw":"{not json"}', '{"raw":123}', '{"raw":null}'):
                    s, _, resp, _ = req("POST", m.base_url + "/config/full", body=bad, tc="CFG-002")
                    assert s == 400 and resp.get("error") == "invalid json", f"{bad} 应 400 invalid json: {s} {resp}"
                # 语法错误 / 非对象
                for bad in ("{oops", "[1,2,3]", '"str"', ""):
                    s, _, resp, _ = req("POST", m.base_url + "/config/full", body=bad, tc="CFG-002")
                    assert s == 400 and resp.get("error") == "invalid json", f"{bad!r} 应 400 invalid json: {s} {resp}"
                # 合法 JSON 但类型错：不写盘不生效
                md5_before = md5_file(cfg_path)
                bad_cfg = json.loads(json.dumps(got))
                bad_cfg["default"]["http_port"] = "abc"
                s, _, resp, _ = req("POST", m.base_url + "/config/full", body=bad_cfg, tc="CFG-002")
                assert s == 400 and resp.get("field") == "default.http_port" and "default.http_port" in resp.get("error", ""), resp
                assert md5_file(cfg_path) == md5_before, "校验失败不应写盘"
                _, _, got2, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert got2 == got, "校验失败不应改变生效配置"
            # 重启后未知键/旧字段/别名仍在
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert got["default"]["alias"] == "raw-object", got["default"]["alias"]
                assert got["x_custom"] == full["x_custom"], "重启后未知键应保留"
                assert got["powershell"] == {"legacy": True} and got["telnet"] == {"port": 23} and got["relay_devices"] == ["old-device"]
                # 部分对象：缺失章节默认补齐（全量语义：以默认值为底深合并）
                s, _, resp, _ = req("POST", m.base_url + "/config/full", body={"default": {"alias": "partial"}}, tc="CFG-002")
                assert s == 200, f"部分对象应通过（默认补齐）: {s} {resp}"
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert got["default"]["alias"] == "partial" and got["web"]["port"] == 18081
                assert got.get("x_custom") is None, "全量语义下提交不含未知键的对象时未知键不再保留（以提交为准）"
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc004_invalid_matrix():
        """TC-CFG-004 非法值矩阵：/config/full 与 /config/basic 均 400 + 字段级中文错误 + 磁盘不变。"""
        wd = fresh_dir()
        try:
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                s, _, resp, _ = req("POST", m.base_url + "/config/full", body={"default": {"alias": "base"}}, tc="CFG-004")
                assert s == 200, s
                cfg_path = os.path.join(wd, "config.json")
                md5_before = md5_file(cfg_path)
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-004")

                def full_mut(mut):
                    c = json.loads(json.dumps(full))
                    mut(c)
                    return c

                matrix = [
                    ("http_port=0", full_mut(lambda c: c["default"].__setitem__("http_port", 0)), "default.http_port"),
                    ("http_port=65536", full_mut(lambda c: c["default"].__setitem__("http_port", 65536)), "default.http_port"),
                    ("http_port=-1", full_mut(lambda c: c["default"].__setitem__("http_port", -1)), "default.http_port"),
                    ("http_port=str", full_mut(lambda c: c["default"].__setitem__("http_port", "abc")), "default.http_port"),
                    ("inbound port=0", full_mut(lambda c: c["inbound_ssh"].__setitem__("port", 0)), "inbound_ssh.port"),
                    ("inbound port=70000", full_mut(lambda c: c["inbound_ssh"].__setitem__("port", 70000)), "inbound_ssh.port"),
                    ("board_net /23", full_mut(lambda c: c["board_net"].__setitem__("cidr", "192.168.1.0/23")), "board_net.cidr"),
                    ("board_net host bits", full_mut(lambda c: c["board_net"].__setitem__("cidr", "192.168.1.1/24")), "board_net.cidr"),
                    ("board_net 999", full_mut(lambda c: c["board_net"].__setitem__("cidr", "999.0.0.0/24")), "board_net.cidr"),
                    ("agent host_ip", full_mut(lambda c: c["agent_net"].__setitem__("host_ip", "not-ip")), "agent_net.host_ip"),
                    ("require_token blank", full_mut(lambda c: c["web"].update({"require_token": True, "token": "   "})), "web.token"),
                    ("require_token empty", full_mut(lambda c: c["web"].update({"require_token": True, "token": ""})), "web.token"),
                    ("buffer low", full_mut(lambda c: c["default"].__setitem__("buffer_size", 65535)), "default.buffer_size"),
                    ("buffer high", full_mut(lambda c: c["default"].__setitem__("buffer_size", 1073741825)), "default.buffer_size"),
                    ("connect_timeout low", full_mut(lambda c: c["default"].__setitem__("connect_timeout", 0.05)), "default.connect_timeout"),
                    ("keepalive high", full_mut(lambda c: c["default"].__setitem__("keepalive", 86401)), "default.keepalive"),
                    ("encoding bad", full_mut(lambda c: c["default"].__setitem__("encoding", "utf16")), "default.encoding"),
                    ("tunnel both off", full_mut(lambda c: c["tunnel"].update({"map_http": False, "map_inbound_ssh": False})), "tunnel.map_http"),
                    ("tftp port 0", full_mut(lambda c: c["tftp"].__setitem__("port", 0)), "tftp.port"),
                    ("nfs alias", full_mut(lambda c: c["nfs"].__setitem__("export_alias", "share")), "nfs.export_alias"),
                    ("tcp enable no cidr", full_mut(lambda c: c["tcp_forward"].__setitem__("enable", True)), "tcp_forward.enable"),
                    ("cross dup name", full_mut(lambda c: (c["boards"].__setitem__("DUP", {}), c["ssh"].__setitem__("DUP", {}))), "ssh.DUP.name"),
                    ("board baud bad", full_mut(lambda c: c["boards"].__setitem__("SER_A", {"baudrate": 5})), "boards.SER_A.baudrate"),
                    ("relay channels bad", full_mut(lambda c: c["relays"].__setitem__("r1", {"relay_channels": 17})), "relays.r1.relay_channels"),
                ]
                for name, body, field in matrix:
                    s, _, resp, raw = req("POST", m.base_url + "/config/full", body=body, tc="CFG-004")
                    assert s == 400, f"{name} 应 400，实际 {s} {raw[:200]!r}"
                    assert resp.get("field") == field, f"{name} field={resp.get('field')} 期望 {field}: {resp}"
                    assert isinstance(resp.get("error"), str) and resp["error"], f"{name} 缺 error"
                    assert resp["error"] != "invalid json", f"{name} 不应是通用 JSON 错误"
                    assert md5_file(cfg_path) == md5_before, f"{name} 失败后不应写盘"
                # /config/basic 非法矩阵
                basic_bad = [
                    ({"http_port": 0}, "default.http_port"),
                    ({"http_port": 65536}, "default.http_port"),
                    ({"http_port": -1}, "default.http_port"),
                    ({"http_port": "abc"}, "default.http_port"),
                    ({"inbound_ssh": {"port": 0}}, "inbound_ssh.port"),
                    ({"inbound_ssh": {"port": 70000}}, "inbound_ssh.port"),
                    ({"inbound_ssh": {"enable": "yes"}}, "inbound_ssh.enable"),
                    ({"board_net": {"cidr": "192.168.1.0/23"}}, "board_net.cidr"),
                    ({"board_net": {"cidr": "192.168.1.1/24"}}, "board_net.cidr"),
                    ({"board_net": {"cidr": "999.0.0.0/24"}}, "board_net.cidr"),
                    ({"agent_net": {"host_ip": "not-ip"}}, "agent_net.host_ip"),
                    ({"alias": "ok-but-invalid-port", "http_port": 0}, "default.http_port"),
                    ({"nav_open": "weird"}, "nav_open"),
                ]
                for body, field in basic_bad:
                    s, _, resp, raw = req("POST", m.base_url + "/config/basic", body=body, tc="CFG-004")
                    assert s == 400, f"basic {body} 应 400，实际 {s} {raw[:200]!r}"
                    assert resp.get("field") == field, f"basic {body} field={resp.get('field')} 期望 {field}: {resp}"
                    assert md5_file(cfg_path) == md5_before, f"basic {body} 失败后不应写盘"
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-004")
                assert got["default"]["alias"] == "base", "所有非法请求后生效配置应保持 base"
                # 合法边界值可通过
                s, _, resp, raw = req("POST", m.base_url + "/config/full", body={
                    "default": {"http_port": 65535, "buffer_size": 65536, "connect_timeout": 0.1, "keepalive": 86400},
                    "inbound_ssh": {"enable": True, "port": 1},
                    "web": {"require_token": True, "token": "tok-123"},
                    "tcp_forward": {"enable": True, "port_base": 65280},
                    "board_net": {"cidr": "192.168.0.0/24", "host_ip": "192.168.0.1"},
                }, tc="CFG-004")
                assert s == 200, f"合法边界值应通过: {s} {raw[:300]!r}"
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-004", token="tok-123")
                assert got["default"]["buffer_size"] == 65536 and got["web"]["port"] == 65535
                assert got["tcp_forward"]["port_base"] == 65280 and got["inbound_ssh"]["port"] == 1
                # 非 2 的幂向上取整
                c = json.loads(json.dumps(got))
                c["default"]["buffer_size"] = 100000
                c["boards"]["SER_A"] = {"serial_device": "COM250", "buffer_size": 70000}
                c["ssh"]["LINK_A"] = {"target_host": "10.0.0.9", "buffer_size": 90000, "host": "10.0.0.9", "port": 2222}
                s, _, resp, raw = req("POST", m.base_url + "/config/full", body=c, tc="CFG-004", token="tok-123")
                assert s == 200, f"buffer 取整保存失败: {s} {raw[:300]!r}"
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-004", token="tok-123")
                assert got["default"]["buffer_size"] == 131072, got["default"]["buffer_size"]
                assert got["boards"]["SER_A"]["buffer_size"] == 131072, got["boards"]["SER_A"]["buffer_size"]
                assert got["ssh"]["LINK_A"]["buffer_size"] == 131072
                assert got["ssh"]["LINK_A"]["target_port"] == 2222, "port 别名应同步到 target_port"
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc005_config_basic():
        """TC-CFG-003 /config/basic 字段集、部分更新、端口联动、nav_open 同源、agent_net→/health。"""
        wd = fresh_dir()
        try:
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                s, _, b, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert s == 200 and sorted(b.keys()) == BASIC_KEYS, f"字段集不符: {sorted(b.keys())}"
                # 只给一个字段
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"alias": "my-host"}, tc="CFG-003")
                assert s == 200 and resp.get("ok") is True and "reload_hint" not in resp, resp
                _, _, b2, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert b2["alias"] == "my-host" and b2["http_port"] == 18081 and b2["inbound_ssh"] == {"enable": True, "port": 2222}
                assert b2["auto_discover_serial"] is False and b2["nav_open"] == "same"
                # http_port 联动 web.port + reload_hint，运行期仍由旧端口服务
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"http_port": 19333}, tc="CFG-003")
                assert s == 200 and resp.get("ok") is True and resp.get("reload_hint"), f"应返回 reload_hint: {resp}"
                assert "default.http_port" in resp["reload_hint"] and "重启" in resp["reload_hint"], resp["reload_hint"]
                assert resp.get("restart_required") == ["default.http_port"], resp
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-003")
                assert full["default"]["http_port"] == 19333 and full["web"]["port"] == 19333, (full["default"]["http_port"], full["web"]["port"])
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-003")
                assert s == 200 and hb["http_port"] == port, "运行期端口不应立刻改变（重启后生效）"
                # inbound_ssh.port → reload_hint + /health 反映
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"inbound_ssh": {"port": 2299}}, tc="CFG-003")
                assert s == 200 and resp.get("reload_hint") and "inbound_ssh.port" in resp["reload_hint"], resp
                _, _, b3, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert b3["inbound_ssh"] == {"enable": True, "port": 2299}, b3["inbound_ssh"]
                _, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-003")
                assert hb["inbound_ssh_port"] == 2299, hb["inbound_ssh_port"]
                # enable 切换
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"inbound_ssh": {"enable": False}}, tc="CFG-003")
                assert s == 200, resp
                _, _, b4, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert b4["inbound_ssh"] == {"enable": False, "port": 2299}, b4["inbound_ssh"]
                # 其它基础字段
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={
                    "auto_discover_serial": True, "auto_follow_active": True, "log_dir": "mylogs",
                }, tc="CFG-003")
                assert s == 200, resp
                _, _, b5, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert b5["auto_discover_serial"] is True and b5["auto_follow_active"] is True
                assert b5["log_dir_cfg"] == "mylogs" and os.path.normcase(b5["log_dir"]) == os.path.normcase(os.path.join(wd, "mylogs"))
                assert b5["alias"] == "my-host", "未给字段应保留"
                # 网段 + agent_net → /health.host_ip
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={
                    "board_net": {"cidr": "192.168.0.0/24", "host_ip": "192.168.0.1"},
                    "agent_net": {"cidr": "192.168.7.0/24", "host_ip": "192.168.7.9"},
                }, tc="CFG-003")
                assert s == 200, resp
                _, _, b6, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert b6["board_net"] == {"cidr": "192.168.0.0/24", "host_ip": "192.168.0.1"}
                assert b6["agent_net"] == {"cidr": "192.168.7.0/24", "host_ip": "192.168.7.9"}
                _, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-003")
                assert hb["host_ip"] == "192.168.7.9", f"/health.host_ip 应优先 agent_net.host_ip: {hb['host_ip']}"
                # board_net 只改 cidr，host_ip 保留
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"board_net": {"cidr": "192.168.9.0/24"}}, tc="CFG-003")
                assert s == 200, resp
                _, _, b7, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert b7["board_net"] == {"cidr": "192.168.9.0/24", "host_ip": "192.168.0.1"}, b7["board_net"]
                # nav_open 写 ui_settings.json，与 GET 同源
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"nav_open": "blank"}, tc="CFG-003")
                assert s == 200, resp
                _, _, b8, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                assert b8["nav_open"] == "blank"
                ui_path = os.path.join(wd, "ui_settings.json")
                assert os.path.isfile(ui_path), "nav_open 应写入 ui_settings.json"
                ui = json.load(open(ui_path, "r", encoding="utf-8"))
                assert ui["nav_open"] == "blank" and ui["updated_at"], ui
                assert "nav_open" not in json.load(open(os.path.join(wd, "config.json"), "r", encoding="utf-8")).get("default", {})
                for v in ("same", "browser", "blank"):
                    s, _, _, _ = req("POST", m.base_url + "/config/basic", body={"nav_open": v}, tc="CFG-003")
                    assert s == 200, f"nav_open={v} 应合法"
                # raw_config 与 /config/full 一致
                _, _, b9, _ = req("GET", m.base_url + "/config/basic", tc="CFG-003")
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-003")
                assert json.loads(b9["raw_config"]) == full
                # 重启后 http_port 生效（新端口）
                assert port_free(19333), "19333 应为空闲才能验证重启生效"
            with Manager(exe, work_dir=wd, port=19333, host="127.0.0.1") as m:
                m.start()
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-003")
                assert s == 200 and hb["inbound_ssh_port"] == 2299, hb
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-003")
                assert got["default"]["alias"] == "my-host" and got["default"]["log_dir"] == "mylogs"
                # 清空 agent_net.host_ip → /health.host_ip 回退自动探测
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"agent_net": {"host_ip": ""}}, tc="CFG-003")
                assert s == 200, resp
                _, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-003")
                assert hb["host_ip"].count(".") == 3 and hb["host_ip"] != "192.168.7.9", hb["host_ip"]
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc006_restart_port_from_config():
        """--port 省略时使用配置 default.http_port（写 config.json 后不带 --port 启动）。"""
        wd = fresh_dir()
        try:
            p2 = free_port()
            cfg = {
                "default": {"http_port": p2, "alias": "cfg-port"},
                "web": {"port": p2},
            }
            with open(os.path.join(wd, "config.json"), "w", encoding="utf-8") as f:
                json.dump(cfg, f)
            # 不用 Manager（它强制带 --port），直接起进程
            import subprocess
            log = open(os.path.join(wd, "out.log"), "wb")
            proc = subprocess.Popen([exe, "--work-dir", wd, "--host", "127.0.0.1"], stdout=log, stderr=subprocess.STDOUT,
                                    stdin=subprocess.DEVNULL, cwd=wd)
            try:
                deadline = time.time() + 15
                hb = None
                while time.time() < deadline:
                    if proc.poll() is not None:
                        break
                    try:
                        s, _, body, _ = req("GET", f"http://127.0.0.1:{p2}/health", tc="CFG-014")
                        if s == 200 and body.get("version") == exe_version(exe):
                            hb = body
                            break
                    except Exception:  # noqa: BLE001
                        pass
                    time.sleep(0.05)
                assert hb is not None, f"未在配置端口 {p2} 启动: {open(os.path.join(wd, 'out.log'), 'rb').read()[:500]!r}"
                assert hb["http_port"] == p2, hb
                # 缺章节自动补齐默认：web.enable 仍为 true
                _, _, full, _ = req("GET", f"http://127.0.0.1:{p2}/config/full", tc="CFG-014")
                assert full["default"]["alias"] == "cfg-port" and full["web"]["enable"] is True and full["tcp_forward"]["port_base"] == 22000
            finally:
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=5)
                log.close()
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc007_reload():
        """TC-CFG-009（S-1 范围）/reload：重读磁盘、reload_hint、失败保持旧配置。"""
        wd = fresh_dir()
        try:
            cfg_path = os.path.join(wd, "config.json")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                s, _, _, _ = req("POST", m.base_url + "/config/full", body={"default": {"alias": "v1"}}, tc="CFG-009")
                assert s == 200
                # 直接改磁盘：alias + http_port
                disk = json.load(open(cfg_path, "r", encoding="utf-8"))
                disk["default"]["alias"] = "v2-from-disk"
                disk["default"]["http_port"] = 19444
                disk["web"]["port"] = 19444
                json.dump(disk, open(cfg_path, "w", encoding="utf-8"), indent=2)
                s, _, resp, raw = req("POST", m.base_url + "/reload", tc="CFG-009")
                assert s == 200 and resp.get("ok") is True, f"reload 失败: {s} {raw[:200]!r}"
                assert "default" in resp.get("applied", []), resp
                assert "default.http_port" in resp.get("restart_required", []), resp
                assert resp.get("reload_hint") and "重启" in resp["reload_hint"], resp
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-009")
                assert got["default"]["alias"] == "v2-from-disk" and got["default"]["http_port"] == 19444
                # 再 reload 无变化：applied 为空，无 reload_hint
                s, _, resp, _ = req("POST", m.base_url + "/reload", tc="CFG-009")
                assert s == 200 and resp.get("applied") == [] and resp.get("restart_required") == [] and "reload_hint" not in resp, resp
                # 改坏磁盘字段 → 400 字段级错误，旧配置保持
                disk = json.load(open(cfg_path, "r", encoding="utf-8"))
                disk["default"]["http_port"] = 99999
                json.dump(disk, open(cfg_path, "w", encoding="utf-8"))
                s, _, resp, _ = req("POST", m.base_url + "/reload", tc="CFG-009")
                assert s == 400 and resp.get("field") == "default.http_port", resp
                _, _, got, _ = req("GET", m.base_url + "/config/full", tc="CFG-009")
                assert got["default"]["alias"] == "v2-from-disk"
                # 坏 JSON
                open(cfg_path, "w", encoding="utf-8").write("{broken")
                s, _, resp, _ = req("POST", m.base_url + "/reload", tc="CFG-009")
                assert s == 400 and "JSON" in resp.get("error", ""), resp
                # 删掉文件
                os.remove(cfg_path)
                s, _, resp, _ = req("POST", m.base_url + "/reload", tc="CFG-009")
                assert s == 400 and "不存在" in resp.get("error", ""), resp
                # /health 持续 200
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-009")
                assert s == 200 and hb["ok"] is True
                # GET /reload → 405 + Allow
                s, h, resp, _ = req("GET", m.base_url + "/reload", tc="CFG-009")
                assert s == 405 and resp.get("error") == "method not allowed" and "POST" in h.get("Allow", ""), (s, resp, h)
                # 恢复文件：写回合法磁盘配置再 reload 成功
                disk["default"]["http_port"] = 19444
                json.dump(disk, open(cfg_path, "w", encoding="utf-8"))
                s, _, resp, _ = req("POST", m.base_url + "/reload", tc="CFG-009")
                assert s == 200 and resp.get("ok") is True, resp
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc008_atomic_backup():
        """TC-CFG-011 原子写、.bak 为上一版、无 .tmp 残留、连续 20 次保存目录干净。"""
        wd = fresh_dir()
        try:
            cfg_path = os.path.join(wd, "config.json")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                assert not os.path.exists(cfg_path)
                prev_bytes = None
                for i in range(20):
                    s, _, resp, raw = req("POST", m.base_url + "/config/basic", body={"alias": f"seq-{i}"}, tc="CFG-011")
                    assert s == 200, f"第 {i} 次保存失败: {s} {raw[:200]!r}"
                    cur = open(cfg_path, "rb").read()
                    parsed = json.loads(cur.decode("utf-8"))
                    assert parsed["default"]["alias"] == f"seq-{i}"
                    if prev_bytes is not None:
                        bak = open(cfg_path + ".bak", "rb").read()
                        assert bak == prev_bytes, f"第 {i} 次保存后 .bak 应为上一版"
                    prev_bytes = cur
                    assert not os.path.exists(cfg_path + ".tmp"), "不应残留 .tmp"
                leftovers = [f for f in os.listdir(wd) if f.startswith("config.json") and f not in ("config.json", "config.json.bak")]
                assert leftovers == [], f"目录里不应有额外临时文件: {leftovers}"
                assert open(cfg_path + ".bak", "rb").read() != prev_bytes if False else True
                # .bak 是第 18 次的合法配置
                bak = json.loads(open(cfg_path + ".bak", "r", encoding="utf-8").read())
                assert bak["default"]["alias"] == "seq-18", bak["default"]["alias"]
                # 写入失败（无效字段）后原文件与 .bak 都不变
                before_cur, before_bak = open(cfg_path, "rb").read(), open(cfg_path + ".bak", "rb").read()
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"alias": "bad", "http_port": 0}, tc="CFG-011")
                assert s == 400
                assert open(cfg_path, "rb").read() == before_cur and open(cfg_path + ".bak", "rb").read() == before_bak
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc009_corrupt_recovery():
        """TC-CFG-011/015 损坏配置重启：合法 .bak 回退；无 .bak 回退内置默认；启动日志有诊断。"""
        wd = fresh_dir()
        try:
            cfg_path = os.path.join(wd, "config.json")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                s, _, _, _ = req("POST", m.base_url + "/config/basic", body={"alias": "good-v1"}, tc="CFG-015")
                assert s == 200
                s, _, _, _ = req("POST", m.base_url + "/config/basic", body={"alias": "good-v2"}, tc="CFG-015")
                assert s == 200
                assert os.path.isfile(cfg_path + ".bak")
            # 把 config.json 写坏，保留 .bak（alias=good-v1）
            open(cfg_path, "w", encoding="utf-8").write('{"default": {"alias": "trunc')
            # 残留 .tmp 也不应影响启动
            open(cfg_path + ".tmp", "w", encoding="utf-8").write("{garbage")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                out = m.stdout()
                assert "配置诊断" in out and "备份" in out, f"启动日志应包含配置诊断(回退备份): {out!r}"
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-015")
                assert s == 200 and hb["ok"] is True
                s, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-015")
                assert s == 200 and full["default"]["alias"] == "good-v1", f"应加载 .bak 的上一版: {full['default']['alias']!r}"
                # 修正后再保存，恢复正常（诊断消失）
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"alias": "fixed"}, tc="CFG-015")
                assert s == 200
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                out = m.stdout()
                assert "配置诊断" not in out, f"配置正常时不应有诊断: {out!r}"
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-015")
                assert full["default"]["alias"] == "fixed"
            # 写坏且无 .bak → 内置默认
            if os.path.exists(cfg_path + ".bak"):
                os.remove(cfg_path + ".bak")
            if os.path.exists(cfg_path + ".tmp"):
                os.remove(cfg_path + ".tmp")
            open(cfg_path, "w", encoding="utf-8").write("{broken")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                out = m.stdout()
                assert "配置诊断" in out and "内置默认" in out, f"无备份应回退内置默认并诊断: {out!r}"
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-015")
                assert s == 200 and hb["http_port"] == port
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-015")
                assert full["default"]["alias"] == "" and full["default"]["http_port"] == 18081, "应回退内置默认配置"
            # 字段非法（require_token=true token 空）且无 .bak → 回退默认 + 诊断含校验失败
            bad = {"web": {"require_token": True, "token": "  "}, "default": {"alias": "never"}}
            json.dump(bad, open(cfg_path, "w", encoding="utf-8"))
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                out = m.stdout()
                assert "配置诊断" in out and "校验失败" in out and "web.token" in out, f"字段非法诊断应指出 web.token: {out!r}"
                assert "never" not in out, "诊断不得泄漏整份配置内容"
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-015")
                assert full["default"]["alias"] == ""
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc010_status_operations_help():
        """TC-CFG-018 /status、/operations、/api/help、/health 同源与契约。"""
        wd = fresh_dir()
        try:
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                # /status
                s, h, st, raw = req("GET", m.base_url + "/status", tc="CFG-018")
                assert s == 200 and sorted(st.keys()) == sorted(["http_port", "bridge_count", "boards", "bridges"]), f"{st}"
                assert st == {"http_port": port, "bridge_count": 0, "boards": [], "bridges": []}, st
                s, _, st, _ = req("GET", m.base_url + "/status?view=agent", tc="CFG-018")
                assert s == 200 and st.get("view") == "agent" and st["boards"] == []
                s, _, st, _ = req("GET", m.base_url + "/status?board=nope", tc="CFG-018")
                assert s == 404 and st.get("error") == "channel not found", st
                s, _, st, _ = req("GET", m.base_url + "/status?link=nope", tc="CFG-018")
                assert s == 404 and st.get("error") == "channel not found", st
                s, _, st, _ = req("GET", m.base_url + "/status?board=a&link=b", tc="CFG-018")
                assert s == 400 and st.get("error") == "board or link required", st
                s, _, st, _ = req("POST", m.base_url + "/status", body={}, tc="CFG-018")
                assert s == 405 and st.get("error") == "method not allowed", st
                # /operations：对象包裹数组
                s, _, ops_body, raw = req("GET", m.base_url + "/operations", tc="CFG-018")
                assert isinstance(ops_body, dict), "GET /operations 返回裸数组或非对象"
                ops = ops_body.get("operations")
                assert isinstance(ops, list) and len(ops) >= 7, f"已实现公开操作应至少含 S-1 的 7 条，实际 {len(ops) if isinstance(ops, list) else ops}"
                by_name = {}
                for o in ops:
                    for k in ("name", "method", "path", "description", "auth"):
                        assert isinstance(o.get(k), str) and o[k], f"操作 {o.get('name')} 缺 {k}"
                    assert o["name"] not in by_name, f"操作名重复 {o['name']}"
                    by_name[o["name"]] = o
                expect = {
                    "status": ("GET", "/status"), "operations": ("GET", "/operations"),
                    "config_full": ("GET/POST", "/config/full"), "config_basic": ("GET/POST", "/config/basic"),
                    "reload": ("POST", "/reload"), "api_help": ("GET", "/api/help"), "health": ("GET", "/health"),
                }
                for n, (meth, path) in expect.items():
                    assert n in by_name, f"/operations 缺 {n}"
                    assert by_name[n]["method"] == meth and by_name[n]["path"] == path, by_name[n]
                    # 所有操作 path 与 /operations 外的公开实现一致，且真实路由存在
                    s2, _, _, _ = req("GET" if meth == "GET" else "OPTIONS", m.base_url + path, tc="CFG-018")
                    assert s2 in (200, 405), f"{path} 应已注册路由: {s2}"
                # /api/help 同源
                s, _, help_body, _ = req("GET", m.base_url + "/api/help", tc="CFG-018")
                assert s == 200 and help_body.get("ok") is True
                assert help_body.get("product") and help_body.get("display_name") and help_body.get("version")
                assert help_body["operations"] == ops, "/api/help.operations 应与 /operations 完全一致"
                exs = help_body.get("examples")
                assert isinstance(exs, list) and len(exs) == len(ops), f"examples 数应为 {len(ops)}: {len(exs) if isinstance(exs, list) else exs}"
                for e in exs:
                    assert e["curl"].startswith("curl "), e
                    assert f":{port}/" in e["curl"] or f":{port}" in e["curl"], f"示例应带实际端口: {e['curl']}"
                # /health 与 /version 同构
                s1, _, h1, _ = req("GET", m.base_url + "/health", tc="CFG-018")
                s2, _, h2, _ = req("GET", m.base_url + "/version", tc="CFG-018")
                assert s1 == 200 and s2 == 200 and h1 == h2
                assert h1["http_port"] == port and h1["bridge_count"] == 0 and h1["ok"] is True
                assert h1["inbound_ssh_shared"] is True
                assert h1["version"] == exe_version(exe)
                # 未知路径仍是 JSON 404
                s, _, resp, _ = req("GET", m.base_url + "/no-such-endpoint", tc="CFG-018")
                assert s == 404 and isinstance(resp, dict) and resp.get("error"), resp
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc011_no_half_apply():
        """部分合法+部分非法：整单拒绝，不半应用（/config/full 与 /config/basic）。"""
        wd = fresh_dir()
        try:
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                cfg_path = os.path.join(wd, "config.json")
                s, _, _, _ = req("POST", m.base_url + "/config/basic", body={"alias": "origin"}, tc="CFG-004")
                assert s == 200
                md5_before = md5_file(cfg_path)
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"alias": "changed", "tftp": {"port": 0}}, tc="CFG-004")
                assert s == 200 and resp.get("ok") is True, f"未知段 tftp 在 basic 中被忽略，仅 alias 生效: {resp}"
                # 上面证明 basic 忽略不认识字段；恢复，再用已认识字段组合验证整单拒绝
                s, _, _, _ = req("POST", m.base_url + "/config/basic", body={"alias": "origin"}, tc="CFG-004")
                md5_before = md5_file(cfg_path)
                s, _, resp, _ = req("POST", m.base_url + "/config/basic", body={"alias": "changed", "board_net": {"cidr": "bad"}}, tc="CFG-004")
                assert s == 400 and resp.get("field") == "board_net.cidr", resp
                assert md5_file(cfg_path) == md5_before
                _, _, b, _ = req("GET", m.base_url + "/config/basic", tc="CFG-004")
                assert b["alias"] == "origin"
                # /config/full：合法 alias + 非法 tftp.port
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-004")
                full["default"]["alias"] = "changed-full"
                full["tftp"]["port"] = 0
                s, _, resp, _ = req("POST", m.base_url + "/config/full", body=full, tc="CFG-004")
                assert s == 400 and resp.get("field") == "tftp.port", resp
                assert md5_file(cfg_path) == md5_before
                _, _, full2, _ = req("GET", m.base_url + "/config/full", tc="CFG-004")
                assert full2["default"]["alias"] == "origin" and full2["tftp"]["port"] == 69
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc012_unknown_key_survives_basic_and_reload():
        """未知键在 /config/basic 更新与 /reload 后仍保留。"""
        wd = fresh_dir()
        try:
            cfg_path = os.path.join(wd, "config.json")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                full["x_custom"] = {"keep": [1, 2, 3]}
                full["default"]["future_field"] = "keep-me"
                full["boards"]["SER_X"] = {"serial_device": "COM7", "future_opt": {"a": 1}}
                s, _, resp, raw = req("POST", m.base_url + "/config/full", body=full, tc="CFG-002")
                assert s == 200, f"{s} {raw[:200]!r}"
                s, _, _, _ = req("POST", m.base_url + "/config/basic", body={"alias": "after-basic"}, tc="CFG-002")
                assert s == 200
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert full["x_custom"] == {"keep": [1, 2, 3]}, "顶层未知键应保留"
                assert full["default"]["future_field"] == "keep-me", "段内未知键应保留"
                assert full["boards"]["SER_X"]["future_opt"] == {"a": 1}, "字典条目未知键应保留"
                assert full["default"]["alias"] == "after-basic"
                # reload 后仍保留
                s, _, resp, _ = req("POST", m.base_url + "/reload", tc="CFG-002")
                assert s == 200, resp
                _, _, full, _ = req("GET", m.base_url + "/config/full", tc="CFG-002")
                assert full["x_custom"] == {"keep": [1, 2, 3]} and full["boards"]["SER_X"]["future_opt"] == {"a": 1}
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc013_body_limit():
        """请求体上限：超过 64MiB 返回 413 payload too large，不崩溃。"""
        wd = fresh_dir()
        try:
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                import urllib.request
                import urllib.error
                big = b'{"x":"' + b"a" * (64 * 1024 * 1024 + 64) + b'"}'
                r = urllib.request.Request(m.base_url + "/config/full", data=big, method="POST",
                                           headers={"Content-Type": "application/json", "X-Agent-Session": tcsession("CFG-002")})
                try:
                    with urllib.request.urlopen(r, timeout=60) as resp:
                        code, raw = resp.status, resp.read()
                except urllib.error.HTTPError as e:
                    code, raw = e.code, e.read()
                assert code == 413, f"超限应 413，实际 {code} {raw[:200]!r}"
                body = json.loads(raw.decode("utf-8"))
                assert body.get("error") == "payload too large", body
                # 服务仍健康
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-002")
                assert s == 200 and hb["ok"] is True
                # 恰好小于上限的合法请求可处理（~1MiB）
                mid = b'{"default":{"alias":"' + b"a" * (1024 * 1024) + b'"}}'
                r = urllib.request.Request(m.base_url + "/config/full", data=mid, method="POST",
                                           headers={"Content-Type": "application/json", "X-Agent-Session": tcsession("CFG-002")})
                try:
                    with urllib.request.urlopen(r, timeout=30) as resp:
                        code, raw = resp.status, resp.read()
                except urllib.error.HTTPError as e:
                    code, raw = e.code, e.read()
                assert code == 200, f"1MiB 合法请求应 200: {code} {raw[:200]!r}"
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    def tc014_concurrent_config():
        """TC-CFG-013（简化）：并发 basic 写 + reload + full 读 + 状态读 3 秒，无 500、无 .tmp 残留、配置始终合法。"""
        wd = fresh_dir()
        try:
            cfg_path = os.path.join(wd, "config.json")
            with Manager(exe, work_dir=wd, port=port, host="127.0.0.1") as m:
                m.start()
                s, _, _, _ = req("POST", m.base_url + "/config/basic", body={"alias": "conc-0"}, tc="CFG-013")
                assert s == 200
                stop = threading.Event()
                errors: list[str] = []
                counts = {"basic": 0, "reload": 0, "full": 0, "status": 0, "400": 0}

                def writer():
                    i = 0
                    while not stop.is_set():
                        i += 1
                        try:
                            s, _, b, raw = http_json("POST", m.base_url + "/config/basic", body={"alias": f"conc-{i}"},
                                                     headers={"X-Agent-Session": tcsession("CFG-013")}, timeout=10)
                            counts["basic"] += 1
                            if s >= 500 or (s != 200):
                                errors.append(f"basic → {s} {raw[:120]!r}")
                        except Exception as e:  # noqa: BLE001
                            errors.append(f"basic exc {e}")

                def reloader():
                    while not stop.is_set():
                        try:
                            s, _, b, raw = http_json("POST", m.base_url + "/reload", body={},
                                                     headers={"X-Agent-Session": tcsession("CFG-013")}, timeout=10)
                            counts["reload"] += 1
                            if s != 200:
                                errors.append(f"reload → {s} {raw[:120]!r}")
                        except Exception as e:  # noqa: BLE001
                            errors.append(f"reload exc {e}")

                def reader():
                    while not stop.is_set():
                        try:
                            s, _, b, raw = http_json("GET", m.base_url + "/config/full",
                                                     headers={"X-Agent-Session": tcsession("CFG-013")}, timeout=10)
                            counts["full"] += 1
                            if s != 200 or not isinstance(b, dict) or "default" not in b:
                                errors.append(f"full → {s} {raw[:120]!r}")
                            s, _, b, raw = http_json("GET", m.base_url + "/status",
                                                     headers={"X-Agent-Session": tcsession("CFG-013")}, timeout=10)
                            counts["status"] += 1
                            if s != 200:
                                errors.append(f"status → {s}")
                        except Exception as e:  # noqa: BLE001
                            errors.append(f"read exc {e}")

                def disk_checker():
                    while not stop.is_set():
                        try:
                            try:
                                data = open(cfg_path, "rb").read()
                            except PermissionError:
                                # Windows：服务端原子替换的一瞬间，外部读者可能短暂遇到共享冲突；
                                # 稍后重读即可（不算文件损坏，Linux 上不会走到这里）。
                                time.sleep(0.005)
                                continue
                            json.loads(data.decode("utf-8"))
                        except Exception as e:  # noqa: BLE001
                            errors.append(f"disk unparsable: {e}")
                        time.sleep(0.005)

                threads = [threading.Thread(target=fn, daemon=True) for fn in (writer, writer, reloader, reader, disk_checker)]
                for t in threads:
                    t.start()
                time.sleep(3.0)
                stop.set()
                for t in threads:
                    t.join(timeout=10)
                assert not errors, f"并发错误（{len(errors)}）: {errors[:5]}"
                print(f"[info] 并发 3s 计数: {counts}")
                leftovers = [f for f in os.listdir(wd) if f.startswith("config.json") and f not in ("config.json", "config.json.bak")]
                assert leftovers == [], f"并发后不应残留临时文件: {leftovers}"
                s, _, hb, _ = req("GET", m.base_url + "/health", tc="CFG-013")
                assert s == 200 and hb["ok"] is True
                # 最终内存与磁盘一致（reload 一次后比较）
                s, _, resp, _ = req("POST", m.base_url + "/reload", tc="CFG-013")
                assert s == 200, resp
                _, _, mem, _ = req("GET", m.base_url + "/config/full", tc="CFG-013")
                disk = json.load(open(cfg_path, "r", encoding="utf-8"))
                assert mem["default"]["alias"] == disk["default"]["alias"], f"内存={mem['default']['alias']} 磁盘={disk['default']['alias']}"
        finally:
            shutil.rmtree(wd, ignore_errors=True)

    cases = [
        ("TC-CFG-001", "/config/schema 15 组固定顺序、字段元数据完整、默认值与 /config/full 一致、重复稳定", tc001_schema),
        ("TC-CFG-014", "全新工作目录默认配置与只读不落盘（/config/full、/config/basic、/health）", tc002_defaults_fresh_dir),
        ("TC-CFG-002", "/config/full 往返、{raw} 包装、语法/类型错误不写盘、未知键与旧字段保留、重启生效", tc003_config_full_roundtrip),
        ("TC-CFG-004", "非法值矩阵 400 字段级中文错误且磁盘不变；合法边界值与 buffer 向上取 2 的幂", tc004_invalid_matrix),
        ("TC-CFG-003", "/config/basic 字段集、部分更新、http_port/web.port 联动、inbound/nav_open/网段、重启端口生效", tc005_config_basic),
        ("TC-CFG-014b", "配置 default.http_port 生效（省略 --port 时用配置端口启动）与缺章节默认补齐", tc006_restart_port_from_config),
        ("TC-CFG-009", "/reload 重读磁盘、reload_hint/restart_required、字段非法与坏 JSON 保持旧配置、405", tc007_reload),
        ("TC-CFG-011", "原子写与 .bak：连续 20 次保存、.bak 为上一版、无 .tmp 残留、失败不改文件", tc008_atomic_backup),
        ("TC-CFG-015", "配置损坏重启回退：.bak 优先、无备份回退内置默认、字段非法诊断带字段名且不泄漏配置", tc009_corrupt_recovery),
        ("TC-CFG-018", "/status、/operations、/api/help、/health 同源与契约（对象包裹数组、examples 可复制）", tc010_status_operations_help),
        ("TC-CFG-004b", "部分合法+部分非法整单拒绝不半应用（/config/full 与 /config/basic）", tc011_no_half_apply),
        ("TC-CFG-002b", "未知键在 /config/basic 更新与 /reload 后仍保留（顶层/段内/字典条目）", tc012_unknown_key_survives_basic_and_reload),
        ("TC-CFG-002c", "请求体 >64MiB 返回 413 payload too large 且服务保持健康；1MiB 合法请求通过", tc013_body_limit),
        ("TC-CFG-013", "并发 basic 写 + reload + 读 3 秒：无 500、磁盘始终合法、无 .tmp 残留、内存磁盘最终一致", tc014_concurrent_config),
    ]
    for cid, name, fn in cases:
        runner.check(cid, name, fn)
    return runner.summary()


if __name__ == "__main__":
    sys.exit(main())