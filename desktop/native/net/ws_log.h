/*
 * ws_log.h — S56：桌面壳的 WebSocket 实时日志通道
 * S62：改成分槽（每窗格一条订阅），对齐 v3 网页版 boardUi[name] 的语义——
 *       v3 是「每个通道各自 new WebSocket + 各自 rawLog/displayLog/logSince/logEpoch」，
 *       pane 切走了也还在订阅；这里同样每槽各持句柄/代数/游标，互不打断。
 *
 *   GET /ws/log?link=<通道>   （SSH 链路用 link=，串口板卡用 board=）
 *     ← BINARY  帧：后端日志环的新增字节（原样，可能不是合法 UTF-8）
 *     → BINARY  帧：键盘字节，后端直接 write_raw 写进设备（省掉每键一次 HTTP 连接）
 *
 * 连上后 UI 不再轮询 /log；断开就自动重连，UI 侧回落到原来的 HTTP 轮询（同一条通道
 * 两种实现，谁先连上谁干活，回显延时不会因为 WS 抖动变成「没反应」）。
 */
#ifndef SB3_WS_LOG_H
#define SB3_WS_LOG_H

#include <windows.h>
#include <string>

/* 会话/日志数据：LPARAM = WsChunk*（接收方负责 delete） */
const UINT kMsgWsData = WM_APP + 0x0620;
/* 连接状态变化：wParam 低位 = slot，高位 = 1 已连上 / 0 已断开（见 ws_state_slot/up） */
const UINT kMsgWsState = WM_APP + 0x0621;

/* 槽位数：与终端分屏窗格数一致（0 = 主会话，1..3 = 分屏窗格） */
const int kWsSlots = 4;

inline int ws_state_slot(WPARAM wp) { return (int)(wp >> 1); }
inline int ws_state_up(WPARAM wp) { return (int)(wp & 1); }
inline WPARAM ws_state_make(int slot, int up) { return (WPARAM)((slot << 1) | (up ? 1 : 0)); }

struct WsChunk {
    int slot = 0;       // 来自哪条订阅（与窗格号一一对应）
    std::string chan;   // 该帧属于哪个通道（换通道后旧线程的尾帧要能丢掉）
    std::string data;   // 原始字节（含 ESC 序列）
    long gen = 0;       // 订阅代数：换订阅后旧线程的尾帧据此丢弃
};

namespace wslog {

/* 订阅某个槽的实时日志。host 形如 L"127.0.0.1"，type 传 L"SSH" / L"串口"。
 * 只停/重启该槽，其它槽不受影响。 */
void start(int slot, const std::wstring& host, int port, const std::wstring& chan,
           const std::wstring& type, HWND hwnd);

/* 停止订阅；slot < 0 表示全部停止。最多等 400ms，超时让工作线程自己收尾。 */
void stop(int slot);

/* 键盘字节：该槽连上就走 WS 直发（返回 true），否则 false 由调用方回落 HTTP /write。 */
bool send(int slot, const std::string& bytes);

/* 某槽是否已连上（收到过升级成功）。 */
bool open(int slot);

/* 某槽当前订阅的通道（utf8），用于核对帧的归属。 */
std::string chan(int slot);

/* 某槽当前订阅代数；WsChunk.gen 与它比对，换代后的旧帧直接丢弃。 */
long generation(int slot);

/* 某槽累计收帧/字节（换通道不清零，便于回归断言）。 */
long frames(int slot);
long bytes(int slot);

long frames();      // 全部槽合计
long bytes();       // 全部槽合计
long last_error();  // 最近一次升级/连接失败的 WinHTTP 错误码（0 = 无）

}   // namespace wslog

#endif  // SB3_WS_LOG_H
