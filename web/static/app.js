/* SSH Bridge v5 Web 外壳：顶栏/侧栏/路由/全局状态刷新。 */
(function () {
  "use strict";
  var SB = window.SB, S = SB.state, t = SB.t, el = SB.el, $ = SB.$;

  function channelOf(name) {
    var bs = (S.status && S.status.bridges) || [];
    for (var i = 0; i < bs.length; i++) if (bs[i].name === name) return bs[i];
    return null;
  }
  function probeOf(name) {
    var st = S.agentState && (S.agentState.channels || S.agentState.bridges || S.agentState);
    if (Array.isArray(st)) {
      for (var i = 0; i < st.length; i++) if (st[i].name === name || st[i].board === name) return st[i];
    } else if (st && typeof st === "object") {
      if (st[name]) return st[name];
      if (st.channels && st.channels[name]) return st.channels[name];
    }
    return null;
  }
  function normalizeChannelList(bridges) { return bridges || []; }

  function lockTtlText(ms) { return t("locks_remaining") + " " + SB.fmtMs(ms || 0); }
  function updateLockTTLs() {
    document.querySelectorAll("[data-lock-ttl]").forEach(function (n) {
      var name = n.getAttribute("data-board"), sid = n.getAttribute("data-sid");
      var ch = channelOf(name), lk = ch && ch.agent_lock;
      if (lk && lk.session_id === sid) {
        if (n.classList.contains("lock-ttl")) n.textContent = lockTtlText(lk.expires_in_ms);
        else n.textContent = t("lock") + " " + Math.max(0, Math.round((lk.expires_in_ms || 0) / 1000)) + "s";
      }
    });
  }
  function agentHeaders() { var h = {}; if (S.sid) h["X-Agent-Session"] = S.sid; return h; }
  function withSid(body) { if (S.sid) body.session_id = S.sid; return body; }
  function isDrawerMode() { return window.innerWidth <= 800 || window.innerHeight <= 480; }
  function openChannelConfig(name) {
    // dashboard.js 常驻加载，配置弹窗不依赖控制台 DOM；任意页面都直接打开目标通道配置，不跳页。
    if (SB.Dash && SB.Dash.openChannelConfig) {
      SB.Dash.openChannelConfig(name);
      return;
    }
    S.current = name;
    localStorage.setItem("sb_board", name || "");
    location.href = "/?board=" + encodeURIComponent(name) + "&open=config";
  }
  function reconnectChannelFromMenu(name, isLink) {
    var body = withSid(isLink ? { link: name } : { board: name });
    SB.api("/reconnect", { method: "POST", body: body, headers: agentHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(t("reconnect_done")); refreshStatus(); } else SB.toast(SB.jerr(r));
    });
  }
  function toggleSerialFromMenu(name, closing) {
    var path = closing ? "/serial/close" : "/serial/open";
    SB.api(path, { method: "POST", body: withSid({ board: name }), headers: agentHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(closing ? t("close_serial_done") : t("open_serial_done")); refreshStatus(); }
      else SB.toast(SB.jerr(r));
    });
  }
  function sendBreakFromMenu(name) {
    SB.api("/serial/break", { method: "POST", body: withSid({ board: name }), headers: agentHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(t("break_sent")); refreshStatus(); } else SB.toast(SB.jerr(r));
    });
  }
  function deleteChannelFromMenu(name, isLink) {
    SB.modalConfirm(t("confirm_title"), t("confirm_delete_channel", { name: name }), function () {
      return SB.api("/boards", { method: "POST", body: { op: "delete", name: name, type: isLink ? "ssh" : "board" } }).then(function (r) {
        if (r.status !== 200) { SB.toast(SB.jerr(r)); return; }
        SB.toast(t("channel_deleted"));
        var wasCurrent = S.current === name;
        if (wasCurrent) { S.current = null; localStorage.removeItem("sb_board"); }
        return refreshStatus().then(function () {
          if (wasCurrent && document.body.dataset.page === "dashboard" && SB.Dash) {
            if (window.history && history.replaceState) history.replaceState(null, "", "/");
            if (SB.Dash.selectChannel) SB.Dash.selectChannel(null);
            renderPage();
          }
        });
      });
    }, { danger: true, okText: t("delete") });
  }
  function unlockChannelFromMenu(name, lk, isLink) {
    SB.modalConfirm(t("confirm_title"), t("unlock_confirm"), function () {
      var body = isLink ? { link: name, session_id: lk.session_id } : { board: name, session_id: lk.session_id };
      return SB.api("/unlock", { method: "POST", body: body, headers: { "X-Agent-Session": lk.session_id } }).then(function (r) {
        if (r.status === 200) { SB.toast(t("unlocked")); refreshStatus(); } else SB.toast(SB.jerr(r));
      });
    });
  }
  var ctxSubEl = null, ctxSubTimer = null, ctxSubBtn = null;
  function ctxSubmenuBox() {
    if (!ctxSubEl) {
      ctxSubEl = el("div", { id: "ctx-submenu", class: "ctx-menu ctx-submenu hidden", role: "menu" });
      ctxSubEl.addEventListener("mouseenter", cancelCtxSubHide);
      ctxSubEl.addEventListener("mouseleave", scheduleCtxSubHide);
      document.body.appendChild(ctxSubEl);
    }
    return ctxSubEl;
  }
  function closeCtxMenus() {
    cancelCtxSubHide();
    hideCtxSub();
    var cm = $("ctx-menu"); if (cm) cm.classList.add("hidden");
  }
  function cancelCtxSubHide() { if (ctxSubTimer) { clearTimeout(ctxSubTimer); ctxSubTimer = null; } }
  function scheduleCtxSubHide() {
    cancelCtxSubHide();
    ctxSubTimer = setTimeout(function () { hideCtxSub(); }, 180);
  }
  function hideCtxSub() {
    if (ctxSubBtn) { ctxSubBtn.setAttribute("aria-expanded", "false"); ctxSubBtn = null; }
    if (ctxSubEl) ctxSubEl.classList.add("hidden");
  }
  function openCtxSub(btn, builder) {
    var sub = ctxSubmenuBox();
    cancelCtxSubHide();
    if (ctxSubBtn && ctxSubBtn !== btn) ctxSubBtn.setAttribute("aria-expanded", "false");
    ctxSubBtn = btn;
    btn.setAttribute("aria-expanded", "true");
    SB.clear(sub);
    builder(sub);
    sub.classList.remove("hidden");
    sub.scrollTop = 0;
    var br = btn.getBoundingClientRect(), sw = sub.offsetWidth || 224, sh = sub.offsetHeight || 0;
    var left = br.right + 2;
    if (left + sw > window.innerWidth - 6) left = Math.max(6, br.left - sw - 2);
    var top = Math.min(Math.max(6, br.top - 4), Math.max(6, window.innerHeight - sh - 6));
    sub.style.left = left + "px";
    sub.style.top = top + "px";
  }
  function ctxAdd(cm, label, fn, opts) {
    opts = (opts && typeof opts === "object") ? opts : { danger: !!opts };
    var hasCheck = opts.checked !== undefined;
    var hasSub = typeof opts.submenu === "function";
    var b = el("button", {
      class: "ctx-item" + (opts.danger ? " danger" : "") + (hasCheck && opts.checked ? " checked" : "") + (hasSub ? " has-sub" : ""),
      type: "button", role: hasCheck ? "menuitemcheckbox" : "menuitem",
      "aria-checked": hasCheck ? String(!!opts.checked) : null,
      "aria-haspopup": hasSub ? "menu" : null,
      "aria-expanded": hasSub ? "false" : null,
      disabled: !!opts.disabled, title: opts.title || null
    }, [
      hasCheck ? el("span", { class: "ctx-tick", text: opts.checked ? "✓" : "", "aria-hidden": "true" }) : null,
      el("span", { class: "ctx-label", text: label }),
      hasSub ? el("span", { class: "ctx-arrow", text: "▸", "aria-hidden": "true" }) : null
    ]);
    if (hasSub) {
      b.addEventListener("mouseenter", function () { if (!opts.disabled) openCtxSub(b, opts.submenu); });
      if (!opts.disabled) b.addEventListener("click", function (ev) {
        ev.stopPropagation();
        if (b.getAttribute("aria-expanded") === "true") {
          // 鼠标/触控在悬停展开后点击父项应保持子菜单打开，避免“移上去已展开、一点又关掉”；
          // 仅键盘 Enter/Space（detail=0）在已展开时执行收起切换。
          if (ev.detail === 0) hideCtxSub();
        } else openCtxSub(b, opts.submenu);
      });
    } else {
      // 只有主菜单里的普通项在悬停时才收起已展开的子菜单；子菜单内部自己的项不能触发收起，
      // 否则鼠标进入子菜单后 ctxSubBtn 仍指向父项，180ms 后会把当前子菜单自己隐藏。
      if (cm.id === "ctx-menu") b.addEventListener("mouseenter", function () { if (ctxSubBtn) scheduleCtxSubHide(); });
      if (!opts.disabled) b.addEventListener("click", function (ev) { ev.stopPropagation(); closeCtxMenus(); fn(); });
    }
    cm.appendChild(b); return b;
  }
  function ctxSep(cm) { cm.appendChild(el("div", { class: "ctx-sep", role: "separator" })); }
  function ctxGroup(cm, label) { cm.appendChild(el("div", { class: "ctx-group", role: "presentation", text: label })); }
  function ctxHint(cm, text) { cm.appendChild(el("div", { class: "ctx-hint", text: text })); }
  function ctxShow(cm, px, py) {
    hideCtxSub();
    cm.classList.remove("hidden");
    cm.scrollTop = 0;
    var w = cm.offsetWidth || 224, h = cm.offsetHeight || 0;
    cm.style.left = Math.min(Math.max(6, px), Math.max(6, window.innerWidth - w - 6)) + "px";
    cm.style.top = Math.min(Math.max(6, py), Math.max(6, window.innerHeight - h - 6)) + "px";
    var first = cm.querySelector(".ctx-item:not([disabled])"); if (first) first.focus();
  }
  function openMenu(cm, builder, px, py) {
    var pmWrap = $("pages-menu-wrap"); if (pmWrap && pmWrap.open) pmWrap.open = false;
    closeCtxMenus();
    cm.onmouseenter = cancelCtxSubHide;
    cm.onmouseleave = scheduleCtxSubHide;
    SB.clear(cm);
    builder(cm);
    ctxShow(cm, px, py);
  }
  SB.ctxMenu = { open: openMenu, add: ctxAdd, sep: ctxSep, group: ctxGroup, hint: ctxHint, show: ctxShow, close: closeCtxMenus };
  function reloadConfigFromMenu() {
    SB.modalConfirm(t("confirm_title"), t("reload_confirm"), function () {
      SB.toast(t("reloading"));
      return SB.api("/reload", { method: "POST" }).then(function (r) {
        if (r.status !== 200) { SB.toast(t("reload_failed") + ": " + SB.jerr(r)); return; }
        SB.toast(t("reload_done"));
        return refreshStatus().then(function () {
          if (document.body.dataset.page !== "dashboard") renderPage();
        });
      });
    });
  }
  function refreshChannelListFromMenu() {
    refreshStatus();
    if (document.body.dataset.page === "dashboard") loadAgentState();
  }
  function batchSerialFromMenu(closing) {
    var bs = ((S.status && S.status.bridges) || []).filter(function (b) { return !(b.channel_type === "link" || b.type === "ssh"); });
    if (!bs.length) { SB.toast(t("ctx_batch_none")); return; }
    var path = closing ? "/serial/close" : "/serial/open", done = 0;
    var chain = Promise.resolve();
    bs.forEach(function (b) {
      chain = chain.then(function () {
        return SB.api(path, { method: "POST", body: withSid({ board: b.name }), headers: agentHeaders() }).then(function (r) {
          if (r.status === 200) done++;
        });
      });
    });
    chain.then(function () { SB.toast(t("ctx_selected_batch_done", { n: done })); refreshStatus(); });
  }
  function setChannelEnabledFromMenu(name, isLink, val) {
    SB.api("/boards", { method: "POST", body: { op: "enable", name: name, type: isLink ? "ssh" : "board", enabled: val } }).then(function (r) {
      if (r.status !== 200) { SB.toast(SB.jerr(r)); return; }
      SB.toast(val ? t("ch_enabled_done") : t("ch_disabled_done"));
      refreshStatus();
      loadAgentState();
    });
  }
  function toggleTimestampFromMenu(name, isLink, ch) {
    var body = isLink ? { link: name, timestamp: !ch.timestamp, persist: true } : { board: name, timestamp: !ch.timestamp, persist: true };
    SB.api("/channel/configure", { method: "POST", body: withSid(body), headers: agentHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(t("saved")); refreshStatus(); } else SB.toast(SB.jerr(r));
    });
  }
  function toggleDiskLogFromMenu(name, isLink, ch) {
    var want = !ch.log_disk_active;
    var body = isLink ? { link: name, enabled: want } : { board: name, enabled: want };
    SB.api("/log/disk", { method: "POST", body: withSid(body), headers: agentHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(want ? t("enabled") : t("disabled")); refreshStatus(); } else SB.toast(SB.jerr(r));
    });
  }
  var lineState = {};
  function flipSerialLineFromMenu(name, line) {
    var cached = lineState[name] && lineState[name][line];
    var apply = function (cur) {
      var next = !cur;
      SB.api("/serial/lines", { method: "POST", body: withSid({ board: name, [line]: next }), headers: agentHeaders() }).then(function (r) {
        if (r.status !== 200) { SB.toast(t("ctx_line_failed") + ": " + SB.jerr(r)); return; }
        lineState[name] = lineState[name] || {};
        lineState[name][line] = next;
        SB.toast(t("ctx_line_set", { line: line.toUpperCase(), state: next ? t("ctx_line_high") : t("ctx_line_low") }));
        refreshStatus();
      });
    };
    if (cached !== undefined) { apply(cached); return; }
    SB.api("/boards?name=" + encodeURIComponent(name)).then(function (r) {
      var cur = !(r.status === 200 && r.data && r.data[line] === false);
      apply(cur);
    });
  }
  function copySshCommandFromMenu(name, isLink, ch) {
    var copy = function (user, port, host) {
      var cmd = "ssh -p " + port + " " + user + "@" + host;
      SB.copyText(cmd, t("ctx_ssh_copied") + " · " + cmd);
    };
    if (isLink) {
      copy(ch.target_username || "root", ch.target_port || 22, ch.target_host || "127.0.0.1");
      return;
    }
    SB.api("/config/full").then(function (r) {
      var inbound = (r.status === 200 && r.data && r.data.inbound_ssh) || {};
      if (!inbound.enable) { SB.toast(t("ctx_ssh_disabled"), 3600); return; }
      copy(name, inbound.port || 39222, location.hostname || "127.0.0.1");
    });
  }
  function openSidebarMenu(px, py) {
    var cm = $("ctx-menu"); if (!cm) return;
    openMenu(cm, function (m) {
      ctxHint(m, t("side_menu_title"));
      ctxAdd(m, t("ctx_refresh_list"), refreshChannelListFromMenu);
      ctxAdd(m, t("side_sub_batch"), null, { submenu: function (s) {
        ctxAdd(s, t("ctx_batch_open_serial"), function () { batchSerialFromMenu(false); });
        ctxAdd(s, t("ctx_batch_close_serial"), function () { batchSerialFromMenu(true); });
      } });
      ctxAdd(m, t("side_sub_add"), null, { submenu: function (s) {
        ctxAdd(s, t("ctx_add_serial"), function () { if (SB.Dash) SB.Dash.openAddChannelModal({ type: "board" }); });
        ctxAdd(s, t("ctx_add_ssh"), function () { if (SB.Dash) SB.Dash.openAddChannelModal({ type: "ssh" }); });
      } });
      ctxSep(m);
      ctxAdd(m, t("ctx_reload_config"), reloadConfigFromMenu);
      ctxAdd(m, t("ctx_global_config"), function () { location.href = "/config"; });
      ctxSep(m);
      var collapsed = document.body.classList.contains("side-collapsed");
      ctxAdd(m, collapsed ? t("expand_side") : t("collapse_side"), toggleSidebarCollapse);
      ctxAdd(m, t("ctx_reload"), function () { location.reload(); });
    }, px, py);
  }
  function openChannelMenu(name, px, py) {
    var cm = $("ctx-menu"); if (!cm) return;
    var ch = channelOf(name); if (!ch) return;
    var isLink = ch.channel_type === "link" || ch.type === "ssh";
    openMenu(cm, function (m) {
      ctxHint(m, name + " · " + (isLink ? "SSH Link" : t("serial")));
      ctxAdd(m, t("ch_open_session"), function () { onChannelPick(name); });
      ctxAdd(m, t("ch_edit_channel"), function () { openChannelConfig(name); });
      ctxAdd(m, t("reconnect"), function () { reconnectChannelFromMenu(name, isLink); });
      ctxAdd(m, t("ctx_copy_ssh"), function () { copySshCommandFromMenu(name, isLink, ch); });
      ctxSep(m);
      ctxAdd(m, t("ctx_sub_channel"), null, { submenu: function (s) {
        ctxAdd(s, t("ctx_enable_channel"), function () { setChannelEnabledFromMenu(name, isLink, true); });
        ctxAdd(s, t("ctx_disable_channel"), function () { setChannelEnabledFromMenu(name, isLink, false); });
        ctxSep(s);
        ctxAdd(s, t("ctx_toggle_ts"), function () { toggleTimestampFromMenu(name, isLink, ch); }, { checked: !!ch.timestamp });
        ctxAdd(s, t("ctx_toggle_disk"), function () { toggleDiskLogFromMenu(name, isLink, ch); }, { checked: !!ch.log_disk_active });
      } });
      if (!isLink) {
        ctxAdd(m, t("ctx_sub_serial"), null, { submenu: function (s) {
          ctxAdd(s, ch.want_open ? t("ch_close_serial") : t("ch_open_serial"), function () { toggleSerialFromMenu(name, !!ch.want_open); });
          ctxAdd(s, t("ctx_flip_dtr"), function () { flipSerialLineFromMenu(name, "dtr"); });
          ctxAdd(s, t("ctx_flip_rts"), function () { flipSerialLineFromMenu(name, "rts"); });
          ctxAdd(s, t("send_break"), function () { sendBreakFromMenu(name); });
        } });
      }
      ctxAdd(m, t("ctx_sub_log"), null, { submenu: function (s) {
        ctxAdd(s, t("ch_download_log"), function () {
          var q = (isLink ? "link=" : "board=") + encodeURIComponent(name);
          SB.downloadAuth("/log/download?" + q + "&view=1", name + "-view.log");
        });
        ctxAdd(s, t("ctx_download_raw"), function () {
          var q = (isLink ? "link=" : "board=") + encodeURIComponent(name);
          SB.downloadAuth("/log/download?" + q + "&raw=1", name + "-raw.log");
        });
        ctxSep(s);
        ctxAdd(s, t("ctx_open_tftp"), function () { location.href = "/tftp"; });
        ctxAdd(s, t("ctx_open_share"), function () { location.href = "/share"; });
      } });
      ctxAdd(m, t("ctx_sub_more"), null, { submenu: function (s) {
        if (ch.agent_lock) {
          ctxGroup(s, t("ctx_group_lock"));
          ctxAdd(s, t("unlock"), function () { unlockChannelFromMenu(name, ch.agent_lock, isLink); });
          ctxSep(s);
        }
        ctxAdd(s, t("ch_delete"), function () { deleteChannelFromMenu(name, isLink); }, { danger: true });
      } });
    }, px, py);
  }
  function renderChannelItem(ch) {
    var locked = ch.agent_lock;
    var online = !!ch.connected;
    var isLink = ch.channel_type === "link" || ch.type === "ssh";
    var sub = isLink ? ((ch.target_username ? ch.target_username + "@" : "") + (ch.target_host || "") + (ch.target_port ? ":" + ch.target_port : "")) : (ch.device || "");
    var dotClass = online ? "ok" : "err";
    var menuBtn = el("button", {
      class: "ch-menu-btn", type: "button", text: "⋯", title: t("ch_menu") + " · " + ch.name,
      "aria-label": t("ch_menu") + " · " + ch.name, "aria-haspopup": "menu",
      onclick: function (ev) {
        ev.stopPropagation();
        var r = menuBtn.getBoundingClientRect();
        openChannelMenu(ch.name, r.left, r.bottom + 4);
      }
    });
    var main = el("button", {
      class: "ch-item" + (S.current === ch.name ? " active" : ""), title: ch.name,
      onclick: function () { onChannelPick(ch.name); }
    }, [
      el("span", { class: "ch-dot " + dotClass, title: online ? t("online") : t("offline") }),
      el("span", { class: "ch-main" }, [
        el("span", { class: "ch-name", text: ch.name }),
        el("span", { class: "ch-sub", text: sub || (isLink ? "SSH" : "") }),
        el("span", { class: "ch-badges" }, [
          SB.badge(isLink ? "SSH" : "SER", isLink ? "warn" : "info"),
          S.current === ch.name ? SB.badge(t("bound_current"), "ok") : null,
          online ? null : SB.badge(t("offline"), "err"),
          locked ? el("span", { class: "badge warn", "data-lock-ttl": "1", "data-board": ch.name, "data-sid": locked.session_id || "", title: (locked.agent_host || "") + " " + (locked.session_id || "") }, [
            t("lock") + " " + Math.max(0, Math.round((locked.expires_in_ms || 0) / 1000)) + "s"
          ]) : null
        ])
      ])
    ]);
    return el("div", {
      class: "ch-row" + (S.current === ch.name ? " active" : ""),
      oncontextmenu: function (ev) { ev.preventDefault(); openChannelMenu(ch.name, ev.clientX, ev.clientY); }
    }, [main, menuBtn]);
  }
  function onChannelPick(name) {
    if (document.body.dataset.page === "dashboard") {
      if (SB.Dash && SB.Dash.selectChannel) SB.Dash.selectChannel(name);
    } else {
      S.current = name;
      localStorage.setItem("sb_board", name || "");
      location.href = "/?board=" + encodeURIComponent(name);
    }
    if (isDrawerMode()) closeDrawer();
  }
  function renderChannelList() {
    var list = $("channel-list"); if (!list) return;
    var q = ($("ch-search") && $("ch-search").value || "").trim().toLowerCase();
    var bs = normalizeChannelList((S.status && S.status.bridges) || []).filter(function (b) {
      return !q || b.name.toLowerCase().indexOf(q) >= 0 || String(b.device || "").toLowerCase().indexOf(q) >= 0 || String(b.target_host || "").toLowerCase().indexOf(q) >= 0;
    });
    var sig = JSON.stringify([S.ui ? S.ui.lang : "", S.current || "", q, bs.map(function (b) {
      var lk = b.agent_lock || {};
      return [b.name, b.channel_type || b.type || "", b.connected ? 1 : 0, b.device || "", b.target_username || "", b.target_host || "", b.target_port || "",
        lk.session_id || "", lk.agent_host || ""];
    })]);
    if (list.dataset.sig === sig) { updateLockTTLs(); return; }
    list.dataset.sig = sig;
    SB.clear(list);
    var serials = bs.filter(function (b) { return !(b.channel_type === "link" || b.type === "ssh"); });
    var links = bs.filter(function (b) { return b.channel_type === "link" || b.type === "ssh"; });
    if (!bs.length) {
      list.appendChild(el("div", { class: "muted pad", text: S.status ? t("no_channels") : t("loading") }));
    }
    if (serials.length) {
      list.appendChild(el("div", { class: "group-label", text: t("serial_group") + " (" + serials.length + ")" }));
      serials.forEach(function (b) { list.appendChild(renderChannelItem(b)); });
    }
    if (links.length) {
      list.appendChild(el("div", { class: "group-label", text: t("ssh_group") + " (" + links.length + ")" }));
      links.forEach(function (b) { list.appendChild(renderChannelItem(b)); });
    }
  }
  function renderLockPanel() {
    var lp = $("lock-panel"); if (!lp) return;
    var locked = ((S.status && S.status.bridges) || []).filter(function (b) { return b.agent_lock; });
    var sig = JSON.stringify([S.ui ? S.ui.lang : "", locked.map(function (b) {
      var lk = b.agent_lock || {}; return [b.name, lk.agent_host || "", lk.session_id || ""];
    })]);
    if (lp.dataset.sig === sig && lp.children.length) { updateLockTTLs(); return; }
    lp.dataset.sig = sig;
    SB.clear(lp);
    if (!locked.length) { lp.appendChild(el("div", { class: "muted pad", text: t("no_lock") })); return; }
    locked.forEach(function (b) {
      var lk = b.agent_lock;
      lp.appendChild(el("div", { class: "lock-item" }, [
        el("div", { class: "lock-info" }, [
          el("div", { class: "lock-name", text: b.name }),
          el("div", { class: "muted", text: (lk.agent_host || "unknown") + " · " + (lk.session_id || "") }),
          el("div", { class: "lock-ttl", "data-lock-ttl": "1", "data-board": b.name, "data-sid": lk.session_id || "", text: lockTtlText(lk.expires_in_ms || 0) })
        ]),
        el("button", {
          class: "btn small", text: t("unlock"), onclick: function () {
            SB.modalConfirm(t("confirm_title"), t("unlock_confirm"), function () {
              var ch = channelOf(b.name);
              var isLink = ch && (ch.channel_type === "link" || ch.type === "ssh");
              var body = isLink ? { link: b.name, session_id: lk.session_id } : { board: b.name, session_id: lk.session_id };
              return SB.api("/unlock", { method: "POST", body: body, headers: { "X-Agent-Session": lk.session_id } }).then(function (r) {
                if (r.status === 200) { SB.toast(t("unlocked")); refreshStatus(); }
                else SB.toast(SB.jerr(r));
              });
            });
          }
        })
      ]));
    });
  }
  function renderChannelQuick() {
    var cq = $("channel-quick"); if (!cq) return;
    var bs = (S.status && S.status.bridges) || [];
    var sig = JSON.stringify([S.ui ? S.ui.lang : "", S.current || "", bs.map(function (b) { return b.name; })]);
    if (cq.dataset.sig === sig && cq.children.length) { cq.value = S.current || ""; return; }
    cq.dataset.sig = sig;
    var cur = S.current;
    SB.clear(cq);
    cq.appendChild(el("option", { value: "", text: t("current_channel") }));
    bs.forEach(function (b) { cq.appendChild(el("option", { value: b.name, text: b.name })); });
    cq.value = cur || "";
  }
  function refreshStatus() {
    return SB.api("/status").then(function (r) {
      if (r.status !== 200 || !r.data) { SB.setConn(false); return null; }
      SB.setConn(true);
      S.status = r.data;
      renderChannelList(); renderLockPanel(); renderChannelQuick(); updateLockTTLs();
      if (S.current && !channelOf(S.current)) { S.current = null; }
      if (document.body.dataset.page === "dashboard" && SB.Dash && SB.Dash.onStatus) SB.Dash.onStatus();
      return r.data;
    }).catch(function () { SB.setConn(false); return null; });
  }

  function buildSidebarControls() {
    var box = $("sidebar-controls"); if (!box) return;
    SB.clear(box);
    var search = SB.input("", { placeholder: t("search_channels"), attrs: { id: "ch-search", "aria-label": t("search_channels") } });
    search.addEventListener("input", SB.debounce(renderChannelList, 100));
    var addBtn = el("button", { class: "btn small primary", text: t("add_channel"), title: t("add_channel"), onclick: function () { if (SB.Dash) SB.Dash.openAddChannelModal(); } });
    var scanBtn = el("button", { class: "btn small", text: t("scan_serial"), title: t("scan_serial"), onclick: function () { if (SB.Dash) SB.Dash.openScanSerial(); } });
    var refBtn = el("button", { class: "icon-btn small", text: "↻", title: t("refresh"), "aria-label": t("refresh"), onclick: function () { refreshStatus(); if (SB.Dash && document.body.dataset.page === "dashboard" && SB.Dash.clearDone) SB.Dash.clearDone(); } });
    box.appendChild(el("div", { class: "side-search" }, [search]));
    box.appendChild(el("div", { class: "side-btns" }, [addBtn, scanBtn, refBtn]));
  }
  function openDrawer() { document.body.classList.add("drawer-open"); var mk = $("sidebar-mask"); if (mk) mk.hidden = false; syncCollapseBtn(); }
  function closeDrawer() { document.body.classList.remove("drawer-open"); var mk = $("sidebar-mask"); if (mk) mk.hidden = true; syncCollapseBtn(); }
  function syncCollapseBtn() {
    var b = $("btn-collapse"); if (!b) return;
    var drawer = document.body.classList.contains("drawer-open");
    if (drawer && isDrawerMode()) {
      b.title = t("close_side"); b.setAttribute("aria-label", b.title);
      return;
    }
    var collapsed = document.body.classList.contains("side-collapsed");
    var key = collapsed ? "expand_side" : "collapse_side";
    b.setAttribute("data-title-i18n", key);
    b.title = t(key); b.setAttribute("aria-label", b.title);
  }
  function toggleSidebarCollapse() {
    if (isDrawerMode() && document.body.classList.contains("drawer-open")) { closeDrawer(); syncCollapseBtn(); return; }
    document.body.classList.toggle("side-collapsed");
    localStorage.setItem("sb_side_collapsed_v2", document.body.classList.contains("side-collapsed") ? "1" : "0");
    syncCollapseBtn();
  }

  function inputEditable(inp) { return !inp.disabled && !inp.readOnly; }
  function insertInputText(inp, text) {
    if (!text) return;
    var start = inp.selectionStart, end = inp.selectionEnd;
    if (start == null || end == null) { inp.value += text; }
    else {
      inp.value = inp.value.slice(0, start) + text + inp.value.slice(end);
      var pos = start + text.length;
      try { inp.setSelectionRange(pos, pos); } catch (e) {}
    }
    inp.dispatchEvent(new Event("input", { bubbles: true }));
    inp.focus();
  }
  function openInputMenu(inp, px, py) {
    var cm = $("ctx-menu"); if (!cm) return;
    openMenu(cm, function (m) {
      var sel = "";
      try { sel = inp.value.slice(inp.selectionStart, inp.selectionEnd); } catch (e) {}
      var editable = inputEditable(inp);
      ctxAdd(m, t("ctx_edit_undo"), function () { inp.focus(); try { document.execCommand("undo"); } catch (e) {} });
      ctxSep(m);
      ctxAdd(m, t("ctx_edit_cut"), function () {
        if (!sel) return;
        inp.focus();
        try { document.execCommand("cut"); } catch (e) { insertInputText(inp, ""); }
      }, { disabled: !editable || !sel });
      ctxAdd(m, t("ctx_edit_copy"), function () { if (sel) SB.copyText(sel); }, { disabled: !sel });
      ctxAdd(m, t("ctx_edit_paste"), function () {
        if (!editable) return;
        if (navigator.clipboard && navigator.clipboard.readText) {
          navigator.clipboard.readText().then(function (txt) { insertInputText(inp, txt); }, function () { SB.toast(t("clipboard_denied")); });
        } else { inp.focus(); try { document.execCommand("paste"); } catch (e) { SB.toast(t("clipboard_unsupported")); } }
      }, { disabled: !editable });
      ctxSep(m);
      ctxAdd(m, t("ctx_edit_select_all"), function () { inp.focus(); try { inp.select(); } catch (e) {} });
      ctxAdd(m, t("ctx_edit_clear"), function () {
        if (!editable) return;
        inp.value = ""; inp.dispatchEvent(new Event("input", { bubbles: true })); inp.focus();
      }, { disabled: !editable || !inp.value });
    }, px, py);
  }

  function bindChrome() {
    $("theme-select").addEventListener("change", function (e) { SB.saveUI({ theme: e.target.value }); if (SB.Dash && SB.Dash.applyTermTheme) SB.Dash.applyTermTheme(); });
    $("lang-select").addEventListener("change", function (e) {
      SB.saveUI({ lang: e.target.value }).then(function () {
        if (document.body.dataset.page === "dashboard" && SB.Dash && SB.Dash.reloadForLanguage) SB.Dash.reloadForLanguage();
        else renderPage();
        refreshStatus();
      });
    });
    $("btn-fullscreen").addEventListener("click", function () {
      try {
        var p = document.fullscreenElement ? document.exitFullscreen() : (document.documentElement.requestFullscreen && document.documentElement.requestFullscreen());
        if (p && p.catch) p.catch(function () { SB.toast(t("fullscreen_failed")); });
        else if (!document.fullscreenElement && !document.documentElement.requestFullscreen) SB.toast(t("fullscreen_failed"));
      } catch (e) { SB.toast(t("fullscreen_failed")); }
    });
    $("btn-menu").addEventListener("click", function () { if (document.body.classList.contains("drawer-open")) closeDrawer(); else openDrawer(); });
    $("btn-collapse").addEventListener("click", toggleSidebarCollapse);
    var side = $("sidebar");
    if (side) side.addEventListener("contextmenu", function (ev) {
      // 参考 V4：侧栏空白区域右键打开侧栏级菜单；通道卡片和搜索/操作控件保留各自交互。
      if (ev.target && ev.target.closest && ev.target.closest(".ch-row, .side-controls")) return;
      ev.preventDefault();
      openSidebarMenu(ev.clientX, ev.clientY);
    });
    var mask = $("sidebar-mask"); if (mask) mask.addEventListener("click", closeDrawer);
    document.addEventListener("click", function (ev) {
      if (isDrawerMode() && document.body.classList.contains("drawer-open") && ev.target && ev.target.closest && ev.target.closest(".sidenav a, .ch-item")) closeDrawer();
    });
    var cq = $("channel-quick"); if (cq) cq.addEventListener("change", function () { if (cq.value) onChannelPick(cq.value); else if (document.body.dataset.page === "dashboard" && SB.Dash) SB.Dash.selectChannel(null); });
    var pmWrap = $("pages-menu-wrap");
    document.addEventListener("click", function (ev) {
      if (pmWrap && pmWrap.open && ev.target && !pmWrap.contains(ev.target)) pmWrap.open = false;
    });
    if (pmWrap) pmWrap.addEventListener("toggle", function () {
      var btn = $("btn-pages-menu"); if (btn) btn.setAttribute("aria-expanded", pmWrap.open ? "true" : "false");
    });
    document.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape") {
        if (pmWrap && pmWrap.open) { pmWrap.open = false; var pb = $("btn-pages-menu"); if (pb) pb.focus(); }
        var m = $("modal"); if (m && !m.classList.contains("hidden")) { if (!S.modalBusy && $("modal-x")) $("modal-x").click(); }
        closeCtxMenus();
      }
      if (ev.key === "Tab") {
        var mm = $("modal");
        if (mm && !mm.classList.contains("hidden")) {
          var list = [].filter.call(mm.querySelectorAll('button,input,select,textarea,a[href],[tabindex]:not([tabindex="-1"])'), function (x) {
            var r = x.getBoundingClientRect(), st = getComputedStyle(x);
            return !x.disabled && r.width > 1 && r.height > 1 && st.visibility !== "hidden" && st.display !== "none";
          });
          if (list.length) {
            var first = list[0], last = list[list.length - 1], act = document.activeElement;
            if (ev.shiftKey && (act === first || !mm.contains(act))) { ev.preventDefault(); last.focus(); }
            else if (!ev.shiftKey && (act === last || !mm.contains(act))) { ev.preventDefault(); first.focus(); }
          }
        }
      }
    });
    var modal = $("modal"); if (modal) modal.addEventListener("mousedown", function (ev) {
      if (ev.target === modal && !S.modalBusy && $("modal-x")) $("modal-x").click();
    });
    document.addEventListener("mousedown", function (ev) {
      var cm = $("ctx-menu"), sub = $("ctx-submenu");
      if ((cm && cm.contains(ev.target)) || (sub && !sub.classList.contains("hidden") && sub.contains(ev.target))) return;
      if (cm) cm.classList.add("hidden");
      if (sub) sub.classList.add("hidden");
      if (ctxSubBtn) { ctxSubBtn.setAttribute("aria-expanded", "false"); ctxSubBtn = null; }
    });
    document.addEventListener("contextmenu", function (ev) {
      if (ev.defaultPrevented) return;
      var tg = ev.target;
      if (!tg || (tg.closest && tg.closest("#term-wrap, #ctx-menu, #ctx-submenu, .dash"))) return;
      if (tg.tagName === "TEXTAREA" || (tg.tagName === "INPUT" && ["text", "search", "password", "url", "tel", "email", "number"].indexOf((tg.type || "text").toLowerCase()) >= 0)) {
        ev.preventDefault();
        openInputMenu(tg, ev.clientX, ev.clientY);
      }
    });
    document.addEventListener("visibilitychange", function () {
      if (SB.Dash && SB.Dash.onVisibility) SB.Dash.onVisibility();
    });
    window.addEventListener("beforeunload", function () { if (SB.Dash && SB.Dash.cleanup) SB.Dash.cleanup(); });
    window.addEventListener("resize", function () {
      // 离开抽屉态（宽 >800 且高 >480）时收起抽屉遮罩，避免残留在宽屏上；导航回归内联时同时收起旧下拉。
      if (!isDrawerMode() && document.body.classList.contains("drawer-open")) closeDrawer();
      else syncCollapseBtn();
      if (window.innerWidth >= 1200 && pmWrap && pmWrap.open) pmWrap.open = false;
    });
    var sidePref = localStorage.getItem("sb_side_collapsed_v2");
    // 宽屏默认展开；窄屏（宽<=800 或高<=480）由 CSS 自动变为默认收起的抽屉，不额外写 side-collapsed，避免拖宽窗口后仍保持折叠。
    if (sidePref === "1") document.body.classList.add("side-collapsed");
    else document.body.classList.remove("side-collapsed");
    syncCollapseBtn();
  }

  function renderPage() {
    var page = document.body.dataset.page || "dashboard";
    var root = $("page-root"); if (!root) return;
    SB.applyUI();
    if (page === "dashboard") {
      if (!SB.Dash) return;
      if (!S.current) {
        var qBoard = new URLSearchParams(location.search).get("board");
        var saved = qBoard || localStorage.getItem("sb_board") || "";
        if (saved && channelOf(saved) === null && !S.status) saved = saved;
        S.current = saved || null;
      }
      SB.Dash.render(root);
      var sp = new URLSearchParams(location.search);
      if (sp.get("open") === "config" && S.current && SB.Dash.openChannelConfig) {
        sp.delete("open");
        var qs = sp.toString();
        if (window.history && history.replaceState) history.replaceState(null, "", "/" + (qs ? "?" + qs : ""));
        setTimeout(function () { if (SB.Dash && SB.Dash.openChannelConfig) SB.Dash.openChannelConfig(S.current); }, 0);
      }
    } else if (SB.Pages && SB.Pages.render) {
      SB.Pages.render(root, page);
    } else {
      root.textContent = t("loading");
    }
  }

  function loadAgentState() {
    return SB.api("/agent/state").then(function (r) { if (r.status === 200 && r.data) { S.agentState = r.data; } });
  }

  function boot() {
    // 先用默认中文界面偏好刷新静态文案，再异步读取服务端 ui_settings，避免首次打开时先闪英文。
    SB.applyUI();
    bindChrome();
    buildSidebarControls();
    var rawMode = localStorage.getItem("sb_mode"); if (rawMode) S.displayMode = rawMode;
    if (SB.Term && SB.Term.preloadXterm) {
      SB.Term.preloadXterm().then(function (ok) {
        if (ok && document.body.dataset.page === "dashboard" && SB.Dash && SB.Dash.upgradeToXterm) SB.Dash.upgradeToXterm();
      });
    }
    SB.loadBoot().then(function () {
      SB.applyUI();
      buildSidebarControls();
      refreshStatus().then(function () {
        // default select first channel if none selected on dashboard
        var qBoard = new URLSearchParams(location.search).get("board");
        var saved = qBoard || localStorage.getItem("sb_board") || "";
        var bs = (S.status && S.status.bridges) || [];
        if (!S.current) {
          if (saved && channelOf(saved)) S.current = saved;
          else if (bs.length) S.current = bs[0].name;
        }
        SB.applyUI();
        renderChannelList();
        renderChannelQuick();
        renderPage();
      });
      if (document.body.dataset.page === "dashboard") loadAgentState();
    });
    S.refreshTimer = setInterval(function () {
      if (document.hidden) return;
      refreshStatus();
      if (document.body.dataset.page === "dashboard" && SB.Dash && SB.Dash.refreshAgentState) SB.Dash.refreshAgentState();
    }, 2500);
  }

  document.addEventListener("DOMContentLoaded", boot);

  SB.rebuildSidebar = buildSidebarControls;
  SB.App = {
    channelOf: channelOf, probeOf: probeOf, refreshStatus: refreshStatus, renderPage: renderPage, loadAgentState: loadAgentState, closeDrawer: closeDrawer,
    onChannelPick: onChannelPick, openDrawer: openDrawer, closeDrawer: closeDrawer, renderLocks: renderLockPanel,
    copySshCommand: copySshCommandFromMenu
  };
})();