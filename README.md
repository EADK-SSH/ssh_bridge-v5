# ssh-bridge-v5（EADK SSH Bridge v5）

统一串口 / SSH 通道管理服务。单进程、纯 Go、零外部运行时依赖、便携目录（复制整目录即可运行）。

> **本期范围**：不实现 Windows 桌面 IDE 与 UI Bridge；Windows 侧只提供 `desktop/` 轻量托盘启动器（启动打开 Web 主页、托盘驻留、托盘菜单仅「打开主页 / 打开 Agent 接口 / 开机自启 / 退出」）。其余功能（HTTP/WebSocket API、Web UI、串口通道、SSH Link、入站 SSH 网关、TFTP/NFS/Share/TCP 转发/Tunnel 等外围服务、自升级、过期机制）全部实现。

## 目录结构（源码仓库只放源码与归档文档）

```
ssh-bridge-v5/
  cmd/                      入口：ssh_bridge_manager、ssh_bridge_updater、eadk-tunnel、eadk-nfsd
  core/                     共享核心（version、log、cmdq、inbound、lock、keys、bridge …）
  service/                  服务层（job、wait、device、events、stats …）
  api/                      HTTP 接口层（http、schema、help）与 Web 资源（web/）
  peripheral/               外围服务（tftp、nfs、share、tcp_forward、tunnel、discovery、xfer、update）
  platform/                 平台契约（common）与实现（windows / linux）
  desktop/                  Windows 轻量托盘启动器（非 IDE；仅主页/Agent 接口/开机自启/退出）
  build/                    build.bat / build.sh / Makefile
  tools/                    checkdeps / checkstatic / packrelease
  tests/                    集成测试（Python 标准库 + tests/remote.py 远程实机脚本）
  docs/spec/                设计文档与测试文档（归档）
  docs/进度台账.md          每步影响分析、变更、测试与提交记录（归档）
  third_party/frp/          Git 子模块（Tunnel 客户端依赖，克隆时加 --recursive）
```

**过程产物不进源码仓库**：构建产物、测试报告、临时工作目录统一放在源码仓库之外的
`<项目根>/ssh-bridge-v5_work/`（即 `C:\code\ssh-bridge-v5\ssh-bridge-v5_work\`）：

| 子目录 | 内容 |
|---|---|
| `output/` | 构建产物（`ssh_bridge_manager.exe`、`linux/ssh_bridge_manager`） |
| `test-reports/` | 每步测试报告与原始测试输出 |
| `test-tmp/` | 测试临时工作目录（每个用例独立 work-dir） |
| `logs/` | 实机运行日志留档 |
| `ref/` | 只读参考文件（如 v4 配置副本） |
| `venv/` | 远程测试用 Python 虚拟环境（paramiko） |

## 技术选型与资源预算

- Go 1.27（`C:\Tools\go`），`CGO_ENABLED=0`，`-trimpath -ldflags "-s -w -X ..."`。
- **零系统依赖**：Linux 产物为纯静态 ELF（无 `DT_NEEDED`、无 `PT_INTERP`，不依赖 glibc 与任何 `.so`）；Windows 产物不依赖任何第三方 DLL。`tools/checkstatic` 在构建时强制校验。
- 资源硬指标：二进制 ≤ 20 MB；空载 RSS ≤ 20 MB；空载 CPU < 1%；4h 压力内存增长 ≤ 10%；无 goroutine/句柄泄漏。

## 构建

```bat
git clone --recursive https://github.com/EADK-SSH/ssh_bridge-v5.git
build\build.bat            :: Windows + Linux 交叉编译，输出到 ..\ssh-bridge-v5_work\output
build\build.bat test       :: go test ./...
build\build.bat clean      :: 清理产物
```

一次正式构建产出 5 个 Windows 可执行文件：`ssh_bridge_manager.exe`、`ssh_bridge_updater.exe`、`eadk-tunnel.exe`、`eadk-nfsd.exe`、`ssh_bridge_desktop.exe`（轻量托盘启动器），以及发布 zip。

Linux / Git Bash：`sh build/build.sh [all|win|linux|test|clean]` 或 `make build|test|clean`。
可用环境变量 `SBV5_OUT` 覆盖输出目录。

构建脚本注入统一的 UTC 版本号 `YYYYMMDD-HHMMSS`（同一次构建的 Windows/Linux 产物版本一致），
并注入 `BuildUTC`、`BuildEpochRaw`；过期时间 = 构建时间 + 180 天。直接用 `go build` 得到的是
`dev-unknown` 开发构建（永不过期）。

## 运行

```bat
ssh_bridge_manager.exe [--work-dir DIR] [--port N] [--host 0.0.0.0] [--version] [--console]
```

- 默认监听 `0.0.0.0:18081`；`--port 0` 表示用配置 / 默认 18081；`--port N` 仅本次进程覆盖。
- 便携模式：默认工作目录为可执行文件所在目录，所有数据相对工作目录，不写注册表与系统目录。
- `GET /health` 与 `GET /version`：同构 JSON（`ok/tool/product/api_enabled/expired/display_name/version/build_utc/expire_utc/expire_days/releases/contact/http_port/inbound_ssh_shared/inbound_ssh_port/host_ip/bridge_count`）。
- 未知路径 404 JSON `{"error":...}`，方法不符 405 JSON + `Allow` 头。

## 测试

```bat
py -3 tests\test_s0_smoke.py      :: Windows 本地冒烟（自动选端口：18081 空闲则用 18081）
```

```powershell
# Linux 实机（172.16.22.151，需先停旧 v4 服务：systemctl stop ssh-bridge-manager）
ssh-bridge-v5_work\venv\Scripts\python.exe tests\test_s0_linux.py
ssh-bridge-v5_work\venv\Scripts\python.exe tests\remote.py "command"
```

约定：每个业务请求带 `X-Agent-Session: tc-<用例>-<随机>`；失败不重试到过；测试报告开头必须列已测/未测清单并直接标通过/不通过。

## 文档

- `docs/spec/设计文档.md`：系统设计文档（v5 正式版；§7 为 Windows 轻量托盘启动器规格）
- `docs/spec/测试文档.md`：系统测试文档（历史桌面 IDE/UI Bridge 条目已标注为远期规划不执行，当前范围见顶部说明、TC-IDE-013 与 TC-TRAY-001～004）
- `docs/进度台账.md`：里程碑进度、每步影响分析与提交记录

## 里程碑

S-0 准备 → S-1 骨架与约定(M0) → S-2 通道核心与串口基础(M1) → S-3 日志完整面(M2) → S-4 锁/探测/等待/序列/诊断/时间线(M3) → S-5 终端与 Web UI(M4) → S-6 入站 SSH 网关(M5) → S-7 设备控制面(M6) → S-8 文件与网络服务(M7) → S-9 Tunnel/发文件/自升级/过期(M8) → S-10 收口（E2E、全量回归、≥4h 长稳、两平台构建）(M10)。