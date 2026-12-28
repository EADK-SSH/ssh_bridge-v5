// S74 模块：main_state.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）

// ---- S40：壳内诊断日志 ------------------------------------------------------
// 目的：套件跑到中段「壳失联」，/state 空读，无法判断死在哪个动作。这里只记录
// 命令/按键/自定义消息等低频事件（跳过 WM_TIMER/WM_PAINT），每行 flush，崩溃后
// 用日志尾部就能定位最后执行的动作。文件落在 exe 同目录 work\shell_trace.log。
FILE* g_trc = nullptr;
bool g_trc_init = false;
void s40_trace(const char* fmt, ...) {
    if (!g_trc_init) {
        g_trc_init = true;
        char path[MAX_PATH] = {0};
        if (GetModuleFileNameA(nullptr, path, MAX_PATH)) {
            char* sl = strrchr(path, '\\');
            if (sl) *sl = 0;
            strncat(path, "\\work", MAX_PATH - strlen(path) - 1);
            CreateDirectoryA(path, nullptr);
            strncat(path, "\\shell_trace.log", MAX_PATH - strlen(path) - 1);
            g_trc = fopen(path, "ab");
        }
        if (g_trc) {
            SYSTEMTIME st;
            GetLocalTime(&st);
            fprintf(g_trc, "=== start pid=%lu %04d-%02d-%02d %02d:%02d:%02d ===\n",
                    (unsigned long)GetCurrentProcessId(), (int)st.wYear, (int)st.wMonth,
                    (int)st.wDay, (int)st.wHour, (int)st.wMinute, (int)st.wSecond);
            fflush(g_trc);
        }
    }
    if (!g_trc) return;
    SYSTEMTIME st;
    GetLocalTime(&st);
    fprintf(g_trc, "%02d:%02d:%02d.%03d t=%lu ", (int)st.wHour, (int)st.wMinute,
            (int)st.wSecond, (int)st.wMilliseconds, (unsigned long)GetCurrentThreadId());
    va_list ap;
    va_start(ap, fmt);
    vfprintf(g_trc, fmt, ap);
    va_end(ap);
    fputc('\n', g_trc);
    fflush(g_trc);
}

const wchar_t kTermClass[] = L"SbTermView";
const UINT_PTR kTimerCaret = 4005;
const UINT_PTR kTimerState = 4006;   // /state 快照刷新（UI 线程）
const UINT_PTR kTimerLists = 4106;   // 通道状态 5s 轮询
const UINT_PTR kTimerLog = 4107;     // 终端日志增量拉取（空闲 500ms / 打字后 80ms 快拉）
// S52：回显延迟治理——原先固定 500ms 轮询，实测 UI 显示 p50 426ms、p95 609ms（被轮询量化）。
// 现在写完键位后开 1.2s 快拉窗口（80ms 一拍），窗口结束回落 500ms，空闲开销不变。
// S54：再把空闲拍子从 500ms 收到 250ms。轮询是「一拍一次 GET /log，没新内容就空转」，
// 250ms 空闲的 CPU 代价可忽略，但把回显量化的上限从 500ms 砍到 250ms；
// 快拉窗口同步延长到 900ms（写键后），保证整段敲字都落在 10ms 拍子里。
// S56：空闲拍子 250ms → 120ms。WebView 套壳是 WebSocket 推送（后端一有字节就上屏），
// 我们只能轮询：120ms 空闲拍 + 写键后的 10ms 快拉窗口，把「板卡自己吐字」的最坏延迟
// 压到 ~120ms，「敲键盘回显」压到 一个 write RTT + 一个 fetch RTT（~60-90ms）。
// 每拍只是一次 127.0.0.1 的 GET /log 空转，CPU 代价可以忽略。
const int kLogPollIdleMs = 120;
const int kLogPollFastMs = 10;
ULONGLONG g_log_fast_until = 0;
int g_log_poll_ms = kLogPollIdleMs;

// S52：按键合并发送——原先一个字符一次 POST，21 字符的命令要 21 个 HTTP 往返，
// 打字回显被本地开销拖到 200ms+。现在 12ms 内的连续按键合成一个 /write 包，
// Enter 立即冲刷（"echo xxx\r" 通常就只发一个包），交互语义不变。
const UINT_PTR kTimerFlush = 4108;
const int kFlushDelayMs = 8;
// S89：待发送队列必须按分屏槽分开。原来只有一份全局 g_pending_bytes：
//      12ms 后定时器冲刷时 PaneScope 早已退出，g.cur_chan 回到主窗格，
//      分屏里的普通字符会被发到主通道（或直接被丢弃），表现就是「某些窗格没反应」。
struct PendingSend {
    std::string bytes;
    int keys = 0;
    int vk = 0;
    std::wstring what;
    std::wstring chan;
    std::wstring type;
    int host = -1;
};
PendingSend g_pending_send[4];
void pending_clear(int slot);
void flush_pending(bool force);
const UINT kMsgLogDone = WM_APP + 0x0603;
const UINT kMsgWriteDone = WM_APP + 0x0604;
const UINT kMsgUploadProg = WM_APP + 0x0605;   // 上传进度（wParam = 0–100）
const UINT kMsgUploadDone = WM_APP + 0x0606;
const UINT kMsgDownloadDone = WM_APP + 0x0607;
const UINT kMsgMd5Done = WM_APP + 0x0608;
const UINT kMsgFileOpDone = WM_APP + 0x0609;   // mkdir / delete 共用（LPARAM=FileOpJob*）
const UINT kTermCmdCopy = WM_APP + 0x0710;
const UINT kTermCmdPaste = WM_APP + 0x0711;
const UINT kTermCmdClear = WM_APP + 0x0712;
const UINT kTermCmdFontUp = WM_APP + 0x0713;
const UINT kTermCmdFontDown = WM_APP + 0x0714;
const UINT kTermCmdFontReset = WM_APP + 0x0715;
const UINT kTermCmdSave = WM_APP + 0x0716;
const UINT kTermCmdBlock = WM_APP + 0x0717;   // S27：块选模式开关
const int kBridgePort = 18086;
// S21/S91：正文字号上下限 + 终端右键菜单命令（只在 term_proc 内部用）
const int kPtMin = 6;   // 原 8，再小两档（6/7）
const int kPtMax = 20;

struct UiState {
    int tab = 0;
    // S49：resize 后表头偶发空白（800 宽必现、1366 宽偶现），WM_SIZE 之后
    // 连续几拍主动同步重绘表头，避开首帧竞态
    int settle = 0;
    std::string search;
    int term_keys = 0;
    int last_vk = 0;
    std::wstring term_text;
    int clicks[6] = {0, 0, 0, 0, 0, 0};
    bool left_collapsed = false;
    int ch_sel = -1;
    int file_sel = -1;
    int dev_sel = -1;
    int menu_last = 0;
    int board_last = 0;
    int board_count = 0;
    int host_sel = 0;
    int host_probe = 0;   // 0 未探 / 1 探活中 / 2 可达 / 3 不可达
    int chan_rows = 0;    // 通道列表实际行数（来自 /boards 真值）
    int file_rows = 0;    // 文件页行数（/tftp/files）
    int dev_rows = 0;     // 网络设备页行数（/tftp/ips + /tcp_forward/status + UDP 发现）
    std::wstring dev_range = L"本机局域网";  // S76：网络页扫描范围（local / CIDR / 单 IP）
    int dev_scan_count = 0;                  // 最近一次 UDP 发现的主机数
    std::wstring dev_scan_note = L"未扫描局域网";
    std::string host_ver;   // /health 的 version 原文
    int host_ms = 0;
    // S16c：终端绑定当前通道，输出来自 /log 增量，按键直发 /write
    std::wstring cur_chan;     // 当前绑定通道名（列表第 0 列真值）
    std::wstring cur_type;     // 串口 / SSH
std::wstring last_chan;    // S54：最近一次绑定的通道（断开后仍可用于重连/右键动作兜底）
std::wstring last_type;
    std::wstring sel_name;     // 列表当前选中行名（用于和绑定做差，兜住丢通知）
    int cur_online = 0;
    std::wstring term_log;     // 设备输出滚动缓冲（\n 分行渲染）
    uint64_t log_epoch = 0;    // /log 的 X-Log-Epoch
    uint64_t log_seen = 0;     // /log 的 X-Log-Total（增量游标）
    int log_polls = 0;
    int log_bytes = 0;
    int write_ok = 0;
    int write_fail = 0;
    // S56：回显计时——按键发出时刻 & 最近一次「发出的字节真上屏」用了多久。
    // 这是给 /state 的自证数据（WebView 版走 WS 推送，我们要拿同一把尺子量）。
    ULONGLONG term_last_send_ms = 0;
    int echo_last_ms = -1;
    int echo_samples = 0;
    int echo_sum_ms = 0;
    int term_rows = 0;         // 视口可容纳行数（窗口尺寸真值）
int term_cols = 0;         // S30：视口列数（字符格）
int cur_row = 0;           // S30：光标屏内行（0-based，CSI 6n / 断言）
int cur_col = 0;           // 光标列（0-based）
int cur_line = 0;          // 光标在 term_build_lines 产出 lines[] 中的绝对行号（画 caret 用）
int cup_row = -1;          // S30：最近一次 CUP 解析出的行列（诊断/断言用）
int cup_col = -1;
    // S21：终端可读性（ANSI 彩色渲染 / 回滚浏览 / 字号 / 右键菜单）
    std::wstring term_ansi;    // 保留 SGR 的输出流（渲染用；term_log 仍是纯文本）
    std::string term_ansi_pend; // 跨 WS 帧/HTTP 分片的不完整 ESC/UTF-8 尾字节（勿丢）
    int term_pt = 11;          // 正文字号（pt），右键菜单可调
    int term_total_lines = 0;  // 最近一次渲染算出的总行数（状态字段）
    int scroll_off = 0;        // 距底部的回滚行数，0 = 贴底
    int scroll_col = 0;        // 横向偏移（列），自绘细滚动条
    int ansi_seqs = 0;         // 累计吃到的 SGR 序列数
    int ansi_colors = 0;       // 16 色里用到过哪些（位掩码）
    int ansi_true = 0;         // 真彩(38;2)出现次数
    int copy_ok = 0;
    int copy_fail = 0;
    int paste_ok = 0;
    int save_ok = 0;
    std::wstring save_path;    // 最近一次「保存缓冲」落盘路径
    // S32：通道日志下载（GET /log/download）+ 回看缓冲查找（F3 / Shift+F3）
    int log_dl_ok = 0;
    long long log_dl_n = 0;
    std::wstring log_dl_path;
    std::wstring find_q;              // 当前关键字（来自搜索框）
    int find_hits = 0;                // 命中行数
    int find_idx = -1;                // 当前第几个命中（0 起）
    int find_line = -1;               // 当前命中在行模型里的行号
    int find_jumps = 0;               // 累计跳转次数
    std::vector<int> find_lines;      // 命中行号表

    std::string tftp_path;     // 文件页当前目录（/tftp/files?path=），空 = 根
    // S17：文件页上传/下载（走 /tftp/upload 分片 + /share/<rel> 下载）
    int up_ok = 0;
    int up_fail = 0;
    int up_total = 0;          // 本轮排队文件数
    int up_index = 0;          // 当前第几个（1 起）
    int up_pct = 0;            // 当前文件进度 0–100
    bool up_busy = false;
    std::wstring up_name;
    std::wstring up_note;         // 上一批上传结束时的原文（后续用户操作会改 note，这里留证据）
    int dl_ok = 0;
    int dl_fail = 0;
    int dl_bytes = 0;
    bool dl_busy = false;
    std::wstring dl_path;      // 最近一次落盘绝对路径
    std::wstring last_file_err;
    std::wstring file_md5;        // 最近一次 MD5 结果（后台刷新不会再覆盖，证据留在 /state）
    std::wstring file_md5_name;
    long long file_md5_size = 0;
    // S18：新建文件夹（inline 输入）与删除（5 秒内二按确认）
    bool mkdir_open = false;
    int fname_mode = 0;             // 0=新建文件夹，1=重命名（同一 inline 输入框）
    std::string fname_old_rel;      // 重命名时为旧相对路径
    std::wstring dir_last;        // 最近建成的目录
    std::wstring del_pending;     // 待确认删除的相对路径
    unsigned long long del_tick = 0;
    int mkdir_count = 0;
    int del_count = 0;
    int rename_count = 0;
    std::wstring rename_last;
    std::wstring last_op_err;
    // S19：通道控制面（配置保存 / 删除二按确认 / 开关）
    int ch_save_ok = 0;
    int ch_save_fail = 0;
    std::wstring ch_last_err;
    std::wstring ch_del_pending;
    unsigned long long ch_del_tick = 0;
    int ch_enable_ok = 0;
    bool clip_ok = false;         // 复制 SSH 命令后回读剪贴板的真值（锁屏/无桌面时会失败）
    int clip_len = 0;
    // S20：串口开关面（/status 真值 + 引脚/行尾/日志开关）
    int ser_open = -1;            // -1 未读；否则 = running
    int ser_conn = 0;             // serial_connected
    int ser_dtr = 0;
    int ser_rts = 0;
    int ser_ts = 0;               // timestamp
    int ser_disk = 0;             // log_disk_active
    std::wstring ser_le = L"lf";  // line_ending
    std::wstring ser_disk_path;
    int ser_ok = 0;               // 成功下发的控制命令条数
    int ser_fail = 0;
    std::wstring ser_last_err;
    int ser_status_reads = 0;
    int dpi = 96;
    bool caret_on = true;
    std::wstring backend = L"后端：等待 /health";
    std::wstring note = L"就绪";
};

UiState g;

// S63：这个窗格是不是「光标主人」——只有焦点窗格的光标闪烁，其余窗格画静止空心框。
// 四个窗格各自闪一次，整片会话区看起来就在一直闪（用户反馈「会话框一直闪」）。
bool g_caret_owner = true;
// S63：光标闪烁开关，默认关。终端光标每 500ms 闪一次，分屏四格一起闪就成「一直闪」，
// 用户口径是「不能闪」；关掉后光标常亮，位置照样看得见。
bool g_caret_blink = false;
// S63：当前正处在哪个窗格的上下文里（0 = 主会话）。出字时只刷这一块。
int g_ctx_pane = 0;

HWND g_main = nullptr;
HWND g_btn[6] = {};
// S61：顶栏「服务」快捷入口 —— 文件服务 / TCP 转发 / 隧道 / 继电器。
//      v3 顶栏就是把这些独立功能直接平铺（Share / 配置 / 工具▾ / TFTP·NFS·Tunnel 徽章），
//      v4 之前只在「工具」菜单里，要用就得点两层。
HWND g_svc[5] = {};
HWND g_hint = nullptr;
HWND g_search = nullptr;
HWND g_tip = nullptr;   // S56：控件悬停提示（网页版每个操作都有 tooltip，桌面壳补齐）
HWND g_tab = nullptr;
HWND g_list[3] = {};
// S56：会话头右侧要让出的宽度（板卡按钮 + 编码/时间戳/磁盘日志/重连），由 layout() 算好，
// term_paint 直接照用，标题就不会被按钮硬切。
int g_head_reserve = 0;
HWND g_status = nullptr;
HWND g_term = nullptr;

// S84：所有弹出窗口共用同一套落位规则 —— 先按 owner 居中，再按当前显示器
// 工作区夹住；窗口比工作区还大时先缩到工作区。避免 700 宽主窗打开 900 宽
// 控制中心时左半截跑到屏幕外，或底部按钮被任务栏盖住。
void dialog_fit_to_work(HWND owner, int* pw, int* ph, int* px, int* py, int margin) {
    if (!pw || !ph || !px || !py) return;
    RECT work{};
    bool have_work = false;
    HMONITOR mon = MonitorFromWindow(owner ? owner : g_main, MONITOR_DEFAULTTONEAREST);
    MONITORINFO mi{};
    mi.cbSize = sizeof(mi);
    if (mon && GetMonitorInfoW(mon, &mi)) {
        work = mi.rcWork;
        have_work = true;
    }
    if (!have_work) {
        if (!SystemParametersInfoW(SPI_GETWORKAREA, 0, &work, 0)) return;
    }
    int ww = work.right - work.left;
    int wh = work.bottom - work.top;
    if (margin < 0) margin = 0;
    int maxw = ww - margin * 2;
    int maxh = wh - margin * 2;
    if (maxw < 1) maxw = ww;
    if (maxh < 1) maxh = wh;
    if (*pw > maxw) *pw = maxw;
    if (*ph > maxh) *ph = maxh;

    int x = *px, y = *py;
    RECT orc{};
    if (owner && GetWindowRect(owner, &orc)) {
        x = orc.left + ((orc.right - orc.left) - *pw) / 2;
        y = orc.top + ((orc.bottom - orc.top) - *ph) / 2;
    } else {
        x = work.left + (ww - *pw) / 2;
        y = work.top + (wh - *ph) / 2;
    }
    int lo_x = work.left + margin, hi_x = work.right - margin - *pw;
    int lo_y = work.top + margin, hi_y = work.bottom - margin - *ph;
    if (hi_x < lo_x) hi_x = lo_x;
    if (hi_y < lo_y) hi_y = lo_y;
    if (x < lo_x) x = lo_x;
    if (x > hi_x) x = hi_x;
    if (y < lo_y) y = lo_y;
    if (y > hi_y) y = hi_y;
    *px = x;
    *py = y;
}

// ===== S44：终端分屏（1 / 2 / 4 窗格）=====
// 结构：g_term 仍是「容器」——画会话头 + 宿主底色；分屏时正文由 g_pane[0..n-1] 子窗格各画一份。
// S62：改成「每窗格一个独立通道」——每个窗格自带通道名 / 日志缓冲 / 游标 / 在线态，
//       同一通道不允许同时出现在两个窗格里（分配时互斥；选到被占用的直接拒绝，不交换）。
//       数据落地用上下文交换：窗格 0 直接用全局 g.*（与单窗格完全同一套逻辑），
//       窗格 1..3 的数据放在 PaneView 里，绘制/拉日志/按键时 swap_in → 操作 → swap_out。
struct TermSbGeom {
    int thick = 8;
    RECT vtrack{}, vthumb{}, htrack{}, hthumb{};
    int show_v = 0, show_h = 0;
    int maxoff_v = 0, maxoff_h = 0;
    int track_v0 = 0, track_vh = 0, thumb_vh = 0;   // 竖条像素几何（拖拽用）
    int track_h0 = 0, track_hw = 0, thumb_hw = 0;
};
struct PaneView {
    int off = 0;                 // 本窗格回滚偏移（0 = 贴底）
    int col_off = 0;             // 本窗格横向偏移（列）
    TermSbGeom sb;               // 自绘滚动条命中区
    int grid_first = 0, grid_lh = 1, grid_cw = 1;
    int grid_cols = 0, grid_rows = 24, grid_x0 = 0, grid_y0 = 0;
    int view_cols = 0;           // 视口能放下的列数（串口折行按 80，窄于 80 时横滚）
    int total = 0;               // S62：本窗格渲染出的总行数（滚动上限要用自己的）
    // S62：本窗格自己的通道与显示缓冲
    std::wstring chan;           // 空 = 未分配通道
    std::wstring type;           // 串口 / SSH
    std::wstring log, ansi, text;
    uint64_t seen = 0, epoch = 0;
    bool online = false;
    std::string ansi_pend;       // 跨帧不完整转义/UTF-8 尾字节（按窗格独立保存）
    bool busy = false;           // 本窗格正在拉 /log
    ULONGLONG last_ms = 0;
    std::string ws_req;          // S62：本窗格已发起订阅的通道（utf8），空 = 没订阅
    int ws_up = 0;               // 本窗格 WS 是否已连上（标题条上显示「WS / 轮询」）
    int tx_ok = 0, tx_fail = 0;  // S89：本窗格累计成功/失败发送次数（压力测试断言用）
};

// 上下文交换用的备份（交换期间 g.* 是窗格的数据）
struct PaneBak {
    bool valid = false;
    int on_ctx = 0;              // S63：进入前的 g_ctx_pane，离开时还原
    std::wstring chan, type;
    std::wstring log, ansi, text;
    std::string ansi_pend;
    uint64_t seen = 0, epoch = 0;
    bool online = false;
};

HWND g_pane[4] = {nullptr, nullptr, nullptr, nullptr};
HWND g_pane_focus = nullptr;     // 当前聚焦窗格；nullptr 表示容器（会话头）自己
int g_panes = 1;                 // 1 / 2 / 4
bool g_split_lr = false;         // 2 窗：false=上下 true=左右；3 窗：false=左二右一 true=左一右二
bool g_pane_sel_sync = false;    // 程序同步左栏选中行时不触发“选中=绑定”
bool g_chan_click = false;       // 真实 NM_CLICK 期间为真；自动回填不置位
bool g_chan_list_real = false;   // 通道列表是否已用后端真数据填过（区分起窗演示行）

PaneView* pane_view(HWND h) {
    PaneView* v = (PaneView*)GetPropW(h, L"SBPaneView");
    if (!v) {
        v = new PaneView();
        SetPropW(h, L"SBPaneView", (HANDLE)v);
    }
    return v;
}

int pane_index(HWND h) {
    for (int i = 0; i < 4; ++i)
        if (g_pane[i] == h) return i;
    return -1;
}

// 窗格 i 的数据换进全局上下文（i==0 时全局本来就是它，直接返回）
void pane_ctx_enter(int i, PaneBak& bak) {
    bak.valid = false;
    if (i <= 0 || i >= 4 || !g_pane[i] || !g_panes || g_panes <= 1) return;
    PaneView* v = pane_view(g_pane[i]);
    bak.valid = true;
    bak.on_ctx = g_ctx_pane;
    g_ctx_pane = i;
    bak.chan = g.cur_chan;
    bak.type = g.cur_type;
    bak.log.swap(g.term_log);
    bak.ansi.swap(g.term_ansi);
    bak.ansi_pend.swap(g.term_ansi_pend);
    bak.text.swap(g.term_text);
    bak.seen = g.log_seen;
    bak.epoch = g.log_epoch;
    bak.online = g.cur_online != 0;

    g.term_log.swap(v->log);
    g.term_ansi.swap(v->ansi);
    g.term_ansi_pend.swap(v->ansi_pend);
    g.term_text.swap(v->text);
    g.cur_chan = v->chan;
    g.cur_type = v->type;
    g.log_seen = v->seen;
    g.log_epoch = v->epoch;
    g.cur_online = v->online ? 1 : 0;
}

void pane_ctx_leave(int i, PaneBak& bak) {
    if (!bak.valid || i <= 0 || i >= 4 || !g_pane[i]) return;
    PaneView* v = pane_view(g_pane[i]);
    v->log.swap(g.term_log);
    v->ansi.swap(g.term_ansi);
    v->ansi_pend.swap(g.term_ansi_pend);
    v->text.swap(g.term_text);
    v->chan = g.cur_chan;
    v->type = g.cur_type;
    v->seen = g.log_seen;
    v->epoch = g.log_epoch;
    v->online = g.cur_online != 0;

    g.term_log.swap(bak.log);
    g.term_ansi.swap(bak.ansi);
    g.term_ansi_pend.swap(bak.ansi_pend);
    g.term_text.swap(bak.text);
    g.cur_chan = bak.chan;
    g.cur_type = bak.type;
    g.log_seen = bak.seen;
    g.log_epoch = bak.epoch;
    g.cur_online = bak.online ? 1 : 0;
    g_ctx_pane = bak.on_ctx;
    bak.valid = false;
}

void term_invalidate() {
    if (g_term) InvalidateRect(g_term, nullptr, FALSE);
    for (int i = 0; i < 4; ++i)
        if (g_pane[i] && IsWindowVisible(g_pane[i])) InvalidateRect(g_pane[i], nullptr, FALSE);
}

// S63：只重画「当前上下文那一块」——分屏时某窗格出字只刷它自己。
// 以前每来一帧就 term_invalidate() 把 4 个窗格整块重绘，四个几乎同时刷一遍，
// 屏幕上就是「会话框一直在闪」。单窗格时等价于原来的整窗重绘。
void term_invalidate_ctx() {
    if (g_panes > 1) {
        HWND h = (g_ctx_pane > 0 && g_ctx_pane < 4) ? g_pane[g_ctx_pane] : g_pane[0];
        if (h && IsWindowVisible(h)) InvalidateRect(h, nullptr, FALSE);
        return;
    }
    if (g_term) InvalidateRect(g_term, nullptr, FALSE);
}

// 当前操作目标窗格（滚动/选区/按键都作用在它上面）
HWND term_active_pane() {
    if (g_panes > 1 && g_pane_focus && IsWindowVisible(g_pane_focus)) return g_pane_focus;
    return g_term;
}

HWND g_board[4] = {};   // 会话框顶部板卡按钮（IDC_TERM_ACT_FIRST + i）
// S60：会话头顶部「板卡动作」动态按钮 —— 数据来自 GET /actions 的 buttons（
// 「板卡按钮编辑器…」里配的那批），点击直接 POST /action 下发；固定 4 个只在
// 空间宽裕时并列显示，没配 buttons 的板卡仍退回固定 4 个（老手感不丢）
#define kActBarMax 8
HWND g_act[kActBarMax] = {};
std::wstring g_act_chan;            // g_act_items 属于哪个通道
std::wstring g_act_type;            // g_act_items 所属通道类型（点击下发时用同一份）
std::wstring g_act_label[kActBarMax];   // 已写入控件的文字（只在变化时 SetWindowText）
uint64_t g_act_seq = 0;             // 动作栏请求代际：分屏快速切焦点时丢弃旧通道的迟到回包
int g_act_take = 0;                 // 这次布局放下了几个
int g_act_more_slot = -1;           // S64：「更多 ▾」这次占的是第几个槽位（-1 = 没放）
HWND g_more = nullptr;              // S64：「更多 ▾」自绘下拉窗（nullptr = 没开）
void actbar_more_close() {
    if (g_more) DestroyWindow(g_more);
}
int g_act_loading = 0;              // 正在拉的请求数
int g_act_loads = 0;                // 成功读取次数（/state 观测用）
int g_act_errs = 0;
int g_act_runs = 0;                 // 点击执行次数
int g_act_ok = 0;
void actbar_load(HWND hwnd, const std::wstring& name, const std::wstring& type);
void actbar_clear(HWND hwnd);
void actbar_run(HWND hwnd, const std::wstring& chan, const std::wstring& id, int ssh);
void actbar_show_for_focus();       // S75：让顶部动作按钮跟随当前聚焦窗格的通道
HWND g_host = nullptr;  // 通道页主机来源下拉（IDC_CH_HOST_COMBO）
HWND g_dev_scan = nullptr;       // S76 网络页：UDP 扫描按钮
HWND g_dev_range = nullptr;      // 扫描范围（本机局域网 / CIDR / 单 IP）
HWND g_dev_count_lbl = nullptr;  // 最近一次扫描结果
// S20：会话头第二行 —— 串口开关面（子窗口挂在终端上，随终端裁剪）
HWND g_ser_le = nullptr;      // 行尾 LF / CR / CRLF
HWND g_enc = nullptr;         // S26：终端解码编码 UTF-8 / GBK / 自动
int g_term_enc = 0;           // 0=UTF-8 1=GBK 2=自动（先 UTF-8，坏字节回退 GBK）
int g_enc_fallback = 0;       // 自动模式回退到 GBK 的次数
HWND g_ser_dtr = nullptr;
HWND g_ser_rts = nullptr;
HWND g_ser_brk = nullptr;
HWND g_ser_ts = nullptr;
HWND g_ser_disk = nullptr;
HWND g_ser_power = nullptr;
HWND g_ser_recon = nullptr;
HWND g_fname = nullptr; // 文件页「新建文件夹」名字输入（IDC_FILE_NAME_EDIT）
// S89：文件页路径栏与空态/加载态。之前只有一张列表，切页或探活未完成时整块空白，
//      也没有可见的「当前目录 / 上级 / 刷新」入口。
HWND g_file_crumb = nullptr;    // 共享 / 当前目录
HWND g_file_up = nullptr;       // ↑ 返回上级
HWND g_file_refresh = nullptr;  // ⟳ 重拉当前目录
HWND g_file_state = nullptr;    // 列表为空/读取中时的居中提示
bool g_filling = false; // 批量填表期间置位，避免 LVN 通知重入状态刷新
std::string g_state_json;          // /state 快照（UI 线程写、HTTP 线程读）
CRITICAL_SECTION g_state_cs;       // 保护 g_state_json
void rebuild_state_json();         // 节流重建；桥接动作可用 rebuild_state_json_now
void rebuild_state_json_now();
void term_append_device_bytes(const std::string& raw);  // sanitize+ansi 一次喂入
uint64_t g_term_lines_gen = 1;  // term 缓冲变更代数（build_lines 缓存）
void update_status();              // 前置声明：终端绑定/发送后要刷状态栏
void start_list_fetch(HWND hwnd, int idx, int kind, int quiet = 0, int scan = 0, int wait_ms = 1500);
std::string url_encode(const std::string& s);
std::wstring to_wide(const std::string& s);
LRESULT CALLBACK file_list_sub(HWND, UINT, WPARAM, LPARAM, UINT_PTR, DWORD_PTR);
// S20：串口开关面（会话头第二行）；定义在后面，绘制/布局先用到
bool ser_strip_show(int term_w);
int term_head_h(int term_w);
std::string term_enter_bytes();
std::string term_enter_hex();
void ser_strip_sync(bool force = false);
void ser_status_fetch(HWND hwnd);
void ser_le_remember(const std::wstring& name, const std::wstring& le);
void ser_le_apply_for_chan(const std::wstring& name);
std::wstring chan_line_ending_of(const std::wstring& name);
void chan_line_ending_put(const std::wstring& name, const std::wstring& le);
int chan_status_code(HWND lv, int idx);   // S90：term_bind 里要判「已禁用」
// S102-BUG-05：区分「日志流在线」与「设备可收发」——列表快照里的通道在线态才是设备真值
bool chan_online_of(const std::wstring& nm);
bool chan_status_known(const std::wstring& nm);
bool chan_device_online(const std::wstring& nm);
void ser_start_as(HWND hwnd, int mode, const std::wstring& chan, const std::wstring& typ,
                  int flag_a, int flag_b, const std::wstring& le);
int term_client_w();

// S39：按键序列面板 / 串口热插拔 / 自动跟随（定义在后面，/state 快照先要用到）
extern HWND g_seq_dlg;
extern int g_seq_sends;
extern int g_seq_ok;
extern int g_seq_err;
extern std::wstring g_seq_note;
extern bool g_watch_enabled;
extern bool g_follow_enabled;
extern bool g_auto_discover_serial;
extern bool g_close_to_tray;
extern bool g_status_show;   // S53
extern int g_watch_polls;
extern int g_watch_new;
extern int g_watch_gone;
extern int g_follow_switches;
extern std::vector<std::wstring> g_watch_ports;
extern std::wstring g_watch_note;
extern std::wstring g_follow_last;
std::wstring seq_keys_text();
std::wstring seq_num_text(HWND h, const wchar_t* def);

// S21：终端可读性（ANSI 彩色 / 回滚 / 字号 / 右键菜单）；定义在后面，绘制与消息先用到
void term_append_output(const std::wstring& plain, const std::wstring& ansi);
int term_sel_has(int line, int col);
void term_sel_hit(int x, int y, int* line, int* col);
void term_sel_clear();
void term_sel_refresh_metrics();
std::wstring term_sel_text();
void term_copy_selection(HWND hwnd);
// S32：回看缓冲查找 + 通道日志下载（定义在后面，消息处理先用）
void term_find_rebuild();
int term_find_jump(int dir);
void start_log_download(HWND hwnd);
// S26：设备输出按当前编码解码（UTF-8 / GBK 936 / 自动）
std::wstring decode_term_bytes(const std::string& s);
void term_scroll_by(int delta);
void term_scroll_col_by(int delta);
void term_scrollbars_sync(HWND hwnd);   // 兼容旧调用：改画客户区细条
int term_sb_thick();
TermSbGeom& term_sb_geom(HWND hwnd);
void term_paint_scrollbars(HWND hwnd, HDC dc, int w, int h, int y0);
bool term_sb_on_down(HWND hwnd, int x, int y);
bool term_sb_on_move(HWND hwnd, int x, int y);
void term_sb_on_up();
void term_sync_size_to_peer(int cols, int rows);
void term_sync_size_to_peer_ex(int cols, int rows, int quiet);
void term_maybe_auto_sync_all();
void term_auto_sync_reset();
void term_auto_sync_force();
void term_serial_stty_on_bind(int cols, int rows);
void host_layout_save();
bool host_layout_restore();  // 按当前主机恢复分屏通道；true=有恢复
void term_font_step(int d);
void term_copy_all(HWND hwnd);
void term_paste(HWND hwnd);
void term_save_buffer(HWND hwnd);
void term_popup_menu(HWND hwnd);
void show_term_menu(HWND owner, POINT pt);   // S91：一级常用 + 二级分组
std::wstring term_focus_chan();   // 当前焦点窗格绑定的通道（单窗格回落 g.cur_chan）
std::wstring term_focus_type();   // 焦点窗格通道类型
bool term_focus_online();         // 焦点窗格是否在线（动作/状态勿用裸 g.cur_online）
void term_focus_reload_log(HWND hwnd);  // 焦点屏清缓冲 + 全量 /log
void term_clear_focus_display();  // 清屏：只清当前焦点窗格本地显示
bool pane_assign_channels(int n);  // 空窗格补通道；true=有绑定变化
int pane_channel_owner(const std::wstring& name, int except_idx);   // 通道已被哪个屏占用（-1=空闲）
void pane_focus_to(HWND h);   // 点/切到某个分屏窗格
bool pane_bind_focus_chan(const std::wstring& name, const std::wstring& type, int online);
bool pane_user_clicking();
bool pane_should_focus_owner();
void pane_sync_list_selection();   // 焦点屏换了，左栏选中行跟着走
void term_sync_selection(bool from_timer = false);
bool chan_select_by_name(const std::wstring& name);
void chan_pref_apply(const std::wstring& name);   // S91：仅编码按通道；字号全局
/* UI 统一：串口 / SSH；API 侧仍用 serial/ssh */
inline std::wstring chan_type_ui(const std::wstring& t) {
    if (t == L"ssh" || t == L"SSH") return L"SSH";
    return L"串口";
}
inline bool chan_is_ssh(const std::wstring& t) { return t == L"SSH" || t == L"ssh"; }
inline bool chan_is_serial(const std::wstring& t) { return !chan_is_ssh(t); }
/* 串口无 PTY：对端重启后几乎总是 80 列。本地按此折行，不跟窗格像素走，也不自动 stty。 */
int g_serial_wrap_cols = 80;
int g_term_view_cols = 0;
inline int term_wrap_cols(int view_cols) {
    if (!g.cur_chan.empty() && chan_is_serial(g.cur_type))
        return g_serial_wrap_cols >= 16 ? g_serial_wrap_cols : 80;
    return view_cols > 0 ? view_cols : 80;
}
void chan_dialog_open(HWND owner, bool is_new, const std::wstring& name, const std::wstring& type,
                      const std::wstring& preset_device = L"");
extern HWND g_chan_dlg;   // 定义在 main_widgets；热插拔弹窗判重用
void svc_dialog_open(HWND owner, int section, bool embed = false);   // S22 服务面面板
void show_dev_menu(HWND hwnd, POINT pt);
void show_search_menu(HWND hwnd, POINT pt);
void show_host_menu(HWND hwnd, POINT pt);
void toggle_fullscreen(HWND hwnd);

// -------------------- 主机来源探活（/health，工作线程） --------------------
const UINT_PTR kTimerProbe = 4105;
const UINT kMsgProbeDone = WM_APP + 0x0601;
const UINT kMsgPaneSelRestore = WM_APP + 0x0611;   // S72：右键菜单结束后把左栏选中行还给焦点屏
const UINT kMsgPaneFocusOwner = WM_APP + 0x0612;   // S90：用户点左栏通道后，异步把焦点交给拥有它的屏
const UINT kMsgEnsureTermFocus = WM_APP + 0x0613;  // S90：wp=0 仅框架焦点兜底；wp=1 强制从按钮/工具栏交回会话
const UINT kMsgStateSync = WM_APP + 0x0619;  // S95：虚拟菜单投递 WM_COMMAND 后再刷 /state，避免快照滞后一拍
void term_return_focus();   // 点完板卡/动作按钮后把键盘交回当前终端窗格
void actbar_clear_defpush(); // 剥掉会话头按钮的 BS_DEFPUSHBUTTON，避免 Enter 误触

struct HostTarget {
    std::wstring label;
    wchar_t addr[64];
    int port;
};

// 定义在文件后半段；hosts_load 需要先看到声明。
std::string to_utf8(const std::wstring& w);
std::wstring from_utf8(const std::string& s);

// S89：主机来源不再写死三行。默认保底本机；其余从
// %USERPROFILE%\.ssh-bridge\hosts.json 追加，支持“桌面 → 远程工具主机 → 串口 → 板子”。
HostTarget kHosts[16] = {
    {L"本机 loopback · 127.0.0.1:18081", L"127.0.0.1", 18081},
};
int kHostCount = 1;

std::wstring hosts_file_path() {
    wchar_t up[MAX_PATH] = {0};
    if (!GetEnvironmentVariableW(L"USERPROFILE", up, MAX_PATH)) return std::wstring();
    std::wstring dir = std::wstring(up) + L"\\.ssh-bridge";
    CreateDirectoryW(dir.c_str(), nullptr);
    return dir + L"\\hosts.json";
}

int hosts_find(const wchar_t* addr, int port) {
    if (!addr || !addr[0]) return -1;
    for (int i = 0; i < kHostCount; ++i)
        if (kHosts[i].port == port && wcscmp(kHosts[i].addr, addr) == 0) return i;
    return -1;
}

// 返回新下标；已存在则返回原下标；满了返回 -1
int hosts_add(const wchar_t* label, const wchar_t* addr, int port) {
    if (!addr || !addr[0]) return -1;
    int p = port > 0 ? port : 18081;
    int hit = hosts_find(addr, p);
    if (hit >= 0) return hit;
    if (kHostCount >= (int)(sizeof(kHosts) / sizeof(kHosts[0]))) return -1;
    HostTarget& h = kHosts[kHostCount];
    h.label = label && label[0] ? label : (std::wstring(addr) + L":" + std::to_wstring(p));
    wcsncpy(h.addr, addr, 63);
    h.addr[63] = 0;
    h.port = p;
    return kHostCount++;
}

void hosts_save() {
    std::wstring path = hosts_file_path();
    if (path.empty()) return;
    cJSON* root = cJSON_CreateObject();
    cJSON* arr = cJSON_AddArrayToObject(root, "hosts");
    for (int i = 0; i < kHostCount; ++i) {
        cJSON* it = cJSON_CreateObject();
        cJSON_AddStringToObject(it, "name", to_utf8(kHosts[i].label).c_str());
        char a8[64] = {0};
        WideCharToMultiByte(CP_UTF8, 0, kHosts[i].addr, -1, a8, sizeof(a8), NULL, NULL);
        cJSON_AddStringToObject(it, "addr", a8);
        cJSON_AddNumberToObject(it, "port", kHosts[i].port);
        cJSON_AddItemToArray(arr, it);
    }
    char* js = cJSON_Print(root);
    if (js) {
        FILE* fp = _wfopen(path.c_str(), L"wb");
        if (fp) {
            fwrite(js, 1, strlen(js), fp);
            fclose(fp);
        }
        cJSON_free(js);
    }
    cJSON_Delete(root);
}

void hosts_combo_reload(int select) {
    if (!g_host) return;
    SendMessageW(g_host, CB_RESETCONTENT, 0, 0);
    for (int i = 0; i < kHostCount; ++i)
        SendMessageW(g_host, CB_ADDSTRING, 0, (LPARAM)kHosts[i].label.c_str());
    if (select < 0 || select >= kHostCount) select = 0;
    SendMessageW(g_host, CB_SETCURSEL, select, 0);
    g.host_sel = select;
}

// 移除下标；0=本机 loopback 不可删。成功返回新选中下标，失败 -1。
int hosts_remove_at(int idx) {
    if (idx <= 0 || idx >= kHostCount) return -1;
    for (int i = idx; i + 1 < kHostCount; ++i) kHosts[i] = kHosts[i + 1];
    --kHostCount;
    int sel = g.host_sel;
    if (sel == idx) sel = 0;
    else if (sel > idx) --sel;
    if (sel < 0 || sel >= kHostCount) sel = 0;
    hosts_save();
    hosts_combo_reload(sel);
    return sel;
}

// 按 IP 移除（同 IP 多端口全删，跳过本机）；未找到 -1，否则返回新选中下标。
int hosts_remove_addr(const wchar_t* addr) {
    if (!addr || !addr[0]) return -1;
    std::wstring keep_addr = (g.host_sel >= 0 && g.host_sel < kHostCount) ? kHosts[g.host_sel].addr
                                                                           : L"127.0.0.1";
    int keep_port = (g.host_sel >= 0 && g.host_sel < kHostCount) ? kHosts[g.host_sel].port : 0;
    int w = 1, removed = 0;
    for (int i = 1; i < kHostCount; ++i) {
        if (wcscmp(kHosts[i].addr, addr) == 0) {
            ++removed;
            continue;
        }
        if (w != i) kHosts[w] = kHosts[i];
        ++w;
    }
    if (!removed) return -1;
    kHostCount = w;
    int sel = 0;
    for (int i = 0; i < kHostCount; ++i)
        if (kHosts[i].port == keep_port && keep_addr == kHosts[i].addr) {
            sel = i;
            break;
        }
    hosts_save();
    hosts_combo_reload(sel);
    return sel;
}

void hosts_load() {
    std::wstring path = hosts_file_path();
    if (path.empty()) return;
    FILE* fp = _wfopen(path.c_str(), L"rb");
    if (!fp) return;
    fseek(fp, 0, SEEK_END);
    long n = ftell(fp);
    fseek(fp, 0, SEEK_SET);
    if (n <= 0 || n > 65536) { fclose(fp); return; }
    std::string js((size_t)n, '\0');
    if (fread(js.data(), 1, (size_t)n, fp) != (size_t)n) { fclose(fp); return; }
    fclose(fp);
    cJSON* root = cJSON_Parse(js.c_str());
    if (!root) return;
    cJSON* arr = cJSON_GetObjectItemCaseSensitive(root, "hosts");
    cJSON* it = nullptr;
    cJSON_ArrayForEach(it, arr) {
        cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
        cJSON* ad = cJSON_GetObjectItemCaseSensitive(it, "addr");
        cJSON* po = cJSON_GetObjectItemCaseSensitive(it, "port");
        if (!cJSON_IsString(ad) || !ad->valuestring || !ad->valuestring[0]) continue;
        // 本机 loopback 已在 kHosts[0]，勿重复追加
        std::wstring addr = from_utf8(ad->valuestring);
        int port = cJSON_IsNumber(po) ? po->valueint : 18081;
        if (addr == L"127.0.0.1" || addr == L"::1") continue;
        std::wstring label = (cJSON_IsString(nm) && nm->valuestring && nm->valuestring[0])
                                 ? from_utf8(nm->valuestring)
                                 : (addr + L":" + std::to_wstring(port));
        hosts_add(label.c_str(), addr.c_str(), port);
    }
    cJSON_Delete(root);
}

// ui_prefs.ini（%USERPROFILE%\.ssh-bridge\ui_prefs.ini）；与 app_main 同路径
std::wstring prefs_path() {
    wchar_t up[MAX_PATH] = {0};
    if (!GetEnvironmentVariableW(L"USERPROFILE", up, MAX_PATH)) return std::wstring();
    std::wstring dir = std::wstring(up) + L"\\.ssh-bridge";
    CreateDirectoryW(dir.c_str(), nullptr);
    return dir + L"\\ui_prefs.ini";
}

struct ProbeJob {
    HWND hwnd = nullptr;
    int idx = 0;
    int ok = 0;
    int ms = 0;
    int pid = 0;              // 本机 manager 进程号（/health 未带 pid 时保持 0）
    int err = 0;
    char ver[48] = {0};       // /health 的 version 字段：证明真读到了响应体
    char host[64] = {0};
    int port = 0;
};

bool probe_busy = false;

int g_probe_err = 0;   // 最近一次探活失败点（WinHTTP 错误码，便于 /logs 定位）
DWORD g_probe_last_done = 0;   // S99: last probe done tick

// 同步 GET（只允许在工作线程调用；UI 线程调用会卡住画面）
bool http_get_path(const HostTarget& t, const wchar_t* path, std::string* out, int* ms) {
    g_probe_err = 0;
    DWORD t0 = GetTickCount();
    HINTERNET ses = WinHttpOpen(L"ssh-bridge-v5-probe/1.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!ses) { g_probe_err = 1; return false; }
    WinHttpSetTimeouts(ses, 900, 900, 1200, 1200);
    HINTERNET con = WinHttpConnect(ses, t.addr, (INTERNET_PORT)t.port, 0);
    bool ok = false;
    if (!con) g_probe_err = 2;
    if (con) {
        HINTERNET req = WinHttpOpenRequest(con, L"GET", path, nullptr, WINHTTP_NO_REFERER,
                                           WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
        if (!req) g_probe_err = 3;
        if (req) {
            if (WinHttpSendRequest(req, WINHTTP_NO_ADDITIONAL_HEADERS, 0, WINHTTP_NO_REQUEST_DATA,
                                   0, 0, 0) &&
                WinHttpReceiveResponse(req, nullptr)) {
                DWORD code = 0;
                DWORD clen = sizeof(code);
                // 注意：数值型状态码查询必须给缓冲区 + 长度，传 nullptr 会失败返回 0（实测踩过）
                if (!WinHttpQueryHeaders(req,
                                         WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                                         WINHTTP_HEADER_NAME_BY_INDEX, &code, &clen, nullptr))
                    g_probe_err = 5;
                if (code == 200) {
                    std::string body;
                    char buf[256];
                    DWORD n = 0;
                    do {
                        n = 0;
                        if (!WinHttpReadData(req, buf, sizeof(buf) - 1, &n) || n == 0) break;
                        buf[n] = '\0';
                        body += buf;
                    } while (body.size() < 65536);
                    ok = true;
                    if (out) *out = body;
                }
            } else if (g_probe_err == 0) {
                g_probe_err = 4;   // 连接/收包失败（不可达最常见）
            }
            WinHttpCloseHandle(req);
        }
        WinHttpCloseHandle(con);
    }
    WinHttpCloseHandle(ses);
    if (ms) *ms = (int)(GetTickCount() - t0);   // 允许传 nullptr（S22 只关心 body）
    return ok;
}

// /health：可达性 + 版本号（响应体里取，证明真读到了内容）
bool http_health(const HostTarget& t, int* pid, char* ver, int ver_cap, int* ms) {
    std::string body;
    if (!http_get_path(t, L"/health", &body, ms)) return false;
    if (pid) {
        const char* p = strstr(body.c_str(), "\"pid\"");
        if (p) {
            p = strchr(p, ':');
            if (p) *pid = (int)strtol(p + 1, nullptr, 10);
        }
    }
    if (ver && ver_cap > 1) {
        const char* v = strstr(body.c_str(), "\"version\"");
        if (v) {
            v = strchr(v, ':');
            if (v) {
                v++;
                while (*v == ' ') v++;
                if (*v == '"') v++;
                int k = 0;
                while (*v && *v != '"' && k < ver_cap - 1) ver[k++] = *v++;
                ver[k] = '\0';
            }
        }
    }
    return true;
}

DWORD WINAPI probe_thread(LPVOID param) {
    ProbeJob* j = static_cast<ProbeJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount) {
        const HostTarget& t = kHosts[j->idx];
        strncpy(j->host, t.label.empty() ? "" : "host", sizeof(j->host) - 1);
        j->port = t.port;
        j->ok = http_health(t, &j->pid, j->ver, (int)sizeof(j->ver), &j->ms) ? 1 : 0;
        j->err = g_probe_err;
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgProbeDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_host_probe(HWND hwnd, int idx) {
    if (probe_busy || idx < 0 || idx >= kHostCount) return;
    ProbeJob* j = new ProbeJob();
    j->hwnd = hwnd;
    j->idx = idx;
    probe_busy = true;
    g.host_probe = 1;
    g.note = std::wstring(L"主机来源：") + kHosts[idx].label + L"（探活中…）";
    HANDLE th = CreateThread(nullptr, 0, probe_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        probe_busy = false;
        g.host_probe = 3;
        delete j;
    }
}

HFONT g_font = nullptr;
HFONT g_font_list = nullptr;   // S56：左栏列表专用小一号字（8pt）

const wchar_t* kBtnText[6] = {L"新建", L"刷新", L"重连", L"断开", L"清屏", L"收起"};
const int kBtnId[6] = {IDC_TB_NEW, IDC_TB_REFRESH, IDC_TB_RECONNECT,
                       IDC_TB_DISCONNECT, IDC_TB_CLEAR, IDC_TB_COLLAPSE_LEFT};
const char* kBtnBridge[6] = {"btn.new", "btn.refresh", "btn.reconnect",
                             "btn.disconnect", "btn.clear", "btn.collapse_left"};

// S61：服务入口按钮。注意不能用 CMD_SVC_* 当控件 id —— 桥接补发的子控件通知会被
//      「child notify」那条早退吞掉（id 1000+ 且 lParam 是同一个控件），点了没反应。
const wchar_t* kSvcText[5] = {L"共享", L"TCP 转发", L"隧道", L"继电器", L"配置"};
const int kSvcId[5] = {IDC_TB_SVC_FILE, IDC_TB_SVC_TCPFWD, IDC_TB_SVC_TUNNEL,
                       IDC_TB_SVC_RELAY, IDC_TB_SVC_CONFIG};
const char* kSvcBridge[5] = {"btn.svc.file", "btn.svc.tcpfwd", "btn.svc.tunnel",
                             "btn.svc.relay", "btn.svc.config"};

HFONT make_mono_font(int dpi, int pt, bool bold) {
    LOGFONTW lf{};
    lf.lfHeight = -MulDiv(pt, dpi, 72);
    lf.lfWeight = bold ? FW_BOLD : FW_NORMAL;
    lf.lfCharSet = DEFAULT_CHARSET;
    lf.lfQuality = CLEARTYPE_QUALITY;
    lf.lfPitchAndFamily = FIXED_PITCH | FF_MODERN;
    wcsncpy(lf.lfFaceName, L"Consolas", LF_FACESIZE - 1);
    return CreateFontIndirectW(&lf);
}

HFONT make_font(int dpi, int pt, bool bold) {
    LOGFONTW lf{};
    lf.lfHeight = -MulDiv(pt, dpi, 72);
    lf.lfWeight = bold ? FW_BOLD : FW_NORMAL;
    lf.lfCharSet = DEFAULT_CHARSET;
    lf.lfQuality = CLEARTYPE_QUALITY;
    wcsncpy(lf.lfFaceName, L"Microsoft YaHei UI", LF_FACESIZE - 1);
    return CreateFontIndirectW(&lf);
}

std::string to_utf8(const std::wstring& w) {
    if (w.empty()) return std::string();
    int n = WideCharToMultiByte(CP_UTF8, 0, w.c_str(), (int)w.size(), nullptr, 0, nullptr, nullptr);
    std::string s((size_t)n, '\0');
    WideCharToMultiByte(CP_UTF8, 0, w.c_str(), (int)w.size(), s.data(), n, nullptr, nullptr);
    return s;
}

std::string json_escape(const std::string& s) {
    std::string out;
    out.reserve(s.size() + 16);
    static const char *hex = "0123456789abcdef";
    for (unsigned char c : s) {
        if (c == '"' || c == '\\') {
            out += '\\';
            out += (char) c;
        } else if (c == '\n') {
            out += "\\n";
        } else if (c == '\r') {
            out += "\\r";
        } else if (c == '\t') {
            out += "\\t";
        } else if (c == '\b') {
            out += "\\b";
        } else if (c == '\f') {
            out += "\\f";
        } else if (c < 0x20) {
            out += "\\u00";
            out += hex[(c >> 4) & 0xF];
            out += hex[c & 0xF];
        } else {
            out += (char) c;
        }
    }
    return out;
}

// -------------------- 三页列表真值（工作线程拉后端） --------------------
const UINT kMsgListDone = WM_APP + 0x0602;

struct ChanRow {
    std::wstring name, type, status;   // 三页共用：a / b / c 三列
    std::wstring endpoint;            // 通道列表第二行：COM4@9600 / user@host:port
    int connected = -1;                // S55：-1 未探测 / 0 断线 / 1 真连上
};

struct ChanLockSnap {
    std::wstring host;
    std::wstring session_id;
    int64_t expires_in_ms = 0;
};

struct ListJob {
    HWND hwnd = nullptr;
    int idx = 0;     // 主机来源索引
    int kind = 0;    // 0 通道 /boards，1 文件 /tftp/files，2 网络设备 /tftp/ips + /tcp_forward/status + UDP
    int quiet = 0;   // 定时器后台刷新：只更新数据，不覆盖用户刚看到的提示（S17 实测被覆盖）
    int scan = 0;    // S76：网络页是否同时做 UDP 局域网发现
    std::wstring range = L"本机局域网";
    std::string path;   // S90：文件页发起时的目录快照，避免异步回包把旧目录结果填进新目录
    int wait_ms = 1500;
    int scan_count = 0;
    int scan_ms = 0;
    int scan_ok = 0;
    int ok = 0;
    int count = 0;
    std::vector<ChanRow> rows;
    std::map<std::wstring, ChanLockSnap> locks;  // kind=0：GET /status 的 agent_lock
    char err[96] = {0};
};

bool list_busy[3] = {false, false, false};

std::wstring from_utf8(const std::string& s) {
    if (s.empty()) return std::wstring();
    int n = MultiByteToWideChar(CP_UTF8, 0, s.c_str(), (int)s.size(), nullptr, 0);
    std::wstring w((size_t)n, L'\0');
    MultiByteToWideChar(CP_UTF8, 0, s.c_str(), (int)s.size(), w.data(), n);
    return w;
}

std::wstring to_wide(const std::string& s) { return from_utf8(s); }

std::wstring human_size(long long n) {
    wchar_t b[32];
    if (n < 1024) std::swprintf(b, 32, L"%lld B", n);
    else if (n < 1024 * 1024) std::swprintf(b, 32, L"%.1f KB", (double)n / 1024.0);
    else std::swprintf(b, 32, L"%.1f MB", (double)n / (1024.0 * 1024.0));
    return b;
}

bool fetch_json(const HostTarget& t, const wchar_t* path, cJSON** root) {
    std::string body;
    int ms = 0;
    if (!http_get_path(t, path, &body, &ms)) return false;
    *root = cJSON_Parse(body.c_str());
    return *root != nullptr;
}

DWORD WINAPI list_thread(LPVOID param) {
    ListJob* j = static_cast<ListJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount) {
        const HostTarget& t = kHosts[j->idx];
        cJSON* root = nullptr;
        if (j->kind == 0) {
            if (fetch_json(t, L"/boards", &root)) {
                for (const char* key : {"boards", "links"}) {
                    cJSON* arr = cJSON_GetObjectItemCaseSensitive(root, key);
                    if (!cJSON_IsArray(arr)) continue;
                    for (cJSON* it = arr->child; it; it = it->next) {
                        cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
                        cJSON* ty = cJSON_GetObjectItemCaseSensitive(it, "type");
                        cJSON* run = cJSON_GetObjectItemCaseSensitive(it, "running");
                        if (!cJSON_IsString(nm)) continue;
                        ChanRow r;
                        r.name = from_utf8(nm->valuestring);
                        std::string tp = cJSON_IsString(ty) ? ty->valuestring : "";
                        r.type = (tp == "ssh") ? L"SSH" : L"串口";
                        // 通道列表第二行直接用端点，不再显示“串口/SSH”两个泛化标签
                        if (tp == "ssh") {
                            cJSON* th = cJSON_GetObjectItemCaseSensitive(it, "target_host");
                            cJSON* tpj = cJSON_GetObjectItemCaseSensitive(it, "target_port");
                            cJSON* tuj = cJSON_GetObjectItemCaseSensitive(it, "target_username");
                            std::wstring host = cJSON_IsString(th) ? from_utf8(th->valuestring) : L"—";
                            std::wstring user = cJSON_IsString(tuj) ? from_utf8(tuj->valuestring) : L"root";
                            int port = cJSON_IsNumber(tpj) ? tpj->valueint : 22;
                            if (port <= 0) port = 22;
                            r.endpoint = user + L"@" + host + L":" + std::to_wstring(port);
                        } else {
                            cJSON* dev = cJSON_GetObjectItemCaseSensitive(it, "serial_device");
                            cJSON* baud = cJSON_GetObjectItemCaseSensitive(it, "baudrate");
                            std::wstring dv = cJSON_IsString(dev) ? from_utf8(dev->valuestring) : L"—";
                            if (cJSON_IsNumber(baud))
                                r.endpoint = dv + L"@" + std::to_wstring(baud->valueint);
                            else
                                r.endpoint = dv;
                        }
                        bool running = cJSON_IsTrue(run);
                        r.status = running ? L"在线" : L"离线";
                        // S55：状态栏/列表的“在线”必须是**真连上了**，不能只看桥进程在跑。
                        // 共享网关下的 SSH 链路 running=true 也可能是断线重连中，原来会显示“在线”
                        // 但用户敲字没回显 —— 这就是“通道连不上”的来源。这里逐条查 /status 拿真值：
                        //   enable=false            -> 已禁用
                        //   running && connected    -> 在线
                        //   否则                     -> 离线（后端 supervisor 每 1.5s 自动重连，无需人工）
                        cJSON* en = cJSON_GetObjectItemCaseSensitive(it, "enable");
                        bool enabled = en ? (cJSON_IsTrue(en) || (cJSON_IsNumber(en) && en->valuedouble != 0))
                                          : true;
                        if (cJSON_IsFalse(en)) enabled = false;
                        if (running && enabled) {
                            std::string nm8 = nm->valuestring;
                            char path8[256];
                            snprintf(path8, sizeof(path8), "/status?%s=%s",
                                        (tp == "ssh") ? "link" : "board", nm8.c_str());
                            cJSON* stj = nullptr;
                            if (fetch_json(t, to_wide(std::string(path8)).c_str(), &stj)) {
                                cJSON* sc = cJSON_GetObjectItemCaseSensitive(stj, "serial_connected");
                                if (!cJSON_IsBool(sc))
                                    sc = cJSON_GetObjectItemCaseSensitive(stj, "shell_connected");
                                r.connected = cJSON_IsTrue(sc) ? 1 : 0;
                                if (r.connected) r.status = L"在线";
                                else r.status = L"离线";
                                cJSON_Delete(stj);
                            }
                        }
                        if (!enabled) r.status = L"已禁用";
                        j->rows.push_back(r);
                    }
                }
                j->ok = 1;
                cJSON_Delete(root);
                // 一次 GET /status 拉全量 agent_lock（held/agent_host/session_id/expires_in_ms）
                cJSON* st_all = nullptr;
                if (fetch_json(t, L"/status", &st_all)) {
                    cJSON* brs = cJSON_GetObjectItemCaseSensitive(st_all, "bridges");
                    if (cJSON_IsArray(brs)) {
                        for (cJSON* it = brs->child; it; it = it->next) {
                            cJSON* bn = cJSON_GetObjectItemCaseSensitive(it, "board_name");
                            cJSON* al = cJSON_GetObjectItemCaseSensitive(it, "agent_lock");
                            if (!cJSON_IsString(bn) || !cJSON_IsObject(al)) continue;
                            cJSON* held = cJSON_GetObjectItemCaseSensitive(al, "held");
                            if (!cJSON_IsTrue(held)) continue;
                            ChanLockSnap snap;
                            cJSON* ah = cJSON_GetObjectItemCaseSensitive(al, "agent_host");
                            cJSON* sid = cJSON_GetObjectItemCaseSensitive(al, "session_id");
                            cJSON* left = cJSON_GetObjectItemCaseSensitive(al, "expires_in_ms");
                            if (cJSON_IsString(ah)) snap.host = from_utf8(ah->valuestring);
                            if (cJSON_IsString(sid)) snap.session_id = from_utf8(sid->valuestring);
                            if (cJSON_IsNumber(left)) snap.expires_in_ms = (int64_t)left->valuedouble;
                            j->locks[from_utf8(bn->valuestring)] = snap;
                        }
                    }
                    cJSON_Delete(st_all);
                }
            } else {
                strcpy(j->err, "GET /boards failed");
            }
        } else if (j->kind == 1) {
            // 文件页：带当前目录（空 = 根）；后端 /tftp/files?path= 支持子目录
            // S90：使用发起任务时的路径快照，不能在 worker 线程读会被 UI 改写的 g.tftp_path
            std::wstring wpath = L"/tftp/files";
            if (!j->path.empty()) wpath += L"?path=" + to_wide(url_encode(j->path));
            if (fetch_json(t, wpath.c_str(), &root)) {
                cJSON* arr = cJSON_GetObjectItemCaseSensitive(root, "files");
                if (cJSON_IsArray(arr)) {
                    for (cJSON* it = arr->child; it; it = it->next) {
                        cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
                        cJSON* dir = cJSON_GetObjectItemCaseSensitive(it, "is_dir");
                        cJSON* sz = cJSON_GetObjectItemCaseSensitive(it, "size");
                        if (!cJSON_IsString(nm)) continue;
                        ChanRow r;
                        r.name = from_utf8(nm->valuestring);
                        // L-34：第二列是「大小」；目录固定写「目录」，文件写体积（空目录不得落成「0 B/文件」）
                        if (cJSON_IsTrue(dir))
                            r.type = L"目录";
                        else
                            r.type = human_size(cJSON_IsNumber(sz) ? (long long)sz->valuedouble : 0);
                        r.status = L"—";
                        j->rows.push_back(r);
                    }
                    j->ok = 1;
                } else {
                    strcpy(j->err, "files[] missing");
                }
                cJSON_Delete(root);
            } else {
                strcpy(j->err, "GET /tftp/files failed");
            }
        } else {
            // 网络设备页：TFTP 网卡列表 + TCP 转发监听，两个真实来源合并
            if (fetch_json(t, L"/tcp_forward/status", &root)) {
                cJSON* lip = cJSON_GetObjectItemCaseSensitive(root, "listen_ip");
                cJSON* pb = cJSON_GetObjectItemCaseSensitive(root, "port_base");
                cJSON* run = cJSON_GetObjectItemCaseSensitive(root, "running");
                ChanRow r;
                r.name = from_utf8(cJSON_IsString(lip) ? lip->valuestring : "0.0.0.0");
                r.type = std::to_wstring(cJSON_IsNumber(pb) ? pb->valueint : 0);
                r.status = cJSON_IsTrue(run) ? L"TCP 转发" : L"转发停用";
                j->rows.push_back(r);
                cJSON_Delete(root);
                root = nullptr;
            }
            if (fetch_json(t, L"/tftp/ips", &root)) {
                cJSON* arr = cJSON_GetObjectItemCaseSensitive(root, "ips");
                if (cJSON_IsArray(arr)) {
                    for (cJSON* it = arr->child; it; it = it->next) {
                        cJSON* ip = cJSON_GetObjectItemCaseSensitive(it, "ip");
                        cJSON* lo = cJSON_GetObjectItemCaseSensitive(it, "is_loopback");
                        if (!cJSON_IsString(ip)) continue;
                        ChanRow r;
                        r.name = from_utf8(ip->valuestring);
                        r.type = L"—";
                        r.status = cJSON_IsTrue(lo) ? L"本机" : L"TFTP 网卡";
                        j->rows.push_back(r);
                    }
                    j->ok = 1;
                }
                cJSON_Delete(root);
            }
            if (!j->ok) strcpy(j->err, "GET /tcp_forward/status failed");
            // S76：网络页不只列后端自己的 TFTP 网卡/TCP 转发，还要把局域网里真正的
            // SSH Bridge（EADK1 / SSHBM1 UDP 应答）扫出来；只在用户点扫描 / 切到网络页时做。
            if (j->scan) {
                std::string range8 = (j->range == L"本机局域网") ? "local" : to_utf8(j->range);
                sb3::net::LanScanResult sr;
                bool scan_ok = sb3::net::lan_scan(range8, j->wait_ms, &sr);
                j->scan_ok = scan_ok ? 1 : 0;
                j->scan_count = (int)sr.hosts.size();
                j->scan_ms = sr.elapsed_ms;
                if (!scan_ok && !sr.error.empty()) {
                    if (!j->ok) snprintf(j->err, sizeof(j->err), "UDP 扫描失败：%s", sr.error.c_str());
                } else {
                    for (const auto& h : sr.hosts) {
                        std::wstring ipw = from_utf8(h.ip);
                        std::wstring label = L"SSH Bridge";
                        if (!h.alias.empty()) label += L" · " + from_utf8(h.alias);
                        else if (!h.version.empty()) label += L" " + from_utf8(h.version);
                        // TFTP 网卡列表里可能已有同一个本机 IP；就地把它升级成发现结果，
                        // 不再追加重复行（否则网络页会出现两条 10.x）。
                        bool merged = false;
                        for (auto& row : j->rows) {
                            if (row.name != ipw) continue;
                            row.type = std::to_wstring(h.http_port);
                            row.status = label;
                            merged = true;
                            break;
                        }
                        if (merged) continue;
                        ChanRow r;
                        r.name = ipw;
                        r.type = std::to_wstring(h.http_port);
                        r.status = label;
                        j->rows.push_back(r);
                    }
                    if (!j->ok) j->ok = 1;
                }
            }
        }
        j->count = (int)j->rows.size();
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgListDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_list_fetch(HWND hwnd, int idx, int kind, int quiet, int scan, int wait_ms) {
    if (idx < 0 || idx >= kHostCount || kind < 0 || kind > 2) return;
    if (list_busy[kind]) return;
    ListJob* j = new ListJob();
    j->hwnd = hwnd;
    j->idx = idx;
    j->kind = kind;
    j->quiet = quiet;
    j->scan = scan;
    j->range = g.dev_range;
    j->path = (kind == 1) ? g.tftp_path : std::string();   // S90：文件页锁定发起时目录
    j->wait_ms = wait_ms;
    list_busy[kind] = true;
    HANDLE th = CreateThread(nullptr, 0, list_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        list_busy[kind] = false;
        delete j;
    }
}

// ======================= 终端数据面（S16c） =======================
// 后端契约（未改 src/）：GET /log?board=X&since=N&epoch=E → 增量文本，响应头
// X-Log-Epoch / X-Log-Total 是游标；POST /write {"board":"X","hex":"0d"} → 202 queued。

// 带响应头的 GET（工作线程用）：仅取 X-Log-Epoch / X-Log-Total
bool http_get_headers(const HostTarget& t, const wchar_t* path, std::string* out, uint64_t* epoch,
                      uint64_t* total) {
    DWORD t0 = GetTickCount();
    (void)t0;
    HINTERNET ses = WinHttpOpen(L"ssh-bridge-v5-log/1.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!ses) return false;
    WinHttpSetTimeouts(ses, 900, 900, 1500, 1500);
    HINTERNET con = WinHttpConnect(ses, t.addr, (INTERNET_PORT)t.port, 0);
    bool ok = false;
    if (con) {
        HINTERNET req = WinHttpOpenRequest(con, L"GET", path, nullptr, WINHTTP_NO_REFERER,
                                           WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
        if (req) {
            if (WinHttpSendRequest(req, WINHTTP_NO_ADDITIONAL_HEADERS, 0, WINHTTP_NO_REQUEST_DATA,
                                   0, 0, 0) &&
                WinHttpReceiveResponse(req, nullptr)) {
                DWORD code = 0, clen = sizeof(code);
                WinHttpQueryHeaders(req, WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                                    WINHTTP_HEADER_NAME_BY_INDEX, &code, &clen, nullptr);
                if (code == 200) {
                    auto hdr_num = [&](const wchar_t* name, uint64_t* dst) {
                        wchar_t v[64] = {0};
                        DWORD n = sizeof(v);
                        if (WinHttpQueryHeaders(req, WINHTTP_QUERY_CUSTOM, (LPWSTR)name, v, &n,
                                                WINHTTP_HEADER_NAME_BY_INDEX))
                            *dst = _wcstoui64(v, nullptr, 10);
                    };
                    if (epoch) hdr_num(L"X-Log-Epoch", epoch);
                    if (total) hdr_num(L"X-Log-Total", total);
                    std::string body;
                    char buf[512];
                    DWORD n = 0;
                    do {
                        n = 0;
                        if (!WinHttpReadData(req, buf, sizeof(buf) - 1, &n) || n == 0) break;
                        buf[n] = '\0';
                        body += buf;
                    } while (body.size() < (size_t)200000);
                    ok = true;
                    if (out) *out = body;
                }
            }
            WinHttpCloseHandle(req);
        } else {
            WinHttpCloseHandle(con);
        }
        if (con) WinHttpCloseHandle(con);
    }
    WinHttpCloseHandle(ses);
    return ok;
}

// POST JSON（工作线程用）：返回 HTTP 状态码（202 表示已入队）；resp 非空时带回响应体（≤512B）
int http_post_json(const HostTarget& t, const wchar_t* path, const std::string& body,
                   std::string* resp = nullptr, int timeout_ms = 1500) {
    HINTERNET ses = WinHttpOpen(L"ssh-bridge-v5-write/1.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!ses) return 0;
    if (timeout_ms < 500) timeout_ms = 500;
    WinHttpSetTimeouts(ses, timeout_ms, timeout_ms, timeout_ms, timeout_ms);
    HINTERNET con = WinHttpConnect(ses, t.addr, (INTERNET_PORT)t.port, 0);
    int code = 0;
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
                    char buf[512];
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

std::string url_encode(const std::string& s) {
    std::string out;
    for (unsigned char c : s) {
        if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
            c == '-' || c == '_' || c == '.' || c == '~') {
            out.push_back((char)c);
        } else {
            char b[8];
            std::snprintf(b, sizeof(b), "%%%02X", c);
            out += b;
        }
    }
    return out;
}

std::string bytes_to_hex(const std::string& in) {
    static const char* kHex = "0123456789abcdef";
    std::string out;
    for (unsigned char c : in) {
        out.push_back(kHex[c >> 4]);
        out.push_back(kHex[c & 15]);
    }
    return out;
}

// 设备输出清洗：去掉 ESC/OSC 控制序列与不可打印控制字节（否则会画成方块）
std::string sanitize_term_text(const std::string& in) {
    std::string out;
    out.reserve(in.size());
    for (size_t i = 0; i < in.size(); ++i) {
        unsigned char c = (unsigned char)in[i];
        if (c == 0x1b) {
            if (i + 1 < in.size() && in[i + 1] == '[') {
                i += 2;
                while (i < in.size() && !((unsigned char)in[i] >= 0x40 && (unsigned char)in[i] <= 0x7e))
                    i++;
                continue;   // 跳过 CSI 到终止字节
            }
            if (i + 1 < in.size() && in[i + 1] == ']') {
                i += 2;
                while (i < in.size() && in[i] != '\a') {
                    if (in[i] == 0x1b && i + 1 < in.size() && in[i + 1] == '\\') { i++; break; }
                    i++;
                }
                continue;   // 跳过 OSC
            }
            i++;            // ESC + 单字节
            continue;
        }
        if (c == '\n' || c == '\r' || c == '\t') {
            out.push_back((char)c);
        } else if (c >= 0x20 && c != 0x7f) {
            out.push_back((char)c);
        }
    }
    return out;
}

struct LogJob {
    HWND hwnd = nullptr;
    int idx = 0;
    int pane = 0;             // S62：发起拉取的窗格（0 = 主上下文，1..3 = 分屏窗格）
    char board[80] = {0};
    uint64_t since = 0;
    uint64_t epoch = 0;
    int fresh = 0;            // 首次拉取：要全量尾部，不用 since
    std::string text;
    uint64_t hdr_epoch = 0;
    uint64_t hdr_total = 0;
    int ok = 0;
};
// S62：分屏时每个窗格各拉各的，不能共用一把「单飞」锁
bool log_busy[4] = {false, false, false, false};

DWORD WINAPI log_thread(LPVOID param) {
    LogJob* j = static_cast<LogJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount && j->board[0]) {
        char q[400];
        std::string b = url_encode(j->board);
        if (j->fresh) {
            std::snprintf(q, sizeof(q), "/log?board=%s&chars=20000", b.c_str());
        } else {
            std::snprintf(q, sizeof(q), "/log?board=%s&since=%llu&epoch=%llu", b.c_str(),
                          (unsigned long long)j->since, (unsigned long long)j->epoch);
        }
        j->ok = http_get_headers(kHosts[j->idx], to_wide(q).c_str(), &j->text, &j->hdr_epoch,
                                 &j->hdr_total)
                    ? 1
                    : 0;
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgLogDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_log_fetch(HWND hwnd, int idx, const std::wstring& board_in, int fresh, int pane = 0) {
    std::wstring board = board_in;
    uint64_t since = g.log_seen, epoch = g.log_epoch;
    if (pane < 0 || pane > 3) return;
    if (pane > 0) {
        // S62：分屏窗格的游标与通道取自该窗格自己的状态
        if (!g_pane[pane]) return;
        PaneView* v = pane_view(g_pane[pane]);
        board = v->chan;
        since = v->seen;
        epoch = v->epoch;
    }
    if (log_busy[pane] || idx < 0 || idx >= kHostCount || board.empty()) return;
    LogJob* j = new LogJob();
    j->hwnd = hwnd;
    j->idx = idx;
    j->pane = pane;
    j->fresh = fresh;
    j->since = since;
    j->epoch = epoch;
    std::string nm = to_utf8(board);
    std::snprintf(j->board, sizeof(j->board), "%s", nm.c_str());
    log_busy[pane] = true;
    HANDLE th = CreateThread(nullptr, 0, log_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        log_busy[pane] = false;
        delete j;
    }
}

struct WriteJob {
    HWND hwnd = nullptr;
    int idx = 0;
    int pane = 0;   // S89：0=主窗格；1..3=分屏槽，回显/失败必须落回原来的屏
    char board[80] = {0};
    std::string hex;
    int code = 0;
    int ok = 0;
    int keys = 0;
    int vk = 0;
};

DWORD WINAPI write_thread(LPVOID param) {
    WriteJob* j = static_cast<WriteJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount && j->board[0] && !j->hex.empty()) {
        char body[512];
        std::snprintf(body, sizeof(body), "{\"board\":\"%s\",\"hex\":\"%s\"}", j->board,
                      j->hex.c_str());
        j->code = http_post_json(kHosts[j->idx], L"/write", body);
        j->ok = (j->code == 202 || j->code == 200) ? 1 : 0;
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgWriteDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

// 按键 → 字节（终端口径：没有独立命令框，按键直发设备）
// S52：把 12ms 窗口里攒下的按键一次发出去（g.cur_chan / 在线态已在 term_send 里检查过）
// 回显计时：把「按键发出 → 字节真上屏」记下来，给 /state 出 echo_ms（与 WebView
// 版同一把尺子：网页版是 WS 推送，我们连上 WS 后也是推送）
void note_display_echo() {
    if (g.term_last_send_ms) {
        ULONGLONG d = GetTickCount64() - g.term_last_send_ms;
        if (d < 3000) {
            g.echo_last_ms = (int)d;
            g.echo_sum_ms += (int)d;
            g.echo_samples++;
        }
        g.term_last_send_ms = 0;
    }
}

// S62：当前上下文（可能正处在某个分屏窗格里）对应的 WS 槽号。
// 每个窗格各有一条 /ws/log 订阅（对齐 v3 每通道一条 WebSocket 的做法）。
// S89：以 g_ctx_pane 为准，不能只看 g_pane_focus——焦点可能在窗格之间切换，
//      但正在执行的按键/查询应答仍属于进入 PaneScope 的那个槽。
int pending_slot_for_ctx() {
    if (g_panes <= 1) return 0;
    if (g_ctx_pane > 0 && g_ctx_pane < 4 && g_pane[g_ctx_pane]) return g_ctx_pane;
    int fi = pane_index(g_pane_focus);
    if (fi > 0 && fi < 4 && g_pane[fi]) return fi;
    return 0;
}

void pending_clear(int slot) {
    if (slot < 0 || slot >= 4) return;
    PendingSend empty;
    g_pending_send[slot] = empty;
}

void flush_slot(int slot) {
    if (slot < 0 || slot >= 4) return;
    PendingSend& q = g_pending_send[slot];
    if (q.bytes.empty()) return;

    // 队列里的通道在发出去之前可能已经被用户切走；宁可不发，也不能把
    // 旧通道的字符灌进新通道。主窗格仍以 g.cur_chan 为真值。
    if (slot == 0) {
        if (q.chan.empty() || q.chan != g.cur_chan) { pending_clear(slot); return; }
    } else {
        if (g_panes <= 1 || !g_pane[slot]) { pending_clear(slot); return; }
        PaneView* v = pane_view(g_pane[slot]);
        if (v->chan.empty() || v->chan != q.chan) { pending_clear(slot); return; }
    }

    std::string bytes = q.bytes;
    std::wstring what = q.what;
    std::wstring chan = q.chan;
    int host = q.host;
    int keys = q.keys;
    pending_clear(slot);

    g.term_last_send_ms = GetTickCount64();   // 回显计时的起点（两条发送路都从这里算）
    std::string chan8 = to_utf8(chan);
    // S56：WebSocket 已连上就直发（后端在 WS 线程里 write_raw），不再为每个键位起
    // 线程跑一次 HTTP POST——那条路单程就要 50ms 以上，回显怎么都快不过网页版
    if (wslog::open(slot) && wslog::chan(slot) == chan8 && wslog::send(slot, bytes)) {
        g.write_ok++;
        if (g_pane[slot]) pane_view(g_pane[slot])->tx_ok++;
        std::wstring prefix = slot > 0 ? (L"屏 " + std::to_wstring(slot + 1) + L" ") : L"";
        if (!what.empty()) g.note = prefix + L"已发送（WS 直通）：" + what;
        update_status();
        return;
    }
    WriteJob* j = new WriteJob();
    j->hwnd = g_main;
    j->idx = (host >= 0 && host < kHostCount) ? host : g.host_sel;
    j->pane = slot;
    std::snprintf(j->board, sizeof(j->board), "%s", chan8.c_str());
    j->hex = bytes_to_hex(bytes);
    j->keys = keys > 0 ? keys : 1;
    HANDLE th = CreateThread(nullptr, 0, write_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        g.write_fail++;
        delete j;
    }
}

void flush_pending(bool force) {
    (void)force;
    for (int slot = 0; slot < 4; ++slot) flush_slot(slot);
}

void term_send(const std::string& bytes, int vk, const std::wstring& what) {
    g.term_keys++;
    g.last_vk = vk;
    if (g.scroll_off != 0) g.scroll_off = 0;   // S21：发送即回到贴底

    if (g.cur_chan.empty()) {
        // 未绑定通道：不假装发送，暂存在 term_text 里并如实提示
        for (char c : bytes) g.term_text.push_back((wchar_t)(unsigned char)c);
        g.note = L"未选通道，按键已暂存（" + std::to_wstring(g.term_text.size()) + L" 字）";
        term_invalidate();
        return;
    }
    // 离线通道不假装成功：直接记一次失败并说明没发出去（ok:true ≠ 业务正确）
    // S102-BUG-05：除了日志流状态，还要以列表快照的设备在线态为准
    if (!g.cur_online || !chan_device_online(g.cur_chan)) {
        g.write_fail++;
        int slot_fail = pending_slot_for_ctx();
        if (slot_fail >= 0 && slot_fail < 4 && g_pane[slot_fail])
            pane_view(g_pane[slot_fail])->tx_fail++;
        g.last_vk = vk;
        g.note = L"通道离线，按键未发送：" + what;
        term_invalidate();
        return;
    }
    int slot = pending_slot_for_ctx();
    PendingSend& q = g_pending_send[slot];
    q.bytes += bytes;
    q.keys++;
    if (vk) q.vk = vk;
    if (!what.empty()) q.what = what;
    q.chan = g.cur_chan;
    q.type = g.cur_type;
    q.host = g.host_sel;
    g.note = L"已发送：" + what;
    // Enter/Backspace/Tab 这类「按下就要生效」的键立即冲刷，纯文本按键攒 12ms 合一包
    // S56：WS 直通时不再攒包——一次 send 就是一个帧，多等这 12ms（默认定时器精度还会
    // 把它放大到 15~31ms）纯属白送延迟，网页版也是按一下发一下
    if (vk == VK_RETURN || vk == VK_BACK || vk == VK_TAB ||
        (wslog::open(slot) && wslog::chan(slot) == to_utf8(g.cur_chan))) {
        flush_slot(slot);
        return;
    }
    if (g_main) SetTimer(g_main, kTimerFlush, (UINT)kFlushDelayMs, nullptr);
}

// 终端查询应答：板卡/登录脚本里的 resize、tmux、vim 会发 CSI 6n（光标位置）、
// CSI 5n（设备状态）、CSI c（主设备属性）。真实终端必须回包，否则 resize
// 会停在 "resize waiting to receive."，用户看到的就是登录后没有 shell 提示符。
// 只在实时 WS 帧上调用；HTTP 回补的历史字节可能夹带旧查询，不能替它回包。
void term_answer_queries(const std::string& data) {
    if (g.cur_chan.empty() || !g.cur_online || !chan_device_online(g.cur_chan) || data.empty()) return;
    std::string replies;
    for (size_t i = 0; i + 1 < data.size(); ++i) {
        if ((unsigned char)data[i] != 0x1b || data[i + 1] != '[') continue;
        size_t j = i + 2, start = j;
        while (j < data.size() &&
               ((data[j] >= '0' && data[j] <= '9') || data[j] == ';' || data[j] == '?' ||
                data[j] == '>' || data[j] == '='))
            ++j;
        if (j >= data.size()) break;
        std::string seq = data.substr(start, j - start);
        char fin = data[j];
        if (fin == 'n' && seq == "6") {
            int row = g.cur_row + 1, col = g.cur_col + 1;
            if (row < 1) row = 1;
            if (col < 1) col = 1;
            replies += "\x1b[" + std::to_string(row) + ";" + std::to_string(col) + "R";
        } else if (fin == 'n' && seq == "5") {
            replies += "\x1b[0n";
        } else if (fin == 'c' && seq.empty()) {
            replies += "\x1b[?1;2c";       // VT100 + advanced video
        } else if (fin == 'c' && seq == ">") {
            replies += "\x1b[>0;0;0c";     // secondary DA
        } else if (fin == 't' && (seq == "18" || seq == "14")) {
            // CSI 18t：报告字符行列；CSI 14t：像素尺寸（单元格按 8×16 近似）
            int rows = g.term_rows > 0 ? g.term_rows : 24;
            int cols = g.term_cols > 0 ? g.term_cols : 80;
            if (seq == "18")
                replies += "\x1b[8;" + std::to_string(rows) + ";" + std::to_string(cols) + "t";
            else
                replies += "\x1b[4;" + std::to_string(rows * 16) + ";" +
                           std::to_string(cols * 8) + "t";
        }
        i = j;
    }
    if (replies.empty()) return;
    int slot = pending_slot_for_ctx();
    PendingSend& q = g_pending_send[slot];
    q.bytes += replies;
    q.chan = g.cur_chan;
    q.type = g.cur_type;
    q.host = g.host_sel;
    flush_slot(slot);
}

// 开关终端绑定：选中通道即绑定，切走/断开即解绑
// S55：查一个通道「为什么离线」——后端 /status 里的 last_shell_error / last_serial_error。
// 只用于用户绑定离线通道这一下（本机 GET，几毫秒），不参与轮询。
std::wstring chan_last_error(const std::wstring& name, const std::wstring& type) {
    if (g.host_sel < 0 || g.host_sel >= kHostCount) return L"";
    std::string n8 = to_utf8(name);
    char path[256];
    snprintf(path, sizeof(path), "/status?%s=%s", chan_is_ssh(type) ? "link" : "board", n8.c_str());
    cJSON* r = nullptr;
    if (!fetch_json(kHosts[g.host_sel], to_wide(std::string(path)).c_str(), &r)) return L"";
    cJSON* e1 = cJSON_GetObjectItemCaseSensitive(r, "last_shell_error");
    cJSON* e2 = cJSON_GetObjectItemCaseSensitive(r, "last_serial_error");
    std::wstring out;
    if (cJSON_IsString(e1) && e1->valuestring && e1->valuestring[0]) out = from_utf8(e1->valuestring);
    else if (cJSON_IsString(e2) && e2->valuestring && e2->valuestring[0])
        out = from_utf8(e2->valuestring);
    cJSON_Delete(r);
    return out;
}

bool term_bind(const std::wstring& name, const std::wstring& type, int online) {
    ui_bridge_log("bind chan=%s type=%s online=%d", to_utf8(name).c_str(),
                  to_utf8(type).c_str(), online);
    if (name.empty()) return false;
    // 一个通道只允许显示在一个屏上：主会话不能抢分屏窗格已经占用的通道。
    // S90：用户点左栏这个通道时，不再只弹“已在窗格 N 显示”，而是直接把焦点切到那个窗格，
    // 否则四分屏把 4 条通道占满后，点任何通道都像“点了没反应”。
    int owner = pane_channel_owner(name, 0);
    if (owner > 0) {
        g.note = L"「" + name + L"」已在窗格 " + std::to_wstring(owner + 1) +
                 L" 显示，一个通道只能占一个屏";
        update_status();
        return false;
    }
    wslog::stop(0);   // 换通道先把主会话那条订阅收掉，避免旧通道的尾帧混进来（分屏窗格各自不受影响）
    pending_clear(0); // S89：旧通道尚未冲刷的按键不能灌进新通道
    g.cur_chan = name;
    std::wstring ty = chan_type_ui(type);
    g.cur_type = ty;
    g.last_chan = name;     // S54：记最近绑定通道，断开后「重连」还能找到对象
    g.last_type = ty;
    g.sel_name = name;
    g.cur_online = online;
    chan_pref_apply(name);   // S64：这个通道自己记的编码 / 字号，换过来就生效
    // S56：记住上次绑定的通道，下次开窗自动回到那个会话（网页版也是这个手感）
    {
        std::wstring ini = prefs_path();
        if (!ini.empty() && !name.empty())
            WritePrivateProfileStringW(L"ui", L"last_chan", name.c_str(), ini.c_str());
    }
    host_layout_save();
    g.term_log.clear();
    g.term_ansi.clear();
    g.term_ansi_pend.clear();
    g.scroll_off = 0;
    g.log_epoch = 0;
    g.log_seen = 0;
    g.log_polls = 0;
    g.log_bytes = 0;
    g.term_text.clear();
    // S87：/state 的 term_tail 是渲染缓存，换通道时也要清，否则断言会读到上一个通道的尾行
    extern std::wstring g_term_tail;
    g_term_tail.clear();
    g.note = std::wstring(L"已绑定通道：") + name + (online ? L"（在线）" : L"（离线）");
    // S20：绑定即读一次 /status，串口开关面按真值填（未读到就别装知道）
    g.ser_open = -1;
    g.ser_conn = 0;
    g.ser_status_reads = 0;
    ser_strip_sync(true);
    if (g_main) layout(g_main);   // 换通道 → 会话头是否两行要重排
    update_status();
    actbar_show_for_focus();   // S60/S75：动作按钮跟随当前聚焦屏的通道重读
    if (!name.empty() && g.host_probe == 2) {
        start_log_fetch(g_main, g.host_sel, name, 1);
        // S90：只有「在线的串口通道」才去读串口状态。禁用/离线的链接后端根本没有这个板卡，
        // 读下去只会把「串口控制失败：unknown board/link」糊到状态栏（选一次报一次）。
        g.ser_disk = 0;
        g.ser_disk_path.clear();
        if (online) ser_status_fetch(g_main);
        // SSH：绑上即 /resize。串口：本地按 80 列折行，不往板端打 stty。
        if (online && chan_is_ssh(ty)) {
            term_auto_sync_force();
        }
        // S54：绑到一个「离线」的 SSH 通道时自动重连一次（链接断开几乎都是网络抖动，
        // 用户点一下通道就该能看到提示符，而不是盯着一片空白再去点「重连」）。
        // 串口不自动开：板子没上电时反复开串口只会刷错误。
        if (!online && chan_is_ssh(ty)) {
            // S90：禁用链路（enable=false）不自动重连——后端 /reconnect 只会回
            // unknown board/link，用户看到的就是一串红字。先看列表里这行是不是「已禁用」。
            bool disabled = false;
            if (g_list[0]) {
                int n = (int)SendMessageW(g_list[0], LVM_GETITEMCOUNT, 0, 0);
                for (int i = 0; i < n; ++i) {
                    wchar_t nm[128]{};
                    LVITEMW it{};
                    it.mask = LVIF_TEXT;
                    it.iItem = i;
                    it.iSubItem = 0;
                    it.pszText = nm;
                    it.cchTextMax = 128;
                    SendMessageW(g_list[0], LVM_GETITEMTEXTW, i, (LPARAM)&it);
                    if (name != nm) continue;
                    disabled = (chan_status_code(g_list[0], i) == 0);
                    break;
                }
            }
            if (disabled) {
                g.note = L"通道已禁用：" + name + L"（不自动重连）";
                update_status();
                return true;
            }
            // S55：把后端记的真实失败原因带出来，先分清「软件问题」还是「外部原因」。
            std::wstring why = chan_last_error(name, type);
            g.note = std::wstring(L"通道离线") +
                     (why.empty() ? L"" : (L"（" + why + L"）")) +
                     L"，正在自动重连：" + name;
            ser_start_as(g_main, 7, name, L"ssh", 0, 0, L"");
            update_status();
        }
    }
    return true;
}

bool read_selected_channel(std::wstring* name, std::wstring* type, int* online);

void term_unbind() {
    wslog::stop(0);
    pending_clear(0);   // S89：解绑时丢掉主窗格未发出的字符
    g.cur_chan.clear();
    g.cur_type.clear();
    g.cur_online = 0;
    g.term_log.clear();
    g.term_ansi.clear();
    g.term_ansi_pend.clear();
    g.scroll_off = 0;
    g.log_epoch = 0;
    g.log_seen = 0;
    g.term_text.clear();
    extern std::wstring g_term_tail;
    g_term_tail.clear();
    std::wstring nm;
    // S54：断开时把列表选中也清掉，同时清 sel_name。
    // 原来是把选中行名记进 sel_name 挡定时器回绑，副作用是「断开后再点同一行也绑不回来」
    // （用户必须换个通道再点回来）。清空选中后，再点这一行就是一次真选中 → 正常绑定。
    if (g_list[0]) {
        ListView_SetItemState(g_list[0], -1, 0, LVIS_SELECTED | LVIS_FOCUSED);
        g.sel_name.clear();
        g.ch_sel = -1;
    } else if (read_selected_channel(&nm, nullptr, nullptr)) {
        g.sel_name = nm;
    }
    g.ser_open = -1;
    g.ser_conn = 0;
    g.ser_status_reads = 0;
    ser_strip_sync(true);
    if (g_main) layout(g_main);
    g.note = L"已断开终端绑定";
    actbar_show_for_focus();   // S60/S75：主会话解绑只清主屏按钮；分屏聚焦别的屏时保留那一屏的按钮
    update_status();
}

// S56：通道页收成两列（通道 / 状态）后，列表里不再有「类型」列；
// 类型改由后端下发的行数据记在这里（名字 → "SSH"/"串口"），绑定/开终端仍能拿到真类型
std::map<std::wstring, std::wstring> g_chan_type;
// 每通道行尾（lf/cr/crlf）。全局 g.ser_le 只跟「当前焦点通道」；Enter 必须按通道取，
// 否则切屏后会拿上一个通道的 CRLF 打到 LF 板子上 → 一次 Enter 两个提示符。
std::map<std::wstring, std::wstring> g_chan_line_ending;
// S89：自动分屏时只把在线通道分给窗格；离线通道留给用户显式点击绑定，
// 避免 4 屏里塞进一个注定没回应的通道，看起来像「分屏坏了」。
std::map<std::wstring, bool> g_chan_online;

// S58b：通道状态不再占一列，而是编码在行的 lParam 里（状态码 * 10 + 类型码）。
// 读不存在的列会让 comctl32 从 msvcrt 崩掉，所以状态一律走这里，绝不读第 2 列。
int chan_status_code(HWND lv, int idx) {
    if (!lv || idx < 0) return 0;
    LVITEMW p{};
    p.mask = LVIF_PARAM;
    p.iItem = idx;
    if (!SendMessageW(lv, LVM_GETITEMW, 0, (LPARAM)&p)) return 0;
    return (int)(p.lParam / 10);      // 1=在线 2=离线 0=禁用/未知
}

// 读通道列表当前选中行的名字/类型/状态（列表真值，不另存）
bool read_selected_channel(std::wstring* name, std::wstring* type, int* online) {
    if (!g_list[0]) return false;
    int idx = ListView_GetNextItem(g_list[0], -1, LVNI_SELECTED);
    if (idx < 0) return false;
    wchar_t nm[128]{};
    LVITEMW it{};
    it.mask = LVIF_TEXT;
    it.iItem = idx;
    it.pszText = nm;
    it.cchTextMax = 128;
    SendMessageW(g_list[0], LVM_GETITEMTEXTW, idx, (LPARAM)&it);
    int sc = chan_status_code(g_list[0], idx);
    if (name) *name = nm;
    auto cit = g_chan_type.find(std::wstring(nm));
    if (type) *type = (cit != g_chan_type.end()) ? cit->second : std::wstring(L"串口");
    if (online) *online = (sc == 1) ? 1 : 0;
    return !name || !name->empty();
}

// 按行号读通道列表（批量开/关要逐行下发，不能只认选中行）
bool read_channel_row(HWND lv, int idx, std::wstring* name, std::wstring* type) {
    if (!lv || idx < 0) return false;
    wchar_t nm[128]{};
    LVITEMW it{};
    it.mask = LVIF_TEXT;
    it.iItem = idx;
    it.pszText = nm;
    it.cchTextMax = 128;
    SendMessageW(lv, LVM_GETITEMTEXTW, idx, (LPARAM)&it);
    if (name) *name = nm;
    auto cit = g_chan_type.find(std::wstring(nm));
    if (type) *type = (cit != g_chan_type.end()) ? cit->second : std::wstring(L"串口");
    return nm[0] != 0;
}

// 文件页：Enter/双击目录进入；文件下载后打开；Backspace 返回上级（路径全部来自 /tftp/files 的真目录名）
void file_open_selected();   // 文件页双击/菜单“打开”：目录进入，文件下载后打开

// S89：文件页路径栏。只显示「共享 / 子目录」，根目录写死为「共享 / 根目录」。
void update_file_path_ui() {
    if (!g_file_crumb) return;
    std::wstring text = L"共享 / 根目录";
    if (!g.tftp_path.empty()) {
        std::wstring p = to_wide(g.tftp_path);
        text = L"共享 / ";
        for (wchar_t c : p) {
            if (c == L'/') text += L" / ";
            else text += c;
        }
    }
    SetWindowTextW(g_file_crumb, text.c_str());
    EnableWindow(g_file_up, !g.tftp_path.empty());
}

// S89：列表为空时不要留整块空白。未探通、读取中、空目录、读取失败分别给一句人话；
//      有数据就隐藏提示，不干扰列表。
void update_file_state() {
    if (!g_file_state) return;
    bool show = false;
    std::wstring text;
    if (g.tab == 1) {
        int n = g_list[1] ? (int)SendMessageW(g_list[1], LVM_GETITEMCOUNT, 0, 0) : 0;
        if (n == 0) {
            show = true;
            if (g.host_probe == 1) {
                text = L"正在连接主机…";
            } else if (g.host_probe != 2) {
                text = L"未连接可用主机\n请到「通道」页选择主机";
            } else if (list_busy[1]) {
                text = L"正在读取目录…";
            } else if (!g.last_file_err.empty()) {
                text = L"读取失败\n" + g.last_file_err + L"\n点 ⟳ 重试";
            } else {
                text = L"目录为空";
            }
        }
    }
    if (show) {
        // 空列表时表头只剩一条无字的灰带，和整块空白没有区别；收起表头，
        // 让提示从列表顶端开始，视觉上才是「一个明确的空态」。
        HWND hdr = (HWND)SendMessageW(g_list[1], LVM_GETHEADER, 0, 0);
        if (hdr) ShowWindow(hdr, SW_HIDE);
        SetWindowTextW(g_file_state, text.c_str());
        ShowWindow(g_file_state, SW_SHOWNA);
        SetWindowPos(g_file_state, HWND_TOP, 0, 0, 0, 0,
                     SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE);
        // 静态控件从隐藏切到显示、同时换文字时，系统不会自动补一帧；
        // 实测截到「目录为空」不显示，手动 RedrawWindow 才出来。这里同步刷新。
        InvalidateRect(g_file_state, nullptr, TRUE);
        UpdateWindow(g_file_state);
    } else {
        HWND hdr = (HWND)SendMessageW(g_list[1], LVM_GETHEADER, 0, 0);
        if (hdr) {
            ShowWindow(hdr, SW_SHOWNA);
            RedrawWindow(hdr, nullptr, nullptr,
                         RDW_INVALIDATE | RDW_UPDATENOW | RDW_ALLCHILDREN);
        }
        ShowWindow(g_file_state, SW_HIDE);
        if (g.tab == 1 && g_list[1]) {
            // 空态曾覆盖过列表；提示收起后列表区域必须整块重画，
            // 否则会留下空白/横条，直到下一次 5s 轮询才恢复。
            InvalidateRect(g_list[1], nullptr, TRUE);
            UpdateWindow(g_list[1]);
        }
    }
}

bool file_selected_row(std::wstring* name, std::wstring* type) {
    if (!g_list[1]) return false;
    int idx = ListView_GetNextItem(g_list[1], -1, LVNI_SELECTED);
    if (idx < 0) return false;
    wchar_t nm[256]{}, tp[64]{};
    LVITEMW it{};
    it.mask = LVIF_TEXT;
    it.iItem = idx;
    it.pszText = nm;
    it.cchTextMax = 256;
    SendMessageW(g_list[1], LVM_GETITEMTEXTW, idx, (LPARAM)&it);
    it.iSubItem = 1;
    it.pszText = tp;
    it.cchTextMax = 64;
    SendMessageW(g_list[1], LVM_GETITEMTEXTW, idx, (LPARAM)&it);
    if (name) *name = nm;
    if (type) *type = tp;
    return !name || !name->empty();
}

void file_enter_selected() {
    std::wstring name, type;
    if (!file_selected_row(&name, &type)) {
        g.note = L"文件页：未选中条目";
        update_status();
        return;
    }
    if (type != L"目录") {
        file_open_selected();   // 文件：下载到本地下载目录后交给默认程序打开
        return;
    }
    std::string p = g.tftp_path;
    if (!p.empty() && p.back() != '/') p += "/";
    p += to_utf8(name);
    g.tftp_path = p;
    g.file_sel = -1;
    g.file_rows = 0;   // S90：目录切换时先清掉上一目录的行数，列表异步返回后再写真值
    g.note = L"文件页：进入 " + name;
    update_file_path_ui();
    update_status();
    rebuild_state_json();
    if (g.host_probe == 2) start_list_fetch(g_main, g.host_sel, 1);
    update_file_state();
}

void file_go_up() {
    if (g.tftp_path.empty()) {
        g.note = L"文件页：已在共享根目录";
        update_status();
        return;
    }
    std::string p = g.tftp_path;
    size_t s = p.find_last_of('/');
    p = (s == std::string::npos) ? std::string() : p.substr(0, s);
    g.tftp_path = p;
    g.file_sel = -1;
    g.file_rows = 0;   // S90：返回上级同样先清掉旧行数，避免 /state 报上一目录的 file_rows
    g.note = p.empty() ? L"文件页：返回共享根目录" : L"文件页：返回上级";
    update_file_path_ui();
    update_status();
    rebuild_state_json();
    if (g.host_probe == 2) start_list_fetch(g_main, g.host_sel, 1);
    update_file_state();
}

