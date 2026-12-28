// S74 模块：main_widgets.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ======================= 控件 =======================
// ---------------- 参数对话框（模型窗口：非模态，桥接可枚举 / 可驱动） ----------------
enum ChanRowIdx {
    kCRName = 0, kCRType,
    kCRDev, kCRBaud, kCRBits, kCRParity, kCRStop, kCRFlow,
    kCRHost, kCRTport, kCRUser, kCRPass,
    kCRChannelPass, kCRTimestamp,
    kCRLineEnding, kCREncoding, kCRDtr, kCRRts, kCRAutoOpen,
    kCREnable, kCRDisc, kCRCount
};

const UINT kCdId[kCRCount] = {
    IDC_CD_NAME, IDC_CD_TYPE, IDC_CD_DEVICE, IDC_CD_BAUD,
    IDC_CD_BITS, IDC_CD_PARITY, IDC_CD_STOP, IDC_CD_FLOW,
    IDC_CD_HOST, IDC_CD_TPORT, IDC_CD_USER, IDC_CD_PASS,
    IDC_CD_CHPASS, IDC_CD_TIMESTAMP, IDC_CD_LINEENDING, IDC_CD_ENCODING,
    IDC_CD_DTR, IDC_CD_RTS, IDC_CD_AUTOOPEN, IDC_CD_ENABLE, IDC_CD_DISC};

HWND g_chan_dlg = nullptr;
HWND g_cd_lbl[kCRCount] = {};
HWND g_cd_ctl[kCRCount] = {};
HWND g_cd_title = nullptr;
HWND g_cd_hint = nullptr;
HWND g_cd_save = nullptr;
HWND g_cd_cancel = nullptr;
bool g_chan_is_new = true;
std::wstring g_chan_orig_name, g_chan_orig_type;

std::wstring cd_text(HWND h) {
    if (!h) return std::wstring();
    wchar_t cls[64] = {0};
    GetClassNameW(h, cls, 63);
    if (wcscmp(cls, L"ComboBox") == 0) {
        COMBOBOXINFO ci{};
        ci.cbSize = sizeof(ci);
        GetComboBoxInfo(h, &ci);
        if (ci.hwndItem) {   // CBS_DROPDOWN：用户可敲自定义值，必须读输入框
            wchar_t v[256] = {0};
            GetWindowTextW(h, v, 255);
            return v;
        }
        wchar_t v[256] = {0};
        int sel = (int)SendMessageW(h, CB_GETCURSEL, 0, 0);
        if (sel >= 0) {
            SendMessageW(h, CB_GETLBTEXT, sel, (LPARAM)v);
            return v;
        }
    }
    wchar_t b[256] = {0};
    GetWindowTextW(h, b, 255);
    return b;
}

bool cd_is_ssh() {
    if (!g_cd_ctl[kCRType]) return false;
    wchar_t b[32] = {0};
    int sel = (int)SendMessageW(g_cd_ctl[kCRType], CB_GETCURSEL, 0, 0);
    if (sel >= 0) SendMessageW(g_cd_ctl[kCRType], CB_GETLBTEXT, sel, (LPARAM)b);
    return wcscmp(b, L"SSH") == 0;
}

void cd_hint(const std::wstring& s) {
    if (g_cd_hint) SetWindowTextW(g_cd_hint, s.c_str());
}

void cd_fill_ports() {
    HWND cb = g_cd_ctl[kCRDev];
    if (!cb) return;
    wchar_t cur[128] = {0};
    GetWindowTextW(cb, cur, 127);
    SendMessageW(cb, CB_RESETCONTENT, 0, 0);
    for (const std::wstring& s : g_ports) SendMessageW(cb, CB_ADDSTRING, 0, (LPARAM)s.c_str());
    if (cur[0]) SetWindowTextW(cb, cur);   // 已填的值不能被枚举冲掉
}

void chan_dlg_relayout() {
    if (!g_chan_dlg) return;
    RECT rc;
    GetClientRect(g_chan_dlg, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    int xl = MulDiv(20, dpi, 96), wl = MulDiv(96, dpi, 96);
    int xc = MulDiv(122, dpi, 96);
    int wc = rc.right - xc - xl;
    int pitch = MulDiv(30, dpi, 96), y0 = MulDiv(46, dpi, 96), hh = MulDiv(24, dpi, 96);
    if (g_cd_title) MoveWindow(g_cd_title, xl, MulDiv(12, dpi, 96), wc, hh, TRUE);
    bool ssh = cd_is_ssh();
    auto is_check_row = [](int i) {
        return i == kCRTimestamp || i == kCRDtr || i == kCRRts || i == kCRAutoOpen ||
               i == kCREnable || i == kCRDisc;
    };
    int y = y0;
    for (int i = 0; i < kCRCount; ++i) {
        bool is_ssh_row = (i == kCRHost || i == kCRTport);
        bool is_ser_row = (i == kCRDev || i == kCRBaud || i == kCRBits || i == kCRParity ||
                           i == kCRStop || i == kCRFlow || i == kCRLineEnding ||
                           i == kCREncoding || i == kCRDtr || i == kCRRts || i == kCRAutoOpen);
        bool vis = (i == kCRUser || i == kCRPass)
                       ? true
                       : (is_ssh_row ? ssh : (is_ser_row ? !ssh : true));
        if (i == kCRUser && g_cd_lbl[i])
            SetWindowTextW(g_cd_lbl[i], ssh ? L"SSH 用户名" : L"板系统用户");
        if (i == kCRPass && g_cd_lbl[i])
            SetWindowTextW(g_cd_lbl[i], ssh ? L"SSH 密码" : L"板系统密码");
        if (is_check_row(i)) {
            // S71：六个开关不再各占一行（串口页会因此长到 800+，在 720p 屏上按钮被推到屏幕外）。
            //       开关两列排布，文本自带说明，不再另配前置标签。
            if (g_cd_lbl[i]) ShowWindow(g_cd_lbl[i], SW_HIDE);
            if (g_cd_ctl[i]) ShowWindow(g_cd_ctl[i], vis ? SW_SHOWNA : SW_HIDE);
            continue;
        }
        if (g_cd_lbl[i]) ShowWindow(g_cd_lbl[i], vis ? SW_SHOWNA : SW_HIDE);
        if (g_cd_ctl[i]) ShowWindow(g_cd_ctl[i], vis ? SW_SHOWNA : SW_HIDE);
        if (!vis) continue;
        if (g_cd_lbl[i]) MoveWindow(g_cd_lbl[i], xl, y + MulDiv(4, dpi, 96), wl, hh, TRUE);
        if (g_cd_ctl[i]) {
            wchar_t cls[64] = {0};
            GetClassNameW(g_cd_ctl[i], cls, 63);
            int chh = (wcscmp(cls, L"ComboBox") == 0) ? MulDiv(200, dpi, 96) : hh;
            MoveWindow(g_cd_ctl[i], xc, y, wc, chh, TRUE);
        }
        y += pitch;
    }
    // 开关两列，行距 28；标签列已隐藏，复选框本身占满半行，点击区域更大。
    int gapx = MulDiv(12, dpi, 96);
    int cw = (rc.right - xl * 2 - gapx) / 2;
    int chk_y = y + MulDiv(4, dpi, 96);
    int k = 0;
    for (int i = 0; i < kCRCount; ++i) {
        if (!is_check_row(i) || !g_cd_ctl[i]) continue;
        bool ssh_row = (i == kCRHost || i == kCRTport);
        bool ser_row = (i == kCRDev || i == kCRBaud || i == kCRBits || i == kCRParity ||
                        i == kCRStop || i == kCRFlow || i == kCRLineEnding ||
                        i == kCREncoding || i == kCRDtr || i == kCRRts || i == kCRAutoOpen);
        bool vis = (i == kCRUser || i == kCRPass)
                       ? true
                       : (ssh_row ? ssh : (ser_row ? !ssh : true));
        if (!vis) continue;
        int col = k % 2, row = k / 2;
        MoveWindow(g_cd_ctl[i], xl + col * (cw + gapx),
                   chk_y + row * MulDiv(28, dpi, 96), cw - MulDiv(4, dpi, 96),
                   MulDiv(22, dpi, 96), TRUE);
        ++k;
    }
    y = chk_y + ((k + 1) / 2) * MulDiv(28, dpi, 96);
    int bw = MulDiv(108, dpi, 96), bh = MulDiv(30, dpi, 96);
    int gap = MulDiv(12, dpi, 96);
    int hint_y = y + MulDiv(6, dpi, 96);
    // S71：串口 13 个输入行 + 3 行开关约 600 客户高；给一个下限避免 SSH 页被压得过矮。
    int need_bottom = hint_y + hh + gap + bh + gap;
    int min_bottom = ssh ? MulDiv(420, dpi, 96) : MulDiv(480, dpi, 96);
    if (need_bottom < min_bottom) need_bottom = min_bottom;
    RECT wr;
    GetWindowRect(g_chan_dlg, &wr);
    int nw = wr.right - wr.left;
    int nh = (wr.bottom - wr.top) + (need_bottom - rc.bottom);
    if (nh < MulDiv(420, dpi, 96)) nh = MulDiv(420, dpi, 96);
    // S71：窗口在原位置向下长高会越过 720p 工作区；按工作区把 top 往上夹，
    //       保证「保存 / 取消」始终在屏幕内，而不是靠用户拖窗口找按钮。
    HMONITOR mon = MonitorFromWindow(g_chan_dlg, MONITOR_DEFAULTTONEAREST);
    MONITORINFO mi{};
    mi.cbSize = sizeof(mi);
    int nx = wr.left, ny = wr.top;
    if (GetMonitorInfoW(mon, &mi)) {
        if (nx + nw > mi.rcWork.right) nx = mi.rcWork.right - nw;
        if (nx < mi.rcWork.left) nx = mi.rcWork.left;
        if (ny + nh > mi.rcWork.bottom) ny = mi.rcWork.bottom - nh;
        if (ny < mi.rcWork.top) ny = mi.rcWork.top;
    }
    if (nh != wr.bottom - wr.top || nx != wr.left || ny != wr.top) {
        SetWindowPos(g_chan_dlg, nullptr, nx, ny, nw, nh,
                     SWP_NOZORDER | SWP_NOACTIVATE);
        GetClientRect(g_chan_dlg, &rc);
        InvalidateRect(g_chan_dlg, nullptr, TRUE);
    }
    int by = rc.bottom - bh - gap;
    if (g_cd_hint) MoveWindow(g_cd_hint, xl, hint_y, rc.right - xl * 2, hh, TRUE);
    if (g_cd_cancel) MoveWindow(g_cd_cancel, rc.right - xl - bw, by, bw, bh, TRUE);
    if (g_cd_save)
        MoveWindow(g_cd_save, rc.right - xl - bw * 2 - MulDiv(10, dpi, 96), by, bw, bh, TRUE);
}

void chan_dlg_fill(const ChanFields& f) {
    if (!g_chan_dlg) return;
    if (g_cd_ctl[kCRName]) SetWindowTextW(g_cd_ctl[kCRName], f.name.c_str());
    if (g_cd_ctl[kCRType])
        SendMessageW(g_cd_ctl[kCRType], CB_SETCURSEL, (f.type == L"ssh") ? 1 : 0, 0);
    auto set_combo = [](HWND cb, const std::wstring& v) {
        if (!cb) return;
        int n = (int)SendMessageW(cb, CB_GETCOUNT, 0, 0);
        for (int i = 0; i < n; ++i) {
            wchar_t it[64] = {0};
            SendMessageW(cb, CB_GETLBTEXT, i, (LPARAM)it);
            if (v == it) {
                SendMessageW(cb, CB_SETCURSEL, i, 0);
                return;
            }
        }
        SendMessageW(cb, CB_SETCURSEL, (WPARAM)-1, 0);
        SetWindowTextW(cb, v.c_str());   // CBS_DROPDOWN 允许自定义值
    };
    if (g_cd_ctl[kCRDev]) SetWindowTextW(g_cd_ctl[kCRDev], f.device.c_str());
    set_combo(g_cd_ctl[kCRBaud], f.baud.empty() ? L"115200" : f.baud);
    set_combo(g_cd_ctl[kCRBits], f.databits.empty() ? L"8" : f.databits);
    {
        // S53：后端配置里的校验是单字母（"N"/"O"/"E"/"M"/"S"），而下拉项写的是
        // none/odd/even/mark/space。原来直接比字符串 → 一项都匹配不上，DROPDOWNLIST
        // 又不认 SetWindowText，结果「校验」整格是空的（实测 ok3568 parity="N"）。
        std::wstring par = f.parity;
        if (par.empty()) par = L"none";
        if (par.size() == 1 || par == L"0" || par == L"1" || par == L"2" || par == L"3" || par == L"4") {
            wchar_t c = par[0];
            if (c >= L'A' && c <= L'Z') c = (wchar_t)(c - L'A' + L'a');
            switch (c) {
                case L'n': case L'0': par = L"none"; break;
                case L'o': case L'1': par = L"odd"; break;
                case L'e': case L'2': par = L"even"; break;
                case L'm': case L'3': par = L"mark"; break;
                case L's': case L'4': par = L"space"; break;
                default: break;
            }
        }
        set_combo(g_cd_ctl[kCRParity], par);
    }
    set_combo(g_cd_ctl[kCRStop], f.stopbits.empty() ? L"1" : f.stopbits);
    set_combo(g_cd_ctl[kCRFlow], f.flow.empty() ? L"none" : f.flow);
    if (g_cd_ctl[kCRHost]) SetWindowTextW(g_cd_ctl[kCRHost], f.host.c_str());
    if (g_cd_ctl[kCRTport]) SetWindowTextW(g_cd_ctl[kCRTport], f.tport.c_str());
    if (g_cd_ctl[kCRUser]) SetWindowTextW(g_cd_ctl[kCRUser], f.user.c_str());
    if (g_cd_ctl[kCRPass]) SetWindowTextW(g_cd_ctl[kCRPass], f.pass.c_str());
    if (g_cd_ctl[kCRChannelPass]) SetWindowTextW(g_cd_ctl[kCRChannelPass], f.channel_pass.c_str());
    if (g_cd_ctl[kCRLineEnding])
        set_combo(g_cd_ctl[kCRLineEnding], f.line_ending.empty() ? L"crlf" : f.line_ending);
    if (g_cd_ctl[kCREncoding])
        set_combo(g_cd_ctl[kCREncoding], f.encoding.empty() ? L"utf-8" : f.encoding);
    if (g_cd_ctl[kCRTimestamp])
        SendMessageW(g_cd_ctl[kCRTimestamp], BM_SETCHECK, f.timestamp ? BST_CHECKED : BST_UNCHECKED,
                     0);
    if (g_cd_ctl[kCRDtr])
        SendMessageW(g_cd_ctl[kCRDtr], BM_SETCHECK, f.dtr ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_cd_ctl[kCRRts])
        SendMessageW(g_cd_ctl[kCRRts], BM_SETCHECK, f.rts ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_cd_ctl[kCRAutoOpen])
        SendMessageW(g_cd_ctl[kCRAutoOpen], BM_SETCHECK, f.auto_open ? BST_CHECKED : BST_UNCHECKED,
                     0);
    if (g_cd_ctl[kCREnable])
        SendMessageW(g_cd_ctl[kCREnable], BM_SETCHECK, f.enable ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_cd_ctl[kCRDisc])
        SendMessageW(g_cd_ctl[kCRDisc], BM_SETCHECK, f.discoverable ? BST_CHECKED : BST_UNCHECKED,
                     0);
    chan_dlg_relayout();
}

ChanFields chan_dlg_collect() {
    ChanFields f;
    f.name = cd_text(g_cd_ctl[kCRName]);
    f.type = cd_is_ssh() ? L"ssh" : L"serial";
    // 串口下拉显示的是「COM5（Silabser0）」这类“设备+描述”，
    // 写回配置的必须只是 COM5；否则热加载会拿整段显示名去 CreateFile，
    // 下次启动串口直接打不开。用户手输同样按第一个括号截断。
    f.device = cd_text(g_cd_ctl[kCRDev]);
    size_t br = f.device.find_first_of(L"（(");
    if (br != std::wstring::npos) f.device.resize(br);
    while (!f.device.empty() && (f.device.back() == L' ' || f.device.back() == L'\t'))
        f.device.pop_back();
    f.baud = cd_text(g_cd_ctl[kCRBaud]);
    f.databits = cd_text(g_cd_ctl[kCRBits]);
    f.parity = cd_text(g_cd_ctl[kCRParity]);
    f.stopbits = cd_text(g_cd_ctl[kCRStop]);
    f.flow = cd_text(g_cd_ctl[kCRFlow]);
    f.host = cd_text(g_cd_ctl[kCRHost]);
    f.tport = cd_text(g_cd_ctl[kCRTport]);
    f.user = cd_text(g_cd_ctl[kCRUser]);
    f.pass = cd_text(g_cd_ctl[kCRPass]);
    f.channel_pass = cd_text(g_cd_ctl[kCRChannelPass]);
    f.line_ending = cd_text(g_cd_ctl[kCRLineEnding]);
    f.encoding = cd_text(g_cd_ctl[kCREncoding]);
    f.enable = (int)SendMessageW(g_cd_ctl[kCREnable], BM_GETCHECK, 0, 0) == BST_CHECKED;
    f.discoverable = (int)SendMessageW(g_cd_ctl[kCRDisc], BM_GETCHECK, 0, 0) == BST_CHECKED;
    f.timestamp = (int)SendMessageW(g_cd_ctl[kCRTimestamp], BM_GETCHECK, 0, 0) == BST_CHECKED;
    f.dtr = (int)SendMessageW(g_cd_ctl[kCRDtr], BM_GETCHECK, 0, 0) == BST_CHECKED;
    f.rts = (int)SendMessageW(g_cd_ctl[kCRRts], BM_GETCHECK, 0, 0) == BST_CHECKED;
    f.auto_open = (int)SendMessageW(g_cd_ctl[kCRAutoOpen], BM_GETCHECK, 0, 0) == BST_CHECKED;
    return f;
}

void chan_dlg_save() {
    ChanFields f = chan_dlg_collect();
    if (f.name.empty()) {
        cd_hint(L"通道名不能为空");
        return;
    }
    for (wchar_t c : f.name) {
        if (!(iswalnum((wint_t)c) || c == L'-' || c == L'_' || c == L'.')) {
            cd_hint(L"通道名只能用字母 / 数字 / - _ .（后端同规则）");
            return;
        }
    }
    if (f.type == L"ssh" && f.host.empty()) {
        cd_hint(L"SSH 必须填目标主机");
        return;
    }
    if (f.type == L"serial" && f.device.empty()) {
        cd_hint(L"串口必须填设备（如 COM27）");
        return;
    }
    if (g_list[0]) {
        int n = (int)SendMessageW(g_list[0], LVM_GETITEMCOUNT, 0, 0);
        for (int i = 0; i < n; ++i) {
            std::wstring nm, ty;
            if (!read_channel_row(g_list[0], i, &nm, &ty)) continue;
            if (nm == f.name && (g_chan_is_new || nm != g_chan_orig_name)) {
                cd_hint(L"通道名已存在");
                return;
            }
        }
    }
    std::wstring orig = g_chan_is_new ? std::wstring() : g_chan_orig_name;
    std::wstring otype = g_chan_is_new ? f.type : g_chan_orig_type;
    cd_hint(L"正在保存并让后端热加载…");
    if (g_cd_save) EnableWindow(g_cd_save, FALSE);
    start_cfg_job(g_main, 1, orig, otype, f);
}

void chan_dlg_cancel() {
    // N-19：取消/关闭对话框后状态栏必须给反馈，否则一直挂着「新建通道…」的提示。
    if (g_chan_dlg) {
        g.note = g_chan_is_new ? L"已取消新建通道" : L"已取消通道编辑";
        update_status();
        rebuild_state_json();
        DestroyWindow(g_chan_dlg);
    }
    // S103-BUG-23：取消/关闭通道对话框不应销毁控制中心里嵌入的服务面页面，
    // 否则 dlg.ctl 会残留空壳标签页（新开通道取消后控制窗口变空白）。
}

LRESULT CALLBACK chan_dlg_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题（底色 + 子控件文字色）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE: {
            g_chan_dlg = h;   // 先登记：接下来 relayout 要靠它判断窗口是否有效
            HINSTANCE inst = ((LPCREATESTRUCTW)lp)->hInstance;
            int dpi = g.dpi ? g.dpi : 96;
            HFONT font = g_font ? g_font : make_font(dpi, 9, false);
            g_cd_title = CreateWindowExW(0, L"STATIC",
                                         g_chan_is_new ? L"新建通道" : L"编辑通道参数",
                                         WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0, 0, h,
                                         (HMENU)(UINT_PTR)IDC_CD_TITLE, inst, nullptr);
            SendMessageW(g_cd_title, WM_SETFONT, (WPARAM)make_font(dpi, 11, true), TRUE);
            ui_bridge_set_id(g_cd_title, "dlg.title");

            auto mk_lbl = [&](int i, const wchar_t* text) {
                g_cd_lbl[i] = CreateWindowExW(0, L"STATIC", text, WS_CHILD | WS_VISIBLE | SS_LEFT,
                                              0, 0, 0, 0, h, (HMENU)(UINT_PTR)(4100 + i), inst,
                                              nullptr);
                SendMessageW(g_cd_lbl[i], WM_SETFONT, (WPARAM)font, TRUE);
                char lid[48] = {0};
                std::snprintf(lid, sizeof(lid), "lbl.ch.%d", i);
                ui_bridge_set_id(g_cd_lbl[i], lid);
            };
            auto mk_edit = [&](int i, const char* id, DWORD style) {
                g_cd_ctl[i] = CreateWindowExW(0, L"EDIT", L"",
                                              WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL |
                                                  WS_BORDER | style,
                                              0, 0, 0, 0, h, (HMENU)(UINT_PTR)kCdId[i], inst,
                                              nullptr);
                SendMessageW(g_cd_ctl[i], WM_SETFONT, (WPARAM)font, TRUE);
                ui_bridge_set_id(g_cd_ctl[i], id);
            };
            auto mk_combo = [&](int i, const char* id, const wchar_t* const* items, int n,
                                DWORD style) {
                g_cd_ctl[i] = CreateWindowExW(0, L"COMBOBOX", nullptr,
                                              WS_CHILD | WS_VISIBLE | WS_TABSTOP | style | WS_VSCROLL,
                                              0, 0, 0, 0, h, (HMENU)(UINT_PTR)kCdId[i], inst,
                                              nullptr);
                for (int k = 0; k < n; ++k)
                    SendMessageW(g_cd_ctl[i], CB_ADDSTRING, 0, (LPARAM)items[k]);
                SendMessageW(g_cd_ctl[i], WM_SETFONT, (WPARAM)font, TRUE);
                ui_bridge_set_id(g_cd_ctl[i], id);
                std::string eid = std::string(id) + ".edit";
                if (HWND ed = FindWindowExW(g_cd_ctl[i], nullptr, L"Edit", nullptr))
                    ui_bridge_set_id(ed, eid.c_str());
            };
            auto mk_check = [&](int i, const char* id, const wchar_t* text) {
                g_cd_ctl[i] = CreateWindowExW(0, L"BUTTON", text,
                                              WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_AUTOCHECKBOX,
                                              0, 0, 0, 0, h, (HMENU)(UINT_PTR)kCdId[i], inst,
                                              nullptr);
                SendMessageW(g_cd_ctl[i], WM_SETFONT, (WPARAM)font, TRUE);
                ui_bridge_set_id(g_cd_ctl[i], id);
            };

            mk_lbl(kCRName, L"通道名称");
            mk_edit(kCRName, "edit.ch.name", 0);
            mk_lbl(kCRType, L"类型");
            {
                static const wchar_t* kTypes[2] = {L"串口", L"SSH"};
                mk_combo(kCRType, "combo.ch.type", kTypes, 2, CBS_DROPDOWNLIST);
            }
            mk_lbl(kCRDev, L"串口设备");
            mk_combo(kCRDev, "combo.ch.device", nullptr, 0, CBS_DROPDOWN);   // S24：可枚举本机串口
            mk_lbl(kCRBaud, L"波特率");
            {
                static const wchar_t* kBaud[8] = {L"9600",  L"19200", L"38400",  L"57600",
                                                  L"115200", L"230400", L"460800", L"921600"};
                mk_combo(kCRBaud, "combo.ch.baud", kBaud, 8, CBS_DROPDOWN);
            }
            mk_lbl(kCRBits, L"数据位");
            {
                static const wchar_t* kBits[4] = {L"5", L"6", L"7", L"8"};
                mk_combo(kCRBits, "combo.ch.databits", kBits, 4, CBS_DROPDOWNLIST);
            }
            mk_lbl(kCRParity, L"校验");
            {
                static const wchar_t* kPar[5] = {L"none", L"odd", L"even", L"mark", L"space"};
                mk_combo(kCRParity, "combo.ch.parity", kPar, 5, CBS_DROPDOWNLIST);
            }
            mk_lbl(kCRStop, L"停止位");
            {
                static const wchar_t* kStop[3] = {L"1", L"1.5", L"2"};
                mk_combo(kCRStop, "combo.ch.stopbits", kStop, 3, CBS_DROPDOWNLIST);
            }
            mk_lbl(kCRFlow, L"流控");
            {
                static const wchar_t* kFlow[3] = {L"none", L"rtscts", L"xonxoff"};
                mk_combo(kCRFlow, "combo.ch.flow", kFlow, 3, CBS_DROPDOWNLIST);
            }
            mk_lbl(kCRHost, L"目标主机");
            mk_edit(kCRHost, "edit.ch.host", 0);
            mk_lbl(kCRTport, L"目标端口");
            mk_edit(kCRTport, "edit.ch.tport", 0);
            mk_lbl(kCRUser, L"用户名");
            mk_edit(kCRUser, "edit.ch.user", 0);
            mk_lbl(kCRPass, L"密码");
            /* 密码输入框统一使用 ES_PASSWORD 掩码；GetWindowText 仍取真实值，未改动即原样写回。 */
            mk_edit(kCRPass, "edit.ch.pass", ES_PASSWORD);
            mk_lbl(kCRChannelPass, L"通道入站密码");
            mk_edit(kCRChannelPass, "edit.ch.channel_password", ES_PASSWORD);
            mk_lbl(kCRTimestamp, L"日志时间戳");
            mk_check(kCRTimestamp, "check.ch.timestamp", L"输出加时间戳");
            mk_lbl(kCRLineEnding, L"行尾");
            {
                static const wchar_t* kLE[3] = {L"crlf", L"lf", L"cr"};
                mk_combo(kCRLineEnding, "combo.ch.line_ending", kLE, 3, CBS_DROPDOWNLIST);
            }
            mk_lbl(kCREncoding, L"编码");
            {
                static const wchar_t* kEnc[3] = {L"utf-8", L"gbk", L"latin1"};
                mk_combo(kCREncoding, "combo.ch.encoding", kEnc, 3, CBS_DROPDOWNLIST);
            }
            mk_lbl(kCRDtr, L"DTR");
            mk_check(kCRDtr, "check.ch.dtr", L"启动时拉高 DTR");
            mk_lbl(kCRRts, L"RTS");
            mk_check(kCRRts, "check.ch.rts", L"启动时拉高 RTS");
            mk_lbl(kCRAutoOpen, L"自动打开");
            mk_check(kCRAutoOpen, "check.ch.auto_open", L"后端启动时自动打开");
            mk_lbl(kCREnable, L"启用");
            mk_check(kCREnable, "check.ch.enable", L"启动时打开此通道");
            mk_lbl(kCRDisc, L"可被发现");
            mk_check(kCRDisc, "check.ch.discoverable", L"允许网页端自动发现");

            g_cd_hint = CreateWindowExW(0, L"STATIC", L"", WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0,
                                        0, h, (HMENU)(UINT_PTR)IDC_CD_HINT, inst, nullptr);
            SendMessageW(g_cd_hint, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_cd_hint, "dlg.hint");   // 校验提示要能被外部验证（不只是肉眼）
            g_cd_save = CreateWindowExW(0, L"BUTTON", L"保存",
                                        WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_DEFPUSHBUTTON, 0,
                                        0, 0, 0, h, (HMENU)(UINT_PTR)IDC_CD_SAVE, inst, nullptr);
            g_cd_cancel = CreateWindowExW(0, L"BUTTON", L"取消",
                                          WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h,
                                          (HMENU)(UINT_PTR)IDC_CD_CANCEL, inst, nullptr);
            SendMessageW(g_cd_save, WM_SETFONT, (WPARAM)font, TRUE);
            SendMessageW(g_cd_cancel, WM_SETFONT, (WPARAM)font, TRUE);
            ui_bridge_set_id(g_cd_save, "btn.ch.save");
            ui_bridge_set_id(g_cd_cancel, "btn.ch.cancel");
            ui_bridge_set_id(h, "dlg.chan");
            ui_bridge_attach_window(h);
            chan_dlg_relayout();
            cd_fill_ports();                       // 先用缓存填一遍（秒开）
            start_ports_fetch(g_main, g.host_sel); // 再向真值对齐一次
            return 0;
        }
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_CD_SAVE || id == IDOK) {
                chan_dlg_save();
                return 0;
            }
            if (id == IDC_CD_CANCEL || id == IDCANCEL || id == IDCLOSE) {
                chan_dlg_cancel();
                return 0;
            }
            // S103-BUG-18：编辑名称/切换类型后清掉上次校验错误提示。
            if ((HIWORD(wp) == EN_CHANGE || HIWORD(wp) == CBN_SELCHANGE) && g_cd_hint)
                SetWindowTextW(g_cd_hint, L"");
            if (id == IDC_CD_TYPE && HIWORD(wp) == CBN_SELCHANGE) {
                chan_dlg_relayout();
                return 0;
            }
            return 0;
        }
        case WM_KEYDOWN:
            if (wp == VK_ESCAPE) {
                chan_dlg_cancel();
                return 0;
            }
            return 0;
        case WM_CLOSE:
            chan_dlg_cancel();   // N-19：× 关闭也走取消路径，补状态栏反馈
            return 0;
        case WM_DESTROY:
            g_chan_dlg = nullptr;
            g_cd_title = nullptr;
            g_cd_hint = nullptr;
            g_cd_save = nullptr;
            g_cd_cancel = nullptr;
            for (int i = 0; i < kCRCount; ++i) {
                g_cd_lbl[i] = nullptr;
                g_cd_ctl[i] = nullptr;
            }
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

void chan_dialog_open(HWND owner, bool is_new, const std::wstring& name,
                      const std::wstring& type, const std::wstring& preset_device) {
    if (g_chan_dlg) {
        SetForegroundWindow(g_chan_dlg);
        return;
    }
    g_chan_is_new = is_new;
    g_chan_orig_name = name;
    g_chan_orig_type = chan_is_ssh(type) ? L"ssh" : L"serial";
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(560, dpi, 96), hgt = MulDiv(480, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hgt, &x, &y, 8);
    std::wstring title = is_new ? (preset_device.empty() ? std::wstring(L"新建通道 · 串口 / SSH")
                                                         : (L"发现新串口 · " + preset_device))
                                : (L"通道参数 · " + name);
    g_chan_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kChanDlgClass, title.c_str(),
                                 WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hgt, owner,
                                 nullptr, GetModuleHandleW(nullptr), nullptr);
    if (!g_chan_dlg) return;
    sb3::theme::attach(g_chan_dlg);   // S43：对话框控件挂主题自绘
    ShowWindow(g_chan_dlg, SW_SHOW);
    UpdateWindow(g_chan_dlg);
    chan_dlg_relayout();   // WM_CREATE 时客户区还没定稿，这里按真实尺寸再排一次
    if (is_new) {
        ChanFields f;
        f.type = g_chan_orig_type;
        // 热插拔预选该口；否则用枚举到的第一个真实串口（勿硬编码 COM1）
        f.device = L"";
        if (!preset_device.empty()) {
            f.device = preset_device;
            size_t br = f.device.find_first_of(L"（(");
            if (br != std::wstring::npos) f.device.resize(br);
            std::wstring safe;
            for (wchar_t c : f.device) {
                if ((c >= L'A' && c <= L'Z') || (c >= L'a' && c <= L'z') ||
                    (c >= L'0' && c <= L'9') || c == L'.' || c == L'_' || c == L'-')
                    safe.push_back(c);
            }
            f.name = safe.empty() ? L"board-" : (L"board-" + safe);
        } else if (!g_ports.empty()) {
            f.device = g_ports[0];
            size_t br = f.device.find_first_of(L"（(");
            if (br != std::wstring::npos) f.device.resize(br);
        }
        f.baud = L"115200";
        f.databits = L"8";
        f.parity = L"none";
        f.stopbits = L"1";
        f.flow = L"none";
        f.host = L"127.0.0.1";
        f.tport = L"22";
        f.user = L"root";
        f.enable = 1;   // S67b：新建默认启用，保存后立即热加载并连接；未核实目标时可手动取消
        f.discoverable = 0;
        chan_dlg_fill(f);
        cd_hint(preset_device.empty()
                    ? L"新建：名称必填；默认启用并自动连接；入站端口由全局「共享入站 SSH」统一管理"
                    : (L"发现新串口 " + f.device + L"：可改名称/波特率后保存"));
    } else {
        if (g_cd_ctl[kCRType]) EnableWindow(g_cd_ctl[kCRType], FALSE);   // 已有通道不换类型
        cd_hint(L"读取后端配置…");
        start_cfg_job(g_main, 0, g_chan_orig_name, g_chan_orig_type, ChanFields());
    }
    SetForegroundWindow(g_chan_dlg);
}

// ---------------- S67c：全局配置窗口（基础表单 + 完整 JSON 原文） ----------------
#include "../global_cfg.inc"

// ---------------- 通道列表右键（选中行 / 空白处分组） ----------------
void append_ctx_items(HMENU m, const MenuItem* items, int n) {
    for (int i = 0; i < n; ++i) {
        if (items[i].cmd == 0) {
            AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
            continue;
        }
        AppendMenuW(m, MF_STRING, items[i].cmd, items[i].text);
    }
}

void add_ctx_submenu(HMENU parent, const wchar_t* title, const MenuItem* items, int n) {
    HMENU sub = CreatePopupMenu();
    if (!sub) return;
    append_ctx_items(sub, items, n);
    AppendMenuW(parent, MF_POPUP, (UINT_PTR)sub, title);
}

// S91：会话右键 —— 一级常用可直接点；字号/发送/上传/查找/显示/分屏进二级，避免一屏装不下。
void show_term_menu(HWND owner, POINT pt) {
    HMENU m = CreatePopupMenu();
    if (!m) return;
    append_ctx_items(m, kTermCtxPrimary, CTX_N(kTermCtxPrimary));
    AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
    add_ctx_submenu(m, L"窗口大小…", kTermCtxSize, CTX_N(kTermCtxSize));
    add_ctx_submenu(m, L"字号…", kTermCtxFont, CTX_N(kTermCtxFont));
    add_ctx_submenu(m, L"发送文件…", kTermCtxSend, CTX_N(kTermCtxSend));
    add_ctx_submenu(m, L"上传…", kTermCtxUpload, CTX_N(kTermCtxUpload));
    add_ctx_submenu(m, L"查找与日志…", kTermCtxFind, CTX_N(kTermCtxFind));
    add_ctx_submenu(m, L"显示…", kTermCtxView, CTX_N(kTermCtxView));
    add_ctx_submenu(m, L"分屏…", kTermCtxSplit, CTX_N(kTermCtxSplit));
    SetForegroundWindow(owner);
    sb3::theme::menu_popup(m, TPM_LEFTALIGN | TPM_RIGHTBUTTON | TPM_BOTTOMALIGN, pt.x, pt.y, owner);
    DestroyMenu(m);
}

// item_mode=true：右键落在通道行，菜单只作用于该通道；
// item_mode=false：右键空白，菜单是“全部通道功能 + 新建/全局配置”，不含单通道动作。
void show_channel_menu(HWND hwnd, POINT pt, bool item_mode) {
    HMENU m = CreatePopupMenu();
    if (!m) return;
    std::wstring name, type;
    int online = 0;
    bool selected = item_mode && read_selected_channel(&name, &type, &online);
    if (selected) {
        g_chan_ctx_mode = 1;
        g_chan_ctx_name = name;
        std::wstring hdr = L"通道：" + name;
        if (!type.empty()) hdr += L"  ·  " + type;
        hdr += online ? L"  ·  在线" : L"  ·  离线";
        auto lit = g_chan_lock_sid.find(name);
        if (lit != g_chan_lock_sid.end()) {
            std::wstring host = L"-";
            auto hit = g_chan_lock_host.find(name);
            if (hit != g_chan_lock_host.end() && !hit->second.empty()) host = hit->second;
            hdr += L"  ·  Agent锁[" + host + L"]";
        }
        AppendMenuW(m, MF_STRING | MF_DISABLED, 0, hdr.c_str());
        if (lit != g_chan_lock_sid.end()) {
            std::wstring host = L"-";
            auto hit = g_chan_lock_host.find(name);
            if (hit != g_chan_lock_host.end() && !hit->second.empty()) host = hit->second;
            int64_t left_ms = 0;
            auto eit = g_chan_lock_left_ms.find(name);
            if (eit != g_chan_lock_left_ms.end()) left_ms = eit->second;
            long long left_s = left_ms > 0 ? (left_ms + 999) / 1000 : 0;
            std::wstring info = L"Agent 锁：主机 " + host + L" · SID " + lit->second +
                                L" · 剩余 " + std::to_wstring(left_s) + L"s";
            AppendMenuW(m, MF_STRING | MF_DISABLED, 0, info.c_str());
        }
        // S92：常用动作平铺一级；一级已有的不再塞进二级。
        append_ctx_items(m, kChanCtxActionMenu, CTX_N(kChanCtxActionMenu));
        if (chan_is_ssh(type))
            append_ctx_items(m, kChanCtxSshMenu, CTX_N(kChanCtxSshMenu));
        else
            append_ctx_items(m, kChanCtxSerialParamMenu, CTX_N(kChanCtxSerialParamMenu));
        AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
        if (!chan_is_ssh(type))
            add_ctx_submenu(m, L"串口控制…", kChanCtxSerialMenu, CTX_N(kChanCtxSerialMenu));
        add_ctx_submenu(m, L"文件与日志…", kChanCtxFileMenu, CTX_N(kChanCtxFileMenu));
        AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
        append_ctx_items(m, kChanCtxDangerMenu, CTX_N(kChanCtxDangerMenu));

        int n = ctx_n_items(kChanCtxActionMenu, CTX_N(kChanCtxActionMenu)) +
                ctx_n_items(kChanCtxFileMenu, CTX_N(kChanCtxFileMenu)) +
                ctx_n_items(kChanCtxDangerMenu, CTX_N(kChanCtxDangerMenu));
        n += chan_is_ssh(type) ? ctx_n_items(kChanCtxSshMenu, CTX_N(kChanCtxSshMenu))
                              : ctx_n_items(kChanCtxSerialParamMenu, CTX_N(kChanCtxSerialParamMenu)) +
                                    ctx_n_items(kChanCtxSerialMenu, CTX_N(kChanCtxSerialMenu));
        g_chan_ctx_n = n;
    } else {
        g_chan_ctx_mode = 2;
        g_chan_ctx_name.clear();
        // 空白右键也可能走主窗 WM_CONTEXTMENU（不走 NM_RCLICK），这里兜底清掉列表选中态
        g.ch_sel = -1;
        if (g_list[0]) {
            ListView_SetItemState(g_list[0], -1, 0, LVIS_SELECTED | LVIS_FOCUSED);
        }
        update_status();
        AppendMenuW(m, MF_STRING | MF_DISABLED, 0, L"未选中通道 · 全部/全局操作");
        // 空白处常用也平铺一级，不再整包塞二级。
        append_ctx_items(m, kChanCtxGlobalActionMenu, CTX_N(kChanCtxGlobalActionMenu));
        AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
        append_ctx_items(m, kChanCtxGlobalNewMenu, CTX_N(kChanCtxGlobalNewMenu));
        g_chan_ctx_n = ctx_n_items(kChanCtxGlobalActionMenu, CTX_N(kChanCtxGlobalActionMenu)) +
                       ctx_n_items(kChanCtxGlobalNewMenu, CTX_N(kChanCtxGlobalNewMenu));
    }
    SetForegroundWindow(hwnd);
    sb3::theme::menu_popup(m, TPM_LEFTALIGN | TPM_RIGHTBUTTON | TPM_TOPALIGN, pt.x, pt.y, hwnd);
    DestroyMenu(m);
}

bool chan_handle_command(HWND hwnd, UINT id) {
    if (id == CMD_SVC_GLOBAL_CFG) {   // S67c：工具菜单 / 顶栏「配置」统一入口
        g.menu_last = (int)id;
        global_cfg_dialog_open(hwnd);
        update_status();
        ui_bridge_log("global cfg dialog open");
        return true;
    }
    if (id == CMD_FILE_SFTP) {   // S84：这里没有 SFTP 协议实现，菜单改为「文件页（TFTP / Share）」；
        if (g_tab) TabCtrl_SetCurSel(g_tab, 1);
        g.tab = 1;
        layout(hwnd);
        g.note = L"已切到文件页（TFTP / Share 上传下载）";
        update_status();
        rebuild_state_json();
        ui_bridge_log("tab -> files (menu sftp)");
        return true;
    }
    if (id == CMD_FILE_NEW_SERIAL || id == CMD_FILE_NEW_SSH) {
        g.menu_last = (int)id;
        chan_dialog_open(hwnd, true, L"", (id == CMD_FILE_NEW_SSH) ? L"SSH" : L"串口");
        g.note = (id == CMD_FILE_NEW_SSH) ? L"新建 SSH 通道…" : L"新建串口通道…";
        update_status();
        ui_bridge_log("new channel dialog type=%s", id == CMD_FILE_NEW_SSH ? "ssh" : "serial");
        return true;
    }
    if (!((id >= CMD_CH_FIRST && id <= CMD_CH_LAST) || id == CMD_FILE_EDIT_CHANNEL ||
          id == CMD_FILE_DEL_CHANNEL || id == CMD_FILE_RELOAD_CFG))
        return false;
    g.menu_last = (int)id;
    if (id == CMD_FILE_RELOAD_CFG) {
        g.note = L"正在请求后端重新加载配置…";
        start_cfg_job(hwnd, 4, L"", L"", ChanFields());
        update_status();
        ui_bridge_log("menu reload config");
        return true;
    }
    if (id == CMD_CH_BATCH_OPEN || id == CMD_CH_BATCH_CLOSE) {
        int total = (int)SendMessageW(g_list[0], LVM_GETITEMCOUNT, 0, 0);
        int n = 0;
        for (int r = 0; r < total; ++r) {
            std::wstring nb, tb;
            if (!read_channel_row(g_list[0], r, &nb, &tb)) continue;
            ser_start_as(hwnd, id == CMD_CH_BATCH_OPEN ? 1 : 2, nb, tb, 0, 0, L"");
            n++;
        }
        g_chan_batch += n;
        g.menu_last = (int)id;
        g.note = std::wstring(id == CMD_CH_BATCH_OPEN ? L"批量打开：" : L"批量关闭：") +
                 std::to_wstring(n) + L" 个通道已提交后端";
        update_status();
        ui_bridge_log("chan batch id=%u n=%d", id, n);
        return true;
    }
    if (id == CMD_CH_RELOAD_CONFIG) {
        // 与文件菜单「重新加载配置」走同一条后端路径（POST /reload）
        g.note = L"正在请求后端重新加载配置…";
        start_cfg_job(hwnd, 4, L"", L"", ChanFields());
        update_status();
        ui_bridge_log("chan ctx reload config");
        return true;
    }
    if (id == CMD_CH_OPEN_FILES) {
        // 对齐 v3 通道右键「打开 SFTP」：v4 没有 SFTP 协议实现，实际能力是 TFTP/Share 文件页
        if (g_tab) TabCtrl_SetCurSel(g_tab, 1);
        g.tab = 1;
        layout(hwnd);
        std::wstring n2, t2;
        int o2 = 0;
        if (read_selected_channel(&n2, &t2, &o2)) {
            g.note = L"已切到文件页（TFTP / Share）：" + n2;
        } else {
            g.note = L"已切到文件页（TFTP / Share）：请先在通道列表选一个通道";
        }
        update_status();
        ui_bridge_log("chan ctx open files");
        return true;
    }
    std::wstring name, type;
    int online = 0;
    if (!read_selected_channel(&name, &type, &online) && !g.last_chan.empty()) {
        // S54：断开终端后列表选中会被清掉，右键「重连当前通道」原本只能回一句
        // 「请先在通道列表里选一行」，等于断开就再也点不回来。这里退回最近绑定的通道。
        name = g.last_chan;
        type = g.last_type.empty() ? L"SSH" : g.last_type;
        online = 0;
    }
    if (name.empty()) {
        g.note = L"请先在通道列表里选一行（右键动作作用于选中通道）";
        update_status();
        return true;
    }
    std::wstring t = chan_is_ssh(type) ? L"ssh" : L"serial";
    if (id == CMD_CH_ACTIVATE) {
        if (!term_bind(name, type, online)) { update_status(); return true; }
        g.log_seen = 0;
        g.log_epoch = 0;
        start_log_fetch(hwnd, g.host_sel, name, 1);
        // S90：同 term_bind —— 禁用/离线的链接没有板卡可查，别把 unknown board/link 甩到状态栏
        if (online) ser_status_fetch(hwnd);
        g.note = L"已在此通道开终端：" + name;
    } else if (id == CMD_CH_TIMESTAMP) {
        // 时间戳开关走 /serial/configure（persist=true，与串口开关面同一条后端路径）
        ser_start_as(hwnd, 5, name, t, g.ser_ts ? 0 : 1, 0, g.ser_le);
        g.note = std::wstring(L"时间戳切换：") + name + (g.ser_ts ? L"（请求关）" : L"（请求开）");
    } else if (id == CMD_CH_DISK_LOG) {
        ser_start_as(hwnd, 6, name, t, g.ser_disk ? 0 : 1, 0, L"");
        g.note = std::wstring(L"磁盘日志切换：") + name + (g.ser_disk ? L"（请求关）" : L"（请求开）");
    }
    // S63c：串口动作从会话头搬进通道右键 —— 走与开关面同一条 /serial/configure 路径
    if (id == CMD_CH_DTR) {
        ser_start_as(hwnd, 4, name, t, g.ser_dtr ? 0 : 1, g.ser_rts, L"");
        g.note = std::wstring(L"DTR 翻转：") + name + (g.ser_dtr ? L"（请求低）" : L"（请求高）");
    } else if (id == CMD_CH_RTS) {
        ser_start_as(hwnd, 4, name, t, g.ser_dtr, g.ser_rts ? 0 : 1, L"");
        g.note = std::wstring(L"RTS 翻转：") + name + (g.ser_rts ? L"（请求低）" : L"（请求高）");
    } else if (id == CMD_CH_BREAK) {
        ser_start_as(hwnd, 3, name, t, 0, 0, L"");
        g.note = std::wstring(L"已发送 Break：") + name;
    } else if (id == CMD_CH_EOL_LF || id == CMD_CH_EOL_CR || id == CMD_CH_EOL_CRLF) {
        std::wstring le = id == CMD_CH_EOL_CR ? L"cr" : (id == CMD_CH_EOL_CRLF ? L"crlf" : L"lf");
        ser_start_as(hwnd, 5, name, t, g.ser_ts, 0, le);
        g.note = std::wstring(L"行尾设为 ") +
                 (le == L"cr" ? L"CR" : (le == L"crlf" ? L"CRLF" : L"LF")) + L"：" + name;
    } else if (id == CMD_CH_SER_OPEN) {
        ser_start_as(hwnd, 1, name, t, 0, 0, L"");
        g.note = std::wstring(L"正在打开串口：") + name;
    } else if (id == CMD_CH_SER_CLOSE) {
        ser_start_as(hwnd, 2, name, t, 0, 0, L"");
        g.note = std::wstring(L"正在关闭串口：") + name;
    } else if (id == CMD_CH_SER_RECONNECT) {
        ser_start_as(hwnd, 7, name, t, 0, 0, L"");
        g.note = std::wstring(L"正在重连串口：") + name;
    }
    if (id == CMD_CH_OPEN_SERIAL || id == CMD_CH_CLOSE_SERIAL) {
        ChanFields f;
        f.enable = (id == CMD_CH_OPEN_SERIAL);
        g.note = std::wstring(L"正在") + (f.enable ? L"打开" : L"关闭") + L"通道 " + name + L"…";
        start_cfg_job(hwnd, 3, name, t, f);
    } else if (id == CMD_CH_EDIT || id == CMD_FILE_EDIT_CHANNEL || id == CMD_CH_SERIAL_PARAMS) {
        chan_dialog_open(hwnd, false, name, type);
        g.note = L"编辑通道参数：" + name;
    } else if (id == CMD_CH_COPY_SSH) {
        if (t != L"ssh") {
            g.note = L"复制 SSH 命令：当前通道不是 SSH 类型";
        } else {
            g.note = L"正在读取配置以拼 SSH 命令…";
            start_cfg_job(hwnd, 5, name, t, ChanFields());
        }
    } else if (id == CMD_CH_INBOUND) {
        /* 每次查询从“未复制”开始，避免上一次「是」留下的 clip_ok/clip_len
           在本次点「否」或取消后仍像刚复制成功的陈旧真值。 */
        g.clip_ok = false;
        g.clip_len = 0;
        g.note = L"正在读取入站地址与入站 SSH 访问方式…";
        /* 模态信息框会阻塞 UI 线程定时器，先把“未复制”快照刷出去，避免 /state 残留上次成功值。 */
        rebuild_state_json_now();
        start_cfg_job(hwnd, 8, name, t, ChanFields());
    } else if (id == CMD_CH_RECONNECT) {
        if (!term_bind(name, type, online)) { update_status(); return true; }
        g.log_seen = 0;
        g.log_epoch = 0;
        start_cfg_job(hwnd, 7, name, t, ChanFields());   // S87：真重连（串口重开 / SSH 重拨）
        start_host_probe(hwnd, g.host_sel);
        start_log_fetch(hwnd, g.host_sel, name, 1);
        g.note = L"重连：" + name;
    } else if (id == CMD_CH_DELETE || id == CMD_FILE_DEL_CHANNEL) {
        unsigned long long now = GetTickCount64();
        if (g.ch_del_pending != name || now - g.ch_del_tick > 5000) {
            g.ch_del_pending = name;
            g.ch_del_tick = now;
            g.note = L"删除 " + name + L"：5 秒内再按一次确认（不可撤销）";
        } else {
            g.ch_del_pending.clear();
            g.ch_del_tick = 0;
            g.note = L"正在删除通道 " + name + L"…";
            start_cfg_job(hwnd, 2, name, t, ChanFields());
        }
    } else if (id == CMD_CH_TIMESTAMP || id == CMD_CH_DISK_LOG) {
        g.note = std::wstring(id == CMD_CH_TIMESTAMP ? L"时间戳开关" : L"磁盘日志") +
                 L"：待实现（与行尾 / DTR / RTS 一起在 S21 做）";
    }
    update_status();
    ui_bridge_log("chan command %u name=%s", id, to_utf8(name).c_str());
    return true;
}

void fill_lists(HWND hwnd) {
    struct Row {
        const wchar_t* a, *b, *c;
    };
    // 通道页
    // S56：左栏太窄，长通道名只能省略；开 INFOTIP 后鼠标停一下会浮出完整名字，
    // 不会出现「两个通道都显示 ssh-link-de…」分不清的情况
    SendMessageW(g_list[0], LVM_SETEXTENDEDLISTVIEWSTYLE, 0,
                 LVS_EX_FULLROWSELECT | LVS_EX_DOUBLEBUFFER | LVS_EX_INFOTIP);
    // S58：文件页/网络页同样有截断，同样开 INFOTIP（鼠标停一下浮出完整值）
    for (int i = 1; i < 3; ++i)
        SendMessageW(g_list[i], LVM_SETEXTENDEDLISTVIEWSTYLE, 0,
                     LVS_EX_FULLROWSELECT | LVS_EX_DOUBLEBUFFER | LVS_EX_INFOTIP);
    // 列宽必须落在列表客户区内（246 面板 - 边框 - 竖向滚动条 ≈ 219），否则末列被裁
    struct Col {
        const wchar_t* name;
        int width;
    } cols[3][3] = {
        {{L"通道", 106}, {L"", 0}, {L"", 0}},           // 通道页（S56：两列，见下方填充逻辑）
        // 文件页两列：时间恒为「—」（后端文件列表不返回 mtime），宽度让给文件名，
        // 否则 s17-big-… 这类长名被截（S17 截图实测）
        {{L"文件", 156}, {L"大小", 60}, {L"", 0}},
        {{L"地址", 96}, {L"端口", 48}, {L"来源", 74}},      // 网络设备页（"TCP 转发/TFTP 网卡"要放得下）
    };
    const int ncols[3] = {1, 2, 3};
    for (int t = 0; t < 3; ++t) {
        for (int i = 0; i < ncols[t]; ++i) {
            LVCOLUMNW c{};
            c.mask = LVCF_TEXT | LVCF_WIDTH;
            c.pszText = (LPWSTR)cols[t][i].name;
            c.cx = cols[t][i].width;
            SendMessageW(g_list[t], LVM_INSERTCOLUMNW, (WPARAM)i, (LPARAM)&c);
        }
    }
    auto fill = [](HWND lv, const Row* rows, int n, int ncol) {
        for (int r = 0; r < n; ++r) {
            int idx = (int)SendMessageW(lv, LVM_GETITEMCOUNT, 0, 0);
            LVITEMW it{};
            it.mask = LVIF_TEXT;
            it.iItem = idx;                     // 追加到末尾，不能默认插到 0（会倒序）
            it.pszText = (LPWSTR)rows[r].a;
            SendMessageW(lv, LVM_INSERTITEMW, 0, (LPARAM)&it);
            LVITEMW sub{};
            if (ncol < 2) continue;
            sub.iSubItem = 1;
            sub.pszText = (LPWSTR)rows[r].b;
            SendMessageW(lv, LVM_SETITEMTEXTW, (WPARAM)idx, (LPARAM)&sub);
            if (ncol < 3) continue;             // 两列页不写第 3 列
            sub.iSubItem = 2;
            sub.pszText = (LPWSTR)rows[r].c;
            SendMessageW(lv, LVM_SETITEMTEXTW, (WPARAM)idx, (LPARAM)&sub);
        }
    };
    // S56：通道页两列 → Row 的第二格直接放状态（放类型会写到不存在的第 3 列，
    //      实测 LVM_SETITEMTEXTW 越过列数会直接让 comctl32 崩在 msvcrt）
    const Row chans[] = {{L"ok3568", L"在线", L""}, {L"ssh-link-96", L"在线", L""},
                         {L"zk-hi3095", L"离线", L""}, {L"kede-hi3095", L"离线", L""},
                         {L"noesis3588", L"在线", L""}};
    fill(g_list[0], chans, 5, 1);
    // S56：demo 行也带上类型码（1=SSH 2=串口），自绘第二行才不会空
    const wchar_t* demo_ep[5] = {L"COM5@115200", L"demo@192.168.1.96:22", L"COM7@115200",
                                 L"COM8@115200", L"demo@192.168.1.58:22"};
    for (int i = 0; i < 5; ++i) {
        LVITEMW p{};
        p.mask = LVIF_PARAM;
        p.iItem = i;
        int ty = (i == 1 || i == 4) ? 1 : 2;
        int st = (wcscmp(chans[i].b, L"离线") == 0) ? 2 : ((wcscmp(chans[i].b, L"在线") == 0) ? 1 : 0);
        p.lParam = st * 10 + ty;
        SendMessageW(g_list[0], LVM_SETITEMW, 0, (LPARAM)&p);
        g_chan_endpoint[chans[i].a] = demo_ep[i];
    }
    const Row files[] = {{L"/home/user", L"—", L"—"}, {L"boot.log", L"12 KB", L"2026-11-21"},
                         {L"app.bin", L"8.4 MB", L"2026-11-20"}, {L"config.json", L"2 KB", L"2026-11-19"}};
    fill(g_list[1], files, 4, 2);
    const Row devs[] = {{L"127.0.0.1", L"18081", L"本机"}, {L"192.168.1.54", L"18081", L"远端"},
                        {L"192.168.1.96", L"18081", L"远端"}};
    fill(g_list[2], devs, 3, 3);
    (void)hwnd;
}

// S56：给控件挂一条悬停提示（tooltip 走 TTF_SUBCLASS，不用手写 WM_MOUSEMOVE）
void tip_add(HWND owner, HWND w, const wchar_t* text) {
    if (!g_tip || !w || !text) return;
    TOOLINFOW ti{};
    ti.cbSize = sizeof(ti);
    ti.uFlags = TTF_IDISHWND | TTF_SUBCLASS;
    ti.hwnd = owner;
    ti.uId = (UINT_PTR)w;
    ti.lpszText = (LPWSTR)text;
    SendMessageW(g_tip, TTM_ADDTOOLW, 0, (LPARAM)&ti);
}

void build_children(HWND hwnd, HINSTANCE inst) {
    HDC dc = GetDC(hwnd);
    g.dpi = dc ? GetDeviceCaps(dc, LOGPIXELSY) : 96;
    if (dc) ReleaseDC(hwnd, dc);
    if (g.dpi <= 0) g.dpi = 96;
    g_font = make_font(g.dpi, 9, false);
    // S56：左栏收窄后，通道名 13 个字在 9pt 下放不进 70px 列宽 → 列表单独用 8pt，
    // 一行能完整显示 ssh-link-demo1，类型/状态也不挤（美观优先于字号统一）
    g_font_list = make_font(g.dpi, 8, false);

    // S43：自绘菜单条（替代原生菜单栏，只有它才能跟着主题变色）
    {
        WNDCLASSEXW sc{};
        sc.cbSize = sizeof(sc);
        sc.style = CS_HREDRAW | CS_VREDRAW;
        sc.lpfnWndProc = mstrip_proc;
        sc.hInstance = inst;
        sc.hCursor = LoadCursorW(nullptr, IDC_ARROW);
        sc.lpszClassName = L"SB3MenuStrip";
        RegisterClassExW(&sc);
        g_mstrip = CreateWindowExW(0, L"SB3MenuStrip", L"", WS_CHILD | WS_VISIBLE | WS_CLIPSIBLINGS,
                                   0, 0, 0, 0, hwnd, nullptr, inst, nullptr);
        if (g_mstrip) SendMessageW(g_mstrip, WM_SETFONT, (WPARAM)g_font, TRUE);
        ui_bridge_set_id(g_mstrip, "menu.bar");
    }

    for (int i = 0; i < 6; ++i) {
        g_btn[i] = CreateWindowExW(0, L"BUTTON", kBtnText[i],
                                   WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_PUSHBUTTON, 0, 0, 0, 0,
                                   hwnd, (HMENU)(UINT_PTR)kBtnId[i], inst, nullptr);
        SendMessageW(g_btn[i], WM_SETFONT, (WPARAM)g_font, TRUE);
        ui_bridge_set_id(g_btn[i], kBtnBridge[i]);
    }
    // S61：服务入口（与快捷按钮同款外观，紧跟在菜单条后面）
    for (int i = 0; i < (int)(sizeof(kSvcText) / sizeof(kSvcText[0])); ++i) {
        g_svc[i] = CreateWindowExW(0, L"BUTTON", kSvcText[i],
                                   WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_PUSHBUTTON, 0, 0, 0, 0,
                                   hwnd, (HMENU)(UINT_PTR)kSvcId[i], inst, nullptr);
        SendMessageW(g_svc[i], WM_SETFONT, (WPARAM)g_font, TRUE);
        ui_bridge_set_id(g_svc[i], kSvcBridge[i]);
    }
    g_hint = CreateWindowExW(0, L"STATIC", L"Ctrl+B 收起左栏 · F5 刷新 · Ctrl+F 查找",
                             WS_CHILD | WS_VISIBLE | SS_LEFT | SS_CENTERIMAGE | SS_ENDELLIPSIS, 0, 0, 0, 0,
                             hwnd, (HMENU)IDC_TB_HINT, inst, nullptr);
    SendMessageW(g_hint, WM_SETFONT, (WPARAM)g_font, TRUE);
    ui_bridge_set_id(g_hint, "lbl.shortcut");

    g_search = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                               WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, hwnd,
                               (HMENU)IDC_TB_SEARCH, inst, nullptr);
    SendMessageW(g_search, WM_SETFONT, (WPARAM)g_font, TRUE);
    SendMessageW(g_search, EM_SETCUEBANNER, TRUE, (LPARAM)L"终端查找（F3 跳转）…");
    SendMessageW(g_search, EM_SETLIMITTEXT, 512, 0);
    ui_bridge_set_id(g_search, "edit.search");
    SetWindowSubclass(g_search, search_sub, 2, 0);   // S31：搜索框右键菜单

    // S56：悬停提示——第一用的人不用背快捷键，鼠标停一下就告诉他是干什么的
    g_tip = CreateWindowExW(WS_EX_TOPMOST, TOOLTIPS_CLASSW, nullptr,
                            WS_POPUP | TTS_ALWAYSTIP | TTS_NOPREFIX, 0, 0, 0, 0, hwnd, nullptr,
                            inst, nullptr);
    if (g_tip) {
        SetWindowPos(g_tip, HWND_TOPMOST, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
        SendMessageW(g_tip, TTM_SETMAXTIPWIDTH, 0, (LPARAM)MulDiv(360, g.dpi, 96));
        tip_add(hwnd, g_btn[0], L"新建通道（串口 / SSH），快捷键 Ctrl+N");
        tip_add(hwnd, g_btn[1], L"刷新通道与设备列表（F5）");
        tip_add(hwnd, g_btn[2], L"重连当前通道；离线时后台也会自动重连");
        tip_add(hwnd, g_btn[3], L"断开当前通道（会话与回看保留，随时可重连）");
        tip_add(hwnd, g_btn[4], L"清屏（只清显示，回看缓冲仍可用 Ctrl+F 查）");
        tip_add(hwnd, g_btn[5], L"收起 / 展开左栏（Ctrl+B），收起后保留通道窄轨");
        tip_add(hwnd, g_svc[0], L"文件服务：TFTP / NFS / Share —— 共享目录、上传下载开关");
        tip_add(hwnd, g_svc[1], L"板网 TCP 转发：把板侧端口映射到本机（/tcp_forward）");
        tip_add(hwnd, g_svc[2], L"隧道（Tunnel）：map_http 与入站 SSH 的公网映射");
        tip_add(hwnd, g_svc[3], L"继电器面板：上电 / 下电 / 重启（板卡供电通道）");
        tip_add(hwnd, g_svc[4], L"全局配置：默认账号 / HTTP 与入站端口 / 目录 / 完整 JSON");
        tip_add(hwnd, g_search, L"终端查找：输入关键字即时高亮，F3 / Shift+F3 跳转");
    }

    g_tab = CreateWindowExW(0, WC_TABCONTROLW, L"",
                            WS_CHILD | WS_VISIBLE | WS_TABSTOP | TCS_HOTTRACK, 0, 0, 0, 0, hwnd,
                            (HMENU)IDC_TAB, inst, nullptr);
    SendMessageW(g_tab, WM_SETFONT, (WPARAM)g_font, TRUE);
    // S56：左栏收窄到 12.5% 后，「网络设备」四个字会被页签切掉；统一收成两字，
    // 页签不再溢出（第三页内容仍是网络设备，标题在列表里看得到）
    const wchar_t* pages[3] = {L"通道", L"文件", L"网络"};
    for (int i = 0; i < 3; ++i) {
        TCITEMW it{};
        it.mask = TCIF_TEXT;
        it.pszText = (LPWSTR)pages[i];
        SendMessageW(g_tab, TCM_INSERTITEMW, (WPARAM)i, (LPARAM)&it);
    }
    ui_bridge_set_id(g_tab, "tab.main");

    for (int i = 0; i < 3; ++i) {
        // S56：WS_EX_CLIENTEDGE 会画出一圈浅色 3D 立体边（深色主题下像贴了白胶带），
        // 改成单像素 WS_BORDER：边框走 COLOR_WINDOWFRAME，深色下是细黑线，干净很多
        g_list[i] = CreateWindowExW(0, WC_LISTVIEWW, L"",
                                    WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_CLIPSIBLINGS | WS_BORDER |
                                        LVS_REPORT | LVS_SINGLESEL | LVS_SHOWSELALWAYS, 0, 0, 0, 0,
                                    hwnd, (HMENU)(UINT_PTR)(IDC_CH_LIST + i * 10), inst, nullptr);
        SendMessageW(g_list[i], WM_SETFONT, (WPARAM)(g_font_list ? g_font_list : g_font), TRUE);
    }
    // S56：通道页两行版式（名字 + 类型）需要更高的行高。ListView 的行高只能由
    // 「小图标列表」的图标高度决定 → 塞一个 1px 宽、34px 高的空图标表把行高撑起来，
    // 否则第二行会被下一行压掉一半
    {
        HIMAGELIST him = ImageList_Create(1, MulDiv(34, g.dpi, 96), ILC_COLOR32, 1, 1);
        if (him) ListView_SetImageList(g_list[0], him, LVSIL_SMALL);
        // S71：文件页改成「文件名一行 + 大小/类型一行」，行高同步撑到 34px；
        //       名字独占整栏宽度，ssh-link-demo1 这类长名不再被截成 ssh-link-de…。
        HIMAGELIST himf = ImageList_Create(1, MulDiv(34, g.dpi, 96), ILC_COLOR32, 1, 1);
        if (himf) ListView_SetImageList(g_list[1], himf, LVSIL_SMALL);
        // S58：网络设备页也是两行版式（地址 / 端口·来源），第二行要留出行距 → 38px
        HIMAGELIST him2 = ImageList_Create(1, MulDiv(38, g.dpi, 96), ILC_COLOR32, 1, 1);
        if (him2) ListView_SetImageList(g_list[2], him2, LVSIL_SMALL);
    }
    // 文件页：ListView 自身会吞 Enter/Backspace，子类化后交给目录导航（键盘可测，不依赖双击）
    SetWindowSubclass(g_list[1], file_list_sub, 1, 0);
    // 拖放上传：主窗口与文件列表都接受文件投放（WM_DROPFILES 落到鼠标下的窗口）
    DragAcceptFiles(hwnd, TRUE);
    DragAcceptFiles(g_list[1], TRUE);
    ui_bridge_set_id(g_list[0], "list.channels");
    ui_bridge_set_id(g_list[1], "list.files");
    ui_bridge_set_id(g_list[2], "list.devices");
    {
        const char* head_ids[3] = {"list.channels.head", "list.files.head", "list.devices.head"};
        for (int i = 0; i < 3; ++i) {
            HWND hdr = (HWND)SendMessageW(g_list[i], LVM_GETHEADER, 0, 0);
            if (hdr) ui_bridge_set_id(hdr, head_ids[i]);
        }
    }
    fill_lists(hwnd);

    g_status = CreateWindowExW(0, STATUSCLASSNAMEW, L"", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, hwnd,
                               (HMENU)IDC_STATUSBAR, inst, nullptr);
    SendMessageW(g_status, WM_SETFONT, (WPARAM)g_font, TRUE);
    int parts[4] = {220, 420, 640, -1};
    SendMessageW(g_status, SB_SETPARTS, 4, (LPARAM)parts);
    ui_bridge_set_id(g_status, "status.bar");

    WNDCLASSEXW tc{};
    tc.cbSize = sizeof(tc);
    tc.style = CS_HREDRAW | CS_VREDRAW;
    tc.lpfnWndProc = term_proc;
    tc.hInstance = inst;
    tc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32513));
    tc.hbrBackground = nullptr;
    tc.lpszClassName = kTermClass;
    RegisterClassExW(&tc);

    // S45：WS_CLIPSIBLINGS 必须加 —— 板卡按钮是同级的兄弟窗口且压在终端上沿，
    // 终端重绘（光标闪烁/200ms 定时）会把兄弟窗口的区域一起刷掉，按钮就变成“看不见”。
    // WS_CLIPCHILDREN：分屏时 g_pane[] 是本窗的子窗格，本窗定时重绘不得覆盖子窗格区域，
    // 否则父窗正文填充会把子窗格在屏幕上的像素擦掉（离屏 DC 各自渲染仍正常）。
    g_term = CreateWindowExW(0, kTermClass, L"",
                             WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_CLIPSIBLINGS | WS_CLIPCHILDREN,
                             0, 0, 0, 0, hwnd, (HMENU)IDC_TERM_VIEW, inst, nullptr);
    ui_bridge_set_id(g_term, "term.view");

    // S20：串口开关面（会话头第二行）。父窗口是终端，所以永远落在终端矩形内，不会压到别处。
    g_ser_le = CreateWindowExW(0, WC_COMBOBOXW, L"",
                               WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST | WS_VSCROLL,
                               0, 0, 0, 0, g_term, (HMENU)IDC_SER_LE, inst, nullptr);
    SendMessageW(g_ser_le, WM_SETFONT, (WPARAM)g_font, TRUE);
    SendMessageW(g_ser_le, CB_ADDSTRING, 0, (LPARAM)L"LF");
    SendMessageW(g_ser_le, CB_ADDSTRING, 0, (LPARAM)L"CR");
    SendMessageW(g_ser_le, CB_ADDSTRING, 0, (LPARAM)L"CRLF");
    SendMessageW(g_ser_le, CB_SETCURSEL, 0, 0);
    ui_bridge_set_id(g_ser_le, "combo.ser.eol");

    // S26/S91：编码下拉挂主窗（与板卡动作按钮同级）。若仍挂 g_term，按钮 SetWindowPos
    // HWND_TOP 压在终端上沿时，点 UTF-8 会被挡（无按钮的通道正常、有按钮的 ok3568 点不到）。
    g_enc = CreateWindowExW(0, WC_COMBOBOXW, L"",
                            WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_CLIPSIBLINGS |
                                CBS_DROPDOWNLIST | WS_VSCROLL,
                            0, 0, 0, 0, hwnd, (HMENU)IDC_ENC_COMBO, inst, nullptr);
    SendMessageW(g_enc, WM_SETFONT, (WPARAM)g_font, TRUE);
    SendMessageW(g_enc, CB_ADDSTRING, 0, (LPARAM)L"UTF-8");
    SendMessageW(g_enc, CB_ADDSTRING, 0, (LPARAM)L"GBK");
    SendMessageW(g_enc, CB_ADDSTRING, 0, (LPARAM)L"自动");
    SendMessageW(g_enc, CB_SETCURSEL, 0, 0);
    ui_bridge_set_id(g_enc, "combo.enc");
    {
        std::wstring ini = prefs_path();
        if (!ini.empty()) {
            int e = GetPrivateProfileIntW(L"term", L"encoding", 0, ini.c_str());
            if (e < 0 || e > 2) e = 0;
            g_term_enc = e;
            SendMessageW(g_enc, CB_SETCURSEL, (WPARAM)e, 0);
            // S91：字号全局 [term] pt，与编码分离；缺省/越界回 11
            int pt = (int)GetPrivateProfileIntW(L"term", L"pt", 11, ini.c_str());
            if (pt < kPtMin || pt > kPtMax) pt = 11;
            g.term_pt = pt;
        }
    }

    struct { HWND* h; UINT id; const wchar_t* text; const char* bid; DWORD style; } items[7] = {
        {&g_ser_dtr, IDC_SER_DTR, L"DTR↑", "btn.ser.dtr", BS_PUSHBUTTON},
        {&g_ser_rts, IDC_SER_RTS, L"RTS↑", "btn.ser.rts", BS_PUSHBUTTON},
        {&g_ser_brk, IDC_SER_BRK, L"Break", "btn.ser.break", BS_PUSHBUTTON},
        {&g_ser_ts, IDC_SER_TS, L"时间戳", "check.ser.timestamp", BS_AUTOCHECKBOX},
        {&g_ser_disk, IDC_SER_DISK, L"磁盘日志", "check.ser.logdisk", BS_AUTOCHECKBOX},
        {&g_ser_power, IDC_SER_POWER, L"开/关", "btn.ser.power", BS_PUSHBUTTON},
        {&g_ser_recon, IDC_SER_RECON, L"重连", "btn.ser.reconnect", BS_PUSHBUTTON},
    };
    for (auto& it : items) {
        *it.h = CreateWindowExW(0, L"BUTTON", it.text,
                                WS_CHILD | WS_VISIBLE | WS_TABSTOP | it.style, 0, 0, 0, 0,
                                g_term, (HMENU)(UINT_PTR)it.id, inst, nullptr);
        SendMessageW(*it.h, WM_SETFONT, (WPARAM)g_font, TRUE);
        ui_bridge_set_id(*it.h, it.bid);
    }

    // 定稿要求：板卡按钮在会话框「顶部」，底部无按钮条。
    const wchar_t* board_text[4] = {L"电源", L"复位", L"串口", L"网口"};
    const char* board_id[4] = {"btn.board.power", "btn.board.reset", "btn.board.uart",
                              "btn.board.net"};
    for (int i = 0; i < 4; ++i) {
        g_board[i] = CreateWindowExW(0, L"BUTTON", board_text[i],
                                     WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_PUSHBUTTON, 0, 0, 0,
                                     0, hwnd, (HMENU)(UINT_PTR)(IDC_TERM_ACT_FIRST + i), inst,
                                     nullptr);
        SendMessageW(g_board[i], WM_SETFONT, (WPARAM)g_font, TRUE);
        ui_bridge_set_id(g_board[i], board_id[i]);
    }
    // S60：板卡自定义动作按钮（「板卡按钮编辑器…」里配的那批）—— 默认隐藏，
    // 通道绑定后按 /actions 的 buttons 填充并在 layout 里排进会话头顶部条
    static const char* act_ids[kActBarMax] = {"btn.act.0", "btn.act.1", "btn.act.2", "btn.act.3",
                                              "btn.act.4", "btn.act.5", "btn.act.6", "btn.act.7"};
    for (int i = 0; i < kActBarMax; ++i) {
        g_act[i] = CreateWindowExW(0, L"BUTTON", L"",
                                   WS_CHILD | WS_TABSTOP | BS_PUSHBUTTON, 0, 0, 0, 0, hwnd,
                                   (HMENU)(UINT_PTR)(IDC_TERM_ACT_FIRST + 4 + i), inst, nullptr);
        SendMessageW(g_act[i], WM_SETFONT, (WPARAM)g_font, TRUE);
        ui_bridge_set_id(g_act[i], act_ids[i]);
        g_act_label[i].clear();
    }

    // 通道页主机来源（默认本机 loopback），只在该页显示
    g_host = CreateWindowExW(0, WC_COMBOBOXW, L"",
                             WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST |
                                 WS_VSCROLL,
                             0, 0, 0, 0, hwnd, (HMENU)IDC_CH_HOST_COMBO, inst, nullptr);
    SendMessageW(g_host, WM_SETFONT, (WPARAM)g_font, TRUE);
    // S56：左栏只有 ~150px，下拉要能一眼读完，不靠省略号
    // S89：来源列表 = 默认本机 + hosts.json 追加项（远程工具主机）
    for (int i = 0; i < kHostCount; ++i)
        SendMessageW(g_host, CB_ADDSTRING, 0, (LPARAM)kHosts[i].label.c_str());
    SendMessageW(g_host, CB_SETCURSEL, 0, 0);
    // 主机来源记忆（ui_prefs.ini，D7 口径：只存选择，不存密码）
    {
        std::wstring ini = prefs_path();
        int sel = 0;
        if (!ini.empty()) {
            sel = GetPrivateProfileIntW(L"hosts", L"selected", 0, ini.c_str());
            if (sel < 0 || sel >= kHostCount) sel = 0;
            SendMessageW(g_host, CB_SETCURSEL, sel, 0);
            g.host_sel = sel;
        }
    }
    ui_bridge_set_id(g_host, "combo.host");
    SetWindowSubclass(g_host, host_sub, 3, 0);       // S31：主机下拉右键菜单

    // S76：网络页扫描条 —— 范围（可编辑）+ 扫描 + 结果计数，仅网络页展开时显示
    g_dev_range = CreateWindowExW(0, WC_COMBOBOXW, L"",
                                  WS_CHILD | WS_TABSTOP | CBS_DROPDOWN | CBS_AUTOHSCROLL |
                                      WS_VSCROLL,
                                  0, 0, 0, 0, hwnd, (HMENU)(UINT_PTR)IDC_DEV_RANGE, inst, nullptr);
    SendMessageW(g_dev_range, WM_SETFONT, (WPARAM)g_font, TRUE);
    SendMessageW(g_dev_range, CB_ADDSTRING, 0, (LPARAM)L"本机局域网");
    SendMessageW(g_dev_range, CB_ADDSTRING, 0, (LPARAM)L"192.168.1.0/24");
    SendMessageW(g_dev_range, CB_ADDSTRING, 0, (LPARAM)L"self");
    SendMessageW(g_dev_range, CB_SETCURSEL, 0, 0);
    ui_bridge_set_id(g_dev_range, "combo.dev.range");
    if (HWND ed = GetWindow(g_dev_range, GW_CHILD))
        ui_bridge_set_id(ed, "edit.dev.range");

    g_dev_scan = CreateWindowExW(0, L"BUTTON", L"扫描",
                                 WS_CHILD | WS_TABSTOP | BS_PUSHBUTTON, 0, 0, 0, 0, hwnd,
                                 (HMENU)(UINT_PTR)IDC_DEV_SCAN, inst, nullptr);
    SendMessageW(g_dev_scan, WM_SETFONT, (WPARAM)g_font, TRUE);
    ui_bridge_set_id(g_dev_scan, "btn.dev.scan");

    g_dev_count_lbl = CreateWindowExW(0, L"STATIC", L"未扫描局域网",
                                      WS_CHILD | SS_LEFT | SS_CENTERIMAGE | SS_ENDELLIPSIS, 0, 0,
                                      0, 0, hwnd, (HMENU)(UINT_PTR)IDC_DEV_COUNT, inst, nullptr);
    SendMessageW(g_dev_count_lbl, WM_SETFONT, (WPARAM)g_font_list, TRUE);
    ui_bridge_set_id(g_dev_count_lbl, "lbl.dev.count");
    tip_add(hwnd, g_dev_range, L"扫描范围：本机局域网 / CIDR（如 192.168.1.0/24）/ 单个 IP；self 只测本机网卡");
    tip_add(hwnd, g_dev_scan, L"用 EADK1(18071) + SSHBM1(38472) 广播发现局域网 SSH Bridge");

    // 文件页新建文件夹名字输入（默认隐藏；Enter 确定 / Esc 取消，不做模态对话框）
    g_fname = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                              WS_CHILD | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, hwnd,
                              (HMENU)IDC_FILE_NAME_EDIT, inst, nullptr);
    SendMessageW(g_fname, WM_SETFONT, (WPARAM)g_font, TRUE);
    SendMessageW(g_fname, EM_SETCUEBANNER, TRUE, (LPARAM)L"新文件夹名（Enter 确定 / Esc 取消）");
    ui_bridge_set_id(g_fname, "edit.newname");

    // S89：文件页路径栏。左栏只有 ~174px，路径独占一行，右侧两颗 22px 小按钮负责
    //      「返回上级」和「刷新」，不再只靠 Backspace / 右键菜单。
    g_file_crumb = CreateWindowExW(0, L"STATIC", L"共享 / 根目录",
                                   WS_CHILD | SS_LEFT | SS_CENTERIMAGE | SS_ENDELLIPSIS,
                                   0, 0, 0, 0, hwnd, (HMENU)IDC_FILE_BREADCRUMB, inst, nullptr);
    SendMessageW(g_file_crumb, WM_SETFONT, (WPARAM)(g_font_list ? g_font_list : g_font), TRUE);
    ui_bridge_set_id(g_file_crumb, "lbl.file.path");

    g_file_up = CreateWindowExW(0, L"BUTTON", L"↑",
                                WS_CHILD | WS_TABSTOP | BS_PUSHBUTTON, 0, 0, 0, 0, hwnd,
                                (HMENU)IDC_FILE_UP, inst, nullptr);
    SendMessageW(g_file_up, WM_SETFONT, (WPARAM)g_font, TRUE);
    ui_bridge_set_id(g_file_up, "btn.file.up");

    g_file_refresh = CreateWindowExW(0, L"BUTTON", L"⟳",
                                     WS_CHILD | WS_TABSTOP | BS_PUSHBUTTON, 0, 0, 0, 0, hwnd,
                                     (HMENU)IDC_FILE_REFRESH, inst, nullptr);
    SendMessageW(g_file_refresh, WM_SETFONT, (WPARAM)g_font, TRUE);
    ui_bridge_set_id(g_file_refresh, "btn.file.refresh");

    // 列表为空、正在读取、未连主机或读取失败时覆盖在列表内容区，避免整页空白。
    g_file_state = CreateWindowExW(0, L"STATIC", L"", WS_CHILD | SS_LEFT | SS_NOPREFIX,
                                   0, 0, 0, 0, hwnd, nullptr, inst, nullptr);
    SendMessageW(g_file_state, WM_SETFONT, (WPARAM)(g_font_list ? g_font_list : g_font), TRUE);
    ui_bridge_set_id(g_file_state, "lbl.file.state");

    for (HWND w : {g_file_crumb, g_file_up, g_file_refresh, g_file_state})
        if (w) sb3::theme::attach(w);
    tip_add(hwnd, g_file_up, L"返回上级目录（Backspace 同效）");
    tip_add(hwnd, g_file_refresh, L"刷新当前共享目录（F5 也会刷新三页）");


    SetTimer(hwnd, kTimerCaret, 500, nullptr);
    SetTimer(hwnd, kTimerProbe, 3000, nullptr);   // 失败自动重探，避免 manager 启动竞争
    SetTimer(hwnd, kTimerLists, 5000, nullptr);   // 通道状态 5s 轮询
    SetTimer(hwnd, kTimerLog, 500, nullptr);      // 终端日志 500ms 增量
    SetTimer(hwnd, kTimerWatch, 3000, nullptr);   // S39：串口热插拔 + 自动跟随 3s 轮询
    start_host_probe(hwnd, g.host_sel);

    // /state 只回放 UI 线程做好的快照：桥接 HTTP 线程直接读控件，
    // 会与列表填表/页面切换竞态（S16 实测直接崩进程）。快照由 200ms timer 刷新。
    ui_bridge_set_state_provider(
        [](char* out, int cap, void*) {
            if (!out || cap <= 0) return;
            out[0] = '\0';
            EnterCriticalSection(&g_state_cs);
            std::snprintf(out, (size_t)cap, "%s", g_state_json.c_str());
            LeaveCriticalSection(&g_state_cs);
        },
        nullptr);
}

// 只允许在 UI 线程调用：把控件真值序列化成 /state 快照
static ULONGLONG g_state_last_ms = 0;
static int g_state_dirty = 0;

void rebuild_state_json_now() {
    /* PaneScope 会把 g.cur_chan 临时换成聚焦分屏通道；若此刻重建快照，
       pane_chans[0] 就会串成该分屏通道并出现重复绑定。延后到退出上下文再刷。 */
    if (g_ctx_pane > 0) { g_state_dirty = 1; return; }
    g_state_dirty = 0;
    g_state_last_ms = GetTickCount64();
    std::vector<char> outbuf(65536, 0);
    char* out = outbuf.data();
    const size_t out_cap = outbuf.size();
    {
            std::wstring sbuf;
            if (g_search) {
                int slen = GetWindowTextLengthW(g_search);
                if (slen > 0) {
                    sbuf.resize((size_t) slen + 1, L'\0');
                    GetWindowTextW(g_search, &sbuf[0], slen + 1);
                    sbuf.resize(wcslen(sbuf.c_str()));
                }
            }
            int tab = g_tab ? TabCtrl_GetCurSel(g_tab) : 0;
            int ch = g_list[0] ? ListView_GetNextItem(g_list[0], -1, LVNI_SELECTED) : -1;
            int fl = g_list[1] ? ListView_GetNextItem(g_list[1], -1, LVNI_SELECTED) : -1;
            int dv = g_list[2] ? ListView_GetNextItem(g_list[2], -1, LVNI_SELECTED) : -1;
            int hs = g_host ? (int)SendMessageW(g_host, CB_GETCURSEL, 0, 0) : 0;
            wchar_t hbuf[128] = {0};
            if (g_host && hs >= 0) SendMessageW(g_host, CB_GETLBTEXT, hs, (LPARAM)hbuf);
            // S44：分屏状态（窗格数 / 聚焦窗格 / 各窗格回滚偏移 / 各窗格矩形）
            std::wstring poffs, prects, pchans, pio;
            for (int i = 0; i < 4; ++i) {
                if (i) pchans += L"|";
                if (i < g_panes) pchans += (i == 0) ? g.cur_chan
                                                    : (g_pane[i] ? pane_view(g_pane[i])->chan : std::wstring());
            }
            for (int i = 0; i < 4; ++i) {
                if (i) pio += L"|";
                if (i < g_panes && g_pane[i]) {
                    PaneView* pv = pane_view(g_pane[i]);
                    std::wstring pchan = (i == 0) ? g.cur_chan : pv->chan;
                    int ponline = (i == 0) ? ((g.cur_online && chan_device_online(g.cur_chan)) ? 1 : 0)
                                           : ((pv->online && chan_device_online(pv->chan)) ? 1 : 0);
                    int pws = (i == 0) ? (wslog::open(0) ? 1 : 0) : pv->ws_up;
                    pio += pchan + L":" + std::to_wstring(pv->tx_ok) + L":" +
                           std::to_wstring(pv->tx_fail) + L":" +
                           std::to_wstring(ponline) + L":" + std::to_wstring(pws);
                }
            }
            for (int i = 0; i < 4; ++i) {
                int off = 0, px = 0, py = 0, pw = 0, ph = 0;
                if (g_pane[i] && IsWindowVisible(g_pane[i])) {
                    off = pane_view(g_pane[i])->off;
                    RECT r{};
                    GetWindowRect(g_pane[i], &r);
                    POINT pt = {r.left, r.top};
                    ScreenToClient(g_term, &pt);
                    px = pt.x;
                    py = pt.y;
                    pw = r.right - r.left;
                    ph = r.bottom - r.top;
                }
                if (i) {
                    poffs += L",";
                    prects += L";";
                }
                poffs += std::to_wstring(off);
                prects += std::to_wstring(px) + L"," + std::to_wstring(py) + L"," +
                          std::to_wstring(pw) + L"," + std::to_wstring(ph);
            }
            int pane_focus_idx = -1;
            for (int i = 0; i < 4; ++i)
                if (g_pane[i] && g_pane[i] == g_pane_focus) pane_focus_idx = i;
            // Agent 锁快照：{ "通道名": {host, session_id, expires_in_ms}, ... }
            char locks_buf[4096];
            {
                size_t pos = 0;
                locks_buf[pos++] = '{';
                locks_buf[pos] = '\0';
                bool first = true;
                for (const auto& kv : g_chan_lock_sid) {
                    std::wstring host;
                    auto hit = g_chan_lock_host.find(kv.first);
                    if (hit != g_chan_lock_host.end()) host = hit->second;
                    int64_t left = 0;
                    auto eit = g_chan_lock_left_ms.find(kv.first);
                    if (eit != g_chan_lock_left_ms.end()) left = eit->second;
                    std::string kn = json_escape(to_utf8(kv.first));
                    std::string hn = json_escape(to_utf8(host));
                    std::string sn = json_escape(to_utf8(kv.second));
                    char one[512];
                    int n = std::snprintf(one, sizeof(one),
                                          "%s\"%s\":{\"host\":\"%s\",\"session_id\":\"%s\",\"expires_in_ms\":%lld}",
                                          first ? "" : ",", kn.c_str(), hn.c_str(), sn.c_str(),
                                          (long long)left);
                    if (n < 0 || pos + (size_t)n + 2 >= sizeof(locks_buf)) break;
                    memcpy(locks_buf + pos, one, (size_t)n);
                    pos += (size_t)n;
                    locks_buf[pos] = '\0';
                    first = false;
                }
                if (pos + 1 < sizeof(locks_buf)) {
                    locks_buf[pos++] = '}';
                    locks_buf[pos] = '\0';
                }
            }
            std::snprintf(out, out_cap,
                          "{\"tab\":%d,\"search\":\"%s\",\"term_keys\":%d,\"last_vk\":%d,"
                          "\"term_text\":\"%s\",\"clicks_total\":%d,\"clicks_new\":%d,"
                          "\"clicks_refresh\":%d,\"left_collapsed\":%s,"
                          "\"ch_sel\":%d,\"file_sel\":%d,\"dev_sel\":%d,\"menu_last\":%d,"
                          "\"board_last\":%d,\"board_count\":%d,\"host_sel\":%d,\"host_name\":\"%s\","
                          "\"host_probe\":%d,\"host_ver\":\"%s\",\"host_ms\":%d,\"chan_rows\":%d,"
                          "\"file_rows\":%d,\"sh_open_busy\":%s,\"sh_open_ok\":%d,\"sh_open_fail\":%d,"
                          "\"sh_open_shell\":%d,\"sh_open_path\":\"%s\","
                          "\"dev_rows\":%d,\"dev_scan_count\":%d,"
                          "\"dev_scan_note\":\"%s\",\"dev_range\":\"%s\",\"tftp_path\":\"%s\","
                          "\"cur_chan\":\"%s\",\"focus_chan\":\"%s\",\"cur_type\":\"%s\",\"cur_online\":%s,"
                          "\"ws_state\":\"%s\",\"term_rows\":%d,\"term_cols\":%d,\"cur_row\":%d,\"cur_col\":%d,\"cur_line\":%d,\"cup_row\":%d,\"cup_col\":%d,\"log_lines\":%d,\"log_seen\":%llu,"
                          "\"log_polls\":%d,\"write_ok\":%d,\"write_fail\":%d,"
                          "\"current_board\":\"%s\",\"last_error\":\"%s\","
                          "\"up_busy\":%s,\"up_ok\":%d,\"up_fail\":%d,\"up_total\":%d,"
                          "\"up_index\":%d,\"up_pct\":%d,\"up_name\":\"%s\",\"up_note\":\"%s\","
                          "\"dl_busy\":%s,\"dl_ok\":%d,\"dl_fail\":%d,\"dl_bytes\":%d,"
                          "\"dl_path\":\"%s\",\"file_md5\":\"%s\",\"file_md5_name\":\"%s\","
                          "\"file_md5_size\":%lld,\"mkdir_open\":%s,\"dir_last\":\"%s\","
                          "\"fname_mode\":%d,\"rename_count\":%d,\"rename_last\":\"%s\","
                          "\"del_pending\":\"%s\",\"mkdir_count\":%d,\"del_count\":%d,"
                          "\"last_op_err\":\"%s\","
                          "\"chan_dlg_open\":%s,\"chan_is_new\":%s,\"chan_saved\":%d,"
                          "\"chan_save_fail\":%d,\"chan_enable_ok\":%d,\"chan_del_pending\":\"%s\","
                          "\"chan_err\":\"%s\",\"clip_ok\":%s,\"clip_len\":%d,"
                          "\"ser_strip\":%s,\"ser_open\":%d,\"ser_conn\":%s,\"ser_dtr\":%s,"
                          "\"ser_rts\":%s,\"ser_eol\":\"%s\",\"ser_ts\":%s,\"ser_disk\":%s,"
                          "\"ser_disk_path\":\"%s\",\"ser_ok\":%d,\"ser_fail\":%d,"
                          "\"ser_err\":\"%s\",\"ser_status_reads\":%d,\"enter_hex\":\"%s\","
                          "\"term_pt\":%d,\"scroll_off\":%d,\"term_lines\":%d,"
                          "\"ansi_seqs\":%d,\"ansi_colors\":%d,\"ansi_true\":%d,"
                          "\"copy_ok\":%d,\"copy_fail\":%d,\"paste_ok\":%d,"
                          "\"svc_open\":%s,\"svc_sel\":%d,\"ctl_sel\":%d,\"ctl_group\":%d,"
                          "\"cfg_tab\":%d,\"cfg_open\":%s,\"cfg_detail_chars\":%d,\"svc_fetches\":%d,\"svc_posts\":%d,"
                          "\"svc_note\":\"%s\",\"svc_hwnd\":%llu,"
                          "\"tray_on\":%s,\"tray_clicks\":%d,\"tray_shows\":%d,\"tray_hides\":%d,"
                          "\"close_to_tray\":%s,\"win_visible\":%s,\"tray_note\":\"%s\","
                          "\"ports_n\":%d,\"ports_fetches\":%d,\"ports_note\":\"%s\",\"cd_dev_items\":%d,\"cd_hwnd\":%llu,"
                          "\"ansi_cr\":%d,\"ansi_el\":%d,\"ansi_cha\":%d,\"ansi_ed\":%d,\"ansi_cup\":%d,\"ansi_cud\":%d,\"ansi_il\":%d,\"ansi_dl\":%d,\"ansi_region\":%d,\"ansi_scr\":%d,\"ansi_ich\":%d,\"ansi_dch\":%d,\"ansi_ech\":%d,\"ansi_scp\":%d,\"term_tail\":\"%s\",\"term_enc\":%d,\"enc_fallback\":%d,\"sel_active\":%s,\"sel_block\":%s,\"sel_lines\":%d,\"sel_chars\":%d,\"sel_copy_ok\":%d,\"sel_copy_fail\":%d,\"sel_drags\":%d,\"sel_head\":\"%s\",\"grid_x0\":%d,\"grid_y0\":%d,\"grid_lh\":%d,\"grid_cw\":%d,"                          "\"save_ok\":%d,\"save_path\":\"%s\","
                          "\"ctx_items\":%d,\"ctx_places\":%d,\"ed_ops\":%d,\"dev_ops\":%d,"
                          "\"chan_batch\":%d,\"term_menu_n\":%d,\"fullscreen\":%s,\"stty_ok\":%d,"
                          "\"log_dl_ok\":%d,\"log_dl_n\":%llu,\"log_dl_path\":\"%s\","
                          "\"find_q\":\"%s\",\"find_hits\":%d,\"find_idx\":%d,\"find_line\":%d,\"find_jumps\":%d,"
                          "\"macro_running\":%d,\"macro_total\":%d,\"macro_sent\":%d,\"macro_ok\":%d,\"macro_runs\":%d,"
                          "\"macro_hwnd\":%llu,"
                          "\"be_hwnd\":%llu,\"be_n\":%d,\"be_board\":\"%s\",\"be_saves\":%d,\"be_err\":%d,\"be_dirty\":%d,\"be_sel\":%d,\"be_script\":%d,\"be_en\":%d,\"be_note\":\"%s\",\"be_loads\":%d,"
                          "\"sf_hwnd\":%llu,\"sf_state\":%d,\"sf_pct\":%d,\"sf_max_pct\":%d,\"sf_sent\":%llu,\"sf_total\":%llu,"
                          "\"sf_chan\":\"%s\",\"sf_proto\":\"%s\",\"sf_file\":\"%s\",\"sf_runs\":%d,\"sf_ok\":%d,\"sf_fail\":%d,"
                          "\"sf_msg\":\"%s\",\"sf_chans\":%d,"
                          "\"su_hwnd\":%llu,\"su_busy\":%s,\"su_pct\":%d,\"su_sent\":%llu,\"su_total\":%llu,\"su_bytes\":%llu,"
                          "\"su_dir\":\"%s\",\"su_file\":\"%s\",\"su_ok\":%d,\"su_fail\":%d,\"su_msg\":\"%s\","
                          "\"upd_hwnd\":%llu,\"upd_busy\":%d,\"upd_armed\":%d,\"upd_pct\":%d,"
                          "\"upd_phase\":\"%s\",\"upd_cur\":\"%s\",\"upd_latest\":\"%s\",\"upd_msg\":\"%s\","
                          "\"upd_runs\":%d,\"upd_posts\":%d,\"upd_errors\":%d,"
                          "\"seq_hwnd\":%llu,\"seq_sends\":%d,\"seq_ok\":%d,\"seq_err\":%d,"
                          "\"seq_keys\":\"%s\",\"seq_dur\":\"%s\",\"seq_int\":\"%s\",\"seq_note\":\"%s\","
                          "\"watch_on\":%s,\"watch_polls\":%d,\"watch_new\":%d,\"watch_gone\":%d,"
                          "\"watch_ports\":%d,\"watch_note\":\"%s\","
                          "\"follow_on\":%s,\"follow_switches\":%d,\"follow_last\":\"%s\","
                          "\"backend\":\"%s\",\"note\":\"%s\",\"theme\":%d,\"theme_count\":%d,\"theme_name\":\"%s\",\"theme_ctl\":%d,\"theme_cd\":%d,\"theme_items\":%d,\"theme_sel\":%d,\"theme_conv\":%d,\"theme_meas\":%d,\"theme_draw\":%d,"
                          "\"panes\":%d,\"split_lr\":%s,\"pane_focus\":%d,\"pane_offs\":\"%s\",\"pane_rects\":\"%s\","
                          "\"tray_menu_n\":%d,\"tray_autostart\":%s,\"log_poll_ms\":%d,"
                          "\"ws_open\":%s,\"ws_frames\":%d,\"ws_bytes\":%d,\"ws_err\":%d,"
                          "\"echo_ms\":%d,\"echo_n\":%d,\"echo_avg\":%d,"
                          "\"dbg_cw\":%d,\"dbg_ch\":%d,\"dbg_top\":%d,\"dbg_sb\":%d,\"dbg_dpi\":%d,"
                          "\"dbg_term\":[%d,%d,%d,%d],"
                          "\"pct_w\":%d,\"pct_h\":%d,\"tab_mini\":%s,"
    "\"auto_left\":false,\"compact_left\":%s,\"status_show\":%s,\"pane_chans\":\"%s\",\"pane_io\":\"%s\",\"caret_blink\":%s,"
                          "\"chan_ctx_mode\":%d,\"chan_ctx_name\":\"%s\",\"chan_ctx_n\":%d,\"chan_locks\":%s}",
                          tab, json_escape(to_utf8(sbuf)).c_str(), g.term_keys, g.last_vk,
                          json_escape(to_utf8(g.term_text)).c_str(),
                          g.clicks[0] + g.clicks[1] + g.clicks[2] + g.clicks[3] + g.clicks[4] +
                              g.clicks[5],
                          g.clicks[0], g.clicks[1], g.left_collapsed ? "true" : "false", ch, fl,
                          dv, g.menu_last, g.board_last, g.board_count, hs,
                          json_escape(to_utf8(hbuf)).c_str(), g.host_probe,
                          json_escape(g.host_ver).c_str(), g.host_ms, g.chan_rows, g.file_rows,
                          g_sh_open_busy ? "true" : "false", g_sh_open_ok, g_sh_open_fail,
                          g_sh_open_shell, json_escape(to_utf8(g_sh_open_path)).c_str(),
                          g.dev_rows, g.dev_scan_count,
                          json_escape(to_utf8(g.dev_scan_note)).c_str(),
                          json_escape(to_utf8(g.dev_range)).c_str(),
                          json_escape(g.tftp_path).c_str(),
                          json_escape(to_utf8(g.cur_chan)).c_str(),
                          json_escape(to_utf8(term_focus_chan())).c_str(),
                          json_escape(to_utf8(g.cur_type)).c_str(),
                          (g.cur_online && chan_device_online(g.cur_chan)) ? "true" : "false",
                          g.cur_chan.empty() ? "idle"
                              : ((g.cur_online && chan_device_online(g.cur_chan)) ? "streaming"
                                                                                 : "offline"),
                          g.term_rows, g.term_cols, g.cur_row, g.cur_col, g.cur_line, g.cup_row, g.cup_col, (int)std::count(g.term_log.begin(), g.term_log.end(), L'\n'),
                          (unsigned long long)g.log_seen, g.log_polls, g.write_ok, g.write_fail,
                          json_escape(to_utf8(term_focus_chan())).c_str(),
                          json_escape(to_utf8(g.last_file_err)).c_str(),
                          g.up_busy ? "true" : "false", g.up_ok, g.up_fail, g.up_total, g.up_index,
                          g.up_pct, json_escape(to_utf8(g.up_name)).c_str(),
                          json_escape(to_utf8(g.up_note)).c_str(),
                          g.dl_busy ? "true" : "false", g.dl_ok, g.dl_fail, g.dl_bytes,
                          json_escape(to_utf8(g.dl_path)).c_str(),
                          json_escape(to_utf8(g.file_md5)).c_str(),
                          json_escape(to_utf8(g.file_md5_name)).c_str(), g.file_md5_size,
                          g.mkdir_open ? "true" : "false",
                          json_escape(to_utf8(g.dir_last)).c_str(),
                          g.fname_mode, g.rename_count,
                          json_escape(to_utf8(g.rename_last)).c_str(),
                          json_escape(to_utf8(g.del_pending)).c_str(), g.mkdir_count,
                          g.del_count, json_escape(to_utf8(g.last_op_err)).c_str(),
                          g_chan_dlg ? "true" : "false", g_chan_is_new ? "true" : "false",
                          g.ch_save_ok, g.ch_save_fail, g.ch_enable_ok,
                          // 二按确认只活 5 秒：过期的 pending 不该再显示成“还等着你按”
                          json_escape(to_utf8((GetTickCount64() - g.ch_del_tick) < 5000
                                                  ? g.ch_del_pending
                                                  : std::wstring()))
                              .c_str(),
                          json_escape(to_utf8(g.ch_last_err)).c_str(),
                          g.clip_ok ? "true" : "false", g.clip_len,
                          ser_strip_show(term_client_w()) ? "true" : "false",
                          g.ser_open, g.ser_conn ? "true" : "false",
                          g.ser_dtr ? "true" : "false", g.ser_rts ? "true" : "false",
                          json_escape(to_utf8(g.ser_le)).c_str(),
                          g.ser_ts ? "true" : "false", g.ser_disk ? "true" : "false",
                          json_escape(to_utf8(g.ser_disk_path)).c_str(),
                          g.ser_ok, g.ser_fail,
                          json_escape(to_utf8(g.ser_last_err)).c_str(), g.ser_status_reads,
                          term_enter_hex().c_str(),
                          g.term_pt, g.scroll_off, g.term_total_lines, g.ansi_seqs,
                          g.ansi_colors, g.ansi_true, g.copy_ok, g.copy_fail, g.paste_ok,
                          (g_svc_dlg || g_ctl_dlg || g_sh_dlg) ? "true" : "false", g_svc_sel, g_ctl_sel, g_ctl_group,
                          g_gc_tabsel, g_gc_dlg ? "true" : "false", g_gc_detail_chars,
                          g_svc_fetches, g_svc_posts,
                          json_escape(to_utf8(g_svc_note)).c_str(), g_svc_hwnd,
                          g_tray_on ? "true" : "false", g_tray_clicks, g_tray_shows, g_tray_hides,
                          g_close_to_tray ? "true" : "false",
                          (g_main && IsWindowVisible(g_main)) ? "true" : "false",
                          json_escape(to_utf8(g_tray_note)).c_str(),
                          (int)g_ports.size(), g_ports_fetches,
                          json_escape(to_utf8(g_ports_note)).c_str(),
                          g_chan_dlg && g_cd_ctl[kCRDev]
                              ? (int)SendMessageW(g_cd_ctl[kCRDev], CB_GETCOUNT, 0, 0)
                              : 0,
                          (unsigned long long)(uintptr_t)(g_chan_dlg ? g_chan_dlg : nullptr),
                          g_ansi_cr, g_ansi_el, g_ansi_cha, g_ansi_ed, g_ansi_cup, g_ansi_cud,
                          g_ansi_il, g_ansi_dl, g_ansi_region, g_ansi_scr,
                          g_ansi_ich, g_ansi_dch, g_ansi_ech, g_ansi_scp,
                          json_escape(to_utf8(g_term_tail)).c_str(), g_term_enc, g_enc_fallback,
                          g_sel_active ? "true" : "false", g_sel_block ? "true" : "false",
                          g_sel_lines, g_sel_chars, g_sel_copy_ok, g_sel_copy_fail, g_sel_drags,
                          json_escape(to_utf8(g_sel_head)).c_str(),
                          g_grid_x0, g_grid_y0, g_grid_lh, g_grid_cw,
                          g.save_ok, json_escape(to_utf8(g.save_path)).c_str(),
                          g_ctx_items, 11, g_ed_ops, g_dev_ops, g_chan_batch,

                          g_term_menu_items, g_fullscreen ? "true" : "false", g_stty_ok,
                          g.log_dl_ok, (unsigned long long)g.log_dl_n,
                          json_escape(to_utf8(g.log_dl_path)).c_str(),
                          json_escape(to_utf8(g.find_q)).c_str(), g.find_hits,
                          g.find_idx >= 0 ? g.find_idx + 1 : 0,
                          g.find_line >= 0 ? g.find_line + 1 : 0, g.find_jumps,
                          g_macro_running, g_macro_total, g_macro_sent, g_macro_ok, g_macro_runs,
                          g_macro_hwnd,
                          g_be_hwnd, (int)g_be_items.size(), json_escape(to_utf8(g_be_board)).c_str(), g_be_saves,
                          g_be_err, g_be_dirty, g_be_sel, (int)be_cur_script(), (int)be_cur_en(), json_escape(to_utf8(g_be_note)).c_str(),
                          g_be_loads,
                          g_sf_hwnd, g_sf_state, g_sf_pct, g_sf_max_pct,
                          (unsigned long long)g_sf_sent, (unsigned long long)g_sf_total,
                          json_escape(to_utf8(g_sf_chan)).c_str(),
                          json_escape(to_utf8(g_sf_proto)).c_str(),
                          json_escape(to_utf8(g_sf_file)).c_str(),
                          g_sf_runs, g_sf_ok, g_sf_fail,
                          json_escape(to_utf8(g_sf_msg)).c_str(),
                          (int)g_sf_chans.size(),
                          g_su_hwnd, g_su_busy ? "true" : "false", g_su_pct,
                          (unsigned long long)g_su_sent, (unsigned long long)g_su_total,
                          (unsigned long long)g_su_bytes,
                          json_escape(to_utf8(g_su_dir)).c_str(),
                          json_escape(to_utf8(g_su_file_path)).c_str(),
                          g_su_ok, g_su_fail, json_escape(to_utf8(g_su_msg)).c_str(),
                          g_upd_hwnd, g_upd_busy, g_upd_armed, g_upd_pct,
                          json_escape(to_utf8(g_upd_phase)).c_str(),
                          json_escape(to_utf8(g_upd_cur)).c_str(),
                          json_escape(to_utf8(g_upd_latest)).c_str(),
                          json_escape(to_utf8(g_upd_msg)).c_str(),
                          g_upd_runs, g_upd_posts, g_upd_errors,
                          (unsigned long long)(uintptr_t)(g_seq_dlg ? g_seq_dlg : nullptr),
                          g_seq_sends, g_seq_ok, g_seq_err,
                          json_escape(to_utf8(seq_keys_text())).c_str(),
                          json_escape(to_utf8(seq_num_text(g_seq_dur, L"7"))).c_str(),
                          json_escape(to_utf8(seq_num_text(g_seq_int, L"0.1"))).c_str(),
                          json_escape(to_utf8(g_seq_note)).c_str(),
                          g_watch_enabled ? "true" : "false", g_watch_polls, g_watch_new,
                          g_watch_gone, (int)g_watch_ports.size(),
                          json_escape(to_utf8(g_watch_note)).c_str(),
                          g_follow_enabled ? "true" : "false", g_follow_switches,
                          json_escape(to_utf8(g_follow_last)).c_str(),
                          json_escape(to_utf8(g.backend)).c_str(),
                          json_escape(to_utf8(g.note)).c_str(), sb3::theme::index(),
                          sb3::theme::count(),
                          json_escape(to_utf8(sb3::theme::name_at(sb3::theme::index()))).c_str(),
                          sb3::theme::diag_ctl(), sb3::theme::diag_cd(), sb3::theme::diag_items(), sb3::theme::diag_sel(),
                          sb3::theme::diag_menu_conv(), sb3::theme::diag_menu_meas(), sb3::theme::diag_menu_draw(),
                          g_panes, g_split_lr ? "true" : "false", pane_focus_idx,
                          json_escape(to_utf8(poffs)).c_str(),
                          json_escape(to_utf8(prects)).c_str(),
                          g_tray_menu_n, autostart_on() ? "true" : "false", g_log_poll_ms,
                          wslog::open(0) ? "true" : "false", (int)wslog::frames(),
                          (int)wslog::bytes(), (int)wslog::last_error(),
                          g.echo_last_ms,
                          g.echo_samples,
                          g.echo_samples ? g.echo_sum_ms / g.echo_samples : -1,
                          g_dbg_cw, g_dbg_ch, g_dbg_top, g_dbg_sb, g.dpi, g_dbg_tx, g_dbg_ty, g_dbg_tw, g_dbg_th,
                          g_dbg_pw, g_dbg_ph, g_tab_mini ? "true" : "false",
                          g_dbg_compact ? "true" : "false",
                          g_status_show ? "true" : "false",
                          json_escape(to_utf8(pchans)).c_str(),
                          json_escape(to_utf8(pio)).c_str(),
                          g_caret_blink ? "true" : "false",
                          g_chan_ctx_mode,
                          json_escape(to_utf8(g_chan_ctx_name)).c_str(),
                          g_chan_ctx_n,
                          locks_buf);
    }
    EnterCriticalSection(&g_state_cs);
    g_state_json.assign(out);
    LeaveCriticalSection(&g_state_cs);
}

/* 高频路径节流：80ms 内合并；定时器 state_pump 会刷 dirty。 */
void rebuild_state_json() {
    if (g_ctx_pane > 0) { g_state_dirty = 1; return; }   // 分屏上下文里不生成快照，交给 200ms state_pump
    ULONGLONG now = GetTickCount64();
    if (now - g_state_last_ms < 80) {
        g_state_dirty = 1;
        return;
    }
    rebuild_state_json_now();
}

// 200ms 在 UI 线程重建快照；HTTP 线程只读取它，绝不碰控件
void state_pump() {
    // S90：启动/从别的应用切回时，焦点常停在框架窗本身；键盘事件没有落到任何会话框。
    // 四分屏时要落到“当前焦点窗格”，不能只落到底层 term.view（否则输入会按主通道走）。
    // 只修“焦点还在框架”这一种状态，不抢用户已经点进搜索框/文件列表的焦点。
    HWND focus_term = (g_panes > 1 && g_pane_focus && IsWindowVisible(g_pane_focus))
                          ? g_pane_focus
                          : g_term;
    if (focus_term && g.tab == 0 && GetFocus() == g_main)
        SetFocus(focus_term);
    if (g_state_dirty || g_state_json.empty()) rebuild_state_json_now();
}

void update_status() {
    if (!g_status || g_filling) return;
    // 段 0：真实统计（按列表行数与状态列算，不写死）
    int total = (int)SendMessageW(g_list[0], LVM_GETITEMCOUNT, 0, 0);
    int online = 0, offline = 0, disabled = 0;
    for (int i = 0; i < total; ++i) {
        // S58b：状态读 lParam（状态码 1=在线 2=离线 0=禁用），不再读第 2 列
        int sc = chan_status_code(g_list[0], i);
        if (sc == 1) online++;
        else if (sc == 2) offline++;
        else disabled++;
    }
    wchar_t s0[128];
    // S55：只有真连上的才算「在线」；禁用的通道单列，不混进离线数
    if (disabled > 0)
        std::swprintf(s0, 128, L"通道 %d · 在线 %d · 离线 %d · 禁用 %d", total, online, offline,
                      disabled);
    else
        std::swprintf(s0, 128, L"通道 %d · 在线 %d · 离线 %d", total, online, offline);
    // S56：状态栏文字 5s 一拍地重刷，内容没变也刷会让底边一直「眨眼」——
    // 每段先比一次，只有真的变了才 SB_SETTEXTW
    static std::wstring last_seg[4];
    auto put_seg = [&](int seg, const std::wstring& text) {
        if (seg < 0 || seg > 3) return;
        if (last_seg[seg] == text) return;
        last_seg[seg] = text;
        SendMessageW(g_status, SB_SETTEXTW, seg, (LPARAM)text.c_str());
    };
    put_seg(0, std::wstring(s0));

    // 操控便利性：没有选中通道时“重连/断开”没有作用对象，直接置灰；
    // 保持按钮可见（布局不跳），但用户不会对着一个点了只报错的按钮发呆。
    if (g_btn[2]) EnableWindow(g_btn[2], g.ch_sel >= 0 && g.ch_sel < total);
    if (g_btn[3])
        EnableWindow(g_btn[3], g.ch_sel >= 0 && g.ch_sel < total && term_focus_online());

    // 段 1：当前选中通道名（从列表真值读，不再写死「已选中通道」）
    std::wstring cur = L"当前：未选择通道";
    if (g.ch_sel >= 0 && g.ch_sel < total) {
        wchar_t nm[128]{};
        LVITEMW it{};
        it.mask = LVIF_TEXT;
        it.iItem = g.ch_sel;
        it.iSubItem = 0;
        it.pszText = nm;
        it.cchTextMax = 128;
        SendMessageW(g_list[0], LVM_GETITEMTEXTW, g.ch_sel, (LPARAM)&it);
        cur = std::wstring(L"当前：") + nm;
    }
    // S84：状态栏右侧「左栏已展开/收起」在 700 宽曾被固定分段裁成首字；
    // 这里按 DPI/文字实测宽度重新分段，窄屏优先保证最后一段完整。
    std::wstring be = g.backend;
    std::wstring note = g.note;
    {
        RECT rc{};
        GetClientRect(g_status, &rc);
        int W = rc.right;
        bool narrow = W < 900;
        // 700 宽下后端 pid/端口和右侧操作提示抢位；窄屏只保留 READY，把位置让给提示。
        if (narrow) {
            size_t p = be.find(L" · pid=");
            if (p != std::wstring::npos) be = be.substr(0, p);
        }
        HDC dc = GetDC(g_status);
        HFONT old = (HFONT)SelectObject(dc, g_font);
        auto tw = [&](const std::wstring& s) -> int {
            SIZE sz{};
            if (!s.empty() && GetTextExtentPoint32W(dc, s.c_str(), (int)s.size(), &sz))
                return sz.cx;
            return 0;
        };
        int sa = tw(std::wstring(s0)), sb = tw(cur);
        int sc = tw(be), sd = tw(note);
        SelectObject(dc, old);
        ReleaseDC(g_status, dc);
        // 状态栏绘制时每段还有 8px 左 + 6px 右内边距，且短文本段在长 note 抢位时
        // 只剩基础宽；基础宽必须把内边距和一点余量算进去，否则会白白省略最后 1~2 字。
        int gap = MulDiv(24, g.dpi, 96);
        int base0 = sa + gap, base1 = sb + gap, base2 = sc + gap, base3 = sd + gap;
        // S102：note 很长（如长搜索关键字 250+ 字）时，旧算法把 p3 钳到 W-40 后
        // 再连坐把 p1/p2 各压成 40px，导致「通道统计/当前通道/后端状态」全被省略成
        // 一两个字。这里优先保住前三段的文字宽度，只压缩第四段 note；确实不够时
        // 再按比例缩前三段，且保证每段最小可读宽度。
        int min_note = MulDiv(140, g.dpi, 96);
        int fixed_w = base0 + base1 + base2;
        if (W - fixed_w < min_note) {
            int avail = W - min_note;
            if (avail < 0) avail = W;
            if (fixed_w > avail && fixed_w > 0) {
                long long aw = (long long)avail;
                base0 = (int)((long long)base0 * aw / fixed_w);
                base1 = (int)((long long)base1 * aw / fixed_w);
                base2 = (int)((long long)base2 * aw / fixed_w);
                int minseg = MulDiv(56, g.dpi, 96);
                if (base0 < minseg) base0 = minseg;
                if (base1 < minseg) base1 = minseg;
                if (base2 < minseg) base2 = minseg;
            }
        }
        int spare = W - (base0 + base1 + base2 + base3);
        if (spare < 0) spare = 0;
        int extra = spare / 4;
        int p1 = base0 + extra;
        int p2 = p1 + base1 + extra;
        int p3 = p2 + base2 + extra;
        if (p3 > W - 40) p3 = W - 40;
        if (p2 > p3 - 40) p2 = p3 - 40;
        if (p1 > p2 - 40) p1 = p2 - 40;
        if (p1 < 80) p1 = 80;
        static int last_parts[4] = {0, 0, 0, 0};
        int parts[4] = {p1, p2, p3, -1};
        if (parts[0] != last_parts[0] || parts[1] != last_parts[1] ||
            parts[2] != last_parts[2] || parts[3] != last_parts[3]) {
            SendMessageW(g_status, SB_SETPARTS, 4, (LPARAM)parts);
            last_parts[0] = parts[0]; last_parts[1] = parts[1];
            last_parts[2] = parts[2]; last_parts[3] = parts[3];
        }
    }
    put_seg(1, cur);
    put_seg(2, be);
    put_seg(3, note);
    {   // S23：托盘 tooltip 跟随当前通道
        std::wstring tip = L"ssh-bridge v5 · 桌面壳";
        {
            std::wstring fch = term_focus_chan();
            if (!fch.empty()) tip += L" · " + fch;
        }
        if (g_tray_on) tray_tip(g_main, tip);
    }
}

