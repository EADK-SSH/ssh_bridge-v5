// S74 模块：main_relay.inc（从 main_dialogs_b.inc 原样切出）
// S74 模块：main_dialogs_b.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ======================= S66：单路绑定编辑器（对齐网页 /relay 第 2 段） =======================
// 读写 POST /boards {op:"set_relay_actions"}，数据源 GET /actions?board|link=...
// 字段与网页一致：id / 标签 / 继电器 / 通道 / mode / hold seconds / polarity_inverted / 使能
const wchar_t* kBe2DlgClass = L"SbRelayBindWnd";
const UINT kMsgBe2Done = WM_APP + 0x0C01;   // LPARAM = Be2Job*

struct BindRec {
    std::string id;
    std::wstring label, relay, mode;
    int ch = 1, en = 0, pol = 0;
    double hold = 1.0;
};

struct Be2Job {
    HWND hwnd = nullptr;
    int host = 0;
    int kind = 0;                 // 0 读 / 1 存 / 2 测试
    std::string board, type;
    std::string id;
    std::string body;
    std::string resp;
    int code = 0, ok = 0;
    std::vector<std::pair<std::wstring, std::wstring>> boards;   // 名称 + 类型
    std::vector<BindRec> items;
    std::vector<std::wstring> relays;
    std::vector<int> relay_chan;
    std::wstring note;
};

HWND g_be2_dlg = nullptr, g_be2_board = nullptr, g_be2_list = nullptr, g_be2_id = nullptr,
     g_be2_label = nullptr, g_be2_relay = nullptr, g_be2_ch = nullptr, g_be2_mode = nullptr,
     g_be2_hold = nullptr, g_be2_pol = nullptr, g_be2_en = nullptr, g_be2_test = nullptr,
     g_be2_save = nullptr, g_be2_close = nullptr, g_be2_refresh = nullptr, g_be2_note = nullptr;
HWND g_be2_q_on = nullptr, g_be2_q_off = nullptr, g_be2_q_reboot = nullptr;
HWND g_be2_l1 = nullptr, g_be2_l2 = nullptr, g_be2_l3 = nullptr;
unsigned long long g_be2_hwnd = 0;
std::vector<BindRec> g_be2_items;
std::vector<std::pair<std::wstring, int>> g_be2_relay_ch;   // 继电器 → 通道数
std::wstring g_be2_board_name, g_be2_type = L"serial", g_be2_status;
int g_be2_sel = -1;
int g_be2_saves = 0, g_be2_tests = 0, g_be2_loads = 0, g_be2_err = 0;
bool g_be2_busy = false;

std::wstring be2_text(HWND e) {
    if (!e) return std::wstring();
    wchar_t b[512]{};
    GetWindowTextW(e, b, 511);
    return std::wstring(b);
}

std::wstring be2_combo_sel(HWND c) {
    if (!c) return std::wstring();
    int i = (int)SendMessageW(c, CB_GETCURSEL, 0, 0);
    if (i < 0) return std::wstring();
    wchar_t b[128]{};
    if (!SendMessageW(c, CB_GETLBTEXT, i, (LPARAM)b)) return std::wstring();
    return std::wstring(b);
}

void be2_combo_set(HWND c, const std::wstring& v) {
    if (!c) return;
    int i = (int)SendMessageW(c, CB_FINDSTRINGEXACT, (WPARAM)-1, (LPARAM)v.c_str());
    if (i >= 0) SendMessageW(c, CB_SETCURSEL, i, 0);
}

int be2_int(HWND e, int def) {
    std::wstring s = svc_trim(be2_text(e));
    if (s.empty()) return def;
    return (int)wcstol(s.c_str(), nullptr, 10);
}

double be2_double(HWND e, double def) {
    std::wstring s = svc_trim(be2_text(e));
    if (s.empty()) return def;
    return wcstod(s.c_str(), nullptr);
}

std::wstring be2_row_text(const BindRec& r) {
    wchar_t chb[32]{};
    wsprintfW(chb, L"%d", r.ch);
    std::wstring t = to_wide(r.id) + L" · " + (r.label.empty() ? std::wstring(L"(无标签)") : r.label);
    t += L"  [" + (r.relay.empty() ? std::wstring(L"—") : r.relay) + L"/" + chb + L" " +
         (r.mode.empty() ? std::wstring(L"pulse") : r.mode) + L"]";
    t += r.en ? L"  启用" : L"  停用";
    return t;
}


void be2_render();
void be2_fill_form();
void be2_save(HWND hwnd);
void be2_post_items(HWND hwnd);   // 按 g_be2_items 原样提交（可空数组；删除用）
void be2_test(HWND hwnd);

int be2_relay_channels(const std::wstring& name) {
    for (size_t i = 0; i < g_be2_relay_ch.size(); ++i)
        if (g_be2_relay_ch[i].first == name) return g_be2_relay_ch[i].second;
    return 8;
}

void be2_ch_fill(const std::wstring& relay, int prefer) {
    if (!g_be2_ch) return;
    int n = be2_relay_channels(relay);
    if (n < 1) n = 1;
    if (n > 64) n = 64;
    if (prefer < 1) prefer = 1;
    if (prefer > n) prefer = n;
    SendMessageW(g_be2_ch, CB_RESETCONTENT, 0, 0);
    for (int i = 1; i <= n; ++i) {
        wchar_t b[16]{};
        wsprintfW(b, L"%d", i);
        SendMessageW(g_be2_ch, CB_ADDSTRING, 0, (LPARAM)b);
    }
    SendMessageW(g_be2_ch, CB_SETCURSEL, prefer - 1, 0);
}

void be2_del_row(int idx) {
    if (idx < 0 || idx >= (int)g_be2_items.size()) return;
    g_be2_items.erase(g_be2_items.begin() + idx);
    if (g_be2_sel >= (int)g_be2_items.size()) g_be2_sel = (int)g_be2_items.size() - 1;
    be2_fill_form();
    g_be2_status = L"已删除该绑定，正在保存…";
    be2_render();
    // 必须走 post_items：be2_save 会要求表单 id，删到最后一项时 id 已空，保存被跳过 → 刷新又回来
    if (g_be2_dlg) be2_post_items(g_be2_dlg);
}

void be2_toggle_row(int idx) {
    if (idx < 0 || idx >= (int)g_be2_items.size()) return;
    g_be2_items[idx].en = g_be2_items[idx].en ? 0 : 1;
    g_be2_sel = idx;
    be2_fill_form();
    g_be2_status = L"已切换使能，正在保存…";
    be2_render();
    if (g_be2_dlg) be2_post_items(g_be2_dlg);
}

LRESULT CALLBACK be2_list_sub(HWND h, UINT msg, WPARAM wp, LPARAM lp, UINT_PTR, DWORD_PTR) {
    if (msg == WM_CONTEXTMENU) {
        int idx = (int)SendMessageW(h, LB_GETCURSEL, 0, 0);
        if (idx < 0) return 0;
        g_be2_sel = idx;
        be2_fill_form();
        HMENU m = CreatePopupMenu();
        AppendMenuW(m, MF_STRING, IDC_BE2_CTX_EDIT, L"编辑（填入表单）");
        AppendMenuW(m, MF_STRING, IDC_BE2_CTX_TEST, L"测试执行");
        AppendMenuW(m, MF_STRING, IDC_BE2_CTX_TOGGLE, L"使能 ↔ 停用");
        AppendMenuW(m, MF_SEPARATOR, 0, nullptr);
        AppendMenuW(m, MF_STRING, IDC_BE2_CTX_DEL, L"删除该绑定");
        POINT pt{};
        GetCursorPos(&pt);
        int cmd = (int)TrackPopupMenu(m, TPM_RETURNCMD | TPM_LEFTALIGN | TPM_TOPALIGN, pt.x, pt.y, 0,
                                      g_be2_dlg, nullptr);
        DestroyMenu(m);
        if (cmd == IDC_BE2_CTX_TEST) be2_test(g_be2_dlg);
        else if (cmd == IDC_BE2_CTX_TOGGLE) be2_toggle_row(idx);
        else if (cmd == IDC_BE2_CTX_DEL) be2_del_row(idx);
        return 0;
    }
    return DefSubclassProc(h, msg, wp, lp);
}

void be2_render() {
    if (!g_be2_list) return;
    int keep = g_be2_sel;
    SendMessageW(g_be2_list, LB_RESETCONTENT, 0, 0);
    for (size_t i = 0; i < g_be2_items.size(); ++i)
        SendMessageW(g_be2_list, LB_ADDSTRING, 0, (LPARAM)be2_row_text(g_be2_items[i]).c_str());
    if (!g_be2_items.empty()) {
        if (keep < 0 || keep >= (int)g_be2_items.size()) keep = 0;
        SendMessageW(g_be2_list, LB_SETCURSEL, keep, 0);
        g_be2_sel = keep;
    } else {
        g_be2_sel = -1;
    }
    if (g_be2_note) SetWindowTextW(g_be2_note, g_be2_status.c_str());
    rebuild_state_json();
}

void be2_fill_form() {
    if (!g_be2_id) return;
    if (g_be2_sel < 0 || g_be2_sel >= (int)g_be2_items.size()) {
        SetWindowTextW(g_be2_id, L"");
        SetWindowTextW(g_be2_label, L"");
        be2_combo_set(g_be2_relay, L"");
        be2_combo_set(g_be2_ch, L"1");
        be2_combo_set(g_be2_mode, L"pulse");
        SetWindowTextW(g_be2_hold, L"1");
        SendMessageW(g_be2_pol, BM_SETCHECK, BST_UNCHECKED, 0);
        SendMessageW(g_be2_en, BM_SETCHECK, BST_UNCHECKED, 0);
        return;
    }
    const BindRec& r = g_be2_items[g_be2_sel];
    SetWindowTextW(g_be2_id, to_wide(r.id).c_str());
    SetWindowTextW(g_be2_label, r.label.c_str());
    be2_combo_set(g_be2_relay, r.relay);
    be2_combo_set(g_be2_ch, std::to_wstring(r.ch));
    be2_combo_set(g_be2_mode, r.mode.empty() ? std::wstring(L"pulse") : r.mode);
    wchar_t hb[32]{};
    if ((int)(r.hold * 100 + 0.5) % 100 == 0) swprintf(hb, 32, L"%d", (int)(r.hold + 0.5));
    else swprintf(hb, 32, L"%.2f", r.hold);
    SetWindowTextW(g_be2_hold, hb);
    SendMessageW(g_be2_pol, BM_SETCHECK, r.pol ? BST_CHECKED : BST_UNCHECKED, 0);
    SendMessageW(g_be2_en, BM_SETCHECK, r.en ? BST_CHECKED : BST_UNCHECKED, 0);
}

void be2_apply_form() {
    if (g_be2_sel < 0 || g_be2_sel >= (int)g_be2_items.size()) return;
    BindRec& r = g_be2_items[g_be2_sel];
    r.id = to_utf8(svc_trim(be2_text(g_be2_id)));
    r.label = svc_trim(be2_text(g_be2_label));
    r.relay = be2_combo_sel(g_be2_relay);
    r.ch = be2_int(g_be2_ch, 1);
    if (r.ch < 1) r.ch = 1;
    r.mode = be2_combo_sel(g_be2_mode);
    if (r.mode.empty()) r.mode = L"pulse";
    r.hold = be2_double(g_be2_hold, 1.0);
    if (r.hold <= 0) r.hold = 1.0;
    r.pol = (SendMessageW(g_be2_pol, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
    r.en = (SendMessageW(g_be2_en, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
}

void be2_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int pad = D(12), W = rc.right, H = rc.bottom;
    MoveWindow(g_be2_board, pad, pad, D(200), D(24), TRUE);
    MoveWindow(g_be2_refresh, pad + D(208), pad, D(72), D(24), TRUE);
    int by = H - pad - D(28);
    MoveWindow(g_be2_list, pad, pad + D(32), D(340), by - pad - D(32) - D(8), TRUE);
    int rx = pad + D(340) + D(16), rw = W - rx - pad;
    int y = pad + D(32);
    MoveWindow(g_be2_l1, rx, y, rw, D(16), TRUE);
    y += D(18);
    MoveWindow(g_be2_id, rx, y, D(120), D(24), TRUE);
    MoveWindow(g_be2_label, rx + D(128), y, rw - D(128), D(24), TRUE);
    y += D(32);
    MoveWindow(g_be2_l2, rx, y, rw, D(16), TRUE);
    y += D(18);
    MoveWindow(g_be2_relay, rx, y, D(110), D(24), TRUE);
    MoveWindow(g_be2_ch, rx + D(118), y, D(56), D(24), TRUE);
    MoveWindow(g_be2_mode, rx + D(182), y, D(110), D(24), TRUE);
    y += D(32);
    MoveWindow(g_be2_l3, rx, y, rw, D(16), TRUE);
    y += D(18);
    MoveWindow(g_be2_hold, rx, y, D(60), D(24), TRUE);
    MoveWindow(g_be2_pol, rx + D(70), y + D(2), D(130), D(20), TRUE);
    MoveWindow(g_be2_en, rx + D(206), y + D(2), D(130), D(20), TRUE);
    y += D(34);
    MoveWindow(g_be2_q_on, rx, y, D(72), D(24), TRUE);
    MoveWindow(g_be2_q_off, rx + D(78), y, D(72), D(24), TRUE);
    MoveWindow(g_be2_q_reboot, rx + D(156), y, D(72), D(24), TRUE);
    y += D(34);
    MoveWindow(g_be2_test, rx, y, D(96), D(26), TRUE);
    MoveWindow(g_be2_save, rx + D(104), y, D(96), D(26), TRUE);
    MoveWindow(g_be2_note, rx, y + D(32), rw, D(40), TRUE);
    MoveWindow(g_be2_close, W - pad - D(90), by, D(90), D(28), TRUE);
}

void be2_load(HWND hwnd, const std::string& board, const std::string& type);

void be2_load(HWND hwnd, const std::string& board, const std::string& type) {
    if (g_be2_busy) return;
    g_be2_busy = true;
    // S90：点「刷新」先给可见反馈，不等后台读完后才改状态行。
    g_be2_status = L"正在刷新板卡按钮…";
    be2_render();
    Be2Job* j = new Be2Job();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->kind = 0;
    j->board = board;
    j->type = type;
    auto th = CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            Be2Job* jb = (Be2Job*)p;
            const HostTarget& t = kHosts[jb->host];
            std::string r;
            if (http_get_path(t, L"/boards", &r, nullptr) && !r.empty()) {
                cJSON* a = cJSON_Parse(r.c_str());
                auto push_names = [&](cJSON* arr, const wchar_t* fallback_ty) {
                    if (!cJSON_IsArray(arr)) return;
                    cJSON* it = nullptr;
                    cJSON_ArrayForEach(it, arr) {
                        cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
                        if (!cJSON_IsString(nm) || !nm->valuestring || !nm->valuestring[0]) continue;
                        cJSON* ty = cJSON_GetObjectItemCaseSensitive(it, "type");
                        std::wstring tw = (cJSON_IsString(ty) && ty->valuestring && ty->valuestring[0])
                                              ? to_wide(ty->valuestring)
                                              : std::wstring(fallback_ty);
                        // 下拉统一用 serial|ssh，避免 type=SSH 对不上 /actions?link=
                        if (_wcsicmp(tw.c_str(), L"ssh") == 0) tw = L"ssh";
                        else tw = L"serial";
                        jb->boards.push_back({to_wide(nm->valuestring), tw});
                    }
                };
                push_names(a ? cJSON_GetObjectItemCaseSensitive(a, "boards") : nullptr, L"serial");
                // S92：SSH link 也要进下拉；原先只列 boards，开窗时 cur=ssh-link 会读到
                // link 的绑定，但下拉落到第一块串口板（如 310P），看起来像 310P 配了上电。
                push_names(a ? cJSON_GetObjectItemCaseSensitive(a, "links") : nullptr, L"ssh");
                if (a) cJSON_Delete(a);
            }
            std::string rel;
            if (http_get_path(t, L"/relays", &rel, nullptr) && !rel.empty()) {
                cJSON* rr = cJSON_Parse(rel.c_str());
                cJSON* rs = rr ? cJSON_GetObjectItemCaseSensitive(rr, "relays") : nullptr;
                if (cJSON_IsObject(rs)) {
                    for (cJSON* c = rs->child; c; c = c->next) {
                        if (!c->string) continue;
                        cJSON* cn = cJSON_GetObjectItemCaseSensitive(c, "relay_channels");
                        jb->relays.push_back(to_wide(c->string));
                        jb->relay_chan.push_back(cJSON_IsNumber(cn) ? cn->valueint : 8);
                    }
                }
                if (rr) cJSON_Delete(rr);
            }
            std::string path;
            if (!jb->board.empty()) {
                path = (jb->type == "ssh") ? "/actions?link=" : "/actions?board=";
                path += url_encode(jb->board);
            }
            std::string body;
            if (!path.empty() && http_get_path(t, to_wide(path).c_str(), &body, nullptr) && !body.empty()) {
                cJSON* a = cJSON_Parse(body.c_str());
                cJSON* ra = a ? cJSON_GetObjectItemCaseSensitive(a, "relay_actions") : nullptr;
                if (cJSON_IsArray(ra)) {
                    cJSON* it = nullptr;
                    cJSON_ArrayForEach(it, ra) {
                        BindRec rec;
                        cJSON* v = cJSON_GetObjectItemCaseSensitive(it, "id");
                        if (cJSON_IsString(v)) rec.id = v->valuestring;
                        v = cJSON_GetObjectItemCaseSensitive(it, "label");
                        if (cJSON_IsString(v)) rec.label = to_wide(v->valuestring);
                        v = cJSON_GetObjectItemCaseSensitive(it, "relay");
                        if (cJSON_IsString(v)) rec.relay = to_wide(v->valuestring);
                        v = cJSON_GetObjectItemCaseSensitive(it, "channel");
                        if (cJSON_IsNumber(v)) rec.ch = v->valueint;
                        v = cJSON_GetObjectItemCaseSensitive(it, "mode");
                        if (cJSON_IsString(v)) rec.mode = to_wide(v->valuestring);
                        v = cJSON_GetObjectItemCaseSensitive(it, "hold_seconds");
                        if (cJSON_IsNumber(v)) rec.hold = v->valuedouble;
                        v = cJSON_GetObjectItemCaseSensitive(it, "polarity_inverted");
                        if (cJSON_IsBool(v)) rec.pol = cJSON_IsTrue(v) ? 1 : 0;
                        v = cJSON_GetObjectItemCaseSensitive(it, "enable");
                        if (cJSON_IsBool(v)) rec.en = cJSON_IsTrue(v) ? 1 : 0;
                        if (!rec.id.empty()) jb->items.push_back(rec);
                    }
                }
                if (a) cJSON_Delete(a);
            }
            jb->ok = 1;
            ++g_be2_loads;
            SYSTEMTIME st;
            GetLocalTime(&st);
            wchar_t ts[16];
            swprintf(ts, 16, L"%02d:%02d:%02d", st.wHour, st.wMinute, st.wSecond);
            std::wstring head = std::wstring(L"已刷新 ") + ts + L" · ";
            jb->note = jb->items.empty()
                           ? head + L"未找到已绑定的继电器按钮"
                           : head + std::to_wstring(jb->items.size()) + L" 个绑定";
            PostMessageW(jb->hwnd, kMsgBe2Done, 0, (LPARAM)jb);
            return 0;
        },
        j, 0, nullptr);
    if (th) CloseHandle(th);
    else { g_be2_busy = false; delete j; }
}

void be2_post_items(HWND hwnd) {
    if (g_be2_busy || !g_be2_dlg) return;
    std::string board = to_utf8(g_be2_board_name), type = to_utf8(g_be2_type);
    if (board.empty()) {
        g_be2_status = L"先选板卡";
        be2_render();
        return;
    }
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "op", "set_relay_actions");
    cJSON_AddStringToObject(body, "name", board.c_str());
    cJSON_AddStringToObject(body, "type", type.c_str());
    cJSON* arr = cJSON_AddArrayToObject(body, "relay_actions");
    for (size_t i = 0; i < g_be2_items.size(); ++i) {
        const BindRec& r = g_be2_items[i];
        if (r.id.empty()) continue;
        cJSON* o = cJSON_CreateObject();
        cJSON_AddStringToObject(o, "id", r.id.c_str());
        cJSON_AddStringToObject(o, "label", to_utf8(r.label).c_str());
        cJSON_AddStringToObject(o, "relay", to_utf8(r.relay).c_str());
        cJSON_AddNumberToObject(o, "channel", r.ch);
        cJSON_AddStringToObject(o, "mode", to_utf8(r.mode.empty() ? std::wstring(L"pulse") : r.mode).c_str());
        cJSON_AddNumberToObject(o, "hold_seconds", r.hold);
        cJSON_AddBoolToObject(o, "polarity_inverted", r.pol);
        cJSON_AddBoolToObject(o, "enable", r.en);
        cJSON_AddItemToArray(arr, o);
    }
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    if (js) free(js);
    cJSON_Delete(body);

    g_be2_busy = true;
    g_be2_status = L"正在保存…";
    be2_render();
    Be2Job* j = new Be2Job();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->kind = 1;
    j->board = board;
    j->type = type;
    j->body = payload;
    auto th = CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            Be2Job* jb = (Be2Job*)p;
            const HostTarget& t = kHosts[jb->host];
            std::string resp;
            jb->code = http_post_json(t, L"/boards", jb->body, &resp);
            jb->ok = (jb->code >= 200 && jb->code < 300);
            jb->note = jb->ok ? (L"绑定已保存（HTTP " + std::to_wstring(jb->code) + L"）")
                              : (L"保存失败（HTTP " + std::to_wstring(jb->code) + L"）");
            PostMessageW(jb->hwnd, kMsgBe2Done, 0, (LPARAM)jb);
            return 0;
        },
        j, 0, nullptr);
    if (th) CloseHandle(th);
    else { g_be2_busy = false; delete j; }
}

void be2_save(HWND hwnd) {
    if (g_be2_busy || !g_be2_dlg) return;
    // 表单 → 一条记录：id 命中就更新，否则新增（与网页 saveBind 一致）
    std::string form_id = to_utf8(svc_trim(be2_text(g_be2_id)));
    if (form_id.empty()) {
        g_be2_status = L"先填 id（例如 power_on）";
        be2_render();
        return;
    }
    BindRec rec;
    rec.id = form_id;
    rec.label = svc_trim(be2_text(g_be2_label));
    rec.relay = be2_combo_sel(g_be2_relay);
    rec.ch = be2_int(g_be2_ch, 1);
    if (rec.ch < 1) rec.ch = 1;
    rec.mode = be2_combo_sel(g_be2_mode);
    if (rec.mode.empty()) rec.mode = L"pulse";
    rec.hold = be2_double(g_be2_hold, 1.0);
    if (rec.hold <= 0) rec.hold = 1.0;
    rec.pol = (SendMessageW(g_be2_pol, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
    rec.en = (SendMessageW(g_be2_en, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
    int found = -1;
    for (size_t i = 0; i < g_be2_items.size(); ++i)
        if (g_be2_items[i].id == form_id) found = (int)i;
    if (found >= 0) {
        g_be2_items[found] = rec;
        g_be2_sel = found;
    } else {
        g_be2_items.push_back(rec);
        g_be2_sel = (int)g_be2_items.size() - 1;
    }
    be2_post_items(hwnd);
}

void be2_test(HWND hwnd) {
    if (g_be2_busy || !g_be2_dlg) return;
    be2_apply_form();
    if (g_be2_items.empty() || g_be2_sel < 0) return;
    const std::string id = g_be2_items[g_be2_sel].id;
    if (id.empty()) {
        g_be2_status = L"先填 id";
        be2_render();
        return;
    }
    cJSON* body = cJSON_CreateObject();
    if (g_be2_type == L"ssh") cJSON_AddStringToObject(body, "link", to_utf8(g_be2_board_name).c_str());
    else cJSON_AddStringToObject(body, "board", to_utf8(g_be2_board_name).c_str());
    cJSON_AddStringToObject(body, "id", id.c_str());
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);

    g_be2_busy = true;
    g_be2_status = L"正在测试 " + to_wide(id) + L" …";
    be2_render();
    Be2Job* j = new Be2Job();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->kind = 2;
    j->id = id;
    j->body = payload;
    auto th = CreateThread(
        nullptr, 0,
        [](LPVOID p) -> DWORD {
            Be2Job* jb = (Be2Job*)p;
            const HostTarget& t = kHosts[jb->host];
            std::string resp;
            jb->code = http_post_json(t, L"/action", jb->body, &resp);
            jb->ok = (jb->code >= 200 && jb->code < 300);
            jb->note = jb->ok ? (L"已执行 " + to_wide(jb->id) + L"（HTTP " + std::to_wstring(jb->code) + L"）")
                              : (L"执行失败 " + to_wide(jb->id) + L"（HTTP " + std::to_wstring(jb->code) + L"）");
            PostMessageW(jb->hwnd, kMsgBe2Done, 0, (LPARAM)jb);
            return 0;
        },
        j, 0, nullptr);
    if (th) CloseHandle(th);
    else { g_be2_busy = false; delete j; }
}

void be2_apply(HWND hwnd, Be2Job* j) {
    g_be2_busy = false;
    if (!j) return;
    if (j->kind == 0) {
        // 以本次实际请求的板卡为准（勿用下拉第一项顶替，否则会把 link 绑定错挂到 310P）
        if (!j->board.empty()) {
            g_be2_board_name = to_wide(j->board);
            g_be2_type = (j->type == "ssh") ? L"ssh" : L"serial";
        }
        bool matched = false;
        if (g_be2_board) {
            SendMessageW(g_be2_board, CB_RESETCONTENT, 0, 0);
            for (size_t i = 0; i < j->boards.size(); ++i) {
                std::wstring txt = j->boards[i].first + L" (" + j->boards[i].second + L")";
                SendMessageW(g_be2_board, CB_ADDSTRING, 0, (LPARAM)txt.c_str());
            }
            std::wstring want;
            if (!g_be2_board_name.empty())
                want = g_be2_board_name + L" (" + g_be2_type + L")";
            int idx = want.empty()
                          ? -1
                          : (int)SendMessageW(g_be2_board, CB_FINDSTRINGEXACT, (WPARAM)-1,
                                              (LPARAM)want.c_str());
            matched = (idx >= 0);
            if (idx < 0 && !j->boards.empty()) idx = 0;
            if (idx >= 0) SendMessageW(g_be2_board, CB_SETCURSEL, idx, 0);
        }
        if (matched) {
            g_be2_items = j->items;
            g_be2_sel = g_be2_items.empty() ? -1 : 0;
            if (!j->note.empty()) g_be2_status = j->note;
        } else {
            // 列表对不上本次请求通道：宁可清空，也不把别人的绑定挂到当前下拉项上
            g_be2_items.clear();
            g_be2_sel = -1;
            g_be2_status = L"当前通道不在下拉里，已清空显示（请再选一次板卡）";
        }
        // 继电器下拉：列 /relays 里已有设备
        if (g_be2_relay) {
            std::wstring keep = be2_combo_sel(g_be2_relay);
            SendMessageW(g_be2_relay, CB_RESETCONTENT, 0, 0);
            g_be2_relay_ch.clear();
            for (size_t k = 0; k < j->relays.size(); ++k) {
                SendMessageW(g_be2_relay, CB_ADDSTRING, 0, (LPARAM)j->relays[k].c_str());
                g_be2_relay_ch.push_back({j->relays[k], k < j->relay_chan.size() ? j->relay_chan[k] : 8});
            }
            if (keep.empty() && !j->relays.empty()) keep = j->relays[0];
            be2_combo_set(g_be2_relay, keep);
            be2_ch_fill(keep.empty() ? be2_combo_sel(g_be2_relay) : keep,
                        g_be2_items.empty() ? 1 : g_be2_items[0].ch);
        }
    } else {
        if (!j->note.empty()) g_be2_status = j->note;
        if (j->kind == 1 && j->ok) ++g_be2_saves;
        if (j->kind == 2) ++g_be2_tests;
        if (!j->ok) ++g_be2_err;
    }
    be2_render();
    be2_fill_form();
    rebuild_state_json();
    if (j->kind == 1 && j->ok) {
        std::string b = j->board, t = j->type;
        // 保存后若会话头正显示该通道，强制重拉动作按钮
        if (g_main && to_wide(b) == g_act_chan) {
            actbar_clear(g_main);
            actbar_load(g_main, to_wide(b), (t == "ssh") ? L"SSH" : L"串口");
        }
        delete j;
        be2_load(hwnd, b, t);
        return;
    }
    delete j;
}

void be2_quick(int which) {
    // which: 0 上电 1 下电 2 重启
    const wchar_t* ids[3] = {L"power_on", L"power_off", L"reboot"};
    const wchar_t* labs[3] = {L"上电", L"下电", L"重启"};
    const wchar_t* modes[3] = {L"hold_on", L"hold_off", L"pulse"};
    if (!g_be2_id) return;
    SetWindowTextW(g_be2_id, ids[which]);
    SetWindowTextW(g_be2_label, labs[which]);
    be2_combo_set(g_be2_mode, modes[which]);
    SetWindowTextW(g_be2_hold, which == 2 ? L"3" : L"1");
    SendMessageW(g_be2_en, BM_SETCHECK, BST_CHECKED, 0);   // 预设默认主页显示
    g_be2_status = std::wstring(L"已填入「") + labs[which] + L"」预设，选好继电器和通道后点保存绑定";
    be2_render();
}

LRESULT CALLBACK be2_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // 对话框统一跟随主题
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            g_be2_board = CreateWindowW(L"COMBOBOX", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST | WS_VSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_BE2_BOARD, GetModuleHandleW(nullptr), nullptr);
            g_be2_refresh = CreateWindowW(L"BUTTON", L"刷新", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_BE2_REFRESH, GetModuleHandleW(nullptr), nullptr);
            g_be2_list = CreateWindowExW(WS_EX_CLIENTEDGE, L"LISTBOX", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL | LBS_NOTIFY | LBS_NOINTEGRALHEIGHT, 0, 0, 0, 0, h, (HMENU)IDC_BE2_LIST, GetModuleHandleW(nullptr), nullptr);
            g_be2_id = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_BE2_ID, GetModuleHandleW(nullptr), nullptr);
            g_be2_label = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_BE2_LABEL, GetModuleHandleW(nullptr), nullptr);
            g_be2_relay = CreateWindowW(L"COMBOBOX", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST | WS_VSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_BE2_RELAY, GetModuleHandleW(nullptr), nullptr);
            g_be2_ch = CreateWindowW(L"COMBOBOX", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST, 0, 0, 0, 0, h, (HMENU)IDC_BE2_CH, GetModuleHandleW(nullptr), nullptr);
            for (int i = 1; i <= 8; ++i) {
                wchar_t b[16]{};
                wsprintfW(b, L"%d", i);
                SendMessageW(g_be2_ch, CB_ADDSTRING, 0, (LPARAM)b);
            }
            SendMessageW(g_be2_ch, CB_SETCURSEL, 0, 0);
            g_be2_mode = CreateWindowW(L"COMBOBOX", L"", WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST, 0, 0, 0, 0, h, (HMENU)IDC_BE2_MODE, GetModuleHandleW(nullptr), nullptr);
            for (const wchar_t* m : {L"hold_on", L"hold_off", L"pulse"})
                SendMessageW(g_be2_mode, CB_ADDSTRING, 0, (LPARAM)m);
            SendMessageW(g_be2_mode, CB_SETCURSEL, 2, 0);
            g_be2_hold = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"1", WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_AUTOHSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_BE2_HOLD, GetModuleHandleW(nullptr), nullptr);
            g_be2_pol = CreateWindowW(L"BUTTON", L"低电平有效", WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_AUTOCHECKBOX, 0, 0, 0, 0, h, (HMENU)IDC_BE2_POL, GetModuleHandleW(nullptr), nullptr);
            g_be2_en = CreateWindowW(L"BUTTON", L"使能（主页显示）", WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_AUTOCHECKBOX, 0, 0, 0, 0, h, (HMENU)IDC_BE2_EN, GetModuleHandleW(nullptr), nullptr);
            g_be2_q_on = CreateWindowW(L"BUTTON", L"上电", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_BE2_Q_ON, GetModuleHandleW(nullptr), nullptr);
            g_be2_q_off = CreateWindowW(L"BUTTON", L"下电", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_BE2_Q_OFF, GetModuleHandleW(nullptr), nullptr);
            g_be2_q_reboot = CreateWindowW(L"BUTTON", L"重启", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_BE2_Q_REBOOT, GetModuleHandleW(nullptr), nullptr);
            g_be2_test = CreateWindowW(L"BUTTON", L"测试执行", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_BE2_TEST, GetModuleHandleW(nullptr), nullptr);
            g_be2_save = CreateWindowW(L"BUTTON", L"保存绑定", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_BE2_SAVE, GetModuleHandleW(nullptr), nullptr);
            g_be2_close = CreateWindowW(L"BUTTON", L"关闭", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h, (HMENU)IDC_BE2_CLOSE, GetModuleHandleW(nullptr), nullptr);
            g_be2_note = CreateWindowW(L"STATIC", L"", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h, (HMENU)IDC_BE2_NOTE, GetModuleHandleW(nullptr), nullptr);
            g_be2_l1 = CreateWindowW(L"STATIC", L"ID / 标签", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h, (HMENU)IDC_BE2_L1, GetModuleHandleW(nullptr), nullptr);
            g_be2_l2 = CreateWindowW(L"STATIC", L"继电器 / 通道 / 模式", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h, (HMENU)IDC_BE2_L2, GetModuleHandleW(nullptr), nullptr);
            g_be2_l3 = CreateWindowW(L"STATIC", L"保持秒数 / 极性 / 使能", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h, (HMENU)IDC_BE2_L3, GetModuleHandleW(nullptr), nullptr);
            for (HWND c : {g_be2_board, g_be2_refresh, g_be2_list, g_be2_id, g_be2_label, g_be2_relay,
                           g_be2_ch, g_be2_mode, g_be2_hold, g_be2_pol, g_be2_en, g_be2_q_on,
                           g_be2_q_off, g_be2_q_reboot, g_be2_test, g_be2_save, g_be2_close,
                           g_be2_note, g_be2_l1, g_be2_l2, g_be2_l3})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)f, TRUE);
            if (g_be2_list) SetWindowSubclass(g_be2_list, be2_list_sub, 0x5B66, 0);
            g_be2_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.bind");
            ui_bridge_set_id(g_be2_board, "bind.board");
            ui_bridge_set_id(g_be2_list, "bind.list");
            ui_bridge_set_id(g_be2_id, "bind.id");
            ui_bridge_set_id(g_be2_label, "bind.label");
            ui_bridge_set_id(g_be2_relay, "bind.relay");
            ui_bridge_set_id(g_be2_ch, "bind.ch");
            ui_bridge_set_id(g_be2_mode, "bind.mode");
            ui_bridge_set_id(g_be2_hold, "bind.hold");
            ui_bridge_set_id(g_be2_pol, "bind.pol");
            ui_bridge_set_id(g_be2_en, "bind.en");
            ui_bridge_set_id(g_be2_q_on, "bind.q.on");
            ui_bridge_set_id(g_be2_q_off, "bind.q.off");
            ui_bridge_set_id(g_be2_q_reboot, "bind.q.reboot");
            ui_bridge_set_id(g_be2_test, "bind.test");
            ui_bridge_set_id(g_be2_save, "bind.save");
            ui_bridge_set_id(g_be2_refresh, "bind.refresh");
            ui_bridge_set_id(g_be2_close, "bind.close");
            ui_bridge_set_id(g_be2_note, "bind.note");
            ui_bridge_set_id(g_be2_l1, "bind.lbl.id");
            ui_bridge_set_id(g_be2_l2, "bind.lbl.relay");
            ui_bridge_set_id(g_be2_l3, "bind.lbl.hold");
            be2_layout(h);
            return 0;
        }
        case WM_SIZE:
            be2_layout(h);
            return 0;
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_BE2_LIST && HIWORD(wp) == LBN_SELCHANGE) {
                g_be2_sel = (int)SendMessageW(g_be2_list, LB_GETCURSEL, 0, 0);
                be2_fill_form();
                return 0;
            }
            if (id == IDC_BE2_BOARD && HIWORD(wp) == CBN_SELCHANGE) {
                std::wstring txt = be2_combo_sel(g_be2_board);
                size_t p = txt.rfind(L" (");
                if (p != std::wstring::npos) {
                    g_be2_type = txt.substr(p + 2, txt.size() - p - 3);
                    g_be2_board_name = txt.substr(0, p);
                } else {
                    g_be2_board_name = txt;
                }
                be2_load(h, to_utf8(g_be2_board_name), to_utf8(g_be2_type));
                return 0;
            }
            if (id == IDC_BE2_RELAY && HIWORD(wp) == CBN_SELCHANGE) {
                be2_ch_fill(be2_combo_sel(g_be2_relay), 1);
                return 0;
            }
            if (id == IDC_BE2_REFRESH) {
                be2_load(h, to_utf8(g_be2_board_name), to_utf8(g_be2_type));
                return 0;
            }
            if (id == IDC_BE2_Q_ON) { be2_quick(0); return 0; }
            if (id == IDC_BE2_Q_OFF) { be2_quick(1); return 0; }
            if (id == IDC_BE2_Q_REBOOT) { be2_quick(2); return 0; }
            if (id == IDC_BE2_TEST) { be2_test(h); return 0; }
            if (id == IDC_BE2_SAVE) { be2_save(h); return 0; }
            if (id == IDC_BE2_CLOSE || id == IDCANCEL) { DestroyWindow(h); return 0; }
            return 0;
        }
        case WM_KEYDOWN:
            if (wp == VK_ESCAPE) { DestroyWindow(h); return 0; }
            return 0;
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            g_be2_dlg = nullptr;
            g_be2_hwnd = 0;
            g_be2_board = g_be2_list = g_be2_id = g_be2_label = nullptr;
            g_be2_relay = g_be2_ch = g_be2_mode = g_be2_hold = g_be2_pol = g_be2_en = nullptr;
            g_be2_q_on = g_be2_q_off = g_be2_q_reboot = nullptr;
            g_be2_test = g_be2_save = g_be2_close = g_be2_refresh = g_be2_note = nullptr;
            g_be2_l1 = g_be2_l2 = g_be2_l3 = nullptr;
            return 0;
        case kMsgBe2Done:
            be2_apply(h, (Be2Job*)lp);
            return 0;
        case WM_CTLCOLORSTATIC:
            SetBkMode((HDC)wp, TRANSPARENT);
            SetTextColor((HDC)wp, RGB(56, 56, 56));
            return (LRESULT)GetSysColorBrush(COLOR_BTNFACE);
        default:
            break;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void bind_dialog_open(HWND owner, bool embed) {
    if (g_be2_dlg) {
        if (embed) {
            ctl_embed(g_be2_dlg, owner);
            if (g_be2_close) ShowWindow(g_be2_close, SW_HIDE);
            be2_render();
            return;
        }
        ShowWindow(g_be2_dlg, SW_SHOW);
        SetForegroundWindow(g_be2_dlg);
        return;
    }
    HINSTANCE inst = GetModuleHandleW(nullptr);
    {
        static bool reg = false;
        if (!reg) {
            WNDCLASSEXW sc{};
            sc.cbSize = sizeof(sc);
            sc.style = CS_DBLCLKS;
            sc.lpfnWndProc = be2_proc;
            sc.hInstance = inst;
            sc.hbrBackground = GetSysColorBrush(COLOR_BTNFACE);
            sc.lpszClassName = kBe2DlgClass;
            RegisterClassExW(&sc);
            reg = true;
        }
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(760, dpi, 96), hh = MulDiv(460, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hh, &x, &y, 8);
    g_be2_board_name = term_focus_chan();
    g_be2_type = chan_is_ssh(term_focus_type()) ? L"ssh" : L"serial";
    g_be2_items.clear();
    g_be2_sel = -1;
    g_be2_status = L"读取中…";
    g_be2_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kBe2DlgClass,
                                L"单路绑定（继电器按钮 · POST /boards op=set_relay_actions）",
                                WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hh, owner, nullptr,
                                inst, nullptr);
    if (!g_be2_dlg) return;
    sb3::theme::attach(g_be2_dlg);
    if (!embed) {
        ShowWindow(g_be2_dlg, SW_SHOW);
        UpdateWindow(g_be2_dlg);
    }
    be2_layout(g_be2_dlg);
    be2_render();
    be2_fill_form();
    be2_load(g_be2_dlg, to_utf8(g_be2_board_name), to_utf8(g_be2_type));
    if (g_be2_close) ShowWindow(g_be2_close, embed ? SW_HIDE : SW_SHOW);
    if (!embed) SetForegroundWindow(g_be2_dlg);
}

