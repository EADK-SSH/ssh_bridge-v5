// config.h — 只做一件事：从既有配置文件里读 http_port，不新增后端配置项（决策 D5）。
// 搜索顺序与 main.c:74-77 一致：cwd → %USERPROFILE%\.ssh-bridge\（新名优先，兼容旧 config.json）。

#pragma once

#include <windows.h>

#include <string>

namespace sb3 {
namespace app {

struct CfgResult {
    int http_port = 18081;
    std::wstring source;   // 命中的文件全路径，或 "(默认)"
};

CfgResult load_config();
std::wstring exe_dir();

}  // namespace app
}  // namespace sb3
