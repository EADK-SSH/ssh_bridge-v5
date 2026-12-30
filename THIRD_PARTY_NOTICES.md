# 第三方组件与许可证说明

本项目自有源代码采用根目录 `LICENSE` 中的 MIT 许可证。下列第三方组件保留其各自许可证，
不受根目录 MIT 许可证更改：

| 路径 | 组件 | 许可证 / 说明 |
|---|---|---|
| `third_party/frp` | fatedier/frp（Git 子模块，固定上游提交） | Apache License 2.0，详见子模块内 `LICENSE` |
| `web/static/xterm.js`、`web/static/xterm.css` | xterm.js 等前端第三方文件 | 保留原文件头版权与许可证声明，详见 `web/static/xterm.LICENSE` |

Go 模块依赖（见 `go.mod` / `go.sum`，主要为 frp 子模块的传递依赖）、前端静态库及其他第三方代码的版权与许可证归各自作者所有，使用时请一并遵守。