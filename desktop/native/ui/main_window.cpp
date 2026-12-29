// main_window.cpp — 原生壳骨架 + AI 桥接（S12 桥接 + S13 壳先行）。
// 控件清单与语义 id：见 docs/S13-控件遍历-报告.md。
// 视觉口径：docs/v3-桌面事实卡.md（系统控件、YaHei UI 9pt、终端 #121212/#1E1E1E/Consolas 15px）。

#include "ui/main_window.h"

#include <commctrl.h>

#include <algorithm>
#include <cerrno>
#include <cmath>
#include <cstdarg>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <map>
#include <memory>
#include <set>
#include <string>
#include <vector>

#include "app/app_ids.h"
#include "bridge/win_ui_bridge.h"
#include "net/lan_scan.h"
#include "net/ws_log.h"
#include "ui/sb_theme.h"

#include "cJSON.h"
#include "desktop_version.h"

#include <commdlg.h>
#include <shlobj.h>
#include <winhttp.h>

// S58：网络设备页两行版式的第二行文本（「端口 · 来源」），按下标挂在列表项的 lParam 上。
// 定义必须在文件作用域：放进下面的匿名命名空间后，sb_theme.cpp 链接时会报 undefined
std::vector<std::wstring> g_dev_line2;
// S67b：通道列表第二行直接显示端点（串口 COM@baud / SSH user@host:port）
// 同样必须放文件作用域，供 sb_theme.cpp 自绘时读取
std::map<std::wstring, std::wstring> g_chan_endpoint;
// Agent 锁：held 时写入；刷新周期内解锁则从 map 清除（sb_theme / 右键 /state 共用）
std::map<std::wstring, std::wstring> g_chan_lock_host;
std::map<std::wstring, std::wstring> g_chan_lock_sid;
std::map<std::wstring, int64_t> g_chan_lock_left_ms;

namespace sb3 {
namespace ui {

int g_ctl_sel = 0;   // S76：当前分组窗口内的页签（0..2），供 /state 验证入口落点
int g_ctl_group = 0; // S76：0=控制 1=文件 2=网络
extern HWND g_ctl_dlg;
extern HWND g_sh_dlg;
void ctl_embed(HWND child, HWND parent);   // S76：面板隐藏创建后挂到窗口容器
void ctl_open_group(HWND owner, int group, int tab);
void ctl_show(int sel);

// S76 文件窗口：Share 面板的打开状态（定义在下方，state JSON 需要引用）
extern bool g_sh_open_busy;
extern int g_sh_open_ok, g_sh_open_fail, g_sh_open_shell;
extern std::wstring g_sh_open_path;

namespace {
#include "parts/main_state.inc"
#include "parts/main_file.inc"
#include "parts/main_term_render.inc"
#include "parts/main_shell.inc"
#include "parts/main_pane.inc"
#include "parts/main_service.inc"
#include "parts/main_dialogs_a.inc"
#include "parts/main_relay.inc"
#include "parts/main_board.inc"
#include "parts/main_serial_tray.inc"
#include "parts/main_widgets.inc"
}  // namespace

// 后端实际监听端口由 Supervisor 决定（配置缺省时 18081）；本机来源必须跟着它走，
// 否则包里没带 config 时会拿 18071 去探 18081，状态栏永远显示「不可达」。
void set_backend_port(int port) {
    if (port <= 0) return;
    kHosts[0].port = port;
    kHosts[0].label = L"本机 loopback · 127.0.0.1:" + std::to_wstring(port);
}

// S76：控制 / 文件 / 网络三个独立分组窗口（定义在后面，命令分发要先声明）

void attach(HWND hwnd, HINSTANCE inst) {
    g_main = hwnd;
    hosts_load();   // S89：桌面来源可配置（hosts.json），不再写死三行
    InitializeCriticalSection(&g_state_cs);
    parse_cli_uploads();
    {
        WNDCLASSEXW dc{};
        dc.cbSize = sizeof(dc);
        dc.style = CS_HREDRAW | CS_VREDRAW;
        dc.lpfnWndProc = chan_dlg_proc;
        dc.hInstance = inst;
        dc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
        dc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
        dc.lpszClassName = kChanDlgClass;
        RegisterClassExW(&dc);
    }
    {
        WNDCLASSEXW gc{};
        gc.cbSize = sizeof(gc);
        gc.style = CS_HREDRAW | CS_VREDRAW;
        gc.lpfnWndProc = gc_dlg_proc;
        gc.hInstance = inst;
        gc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
        gc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
        gc.lpszClassName = kGCfgDlgClass;
        RegisterClassExW(&gc);
    }
    {
        WNDCLASSEXW dc{};
        dc.cbSize = sizeof(dc);
        dc.style = CS_DBLCLKS;
        dc.lpfnWndProc = svc_proc;
        dc.hInstance = inst;
        dc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
        dc.lpszClassName = kSvcDlgClass;
        RegisterClassExW(&dc);
    }
    {
        WNDCLASSEXW mc{};
        mc.cbSize = sizeof(mc);
        mc.style = CS_DBLCLKS;
        mc.lpfnWndProc = macro_proc;
        mc.hInstance = inst;
        mc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
        mc.lpszClassName = kMacroDlgClass;
        RegisterClassExW(&mc);
    }
    {
        WNDCLASSEXW bc{};
        bc.cbSize = sizeof(bc);
        bc.style = CS_DBLCLKS;
        bc.lpfnWndProc = be_proc;
        bc.hInstance = inst;
        bc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
        bc.lpszClassName = kBeDlgClass;
        RegisterClassExW(&bc);
    }
    {
        WNDCLASSEXW qc{};
        qc.cbSize = sizeof(qc);
        qc.style = CS_DBLCLKS;
        qc.lpfnWndProc = seq_proc;
        qc.hInstance = inst;
        qc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
        qc.lpszClassName = kSeqDlgClass;
        RegisterClassExW(&qc);
    }
    build_menu(hwnd);
    {   // S39：监听/跟随沿用上次勾选（默认 监听开、跟随关）
        std::wstring ini = prefs_path();
        if (!ini.empty()) {
            g_watch_enabled = GetPrivateProfileIntW(L"watch", L"serial", 1, ini.c_str()) != 0;
            g_follow_enabled = GetPrivateProfileIntW(L"watch", L"follow", 0, ini.c_str()) != 0;
        }
        menu_sync_checks(hwnd);
    }
    build_children(hwnd, inst);
    layout(hwnd);
    update_status();
    {   // S43：主题（沿用上次选择），给全部控件挂自绘子类
        std::wstring ini = prefs_path();
        int ti = ini.empty() ? 0 : (int)GetPrivateProfileIntW(L"ui", L"theme", 0, ini.c_str());
        // S86：S85 的 ui_prefs.ini 没有 theme_table 标记；旧 11 项表里 theme=10 表示原生。
        // S89：又新增 4 套主题，原生索引从 15 后移到数组最后一项（19）。
        // 旧 11 项表的原生索引 10、S86 16 项表的原生索引 15，都要迁到新的尾项。
        int tt = ini.empty() ? 0 : (int)GetPrivateProfileIntW(L"ui", L"theme_table", 0, ini.c_str());
        int native_idx = sb3::theme::count() - 1;
        if ((tt == 0 || tt == 11) && ti == 10) ti = native_idx;
        if (tt == 16 && ti == 15) ti = native_idx;
        if (ti < 0 || ti >= sb3::theme::count()) ti = 0;
        sb3::theme::set_index(ti);
        sb3::theme::init(hwnd);
        theme_sync_menu(hwnd);
    }
    {   // S44/S92：分屏数量沿用上次选择（1 默认；2/3/4 时才建子窗格并重排）
        std::wstring ini = prefs_path();
        int pn = ini.empty() ? 1 : (int)GetPrivateProfileIntW(L"term", L"panes", 1, ini.c_str());
        if (pn != 2 && pn != 3 && pn != 4) pn = 1;
        bool lr = ini.empty() ? false
                             : GetPrivateProfileIntW(L"term", L"split_lr", 0, ini.c_str()) != 0;
        if (pn != 1) term_set_panes(pn, false, lr);
    }
    {   // S23：关窗行为沿用上次勾选；托盘图标常驻
        std::wstring ini = prefs_path();
        if (!ini.empty()) {
            // 默认点 X 隐藏到托盘。若 ini 曾为 0，一次性迁回 1（菜单仍可取消勾选）。
            if (GetPrivateProfileIntW(L"window", L"close_to_tray_v2", 0, ini.c_str()) == 0) {
                g_close_to_tray = true;
                WritePrivateProfileStringW(L"window", L"close_to_tray", L"1", ini.c_str());
                WritePrivateProfileStringW(L"window", L"close_to_tray_v2", L"1", ini.c_str());
            } else {
                g_close_to_tray =
                    GetPrivateProfileIntW(L"window", L"close_to_tray", 1, ini.c_str()) != 0;
            }
            g_status_show = GetPrivateProfileIntW(L"window", L"status_show", 1, ini.c_str()) != 0;
            // S63：光标闪烁默认 0（常亮），只有用户自己在视图菜单里打开才闪
            g_caret_blink = GetPrivateProfileIntW(L"view", L"caret_blink", 0, ini.c_str()) != 0;
        }
        menu_sync_checks(hwnd);
        layout(hwnd);   // S53：状态栏开关来自 ini，读完后按勾选态重排一次
        tray_add(hwnd);
        static std::vector<std::unique_ptr<MenuClick>> trayClicks;
        struct TV { const char* id; int cmd; const wchar_t* label; };
        // S52：与托盘菜单一一对应（9 条可点项），测试可逐条点
        // S53：补 4 条历史别名的兼容虚拟项（tray.show/hide/reconnect/disconnect），
        //      只进桥接虚拟表、不额外进托盘菜单，保证老脚本不 404
        TV tv[13] = {{"tray.open_web", CMD_TRAY_OPEN_WEB, L"打开网页"},
                    {"tray.open_ui", CMD_TRAY_SHOW, L"打开主界面"},
                    {"tray.open_mgr", CMD_TRAY_OPEN_MGR, L"打开管理器"},
                    {"tray.open_agent", CMD_TRAY_OPEN_AGENT, L"打开 Agent 接口"},
                    {"tray.issues", CMD_TRAY_ISSUES, L"Issues"},
                    {"tray.home", CMD_TRAY_HOME, L"主页"},
                    {"tray.autostart", CMD_TRAY_AUTOSTART, L"开机自启"},
                    {"tray.upgrade", CMD_TRAY_UPGRADE, L"升级"},
                    {"tray.exit", CMD_TRAY_EXIT, L"退出"},
                    {"tray.show", CMD_TRAY_SHOW, L"显示主窗口（旧别名）"},
                    {"tray.hide", CMD_TRAY_HIDE, L"隐藏到托盘（旧别名）"},
                    {"tray.reconnect", CMD_VIEW_RECONNECT, L"重连当前通道（旧别名）"},
                    {"tray.disconnect", CMD_VIEW_DISCONNECT, L"断开当前通道（旧别名）"}};
        for (int i = 0; i < 13; ++i) {
            RECT z = {0, 0, 0, 0};
            std::string nm = to_utf8(tv[i].label);
            trayClicks.emplace_back(new MenuClick{hwnd, (UINT)tv[i].cmd});
            ui_bridge_add_virtual_ex(tv[i].id, "menu", nm.c_str(), z, TRUE, nm.c_str(),
                                     on_menu_virtual_click, nullptr, trayClicks.back().get());
        }
    }
    start_ports_fetch(hwnd, g.host_sel);   // S24：开局枚举一次串口
    SetTimer(hwnd, kTimerState, 200, nullptr);
    rebuild_state_json();
    {
        std::wstring tip_ch = term_focus_chan();
        tray_tip(hwnd, L"EADK SSH 桥" + (tip_ch.empty() ? std::wstring() : (L" · " + tip_ch)));
    }
}

// S60：会话头右侧按钮带（板卡自定义动作按钮 + 固定 4 个快捷按钮）的排版计划。
// 先算宽度、再摆控件：同一份计划既用来给编码/复选组让位，也用来决定这次摆几个。
// S92：未勾选「启用」的按钮也进条带（灰显），避免「配了却看不见」；点灰钮会提示去勾选启用。
struct ActPlan {
    std::vector<int> wid;       // 每个按钮宽度（逻辑像素；含未启用）
    std::vector<size_t> src;    // 对应 g_act_items 下标
    int n_show = 0;             // 这次放得下的自定义按钮数
    int show_fixed = 0;         // 固定 4 个是否并列
    int block = 0;              // 自定义按钮块宽（含内部 gap）
    int fixed_need = 0;         // 固定 4 个的宽度
    int more = 0;               // S64：项没排完 → 最后一位换成「更多 ▾」
    int wid_more = 0;           // S64：「更多 ▾」按钮宽度
};
ActPlan actbar_plan(int term_w) {
    ActPlan p;
    int dpi = g.dpi;
    int bgap = MulDiv(6, dpi, 96);
    int minleft = MulDiv(170, dpi, 96);      // 标题至少留 170
    int avail = term_w - MulDiv(8, dpi, 96);
    for (size_t i = 0; i < g_act_items.size(); ++i) {
        int txtw = (int)g_act_items[i].label.size();
        int w = MulDiv(24 + txtw * 13, dpi, 96);
        if (w < MulDiv(56, dpi, 96)) w = MulDiv(56, dpi, 96);
        if (w > MulDiv(148, dpi, 96)) w = MulDiv(148, dpi, 96);
        p.wid.push_back(w);
        p.src.push_back(i);
    }
    int used = 0;
    for (int k = 0; k < (int)p.wid.size() && k < kActBarMax; ++k) {
        if (avail - used - p.wid[(size_t)k] < minleft) break;
        used += p.wid[(size_t)k] + bgap;
        p.n_show++;
    }
    for (int k = 0; k < p.n_show; ++k) p.block += p.wid[(size_t)k] + (k ? bgap : 0);
    // S64：项超过这一排放得下的数量时，最后一位让给「更多 ▾」，点开列出剩下的。
    if ((int)p.wid.size() > p.n_show) {
        p.more = 1;
        p.wid_more = MulDiv(88, dpi, 96);
        if (p.n_show > 0) --p.n_show;   // 让出最后一位放「更多 ▾」（宽窗也得让）
        while (p.n_show > 0) {
            int need = 0;
            for (int k = 0; k < p.n_show; ++k) need += p.wid[(size_t)k] + bgap;
            if (need + p.wid_more <= avail - minleft) break;
            --p.n_show;
        }
        p.block = 0;
        for (int k = 0; k < p.n_show; ++k) p.block += p.wid[(size_t)k] + (k ? bgap : 0);
        if (p.block) p.block += bgap;
        p.block += p.wid_more;
    }
    p.fixed_need = 0;
    // S63c：会话头顶部原来还并排「电源 / 复位 / 串口 / 网口」4 个固定快捷按钮 ——
    //       用户明确说「始终不知道是用来干嘛的」，已撤掉；这里恒不占位，
    //       右侧只剩「板卡按钮编辑器…」里配的自定义动作按钮（那批是真下发 /action 的）。
    p.show_fixed = false;
    return p;
}
int actbar_band(const ActPlan& p, int dpi) {
    int band = p.block;
    if (p.show_fixed) band += (band ? MulDiv(6, dpi, 96) : 0) + p.fixed_need;
    return band;
}

// S64：按钮超过一排的容纳量时，「更多 ▾」点开列出这一排没排上的那些。
//      菜单项 id = IDC_ACT_MORE_ITEM + g_act_items 下标，点哪条就跑哪条（和按钮同一条 actbar_run）。
//      点哪条就跑哪条（和按钮同一条 actbar_run）。
// S64b：原先用系统 TrackPopupMenu —— 在自绘深色界面上会弹一块白色系统菜单、
//        而且主窗不是前台时它会立刻返回 0（菜单「一闪就没」，实测点完没反应）。
//        改成自绘的弹出列表：颜色跟主题一致、非模态不阻塞消息循环、点外面 / Esc 自动收。
int g_more_hover = -1;
int g_more_rowh = 26;
std::vector<size_t> g_more_items;   // 指向 g_act_items 的下标

int more_row_at(int cy) {
    if (!g_more || cy < 2) return -1;
    int rh = MulDiv(g_more_rowh, g.dpi, 96);
    int idx = (cy - 2) / (rh > 0 ? rh : 1);
    if (idx < 0 || idx >= (int)g_more_items.size()) return -1;
    return idx;
}

void more_pick(HWND owner, int idx) {
    if (idx < 0 || idx >= (int)g_more_items.size()) return;
    size_t k = g_more_items[(size_t)idx];
    if (k >= g_act_items.size()) return;
    if (!g_act_items[k].en) {
        actbar_more_close();
        g.note = L"「" + g_act_items[k].label + L"」未启用，请在板卡按钮编辑器勾选「启用该按钮」后保存";
        update_status();
        return;
    }
    std::string id = g_act_items[k].id;
    actbar_more_close();
    if (owner) SetForegroundWindow(owner);
    actbar_run(owner, g_act_chan, from_utf8(id), chan_is_ssh(g_act_type) ? 1 : 0);
    ui_bridge_log("actbar more click %s chan=%s", id.c_str(), to_utf8(g_act_chan).c_str());
}

LRESULT CALLBACK more_proc(HWND h, UINT m, WPARAM w, LPARAM l) {
    switch (m) {
    case WM_ERASEBKGND:
        return 1;
    case WM_PAINT: {
        PAINTSTRUCT ps{};
        HDC dc = BeginPaint(h, &ps);
        RECT rc;
        GetClientRect(h, &rc);
        HBRUSH bg = CreateSolidBrush(RGB(16, 22, 30));
        FillRect(dc, &rc, bg);
        DeleteObject(bg);
        int dpi = g.dpi;
        int rh = MulDiv(g_more_rowh, dpi, 96);
        int pad = MulDiv(12, dpi, 96);
        HPEN pen = CreatePen(PS_SOLID, 1, RGB(56, 78, 104));
        HGDIOBJ op = SelectObject(dc, pen);
        HGDIOBJ ob = SelectObject(dc, GetStockObject(NULL_BRUSH));
        Rectangle(dc, 0, 0, rc.right, rc.bottom);
        SelectObject(dc, op);
        SelectObject(dc, ob);
        DeleteObject(pen);
        SetBkMode(dc, TRANSPARENT);
        for (size_t i = 0; i < g_more_items.size(); ++i) {
            RECT rr = {1, 2 + rh * (int)i, rc.right - 1, 2 + rh * (int)(i + 1)};
            size_t ak = g_more_items[i];
            bool on = ak < g_act_items.size() && g_act_items[ak].en;
            if ((int)i == g_more_hover && on) {
                HBRUSH hb = CreateSolidBrush(RGB(30, 58, 95));
                FillRect(dc, &rr, hb);
                DeleteObject(hb);
            }
            SetTextColor(dc, on ? RGB(226, 232, 240) : RGB(110, 120, 135));
            RECT tr = rr;
            tr.left += pad;
            DrawTextW(dc, g_act_items[ak].label.c_str(), -1, &tr,
                      DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS);
        }
        EndPaint(h, &ps);
        return 0;
    }
    case WM_MOUSEMOVE: {
        int cy = (int)(short)HIWORD(l);
        int idx = more_row_at(cy);
        if (idx != g_more_hover) {
            g_more_hover = idx;
            InvalidateRect(h, nullptr, FALSE);
        }
        TRACKMOUSEEVENT tme{sizeof(tme), TME_LEAVE, h, 0};
        TrackMouseEvent(&tme);
        return 0;
    }
    case WM_MOUSELEAVE:
        if (g_more_hover != -1) {
            g_more_hover = -1;
            InvalidateRect(h, nullptr, FALSE);
        }
        return 0;
    case WM_LBUTTONDOWN: {
        int idx = more_row_at((int)(short)HIWORD(l));
        if (idx >= 0)
            more_pick(g_main ? g_main : GetWindow(h, GW_OWNER), idx);
        else
            actbar_more_close();
        return 0;
    }
    case WM_KEYDOWN:
        if (w == VK_ESCAPE) {
            actbar_more_close();
            return 0;
        }
        break;
    case WM_ACTIVATE:
        if (LOWORD(w) == WA_INACTIVE) actbar_more_close();
        return 0;
    case WM_DESTROY:
        g_more = nullptr;
        g_more_hover = -1;
        g_more_items.clear();
        return 0;
    }
    return DefWindowProcW(h, m, w, l);
}

void actbar_more_menu(HWND hwnd) {
    if (g_more) {   // 再点一次 = 收起（当成开关）
        actbar_more_close();
        return;
    }
    // 与 layout 同一口径：可用宽要先扣掉编码下拉带宽，否则「更多」判定和屏上按钮不一致。
    int enc_band = (g_enc && IsWindowVisible(g_enc)) ? MulDiv(90, g.dpi, 96) : 0;
    ActPlan plan = actbar_plan(term_client_w() - enc_band);
    g_more_items.clear();
    // n_show = 条带里排上的数量；剩下的进「更多」（含未启用，灰显）。
    for (size_t i = (size_t)plan.n_show; i < plan.src.size(); ++i)
        g_more_items.push_back(plan.src[i]);
    if (g_more_items.empty()) {
        g.note = L"板卡按钮：没有更多可显示的了";
        update_status();
        return;
    }
    static bool reg = false;
    if (!reg) {
        WNDCLASSEXW wc{};
        wc.cbSize = sizeof(wc);
        wc.style = CS_DROPSHADOW;
        wc.lpfnWndProc = more_proc;
        wc.hInstance = GetModuleHandleW(nullptr);
        wc.hCursor = LoadCursorW(nullptr, IDC_ARROW);
        wc.lpszClassName = L"SshBridgeActMore";
        RegisterClassExW(&wc);
        reg = true;
    }
    int dpi = g.dpi;
    int rh = MulDiv(g_more_rowh, dpi, 96);
    int pad = MulDiv(12, dpi, 96);
    int ww = MulDiv(132, dpi, 96);
    HDC dc = GetDC(hwnd);
    HGDIOBJ oldf = SelectObject(dc, g_font);
    for (size_t i = 0; i < g_more_items.size(); ++i) {
        SIZE sz{};
        const std::wstring& lb = g_act_items[g_more_items[i]].label;
        GetTextExtentPoint32W(dc, lb.c_str(), (int)lb.size(), &sz);
        if (sz.cx + pad * 2 + 4 > ww) ww = sz.cx + pad * 2 + 4;
    }
    SelectObject(dc, oldf);
    ReleaseDC(hwnd, dc);
    int wmax = MulDiv(300, dpi, 96);
    if (ww > wmax) ww = wmax;
    int hh = rh * (int)g_more_items.size() + 4;
    RECT br{};
    HWND btn = (g_act_more_slot >= 0 && g_act_more_slot < kActBarMax) ? g_act[g_act_more_slot] : nullptr;
    if (btn && IsWindowVisible(btn))
        GetWindowRect(btn, &br);
    else if (g_act_take > 0 && g_act[g_act_take - 1] && IsWindowVisible(g_act[g_act_take - 1]))
        GetWindowRect(g_act[g_act_take - 1], &br);
    else if (g_enc && IsWindowVisible(g_enc))
        GetWindowRect(g_enc, &br);
    else
        GetWindowRect(hwnd, &br);
    int x = br.left;
    int y = br.bottom + 2;
    HMONITOR mon = MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST);
    MONITORINFO mi{};
    mi.cbSize = sizeof(mi);
    if (GetMonitorInfoW(mon, &mi)) {
        if (y + hh > mi.rcWork.bottom - 4) y = br.top - hh - 2;
        if (x + ww > mi.rcWork.right - 4) x = mi.rcWork.right - 4 - ww;
        if (x < mi.rcWork.left + 4) x = mi.rcWork.left + 4;
        if (y < mi.rcWork.top + 4) y = mi.rcWork.top + 4;
    }
    g_more = CreateWindowExW(WS_EX_TOOLWINDOW | WS_EX_TOPMOST, L"SshBridgeActMore", L"", WS_POPUP, x,
                             y, ww, hh, hwnd, nullptr, GetModuleHandleW(nullptr), nullptr);
    if (!g_more) return;
    SendMessageW(g_more, WM_SETFONT, (WPARAM)g_font, TRUE);
    ShowWindow(g_more, SW_SHOW);
    SetForegroundWindow(g_more);
    ui_bridge_log("actbar more open n=%d slot=%d", (int)g_more_items.size(), g_act_more_slot);
}

// S84：切页先给一句当前页的真实操作提示，避免状态栏停留在上一页的“共享根目录已刷新”。
static std::wstring tab_tip_text(int t) {
    if (t == 1) return L"文件页 · 双击目录进入；Backspace / ↑ 返回上级；⟳ 刷新；右键上传/下载/新建/删除";
    if (t == 2) return L"网络设备页 · 选择扫描范围后点「扫描」发现局域网主机；双击设备可建通道";
    return L"通道页 · 双击通道切换；右键名称/编辑/删除/分屏/绑定";
}

void layout(HWND hwnd) {
    RECT rc;
    GetClientRect(hwnd, &rc);
    int dpi = g.dpi;
    g_dbg_cw = (int)rc.right;
    g_dbg_ch = (int)rc.bottom;
    int gap = MulDiv(8, dpi, 96);
    // S56：快捷按钮并进菜单条同一行。原来「菜单条 + 工具条」两行吃掉 52px 高，
    // 会话区只有 80%；合并后头部只占一行，会话区高度回到 85% 以上。
    int btn_h = MulDiv(22, dpi, 96);
    int btn_w = MulDiv(48, dpi, 96);
    int btn_gap = MulDiv(4, dpi, 96);
    // S43：客户端内自绘菜单条占顶部，其余内容整体下移
    int ms_h = g_mstrip ? mstrip_h() : 0;
    if (g_mstrip) {
        // S56：菜单条压到同级最底层，并开 WS_CLIPSIBLINGS（见创建处），
        // 否则它整条自绘会把同排的快捷按钮一起盖掉（实测按钮可见但看不见）。
        SetWindowPos(g_mstrip, HWND_BOTTOM, 0, 0, rc.right, ms_h,
                     SWP_NOACTIVATE | SWP_NOOWNERZORDER);
        // S60b：宽度变了必须把自绘菜单条整条刷一遍 —— 它按旧宽度画的分隔线/背景
        //       会留在按钮之间的缝隙里，窄窗下表现为「按钮边上一根歪竖线」。
        static int last_ms_w = -1;
        if ((int)rc.right != last_ms_w) {
            last_ms_w = (int)rc.right;
            RedrawWindow(g_mstrip, nullptr, nullptr, RDW_INVALIDATE | RDW_UPDATENOW);
        }
    }
    int menu_w = 0;
    if (g_mstrip) {
        HDC mdc = GetDC(g_mstrip);
        if (mdc) {
            for (int i = 0; i < 4; ++i) menu_w += mstrip_tw(mdc, i);
            ReleaseDC(g_mstrip, mdc);
        }
    }
    int qx = menu_w + MulDiv(12, dpi, 96);
    // S81：把「文件 / 转发 / 隧道 / 继电器 / 配置」这几个常用工具直接铺到菜单条右侧；
    //      新建排最前，窗口越宽再依次补刷新 / 重连 / 断开 / 清屏。不再显示快捷键说明文字。
    int search_w = MulDiv(210, dpi, 96);
    int search_min = MulDiv(120, dpi, 96);
    int quick_right = rc.right - gap - search_min - MulDiv(8, dpi, 96);
    for (int i = 0; i < 5; ++i)
        if (g_svc[i]) ShowWindow(g_svc[i], SW_HIDE);
    for (int i = 0; i < 5; ++i)
        if (g_btn[i]) ShowWindow(g_btn[i], SW_HIDE);
    struct TopQuick { HWND h; const wchar_t* text; };
    const TopQuick quick[] = {
        {g_btn[0], L"新建"},
        {g_svc[0], L"共享"},
        {g_svc[1], L"转发"},
        {g_svc[2], L"隧道"},
        {g_svc[3], L"继电器"},
        {g_svc[4], L"配置"},
        {g_btn[1], L"刷新"},
        {g_btn[2], L"重连"},
        {g_btn[3], L"断开"},
        {g_btn[4], L"清屏"},
    };
    int btn_n = 0;
    int bx0 = qx;
    for (const auto& q : quick) {
        if (!q.h) continue;
        int x = bx0 + btn_n * (btn_w + btn_gap);
        if (x + btn_w > quick_right) break;
        SetWindowTextW(q.h, q.text);
        MoveWindow(q.h, x, (ms_h - btn_h) / 2, btn_w, btn_h, TRUE);
        ShowWindow(q.h, SW_SHOWNA);
        ++btn_n;
    }

    int sb_h = 0;
    if (g_status_show) {
        // S59：状态栏只在尺寸真的变了才重算分栏 + 重排（MoveWindow 也不带重绘）。
        //      原来每次 layout 都发 WM_SIZE + MoveWindow(TRUE)，等于整条状态栏先擦后画一次，
        //      5 秒列表轮询、切页签都能看见它闪一下。
        static int last_sb_w = -1, last_sb_y = -1, last_sb_h = -1;
        if ((int)rc.right != last_sb_w) {
            SendMessageW(g_status, WM_SIZE, 0, 0);
            last_sb_w = (int)rc.right;
        }
        RECT sr{};
        GetWindowRect(g_status, &sr);
        sb_h = sr.bottom - sr.top;
        if (sb_h <= 0) sb_h = MulDiv(22, dpi, 96);
        int sb_y = (int)rc.bottom - sb_h;
        if ((int)rc.right != last_sb_w || sb_y != last_sb_y || sb_h != last_sb_h) {
            last_sb_y = sb_y;
            last_sb_h = sb_h;
            MoveWindow(g_status, 0, sb_y, rc.right, sb_h, FALSE);
            // S60b：状态栏搬家后系统控件不会自己补一次绘制 —— 只 MoveWindow(FALSE)
            //      会在新位置留一条空白条（820 窄窗实测整条状态栏「黑掉」，等 5s 轮询
            //      才回来，肉眼看就是闪一下/晚一拍）。尺寸真变时同步补一帧，
            //      既不闪也不留白。
            if (g_status) {
                InvalidateRect(g_status, nullptr, FALSE);
                UpdateWindow(g_status);
            }
        }
        ShowWindow(g_status, SW_SHOWNA);
    } else {
        // S53：视图菜单取消勾选后整条让出高度，下面 body_h 自动补上（不留空白条）
        ShowWindow(g_status, SW_HIDE);
    }

    // S45：窄窗时搜索框会压到工具按钮上；按剩余空间收缩，剩余不足最小宽度就整块收起。
    int toolbar_end = bx0 + btn_n * (btn_w + btn_gap);
    int search_room = rc.right - gap - toolbar_end - MulDiv(8, dpi, 96);
    bool search_show = g_search && search_room >= search_min;
    if (search_show && search_w > search_room) search_w = search_room;
    int search_x = search_show ? (rc.right - gap - search_w) : rc.right - gap;
    // S81：快捷键说明文字不再占菜单条；常用工具已经直接铺在这一排。
    if (g_hint) ShowWindow(g_hint, SW_HIDE);
    if (search_show) {
        MoveWindow(g_search, search_x, (ms_h - btn_h) / 2 + MulDiv(1, dpi, 96), search_w, btn_h,
                   TRUE);
        ShowWindow(g_search, SW_SHOWNA);
    } else {
        ShowWindow(g_search, SW_HIDE);
    }

    int top = ms_h + MulDiv(2, dpi, 96);   // S56：单行头部（菜单 + 快捷按钮同一排）
    g_dbg_top = top;
    g_dbg_sb = sb_h;
    // S58：占比按「整窗尺寸」算（含系统边框），和 S56/S57 的报告口径一致。
    //      窗口缩小时先保会话区：高度不够就自动收状态栏，宽度不够就继续收左栏。
    RECT wr{};
    GetWindowRect(hwnd, &wr);
    int win_w = (int)(wr.right - wr.left);
    int win_h = (int)(wr.bottom - wr.top);
    int need_w = (win_w * 85) / 100;
    int need_h = (win_h * 85) / 100;
    int body_h = rc.bottom - sb_h - top;
    if (sb_h > 0 && body_h < need_h) {
        ShowWindow(g_status, SW_HIDE);
        sb_h = 0;
        body_h = rc.bottom - top;
    }
    // S71：左栏从 12.7% 调到 14%，让「通道 / 文件 / 网络」三个两字页签在 1280 宽下
    // 完整显示；会话区仍 ≥85%（由下面 allowed_x 再兜一次）。1024 宽下不再固定 246。
    int left_w = (rc.right * 140) / 1000;
    if (left_w < MulDiv(96, dpi, 96)) left_w = MulDiv(96, dpi, 96);
    if (left_w > MulDiv(244, dpi, 96)) left_w = MulDiv(244, dpi, 96);
    // S79：窄窗不再自动收起左栏。客户区 804 时左栏仍能留出约 93px，
    //      足够显示通道名前几个字符；只有用户手动「收起」才进入窄轨。
    //      保留 auto_left 字段并恒为 false，兼容旧脚本对 /state 的字段检查。
    int fsz = MulDiv(22, dpi, 96);
    // S82：收起窄轨宽度就是折叠按钮本身的 22px，刚好放得下按钮，不再保留通道列表。
    int rail_w = fsz;
    bool compact_left = (rc.right < MulDiv(1080, dpi, 96));
    g_dbg_compact = compact_left ? 1 : 0;
    bool collapse = g.left_collapsed;
    // S88b：页签不再用硬编码阈值判断。等页签实际宽度排好后，由 tab_items_fit()
    //      检查三项是否全部落在客户区内；能容纳完整三字就保持完整，只有放不下
    //      才切换单字。
    // S58：只在「当前不够 85%」时把左栏往下收，收到窗口宽度的 10% 为止
    //      （593 宽时约 58，名字显示不全靠悬停提示兜），绝不为了凑比例无谓压窄。
    {
        int gap_term = MulDiv(6, dpi, 96);
        int allowed_x = (int)rc.right - need_w;             // 会话区左边界最大可到哪
        int left_floor = (int)rc.right / 10;
        int term_x = gap + (collapse ? rail_w : left_w) + gap_term;
        if (!collapse && term_x > allowed_x) {
            left_w -= (term_x - allowed_x);
            if (left_w < left_floor) left_w = left_floor;
        }
    }
    auto place_collapse = [&](bool collapsed, int expanded_x) {
        if (!g_btn[5]) return;
        int fsz = MulDiv(22, dpi, 96);
        SetWindowTextW(g_btn[5], collapsed ? L"›" : L"‹");
        // S82：收起态按钮贴客户区左边，按钮自身就是整条窄轨；展开态仍按页签右边界摆放。
        int x = collapsed ? 0 : expanded_x;
        SetWindowPos(g_btn[5], HWND_TOP, x, top + MulDiv(2, dpi, 96), fsz, fsz,
                     SWP_NOACTIVATE | SWP_SHOWWINDOW);
        // S78：按钮在窄窗/收起态也保留；显式重挂主题并补一帧，避免主题切换后
        //      按钮还沿用旧的系统按钮底色（用户实测「不跟随主题」）。
        sb3::theme::attach(g_btn[5]);
        InvalidateRect(g_btn[5], nullptr, TRUE);
    };
    if (collapse) {
        ShowWindow(g_tab, SW_HIDE);
        for (int i = 1; i < 3; ++i) ShowWindow(g_list[i], SW_HIDE);
        for (HWND w : {g_dev_range, g_dev_scan, g_dev_count_lbl})
            if (w) ShowWindow(w, SW_HIDE);
        place_collapse(true, 0);
        // S83：收起态仍保留通道列表，宽度就是 22px 窄轨；隐藏表头和滚动条，
        //      只靠 20px 列宽自然裁出通道名前 1～2 个字符。列表仍可点选切换通道。
        if (g_list[0]) {
            int rail_top = top + fsz + MulDiv(6, dpi, 96);
            int rail_h = body_h - (fsz + MulDiv(6, dpi, 96));
            if (rail_h < 0) rail_h = 0;
            SetPropW(g_list[0], L"SB78Rail", (HANDLE)1);
            // S83：22px 轨不要表头占一行；仅隐藏子窗口不够，Listview 仍会留出
            //      表头高度的空白/残字，这里直接切 LVS_NOCOLUMNHEADER 重排。
            LONG_PTR lvStyle = GetWindowLongPtrW(g_list[0], GWL_STYLE);
            if (!(lvStyle & LVS_NOCOLUMNHEADER)) {
                SetWindowLongPtrW(g_list[0], GWL_STYLE, lvStyle | LVS_NOCOLUMNHEADER);
                SetWindowPos(g_list[0], nullptr, 0, 0, 0, 0,
                             SWP_NOMOVE | SWP_NOSIZE | SWP_FRAMECHANGED);
            }
            MoveWindow(g_list[0], 0, rail_top, rail_w, rail_h, TRUE);
            ShowWindow(g_list[0], SW_SHOWNA);
            ShowScrollBar(g_list[0], SB_VERT, FALSE);
            RECT lrc{};
            GetClientRect(g_list[0], &lrc);
            int w0 = lrc.right - MulDiv(2, dpi, 96);
            if (w0 < MulDiv(18, dpi, 96)) w0 = MulDiv(18, dpi, 96);
            SendMessageW(g_list[0], LVM_SETCOLUMNWIDTH, 0, (LPARAM)w0);
            // 22px 里不要表头；通道列表本身仍参与统计、选中和右键。
            if (HWND hdr0 = (HWND)SendMessageW(g_list[0], LVM_GETHEADER, 0, 0))
                ShowWindow(hdr0, SW_HIDE);
            SendMessageW(g_list[0], LVM_SCROLL, -MulDiv(4000, dpi, 96), 0);
            InvalidateRect(g_list[0], nullptr, FALSE);
            UpdateWindow(g_list[0]);
        }
    } else {
        if (g_list[0]) RemovePropW(g_list[0], L"SB78Rail");
        if (g_list[0]) {
            LONG_PTR lvStyle = GetWindowLongPtrW(g_list[0], GWL_STYLE);
            if (lvStyle & LVS_NOCOLUMNHEADER) {
                SetWindowLongPtrW(g_list[0], GWL_STYLE, lvStyle & ~LVS_NOCOLUMNHEADER);
                SetWindowPos(g_list[0], nullptr, 0, 0, 0, 0,
                             SWP_NOMOVE | SWP_NOSIZE | SWP_FRAMECHANGED);
            }
            ShowScrollBar(g_list[0], SB_VERT, TRUE);
            if (HWND hdr0 = (HWND)SendMessageW(g_list[0], LVM_GETHEADER, 0, 0))
                ShowWindow(hdr0, SW_SHOWNA);
        }
        ShowWindow(g_tab, SW_SHOWNA);
        // S79：页签条右侧给「‹」让位，按钮不再盖住「网络」页签。
        int tab_w = left_w - fsz - MulDiv(4, dpi, 96);
        if (tab_w < MulDiv(56, dpi, 96)) tab_w = MulDiv(56, dpi, 96);
        static int last_tab_x = -1, last_tab_y = -1, last_tab_w = -1, last_tab_h = -1;
        bool tab_geo_changed = (gap != last_tab_x || top != last_tab_y ||
                                tab_w != last_tab_w || body_h != last_tab_h);
        MoveWindow(g_tab, gap, top, tab_w, body_h, FALSE);
        if (tab_geo_changed) {
            last_tab_x = gap;
            last_tab_y = top;
            last_tab_w = tab_w;
            last_tab_h = body_h;
            // 自绘页签会整块填背景，不需要 RDW_ERASE；只把客户区标脏并同步补一帧。
            InvalidateRect(g_tab, nullptr, FALSE);
            UpdateWindow(g_tab);
        }
        // S88b/N-18：宽度变了就按实际客户区重选档位（完整 → 小字号两字 → 单字），
        //      宽度没变不重复尝试，避免每个 layout 都在档位间来回切。
        if (g_tab && !g_tab_applying) {
            static int last_tab_measure_w = -1;
            if (!g_tab_style_init || tab_w != last_tab_measure_w) {
                tab_autofit();
                last_tab_measure_w = tab_w;
            }
        }
        // S76：收起按钮放在「通道 / 文件 / 网络」页签条右端，像网页版侧栏的 ‹。
        // S80：按页签实际右边界再留 4px 放按钮，避免 700 宽时按钮压住第三个「网」页签。
        place_collapse(false, gap + tab_w + MulDiv(4, dpi, 96));
        int header = MulDiv(26, dpi, 96);
        int cx = gap + MulDiv(4, dpi, 96);
        int cy = top + header;
        int cw = left_w - MulDiv(8, dpi, 96);
        int chh = body_h - header - MulDiv(4, dpi, 96);
        if (chh < 0) chh = 0;

        // 通道页顶部：主机来源下拉（默认本机 loopback），列表整体下移
        int page_top = cy;
        if (g.tab == 0 && chh > MulDiv(80, dpi, 96)) {
            int host_h = MulDiv(24, dpi, 96);
            MoveWindow(g_host, cx, cy + MulDiv(2, dpi, 96), cw, host_h, TRUE);
            // S56：页签是个大子窗口，下拉框必须显式抬到它上面——否则被整块页签盖住，
            // 实测左栏出现一段「空白」，主机来源下拉完全看不见（/ui-tree 里却报 visible=true）
            SetWindowPos(g_host, HWND_TOP, 0, 0, 0, 0,
                         SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
            ShowWindow(g_host, SW_SHOWNA);
            page_top = cy + host_h + MulDiv(6, dpi, 96);
        } else {
            ShowWindow(g_host, SW_HIDE);
        }
        // S76：网络页顶部扫描条（范围 + 扫描 + 结果），列表整体下移
        if (g.tab == 2 && chh > MulDiv(100, dpi, 96)) {
            int sh = MulDiv(24, dpi, 96);
            int bw = MulDiv(52, dpi, 96);
            int gap2 = MulDiv(4, dpi, 96);
            int rw = cw - bw - gap2;
            if (rw < MulDiv(52, dpi, 96)) rw = MulDiv(52, dpi, 96);
            MoveWindow(g_dev_range, cx, cy + MulDiv(2, dpi, 96), rw, sh, TRUE);
            MoveWindow(g_dev_scan, cx + rw + gap2, cy + MulDiv(2, dpi, 96), bw, sh, TRUE);
            MoveWindow(g_dev_count_lbl, cx, cy + sh + MulDiv(4, dpi, 96), cw,
                       MulDiv(18, dpi, 96), TRUE);
            for (HWND w : {g_dev_range, g_dev_scan, g_dev_count_lbl}) {
                if (!w) continue;
                SetWindowPos(w, HWND_TOP, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
                ShowWindow(w, SW_SHOWNA);
            }
            page_top = cy + sh + MulDiv(26, dpi, 96);
        } else {
            for (HWND w : {g_dev_range, g_dev_scan, g_dev_count_lbl})
                if (w) ShowWindow(w, SW_HIDE);
        }
        // 文件页顶部：路径栏 + 返回上级 + 刷新。左栏很窄，路径独占一行，
        // 两个 22px 图标按钮贴右，避免用户只能靠 Backspace / 右键找目录。
        if (g.tab == 1) {
            int bar_h = MulDiv(22, dpi, 96);
            int bsz = MulDiv(22, dpi, 96);
            int bgap = MulDiv(2, dpi, 96);
            int crumb_w = cw - bsz * 2 - bgap * 2;
            if (crumb_w < MulDiv(48, dpi, 96)) crumb_w = MulDiv(48, dpi, 96);
            MoveWindow(g_file_crumb, cx, cy + MulDiv(1, dpi, 96), crumb_w, bar_h, TRUE);
            MoveWindow(g_file_up, cx + crumb_w + bgap, cy + MulDiv(1, dpi, 96), bsz, bar_h, TRUE);
            MoveWindow(g_file_refresh, cx + crumb_w + bgap + bsz + bgap, cy + MulDiv(1, dpi, 96),
                       bsz, bar_h, TRUE);
            for (HWND w : {g_file_crumb, g_file_up, g_file_refresh}) {
                if (!w) continue;
                SetWindowPos(w, HWND_TOP, 0, 0, 0, 0, SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
                ShowWindow(w, SW_SHOWNA);
            }
            update_file_path_ui();
            page_top = cy + bar_h + MulDiv(4, dpi, 96);
        } else {
            for (HWND w : {g_file_crumb, g_file_up, g_file_refresh})
                if (w) ShowWindow(w, SW_HIDE);
        }
        // 文件页顶部：新建文件夹名字输入（只在展开且输入态时出现，列表下移）
        if (g.tab == 1 && g.mkdir_open && chh > MulDiv(80, dpi, 96)) {
            int eh = MulDiv(24, dpi, 96);
            // N-20：输入框原先是「列表宽度」（1280 宽时只有 154px），长文件名必然只剩尾巴。
            //       改成临时输入条：按内容放宽到 360px（不越出窗口），名字长也看得见开头。
            int ew = cw;
            int wmax = MulDiv(360, dpi, 96);
            if (ew < wmax) ew = wmax;
            int room = (int)rc.right - cx - MulDiv(8, dpi, 96);
            if (ew > room) ew = room;
            if (ew < cw) ew = cw;
            MoveWindow(g_fname, cx, page_top + MulDiv(2, dpi, 96), ew, eh, TRUE);
            ShowWindow(g_fname, SW_SHOWNA);
            page_top += eh + MulDiv(6, dpi, 96);
        } else {
            ShowWindow(g_fname, SW_HIDE);
        }
        int list_h = chh - (page_top - cy);
        if (list_h < 0) list_h = 0;
        for (int i = 0; i < 3; ++i) {
            bool vis = (i == g.tab);
            // S59：不可见的页不要重绘（原来三张列表每次都整块擦+重画，
            //      切换/收放左栏时肉眼就是一片闪白）
            MoveWindow(g_list[i], cx, page_top, cw, list_h, vis);
            ShowWindow(g_list[i], vis ? SW_SHOWNA : SW_HIDE);
            if (vis) {
                // 页签是覆盖整栏的原生 TabControl；列表必须显式抬到它上面，
                // 否则切页/空态重绘后会被页签背景盖住，剩下一排空白行。
                SetWindowPos(g_list[i], HWND_TOP, 0, 0, 0, 0,
                             SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
            }
            if (!vis) continue;
            // S45：表头是列表的子窗口，改窗口尺寸后不主动重绘会留一条空白
            // （实测 1100/960 宽时“通道/类型/状态”整行消失，重绘一次就回来）
            HWND hdr = (HWND)SendMessageW(g_list[i], LVM_GETHEADER, 0, 0);
            // S49：改成同步重绘（RDW_UPDATENOW），否则 1366 宽下偶发“表头整行空白”，
            // 调整尺寸后立刻截图就会拍到那一帧
            // S59：去掉 RDW_ERASE —— 表头自己会填背景（header_sub 的 WM_ERASEBKGND 返回 1），
            //      让系统先擦一遍只会多闪一次
            if (hdr) {
                RedrawWindow(hdr, nullptr, nullptr,
                             RDW_INVALIDATE | RDW_UPDATENOW | RDW_ALLCHILDREN);
                // S53：状态栏显隐会触发整窗重排，实测截图会拍到「表头整行空白」的一帧，
                // 这里同步把表头与列表都刷完再返回，保证重排后立刻截图也是完整的
                UpdateWindow(hdr);
            }
            InvalidateRect(g_list[i], nullptr, FALSE);
            UpdateWindow(g_list[i]);
        }
        // S43：列宽按列表实际宽度重算（v6 视觉样式下字体更宽，固定 106 会把 SSH 通道名截成 ssh-link-d…）
        // S56：通道页收成两列（通道 / 状态），名字列拿满剩余宽度（8pt 下 13 字 ≈ 86px）
        {
            RECT lrc{};
            GetClientRect(g_list[0], &lrc);
            // S58b：通道页只剩一列（通道名 + 第二行类型），名字独占整行宽度
            int w0 = lrc.right - MulDiv(2, dpi, 96);
            if (w0 < MulDiv(56, dpi, 96)) w0 = MulDiv(56, dpi, 96);
            SendMessageW(g_list[0], LVM_SETCOLUMNWIDTH, 0, (LPARAM)w0);
            // 从收起窄轨展开时，列表可能还保留窄轨里的横向滚动偏移；回到 0，
            // 否则 85px 紧凑左栏只会露出名字/端点的最后几个残字。
            SendMessageW(g_list[0], LVM_SCROLL, -MulDiv(4000, dpi, 96), 0);
            // 列宽变化后表头必须整块重绘，否则首帧只刷到被改动的那一格（实测「只显示状态」）
            HWND hdr0 = (HWND)SendMessageW(g_list[0], LVM_GETHEADER, 0, 0);
            if (hdr0)
                RedrawWindow(hdr0, nullptr, nullptr,
                             RDW_INVALIDATE | RDW_UPDATENOW | RDW_ALLCHILDREN);
            GetClientRect(g_list[1], &lrc);
            // S71：文件页两行版式，第一列拿满宽度；「大小/类型」列宽 0，
            //       内容仍在 subitem 1，由主题绘制到第二行（不再挤占文件名列）。
            int wf = lrc.right - MulDiv(2, dpi, 96);
            int wsz = 0;
            if (wf < MulDiv(60, dpi, 96)) wf = MulDiv(60, dpi, 96);
            SendMessageW(g_list[1], LVM_SETCOLUMNWIDTH, 0, (LPARAM)wf);
            SendMessageW(g_list[1], LVM_SETCOLUMNWIDTH, 1, (LPARAM)wsz);
            // S58：文件页/网络页以前没人给末列定宽，列表总宽超出客户区 →
            //      底部出现一条系统白色横向滚动条（深色主题里像贴了块白胶带）。
            //      三列按「地址 / 端口 / 来源」重新分配，总宽留 2px 余量，横向滚动条不再出现。
            GetClientRect(g_list[2], &lrc);
            int budget = lrc.right - MulDiv(2, dpi, 96);
            // S58：网络设备页改两行版式（地址一行、端口·来源一行，见 sb_theme.cpp），
            //      第一列拿满宽度，后两列宽度 0（内容不丢，绘制时合并到第二行）
            SendMessageW(g_list[2], LVM_SETCOLUMNWIDTH, 0, (LPARAM)budget);
            SendMessageW(g_list[2], LVM_SETCOLUMNWIDTH, 1, 0);
            SendMessageW(g_list[2], LVM_SETCOLUMNWIDTH, 2, 0);
            for (int i = 1; i < 3; ++i) {
                HWND hd = (HWND)SendMessageW(g_list[i], LVM_GETHEADER, 0, 0);
                if (hd)
                    RedrawWindow(hd, nullptr, nullptr,
                                 RDW_INVALIDATE | RDW_UPDATENOW | RDW_ALLCHILDREN);
            }
            // S58：列宽已按客户区铺满，横向滚动条只会是一条没主题的白色细条（深色主题里特别扎眼）
            for (int i = 0; i < 3; ++i) ShowScrollBar(g_list[i], SB_HORZ, FALSE);
        }
        // S89：文件页空态覆盖整个列表内容区；空列表时连表头一起收起，避免留下一条空白。
        if (g.tab == 1 && g_file_state) {
            MoveWindow(g_file_state, cx + 1, page_top, cw - 2, list_h, TRUE);
            update_file_state();
        } else if (g_file_state) {
            ShowWindow(g_file_state, SW_HIDE);
        }
        // 展开后所有 resize / 滚动条恢复都做完了，再归零一次横向偏移。
        // 放在列宽设置当时会失效：随后 ShowScrollBar + 表头重绘会让列表又滚回右侧。
        if (g_list[0]) {
            SendMessageW(g_list[0], LVM_SCROLL, -MulDiv(4000, dpi, 96), 0);
            InvalidateRect(g_list[0], nullptr, FALSE);
        }
    }
    // S80：窗口宽度变化会重建/显示原生页签滚动箭头；只要仍是 3 个页签就再次隐藏。
    tab_hide_scroll(g_tab);
    if (collapse) ShowWindow(g_host, SW_HIDE);
    if (collapse && g_fname) ShowWindow(g_fname, SW_HIDE);
    if (collapse) {
        for (HWND w : {g_file_crumb, g_file_up, g_file_refresh, g_file_state})
            if (w) ShowWindow(w, SW_HIDE);
        for (HWND w : {g_dev_range, g_dev_scan, g_dev_count_lbl})
            if (w) ShowWindow(w, SW_HIDE);
    }

    // S82：收起态终端从 22px 起（折叠按钮右边界），左栏就是按钮本身；
    //      展开态仍保留 8px 窗口边距 + 左栏 + 6px 间隔。
    int term_x = collapse ? rail_w : (gap + left_w + MulDiv(6, dpi, 96));
    int term_w = rc.right - term_x;   // S56：会话区贴到客户区右边，不再多让 8px（占比 ≥85% 的余量）
    if (term_w < MulDiv(200, dpi, 96)) term_w = MulDiv(200, dpi, 96);
    int term_h = body_h;
    g_dbg_tx = term_x; g_dbg_ty = top; g_dbg_tw = term_w; g_dbg_th = term_h;
    // S58：占比自证（整窗坐标口径，和报告/门禁同一把尺子）
    {
        g_dbg_pw = win_w > 0 ? (term_w * 100) / win_w : 0;
        g_dbg_ph = win_h > 0 ? (term_h * 100) / win_h : 0;
    }
    MoveWindow(g_term, term_x, top, term_w, term_h, TRUE);
    layout_panes(term_w, term_h);   // S44：分屏时把 n 个子窗格铺进正文区（单窗格不动布局）

    // S56/S91：会话头一行。UTF-8 编码下拉钉死最右；板卡动作按钮排在它左边（有按钮时
    // 不再把编码挤到中间）。串口开关面仍只在第二行。
    {
        bool strip = ser_strip_show(term_w);
        bool serial = chan_is_serial(g.cur_type);
        int row_h = MulDiv(22, dpi, 96);
        int sg = MulDiv(6, dpi, 96);
        int pad = MulDiv(8, dpi, 96);
        int enc_w = MulDiv(84, dpi, 96);
        if (g_ser_recon) ShowWindow(g_ser_recon, SW_HIDE);
        if (g_ser_disk) ShowWindow(g_ser_disk, SW_HIDE);
        if (g_ser_ts) ShowWindow(g_ser_ts, SW_HIDE);
        // ① 编码带宽（真正摆放在动作按钮之后，主窗坐标 + HWND_TOP，避免被按钮挡住）
        bool show_enc = g_enc && term_w > MulDiv(200, dpi, 96);
        int enc_band = show_enc ? (enc_w + sg) : 0;
        if (g_enc && !show_enc) ShowWindow(g_enc, SW_HIDE);
        // ② 动作按钮可用宽度 = 总宽 − 编码带 − 标题预留
        ActPlan plan = actbar_plan(term_w - enc_band);
        int board_area = term_w > MulDiv(320, dpi, 96) ? actbar_band(plan, dpi) : 0;
        if (board_area) board_area += sg;
        g_head_reserve = enc_band + board_area + pad;

        int sy = MulDiv(28, dpi, 96);
        int sx = MulDiv(8, dpi, 96);
        auto put_l = [&](HWND h, int wpx, bool want) {
            if (!h) return;
            if (!serial || !strip || !want || sx + wpx > term_w - MulDiv(8, dpi, 96)) {
                ShowWindow(h, SW_HIDE);
                return;
            }
            MoveWindow(h, sx, sy, wpx, row_h, TRUE);
            ShowWindow(h, SW_SHOWNA);
            sx += wpx + sg;
        };
        put_l(g_ser_le, MulDiv(72, dpi, 96), true);
        put_l(g_ser_power, MulDiv(76, dpi, 96), true);
        put_l(g_ser_dtr, MulDiv(56, dpi, 96), true);
        put_l(g_ser_rts, MulDiv(56, dpi, 96), true);
        put_l(g_ser_brk, MulDiv(56, dpi, 96), true);
        if (strip && serial && g_ser_le) {
            int drop = MulDiv(120, dpi, 96);
            MoveWindow(g_ser_le, MulDiv(8, dpi, 96), sy, MulDiv(72, dpi, 96), drop, TRUE);
        }
        term_invalidate();
    }

    // S60/S91：板卡动作按钮排在编码左侧（右缘 = 终端右 − 编码带宽）
    int bh = MulDiv(22, dpi, 96);
    int bw = MulDiv(56, dpi, 96);
    int bgap = MulDiv(6, dpi, 96);
    int by = top + MulDiv(2, dpi, 96);
    int enc_w2 = MulDiv(84, dpi, 96);
    int sg2 = MulDiv(6, dpi, 96);
    bool show_enc2 = g_enc && term_w > MulDiv(200, dpi, 96);
    int enc_band2 = show_enc2 ? (enc_w2 + sg2) : 0;
    int right = term_x + term_w - gap - enc_band2;
    bool wide = term_w > MulDiv(300, dpi, 96);
    if (wide) {
        ActPlan plan = actbar_plan(term_w - enc_band2);
        int n_show = plan.n_show;
        int fx = right - plan.fixed_need;
        for (int i = 0; i < 4; ++i) {
            if (plan.show_fixed) {
                SetWindowPos(g_board[i], HWND_TOP, fx + i * (bw + bgap), by, bw, bh,
                             SWP_NOACTIVATE | SWP_SHOWWINDOW);
                ShowWindow(g_board[i], SW_SHOWNA);
            } else {
                ShowWindow(g_board[i], SW_HIDE);
            }
        }
        int cx = (plan.show_fixed ? fx : right) - plan.block;
        int shown = 0;
        for (int si = 0; si < n_show && si < (int)plan.src.size(); ++si) {
            size_t k = plan.src[(size_t)si];
            HWND h = g_act[shown];
            int w = plan.wid[(size_t)si];
            if (g_act_label[shown] != g_act_items[k].label) {
                SetWindowTextW(h, g_act_items[k].label.c_str());
                g_act_label[shown] = g_act_items[k].label;
            }
            EnableWindow(h, g_act_items[k].en ? TRUE : FALSE);
            SetWindowPos(h, HWND_TOP, cx, by, w, bh, SWP_NOACTIVATE | SWP_SHOWWINDOW);
            ShowWindow(h, SW_SHOWNA);
            cx += w + bgap;
            shown++;
        }
        g_act_more_slot = -1;
        if (plan.more && shown < kActBarMax && g_act[shown]) {
            int slot = shown;
            HWND h = g_act[slot];
            std::wstring tl = L"更多 ▾";
            if (g_act_label[slot] != tl) {
                SetWindowTextW(h, tl.c_str());
                g_act_label[slot] = tl;
            }
            EnableWindow(h, TRUE);
            SetWindowPos(h, HWND_TOP, cx, by, plan.wid_more, bh, SWP_NOACTIVATE | SWP_SHOWWINDOW);
            ShowWindow(h, SW_SHOWNA);
            g_act_more_slot = slot;
            shown++;
        }
        g_act_take = shown;
        for (int i = shown; i < kActBarMax; ++i)
            if (g_act[i]) ShowWindow(g_act[i], SW_HIDE);
    } else {
        for (int i = 0; i < 4; ++i)
            if (g_board[i]) ShowWindow(g_board[i], SW_HIDE);
        for (int i = 0; i < kActBarMax; ++i)
            if (g_act[i]) ShowWindow(g_act[i], SW_HIDE);
        g_act_take = 0;
        g_act_more_slot = -1;
    }
    // S91：编码钉在会话区最右，且必须在动作按钮之后 HWND_TOP——与按钮同级主窗子控件，
    // 否则按钮 TOP 压终端时，挂在 g_term 里的下拉永远点不到。
    if (g_enc && term_w > MulDiv(200, dpi, 96)) {
        int pad = MulDiv(8, dpi, 96);
        int enc_w = MulDiv(84, dpi, 96);
        int row_h = MulDiv(22, dpi, 96);
        int ex = term_x + term_w - pad - enc_w;
        int ey = top + MulDiv(3, dpi, 96);
        SetWindowPos(g_enc, HWND_TOP, ex, ey, enc_w, row_h, SWP_NOACTIVATE | SWP_SHOWWINDOW);
        ShowWindow(g_enc, SW_SHOWNA);
    }

    // S60c：窗口缩小时 Windows 只把「新暴露」的区域标脏，缩掉的旧像素还在原位；
    //       自绘走双缓冲只补画无效区，于是收窄后右边缘会留一列旧帧残影（拉宽再收窄必现）。
    //       这里尺寸真变就把整个客户区标脏，交给下一次 WM_PAINT 一次覆盖（不擦背景，不闪）。
    static int last_lw = -1, last_lh = -1;
    if ((int)rc.right != last_lw || (int)rc.bottom != last_lh) {
        last_lw = (int)rc.right;
        last_lh = (int)rc.bottom;
        InvalidateRect(hwnd, nullptr, FALSE);
    }
}

static LRESULT g_msg_result = 0;
LRESULT last_message_result() { return g_msg_result; }

bool handle_message(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    g_msg_result = 0;
    // S53：列表/页签的 NM_CUSTOMDRAW 先交给主题引擎（返回 CDRF_* 给控件），
    // 否则下面的分支会以 0 结束绘制阶段，选中行只能用系统蓝
    if (msg == WM_NOTIFY) {
        LRESULT cdr = 0;
        if (sb3::theme::notify_customdraw(lp, &cdr)) {
            g_msg_result = cdr;
            return true;
        }
    }
    // S40：只记低频事件，便于崩溃后定位最后动作
    if (msg == WM_COMMAND || msg == WM_KEYDOWN || msg == WM_CHAR || msg == WM_CLOSE ||
        msg == WM_DESTROY || msg >= WM_APP)
        s40_trace("main msg=0x%04X wp=%lu lp=%ld", msg, (unsigned long)wp, (long)lp);
    if (ui_bridge_handle_message(hwnd, msg, wp, lp)) {
        rebuild_state_json();   // 桥接动作刚改完控件：立刻刷新 /state 快照，别等 200ms 定时
        return true;
    }

    switch (msg) {
        case WM_SHOWWINDOW:
            // S90：显示后若焦点还在框架，异步交给当前会话。必须 return false 让
            // DefWindowProc 继续处理，不能在这里同步 SetFocus 抢掉即将落到子窗的点击。
            if (wp && g.tab == 0) PostMessageW(hwnd, kMsgEnsureTermFocus, 0, 0);
            return false;
        case WM_ACTIVATE:
            // 同上：激活时先让系统把焦点交给被点的子窗，再在下一拍兜底框架焦点。
            if (LOWORD(wp) != WA_INACTIVE && g.tab == 0) {
                PostMessageW(hwnd, kMsgEnsureTermFocus, 0, 0);
                term_auto_sync_force();
            }
            return false;
        case WM_SYSKEYDOWN:
            // L-23：Alt+Enter 分屏（焦点在主窗时）
            if (wp == VK_RETURN && (GetKeyState(VK_MENU) & 0x8000)) {
                PostMessageW(hwnd, WM_COMMAND, MAKEWPARAM(CMD_VIEW_SPLIT_2_LR, 0), 0);
                return true;
            }
            return false;
        case WM_KEYDOWN:
            // 快捷键兜底（焦点在主窗口时）
            if (wp == VK_F5) {
                PostMessageW(hwnd, WM_COMMAND, MAKEWPARAM(CMD_VIEW_REFRESH, 0), 0);
                return true;
            }
            if (wp == VK_F3) {
                term_find_jump((GetKeyState(VK_SHIFT) & 0x8000) ? -1 : 1);
                return true;
            }
            if (GetKeyState(VK_CONTROL) & 0x8000) {
                if (wp == 'U') { pick_upload_files(hwnd); return true; }
                if (wp == 'D') { start_download_selected(hwnd); return true; }
                if (wp == 'M') { request_md5_selected(hwnd); return true; }
                if (wp == 'B' && !(GetKeyState(VK_SHIFT) & 0x8000)) {
                    PostMessageW(hwnd, WM_COMMAND, MAKEWPARAM(IDC_TB_COLLAPSE_LEFT, 0), 0);
                    return true;
                }
                if (wp == 'F') {
                    if (GetKeyState(VK_SHIFT) & 0x8000) {
                        PostMessageW(hwnd, WM_COMMAND, MAKEWPARAM(CMD_VIEW_FULLSCREEN, 0), 0);
                    } else if (g_search) {
                        SetFocus(g_search);
                        SendMessageW(g_search, EM_SETSEL, 0, -1);
                        g.note = L"查找：在搜索框输入关键字后按 F3 跳转（Shift+F3 上一个）";
                        update_status();
                        rebuild_state_json();
                    }
                    return true;
                }
            }
            return false;
        case WM_GETMINMAXINFO: {
            // S80：宽度下限从 820 放到 700；高度保持 620，避免状态栏被自动隐藏。
            // N-18：700 太窄——保 85% 会话区就只剩 70px 左栏，页签只能掉成单字、
            //       顶栏工具栏也被挤出。实测 920 起左栏 ≥126px，配小字号两字页签刚好
            //       完整，故最小宽度收到 920；高度仍 620 保状态栏。
            MINMAXINFO* mm = (MINMAXINFO*)lp;
            if (mm) {
                mm->ptMinTrackSize.x = 920;
                mm->ptMinTrackSize.y = 620;   // 高度不跟着降，保状态栏
            }
            g_msg_result = 0;
            return true;
        }
        case WM_SIZE:
            layout(hwnd);
            g.settle = 12;          // S49：12 拍（约 2.4s）内持续修表头
            return true;
        case WM_TIMER:
            if (wp == kTimerFlush) {
                KillTimer(hwnd, kTimerFlush);
                flush_pending(true);
                return true;
            }
            if (wp == kTimerCaret) {
                // 桥接 select 走 TCM_SETCURSEL 不一定发 TCN_SELCHANGE；这里兜住页面切换
                int t = g_tab ? TabCtrl_GetCurSel(g_tab) : 0;
                // S26：桥接/程序化 select 不一定发 CBN_SELCHANGE，这里兜住编码下拉
                if (g_enc) {
                    int e = (int)SendMessageW(g_enc, CB_GETCURSEL, 0, 0);
                    if (e >= 0 && e <= 2 && e != g_term_enc) apply_term_enc(e);
                }
                if (t != g.tab) {
                    g.tab = t;
                    layout(hwnd);
                    g.note = tab_tip_text(g.tab);
                    update_status();
                    // 程序化切到网络页也触发一次 UDP 发现（失败/忙时静默，不挡用户）
                    if (g.tab == 2 && g.host_probe == 2) start_list_fetch(hwnd, g.host_sel, 2, 1, 1);
                }
                // S63：光标只在「光标主人」那一个窗格里动，且默认不闪（常亮）。
                // 以前 500ms 一次 term_invalidate()，4 个窗格一起整块重绘 ——
                // 屏幕上就是「会话框一直闪」。
                if (g_caret_blink) {
                    g.caret_on = !g.caret_on;
                    if (g_panes > 1) {
                        if (g_pane_focus && IsWindowVisible(g_pane_focus))
                            InvalidateRect(g_pane_focus, nullptr, FALSE);
                    } else if (g_term) {
                        InvalidateRect(g_term, nullptr, FALSE);
                    }
                } else if (!g.caret_on) {
                    g.caret_on = true;   // 关掉闪烁：光标常亮，不再有 500ms 的重绘
                }
                term_sync_selection(true);   // 选中行变了就绑/换绑（兜住批量填表期间丢掉的 LVN 通知；分屏不自动绑）
                // S90：二按确认（5 秒）到期后把状态栏提示清掉。以前只在"再按一次"时才比时间，
                // 用户停手后那句「5 秒内再按一次确认」会一直挂着，看着像还处在确认态。
                unsigned long long now2 = GetTickCount64();
                bool expired = false;
                if (!g.ch_del_pending.empty() && now2 - g.ch_del_tick > 5000) {
                    g.ch_del_pending.clear();
                    expired = true;
                }
                if (!g.del_pending.empty() && now2 - g.del_tick > 5000) {
                    g.del_pending.clear();
                    expired = true;
                }
                if (expired && g.note.find(L"5 秒内再按一次确认") != std::wstring::npos) {
                    g.note = L"删除确认已超时取消（未再次按下）";
                    update_status();
                    rebuild_state_json();
                }
                return true;
            }
            if (wp == kTimerState) {
                // S49：resize 后的收尾——表头（列头）在窄宽下首帧画不出来，
                // 连续几拍同步重绘，等系统把最后几帧 WM_PAINT 消化掉
                if (g.settle > 0) {
                    --g.settle;
                    HWND lst = g_list[g.tab < 3 ? (g.tab < 0 ? 0 : g.tab) : 0];
                    HWND hdr = (HWND)SendMessageW(lst, LVM_GETHEADER, 0, 0);
                    if (hdr)
                        RedrawWindow(hdr, nullptr, nullptr,
                                     RDW_INVALIDATE | RDW_UPDATENOW | RDW_ALLCHILDREN);
                    // S53：拖动改尺寸后列表体首帧会整块空白（行不画、只剩底色），
                    // 与表头同一个成因；收尾几拍里把列表体也同步刷一遍
                    if (lst) {
                        // S59：不擦底色（TRUE→FALSE），列表自己会填背景，少一次闪
                        InvalidateRect(lst, nullptr, FALSE);
                        UpdateWindow(lst);
                    }
                }
                state_pump();
                return true;
            }
            if (wp == kTimerProbe) {
                // 当前来源还没探通就重试（manager 冷启动 / 远端晚到都能自愈）
                if (!probe_busy && g.host_probe != 2 && (g.host_probe == 0 || GetTickCount64() - g_probe_last_done >= 15000)) start_host_probe(hwnd, g.host_sel);
                return true;
            }
            if (wp == kTimerLists) {
                // 后台 5s 轮询走 quiet：只刷数据，不覆盖用户刚看到的操作提示
                if (g.host_probe == 2 && !list_busy[0]) start_list_fetch(hwnd, g.host_sel, 0, 1);
                return true;
            }
            if (wp == kTimerLog) {
                // S52：打字后的快拉窗口结束后回落空闲节奏，避免长期 80ms 空转
                if (g_log_poll_ms != kLogPollIdleMs && GetTickCount64() > g_log_fast_until) {
                    g_log_poll_ms = kLogPollIdleMs;
                    SetTimer(hwnd, kTimerLog, (UINT)kLogPollIdleMs, nullptr);
                }
                // 增量拉日志：只有绑定通道且主机可达时才拉，未连接就空转
                // S56：WebSocket 通了就不再轮询——后端推过来的字节直接上屏，
                // 轮询只作为 WS 断线时的兜底
                if (g.host_probe == 2 && !g.cur_chan.empty() && !log_busy[0] &&
                    !(wslog::open(0) && wslog::chan(0) == to_utf8(g.cur_chan)))
                    start_log_fetch(hwnd, g.host_sel, g.cur_chan, 0, 0);
                // S62：分屏窗格（1..3）各自一条 WS 订阅（对齐 v3「每通道一个实例、
                // 各自 new WebSocket」，而不是共用一个全局订阅）；没连上时用 HTTP 轮询兜底
                if (g_panes > 1 && g.host_probe == 2) {
                    for (int i = 1; i < g_panes && i < 4; ++i) {
                        if (!g_pane[i]) continue;
                        PaneView* pv = pane_view(g_pane[i]);
                        if (pv->chan.empty()) continue;
                        std::string c8 = to_utf8(pv->chan);
                        if (wslog::open(i) && wslog::chan(i) == c8) continue;   // WS 在推 → 不轮询
                        if (log_busy[i]) continue;
                        // S63b：顺序必须是「先把屏幕补齐，再挂订阅」（后端升级时把游标钉在流尾）。
                        // 反过来做（先挂 WS 再全量拉）两路字节会交错写同一块屏幕，
                        // 屏幕上就会出现「ssh-demecho …」这种被覆盖残字。
                        if (pv->last_ms == 0) {
                            start_log_fetch(hwnd, g.host_sel, pv->chan, 1, i);
                            continue;
                        }
                        if (pv->ws_req != c8) {   // 通道变了才重建订阅，不然每拍都重启线程
                            wslog::start(i, kHosts[g.host_sel].addr, kHosts[g.host_sel].port,
                                         pv->chan, pv->type, hwnd);
                            pv->ws_req = c8;
                            continue;
                        }
                        start_log_fetch(hwnd, g.host_sel, pv->chan, 0, i);
                    }
                }
                return true;
            }
            if (wp == kTimerWatch) {
                // S39：3s 一次 /serial/ports + /status；同一时刻只挂一个在飞任务
                if (g_watch_enabled && g.host_probe == 2 && !g_watch_busy)
                    start_watch(hwnd, g.host_sel);
                return true;
            }
            return false;
        case kMsgPaneSelRestore:
            pane_sync_list_selection();
            return true;
        case kMsgStateSync:
            rebuild_state_json();   // S95：虚拟菜单命令执行完再刷新状态快照（节流时置 dirty 交 state_pump）
            return true;
        case kMsgEnsureTermFocus: {
            // wp=0：只修“焦点还停在主框架”（激活兜底），不动列表/搜索框。
            // wp=1：强制从会话头按钮/工具栏交回当前终端（点完「重启」后 Enter 不再点按钮）。
            if (g.tab != 0) return true;
            HWND f = GetFocus();
            if (wp == 0 && f && f != hwnd) return true;
            if (wp != 0 && f) {
                // 已经在某个终端窗格上就不用再抢。
                if (f == g_term) return true;
                for (int i = 0; i < 4; ++i)
                    if (g_pane[i] && f == g_pane[i]) return true;
            }
            actbar_clear_defpush();
            HWND ft = (g_panes > 1 && g_pane_focus && IsWindowVisible(g_pane_focus)) ? g_pane_focus
                                                                                    : g_term;
            if (ft) {
                SetFocus(ft);
                if (g_panes > 1 && ft != g_term) pane_focus_to(ft);
            }
            return true;
        }
        case kMsgPaneFocusOwner: {
            // S90：必须在 LVN/NM 通知返回后再改焦点，避免在输入法 TSF 回调里重入。
            int idx = (int)wp;
            HWND target = nullptr;
            if (idx >= 0 && idx < 4 && idx < g_panes && g_pane[idx])
                target = g_pane[idx];   // 0 号是可见的主窗格 pane1，不是底层 g_term
            else if (idx == 0)
                target = g_term;
            if (target) {
                SetFocus(target);
                pane_focus_to(target);
            }
            update_status();
            rebuild_state_json();
            return true;
        }
        case kMsgProbeDone: {
            ProbeJob* j = (ProbeJob*)lp;
            if (!j) return true;
            probe_busy = false;
            g_probe_last_done = (DWORD)GetTickCount64();            if (j->idx == g.host_sel) {
                g.host_probe = j->ok ? 2 : 3;
                g.host_ver = j->ver;
                g.host_ms = j->ms;
                g.note = std::wstring(L"主机来源：") + kHosts[j->idx].label +
                         (j->ok ? L" · 可达" : L" · 不可达");
                update_status();
                rebuild_state_json();   // S99: probe result must be visible immediately in /state
                ui_bridge_log("host probe idx=%d ok=%d pid=%d ms=%d err=%d", j->idx, j->ok, j->pid,
                              j->ms, j->err);
                if (j->ok) {
                    // 探通后的首次全量刷新也算后台行为：只填数据，不抢用户提示
                    start_list_fetch(hwnd, g.host_sel, 0, 1);   // 通道
                    start_list_fetch(hwnd, g.host_sel, 1, 1);   // 文件
                    start_list_fetch(hwnd, g.host_sel, 2, 1);   // 网络设备
                    // S65/S75：探通后补读一次板卡动作按钮。按当前聚焦屏取通道，
                    //       分屏时不能固定只读主会话那一条。
                    actbar_show_for_focus();
                    // 换到可达主机后，已绑定通道重拉一帧全量日志（游标已在切换时归零）
                    if (!g.cur_chan.empty() && !log_busy[0])
                        start_log_fetch(hwnd, g.host_sel, g.cur_chan, 1);
                    // CLI 上传：只在第一次探通时排一次，落到共享根目录
                    term_auto_sync_force();   // 探通前绑通道会跳过 /resize
                    if (!g_cli_upload_fired && !g_cli_uploads.empty()) {
                        g_cli_upload_fired = true;
                        // 同目录的排成一批（批次目录是全局的，跨目录必须分开排）
                        std::vector<std::wstring> batch;
                        std::wstring batch_dir;
                        for (size_t i = 0; i < g_cli_uploads.size(); ++i) {
                            const CliUpload& u = g_cli_uploads[i];
                            if (batch.empty()) batch_dir = u.dir;
                            if (u.dir != batch_dir) {
                                enqueue_uploads(hwnd, batch, batch_dir);
                                batch.clear();
                                batch_dir = u.dir;
                            }
                            batch.push_back(u.path);
                        }
                        if (!batch.empty()) enqueue_uploads(hwnd, batch, batch_dir);
                    }
                }
            }
            if (j->idx == g.host_sel && g.tab == 1) {
                update_file_path_ui();
                update_file_state();
            }
            /* S103 BUG-25：旧探活线程尚未结束时切换了主机；旧结果丢弃后立刻补探当前主机，
               避免界面卡在「等待恢复布局 / 探活中」直到 15s 定时器。 */
            if (j->idx != g.host_sel) start_host_probe(hwnd, g.host_sel);
            delete j;
            return true;
        }
        case kMsgListDone: {
            ListJob* j = (ListJob*)lp;
            if (!j) return true;
            list_busy[j->kind] = false;
            // S90：目录已切走，旧目录的异步回包不能填进新目录；清掉旧行并按当前目录重拉。
            if (j->kind == 1 && j->path != g.tftp_path) {
                HWND flv = g_list[1];
                if (flv) {
                    g_filling = true;
                    SendMessageW(flv, LVM_DELETEALLITEMS, 0, 0);
                    g_filling = false;
                    // S90：清表后同样要重画，否则旧目录的末几行残留在窗口里
                    InvalidateRect(flv, nullptr, TRUE);
                    UpdateWindow(flv);
                }
                g.file_rows = 0;
                g.file_sel = -1;
                update_file_state();
                rebuild_state_json();
                if (g.tab == 1 && g.host_probe == 2) start_list_fetch(g_main, g.host_sel, 1, 1);
                delete j;
                return true;
            }
            if (j->kind == 1 && j->idx == g.host_sel && j->ok) g.last_file_err.clear();
            HWND lv = (j->kind >= 0 && j->kind < 3) ? g_list[j->kind] : nullptr;
            if (j->idx == g.host_sel && j->ok && lv) {
                g_filling = true;   // 填表期间屏蔽 LVN 通知触发的状态刷新（重入危险）
                SendMessageW(lv, LVM_DELETEALLITEMS, 0, 0);
                if (j->kind == 0) {   // S56：类型不再占列，按名字记在这里；S67b：第二行端点也按名字记
                    g_chan_type.clear();
                    g_chan_endpoint.clear();
                    g_chan_online.clear();
                    g_chan_lock_host.clear();
                    g_chan_lock_sid.clear();
                    g_chan_lock_left_ms.clear();
                    for (const auto& kv : j->locks) {
                        g_chan_lock_host[kv.first] = kv.second.host;
                        g_chan_lock_sid[kv.first] = kv.second.session_id;
                        g_chan_lock_left_ms[kv.first] = kv.second.expires_in_ms;
                    }
                }
                if (j->kind == 2) g_dev_line2.clear();   // S58：设备页第二行文本（端口 · 来源）
                for (int r = 0; r < (int)j->rows.size(); ++r) {
                    const ChanRow& row = j->rows[(size_t)r];
                    if (j->kind == 0) {
                        g_chan_type[row.name] = row.type;
                        g_chan_endpoint[row.name] = row.endpoint;
                        g_chan_online[row.name] = (row.status == L"在线");
                    }
                    int idx = (int)SendMessageW(lv, LVM_GETITEMCOUNT, 0, 0);
                    LVITEMW it{};
                    // S56：通道页两列后类型不再占列，但信息不能丢——把类型编码进 lParam，
                    // 自绘时在名字下面画第二行「SSH / 串口」，和网页版的通道卡片一致
                    int tc = chan_is_ssh(row.type) ? 1
                             : (row.type == L"串口" || row.type == L"serial") ? 2 : 0;
                    int sc = 0;
                    if (row.status == L"在线") sc = 1;
                    else if (row.status == L"离线") sc = 2;
                    if (j->kind == 2) {
                        // S58：网络设备页第三/二列宽度为 0（腾给地址），第二行要显示的
                        // 「端口 · 来源」直接挂在 lParam 指向的下标上——LVM_GETITEMTEXTW
                        // 对 0 宽列取文本会拿到脏数据（实测画出一串乱码），不能再依赖它
                        std::wstring l2;
                        bool hp = (!row.type.empty() && row.type != L"—");
                        bool hs = (!row.status.empty() && row.status != L"—");
                        if (hp && hs) l2 = row.type + L" · " + row.status;
                        else if (hp) l2 = row.type;
                        else if (hs) l2 = row.status;
                        g_dev_line2.push_back(l2);
                        tc = 0;
                    }
                    it.mask = LVIF_TEXT | LVIF_PARAM;
                    it.iItem = idx;
                    it.lParam = (j->kind == 2) ? (LPARAM)(int)(g_dev_line2.size() - 1)
                                               : ((j->kind == 0) ? (LPARAM)(sc * 10 + tc) : (LPARAM)tc);
                    it.pszText = const_cast<wchar_t*>(row.name.c_str());
                    SendMessageW(lv, LVM_INSERTITEMW, 0, (LPARAM)&it);
                    LVITEMW sub{};
                    if (j->kind == 0) {
                        // S58b：通道页只剩一列（状态改用 lParam 颜色表达），
                        //      这里绝不能再写第 2 列——越过列数会让 comctl32 从 msvcrt 崩掉
                        continue;
                    }
                    sub.iSubItem = 1;
                    sub.pszText = const_cast<wchar_t*>(row.type.c_str());
                    SendMessageW(lv, LVM_SETITEMTEXTW, (WPARAM)idx, (LPARAM)&sub);
                    if (j->kind == 1) continue;   // 文件页只有两列（文件/大小）
                    sub.iSubItem = 2;
                    sub.pszText = const_cast<wchar_t*>(row.status.c_str());
                    SendMessageW(lv, LVM_SETITEMTEXTW, (WPARAM)idx, (LPARAM)&sub);
                }
                g_filling = false;
                // S90：整表重填后必须强制重画一次。DELETEALLITEMS + 逐行 INSERT 之后，
                // 列表只重画"新增行"覆盖到的区域；如果这次的行数比上次少，底部多出来的
                // 旧行像素会一直留在窗口里（实测：通道 4 条却画出 5 行，点第 5 行没反应）。
                if (lv) {
                    InvalidateRect(lv, nullptr, TRUE);
                    UpdateWindow(lv);
                }
                if (j->kind == 0) {
                    g.chan_rows = (int)j->rows.size();                    g.ch_sel = -1;
                    g_chan_list_real = true;   // 真数据已到，后续分屏才允许分配通道
                    // 5s 轮询会整表重填：选中行必须跟「焦点窗格」走，不能每次拉回主通道。
                    // 否则分屏聚焦 ok3568/ztl 时，每 5s 选中条会跳回主通道再跳回来，表现为左栏上下跳、闪。
                    int main_row = -1;
                    int focus_pi = pane_focus_index();
                    std::wstring want_sel;
                    if (g_panes > 1)
                        want_sel = (focus_pi > 0 && focus_pi < 4 && g_pane[focus_pi])
                                       ? pane_view(g_pane[focus_pi])->chan
                                       : g.cur_chan;
                    else
                        want_sel = g.cur_chan;
                    for (int r = 0; r < (int)j->rows.size(); ++r) {
                        if (!g.cur_chan.empty() && j->rows[(size_t)r].name == g.cur_chan)
                            main_row = r;
                    }
                    int keep = -1;
                    if (!want_sel.empty()) {
                        for (int r = 0; r < (int)j->rows.size(); ++r) {
                            if (j->rows[(size_t)r].name == want_sel) { keep = r; break; }
                        }
                    }
                    // 主通道在线态只提升，不能被 5s 快照按回离线
                    if (main_row >= 0 && j->rows[(size_t)main_row].status == L"在线") {
                        g.cur_online = 1;
                        // S102-BUG-17：断开→重连后若先收到旧离线快照，WS 上线提示会停在
                        // “通道离线，无法收发”；列表快照确认在线后同步纠正该过期提示。
                        if (g.note.rfind(L"日志推送已连接（通道离线", 0) == 0 && !g.cur_chan.empty())
                            g.note = std::wstring(L"实时通道已连上（WebSocket 推送）：") + g.cur_chan;
                    }
                    if (keep >= 0) {
                        g_filling = true;
                        LVITEMW sel{};
                        sel.mask = LVIF_STATE;
                        sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                        sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                        SendMessageW(lv, LVM_SETITEMSTATE, (WPARAM)keep, (LPARAM)&sel);
                        SendMessageW(lv, LVM_ENSUREVISIBLE, (WPARAM)keep, FALSE);
                        g_filling = false;
                        g.ch_sel = keep;
                        g.sel_name = want_sel;   // 挡住 500ms 兜底误绑定
                    } else if (g_panes > 1 && want_sel.empty()) {
                        // 焦点在未分配的空窗格：左栏保持无选中，不要强行选主通道
                        g_filling = true;
                        ListView_SetItemState(lv, -1, 0, LVIS_SELECTED | LVIS_FOCUSED);
                        g_filling = false;
                        g.sel_name.clear();
                    }
                    if (!g.cur_chan.empty() && main_row < 0) {
                        term_unbind();
                        g.note = L"原绑定通道已不在后端列表，已断开";
                    }
                    // 先按当前主机记忆恢复分屏/主通道，再兜底自动选。
                    if (g_panes > 1) {
                        bool assigned = pane_assign_channels(g_panes);
                        pane_sync_list_selection();
                        if (assigned) term_invalidate();
                    } else if (g.cur_chan.empty()) {
                        host_layout_restore();
                    }
                    // S56：冷启动自动回到上次绑定的会话（只认 ui_prefs 里真记过的那一条，
                    // 首次运行不抢选，避免强推一个不是用户想要的通道）
                    if (g.cur_chan.empty()) {
                        static bool autobind_done = false;
                        if (!autobind_done) {
                            autobind_done = true;
                            std::wstring ini = prefs_path();
                            if (!ini.empty()) {
                                wchar_t nm[128] = {0};
                                GetPrivateProfileStringW(L"ui", L"last_chan", L"", nm, 128, ini.c_str());
                                for (int r = 0; r < (int)j->rows.size(); ++r) {
                                    if (j->rows[(size_t)r].name != nm) continue;
                                    g_filling = true;
                                    LVITEMW sel{};
                                    sel.mask = LVIF_STATE;
                                    sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                                    sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                                    SendMessageW(lv, LVM_SETITEMSTATE, (WPARAM)r, (LPARAM)&sel);
                                    SendMessageW(lv, LVM_ENSUREVISIBLE, (WPARAM)r, FALSE);
                                    g_filling = false;
                                    g.ch_sel = r;
                                    term_bind(j->rows[(size_t)r].name, j->rows[(size_t)r].type,
                                              j->rows[(size_t)r].status == L"在线" ? 1 : 0);
                                    break;
                                }
                            }
                        }
                    }
                    // 无记忆可恢复时选首条在线（切主机后也会走这里）。
                    if (g.cur_chan.empty() && !j->rows.empty()) {
                        int pick = 0;
                        for (int r = 0; r < (int)j->rows.size(); ++r)
                            if (j->rows[(size_t)r].status == L"在线") {
                                pick = r;
                                break;
                            }
                        g_filling = true;
                        LVITEMW sel{};
                        sel.mask = LVIF_STATE;
                        sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                        sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                        SendMessageW(lv, LVM_SETITEMSTATE, (WPARAM)pick, (LPARAM)&sel);
                        SendMessageW(lv, LVM_ENSUREVISIBLE, (WPARAM)pick, FALSE);
                        g_filling = false;
                        g.ch_sel = pick;
                        term_bind(j->rows[(size_t)pick].name, j->rows[(size_t)pick].type,
                                  j->rows[(size_t)pick].status == L"在线" ? 1 : 0);
                        g.note = L"已自动选中通道：" + j->rows[(size_t)pick].name;
                    }
                    if (!j->quiet)
                        g.note = L"通道列表已从后端刷新（" + std::to_wstring(g.chan_rows) + L" 条）";
                    rebuild_state_json();   // 选中行/在线态刷新后同步桥接真值
                } else if (j->kind == 1) {
                    g.file_sel = -1;
                    g.file_rows = j->count;
                    // L-55：重命名成功后按新名重选，避免选中丢失 + 空态误报
                    if (!g.rename_last.empty() && lv) {
                        int n = (int)SendMessageW(lv, LVM_GETITEMCOUNT, 0, 0);
                        for (int i = 0; i < n; ++i) {
                            wchar_t nm[256]{};
                            LVITEMW it{};
                            it.mask = LVIF_TEXT;
                            it.iItem = i;
                            it.pszText = nm;
                            it.cchTextMax = 255;
                            SendMessageW(lv, LVM_GETITEMTEXTW, i, (LPARAM)&it);
                            if (g.rename_last != nm) continue;
                            LVITEMW sel{};
                            sel.mask = LVIF_STATE;
                            sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                            sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                            SendMessageW(lv, LVM_SETITEMSTATE, i, (LPARAM)&sel);
                            SendMessageW(lv, LVM_ENSUREVISIBLE, i, FALSE);
                            g.file_sel = i;
                            break;
                        }
                        g.rename_last.clear();
                    }
                    if (!j->quiet) {
                        SYSTEMTIME st{};
                        GetLocalTime(&st);
                        wchar_t ts[16]{};
                        swprintf(ts, 16, L"%02d:%02d:%02d", st.wHour, st.wMinute, st.wSecond);
                        g.note = (g.tftp_path.empty() ? std::wstring(L"共享根目录")
                                                      : L"/" + to_wide(g.tftp_path)) +
                                 L" 已刷新 " + ts + L"（" + std::to_wstring(j->count) + L" 项）";
                    }
                } else {
                    g.dev_sel = -1;
                    g.dev_rows = j->count;
                    if (j->scan) {
                        g.dev_scan_count = j->scan_count;
                        std::wstring sn;
                        if (j->scan_ok) {
                            sn = L"发现 " + std::to_wstring(j->scan_count) + L" 台 · " +
                                 std::to_wstring(j->scan_ms) + L" ms";
                        } else {
                            sn = L"扫描失败";
                            if (j->err[0]) sn += L"：" + from_utf8(j->err);
                        }
                        g.dev_scan_note = sn;
                        if (g_dev_count_lbl) SetWindowTextW(g_dev_count_lbl, sn.c_str());
                    }
                    if (!j->quiet) {
                        std::wstring note = L"网络设备已刷新（TFTP 网卡 + TCP 转发 + UDP 发现，" +
                                           std::to_wstring(j->count) + L" 项）";
                        if (j->scan) {
                            note += L"；扫描 " + std::to_wstring(j->scan_count) + L" 台";
                        }
                        g.note = note;
                    }
                }
                update_status();
                if (j->kind == 1) {
                    // 空目录时列表没有行，表头不会自己重画，会留下一条空白；
                    // 这里同步把表头刷一帧，再更新空态提示。
                    HWND fh = (HWND)SendMessageW(g_list[1], LVM_GETHEADER, 0, 0);
                    if (fh)
                        RedrawWindow(fh, nullptr, nullptr,
                                     RDW_INVALIDATE | RDW_UPDATENOW | RDW_ALLCHILDREN);
                    InvalidateRect(g_list[1], nullptr, FALSE);
                    UpdateWindow(g_list[1]);
                    update_file_path_ui();
                    update_file_state();
                }
                ui_bridge_log("list loaded kind=%d rows=%d", j->kind, j->count);
            } else if (j->idx == g.host_sel) {
                // 同样别盖掉操作结果：失败只落在 last_error / 日志，note 保持最近一次用户动作的反馈
                if (j->kind == 1) {
                    g.last_file_err = L"读取目录失败：" + from_utf8(j->err);
                    update_file_state();
                } else {
                    g.last_file_err = std::wstring(L"列表拉取失败（kind=") + std::to_wstring(j->kind) +
                                     L"）：" + from_utf8(j->err);
                }
                update_status();
                ui_bridge_log("list failed kind=%d err=%s", j->kind, j->err);
            }
            delete j;
            return true;
        }
        case kMsgLogDone: {
            LogJob* j = (LogJob*)lp;
            if (!j) return true;
            if (j->pane >= 0 && j->pane < 4) log_busy[j->pane] = false;
            if (j->pane > 0) {
                // S62：分屏窗格（1..3）——数据落该窗格自己的缓冲，绝不碰主上下文
                int pi = j->pane;
                if (g_panes > 1 && pi < 4 && g_pane[pi]) {
                    PaneView* v = pane_view(g_pane[pi]);
                    if (!v->chan.empty() && to_utf8(v->chan) == std::string(j->board)) {
                        PaneBak bak;
                        pane_ctx_enter(pi, bak);
                        if (j->ok) {
                            // S63b：WS 已在推这一格时，这一发 HTTP 的字节就丢掉——
                            // 两路都往同一块屏幕写，必然出现「ssh-demecho …」这种交错残字。
                            // 只把游标和在线态吸收进来（fresh 全量除外，那是重建屏幕用的）。
                            bool wslive = wslog::open(pi) && wslog::chan(pi) == std::string(j->board);
                            if (!j->text.empty() && (!wslive || j->fresh)) {
                                term_append_device_bytes(j->text);
                                if (!j->fresh) term_answer_queries(j->text);
                                g.log_bytes += (int)j->text.size();
                                note_display_echo();
                            }
                            if (j->hdr_epoch) g.log_epoch = j->hdr_epoch;
                            g.log_seen = j->hdr_total;
                            // S102-BUG-05：设备在线态以列表快照为准，日志拉取成功≠设备可收发
                            g.cur_online = chan_device_online(g.cur_chan) ? 1 : 0;
                        } else {
                            g.cur_online = false;
                        }
                        term_invalidate_ctx();   // 只刷该窗格（g_ctx_pane 此刻 = pi）
                        pane_ctx_leave(pi, bak);
                        // /state 的 online/seen 也要跟着 /log 的真值走，否则桥接读取会停在旧值
                        rebuild_state_json();
                        v->last_ms = GetTickCount64();
                        // S63b：全量补齐完成 → 紧接着挂上该窗格的订阅（顺序：先补齐、后订阅）
                        if (j->fresh && !v->chan.empty() && g.host_probe == 2 &&
                            v->ws_req != to_utf8(v->chan)) {
                            wslog::start(pi, kHosts[g.host_sel].addr, kHosts[g.host_sel].port,
                                         v->chan, v->type, g_main);
                            v->ws_req = to_utf8(v->chan);
                        }
                    }
                    ui_bridge_log("log pane=%d board=%s ok=%d bytes=%d seen=%llu", pi, j->board,
                                  j->ok, (int)j->text.size(), (unsigned long long)j->hdr_total);
                }
                delete j;
                return true;
            }
            if (j->idx == g.host_sel && !g.cur_chan.empty() &&
                (j->text.empty() || to_utf8(g.cur_chan) == std::string(j->board))) {
                g.log_polls++;
                if (j->ok) {
                    // S63b：主会话同理——WS 已在推就别再把这一发 HTTP 的内容重复落屏
                    bool wslive0 = wslog::open(0) && wslog::chan(0) == to_utf8(g.cur_chan);
                    if (!j->text.empty() && (!wslive0 || j->fresh)) {
                        term_append_device_bytes(j->text);
                        if (!j->fresh) term_answer_queries(j->text);
                        // S53：空闲 500ms 轮询下「设备主动吐字」最多要等半秒才上屏。
                        // 只要这一次真拿到新字节，就把节奏切到 10ms 快拉一小段（600ms 无新内容再回落），
                        // 让任何来源的输出（键盘 / 脚本 / 板卡自己打印）都按快拉节奏上屏。
                        g_log_fast_until = GetTickCount64() + 900;   // S54：跟随敲字节奏，敲完再留 0.9s 快拉
                        note_display_echo();
                        if (g_log_poll_ms != kLogPollFastMs) {
                            g_log_poll_ms = kLogPollFastMs;
                            SetTimer(j->hwnd ? j->hwnd : g_main, kTimerLog, (UINT)kLogPollFastMs,
                                     nullptr);
                        }
                    }
                    if (j->hdr_epoch) g.log_epoch = j->hdr_epoch;
                    g.log_seen = j->hdr_total;
                    // S102-BUG-05：HTTP /log 成功只说明日志流可读；已知离线通道不能因此变成在线
                    g.cur_online = chan_device_online(g.cur_chan) ? 1 : 0;
                    // S56：全量补完（换通道/换主机/WS 断线重同步）之后再挂 WebSocket。
                    // 顺序很重要：先让 HTTP 把屏幕内容补齐，再接 WS（后端在升级时把游标
                    // 钉在流尾），这样既不会重复上屏，也不会把已有输出重画一遍。
                    if (j->fresh && !g.cur_chan.empty() && g.host_probe == 2 &&
                        g.host_sel >= 0 && g.host_sel < kHostCount) {
                        if (!(wslog::open(0) && wslog::chan(0) == to_utf8(g.cur_chan)))
                            wslog::start(0, kHosts[g.host_sel].addr, kHosts[g.host_sel].port,
                                         g.cur_chan, g.cur_type, g_main);
                        if (g_main && g_log_poll_ms != kLogPollIdleMs) {
                            g_log_poll_ms = kLogPollIdleMs;
                            SetTimer(g_main, kTimerLog, (UINT)kLogPollIdleMs, nullptr);
                        }
                    }
                    term_invalidate_ctx();   // 分屏时主会话只刷自己那一格
                    rebuild_state_json();
                } else {
                    // 日志轮询失败是秒级瞬时状态（后端重启/热加载都会短暂 5xx），
                    // 不能写到 g.note 去盖掉「已删除通道 X」这类操作结果；只把在线态翻成离线。
                    g.cur_online = false;
                    term_invalidate_ctx();
                    rebuild_state_json();
                }
                ui_bridge_log("log board=%s ok=%d bytes=%d seen=%llu online=%d polls=%d", 
                              j->board, j->ok, (int)j->text.size(), 
                              (unsigned long long)j->hdr_total, g.cur_online, g.log_polls);
            }
            delete j;
            return true;
        }
        case kMsgWsData: {
            // WebSocket 推过来的日志字节：与 HTTP 增量走同一套清洗/渲染，
            // 但不再等轮询，后端一写进来就上屏（对齐 WebView 版的手感）
            // S62：帧里带 slot —— 每窗格各自的订阅，落到各自的缓冲
            WsChunk* ck = (WsChunk*)lp;
            if (!ck) return true;
            int slot = ck->slot;
            long ck_gen = ck->gen;
            std::string chan8 = ck->chan;
            std::string data;
            data.swap(ck->data);
            delete ck;
            // S67c：同一通道被重复 start 时，旧订阅在换代后仍可能投来尾帧；
            // 只认当前代数，否则「新建/激活同通道」会把首字符多画一遍（iid/eecho）。
            if (ck_gen != wslog::generation(slot)) return true;
            if (data.empty()) return true;
            if (slot > 0) {
                if (slot >= 4 || g_panes <= 1 || !g_pane[slot]) return true;
                PaneView* pv0 = pane_view(g_pane[slot]);
                if (to_utf8(pv0->chan) != chan8) return true;   // 上一轮订阅的尾帧
                {
                    PaneScope ps(g_pane[slot], false);
                    term_append_device_bytes(data);
                    term_answer_queries(data);
                    note_display_echo();   // 分屏也要记 echo_ms（原先只主会话记）
                    PaneView* pv = pane_view(g_pane[slot]);
                    pv->seen = g.log_seen;
                    pv->epoch = g.log_epoch;
                    pv->online = chan_device_online(pv0->chan);
                    pv->busy = false;
                    term_invalidate_ctx();   // 只刷这一个窗格
                }
                // 必须等 PaneScope 退出再生成快照，否则 g.cur_chan 还是本分屏通道
                rebuild_state_json();
                return true;
            }
            if (!g.cur_chan.empty() && chan8 == to_utf8(g.cur_chan)) {
                term_append_device_bytes(data);
                term_answer_queries(data);
                g.log_bytes += (int)data.size();
                g.cur_online = chan_device_online(g.cur_chan) ? 1 : 0;
                note_display_echo();
                term_invalidate_ctx();   // 只刷本上下文那一个窗格
            }
            return true;
        }
        case kMsgWsState: {
            int slot = ws_state_slot(wp);
            int up = ws_state_up(wp);
            if (slot > 0) {
                // 分屏窗格：只动自己（对齐 v3——每个通道各自 wsBadge、各自重同步）
                if (slot >= 4 || g_panes <= 1 || !g_pane[slot]) return true;
                PaneView* pv = pane_view(g_pane[slot]);
                pv->ws_up = up;
                if (!up) {
                    // 断线期间后端可能又写了字节：清掉本窗格缓冲 + 游标归零，
                    // 让下一拍按 fresh 全量尾部重拉，不留「断线前后拼起来」的假日志
                    pv->log.clear();
                    pv->ansi.clear();
                    pv->ansi_pend.clear();
                    pv->text.clear();
                    pv->seen = 0;
                    pv->epoch = 0;
                    pv->last_ms = 0;
                }
                InvalidateRect(g_pane[slot], nullptr, FALSE);
                ui_bridge_log("ws slot=%d state=%d chan=%s", slot, up,
                              to_utf8(pv->chan).c_str());
                rebuild_state_json();
                return true;
            }
            if (up) {
                if (!chan_device_online(g.cur_chan) && !g.cur_chan.empty())
                    g.note = std::wstring(L"日志推送已连接（通道离线，无法收发）：") + g.cur_chan;
                else
                    g.note = std::wstring(L"实时通道已连上（WebSocket 推送）：") + g.cur_chan;
                // S89：不能 KillTimer(kTimerLog)。同一个定时器还负责 1..3 号分屏的
                // /log 首次补齐和 WS 挂载；主会话 WS 一连上就把定时器杀掉，分屏
                // 会永远停在 online=false / 无订阅状态，表现就是「四屏里有的屏敲字没反应」。
                // 主会话自己的轮询已由 kTimerLog 里的 wslog::open(0) 条件跳过，不会重复。
                if (g_main && g_log_poll_ms != kLogPollIdleMs) {
                    g_log_poll_ms = kLogPollIdleMs;
                    SetTimer(g_main, kTimerLog, (UINT)kLogPollIdleMs, nullptr);
                }
            } else {
                g.note = L"实时通道断开，已回退 HTTP 轮询并重新同步";
                // 断线期间后端可能又写了字节：清屏 + 全量尾部重拉，保证看到的
                // 是设备真实输出，而不是「断线前那一段 + 断线后那一段」拼出来的假日志
                if (!g.cur_chan.empty() && g.host_probe == 2 && g_main) {
                    g.term_log.clear();
                    g.term_ansi.clear();
                    g.term_ansi_pend.clear();
                    g.term_text.clear();
                    g.scroll_off = 0;
                    g.log_epoch = 0;
                    g.log_seen = 0;
                    g_log_poll_ms = kLogPollIdleMs;
                    SetTimer(g_main, kTimerLog, (UINT)kLogPollIdleMs, nullptr);
                    start_log_fetch(g_main, g.host_sel, g.cur_chan, 1);
                }
            }
            update_status();
            ui_bridge_log("ws state=%d chan=%s", up, to_utf8(g.cur_chan).c_str());
            rebuild_state_json();
            return true;
        }
        case kMsgWriteDone: {
            WriteJob* j = (WriteJob*)lp;
            if (!j) return true;
            int slot = (j->pane >= 0 && j->pane < 4) ? j->pane : 0;
            bool pane_live = (slot > 0 && g_panes > 1 && g_pane[slot] != nullptr);
            if (j->ok) {
                g.write_ok++;
                if (pane_live) {
                    PaneView* pv = pane_view(g_pane[slot]);
                    pv->tx_ok++;
                    std::wstring target = from_utf8(j->board);
                    g.note = L"屏 " + std::to_wstring(slot + 1) + L" 已发送（HTTP " +
                             std::to_wstring(j->code) + L" 入队）";
                    // S89：写成功后要补拉「这个屏」的日志，不能永远只刷新主会话；
                    // 否则分屏里 HTTP 回退路径的按键看起来就是没反应。
                    if (!pv->chan.empty() && pv->chan == target && g.host_probe == 2 &&
                        !log_busy[slot]) {
                        start_log_fetch(hwnd, j->idx, pv->chan, 0, slot);
                    }
                } else {
                    g.note = L"已发送（HTTP " + std::to_wstring(j->code) + L" 入队）";
                    if (g_pane[0]) pane_view(g_pane[0])->tx_ok++;
                    if (!g.cur_chan.empty() && to_utf8(g.cur_chan) == std::string(j->board)) {
                        // S52：刚写完就切快拉，回显不用等最多 500ms
                        g_log_fast_until = GetTickCount64() + 1200;
                        if (g_log_poll_ms != kLogPollFastMs) {
                            g_log_poll_ms = kLogPollFastMs;
                            SetTimer(j->hwnd ? j->hwnd : g_main, kTimerLog,
                                     (UINT)kLogPollFastMs, nullptr);
                        }
                        if (!log_busy[0] && g.host_probe == 2)
                            start_log_fetch(j->hwnd ? j->hwnd : g_main, j->idx, g.cur_chan, 0);
                    }
                }
            } else {
                g.write_fail++;
                if (pane_live) {
                    PaneScope ps(g_pane[slot], false);
                    pane_view(g_pane[slot])->tx_fail++;
                    term_append_output(L"\r\n! 写失败 HTTP " + std::to_wstring(j->code) + L"\r\n",
                                       L"\r\n! 写失败 HTTP " + std::to_wstring(j->code) + L"\r\n");
                    term_invalidate_ctx();
                    g.note = L"屏 " + std::to_wstring(slot + 1) + L" 发送失败（HTTP " +
                             std::to_wstring(j->code) + L"）";
                } else {
                    g.note = L"发送失败（HTTP " + std::to_wstring(j->code) + L"）";
                    term_append_output(L"\r\n! 写失败 HTTP " + std::to_wstring(j->code) + L"\r\n",
                                       L"\r\n! 写失败 HTTP " + std::to_wstring(j->code) + L"\r\n");
                }
            }
            update_status();
            ui_bridge_log("write pane=%d board=%s code=%d ok=%d", slot, j->board, j->code, j->ok);
            delete j;
            return true;
        }
        case kMsgUploadProg: {
            g.up_pct = (int)wp;
            g.note = L"上传 " + std::to_wstring(g.up_index) + L"/" + std::to_wstring(g.up_total) +
                     L"：" + g.up_name + L" " + std::to_wstring(g.up_pct) + L"%";
            update_status();
            return true;
        }
        case kMsgUploadDone: {
            UploadJob* j = (UploadJob*)lp;
            if (!j) return true;
            up_busy = false;
            if (j->ok) {
                g.up_ok++;
                g.note = L"已上传：" + j->name + L"（" + std::to_wstring(j->size) + L" B，md5 " +
                         from_utf8(j->md5.empty() ? std::string("-") : j->md5.substr(0, 12)) + L"）";
            } else {
                g.up_fail++;
                g.last_file_err = L"上传失败：" + j->name + L"（" + from_utf8(j->err) + L"）";
                g.note = g.last_file_err;
            }
            update_status();
            ui_bridge_log("upload done %s ok=%d code=%d bytes=%lld err=%s",
                          to_utf8(j->name).c_str(), j->ok, j->code, j->sent, j->err);
            delete j;
            start_upload_next(hwnd);   // 队列里还有就接着传
            return true;
        }
        case kMsgDownloadDone: {
            DownloadJob* j = (DownloadJob*)lp;
            if (!j) return true;
            g.dl_busy = false;
            if (j->ok) {
                g.dl_ok++;
                g.dl_bytes = (int)j->bytes;
                g.dl_path = j->save;
                g.note = L"已下载：" + j->name + L"（" + human_size(j->bytes) + L"）→ " +
                         j->save;
                if (j->open_after) {
                    // 双击/“打开”：下载完成后再交给默认程序；不直接执行远端路径
                    INT_PTR r = (INT_PTR)ShellExecuteW(j->hwnd, L"open", j->save.c_str(), nullptr,
                                                       nullptr, SW_SHOWNORMAL);
                    if (r > 32) {
                        g.note += L"（已打开）";
                    } else {
                        g.note += L"（打开失败）";
                        g.last_file_err = L"打开失败：" + j->save;
                    }
                }
            } else {
                g.dl_fail++;
                g.last_file_err = L"下载失败：" + j->name + L"（" + from_utf8(j->err) + L"）";
                g.note = g.last_file_err;
            }
            update_status();
            ui_bridge_log("download done %s ok=%d bytes=%lld", to_utf8(j->name).c_str(), j->ok,
                          j->bytes);
            delete j;
            return true;
        }
        case kMsgLogDlDone: {
            LogDlJob* j = (LogDlJob*)lp;
            if (!j) return true;
            if (j->n > 0 || j->code == 200) {
                g.log_dl_ok++;
                g.log_dl_n = j->n;
                g.log_dl_path = j->save;
                g.note = L"日志已下载：" + j->chan + L"（" + human_size(j->n) + L"）→ " + j->save;
            } else {
                g.note = L"日志下载失败：" + j->chan + L"（HTTP " + std::to_wstring(j->code) + L"）";
            }
            update_status();
            rebuild_state_json();
            ui_bridge_log("log download done bytes=%lld code=%d", j->n, j->code);
            delete j;
            return true;
        }
        case kMsgMacroProg: {
            g_macro_sent = (int)wp;
            if (g_macro_dlg) macro_render();
            rebuild_state_json();
            return true;
        }
        case kMsgMacroDone: {
            MacroJob* j = (MacroJob*)lp;
            if (!j) return true;
            g_macro_sent = j->sent;
            g_macro_ok = j->ok;
            g_macro_running = 0;
            int stopped = (InterlockedCompareExchange(&g_macro_stop_flag, 1, 1) == 1);
            g_macro_note = std::wstring(stopped ? L"宏指令已停止：" : L"宏指令完成：") +
                           std::to_wstring(g_macro_ok) + L"/" + std::to_wstring(g_macro_total) +
                           L" 行已下发 → " + j->chan;
            g.note = g_macro_note;
            update_status();
            rebuild_state_json();
            if (g_macro_dlg) macro_render();
            ui_bridge_log("macro done sent=%d ok=%d total=%d stopped=%d", g_macro_sent, g_macro_ok,
                          g_macro_total, stopped);
            delete j;
            return true;
        }
        case kMsgSfChans: {
            SfChanList* pack = (SfChanList*)lp;
            if (!pack) return true;
            g_sf_chans = pack->names;
            g_sf_chan_kinds = pack->kinds;
            delete pack;
            if (g_sf_chan_cb) {
                SendMessageW(g_sf_chan_cb, CB_RESETCONTENT, 0, 0);
                for (size_t i = 0; i < g_sf_chans.size(); ++i)
                    SendMessageW(g_sf_chan_cb, CB_ADDSTRING, 0, (LPARAM)g_sf_chans[i].c_str());
                int sel = 0;
                bool want_hit = false;
                if (!g_sf_want_chan.empty()) {
                    for (size_t i = 0; i < g_sf_chans.size(); ++i)
                        if (g_sf_chans[i] == g_sf_want_chan) { sel = (int)i; want_hit = true; break; }
                }
                if (!want_hit) {
                    std::wstring fch = term_focus_chan();
                    for (size_t i = 0; i < g_sf_chans.size(); ++i)
                        if (g_sf_chans[i] == fch) { sel = (int)i; break; }
                }
                SendMessageW(g_sf_chan_cb, CB_SETCURSEL, (WPARAM)sel, 0);
                g_sf_chan_idx = sel;
                if (!g_sf_chans.empty()) g_sf_chan = g_sf_chans[(size_t)sel];
                sf_apply_want();
            }
            sf_render();
            update_status();
            rebuild_state_json();
            ui_bridge_log("sendfile chans=%d cur=%s", (int)g_sf_chans.size(),
                          to_utf8(term_focus_chan()).c_str());
            return true;
        }
        case kMsgSfProg: {
            if (g_sf_state != 1) return true;
            // raw 不走 progress；忽略残留的上一笔协议进度（D-04）
            if (g_sf_proto == L"raw 直写") return true;
            g_sf_pct = (int)wp;
            if (g_sf_pct > g_sf_max_pct) g_sf_max_pct = g_sf_pct;
            if (g_sf_prog_total > 0) g_sf_total = g_sf_prog_total;
            g_sf_sent = g_sf_prog_sent;
            sf_render();
            rebuild_state_json();
            return true;
        }
        case kMsgSfDone: {
            if (g_sf_state != 1) return true;
            int ok = (wp == 200 || wp == 202) ? 1 : 0;
            g_sf_state = ok ? 2 : 3;
            if (ok) {
                g_sf_ok++;
                g_sf_pct = 100;
                g_sf_max_pct = 100;
                if (g_sf_total > 0) g_sf_sent = g_sf_total;
            }
            else g_sf_fail++;
            g_sf_msg = g_sf_res_msg;
            sf_log((ok ? L"[完成] " : L"[失败] ") + g_sf_res_msg);
            sf_render();
            update_status();
            rebuild_state_json();
            ui_bridge_log("sendfile done ok=%d code=%d chan=%s proto=%s", ok, (int)wp,
                          to_utf8(g_sf_chan).c_str(), to_utf8(g_sf_proto).c_str());
            return true;
        }
        case kMsgSuProg: {
            if (!g_su_busy) return true;
            g_su_pct = (int)wp;
            g_su_sent = (long long)lp;
            su_render();
            rebuild_state_json();
            return true;
        }
        case kMsgSuDone: {
            if (!g_su_busy) return true;
            int ok = (wp >= 200 && wp < 300) ? 1 : 0;
            g_su_busy = 0;
            g_su_pct = ok ? 100 : g_su_pct;
            g_su_bytes = g_su_res_bytes;
            if (ok) g_su_ok++;
            else g_su_fail++;
            g_su_msg = g_su_res_msg;
            su_log((ok ? L"[完成] " : L"[失败] ") + g_su_res_msg);
            su_render();
            update_status();
            rebuild_state_json();
            ui_bridge_log("shareup done ok=%d code=%d dir=%s bytes=%llu", ok, (int)wp,
                          to_utf8(g_su_dir).c_str(), (unsigned long long)g_su_res_bytes);
            return true;
        }
        case kMsgActBar: {   // S60：/actions 读回来了（自定义板卡动作按钮）
            ActJob* j = (ActJob*)lp;
            if (!j) return true;
            // S75：分屏快速切焦点会同时存在多条在途请求；只认最后一次发起的，
            // 否则旧窗格的慢回包会把当前聚焦窗格的按钮覆盖掉。
            if (j->seq != g_act_seq) {
                if (g_act_loading > 0) g_act_loading--;
                ui_bridge_log("actbar stale seq=%llu cur=%llu chan=%s",
                              (unsigned long long)j->seq, (unsigned long long)g_act_seq,
                              to_utf8(j->chan).c_str());
                delete j;
                return true;
            }
            if (j->ok) {
                g_act_loads++;
                g_act_items = j->items;
                g_act_chan = j->chan;
                g_act_type = j->type;
                layout(hwnd);
            } else {
                g_act_errs++;
                g_act_items.clear();
                g_act_chan = j->chan;
                g_act_type = j->type;
                layout(hwnd);
            }
            if (g_act_loading > 0) g_act_loading--;
            rebuild_state_json();
            ui_bridge_log("actbar load ok=%d chan=%s n=%d", j->ok, to_utf8(j->chan).c_str(),
                          (int)j->items.size());
            delete j;
            return true;
        }
        case kMsgActDone: {   // S60：动作下发有结果了
            ActRun* r = (ActRun*)lp;
            if (!r) return true;
            if (r->ok) {
                g_act_ok++;
                g.note = L"板卡动作：" + r->id + L" 完成" +
                         (r->msg.empty() ? L"" : (L"（" + r->msg + L"）"));
            } else {
                g.note = L"板卡动作：" + r->id + L" 失败：" + r->msg;
            }
            update_status();
            rebuild_state_json();
            ui_bridge_log("actbar run %s ok=%d code=%d", to_utf8(r->id).c_str(), r->ok, r->code);
            delete r;
            return true;
        }
        case kMsgBeDone: {
            BeJob* j = (BeJob*)lp;
            if (!j) return true;
            if (j->ok) {
                g_be_items = j->items;
                g_be_n = (int)j->items.size();
                g_be_loads++;
                g_be_dirty = 0;
                g_be_sel = g_be_items.empty() ? -1 : 0;
                int script_n = 0;
                for (size_t i = 0; i < g_be_items.size(); ++i) script_n += g_be_items[i].script;
                g_be_note = L"已读取 " + g_be_board + L"：" + std::to_wstring(g_be_n) + L" 个按钮（脚本 " +
                            std::to_wstring(script_n) + L" 个可编辑）";
                if (!j->names.empty()) {
                    g_be_names_n = 0;
                    for (size_t i = 0; i < j->names.size() && g_be_names_n < 128; ++i)
                        g_be_names[g_be_names_n++] = j->names[i];
                    if (g_be_board_cb) {
                        SendMessageW(g_be_board_cb, CB_RESETCONTENT, 0, 0);
                        for (int i = 0; i < g_be_names_n; ++i)
                            SendMessageW(g_be_board_cb, CB_ADDSTRING, 0, (LPARAM)g_be_names[i].c_str());
                    }
                }
            } else {
                g_be_err++;
                g_be_note = L"读取失败：" + from_utf8(j->err);
            }
            if (g_be_dlg) be_render();
            update_status();
            rebuild_state_json();
            ui_bridge_log("btn editor load ok=%d n=%d board=%s", j->ok, g_be_n,
                          to_utf8(g_be_board).c_str());
            delete j;
            return true;
        }
        case kMsgBeSaved: {
            BeJob* j = (BeJob*)lp;
            if (!j) return true;
            if (j->ok) {
                g_be_saves++;
                g_be_dirty = 0;
                g_be_note = L"已保存并热同步：" + g_be_board + L" 的脚本按钮";
            } else {
                g_be_err++;
                g_be_note = L"保存失败：" + from_utf8(j->err);
            }
            if (g_be_dlg) be_render();
            update_status();
            rebuild_state_json();
            ui_bridge_log("btn editor save ok=%d code=%d", j->ok, j->code);
            delete j;
            return true;
        }
        case kMsgMd5Done: {
            Md5Job* j = (Md5Job*)lp;
            if (!j) return true;
            if (j->ok) {
                g.file_md5 = from_utf8(j->md5);
                g.file_md5_name = j->name;
                g.file_md5_size = j->size;
                g.note = L"MD5 " + j->name + L" · " + from_utf8(j->md5) + L" · " +
                         human_size(j->size);
            } else {
                g.last_file_err = L"MD5 失败：" + j->name + L"（" + from_utf8(j->err) + L"）";
                g.note = g.last_file_err;
            }
            update_status();
            ui_bridge_log("md5 %s ok=%d %s", to_utf8(j->name).c_str(), j->ok, j->md5);
            delete j;
            return true;
        }
        case kMsgFileOpDone: {
            FileOpJob* j = (FileOpJob*)lp;
            if (!j) return true;
            if (j->ok) {
                g.last_op_err.clear();   // 成功后清掉陈旧错误，避免状态栏被上一条失败盖住
                if (j->op == 1) {
                    g.del_count++;
                    g.note = (j->recursive ? L"已递归删除目录：" : L"已删除：") + to_wide(j->rel);
                } else if (j->op == 2) {
                    g.rename_count++;
                    g.rename_last = to_wide(j->new_name);   // L-55：刷表后按新名重选
                    g.note = L"已重命名：" + to_wide(j->rel) + L" → " + to_wide(j->new_name);
                } else {
                    g.mkdir_count++;
                    g.dir_last = to_wide(j->rel);
                    g.note = L"已新建文件夹：" + to_wide(j->rel);
                }
            } else {
                std::wstring verb = (j->op == 1 ? L"删除" : j->op == 2 ? L"重命名" : L"新建文件夹");
                g.last_op_err = verb + L"失败：" + to_wide(j->rel) +
                                L"（" + from_utf8(j->err) + L"）";
                g.note = g.last_op_err;
            }
            update_status();
            ui_bridge_log("file op=%d recursive=%d rel=%s new=%s ok=%d code=%d err=%s",
                          j->op, j->recursive, j->rel.c_str(), j->new_name.c_str(),
                          j->ok, j->code, j->err);
            if (g.host_probe == 2) start_list_fetch(hwnd, g.host_sel, 1, 1);   // 刷当前目录（quiet）
            delete j;
            return true;
        }
        case kMsgCfgDone: {
            CfgJob* j = (CfgJob*)lp;
            if (!j) return true;
            std::wstring werr = from_utf8(j->err);
            if (j->mode == 0) {
                if (j->ok) {
                    chan_dlg_fill(j->out);
                    if (g_cd_save) EnableWindow(g_cd_save, TRUE);
                    cd_hint(L"已读取后端配置；改完点保存即写回并热加载");
                } else {
                    cd_hint(L"读取失败：" + werr);
                }
            } else if (j->mode == 1) {
                if (j->ok) {
                    g.ch_save_ok++;
                    g.ch_last_err.clear();
                    g.note = L"已保存通道 " + j->f.name + L"（后端已热加载）";
                    if (g_chan_dlg) DestroyWindow(g_chan_dlg);
                    if (g.host_probe == 2) start_list_fetch(hwnd, g.host_sel, 0, 1);
                } else {
                    g.ch_save_fail++;
                    g.ch_last_err = L"保存失败：" + werr;
                    g.note = g.ch_last_err;
                    if (g_cd_save) EnableWindow(g_cd_save, TRUE);
                    cd_hint(g.ch_last_err);
                }
            } else if (j->mode == 2) {
                if (j->ok) {
                    if (!g.cur_chan.empty() && g.cur_chan == j->orig_name) term_unbind();  // 先解绑
                    g.note = L"已删除通道 " + j->orig_name + L"（后端已热加载）";  // 再落提示，别被 term_unbind 覆盖
                    if (g.host_probe == 2) start_list_fetch(hwnd, g.host_sel, 0, 1);
                } else {
                    g.ch_last_err = L"删除失败：" + werr;
                    g.note = g.ch_last_err;
                }
            } else if (j->mode == 3) {
                if (j->ok) {
                    g.ch_enable_ok++;
                    g.note = std::wstring(j->f.enable ? L"已打开通道 " : L"已关闭通道 ") +
                             j->orig_name + L"（后端已应用）";
                    if (g.host_probe == 2) start_list_fetch(hwnd, g.host_sel, 0, 1);
                } else {
                    g.ch_last_err = L"开关通道失败：" + werr;
                    g.note = g.ch_last_err;
                }
            } else if (j->mode == 4) {
                if (j->ok) {
                    g.note = L"配置已重新加载（后端热加载完成）";
                    if (g.host_probe == 2) {
                        start_list_fetch(hwnd, g.host_sel, 0, 1);
                        start_list_fetch(hwnd, g.host_sel, 1, 1);
                        start_list_fetch(hwnd, g.host_sel, 2, 1);
                    }
                } else {
                    g.ch_last_err = L"重新加载失败：" + werr;
                    g.note = g.ch_last_err;
                }
            } else if (j->mode == 5) {
                if (j->ok && !j->extra.empty()) {
                    std::wstring cmd = from_utf8(j->extra);
                    bool wrote = false;
                    if (OpenClipboard(hwnd)) {
                        EmptyClipboard();
                        HGLOBAL hg =
                            GlobalAlloc(GMEM_MOVEABLE, (cmd.size() + 1) * sizeof(wchar_t));
                        if (hg) {
                            wchar_t* dst = (wchar_t*)GlobalLock(hg);
                            if (dst) {
                                memcpy(dst, cmd.c_str(), (cmd.size() + 1) * sizeof(wchar_t));
                                GlobalUnlock(hg);
                                wrote = SetClipboardData(CF_UNICODETEXT, hg) != nullptr;
                            } else {
                                GlobalFree(hg);
                            }
                        }
                        CloseClipboard();
                    }
                    // 回读校验：锁屏 / 无交互桌面时 OpenClipboard 会失败，不能假报“已复制”
                    int got_len = 0;
                    bool same = false;
                    if (wrote && OpenClipboard(hwnd)) {
                        HANDLE h = GetClipboardData(CF_UNICODETEXT);
                        if (h) {
                            const wchar_t* p = (const wchar_t*)GlobalLock(h);
                            if (p) {
                                got_len = (int)wcslen(p);
                                same = (cmd == p);
                                GlobalUnlock(h);
                            }
                        }
                        CloseClipboard();
                    }
                    g.clip_ok = same;
                    g.clip_len = got_len;
                    g.note = same ? (L"已复制 SSH 命令：" + cmd)
                                  : (L"SSH 命令已生成，但剪贴板写入失败（当前桌面不可用）：" + cmd);
                    if (!same) g.ch_last_err = g.note;
                } else {
                    g.ch_last_err = L"复制 SSH 命令失败：" + werr;
                    g.note = g.ch_last_err;
                }
            } else if (j->mode == 8) {
                if (j->ok && !j->info.empty()) {
                    UINT mb = j->extra.empty() ? (MB_OK | MB_ICONINFORMATION)
                                               : (MB_YESNO | MB_ICONINFORMATION);
                    int ans = MessageBoxW(hwnd, j->info.c_str(),
                                          L"入站地址 / 入站 SSH 访问方式", mb);
                    if (!j->extra.empty() && ans == IDYES) {
                        std::wstring cmd = from_utf8(j->extra);
                        bool wrote = false;
                        if (OpenClipboard(hwnd)) {
                            EmptyClipboard();
                            HGLOBAL hg =
                                GlobalAlloc(GMEM_MOVEABLE, (cmd.size() + 1) * sizeof(wchar_t));
                            if (hg) {
                                wchar_t* dst = (wchar_t*)GlobalLock(hg);
                                if (dst) {
                                    memcpy(dst, cmd.c_str(), (cmd.size() + 1) * sizeof(wchar_t));
                                    GlobalUnlock(hg);
                                    wrote = SetClipboardData(CF_UNICODETEXT, hg) != nullptr;
                                } else {
                                    GlobalFree(hg);
                                }
                            }
                            CloseClipboard();
                        }
                        int got_len = 0;
                        bool same = false;
                        if (wrote && OpenClipboard(hwnd)) {
                            HANDLE h = GetClipboardData(CF_UNICODETEXT);
                            if (h) {
                                const wchar_t* p = (const wchar_t*)GlobalLock(h);
                                if (p) {
                                    got_len = (int)wcslen(p);
                                    same = (cmd == p);
                                    GlobalUnlock(h);
                                }
                            }
                            CloseClipboard();
                        }
                        g.clip_ok = same;
                        g.clip_len = got_len;
                        g.note = same ? (L"已复制入站 SSH 命令：" + cmd)
                                      : (L"入站命令已生成，但剪贴板写入失败（当前桌面不可用）：" +
                                         cmd);
                        if (!same) g.ch_last_err = g.note;
                    } else if (j->extra.empty()) {
                        g.note = L"入站信息已显示（共享入站 SSH 未启用）";
                    } else {
                        g.note = L"入站信息已显示（未复制命令）";
                    }
                } else {
                    g.ch_last_err = L"查看入站地址失败：" + werr;
                    g.note = g.ch_last_err;
                }
            }
            update_status();
            /* 入站信息框等模态框关闭后立即刷新 /state 快照：模态期间 UI 定时器被阻塞，
               否则桥接 /state 会继续返回打开前的旧 clip_ok/note。 */
            rebuild_state_json_now();
            ui_bridge_log("cfg job mode=%d ok=%d code=%d err=%s", j->mode, j->ok, j->code, j->err);
            delete j;
            return true;
        }
        case kMsgGCfgDone: {
            GlobalCfgJob* j = (GlobalCfgJob*)lp;
            if (!j) return true;
            std::wstring werr = from_utf8(j->err);
            if (!g_gc_dlg) {
                delete j;
                return true;
            }
            if (j->mode == 0) {
                SYSTEMTIME st{};
                GetLocalTime(&st);
                wchar_t ts[16] = {0};
                swprintf_s(ts, L"%02d:%02d:%02d", st.wHour, st.wMinute, st.wSecond);
                if (j->ok) {
                    gc_fill_form(j);
                    gc_set_busy(false);
                    if (!j->keep_hint.empty()) {
                        gc_hint(j->keep_hint);
                    } else {
                        const wchar_t* save_lbl =
                            (g_gc_tabsel == 1) ? L"保存详细配置" : L"保存基础配置";
                        gc_hint(std::wstring(L"已读取 ") + ts + L" 的配置；改完点「" +
                                save_lbl + L"」即写回并热加载");
                    }
                    g.note = L"全局配置已读取（/config/full）";
                } else {
                    gc_hint(std::wstring(L"读取失败 ") + ts + L"：" + werr);
                    if (g_gc_refresh) EnableWindow(g_gc_refresh, TRUE);
                    g.note = L"全局配置读取失败：" + werr;
                }
            } else {
                gc_set_busy(false);
                if (j->ok) {
                    if (j->mode == 1) {
                        std::wstring keep =
                            L"基础配置已保存，后端已请求热加载（HTTP 端口变更需重启后端）";
                        gc_hint(keep);
                        /* 保存后立即回读 /config/full：同步 raw_actual、详细页与基础页字段，
                           避免继续操作原始 JSON 时用旧缓存覆盖刚保存的修改。 */
                        gc_set_busy(true);
                        start_gc_job(g_main, g.host_sel, 0, GlobalFields(), L"", nullptr, &keep);
                    } else if (j->mode == 3) {
                        std::wstring sn =
                            j->detail_sec_name.empty() ? L"当前分区" : j->detail_sec_name;
                        std::wstring keep = L"已保存「" + sn + L"」并触发热加载";
                        gc_hint(keep);
                        gc_set_busy(true);
                        start_gc_job(g_main, g.host_sel, 0, GlobalFields(), L"", nullptr, &keep);
                    } else {
                        std::wstring keep = L"JSON 原文已保存，后端已请求热加载";
                        gc_hint(keep);
                        /* 原文保存成功后同样回读并重新遮罩：旧实现只改 hint，g_gc_raw_actual
                           仍停在保存前的旧原文，取消勾选会显示过期内容，后续切到详细页也是旧值。 */
                        gc_set_busy(true);
                        start_gc_job(g_main, g.host_sel, 0, GlobalFields(), L"", nullptr, &keep);
                    }
                    g.note = L"全局配置已保存（/config/full，后端已请求热加载）";
                } else {
                    gc_hint(L"保存失败：" + werr);
                    g.note = L"全局配置保存失败：" + werr;
                }
            }
            update_status();
            rebuild_state_json_now();
            ui_bridge_log("global cfg mode=%d ok=%d code=%d err=%s", j->mode, j->ok, j->code,
                          j->err);
            delete j;
            return true;
        }
        case kMsgSerDone: {
            SerJob* j = (SerJob*)lp;
            if (!j) return true;
            on_ser_done(hwnd, j);
            ui_bridge_log("ser job mode=%d ok=%d code=%d err=%s status_reads=%d",
                          j->mode, j->ok, j->code, j->err, g.ser_status_reads);
            delete j;
            return true;
        }
        case WM_DROPFILES: {
            handle_drop((HDROP)wp, hwnd);
            return true;
        }
        case WM_CONTEXTMENU: {
            // 主窗口层面的右键：文件页 / 通道页各自给菜单（列表内右键由 NM_RCLICK 处理）
            int page = g_tab ? TabCtrl_GetCurSel(g_tab) : 0;
            POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
            if (lp == (LPARAM)-1) {
                RECT rc{};
                GetWindowRect(g_list[page == 2 ? 2 : page], &rc);
                pt.x = rc.left + 40;
                pt.y = rc.top + 40;
            }
            if (page == 1 && (HWND)wp == hwnd) {
                show_file_menu(hwnd, pt, false);
                return true;
            }
            if (page == 0 && (HWND)wp == hwnd) {
                show_channel_menu(hwnd, pt, false);
                return true;
            }
            if (page == 2) {   // S31：网络设备页（列表内与空白处都给菜单）
                show_dev_menu(hwnd, pt);
                return true;
            }
            return false;
        }
        case WM_CLOSE: {
            // 点 X：默认隐藏到托盘；取消勾选「关窗时隐藏到托盘」才销毁退出
            if (g_close_to_tray) {
                if (!g_tray_on) tray_add(hwnd);
                tray_hide_main(hwnd);
                rebuild_state_json();   // 真实点 X 后也让 /state 立即反映隐藏状态
                return true;
            }
            return false;
        }
        case kMsgPortsDone: {
            PortsJob* pj = (PortsJob*)lp;
            ports_apply(pj);
            if (g_chan_dlg) cd_fill_ports();
            g.note = g_ports_note;
            return true;
        }
        case kMsgWatchDone: {
            watch_apply((WatchJob*)lp);
            return true;
        }
        case kMsgSeqDone: {
            SeqJob* sj = (SeqJob*)lp;
            if (sj) {
                // 202 = 已排队（后端异步下发）；200 也按成功；其余按失败并带码
                if (sj->code == 202 || sj->code == 200) {
                    ++g_seq_ok;
                    g_seq_note = L"序列已排队下发（HTTP " + std::to_wstring(sj->code) + L"）";
                } else {
                    ++g_seq_err;
                    g_seq_note = L"序列下发失败（HTTP " + std::to_wstring(sj->code) + L"）";
                }
                g.note = g_seq_note;
                if (g_seq_dlg) seq_render();
                rebuild_state_json();
                delete sj;
            }
            return true;
        }
        case kMsgTray: {
            UINT ev = LOWORD(lp);
            if (ev == WM_LBUTTONDBLCLK || ev == NIN_SELECT) {
                ++g_tray_clicks;
                tray_show_main(hwnd);
            } else if (ev == WM_RBUTTONUP || ev == WM_CONTEXTMENU) {
                tray_menu(hwnd);
            }
            return true;
        }
        case WM_DESTROY: {
            tray_remove(hwnd);
            wslog::stop(-1);   // S56：退出前先收掉所有 WebSocket 订阅线程
            // 记住主机来源选择（窗口矩形由 app_main 的 WM_DESTROY 存）
            std::wstring ini = prefs_path();
            if (!ini.empty() && g_host) {
                wchar_t buf[32];
                std::swprintf(buf, 32, L"%d", (int)SendMessageW(g_host, CB_GETCURSEL, 0, 0));
                WritePrivateProfileStringW(L"hosts", L"selected", buf, ini.c_str());
            }
            return false;
        }
        case WM_NOTIFY: {
            if (g_filling) return true;   // 填表期间的 LVN_INSERTITEM 不参与状态刷新
            LPNMHDR h = (LPNMHDR)lp;
            if (h->idFrom == IDC_TAB && h->code == TCN_SELCHANGE) {
                g.tab = TabCtrl_GetCurSel(g_tab);
                if (g.mkdir_open) file_mkdir_cancel(hwnd);   // 切页自动收起未提交的名字输入
                layout(hwnd);
                g.note = tab_tip_text(g.tab);
                update_status();
                if (g.host_probe == 2)
                    start_list_fetch(hwnd, g.host_sel, g.tab, 0, g.tab == 2 ? 1 : 0);  // 切页即拉该页真值
                if (g.tab == 1) {
                    update_file_path_ui();
                    update_file_state();
                } else if (g.tab == 0) {
                    HWND ft = (g_panes > 1 && g_pane_focus && IsWindowVisible(g_pane_focus)) ? g_pane_focus : g_term;
                    if (ft) SetFocus(ft);   // 从文件/网络页切回终端，焦点直接进当前会话
                }
            } else if (h->idFrom == IDC_CH_LIST && h->code == NM_RCLICK) {
                // 点中某行 → 单通道菜单；点在空白 → 全部/全局菜单。不能只看旧选中行。
                HWND lv = h->hwndFrom;
                LPNMITEMACTIVATE ia = (LPNMITEMACTIVATE)lp;
                int idx = ia ? ia->iItem : -1;
                bool item_mode = idx >= 0;
                if (item_mode) {
                    LVITEMW sel{};
                    sel.mask = LVIF_STATE;
                    sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                    sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                    if (g_panes > 1) {
                        // 分屏：右键只挪选中行给菜单用，不能把通道从别的屏抢过来
                        g_pane_sel_sync = true;
                        SendMessageW(lv, LVM_SETITEMSTATE, (WPARAM)idx, (LPARAM)&sel);
                        g_pane_sel_sync = false;
                        g.ch_sel = idx;
                        std::wstring nm, tp;
                        int on = 0;
                        if (read_selected_channel(&nm, &tp, &on)) g.sel_name = nm;   // 挡住定时器误绑定
                    } else {
                        SendMessageW(lv, LVM_SETITEMSTATE, (WPARAM)idx, (LPARAM)&sel);
                        g.ch_sel = idx;
                        term_sync_selection();
                    }
                    update_status();
                } else {
                    // 空白右键：清掉列表蓝条，避免菜单写“未选中通道”但行还高亮
                    g.ch_sel = -1;
                    ListView_SetItemState(lv, -1, 0, LVIS_SELECTED | LVIS_FOCUSED);
                    update_status();
                }
                POINT pt{};
                GetCursorPos(&pt);
                show_channel_menu(hwnd, pt, item_mode);
                if (g_panes > 1) PostMessageW(hwnd, kMsgPaneSelRestore, 0, 0);
                return true;
            } else if (h->idFrom == IDC_CH_LIST + 20 && h->code == NM_RCLICK) {
                LPNMITEMACTIVATE ia = (LPNMITEMACTIVATE)lp;
                if (ia && ia->iItem >= 0) {
                    LVITEMW sel{};
                    sel.mask = LVIF_STATE;
                    sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                    sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                    SendMessageW(g_list[2], LVM_SETITEMSTATE, (WPARAM)ia->iItem, (LPARAM)&sel);
                    g.dev_sel = ia->iItem;
                }
                POINT pt{};
                GetCursorPos(&pt);
                show_dev_menu(hwnd, pt);
                return true;
            } else if (h->idFrom == IDC_CH_LIST + 10 && h->code == NM_DBLCLK) {
                // 文件页双击：目录进入；文件下载到本地后打开
                LPNMITEMACTIVATE ia = (LPNMITEMACTIVATE)lp;
                if (ia && ia->iItem >= 0) {
                    LVITEMW sel{};
                    sel.mask = LVIF_STATE;
                    sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                    sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                    SendMessageW(g_list[1], LVM_SETITEMSTATE, (WPARAM)ia->iItem, (LPARAM)&sel);
                    g.file_sel = ia->iItem;
                    update_status();
                    file_open_selected();
                }
                return true;
            } else if (h->idFrom == IDC_CH_LIST && h->code == NM_DBLCLK) {
                std::wstring nm, tp;
                int online = 0;
                if (read_selected_channel(&nm, &tp, &online)) {
                    chan_dialog_open(hwnd, false, nm, tp);
                    g.note = L"双击打开通道参数：" + nm;
                    update_status();
                }
                return true;
            } else if (h->idFrom == IDC_CH_LIST && h->code == LVN_KEYDOWN) {
                NMLVKEYDOWN* k = (NMLVKEYDOWN*)lp;
                if (k->wVKey == VK_RETURN) {
                    std::wstring nm, tp;
                    int online = 0;
                    if (read_selected_channel(&nm, &tp, &online))
                        chan_dialog_open(hwnd, false, nm, tp);
                    return true;
                }
                if (k->wVKey == VK_DELETE) {
                    chan_handle_command(hwnd, CMD_CH_DELETE);
                    return true;
                }
                return false;
            } else if (h->idFrom == IDC_CH_LIST + 10 && h->code == LVN_KEYDOWN) {
                // 文件页键盘操作：Enter 进目录、Backspace 回上级（桥接无 dblclick，键盘可测）
                NMLVKEYDOWN* k = (NMLVKEYDOWN*)lp;
                if (k->wVKey == VK_RETURN) file_open_selected();
                else if (k->wVKey == VK_BACK) file_go_up();
                return true;
            } else if (h->idFrom == IDC_CH_LIST || h->idFrom == IDC_CH_LIST + 10 ||
                       h->idFrom == IDC_CH_LIST + 20) {
                // 只认选中变化 / 单击。BEGINSCROLL/SETFOCUS/CUSTOMDRAW 等也会进 WM_NOTIFY，
                // 若一律 term_sync → Post FocusOwner，会跟列表抢焦点，表现为会话敲不进字。
                if (h->idFrom == IDC_CH_LIST) {
                    if (h->code != LVN_ITEMCHANGED && h->code != NM_CLICK) return false;
                    if (h->code == LVN_ITEMCHANGED) {
                        NMLISTVIEW* nv = (NMLISTVIEW*)lp;
                        if (!nv || !(nv->uChanged & LVIF_STATE)) return false;
                        if (!((nv->uNewState ^ nv->uOldState) & LVIS_SELECTED)) return false;
                        if (!(nv->uNewState & LVIS_SELECTED)) return false;  // 只处理“被选中”
                    }
                    ui_bridge_log("ch notify code=%d sync=%d click=%d", (int)h->code,
                                  g_pane_sel_sync ? 1 : 0, g_chan_click ? 1 : 0);
                    if (g_pane_sel_sync) return true;   // 程序同步焦点屏的选中行，不当作“用户点通道”
                    HWND lv = h->hwndFrom;
                    int idx = ListView_GetNextItem(lv, -1, LVNI_SELECTED);
                    g.ch_sel = idx;
                    g_chan_click = (h->code == NM_CLICK) ||
                                  ((GetAsyncKeyState(VK_LBUTTON) & 0x8000) != 0);
                    term_sync_selection();   // 选中通道 = 绑定终端会话（行文字全从列表真值读）
                    g_chan_click = false;
                    update_status();
                    return false;
                }
                if (g_pane_sel_sync) return true;
                if (h->code != LVN_ITEMCHANGED && h->code != NM_CLICK && h->code != NM_DBLCLK)
                    return false;
                HWND lv = h->hwndFrom;
                int idx = ListView_GetNextItem(lv, -1, LVNI_SELECTED);
                if (h->idFrom == IDC_CH_LIST + 10) {
                    g.file_sel = idx;
                } else {
                    g.dev_sel = idx;
                }
                update_status();
            }
            return false;
        }
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            int code = HIWORD(wp);
            if (id == IDC_TB_SEARCH && code == EN_CHANGE) {
                int slen = GetWindowTextLengthW(g_search);
                std::wstring sbuf((size_t) slen + 1, L'\0');
                if (slen > 0) GetWindowTextW(g_search, &sbuf[0], slen + 1);
                sbuf.resize((size_t) (slen > 0 ? wcslen(sbuf.c_str()) : 0));
                g.search = to_utf8(sbuf.c_str());
                // S84：输入即查找，不再“只存字符串、什么都不发生”。
                // 搜索框的真实职责是终端回看查找（F3 跳转），因此同步高亮命中行。
                std::wstring q = sbuf;
                if (q != g.find_q) {
                    g.find_q = q;
                    term_find_rebuild();
                    if (q.empty()) {
                        g.note = L"查找：输入关键字即时高亮，F3 跳到下一处";
                    } else if (g.find_hits > 0) {
                        g.note = L"查找「" + q + L"」：命中 " + std::to_wstring(g.find_hits) +
                                 L" 行，F3 跳转";
                    } else {
                        g.note = L"查找「" + q + L"」：未找到";
                    }
                    update_status();
                    term_invalidate();
                }
                return true;
            }
            if (id == IDC_TB_SEARCH) return false;  // 其它输入事件交回默认
            // 文档消息泵里 IsDialogMessageW 会把列表上的 Enter/Esc 转成 IDOK/IDCANCEL，
            // 文件页据此做目录导航（与鼠标双击等价，且键盘可测）
            if (id == IDOK || id == IDCANCEL) {
                // inline 输入态优先：Enter 提交改名、Esc 取消（不依赖焦点是否在输入框）
                if (g.mkdir_open) {
                    if (id == IDOK) file_mkdir_commit(hwnd);
                    else file_mkdir_cancel(hwnd);
                    return true;
                }
                if (g_tab && TabCtrl_GetCurSel(g_tab) == 1) {
                    if (id == IDOK) file_open_selected();
                    else file_go_up();
                    return true;
                }
                return false;
            }
            // S20：串口开关面（行尾 / DTR / RTS / Break / 时间戳 / 磁盘日志 / 开-关 / 重连）
            // 编码下拉 IDC_ENC_COMBO 已在上面单独处理（勿再塞进本区间）。
            if (id >= IDC_SER_LE && id <= IDC_SER_RECON) {
                switch (id) {
                    case IDC_SER_LE: {
                        int sel = (int)SendMessageW(g_ser_le, CB_GETCURSEL, 0, 0);
                        std::wstring le = sel == 1 ? L"cr" : (sel == 2 ? L"crlf" : L"lf");
                        // 先写入焦点通道缓存，等 /serial/configure 回包前 Enter 已用新行尾
                        chan_line_ending_put(term_focus_chan(), le);
                        g.ser_le = le;
                        g.note = std::wstring(L"正在设置行尾：") +
                                 (le == L"cr" ? L"CR" : (le == L"crlf" ? L"CRLF" : L"LF")) + L"…";
                        update_status();
                        ser_start(hwnd, 5, g.ser_ts, 0, le);
                        break;
                    }
                    case IDC_SER_DTR:
                        ser_start(hwnd, 4, g.ser_dtr ? 0 : 1, g.ser_rts, L"");
                        break;
                    case IDC_SER_RTS:
                        ser_start(hwnd, 4, g.ser_dtr, g.ser_rts ? 0 : 1, L"");
                        break;
                    case IDC_SER_BRK:
                        ser_start(hwnd, 3, 0, 0, L"");
                        break;
                    case IDC_SER_TS: {
                        int on = SendMessageW(g_ser_ts, BM_GETCHECK, 0, 0) == BST_CHECKED;
                        ser_start(hwnd, 5, on, 0, chan_line_ending_of(term_focus_chan()));
                        break;
                    }
                    case IDC_SER_DISK: {
                        int on = SendMessageW(g_ser_disk, BM_GETCHECK, 0, 0) == BST_CHECKED;
                        ser_start(hwnd, 6, on, 0, L"");
                        break;
                    }
                    case IDC_SER_POWER:
                        ser_start(hwnd, g.ser_open == 1 ? 2 : 1, 0, 0, L"");
                        break;
                    case IDC_SER_RECON:
                        ser_start(hwnd, 7, 0, 0, L"");
                        break;
                    default: break;
                }
                return true;
            }
            if (id == IDC_ENC_COMBO) {
                // 曾与 IDC_ACT_MORE 同号：点 UTF-8 被当成「更多」弹到左上角。
                if (code == CBN_SELCHANGE) apply_term_enc((int)SendMessageW(g_enc, CB_GETCURSEL, 0, 0));
                return true;
            }
            if (id == IDC_ACT_MORE) {   // S64：「更多 ▾」→ 列出这一排没排上的板卡按钮
                actbar_more_menu(hwnd);
                return true;
            }
            // 板卡按钮（会话框顶部）：固定 4 个只记录与提示；自定义动作按钮真下发 /action
            if (id >= IDC_TERM_ACT_FIRST && id <= IDC_TERM_ACT_LAST) {
                const wchar_t* names[4] = {L"电源", L"复位", L"串口", L"网口"};
                int i = (int)id - IDC_TERM_ACT_FIRST;
                if (i >= 4 && i < 4 + kActBarMax) {
                    // S60：用户在「板卡按钮编辑器…」里配的 script 按钮 → POST /action
                    int k = i - 4;
                    // S64：这一排的最后一位可能是「更多 ▾」（启用项超过 8 个时），它不开动作、开菜单
                    // 只用布局留下的 slot：勿再按另一套宽度重算 more，以免和屏上按钮错位。
                    if (g_act_more_slot >= 0 && k == g_act_more_slot) {
                        actbar_more_menu(hwnd);
                        return true;
                    }
                    // 与 layout 同一口径：按条带顺序（含未启用）取项
                    int enc_band = (g_enc && IsWindowVisible(g_enc)) ? MulDiv(90, g.dpi, 96) : 0;
                    ActPlan plan = actbar_plan(term_client_w() - enc_band);
                    if (k < plan.n_show && k < (int)plan.src.size()) {
                        size_t ti = plan.src[(size_t)k];
                        const BtnRec& r = g_act_items[ti];
                        if (!r.en) {
                            g.note = L"「" + r.label +
                                     L"」未启用，请在板卡按钮编辑器勾选「启用该按钮」后保存";
                            update_status();
                            term_return_focus();
                            return true;
                        }
                        // S75：按钮属于动作栏当前显示的通道，不能按下发时主会话的通道算
                        actbar_run(hwnd, g_act_chan, from_utf8(r.id),
                                   chan_is_ssh(g_act_type) ? 1 : 0);
                        ui_bridge_log("actbar click %s chan=%s", r.id.c_str(),
                                      to_utf8(g_act_chan).c_str());
                    } else {
                        term_return_focus();
                    }
                    return true;
                }
                g.board_last = (int)id;
                g.board_count++;
                g.note = std::wstring(L"板卡：") + (i < 4 ? names[i] : L"按钮");
                update_status();
                ui_bridge_log("board button %u (%d)", id, i);
                term_return_focus();
                return true;
            }
            if (id == IDC_DEV_SCAN && code == BN_CLICKED) {
                if (g.host_probe != 2) {
                    g.note = L"主机来源不可达，先恢复连接再扫描局域网";
                    update_status();
                    return true;
                }
                if (list_busy[2]) {
                    g.note = L"网络页正在刷新/扫描，稍候再看结果";
                    update_status();
                    return true;
                }
                wchar_t rv[128] = {0};
                if (g_dev_range) GetWindowTextW(g_dev_range, rv, 128);
                g.dev_range = rv[0] ? rv : L"本机局域网";
                g.dev_scan_note = L"正在扫描局域网…";
                if (g_dev_count_lbl) SetWindowTextW(g_dev_count_lbl, g.dev_scan_note.c_str());
                g.note = L"正在扫描局域网（EADK1 18071 + SSHBM1 38472）…";
                start_list_fetch(hwnd, g.host_sel, 2, 0, 1, 1500);
                update_status();
                ui_bridge_log("dev scan range=%s", to_utf8(g.dev_range).c_str());
                return true;
            }
            if (id == IDC_DEV_RANGE && code == CBN_SELCHANGE) {
                int sel = (int)SendMessageW(g_dev_range, CB_GETCURSEL, 0, 0);
                wchar_t rv[128] = {0};
                if (sel >= 0) SendMessageW(g_dev_range, CB_GETLBTEXT, sel, (LPARAM)rv);
                g.dev_range = rv[0] ? rv : L"本机局域网";
                g.note = std::wstring(L"扫描范围：") + g.dev_range;
                update_status();
                ui_bridge_log("dev range=%s", to_utf8(g.dev_range).c_str());
                return true;
            }
            if (id == IDC_CH_HOST_COMBO && code == CBN_SELCHANGE) {
                int sel = (int)SendMessageW(g_host, CB_GETCURSEL, 0, 0);
                wchar_t hv[128] = {0};
                if (sel >= 0) SendMessageW(g_host, CB_GETLBTEXT, sel, (LPARAM)hv);
                host_layout_save();  // 切走前记下本主机分屏通道布局
                g.host_sel = sel < 0 ? 0 : sel;
                if (g.host_sel >= kHostCount) g.host_sel = 0;
                g.note = std::wstring(L"主机来源：") + hv;
                // 换来源 = 换后端：文件目录与终端游标都归零，避免拿旧主机的游标去读新主机
                g.tftp_path.clear();
                g.file_rows = 0;
                g.dev_rows = 0;
                // 清当前绑定，等新主机 /boards 后按该主机记忆恢复（避免按列表顺序重排）。
                g_chan_list_real = false;
                wslog::stop(-1);
                g.cur_chan.clear();
                g.cur_type.clear();
                g.cur_online = 0;
                g.sel_name.clear();
                g.term_log.clear();
                g.term_ansi.clear();
                g.term_ansi_pend.clear();
                g.scroll_off = 0;
                g.log_epoch = 0;
                g.log_seen = 0;
                for (int i = 0; i < 4; ++i) {
                    if (!g_pane[i]) continue;
                    PaneView* pv = pane_view(g_pane[i]);
                    pane_reset_chan(pv, L"");
                    pending_clear(i);
                }
                g.note = std::wstring(L"主机来源：") + hv + L" · 等待恢复布局";
                update_status();
                start_host_probe(hwnd, g.host_sel);   // 切换即探活，不做假
                return true;
            }
            if (id >= IDC_TB_SVC_FILE && id <= IDC_TB_SVC_CONFIG) {
                if (id == IDC_TB_SVC_CONFIG) {
                    g.note = L"全局配置…";
                    global_cfg_dialog_open(hwnd);
                } else {
                    // S76：服务按钮落到三个分组窗口
                    if (id == IDC_TB_SVC_FILE) ctl_open_group(hwnd, 1, 0);       // 文件：Share/TFTP/NFS
                    else if (id == IDC_TB_SVC_TCPFWD) ctl_open_group(hwnd, 2, 0); // 网络：TCP 转发
                    else if (id == IDC_TB_SVC_TUNNEL) ctl_open_group(hwnd, 2, 1); // 网络：隧道
                    else ctl_open_group(hwnd, 0, 0);                              // 控制：继电器
                }
                return true;
            }
            if (id >= IDC_TB_NEW && id <= IDC_TB_COLLAPSE_LEFT) {
                int i = id - IDC_TB_NEW;
                g.clicks[i]++;
                if (id == IDC_TB_CLEAR) {
                    // 清屏 = 只清当前焦点窗格本地显示（不动后端；分屏不清错屏）
                    term_clear_focus_display();
                } else if (id == IDC_TB_COLLAPSE_LEFT) {
                    // S79：窄窗不再自动收起，按钮只负责手动收起 / 展开。
                    g.left_collapsed = !g.left_collapsed;
                    g.note = g.left_collapsed ? L"左栏已收起" : L"左栏已展开";
                    layout(hwnd);
                } else if (id == IDC_TB_REFRESH) {
                    start_list_fetch(hwnd, g.host_sel, 0);
                    start_list_fetch(hwnd, g.host_sel, 1);
                    start_list_fetch(hwnd, g.host_sel, 2, 0, 1);   // 刷新 = 三页一起重拉，网络页带扫描
                } else if (id == IDC_TB_RECONNECT) {
                    // 工具栏按钮与菜单/托盘共用同一条命令，避免两条实现漂移。
                    PostMessageW(hwnd, WM_COMMAND, MAKEWPARAM(CMD_VIEW_RECONNECT, 0), 0);
                } else if (id == IDC_TB_DISCONNECT) {
                    PostMessageW(hwnd, WM_COMMAND, MAKEWPARAM(CMD_VIEW_DISCONNECT, 0), 0);
                } else if (id == IDC_TB_NEW) {
                    // S42：v3 的「新建」是开新建通道对话框；v4 之前这个按钮只 ++clicks_new 什么都不做（点了没反应）
                    chan_dialog_open(hwnd, true, L"", L"串口");
                    g.note = L"新建通道…（类型可在对话框里切串口 / SSH）";
                }
                update_status();
                ui_bridge_log("command %u (%d)", id, i);
                return true;
            }
            // 文件页命令（右键菜单 / 快捷键 / 桥接 command 都落到这里，真动作不空转）
            if ((id >= CMD_FILE_CTX_FIRST && id <= CMD_FILE_CTX_LAST) ||
                id == CMD_FILE_UPLOAD_BOARD || id == CMD_FILE_UPLOAD_COMMON ||
                id == CMD_FILE_CTX_FIRST + 100 || id == CMD_FILE_CTX_FIRST + 101 ||
                id == IDC_FILE_UPLOAD || id == IDC_FILE_DOWNLOAD || id == IDC_FILE_MKDIR ||
                id == IDC_FILE_DELETE || id == IDC_FILE_REFRESH || id == IDC_FILE_UP) {
                if (id == IDC_FILE_UP) {
                    file_go_up();
                } else if (id == IDC_FILE_REFRESH) {
                    if (g.host_probe == 2) {
                        g.last_file_err.clear();
                        g.note = L"正在刷新共享目录…";
                        update_status();
                        start_list_fetch(hwnd, g.host_sel, 1);
                        update_file_state();
                    } else {
                        g.note = L"刷新文件页：当前主机尚未连通";
                        update_status();
                    }
                } else if (id == CMD_FILE_CTX_UPLOAD || id == IDC_FILE_UPLOAD) {
                    pick_upload_files(hwnd);
                } else if (id == CMD_FILE_CTX_OPEN) {
                    file_open_selected();
                } else if (id == CMD_FILE_CTX_RENAME) {
                    file_rename_begin(hwnd);
                } else if (id == CMD_FILE_UPLOAD_BOARD) {
                    std::wstring ch = term_focus_chan();
                    if (ch.empty()) {
                        g.note = L"上传到通道目录：先在通道页选中一个通道";
                    } else {
                        pick_upload_files(hwnd, ch);
                    }
                } else if (id == CMD_FILE_UPLOAD_COMMON) {
                    pick_upload_files(hwnd, L"common");
                } else if (id == CMD_FILE_CTX_DOWNLOAD || id == IDC_FILE_DOWNLOAD) {
                    start_download_selected(hwnd);
                } else if (id == CMD_FILE_CTX_MD5) {
                    request_md5_selected(hwnd);
                } else if (id == CMD_FILE_CTX_OPEN_EXPL) {
                    std::wstring dir = download_dir();
                    std::wstring arg = L"/select,\"" + dir + L"\"";
                    if ((INT_PTR)ShellExecuteW(hwnd, L"open", L"explorer.exe", arg.c_str(), nullptr,
                                               SW_SHOWNORMAL) > 32) {
                        g.note = L"已在资源管理器打开下载目录";
                    } else {
                        g.note = L"打开资源管理器失败";
                    }
                } else if (id == CMD_FILE_CTX_FIRST + 100) {
                    start_list_fetch(hwnd, g.host_sel, 1);
                } else if (id == CMD_FILE_CTX_FIRST + 101) {
                    file_go_up();
                } else if (id == CMD_FILE_CTX_MKDIR || id == IDC_FILE_MKDIR) {
                    file_mkdir_begin(hwnd);
                } else if (id == CMD_FILE_CTX_DELETE || id == IDC_FILE_DELETE) {
                    file_delete_selected(hwnd);
                }
                update_status();
                ui_bridge_log("file command %u", id);
                return true;
            }
            // 桥接的 set_text/select 会以「子控件 id + lParam=控件句柄」补发 WM_COMMAND 通知，
            // 这不是菜单命令：不能记 menu_last、更不能覆盖用户刚看到的提示（S18 截图暴露）
            if (lp != 0 && GetDlgCtrlID((HWND)lp) == (int)LOWORD(wp)) {
                ui_bridge_log("child notify %u", id);
                return true;
            }
            if (chan_handle_command(hwnd, id)) return true;   // S19：通道增删改 / 开关 / 复制 SSH
            if (id >= kCmdThemeBase && id < kCmdThemeBase + (UINT)sb3::theme::count()) {   // S43：主题
                theme_apply_idx(hwnd, (int)(id - kCmdThemeBase));
                return true;
            }
            if (id >= 1000 && id < 6000) {
                g.menu_last = (int)id;
                g.note = L"菜单命令 " + std::to_wstring(id);
                if (id == CMD_VIEW_REFRESH) {
                    start_list_fetch(hwnd, g.host_sel, 0);
                    start_list_fetch(hwnd, g.host_sel, 1);
                    start_list_fetch(hwnd, g.host_sel, 2, 0, 1, 1500);
                    g.note = L"菜单：刷新通道列表";
                } else if (id == CMD_VIEW_SPLIT_1 || id == CMD_VIEW_SPLIT_2_LR ||
                           id == CMD_VIEW_SPLIT_2 || id == CMD_VIEW_SPLIT_4 ||
                           id == CMD_VIEW_SPLIT_3_L2R1 || id == CMD_VIEW_SPLIT_3_L1R2) {
                    // S44/S72/S92：单/双/三/四窗格；三分屏用 lr 区分左二右一 / 左一右二
                    int n = 1;
                    bool lr = false;
                    if (id == CMD_VIEW_SPLIT_2 || id == CMD_VIEW_SPLIT_2_LR) {
                        n = 2;
                        lr = (id == CMD_VIEW_SPLIT_2_LR);
                    } else if (id == CMD_VIEW_SPLIT_3_L2R1 || id == CMD_VIEW_SPLIT_3_L1R2) {
                        n = 3;
                        lr = (id == CMD_VIEW_SPLIT_3_L1R2);
                    } else if (id == CMD_VIEW_SPLIT_4) {
                        n = 4;
                    }
                    term_set_panes(n, true, lr);
                    g.menu_last = (int)id;
                } else if (id == CMD_VIEW_RECONNECT) {
                    std::wstring ch = term_focus_chan();
                    if (ch.empty()) {
                        g.note = L"重连：未选择通道";
                    } else {
                        std::wstring ty =
                            chan_is_ssh(term_focus_type()) ? L"ssh" : L"serial";
                        // S87：走 /reconnect（串口重开 / SSH 重拨）；mode 7 会先确保 enable=true。
                        start_cfg_job(hwnd, 7, ch, ty, ChanFields());
                        start_host_probe(hwnd, g.host_sel);
                        term_focus_reload_log(hwnd);
                        g.note = L"重连：" + ch;
                    }
                } else if (id == CMD_VIEW_DISCONNECT) {
                    std::wstring ch = term_focus_chan();
                    if (ch.empty()) {
                        term_unbind();
                        g.note = L"断开：未选择通道";
                    } else {
                        std::wstring ty =
                            chan_is_ssh(term_focus_type()) ? L"ssh" : L"serial";
                        ChanFields f;
                        f.enable = false;
                        // S87：真断开＝后端 enable=false（停 bridge），不只是清本地终端显示。
                        // 保留当前通道/终端缓冲，状态置离线；用户可直接点「重连」把通道拉回来。
                        start_cfg_job(hwnd, 3, ch, ty, f);
                        int pi = pane_focus_index();
                        if (g_panes > 1 && pi > 0 && pi < 4 && g_pane[pi])
                            pane_view(g_pane[pi])->online = false;
                        else
                            g.cur_online = 0;
                        g.note = L"正在断开通道：" + ch + L"（终端缓冲保留）";
                        update_status();
                    }
                } else if (id == CMD_FILE_EXIT) {
                    DestroyWindow(hwnd);          // WM_DESTROY 里存窗口矩形并 PostQuitMessage
                } else if (id == CMD_SVC_RELAY) {
                    ctl_open_group(hwnd, 0, 0);
                } else if (id == CMD_SVC_FILE_SERVICE) {
                    ctl_open_group(hwnd, 1, 0);
                } else if (id == CMD_SVC_TCP_FORWARD) {
                    ctl_open_group(hwnd, 2, 0);
                } else if (id == CMD_SVC_TUNNEL) {
                    ctl_open_group(hwnd, 2, 1);
                } else if (id == CMD_MORE_MACRO_EDIT) {
                    open_macro_dialog(hwnd);
                } else if (id == CMD_SVC_SEND_FILE) {
                    open_send_file(hwnd, term_focus_chan());
                } else if (id >= CMD_TERM_SENDFILE_XMODEM && id <= CMD_TERM_SENDFILE_RAW) {
                    // S89：桌面补回 ZMODEM 入口，与网页右键保持一致；协议层仍由后端返回
                    // 明确失败，不伪装成功。
                    static const wchar_t* kProtoByCmd[] = {L"xmodem", L"ymodem", L"kermit",
                                                           L"srec", L"zmodem", L"raw 直写"};
                    int pi = (int)id - (int)CMD_TERM_SENDFILE_XMODEM;
                    if (pi < 0 || pi >= (int)(sizeof(kProtoByCmd) / sizeof(kProtoByCmd[0])) ||
                        !kProtoByCmd[pi]) {
                        g.note = L"未知发送协议";
                        update_status();
                        return true;
                    }
                    open_send_file(hwnd, term_focus_chan(), kProtoByCmd[pi]);
                } else if (id == CMD_TERM_UPLOAD_BOARD) {
                    open_share_upload(hwnd, false);
                } else if (id == CMD_TERM_UPLOAD_COMMON) {
                    open_share_upload(hwnd, true);
                } else if (id == CMD_SVC_SEND_KEYS) {
                    seq_open(hwnd);
                } else if (id == CMD_TOOL_WATCH_TOGGLE) {
                    g_watch_enabled = !g_watch_enabled;
                    std::wstring ini = prefs_path();
                    if (!ini.empty())
                        WritePrivateProfileStringW(L"watch", L"serial",
                                                   g_watch_enabled ? L"1" : L"0", ini.c_str());
                    if (!g_watch_enabled) {
                        g_watch_note = L"串口监听：已关闭";
                        g.note = g_watch_note;
                    } else {
                        g_watch_baselined = false;   // 重新开就重取基线，不把这段时间的插拔算成新事件
                        g_watch_note = L"串口监听：已开启（3s 轮询）";
                        g.note = g_watch_note;
                    }
                    menu_sync_checks(hwnd);
                    update_status();
                    rebuild_state_json();
                } else if (id == CMD_TOOL_FOLLOW_TOGGLE) {
                    g_follow_enabled = !g_follow_enabled;
                    std::wstring ini = prefs_path();
                    if (!ini.empty())
                        WritePrivateProfileStringW(L"watch", L"follow",
                                                   g_follow_enabled ? L"1" : L"0", ini.c_str());
                    g.note = g_follow_enabled ? L"自动跟随：已开启（只跟 running，3s 冷却）"
                                              : L"自动跟随：已关闭";
                    g_follow_last = g_follow_last.empty() ? L"" : g_follow_last;
                    menu_sync_checks(hwnd);
                    update_status();
                    rebuild_state_json();
                } else if (id == CMD_SVC_BTN_EDITOR) {
                    ctl_open_group(hwnd, 0, 1);
                } else if (id == CMD_SVC_SHARE) {
                    ctl_open_group(hwnd, 1, 0);
                } else if (id == CMD_SVC_CTL) {
                    ctl_open_group(hwnd, 0, 0);
                } else if (id == CMD_SVC_BIND) {
                    ctl_open_group(hwnd, 0, 2);
                } else if (id == CMD_SVC_BOARD_BUTTONS) {
                    ctl_open_group(hwnd, 0, 1);
                } else if (id == CMD_TRAY_SHOW) {
                    tray_show_main(hwnd);
                } else if (id == CMD_TRAY_OPEN_WEB) {
                    tray_open_url(L"/");
                    g.note = L"托盘：已在浏览器打开 /";
                } else if (id == CMD_TRAY_OPEN_AGENT) {
                    tray_open_agent_url();
                    g.note = L"托盘：已用外网 IP 打开 /agent-help";
                } else if (id == CMD_TRAY_OPEN_MGR) {
                    if (tray_open_shell(L"windows_manager.exe")) {
                        g.note = L"托盘：启动 windows_manager.exe";
                    } else {
                        tray_open_url(L"/");
                        g.note = L"托盘：未附带 windows_manager.exe，已打开 Web 管理页";
                    }
                } else if (id == CMD_TRAY_ISSUES) {
                    ShellExecuteW(nullptr, L"open", kTrayIssuesUrl, nullptr, nullptr, SW_SHOWNORMAL);
                    g.note = L"托盘：已打开 Issues 页面";
                } else if (id == CMD_TRAY_HOME) {
                    ShellExecuteW(nullptr, L"open", kTrayHomeUrl, nullptr, nullptr, SW_SHOWNORMAL);
                    g.note = L"托盘：已打开项目主页";
                } else if (id == CMD_TRAY_AUTOSTART) {
                    g_tray_autostart = !autostart_on();
                    autostart_apply(g_tray_autostart);
                    g.note = g_tray_autostart ? L"已设为开机自启" : L"已取消开机自启";
                    g_tray_note = g.note;
                } else if (id == CMD_TRAY_UPGRADE) {
                    tray_open_url(L"/config#update");
                    g.note = L"托盘：已打开升级页 /config#update";
                } else if (id == CMD_TRAY_HIDE || id == CMD_FILE_HIDE_TRAY) {
                    tray_hide_main(hwnd);
                } else if (id == CMD_TRAY_EXIT) {
                    DestroyWindow(hwnd);
                } else if (id == CMD_FILE_TRAY_TOGGLE) {
                    g_close_to_tray = !g_close_to_tray;
                    std::wstring ini = prefs_path();
                    if (!ini.empty())
                        WritePrivateProfileStringW(L"window", L"close_to_tray",
                                                   g_close_to_tray ? L"1" : L"0", ini.c_str());
                    g.note = g_close_to_tray ? L"关窗行为：隐藏到托盘（默认）"
                                             : L"关窗行为：直接退出";
                } else if (id == CMD_VIEW_STATUS_TOGGLE) {
                    // S53：v3 视图菜单「显示状态栏」——勾选显隐，宽度不改，其余控件重排
                    g_status_show = !g_status_show;
                    std::wstring ini = prefs_path();
                    if (!ini.empty())
                        WritePrivateProfileStringW(L"window", L"status_show",
                                                   g_status_show ? L"1" : L"0", ini.c_str());
                    menu_sync_checks(hwnd);
                    layout(hwnd);
                    g.note = g_status_show ? L"状态栏：已显示（四段：汇总 / 当前 / 动作 / 最近）"
                                           : L"状态栏：已隐藏（视图菜单可再开）";
                } else if (id == CMD_VIEW_CARET_BLINK) {
                    // S63：光标闪烁开关（默认关）。关掉后光标常亮，界面不再有 500ms 的定时重绘
                    g_caret_blink = !g_caret_blink;
                    g.caret_on = true;
                    std::wstring ini = prefs_path();
                    if (!ini.empty())
                        WritePrivateProfileStringW(L"view", L"caret_blink",
                                                   g_caret_blink ? L"1" : L"0", ini.c_str());
                    menu_sync_checks(hwnd);
                    term_invalidate();
                    g.note = g_caret_blink ? L"光标闪烁：已开启（500ms 一次）"
                                           : L"光标闪烁：已关闭（光标常亮，界面不闪）";
                } else if (id == CMD_FILE_RELOAD_CFG) {
                    g.note = L"重新加载配置：见 chan 分支";
                } else if (id == CMD_VIEW_FIND) {
                    if (g_search) {
                        SetFocus(g_search);
                        SendMessageW(g_search, EM_SETSEL, 0, -1);
                        ui_bridge_set_focus(g_search);
                    }
                    term_find_rebuild();   // 先把命中行算出来，F3 只负责跳
                    g.note = g.find_q.empty()
                                 ? L"查找：在搜索框输入关键字后按 F3 跳转（Shift+F3 上一个）"
                                 : (L"查找「" + g.find_q + L"」命中 " +
                                    std::to_wstring(g.find_hits) + L" 行，F3 跳转");
                } else if (id == CMD_HELP_CHECK_UPDATE) {
                    open_update_dialog(hwnd);
                } else if (id == CMD_HELP_ABOUT) {
                    open_about_dialog(hwnd);
                } else if (id == CMD_MNEMONIC_FILE || id == CMD_MNEMONIC_VIEW ||
                           id == CMD_MNEMONIC_TOOL || id == CMD_MNEMONIC_HELP) {
                    // S48：Alt+F/V/T/H（ACCEL 表投过来）→ 打开自绘菜单条对应下拉
                    int mi = (id == CMD_MNEMONIC_FILE) ? 0
                             : (id == CMD_MNEMONIC_VIEW) ? 1
                             : (id == CMD_MNEMONIC_TOOL) ? 2 : 3;
                    if (g_mstrip) {
                        mstrip_open(g_mstrip, mi);
                        ui_bridge_log("mnemonic open menu idx=%d cmd=%u", mi, (unsigned)id);
                    }
                } else if (id == CMD_VIEW_COPY) {
                    term_copy_selection(hwnd);
                } else if (id == CMD_VIEW_COPY_ALL) {
                    term_copy_all(hwnd);
                } else if (id == CMD_VIEW_PASTE) {
                    term_paste(hwnd);
                } else if (id == CMD_VIEW_SYNC_SIZE) {
                    term_sync_size_to_peer(g.term_cols, g.term_rows);
                } else if (id == CMD_VIEW_SIZE_80x24) {
                    if (chan_is_serial(g.cur_type)) g_serial_wrap_cols = 80;
                    term_sync_size_to_peer(80, 24);
                } else if (id == CMD_VIEW_SIZE_100x30) {
                    if (chan_is_serial(g.cur_type)) g_serial_wrap_cols = 100;
                    term_sync_size_to_peer(100, 30);
                } else if (id == CMD_VIEW_SIZE_120x40) {
                    if (chan_is_serial(g.cur_type)) g_serial_wrap_cols = 120;
                    term_sync_size_to_peer(120, 40);
                } else if (id == CMD_VIEW_SIZE_132x43) {
                    if (chan_is_serial(g.cur_type)) g_serial_wrap_cols = 132;
                    term_sync_size_to_peer(132, 43);
                } else if (id == CMD_VIEW_FIND_NEXT || id == CMD_VIEW_FIND_PREV) {
                    int dir = (id == CMD_VIEW_FIND_PREV) ? -1
                                                         : ((GetKeyState(VK_SHIFT) & 0x8000) ? -1 : 1);
                    term_find_jump(dir);
                } else if (id == CMD_VIEW_LOG_DOWNLOAD) {
                    start_log_download(hwnd);
                } else if (id == CMD_VIEW_SAVE_BUFFER) {
                    term_save_buffer(hwnd);
                }
                else if (id == CMD_VIEW_FULLSCREEN) {
                    toggle_fullscreen(hwnd);
                } else if (id == CMD_VIEW_FONT_UP || id == CMD_VIEW_FONT_DN ||
                           id == CMD_VIEW_FONT_RESET) {
                    int d = (id == CMD_VIEW_FONT_UP) ? 1 : ((id == CMD_VIEW_FONT_DN) ? -1 : (11 - g.term_pt));
                    term_font_step(d);
                    g.note = L"字号：" + std::to_wstring(g.term_pt) + L" pt";
                } else if (id == CMD_VIEW_SEL_BLOCK) {
                    g_sel_block_next = g_sel_block_next ? 0 : 1;
                    g.note = g_sel_block_next ? L"块选模式已开（下一次拖拽按矩形选）" : L"块选模式已关";
                } else if (id == CMD_VIEW_STTY) {
                    PaneScope ps(term_active_pane());
                    term_send(std::string("stty sane\r"), 0, L"stty sane");
                    g_stty_ok++;
                    g.note = g.cur_chan.empty() ? L"stty sane：先选通道"
                                                : L"已向 " + g.cur_chan + L" 下发 stty sane";
                } else if (id == CMD_VIEW_TS || id == CMD_VIEW_DISK) {
                    std::wstring ch = term_focus_chan();
                    if (ch.empty()) {
                        g.note = L"先选中一个通道";
                    } else {
                        ser_start(hwnd, id == CMD_VIEW_TS ? 5 : 6,
                                  id == CMD_VIEW_TS ? (g.ser_ts ? 0 : 1) : (g.ser_disk ? 0 : 1), 0,
                                  chan_line_ending_of(ch));
                        g.note = std::wstring(id == CMD_VIEW_TS ? L"时间戳切换：" : L"磁盘日志切换：") +
                                 ch;
                    }
                } else if (id == CMD_VIEW_CLEAR) {
                    // 与工具栏清屏同一实现（只清本地显示，不动后端日志）
                    SendMessageW(hwnd, WM_COMMAND, MAKEWPARAM(IDC_TB_CLEAR, 0), (LPARAM)g_term);
                } else if (id == CMD_VIEW_LOAD_HISTORY) {
                    std::wstring ch = term_focus_chan();
                    if (ch.empty()) {
                        g.note = L"载入历史：先选通道";
                    } else {
                        term_focus_reload_log(hwnd);
                        g.note = L"正在载入完整历史：" + ch;
                    }
                } else if (id >= CMD_DEV_FIRST && id <= CMD_DEV_LAST) {
                    std::wstring ip, port, src;
                    if (!read_selected_dev(&ip, &port, &src)) {
                        g.note = L"网络设备：先在列表里选一行";
                    } else if (id == CMD_DEV_SET_SOURCE) {
                        // 「通道来源」= 桌面要连哪台 ssh-bridge 管理器（HTTP API），
                        // 不是把扫描到的 IP 当 SSH 目标。扫描端口常是 22/2222，管理器默认 18081。
                        int scanned = _wtoi(port.c_str());
                        int api_port = (scanned >= 18000 && scanned <= 18999) ? scanned : 18081;
                        // 同 IP 已有条目（任意管理端口）优先复用，避免 18071/18081 双挂
                        int hit = -1;
                        for (int i = 0; i < kHostCount; ++i)
                            if (ip == kHosts[i].addr) { hit = i; break; }
                        if (hit < 0) {
                            std::wstring label = ip + L":" + std::to_wstring(api_port);
                            hit = hosts_add(label.c_str(), ip.c_str(), api_port);
                            if (hit < 0) {
                                g.note = L"设为来源失败：主机列表已满（最多 16 项）";
                            } else {
                                hosts_save();
                                hosts_combo_reload(hit);
                                g.note = L"已加入并切换通道来源：" + kHosts[hit].label;
                                SendMessageW(hwnd, WM_COMMAND,
                                             MAKEWPARAM(IDC_CH_HOST_COMBO, CBN_SELCHANGE),
                                             (LPARAM)g_host);
                            }
                        } else {
                            hosts_combo_reload(hit);
                            g.note = L"已切换通道来源：" + kHosts[hit].label;
                            SendMessageW(hwnd, WM_COMMAND,
                                         MAKEWPARAM(IDC_CH_HOST_COMBO, CBN_SELCHANGE),
                                         (LPARAM)g_host);
                        }
                    } else if (id == CMD_DEV_REMOVE_SOURCE) {
                        int before = g.host_sel;
                        int sel = hosts_remove_addr(ip.c_str());
                        if (sel < 0) {
                            g.note = L"通道来源里没有 " + ip + L"（本机 loopback 不可移除）";
                        } else {
                            g.note = L"已移除通道来源：" + ip;
                            if (sel != before)
                                SendMessageW(hwnd, WM_COMMAND,
                                             MAKEWPARAM(IDC_CH_HOST_COMBO, CBN_SELCHANGE),
                                             (LPARAM)g_host);
                        }
                    } else if (id == CMD_DEV_OPEN_BROWSER) {
                        int p = _wtoi(port.c_str());
                        if (p <= 0) p = kHosts[0].port > 0 ? kHosts[0].port : 18081;
                        std::wstring url = L"http://" + ip + L":" + std::to_wstring(p) + L"/";
                        if ((INT_PTR)ShellExecuteW(hwnd, L"open", url.c_str(), nullptr, nullptr,
                                                   SW_SHOWNORMAL) > 32)
                            g.note = L"已在浏览器打开 " + url;
                        else
                            g.note = L"打开浏览器失败：" + url;
                    } else if (id == CMD_DEV_COPY_ADDR) {
                        std::wstring a = ip;
                        if (!port.empty() && port != L"—") a += L":" + port;
                        if (clip_put_text(hwnd, a)) {
                            g_ed_ops++;
                            g.note = L"已复制 " + a;
                        } else {
                            g.note = L"复制失败：剪贴板被占用（锁屏时系统会拒绝）";
                        }
                    } else if (id == CMD_DEV_OPEN_TCPFWD) {
                        ctl_open_group(hwnd, 2, 0);
                        g.note = L"打开 TCP 转发面板";
                    } else if (id == CMD_DEV_REFRESH) {
                        start_list_fetch(hwnd, g.host_sel, 2);
                        g.note = L"刷新网络设备（TFTP 网卡 + TCP 转发）…";
                    }
                    g_dev_ops++;
                } else if (id >= CMD_ED_UNDO && id <= CMD_ED_LAST) {
                    g_ed_ops++;
                    if (!g_search) {
                        g.note = L"搜索框未创建";
                    } else if (id == CMD_ED_UNDO) {
                        SendMessageW(g_search, EM_UNDO, 0, 0);
                        g.note = L"搜索框：撤销";
                    } else if (id == CMD_ED_CUT) {
                        SendMessageW(g_search, WM_CUT, 0, 0);
                        g.note = L"搜索框：剪切";
                    } else if (id == CMD_ED_COPY) {
                        std::wstring sb;
                        int slen = g_search ? GetWindowTextLengthW(g_search) : 0;
                        if (slen > 0) {
                            sb.resize((size_t) slen + 1, L'\0');
                            GetWindowTextW(g_search, &sb[0], slen + 1);
                            sb.resize(wcslen(sb.c_str()));
                        }
                        g.note = clip_put_text(hwnd, sb.c_str()) ? L"搜索框：已复制"
                                                                 : L"搜索框：复制失败（剪贴板被占用）";
                    } else if (id == CMD_ED_PASTE) {
                        SendMessageW(g_search, WM_PASTE, 0, 0);
                        g.note = L"搜索框：粘贴";
                    } else if (id == CMD_ED_SELECT_ALL) {
                        SendMessageW(g_search, EM_SETSEL, 0, -1);
                        g.note = L"搜索框：全选";
                    } else if (id == CMD_ED_CLEAR) {
                        SetWindowTextW(g_search, L"");
                        g.note = L"搜索框：已清空";
                    }
                } else if (id == CMD_HOST_REFRESH) {
                    start_host_probe(hwnd, g.host_sel);
                    g.note = std::wstring(L"正在探活：") + kHosts[g.host_sel].label;
                } else if (id == CMD_HOST_COPY) {
                    std::wstring a = std::wstring(kHosts[g.host_sel].addr) + L":" +
                                     std::to_wstring(kHosts[g.host_sel].port);
                    if (clip_put_text(hwnd, a)) g.note = L"已复制来源地址 " + a;
                    else g.note = L"复制失败：剪贴板被占用";
                    g_ed_ops++;
                } else if (id == CMD_HOST_REMOVE) {
                    int before = g.host_sel;
                    if (before <= 0) {
                        g.note = L"本机 loopback 是保底来源，不能移除";
                    } else {
                        std::wstring gone = kHosts[before].label;
                        int sel = hosts_remove_at(before);
                        if (sel < 0) {
                            g.note = L"移除失败";
                        } else {
                            g.note = L"已移除通道来源：" + gone;
                            SendMessageW(hwnd, WM_COMMAND,
                                         MAKEWPARAM(IDC_CH_HOST_COMBO, CBN_SELCHANGE),
                                         (LPARAM)g_host);
                        }
                    }
                } else if (id == CMD_HOST_CONFIG) {
                    hosts_save();
                    std::wstring path = hosts_file_path();
                    if (!path.empty()) {
                        ShellExecuteW(hwnd, L"open", path.c_str(), nullptr, nullptr, SW_SHOWNORMAL);
                        g.note = L"已打开 hosts.json；编辑后重启桌面生效（设/移来源会即时写入）";
                    } else {
                        g.note = L"无法定位 hosts.json（USERPROFILE 未设置）";
                    }
                } else if (id >= CMD_SVC_CTX_NAME && id <= CMD_SVC_CTX_LAST) {
                    if (g_svc_hwnd)
                        SendMessageW((HWND)(uintptr_t)g_svc_hwnd, WM_COMMAND, id, 0);
                    else
                        g.note = L"服务面板未打开（工具菜单里打开后再右键）";
                }
                update_status();
                ui_bridge_log("menu command %u", id);
                return true;
            }
            return false;
        }
        default:
            break;
    }
    return false;
}

void set_backend_line(const std::wstring& text) {
    g.backend = text;
    update_status();
}

void set_note_line(const std::wstring& text) {
    g.note = text;
    update_status();
}

int current_tab() { return g.tab; }

// ======================= S66：Share 文件浏览（对齐网页 /share） =======================
// GET /tftp/files?path= 列目录；POST /tftp/upload?path=<rel> 上传（raw body）；
// GET /share/<rel> 下载；POST /tftp/mkdir {"path":...}；POST /tftp/delete {"path":...}
const wchar_t* kShareDlgClass = L"SbShareWnd";
const UINT kMsgShareDone = WM_APP + 0x0D01;
const UINT kMsgShareOpenDone = WM_APP + 0x0D02;

struct ShareItem {
    std::wstring name;
    int is_dir = 0;
    long long size = 0;
};

struct ShareJob {
    HWND hwnd = nullptr;
    int host = 0;
    std::wstring path;
    std::vector<ShareItem> items;
    std::wstring note;
    int ok = 0, code = 0;
    int keep_note = 0;   // S103-BUG-20：操作结果提示不被随后的列表刷新覆盖
};

struct ShareOpenJob {
    HWND hwnd = nullptr;
    int host = 0;
    std::wstring name;
    std::wstring rel;
    std::wstring save;
    long long bytes = 0;
    int ok = 0, code = 0;
    char err[128] = {0};
};

HWND g_sh_dlg = nullptr, g_sh_path = nullptr, g_sh_list = nullptr, g_sh_newdir = nullptr,
     g_sh_up = nullptr, g_sh_refresh = nullptr, g_sh_mkdir = nullptr, g_sh_upload = nullptr,
     g_sh_open = nullptr, g_sh_download = nullptr, g_sh_rename = nullptr, g_sh_del = nullptr,
     g_sh_note = nullptr;
unsigned long long g_sh_hwnd = 0;
std::vector<ShareItem> g_sh_items;
std::wstring g_sh_cur;
std::wstring g_sh_open_path;
bool g_sh_open_busy = false;
int g_sh_lists = 0, g_sh_ups = 0, g_sh_dls = 0, g_sh_mkdirs = 0, g_sh_renames = 0, g_sh_dels = 0, g_sh_err = 0;
int g_sh_open_ok = 0, g_sh_open_fail = 0, g_sh_open_shell = 0;

std::wstring sh_text(HWND e) {
    wchar_t b[1024]{};
    if (e) GetWindowTextW(e, b, 1023);
    return std::wstring(b);
}

std::wstring sh_join(const std::wstring& dir, const std::wstring& name) {
    if (dir.empty() || dir == L".") return name;
    return dir + L"/" + name;
}

void sh_render(bool keep_note = false) {
    if (!g_sh_list) return;
    SendMessageW(g_sh_list, LB_RESETCONTENT, 0, 0);
    for (size_t i = 0; i < g_sh_items.size(); ++i) {
        const ShareItem& it = g_sh_items[i];
        std::wstring row = it.is_dir ? (it.name + L"/") : it.name;
        if (!it.is_dir) {
            wchar_t sz[64]{};
            if (it.size >= 1024 * 1024) swprintf(sz, 64, L"  (%.1f MB)", it.size / 1048576.0);
            else swprintf(sz, 64, L"  (%lld B)", it.size);
            row += sz;
        }
        SendMessageW(g_sh_list, LB_ADDSTRING, 0, (LPARAM)row.c_str());
    }
    if (g_sh_up) EnableWindow(g_sh_up, g_sh_cur.empty() ? FALSE : TRUE);
    if (g_sh_note && !keep_note) {
        SYSTEMTIME st{};
        GetLocalTime(&st);
        wchar_t ts[16]{};
        swprintf(ts, 16, L"%02d:%02d:%02d", st.wHour, st.wMinute, st.wSecond);
        std::wstring base = g_sh_cur.empty() ? L"share/（根目录）" : (L"share/" + g_sh_cur);
        // S102-BUG-06：长路径会撑爆 22px 高的底部说明条。单行省略并保留尾段与项数。
        if (base.size() > 72) base = L"share/…/" + base.substr(base.size() - 48);
        SetWindowTextW(g_sh_note,
                       (base + L" · 已刷新 " + ts + L"（" + std::to_wstring(g_sh_items.size()) +
                        L" 项）")
                           .c_str());
    }
    rebuild_state_json();
}

void sh_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int pad = D(12), W = rc.right, H = rc.bottom;
    // S71：路径框只给右侧两个按钮留 160px（72+72+8+8），不再空出 300px 的空白带。
    MoveWindow(g_sh_path, pad, pad, W - pad * 2 - D(160), D(24), TRUE);
    MoveWindow(g_sh_refresh, W - pad - D(72), pad, D(72), D(24), TRUE);
    MoveWindow(g_sh_up, W - pad - D(150), pad, D(72), D(24), TRUE);
    // S104：Share 面板补齐「重命名」按钮（后端 /tftp/rename 已支持文件和目录）。
    int btnw = D(90), btngap = D(8), rightw = btnw * 6 + btngap * 5;
    int newdir_w = W - pad * 2 - rightw - D(16);
    if (newdir_w < D(180)) newdir_w = D(180);
    MoveWindow(g_sh_newdir, pad, pad + D(30), newdir_w, D(24), TRUE);
    int bx = W - pad - rightw;
    MoveWindow(g_sh_mkdir, bx, pad + D(30), btnw, D(24), TRUE); bx += btnw + btngap;
    MoveWindow(g_sh_upload, bx, pad + D(30), btnw, D(24), TRUE); bx += btnw + btngap;
    MoveWindow(g_sh_open, bx, pad + D(30), btnw, D(24), TRUE); bx += btnw + btngap;
    MoveWindow(g_sh_download, bx, pad + D(30), btnw, D(24), TRUE); bx += btnw + btngap;
    MoveWindow(g_sh_rename, bx, pad + D(30), btnw, D(24), TRUE); bx += btnw + btngap;
    MoveWindow(g_sh_del, bx, pad + D(30), btnw, D(24), TRUE);
    MoveWindow(g_sh_list, pad, pad + D(62), W - pad * 2, H - pad * 2 - D(62) - D(24), TRUE);
    MoveWindow(g_sh_note, pad, H - pad - D(22), W - pad * 2, D(22), TRUE);
}

void sh_list_load(HWND hwnd, const std::wstring& path, bool keep_note = false) {
    ShareJob* j = new ShareJob();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->path = path;
    j->keep_note = keep_note ? 1 : 0;
    CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            ShareJob* jb = (ShareJob*)p;
            const HostTarget& t = kHosts[jb->host];
            std::wstring q = L"/tftp/files?path=" + to_wide(url_encode(to_utf8(jb->path)));
            std::string body;
            if (http_get_path(t, q.c_str(), &body, nullptr) && !body.empty()) {
                cJSON* a = cJSON_Parse(body.c_str());
                cJSON* fs = a ? cJSON_GetObjectItemCaseSensitive(a, "files") : nullptr;
                if (cJSON_IsArray(fs)) {
                    cJSON* it = nullptr;
                    cJSON_ArrayForEach(it, fs) {
                        ShareItem s;
                        cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
                        if (cJSON_IsString(nm)) s.name = to_wide(nm->valuestring);
                        cJSON* d = cJSON_GetObjectItemCaseSensitive(it, "is_dir");
                        s.is_dir = cJSON_IsTrue(d) ? 1 : 0;
                        cJSON* sz = cJSON_GetObjectItemCaseSensitive(it, "size");
                        if (cJSON_IsNumber(sz)) s.size = (long long)sz->valuedouble;
                        jb->items.push_back(s);
                    }
                }
                if (a) cJSON_Delete(a);
                jb->ok = 1;
                jb->note = L"已列出 " + std::to_wstring(jb->items.size()) + L" 项";
            } else {
                jb->note = L"列目录失败：目录不存在或无权限（或后端不可达）";
            }
            PostMessageW(jb->hwnd, kMsgShareDone, 0, (LPARAM)jb);
            return 0;
        },
        j, 0, nullptr);
}

bool sh_read_file(const std::wstring& p, std::string* out) {
    FILE* f = _wfopen(p.c_str(), L"rb");
    if (!f) return false;
    fseek(f, 0, SEEK_END);
    long n = ftell(f);
    fseek(f, 0, SEEK_SET);
    out->assign((size_t)(n > 0 ? n : 0), '\0');
    if (n > 0 && fread(&(*out)[0], 1, (size_t)n, f) != (size_t)n) { fclose(f); return false; }
    fclose(f);
    return true;
}

void sh_upload(HWND hwnd) {
    OPENFILENAMEW ofn{};
    wchar_t file[1024]{};
    ofn.lStructSize = sizeof(ofn);
    ofn.hwndOwner = hwnd;
    ofn.lpstrFile = file;
    ofn.nMaxFile = 1023;
    ofn.lpstrFilter = L"所有文件 (*.*)\0*.*\0";
    ofn.Flags = OFN_FILEMUSTEXIST | OFN_EXPLORER;
    if (!GetOpenFileNameW(&ofn)) return;
    std::wstring name = file;
    size_t p = name.find_last_of(L"\\/");
    if (p != std::wstring::npos) name = name.substr(p + 1);
    std::string data;
    if (!sh_read_file(file, &data)) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"读文件失败");
        return;
    }
    std::wstring rel = sh_join(g_sh_cur, name);
    std::wstring q = L"/tftp/upload?path=" + to_wide(url_encode(to_utf8(rel)));
    std::string resp;
    int code = http_post_bytes(kHosts[g.host_sel], q.c_str(),
                               (const unsigned char*)data.data(), data.size(), &resp);
    if (code >= 200 && code < 300) { ++g_sh_ups; if (g_sh_note) SetWindowTextW(g_sh_note, (L"已上传 " + name + L"（HTTP " + std::to_wstring(code) + L"）").c_str()); }
    else { ++g_sh_err; if (g_sh_note) SetWindowTextW(g_sh_note, (L"上传失败（HTTP " + std::to_wstring(code) + L"）").c_str()); }
    sh_list_load(hwnd, g_sh_cur, true);
}

int sh_sel() { return g_sh_list ? (int)SendMessageW(g_sh_list, LB_GETCURSEL, 0, 0) : -1; }

void sh_download(HWND hwnd) {
    int i = sh_sel();
    if (i < 0 || i >= (int)g_sh_items.size() || g_sh_items[i].is_dir) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"先选一个文件（不是文件夹）");
        return;
    }
    wchar_t save[1024]{};
    wcscpy(save, g_sh_items[i].name.c_str());
    OPENFILENAMEW ofn{};
    ofn.lStructSize = sizeof(ofn);
    ofn.hwndOwner = hwnd;
    ofn.lpstrFile = save;
    ofn.nMaxFile = 1023;
    ofn.lpstrFilter = L"所有文件 (*.*)\0*.*\0";
    ofn.Flags = OFN_OVERWRITEPROMPT | OFN_EXPLORER;
    if (!GetSaveFileNameW(&ofn)) return;
    std::wstring rel = sh_join(g_sh_cur, g_sh_items[i].name);
    std::wstring q = L"/share/" + to_wide(url_encode(to_utf8(rel)));
    long long nbytes = 0;
    int dcode = 0;
    if (http_get_to_file(kHosts[g.host_sel], q.c_str(), save, &nbytes, &dcode)) {
        ++g_sh_dls;
        if (g_sh_note) SetWindowTextW(g_sh_note, (L"已下载到 " + std::wstring(save)).c_str());
    } else {
        ++g_sh_err;
        if (g_sh_note) SetWindowTextW(g_sh_note, L"下载失败");
    }
}

void sh_mkdir(HWND hwnd) {
    std::wstring nm = svc_trim(sh_text(g_sh_newdir));
    if (nm.empty()) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"先在「新文件夹名 / 选中项的新名称」里填名字");
        return;
    }
    std::wstring rel = sh_join(g_sh_cur, nm);
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "path", to_utf8(rel).c_str());
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);
    std::string resp;
    int code = http_post_json(kHosts[g.host_sel], L"/tftp/mkdir", payload, &resp);
    if (code >= 200 && code < 300) { ++g_sh_mkdirs; if (g_sh_note) SetWindowTextW(g_sh_note, (L"已新建 " + nm).c_str()); if (g_sh_newdir) SetWindowTextW(g_sh_newdir, L""); }
    else { ++g_sh_err; if (g_sh_note) SetWindowTextW(g_sh_note, (L"新建失败（HTTP " + std::to_wstring(code) + L"）").c_str()); }
    sh_list_load(hwnd, g_sh_cur, true);
}

void sh_rename(HWND hwnd) {
    int i = sh_sel();
    if (i < 0 || i >= (int)g_sh_items.size()) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"重命名：请先在列表里选中一个文件或文件夹");
        return;
    }
    std::wstring old_name = g_sh_items[i].name;
    std::wstring nm = svc_trim(sh_text(g_sh_newdir));
    if (nm.empty()) {
        // 第一次点「重命名」把原名填入输入框并全选，改完后再点一次即可，避免弹窗阻塞。
        if (g_sh_newdir) {
            SetWindowTextW(g_sh_newdir, old_name.c_str());
            SendMessageW(g_sh_newdir, EM_SETSEL, 0, (LPARAM)-1);
            SetFocus(g_sh_newdir);
        }
        if (g_sh_note) SetWindowTextW(g_sh_note, (L"重命名：已填入「" + old_name + L"」，改成新名字后再点「重命名」").c_str());
        return;
    }
    if (nm == old_name) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"重命名：新名称与原名称相同");
        return;
    }
    std::wstring rel = sh_join(g_sh_cur, old_name);
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "path", to_utf8(rel).c_str());
    cJSON_AddStringToObject(body, "new_name", to_utf8(nm).c_str());
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);
    std::string resp;
    int code = http_post_json(kHosts[g.host_sel], L"/tftp/rename", payload, &resp);
    if (code >= 200 && code < 300) {
        ++g_sh_renames;
        if (g_sh_note) SetWindowTextW(g_sh_note, (L"已重命名：" + old_name + L" → " + nm).c_str());
        if (g_sh_newdir) SetWindowTextW(g_sh_newdir, L"");
        sh_list_load(hwnd, g_sh_cur, true);
    } else {
        ++g_sh_err;
        if (g_sh_note)
            SetWindowTextW(g_sh_note, (L"重命名失败（HTTP " + std::to_wstring(code) + L"）：" + old_name + L" → " + nm).c_str());
        /* 失败时保留列表选中项与输入，用户改名后可直接重试；重载列表会清空 LB 选中。 */
    }
}

void sh_delete(HWND hwnd) {
    int i = sh_sel();
    if (i < 0 || i >= (int)g_sh_items.size()) return;
    int is_dir = g_sh_items[i].is_dir ? 1 : 0;
    std::wstring rel = sh_join(g_sh_cur, g_sh_items[i].name);
    std::wstring confirm = is_dir
        ? (L"删除文件夹 share/" + rel + L" 及其中全部子项？此操作不可撤销。")
        : (L"删除 share/" + rel + L"？");
    if (MessageBoxW(hwnd, confirm.c_str(), is_dir ? L"递归删除目录" : L"删除共享文件",
                    MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2) != IDYES)
        return;
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "path", to_utf8(rel).c_str());
    cJSON_AddBoolToObject(body, "recursive", is_dir ? 1 : 0);
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);
    std::string resp;
    int code = http_post_json(kHosts[g.host_sel], L"/tftp/delete", payload, &resp);
    if (code >= 200 && code < 300) {
        ++g_sh_dels;
        if (g_sh_note) {
            std::wstring done_note = (is_dir ? L"已递归删除目录：" : L"已删除：") + g_sh_items[i].name;
            SetWindowTextW(g_sh_note, done_note.c_str());
        }
        sh_list_load(hwnd, g_sh_cur, true);
    } else {
        ++g_sh_err;
        if (g_sh_note)
            SetWindowTextW(g_sh_note, (L"删除失败（HTTP " + std::to_wstring(code) + L"）").c_str());
        /* 失败时保留选中项，便于直接重试。 */
    }
}

void sh_enter_dir(HWND hwnd, const std::wstring& rel) {
    // S102-BUG-07：g_sh_cur 只在列目录成功后更新，失败时保留原目录与列表。
    if (g_sh_path) SetWindowTextW(g_sh_path, rel.c_str());
    sh_list_load(hwnd, rel);
}

// S76：Files 窗口 Share 面板的“打开”闭环。
// 远端文件不能直接交给 ShellExecute：先下载到 %USERPROFILE%\Downloads\ssh-bridge，
// 下载成功后再用系统默认程序打开；目录则直接进入。
DWORD WINAPI sh_open_thread(LPVOID param) {
    ShareOpenJob* j = static_cast<ShareOpenJob*>(param);
    if (j && j->host >= 0 && j->host < kHostCount && !j->rel.empty()) {
        std::wstring q = L"/share/" + to_wide(url_encode(to_utf8(j->rel)));
        long long n = 0;
        int code = 0;
        if (http_get_to_file(kHosts[j->host], q.c_str(), j->save, &n, &code)) {
            j->ok = 1;
            j->bytes = n;
            j->code = code;
        } else {
            std::snprintf(j->err, sizeof(j->err), "HTTP %d", code);
            j->code = code;
            DeleteFileW(j->save.c_str());   // 失败不留半截文件
        }
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgShareOpenDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void sh_open_selected(HWND hwnd) {
    int i = sh_sel();
    if (i < 0 || i >= (int)g_sh_items.size()) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"先选一个文件（不是文件夹）");
        return;
    }
    if (g_sh_items[i].is_dir) {
        sh_enter_dir(hwnd, sh_join(g_sh_cur, g_sh_items[i].name));
        return;
    }
    if (g.host_probe != 2) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"打开失败：主机来源不可达");
        return;
    }
    if (g_sh_open_busy) {
        if (g_sh_note) SetWindowTextW(g_sh_note, L"上一个文件还在打开，请稍候");
        return;
    }
    ShareOpenJob* j = new ShareOpenJob();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->name = g_sh_items[i].name;
    j->rel = sh_join(g_sh_cur, j->name);
    j->save = unique_path(download_dir(), j->name);
    g_sh_open_path = j->save;
    g_sh_open_busy = true;
    if (g_sh_note) SetWindowTextW(g_sh_note, (L"正在下载并打开：" + j->name).c_str());
    rebuild_state_json();
    HANDLE th = CreateThread(nullptr, 0, sh_open_thread, j, 0, nullptr);
    if (th) {
        CloseHandle(th);
    } else {
        g_sh_open_busy = false;
        ++g_sh_open_fail;
        if (g_sh_note) SetWindowTextW(g_sh_note, L"打开失败：线程创建失败");
        rebuild_state_json();
        delete j;
    }
}

LRESULT CALLBACK sh_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            g_sh_path = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_SH_PATH, GetModuleHandleW(nullptr), nullptr);
            g_sh_refresh = CreateWindowW(L"BUTTON", L"刷新", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_REFRESH, GetModuleHandleW(nullptr), nullptr);
            g_sh_up = CreateWindowW(L"BUTTON", L"返回上级", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_UP, GetModuleHandleW(nullptr), nullptr);
            g_sh_newdir = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_SH_NEWDIR, GetModuleHandleW(nullptr), nullptr);
            g_sh_mkdir = CreateWindowW(L"BUTTON", L"新建文件夹", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_MKDIR, GetModuleHandleW(nullptr), nullptr);
            g_sh_upload = CreateWindowW(L"BUTTON", L"上传文件…", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_UPLOAD, GetModuleHandleW(nullptr), nullptr);
            g_sh_open = CreateWindowW(L"BUTTON", L"打开", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_OPEN, GetModuleHandleW(nullptr), nullptr);
            g_sh_download = CreateWindowW(L"BUTTON", L"下载选中", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_DOWNLOAD, GetModuleHandleW(nullptr), nullptr);
            g_sh_rename = CreateWindowW(L"BUTTON", L"重命名", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_RENAME, GetModuleHandleW(nullptr), nullptr);
            g_sh_del = CreateWindowW(L"BUTTON", L"删除选中", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_SH_DEL, GetModuleHandleW(nullptr), nullptr);
            g_sh_list = CreateWindowExW(WS_EX_CLIENTEDGE, L"LISTBOX", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL | LBS_NOTIFY | LBS_NOINTEGRALHEIGHT, 0, 0, 0, 0, h, (HMENU)IDC_SH_LIST, GetModuleHandleW(nullptr), nullptr);
            // L-38：ListBox 默认无右键；子类化补菜单（打开/下载/删除/刷新/上级）
            if (g_sh_list) {
                SetWindowSubclass(g_sh_list,
                                  [](HWND lh, UINT m, WPARAM w, LPARAM l, UINT_PTR, DWORD_PTR) -> LRESULT {
                                      if (m == WM_CONTEXTMENU) {
                                          POINT pt{(short)LOWORD(l), (short)HIWORD(l)};
                                          if (l == (LPARAM)-1) {
                                              RECT rc{};
                                              GetWindowRect(lh, &rc);
                                              pt.x = rc.left + 8;
                                              pt.y = rc.bottom;
                                          }
                                          HMENU mnu = CreatePopupMenu();
                                          AppendMenuW(mnu, MF_STRING, IDC_SH_OPEN, L"打开 / 进入");
                                          AppendMenuW(mnu, MF_STRING, IDC_SH_DOWNLOAD, L"下载选中");
                                          AppendMenuW(mnu, MF_STRING, IDC_SH_RENAME, L"重命名（先在输入框填新名字）");
                                          AppendMenuW(mnu, MF_STRING, IDC_SH_DEL, L"删除选中");
                                          AppendMenuW(mnu, MF_SEPARATOR, 0, nullptr);
                                          AppendMenuW(mnu, MF_STRING, IDC_SH_REFRESH, L"刷新");
                                          AppendMenuW(mnu, MF_STRING, IDC_SH_UP, L"返回上级");
                                          HWND owner = GetParent(lh);
                                          int cmd = TrackPopupMenu(mnu, TPM_RETURNCMD | TPM_RIGHTBUTTON,
                                                                   pt.x, pt.y, 0, owner ? owner : lh,
                                                                   nullptr);
                                          DestroyMenu(mnu);
                                          if (cmd && owner)
                                              PostMessageW(owner, WM_COMMAND, MAKEWPARAM(cmd, 0), 0);
                                          return 0;
                                      }
                                      if (m == WM_KEYDOWN && w == VK_RETURN) {
                                          PostMessageW(GetParent(lh), WM_COMMAND,
                                                       MAKEWPARAM(IDC_SH_OPEN, 0), 0);
                                          return 0;
                                      }
                                      if (m == WM_KEYDOWN && w == VK_BACK) {
                                          PostMessageW(GetParent(lh), WM_COMMAND,
                                                       MAKEWPARAM(IDC_SH_UP, 0), 0);
                                          return 0;
                                      }
                                      return DefSubclassProc(lh, m, w, l);
                                  },
                                  0x538, 0);
            }
            // S71：两个裸输入框加占位提示，用户不用猜「上面是路径、下面新目录名」。
            if (g_sh_path) SendMessageW(g_sh_path, EM_SETCUEBANNER, TRUE,
                                        (LPARAM)L"共享根内路径，例如 ok3568/");
            if (g_sh_newdir) SendMessageW(g_sh_newdir, EM_SETCUEBANNER, TRUE,
                                          (LPARAM)L"新文件夹名 / 选中项的新名称");
            g_sh_note = CreateWindowW(L"STATIC", L"share/（根目录）", WS_CHILD | WS_VISIBLE | SS_LEFTNOWORDWRAP | SS_ENDELLIPSIS | SS_NOPREFIX, 0, 0, 0, 0, h, (HMENU)IDC_SH_NOTE, GetModuleHandleW(nullptr), nullptr);
            for (HWND c : {g_sh_path, g_sh_refresh, g_sh_up, g_sh_newdir, g_sh_mkdir, g_sh_upload,
                           g_sh_open, g_sh_download, g_sh_rename, g_sh_del, g_sh_list, g_sh_note})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)f, TRUE);
            g_sh_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.share");
            ui_bridge_set_id(g_sh_path, "sh.path");
            ui_bridge_set_id(g_sh_list, "sh.list");
            ui_bridge_set_id(g_sh_newdir, "sh.newdir");
            ui_bridge_set_id(g_sh_refresh, "sh.refresh");
            ui_bridge_set_id(g_sh_up, "sh.up");
            ui_bridge_set_id(g_sh_mkdir, "sh.mkdir");
            ui_bridge_set_id(g_sh_upload, "sh.upload");
            ui_bridge_set_id(g_sh_open, "sh.open");
            ui_bridge_set_id(g_sh_download, "sh.download");
            ui_bridge_set_id(g_sh_rename, "sh.rename");
            ui_bridge_set_id(g_sh_del, "sh.del");
            ui_bridge_set_id(g_sh_note, "sh.note");
            sh_layout(h);
            return 0;
        }
        case WM_SIZE:
            sh_layout(h);
            return 0;
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_SH_REFRESH) {   // 按路径框里的值刷新（手改路径也能直接进目录）
                sh_list_load(h, svc_trim(sh_text(g_sh_path)));
                return 0;
            }
            if (id == IDC_SH_UP) {
                std::wstring cur = g_sh_cur;
                size_t p = cur.find_last_of(L'/');
                std::wstring parent = (p == std::wstring::npos) ? L"" : cur.substr(0, p);
                sh_enter_dir(h, parent);
                return 0;
            }
            if (id == IDC_SH_MKDIR) { sh_mkdir(h); return 0; }
            if (id == IDC_SH_UPLOAD) { sh_upload(h); return 0; }
            if (id == IDC_SH_OPEN) { sh_open_selected(h); return 0; }
            if (id == IDC_SH_DOWNLOAD) { sh_download(h); return 0; }
            if (id == IDC_SH_RENAME) { sh_rename(h); return 0; }
            if (id == IDC_SH_DEL) { sh_delete(h); return 0; }
            if (id == IDC_SH_LIST && HIWORD(wp) == LBN_DBLCLK) {
                int i = sh_sel();
                if (i >= 0 && i < (int)g_sh_items.size() && g_sh_items[i].is_dir)
                    sh_enter_dir(h, sh_join(g_sh_cur, g_sh_items[i].name));
                else if (i >= 0 && i < (int)g_sh_items.size())
                    sh_open_selected(h);
                return 0;
            }
            return 0;
        }
        case kMsgShareOpenDone: {
            ShareOpenJob* j = (ShareOpenJob*)lp;
            g_sh_open_busy = false;
            if (!j) { rebuild_state_json(); return 0; }
            if (j->ok) {
                ++g_sh_open_ok;
                HINSTANCE r = ShellExecuteW(h, L"open", j->save.c_str(), nullptr, nullptr,
                                            SW_SHOWNORMAL);
                if ((INT_PTR)r > 32) {
                    ++g_sh_open_shell;
                    if (g_sh_note) SetWindowTextW(g_sh_note, (L"已打开：" + j->name).c_str());
                } else {
                    ++g_sh_open_fail;
                    g_sh_open_path.clear();
                    if (g_sh_note)
                        SetWindowTextW(g_sh_note,
                                       (L"已下载，但默认程序打不开：" + j->name).c_str());
                }
            } else {
                ++g_sh_open_fail;
                g_sh_open_path.clear();
                if (g_sh_note)
                    SetWindowTextW(g_sh_note,
                                   (L"打开失败：" + j->name + L"（" + to_wide(j->err) + L"）")
                                       .c_str());
            }
            rebuild_state_json();
            delete j;
            return 0;
        }
        case kMsgShareDone: {
            ShareJob* j = (ShareJob*)lp;
            if (!j) return 0;
            if (j->ok) {
                g_sh_items = j->items;
                g_sh_cur = j->path;
                ++g_sh_lists;
                sh_render(j->keep_note != 0);
                if (g_sh_path) SetWindowTextW(g_sh_path, g_sh_cur.c_str());
            } else {
                // S102-BUG-07：失败不能覆盖成「已刷新 0 项」冒充空目录；保留原列表并显示错误。
                if (g_sh_note) SetWindowTextW(g_sh_note, j->note.c_str());
                if (g_sh_path) SetWindowTextW(g_sh_path, g_sh_cur.c_str());
                rebuild_state_json();
            }
            delete j;
            return 0;
        }
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            g_sh_dlg = nullptr;
            g_sh_hwnd = 0;
            g_sh_path = g_sh_list = g_sh_newdir = nullptr;
            g_sh_up = g_sh_refresh = g_sh_mkdir = g_sh_upload = nullptr;
            g_sh_open = g_sh_download = g_sh_rename = g_sh_del = g_sh_note = nullptr;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void share_dialog_open(HWND owner, bool embed) {
    if (g_sh_dlg) {
        if (embed) {
            ctl_embed(g_sh_dlg, owner);
            sh_render();
            return;
        }
        ShowWindow(g_sh_dlg, SW_SHOW);
        SetForegroundWindow(g_sh_dlg);
        return;
    }
    HINSTANCE inst = GetModuleHandleW(nullptr);
    {
        static bool reg = false;
        if (!reg) {
            WNDCLASSEXW sc{};
            sc.cbSize = sizeof(sc);
            sc.lpfnWndProc = sh_proc;
            sc.hInstance = inst;
            sc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
            sc.lpszClassName = kShareDlgClass;
            RegisterClassExW(&sc);
            reg = true;
        }
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(820, dpi, 96), hh = MulDiv(480, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hh, &x, &y, 8);
    g_sh_cur.clear();
    g_sh_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kShareDlgClass, L"Share 文件（共享目录浏览 / 上传 / 下载）",
                               WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hh, owner, nullptr, inst, nullptr);
    if (!g_sh_dlg) return;
    sb3::theme::attach(g_sh_dlg);
    if (!embed) {
        ShowWindow(g_sh_dlg, SW_SHOW);
        UpdateWindow(g_sh_dlg);
    }
    sh_layout(g_sh_dlg);
    sh_render();
    sh_list_load(g_sh_dlg, L"");
    if (!embed) SetForegroundWindow(g_sh_dlg);
}


// ======================= S76：控制 / 文件 / 网络三个独立分组窗口 =======================
const wchar_t* kCtlDlgClass = L"SbControlPanelWnd";
HWND g_ctl_dlg = nullptr, g_ctl_tab = nullptr;
const int kCtlTabCount = 3;   // 单个窗口最多 3 个页签；实际数量按分组
HWND g_ctl_page[kCtlTabCount] = {nullptr, nullptr, nullptr};
unsigned long long g_ctl_hwnd = 0;

static int ctl_tab_count(int group) { return group == 2 ? 2 : 3; }

static const wchar_t* ctl_tab_label(int group, int tab) {
    if (group == 0) {
        static const wchar_t* labels[3] = {L"供电与继电器", L"板卡按钮", L"单路绑定"};
        return (tab >= 0 && tab < 3) ? labels[tab] : L"";
    }
    if (group == 1) {
        static const wchar_t* labels[3] = {L"Share 文件", L"TFTP", L"NFS"};
        return (tab >= 0 && tab < 3) ? labels[tab] : L"";
    }
    static const wchar_t* labels[2] = {L"TCP 转发", L"隧道"};
    return (tab >= 0 && tab < 2) ? labels[tab] : L"";
}

static const wchar_t* ctl_group_title(int group) {
    if (group == 0) return L"控制 · 供电与继电器 / 板卡按钮 / 单路绑定";
    if (group == 1) return L"文件 · Share / TFTP / NFS";
    return L"网络 · TCP 转发 / 隧道";
}

// 服务面窗口按分区复用：控制组=0；文件组=1/2；网络组=3/4。
static int ctl_svc_section(int group, int tab) {
    if (group == 0) return tab == 0 ? 0 : -1;
    if (group == 1) return tab == 1 ? 1 : (tab == 2 ? 2 : -1);
    if (group == 2) return tab == 0 ? 3 : (tab == 1 ? 4 : -1);
    return -1;
}

void ctl_layout(HWND h) {
    if (!g_ctl_tab) return;
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int pad = D(8);
    MoveWindow(g_ctl_tab, pad, pad, rc.right - pad * 2, rc.bottom - pad * 2, TRUE);
    RECT ir{};
    SendMessageW(g_ctl_tab, TCM_GETITEMRECT, 0, (LPARAM)&ir);
    int top = pad + ir.bottom + D(4);
    int n = ctl_tab_count(g_ctl_group);
    for (int i = 0; i < n; ++i) {
        HWND page = g_ctl_page[i];
        if (!page) continue;
        // 文件组的 TFTP/NFS 共用一个服务面，避免同一个 HWND 被重复 MoveWindow
        if (i > 0 && page == g_ctl_page[i - 1]) continue;
        MoveWindow(page, pad + D(2), top, rc.right - pad * 2 - D(4),
                   rc.bottom - top - pad - D(2), TRUE);
    }
}

void ctl_show(int sel) {
    int n = ctl_tab_count(g_ctl_group);
    if (sel < 0 || sel >= n) return;
    g_ctl_sel = sel;
    if (g_ctl_tab) SendMessageW(g_ctl_tab, TCM_SETCURSEL, sel, 0);
    int sec = ctl_svc_section(g_ctl_group, sel);
    if (sec >= 0 && g_ctl_page[sel] == g_svc_dlg) svc_set_section(sec);
    for (int i = 0; i < n; ++i) {
        HWND page = g_ctl_page[i];
        if (!page) continue;
        if (i > 0 && page == g_ctl_page[i - 1]) continue;
        ShowWindow(page, SW_HIDE);
    }
    if (g_ctl_page[sel]) {
        ShowWindow(g_ctl_page[sel], SW_SHOW);
        SetWindowPos(g_ctl_page[sel], HWND_TOP, 0, 0, 0, 0,
                     SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
    }
    // S90：svc_set_section 在上面「先隐藏所有页」之后才排版，此时服务面 IsWindowVisible
    // 为假，保存/启动/停止会被跳过留在 0×0；页面真正显示后必须再排一次。
    if (g_ctl_page[sel] == g_svc_dlg && g_svc_dlg) svc_layout(g_svc_dlg);
    update_status();
    rebuild_state_json();
}

// 子窗口先隐藏创建，再挂到分组窗口；WS_CHILD 不带 WS_VISIBLE，最后统一由 ctl_show 显示。
void ctl_embed(HWND child, HWND parent) {
    if (!child || !parent) return;
    ShowWindow(child, SW_HIDE);
    // S84：面板已作为子页嵌进分组窗口，不能再作为独立桥接 root 枚举，
    //      否则同一个 HWND / 同一组控件 id 会在 /ui-tree 里出现两遍。
    ui_bridge_detach_window(child);
    SetWindowLongPtrW(child, GWL_STYLE, WS_CHILD | WS_CLIPSIBLINGS);
    SetWindowLongPtrW(child, GWL_EXSTYLE, WS_EX_CONTROLPARENT);
    SetParent(child, parent);
    SetWindowPos(child, HWND_TOP, 0, 0, 0, 0,
                 SWP_NOMOVE | SWP_NOSIZE | SWP_NOZORDER | SWP_FRAMECHANGED | SWP_NOACTIVATE);
}

LRESULT CALLBACK ctl_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE:
            g_ctl_tab = CreateWindowExW(0, WC_TABCONTROLW, L"",
                                        WS_CHILD | WS_VISIBLE | WS_CLIPSIBLINGS | WS_TABSTOP, 0, 0,
                                        0, 0, h, (HMENU)IDC_CTL_TAB, GetModuleHandleW(nullptr), nullptr);
            if (g_ctl_tab) {
                if (g_font) SendMessageW(g_ctl_tab, WM_SETFONT, (WPARAM)g_font, TRUE);
                int n = ctl_tab_count(g_ctl_group);
                for (int i = 0; i < n; ++i) {
                    TCITEMW it{};
                    it.mask = TCIF_TEXT;
                    it.pszText = (LPWSTR)ctl_tab_label(g_ctl_group, i);
                    SendMessageW(g_ctl_tab, TCM_INSERTITEMW, i, (LPARAM)&it);
                }
            }
            g_ctl_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.ctl");
            ui_bridge_set_id(g_ctl_tab, "ctl.tabs");
            return 0;
        case WM_SIZE:
            ctl_layout(h);
            return 0;
        case WM_COMMAND:
            if (LOWORD(wp) == IDC_CTL_TAB) return 0;
            return 0;
        case WM_NOTIFY: {
            LPNMHDR nm = (LPNMHDR)lp;
            if (nm && nm->hwndFrom == g_ctl_tab && nm->code == TCN_SELCHANGE) {
                int sel = (int)SendMessageW(g_ctl_tab, TCM_GETCURSEL, 0, 0);
                ctl_show(sel);
                return 0;
            }
            return 0;
        }
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            for (int i = 0; i < kCtlTabCount; ++i) {
                HWND page = g_ctl_page[i];
                if (!page || !IsWindow(page)) continue;
                if (i > 0 && page == g_ctl_page[i - 1]) continue;
                DestroyWindow(page);
            }
            for (int i = 0; i < kCtlTabCount; ++i) g_ctl_page[i] = nullptr;
            g_ctl_dlg = nullptr;
            g_ctl_tab = nullptr;
            g_ctl_hwnd = 0;
            g_svc_embedded = false;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

// 打开一个分组窗口：同一时间只保留一个分组窗口，避免服务面/板控页被两个宿主同时占用。
void ctl_open_group(HWND owner, int group, int tab) {
    if (group < 0 || group > 2) group = 0;
    if (g_ctl_dlg) {
        if (g_ctl_group == group) {
            ShowWindow(g_ctl_dlg, SW_SHOW);
            ctl_show(tab);
            SetForegroundWindow(g_ctl_dlg);
            return;
        }
        DestroyWindow(g_ctl_dlg);   // 同步销毁旧分组及其子页
    }
    // 如果用户从独立面板入口打开过服务面/Share/板控页，先收掉，避免同一 HWND 两个宿主。
    if (g_svc_dlg) DestroyWindow(g_svc_dlg);
    if (g_be_dlg) DestroyWindow(g_be_dlg);
    if (g_be2_dlg) DestroyWindow(g_be2_dlg);
    if (g_sh_dlg) DestroyWindow(g_sh_dlg);

    g_ctl_group = group;
    g_ctl_sel = tab;
    for (int i = 0; i < kCtlTabCount; ++i) g_ctl_page[i] = nullptr;

    HINSTANCE inst = GetModuleHandleW(nullptr);
    {
        static bool reg = false;
        if (!reg) {
            WNDCLASSEXW sc{};
            sc.cbSize = sizeof(sc);
            sc.style = CS_DBLCLKS;
            sc.lpfnWndProc = ctl_proc;
            sc.hInstance = inst;
            sc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
            sc.lpszClassName = kCtlDlgClass;
            RegisterClassExW(&sc);
            reg = true;
        }
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(900, dpi, 96), hh = MulDiv(660, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hh, &x, &y, 8);
    g_ctl_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kCtlDlgClass, ctl_group_title(group),
                                WS_POPUP | WS_CAPTION | WS_SYSMENU | WS_THICKFRAME | WS_MAXIMIZEBOX,
                                x, y, w, hh, owner, nullptr, inst, nullptr);
    if (!g_ctl_dlg) return;
    sb3::theme::attach(g_ctl_dlg);

    if (group == 0) {
        svc_dialog_open(g_ctl_dlg, 0, true);   // 供电与继电器
        if (g_svc_dlg) { g_ctl_page[0] = g_svc_dlg; ctl_embed(g_svc_dlg, g_ctl_dlg); }
        open_btn_editor(g_ctl_dlg, true);      // 板卡按钮
        if (g_be_dlg) { g_ctl_page[1] = g_be_dlg; ctl_embed(g_be_dlg, g_ctl_dlg); }
        bind_dialog_open(g_ctl_dlg, true);     // 单路绑定
        if (g_be2_dlg) { g_ctl_page[2] = g_be2_dlg; ctl_embed(g_be2_dlg, g_ctl_dlg); }
    } else if (group == 1) {
        share_dialog_open(g_ctl_dlg, true);    // Share 文件
        if (g_sh_dlg) { g_ctl_page[0] = g_sh_dlg; ctl_embed(g_sh_dlg, g_ctl_dlg); }
        svc_dialog_open(g_ctl_dlg, 1, true);   // TFTP / NFS 共用一个服务面
        if (g_svc_dlg) {
            g_ctl_page[1] = g_svc_dlg;
            g_ctl_page[2] = g_svc_dlg;
            ctl_embed(g_svc_dlg, g_ctl_dlg);
        }
    } else {
        svc_dialog_open(g_ctl_dlg, 3, true);   // TCP 转发 / 隧道
        if (g_svc_dlg) {
            g_ctl_page[0] = g_svc_dlg;
            g_ctl_page[1] = g_svc_dlg;
            ctl_embed(g_svc_dlg, g_ctl_dlg);
        }
    }

    // 页内自带的关闭按钮在分组窗口里多余，统一隐藏
    if (g_svc_close) ShowWindow(g_svc_close, SW_HIDE);
    if (g_be_close) ShowWindow(g_be_close, SW_HIDE);
    if (g_be2_close) ShowWindow(g_be2_close, SW_HIDE);

    // 先把页签和当前页摆好，最后只 Show 分组窗口一次 —— 不再让子页以顶层窗口闪出来。
    ctl_layout(g_ctl_dlg);
    ctl_show(tab);
    ShowWindow(g_ctl_dlg, SW_SHOW);
    UpdateWindow(g_ctl_dlg);
    // S90：嵌入的服务面在父窗还隐藏时排过版，IsWindowVisible 为假，保存/启动/停止
    // 这类按可见性摆位的按钮会被跳过并留在 0×0；父窗显示后必须再排一次。
    if (g_svc_dlg) svc_layout(g_svc_dlg);
    SetForegroundWindow(g_ctl_dlg);
}


HWND popup_window() {
    if (g_chan_dlg) return g_chan_dlg;
    if (g_sf_dlg) return g_sf_dlg;   // N-17：「发文件到设备」也要吃 Esc/Tab 导航
    if (g_ctl_dlg) {   // 控制面板打开时，把 Tab/Esc 导航交给当前页
        if (g_ctl_sel >= 0 && g_ctl_sel < kCtlTabCount && g_ctl_page[g_ctl_sel])
            return g_ctl_page[g_ctl_sel];
        return g_ctl_dlg;
    }
    if (g_be2_dlg) return g_be2_dlg;   // S66：单路绑定编辑器
    if (g_svc_dlg) return g_svc_dlg;   // S66：服务面面板也要吃 Tab/Esc 导航
    return nullptr;
}

HWND send_file_window() { return g_sf_dlg; }

static bool is_header_action_btn(HWND h) {
    if (!h) return false;
    for (int i = 0; i < 4; ++i)
        if (h == g_board[i]) return true;
    for (int i = 0; i < kActBarMax; ++i)
        if (h == g_act[i]) return true;
    return false;
}

bool redirect_term_keys(MSG* msg) {
    // 焦点粘在主框或会话头「重启」等按钮上时，IsDialogMessage 会把 Enter/Space 再点一次按钮。
    // 这里先交回当前终端；Enter 转成终端按键，Space 只收焦点不触发按钮。
    if (!msg || !g_main || g.tab != 0 || popup_window()) return false;
    if (msg->message != WM_KEYDOWN && msg->message != WM_KEYUP && msg->message != WM_CHAR &&
        msg->message != WM_SYSKEYDOWN && msg->message != WM_SYSKEYUP)
        return false;
    HWND f = GetFocus();
    if (!f || (f != g_main && !is_header_action_btn(f))) return false;

    HWND ft = (g_panes > 1 && g_pane_focus && IsWindowVisible(g_pane_focus)) ? g_pane_focus : g_term;
    if (!ft) return false;

    actbar_clear_defpush();
    SetFocus(ft);

    if (msg->message == WM_KEYDOWN && (msg->wParam == VK_RETURN || msg->wParam == VK_SPACE) &&
        is_header_action_btn(f)) {
        if (msg->wParam == VK_RETURN) {
            msg->hwnd = ft;
            TranslateMessage(msg);
            DispatchMessageW(msg);
        }
        return true;
    }

    msg->hwnd = ft;
    TranslateMessage(msg);
    DispatchMessageW(msg);
    return true;
}

}  // namespace ui
}  // namespace sb3
