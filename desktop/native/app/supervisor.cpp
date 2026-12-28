// supervisor.cpp — 单实例 + Job(KILL_ON_JOB_CLOSE) + 拉起 manager + /health 轮询。
//
// 设计取舍：
//  * 自己 CreateProcess 而不是 ShellExecute：必须拿到进程句柄才能 Assign 进 Job。
//  * 先 CREATE_SUSPENDED 再 Assign 再 Resume：避免 manager 在入 Job 前就派生孙进程。
//  * 不用 WinHttpSetTimeouts 之外的花活：/health 是 GET，本来就可安全重试。
//  * 端口只从调用方传入（config.cpp 解析），supervisor 不猜端口。

#include "app/supervisor.h"

#include <winhttp.h>

#include <cstdio>

namespace sb3 {
namespace app {

const wchar_t kDesktopWindowClass[] = L"SbDesktopNative";

namespace {

const wchar_t kMutexName[] = L"Local\\SbDesktopSingleInstance.v5";
const wchar_t kJobName[] = L"SbDesktopJob.v5";

// 进程创建时间 → 毫秒（单调时钟不依赖系统时间被改）
unsigned long long now_ms() {
    LARGE_INTEGER f{}, c{};
    QueryPerformanceFrequency(&f);
    QueryPerformanceCounter(&c);
    if (f.QuadPart <= 0) return 0;
    return static_cast<unsigned long long>(c.QuadPart) * 1000ull /
           static_cast<unsigned long long>(f.QuadPart);
}

void focus_existing_window() {
    HWND h = FindWindowW(kDesktopWindowClass, nullptr);
    if (!h) return;
    if (IsIconic(h)) ShowWindow(h, SW_RESTORE);
    SetForegroundWindow(h);
}

}  // namespace

Supervisor::~Supervisor() { shutdown(); }

bool Supervisor::init_single_instance() {
    mutex_ = CreateMutexW(nullptr, TRUE, kMutexName);
    if (!mutex_) {
        snap_.state = SupState::kFailed;
        snap_.detail = L"CreateMutex 失败";
        return true;  // 拿不到互斥不该阻止启动，只降级
    }
    if (GetLastError() == ERROR_ALREADY_EXISTS) {
        snap_.state = SupState::kAlreadyRunning;
        snap_.detail = L"已有实例在运行，已尝试唤起其窗口";
        focus_existing_window();
        return false;
    }
    snap_.mutex_held = true;
    snap_.state = SupState::kIdle;
    return true;
}

bool Supervisor::start_backend(const std::wstring& exe_dir, int port, int deadline_ms) {
    snap_.port = port;
    snap_.deadline_ms = deadline_ms;
    adopted_ = false;
    if (port <= 0) {
        snap_.state = SupState::kFailed;
        snap_.detail = L"端口无效";
        return false;
    }

    std::wstring exe = exe_dir;
    if (!exe.empty() && exe.back() != L'\\' && exe.back() != L'/') exe += L'\\';
    exe += L"ssh_bridge_manager.exe";
    snap_.manager_path = exe;

    // S38：端口上已经有健康的后端就**接管**，不再拉第二个。
    // 两个 manager 会抢同一批 COM 口（第二个打不开串口），串口写、回显、退出判定全崩；
    // 用户手工先起了 manager 的场景必须走这条，而不是硬起一个同端口的新进程。
    if (http_health(1200)) {
        snap_.state = SupState::kReady;
        snap_.adopted = true;
        snap_.ready_ms = 0;
        snap_.health_attempts = 1;
        snap_.detail = L"接管已在运行的后端（127.0.0.1:" + std::to_wstring(port) + L"）";
        return true;
    }

    if (GetFileAttributesW(exe.c_str()) == INVALID_FILE_ATTRIBUTES) {
        snap_.state = SupState::kFailed;
        snap_.detail = L"找不到 ssh_bridge_manager.exe（应与桌面壳同目录）";
        return false;
    }

    // Job：句柄一关，整个 Job 内的进程一起被杀（UI 崩了不留孤儿 manager）
    job_ = CreateJobObjectW(nullptr, kJobName);
    if (job_) {
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION li{};
        // KILL_ON_JOB_CLOSE：UI 崩溃时回收 manager，不留孤儿。
        // BREAKAWAY_OK：允许 self-update 的 updater 用 CREATE_BREAKAWAY_FROM_JOB
        // 逃出 Job；否则 updater 杀 desktop 后会被同一个 Job 连带杀死。
        li.BasicLimitInformation.LimitFlags =
            JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_BREAKAWAY_OK;
        snap_.job_created = SetInformationJobObject(job_, JobObjectExtendedLimitInformation, &li,
                                                    sizeof(li)) != FALSE;
    }

    std::wstring cmd = L"\"" + exe + L"\"";
    STARTUPINFOW si{};
    si.dwFlags = STARTF_USESHOWWINDOW;
    si.wShowWindow = SW_HIDE;
    PROCESS_INFORMATION pi{};
    std::wstring mutable_cmd = cmd;
    BOOL ok = CreateProcessW(nullptr, mutable_cmd.data(), nullptr, nullptr, FALSE,
                             CREATE_SUSPENDED | CREATE_NO_WINDOW, nullptr, exe_dir.c_str(), &si,
                             &pi);
    if (!ok) {
        snap_.state = SupState::kFailed;
        snap_.detail = L"CreateProcess 失败（manager 起不来）";
        return false;
    }

    if (job_) {
        snap_.job_assigned = AssignProcessToJobObject(job_, pi.hProcess) != FALSE;
        if (!snap_.job_assigned) {
            snap_.detail = L"AssignProcessToJobObject 失败（父进程可能已在别的 Job 里）";
        }
    }
    ResumeThread(pi.hThread);
    CloseHandle(pi.hThread);
    proc_ = pi.hProcess;
    snap_.pid = pi.dwProcessId;
    snap_.state = SupState::kWaiting;
    start_tick_ = now_ms();
    return true;
}

bool Supervisor::http_health(int timeout_ms) {
    HINTERNET sess = WinHttpOpen(L"sb-desktop/1.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                 WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!sess) return false;
    WinHttpSetTimeouts(sess, timeout_ms, timeout_ms, timeout_ms, timeout_ms);
    bool ok = false;
    HINTERNET conn = WinHttpConnect(sess, L"127.0.0.1", static_cast<INTERNET_PORT>(snap_.port), 0);
    if (conn) {
        HINTERNET req = WinHttpOpenRequest(conn, L"GET", L"/health", nullptr, WINHTTP_NO_REFERER,
                                           WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
        if (req) {
            if (WinHttpSendRequest(req, WINHTTP_NO_ADDITIONAL_HEADERS, 0,
                                   WINHTTP_NO_REQUEST_DATA, 0, 0, 0) &&
                WinHttpReceiveResponse(req, nullptr)) {
                DWORD code = 0;
                DWORD size = sizeof(code);
                WinHttpQueryHeaders(req, WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                                    WINHTTP_NO_HEADER_INDEX, &code, &size, nullptr);
                ok = (code == 200);
            }
            WinHttpCloseHandle(req);
        }
        WinHttpCloseHandle(conn);
    }
    WinHttpCloseHandle(sess);
    return ok;
}

SupState Supervisor::poll() {
    if (snap_.state != SupState::kWaiting) return snap_.state;
    ++snap_.health_attempts;

    if (proc_) {
        DWORD code = 0;
        if (GetExitCodeProcess(proc_, &code) && code != STILL_ACTIVE) {
            snap_.state = SupState::kFailed;
            snap_.detail = L"manager 已退出（code=" + std::to_wstring(code) + L"）";
            return snap_.state;
        }
    }

    if (http_health(800)) {
        snap_.state = SupState::kReady;
        snap_.ready_ms = static_cast<int>(now_ms() - start_tick_);
        snap_.detail.clear();
        return snap_.state;
    }

    int elapsed = static_cast<int>(now_ms() - start_tick_);
    if (snap_.deadline_ms > 0 && elapsed > snap_.deadline_ms) {
        snap_.state = SupState::kFailed;
        snap_.detail = L"/health 超时未就绪";
        return snap_.state;
    }
    return snap_.state;
}

SupState Supervisor::wait_ready(int timeout_ms) {
    unsigned long long t0 = now_ms();
    while (true) {
        SupState s = poll();
        if (s != SupState::kWaiting) return s;
        if (static_cast<int>(now_ms() - t0) > timeout_ms) return snap_.state;
        Sleep(120);
    }
}

bool Supervisor::healthy() {
    if (snap_.state != SupState::kReady) return false;
    if (proc_) {
        DWORD code = 0;
        if (GetExitCodeProcess(proc_, &code) && code != STILL_ACTIVE) return false;
    }
    return http_health(1000);
}

bool Supervisor::restart(const std::wstring& exe_dir, int port, int deadline_ms) {
    unsigned long long now = now_ms();
    // 距上次重启超过 3 分钟说明后端已经稳定跑了一阵，重启额度重新计数
    if (last_restart_tick_ && now - last_restart_tick_ > 180000ull) restarts_ = 0;
    last_restart_tick_ = now;
    if (restarts_ >= 5) {   // 一轮里最多自愈 5 次，避免后端持续带崩时无限重启
        snap_.detail = L"manager 多次崩溃，已停止自动重启";
        return false;
    }
    ++restarts_;
    close_handles();
    snap_.state = SupState::kIdle;
    snap_.health_attempts = 0;
    snap_.ready_ms = -1;
    bool ok = start_backend(exe_dir, port, deadline_ms);
    snap_.detail = ok ? (L"后端已重启（第 " + std::to_wstring(restarts_) + L" 次）")
                      : L"后端重启失败";
    return ok;
}

void Supervisor::close_handles() {    if (proc_) {
        CloseHandle(proc_);
        proc_ = nullptr;
    }
    if (job_) {
        CloseHandle(job_);  // KILL_ON_JOB_CLOSE：这里一关，manager 就被回收
        job_ = nullptr;
    }
}

void Supervisor::shutdown() {
    close_handles();
    if (mutex_) {
        ReleaseMutex(mutex_);
        CloseHandle(mutex_);
        mutex_ = nullptr;
    }
}

}  // namespace app
}  // namespace sb3
