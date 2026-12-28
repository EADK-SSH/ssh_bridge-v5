// ui_smoke.cpp — S03 原生窗口自检骨架。
// 建真窗口 → 假 LogSink 喂 ANSI 字节流（跨帧切断控制序列）→ 行级增量自绘
// → WM_PRINT/BitBlt 截图存 PNG → 报增量与满屏两套帧耗时、颜色数、墨迹占比。
//
// 用法：ui_smoke.exe --ui-smoke [--frames 60] [--tail 40] [--font 16]
//                     [--size 1000x700] [--out path.png]
// 退出码：0 全过；1 门槛不过；2 建窗/字体/DIB 失败。

#include <windows.h>
#include <gdiplus.h>

#include <algorithm>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <set>
#include <string>
#include <vector>

#include "render/term_render.h"
#include "termcore/ansi.h"

namespace {

struct Smoke {
    HWND hwnd = nullptr;
    sb3::term::AnsiScreen screen;
    sb3::ui::TermRenderer renderer;
    sb3::ui::TermFrameCache* cache = nullptr;
    std::vector<double> inc_ms;
    std::vector<double> tail_ms;
    std::vector<double> blit_ms;
    std::vector<double> full_ms;
    int tail_scroll = 0;
    int tail_full = 0;
    int shot_colors = 0;
    double shot_ink = 0.0;
    int last_drawn = 0;
    int scroll_frames = 0;
    int redrawn_total = 0;
};

Smoke g_smoke;
std::vector<double>* g_sink = nullptr;

double qpc_ms(LARGE_INTEGER a, LARGE_INTEGER b, double freq) {
    return static_cast<double>(b.QuadPart - a.QuadPart) * 1000.0 / freq;
}

// 一帧：交给缓存做增量，再把整块 BitBlt 到 target
void paint_frame(HDC target, int w, int h, std::vector<double>* sink) {
    if (!g_smoke.cache) return;
    if (!g_smoke.cache->ensure(target, w, h)) return;
    LARGE_INTEGER f{}, t0{}, t1{};
    QueryPerformanceFrequency(&f);
    QueryPerformanceCounter(&t0);
    int redrawn = g_smoke.cache->paint(g_smoke.screen, true);
    GdiFlush();
    QueryPerformanceCounter(&t1);
    if (sink) sink->push_back(qpc_ms(t0, t1, static_cast<double>(f.QuadPart)));
    LARGE_INTEGER t2{}, t3{};
    QueryPerformanceCounter(&t2);
    g_smoke.cache->present(target);
    GdiFlush();
    QueryPerformanceCounter(&t3);
    g_smoke.blit_ms.push_back(qpc_ms(t2, t3, static_cast<double>(f.QuadPart)));
    g_smoke.last_drawn = redrawn;
    g_smoke.redrawn_total += redrawn;
    if (redrawn <= 1) ++g_smoke.scroll_frames;
    if (sink == &g_smoke.tail_ms) {
        if (g_smoke.cache->scrolled_last()) ++g_smoke.tail_scroll;
        if (g_smoke.cache->full_last()) ++g_smoke.tail_full;
    }
}

LRESULT CALLBACK wnd_proc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    switch (msg) {
        case WM_ERASEBKGND:
            return 1;
        case WM_SIZE:
            return 0;
        case WM_PAINT: {
            PAINTSTRUCT ps;
            HDC dc = BeginPaint(hwnd, &ps);
            RECT rc;
            GetClientRect(hwnd, &rc);
            paint_frame(dc, rc.right - rc.left, rc.bottom - rc.top, g_sink);
            EndPaint(hwnd, &ps);
            return 0;
        }
        case WM_PRINTCLIENT: {
            RECT rc;
            GetClientRect(hwnd, &rc);
            paint_frame(reinterpret_cast<HDC>(wp), rc.right - rc.left, rc.bottom - rc.top, nullptr);
            return 0;
        }
        case WM_DESTROY:
            PostQuitMessage(0);
            return 0;
        default:
            break;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}

// 假 LogSink 的内容：贴近真实上机画面（通道列表 + 板卡表 + 日志流 + 颜色 + 中文 + 光标）
std::string make_fixture() {
    std::vector<std::string> L;
    auto sgr = [](const char* p) { return std::string("\x1b[") + p + "m"; };
    auto csi = [](const char* p) { return std::string("\x1b[") + p; };  // CSI 不带 m
    L.push_back(sgr("0") + csi("2J") + csi("H"));
    L.push_back(sgr("1;36") + " ssh-bridge v4  ·  native desktop shell" + sgr("0") + sgr("90") +
                 "   [UI smoke: GDI 自绘，非 WebView]" + sgr("0"));
    L.push_back(sgr("90") +
                " ─────────────────────────────────────────────────────────────────────────────"
                "─" + sgr("0"));
    L.push_back("");
    L.push_back(sgr("1;37") + " 通道" + sgr("0") + sgr("90") + " (3)" + sgr("0"));
    L.push_back("  " + sgr("1;32") + "●" + sgr("0") + " COM35   115200 8N1          " + sgr("32") +
                "已连接" + sgr("0") + "   收 1.2 MB / 发 8.4 KB");
    L.push_back("  " + sgr("1;32") + "●" + sgr("0") + " ssh     root@192.168.1.96:22  " +
                sgr("32") + "已连接" + sgr("0") + "   agent " + sgr("33") + "锁定中" + sgr("0"));
    L.push_back("  " + sgr("1;90") + "○" + sgr("0") + sgr("90") +
                " telnet  10.0.0.7:23         离线（探活失败，灰显不删）" + sgr("0"));
    L.push_back("");
    L.push_back("  " + sgr("1;37") + "板卡" + sgr("0") + "           " + sgr("1;37") + "型号" +
                sgr("0") + "         " + sgr("1;37") + "温度" + sgr("0") + "   " + sgr("1;37") +
                "电压" + sgr("0") + "   " + sgr("1;37") + "状态" + sgr("0"));
    L.push_back(sgr("90") + "  ┌──────────────┬───────────────┬───────┬───────┬────────────┐" +
                sgr("0"));
    L.push_back(sgr("90") + "  │" + sgr("0") + " 主控 CPU     " + sgr("90") + "│" + sgr("0") +
                " RK3568       " + sgr("90") + "│" + sgr("0") + "  46.2 " + sgr("90") + "│" +
                sgr("0") + " 12.1V " + sgr("90") + "│" + sgr("0") + " " + sgr("1;32") + "在线" +
                sgr("0") + "       " + sgr("90") + "│" + sgr("0"));
    L.push_back(sgr("90") + "  ├──────────────┼───────────────┼───────┼───────┼────────────┤" +
                sgr("0"));
    L.push_back(sgr("90") + "  │" + sgr("0") + " 交换芯片     " + sgr("90") + "│" + sgr("0") +
                " BCM53128     " + sgr("90") + "│" + sgr("0") + "  51.0 " + sgr("90") + "│" +
                sgr("0") + "  1.02V " + sgr("90") + "│" + sgr("0") + " " + sgr("1;32") + "在线" +
                sgr("0") + "       " + sgr("90") + "│" + sgr("0"));
    L.push_back(sgr("90") + "  ├──────────────┼───────────────┼───────┼───────┼────────────┤" +
                sgr("0"));
    L.push_back(sgr("90") + "  │" + sgr("0") + " 电源模块     " + sgr("90") + "│" + sgr("0") +
                " PWR-48A      " + sgr("90") + "│" + sgr("0") + "  60.8 " + sgr("90") + "│" +
                sgr("0") + " 48.3V  " + sgr("90") + "│" + sgr("0") + " " + sgr("1;33") + "告警" +
                sgr("0") + "（过温）" + sgr("90") + " │" + sgr("0"));
    L.push_back(sgr("90") + "  └──────────────┴───────────────┴───────┴───────┴────────────┘" +
                sgr("0"));
    L.push_back("");
    L.push_back(sgr("90") + "  ACS " + sgr("0") + "\x1b(0" + "lqqqqqk" + "\x1b(B" + sgr("0") +
                sgr("90") + "  ← ESC(0 画线已映射为制表符" + sgr("0"));
    L.push_back("");
    L.push_back(sgr("1;37") + " 日志（/ws/log 实时）" + sgr("0"));
    L.push_back(sgr("90") + " 14:02:11.208" + sgr("0") + " " + sgr("36") + "manager" + sgr("0") +
                "  启动 pid=7412  listen 127.0.0.1:18081");
    L.push_back(sgr("90") + " 14:02:11.214" + sgr("0") + " " + sgr("35") + "boards " + sgr("0") +
                " 发现 3 块板卡，缓存 3 条");
    L.push_back(sgr("90") + " 14:02:11.260" + sgr("0") + " " + sgr("33") + "agent  " + sgr("0") +
                " 锁定 by webui@192.168.1.20（写通道静默丢弃，需先解锁）");
    L.push_back(sgr("90") + " 14:02:11.301" + sgr("0") + " " + sgr("32") + "ws     " + sgr("0") +
                " 日志流已连，epoch=3 补缺口 since=1288");
    L.push_back(sgr("90") + " 14:02:12.004" + sgr("0") + " " + sgr("31") + "error  " + sgr("0") +
                " /log/clear 404（后端未实现，改造前既有缺陷）");
    L.push_back("");
    L.push_back(sgr("90") + " 256 色：" + sgr("0") + sgr("38;5;196") + "196" + sgr("0") + " " +
                sgr("38;5;46") + "46" + sgr("0") + " " + sgr("38;5;33") + "33" + sgr("0") + " " +
                sgr("38;5;51") + "51" + sgr("0") + " " + sgr("38;5;226") + "226" + sgr("0") +
                sgr("48;5;21") + " bg21 " + sgr("0") + "  " + sgr("1;4") + "粗体下划线" +
                sgr("0"));
    std::string out;
    for (auto& l : L) {
        out += l;
        out += "\r\n";
    }
    out += sgr("1;32") + " root@rk3568:~#" + sgr("0") + " " + sgr("2;37") +
           "│ 终端即输入面，按键直发" + sgr("0");
    return out;
}

int get_encoder_clsid(const wchar_t* mime, CLSID* clsid) {
    UINT num = 0;
    UINT size = 0;
    if (Gdiplus::GetImageEncodersSize(&num, &size) != Gdiplus::Ok || size == 0) return -1;
    std::vector<BYTE> buf(size);
    auto* info = reinterpret_cast<Gdiplus::ImageCodecInfo*>(buf.data());
    if (Gdiplus::GetImageEncoders(num, size, info) != Gdiplus::Ok) return -1;
    for (UINT i = 0; i < num; ++i) {
        if (wcscmp(info[i].MimeType, mime) == 0) {
            *clsid = info[i].Clsid;
            return static_cast<int>(i);
        }
    }
    return -1;
}

bool save_png(HBITMAP bmp, const std::wstring& path) {
    CLSID png{};
    if (get_encoder_clsid(L"image/png", &png) < 0) return false;
    Gdiplus::Bitmap b(bmp, nullptr);
    if (b.GetLastStatus() != Gdiplus::Ok) return false;
    return b.Save(path.c_str(), &png, nullptr) == Gdiplus::Ok;
}

struct Stats {
    int colors = 0;
    double ink = 0.0;
};

Stats analyze(HBITMAP bmp, int w, int h) {
    Stats st;
    BITMAPINFO bi{};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = w;
    bi.bmiHeader.biHeight = -h;
    bi.bmiHeader.biPlanes = 1;
    bi.bmiHeader.biBitCount = 32;
    bi.bmiHeader.biCompression = BI_RGB;
    std::vector<std::uint32_t> px(static_cast<std::size_t>(w) * static_cast<std::size_t>(h), 0);
    HDC dc = CreateCompatibleDC(nullptr);
    if (GetDIBits(dc, bmp, 0, static_cast<UINT>(h), px.data(), &bi, DIB_RGB_COLORS) == 0) {
        DeleteDC(dc);
        return st;
    }
    DeleteDC(dc);
    std::set<std::uint32_t> set;
    std::size_t ink = 0;
    std::uint32_t bg = 0;
    if (px.size() > 2) bg = px[px.size() - 2] & 0x00FFFFFFu;
    for (auto v : px) {
        std::uint32_t c = v & 0x00FFFFFFu;
        set.insert(c);
        if (c != bg) ++ink;
    }
    st.colors = static_cast<int>(set.size());
    st.ink = px.empty() ? 0.0 : 100.0 * static_cast<double>(ink) / static_cast<double>(px.size());
    return st;
}

double pct(const std::vector<double>& v, double p) {
    if (v.empty()) return 0.0;
    std::vector<double> s = v;
    std::sort(s.begin(), s.end());
    std::size_t i = static_cast<std::size_t>(p * static_cast<double>(s.size() - 1) + 0.5);
    if (i >= s.size()) i = s.size() - 1;
    return s[i];
}

std::wstring to_wide_path(const std::string& out) {
    char full[MAX_PATH * 2] = {0};
    if (GetFullPathNameA(out.c_str(), MAX_PATH * 2, full, nullptr) == 0) return std::wstring();
    wchar_t wfull[MAX_PATH * 2] = {0};
    MultiByteToWideChar(CP_ACP, 0, full, -1, wfull, MAX_PATH * 2);
    return std::wstring(wfull);
}

}  // namespace

int main(int argc, char** argv) {
    int frames = 60;
    int tail = 40;
    int font_px = 16;
    int win_w = 1000;
    int win_h = 700;
    std::string out = "ui_smoke.png";
    for (int i = 1; i < argc; ++i) {
        std::string a = argv[i];
        if (a == "--frames" && i + 1 < argc) frames = std::atoi(argv[++i]);
        else if (a == "--tail" && i + 1 < argc) tail = std::atoi(argv[++i]);
        else if (a == "--font" && i + 1 < argc) font_px = std::atoi(argv[++i]);
        else if (a == "--out" && i + 1 < argc) out = argv[++i];
        else if (a == "--size" && i + 1 < argc) {
            int w = 0;
            int h = 0;
            if (sscanf(argv[++i], "%dx%d", &w, &h) == 2) {
                win_w = w;
                win_h = h;
            }
        }
    }
    if (frames < 1) frames = 1;
    if (tail < 0) tail = 0;

    Gdiplus::GdiplusStartupInput gdi_in{};
    ULONG_PTR gdi_token = 0;
    if (Gdiplus::GdiplusStartup(&gdi_token, &gdi_in, nullptr) != Gdiplus::Ok) {
        std::printf("[ui-smoke] FAIL gdiplus init\n");
        return 2;
    }

    if (!g_smoke.renderer.init(font_px, nullptr)) {
        std::printf("[ui-smoke] FAIL font init\n");
        Gdiplus::GdiplusShutdown(gdi_token);
        return 2;
    }
    g_smoke.screen.init(120, 40);
    sb3::ui::TermFrameCache cache(g_smoke.renderer);
    g_smoke.cache = &cache;

    WNDCLASSEXW wc{};
    wc.cbSize = sizeof(wc);
    wc.style = CS_HREDRAW | CS_VREDRAW;
    wc.lpfnWndProc = wnd_proc;
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
    wc.hbrBackground = nullptr;
    wc.lpszClassName = L"SbUiSmoke";
    if (!RegisterClassExW(&wc)) {
        std::printf("[ui-smoke] FAIL register class\n");
        Gdiplus::GdiplusShutdown(gdi_token);
        return 2;
    }

    RECT wr = {0, 0, win_w, win_h};
    AdjustWindowRect(&wr, WS_OVERLAPPEDWINDOW, FALSE);
    g_smoke.hwnd = CreateWindowExW(0, L"SbUiSmoke", L"ssh-bridge v4 · UI smoke (S03)",
                                   WS_OVERLAPPEDWINDOW, 80, 80, wr.right - wr.left,
                                   wr.bottom - wr.top, nullptr, nullptr, wc.hInstance, nullptr);
    if (!g_smoke.hwnd) {
        std::printf("[ui-smoke] FAIL create window\n");
        Gdiplus::GdiplusShutdown(gdi_token);
        return 2;
    }
    ShowWindow(g_smoke.hwnd, SW_SHOW);
    UpdateWindow(g_smoke.hwnd);

    RECT cr;
    GetClientRect(g_smoke.hwnd, &cr);
    int cw = cr.right - cr.left;
    int ch = cr.bottom - cr.top;
    HDC wdc = GetDC(g_smoke.hwnd);
    bool dib_ok = cache.ensure(wdc, cw, ch);
    ReleaseDC(g_smoke.hwnd, wdc);
    if (!dib_ok) {
        std::printf("[ui-smoke] FAIL dib back buffer\n");
        g_smoke.renderer.shutdown();
        Gdiplus::GdiplusShutdown(gdi_token);
        return 2;
    }

    // 阶段 1：夹具按帧切片（故意让 CSI 跨帧）
    std::string bytes = make_fixture();
    std::size_t chunk =
        (bytes.size() + static_cast<std::size_t>(frames) - 1) / static_cast<std::size_t>(frames);
    if (chunk == 0) chunk = 1;

    MSG msg{};
    auto pump = [&msg]() {
        while (PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
            TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }
    };

    g_sink = &g_smoke.inc_ms;
    for (int f = 0; f < frames; ++f) {
        std::size_t off = static_cast<std::size_t>(f) * chunk;
        if (off < bytes.size()) {
            std::size_t n = std::min(chunk, bytes.size() - off);
            g_smoke.screen.feed(bytes.substr(off, n));
        }
        InvalidateRect(g_smoke.hwnd, nullptr, FALSE);
        UpdateWindow(g_smoke.hwnd);
        pump();
        Sleep(2);
    }

    // 就地在夹具画完时截图（继续跑尾流会把画面滚走）
    Stats st = analyze(cache.bitmap(), cw, ch);
    g_smoke.shot_colors = st.colors;
    g_smoke.shot_ink = st.ink;
    std::wstring wout = to_wide_path(out);
    bool saved = save_png(cache.bitmap(), wout);
    g_sink = &g_smoke.tail_ms;

    // 阶段 2：稳态日志尾流（每帧一行 → 整屏上滚，走 memmove 路径）
    for (int k = 0; k < tail; ++k) {
        char line[256];
        std::snprintf(line, sizeof(line),
                      "\x1b[90m14:02:%02d.%03d\x1b[0m \x1b[32mrx     \x1b[0m 帧 %d  "
                      "\x1b[36m%d B\x1b[0m  \x1b[90m解析 %.1f ms / 绘制 %.1f ms\x1b[0m\r\n",
                      (k / 10) % 60, k * 7 % 1000, k + 1, 256 + k * 3, 0.4 + 0.01 * k,
                      1.2 + 0.02 * k);
        g_smoke.screen.feed(line);
        InvalidateRect(g_smoke.hwnd, nullptr, FALSE);
        UpdateWindow(g_smoke.hwnd);
        pump();
        Sleep(2);
    }

    // 满屏重绘基线（resize 兜底路径）：连续 5 次 invalidate_all + 全画
    for (int k = 0; k < 5; ++k) {
        cache.invalidate_all();
        LARGE_INTEGER fq{}, t0{}, t1{};
        QueryPerformanceFrequency(&fq);
        QueryPerformanceCounter(&t0);
        int redrawn = cache.paint(g_smoke.screen, true);
        GdiFlush();
        QueryPerformanceCounter(&t1);
        g_smoke.full_ms.push_back(qpc_ms(t0, t1, static_cast<double>(fq.QuadPart)));
        if (k == 0) std::printf("[ui-smoke] full_redraw rows=%d\n", redrawn);
    }

    // 收尾：再增量一次，保证缓存与屏幕一致
    g_sink = nullptr;
    paint_frame(cache.mem_dc(), cw, ch, nullptr);
    HDC screen_dc = GetDC(g_smoke.hwnd);
    BitBlt(screen_dc, 0, 0, cw, ch, cache.mem_dc(), 0, 0, SRCCOPY);
    ReleaseDC(g_smoke.hwnd, screen_dc);

    double inc50 = pct(g_smoke.inc_ms, 0.50);
    double inc95 = pct(g_smoke.inc_ms, 0.95);
    double incmax = g_smoke.inc_ms.empty()
                        ? 0.0
                        : *std::max_element(g_smoke.inc_ms.begin(), g_smoke.inc_ms.end());
    double full50 = pct(g_smoke.full_ms, 0.50);
    double full95 = pct(g_smoke.full_ms, 0.95);
    double avg_rows = g_smoke.inc_ms.empty()
                          ? 0.0
                          : static_cast<double>(g_smoke.redrawn_total) /
                                static_cast<double>(g_smoke.inc_ms.size());

    char shot_ansi[MAX_PATH * 2] = {0};
    WideCharToMultiByte(CP_ACP, 0, wout.c_str(), -1, shot_ansi, MAX_PATH * 2, nullptr, nullptr);

    sb3::ui::RenderMetric met = g_smoke.renderer.fit(cw, ch);
    std::printf("[ui-smoke] window=%dx%d font=%dpx grid=%dx%d cell=%dx%d\n", cw, ch, font_px,
                met.cols, met.rows, g_smoke.renderer.cell_w(), g_smoke.renderer.cell_h());
    std::printf("[ui-smoke] frames=%d+%d avg_redrawn_rows=%.2f scroll_frames=%d\n", frames, tail,
                avg_rows, g_smoke.scroll_frames);
    double tail50 = pct(g_smoke.tail_ms, 0.50);
    double tail95 = pct(g_smoke.tail_ms, 0.95);
    std::printf("[ui-smoke] inc_ms(fixture) p50=%.2f p95=%.2f max=%.2f\n", inc50, inc95, incmax);
    std::printf("[ui-smoke] tail_ms(scroll) p50=%.2f p95=%.2f scroll_hits=%d full_repaints=%d\n",
                tail50, tail95, g_smoke.tail_scroll, g_smoke.tail_full);
    std::printf("[ui-smoke] full_ms p50=%.2f p95=%.2f\n", full50, full95);
    std::printf("[ui-smoke] blit_ms p50=%.2f p95=%.2f\n", pct(g_smoke.blit_ms, 0.50), pct(g_smoke.blit_ms, 0.95));
    std::printf("[ui-smoke] colors=%d ink=%.2f%%\n", g_smoke.shot_colors, g_smoke.shot_ink);
    std::printf("[ui-smoke] shot=%s\n", shot_ansi);

    // 门槛由 16.6ms 帧预算反推：解析 ~4.2ms（S02 实测）+ 绘制/呈现 ≤12ms 留 60fps
    double blit95 = pct(g_smoke.blit_ms, 0.95);
    bool pass = saved && g_smoke.shot_colors >= 8 && g_smoke.shot_ink >= 3.0 && inc95 <= 3.0 &&
                tail95 <= 1.5 && full95 + blit95 <= 12.0 && g_smoke.tail_scroll > 0;
    std::printf("[ui-smoke] %s\n", pass ? "PASS" : "FAIL");

    g_smoke.cache = nullptr;
    g_smoke.renderer.shutdown();
    DestroyWindow(g_smoke.hwnd);
    Gdiplus::GdiplusShutdown(gdi_token);
    return pass ? 0 : 1;
}
