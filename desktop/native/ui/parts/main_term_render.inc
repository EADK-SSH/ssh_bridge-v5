// S74 模块：main_term_render.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ---------------- S21：ANSI 彩色渲染（画正文用；回滚偏移取 g.scroll_off） ----------------
void ansi_palette16(COLORREF p[16]) {
    // S43：ANSI 16 色跟着主题走（浅底主题用加深版，霓虹/荧绿有专属套系）
    sb3::theme::palette16(p);
}

// S43：默认前景色用哨兵存，绘制时再映射成当前主题的 termText ——
// 这样切主题后老内容也跟着换色，不会留一屏旧色。
const COLORREF kTermDefFg = RGB(0x0A, 0x0B, 0x0C);
inline COLORREF term_def_fg() { return sb3::theme::now().termText; }
inline COLORREF term_resolve(COLORREF c) {
    return (c == kTermDefFg) ? term_def_fg() : c;
}

COLORREF xterm256_color(int n, COLORREF p16[16]) {
    if (n < 0) n = 0;
    if (n < 16) return p16[n];
    if (n < 232) {
        n -= 16;
        auto lv = [](int v) { return v == 0 ? 0 : 55 + v * 40; };
        return RGB(lv(n / 36), lv((n % 36) / 6), lv(n % 6));
    }
    int v = (n - 232) * 10 + 8;
    return RGB(v, v, v);
}

// 终端列宽：CJK/全角占 2 列（不按 2 列算就会把中文行糊出右边界）
int wc_cols(wchar_t c) {
    if (c >= 0x1100 && (c <= 0x115F || (c >= 0x2E80 && c <= 0xA4CF) || (c >= 0xAC00 && c <= 0xD7A3) ||
                        (c >= 0xF900 && c <= 0xFAFF) || (c >= 0xFE30 && c <= 0xFE4F) ||
                        (c >= 0xFF00 && c <= 0xFF60) || (c >= 0xFFE0 && c <= 0xFFE6)))
        return 2;
    return 1;
}

// S88：DEC Special Graphics（ESC ( 0）→ Unicode 制表符。
// nmtui/htop 的边框就是 lqqk/x 这些字母；主流终端先切字符集再映射，
// 旧渲染器只丢 ESC(0，屏幕上就成了一堆 lqqk。
wchar_t acs_glyph(wchar_t c) {
    switch (c) {
        case L'`': return L'\u25C6';
        case L'a': return L'\u2592';
        case L'b': return L'\u2409';
        case L'c': return L'\u240C';
        case L'd': return L'\u240D';
        case L'e': return L'\u240A';
        case L'f': return L'\u00B0';
        case L'g': return L'\u00B1';
        case L'h': return L'\u2424';
        case L'i': return L'\u240B';
        case L'j': return L'\u2518';
        case L'k': return L'\u2510';
        case L'l': return L'\u250C';
        case L'm': return L'\u2514';
        case L'n': return L'\u253C';
        case L'o': return L'\u23BA';
        case L'p': return L'\u23BB';
        case L'q': return L'\u2500';
        case L'r': return L'\u23BC';
        case L's': return L'\u23BD';
        case L't': return L'\u251C';
        case L'u': return L'\u2524';
        case L'v': return L'\u2534';
        case L'w': return L'\u252C';
        case L'x': return L'\u2502';
        case L'y': return L'\u2264';
        case L'z': return L'\u2265';
        case L'{': return L'\u03C0';
        case L'|': return L'\u2260';
        case L'}': return L'\u00A3';
        case L'~': return L'\u00B7';
        default: return c;
    }
}

struct TermSeg {
    std::wstring s;
    COLORREF fg = kTermDefFg;   // 哨兵：绘制时映射成当前主题的 termText
    bool bold = false, ul = false, rev = false;
};
struct TermLine {
    std::vector<TermSeg> segs;
    int width = 0;   // 可见字符数
};

// 把 g.term_ansi 解析成折行后的彩色行；顺带把总行数写进 g.term_total_lines
// S25：真正的光标语义——\r 回到行首并覆写（UART 进度条/日志刷新的常见写法）、
//      CSI K 擦行（0/1/2）、CSI <n> G 定列。没有这些，串口日志会被拼成一片乱码。
int g_ansi_cr = 0;      // \r 覆写次数（可断言）
int g_ansi_el = 0;      // CSI K 擦行次数
int g_ansi_cha = 0;     // CSI <n> G 定列次数
std::wstring g_term_tail;   // 渲染后最后 8 行（\n 连接），给 /state 做真值断言

// ===== S27：终端选区（拖选 / Alt 块选 / 双击整行 / 只复制选区）=====
int g_sel_active = 0;        // 是否有选区
int g_sel_block = 0;         // 1=矩形块选（Alt 拖）
int g_sel_block_next = 0;    // 右键菜单「块选模式」：下次拖拽按矩形走（无 Alt 也能用）
HWND g_sel_pane = nullptr;   // 选区所属窗格（分屏复制必须进该窗格上下文）
int g_sb_drag = 0;           // 0无 1竖滚 2横滚（自绘细条拖拽）
HWND g_sb_hwnd = nullptr;
int g_sb_grab = 0;
int g_sel_al = 0, g_sel_ac = 0;   // 锚点（绝对行、列）
int g_sel_fl = 0, g_sel_fc = 0;   // 焦点（绝对行、列）
int g_sel_lines = 0, g_sel_chars = 0;
int g_sel_copy_ok = 0, g_sel_copy_fail = 0;
int g_sel_drags = 0;
std::wstring g_sel_head;   // 选区文本前 24 字（/state 可断言）
// 命中测试用栅格（每次重绘更新）
int g_grid_first = 0, g_grid_lh = 1, g_grid_cw = 1, g_grid_cols = 0, g_grid_rows = 24;
int g_grid_x0 = 0, g_grid_y0 = 0;

// S44：把某个窗格的栅格/偏移装载成全局（命中测试与命中行都用 g_grid_* 和 g.scroll_off）
void pane_grid_apply(HWND h) {
    PaneView* v = pane_view(h);
    g_grid_first = v->grid_first;
    g_grid_lh = v->grid_lh > 0 ? v->grid_lh : 1;
    g_grid_cw = v->grid_cw > 0 ? v->grid_cw : 1;
    g_grid_cols = v->grid_cols;
    g_grid_rows = v->grid_rows > 0 ? v->grid_rows : 24;
    g_grid_x0 = v->grid_x0;
    g_grid_y0 = v->grid_y0;
    g.term_total_lines = v->total;   // S62：命中测试/滚动上限用该窗格自己的行数
    g.scroll_off = v->off;
    g.scroll_col = v->col_off;
}

// S62：进入某个窗格的上下文（通道/日志/游标/栅格），析构时自动还原。
// 分屏时才生效；窗格 0 与单窗格完全走全局，零额外开销。
struct PaneScope {
    int i = -1;
    PaneBak bak;
    explicit PaneScope(HWND h, bool grid = false) {
        if (g_panes <= 1) return;
        i = pane_index(h);
        if (i <= 0) return;
        // 已在该窗格上下文（如 KEYDOWN 外包一层、复制再进一层）→ 只补栅格，勿再 swap
        if (g_ctx_pane == i) {
            i = -1;
            if (grid) pane_grid_apply(h);
            return;
        }
        pane_ctx_enter(i, bak);
        if (grid) pane_grid_apply(h);
    }
    ~PaneScope() {
        if (i > 0) pane_ctx_leave(i, bak);
    }
};

// 进入选区所属窗格的日志/栅格；析构还原。分屏复制/度量都走这里。
struct SelPaneScope {
    PaneScope ps;
    explicit SelPaneScope(HWND prefer = nullptr)
        : ps((prefer && prefer != g_main && prefer != g_term) ? prefer
              : (g_sel_pane && IsWindow(g_sel_pane))             ? g_sel_pane
                                                                : term_active_pane(),
             true) {
        HWND act = (prefer && prefer != g_main && prefer != g_term) ? prefer
                   : (g_sel_pane && IsWindow(g_sel_pane))             ? g_sel_pane
                                                                     : term_active_pane();
        // PaneScope 对窗格 0 是空操作，仍要把栅格/偏移装上，否则 cols 可能是别的屏的
        if (act && act != g_term && pane_index(act) == 0) pane_grid_apply(act);
    }
};

// 敲键/翻页即回贴底：作用在当前聚焦窗格
void term_view_reset_off() {    HWND act = term_active_pane();
    if (act && act != g_term) pane_view(act)->off = 0;
    g.scroll_off = 0;
}

int g_ansi_esc_other = 0;   // 其它仍未实现的 CSI 计数，留证据不装支持
int g_ansi_ed = 0;          // CSI J：擦屏（0/1/2）
int g_ansi_cup = 0;         // CSI H / f：光标定位（行;列）
int g_ansi_cud = 0;         // CSI A/B/C/D：光标相对移动
int g_ansi_il = 0;          // CSI L：插入行
int g_ansi_dl = 0;          // CSI M：删除行
int g_ansi_region = 0;      // CSI r：设滚动区（DECSTBM）
int g_ansi_scr = 0;         // CSI S/T：滚屏
int g_ansi_ich = 0;         // CSI @：插入字符
int g_ansi_dch = 0;         // CSI P：删除字符
int g_ansi_ech = 0;         // CSI X：擦除字符
int g_ansi_scp = 0;         // CSI s/u：保存 / 恢复光标

struct TermCell {
    wchar_t ch = 0;      // 0 = 宽字符占位（渲染时跳过）
    COLORREF fg = kTermDefFg;
    bool bold = false, ul = false, rev = false;
    bool wide = false;
};

// S28：屏幕行模型 —— 让 J/H/f/A/B/C/D 真正落到缓冲区上
// 旧实现是「流式拼行」，光标只能在一行里前后走；vim/top 退出与 clear 会发
// CSI J（擦屏）与 CSI H（光标归位），流式模型接不住，只好整段丢弃。
// 现在改成 R 行屏幕 + 光标 (crow,cpos)：滚出屏幕的行推入历史，屏幕上可被就地擦改。
TermLine term_row_to_line(const std::vector<TermCell>& cells) {
    TermLine ln;
    TermSeg seg;
    auto same = [&](const TermCell& a, const TermSeg& b) {
        return a.fg == b.fg && a.bold == b.bold && a.ul == b.ul && a.rev == b.rev;
    };
    int width = 0;
    for (size_t i = 0; i < cells.size(); ++i) {
        const TermCell& c = cells[i];
        if (c.ch == 0) continue;   // 占位列
        if (!seg.s.empty() && !same(c, seg)) {
            ln.segs.push_back(seg);
            seg = TermSeg();
        }
        seg.s.push_back(c.ch);
        seg.fg = c.fg;
        seg.bold = c.bold;
        seg.ul = c.ul;
        seg.rev = c.rev;
        width += c.wide ? 2 : 1;
    }
    if (!seg.s.empty()) ln.segs.push_back(seg);
    ln.width = width;
    return ln;
}

static uint64_t g_term_lines_cache_gen = 0;
static int g_term_lines_cache_cols = -1, g_term_lines_cache_rows = -1;
static int g_term_lines_cache_pane = -99;
static size_t g_term_lines_cache_ansi_n = 0;
static std::vector<TermLine> g_term_lines_cache;

void term_build_lines(int cols, int rows, std::vector<TermLine>& lines) {
    if (cols <= 0) cols = 80;
    int R0 = rows > 0 ? rows : 24;
    int pane_key = g_ctx_pane;
    size_t ansi_n = g.term_ansi.size();
    if (g_term_lines_cache_gen == g_term_lines_gen && g_term_lines_cache_cols == cols &&
        g_term_lines_cache_rows == R0 && g_term_lines_cache_pane == pane_key &&
        g_term_lines_cache_ansi_n == ansi_n && !g_term_lines_cache.empty()) {
        lines = g_term_lines_cache;
        return;
    }
    COLORREF p16[16];
    ansi_palette16(p16);
    const COLORREF kDefault = kTermDefFg;
    COLORREF fg = kDefault;
    bool bold = false, ul = false, rev = false;
    bool acs = false;   // DEC Special Graphics 字符集开关（ESC ( 0 / ESC ( B）

    int R = R0;
    std::vector<std::vector<TermCell> > scr((size_t)R);
    int crow = 0, cpos = 0;
    std::vector<TermLine> done;   // 已滚出屏幕的历史行
    int rtop = 0, rbot = R - 1;   // 滚动区（0-based，含端点）
    int srow = 0, scol = 0;       // CSI s 保存的光标（供 CSI u 恢复）

    // 区域内上滚一行：区域顶行推出（顶行是 0 时进历史，否则真丢弃，与真终端一致）
    auto scroll_region_up = [&]() {
        if (rtop == 0) done.push_back(term_row_to_line(scr[0]));
        for (int k = rtop + 1; k <= rbot; ++k) scr[k - 1] = scr[k];
        scr[rbot].clear();
    };
    auto next_row = [&]() {
        cpos = 0;
        if (crow + 1 <= rbot) { ++crow; return; }
        scroll_region_up();
        crow = rbot;
    };

    // S30：空白格必须是真正的空格（ch=0 是宽字符占位，渲染会被跳过）
    auto blank = [&]() { TermCell b; b.ch = L' '; return b; };
    auto put = [&](wchar_t ch) {
        int wc = wc_cols(ch);
        if (cpos >= cols) next_row();   // 满列自动折行
        std::vector<TermCell>& row = scr[crow];
        // S30 真 bug：光标落在既有行内容之后（CUP/G 跳到空白区）时，
        // 必须先把中间的格子补成空白，否则 push_back 会把字符贴到行尾（列错位）
        if (cpos > (int)row.size()) row.resize((size_t)cpos, blank());
        // 覆写宽字符时把它的占位变空格，列宽才不会错位
        if (cpos < (int)row.size() && row[cpos].wide && cpos + 1 < (int)row.size() &&
            row[cpos + 1].ch == 0)
            row[cpos + 1].ch = L' ';
        TermCell c;
        c.ch = ch;
        c.fg = fg;
        c.bold = bold;
        c.ul = ul;
        c.rev = rev;
        c.wide = (wc == 2);
        if (cpos < (int)row.size()) row[cpos] = c;
        else row.push_back(c);
        ++cpos;
        if (c.wide) {
            TermCell ph;   // 占位：不渲染，但占一列
            ph.ch = 0;
            ph.fg = fg;
            ph.bold = bold;
            ph.ul = ul;
            ph.rev = rev;
            if (cpos < (int)row.size()) row[cpos] = ph;
            else row.push_back(ph);
            ++cpos;
        }
    };

    const std::wstring& t = g.term_ansi;
    for (size_t i = 0; i < t.size(); ++i) {
        wchar_t c = t[i];
        // S88：ESC ( B / ESC ) B 是 ASCII 字符集选择，不是可见字符。
        // top 等 ncurses 程序会高频发送它；旧解析器把末尾的 B 当文本画出来。
        if (c == 0x1b && i + 2 < t.size() && (t[i + 1] == L'(' || t[i + 1] == L')')) {
            // ESC ( 0 = DEC Special Graphics（nmtui/htop 的框线字符集）
            // ESC ( B = US-ASCII（top 等程序恢复正文字符集）
            acs = (t[i + 2] == L'0');
            i += 2;
            continue;
        }
        if (c == 0x1b && i + 1 < t.size() && t[i + 1] == L'[') {
            // S88：DEC 私有模式（ESC [ ? 25 l / ESC [ ? 1049 h 等）必须整段跳过。
            // 旧解析器把 ? 当 CSI 的 final，后面的 1049h / 25l 就被当成正文画出来。
            if (i + 2 < t.size() && (t[i + 2] == L'?' || t[i + 2] == L'>')) {
                size_t j2 = i + 3;
                while (j2 < t.size()) {
                    wchar_t d2 = t[j2];
                    if (d2 >= 0x40 && d2 <= 0x7e) break;
                    ++j2;
                }
                i = j2;
                continue;
            }
            size_t j = i + 2;
            std::vector<int> ps;
            std::wstring num;
            int final_ch = 0;
            while (j < t.size()) {
                wchar_t d = t[j];
                if (d >= L'0' && d <= L'9') {
                    num.push_back(d);
                } else if (d == L';') {
                    ps.push_back(num.empty() ? 0 : _wtoi(num.c_str()));
                    num.clear();
                } else {
                    ps.push_back(num.empty() ? 0 : _wtoi(num.c_str()));
                    num.clear();
                    final_ch = (int)d;
                    break;
                }
                ++j;
            }
            i = j;
            std::vector<TermCell>& row = scr[crow];
            if (final_ch == 'K') {   // EL：擦行（0=光标到行尾 1=行首到光标 2=整行）
                int mode = ps.empty() ? 0 : ps[0];
                int n = (int)row.size();
                if (mode == 0) { if (cpos < n) row.resize((size_t)cpos); }
                else if (mode == 1) {
                    for (int k = 0; k <= cpos && k < n; ++k) { row[k].ch = L' '; row[k].wide = false; }
                } else { row.clear(); }
                ++g_ansi_el;
                continue;
            }
            if (final_ch == 'J') {   // ED：擦屏（0=光标到屏尾 1=屏首到光标 2/3=整屏）
                int mode = ps.empty() ? 0 : ps[0];
                if (mode == 0) {
                    int n = (int)row.size();
                    if (cpos < n) row.resize((size_t)cpos);
                    for (int k = crow + 1; k < R; ++k) scr[k].clear();
                } else if (mode == 1) {
                    int n = (int)row.size();
                    for (int k = 0; k <= cpos && k < n; ++k) { row[k].ch = L' '; row[k].wide = false; }
                    for (int k = 0; k < crow; ++k) scr[k].clear();
                } else {
                    for (int k = 0; k < R; ++k) scr[k].clear();
                }
                ++g_ansi_ed;
                continue;
            }
            if (final_ch == 'H' || final_ch == 'f') {   // CUP：光标定位（1-based）
                int r0 = ps.size() > 0 ? ps[0] : 1;
                int c0 = ps.size() > 1 ? ps[1] : 1;
                if (r0 < 1) r0 = 1;
                if (c0 < 1) c0 = 1;
                if (r0 > R) r0 = R;
                if (c0 > cols) c0 = cols;
                crow = r0 - 1;
                cpos = c0 - 1;
                g.cup_row = r0; g.cup_col = c0;
                ++g_ansi_cup;
                continue;
            }
            if (final_ch == '@' || final_ch == 'P' || final_ch == 'X') {
                // ICH / DCH / ECH：都是「光标右侧这一段的编辑」，作用范围限于本行
                std::vector<TermCell>& rowE = scr[crow];
                int n = ps.empty() ? 1 : ps[0];
                if (n < 1) n = 1;
                int room = cols - cpos;
                if (room < 1) room = 1;
                if (n > room) n = room;
                if (final_ch == 'X') {
                    // 擦字符：把 n 个格子变空格（不清空整行，右侧内容不动）
                    for (int k = 0; k < n; ++k) {
                        int col = cpos + k;
                        if (col >= (int)rowE.size()) rowE.push_back(blank());
                        rowE[col].ch = L' ';
                        rowE[col].wide = false;
                    }
                    ++g_ansi_ech;
                } else if (final_ch == 'P') {
                    // 删字符：光标右侧内容整体左移 n 列，行尾补空（行变短）
                    int sz = (int)rowE.size();
                    int avail = sz - cpos;
                    int removed = n < avail ? n : (avail > 0 ? avail : 0);
                    int dst = cpos, src = cpos + n;
                    while (src < sz) rowE[dst++] = rowE[src++];
                    if (removed > 0) rowE.resize((size_t)(sz - removed));
                    ++g_ansi_dch;
                } else {
                    // 插字符：光标处插入 n 个空格，右侧内容右移，超出行宽的挤掉
                    if ((int)rowE.size() < cpos) rowE.resize((size_t)cpos, blank());
                    std::vector<TermCell> blanks((size_t)n, blank());
                    rowE.insert(rowE.begin() + cpos, blanks.begin(), blanks.end());
                    if ((int)rowE.size() > cols) rowE.resize((size_t)cols);
                    ++g_ansi_ich;
                }
                continue;
            }
            if (final_ch == 's' || final_ch == 'u') {   // SCP / RCP：保存 / 恢复光标
                if (final_ch == 's') { srow = crow; scol = cpos; }
                else { crow = srow; cpos = scol; }
                ++g_ansi_scp;
                continue;
            }
            if (final_ch == 'L' || final_ch == 'M') {   // IL / DL：在光标行插/删 n 行，到滚动区底为止
                // 光标在滚动区之外时，真终端不做任何动作；这里也必须直接返回，
                // 否则 n 会被夹成 0 或负数，下面的 scr[k-n] 就越界（曾因此整进程崩掉）。
                if (crow < rtop || crow > rbot) {
                    if (final_ch == 'L') ++g_ansi_il; else ++g_ansi_dl;
                    continue;
                }
                int n = ps.empty() ? 1 : ps[0];
                if (n < 1) n = 1;
                if (n > rbot - crow + 1) n = rbot - crow + 1;
                if (final_ch == 'L') {
                    for (int k = rbot; k >= crow + n; --k) scr[k] = scr[k - n];
                    for (int k = crow; k < crow + n; ++k) scr[k].clear();
                    ++g_ansi_il;
                } else {
                    for (int k = crow; k + n <= rbot; ++k) scr[k] = scr[k + n];
                    for (int k = rbot - n + 1; k <= rbot; ++k) scr[k].clear();
                    ++g_ansi_dl;
                }
                cpos = 0;
                continue;
            }
            if (final_ch == 'r') {   // DECSTBM：设滚动区（1-based，缺省整屏），光标归位
                int t = ps.size() > 0 ? ps[0] : 1;
                int b = ps.size() > 1 ? ps[1] : R;
                if (t < 1) t = 1;
                if (b < 1 || b > R) b = R;
                if (t >= b) { t = 1; b = R; }   // 非法区间退回整屏，不崩
                rtop = t - 1;
                rbot = b - 1;
                crow = rtop;
                cpos = 0;
                ++g_ansi_region;
                continue;
            }
            if (final_ch == 'S' || final_ch == 'T') {   // SU / SD：区域内上/下滚 n 行
                int n = ps.empty() ? 1 : ps[0];
                if (n < 1) n = 1;
                for (int q = 0; q < n; ++q) {
                    if (final_ch == 'S') {
                        scroll_region_up();
                    } else {
                        for (int k = rbot; k > rtop; --k) scr[k] = scr[k - 1];
                        scr[rtop].clear();
                    }
                }
                ++g_ansi_scr;
                continue;
            }
            if (final_ch == 'A' || final_ch == 'B' || final_ch == 'C' || final_ch == 'D') {
                int n = ps.empty() ? 1 : ps[0];
                if (n < 1) n = 1;
                if (final_ch == 'A') { crow -= n; if (crow < 0) crow = 0; }
                else if (final_ch == 'B') { crow += n; if (crow > R - 1) crow = R - 1; }
                else if (final_ch == 'C') { cpos += n; if (cpos > cols - 1) cpos = cols - 1; }
                else { cpos -= n; if (cpos < 0) cpos = 0; }
                ++g_ansi_cud;
                continue;
            }
            if (final_ch == 'G') {   // CHA：定列（1-based）
                int col = ps.empty() ? 1 : ps[0];
                if (col < 1) col = 1;
                cpos = col - 1;
                if (cpos > (int)row.size()) row.resize((size_t)cpos, blank());
                ++g_ansi_cha;
                continue;
            }
            if (final_ch == 'm') {
                if (ps.empty()) ps.push_back(0);
                for (size_t k = 0; k < ps.size(); ++k) {
                    int v = ps[k];
                    if (v == 0) { fg = kDefault; bold = ul = rev = false; }
                    else if (v == 1) bold = true;
                    else if (v == 4) ul = true;
                    else if (v == 7) rev = true;
                    else if (v == 22) bold = false;
                    else if (v == 24) ul = false;
                    else if (v == 27) rev = false;
                    else if (v >= 30 && v <= 37) fg = p16[(bold ? 8 : 0) + (v - 30)];
                    else if (v == 39) fg = kDefault;
                    else if (v >= 90 && v <= 97) fg = p16[8 + (v - 90)];
                    else if (v == 38) {
                        int mode = (k + 1 < ps.size()) ? ps[++k] : 0;
                        if (mode == 5) {
                            int idx = (k + 1 < ps.size()) ? ps[++k] : 0;
                            fg = xterm256_color(idx, p16);
                        } else if (mode == 2) {
                            int rr = (k + 1 < ps.size()) ? ps[++k] : 0;
                            int gg = (k + 1 < ps.size()) ? ps[++k] : 0;
                            int bb = (k + 1 < ps.size()) ? ps[++k] : 0;
                            fg = RGB(rr, gg, bb);
                        }
                    } else if (v == 48) {
                        int mode = (k + 1 < ps.size()) ? ps[++k] : 0;
                        if (mode == 5) { if (k + 1 < ps.size()) ++k; }
                        else if (mode == 2) { k += 3; }
                    }
                }
                continue;
            }
            ++g_ansi_esc_other;   // 仍是没实现的 CSI：如实计数，不装支持
            continue;
        }
        if (c == L'\r') { cpos = 0; ++g_ansi_cr; continue; }
        if (c == L'\n') { next_row(); continue; }
        // S88：readline 用 \b 回显光标左移；旧解析器把它当控制字符丢掉，
        // 长行编辑后屏幕光标会停在行尾，并留下 “END   X” 这类残影。
        if (c == L'\b') {
            if (cpos > 0) --cpos;
            continue;
        }
        if (c == L'\t') {
            int stop = 8 - (cpos % 8);
            for (int k = 0; k < stop; ++k) put(L' ');
            continue;
        }
        if (c < 0x20 || c == 0x7f) continue;
        put(acs ? acs_glyph(c) : c);
    }
    // 收尾：历史行 + 屏幕上到光标行的内容（尾部空行裁掉，但光标行保留）
    lines = done;
    int last = R - 1;
    while (last > crow && scr[last].empty()) --last;
    for (int k = 0; k <= last; ++k) lines.push_back(term_row_to_line(scr[k]));
    g.cur_row = crow;
    g.cur_col = cpos;
    g.cur_line = (int)done.size() + crow;   // 绝对行：历史 + 屏内行
    g.term_total_lines = (int)lines.size();
    g_term_tail.clear();
    int from = (int)lines.size() - 8;
    if (from < 0) from = 0;
    for (int k = from; k < (int)lines.size(); ++k) {
        if (!g_term_tail.empty()) g_term_tail += L'\n';
        for (size_t q = 0; q < lines[k].segs.size(); ++q) g_term_tail += lines[k].segs[q].s;
    }
    g_term_lines_cache = lines;
    g_term_lines_cache_gen = g_term_lines_gen;
    g_term_lines_cache_cols = cols;
    g_term_lines_cache_rows = R;
    g_term_lines_cache_pane = pane_key;
    g_term_lines_cache_ansi_n = ansi_n;
}


// ======================= S32：回看缓冲查找（F3 / Shift+F3） =======================
// 关键字比较一律小写化：终端里大小写混排，用户不该为此纠结
static std::wstring find_lower(const std::wstring& s) {
    std::wstring o = s;
    for (auto& c : o) c = (wchar_t)towlower(c);
    return o;
}

// 一行 → 纯文本 + 每个字符所在列（CJK 占两列，不能拿字符下标当列号）
static void line_text_cols(const TermLine& ln, std::wstring* text, std::vector<int>* cols) {
    text->clear();
    cols->clear();
    int col = 0;
    for (const TermSeg& sg : ln.segs) {
        for (size_t k = 0; k < sg.s.size(); ++k) {
            text->push_back(sg.s[k]);
            cols->push_back(col);
            col += (int)wc_cols(sg.s[k]);
        }
    }
}

// 本行里所有命中 → 列区间 [first, last)，渲染按列判是否高亮
static void line_find_ranges(const TermLine& ln, const std::wstring& q,
                             std::vector<std::pair<int, int>>* out) {
    out->clear();
    if (q.empty()) return;
    std::wstring t;
    std::vector<int> cols;
    line_text_cols(ln, &t, &cols);
    std::wstring low = find_lower(t);
    size_t pos = 0;
    while ((pos = low.find(q, pos)) != std::wstring::npos) {
        size_t last = pos + q.size() - 1;
        int first_col = cols[pos];
        int last_col = cols[last] + (int)wc_cols(t[last]);
        out->push_back({first_col, last_col});
        pos += 1;   // 允许重叠命中（aaaa 里的 aa）
    }
}

static int g_find_pane_key = 0;   // S104 BUG-F：上次重建命中表时针对的窗格（0=主窗格/单窗）

static HWND find_scope_pane(HWND* out_act, int* out_key) {
    HWND act = (g_panes > 1) ? term_active_pane() : g_term;
    int key = 0;
    if (act && act != g_term) key = pane_index(act);
    if (key < 0) key = 0;
    if (out_act) *out_act = act;
    if (out_key) *out_key = key;
    return act;
}

void term_find_rebuild() {
    g.find_hits = 0;
    g.find_idx = -1;
    g.find_line = -1;
    g.find_lines.clear();
    if (g.find_q.empty()) return;
    HWND act = nullptr;
    int key = 0;
    find_scope_pane(&act, &key);
    g_find_pane_key = key;
    // 分屏窗格各有自己的 ansi 缓冲/网格尺寸，必须在该窗格上下文里建行
    PaneScope ps(act);
    int cols = g.term_cols > 0 ? g.term_cols : 80;
    int rows = g.term_rows > 0 ? g.term_rows : 24;
    if (g_panes > 1 && act && act != g_term) {
        PaneView* pv = pane_view(act);
        if (pv) {
            if (pv->grid_cols > 0) cols = pv->grid_cols;
            if (pv->grid_rows > 0) rows = pv->grid_rows;
        }
    }
    std::vector<TermLine> lines;
    term_build_lines(cols, rows, lines);
    std::wstring q = find_lower(g.find_q);
    for (size_t i = 0; i < lines.size(); ++i) {
        std::vector<std::pair<int, int>> rg;
        line_find_ranges(lines[i], q, &rg);
        if (!rg.empty()) g.find_lines.push_back((int)i);
    }
    g.find_hits = (int)g.find_lines.size();
}

int term_find_jump(int dir) {
    // 以搜索框当前文本为准，避免 EN_CHANGE 漏通知导致查的还是旧词
    if (g_search) {
        int blen = GetWindowTextLengthW(g_search);
        std::wstring nq;
        if (blen > 0) {
            nq.resize((size_t) blen + 1, L'\0');
            GetWindowTextW(g_search, &nq[0], blen + 1);
            nq.resize(wcslen(nq.c_str()));
        }
        if (nq != g.find_q) {
            g.find_q = nq; g.find_hits = 0; g.find_idx = -1; g.find_lines.clear();
        }
    }
    if (g.find_q.empty()) {
        g.note = L"查找：先在上方搜索框输入关键字";
        update_status();
        rebuild_state_json();
        return 0;
    }
    HWND act = nullptr;
    int key = 0;
    find_scope_pane(&act, &key);
    int ret = 0;
    {
        PaneScope ps(act);
        // 焦点切到另一个窗格后旧命中表属于上一个屏，必须按新屏重算
        if (key != g_find_pane_key) {
            g_find_pane_key = key;
            g.find_hits = 0; g.find_idx = -1; g.find_lines.clear();
        }
        if (g.find_hits <= 0) term_find_rebuild();
        if (g.find_hits <= 0) {
            g.note = L"查找：未找到「" + g.find_q + L"」";
            g.find_line = -1;
            term_invalidate();
        } else {
            int n = g.find_hits;
            if (g.find_idx < 0) g.find_idx = (dir >= 0) ? 0 : n - 1;
            else g.find_idx = ((g.find_idx + dir) % n + n) % n;
            g.find_line = g.find_lines[(size_t)g.find_idx];
            int cols = g.term_cols > 0 ? g.term_cols : 80;
            int rows = g.term_rows > 0 ? g.term_rows : 24;
            if (g_panes > 1 && act && act != g_term) {
                PaneView* pv = pane_view(act);
                if (pv) {
                    if (pv->grid_cols > 0) cols = pv->grid_cols;
                    if (pv->grid_rows > 0) rows = pv->grid_rows;
                }
            }
            // 重新建行只为拿本窗格自己的总行数（命中缓存通常直接返回）；
            // g.term_total_lines 是共享全局量，分屏时可能是别的窗格刷出来的
            std::vector<TermLine> all_lines;
            term_build_lines(cols, rows, all_lines);
            int total = (int)all_lines.size();
            if (total <= 0) total = g.find_line + 1;
            int off = total - rows - g.find_line + rows / 2;   // 命中行尽量放到视口中部
            if (off < 0) off = 0;
            int max_off = total - rows;
            if (max_off < 0) max_off = 0;
            if (off > max_off) off = max_off;
            if (g_panes > 1 && act && act != g_term) {
                pane_view(act)->off = off;   // 滚动偏移写在聚焦窗格自己身上
            } else {
                g.scroll_off = off;
            }
            g.find_jumps++;
            g.note = L"查找「" + g.find_q + L"」：第 " + std::to_wstring(g.find_idx + 1) + L"/" +
                     std::to_wstring(n) + L" 处（第 " + std::to_wstring(g.find_line + 1) + L" 行）";
            term_invalidate();
            ret = n;
        }
    }
    update_status();
    rebuild_state_json();
    if (ret > 0) ui_bridge_log("find jump dir=%d idx=%d/%d line=%d pane=%d", dir, g.find_idx + 1, g.find_hits, g.find_line, key);
    return ret;
}
void term_draw_body(HDC dc, int x0, int y0, int lh, int cols, int rows, int dpi, int cw) {
    std::vector<TermLine> lines;
    term_build_lines(cols, rows, lines);
    int total = (int)lines.size();
    int first = total - rows - g.scroll_off;
    if (first < 0) first = 0;
    int x_draw = x0 - g.scroll_col * (cw > 0 ? cw : 8);
    // S27：记下屏幕栅格，鼠标命中测试要用
    g_grid_first = first; g_grid_lh = lh > 0 ? lh : 1; g_grid_cw = cw > 0 ? cw : 8;
    g_grid_cols = cols; g_grid_rows = rows; g_grid_x0 = x_draw; g_grid_y0 = y0;
    int last = first + rows;
    if (last > total) last = total;
    int caret_x = -1, caret_y = -1;
    bool has_find = !g.find_q.empty();
    std::wstring fq = has_find ? find_lower(g.find_q) : std::wstring();
    int y = y0;
    // N-16：块选是矩形，空白格也必须填色。原来只在有字符的格子画高亮，
    // 行内空白/短行看着就是零散文字带，用户根本认不出选了多少列。
    bool blk = g_sel_active && g_sel_block;
    int bl1 = 0, bl2 = -1, bc1 = 0, bc2 = 0;
    if (blk) {
        bl1 = g_sel_al < g_sel_fl ? g_sel_al : g_sel_fl;
        bl2 = g_sel_al > g_sel_fl ? g_sel_al : g_sel_fl;
        bc1 = g_sel_ac < g_sel_fc ? g_sel_ac : g_sel_fc;
        bc2 = g_sel_ac > g_sel_fc ? g_sel_ac : g_sel_fc;
    }
    int cell_w = cw > 0 ? cw : 8;
    for (int i = first; i < last; ++i) {
        int x = x_draw;
        int colc = 0;   // 本行当前列（S27 选区判定用）
        std::vector<std::pair<int, int>> frg;   // S32：本行命中列区间
        if (has_find) line_find_ranges(lines[(size_t)i], fq, &frg);
        if (blk && i >= bl1 && i <= bl2 && bc2 > bc1) {
            RECT rr = {x_draw + bc1 * cell_w, y, x_draw + bc2 * cell_w, y + lh - 1};
            HBRUSH rb = CreateSolidBrush(sb3::theme::now().termSelBg);
            FillRect(dc, &rr, rb);
            DeleteObject(rb);
        }
        for (const TermSeg& s : lines[(size_t)i].segs) {
            if (s.s.empty()) continue;
            SIZE sz{};
            GetTextExtentPoint32W(dc, s.s.c_str(), (int)s.s.size(), &sz);
            if (!g_sel_active && !has_find) {
                if (s.rev) {
                    RECT rr = {x, y, x + sz.cx, y + lh - 1};
                    HBRUSH rb = CreateSolidBrush(term_resolve(s.fg));
                    FillRect(dc, &rr, rb);
                    DeleteObject(rb);
                    SetTextColor(dc, sb3::theme::now().termBg);
                } else {
                    SetTextColor(dc, term_resolve(s.fg));
                }
                TextOutW(dc, x, y, s.s.c_str(), (int)s.s.size());
                if (s.ul) {
                    HPEN up = CreatePen(PS_SOLID, 1, term_resolve(s.fg));
                    HGDIOBJ oldp = SelectObject(dc, up);
                    MoveToEx(dc, x, y + lh - MulDiv(3, dpi, 96), nullptr);
                    LineTo(dc, x + sz.cx, y + lh - MulDiv(3, dpi, 96));
                    SelectObject(dc, oldp);
                    DeleteObject(up);
                }
                x += sz.cx;
                { int wcseg = 0; for (size_t k2 = 0; k2 < s.s.size(); ++k2) wcseg += wc_cols(s.s[k2]); colc += wcseg; }
            } else {
                // 有选区：逐字符绘制，按列判是否落在选区内（CJK 占两列）
                for (size_t k = 0; k < s.s.size(); ++k) {
                    wchar_t ch = s.s[k];
                    int wcol = (int)wc_cols(ch);
                    SIZE cz{};
                    GetTextExtentPoint32W(dc, &ch, 1, &cz);
                    bool on = g_sel_active && term_sel_has(i, colc);
                    bool hit = false;
                    for (const auto& rg : frg)
                        if (colc >= rg.first && colc < rg.second) { hit = true; break; }
                    if (on) {
                        RECT rr = {x, y, x + (cz.cx > 0 ? cz.cx : (wcol * cw)), y + lh - 1};
                        HBRUSH rb = CreateSolidBrush(sb3::theme::now().termSelBg);
                        FillRect(dc, &rr, rb);
                        DeleteObject(rb);
                        SetTextColor(dc, sb3::theme::now().termSelText);
                    } else if (s.rev) {
                        RECT rr = {x, y, x + (cz.cx > 0 ? cz.cx : (wcol * cw)), y + lh - 1};
                        HBRUSH rb = CreateSolidBrush(term_resolve(s.fg));
                        FillRect(dc, &rr, rb);
                        DeleteObject(rb);
                        SetTextColor(dc, sb3::theme::now().termBg);
                    } else if (hit) {
                        bool cur = (i == g.find_line);
                        RECT rr = {x, y, x + (cz.cx > 0 ? cz.cx : (wcol * cw)), y + lh - 1};
                        HBRUSH hb = CreateSolidBrush(cur ? sb3::theme::now().findCurBg
                                                         : sb3::theme::now().findBg);
                        FillRect(dc, &rr, hb);
                        DeleteObject(hb);
                        SetTextColor(dc, cur ? sb3::theme::now().findCurText : sb3::theme::now().findText);
                    } else {
                        SetTextColor(dc, term_resolve(s.fg));
                    }
                    TextOutW(dc, x, y, &ch, 1);
                    x += (cz.cx > 0 ? cz.cx : (wcol * cw));
                    colc += wcol;
                }
            }
        }
        y += lh;
    }
    // 光标画在解析出的 (cur_line, cur_col)，不能钉在「末行行尾」——
    // 否则 ←/→ 板端已动、桌面 caret 仍卡在行尾（zk-hi3095 readline 必现）。
    if (g.scroll_off == 0 && g.cur_line >= first && g.cur_line < last) {
        caret_y = y0 + (g.cur_line - first) * lh;
        caret_x = x_draw + g.cur_col * cell_w;
    }
    if (caret_x >= 0 && (g_caret_owner ? g.caret_on : true)) {
        RECT cr = {caret_x, caret_y + MulDiv(2, dpi, 96), caret_x + MulDiv(8, dpi, 96),
                   caret_y + lh - MulDiv(2, dpi, 96)};
        if (g_caret_owner) {
            HBRUSH cb = CreateSolidBrush(sb3::theme::now().caret);
            FillRect(dc, &cr, cb);
            DeleteObject(cb);
        } else {
            // S63：非焦点窗格的光标画成静止的空心框——四个窗格同时闪一下，整片会话区
            // 看上去就在「一直闪」。真终端（Windows Terminal / iTerm）也是这么处理的。
            HBRUSH cb = CreateSolidBrush(sb3::theme::now().caret);
            FrameRect(dc, &cr, cb);
            DeleteObject(cb);
        }
    }
}

// S44：分屏窗格的正文绘制（不画会话头；回滚/栅格取本窗格自己的）
void pane_draw(HWND hwnd, HDC dc) {
    PaneView* v = pane_view(hwnd);
    int pi = pane_index(hwnd);
    if (!(g_pane_focus == hwnd)) g_caret_owner = false;   // S63：非焦点窗格不闪
    else g_caret_owner = true;
    PaneBak bak;
    pane_ctx_enter(pi, bak);   // S62：把本窗格的通道/日志换进全局上下文，画完再换回
    RECT rc;
    GetClientRect(hwnd, &rc);
    int w = rc.right, h = rc.bottom, dpi = g.dpi;
    HBRUSH body = CreateSolidBrush(sb3::theme::now().termBg);
    RECT br = {0, 0, w, h};
    FillRect(dc, &br, body);
    DeleteObject(body);
    SetBkMode(dc, TRANSPARENT);

    bool focused = (g_pane_focus == hwnd);
    // S62：分屏时每个窗格顶部留一条 15px 的通道名条——四窗格必须一眼看出谁是谁
    int title_h = (g_panes > 1) ? MulDiv(16, dpi, 96) : 0;
    if (title_h > 0) {
        RECT tr = {0, 0, w, title_h};
        HBRUSH tb = CreateSolidBrush(sb3::theme::now().termHead);
        FillRect(dc, &tr, tb);
        DeleteObject(tb);
        HPEN lp = CreatePen(PS_SOLID, 1, sb3::theme::now().line);
        HGDIOBJ olp = SelectObject(dc, lp);
        MoveToEx(dc, 0, title_h, nullptr);
        LineTo(dc, w, title_h);
        SelectObject(dc, olp);
        DeleteObject(lp);

        HFONT ft = make_font(dpi, 9, focused ? true : false);
        HGDIOBJ oft = SelectObject(dc, ft);
        int tx = MulDiv(8, dpi, 96);
        int ty = MulDiv(2, dpi, 96);
        // 在线小圆点（S102-BUG-05：设备离线时即使日志流已连上也显示灰点）
        bool dot_online = g.cur_online != 0 && chan_device_online(g.cur_chan);
        COLORREF dot = g.cur_chan.empty() ? sb3::theme::now().termDim
                        : (dot_online ? RGB(0x3C, 0xC0, 0x6A) : RGB(0x75, 0x75, 0x75));
        HBRUSH db = CreateSolidBrush(dot);
        HGDIOBJ odb = SelectObject(dc, db);
        Ellipse(dc, tx, ty + MulDiv(4, dpi, 96), tx + MulDiv(7, dpi, 96), ty + MulDiv(11, dpi, 96));
        SelectObject(dc, odb);
        DeleteObject(db);
        tx += MulDiv(12, dpi, 96);
        // S62：右侧摆出订阅方式（对齐 v3 term-bar 的 ws-badge：WS 推送 / HTTP 轮询）
        int wsup = (pi > 0) ? (v->ws_up != 0)
                            : ((wslog::open(0) && wslog::chan(0) == to_utf8(g.cur_chan)) ? 1 : 0);
        int bw = wsup ? MulDiv(26, dpi, 96) : MulDiv(40, dpi, 96);
        int bh = title_h - MulDiv(4, dpi, 96);
        RECT br2 = {w - bw - MulDiv(6, dpi, 96), MulDiv(2, dpi, 96),
                    w - MulDiv(6, dpi, 96), MulDiv(2, dpi, 96) + bh};
        SetTextColor(dc, focused ? sb3::theme::now().accent : sb3::theme::now().text);
        // 标题以本窗格通道为准（ctx 已换进来）；pi==0 与全局主会话同源。
        std::wstring label = g.cur_chan.empty() ? L"未分配通道 · 先点屏再从左侧选" : g.cur_chan;
        if (!g.cur_chan.empty() && !g.cur_type.empty()) label += L" · " + g.cur_type;
        RECT lr = {tx, ty, br2.left - MulDiv(4, dpi, 96), title_h};
        DrawTextW(dc, label.c_str(), -1, &lr,
                  DT_LEFT | DT_TOP | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
        if (!g.cur_chan.empty()) {
            COLORREF edge = wsup ? sb3::theme::now().accent : sb3::theme::now().dim;
            HPEN bp = CreatePen(PS_SOLID, 1, edge);
            HGDIOBJ obp = SelectObject(dc, bp);
            HBRUSH bb = CreateSolidBrush(sb3::theme::now().termBg);
            HGDIOBJ obb = SelectObject(dc, bb);
            RoundRect(dc, br2.left, br2.top, br2.right, br2.bottom, MulDiv(6, dpi, 96),
                      MulDiv(6, dpi, 96));
            SelectObject(dc, obb);
            DeleteObject(bb);
            SelectObject(dc, obp);
            DeleteObject(bp);
            SetTextColor(dc, edge);
            RECT t2 = br2;
            DrawTextW(dc, wsup ? L"WS" : L"轮询", -1, &t2,
                      DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX);
        }
        SelectObject(dc, oft);
        DeleteObject(ft);
    }

    HFONT fb = make_mono_font(dpi, g.term_pt, false);
    HGDIOBJ old = SelectObject(dc, fb);
    TEXTMETRICW tm{};
    GetTextMetricsW(dc, &tm);
    int lh = tm.tmHeight + MulDiv(2, dpi, 96);
    // 终端是等宽字体，列宽必须取“字符实际步进”，不能用 tm.tmAveCharWidth：
    // Consolas 的 AveCharWidth 明显小于 'M'/'0' 的步进，按它算列数会多出
    // 10~20 列，长行画到右边界就被裁掉（uname -a 这类行会直接少尾巴）。
    int cw = 0;
    {
        SIZE sz{};
        if (GetTextExtentPoint32W(dc, L"0000000000", 10, &sz) && sz.cx > 0)
            cw = (sz.cx + 5) / 10;
    }
    if (cw <= 0) cw = tm.tmMaxCharWidth > 0 ? tm.tmMaxCharWidth
                                            : (tm.tmAveCharWidth > 0 ? tm.tmAveCharWidth : MulDiv(8, dpi, 96));
    int x0 = MulDiv(6, dpi, 96);
    int y0 = title_h + MulDiv(4, dpi, 96);
    int sb = term_sb_thick();
    int avail_w = w - MulDiv(12, dpi, 96) - sb;
    int avail_h = h - y0 - MulDiv(4, dpi, 96) - sb;
    int view_cols = avail_w > cw ? avail_w / cw : 0;
    int cols = term_wrap_cols(view_cols);
    int rows = lh > 0 ? avail_h / lh : 0;
    if (view_cols < 1) view_cols = 1;
    if (cols < 1) cols = 1;
    if (rows < 1) rows = 1;
    v->view_cols = view_cols;

    int bk_off = g.scroll_off, bk_col = g.scroll_col, bk_first = g_grid_first, bk_lh = g_grid_lh,
        bk_cw = g_grid_cw, bk_cols = g_grid_cols, bk_rows = g_grid_rows, bk_x0 = g_grid_x0,
        bk_y0 = g_grid_y0, bk_sel = g_sel_active;
    g.scroll_off = v->off;
    g.scroll_col = v->col_off;
    g_grid_lh = lh;
    g_grid_cw = cw;
    g_grid_cols = cols;
    g_grid_rows = rows;
    g_grid_x0 = x0;
    g_grid_y0 = y0;
    if (!focused) g_sel_active = 0;   // 选区只画在聚焦窗格，避免别的偏移下高亮错行

    if (g.term_log.empty()) {
        SetTextColor(dc, sb3::theme::now().termDim);
        bool hint_online = g.cur_online != 0 && chan_device_online(g.cur_chan);
        const wchar_t* hint = g.cur_chan.empty()
                                  ? L"（未选中通道）"
                                  : (hint_online ? L"（等待设备输出…）" : L"（通道离线）");
        RECT lr = {x0, y0, x0 + avail_w, y0 + lh};
        DrawTextW(dc, hint, -1, &lr, DT_LEFT | DT_TOP | DT_SINGLELINE | DT_END_ELLIPSIS);
    } else {
        term_draw_body(dc, x0, y0, lh, cols, rows, dpi, cw);
    }

    v->grid_first = g_grid_first;
    v->grid_lh = lh;
    v->grid_cw = cw;
    v->grid_cols = cols;
    v->grid_rows = rows;
    v->grid_x0 = g_grid_x0;
    v->grid_y0 = y0;
    v->total = g.term_total_lines;   // S62：本窗格自己的总行数（滚动上限/命中测试用）
    v->col_off = g.scroll_col;
    term_paint_scrollbars(hwnd, dc, w, h, y0);
    if (focused) {
        g.term_rows = rows;   // /state 与 PgUp 步长跟聚焦窗格
        g.term_cols = cols;
        term_maybe_auto_sync_all();
    } else {
        g.scroll_off = bk_off;
        g.scroll_col = bk_col;
        g_grid_first = bk_first;
        g_grid_lh = bk_lh;
        g_grid_cw = bk_cw;
        g_grid_cols = bk_cols;
        g_grid_rows = bk_rows;
        g_grid_x0 = bk_x0;
        g_grid_y0 = bk_y0;
        g_sel_active = bk_sel;
    }
    // 聚焦指示：1px 边框（强调色），其余用分隔线色；必须换掉 DC 默认白刷，否则会把正文涂白
    HPEN pen = CreatePen(PS_SOLID, 1, focused ? sb3::theme::now().accent : sb3::theme::now().line);
    HGDIOBJ op = SelectObject(dc, pen);
    HGDIOBJ ob = SelectObject(dc, GetStockObject(NULL_BRUSH));
    Rectangle(dc, 0, 0, w, h);
    SelectObject(dc, ob);
    SelectObject(dc, op);
    DeleteObject(pen);
    SelectObject(dc, old);
    DeleteObject(fb);
    pane_ctx_leave(pi, bak);   // S62：把全局上下文还原成 pane0 的
}

void term_paint(HWND hwnd, HDC dc) {
    if (hwnd != g_term) {   // 分屏窗格走独立路径（不画会话头）
        pane_draw(hwnd, dc);
        return;
    }
    g_caret_owner = true;   // 单窗格 / 会话头那条永远算焦点
    RECT rc;
    GetClientRect(hwnd, &rc);
    int w = rc.right, h = rc.bottom;
    int dpi = g.dpi;
    int head_h = term_head_h(w);

    // L-56：分屏时容器只画会话头。整客户区 FillRect 再 BitBlt 会盖住子窗格
    // （WS_CLIPCHILDREN 对内存位图整窗拷贝不可靠）。
    if (g_panes > 1) {
        HBRUSH body = CreateSolidBrush(sb3::theme::now().termBg);
        RECT br = {0, 0, w, head_h > 0 ? head_h : h};
        FillRect(dc, &br, body);
        DeleteObject(body);
    } else {
        HBRUSH body = CreateSolidBrush(sb3::theme::now().termBg);
        RECT br = {0, 0, w, h};
        FillRect(dc, &br, body);
        DeleteObject(body);
    }
    HBRUSH head = CreateSolidBrush(sb3::theme::now().termHead);
    RECT hr = {0, 0, w, head_h};
    FillRect(dc, &hr, head);
    DeleteObject(head);

    SetBkMode(dc, TRANSPARENT);
    // 先算正文栅格（列数/行数），会话头要显示真实尺寸，不能拿估算值
    HFONT fb = make_mono_font(dpi, g.term_pt, false);
    HGDIOBJ old = SelectObject(dc, fb);
    TEXTMETRICW tm{};
    GetTextMetricsW(dc, &tm);
    int lh = tm.tmHeight + MulDiv(2, dpi, 96);
    // 终端是等宽字体，列宽必须取“字符实际步进”，不能用 tm.tmAveCharWidth：
    // Consolas 的 AveCharWidth 明显小于 'M'/'0' 的步进，按它算列数会多出
    // 10~20 列，长行画到右边界就被裁掉（uname -a 这类行会直接少尾巴）。
    int cw = 0;
    {
        SIZE sz{};
        if (GetTextExtentPoint32W(dc, L"0000000000", 10, &sz) && sz.cx > 0)
            cw = (sz.cx + 5) / 10;
    }
    if (cw <= 0) cw = tm.tmMaxCharWidth > 0 ? tm.tmMaxCharWidth
                                            : (tm.tmAveCharWidth > 0 ? tm.tmAveCharWidth : MulDiv(8, dpi, 96));
    int x0 = MulDiv(8, dpi, 96);
    int y0 = head_h + MulDiv(6, dpi, 96);
    int sb = term_sb_thick();
    int avail_w = w - MulDiv(16, dpi, 96) - ((g_panes > 1) ? 0 : sb);
    int view_cols = avail_w > cw ? avail_w / cw : 0;
    int cols = term_wrap_cols(view_cols);
    if (view_cols < 1) view_cols = 1;
    g_term_view_cols = view_cols;
    int body_h = h - y0 - MulDiv(6, dpi, 96) - ((g_panes > 1) ? 0 : sb);
    int rows = lh > 0 ? body_h / lh : 0;
    if (g_panes > 1) {
        // 分屏时容器只剩会话头：尺寸取聚焦窗格的真值（第一次帧前用容器估值兜底）
        HWND act = term_active_pane();
        PaneView* pv = (act && act != hwnd) ? pane_view(act) : nullptr;
        if (pv && pv->grid_rows > 0) {
            rows = pv->grid_rows;
            cols = pv->grid_cols;
        }
    }
    g.term_rows = rows;
    g.term_cols = cols;   // S30：行宽真值，给 /state 做越界断言
    if (g_panes <= 1) term_maybe_auto_sync_all();

    // 会话头（v3 口径）：通道名 · 尺寸 · 回看 · 在线状态
    HFONT fh = make_font(dpi, 9, false);
    SelectObject(dc, fh);
    // S60c：「默认（系统）」主题的会话头条带是系统浅灰，文字得用深色，
    //       否则浅底上写浅灰字（其它 10 套仍是终端色系，保持原样）
    SetTextColor(dc, sb3::theme::now().native ? sb3::theme::now().text
                                              : sb3::theme::now().termText);
    wchar_t b[256];
    if (g.cur_chan.empty()) {
        std::swprintf(b, 256, L"term · 未连接 · 按键 %d · 暂存 %d 字", g.term_keys,
                      (int)g.term_text.size());
    } else {
        // S63c：通道名和「在线/离线」状态栏已经有（当前：xxx / 通道 N · 在线 M），
        //       头部不再复述，只留尺寸 + 回滚位置；行尾等信息已进通道右键菜单。
        std::wstring scroll_tag;
        if (g.scroll_off > 0) scroll_tag = L" · 回滚 " + std::to_wstring(g.scroll_off);
        // 分屏时主终端不参与分栏（各格尺寸由窗格标题条自报），这里说清「几窗格」就够了，
        // 免得写成 term · 0x24 这种没意义的主终端残留尺寸。
        if (g_panes > 1)
            std::swprintf(b, 256, L"term · %d 窗格%ls", g_panes, scroll_tag.c_str());
        else
            std::swprintf(b, 256, L"term · %dx%d%ls", cols, rows, scroll_tag.c_str());
    }
    // S56：标题让位宽度由 layout() 真算（板卡按钮 + 同行控件），不再写死 242；
    // 窄窗时仍保留省略号收尾，绝不把文字切一半。
    int head_right = MulDiv(8, dpi, 96);
    if (w > MulDiv(300, dpi, 96) && g_head_reserve > 0)
        head_right = g_head_reserve + MulDiv(4, dpi, 96);
    RECT tr = {x0, 0, w - head_right, MulDiv(28, dpi, 96)};   // S56：标题只占第一行
    DrawTextW(dc, b, -1, &tr, DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS);
    DeleteObject(fh);
    SelectObject(dc, fb);

    // 正文字体：Consolas 11pt（v3 等价 15px）
    SetTextColor(dc, sb3::theme::now().termText);

    if (g_panes > 1) {
        // 分屏：正文交给下面 n 个子窗格（容器只负责会话头与分隔底色）
        SelectObject(dc, old);
        DeleteObject(fb);
        return;
    }

    if (g.term_log.empty()) {
        bool empty_online = g.cur_online != 0 && chan_device_online(g.cur_chan);
        std::wstring hint = g.cur_chan.empty()
                                ? L"（未连接通道。选中左侧通道后，按键直接发往设备，回显由设备返回）"
                                : (empty_online ? L"（已绑定，等待设备输出…）"
                                                : L"（通道离线，无法收发）");
        SetTextColor(dc, sb3::theme::now().termDim);
        RECT lr = {x0, y0, x0 + avail_w, y0 + lh};
        DrawTextW(dc, hint.c_str(), -1, &lr, DT_LEFT | DT_TOP | DT_SINGLELINE | DT_END_ELLIPSIS);
    } else {
        // S21：ANSI 彩色 + 折行 + 回滚偏移，全在 term_draw_body 里
        term_draw_body(dc, x0, y0, lh, cols, rows, dpi, cw);
    }
    term_paint_scrollbars(hwnd, dc, w, h, y0);
    SelectObject(dc, old);
    DeleteObject(fb);
}

/* Shift 判定：注入/异步队列下 GetKeyState(VK_SHIFT) 可能仍为 0。 */
int term_shift_held(void) {
    return ((GetAsyncKeyState(VK_SHIFT) | GetAsyncKeyState(VK_LSHIFT) |
             GetAsyncKeyState(VK_RSHIFT) | GetKeyState(VK_SHIFT) |
             GetKeyState(VK_LSHIFT) | GetKeyState(VK_RSHIFT)) & 0x8000) != 0;
}

void term_key(int vk) {
    switch (vk) {
        case VK_RETURN: term_send(term_enter_bytes(), vk, L"Enter"); break;
        case VK_BACK: term_send(std::string(1, '\x7f'), vk, L"Backspace"); break;
        case VK_TAB: term_send(std::string(1, '\t'), vk, L"Tab"); break;
        case VK_ESCAPE: term_send(std::string(1, '\x1b'), vk, L"Esc"); break;
        case VK_UP: term_send(std::string("\x1b[A"), vk, L"↑"); break;
        case VK_DOWN: term_send(std::string("\x1b[B"), vk, L"↓"); break;
        case VK_RIGHT: term_send(std::string("\x1b[C"), vk, L"→"); break;
        case VK_LEFT: term_send(std::string("\x1b[D"), vk, L"←"); break;
        case VK_HOME: term_send(std::string("\x1b[H"), vk, L"Home"); break;
        case VK_END: term_send(std::string("\x1b[F"), vk, L"End"); break;
        case VK_DELETE: term_send(std::string("\x1b[3~"), vk, L"Delete"); break;
        case VK_INSERT: term_send(std::string("\x1b[2~"), vk, L"Insert"); break;
        case VK_PRIOR: term_send(std::string("\x1b[5~"), vk, L"PgUp"); break;
        case VK_NEXT: term_send(std::string("\x1b[6~"), vk, L"PgDn"); break;
        default: g.last_vk = vk; break;   // 修饰键等不发送，只记录
    }
    term_invalidate();
}

// 按键应落到的窗格：逻辑焦点屏优先（点屏后 SetFocus 偶发粘在旧屏时不能按 hwnd 发）。
HWND term_key_target(HWND hwnd) {
    if (g_panes > 1 && g_pane_focus && IsWindowVisible(g_pane_focus) && pane_index(hwnd) >= 0)
        return g_pane_focus;
    return hwnd;
}

// S63：切换焦点窗格时把「旧焦点 + 新焦点」各刷一次——光标实心/空心的区别要立刻反映，
// 否则旧窗格会残留一个实心块，新窗格要等到下次输出才更新。
void pane_focus_to(HWND h) {
    if (g_panes <= 1 || !h) return;
    if (h == g_term) {
        // 点回主窗格：焦点窗格为空；选中行异步还给主会话，不在鼠标消息里重入列表通知。
        g_pane_focus = nullptr;
        if (g_main) PostMessageW(g_main, kMsgPaneSelRestore, 0, 0);
        actbar_show_for_focus();
        return;
    }
    if (g_pane_focus == h) {
        // 重复点当前屏：也重新同步左栏，但用 Post，避开 TSF 回调重入。
        if (g_main) PostMessageW(g_main, kMsgPaneSelRestore, 0, 0);
        actbar_show_for_focus();
        return;
    }
    HWND oldf = g_pane_focus;
    g_pane_focus = h;
    if (oldf && IsWindow(oldf) && IsWindowVisible(oldf)) InvalidateRect(oldf, nullptr, FALSE);
    InvalidateRect(h, nullptr, FALSE);
    // S90：左栏对齐一律 Post，鼠标/激活路径里同步改 ListView 会和百度 TSF 重入。
    if (g_main) PostMessageW(g_main, kMsgPaneSelRestore, 0, 0);
    actbar_show_for_focus();      // S75：顶部动作按钮跟着聚焦屏的通道换
}

LRESULT CALLBACK term_proc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_CHAR || msg == WM_KEYDOWN || msg == WM_COMMAND || msg == WM_CONTEXTMENU)
        s40_trace("term msg=0x%04X wp=%lu", msg, (unsigned long)wp);
    switch (msg) {
        case WM_GETDLGCODE:
            return DLGC_WANTALLKEYS | DLGC_WANTCHARS | DLGC_WANTARROWS | DLGC_WANTTAB;
        case WM_MOUSEACTIVATE:
            // S90：允许本窗格接收点击并激活；焦点/pane_focus 留给随后的
            // WM_LBUTTONDOWN / WM_SETFOCUS，避免在激活回调里同步改 ListView。
            return MA_ACTIVATE;
        case WM_SETFOCUS: {
            // S44：记住哪个窗格拿焦点（分屏时滚动/选区/边框都跟它）
            HWND oldf = g_pane_focus;
            g_pane_focus = (hwnd != g_term && g_panes > 1) ? hwnd : nullptr;
            // S91：切焦点只换编码；字号全局不回弹
            if (g_panes > 1 && hwnd != g_term) chan_pref_apply(pane_view(hwnd)->chan);
            else chan_pref_apply(g.cur_chan);
            // S90：左栏选中同步必须 Post，避免在 SetFocus/TSF 回调里同步改 ListView 重入。
            if (g_panes > 1 && g_main) PostMessageW(g_main, kMsgPaneSelRestore, 0, 0);
            actbar_show_for_focus();   // S75：点击/焦点进入哪个窗格，顶部就显示哪个通道的按钮
            term_auto_sync_force();    // 网页可能改过 PTY，获焦时按当前网格重发
            // S91：只刷旧/新焦点边框，禁止 term_invalidate 四格+下拉一起闪
            if (oldf && oldf != hwnd && IsWindow(oldf) && IsWindowVisible(oldf))
                InvalidateRect(oldf, nullptr, FALSE);
            InvalidateRect(hwnd, nullptr, FALSE);
            rebuild_state_json();
            return 0;
        }
        case WM_IME_CHAR: {
            // S90：兜底。终端窗格已经禁用 IME 上下文，正常不会再走这里；
            // 但某些输入法/远程桌面仍会把字符以 WM_IME_CHAR 送进来，不能静默丢掉。
            if (wp >= 32 && wp != 127) {
                HWND target = term_key_target(hwnd);
                PaneScope ps(target);
                term_view_reset_off();
                std::wstring one(1, (wchar_t)wp);
                term_send(to_utf8(one), 0, one);
                InvalidateRect(target, nullptr, FALSE);
                rebuild_state_json();
            }
            return 0;
        }
        case WM_CHAR: {
            {
                // S89：状态 JSON 必须在 PaneScope 退出后再生成，否则 /state 里的
                // cur_chan/cur_online/pane_chans 会短暂显示正在输入的那个窗格，
                // 自动化读到的就是“主会话切到了 ok3568”这种假象。
                // S92：点屏后若 SetFocus 没粘住，键仍进旧窗格——按 g_pane_focus 进上下文，
                // 否则 pending 槽是屏2、chan 却是屏1，flush 直接丢键（表现为无法输入）。
                HWND target = term_key_target(hwnd);
                PaneScope ps(target);
                // S21：一旦开始输入就回到贴底，避免「看着历史、字打到看不见的地方」
                term_view_reset_off();
                if (wp == 13 || wp == 10) {
                    term_send(term_enter_bytes(), VK_RETURN, L"Enter");
                } else if (wp == 8) {
                    term_send(std::string(1, '\x7f'), VK_BACK, L"Backspace");
                } else if (wp == 9) {
                    term_send(std::string(1, '\t'), VK_TAB, L"Tab");
                } else if (wp >= 32 && wp != 127) {
                    std::wstring one(1, (wchar_t)wp);
                    term_send(to_utf8(one), 0, one);
                }
            }
            HWND inv = term_key_target(hwnd);
            InvalidateRect(inv, nullptr, FALSE);
            rebuild_state_json();
            return 0;
        }
        case WM_SYSKEYDOWN: {
            // L-23：Alt+Enter 切换左右双窗格（关于窗宣称）
            // 其它 Alt+字母必须落到 DefWindowProc，否则菜单助记符（Alt+F 等）失效
            if (wp == VK_RETURN && (GetKeyState(VK_MENU) & 0x8000) && g_main) {
                PostMessageW(g_main, WM_COMMAND, MAKEWPARAM(CMD_VIEW_SPLIT_2_LR, 0), 0);
                return 0;
            }
            break;
        }
        case WM_KEYDOWN: {
            HWND target = term_key_target(hwnd);
            if ((wp == 'V') && (GetKeyState(VK_CONTROL) & 0x8000) &&
                (GetKeyState(VK_SHIFT) & 0x8000)) {
                term_paste(target);
                return 0;
            }
            PaneScope ps(target);
            // L-23：工具栏/关于窗宣称的快捷键（焦点常在终端，需在此拦截）
            if (wp == VK_F5 && g_main) {
                PostMessageW(g_main, WM_COMMAND, MAKEWPARAM(CMD_VIEW_REFRESH, 0), 0);
                return 0;
            }
            if (wp == VK_F3) {
                term_find_jump((GetKeyState(VK_SHIFT) & 0x8000) ? -1 : 1);
                return 0;
            }
            if ((GetKeyState(VK_CONTROL) & 0x8000)) {
                if (wp == 'B' && !(GetKeyState(VK_SHIFT) & 0x8000) && g_main) {
                    // 与宣称一致：收起左栏（占用终端 STX；需要 0x02 请用菜单发按键）
                    PostMessageW(g_main, WM_COMMAND, MAKEWPARAM(IDC_TB_COLLAPSE_LEFT, 0), 0);
                    return 0;
                }
                if (wp == 'F') {
                    if (GetKeyState(VK_SHIFT) & 0x8000) {
                        if (g_main) PostMessageW(g_main, WM_COMMAND, MAKEWPARAM(CMD_VIEW_FULLSCREEN, 0), 0);
                    } else if (g_search) {
                        SetFocus(g_search);
                        SendMessageW(g_search, EM_SETSEL, 0, -1);
                        g.note = L"查找：在搜索框输入关键字后按 F3 跳转（Shift+F3 上一个）";
                        update_status();
                        rebuild_state_json();
                    }
                    return 0;
                }
            }
            // 对齐网页版 dashboard.html 的 xterm 处理：
            //   普通 Ctrl+C 始终发送 0x03（中断），不因是否有选区而改变；
            //   Ctrl+Shift+C 仅在存在选区时复制；
            //   Ctrl+Shift+V 粘贴。
            // 复制/粘贴也可以走终端右键菜单，和网页版一致。
            if ((wp == 'C') && (GetKeyState(VK_CONTROL) & 0x8000)) {
                if (GetKeyState(VK_SHIFT) & 0x8000) {
                    if (g_sel_active && g_sel_chars > 0) term_copy_selection(target);
                    return 0;
                }
                term_send(std::string(1, '\x03'), 0, L"Ctrl+C");
                rebuild_state_json();
                return 0;
            }
            // 未占用 Ctrl+字母：WM_CHAR 对 <32 一律忽略，故在 KEYDOWN 下发 0x01–0x1A。
            // Ctrl+B/C/F 已在上面 return；Ctrl+H/I/J/M 的 CHAR 已按 Backspace/Tab/Enter 转发，这里不再发。
            if ((GetKeyState(VK_CONTROL) & 0x8000) &&
                !(GetKeyState(VK_SHIFT) & 0x8000) &&
                !(GetKeyState(VK_MENU) & 0x8000) &&
                wp >= 'A' && wp <= 'Z' &&
                wp != 'H' && wp != 'I' && wp != 'J' && wp != 'M') {
                wchar_t what[8] = {L'C', L't', L'r', L'l', L'+', (wchar_t)wp, 0};
                term_send(std::string(1, (char)(wp - 'A' + 1)), 0, what);
                rebuild_state_json();
                return 0;
            }
            // 文本键与 Enter/Backspace/Tab 都由 WM_CHAR 处理；Esc 与方向键无可靠 CHAR 载荷，这里发。
            // 否则真实键盘会 KEYDOWN + CHAR 各发一次（实测重复发送）
            // PgUp/PgDn：无 Shift 发给远端（less 等）；Shift 才本地回滚。滚轮仍本地滚。
            int rows = (g_panes > 1 && target != g_term) ? pane_view(target)->grid_rows : g.term_rows;
            if (wp == VK_PRIOR || wp == VK_NEXT) {
                if (term_shift_held()) {
                    if (wp == VK_PRIOR) term_scroll_by(rows > 0 ? rows - 1 : 1);
                    else term_scroll_by(rows > 0 ? -(rows - 1) : -1);
                } else {
                    if (g.scroll_off) { term_view_reset_off(); InvalidateRect(target, nullptr, FALSE); }
                    term_key((int)wp);
                    rebuild_state_json();
                }
                return 0;
            }
            if (wp == VK_UP || wp == VK_DOWN || wp == VK_LEFT || wp == VK_RIGHT ||
                wp == VK_HOME || wp == VK_END || wp == VK_DELETE || wp == VK_INSERT ||
                wp == VK_ESCAPE) {
                if (g.scroll_off) { term_view_reset_off(); InvalidateRect(target, nullptr, FALSE); }
                term_key((int)wp);
                rebuild_state_json();
            }
            return 0;
        }
        case WM_MOUSEWHEEL: {
            int rows0 = g.term_rows;
            if (hwnd != g_term) {
                // S91：已在本屏就别再 pane_focus_to（会 Post 左栏同步/刷顶栏，滚一下全窗闪）
                if (g_pane_focus != hwnd) {
                    pane_focus_to(hwnd);
                    SetFocus(hwnd);
                }
                pane_grid_apply(hwnd);
                rows0 = pane_view(hwnd)->grid_rows;
            }
            int delta = GET_WHEEL_DELTA_WPARAM(wp);
            if (delta == 0) return 0;
            // Ctrl+滚轮改字号；Shift+滚轮横滚；否则滚回看缓冲。
            if ((GET_KEYSTATE_WPARAM(wp) & MK_CONTROL) ||
                (GetKeyState(VK_CONTROL) & 0x8000)) {
                term_font_step(delta > 0 ? 1 : -1);
                return 0;
            }
            if ((GET_KEYSTATE_WPARAM(wp) & MK_SHIFT) ||
                (GetKeyState(VK_SHIFT) & 0x8000)) {
                term_scroll_col_by(delta > 0 ? -4 : 4);
                return 0;
            }
            int step = rows0 > 0 ? (rows0 / 3 > 0 ? rows0 / 3 : 1) : 3;
            term_scroll_by(delta > 0 ? step : -step);
            return 0;
        }
        case WM_LBUTTONDOWN: {
            SetFocus(hwnd);
            int mx = (int)(short)LOWORD(lp), my = (int)(short)HIWORD(lp);
            if (g_panes > 1 && hwnd != g_term) {
                if (g_pane_focus != hwnd) pane_focus_to(hwnd);
                if (GetFocus() != hwnd && g_main) {
                    int pi = pane_index(hwnd);
                    if (pi >= 0) PostMessageW(g_main, kMsgPaneFocusOwner, (WPARAM)pi, 0);
                }
                if (my < MulDiv(16, g.dpi, 96)) return 0;   // 标题条只选屏
            }
            if (term_sb_on_down(hwnd, mx, my)) return 0;
            PaneScope ps(hwnd, true);   // S62：命中/选区都用本窗格日志与栅格
            if (g.term_log.empty()) return 0;
            int l = 0, cc = 0;
            term_sel_hit(mx, my, &l, &cc);
            g_sel_al = l; g_sel_ac = cc; g_sel_fl = l; g_sel_fc = cc;
            g_sel_block = ((GetKeyState(VK_MENU) & 0x8000) || g_sel_block_next) ? 1 : 0;
            g_sel_block_next = 0;
            g_sel_active = 1;
            g_sel_pane = hwnd;
            g_sel_lines = 0; g_sel_chars = 0;
            SetCapture(hwnd);
            InvalidateRect(hwnd, nullptr, FALSE);
            rebuild_state_json();
            return 0;
        }
        case WM_MOUSEMOVE: {
            int mx = (int)(short)LOWORD(lp), my = (int)(short)HIWORD(lp);
            if (term_sb_on_move(hwnd, mx, my)) return 0;
            if (g_sel_active && GetCapture() == hwnd) {
                PaneScope ps(hwnd, true);
                int l = 0, cc = 0;
                term_sel_hit(mx, my, &l, &cc);
                if (l != g_sel_fl || cc != g_sel_fc) {
                    g_sel_fl = l; g_sel_fc = cc;
                    g_sel_drags++;
                    InvalidateRect(hwnd, nullptr, FALSE);
                    rebuild_state_json();
                }
            }
            return 0;
        }
        case WM_CAPTURECHANGED:
            if (g_sb_drag && (HWND)lp != hwnd) term_sb_on_up();
            return 0;
        case WM_LBUTTONUP:
            if (g_sb_drag) {
                term_sb_on_up();
                return 0;
            }
            if (GetCapture() == hwnd) ReleaseCapture();
            if (g_sel_active) {
                term_sel_refresh_metrics();
                rebuild_state_json();
            }
            return 0;
        case WM_LBUTTONDBLCLK: {   // 双击选整行
            PaneScope ps(hwnd, true);
            if (g.term_log.empty()) return 0;
            int l = 0, cc = 0;
            (void)cc;
            int yl = (int)(short)HIWORD(lp);
            term_sel_hit((int)(short)LOWORD(lp), yl, &l, &cc);
            g_sel_al = l; g_sel_ac = 0;
            g_sel_fl = l; g_sel_fc = g_grid_cols > 0 ? g_grid_cols : 80;
            g_sel_block = 0;
            g_sel_active = 1;
            g_sel_pane = hwnd;
            g_sel_drags++;
            term_sel_refresh_metrics();
            InvalidateRect(hwnd, nullptr, FALSE);
            rebuild_state_json();
            return 0;
        }
        case WM_CONTEXTMENU:
            term_popup_menu(hwnd);
            return 0;
        case WM_COMMAND: {
            // S21：终端右键菜单的命令在本窗就地执行，其余（S20 开关面）再冒泡给主窗口
            UINT id = LOWORD(wp);
            if (id == kTermCmdCopy) { term_copy_selection(hwnd); return 0; }
            if (id == kTermCmdPaste) { term_paste(hwnd); return 0; }
            if (id == kTermCmdClear) {
                if (GetParent(hwnd)) SendMessageW(GetParent(hwnd), WM_COMMAND,
                                                  MAKEWPARAM(IDC_TB_CLEAR, 0), (LPARAM)hwnd);
                return 0;
            }
            if (id == kTermCmdFontUp) { term_font_step(1); return 0; }
            if (id == kTermCmdFontDown) { term_font_step(-1); return 0; }
            if (id == kTermCmdFontReset) { term_font_step(11 - g.term_pt); return 0; }
            if (id == kTermCmdSave) { term_save_buffer(hwnd); return 0; }
            if (id == kTermCmdBlock) {
                g_sel_block_next = g_sel_block_next ? 0 : 1;
                g.note = g_sel_block_next ? L"块选模式已开：下一次拖拽按矩形选" : L"块选模式已关";
                update_status();
                rebuild_state_json();
                return 0;
            }
            // S20：开关面的子窗口挂在终端上，通知冒泡到这里 → 交给主窗口统一分派
            if (GetParent(hwnd)) {
                SendMessageW(GetParent(hwnd), WM_COMMAND, wp, lp);
                return 0;
            }
            return 0;
        }
        case WM_ERASEBKGND:
            return 1;
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(hwnd, &ps);
            // S52：整屏画到内存位图再一次性 BitBlt —— 原先直接画屏，日志 500ms 一刷
            // 就会把整块终端先填底色再逐行写字，肉眼看就是「老是闪」。
            RECT rc{};
            GetClientRect(hwnd, &rc);
            int w = rc.right, h = rc.bottom;
            if (w > 0 && h > 0) {
                // L-56：分屏容器只 blit 会话头高度，并 ExcludeClipRect 子窗格，
                // 避免整客户区 BitBlt 盖住已正确布局的 pane。
                int blit_h = h;
                if (hwnd == g_term && g_panes > 1) {
                    blit_h = term_head_h(w);
                    if (blit_h < 1) blit_h = 1;
                    if (blit_h > h) blit_h = h;
                    for (int i = 0; i < g_panes && i < 4; ++i) {
                        if (!g_pane[i] || !IsWindowVisible(g_pane[i])) continue;
                        RECT pr{};
                        GetWindowRect(g_pane[i], &pr);
                        POINT tl{pr.left, pr.top}, br{pr.right, pr.bottom};
                        ScreenToClient(hwnd, &tl);
                        ScreenToClient(hwnd, &br);
                        ExcludeClipRect(dc, tl.x, tl.y, br.x, br.y);
                    }
                }
                HDC mem = CreateCompatibleDC(dc);
                HBITMAP bmp = CreateCompatibleBitmap(dc, w, blit_h);
                if (mem && bmp) {
                    HGDIOBJ old = SelectObject(mem, bmp);
                    term_paint(hwnd, mem);
                    BitBlt(dc, 0, 0, w, blit_h, mem, 0, 0, SRCCOPY);
                    SelectObject(mem, old);
                    DeleteObject(bmp);
                    DeleteDC(mem);
                } else {
                    if (bmp) DeleteObject(bmp);
                    if (mem) DeleteDC(mem);
                    term_paint(hwnd, dc);
                }
                // 分屏缝隙：子窗格已 Exclude，只把未被盖住的正文区刷底色
                if (hwnd == g_term && g_panes > 1 && blit_h < h) {
                    HBRUSH body = CreateSolidBrush(sb3::theme::now().termBg);
                    RECT gap{0, blit_h, w, h};
                    FillRect(dc, &gap, body);
                    DeleteObject(body);
                }
            }
            EndPaint(hwnd, &ps);
            return 0;
        }
        case WM_PRINTCLIENT: {
            HDC dc = (HDC)wp;
            term_paint(hwnd, dc);
            return 0;
        }
        case WM_DESTROY: {
            // PaneView 是挂在窗口属性上的堆对象；属性会随窗口销毁，指针本身不会，
            // 这里显式收掉，避免每次重建分屏都漏一份缓冲。
            for (int i = 0; i < 4; ++i)
                if (g_pane[i] == hwnd) g_pane[i] = nullptr;
            PaneView* v = (PaneView*)RemovePropW(hwnd, L"SBPaneView");
            delete v;
            return 0;
        }
        default:
            break;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}

