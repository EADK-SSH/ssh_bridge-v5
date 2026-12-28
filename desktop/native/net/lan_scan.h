// lan_scan.h — S76 桌面网络页：局域网 UDP 发现（EADK1 / SSHBM1）。
// 仅做发现，不建立连接；扫描在工作线程调用，避免阻塞 UI。
#pragma once

#include <string>
#include <vector>

namespace sb3 {
namespace net {

struct LanHost {
    std::string ip;
    int http_port = 0;
    std::string version;
    std::string alias;
    std::string display_name;
    std::string theme;
    int boards = 0;
};

struct LanScanResult {
    std::vector<LanHost> hosts;
    std::string preferred_ip;   // 本机首选外网卡 IP（用于展示本地回环发现）
    int wait_ms = 0;
    int elapsed_ms = 0;
    std::string error;          // 空 = 正常；只有初始化/绑定失败才填
};

// range: 空 / "local" / "*" = 本机所有网卡广播；
//        "self" = 只发本机网卡单播；"192.168.1.0/24" / "192.168.1" / 单 IP 均可。
bool lan_scan(const std::string& range, int wait_ms, LanScanResult* out);

/* 本机首选外网卡 IPv4；无可用地址时返回空串（不含 127.x / 169.254.x） */
std::string preferred_local_ip();

}  // namespace net
}  // namespace sb3
