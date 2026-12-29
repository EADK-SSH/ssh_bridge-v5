// app_main.cpp — 原生桌面壳入口（S10 去 WebView2 / S11 Supervisor / S12 桥接 / S13 壳骨架）。
//
// 用法：
//   ssh_bridge_desktop.exe                 起正式壳（菜单/工具栏/三页签/状态栏/终端输入面）
//   --self-check --screenshot a.png        等后端就绪→截图→退出码即契约
//   --stay N                               起窗口 N 秒后自动退出（脚本用）
//   --ping-window                          只做单实例检查（已有实例则唤起并退出 0）
//   --ui-bridge=0                          关 AI 桥接（默认开 127.0.0.1:18086）
//   --ui-token=xxx                         桥接鉴权（可选）
//   --version

#include <windows.h>
#include <commctrl.h>
#include <gdiplus.h>

#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cwchar>
#include <set>
#include <string>
#include <vector>

#include "app/app_ids.h"
#include "app/config.h"
#include "app/supervisor.h"
#include "bridge/win_ui_bridge.h"
#include "ui/main_window.h"
#include "ui/sb_theme.h"
#include "desktop_version.h"

namespace {

using sb3::app::CfgResult;
using sb3::app::SupSnapshot;
using sb3::app::SupState;
using sb3::app::Supervisor;

const wchar_t kTitle[] = L"EADK SSH 桥";
const UINT_PTR kTimerPoll = 4001;
const UINT_PTR kTimerStay = 4002;

Supervisor g_sup;
CfgResult g_cfg;
bool g_self_check = false;
std::wstring g_shot;
bool g_ping_only = false;
int g_stay_ms = 0;
bool g_bridge_on = true;
std::string g_ui_token;
int g_bridge_port = 0;

const wchar_t* state_text(SupState s) {
    switch (s) {
        case SupState::kIdle: return L"IDLE";
        case SupState::kAlreadyRunning: return L"ALREADY";
        case SupState::kStarting: return L"STARTING";
        case SupState::kWaiting: return L"WAITING";
        case SupState::kReady: return L"READY";
        case SupState::kFailed: return L"FAILED";
    }
    return L"?";
}

// S88：终端窗格必须自己拿 Enter/Tab/方向键，不能被主窗口的 IsDialogMessage
// 当成对话框导航键吞掉。真实键盘注入时终端此前只能收到字符，收不到 Enter。
bool is_term_view(HWND h) {
    if (!h) return false;
    wchar_t cls[64] = {0};
    if (GetClassNameW(h, cls, 64) <= 0) return false;
    return wcscmp(cls, L"SbTermView") == 0;
}

void sync_status() {
    const SupSnapshot& s = g_sup.snapshot();
    wchar_t b[256];
    std::swprintf(b, 256, L"后端 %ls · pid=%u · :%d", state_text(s.state), s.pid, s.port);
    sb3::ui::set_backend_line(b);
    // 焦点只在 UI 线程可见：200ms 定时器里采样喂给桥接（HTTP 线程 GetFocus 恒为 NULL）
    HWND f = GetFocus();
    if (f) ui_bridge_set_focus(f);
}

std::string to_utf8(const std::wstring& w) {
    if (w.empty()) return std::string();
    int n = WideCharToMultiByte(CP_UTF8, 0, w.c_str(), (int)w.size(), nullptr, 0, nullptr, nullptr);
    std::string s((size_t)n, '\0');
    WideCharToMultiByte(CP_UTF8, 0, w.c_str(), (int)w.size(), s.data(), n, nullptr, nullptr);
    return s;
}

int get_encoder_clsid(const wchar_t* mime, CLSID* clsid) {
    UINT num = 0, size = 0;
    if (Gdiplus::GetImageEncodersSize(&num, &size) != Gdiplus::Ok || size == 0) return -1;
    std::vector<BYTE> buf(size);
    auto* info = reinterpret_cast<Gdiplus::ImageCodecInfo*>(buf.data());
    if (Gdiplus::GetImageEncoders(num, size, info) != Gdiplus::Ok) return -1;
    for (UINT i = 0; i < num; ++i) {
        if (wcscmp(info[i].MimeType, mime) == 0) {
            *clsid = info[i].Clsid;
            return (int)i;
        }
    }
    return -1;
}

bool save_png(HBITMAP bmp, const wchar_t* path) {
    CLSID png{};
    if (get_encoder_clsid(L"image/png", &png) < 0) return false;
    Gdiplus::Bitmap b(bmp, nullptr);
    if (b.GetLastStatus() != Gdiplus::Ok) return false;
    return b.Save(path, &png, nullptr) == Gdiplus::Ok;
}

// 抓整窗：PRF_CHILDREN 才会把按钮/列表/状态栏一起画进来
bool capture(HWND hwnd, const std::wstring& path, int* out_colors) {
    RECT rc;
    GetWindowRect(hwnd, &rc);
    int w = rc.right - rc.left, h = rc.bottom - rc.top;
    HDC wnd = GetDC(hwnd);
    HDC mem = CreateCompatibleDC(wnd);
    BITMAPINFO bi{};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = w;
    bi.bmiHeader.biHeight = -h;
    bi.bmiHeader.biPlanes = 1;
    bi.bmiHeader.biBitCount = 32;
    bi.bmiHeader.biCompression = BI_RGB;
    void* bits = nullptr;
    HBITMAP bmp = CreateDIBSection(mem, &bi, DIB_RGB_COLORS, &bits, nullptr, 0);
    HGDIOBJ old = SelectObject(mem, bmp);
    SendMessageW(hwnd, WM_PRINT, (WPARAM)mem,
                PRF_CLIENT | PRF_CHILDREN | PRF_ERASEBKGND | PRF_NONCLIENT);
    GdiFlush();
    bool ok = save_png(bmp, path.c_str());
    if (out_colors && bits) {
        std::set<std::uint32_t> seen;
        auto* px = static_cast<std::uint32_t*>(bits);
        for (int i = 0; i < w * h; ++i) seen.insert(px[i] & 0x00FFFFFFu);
        *out_colors = (int)seen.size();
    }
    SelectObject(mem, old);
    DeleteObject(bmp);
    DeleteDC(mem);
    ReleaseDC(hwnd, wnd);
    return ok;
}

void write_log(const std::wstring& path, bool shot_ok, int colors) {    const SupSnapshot& s = g_sup.snapshot();
    FILE* fp = _wfopen(path.c_str(), L"w");
    if (!fp) return;
    std::fprintf(fp, "state=%ls pid=%u port=%d attempts=%d ready_ms=%d job=%d assigned=%d\n",
                 state_text(s.state), s.pid, s.port, s.health_attempts, s.ready_ms,
                 s.job_created ? 1 : 0, s.job_assigned ? 1 : 0);
    std::fprintf(fp, "manager=%ls\ncfg=%ls\nbridge_port=%d\n", s.manager_path.c_str(),
                 g_cfg.source.c_str(), g_bridge_port);
    std::fprintf(fp, "shot_ok=%d colors=%d shot=%ls\n", shot_ok ? 1 : 0, colors,
                 g_shot.empty() ? L"(none)" : g_shot.c_str());
    if (!s.detail.empty()) std::fprintf(fp, "detail=%ls\n", s.detail.c_str());
    std::fclose(fp);
}

// ------------------------ 窗口矩形持久化（ui_prefs.ini） ------------------------
// D7 口径：只存 UI 偏好（矩形 / 远端主机表），不存密码。
std::wstring prefs_path() {
    wchar_t up[MAX_PATH] = {0};
    if (!GetEnvironmentVariableW(L"USERPROFILE", up, MAX_PATH)) return std::wstring();
    std::wstring dir = std::wstring(up) + L"\\.ssh-bridge";
    CreateDirectoryW(dir.c_str(), nullptr);
    return dir + L"\\ui_prefs.ini";
}

void save_window_rect(HWND hwnd) {
    if (!hwnd || IsIconic(hwnd) || IsZoomed(hwnd)) return;  // 最大化/最小化不覆盖上次位置
    RECT r{};
    if (!GetWindowRect(hwnd, &r)) return;
    std::wstring p = prefs_path();
    if (p.empty()) return;
    wchar_t buf[32];
    std::swprintf(buf, 32, L"%ld", r.left);
    WritePrivateProfileStringW(L"window", L"x", buf, p.c_str());
    std::swprintf(buf, 32, L"%ld", r.top);
    WritePrivateProfileStringW(L"window", L"y", buf, p.c_str());
    std::swprintf(buf, 32, L"%ld", r.right - r.left);
    WritePrivateProfileStringW(L"window", L"w", buf, p.c_str());
    std::swprintf(buf, 32, L"%ld", r.bottom - r.top);
    WritePrivateProfileStringW(L"window", L"h", buf, p.c_str());
}

bool load_window_rect(RECT* out) {
    std::wstring p = prefs_path();
    if (p.empty()) return false;
    int x = GetPrivateProfileIntW(L"window", L"x", -100000, p.c_str());
    int y = GetPrivateProfileIntW(L"window", L"y", -100000, p.c_str());
    int w = GetPrivateProfileIntW(L"window", L"w", 0, p.c_str());
    int h = GetPrivateProfileIntW(L"window", L"h", 0, p.c_str());
    if (w < 900 || h < 560) return false;  // 太小/没存过 → 用默认
    // 夹到可见工作区，避免上次接双屏后窗口落在屏幕外
    MONITORINFO mi{};
    HMONITOR mon = MonitorFromPoint(POINT{x, y}, MONITOR_DEFAULTTONEAREST);
    mi.cbSize = sizeof(mi);
    if (mon && GetMonitorInfoW(mon, &mi)) {
        const RECT& wa = mi.rcWork;
        if (x + w < wa.left + 120) x = wa.left + 40;
        if (y + h < wa.top + 80) y = wa.top + 40;
        if (x > wa.right - 120) x = wa.right - w - 40;
        if (y > wa.bottom - 80) y = wa.bottom - h - 40;
    }
    out->left = x;
    out->top = y;
    out->right = x + w;
    out->bottom = y + h;
    return true;
}

LRESULT CALLBACK wnd_proc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    switch (msg) {
        case WM_ERASEBKGND: {
            // S43：主窗背景跟随主题
            sb3::theme::erase_bg(hwnd, (HDC)wp);
            return 1;
        }
        case WM_CTLCOLORSTATIC:
        case WM_CTLCOLOREDIT:
        case WM_CTLCOLORLISTBOX:
        case WM_CTLCOLORBTN:
            return (LRESULT)sb3::theme::ctlcolor(hwnd, msg, (HDC)wp);
        case WM_NOTIFY: {
            // S43：列表行自绘（NM_CUSTOMDRAW 必须原样把 CDRF_* 返回给控件）
            LRESULT r = 0;
            if (sb3::theme::notify_customdraw(lp, &r)) return r;
            break;
        }
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(hwnd, &ps);
            sb3::theme::erase_bg(hwnd, dc);
            EndPaint(hwnd, &ps);
            return 0;
        }
        case WM_ENTERIDLE:
            // 菜单/对话框进入空闲：顺手给弹出的 #32768 菜单窗口切深色变体
            sb3::theme::menu_idle(hwnd);
            break;
        case WM_TIMER:
            if (wp == kTimerPoll) {
                SupState before = g_sup.snapshot().state;
                SupState now = g_sup.poll();
                if (now != before) sync_status();
            } else if (wp == kTimerStay) {
                // 测试参数 --stay 必须真正退出；不能走 WM_CLOSE，否则默认关窗隐藏到托盘会挂住进程
                DestroyWindow(hwnd);
            }
            break;
        case WM_DESTROY:
            // 关键：DefWindowProc 的 WM_DESTROY 不会退消息循环。
            // 少了这条，关窗后进程与 manager 都会变成僵尸（实测 --stay 6 后仍存活）。
            save_window_rect(hwnd);
            PostQuitMessage(0);
            break;
        default:
            break;
    }
    // S53：NM_CUSTOMDRAW 之类的消息需要把 LRESULT 原样返回给控件（返回 0 会丢掉
    // CDRF_NOTIFYITEMDRAW，列表选中行就退回系统蓝），所以这里取回壳记录的结果值
    if (sb3::ui::handle_message(hwnd, msg, wp, lp)) return sb3::ui::last_message_result();
    return DefWindowProcW(hwnd, msg, wp, lp);
}

}  // namespace

// S41：启动阶段打点（定位「起了进程却没窗口/没桥接」的卡点）
void s41_step(const char* what) {
    char path[MAX_PATH] = {0};
    if (!GetModuleFileNameA(nullptr, path, MAX_PATH)) return;
    char* sl = strrchr(path, '\\');
    if (sl) *sl = 0;
    strncat(path, "\\work\\shell_trace.log", MAX_PATH - strlen(path) - 1);
    if (FILE* fp = fopen(path, "ab")) {
        SYSTEMTIME st;
        GetLocalTime(&st);
        fprintf(fp, "%02d:%02d:%02d.%03d t=%lu boot %s\n", (int)st.wHour, (int)st.wMinute,
                (int)st.wSecond, (int)st.wMilliseconds, (unsigned long)GetCurrentThreadId(), what);
        fclose(fp);
    }
}

// S40：未处理异常落盘（A2 组内），便于「壳失联」定位代码/模块
LONG WINAPI s40_unhandled(EXCEPTION_POINTERS* ep) {
    char path[MAX_PATH] = {0};
    if (GetModuleFileNameA(nullptr, path, MAX_PATH)) {
        char* sl = strrchr(path, '\\');
        if (sl) *sl = 0;
        strncat(path, "\\work\\shell_crash.log", MAX_PATH - strlen(path) - 1);
        FILE* fp = fopen(path, "ab");
        if (fp) {
            SYSTEMTIME st;
            GetLocalTime(&st);
            DWORD code = ep && ep->ExceptionRecord ? ep->ExceptionRecord->ExceptionCode : 0;
            void* addr = ep && ep->ExceptionRecord ? ep->ExceptionRecord->ExceptionAddress : nullptr;
            char mod[MAX_PATH] = {0};
            if (addr) GetModuleFileNameA(nullptr, mod, MAX_PATH);
            HMODULE hm = nullptr;
            if (addr && GetModuleHandleExA(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS |
                                           GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                                           (LPCSTR)addr, &hm) && hm)
                GetModuleFileNameA(hm, mod, MAX_PATH);
            fprintf(fp, "%04d-%02d-%02d %02d:%02d:%02d pid=%lu code=0x%08lX addr=%p module=%s\n",
                    (int)st.wYear, (int)st.wMonth, (int)st.wDay, (int)st.wHour, (int)st.wMinute,
                    (int)st.wSecond, (unsigned long)GetCurrentProcessId(), (unsigned long)code,
                    addr, mod);
            if (ep && ep->ExceptionRecord && ep->ExceptionRecord->NumberParameters >= 2) {
                fprintf(fp, "  info: %p %p\n",
                        (void*)ep->ExceptionRecord->ExceptionInformation[0],
                        (void*)ep->ExceptionRecord->ExceptionInformation[1]);
            }
            fclose(fp);
        }
    }
    return EXCEPTION_EXECUTE_HANDLER;   // 记完就走正常终止路径，别弹「已停止工作」框挡住脚本
}

int WINAPI wWinMain(HINSTANCE inst, HINSTANCE, LPWSTR, int) {
    SetUnhandledExceptionFilter(s40_unhandled);
    s41_step("enter wWinMain");

    for (int i = 1; i < __argc; ++i) {
        std::wstring a = __wargv[i];
        if (a == L"--screenshot" && i + 1 < __argc) g_shot = __wargv[++i];
        else if (a == L"--self-check") g_self_check = true;
        else if (a == L"--ping-window") g_ping_only = true;
        else if (a == L"--stay" && i + 1 < __argc) g_stay_ms = _wtoi(__wargv[++i]) * 1000;
        else if (a == L"--ui-bridge=0") g_bridge_on = false;
        else if (a.rfind(L"--ui-bridge-port=", 0) == 0) g_bridge_port = _wtoi(a.substr(17).c_str());
        else if (a.rfind(L"--ui-token=", 0) == 0) g_ui_token = to_utf8(a.substr(11));
        else if (a == L"--version") {
            MessageBoxW(nullptr, L"ssh-bridge v5 桌面端 · " SB_DESKTOP_VERSION, L"version", MB_OK);
            return 0;
        }
    }

    if (!g_sup.init_single_instance()) {
        write_log(L"s11-single-instance.txt", true, 0);
        return 0;
    }
    s41_step("single_instance ok");

    // S90：终端是英文输入面，进程固定用 US 键盘布局，避开百度输入法 TSF。
    // 现场崩溃模块是 baiducnTSF.dll（0xc000041d），且键盘布局为 0804 中文；
    // 输入法把按键吞进候选窗后，终端既收不到 WM_KEYDOWN 也收不到 WM_CHAR。
    // 只改本进程，不影响用户在其他程序里继续用中文输入法。
    if (HKL en = LoadKeyboardLayoutW(L"00000409", KLF_ACTIVATE)) {
        ActivateKeyboardLayout(en, KLF_SETFORPROCESS);
        s41_step("keyboard layout US");
    }

    Gdiplus::GdiplusStartupInput gi{};
    ULONG_PTR token = 0;
    bool gdi_ok = Gdiplus::GdiplusStartup(&token, &gi, nullptr) == Gdiplus::Ok;
    s41_step("gdiplus ok");

    INITCOMMONCONTROLSEX icc{};
    icc.dwSize = sizeof(icc);
    icc.dwICC = ICC_WIN95_CLASSES | ICC_STANDARD_CLASSES | ICC_BAR_CLASSES | ICC_LISTVIEW_CLASSES |
                ICC_TAB_CLASSES;
    InitCommonControlsEx(&icc);
    s41_step("common controls ok");

    g_cfg = sb3::app::load_config();
    s41_step("config loaded");
    g_sup.start_backend(sb3::app::exe_dir(), g_cfg.http_port, 30000);
    s41_step("backend start returned");

    WNDCLASSEXW wc{};
    wc.cbSize = sizeof(wc);
    wc.style = CS_HREDRAW | CS_VREDRAW;
    wc.lpfnWndProc = wnd_proc;
    wc.hInstance = inst;
    wc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
    wc.hbrBackground = (HBRUSH)(COLOR_BTNFACE + 1);
    wc.lpszClassName = SB_CLASS_MAIN;
    if (!RegisterClassExW(&wc)) return 1;

    RECT wr = {0, 0, 1280, 800};
    int px = 80, py = 60;
    RECT saved{};
    if (load_window_rect(&saved)) {
        px = saved.left;
        py = saved.top;
        wr.right = saved.right - saved.left;
        wr.bottom = saved.bottom - saved.top;
    } else {
        AdjustWindowRect(&wr, WS_OVERLAPPEDWINDOW, TRUE);
    }
    // S38：换显示器/拔掉副屏后，上次的矩形可能整块落在不存在的区域（窗口"看不见"）。
    // 按最近的显示器工作区夹一次，保证标题栏始终可见、尺寸不超出工作区。
    {
        RECT probe = {px, py, px + (wr.right - wr.left), py + (wr.bottom - wr.top)};
        HMONITOR mon = MonitorFromRect(&probe, MONITOR_DEFAULTTONEAREST);
        MONITORINFO mi{};
        mi.cbSize = sizeof(mi);
        if (mon && GetMonitorInfoW(mon, &mi)) {
            int mw = mi.rcWork.right - mi.rcWork.left;
            int mh = mi.rcWork.bottom - mi.rcWork.top;
            int w = wr.right - wr.left;
            int h = wr.bottom - wr.top;
            if (w > mw) w = mw;
            if (h > mh) h = mh;
            wr.right = wr.left + w;
            wr.bottom = wr.top + h;
            if (px < mi.rcWork.left) px = mi.rcWork.left;
            if (py < mi.rcWork.top) py = mi.rcWork.top;
            if (px + w > mi.rcWork.right) px = mi.rcWork.right - w;
            if (py + h > mi.rcWork.bottom) py = mi.rcWork.bottom - h;
            // S56：窗口太小时左栏会把会话区挤到 80% 以下（用户口径：会话区 ≥85%）。
            // 上次的窗口不足工作区 70% 的话，直接给一块 90% 工作区的默认窗口，
            // 居中摆好——既保占比，也不至于一打开就是个小窗。
            if (w < mw * 7 / 10 || h < mh * 7 / 10) {
                w = mw * 9 / 10;
                h = mh * 9 / 10;
                px = mi.rcWork.left + (mw - w) / 2;
                py = mi.rcWork.top + (mh - h) / 2;
                wr.right = wr.left + w;
                wr.bottom = wr.top + h;
            }
            // S82/N-18：竖屏 / 高 DPI 工作区可能比默认 90% 还窄，初始窗必须至少
            //      有 920×620（与 WM_GETMINMAXINFO 同一口径），否则会建出比最小尺寸还小
            //      的窗口，左栏/工具栏第一帧就会被挤坏。
            int min_w = 920, min_h = 620;
            if (w < min_w) w = min_w;
            if (h < min_h) h = min_h;
            if (w > mw) w = mw;
            if (h > mh) h = mh;
            wr.right = wr.left + w;
            wr.bottom = wr.top + h;
            if (px + w > mi.rcWork.right) px = mi.rcWork.right - w;
            if (py + h > mi.rcWork.bottom) py = mi.rcWork.bottom - h;
        }
    }
    // S59：WS_CLIPCHILDREN —— 父窗擦背景/重绘时必须跳过所有子控件区域。
    //      少了这一位，任何一次 erase 都会先把按钮、状态栏、列表刷成底色再等子窗重画，
    //      肉眼看就是「按钮闪一下、状态栏闪一下」（v2/v3 没有这个问题的差别就在这里）。
    HWND hwnd = CreateWindowExW(0, SB_CLASS_MAIN, kTitle,
                                WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN, px, py,
                                wr.right - wr.left, wr.bottom - wr.top, nullptr, nullptr, inst,
                                nullptr);
    if (!hwnd) return 1;
    ui_bridge_set_id(hwnd, "window.main");

    int backend_port = g_sup.snapshot().port;
    sb3::ui::set_backend_port(backend_port > 0 ? backend_port : g_cfg.http_port);
    sb3::ui::attach(hwnd, inst);
    ShowWindow(hwnd, SW_SHOW);
    UpdateWindow(hwnd);
    sync_status();

    if (g_bridge_on) {
        if (!g_ui_token.empty()) ui_bridge_set_token(g_ui_token.c_str());
        g_bridge_port = ui_bridge_start(hwnd, g_bridge_port > 0 ? g_bridge_port : 18086);
    }

    if (g_ping_only) {
        DestroyWindow(hwnd);
        if (gdi_ok) Gdiplus::GdiplusShutdown(token);
        return 0;
    }

    SetTimer(hwnd, kTimerPoll, 200, nullptr);
    if (g_stay_ms > 0) SetTimer(hwnd, kTimerStay, (UINT)g_stay_ms, nullptr);

    if (g_self_check) {
        unsigned long long t0 = GetTickCount64();
        while (g_sup.snapshot().state == SupState::kWaiting ||
               g_sup.snapshot().state == SupState::kIdle) {
            MSG msg{};
            while (PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
                HWND pop = sb3::ui::popup_window();
                if (!pop && sb3::ui::redirect_term_keys(&msg)) continue;
                bool term = !pop && is_term_view(msg.hwnd);
                bool done = pop && IsDialogMessageW(pop, &msg);
                if (!done && (term || !IsDialogMessageW(hwnd, &msg))) {
                    TranslateMessage(&msg);
                    DispatchMessageW(&msg);
                }
            }
            g_sup.poll();
            sync_status();
            if (GetTickCount64() - t0 > 8000) break;
            Sleep(120);
        }
        sync_status();
        UpdateWindow(hwnd);
        int colors = 0;
        bool shot_ok = g_shot.empty() || capture(hwnd, g_shot, &colors);
        write_log(L"s13-selfcheck.txt", shot_ok, colors);
        bool ok = shot_ok && g_sup.snapshot().state == SupState::kReady;
        if (g_bridge_on) ui_bridge_stop();
        g_sup.shutdown();
        DestroyWindow(hwnd);
        if (gdi_ok) Gdiplus::GdiplusShutdown(token);
        return ok ? 0 : 1;
    }

    MSG msg{};
    unsigned long long last_health = GetTickCount64();
    int dead_streak = 0;
    bool quit = false;
    // S48：Alt 助记键（F/V/T/H）→ 打开自绘菜单条对应下拉。
    // 不用 TranslateAccelerator：实测 PostMessage 进来的 SYSKEY 它不认（真键盘才认），
    // 而且焦点通常在终端/列表/编辑框这些子窗口上，主窗口收不到 SYSKEY —— 这里在消息循环里
    // 按「Alt 上下文位 + 键名」兜住，命中就投一条 WM_COMMAND 给主窗，走同一条命令分支。
    while (!quit) {
        // 后端自愈：manager 偶发崩溃（WER 里 ntdll c0000005）会让整个界面变成“拉取失败”。
        // 每 3 秒探活一次；连续两次探不通就重拉 manager（Supervisor 内部限 3 次）。
        unsigned long long nowt = GetTickCount64();
        if (nowt - last_health >= 3000) {
            last_health = nowt;
            if (g_sup.snapshot().state == SupState::kReady && !g_sup.healthy()) {
                if (++dead_streak >= 2) {
                    dead_streak = 0;
                    g_sup.restart(sb3::app::exe_dir(), g_cfg.http_port);
                    sync_status();
                }
            } else {
                dead_streak = 0;
            }
        }
        bool had = false;
        while (PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
            had = true;
            if (msg.message == WM_QUIT) {
                quit = true;
                break;
            }
            // S48：Alt+F/V/T/H —— 在进入对话框管理/分派之前拦下来（焦点在子控件也有效）
            if (msg.message == WM_SYSKEYDOWN && (msg.lParam & 0x20000000) &&
                GetAncestor(msg.hwnd, GA_ROOT) == hwnd) {
                int mn = 0;
                switch (msg.wParam) {
                    case 'F': mn = CMD_MNEMONIC_FILE; break;
                    case 'V': mn = CMD_MNEMONIC_VIEW; break;
                    case 'T': mn = CMD_MNEMONIC_TOOL; break;
                    case 'H': mn = CMD_MNEMONIC_HELP; break;
                    default: mn = 0; break;
                }
                if (mn) {
                    PostMessageW(hwnd, WM_COMMAND, (WPARAM)mn, 0);
                    continue;
                }
            }
            // Tab / Shift+Tab / 方向键 / Esc 的控件间导航必须交给对话框管理器，
            // 否则 Tab 只在同一控件内循环，键盘可达性直接缺失。
            // 先喂给当前弹出的模型窗口（通道参数对话框），再喂主窗口。
            HWND pop = sb3::ui::popup_window();
            // N-17：发文件窗是自绘自管窗口，不是真对话框——焦点落在子控件（通道下拉、
            // 文件框）时 Esc 既不生成 IDCANCEL 也传不到窗口过程。这里统一兜底成取消。
            HWND sf = sb3::ui::send_file_window();
            if (sf && msg.message == WM_KEYDOWN && msg.wParam == VK_ESCAPE &&
                (msg.hwnd == sf || IsChild(sf, msg.hwnd))) {
                PostMessageW(sf, WM_COMMAND, MAKEWPARAM(IDCANCEL, 0), 0);
                continue;
            }
            // S88/S91：SbTermView 跳过 IsDialogMessage（保留 Enter/Tab），但仍必须
            // Translate+Dispatch——旧写法 term=true 时直接丢消息，点进会话后无法输入。
            // 会话头按钮/主框上的键由 redirect_term_keys 先交回终端，避免 Enter 反复点「重启」。
            if (!pop && sb3::ui::redirect_term_keys(&msg)) continue;
            bool term = !pop && is_term_view(msg.hwnd);
            bool done = pop && IsDialogMessageW(pop, &msg);
            if (!done && (term || !IsDialogMessageW(hwnd, &msg))) {
                TranslateMessage(&msg);
                DispatchMessageW(&msg);
            }
        }
        if (quit) break;
        if (!had) MsgWaitForMultipleObjectsEx(0, nullptr, 120, QS_ALLINPUT, 0);
    }
    if (g_bridge_on) ui_bridge_stop();
    g_sup.shutdown();
    if (gdi_ok) Gdiplus::GdiplusShutdown(token);
    return 0;
}

