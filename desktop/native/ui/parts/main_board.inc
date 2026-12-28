// S74 模块：main_board.inc（从 main_dialogs_b.inc 原样切出）
// ======================= S34：板卡按钮编辑器（POST /boards op=set_buttons） =======================
// 后端规矩（src/http_manager.c::handle_boards_post）：
//   · 板卡仍有 legacy 键（actions / relay_actions）时，buttons 由 legacy 重建，只有 backend=script
//     的条目会从本编辑器提交的数组里被追加进来 —— 因此这里只编辑「脚本按钮」，legacy 派生项只读。
const wchar_t* kBeDlgClass = L"SbBtnEditWnd";
const UINT kMsgBeDone = WM_APP + 0x0701;       // LPARAM = BeJob*（加载完成）
const UINT kMsgBeSaved = WM_APP + 0x0702;      // LPARAM = BeJob*（保存完成）

struct BtnRec {
    std::string id;
    std::wstring label;
    int en = 0;
    int script = 0;          // 1 = 可编辑按钮（脚本 / 命令）；0 = legacy 派生（只读）
    int cmdmode = 0;         // 1 = commands 模式（每行一条命令）
    std::string run = "channel";  // commands：channel / host
    int delay = 200;         // commands：每行之间延时 ms
    std::string script_txt;  // 脚本内容或命令列表（LF 分隔）
};
// S60：会话头顶部板卡动作按钮的数据（来自 GET /actions 的 buttons）
std::vector<BtnRec> g_act_items;

void be_render();
std::vector<BtnRec> g_be_items;
std::wstring g_be_board, g_be_type = L"serial";
int g_be_sel = -1;
int g_be_saves = 0, g_be_err = 0, g_be_n = 0, g_be_dirty = 0, g_be_loads = 0;
std::wstring g_be_note;
std::wstring g_be_names[128];
int g_be_names_n = 0;
int g_be_boards_n = 0;   // boards 对象的条数（前面这一段才是板卡，后面是 link）
std::wstring g_be_pref;   // 默认选中的板卡（优先已启用）
unsigned long long g_be_hwnd = 0;
HWND g_be_dlg = nullptr, g_be_board_cb = nullptr, g_be_list = nullptr, g_be_id = nullptr,
     g_be_label = nullptr, g_be_en = nullptr, g_be_script = nullptr, g_be_note_w = nullptr,
     g_be_cmdmode = nullptr, g_be_run = nullptr, g_be_delay = nullptr,
     g_be_lbl_id = nullptr, g_be_lbl_label = nullptr, g_be_lbl_script = nullptr,
     g_be_refresh = nullptr, g_be_new = nullptr, g_be_del = nullptr, g_be_save = nullptr,
     g_be_test = nullptr, g_be_preset = nullptr,
     g_be_close = nullptr;

struct BeJob {
    HWND hwnd = nullptr;
    int host = 0;
    int mode = 0;              // 0 加载 / 1 保存
    std::wstring board, type;
    std::string body;
    int ok = 0, code = 0;
    char err[160] = {0};
    std::vector<BtnRec> items;
    std::vector<std::wstring> names;
    std::wstring note;
};

bool btn_is_script_obj(cJSON* it) {
    cJSON* be = cJSON_GetObjectItemCaseSensitive(it, "backend");
    if (cJSON_IsString(be) && be->valuestring && strcmp(be->valuestring, "script") == 0) return true;
    if (cJSON_GetObjectItemCaseSensitive(it, "script") &&
        !cJSON_GetObjectItemCaseSensitive(it, "relay") &&
        !cJSON_GetObjectItemCaseSensitive(it, "commands"))
        return true;
    return false;
}

// 解析 GET /boards 的名字（boards 对象 + links 数组）
void be_parse_names(const std::string& json, std::vector<std::wstring>* out) {
    out->clear();
    cJSON* root = cJSON_Parse(json.c_str());
    if (!root) return;
    cJSON* boards = cJSON_GetObjectItemCaseSensitive(root, "boards");
    if (cJSON_IsObject(boards)) {          // 对象形态：{名字: {...}}
        cJSON* it = nullptr;
        cJSON_ArrayForEach(it, boards) {
            if (it->string && it->string[0]) out->push_back(to_wide(it->string));
        }
    } else if (cJSON_IsArray(boards)) {    // 数组形态：[{name,type,...}]（当前后端就是这种）
        cJSON* it = nullptr;
        cJSON_ArrayForEach(it, boards) {
            cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
            if (cJSON_IsString(nm) && nm->valuestring && nm->valuestring[0]) {
                out->push_back(to_wide(nm->valuestring));
                cJSON* en = cJSON_GetObjectItemCaseSensitive(it, "enable");
                if (g_be_pref.empty() && cJSON_IsTrue(en)) g_be_pref = to_wide(nm->valuestring);
            }
        }
    }
    g_be_boards_n = (int)out->size();
    cJSON* links = cJSON_GetObjectItemCaseSensitive(root, "links");
    if (cJSON_IsArray(links)) {
        cJSON* it = nullptr;
        cJSON_ArrayForEach(it, links) {
            cJSON* nm = cJSON_GetObjectItemCaseSensitive(it, "name");
            if (cJSON_IsString(nm) && nm->valuestring && nm->valuestring[0])
                out->push_back(to_wide(nm->valuestring));
        }
    }
    cJSON_Delete(root);
}

// LF → CRLF：多行 EDIT 只认 CRLF
std::wstring be_lf2crlf(const std::wstring& s) {
    std::wstring out;
    out.reserve(s.size() + 16);
    for (size_t i = 0; i < s.size(); ++i) {
        wchar_t c = s[i];
        if (c == L'\r') {
            out += L"\r\n";
            if (i + 1 < s.size() && s[i + 1] == L'\n') ++i;
        } else if (c == L'\n') {
            out += L"\r\n";
        } else {
            out.push_back(c);
        }
    }
    return out;
}

int be_cur_script() {
    if (g_be_sel < 0 || g_be_sel >= (int)g_be_items.size()) return -1;
    return g_be_items[(size_t)g_be_sel].script ? 1 : 0;
}

int be_cur_en() {
    if (g_be_sel < 0 || g_be_sel >= (int)g_be_items.size()) return -1;
    return g_be_items[(size_t)g_be_sel].en ? 1 : 0;
}

// 解析 GET /actions?board=X（完整 buttons）
void be_parse_buttons(const std::string& json, std::vector<BtnRec>* out) {
    out->clear();
    cJSON* root = cJSON_Parse(json.c_str());
    if (!root) return;
    cJSON* bs = cJSON_GetObjectItemCaseSensitive(root, "buttons");
    if (cJSON_IsArray(bs)) {
        cJSON* it = nullptr;
        cJSON_ArrayForEach(it, bs) {
            cJSON* idj = cJSON_GetObjectItemCaseSensitive(it, "id");
            if (!cJSON_IsString(idj) || !idj->valuestring) continue;
            BtnRec r;
            r.id = idj->valuestring;
            cJSON* lb = cJSON_GetObjectItemCaseSensitive(it, "label");
            r.label = cJSON_IsString(lb) ? to_wide(lb->valuestring) : to_wide(r.id);
            r.en = cJSON_IsTrue(cJSON_GetObjectItemCaseSensitive(it, "enable"));
            r.script = btn_is_script_obj(it) ? 1 : 0;
            cJSON* be = cJSON_GetObjectItemCaseSensitive(it, "backend");
            bool is_cmd = cJSON_IsString(be) && be->valuestring && strcmp(be->valuestring, "commands") == 0;
            cJSON* cm = cJSON_GetObjectItemCaseSensitive(it, "commands");
            if (!is_cmd && cJSON_IsArray(cm)) is_cmd = true;
            if (is_cmd) {
                r.script = 1;
                r.cmdmode = 1;
                cJSON* run = cJSON_GetObjectItemCaseSensitive(it, "run");
                if (cJSON_IsString(run) && run->valuestring && run->valuestring[0])
                    r.run = run->valuestring;
                cJSON* del = cJSON_GetObjectItemCaseSensitive(it, "delay_ms");
                if (cJSON_IsNumber(del) && del->valueint > 0) r.delay = del->valueint;
                std::string joined;
                cJSON* c = nullptr;
                cJSON_ArrayForEach(c, cm) {
                    if (cJSON_IsString(c) && c->valuestring) {
                        if (!joined.empty()) joined += "\n";
                        joined += c->valuestring;
                    }
                }
                r.script_txt = joined;
            } else {
                cJSON* sc = cJSON_GetObjectItemCaseSensitive(it, "script");
                if (cJSON_IsString(sc) && sc->valuestring) r.script_txt = sc->valuestring;
            }
            out->push_back(r);
        }
    }
    cJSON_Delete(root);
}

DWORD WINAPI be_thread(LPVOID param) {
    BeJob* j = static_cast<BeJob*>(param);
    if (!j) return 0;
    if (j->mode == 0) {
        std::string boards_json;
        int ms = 0;
        if (http_get_path(kHosts[j->host], L"/boards", &boards_json, &ms))
            be_parse_names(boards_json, &j->names);
        std::wstring q = std::wstring(L"/actions?board=") + j->board + L"&view=full";
        std::string act_json;
        if (http_get_path(kHosts[j->host], q.c_str(), &act_json, &ms)) {
            be_parse_buttons(act_json, &j->items);
            j->ok = 1;
        } else {
            std::snprintf(j->err, sizeof(j->err), "GET /actions 无响应");
        }
        PostMessageW(j->hwnd, kMsgBeDone, 0, (LPARAM)j);
        return 0;
    }
    std::string resp;
    j->code = http_post_json(kHosts[j->host], L"/boards", j->body, &resp);
    j->ok = (j->code == 200);
    if (!j->ok) std::snprintf(j->err, sizeof(j->err), "HTTP %d %.120s", j->code, resp.c_str());
    PostMessageW(j->hwnd, kMsgBeSaved, 0, (LPARAM)j);
    return 0;
}

// ================= S60：会话头板卡动作按钮（GET /actions → 顶部按钮） =================
// 用户原话：「按钮面板创建的按钮确在主界面不见了」。主界面原来写死 4 个按钮、点了
// 也只记日志；这里把后端 /actions 的 buttons 直接渲染到会话头右侧，点击即 POST
// /action 真下发到板卡（脚本按钮跑脚本，legacy 派生跑对应动作）。
const UINT kMsgActBar = WM_APP + 0x0718;    // LPARAM = ActJob*
const UINT kMsgActDone = WM_APP + 0x0719;   // LPARAM = ActRun*

struct ActJob {
    HWND hwnd = nullptr;
    int host = 0;
    uint64_t seq = 0;          // 发起时的动作栏代际；回包时代际已变则丢弃
    std::wstring chan;
    std::wstring type;
    int ssh = 0;
    int ok = 0;
    std::vector<BtnRec> items;
    char err[128] = {0};
};

struct ActRun {
    HWND hwnd = nullptr;
    int host = 0;
    std::wstring chan;
    std::wstring id;
    int ssh = 0;
    int code = 0;
    int ok = 0;
    std::wstring msg;
};

DWORD WINAPI actbar_thread(LPVOID param) {
    ActJob* j = static_cast<ActJob*>(param);
    if (!j) return 0;
    std::wstring q = std::wstring(j->ssh ? L"/actions?link=" : L"/actions?board=") + j->chan +
                     L"&view=full";
    std::string js;
    int ms = 0;
    if (http_get_path(kHosts[j->host], q.c_str(), &js, &ms)) {
        be_parse_buttons(js, &j->items);
        j->ok = 1;
    } else {
        std::snprintf(j->err, sizeof(j->err), "GET /actions 无响应");
    }
    PostMessageW(j->hwnd, kMsgActBar, 0, (LPARAM)j);
    return 0;
}

DWORD WINAPI actrun_thread(LPVOID param) {
    ActRun* r = static_cast<ActRun*>(param);
    if (!r) return 0;
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, r->ssh ? "link" : "board", to_utf8(r->chan).c_str());
    cJSON_AddStringToObject(body, "id", to_utf8(r->id).c_str());
    char* js = cJSON_PrintUnformatted(body);
    std::string resp;
    r->code = http_post_json(kHosts[r->host], L"/action", js ? js : "{}", &resp);
    int ok = (r->code == 200) ? 1 : 0;
    cJSON* rj = cJSON_Parse(resp.c_str());
    if (rj) {
        cJSON* okj = cJSON_GetObjectItemCaseSensitive(rj, "ok");
        if (cJSON_IsBool(okj)) ok = cJSON_IsTrue(okj) ? 1 : 0;
        cJSON* er = cJSON_GetObjectItemCaseSensitive(rj, "error");
        if (cJSON_IsString(er) && er->valuestring && er->valuestring[0])
            r->msg = from_utf8(er->valuestring);
        cJSON* lg = cJSON_GetObjectItemCaseSensitive(rj, "log");
        if (r->msg.empty() && cJSON_IsString(lg) && lg->valuestring) r->msg = from_utf8(lg->valuestring);
        cJSON_Delete(rj);
    }
    if (r->msg.empty()) r->msg = ok ? L"完成" : (L"HTTP " + std::to_wstring(r->code));
    r->ok = ok;
    free(js);
    cJSON_Delete(body);
    PostMessageW(r->hwnd, kMsgActDone, (WPARAM)ok, (LPARAM)r);
    return 0;
}

void actbar_clear(HWND hwnd) {
    g_act_seq++;   // 作废在途请求：清空后迟到的旧通道回包不能再把按钮贴回来
    g_act_items.clear();
    g_act_chan.clear();
    g_act_type.clear();
    g_act_take = 0;
    g_act_more_slot = -1;
    g_act_loading = 0;
    for (int i = 0; i < kActBarMax; ++i)
        if (g_act[i]) ShowWindow(g_act[i], SW_HIDE);
    // S90：必须 Post。在 SetFocus/LVN/Owner 切屏路径里 SyncMessage(WM_SIZE)
    // 会重入整窗布局，叠上百度 TSF 就容易卡住或 0xc000041d。
    if (hwnd) PostMessageW(hwnd, WM_SIZE, SIZE_RESTORED, 0);
}

void actbar_load(HWND hwnd, const std::wstring& name, const std::wstring& type) {
    if (!hwnd) return;
    actbar_more_close();   // 换通道 / 重载按钮时，已经打开的下拉先收掉
    if (name.empty()) {
        actbar_clear(hwnd);
        return;
    }
    // 先占位通道名，避免加载中反复 clear+load 打满消息队列。
    g_act_chan = name;
    g_act_type = type;
    ActJob* j = new ActJob();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->seq = ++g_act_seq;
    j->chan = name;
    j->type = type;
    j->ssh = chan_is_ssh(type) ? 1 : 0;
    g_act_loading++;
    HANDLE th = CreateThread(nullptr, 0, actbar_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        g_act_loading--;
        delete j;
    }
}

// S75：顶部动作按钮只有一份，显示谁由「当前聚焦窗格」决定。
// 单窗格/主窗格 → 主会话通道；分屏窗格 1..3 → 该窗格自己的通道。
// 同一个通道已经加载好就不重复请求；快速切焦点时新请求的代际会让旧回包失效。
void actbar_show_for_focus() {
    if (!g_main) return;
    std::wstring chan, type;
    int fi = pane_focus_index();
    if (g_panes > 1 && fi > 0 && fi < 4 && g_pane[fi]) {
        PaneView* v = pane_view(g_pane[fi]);
        chan = v->chan;
        type = v->type;
    } else {
        chan = g.cur_chan;
        type = g.cur_type;
    }
    if (chan.empty()) {
        actbar_clear(g_main);
        return;
    }
    // S90：已是该通道（显示中或加载中）直接返回，否则 clear 会 Post WM_SIZE 风暴卡死 UI。
    if (chan == g_act_chan) return;
    actbar_clear(g_main);
    actbar_load(g_main, chan, type);
}

void actbar_clear_defpush() {
    // IsDialogMessage 点过一次后会把该钮升成 BS_DEFPUSHBUTTON，之后即使焦点在主框
    // Enter 仍会点它。动作交回终端前先剥掉。
    for (int i = 0; i < 4; ++i)
        if (g_board[i]) SendMessageW(g_board[i], BM_SETSTYLE, BS_PUSHBUTTON, TRUE);
    for (int i = 0; i < kActBarMax; ++i)
        if (g_act[i]) SendMessageW(g_act[i], BM_SETSTYLE, BS_PUSHBUTTON, TRUE);
}

void term_return_focus() {
    // 会话头按钮点完后焦点还停在 BUTTON 上：下一次 Enter 会再次 BN_CLICKED（反复重启）。
    // Post 强制交回当前聚焦窗格；不能在 BN_CLICKED 栈里同步 SetFocus。
    actbar_clear_defpush();
    if (g_main && g.tab == 0) PostMessageW(g_main, kMsgEnsureTermFocus, 1, 0);
}

void actbar_run(HWND hwnd, const std::wstring& chan, const std::wstring& id, int ssh) {
    if (!hwnd || chan.empty() || id.empty()) return;
    ActRun* r = new ActRun();
    r->hwnd = hwnd;
    r->host = g.host_sel;
    r->chan = chan;
    r->id = id;
    r->ssh = ssh;
    g_act_runs++;
    g.note = L"板卡动作：" + id + L" 执行中…";
    update_status();
    HANDLE th = CreateThread(nullptr, 0, actrun_thread, r, 0, nullptr);
    if (th) CloseHandle(th);
    else delete r;
    term_return_focus();
}

void be_start_load(HWND hwnd, const std::wstring& board) {    if (board.empty()) {
        g_be_note = L"按钮编辑器：先在通道列表选一个通道（或在下拉里选板卡）";
        be_render();
        return;
    }
    BeJob* j = new BeJob();
    j->hwnd = hwnd;
    j->host = g.host_sel;
    j->mode = 0;
    j->board = board;
    g_be_board = board;
    HANDLE th = CreateThread(nullptr, 0, be_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else delete j;
}

// 把右侧字段写回选中项
void be_commit_sel() {
    if (g_be_sel < 0 || g_be_sel >= (int)g_be_items.size()) return;
    BtnRec& r = g_be_items[(size_t)g_be_sel];
    wchar_t b[512] = {0};
    if (g_be_label) {
        GetWindowTextW(g_be_label, b, 511);
        if (r.label != b) { r.label = b; g_be_dirty = 1; }
    }
    if (g_be_en) {
        int on = (SendMessageW(g_be_en, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
        if (r.en != on) { r.en = on; g_be_dirty = 1; }
    }
    if (g_be_cmdmode) {
        int cm = (SendMessageW(g_be_cmdmode, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
        if (r.cmdmode != cm) { r.cmdmode = cm; g_be_dirty = 1; }
    }
    if (g_be_run && r.cmdmode) {
        std::wstring rv;
        int sel = (int)SendMessageW(g_be_run, CB_GETCURSEL, 0, 0);
        rv = (sel == 1) ? L"host" : L"channel";
        std::string ru = to_utf8(rv);
        if (r.run != ru) { r.run = ru; g_be_dirty = 1; }
    }
    if (g_be_delay && r.cmdmode) {
        wchar_t db[32]{};
        GetWindowTextW(g_be_delay, db, 31);
        int dv = _wtoi(db);
        if (dv < 0) dv = 0;
        if (dv > 60000) dv = 60000;
        if (r.delay != dv) { r.delay = dv; g_be_dirty = 1; }
    }
    if (g_be_script && r.script) {
        int n = GetWindowTextLengthW(g_be_script);
        std::wstring s((size_t)(n > 0 ? n : 0), L'\0');
        if (n > 0) GetWindowTextW(g_be_script, &s[0], n + 1);
        std::string u = to_utf8(s);
        if (u != r.script_txt) { r.script_txt = u; g_be_dirty = 1; }
    }
}

void be_render();

void be_fill_list() {
    if (!g_be_list) return;
    SendMessageW(g_be_list, LB_RESETCONTENT, 0, 0);
    for (size_t i = 0; i < g_be_items.size(); ++i) {
        const BtnRec& r = g_be_items[i];
        std::wstring line = r.en ? L"[启用] " : L"[停用] ";
        line += r.label + L" · " + to_wide(r.id);
        if (!r.script) line += L" · 只读";
        else if (r.cmdmode) line += L" · 命令";
        SendMessageW(g_be_list, LB_ADDSTRING, 0, (LPARAM)line.c_str());
    }
    if (g_be_sel >= 0 && g_be_sel < (int)g_be_items.size())
        SendMessageW(g_be_list, LB_SETCURSEL, g_be_sel, 0);
}

void be_render() {
    if (!g_be_note_w) return;
    // S63b：状态提示现在与按钮同占底部一行，只能单行显示 → 把 CRLF 折成「 · 」，
    //       免得尾巴被裁（原「…继电器面板」被压住就是这个原因）
    std::wstring one = g_be_note;
    for (size_t p = 0; (p = one.find(L"\r\n", p)) != std::wstring::npos;) one.replace(p, 2, L" · ");
    SetWindowTextW(g_be_note_w, one.c_str());
    if (!g_be_list) return;
    be_fill_list();
    bool has = (g_be_sel >= 0 && g_be_sel < (int)g_be_items.size());
    bool script = has && g_be_items[(size_t)g_be_sel].script != 0;
    bool cmdmode = has && g_be_items[(size_t)g_be_sel].cmdmode != 0;
    if (has) {
        const BtnRec& r = g_be_items[(size_t)g_be_sel];
        SetWindowTextW(g_be_id, to_wide(r.id).c_str());
        SetWindowTextW(g_be_label, r.label.c_str());
        SendMessageW(g_be_en, BM_SETCHECK, r.en ? BST_CHECKED : BST_UNCHECKED, 0);
        SetWindowTextW(g_be_script, be_lf2crlf(from_utf8(r.script_txt)).c_str());
    } else {
        SetWindowTextW(g_be_id, L"");
        SetWindowTextW(g_be_label, L"");
        SetWindowTextW(g_be_script, L"");
        SendMessageW(g_be_en, BM_SETCHECK, BST_UNCHECKED, 0);
    }
    if (g_be_cmdmode)
        SendMessageW(g_be_cmdmode, BM_SETCHECK, cmdmode ? BST_CHECKED : BST_UNCHECKED, 0);
    if (g_be_run)
        SendMessageW(g_be_run, CB_SETCURSEL, (cmdmode && has && g_be_items[(size_t)g_be_sel].run == "host") ? 1 : 0, 0);
    if (g_be_delay && has && cmdmode)
        SetWindowTextW(g_be_delay, std::to_wstring(g_be_items[(size_t)g_be_sel].delay).c_str());
    if (g_be_lbl_script)
        SetWindowTextW(g_be_lbl_script,
                       cmdmode ? L"命令列表（每行一条；右侧=发到对象 / 延时 ms）"
                               : L"脚本内容");
    EnableWindow(g_be_cmdmode, script ? TRUE : FALSE);
    EnableWindow(g_be_cmdmode, script ? TRUE : FALSE);
    EnableWindow(g_be_label, script ? TRUE : FALSE);
    EnableWindow(g_be_en, script ? TRUE : FALSE);
    EnableWindow(g_be_script, script ? TRUE : FALSE);
    EnableWindow(g_be_del, script ? TRUE : FALSE);
    EnableWindow(g_be_test, script ? TRUE : FALSE);
    EnableWindow(g_be_preset, (script && !cmdmode) ? TRUE : FALSE);
    EnableWindow(g_be_run, (script && cmdmode) ? TRUE : FALSE);
    EnableWindow(g_be_delay, (script && cmdmode) ? TRUE : FALSE);
    if (g_be_board_cb) {
        for (int i = 0; i < g_be_names_n; ++i) {
            if (g_be_names[i] == g_be_board) {
                SendMessageW(g_be_board_cb, CB_SETCURSEL, i, 0);
                break;
            }
        }
    }
}


// S66：脚本编辑器对齐网页第 3 段 —— 测试执行 + 插入预设
struct BePreset { const wchar_t* name; const wchar_t* id; const wchar_t* text; };
static const BePreset kBePresets[4] = {
    {L"登录", L"login",
     L"--lua\nchannel.login()\nmsleep(500)\n"},
    {L"进 uboot", L"enter_uboot",
     L"--lua\nchannel.send_keys(\" <ctrl+c>\", 8, 0.05)\n"},
    {L"升级", L"upgrade",
     L"--lua\nlocal m=channel.mark()\nchannel.write(\"uname -a\\n\")\nprint(channel.wait_mark(m,\"Linux\",5) or \"timeout\")\n"},
    {L"进升级模式", L"enter_upgrade_mode",
     L"--lua\nrelay(\"PWR\",1,\"off\")\nmsleep(500)\nrelay(\"MASKROM\",1,\"on\")\nmsleep(500)\nrelay(\"PWR\",1,\"on\")\nmsleep(800)\nrelay(\"MASKROM\",1,\"off\")\n"},
};

std::wstring be_selected_id() {
    int i = (int)SendMessageW(g_be_list, LB_GETCURSEL, 0, 0);
    if (i >= 0 && i < (int)g_be_items.size() && !g_be_items[i].id.empty())
        return to_wide(g_be_items[i].id);
    wchar_t b[256]{};
    if (g_be_id) GetWindowTextW(g_be_id, b, 255);
    return svc_trim(std::wstring(b));
}

void be_test_run(HWND) {
    be_commit_sel();
    std::wstring id = be_selected_id();
    if (id.empty() || g_be_board.empty()) {
        g_be_note = L"先选一个脚本按钮（左边列表）";
        be_render();
        return;
    }
    cJSON* body = cJSON_CreateObject();
    if (g_be_type == L"ssh") cJSON_AddStringToObject(body, "link", to_utf8(g_be_board).c_str());
    else cJSON_AddStringToObject(body, "board", to_utf8(g_be_board).c_str());
    cJSON_AddStringToObject(body, "id", to_utf8(id).c_str());
    char* js = cJSON_PrintUnformatted(body);
    std::string payload = js ? js : "{}";
    cJSON_Delete(body);
    std::string resp;
    int code = http_post_json(kHosts[g.host_sel], L"/action", payload, &resp);
    g_be_note = (code >= 200 && code < 300)
                    ? (L"已测试执行 " + id + L"（HTTP " + std::to_wstring(code) + L"）")
                    : (L"测试执行失败 " + id + L"（HTTP " + std::to_wstring(code) + L"）");
    be_render();
}

void be_apply_preset(HWND, int idx) {
    if (idx < 0 || idx > 3) return;
    std::wstring t = kBePresets[idx].text, crlf;
    for (size_t i = 0; i < t.size(); ++i) {
        if (t[i] == L'\n') crlf += L"\r\n";
        else crlf += t[i];
    }
    if (g_be_script) SetWindowTextW(g_be_script, crlf.c_str());
    wchar_t b[256]{};
    if (g_be_id) {
        GetWindowTextW(g_be_id, b, 255);
        if (svc_trim(std::wstring(b)).empty()) SetWindowTextW(g_be_id, kBePresets[idx].id);
    }
    if (g_be_label) {
        GetWindowTextW(g_be_label, b, 255);
        if (svc_trim(std::wstring(b)).empty()) SetWindowTextW(g_be_label, kBePresets[idx].name);
    }
    g_be_note = std::wstring(L"已填入预设「") + kBePresets[idx].name + L"」，改好再点保存";
    be_render();
}

void be_preset_menu(HWND h) {
    HMENU m = CreatePopupMenu();
    for (int i = 0; i < 4; ++i)
        AppendMenuW(m, MF_STRING, CMD_BE_P_LOGIN + i, kBePresets[i].name);
    POINT pt{};
    GetCursorPos(&pt);
    int cmd = (int)TrackPopupMenu(m, TPM_RETURNCMD | TPM_LEFTALIGN | TPM_TOPALIGN, pt.x, pt.y, 0, h, nullptr);
    DestroyMenu(m);
    if (cmd >= CMD_BE_P_LOGIN && cmd <= CMD_BE_P_UPMODE) be_apply_preset(h, cmd - CMD_BE_P_LOGIN);
}

void be_layout(HWND h) {
    RECT rc{};
    GetClientRect(h, &rc);
    int dpi = g.dpi ? g.dpi : 96;
    auto D = [&](int v) { return MulDiv(v, dpi, 96); };
    int pad = D(12), bh = D(28), lw = D(300);
    int W = rc.right, H = rc.bottom;
    MoveWindow(g_be_board_cb, pad, pad, lw, D(220), TRUE);
    MoveWindow(g_be_list, pad, pad + D(30), lw, H - pad - D(30) - D(96), TRUE);
    int rx = pad + lw + D(12), rw = W - rx - pad;
    // S60b：每个输入框都带一行说明（原来只有裸输入框，用户分不清 id 与显示名）
    MoveWindow(g_be_lbl_id, rx, pad + D(2), rw, D(18), TRUE);
    MoveWindow(g_be_id, rx, pad + D(22), rw, D(24), TRUE);
    MoveWindow(g_be_lbl_label, rx, pad + D(54), rw, D(18), TRUE);
    MoveWindow(g_be_label, rx, pad + D(74), rw, D(24), TRUE);
    MoveWindow(g_be_en, rx, pad + D(106), D(80), D(22), TRUE);
    MoveWindow(g_be_cmdmode, rx + D(84), pad + D(106), D(84), D(22), TRUE);
    MoveWindow(g_be_run, rx + D(172), pad + D(104), D(88), D(28), TRUE);
    MoveWindow(g_be_delay, rx + D(264), pad + D(107), D(56), D(24), TRUE);
    // S66：对齐网页第 3 段 —— 测试执行 + 脚本预设
    MoveWindow(g_be_test, rx, pad + D(134), D(90), D(26), TRUE);
    MoveWindow(g_be_preset, rx + D(96), pad + D(134), D(104), D(26), TRUE);
    MoveWindow(g_be_lbl_script, rx, pad + D(164), rw, D(18), TRUE);
    int script_y = pad + D(186);
    // S60b：状态提示独占一行、铺满可写区（原来缩到 430 宽，被底部 5 个按钮压住，
    //       提示尾巴「…继电器面板」被裁掉一截）。现在放在按钮行上方，两行高度。
    int by = H - pad - bh;
    // S63b：底部两行 —— 上排「状态提示」满宽单行，下排 5 个按钮右对齐。
    //       配合 WM_GETMINMAXINFO 的 720×500 下限，两者永不重叠（原「…继电器面板」
    //       被按钮压住，是脚本区把提示挤到按钮行上造成的）。
    int note_y = by - D(6) - bh;
    if (note_y < script_y) note_y = script_y;   // 极端尺寸兜底，宁可压脚本也不压按钮
    MoveWindow(g_be_note_w, pad, note_y, W - pad * 2, bh, TRUE);
    int script_h = note_y - D(8) - script_y;
    if (script_h < D(60)) script_h = D(60);
    MoveWindow(g_be_script, rx, script_y, rw, script_h, TRUE);
    int bx = W - pad - D(96);
    MoveWindow(g_be_close, bx, by, D(96), bh, TRUE);
    bx -= D(96) + D(8); MoveWindow(g_be_save, bx, by, D(96), bh, TRUE);
    bx -= D(90) + D(8); MoveWindow(g_be_del, bx, by, D(90), bh, TRUE);
    bx -= D(90) + D(8); MoveWindow(g_be_new, bx, by, D(90), bh, TRUE);
    bx -= D(90) + D(8); MoveWindow(g_be_refresh, bx, by, D(90), bh, TRUE);
}

void be_build_and_save(HWND h) {
    be_commit_sel();
    cJSON* arr = cJSON_CreateArray();
    int n = 0;
    for (size_t i = 0; i < g_be_items.size(); ++i) {
        const BtnRec& r = g_be_items[i];
        if (!r.script) continue;   // 只提交可编辑按钮；legacy 派生项由后端自己重建
        cJSON* one = cJSON_CreateObject();
        cJSON_AddStringToObject(one, "id", r.id.c_str());
        cJSON_AddStringToObject(one, "label", to_utf8(r.label).c_str());
        cJSON_AddBoolToObject(one, "enable", r.en != 0);
        if (r.cmdmode) {
            cJSON_AddStringToObject(one, "backend", "commands");
            cJSON_AddStringToObject(one, "source", "commands");
            cJSON_AddStringToObject(one, "run", r.run.c_str());
            cJSON_AddNumberToObject(one, "delay_ms", r.delay);
            cJSON* cmds = cJSON_CreateArray();
            std::string line;
            for (size_t k = 0; k <= r.script_txt.size(); ++k) {
                char ch = (k < r.script_txt.size()) ? r.script_txt[k] : '\n';
                if (ch == '\r') continue;
                if (ch == '\n') {
                    if (!line.empty()) cJSON_AddItemToArray(cmds, cJSON_CreateString(line.c_str()));
                    line.clear();
                } else {
                    line.push_back(ch);
                }
            }
            cJSON_AddItemToObject(one, "commands", cmds);
        } else {
            cJSON_AddStringToObject(one, "backend", "script");
            cJSON_AddStringToObject(one, "source", "script");
            cJSON_AddStringToObject(one, "script", r.script_txt.c_str());
        }
        cJSON_AddItemToArray(arr, one);
        n++;
    }
    cJSON* body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "op", "set_buttons");
    cJSON_AddStringToObject(body, "type", (g_be_type == L"ssh") ? "ssh" : "serial");
    cJSON_AddStringToObject(body, "name", to_utf8(g_be_board).c_str());
    cJSON_AddItemToObject(body, "buttons", arr);
    char* ps = cJSON_PrintUnformatted(body);
    cJSON_Delete(body);
    if (!ps) { g_be_note = L"按钮编辑器：序列化失败"; be_render(); return; }
    if (g.host_probe != 2) { free(ps); g_be_note = L"按钮编辑器：主机来源不可达"; be_render(); return; }
    BeJob* j = new BeJob();
    j->hwnd = h;
    j->host = g.host_sel;
    j->mode = 1;
    j->board = g_be_board;
    j->type = g_be_type;
    j->body = ps;
    free(ps);
    g_be_note = L"正在保存 " + std::to_wstring(n) + L" 个脚本按钮 → " + g_be_board + L" …";
    be_render();
    HANDLE th = CreateThread(nullptr, 0, be_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else { delete j; g_be_note = L"按钮编辑器：线程创建失败"; be_render(); }
}

void be_new_item(HWND h) {
    (void)h;
    be_commit_sel();
    int n = 1;
    std::string id;
    bool clash = true;
    while (clash && n < 200) {
        clash = false;
        id = "script_" + std::to_string(n);
        for (size_t i = 0; i < g_be_items.size(); ++i)
            if (g_be_items[i].id == id) { clash = true; break; }
        if (clash) n++;
    }
    BtnRec r;
    r.id = id;
    r.label = L"新按钮 " + std::to_wstring(n);
    r.en = 1;
    r.script = 1;
    r.script_txt = "echo hello";
    g_be_items.push_back(r);
    g_be_sel = (int)g_be_items.size() - 1;
    g_be_dirty = 1;
    g_be_note = L"已新增脚本按钮 " + to_wide(id) + L"（记得点「保存」写回后端）";
    be_render();
}

void be_del_item(HWND h) {
    (void)h;
    if (g_be_sel < 0 || g_be_sel >= (int)g_be_items.size()) return;
    if (!g_be_items[(size_t)g_be_sel].script) {
        g_be_note = L"该按钮由 relay_actions / actions 派生，不能在这里删（后端会重建）";
        be_render();
        return;
    }
    std::wstring gone = g_be_items[(size_t)g_be_sel].label;
    g_be_items.erase(g_be_items.begin() + g_be_sel);
    if (g_be_sel >= (int)g_be_items.size()) g_be_sel = (int)g_be_items.size() - 1;
    g_be_dirty = 1;
    g_be_note = L"已删除「" + gone + L"」（记得点「保存」写回后端）";
    be_render();
}

void be_move(int dir) {
    if (g_be_sel < 0 || g_be_sel >= (int)g_be_items.size()) return;
    int to = g_be_sel + dir;
    if (to < 0 || to >= (int)g_be_items.size()) {
        g_be_note = L"已经在最" + std::wstring(dir < 0 ? L"前" : L"后") + L"一位";
        be_render();
        return;
    }
    be_commit_sel();
    std::swap(g_be_items[(size_t)g_be_sel], g_be_items[(size_t)to]);
    g_be_sel = to;
    g_be_dirty = 1;
    g_be_note = L"顺序已调整（脚本按钮按此顺序追加）";
    be_render();
}

LRESULT CALLBACK be_proc(HWND h, UINT msg, WPARAM wp, LPARAM lp) {
    {   // S43：对话框统一跟随主题（底色 + 子控件文字色）
        LRESULT tr = 0;
        if (dlg_theme_msg(h, msg, wp, lp, &tr)) return tr;
    }
    switch (msg) {
        // be_proc 把异步结果转给主窗，加载/保存逻辑只在主窗实现一份
        case kMsgBeDone:
        case kMsgBeSaved:
            if (g_main) PostMessageW(g_main, msg, wp, lp);
            return 0;
        case WM_CREATE: {
            int dpi = g.dpi ? g.dpi : 96;
            HFONT f = g_font ? g_font : make_font(dpi, 9, false);
            g_be_board_cb = CreateWindowW(L"COMBOBOX", L"",
                                          WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST |
                                              WS_VSCROLL, 0, 0, 0, 0, h, (HMENU)IDC_BE_BOARD,
                                          GetModuleHandleW(nullptr), nullptr);
            g_be_list = CreateWindowExW(WS_EX_CLIENTEDGE, L"LISTBOX", L"",
                                        WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL |
                                            LBS_NOTIFY | LBS_NOINTEGRALHEIGHT,
                                        0, 0, 0, 0, h, (HMENU)IDC_BE_LIST,
                                        GetModuleHandleW(nullptr), nullptr);
            g_be_lbl_id = CreateWindowW(L"STATIC", L"按钮 ID（后端 action id，只读）",
                                        WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0, 0, h, nullptr,
                                        GetModuleHandleW(nullptr), nullptr);
            g_be_lbl_label = CreateWindowW(L"STATIC", L"显示名（会话头按钮上的文字）",
                                           WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0, 0, h,
                                           nullptr, GetModuleHandleW(nullptr), nullptr);
            g_be_lbl_script = CreateWindowW(L"STATIC", L"脚本（lua，可多行；--lua 开头走脚本）",
                                            WS_CHILD | WS_VISIBLE | SS_LEFT, 0, 0, 0, 0, h,
                                            nullptr, GetModuleHandleW(nullptr), nullptr);
            g_be_id = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                      WS_CHILD | WS_VISIBLE | ES_READONLY, 0, 0, 0, 0, h,
                                      (HMENU)IDC_BE_ID, GetModuleHandleW(nullptr), nullptr);
            g_be_label = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                         WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0, 0, 0, h,
                                         (HMENU)IDC_BE_LABEL, GetModuleHandleW(nullptr), nullptr);
            g_be_en = CreateWindowW(L"BUTTON", L"启用该按钮", WS_CHILD | WS_VISIBLE | WS_TABSTOP |
                                                            BS_AUTOCHECKBOX, 0, 0, 0, 0, h,
                                    (HMENU)IDC_BE_EN, GetModuleHandleW(nullptr), nullptr);
            g_be_cmdmode = CreateWindowW(L"BUTTON", L"命令模式",
                                         WS_CHILD | WS_VISIBLE | WS_TABSTOP | BS_AUTOCHECKBOX,
                                         0, 0, 0, 0, h, (HMENU)IDC_BE_CMDMODE,
                                         GetModuleHandleW(nullptr), nullptr);
            g_be_run = CreateWindowW(L"COMBOBOX", L"",
                                     WS_CHILD | WS_VISIBLE | WS_TABSTOP | CBS_DROPDOWNLIST,
                                     0, 0, 0, 0, h, (HMENU)IDC_BE_RUN,
                                     GetModuleHandleW(nullptr), nullptr);
            SendMessageW(g_be_run, CB_ADDSTRING, 0, (LPARAM)L"发到通道");
            SendMessageW(g_be_run, CB_ADDSTRING, 0, (LPARAM)L"发到主机");
            SendMessageW(g_be_run, CB_SETCURSEL, 0, 0);
            g_be_delay = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"200",
                                         WS_CHILD | WS_VISIBLE | WS_TABSTOP | ES_NUMBER,
                                         0, 0, 0, 0, h, (HMENU)IDC_BE_DELAY,
                                         GetModuleHandleW(nullptr), nullptr);
            g_be_script = CreateWindowExW(WS_EX_CLIENTEDGE, L"EDIT", L"",
                                          WS_CHILD | WS_VISIBLE | WS_TABSTOP | WS_VSCROLL |
                                              ES_MULTILINE | ES_AUTOVSCROLL | ES_WANTRETURN,
                                          0, 0, 0, 0, h, (HMENU)IDC_BE_SCRIPT,
                                          GetModuleHandleW(nullptr), nullptr);
            g_be_note_w = CreateWindowW(L"STATIC", L"", WS_CHILD | WS_VISIBLE, 0, 0, 0, 0, h,
                                        (HMENU)IDC_BE_NOTE, GetModuleHandleW(nullptr), nullptr);
            g_be_refresh = CreateWindowW(L"BUTTON", L"刷新", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0,
                                         0, 0, 0, h, (HMENU)IDC_BE_REFRESH,
                                         GetModuleHandleW(nullptr), nullptr);
            g_be_new = CreateWindowW(L"BUTTON", L"新增", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0,
                                     0, 0, h, (HMENU)IDC_BE_NEW, GetModuleHandleW(nullptr), nullptr);
            g_be_test = CreateWindowW(L"BUTTON", L"测试执行", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0,
                                     0, 0, h, (HMENU)IDC_BE_TEST, GetModuleHandleW(nullptr), nullptr);
            g_be_preset = CreateWindowW(L"BUTTON", L"插入预设 \u25be", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0,
                                       0, 0, h, (HMENU)IDC_BE_PRESET, GetModuleHandleW(nullptr), nullptr);
            g_be_del = CreateWindowW(L"BUTTON", L"删除", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0,
                                     0, 0, h, (HMENU)IDC_BE_DEL, GetModuleHandleW(nullptr), nullptr);
            g_be_save = CreateWindowW(L"BUTTON", L"保存", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0, 0,
                                      0, 0, h, (HMENU)IDC_BE_SAVE, GetModuleHandleW(nullptr),
                                      nullptr);
            g_be_close = CreateWindowW(L"BUTTON", L"关闭", WS_CHILD | WS_VISIBLE | WS_TABSTOP, 0,
                                       0, 0, 0, h, (HMENU)IDC_BE_CLOSE, GetModuleHandleW(nullptr),
                                       nullptr);
            if (g_be_script)
                SetWindowSubclass(g_be_script, be_script_sub, 0x5B34, 0);
            for (HWND c : {g_be_board_cb, g_be_list, g_be_id, g_be_label, g_be_en, g_be_cmdmode,
                           g_be_run, g_be_delay, g_be_script, g_be_note_w, g_be_lbl_id, g_be_lbl_label, g_be_lbl_script,
                           g_be_refresh, g_be_new, g_be_del, g_be_save, g_be_close})
                if (c) SendMessageW(c, WM_SETFONT, (WPARAM)f, TRUE);
            g_be_hwnd = (unsigned long long)(uintptr_t)h;
            ui_bridge_attach_window(h);
            ui_bridge_set_id(h, "dlg.btn");
            ui_bridge_set_id(g_be_board_cb, "be.board");
            ui_bridge_set_id(g_be_list, "be.list");
            ui_bridge_set_id(g_be_id, "be.id");
            ui_bridge_set_id(g_be_label, "be.label");
            ui_bridge_set_id(g_be_en, "be.en");
            ui_bridge_set_id(g_be_cmdmode, "be.cmdmode");
            ui_bridge_set_id(g_be_run, "be.run");
            ui_bridge_set_id(g_be_delay, "be.delay");
            ui_bridge_set_id(g_be_script, "be.script");
            ui_bridge_set_id(g_be_lbl_id, "be.lbl.id");
            ui_bridge_set_id(g_be_lbl_label, "be.lbl.label");
            ui_bridge_set_id(g_be_lbl_script, "be.lbl.script");
            ui_bridge_set_id(g_be_note_w, "be.note");
            ui_bridge_set_id(g_be_refresh, "btn.be.refresh");
            ui_bridge_set_id(g_be_new, "btn.be.new");
            ui_bridge_set_id(g_be_del, "btn.be.del");
            ui_bridge_set_id(g_be_test, "btn.be.test");
            ui_bridge_set_id(g_be_preset, "btn.be.preset");
            ui_bridge_set_id(g_be_save, "btn.be.save");
            ui_bridge_set_id(g_be_close, "btn.be.close");
            be_layout(h);
            for (int i = 0; i < g_be_names_n; ++i)
                SendMessageW(g_be_board_cb, CB_ADDSTRING, 0, (LPARAM)g_be_names[i].c_str());
            be_render();
            return 0;
        }
        case WM_GETMINMAXINFO: {
            // S63b：按钮编辑器不许被缩到「输入框压按钮」的尺寸
            MINMAXINFO* mm = (MINMAXINFO*)lp;
            int dpi = g.dpi ? g.dpi : 96;
            mm->ptMinTrackSize.x = MulDiv(720, dpi, 96);
            mm->ptMinTrackSize.y = MulDiv(500, dpi, 96);
            return 0;
        }
        case WM_SIZE:
            be_layout(h);
            return 0;
        case WM_CONTEXTMENU: {
            POINT pt{(short)LOWORD(lp), (short)HIWORD(lp)};
            if (lp == (LPARAM)-1) {
                RECT rc{};
                GetWindowRect(g_be_list, &rc);
                pt.x = rc.left + 20;
                pt.y = rc.top + 20;
            }
            show_ctx(h, pt, kBeCtxMenu, CTX_N(kBeCtxMenu), false);
            return 0;
        }
        case WM_COMMAND: {
            UINT id = LOWORD(wp);
            if (id == IDC_BE_LIST && HIWORD(wp) == LBN_SELCHANGE) {
                int sel = (int)SendMessageW(g_be_list, LB_GETCURSEL, 0, 0);
                if (sel != g_be_sel) {
                    be_commit_sel();
                    g_be_sel = sel;
                    if (g_be_sel >= 0 && g_be_sel < (int)g_be_items.size() &&
                        !g_be_items[(size_t)g_be_sel].script)
                        g_be_note = L"该按钮由 relay_actions / actions 派生：字段只读。\r\n"
                                    L"动作请到「继电器面板」执行（本页只维护脚本/命令按钮）。";
                    else if (g_be_sel >= 0 && g_be_sel < (int)g_be_items.size() &&
                             g_be_items[(size_t)g_be_sel].cmdmode)
                        g_be_note = L"命令按钮：每行一条命令，保存即写回后端（默认发到当前通道）";
                    else
                        g_be_note = L"脚本按钮：可改标签 / 启用 / 脚本，保存即写回后端";
                }
                be_render();
                return 0;
            }
            if (id == IDC_BE_CMDMODE && HIWORD(wp) == BN_CLICKED) {
                be_commit_sel();
                if (g_be_sel >= 0 && g_be_sel < (int)g_be_items.size()) {
                    BtnRec& r = g_be_items[(size_t)g_be_sel];
                    r.cmdmode = (SendMessageW(g_be_cmdmode, BM_GETCHECK, 0, 0) == BST_CHECKED) ? 1 : 0;
                    g_be_dirty = 1;
                    if (g_be_lbl_script)
                        SetWindowTextW(g_be_lbl_script,
                                       r.cmdmode ? L"命令列表（每行一条，按顺序发到通道）"
                                                 : L"脚本内容");
                    EnableWindow(g_be_preset, r.cmdmode ? FALSE : TRUE);
                    g_be_note = r.cmdmode ? L"已切换为命令模式：每行一条命令" : L"已切换为脚本模式";
                }
                be_render();
                return 0;
            }
            if (id == IDC_BE_BOARD && HIWORD(wp) == CBN_SELCHANGE) {
                int sel = (int)SendMessageW(g_be_board_cb, CB_GETCURSEL, 0, 0);
                if (sel >= 0 && sel < g_be_names_n) {
                    be_commit_sel();
                    g_be_sel = -1;
                    g_be_note = L"正在读取 " + g_be_names[sel] + L" 的按钮…";
                    be_render();
                    be_start_load(h, g_be_names[sel]);
                }
                return 0;
            }
            if (id == IDC_BE_REFRESH) {
                be_commit_sel();
                g_be_note = L"正在重新读取 " + g_be_board + L" …";
                be_render();
                be_start_load(h, g_be_board);
                return 0;
            }
            if (id == IDC_BE_NEW) { be_new_item(h); return 0; }
            if (id == IDC_BE_DEL) { be_del_item(h); return 0; }
            if (id == IDC_BE_SAVE) { be_build_and_save(h); return 0; }
            if (id == IDC_BE_TEST) { be_test_run(h); return 0; }
            if (id == IDC_BE_PRESET) { be_preset_menu(h); return 0; }
            if (id >= CMD_BE_P_LOGIN && id <= CMD_BE_P_UPMODE) { be_apply_preset(h, (int)id - CMD_BE_P_LOGIN); return 0; }
            if (id == CMD_BE_UP) { be_move(-1); return 0; }
            if (id == CMD_BE_DOWN) { be_move(1); return 0; }
            if (id == CMD_BE_COPY_ID || id == CMD_BE_COPY_SCRIPT) {
                if (g_be_sel < 0 || g_be_sel >= (int)g_be_items.size()) return 0;
                std::wstring t = (id == CMD_BE_COPY_ID)
                                     ? to_wide(g_be_items[(size_t)g_be_sel].id)
                                     : from_utf8(g_be_items[(size_t)g_be_sel].script_txt);
                if (t.empty()) g_be_note = L"没有可复制的内容";
                else if (!clip_put_text(h, t)) g_be_note = L"复制失败：剪贴板被占用（锁屏时系统会拒绝）";
                else g_be_note = L"已复制 " + std::to_wstring((int)t.size()) + L" 字";
                be_render();
                return 0;
            }
            if (id == CMD_BE_DEL) { be_del_item(h); return 0; }
            if (id == IDC_BE_CLOSE || id == IDCANCEL) { DestroyWindow(h); return 0; }
            return 0;
        }
        // S65：Esc 关掉编辑器（与 v3 WebView 版一致；脚本框里 Esc 只收窗、不误发串口）
        case WM_KEYDOWN:
            if (wp == VK_ESCAPE) {
                DestroyWindow(h);
                return 0;
            }
            return 0;
        case WM_CLOSE:
            DestroyWindow(h);
            return 0;
        case WM_DESTROY:
            g_be_dlg = nullptr;
            g_be_board_cb = g_be_list = g_be_id = g_be_label = g_be_en = g_be_script = nullptr;
            g_be_note_w = g_be_refresh = g_be_new = g_be_del = g_be_save = g_be_close = nullptr;
            g_be_hwnd = 0;
            return 0;
    }
    return DefWindowProcW(h, msg, wp, lp);
}

void open_btn_editor(HWND owner, bool embed) {
    if (g_be_dlg) {
        sb3::theme::attach(g_be_dlg);   // S43：对话框控件挂主题自绘
        if (embed) {
            ctl_embed(g_be_dlg, owner);
            if (g_be_close) ShowWindow(g_be_close, SW_HIDE);
            be_render();
            return;
        }
        ShowWindow(g_be_dlg, SW_SHOW);
        SetForegroundWindow(g_be_dlg);
        be_render();
        return;
    }
    if (g_be_names_n == 0) {   // 还没枚举过：先用当前主机拉一次 /boards
        std::string js;
        int ms = 0;
        std::vector<std::wstring> names;
        if (http_get_path(kHosts[g.host_sel], L"/boards", &js, &ms)) be_parse_names(js, &names);
        g_be_names_n = 0;
        for (size_t i = 0; i < names.size() && g_be_names_n < 128; ++i)
            g_be_names[g_be_names_n++] = names[i];
    }
    std::wstring fchan = term_focus_chan();
    std::wstring ftype = term_focus_type();
    bool is_board = false;
    for (int i = 0; i < g_be_boards_n; ++i)
        if (g_be_names[i] == fchan) is_board = true;
    if (is_board) {
        g_be_board = fchan;
        g_be_type = chan_is_ssh(ftype) ? L"ssh" : L"serial";
    } else if (g_be_boards_n > 0) {
        g_be_board = g_be_pref.empty() ? g_be_names[0] : g_be_pref;
        g_be_type = L"serial";
    } else if (!fchan.empty()) {
        g_be_board = fchan;
        g_be_type = chan_is_ssh(ftype) ? L"ssh" : L"serial";
    }
    int dpi = g.dpi ? g.dpi : 96;
    int w = MulDiv(880, dpi, 96), hgt = MulDiv(560, dpi, 96);
    int x = 0, y = 0;
    dialog_fit_to_work(owner, &w, &hgt, &x, &y, 8);
    g_be_sel = -1;
    g_be_dlg = CreateWindowExW(WS_EX_CONTROLPARENT, kBeDlgClass,
                               L"板卡按钮编辑器 · 脚本按钮（POST /boards op=set_buttons）",
                               WS_POPUP | WS_CAPTION | WS_SYSMENU, x, y, w, hgt,
                               GetParent(owner) ? GetParent(owner) : owner, nullptr,
                               GetModuleHandleW(nullptr), nullptr);
    if (!g_be_dlg) return;
    sb3::theme::attach(g_be_dlg);   // S43：对话框控件挂主题自绘
    if (!embed) {
        ShowWindow(g_be_dlg, SW_SHOW);
        UpdateWindow(g_be_dlg);
    }
    be_layout(g_be_dlg);
    g_be_note = L"正在读取 " + g_be_board + L" 的按钮…";
    be_render();
    if (!g_be_board.empty()) be_start_load(g_be_dlg, g_be_board);
    if (g_be_close) ShowWindow(g_be_close, embed ? SW_HIDE : SW_SHOW);
    if (!embed) SetForegroundWindow(g_be_dlg);
}

