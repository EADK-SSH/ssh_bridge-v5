// config.cpp — 最小 JSON 扫描：只认 "http_port": <数字>，不引入 JSON 库。
// 理由：桌面壳只需端口与"配置来自哪"；真正的配置解析仍由 manager 负责（后端不动）。

#include "app/config.h"

#include <cstdio>
#include <cstdlib>

namespace sb3 {
namespace app {

namespace {

std::wstring join_path(const std::wstring& dir, const wchar_t* name) {
    std::wstring p = dir;
    if (!p.empty() && p.back() != L'\\' && p.back() != L'/') p += L'\\';
    p += name;
    return p;
}

bool read_all(const std::wstring& path, std::string* out) {
    FILE* fp = _wfopen(path.c_str(), L"rb");
    if (!fp) return false;
    char buf[8192];
    std::size_t n = 0;
    while ((n = std::fread(buf, 1, sizeof(buf), fp)) > 0) out->append(buf, n);
    std::fclose(fp);
    return true;
}

// 在文本里找 key 后的整数；找不到返回 -1
int scan_int(const std::string& text, const char* key) {
    std::string needle = std::string("\"") + key + "\"";
    std::size_t pos = text.find(needle);
    if (pos == std::string::npos) return -1;
    pos = text.find(':', pos + needle.size());
    if (pos == std::string::npos) return -1;
    ++pos;
    while (pos < text.size() && (text[pos] == ' ' || text[pos] == '\t' || text[pos] == '\n' ||
                                 text[pos] == '\r')) {
        ++pos;
    }
    int v = 0;
    bool got = false;
    while (pos < text.size() && text[pos] >= '0' && text[pos] <= '9') {
        v = v * 10 + (text[pos] - '0');
        got = true;
        ++pos;
    }
    if (!got || v <= 0 || v > 65535) return -1;
    return v;
}

}  // namespace

std::wstring exe_dir() {
    wchar_t path[MAX_PATH] = {0};
    if (GetModuleFileNameW(nullptr, path, MAX_PATH) == 0) return L".";
    std::wstring s = path;
    std::size_t cut = s.find_last_of(L"\\/");
    if (cut == std::wstring::npos) return L".";
    return s.substr(0, cut);
}

CfgResult load_config() {
    CfgResult r;
    r.source = L"(默认)";

    std::wstring candidates[9];
    int n = 0;
    // S63b：桌面壳从**自己所在目录**读配置优先。
    // 原来只按 cwd 找，从资源管理器/其他目录起 shell 时 cwd 里没有 config，
    // 就退到内置默认 18081；如果后端配置里写的是 18071，supervisor 会探错端口，
    // 状态栏出现红字「后端 FAILED」，还会白起一个 18081 的 manager。
    // v5 后端配置名为 config.json；同时兼容 v4 的 ssh_bridge_config.json。
    candidates[n++] = join_path(exe_dir(), L"config.json");
    candidates[n++] = join_path(exe_dir(), L"ssh_bridge_config.json");
    wchar_t cwd[MAX_PATH] = {0};
    if (GetCurrentDirectoryW(MAX_PATH, cwd) > 0) {
        candidates[n++] = join_path(cwd, L"config.json");
        candidates[n++] = join_path(cwd, L"ssh_bridge_config.json");
    }
    if (const wchar_t* home = _wgetenv(L"USERPROFILE")) {
        std::wstring hb = join_path(home, L".ssh-bridge");
        candidates[n++] = join_path(hb, L"config.json");
        candidates[n++] = join_path(hb, L"ssh_bridge_config.json");
    }

    for (int i = 0; i < n; ++i) {
        std::string text;
        if (!read_all(candidates[i], &text)) continue;
        int port = scan_int(text, "http_port");
        if (port > 0) {
            r.http_port = port;
            r.source = candidates[i];
            return r;
        }
    }
    return r;
}

}  // namespace app
}  // namespace sb3
