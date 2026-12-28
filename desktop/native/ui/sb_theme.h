// sb_theme.h — S85：10 套精选自绘主题 + 原生系统主题
// 目标：窗口/面板/静态文本/编辑框/下拉框/列表(含表头)/页签/终端/状态栏/对话框全部跟随主题。
// 约束：只作用于 windows_desktop 壳；不动 src/ 后端，不动 webui_static/。
#pragma once

#include <windows.h>

namespace sb3 {
namespace theme {

struct Theme {
    const wchar_t* name;      // 中文名（视图菜单里显示）
    bool dark;
    // 基础
    COLORREF win;             // 主窗背景（含工具栏/页签外围）
    COLORREF panel;           // 面板底色（会话头、对话框底）
    COLORREF text;            // 主文字
    COLORREF dim;             // 次要文字
    COLORREF accent;          // 强调色（选中/焦点）
    COLORREF accentText;      // 强调色上的文字
    COLORREF line;            // 分隔线/边框
    // 输入
    COLORREF editBg;
    COLORREF editText;
    // 按钮
    COLORREF btnBg, btnText, btnEdge, btnHot, btnDown;
    // 列表
    COLORREF listBg, listText, listAlt, selBg, selText, headBg, headText;
    // 页签
    COLORREF tabBg, tabText, tabSelBg, tabSelText;
    // 终端
    COLORREF termBg, termHead, termText, termDim, termSelBg, termSelText, caret;
    // 查找高亮
    COLORREF findBg, findText, findCurBg, findCurText;
    // 状态栏
    COLORREF statusBg, statusText;
    // ANSI 16 色套系编号（0 经典暗 / 1 浅底 / 2 霓虹 / 3 荧绿 / 4 紫调）
    int ansiSet;
    // S60c：「默认（系统）」这一套专用 —— 全部取 Windows 系统色、按钮按系统 3D 画，
    //       用来还原 S43 引入自绘主题之前那版原生外观。其余 10 套恒为 false。
    bool native = false;
};

// 取当前主题的 ANSI 16 色
void palette16(COLORREF out[16]);

int count();
int index();
const Theme& now();
const wchar_t* name_at(int i);
const wchar_t* tag_at(int i);   // 菜单里的短风格标签（如“冷峻/静谧/清爽”）

// 切换主题：persist=true 时由调用方负责落盘（壳在 main_window 里写 ini）
// 返回是否真的变了
bool set_index(int i);

// 首次初始化：记住主窗句柄、装载配色、给整棵控件树挂上自绘子类
void init(HWND main_hwnd);
// 给新建出来的窗口/控件挂子类（对话框、新建控件后调用；可重复调用）
void attach(HWND root);
// 主题切换后：刷新画刷 + 通知所有窗口重绘
void refresh(HWND root);

HBRUSH brush_win();
HBRUSH brush_panel();
HBRUSH brush_edit();
HBRUSH brush_list();

// 处理 WM_CTLCOLOR*（STATIC/EDIT/LISTBOX/BTN）：返回可用的画刷
HBRUSH ctlcolor(HWND parent, UINT msg, HDC dc);
// 处理 WM_ERASEBKGND：按窗口身份（主窗 / 对话框）填底色
void erase_bg(HWND hwnd, HDC dc);
// 处理 WM_NCPAINT 类的 1px 边框（编辑框/下拉框）
void frame_border(HWND hwnd, HDC dc);
// 自绘 V/H 滚动条（盖住系统浅色条）；term=true 用终端色
void paint_scroll_nc(HWND hwnd, bool term = false);

// 列表控件 NM_CUSTOMDRAW（主窗 WM_NOTIFY 里转发）；return true 表示已处理
bool notify_customdraw(LPARAM lp, LRESULT* out);

// 主题化弹出菜单：先把菜单项转 owner-draw，再给 owner 临时挂子类画，
// 最后 TrackPopupMenu（命令 id 不变）。替代裸 TrackPopupMenu 调用。
void menu_popup(HMENU m, UINT flags, int x, int y, HWND owner);
// 菜单弹出期间 owner 会收到 WM_ENTERIDLE：借此给 #32768 菜单窗口切深色变体
// （否则弹窗四周会留一圈系统浅灰边框）
void menu_idle(HWND owner);
// S43 诊断：CTLCOLOR / CUSTOMDRAW 命中次数
int diag_ctl();
int diag_cd();
// S43 诊断：列表项自绘次数 / 判定为选中的次数
int diag_items();
int diag_sel();
// S45 诊断：弹出菜单 转 owner-draw 项数 / 收到 MEASUREITEM 次数 / 收到 DRAWITEM 次数
int diag_menu_conv();
int diag_menu_meas();
int diag_menu_draw();

}  // namespace theme
}  // namespace sb3
