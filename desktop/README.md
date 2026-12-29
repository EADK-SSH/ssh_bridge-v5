# desktop — Windows 原生桌面端（v5）

`ssh_bridge_desktop.exe` 是纯 Win32 / Common Controls v6 桌面壳，通过 HTTP / WebSocket 调用同目录的 Go `ssh_bridge_manager.exe` 并负责其拉起、探活与托管；不依赖 WebView2、浏览器运行时或第三方 DLL（全静态链接）。

## 构建

在仓库根执行完整 Windows 构建（同时生成配置 schema 头文件、编译桌面端并打入 zip）：

```bat
build\build.bat win
```

依赖：Go、MinGW-w64 g++/windres/mingw32-make、msys sh。仅重编桌面端：

```sh
mingw32-make -C desktop SHELL=C:/msys64/usr/bin/sh.exe OUTDIR=<输出目录> SB_DESKTOP_VERSION=<版本>
```

构建前由 `tools/genschema` 从 `api/schema` 生成 `desktop/include/config_schema.h`，保证桌面配置中心与后端配置 schema 同源。产物：`<输出目录>/ssh_bridge_desktop.exe`。

## 代码结构

```text
desktop/
  native/app/        wWinMain、配置解析、Supervisor（Job Object + /health + 单实例）
  native/ui/         主窗口、三页签、分屏、控制中心、配置中心、主题
    parts/           主窗口职责分片（状态/文件/终端/分屏/服务/对话框）
  native/net/        /ws/log WebSocket 订阅
  native/bridge/     UI Bridge 1.1：/ping /capabilities /ui-tree /state /control /action /logs
  native/termcore/   ANSI 解析模型
  native/render/     GDI 终端渲染
  schema/            配置校验实现（schema 头由 genschema 生成）
  include/           生成头文件与公共声明
  tools/             桌面侧开发/验收脚本
  desktop.rc         图标与 comctl32 v6 manifest
```

## 运行

- 配置：优先读取同目录 `config.json`（兼容 `ssh_bridge_config.json`）；默认后端端口 18081，UI Bridge 端口 18086。
- 可选参数：`--stay <秒>`、`--ui-bridge-port=<端口>`、`--ui-bridge=0`、`--ui-token=<令牌>`；`--screenshot <png>`（截图后退出）、`--self-check`（自检后退出）、`--ping-window`（探活）、`--version`（输出版本）。
- 关闭窗口默认隐藏到托盘，完整退出走托盘「退出」；托盘右键菜单为打开网页、打开主界面、打开管理器（同目录有 `windows_manager.exe` 则启动它，否则回退打开本机 Web 管理页）、打开 Agent 接口、Issues、主页、开机自启（勾选，仅勾选时写 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`）、升级、退出；二次启动只唤起已有窗口。
- 后端未就绪时状态栏显示 `WAITING / FAILED`，不会假装连接成功。

## 分屏与界面

- 视图菜单与终端右键均可切换单窗格 / 左右双窗格 / 上下双窗格 / 四窗格；先点击目标窗格，再点击左栏通道绑定。
- 一个通道只能占一个屏；已被其他屏占用时只提示，不切换；刷新列表、自动跟随、重启不改变固定绑定。
- 左栏三页签（通道 / 文件 / 设备）、控制中心 3 组 8 页签、配置中心详细配置由 v5 schema 动态生成，覆盖全部 15 组配置字段。
- UI Bridge 1.1 提供 368 个静态稳定控件标识与白名单动作，供自动化客户端读取、点击、设值和审计。