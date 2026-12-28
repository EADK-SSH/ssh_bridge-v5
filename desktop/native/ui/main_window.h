// main_window.h — 主窗口壳（S13 先行）：菜单 / 工具栏 / 三页签 / 状态栏 / 终端输入面。
// 本步只做"可遍历、可驱动、可截图"的骨架；数据源在 M2 接 Backend。

#pragma once

#include <windows.h>

#include <string>

namespace sb3 {
namespace ui {

// 创建全部子控件并挂桥接语义 id；hInstance 用于注册自绘窗口类
void attach(HWND hwnd, HINSTANCE inst);

// 按当前客户区重排；DPI 变化时也调它
void layout(HWND hwnd);

// 处理主窗口消息；返回 true 表示已消费
bool handle_message(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp);

// S53：handle_message 消费消息时要回给控件的结果值（NM_CUSTOMDRAW 等需要非 0 返回）
LRESULT last_message_result();

// 状态栏第 3/4 段：Supervisor 后端状态、最近提示
void set_backend_line(const std::wstring& text);
void set_note_line(const std::wstring& text);

// 后端实际 HTTP 端口（Supervisor 探活结果）；本机来源探活/WS 必须与它一致
void set_backend_port(int port);

// 当前页签（0 通道 / 1 文件 / 2 网络设备）
int current_tab();

// 当前弹出的模型窗口（通道参数对话框）；没有则返回 NULL。
// 消息泵要把它交给 IsDialogMessageW，否则对话框内 Tab/Esc 不生效。
HWND popup_window();

// 「发文件到设备」窗口句柄；没打开则返回 NULL（消息泵据此兜底 Esc 取消）。
HWND send_file_window();

// 焦点停在主框/会话头按钮时：把键盘交回当前终端并消化本条消息。
// 返回 true = 已处理，消息泵应 continue（勿再 IsDialogMessage）。
bool redirect_term_keys(MSG* msg);

}  // namespace ui
}  // namespace sb3
