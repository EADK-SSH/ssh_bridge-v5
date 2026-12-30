# desktop — Windows 托盘启动器（v5）

`ssh_bridge_desktop.exe` 是纯 Win32 托盘启动器，只做用户明确要求的桌面行为：启动后在系统浏览器打开工具主页（Web UI，`http://127.0.0.1:<端口>/`），并在右下角托盘常驻。关闭浏览器页面只是关闭网页，托盘进程仍在；完整退出走托盘右键「退出」。不包含 V4 的完整桌面 IDE/分屏终端工作台，也不带 V4 的额外托盘菜单（打开网页、打开主界面、打开管理器、Issues、主页、升级等）；未来 Windows IDE 入口待 IDE 实现后再加，当前不显示。

## 构建

在仓库根执行完整 Windows 构建（编译 Go 可执行文件、桌面托盘启动器并打入 zip）：

```bat
build\build.bat win
```

仅重编桌面托盘启动器：

```sh
mingw32-make -C desktop SHELL=C:/msys64/usr/bin/sh.exe OUTDIR=<输出目录> SB_DESKTOP_VERSION=<版本>
```

依赖：MinGW-w64 g++/windres。产物：`<输出目录>/ssh_bridge_desktop.exe`。

## 运行

- 配置：只读取本次运行目录——依次读取同目录 `config.json` / `ssh_bridge_config.json`，再读当前工作目录同名文件（与 exe 目录不同时）；取 `default.http_port`（缺省回退 `web.port`，默认 18081）。**不读取 `%USERPROFILE%\.ssh-bridge\`**，避免与同机运行的 V4 配置（默认 18071）冲突而误连 V4。`--port=<端口>` 可覆盖端口，供隔离测试使用（此时工作目录为 exe 目录）。
- 启动：先以 `GET /version` 确认 `display_name` 为 `EADK SSH Bridge v5`；若不是 v5 且端口被其他 HTTP 服务（如 V4）占用，弹出提示并停止打开；若本机端口无 v5 且同目录有 `ssh_bridge_manager.exe`，自动隐藏启动 Manager（显式传入 `--work-dir <配置目录> --port <端口>`，放入 Job 对象，托盘退出时随之结束）；等待 v5 就绪后自动用系统默认浏览器打开主页。
- 托盘图标：左键单击/双击打开主页；右键菜单仅有四项可点动作：**打开主页、打开 Agent 接口、开机自启（勾选状态）、退出**（另有分隔线，不算菜单项）。
- 关闭主页：只关闭浏览器网页，托盘进程保持运行；再次双击 `ssh_bridge_desktop.exe`（单实例）会重新打开主页。
- 开机自启：仅勾选时写入 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 的值 `EADK SSH Bridge`，取消勾选即删除；不写系统目录、不依赖管理员权限。
- 退出：托盘右键「退出」移除托盘图标、结束本进程以及本进程拉起的 Manager；若接管的是已有的健康 Manager，则不结束它。
- 测试辅助参数：`--port <端口>` / `--port=<端口>` 覆盖端口，`--no-browser` 不打开浏览器，`--no-launch` 不自动拉起 Manager。