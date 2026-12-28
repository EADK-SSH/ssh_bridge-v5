/*
 * ws_log.cpp — WinHTTP WebSocket 客户端（/ws/log 订阅 + 键盘直发）
 * 见 ws_log.h 的模块说明。约束：每槽（= 每个分屏窗格）各持一条订阅，
 * 槽之间完全独立（各自的句柄、代数、通道、计数）。
 */
#include "ws_log.h"

#include <winhttp.h>

#include <string>

namespace {

struct WsSlot {
    CRITICAL_SECTION cs;
    bool cs_ready = false;
    /* 每次 start(slot) 自增；工作线程拿着自己的代数，过了代数就自行退出，
     * 避免「A→B→A 连点」时旧线程还把旧通道的字节塞进新会话。 */
    volatile LONG gen = 0;
    volatile LONG open = 0;
    volatile LONG frames = 0;
    volatile LONG bytes = 0;
    volatile LONG last_err = 0;
    HINTERNET ws = nullptr;   // 受 cs 保护：send() 与工作线程共用
    HWND hwnd = nullptr;
    std::wstring host = L"127.0.0.1";
    int port = 18071;
    std::string query;   // 例如 "link=ssh-link-demo1"（已 url-encode）
    std::string chan8;   // 通道名（utf8），随帧带给 UI 做归属核对
};

WsSlot g_slot[kWsSlots];

/* 槽初始化只做一次（多线程 start 可能同时进来） */
CRITICAL_SECTION g_init_cs;
bool g_init_ready = false;

void cs_init() {
    if (g_init_ready) return;
    InitializeCriticalSection(&g_init_cs);
    EnterCriticalSection(&g_init_cs);
    if (!g_init_ready) {
        for (int i = 0; i < kWsSlots; ++i) {
            if (!g_slot[i].cs_ready) {
                InitializeCriticalSection(&g_slot[i].cs);
                g_slot[i].cs_ready = true;
            }
        }
        g_init_ready = true;
    }
    LeaveCriticalSection(&g_init_cs);
}

bool slot_ok(int slot) { return slot >= 0 && slot < kWsSlots; }

std::wstring utf8_to_wide(const std::string& s) {
    if (s.empty()) return std::wstring();
    int n = MultiByteToWideChar(CP_UTF8, 0, s.c_str(), (int)s.size(), nullptr, 0);
    std::wstring w((size_t)(n > 0 ? n : 0), L'\0');
    if (n > 0) MultiByteToWideChar(CP_UTF8, 0, s.c_str(), (int)s.size(), &w[0], n);
    return w;
}

std::string url_encode(const std::string& in) {
    std::string out;
    for (unsigned char c : in) {
        if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
            c == '-' || c == '_' || c == '.' || c == '~') {
            out.push_back((char)c);
        } else {
            char b[4];
            snprintf(b, sizeof(b), "%%%02X", c);
            out += b;
        }
    }
    return out;
}

void post_state(int slot, int up) {
    HWND h = g_slot[slot].hwnd;
    if (h) PostMessageW(h, kMsgWsState, ws_state_make(slot, up), 0);
}

/* 打开一次订阅；成功返回 ws 句柄（session_out / conn_out 交回调用方关闭） */
HINTERNET ws_open_once(WsSlot& S, const std::wstring& host, int port, const std::wstring& path,
                       HINTERNET* session_out, HINTERNET* conn_out) {
    *session_out = nullptr;
    *conn_out = nullptr;
    HINTERNET session = WinHttpOpen(L"ssh-bridge-desktop/4.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                    WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!session) {
        InterlockedExchange(&S.last_err, (LONG)GetLastError());
        return nullptr;
    }
    /* 收超时 250ms：让工作线程每隔一小会儿能看一眼「是不是已经被换掉了」，
     * 同时不影响长连接（超时只是本次 Receive 返回，连接还在）。 */
    WinHttpSetTimeouts(session, 3000, 3000, 3000, 250);
    HINTERNET conn = WinHttpConnect(session, host.c_str(), (INTERNET_PORT)port, 0);
    if (!conn) {
        InterlockedExchange(&S.last_err, (LONG)GetLastError());
        WinHttpCloseHandle(session);
        return nullptr;
    }
    HINTERNET req = WinHttpOpenRequest(conn, L"GET", path.c_str(), nullptr, WINHTTP_NO_REFERER,
                                       WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
    if (!req) {
        InterlockedExchange(&S.last_err, (LONG)GetLastError());
        WinHttpCloseHandle(conn);
        WinHttpCloseHandle(session);
        return nullptr;
    }
    if (!WinHttpSetOption(req, WINHTTP_OPTION_UPGRADE_TO_WEB_SOCKET, nullptr, 0) ||
        !WinHttpSendRequest(req, WINHTTP_NO_ADDITIONAL_HEADERS, 0, nullptr, 0, 0, 0) ||
        !WinHttpReceiveResponse(req, nullptr)) {
        InterlockedExchange(&S.last_err, (LONG)GetLastError());
        WinHttpCloseHandle(req);
        WinHttpCloseHandle(conn);
        WinHttpCloseHandle(session);
        return nullptr;
    }
    DWORD status = 0, len = sizeof(status);
    WinHttpQueryHeaders(req, WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                        WINHTTP_HEADER_NAME_BY_INDEX, &status, &len, WINHTTP_NO_HEADER_INDEX);
    if (status != 101) {
        /* 后端不认识 /ws/log（老版本）或通道名不对：记下来，由调用方回落轮询 */
        InterlockedExchange(&S.last_err, (LONG)(status ? (12000 + (LONG)status) : 12000));
        WinHttpCloseHandle(req);
        WinHttpCloseHandle(conn);
        WinHttpCloseHandle(session);
        return nullptr;
    }
    HINTERNET ws = WinHttpWebSocketCompleteUpgrade(req, 0);
    WinHttpCloseHandle(req);
    if (!ws) {
        InterlockedExchange(&S.last_err, (LONG)GetLastError());
        WinHttpCloseHandle(conn);
        WinHttpCloseHandle(session);
        return nullptr;
    }
    InterlockedExchange(&S.last_err, 0);
    *session_out = session;
    *conn_out = conn;
    return ws;
}

struct WsArg {
    int slot = 0;
    LONG gen = 0;
};

DWORD WINAPI ws_thread(LPVOID param) {
    WsArg* arg = (WsArg*)param;
    if (!arg) return 0;
    int slot = arg->slot;
    LONG my_gen = arg->gen;
    delete arg;
    if (!slot_ok(slot)) return 0;
    WsSlot& S = g_slot[slot];

    std::wstring host;
    int port = 18071;
    std::string query, chan8;
    {
        EnterCriticalSection(&S.cs);
        host = S.host;
        port = S.port;
        query = S.query;
        chan8 = S.chan8;
        LeaveCriticalSection(&S.cs);
    }
    std::wstring path = L"/ws/log?" + utf8_to_wide(query);

    char buf[16384];
    while (true) {
        if (InterlockedCompareExchange(&S.gen, my_gen, my_gen) != my_gen) return 0;

        HINTERNET session = nullptr, conn = nullptr;
        HINTERNET ws = ws_open_once(S, host, port, path, &session, &conn);
        if (!ws) {
            /* 连不上就退避重连（后端重启/热加载时 /ws/log 会短暂 5xx） */
            for (int i = 0; i < 8; ++i) {
                if (InterlockedCompareExchange(&S.gen, my_gen, my_gen) != my_gen) return 0;
                Sleep(60);
            }
            continue;
        }
        {
            EnterCriticalSection(&S.cs);
            bool stale = (InterlockedCompareExchange(&S.gen, my_gen, my_gen) != my_gen);
            if (!stale) {
                S.ws = ws;
                InterlockedExchange(&S.open, 1);
            }
            LeaveCriticalSection(&S.cs);
            if (stale) {
                WinHttpCloseHandle(ws);
                WinHttpCloseHandle(conn);
                WinHttpCloseHandle(session);
                return 0;
            }
        }
        post_state(slot, 1);

        while (true) {
            if (InterlockedCompareExchange(&S.gen, my_gen, my_gen) != my_gen) break;
            DWORD got = 0;
            WINHTTP_WEB_SOCKET_BUFFER_TYPE type = WINHTTP_WEB_SOCKET_BINARY_MESSAGE_BUFFER_TYPE;
            DWORD err = WinHttpWebSocketReceive(ws, buf, (DWORD)sizeof(buf), &got, &type);
            if (err == ERROR_SUCCESS) {
                if (type == WINHTTP_WEB_SOCKET_CLOSE_BUFFER_TYPE) break;
                if (got == 0) continue;
                WsChunk* ch = new WsChunk();
                ch->slot = slot;
                ch->chan = chan8;
                ch->gen = my_gen;
                ch->data.assign(buf, (size_t)got);
                InterlockedIncrement(&S.frames);
                InterlockedExchangeAdd(&S.bytes, (LONG)got);
                if (!PostMessageW(S.hwnd, kMsgWsData, 0, (LPARAM)ch)) delete ch;
                continue;
            }
            if (err == ERROR_WINHTTP_TIMEOUT) continue;     // 只是这一拍没数据
            if (err == ERROR_WINHTTP_OPERATION_CANCELLED) break;
            InterlockedExchange(&S.last_err, (LONG)err);
            break;                                          // 真断了
        }

        {
            EnterCriticalSection(&S.cs);
            if (S.ws == ws) {
                S.ws = nullptr;
                InterlockedExchange(&S.open, 0);
            }
            LeaveCriticalSection(&S.cs);
        }
        /* 只有「还是同一次订阅」才通知 UI 掉线；被 stop/换通道引起的收尾不通知，
         * 否则一次切通道会顺带触发一次「清屏重同步」 */
        bool still_me = (InterlockedCompareExchange(&S.gen, my_gen, my_gen) == my_gen);
        if (still_me) post_state(slot, 0);
        WinHttpCloseHandle(ws);
        WinHttpCloseHandle(conn);
        WinHttpCloseHandle(session);
        /* 被换走就别再重连了；没被换走（网络抖动）稍等一下再来 */
        for (int i = 0; i < 8; ++i) {
            if (InterlockedCompareExchange(&S.gen, my_gen, my_gen) != my_gen) return 0;
            Sleep(60);
        }
    }
    return 0;
}

void stop_one(int slot) {
    if (!slot_ok(slot)) return;
    WsSlot& S = g_slot[slot];
    InterlockedIncrement(&S.gen);   // 让在跑的工作线程看到代数变了、自行退出
    {
        EnterCriticalSection(&S.cs);
        S.ws = nullptr;   // 只摘引用，句柄由工作线程自己关闭（UI 线程不做网络动作）
        InterlockedExchange(&S.open, 0);
        LeaveCriticalSection(&S.cs);
    }
}

}   // namespace

namespace wslog {

void start(int slot, const std::wstring& host, int port, const std::wstring& chan,
           const std::wstring& type, HWND hwnd) {
    if (!slot_ok(slot)) return;
    cs_init();
    stop_one(slot);
    WsSlot& S = g_slot[slot];
    LONG gen = 0;
    {
        EnterCriticalSection(&S.cs);
        S.host = host;
        S.port = port;
        S.hwnd = hwnd;
        /* 通道名 → utf8（与 UI 侧 to_utf8 同口径），再 url-encode 成查询串 */
        std::string n8;
        {
            int n = WideCharToMultiByte(CP_UTF8, 0, chan.c_str(), (int)chan.size(), nullptr, 0,
                                        nullptr, nullptr);
            n8.resize((size_t)(n > 0 ? n : 0));
            if (n > 0)
                WideCharToMultiByte(CP_UTF8, 0, chan.c_str(), (int)chan.size(), &n8[0], n, nullptr,
                                    nullptr);
        }
        S.chan8 = n8;
        char q[256];
        snprintf(q, sizeof(q), "%s=%s", (type == L"SSH") ? "link" : "board",
                 url_encode(n8).c_str());
        S.query = q;
        InterlockedExchange(&S.open, 0);
        gen = InterlockedIncrement(&S.gen);
        LeaveCriticalSection(&S.cs);
    }
    WsArg* arg = new WsArg();
    arg->slot = slot;
    arg->gen = gen;
    HANDLE th = CreateThread(nullptr, 0, ws_thread, arg, 0, nullptr);
    if (th) CloseHandle(th);   // 句柄本身不用，线程自己收尾
    else delete arg;
}

void stop(int slot) {
    if (!g_init_ready) return;
    if (slot < 0) {
        for (int i = 0; i < kWsSlots; ++i) stop_one(i);
        return;
    }
    stop_one(slot);
}

bool send(int slot, const std::string& bytes) {
    if (bytes.empty() || !slot_ok(slot) || !g_init_ready) return false;
    WsSlot& S = g_slot[slot];
    bool ok = false;
    EnterCriticalSection(&S.cs);
    if (S.ws && S.open) {
        DWORD err = WinHttpWebSocketSend(S.ws, WINHTTP_WEB_SOCKET_BINARY_MESSAGE_BUFFER_TYPE,
                                         (void*)bytes.data(), (DWORD)bytes.size());
        ok = (err == ERROR_SUCCESS);
        if (!ok) InterlockedExchange(&S.last_err, (LONG)err);
    }
    LeaveCriticalSection(&S.cs);
    return ok;
}

bool open(int slot) {
    if (!slot_ok(slot)) return false;
    return g_slot[slot].open != 0;
}

std::string chan(int slot) {
    if (!slot_ok(slot) || !g_init_ready) return std::string();
    WsSlot& S = g_slot[slot];
    EnterCriticalSection(&S.cs);
    std::string c = S.chan8;
    LeaveCriticalSection(&S.cs);
    return c;
}

long generation(int slot) {
    if (!slot_ok(slot)) return 0;
    return (long)InterlockedCompareExchange(&g_slot[slot].gen, 0, 0);
}

long frames(int slot) {
    if (!slot_ok(slot)) return 0;
    return (long)g_slot[slot].frames;
}

long bytes(int slot) {
    if (!slot_ok(slot)) return 0;
    return (long)g_slot[slot].bytes;
}

long frames() {
    long n = 0;
    for (int i = 0; i < kWsSlots; ++i) n += (long)g_slot[i].frames;
    return n;
}

long bytes() {
    long n = 0;
    for (int i = 0; i < kWsSlots; ++i) n += (long)g_slot[i].bytes;
    return n;
}

long last_error() {
    long e = 0;
    for (int i = 0; i < kWsSlots; ++i)
        if (g_slot[i].last_err) e = (long)g_slot[i].last_err;
    return e;
}

}   // namespace wslog
