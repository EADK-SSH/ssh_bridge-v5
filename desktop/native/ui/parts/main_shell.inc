// S74 模块：main_shell.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ======================= 菜单 =======================
const MenuItem kFileMenu[] = {
    {"menu.file.new_serial", L"新建串口通道…", CMD_FILE_NEW_SERIAL},
    {"menu.file.new_ssh", L"新建 SSH 通道…", CMD_FILE_NEW_SSH},
    {"menu.file.edit", L"编辑当前通道…", CMD_FILE_EDIT_CHANNEL},
    {"menu.file.delete", L"删除当前通道…", CMD_FILE_DEL_CHANNEL},
    {"menu.file.reload", L"重新加载配置", CMD_FILE_RELOAD_CFG},
    {"menu.file.sftp", L"文件页（TFTP / Share 上传下载）…", CMD_FILE_SFTP},
    {"menu.file.tray", L"隐藏到托盘", CMD_FILE_HIDE_TRAY},
    {"menu.file.closehide", L"关窗时隐藏到托盘", CMD_FILE_TRAY_TOGGLE},
    {"menu.file.exit", L"退出", CMD_FILE_EXIT},
};
const MenuItem kViewMenu[] = {
    {"menu.view.refresh", L"刷新状态", CMD_VIEW_REFRESH},
    {"menu.view.reconnect", L"重连当前通道", CMD_VIEW_RECONNECT},
    {"menu.view.disconnect", L"断开当前通道", CMD_VIEW_DISCONNECT},
    {"menu.view.clear", L"清屏（只清本地显示）", CMD_VIEW_CLEAR},
    {"menu.view.copy", L"复制选区", CMD_VIEW_COPY},
    {"menu.view.copy_all", L"复制全部", CMD_VIEW_COPY_ALL},
    {"menu.view.paste", L"粘贴", CMD_VIEW_PASTE},
    {"menu.view.sync_size", L"同步窗口大小到对端", CMD_VIEW_SYNC_SIZE},
    {"menu.view.save_buffer", L"保存终端缓冲…", CMD_VIEW_SAVE_BUFFER},
    {"menu.view.find", L"查找", CMD_VIEW_FIND},
    {"menu.view.find_next", L"查找下一个（F3）", CMD_VIEW_FIND_NEXT},
    {"menu.view.find_prev", L"查找上一个（Shift+F3）", CMD_VIEW_FIND_PREV},
    // S44：终端分屏（v3 有、v4 补齐）；不影响单窗格默认布局
    {"menu.view.split.1", L"终端分屏：单窗格", CMD_VIEW_SPLIT_1},
    {"menu.view.split.2lr", L"终端分屏：左右双窗格", CMD_VIEW_SPLIT_2_LR},
    {"menu.view.split.2", L"终端分屏：上下双窗格", CMD_VIEW_SPLIT_2},
    {"menu.view.split.3l2r1", L"终端分屏：左二右一", CMD_VIEW_SPLIT_3_L2R1},
    {"menu.view.split.3l1r2", L"终端分屏：左一右二", CMD_VIEW_SPLIT_3_L1R2},
    {"menu.view.split.4", L"终端分屏：四窗格", CMD_VIEW_SPLIT_4},
    // S53：v3 视图菜单有「显示状态栏」，v4 补齐
    {"menu.view.statusbar", L"显示状态栏", CMD_VIEW_STATUS_TOGGLE},
    // S63：光标闪烁默认关 —— 500ms 一次的光标闪在四窗格下会被看成「会话框一直闪」
    {"menu.view.caretblink", L"光标闪烁（默认关）", CMD_VIEW_CARET_BLINK},
};
const MenuItem kToolMenu[] = {
    {"menu.tool.control", L"控制…（供电与继电器 / 板卡按钮 / 单路绑定）", CMD_SVC_CTL},
    {"menu.tool.files", L"文件…（Share / TFTP / NFS）", CMD_SVC_FILE_SERVICE},
    {"menu.tool.network", L"网络…（TCP 转发 / 隧道）", CMD_SVC_TCP_FORWARD},
    {"", L"", 0},   // 分隔线：控制 / 文件 / 网络三组与配置分开
    {"menu.tool.global_cfg", L"配置…（基础 / 详细 / 原始 JSON）", CMD_SVC_GLOBAL_CFG},
    {"", L"", 0},
    {"menu.tool.macro", L"宏指令…（逐行下发）", CMD_MORE_MACRO_EDIT},
    {"menu.tool.sendfile", L"发文件到设备…（多协议 + 进度）", CMD_SVC_SEND_FILE},
    {"menu.tool.sendkeys", L"发送按键序列…（/send_keys 序列）", CMD_SVC_SEND_KEYS},
    {"", L"", 0},
    {"menu.tool.watch", L"串口热插拔监听（3s 轮询）", CMD_TOOL_WATCH_TOGGLE},
    {"menu.tool.follow", L"自动跟随运行中的板卡", CMD_TOOL_FOLLOW_TOGGLE},
};
const MenuItem kHelpMenu[] = {
    {"menu.help.update", L"检查更新 / 自更新…", CMD_HELP_CHECK_UPDATE},
    {"menu.help.about", L"关于…", CMD_HELP_ABOUT},
};

struct MenuClick {
    HWND hwnd;
    UINT cmd;
    int kind = 0;   // 0=main 1=svc 2=be 3=sf 4=upd 5=seq
};

// sub-dialogs handle their own context-menu commands
extern HWND g_svc_dlg;
extern HWND g_be_dlg;
extern HWND g_sf_dlg;
extern HWND g_upd_dlg;
extern HWND g_seq_dlg;

// ======================= S19：通道控制面（配置 CRUD / 通道右键 8 项 / 参数对话框） =======================
// 后端契约（src/ 零改动，全部走既有接口）：
//   GET  /config                   → {raw:"<整份配置文本>", config:{...}}
//   POST /config {"config":{...}}  → 整份写回并置 reload_requested（http_manager.c:5395）
//   POST /boards {"op":"delete|enable","type":"serial|ssh","name":..,"enable":bool}（:4661）
// 为什么不用 op=add：它只认 port/serial_device/baudrate/enable/discoverable，而数据位/校验/停止位/
// 流控这些字段只在配置文件里、接口不认（F3-13 要 10 项参数，只靠它做不全）。
// 安全线：GET 回来先 cJSON 解析成功才 POST；解析失败一律不写回（宁可不写，也不写坏配置）。

const UINT kMsgCfgDone = WM_APP + 0x060A;
const wchar_t kChanDlgClass[] = L"SB3_ChanDlg";

struct ChanFields {
    std::wstring name;
    std::wstring type;      // "serial" | "ssh"
    std::wstring device;    // 串口：COMx
    std::wstring host;      // SSH：目标主机
    std::wstring tport;     // SSH：目标端口
    std::wstring user;      // 板系统 / SSH 目标用户名
    std::wstring pass;      // 板系统 / SSH 目标密码
    std::wstring channel_pass; // 通道入站 SSH 密码
    std::wstring baud;
    std::wstring databits;
    std::wstring parity;
    std::wstring stopbits;
    std::wstring flow;
    std::wstring line_ending;
    std::wstring encoding;
    int enable = 1;
    int discoverable = 0;
    // 后端 config.c 的默认为 0；对话框默认 1 会把“没配 timestamp”的旧通道
    // 在保存后突然打开时间戳，属于改配置不改行为。
    int timestamp = 0;
    int dtr = 1;
    int rts = 1;
    int auto_open = 1;
};

struct CfgJob {
    HWND hwnd = nullptr;
    int idx = 0;
    int mode = 0;   // 0 读参数 / 1 保存 / 2 删除 / 3 开关 / 4 /reload / 5 复制目标 SSH / 8 入站地址
    int ok = 0;
    int code = 0;
    std::wstring orig_name, orig_type;   // 编辑前的键（改名时用来摘旧键）
    ChanFields f;                        // 保存入参
    ChanFields out;                      // 读取结果
    char err[200] = {0};
    std::string extra;                   // mode5/8：拼好的 ssh 命令（入站关闭时为空）
    std::wstring info;                   // mode8：信息框正文
};

int cj_int(cJSON* o, const char* k, int def) {
    cJSON* v = o ? cJSON_GetObjectItemCaseSensitive(o, k) : nullptr;
    return cJSON_IsNumber(v) ? v->valueint : def;
}

std::wstring cj_wstr(cJSON* o, const char* k, const wchar_t* def) {
    cJSON* v = o ? cJSON_GetObjectItemCaseSensitive(o, k) : nullptr;
    return cJSON_IsString(v) ? from_utf8(v->valuestring) : std::wstring(def);
}

void cfg_set_str(cJSON* o, const char* k, const std::wstring& w) {
    cJSON_DeleteItemFromObjectCaseSensitive(o, k);
    cJSON_AddStringToObject(o, k, to_utf8(w).c_str());
}

void cfg_set_num(cJSON* o, const char* k, const std::wstring& w, int def) {
    int v = w.empty() ? def : _wtoi(w.c_str());
    cJSON_DeleteItemFromObjectCaseSensitive(o, k);
    cJSON_AddNumberToObject(o, k, v);
}

void cfg_set_bool(cJSON* o, const char* k, int on) {
    cJSON_DeleteItemFromObjectCaseSensitive(o, k);
    cJSON_AddBoolToObject(o, k, on ? 1 : 0);
}

int cfg_bool(cJSON* o, const char* k, int def) {
    cJSON* v = o ? cJSON_GetObjectItemCaseSensitive(o, k) : nullptr;
    if (cJSON_IsBool(v)) return cJSON_IsTrue(v) ? 1 : 0;
    if (cJSON_IsNumber(v)) return v->valueint != 0;
    return def;
}

// v3 配置把 boards/ssh 写成数组，v4 写成对象。读取时两种都认；
// 保存时保持原 section 形态（数组仍是数组、对象仍是对象），只改目标条目，
// 不能为了编辑一个通道就把整段数组转成对象——那会改变顺序，也会让
// 其余条目在下一次保存前处于“半迁移”状态。
cJSON* cfg_section_raw(cJSON* cfg, const char* key) {
    return cfg ? cJSON_GetObjectItemCaseSensitive(cfg, key) : nullptr;
}

cJSON* cfg_section_find(cJSON* cfg, const char* key, const char* name) {
    cJSON* s = cfg_section_raw(cfg, key);
    cJSON* it = nullptr;
    if (!s || !name || !name[0]) return nullptr;
    if (cJSON_IsObject(s)) {
        cJSON* o = cJSON_GetObjectItemCaseSensitive(s, name);
        return cJSON_IsObject(o) ? o : nullptr;
    }
    if (cJSON_IsArray(s)) {
        cJSON_ArrayForEach(it, s) {
            cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
            if (cJSON_IsObject(it) && cJSON_IsString(nm) && nm->valuestring &&
                strcmp(nm->valuestring, name) == 0)
                return it;
        }
    }
    return nullptr;
}

// 找到/新建要编辑的条目，并保持 section 原形态。
// 数组：原条目原地改（调用方随后写 name 字段）；新条目 append。
// 对象：同名原地改；改名时复制→摘旧键→按新键挂回；新条目按 name 挂入。
cJSON* cfg_section_put(cJSON* cfg, const char* key, const char* old_name, const char* new_name) {
    cJSON* s = cfg_section_raw(cfg, key);
    cJSON* o = cfg_section_find(cfg, key, old_name);
    int is_array = cJSON_IsArray(s);
    if (o) {
        if (!is_array && old_name && new_name && strcmp(old_name, new_name) != 0) {
            cJSON* dup = cJSON_Duplicate(o, 1);
            cJSON_DeleteItemFromObjectCaseSensitive(s, old_name);
            cJSON_AddItemToObject(s, new_name, dup);
            return dup;
        }
        return o;
    }
    if (!new_name || !new_name[0]) return nullptr;
    cJSON* n = cJSON_CreateObject();
    if (is_array) {
        cJSON_AddItemToArray(s, n);
        return n;
    }
    if (!cJSON_IsObject(s)) {
        s = cJSON_CreateObject();
        cJSON_AddItemToObject(cfg, key, s);
    }
    cJSON_AddItemToObject(s, new_name, n);
    return n;
}

std::wstring cfg_parity_display(const std::wstring& p) {
    if (p.empty() || p == L"N" || p == L"n" || p == L"none") return L"none";
    if (p == L"E" || p == L"e" || p == L"even") return L"even";
    if (p == L"O" || p == L"o" || p == L"odd") return L"odd";
    if (p == L"M" || p == L"m" || p == L"mark") return L"mark";
    if (p == L"S" || p == L"s" || p == L"space") return L"space";
    return p;
}

DWORD WINAPI cfg_thread(LPVOID param) {
    CfgJob* j = static_cast<CfgJob*>(param);
    if (!j) return 0;
    const HostTarget& t = kHosts[j->idx];
    const std::string name_u8 = to_utf8(j->orig_name);
    const std::string type_u8 = to_utf8(j->orig_type);
    auto failmsg = [&](const char* s) {
        if (j->err[0] == 0) std::snprintf(j->err, sizeof(j->err), "%s", s ? s : "failed");
    };

    if (j->mode == 4) {   // 重新加载配置
        std::string resp;
        j->code = http_post_json(t, L"/reload", "{}", &resp);
        j->ok = (j->code == 200);
        if (!j->ok) failmsg(resp.empty() ? "POST /reload 无响应" : resp.c_str());
    } else if (j->mode == 6 || j->mode == 7) {
        /* S87：重连必须是“真重连”。/reconnect 对串口是重开设备，对 SSH 是重拨 target。
           S95：先直接 /reconnect；只有通道被禁用/不存在（404）时，mode 7 才 enable + 重试。
           以前每次重连都先 POST /boards enable=true，会触发整份配置热加载，
           在离线 SSH 上把后端阻塞数秒，桌面既报 HTTP 0，还可能被 supervisor 误判成宕机。 */
        std::string body = (j->orig_type == L"ssh")
                               ? "{\"link\":\"" + name_u8 + "\"}"
                               : "{\"board\":\"" + name_u8 + "\"}";
        std::string resp;
        j->code = http_post_json(t, L"/reconnect", body, &resp, 10000);
        if (j->mode == 7 && j->code == 404) {
            std::string ebody = "{\"op\":\"enable\",\"type\":\"" + type_u8 +
                                "\",\"name\":\"" + name_u8 + "\",\"enable\":true}";
            std::string eresp;
            int code = http_post_json(t, L"/boards", ebody, &eresp, 5000);
            if (code != 200) {
                failmsg(eresp.empty() ? "POST /boards 无响应" : eresp.c_str());
                j->code = code;
                PostMessageW(j->hwnd, kMsgCfgDone, 0, (LPARAM)j);
                return 0;
            }
            Sleep(400);   /* 等热加载把 bridge 拉起；/reconnect 才能找到它 */
            resp.clear();
            j->code = http_post_json(t, L"/reconnect", body, &resp, 10000);
        }
        j->ok = (j->code == 200);
        if (!j->ok) {
            failmsg(resp.empty() ? "POST /reconnect 无响应" : resp.c_str());
        }
    } else if (j->mode == 2 || j->mode == 3) {   // 删除 / 开关（后端原生接口）
        std::string body = "{\"op\":\"";
        body += (j->mode == 2) ? "delete" : "enable";
        body += "\",\"type\":\"" + type_u8 + "\",\"name\":\"" + name_u8 + "\"";
        if (j->mode == 3) body += std::string(",\"enable\":") + (j->f.enable ? "true" : "false");
        body += "}";
        std::string resp;
        j->code = http_post_json(t, L"/boards", body, &resp);
        j->ok = (j->code == 200);
        if (!j->ok) failmsg(resp.empty() ? "POST /boards 无响应" : resp.c_str());
    } else if (j->mode == 8) {   // 查看入站地址 / 入站 SSH（/health + 通道入站密码）
        std::string health_body, cfg_body;
        int ms = 0;
        if (!http_get_path(t, L"/health", &health_body, &ms)) {
            failmsg("GET /health 失败（后端不可达）");
        } else {
            cJSON* h = cJSON_Parse(health_body.c_str());
            if (!h) {
                failmsg("/health JSON 解析失败");
            } else {
                int shared = cfg_bool(h, "inbound_ssh_shared", 0);
                int port = cj_int(h, "inbound_ssh_port", 2222);
                std::wstring hip = cj_wstr(h, "host_ip", L"");
                if (hip.empty()) hip = L"127.0.0.1";
                cJSON_Delete(h);

                int has_pass = 0;
                if (!http_get_path(t, L"/config/full", &cfg_body, &ms)) {
                    failmsg("GET /config 失败（后端不可达）");
                } else {
                    cJSON* root = cJSON_Parse(cfg_body.c_str());
                    cJSON* rawj = root ? cJSON_GetObjectItemCaseSensitive(root, "raw") : nullptr;
                    cJSON* cfg = (cJSON_IsString(rawj) && rawj->valuestring)
                                     ? cJSON_Parse(rawj->valuestring)
                                     : nullptr;
                    if (!cfg) {
                        failmsg("配置 JSON 解析失败");
                    } else {
                        const char* sec = (j->orig_type == L"ssh") ? "ssh" : "boards";
                        cJSON* o = cfg_section_find(cfg, sec, name_u8.c_str());
                        if (!cJSON_IsObject(o)) {
                            failmsg("配置里找不到该通道");
                        } else {
                            std::wstring cp = cj_wstr(o, "channel_password", L"");
                            if (cp.empty()) cp = cj_wstr(o, "inbound_password", L"");
                            if (cp.empty()) cp = cj_wstr(o, "password", L"");
                            /* 与后端 config.c 三级继承一致：通道未写/为空回落 default.password */
                            if (cp.empty()) {
                                cJSON* dj = cJSON_GetObjectItemCaseSensitive(cfg, "default");
                                if (cJSON_IsObject(dj)) cp = cj_wstr(dj, "password", L"");
                            }
                            has_pass = cp.empty() ? 0 : 1;
                            j->ok = 1;
                        }
                        cJSON_Delete(cfg);
                    }
                    if (root) cJSON_Delete(root);
                }

                if (j->ok) {
                    std::wstring typ =
                        (j->orig_type == L"ssh") ? L"SSH" : L"串口";
                    std::wstring msg;
                    msg += L"通道：" + j->orig_name + L"  ·  " + typ + L"\n\n";
                    if (!shared) {
                        msg += L"入站状态：共享入站 SSH 已关闭（inbound_ssh.enable=false）\n";
                        msg += L"该通道当前没有入站 SSH 入口；请到全局配置启用。\n";
                        j->extra.clear();
                    } else {
                        std::wstring addr =
                            hip + L":" + std::to_wstring(port > 0 ? port : 2222);
                        std::string cmd = "ssh -p " + std::to_string(port > 0 ? port : 2222) +
                                          " " + name_u8 + "@" + to_utf8(hip);
                        j->extra = cmd;
                        msg += L"入站状态：共享入站 SSH 已启用\n";
                        msg += L"入站地址：" + addr + L"\n";
                        msg += L"入站 SSH 命令：\n  " + from_utf8(cmd) + L"\n\n";
                        msg += has_pass ? L"口令：已设入站密码\n"
                                        : L"口令：未设入站密码（none 免密）\n";
                        msg += L"\n点击「是」可将入站 SSH 命令复制到剪贴板。";
                    }
                    j->info = msg;
                    j->out.name = j->orig_name;
                    j->out.type = typ;
                    j->out.enable = shared;
                }
            }
        }
    } else {
        std::string cfg_body;
        int ms = 0;
        if (!http_get_path(t, L"/config/full", &cfg_body, &ms)) {
            failmsg("GET /config 失败（后端不可达）");
        } else {
            cJSON* root = cJSON_Parse(cfg_body.c_str());
            cJSON* rawj = root ? cJSON_GetObjectItemCaseSensitive(root, "raw") : nullptr;
            ui_bridge_log("cfg load bytes=%d outer_ok=%d raw=%d", (int)cfg_body.size(),
                          root ? 1 : 0,
                          (cJSON_IsString(rawj) && rawj->valuestring) ? (int)strlen(rawj->valuestring)
                                                                      : -1);
            cJSON* cfg = (cJSON_IsString(rawj) && rawj->valuestring)
                             ? cJSON_Parse(rawj->valuestring)
                             : nullptr;
            if (!cfg) {
                failmsg("配置 JSON 解析失败（未写回）");
            } else {
                const char* sec = (j->orig_type == L"ssh") ? "ssh" : "boards";
                cJSON* o = cfg_section_find(cfg, sec, name_u8.c_str());
                if (j->mode == 0 || j->mode == 5) {
                    if (!cJSON_IsObject(o)) {
                        failmsg("配置里找不到该通道");
                    } else {
                        j->out.name = j->orig_name;
                        j->out.type = j->orig_type;
                        j->out.device = cj_wstr(o, "serial_device", L"");
                        j->out.host = cj_wstr(o, "target_host", L"");
                        if (j->out.host.empty()) j->out.host = cj_wstr(o, "host", L"");
                        j->out.user = cj_wstr(o, "target_username", L"");
                        if (j->out.user.empty()) j->out.user = cj_wstr(o, "username", L"");
                        j->out.pass = cj_wstr(o, "target_password", L"");
                        if (j->out.pass.empty()) j->out.pass = cj_wstr(o, "password", L"");
                        j->out.baud = std::to_wstring(cj_int(o, "baudrate", 115200));
                        j->out.databits = std::to_wstring(cj_int(o, "databits", 8));
                        j->out.parity = cfg_parity_display(cj_wstr(o, "parity", L"none"));
                        {
                            int sb10 = cj_int(o, "stopbits_x10", 0);
                            if (sb10 == 15) j->out.stopbits = L"1.5";
                            else if (sb10 == 20) j->out.stopbits = L"2";
                            else j->out.stopbits = cj_wstr(o, "stopbits", L"1");
                        }
                        j->out.flow = cj_wstr(o, "flowcontrol", L"none");
                        int tport = cj_int(o, "target_port", 0);
                        if (tport <= 0) tport = cj_int(o, "port", 22);
                        j->out.tport = std::to_wstring(tport > 0 ? tport : 22);
                        j->out.channel_pass = cj_wstr(o, "channel_password", L"");
                        if (j->out.channel_pass.empty()) j->out.channel_pass = cj_wstr(o, "inbound_password", L"");
                        // v3 只有 password 一个字段，同时承担入站密码；不预填会让
                        // 用户“打开编辑→直接保存”后把原有入站密码清空。
                        if (j->out.channel_pass.empty()) j->out.channel_pass = cj_wstr(o, "password", L"");
                        j->out.line_ending = cj_wstr(o, "line_ending", L"crlf");
                        j->out.encoding = cj_wstr(o, "encoding", L"utf-8");
                        j->out.timestamp = cfg_bool(o, "timestamp", 0);
                        j->out.dtr = cfg_bool(o, "dtr", 1);
                        j->out.rts = cfg_bool(o, "rts", 1);
                        j->out.auto_open = cfg_bool(o, "auto_open", 1);
                        cJSON* en = cJSON_GetObjectItemCaseSensitive(o, "enable");
                        j->out.enable = !(cJSON_IsFalse(en) ||
                                          (cJSON_IsNumber(en) && en->valuedouble == 0));
                        cJSON* di = cJSON_GetObjectItemCaseSensitive(o, "discoverable");
                        j->out.discoverable = (cJSON_IsTrue(di) ||
                                               (cJSON_IsNumber(di) && di->valueint != 0));
                        j->ok = 1;
                        if (j->mode == 5) {
                            std::string cmd = "ssh -p " + to_utf8(j->out.tport);
                            std::wstring u = j->out.user, h = j->out.host;
                            j->extra = cmd + " " + to_utf8(u.empty() ? h : u + L"@" + h);
                        }
                    }
                } else {   // 保存（改字段 / 新建 / 改名）
                    std::wstring new_name = j->f.name;
                    std::string new_u8 = to_utf8(new_name);
                    if (new_u8.empty()) {
                        failmsg("通道名不能为空");
                    } else if (new_u8 != name_u8 &&
                               (cfg_section_find(cfg, "boards", new_u8.c_str()) ||
                                cfg_section_find(cfg, "ssh", new_u8.c_str()))) {
                        failmsg("通道名已存在");
                    } else {
                        // 保持原 section 形态：数组仍是数组、对象仍是对象；
                        // 原条目原地改，绝不把整段数组替换成只剩当前通道的对象。
                        o = cfg_section_put(cfg, sec, name_u8.empty() ? nullptr : name_u8.c_str(),
                                            new_u8.c_str());
                        if (!cJSON_IsObject(o)) {
                            failmsg("通道条目创建失败（未写回）");
                        } else {
                            cfg_set_str(o, "name", new_name);
                            cfg_set_bool(o, "enable", j->f.enable);
                            cfg_set_bool(o, "discoverable", j->f.discoverable);
                            cfg_set_str(o, "password", j->f.channel_pass);
                            cfg_set_bool(o, "timestamp", j->f.timestamp);
                            cfg_set_str(o, "target_username", j->f.user);
                            cfg_set_str(o, "target_password", j->f.pass);
                            if (j->f.type == L"ssh") {
                                cfg_set_str(o, "target_host", j->f.host);
                                cfg_set_num(o, "target_port", j->f.tport, 22);
                                /* v3 的 host/port 已迁移到 target_host/target_port，避免双份字段 */
                                cJSON_DeleteItemFromObjectCaseSensitive(o, "host");
                                cJSON_DeleteItemFromObjectCaseSensitive(o, "port");
                            } else {
                                cfg_set_str(o, "serial_device", j->f.device);
                                cfg_set_num(o, "baudrate", j->f.baud, 115200);
                                cfg_set_num(o, "databits", j->f.databits, 8);
                                cfg_set_str(o, "parity", j->f.parity.empty() ? L"none" : j->f.parity);
                                cfg_set_str(o, "stopbits", j->f.stopbits.empty() ? L"1" : j->f.stopbits);
                                // 后端优先读 stopbits_x10；老配置里有这个字段时必须同步，
                                // 否则界面改成 2 位停止位、后端仍按旧的 x10=10 跑 1 位。
                                int sb10 = (j->f.stopbits == L"1.5") ? 15
                                          : (j->f.stopbits == L"2") ? 20 : 10;
                                cfg_set_num(o, "stopbits_x10", std::to_wstring(sb10), 10);
                                cfg_set_str(o, "flowcontrol", j->f.flow.empty() ? L"none" : j->f.flow);
                                cfg_set_str(o, "line_ending", j->f.line_ending.empty() ? L"crlf" : j->f.line_ending);
                                cfg_set_str(o, "encoding", j->f.encoding.empty() ? L"utf-8" : j->f.encoding);
                                cfg_set_bool(o, "dtr", j->f.dtr);
                                cfg_set_bool(o, "rts", j->f.rts);
                                cfg_set_bool(o, "auto_open", j->f.auto_open);
                            }
                            char* printed = cJSON_PrintUnformatted(cfg);
                            std::string body =
                                printed ? std::string("{\"config\":") + printed + "}" : std::string();
                            if (printed) free(printed);
                            if (body.empty()) {
                                failmsg("配置序列化失败（未写回）");
                            } else {
                                std::string resp;
                                j->code = http_post_json(t, L"/config/full", body, &resp);
                                j->ok = (j->code == 200);
                                if (!j->ok) failmsg(resp.empty() ? "POST /config 无响应" : resp.c_str());
                            }
                        }
                    }
                }
                cJSON_Delete(cfg);
            }
            if (root) cJSON_Delete(root);
        }
    }

    if (j->hwnd) PostMessageW(j->hwnd, kMsgCfgDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_cfg_job(HWND hwnd, int mode, const std::wstring& name, const std::wstring& type,
                   const ChanFields& f) {
    CfgJob* j = new CfgJob();
    j->hwnd = hwnd;
    j->idx = g.host_sel;
    j->mode = mode;
    j->orig_name = name;
    j->orig_type = type;
    j->f = f;
    HANDLE th = CreateThread(nullptr, 0, cfg_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else delete j;
}

void on_menu_virtual_click(void* user) {
    MenuClick* m = static_cast<MenuClick*>(user);
    if (!m || !m->hwnd) return;
    // S99: sub-dialog context menus must dispatch to their own window proc
    HWND target = m->hwnd;
    if (m->kind == 1 && g_svc_dlg && IsWindow(g_svc_dlg)) target = g_svc_dlg;
    else if (m->kind == 2 && g_be_dlg && IsWindow(g_be_dlg)) target = g_be_dlg;
    else if (m->kind == 3 && g_sf_dlg && IsWindow(g_sf_dlg)) target = g_sf_dlg;
    else if (m->kind == 4 && g_upd_dlg && IsWindow(g_upd_dlg)) target = g_upd_dlg;
    else if (m->kind == 5 && g_seq_dlg && IsWindow(g_seq_dlg)) target = g_seq_dlg;
    PostMessageW(target, WM_COMMAND, MAKEWPARAM(m->cmd, 0), 0);
    PostMessageW(m->hwnd, kMsgStateSync, 0, 0);
}

// S43：主题菜单命令段（6100..6119），避开 1000..6000 的通用菜单段
const UINT kCmdThemeBase = 6100;

// ======================= S43：自绘菜单条 =======================
// 原生菜单栏（NC 区）在 Win11 不会跟随 uxtheme ForceDark，永远是白条；
// 改为自绘一条客户端内的菜单条，弹出菜单仍用原生 HMENU（TrackPopupMenu），命令 id 不变。
HWND g_mstrip = nullptr;
HMENU g_mroot = nullptr;
HMENU g_msubs[4] = {nullptr, nullptr, nullptr, nullptr};
const wchar_t* kMenuTitles[4] = {L"文件", L"视图", L"工具", L"帮助"};
int g_mhover = -1;

int mstrip_h() { return MulDiv(26, g.dpi > 0 ? g.dpi : 96, 96); }

// S58：布局自检字段（/state 暴露，用来确认窗口尺寸/头部/状态栏的真实取值）
static int g_dbg_cw = 0, g_dbg_ch = 0, g_dbg_top = 0, g_dbg_sb = 0;
static int g_dbg_tx = 0, g_dbg_ty = 0, g_dbg_tw = 0, g_dbg_th = 0;
static int g_dbg_pw = 0, g_dbg_ph = 0;
static int g_dbg_compact = 0;       // S79：窄窗紧凑左栏（不再自动收起，通道名按宽度截断）
static bool g_tab_mini = false;
static bool g_tab_compact = false;  // N-18：小字号 + 完整两字（放不下完整字号的兜底档）
static bool g_tab_style_init = false;
static bool g_tab_applying = false;

// S80：只有 3 个页签时不需要系统自带的左右滚动箭头；箭头既占一个页签宽度，
//       又是原生 msctls_updown32，深色主题下会留成浅色系统控件。隐藏它，3 个页签
//       必须全部排进可视区（由 tab_items_fit 按实际宽度判断）。
static void tab_hide_scroll(HWND tab) {
    if (!tab) return;
    if (TabCtrl_GetItemCount(tab) > 3) return;
    EnumChildWindows(tab, [](HWND h, LPARAM) -> BOOL {
        wchar_t cls[64] = {0};
        GetClassNameW(h, cls, 64);
        if (_wcsicmp(cls, L"msctls_updown32") == 0) {
            ui_bridge_set_id(h, "tab.main.overflow");
            ShowWindow(h, SW_HIDE);
        }
        return TRUE;
    }, 0);
}

static HFONT tab_mini_font() {
    static HFONT f = nullptr;
    if (!f) {
        int dpi = g.dpi > 0 ? g.dpi : 96;
        f = CreateFontW(-MulDiv(8, dpi, 96), 0, 0, 0, FW_NORMAL, FALSE, FALSE, FALSE,
                        DEFAULT_CHARSET, OUT_TT_PRECIS, CLIP_DEFAULT_PRECIS,
                        CLEARTYPE_QUALITY, DEFAULT_PITCH | FF_DONTCARE, L"Microsoft YaHei");
    }
    return f;
}

// 页签是否「三项全部可见」：按每一项的实际宽度求和，不切换当前项。
// 这样不会触发 TCN_SELCHANGE 导致 layout 重入，也不会把选中态滚到另一页。
static bool tab_items_fit(HWND tab) {
    if (!tab) return true;
    int n = TabCtrl_GetItemCount(tab);
    if (n <= 0) return true;
    RECT client{};
    GetClientRect(tab, &client);
    int avail = client.right - client.left;
    int total = 0;
    for (int i = 0; i < n; ++i) {
        RECT ir{};
        if (!TabCtrl_GetItemRect(tab, i, &ir)) return false;
        int w = ir.right - ir.left;
        if (w > 0) total += w;
    }
    return total <= avail;
}

// S58/S88/N-18：三档自适应——完整字号两字 → 小字号两字 → 小字号单字。
// 中间那档专治「窗口刚缩一点就直接掉成单字」：窄宽时先换小字号保住「通道/文件/网络」，
// 实在放不下才退单字。这里只更新已有 item 的文字/字体/内边距，不删除重建。
static void tab_set_stage(int stage, bool force = false) {   // 0 完整 / 1 小字号两字 / 2 小字号单字
    if (!g_tab) return;
    bool mini = (stage >= 2);
    bool compact = (stage == 1);
    if (!force && g_tab_style_init && mini == g_tab_mini && compact == g_tab_compact) return;
    int dpi = g.dpi > 0 ? g.dpi : 96;
    // 先落下状态，后续 WM_SETFONT/TCM_* 即使同步触发 layout，也不会再走回旧模式。
    g_tab_applying = true;
    g_tab_mini = mini;
    g_tab_compact = compact;
    g_tab_style_init = true;
    HFONT f = (mini || compact) ? tab_mini_font() : g_font;
    if (!f) f = g_font;
    SendMessageW(g_tab, WM_SETFONT, (WPARAM)f, TRUE);
    SendMessageW(g_tab, TCM_SETMINTABWIDTH, 0,
                 (LPARAM)(mini ? MulDiv(20, dpi, 96) : -1));
    int px = MulDiv(2, dpi, 96);
    int py = MulDiv(mini ? 1 : 2, dpi, 96);
    SendMessageW(g_tab, TCM_SETPADDING, MAKELPARAM(px, py), 0);
    const wchar_t* full[3] = {L"通道", L"文件", L"网络"};
    const wchar_t* small3[3] = {L"通", L"文", L"网"};
    for (int i = 0; i < 3; ++i) {
        TCITEMW it{};
        it.mask = TCIF_TEXT;
        it.pszText = (LPWSTR)(mini ? small3[i] : full[i]);
        SendMessageW(g_tab, TCM_SETITEMW, (WPARAM)i, (LPARAM)&it);
    }
    // 改完文字后再设一次最小宽度/内边距，促使原生 Tab 重算三项宽度。
    SendMessageW(g_tab, TCM_SETMINTABWIDTH, 0,
                 (LPARAM)(mini ? MulDiv(20, dpi, 96) : -1));
    SendMessageW(g_tab, TCM_SETPADDING, MAKELPARAM(px, py), 0);
    tab_hide_scroll(g_tab);
    // 自绘页签会先整块填背景，这里不需要 RDW_ERASE；只同步补一帧。
    InvalidateRect(g_tab, nullptr, FALSE);
    UpdateWindow(g_tab);
    // 同步消息可能在函数中途重入 layout；最终以本次调用的模式为准。
    g_tab_mini = mini;
    g_tab_compact = compact;
    g_tab_applying = false;
}

// 按实际宽度选最合适的档位：能完整就完整，否则小字号两字，再不行才单字。
static void tab_autofit() {
    tab_set_stage(0);
    if (tab_items_fit(g_tab)) return;
    tab_set_stage(1);
    if (tab_items_fit(g_tab)) return;
    tab_set_stage(2);
}

int mstrip_tw(HDC dc, int i) {
    int pad = MulDiv(16, g.dpi > 0 ? g.dpi : 96, 96);
    SIZE sz{};
    if (dc && g_font) {
        SelectObject(dc, g_font);
        GetTextExtentPoint32W(dc, kMenuTitles[i], (int)wcslen(kMenuTitles[i]), &sz);
    }
    return sz.cx + pad * 2;
}

int mstrip_item_at(HWND h, int x) {
    HDC dc = GetDC(h);
    int acc = 0, hit = -1;
    for (int i = 0; i < 4; ++i) {
        int w = mstrip_tw(dc, i);
        if (x >= acc && x < acc + w) { hit = i; break; }
        acc += w;
    }
    if (dc) ReleaseDC(h, dc);
    return hit;
}

void mstrip_open(HWND h, int i) {
    if (i < 0 || i > 3 || !g_msubs[i]) return;
    HWND root = GetAncestor(h, GA_ROOT);
    SetForegroundWindow(root);
    HDC dc = GetDC(h);
    int acc = 0;
    for (int k = 0; k < i; ++k) acc += mstrip_tw(dc, k);
    if (dc) ReleaseDC(h, dc);
    POINT pt = {acc, mstrip_h()};
    ClientToScreen(h, &pt);
    sb3::theme::menu_popup(g_msubs[i], TPM_LEFTALIGN | TPM_TOPALIGN, pt.x, pt.y, root);
    PostMessageW(root, WM_NULL, 0, 0);
}

void mstrip_paint(HWND h, HDC dc) {
    const sb3::theme::Theme& t = sb3::theme::now();
    RECT rc;
    GetClientRect(h, &rc);
    FillRect(dc, &rc, sb3::theme::brush_panel());
    HBRUSH line_br = CreateSolidBrush(t.line);
    RECT ln = rc;
    ln.top = rc.bottom - 1;
    if (ln.top < 0) ln.top = 0;
    FillRect(dc, &ln, line_br);
    DeleteObject(line_br);

    SetBkMode(dc, TRANSPARENT);
    if (g_font) SelectObject(dc, g_font);
    int acc = 0;
    for (int i = 0; i < 4; ++i) {
        int w = mstrip_tw(dc, i);
        RECT ir = {acc, 0, acc + w, rc.bottom - 1};
        if (i == g_mhover) {
            HBRUSH hb = CreateSolidBrush(t.selBg);
            FillRect(dc, &ir, hb);
            DeleteObject(hb);
        }
        SetTextColor(dc, i == g_mhover ? t.selText : t.text);
        RECT tr = ir;
        tr.left += MulDiv(16, g.dpi > 0 ? g.dpi : 96, 96);
        DrawTextW(dc, kMenuTitles[i], -1, &tr, DT_LEFT | DT_VCENTER | DT_SINGLELINE);
        // S48：右下角淡色标出 Alt 助记键（不占宽度，只画在右侧内边距里）
        {
            static const wchar_t* kMn[4] = {L"F", L"V", L"T", L"H"};
            RECT mr = ir;
            mr.right -= MulDiv(4, g.dpi > 0 ? g.dpi : 96, 96);
            SetTextColor(dc, i == g_mhover ? t.selText : t.dim);
            DrawTextW(dc, kMn[i], -1, &mr, DT_RIGHT | DT_VCENTER | DT_SINGLELINE);
        }
        acc += w;
    }
}

LRESULT CALLBACK mstrip_proc(HWND h, UINT m, WPARAM wp, LPARAM lp) {
    switch (m) {
        case WM_ERASEBKGND:
            return 1;
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(h, &ps);
            mstrip_paint(h, dc);
            EndPaint(h, &ps);
            return 0;
        }
        case WM_PRINTCLIENT:
            mstrip_paint(h, (HDC)wp);
            return 0;
        case WM_MOUSEMOVE: {
            int hi = mstrip_item_at(h, (int)(short)LOWORD(lp));
            if (hi != g_mhover) {
                g_mhover = hi;
                InvalidateRect(h, nullptr, FALSE);
            }
            TRACKMOUSEEVENT tme{};
            tme.cbSize = sizeof(tme);
            tme.dwFlags = TME_LEAVE;
            tme.hwndTrack = h;
            TrackMouseEvent(&tme);
            return 0;
        }
        case WM_MOUSELEAVE:
            g_mhover = -1;
            InvalidateRect(h, nullptr, FALSE);
            return 0;
        case WM_LBUTTONDOWN:
            mstrip_open(h, mstrip_item_at(h, (int)(short)LOWORD(lp)));
            return 0;
        case WM_LBUTTONUP:
            return 0;
        case WM_SETCURSOR:
            SetCursor(LoadCursorW(nullptr, IDC_ARROW));
            return TRUE;
        default:
            break;
    }
    return DefWindowProcW(h, m, wp, lp);
}

void build_menu(HWND hwnd) {
    HMENU menu = CreateMenu();
    static std::vector<std::unique_ptr<MenuClick>> clicks;
    struct Group {
        const wchar_t* title;
        const MenuItem* items;
        int n;
    } groups[4] = {{L"文件", kFileMenu, (int)(sizeof(kFileMenu) / sizeof(kFileMenu[0]))},
                   {L"视图", kViewMenu, (int)(sizeof(kViewMenu) / sizeof(kViewMenu[0]))},
                   {L"工具", kToolMenu, (int)(sizeof(kToolMenu) / sizeof(kToolMenu[0]))},
                   {L"帮助", kHelpMenu, (int)(sizeof(kHelpMenu) / sizeof(kHelpMenu[0]))}};
    for (const auto& gr : groups) {
        HMENU sub = CreatePopupMenu();
        for (int i = 0; i < gr.n; ++i) {
            if (gr.items[i].cmd == 0) {   // S76：菜单分隔线
                AppendMenuW(sub, MF_SEPARATOR, 0, nullptr);
                continue;
            }
            AppendMenuW(sub, MF_STRING, gr.items[i].cmd, gr.items[i].text);
            RECT z = {0, 0, 0, 0};
            std::string nm = to_utf8(gr.items[i].text);
            clicks.emplace_back(new MenuClick{hwnd, gr.items[i].cmd});
            ui_bridge_add_virtual_ex(gr.items[i].bridge, "menu", nm.c_str(), z, TRUE, nm.c_str(),
                                     on_menu_virtual_click, nullptr, clicks.back().get());
        }
        AppendMenuW(menu, MF_POPUP, (UINT_PTR)sub, gr.title);
    }
    // S85：视图 → 主题（10 套精选 + 原生，子菜单）。每项都登记虚拟控件，便于桥接逐套点击 + 截图。
    // S60c：第 11 套「默认（系统）」保留原生观感，菜单标题动态计数。
    {
        HMENU view = GetSubMenu(menu, 1);
        HMENU thm = CreatePopupMenu();
        for (int i = 0; i < sb3::theme::count(); ++i) {
            wchar_t lab[96];
            std::swprintf(lab, 96, L"%02d  %ls · %ls", i + 1, sb3::theme::name_at(i),
                          sb3::theme::tag_at(i));
            UINT cmd = kCmdThemeBase + (UINT)i;
            AppendMenuW(thm, MF_STRING, cmd, lab);
            std::string nm = to_utf8(lab);
            std::string bid = "menu.view.theme." + std::to_string(i);
            RECT z = {0, 0, 0, 0};
            clicks.emplace_back(new MenuClick{hwnd, cmd});
            ui_bridge_add_virtual_ex(bid.c_str(), "menu", nm.c_str(), z, TRUE, nm.c_str(),
                                     on_menu_virtual_click, nullptr, clicks.back().get());
        }
        wchar_t lbl[32];
        std::swprintf(lbl, 32, L"主题（%d 套）", sb3::theme::count());
        AppendMenuW(view, MF_POPUP, (UINT_PTR)thm, lbl);
    }
    // S31：右键菜单项也登记成虚拟控件（role=menu），菜单与虚拟项来自同一张表
    struct CtxGroup {
        const MenuItem* items;
        int n;
        int kind = 0;
    } ctxs[] = {{kChanCtxActionMenu, CTX_N(kChanCtxActionMenu)},
                {kChanCtxSerialParamMenu, CTX_N(kChanCtxSerialParamMenu)},
                {kChanCtxSerialMenu, CTX_N(kChanCtxSerialMenu)},
                {kChanCtxFileMenu, CTX_N(kChanCtxFileMenu)},
                {kChanCtxSshMenu, CTX_N(kChanCtxSshMenu)},
                {kChanCtxDangerMenu, CTX_N(kChanCtxDangerMenu)},
                {kChanCtxGlobalActionMenu, CTX_N(kChanCtxGlobalActionMenu)},
                {kChanCtxGlobalNewMenu, CTX_N(kChanCtxGlobalNewMenu)},
                {kFileCtxMenu, CTX_N(kFileCtxMenu)},
                {kDevCtxMenu, CTX_N(kDevCtxMenu)},
                {kTermCtxPrimary, CTX_N(kTermCtxPrimary)},
                {kTermCtxSize, CTX_N(kTermCtxSize)},
                {kTermCtxFont, CTX_N(kTermCtxFont)},
                {kTermCtxSend, CTX_N(kTermCtxSend)},
                {kTermCtxUpload, CTX_N(kTermCtxUpload)},
                {kTermCtxFind, CTX_N(kTermCtxFind)},
                {kTermCtxView, CTX_N(kTermCtxView)},
                {kTermCtxSplit, CTX_N(kTermCtxSplit)},
                {kSearchCtxMenu, CTX_N(kSearchCtxMenu)}, {kHostCtxMenu, CTX_N(kHostCtxMenu)},
                {kSvcCtxMenu, CTX_N(kSvcCtxMenu), 1}, {kBeCtxMenu, CTX_N(kBeCtxMenu), 2},
                {kSfCtxMenu, CTX_N(kSfCtxMenu), 3}, {kUpdCtxMenu, CTX_N(kUpdCtxMenu), 4},
                {kSeqCtxMenu, CTX_N(kSeqCtxMenu), 5}};
    for (const auto& cg : ctxs) {
        for (int i = 0; i < cg.n; ++i) {
            if (cg.items[i].cmd == 0 || !cg.items[i].bridge[0]) continue;
            RECT z = {0, 0, 0, 0};
            std::string nm = to_utf8(cg.items[i].text);
            clicks.emplace_back(new MenuClick{hwnd, cg.items[i].cmd, cg.kind});
            ui_bridge_add_virtual_ex(cg.items[i].bridge, "menu", nm.c_str(), z, TRUE, nm.c_str(),
                                     on_menu_virtual_click, nullptr, clicks.back().get());
        }
    }
    g_mroot = menu;
    for (int i = 0; i < 4; ++i) g_msubs[i] = GetSubMenu(menu, i);
    SetMenu(hwnd, nullptr);   // 原生菜单栏不带主题，改用自绘菜单条；HMENU 仍用于 TrackPopupMenu
    if (g_mstrip) InvalidateRect(g_mstrip, nullptr, TRUE);
}

// S43：对话框统一配色（每个对话框过程开头调用；返回 true 表示已消费）
bool dlg_theme_msg(HWND h, UINT m, WPARAM wp, LPARAM, LRESULT* out) {
    if (m == WM_ERASEBKGND) {
        RECT rc;
        GetClientRect(h, &rc);
        FillRect((HDC)wp, &rc, sb3::theme::brush_panel());
        *out = 1;
        return true;
    }
    if (m == WM_CTLCOLORSTATIC || m == WM_CTLCOLOREDIT || m == WM_CTLCOLORLISTBOX ||
        m == WM_CTLCOLORBTN) {
        *out = (LRESULT)sb3::theme::ctlcolor(h, m, (HDC)wp);
        return true;
    }
    return false;
}

// S43：主题切换（菜单 / 启动装载共用）
void theme_sync_menu(HWND hwnd) {
    HMENU menu = g_mroot ? g_mroot : GetMenu(hwnd);
    if (!menu) return;
    HMENU view = GetSubMenu(menu, 1);
    if (!view) return;
    HMENU thm = GetSubMenu(view, GetMenuItemCount(view) - 1);   // 主题子菜单挂在视图菜单最后
    if (!thm) return;
    for (int i = 0; i < sb3::theme::count(); ++i)
        CheckMenuItem(thm, kCmdThemeBase + (UINT)i,
                      MF_BYCOMMAND | (i == sb3::theme::index() ? MF_CHECKED : MF_UNCHECKED));
}

void theme_apply_idx(HWND hwnd, int idx) {
    if (idx < 0 || idx >= sb3::theme::count()) return;
    sb3::theme::set_index(idx);
    sb3::theme::refresh(hwnd);
    sb3::theme::attach(hwnd);
    theme_sync_menu(hwnd);
    std::wstring ini = prefs_path();
    if (!ini.empty()) {
        WritePrivateProfileStringW(L"ui", L"theme", std::to_wstring(idx).c_str(), ini.c_str());
        WritePrivateProfileStringW(L"ui", L"theme_table", std::to_wstring(sb3::theme::count()).c_str(), ini.c_str());
    }
    g.note = L"主题：" + std::wstring(sb3::theme::name_at(idx));
    update_status();
    rebuild_state_json();
    s40_trace("theme switched");
}

// ======================= S20：串口开关面（行尾 / DTR / RTS / Break / 时间戳 / 磁盘日志 / 开-关 / 重连） =======================
// 全部落在既有后端路由上：/status 读真值，/serial/open|close|break|configure|lines、
// /log/disk、/reconnect 下发。src/ 零 diff。
const UINT kMsgSerDone = WM_APP + 0x060B;

struct SerJob {
    HWND hwnd = nullptr;
    int idx = 0;
    int mode = 0;   // 0 读状态 / 1 开 / 2 关 / 3 Break / 4 DTR-RTS / 5 行尾+时间戳 / 6 磁盘日志 / 7 重连
    std::wstring name;
    std::wstring type;
    int flag_a = 0;         // 4：dtr；5：timestamp；6：enabled
    int flag_b = 0;         // 4：rts
    std::wstring ending;    // 5：lf/cr/crlf
    int ok = 0;
    int code = 0;
    char err[200] = {0};
    std::string body;
};

std::wstring ser_query_name(const char* key, const std::string& name) {
    return std::wstring(L"/status?") + to_wide(key) + L"=" + to_wide(name);
}

void ser_le_remember(const std::wstring& name, const std::wstring& le) {
    if (name.empty() || le.empty()) return;
    g_chan_line_ending[name] = le;
    if (name == term_focus_chan()) g.ser_le = le;
}

void chan_line_ending_put(const std::wstring& name, const std::wstring& le) {
    ser_le_remember(name, le);
}

std::wstring chan_line_ending_of(const std::wstring& name) {
    auto it = g_chan_line_ending.find(name);
    if (it != g_chan_line_ending.end() && !it->second.empty()) return it->second;
    // 未缓存时绝不能借用全局 g.ser_le（可能是上一通道的 CRLF）
    return L"lf";
}

void ser_le_apply_for_chan(const std::wstring& name) {
    if (name.empty()) return;
    auto it = g_chan_line_ending.find(name);
    if (it != g_chan_line_ending.end() && !it->second.empty()) {
        if (g.ser_le != it->second) {
            g.ser_le = it->second;
            ser_strip_sync(true);
            rebuild_state_json();
        }
        return;
    }
    // 尚未缓存：读一次 /status（完成后写入缓存；不覆盖其它通道的 Enter 行尾）
    if (g_main && g.host_probe == 2) ser_status_fetch(g_main);
}

void ser_apply_status(const std::string& json, const std::wstring& name = L"") {
    cJSON* o = cJSON_Parse(json.c_str());
    if (!cJSON_IsObject(o)) {
        cJSON_Delete(o);
        return;
    }
    auto bv = [&](const char* k, int def) -> int {
        cJSON* v = cJSON_GetObjectItemCaseSensitive(o, k);
        if (cJSON_IsBool(v)) return cJSON_IsTrue(v) ? 1 : 0;
        if (cJSON_IsNumber(v)) return v->valueint != 0 ? 1 : 0;
        return def;
    };
    cJSON* le = cJSON_GetObjectItemCaseSensitive(o, "line_ending");
    if (cJSON_IsString(le) && le->valuestring) {
        std::wstring wle = from_utf8(le->valuestring);
        if (!name.empty()) g_chan_line_ending[name] = wle;
        // 全局 g.ser_le 只跟当前焦点通道，避免分屏下后完成的 /status 污染 Enter
        if (name.empty() || name == term_focus_chan()) g.ser_le = wle;
    }
    // 非焦点通道的状态回包：只记行尾，不改开关面真值（否则串屏）
    if (!name.empty() && name != term_focus_chan()) {
        cJSON_Delete(o);
        return;
    }
    cJSON* dp = cJSON_GetObjectItemCaseSensitive(o, "log_disk_path");
    g.ser_disk_path = (cJSON_IsString(dp) && dp->valuestring) ? from_utf8(dp->valuestring) : L"";
    g.ser_dtr = bv("dtr", g.ser_dtr);
    g.ser_rts = bv("rts", g.ser_rts);
    g.ser_ts = bv("timestamp", g.ser_ts);
    g.ser_disk = bv("log_disk_active", 0);
    // 串口的「开/关」看 serial_connected（running 只表示桥还活着）；SSH 没有串口字段，用 running
    {
        cJSON* ct = cJSON_GetObjectItemCaseSensitive(o, "channel_type");
        bool is_ssh = cJSON_IsString(ct) && ct->valuestring && strcmp(ct->valuestring, "ssh") == 0;
        g.ser_open = is_ssh ? bv("running", g.ser_open) : bv("serial_connected", g.ser_open);
    }
    g.ser_conn = bv("serial_connected", g.ser_conn);
    g.ser_status_reads++;
    cJSON_Delete(o);
}

DWORD WINAPI ser_thread(LPVOID param) {
    SerJob* j = static_cast<SerJob*>(param);
    if (!j) return 0;
    const HostTarget& t = kHosts[j->idx];
    const std::string name_u8 = to_utf8(j->name);
    const std::string type_u8 = to_utf8(j->type);
    auto failmsg = [&](const char* s) {
        if (j->err[0] == 0) std::snprintf(j->err, sizeof(j->err), "%s", s ? s : "failed");
    };
    if (j->mode == 0) {
        std::wstring path = ser_query_name(type_u8 == "ssh" ? "link" : "board", name_u8);
        int ms = 0;
        if (!http_get_path(t, path.c_str(), &j->body, &ms)) failmsg("GET /status 失败（后端不可达）");
        else j->ok = (j->body.find("\"board_name\"") != std::string::npos ||
                      j->body.find("\"channel_type\"") != std::string::npos);
        if (!j->ok) failmsg("通道未找到（/status 回包不含通道字段）");
        if (j->hwnd) PostMessageW(j->hwnd, kMsgSerDone, 0, (LPARAM)j);
        return 0;
    }
    std::string path;
    std::string body;
    const char* what = "";
    switch (j->mode) {
        case 1: path = "/serial/open"; body = "{\"board\":\"" + name_u8 + "\"}"; what = "打开串口"; break;
        case 2: path = "/serial/close"; body = "{\"board\":\"" + name_u8 + "\"}"; what = "关闭串口"; break;
        case 3: path = "/serial/break"; body = "{\"board\":\"" + name_u8 + "\"}"; what = "发 Break"; break;
        case 4:
            path = "/serial/lines";
            body = std::string("{\"board\":\"") + name_u8 + "\",\"dtr\":" +
                   (j->flag_a ? "true" : "false") + ",\"rts\":" + (j->flag_b ? "true" : "false") + "}";
            what = "设置 DTR/RTS";
            break;
        case 5: {
            path = "/serial/configure";
            const char* le = "lf";
            if (j->ending == L"cr") le = "cr";
            else if (j->ending == L"crlf") le = "crlf";
            body = std::string("{\"board\":\"") + name_u8 + "\",\"line_ending\":\"" + le +
                   "\",\"timestamp\":" + (j->flag_a ? "true" : "false") + ",\"persist\":true}";
            what = "行尾 / 时间戳";
            break;
        }
        case 6:
            path = "/log/disk";
            body = std::string("{\"") + (type_u8 == "ssh" ? "link" : "board") + "\":\"" + name_u8 +
                   "\",\"enabled\":" + (j->flag_a ? "true" : "false") + "}";
            what = "磁盘日志";
            break;
        case 7:
            path = "/reconnect";
            body = "{\"" + std::string(type_u8 == "ssh" ? "link" : "board") + "\":\"" + name_u8 + "\"}";
            what = "重连通道";
            break;
        default: failmsg("未知操作"); break;
    }
    if (j->mode >= 1 && j->mode <= 7) {
        std::string resp;
        std::wstring wpath = to_wide(path);
        j->code = http_post_json(t, wpath.c_str(), body, &resp);
        j->ok = (j->code == 200);
        if (j->ok) {
            // http_post_json 只读第一段 512 字节，状态 JSON 有 700+ 字节会被截断；
            // 所以不解析它的回包，改读一次 /status 拿完整真值。
            std::wstring spath = ser_query_name(type_u8 == "ssh" ? "link" : "board", name_u8);
            int ms = 0;
            std::string status_body;
            if (http_get_path(t, spath.c_str(), &status_body, &ms)) j->body = status_body;
        } else {
            char buf[160];
            std::snprintf(buf, sizeof(buf), "POST %s 失败（HTTP %d）", path.c_str(), j->code);
            failmsg(resp.empty() ? buf : resp.c_str());
            ui_bridge_log("S20 %s path=%s code=%d", what, path.c_str(), j->code);
        }
    }
    if (j->hwnd) PostMessageW(j->hwnd, kMsgSerDone, 0, (LPARAM)j);
    return 0;
}

void ser_start_as(HWND hwnd, int mode, const std::wstring& chan, const std::wstring& typ,
                  int a, int b, const std::wstring& ending) {
    if (chan.empty()) {
        g.note = L"串口控制：先选中一个通道";
        update_status();
        return;
    }
    if (typ != L"串口" && typ != L"SSH" && typ != L"serial" && typ != L"ssh") {
        g.note = L"串口控制：当前通道类型未知";
        update_status();
        return;
    }
    SerJob* j = new SerJob();
    j->hwnd = hwnd;
    j->idx = g.host_sel;
    j->mode = mode;
    j->name = chan;
    j->type = chan_is_ssh(typ) ? L"ssh" : L"serial";
    j->flag_a = a;
    j->flag_b = b;
    j->ending = ending;
    HANDLE th = CreateThread(nullptr, 0, ser_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else delete j;
}

void ser_start(HWND hwnd, int mode, int a, int b, const std::wstring& ending) {
    ser_start_as(hwnd, mode, term_focus_chan(), term_focus_type(), a, b, ending);
}

void ser_status_fetch(HWND hwnd) { ser_start(hwnd, 0, 0, 0, L""); }

int term_client_w() {
    RECT r{};
    if (g_term && GetClientRect(g_term, &r)) return (int)r.right;
    return 0;
}

// ======================= S64/S91：编码按通道；字号全局 =======================
// 编码：每个通道一份，存 [ch.<名>] enc。
// 字号：全局一份，存 [term] pt（Ctrl+滚轮/菜单）。切窗格只换编码，不回弹字号。
std::wstring chan_pref_sec(const std::wstring& name) { return L"ch." + name; }

int chan_pref_int(const std::wstring& name, const wchar_t* key, int def) {
    if (name.empty()) return def;
    std::wstring ini = prefs_path();
    if (ini.empty()) return def;
    return (int)GetPrivateProfileIntW(chan_pref_sec(name).c_str(), key, def, ini.c_str());
}

void chan_pref_put(const std::wstring& name, const wchar_t* key, int v) {
    if (name.empty()) return;
    std::wstring ini = prefs_path();
    if (ini.empty()) return;
    wchar_t b[16];
    std::swprintf(b, 16, L"%d", v);
    WritePrivateProfileStringW(chan_pref_sec(name).c_str(), key, b, ini.c_str());
}

// 切通道 / 切窗格焦点：只切换该通道编码。字号保持全局，避免分屏一换窗格就回默认 pt。
void chan_pref_apply(const std::wstring& name) {
    if (name.empty()) return;
    ser_le_apply_for_chan(name);   // Enter 行尾跟焦点通道，不能沿用上一屏的 CRLF
    int e = chan_pref_int(name, L"enc", -1);
    if (e < 0 || e > 2) e = 0;   // 这个通道没记过 → UTF-8（不拿别的通道的编码串过来）
    if (e == g_term_enc) {
        // 编码未变：不要 CB_SETCURSEL，否则滚轮/切屏会把 UTF-8 下拉刷闪一下
        return;
    }
    g_term_enc = e;
    if (g_enc) SendMessageW(g_enc, CB_SETCURSEL, (WPARAM)e, 0);
    term_invalidate();   // 解码是全局的，编码变了各格都要重画
    rebuild_state_json();
}

// S26：切换解码编码（0=UTF-8 1=GBK 2=自动）。历史行不重解，只影响后续输出。
void apply_term_enc(int e) {
    if (e < 0 || e > 2) e = 0;
    if (e == g_term_enc) return;
    g_term_enc = e;
    const wchar_t* nm = (e == 0) ? L"UTF-8" : (e == 1) ? L"GBK" : L"自动";
    g.note = std::wstring(L"已切换解码：") + nm + L"（只影响后续输出）";
    std::wstring ini = prefs_path();
    if (!ini.empty()) {
        wchar_t v[8];
        std::swprintf(v, 8, L"%d", e);
        WritePrivateProfileStringW(L"term", L"encoding", v, ini.c_str());
    }
    // S64：记到焦点通道名下（分屏不能写到主会话 g.cur_chan）
    chan_pref_put(term_focus_chan(), L"enc", e);
    term_invalidate();
    update_status();
    rebuild_state_json();
    ui_bridge_log("S26 enc=%d", e);
}

bool ser_strip_show(int term_w) {
    (void)term_w;
    // S63c：会话头只留一行。原来串口通道会在第二行铺「行尾 / 开-关 / DTR / RTS / Break」，
    //       和状态栏、顶栏都重复；这些已经全部搬进「通道列表右键菜单」（见 kChanCtx*Menu）。
    //       头部收回一行后，正文直接多出 24px（约两行）。
    (void)g.cur_chan;
    return false;
}

int term_head_h(int term_w) {
    // S56：SSH 通道只留一行会话头（28），串口把开关面放第二行时才用 52
    int base = MulDiv(28, g.dpi, 96);
    if (chan_is_serial(g.cur_type) && ser_strip_show(term_w)) return MulDiv(52, g.dpi, 96);
    return base;
}

