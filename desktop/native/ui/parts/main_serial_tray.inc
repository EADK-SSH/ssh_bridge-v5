// S74 模块：main_serial_tray.inc（从 main_dialogs_b.inc 原样切出）
// ======================= S24：串口设备枚举（GET /serial/ports） =======================
// 后端返回 [{device,path}]；壳侧缓存成下拉项，通道参数对话框直接用（可手填，也可选）。
const UINT kMsgPortsDone = WM_APP + 0x0A01;
std::vector<std::wstring> g_ports;
int g_ports_fetches = 0;
int g_ports_err = 0;
std::wstring g_ports_note;

struct PortsJob {
    HWND hwnd = nullptr;
    int host = 0;
    std::vector<std::wstring> items;
    int ok = 0;
};

void ports_thread_impl(PortsJob* j) {
    const HostTarget& t = kHosts[j->host];
    std::string body;
    int ms = 0;
    if (http_get_path(t, L"/serial/ports", &body, &ms) && !body.empty()) {
        cJSON* a = cJSON_Parse(body.c_str());
        if (cJSON_IsArray(a)) {
            cJSON* it = nullptr;
            cJSON_ArrayForEach(it, a) {
                cJSON* d = cJSON_GetObjectItemCaseSensitive(it, "device");
                cJSON* p2 = cJSON_GetObjectItemCaseSensitive(it, "path");
                if (!cJSON_IsString(d)) continue;
                std::wstring nm = to_wide(d->valuestring);
                if (cJSON_IsString(p2) && p2->valuestring && *p2->valuestring) {
                    std::wstring pth = to_wide(p2->valuestring);
                    size_t pos = pth.find_last_of(L'\\');
                    if (pos != std::wstring::npos && pos + 1 < pth.size())
                        nm += std::wstring(L"（") + pth.substr(pos + 1) + L"）";
                }
                j->items.push_back(nm);
            }
            j->ok = 1;
        }
        if (a) cJSON_Delete(a);
    }
    PostMessageW(j->hwnd, kMsgPortsDone, 0, (LPARAM)j);
}

void start_ports_fetch(HWND hwnd, int host) {
    PortsJob* j = new PortsJob();
    j->hwnd = hwnd;
    j->host = host;
    HANDLE th = CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            ports_thread_impl((PortsJob*)p);
            return 0;
        },
        j, 0, nullptr);
    if (th) CloseHandle(th);
    else delete j;
}

void ports_apply(PortsJob* j) {
    if (!j) return;
    if (j->ok) {
        g_ports = j->items;
        ++g_ports_fetches;
        g_ports_err = 0;
        g_ports_note = L"已枚举 " + std::to_wstring((int)g_ports.size()) + L" 个串口";
    } else {
        ++g_ports_err;
        g_ports_note = L"枚举串口失败（后端不可达？）";
    }
    delete j;
}

// ======================= S39：串口热插拔监听 + 自动跟随 + 发送按键序列 =======================
// 后端零改动：/serial/ports（枚举串口设备）、/status（running 真值）、/send_keys（按键序列）。
// 口径：监听只「报」不「改配置」——发现新串口只提示，绝不偷偷加通道（v3 也是弹一下由人决定）；
//      自动跟随默认关，开也只跟随 state=running 的通道，且 3 秒冷却，不跟用户手选抢。
const UINT kMsgWatchDone = WM_APP + 0x0B01;
const UINT kMsgSeqDone = WM_APP + 0x0B02;   // LPARAM = SeqJob*
const UINT_PTR kTimerWatch = 4109;   // S53：原来是 4108，和 kTimerFlush 撞号 → WM_TIMER 全被 flush 分支吃掉，串口监听 3s 轮询一次都没跑
bool g_watch_enabled = true;     // 默认开：插上板子就能在状态栏看见
bool g_follow_enabled = false;   // 默认关：不抢用户当前选中的通道
bool g_watch_busy = false;
bool g_watch_baselined = false;
bool g_auto_discover_serial = true;   // 对齐 default.auto_discover_serial（网页同款弹窗）
int g_watch_polls = 0;
int g_watch_new = 0;
int g_watch_gone = 0;
int g_follow_switches = 0;
unsigned long long g_follow_tick = 0;
std::vector<std::wstring> g_watch_ports;
std::wstring g_watch_note = L"串口监听：尚未轮询";
std::wstring g_follow_last;

struct WatchJob {
    HWND hwnd = nullptr;
    int host = 0;
    std::vector<std::wstring> ports;
    int ports_ok = 0;
    std::vector<std::wstring> rname;
    std::vector<std::wstring> rtype;
    std::vector<int> rrunning;
    int status_ok = 0;
    int auto_disc = -1;   // -1=未读到；0/1=配置值
};

DWORD WINAPI watch_thread(LPVOID param) {
    WatchJob* j = static_cast<WatchJob*>(param);
    if (!j) return 0;
    const HostTarget& t = kHosts[j->host];
    std::string body;
    int ms = 0;
    // 跟网页一样读 default.auto_discover_serial；失败则沿用本机缓存
    if (http_get_path(t, L"/config/basic", &body, &ms) && !body.empty()) {
        cJSON* o = cJSON_Parse(body.c_str());
        cJSON* def = o ? cJSON_GetObjectItemCaseSensitive(o, "default") : nullptr;
        cJSON* v = def ? cJSON_GetObjectItemCaseSensitive(def, "auto_discover_serial") : nullptr;
        if (!v && o) v = cJSON_GetObjectItemCaseSensitive(o, "auto_discover_serial");
        if (cJSON_IsBool(v) || cJSON_IsNumber(v))
            j->auto_disc = cJSON_IsTrue(v) || (cJSON_IsNumber(v) && v->valuedouble != 0) ? 1 : 0;
        if (o) cJSON_Delete(o);
    }
    body.clear();
    if (http_get_path(t, L"/serial/ports", &body, &ms) && !body.empty()) {
        cJSON* a = cJSON_Parse(body.c_str());
        if (cJSON_IsArray(a)) {
            cJSON* it = nullptr;
            cJSON_ArrayForEach(it, a) {
                cJSON* d = cJSON_GetObjectItemCaseSensitive(it, "device");
                if (cJSON_IsString(d) && d->valuestring && d->valuestring[0])
                    j->ports.push_back(to_wide(d->valuestring));
            }
            j->ports_ok = 1;
        }
        if (a) cJSON_Delete(a);
    }
    body.clear();
    if (http_get_path(t, L"/status", &body, &ms) && !body.empty()) {
        cJSON* o = cJSON_Parse(body.c_str());
        cJSON* br = o ? cJSON_GetObjectItemCaseSensitive(o, "bridges") : nullptr;
        if (cJSON_IsArray(br)) {
            cJSON* it = nullptr;
            cJSON_ArrayForEach(it, br) {
                cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "board_name");
                cJSON* ty = cJSON_GetObjectItemCaseSensitive(it, "channel_type");
                cJSON* rn = cJSON_GetObjectItemCaseSensitive(it, "running");
                if (!cJSON_IsString(nm) || !nm->valuestring || !nm->valuestring[0]) continue;
                j->rname.push_back(to_wide(nm->valuestring));
                std::wstring tw = cJSON_IsString(ty) ? to_wide(ty->valuestring)
                                                     : std::wstring(L"serial");
                tw = chan_type_ui(tw);
                j->rtype.push_back(tw);
                j->rrunning.push_back(cJSON_IsTrue(rn) ? 1 : 0);
            }
            j->status_ok = 1;
        }
        if (o) cJSON_Delete(o);
    }
    if (j->hwnd) PostMessageW(j->hwnd, kMsgWatchDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_watch(HWND hwnd, int host) {
    if (g_watch_busy) return;
    WatchJob* j = new WatchJob();
    if (!j) return;
    j->hwnd = hwnd;
    j->host = host;
    g_watch_busy = true;
    HANDLE th = CreateThread(nullptr, 0, watch_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        g_watch_busy = false;
        delete j;
    }
}

// 通道列表里按名字选中（自动跟随要把「选中行」和「终端绑定」一起对齐，否则 500ms 的
// term_sync_selection 会把这行又当成用户手选）
bool chan_select_by_name(const std::wstring& name) {
    if (!g_list[0] || name.empty()) return false;
    int n = ListView_GetItemCount(g_list[0]);
    for (int i = 0; i < n; ++i) {
        wchar_t buf[256] = {0};
        LVITEMW it{};
        it.iSubItem = CHCOL_NAME;
        it.pszText = buf;
        it.cchTextMax = 255;
        SendMessageW(g_list[0], LVM_GETITEMTEXTW, i, (LPARAM)&it);
        if (name != buf) continue;
        ListView_SetItemState(g_list[0], i, LVIS_SELECTED | LVIS_FOCUSED,
                              LVIS_SELECTED | LVIS_FOCUSED);
        ListView_EnsureVisible(g_list[0], i, FALSE);
        return true;
    }
    return false;
}

// 先点屏 → 左栏选中行自动切到这个屏绑定的通道；程序同步不触发“选中=绑定”
void pane_sync_list_selection() {
    // 单窗格也要同步：从四分屏（焦点在某分屏）切回单窗格时，若不把左栏选中行
    // 拉回主会话 g.cur_chan，列表高亮/状态栏「当前」会停在旧分屏通道上。
    if (!g_list[0]) return;
    int pi = pane_focus_index();
    std::wstring want = (pi == 0) ? g.cur_chan
                                  : (g_pane[pi] ? pane_view(g_pane[pi])->chan : std::wstring());
    g_pane_sel_sync = true;
    if (!want.empty() && chan_select_by_name(want)) {
        g.ch_sel = ListView_GetNextItem(g_list[0], -1, LVNI_SELECTED);
    } else {
        g.ch_sel = -1;
        ListView_SetItemState(g_list[0], -1, 0, LVIS_SELECTED | LVIS_FOCUSED);
    }
    g_pane_sel_sync = false;
    g.sel_name = want;   // 挡住 500ms 兜底 term_sync_selection 的误绑定
    update_status();
}

void watch_apply(WatchJob* j) {
    g_watch_busy = false;
    if (!j) return;
    ++g_watch_polls;
    if (j->auto_disc >= 0) g_auto_discover_serial = (j->auto_disc != 0);
    if (j->ports_ok) {
        if (!g_watch_baselined) {
            // 第一轮只建基线：开壳前就插着的端口不能算「刚刚接入」
            g_watch_baselined = true;
            g_watch_ports = j->ports;
            g_watch_note = L"串口监听：基线 " + std::to_wstring((int)g_watch_ports.size()) +
                           L" 个端口（已有端口不计接入）";
        } else {
            std::wstring neu;
            for (size_t i = 0; i < j->ports.size(); ++i) {
                bool had = false;
                for (size_t k = 0; k < g_watch_ports.size(); ++k)
                    if (g_watch_ports[k] == j->ports[i]) { had = true; break; }
                if (!had) {
                    ++g_watch_new;
                    if (neu.empty()) neu = j->ports[i];
                    g_watch_note = L"新串口接入：" + j->ports[i];
                    g.note = g_watch_note;
                }
            }
            for (size_t i = 0; i < g_watch_ports.size(); ++i) {
                bool still = false;
                for (size_t k = 0; k < j->ports.size(); ++k)
                    if (g_watch_ports[i] == j->ports[k]) { still = true; break; }
                if (!still) {
                    ++g_watch_gone;
                    g_watch_note = L"串口断开：" + g_watch_ports[i];
                    g.note = g_watch_note;
                }
            }
            g_watch_ports = j->ports;
            // 对齐网页：auto_discover_serial 且弹窗未开 → 弹出新建串口板卡并预选该口
            if (!neu.empty() && g_auto_discover_serial && !g_chan_dlg && g_main)
                chan_dialog_open(g_main, true, L"", L"串口", neu);
        }
    }
    // 自动跟随：只认 running 的通道；当前已绑的就是它就不动，3 秒内不重复抢
    if (g_follow_enabled && j->status_ok && g_panes <= 1) {   // S72：分屏时通道固定，不自动跟随抢通道
        for (size_t i = 0; i < j->rname.size(); ++i) {
            if (!j->rrunning[i]) continue;
            if (j->rname[i] == g.cur_chan) continue;
            if (GetTickCount64() - g_follow_tick < 3000) break;
            bool listed = chan_select_by_name(j->rname[i]);
            term_bind(j->rname[i], j->rtype[i], 1);
            g.sel_name = j->rname[i];
            g_follow_tick = GetTickCount64();
            ++g_follow_switches;
            g_follow_last = j->rname[i];
            g.note = L"自动跟随：切到运行中的 " + j->rname[i] +
                     (listed ? L"" : L"（列表里没有同名行，仅绑定终端）");
            break;
        }
    }
    if (g_main) {
        update_status();
        rebuild_state_json();
    }
    delete j;
}

// 菜单勾选态与布尔真值同步（否则勾了看不出、断言也没法从菜单回读）
void menu_sync_checks(HWND hwnd) {
    HMENU bar = GetMenu(hwnd);
    if (!bar) return;
    CheckMenuItem(bar, CMD_FILE_TRAY_TOGGLE,
                  MF_BYCOMMAND | (g_close_to_tray ? MF_CHECKED : MF_UNCHECKED));
    CheckMenuItem(bar, CMD_TOOL_WATCH_TOGGLE,
                  MF_BYCOMMAND | (g_watch_enabled ? MF_CHECKED : MF_UNCHECKED));
    CheckMenuItem(bar, CMD_TOOL_FOLLOW_TOGGLE,
                  MF_BYCOMMAND | (g_follow_enabled ? MF_CHECKED : MF_UNCHECKED));
    CheckMenuItem(bar, CMD_VIEW_STATUS_TOGGLE,
                  MF_BYCOMMAND | (g_status_show ? MF_CHECKED : MF_UNCHECKED));
    CheckMenuItem(bar, CMD_VIEW_CARET_BLINK,
                  MF_BYCOMMAND | (g_caret_blink ? MF_CHECKED : MF_UNCHECKED));
}

// ---------------- 发送按键序列面板（POST /send_keys） ----------------
const wchar_t* kSeqDlgClass = L"SbSeqWnd";
HWND g_seq_dlg = nullptr;
HWND g_seq_keys = nullptr;
HWND g_seq_dur = nullptr;
HWND g_seq_int = nullptr;
HWND g_seq_once = nullptr;
HWND g_seq_l1 = nullptr;
HWND g_seq_l2 = nullptr;
HWND g_seq_l3 = nullptr;
HWND g_seq_tip = nullptr;
HWND g_seq_status = nullptr;
HWND g_seq_send = nullptr;
HWND g_seq_clear = nullptr;
HWND g_seq_close = nullptr;
int g_seq_sends = 0;
int g_seq_ok = 0;
int g_seq_err = 0;
std::wstring g_seq_note = L"就绪 · 序列示例 <Enter> <Tab> <C-c>，延迟用 <200>";
int g_seq_owner_host = 0;
std::wstring g_seq_owner_chan;

// S87：单次模式只按 interval 逐 token 发一遍，duration 不参与；把时长框置灰，
// 避免用户误以为“时长 7s”仍会重复 7 秒（旧行为会把整段命令重复几十次）。
void seq_sync_once_state() {
    if (!g_seq_once || !g_seq_dur) return;
    bool once = SendMessageW(g_seq_once, BM_GETCHECK, 0, 0) == BST_CHECKED;
    EnableWindow(g_seq_dur, !once);
}

void seq_render() {
    if (!g_seq_status) return;
    std::wstring s = g_seq_note;
    if (g_seq_tip) {
        wchar_t b[512];
        std::swprintf(b, 512, L"通道 %ls · 已发 %d 次（成功 %d / 失败 %d）",
                      g_seq_owner_chan.empty() ? L"（未选）" : g_seq_owner_chan.c_str(),
                      g_seq_sends, g_seq_ok, g_seq_err);
        SetWindowTextW(g_seq_tip, b);
    }
    SetWindowTextW(g_seq_status, s.c_str());
}

void seq_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int pad = D(14), bh = D(28), row = D(30);
    int W = rc.right, H = rc.bottom;
    int by = H - pad - bh;
    MoveWindow(g_seq_tip, pad, D(8), W - pad * 2, D(20), TRUE);
    MoveWindow(g_seq_l1, pad, D(34), D(220), D(18), TRUE);
    MoveWindow(g_seq_keys, pad, D(54), W - pad * 2, row, TRUE);
    MoveWindow(g_seq_l2, pad, D(92), D(90), D(18), TRUE);
    MoveWindow(g_seq_dur, pad + D(70), D(90), D(70), row, TRUE);
    MoveWindow(g_seq_l3, pad + D(160), D(92), D(90), D(18), TRUE);
    MoveWindow(g_seq_int, pad + D(230), D(90), D(70), row, TRUE);
    MoveWindow(g_seq_once, pad + D(310), D(88), D(150), D(24), TRUE);
    MoveWindow(g_seq_status, pad, by - D(30), W - pad * 2, D(20), TRUE);
    MoveWindow(g_seq_send, pad, by, D(96), bh, TRUE);
    MoveWindow(g_seq_clear, pad + D(104), by, D(96), bh, TRUE);
    MoveWindow(g_seq_close, W - pad - D(96), by, D(96), bh, TRUE);
}

std::wstring seq_keys_text() {
    std::wstring s;
    if (!g_seq_keys) return s;
    int n = GetWindowTextLengthW(g_seq_keys);
    if (n <= 0) return s;
    s.assign((size_t)n, L'\0');
    GetWindowTextW(g_seq_keys, &s[0], n + 1);
    return s;
}

std::wstring seq_num_text(HWND h, const wchar_t* def) {
    wchar_t buf[32] = {0};
    if (h) GetWindowTextW(h, buf, 31);
    for (const wchar_t* p = buf; *p; ++p) {
        bool okc = (*p >= L'0' && *p <= L'9') || *p == L'.';
        if (!okc) return std::wstring(def);
    }
    return std::wstring(buf[0] ? buf : def);
}

struct SeqJob {
    HWND hwnd = nullptr;
    int idx = 0;
    std::string body;
    int code = 0;
};

DWORD WINAPI seq_thread(LPVOID param) {
    SeqJob* j = static_cast<SeqJob*>(param);
    if (!j) return 0;
    j->code = http_post_json(kHosts[j->idx], L"/send_keys", j->body, nullptr, 15000);
    /* /send_keys 是 job 队列：后端要等 duration 秒才回包；默认 1.5s 会误报 HTTP 0，
       即使字节已经发出。S87：这里单独放宽到 15s，避免“发送成功却报失败”。 */
    if (j->hwnd) PostMessageW(j->hwnd, kMsgSeqDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void seq_send(HWND h) {
    std::wstring keys = seq_keys_text();
    if (keys.empty()) {
        g_seq_note = L"发送按键序列：先在输入框里写序列（例 <Enter> 或 abc<Enter>）";
        seq_render();
        return;
    }
    std::wstring ch = term_focus_chan();
    if (ch.empty()) {
        g_seq_note = L"发送按键序列：先在通道列表里选一个通道";
        seq_render();
        return;
    }
    if (g.host_probe != 2) {
        g_seq_note = L"发送按键序列：主机来源不可达";
        seq_render();
        return;
    }
    g_seq_owner_host = g.host_sel;
    g_seq_owner_chan = ch;
    std::wstring dur = seq_num_text(g_seq_dur, L"7");
    std::wstring itv = seq_num_text(g_seq_int, L"0.1");
    bool once = !g_seq_once ||
                SendMessageW(g_seq_once, BM_GETCHECK, 0, 0) == BST_CHECKED;
    SeqJob* j = new SeqJob();
    j->hwnd = GetParent(h);
    j->idx = g_seq_owner_host;
    j->body = "{\"link\":\"" + json_escape(to_utf8(g_seq_owner_chan)) +
              "\",\"keys\":\"" + json_escape(to_utf8(keys)) +
              "\",\"duration\":\"" + json_escape(to_utf8(dur)) +
              "\",\"interval\":\"" + json_escape(to_utf8(itv)) +
              "\",\"once\":" + (once ? "true" : "false") + "}";
    g_seq_sends++;
    g_seq_note = (once ? L"已提交单次序列：" : L"已提交持续序列：") + keys +
                 L"（间隔 " + itv + L"s）";
    g.note = g_seq_note;
    rebuild_state_json();
    seq_render();
    HANDLE th = CreateThread(nullptr, 0, seq_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        ++g_seq_err;
        g_seq_note = L"发送按键序列：线程创建失败";
        delete j;
        seq_render();
    }
}

void seq_open(HWND hwnd) {
    if (!g_seq_dlg) {
        int dpi = g.dpi ? g.dpi : 96;
        int w = MulDiv(560, dpi, 96), hgt = MulDiv(240, dpi, 96);
        int x = 0, y = 0;
        dialog_fit_to_work(hwnd, &w, &hgt, &x, &y, 8);
        g_seq_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kSeqDlgClass,
                                    L"发送按键序列（POST /send_keys）",
                                    WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hgt, hwnd,
                                    nullptr, GetModuleHandleW(nullptr), nullptr);
        if (!g_seq_dlg) return;
    }
    g_seq_owner_chan = term_focus_chan();
    seq_layout(g_seq_dlg);
    seq_render();
    sb3::theme::attach(g_seq_dlg);   // S43：对话框控件挂主题自绘
    ShowWindow(g_seq_dlg, SW_SHOW);
    UpdateWindow(g_seq_dlg);
    SetForegroundWindow(g_seq_dlg);
    if (g_seq_keys) SetFocus(g_seq_keys);
}

LRESULT CALLBACK seq_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题（底色 + 子控件文字色）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            g_seq_tip = CreateWindowW(L"STATIC", L"", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h,
                                      (HMENU)IDC_SEQ_TIP, GetModuleHandleW(nullptr), nullptr);
            g_seq_l1 = CreateWindowW(L"STATIC", L"按键序列（<Enter> <Tab> <C-c>）", WS_CHILD | WS_VISIBLE,
                                     0, 0, 0, 0, h, (HMENU)IDC_SEQ_L1, GetModuleHandleW(nullptr),
                                     nullptr);
            g_seq_keys = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                         WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0,
                                         0, h, (HMENU)IDC_SEQ_KEYS, GetModuleHandleW(nullptr), nullptr);
            g_seq_l2 = CreateWindowW(L"STATIC", L"时长(s)", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h,
                                     (HMENU)IDC_SEQ_L2, GetModuleHandleW(nullptr), nullptr);
            g_seq_dur = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"7",
                                        WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_NUMBER, 0, 0, 0, 0, h,
                                        (HMENU)IDC_SEQ_DUR, GetModuleHandleW(nullptr), nullptr);
            g_seq_l3 = CreateWindowW(L"STATIC", L"间隔(s)", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h,
                                     (HMENU)IDC_SEQ_L3, GetModuleHandleW(nullptr), nullptr);
            g_seq_int = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"0.1",
                                        WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h,
                                        (HMENU)IDC_SEQ_INT, GetModuleHandleW(nullptr), nullptr);
            g_seq_once = CreateWindowW(L"BUTTON", L"只发一次（推荐）",
                                       WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_AUTOCHECKBOX, 0, 0, 0,
                                       0, h, (HMENU)IDC_SEQ_ONCE, GetModuleHandleW(nullptr), nullptr);
            SendMessageW(g_seq_once, BM_SETCHECK, BST_CHECKED, 0);
            seq_sync_once_state();
            g_seq_status = CreateWindowW(L"STATIC", L"", WS_CHILD | WS_VISIBLE | SS_PATHELLIPSIS, 0, 0,
                                         0, 0, h, (HMENU)IDC_SEQ_STATUS, GetModuleHandleW(nullptr),
                                         nullptr);
            g_seq_send = CreateWindowW(L"BUTTON", L"发送", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0,
                                       0, h, (HMENU)IDC_SEQ_SEND, GetModuleHandleW(nullptr), nullptr);
            g_seq_clear = CreateWindowW(L"BUTTON", L"清空", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0,
                                        0, h, (HMENU)IDC_SEQ_CLEAR, GetModuleHandleW(nullptr), nullptr);
            g_seq_close = CreateWindowW(L"BUTTON", L"关闭", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0,
                                        0, h, (HMENU)IDC_SEQ_CLOSE, GetModuleHandleW(nullptr), nullptr);
            for (HWND w : {g_seq_tip, g_seq_l1, g_seq_l2, g_seq_l3, g_seq_status})
                SendMessageW(w, WM_SETFONT, (WPARAM)f, TRUE);
            for (HWND w : {g_seq_keys, g_seq_dur, g_seq_int})
                SendMessageW(w, WM_SETFONT, (WPARAM)f, TRUE);
            for (HWND w : {g_seq_send, g_seq_clear, g_seq_close, g_seq_once})
                SendMessageW(w, WM_SETFONT, (WPARAM)f, TRUE);
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.seq");
            ui_bridge_set_id(g_seq_keys, "seq.keys");
            ui_bridge_set_id(g_seq_l1, "seq.lbl.keys");
            ui_bridge_set_id(g_seq_l2, "seq.lbl.dur");
            ui_bridge_set_id(g_seq_l3, "seq.lbl.int");
            ui_bridge_set_id(g_seq_dur, "seq.dur");
            ui_bridge_set_id(g_seq_int, "seq.int");
            ui_bridge_set_id(g_seq_once, "chk.seq.once");
            ui_bridge_set_id(g_seq_tip, "seq.tip");
            ui_bridge_set_id(g_seq_status, "seq.status");
            ui_bridge_set_id(g_seq_send, "btn.seq.send");
            ui_bridge_set_id(g_seq_clear, "btn.seq.clear");
            ui_bridge_set_id(g_seq_close, "btn.seq.close");
            return 0;
        }
        case WM_SIZE:
            seq_layout(h);
            return 0;
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_SEQ_ONCE && HIWORD(wp) == BN_CLICKED) {
                seq_sync_once_state();
                bool once = SendMessageW(g_seq_once, BM_GETCHECK, 0, 0) == BST_CHECKED;
                g_seq_note = once ? L"单次模式：时长不生效，按间隔逐 token 发送一遍"
                                  : L"持续模式：按时长重复发送，直到超时或停止";
                seq_render();
                return 0;
            }
            if (id == IDC_SEQ_SEND) { seq_send(h); return 0; }
            if (id == IDC_SEQ_CLEAR || id == CMD_SEQ_CLEAR || id == CMD_SEQ_CTX_CLEAR) {
                if (g_seq_keys) SetWindowTextW(g_seq_keys, L"");
                g_seq_note = L"序列已清空";
                seq_render();
                return 0;
            }
            if (id == IDC_SEQ_CLOSE || id == CMD_SEQ_CLOSE) { DestroyWindow(h); return 0; }
            if (id == CMD_SEQ_CTX_COPY_KEYS) {
                bool ok = clip_put_text(h, seq_keys_text());
                g_seq_note = ok ? L"已复制序列文本" : L"复制失败（剪贴板被占用）";
                seq_render();
                return 0;
            }
            if (id == CMD_SEQ_CTX_COPY_CMD) {
                std::wstring keys = seq_keys_text();
                bool ok = clip_put_text(h, L"POST /send_keys {\"keys\":\"" + keys + L"\"}");
                g_seq_note = ok ? L"已复制等价说明" : L"复制失败（剪贴板被占用）";
                seq_render();
                return 0;
            }
            return 0;
        }
        case WM_CONTEXTMENU: {
            POINT pt{};
            GetCursorPos(&pt);
            show_ctx(h, pt, kSeqCtxMenu, CTX_N(kSeqCtxMenu), false);
            return 0;
        }
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            g_seq_dlg = nullptr;
            g_seq_keys = g_seq_dur = g_seq_int = g_seq_once = nullptr;
            g_seq_tip = g_seq_status = nullptr;
            g_seq_send = g_seq_clear = g_seq_close = nullptr;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

// ======================= S23：托盘图标 + 关窗隐藏 =======================
// 9 项：托盘常驻、tooltip 带当前通道、双击还原、右键 5 项、菜单「隐藏到托盘」、
// 勾选「关窗时隐藏到托盘」（落 ui_prefs.ini）、退出时摘图标、/state 可断言。
const UINT kMsgTray = WM_APP + 0x0901;
const UINT kTrayId = 1;
// 点标题栏 X 默认隐藏到托盘；完整退出走托盘「退出」或文件菜单「退出」
bool g_close_to_tray = true;
bool g_status_show = true;      // S53：状态栏显示开关（v3 视图菜单有「显示状态栏」）
bool g_tray_on = false;
int g_tray_clicks = 0;
int g_tray_shows = 0;
int g_tray_hides = 0;
std::wstring g_tray_note;
std::wstring g_tray_tip_last;
int g_tray_menu_n = 0;        // S52：托盘菜单可点条目数（对齐 v3/v4 为 9）
bool g_tray_autostart = false;

std::wstring prefs_path();   // 已有定义（%USERPROFILE%/.ssh-bridge/ui_prefs.ini）

void tray_tip(HWND hwnd, const std::wstring& tip) {
    if (!g_tray_on) return;
    if (tip == g_tray_tip_last) return;
    NOTIFYICONDATAW nid{};
    nid.cbSize = sizeof(nid);
    nid.hWnd = hwnd;
    nid.uID = kTrayId;
    nid.uFlags = NIF_TIP;
    wcsncpy(nid.szTip, tip.c_str(), 127);
    nid.szTip[127] = 0;
    if (Shell_NotifyIconW(NIM_MODIFY, &nid)) g_tray_tip_last = tip;
}

void tray_add(HWND hwnd) {
    if (g_tray_on) return;
    NOTIFYICONDATAW nid{};
    nid.cbSize = sizeof(nid);
    nid.hWnd = hwnd;
    nid.uID = kTrayId;
    nid.uFlags = NIF_ICON | NIF_MESSAGE | NIF_TIP;
    nid.uCallbackMessage = kMsgTray;
    nid.hIcon = LoadIconW(GetModuleHandleW(nullptr), MAKEINTRESOURCEW(IDI_APPICON));
    if (!nid.hIcon) nid.hIcon = LoadIconW(nullptr, IDI_APPLICATION);
    wcsncpy(nid.szTip, L"ssh-bridge v5 · 桌面壳", 127);
    g_tray_on = Shell_NotifyIconW(NIM_ADD, &nid) != FALSE;
    g_tray_note = g_tray_on ? L"托盘图标已就位" : L"托盘图标添加失败（Explorer 可能没跑）";
    g_tray_tip_last = L"ssh-bridge v5 · 桌面壳";
    g_tray_menu_n = 9;   // S52：菜单条目数（打开网页/打开主界面/打开管理器/Agent 接口/Issues/主页/开机自启/升级/退出）
}

void tray_remove(HWND hwnd) {
    if (!g_tray_on) return;
    NOTIFYICONDATAW nid{};
    nid.cbSize = sizeof(nid);
    nid.hWnd = hwnd;
    nid.uID = kTrayId;
    Shell_NotifyIconW(NIM_DELETE, &nid);
    g_tray_on = false;
    g_tray_tip_last.clear();
}

// ======================= S52：托盘菜单对齐 v3（C:\code\ssh-bridge） =======================
// v3 菜单原文：打开网页 / 打开主界面 / 打开管理器 / 打开 Agent 接口 /—/ Issues / 主页 /—
//              开机自启(可勾选) /—/ 升级 / 退出
// v4 差异：v3 的「打开主界面」是 WebView2 窗口，v4 就是当前这套原生主窗（同一个后台 HTTP 服务）。
// v5 说明：发布包不再带 windows_manager.exe；「打开管理器」优先启动同目录 windows_manager.exe，
//          缺失时回退打开本机 Web 管理页，保留 9 项菜单与 13 个 tray.* 稳定标识（只增不减）。
const wchar_t kTrayIssuesUrl[] = L"https://github.com/EADK-SSH/ssh-bridge-releases/issues/new";
const wchar_t kTrayHomeUrl[] = L"https://eadk-ssh.github.io/";
const wchar_t kTrayRunValue[] = L"EADK SSH Bridge";

std::wstring exe_dir_w() {
    wchar_t exe[MAX_PATH] = {0};
    GetModuleFileNameW(nullptr, exe, MAX_PATH);
    std::wstring p = exe;
    size_t sl = p.find_last_of(L"\\/");
    return sl == std::wstring::npos ? std::wstring() : p.substr(0, sl);
}

/* MinGW 的 swprintf：宽字符必须用 %ls；%s 会按 char* 读，L"127.0.0.1" 变成 "1"。
 * URL 一律用 wstring 拼接，避免再踩坑。 */
bool tray_ip_ok(const std::wstring& ip) {
    if (ip.empty() || ip.size() > 45) return false;
    if (ip == L"0.0.0.0" || ip == L"0.0.0.1" || ip.rfind(L"127.", 0) == 0) return false;
    int dots = 0, digits = 0;
    for (wchar_t c : ip) {
        if (c == L'.') {
            if (digits == 0) return false;
            ++dots;
            digits = 0;
        } else if (c >= L'0' && c <= L'9') {
            ++digits;
            if (digits > 3) return false;
        } else {
            return false;   // 托盘 Agent 只认 IPv4 点分
        }
    }
    return dots == 3 && digits > 0;
}

// 托盘「打开网页」等：指向当前选中后端（本机多为 127.0.0.1）
std::wstring tray_http_base() {
    int idx = g.host_sel >= 0 && g.host_sel < kHostCount ? g.host_sel : 0;
    return L"http://" + std::wstring(kHosts[idx].addr) + L":" +
           std::to_wstring(kHosts[idx].port);
}

/* Agent 接口必须用外网 IP：优先后端 agent_net.host_ip_resolved，失败再本机首选外网卡 */
std::wstring tray_agent_http_base() {
    int idx = g.host_sel >= 0 && g.host_sel < kHostCount ? g.host_sel : 0;
    const HostTarget& t = kHosts[idx];
    std::wstring ip;
    std::string body;
    int ms = 0;
    // Agent 手册应对本机 manager 取外网 IP；探活仍走当前选中主机（本机 loopback）
    HostTarget local = t;
    if (wcsncmp(local.addr, L"127.", 4) != 0 && wcscmp(local.addr, L"::1") != 0) {
        wcsncpy(local.addr, L"127.0.0.1", 63);
        local.addr[63] = 0;
        local.port = t.port > 0 ? t.port : (kHosts[0].port > 0 ? kHosts[0].port : 18081);
    }
    if (http_get_path(local, L"/agent/scan", &body, &ms) && !body.empty()) {
        cJSON* root = cJSON_Parse(body.c_str());
        cJSON* an = root ? cJSON_GetObjectItemCaseSensitive(root, "agent_net") : nullptr;
        cJSON* hip = an ? cJSON_GetObjectItemCaseSensitive(an, "host_ip_resolved") : nullptr;
        if (cJSON_IsString(hip) && hip->valuestring && hip->valuestring[0])
            ip = to_wide(hip->valuestring);
        if (root) cJSON_Delete(root);
    }
    if (!tray_ip_ok(ip)) {
        std::string pref = sb3::net::preferred_local_ip();
        if (!pref.empty()) ip = to_wide(pref);
    }
    if (!tray_ip_ok(ip)) ip = L"127.0.0.1";
    int port = t.port > 0 ? t.port : 18081;
    return L"http://" + ip + L":" + std::to_wstring(port);
}

bool autostart_on() {
    HKEY k = nullptr;
    if (RegOpenKeyExW(HKEY_CURRENT_USER, L"Software\\Microsoft\\Windows\\CurrentVersion\\Run", 0,
                      KEY_READ, &k) != ERROR_SUCCESS)
        return false;
    DWORD type = 0, cb = 0;
    LONG rc = RegQueryValueExW(k, kTrayRunValue, nullptr, &type, nullptr, &cb);
    RegCloseKey(k);
    return rc == ERROR_SUCCESS && type == REG_SZ;
}

void autostart_apply(bool enable) {
    HKEY k = nullptr;
    if (RegOpenKeyExW(HKEY_CURRENT_USER, L"Software\\Microsoft\\Windows\\CurrentVersion\\Run", 0,
                      KEY_SET_VALUE, &k) != ERROR_SUCCESS)
        return;
    if (enable) {
        std::wstring cmd = L"\"" + exe_dir_w() + L"\\ssh_bridge_desktop.exe\"";
        RegSetValueExW(k, kTrayRunValue, 0, REG_SZ, (const BYTE*)cmd.c_str(),
                       (DWORD)((cmd.size() + 1) * sizeof(wchar_t)));
    } else {
        RegDeleteValueW(k, kTrayRunValue);
    }
    RegCloseKey(k);
}

void tray_open_url(const std::wstring& suffix) {
    std::wstring url = tray_http_base() + suffix;
    ShellExecuteW(nullptr, L"open", url.c_str(), nullptr, nullptr, SW_SHOWNORMAL);
}

void tray_open_agent_url() {
    std::wstring url = tray_agent_http_base() + L"/agent-help";
    ShellExecuteW(nullptr, L"open", url.c_str(), nullptr, nullptr, SW_SHOWNORMAL);
}

// 返回 true 表示已启动外部 exe；返回 false 由调用方回退到 Web 管理页。
bool tray_open_shell(const std::wstring& exe) {
    std::wstring dir = exe_dir_w();
    std::wstring p = dir.empty() ? exe : dir + L"\\" + exe;
    if (GetFileAttributesW(p.c_str()) == INVALID_FILE_ATTRIBUTES) return false;
    ShellExecuteW(nullptr, L"open", p.c_str(), nullptr, dir.c_str(), SW_SHOWNORMAL);
    return true;
}

void tray_menu(HWND hwnd) {
    HMENU m = CreatePopupMenu();
    g_tray_autostart = autostart_on();
    AppendMenuW(m, MF_STRING, CMD_TRAY_OPEN_WEB, L"打开网页");
    AppendMenuW(m, MF_STRING, CMD_TRAY_SHOW, L"打开主界面");
    AppendMenuW(m, MF_STRING, CMD_TRAY_OPEN_MGR, L"打开管理器");
    AppendMenuW(m, MF_STRING, CMD_TRAY_OPEN_AGENT, L"打开 Agent 接口");
    AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
    AppendMenuW(m, MF_STRING, CMD_TRAY_ISSUES, L"Issues");
    AppendMenuW(m, MF_STRING, CMD_TRAY_HOME, L"主页");
    AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
    AppendMenuW(m, MF_STRING | (g_tray_autostart ? MF_CHECKED : 0), CMD_TRAY_AUTOSTART,
                L"开机自启");
    AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
    AppendMenuW(m, MF_STRING, CMD_TRAY_UPGRADE, L"升级");
    AppendMenuW(m, MF_STRING, CMD_TRAY_EXIT, L"退出");
    g_tray_menu_n = 9;   // 可点条目数（不含分隔线）
    POINT pt{};
    GetCursorPos(&pt);
    SetForegroundWindow(hwnd);
    sb3::theme::menu_popup(m, TPM_RIGHTBUTTON | TPM_BOTTOMALIGN, pt.x, pt.y, hwnd);
    DestroyMenu(m);
}

void tray_show_main(HWND hwnd) {
    ShowWindow(hwnd, SW_SHOW);
    ShowWindow(hwnd, SW_RESTORE);
    SetForegroundWindow(hwnd);
    ++g_tray_shows;
    g.note = L"从托盘还原主窗";
    g_tray_note = L"已从托盘还原";
}

void tray_hide_main(HWND hwnd) {
    ShowWindow(hwnd, SW_HIDE);
    ++g_tray_hides;
    g.note = L"已隐藏到托盘（双击托盘图标可还原）";
    g_tray_note = L"已隐藏到托盘";
}

