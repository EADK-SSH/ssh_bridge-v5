// supervisor.h — M1-S11：桌面壳对 manager 的托管。
// 职责：单实例互斥（二次启动唤起已有窗口）；Job 对象 KILL_ON_JOB_CLOSE 管住
//       ssh_bridge_manager.exe（UI 被强杀时后端一起收尸）；轮询 /health 判就绪。

#pragma once

#include <windows.h>

#include <string>

namespace sb3 {
namespace app {

extern const wchar_t kDesktopWindowClass[];

enum class SupState { kIdle, kAlreadyRunning, kStarting, kWaiting, kReady, kFailed };

struct SupSnapshot {
    bool mutex_held = false;
    bool job_created = false;
    bool job_assigned = false;
    SupState state = SupState::kIdle;
    int port = 0;
    unsigned pid = 0;
    int health_attempts = 0;
    int ready_ms = -1;
    int deadline_ms = 0;
    bool adopted = false;   // S38：接管了已在运行的后端（不是本进程拉的，退出时不杀）
    std::wstring manager_path;
    std::wstring detail;  // 最近一次失败原因（给状态栏/日志用）
};

class Supervisor {
public:
    Supervisor() = default;
    ~Supervisor();

    // true = 本进程是唯一实例；false = 已有实例（已尝试唤起），调用方应退出
    bool init_single_instance();

    // 拉起 manager：先建 Job（KILL_ON_JOB_CLOSE），再起进程并 Assign
    bool start_backend(const std::wstring& exe_dir, int port, int deadline_ms = 30000);

    // 非阻塞单次轮询；返回当前状态
    SupState poll();

    // 阻塞等就绪（自检用），超时返回 kFailed/kWaiting
    SupState wait_ready(int timeout_ms);

    void shutdown();

    // S19：后端自愈。manager 偶发崩溃（WER 里 ntdll c0000005）时，壳要能把它拉回来，
    // 否则整个界面变成一堆“拉取失败”。healthy() 只读探活，restart() 重拉（有次数上限）。
    bool healthy();
    bool restart(const std::wstring& exe_dir, int port, int deadline_ms = 30000);
    int restarts() const { return restarts_; }

    const SupSnapshot& snapshot() const { return snap_; }
    bool already_running() const { return snap_.state == SupState::kAlreadyRunning; }

private:
    void close_handles();
    bool http_health(int timeout_ms);

    SupSnapshot snap_{};
    HANDLE mutex_ = nullptr;
    HANDLE job_ = nullptr;
    HANDLE proc_ = nullptr;
    bool adopted_ = false;   // S38：接管态（本进程没起 manager，不负责收尸）
    unsigned long long start_tick_ = 0;
    int restarts_ = 0;
    unsigned long long last_restart_tick_ = 0;
};

}  // namespace app
}  // namespace sb3
