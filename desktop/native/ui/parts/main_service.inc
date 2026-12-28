// S74 模块：main_service.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ======================= S22：服务面面板（继电器 / TFTP / NFS / TCP 转发 / 隧道 / 板卡按钮） =======================
// 只读展示后端真值 + 三个「安全开关」（TFTP 启用/允许写、NFS 启用、TCP 转发启用）。
// 不接 /action：power_on / reboot 会真驱动继电器，用户尚未授权。
const UINT kMsgSvcDone = WM_APP + 0x0801;
const wchar_t kSvcDlgClass[] = L"SB3_ServiceDlg";
const int kSvcSectionMax = 6;

HWND g_svc_dlg = nullptr, g_svc_list = nullptr, g_svc_text = nullptr;
HWND g_svc_refresh = nullptr, g_svc_copy = nullptr, g_svc_open = nullptr, g_svc_close = nullptr;
HWND g_svc_chk1 = nullptr, g_svc_chk2 = nullptr;
int g_svc_sel = 0;
bool g_svc_embedded = false;   // 嵌入控制中心时隐藏左侧分区列表，改由选项卡导航

// 关闭服务面：嵌入态（宿主是控制中心容器 g_ctl_dlg）销毁外层容器，由容器 WM_DESTROY
// 连带销毁本嵌入子页并复位 g_svc_dlg；独立态才直接销毁自身。避免只毁子页而残留空壳容器。
static void svc_close_or_parent(HWND h) {
    if (g_svc_embedded) {
        HWND par = GetParent(h);
        if (par) { DestroyWindow(par); return; }
    }
    DestroyWindow(h);
}
std::string g_svc_body[kSvcSectionMax];
int g_svc_ok[kSvcSectionMax] = {0, 0, 0, 0, 0, 0};
int g_svc_fetches = 0;
int g_svc_posts = 0;
bool g_svc_busy = false;
ULONGLONG g_svc_busy_t = 0;   // S67：最近一次置 busy 的时刻，用于卡死自救
std::wstring g_svc_note;
std::wstring g_svc_board;      // 板卡按钮页本次用的板卡名
std::wstring g_svc_board_note; // 没选中通道时的提示
unsigned long long g_svc_hwnd = 0;  // 面板 HWND（截图/测试要能拿到）
std::wstring g_svc_board_sum;

// S66：继电器配置表单（写 /relays op=set，不触发通断电）
HWND g_svc_r_sel = nullptr, g_svc_r_name = nullptr, g_svc_r_port = nullptr;
HWND g_svc_r_ch = nullptr, g_svc_r_baud = nullptr, g_svc_r_delay = nullptr;
HWND g_svc_r_en = nullptr, g_svc_r_save = nullptr, g_svc_r_load = nullptr;
HWND g_svc_r_test = nullptr, g_svc_r_lport = nullptr, g_svc_r_io = nullptr, g_svc_r_tch = nullptr;
HWND g_svc_r_on = nullptr, g_svc_r_off = nullptr, g_svc_r_del = nullptr;
HWND g_svc_r_lab[7] = {nullptr, nullptr, nullptr, nullptr, nullptr, nullptr, nullptr};
int g_svc_r_saves = 0, g_svc_r_errs = 0, g_svc_r_tests = 0, g_svc_r_dels = 0;
std::string g_svc_tunnel_cfg;

// S68：服务详细参数表单（TFTP / NFS / TCP 转发 / 隧道）
// 11 个通用字段 + 4 个勾选 + 保存/启动/停止；按当前分区动态改标签、显隐。
const int kSvcFieldCount = 11;
const UINT kSvcFieldIds[kSvcFieldCount] = {
    IDC_SVC_F1, IDC_SVC_F2, IDC_SVC_F3, IDC_SVC_F4, IDC_SVC_F5, IDC_SVC_F6,
    IDC_SVC_F7, IDC_SVC_F8, IDC_SVC_F9, IDC_SVC_F10, IDC_SVC_F11};
HWND g_svc_f[kSvcFieldCount] = {};
HWND g_svc_flab[kSvcFieldCount] = {};
HWND g_svc_fchk[4] = {};
HWND g_svc_fsave = nullptr, g_svc_fstart = nullptr, g_svc_fstop = nullptr;
// L-49：勾选 enable 触发异步刷新前，缓存未保存编辑；on_done 后写回
bool g_svc_keep_fields = false;
bool g_svc_keep_note = false;
std::wstring g_svc_keep_val[kSvcFieldCount];

const wchar_t* kSvcNames[kSvcSectionMax] = {L"继电器", L"TFTP 文件服务", L"NFS 共享",
                                            L"TCP 转发", L"隧道（公网映射）", L"板卡按钮"};
const char* kSvcPaths[5] = {"/relays", "/tftp/status", "/nfs/status", "/tcp_forward/status",
                            "/tunnel/status"};

struct SvcJob {
    HWND hwnd = nullptr;
    int host = 0;
    int mode = 0;             // 0 全量刷新 / 1 写 TFTP 启用 / 2 写 TFTP 允许写 / 3 写 NFS 启用 / 4 写 TCP 启用
    int want1 = 0, want2 = 0;
    int ok = 0;
    int code = 0;
    char err[200] = {0};
    std::string body[6];
    std::string board;       // 本次查 /actions 用的板卡名
    std::string board_note;  // 没选中通道时的说明
    std::string board_sum;   // 全部板卡 + 各自按钮数
    std::string post_path;   // mode 5：直接 POST 的路径（/relays）
    std::string post_body;   // mode 5：POST 正文
    std::string post_op;     // mode 5：set / test（只影响提示词）
    std::string resp;        // mode 5：后端返回正文（失败时取 error 显示）
    std::string tunnel_cfg;  // S68：/tunnel/config 原文（详细参数表单用）
    std::wstring relay_name; // mode 5：保存后要选中/回填的继电器名
};

std::wstring svc_line(const std::wstring& k, const std::wstring& v) {
    return k + L"： " + v + L"\r\n";
}

// S66：继电器配置表单 —— 真值灌进控件 / 控件收成 POST 正文（只写配置，不通断电）
void svc_render();
void svc_f_set(int i, const wchar_t* label, const std::wstring& value, bool readonly = false);
void svc_f_chk(int i, const wchar_t* label, bool checked);
void svc_f_hide_all();
void svc_sync();
void svc_relay_port_combo_fill(const std::wstring& want);
void svc_relay_lport_combo_fill(const std::wstring& want);
void svc_relay_tch_fill(int ch, int want);
extern std::vector<std::wstring> g_ports;   // S24 串口枚举缓存（继电器串口下拉共用）
cJSON* svc_relay_root() {
    return g_svc_body[0].empty() ? nullptr : cJSON_Parse(g_svc_body[0].c_str());
}

std::wstring svc_trim(const std::wstring& s) {
    size_t b = s.find_first_not_of(L" \t\r\n");
    if (b == std::wstring::npos) return std::wstring();
    size_t e = s.find_last_not_of(L" \t\r\n");
    return s.substr(b, e - b + 1);
}

std::wstring svc_ctl_text(HWND e) {
    if (!e) return std::wstring();
    wchar_t buf[512]{};
    GetWindowTextW(e, buf, 511);
    return std::wstring(buf);
}

int svc_ctl_int(HWND e, int def) {
    std::wstring s = svc_trim(svc_ctl_text(e));
    if (s.empty()) return def;
    return (int)wcstol(s.c_str(), nullptr, 10);
}

// 把某个继电器的真值灌进表单（want 空 => 用下拉当前项）
void svc_relay_fill(const std::wstring& want_in) {
    if (!g_svc_r_name) return;
    std::wstring want = want_in;
    if (want.empty() && g_svc_r_sel) {
        int idx = (int)SendMessageW(g_svc_r_sel, CB_GETCURSEL, 0, 0);
        if (idx >= 0) {
            wchar_t b[128]{};
            if (SendMessageW(g_svc_r_sel, CB_GETLBTEXT, idx, (LPARAM)b) && b[0] &&
                lstrcmpW(b, L"（无继电器）") != 0)
                want = b;
        }
    }
    cJSON* root = svc_relay_root();
    cJSON* rs = root ? cJSON_GetObjectItemCaseSensitive(root, "relays") : nullptr;
    cJSON* it = nullptr;
    if (cJSON_IsObject(rs) && rs->child) {
        for (cJSON* c = rs->child; c; c = c->next) {
            if (want.empty()) { it = c; break; }
            if (c->string && to_wide(c->string) == want) { it = c; break; }
        }
    }
    std::wstring nm, port, lport;
    int en = 0, ch = 1, baud = 9600, inv = 0, dly = 100;
    if (cJSON_IsObject(it)) {
        cJSON* v = nullptr;
        if (it->string) nm = to_wide(it->string);
        v = cJSON_GetObjectItemCaseSensitive(it, "enable");
        if (cJSON_IsBool(v)) en = cJSON_IsTrue(v) ? 1 : 0;
        v = cJSON_GetObjectItemCaseSensitive(it, "windows_port");
        if (cJSON_IsString(v)) port = to_wide(v->valuestring);
        v = cJSON_GetObjectItemCaseSensitive(it, "linux_port");
        if (cJSON_IsString(v)) lport = to_wide(v->valuestring);
        v = cJSON_GetObjectItemCaseSensitive(it, "relay_channels");
        if (cJSON_IsNumber(v)) ch = v->valueint;
        v = cJSON_GetObjectItemCaseSensitive(it, "baudrate");
        if (cJSON_IsNumber(v)) baud = v->valueint;
        v = cJSON_GetObjectItemCaseSensitive(it, "io_inverted");
        if (cJSON_IsBool(v)) inv = cJSON_IsTrue(v) ? 1 : 0;
        v = cJSON_GetObjectItemCaseSensitive(it, "post_write_delay_ms");
        if (cJSON_IsNumber(v)) dly = v->valueint;
    }
    if (root) cJSON_Delete(root);
    if (nm.empty() && !want.empty()) nm = want;
    SetWindowTextW(g_svc_r_name, nm.c_str());
    svc_relay_port_combo_fill(port);
    wchar_t nb[32]{};
    wsprintfW(nb, L"%d", ch);
    SetWindowTextW(g_svc_r_ch, nb);
    wsprintfW(nb, L"%d", baud);
    SetWindowTextW(g_svc_r_baud, nb);
    wsprintfW(nb, L"%d", dly);
    SetWindowTextW(g_svc_r_delay, nb);
    SendMessageW(g_svc_r_en, BM_SETCHECK, en ? BST_CHECKED : BST_UNCHECKED, 0);
    SendMessageW(g_svc_r_io, BM_SETCHECK, inv ? BST_CHECKED : BST_UNCHECKED, 0);
    svc_relay_lport_combo_fill(lport);
    svc_relay_tch_fill(ch, 1);
}

// 保存成功后把下拉和表单都钉到刚保存的设备，避免回跳到旧设备后误删
void svc_relay_select_name(const std::wstring& nm) {
    if (nm.empty() || !g_svc_r_sel) return;
    int idx = (int)SendMessageW(g_svc_r_sel, CB_FINDSTRINGEXACT, (WPARAM)-1, (LPARAM)nm.c_str());
    if (idx >= 0) SendMessageW(g_svc_r_sel, CB_SETCURSEL, idx, 0);
    svc_relay_fill(nm);
}

// 下拉里列出后端已有的继电器设备
void svc_relay_combo_sync() {
    if (!g_svc_r_sel) return;
    std::wstring cur;
    int idx = (int)SendMessageW(g_svc_r_sel, CB_GETCURSEL, 0, 0);
    if (idx >= 0) {
        wchar_t b[128]{};
        if (SendMessageW(g_svc_r_sel, CB_GETLBTEXT, idx, (LPARAM)b) && b[0]) cur = b;
    }
    SendMessageW(g_svc_r_sel, CB_RESETCONTENT, 0, 0);
    int sel = -1, n = 0;
    cJSON* root = svc_relay_root();
    cJSON* rs = root ? cJSON_GetObjectItemCaseSensitive(root, "relays") : nullptr;
    if (cJSON_IsObject(rs)) {
        for (cJSON* c = rs->child; c; c = c->next) {
            if (!c->string) continue;
            std::wstring nm = to_wide(c->string);
            SendMessageW(g_svc_r_sel, CB_ADDSTRING, 0, (LPARAM)nm.c_str());
            if (nm == cur) sel = n;
            ++n;
        }
    }
    if (root) cJSON_Delete(root);
    if (n == 0) { SendMessageW(g_svc_r_sel, CB_ADDSTRING, 0, (LPARAM)L"（无继电器）"); sel = 0; }
    SendMessageW(g_svc_r_sel, CB_SETCURSEL, sel >= 0 ? sel : 0, 0);
}

// 串口下拉：枚举项文字形如 "COM4（Serial19）"，配置里只存前面的 "COM4"
std::wstring svc_port_strip(const std::wstring& s) {
    size_t p = s.find(L'（');
    if (p == std::wstring::npos) p = s.find(L'(');
    if (p == std::wstring::npos) return svc_trim(s);
    return svc_trim(s.substr(0, p));
}

void svc_relay_port_combo_fill(const std::wstring& want) {
    if (!g_svc_r_port) return;
    std::wstring w = svc_port_strip(want);
    SendMessageW(g_svc_r_port, CB_RESETCONTENT, 0, 0);
    int sel = -1, n = 0;
    for (size_t i = 0; i < g_ports.size(); ++i) {
        std::wstring plain = svc_port_strip(g_ports[i]);   // 只显示 COM4，后端描述会被截断
        if (plain.empty()) continue;
        SendMessageW(g_svc_r_port, CB_ADDSTRING, 0, (LPARAM)plain.c_str());
        if (plain == w) sel = n;
        ++n;
    }
    // 配置里存着、但现在没插着的串口也要能在下拉里选中（否则一保存就被冲成空）
    if (!w.empty() && sel < 0) {
        SendMessageW(g_svc_r_port, CB_ADDSTRING, 0, (LPARAM)w.c_str());
        sel = n;
        ++n;
    }
    if (n == 0) {
        SendMessageW(g_svc_r_port, CB_ADDSTRING, 0, (LPARAM)L"（没枚举到串口）");
        sel = 0;
    }
    SendMessageW(g_svc_r_port, CB_SETCURSEL, sel >= 0 ? sel : 0, 0);
}

void svc_relay_lport_combo_fill(const std::wstring& want) {
    if (!g_svc_r_lport) return;
    std::wstring w = svc_port_strip(want);
    SendMessageW(g_svc_r_lport, CB_RESETCONTENT, 0, 0);
    SendMessageW(g_svc_r_lport, CB_ADDSTRING, 0, (LPARAM)L"（不用）");
    int sel = 0, n = 1;
    for (size_t i = 0; i < g_ports.size(); ++i) {
        std::wstring plain = svc_port_strip(g_ports[i]);
        if (plain.empty()) continue;
        SendMessageW(g_svc_r_lport, CB_ADDSTRING, 0, (LPARAM)plain.c_str());
        if (!w.empty() && plain == w) sel = n;
        ++n;
    }
    if (!w.empty() && sel == 0) {
        SendMessageW(g_svc_r_lport, CB_ADDSTRING, 0, (LPARAM)w.c_str());
        sel = n;
    }
    SendMessageW(g_svc_r_lport, CB_SETCURSEL, sel, 0);
}

// 测试通道下拉：1..通道数，默认选 1
void svc_relay_tch_fill(int ch, int want) {
    if (!g_svc_r_tch) return;
    if (ch < 1) ch = 1;
    SendMessageW(g_svc_r_tch, CB_RESETCONTENT, 0, 0);
    int sel = 0;
    for (int i = 1; i <= ch; ++i) {
        wchar_t b[16]{};
        wsprintfW(b, L"%d", i);
        SendMessageW(g_svc_r_tch, CB_ADDSTRING, 0, (LPARAM)b);
        if (i == want) sel = i - 1;
    }
    SendMessageW(g_svc_r_tch, CB_SETCURSEL, sel, 0);
}
// POST /relays op=delete：删掉当前设备（会弹确认）
void svc_relay_del(HWND h) {
    if (g_svc_busy) return;
    std::wstring nm = svc_trim(svc_ctl_text(g_svc_r_name));
    if (nm.empty()) {
        g_svc_note = L"先在上面的下拉里选一台设备再删";
        svc_render();
        return;
    }
    std::wstring msg = L"删除继电器设备 " + nm + L"？\r\n\r\n板卡上引用它的按钮会失效（要重新绑）。";
    if (MessageBoxW(h, msg.c_str(), L"删除继电器设备", MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2) != IDYES)
        return;
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "op", "delete");
    cJSON_AddStringToObject(body, "name", to_utf8(nm).c_str());
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);
    g_svc_busy = true;
    g_svc_busy_t = GetTickCount64();
    g_svc_note = L"正在删除…";
    svc_render();
    svc_sync();
    SvcJob* j = new SvcJob();
    j->hwnd = h;
    j->host = g.host_sel;
    j->mode = 5;
    j->post_path = "/relays";
    j->post_body = payload;
    j->post_op = "delete";
    auto th = CreateThread(nullptr, 0, [](LPVOID p) -> DWORD {
        SvcJob* jb = (SvcJob*)p;
        const HostTarget& t = kHosts[jb->host];
        std::wstring wp = to_wide(jb->post_path);
        std::string resp;
        jb->code = http_post_json(t, wp.c_str(), jb->post_body, &resp);
        jb->ok = (jb->code >= 200 && jb->code < 300);
        for (int i = 0; i < 5; ++i) {
            std::string r;
            jb->body[i].clear();
            std::wstring path = to_wide(std::string(kSvcPaths[i]));
            if (http_get_path(t, path.c_str(), &r, nullptr) && !r.empty()) jb->body[i] = r;
        }
        PostMessageW(jb->hwnd, kMsgSvcDone, 0, (LPARAM)jb);
        return 0;
    }, j, 0, nullptr);
    if (th) CloseHandle(th);
    else { g_svc_busy = false; delete j; }
}

void svc_relay_post(HWND h) {
    if (g_svc_busy) return;
    std::wstring nm = svc_trim(svc_ctl_text(g_svc_r_name));
    std::wstring port = svc_port_strip(svc_ctl_text(g_svc_r_port));
    if (port == L"（没枚举到串口）") port.clear();
    if (nm.empty()) {
        g_svc_note = L"先填设备名（例 ok3568，要和板卡按钮里的 relay 一致）";
        svc_render();
        return;
    }
    int en = (SendMessageW(g_svc_r_en, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
    int ch = svc_ctl_int(g_svc_r_ch, 1);
    int baud = svc_ctl_int(g_svc_r_baud, 9600);
    int dly = svc_ctl_int(g_svc_r_delay, 100);
    if (ch < 1) ch = 1;
    if (ch > 16) ch = 16;
    if (baud <= 0) baud = 9600;
    if (dly < 0) dly = 0;
    std::wstring lport = svc_port_strip(svc_ctl_text(g_svc_r_lport));
    if (lport == L"（不用）") lport.clear();
    int inv = (SendMessageW(g_svc_r_io, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;

    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "op", "set");
    cJSON_AddStringToObject(body, "name", to_utf8(nm).c_str());
    cJSON* rel = cJSON_AddObjectToObject(body, "relay");
    cJSON_AddBoolToObject(rel, "enable", en);
    cJSON_AddStringToObject(rel, "windows_port", to_utf8(port).c_str());
    cJSON_AddStringToObject(rel, "linux_port", to_utf8(lport).c_str());
    cJSON_AddNumberToObject(rel, "relay_channels", ch);
    cJSON_AddNumberToObject(rel, "baudrate", baud);
    cJSON_AddBoolToObject(rel, "io_inverted", inv);
    cJSON_AddNumberToObject(rel, "post_write_delay_ms", dly);
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);

    g_svc_busy = true;
    g_svc_busy_t = GetTickCount64();
    g_svc_note = L"正在保存…";
    svc_render();
    svc_sync();
    SvcJob* j = new SvcJob();
    j->hwnd = h;
    j->host = g.host_sel;
    j->mode = 5;
    j->post_path = "/relays";
    j->post_body = payload;
    j->post_op = "set";
    j->relay_name = nm;
    auto th = CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            SvcJob* jb = (SvcJob*)p;
            const HostTarget& t = kHosts[jb->host];
            std::wstring wp = to_wide(jb->post_path);
            std::string resp;
            jb->code = http_post_json(t, wp.c_str(), jb->post_body, &resp);
            jb->ok = (jb->code >= 200 && jb->code < 300);
            for (int i = 0; i < 5; ++i) {
                std::string r;
                jb->body[i].clear();
                std::wstring path = to_wide(std::string(kSvcPaths[i]));
                if (http_get_path(t, path.c_str(), &r, nullptr) && !r.empty()) jb->body[i] = r;
            }
            PostMessageW(jb->hwnd, kMsgSvcDone, 0, (LPARAM)jb);
            return 0;
        },
        j, 0, nullptr);
    if (th) CloseHandle(th);
    else { g_svc_busy = false; delete j; }
}

// POST /relays op=test：真驱动一次脉冲（会弹确认，默认按钮是「否」）
void svc_relay_test(HWND h, const char* mode, const wchar_t* what) {
    if (g_svc_busy) return;
    std::wstring nm = svc_trim(svc_ctl_text(g_svc_r_name));
    std::wstring port = svc_port_strip(svc_ctl_text(g_svc_r_port));
    if (nm.empty()) {
        g_svc_note = L"先填设备名（例 ok3568）；测试按钮按这个设备名找串口配置";
        svc_render();
        return;
    }
    if (port.empty() || port == L"（没枚举到串口）") {
        g_svc_note = L"先选一个串口再测试（下拉里没有就先插上继电器）";
        svc_render();
        return;
    }
    int ch = svc_ctl_int(g_svc_r_tch, svc_ctl_int(g_svc_r_ch, 1));
    if (ch < 1) ch = 1;
    // 测 ON / 测 OFF 直接下发不弹窗（和网页一致）；测脉冲会断电 1 秒，仍弹一次确认
    if (mode && strcmp(mode, "pulse") == 0) {
        std::wstring msg = L"要驱动一次继电器脉冲：\r\n\r\n  设备：" + nm + L"\r\n  串口：" + port +
                           L"\r\n  通道：" + std::to_wstring(ch) +
                           L"\r\n\r\n会吸合约 1 秒再松开；如果这路接的是板子电源，板子会重启。\r\n\r\n继续吗？";
        if (MessageBoxW(h, msg.c_str(), L"继电器脉冲测试", MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2) != IDYES)
            return;
    }
    (void)what;
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "op", "test");
    cJSON_AddStringToObject(body, "name", to_utf8(nm).c_str());
    cJSON_AddNumberToObject(body, "channel", ch);
    cJSON_AddNumberToObject(body, "state", (mode && strcmp(mode, "hold_off") == 0) ? 0 : 1);
    cJSON_AddStringToObject(body, "mode", (mode && mode[0]) ? mode : "pulse");
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);

    g_svc_busy = true;
    g_svc_busy_t = GetTickCount64();
    g_svc_note = L"正在测试…";
    svc_render();
    svc_sync();
    SvcJob* j = new SvcJob();
    j->hwnd = h;
    j->host = g.host_sel;
    j->mode = 5;
    j->post_path = "/relays";
    j->post_body = payload;
    j->post_op = "test";
    auto th = CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            SvcJob* jb = (SvcJob*)p;
            const HostTarget& t = kHosts[jb->host];
            std::wstring wp = to_wide(jb->post_path);
            std::string resp;
            jb->code = http_post_json(t, wp.c_str(), jb->post_body, &resp);
            jb->resp = resp;
            jb->ok = (jb->code >= 200 && jb->code < 300);
            PostMessageW(jb->hwnd, kMsgSvcDone, 0, (LPARAM)jb);
            return 0;
        },
        j, 0, nullptr);
    if (th) CloseHandle(th);
    else { g_svc_busy = false; delete j; }
}

void svc_render() {
    if (g_svc_busy && g_svc_busy_t && GetTickCount64() - g_svc_busy_t > 8000) {
        g_svc_busy = false;   // S67：任务完成消息丢失（窗口被关）时自救，避免控件全灰
    }
    if (!g_svc_text) return;
    std::wstring t;
    auto sec = [&](int i) { return i >= 0 && i < 5 ? g_svc_body[i] : g_svc_body[5]; };
    cJSON* j = nullptr;
    if (!sec(g_svc_sel).empty()) j = cJSON_Parse(sec(g_svc_sel).c_str());
    if (!j) {
        t = std::wstring(L"（还没有读到数据）\r\n\r\n") + g_svc_note + L"\r\n";
        SetWindowTextW(g_svc_text, t.c_str());
        return;
    }
    auto S = [&](const char* k, const wchar_t* label) {
        cJSON* v = cJSON_GetObjectItemCaseSensitive(j, k);
        std::wstring val = cJSON_IsString(v) ? to_wide(v->valuestring)
                          : cJSON_IsBool(v)   ? (cJSON_IsTrue(v) ? L"是" : L"否")
                          : cJSON_IsNumber(v) ? std::to_wstring(v->valueint)
                                              : std::wstring(L"—");
        t += svc_line(label, val);
    };
    auto B = [&](const char* k, const wchar_t* label) {
        cJSON* v = cJSON_GetObjectItemCaseSensitive(j, k);
        t += svc_line(label, cJSON_IsTrue(v) ? L"是" : L"否");
    };
    auto FS = [&](int idx, const char* k, const wchar_t* label, bool ro = false) {
        cJSON* v = cJSON_GetObjectItemCaseSensitive(j, k);
        std::wstring val = cJSON_IsString(v) ? to_wide(v->valuestring)
                          : cJSON_IsBool(v)   ? (cJSON_IsTrue(v) ? L"是" : L"否")
                          : cJSON_IsNumber(v) ? std::to_wstring(v->valueint)
                                              : std::wstring();
        svc_f_set(idx, label, val, ro);
    };
    auto FC = [&](int idx, const char* k, const wchar_t* label) {
        cJSON* v = cJSON_GetObjectItemCaseSensitive(j, k);
        svc_f_chk(idx, label, cJSON_IsTrue(v));
    };
    if (g_svc_sel >= 1 && g_svc_sel <= 4) svc_f_hide_all();
    switch (g_svc_sel) {
        case 0: {   // 继电器
            cJSON* rs = cJSON_GetObjectItemCaseSensitive(j, "relays");
            t += L"继电器设备（后端 /relays）\r\n\r\n";
            if (cJSON_IsObject(rs) && rs->child) {
                for (cJSON* it = rs->child; it; it = it->next) {
                    std::wstring name = it->string ? to_wide(it->string) : L"?";
                    t += L"── " + name + L"\r\n";
                    auto F = [&](const char* k, const wchar_t* label) {
                        cJSON* v = cJSON_GetObjectItemCaseSensitive(it, k);
                        std::wstring val = cJSON_IsString(v) ? to_wide(v->valuestring)
                                          : cJSON_IsBool(v)   ? (cJSON_IsTrue(v) ? L"是" : L"否")
                                          : cJSON_IsNumber(v) ? std::to_wstring(v->valueint)
                                                              : std::wstring(L"—");
                        t += svc_line(label, val);
                    };
                    F("enable", L"  启用");
                    F("windows_port", L"  Windows 串口");
                    F("linux_port", L"  Linux 串口");
                    F("relay_channels", L"  通道数");
                    F("baudrate", L"  波特率");
                    F("io_inverted", L"  电平反转");
                    F("post_write_delay_ms", L"  写后延时(ms)");
                    t += L"\r\n";
                }
            }
            t += L"↓ 下方表单可直接改这台设备的配置：设备名 / 串口 / 通道数 / 波特率 / 延时，\r\n";
            t += L"   点「保存配置」写回后端（只改配置，不会给板子通断电；通断仍走板卡按钮）。\r\n";
            t += L"   状态： " + g_svc_note + L"\r\n";
            break;
        }
        case 1:     // TFTP
            t += L"TFTP 文件服务（后端 /tftp/status）\r\n";
            t += L"状态：" + g_svc_note + L"\r\n\r\n";
            B("enable", L"启用");
            B("running", L"运行中");
            S("port", L"端口");
            S("bind_ip", L"绑定 IP");
            S("root", L"根目录");
            B("allow_write", L"允许写入");
            B("create_board_dirs", L"自动建板卡目录");
            S("subnet", L"子网");
            S("blksize_max", L"最大块长");
            S("last_xfer_file", L"最近传输文件");
            S("last_xfer_bytes", L"最近传输字节");
            FS(0, "port", L"UDP 端口");
            FS(1, "bind_ip", L"绑定 IP");
            FS(2, "root", L"根目录（空=默认）");
            FC(0, "create_board_dirs", L"自动建板卡目录");
            t += L"\r\n本机 IP（可用于挂载/烧录）：\r\n";
            {
                cJSON* ips = cJSON_GetObjectItemCaseSensitive(j, "ips");
                if (cJSON_IsArray(ips)) {
                    cJSON* it = nullptr;
                    cJSON_ArrayForEach(it, ips) {
                        cJSON* ip = cJSON_GetObjectItemCaseSensitive(it, "ip");
                        if (cJSON_IsString(ip))
                            t += L"  " + to_wide(ip->valuestring) + L"\r\n";
                    }
                }
            }
            break;
        case 2:     // NFS
            t += L"NFS 共享（后端 /nfs/status）\r\n";
            t += L"状态：" + g_svc_note + L"\r\n\r\n";
            B("enable", L"启用");
            B("running", L"运行中");
            S("root", L"根目录");
            S("export_alias", L"导出别名");
            S("uid", L"用户 UID");
            S("gid", L"组 GID");
            S("mount_hint", L"挂载命令");
            FS(0, "export_alias", L"导出别名");
            FS(1, "uid", L"用户 UID");
            FS(2, "gid", L"组 GID");
            FS(3, "root", L"根目录（只读）", true);
            break;
        case 3:     // TCP 转发
            t += L"TCP 转发（后端 /tcp_forward/status）\r\n";
            t += L"状态：" + g_svc_note + L"\r\n\r\n";
            B("enable", L"启用");
            B("running", L"运行中");
            S("listen_ip", L"监听 IP");
            S("port_base", L"端口基数");
            S("target_port", L"目标端口");
            S("listen_count", L"已监听端口数");
            S("active_conns", L"活跃连接");
            S("board_cidr", L"板卡网段（主规则）");
            S("board_host_ip", L"板卡网关（主规则）");
            {
                cJSON* rs = cJSON_GetObjectItemCaseSensitive(j, "rules");
                if (cJSON_IsArray(rs)) {
                    cJSON* it = nullptr;
                    int ri = 0;
                    cJSON_ArrayForEach(it, rs) {
                        cJSON* rc = cJSON_GetObjectItemCaseSensitive(it, "cidr");
                        cJSON* rp = cJSON_GetObjectItemCaseSensitive(it, "port_base");
                        cJSON* rt = cJSON_GetObjectItemCaseSensitive(it, "target_port");
                        cJSON* rh = cJSON_GetObjectItemCaseSensitive(it, "host_ip");
                        cJSON* re = cJSON_GetObjectItemCaseSensitive(it, "enable");
                        int pb = cJSON_IsNumber(rp) ? rp->valueint : 0;
                        int tp = cJSON_IsNumber(rt) ? rt->valueint : 22;
                        ri++;
                        t += L"  " + std::to_wstring(ri) + L". " +
                             (cJSON_IsString(rc) ? to_wide(rc->valuestring) : L"—") +
                             L"  本机 " + std::to_wstring(pb) + L"–" + std::to_wstring(pb + 255) +
                             L" → 板卡:" + std::to_wstring(tp);
                        if (cJSON_IsString(rh) && rh->valuestring && rh->valuestring[0])
                            t += L" · 板侧IP " + to_wide(rh->valuestring);
                        if (cJSON_IsBool(re) && !cJSON_IsTrue(re)) t += L"（已禁用）";
                        t += L"\r\n";
                    }
                }
            }
            t += L"\r\n映射规则：每个 /24 局域网一条规则，板卡 IP 末段 → 端口 = 该规则基端口 + 末段（例 192.168.0.10 → 22010 → 板卡:22；192.168.137.10 → 24010 → 板卡:22）\r\n";
            FS(0, "board_cidr", L"主规则板卡网段");
            FS(1, "board_host_ip", L"主规则板卡网关");
            FS(2, "listen_ip", L"监听 IP（空=全部）");
            FS(3, "port_base", L"主规则端口基数");
            FS(4, "target_port", L"默认目标端口");
            t += L"注：多条局域网规则（tcp_forward.rules）请在「配置中心 → 详细配置 → 板网 TCP 转发」中编辑 JSON 数组，或使用网页版 /tcp-forward。\r\n";
            break;
        case 4:     // 隧道
            t += L"隧道 / 公网映射（后端 /tunnel/status）\r\n";
            t += L"状态：" + g_svc_note + L"\r\n\r\n";
            B("running", L"运行中");
            B("frp_ok", L"frp 可用");
            S("tunnel_http_port", L"本地 HTTP 端口");
            B("map_http", L"映射 HTTP");
            B("map_inbound_ssh", L"映射入站 SSH");
            B("inbound_ssh_mapped", L"入站 SSH 已映射");
            S("inbound_ssh_port", L"入站 SSH 端口");
            S("configured_remote_port", L"远端端口");
            t += L"\r\n注：下方参数保存后，点「启动 Tunnel」才会真正起 frp；停止不影响已保存配置。\r\n";
            {
                cJSON* tc = nullptr;
                if (!g_svc_tunnel_cfg.empty()) tc = cJSON_Parse(g_svc_tunnel_cfg.c_str());
                cJSON* src = tc ? tc : j;
                // 字符串字段（用户/密码/token/路径）禁止走数字分支，否则空串会显示成「0」（L-52）
                auto FS2 = [&](int idx, const char* k, const wchar_t* label, bool force_str = false) {
                    cJSON* v = cJSON_GetObjectItemCaseSensitive(src, k);
                    std::wstring val;
                    if (force_str) {
                        if (cJSON_IsString(v) && v->valuestring) val = to_wide(v->valuestring);
                    } else {
                        val = cJSON_IsString(v) ? to_wide(v->valuestring)
                              : cJSON_IsBool(v)   ? (cJSON_IsTrue(v) ? L"是" : L"否")
                              : cJSON_IsNumber(v) ? std::to_wstring(v->valueint)
                                                  : std::wstring();
                    }
                    svc_f_set(idx, label, val);
                };
                auto FC2 = [&](int idx, const char* k, const wchar_t* label) {
                    cJSON* v = cJSON_GetObjectItemCaseSensitive(src, k);
                    svc_f_chk(idx, label, cJSON_IsTrue(v));
                };
                FS2(0, "server_addr", L"服务地址", true);
                FS2(1, "server_port", L"服务端口");
                FS2(2, "token", L"访问令牌", true);
                FS2(3, "dashboard_port", L"面板端口");
                FS2(4, "local_port", L"本地端口");
                FS2(5, "remote_port", L"HTTP 公网口");
                FS2(6, "inbound_ssh_remote_port", L"SSH 公网口");
                FS2(7, "dashboard_user", L"面板用户", true);
                FS2(8, "dashboard_password", L"面板密码", true);
                FS2(9, "exe_path", L"frpc 路径（可空）", true);
                FS2(10, "local_host", L"本地绑定地址", true);
                FC2(0, "map_http", L"映射 HTTP");
                FC2(1, "map_inbound_ssh", L"映射入站 SSH");
                if (tc) cJSON_Delete(tc);
            }
            break;
        default: {  // 板卡按钮
            t += L"板卡按钮（/actions?view=agent）\r\n";
            t += L"  板卡：" + (g_svc_board.empty() ? std::wstring(L"—") : g_svc_board) + L"\r\n";
            if (!g_svc_board_sum.empty()) t += L"  全部板卡：" + g_svc_board_sum + L"\r\n";
            if (!g_svc_board_note.empty()) t += L"  " + g_svc_board_note + L"\r\n";
            t += L"\r\n";
            cJSON* bs = cJSON_GetObjectItemCaseSensitive(j, "buttons");
            if (cJSON_IsArray(bs)) {
                cJSON* it = nullptr;
                int n = 0;
                cJSON_ArrayForEach(it, bs) {
                    cJSON* id = cJSON_GetObjectItemCaseSensitive(it, "id");
                    cJSON* lb = cJSON_GetObjectItemCaseSensitive(it, "label");
                    cJSON* en = cJSON_GetObjectItemCaseSensitive(it, "enable");
                    std::wstring line = L"  #" + std::to_wstring(++n) + L"  ";
                    line += cJSON_IsString(lb) ? to_wide(lb->valuestring) : L"(无标签)";
                    line += L"   id=";
                    line += cJSON_IsString(id) ? to_wide(id->valuestring) : L"—";
                    line += cJSON_IsTrue(en) ? L"   启用" : L"   停用";
                    t += line + L"\r\n";
                }
                if (n == 0) t += L"  （当前通道没有按钮）\r\n";
            } else {
                t += std::wstring(L"  未读到 buttons（") + g_svc_note + L"）\r\n";
            }
            t += L"\r\n注：点按钮会 POST /action 真驱动继电器/按键，未授权前这里只读。\r\n";
            break;
        }
    }
    cJSON_Delete(j);
    if (g_svc_sel >= 1 && g_svc_sel <= 4) {
        ShowWindow(g_svc_fsave, SW_SHOWNA);
        if (g_svc_sel == 4) {
            ShowWindow(g_svc_fstart, SW_SHOWNA);
            ShowWindow(g_svc_fstop, SW_SHOWNA);
        }
    }
    SetWindowTextW(g_svc_text, t.c_str());
}

void svc_sync() {
    if (!g_svc_dlg) return;
    bool c1 = false, c2 = false, c1_on = false, c1_checked = false, c2_checked = false;
    if (g_svc_sel == 1) { c1 = c2 = true; }
    else if (g_svc_sel == 2 || g_svc_sel == 3) { c1 = true; }
    if (g_svc_sel == 1) SetWindowTextW(g_svc_chk1, L"启用 TFTP");
    else if (g_svc_sel == 2) SetWindowTextW(g_svc_chk1, L"启用 NFS");
    else if (g_svc_sel == 3) SetWindowTextW(g_svc_chk1, L"启用 TCP 转发");
    cJSON* j1 = g_svc_body[g_svc_sel].empty() ? nullptr : cJSON_Parse(g_svc_body[g_svc_sel].c_str());
    if (j1) {
        cJSON* v = cJSON_GetObjectItemCaseSensitive(j1, "enable");
        c1_on = cJSON_IsTrue(v);
        if (g_svc_sel == 1) {
            cJSON* v2 = cJSON_GetObjectItemCaseSensitive(j1, "allow_write");
            c2_checked = cJSON_IsTrue(v2);
        }
        c1_checked = c1_on;
        cJSON_Delete(j1);
    }
    ShowWindow(g_svc_chk1, c1 ? SW_SHOWNA : SW_HIDE);
    ShowWindow(g_svc_chk2, c2 ? SW_SHOWNA : SW_HIDE);
    SendMessageW(g_svc_chk1, BM_SETCHECK, c1_checked ? BST_CHECKED : BST_UNCHECKED, 0);
    SendMessageW(g_svc_chk2, BM_SETCHECK, c2_checked ? BST_CHECKED : BST_UNCHECKED, 0);
    EnableWindow(g_svc_chk1, !g_svc_busy);
    EnableWindow(g_svc_chk2, !g_svc_busy);
    ShowWindow(g_svc_copy, (g_svc_sel == 2) ? SW_SHOWNA : SW_HIDE);   // 复制挂载命令
    ShowWindow(g_svc_open, (g_svc_sel == 1) ? SW_SHOWNA : SW_HIDE);   // 打开共享目录
    // S66：继电器配置表单只在「继电器」页显示
    bool rel = (g_svc_sel == 0);
    for (HWND c : {g_svc_r_sel, g_svc_r_name, g_svc_r_port, g_svc_r_ch, g_svc_r_baud, g_svc_r_delay,
                   g_svc_r_en, g_svc_r_save, g_svc_r_load, g_svc_r_test,
                   g_svc_r_lport, g_svc_r_io, g_svc_r_tch, g_svc_r_on, g_svc_r_off, g_svc_r_del})
        if (c) ShowWindow(c, rel ? SW_SHOWNA : SW_HIDE);
    for (int i = 0; i < 7; ++i)
        if (g_svc_r_lab[i]) ShowWindow(g_svc_r_lab[i], rel ? SW_SHOWNA : SW_HIDE);
    bool detail = (g_svc_sel >= 1 && g_svc_sel <= 4);
    if (!detail) svc_f_hide_all();
    else {
        ShowWindow(g_svc_fsave, SW_SHOWNA);
        ShowWindow(g_svc_fstart, (g_svc_sel == 4) ? SW_SHOWNA : SW_HIDE);
        ShowWindow(g_svc_fstop, (g_svc_sel == 4) ? SW_SHOWNA : SW_HIDE);
        for (HWND c : {g_svc_fsave, g_svc_fstart, g_svc_fstop})
            if (c) EnableWindow(c, !g_svc_busy);
    }
    if (rel) {
        svc_relay_combo_sync();
        HWND f = GetFocus();
        bool editing = (f == g_svc_r_name || f == g_svc_r_port || f == g_svc_r_ch ||
                        f == g_svc_r_baud || f == g_svc_r_delay);
        if (!editing) svc_relay_fill(L"");   // 没在编辑就把后端的真值刷回表单
        for (HWND c : {g_svc_r_sel, g_svc_r_name, g_svc_r_port, g_svc_r_ch, g_svc_r_baud,
                       g_svc_r_delay, g_svc_r_en, g_svc_r_save, g_svc_r_load, g_svc_r_test,
                   g_svc_r_lport, g_svc_r_io, g_svc_r_tch, g_svc_r_on, g_svc_r_off, g_svc_r_del})
            if (c) EnableWindow(c, !g_svc_busy);
    }
    EnableWindow(g_svc_refresh, !g_svc_busy);
    if (g_svc_list) {
        int cur = (int)SendMessageW(g_svc_list, LB_GETCURSEL, 0, 0);
        if (cur != g_svc_sel) SendMessageW(g_svc_list, LB_SETCURSEL, g_svc_sel, 0);
    }
}

// S68：服务详细参数控件辅助
std::wstring svc_f_text(HWND h) {
    if (!h) return std::wstring();
    int n = GetWindowTextLengthW(h);
    if (n <= 0) return std::wstring();
    std::vector<wchar_t> b((size_t)n + 1, 0);
    GetWindowTextW(h, b.data(), n + 1);
    return std::wstring(b.data(), (size_t)n);
}

bool svc_f_checked(int i) {
    return i >= 0 && i < 4 && g_svc_fchk[i] &&
           SendMessageW(g_svc_fchk[i], BM_GETCHECK, 0, 0) == BST_CHECKED;
}

void svc_f_set(int i, const wchar_t* label, const std::wstring& value, bool readonly) {
    if (i < 0 || i >= kSvcFieldCount) return;
    // S71：第 11 字段（本地绑定地址）早期没进统一字体列表，渲染成默认 GUI 字体，
    //       在其余 9pt 标签旁显得又粗又大；这里补一次显式字体，保证整组一致。
    if (i == 10 && g_font) {
        if (g_svc_flab[i]) SendMessageW(g_svc_flab[i], WM_SETFONT, (WPARAM)g_font, TRUE);
        if (g_svc_f[i]) SendMessageW(g_svc_f[i], WM_SETFONT, (WPARAM)g_font, TRUE);
    }
    if (g_svc_flab[i]) SetWindowTextW(g_svc_flab[i], label ? label : L"");
    if (g_svc_f[i]) {
        SetWindowTextW(g_svc_f[i], value.c_str());
        // S102-BUG-08：隧道页的访问令牌/面板密码按密码框显示，切回其它服务页时清除掩码。
        SendMessageW(g_svc_f[i], EM_SETPASSWORDCHAR,
                     (g_svc_sel == 4 && (i == 2 || i == 8)) ? (WPARAM)0x25CF : 0, 0);
        SendMessageW(g_svc_f[i], EM_SETREADONLY, readonly ? TRUE : FALSE, 0);
        ShowWindow(g_svc_f[i], SW_SHOWNA);
    }
    if (g_svc_flab[i]) ShowWindow(g_svc_flab[i], SW_SHOWNA);
}

void svc_f_chk(int i, const wchar_t* label, bool checked) {
    if (i < 0 || i >= 4 || !g_svc_fchk[i]) return;
    SetWindowTextW(g_svc_fchk[i], label ? label : L"");
    SendMessageW(g_svc_fchk[i], BM_SETCHECK, checked ? BST_CHECKED : BST_UNCHECKED, 0);
    ShowWindow(g_svc_fchk[i], SW_SHOWNA);
}

void svc_f_hide_all() {
    for (int i = 0; i < kSvcFieldCount; ++i) {
        if (g_svc_f[i]) ShowWindow(g_svc_f[i], SW_HIDE);
        if (g_svc_flab[i]) ShowWindow(g_svc_flab[i], SW_HIDE);
    }
    for (int i = 0; i < 4; ++i)
        if (g_svc_fchk[i]) ShowWindow(g_svc_fchk[i], SW_HIDE);
    ShowWindow(g_svc_fsave, SW_HIDE);
    ShowWindow(g_svc_fstart, SW_HIDE);
    ShowWindow(g_svc_fstop, SW_HIDE);
}

void svc_refresh(HWND hwnd, int mode, int want1, int want2) {
    if (g_svc_busy) return;
    g_svc_busy = true;
    g_svc_busy_t = GetTickCount64();
    SvcJob* j = new SvcJob();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->mode = mode;
    j->want1 = want1;
    j->want2 = want2;
    auto th = CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            SvcJob* jb = (SvcJob*)p;
            const HostTarget& t = kHosts[jb->host];
            if (jb->mode >= 1 && jb->mode <= 4) {
                std::string body, path;
                if (jb->mode == 1) { path = "/tftp/config"; body = std::string("{\"enable\":") + (jb->want1 ? "true" : "false") + "}"; }
                else if (jb->mode == 2) { path = "/tftp/config"; body = std::string("{\"allow_write\":") + (jb->want1 ? "true" : "false") + "}"; }
                else if (jb->mode == 3) { path = "/nfs/config"; body = std::string("{\"enable\":") + (jb->want1 ? "true" : "false") + "}"; }
                else { path = "/tcp_forward/config"; body = std::string("{\"tcp_forward\":{\"enable\":") + (jb->want1 ? "true" : "false") + "}}"; }
                (void)jb->want2;
                std::wstring wp = to_wide(path);
                std::string resp;
                jb->code = http_post_json(t, wp.c_str(), body, &resp);
                jb->ok = (jb->code >= 200 && jb->code < 300);
            }
            for (int i = 0; i < 5; ++i) {
                std::string r;
                jb->body[i].clear();
                std::wstring wp = to_wide(std::string(kSvcPaths[i]));
                if (http_get_path(t, wp.c_str(), &r, nullptr) && !r.empty()) jb->body[i] = r;
            }
            {   // 隧道详细参数在 /tunnel/config，不在 /status
                std::string r;
                jb->tunnel_cfg.clear();
                if (http_get_path(t, L"/tunnel/config", &r, nullptr) && !r.empty()) jb->tunnel_cfg = r;
            }
            {   // 板卡按钮：先查当前绑定通道；它没按钮就扫 /boards 找第一个有按钮的板卡（顺手统计全部）
                std::vector<std::string> names;
                {
                    std::string r;
                    if (http_get_path(t, L"/boards", &r, nullptr) && !r.empty()) {
                        cJSON* jb2 = cJSON_Parse(r.c_str());
                        cJSON* bs = jb2 ? cJSON_GetObjectItemCaseSensitive(jb2, "boards") : nullptr;
                        if (cJSON_IsArray(bs)) {
                            cJSON* it = nullptr;
                            cJSON_ArrayForEach(it, bs) {
                                cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
                                if (cJSON_IsString(nm)) names.push_back(nm->valuestring);
                            }
                        } else if (cJSON_IsObject(bs) && bs->child && bs->child->string) {
                            names.push_back(bs->child->string);
                        }
                        if (jb2) cJSON_Delete(jb2);
                    }
                }
                std::string want = to_utf8(g.cur_chan);
                std::string first_with = "";
                std::string sum;
                auto fetch_actions = [&](const std::string& bd, int* nbtn) {
                    std::string path = "/actions?board=";
                    path += url_encode(bd);
                    path += "&view=agent";
                    std::wstring wp = to_wide(path);
                    std::string r;
                    if (http_get_path(t, wp.c_str(), &r, nullptr) && !r.empty()) {
                        cJSON* aj = cJSON_Parse(r.c_str());
                        cJSON* bt = aj ? cJSON_GetObjectItemCaseSensitive(aj, "buttons") : nullptr;
                        *nbtn = cJSON_IsArray(bt) ? cJSON_GetArraySize(bt) : 0;
                        std::string body = r;
                        if (aj) cJSON_Delete(aj);
                        return body;
                    }
                    *nbtn = 0;
                    return std::string();
                };
                std::string want_body;
                for (size_t i = 0; i < names.size(); ++i) {
                    int n = 0;
                    std::string bdy = fetch_actions(names[i], &n);
                    if (!sum.empty()) sum += "  ";
                    sum += names[i] + "(" + std::to_string(n) + ")";
                    if (!want.empty() && names[i] == want && n > 0) want_body = bdy;
                    if (first_with.empty() && n > 0) { first_with = names[i]; if (!want_body.empty()) first_with = want; }
                }
                std::string board = want_body.empty() ? first_with : want;
                std::string chosen_body = want_body;
                if (chosen_body.empty() && !first_with.empty()) {
                    int n2 = 0;
                    chosen_body = fetch_actions(first_with, &n2);
                }
                jb->body[5] = chosen_body;
                jb->board = board;
                jb->board_sum = sum;
                if (!board.empty() && board != want)
                    jb->board_note = "（当前没绑定通道或它没按钮，按 " + board + " 显示；绑定通道后跟随通道）";
            }
            PostMessageW(jb->hwnd, kMsgSvcDone, 0, (LPARAM)jb);
            return 0;
        },
        j, 0, nullptr);
    if (th) CloseHandle(th);
    else { g_svc_busy = false; delete j; }
}

void svc_layout(HWND h);   // 定义在后，svc_on_done 刷新后要重排按钮
void svc_on_done(SvcJob* j) {
    g_svc_busy = false;
    if (!j) return;
    ++g_svc_fetches;
    bool any = false;
    for (int i = 0; i < kSvcSectionMax; ++i) {
        if (!j->body[i].empty()) { g_svc_body[i] = j->body[i]; g_svc_ok[i] = 1; any = true; }
    }
    if (!j->board.empty()) g_svc_board = to_wide(j->board);
    g_svc_board_note = j->board_note.empty() ? std::wstring() : to_wide(j->board_note);
    if (!j->board_sum.empty()) g_svc_board_sum = to_wide(j->board_sum);
    if (!j->tunnel_cfg.empty()) g_svc_tunnel_cfg = j->tunnel_cfg;
    if (j->mode == 5) {
        bool is_test = (j->post_op == "test");
        bool is_del = (j->post_op == "delete");
        if (j->ok && is_del) { ++g_svc_r_dels; ++g_svc_posts; g_svc_note = L"继电器设备已删除（HTTP " + std::to_wstring(j->code) + L"）"; }
        else if (j->ok) {
            if (is_test) {
                ++g_svc_r_tests;
                // 按实际 mode 说清楚发的是哪一种（hold_on / hold_off / pulse）
                std::string mb = j->post_body;
                const wchar_t* what = L"测试";
                if (mb.find("\"mode\":\"hold_on\"") != std::string::npos) what = L"测 ON（持续吸合）";
                else if (mb.find("\"mode\":\"hold_off\"") != std::string::npos) what = L"测 OFF（持续松开）";
                else if (mb.find("\"mode\":\"pulse\"") != std::string::npos) what = L"测脉冲（约 1 秒）";
                g_svc_note = std::wstring(what) + L"已下发（HTTP " + std::to_wstring(j->code) + L"）";
            }
            else { ++g_svc_r_saves; g_svc_note = L"继电器配置已保存（HTTP " + std::to_wstring(j->code) + L"）"; }
            ++g_svc_posts;
        } else {
            ++g_svc_r_errs;
            std::wstring why;
            {
                cJSON* rj = j->resp.empty() ? nullptr : cJSON_Parse(j->resp.c_str());
                if (rj) {
                    cJSON* e = cJSON_GetObjectItemCaseSensitive(rj, "error");
                    if (cJSON_IsString(e) && e->valuestring && e->valuestring[0])
                        why = L"：" + to_wide(e->valuestring);
                    cJSON_Delete(rj);
                }
            }
            g_svc_note = (is_test ? L"继电器测试失败（HTTP " : L"继电器配置保存失败（HTTP ") +
                         std::to_wstring(j->code) + L"）" + why;
        }
    } else if (j->mode >= 1 && j->mode <= 4) {
        // S103-BUG-21：保存/启动结果的提示优先，不能被切页开关的异步完成覆盖。
        if (!g_svc_keep_note) {
            if (j->ok) { ++g_svc_posts; g_svc_note = L"开关已下发（HTTP " + std::to_wstring(j->code) + L"）"; }
            else { g_svc_note = L"开关下发失败（HTTP " + std::to_wstring(j->code) + L"）"; }
        }
    } else if (!g_svc_keep_note) {
        SYSTEMTIME st{};
        GetLocalTime(&st);
        wchar_t ts[16]{};
        swprintf(ts, 16, L"%02d:%02d:%02d", st.wHour, st.wMinute, st.wSecond);
        g_svc_note = any ? (std::wstring(L"已刷新 ") + ts) : L"没有读到数据（后端不可达？）";
    } else {
        g_svc_keep_note = false;
    }
    svc_render();
    svc_sync();
    if (g_svc_keep_fields) {
        g_svc_keep_fields = false;
        for (int i = 0; i < kSvcFieldCount; ++i) {
            if (!g_svc_f[i] || !IsWindowVisible(g_svc_f[i])) continue;
            SetWindowTextW(g_svc_f[i], g_svc_keep_val[i].c_str());
        }
    }
    // S90：数据回来后按钮可见性会变（保存/启动/停止/复制/启用），必须再排一次版；
    // 否则先隐藏排版、后 ShowWindow 的按钮会停在 0×0，只剩一直显示的「刷新」。
    if (g_svc_dlg) svc_layout(g_svc_dlg);
    if (j->mode == 5 && j->ok && j->post_op == "set" && !j->relay_name.empty())
        svc_relay_select_name(j->relay_name);
    update_status();
    ui_bridge_log("svc fetch mode=%d ok=%d code=%d", j->mode, j->ok, j->code);
    delete j;
}

void svc_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int pad = D(14), lw = D(150), bw = D(96), bh = D(28);
    int W = rc.right, H = rc.bottom;
    bool rel = (g_svc_sel == 0);
    bool detail = (g_svc_sel >= 1 && g_svc_sel <= 4);
    int formh = rel ? D(100)
                    : (g_svc_sel == 1 ? D(120) : g_svc_sel == 2 ? D(130)
                      : g_svc_sel == 3 ? D(160) : g_svc_sel == 4 ? D(240) : 0);
    if (g_svc_embedded) {
        if (g_svc_list) ShowWindow(g_svc_list, SW_HIDE);
    } else {
        if (g_svc_list) {
            ShowWindow(g_svc_list, SW_SHOWNA);
            MoveWindow(g_svc_list, pad, pad, lw, H - pad - D(52), TRUE);
        }
    }
    int tx = g_svc_embedded ? pad : pad + lw + D(12);
    MoveWindow(g_svc_text, tx, pad, W - tx - pad, H - pad - D(52) - formh, TRUE);
    if (rel) {
        int fy = pad + (H - pad - D(52) - formh) + D(6);
        int fh = D(24), x = tx;
        // S71：原布局给标签只留 32–40px，截图里「名称 / 串口 / 通道」紧贴输入框甚至被切；
        //       现在标签按实际字宽给 40–80px，三行控件各自成组，间距统一 8/12px。
        MoveWindow(g_svc_r_sel, x, fy, D(120), fh, TRUE); x += D(120) + D(8);
        MoveWindow(g_svc_r_lab[0], x, fy + D(4), D(44), D(18), TRUE); x += D(44);
        MoveWindow(g_svc_r_name, x, fy, D(110), fh, TRUE); x += D(110) + D(8);
        MoveWindow(g_svc_r_lab[1], x, fy + D(4), D(40), D(18), TRUE); x += D(40);
        MoveWindow(g_svc_r_port, x, fy, D(100), fh, TRUE); x += D(100) + D(8);
        MoveWindow(g_svc_r_lab[2], x, fy + D(4), D(40), D(18), TRUE); x += D(40);
        MoveWindow(g_svc_r_ch, x, fy, D(46), fh, TRUE);
        int y2 = fy + fh + D(6), x2 = tx;
        MoveWindow(g_svc_r_lab[5], x2, y2 + D(4), D(80), D(18), TRUE); x2 += D(80);
        MoveWindow(g_svc_r_lport, x2, y2, D(96), fh, TRUE); x2 += D(96) + D(12);
        MoveWindow(g_svc_r_lab[3], x2, y2 + D(4), D(48), D(18), TRUE); x2 += D(48);
        MoveWindow(g_svc_r_baud, x2, y2, D(64), fh, TRUE); x2 += D(64) + D(12);
        MoveWindow(g_svc_r_lab[4], x2, y2 + D(4), D(60), D(18), TRUE); x2 += D(60);
        MoveWindow(g_svc_r_delay, x2, y2, D(52), fh, TRUE); x2 += D(52) + D(14);
        MoveWindow(g_svc_r_io, x2, y2 + D(2), D(84), D(20), TRUE); x2 += D(84) + D(10);
        MoveWindow(g_svc_r_en, x2, y2 + D(2), D(56), D(20), TRUE);
        int y3 = y2 + fh + D(6), x3 = tx;
        MoveWindow(g_svc_r_lab[6], x3, y3 + D(4), D(68), D(18), TRUE); x3 += D(68);
        MoveWindow(g_svc_r_tch, x3, y3, D(56), fh, TRUE); x3 += D(56) + D(10);
        MoveWindow(g_svc_r_on, x3, y3, D(64), fh, TRUE); x3 += D(64) + D(6);
        MoveWindow(g_svc_r_off, x3, y3, D(64), fh, TRUE); x3 += D(64) + D(6);
        MoveWindow(g_svc_r_test, x3, y3, D(72), fh, TRUE); x3 += D(72) + D(12);
        MoveWindow(g_svc_r_save, x3, y3, D(84), fh, TRUE); x3 += D(84) + D(6);
        MoveWindow(g_svc_r_load, x3, y3, D(56), fh, TRUE); x3 += D(56) + D(6);
        MoveWindow(g_svc_r_del, x3, y3, D(76), fh, TRUE);
    }
    if (detail) {
        int nf = (g_svc_sel == 1) ? 3 : (g_svc_sel == 2) ? 4 : (g_svc_sel == 3) ? 5
                                                                    : kSvcFieldCount;
        int fh = D(24), gap = D(8), rgap = D(4), labw = D(112);
        int colw = (W - tx - pad - gap) / 2;
        int fy = pad + (H - pad - D(52) - formh) + D(4);
        for (int i = 0; i < nf; ++i) {
            int col = i % 2, row = i / 2;
            int x = tx + col * (colw + gap);
            int y = fy + row * (fh + rgap);
            if (g_svc_flab[i]) MoveWindow(g_svc_flab[i], x, y + D(4), labw, D(18), TRUE);
            if (g_svc_f[i]) MoveWindow(g_svc_f[i], x + labw, y, colw - labw, fh, TRUE);
        }
        int checks_y = fy + ((nf + 1) / 2) * (fh + rgap) + D(2);
        for (int i = 0; i < 4; ++i)
            if (g_svc_fchk[i])
                MoveWindow(g_svc_fchk[i], tx + (i % 2) * (colw + gap), checks_y + (i / 2) * D(24),
                           colw - D(8), D(20), TRUE);
        // S71：详细页的保存 / 启动 / 停止不再单独悬在表单底部，统一并入底部动作条，
        //       避免「保存参数」孤零零一行、操作按钮与刷新间隔 40px 的松散布局。
    }
    int by = H - pad - bh;
    int bx = pad;
    // S71：保存 / 启动 / 停止与刷新、打开共享目录、启停开关排成同一条动作带。
    auto place_visible = [&](HWND c, int w) {
        if (c && IsWindowVisible(c)) {
            MoveWindow(c, bx, by, D(w), bh, TRUE);
            bx += D(w) + D(8);
        }
    };
    place_visible(g_svc_fsave, 96);
    place_visible(g_svc_fstart, 108);
    place_visible(g_svc_fstop, 108);
    MoveWindow(g_svc_refresh, bx, by, bw, bh, TRUE); bx += bw + D(8);
    // 按实际可见性排底部动作，复制/打开不再叠在同一坐标；不可见的按钮不占宽度。
    place_visible(g_svc_copy, 150);
    place_visible(g_svc_open, 150);
    if (g_svc_chk1 && IsWindowVisible(g_svc_chk1)) {
        MoveWindow(g_svc_chk1, bx, by + D(4), D(150), D(22), TRUE); bx += D(150) + D(10);
    }
    if (g_svc_chk2 && IsWindowVisible(g_svc_chk2)) {
        MoveWindow(g_svc_chk2, bx, by + D(4), D(120), D(22), TRUE);
    }
    MoveWindow(g_svc_close, W - pad - bw, by, bw, bh, TRUE);
}

// S68：TFTP/NFS/TCP/隧道详细参数保存 + 隧道启停
void svc_detail_action(HWND h, int action) {
    if (!h || g_svc_sel < 1 || g_svc_sel > 4) return;
    g_svc_note = L"正在保存详细参数…";
    const HostTarget& t = kHosts[g.host_sel];
    auto add_str = [](cJSON* o, const char* k, const std::wstring& w) {
        // 空串也要显式下发：root/listen_ip 等字段的“空=默认”语义由后端处理
        cJSON_AddStringToObject(o, k, to_utf8(w).c_str());
    };
    auto add_num = [](cJSON* o, const char* k, const std::wstring& w, int defv) {
        int v = w.empty() ? defv : _wtoi(w.c_str());
        cJSON_AddNumberToObject(o, k, v);
    };
    std::string path, req;
    cJSON* o = cJSON_CreateObject();
    if (!o) return;
    if (g_svc_sel == 1) {
        path = "/tftp/config";
        cJSON_AddBoolToObject(o, "enable", SendMessageW(g_svc_chk1, BM_GETCHECK, 0, 0) == BST_CHECKED);
        add_num(o, "port", svc_f_text(g_svc_f[0]), 69);
        add_str(o, "bind_ip", svc_f_text(g_svc_f[1]));
        add_str(o, "root", svc_f_text(g_svc_f[2]));
        cJSON_AddBoolToObject(o, "create_board_dirs", svc_f_checked(0));
        cJSON_AddBoolToObject(o, "allow_write", SendMessageW(g_svc_chk2, BM_GETCHECK, 0, 0) == BST_CHECKED);
    } else if (g_svc_sel == 2) {
        path = "/nfs/config";
        cJSON_AddBoolToObject(o, "enable", SendMessageW(g_svc_chk1, BM_GETCHECK, 0, 0) == BST_CHECKED);
        add_str(o, "export_alias", svc_f_text(g_svc_f[0]));
        add_num(o, "uid", svc_f_text(g_svc_f[1]), 0);
        add_num(o, "gid", svc_f_text(g_svc_f[2]), 0);
    } else if (g_svc_sel == 3) {
        path = "/tcp_forward/config";
        cJSON* bn = cJSON_CreateObject();
        add_str(bn, "cidr", svc_f_text(g_svc_f[0]));
        add_str(bn, "host_ip", svc_f_text(g_svc_f[1]));
        cJSON_AddItemToObject(o, "board_net", bn);
        cJSON* tf = cJSON_CreateObject();
        cJSON_AddBoolToObject(tf, "enable", SendMessageW(g_svc_chk1, BM_GETCHECK, 0, 0) == BST_CHECKED);
        add_str(tf, "listen_ip", svc_f_text(g_svc_f[2]));
        add_num(tf, "port_base", svc_f_text(g_svc_f[3]), 22000);
        add_num(tf, "target_port", svc_f_text(g_svc_f[4]), 22);
        cJSON_AddItemToObject(o, "tcp_forward", tf);
    } else {
        path = "/tunnel/config";
        std::wstring sa = svc_f_text(g_svc_f[0]);
        if (sa.empty()) sa = L"sshbridge.online";
        cJSON_AddStringToObject(o, "server_addr", to_utf8(sa).c_str());
        add_num(o, "server_port", svc_f_text(g_svc_f[1]), 0);
        add_str(o, "token", svc_f_text(g_svc_f[2]));
        add_num(o, "dashboard_port", svc_f_text(g_svc_f[3]), 0);
        add_num(o, "local_port", svc_f_text(g_svc_f[4]), 0);
        add_num(o, "remote_port", svc_f_text(g_svc_f[5]), 0);
        add_num(o, "inbound_ssh_remote_port", svc_f_text(g_svc_f[6]), 0);
        add_str(o, "dashboard_user", svc_f_text(g_svc_f[7]));
        add_str(o, "dashboard_password", svc_f_text(g_svc_f[8]));
        add_str(o, "exe_path", svc_f_text(g_svc_f[9]));
        add_str(o, "local_host", svc_f_text(g_svc_f[10]));
        cJSON_AddBoolToObject(o, "map_http", svc_f_checked(0));
        cJSON_AddBoolToObject(o, "map_inbound_ssh", svc_f_checked(1));
        int sp = _wtoi(svc_f_text(g_svc_f[1]).c_str());
        bool builtin = (sa == L"sshbridge.online" || sa == L"http://sshbridge.online" ||
                        sa == L"39.97.234.200");
        if (!builtin && sp <= 0) {
            g_svc_note = L"非内置 server_addr 必须填 server_port（>0）";
            svc_render();
            cJSON_Delete(o);
            return;
        }
    }
    char* printed = cJSON_PrintUnformatted(o);
    cJSON_Delete(o);
    if (!printed) return;
    req = printed;
    free(printed);
    std::string resp;
    int code = http_post_json(t, to_wide(path).c_str(), req, &resp);
    if (code >= 200 && code < 300) {
        g_svc_note = L"参数已保存";
        if (action != 0) {
            std::string r2;
            std::wstring apath = (action == 1) ? L"/tunnel/start" : L"/tunnel/stop";
            int c2 = http_post_json(t, apath.c_str(), "{}", &r2);
            if (c2 >= 200 && c2 < 300) g_svc_note = (action == 1) ? L"Tunnel 已请求启动" : L"Tunnel 已停止";
            else g_svc_note = (action == 1) ? L"Tunnel 启动失败" : L"Tunnel 停止失败";
        }
    } else {
        cJSON* er = resp.empty() ? nullptr : cJSON_Parse(resp.c_str());
        cJSON* e = er ? cJSON_GetObjectItemCaseSensitive(er, "error") : nullptr;
        g_svc_note = L"保存失败：" + (cJSON_IsString(e) ? to_wide(e->valuestring) : to_wide(resp.substr(0, 120)));
        if (er) cJSON_Delete(er);
        // S105：校验失败不得用后端旧值冲掉用户刚填的字段
        g_svc_keep_fields = true;
        for (int i = 0; i < kSvcFieldCount; ++i) g_svc_keep_val[i] = svc_f_text(g_svc_f[i]);
    }
    svc_render();
    g_svc_keep_note = true; /* 保存结果提示保留一次刷新，避免被“已刷新 HH:MM:SS”覆盖 */
    svc_refresh(h, 0, 0, 0);
    InvalidateRect(h, nullptr, TRUE);
}

LRESULT CALLBACK svc_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题（底色 + 子控件文字色）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            g_svc_list = CreateWindowExW(WS_EX_CLIENTEDGE, L"LISTBOX", L"",
                                         WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL |
                                             LBS_NOTIFY | LBS_NOINTEGRALHEIGHT,
                                         0, 0, 0, 0, h, (HMENU)IDC_SVC_LIST, GetModuleHandleW(nullptr),
                                         nullptr);
            for (int i = 0; i < kSvcSectionMax; ++i)
                SendMessageW(g_svc_list, LB_ADDSTRING, 0, (LPARAM)kSvcNames[i]);
            SendMessageW(g_svc_list, LB_SETCURSEL, g_svc_sel, 0);
            g_svc_text = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                         WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL |
                                             ES_MULTILINE | ES_READONLY | ES_AUTOVSCROLL,
                                         0, 0, 0, 0, h, (HMENU)IDC_SVC_TEXT, GetModuleHandleW(nullptr),
                                         nullptr);
            g_svc_refresh = CreateWindowW(L"BUTTON", L"刷新", WS_CHILD | WS_VISIBLE | WS_TABSTOP,
                                          0, 0, 0, 0, h, (HMENU)IDC_SVC_REFRESH,
                                          GetModuleHandleW(nullptr), nullptr);
            g_svc_copy = CreateWindowW(L"BUTTON", L"复制挂载命令", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0,
                                       h, (HMENU)IDC_SVC_COPY, GetModuleHandleW(nullptr), nullptr);
            g_svc_open = CreateWindowW(L"BUTTON", L"打开共享目录", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0,
                                       h, (HMENU)IDC_SVC_OPEN, GetModuleHandleW(nullptr), nullptr);
            g_svc_close = CreateWindowW(L"BUTTON", L"关闭", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0,
                                        0, 0, h, (HMENU)IDC_SVC_CLOSE, GetModuleHandleW(nullptr),
                                        nullptr);
            g_svc_chk1 = CreateWindowW(L"BUTTON", L"启用", WS_CHILD | WS_TABSTOP | BS_AUTOCHECKBOX,
                                       0, 0, 0, 0, h, (HMENU)IDC_SVC_CHK1, GetModuleHandleW(nullptr),
                                       nullptr);
            g_svc_chk2 = CreateWindowW(L"BUTTON", L"允许写入", WS_CHILD | WS_TABSTOP | BS_AUTOCHECKBOX,
                                       0, 0, 0, 0, h, (HMENU)IDC_SVC_CHK2, GetModuleHandleW(nullptr),
                                       nullptr);
            // S66：继电器配置表单（下拉选设备 + 5 个字段 + 保存/读回）
            g_svc_r_sel = CreateWindowW(L"COMBOBOX", L"",
                                        WS_CHILD | WS_TABSTOP | WS_VSCROLL | CBS_DROPDOWNLIST,
                                        0, 0, 0, 0, h, (HMENU)IDC_SVC_R_SEL,
                                        GetModuleHandleW(nullptr), nullptr);
            g_svc_r_name = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                           WS_CHILD | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, h,
                                           (HMENU)IDC_SVC_R_NAME, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_port = CreateWindowW(L"COMBOBOX", L"",
                                         WS_CHILD | WS_TABSTOP | WS_VSCROLL | CBS_DROPDOWNLIST, 0, 0,
                                         0, 0, h, (HMENU)IDC_SVC_R_PORT, GetModuleHandleW(nullptr),
                                         nullptr);
            g_svc_r_ch = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                         WS_CHILD | WS_TABSTOP | ES_AUTOHSCROLL | ES_NUMBER, 0, 0, 0,
                                         0, h, (HMENU)IDC_SVC_R_CH, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_baud = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                           WS_CHILD | WS_TABSTOP | ES_AUTOHSCROLL | ES_NUMBER, 0, 0,
                                           0, 0, h, (HMENU)IDC_SVC_R_BAUD, GetModuleHandleW(nullptr),
                                           nullptr);
            g_svc_r_delay = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                            WS_CHILD | WS_TABSTOP | ES_AUTOHSCROLL | ES_NUMBER, 0, 0,
                                            0, 0, h, (HMENU)IDC_SVC_R_DELAY, GetModuleHandleW(nullptr),
                                            nullptr);
            g_svc_r_en = CreateWindowW(L"BUTTON", L"启用", WS_CHILD | WS_TABSTOP | BS_AUTOCHECKBOX, 0,
                                       0, 0, 0, h, (HMENU)IDC_SVC_R_EN, GetModuleHandleW(nullptr),
                                       nullptr);
            g_svc_r_save = CreateWindowW(L"BUTTON", L"保存配置", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                         (HMENU)IDC_SVC_R_SAVE, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_load = CreateWindowW(L"BUTTON", L"读回", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                         (HMENU)IDC_SVC_R_LOAD, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_test = CreateWindowW(L"BUTTON", L"测脉冲", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0,
                                         h, (HMENU)IDC_SVC_R_TEST, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_lport = CreateWindowW(L"COMBOBOX", L"",
                                          WS_CHILD | WS_TABSTOP | WS_VSCROLL | CBS_DROPDOWNLIST, 0,
                                          0, 0, 0, h, (HMENU)IDC_SVC_R_LPORT,
                                          GetModuleHandleW(nullptr), nullptr);
            g_svc_r_io = CreateWindowW(L"BUTTON", L"IO 反转",
                                       WS_CHILD | WS_TABSTOP | BS_AUTOCHECKBOX, 0, 0, 0, 0, h,
                                       (HMENU)IDC_SVC_R_IO, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_tch = CreateWindowW(L"COMBOBOX", L"",
                                        WS_CHILD | WS_TABSTOP | WS_VSCROLL | CBS_DROPDOWNLIST, 0, 0,
                                        0, 0, h, (HMENU)IDC_SVC_R_TCH, GetModuleHandleW(nullptr),
                                        nullptr);
            g_svc_r_on = CreateWindowW(L"BUTTON", L"测 ON", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                       (HMENU)IDC_SVC_R_ON, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_off = CreateWindowW(L"BUTTON", L"测 OFF", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                        (HMENU)IDC_SVC_R_OFF, GetModuleHandleW(nullptr), nullptr);
            g_svc_r_del = CreateWindowW(L"BUTTON", L"删除设备", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                        (HMENU)IDC_SVC_R_DEL, GetModuleHandleW(nullptr), nullptr);
            const wchar_t* labs[7] = {L"名称", L"串口", L"通道", L"波特率", L"延时(ms)", L"Linux 串口", L"测试通道"};
            for (int i = 0; i < 7; ++i) {
                g_svc_r_lab[i] = CreateWindowW(L"STATIC", labs[i], WS_CHILD, 0, 0, 0, 0, h,
                                               (HMENU)(UINT_PTR)(i == 5 ? IDC_SVC_R_LAB5 : (i == 6 ? IDC_SVC_R_LAB6 : (IDC_SVC_R_LAB0 + i))),
                                               GetModuleHandleW(nullptr),
                                               nullptr);
                char lid[32] = {0};
                std::snprintf(lid, sizeof(lid), "lbl.svc.r.%d", i);
                ui_bridge_set_id(g_svc_r_lab[i], lid);
            }
            // S68：TFTP / NFS / TCP / 隧道详细参数（通用 11 字段，按页签换标签）
            for (int i = 0; i < kSvcFieldCount; ++i) {
                g_svc_flab[i] = CreateWindowW(L"STATIC", L"", WS_CHILD, 0, 0, 0, 0, h,
                                              (HMENU)(UINT_PTR)(IDC_SVC_F1 + 100 + i),
                                              GetModuleHandleW(nullptr), nullptr);
                char lid[32] = {0};
                std::snprintf(lid, sizeof(lid), "lbl.svc.f.%d", i);
                ui_bridge_set_id(g_svc_flab[i], lid);
                g_svc_f[i] = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                             WS_CHILD | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, h,
                                             (HMENU)(UINT_PTR)kSvcFieldIds[i],
                                             GetModuleHandleW(nullptr), nullptr);
            }
            for (int i = 0; i < 4; ++i)
                g_svc_fchk[i] = CreateWindowW(L"BUTTON", L"", WS_CHILD | WS_TABSTOP | BS_AUTOCHECKBOX,
                                              0, 0, 0, 0, h, (HMENU)(UINT_PTR)(IDC_SVC_FC1 + i),
                                              GetModuleHandleW(nullptr), nullptr);
            g_svc_fsave = CreateWindowW(L"BUTTON", L"保存参数", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0, h,
                                        (HMENU)IDC_SVC_FSAVE, GetModuleHandleW(nullptr), nullptr);
            g_svc_fstart = CreateWindowW(L"BUTTON", L"启动 Tunnel", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0,
                                         h, (HMENU)IDC_SVC_FSTART, GetModuleHandleW(nullptr), nullptr);
            g_svc_fstop = CreateWindowW(L"BUTTON", L"停止 Tunnel", WS_CHILD | WS_TABSTOP, 0, 0, 0, 0,
                                        h, (HMENU)IDC_SVC_FSTOP, GetModuleHandleW(nullptr), nullptr);
            for (HWND c : {g_svc_list, g_svc_text, g_svc_refresh, g_svc_copy, g_svc_open,
                           g_svc_close, g_svc_chk1, g_svc_chk2, g_svc_r_sel, g_svc_r_name,
                           g_svc_r_port, g_svc_r_ch, g_svc_r_baud, g_svc_r_delay, g_svc_r_en,
                           g_svc_r_save, g_svc_r_load, g_svc_r_test, g_svc_r_lport, g_svc_r_io, g_svc_r_tch,
                           g_svc_r_on, g_svc_r_off, g_svc_r_del, g_svc_r_lab[0],
                           g_svc_r_lab[1], g_svc_r_lab[2], g_svc_r_lab[3], g_svc_r_lab[4],
                           g_svc_r_lab[5], g_svc_r_lab[6], g_svc_f[0], g_svc_f[1], g_svc_f[2],
                           g_svc_f[3], g_svc_f[4], g_svc_f[5], g_svc_f[6], g_svc_f[7],
                           g_svc_f[8], g_svc_f[9], g_svc_f[10],
                           g_svc_flab[0], g_svc_flab[1], g_svc_flab[2], g_svc_flab[3],
                           g_svc_flab[4], g_svc_flab[5], g_svc_flab[6], g_svc_flab[7],
                           g_svc_flab[8], g_svc_flab[9], g_svc_flab[10],
                           g_svc_fchk[0], g_svc_fchk[1], g_svc_fchk[2], g_svc_fchk[3],
                           g_svc_fsave, g_svc_fstart, g_svc_fstop})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)f, TRUE);
            g_svc_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.svc");
            ui_bridge_set_id(g_svc_list, "svc.list");
            ui_bridge_set_id(g_svc_text, "svc.text");
            ui_bridge_set_id(g_svc_refresh, "btn.svc.refresh");
            ui_bridge_set_id(g_svc_copy, "btn.svc.copy");
            ui_bridge_set_id(g_svc_open, "btn.svc.open");
            ui_bridge_set_id(g_svc_close, "btn.svc.close");
            ui_bridge_set_id(g_svc_chk1, "chk.svc.enable");
            ui_bridge_set_id(g_svc_chk2, "chk.svc.allowwrite");
            ui_bridge_set_id(g_svc_r_sel, "svc.relay.sel");
            ui_bridge_set_id(g_svc_r_name, "svc.relay.name");
            ui_bridge_set_id(g_svc_r_port, "svc.relay.port");
            ui_bridge_set_id(g_svc_r_ch, "svc.relay.ch");
            ui_bridge_set_id(g_svc_r_baud, "svc.relay.baud");
            ui_bridge_set_id(g_svc_r_delay, "svc.relay.delay");
            ui_bridge_set_id(g_svc_r_en, "svc.relay.en");
            ui_bridge_set_id(g_svc_r_save, "svc.relay.save");
            ui_bridge_set_id(g_svc_r_load, "svc.relay.load");
            ui_bridge_set_id(g_svc_r_test, "svc.relay.test");
            ui_bridge_set_id(g_svc_r_lport, "svc.relay.lport");
            ui_bridge_set_id(g_svc_r_io, "svc.relay.io");
            ui_bridge_set_id(g_svc_r_tch, "svc.relay.tch");
            ui_bridge_set_id(g_svc_r_on, "svc.relay.on");
            ui_bridge_set_id(g_svc_r_off, "svc.relay.off");
            ui_bridge_set_id(g_svc_r_del, "svc.relay.del");
            static const char* kSvcFIds[kSvcFieldCount] = {
                "svc.f1", "svc.f2", "svc.f3", "svc.f4", "svc.f5", "svc.f6",
                "svc.f7", "svc.f8", "svc.f9", "svc.f10", "svc.f11"};
            for (int i = 0; i < kSvcFieldCount; ++i)
                ui_bridge_set_id(g_svc_f[i], kSvcFIds[i]);
            static const char* kSvcFcIds[4] = {"svc.fc1", "svc.fc2", "svc.fc3", "svc.fc4"};
            for (int i = 0; i < 4; ++i)
                ui_bridge_set_id(g_svc_fchk[i], kSvcFcIds[i]);
            ui_bridge_set_id(g_svc_fsave, "btn.svc.save_params");
            ui_bridge_set_id(g_svc_fstart, "btn.svc.tunnel_start");
            ui_bridge_set_id(g_svc_fstop, "btn.svc.tunnel_stop");
            svc_layout(h);
            return 0;
        }
        case WM_SIZE:
            svc_layout(h);
            return 0;
        case WM_CONTEXTMENU: {
            POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
            if (lp == (LPARAM)-1) {
                RECT rc{};
                GetWindowRect(g_svc_list, &rc);
                pt.x = rc.left + 20;
                pt.y = rc.top + 20;
            }
            show_ctx(h, pt, kSvcCtxMenu, CTX_N(kSvcCtxMenu), false);
            return 0;
        }
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_SVC_LIST && HIWORD(wp) == LBN_SELCHANGE) {
                int prev_sel = g_svc_sel;
                g_svc_sel = (int)SendMessageW(g_svc_list, LB_GETCURSEL, 0, 0);
                if (g_svc_sel != prev_sel) g_svc_note.clear();  // 切分区不残留旧提示
                svc_render();
                svc_sync();
                svc_layout(h);  // S103-BUG-22：独立服务窗切换分区必须重排，否则隧道页后续字段/按钮零尺寸
                return 0;
            }
            if (id == IDC_SVC_REFRESH) { svc_refresh(h, 0, 0, 0); return 0; }
            if (id >= CMD_SVC_CTX_NAME && id <= CMD_SVC_CTX_LAST) {
                if (id == CMD_SVC_CTX_REFRESH) { svc_refresh(h, 0, 0, 0); return 0; }
                std::wstring t;
                if (id == CMD_SVC_CTX_NAME) {
                    wchar_t buf[128]{};
                    int sel = (int)SendMessageW(g_svc_list, LB_GETCURSEL, 0, 0);
                    if (sel >= 0) SendMessageW(g_svc_list, LB_GETTEXT, sel, (LPARAM)buf);
                    t = buf;
                } else {
                    t = to_wide(g_svc_body[g_svc_sel]);
                }
                if (t.empty()) g_svc_note = L"没有可复制的内容";
                else if (!clip_put_text(h, t)) g_svc_note = L"复制失败：剪贴板被占用（锁屏时系统会拒绝）";
                else g_svc_note = L"已复制 " + std::to_wstring((int)t.size()) + L" 字";
                svc_render();
                return 0;
            }
            if (id == IDC_SVC_REFRESH) { svc_refresh(h, 0, 0, 0); return 0; }
            if (id == IDC_SVC_CLOSE || id == IDCANCEL) { svc_close_or_parent(h); return 0; }
            if (id == IDC_SVC_COPY) {   // NFS：挂载命令进剪贴板（锁屏时如实失败）
                cJSON* j = cJSON_Parse(g_svc_body[2].c_str());
                cJSON* mh = j ? cJSON_GetObjectItemCaseSensitive(j, "mount_hint") : nullptr;
                std::wstring cmd = cJSON_IsString(mh) ? to_wide(mh->valuestring) : L"";
                if (j) cJSON_Delete(j);
                if (cmd.empty()) { g_svc_note = L"没有挂载命令可复制"; svc_render(); return 0; }
                if (!OpenClipboard(h)) {
                    g_svc_note = L"复制失败：剪贴板被占用";
                } else {
                    EmptyClipboard();
                    HGLOBAL hg = GlobalAlloc(GMEM_MOVEABLE, (cmd.size() + 1) * sizeof(wchar_t));
                    if (hg) {
                        wchar_t* d = (wchar_t*)GlobalLock(hg);
                        if (d) {
                            memcpy(d, cmd.c_str(), (cmd.size() + 1) * sizeof(wchar_t));
                            GlobalUnlock(hg);
                            SetClipboardData(CF_UNICODETEXT, hg);
                            g_svc_note = L"挂载命令已复制";
                        }
                    }
                    CloseClipboard();
                }
                svc_render();
                return 0;
            }
            if (id == IDC_SVC_OPEN) {   // TFTP：打开共享目录
                cJSON* j = cJSON_Parse(g_svc_body[1].c_str());
                cJSON* r = j ? cJSON_GetObjectItemCaseSensitive(j, "root") : nullptr;
                std::wstring root = cJSON_IsString(r) ? to_wide(r->valuestring) : L"";
                if (j) cJSON_Delete(j);
                if (!root.empty()) ShellExecuteW(nullptr, L"open", root.c_str(), nullptr, nullptr,
                                                 SW_SHOWNORMAL);
                else g_svc_note = L"没读到 TFTP 根目录";
                svc_render();
                return 0;
            }
            if (id == IDC_SVC_CHK1) {
                // L-49：开关只下发 enable；缓存未保存编辑，svc_on_done 后再写回。
                int on = (SendMessageW(g_svc_chk1, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
                if (g_svc_sel == 3) {
                    // S103-BUG-21：TCP 转发的 enable 依赖同表单的板侧网段，不能在用户还没点保存时
                    // 用旧配置抢先下发（会出现必然的 400/500，且覆盖保存提示）。与其它字段一起保存。
                    // S105-BUG-1：svc_render 会按后端真值重填表单；勾选前先缓存未保存字段再写回。
                    for (int i = 0; i < kSvcFieldCount; ++i) g_svc_keep_val[i] = svc_f_text(g_svc_f[i]);
                    g_svc_note = (std::wstring(on ? L"已勾选「启用 TCP 转发」" : L"已取消勾选「启用 TCP 转发」") +
                                  L"，点击「保存参数」后生效");
                    svc_render();
                    for (int i = 0; i < kSvcFieldCount; ++i) {
                        if (!g_svc_f[i] || !IsWindowVisible(g_svc_f[i])) continue;
                        SetWindowTextW(g_svc_f[i], g_svc_keep_val[i].c_str());
                    }
                    SendMessageW(g_svc_chk1, BM_SETCHECK, on ? BST_CHECKED : BST_UNCHECKED, 0);
                    return 0;
                }
                g_svc_keep_fields = true;
                for (int i = 0; i < kSvcFieldCount; ++i) g_svc_keep_val[i] = svc_f_text(g_svc_f[i]);
                if (g_svc_sel == 1) svc_refresh(h, 1, on, 0);
                else if (g_svc_sel == 2) svc_refresh(h, 3, on, 0);
                return 0;
            }
            if (id == IDC_SVC_CHK2) {
                int on = (SendMessageW(g_svc_chk2, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
                svc_refresh(h, 2, on, 0);
                return 0;
            }
            if (id == IDC_SVC_FSAVE) { svc_detail_action(h, 0); return 0; }
            if (id == IDC_SVC_FSTART) { svc_detail_action(h, 1); return 0; }
            if (id == IDC_SVC_FSTOP) { svc_detail_action(h, 2); return 0; }
            if (id == IDC_SVC_R_SEL && HIWORD(wp) == CBN_SELCHANGE) {
                svc_relay_fill(L"");
                return 0;
            }
            if (id == IDC_SVC_R_CH && HIWORD(wp) == EN_CHANGE) {
                int chn = svc_ctl_int(g_svc_r_ch, 1);
                svc_relay_tch_fill(chn, svc_ctl_int(g_svc_r_tch, 1));
                return 0;
            }
            if (id == IDC_SVC_R_SAVE) { svc_relay_post(h); return 0; }
            if (id == IDC_SVC_R_LOAD) { svc_refresh(h, 0, 0, 0); return 0; }
            if (id == IDC_SVC_R_TEST) { svc_relay_test(h, "pulse", L"测脉冲"); return 0; }
            if (id == IDC_SVC_R_ON) { svc_relay_test(h, "hold_on", L"测 ON（一直吸合）"); return 0; }
            if (id == IDC_SVC_R_OFF) { svc_relay_test(h, "hold_off", L"测 OFF（一直松开）"); return 0; }
            if (id == IDC_SVC_R_DEL) { svc_relay_del(h); return 0; }
            return 0;
        }
        case WM_KEYDOWN:
            if (wp == VK_ESCAPE) { svc_close_or_parent(h); return 0; }
            return 0;
        case WM_CLOSE:
            svc_close_or_parent(h);
            return 0;
        case WM_DESTROY:
            g_svc_dlg = nullptr;
            g_svc_hwnd = 0;
            g_svc_list = g_svc_text = nullptr;
            g_svc_refresh = g_svc_copy = g_svc_open = g_svc_close = nullptr;
            g_svc_chk1 = g_svc_chk2 = nullptr;
            g_svc_r_sel = g_svc_r_name = g_svc_r_port = nullptr;
            g_svc_r_ch = g_svc_r_baud = g_svc_r_delay = nullptr;
            g_svc_r_en = g_svc_r_save = g_svc_r_load = g_svc_r_test = nullptr;
            g_svc_r_lport = g_svc_r_io = g_svc_r_tch = nullptr;
            g_svc_r_on = g_svc_r_off = g_svc_r_del = nullptr;
            for (int i = 0; i < 7; ++i) g_svc_r_lab[i] = nullptr;
            for (int i = 0; i < kSvcFieldCount; ++i) { g_svc_f[i] = nullptr; g_svc_flab[i] = nullptr; }
            for (int i = 0; i < 4; ++i) g_svc_fchk[i] = nullptr;
            g_svc_fsave = g_svc_fstart = g_svc_fstop = nullptr;
            return 0;
        case WM_CTLCOLORSTATIC:
            SetBkMode((HDC)wp, TRANSPARENT);
            SetTextColor((HDC)wp, RGB(56, 56, 56));
            return (LRESULT)GetSysColorBrush(COLOR_BTNFACE);
        case kMsgSvcDone:
            svc_on_done((SvcJob*)lp);
            return 0;
        default:
            break;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void svc_dialog_open(HWND owner, int section, bool embed) {
    if (g_svc_dlg) {
        if (embed) {
            ctl_embed(g_svc_dlg, owner);
            g_svc_embedded = true;
            g_svc_sel = section;
            svc_render();
            svc_sync();
            svc_layout(g_svc_dlg);
            if (g_svc_close) ShowWindow(g_svc_close, SW_HIDE);
            return;
        }
        ShowWindow(g_svc_dlg, SW_SHOW);
        SetForegroundWindow(g_svc_dlg);
        g_svc_sel = section;
        svc_render();
        svc_sync();
        svc_layout(g_svc_dlg);
        return;
    }
    g_svc_embedded = embed;   // S76：嵌入时隐藏左侧分区列表，由宿主窗口页签导航
    g_svc_sel = section;
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(820, dpi, 96), hgt = MulDiv(560, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hgt, &x, &y, 8);
    g_svc_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kSvcDlgClass, L"服务面 · 继电器 / 文件服务 / 转发 / 隧道",
                                WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hgt,
                                GetParent(owner) ? GetParent(owner) : owner, nullptr,
                                GetModuleHandleW(nullptr), nullptr);
    if (!g_svc_dlg) return;
    sb3::theme::attach(g_svc_dlg);   // S43：对话框控件挂主题自绘
    if (!embed) {
        ShowWindow(g_svc_dlg, SW_SHOW);
        UpdateWindow(g_svc_dlg);
    }
    svc_layout(g_svc_dlg);
    g_svc_note = L"读取中…";
    svc_render();
    svc_sync();
    svc_layout(g_svc_dlg);
    svc_refresh(g_svc_dlg, 0, 0, 0);
    if (g_svc_close) ShowWindow(g_svc_close, embed ? SW_HIDE : SW_SHOW);
    if (!embed) SetForegroundWindow(g_svc_dlg);
}

// 控制中心选项卡切换：只换服务面分区，不重开窗口、不重拉数据
void svc_set_section(int sec) {
    if (sec < 0 || sec >= kSvcSectionMax) return;
    // S102-BUG-15：切换页签后不沿用上一页的保存/报错提示，避免旧状态显示在新页面上。
    if (g_svc_sel != sec) g_svc_note = L"已切换分区（点「刷新」获取最新状态）";
    g_svc_sel = sec;
    if (g_svc_list) SendMessageW(g_svc_list, LB_SETCURSEL, (WPARAM)sec, 0);
    // S71：先按新页签更新按钮/字段可见性，再排版；否则底部沿用上一页的按钮可见状态，
    //       「复制挂载命令」和「打开共享目录」会压在同一坐标。
    svc_render();
    svc_sync();
    if (g_svc_dlg) svc_layout(g_svc_dlg);
}

