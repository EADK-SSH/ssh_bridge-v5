// S74 模块：main_file.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ---- S17 文件页上传/下载：前置声明（file_list_sub 里要按 Ctrl+U / 拖放直接调） ----
void pick_upload_files(HWND owner, const std::wstring& dir = L"");
void enqueue_uploads(HWND hwnd, const std::vector<std::wstring>& paths,
                     const std::wstring& dir = L"");
void handle_drop(HDROP hd, HWND hwnd);
void start_download_selected(HWND hwnd, bool open_after = false);
void request_md5_selected(HWND hwnd);
void show_file_menu(HWND hwnd, POINT pt, bool item_mode);
void file_mkdir_begin(HWND hwnd);
void file_mkdir_cancel(HWND hwnd);
void file_mkdir_commit(HWND hwnd);
void file_rename_begin(HWND hwnd);
void file_delete_selected(HWND hwnd);

// --upload=<本地路径>（可重复）：与 --self-check 同性质的调试/脚本入口，
// 主机探通后自动把文件排进当前共享目录（默认根），用于无鼠标环境验证上传链路。
struct CliUpload {
    std::wstring dir;
    std::wstring path;
};
std::vector<CliUpload> g_cli_uploads;
std::wstring g_cli_upload_dir;   // --upload-dir=<dir> 对后续 --upload 生效
bool g_cli_upload_fired = false;

void parse_cli_uploads() {
    int argc = 0;
    LPWSTR* argv = CommandLineToArgvW(GetCommandLineW(), &argc);
    if (!argv) return;
    for (int i = 0; i < argc; ++i) {
        if (wcsncmp(argv[i], L"--upload-dir=", 13) == 0) {
            g_cli_upload_dir = argv[i] + 13;
        } else if (wcsncmp(argv[i], L"--upload-common=", 16) == 0) {
            if (argv[i][16]) g_cli_uploads.push_back({L"common", argv[i] + 16});
        } else if (wcsncmp(argv[i], L"--upload=", 9) == 0) {
            if (argv[i][9]) g_cli_uploads.push_back({g_cli_upload_dir, argv[i] + 9});
        } else if (wcscmp(argv[i], L"--upload") == 0 && i + 1 < argc) {
            g_cli_uploads.push_back({g_cli_upload_dir, argv[++i]});
        }
    }
    LocalFree(argv);
}

LRESULT CALLBACK file_list_sub(HWND h, UINT msg, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (msg == WM_KEYDOWN && wp == VK_RETURN) {
        file_open_selected();
        return 0;
    }
    if (msg == WM_KEYDOWN && wp == VK_BACK) {
        file_go_up();
        return 0;
    }
    if (msg == WM_KEYDOWN && (GetKeyState(VK_CONTROL) & 0x8000)) {
        if (wp == 'U') { pick_upload_files(g_main); return 0; }
        if (wp == 'D') { start_download_selected(g_main); return 0; }
        if (wp == 'M') { request_md5_selected(g_main); return 0; }
        if (wp == 'N' && (GetKeyState(VK_SHIFT) & 0x8000)) { file_mkdir_begin(g_main); return 0; }
    }
    if (msg == WM_KEYDOWN && wp == VK_DELETE) {
        file_delete_selected(g_main);
        return 0;
    }
    if (msg == WM_KEYDOWN && wp == VK_F2) {
        file_rename_begin(g_main);
        return 0;
    }
    if (msg == WM_CONTEXTMENU) {
        POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
        bool item_mode = false;
        if (lp == (LPARAM)-1) {   // 键盘右键：按当前选中项给菜单
            RECT rc{};
            GetWindowRect(h, &rc);
            pt.x = rc.left + 40;
            pt.y = rc.top + 40;
            item_mode = ListView_GetNextItem(h, -1, LVNI_SELECTED) >= 0;
        } else {
            // 鼠标右键：先看落点是不是某一行，避免“右键空白却弹单文件菜单”
            POINT client = pt;
            ScreenToClient(h, &client);
            LVHITTESTINFO ht{};
            ht.pt = client;
            int idx = (int)SendMessageW(h, LVM_HITTEST, 0, (LPARAM)&ht);
            if (idx >= 0) {
                LVITEMW sel{};
                sel.mask = LVIF_STATE;
                sel.state = LVIS_SELECTED | LVIS_FOCUSED;
                sel.stateMask = LVIS_SELECTED | LVIS_FOCUSED;
                SendMessageW(h, LVM_SETITEMSTATE, (WPARAM)idx, (LPARAM)&sel);
                g.file_sel = idx;
                item_mode = true;
            } else {
                g.file_sel = -1;
                ListView_SetItemState(h, -1, 0, LVIS_SELECTED | LVIS_FOCUSED);
            }
            update_status();
        }
        show_file_menu(g_main, pt, item_mode);
        return 0;
    }
    if (msg == WM_DROPFILES) {   // 拖到列表上：落到当前目录
        handle_drop((HDROP)wp, g_main);
        return 0;
    }
    if (msg == WM_CHAR && (wp == 13 || wp == 8)) return 0;   // 已被上面吃掉，别让 ListView 响铃
    return DefSubclassProc(h, msg, wp, lp);
}

// ======================= 文件页：上传 / 下载 / MD5（S17） =======================
// 后端契约（src/ 零改动，只用既有路由）：
//   POST /tftp/upload?path=<rel>&offset=N[&md5=1]  body=原始字节 → 200 {"ok":true,"md5":...}
//     · 分片：按 offset 追加，末片带 md5=1 才回 md5（大文件不整块读进内存）
//   GET  /share/<rel>（兼容 /tftp/download?path=<rel>） → 200 application/octet-stream
//   GET  /tftp/md5?path=<rel> → {"ok":true,"md5":...,"size":...}

// 原始字节 POST（上传分片用）：返回 HTTP 状态码，resp 带回响应体（最多 4 KB）
int http_post_bytes(const HostTarget& t, const wchar_t* path, const unsigned char* data, size_t len,
                    std::string* resp) {
    HINTERNET ses = WinHttpOpen(L"ssh-bridge-v5-upload/1.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!ses) return 0;
    WinHttpSetTimeouts(ses, 3000, 3000, 8000, 8000);
    int code = 0;
    HINTERNET con = WinHttpConnect(ses, t.addr, (INTERNET_PORT)t.port, 0);
    if (con) {
        HINTERNET req = WinHttpOpenRequest(con, L"POST", path, nullptr, WINHTTP_NO_REFERER,
                                           WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
        if (req) {
            const unsigned char dummy = 0;
            const wchar_t* hdrs = L"Content-Type: application/octet-stream\r\n";
            // 空文件也要带 1 字节占位的指针地址，不能传 nullptr
            LPVOID body = (LPVOID)(len ? (void*)data : (void*)&dummy);
            if (WinHttpSendRequest(req, hdrs, (DWORD)-1L, body, (DWORD)len, (DWORD)len, 0) &&
                WinHttpReceiveResponse(req, nullptr)) {
                DWORD cl = sizeof(code);
                WinHttpQueryHeaders(req, WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                                    WINHTTP_HEADER_NAME_BY_INDEX, &code, &cl, nullptr);
                if (resp) {
                    resp->clear();
                    char buf[512];
                    DWORD n = 0;
                    while (resp->size() < 4096) {
                        n = 0;
                        if (!WinHttpReadData(req, buf, sizeof(buf) - 1, &n) || n == 0) break;
                        buf[n] = '\0';
                        *resp += buf;
                    }
                }
            }
            WinHttpCloseHandle(req);
        }
        WinHttpCloseHandle(con);
    }
    WinHttpCloseHandle(ses);
    return code;
}

// 二进制 GET 落盘（下载用）：返回是否成功，bytes 为落盘字节数
bool http_get_to_file(const HostTarget& t, const wchar_t* path, const std::wstring& save,
                      long long* bytes, int* status) {
    HINTERNET ses = WinHttpOpen(L"ssh-bridge-v5-download/1.0", WINHTTP_ACCESS_TYPE_NO_PROXY,
                                WINHTTP_NO_PROXY_NAME, WINHTTP_NO_PROXY_BYPASS, 0);
    if (!ses) return false;
    WinHttpSetTimeouts(ses, 3000, 5000, 15000, 15000);
    bool ok = false;
    int code = 0;
    HINTERNET con = WinHttpConnect(ses, t.addr, (INTERNET_PORT)t.port, 0);
    if (con) {
        HINTERNET req = WinHttpOpenRequest(con, L"GET", path, nullptr, WINHTTP_NO_REFERER,
                                           WINHTTP_DEFAULT_ACCEPT_TYPES, 0);
        if (req) {
            if (WinHttpSendRequest(req, WINHTTP_NO_ADDITIONAL_HEADERS, 0, WINHTTP_NO_REQUEST_DATA, 0,
                                   0, 0) &&
                WinHttpReceiveResponse(req, nullptr)) {
                DWORD cl = sizeof(code);
                WinHttpQueryHeaders(req, WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                                    WINHTTP_HEADER_NAME_BY_INDEX, &code, &cl, nullptr);
                if (code == 200) {
                    HANDLE f = CreateFileW(save.c_str(), GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                                           FILE_ATTRIBUTE_NORMAL, nullptr);
                    if (f != INVALID_HANDLE_VALUE) {
                        long long total = 0;
                        unsigned char buf[65536];
                        DWORD n = 0;
                        bool werr = false;
                        while (true) {
                            n = 0;
                            if (!WinHttpReadData(req, buf, sizeof(buf), &n) || n == 0) break;
                            DWORD wrote = 0;
                            if (!WriteFile(f, buf, n, &wrote, nullptr) || wrote != n) {
                                werr = true;
                                break;
                            }
                            total += (long long)wrote;
                        }
                        CloseHandle(f);
                        if (!werr) {
                            ok = true;
                            if (bytes) *bytes = total;
                        }
                    }
                }
            }
            WinHttpCloseHandle(req);
        }
        WinHttpCloseHandle(con);
    }
    WinHttpCloseHandle(ses);
    if (status) *status = code;
    return ok;
}

// 本地路径 → 文件名（'/' 与 '\\' 都算分隔符）
std::wstring base_name(const std::wstring& p) {
    size_t a = p.find_last_of(L'/');
    size_t b = p.find_last_of(L'\\');
    size_t s = (a == std::wstring::npos) ? b : ((b == std::wstring::npos) ? a : (std::max)(a, b));
    return (s == std::wstring::npos) ? p : p.substr(s + 1);
}

// 共享内相对路径：当前目录 + 文件名
std::string join_rel(const std::string& dir, const std::wstring& name) {
    std::string p = dir;
    if (!p.empty() && p.back() != '/') p += "/";
    p += to_utf8(name);
    return p;
}

struct UploadJob {
    HWND hwnd = nullptr;
    int idx = 0;
    std::wstring src;      // 本地绝对路径
    std::wstring name;     // 文件名
    std::string rel;       // 共享内相对路径
    long long size = 0;
    long long sent = 0;
    int ok = 0;
    int code = 0;
    std::string md5;
    char err[128] = {0};
};

DWORD WINAPI upload_thread(LPVOID param) {
    UploadJob* j = static_cast<UploadJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount && !j->rel.empty()) {
        const HostTarget& t = kHosts[j->idx];
        HANDLE f = CreateFileW(j->src.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING,
                               0, nullptr);
        if (f == INVALID_HANDLE_VALUE) {
            std::snprintf(j->err, sizeof(j->err), "open failed (%lu)", (unsigned long)GetLastError());
        } else {
            const size_t kChunk = 1u << 20;   // 1 MB/片
            std::vector<unsigned char> buf(kChunk);
            long long off = 0;
            bool fail = false;
            while (!fail) {
                DWORD n = 0;
                if (!ReadFile(f, buf.data(), (DWORD)buf.size(), &n, nullptr)) {
                    std::snprintf(j->err, sizeof(j->err), "read failed");
                    fail = true;
                    break;
                }
                bool last = (n == 0) || (off + (long long)n >= j->size);
                char q[900];
                std::snprintf(q, sizeof(q), "/tftp/upload?path=%s&offset=%lld%s",
                              url_encode(j->rel).c_str(), off, last ? "&md5=1" : "");
                std::string resp;
                int code = http_post_bytes(t, to_wide(std::string(q)).c_str(), buf.data(), n, &resp);
                j->code = code;
                if (code != 200) {
                    std::snprintf(j->err, sizeof(j->err), "HTTP %d", code);
                    fail = true;
                    break;
                }
                cJSON* r = cJSON_Parse(resp.c_str());
                if (r) {
                    cJSON* okv = cJSON_GetObjectItemCaseSensitive(r, "ok");
                    if (okv && !cJSON_IsTrue(okv)) {
                        std::snprintf(j->err, sizeof(j->err), "backend rejected");
                        fail = true;
                    }
                    cJSON* md = cJSON_GetObjectItemCaseSensitive(r, "md5");
                    if (cJSON_IsString(md)) j->md5 = md->valuestring;
                    cJSON_Delete(r);
                    if (fail) break;
                }
                off += (long long)n;
                j->sent = off;
                if (j->hwnd)
                    PostMessageW(j->hwnd, kMsgUploadProg,
                                 (WPARAM)(int)(j->size > 0 ? (off * 100 / j->size) : 100), 0);
                if (n == 0 || last) break;
            }
            CloseHandle(f);
            j->ok = !fail && !j->err[0];
        }
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgUploadDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

std::vector<std::wstring> up_queue;
std::wstring up_batch_dir;   // 本轮批次的目标目录（空 = 跟随 g.tftp_path）   // 待上传本地路径（UI 线程独占）
bool up_busy = false;

void start_upload_next(HWND hwnd);

void enqueue_uploads(HWND hwnd, const std::vector<std::wstring>& paths,
                     const std::wstring& dir) {
    if (paths.empty()) return;
    int added = 0;
    for (const std::wstring& p : paths) {
        if (p.empty()) continue;
        DWORD attr = GetFileAttributesW(p.c_str());
        if (attr == INVALID_FILE_ATTRIBUTES || (attr & FILE_ATTRIBUTE_DIRECTORY)) continue;
        up_queue.push_back(p);
        added++;
    }
    if (added == 0) {
        g.note = L"上传：没有可上传的文件（目录不支持直接上传）";
        update_status();
        return;
    }
    // 新一轮（上一批已清空且没有正在传）才重置计数，否则接着上一批累加
    if (!up_busy && up_queue.size() == (size_t)added) {
        up_batch_dir = dir;
        g.up_ok = 0;
        g.up_fail = 0;
        g.up_index = 0;
        g.up_pct = 0;
    }
    g.up_total = (int)up_queue.size() + g.up_index;   // 本轮总数（含正在传的）
    std::wstring target = dir;
    if (target.empty()) target = to_wide(g.tftp_path);
    g.note = L"上传：已排队 " + std::to_wstring(added) + L" 个文件 → " +
             (target.empty() ? std::wstring(L"共享根目录") : L"/" + target);
    update_status();
    start_upload_next(hwnd);
}

void start_upload_next(HWND hwnd) {
    if (up_busy || up_queue.empty()) {
        if (!up_busy && up_queue.empty() && g.up_total > 0) {
            g.up_busy = false;
            g.up_pct = 100;
            g.note = L"上传完成：" + std::to_wstring(g.up_ok) + L" 成功 / " +
                     std::to_wstring(g.up_fail) + L" 失败";
            g.up_note = g.note;
            update_status();
            if (g.host_probe == 2) start_list_fetch(hwnd, g.host_sel, 1, 1);   // 传完刷当前目录（quiet）
            ui_bridge_log("upload batch done ok=%d fail=%d", g.up_ok, g.up_fail);
            up_batch_dir.clear();
        }
        return;
    }
    if (g.host_probe != 2) {
        g.last_file_err = L"上传：主机来源不可达";
        g.note = g.last_file_err;
        up_queue.clear();
        g.up_busy = false;
        update_status();
        return;
    }
    std::wstring src = up_queue.front();
    up_queue.erase(up_queue.begin());
    WIN32_FILE_ATTRIBUTE_DATA fad{};
    if (!GetFileAttributesExW(src.c_str(), GetFileExInfoStandard, &fad)) {
        g.up_fail++;
        g.last_file_err = L"上传：读不到本地文件 " + base_name(src);
        update_status();
        start_upload_next(hwnd);
        return;
    }
    UploadJob* j = new UploadJob();
    j->hwnd = hwnd;
    j->idx = g.host_sel;
    j->src = src;
    j->name = base_name(src);
    j->rel = join_rel(up_batch_dir.empty() ? g.tftp_path : to_utf8(up_batch_dir), j->name);
    j->size = (long long)fad.nFileSizeLow + ((long long)fad.nFileSizeHigh << 32);
    up_busy = true;
    g.up_busy = true;
    g.up_index++;
    g.up_name = j->name;
    g.up_pct = 0;
    g.note = L"上传 " + std::to_wstring(g.up_index) + L"/" + std::to_wstring(g.up_total) + L"：" +
             j->name;
    update_status();
    ui_bridge_log("upload start %s -> %s (%lld B)", to_utf8(j->name).c_str(), j->rel.c_str(),
                  j->size);
    HANDLE th = CreateThread(nullptr, 0, upload_thread, j, 0, nullptr);
    if (th) {
        CloseHandle(th);
    } else {
        up_busy = false;
        g.up_busy = false;
        g.up_fail++;
        delete j;
        start_upload_next(hwnd);
    }
}

// 下载落盘目录：%USERPROFILE%\Downloads\ssh-bridge（与浏览器下载区分，便于回溯）
std::wstring download_dir() {
    wchar_t up[MAX_PATH] = {0};
    std::wstring dir;
    if (GetEnvironmentVariableW(L"USERPROFILE", up, MAX_PATH))
        dir = std::wstring(up) + L"\\Downloads\\ssh-bridge";
    else
        dir = L"C:\\ssh-bridge-downloads";
    SHCreateDirectoryExW(nullptr, dir.c_str(), nullptr);
    return dir;
}

// 重名不覆盖：name → name (1).ext
std::wstring unique_path(const std::wstring& dir, const std::wstring& name) {
    std::wstring p = dir + L"\\" + name;
    if (GetFileAttributesW(p.c_str()) == INVALID_FILE_ATTRIBUTES) return p;
    std::wstring stem = name, ext;
    size_t dot = name.find_last_of(L'.');
    if (dot != std::wstring::npos && dot > 0) {
        stem = name.substr(0, dot);
        ext = name.substr(dot);
    }
    for (int i = 1; i < 1000; ++i) {
        std::wstring cand = dir + L"\\" + stem + L" (" + std::to_wstring(i) + L")" + ext;
        if (GetFileAttributesW(cand.c_str()) == INVALID_FILE_ATTRIBUTES) return cand;
    }
    return p;
}

struct DownloadJob {
    HWND hwnd = nullptr;
    int idx = 0;
    std::wstring name;
    std::string rel;
    std::wstring save;
    bool open_after = false;   // 双击/“打开”文件：下载完成后交给默认程序
    long long bytes = 0;
    int ok = 0;
    int code = 0;
    char err[128] = {0};
};

DWORD WINAPI download_thread(LPVOID param) {
    DownloadJob* j = static_cast<DownloadJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount && !j->rel.empty()) {
        std::wstring path = L"/share/" + to_wide(url_encode(j->rel));
        long long n = 0;
        int code = 0;
        if (http_get_to_file(kHosts[j->idx], path.c_str(), j->save, &n, &code)) {
            j->ok = 1;
            j->bytes = n;
            j->code = code;
        } else {
            std::snprintf(j->err, sizeof(j->err), "HTTP %d", code);
            j->code = code;
            DeleteFileW(j->save.c_str());   // 失败不留半截文件
        }
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgDownloadDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_download_selected(HWND hwnd, bool open_after) {
    std::wstring name, type;
    if (!file_selected_row(&name, &type)) {
        g.note = L"下载：文件页未选中条目";
        update_status();
        return;
    }
    if (type == L"目录") {
        g.note = L"下载：" + name + L" 是目录（先进入再选文件）";
        update_status();
        return;
    }
    if (g.host_probe != 2) {
        g.last_file_err = L"下载：主机来源不可达";
        g.note = g.last_file_err;
        update_status();
        return;
    }
    if (g.dl_busy) {
        g.note = L"下载：上一个文件还在传";
        update_status();
        return;
    }
    DownloadJob* j = new DownloadJob();
    j->hwnd = hwnd;
    j->idx = g.host_sel;
    j->name = name;
    j->rel = join_rel(g.tftp_path, name);
    j->save = unique_path(download_dir(), name);
    j->open_after = open_after;
    g.dl_busy = true;
    g.note = L"下载中：" + name;
    update_status();
    ui_bridge_log("download start %s -> %s", j->rel.c_str(), to_utf8(j->save).c_str());
    HANDLE th = CreateThread(nullptr, 0, download_thread, j, 0, nullptr);
    if (th) {
        CloseHandle(th);
    } else {
        g.dl_busy = false;
        g.dl_fail++;
        delete j;
        start_download_selected(hwnd);
    }
}

void file_open_selected() {
    std::wstring name, type;
    if (!file_selected_row(&name, &type)) {
        g.note = L"文件页：未选中条目";
        update_status();
        return;
    }
    if (type == L"目录") {
        file_enter_selected();
        return;
    }
    // 文件：先落到本地下载目录，下载完成后再打开；不在远端直接执行
    start_download_selected(g_main, true);
}

// ======================= S32：通道日志下载（GET /log/download） =======================
const UINT kMsgLogDlDone = WM_APP + 0x060C;   // S32：日志下载完成（避开 0608/0609）
struct LogDlJob {
    HWND hwnd = nullptr;
    int idx = 0;
    std::wstring chan;
    std::wstring save;
    long long n = 0;
    int code = 0;
};
static std::wstring log_stamp() {
    SYSTEMTIME st{};
    GetLocalTime(&st);
    wchar_t b[64];
    std::swprintf(b, 64, L"%04d%02d%02d-%02d%02d%02d", st.wYear, st.wMonth, st.wDay, st.wHour,
                  st.wMinute, st.wSecond);
    return b;
}
DWORD WINAPI logdl_thread(LPVOID param) {
    LogDlJob* j = static_cast<LogDlJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount && !j->chan.empty()) {
        std::wstring path = L"/log/download?link=" + to_wide(url_encode(to_utf8(j->chan))) +
                            L"&raw=0";
        long long n = 0;
        int code = 0;
        if (http_get_to_file(kHosts[j->idx], path.c_str(), j->save, &n, &code)) {
            j->n = n;
            j->code = code;
        } else {
            j->code = code;
            DeleteFileW(j->save.c_str());   // 失败不留半截文件
        }
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgLogDlDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_log_download(HWND hwnd) {
    std::wstring ch = term_focus_chan();
    if (ch.empty()) {
        g.note = L"下载日志：先在通道列表里选一个通道";
        update_status();
        return;
    }
    if (g.host_probe != 2) {
        g.note = L"下载日志：主机来源不可达";
        update_status();
        return;
    }
    LogDlJob* j = new LogDlJob();
    j->hwnd = hwnd;
    j->idx = g.host_sel;
    j->chan = ch;
    j->save = unique_path(download_dir(), ch + L"-" + log_stamp() + L".log");
    g.note = L"正在下载日志：" + ch + L" …";
    update_status();
    ui_bridge_log("log download start chan=%s save=%s", to_utf8(ch).c_str(),
                  to_utf8(j->save).c_str());
    HANDLE th = CreateThread(nullptr, 0, logdl_thread, j, 0, nullptr);
    if (th) {
        CloseHandle(th);
    } else {
        g.note = L"下载日志：线程创建失败";
        delete j;
        update_status();
    }
}

// MD5：只读查询，用来核对「本地文件与共享内文件一致」
struct Md5Job {
    HWND hwnd = nullptr;
    int idx = 0;
    std::wstring name;
    std::string rel;
    int ok = 0;
    char md5[40] = {0};
    long long size = 0;
    char err[96] = {0};
};

DWORD WINAPI md5_thread(LPVOID param) {
    Md5Job* j = static_cast<Md5Job*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount && !j->rel.empty()) {
        std::string body;
        int ms = 0;
        wchar_t path[900];
        std::swprintf(path, 900, L"/tftp/md5?path=%ls", to_wide(url_encode(j->rel)).c_str());
        if (http_get_path(kHosts[j->idx], path, &body, &ms)) {
            cJSON* r = cJSON_Parse(body.c_str());
            if (r) {
                cJSON* md = cJSON_GetObjectItemCaseSensitive(r, "md5");
                cJSON* sz = cJSON_GetObjectItemCaseSensitive(r, "size");
                if (cJSON_IsString(md)) {
                    std::snprintf(j->md5, sizeof(j->md5), "%s", md->valuestring);
                    j->size = cJSON_IsNumber(sz) ? (long long)sz->valuedouble : 0;
                    j->ok = 1;
                } else {
                    std::snprintf(j->err, sizeof(j->err), "md5 field missing");
                }
                cJSON_Delete(r);
            } else {
                std::snprintf(j->err, sizeof(j->err), "bad json");
            }
        } else {
            std::snprintf(j->err, sizeof(j->err), "GET /tftp/md5 failed");
        }
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgMd5Done, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void request_md5_selected(HWND hwnd) {
    std::wstring name, type;
    if (!file_selected_row(&name, &type)) {
        g.note = L"MD5：文件页未选中条目";
        update_status();
        return;
    }
    if (type == L"目录") {
        g.note = L"MD5：" + name + L" 是目录";
        update_status();
        return;
    }
    if (g.host_probe != 2) {
        g.note = L"MD5：主机来源不可达";
        update_status();
        return;
    }
    Md5Job* j = new Md5Job();
    j->hwnd = hwnd;
    j->idx = g.host_sel;
    j->name = name;
    j->rel = join_rel(g.tftp_path, name);
    g.note = L"MD5 计算中：" + name;
    update_status();
    HANDLE th = CreateThread(nullptr, 0, md5_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else delete j;
}


// ======================= S31：右键菜单矩阵（一处可点的面一份菜单） =======================
// 表驱动：同一张 MenuItem 表同时用于两件事——①CreatePopupMenu 真弹；②登记成 role=menu 的
// 虚拟控件（id 形如 ctx.*）进 /ui-tree。这样「菜单里有这一项」与「测试点得到这一项」是同一份
// 数据，不会出现菜单里摆着、代码里却没有的死项。cmd==0 的行是分隔线。
struct MenuItem {
    const char* bridge;    // 桥接虚拟 id（role=menu）
    const wchar_t* text;   // 菜单文案
    UINT cmd;              // WM_COMMAND id（与工具栏同一条路径）；0 = 分隔线
};
#define CTX_N(a) (int)(sizeof(a) / sizeof((a)[0]))
// 表里含分隔线（cmd==0），对外统计的「菜单项数」必须扣掉分隔线
static int ctx_n_items(const MenuItem* it, int n) {
    int k = 0;
    for (int i = 0; i < n; ++i)
        if (it[i].cmd != 0) ++k;
    return k;
}

int g_ed_ops = 0;        // 编辑器/剪贴板动作次数
int g_dev_ops = 0;       // 网络设备右键动作次数
int g_chan_batch = 0;    // 批量开关累计涉及的通道数
int g_chan_ctx_mode = 0; // 通道右键场景：1=选中通道，2=空白处
std::wstring g_chan_ctx_name; // 选中的通道名（空白菜单为空）
int g_chan_ctx_n = 0;    // 当前右键菜单实际可执行项数（不含分隔线/标题）
int g_stty_ok = 0;       // stty sane 下发次数
int g_fullscreen = 0;    // 全屏态
RECT g_win_rect_saved{}; // 全屏前的窗口矩形

// 通道列表右键分两类：
//   ① 选中通道：常用动作一级平铺；串口控制 / 文件与日志进二级（一级项禁止再出现在二级）。
//   ② 空白处：刷新/批量/新建/配置一级平铺。
// 表仍全部登记 UI 桥虚拟项；弹窗层级由 show_channel_menu 组。
const MenuItem kChanCtxActionMenu[] = {
    {"ctx.chan.activate", L"在此通道开终端", CMD_CH_ACTIVATE},
    {"ctx.chan.edit", L"编辑通道参数…", CMD_CH_EDIT},
    {"ctx.chan.reconnect", L"重连当前通道", CMD_CH_RECONNECT},
    {"ctx.chan.open", L"打开通道（enable=true）", CMD_CH_OPEN_SERIAL},
    {"ctx.chan.close", L"关闭通道（enable=false）", CMD_CH_CLOSE_SERIAL},
    {"ctx.chan.inbound", L"查看入站地址 / 入站 SSH 访问方式…", CMD_CH_INBOUND},
};

const MenuItem kChanCtxSerialParamMenu[] = {
    {"ctx.chan.serial", L"串口参数（波特率 / 数据位 / 校验 / 流控）…", CMD_CH_SERIAL_PARAMS},
};

const MenuItem kChanCtxSerialMenu[] = {
    {"ctx.chan.ser_open", L"打开串口（连接设备）", CMD_CH_SER_OPEN},
    {"ctx.chan.ser_close", L"关闭串口（断开设备）", CMD_CH_SER_CLOSE},
    {"ctx.chan.ser_reconnect", L"重新连接串口设备", CMD_CH_SER_RECONNECT},
    {"ctx.chan.dtr", L"翻转 DTR（复位 / 下载模式常用）", CMD_CH_DTR},
    {"ctx.chan.rts", L"翻转 RTS", CMD_CH_RTS},
    {"ctx.chan.break", L"发送 Break", CMD_CH_BREAK},
    {"ctx.chan.eol_lf", L"行尾设为 LF", CMD_CH_EOL_LF},
    {"ctx.chan.eol_cr", L"行尾设为 CR", CMD_CH_EOL_CR},
    {"ctx.chan.eol_crlf", L"行尾设为 CRLF", CMD_CH_EOL_CRLF},
    {"ctx.chan.ts", L"切换时间戳", CMD_CH_TIMESTAMP},
    {"ctx.chan.disk", L"切换磁盘日志", CMD_CH_DISK_LOG},
};

const MenuItem kChanCtxFileMenu[] = {
    {"ctx.chan.sftp", L"打开文件页（TFTP / Share）", CMD_CH_OPEN_FILES},
    {"ctx.chan.logdl", L"下载该通道日志…", CMD_VIEW_LOG_DOWNLOAD},
};

const MenuItem kChanCtxSshMenu[] = {
    {"ctx.chan.copy", L"复制 SSH 连接命令", CMD_CH_COPY_SSH},
};

const MenuItem kChanCtxDangerMenu[] = {
    {"ctx.chan.delete", L"删除通道（5 秒内二按确认）", CMD_CH_DELETE},
};

// 空白处：全部通道功能（不针对某一通道）
const MenuItem kChanCtxGlobalActionMenu[] = {
    {"ctx.chan.refresh", L"刷新通道列表\tF5", CMD_VIEW_REFRESH},
    {"ctx.chan.batch_open", L"批量：全部打开串口", CMD_CH_BATCH_OPEN},
    {"ctx.chan.batch_close", L"批量：全部关闭串口", CMD_CH_BATCH_CLOSE},
};

// 空白处：新建通道 / 全局配置
const MenuItem kChanCtxGlobalNewMenu[] = {
    {"ctx.chan.new_serial", L"新建串口通道…", CMD_FILE_NEW_SERIAL},
    {"ctx.chan.new_ssh", L"新建 SSH 通道…", CMD_FILE_NEW_SSH},
    {"ctx.chan.reload", L"重新加载配置", CMD_CH_RELOAD_CONFIG},
    {"ctx.chan.global_cfg", L"全局配置…", CMD_SVC_GLOBAL_CFG},
};

// 文件页右键
const MenuItem kFileCtxMenu[] = {
    {"ctx.file.open", L"打开（目录进入 / 文件下载后打开）", CMD_FILE_CTX_OPEN},
    {"ctx.file.rename", L"重命名…\tF2", CMD_FILE_CTX_RENAME},
    {"ctx.file.upload", L"上传本地文件…\tCtrl+U", CMD_FILE_CTX_UPLOAD},
    {"ctx.file.upboard", L"上传到该通道目录…", CMD_FILE_UPLOAD_BOARD},
    {"ctx.file.upcommon", L"上传到 common 目录…", CMD_FILE_UPLOAD_COMMON},
    {"ctx.file.download", L"下载选中文件\tCtrl+D", CMD_FILE_CTX_DOWNLOAD},
    {"ctx.file.md5", L"计算 MD5\tCtrl+M", CMD_FILE_CTX_MD5},
    {"ctx.file.mkdir", L"新建文件夹…\tCtrl+Shift+N", CMD_FILE_CTX_MKDIR},
    {"ctx.file.delete", L"删除选中项（目录含子项，5 秒内二按确认）", CMD_FILE_CTX_DELETE},
    {"ctx.file.openexpl", L"在资源管理器打开目录", CMD_FILE_CTX_OPEN_EXPL},
    {"", nullptr, 0},
    {"ctx.file.refresh", L"刷新列表\tF5", CMD_FILE_CTX_FIRST + 100},
    {"ctx.file.up", L"返回上级\tBackspace", CMD_FILE_CTX_FIRST + 101},
};

// 网络设备页右键（v3 的「复制 SSH / 浏览器打开 / 移除 / 设为来源」按 v4 接口口径落地）
const MenuItem kDevCtxMenu[] = {
    {"ctx.dev.source", L"设为通道来源", CMD_DEV_SET_SOURCE},
    {"ctx.dev.remove_source", L"移除通道来源", CMD_DEV_REMOVE_SOURCE},
    {"ctx.dev.browser", L"浏览器打开该主机", CMD_DEV_OPEN_BROWSER},
    {"ctx.dev.addr", L"复制地址（IP:端口）", CMD_DEV_COPY_ADDR},
    {"", nullptr, 0},
    {"ctx.dev.tcpfwd", L"TCP 转发映射…", CMD_DEV_OPEN_TCPFWD},
    {"ctx.dev.refresh", L"刷新网络设备\tF5", CMD_DEV_REFRESH},
};

// 终端右键（S91）：一级只放常用；发送/上传/分屏等进二级，保证菜单能完整显示。
// 桥接仍登记全部项（各子表），弹窗由 show_term_menu 组层级。
const MenuItem kTermCtxPrimary[] = {
    {"ctx.term.copy", L"复制", CMD_VIEW_COPY},
    {"ctx.term.copy_all", L"复制全部", CMD_VIEW_COPY_ALL},
    {"ctx.term.paste", L"粘贴", CMD_VIEW_PASTE},
    {"ctx.term.clear", L"清屏（只清本地显示）", CMD_VIEW_CLEAR},
    {"", nullptr, 0},
    {"ctx.term.reconnect", L"重连并补日志", CMD_VIEW_RECONNECT},
    {"ctx.term.stty", L"stty sane（救回被刷乱的终端）", CMD_VIEW_STTY},
};
const MenuItem kTermCtxSize[] = {
    {"ctx.term.sync_size", L"同步当前窗口大小到对端", CMD_VIEW_SYNC_SIZE},
    {"", nullptr, 0},
    {"ctx.term.size_80x24", L"80×24", CMD_VIEW_SIZE_80x24},
    {"ctx.term.size_100x30", L"100×30", CMD_VIEW_SIZE_100x30},
    {"ctx.term.size_120x40", L"120×40", CMD_VIEW_SIZE_120x40},
    {"ctx.term.size_132x43", L"132×43", CMD_VIEW_SIZE_132x43},
};
const MenuItem kTermCtxFont[] = {
    {"ctx.term.font_up", L"放大字号", CMD_VIEW_FONT_UP},
    {"ctx.term.font_dn", L"缩小字号", CMD_VIEW_FONT_DN},
    {"ctx.term.font_reset", L"默认字号", CMD_VIEW_FONT_RESET},
};
const MenuItem kTermCtxSend[] = {
    {"ctx.term.send_xmodem", L"XMODEM / loadx…", CMD_TERM_SENDFILE_XMODEM},
    {"ctx.term.send_ymodem", L"YMODEM / loady…", CMD_TERM_SENDFILE_YMODEM},
    {"ctx.term.send_kermit", L"Kermit / loadb…", CMD_TERM_SENDFILE_KERMIT},
    {"ctx.term.send_srec", L"S-Record / loads…", CMD_TERM_SENDFILE_SREC},
    {"ctx.term.send_zmodem", L"ZMODEM / rz…", CMD_TERM_SENDFILE_ZMODEM},
    {"ctx.term.send_raw", L"原始字节…", CMD_TERM_SENDFILE_RAW},
};
const MenuItem kTermCtxUpload[] = {
    {"ctx.term.upload_board", L"上传到板目录…", CMD_TERM_UPLOAD_BOARD},
    {"ctx.term.upload_common", L"上传到 common…", CMD_TERM_UPLOAD_COMMON},
};
const MenuItem kTermCtxFind[] = {
    {"ctx.term.find", L"查找…（聚焦搜索框）", CMD_VIEW_FIND},
    {"ctx.term.find_next", L"查找下一个（F3）", CMD_VIEW_FIND_NEXT},
    {"ctx.term.find_prev", L"查找上一个（Shift+F3）", CMD_VIEW_FIND_PREV},
    {"", nullptr, 0},
    {"ctx.term.history", L"重新载入完整历史", CMD_VIEW_LOAD_HISTORY},
    {"ctx.term.logdl", L"下载日志到文件…", CMD_VIEW_LOG_DOWNLOAD},
    {"ctx.term.save", L"保存缓冲到文件…", CMD_VIEW_SAVE_BUFFER},
};
const MenuItem kTermCtxView[] = {
    {"ctx.term.block", L"块选模式（矩形选）", CMD_VIEW_SEL_BLOCK},
    {"ctx.term.ts", L"切换时间戳", CMD_VIEW_TS},
    {"ctx.term.disk", L"切换磁盘日志", CMD_VIEW_DISK},
    {"ctx.term.fullscreen", L"全屏切换", CMD_VIEW_FULLSCREEN},
};
const MenuItem kTermCtxSplit[] = {
    {"ctx.term.split1", L"单窗格", CMD_VIEW_SPLIT_1},
    {"ctx.term.split2lr", L"左右双窗格", CMD_VIEW_SPLIT_2_LR},
    {"ctx.term.split2", L"上下双窗格", CMD_VIEW_SPLIT_2},
    {"ctx.term.split3l2r1", L"左二右一", CMD_VIEW_SPLIT_3_L2R1},
    {"ctx.term.split3l1r2", L"左一右二", CMD_VIEW_SPLIT_3_L1R2},
    {"ctx.term.split4", L"四窗格", CMD_VIEW_SPLIT_4},
};

// 搜索框右键（系统 EDIT 没有默认菜单，必须自己给）
const MenuItem kSearchCtxMenu[] = {
    {"ctx.search.undo", L"撤销\tCtrl+Z", CMD_ED_UNDO},
    {"", nullptr, 0},
    {"ctx.search.cut", L"剪切\tCtrl+X", CMD_ED_CUT},
    {"ctx.search.copy", L"复制\tCtrl+C", CMD_ED_COPY},
    {"ctx.search.paste", L"粘贴\tCtrl+V", CMD_ED_PASTE},
    {"", nullptr, 0},
    {"ctx.search.selectall", L"全选\tCtrl+A", CMD_ED_SELECT_ALL},
    {"ctx.search.clear", L"清空", CMD_ED_CLEAR},
};

// 主机来源下拉右键
const MenuItem kHostCtxMenu[] = {
    {"ctx.host.refresh", L"重新探活当前来源（/health）", CMD_HOST_REFRESH},
    {"ctx.host.copy", L"复制当前来源地址", CMD_HOST_COPY},
    {"ctx.host.remove", L"移除当前通道来源", CMD_HOST_REMOVE},
    {"", nullptr, 0},
    {"ctx.host.config", L"编辑主机列表 hosts.json…", CMD_HOST_CONFIG},
};

// 服务面板列表右键
const MenuItem kSvcCtxMenu[] = {
    {"ctx.svc.name", L"复制服务名", CMD_SVC_CTX_NAME},
    {"ctx.svc.body", L"复制右侧状态文本", CMD_SVC_CTX_BODY},
    {"", nullptr, 0},
    {"ctx.svc.refresh", L"刷新服务状态", CMD_SVC_CTX_REFRESH},
};

const MenuItem kBeCtxMenu[] = {
    {"ctx.be.up", L"上移一位", CMD_BE_UP},
    {"ctx.be.down", L"下移一位", CMD_BE_DOWN},
    {"", nullptr, 0},
    {"ctx.be.copy_id", L"复制 id", CMD_BE_COPY_ID},
    {"ctx.be.copy_script", L"复制脚本", CMD_BE_COPY_SCRIPT},
    {"", nullptr, 0},
    {"ctx.be.del", L"删除该脚本按钮", CMD_BE_DEL},
};

const MenuItem kUpdCtxMenu[] = {
    {"ctx.upd.ver", L"复制版本信息", CMD_UPD_CTX_VER},
    {"ctx.upd.stat", L"复制当前状态", CMD_UPD_CTX_STAT},
    {"", nullptr, 0},
    {"ctx.upd.clear", L"清空更新记录", CMD_UPD_CTX_CLEAR},
};

const MenuItem kSfCtxMenu[] = {
    {"ctx.sf.path", L"复制文件路径", CMD_SF_CTX_PATH},
    {"ctx.sf.browse", L"另选文件…", CMD_SF_CTX_BROWSE},
    {"", nullptr, 0},
    {"ctx.sf.clear", L"清空传输记录", CMD_SF_CTX_CLEAR},
};

/* S39：发送按键序列面板右键（序列输入框 / 状态行） */
const MenuItem kSeqCtxMenu[] = {
    {"ctx.seq.copy_keys", L"复制序列文本", CMD_SEQ_CTX_COPY_KEYS},
    {"ctx.seq.copy_cmd", L"复制等价说明", CMD_SEQ_CTX_COPY_CMD},
    {"", nullptr, 0},
    {"ctx.seq.clear", L"清空序列", CMD_SEQ_CTX_CLEAR},
};

const int g_ctx_items = ctx_n_items(kChanCtxActionMenu, CTX_N(kChanCtxActionMenu)) +
                        ctx_n_items(kChanCtxSerialParamMenu, CTX_N(kChanCtxSerialParamMenu)) +
                        ctx_n_items(kChanCtxSerialMenu, CTX_N(kChanCtxSerialMenu)) +
                        ctx_n_items(kChanCtxFileMenu, CTX_N(kChanCtxFileMenu)) +
                        ctx_n_items(kChanCtxSshMenu, CTX_N(kChanCtxSshMenu)) +
                        ctx_n_items(kChanCtxDangerMenu, CTX_N(kChanCtxDangerMenu)) +
                        ctx_n_items(kChanCtxGlobalActionMenu, CTX_N(kChanCtxGlobalActionMenu)) +
                        ctx_n_items(kChanCtxGlobalNewMenu, CTX_N(kChanCtxGlobalNewMenu)) +
                        ctx_n_items(kFileCtxMenu, CTX_N(kFileCtxMenu)) +
                        ctx_n_items(kDevCtxMenu, CTX_N(kDevCtxMenu)) +
                        ctx_n_items(kTermCtxPrimary, CTX_N(kTermCtxPrimary)) +
                        ctx_n_items(kTermCtxSize, CTX_N(kTermCtxSize)) +
                        ctx_n_items(kTermCtxFont, CTX_N(kTermCtxFont)) +
                        ctx_n_items(kTermCtxSend, CTX_N(kTermCtxSend)) +
                        ctx_n_items(kTermCtxUpload, CTX_N(kTermCtxUpload)) +
                        ctx_n_items(kTermCtxFind, CTX_N(kTermCtxFind)) +
                        ctx_n_items(kTermCtxView, CTX_N(kTermCtxView)) +
                        ctx_n_items(kTermCtxSplit, CTX_N(kTermCtxSplit)) +
                        ctx_n_items(kSearchCtxMenu, CTX_N(kSearchCtxMenu)) +
                        ctx_n_items(kHostCtxMenu, CTX_N(kHostCtxMenu)) +
                        ctx_n_items(kSvcCtxMenu, CTX_N(kSvcCtxMenu)) +
                        ctx_n_items(kBeCtxMenu, CTX_N(kBeCtxMenu)) +
                        ctx_n_items(kSfCtxMenu, CTX_N(kSfCtxMenu)) +
                        ctx_n_items(kUpdCtxMenu, CTX_N(kUpdCtxMenu)) +
                        ctx_n_items(kSeqCtxMenu, CTX_N(kSeqCtxMenu));
const int g_term_menu_items = ctx_n_items(kTermCtxPrimary, CTX_N(kTermCtxPrimary)) +
                              ctx_n_items(kTermCtxSize, CTX_N(kTermCtxSize)) +
                              ctx_n_items(kTermCtxFont, CTX_N(kTermCtxFont)) +
                              ctx_n_items(kTermCtxSend, CTX_N(kTermCtxSend)) +
                              ctx_n_items(kTermCtxUpload, CTX_N(kTermCtxUpload)) +
                              ctx_n_items(kTermCtxFind, CTX_N(kTermCtxFind)) +
                              ctx_n_items(kTermCtxView, CTX_N(kTermCtxView)) +
                              ctx_n_items(kTermCtxSplit, CTX_N(kTermCtxSplit));

void show_ctx(HWND owner, POINT pt, const MenuItem* items, int n, bool bottom_align) {
    HMENU m = CreatePopupMenu();
    if (!m) return;
    for (int i = 0; i < n; ++i) {
        if (items[i].cmd == 0) {
            AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
            continue;
        }
        AppendMenuW(m, MF_STRING, items[i].cmd, items[i].text);
    }
    SetForegroundWindow(owner);
    UINT flags = TPM_LEFTALIGN | TPM_RIGHTBUTTON | (bottom_align ? TPM_BOTTOMALIGN : TPM_TOPALIGN);
    sb3::theme::menu_popup(m, flags, pt.x, pt.y, owner);
    DestroyMenu(m);
}

// 复制一段文字进剪贴板：本机锁屏时 OpenClipboard 会失败，如实返回 false（不假装成功）
bool clip_put_text(HWND owner, const std::wstring& text) {
    bool opened = false;
    for (int i = 0; i < 5 && !opened; ++i) {
        opened = OpenClipboard(owner) != 0;
        if (!opened) Sleep(20);
    }
    if (!opened) return false;
    bool ok = false;
    if (EmptyClipboard()) {
        HGLOBAL hg = GlobalAlloc(GMEM_MOVEABLE, (text.size() + 1) * sizeof(wchar_t));
        if (hg) {
            wchar_t* d = (wchar_t*)GlobalLock(hg);
            if (d) {
                memcpy(d, text.c_str(), (text.size() + 1) * sizeof(wchar_t));
                GlobalUnlock(hg);
                ok = SetClipboardData(CF_UNICODETEXT, hg) != nullptr;
            }
        }
    }
    CloseClipboard();
    return ok;
}

// 网络设备列表当前行：地址 / 端口 / 来源
bool read_selected_dev(std::wstring* ip, std::wstring* port, std::wstring* src) {
    if (!g_list[2]) return false;
    int idx = ListView_GetNextItem(g_list[2], -1, LVNI_SELECTED);
    if (idx < 0) return false;
    wchar_t a[128]{}, b[64]{}, d[64]{};
    LVITEMW it{};
    it.mask = LVIF_TEXT;
    it.iItem = idx;
    it.pszText = a;
    it.cchTextMax = 128;
    SendMessageW(g_list[2], LVM_GETITEMTEXTW, idx, (LPARAM)&it);
    it.iSubItem = 1;
    it.pszText = b;
    it.cchTextMax = 64;
    SendMessageW(g_list[2], LVM_GETITEMTEXTW, idx, (LPARAM)&it);
    it.iSubItem = 2;
    it.pszText = d;
    it.cchTextMax = 64;
    SendMessageW(g_list[2], LVM_GETITEMTEXTW, idx, (LPARAM)&it);
    if (ip) *ip = a;
    if (port) *port = b;
    if (src) *src = d;
    return a[0] != 0;
}

void show_dev_menu(HWND hwnd, POINT pt) {
    show_ctx(hwnd, pt, kDevCtxMenu, CTX_N(kDevCtxMenu), false);
}
void show_search_menu(HWND hwnd, POINT pt) {
    show_ctx(hwnd, pt, kSearchCtxMenu, CTX_N(kSearchCtxMenu), false);
}
void show_host_menu(HWND hwnd, POINT pt) {
    show_ctx(hwnd, pt, kHostCtxMenu, CTX_N(kHostCtxMenu), false);
}

// 搜索框 / 主机下拉：系统控件不给自己弹菜单，用子类化接管 WM_CONTEXTMENU
LRESULT CALLBACK search_sub(HWND h, UINT msg, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (msg == WM_KEYDOWN && wp == VK_F3) {
        term_find_jump((GetKeyState(VK_SHIFT) & 0x8000) ? -1 : 1);
        return 0;
    }
    if (msg == WM_CONTEXTMENU) {
        POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
        if (lp == (LPARAM)-1) {
            RECT rc{};
            GetWindowRect(h, &rc);
            pt.x = rc.left + 8;
            pt.y = rc.bottom;
        }
        show_search_menu(g_main ? g_main : h, pt);
        return 0;
    }
    return DefSubclassProc(h, msg, wp, lp);
}
LRESULT CALLBACK host_sub(HWND h, UINT msg, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (msg == WM_CONTEXTMENU) {
        POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
        if (lp == (LPARAM)-1) {
            RECT rc{};
            GetWindowRect(h, &rc);
            pt.x = rc.left + 8;
            pt.y = rc.bottom;
        }
        show_host_menu(g_main ? g_main : h, pt);
        return 0;
    }
    return DefSubclassProc(h, msg, wp, lp);
}

// 全屏：无边框铺满当前显示器（会重排布局，终端行列随之变化）
void toggle_fullscreen(HWND hwnd) {
    if (!hwnd) return;
    if (!g_fullscreen) {
        GetWindowRect(hwnd, &g_win_rect_saved);
        MONITORINFO mi{};
        mi.cbSize = sizeof(mi);
        HMONITOR mon = MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST);
        if (!GetMonitorInfoW(mon, &mi)) return;
        SetWindowLongW(hwnd, GWL_STYLE, WS_POPUP | WS_VISIBLE);
        SetWindowPos(hwnd, nullptr, mi.rcMonitor.left, mi.rcMonitor.top,
                     mi.rcMonitor.right - mi.rcMonitor.left,
                     mi.rcMonitor.bottom - mi.rcMonitor.top,
                     SWP_NOZORDER | SWP_FRAMECHANGED | SWP_SHOWWINDOW);
        g_fullscreen = 1;
    } else {
        SetWindowLongW(hwnd, GWL_STYLE, WS_OVERLAPPEDWINDOW | WS_VISIBLE);
        SetWindowPos(hwnd, nullptr, g_win_rect_saved.left, g_win_rect_saved.top,
                     g_win_rect_saved.right - g_win_rect_saved.left,
                     g_win_rect_saved.bottom - g_win_rect_saved.top,
                     SWP_NOZORDER | SWP_FRAMECHANGED | SWP_SHOWWINDOW);
        g_fullscreen = 0;
    }
    g.note = g_fullscreen ? L"已进入全屏（再点一次退出）" : L"已退出全屏";
    InvalidateRect(hwnd, nullptr, TRUE);
    update_status();
}

// 文件页右键：选中条目只给该条目的动作；空白处所有动作平铺，不再套二级子菜单。
void show_file_menu(HWND hwnd, POINT pt, bool item_mode) {
    HMENU m = CreatePopupMenu();
    if (!m) return;
    std::wstring name, type;
    bool selected = item_mode && file_selected_row(&name, &type);
    if (selected) {
        std::wstring hdr = L"文件：" + name + L"  ·  " + (type == L"目录" ? L"目录" : L"文件");
        AppendMenuW(m, MF_STRING | MF_DISABLED, 0, hdr.c_str());
        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_OPEN,
                    type == L"目录" ? L"打开（进入目录）" : L"打开（下载后打开）");
        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_RENAME, L"重命名…\tF2");
        if (type != L"目录") {
            AppendMenuW(m, MF_STRING, CMD_FILE_CTX_DOWNLOAD, L"下载到本地…\tCtrl+D");
            AppendMenuW(m, MF_STRING, CMD_FILE_CTX_MD5, L"计算 MD5…\tCtrl+M");
        }
        AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_DELETE,
                    type == L"目录" ? L"删除目录（含全部子项，5 秒内二按确认）"
                                    : L"删除文件（5 秒内二按确认）");
    } else {
        // 空白右键：S70 起全部平铺，不再用「上传… / 新建… / 浏览…」二级子菜单。
        if (g_list[1]) ListView_SetItemState(g_list[1], -1, 0, LVIS_SELECTED | LVIS_FOCUSED);
        g.file_sel = -1;
        update_status();
        AppendMenuW(m, MF_STRING | MF_DISABLED, 0, L"未选中文件 · 全部操作");

        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_UPLOAD, L"上传本地文件…\tCtrl+U");
        AppendMenuW(m, MF_STRING, CMD_FILE_UPLOAD_BOARD, L"上传到该通道目录…");
        AppendMenuW(m, MF_STRING, CMD_FILE_UPLOAD_COMMON, L"上传到 common 目录…");
        AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_MKDIR, L"新建文件夹…\tCtrl+Shift+N");
        AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_FIRST + 100, L"刷新列表\tF5");
        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_FIRST + 101, L"返回上级\tBackspace");
        AppendMenuW(m, MF_STRING, CMD_FILE_CTX_OPEN_EXPL, L"在资源管理器打开下载目录");
    }
    SetForegroundWindow(hwnd);
    sb3::theme::menu_popup(m, TPM_LEFTALIGN | TPM_RIGHTBUTTON | TPM_TOPALIGN, pt.x, pt.y, hwnd);
    DestroyMenu(m);
}

// 多选文件对话框：一次可排多个文件（OFN_ALLOWMULTISELECT）
void pick_upload_files(HWND owner, const std::wstring& dir) {
    static wchar_t buf[32768];
    buf[0] = 0;
    OPENFILENAMEW ofn{};
    ofn.lStructSize = sizeof(ofn);
    ofn.hwndOwner = owner;
    ofn.lpstrFilter = L"全部文件\0*.*\0";
    ofn.lpstrFile = buf;
    ofn.nMaxFile = sizeof(buf) / sizeof(buf[0]);
    ofn.lpstrTitle = dir.empty() ? L"选择要上传到当前目录的文件"
                                : (L"选择要上传到 /" + dir + L" 的文件").c_str();
    ofn.Flags = OFN_ALLOWMULTISELECT | OFN_EXPLORER | OFN_PATHMUSTEXIST | OFN_FILEMUSTEXIST |
                OFN_HIDEREADONLY | OFN_NOCHANGEDIR;
    if (!GetOpenFileNameW(&ofn)) return;
    std::vector<std::wstring> paths;
    // 多选返回：目录\0名1\0名2\0…（单选则只有一个完整路径）
    std::wstring first = buf;
    size_t pos = first.size();
    if (buf[pos + 1] == 0) {
        paths.push_back(first);
    } else {
        while (true) {
            const wchar_t* one = buf + pos + 1;
            size_t len = wcslen(one);
            if (len == 0) break;
            paths.push_back(first + L"\\" + one);
            pos += 1 + len;
        }
    }
    enqueue_uploads(owner, paths, dir);
}

// 拖放落点：HDROP → 路径表 → 排队上传（目录跳过，不静默吞掉）
void handle_drop(HDROP hd, HWND hwnd) {
    if (!hd) return;
    int n = (int)DragQueryFileW(hd, 0xFFFFFFFF, nullptr, 0);
    std::vector<std::wstring> paths;
    for (int i = 0; i < n; ++i) {
        wchar_t p[MAX_PATH * 4] = {0};
        if (DragQueryFileW(hd, (UINT)i, p, sizeof(p) / sizeof(p[0]))) paths.push_back(p);
    }
    DragFinish(hd);
    if (n <= 0) return;
    if (g_tab && TabCtrl_GetCurSel(g_tab) != 1) {
        g.note = L"拖放：请先切到「文件」页再拖入文件";
        update_status();
        return;
    }
    ui_bridge_log("drop files n=%d", n);
    enqueue_uploads(hwnd, paths);
}

// ======================= 文件页：新建文件夹 / 删除（S18） =======================
// 后端契约（未改 src/）：POST /tftp/mkdir {"path": <rel>}、POST /tftp/delete {"path": <rel>}
// 删除不可撤销，所以走「5 秒内二按确认」；mkdir 用文件页顶部 inline 输入（Enter 确定 / Esc 取消），
// 都不引模态对话框（本机锁屏环境下模态框无法自动化点确认，也就无法被断言覆盖）。

struct FileOpJob {
    HWND hwnd = nullptr;
    int idx = 0;
    int op = 0;              // 0 = mkdir，1 = delete，2 = rename
    int recursive = 0;       // delete 目录时是否递归
    std::string rel;         // 旧相对路径（mkdir 时是目标目录）
    std::string new_name;    // rename 时的新名字
    int code = 0;
    int ok = 0;
    char err[96] = {0};
};

DWORD WINAPI file_op_thread(LPVOID param) {
    FileOpJob* j = static_cast<FileOpJob*>(param);
    if (j && j->idx >= 0 && j->idx < kHostCount && !j->rel.empty()) {
        std::string body;
        const wchar_t* path = L"/tftp/mkdir";
        if (j->op == 1) {
            path = L"/tftp/delete";
            body = "{\"path\":\"" + json_escape(j->rel) + "\",\"recursive\":";
            body += j->recursive ? "true}" : "false}";
        } else if (j->op == 2) {
            path = L"/tftp/rename";
            body = "{\"path\":\"" + json_escape(j->rel) + "\",\"new_name\":\"" +
                   json_escape(j->new_name) + "\"}";
        } else {
            body = "{\"path\":\"" + json_escape(j->rel) + "\"}";
        }
        std::string resp;
        int code = http_post_json(kHosts[j->idx], path, body, &resp);
        j->code = code;
        if (code == 200) {
            j->ok = 1;
        } else {
            // 后端错误体形如 {"error":"dir not empty or remove failed"}，原样带上
            cJSON* r = cJSON_Parse(resp.c_str());
            cJSON* e = r ? cJSON_GetObjectItemCaseSensitive(r, "error") : nullptr;
            std::snprintf(j->err, sizeof(j->err), "HTTP %d %s", code,
                          cJSON_IsString(e) ? e->valuestring : "");
            if (r) cJSON_Delete(r);
            for (char* p = j->err; *p; ++p)
                if (*p == '"') *p = '\'';
        }
    }
    if (j && j->hwnd) PostMessageW(j->hwnd, kMsgFileOpDone, 0, (LPARAM)j);
    else delete j;
    return 0;
}

void start_file_op(HWND hwnd, const std::string& rel, int op,
                   const std::string& new_name = std::string(), int recursive = 0) {
    if (g.host_probe != 2) {
        g.last_op_err = (op == 1 ? L"删除：主机来源不可达" :
                         op == 2 ? L"重命名：主机来源不可达" : L"新建文件夹：主机来源不可达");
        g.note = g.last_op_err;
        update_status();
        return;
    }
    FileOpJob* j = new FileOpJob();
    j->hwnd = hwnd;
    j->idx = g.host_sel;
    j->op = op;
    j->recursive = recursive;
    j->rel = rel;
    j->new_name = new_name;
    if (op == 1) {
        g.note = (recursive ? L"递归删除中：" : L"删除中：") + to_wide(rel);
    } else if (op == 2) {
        g.note = L"重命名中：" + to_wide(rel) + L" → " + to_wide(new_name);
    } else {
        g.note = L"新建文件夹：" + to_wide(rel);
    }
    update_status();
    HANDLE th = CreateThread(nullptr, 0, file_op_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        delete j;
        g.last_op_err = L"工作线程创建失败";
        g.note = g.last_op_err;
        update_status();
    }
}

// inline 名字输入：出现在文件页顶部，列表整体下移（不碰底部按钮条口径）
void file_mkdir_begin(HWND hwnd) {
    if (!g_fname) return;
    if (!g_tab || TabCtrl_GetCurSel(g_tab) != 1) {
        g.note = L"新建文件夹：请先切到「文件」页";
        update_status();
        return;
    }
    g.fname_mode = 0;
    g.fname_old_rel.clear();
    SetWindowTextW(g_fname, L"");
    SendMessageW(g_fname, EM_SETCUEBANNER, TRUE, (LPARAM)L"新文件夹名（Enter 确定 / Esc 取消）");
    g.mkdir_open = true;
    g.note = L"新建文件夹：输入名字后 Enter 确定，Esc 取消";
    layout(hwnd);
    ShowWindow(g_fname, SW_SHOWNA);
    SetFocus(g_fname);
    update_status();
}

// S70：重命名复用文件页顶部的 inline 输入框；F2 或右键“重命名…”进入。
void file_rename_begin(HWND hwnd) {
    if (!g_fname) return;
    if (!g_tab || TabCtrl_GetCurSel(g_tab) != 1) {
        g.note = L"重命名：请先切到「文件」页";
        update_status();
        return;
    }
    std::wstring name, type;
    if (!file_selected_row(&name, &type)) {
        g.note = L"重命名：请先选中一个文件或目录";
        update_status();
        return;
    }
    g.fname_mode = 1;
    g.fname_old_rel = join_rel(g.tftp_path, name);
    SetWindowTextW(g_fname, name.c_str());
    SendMessageW(g_fname, EM_SETCUEBANNER, TRUE, (LPARAM)L"新名字（Enter 确定 / Esc 取消）");
    // N-20：全选后插入符落在末尾，长名字会被滚成只看得见尾巴（"iad_probe.txt"）。
    //       先把插入符送回开头复位横向滚动，再全选——名字不超框时整段可见。
    SendMessageW(g_fname, EM_SETSEL, 0, (LPARAM)-1);
    SendMessageW(g_fname, EM_SETSEL, 0, 0);
    SendMessageW(g_fname, EM_SETSEL, 0, (LPARAM)(int)name.size());
    g.mkdir_open = true;
    g.note = L"重命名：" + name + L" → 输入新名字，Enter 确定 / Esc 取消";
    layout(hwnd);
    ShowWindow(g_fname, SW_SHOWNA);
    SetFocus(g_fname);
    update_status();
}

void file_mkdir_cancel(HWND hwnd) {
    if (!g.mkdir_open) return;
    g.mkdir_open = false;
    g.fname_mode = 0;
    g.fname_old_rel.clear();
    ShowWindow(g_fname, SW_HIDE);
    SetWindowTextW(g_fname, L"");
    g.note = L"已取消名字输入";
    layout(hwnd);
    if (g_list[1]) SetFocus(g_list[1]);
    update_status();
}

void file_mkdir_commit(HWND hwnd) {
    if (!g.mkdir_open || !g_fname) return;
    wchar_t buf[256] = {0};
    GetWindowTextW(g_fname, buf, 255);
    std::wstring name = buf;
    // 只留首尾空白之外的原文；禁止路径分隔与 ..
    while (!name.empty() && (name.front() == L' ' || name.front() == L'\t')) name.erase(0, 1);
    while (!name.empty() && (name.back() == L' ' || name.back() == L'\t')) name.pop_back();
    if (name.empty() || name.find(L'/') != std::wstring::npos ||
        name.find(L'\\') != std::wstring::npos || name.find(L"..") != std::wstring::npos ||
        name == L".") {
        std::wstring verb = g.fname_mode == 1 ? L"重命名" : L"新建文件夹";
        g.last_op_err = verb + L"：名字非法（不能空、不能含 / \\ 或 ..）";
        g.note = g.last_op_err;
        update_status();
        return;
    }
    std::string rel;
    if (g.fname_mode == 1) {
        rel = g.fname_old_rel;
        if (rel.empty()) {
            g.last_op_err = L"重命名：旧路径为空，请重新选中条目";
            g.note = g.last_op_err;
            update_status();
            return;
        }
        size_t slash = rel.find_last_of("/\\");
        std::string old_name = slash == std::string::npos ? rel : rel.substr(slash + 1);
        if (old_name == to_utf8(name)) {
            g.mkdir_open = false;
            g.fname_mode = 0;
            g.fname_old_rel.clear();
            ShowWindow(g_fname, SW_HIDE);
            SetWindowTextW(g_fname, L"");
            layout(hwnd);
            if (g_list[1]) SetFocus(g_list[1]);
            g.note = L"重命名：名字未改变";
            update_status();
            return;
        }
    } else {
        rel = join_rel(g.tftp_path, name);
    }
    int mode = g.fname_mode;
    g.mkdir_open = false;
    g.fname_mode = 0;
    g.fname_old_rel.clear();
    ShowWindow(g_fname, SW_HIDE);
    SetWindowTextW(g_fname, L"");
    layout(hwnd);
    if (g_list[1]) SetFocus(g_list[1]);
    if (mode == 1) start_file_op(hwnd, rel, 2, to_utf8(name));
    else start_file_op(hwnd, rel, 0);
}

// 删除：不可撤销 → 同一目标 5 秒内二按才真删
void file_delete_selected(HWND hwnd) {
    std::wstring name, type;
    if (!file_selected_row(&name, &type)) {
        g.note = L"删除：文件页未选中条目";
        update_status();
        return;
    }
    std::string rel = join_rel(g.tftp_path, name);
    unsigned long long now = GetTickCount64();
    if (g.del_pending == to_wide(rel) && now - g.del_tick <= 5000) {
        g.del_pending.clear();
        g.del_tick = 0;
        start_file_op(hwnd, rel, 1, std::string(), type == L"目录" ? 1 : 0);
        return;
    }
    g.del_pending = to_wide(rel);
    g.del_tick = now;
    if (type == L"目录") {
        g.note = L"再按一次 Delete 递归删除目录 /" + to_wide(rel) +
                 L"（含全部子项，不可撤销，5 秒内）";
    } else {
        g.note = L"再按一次 Delete 确认删除 /" + to_wide(rel) + L"（5 秒内，不可撤销）";
    }
    update_status();
    ui_bridge_log("delete arm %s", rel.c_str());
}


void term_sync_selection(bool from_timer) {
    // S89：分屏的选中行会被“焦点屏同步”程序化改到另一个通道；500ms 兜底定时器
    // 如果把这当成用户点击，会把主屏 term_bind 到分屏通道，造成主/分屏重复绑定，
    // 随后输入和回显全乱。分屏只认真实 LVN 点击（from_timer=false），定时器不自动绑。
    if (g_panes > 1 && from_timer) return;
    std::wstring name, type;
    int online = 0;
    if (!read_selected_channel(&name, &type, &online)) return;
    // S90b：定时器每 500ms 都会走到这里，若无条件打日志会把桥接 128 条环形缓冲刷满，
    // 真出问题时反而查不到记录 —— 只在“选中通道变了 / 真实点击”时记一条。
    if (!from_timer || name != g.sel_name) {
        ui_bridge_log("term_sel name=%s prev=%s from_timer=%d sync=%d click=%d focus=%p",
                      to_utf8(name).c_str(), to_utf8(g.sel_name).c_str(), from_timer ? 1 : 0,
                      g_pane_sel_sync ? 1 : 0, g_chan_click ? 1 : 0, (void*)GetFocus());
    }
    if (name == g.sel_name) {
        // S90：用户在同一行再点一次时，也要把焦点交给拥有这个通道的屏。
        // 自动回填不走这里（g_pane_sel_sync 在通知入口已拦截），定时器不触发。
        if (g_panes > 1 && !from_timer && pane_user_clicking()) {
            pane_bind_focus_chan(name, type, online);
        }
        return;   // 选中行没变（含「断开」后不自动回绑）
    }
    if (g_panes > 1) {
        // 分屏：左栏单击 = 绑定到当前聚焦的那个屏；被别的屏占用则异步把焦点
        // 交给拥有它的屏。这里不要立刻 pane_sync_list_selection 把选中行弹回去：
        // LVN_ITEMCHANGED 可能发生在鼠标按下中途，此时 g_chan_click 还没置位；
        // 立即回弹会让随后的 NM_CLICK 读不到选中行，表现为“点左栏没反应”。
        pane_bind_focus_chan(name, type, online);
        return;
    }
    g.sel_name = name;
    if (name != g.cur_chan || type != g.cur_type) term_bind(name, type, online);
    // 单窗格：点左栏后焦点常留在列表，Post 交回终端才能继续输入。
    // （wp=1 时若已在 SbTermView 上会直接 return，不重入 SetFocus）
    if (!from_timer && g_main && g.tab == 0)
        PostMessageW(g_main, kMsgEnsureTermFocus, 1, 0);
}


