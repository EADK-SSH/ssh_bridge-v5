// S74 模块：main_dialogs_a.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ======================= S33：宏指令（多行脚本逐行下发，POST /command） =======================
const wchar_t* kMacroDlgClass = L"SbMacroWnd";
const UINT kMsgMacroProg = WM_APP + 0x060D;   // wParam = 已发条数
const UINT kMsgMacroDone = WM_APP + 0x060E;   // LPARAM = MacroJob*

HWND g_macro_dlg = nullptr;
HWND g_macro_edit = nullptr;
HWND g_macro_combo = nullptr;
HWND g_macro_run = nullptr;
HWND g_macro_stop = nullptr;
HWND g_macro_close = nullptr;
HWND g_macro_tip = nullptr;
HWND g_macro_status = nullptr;
unsigned long long g_macro_hwnd = 0;
int g_macro_owner_host = 0;
std::wstring g_macro_owner_chan;
int g_macro_delay_idx = 2;
int g_macro_running = 0;
int g_macro_total = 0;
int g_macro_sent = 0;
int g_macro_ok = 0;
int g_macro_runs = 0;
std::wstring g_macro_note;
volatile LONG g_macro_stop_flag = 0;

const int kMacroDelays[6] = {0, 100, 300, 500, 1000, 2000};

std::wstring macro_script_path() {
    wchar_t up[MAX_PATH] = {0};
    GetEnvironmentVariableW(L"USERPROFILE", up, MAX_PATH - 1);
    std::wstring d = std::wstring(up) + L"\\.ssh-bridge";
    CreateDirectoryW(d.c_str(), nullptr);
    return d + L"\\macro.txt";
}

// 按行切分：跳过空行与 # 开头注释；CRLF/LF 都认
void macro_split(const std::wstring& text, std::vector<std::wstring>* out) {
    out->clear();
    std::wstring cur;
    auto flush = [&]() {
        size_t b = cur.find_first_not_of(L" \t");
        size_t e = cur.find_last_not_of(L" \t");
        std::wstring ln = (b == std::wstring::npos) ? L"" : cur.substr(b, e - b + 1);
        // 行首逗号/分号常被当分隔符误贴，这里不处理；只跳空行和注释
        if (!ln.empty() && ln[0] != L'#' && ln[0] != L'\0') out->push_back(ln);
        cur.clear();
    };
    for (size_t i = 0; i < text.size(); ++i) {
        wchar_t c = text[i];
        if (c == L'\r') continue;
        if (c == L'\n') { flush(); continue; }
        cur.push_back(c);
    }
    flush();
}

std::wstring macro_status_text() {
    if (g_macro_running)
        return L"执行中 " + std::to_wstring(g_macro_sent) + L"/" + std::to_wstring(g_macro_total);
    if (!g_macro_note.empty()) return g_macro_note;
    return L"就绪 · 每行一条命令；空行与 # 开头跳过";
}

void macro_render() {
    if (!g_macro_status) return;
    // 下拉框才是间隔的唯一真值来源（桥接 CB_SETCURSEL 不会发 CBN_SELCHANGE）
    if (g_macro_combo) {
        int sel = (int)SendMessageW(g_macro_combo, CB_GETCURSEL, 0, 0);
        if (sel >= 0 && sel < 6) g_macro_delay_idx = sel;
    }
    std::wstring s = macro_status_text();
    if (g_macro_dlg) {
        wchar_t b[512];
        std::swprintf(b, 512, L"通道 %ls · 间隔 %dms · 成功 %d/%d · 累计执行 %d 次",
                      g_macro_owner_chan.empty() ? L"（未选）" : g_macro_owner_chan.c_str(),
                      kMacroDelays[g_macro_delay_idx], g_macro_ok, g_macro_sent, g_macro_runs);
        SetWindowTextW(g_macro_tip, b);
    }
    SetWindowTextW(g_macro_status, s.c_str());
    if (g_macro_run) EnableWindow(g_macro_run, !g_macro_running);
    if (g_macro_stop) EnableWindow(g_macro_stop, g_macro_running ? TRUE : FALSE);
}

struct MacroJob {
    HWND hwnd = nullptr;
    int idx = 0;
    std::wstring chan;
    std::vector<std::wstring> lines;
    int delay_ms = 0;
    int sent = 0;
    int ok = 0;
};

DWORD WINAPI macro_thread(LPVOID param) {
    MacroJob* j = static_cast<MacroJob*>(param);
    if (!j) return 0;
    for (size_t i = 0; i < j->lines.size(); ++i) {
        if (InterlockedCompareExchange(&g_macro_stop_flag, 1, 1) == 1) break;
        std::string body = "{\"link\":\"" + json_escape(to_utf8(j->chan)) + "\",\"command\":\"" +
                           json_escape(to_utf8(j->lines[i])) + "\",\"raw\":0}";
        int code = http_post_json(kHosts[j->idx], L"/command", body);
        if (code == 202 || code == 200) j->ok++;
        j->sent = (int)i + 1;
        if (j->hwnd) PostMessageW(j->hwnd, kMsgMacroProg, (WPARAM)j->sent, (LPARAM)j->lines.size());
        int left = j->delay_ms;
        while (left > 0) {
            if (InterlockedCompareExchange(&g_macro_stop_flag, 1, 1) == 1) break;
            int step = left > 25 ? 25 : left;
            Sleep(step);
            left -= step;
        }
        if (InterlockedCompareExchange(&g_macro_stop_flag, 1, 1) == 1) break;
    }
    if (j->hwnd) PostMessageW(j->hwnd, kMsgMacroDone, (WPARAM)j->sent, (LPARAM)j);
    else delete j;
    return 0;
}

// 多行 EDIT 只认 CRLF：桥接 set_text / 粘贴进来的是 LF，会被渲染成一整行（S33 实测）
// S34：按钮编辑器的脚本框同样需要（否则多行脚本显示成一行）
LRESULT CALLBACK be_script_sub(HWND h, UINT msg, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (msg == WM_SETTEXT && lp) {
        const wchar_t* src = (const wchar_t*)lp;
        std::wstring s(src), out;
        out.reserve(s.size() + 16);
        for (size_t i = 0; i < s.size(); ++i) {
            wchar_t c = s[i];
            if (c == L'\r') {
                out += L"\r\n";
                if (i + 1 < s.size() && s[i + 1] == L'\n') ++i;
            } else if (c == L'\n') {
                out += L"\r\n";
            } else {
                out.push_back(c);
            }
        }
        return DefSubclassProc(h, msg, wp, (LPARAM)out.c_str());
    }
    return DefSubclassProc(h, msg, wp, lp);
}

LRESULT CALLBACK macro_edit_sub(HWND h, UINT msg, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (msg == WM_SETTEXT && lp) {
        const wchar_t* src = (const wchar_t*)lp;
        std::wstring s(src), out;
        out.reserve(s.size() + 16);
        for (size_t i = 0; i < s.size(); ++i) {
            wchar_t c = s[i];
            if (c == L'\r') {
                out += L"\r\n";
                if (i + 1 < s.size() && s[i + 1] == L'\n') ++i;
            } else if (c == L'\n') {
                out += L"\r\n";
            } else {
                out.push_back(c);
            }
        }
        return DefSubclassProc(h, msg, wp, (LPARAM)out.c_str());
    }
    return DefSubclassProc(h, msg, wp, lp);
}

void macro_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int pad = D(14), bh = D(28);
    int W = rc.right, H = rc.bottom;
    MoveWindow(g_macro_tip, pad, D(10), W - pad * 2, D(20), TRUE);
    MoveWindow(g_macro_edit, pad, D(34), W - pad * 2, H - D(34) - D(96), TRUE);
    int by = H - pad - bh;
    MoveWindow(g_macro_combo, pad, by, D(140), D(220), TRUE);
    int bx = pad + D(150);
    MoveWindow(g_macro_run, bx, by, D(96), bh, TRUE); bx += D(96) + D(8);
    MoveWindow(g_macro_stop, bx, by, D(96), bh, TRUE);
    MoveWindow(g_macro_close, W - pad - D(96), by, D(96), bh, TRUE);
    MoveWindow(g_macro_status, pad, by - D(30), W - pad * 2, D(20), TRUE);
}

void macro_save() {
    if (!g_macro_edit) return;
    int n = GetWindowTextLengthW(g_macro_edit);
    std::wstring s((size_t)n, L'\0');
    if (n > 0) GetWindowTextW(g_macro_edit, &s[0], n + 1);
    HANDLE f = CreateFileW(macro_script_path().c_str(), GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                           FILE_ATTRIBUTE_NORMAL, nullptr);
    if (f != INVALID_HANDLE_VALUE) {
        std::string u = to_utf8(s);
        DWORD wr = 0;
        WriteFile(f, u.data(), (DWORD)u.size(), &wr, nullptr);
        CloseHandle(f);
    }
    std::wstring ini = prefs_path();
    if (!ini.empty()) {
        std::wstring v = std::to_wstring(g_macro_delay_idx);
        WritePrivateProfileStringW(L"macro", L"delay", v.c_str(), ini.c_str());
    }
}

void macro_load() {
    std::wstring ini = prefs_path();
    if (!ini.empty())
        g_macro_delay_idx = GetPrivateProfileIntW(L"macro", L"delay", 2, ini.c_str());
    if (g_macro_delay_idx < 0 || g_macro_delay_idx > 5) g_macro_delay_idx = 2;
    std::wstring p = macro_script_path();
    HANDLE f = CreateFileW(p.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING,
                           FILE_ATTRIBUTE_NORMAL, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    DWORD sz = GetFileSize(f, nullptr);
    if (sz > 0 && sz < 65536) {
        std::string u((size_t)sz, '\0');
        DWORD rd = 0;
        if (ReadFile(f, &u[0], sz, &rd, nullptr) && rd > 0) {
            u.resize(rd);
            std::wstring w = from_utf8(u);
            SetWindowTextW(g_macro_edit, w.c_str());
        }
    }
    CloseHandle(f);
}

void macro_start(HWND h) {
    if (g_macro_running) { g_macro_note = L"宏指令正在执行，先「停止」"; macro_render(); return; }
    if (g_macro_combo) {   // 以界面上的下拉选择为准
        int sel = (int)SendMessageW(g_macro_combo, CB_GETCURSEL, 0, 0);
        if (sel >= 0 && sel < 6) g_macro_delay_idx = sel;
    }
    int n = g_macro_edit ? GetWindowTextLengthW(g_macro_edit) : 0;
    std::wstring text((size_t)(n > 0 ? n : 0), L'\0');
    if (n > 0) GetWindowTextW(g_macro_edit, &text[0], n + 1);
    std::vector<std::wstring> lines;
    macro_split(text, &lines);
    if (lines.empty()) {
        g_macro_note = L"宏指令：没有可执行的行（空行与 # 开头会跳过）";
        macro_render();
        return;
    }
    if (g_macro_owner_chan.empty() && term_focus_chan().empty()) {
        g_macro_note = L"宏指令：先在通道列表里选一个通道";
        macro_render();
        return;
    }
    if (g.host_probe != 2) { g_macro_note = L"宏指令：主机来源不可达"; macro_render(); return; }
    g_macro_owner_host = g.host_sel;
    {
        std::wstring ch = term_focus_chan();
        if (!ch.empty()) g_macro_owner_chan = ch;
    }
    macro_save();
    g_macro_total = (int)lines.size();
    g_macro_sent = 0;
    g_macro_ok = 0;
    g_macro_running = 1;
    g_macro_runs++;
    InterlockedExchange(&g_macro_stop_flag, 0);
    MacroJob* j = new MacroJob();
    j->hwnd = GetParent(h);
    j->idx = g_macro_owner_host;
    j->chan = g_macro_owner_chan;
    j->lines = lines;
    j->delay_ms = kMacroDelays[g_macro_delay_idx];
    g_macro_note = L"宏指令已开始：" + std::to_wstring(g_macro_total) + L" 行 → " + g_macro_owner_chan;
    g.note = g_macro_note;
    update_status();
    rebuild_state_json();
    macro_render();
    ui_bridge_log("macro start lines=%d delay=%d chan=%s", g_macro_total, j->delay_ms,
                  to_utf8(g_macro_owner_chan).c_str());
    HANDLE th = CreateThread(nullptr, 0, macro_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        g_macro_running = 0;
        g_macro_note = L"宏指令：线程创建失败";
        delete j;
        macro_render();
    }
}

LRESULT CALLBACK macro_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题（底色 + 子控件文字色）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            HFONT fm = make_font(dpi, 10, false);
            g_macro_tip = CreateWindowW(L"STATIC", L"", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h,
                                        (HMENU)IDC_MACRO_TIP, GetModuleHandleW(nullptr), nullptr);
            g_macro_edit = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                           WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL |
                                               ES_MULTILINE | ES_AUTOVSCROLL | ES_WANTRETURN,
                                           0, 0, 0, 0, h, (HMENU)IDC_MACRO_EDIT,
                                           GetModuleHandleW(nullptr), nullptr);
            g_macro_combo = CreateWindowW(L"COMBOBOX", L"",
                                          WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST |
                                              WS_VSCROLL,
                                          0, 0, 0, 0, h, (HMENU)IDC_MACRO_DELAY,
                                          GetModuleHandleW(nullptr), nullptr);
            for (int i = 0; i < 6; ++i) {
                wchar_t b[32];
                std::swprintf(b, 32, L"%d ms", kMacroDelays[i]);
                SendMessageW(g_macro_combo, CB_ADDSTRING, 0, (LPARAM)b);
            }
            SendMessageW(g_macro_combo, CB_SETCURSEL, g_macro_delay_idx, 0);
            g_macro_run = CreateWindowW(L"BUTTON", L"执行", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0,
                                        0, 0, h, (HMENU)IDC_MACRO_RUN, GetModuleHandleW(nullptr),
                                        nullptr);
            g_macro_stop = CreateWindowW(L"BUTTON", L"停止", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0,
                                         0, 0, 0, h, (HMENU)IDC_MACRO_STOP,
                                         GetModuleHandleW(nullptr), nullptr);
            g_macro_close = CreateWindowW(L"BUTTON", L"关闭", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0,
                                          0, 0, 0, h, (HMENU)IDCANCEL, GetModuleHandleW(nullptr),
                                          nullptr);
            g_macro_status = CreateWindowW(L"STATIC", L"", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h,
                                           (HMENU)IDC_MACRO_STATUS, GetModuleHandleW(nullptr),
                                           nullptr);
            for (HWND c : {g_macro_tip, g_macro_edit, g_macro_combo, g_macro_run, g_macro_stop,
                           g_macro_close, g_macro_status})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)(c == g_macro_edit ? fm : f), TRUE);
            g_macro_hwnd = (unsigned long long)(uintptr_t)h;
            SetWindowSubclass(g_macro_edit, macro_edit_sub, 4, 0);
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.macro");
            ui_bridge_set_id(g_macro_edit, "macro.edit");
            ui_bridge_set_id(g_macro_combo, "macro.delay");
            ui_bridge_set_id(g_macro_run, "btn.macro.run");
            ui_bridge_set_id(g_macro_stop, "btn.macro.stop");
            ui_bridge_set_id(g_macro_close, "btn.macro.close");
            ui_bridge_set_id(g_macro_status, "macro.status");
            ui_bridge_set_id(g_macro_tip, "macro.tip");
            macro_layout(h);
            macro_load();
            macro_render();
            return 0;
        }
        case WM_SIZE:
            macro_layout(h);
            return 0;
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_MACRO_RUN) { macro_start(h); return 0; }
            if (id == IDC_MACRO_STOP) {
                InterlockedExchange(&g_macro_stop_flag, 1);
                g_macro_note = L"宏指令：已请求停止（当前行之后不再下发）";
                macro_render();
                return 0;
            }
            if (id == IDC_MACRO_DELAY && HIWORD(wp) == CBN_SELCHANGE) {
                int sel = (int)SendMessageW(g_macro_combo, CB_GETCURSEL, 0, 0);
                if (sel >= 0 && sel < 6) g_macro_delay_idx = sel;
                macro_render();
                return 0;
            }
            if (id == IDCANCEL || id == IDC_MACRO_CLOSE) { DestroyWindow(h); return 0; }
            return 0;
        }
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            macro_save();
            g_macro_dlg = nullptr;
            g_macro_edit = g_macro_combo = nullptr;
            g_macro_run = g_macro_stop = g_macro_close = nullptr;
            g_macro_tip = g_macro_status = nullptr;
            g_macro_hwnd = 0;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void open_macro_dialog(HWND owner) {
    if (g_macro_dlg) {
        sb3::theme::attach(g_macro_dlg);   // S43：对话框控件挂主题自绘
    ShowWindow(g_macro_dlg, SW_SHOW);
        SetForegroundWindow(g_macro_dlg);
        macro_render();
        return;
    }
    g_macro_owner_chan = term_focus_chan();
    g_macro_owner_host = g.host_sel;
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(760, dpi, 96), hgt = MulDiv(520, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hgt, &x, &y, 8);
    g_macro_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kMacroDlgClass,
                                  L"宏指令 · 逐行下发（POST /command）",
                                  WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hgt,
                                  GetParent(owner) ? GetParent(owner) : owner, nullptr,
                                  GetModuleHandleW(nullptr), nullptr);
    if (!g_macro_dlg) return;
    sb3::theme::attach(g_macro_dlg);   // S43：对话框控件挂主题自绘
    ShowWindow(g_macro_dlg, SW_SHOW);
    UpdateWindow(g_macro_dlg);
    macro_layout(g_macro_dlg);
    macro_render();
    SetForegroundWindow(g_macro_dlg);
}


// ======================= S35：发文件到设备（多协议 + 进度；S89 ZMODEM 入口与网页对齐） =======================
// 后端契约（src/ 零改动）：
//   POST /send_file {link, filename, protocol, base64, timeout_ms}
//        → 阻塞到传输结束：200 {"ok":true,"protocol":…} / 504 "file transfer failed or timed out"
//   GET  /send_file/progress → {state:0/1/2/3, channel, protocol, filename, sent, total, pct, error}
//   POST /write {link, base64} → raw 直写（网页 sendFile 的 raw 分支）
// 设计：POST 走工作线程（后端同步阻塞），另一条线程 350 ms 轮询 progress 把百分比回投 UI；
//       「停止」= 停止等待（后端作业本身不可撤回，界面如实说明，不假装取消成功）。
const wchar_t* kSfDlgClass = L"SbSendFileWnd";
const UINT kMsgSfChans = WM_APP + 0x0703;   // LPARAM = SfChanList*
const UINT kMsgSfProg = WM_APP + 0x0705;    // wParam = pct，LPARAM = state
const UINT kMsgSfDone = WM_APP + 0x0706;    // wParam = HTTP code

HWND g_sf_dlg = nullptr;
HWND g_sf_chan_lbl = nullptr;
HWND g_sf_proto_lbl = nullptr;
HWND g_sf_timeout_lbl = nullptr;
HWND g_sf_file_lbl = nullptr;
HWND g_sf_chan_cb = nullptr;
HWND g_sf_proto_cb = nullptr;
HWND g_sf_file_ed = nullptr;
HWND g_sf_browse = nullptr;
HWND g_sf_timeout_ed = nullptr;
HWND g_sf_bar = nullptr;
HWND g_sf_status = nullptr;
HWND g_sf_pct_w = nullptr;
HWND g_sf_send = nullptr;
HWND g_sf_stop = nullptr;
HWND g_sf_close = nullptr;
HWND g_sf_tip = nullptr;
HWND g_sf_log = nullptr;
unsigned long long g_sf_hwnd = 0;
std::vector<std::wstring> g_sf_chans;
std::vector<std::wstring> g_sf_chan_kinds;   // "serial" | "ssh"（L-42）
int g_sf_chan_idx = -1;
int g_sf_state = 0;      // 0 空闲 / 1 发送中 / 2 完成 / 3 失败
int g_sf_pct = 0;
int g_sf_max_pct = 0;
long long g_sf_sent = 0;
long long g_sf_total = 0;
int g_sf_runs = 0;
int g_sf_ok = 0;
int g_sf_fail = 0;
std::wstring g_sf_chan;
std::wstring g_sf_proto = L"xmodem";
std::wstring g_sf_file;
std::wstring g_sf_msg;
std::wstring g_sf_log_text;
volatile LONG g_sf_cancel = 0;
long long g_sf_prog_sent = 0;
long long g_sf_prog_total = 0;

// S89：网页右键已经有 ZMODEM，桌面这里补回同一入口；后端已接 Windows lrzsz sz
//       （TCP 桥接串口），失败时提示检查板端 rz 与本机 sz，而不是误报“后端 stub”。
const wchar_t* kSfProtos[6] = {L"xmodem", L"ymodem", L"kermit", L"srec", L"zmodem", L"raw 直写"};

// 标准 base64（不带换行）
std::string sf_b64(const unsigned char* d, size_t n) {
    static const char T[] =
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    std::string o;
    o.reserve(((n + 2) / 3) * 4 + 4);
    size_t i = 0;
    for (; i + 2 < n; i += 3) {
        unsigned v = ((unsigned)d[i] << 16) | ((unsigned)d[i + 1] << 8) | (unsigned)d[i + 2];
        o.push_back(T[(v >> 18) & 63]);
        o.push_back(T[(v >> 12) & 63]);
        o.push_back(T[(v >> 6) & 63]);
        o.push_back(T[v & 63]);
    }
    if (i < n) {
        unsigned v = ((unsigned)d[i] << 16);
        int rem = (int)(n - i);
        if (rem == 2) v |= ((unsigned)d[i + 1] << 8);
        o.push_back(T[(v >> 18) & 63]);
        o.push_back(T[(v >> 12) & 63]);
        o.push_back(rem == 2 ? T[(v >> 6) & 63] : '=');
        o.push_back('=');
    }
    return o;
}

// 读整个文件（上限 96 MB，超过如实报错，不截断发送）
bool sf_read_file(const std::wstring& path, std::vector<unsigned char>* out, std::wstring* err) {
    HANDLE f = CreateFileW(path.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING,
                           FILE_ATTRIBUTE_NORMAL, nullptr);
    if (f == INVALID_HANDLE_VALUE) {
        if (err) *err = L"打不开文件（路径或权限）";
        return false;
    }
    LARGE_INTEGER sz{};
    if (!GetFileSizeEx(f, &sz) || sz.QuadPart <= 0 || sz.QuadPart > (long long)(96LL << 20)) {
        CloseHandle(f);
        if (err) *err = L"文件为空或超过 96 MB";
        return false;
    }
    out->resize((size_t)sz.QuadPart);
    size_t off = 0;
    bool ok = true;
    while (off < out->size()) {
        DWORD chunk = (DWORD)((out->size() - off) > (1u << 20) ? (1u << 20) : (out->size() - off));
        DWORD rd = 0;
        if (!ReadFile(f, out->data() + off, chunk, &rd, nullptr) || rd == 0) { ok = false; break; }
        off += rd;
    }
    CloseHandle(f);
    if (!ok) {
        out->clear();
        if (err) *err = L"读取文件失败";
        return false;
    }
    return true;
}

// 工作线程用：可等长响应（/send_file 会阻塞到传输结束）
int http_post_json_wait(const HostTarget& t, const wchar_t* path, const std::string& body,
                        std::string* resp, int recv_ms) {
    HINTERNET ses = WinHttpOpen(L"ssh-bridge-v5-sendfile/1.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!ses) return 0;
    if (recv_ms < 5000) recv_ms = 5000;
    WinHttpSetTimeouts(ses, 3000, 3000, 5000, recv_ms);
    int code = 0;
    HINTERNET con = WinHttpConnect(ses, t.addr, (INTERNET_PORT)t.port, 0);
    if (con) {
        HINTERNET req = WinHttpOpenRequest(con, L"POST", path, nullptr, WINHTTP_NO_REFERER,
                                           WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
        if (req) {
            const wchar_t* hdrs = L"Content-Type: application/json\r\n";
            if (WinHttpSendRequest(req, hdrs, (DWORD)-1L, (LPVOID)body.data(), (DWORD)body.size(),
                                   (DWORD)body.size(), 0) &&
                WinHttpReceiveResponse(req, nullptr)) {
                DWORD clen = sizeof(code);
                WinHttpQueryHeaders(req, WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                                    WINHTTP_HEADER_NAME_BY_INDEX, &code, &clen, nullptr);
                if (resp) {
                    char buf[1024];
                    DWORD n = 0;
                    resp->clear();
                    if (WinHttpReadData(req, buf, sizeof(buf) - 1, &n) && n > 0) {
                        buf[n] = '\0';
                        *resp = buf;
                    }
                }
            }
            WinHttpCloseHandle(req);
        }
        WinHttpCloseHandle(con);
    }
    WinHttpCloseHandle(ses);
    return code;
}

// 传输结果只走全局（消息里不带指针，避免窗口已销毁时的悬垂访问）
int g_sf_res_code = 0;
std::wstring g_sf_res_msg;

// S77：右键菜单打开时带目标通道/协议；对话框已开着就就地切换预选。
std::wstring g_sf_want_chan;
std::wstring g_sf_want_proto;

void sf_render();

void sf_apply_want() {
    if (!g_sf_dlg) return;
    if (!g_sf_want_proto.empty() && g_sf_proto_cb) {
        for (int i = 0; i < (int)(sizeof(kSfProtos) / sizeof(kSfProtos[0])); ++i) {
            if (g_sf_want_proto == kSfProtos[i]) {
                SendMessageW(g_sf_proto_cb, CB_SETCURSEL, (WPARAM)i, 0);
                g_sf_proto = kSfProtos[i];
                break;
            }
        }
    }
    if (!g_sf_want_chan.empty() && g_sf_chan_cb) {
        for (size_t i = 0; i < g_sf_chans.size(); ++i) {
            if (g_sf_chans[i] == g_sf_want_chan) {
                SendMessageW(g_sf_chan_cb, CB_SETCURSEL, (WPARAM)i, 0);
                g_sf_chan = g_sf_chans[i];
                g_sf_chan_idx = (int)i;
                break;
            }
        }
    }
    sf_render();
}

struct SfJob {
    HWND hwnd = nullptr;
    int host = 0;
    std::wstring chan;
    std::wstring proto;
    std::wstring file;
    std::string b64;
    long long bytes = 0;
    int timeout_ms = 300000;
    int raw = 0;
    volatile LONG done = 0;
    LONG refs = 2;   // 发送线程 + 轮询线程各一份
};

void sf_job_release(SfJob* j) {
    if (j && InterlockedDecrement(&j->refs) == 0) delete j;
}

// 轮询 /send_file/progress（raw 没有后端进度，直接跳过，避免残留上一笔 x/y/z 的 101）
DWORD WINAPI sf_poll_thread(LPVOID param) {
    SfJob* j = static_cast<SfJob*>(param);
    if (!j) return 0;
    while (InterlockedCompareExchange(&j->done, 1, 1) == 0) {
        if (InterlockedCompareExchange(&g_sf_cancel, 1, 1) == 1) break;
        if (j->raw) {
            Sleep(200);
            continue;
        }
        std::string js;
        int ms = 0;
        if (http_get_path(kHosts[j->host], L"/send_file/progress", &js, &ms) && !js.empty()) {
            cJSON* r = cJSON_Parse(js.c_str());
            if (r) {
                cJSON* st = cJSON_GetObjectItemCaseSensitive(r, "state");
                cJSON* pc = cJSON_GetObjectItemCaseSensitive(r, "pct");
                cJSON* se = cJSON_GetObjectItemCaseSensitive(r, "sent");
                cJSON* to = cJSON_GetObjectItemCaseSensitive(r, "total");
                int state = cJSON_IsNumber(st) ? st->valueint : 0;
                int pct = cJSON_IsNumber(pc) ? (int)(pc->valuedouble + 0.5) : 0;
                long long sent = cJSON_IsNumber(se) ? (long long)se->valuedouble : 0;
                long long total = cJSON_IsNumber(to) ? (long long)to->valuedouble : 0;
                g_sf_prog_sent = sent;
                g_sf_prog_total = total;
                if (j->hwnd && IsWindow(j->hwnd))
                    PostMessageW(j->hwnd, kMsgSfProg, (WPARAM)pct, (LPARAM)state);
                cJSON_Delete(r);
            }
        }
        Sleep(350);
    }
    sf_job_release(j);
    return 0;
}

DWORD WINAPI sf_thread(LPVOID param) {
    SfJob* j = static_cast<SfJob*>(param);
    if (!j) return 0;
    std::string body;
    std::wstring msg;
    int code = 0;
    if (j->raw) {
        body = "{\"link\":\"" + json_escape(to_utf8(j->chan)) + "\",\"base64\":\"" + j->b64 + "\"}";
        code = http_post_json_wait(kHosts[j->host], L"/write", body, nullptr, j->timeout_ms);
        if (code == 200 || code == 202)
            msg = L"直写完成：" + std::to_wstring(j->bytes) + L" 字节已写入 " + j->chan;
        else
            msg = L"直写失败：HTTP " + std::to_wstring(code);
    } else {
        std::wstring base = j->file;
        size_t sp = base.find_last_of(L"\\/");
        if (sp != std::wstring::npos) base = base.substr(sp + 1);
        body = "{\"link\":\"" + json_escape(to_utf8(j->chan)) + "\",\"filename\":\"" +
               json_escape(to_utf8(base)) + "\",\"protocol\":\"" +
               json_escape(to_utf8(j->proto)) + "\",\"base64\":\"" + j->b64 +
               "\",\"timeout_ms\":" + std::to_string(j->timeout_ms) + "}";
        code = http_post_json_wait(kHosts[j->host], L"/send_file", body, nullptr,
                                   j->timeout_ms + 20000);
        if (code == 200)
            msg = L"传输完成：" + j->proto + L" · " + std::to_wstring(j->bytes) + L" 字节";
        else if (j->proto == L"zmodem")
            msg = L"ZMODEM 传输失败：确认板端已运行 rz -y，本机 sz 可用，且串口未被占用";
        else if (code == 504)
            msg = L"传输失败/超时：对端没接 " + j->proto + L"（确认已 loadx/loady/loadb/loads 或 rz）";
        else
            msg = L"传输失败：HTTP " + std::to_wstring(code);
    }
    g_sf_res_code = code;
    g_sf_res_msg = msg;
    InterlockedExchange(&j->done, 1);
    if (j->hwnd && IsWindow(j->hwnd)) PostMessageW(j->hwnd, kMsgSfDone, (WPARAM)code, 0);
    sf_job_release(j);
    return 0;
}

struct SfChanJob {
    HWND hwnd = nullptr;
    int host = 0;
};

struct SfChanList {
    std::vector<std::wstring> names;
    std::vector<std::wstring> kinds;
};

DWORD WINAPI sf_chans_thread(LPVOID param) {
    SfChanJob* j = static_cast<SfChanJob*>(param);
    SfChanList* out = new SfChanList();
    if (j) {
        std::string js;
        int ms = 0;
        if (http_get_path(kHosts[j->host], L"/boards", &js, &ms) && !js.empty()) {
            cJSON* root = cJSON_Parse(js.c_str());
            if (root) {
                cJSON* boards = cJSON_GetObjectItemCaseSensitive(root, "boards");
                if (cJSON_IsArray(boards)) {
                    cJSON* it = nullptr;
                    cJSON_ArrayForEach(it, boards) {
                        cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
                        if (cJSON_IsString(nm) && nm->valuestring && nm->valuestring[0]) {
                            out->names.push_back(from_utf8(nm->valuestring));
                            out->kinds.push_back(L"serial");
                        }
                    }
                }
                cJSON* links = cJSON_GetObjectItemCaseSensitive(root, "links");
                if (cJSON_IsArray(links)) {
                    cJSON* it = nullptr;
                    cJSON_ArrayForEach(it, links) {
                        cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
                        if (cJSON_IsString(nm) && nm->valuestring && nm->valuestring[0]) {
                            out->names.push_back(from_utf8(nm->valuestring));
                            out->kinds.push_back(L"ssh");
                        }
                    }
                }
                cJSON_Delete(root);
            }
        }
        if (j->hwnd && IsWindow(j->hwnd))
            PostMessageW(j->hwnd, kMsgSfChans, 0, (LPARAM)out);
        else
            delete out;
        delete j;
    }
    return 0;
}

void sf_log(const std::wstring& line) {
    if (!g_sf_log_text.empty()) g_sf_log_text += L"\r\n";
    g_sf_log_text += line;
    if (g_sf_log_text.size() > 8000) g_sf_log_text.erase(0, g_sf_log_text.size() - 8000);
    if (g_sf_log) {
        SetWindowTextW(g_sf_log, g_sf_log_text.c_str());
        SendMessageW(g_sf_log, EM_LINESCROLL, 0, 9999);
    }
}

std::wstring sf_status_text() {
    if (g_sf_state == 1) {
        std::wstring s = L"发送中 " + std::to_wstring(g_sf_pct) + L"%";
        if (g_sf_total > 0)
            s += L"（" + std::to_wstring(g_sf_sent) + L"/" + std::to_wstring(g_sf_total) + L" 字节）";
        return s + L" · " + g_sf_proto + L" → " + g_sf_chan;
    }
    if (!g_sf_msg.empty()) return g_sf_msg;
    return L"就绪 · 选择文件与协议后点「开始发送」";
}

void sf_render() {
    if (g_sf_bar) SendMessageW(g_sf_bar, PBM_SETPOS, (WPARAM)g_sf_pct, 0);
    if (g_sf_pct_w) {
        wchar_t pb[16];
        std::swprintf(pb, 16, L"%d%%", g_sf_pct);
        SetWindowTextW(g_sf_pct_w, pb);
    }
    if (g_sf_status) SetWindowTextW(g_sf_status, sf_status_text().c_str());
    if (g_sf_send) EnableWindow(g_sf_send, g_sf_state == 1 ? FALSE : TRUE);
    if (g_sf_stop) EnableWindow(g_sf_stop, g_sf_state == 1 ? TRUE : FALSE);
    if (g_sf_tip) {
        wchar_t b[512];
        std::swprintf(b, 512, L"传输 %d 次 · 成功 %d · 失败 %d · 单文件上限 96 MB（base64 走 HTTP 体）",
                      g_sf_runs, g_sf_ok, g_sf_fail);
        SetWindowTextW(g_sf_tip, b);
    }
}

void sf_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int W = rc.right, H = rc.bottom;
    int pad = D(12), lh = D(24), row = D(30);
    int lw = D(56);
    int y = pad;

    // 行 1：通道 / 协议 / 超时
    int combo_w = D(150);
    int x = pad;
    if (g_sf_chan_lbl) MoveWindow(g_sf_chan_lbl, x, y + D(4), lw, lh, TRUE);
    x += lw + D(4);
    if (g_sf_chan_cb) MoveWindow(g_sf_chan_cb, x, y, combo_w, row, TRUE);
    x += combo_w + pad;
    if (g_sf_proto_lbl) MoveWindow(g_sf_proto_lbl, x, y + D(4), lw, lh, TRUE);
    x += lw + D(4);
    if (g_sf_proto_cb) MoveWindow(g_sf_proto_cb, x, y, D(120), row, TRUE);
    x += D(120) + pad;
    if (g_sf_timeout_lbl) MoveWindow(g_sf_timeout_lbl, x, y + D(4), D(64), lh, TRUE);
    x += D(64) + D(4);
    if (g_sf_timeout_ed) MoveWindow(g_sf_timeout_ed, x, y, D(72), row, TRUE);
    y += row + D(6);

    // 行 2：文件 + 选择
    x = pad;
    if (g_sf_file_lbl) MoveWindow(g_sf_file_lbl, x, y + D(4), lw, lh, TRUE);
    x += lw + D(4);
    int browse_w = D(88);
    int file_w = W - pad - browse_w - D(6) - x;
    if (file_w < D(200)) file_w = D(200);
    if (g_sf_file_ed) MoveWindow(g_sf_file_ed, x, y, file_w, row, TRUE);
    if (g_sf_browse) MoveWindow(g_sf_browse, x + file_w + D(6), y, browse_w, row, TRUE);
    y += row + D(8);

    // 进度条 + 状态
    int btn_h = D(30);
    int bottom = H - pad - btn_h - D(6);
    if (g_sf_bar) MoveWindow(g_sf_bar, pad, y, W - pad * 2 - D(60), D(18), TRUE);
    if (g_sf_pct_w) MoveWindow(g_sf_pct_w, W - pad - D(52), y - D(2), D(52), lh, TRUE);
    y += D(22);
    if (g_sf_status) MoveWindow(g_sf_status, pad, y, W - pad * 2, lh, TRUE);
    y += lh + D(6);

    // 记录框
    int log_h = bottom - y - D(28);
    if (log_h < D(80)) log_h = D(80);
    if (g_sf_log) MoveWindow(g_sf_log, pad, y, W - pad * 2, log_h, TRUE);
    y += log_h + D(4);
    if (g_sf_tip) MoveWindow(g_sf_tip, pad, y, W - pad * 2, D(20), TRUE);

    // 按钮条
    int send_w = D(96), stop_w = D(80), close_w = D(80);
    int bx = W - pad - close_w;
    if (g_sf_close) MoveWindow(g_sf_close, bx, bottom, close_w, btn_h, TRUE);
    bx -= stop_w + D(8);
    if (g_sf_stop) MoveWindow(g_sf_stop, bx, bottom, stop_w, btn_h, TRUE);
    bx -= send_w + D(8);
    if (g_sf_send) MoveWindow(g_sf_send, bx, bottom, send_w, btn_h, TRUE);
}

void sf_start(HWND h);

void sf_browse(HWND h) {
    OPENFILENAMEW ofn{};
    static wchar_t buf[4096];
    buf[0] = 0;
    if (g_sf_file_ed) GetWindowTextW(g_sf_file_ed, buf, 4095);
    ofn.lStructSize = sizeof(ofn);
    ofn.hwndOwner = h;
    ofn.lpstrFilter = L"全部文件\0*.*\0固件/镜像\0*.bin;*.img;*.dtb;*.ko;*.tar;*.gz\0";
    ofn.lpstrFile = buf;
    ofn.nMaxFile = 4096;
    ofn.lpstrTitle = L"选择要发到设备的文件";
    ofn.Flags = OFN_EXPLORER | OFN_PATHMUSTEXIST | OFN_FILEMUSTEXIST | OFN_HIDEREADONLY |
                OFN_NOCHANGEDIR;
    if (!GetOpenFileNameW(&ofn)) return;
    if (g_sf_file_ed) SetWindowTextW(g_sf_file_ed, buf);
}

void sf_start(HWND h) {
    if (g_sf_state == 1) return;
    wchar_t path[4096] = {0};
    if (g_sf_file_ed) GetWindowTextW(g_sf_file_ed, path, 4095);
    if (!path[0]) {
        g_sf_msg = L"请先选择文件（点「选择…」或把路径填进输入框）";
        sf_render();
        return;
    }
    int psel = g_sf_proto_cb ? (int)SendMessageW(g_sf_proto_cb, CB_GETCURSEL, 0, 0) : 0;
    if (psel < 0 || psel >= (int)(sizeof(kSfProtos) / sizeof(kSfProtos[0]))) psel = 0;
    g_sf_proto = kSfProtos[psel];
    int csel = g_sf_chan_cb ? (int)SendMessageW(g_sf_chan_cb, CB_GETCURSEL, 0, 0) : -1;
    if (csel < 0 || csel >= (int)g_sf_chans.size()) {
        g_sf_msg = L"没有可选通道：先在「通道」页建一个串口/SSH 通道";
        sf_render();
        return;
    }
    g_sf_chan = g_sf_chans[(size_t)csel];
    g_sf_chan_idx = csel;
    // L-42：SSH 通道只允许 raw 直写；x/y/kermit/srec/zmodem 依赖串口 rz 横幅
    if (csel < (int)g_sf_chan_kinds.size() && g_sf_chan_kinds[(size_t)csel] == L"ssh" &&
        g_sf_proto != L"raw 直写") {
        g_sf_msg = L"SSH 通道仅支持「raw 直写」；xmodem/ymodem/kermit/srec/zmodem 仅串口可用";
        sf_render();
        return;
    }
    // S102-BUG-10：/write 对离线 SSH 通道仍会把字节压进 cmdq 并返回 202；
    // 界面不能把「仅排队、未送达」显示成「已写入」。已知离线时直接拦截。
    if (g_sf_proto == L"raw 直写" && chan_status_known(g_sf_chan) && !chan_online_of(g_sf_chan)) {
        g_sf_msg = L"发送失败：通道「" + g_sf_chan + L"」当前离线，未发送";
        sf_log(L"未发送：" + g_sf_chan + L" 当前离线（设备未连接），raw 直写已拦截");
        sf_render();
        return;
    }
    g_sf_file = path;
    g_sf_pct = 0;
    g_sf_sent = 0;
    g_sf_total = 0;
    g_sf_max_pct = 0;
    g_sf_prog_sent = 0;
    g_sf_prog_total = 0;
    g_sf_msg.clear();
    g_sf_runs++;
    InterlockedExchange(&g_sf_cancel, 0);

    std::vector<unsigned char> bytes;
    std::wstring err;
    if (!sf_read_file(g_sf_file, &bytes, &err)) {
        g_sf_state = 3;
        g_sf_fail++;
        g_sf_msg = L"发送失败：" + err;
        sf_log(L"失败：" + g_sf_file + L" —— " + err);
        sf_render();
        return;
    }
    g_sf_total = (long long)bytes.size();

    SfJob* j = new SfJob();
    // S100：进度/完成消息发给主窗口（而不是当前对话框句柄）。对话框关闭重开时主窗口仍在，
    // 传输结束时仍能正确收尾，不会把 g_sf_state 永久卡在 1（发送按钮永久禁用）。
    j->hwnd = g_main ? g_main : h;
    j->host = g.host_sel;
    j->chan = g_sf_chan;
    j->proto = g_sf_proto;
    j->file = g_sf_file;
    j->bytes = g_sf_total;
    j->raw = (g_sf_proto == L"raw 直写") ? 1 : 0;
    int sec = 300;
    if (g_sf_timeout_ed) {
        wchar_t tb[32] = {0};
        GetWindowTextW(g_sf_timeout_ed, tb, 31);
        sec = _wtoi(tb);
        if (sec <= 0) sec = 300;
    }
    j->timeout_ms = sec * 1000;
    if (j->timeout_ms < 5000) j->timeout_ms = 5000;
    if (j->timeout_ms > 1800000) j->timeout_ms = 1800000;
    j->b64 = sf_b64(bytes.data(), bytes.size());

    g_sf_state = 1;
    sf_log(L"开始 → " + g_sf_chan + L" · " + g_sf_proto + L" · " + g_sf_file + L"（" +
           std::to_wstring(g_sf_total) + L" 字节，超时 " + std::to_wstring(j->timeout_ms / 1000) + L" s）");
    sf_render();

    HANDLE th1 = CreateThread(nullptr, 0, sf_poll_thread, j, 0, nullptr);
    HANDLE th2 = CreateThread(nullptr, 0, sf_thread, j, 0, nullptr);
    if (th1) CloseHandle(th1);
    if (th2) CloseHandle(th2);
    if (!th1 || !th2) {
        // 起线程失败：把两份引用都还回去，避免泄漏
        if (th1) sf_job_release(j);
        if (th2) sf_job_release(j);
        if (!th1 && !th2) sf_job_release(j);
        g_sf_state = 3;
        g_sf_fail++;
        g_sf_msg = L"起线程失败，未发送";
        sf_render();
    }
}

void open_send_file(HWND owner, const std::wstring& want_chan, const std::wstring& want_proto);

LRESULT CALLBACK sf_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题（底色 + 子控件文字色）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case kMsgSfChans:
        case kMsgSfProg:
        case kMsgSfDone:
            if (g_main) PostMessageW(g_main, msg, wp, lp);
            return 0;
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            auto mk = [&](LPCWSTR cls, LPCWSTR txt, DWORD style, int id, DWORD ex = 0) {
                return CreateWindowExW(ex, cls, txt, WS_CHILD | WS_VISIBLE | style, 0, 0, 0, 0, h,
                                       (HMENU)(INT_PTR)id, GetModuleHandleW(nullptr), nullptr);
            };
            g_sf_chan_lbl = mk(L"STATIC", L"通道", 0, IDC_SF_CHAN + 100);
            g_sf_proto_lbl = mk(L"STATIC", L"协议", 0, IDC_SF_PROTO + 100);
            g_sf_timeout_lbl = mk(L"STATIC", L"超时(秒)", 0, IDC_SF_TIMEOUT + 100);
            g_sf_file_lbl = mk(L"STATIC", L"文件", 0, IDC_SF_FILE + 100);
            g_sf_chan_cb = mk(L"COMBOBOX", L"",
                              WS_TABSTOP | CBS_DROPDOWNLIST | WS_VSCROLL, IDC_SF_CHAN);
            g_sf_proto_cb = mk(L"COMBOBOX", L"",
                               WS_TABSTOP | CBS_DROPDOWNLIST | WS_VSCROLL, IDC_SF_PROTO);
            g_sf_file_ed = mk(L"EDIT", L"", WS_TABSTOP | ES_AUTOHSCROLL, IDC_SF_FILE,
                              WS_EX_CLIENTEDGE);
            g_sf_browse = mk(L"BUTTON", L"选择…", WS_TABSTOP, IDC_SF_BROWSE);
            g_sf_timeout_ed = mk(L"EDIT", L"300", WS_TABSTOP | ES_NUMBER | ES_AUTOHSCROLL,
                                 IDC_SF_TIMEOUT, WS_EX_CLIENTEDGE);
            g_sf_bar = mk(PROGRESS_CLASSW, L"", PBS_SMOOTH, IDC_SF_BAR);
            g_sf_pct_w = mk(L"STATIC", L"0%", SS_LEFTNOWORDWRAP, IDC_SF_STATUS + 50);
            g_sf_status = mk(L"STATIC", L"", SS_LEFTNOWORDWRAP, IDC_SF_STATUS);
            g_sf_log = mk(L"EDIT", L"",
                          WS_TABSTOP | WS_VSCROLL | ES_MULTILINE | ES_READONLY | ES_AUTOVSCROLL,
                          IDC_SF_LOG, WS_EX_CLIENTEDGE);
            g_sf_tip = mk(L"STATIC", L"", SS_LEFTNOWORDWRAP, IDC_SF_TIP);
            g_sf_send = mk(L"BUTTON", L"开始发送", WS_TABSTOP | BS_DEFPUSHBUTTON, IDC_SF_SEND);
            g_sf_stop = mk(L"BUTTON", L"停止", WS_TABSTOP, IDC_SF_STOP);
            g_sf_close = mk(L"BUTTON", L"关闭", WS_TABSTOP, IDC_SF_CLOSE);
            for (HWND c : {g_sf_chan_lbl, g_sf_proto_lbl, g_sf_timeout_lbl, g_sf_file_lbl,
                           g_sf_chan_cb, g_sf_proto_cb, g_sf_file_ed, g_sf_browse, g_sf_timeout_ed,
                           g_sf_bar, g_sf_pct_w, g_sf_status, g_sf_log, g_sf_tip, g_sf_send, g_sf_stop,
                           g_sf_close})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)f, TRUE);
            for (int i = 0; i < (int)(sizeof(kSfProtos) / sizeof(kSfProtos[0])); ++i)
                SendMessageW(g_sf_proto_cb, CB_ADDSTRING, 0, (LPARAM)kSfProtos[i]);
            SendMessageW(g_sf_proto_cb, CB_SETCURSEL, 0, 0);
            g_sf_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.sendfile");
            ui_bridge_set_id(g_sf_chan_cb, "sf.chan");
            ui_bridge_set_id(g_sf_chan_lbl, "sf.lbl.chan");
            ui_bridge_set_id(g_sf_proto_lbl, "sf.lbl.proto");
            ui_bridge_set_id(g_sf_timeout_lbl, "sf.lbl.timeout");
            ui_bridge_set_id(g_sf_file_lbl, "sf.lbl.file");
            ui_bridge_set_id(g_sf_proto_cb, "sf.proto");
            ui_bridge_set_id(g_sf_file_ed, "sf.file");
            ui_bridge_set_id(g_sf_timeout_ed, "sf.timeout");
            ui_bridge_set_id(g_sf_bar, "sf.bar");
            ui_bridge_set_id(g_sf_pct_w, "sf.pct");
            ui_bridge_set_id(g_sf_status, "sf.status");
            ui_bridge_set_id(g_sf_log, "sf.log");
            ui_bridge_set_id(g_sf_tip, "sf.tip");
            ui_bridge_set_id(g_sf_browse, "btn.sf.browse");
            ui_bridge_set_id(g_sf_send, "btn.sf.send");
            ui_bridge_set_id(g_sf_stop, "btn.sf.stop");
            ui_bridge_set_id(g_sf_close, "btn.sf.close");
            sf_layout(h);
            sf_apply_want();
            sf_render();
            return 0;
        }
        case WM_SIZE:
            sf_layout(h);
            return 0;
        case WM_CONTEXTMENU: {
            POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
            if (lp == (LPARAM)-1) {
                RECT rc{};
                GetWindowRect(g_sf_log ? g_sf_log : h, &rc);
                pt.x = rc.left + 20;
                pt.y = rc.top + 20;
            }
            show_ctx(h, pt, kSfCtxMenu, CTX_N(kSfCtxMenu), false);
            return 0;
        }
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_SF_BROWSE || id == CMD_SF_BROWSE) { sf_browse(h); return 0; }
            if (id == IDC_SF_SEND || id == CMD_SF_SEND) { sf_start(h); return 0; }
            if (id == IDC_SF_STOP || id == CMD_SF_STOP) {
                if (g_sf_state == 1) {
                    InterlockedExchange(&g_sf_cancel, 1);
                    // 停止等待即退出“发送中”态：轮询线程已结束，worker 完成时主窗口会因
                    // state!=1 忽略回包。恢复发送按钮，允许用户重新选择/重试。
                    g_sf_state = 3;
                    g_sf_msg = L"已停止等待（传输由后端继续，直到对端结束或超时）";
                    sf_log(L"停止等待：界面不再跟踪进度（后端作业不可撤回）");
                    sf_render();
                    rebuild_state_json();
                }
                return 0;
            }
            if (id == CMD_SF_CTX_PATH) {
                wchar_t b[4096] = {0};
                if (g_sf_file_ed) GetWindowTextW(g_sf_file_ed, b, 4095);
                if (!b[0]) g_sf_msg = L"没有可复制的路径";
                else if (!clip_put_text(h, b)) g_sf_msg = L"复制失败：剪贴板被占用（锁屏时系统会拒绝）";
                else g_sf_msg = L"已复制文件路径";
                sf_render();
                return 0;
            }
            if (id == CMD_SF_CTX_CLEAR) {
                g_sf_log_text.clear();
                if (g_sf_log) SetWindowTextW(g_sf_log, L"");
                g_sf_msg = L"已清空传输记录";
                sf_render();
                return 0;
            }
            if (id == IDC_SF_CLOSE || id == CMD_SF_CLOSE || id == IDCANCEL) {
                DestroyWindow(h);
                return 0;
            }
            return 0;
        }
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_KEYDOWN:
            // N-17：Esc = 取消并关窗（焦点落在对话框本身时直接生效；子控件里的 Esc
            // 由消息泵统一兜底转成 IDCANCEL）
            if (wp == VK_ESCAPE) {
                DestroyWindow(h);
                return 0;
            }
            break;
        case WM_DESTROY:
            g_sf_dlg = nullptr;
            g_sf_chan_lbl = g_sf_proto_lbl = g_sf_timeout_lbl = g_sf_file_lbl = nullptr;
            g_sf_chan_cb = g_sf_proto_cb = g_sf_file_ed = g_sf_browse = g_sf_timeout_ed = nullptr;
            g_sf_bar = g_sf_pct_w = g_sf_status = g_sf_log = g_sf_tip = nullptr;
            g_sf_send = g_sf_stop = g_sf_close = nullptr;
            g_sf_hwnd = 0;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void open_send_file(HWND owner, const std::wstring& want_chan = L"",
                    const std::wstring& want_proto = L"") {
    g_sf_want_chan = want_chan;
    g_sf_want_proto = want_proto;
    if (g_sf_dlg) {
        sf_apply_want();
        SetForegroundWindow(g_sf_dlg);
        return;
    }
    HINSTANCE inst = GetModuleHandleW(nullptr);
    {
        static bool reg = false;
        if (!reg) {
            WNDCLASSEXW sc{};
            sc.cbSize = sizeof(sc);
            sc.style = CS_DBLCLKS;
            sc.lpfnWndProc = sf_proc;
            sc.hInstance = inst;
            sc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
            sc.lpszClassName = kSfDlgClass;
            RegisterClassExW(&sc);
            reg = true;
        }
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(780, dpi, 96), hh = MulDiv(560, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hh, &x, &y, 8);
    g_sf_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kSfDlgClass,
                               L"发文件到设备（xmodem / ymodem / kermit / srec / zmodem / raw）",
                               WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hh, owner, nullptr,
                               inst, nullptr);
    if (!g_sf_dlg) return;
    sb3::theme::attach(g_sf_dlg);   // S43：对话框控件挂主题自绘
    ShowWindow(g_sf_dlg, SW_SHOW);
    UpdateWindow(g_sf_dlg);
    g_sf_state = (g_sf_state == 1) ? 1 : 0;
    sf_render();
    SfChanJob* j = new SfChanJob();
    j->hwnd = g_sf_dlg;
    j->host = g.host_sel;
    HANDLE th = CreateThread(nullptr, 0, sf_chans_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else delete j;
    SetForegroundWindow(g_sf_dlg);
}

// ======================= S77：上传到板目录 / common =======================
// v3 会话右键「上传文件到板目录 / common」走 share 上传；v4 用独立小窗，
// 目标目录固定（板目录=<当前聚焦通道>，common=公共目录），文件路径可手填/选择，
// 分片 POST /tftp/upload?path=<rel>&offset=N，避免整文件塞进一个 HTTP 体导致 8s 超时。
const wchar_t* kSuDlgClass = L"SbShareUploadWnd";
const UINT kMsgSuProg = WM_APP + 0x0708;   // wParam=pct, lParam=sent
const UINT kMsgSuDone = WM_APP + 0x0709;   // wParam=HTTP code

HWND g_su_dlg = nullptr;
HWND g_su_dir_lbl = nullptr;
HWND g_su_dir_val = nullptr;
HWND g_su_file_lbl = nullptr;
HWND g_su_file_ed = nullptr;
HWND g_su_browse = nullptr;
HWND g_su_bar = nullptr;
HWND g_su_pct_w = nullptr;
HWND g_su_status = nullptr;
HWND g_su_log = nullptr;
HWND g_su_send = nullptr;
HWND g_su_close = nullptr;

std::wstring g_su_dir;          // 相对 share 根：通道名 / common
std::wstring g_su_file_path;
std::wstring g_su_msg;
std::wstring g_su_log_text;
int g_su_busy = 0;
int g_su_ok = 0;
int g_su_fail = 0;
int g_su_pct = 0;
int g_su_is_common = 0;
long long g_su_sent = 0;
long long g_su_total = 0;
long long g_su_bytes = 0;
unsigned long long g_su_hwnd = 0;
volatile LONG g_su_cancel = 0;
int g_su_res_code = 0;
long long g_su_res_bytes = 0;
std::wstring g_su_res_msg;

void su_log(const std::wstring& line) {
    if (!g_su_log_text.empty()) g_su_log_text += L"\r\n";
    g_su_log_text += line;
    if (g_su_log_text.size() > 8000) g_su_log_text.erase(0, g_su_log_text.size() - 8000);
    if (g_su_log) {
        SetWindowTextW(g_su_log, g_su_log_text.c_str());
        SendMessageW(g_su_log, EM_LINESCROLL, 0, 9999);
    }
}

std::wstring su_status_text() {
    if (!g_su_msg.empty()) return g_su_msg;
    if (g_su_dir.empty()) return L"未选择目标目录";
    return L"就绪 · share/" + g_su_dir + L"/";
}

void su_render() {
    if (g_su_dir_val) {
        std::wstring d = g_su_dir.empty() ? L"(未选择)" : (L"share/" + g_su_dir + L"/");
        SetWindowTextW(g_su_dir_val, d.c_str());
    }
    if (g_su_bar) SendMessageW(g_su_bar, PBM_SETPOS, (WPARAM)g_su_pct, 0);
    if (g_su_pct_w) {
        wchar_t pb[16];
        std::swprintf(pb, 16, L"%d%%", g_su_pct);
        SetWindowTextW(g_su_pct_w, pb);
    }
    if (g_su_status) SetWindowTextW(g_su_status, su_status_text().c_str());
    if (g_su_send) EnableWindow(g_su_send, (!g_su_busy && !g_su_dir.empty()) ? TRUE : FALSE);
    if (g_su_browse) EnableWindow(g_su_browse, g_su_busy ? FALSE : TRUE);
}

void su_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int W = rc.right, H = rc.bottom;
    int pad = D(12), lh = D(24), row = D(30), lw = D(64);
    int y = pad;

    if (g_su_dir_lbl) MoveWindow(g_su_dir_lbl, pad, y + D(4), lw, lh, TRUE);
    if (g_su_dir_val) MoveWindow(g_su_dir_val, pad + lw + D(6), y + D(4), W - pad * 2 - lw - D(6), lh, TRUE);
    y += row;

    if (g_su_file_lbl) MoveWindow(g_su_file_lbl, pad, y + D(4), lw, lh, TRUE);
    int browse_w = D(88);
    int file_x = pad + lw + D(6);
    int file_w = W - pad - browse_w - D(6) - file_x;
    if (file_w < D(180)) file_w = D(180);
    if (g_su_file_ed) MoveWindow(g_su_file_ed, file_x, y, file_w, row, TRUE);
    if (g_su_browse) MoveWindow(g_su_browse, file_x + file_w + D(6), y, browse_w, row, TRUE);
    y += row + D(8);

    int btn_h = D(30);
    int bottom = H - pad - btn_h - D(6);
    if (g_su_bar) MoveWindow(g_su_bar, pad, y, W - pad * 2 - D(60), D(18), TRUE);
    if (g_su_pct_w) MoveWindow(g_su_pct_w, W - pad - D(52), y - D(2), D(52), lh, TRUE);
    y += D(22);
    if (g_su_status) MoveWindow(g_su_status, pad, y, W - pad * 2, lh, TRUE);
    y += lh + D(6);

    int log_h = bottom - y;
    if (log_h < D(80)) log_h = D(80);
    if (g_su_log) MoveWindow(g_su_log, pad, y, W - pad * 2, log_h, TRUE);

    int send_w = D(100), close_w = D(80);
    int bx = W - pad - close_w;
    if (g_su_close) MoveWindow(g_su_close, bx, bottom, close_w, btn_h, TRUE);
    bx -= send_w + D(8);
    if (g_su_send) MoveWindow(g_su_send, bx, bottom, send_w, btn_h, TRUE);
}

struct SuJob {
    HWND hwnd = nullptr;
    int host = 0;
    std::wstring file;
    std::wstring rel;
    long long total = 0;
};

DWORD WINAPI su_thread(LPVOID param) {
    SuJob* j = static_cast<SuJob*>(param);
    if (!j) return 0;
    std::string err;
    int code = 0;
    long long sent = 0;
    FILE* fp = _wfopen(j->file.c_str(), L"rb");
    if (!fp) {
        err = "无法读取文件";
    } else if (j->total == 0) {
        // 空文件也发一次 0 字节请求，和后端“offset=0 创建文件”语义一致
        std::wstring q = L"/tftp/upload?path=" + to_wide(url_encode(to_utf8(j->rel))) + L"&offset=0";
        code = http_post_bytes(kHosts[j->host], q.c_str(), nullptr, 0, nullptr);
        if (code < 200 || code >= 300) err = "HTTP " + std::to_string(code);
    } else {
        const size_t kChunk = 262144;
        unsigned char buf[262144];
        while (sent < j->total) {
            if (InterlockedCompareExchange(&g_su_cancel, 1, 1) == 1) {
                err = "已取消";
                break;
            }
            size_t want = (size_t)std::min<long long>(kChunk, j->total - sent);
            size_t n = fread(buf, 1, want, fp);
            if (n == 0) {
                err = ferror(fp) ? "读取文件失败" : "文件提前结束";
                break;
            }
            std::wstring q = L"/tftp/upload?path=" + to_wide(url_encode(to_utf8(j->rel))) +
                             L"&offset=" + std::to_wstring(sent);
            code = http_post_bytes(kHosts[j->host], q.c_str(), buf, n, nullptr);
            if (code < 200 || code >= 300) {
                err = "HTTP " + std::to_string(code);
                break;
            }
            sent += (long long)n;
            int pct = j->total > 0 ? (int)(sent * 100 / j->total) : 100;
            if (j->hwnd && IsWindow(j->hwnd) && g_main)
                PostMessageW(g_main, kMsgSuProg, (WPARAM)pct, (LPARAM)sent);
        }
    }
    if (fp) fclose(fp);
    g_su_res_code = code;
    g_su_res_bytes = sent;
    g_su_res_msg = err.empty() ? (L"已上传 " + j->rel + L"（" + std::to_wstring(sent) + L" 字节）")
                               : (L"上传失败：" + from_utf8(err));
    if (g_main) PostMessageW(g_main, kMsgSuDone, (WPARAM)code, 0);
    delete j;
    return 0;
}

void su_pick_file(HWND h) {
    wchar_t path[MAX_PATH * 4] = {0};
    if (g_su_file_ed) GetWindowTextW(g_su_file_ed, path, (int)(sizeof(path) / sizeof(path[0]) - 1));
    OPENFILENAMEW ofn{};
    ofn.hwndOwner = h;
    ofn.lpstrFile = path;
    ofn.nMaxFile = sizeof(path) / sizeof(path[0]);
    ofn.lpstrFilter = L"所有文件\0*.*\0\0";
    ofn.Flags = OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR;
    if (GetOpenFileNameW(&ofn) && g_su_file_ed) {
        SetWindowTextW(g_su_file_ed, path);
        g_su_msg = L"已选择文件，点「开始上传」";
        su_render();
    }
}

void su_start(HWND h) {
    if (g_su_busy) return;
    if (g_su_dir.empty()) {
        g_su_msg = L"未选择目标目录";
        su_render();
        return;
    }
    wchar_t path[MAX_PATH * 4] = {0};
    if (g_su_file_ed) GetWindowTextW(g_su_file_ed, path, (int)(sizeof(path) / sizeof(path[0]) - 1));
    std::wstring file = path;
    if (file.empty()) {
        g_su_msg = L"请先选择或填写要上传的文件";
        su_render();
        return;
    }
    DWORD attr = GetFileAttributesW(file.c_str());
    if (attr == INVALID_FILE_ATTRIBUTES || (attr & FILE_ATTRIBUTE_DIRECTORY)) {
        g_su_msg = L"文件不存在或是目录：" + file;
        su_render();
        return;
    }
    std::wstring base = file;
    size_t sp = base.find_last_of(L"\\/");
    if (sp != std::wstring::npos) base = base.substr(sp + 1);
    if (base.empty()) {
        g_su_msg = L"文件名无效";
        su_render();
        return;
    }
    WIN32_FILE_ATTRIBUTE_DATA fa{};
    if (!GetFileAttributesExW(file.c_str(), GetFileExInfoStandard, &fa)) {
        g_su_msg = L"读取文件属性失败";
        su_render();
        return;
    }
    long long total = ((long long)fa.nFileSizeHigh << 32) | fa.nFileSizeLow;
    g_su_file_path = file;
    g_su_total = total;
    g_su_sent = 0;
    g_su_pct = 0;
    g_su_bytes = total;
    g_su_busy = 1;
    g_su_msg = L"上传中：share/" + g_su_dir + L"/" + base;
    g_su_log_text.clear();
    su_log(L"开始 → share/" + g_su_dir + L"/" + base + L"（" + std::to_wstring(total) + L" 字节）");
    InterlockedExchange(&g_su_cancel, 0);
    su_render();
    SuJob* j = new SuJob();
    j->hwnd = h;
    j->host = g.host_sel;
    j->file = file;
    j->rel = g_su_dir + L"/" + base;
    j->total = total;
    HANDLE th = CreateThread(nullptr, 0, su_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        delete j;
        g_su_busy = 0;
        g_su_fail++;
        g_su_msg = L"起线程失败，未上传";
        su_log(L"[失败] " + g_su_msg);
        su_render();
    }
}

LRESULT CALLBACK su_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case kMsgSuProg:
        case kMsgSuDone:
            if (g_main) PostMessageW(g_main, msg, wp, lp);
            return 0;
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            auto mk = [&](LPCWSTR cls, LPCWSTR txt, DWORD style, int id, DWORD ex = 0) {
                return CreateWindowExW(ex, cls, txt, WS_CHILD | WS_VISIBLE | style, 0, 0, 0, 0, h,
                                       (HMENU)(INT_PTR)id, GetModuleHandleW(nullptr), nullptr);
            };
            g_su_dir_lbl = mk(L"STATIC", L"目标目录", 0, IDC_SU_DIR + 100);
            g_su_dir_val = mk(L"STATIC", L"", SS_LEFTNOWORDWRAP, IDC_SU_DIR);
            g_su_file_lbl = mk(L"STATIC", L"文件", 0, IDC_SU_FILE + 100);
            g_su_file_ed = mk(L"EDIT", L"", WS_TABSTOP | ES_AUTOHSCROLL, IDC_SU_FILE, WS_EX_CLIENTEDGE);
            g_su_browse = mk(L"BUTTON", L"选择…", WS_TABSTOP, IDC_SU_BROWSE);
            g_su_bar = mk(PROGRESS_CLASSW, L"", PBS_SMOOTH, IDC_SU_BAR);
            g_su_pct_w = mk(L"STATIC", L"0%", SS_LEFTNOWORDWRAP, IDC_SU_STATUS + 50);
            g_su_status = mk(L"STATIC", L"", SS_LEFTNOWORDWRAP, IDC_SU_STATUS);
            g_su_log = mk(L"EDIT", L"",
                          WS_TABSTOP | WS_VSCROLL | ES_MULTILINE | ES_READONLY | ES_AUTOVSCROLL,
                          IDC_SU_LOG, WS_EX_CLIENTEDGE);
            g_su_send = mk(L"BUTTON", L"开始上传", WS_TABSTOP | BS_DEFPUSHBUTTON, IDC_SU_SEND);
            g_su_close = mk(L"BUTTON", L"关闭", WS_TABSTOP, IDC_SU_CLOSE);
            for (HWND c : {g_su_dir_lbl, g_su_dir_val, g_su_file_lbl, g_su_file_ed, g_su_browse,
                           g_su_bar, g_su_pct_w, g_su_status, g_su_log, g_su_send, g_su_close})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)f, TRUE);
            g_su_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.shareup");
            ui_bridge_set_id(g_su_dir_val, "su.dir");
            ui_bridge_set_id(g_su_dir_lbl, "lbl.su.dir");
            ui_bridge_set_id(g_su_file_lbl, "lbl.su.file");
            ui_bridge_set_id(g_su_file_ed, "su.file");
            ui_bridge_set_id(g_su_bar, "su.bar");
            ui_bridge_set_id(g_su_pct_w, "su.pct");
            ui_bridge_set_id(g_su_status, "su.status");
            ui_bridge_set_id(g_su_log, "su.log");
            ui_bridge_set_id(g_su_browse, "btn.su.browse");
            ui_bridge_set_id(g_su_send, "btn.su.send");
            ui_bridge_set_id(g_su_close, "btn.su.close");
            su_layout(h);
            if (g_su_file_ed && !g_su_file_path.empty())
                SetWindowTextW(g_su_file_ed, g_su_file_path.c_str());
            su_render();
            return 0;
        }
        case WM_SIZE:
            su_layout(h);
            return 0;
        case WM_COMMAND:
            switch (LOWORD(wp)) {
                case IDC_SU_BROWSE:
                    su_pick_file(h);
                    return 0;
                case IDC_SU_SEND:
                    su_start(h);
                    return 0;
                case IDC_SU_CLOSE:
                case IDCANCEL:
                    DestroyWindow(h);
                    return 0;
            }
            return 0;
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            InterlockedExchange(&g_su_cancel, 1);
            g_su_dlg = nullptr;
            g_su_dir_lbl = g_su_dir_val = g_su_file_lbl = g_su_file_ed = g_su_browse = nullptr;
            g_su_bar = g_su_pct_w = g_su_status = g_su_log = g_su_send = g_su_close = nullptr;
            g_su_hwnd = 0;
            g_su_busy = 0;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void open_share_upload(HWND owner, bool common) {
    std::wstring dir = common ? L"common" : term_focus_chan();
    if (dir.empty()) {
        g.note = L"上传到板目录：当前没有聚焦通道，请先选择一个串口/SSH 通道";
        update_status();
        rebuild_state_json();
        return;
    }
    if (g_su_dlg) {
        if (!g_su_busy) {
            g_su_is_common = common ? 1 : 0;
            g_su_dir = dir;
            g_su_msg = L"目标：share/" + g_su_dir + L"/";
            su_render();
        }
        SetForegroundWindow(g_su_dlg);
        return;
    }
    HINSTANCE inst = GetModuleHandleW(nullptr);
    {
        static bool reg = false;
        if (!reg) {
            WNDCLASSEXW sc{};
            sc.cbSize = sizeof(sc);
            sc.style = CS_DBLCLKS;
            sc.lpfnWndProc = su_proc;
            sc.hInstance = inst;
            sc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
            sc.lpszClassName = kSuDlgClass;
            RegisterClassExW(&sc);
            reg = true;
        }
    }
    g_su_is_common = common ? 1 : 0;
    g_su_dir = dir;
    g_su_file_path.clear();
    g_su_msg = L"目标：share/" + g_su_dir + L"/";
    g_su_log_text.clear();
    g_su_pct = 0;
    g_su_sent = 0;
    g_su_total = 0;
    g_su_busy = 0;
    InterlockedExchange(&g_su_cancel, 0);
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(600, dpi, 96), hh = MulDiv(440, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hh, &x, &y, 8);
    std::wstring title = common ? L"上传文件到 common" : (L"上传文件到板目录（" + dir + L"）");
    g_su_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kSuDlgClass, title.c_str(),
                               WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hh, owner, nullptr,
                               inst, nullptr);
    if (!g_su_dlg) return;
    sb3::theme::attach(g_su_dlg);
    ShowWindow(g_su_dlg, SW_SHOW);
    UpdateWindow(g_su_dlg);
    SetForegroundWindow(g_su_dlg);
}

// ======================= S37：检查更新 / 自更新（二次确认，绝不自动触发） =======================
// 后端契约（src/self_update.c，src/ 零改动）：
//   GET  /system/update/status → {ok, phase(idle|checking|download|extract|starting_updater|
//        restarting|done|error|latest), percent, message, current, latest}
//   POST /system/update        → 立即开始「查 GitHub latest → 下载 → 拉起 updater → 后端自我重启」
// 设计原则：POST 有副作用（后端会自我替换并重启），因此
//   ①「检查更新」只读：只 GET 状态，绝不 POST；
//   ②「立即更新」必须二次确认：第一次点击只“上膛”，5 秒内再点一次才真正 POST；
//   ③ 每次 POST 前把后果写进记录，界面不假装“不会重启”。
const wchar_t* kUpdDlgClass = L"SbUpdateWnd";
const UINT kMsgUpdStat = WM_APP + 0x0707;   // 状态该刷新了（无载荷，真值在全局）

HWND g_upd_dlg = nullptr;
HWND g_upd_cur_lbl = nullptr;
HWND g_upd_latest_lbl = nullptr;
HWND g_upd_bar = nullptr;
HWND g_upd_pct_w = nullptr;
HWND g_upd_status = nullptr;
HWND g_upd_log = nullptr;
HWND g_upd_tip = nullptr;
HWND g_upd_check = nullptr;
HWND g_upd_apply = nullptr;
HWND g_upd_stop = nullptr;
HWND g_upd_close = nullptr;
unsigned long long g_upd_hwnd = 0;
std::wstring g_upd_phase = L"idle";
std::wstring g_upd_cur;
std::wstring g_upd_latest;
std::wstring g_upd_msg;
std::wstring g_upd_log_text;
int g_upd_pct = 0;
int g_upd_busy = 0;
int g_upd_armed = 0;
int g_upd_runs = 0;
int g_upd_posts = 0;
int g_upd_errors = 0;
int g_upd_host = 0;
unsigned long long g_upd_arm_tick = 0;
volatile LONG g_upd_poll_stop = 0;

bool upd_phase_busy(const std::wstring& ph) {
    return ph == L"checking" || ph == L"download" || ph == L"extract" ||
           ph == L"starting_updater" || ph == L"restarting";
}

std::wstring upd_phase_cn(const std::wstring& ph) {
    if (ph == L"idle") return L"空闲（未检查）";
    if (ph == L"checking") return L"检查最新版本…";
    if (ph == L"download") return L"下载中";
    if (ph == L"extract") return L"解包中";
    if (ph == L"starting_updater") return L"拉起更新器";
    if (ph == L"restarting") return L"后端重启中";
    if (ph == L"done") return L"已更新（后端已重启）";
    if (ph == L"latest") return L"已是最新版本";
    if (ph == L"error") return L"失败";
    return ph;
}

std::wstring upd_status_text() {
    std::wstring s = upd_phase_cn(g_upd_phase);
    if (g_upd_pct > 0 && upd_phase_busy(g_upd_phase))
        s += L" · " + std::to_wstring(g_upd_pct) + L"%";
    if (!g_upd_msg.empty()) s += L" · " + g_upd_msg;
    return s;
}

void upd_log(const std::wstring& line) {
    wchar_t tb[32] = {0};
    SYSTEMTIME st{};
    GetLocalTime(&st);
    std::swprintf(tb, 32, L"[%02d:%02d:%02d] ", st.wHour, st.wMinute, st.wSecond);
    if (!g_upd_log_text.empty()) g_upd_log_text += L"\r\n";
    g_upd_log_text += tb + line;
    if (g_upd_log) {
        SetWindowTextW(g_upd_log, g_upd_log_text.c_str());
        SendMessageW(g_upd_log, EM_SETSEL, (WPARAM)-1, (LPARAM)-1);
        SendMessageW(g_upd_log, EM_SCROLLCARET, 0, 0);
    }
}

// 读一次状态（只在 UI 线程调用：解析结果直接落全局，避免线程共享字符串的竞态）
bool upd_get_status() {
    std::string js;
    int ms = 0;
    if (!http_get_path(kHosts[g_upd_host], L"/system/update/status", &js, &ms) || js.empty()) {
        g_upd_errors++;
        return false;
    }
    cJSON* r = cJSON_Parse(js.c_str());
    if (!r) {
        g_upd_errors++;
        return false;
    }
    cJSON* ph = cJSON_GetObjectItemCaseSensitive(r, "phase");
    cJSON* pc = cJSON_GetObjectItemCaseSensitive(r, "percent");
    cJSON* ms2 = cJSON_GetObjectItemCaseSensitive(r, "message");
    cJSON* cu = cJSON_GetObjectItemCaseSensitive(r, "current");
    cJSON* la = cJSON_GetObjectItemCaseSensitive(r, "latest");
    if (cJSON_IsString(ph)) g_upd_phase = to_wide(ph->valuestring);
    if (cJSON_IsNumber(pc)) g_upd_pct = (int)(pc->valuedouble + 0.5);
    if (cJSON_IsString(ms2)) g_upd_msg = to_wide(ms2->valuestring);
    if (cJSON_IsString(cu)) g_upd_cur = to_wide(cu->valuestring);
    if (cJSON_IsString(la)) g_upd_latest = to_wide(la->valuestring);
    g_upd_busy = upd_phase_busy(g_upd_phase) ? 1 : 0;
    cJSON_Delete(r);
    return true;
}

// 轮询线程只负责“敲一下”：真正的 GET + 解析在 UI 线程做（桥接/控件都不跨线程）
// S53：只有真的在更新时才 600ms 快敲；空闲时 4s 才敲一次。
// 否则面板一直开着就等于 UI 线程每 600ms 做一次同步 WinHTTP，会把窗口和桥接一起拖住。
DWORD WINAPI upd_poll_thread(LPVOID) {
    while (InterlockedCompareExchange(&g_upd_poll_stop, 1, 1) == 0) {
        HWND h = g_upd_dlg;
        if (h && IsWindow(h)) PostMessageW(h, kMsgUpdStat, 0, 0);
        Sleep(g_upd_busy ? 600 : 4000);
    }
    return 0;
}

void upd_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int W = rc.right, H = rc.bottom;
    int pad = D(12), lh = D(22), btn_h = D(30);
    int y = pad;

    if (g_upd_cur_lbl) MoveWindow(g_upd_cur_lbl, pad, y, W - pad * 2, lh, TRUE);
    y += lh + D(2);
    if (g_upd_latest_lbl) MoveWindow(g_upd_latest_lbl, pad, y, W - pad * 2, lh, TRUE);
    y += lh + D(6);

    if (g_upd_bar) MoveWindow(g_upd_bar, pad, y, W - pad * 2 - D(60), D(18), TRUE);
    if (g_upd_pct_w) MoveWindow(g_upd_pct_w, W - pad - D(52), y - D(2), D(52), lh, TRUE);
    y += D(22);
    if (g_upd_status) MoveWindow(g_upd_status, pad, y, W - pad * 2, lh, TRUE);
    y += lh + D(6);

    int bottom = H - pad - btn_h - D(6);
    int log_h = bottom - y - D(24);
    if (log_h < D(70)) log_h = D(70);
    if (g_upd_log) MoveWindow(g_upd_log, pad, y, W - pad * 2, log_h, TRUE);
    y += log_h + D(2);
    if (g_upd_tip) MoveWindow(g_upd_tip, pad, y, W - pad * 2, D(20), TRUE);

    int cw = D(96), aw = D(150), sw = D(96), cl = D(80);
    int bx = W - pad - cl;
    if (g_upd_close) MoveWindow(g_upd_close, bx, bottom, cl, btn_h, TRUE);
    bx -= sw + D(8);
    if (g_upd_stop) MoveWindow(g_upd_stop, bx, bottom, sw, btn_h, TRUE);
    bx -= aw + D(8);
    if (g_upd_apply) MoveWindow(g_upd_apply, bx, bottom, aw, btn_h, TRUE);
    bx -= cw + D(8);
    if (g_upd_check) MoveWindow(g_upd_check, bx, bottom, cw, btn_h, TRUE);
}

void upd_render() {
    if (g_upd_bar) SendMessageW(g_upd_bar, PBM_SETPOS, (WPARAM)(g_upd_pct < 0 ? 0 : g_upd_pct), 0);
    if (g_upd_pct_w) {
        wchar_t pb[16];
        std::swprintf(pb, 16, L"%d%%", g_upd_pct);
        SetWindowTextW(g_upd_pct_w, pb);
    }
    if (g_upd_cur_lbl) {
        std::wstring s = L"当前版本：" +
                         (g_upd_cur.empty()
                              ? (g.host_ver.empty() ? std::wstring(L"未知（后端未连通）")
                                                    : to_wide(g.host_ver))
                              : g_upd_cur);
        SetWindowTextW(g_upd_cur_lbl, s.c_str());
    }
    if (g_upd_latest_lbl) {
        std::wstring s = L"最新版本：" + (g_upd_latest.empty()
                                             ? std::wstring(L"——（后端只在开始更新时联网查询）")
                                             : g_upd_latest);
        SetWindowTextW(g_upd_latest_lbl, s.c_str());
    }
    if (g_upd_status) SetWindowTextW(g_upd_status, upd_status_text().c_str());
    if (g_upd_check) EnableWindow(g_upd_check, g_upd_busy ? FALSE : TRUE);
    if (g_upd_apply) {
        SetWindowTextW(g_upd_apply, g_upd_armed ? L"再点一次＝确认更新" : L"立即更新（二次确认）");
        EnableWindow(g_upd_apply, g_upd_busy ? FALSE : TRUE);
    }
    if (g_upd_stop) EnableWindow(g_upd_stop, g_upd_busy ? TRUE : FALSE);
    if (g_upd_tip) {
        SetWindowTextW(g_upd_tip,
                       g_upd_armed ? L"已上膛：5 秒内再点一次就会真正下载并重启后端"
                                   : L"提示：「刷新状态」只读取进度，不联网查最新版；「立即更新」才会联网下载并重启后端（首次只上膛）");
    }
}

void upd_check(HWND h) {
    (void)h;
    g_upd_runs++;
    if (upd_get_status()) {
        upd_log(L"读取更新状态：phase=" + g_upd_phase + L"，current=" +
                (g_upd_cur.empty() ? std::wstring(L"—") : g_upd_cur) + L"，latest=" +
                (g_upd_latest.empty() ? std::wstring(L"—") : g_upd_latest));
        g.note = L"更新状态：" + upd_status_text();
    } else {
        upd_log(L"读取更新状态失败（后端未连通或端口不对）");
        g.note = L"读取更新状态失败";
    }
    upd_render();
    update_status();
    ui_bridge_log("upd check");
}

void upd_apply(HWND h) {
    (void)h;
    unsigned long long now = (unsigned long long)GetTickCount64();
    if (g_upd_armed && now - g_upd_arm_tick <= 5000ULL) {
        g_upd_armed = 0;
        std::string resp;
        upd_log(L"已确认：POST /system/update（后端将查最新版、下载、拉起更新器并自我重启）");
        g_upd_posts++;
        int code = http_post_json_wait(kHosts[g_upd_host], L"/system/update", "", &resp, 8000);
        std::wstring msg = L"POST /system/update → HTTP " + std::to_wstring(code);
        if (!resp.empty()) msg += L" · " + to_wide(resp.substr(0, 160));
        upd_log(msg);
        if (code == 200) {
            g.note = L"已开始自更新（后端会重启，界面随后会失联几秒）";
            g_upd_busy = 1;
            g_upd_phase = L"checking";
        } else if (code == 409) {
            g.note = L"自更新已在运行中（HTTP 409）";
            g_upd_busy = 1;
        } else {
            g.note = L"自更新启动失败（HTTP " + std::to_wstring(code) + L"）";
            g_upd_errors++;
        }
    } else {
        g_upd_armed = 1;
        g_upd_arm_tick = now;
        upd_log(L"上膛：5 秒内再点一次才会真正开始更新（本次没有发出任何请求）");
        g.note = L"自更新待确认：5 秒内再点一次「再点一次＝确认更新」";
    }
    upd_render();
    update_status();
    rebuild_state_json();
}

LRESULT CALLBACK upd_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题（底色 + 子控件文字色）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case kMsgUpdStat:
            // S53：空闲时不发请求，只刷一遍界面；只有真在更新（busy）才读状态，
            // 避免面板开着就变成「UI 线程周期性同步 WinHTTP」把窗口拖慢。
            if (g_upd_busy && upd_get_status()) upd_render();
            else if (!g_upd_busy) upd_render();
            return 0;
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            auto mk = [&](LPCWSTR cls, LPCWSTR txt, DWORD style, int id, DWORD ex = 0) {
                return CreateWindowExW(ex, cls, txt, WS_CHILD | WS_VISIBLE | style, 0, 0, 0, 0, h,
                                       (HMENU)(INT_PTR)id, GetModuleHandleW(nullptr), nullptr);
            };
            g_upd_cur_lbl = mk(L"STATIC", L"当前版本：—", SS_LEFTNOWORDWRAP, IDC_UPD_CUR);
            g_upd_latest_lbl = mk(L"STATIC", L"最新版本：——（尚未查询）", SS_LEFTNOWORDWRAP, IDC_UPD_LATEST);
            g_upd_bar = mk(PROGRESS_CLASSW, L"", PBS_SMOOTH, IDC_UPD_BAR);
            g_upd_pct_w = mk(L"STATIC", L"0%", SS_LEFTNOWORDWRAP, IDC_UPD_BAR + 50);
            g_upd_status = mk(L"STATIC", L"", SS_LEFTNOWORDWRAP, IDC_UPD_STATUS);
            g_upd_log = mk(L"EDIT", L"",
                           WS_TABSTOP | WS_VSCROLL | ES_MULTILINE | ES_READONLY | ES_AUTOVSCROLL,
                           IDC_UPD_LOG, WS_EX_CLIENTEDGE);
            g_upd_tip = mk(L"STATIC", L"", SS_LEFTNOWORDWRAP, IDC_UPD_TIP);
            g_upd_check = mk(L"BUTTON", L"刷新状态（只读）", WS_TABSTOP | BS_DEFPUSHBUTTON, IDC_UPD_CHECK);
            g_upd_apply = mk(L"BUTTON", L"立即更新（二次确认）", WS_TABSTOP, IDC_UPD_APPLY);
            g_upd_stop = mk(L"BUTTON", L"停止跟踪", WS_TABSTOP, IDC_UPD_STOP);
            g_upd_close = mk(L"BUTTON", L"关闭", WS_TABSTOP, IDC_UPD_CLOSE);
            for (HWND c : {g_upd_cur_lbl, g_upd_latest_lbl, g_upd_bar, g_upd_pct_w, g_upd_status,
                           g_upd_log, g_upd_tip, g_upd_check, g_upd_apply, g_upd_stop, g_upd_close})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)f, TRUE);
            g_upd_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.update");
            ui_bridge_set_id(g_upd_cur_lbl, "upd.cur");
            ui_bridge_set_id(g_upd_latest_lbl, "upd.latest");
            ui_bridge_set_id(g_upd_bar, "upd.bar");
            ui_bridge_set_id(g_upd_pct_w, "upd.pct");
            ui_bridge_set_id(g_upd_status, "upd.status");
            ui_bridge_set_id(g_upd_log, "upd.log");
            ui_bridge_set_id(g_upd_tip, "upd.tip");
            ui_bridge_set_id(g_upd_check, "btn.upd.check");
            ui_bridge_set_id(g_upd_apply, "btn.upd.apply");
            ui_bridge_set_id(g_upd_stop, "btn.upd.stop");
            ui_bridge_set_id(g_upd_close, "btn.upd.close");
            upd_layout(h);
            upd_render();
            InterlockedExchange(&g_upd_poll_stop, 0);
            HANDLE th = CreateThread(nullptr, 0, upd_poll_thread, nullptr, 0, nullptr);
            if (th) CloseHandle(th);
            return 0;
        }
        case WM_SIZE:
            upd_layout(h);
            return 0;
        case WM_CONTEXTMENU: {
            POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
            if (lp == (LPARAM)-1) {
                RECT rc{};
                GetWindowRect(g_upd_log ? g_upd_log : h, &rc);
                pt.x = rc.left + 20;
                pt.y = rc.top + 20;
            }
            show_ctx(h, pt, kUpdCtxMenu, CTX_N(kUpdCtxMenu), false);
            return 0;
        }
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_UPD_CHECK || id == CMD_UPD_CHECK) { upd_check(h); return 0; }
            if (id == IDC_UPD_APPLY || id == CMD_UPD_APPLY) { upd_apply(h); return 0; }
            if (id == IDC_UPD_STOP || id == CMD_UPD_STOP) {
                if (g_upd_busy) {
                    InterlockedExchange(&g_upd_poll_stop, 1);
                    upd_log(L"停止跟踪：界面不再刷新进度（后端更新流程不可撤回）");
                    g_upd_busy = 0;
                    g.note = L"已停止跟踪更新进度（后端流程继续）";
                    upd_render();
                    update_status();
                    rebuild_state_json();
                }
                return 0;
            }
            if (id == CMD_UPD_CTX_VER) {
                std::wstring s = L"当前 " + (g_upd_cur.empty() ? std::wstring(L"—") : g_upd_cur) +
                                 L" / 最新 " + (g_upd_latest.empty() ? std::wstring(L"—") : g_upd_latest) +
                                 L" / phase " + g_upd_phase;
                if (clip_put_text(h, s.c_str())) {
                    g.note = L"已复制版本信息";
                    upd_log(L"已复制版本信息：" + s);
                } else {
                    g.note = L"复制失败：剪贴板被占用";
                }
                upd_render();
                return 0;
            }
            if (id == CMD_UPD_CTX_STAT) {
                std::wstring s = upd_status_text();
                if (clip_put_text(h, s.c_str())) {
                    g.note = L"已复制当前状态";
                    upd_log(L"已复制当前状态：" + s);
                } else {
                    g.note = L"复制失败：剪贴板被占用";
                }
                upd_render();
                return 0;
            }
            if (id == CMD_UPD_CTX_CLEAR) {
                g_upd_log_text.clear();
                if (g_upd_log) SetWindowTextW(g_upd_log, L"");
                upd_log(L"记录已清空（当前 phase=" + g_upd_phase + L"）");
                g.note = L"已清空更新记录";
                upd_render();
                return 0;
            }
            if (id == IDC_UPD_CLOSE || id == CMD_UPD_CLOSE || id == IDCANCEL) {
                DestroyWindow(h);
                return 0;
            }
            return 0;
        }
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            InterlockedExchange(&g_upd_poll_stop, 1);
            g_upd_dlg = nullptr;
            g_upd_cur_lbl = g_upd_latest_lbl = g_upd_bar = g_upd_pct_w = g_upd_status = nullptr;
            g_upd_log = g_upd_tip = g_upd_check = g_upd_apply = g_upd_stop = g_upd_close = nullptr;
            g_upd_hwnd = 0;
            g_upd_armed = 0;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void open_update_dialog(HWND owner) {
    if (g_upd_dlg) {
        SetForegroundWindow(g_upd_dlg);
        return;
    }
    HINSTANCE inst = GetModuleHandleW(nullptr);
    {
        static bool reg = false;
        if (!reg) {
            WNDCLASSEXW sc{};
            sc.cbSize = sizeof(sc);
            sc.style = CS_DBLCLKS;
            sc.lpfnWndProc = upd_proc;
            sc.hInstance = inst;
            sc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
            sc.lpszClassName = kUpdDlgClass;
            RegisterClassExW(&sc);
            reg = true;
        }
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(720, dpi, 96), hh = MulDiv(520, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hh, &x, &y, 8);
    g_upd_host = g.host_sel;
    g_upd_armed = 0;
    g_upd_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kUpdDlgClass,
                               L"检查更新 / 自更新（下载 + 后端重启，需二次确认）",
                               WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hh, owner, nullptr,
                               inst, nullptr);
    if (!g_upd_dlg) return;
    sb3::theme::attach(g_upd_dlg);   // S43：对话框控件挂主题自绘
    ShowWindow(g_upd_dlg, SW_SHOW);
    UpdateWindow(g_upd_dlg);
    g_upd_runs++;
    if (upd_get_status()) {
        upd_log(L"打开面板，读取初始状态：phase=" + g_upd_phase + L"，current=" +
                (g_upd_cur.empty() ? std::wstring(L"—") : g_upd_cur));
    } else {
        upd_log(L"读取初始状态失败（后端未连通）");
    }
    g.note = L"更新面板：" + upd_status_text();
    upd_render();
    update_status();
    rebuild_state_json();
    SetForegroundWindow(g_upd_dlg);
}

// ======================= S84：关于（真实窗口，不是状态栏一行字） =======================
const wchar_t* kAboutDlgClass = L"SbAboutWnd";
HWND g_about_dlg = nullptr;
HWND g_about_text = nullptr;
HWND g_about_close = nullptr;

static LRESULT CALLBACK about_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S84：关于窗也必须跟主题（否则深色主题里弹出一块浅色底）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
    case WM_CREATE: {
        HINSTANCE inst = GetModuleHandleW(nullptr);
        g_about_text = CreateWindowW(L"STATIC", L"", WS_CHILD | WS_VISIBLE | SS_LEFT,
                                     0, 0, 1, 1, h, nullptr, inst, nullptr);
        g_about_close = CreateWindowW(L"BUTTON", L"确定",
                                     WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_DEFPUSHBUTTON,
                                     0, 0, 1, 1, h, (HMENU)(INT_PTR)IDOK, inst, nullptr);
        if (g_font) {
            SendMessageW(g_about_text, WM_SETFONT, (WPARAM)g_font, TRUE);
            SendMessageW(g_about_close, WM_SETFONT, (WPARAM)g_font, TRUE);
        }
        ui_bridge_set_id(g_about_text, "about.text");
        ui_bridge_set_id(g_about_close, "btn.about.close");
        return 0;
    }
    case WM_SIZE: {
        int dpi = g.dpi ? g.dpi : 96;
        int m = MulDiv(18, dpi, 96);
        int btn_w = MulDiv(96, dpi, 96), btn_h = MulDiv(30, dpi, 96);
        int cw = LOWORD(lp), ch = HIWORD(lp);
        if (g_about_text) MoveWindow(g_about_text, m, m, cw - 2 * m, ch - btn_h - 2 * m, TRUE);
        if (g_about_close) MoveWindow(g_about_close, (cw - btn_w) / 2, ch - m - btn_h, btn_w, btn_h, TRUE);
        return 0;
    }
    case WM_COMMAND:
        if (LOWORD(wp) == IDOK || LOWORD(wp) == IDCANCEL) {
            DestroyWindow(h);
            return 0;
        }
        return 0;
    case WM_CLOSE:
        DestroyWindow(h);
        return 0;
    case WM_NCDESTROY:
        if (h == g_about_dlg) {
            g_about_dlg = nullptr;
            g_about_text = nullptr;
            g_about_close = nullptr;
        }
        break;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void open_about_dialog(HWND owner) {
    if (g_about_dlg) {
        SetForegroundWindow(g_about_dlg);
        return;
    }
    HINSTANCE inst = GetModuleHandleW(nullptr);
    {
        static bool reg = false;
        if (!reg) {
            WNDCLASSEXW sc{};
            sc.cbSize = sizeof(sc);
            sc.lpfnWndProc = about_proc;
            sc.hInstance = inst;
            sc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
            sc.lpszClassName = kAboutDlgClass;
            RegisterClassExW(&sc);
            reg = true;
        }
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(480, dpi, 96), hh = MulDiv(330, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hh, &x, &y, 8);
    g_about_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kAboutDlgClass, L"关于 ssh-bridge v5",
                                  WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hh, owner,
                                  nullptr, inst, nullptr);
    if (!g_about_dlg) return;
    std::wstring ver = g.host_ver.empty() ? L"未连通" : to_wide(g.host_ver);
    std::wstring fch = term_focus_chan();
    std::wstring chan = fch.empty() ? L"未选择" : fch;
    int host_idx = (g.host_sel >= 0 && g.host_sel < kHostCount) ? g.host_sel : 0;
    std::wstring host_addr = kHosts[host_idx].addr;
    std::wstring host_port = std::to_wstring(kHosts[host_idx].port);
    std::wstring text =
        L"ssh-bridge v5 · 桌面原生终端工作台\r\n\r\n"
        L"界面：Win32 原生 · DPI 感知 · 主题跟随\r\n"
        L"后端版本：" + ver + L"\r\n"
        L"后端地址：" + host_addr + L":" + host_port + L"\r\n"
        L"当前通道：" + chan + L"\r\n\r\n"
        L"快捷键：F3 查找 / Shift+F3 反向；Alt+Enter 分屏；Ctrl+Shift+F 全屏；\r\n"
        L"Ctrl+U 上传；Ctrl+D 下载；Ctrl+M 计算 MD5；F5 刷新。\r\n\r\n"
        L"桌面端版本：" + std::wstring(SB_DESKTOP_VERSION) + L"\r\n本构建：v5 桌面原生终端工作台";
    SetWindowTextW(g_about_text, text.c_str());
    sb3::theme::attach(g_about_dlg);
    ui_bridge_attach_window(g_about_dlg);
    ui_bridge_set_id(g_about_dlg, "dlg.about");
    ShowWindow(g_about_dlg, SW_SHOW);
    UpdateWindow(g_about_dlg);
    g.note = L"关于：ssh-bridge v5 · 桌面原生壳 · 桌面 " + std::wstring(SB_DESKTOP_VERSION) + L" · 后端 " + ver;
    update_status();
    rebuild_state_json();
    SetForegroundWindow(g_about_dlg);
}

