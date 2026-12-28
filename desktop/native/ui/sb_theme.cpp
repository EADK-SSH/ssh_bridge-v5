// sb_theme.cpp — S86：15 套精选主题 + S89 4 套新主题 + 原生主题 + 控件自绘引擎
// 设计要点：
//   1) 所有颜色集中在一张表里（Theme），切换 = 改索引 + 重刷画刷 + 全树重绘；
//   2) 标准控件（BUTTON/EDIT/COMBOBOX/LISTVIEW(+表头)/TAB/STATUS）用子类化自绘，
//      WM_PRINTCLIENT 也走同一套绘制，保证 PrintWindow 截图与屏幕一致；
//   3) 对话框架（svc/macro/sf/upd/be/seq/chan）只补 CTLCOLOR + ERASEBKGND，控件照样被 attach。
#include "sb_theme.h"

#include <commctrl.h>

#include <cstring>
#include <cmath>
#include <deque>
#include <map>
#include <string>
#include <vector>

// S58：网络设备页两行版式，第二行「端口 · 来源」由 main_window.cpp 填列表时挂好
extern std::vector<std::wstring> g_dev_line2;
extern std::map<std::wstring, std::wstring> g_chan_endpoint;   // 通道列表第二行端点
extern std::map<std::wstring, std::wstring> g_chan_lock_sid;   // 非空=该通道被 Agent 锁住

namespace sb3 {
namespace theme {
namespace {

#define HX(v) RGB(((v) >> 16) & 0xFF, ((v) >> 8) & 0xFF, (v) & 0xFF)

// ======================= 颜色表 =======================
Theme g_t[20] = {
    // 1 墨夜 · 冷峻：中性深色 + GitHub 亮蓝
    {L"墨夜", true,
     HX(0x12141A), HX(0x171A21), HX(0xE6EDF3), HX(0x8B949E), HX(0x2F81F7), HX(0xFFFFFF), HX(0x2A3038),
     HX(0x0D1117), HX(0xE6EDF3),
     HX(0x21262D), HX(0xE6EDF3), HX(0x3A424C), HX(0x30363D), HX(0x1F6FEB),
     HX(0x0F1319), HX(0xE6EDF3), HX(0x141A22), HX(0x1F6FEB), HX(0xFFFFFF), HX(0x1B2027), HX(0x9DA7B2),
     HX(0x15181E), HX(0x9DA7B2), HX(0x1F6FEB), HX(0xFFFFFF),
     HX(0x0B0E13), HX(0x14181F), HX(0xC9D1D9), HX(0x7D8590), HX(0x264F78), HX(0xFFFFFF), HX(0x58A6FF),
     HX(0x3B2E00), HX(0xE3B341), HX(0xE3B341), HX(0x0B0E13),
     HX(0x1A1F26), HX(0xA7B1BC), 0},
    // 2 深海 · 静谧：深海青蓝 + 低饱和护眼
    {L"深海", true,
     HX(0x0B1B2B), HX(0x0F2438), HX(0xCFE8FF), HX(0x7FA3C0), HX(0x00C2FF), HX(0x00131F), HX(0x1B3A55),
     HX(0x081522), HX(0xCFE8FF),
     HX(0x123049), HX(0xCFE8FF), HX(0x1F4A6B), HX(0x17415F), HX(0x00C2FF),
     HX(0x0A1927), HX(0xCFE8FF), HX(0x0E2134), HX(0x135C80), HX(0xE8F7FF), HX(0x11304A), HX(0x8FB6D1),
     HX(0x0D2133), HX(0x8FB6D1), HX(0x00C2FF), HX(0x00131F),
     HX(0x061320), HX(0x0E2437), HX(0xBEE3FF), HX(0x6E92AC), HX(0x0F4A6B), HX(0xE8F7FF), HX(0x00E5FF),
     HX(0x3A2E10), HX(0xFFD166), HX(0xFFD166), HX(0x061320),
     HX(0x0C1F30), HX(0x8FB6D1), 4},
    // 3 松林 · 护眼：森林深绿 + 柔绿强调
    {L"松林", true,
     HX(0x0F1A14), HX(0x14241B), HX(0xD6F5DF), HX(0x86A992), HX(0x39D353), HX(0x06130A), HX(0x24402E),
     HX(0x0B1610), HX(0xD6F5DF),
     HX(0x1A3123), HX(0xD6F5DF), HX(0x2B4C36), HX(0x22402C), HX(0x39D353),
     HX(0x0D1A12), HX(0xD6F5DF), HX(0x122117), HX(0x1F5232), HX(0xE8FFEE), HX(0x16291D), HX(0x93B8A0),
     HX(0x111F16), HX(0x93B8A0), HX(0x39D353), HX(0x06130A),
     HX(0x08110B), HX(0x122017), HX(0xC8E6CF), HX(0x7C9884), HX(0x255F38), HX(0xE8FFEE), HX(0x56FF7E),
     HX(0x30360F), HX(0xD7E85B), HX(0xD7E85B), HX(0x08110B),
     HX(0x0E1B13), HX(0x93B8A0), 3},
    // 4 落日 · 暖光：暖橙余晖 + 深棕底
    {L"落日", true,
     HX(0x22140F), HX(0x2E1B13), HX(0xFFE8D6), HX(0xC59A80), HX(0xFF7A45), HX(0x2A0E05), HX(0x4A2C1D),
     HX(0x180F0B), HX(0xFFE8D6),
     HX(0x3A2317), HX(0xFFE8D6), HX(0x57341F), HX(0x4A2B1B), HX(0xFF7A45),
     HX(0x1B110C), HX(0xFFE8D6), HX(0x261610), HX(0x6B3520), HX(0xFFF3E8), HX(0x2C1A12), HX(0xD8A98C),
     HX(0x20130E), HX(0xD8A98C), HX(0xFF7A45), HX(0x2A0E05),
     HX(0x120A06), HX(0x24150F), HX(0xF2D9C8), HX(0xA6806C), HX(0x6B3520), HX(0xFFF3E8), HX(0xFFB07A),
     HX(0x39320F), HX(0xFFE06B), HX(0xFFE06B), HX(0x120A06),
     HX(0x22140E), HX(0xD8A98C), 0},
    // 5 星云 · 梦幻：暗紫星云 + 薰衣草强调
    {L"星云", true,
     HX(0x17111F), HX(0x21172C), HX(0xEADCFF), HX(0x9E86B8), HX(0xB47CFF), HX(0x14071F), HX(0x352546),
     HX(0x120C18), HX(0xEADCFF),
     HX(0x2A1C3A), HX(0xEADCFF), HX(0x40305A), HX(0x362347), HX(0xB47CFF),
     HX(0x140E1A), HX(0xEADCFF), HX(0x1B1224), HX(0x462B63), HX(0xF3E8FF), HX(0x231830), HX(0xA98CC2),
     HX(0x191020), HX(0xA98CC2), HX(0xB47CFF), HX(0x14071F),
     HX(0x0C0812), HX(0x181022), HX(0xD9CFF2), HX(0x8A7AA3), HX(0x3E2860), HX(0xF3E8FF), HX(0xD6A0FF),
     HX(0x3A1F45), HX(0xFF9CE8), HX(0xFF9CE8), HX(0x0C0812),
     HX(0x1A1322), HX(0xA98CC2), 4},
    // 6 赛博 · 霓虹：近黑底 + 霓虹粉青
    {L"赛博", true,
     HX(0x0A0A10), HX(0x121019), HX(0xE8F6FF), HX(0x7C88A8), HX(0xFF2ED1), HX(0x12000C), HX(0x2A2440),
     HX(0x07070C), HX(0xE8F6FF),
     HX(0x1B1630), HX(0x9EF9FF), HX(0x3A2C66), HX(0x261E45), HX(0xFF2ED1),
     HX(0x0C0B14), HX(0xE8F6FF), HX(0x120F1C), HX(0x7A1358), HX(0xFFEAF8), HX(0x191329), HX(0x9B8AD9),
     HX(0x0F0C16), HX(0x9B8AD9), HX(0xFF2ED1), HX(0x12000C),
     HX(0x05040A), HX(0x120E1D), HX(0xB9F7FF), HX(0x6C7CB0), HX(0x5A0F45), HX(0xFFEAF8), HX(0x00F5FF),
     HX(0x30124A), HX(0xFF6BE8), HX(0x00F5FF), HX(0x05040A),
     HX(0x0D0B15), HX(0x8C7CC8), 2},
    // 7 冰川 · 清爽：冷白冰蓝 + 清爽浅色
    {L"冰川", false,
     HX(0xEEF4F9), HX(0xFFFFFF), HX(0x1B2A3A), HX(0x4E6272), HX(0x1F8ACB), HX(0xFFFFFF), HX(0xCFDDE8),
     HX(0xFFFFFF), HX(0x16222E),
     HX(0xE3EEF6), HX(0x1B2A3A), HX(0xBFD1DF), HX(0xD5E7F3), HX(0xB7DCF0),
     HX(0xFFFFFF), HX(0x1B2A3A), HX(0xF2F8FC), HX(0x1F8ACB), HX(0x191919), HX(0xE6F0F7), HX(0x566877),
     HX(0xE9F2F8), HX(0x5B6E7E), HX(0x1F8ACB), HX(0x191919),
     HX(0xF7FBFE), HX(0xE6F0F7), HX(0x1B2A3A), HX(0x526470), HX(0xBFE0F5), HX(0x0B1926), HX(0x1F8ACB),
     HX(0xFFF3C4), HX(0x6B4E00), HX(0xFFD54A), HX(0x2A1F00),
     HX(0xEAF3F9), HX(0x4A5C6B), 1},
    // 8 纸墨 · 书卷：暖纸墨色 + 朱砂强调
    {L"纸墨", false,
     HX(0xF5F1E8), HX(0xFFFCF5), HX(0x2A2622), HX(0x6B6258), HX(0x9A3B2E), HX(0xFFFFFF), HX(0xDCD5C7),
     HX(0xFFFDF8), HX(0x2A2622),
     HX(0xEDE7DA), HX(0x2A2622), HX(0xCFC7B6), HX(0xE4DBC9), HX(0xD9CDB6),
     HX(0xFFFCF5), HX(0x2A2622), HX(0xF6F1E6), HX(0x9A3B2E), HX(0xFFFFFF), HX(0xEDE7DA), HX(0x6E6558),
     HX(0xEFE9DC), HX(0x6E6558), HX(0x9A3B2E), HX(0xFFFFFF),
     HX(0xFBF8F0), HX(0xEFE9DC), HX(0x2C2A26), HX(0x635B4D), HX(0xE8D9C4), HX(0x2A2622), HX(0x9A3B2E),
     HX(0xFFF0B8), HX(0x5E4400), HX(0xFFD27A), HX(0x2A1A00),
     HX(0xEFE9DC), HX(0x5C5347), 1},
    // 9 樱粉 · 柔和：浅粉玫瑰 + 柔和友好
    {L"樱粉", false,
     HX(0xFDF1F4), HX(0xFFF9FB), HX(0x3A2027), HX(0x7A5764), HX(0xE0547C), HX(0xFFFFFF), HX(0xEBD3DA),
     HX(0xFFFFFF), HX(0x3A2027),
     HX(0xF6E4E9), HX(0x3A2027), HX(0xE3C6CF), HX(0xF0D5DD), HX(0xE9BFCC),
     HX(0xFFF9FB), HX(0x3A2027), HX(0xFCEDF1), HX(0xE0547C), HX(0x191919), HX(0xF7E7EC), HX(0x805B66),
     HX(0xFAECF0), HX(0x87606C), HX(0xE0547C), HX(0x191919),
     HX(0xFFFAFB), HX(0xF7E7EC), HX(0x2E1B21), HX(0x6F4F59), HX(0xFADCE4), HX(0x3A2027), HX(0x9A3B2E),
     HX(0xFFF1B8), HX(0x644600), HX(0xFFCF6B), HX(0x2E1E00),
     HX(0xFBEDF1), HX(0x7A5561), 1},
    // 10 薄荷 · 清新：浅薄荷 + 翠绿强调
    {L"薄荷", false,
     HX(0xEDF7F2), HX(0xFFFFFF), HX(0x14322A), HX(0x3D6659), HX(0x10A578), HX(0xFFFFFF), HX(0xCBDFD8),
     HX(0xFFFFFF), HX(0x14322A),
     HX(0xE1F2EB), HX(0x14322A), HX(0xBEDCD1), HX(0xD2EBE1), HX(0xBDE6D8),
     HX(0xFFFFFF), HX(0x14322A), HX(0xF1FAF6), HX(0x12B886), HX(0x333333), HX(0xE6F5EE), HX(0x4D7369),
     HX(0xE9F7F1), HX(0x4D7369), HX(0x12B886), HX(0x333333),
     HX(0xF7FDFA), HX(0xE6F5EE), HX(0x153A31), HX(0x4B6F62), HX(0xC7EBDD), HX(0x0B241D), HX(0x12B886),
     HX(0xFFF4BC), HX(0x5F4A00), HX(0xFFD86B), HX(0x2C2000),
     HX(0xEBF8F3), HX(0x4E6E64), 1},
    // 11 岩灰 · 理性：网页「摩羯座·岩灰」移植；中性石墨灰 + 近黑终端，低圆角气质
    {L"岩灰", true,
     HX(0x141414), HX(0x1B1B1B), HX(0xF5F5F5), HX(0xBDBDBD), HX(0x9E9E9E), HX(0x0A0A0A), HX(0x3D3D3D),
     HX(0x2A2A2A), HX(0xF5F5F5),
     HX(0x363636), HX(0xF5F5F5), HX(0x555555), HX(0x454545), HX(0x2E2E2E),
     HX(0x1E1E1E), HX(0xF5F5F5), HX(0x242424), HX(0x9E9E9E), HX(0x0A0A0A), HX(0x2A2A2A), HX(0xE0E0E0),
     HX(0x202020), HX(0xBDBDBD), HX(0x333333), HX(0xF5F5F5),
     HX(0x0A0A0A), HX(0x1B1B1B), HX(0xBDBDBD), HX(0x8A8A8A), HX(0x9E9E9E), HX(0x0A0A0A), HX(0xF5F5F5),
     HX(0x3D3D20), HX(0xE6D26A), HX(0xE6D26A), HX(0x1A1700),
     HX(0x202020), HX(0xBDBDBD), 0},
    // 12 午夜霓虹 · 冷光：深海军蓝 + 青/紫双霓虹，保留网页高对比冷光感
    {L"午夜霓虹", true,
     HX(0x050816), HX(0x0C1121), HX(0xEAF3FF), HX(0x95A5CE), HX(0x22D3EE), HX(0x041018), HX(0x263552),
     HX(0x0B111F), HX(0xF6FBFF),
     HX(0x121A2E), HX(0xEAF3FF), HX(0x263A5C), HX(0x1B2A48), HX(0x0E3B4A),
     HX(0x0A0F1C), HX(0xEAF3FF), HX(0x0E1527), HX(0x22D3EE), HX(0x041018), HX(0x0C1121), HX(0xC6D4FF),
     HX(0x0C1121), HX(0x95A5CE), HX(0x0E4A5C), HX(0xF6FBFF),
     HX(0x03050F), HX(0x0C1121), HX(0xD8F5FF), HX(0x7D90B5), HX(0x22D3EE), HX(0x041018), HX(0x22D3EE),
     HX(0x3A2E10), HX(0xFFD166), HX(0xFFD166), HX(0x061320),
     HX(0x0C1121), HX(0x95A5CE), 2},
    // 13 紫曜奢夜 · 醇紫：深紫夜色 + 薰衣草强调；压暗网页浅色渐变底，桌面端保持纯暗场
    {L"紫曜奢夜", true,
     HX(0x160A2F), HX(0x1D1035), HX(0xF5EFFF), HX(0xB6A7D8), HX(0xC084FC), HX(0x190B2E), HX(0x4A346B),
     HX(0x1D1035), HX(0xF5EFFF),
     HX(0x2B1947), HX(0xF5EFFF), HX(0x6B4B99), HX(0x3D235E), HX(0x5B2C91),
     HX(0x1A0E2C), HX(0xF5EFFF), HX(0x211236), HX(0xC084FC), HX(0x190B2E), HX(0x2B1947), HX(0xE9D5FF),
     HX(0x1D1035), HX(0xB6A7D8), HX(0x3A2060), HX(0xF5EFFF),
     HX(0x130A25), HX(0x241338), HX(0xF2E8FF), HX(0xA08BC4), HX(0xC084FC), HX(0x190B2E), HX(0xE9D5FF),
     HX(0x3A2E10), HX(0xFFD166), HX(0xFFD166), HX(0x061320),
     HX(0x241338), HX(0xB6A7D8), 4},
    // 14 驾驶舱琥珀 · 仪表：近黑棕底 + 琥珀单色 HUD；终端同色高亮，零圆角硬朗风
    {L"驾驶舱琥珀", true,
     HX(0x0B0904), HX(0x120E06), HX(0xFFD27A), HX(0xB8893A), HX(0xFFB000), HX(0x120E06), HX(0x4A3510),
     HX(0x0C0A05), HX(0xFFD27A),
     HX(0x1A1408), HX(0xFFD27A), HX(0x5C430F), HX(0x2A200A), HX(0x3D2B08),
     HX(0x0F0C05), HX(0xFFD27A), HX(0x151007), HX(0xFF9800), HX(0x120E06), HX(0x1A1408), HX(0xFFD27A),
     HX(0x120E06), HX(0xB8893A), HX(0x2A1D08), HX(0xFFD27A),
     HX(0x050401), HX(0x120E06), HX(0xFFB000), HX(0xA66F1F), HX(0xFF9800), HX(0x120E06), HX(0xFFB000),
     HX(0x3A2E00), HX(0xFFE082), HX(0xFFC107), HX(0x1A1400),
     HX(0x120E06), HX(0xB8893A), 0},
    // 15 蓝图工台 · 工程：深蓝图纸底 + 冰蓝线框；黄色选中块模拟工程蓝图标注
    {L"蓝图工台", true,
     HX(0x081F36), HX(0x0B2A4A), HX(0xE6F4FF), HX(0x8EB9D8), HX(0x7EC8FF), HX(0x061A2C), HX(0x285A80),
     HX(0x0C2F4F), HX(0xE6F4FF),
     HX(0x0F3A62), HX(0xE6F4FF), HX(0x3E7FA8), HX(0x164A78), HX(0x2B6C96),
     HX(0x092641), HX(0xE6F4FF), HX(0x0C2F4F), HX(0x7EC8FF), HX(0x061A2C), HX(0x0F3A62), HX(0xD7ECFF),
     HX(0x0C2F4F), HX(0x8EB9D8), HX(0x164A78), HX(0xE6F4FF),
     HX(0x071E33), HX(0x0B2A4A), HX(0xD7ECFF), HX(0x8EB9D8), HX(0xFFE082), HX(0x071E33), HX(0x7EC8FF),
     HX(0x3A2E00), HX(0xFFE082), HX(0xFFC107), HX(0x1A1400),
     HX(0x0B2A4A), HX(0x8EB9D8), 2},
    // 16 晨雾青瓷 · 温润：雨后青瓷灰绿 + 稻纸白，低饱和、长阅读不刺眼
    {L"晨雾青瓷", false,
     HX(0xE9F0EA), HX(0xF9FCF8), HX(0x1E2B26), HX(0x65766F), HX(0x4F7A69), HX(0xFFFFFF), HX(0xC8D8CF),
     HX(0xFDFEFC), HX(0x1E2B26),
     HX(0xDDEAE2), HX(0x2A3D34), HX(0xB8CEC2), HX(0xEAF4ED), HX(0xCCDCD2),
     HX(0xFBFDF9), HX(0x1E2B26), HX(0xF1F7F1), HX(0x4F7A69), HX(0xFFFFFF), HX(0xDBE9E0), HX(0x2A4035),
     HX(0xE4EFE7), HX(0x4D6257), HX(0xFDFEFC), HX(0x173027),
     HX(0x0D1814), HX(0xDAE9E1), HX(0xD6E7DD), HX(0x7D9588), HX(0x39604F), HX(0xF7FFFA), HX(0x9ED3B8),
     HX(0xEFF7D8), HX(0x4A5218), HX(0xD8E9A3), HX(0x2E350B),
     HX(0xE2EDE6), HX(0x52665B), 1},
    // 17 黑金歌剧 · 奢夜：暖黑丝绒 + 香槟金按钮 + 勃艮第选中，金色只做点睛
    {L"黑金歌剧", true,
     HX(0x14100B), HX(0x1B1610), HX(0xF4E7D0), HX(0xA99A83), HX(0xC9A45E), HX(0x1D1409), HX(0x463A28),
     HX(0x15110C), HX(0xF4E7D0),
     HX(0x241D15), HX(0xD6B77E), HX(0x513F27), HX(0x30261B), HX(0x3D3020),
     HX(0x15110C), HX(0xEFE2CD), HX(0x1A150F), HX(0x6A3E45), HX(0xFFF3DF), HX(0x201A13), HX(0xD9C39B),
     HX(0x1D1812), HX(0xAD9B7F), HX(0x15110C), HX(0xF4E7D0),
     HX(0x080706), HX(0x231A11), HX(0xE7D8BF), HX(0x97846A), HX(0x513A20), HX(0xFFF4D9), HX(0xDEB96A),
     HX(0x3B2F10), HX(0xFFE6A3), HX(0x5A4718), HX(0xFFF2C4),
     HX(0x1F1812), HX(0xC9B38D), 0},
    // 18 海盐苏打 · 清透：海盐白 + 海玻璃青绿，珊瑚色只用于焦点/选中，清亮不单调
    {L"海盐苏打", false,
     HX(0xF4F9F8), HX(0xFFFFFF), HX(0x14302E), HX(0x657F7C), HX(0xB94A38), HX(0xFFFFFF), HX(0xD4E4E1),
     HX(0xFFFFFF), HX(0x14302E),
     HX(0xE6F2F0), HX(0x234744), HX(0xC0D6D2), HX(0xF0FAF8), HX(0xD4E7E3),
     HX(0xFFFFFF), HX(0x14302E), HX(0xF5FAF9), HX(0xB94A38), HX(0xFFFFFF), HX(0xDCEFEA), HX(0x1F4E49),
     HX(0xE8F4F1), HX(0x4F6F6B), HX(0xFFFFFF), HX(0x14302E),
     HX(0x071B1C), HX(0xD7EBE6), HX(0xD4EEEA), HX(0x739994), HX(0x1E6E70), HX(0xFFFFFF), HX(0x5BD6C9),
     HX(0xFFF1C6), HX(0x5F4600), HX(0xFFD676), HX(0x2C1E00),
     HX(0xE4F2EE), HX(0x4C6C67), 1},
    // 19 暮光玫瑰 · 私语：暗紫褐夜色 + 灰玫瑰，低饱和不甜腻；适合夜间长时间看终端
    {L"暮光玫瑰", true,
     HX(0x2A1721), HX(0x34212C), HX(0xF4E4E9), HX(0xB89CA8), HX(0xE5A3AE), HX(0x2E121A), HX(0x614251),
     HX(0x23141D), HX(0xF4E4E9),
     HX(0x402632), HX(0xF2DEE4), HX(0x6B4A57), HX(0x4B303C), HX(0x553A46),
     HX(0x23141D), HX(0xF3E1E6), HX(0x2C1A23), HX(0x95566A), HX(0xFFF4F7), HX(0x3D2633), HX(0xE1B9C5),
     HX(0x34212C), HX(0xBC96A4), HX(0x23141D), HX(0xF4E4E9),
     HX(0x130A10), HX(0x3A1F2A), HX(0xEAD5DC), HX(0xA2818D), HX(0x6A3849), HX(0xFFEFF4), HX(0xF3A9B5),
     HX(0x3C1F2B), HX(0xFFD9E2), HX(0x5B3040), HX(0xFFEDF2),
     HX(0x3D2633), HX(0xD0AAB4), 4},
};

// 系统主题不参与精选主题的配色/对比度约束；它完全由 Windows 系统色决定。
// 全部颜色直接取 Windows 系统色（用户改了系统强调色/高对比模式也会跟着变），
// 按钮在 paint_button 里改用 DrawFrameControl 画成系统 3D 立体按钮，
// 这样切到它就是 S43 之前那版「原生窗口」的观感：浅灰外壳、白底列表、
// 系统蓝选中、深色终端。
Theme make_sys_theme() {
    Theme t{};
    t.name = L"默认（系统）";
    t.dark = false;
    t.win = GetSysColor(COLOR_BTNFACE);
    t.panel = GetSysColor(COLOR_BTNFACE);
    t.text = GetSysColor(COLOR_BTNTEXT);
    t.dim = GetSysColor(COLOR_GRAYTEXT);
    t.accent = GetSysColor(COLOR_HOTLIGHT);
    t.accentText = RGB(0xFF, 0xFF, 0xFF);
    t.line = GetSysColor(COLOR_BTNSHADOW);
    t.editBg = GetSysColor(COLOR_WINDOW);
    t.editText = GetSysColor(COLOR_WINDOWTEXT);
    t.btnBg = GetSysColor(COLOR_BTNFACE);
    t.btnText = GetSysColor(COLOR_BTNTEXT);
    t.btnEdge = GetSysColor(COLOR_BTNSHADOW);
    t.btnHot = GetSysColor(COLOR_BTNFACE);
    t.btnDown = GetSysColor(COLOR_BTNSHADOW);
    t.listBg = GetSysColor(COLOR_WINDOW);
    t.listText = GetSysColor(COLOR_WINDOWTEXT);
    t.listAlt = GetSysColor(COLOR_WINDOW);
    t.selBg = GetSysColor(COLOR_HIGHLIGHT);
    t.selText = GetSysColor(COLOR_HIGHLIGHTTEXT);
    t.headBg = GetSysColor(COLOR_BTNFACE);
    t.headText = GetSysColor(COLOR_BTNTEXT);
    t.tabBg = GetSysColor(COLOR_BTNFACE);
    t.tabText = GetSysColor(COLOR_BTNTEXT);
    t.tabSelBg = GetSysColor(COLOR_WINDOW);
    t.tabSelText = GetSysColor(COLOR_BTNTEXT);
    // 终端正文保持 S42 那版的原生观感：黑底 + 浅灰字；会话头条带用系统浅灰，
    // 免得浅色外壳里突然横着一条黑带（header 文字在 main_window 里按 native 用深色）
    t.termBg = RGB(0x0C, 0x0C, 0x0C);
    t.termHead = GetSysColor(COLOR_BTNFACE);
    t.termText = RGB(0xD8, 0xD8, 0xD8);
    t.termDim = RGB(0x90, 0x90, 0x90);
    t.termSelBg = RGB(0x26, 0x4F, 0x78);
    t.termSelText = RGB(0xFF, 0xFF, 0xFF);
    t.caret = RGB(0xFF, 0xFF, 0xFF);
    t.findBg = RGB(0xFF, 0xF1, 0xC0);
    t.findText = RGB(0x5E, 0x46, 0x00);
    t.findCurBg = RGB(0xFF, 0xD2, 0x76);
    t.findCurText = RGB(0x2A, 0x1D, 0x00);
    t.statusBg = GetSysColor(COLOR_BTNFACE);
    t.statusText = GetSysColor(COLOR_BTNTEXT);
    t.ansiSet = 0;
    t.native = true;
    return t;
}

bool g_sys_ready = false;
void ensure_sys_theme() {
    if (g_sys_ready) return;
    g_sys_ready = true;
    g_t[(sizeof(g_t) / sizeof(g_t[0]) - 1)] = make_sys_theme();   // 数组最后一项就是它
}

// ANSI 16 色套系
const COLORREF kAnsi[5][16] = {
    // 0 经典暗底（沿用 S21 既有取值）
    {HX(0x000000), HX(0xCD0000), HX(0x00CD00), HX(0xCDCD00), HX(0x0000EE), HX(0xCD00CD),
     HX(0x00CDCD), HX(0xE5E5E5), HX(0x7F7F7F), HX(0xFF6B6B), HX(0x5FFF87), HX(0xFFFF5F),
     HX(0x5C5CFF), HX(0xFF5FFF), HX(0x5FFFFF), HX(0xFFFFFF)},
    // 1 浅底（加深，保证白底可读）
    {HX(0x2A2A2A), HX(0xB3261E), HX(0x2E7D32), HX(0x8A6D00), HX(0x1A4FBF), HX(0x8A3FA0),
     HX(0x1F7A7A), HX(0x555555), HX(0x767676), HX(0xD32F2F), HX(0x388E3C), HX(0xA6790A),
     HX(0x2A63D8), HX(0xB050C0), HX(0x2B8E8E), HX(0x333333)},
    // 2 霓虹
    {HX(0x101018), HX(0xFF3B5C), HX(0x00FF9C), HX(0xFFE05C), HX(0x4D7CFF), HX(0xFF3BF0),
     HX(0x00E5FF), HX(0xC8D8FF), HX(0x6A6A88), HX(0xFF7A91), HX(0x66FFC2), HX(0xFFF08A),
     HX(0x8AA8FF), HX(0xFF8AF5), HX(0x8AF0FF), HX(0xFFFFFF)},
    // 3 荧绿
    {HX(0x001400), HX(0x00C853), HX(0x33FF66), HX(0xB8FF3A), HX(0x00B8A0), HX(0x9BFF33),
     HX(0x00FFB0), HX(0xB6FFB6), HX(0x4E9A52), HX(0x66FF7A), HX(0x9BFF9B), HX(0xDCFF7A),
     HX(0x66FFD0), HX(0xD0FF66), HX(0xAAFFD0), HX(0xE8FFE8)},
    // 4 紫调
    {HX(0x0C0812), HX(0xFF5C7A), HX(0x5CE8A0), HX(0xF2D75C), HX(0x7C9BFF), HX(0xE06BFF),
     HX(0x5CE8E8), HX(0xD8CCF0), HX(0x8A7AA3), HX(0xFF9BB0), HX(0x8AF0C0), HX(0xFFF0A0),
     HX(0xAFC2FF), HX(0xF0A8FF), HX(0xA8F0F0), HX(0xFFFFFF)},
};

int g_idx = 0;
HWND g_main = nullptr;
HBRUSH g_brWin = nullptr, g_brPanel = nullptr, g_brEdit = nullptr, g_brList = nullptr;
// S43 诊断计数：确认 CTLCOLOR / NM_CUSTOMDRAW 真的到达壳
int g_ctl_hits = 0, g_cd_hits = 0, g_sel_items = 0, g_item_paints = 0;
// S45 诊断：弹出菜单链路（转换 / 测量 / 绘制）
int g_menu_conv = 0, g_menu_meas = 0, g_menu_draw = 0;

const wchar_t* kHotProp = L"SB43Hot";

// ======================= 画刷 =======================
void make_brushes() {
    if (g_brWin) DeleteObject(g_brWin);
    if (g_brPanel) DeleteObject(g_brPanel);
    if (g_brEdit) DeleteObject(g_brEdit);
    if (g_brList) DeleteObject(g_brList);
    const Theme& t = g_t[g_idx];
    g_brWin = CreateSolidBrush(t.win);
    g_brPanel = CreateSolidBrush(t.panel);
    g_brEdit = CreateSolidBrush(t.editBg);
    g_brList = CreateSolidBrush(t.listBg);
}

// ======================= 绘制小工具 =======================
void fill(HDC dc, RECT rc, COLORREF c) {
    HBRUSH b = CreateSolidBrush(c);
    FillRect(dc, &rc, b);
    DeleteObject(b);
}

void frame(HDC dc, RECT rc, COLORREF c) {
    HBRUSH b = CreateSolidBrush(c);
    FrameRect(dc, &rc, b);
    DeleteObject(b);
}

void rrect(HDC dc, RECT rc, COLORREF fillc, COLORREF edge, int rad) {
    int w = rc.right - rc.left;
    int h = rc.bottom - rc.top;
    if (w <= 0 || h <= 0) return;
    int r = rad;
    if (r > w / 2) r = w / 2;
    if (r > h / 2) r = h / 2;
    if (r <= 1) {
        fill(dc, rc, fillc);
        if (edge != fillc) frame(dc, rc, edge);
        return;
    }

    // S91：圆角用 Region 填充。不用 GDI RoundRect/折线画笔——奇偶尺寸易断边露白。
    // edge==fillc 时不 Frame（空闲无描边）；悬停/按下才 1px FrameRgn。
    HRGN rgn = CreateRoundRectRgn(rc.left, rc.top, rc.right, rc.bottom, r * 2, r * 2);
    if (!rgn) {
        fill(dc, rc, fillc);
        if (edge != fillc) frame(dc, rc, edge);
        return;
    }
    HBRUSH fb = CreateSolidBrush(fillc);
    FillRgn(dc, rgn, fb);
    DeleteObject(fb);
    if (edge != fillc) {
        HBRUSH eb = CreateSolidBrush(edge);
        FrameRgn(dc, rgn, eb, 1, 1);
        DeleteObject(eb);
    }
    DeleteObject(rgn);
}

std::wstring ctl_text(HWND h) {
    int n = GetWindowTextLengthW(h);
    std::wstring s((size_t)n + 1, L'\0');
    if (n > 0) GetWindowTextW(h, (LPWSTR)s.data(), n + 1);
    s.resize((size_t)(n > 0 ? n : 0));
    return s;
}

HFONT ctl_font(HWND h) {
    HFONT f = (HFONT)SendMessageW(h, WM_GETFONT, 0, 0);
    if (!f) f = (HFONT)GetStockObject(DEFAULT_GUI_FONT);
    return f;
}

void text_at(HDC dc, const std::wstring& s, RECT rc, COLORREF c, UINT fmt, HFONT f) {
    HGDIOBJ of = SelectObject(dc, f);
    SetBkMode(dc, TRANSPARENT);
    SetTextColor(dc, c);
    DrawTextW(dc, s.c_str(), (int)s.size(), &rc, fmt);
    SelectObject(dc, of);
}

COLORREF dimmed(COLORREF c, COLORREF bg) {
    // 简单亮度混合：往背景方向压 55%，用于禁用态文字
    return RGB((GetRValue(c) * 45 + GetRValue(bg) * 55) / 100,
               (GetGValue(c) * 45 + GetGValue(bg) * 55) / 100,
               (GetBValue(c) * 45 + GetBValue(bg) * 55) / 100);
}

// 控件所在“底板色”：主窗里的控件铺在 win 上，对话框里的控件铺在 panel 上
COLORREF host_bg(HWND h) {
    HWND p = GetParent(h);
    if (p == g_main) return g_t[g_idx].win;
    return g_t[g_idx].panel;
}

// ======================= BUTTON =======================
void paint_button(HWND h, HDC dc) {
    const Theme& t = g_t[g_idx];
    RECT rc;
    GetClientRect(h, &rc);
    LONG st = GetWindowLongPtrW(h, GWL_STYLE);
    int type = (int)(st & BS_TYPEMASK);
    bool en = IsWindowEnabled(h) != FALSE;
    bool pressed = (SendMessageW(h, BM_GETSTATE, 0, 0) & BST_PUSHED) != 0;
    bool hot = GetPropW(h, kHotProp) != nullptr;
    COLORREF bg = host_bg(h);
    HFONT f = ctl_font(h);
    std::wstring txt = ctl_text(h);

    // 复选框 / 单选 / 三态
    if (type == BS_CHECKBOX || type == BS_AUTOCHECKBOX || type == BS_3STATE ||
        type == BS_AUTO3STATE || type == BS_RADIOBUTTON || type == BS_AUTORADIOBUTTON) {
        fill(dc, rc, bg);
        int chk = (int)SendMessageW(h, BM_GETCHECK, 0, 0);
        int dpi = 96;
        int box = MulDiv(13, dpi, 96);
        int cy = (rc.bottom + rc.top) / 2;
        RECT br = {rc.left + 2, cy - box / 2, rc.left + 2 + box, cy - box / 2 + box};
        bool radio = (type == BS_RADIOBUTTON || type == BS_AUTORADIOBUTTON);
        COLORREF on = en ? t.accent : t.dim;
        if (radio) {
            HBRUSH b2 = CreateSolidBrush(t.editBg);
            FillRect(dc, &br, b2);
            DeleteObject(b2);
            HPEN p = CreatePen(PS_SOLID, 1, on);
            HGDIOBJ op = SelectObject(dc, p);
            HGDIOBJ ob = SelectObject(dc, GetStockObject(NULL_BRUSH));
            Ellipse(dc, br.left, br.top, br.right, br.bottom);
            SelectObject(dc, ob);
            SelectObject(dc, op);
            DeleteObject(p);
            if (chk == BST_CHECKED) {
                InflateRect(&br, -4, -4);
                HBRUSH b3 = CreateSolidBrush(on);
                HGDIOBJ ob2 = SelectObject(dc, b3);
                HGDIOBJ op2 = SelectObject(dc, GetStockObject(NULL_PEN));
                Ellipse(dc, br.left, br.top, br.right, br.bottom);
                SelectObject(dc, ob2);
                SelectObject(dc, op2);
                DeleteObject(b3);
            }
        } else {
            fill(dc, br, t.editBg);
            frame(dc, br, on);
            if (chk == BST_CHECKED || chk == BST_INDETERMINATE) {
                RECT ir = br;
                InflateRect(&ir, -3, -3);
                if (chk == BST_INDETERMINATE) {
                    RECT mr = ir;
                    mr.top = (ir.top + ir.bottom) / 2 - 1;
                    mr.bottom = mr.top + 2;
                    fill(dc, mr, on);
                } else {
                    HPEN p = CreatePen(PS_SOLID, 2, on);
                    HGDIOBJ op = SelectObject(dc, p);
                    MoveToEx(dc, ir.left, (ir.top + ir.bottom) / 2, nullptr);
                    LineTo(dc, ir.left + (ir.right - ir.left) / 3, ir.bottom - 1);
                    LineTo(dc, ir.right - 1, ir.top + 1);
                    SelectObject(dc, op);
                    DeleteObject(p);
                }
            }
        }
        RECT tr = rc;
        tr.left = br.right + 6;
        text_at(dc, txt, tr, en ? t.text : dimmed(t.text, bg),
                DT_LEFT | DT_VCENTER | DT_SINGLELINE, f);
        return;
    }
    // 分组框
    if (type == BS_GROUPBOX) {
        fill(dc, rc, bg);
        RECT fr = rc;
        fr.top += 8;
        frame(dc, fr, t.line);
        RECT tr = {rc.left + 8, rc.top, rc.right - 4, rc.top + 18};
        text_at(dc, txt, tr, t.dim, DT_LEFT | DT_TOP | DT_SINGLELINE, f);
        return;
    }

    // 普通按钮
    // S60c：默认（系统）主题 —— 用 DrawFrameControl 画成系统立体按钮，
    //       这样切回原生外观时按钮不是「扁平圆角」，而是当年那版 3D 灰按钮。
    if (t.native) {
        fill(dc, rc, bg);
        RECT br = rc;
        UINT fcs = DFCS_BUTTONPUSH;
        if (pressed) fcs |= DFCS_PUSHED;
        if (!en) fcs |= DFCS_INACTIVE;
        DrawFrameControl(dc, &br, DFC_BUTTON, fcs);
        RECT tr = rc;
        if (pressed) OffsetRect(&tr, 1, 1);
        text_at(dc, txt, tr, en ? t.btnText : t.dim,
                DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS, f);
        return;
    }
    COLORREF cbg = en ? (pressed ? t.btnDown : (hot ? t.btnHot : t.btnBg)) : t.btnBg;
    // 空闲不描边（边色=底色），避免深色主题下 btnEdge 发白像残线；悬停/按下才用强调色描边。
    COLORREF cedge = !en ? t.line : ((pressed || hot) ? t.accent : cbg);
    COLORREF ctext = en ? t.btnText : dimmed(t.text, cbg);
    if (pressed && t.dark) ctext = t.accentText;
    // 先铺宿主底：圆角外侧扇形必须是主题色，否则会露出系统白底（工具栏白角/底边白线）。
    fill(dc, rc, bg);
    rrect(dc, rc, cbg, cedge, 4);
    RECT tr = rc;
    text_at(dc, txt, tr, ctext, DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS, f);
}

static bool forward_cfg_wheel(HWND h, UINT m, WPARAM wp, LPARAM lp) {
    if (m != WM_MOUSEWHEEL) return false;
    HWND root = GetAncestor(h, GA_ROOT);
    if (!root) return false;
    wchar_t pcls[64] = {0};
    GetClassNameW(root, pcls, 64);
    if (wcscmp(pcls, L"SB3_GlobalCfgDlg") != 0) return false;
    wchar_t cls[64] = {0};
    GetClassNameW(h, cls, 64);
    LONG st = GetWindowLongPtrW(h, GWL_STYLE);
    if (_wcsicmp(cls, L"Edit") == 0 && (st & ES_MULTILINE)) return false;
    SendMessageW(root, WM_MOUSEWHEEL, wp, lp);
    return true;
}

LRESULT CALLBACK btn_sub(HWND h, UINT m, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (forward_cfg_wheel(h, m, wp, lp)) return 0;
    switch (m) {
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(h, &ps);
            paint_button(h, dc);
            EndPaint(h, &ps);
            return 0;
        }
        case WM_PRINTCLIENT: {
            paint_button(h, (HDC)wp);
            return 0;
        }
        case WM_ERASEBKGND:
            return 1;
        case WM_MOUSEMOVE: {
            if (!GetPropW(h, kHotProp)) {
                SetPropW(h, kHotProp, (HANDLE)1);
                InvalidateRect(h, nullptr, FALSE);
                TRACKMOUSEEVENT tme{sizeof(tme), TME_LEAVE, h, 0};
                TrackMouseEvent(&tme);
            }
            break;
        }
        case WM_MOUSELEAVE: {
            RemovePropW(h, kHotProp);
            InvalidateRect(h, nullptr, FALSE);
            break;
        }
        case WM_LBUTTONDOWN:
        case WM_LBUTTONUP:
        case WM_SETFOCUS:
        case WM_KILLFOCUS:
        case BM_SETCHECK:
        case WM_ENABLE:
            break;   // 交给默认处理，再补一次重绘
        default:
            break;
    }
    LRESULT r = DefSubclassProc(h, m, wp, lp);
    if (m == WM_LBUTTONDOWN || m == WM_LBUTTONUP || m == WM_SETFOCUS || m == WM_KILLFOCUS ||
        m == BM_SETCHECK || m == BM_SETSTATE || m == WM_ENABLE)
        InvalidateRect(h, nullptr, FALSE);
    return r;
}

// ======================= 滚动条着色（Edit / 终端共用） =======================
// 系统滚动条由 uxtheme 画，DarkMode_Explorer 在 Win11 上仍常是浅色。只盖 NC 绘制。
void paint_scroll_nc_impl(HWND h, bool term) {
    const Theme& t = g_t[g_idx];
    COLORREF track = term ? t.termBg : t.editBg;
    COLORREF arrow_bg = term ? t.termHead : t.panel;
    COLORREF arrow_fg = term ? t.termDim : t.dim;
    COLORREF thumb = term ? t.termHead : t.btnBg;
    COLORREF edge = t.line;
    LONG_PTR style = GetWindowLongPtrW(h, GWL_STYLE);
    bool vs = (style & WS_VSCROLL) != 0;
    bool hs = (style & WS_HSCROLL) != 0;
    RECT wr;
    GetWindowRect(h, &wr);
    int ww = wr.right - wr.left, wh = wr.bottom - wr.top;
    if (ww <= 0 || wh <= 0) return;
    POINT p0 = {0, 0};
    ClientToScreen(h, &p0);
    int cl = p0.x - wr.left, ct = p0.y - wr.top;
    RECT cr;
    GetClientRect(h, &cr);
    int cbw = cr.right - cr.left, cbh = cr.bottom - cr.top;

    HDC dc = GetWindowDC(h);
    if (!dc) return;
    RECT all = {0, 0, ww, wh};

    int sbw = 0, sbh = 0;
    int x0 = cl + cbw, y0 = ct + cbh;
    if (vs) {
        sbw = GetSystemMetrics(SM_CXVSCROLL);
        if (sbw < 12) sbw = 17;
        if (x0 + sbw > ww) sbw = ww - x0;
        if (sbw < 4) sbw = 4;
    }
    if (hs) {
        sbh = GetSystemMetrics(SM_CYHSCROLL);
        if (sbh < 12) sbh = 17;
        if (y0 + sbh > wh) sbh = wh - y0;
        if (sbh < 4) sbh = 4;
    }

    // 客户区外四边 + 右下角交接：铺边框色，盖掉系统浅灰
    {
        RECT ring[5] = {{0, 0, cl, wh},
                        {x0 + sbw, 0, ww, wh},
                        {cl, 0, x0 + sbw, ct},
                        {cl, y0 + sbh, x0 + sbw, wh},
                        {x0, y0, x0 + sbw, y0 + sbh}};
        for (RECT& r : ring) {
            if (r.right > r.left && r.bottom > r.top) fill(dc, r, edge);
        }
    }

    auto tri = [&](RECT r, int dir) {
        // dir: 0=up 1=down 2=left 3=right
        int cx = (r.left + r.right) / 2, cy = (r.top + r.bottom) / 2;
        POINT pt[3];
        if (dir == 1) {
            pt[0] = {cx - 5, cy - 3}; pt[1] = {cx + 5, cy - 3}; pt[2] = {cx, cy + 4};
        } else if (dir == 0) {
            pt[0] = {cx - 5, cy + 3}; pt[1] = {cx + 5, cy + 3}; pt[2] = {cx, cy - 4};
        } else if (dir == 3) {
            pt[0] = {cx - 3, cy - 5}; pt[1] = {cx - 3, cy + 5}; pt[2] = {cx + 4, cy};
        } else {
            pt[0] = {cx + 3, cy - 5}; pt[1] = {cx + 3, cy + 5}; pt[2] = {cx - 4, cy};
        }
        HBRUSH b = CreateSolidBrush(arrow_fg);
        HGDIOBJ ob = SelectObject(dc, b);
        HGDIOBJ op = SelectObject(dc, GetStockObject(NULL_PEN));
        Polygon(dc, pt, 3);
        SelectObject(dc, ob);
        SelectObject(dc, op);
        DeleteObject(b);
    };

    if (vs) {
        int bot = hs ? y0 : (ct + cbh);
        RECT sb = {x0, ct, x0 + sbw, bot};
        fill(dc, sb, track);
        int aw = sb.right - sb.left;
        if (aw < 16) aw = 16;
        RECT up = {sb.left, sb.top, sb.right, sb.top + aw};
        RECT dn = {sb.left, sb.bottom - aw, sb.right, sb.bottom};
        fill(dc, up, arrow_bg);
        fill(dc, dn, arrow_bg);
        tri(up, 0);
        tri(dn, 1);
        int track_top = up.bottom, track_bot = dn.top;
        if (track_bot > track_top + 8) {
            SCROLLINFO si{};
            si.cbSize = sizeof(si);
            si.fMask = SIF_ALL;
            if (GetScrollInfo(h, SB_VERT, &si) && si.nMax >= si.nMin) {
                int total = si.nMax - si.nMin + 1;
                int page = (int)si.nPage;
                int scrollable = total - page;
                int track_h = track_bot - track_top - 4;
                int thumb_h = track_h;
                if (scrollable > 0 && total > 0)
                    thumb_h = (int)((double)track_h * page / total);
                if (thumb_h < 24) thumb_h = 24;
                if (thumb_h > track_h) thumb_h = track_h;
                int free = track_h - thumb_h;
                int off = 0;
                if (scrollable > 0)
                    off = (int)((double)free * (si.nPos - si.nMin) / scrollable);
                RECT th = {sb.left + 2, track_top + 2 + off, sb.right - 2,
                           track_top + 2 + off + thumb_h};
                rrect(dc, th, thumb, edge, 3);
            }
        }
    }
    if (hs) {
        int right = vs ? x0 : (cl + cbw);
        RECT sb = {cl, y0, right, y0 + sbh};
        fill(dc, sb, track);
        int ah = sb.bottom - sb.top;
        if (ah < 16) ah = 16;
        RECT lf = {sb.left, sb.top, sb.left + ah, sb.bottom};
        RECT rt = {sb.right - ah, sb.top, sb.right, sb.bottom};
        fill(dc, lf, arrow_bg);
        fill(dc, rt, arrow_bg);
        tri(lf, 2);
        tri(rt, 3);
        int track_l = lf.right, track_r = rt.left;
        if (track_r > track_l + 8) {
            SCROLLINFO si{};
            si.cbSize = sizeof(si);
            si.fMask = SIF_ALL;
            if (GetScrollInfo(h, SB_HORZ, &si) && si.nMax >= si.nMin) {
                int total = si.nMax - si.nMin + 1;
                int page = (int)si.nPage;
                int scrollable = total - page;
                int track_w = track_r - track_l - 4;
                int thumb_w = track_w;
                if (scrollable > 0 && total > 0)
                    thumb_w = (int)((double)track_w * page / total);
                if (thumb_w < 24) thumb_w = 24;
                if (thumb_w > track_w) thumb_w = track_w;
                int free = track_w - thumb_w;
                int off = 0;
                if (scrollable > 0)
                    off = (int)((double)free * (si.nPos - si.nMin) / scrollable);
                RECT th = {track_l + 2 + off, sb.top + 2, track_l + 2 + off + thumb_w,
                           sb.bottom - 2};
                rrect(dc, th, thumb, edge, 3);
            }
        }
    }
    frame(dc, all, edge);
    ReleaseDC(h, dc);
}

void paint_edit_nc(HWND h) { paint_scroll_nc_impl(h, false); }

LRESULT CALLBACK edit_sub(HWND h, UINT m, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (forward_cfg_wheel(h, m, wp, lp)) return 0;
    if (m == WM_NCPAINT) {
        LRESULT r = DefSubclassProc(h, m, wp, lp);
        LONG_PTR st = GetWindowLongPtrW(h, GWL_STYLE);
        if (st & WS_VSCROLL) {
            paint_edit_nc(h);   // 系统画的浅色滚动条整块覆盖
        } else {
            HDC dc = GetWindowDC(h);
            if (dc) {
                RECT wr;
                GetWindowRect(h, &wr);
                RECT rc = {0, 0, wr.right - wr.left, wr.bottom - wr.top};
                frame(dc, rc, g_t[g_idx].line);
                ReleaseDC(h, dc);
            }
        }
        return r;
    }
    LRESULT r = DefSubclassProc(h, m, wp, lp);
    // 滚动/重排之后 Edit 会自己把系统浅色滚动条再画一遍（不总走 WM_NCPAINT），
    // 这些消息处理完再盖一次，保证最后落笔的是主题色。
    if (GetWindowLongPtrW(h, GWL_STYLE) & WS_VSCROLL) {
        switch (m) {
            case WM_VSCROLL:
            case WM_HSCROLL:
            case WM_MOUSEWHEEL:
            case WM_KEYDOWN:
            case WM_CHAR:
            case WM_PAINT:
            case WM_SIZE:
            case WM_SETFOCUS:
            case WM_KILLFOCUS:
                paint_edit_nc(h);
                break;
            default:
                break;
        }
    }
    return r;
}
void paint_combo(HWND h, HDC dc) {
    const Theme& t = g_t[g_idx];
    RECT rc;
    GetClientRect(h, &rc);
    fill(dc, rc, t.editBg);
    frame(dc, rc, t.line);
    bool en = IsWindowEnabled(h) != FALSE;
    int sel = (int)SendMessageW(h, CB_GETCURSEL, 0, 0);
    std::wstring s;
    if (sel >= 0) {
        int n = (int)SendMessageW(h, CB_GETLBTEXTLEN, (WPARAM)sel, 0);
        if (n > 0) {
            std::wstring b((size_t)n + 1, L'\0');
            SendMessageW(h, CB_GETLBTEXT, (WPARAM)sel, (LPARAM)b.data());
            b.resize((size_t)n);
            s = b;
        }
    }
    int arrow = 16;
    RECT tr = rc;
    tr.left += 6;
    tr.right -= arrow + 2;
    text_at(dc, s, tr, en ? t.editText : dimmed(t.editText, t.editBg),
            DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS, ctl_font(h));
    // 箭头
    int cx = rc.right - arrow / 2 - 2;
    int cy = (rc.top + rc.bottom) / 2;
    POINT pt[3] = {{cx - 5, cy - 3}, {cx + 5, cy - 3}, {cx, cy + 4}};
    HBRUSH b = CreateSolidBrush(en ? t.dim : t.line);
    HGDIOBJ ob = SelectObject(dc, b);
    HGDIOBJ op = SelectObject(dc, GetStockObject(NULL_PEN));
    Polygon(dc, pt, 3);
    SelectObject(dc, ob);
    SelectObject(dc, op);
    DeleteObject(b);
    // 分隔箭头区
    HPEN p = CreatePen(PS_SOLID, 1, t.line);
    HGDIOBJ op2 = SelectObject(dc, p);
    MoveToEx(dc, rc.right - arrow - 1, rc.top + 1, nullptr);
    LineTo(dc, rc.right - arrow - 1, rc.bottom - 2);
    SelectObject(dc, op2);
    DeleteObject(p);
}

// S53：CBS_DROPDOWN（可编辑型）下拉框没法整窗自绘——里面是真 Edit 子控件，
// 它要的颜色是父窗口（= 这个 ComboBox）回 CTLCOLOR 的，所以得给 ComboBox 挂一个
// 只回颜色、不自绘的子弹：否则深色主题下「串口设备 / 波特率」永远是白底。
// 注：可编辑型 ComboBox 里那个真 Edit 的底色由系统在 ComboBox 内部绘制，
// SetWindowSubclass / GWLP_WNDPROC 都拦不到它（S53 实测两种都试过，仍是白底）。
// 要彻底改只能把这类下拉框改 owner-draw，属于后续阶段的事，这里先保留系统底色。

LRESULT CALLBACK combo_color_sub(HWND h, UINT m, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (forward_cfg_wheel(h, m, wp, lp)) return 0;
    const Theme& t = g_t[g_idx];
    if (m == WM_CTLCOLOREDIT || m == WM_CTLCOLORLISTBOX) {
        HDC dc = (HDC)wp;
        COLORREF bg = (m == WM_CTLCOLOREDIT) ? t.editBg : t.listBg;
        COLORREF fg = (m == WM_CTLCOLOREDIT) ? t.editText : t.listText;
        SetBkMode(dc, OPAQUE);
        SetBkColor(dc, bg);
        SetTextColor(dc, fg);
        return (LRESULT)((m == WM_CTLCOLOREDIT) ? g_brEdit : g_brList);
    }
    if (m == WM_ERASEBKGND) {
        RECT rc;
        GetClientRect(h, &rc);
        fill((HDC)wp, rc, t.editBg);
        return 1;
    }
    return DefSubclassProc(h, m, wp, lp);
}

LRESULT CALLBACK combo_sub(HWND h, UINT m, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (forward_cfg_wheel(h, m, wp, lp)) return 0;
    switch (m) {
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(h, &ps);
            paint_combo(h, dc);
            EndPaint(h, &ps);
            return 0;
        }
        case WM_PRINTCLIENT:
            paint_combo(h, (HDC)wp);
            return 0;
        case WM_ERASEBKGND:
            return 1;
        default:
            break;
    }
    return DefSubclassProc(h, m, wp, lp);
}

// ======================= TAB =======================
void paint_tab(HWND h, HDC dc) {
    const Theme& t = g_t[g_idx];
    RECT rc;
    GetClientRect(h, &rc);
    fill(dc, rc, t.win);
    int n = TabCtrl_GetItemCount(h);
    int cur = TabCtrl_GetCurSel(h);
    HFONT f = ctl_font(h);
    // 先画未选中项，最后画当前项：当前项的圆角和底边不会被相邻页签盖住。
    // 不可见项直接跳过，避免把视口外的文字画回客户区。
    for (int pass = 0; pass < 2; ++pass) {
        for (int i = 0; i < n; ++i) {
            bool sel = (i == cur);
            if (pass == 0 ? sel : !sel) continue;
            RECT ir{};
            if (!TabCtrl_GetItemRect(h, i, &ir)) continue;
            if (ir.right <= rc.left || ir.left >= rc.right || ir.bottom <= rc.top ||
                ir.top >= rc.bottom)
                continue;
            COLORREF bg = sel ? t.tabSelBg : t.tabBg;
            RECT rr = ir;
            InflateRect(&rr, -1, 0);
            rr.bottom += sel ? 2 : 0;
            rrect(dc, rr, bg, sel ? t.tabSelBg : t.line, 6);
            std::wstring s;
            TCITEMW it{};
            wchar_t buf[128] = {0};
            it.mask = TCIF_TEXT;
            it.pszText = buf;
            it.cchTextMax = 128;
            if (TabCtrl_GetItem(h, i, &it)) s = buf;
            RECT tr = ir;
            text_at(dc, s, tr, sel ? t.tabSelText : t.tabText,
                    DT_CENTER | DT_VCENTER | DT_SINGLELINE, f);
        }
    }
}

LRESULT CALLBACK tab_sub(HWND h, UINT m, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    switch (m) {
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(h, &ps);
            paint_tab(h, dc);
            EndPaint(h, &ps);
            return 0;
        }
        case WM_PRINTCLIENT:
            paint_tab(h, (HDC)wp);
            return 0;
        case WM_ERASEBKGND:
            return 1;
        case WM_LBUTTONDOWN:
        case WM_LBUTTONDBLCLK: {
            // L-39：自绘页签偶发命中偏移（点 TFTP 落到 NFS）；按 TCM_HITTEST 显式切页
            TCHITTESTINFO hi{};
            hi.pt.x = (short)LOWORD(lp);
            hi.pt.y = (short)HIWORD(lp);
            hi.flags = TCHT_ONITEM;
            int idx = (int)SendMessageW(h, TCM_HITTEST, 0, (LPARAM)&hi);
            if (idx >= 0) {
                int cur = (int)SendMessageW(h, TCM_GETCURSEL, 0, 0);
                if (idx != cur) {
                    SendMessageW(h, TCM_SETCURSEL, (WPARAM)idx, 0);
                    HWND parent = GetParent(h);
                    if (parent) {
                        NMHDR hdr{};
                        hdr.hwndFrom = h;
                        hdr.idFrom = (UINT_PTR)GetDlgCtrlID(h);
                        hdr.code = TCN_SELCHANGE;
                        SendMessageW(parent, WM_NOTIFY, hdr.idFrom, (LPARAM)&hdr);
                    }
                }
                SetFocus(h);
                return 0;
            }
            break;
        }
        case WM_THEMECHANGED:
            // 主题切换只标脏，真正的同步重绘由 main_window::layout 完成后做；
            // 不能在原生 Tab 的 WM_SIZE/WM_WINDOWPOSCHANGED 里重入 RedrawWindow
            //（S88 实测会触发 COMCTL32 崩溃）。
            InvalidateRect(h, nullptr, FALSE);
            return 0;
        default:
            break;
    }
    return DefSubclassProc(h, m, wp, lp);
}

// ======================= 列表表头 =======================
void paint_header(HWND h, HDC dc) {
    const Theme& t = g_t[g_idx];
    RECT rc;
    GetClientRect(h, &rc);
    fill(dc, rc, t.headBg);
    int n = Header_GetItemCount(h);
    HFONT f = ctl_font(h);
    for (int i = 0; i < n; ++i) {
        RECT ir{};
        if (!Header_GetItemRect(h, i, &ir)) continue;
        wchar_t buf[256] = {0};
        HDITEMW it{};
        it.mask = HDI_TEXT;
        it.pszText = buf;
        it.cchTextMax = 256;
        SendMessageW(h, HDM_GETITEMW, (WPARAM)i, (LPARAM)&it);
        RECT tr = ir;
        tr.left += 8;
        tr.right -= 4;
        text_at(dc, buf, tr, t.headText, DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS, f);
        if (i + 1 < n) {
            HPEN p = CreatePen(PS_SOLID, 1, t.line);
            HGDIOBJ op = SelectObject(dc, p);
            MoveToEx(dc, ir.right - 1, 2, nullptr);
            LineTo(dc, ir.right - 1, rc.bottom - 2);
            SelectObject(dc, op);
            DeleteObject(p);
        }
    }
    HPEN p = CreatePen(PS_SOLID, 1, t.line);
    HGDIOBJ op = SelectObject(dc, p);
    MoveToEx(dc, 0, rc.bottom - 1, nullptr);
    LineTo(dc, rc.right, rc.bottom - 1);
    SelectObject(dc, op);
    DeleteObject(p);
}

LRESULT CALLBACK header_sub(HWND h, UINT m, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    switch (m) {
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(h, &ps);
            paint_header(h, dc);
            EndPaint(h, &ps);
            return 0;
        }
        case WM_PRINTCLIENT:
            paint_header(h, (HDC)wp);
            return 0;
        case WM_ERASEBKGND:
            return 1;
        case WM_THEMECHANGED:
            // 同样只标脏；由 layout() 在列表/表头重新定位后同步重画。
            InvalidateRect(h, nullptr, FALSE);
            return 0;
        default:
            break;
    }
    return DefSubclassProc(h, m, wp, lp);
}

// ======================= 状态栏 =======================
void paint_status(HWND h, HDC dc) {
    const Theme& t = g_t[g_idx];
    RECT rc;
    GetClientRect(h, &rc);
    fill(dc, rc, t.statusBg);
    int n = (int)SendMessageW(h, SB_GETPARTS, 0, 0);
    HFONT f = ctl_font(h);
    for (int i = 0; i < n; ++i) {
        RECT pr{};
        if (!SendMessageW(h, SB_GETRECT, (WPARAM)i, (LPARAM)&pr)) continue;
        // SB_GETTEXTW 不带缓冲区长度：先问文本长度再分配，避免长状态提示把定长栈缓冲写穿
        int tlen = (int)(SendMessageW(h, SB_GETTEXTLENGTHW, (WPARAM)i, 0) & 0xFFFF);
        std::wstring buf((size_t)(tlen > 0 ? tlen : 0) + 1, L'\0');
        SendMessageW(h, SB_GETTEXTW, (WPARAM)i, (LPARAM)&buf[0]);
        buf.resize(wcslen(buf.c_str()));
        RECT tr = pr;
        tr.left += 8;
        tr.right -= 6;
        text_at(dc, buf.c_str(), tr, t.statusText, DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS, f);
        if (i + 1 < n) {
            HPEN p = CreatePen(PS_SOLID, 1, t.line);
            HGDIOBJ op = SelectObject(dc, p);
            MoveToEx(dc, pr.right - 1, pr.top + 2, nullptr);
            LineTo(dc, pr.right - 1, pr.bottom - 2);
            SelectObject(dc, op);
            DeleteObject(p);
        }
    }
}

LRESULT CALLBACK status_sub(HWND h, UINT m, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    switch (m) {
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(h, &ps);
            paint_status(h, dc);
            EndPaint(h, &ps);
            return 0;
        }
        case WM_PRINTCLIENT:
            paint_status(h, (HDC)wp);
            return 0;
        case WM_ERASEBKGND:
            return 1;
        case SB_SETTEXTW:
        case SB_SETPARTS: {
            LRESULT r = DefSubclassProc(h, m, wp, lp);
            InvalidateRect(h, nullptr, FALSE);
            return r;
        }
        default:
            break;
    }
    return DefSubclassProc(h, m, wp, lp);
}

// ======================= 深色模式 / 菜单 =======================
template <class F>
F proc_of(HMODULE m, LPCSTR name) {
    FARPROC fp = m ? GetProcAddress(m, name) : nullptr;
    F f = nullptr;
    std::memcpy(&f, &fp, sizeof(fp));
    return f;
}

void apply_dark_to(HWND hwnd, bool dark) {
    if (!hwnd) return;
    HMODULE dwm = LoadLibraryW(L"dwmapi.dll");
    if (!dwm) return;
    typedef HRESULT(WINAPI * PFN_DWA)(HWND, DWORD, LPCVOID, DWORD);
    PFN_DWA set = proc_of<PFN_DWA>(dwm, "DwmSetWindowAttribute");
    if (!set) return;
    BOOL on = dark ? TRUE : FALSE;
    for (int attr : {20, 19})   // 20=正式序号 19=旧版
        if (SUCCEEDED(set(hwnd, (DWORD)attr, &on, sizeof(on)))) break;

    // S89：Win11 的 DWM 深色开关只区分明暗，所有深色主题共用同一条深灰标题栏；
    // 这里用 DWMWA_CAPTION_COLOR / TEXT_COLOR / BORDER_COLOR 把标题栏直接染成主题色，
    // 这样 19 套主题（含浅色主题）切换时标题栏都会跟着变。Win10 不支持这些属性时
    // DwmSetWindowAttribute 失败即可，仍保留上面的明暗开关作为降级。
    const Theme& t = g_t[g_idx];
    COLORREF cap = t.native ? (COLORREF)0xFFFFFFFFu : t.win;      // DWMWA_COLOR_DEFAULT
    COLORREF txt = t.native ? (COLORREF)0xFFFFFFFFu : t.text;
    COLORREF brd = t.native ? (COLORREF)0xFFFFFFFFu : t.line;
    for (int attr : {35, 36, 34}) {   // caption / text / border
        COLORREF c = (attr == 35) ? cap : ((attr == 36) ? txt : brd);
        set(hwnd, (DWORD)attr, &c, sizeof(c));
    }
}

void apply_dark(bool dark) {
    HMODULE ux = LoadLibraryW(L"uxtheme.dll");
    if (ux) {
        typedef int(WINAPI * PFN_MODE)(int);
        typedef void(WINAPI * PFN_FLUSH)();
        PFN_MODE mode = proc_of<PFN_MODE>(ux, MAKEINTRESOURCEA(135));
        PFN_FLUSH flush = proc_of<PFN_FLUSH>(ux, MAKEINTRESOURCEA(136));
        if (mode) mode(dark ? 2 : 3);   // 2=ForceDark 3=ForceLight
        if (flush) flush();
    }
    apply_dark_to(g_main, dark);
}

void apply_menu(HWND root) {
    HMENU m = GetMenu(root);
    if (m) {
        MENUINFO mi{};
        mi.cbSize = sizeof(mi);
        mi.fMask = MIM_BACKGROUND | MIM_APPLYTOSUBMENUS;
        mi.hbrBack = g_brPanel;
        SetMenuInfo(m, &mi);
    }
    DrawMenuBar(root);
}

}  // namespace

void paint_scroll_nc(HWND hwnd, bool term) { paint_scroll_nc_impl(hwnd, term); }

// ---- 弹出菜单（TrackPopupMenu）主题化：把字符串项转成 owner-draw ----
// 原生菜单条在 Win11 上不可着色，已经改成自绘；弹出菜单（含 11 组右键菜单）
// 走 owner-draw：转换后由本模块 WM_MEASUREITEM/WM_DRAWITEM 画，仍用 TrackPopupMenu 取命令。
struct OdsItem {
    std::wstring text;
    bool sep;
    bool checked;
};

// deque：取地址后不会因扩容搬家，菜单项 dwItemData 直接存指针
std::deque<OdsItem> g_ods;
bool g_ods_busy = false;

int menu_item_h() {
    NONCLIENTMETRICSW ncm{};
    ncm.cbSize = sizeof(ncm);
    int fh = 16;
    if (SystemParametersInfoW(SPI_GETNONCLIENTMETRICS, sizeof(ncm), &ncm, 0)) {
        HDC dc = GetDC(nullptr);
        HFONT f = CreateFontIndirectW(&ncm.lfMenuFont);
        HGDIOBJ old = SelectObject(dc, f);
        TEXTMETRICW tm{};
        GetTextMetricsW(dc, &tm);
        fh = tm.tmHeight;
        SelectObject(dc, old);
        DeleteObject(f);
        ReleaseDC(nullptr, dc);
    }
    return fh + 10;
}

HFONT menu_font() {
    static HFONT f = nullptr;
    static int made = 0;
    if (made) return f;
    NONCLIENTMETRICSW ncm{};
    ncm.cbSize = sizeof(ncm);
    if (SystemParametersInfoW(SPI_GETNONCLIENTMETRICS, sizeof(ncm), &ncm, 0))
        f = CreateFontIndirectW(&ncm.lfMenuFont);
    made = 1;
    return f;
}

// S56：通道行第二行「SSH / 串口」用的 7pt 小字（按屏幕 DPI 建一次就缓存）
HFONT small_font(HDC dc) {
    static HFONT f = nullptr;
    static int made = 0;
    if (made) return f;
    int dpi = dc ? GetDeviceCaps(dc, LOGPIXELSY) : 96;
    if (dpi <= 0) dpi = 96;
    f = CreateFontW(-MulDiv(9, dpi, 96), 0, 0, 0, FW_NORMAL, FALSE, FALSE, FALSE,
                    DEFAULT_CHARSET, OUT_TT_PRECIS, CLIP_DEFAULT_PRECIS, CLEARTYPE_QUALITY,
                    DEFAULT_PITCH | FF_DONTCARE, L"Microsoft YaHei");
    made = 1;
    return f;
}

static HBRUSH menu_bg_brush() {
    // 与 menu_draw 一致：用 list 底，避免 panel 偏暗时入口字看不清
    static HBRUSH br = nullptr;
    static COLORREF last = (COLORREF)-1;
    const Theme& t = g_t[g_idx];
    if (!br || last != t.listBg) {
        if (br) DeleteObject(br);
        br = CreateSolidBrush(t.listBg);
        last = t.listBg;
    }
    return br;
}

void menu_convert_rec(HMENU m) {
    HBRUSH br = menu_bg_brush();
    if (br) {
        MENUINFO mi0{};
        mi0.cbSize = sizeof(mi0);
        mi0.fMask = MIM_BACKGROUND;
        mi0.hbrBack = br;
        SetMenuInfo(m, &mi0);
    }
    int n = GetMenuItemCount(m);
    for (int i = 0; i < n; ++i) {
        // 注意：不能用 GetMenuState(m,i,MF_BYPOSITION) 判分隔线——
        // 对“带子菜单的一级项”，它返回 -1(0xFFFFFFFF)，所有位都算真，
        // 会被误判成 MF_SEPARATOR，于是该项被压成 7px 分隔条、看起来像“菜单项丢了”。
        MENUITEMINFO gi{};
        gi.cbSize = sizeof(gi);
        gi.fMask = MIIM_FTYPE | MIIM_SUBMENU | MIIM_STATE;
        if (!GetMenuItemInfoW(m, (UINT)i, TRUE, &gi)) {
            gi.fType = MFT_STRING;
        }
        HMENU sub = gi.hSubMenu;
        if (sub) menu_convert_rec(sub);
        // 含子菜单的一级项也必须自绘：否则系统黑字画在主题 panel 上，二级入口看不清
        OdsItem it;
        it.sep = (gi.fType & MFT_SEPARATOR) != 0;
        it.checked = (gi.fState & MFS_CHECKED) != 0;
        if (!it.sep) {
            wchar_t buf[512] = {0};
            GetMenuStringW(m, (UINT)i, buf, 511, MF_BYPOSITION);
            it.text = buf;
        }
        g_ods.push_back(it);
        MENUITEMINFO mi{};
        mi.cbSize = sizeof(mi);
        mi.fMask = MIIM_FTYPE | MIIM_DATA | (sub ? MIIM_SUBMENU : 0);
        // 只置 MFT_OWNERDRAW：再加 MF_POPUP 会被 SetMenuItemInfoW 拒绝（返回 0），
        // 该项退回普通字符串项，二级菜单反而不展开。hSubMenu 由 MIIM_SUBMENU 带入即可。
        mi.fType = MFT_OWNERDRAW;
        mi.dwItemData = (ULONG_PTR)&g_ods.back();
        if (sub) mi.hSubMenu = sub;
        if (SetMenuItemInfoW(m, (UINT)i, TRUE, &mi)) ++g_menu_conv;
    }
}

bool menu_measure(MEASUREITEMSTRUCT* mis) {
    ++g_menu_meas;
    if (!mis || mis->CtlType != ODT_MENU) return false;
    OdsItem* it = (OdsItem*)mis->itemData;
    int h = menu_item_h();
    if (it && it->sep) {
        mis->itemHeight = 7;
        mis->itemWidth = 10;
        return true;
    }
    HDC dc = GetDC(nullptr);
    HFONT f = menu_font();
    HGDIOBJ old = f ? SelectObject(dc, f) : nullptr;
    SIZE sz{};
    if (it) GetTextExtentPoint32W(dc, it->text.c_str(), (int)it->text.size(), &sz);
    int w = sz.cx;
    if (old) SelectObject(dc, old);
    ReleaseDC(nullptr, dc);
    mis->itemHeight = h;
    mis->itemWidth = w + 56;   // 左留勾选位、右留加速键位
    return true;
}

bool menu_draw(DRAWITEMSTRUCT* dis) {
    ++g_menu_draw;
    if (!dis || dis->CtlType != ODT_MENU) return false;
    const Theme& t = g_t[g_idx];
    OdsItem* it = (OdsItem*)dis->itemData;
    bool sel = (dis->itemState & ODS_SELECTED) != 0;
    bool dis_able = (dis->itemState & ODS_DISABLED) != 0;
    if (it && it->sep) {
        fill(dis->hDC, dis->rcItem, t.panel);
        RECT ln = dis->rcItem;
        ln.top = (ln.top + ln.bottom) / 2;
        ln.bottom = ln.top + 1;
        ln.left += 12;
        ln.right -= 12;
        fill(dis->hDC, ln, t.line);
        return true;
    }
    // 菜单底用 listBg（通常更亮/对比更高）；选中用 accent
    COLORREF bg = sel ? t.accent : t.listBg;
    fill(dis->hDC, dis->rcItem, bg);
    COLORREF fg = sel ? t.accentText : (dis_able ? t.dim : t.listText);
    SetBkMode(dis->hDC, TRANSPARENT);
    SetTextColor(dis->hDC, fg);
    HFONT f = menu_font();
    HGDIOBJ old = f ? SelectObject(dis->hDC, f) : nullptr;
    int left = dis->rcItem.left + 12;
    if (it) {
        if (it->checked) {   // 勾选标记（主题菜单用）
            RECT cm = dis->rcItem;
            cm.left = left;
            cm.right = left + 18;
            RECT cf = dis->rcItem;
            cf.left = left;
            DrawTextW(dis->hDC, L"\u2713", 1, &cf, DT_LEFT | DT_VCENTER | DT_SINGLELINE);
            (void)cm;
            left += 20;
        }
        RECT rc = dis->rcItem;
        rc.left = left;
        rc.right -= 6;
        DrawTextW(dis->hDC, it->text.c_str(), (int)it->text.size(), &rc,
                  DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS);
    }
    if (old) SelectObject(dis->hDC, old);
    return true;
}

LRESULT CALLBACK popup_sub(HWND h, UINT msg, WPARAM wp, LPARAM lp, UINT_PTR,
                           DWORD_PTR) {
    if (msg == WM_MEASUREITEM) return menu_measure((MEASUREITEMSTRUCT*)lp) ? 1 : 0;
    if (msg == WM_DRAWITEM) return menu_draw((DRAWITEMSTRUCT*)lp) ? 1 : 0;
    return DefSubclassProc(h, msg, wp, lp);
}

int count() {
    ensure_sys_theme();
    return (int)(sizeof(g_t) / sizeof(g_t[0]));
}
int diag_ctl() { return g_ctl_hits; }
int diag_cd() { return g_cd_hits; }
int diag_items() { return g_item_paints; }
int diag_sel() { return g_sel_items; }
int diag_menu_conv() { return g_menu_conv; }
int diag_menu_meas() { return g_menu_meas; }
int diag_menu_draw() { return g_menu_draw; }
int index() { return g_idx; }
const Theme& now() {
    ensure_sys_theme();
    return g_t[g_idx];
}
const wchar_t* name_at(int i) {
    ensure_sys_theme();
    if (i < 0 || i >= count()) return L"";
    return g_t[i].name;
}
const wchar_t* tag_at(int i) {
    static const wchar_t* tags[] = {
        L"冷峻", L"静谧", L"护眼", L"暖光", L"梦幻",
        L"霓虹", L"清爽", L"书卷", L"柔和", L"清新",
        L"理性", L"冷光", L"醇紫", L"仪表", L"工程",
        L"青瓷", L"鎏金", L"海盐", L"暮玫", L"原生"
    };
    ensure_sys_theme();
    if (i < 0 || i >= (int)(sizeof(tags) / sizeof(tags[0]))) return L"";
    return tags[i];
}

void palette16(COLORREF out[16]) {
    ensure_sys_theme();
    int s = g_t[g_idx].ansiSet;
    if (s < 0 || s > 4) s = 0;
    for (int i = 0; i < 16; ++i) out[i] = kAnsi[s][i];
}

bool set_index(int i) {
    ensure_sys_theme();
    if (i < 0 || i >= count()) return false;
    if (i == g_idx && g_brWin) return false;
    g_idx = i;
    make_brushes();
    apply_dark(g_t[g_idx].dark);
    if (g_main) apply_menu(g_main);
    return true;
}

// 列表控件的“空白区 + 未自绘路径”底色只能靠控件自身颜色属性，
// 这样 PrintWindow（走 WM_PRINTCLIENT，不触发 NM_CUSTOMDRAW）也能拿到主题色。
void apply_list_colors(HWND lv) {
    const Theme& t = g_t[g_idx];
    if (!lv) return;
    SendMessageW(lv, LVM_SETBKCOLOR, 0, (LPARAM)t.listBg);
    SendMessageW(lv, LVM_SETTEXTBKCOLOR, 0, (LPARAM)t.listBg);
    SendMessageW(lv, LVM_SETTEXTCOLOR, 0, (LPARAM)t.listText);
    SendMessageW(lv, LVM_SETOUTLINECOLOR, 0, (LPARAM)t.line);
}

// 系统控件自身的"非客户区"（多行编辑框的竖滚动条、列表框/页签的边框）由 uxtheme 绘制，
// 只靠 CTLCOLOR 改不掉。切到 DarkMode_Explorer 变体让这些部位跟随深色。
void ctl_dark_named(HWND h, LPCWSTR variant) {
    if (!h) return;
    static HMODULE ux = nullptr;
    static HRESULT(WINAPI * pfn)(HWND, LPCWSTR, LPCWSTR) = nullptr;
    static BOOL(WINAPI * pfn_allow)(HWND, BOOL) = nullptr;
    static bool tried = false;
    if (!tried) {
        tried = true;
        ux = LoadLibraryW(L"uxtheme.dll");
        if (ux) {
            FARPROC fp = GetProcAddress(ux, "SetWindowTheme");
            std::memcpy(&pfn, &fp, sizeof(fp));
            FARPROC fa = GetProcAddress(ux, MAKEINTRESOURCEA(133));
            std::memcpy(&pfn_allow, &fa, sizeof(fa));
        }
    }
    bool dark = g_t[g_idx].dark;
    if (dark && pfn_allow) pfn_allow(h, TRUE);
    if (!pfn) return;
    pfn(h, dark ? variant : nullptr, dark ? variant : nullptr);
    SendMessageW(h, WM_THEMECHANGED, 0, 0);
    InvalidateRect(h, nullptr, TRUE);
}

void ctl_dark(HWND h) { ctl_dark_named(h, L"DarkMode_Explorer"); }

void refresh(HWND root) {
    make_brushes();
    apply_dark(g_t[g_idx].dark);
    // 对话框是独立顶层窗口（WS_POPUP），不是主窗子窗口：主题切换时也要一起刷，
    // 否则"开着对话框换主题"会留下旧配色（S46 实测：月白主题下宏指令框仍是墨夜）
    if (root) {
        DWORD tid = GetWindowThreadProcessId(root, nullptr);
        EnumThreadWindows(
            tid,
            [](HWND h, LPARAM lp) -> BOOL {
                if (h != (HWND)lp) {
                    attach(h);
                    RedrawWindow(h, nullptr, nullptr,
                                 RDW_INVALIDATE | RDW_ERASE | RDW_ALLCHILDREN | RDW_FRAME);
                }
                return TRUE;
            },
            (LPARAM)root);
    }
    if (root) {
        apply_menu(root);
        RedrawWindow(root, nullptr, nullptr,
                     RDW_INVALIDATE | RDW_ERASE | RDW_ALLCHILDREN | RDW_FRAME);
        InvalidateRect(root, nullptr, TRUE);
        EnumChildWindows(root, [](HWND h, LPARAM) -> BOOL {
            wchar_t cls[64] = {0};
            GetClassNameW(h, cls, 64);
            if (_wcsicmp(cls, L"SysListView32") == 0) ctl_dark(h);
            else if (_wcsicmp(cls, L"Edit") == 0) ctl_dark(h);
            else if (_wcsicmp(cls, L"SysTabControl32") == 0) ctl_dark(h);
            else if (_wcsicmp(cls, L"SysTreeView32") == 0) ctl_dark(h);
            else if (_wcsicmp(cls, L"msctls_statusbar32") == 0) ctl_dark(h);
            if (_wcsicmp(cls, L"SysListView32") == 0) {
                apply_list_colors(h);
                RedrawWindow(h, nullptr, nullptr, RDW_INVALIDATE | RDW_ERASE | RDW_ALLCHILDREN);
            }
            InvalidateRect(h, nullptr, TRUE);
            return TRUE;
        }, 0);
    }
}

HBRUSH brush_win() { return g_brWin ? g_brWin : (HBRUSH)(COLOR_WINDOW + 1); }
HBRUSH brush_panel() { return g_brPanel ? g_brPanel : (HBRUSH)(COLOR_BTNFACE + 1); }
HBRUSH brush_edit() { return g_brEdit ? g_brEdit : (HBRUSH)(COLOR_WINDOW + 1); }
HBRUSH brush_list() { return g_brList ? g_brList : (HBRUSH)(COLOR_WINDOW + 1); }

HBRUSH ctlcolor(HWND parent, UINT msg, HDC dc) {
    ++g_ctl_hits;
    const Theme& t = g_t[g_idx];
    COLORREF bg = host_bg(parent ? parent : nullptr);
    COLORREF fg = t.text;
    HBRUSH br = g_brPanel;
    switch (msg) {
        case WM_CTLCOLOREDIT:
            bg = t.editBg;
            fg = t.editText;
            br = g_brEdit;
            break;
        case WM_CTLCOLORLISTBOX:
            bg = t.listBg;
            fg = t.listText;
            br = g_brList;
            break;
        case WM_CTLCOLORBTN:
            bg = t.btnBg;
            fg = t.btnText;
            br = g_brPanel;
            break;
        case WM_CTLCOLORSTATIC:
        default:
            bg = (parent == g_main) ? t.win : t.panel;
            fg = t.text;
            br = (parent == g_main) ? g_brWin : g_brPanel;
            break;
    }
    SetBkMode(dc, OPAQUE);
    SetBkColor(dc, bg);
    SetTextColor(dc, fg);
    return br;
}

void erase_bg(HWND hwnd, HDC dc) {
    RECT rc;
    GetClientRect(hwnd, &rc);
    fill(dc, rc, (hwnd == g_main) ? g_t[g_idx].win : g_t[g_idx].panel);
}

bool notify_customdraw(LPARAM lp, LRESULT* out) {
    if (!lp) return false;
    ++g_cd_hits;
    NMHDR* nh = (NMHDR*)lp;
    if (nh->code != NM_CUSTOMDRAW) return false;
    const Theme& t = g_t[g_idx];
    NMLVCUSTOMDRAW* cd = (NMLVCUSTOMDRAW*)lp;
    DWORD stage = cd->nmcd.dwDrawStage;
    if (stage == CDDS_PREPAINT) {
        *out = CDRF_NOTIFYITEMDRAW;
        return true;
    }
    if (stage == CDDS_ITEMPREPAINT) {
        ++g_item_paints;
        // 注意：ListView 的 nmcd.uItemState 在 v6 上并不可靠（实测每项都带 0x1 位），
        // 选中状态改问控件本身（LVM_GETITEMSTATE + LVIS_SELECTED）。
        bool sel = false;
        wchar_t cls[64] = {0};
        GetClassNameW(nh->hwndFrom, cls, 64);
        if (_wcsicmp(cls, L"SysListView32") == 0) {
            DWORD st = (DWORD)SendMessageW(nh->hwndFrom, LVM_GETITEMSTATE,
                                           (WPARAM)cd->nmcd.dwItemSpec, LVIS_SELECTED);
            sel = (st & LVIS_SELECTED) != 0;
        } else {
            sel = (cd->nmcd.uItemState & CDIS_SELECTED) != 0;
        }
        if (sel) ++g_sel_items;
        bool hot = (cd->nmcd.uItemState & CDIS_HOT) != 0;
        size_t row = (size_t)cd->nmcd.dwItemSpec;
        cd->clrTextBk = sel ? t.selBg : ((row & 1) ? t.listAlt : t.listBg);
        cd->clrText = sel ? t.selText : (hot ? t.accent : t.listText);
        // S56：普通行也要自己画一遍文字——这样「在线/离线/已禁用」才能上色
        // （状态色是列表里最有用的一眼信息，网页版同样是绿/红/灰三色）
        *out = CDRF_NOTIFYPOSTPAINT;
        return true;
    }
    if (stage == CDDS_ITEMPOSTPAINT) {
        wchar_t cls[64] = {0};
        GetClassNameW(nh->hwndFrom, cls, 64);
        if (_wcsicmp(cls, L"SysListView32") != 0) return false;
        DWORD st = (DWORD)SendMessageW(nh->hwndFrom, LVM_GETITEMSTATE,
                                       (WPARAM)cd->nmcd.dwItemSpec, LVIS_SELECTED);
        bool sel = (st & LVIS_SELECTED) != 0;
        HWND lv = nh->hwndFrom;
        int item = (int)cd->nmcd.dwItemSpec;
        HDC dc = cd->nmcd.hdc;
        RECT rows{};
        ListView_GetItemRect(lv, item, &rows, LVIR_BOUNDS);
        size_t rowi = (size_t)cd->nmcd.dwItemSpec;
        fill(dc, rows, sel ? t.selBg : ((rowi & 1) ? t.listAlt : t.listBg));
        // 逐列重画文字：列数用 LVM_GETHEADER 的头控件项数，栏目对齐按列左对齐处理
        HWND hdr = (HWND)SendMessageW(lv, LVM_GETHEADER, 0, 0);
        int cols = hdr ? (int)SendMessageW(hdr, HDM_GETITEMCOUNT, 0, 0) : 1;
        // S56：通道页（两列且首列表头是「通道」）走两行版式——名字一行、类型一行，
        // 这样左栏只有 150px 也能同时看见「名字 / 类型 / 状态」，不比网页版少信息
        bool is_chan_list = false;
        bool is_dev_list = false;
        bool is_file_list = false;
        if (cols >= 1 && hdr) {
            wchar_t h0[64] = {0};
            HDITEMW hi{};
            hi.mask = HDI_TEXT;
            hi.pszText = h0;
            hi.cchTextMax = 63;
            SendMessageW(hdr, HDM_GETITEMW, 0, (LPARAM)&hi);
            // S58b：通道页只剩一列（通道名），状态靠名字颜色表达，不再占栏
            if (wcscmp(h0, L"通道") == 0) is_chan_list = true;
            else if (cols == 3 && wcscmp(h0, L"地址") == 0) {
                // S58：网络设备页改两行版式（地址一行、端口·来源一行）——
                //      1280 窗口下左栏只有 152px，三列并排会把 IP 和端口都截成省略号
                is_dev_list = true;
            }
            // S71：文件页「文件名」一行、「目录 / 大小」一行；第二列宽 0，不占文件名宽度
            else if (cols >= 2 && wcscmp(h0, L"文件") == 0) {
                is_file_list = true;
            }
        }
        HFONT f = (HFONT)SendMessageW(lv, WM_GETFONT, 0, 0);
        HFONT of = f ? (HFONT)SelectObject(dc, f) : nullptr;
        SetBkMode(dc, TRANSPARENT);
        for (int c = 0; c < cols; ++c) {
            if ((is_dev_list || is_file_list) && c > 0) break;   // 第 1/2 列宽度 0，内容已并入第二行
            RECT r{};
            // 第 0 列必须用 LVIR_LABEL：LVIR_BOUNDS + iSubItem=0 返回的是“整行”矩形，
            // 拿它 DrawText 会把通道名一直画到类型列上（实测选中行 ssh-link-demo… 压住 SSH）
            if (c == 0) {
                r.left = LVIR_LABEL;
                if (!ListView_GetItemRect(lv, item, &r, LVIR_LABEL)) continue;
            } else {
                r.left = LVIR_BOUNDS;
                if (!ListView_GetSubItemRect(lv, item, c, LVIR_BOUNDS, &r)) continue;
            }
            wchar_t buf[512] = {0};
            LVITEMW it{};
            it.iSubItem = c;
            it.pszText = buf;
            it.cchTextMax = 511;
            SendMessageW(lv, LVM_GETITEMTEXTW, (WPARAM)item, (LPARAM)&it);
            // S58b：状态不再单独占栏，直接用颜色标识（绿=在线 / 黑=离线 / 灰=禁用）；
            //        选中行统一用反白色，否则选中整行会因为彩色变得脏
            COLORREF fg = sel ? t.selText : t.listText;
            int chan_code = 0;
            if (is_chan_list) {
                LVITEMW pi{};
                pi.mask = LVIF_PARAM;
                pi.iItem = item;
                if (SendMessageW(lv, LVM_GETITEMW, 0, (LPARAM)&pi)) chan_code = (int)pi.lParam;
                int st = chan_code / 10;           // 1=在线 2=离线 0=禁用/未知
                // 选中行也保留状态色（否则点了就不知道自己在不在线）；
                // S59：离线不用纯黑（深底上纯黑等于看不见）→ 近黑灰 #737373，
                //      与禁用灰 #939393 仍可一眼分开；浅色主题下离线仍用纯黑，对比更强
                // S60b：浅色主题里 #3CC06A 在白底上几乎看不清 → 换成同色系深绿；
                //       选中行在浅色主题是朱砂底，绿字会撞色，直接用反白色
                if (st == 1)
                    fg = t.dark ? RGB(0x3C, 0xC0, 0x6A) : (sel ? t.selText : RGB(0x14, 0x8A, 0x45));
                else if (st == 2) fg = sel ? t.selText : (t.dark ? RGB(0x75, 0x75, 0x75) : RGB(0x00, 0x00, 0x00));
                else fg = sel ? t.selText : (t.dark ? RGB(0x93, 0x93, 0x93) : RGB(0x71, 0x71, 0x71));
            }
            SetTextColor(dc, fg);
            RECT tr = r;
            bool compact_chan = is_chan_list && GetPropW(lv, L"SB78Rail") != nullptr;
            // S80：窄轨里把左右内边距压到 1/0px，多让出 2px 文字宽度；
            //       这样 22px 轨能露出通道名前 1～2 个字符。
            tr.left += compact_chan ? 1 : 6;
            tr.right -= compact_chan ? 0 : 2;
            // S83：22px 窄轨只画一行通道名，且不要再加省略号（省略号会吃掉
            //       唯一能显示的首字母）；直接按列宽裁出前 1～2 个字符。
            if (is_chan_list && c == 0 && compact_chan) {
                DrawTextW(dc, buf, -1, &tr,
                          DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX);
                continue;
            }
            if (is_chan_list && c == 0) {
                // 第一行：通道名（靠上）；第二行：类型（靠下、灰色 7pt）
                int rh = tr.bottom - tr.top;
                RECT t1 = tr;
                t1.bottom = tr.top + rh * 3 / 5;
                DrawTextW(dc, buf, -1, &t1,
                          DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
                // Agent 锁徽标：名字旁橙色「Agent锁」
                bool locked = g_chan_lock_sid.find(std::wstring(buf)) != g_chan_lock_sid.end();
                if (locked) {
                    SIZE nsz{};
                    GetTextExtentPoint32W(dc, buf, (int)wcslen(buf), &nsz);
                    RECT lb = t1;
                    lb.left = t1.left + nsz.cx + 4;
                    if (lb.left < lb.right) {
                        SetTextColor(dc, RGB(0xF0, 0xA0, 0x20));
                        DrawTextW(dc, L"Agent锁", -1, &lb,
                                  DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX);
                        SetTextColor(dc, fg);
                    }
                }
                LVITEMW pi{};
                pi.mask = LVIF_PARAM;
                pi.iItem = item;
                SendMessageW(lv, LVM_GETITEMW, 0, (LPARAM)&pi);
                // S67b：第二行直接显示端点：COM4@9600 / demo@host:52222，不再显示类型标签
                std::wstring ep;
                auto eit = g_chan_endpoint.find(std::wstring(buf));
                if (eit != g_chan_endpoint.end()) ep = eit->second;
                if (!ep.empty()) {
                    HFONT sf = small_font(dc);
                    HFONT osf = sf ? (HFONT)SelectObject(dc, sf) : nullptr;
                    RECT t2 = tr;
                    t2.top = tr.top + rh * 3 / 5 - 1;
                    // L-22：选中副标题保证亮度（深色主题小字易糊）
                    COLORREF subc = RGB(0x9A, 0xA0, 0xA6);
                    if (sel) {
                        int lum = (GetRValue(t.selText) * 30 + GetGValue(t.selText) * 59 +
                                   GetBValue(t.selText) * 11) /
                                  100;
                        subc = (lum < 170) ? RGB(0xF2, 0xEB, 0xDE) : t.selText;
                    }
                    SetTextColor(dc, subc);
                    DrawTextW(dc, ep.c_str(), -1, &t2,
                              DT_LEFT | DT_TOP | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
                    if (osf) SelectObject(dc, osf);
                    SetTextColor(dc, fg);
                }
                continue;
            }
            if (is_dev_list && c == 0) {
                // 第一行：地址（靠上）；第二行：端口 · 来源（靠下、灰色 7pt）
                int rh = tr.bottom - tr.top;
                RECT t1 = tr;
                t1.bottom = tr.top + rh * 3 / 5;
                DrawTextW(dc, buf, -1, &t1,
                          DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
                LVITEMW pi{};
                pi.mask = LVIF_PARAM;
                pi.iItem = item;
                int li = -1;
                if (SendMessageW(lv, LVM_GETITEMW, 0, (LPARAM)&pi))
                    li = (int)pi.lParam;
                if (li >= 0 && li < (int)g_dev_line2.size() && !g_dev_line2[(size_t)li].empty()) {
                    HFONT sf = small_font(dc);
                    HFONT osf = sf ? (HFONT)SelectObject(dc, sf) : nullptr;
                    RECT t2 = tr;
                    t2.top = tr.top + rh * 3 / 5 - 1;
                    COLORREF subc = RGB(0x9A, 0xA0, 0xA6);
                    if (sel) {
                        int lum = (GetRValue(t.selText) * 30 + GetGValue(t.selText) * 59 +
                                   GetBValue(t.selText) * 11) /
                                  100;
                        subc = (lum < 170) ? RGB(0xF2, 0xEB, 0xDE) : t.selText;
                    }
                    SetTextColor(dc, subc);
                    DrawTextW(dc, g_dev_line2[(size_t)li].c_str(), -1, &t2,
                              DT_LEFT | DT_TOP | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
                    if (osf) SelectObject(dc, osf);
                    SetTextColor(dc, fg);
                }
                continue;
            }
            if (is_file_list && c == 0) {
                // S71：文件名一行；第二行显示「目录 / 12 KB」，名字独占整栏
                int rh = tr.bottom - tr.top;
                RECT t1 = tr;
                t1.bottom = tr.top + rh * 3 / 5;
                DrawTextW(dc, buf, -1, &t1,
                          DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
                wchar_t sub[256] = {0};
                LVITEMW si{};
                si.iSubItem = 1;
                si.pszText = sub;
                si.cchTextMax = 255;
                SendMessageW(lv, LVM_GETITEMTEXTW, (WPARAM)item, (LPARAM)&si);
                if (sub[0]) {
                    HFONT sf = small_font(dc);
                    HFONT osf = sf ? (HFONT)SelectObject(dc, sf) : nullptr;
                    RECT t2 = tr;
                    t2.top = tr.top + rh * 3 / 5 - 1;
                    COLORREF subc = RGB(0x9A, 0xA0, 0xA6);
                    if (sel) {
                        int lum = (GetRValue(t.selText) * 30 + GetGValue(t.selText) * 59 +
                                   GetBValue(t.selText) * 11) /
                                  100;
                        subc = (lum < 170) ? RGB(0xF2, 0xEB, 0xDE) : t.selText;
                    }
                    SetTextColor(dc, subc);
                    DrawTextW(dc, sub, -1, &t2,
                              DT_LEFT | DT_TOP | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
                    if (osf) SelectObject(dc, osf);
                    SetTextColor(dc, fg);
                }
                continue;
            }
            DrawTextW(dc, buf, -1, &tr,
                      DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS | DT_NOPREFIX);
        }
        if (of) SelectObject(dc, of);
        ++g_sel_items;
        return true;
    }
    return false;
}

static void attach_one(HWND h) {
    wchar_t cls[64] = {0};
    GetClassNameW(h, cls, 64);
    // 用窗口属性做“已挂过”标记：comctl32 v5.82 不导出 GetWindowSubclass，
    // 直接调用会在进程启动时触发 entry-point 硬错误（S43 实测踩到）。
    auto once = [&](const wchar_t* key, SUBCLASSPROC proc, UINT_PTR sid) {
        if (GetPropW(h, key)) return;
        SetPropW(h, key, (HANDLE)1);
        SetWindowSubclass(h, proc, sid, 0);
    };
    if (_wcsicmp(cls, L"Button") == 0) {
        once(L"SB43Btn", btn_sub, 0x43B);
    } else if (_wcsicmp(cls, L"Edit") == 0) {
        wchar_t pcls[64] = {0};
        GetClassNameW(GetParent(h), pcls, 64);
        // 多行编辑框的竖滚动条是 uxtheme 画的，先切到 DarkMode_Explorer 变体
        ctl_dark(h);
        if (_wcsicmp(pcls, L"ComboBox") != 0) once(L"SB43Edit", edit_sub, 0x43E);
    } else if (_wcsicmp(cls, L"ComboBox") == 0) {
        LONG st = GetWindowLongPtrW(h, GWL_STYLE);
        if ((st & 0xF) == CBS_DROPDOWNLIST) {
            ctl_dark(h);
            once(L"SB43Combo", combo_sub, 0x43C);
        } else if ((st & 0xF) == CBS_DROPDOWN) {
            // 可编辑型下拉框：里面是真 Edit，颜色得靠 uxtheme 的 CFD 变体 + 父窗口回颜色
            ctl_dark_named(h, L"DarkMode_CFD");
            once(L"SB53ComboEdit", combo_color_sub, 0x53C);
        } else {
            ctl_dark(h);
        }
    } else if (_wcsicmp(cls, L"SysListView32") == 0) {
        ctl_dark(h);
        HWND hdr = (HWND)SendMessageW(h, LVM_GETHEADER, 0, 0);
        if (hdr) {
            if (!GetPropW(hdr, L"SB43Hdr")) {
                SetPropW(hdr, L"SB43Hdr", (HANDLE)1);
                SetWindowSubclass(hdr, header_sub, 0x43D, 0);
            }
        }
        apply_list_colors(h);
        InvalidateRect(h, nullptr, TRUE);
    } else if (_wcsicmp(cls, L"msctls_updown32") == 0) {
        // S80：页签溢出时系统会挂一个 msctls_updown32 左右箭头；它不归 SysTabControl32
        //       的 tab_sub 绘制，深色主题下会留成浅色按钮。至少让它跟随主题。
        ctl_dark(h);
    } else if (_wcsicmp(cls, L"SysTabControl32") == 0) {
        once(L"SB43Tab", tab_sub, 0x43A);
    } else if (_wcsicmp(cls, L"msctls_statusbar32") == 0) {
        once(L"SB43Status", status_sub, 0x439);
    } else if (_wcsicmp(cls, L"SbTermView") == 0) {
        // 终端自有 WndProc 已画主题滚动条；这里只在主题切换时强制重绘 NC
        InvalidateRect(h, nullptr, FALSE);
        RedrawWindow(h, nullptr, nullptr, RDW_FRAME | RDW_INVALIDATE);
    }
}

void attach(HWND root) {
    if (!root) return;
    // 对话框也是独立顶层窗口：标题栏也要跟随深浅（主窗在 apply_dark 里已处理）
    apply_dark_to(root, g_t[g_idx].dark);
    // S78：root 本身也挂一次，attach(g_btn) 这类单控件调用才会生效；
    //      之前只枚举子窗口，传按钮进去什么也没挂上，按钮就一直用系统 3D 外观。
    attach_one(root);
    EnumChildWindows(root, [](HWND h, LPARAM) -> BOOL {
        attach_one(h);
        return TRUE;
    }, 0);
}

void init(HWND main_hwnd) {
    g_main = main_hwnd;
    make_brushes();
    attach(main_hwnd);
    apply_dark(g_t[g_idx].dark);
    apply_menu(main_hwnd);
}

void menu_idle(HWND owner) {
    if (!owner) return;
    struct Ctx {
        HWND found;
    } ctx{nullptr};
    DWORD tid = GetWindowThreadProcessId(owner, nullptr);
    EnumThreadWindows(
        tid,
        [](HWND h, LPARAM lp) -> BOOL {
            wchar_t cls[64] = {0};
            GetClassNameW(h, cls, 64);
            if (wcscmp(cls, L"#32768") == 0 && IsWindowVisible(h)) {
                ((Ctx*)lp)->found = h;
                return FALSE;
            }
            return TRUE;
        },
        (LPARAM)&ctx);
    if (!ctx.found) return;
    if (GetPropW(ctx.found, L"SB46MenuDark")) return;
    SetPropW(ctx.found, L"SB46MenuDark", (HANDLE)1);
    ctl_dark(ctx.found);
}

// 统一入口：把菜单转 owner-draw + 给 owner 临时挂自绘子类 + 弹出
void menu_popup(HMENU m, UINT flags, int x, int y, HWND owner) {
    if (!m) return;
    // 右键菜单每次新建：deque 里的旧文案已无引用，攒到一定量就整体清掉（防长会话缓慢增长）
    if (g_ods.size() > 4000) g_ods.clear();
    menu_convert_rec(m);
    // 菜单窗口自身的底色（owner-draw 项之间的缝隙、右侧加速键留白、上下内边距）
    // 由菜单的背景画刷刷，不设就会露出系统浅色，看着像"菜单还是白的"。
    MENUINFO mi{};
    mi.cbSize = sizeof(mi);
    mi.fMask = MIM_BACKGROUND;
    mi.hbrBack = menu_bg_brush();
    SetMenuInfo(m, &mi);
    bool sub = false;
    if (owner) sub = SetWindowSubclass(owner, popup_sub, 0x43F, 0) != 0;
    TrackPopupMenu(m, flags, x, y, 0, owner, nullptr);
    if (sub) RemoveWindowSubclass(owner, popup_sub, 0x43F);
    // 弹出结束：本次转换产生的 OdsItem 指针都随菜单一起失效（菜单由调用方 DestroyMenu）
    g_ods_busy = false;
}

}  // namespace theme
}  // namespace sb3
