// S74 模块：main_pane.inc（从 main_window.cpp 原样切出，保持同一匿名命名空间与调用顺序）
// ===== S44：分屏窗格的创建与摆放 =====
// 懒创建：只在第一次切到 2/4 窗格时建窗口，单窗格模式下 /ui-tree 与既有断言完全不变。
void pane_ensure(HINSTANCE inst) {
    // 注意：ui_bridge_set_id 只存指针（SetPropA），id 必须是静态字符串，不能用栈上临时缓冲
    static const char* kPaneIds[4] = {"term.pane.1", "term.pane.2", "term.pane.3", "term.pane.4"};
    for (int i = 0; i < 4; ++i) {
        if (g_pane[i] && IsWindow(g_pane[i])) continue;
        g_pane[i] = CreateWindowExW(0, kTermClass, L"",
                                    WS_CHILD | WS_CLIPSIBLINGS | WS_TABSTOP,
                                    0, 0, 0, 0, g_term,
                                    (HMENU)(INT_PTR)(IDC_TERM_VIEW + 1 + i), inst, nullptr);
        if (!g_pane[i]) continue;
        ui_bridge_set_id(g_pane[i], kPaneIds[i]);
        SendMessageW(g_pane[i], WM_SETFONT, (WPARAM)g_font, TRUE);
        pane_view(g_pane[i]);   // 预建视图，避免首帧找不到属性
    }
}

void layout_panes(int w, int h) {
    if (w < 1) w = 1;
    if (h < 1) h = 1;
    int visible = (g_panes > 1) ? g_panes : 0;
    if (visible > 4) visible = 4;
    if (visible) pane_ensure(GetModuleHandleW(nullptr));
    int gap = MulDiv(4, g.dpi, 96);
    int head = term_head_h(w);
    int area_h = h - head - MulDiv(2, g.dpi, 96);
    int half_w = (w - gap) / 2;
    if (half_w < 1) half_w = 1;
    int half_h = (area_h - gap) / 2;
    if (half_h < 1) half_h = 1;
    int rest_w = w - gap - half_w;
    if (rest_w < 1) rest_w = 1;
    int rest_h = area_h - gap - half_h;
    if (rest_h < 1) rest_h = 1;
    for (int i = 0; i < 4; ++i) {
        if (!g_pane[i]) continue;
        if (i >= visible) {
            ShowWindow(g_pane[i], SW_HIDE);
            continue;
        }
        int px = 0, py = 0, pw = w, ph = area_h;
        if (visible == 2) {
            if (g_split_lr) {
                // S72：左右双窗格
                pw = half_w;
                px = i * (pw + gap);
                py = head;
            } else {
                // 上下双窗格
                ph = half_h;
                py = head + i * (ph + gap);
            }
        } else if (visible == 3) {
            // S92：三分屏。g_split_lr=false → 左二右一；true → 左一右二。
            if (!g_split_lr) {
                if (i == 0) {
                    px = 0;
                    py = head;
                    pw = half_w;
                    ph = half_h;
                } else if (i == 1) {
                    px = 0;
                    py = head + half_h + gap;
                    pw = half_w;
                    ph = rest_h;
                } else {
                    px = half_w + gap;
                    py = head;
                    pw = rest_w;
                    ph = area_h;
                }
            } else {
                if (i == 0) {
                    px = 0;
                    py = head;
                    pw = half_w;
                    ph = area_h;
                } else if (i == 1) {
                    px = half_w + gap;
                    py = head;
                    pw = rest_w;
                    ph = half_h;
                } else {
                    px = half_w + gap;
                    py = head + half_h + gap;
                    pw = rest_w;
                    ph = rest_h;
                }
            }
        } else {
            // 四窗格 2×2
            pw = half_w;
            ph = half_h;
            px = (i % 2) * (pw + gap);
            py = head + (i / 2) * (ph + gap);
        }
        SetWindowPos(g_pane[i], HWND_TOP, px, py, pw, ph, SWP_NOACTIVATE | SWP_SHOWWINDOW);
        pane_view(g_pane[i]);
    }
    if (visible && (!g_pane_focus || !IsWindowVisible(g_pane_focus))) g_pane_focus = g_pane[0];
    if (!visible) g_pane_focus = nullptr;
    InvalidateRect(g_term, nullptr, FALSE);
}

// ===== S62：分屏通道分配（每窗格一个通道，互斥） =====
std::vector<std::wstring> chan_name_list() {
    std::vector<std::wstring> out;
    if (!g_list[0]) return out;
    int n = (int)SendMessageW(g_list[0], LVM_GETITEMCOUNT, 0, 0);
    for (int i = 0; i < n; ++i) {
        wchar_t buf[128] = {0};
        LVITEMW it{};
        it.mask = LVIF_TEXT;
        it.iItem = i;
        it.pszText = buf;
        it.cchTextMax = 128;
        SendMessageW(g_list[0], LVM_GETITEMTEXTW, (WPARAM)i, (LPARAM)&it);
        if (buf[0]) out.push_back(buf);
    }
    return out;
}

std::wstring chan_type_of(const std::wstring& nm) {
    auto cit = g_chan_type.find(nm);
    return (cit != g_chan_type.end()) ? cit->second : std::wstring(L"串口");
}

// S89：自动分配只看在线通道。离线通道仍可从左栏手工绑定（页面会明确显示离线），
//      但不能被 4 屏自动塞进来，否则用户看到的就是「这个窗格怎么敲都没反应」。
bool chan_online_of(const std::wstring& nm) {
    auto it = g_chan_online.find(nm);
    return it != g_chan_online.end() && it->second;
}

bool chan_status_known(const std::wstring& nm) {
    return g_chan_online.find(nm) != g_chan_online.end();
}

// S102-BUG-05：设备是否可收发。列表快照尚未拿到时保持乐观（沿用原行为），
// 已知离线时无论日志流/WS 是否连上都不算在线。
bool chan_device_online(const std::wstring& nm) {
    return !chan_status_known(nm) || chan_online_of(nm);
}

// 把窗格切到某通道：清空该窗格自己的缓冲，下一拍做全量重拉
void pane_reset_chan(PaneView* v, const std::wstring& name) {
    if (!v) return;
    v->chan = name;
    v->type = name.empty() ? std::wstring() : chan_type_of(name);
    v->log.clear();
    v->ansi.clear();
    v->ansi_pend.clear();
    v->text.clear();
    v->seen = 0;
    v->epoch = 0;
    v->online = false;
    v->last_ms = 0;
    v->off = 0;
    v->ws_req.clear();
    v->ws_up = 0;
    v->tx_ok = 0;
    v->tx_fail = 0;
}

// S89：分屏刚绑定/刚被自动分配时，先主动补齐一次 /log 并挂 WS，不再等 kTimerLog
// 的下一拍。主会话 WS 一连上就停掉轮询的旧逻辑会让分屏永远等不到首拉；
// 显式 kick 也保证「四分屏开出来就能敲」。
void pane_kick_fetch(int i) {
    if (i <= 0 || i >= 4 || !g_pane[i] || g.host_probe != 2) return;
    PaneView* v = pane_view(g_pane[i]);
    if (v->chan.empty() || log_busy[i]) return;
    start_log_fetch(g_main, g.host_sel, v->chan, 1, i);
}

// 焦点屏序号：0=主窗格；nullptr（点会话头等容器）也按主窗格处理
int pane_focus_index() {
    for (int i = 0; i < 4; ++i)
        if (g_pane[i] && g_pane[i] == g_pane_focus) return i;
    return 0;
}

// S77：右键菜单按「实际被点的窗格」取通道，不能只看主会话 g.cur_chan。
std::wstring term_focus_chan() {
    int pi = pane_focus_index();
    if (pi > 0 && pi < 4 && g_pane[pi]) {
        PaneView* pv = pane_view(g_pane[pi]);
        if (pv && !pv->chan.empty()) return pv->chan;
    }
    return g.cur_chan;
}

std::wstring term_focus_type() {
    int pi = pane_focus_index();
    if (pi > 0 && pi < 4 && g_pane[pi]) {
        PaneView* pv = pane_view(g_pane[pi]);
        if (pv && !pv->chan.empty()) return pv->type;
    }
    return g.cur_type;
}

bool term_focus_online() {
    int pi = pane_focus_index();
    if (pi > 0 && pi < 4 && g_pane[pi]) {
        PaneView* pv = pane_view(g_pane[pi]);
        if (pv && !pv->chan.empty())
            return pv->online && chan_device_online(pv->chan);
    }
    return g.cur_online != 0 && chan_device_online(g.cur_chan);
}

/* 焦点屏缓冲清空 + 全量补拉（重连 / 载入历史）。 */
void term_focus_reload_log(HWND hwnd) {
    std::wstring ch = term_focus_chan();
    if (ch.empty() || !hwnd) return;
    int pi = pane_focus_index();
    if (g_panes > 1 && pi > 0 && pi < 4 && g_pane[pi]) {
        PaneView* v = pane_view(g_pane[pi]);
        v->log.clear();
        v->ansi.clear();
        v->ansi_pend.clear();
        v->text.clear();
        v->seen = 0;
        v->epoch = 0;
        v->off = 0;
        v->last_ms = 0;
        v->ws_req.clear();
        start_log_fetch(hwnd, g.host_sel, ch, 1, pi);
        return;
    }
    g.log_epoch = 0;
    g.log_seen = 0;
    g.term_log.clear();
    g.term_ansi.clear();
    g.term_ansi_pend.clear();
    g.term_text.clear();
    g.scroll_off = 0;
    start_log_fetch(hwnd, g.host_sel, ch, 1, 0);
}

// 清屏只动焦点窗格：分屏时点右边清左边是老 bug（以前无条件清 g.term_* = 主屏）。
void term_clear_focus_display() {
    int pi = pane_focus_index();
    if (g_panes > 1 && pi > 0 && pi < 4 && g_pane[pi]) {
        PaneView* v = pane_view(g_pane[pi]);
        v->log.clear();
        v->ansi.clear();
        v->ansi_pend.clear();
        v->text.clear();
        v->off = 0;
        v->col_off = 0;
        if (g_sel_pane == g_pane[pi]) term_sel_clear();
        InvalidateRect(g_pane[pi], nullptr, FALSE);
        g.note = L"已清空终端显示（" + (v->chan.empty() ? std::wstring(L"窗格") : v->chan) +
                 L"；后端日志未动）";
        return;
    }
    g.term_log.clear();
    g.term_ansi.clear();
    g.term_ansi_pend.clear();
    g.term_text.clear();
    g.scroll_off = 0;
    ++g_term_lines_gen;
    if (g_panes > 1 && g_pane[0]) {
        PaneView* v0 = pane_view(g_pane[0]);
        v0->col_off = 0;
        // pane0 显示缓冲在 g.*；off 仍跟窗格走
        v0->off = 0;
    }
    term_sel_clear();
    if (g_panes > 1 && g_pane[0] && IsWindowVisible(g_pane[0]))
        InvalidateRect(g_pane[0], nullptr, FALSE);
    else
        term_invalidate();
    g.note = L"已清空终端显示（后端日志未动）";
}

// 通道已被哪个屏占用；except_idx 是“准备接手这个通道的屏”，查别人时不把自己算进去
int pane_channel_owner(const std::wstring& name, int except_idx) {
    if (g_panes <= 1 || name.empty()) return -1;
    if (except_idx != 0 && !g.cur_chan.empty() && g.cur_chan == name) return 0;
    for (int i = 1; i < g_panes && i < 4; ++i) {
        if (i == except_idx || !g_pane[i]) continue;
        if (pane_view(g_pane[i])->chan == name) return i;
    }
    return -1;
}

// 分屏时按通道列表顺序给 1..n-1 号窗格分配（主会话的通道先占位，绝不重复）
// S72：只给“空窗格”补通道。已有绑定的窗格保持不动，哪怕通道列表刷新也不换。
// 返回 true = 有窗格绑定变化（调用方才应 term_invalidate，避免 5s 轮询空刷闪屏）。
bool pane_assign_channels(int n) {
    if (n <= 1) {
        // 单窗格也要恢复本主机上次主通道
        return host_layout_restore();
    }
    // 起窗阶段列表里先是演示行（如 ssh-link-96），真数据还没到；等探通并刷新后再分配，
    // 否则会把占位名固定到窗格里，之后列表刷新也不会再换。
    if (g.host_probe != 2 || !g_chan_list_real) return false;
    bool changed = host_layout_restore();  // 先按本主机记忆恢复，再给空屏补通道
    std::vector<std::wstring> cand = chan_name_list();
    std::vector<std::wstring> used;
    bool any_pane_bound = false;
    for (int i = 1; i < n && i < 4; ++i)
        if (g_pane[i] && !pane_view(g_pane[i])->chan.empty()) any_pane_bound = true;

    std::wstring main_pending = g.cur_chan;
    if (main_pending.empty() && !any_pane_bound) {
        // 仅在“所有分屏都还没绑定”的起窗阶段，把上次的通道留给主屏，
        // 避免分屏先抢走主会话上次通道。运行中主屏断开时不能拿 last_chan
        // 去占位，否则会把已经固定绑定的分屏误判成重复并清掉。
        std::wstring ini = prefs_path();
        if (!ini.empty()) {
            wchar_t nm[128] = {0};
            GetPrivateProfileStringW(L"ui", L"last_chan", L"", nm, 128, ini.c_str());
            if (nm[0]) main_pending = nm;
        }
    }
    if (!main_pending.empty()) used.push_back(main_pending);
    for (int i = 1; i < n && i < 4; ++i) {
        if (!g_pane[i]) continue;
        PaneView* v = pane_view(g_pane[i]);
        if (!v->chan.empty()) {
            bool listed = false;
            for (size_t k = 0; k < cand.size(); ++k)
                if (cand[k] == v->chan) { listed = true; break; }
            bool dup = false;
            for (size_t k = 0; k < used.size(); ++k)
                if (used[k] == v->chan) dup = true;
            // 候选列表非空时，已不存在的通道要释放；列表暂时为空则先保留绑定，
            // 避免后端抖动一下就把用户固定的屏清掉。
            if (listed && !dup) {
                used.push_back(v->chan);   // 固定绑定：保留，不因列表刷新而改
                continue;
            }
            if (!cand.empty()) {
                wslog::stop(i);
                pending_clear(i);
                pane_reset_chan(v, L"");       // 异常重复 / 通道已不存在：只清后到的那个屏
                changed = true;
            }
        }
        std::wstring pick;
        bool any_status_info = false;
        for (size_t k = 0; k < cand.size(); ++k)
            if (chan_status_known(cand[k])) any_status_info = true;
        // 优先在线通道；没有任何状态情报（列表还没回填真数据）才退回按顺序取。
        // 有状态情报但在线通道不够时，宁可留空让用户显式绑定，也不自动塞离线通道。
        for (size_t k = 0; k < cand.size() && pick.empty(); ++k) {
            bool dup = false;
            for (size_t m = 0; m < used.size(); ++m)
                if (used[m] == cand[k]) dup = true;
            if (!dup && chan_online_of(cand[k])) pick = cand[k];
        }
        if (pick.empty() && !any_status_info) {
            for (size_t k = 0; k < cand.size() && pick.empty(); ++k) {
                bool dup = false;
                for (size_t m = 0; m < used.size(); ++m)
                    if (used[m] == cand[k]) dup = true;
                if (!dup) pick = cand[k];
            }
        }
        if (!pick.empty()) {
            wslog::stop(i);
            pending_clear(i);
            pane_reset_chan(v, pick);
            pane_kick_fetch(i);
            used.push_back(pick);
            changed = true;
        }
    }
    if (changed) host_layout_save();
    return changed;
}

// 给某个分屏窗格换通道；目标通道已被别的屏占用时拒绝，不再两边交换
bool pane_set_chan(int i, const std::wstring& name) {
    if (i <= 0 || i >= 4 || !g_pane[i] || name.empty()) return false;
    PaneView* v = pane_view(g_pane[i]);
    if (v->chan == name) return true;
    int owner = pane_channel_owner(name, i);
    if (owner >= 0) {
        g.note = L"「" + name + L"」已在" +
                 (owner == 0 ? std::wstring(L"主窗格") : L"窗格 " + std::to_wstring(owner + 1)) +
                 L"显示，一个通道只能占一个屏";
        update_status();
        return false;
    }
    wslog::stop(i);   // 换掉本屏的旧订阅，避免旧通道尾帧混进新屏
    pending_clear(i); // S89：旧通道尚未冲刷的按键不能灌进新通道
    pane_reset_chan(v, name);
    pane_kick_fetch(i);
    v->ws_req.clear();
    v->ws_up = 0;
    host_layout_save();
    return true;
}

// 左栏单击通道：绑定到当前聚焦屏（S72 的核心交互）
// S90：判断这次选中变化是不是“用户真的在左栏点了一下”。
// LVN_ITEMCHANGED 发生在 ListView 处理 WM_LBUTTONDOWN 的过程中，此时
// ListView 还没拿到键盘焦点，NM_CLICK 也还没发；只看 GetFocus() 会把第一次
// 点击误判成程序回填。物理鼠标按下期间 VK_LBUTTON 一定处于按下状态，用它
// 作为真实点击判据；NM_CLICK 路径由 g_chan_click 覆盖。启动期/后台回填没有
// 鼠标按下，不会误触发。
bool pane_user_clicking() {
    if (g_chan_click) return true;
    if (GetAsyncKeyState(VK_LBUTTON) & 0x8000) return true;
    // 焦点已在通道列表（键盘换行 / 桥接 select）也算用户意图；回填走 g_filling/g_pane_sel_sync。
    if (!g_filling && !g_pane_sel_sync && g_list[0] && GetFocus() == g_list[0]) return true;
    return false;
}

// S90：要把焦点切到“拥有该通道的屏”时用。填表/程序同步选中行绝不能 Post，
// 否则 TSF 重入会崩；其余选中变化（真鼠标、键盘、桥接 select）都切屏。
bool pane_should_focus_owner() {
    if (g_filling || g_pane_sel_sync) return false;
    return true;
}

bool pane_bind_focus_chan(const std::wstring& name, const std::wstring& type, int online) {
    if (name.empty()) return false;
    if (g_panes <= 1) {
        if (name == g.cur_chan && type == g.cur_type) return true;
        return term_bind(name, type, online);
    }
    int pi = pane_focus_index();
    if (pi <= 0) {
        if (name == g.cur_chan) {
            g.cur_type = type;
            g.cur_online = online;
            g.sel_name = name;
            actbar_show_for_focus();   // 回到主屏时顶部按钮也要回主通道
            // 同通道再点：列表已拿键盘焦点，必须交回屏 1，否则会话看起来“点了却敲不进”。
            if (g_main && pane_should_focus_owner() &&
                (pane_user_clicking() || GetFocus() == g_list[0]))
                PostMessageW(g_main, kMsgPaneFocusOwner, (WPARAM)0, 0);
            update_status();
            return true;
        }
        // S90：主屏聚焦时点左栏里属于分屏的通道，也要把焦点切到拥有它的屏。
        // 之前这里直接 term_bind，term_bind 只弹“已在窗格 N 显示”不切焦点，
        // 四分屏下点 ztl/demo1 等看起来完全没反应。
        int owner0 = pane_channel_owner(name, 0);
        if (owner0 > 0) {
            ui_bridge_log("owner main branch name=%s owner=%d click=%d focus=%p",
                          to_utf8(name).c_str(), owner0, g_chan_click ? 1 : 0, (void*)GetFocus());
            g.note = L"「" + name + L"」已在屏 " + std::to_wstring(owner0 + 1) + L" 显示";
            if (g_main && pane_should_focus_owner())
                PostMessageW(g_main, kMsgPaneFocusOwner, (WPARAM)owner0, 0);
            update_status();
            rebuild_state_json();
            return false;
        }
        if (!term_bind(name, type, online)) return false;   // 被别的屏占用：term_bind 已写状态
        if (g_pane[0]) {
            PaneView* v0 = pane_view(g_pane[0]);
            v0->chan = name;
            v0->type = type;
            v0->online = online != 0;
        }
        g.note = L"屏 1 ← 通道：" + name;
        actbar_show_for_focus();
        // 绑完若焦点还在列表，交回屏 1；已在窗格上则不动。
        if (g_main && pane_should_focus_owner() &&
            (pane_user_clicking() || GetFocus() == g_list[0]))
            PostMessageW(g_main, kMsgPaneFocusOwner, (WPARAM)0, 0);
        term_invalidate();
        update_status();
        rebuild_state_json();
        return true;
    }
    PaneView* v = pane_view(g_pane[pi]);
    if (v->chan == name) {
        v->type = type;
        v->online = online != 0;
        g.sel_name = name;
        g.note = L"屏 " + std::to_wstring(pi + 1) + L" ← 通道：" + name;
        actbar_show_for_focus();   // 同一通道再点一次，也顺手校正顶栏
        // g_pane_focus 已是本屏时，键盘焦点仍可能粘在列表上——也要 Post 交回。
        if (g_main && pane_should_focus_owner() &&
            (g_pane_focus != g_pane[pi] || pane_user_clicking() || GetFocus() == g_list[0]))
            PostMessageW(g_main, kMsgPaneFocusOwner, (WPARAM)pi, 0);
        update_status();
        return true;
    }
    // S90：目标通道已被别的屏占用时，不再只弹提示。非回填的选中变化，
    // 异步把焦点交给拥有它的屏；必须 Post，不能在 LVN 通知里直接 SetFocus，
    // 否则百度输入法 TSF 会重入崩溃（0xc000041d）。填表/程序同步不抢焦点。
    int owner = pane_channel_owner(name, pi);
    if (owner >= 0) {
        ui_bridge_log("owner branch name=%s owner=%d click=%d focus=%p", to_utf8(name).c_str(),
                      owner, g_chan_click ? 1 : 0, (void*)GetFocus());
        g.note = L"「" + name + L"」已在屏 " + std::to_wstring(owner + 1) + L" 显示";
        if (g_main && pane_should_focus_owner())
            PostMessageW(g_main, kMsgPaneFocusOwner, (WPARAM)owner, 0);
        update_status();
        rebuild_state_json();
        return false;
    }
    if (!pane_set_chan(pi, name)) return false;   // 被主窗格/别的屏占用：已写状态
    v->online = online != 0;
    g.sel_name = name;
    g.note = L"屏 " + std::to_wstring(pi + 1) + L" ← 通道：" + name;
    actbar_show_for_focus();   // S75：给聚焦窗格换通道后，顶部按钮改成这一块板子的
    // 换绑成功后若焦点还在列表，交回本屏。
    if (g_main && pane_should_focus_owner() &&
        (pane_user_clicking() || GetFocus() == g_list[0]))
        PostMessageW(g_main, kMsgPaneFocusOwner, (WPARAM)pi, 0);
    term_invalidate();
    update_status();
    rebuild_state_json();
    return true;
}

// 切分屏数量（1/2/3/4）与布局方向，写 prefs 并重排
void term_set_panes(int n, bool persist, bool lr = false) {
    if (n != 2 && n != 3 && n != 4) n = 1;
    g_panes = n;
    g_split_lr = ((n == 2 || n == 3) && lr);
    if (n == 1) {
        g_pane_focus = nullptr;
        g.scroll_off = 0;
        // S62：收起分屏 → 把窗格 1..3 的订阅一并收掉，别留三条空转的 WS 在后面跑
        for (int i = 1; i < 4; ++i) {
            wslog::stop(i);
            pending_clear(i);
            if (g_pane[i]) {
                PaneView* pv = pane_view(g_pane[i]);
                pane_reset_chan(pv, L"");   // 收起后下次再分屏重新分配，避免留着旧绑定
            }
        }
    } else {
        // 懒创建（用静态 id 注册桥接），先按当前几何摆一次
        if (g_term) pane_ensure(GetModuleHandleW(nullptr));
        g_pane_focus = g_pane[0];
        // S62：每个窗格分到自己的通道——主会话通道先占位，其余按通道列表顺序互斥挑
        pane_assign_channels(n);
        // 收起多余屏：停 WS，通道名保留以便再扩屏时复用
        for (int i = n; i < 4; ++i) {
            wslog::stop(i);
            pending_clear(i);
            if (g_pane[i]) {
                PaneView* pv = pane_view(g_pane[i]);
                pv->ws_req.clear();
                pv->ws_up = 0;
            }
        }
        // 新窗格的通道是这一下才定的，旧订阅标记作废，让定时器按新通道重建
        for (int i = 1; i < n && i < 4; ++i)
            if (g_pane[i]) pane_view(g_pane[i])->ws_req.clear();
    }
    // 真值以 layout() 为准：直接借主窗 WM_SIZE 走一遍布局（跨线程 SendMessage 会在 UI 线程执行）
    if (g_main) SendMessageW(g_main, WM_SIZE, SIZE_RESTORED, 0);
    if (persist) {
        std::wstring ini = prefs_path();
        if (!ini.empty()) {
            WritePrivateProfileStringW(L"term", L"panes", std::to_wstring(g_panes).c_str(), ini.c_str());
            WritePrivateProfileStringW(L"term", L"split_lr", g_split_lr ? L"1" : L"0", ini.c_str());
        }
    }
    if (g_panes == 2)
        g.note = g_split_lr ? L"终端分屏：左右双窗格" : L"终端分屏：上下双窗格";
    else if (g_panes == 3)
        g.note = g_split_lr ? L"终端分屏：左一右二" : L"终端分屏：左二右一";
    else if (g_panes == 4)
        g.note = L"终端分屏：四窗格";
    else
        g.note = L"终端分屏：单窗格";
    pane_sync_list_selection();
    actbar_show_for_focus();   // S75：进出分屏后，顶部按钮重新对齐当前聚焦屏
    term_invalidate();
    update_status();
    rebuild_state_json();
}

// Enter 键发什么，取决于该通道的行尾配置（串口按 line_ending；SSH 固定 \r）
// PaneScope 内用 g.cur_*；/state 等无上下文时用焦点通道，避免 enter_hex 跟错主会话。
std::string term_enter_bytes() {
    std::wstring ch = (g_ctx_pane > 0) ? g.cur_chan : term_focus_chan();
    std::wstring ty = (g_ctx_pane > 0) ? g.cur_type : term_focus_type();
    if (chan_is_serial(ty)) {
        std::wstring le = chan_line_ending_of(ch);
        if (le == L"cr") return std::string(1, '\r');
        if (le == L"crlf") return std::string("\r\n");
        return std::string(1, '\n');
    }
    return std::string(1, '\r');
}

std::string term_enter_hex() {
    std::string b = term_enter_bytes();
    std::string out;
    char buf[8];
    for (size_t i = 0; i < b.size(); ++i) {
        std::snprintf(buf, sizeof(buf), "%02x", (unsigned char)b[i]);
        out += buf;
    }
    return out;
}

void ser_strip_sync(bool force) {
    if (!g_ser_le) return;
    // S59b：5 秒一次的 /status 轮询每次都会走到这里。原来无条件 SetWindowText / BM_SETCHECK /
    //        CB_SETCURSEL + 整屏重画，值根本没变 —— 肉眼就是会话头这一条「定时闪一下」。
    //        这里记上一轮的视图态，值全等就直接返回，控件一个像素都不动。
    static int c_serial = -1, c_le = -1, c_dtr = -1, c_rts = -1, c_ts = -1, c_disk = -1, c_open = -2;
    bool serial = chan_is_serial(g.cur_type);
    int le_sel = 0;
    if (g.ser_le == L"cr") le_sel = 1;
    else if (g.ser_le == L"crlf") le_sel = 2;
    int s_serial = serial ? 1 : 0;
    int s_dtr = g.ser_dtr ? 1 : 0, s_rts = g.ser_rts ? 1 : 0;
    int s_ts = g.ser_ts ? 1 : 0, s_disk = g.ser_disk ? 1 : 0;
    int s_open = g.ser_open;
    if (!force && c_serial == s_serial && c_le == le_sel && c_dtr == s_dtr && c_rts == s_rts &&
        c_ts == s_ts && c_disk == s_disk && c_open == s_open)
        return;
    c_serial = s_serial;
    c_le = le_sel;
    c_dtr = s_dtr;
    c_rts = s_rts;
    c_ts = s_ts;
    c_disk = s_disk;
    c_open = s_open;
    EnableWindow(g_ser_le, serial ? TRUE : FALSE);
    EnableWindow(g_ser_dtr, serial ? TRUE : FALSE);
    EnableWindow(g_ser_rts, serial ? TRUE : FALSE);
    EnableWindow(g_ser_brk, serial ? TRUE : FALSE);
    EnableWindow(g_ser_power, serial ? TRUE : FALSE);
    SendMessageW(g_ser_le, CB_SETCURSEL, (WPARAM)le_sel, 0);
    SetWindowTextW(g_ser_dtr, g.ser_dtr ? L"DTR↓" : L"DTR↑");
    SetWindowTextW(g_ser_rts, g.ser_rts ? L"RTS↓" : L"RTS↑");
    SendMessageW(g_ser_ts, BM_SETCHECK, g.ser_ts ? BST_CHECKED : BST_UNCHECKED, 0);
    SendMessageW(g_ser_disk, BM_SETCHECK, g.ser_disk ? BST_CHECKED : BST_UNCHECKED, 0);
    SetWindowTextW(g_ser_power,
                   g.ser_open == 0 ? L"打开串口" : (g.ser_open == 1 ? L"关闭串口" : L"开/关"));
    term_invalidate();
}

void on_ser_done(HWND hwnd, SerJob* j) {
    std::wstring werr = from_utf8(j->err);
    if (j->mode == 0) {
        if (j->ok) {
            ser_apply_status(j->body, j->name);
            ser_strip_sync();
        } else {
            g.ser_last_err = L"读状态失败：" + werr;
        }
        return;
    }
    if (!j->ok) {
        g.ser_fail++;
        g.ser_last_err = L"串口控制失败：" + werr;
        g.note = g.ser_last_err;
        update_status();
        return;
    }
    // S41：后端回 200 但 body 里 ok=false（典型是 COM 口被 v3 等占用、CreateFile 失败）时，
    // 壳不许假报「串口已打开」——反馈必须等于后端真值，否则用户看到按钮状态和提示互相矛盾。
    bool body_ok = true;
    std::string body_err;
    {
        cJSON* o = cJSON_Parse(j->body.c_str());
        if (cJSON_IsObject(o)) {
            cJSON* k = cJSON_GetObjectItemCaseSensitive(o, "ok");
            if (cJSON_IsBool(k)) body_ok = cJSON_IsTrue(k) != 0;
            cJSON* e = cJSON_GetObjectItemCaseSensitive(o, "error");
            if (cJSON_IsString(e) && e->valuestring) body_err = e->valuestring;
            cJSON* sc = cJSON_GetObjectItemCaseSensitive(o, "serial_connected");
            if ((j->mode == 1 || j->mode == 2) && cJSON_IsBool(sc)) {
                int want = (j->mode == 1) ? 1 : 0;
                if ((cJSON_IsTrue(sc) ? 1 : 0) != want) body_ok = false;
            }
            cJSON* msg = cJSON_GetObjectItemCaseSensitive(o, "message");
            if (body_err.empty() && cJSON_IsString(msg) && msg->valuestring) body_err = msg->valuestring;
        }
        cJSON_Delete(o);
    }
    if (!body_ok) {
        g.ser_fail++;
        {
            std::wstring e = from_utf8(body_err.c_str());
            if (e.empty()) e = L"后端未确认（端口可能被别的程序占用）";
            if (j->mode == 1) g.ser_last_err = L"打开串口失败：" + e;
            else if (j->mode == 2) g.ser_last_err = L"关闭串口失败：" + e;
            else g.ser_last_err = L"串口控制失败：" + e;
        }
        g.note = g.ser_last_err;
        ser_strip_sync();
        update_status();
        ui_bridge_log("S41 mode=%d body_ok=0 err=%s", j->mode, body_err.c_str());
        return;
    }
    g.ser_ok++;
    g.ser_last_err.clear();
    if (!j->body.empty()) ser_apply_status(j->body, j->name);
    if (j->mode == 5 && !j->ending.empty()) chan_line_ending_put(j->name, j->ending);
    const wchar_t* what = L"";
    switch (j->mode) {
        case 1: what = L"串口已打开"; break;
        case 2: what = L"串口已关闭"; break;
        case 3: what = L"已发送 Break"; break;
        case 4: what = L"已设置 DTR/RTS"; break;
        case 5: what = L"行尾 / 时间戳已生效"; break;
        case 6: what = g.ser_disk ? L"磁盘日志已开" : L"磁盘日志已关"; break;
        case 7: what = L"已重连通道"; break;
        default: what = L"已执行"; break;
    }
    g.note = std::wstring(what) + L"：" + j->name +
             (j->mode == 6 && !g.ser_disk_path.empty() ? (L" → " + g.ser_disk_path) : L"");
    ser_strip_sync();
    update_status();
    if (j->mode == 2 || j->mode == 1) {
        if (g.host_probe == 2) start_list_fetch(hwnd, g.host_sel, 0, 1);
    }
    ui_bridge_log("S20 mode=%d ok name=%s", j->mode, to_utf8(j->name).c_str());
}

// ======================= S21：终端可读性（ANSI 彩色 / 回滚 / 字号 / 复制粘贴 / 存盘） =======================
// 与 sanitize_term_text 的区别：这里只剥「非 SGR」的控制序列，把 ESC[...m 留给渲染器上色
std::string ansi_keep_sgr(const std::string& in) {
    std::string out;
    out.reserve(in.size());
    for (size_t i = 0; i < in.size(); ++i) {
        unsigned char c = (unsigned char)in[i];
        if (c == 0x1b) {
            size_t j = i + 1;
            if (j < in.size() && in[j] == '[') {
                size_t k = j + 1;
                bool sgr = false;   // 需要留给渲染器的：SGR(m) + 擦行(K) + 定列(G) + 擦屏(J) + 定位(H/f) + 相对移动(A/B/C/D)
                while (k < in.size()) {
                    unsigned char d = (unsigned char)in[k];
                    if (d >= 0x40 && d <= 0x7e) {
                        sgr = (d == 'm' || d == 'K' || d == 'G' || d == 'J' ||
                               d == 'H' || d == 'f' || d == 'A' || d == 'B' ||
                               d == 'C' || d == 'D' || d == 'L' || d == 'M' ||
                               d == 'r' || d == 'S' || d == 'T' || d == '@' ||
                               d == 'P' || d == 'X' || d == 's' || d == 'u');
                        break;
                    }
                    k++;
                }
                if (sgr && k < in.size()) {
                    out += in.substr(i, k - i + 1);
                    if (in[k] == 'm') g.ansi_seqs++;
                    // 记下用到过哪些颜色，给 /state 可断言
                    std::vector<int> ps;
                    std::string num;
                    for (size_t q = j + 1; q < k; ++q) {
                        unsigned char d = (unsigned char)in[q];
                        if (d >= '0' && d <= '9') num.push_back((char)d);
                        else { ps.push_back(num.empty() ? 0 : atoi(num.c_str())); num.clear(); }
                    }
                    ps.push_back(num.empty() ? 0 : atoi(num.c_str()));
                    for (size_t q = 0; q < ps.size(); ++q) {
                        int v = ps[q];
                        if (v >= 30 && v <= 37) g.ansi_colors |= (1 << (v - 30));
                        else if (v >= 90 && v <= 97) g.ansi_colors |= (1 << (8 + (v - 90)));
                        else if (v == 38 && q + 1 < ps.size() && ps[q + 1] == 2) g.ansi_true++;
                    }
                    i = k;
                    continue;
                }
                i = k;
                continue;
            }
            if (j < in.size() && in[j] == ']') {
                size_t k = j + 1;
                while (k < in.size()) {
                    if (in[k] == '\a') break;
                    if (in[k] == 0x1b && k + 1 < in.size() && in[k + 1] == '\\') { k++; break; }
                    k++;
                }
                i = k;
                continue;
            }
            // S88：ESC ( X / ESC ) X 是字符集选择（top/vi/nmtui 高频使用）。
            // 旧逻辑只丢掉 ESC，把后面的 B 留成正文，屏幕上每行都冒出 B；
            // 丢掉 ESC(0 又会让 nmtui 的框线变成 lqqk，所以整段保留给渲染器解释。
            if (j + 1 < in.size() && (in[j] == '(' || in[j] == ')')) {
                out += in.substr(i, 3);
                i = j + 1;
                continue;
            }
            i = j;
            continue;
        }
        if (c == '\n' || c == '\r' || c == '\t' || c == '\b') out.push_back((char)c);
        else if (c >= 0x20 && c != 0x7f) out.push_back((char)c);
    }
    return out;
}

// 纯文本与彩色流一起追加，两者同长度上限，避免一条比另一条多出一段
std::wstring decode_mb(const std::string& s, int cp, bool strict) {
    if (s.empty()) return std::wstring();
    UINT flags = strict ? MB_ERR_INVALID_CHARS : 0;
    int n = MultiByteToWideChar((UINT)cp, flags, s.c_str(), (int)s.size(), nullptr, 0);
    if (n <= 0) return std::wstring();
    std::wstring w((size_t)n, L'\0');
    MultiByteToWideChar((UINT)cp, flags, s.c_str(), (int)s.size(), w.data(), n);
    return w;
}

// S26：设备输出的字节按选定的编码解码；自动模式先严格 UTF-8，失败再回退 GBK 并计数
std::wstring decode_term_bytes(const std::string& s) {
    if (g_term_enc == 1) return decode_mb(s, 936, false);
    std::wstring u = decode_mb(s, CP_UTF8, true);
    if (!u.empty()) return u;
    if (g_term_enc == 2) {
        ++g_enc_fallback;
        return decode_mb(s, 936, false);
    }
    // 显式 UTF-8：非法字节也不能丢行，退回宽松解码（坏字节显示为替换字符）
    return decode_mb(s, CP_UTF8, false);
}

void term_append_output(const std::wstring& plain, const std::wstring& ansi) {
    const size_t kLimit = 240000;
    g.term_log += plain;
    if (g.term_log.size() > kLimit) g.term_log.erase(0, g.term_log.size() - kLimit);
    g.term_ansi += ansi;
    if (g.term_ansi.size() > kLimit) g.term_ansi.erase(0, g.term_ansi.size() - kLimit);
    g.log_bytes = (int)g.term_log.size();
    ++g_term_lines_gen;  // 使 term_build_lines 缓存失效
}

/* WS/HTTP 分片可能把多字节 UTF-8 或 ESC 序列从中间切开；
 * 先留住不完整尾部，等下一帧拼齐再交给清洗/渲染，避免 ESC 被逐帧剥掉后
 * 把余下的 "[C"/"[K" 当正文画出，或中文被切成替换符。 */
static void device_tail_split(const std::string& s, size_t& cut) {
    cut = s.size();
    if (s.empty()) return;
    // 1) 尾部不完整 UTF-8（仅当高字节序列，不碰 ESC/CSI 的 ASCII 字节）
    size_t k = s.size();
    int cont = 0;
    while (k > 0 && cont < 3) {
        unsigned char b = (unsigned char)s[k - 1];
        if (b >= 0x80 && b <= 0xBF) { --k; ++cont; }
        else break;
    }
    if (k > 0) {
        unsigned char lead = (unsigned char)s[k - 1];
        int need = 0;
        if (lead >= 0xC2 && lead <= 0xDF) need = 2;
        else if (lead >= 0xE0 && lead <= 0xEF) need = 3;
        else if (lead >= 0xF0 && lead <= 0xF4) need = 4;
        if (need > 0) {
            size_t have = s.size() - (k - 1);
            if (have < (size_t)need) cut = k - 1;
        }
    }
    // 2) 尾部不完整 ESC 序列
    size_t esc = s.rfind('\x1b');
    if (esc != std::string::npos && esc < cut) {
        size_t n = s.size() - esc;
        if (n == 1) {
            cut = esc;
        } else if (s[esc + 1] == '[') {
            bool done = false;
            for (size_t q = esc + 2; q < s.size(); ++q) {
                unsigned char d = (unsigned char)s[q];
                if (d >= 0x40 && d <= 0x7e) { done = true; break; }
            }
            if (!done) cut = esc;
        } else if (s[esc + 1] == ']') {
            bool done = false;
            for (size_t q = esc + 2; q < s.size(); ++q) {
                unsigned char d = (unsigned char)s[q];
                if (d == 0x07) { done = true; break; }
                if (d == 0x1b && q + 1 < s.size() && s[q + 1] == '\\') { done = true; break; }
            }
            if (!done) cut = esc;
        } else if (s[esc + 1] == '(' || s[esc + 1] == ')') {
            if (n < 3) cut = esc;
        }
    }
    // 异常长未收尾序列：宁可原样输出，避免缓冲无限增长
    if (s.size() - cut > 16384) cut = s.size();
}

void term_append_device_bytes(const std::string& raw) {
    if (raw.empty() && g.term_ansi_pend.empty()) return;
    std::string data;
    data.swap(g.term_ansi_pend);
    data += raw;
    size_t cut = data.size();
    device_tail_split(data, cut);
    if (cut < data.size()) g.term_ansi_pend = data.substr(cut);
    if (cut == 0) return;
    std::string complete = data.substr(0, cut);
    term_append_output(decode_term_bytes(sanitize_term_text(complete)),
                       decode_term_bytes(ansi_keep_sgr(complete)));
}

TermSbGeom g_term_sb;   // 单窗格（g_term）几何

int term_sb_thick() {
    int t = GetSystemMetrics(SM_CXVSCROLL) / 2;
    if (t < 6) t = 6;
    if (t > 10) t = 10;
    return MulDiv(t, g.dpi, 96);
}

TermSbGeom& term_sb_geom(HWND hwnd) {
    if (hwnd && hwnd != g_term) return pane_view(hwnd)->sb;
    return g_term_sb;
}

static COLORREF term_sb_mix(COLORREF a, COLORREF b, int pct_b) {
    if (pct_b < 0) pct_b = 0;
    if (pct_b > 100) pct_b = 100;
    int r = (GetRValue(a) * (100 - pct_b) + GetRValue(b) * pct_b) / 100;
    int gch = (GetGValue(a) * (100 - pct_b) + GetGValue(b) * pct_b) / 100;
    int bl = (GetBValue(a) * (100 - pct_b) + GetBValue(b) * pct_b) / 100;
    return RGB(r, gch, bl);
}

void term_paint_scrollbars(HWND hwnd, HDC dc, int w, int h, int y0) {
    if (!hwnd || !dc || w < 8 || h < 8) return;
    TermSbGeom& sb = term_sb_geom(hwnd);
    int thick = term_sb_thick();
    sb.thick = thick;
    int rows = (hwnd != g_term) ? pane_view(hwnd)->grid_rows : g.term_rows;
    int cols = (hwnd != g_term) ? pane_view(hwnd)->grid_cols : g.term_cols;
    int total = (hwnd != g_term) ? pane_view(hwnd)->total : g.term_total_lines;
    int off = (hwnd != g_term) ? pane_view(hwnd)->off : g.scroll_off;
    int col = (hwnd != g_term) ? pane_view(hwnd)->col_off : g.scroll_col;
    if (rows < 1) rows = 1;
    if (cols < 1) cols = 80;
    int maxoff_v = total - rows;
    if (maxoff_v < 0) maxoff_v = 0;
    int view_cols = (hwnd != g_term) ? pane_view(hwnd)->view_cols : g_term_view_cols;
    if (view_cols < 1) view_cols = cols;
    int maxoff_h = cols > view_cols ? cols - view_cols : 0;
    sb.maxoff_v = maxoff_v;
    sb.maxoff_h = maxoff_h;
    sb.show_v = (maxoff_v > 0) ? 1 : 0;
    sb.show_h = (col > 0 || maxoff_h > 0) ? 1 : 0;   // 横条常显，方便挪看
    if (!sb.show_v && !sb.show_h) {
        sb.vtrack = sb.vthumb = sb.htrack = sb.hthumb = RECT{};
        return;
    }

    const auto& th = sb3::theme::now();
    // 轨道略亮/暗于底，滑块用弱强调色 —— 不跟系统白条，也不抢正文
    COLORREF track = term_sb_mix(th.termBg, th.termDim, th.dark ? 22 : 14);
    COLORREF thumb = term_sb_mix(th.termDim, th.accent, th.dark ? 38 : 28);
    if (g_sb_drag && g_sb_hwnd == hwnd)
        thumb = term_sb_mix(th.termDim, th.accent, th.dark ? 55 : 42);

    int corner = (sb.show_v && sb.show_h) ? thick : 0;
    auto fill_r = [&](RECT r, COLORREF c) {
        if (r.right <= r.left || r.bottom <= r.top) return;
        HBRUSH b = CreateSolidBrush(c);
        FillRect(dc, &r, b);
        DeleteObject(b);
    };

    if (sb.show_v) {
        RECT vt = {w - thick, y0, w, h - corner};
        sb.vtrack = vt;
        fill_r(vt, track);
        int track_h = vt.bottom - vt.top;
        int thumb_h = track_h;
        if (maxoff_v > 0 && total > 0)
            thumb_h = (int)((double)track_h * rows / (total > rows ? total : rows + 1));
        if (thumb_h < thick * 2) thumb_h = thick * 2;
        if (thumb_h > track_h) thumb_h = track_h;
        int free = track_h - thumb_h;
        // vpos：贴顶=0，贴底=max；off 是距底回滚
        int vpos = maxoff_v - off;
        if (vpos < 0) vpos = 0;
        if (vpos > maxoff_v) vpos = maxoff_v;
        int toff = (maxoff_v > 0) ? (int)((double)free * vpos / maxoff_v) : 0;
        RECT thb = {vt.left + 1, vt.top + toff, vt.right - 1, vt.top + toff + thumb_h};
        sb.vthumb = thb;
        sb.track_v0 = vt.top;
        sb.track_vh = track_h;
        sb.thumb_vh = thumb_h;
        fill_r(thb, thumb);
    } else {
        sb.vtrack = sb.vthumb = RECT{};
    }
    if (sb.show_h) {
        RECT ht = {0, h - thick, w - corner, h};
        sb.htrack = ht;
        fill_r(ht, track);
        int track_w = ht.right - ht.left;
        int thumb_w = track_w;
        if (maxoff_h > 0)
            thumb_w = (int)((double)track_w * cols / (cols + maxoff_h));
        if (thumb_w < thick * 2) thumb_w = thick * 2;
        if (thumb_w > track_w) thumb_w = track_w;
        int free = track_w - thumb_w;
        if (col < 0) col = 0;
        if (col > maxoff_h) col = maxoff_h;
        int toff = (maxoff_h > 0) ? (int)((double)free * col / maxoff_h) : 0;
        RECT thb = {ht.left + toff, ht.top + 1, ht.left + toff + thumb_w, ht.bottom - 1};
        sb.hthumb = thb;
        sb.track_h0 = ht.left;
        sb.track_hw = track_w;
        sb.thumb_hw = thumb_w;
        fill_r(thb, thumb);
    } else {
        sb.htrack = sb.hthumb = RECT{};
    }
}

void term_scrollbars_sync(HWND hwnd) {
    // 旧系统滚动条路径已废弃；几何在 term_paint_scrollbars 里更新
    if (hwnd && IsWindowVisible(hwnd)) InvalidateRect(hwnd, nullptr, FALSE);
}

static int pt_in(const RECT& r, int x, int y) {
    return (x >= r.left && x < r.right && y >= r.top && y < r.bottom) ? 1 : 0;
}

bool term_sb_on_down(HWND hwnd, int x, int y) {
    TermSbGeom& sb = term_sb_geom(hwnd);
    if (sb.show_v && pt_in(sb.vtrack, x, y)) {
        if (hwnd != g_term) pane_grid_apply(hwnd);
        int rows = (hwnd != g_term) ? pane_view(hwnd)->grid_rows : g.term_rows;
        int cur = (hwnd != g_term) ? pane_view(hwnd)->off : g.scroll_off;
        if (pt_in(sb.vthumb, x, y)) {
            g_sb_drag = 1;
            g_sb_hwnd = hwnd;
            g_sb_grab = y - sb.vthumb.top;
            SetCapture(hwnd);
            InvalidateRect(hwnd, nullptr, FALSE);
            return true;
        }
        // 点轨道：翻页
        int page = rows > 1 ? rows - 1 : 1;
        term_scroll_by(y < sb.vthumb.top ? page : -page);
        (void)cur;
        return true;
    }
    if (sb.show_h && pt_in(sb.htrack, x, y)) {
        if (hwnd != g_term) pane_grid_apply(hwnd);
        if (pt_in(sb.hthumb, x, y)) {
            g_sb_drag = 2;
            g_sb_hwnd = hwnd;
            g_sb_grab = x - sb.hthumb.left;
            SetCapture(hwnd);
            InvalidateRect(hwnd, nullptr, FALSE);
            return true;
        }
        term_scroll_col_by(x < sb.hthumb.left ? -8 : 8);
        return true;
    }
    return false;
}

bool term_sb_on_move(HWND hwnd, int x, int y) {
    if (!g_sb_drag || g_sb_hwnd != hwnd) return false;
    TermSbGeom& sb = term_sb_geom(hwnd);
    if (hwnd != g_term) pane_grid_apply(hwnd);
    if (g_sb_drag == 1 && sb.show_v) {
        int free = sb.track_vh - sb.thumb_vh;
        if (free < 1) return true;
        int toff = y - g_sb_grab - sb.track_v0;
        if (toff < 0) toff = 0;
        if (toff > free) toff = free;
        int vpos = (int)((double)toff * sb.maxoff_v / free + 0.5);
        int want_off = sb.maxoff_v - vpos;
        int cur = (hwnd != g_term) ? pane_view(hwnd)->off : g.scroll_off;
        term_scroll_by(want_off - cur);
        return true;
    }
    if (g_sb_drag == 2 && sb.show_h) {
        int free = sb.track_hw - sb.thumb_hw;
        if (free < 1) return true;
        int toff = x - g_sb_grab - sb.track_h0;
        if (toff < 0) toff = 0;
        if (toff > free) toff = free;
        int col = (int)((double)toff * sb.maxoff_h / free + 0.5);
        int cur = (hwnd != g_term) ? pane_view(hwnd)->col_off : g.scroll_col;
        term_scroll_col_by(col - cur);
        return true;
    }
    return false;
}

void term_sb_on_up() {
    if (!g_sb_drag) return;
    HWND h = g_sb_hwnd;
    g_sb_drag = 0;
    g_sb_hwnd = nullptr;
    g_sb_grab = 0;
    if (h && GetCapture() == h) ReleaseCapture();
    if (h) InvalidateRect(h, nullptr, FALSE);
}

void term_scroll_by(int delta) {
    // S44：滚动作用在当前聚焦窗格；容器（单窗格）仍走 g.scroll_off
    HWND act = (g_panes > 1) ? term_active_pane() : g_term;
    int rows = (act != g_term) ? pane_view(act)->grid_rows : g.term_rows;
    int cur = (act != g_term) ? pane_view(act)->off : g.scroll_off;
    int total = (act != g_term) ? pane_view(act)->total : g.term_total_lines;
    int maxoff = total - rows;
    if (maxoff < 0) maxoff = 0;
    int off = cur + delta;
    if (off < 0) off = 0;
    if (off > maxoff) off = maxoff;
    if (act != g_term) {
        pane_view(act)->off = off;
    } else {
        g.scroll_off = off;   // /state 仍然报这个值，单窗格口径不变
    }
    // S91：只刷正在滚的那一格，避免四分屏+编码下拉整片闪
    if (act && IsWindowVisible(act)) {
        term_scrollbars_sync(act);
        InvalidateRect(act, nullptr, FALSE);
    }
    rebuild_state_json();
}

void term_scroll_col_by(int delta) {
    HWND act = (g_panes > 1) ? term_active_pane() : g_term;
    int cols = (act != g_term) ? pane_view(act)->grid_cols : g.term_cols;
    if (cols < 1) cols = 80;
    int cur = (act != g_term) ? pane_view(act)->col_off : g.scroll_col;
    int view_cols = (act != g_term) ? pane_view(act)->view_cols : g_term_view_cols;
    if (view_cols < 1) view_cols = cols;
    int maxoff = cols > view_cols ? cols - view_cols : 0;
    int off = cur + delta;
    if (off < 0) off = 0;
    if (off > maxoff) off = maxoff;
    if (act != g_term) pane_view(act)->col_off = off;
    else g.scroll_col = off;
    if (act && IsWindowVisible(act)) {
        term_scrollbars_sync(act);
        InvalidateRect(act, nullptr, FALSE);
    }
    rebuild_state_json();
}

/* 合并 /resize：单工作线程 + 最新 body，避免拖窗 CreateThread 风暴。 */
struct ResizeSlot {
    CRITICAL_SECTION cs{};
    HANDLE ev = nullptr;
    HANDLE th = nullptr;
    int idx = -1;
    char body[320]{};
    int pending = 0;
    int stop = 0;
    int inited = 0;
};
static ResizeSlot g_rz;

DWORD WINAPI resize_worker(LPVOID) {
    for (;;) {
        WaitForSingleObject(g_rz.ev, INFINITE);
        int idx = -1;
        char body[320];
        EnterCriticalSection(&g_rz.cs);
        if (g_rz.stop) {
            LeaveCriticalSection(&g_rz.cs);
            return 0;
        }
        if (!g_rz.pending) {
            LeaveCriticalSection(&g_rz.cs);
            continue;
        }
        idx = g_rz.idx;
        memcpy(body, g_rz.body, sizeof(body));
        g_rz.pending = 0;
        LeaveCriticalSection(&g_rz.cs);
        if (idx >= 0 && idx < kHostCount) http_post_json(kHosts[idx], L"/resize", body);
    }
}

static void enqueue_resize(int idx, const char* body) {
    if (!body || !body[0]) return;
    if (!g_rz.inited) {
        InitializeCriticalSection(&g_rz.cs);
        g_rz.ev = CreateEventW(nullptr, FALSE, FALSE, nullptr);
        g_rz.th = CreateThread(nullptr, 0, resize_worker, nullptr, 0, nullptr);
        g_rz.inited = 1;
    }
    EnterCriticalSection(&g_rz.cs);
    g_rz.idx = idx;
    snprintf(g_rz.body, sizeof(g_rz.body), "%s", body);
    g_rz.pending = 1;
    LeaveCriticalSection(&g_rz.cs);
    if (g_rz.ev) SetEvent(g_rz.ev);
}

/* 串口：每通道最多自动 stty 一次（绑通道）；同尺寸永不重发。resize 路径不发串口。 */
struct SerialSttyJob {
    int idx = 0;
    char board[80] = {0};
    int cols = 0;
    int rows = 0;
};

static CRITICAL_SECTION g_stty_cs;
static int g_stty_cs_ok = 0;
static std::set<std::string> g_stty_inflight;
static std::map<std::string, std::pair<int, int>> g_stty_done; /* board -> cols,rows */

static void stty_cs_ensure() {
    if (!g_stty_cs_ok) {
        InitializeCriticalSection(&g_stty_cs);
        g_stty_cs_ok = 1;
    }
}

static void stty_inflight_done(const std::string& board) {
    stty_cs_ensure();
    EnterCriticalSection(&g_stty_cs);
    g_stty_inflight.erase(board);
    LeaveCriticalSection(&g_stty_cs);
}

DWORD WINAPI serial_stty_thread(LPVOID param) {
    SerialSttyJob* j = static_cast<SerialSttyJob*>(param);
    if (!j || j->idx < 0 || j->idx >= kHostCount || !j->board[0]) {
        delete j;
        return 0;
    }
    std::string board(j->board);
    int cols = j->cols, rows = j->rows;
    std::wstring path = L"/agent/probe?board=" + to_wide(board);
    cJSON* root = nullptr;
    bool shell = false;
    if (fetch_json(kHosts[j->idx], path.c_str(), &root) && root) {
        cJSON* st = cJSON_GetObjectItemCaseSensitive(root, "state");
        if (cJSON_IsString(st) && st->valuestring && std::strcmp(st->valuestring, "shell") == 0)
            shell = true;
        cJSON_Delete(root);
    }
    if (shell) {
        char cmd[72];
        std::snprintf(cmd, sizeof(cmd), "stty cols %d rows %d\r", cols, rows);
        char body[512];
        std::snprintf(body, sizeof(body), "{\"board\":\"%s\",\"hex\":\"%s\"}", j->board,
                      bytes_to_hex(std::string(cmd)).c_str());
        http_post_json(kHosts[j->idx], L"/write", body);
        stty_cs_ensure();
        EnterCriticalSection(&g_stty_cs);
        g_stty_done[board] = {cols, rows};
        LeaveCriticalSection(&g_stty_cs);
    }
    stty_inflight_done(board);
    delete j;
    return 0;
}

/* 仅绑通道调用：shell 且尚未对同一 cols×rows 发过才发。 */
void term_serial_stty_on_bind(int cols, int rows) {
    if (g.cur_chan.empty() || g.host_sel < 0 || g.host_sel >= kHostCount) return;
    if (!chan_is_serial(g.cur_type) || !g.cur_online || !chan_device_online(g.cur_chan)) return;
    if (cols < 16) cols = 16;
    if (rows < 4) rows = 4;
    if (cols > 512) cols = 512;
    if (rows > 256) rows = 256;
    stty_cs_ensure();
    std::string board = to_utf8(g.cur_chan);
    EnterCriticalSection(&g_stty_cs);
    auto it = g_stty_done.find(board);
    if (it != g_stty_done.end() && it->second.first == cols && it->second.second == rows) {
        LeaveCriticalSection(&g_stty_cs);
        return;
    }
    if (g_stty_inflight.count(board)) {
        LeaveCriticalSection(&g_stty_cs);
        return;
    }
    g_stty_inflight.insert(board);
    LeaveCriticalSection(&g_stty_cs);

    SerialSttyJob* j = new SerialSttyJob();
    j->idx = g.host_sel;
    j->cols = cols;
    j->rows = rows;
    std::snprintf(j->board, sizeof(j->board), "%s", board.c_str());
    HANDLE th = CreateThread(nullptr, 0, serial_stty_thread, j, 0, nullptr);
    if (th) CloseHandle(th);
    else {
        delete j;
        stty_inflight_done(board);
    }
}

/* quiet=1：仅 SSH /resize。串口自动只走 term_serial_stty_on_bind；手动仍可 stty。 */
void term_sync_size_to_peer_ex(int cols, int rows, int quiet) {
    PaneScope ps(term_active_pane());
    if (cols < 1) cols = g.term_cols > 0 ? g.term_cols : 80;
    if (rows < 1) rows = g.term_rows > 0 ? g.term_rows : 24;
    if (cols < 16) cols = 16;
    if (rows < 4) rows = 4;
    if (cols > 512) cols = 512;
    if (rows > 256) rows = 256;
    if (g.cur_chan.empty()) {
        if (!quiet) {
            g.note = L"同步窗口大小：先选通道";
            update_status();
        }
        return;
    }
    if (!g.cur_online || !chan_device_online(g.cur_chan)) {
        if (!quiet) {
            g.note = L"同步窗口大小：通道离线";
            update_status();
        }
        return;
    }
    bool ssh = chan_is_ssh(g.cur_type);
    if (ssh) {
        char body[256];
        snprintf(body, sizeof(body), "{\"link\":\"%s\",\"cols\":%d,\"rows\":%d}",
                 to_utf8(g.cur_chan).c_str(), cols, rows);
        enqueue_resize(g.host_sel, body);
    } else if (!quiet) {
        char stty[64];
        snprintf(stty, sizeof(stty), "stty cols %d rows %d\r", cols, rows);
        term_send(std::string(stty), 0, L"stty cols/rows");
        stty_cs_ensure();
        EnterCriticalSection(&g_stty_cs);
        g_stty_done[to_utf8(g.cur_chan)] = {cols, rows};
        LeaveCriticalSection(&g_stty_cs);
    } else {
        return; /* 自动路径：串口不发 */
    }
    if (!quiet) {
        wchar_t note[96];
        std::swprintf(note, 96, L"已同步窗口大小 %d×%d 到对端", cols, rows);
        g.note = note;
        update_status();
        rebuild_state_json();
    }
}

void term_sync_size_to_peer(int cols, int rows) {
    term_sync_size_to_peer_ex(cols, rows, 0);
}

static std::wstring g_autosync_ch[4];
static int g_autosync_c[4] = {}, g_autosync_r[4] = {};
static ULONGLONG g_autosync_ms[4] = {};

void term_auto_sync_reset() {
    for (int i = 0; i < 4; ++i) {
        g_autosync_ch[i].clear();
        g_autosync_c[i] = 0;
        g_autosync_r[i] = 0;
        g_autosync_ms[i] = 0;
    }
}

/* 绑定/探通/激活：网页可能已改过唯一 PTY，尺寸缓存相同也要重发 /resize。 */
void term_auto_sync_force() {
    term_auto_sync_reset();
    term_maybe_auto_sync_all();
}

/* 整窗尺寸变化：只给 SSH 静默 /resize；串口绝不在此打字。 */
void term_maybe_auto_sync_all() {
    if (g.host_probe != 2) return;
    struct Slot {
        std::wstring ch, ty;
        int cols, rows;
        int online;
        HWND hwnd;
    };
    Slot slots[4]{};
    int n = 0;
    if (g_panes <= 1) {
        if (!g.cur_chan.empty() && g.cur_online && chan_device_online(g.cur_chan) &&
            chan_is_ssh(g.cur_type) &&
            g.term_cols >= 16 && g.term_rows >= 4) {
            slots[n++] = {g.cur_chan, g.cur_type, g.term_cols, g.term_rows, 1, g_term};
        }
    } else {
        for (int i = 0; i < g_panes && i < 4; ++i) {
            if (!g_pane[i] || !IsWindowVisible(g_pane[i])) continue;
            PaneView* pv = pane_view(g_pane[i]);
            std::wstring ch = (i == 0) ? g.cur_chan : pv->chan;
            std::wstring ty = (i == 0) ? g.cur_type : pv->type;
            int on = (i == 0) ? (g.cur_online && chan_device_online(g.cur_chan))
                              : ((pv->online && chan_device_online(pv->chan)) ? 1 : 0);
            int cols = pv->grid_cols > 0 ? pv->grid_cols : g.term_cols;
            int rows = pv->grid_rows > 0 ? pv->grid_rows : g.term_rows;
            if (ch.empty() || !on || !chan_is_ssh(ty) || cols < 16 || rows < 4) continue;
            slots[n++] = {ch, ty, cols, rows, on, g_pane[i]};
        }
    }
    ULONGLONG now = GetTickCount64();
    for (int i = 0; i < n; ++i) {
        if (slots[i].ch == g_autosync_ch[i] && slots[i].cols == g_autosync_c[i] &&
            slots[i].rows == g_autosync_r[i])
            continue;
        if (now - g_autosync_ms[i] < 400) continue;
        g_autosync_ch[i] = slots[i].ch;
        g_autosync_c[i] = slots[i].cols;
        g_autosync_r[i] = slots[i].rows;
        g_autosync_ms[i] = now;
        PaneScope ps(slots[i].hwnd);
        term_sync_size_to_peer_ex(slots[i].cols, slots[i].rows, 1);
    }
}

static std::wstring host_layout_section() {
    if (g.host_sel < 0 || g.host_sel >= kHostCount) return L"";
    wchar_t sec[96];
    std::swprintf(sec, 96, L"host.%s.%d", kHosts[g.host_sel].addr, kHosts[g.host_sel].port);
    return sec;
}

void host_layout_save() {
    std::wstring ini = prefs_path();
    std::wstring sec = host_layout_section();
    if (ini.empty() || sec.empty()) return;
    WritePrivateProfileStringW(sec.c_str(), L"panes", std::to_wstring(g_panes).c_str(), ini.c_str());
    WritePrivateProfileStringW(sec.c_str(), L"split_lr", g_split_lr ? L"1" : L"0", ini.c_str());
    WritePrivateProfileStringW(sec.c_str(), L"p0", g.cur_chan.c_str(), ini.c_str());
    for (int i = 1; i < 4; ++i) {
        wchar_t key[8];
        std::swprintf(key, 8, L"p%d", i);
        std::wstring ch;
        if (g_pane[i] && i < g_panes) ch = pane_view(g_pane[i])->chan;
        WritePrivateProfileStringW(sec.c_str(), key, ch.c_str(), ini.c_str());
    }
}

bool host_layout_restore() {
    // S104 BUG-E：PaneScope 内 g.cur_chan 是「当前窗格通道」而非主会话通道，
    // 此时若按 INI 的 p0 去 term_bind 会把窗格通道误当主通道改写，析构时再
    // 写回 PaneView 造成两个屏绑同一通道、日志串流。上下文交换期间一律不恢复布局。
    if (g_ctx_pane > 0) return false;
    if (g.host_probe != 2 || !g_chan_list_real) return false;
    std::wstring ini = prefs_path();
    std::wstring sec = host_layout_section();
    if (ini.empty() || sec.empty()) return false;
    wchar_t p[4][128] = {};
    GetPrivateProfileStringW(sec.c_str(), L"p0", L"", p[0], 128, ini.c_str());
    GetPrivateProfileStringW(sec.c_str(), L"p1", L"", p[1], 128, ini.c_str());
    GetPrivateProfileStringW(sec.c_str(), L"p2", L"", p[2], 128, ini.c_str());
    GetPrivateProfileStringW(sec.c_str(), L"p3", L"", p[3], 128, ini.c_str());
    if (!p[0][0] && !p[1][0] && !p[2][0] && !p[3][0]) return false;
    auto listed = [&](const wchar_t* nm) -> bool {
        if (!nm || !nm[0]) return false;
        auto cand = chan_name_list();
        for (size_t k = 0; k < cand.size(); ++k)
            if (cand[k] == nm) return true;
        return false;
    };
    bool changed = false;
    if (listed(p[0]) && g.cur_chan != p[0]) {
        int on = chan_online_of(p[0]) ? 1 : 0;
        if (term_bind(p[0], chan_type_of(p[0]), on)) changed = true;
    }
    if (g_panes > 1) {
        for (int i = 1; i < g_panes && i < 4; ++i) {
            if (!g_pane[i] || !p[i][0] || !listed(p[i])) continue;
            PaneView* v = pane_view(g_pane[i]);
            if (v->chan == p[i]) continue;
            if (pane_channel_owner(p[i], i) >= 0) continue;
            if (pane_set_chan(i, p[i])) {
                v->online = chan_online_of(p[i]);
                changed = true;
            }
        }
    }
    return changed;
}

void term_font_step(int d) {
    int pt = g.term_pt + d;
    if (pt < kPtMin) pt = kPtMin;
    if (pt > kPtMax) pt = kPtMax;
    if (pt == g.term_pt) return;
    g.term_pt = pt;
    // S91：字号改全局（[term] pt），切窗格不再按通道回弹
    std::wstring ini = prefs_path();
    if (!ini.empty()) {
        wchar_t b[16];
        std::swprintf(b, 16, L"%d", pt);
        WritePrivateProfileStringW(L"term", L"pt", b, ini.c_str());
    }
    g.note = L"正文字号：" + std::to_wstring(g.term_pt) + L" pt";
    term_invalidate();   // 字号变了，可见窗格都要按新度量重画
    update_status();
    rebuild_state_json();
}

// ===== S27：选区实现 =====
void term_sel_clear() {
    g_sel_active = 0;
    g_sel_pane = nullptr;
    g_sel_lines = 0;
    g_sel_chars = 0;
    g_sel_head.clear();
}

void term_sel_hit(int x, int y, int* line, int* col) {
    int rel = (y - g_grid_y0) / (g_grid_lh > 0 ? g_grid_lh : 1);
    if (rel < 0) rel = 0;
    int l = g_grid_first + rel;
    if (l > g.term_total_lines - 1) l = g.term_total_lines - 1;
    if (l < 0) l = 0;
    int cc = (x - g_grid_x0) / (g_grid_cw > 0 ? g_grid_cw : 1);
    if (cc < 0) cc = 0;
    if (g_grid_cols > 0 && cc > g_grid_cols) cc = g_grid_cols;
    *line = l;
    *col = cc;
}

// 线性：按阅读顺序取区间；块选：矩形
int term_sel_has(int line, int col) {
    if (!g_sel_active) return 0;
    if (g_sel_block) {
        int l1 = g_sel_al < g_sel_fl ? g_sel_al : g_sel_fl;
        int l2 = g_sel_al > g_sel_fl ? g_sel_al : g_sel_fl;
        int c1 = g_sel_ac < g_sel_fc ? g_sel_ac : g_sel_fc;
        int c2 = g_sel_ac > g_sel_fc ? g_sel_ac : g_sel_fc;
        return (line >= l1 && line <= l2 && col >= c1 && col < c2) ? 1 : 0;
    }
    int a_before = (g_sel_al < g_sel_fl) || (g_sel_al == g_sel_fl && g_sel_ac <= g_sel_fc);
    int l1, c1, l2, c2;
    if (a_before) { l1 = g_sel_al; c1 = g_sel_ac; l2 = g_sel_fl; c2 = g_sel_fc; }
    else { l1 = g_sel_fl; c1 = g_sel_fc; l2 = g_sel_al; c2 = g_sel_ac; }
    if (line < l1 || line > l2) return 0;
    if (l1 == l2) return (col >= c1 && col < c2) ? 1 : 0;
    if (line == l1) return col >= c1 ? 1 : 0;
    if (line == l2) return col < c2 ? 1 : 0;
    return 1;
}

// 按列取选区文本（跳过宽字符占位；行尾空格裁掉）
std::wstring term_sel_text() {
    if (!g_sel_active) return std::wstring();
    int cols = g_grid_cols > 0 ? g_grid_cols : 80;
    int rows = g_grid_rows > 0 ? g_grid_rows : 24;
    std::vector<TermLine> lines;
    term_build_lines(cols, rows, lines);
    int total = (int)lines.size();
    if (total <= 0) return std::wstring();

    int l1, c1, l2, c2;
    if (g_sel_block) {
        l1 = g_sel_al < g_sel_fl ? g_sel_al : g_sel_fl;
        l2 = g_sel_al > g_sel_fl ? g_sel_al : g_sel_fl;
        c1 = g_sel_ac < g_sel_fc ? g_sel_ac : g_sel_fc;
        c2 = g_sel_ac > g_sel_fc ? g_sel_ac : g_sel_fc;
    } else {
        int a_before = (g_sel_al < g_sel_fl) || (g_sel_al == g_sel_fl && g_sel_ac <= g_sel_fc);
        if (a_before) { l1 = g_sel_al; c1 = g_sel_ac; l2 = g_sel_fl; c2 = g_sel_fc; }
        else { l1 = g_sel_fl; c1 = g_sel_fc; l2 = g_sel_al; c2 = g_sel_ac; }
    }
    if (l1 < 0) l1 = 0;
    if (l2 > total - 1) l2 = total - 1;

    std::wstring out;
    for (int i = l1; i <= l2 && i < total; ++i) {
        int lc1 = (g_sel_block || i != l1) ? (g_sel_block ? c1 : 0) : c1;
        int lc2 = (g_sel_block || i != l2) ? (g_sel_block ? c2 : cols) : c2;
        if (lc1 < 0) lc1 = 0;
        std::wstring row;
        int col = 0;
        for (size_t q = 0; q < lines[(size_t)i].segs.size(); ++q) {
            const TermSeg& s = lines[(size_t)i].segs[q];
            for (size_t k = 0; k < s.s.size(); ++k) {
                wchar_t ch = s.s[k];
                int wc = wc_cols(ch);
                if (col >= lc1 && col < lc2) row.push_back(ch);
                col += wc;
            }
        }
        // 行尾空白不留（复制粘贴进终端时行尾空格会把提示符顶歪）
        while (!row.empty() && (row.back() == L' ' || row.back() == L'\t')) row.pop_back();
        if (!row.empty() || (!g_sel_block && i < l2)) {
            out += row;
            if (i < l2 || !g_sel_block) out += L"\r\n";
        }
    }
    while (!out.empty() && (out.back() == L'\r' || out.back() == L'\n')) out.pop_back();
    return out;
}

void term_sel_refresh_metrics() {
    SelPaneScope sps;
    std::wstring t = term_sel_text();
    int chars = 0;
    for (size_t i = 0; i < t.size(); ++i) {
        if (t[i] != L'\n' && t[i] != L'\r') ++chars;
    }
    // 行数按「选区覆盖的缓冲行数」算（单行选区也算 1 行，不能是 0）
    int l1, l2;
    if (g_sel_block) {
        l1 = g_sel_al < g_sel_fl ? g_sel_al : g_sel_fl;
        l2 = g_sel_al > g_sel_fl ? g_sel_al : g_sel_fl;
    } else {
        int a_before = (g_sel_al < g_sel_fl) || (g_sel_al == g_sel_fl && g_sel_ac <= g_sel_fc);
        l1 = a_before ? g_sel_al : g_sel_fl;
        l2 = a_before ? g_sel_fl : g_sel_al;
    }
    g_sel_lines = g_sel_active ? (l2 - l1 + 1) : 0;
    g_sel_chars = chars;
    g_sel_head = t.substr(0, 24);
}

// 复制全部：锁屏/被占用时剪贴板会直接失败，如实上报而不是装作成功
void term_copy_all(HWND hwnd) {
    SelPaneScope sps(hwnd);
    bool opened = false;
    for (int i = 0; i < 5 && !opened; ++i) {
        opened = OpenClipboard(hwnd) != 0;
        if (!opened) Sleep(20);
    }
    if (!opened) {
        g.copy_fail++;
        g.note = L"复制失败：剪贴板被占用（本机锁屏时系统会拒绝）";
        update_status();
        rebuild_state_json();
        return;
    }
    EmptyClipboard();
    size_t n = g.term_log.size();
    HGLOBAL hg = GlobalAlloc(GMEM_MOVEABLE, (n + 1) * sizeof(wchar_t));
    if (hg) {
        wchar_t* dst = (wchar_t*)GlobalLock(hg);
        if (dst) {
            memcpy(dst, g.term_log.c_str(), n * sizeof(wchar_t));
            dst[n] = 0;
            GlobalUnlock(hg);
            SetClipboardData(CF_UNICODETEXT, hg);
            g.copy_ok++;
            g.clip_ok = true;
            g.clip_len = (int)n;
            g.note = L"已复制终端缓冲 " + std::to_wstring((int)n) + L" 字";
        } else {
            GlobalFree(hg);
            g.copy_fail++;
            g.clip_ok = false;
            g.clip_len = 0;
            g.note = L"复制失败：GlobalLock 失败";
        }
    } else {
        g.copy_fail++;
        g.clip_ok = false;
        g.clip_len = 0;
        g.note = L"复制失败：内存不足";
    }
    CloseClipboard();
    update_status();
    rebuild_state_json();
}

// 只复制选区；无选区不回退到「复制全部」（用 CMD_VIEW_COPY_ALL）
void term_copy_selection(HWND hwnd) {
    if (!g_sel_active) {
        g_sel_copy_fail++;
        g.note = L"无选区：先拖选文本，或用「复制全部」";
        update_status();
        rebuild_state_json();
        return;
    }
    // 分屏：右键菜单投到主窗，必须进选区所属窗格再抽文本，否则会抄到屏1缓冲
    SelPaneScope sps(hwnd);
    std::wstring t = term_sel_text();
    if (t.empty()) {
        g_sel_copy_fail++;
        g.note = L"选区为空，未复制";
        update_status();
        rebuild_state_json();
        return;
    }
    bool opened = false;
    for (int i = 0; i < 5 && !opened; ++i) {
        opened = OpenClipboard(hwnd) != 0;
        if (!opened) Sleep(20);
    }
    if (!opened) {
        g_sel_copy_fail++;
        g.copy_fail++;
        g.note = L"复制选区失败：剪贴板被占用（本机锁屏时系统会拒绝）";
        update_status();
        rebuild_state_json();
        return;
    }
    EmptyClipboard();
    HGLOBAL hg = GlobalAlloc(GMEM_MOVEABLE, (t.size() + 1) * sizeof(wchar_t));
    bool ok = false;
    if (hg) {
        wchar_t* dst = (wchar_t*)GlobalLock(hg);
        if (dst) {
            memcpy(dst, t.c_str(), t.size() * sizeof(wchar_t));
            dst[t.size()] = 0;
            GlobalUnlock(hg);
            SetClipboardData(CF_UNICODETEXT, hg);
            ok = true;
        } else {
            GlobalFree(hg);
        }
    }
    CloseClipboard();
    if (ok) {
        g_sel_copy_ok++;
        g.copy_ok++;
        g.note = L"已复制选区 " + std::to_wstring(g_sel_chars) + L" 字 / " +
                 std::to_wstring(g_sel_lines) + L" 行";
    } else {
        g_sel_copy_fail++;
        g.copy_fail++;
        g.note = L"复制失败：内存或 GlobalLock 失败";
    }
    update_status();
    rebuild_state_json();
}

void term_paste(HWND hwnd) {
    // S104 BUG-E：读剪贴板与多行确认弹窗期间绝不能持有 PaneScope。
    // MessageBoxW 会开嵌套消息循环，期间若触发定时器/列表刷新等回调，会把
    // 「临时换进全局的窗格通道」当成主会话去 term_bind，PaneScope 析构时再把
    // 主通道写回窗格，导致屏 2 被改成屏 1 的通道、两块屏内容串在一起。
    // 菜单/右键粘贴必须落到当前聚焦的窗格，只在真正发送那一刻进入 PaneScope。
    HWND paste_pane = term_active_pane();
    if (!OpenClipboard(hwnd)) {
        g.copy_fail++;
        g.note = L"粘贴失败：剪贴板被占用（本机锁屏时系统会拒绝）";
        update_status();
        rebuild_state_json();
        return;
    }
    std::wstring text;
    HGLOBAL hg = GetClipboardData(CF_UNICODETEXT);
    if (hg) {
        const wchar_t* src = (const wchar_t*)GlobalLock(hg);
        if (src) {
            text = src;
            GlobalUnlock(hg);
        }
    }
    CloseClipboard();
    if (text.empty()) {
        g.note = L"粘贴：剪贴板里没有文本";
        update_status();
        rebuild_state_json();
        return;
    }
    // S90：多行粘贴保护。复制终端缓冲后直接粘贴，剪贴板里的换行会被远端
    // shell 逐行当成命令执行；先数行并让用户确认，默认「否」。
    int nl = 0;
    for (wchar_t c : text) {
        if (c == L'\n') nl++;
    }
    int lines = nl + 1;
    if (!text.empty() && (text.back() == L'\n' || text.back() == L'\r')) lines--;
    if (lines < 1) lines = 1;
    if (nl > 0) {
        std::wstring msg = L"剪贴板包含多行文本（" + std::to_wstring(lines) +
                           L" 行）。\n\n粘贴后远端会把这些行当作命令逐行执行。\n仍要粘贴吗？";
        HWND owner = g_main ? g_main : hwnd;
        if (MessageBoxW(owner, msg.c_str(), L"粘贴多行文本",
                        MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2) != IDYES) {
            g.note = L"已取消粘贴（多行文本，未发送）";
            update_status();
            rebuild_state_json();
            return;
        }
    }
    {
        PaneScope ps(paste_pane);
        term_send(to_utf8(text), 0, L"粘贴");
        g.paste_ok++;
        g.note = L"已粘贴 " + std::to_wstring((int)text.size()) + L" 字";
        update_status();
    }
    rebuild_state_json();
}

// 存盘：落在 exe 同目录，路径写进状态栏与 /state，方便核对
void term_save_buffer(HWND hwnd) {
    // S104 BUG-E：同名覆盖确认框同样不能在 PaneScope 内弹（嵌套消息循环
    // 会把临时换入的窗格上下文当成主会话，造成分屏通道/缓冲错配）。
    HWND save_pane = term_active_pane();
    int save_idx = (g_panes > 1) ? pane_index(save_pane) : -1;
    std::wstring chan = (save_idx > 0 && save_pane) ? pane_view(save_pane)->chan : g.cur_chan;
    wchar_t exe[MAX_PATH] = {0};
    GetModuleFileNameW(nullptr, exe, MAX_PATH);
    std::wstring dir = exe;
    size_t p = dir.find_last_of(L'\\');
    if (p != std::wstring::npos) dir.erase(p);
    std::wstring name = L"term-";
    name += chan.empty() ? L"unbound" : chan;
    name += L".txt";
    std::wstring path = dir + L"\\" + name;
    // S90：同名文件已存在时先问一句。以前是直接 _wfopen("wb") 覆盖，
    // 连按两次「保存终端缓冲」会把上一次的日志悄悄冲掉，连提示都没有。
    if (GetFileAttributesW(path.c_str()) != INVALID_FILE_ATTRIBUTES) {
        std::wstring msg = L"同名文件已存在：\n" + path + L"\n\n覆盖写入？（选「否」则取消本次保存）";
        HWND owner = g_main ? g_main : hwnd;
        if (MessageBoxW(owner, msg.c_str(), L"保存终端缓冲",
                        MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2) != IDYES) {
            g.note = L"已取消保存（同名文件保留）：" + name;
            update_status();
            rebuild_state_json();
            return;
        }
    }
    {
        PaneScope ps(save_pane);
        std::string utf8 = to_utf8(g.term_log);
        FILE* fp = _wfopen(path.c_str(), L"wb");
        if (!fp) {
            g.note = L"保存失败：无法写入 " + path;
        } else {
            fwrite(utf8.data(), 1, utf8.size(), fp);
            fclose(fp);
            g.save_ok++;
            g.save_path = path;
            g.note = L"已保存 " + std::to_wstring((int)utf8.size()) + L" 字节 → " + path;
        }
    }
    update_status();
    rebuild_state_json();
    (void)hwnd;
}

// 终端右键：一级常用（复制/粘贴/清屏/重连/stty），其余进二级（见 show_term_menu）
void term_popup_menu(HWND hwnd) {
    // 菜单 owner 用主窗：这样 TrackPopupMenu 的 WM_COMMAND 直接落到主窗，与工具栏同一条路径
    // S77：右键哪个窗格就把它设为焦点屏，发送/上传按该窗格通道预选。
    if (g_panes > 1 && hwnd) g_pane_focus = hwnd;
    POINT pt{};
    GetCursorPos(&pt);
    show_term_menu(g_main ? g_main : hwnd, pt);
}

