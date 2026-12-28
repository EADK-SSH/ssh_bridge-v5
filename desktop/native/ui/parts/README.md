# main_window 模块分片

`main_window.cpp` 原本是一个 15,880 行的单文件。S74 把它按职责切成下面的内部模块，但**仍编译成同一个翻译单元**：

- 主窗口内部状态、上千个函数都依赖同一个匿名命名空间里的 `g`、`g_pane`、`g_list` 等对象；直接拆成多个 `.cpp` 需要把整套状态和函数暴露成 internal header，行为风险高。
- 分片保持原有声明/定义顺序和匿名命名空间，不改变符号、调用顺序或链接；只改善导航和评审粒度。

| 模块 | 职责 | 约行数 |
|---|---|---:|
| `main_state.inc` | 诊断日志、主机探活、三页列表拉取、终端数据面 | 1,479 |
| `main_file.inc` | 文件页上传/下载、日志下载、右键菜单、新建/删除/重命名 | 1,364 |
| `main_term_render.inc` | ANSI 渲染、选区、屏幕模型、回查、分屏正文绘制 | 1,159 |
| `main_shell.inc` | 菜单、控制面入口、主题、布局、串口开关面、编码 | 874 |
| `main_pane.inc` | 分屏创建/摆放、通道分配、终端可读性 | 852 |
| `main_service.inc` | 服务面面板、继电器/TFTP/NFS/TCP/隧道表单 | 1,506 |
| `main_dialogs_a.inc` | 宏指令、发文件、检查更新 | 1,504 |
| `main_relay.inc` | 单路绑定编辑器 | 731 |
| `main_board.inc` | 板卡按钮编辑器、会话头板卡动作 | 975 |
| `main_serial_tray.inc` | 串口枚举、热插拔、按键序列、托盘 | 702 |
| `main_widgets.inc` | 控件创建、对话框、全局配置窗口、tooltip | 1,477 |

`main_window.cpp` 保留 `sb3::ui` 的公开入口（`attach/layout/handle_message/...`）和对上述分片的 include。

规则：

1. 分片代码必须保持在 `namespace sb3 { namespace ui { namespace { ... } } }` 内。
2. 不要把分片改成独立 `.cpp`，除非先建立 internal header 并完成全量链接回归。
3. 分片内相对 include 使用相对当前分片目录的路径（例如 `../global_cfg.inc`）。
