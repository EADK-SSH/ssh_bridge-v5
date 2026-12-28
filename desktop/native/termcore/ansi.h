// ansi.h — 终端 ANSI 解析器（S4）：字节流 → 屏幕行模型 + 颜色/光标/滚屏。
// 只做模型，不绘制；滚出屏幕的自然行通过 sink 交给 Scrollback。
//
// 明确支持：SGR 颜色/粗体/反显/下划线、CSI 光标定位与移动、K/J 擦除、
// H/f 定位、S 上下滚、L/M 插删行、@/P/X 插删字符、r 滚屏区、?25 光标显隐、
// OSC 0/2 标题、CR 重写、BS、TAB、UTF-8（含中文/表情宽字符）。
// 其余序列吞掉不显示（不报错）。

#pragma once

#include <cstdint>
#include <functional>
#include <string>
#include <vector>

#include "termcore/term_types.h"

namespace sb3 {
namespace term {

class AnsiScreen {
public:
    // 尺寸变化会重建网格；旧内容按左上角裁剪保留
    void init(int cols, int rows);
    void resize(int cols, int rows);

    // 硬复位：清屏、清 SGR、光标归位（不动回看）
    void reset_screen();

    // 输入一段字节（可任意切分；状态跨调用保持）
    void feed(const std::string& bytes);

    int cols() const { return cols_; }
    int rows() const { return rows_; }
    const std::vector<Line>& lines() const { return alt_active_ ? alt_grid_ : rows_grid_; }

    // 备用屏（?1049 / ?47 / ?1047）：进入时保存主屏与光标，退出时原样还原（v3 缺此项）
    bool alt_active() const { return alt_active_; }
    // DEC 专用字符集（ESC ( 0 / ESC ( B）：画线字符映射到 Unicode 制表符（v3 缺此项）
    bool dec_acs() const { return acs_; }

    int cursor_row() const { return cur_row_; }
    int cursor_col() const { return cur_col_; }
    bool cursor_visible() const { return cur_show_; }
    bool bracketed_paste() const { return bracketed_paste_; }
    // 0=关闭，1=按键按下/抬起，2=按键拖动，3=任意移动
    int  mouse_mode() const { return mouse_mode_; }
    bool mouse_sgr() const { return mouse_sgr_; }

    const std::string& title() const { return title_; }
    void clear_title() { title_.clear(); }

    // 滚出屏幕的行交给回看（只在整屏滚动时调用）
    void set_scroll_sink(std::function<void(Line&&)> sink) { sink_ = std::move(sink); }

private:
    std::vector<Line>& grid() { return alt_active_ ? alt_grid_ : rows_grid_; }
    Line& row_at(int r) { return grid()[static_cast<std::size_t>(r)]; }
    void blank_row(int r);
    void enter_alt();
    void leave_alt();
    void newline();
    void carriage_return();
    void scroll_up(int n);
    void scroll_down(int n);
    void put_cp(char32_t cp);
    void utf8_feed(unsigned char b);
    void csi_dispatch(char final_byte);
    void osc_dispatch();
    void sgr_apply(const std::vector<int>& params);
    void set_fg_index(int idx);
    void set_bg_index(int idx);
    void clamp_cursor();

    int cols_ = 80;
    int rows_ = 24;
    std::vector<Line> rows_grid_;
    std::vector<Line> alt_grid_;      /* 备用屏网格（只在 alt_active_ 时有效） */
    bool              alt_active_ = false;
    int               prim_row_ = 0;  /* 进备用屏前的光标，退出时还原 */
    int               prim_col_ = 0;
    bool              acs_ = false;   /* DEC 专用字符集 G0 是否生效 */

    int  cur_row_ = 0;
    int  cur_col_ = 0;
    bool wrap_pending_ = false;   // 已写满最后一列，下一个字符才换行（xterm 延迟换行）
    bool cur_show_ = true;
    bool autowrap_ = true;
    bool bracketed_paste_ = false;
    bool mouse_sgr_ = false;
    int  mouse_mode_ = 0;

    int  scroll_top_ = 0;
    int  scroll_bottom_ = 23;

    std::uint32_t fg_ = kDefaultColor;
    std::uint32_t bg_ = kDefaultColor;
    std::uint8_t  attr_ = 0;

    int  saved_row_ = 0;
    int  saved_col_ = 0;

    int state_ = 0;          // 0 普通 / 1 ESC / 2 CSI / 3 OSC / 4 OSC-ESC / 5 字符集选择
    std::string csi_;
    std::string osc_;
    std::string utf8_;

    std::string title_;
    std::function<void(Line&&)> sink_;
};

}  // namespace term
}  // namespace sb3
