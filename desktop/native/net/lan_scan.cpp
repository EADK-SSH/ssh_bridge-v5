// lan_scan.cpp — 从 windows_manager 的 UDP 发现逻辑移植到桌面端，独立成 net 模块。
// 协议：EADK1 @ UDP 18071（主）+ SSHBM1 @ UDP 38472（兼容）。
// 关键点：host 以 UDP 源 IP 为准；本机回包按首选外网卡归一；结果按 (ip, port, version) 去重。
#define WIN32_LEAN_AND_MEAN

#include "net/lan_scan.h"

#include <windows.h>
#include <winsock2.h>
#include <ws2tcpip.h>
#include <iphlpapi.h>

#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <map>
#include <set>
#include <string>
#include <vector>

namespace sb3 {
namespace net {

namespace {

const int kEadkPort = 18071;
const int kLegacyPort = 38472;
const char* kEadkMagic = "EADK1";
const char* kLegacyMagic = "SSHBM1";

bool is_loopback_ip(const std::string& ip) { return ip.rfind("127.", 0) == 0; }
bool is_linklocal_ip(const std::string& ip) { return ip.rfind("169.254.", 0) == 0; }

std::string ip_to_string(const sockaddr_in& addr) {
    char buf[64] = {};
    inet_ntop(AF_INET, &addr.sin_addr, buf, sizeof(buf));
    return buf;
}

std::string extract_json_payload(const char* buf, int n) {
    std::string s(buf, buf + n);
    const char* magics[] = {kEadkMagic, kLegacyMagic};
    for (const char* magic : magics) {
        if (s.rfind(magic, 0) != 0) continue;
        size_t pos = strlen(magic);
        while (pos < s.size() && (s[pos] == '\r' || s[pos] == '\n' || s[pos] == ' ')) ++pos;
        if (pos < s.size() && s[pos] == '{') return s.substr(pos);
    }
    return {};
}

std::string json_str_field(const std::string& json, const char* key) {
    const std::string k = std::string("\"") + key + "\"";
    size_t p = json.find(k);
    if (p == std::string::npos) return {};
    size_t colon = json.find(':', p + k.size());
    if (colon == std::string::npos) return {};
    size_t q1 = json.find('"', colon + 1);
    if (q1 == std::string::npos) return {};
    std::string out;
    bool esc = false;
    for (size_t i = q1 + 1; i < json.size(); ++i) {
        char c = json[i];
        if (esc) {
            out.push_back(c);
            esc = false;
        } else if (c == '\\') {
            esc = true;
        } else if (c == '"') {
            break;
        } else {
            out.push_back(c);
        }
    }
    return out;
}

int json_int_field(const std::string& json, const char* key) {
    const std::string k = std::string("\"") + key + "\"";
    size_t p = json.find(k);
    if (p == std::string::npos) return 0;
    size_t colon = json.find(':', p + k.size());
    if (colon == std::string::npos) return 0;
    return atoi(json.c_str() + colon + 1);
}

int json_array_count(const std::string& json, const char* key) {
    const std::string k = std::string("\"") + key + "\"";
    size_t p = json.find(k);
    if (p == std::string::npos) return 0;
    size_t lb = json.find('[', p + k.size());
    size_t rb = lb == std::string::npos ? std::string::npos : json.find(']', lb);
    if (lb == std::string::npos || rb == std::string::npos) return 0;
    int n = 0;
    bool in_str = false;
    bool esc = false;
    int depth = 0;
    for (size_t i = lb + 1; i < rb; ++i) {
        char c = json[i];
        if (in_str) {
            if (esc) esc = false;
            else if (c == '\\') esc = true;
            else if (c == '"') in_str = false;
            continue;
        }
        if (c == '"') {
            in_str = true;
        } else if (c == '{') {
            if (depth == 0) ++n;
            ++depth;
        } else if (c == '}') {
            if (depth > 0) --depth;
        }
    }
    return n;
}

struct LocalNetInfo {
    std::set<std::string> ips;
    std::string preferred;
};

LocalNetInfo collect_local_net() {
    LocalNetInfo info;
    ULONG flags = GAA_FLAG_SKIP_ANYCAST | GAA_FLAG_SKIP_MULTICAST | GAA_FLAG_SKIP_DNS_SERVER |
                  GAA_FLAG_INCLUDE_GATEWAYS;
    ULONG size = 0;
    if (GetAdaptersAddresses(AF_INET, flags, nullptr, nullptr, &size) != ERROR_BUFFER_OVERFLOW)
        return info;
    std::vector<char> buf(size);
    auto* addrs = reinterpret_cast<IP_ADAPTER_ADDRESSES*>(buf.data());
    if (GetAdaptersAddresses(AF_INET, flags, nullptr, addrs, &size) != NO_ERROR) return info;

    std::string best;
    ULONG best_metric = 0xFFFFFFFFu;
    bool best_has_gw = false;
    for (auto* a = addrs; a; a = a->Next) {
        if (a->OperStatus != IfOperStatusUp) continue;
        bool has_gw = false;
        for (auto* g = a->FirstGatewayAddress; g; g = g->Next) {
            auto* gsa = reinterpret_cast<sockaddr_in*>(g->Address.lpSockaddr);
            if (gsa && gsa->sin_family == AF_INET) {
                has_gw = true;
                break;
            }
        }
        ULONG metric = a->Ipv4Metric ? a->Ipv4Metric : 0xFFFFFFFFu;
        for (auto* u = a->FirstUnicastAddress; u; u = u->Next) {
            auto* sa = reinterpret_cast<sockaddr_in*>(u->Address.lpSockaddr);
            if (!sa || sa->sin_family != AF_INET) continue;
            char ip[64] = {};
            inet_ntop(AF_INET, &sa->sin_addr, ip, sizeof(ip));
            if (!ip[0] || is_loopback_ip(ip)) continue;
            info.ips.insert(ip);
            if (is_linklocal_ip(ip)) continue;
            bool better = false;
            if (best.empty()) better = true;
            else if (has_gw && !best_has_gw) better = true;
            else if (has_gw == best_has_gw && metric < best_metric) better = true;
            if (better) {
                best = ip;
                best_metric = metric;
                best_has_gw = has_gw;
            }
        }
    }
    info.preferred = best;
    if (info.preferred.empty() && !info.ips.empty()) info.preferred = *info.ips.begin();
    return info;
}

void send_query(SOCKET sock, const char* query, unsigned short port, const std::string& ip) {
    if (ip.empty() || is_loopback_ip(ip)) return;
    sockaddr_in dest{};
    dest.sin_family = AF_INET;
    dest.sin_port = htons(port);
    if (inet_pton(AF_INET, ip.c_str(), &dest.sin_addr) != 1) return;
    sendto(sock, query, (int)strlen(query), 0, (sockaddr*)&dest, sizeof(dest));
}

void send_query_both(SOCKET sock, const std::string& ip) {
    send_query(sock, "EADK1\nq", (unsigned short)kEadkPort, ip);
    send_query(sock, "SSHBM1\nq", (unsigned short)kLegacyPort, ip);
}

void send_local_queries(SOCKET sock, const LocalNetInfo& net) {
    send_query_both(sock, "255.255.255.255");
    if (!net.preferred.empty()) send_query_both(sock, net.preferred);

    ULONG flags = GAA_FLAG_SKIP_ANYCAST | GAA_FLAG_SKIP_MULTICAST | GAA_FLAG_SKIP_DNS_SERVER;
    ULONG size = 0;
    if (GetAdaptersAddresses(AF_INET, flags, nullptr, nullptr, &size) != ERROR_BUFFER_OVERFLOW)
        return;
    std::vector<char> buf(size);
    auto* addrs = reinterpret_cast<IP_ADAPTER_ADDRESSES*>(buf.data());
    if (GetAdaptersAddresses(AF_INET, flags, nullptr, addrs, &size) != NO_ERROR) return;

    for (auto* a = addrs; a; a = a->Next) {
        if (a->OperStatus != IfOperStatusUp) continue;
        for (auto* u = a->FirstUnicastAddress; u; u = u->Next) {
            auto* sa = reinterpret_cast<sockaddr_in*>(u->Address.lpSockaddr);
            if (!sa || sa->sin_family != AF_INET) continue;
            char ip[64] = {};
            inet_ntop(AF_INET, &sa->sin_addr, ip, sizeof(ip));
            if (!ip[0] || is_loopback_ip(ip) || is_linklocal_ip(ip)) continue;
            UINT8 prefix = u->OnLinkPrefixLength;
            if (prefix == 0 || prefix > 32) prefix = 24;
            uint32_t addr = ntohl(sa->sin_addr.s_addr);
            uint32_t mask = prefix == 0 ? 0 : (0xFFFFFFFFu << (32 - prefix));
            uint32_t bcast = (addr & mask) | (~mask);
            in_addr ba{};
            ba.s_addr = htonl(bcast);
            char bip[64] = {};
            inet_ntop(AF_INET, &ba, bip, sizeof(bip));
            if (bip[0] && !is_loopback_ip(bip)) send_query_both(sock, bip);
        }
    }
}

bool subnet_to_broadcast(const std::string& in, std::string& out_ip) {
    std::string s = in;
    while (!s.empty() && (s.back() == ' ' || s.back() == '\t')) s.pop_back();
    size_t start = 0;
    while (start < s.size() && (s[start] == ' ' || s[start] == '\t')) ++start;
    s = s.substr(start);
    if (s.empty()) return false;
    if (!_stricmp(s.c_str(), "local") || s == "*" || !_stricmp(s.c_str(), "broadcast")) {
        out_ip = "255.255.255.255";
        return true;
    }
    size_t slash = s.find('/');
    std::string base = slash == std::string::npos ? s : s.substr(0, slash);
    int a = 0, b = 0, c = 0, d = -1;
    int n = sscanf(base.c_str(), "%d.%d.%d.%d", &a, &b, &c, &d);
    if (n == 3) {
        char buf[32];
        snprintf(buf, sizeof(buf), "%d.%d.%d.255", a, b, c);
        out_ip = buf;
        return true;
    }
    if (n == 4) {
        if (d == 0) d = 255;
        char buf[32];
        snprintf(buf, sizeof(buf), "%d.%d.%d.%d", a, b, c, d);
        out_ip = buf;
        return true;
    }
    return false;
}

void add_reply(std::map<std::string, LanHost>* best, const LocalNetInfo& net,
               const std::string& src_ip, const std::string& json) {
    LanHost h;
    h.ip = src_ip;
    if (net.ips.count(src_ip) > 0 && !net.preferred.empty()) h.ip = net.preferred;
    h.http_port = json_int_field(json, "http_port");
    h.version = json_str_field(json, "version");
    h.alias = json_str_field(json, "alias");
    h.display_name = json_str_field(json, "display_name");
    h.theme = json_str_field(json, "theme");
    h.boards = json_array_count(json, "boards");
    if (h.http_port <= 0) return;
    std::string key = h.ip + "|" + std::to_string(h.http_port) + "|" + h.version;
    auto it = best->find(key);
    if (it == best->end()) {
        best->emplace(key, h);
    } else if (it->second.alias.empty() && !h.alias.empty()) {
        it->second.alias = h.alias;
    }
}

}  // namespace

std::string preferred_local_ip() {
    /* collect_local_net 只用 GetAdaptersAddresses，无需 WSAStartup */
    return collect_local_net().preferred;
}

bool lan_scan(const std::string& range, int wait_ms, LanScanResult* out) {
    if (!out) return false;
    *out = LanScanResult();
    out->wait_ms = wait_ms < 300 ? 300 : (wait_ms > 10000 ? 10000 : wait_ms);
    DWORD t0 = GetTickCount();

    WSADATA wsa{};
    if (WSAStartup(MAKEWORD(2, 2), &wsa) != 0) {
        out->error = "WSAStartup failed";
        out->elapsed_ms = (int)(GetTickCount() - t0);
        return false;
    }

    LocalNetInfo net = collect_local_net();
    out->preferred_ip = net.preferred;

    SOCKET sock = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    if (sock == INVALID_SOCKET) {
        WSACleanup();
        out->error = "UDP socket failed";
        out->elapsed_ms = (int)(GetTickCount() - t0);
        return false;
    }
    BOOL yes = 1;
    setsockopt(sock, SOL_SOCKET, SO_BROADCAST, (const char*)&yes, sizeof(yes));
    setsockopt(sock, SOL_SOCKET, SO_REUSEADDR, (const char*)&yes, sizeof(yes));
    DWORD tv = 200;
    setsockopt(sock, SOL_SOCKET, SO_RCVTIMEO, (const char*)&tv, sizeof(tv));

    sockaddr_in local{};
    local.sin_family = AF_INET;
    local.sin_port = htons(0);
    local.sin_addr.s_addr = htonl(INADDR_ANY);
    if (bind(sock, (sockaddr*)&local, sizeof(local)) == SOCKET_ERROR) {
        closesocket(sock);
        WSACleanup();
        out->error = "UDP bind failed";
        out->elapsed_ms = (int)(GetTickCount() - t0);
        return false;
    }

    std::string r = range;
    while (!r.empty() && (r.back() == ' ' || r.back() == '\t')) r.pop_back();
    if (r.empty() || !_stricmp(r.c_str(), "local") || r == "*" || !_stricmp(r.c_str(), "broadcast")) {
        send_local_queries(sock, net);
    } else if (!_stricmp(r.c_str(), "self") || !_stricmp(r.c_str(), "localhost") ||
               !_stricmp(r.c_str(), "this")) {
        for (const auto& ip : net.ips) {
            if (!is_linklocal_ip(ip)) send_query_both(sock, ip);
        }
        if (!net.preferred.empty()) send_query_both(sock, net.preferred);
    } else {
        std::string bcast;
        if (!subnet_to_broadcast(r, bcast) || is_loopback_ip(bcast)) {
            closesocket(sock);
            WSACleanup();
            out->error = "invalid scan range";
            out->elapsed_ms = (int)(GetTickCount() - t0);
            return false;
        }
        send_query_both(sock, bcast);
    }

    std::map<std::string, LanHost> best;
    ULONGLONG deadline = GetTickCount64() + (ULONGLONG)out->wait_ms;
    char buf[4096];
    while (GetTickCount64() < deadline) {
        sockaddr_in from{};
        int fromlen = sizeof(from);
        int n = recvfrom(sock, buf, (int)sizeof(buf) - 1, 0, (sockaddr*)&from, &fromlen);
        if (n > 0) {
            buf[n] = '\0';
            std::string json = extract_json_payload(buf, n);
            if (!json.empty()) {
                std::string src = ip_to_string(from);
                if (!is_loopback_ip(src)) add_reply(&best, net, src, json);
            }
        } else {
            Sleep(30);
        }
    }

    closesocket(sock);
    WSACleanup();

    out->hosts.reserve(best.size());
    for (auto& kv : best) out->hosts.push_back(kv.second);
    out->elapsed_ms = (int)(GetTickCount() - t0);
    return true;
}

}  // namespace net
}  // namespace sb3
