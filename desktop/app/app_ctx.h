/* app_ctx.h — 原生桌面端的公共上下文契约（只定接口，不含实现）
 *
 * 目的：把 main.cpp 从 744 行单文件里解放出来，先钉死模块边界，避免开工后互相改崩。
 * 约定：
 *   1) 只有 UI 线程（主线程）可以创建/销毁窗口与直接读写 AppCtx 的 UI 字段；
 *   2) 网络线程只做 I/O 与解析，结果一律 PostMessage 回 UI，不碰窗口、不碰控件；
 *   3) 任何模块都不允许直接调用别的模块的私有字段；跨模块只走本文件声明的函数；
 *   4) 一个 Backend = 一台主机（本机 loopback + 远端扫描结果），各自持有
 *      api/ws/logs/boards 缓存，切换主机只切「当前 Backend 指针」，旧缓存保留。
 */
#ifndef SB_DESKTOP_APP_CTX_H
#define SB_DESKTOP_APP_CTX_H

#include <windows.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

/* ---------- 常量 ---------- */
#define SB_MAX_BACKENDS        8
#define SB_MAX_BOARDS          64
#define SB_NAME_MAX            128
#define SB_URL_MAX             256
/* 每通道日志视图上限：4 MiB 或 5000 行，先到者为准 */
#define SB_SINK_BYTES_CAP      (4u * 1024u * 1024u)
#define SB_SINK_LINES_CAP      5000
/* 全局日志预算（R7）：所有通道合计不超过 32 MiB，超出按 LRU 降级到 500 行 */
#define SB_SINK_TOTAL_CAP      (32u * 1024u * 1024u)
/* 渲染合并：16 ms 一帧，单帧最多消费 256 KiB。
   依据（S02 实测，docs/S02-终端语义-报告.md）：ANSI 解析 62.8 MB/s（单线程），
   512 KiB/帧 ≈ 8.3 ms 解析 + 绘制会顶穿 16 ms；256 KiB/帧 ≈ 4.2 ms，留 12 ms 给绘制。
   单通道 4 MiB 是"日志视图上限"，不是"单帧上限"，两者别混。 */
#define SB_FRAME_MS            16
#define SB_FRAME_BYTES         262144u

/* ---------- UI 线程消息（PostMessage 专用，wParam/lParam 语义见各注释） ---------- */
enum {
    SB_WM_BACKEND_READY   = WM_APP + 101, /* lParam = Backend*，/health 首次成功 */
    SB_WM_BACKEND_DOWN    = WM_APP + 102, /* lParam = Backend*，连续失败达阈值 */
    SB_WM_HTTP_DONE       = WM_APP + 103, /* lParam = HttpResult*（堆分配，UI 负责 free） */
    SB_WM_WS_FRAME        = WM_APP + 104, /* lParam = WsFrame*（堆分配，UI 负责 free） */
    SB_WM_WS_STATE        = WM_APP + 105, /* wParam = WsState，lParam = Backend* */
    SB_WM_DISCOVERY_ITEM  = WM_APP + 106, /* lParam = DiscoveryItem*（UI 负责 free） */
    SB_WM_DISCOVERY_DONE  = WM_APP + 107, /* wParam = 结果数 */
    SB_WM_LOCK_CHANGED    = WM_APP + 108, /* wParam = 1 表示 agent 锁占用，0 释放 */
};

typedef enum {
    SB_WS_IDLE = 0,
    SB_WS_CONNECTING,
    SB_WS_OPEN,
    SB_WS_BACKOFF,
} SbWsState;

/* ---------- 偏好（ui_prefs.ini；远端主机只存 label/host/port，绝不存密码，R9） ---------- */
typedef struct {
    RECT     window_rect;
    int      maximized;
    int      left_collapsed;
    int      left_width;
    int      font_px;
    int      theme;              /* 0 跟随系统 / 1 浅 / 2 深 */
    int      lang;              /* 0 zh / 1 en */
    char     last_channel[SB_NAME_MAX];
    int      split_count;        /* 1 / 2 / 4 */
    char     active_host[SB_URL_MAX];
} SbPrefs;

typedef struct {
    char label[SB_NAME_MAX];
    char host[128];
    int  port;
} SbHostEntry;

typedef struct {
    int          host_count;
    SbHostEntry  hosts[SB_MAX_BACKENDS];
} SbHostList;

/* ---------- 板卡/通道缓存（来自 /boards + /status，UI 只读） ---------- */
typedef struct {
    char name[SB_NAME_MAX];
    char kind[16];               /* serial | ssh_link */
    char device[64];             /* COM7 / 目标 host */
    int  baud;                   /* 串口波特率；SSH 为 0 */
    int  inbound_port;           /* SSH Link 入站端口；串口为 0 */
    int  connected;
    int  terminal;               /* 1=shell 0=uboot */
    int  enabled;
    int  discoverable;
} SbBoardInfo;

typedef struct {
    int         count;
    SbBoardInfo items[SB_MAX_BOARDS];
    ULONGLONG   fetched_tick;    /* GetTickCount64，用于判断缓存新鲜度 */
} SbBoardsCache;

/* ---------- 前置声明：各模块对象都是不透明句柄 ---------- */
typedef struct SbBackend     SbBackend;      /* core/backend.c   */
typedef struct SbLogSink     SbLogSink;      /* core/log_sink.c  */
typedef struct SbApiClient   SbApiClient;    /* net/http_client.c */
typedef struct SbWsClient    SbWsClient;     /* net/ws_client.c  */
typedef struct SbDiscovery   SbDiscovery;    /* core/discovery.c */
typedef struct SbSupervisor  SbSupervisor;   /* app/supervisor.c */

/* 一个主机 = 一个 Backend；UI 层同一时刻只有一个 current。 */
struct SbBackend {
    char         base_url[SB_URL_MAX];   /* http://127.0.0.1:18081 */
    char         host[128];
    int          port;
    int          is_local;
    int          healthy;                 /* 最近一次 /health 结果 */
    SbApiClient *api;                     /* 4 worker，内部线程池 */
    SbWsClient  *ws;                      /* /ws/log 连接 */
    SbLogSink  **sinks;                   /* boards.count 个，按通道索引 */
    SbBoardsCache boards;
    ULONGLONG    last_health_tick;
};

/* 全局上下文：UI 线程独占；字段名一旦定下就不要再改（避免大面积返工） */
typedef struct SbAppCtx {
    HINSTANCE       inst;
    HWND            main_hwnd;
    HWND            tab_host;             /* TabCtrl 宿主 */
    HWND            term_view;            /* 终端窗口 */
    int             dpi;

    SbPrefs         prefs;
    SbHostList      hosts;
    SbBackend      *backends[SB_MAX_BACKENDS];
    int             backends_count;
    SbBackend      *current;             /* 通道页主机下拉选中的那台 */

    SbSupervisor   *supervisor;           /* 单实例 / Job / 拉起 manager / health */
    SbDiscovery    *discovery;            /* UDP 扫描（网络设备页） */

    int             agent_locked;         /* /agent/state 轮询结果（R4） */
    int             agent_lock_left_s;
} SbAppCtx;

/* ---------- 生命周期（实现放 app/app_ctx.c，UI 线程调用） ---------- */
SbAppCtx *sb_app_create(HINSTANCE inst, const char *config_path, int http_port_override);
void      sb_app_destroy(SbAppCtx *ctx);
int       sb_app_run(SbAppCtx *ctx);      /* 消息循环，返回进程退出码 */

/* ---------- Backend 管理 ---------- */
SbBackend *sb_backend_add(SbAppCtx *ctx, const char *host, int port, const char *label);
int        sb_backend_switch(SbAppCtx *ctx, SbBackend *b);   /* 只切指针，保留旧缓存 */
SbBackend *sb_backend_current(const SbAppCtx *ctx);
void       sb_backend_poll_health(SbBackend *b);             /* 网络线程：GET /health */

/* ---------- 日志 ---------- */
SbLogSink *sb_sink_get(SbBackend *b, const char *board);
void       sb_sink_free(SbLogSink *s);
size_t     sb_sink_read_since(SbLogSink *s, unsigned long long *epoch,
                              unsigned long long *seen, char *out, size_t out_cap);
void       sb_sink_clear_view(SbLogSink *s);                 /* 只清本地视图 */
int        sb_sink_dropped(const SbLogSink *s);

/* ---------- 统一的 HTTP 请求（异步；结果以 SB_WM_HTTP_DONE 回 UI） ---------- */
typedef struct {
    int    req_id;
    int    status;                /* 0 = 网络层失败 */
    char  *body;                  /* 堆分配，UI free */
    size_t body_len;
} SbHttpResult;

int sb_http_get(SbBackend *b, const char *path, int timeout_ms);
int sb_http_post(SbBackend *b, const char *path, const char *json, int timeout_ms);

/* ---------- 输入下发（输入面唯一出口；UI 线程调用，内部转交 WS 或 POST） ---------- */
int sb_send_bytes(SbBackend *b, const char *board, const void *buf, size_t len);
/* 返回 0 成功；1 = WS 未连已回退 POST；2 = agent 锁拒绝（UI 需提示） */

#ifdef __cplusplus
}
#endif
#endif /* SB_DESKTOP_APP_CTX_H */
