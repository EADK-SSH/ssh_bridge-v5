// ssh_bridge_desktop.exe — EADK SSH Bridge v5 的 Windows 托盘启动器。
//
// 只负责用户明确要求的桌面行为：启动后打开工具主页（Web UI），
// 常驻右下角托盘；关闭浏览器页面不影响托盘；托盘右键只提供
// 「打开主页 / 打开 Agent 接口 / 开机自启（勾选） / 退出」。
// 不包含 V4 的完整桌面 IDE、分屏终端或额外菜单（Issues、主页、升级等）。

#ifndef UNICODE
#define UNICODE
#endif
#ifndef _UNICODE
#define _UNICODE
#endif
#define _WIN32_WINNT 0x0A00
#define WIN32_LEAN_AND_MEAN

#include <windows.h>
#include <shellapi.h>
#include <winhttp.h>

#include <algorithm>
#include <cstdint>
#include <cstdio>
#include <string>
#include <vector>

#include "desktop_res.h"
#include "desktop_version.h"

namespace {

constexpr UINT kMsgTrayIcon = WM_APP + 1;
constexpr UINT kMsgOpenHome = WM_APP + 2;
constexpr UINT_PTR kTimerReady = 1;
constexpr UINT kTrayId = 1;

constexpr UINT kCmdOpenHome = 1001;
constexpr UINT kCmdOpenAgent = 1002;
constexpr UINT kCmdAutostart = 1003;
constexpr UINT kCmdExit = 1004;

constexpr wchar_t kWindowClass[] = L"EadkSshBridgeDesktopTrayV5";
constexpr wchar_t kMutexName[] = L"Local\\EADKSSHBridgeDesktopTrayV5";
constexpr wchar_t kRunValue[] = L"EADK SSH Bridge";
constexpr wchar_t kRunKey[] = L"Software\\Microsoft\\Windows\\CurrentVersion\\Run";
constexpr wchar_t kAgentHelpPath[] = L"/agent-help";
constexpr wchar_t kAgentScanPath[] = L"/agent/scan";
constexpr wchar_t kHealthPath[] = L"/health";
constexpr int kDefaultPort = 18081;

HWND g_hwnd = nullptr;
HICON g_icon = nullptr;
NOTIFYICONDATAW g_nid{};
bool g_tray_added = false;
bool g_tray_add_attempted = false;
HANDLE g_mutex = nullptr;
HANDLE g_job = nullptr;
HANDLE g_child = nullptr;
int g_port_override = 0;
bool g_no_browser = false;
bool g_no_launch = false;
bool g_opened_home = false;
int g_ready_attempts = 0;
UINT g_taskbar_created_msg = 0;

std::wstring exe_path() {
    std::vector<wchar_t> buf(32768, L'\0');
    DWORD n = GetModuleFileNameW(nullptr, buf.data(), static_cast<DWORD>(buf.size()));
    if (n == 0) return L"";
    return std::wstring(buf.data(), n);
}

std::wstring exe_dir() {
    std::wstring p = exe_path();
    const std::size_t cut = p.find_last_of(L"\\/");
    return cut == std::wstring::npos ? L"." : p.substr(0, cut);
}

std::wstring join_path(const std::wstring& dir, const wchar_t* name) {
    if (dir.empty()) return name;
    if (dir.back() == L'\\' || dir.back() == L'/') return dir + name;
    return dir + L"\\" + name;
}

bool file_exists(const std::wstring& path) {
    const DWORD attrs = GetFileAttributesW(path.c_str());
    return attrs != INVALID_FILE_ATTRIBUTES && !(attrs & FILE_ATTRIBUTE_DIRECTORY);
}

bool read_file(const std::wstring& path, std::string* out) {
    FILE* fp = _wfopen(path.c_str(), L"rb");
    if (!fp) return false;
    char buf[8192];
    std::size_t n = 0;
    while ((n = std::fread(buf, 1, sizeof(buf), fp)) > 0) out->append(buf, n);
    std::fclose(fp);
    return true;
}

std::wstring widen_utf8(const std::string& s) {
    if (s.empty()) return L"";
    const int n = MultiByteToWideChar(CP_UTF8, 0, s.data(), static_cast<int>(s.size()), nullptr, 0);
    if (n <= 0) return L"";
    std::wstring w(static_cast<std::size_t>(n), L'\0');
    MultiByteToWideChar(CP_UTF8, 0, s.data(), static_cast<int>(s.size()), &w[0], n);
    return w;
}

// 在 JSON 文本中读取紧跟在 key 后面的整数（配置解析只读端口，不引入 JSON 库）。
int scan_key_int(const std::string& text, const char* key, std::size_t start = 0) {
    const std::string needle = std::string("\"") + key + "\"";
    std::size_t pos = text.find(needle, start);
    if (pos == std::string::npos) return -1;
    pos = text.find(':', pos + needle.size());
    if (pos == std::string::npos) return -1;
    ++pos;
    while (pos < text.size() &&
           (text[pos] == ' ' || text[pos] == '\t' || text[pos] == '\n' || text[pos] == '\r')) {
        ++pos;
    }
    int value = 0;
    bool got = false;
    while (pos < text.size() && text[pos] >= '0' && text[pos] <= '9') {
        value = value * 10 + (text[pos] - '0');
        got = true;
        ++pos;
    }
    if (!got || value < 1 || value > 65535) return -1;
    return value;
}

int configured_port() {
    if (g_port_override >= 1 && g_port_override <= 65535) return g_port_override;

    std::vector<std::wstring> candidates;
    candidates.push_back(join_path(exe_dir(), L"config.json"));
    candidates.push_back(join_path(exe_dir(), L"ssh_bridge_config.json"));
    wchar_t cwd[32768] = {0};
    if (GetCurrentDirectoryW(32768, cwd) > 0) {
        const std::wstring c = cwd;
        candidates.push_back(join_path(c, L"config.json"));
        candidates.push_back(join_path(c, L"ssh_bridge_config.json"));
    }
    if (const wchar_t* home = _wgetenv(L"USERPROFILE")) {
        const std::wstring hb = join_path(home, L".ssh-bridge");
        candidates.push_back(join_path(hb, L"config.json"));
        candidates.push_back(join_path(hb, L"ssh_bridge_config.json"));
    }

    for (const std::wstring& path : candidates) {
        std::string text;
        if (!read_file(path, &text)) continue;
        int port = scan_key_int(text, "http_port");
        if (port < 0) {
            const std::size_t web_pos = text.find("\"web\"");
            if (web_pos != std::string::npos) port = scan_key_int(text, "port", web_pos);
        }
        if (port > 0) return port;
    }
    return kDefaultPort;
}

bool http_get(int port, const wchar_t* path, int timeout_ms, std::string* body) {
    HINTERNET session = WinHttpOpen(L"EADKSSHBridgeTray/1.0", WINHTTP_ACCESS_TYPE_DEFAULT_PROXY,
                                    WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!session) return false;
    WinHttpSetTimeouts(session, timeout_ms, timeout_ms, timeout_ms, timeout_ms);
    HINTERNET connect = WinHttpConnect(session, L"127.0.0.1", static_cast<INTERNET_PORT>(port), 0);
    if (!connect) {
        WinHttpCloseHandle(session);
        return false;
    }
    HINTERNET request = WinHttpOpenRequest(connect, L"GET", path, nullptr, WINHTTP_NO_REFERER,
                                           WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
    bool ok = false;
    if (request) {
        if (WinHttpSendRequest(request, WINHTTP_NO_ADDITIONAL_HEADERS, 0, WINHTTP_NO_REQUEST_DATA, 0, 0, 0) &&
            WinHttpReceiveResponse(request, nullptr)) {
            DWORD status = 0;
            DWORD status_size = sizeof(status);
            if (WinHttpQueryHeaders(request, WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                                    WINHTTP_HEADER_NAME_BY_INDEX, &status, &status_size,
                                    WINHTTP_NO_HEADER_INDEX) &&
                status == 200) {
                ok = true;
                if (body) {
                    body->clear();
                    DWORD avail = 0;
                    while (WinHttpQueryDataAvailable(request, &avail) && avail > 0) {
                        std::vector<char> chunk(avail);
                        DWORD read = 0;
                        if (!WinHttpReadData(request, chunk.data(), avail, &read) || read == 0) break;
                        body->append(chunk.data(), read);
                        if (body->size() > 512 * 1024) break;
                    }
                }
            }
        }
        WinHttpCloseHandle(request);
    }
    WinHttpCloseHandle(connect);
    WinHttpCloseHandle(session);
    return ok;
}

bool backend_ready() { return http_get(configured_port(), kHealthPath, 600, nullptr); }

std::wstring make_url(const std::wstring& host, int port, const wchar_t* path) {
    return L"http://" + host + L":" + std::to_wstring(port) + path;
}

void open_url(const std::wstring& url) {
    if (g_no_browser) return;
    ShellExecuteW(nullptr, L"open", url.c_str(), nullptr, nullptr, SW_SHOWNORMAL);
}

void open_home() {
    const int port = configured_port();
    open_url(make_url(L"127.0.0.1", port, L"/"));
    g_opened_home = true;
}

std::string json_string_field(const std::string& text, const char* key) {
    const std::string needle = std::string("\"") + key + "\"";
    std::size_t pos = text.find(needle);
    if (pos == std::string::npos) return "";
    pos = text.find(':', pos + needle.size());
    if (pos == std::string::npos) return "";
    ++pos;
    while (pos < text.size() && (text[pos] == ' ' || text[pos] == '\t' || text[pos] == '\n' || text[pos] == '\r')) ++pos;
    if (pos >= text.size() || text[pos] != '"') return "";
    ++pos;
    std::string out;
    while (pos < text.size()) {
        const char c = text[pos++];
        if (c == '"') break;
        if (c == '\\' && pos < text.size()) {
            const char e = text[pos++];
            if (e == 'n') out.push_back('\n');
            else if (e == 'r') out.push_back('\r');
            else if (e == 't') out.push_back('\t');
            else out.push_back(e);
        } else {
            out.push_back(c);
        }
    }
    return out;
}

void open_agent() {
    const int port = configured_port();
    std::string host = "127.0.0.1";
    std::string body;
    if (http_get(port, kAgentScanPath, 1500, &body)) {
        std::string scan_host = json_string_field(body, "host_ip_resolved");
        if (scan_host.empty()) scan_host = json_string_field(body, "host_ip");
        if (!scan_host.empty() && scan_host != "0.0.0.0" && scan_host != "::") host = scan_host;
    }
    open_url(make_url(widen_utf8(host), port, kAgentHelpPath));
}

bool autostart_on() {
    HKEY key = nullptr;
    if (RegOpenKeyExW(HKEY_CURRENT_USER, kRunKey, 0, KEY_READ, &key) != ERROR_SUCCESS) return false;
    DWORD type = 0;
    DWORD cb = 0;
    LONG rc = RegQueryValueExW(key, kRunValue, nullptr, &type, nullptr, &cb);
    if (rc == ERROR_SUCCESS && (type == REG_SZ || type == REG_EXPAND_SZ) && cb > sizeof(wchar_t)) {
        RegCloseKey(key);
        return true;
    }
    RegCloseKey(key);
    return false;
}

bool autostart_apply(bool enable) {
    HKEY key = nullptr;
    if (RegCreateKeyExW(HKEY_CURRENT_USER, kRunKey, 0, nullptr, 0, KEY_SET_VALUE, nullptr, &key, nullptr) !=
        ERROR_SUCCESS) {
        return false;
    }
    LONG rc = ERROR_SUCCESS;
    if (enable) {
        const std::wstring cmd = L"\"" + exe_path() + L"\"";
        rc = RegSetValueExW(key, kRunValue, 0, REG_SZ, reinterpret_cast<const BYTE*>(cmd.c_str()),
                            static_cast<DWORD>((cmd.size() + 1) * sizeof(wchar_t)));
    } else {
        rc = RegDeleteValueW(key, kRunValue);
        if (rc == ERROR_FILE_NOT_FOUND) rc = ERROR_SUCCESS;
    }
    RegCloseKey(key);
    return rc == ERROR_SUCCESS;
}

bool start_backend_if_needed() {
    if (backend_ready()) return true;
    if (g_no_launch) return false;

    const std::wstring mgr = join_path(exe_dir(), L"ssh_bridge_manager.exe");
    if (!file_exists(mgr)) return false;

    if (!g_job) {
        g_job = CreateJobObjectW(nullptr, nullptr);
        if (g_job) {
            JOBOBJECT_EXTENDED_LIMIT_INFORMATION li{};
            li.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
            SetInformationJobObject(g_job, JobObjectExtendedLimitInformation, &li, sizeof(li));
        }
    }

    std::wstring cmd = L"\"" + mgr + L"\"";
    STARTUPINFOW si{};
    si.cb = sizeof(si);
    si.dwFlags = STARTF_USESHOWWINDOW;
    si.wShowWindow = SW_HIDE;
    PROCESS_INFORMATION pi{};
    const std::wstring dir = exe_dir();
    const BOOL ok = CreateProcessW(nullptr, cmd.data(), nullptr, nullptr, FALSE,
                                   CREATE_SUSPENDED | CREATE_NO_WINDOW, nullptr, dir.c_str(), &si, &pi);
    if (!ok) return false;
    if (g_job) AssignProcessToJobObject(g_job, pi.hProcess);
    ResumeThread(pi.hThread);
    CloseHandle(pi.hThread);
    g_child = pi.hProcess;
    return false;  // 尚未就绪，由定时器等待 /health
}

void tray_add_or_update(HWND hwnd) {
    ZeroMemory(&g_nid, sizeof(g_nid));
    g_nid.cbSize = sizeof(g_nid);
    g_nid.hWnd = hwnd;
    g_nid.uID = kTrayId;
    g_nid.uFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP;
    g_nid.uCallbackMessage = kMsgTrayIcon;
    g_nid.hIcon = g_icon;
    wcscpy_s(g_nid.szTip, L"EADK SSH Bridge");
    if (!g_tray_added) {
        g_tray_added = Shell_NotifyIconW(NIM_ADD, &g_nid) != FALSE;
        g_tray_add_attempted = true;
    } else {
        Shell_NotifyIconW(NIM_MODIFY, &g_nid);
    }
}

void tray_remove() {
    if (g_tray_added && g_nid.hWnd) {
        Shell_NotifyIconW(NIM_DELETE, &g_nid);
        g_tray_added = false;
    }
}

void show_tray_menu(HWND hwnd) {
    HMENU menu = CreatePopupMenu();
    if (!menu) return;
    AppendMenuW(menu, MF_STRING, kCmdOpenHome, L"打开主页");
    AppendMenuW(menu, MF_STRING, kCmdOpenAgent, L"打开 Agent 接口");
    AppendMenuW(menu, MF_SEPARATOR, 0, nullptr);
    AppendMenuW(menu, MF_STRING | (autostart_on() ? MF_CHECKED : 0), kCmdAutostart, L"开机自启");
    AppendMenuW(menu, MF_SEPARATOR, 0, nullptr);
    AppendMenuW(menu, MF_STRING, kCmdExit, L"退出");

    POINT pt{};
    GetCursorPos(&pt);
    SetForegroundWindow(hwnd);
    TrackPopupMenu(menu, TPM_RIGHTBUTTON | TPM_BOTTOMALIGN | TPM_LEFTALIGN, pt.x, pt.y, 0, hwnd, nullptr);
    PostMessageW(hwnd, WM_NULL, 0, 0);
    DestroyMenu(menu);
}

void handle_command(HWND hwnd, UINT id) {
    switch (id) {
        case kCmdOpenHome:
            open_home();
            break;
        case kCmdOpenAgent:
            open_agent();
            break;
        case kCmdAutostart: {
            const bool next = !autostart_on();
            if (!autostart_apply(next)) {
                MessageBoxW(hwnd, L"开机自启设置失败，请检查当前用户注册表权限。", L"EADK SSH Bridge",
                            MB_OK | MB_ICONWARNING);
            }
            break;
        }
        case kCmdExit:
            DestroyWindow(hwnd);
            break;
        default:
            break;
    }
}

void cleanup_child() {
    if (g_job) {
        CloseHandle(g_job);  // KILL_ON_JOB_CLOSE：托盘退出时结束本进程拉起的 manager
        g_job = nullptr;
    }
    if (g_child) {
        if (!g_job) TerminateProcess(g_child, 0);  // Job 创建失败时的兜底，避免留下孤儿 Manager
        CloseHandle(g_child);
        g_child = nullptr;
    }
}

LRESULT CALLBACK wnd_proc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (g_taskbar_created_msg && msg == g_taskbar_created_msg) {
        g_tray_added = false;
        tray_add_or_update(hwnd);
        return 0;
    }
    switch (msg) {
        case WM_CREATE:
            g_hwnd = hwnd;
            g_icon = LoadIconW(GetModuleHandleW(nullptr), MAKEINTRESOURCEW(IDI_APPICON));
            tray_add_or_update(hwnd);
            start_backend_if_needed();
            if (!g_no_browser) SetTimer(hwnd, kTimerReady, 500, nullptr);
            return 0;
        case WM_TIMER:
            if (wp == kTimerReady) {
                ++g_ready_attempts;
                const bool ready = backend_ready();
                const bool give_up = g_ready_attempts >= 20;  // 最多等 10 秒
                if (ready || give_up || !g_child) {
                    KillTimer(hwnd, kTimerReady);
                    if (!g_opened_home && (ready || give_up || !file_exists(join_path(exe_dir(), L"ssh_bridge_manager.exe")))) {
                        open_home();
                    }
                }
            }
            return 0;
        case kMsgOpenHome:
            open_home();
            return 0;
        case kMsgTrayIcon:
            switch (LOWORD(lp)) {
                case WM_LBUTTONUP:
                case WM_LBUTTONDBLCLK:
                    open_home();
                    break;
                case WM_RBUTTONUP:
                case WM_CONTEXTMENU:
                    show_tray_menu(hwnd);
                    break;
                default:
                    break;
            }
            return 0;
        case WM_COMMAND:
            handle_command(hwnd, LOWORD(wp));
            return 0;
        case WM_CLOSE:
            DestroyWindow(hwnd);
            return 0;
        case WM_DESTROY:
            KillTimer(hwnd, kTimerReady);
            tray_remove();
            cleanup_child();
            g_hwnd = nullptr;
            PostQuitMessage(0);
            return 0;
        default:
            return DefWindowProcW(hwnd, msg, wp, lp);
    }
}

bool parse_args(std::wstring* err) {
    int argc = 0;
    LPWSTR* argv = CommandLineToArgvW(GetCommandLineW(), &argc);
    if (!argv) return true;
    for (int i = 1; i < argc; ++i) {
        const std::wstring a = argv[i];
        if (a == L"--no-browser") {
            g_no_browser = true;
        } else if (a == L"--no-launch") {
            g_no_launch = true;
        } else if (a.rfind(L"--port=", 0) == 0) {
            const int p = _wtoi(a.substr(7).c_str());
            if (p < 1 || p > 65535) {
                *err = L"无效的 --port 值：" + a;
                LocalFree(argv);
                return false;
            }
            g_port_override = p;
        } else if (a == L"--port" && i + 1 < argc) {
            const int p = _wtoi(argv[++i]);
            if (p < 1 || p > 65535) {
                *err = L"无效的 --port 值";
                LocalFree(argv);
                return false;
            }
            g_port_override = p;
        }
    }
    LocalFree(argv);
    return true;
}

}  // namespace

int WINAPI wWinMain(HINSTANCE hInst, HINSTANCE, PWSTR, int) {
    std::wstring err;
    if (!parse_args(&err)) {
        MessageBoxW(nullptr, err.c_str(), L"EADK SSH Bridge", MB_OK | MB_ICONERROR);
        return 2;
    }

    g_mutex = CreateMutexW(nullptr, TRUE, kMutexName);
    if (g_mutex && GetLastError() == ERROR_ALREADY_EXISTS) {
        HWND existing = nullptr;
        for (int i = 0; i < 20 && !existing; ++i) {
            existing = FindWindowW(kWindowClass, nullptr);
            if (!existing) Sleep(50);
        }
        if (existing) PostMessageW(existing, kMsgOpenHome, 0, 0);
        CloseHandle(g_mutex);
        return 0;
    }

    g_taskbar_created_msg = RegisterWindowMessageW(L"TaskbarCreated");

    WNDCLASSW wc{};
    wc.lpfnWndProc = wnd_proc;
    wc.hInstance = hInst;
    wc.lpszClassName = kWindowClass;
    wc.hIcon = LoadIconW(hInst, MAKEINTRESOURCEW(IDI_APPICON));
    RegisterClassW(&wc);

    const HWND hwnd = CreateWindowExW(0, kWindowClass, L"EADK SSH Bridge", WS_OVERLAPPED,
                                      0, 0, 0, 0, nullptr, nullptr, hInst, nullptr);
    if (!hwnd) {
        cleanup_child();
        if (g_mutex) CloseHandle(g_mutex);
        return 1;
    }

    MSG msg{};
    while (GetMessageW(&msg, nullptr, 0, 0) > 0) {
        TranslateMessage(&msg);
        DispatchMessageW(&msg);
    }

    if (g_mutex) {
        ReleaseMutex(g_mutex);
        CloseHandle(g_mutex);
        g_mutex = nullptr;
    }
    return static_cast<int>(msg.wParam);
}