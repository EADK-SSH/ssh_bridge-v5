// term_render.cpp — GDI 自绘：把 AnsiScreen 的网格画成一屏像素。
// 要点：整屏先铺底色；同色同属性的连续 ASCII 合并成一次 ExtTextOut（省 GDI 调用）；
// 宽字符单格画并裁剪到两格宽；下划线 1px 补画；光标反显（焦点在窗口时）。
//
// TermFrameCache：行级脏区。每帧对每行算 FNV-1a 指纹，只重画变了或含光标的行；
// 如果检测到整屏上滚一行，直接按像素 memmove，只重画末行——终端稳态最常见的变化。

#include "render/term_render.h"

#include <algorithm>
#include <cstdint>
#include <cstring>
#include <string>
#include <vector>

namespace sb3 {
namespace ui {

namespace {

const int kMaxFontPx = 72;

HFONT make_font(const wchar_t* face, int px, bool bold, bool fixed) {
    if (px < 1) px = 1;
    if (px > kMaxFontPx) px = kMaxFontPx;
    LOGFONTW lf{};
    lf.lfHeight = -px;
    lf.lfWeight = bold ? FW_BOLD : FW_NORMAL;
    lf.lfCharSet = DEFAULT_CHARSET;
    lf.lfQuality = CLEARTYPE_QUALITY;
    lf.lfPitchAndFamily = static_cast<BYTE>((fixed ? FIXED_PITCH : VARIABLE_PITCH) | FF_DONTCARE);
    lf.lfOutPrecision = OUT_TT_PRECIS;
    lf.lfClipPrecision = CLIP_DEFAULT_PRECIS;
    wcsncpy(lf.lfFaceName, face, LF_FACESIZE - 1);
    return CreateFontIndirectW(&lf);
}

COLORREF rgb_of(std::uint32_t c) {
    return RGB(static_cast<BYTE>((c >> 16) & 0xFF), static_cast<BYTE>((c >> 8) & 0xFF),
               static_cast<BYTE>(c & 0xFF));
}

COLORREF brighten(COLORREF c, int add) {
    int r = GetRValue(c) + add;
    int g = GetGValue(c) + add;
    int b = GetBValue(c) + add;
    if (r > 255) r = 255;
    if (g > 255) g = 255;
    if (b > 255) b = 255;
    return RGB(static_cast<BYTE>(r), static_cast<BYTE>(g), static_cast<BYTE>(b));
}

// 一个码位 → UTF-16（BMP 直出，增补平面拆代理对）
int to_utf16(char32_t cp, wchar_t* out) {
    if (cp < 0x10000) {
        out[0] = static_cast<wchar_t>(cp);
        return 1;
    }
    char32_t v = cp - 0x10000;
    out[0] = static_cast<wchar_t>(0xD800 + (v >> 10));
    out[1] = static_cast<wchar_t>(0xDC00 + (v & 0x3FF));
    return 2;
}

std::uint64_t hash_row(const term::Line& line, int cols) {
    std::uint64_t h = 1469598103934665603ull;
    auto mix = [&h](std::uint64_t v) {
        h ^= v + 0x9E3779B97F4A7C15ull + (h << 6) + (h >> 2);
        h *= 1099511628211ull;
    };
    int n = std::min(cols, static_cast<int>(line.cells.size()));
    for (int i = 0; i < n; ++i) {
        const term::Cell& c = line.cells[static_cast<std::size_t>(i)];
        mix(static_cast<std::uint64_t>(c.ch));
        mix(static_cast<std::uint64_t>(c.fg & term::kColorMask));
        mix(static_cast<std::uint64_t>(c.bg & term::kColorMask));
        mix(static_cast<std::uint64_t>(c.attr) | (c.wide_cont ? 0x100u : 0u));
    }
    mix(static_cast<std::uint64_t>(line.wrapped ? 1u : 0u));
    mix(static_cast<std::uint64_t>(n));
    return h;
}

}  // namespace

TermRenderer::~TermRenderer() { shutdown(); }

void TermRenderer::shutdown() {
    if (font_ascii_) DeleteObject(font_ascii_);
    if (font_ascii_bold_) DeleteObject(font_ascii_bold_);
    if (font_wide_) DeleteObject(font_wide_);
    if (font_wide_bold_) DeleteObject(font_wide_bold_);
    font_ascii_ = font_ascii_bold_ = font_wide_ = font_wide_bold_ = nullptr;
}

bool TermRenderer::init(int font_px, HWND hwnd) {
    shutdown();
    font_px_ = std::max(8, std::min(font_px, kMaxFontPx));

    HDC screen = hwnd ? GetDC(hwnd) : nullptr;
    HDC dc = screen ? CreateCompatibleDC(screen) : CreateCompatibleDC(nullptr);
    HBITMAP tmp = nullptr;
    if (dc) {
        tmp = CreateCompatibleBitmap(dc, 8, 8);
        if (tmp) SelectObject(dc, tmp);
    }

    font_ascii_ = make_font(L"Consolas", font_px_, false, true);
    font_ascii_bold_ = make_font(L"Consolas", font_px_, true, true);
    font_wide_ = make_font(L"Microsoft YaHei", font_px_, false, false);
    font_wide_bold_ = make_font(L"Microsoft YaHei", font_px_, true, false);

    cell_w_ = font_px_ / 2;
    cell_h_ = font_px_;
    if (dc && font_ascii_) {
        HGDIOBJ old = SelectObject(dc, font_ascii_);
        TEXTMETRICW tm{};
        if (GetTextMetricsW(dc, &tm)) {
            if (tm.tmHeight > 0) cell_h_ = tm.tmHeight;
            if (tm.tmAveCharWidth > 0) cell_w_ = tm.tmAveCharWidth;
        }
        SelectObject(dc, old);
    }

    if (dc) {
        if (tmp) {
            SelectObject(dc, GetStockObject(SYSTEM_FONT));
            DeleteObject(tmp);
        }
        DeleteDC(dc);
    }
    if (screen) ReleaseDC(hwnd, screen);

    bool ok = font_ascii_ && font_ascii_bold_ && font_wide_ && font_wide_bold_ && cell_w_ > 0 &&
              cell_h_ > 0;
    if (!ok) shutdown();
    return ok;
}

RenderMetric TermRenderer::fit(int width_px, int height_px) const {
    RenderMetric m;
    if (cell_w_ <= 0 || cell_h_ <= 0) return m;
    m.cols = std::max(1, width_px / cell_w_);
    m.rows = std::max(1, height_px / cell_h_);
    return m;
}

int TermRenderer::paint(HDC dc, const RECT& area, const term::AnsiScreen& screen, bool focused,
                        int row_begin, int row_end, int grid_rows) const {
    if (!dc || !font_ascii_) return 0;
    int aw = area.right - area.left;
    int ah = area.bottom - area.top;
    if (aw <= 0 || ah <= 0) return 0;

    RenderMetric m = fit(aw, ah);
    int cols = std::min(screen.cols(), m.cols);
    int cap_rows = (grid_rows > 0) ? grid_rows : m.rows;
    int all_rows = std::min(screen.rows(), cap_rows);
    int r0 = std::max(0, std::min(row_begin, all_rows - 1));
    int r1 = (row_end < 0) ? all_rows : std::min(row_end, all_rows);
    if (r1 <= r0) return 0;

    // 底色
    HBRUSH bgb = CreateSolidBrush(theme_.bg);
    FillRect(dc, &area, bgb);
    DeleteObject(bgb);

    HGDIOBJ old_font = SelectObject(dc, font_ascii_);
    HFONT cur_font = font_ascii_;
    COLORREF cur_fg = 0xFFFFFFFFu;
    COLORREF cur_bg = 0xFFFFFFFFu;
    int old_bk_mode = SetBkMode(dc, TRANSPARENT);

    const std::vector<term::Line>& grid = screen.lines();
    int drawn = 0;

    for (int r = r0; r < r1; ++r) {
        if (r >= static_cast<int>(grid.size())) break;
        const term::Line& line = grid[static_cast<std::size_t>(r)];
        int cells = static_cast<int>(line.cells.size());
        if (cells <= 0) continue;
        int y = area.top + (r - r0) * cell_h_;

        int c = 0;
        while (c < cols && c < cells) {
            const term::Cell& first = line.cells[static_cast<std::size_t>(c)];
            if (first.wide_cont) {
                ++c;
                continue;
            }

            COLORREF fg = first.fg == term::kDefaultColor ? theme_.fg : rgb_of(first.fg);
            COLORREF bg = first.bg == term::kDefaultColor ? theme_.bg : rgb_of(first.bg);
            if (first.attr & term::kAttrReverse) {
                COLORREF t = fg;
                fg = bg;
                bg = t;
            }
            if (first.attr & term::kAttrBold) fg = brighten(fg, 0x28);
            bool bold = (first.attr & term::kAttrBold) != 0;

            bool wide = first.ch > 0x7F;
            int run_end = c;
            if (!wide) {
                while (run_end + 1 < cols && run_end + 1 < cells) {
                    const term::Cell& nb = line.cells[static_cast<std::size_t>(run_end + 1)];
                    if (nb.wide_cont || nb.ch > 0x7F) break;
                    COLORREF nfg = nb.fg == term::kDefaultColor ? theme_.fg : rgb_of(nb.fg);
                    COLORREF nbg = nb.bg == term::kDefaultColor ? theme_.bg : rgb_of(nb.bg);
                    if (nb.attr & term::kAttrReverse) {
                        COLORREF t = nfg;
                        nfg = nbg;
                        nbg = t;
                    }
                    if (nb.attr & term::kAttrBold) nfg = brighten(nfg, 0x28);
                    if (nfg != fg || nbg != bg) break;
                    ++run_end;
                }
            }

            int x = area.left + c * cell_w_;
            int width = (run_end - c + 1) * cell_w_;

            if (wide) {
                HFONT want = bold ? font_wide_bold_ : font_wide_;
                if (want != cur_font) {
                    SelectObject(dc, want);
                    cur_font = want;
                }
                if (bg != theme_.bg) {
                    RECT rc = {x, y, x + 2 * cell_w_, y + cell_h_};
                    HBRUSH b = CreateSolidBrush(bg);
                    FillRect(dc, &rc, b);
                    DeleteObject(b);
                }
                if (fg != cur_fg) {
                    SetTextColor(dc, fg);
                    cur_fg = fg;
                }
                wchar_t buf[4];
                int n = to_utf16(first.ch, buf);
                RECT rc = {x, y, x + 2 * cell_w_, y + cell_h_};
                ExtTextOutW(dc, x, y, ETO_CLIPPED, &rc, buf, static_cast<UINT>(n), nullptr);
                ++c;
                ++drawn;
            } else {
                HFONT want = bold ? font_ascii_bold_ : font_ascii_;
                if (want != cur_font) {
                    SelectObject(dc, want);
                    cur_font = want;
                }
                std::string text;
                text.reserve(static_cast<std::size_t>(run_end - c + 1));
                for (int i = c; i <= run_end; ++i) {
                    const term::Cell& cell = line.cells[static_cast<std::size_t>(i)];
                    char ch = static_cast<char>(cell.ch);
                    if (ch == 0) ch = ' ';
                    text.push_back(ch);
                }
                if (fg != cur_fg) {
                    SetTextColor(dc, fg);
                    cur_fg = fg;
                }
                if (bg != cur_bg) {
                    SetBkColor(dc, bg);
                    cur_bg = bg;
                }
                RECT rc = {x, y, x + width, y + cell_h_};
                UINT flags = (bg != theme_.bg) ? ETO_OPAQUE : 0;
                ExtTextOutA(dc, x, y, flags, &rc, text.c_str(), static_cast<UINT>(text.size()),
                            nullptr);
                c = run_end + 1;
                drawn += static_cast<int>(text.size());
            }
        }

        // 下划线
        for (int i = 0; i < cols && i < cells; ++i) {
            const term::Cell& cell = line.cells[static_cast<std::size_t>(i)];
            if (cell.wide_cont || (cell.attr & term::kAttrUnderline) == 0) continue;
            COLORREF fg = cell.fg == term::kDefaultColor ? theme_.fg : rgb_of(cell.fg);
            if (cell.attr & term::kAttrReverse) {
                fg = cell.bg == term::kDefaultColor ? theme_.bg : rgb_of(cell.bg);
            }
            RECT ur = {area.left + i * cell_w_, y + cell_h_ - 1, area.left + (i + 1) * cell_w_,
                       y + cell_h_};
            HBRUSH ub = CreateSolidBrush(fg);
            FillRect(dc, &ur, ub);
            DeleteObject(ub);
        }
    }

    // 光标：方块反显（宽字符按两格）
    if (focused && screen.cursor_visible()) {
        int cr = screen.cursor_row();
        int cc = screen.cursor_col();
        if (cr >= r0 && cr < r1 && cc >= 0 && cc < cols &&
            cr < static_cast<int>(grid.size())) {
            const term::Line& line = grid[static_cast<std::size_t>(cr)];
            int cw = 1;
            if (cc < static_cast<int>(line.cells.size()) &&
                line.cells[static_cast<std::size_t>(cc)].ch > 0x7F) {
                cw = 2;
            }
            int x = area.left + cc * cell_w_;
            int y = area.top + (cr - r0) * cell_h_;
            RECT rc = {x, y, x + cw * cell_w_, y + cell_h_};
            HBRUSH cb = CreateSolidBrush(theme_.cursor_bg);
            FillRect(dc, &rc, cb);
            DeleteObject(cb);
            if (cc < static_cast<int>(line.cells.size())) {
                const term::Cell& cell = line.cells[static_cast<std::size_t>(cc)];
                if (!cell.wide_cont && cell.ch != U' ') {
                    wchar_t buf[4];
                    int n = to_utf16(cell.ch, buf);
                    HFONT want = (cell.ch > 0x7F)
                                     ? ((cell.attr & term::kAttrBold) ? font_wide_bold_ : font_wide_)
                                     : ((cell.attr & term::kAttrBold) ? font_ascii_bold_ : font_ascii_);
                    if (want != cur_font) SelectObject(dc, want);
                    SetTextColor(dc, theme_.cursor_fg);
                    RECT trc = {x, y, x + cw * cell_w_, y + cell_h_};
                    ExtTextOutW(dc, x, y, ETO_CLIPPED, &trc, buf, static_cast<UINT>(n), nullptr);
                }
            }
        }
    }

    SelectObject(dc, old_font);
    SetBkMode(dc, old_bk_mode);
    return drawn;
}

// ---------------------------------------------------------------- TermFrameCache

TermFrameCache::~TermFrameCache() {
    if (bmp_) DeleteObject(bmp_);
    if (mem_) DeleteDC(mem_);
    bmp_ = nullptr;
    mem_ = nullptr;
    bits_ = nullptr;
}

bool TermFrameCache::ensure(HDC ref_dc, int width_px, int height_px) {
    if (width_px <= 0 || height_px <= 0) return false;
    if (mem_ && bmp_ && w_ == width_px && h_ == height_px) return true;
    if (bmp_) DeleteObject(bmp_);
    if (mem_) DeleteDC(mem_);
    mem_ = CreateCompatibleDC(ref_dc);
    if (!mem_) return false;
    BITMAPINFO bi{};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = width_px;
    bi.bmiHeader.biHeight = -height_px;  // top-down，行 0 在上
    bi.bmiHeader.biPlanes = 1;
    bi.bmiHeader.biBitCount = 32;
    bi.bmiHeader.biCompression = BI_RGB;
    void* bits = nullptr;
    bmp_ = CreateDIBSection(mem_, &bi, DIB_RGB_COLORS, &bits, nullptr, 0);
    if (!bmp_ || !bits) {
        if (bmp_) DeleteObject(bmp_);
        DeleteDC(mem_);
        bmp_ = nullptr;
        mem_ = nullptr;
        return false;
    }
    SelectObject(mem_, bmp_);
    bits_ = bits;
    w_ = width_px;
    h_ = height_px;
    // 底色铺满，避免首帧 BitBlt 出黑块
    HBRUSH b = CreateSolidBrush(RGB(0x1E, 0x1E, 0x1E));
    RECT rc = {0, 0, w_, h_};
    FillRect(mem_, &rc, b);
    DeleteObject(b);
    invalidate_all();
    return true;
}

void TermFrameCache::invalidate_all() {
    sigs_.clear();
    last_cols_ = 0;
    last_rows_ = 0;
    last_cursor_row_ = -1;
    last_cursor_col_ = -1;
}

int TermFrameCache::paint(const term::AnsiScreen& screen, bool focused) {
    last_redrawn_ = 0;
    if (!valid()) return 0;

    RenderMetric m = renderer_.fit(w_, h_);
    int cols = std::min(screen.cols(), m.cols);
    int rows = std::min(screen.rows(), m.rows);
    int cell_h = renderer_.cell_h();

    std::vector<std::uint64_t> cur(static_cast<std::size_t>(rows), 0);
    const std::vector<term::Line>& grid = screen.lines();
    for (int r = 0; r < rows; ++r) {
        if (r < static_cast<int>(grid.size())) cur[static_cast<std::size_t>(r)] = hash_row(grid[static_cast<std::size_t>(r)], cols);
    }

    bool full = sigs_.empty() || cols != last_cols_ || rows != last_rows_;
    int scroll_shift = 0;
    last_scrolled_ = false;
    last_full_ = full;
    if (!full && rows > 1) {
        // 检测整屏上滚一行（新 0..rows-2 == 旧 1..rows-1）
        bool shift1 = true;
        for (int r = 0; r + 1 < rows && shift1; ++r) {
            if (cur[static_cast<std::size_t>(r)] != sigs_[static_cast<std::size_t>(r + 1)]) shift1 = false;
        }
        if (shift1) {
            scroll_shift = 1;
            last_scrolled_ = true;
        }
    }

    if (scroll_shift == 1) {
        if (bits_ && rows > 1) {
            std::memmove(static_cast<char*>(bits_), static_cast<char*>(bits_) + static_cast<std::size_t>(cell_h) * static_cast<std::size_t>(w_) * 4u,
                         static_cast<std::size_t>(rows - 1) * static_cast<std::size_t>(cell_h) * static_cast<std::size_t>(w_) * 4u);
        }
        for (int r = 0; r + 1 < rows; ++r) sigs_[static_cast<std::size_t>(r)] = sigs_[static_cast<std::size_t>(r + 1)];
        if (last_cursor_row_ > 0) --last_cursor_row_;
        else last_cursor_row_ = -1;
    }

    // 脏行：内容变了 / 光标所在行（新旧都要）/ 焦点切换（全画）
    std::vector<char> dirty(static_cast<std::size_t>(rows), 0);
    if (full || focused != last_focused_) {
        std::fill(dirty.begin(), dirty.end(), 1);
    } else {
        for (int r = 0; r < rows; ++r) {
            if (sigs_[static_cast<std::size_t>(r)] != cur[static_cast<std::size_t>(r)]) dirty[static_cast<std::size_t>(r)] = 1;
        }
        int cr = screen.cursor_visible() ? screen.cursor_row() : -1;
        if (cr >= 0 && cr < rows) dirty[static_cast<std::size_t>(cr)] = 1;
        if (last_cursor_row_ >= 0 && last_cursor_row_ < rows) dirty[static_cast<std::size_t>(last_cursor_row_)] = 1;
    }

    // 合并连续脏行成带，按带重画（减少 FillRect 次数）
    int r = 0;
    while (r < rows) {
        if (!dirty[static_cast<std::size_t>(r)]) {
            ++r;
            continue;
        }
        int b = r;
        while (r < rows && dirty[static_cast<std::size_t>(r)]) ++r;
        RECT band = {0, b * cell_h, w_,
                     std::min(h_, r * cell_h)};
        renderer_.paint(mem_, band, screen, focused, b, r, rows);
        last_redrawn_ += (r - b);
    }

    if (focused && screen.cursor_visible()) {
        last_cursor_row_ = screen.cursor_row();
        last_cursor_col_ = screen.cursor_col();
    } else {
        last_cursor_row_ = -1;
        last_cursor_col_ = -1;
    }
    last_focused_ = focused;
    last_cols_ = cols;
    last_rows_ = rows;
    sigs_.swap(cur);
    return last_redrawn_;
}

void TermFrameCache::present(HDC target) const {
    if (!valid() || !target) return;
    BitBlt(target, 0, 0, w_, h_, mem_, 0, 0, SRCCOPY);
}

}  // namespace ui
}  // namespace sb3
