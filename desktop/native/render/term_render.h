// term_render.h — 终端网格的 GDI 自绘层（S03 原型，M2 继续用）
// 只读 term::AnsiScreen 的公有访问器，不碰解析器内部；
// 一格 = cell_w x cell_h 像素，ASCII 用等宽字体，宽字符（中文）用 CJK 字体占两格。

#pragma once

#include <windows.h>
#include <cstdint>
#include <vector>

#include "termcore/ansi.h"

namespace sb3 {
namespace ui {

// 客户区能放多少行列（paint 会按这个裁剪，超出的行列不画）
struct RenderMetric {
    int cols = 0;
    int rows = 0;
};

struct RenderTheme {
    COLORREF bg = RGB(0x1E, 0x1E, 0x1E);
    COLORREF fg = RGB(0xD4, 0xD4, 0xD4);
    COLORREF cursor_fg = RGB(0x1E, 0x1E, 0x1E);
    COLORREF cursor_bg = RGB(0xE6, 0xE6, 0xE6);
};

class TermRenderer {
public:
    TermRenderer() = default;
    ~TermRenderer();

    // 字体与格宽只跟 font_px 有关，跟窗口无关；hwnd 只用来取 DC 的 DPI
    bool init(int font_px = 16, HWND hwnd = nullptr);
    void shutdown();

    int cell_w() const { return cell_w_; }
    int cell_h() const { return cell_h_; }
    int font_px() const { return font_px_; }

    // 给定像素尺寸能放多少行列（至少 1 行 1 列）
    RenderMetric fit(int width_px, int height_px) const;

    // 把 screen 画进 area（左上角对齐）；返回实际绘制的单元格数
    // row_begin/row_end 限定只画这几行（-1 = 到最后一行），供增量重绘用
    // grid_rows：整屏可容纳的行数（带区重绘时必须显式给，否则 fit() 会按带区高度算）
    int paint(HDC dc, const RECT& area, const term::AnsiScreen& screen, bool focused = true,
              int row_begin = 0, int row_end = -1, int grid_rows = -1) const;

private:
    HFONT font_ascii_ = nullptr;
    HFONT font_ascii_bold_ = nullptr;
    HFONT font_wide_ = nullptr;
    HFONT font_wide_bold_ = nullptr;
    int cell_w_ = 8;
    int cell_h_ = 16;
    int font_px_ = 16;
    RenderTheme theme_{};
};

// 行级脏区缓存：自己持有 32bpp DIB 后备缓冲，每帧只重画变化的行；
// 检测到「整体上滚一行」时直接按像素搬移，只重画末行（终端最常见的变化）。
class TermFrameCache {
public:
    explicit TermFrameCache(const TermRenderer& renderer) : renderer_(renderer) {}
    ~TermFrameCache();

    bool ensure(HDC ref_dc, int width_px, int height_px);
    void invalidate_all();

    // 只更新内部 DIB 的脏行（不呈现）；返回本次重画的行数
    int paint(const term::AnsiScreen& screen, bool focused);
    // 把 DIB 整块推到 target（窗口 DC）；GDI 下这一步约 1-2ms，要单独计时
    void present(HDC target) const;

    int width() const { return w_; }
    int height() const { return h_; }
    HDC mem_dc() const { return mem_; }
    HBITMAP bitmap() const { return bmp_; }
    int rows_redrawn() const { return last_redrawn_; }
    bool scrolled_last() const { return last_scrolled_; }
    bool full_last() const { return last_full_; }
    bool valid() const { return mem_ != nullptr && bmp_ != nullptr; }

private:
    const TermRenderer& renderer_;
    HDC mem_ = nullptr;
    HBITMAP bmp_ = nullptr;
    void* bits_ = nullptr;
    int w_ = 0;
    int h_ = 0;
    int cols_ = 0;
    int rows_ = 0;
    int last_redrawn_ = 0;
    bool last_scrolled_ = false;
    bool last_full_ = false;
    int last_cols_ = 0;
    int last_rows_ = 0;
    int last_cursor_row_ = -1;
    int last_cursor_col_ = -1;
    bool last_focused_ = false;
    std::vector<std::uint64_t> sigs_;
};

}  // namespace ui
}  // namespace sb3
