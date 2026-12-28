/*
 * global_cfg.inc — S67c：桌面原生「全局配置」窗口
 *
 * 对照 webui_static/config.html 的「配置」页：
 *   - 基础项：别名 / 工作目录 / 日志目录 / HTTP 端口 / 入站 SSH / 自动发现 /
 *     自动跟随 / 板网段 / 板侧 IP / Agent 侧 IP
 *   - default：默认用户名 / 密码 / 日志缓冲 / 写磁盘日志
 *   - 详细：8 分区可编辑表单（仅写回当前分区键；底稿用 g_gc_raw_actual）
 *   - 高级：整份 JSON 原文，保存前 parse 校验，未知字段原样保留
 *
 * 保存统一走 GET/POST /config/full（后端置 reload_requested），不做字段级改写。
 * 该文件在 main_window.cpp 的匿名 namespace 内 include，复用现有 HTTP/cJSON/主题 helper。
 */

#include "config_schema.h"

const wchar_t kGCfgDlgClass[] = L"SB3_GlobalCfgDlg";
const UINT kMsgGCfgDone = WM_APP + 0x060F;

struct GlobalFields {
    std::wstring alias, work_dir, log_dir, http_port;
    std::wstring username, password, buffer_size;
    std::wstring inb_port;
    std::wstring board_cidr, board_ip, agent_ip;
    std::wstring creds_text;   // 每行一条：用户名:密码
    int log_enabled = 1;
    int inb_enable = 1;
    int auto_disc = 1;
    int auto_follow = 0;
};

struct GlobalCfgJob {
    HWND hwnd = nullptr;
    int idx = 0;
    int mode = 0;   // 0 读取 / 1 保存基础表单 / 2 保存 JSON 原文 / 3 保存详细分区
    int ok = 0;
    int code = 0;
    std::string raw;
    GlobalFields f;
    std::wstring resolved_work, resolved_log, config_path;
    std::wstring detail_sec_name;  // mode 3 成功提示用
    std::wstring keep_hint;        // mode 0 成功时优先显示（避免覆盖 mode3 成功提示）
    char err[300] = {0};
};

enum GCRow {
    kGCAlias = 0, kGCHttp, kGCWork, kGCLog, kGCUser, kGCPass, kGCBuffer,
    kGCLogEn, kGCInbPort, kGCInbEn, kGCCidr, kGCAutoDisc, kGCBoardIP,
    kGCAutoFollow, kGCAgentIP, kGCRowCount
};

const UINT kGCId[kGCRowCount] = {
    IDC_GC_ALIAS, IDC_GC_HTTP, IDC_GC_WORK, IDC_GC_LOG, IDC_GC_USER,
    IDC_GC_PASS, IDC_GC_BUFFER, IDC_GC_LOG_EN, IDC_GC_INB_PORT, IDC_GC_INB_EN,
    IDC_GC_CIDR, IDC_GC_AUTO_DISC, IDC_GC_BOARD_IP, IDC_GC_AUTO_FOLLOW,
    IDC_GC_AGENT_IP};

const char* kGCBridge[kGCRowCount] = {
    "edit.cfg.alias", "edit.cfg.http_port", "edit.cfg.work_dir", "edit.cfg.log_dir",
    "edit.cfg.username", "edit.cfg.password", "edit.cfg.buffer_size",
    "check.cfg.log_enabled", "edit.cfg.inb_port", "check.cfg.inb_enable",
    "edit.cfg.board_cidr", "check.cfg.auto_discover", "edit.cfg.board_ip",
    "check.cfg.auto_follow", "edit.cfg.agent_ip"};

const wchar_t* kGCLabel[kGCRowCount] = {
    L"主机别名", L"HTTP 端口", L"工作目录", L"日志目录", L"默认用户名",
    L"默认密码", L"日志缓冲（字节）", L"日志", L"入站 SSH 端口", L"入站 SSH",
    L"板网段（/24）", L"串口", L"板侧 IP", L"跟随", L"Agent 侧 IP"};

HWND g_gc_dlg = nullptr;
HWND g_gc_lbl[kGCRowCount] = {};
HWND g_gc_ctl[kGCRowCount] = {};
HWND g_gc_raw = nullptr;
HWND g_gc_raw_lbl = nullptr;
HWND g_gc_reveal = nullptr;
bool g_gc_raw_revealed = false;
std::string g_gc_raw_actual;
HWND g_gc_cred = nullptr;
HWND g_gc_cred_lbl = nullptr;
HWND g_gc_hint = nullptr;
HWND g_gc_resolved = nullptr;
HWND g_gc_save = nullptr;
HWND g_gc_save_raw = nullptr;
HWND g_gc_refresh = nullptr;
HWND g_gc_close = nullptr;
HWND g_gc_tab = nullptr;       // S76：基础 / 详细 / 原始 JSON
HWND g_gc_detail_lbl = nullptr;
HWND g_gc_detail = nullptr;    // 旧只读大文本；不再创建/显示
HWND g_gc_d_basic = nullptr;
HWND g_gc_d_raw = nullptr;
HWND g_gc_d_files = nullptr;
HWND g_gc_d_net = nullptr;
HWND g_gc_d_ctl = nullptr;
HWND g_gc_d_sections = nullptr;
HWND g_gc_d_save = nullptr;
int g_gc_tabsel = 0;
int g_gc_detail_chars = 0;   // 详细表单已加载字段总字符数（/state 自证）
int g_gc_d_sec = 0;          // 当前详细分区 0..12
int g_gc_d_scroll = 0;       // 详细表单垂直滚动偏移（像素）
int g_gc_d_scroll_max = 0;
int g_gc_d_page_y = 0;       // 详细表单可视区上沿（客户区）
int g_gc_d_body_bottom = 0;  // 详细表单可视区下沿（底栏按钮之上）
const UINT kMsgGcEnsureVisible = WM_APP + 0x0610;
bool g_gc_loaded = false;
std::string g_gc_d_work;     // 详细配置工作底稿（未保存前仅在内存中修改，保留未知键）
std::string g_gc_sel_relay, g_gc_sel_board, g_gc_sel_ssh;

/* 详细配置分区：完全覆盖 config_schema.h 中的全部已知 JSON 段。 */
enum {
    kGCDSDefault = 0,
    kGCDSInbound,
    kGCDSTftp,
    kGCDSNfs,
    kGCDSNet,
    kGCDSTcpFwd,
    kGCDSTunnel,
    kGCDSRelay,
    kGCDSBoard,
    kGCDSSsh,
    kGCDSDefaultTpl,
    kGCDSServices,
    kGCDSCompat,
    kGCDSCount
};

const wchar_t* kGCDSecName[kGCDSCount] = {
    L"本机与默认", L"入站 SSH", L"TFTP 共享", L"NFS 共享",
    L"网络（板侧 / Agent 侧）", L"板网 TCP 转发", L"Tunnel 穿透",
    L"继电器", L"串口板卡", L"SSH 通道", L"默认通道模板",
    L"Web / Agent / Share / 发现", L"兼容字段（旧版 JSON）"};

enum GCDKind {
    kGCDKEdit = 0,
    kGCDKPass,
    kGCDKCombo,
    kGCDKComboEdit,
    kGCDKMulti,
    kGCDKJson,
    kGCDKCheck,
    kGCDKHint,
    kGCDKItemCombo,
    kGCDKItemNew,
    kGCDKItemAdd,
    kGCDKItemDel
};

struct GCDFieldDef {
    int sec = 0;
    int grp = -1;
    GCDKind kind = kGCDKEdit;
    std::string bridge;
    std::wstring label;
    std::string key;
    int type = CFG_T_STR;
    unsigned flags = CFG_F_NONE;
    std::string defval;
    std::string options;
    std::string hint;
    double minval = 0;
    double maxval = 0;
};
std::vector<GCDFieldDef> g_gc_defs;

struct GCSchemaGroupRow {
    int id;
    const char* section;
    int gkind;
    const char* prefix;
    const char* label;
};

static const GCSchemaGroupRow kGCGroupRows[] = {
#define GC_GROUP_ROW(id, section, gkind, prefix, label) {id, section, gkind, prefix, label},
    CFG_SCHEMA_GROUPS(GC_GROUP_ROW)
#undef GC_GROUP_ROW
};

struct GCSchemaFieldRow {
    int grp;
    const char* key;
    int type;
    int ui;
    unsigned flags;
    const char* defval;
    double minval;
    double maxval;
    const char* options;
    const char* label;
    const char* hint;
};

static const GCSchemaFieldRow kGCFieldRows[] = {
#define GC_FIELD_ROW(grp, key, type, ui, flags, def, mn, mx, opts, label, hint) \
    {grp, key, type, ui, flags, def, mn, mx, opts, label, hint},
    CFG_SCHEMA_FIELDS(GC_FIELD_ROW)
#undef GC_FIELD_ROW
};

const GCSchemaGroupRow* gc_group_row(int grp) {
    for (const auto& g : kGCGroupRows)
        if (g.id == grp) return &g;
    return nullptr;
}

int gc_page_for_group(int grp) {
    switch (grp) {
        case CFG_G_EADK:
        case CFG_G_DEFAULT_BASE: return kGCDSDefault;
        case CFG_G_INBOUND: return kGCDSInbound;
        case CFG_G_TFTP: return kGCDSTftp;
        case CFG_G_NFS: return kGCDSNfs;
        case CFG_G_BOARD_NET:
        case CFG_G_AGENT_NET: return kGCDSNet;
        case CFG_G_TCP_FORWARD: return kGCDSTcpFwd;
        case CFG_G_TUNNEL: return kGCDSTunnel;
        case CFG_G_RELAY_ITEM: return kGCDSRelay;
        case CFG_G_BOARD_ITEM: return kGCDSBoard;
        case CFG_G_SSH_ITEM: return kGCDSSsh;
        case CFG_G_DEFAULT_TPL: return kGCDSDefaultTpl;
        case CFG_G_WEB:
        case CFG_G_AGENT:
        case CFG_G_SHARE:
        case CFG_G_DISCOVERY: return kGCDSServices;
        case CFG_G_POWERSHELL:
        case CFG_G_TELNET:
        case CFG_G_RELAY_DEVICES: return kGCDSCompat;
        default: return kGCDSDefault;
    }
}

GCDKind gc_kind_from_ui(int ui) {
    switch (ui) {
        case CFG_UI_PASS: return kGCDKPass;
        case CFG_UI_COMBO: return kGCDKCombo;
        case CFG_UI_COMBO_EDIT: return kGCDKComboEdit;
        case CFG_UI_CHECK: return kGCDKCheck;
        case CFG_UI_MULTI: return kGCDKMulti;
        case CFG_UI_JSON: return kGCDKJson;
        default: return kGCDKEdit;
    }
}

std::string gc_make_bridge_id(const GCSchemaGroupRow& g, const GCSchemaFieldRow& f, GCDKind kind) {
    /* 兼容旧基线 id：这几个历史字段即使改成了下拉/多行也保留原稳定 id。 */
    if (strcmp(g.prefix, "default") == 0 && strcmp(f.key, "buffer_size") == 0)
        return "edit.cfg.d.default.buffer_size";
    if (strcmp(g.prefix, "default") == 0 && strcmp(f.key, "login_credentials") == 0)
        return "edit.cfg.d.default.credentials";
    const char* pre = "edit.";
    if (kind == kGCDKCheck) pre = "check.";
    else if (kind == kGCDKCombo || kind == kGCDKComboEdit) pre = "combo.";
    if (f.key && f.key[0] == '$')
        return std::string(pre) + "cfg.d." + g.prefix + ".json";
    return std::string(pre) + "cfg.d." + g.prefix + "." + f.key;
}

void gc_build_defs() {
    g_gc_defs.clear();
    for (int sec = 0; sec < kGCDSCount; ++sec) {
        if (sec == kGCDSRelay || sec == kGCDSBoard || sec == kGCDSSsh) {
            const char* key = sec == kGCDSRelay ? "relay" : (sec == kGCDSBoard ? "board" : "ssh");
            const char* cn = sec == kGCDSRelay ? "继电器" : (sec == kGCDSBoard ? "串口板卡" : "SSH 通道");
            int grp = sec == kGCDSRelay ? CFG_G_RELAY_ITEM
                                        : (sec == kGCDSBoard ? CFG_G_BOARD_ITEM : CFG_G_SSH_ITEM);
            GCDFieldDef a;
            a.sec = sec; a.grp = grp; a.kind = kGCDKItemCombo;
            a.bridge = std::string("combo.cfg.d.") + key + ".item";
            a.label = from_utf8("选择") + from_utf8(cn);
            a.hint = "选择要编辑的动态条目";
            g_gc_defs.push_back(a);
            a.kind = kGCDKItemNew;
            a.bridge = std::string("edit.cfg.d.") + key + ".new_name";
            a.label = L"新建名称";
            a.hint = "填写新名称后点「新增」";
            g_gc_defs.push_back(a);
            a.kind = kGCDKItemAdd;
            a.bridge = std::string("btn.cfg.d.") + key + ".add";
            a.label = L"新增";
            a.hint = "";
            g_gc_defs.push_back(a);
            a.kind = kGCDKItemDel;
            a.bridge = std::string("btn.cfg.d.") + key + ".del";
            a.label = L"删除当前";
            g_gc_defs.push_back(a);
        }
        for (const auto& f : kGCFieldRows) {
            if (gc_page_for_group(f.grp) != sec) continue;
            const GCSchemaGroupRow* g = gc_group_row(f.grp);
            if (!g) continue;
            GCDFieldDef d;
            d.sec = sec;
            d.grp = f.grp;
            d.kind = gc_kind_from_ui(f.ui);
            d.bridge = gc_make_bridge_id(*g, f, d.kind);
            d.label = from_utf8(f.label ? f.label : f.key);
            d.key = f.key ? f.key : "";
            d.type = f.type;
            d.flags = f.flags;
            d.defval = f.defval ? f.defval : "";
            d.options = f.options ? f.options : "";
            d.hint = f.hint ? f.hint : "";
            d.minval = f.minval;
            d.maxval = f.maxval;
            g_gc_defs.push_back(d);
        }
    }
}

struct GCDFieldHwnd {
    HWND lbl = nullptr;
    HWND ctl = nullptr;
};
std::vector<GCDFieldHwnd> g_gc_d_fld;

bool cj_bool(cJSON* o, const char* k, bool def) {
    cJSON* v = o ? cJSON_GetObjectItemCaseSensitive(o, k) : nullptr;
    if (cJSON_IsBool(v)) return cJSON_IsTrue(v) != 0;
    if (cJSON_IsNumber(v)) return v->valueint != 0;
    return def;
}

std::wstring gc_edit_text(HWND h) {
    if (!h) return std::wstring();
    int n = GetWindowTextLengthW(h);
    if (n <= 0) return std::wstring();
    std::vector<wchar_t> b((size_t)n + 1, 0);
    GetWindowTextW(h, b.data(), n + 1);
    return std::wstring(b.data(), (size_t)n);
}

bool gc_checked(HWND h) {
    return h && SendMessageW(h, BM_GETCHECK, 0, 0) == BST_CHECKED;
}

std::wstring gc_ip_cidr24(const std::wstring& ip) {
    int a = 0, b = 0, c = 0, d = 0;
    if (swscanf_s(ip.c_str(), L"%d.%d.%d.%d", &a, &b, &c, &d) != 4) return std::wstring();
    if (a < 0 || a > 255 || b < 0 || b > 255 || c < 0 || c > 255 || d < 0 || d > 255)
        return std::wstring();
    return std::to_wstring(a) + L"." + std::to_wstring(b) + L"." + std::to_wstring(c) + L".0/24";
}

void gc_hint(const std::wstring& s) {
    if (g_gc_hint) SetWindowTextW(g_gc_hint, s.c_str());
}

void gc_set_busy(bool busy) {
    if (g_gc_save) EnableWindow(g_gc_save, busy ? FALSE : TRUE);
    if (g_gc_save_raw)
        EnableWindow(g_gc_save_raw, (busy || !g_gc_raw_revealed) ? FALSE : TRUE);
    if (g_gc_d_save) EnableWindow(g_gc_d_save, busy ? FALSE : TRUE);
    if (g_gc_refresh) EnableWindow(g_gc_refresh, busy ? FALSE : TRUE);
    if (g_gc_raw) EnableWindow(g_gc_raw, busy ? FALSE : TRUE);
    if (g_gc_cred) EnableWindow(g_gc_cred, busy ? FALSE : TRUE);
}

std::wstring gc_creds_to_text(cJSON* def) {
    std::wstring out;
    cJSON* arr = def ? cJSON_GetObjectItemCaseSensitive(def, "login_credentials") : nullptr;
    if (!cJSON_IsArray(arr)) return out;
    int n = 0;
    cJSON* it = nullptr;
    cJSON_ArrayForEach(it, arr) {
        if (!cJSON_IsObject(it)) continue;
        cJSON* u = cJSON_GetObjectItemCaseSensitive(it, "username");
        if (!cJSON_IsString(u)) u = cJSON_GetObjectItemCaseSensitive(it, "user");
        cJSON* p = cJSON_GetObjectItemCaseSensitive(it, "password");
        if (!cJSON_IsString(p)) p = cJSON_GetObjectItemCaseSensitive(it, "pass");
        std::wstring user = cJSON_IsString(u) ? from_utf8(u->valuestring) : std::wstring();
        std::wstring pass = cJSON_IsString(p) ? from_utf8(p->valuestring) : std::wstring();
        user = svc_trim(user);
        if (user.empty()) continue;
        if (n++) out += L"\r\n";
        out += user + L":" + pass;
    }
    return out;
}

void gc_store_creds(cJSON* def, const std::wstring& text) {
    if (!def) return;
    cJSON_DeleteItemFromObjectCaseSensitive(def, "login_credentials");
    cJSON* arr = cJSON_CreateArray();
    size_t pos = 0;
    while (pos <= text.size()) {
        size_t e = text.find_first_of(L"\r\n", pos);
        std::wstring line = text.substr(pos, e == std::wstring::npos ? std::wstring::npos : e - pos);
        line = svc_trim(line);
        if (!line.empty()) {
            size_t colon = line.find(L':');
            std::wstring user = colon == std::wstring::npos ? line : line.substr(0, colon);
            std::wstring pass = colon == std::wstring::npos ? std::wstring() : line.substr(colon + 1);
            user = svc_trim(user);
            if (!user.empty()) {
                cJSON* o = cJSON_CreateObject();
                cJSON_AddStringToObject(o, "username", to_utf8(user).c_str());
                cJSON_AddStringToObject(o, "password", to_utf8(pass).c_str());
                cJSON_AddItemToArray(arr, o);
            }
        }
        if (e == std::wstring::npos) break;
        pos = e + 1;
    }
    cJSON_AddItemToObject(def, "login_credentials", arr);
}

std::wstring gc_json_text(cJSON* o, const char* key, const wchar_t* def = L"") {
    cJSON* v = o ? cJSON_GetObjectItemCaseSensitive(o, key) : nullptr;
    if (cJSON_IsString(v) && v->valuestring) return from_utf8(v->valuestring);
    return def;
}
bool gc_json_bool(cJSON* o, const char* key, bool def = false) {
    cJSON* v = o ? cJSON_GetObjectItemCaseSensitive(o, key) : nullptr;
    if (cJSON_IsBool(v)) return cJSON_IsTrue(v) != 0;
    if (cJSON_IsNumber(v)) return v->valueint != 0;
    return def;
}
std::wstring gc_json_num(cJSON* o, const char* key, int def = 0) {
    cJSON* v = o ? cJSON_GetObjectItemCaseSensitive(o, key) : nullptr;
    return std::to_wstring(cJSON_IsNumber(v) ? v->valueint : def);
}
std::wstring gc_yesno(bool v) { return v ? L"是" : L"否"; }

static bool gc_valid_ipv4(const std::wstring& s);
static bool gc_valid_cidr24(const std::wstring& s);
std::string gc_crlf_text(const std::string& s);

int gc_def_index(const char* bridge) {
    if (!bridge) return -1;
    for (size_t i = 0; i < g_gc_defs.size(); ++i)
        if (g_gc_defs[i].bridge == bridge) return (int)i;
    return -1;
}

[[maybe_unused]] HWND gc_d_find(const char* bridge) {
    int i = gc_def_index(bridge);
    if (i < 0 || (size_t)i >= g_gc_d_fld.size()) return nullptr;
    return g_gc_d_fld[(size_t)i].ctl;
}

std::string& gc_sel_ref(int grp) {
    if (grp == CFG_G_RELAY_ITEM) return g_gc_sel_relay;
    if (grp == CFG_G_BOARD_ITEM) return g_gc_sel_board;
    if (grp == CFG_G_SSH_ITEM) return g_gc_sel_ssh;
    return g_gc_sel_relay;
}

[[maybe_unused]] bool gc_is_dynamic_group(int grp) {
    return grp == CFG_G_RELAY_ITEM || grp == CFG_G_BOARD_ITEM || grp == CFG_G_SSH_ITEM;
}

[[maybe_unused]] bool gc_is_root_array_group(int grp) {
    const GCSchemaGroupRow* g = gc_group_row(grp);
    return g && g->gkind == CFG_GK_ROOT_ARRAY;
}

std::wstring gc_num_w(double v) {
    if (std::isfinite(v) && std::fabs(v - std::floor(v + 0.5)) < 1e-9)
        return std::to_wstring((long long)std::llround(v));
    wchar_t buf[64] = {0};
    _snwprintf_s(buf, _countof(buf), _TRUNCATE, L"%.6g", v);
    return buf;
}

bool gc_wstr_bool(const std::wstring& s) {
    std::wstring t = svc_trim(s);
    for (auto& c : t)
        if (c >= L'A' && c <= L'Z') c = (wchar_t)(c - L'A' + L'a');
    return t == L"true" || t == L"1" || t == L"yes" || t == L"on";
}

std::wstring gc_node_to_text(cJSON* v) {
    if (!v) return std::wstring();
    if (cJSON_IsString(v) && v->valuestring) return from_utf8(v->valuestring);
    if (cJSON_IsBool(v)) return cJSON_IsTrue(v) ? L"true" : L"false";
    if (cJSON_IsNumber(v)) return gc_num_w(v->valuedouble);
    if (cJSON_IsObject(v) || cJSON_IsArray(v)) {
        char* p = cJSON_Print(v);
        std::wstring s = p ? from_utf8(gc_crlf_text(p)) : std::wstring();
        if (p) free(p);
        return s;
    }
    return std::wstring();
}

std::wstring gc_creds_array_to_text(cJSON* arr) {
    std::wstring out;
    if (!cJSON_IsArray(arr)) return out;
    int n = 0;
    cJSON* it = nullptr;
    cJSON_ArrayForEach(it, arr) {
        if (!cJSON_IsObject(it)) continue;
        cJSON* u = cJSON_GetObjectItemCaseSensitive(it, "username");
        if (!cJSON_IsString(u)) u = cJSON_GetObjectItemCaseSensitive(it, "user");
        cJSON* p = cJSON_GetObjectItemCaseSensitive(it, "password");
        if (!cJSON_IsString(p)) p = cJSON_GetObjectItemCaseSensitive(it, "pass");
        std::wstring user = cJSON_IsString(u) ? from_utf8(u->valuestring) : std::wstring();
        std::wstring pass = cJSON_IsString(p) ? from_utf8(p->valuestring) : std::wstring();
        user = svc_trim(user);
        if (user.empty()) continue;
        if (n++) out += L"\r\n";
        out += user + L":" + pass;
    }
    return out;
}

cJSON* gc_creds_array_from_text(const std::wstring& text) {
    cJSON* arr = cJSON_CreateArray();
    size_t pos = 0;
    while (pos <= text.size()) {
        size_t e = text.find_first_of(L"\r\n", pos);
        std::wstring line = text.substr(pos, e == std::wstring::npos ? std::wstring::npos : e - pos);
        line = svc_trim(line);
        if (!line.empty()) {
            size_t colon = line.find(L':');
            std::wstring user = colon == std::wstring::npos ? line : line.substr(0, colon);
            std::wstring pass = colon == std::wstring::npos ? std::wstring() : line.substr(colon + 1);
            user = svc_trim(user);
            if (!user.empty()) {
                cJSON* o = cJSON_CreateObject();
                cJSON_AddStringToObject(o, "username", to_utf8(user).c_str());
                cJSON_AddStringToObject(o, "password", to_utf8(pass).c_str());
                cJSON_AddItemToArray(arr, o);
            }
        }
        if (e == std::wstring::npos) break;
        pos = e + 1;
    }
    return arr;
}

[[maybe_unused]] cJSON* gc_ensure_obj(cJSON* parent, const char* key) {
    if (!parent || !key) return nullptr;
    cJSON* o = cJSON_GetObjectItemCaseSensitive(parent, key);
    if (!cJSON_IsObject(o)) {
        cJSON_DeleteItemFromObjectCaseSensitive(parent, key);
        o = cJSON_CreateObject();
        cJSON_AddItemToObject(parent, key, o);
    }
    return o;
}

cJSON* gc_section_node(cJSON* root, int grp, bool create) {
    const GCSchemaGroupRow* g = gc_group_row(grp);
    if (!root || !g) return nullptr;
    cJSON* sec = cJSON_GetObjectItemCaseSensitive(root, g->section);
    if (g->gkind == CFG_GK_ROOT_ARRAY) return sec;
    if (!cJSON_IsObject(sec)) {
        if (!create) return nullptr;
        cJSON_DeleteItemFromObjectCaseSensitive(root, g->section);
        sec = cJSON_CreateObject();
        cJSON_AddItemToObject(root, g->section, sec);
    }
    return sec;
}

cJSON* gc_item_node(cJSON* root, int grp, const std::string& name, bool create) {
    const GCSchemaGroupRow* g = gc_group_row(grp);
    if (!g || g->gkind != CFG_GK_NAMED_MAP || name.empty()) return nullptr;
    cJSON* sec = gc_section_node(root, grp, create);
    if (!cJSON_IsObject(sec)) return nullptr;
    cJSON* it = cJSON_GetObjectItemCaseSensitive(sec, name.c_str());
    if (!cJSON_IsObject(it) && create) {
        cJSON_DeleteItemFromObjectCaseSensitive(sec, name.c_str());
        it = cJSON_CreateObject();
        cJSON_AddItemToObject(sec, name.c_str(), it);
    }
    return cJSON_IsObject(it) ? it : nullptr;
}

void gc_combo_set(HWND h, const std::wstring& val) {
    if (!h) return;
    int count = (int)SendMessageW(h, CB_GETCOUNT, 0, 0);
    int found = -1;
    for (int i = 0; i < count; ++i) {
        wchar_t buf[512] = {0};
        int n = (int)SendMessageW(h, CB_GETLBTEXTLEN, (WPARAM)i, 0);
        if (n < 0 || n >= (int)_countof(buf)) continue;
        SendMessageW(h, CB_GETLBTEXT, (WPARAM)i, (LPARAM)buf);
        if (val == buf) {
            found = i;
            break;
        }
    }
    DWORD style = (DWORD)GetWindowLongW(h, GWL_STYLE);
    bool editable = ((style & 0x0F) == CBS_DROPDOWN);
    if (found < 0 && !val.empty()) {
        LRESULT idx = SendMessageW(h, CB_ADDSTRING, 0, (LPARAM)val.c_str());
        if (idx >= 0) found = (int)idx;
    }
    if (found >= 0) {
        SendMessageW(h, CB_SETCURSEL, (WPARAM)found, 0);
        if (editable) SetWindowTextW(h, val.c_str());
    } else {
        SendMessageW(h, CB_SETCURSEL, (WPARAM)-1, 0);
        if (editable) SetWindowTextW(h, L"");
    }
}

std::wstring gc_combo_get(HWND h) {
    if (!h) return std::wstring();
    DWORD style = (DWORD)GetWindowLongW(h, GWL_STYLE);
    bool editable = ((style & 0x0F) == CBS_DROPDOWN);
    if (editable) {
        std::wstring t = gc_edit_text(h);
        if (!t.empty()) return t;
    }
    int sel = (int)SendMessageW(h, CB_GETCURSEL, 0, 0);
    if (sel >= 0) {
        int n = (int)SendMessageW(h, CB_GETLBTEXTLEN, (WPARAM)sel, 0);
        if (n >= 0) {
            std::vector<wchar_t> b((size_t)n + 1, 0);
            SendMessageW(h, CB_GETLBTEXT, (WPARAM)sel, (LPARAM)b.data());
            std::wstring t(b.data());
            if (!t.empty()) return t;
        }
    }
    return gc_edit_text(h);
}

std::wstring gc_ctl_text(const GCDFieldDef& d, HWND h) {
    if (!h) return std::wstring();
    if (d.kind == kGCDKCheck) return gc_checked(h) ? L"true" : L"false";
    if (d.kind == kGCDKCombo || d.kind == kGCDKComboEdit) return gc_combo_get(h);
    return gc_edit_text(h);
}

void gc_ctl_set(const GCDFieldDef& d, HWND h, const std::wstring& s) {
    if (!h) return;
    if (d.kind == kGCDKCheck) {
        SendMessageW(h, BM_SETCHECK, gc_wstr_bool(s) ? BST_CHECKED : BST_UNCHECKED, 0);
    } else if (d.kind == kGCDKCombo || d.kind == kGCDKComboEdit) {
        gc_combo_set(h, s);
    } else {
        SetWindowTextW(h, s.c_str());
    }
}

void gc_populate_item_combo(const GCDFieldDef& d, cJSON* root) {
    int idx = gc_def_index(d.bridge.c_str());
    if (idx < 0 || (size_t)idx >= g_gc_d_fld.size()) return;
    HWND h = g_gc_d_fld[(size_t)idx].ctl;
    if (!h) return;
    const GCSchemaGroupRow* g = gc_group_row(d.grp);
    std::vector<std::string> names;
    if (root && g) {
        cJSON* sec = cJSON_GetObjectItemCaseSensitive(root, g->section);
        if (cJSON_IsObject(sec)) {
            for (cJSON* c = sec->child; c; c = c->next)
                if (c->string && c->string[0] && cJSON_IsObject(c)) names.push_back(c->string);
        }
    }
    std::string& cur = gc_sel_ref(d.grp);
    bool keep = false;
    for (const auto& n : names)
        if (n == cur) {
            keep = true;
            break;
        }
    if (!keep) cur = names.empty() ? std::string() : names.front();
    SendMessageW(h, CB_RESETCONTENT, 0, 0);
    int sel = -1;
    for (size_t i = 0; i < names.size(); ++i) {
        std::wstring w = from_utf8(names[i]);
        SendMessageW(h, CB_ADDSTRING, 0, (LPARAM)w.c_str());
        if (names[i] == cur) sel = (int)i;
    }
    SendMessageW(h, CB_SETCURSEL, (WPARAM)sel, 0);
}

void gc_load_page_fields(int sec) {
    if (g_gc_defs.empty()) return;
    cJSON* root = g_gc_d_work.empty() ? nullptr : cJSON_Parse(g_gc_d_work.c_str());
    int chars = 0;
    for (size_t i = 0; i < g_gc_defs.size(); ++i) {
        const GCDFieldDef& d = g_gc_defs[i];
        if (d.sec != sec) continue;
        if (i >= g_gc_d_fld.size()) break;
        HWND h = g_gc_d_fld[i].ctl;
        if (d.kind == kGCDKItemCombo) {
            gc_populate_item_combo(d, root);
            continue;
        }
        if (d.kind == kGCDKItemNew) {
            if (h) SetWindowTextW(h, L"");
            continue;
        }
        if (d.kind == kGCDKItemAdd || d.kind == kGCDKItemDel || d.kind == kGCDKHint) continue;
        std::wstring text = from_utf8(d.defval);
        cJSON* node = nullptr;
        const GCSchemaGroupRow* g = gc_group_row(d.grp);
        if (root && g) {
            if (g->gkind == CFG_GK_ROOT_ARRAY) {
                node = cJSON_GetObjectItemCaseSensitive(root, g->section);
            } else if (g->gkind == CFG_GK_NAMED_MAP) {
                cJSON* item = gc_item_node(root, d.grp, gc_sel_ref(d.grp), false);
                node = item ? cJSON_GetObjectItemCaseSensitive(item, d.key.c_str()) : nullptr;
            } else {
                cJSON* obj = gc_section_node(root, d.grp, false);
                node = obj ? cJSON_GetObjectItemCaseSensitive(obj, d.key.c_str()) : nullptr;
            }
        }
        if (d.key == "login_credentials") {
            text = node ? gc_creds_array_to_text(node) : std::wstring();
        } else if (node) {
            text = gc_node_to_text(node);
        }
        gc_ctl_set(d, h, text);
        chars += (int)text.size();
    }
    g_gc_detail_chars = chars > 0 ? chars : 1;
    if (root) cJSON_Delete(root);
}

void gc_fill_detail_form(const std::string& raw) {
    g_gc_d_work = raw;
    // S105-BUG-2：刷新/保存回读时保留当前条目；名字已不存在时 combo 填充会落到第一项。
    gc_load_page_fields(g_gc_d_sec);
}

[[maybe_unused]] std::wstring gc_build_overview(const std::string& raw) {
    cJSON* cfg = cJSON_Parse(raw.c_str());
    if (!cfg) return L"原始 JSON 解析失败。";
    std::wstring out;
    auto head = [&](const std::wstring& s) {
        if (!out.empty()) out += L"\r\n";
        out += L"【" + s + L"】\r\n";
    };
    cJSON* rys = cJSON_GetObjectItemCaseSensitive(cfg, "relays");
    if (!cJSON_IsObject(rys) && !cJSON_IsArray(rys))
        rys = cJSON_GetObjectItemCaseSensitive(cfg, "relay_devices");
    head(L"继电器");
    int ry_n = 0;
    cJSON* ry = nullptr;
    cJSON_ArrayForEach(ry, rys) {
        if (!cJSON_IsObject(ry)) continue;
        ++ry_n;
        std::wstring name = ry->string ? from_utf8(ry->string) : gc_json_text(ry, "name", L"（未命名）");
        std::wstring port = gc_json_text(ry, "windows_port", L"");
        if (port.empty()) port = gc_json_text(ry, "linux_port", L"（空）");
        out += L"  - " + name + L"  启用=" + gc_yesno(gc_json_bool(ry, "enable", true)) +
               L"  串口=" + port + L"\r\n";
    }
    if (ry_n == 0) out += L"  （无）\r\n";

    cJSON* boards = cJSON_GetObjectItemCaseSensitive(cfg, "boards");
    head(L"串口通道");
    int bd_n = 0;
    cJSON* ch = nullptr;
    cJSON_ArrayForEach(ch, boards) {
        if (!cJSON_IsObject(ch)) continue;
        ++bd_n;
        std::wstring name = ch->string ? from_utf8(ch->string) : gc_json_text(ch, "name", L"（未命名）");
        out += L"  - " + name + L"  " + gc_json_text(ch, "serial_device", L"—") + L"@" +
               gc_json_num(ch, "baudrate", 115200) + L"\r\n";
    }
    if (bd_n == 0) out += L"  （无）\r\n";

    cJSON* ssh = cJSON_GetObjectItemCaseSensitive(cfg, "ssh");
    head(L"SSH 通道");
    int sh_n = 0;
    cJSON_ArrayForEach(ch, ssh) {
        if (!cJSON_IsObject(ch)) continue;
        ++sh_n;
        std::wstring name = ch->string ? from_utf8(ch->string) : gc_json_text(ch, "name", L"（未命名）");
        std::wstring host = gc_json_text(ch, "target_host", L"");
        if (host.empty()) host = gc_json_text(ch, "host", L"—");
        cJSON* tp = cJSON_GetObjectItemCaseSensitive(ch, "target_port");
        if (!cJSON_IsNumber(tp)) tp = cJSON_GetObjectItemCaseSensitive(ch, "port");
        int port = cJSON_IsNumber(tp) ? tp->valueint : 22;
        out += L"  - " + name + L"  " + host + L":" + std::to_wstring(port) + L"\r\n";
    }
    if (sh_n == 0) out += L"  （无）\r\n";
    cJSON_Delete(cfg);
    return out;
}

void gc_show_detail_sec(int sec) {
    if (sec < 0 || sec >= kGCDSCount) sec = 0;
    bool changed = (sec != g_gc_d_sec);
    g_gc_d_sec = sec;
    if (changed) {
        g_gc_d_scroll = 0;
        gc_load_page_fields(sec);
    }
    if (g_gc_d_sections && (int)SendMessageW(g_gc_d_sections, LB_GETCURSEL, 0, 0) != sec)
        SendMessageW(g_gc_d_sections, LB_SETCURSEL, (WPARAM)sec, 0);
    bool on_detail = (g_gc_tabsel == 1);
    for (size_t i = 0; i < g_gc_defs.size(); ++i) {
        if (i >= g_gc_d_fld.size()) break;
        bool show = on_detail && (g_gc_defs[i].sec == sec);
        if (g_gc_d_fld[i].lbl) ShowWindow(g_gc_d_fld[i].lbl, show ? SW_SHOWNA : SW_HIDE);
        if (g_gc_d_fld[i].ctl) ShowWindow(g_gc_d_fld[i].ctl, show ? SW_SHOWNA : SW_HIDE);
    }
    if (g_gc_detail_lbl) {
        std::wstring info = L"详细配置 · 当前分区：" + std::wstring(kGCDSecName[sec]) +
                            L"（改完点「保存详细配置」，写回本分区字段）";
        SetWindowTextW(g_gc_detail_lbl, info.c_str());
    }
    if (g_gc_dlg) ShowScrollBar(g_gc_dlg, SB_VERT, on_detail ? TRUE : FALSE);
}

bool gc_key_sensitive(const char* k) {
    if (!k) return false;
    std::string s(k);
    for (char& c : s)
        if (c >= 'A' && c <= 'Z') c = (char)(c + 32);
    return s == "pass" || s.find("password") != std::string::npos ||
           s.find("passwd") != std::string::npos ||
           s.find("token") != std::string::npos ||
           s.find("secret") != std::string::npos;
}

void gc_mask_json_node(cJSON* n) {
    if (!n) return;
    if (cJSON_IsObject(n)) {
        for (cJSON* c = n->child; c; c = c->next) {
            if (cJSON_IsString(c) && c->string && c->valuestring && c->valuestring[0] &&
                gc_key_sensitive(c->string)) {
                cJSON_SetValuestring(c, "******");
            } else {
                gc_mask_json_node(c);
            }
        }
    } else if (cJSON_IsArray(n)) {
        for (cJSON* c = n->child; c; c = c->next) gc_mask_json_node(c);
    }
}

std::string gc_crlf_text(const std::string& s) {
    std::string o;
    o.reserve(s.size() + s.size() / 16);
    for (size_t i = 0; i < s.size(); ++i) {
        if (s[i] == '\n' && (i == 0 || s[i - 1] != '\r')) o += "\r\n";
        else o += s[i];
    }
    return o;
}

std::string gc_mask_json(const std::string& raw) {
    cJSON* root = cJSON_Parse(raw.c_str());
    if (!root) return raw;
    gc_mask_json_node(root);
    char* p = cJSON_Print(root);
    std::string out = p ? p : raw;
    if (p) free(p);
    cJSON_Delete(root);
    return gc_crlf_text(out);
}

bool gc_kind_single_row(GCDKind k) {
    return k == kGCDKEdit || k == kGCDKPass || k == kGCDKCombo || k == kGCDKComboEdit ||
           k == kGCDKItemCombo || k == kGCDKItemNew;
}

void gc_layout(HWND h) {
    if (!h) return;
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    int xl = MulDiv(18, dpi, 96);
    int gap = MulDiv(14, dpi, 96);
    int colw = (rc.right - xl * 2 - gap) / 2;
    int lw = MulDiv(104, dpi, 96);
    int hh = MulDiv(24, dpi, 96);
    int pitch = MulDiv(34, dpi, 96);
    int y0 = MulDiv(48, dpi, 96);
    if (g_gc_tab)
        MoveWindow(g_gc_tab, xl, MulDiv(10, dpi, 96), rc.right - xl * 2, MulDiv(26, dpi, 96), TRUE);
    for (int i = 0; i < kGCRowCount; ++i) {
        int col = i % 2, row = i / 2;
        int x = xl + col * (colw + gap);
        int y = y0 + row * pitch;
        if (g_gc_lbl[i])
            MoveWindow(g_gc_lbl[i], x, y + MulDiv(4, dpi, 96), lw, hh, TRUE);
        if (g_gc_ctl[i])
            MoveWindow(g_gc_ctl[i], x + lw, y, colw - lw, hh, TRUE);
    }
    int after_rows = y0 + ((kGCRowCount + 1) / 2) * pitch;
    int resolved_h = MulDiv(60, dpi, 96);
    if (g_gc_resolved)
        MoveWindow(g_gc_resolved, xl, after_rows, rc.right - xl * 2, resolved_h, TRUE);
    int cred_lbl_y = after_rows + resolved_h + MulDiv(6, dpi, 96);
    int cred_y = cred_lbl_y + MulDiv(20, dpi, 96);
    int cred_h = MulDiv(56, dpi, 96);
    if (g_gc_cred_lbl)
        MoveWindow(g_gc_cred_lbl, xl, cred_lbl_y, rc.right - xl * 2, MulDiv(18, dpi, 96), TRUE);
    if (g_gc_cred)
        MoveWindow(g_gc_cred, xl, cred_y, rc.right - xl * 2, cred_h, TRUE);

    int bw = MulDiv(112, dpi, 96), bh = MulDiv(30, dpi, 96), bg = MulDiv(8, dpi, 96);
    int by = rc.bottom - bh - gap;
    int body_bottom = by - hh - MulDiv(12, dpi, 96);
    int page_lbl_y = y0;
    int page_y = y0 + MulDiv(24, dpi, 96);
    g_gc_d_page_y = page_y;
    g_gc_d_body_bottom = body_bottom;
    int rvw = MulDiv(132, dpi, 96);
    if (g_gc_raw_lbl)
        MoveWindow(g_gc_raw_lbl, xl, page_lbl_y,
                   rc.right - xl * 2 - rvw - MulDiv(8, dpi, 96), MulDiv(20, dpi, 96), TRUE);
    if (g_gc_reveal)
        MoveWindow(g_gc_reveal, rc.right - xl - rvw, page_lbl_y, rvw, MulDiv(20, dpi, 96),
                   TRUE);
    if (g_gc_detail_lbl)
        MoveWindow(g_gc_detail_lbl, xl, page_lbl_y, rc.right - xl * 2, MulDiv(20, dpi, 96), TRUE);
    if (g_gc_raw)
        MoveWindow(g_gc_raw, xl, page_y, rc.right - xl * 2, body_bottom - page_y, TRUE);

    int list_w = MulDiv(200, dpi, 96);
    int form_x = xl + list_w + gap;
    int form_w = rc.right - form_x - xl;
    if (form_w < MulDiv(200, dpi, 96)) form_w = MulDiv(200, dpi, 96);
    int form_h = body_bottom - page_y;
    if (form_h < MulDiv(120, dpi, 96)) form_h = MulDiv(120, dpi, 96);
    if (g_gc_d_sections)
        MoveWindow(g_gc_d_sections, xl, page_y, list_w, form_h, TRUE);

    int flw = MulDiv(118, dpi, 96);
    int fgap = MulDiv(10, dpi, 96);
    int fcolw = (form_w - fgap) / 2;
    if (fcolw < MulDiv(150, dpi, 96)) fcolw = form_w;
    int fpitch = MulDiv(32, dpi, 96);
    int multi_h = MulDiv(60, dpi, 96);
    int json_h = MulDiv(86, dpi, 96);
    int combo_h = MulDiv(200, dpi, 96);
    bool use_two = (fcolw * 2 + fgap <= form_w);
    int rel = 0;
    bool detail_on = (g_gc_tabsel == 1);
    auto place = [&](HWND c, int x, int y, int w, int h, int vh) {
        if (!c) return;
        MoveWindow(c, x, y, w, h, TRUE);
        // S102-BUG-09：所有字段都只是顶层窗口的子控件，必须按可视区裁剪，
        // 否则超出部分会画到标题/提示行和底部按钮上。整行完整落在可视区才显示。
        bool vis = detail_on && y >= page_y && y + vh <= body_bottom;
        ShowWindow(c, vis ? SW_SHOWNA : SW_HIDE);
    };

    for (size_t i = 0; i < g_gc_defs.size(); ++i) {
        if (i >= g_gc_d_fld.size()) break;
        const GCDFieldDef& d = g_gc_defs[i];
        if (d.sec != g_gc_d_sec) continue;
        int y = page_y - g_gc_d_scroll + rel;
        GCDKind kind = d.kind;
        if (kind == kGCDKHint) {
            place(g_gc_d_fld[i].ctl, form_x, y, form_w, MulDiv(36, dpi, 96), MulDiv(36, dpi, 96));
            rel += MulDiv(40, dpi, 96);
            continue;
        }
        if (kind == kGCDKMulti || kind == kGCDKJson) {
            int mh = (kind == kGCDKJson) ? json_h : multi_h;
            place(g_gc_d_fld[i].lbl, form_x, y, form_w, MulDiv(18, dpi, 96), MulDiv(18, dpi, 96));
            place(g_gc_d_fld[i].ctl, form_x, y + MulDiv(20, dpi, 96), form_w, mh, mh);
            rel += MulDiv(20, dpi, 96) + mh + MulDiv(6, dpi, 96);
            continue;
        }
        if (kind == kGCDKCheck) {
            place(g_gc_d_fld[i].ctl, form_x, y, form_w, hh, hh);
            rel += fpitch;
            continue;
        }
        if (kind == kGCDKItemAdd || kind == kGCDKItemDel) {
            int abw = MulDiv(112, dpi, 96);
            if (kind == kGCDKItemAdd && i + 1 < g_gc_defs.size() &&
                g_gc_defs[i + 1].sec == g_gc_d_sec && g_gc_defs[i + 1].kind == kGCDKItemDel) {
                place(g_gc_d_fld[i].ctl, form_x, y, abw, hh, hh);
                place(g_gc_d_fld[i + 1].ctl, form_x + abw + fgap, y, abw, hh, hh);
                rel += fpitch;
                ++i;
            } else {
                place(g_gc_d_fld[i].ctl, form_x, y, abw, hh, hh);
                rel += fpitch;
            }
            continue;
        }
        if (use_two && i + 1 < g_gc_defs.size() && g_gc_defs[i + 1].sec == g_gc_d_sec &&
            gc_kind_single_row(kind) && gc_kind_single_row(g_gc_defs[i + 1].kind)) {
            int x0 = form_x, x1 = form_x + fcolw + fgap;
            place(g_gc_d_fld[i].lbl, x0, y + MulDiv(4, dpi, 96), flw, hh, hh);
            place(g_gc_d_fld[i].ctl, x0 + flw, y, fcolw - flw,
                  (kind == kGCDKCombo || kind == kGCDKComboEdit) ? combo_h : hh, hh);
            ++i;
            GCDKind k2 = g_gc_defs[i].kind;
            place(g_gc_d_fld[i].lbl, x1, y + MulDiv(4, dpi, 96), flw, hh, hh);
            place(g_gc_d_fld[i].ctl, x1 + flw, y, fcolw - flw,
                  (k2 == kGCDKCombo || k2 == kGCDKComboEdit) ? combo_h : hh, hh);
            rel += fpitch;
            continue;
        }
        place(g_gc_d_fld[i].lbl, form_x, y + MulDiv(4, dpi, 96), flw, hh, hh);
        place(g_gc_d_fld[i].ctl, form_x + flw, y, form_w - flw,
              (kind == kGCDKCombo || kind == kGCDKComboEdit) ? combo_h : hh, hh);
        rel += fpitch;
    }

    g_gc_d_scroll_max = (g_gc_tabsel == 1) ? (rel > form_h ? rel - form_h : 0) : 0;
    if (g_gc_d_scroll > g_gc_d_scroll_max) g_gc_d_scroll = g_gc_d_scroll_max;
    if (g_gc_d_scroll < 0) g_gc_d_scroll = 0;
    if (g_gc_tabsel == 1) {
        SCROLLINFO si{};
        si.cbSize = sizeof(si);
        si.fMask = SIF_RANGE | SIF_PAGE | SIF_POS;
        si.nMin = 0;
        si.nMax = (rel > 0 ? rel - 1 : 0);
        si.nPage = (UINT)form_h;
        si.nPos = g_gc_d_scroll;
        SetScrollInfo(h, SB_VERT, &si, TRUE);
        /* 内容未超出一屏时不显示顶层滚动条，避免深色窗口右侧出现无意义的浅色竖条 */
        ShowScrollBar(h, SB_VERT, g_gc_d_scroll_max > 0);
        if (g_gc_d_scroll_max > 0) sb3::theme::paint_scroll_nc(h, false);
    } else {
        ShowScrollBar(h, SB_VERT, FALSE);
    }

    if (g_gc_hint)
        MoveWindow(g_gc_hint, xl, by - hh - MulDiv(6, dpi, 96), rc.right - xl * 2, hh, TRUE);
    int bx = rc.right - xl - bw;
    if (g_gc_close) MoveWindow(g_gc_close, bx, by, bw, bh, TRUE);
    if (g_gc_tabsel == 1) {
        int dsw = MulDiv(120, dpi, 96);
        if (g_gc_refresh)
            MoveWindow(g_gc_refresh, bx - bg - bw, by, bw, bh, TRUE);
        if (g_gc_d_save)
            MoveWindow(g_gc_d_save, bx - bg - bw - bg - dsw, by, dsw, bh, TRUE);
    } else {
        if (g_gc_d_save) MoveWindow(g_gc_d_save, -1000, -1000, 0, 0, TRUE);
        bx -= bw + bg;
        if (g_gc_save_raw) MoveWindow(g_gc_save_raw, bx, by, bw, bh, TRUE);
        bx -= bw + bg;
        if (g_gc_save) MoveWindow(g_gc_save, bx, by, bw, bh, TRUE);
        bx -= bw + bg;
        if (g_gc_refresh) MoveWindow(g_gc_refresh, bx, by, bw, bh, TRUE);
    }

    int dbw = MulDiv(78, dpi, 96), dbg = MulDiv(4, dpi, 96);
    int dx = xl;
    int right_limit = (g_gc_tabsel == 1)
                          ? (bx - bg - bw - bg - MulDiv(120, dpi, 96) - bg)
                          : (bx - bg);
    for (HWND b : {g_gc_d_basic, g_gc_d_raw, g_gc_d_files, g_gc_d_net, g_gc_d_ctl}) {
        if (!b) continue;
        if (g_gc_tabsel == 1 && dx + dbw > right_limit && right_limit > xl) {
            // 挤不下时略缩
            dbw = MulDiv(70, dpi, 96);
        }
        MoveWindow(b, dx, by, dbw, bh, TRUE);
        dx += dbw + dbg;
    }
}

void gc_ensure_visible(HWND ctl) {
    if (!g_gc_dlg || !ctl || ctl == g_gc_dlg || g_gc_tabsel != 1 || g_gc_d_scroll_max <= 0) return;
    if (GetAncestor(ctl, GA_ROOT) != g_gc_dlg) return;
    RECT wr{};
    GetWindowRect(ctl, &wr);
    POINT tl{wr.left, wr.top}, br{wr.right, wr.bottom};
    ScreenToClient(g_gc_dlg, &tl);
    ScreenToClient(g_gc_dlg, &br);
    int pos = g_gc_d_scroll;
    int form_h = g_gc_d_body_bottom - g_gc_d_page_y;
    if (form_h < 1) return;
    if (tl.y < g_gc_d_page_y) pos += tl.y - g_gc_d_page_y;
    else if (br.y > g_gc_d_body_bottom) pos += br.y - g_gc_d_body_bottom;
    if (pos < 0) pos = 0;
    if (pos > g_gc_d_scroll_max) pos = g_gc_d_scroll_max;
    if (pos != g_gc_d_scroll) {
        g_gc_d_scroll = pos;
        gc_layout(g_gc_dlg);
        UpdateWindow(g_gc_dlg);
    }
}

void gc_show_tab(int tab) {
    g_gc_tabsel = tab;
    bool basic = (tab == 0);
    bool detail = (tab == 1);
    bool raw = (tab == 2);
    for (int i = 0; i < kGCRowCount; ++i) {
        if (g_gc_lbl[i]) ShowWindow(g_gc_lbl[i], basic ? SW_SHOWNA : SW_HIDE);
        if (g_gc_ctl[i]) ShowWindow(g_gc_ctl[i], basic ? SW_SHOWNA : SW_HIDE);
    }
    for (HWND w : {g_gc_resolved, g_gc_cred, g_gc_cred_lbl}) {
        if (w) ShowWindow(w, basic ? SW_SHOWNA : SW_HIDE);
    }
    for (HWND w : {g_gc_raw_lbl, g_gc_raw}) {
        if (w) ShowWindow(w, raw ? SW_SHOWNA : SW_HIDE);
    }
    if (g_gc_reveal) ShowWindow(g_gc_reveal, raw ? SW_SHOWNA : SW_HIDE);
    if (g_gc_detail_lbl) ShowWindow(g_gc_detail_lbl, detail ? SW_SHOWNA : SW_HIDE);
    if (g_gc_d_sections) ShowWindow(g_gc_d_sections, detail ? SW_SHOWNA : SW_HIDE);
    if (g_gc_d_save) ShowWindow(g_gc_d_save, detail ? SW_SHOWNA : SW_HIDE);
    if (g_gc_save) ShowWindow(g_gc_save, basic ? SW_SHOWNA : SW_HIDE);
    if (g_gc_save_raw) {
        ShowWindow(g_gc_save_raw, raw ? SW_SHOWNA : SW_HIDE);
        EnableWindow(g_gc_save_raw, (raw && g_gc_raw_revealed) ? TRUE : FALSE);
    }
    if (g_gc_refresh) ShowWindow(g_gc_refresh, SW_SHOWNA);
    if (g_gc_close) ShowWindow(g_gc_close, SW_SHOWNA);
    for (HWND w : {g_gc_d_basic, g_gc_d_raw, g_gc_d_files, g_gc_d_net, g_gc_d_ctl})
        if (w) ShowWindow(w, detail ? SW_SHOWNA : SW_HIDE);
    if (g_gc_tab) {
        SendMessageW(g_gc_tab, TCM_SETCURSEL, tab, 0);
    }
    if (detail) gc_show_detail_sec(g_gc_d_sec);
    else {
        for (size_t i = 0; i < g_gc_defs.size() && i < g_gc_d_fld.size(); ++i) {
            if (g_gc_d_fld[i].lbl) ShowWindow(g_gc_d_fld[i].lbl, SW_HIDE);
            if (g_gc_d_fld[i].ctl) ShowWindow(g_gc_d_fld[i].ctl, SW_HIDE);
        }
        if (g_gc_dlg) ShowScrollBar(g_gc_dlg, SB_VERT, FALSE);
    }
    // L-46：原文页按钮是「保存原文」，勿写「保存基础配置」
    if (raw)
        gc_hint(g_gc_raw_revealed
                    ? L"改完点「保存原文」即写回并热加载；取消勾选会重新遮罩"
                    : L"原文默认遮罩敏感值；勾选「显示敏感值」后可编辑，再点「保存原文」");
    else if (basic)
        gc_hint(L"改完点「保存基础配置」即写回并热加载（HTTP 端口变更需重启后端）");
    else if (detail)
        gc_hint(L"详细配置：左侧选分区，改完点「保存详细配置」");
    if (g_gc_dlg) {
        gc_layout(g_gc_dlg);
        InvalidateRect(g_gc_dlg, nullptr, FALSE);
    }
}

void gc_fill_form(const GlobalCfgJob* j) {
    if (!g_gc_dlg || !j) return;
    auto set = [](HWND h, const std::wstring& s) {
        if (h) SetWindowTextW(h, s.c_str());
    };
    set(g_gc_ctl[kGCAlias], j->f.alias);
    set(g_gc_ctl[kGCHttp], j->f.http_port);
    set(g_gc_ctl[kGCWork], j->f.work_dir);
    set(g_gc_ctl[kGCLog], j->f.log_dir);
    set(g_gc_ctl[kGCUser], j->f.username);
    set(g_gc_ctl[kGCPass], j->f.password);
    set(g_gc_ctl[kGCBuffer], j->f.buffer_size);
    set(g_gc_ctl[kGCInbPort], j->f.inb_port);
    set(g_gc_ctl[kGCCidr], j->f.board_cidr);
    set(g_gc_ctl[kGCBoardIP], j->f.board_ip);
    set(g_gc_ctl[kGCAgentIP], j->f.agent_ip);
    if (g_gc_cred) {
        SetWindowTextW(g_gc_cred, j->f.creds_text.c_str());
        SendMessageW(g_gc_cred, EM_SETSEL, 0, 0);
    }
    if (g_gc_ctl[kGCLogEn])
        SendMessageW(g_gc_ctl[kGCLogEn], BM_SETCHECK,
                     j->f.log_enabled ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_gc_ctl[kGCInbEn])
        SendMessageW(g_gc_ctl[kGCInbEn], BM_SETCHECK,
                     j->f.inb_enable ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_gc_ctl[kGCAutoDisc])
        SendMessageW(g_gc_ctl[kGCAutoDisc], BM_SETCHECK,
                     j->f.auto_disc ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_gc_ctl[kGCAutoFollow])
        SendMessageW(g_gc_ctl[kGCAutoFollow], BM_SETCHECK,
                     j->f.auto_follow ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_gc_raw) {
        g_gc_raw_actual = j->raw;
        g_gc_raw_revealed = false;
        if (g_gc_reveal) SendMessageW(g_gc_reveal, BM_SETCHECK, BST_UNCHECKED, 0);
        std::wstring raww = from_utf8(gc_mask_json(j->raw));
        SetWindowTextW(g_gc_raw, raww.c_str());
        SendMessageW(g_gc_raw, EM_SETREADONLY, TRUE, 0);
        SendMessageW(g_gc_raw, EM_SETSEL, 0, 0);
        if (g_gc_save_raw) EnableWindow(g_gc_save_raw, FALSE);
    }
    if (g_gc_resolved) {
        // S71：三条路径各占一行，避免 100+ 字挤在单行被截；框内可用滚轮看更长路径。
        std::wstring r = L"配置文件：" + j->config_path;
        if (!j->resolved_work.empty()) r += L"\r\n工作目录：" + j->resolved_work;
        if (!j->resolved_log.empty()) r += L"\r\n日志目录：" + j->resolved_log;
        SetWindowTextW(g_gc_resolved, r.c_str());
        SendMessageW(g_gc_resolved, EM_SETSEL, 0, 0);
    }
    gc_fill_detail_form(j->raw);
    if (g_gc_tabsel == 1) gc_show_detail_sec(g_gc_d_sec);
    if (g_gc_dlg) gc_layout(g_gc_dlg);
    g_gc_loaded = true;
}

void gc_collect(GlobalFields* f) {
    if (!f) return;
    f->alias = gc_edit_text(g_gc_ctl[kGCAlias]);
    f->http_port = gc_edit_text(g_gc_ctl[kGCHttp]);
    f->work_dir = gc_edit_text(g_gc_ctl[kGCWork]);
    f->log_dir = gc_edit_text(g_gc_ctl[kGCLog]);
    f->username = gc_edit_text(g_gc_ctl[kGCUser]);
    f->password = gc_edit_text(g_gc_ctl[kGCPass]);
    f->buffer_size = gc_edit_text(g_gc_ctl[kGCBuffer]);
    f->inb_port = gc_edit_text(g_gc_ctl[kGCInbPort]);
    f->board_cidr = gc_edit_text(g_gc_ctl[kGCCidr]);
    f->board_ip = gc_edit_text(g_gc_ctl[kGCBoardIP]);
    f->agent_ip = gc_edit_text(g_gc_ctl[kGCAgentIP]);
    f->creds_text = gc_edit_text(g_gc_cred);
    f->log_enabled = gc_checked(g_gc_ctl[kGCLogEn]) ? 1 : 0;
    f->inb_enable = gc_checked(g_gc_ctl[kGCInbEn]) ? 1 : 0;
    f->auto_disc = gc_checked(g_gc_ctl[kGCAutoDisc]) ? 1 : 0;
    f->auto_follow = gc_checked(g_gc_ctl[kGCAutoFollow]) ? 1 : 0;
}

void gc_read_json_fields(cJSON* cfg, GlobalFields* f) {
    if (!cfg || !f) return;
    cJSON* def = cJSON_GetObjectItemCaseSensitive(cfg, "default");
    auto ws = [&](const char* k, const wchar_t* dv) { return cj_wstr(def, k, dv); };
    f->alias = ws("alias", L"");
    f->work_dir = ws("work_dir", L"");
    f->log_dir = ws("log_dir", L"");
    int hp = 18081;
    {
        cJSON* hpj = cJSON_GetObjectItemCaseSensitive(def, "http_port");
        if (!cJSON_IsNumber(hpj)) {
            /* v4 现行配置把端口放在 web.port；default.http_port 只是 v3 迁移兼容。 */
            cJSON* web = cJSON_GetObjectItemCaseSensitive(cfg, "web");
            hpj = web ? cJSON_GetObjectItemCaseSensitive(web, "port") : nullptr;
        }
        if (cJSON_IsNumber(hpj) && hpj->valueint > 0) hp = hpj->valueint;
    }
    f->http_port = std::to_wstring(hp);
    f->username = ws("username", L"root");
    f->password = ws("password", L"");
    f->buffer_size = std::to_wstring(cj_int(def, "buffer_size", 1048576));
    f->creds_text = gc_creds_to_text(def);
    f->log_enabled = cj_bool(def, "log_enabled", true) ? 1 : 0;
    f->auto_disc = cj_bool(def, "auto_discover_serial", true) ? 1 : 0;
    f->auto_follow = cj_bool(def, "auto_follow_active", false) ? 1 : 0;

    cJSON* inb = cJSON_GetObjectItemCaseSensitive(cfg, "inbound_ssh");
    f->inb_enable = cj_bool(inb, "enable", true) ? 1 : 0;
    f->inb_port = std::to_wstring(cj_int(inb, "port", 2222));

    cJSON* bn = cJSON_GetObjectItemCaseSensitive(cfg, "board_net");
    f->board_cidr = cj_wstr(bn, "cidr", L"");
    f->board_ip = cj_wstr(bn, "host_ip", L"");

    cJSON* an = cJSON_GetObjectItemCaseSensitive(cfg, "agent_net");
    f->agent_ip = cj_wstr(an, "host_ip", L"");
}

DWORD WINAPI gc_thread(LPVOID param) {
    GlobalCfgJob* j = static_cast<GlobalCfgJob*>(param);
    if (!j) return 0;
    const HostTarget& t = kHosts[j->idx];
    auto fail = [&](const char* s) {
        if (j->err[0] == 0) std::snprintf(j->err, sizeof(j->err), "%s", s ? s : "failed");
    };

    if (j->mode == 0) {
        std::string body;
        int ms = 0;
        if (!http_get_path(t, L"/config/full", &body, &ms)) {
            // 冷启动时后端可能刚拉起，/config/full 首次会碰壁；退避重试两次，避免用户看到假失败。
            for (int attempt = 0; attempt < 2 && body.empty(); ++attempt) {
                Sleep(500);
                if (http_get_path(t, L"/config/full", &body, &ms)) break;
            }
        }
        if (body.empty() && !http_get_path(t, L"/config/full", &body, &ms)) {
            fail("GET /config/full 失败（后端不可达）");
        } else {
            cJSON* root = cJSON_Parse(body.c_str());
            if (!root) {
                fail("配置 JSON 解析失败");
            } else {
                cJSON* rawj = cJSON_GetObjectItemCaseSensitive(root, "raw");
                cJSON* cfg = nullptr;
                if (cJSON_IsString(rawj) && rawj->valuestring) {
                    cfg = cJSON_Parse(rawj->valuestring);
                    j->raw = rawj->valuestring;
                } else {
                    cJSON* inner = cJSON_GetObjectItemCaseSensitive(root, "config");
                    if (cJSON_IsObject(inner)) {
                        cfg = cJSON_Duplicate(inner, 1);
                        char* p = cJSON_PrintUnformatted(inner);
                        if (p) {
                            j->raw = p;
                            free(p);
                        }
                    }
                }
                if (!cfg) {
                    fail("配置对象解析失败");
                } else {
                    gc_read_json_fields(cfg, &j->f);
                    j->ok = 1;
                    cJSON_Delete(cfg);
                }
                cJSON_Delete(root);
            }
        }
        if (j->ok) {
            std::string basic;
            if (http_get_path(t, L"/config/basic", &basic, &ms)) {
                cJSON* br = cJSON_Parse(basic.c_str());
                cJSON* w = br ? cJSON_GetObjectItemCaseSensitive(br, "work_dir") : nullptr;
                cJSON* l = br ? cJSON_GetObjectItemCaseSensitive(br, "log_dir") : nullptr;
                cJSON* cp = br ? cJSON_GetObjectItemCaseSensitive(br, "config_path") : nullptr;
                if (cJSON_IsString(w) && w->valuestring) j->resolved_work = from_utf8(w->valuestring);
                if (cJSON_IsString(l) && l->valuestring) j->resolved_log = from_utf8(l->valuestring);
                if (cJSON_IsString(cp) && cp->valuestring) j->config_path = from_utf8(cp->valuestring);
                if (br) cJSON_Delete(br);
            }
        }
    } else {
        cJSON* cfg = j->raw.empty() ? nullptr : cJSON_Parse(j->raw.c_str());
        if (!cfg) {
            fail("JSON 原文不是合法配置，未写回");
        } else {
            if (j->mode == 1) {
                cJSON* def = cJSON_GetObjectItemCaseSensitive(cfg, "default");
                if (!cJSON_IsObject(def)) {
                    def = cJSON_CreateObject();
                    cJSON_AddItemToObject(cfg, "default", def);
                }
                cfg_set_str(def, "alias", j->f.alias);
                cfg_set_str(def, "work_dir", j->f.work_dir);
                cfg_set_str(def, "log_dir", j->f.log_dir);
                cfg_set_num(def, "http_port", j->f.http_port, 18081);
                cJSON* web = cJSON_GetObjectItemCaseSensitive(cfg, "web");
                if (cJSON_IsObject(web))
                    cfg_set_num(web, "port", j->f.http_port, 18081);   // v4 现行落点
                cfg_set_str(def, "username", j->f.username);
                cfg_set_str(def, "password", j->f.password);
                int buf = _wtoi(j->f.buffer_size.c_str());
                if (buf <= 0) buf = cj_int(def, "buffer_size", 1048576);
                if (buf < 65536) buf = 1048576;
                cfg_set_num(def, "buffer_size", std::to_wstring(buf), 1048576);
                cfg_set_bool(def, "log_enabled", j->f.log_enabled);
                gc_store_creds(def, j->f.creds_text);
                cfg_set_bool(def, "auto_discover_serial", j->f.auto_disc);
                cfg_set_bool(def, "auto_follow_active", j->f.auto_follow);

                cJSON* inb = cJSON_GetObjectItemCaseSensitive(cfg, "inbound_ssh");
                if (!cJSON_IsObject(inb)) {
                    inb = cJSON_CreateObject();
                    cJSON_AddItemToObject(cfg, "inbound_ssh", inb);
                }
                cfg_set_bool(inb, "enable", j->f.inb_enable);
                cfg_set_num(inb, "port", j->f.inb_port, 2222);

                cJSON* bn = cJSON_GetObjectItemCaseSensitive(cfg, "board_net");
                if (!cJSON_IsObject(bn)) {
                    bn = cJSON_CreateObject();
                    cJSON_AddItemToObject(cfg, "board_net", bn);
                }
                cfg_set_str(bn, "cidr", j->f.board_cidr);
                cfg_set_str(bn, "host_ip", j->f.board_ip);

                cJSON* an = cJSON_GetObjectItemCaseSensitive(cfg, "agent_net");
                if (!cJSON_IsObject(an)) {
                    an = cJSON_CreateObject();
                    cJSON_AddItemToObject(cfg, "agent_net", an);
                }
                if (j->f.agent_ip.empty()) {
                    cfg_set_str(an, "host_ip", L"");
                    cfg_set_str(an, "cidr", L"");
                } else {
                    cfg_set_str(an, "host_ip", j->f.agent_ip);
                    cfg_set_str(an, "cidr", gc_ip_cidr24(j->f.agent_ip));
                }
            }
            char* printed = cJSON_PrintUnformatted(cfg);
            if (!printed) {
                fail("配置序列化失败，未写回");
            } else {
                std::string req = std::string("{\"config\":") + printed + "}";
                free(printed);
                std::string resp;
                j->code = http_post_json(t, L"/config/full", req, &resp);
                j->ok = (j->code == 200);
                if (!j->ok) fail(resp.empty() ? "POST /config/full 无响应" : resp.c_str());
            }
            cJSON_Delete(cfg);
        }
    }

    if (j->hwnd) PostMessageW(j->hwnd, kMsgGCfgDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_gc_job(HWND hwnd, int idx, int mode, const GlobalFields& f, const std::wstring& raw,
                  const wchar_t* detail_sec_name = nullptr,
                  const std::wstring* keep_hint = nullptr) {
    GlobalCfgJob* j = new GlobalCfgJob();
    j->hwnd = hwnd;
    j->idx = idx;
    j->mode = mode;
    j->f = f;
    j->raw = to_utf8(raw);
    if (detail_sec_name) j->detail_sec_name = detail_sec_name;
    if (keep_hint && !keep_hint->empty()) j->keep_hint = *keep_hint;
    HANDLE th = CreateThread(nullptr, 0, gc_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else delete j;
}

static bool gc_valid_ipv4(const std::wstring& s) {
    if (s.empty()) return true;
    return config_schema_is_ipv4(to_utf8(s).c_str()) != 0;
}

static bool gc_valid_cidr24(const std::wstring& s) {
    if (s.empty()) return true;
    return config_schema_is_cidr24(to_utf8(s).c_str()) != 0;
}

bool gc_parse_int_strict(const std::wstring& s, long long& out) {
    std::wstring t = svc_trim(s);
    if (t.empty()) return false;
    const wchar_t* p = t.c_str();
    wchar_t* end = nullptr;
    errno = 0;
    long long v = wcstoll(p, &end, 10);
    if (errno != 0 || end == p || (end && *end != 0)) return false;
    out = v;
    return true;
}

bool gc_parse_dbl_strict(const std::wstring& s, double& out) {
    std::wstring t = svc_trim(s);
    if (t.empty()) return false;
    const wchar_t* p = t.c_str();
    wchar_t* end = nullptr;
    errno = 0;
    double v = wcstod(p, &end);
    if (errno != 0 || end == p || (end && *end != 0) || !std::isfinite(v)) return false;
    out = v;
    return true;
}

bool gc_validate_field(const GCDFieldDef& d, std::wstring& text, std::wstring& err) {
    const CfgSchemaField* f = config_schema_find_field(d.grp, d.key.c_str());
    if (!f) {
        err = d.label + L" 未在配置参数表中定义";
        return false;
    }
    std::string in = to_utf8(text);
    std::string out(std::max<size_t>(256, in.size() * 2 + 512), '\0');
    std::string er(512, '\0');
    int rc = config_schema_validate_value(f, in.c_str(), &out[0], out.size(), &er[0], er.size());
    if (rc != CFG_VALID_OK) {
        err = from_utf8(er.c_str());
        if (err.empty()) err = d.label + L" 非法";
        return false;
    }
    text = from_utf8(out.c_str());
    return true;
}

cJSON* gc_field_parent(cJSON* root, const GCDFieldDef& d, bool create) {
    const GCSchemaGroupRow* g = gc_group_row(d.grp);
    if (!root || !g) return nullptr;
    if (g->gkind == CFG_GK_ROOT_ARRAY) return root;
    if (g->gkind == CFG_GK_NAMED_MAP)
        return gc_item_node(root, d.grp, gc_sel_ref(d.grp), create);
    return gc_section_node(root, d.grp, create);
}

cJSON* gc_field_node(cJSON* root, const GCDFieldDef& d) {
    const GCSchemaGroupRow* g = gc_group_row(d.grp);
    if (!root || !g) return nullptr;
    if (g->gkind == CFG_GK_ROOT_ARRAY)
        return cJSON_GetObjectItemCaseSensitive(root, g->section);
    cJSON* parent = gc_field_parent(root, d, false);
    return parent ? cJSON_GetObjectItemCaseSensitive(parent, d.key.c_str()) : nullptr;
}

std::wstring gc_json_compact(const std::wstring& s) {
    cJSON* j = cJSON_Parse(to_utf8(s).c_str());
    if (!j) return svc_trim(s);
    char* p = cJSON_PrintUnformatted(j);
    std::wstring out = p ? from_utf8(p) : svc_trim(s);
    if (p) free(p);
    cJSON_Delete(j);
    return out;
}

bool gc_value_is_default(const GCDFieldDef& d, const std::wstring& text) {
    std::wstring def = from_utf8(d.defval);
    if (d.type == CFG_T_BOOL) return gc_wstr_bool(text) == gc_wstr_bool(def);
    if (d.type == CFG_T_INT || d.type == CFG_T_DBL) {
        double a = 0, b = 0;
        if (!gc_parse_dbl_strict(text, a) || !gc_parse_dbl_strict(def, b)) return false;
        return std::fabs(a - b) < 1e-9;
    }
    if (d.type == CFG_T_JSON) return gc_json_compact(text) == gc_json_compact(def);
    return text == def;
}

bool gc_write_field_value(cJSON* parent, const GCDFieldDef& d, const std::wstring& text,
                          std::wstring& err) {
    const GCSchemaGroupRow* g = gc_group_row(d.grp);
    const char* key = (g && g->gkind == CFG_GK_ROOT_ARRAY) ? g->section : d.key.c_str();
    if (!parent || !key) {
        err = d.label + L"：无法定位配置节点";
        return false;
    }
    cJSON_DeleteItemFromObjectCaseSensitive(parent, key);
    cJSON* nv = nullptr;
    if (d.type == CFG_T_BOOL) {
        nv = cJSON_CreateBool(gc_wstr_bool(text) ? 1 : 0);
    } else if (d.type == CFG_T_INT) {
        long long v = 0;
        if (!gc_parse_int_strict(text, v)) v = (long long)d.minval;
        nv = cJSON_CreateNumber((double)v);
    } else if (d.type == CFG_T_DBL) {
        double v = 0;
        if (!gc_parse_dbl_strict(text, v)) v = d.minval;
        nv = cJSON_CreateNumber(v);
    } else if (d.type == CFG_T_JSON) {
        std::wstring t = svc_trim(text);
        if (t.empty()) t = L"[]";
        nv = cJSON_Parse(to_utf8(t).c_str());
        if (!nv) {
            err = d.label + L" JSON 非法";
            return false;
        }
    } else if (d.type == CFG_T_CREDS) {
        nv = gc_creds_array_from_text(text);
    } else {
        std::string u = to_utf8(text);
        nv = cJSON_CreateString(u.c_str());
    }
    if (!nv) {
        err = d.label + L"：序列化失败";
        return false;
    }
    cJSON_AddItemToObject(parent, key, nv);
    return true;
}

bool gc_apply_page_fields(cJSON* root, int sec, std::wstring& err) {
    bool dynamic_page = (sec == kGCDSRelay || sec == kGCDSBoard || sec == kGCDSSsh);
    int dyn_grp = sec == kGCDSRelay ? CFG_G_RELAY_ITEM
                                    : (sec == kGCDSBoard ? CFG_G_BOARD_ITEM : CFG_G_SSH_ITEM);
    if (dynamic_page && gc_sel_ref(dyn_grp).empty()) {
        const GCSchemaGroupRow* dg = gc_group_row(dyn_grp);
        cJSON* secobj = (root && dg) ? cJSON_GetObjectItemCaseSensitive(root, dg->section) : nullptr;
        bool any = false;
        if (cJSON_IsObject(secobj))
            for (cJSON* c = secobj->child; c; c = c->next)
                if (c->string && c->string[0] && cJSON_IsObject(c)) {
                    any = true;
                    break;
                }
        if (any) {
            const char* cn = sec == kGCDSRelay ? "继电器" : (sec == kGCDSBoard ? "串口板卡" : "SSH 通道");
            err = std::wstring(L"请先选择或新增一个") + from_utf8(cn) + L"条目";
            return false;
        }
        return true;
    }
    for (size_t i = 0; i < g_gc_defs.size() && i < g_gc_d_fld.size(); ++i) {
        const GCDFieldDef& d = g_gc_defs[i];
        if (d.sec != sec) continue;
        if (d.kind == kGCDKHint || d.kind == kGCDKItemCombo || d.kind == kGCDKItemNew ||
            d.kind == kGCDKItemAdd || d.kind == kGCDKItemDel)
            continue;
        HWND h = g_gc_d_fld[i].ctl;
        if (!h) continue;
        std::wstring text = gc_ctl_text(d, h);
        if (!gc_validate_field(d, text, err)) return false;
        if (d.key == "export_alias" && text.empty()) text = L"/share";
        if (d.key == "local_host" && text.empty()) text = L"127.0.0.1";
        cJSON* node = gc_field_node(root, d);
        bool present = (node != nullptr);
        bool is_def = gc_value_is_default(d, text);
        if (!present && is_def) continue;
        cJSON* parent = gc_field_parent(root, d, true);
        if (!parent) {
            err = d.label + L"：无法创建所属配置段";
            return false;
        }
        if (!gc_write_field_value(parent, d, text, err)) return false;
        if (d.flags & CFG_F_MIRROR_WEB) {
            cJSON* web = cJSON_GetObjectItemCaseSensitive(root, "web");
            long long v = 0;
            if (cJSON_IsObject(web) && gc_parse_int_strict(text, v)) {
                cJSON_DeleteItemFromObjectCaseSensitive(web, "port");
                cJSON_AddNumberToObject(web, "port", (double)v);
            }
        }
    }
    return true;
}

bool gc_store_current_page() {
    if (g_gc_d_work.empty()) {
        gc_hint(L"无配置底稿，请先点「刷新」");
        return false;
    }
    cJSON* root = cJSON_Parse(g_gc_d_work.c_str());
    if (!root) {
        gc_hint(L"详细配置底稿 JSON 解析失败，未保存");
        return false;
    }
    std::wstring err;
    if (!gc_apply_page_fields(root, g_gc_d_sec, err)) {
        cJSON_Delete(root);
        gc_hint(err.empty() ? L"字段校验失败" : err);
        return false;
    }
    char* printed = cJSON_PrintUnformatted(root);
    cJSON_Delete(root);
    if (!printed) {
        gc_hint(L"配置序列化失败，未保存");
        return false;
    }
    g_gc_d_work = printed;
    free(printed);
    return true;
}

void gc_save_detail() {
    if (!g_gc_dlg || !g_gc_loaded) return;
    int sec = g_gc_d_sec;
    if (g_gc_raw_actual.empty()) {
        gc_hint(L"无配置底稿，请先点「刷新」");
        return;
    }
    if (!gc_store_current_page()) return;
    cJSON* chk = cJSON_Parse(g_gc_d_work.c_str());
    if (!chk) {
        gc_hint(L"配置校验失败，未保存");
        return;
    }
    cJSON_Delete(chk);
    std::wstring raww = from_utf8(g_gc_d_work);
    gc_set_busy(true);
    gc_hint(L"正在保存详细配置…");
    start_gc_job(g_main, g.host_sel, 3, GlobalFields(), raww, kGCDSecName[sec]);
}

void gc_dynamic_select_changed(int sec, const std::wstring& name);
void gc_add_dynamic_item(int sec);
void gc_del_dynamic_item(int sec);

void gc_add_dynamic_item(int sec) {
    int grp = sec == kGCDSRelay ? CFG_G_RELAY_ITEM
                                : (sec == kGCDSBoard ? CFG_G_BOARD_ITEM : CFG_G_SSH_ITEM);
    const GCSchemaGroupRow* g = gc_group_row(grp);
    if (!g) return;
    HWND hnew = nullptr;
    for (size_t i = 0; i < g_gc_defs.size() && i < g_gc_d_fld.size(); ++i)
        if (g_gc_defs[i].sec == sec && g_gc_defs[i].kind == kGCDKItemNew) {
            hnew = g_gc_d_fld[i].ctl;
            break;
        }
    std::wstring name = svc_trim(hnew ? gc_edit_text(hnew) : std::wstring());
    if (name.empty()) {
        gc_hint(L"新建名称不能为空");
        return;
    }
    if (g_gc_d_work.empty()) {
        gc_hint(L"无配置底稿，请先点「刷新」");
        return;
    }
    std::string u8 = to_utf8(name);
    {
        cJSON* chk = cJSON_Parse(g_gc_d_work.c_str());
        if (!chk) {
            gc_hint(L"配置底稿 JSON 解析失败");
            return;
        }
        cJSON* sec0 = cJSON_GetObjectItemCaseSensitive(chk, g->section);
        bool dup = cJSON_IsObject(sec0) && cJSON_GetObjectItemCaseSensitive(sec0, u8.c_str());
        if (!dup && (sec == kGCDSBoard || sec == kGCDSSsh)) {
            const char* other = (sec == kGCDSBoard) ? "ssh" : "boards";
            cJSON* osec = cJSON_GetObjectItemCaseSensitive(chk, other);
            dup = cJSON_IsObject(osec) && cJSON_GetObjectItemCaseSensitive(osec, u8.c_str());
        }
        cJSON_Delete(chk);
        if (dup) {
            gc_hint((sec == kGCDSRelay) ? (L"条目「" + name + L"」已存在") : L"通道名已存在");
            return;
        }
    }
    /* 新增会切换当前选中条目：先把当前页编辑校验并写入底稿，避免未保存修改丢失。 */
    if (!gc_store_current_page()) return;
    cJSON* root = cJSON_Parse(g_gc_d_work.c_str());
    if (!root) {
        gc_hint(L"配置底稿 JSON 解析失败");
        return;
    }
    cJSON* section = gc_section_node(root, grp, true);
    if (!cJSON_IsObject(section)) {
        cJSON_Delete(root);
        gc_hint(L"配置段结构异常，无法新增");
        return;
    }
    cJSON* item = cJSON_CreateObject();
    for (const GCDFieldDef& d : g_gc_defs) {
        if (d.grp != grp) continue;
        if (d.kind == kGCDKItemCombo || d.kind == kGCDKItemNew || d.kind == kGCDKItemAdd ||
            d.kind == kGCDKItemDel || d.kind == kGCDKHint)
            continue;
        std::wstring val;
        if (d.key == "name")
            val = name;
        else if (d.flags & CFG_F_LEGACY)
            continue;
        else
            val = from_utf8(d.defval);
        std::wstring err;
        if (!gc_validate_field(d, val, err) || !gc_write_field_value(item, d, val, err)) {
            cJSON_Delete(item);
            cJSON_Delete(root);
            gc_hint(err.empty() ? L"初始化新条目失败" : err);
            return;
        }
    }
    cJSON_AddItemToObject(section, u8.c_str(), item);
    char* printed = cJSON_PrintUnformatted(root);
    cJSON_Delete(root);
    if (!printed) {
        gc_hint(L"配置序列化失败");
        return;
    }
    g_gc_d_work = printed;
    free(printed);
    gc_sel_ref(grp) = u8;
    g_gc_d_scroll = 0;
    gc_load_page_fields(sec);
    gc_layout(g_gc_dlg);
    gc_hint(L"已新增条目「" + name + L"」（点「保存详细配置」落盘）");
}

void gc_del_dynamic_item(int sec) {
    int grp = sec == kGCDSRelay ? CFG_G_RELAY_ITEM
                                : (sec == kGCDSBoard ? CFG_G_BOARD_ITEM : CFG_G_SSH_ITEM);
    const GCSchemaGroupRow* g = gc_group_row(grp);
    if (!g) return;
    std::string& cur = gc_sel_ref(grp);
    if (cur.empty()) {
        gc_hint(L"当前没有选中的条目");
        return;
    }
    if (g_gc_d_work.empty()) {
        gc_hint(L"无配置底稿，请先点「刷新」");
        return;
    }
    cJSON* root = cJSON_Parse(g_gc_d_work.c_str());
    if (!root) {
        gc_hint(L"配置底稿 JSON 解析失败");
        return;
    }
    cJSON* section = cJSON_GetObjectItemCaseSensitive(root, g->section);
    std::wstring gone = from_utf8(cur);
    if (!cJSON_IsObject(section) || !cJSON_GetObjectItemCaseSensitive(section, cur.c_str())) {
        cJSON_Delete(root);
        gc_hint(L"当前条目不存在");
        return;
    }
    cJSON_DeleteItemFromObjectCaseSensitive(section, cur.c_str());
    std::string next;
    for (cJSON* c = section->child; c; c = c->next)
        if (c->string && c->string[0] && cJSON_IsObject(c)) {
            next = c->string;
            break;
        }
    char* printed = cJSON_PrintUnformatted(root);
    cJSON_Delete(root);
    if (!printed) {
        gc_hint(L"配置序列化失败");
        return;
    }
    g_gc_d_work = printed;
    free(printed);
    cur = next;
    g_gc_d_scroll = 0;
    gc_load_page_fields(sec);
    gc_layout(g_gc_dlg);
    gc_hint(L"已删除条目「" + gone + L"」（点「保存详细配置」落盘）");
}

void gc_dynamic_select_changed(int sec, const std::wstring& name) {
    int grp = sec == kGCDSRelay ? CFG_G_RELAY_ITEM
                                : (sec == kGCDSBoard ? CFG_G_BOARD_ITEM : CFG_G_SSH_ITEM);
    std::string u8 = to_utf8(name);
    if (u8.empty() || u8 == gc_sel_ref(grp)) return;
    std::string old = gc_sel_ref(grp);
    if (!gc_store_current_page()) {
        for (size_t i = 0; i < g_gc_defs.size() && i < g_gc_d_fld.size(); ++i)
            if (g_gc_defs[i].sec == sec && g_gc_defs[i].kind == kGCDKItemCombo)
                gc_combo_set(g_gc_d_fld[i].ctl, from_utf8(old));
        return;
    }
    cJSON* root = cJSON_Parse(g_gc_d_work.c_str());
    if (!root) return;
    cJSON* item = gc_item_node(root, grp, u8, false);
    cJSON_Delete(root);
    if (!item) {
        gc_hint(L"目标条目不存在，已刷新");
        gc_load_page_fields(sec);
        return;
    }
    gc_sel_ref(grp) = u8;
    g_gc_d_scroll = 0;
    gc_load_page_fields(sec);
    gc_layout(g_gc_dlg);
    gc_hint(L"已切换条目「" + name + L"」");
}

void gc_save(bool raw_only) {
    if (!g_gc_dlg || !g_gc_loaded) return;
    if (raw_only && !g_gc_raw_revealed) {
        gc_hint(L"敏感值仍遮罩：请先勾选「显示敏感值」再编辑/保存原文");
        return;
    }
    GlobalFields f;
    if (!raw_only) gc_collect(&f);
    // L-53 / L-54：基础页字段先本地校验，非法直接拦；buffer_size=0 明确提示将被忽略。
    if (!raw_only) {
        if (!gc_valid_cidr24(f.board_cidr)) {
            gc_hint(L"板网段非法：需 a.b.c.0/24（例如 10.168.21.0/24）");
            return;
        }
        if (!gc_valid_ipv4(f.board_ip)) {
            gc_hint(L"板侧 IP 非法：需 IPv4");
            return;
        }
        if (!gc_valid_ipv4(f.agent_ip)) {
            gc_hint(L"Agent 侧 IP 非法：需 IPv4 或空");
            return;
        }
        long long hp = 0, ip = 0, buf = 0;
        if (!gc_parse_int_strict(f.http_port, hp) || hp < 1 || hp > 65535) {
            gc_hint(L"HTTP 端口非法：需 1–65535");
            return;
        }
        if (!gc_parse_int_strict(f.inb_port, ip) || ip < 1 || ip > 65535) {
            gc_hint(L"入站 SSH 端口非法：需 1–65535");
            return;
        }
        if (svc_trim(f.buffer_size).empty()) {
            buf = 0;
        } else if (!gc_parse_int_strict(f.buffer_size, buf) || buf < 0 || buf > 1073741824) {
            gc_hint(L"日志缓冲非法：需 65536–1073741824（0 保持原值）");
            return;
        } else if (buf > 0 && buf < 65536) {
            gc_hint(L"日志缓冲过小（<" + std::to_wstring(65536) + L"），未保存；请填 ≥65536 或 0 保持原值");
            return;
        }
        if (buf == 0) {
            gc_hint(L"日志缓冲为 0 或留空将保持原值；其它项继续保存…");
        }
        f.http_port = std::to_wstring(hp);
        f.inb_port = std::to_wstring(ip);
        f.buffer_size = std::to_wstring(buf);
    }
    // 保存基础配置时，编辑框里是「已遮罩」的 JSON（******），直接当底稿写回会把
    // ssh.*.password / target_password / web.token 全部覆盖成星号，且热加载后不可逆。
    // 未勾选「显示敏感值」时一律用加载/刷新时缓存的真实原文，只有展开过才读编辑框。
    std::wstring raw;
    if (raw_only || g_gc_raw_revealed || g_gc_raw_actual.empty())
        raw = gc_edit_text(g_gc_raw);
    else
        raw = from_utf8(g_gc_raw_actual);
    if (raw.empty()) {
        gc_hint(L"JSON 原文为空，未保存");
        return;
    }
    if (!raw_only && !g_gc_raw_revealed && raw.find(L"******") != std::wstring::npos) {
        gc_hint(L"底稿仍含遮罩占位，已阻止写回；请点「刷新」后重试");
        return;
    }
    gc_set_busy(true);
    if (raw_only)
        gc_hint(L"正在保存 JSON 原文…");
    else if (_wtoi(f.buffer_size.c_str()) != 0)
        gc_hint(L"正在保存基础配置…");
    else
        gc_hint(L"正在保存基础配置（日志缓冲保持原值）…");
    start_gc_job(g_main, g.host_sel, raw_only ? 2 : 1, f, raw);
}

LRESULT CALLBACK gc_dlg_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // 与通道对话框同一套主题跟随
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE: {
            g_gc_dlg = h;
            HINSTANCE inst = ((LPCREATESTRUCTW)lp)->hInstance;
            int dpi = g.dpi ? g.dpi : 96;
            HFONT font = g_font ? g_font : make_font(dpi, 9, false);
            g_gc_tab = CreateWindowExW(0, WC_TABCONTROLW, L"",
                                       WS_CHILD | WS_VISIBLE | WS_TABSTOP,
                                       0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_TAB, inst,
                                       nullptr);
            SendMessageW(g_gc_tab, WM_SETFONT, (WPARAM)font, TRUE);
            {
                const wchar_t* names[3] = {L"基础配置", L"详细配置", L"原始 JSON"};
                for (int i = 0; i < 3; ++i) {
                    TCITEMW ti{};
                    ti.mask = TCIF_TEXT;
                    ti.pszText = (LPWSTR)names[i];
                    SendMessageW(g_gc_tab, TCM_INSERTITEMW, (WPARAM)i, (LPARAM)&ti);
                }
            }
            ui_bridge_set_id(g_gc_tab, "cfg.tabs");
            auto mk_lbl = [&](int i) {
                g_gc_lbl[i] = CreateWindowExW(0, L"STATIC", kGCLabel[i],
                                               WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0, 0, h,
                                               nullptr, inst, nullptr);
                SendMessageW(g_gc_lbl[i], WM_SETFONT, (WPARAM)font, TRUE);
                char lid[48] = {0};
                std::snprintf(lid, sizeof(lid), "lbl.cfg.%d", i);
                ui_bridge_set_id(g_gc_lbl[i], lid);
            };
            auto mk_edit = [&](int i, DWORD extra) {
                g_gc_ctl[i] = CreateWindowExW(0, L"EDIT", L"",
                                               WS_CHILD | WS_VISIBLE | WS_TABSTOP |
                                                   ES_AUTOHSCROLL | WS_BORDER | extra,
                                               0, 0, 0, 0, h, (HMENU)(UINT_PTR)kGCId[i], inst,
                                               nullptr);
                SendMessageW(g_gc_ctl[i], WM_SETFONT, (WPARAM)font, TRUE);
                ui_bridge_set_id(g_gc_ctl[i], kGCBridge[i]);
            };
            auto mk_check = [&](int i, const wchar_t* text) {
                g_gc_ctl[i] = CreateWindowExW(0, L"BUTTON", text,
                                               WS_CHILD | WS_VISIBLE | WS_TABSTOP |
                                                   BS_AUTOCHECKBOX,
                                               0, 0, 0, 0, h, (HMENU)(UINT_PTR)kGCId[i], inst,
                                               nullptr);
                SendMessageW(g_gc_ctl[i], WM_SETFONT, (WPARAM)font, TRUE);
                ui_bridge_set_id(g_gc_ctl[i], kGCBridge[i]);
            };

            for (int i = 0; i < kGCRowCount; ++i) mk_lbl(i);
            mk_edit(kGCAlias, 0);
            mk_edit(kGCHttp, 0);
            mk_edit(kGCWork, 0);
            mk_edit(kGCLog, 0);
            mk_edit(kGCUser, 0);
            /* 默认板登录密码也按密码框掩码；GetWindowText 仍取真实值。 */
            mk_edit(kGCPass, ES_PASSWORD);
            mk_edit(kGCBuffer, 0);
            mk_check(kGCLogEn, L"写磁盘日志");
            mk_edit(kGCInbPort, 0);
            mk_check(kGCInbEn, L"启用共享入站 SSH");
            mk_edit(kGCCidr, 0);
            mk_check(kGCAutoDisc, L"自动发现串口");
            mk_edit(kGCBoardIP, 0);
            mk_check(kGCAutoFollow, L"会话自动跟随有输出");
            mk_edit(kGCAgentIP, 0);
            auto cue = [&](int i, const wchar_t* s) {
                if (g_gc_ctl[i])
                    SendMessageW(g_gc_ctl[i], EM_SETCUEBANNER, TRUE, (LPARAM)s);
            };
            cue(kGCAlias, L"默认：ssh-bridge v5");
            cue(kGCHttp, L"默认：18081");
            cue(kGCWork, L"空 = 程序旁 work/");
            cue(kGCLog, L"空 = 程序旁 logs/");
            cue(kGCUser, L"默认：root");
            cue(kGCPass, L"默认：空");
            cue(kGCBuffer, L"默认：1048576");
            cue(kGCInbPort, L"默认：2223");
            cue(kGCCidr, L"空 = 自动检测 /24");
            cue(kGCBoardIP, L"空 = 自动选择");
            cue(kGCAgentIP, L"空 = 自动选择");

            // S71：三条长路径分成三行只读框，配置 / 工作 / 日志各占一行；
            //       每行约 830px，可容纳当前 50–70 字符的绝对路径，不再截尾。
            g_gc_resolved = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                            WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_MULTILINE |
                                                ES_READONLY | ES_AUTOVSCROLL,
                                            0, 0, 0, 0, h, nullptr, inst, nullptr);
            SendMessageW(g_gc_resolved, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_resolved, "cfg.resolved");

            g_gc_cred_lbl = CreateWindowExW(
                0, L"STATIC",
                L"登录账号候选（每行一条：用户名:密码；靠前优先；板卡自带账密失败后按此列表尝试）",
                WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0, 0, h, nullptr, inst, nullptr);
            SendMessageW(g_gc_cred_lbl, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_cred_lbl, "cfg.credentials_label");
            g_gc_cred = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                        WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_MULTILINE |
                                            ES_AUTOVSCROLL | ES_WANTRETURN | WS_VSCROLL,
                                        0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_CRED, inst,
                                        nullptr);
            SendMessageW(g_gc_cred, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_cred, "edit.cfg.credentials");

            HWND raw_lbl = CreateWindowExW(0, L"STATIC",
                                           L"高级：配置文件原文（JSON；敏感值默认遮罩）",
                                           WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0, 0, h,
                                           nullptr, inst, nullptr);
            SendMessageW(raw_lbl, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(raw_lbl, "cfg.raw_label");
            g_gc_raw_lbl = raw_lbl;
            g_gc_reveal = CreateWindowExW(0, L"BUTTON", L"显示敏感值",
                                          WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_AUTOCHECKBOX,
                                          0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_REVEAL, inst,
                                          nullptr);
            SendMessageW(g_gc_reveal, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_reveal, "check.cfg.reveal_raw");

            // S71：去掉横向滚动，长行自动换行；JSON 原文不再需要左右拖动才能读。
            g_gc_raw = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                        WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_MULTILINE |
                                            ES_AUTOVSCROLL | WS_VSCROLL | ES_WANTRETURN |
                                            ES_READONLY,
                                        0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_RAW, inst,
                                        nullptr);
            SendMessageW(g_gc_raw, WM_SETFONT, (WPARAM)make_mono_font(dpi, 9, false), TRUE);
            SendMessageW(g_gc_raw, EM_SETLIMITTEXT, 2 * 1024 * 1024, 0);
            ui_bridge_set_id(g_gc_raw, "edit.cfg.raw");

            g_gc_detail_lbl = CreateWindowExW(
                0, L"STATIC",
                L"详细配置 · 当前分区：本机与默认（改完点「保存详细配置」，仅写回本分区字段）",
                WS_CHILD | SS_LEFT, 0, 0, 0, 0, h, nullptr, inst, nullptr);
            SendMessageW(g_gc_detail_lbl, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_detail_lbl, "cfg.detail_label");
            g_gc_detail = nullptr;

            g_gc_d_sections = CreateWindowExW(
                WS_EX_CLIENTEDGE, L"LISTBOX", L"",
                WS_CHILD | WS_TABSTOP | WS_VSCROLL | WS_BORDER | LBS_NOTIFY,
                0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_D_SECTIONS, inst, nullptr);
            SendMessageW(g_gc_d_sections, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_d_sections, "list.cfg.detail.sections");
            // v5 已无旧版 powershell/telnet/relay_devices 配置段，隐藏“兼容字段”空分区。
            for (int si = 0; si < kGCDSCompat; ++si)
                SendMessageW(g_gc_d_sections, LB_ADDSTRING, 0, (LPARAM)kGCDSecName[si]);
            SendMessageW(g_gc_d_sections, LB_SETCURSEL, 0, 0);
            g_gc_d_sec = 0;

            if (g_gc_defs.empty()) gc_build_defs();
            g_gc_d_fld.assign(g_gc_defs.size(), GCDFieldHwnd{});
            for (size_t fi = 0; fi < g_gc_defs.size(); ++fi) {
                const GCDFieldDef& d = g_gc_defs[fi];
                UINT cid = (UINT)(IDC_GC_D_FIELD0 + fi);
                if (d.kind == kGCDKHint) {
                    g_gc_d_fld[fi].ctl = CreateWindowExW(
                        0, L"STATIC", d.label.c_str(), WS_CHILD | SS_LEFT, 0, 0, 0, 0, h,
                        nullptr, inst, nullptr);
                    SendMessageW(g_gc_d_fld[fi].ctl, WM_SETFONT, (WPARAM)font, TRUE);
                    ui_bridge_set_id(g_gc_d_fld[fi].ctl, d.bridge.c_str());
                    continue;
                }
                if (d.kind == kGCDKCheck) {
                    g_gc_d_fld[fi].ctl = CreateWindowExW(
                        0, L"BUTTON", d.label.c_str(),
                        WS_CHILD | WS_TABSTOP | BS_AUTOCHECKBOX, 0, 0, 0, 0, h,
                        (HMENU)(UINT_PTR)cid, inst, nullptr);
                    SendMessageW(g_gc_d_fld[fi].ctl, WM_SETFONT, (WPARAM)font, TRUE);
                    ui_bridge_set_id(g_gc_d_fld[fi].ctl, d.bridge.c_str());
                    continue;
                }
                if (d.kind == kGCDKItemAdd || d.kind == kGCDKItemDel) {
                    DWORD bstyle = BS_PUSHBUTTON | WS_CHILD | WS_TABSTOP;
                    if (d.kind == kGCDKItemAdd) bstyle |= BS_DEFPUSHBUTTON;
                    g_gc_d_fld[fi].ctl = CreateWindowExW(
                        0, L"BUTTON", d.label.c_str(), bstyle, 0, 0, 0, 0, h,
                        (HMENU)(UINT_PTR)cid, inst, nullptr);
                    SendMessageW(g_gc_d_fld[fi].ctl, WM_SETFONT, (WPARAM)font, TRUE);
                    ui_bridge_set_id(g_gc_d_fld[fi].ctl, d.bridge.c_str());
                    continue;
                }
                g_gc_d_fld[fi].lbl = CreateWindowExW(0, L"STATIC", d.label.c_str(),
                                                       WS_CHILD | SS_LEFT, 0, 0, 0, 0, h,
                                                       nullptr, inst, nullptr);
                SendMessageW(g_gc_d_fld[fi].lbl, WM_SETFONT, (WPARAM)font, TRUE);
                {
                    char lid[120];
                    const char* dot = strchr(d.bridge.c_str(), '.');
                    snprintf(lid, sizeof(lid), "lbl.%s", dot ? dot + 1 : d.bridge.c_str());
                    ui_bridge_set_id(g_gc_d_fld[fi].lbl, lid);
                }
                if (d.kind == kGCDKCombo || d.kind == kGCDKComboEdit || d.kind == kGCDKItemCombo) {
                    DWORD cstyle = WS_CHILD | WS_TABSTOP | WS_VSCROLL;
                    if (d.kind == kGCDKComboEdit)
                        cstyle |= CBS_DROPDOWN;
                    else
                        cstyle |= CBS_DROPDOWNLIST;
                    int ch = MulDiv(200, dpi, 96);
                    g_gc_d_fld[fi].ctl = CreateWindowExW(
                        0, L"COMBOBOX", L"", cstyle, 0, 0, 160, ch, h,
                        (HMENU)(UINT_PTR)cid, inst, nullptr);
                    SendMessageW(g_gc_d_fld[fi].ctl, WM_SETFONT, (WPARAM)font, TRUE);
                    if (d.kind != kGCDKItemCombo && !d.options.empty()) {
                        std::string opts = d.options;
                        size_t p = 0;
                        while (p <= opts.size()) {
                            size_t e = opts.find('|', p);
                            std::string it = opts.substr(
                                p, e == std::string::npos ? std::string::npos : e - p);
                            if (!it.empty()) {
                                std::wstring w = from_utf8(it);
                                SendMessageW(g_gc_d_fld[fi].ctl, CB_ADDSTRING, 0,
                                             (LPARAM)w.c_str());
                            }
                            if (e == std::string::npos) break;
                            p = e + 1;
                        }
                    }
                    ui_bridge_set_id(g_gc_d_fld[fi].ctl, d.bridge.c_str());
                    continue;
                }
                DWORD estyle = WS_CHILD | WS_TABSTOP | WS_BORDER | ES_AUTOHSCROLL;
                if (d.kind == kGCDKPass) estyle |= ES_PASSWORD;
                bool multiline = (d.kind == kGCDKMulti || d.kind == kGCDKJson);
                if (multiline) {
                    estyle = WS_CHILD | WS_TABSTOP | WS_BORDER | ES_MULTILINE |
                             ES_AUTOVSCROLL | WS_VSCROLL | ES_WANTRETURN;
                }
                g_gc_d_fld[fi].ctl = CreateWindowExW(
                    WS_EX_CLIENTEDGE, L"EDIT", L"", estyle, 0, 0, 0, 0, h,
                    (HMENU)(UINT_PTR)cid, inst, nullptr);
                SendMessageW(g_gc_d_fld[fi].ctl, WM_SETFONT,
                             (WPARAM)(d.kind == kGCDKJson ? make_mono_font(dpi, 9, false)
                                                          : font),
                             TRUE);
                if (multiline || d.kind == kGCDKItemNew ||
                    d.type == CFG_T_CREDS)
                    SendMessageW(g_gc_d_fld[fi].ctl, EM_SETLIMITTEXT, 2 * 1024 * 1024, 0);
                ui_bridge_set_id(g_gc_d_fld[fi].ctl, d.bridge.c_str());
            }

            g_gc_d_save = CreateWindowExW(0, L"BUTTON", L"保存详细配置",
                                          WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                          (HMENU)(UINT_PTR)IDC_GC_D_SAVE, inst, nullptr);
            SendMessageW(g_gc_d_save, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_d_save, "btn.cfg.d.save");

            g_gc_d_basic = CreateWindowExW(0, L"BUTTON", L"基础配置",
                                           WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                           (HMENU)(UINT_PTR)IDC_GC_D_BASIC, inst, nullptr);
            g_gc_d_raw = CreateWindowExW(0, L"BUTTON", L"原始 JSON",
                                         WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                         (HMENU)(UINT_PTR)IDC_GC_D_RAW, inst, nullptr);
            g_gc_d_files = CreateWindowExW(0, L"BUTTON", L"文件服务",
                                           WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                           (HMENU)(UINT_PTR)IDC_GC_D_FILES, inst, nullptr);
            g_gc_d_net = CreateWindowExW(0, L"BUTTON", L"网络转发",
                                         WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                         (HMENU)(UINT_PTR)IDC_GC_D_NET, inst, nullptr);
            g_gc_d_ctl = CreateWindowExW(0, L"BUTTON", L"继电器",
                                         WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                         (HMENU)(UINT_PTR)IDC_GC_D_CTL, inst, nullptr);
            for (HWND b : {g_gc_d_basic, g_gc_d_raw, g_gc_d_files, g_gc_d_net, g_gc_d_ctl})
                if (b) SendMessageW(b, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_d_basic, "btn.cfg.tab.basic");
            ui_bridge_set_id(g_gc_d_raw, "btn.cfg.tab.raw");
            ui_bridge_set_id(g_gc_d_files, "btn.cfg.open.files");
            ui_bridge_set_id(g_gc_d_net, "btn.cfg.open.net");
            ui_bridge_set_id(g_gc_d_ctl, "btn.cfg.open.ctl");

            g_gc_hint = CreateWindowExW(0, L"STATIC", L"读取中…", WS_CHILD | WS_VISIBLE | SS_LEFT |
                                                                              SS_ENDELLIPSIS,
                                         0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_HINT, inst,
                                         nullptr);
            SendMessageW(g_gc_hint, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_hint, "cfg.hint");

            g_gc_refresh = CreateWindowExW(0, L"BUTTON", L"刷新", WS_CHILD | WS_VISIBLE | WS_TABSTOP,
                                            0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_REFRESH, inst,
                                            nullptr);
            g_gc_save = CreateWindowExW(0, L"BUTTON", L"保存基础配置",
                                          WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_DEFPUSHBUTTON,
                                          0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_SAVE, inst,
                                          nullptr);
            g_gc_save_raw = CreateWindowExW(0, L"BUTTON", L"保存原文",
                                              WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h,
                                              (HMENU)(UINT_PTR)IDC_GC_SAVE_RAW, inst, nullptr);
            g_gc_close = CreateWindowExW(0, L"BUTTON", L"关闭", WS_CHILD | WS_VISIBLE | WS_TABSTOP,
                                          0, 0, 0, 0, h, (HMENU)(UINT_PTR)IDC_GC_CLOSE, inst,
                                          nullptr);
            for (HWND b : {g_gc_refresh, g_gc_save, g_gc_save_raw, g_gc_close})
                if (b) SendMessageW(b, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_gc_refresh, "btn.cfg.refresh");
            ui_bridge_set_id(g_gc_save, "btn.cfg.save");
            ui_bridge_set_id(g_gc_save_raw, "btn.cfg.save_raw");
            ui_bridge_set_id(g_gc_close, "btn.cfg.close");
            (void)raw_lbl;
            ui_bridge_set_id(h, "dlg.global_cfg");
            ui_bridge_attach_window(h);
            gc_layout(h);
            gc_show_tab(0);
            gc_set_busy(true);
            return 0;
        }
        case WM_SIZE:
            gc_layout(h);
            return 0;
        case WM_NCHITTEST: {
            // S90：标题栏 × 点了不关窗。这里显式把右上角判成 HTCLOSE，
            // 并在下面直接接 WM_NCLBUTTONDOWN / SC_CLOSE，不再指望 DefWindowProc 兜底。
            LRESULT hit = DefWindowProcW(h, msg, wp, lp);
            if (hit == HTCLOSE) return HTCLOSE;
            POINT pt{(int)(short)LOWORD(lp), (int)(short)HIWORD(lp)};
            RECT rc{};
            GetWindowRect(h, &rc);
            int dpi = g.dpi ? g.dpi : 96;
            int bw = MulDiv(48, dpi, 96), bh = MulDiv(34, dpi, 96);
            if (pt.x >= rc.right - bw && pt.x < rc.right && pt.y >= rc.top && pt.y < rc.top + bh)
                return HTCLOSE;
            return hit;
        }
        case WM_NCLBUTTONDOWN:
            if (wp == HTCLOSE) {
                PostMessageW(h, WM_CLOSE, 0, 0);
                return 0;
            }
            break;
        case WM_SYSCOMMAND:
            if ((wp & 0xFFF0) == SC_CLOSE) {
                DestroyWindow(h);
                return 0;
            }
            break;
        case WM_NOTIFY: {
            NMHDR* nh = (NMHDR*)lp;
            if (nh && nh->hwndFrom == g_gc_tab && nh->code == TCN_SELCHANGE) {
                int ntab = (int)SendMessageW(g_gc_tab, TCM_GETCURSEL, 0, 0);
                if (g_gc_tabsel == 1 && ntab != 1 && g_gc_loaded) {
                    if (!gc_store_current_page()) {
                        SendMessageW(g_gc_tab, TCM_SETCURSEL, 1, 0);
                        return 0;
                    }
                }
                gc_show_tab(ntab);
                return 0;
            }
            return 0;
        }
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            UINT code = HIWORD(wp);
            if (id == IDC_GC_D_SECTIONS && code == LBN_SELCHANGE) {
                int sel = (int)SendMessageW(g_gc_d_sections, LB_GETCURSEL, 0, 0);
                if (sel >= 0) {
                    if (sel == g_gc_d_sec) return 0;
                    if (g_gc_loaded && !gc_store_current_page()) {
                        SendMessageW(g_gc_d_sections, LB_SETCURSEL, (WPARAM)g_gc_d_sec, 0);
                        return 0;
                    }
                    gc_show_detail_sec(sel);
                    // S103-BUG-18：切换分区后不保留上一分区的校验提示。
                    gc_hint(L"");
                    if (g_gc_dlg) gc_layout(g_gc_dlg);
                }
                return 0;
            }
            if (id >= IDC_GC_D_FIELD0 && id < IDC_GC_D_FIELD0 + (UINT)g_gc_defs.size()) {
                size_t fi = (size_t)(id - IDC_GC_D_FIELD0);
                if (fi < g_gc_defs.size() && fi < g_gc_d_fld.size()) {
                    const GCDFieldDef& d = g_gc_defs[fi];
                    // S103-BUG-18：用户修改字段后清掉上一次的校验错误，避免旧提示误导。
                    if (code == EN_CHANGE || code == CBN_SELCHANGE) gc_hint(L"");
                    if (d.kind == kGCDKItemCombo && code == CBN_SELCHANGE) {
                        std::wstring nm = gc_combo_get(g_gc_d_fld[fi].ctl);
                        gc_dynamic_select_changed(d.sec, nm);
                    } else if (d.kind == kGCDKItemAdd && code == BN_CLICKED) {
                        gc_add_dynamic_item(d.sec);
                    } else if (d.kind == kGCDKItemDel && code == BN_CLICKED) {
                        gc_del_dynamic_item(d.sec);
                    }
                }
                return 0;
            }
            if (id == IDC_GC_D_SAVE) {
                gc_save_detail();
                return 0;
            }
            if (id == IDC_GC_D_BASIC) {
                gc_show_tab(0);
                return 0;
            }
            if (id == IDC_GC_D_RAW) {
                gc_show_tab(2);
                return 0;
            }
            if (id == IDC_GC_D_FILES || id == IDC_GC_D_NET || id == IDC_GC_D_CTL) {
                int group = (id == IDC_GC_D_FILES) ? 1 : (id == IDC_GC_D_NET ? 2 : 0);
                HWND main = g_main;
                DestroyWindow(h);
                ctl_open_group(main, group, 0);
                return 0;
            }
            if (id == IDC_GC_SAVE || id == IDOK) {
                if (g_gc_tabsel == 1) {
                    gc_save_detail();
                    return 0;
                }
                gc_save(false);
                return 0;
            }
            if (id == IDC_GC_SAVE_RAW) {
                gc_save(true);
                return 0;
            }
            if (id == IDC_GC_REFRESH) {
                g_gc_loaded = false;
                gc_set_busy(true);
                gc_hint(L"读取中…");
                start_gc_job(g_main, g.host_sel, 0, GlobalFields(), L"");
                return 0;
            }
            if (id == IDC_GC_REVEAL) {
                bool on = g_gc_reveal &&
                          SendMessageW(g_gc_reveal, BM_GETCHECK, 0, 0) == BST_CHECKED;
                if (on) {
                    g_gc_raw_revealed = true;
                    if (g_gc_raw) {
                        SetWindowTextW(g_gc_raw,
                                       from_utf8(gc_crlf_text(g_gc_raw_actual)).c_str());
                        SendMessageW(g_gc_raw, EM_SETREADONLY, FALSE, 0);
                    }
                    if (g_gc_save_raw) EnableWindow(g_gc_save_raw, g_gc_loaded ? TRUE : FALSE);
                    gc_hint(L"敏感值已显示；确认后再编辑/保存原文");
                } else {
                    g_gc_raw_revealed = false;
                    if (g_gc_raw) {
                        SetWindowTextW(g_gc_raw, from_utf8(gc_mask_json(g_gc_raw_actual)).c_str());
                        SendMessageW(g_gc_raw, EM_SETREADONLY, TRUE, 0);
                    }
                    if (g_gc_save_raw) EnableWindow(g_gc_save_raw, FALSE);
                    gc_hint(L"敏感值已重新遮罩；未保存的修改已丢弃");
                }
                return 0;
            }
            if (id == IDC_GC_CLOSE || id == IDCANCEL || id == IDCLOSE) {
                DestroyWindow(h);
                return 0;
            }
            return 0;
        }
        case WM_KEYDOWN:
            if (wp == VK_ESCAPE) {
                DestroyWindow(h);
                return 0;
            }
            return 0;
        case WM_NCPAINT: {
            LRESULT r = DefWindowProcW(h, msg, wp, lp);
            if (g_gc_tabsel == 1 && g_gc_d_scroll_max > 0)
                sb3::theme::paint_scroll_nc(h, false);
            return r;
        }
        case WM_NCACTIVATE: {
            LRESULT r = DefWindowProcW(h, msg, wp, lp);
            if (g_gc_tabsel == 1 && g_gc_d_scroll_max > 0)
                sb3::theme::paint_scroll_nc(h, false);
            return r;
        }
        case WM_VSCROLL: {
            if (g_gc_tabsel != 1 || !g_gc_dlg) break;
            SCROLLINFO si{};
            si.cbSize = sizeof(si);
            si.fMask = SIF_ALL | SIF_TRACKPOS;
            GetScrollInfo(h, SB_VERT, &si);
            int pos = g_gc_d_scroll;
            int line = MulDiv(32, g.dpi ? g.dpi : 96, 96);
            int page = (int)(si.nPage ? si.nPage : 100);
            switch (LOWORD(wp)) {
                case SB_LINEUP: pos -= line; break;
                case SB_LINEDOWN: pos += line; break;
                case SB_PAGEUP: pos -= page; break;
                case SB_PAGEDOWN: pos += page; break;
                case SB_TOP: pos = 0; break;
                case SB_BOTTOM: pos = g_gc_d_scroll_max; break;
                case SB_THUMBTRACK:
                case SB_THUMBPOSITION: pos = si.nTrackPos; break;
                default: break;
            }
            if (pos < 0) pos = 0;
            if (pos > g_gc_d_scroll_max) pos = g_gc_d_scroll_max;
            if (pos != g_gc_d_scroll) {
                g_gc_d_scroll = pos;
                gc_layout(h);
                UpdateWindow(h);
            }
            return 0;
        }
        case kMsgGcEnsureVisible:
            gc_ensure_visible((HWND)wp);
            return 0;
        case WM_MOUSEWHEEL: {
            if (g_gc_tabsel != 1 || g_gc_d_scroll_max <= 0) break;
            int delta = GET_WHEEL_DELTA_WPARAM(wp);
            int step = MulDiv(60, g.dpi ? g.dpi : 96, 96) * delta / WHEEL_DELTA;
            int pos = g_gc_d_scroll - step;
            if (pos < 0) pos = 0;
            if (pos > g_gc_d_scroll_max) pos = g_gc_d_scroll_max;
            if (pos != g_gc_d_scroll) {
                g_gc_d_scroll = pos;
                gc_layout(h);
                UpdateWindow(h);
            }
            return 0;
        }
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            g_gc_dlg = nullptr;
            g_gc_raw = nullptr;
            g_gc_raw_lbl = nullptr;
            g_gc_reveal = nullptr;
            g_gc_raw_revealed = false;
            g_gc_raw_actual.clear();
            g_gc_cred = nullptr;
            g_gc_cred_lbl = nullptr;
            g_gc_hint = nullptr;
            g_gc_resolved = nullptr;
            g_gc_save = nullptr;
            g_gc_save_raw = nullptr;
            g_gc_refresh = nullptr;
            g_gc_close = nullptr;
            g_gc_tab = nullptr;
            g_gc_detail_lbl = nullptr;
            g_gc_detail = nullptr;
            g_gc_d_sections = nullptr;
            g_gc_d_save = nullptr;
            g_gc_d_basic = nullptr;
            g_gc_d_raw = nullptr;
            g_gc_d_files = nullptr;
            g_gc_d_net = nullptr;
            g_gc_d_ctl = nullptr;
            g_gc_tabsel = 0;
            g_gc_d_sec = 0;
            g_gc_detail_chars = 0;
            g_gc_loaded = false;
            for (int i = 0; i < kGCRowCount; ++i) {
                g_gc_lbl[i] = nullptr;
                g_gc_ctl[i] = nullptr;
            }
            g_gc_d_fld.clear();
            g_gc_d_scroll = 0;
            g_gc_d_scroll_max = 0;
            g_gc_d_work.clear();
            g_gc_sel_relay.clear();
            g_gc_sel_board.clear();
            g_gc_sel_ssh.clear();
            return 0;
        case WM_CTLCOLORSTATIC:
            SetBkMode((HDC)wp, TRANSPARENT);
            SetTextColor((HDC)wp, RGB(56, 56, 56));
            return (LRESULT)GetSysColorBrush(COLOR_BTNFACE);
        default:
            break;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void global_cfg_dialog_open(HWND owner) {
    if (g_gc_dlg) {
        SetForegroundWindow(g_gc_dlg);
        return;
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(860, dpi, 96), hgt = MulDiv(960, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hgt, &x, &y, 8);
    g_gc_loaded = false;
    g_gc_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kGCfgDlgClass, L"配置中心 · 基础 / 详细 / 原始 JSON",
                               WS_POPUP | WS_CAPTION | WS_SYSMENU | WS_THICKFRAME | WS_MAXIMIZEBOX |
                                   WS_VSCROLL,
                               x, y, w, hgt, owner,
                               nullptr, GetModuleHandleW(nullptr), nullptr);
    if (!g_gc_dlg) return;
    sb3::theme::attach(g_gc_dlg);
    ShowWindow(g_gc_dlg, SW_SHOW);
    UpdateWindow(g_gc_dlg);
    gc_layout(g_gc_dlg);
    SetForegroundWindow(g_gc_dlg);
    start_gc_job(g_main, g.host_sel, 0, GlobalFields(), L"");
    g.note = L"全局配置：正在读取当前主机来源的 /config/full";
}

