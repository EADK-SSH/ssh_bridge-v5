/* SSH Bridge v5 Dashboard：通道选择、终端流、快捷控制、通道管理与文件/按键操作。 */
(function () {
  "use strict";
  var SB = window.SB, S = SB.state, t = SB.t, el = SB.el, $ = SB.$;
  var uid = 0, loadSeq = 0, wsStale = 0, resizeTimer = null, resizeObs = null, chunkTimer = null, fitRaf = 0;
  // 每通道未提交输入/不确定行状态：用于串口手动尺寸救援时避免把 stty 拼到未提交命令后。
  // 每通道最近一次尺寸同步记录存 localStorage（sb_size_decision_<channel>）并在控制台 console.debug 输出。
  var lineBufByChannel = Object.create(null), sizeSyncLastSent = Object.create(null), sizeSyncBusy = Object.create(null);
  var ui = { root: null, wrap: null, sendStatus: null, statusBar: null, sttyBtn: null, sendBtn: null, protoSel: null, btnBottom: null, btnFs: null, moreBtn: null, moreMenu: null, breakBtn: null, syncSizeBtn: null,
    settingsPanel: null, settingsBody: null, settingsSummary: null, settingsStrip: null, settingsForm: null };
  var actionsSeq = 0, settingsOpen = false;
  var pauseUntil = 0, pauseTimer = null, pauseDuration = 10;
  var sendBusy = false, termDecoder = null, protoByChannel = {};
  // V4 兼容：串口热插拔自动发现 + 空闲自动跟随有新输出的通道（规则与 V4 一致：15s 空闲 / 4s 冷却 / 30s 窗口）。
  var autoDiscoverSerial = false, autoFollowActive = false, knownSerialPorts = null, serialDiscoverBusy = false;
  var boardLastIo = Object.create(null), lastAutoFollowAt = 0, lastUserActionAt = Date.now(), followPickAt = 0;
  var autoWatchStarted = false, activityBusy = false, activityBase = Object.create(null);
  var AUTO_FOLLOW_IDLE_MS = 15000, AUTO_FOLLOW_COOLDOWN_MS = 4000;
  var autoBottomIdleTimer = 0, autoBottomUnlocked = false, autoBottomPointerHeld = false;
  var AUTO_BOTTOM_IDLE_DEFAULT_SECONDS = 60;

  function chOf(name) { return SB.App.channelOf(name || S.current); }
  function isLink(ch) { return !!(ch && (ch.channel_type === "link" || ch.type === "ssh")); }
  function addrBody(name, extra) {
    var ch = chOf(name);
    var b = {}; if (isLink(ch)) b.link = name; else b.board = name;
    if (extra) Object.keys(extra).forEach(function (k) { b[k] = extra[k]; });
    return b;
  }
  function addrQuery(name, extra) {
    var q = (isLink(chOf(name)) ? "link=" + encodeURIComponent(name) : "board=" + encodeURIComponent(name));
    if (extra) q += "&" + extra;
    return q;
  }
  function lockedHeaders() {
    var h = {}; if (S.sid) h["X-Agent-Session"] = S.sid; return h;
  }
  function withSid(body) { body.session_id = S.sid; return body; }

  // ---------- V4 兼容：自动发现串口 / 自动跟随活动通道 ----------
  function noteBoardIo(name) { if (name) boardLastIo[name] = Date.now(); }
  function noteUserAction() { lastUserActionAt = Date.now(); }
  function refreshAutoFlags() {
    if (document.body.dataset.page !== "dashboard") return;
    SB.api("/config/basic").then(function (r) {
      if (r.status !== 200 || !r.data) return;
      var wasDisc = autoDiscoverSerial;
      autoDiscoverSerial = !!r.data.auto_discover_serial;
      autoFollowActive = !!r.data.auto_follow_active;
      if (!wasDisc && autoDiscoverSerial) knownSerialPorts = null;
    }).catch(function () {});
  }
  function pollSerialHotplug() {
    if (!autoDiscoverSerial || serialDiscoverBusy || document.hidden) return;
    if (document.body.dataset.page !== "dashboard") return;
    var modal = $("modal");
    if (modal && !modal.classList.contains("hidden")) return;
    serialDiscoverBusy = true;
    SB.api("/serial/ports").then(function (r) {
      if (r.status !== 200) return;
      var list = Array.isArray(r.data) ? r.data : ((r.data && r.data.ports) || []);
      var ports = list.map(function (p) { return p && (p.path || p.device || String(p)); }).filter(Boolean);
      if (knownSerialPorts === null) { knownSerialPorts = ports; return; }
      var neu = null;
      for (var i = 0; i < ports.length; i++) if (knownSerialPorts.indexOf(ports[i]) < 0) { neu = ports[i]; break; }
      knownSerialPorts = ports;
      if (!neu) return;
      SB.toast(t("serial_discovered", { dev: neu }), 3500);
      var safe = String(neu).replace(/[^A-Za-z0-9._-]/g, "");
      openAddChannelModal({ type: "board", device: neu, name: safe ? ("board-" + safe) : "board-" });
    }).catch(function () {}).then(function () { serialDiscoverBusy = false; });
  }
  function refreshActivity() {
    if (!autoFollowActive || activityBusy || document.hidden) return;
    if (document.body.dataset.page !== "dashboard") return;
    var bs = (S.status && S.status.bridges) || [];
    if (!bs.length) return;
    activityBusy = true;
    var jobs = bs.map(function (ch) {
      if (!ch || !ch.name) return null;
      var q = (ch.channel_type === "link" || ch.type === "ssh" ? "link=" : "board=") + encodeURIComponent(ch.name);
      return SB.api("/channel/stats?" + q).then(function (r) {
        if (r.status !== 200 || !r.data) return;
        var cur = Number(r.data.rx_bytes || 0);
        var prev = activityBase[ch.name];
        if (prev !== undefined && cur !== prev) noteBoardIo(ch.name);
        activityBase[ch.name] = cur;
      }).catch(function () {});
    }).filter(Boolean);
    Promise.all(jobs).then(function () { activityBusy = false; });
  }
  function tickAutoFollow() {
    if (!autoFollowActive || !S.current || document.body.dataset.page !== "dashboard") return;
    var bs = (S.status && S.status.bridges) || [];
    if (!bs.length || document.hidden) return;
    var now = Date.now();
    if (now - lastAutoFollowAt < AUTO_FOLLOW_COOLDOWN_MS) return;
    if (now - lastUserActionAt < AUTO_FOLLOW_IDLE_MS) return;
    var curT = boardLastIo[S.current] || 0;
    if (now - curT < AUTO_FOLLOW_IDLE_MS) return;
    var best = null, bestT = 0;
    for (var i = 0; i < bs.length; i++) {
      var n = bs[i] && bs[i].name;
      if (!n || n === S.current) continue;
      var tt = boardLastIo[n] || 0;
      if (tt <= curT) continue;
      if (followPickAt && tt <= followPickAt) continue;
      if (now - tt > 30000) continue;
      if (tt > bestT) { best = n; bestT = tt; }
    }
    if (!best) return;
    lastAutoFollowAt = now;
    selectChannel(best, { auto: true });
  }
  function startAutoWatch() {
    if (autoWatchStarted) return;
    autoWatchStarted = true;
    refreshAutoFlags();
    setInterval(refreshAutoFlags, 15000);
    setInterval(pollSerialHotplug, 2500);
    setInterval(refreshActivity, 1000);
    setInterval(tickAutoFollow, 500);
  }

  function closeMore() {
    if (ui.moreMenu) ui.moreMenu.classList.add("hidden");
    if (ui.moreBtn) ui.moreBtn.setAttribute("aria-expanded", "false");
  }
  function toggleMore() {
    if (!ui.moreMenu) return;
    var hidden = ui.moreMenu.classList.toggle("hidden");
    if (ui.moreBtn) ui.moreBtn.setAttribute("aria-expanded", hidden ? "false" : "true");
  }
  function runBoardAction(name, b, btn) {
    if (!name || S.current !== name) return;
    btn.disabled = true; btn.classList.add("is-busy");
    SB.api("/action", { method: "POST", body: addrBody(name, { id: b.id }) }).then(function (r) {
      if (r.status !== 200 || !r.data) { SB.toast(SB.jerr(r)); return; }
      var results = Array.isArray(r.data.results) ? r.data.results : [];
      var bad = results.filter(function (rr) {
        if (!rr) return false;
        if (rr.ok === false || rr.lineOk === false) return true;
        return rr.line && /^(error|fail)/i.test(String(rr.line).trim());
      })[0];
      if (bad) {
        SB.toast(t("action_failed") + ": " + SB.jerr({ data: { error: String(bad.output || bad.line || bad.cmd || b.id) } }), 3200);
        return;
      }
      var pending = results.some(function (rr) { return rr && rr.pending === true; });
      if (pending) SB.toast(t("action_queued") + " · " + (b.label || b.id), 2800);
      else SB.toast(t("action_ran", { label: b.label || b.id }));
    }).catch(function () { SB.toast(t("error")); }).then(function () {
      btn.disabled = false; btn.classList.remove("is-busy");
    });
  }
  function loadBoardActions(force) {
    var box = $("dash-actions"); if (!box) return;
    if (!S.current) { SB.clear(box); box.classList.add("hidden"); box.dataset.for = ""; return; }
    var name = S.current;
    if (!force && box.dataset.for === name) return;
    box.dataset.for = name;
    var seq = ++actionsSeq;
    SB.api("/actions?" + addrQuery(name)).then(function (r) {
      if (seq !== actionsSeq || S.current !== name) return;
      var b2 = $("dash-actions"); if (!b2) return;
      SB.clear(b2);
      var btns = (r.status === 200 && r.data && Array.isArray(r.data.buttons)) ? r.data.buttons.filter(function (b) { return b && b.enable !== false; }) : [];
      if (!btns.length) { b2.classList.add("hidden"); return; }
      b2.classList.remove("hidden");
      btns.forEach(function (b) {
        var label = b.label || b.id || "?";
        var ab = el("button", { class: "btn small action-chip", type: "button", title: label + " · " + (b.id || ""), text: label });
        ab.addEventListener("click", function () { runBoardAction(name, b, ab); });
        b2.appendChild(ab);
      });
    }).catch(function () {});
  }
  function buildQuickControls() {
    var box = $("quick-controls"); if (!box) return;
    if (document.body.dataset.page !== "dashboard") { SB.clear(box); box.dataset.sig = ""; stopPauseTimer(); return; }
    var ch = chOf();
    var sig = [S.ui ? S.ui.lang : "", S.current || "", ch && ch.timestamp ? 1 : 0, ch && ch.log_disk_active ? 1 : 0,
      (ch && ch.encoding) || "utf-8", ch && ch.channel_type || (ch && ch.type) || ""].join("|");
    if (box.dataset.sig === sig && box.children.length) { updatePauseButton(); return; }
    box.dataset.sig = sig;
    SB.clear(box);
    var pauseBtn = el("button", { id: "btn-agent-pause", class: "quick-toggle agent-pause-btn", type: "button",
      title: t("pause_agent_title"), text: t("pause_agent"), "aria-pressed": "false", onclick: pauseAgent });
    pauseBtn.disabled = !S.current;
    var tsBtn = el("button", { class: "quick-toggle" + (ch && ch.timestamp ? " on" : ""), title: t("timestamp"), text: t("timestamp"), onclick: function () { toggleCfg("timestamp"); } });
    var diskBtn = el("button", { class: "quick-toggle" + (ch && ch.log_disk_active ? " on" : ""), title: t("disk_log"), text: t("disk_log"), onclick: function () { toggleDisk(); } });
    var encSel = el("select", { class: "dash-sel", title: t("encoding"), "aria-label": t("encoding"), onchange: function (e) { setEncoding(e.target.value); } }, [
      el("option", { value: "utf-8", text: "UTF-8" }), el("option", { value: "gbk", text: "GBK" }), el("option", { value: "latin1", text: "Latin-1" })
    ]);
    encSel.value = (ch && ch.encoding) || "utf-8";
    if (encSel.value !== ((ch && ch.encoding) || "utf-8")) {
      encSel.appendChild(el("option", { value: (ch && ch.encoding) || "utf-8", text: ch.encoding }));
      encSel.value = ch.encoding;
    }
    box.appendChild(pauseBtn); box.appendChild(tsBtn); box.appendChild(diskBtn); box.appendChild(encSel);
    updatePauseButton();
  }
  // 「暂停 Agent」按钮：倒计时由前端根据服务端 remaining_ms 本地递减，不依赖状态轮询频率；
  // 服务端状态（/status 的 agent_pause）负责跨标签页/刷新同步与到期校验。
  function stopPauseTimer() {
    if (pauseTimer) { clearInterval(pauseTimer); pauseTimer = null; }
  }
  function syncPauseFromStatus() {
    if (document.body.dataset.page !== "dashboard") return;
    var ch = chOf();
    var ap = ch && ch.agent_pause && ch.agent_pause.paused ? ch.agent_pause : null;
    var now = Date.now(), localRem = pauseUntil - now;
    if (ap && Number(ap.remaining_ms) > 0) {
      var rem = Number(ap.remaining_ms);
      // 只在本地无倒计时（首次/切通道）或服务端被另一标签页重置得更长时采纳，避免旧轮询回包把新倒计时缩短。
      if (localRem <= 0 || rem > localRem + 300) {
        pauseUntil = now + rem;
        pauseDuration = Number(ap.duration_seconds) || pauseDuration;
      }
    } else if (!ap && localRem <= 0) {
      pauseUntil = 0;
    }
    updatePauseButton();
  }
  function updatePauseButton() {
    var btn = $("btn-agent-pause");
    if (!btn) { stopPauseTimer(); return; }
    var rem = pauseUntil - Date.now();
    var on = rem > 0;
    if (on) {
      var sec = Math.max(1, Math.ceil(rem / 1000));
      btn.textContent = t("pause_agent_countdown", { s: sec });
      btn.title = t("pause_agent_title");
      btn.classList.add("on");
      btn.setAttribute("aria-pressed", "true");
    } else {
      pauseUntil = 0;
      btn.textContent = t("pause_agent");
      btn.title = t("pause_agent_title");
      btn.classList.remove("on");
      btn.setAttribute("aria-pressed", "false");
    }
    btn.disabled = !S.current;
    if (on && !pauseTimer) pauseTimer = setInterval(updatePauseButton, 250);
    if (!on) stopPauseTimer();
  }
  function pauseAgent() {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    var btn = $("btn-agent-pause"); if (btn) btn.disabled = true;
    SB.api("/agent/pause", { method: "POST", body: addrBody(S.current) }).then(function (r) {
      if (r.status === 200 && r.data && r.data.paused) {
        pauseDuration = Number(r.data.duration_seconds) || pauseDuration;
        var ms = Number(r.data.remaining_ms) || (pauseDuration * 1000);
        pauseUntil = Date.now() + ms;
        var sec = Number(r.data.remaining_seconds) || Math.max(1, Math.ceil(ms / 1000));
        SB.toast(t("agent_paused_toast", { s: sec }), 2800);
        updatePauseButton();
      } else {
        SB.toast(SB.jerr(r));
        var b = $("btn-agent-pause"); if (b) b.disabled = !S.current;
      }
    });
  }
  function toggleCfg(key) {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    var ch = chOf(); if (!ch) return;
    var body = withSid(addrBody(S.current, { persist: true }));
    body[key] = !ch[key];
    SB.api("/channel/configure", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(t("saved")); SB.App.refreshStatus(); }
      else SB.toast(SB.jerr(r));
    });
  }
  function setEncoding(enc) {
    if (!S.current) return;
    var ch = chOf();
    var body = withSid(addrBody(S.current, { encoding: enc, persist: true }));
    SB.api("/channel/configure", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
      if (r.status === 200) {
        SB.toast(t("saved"));
        if (ch) ch.encoding = enc;
        closeStream();
        loadHistory(false).then(function () { if (S.current) openWS(); });
        SB.App.refreshStatus();
      } else SB.toast(SB.jerr(r));
    });
  }
  function toggleDisk() {
    if (!S.current) return;
    var ch = chOf(); if (!ch) return;
    var want = !ch.log_disk_active;
    var body = withSid(addrBody(S.current, { enabled: want }));
    SB.api("/log/disk", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(want ? t("enabled") : t("disabled")); SB.App.refreshStatus(); } else SB.toast(SB.jerr(r));
    });
  }
  function toggleLocalEcho() {
    S.localEcho = !S.localEcho;
    localStorage.setItem("sb_local_echo", S.localEcho ? "1" : "0");
    SB.toast(S.localEcho ? t("echo_on") : t("echo_off"));
  }

  // ---------- Terminal stream ----------
  function termViewportSize() {
    var host = ui.wrap.querySelector(".xterm-host");
    var node = host || ui.wrap;
    var cs = window.getComputedStyle(node);
    var padX = (parseFloat(cs.paddingLeft) || 0) + (parseFloat(cs.paddingRight) || 0);
    var padTop = parseFloat(cs.paddingTop) || 0;
    var padBottom = parseFloat(cs.paddingBottom) || 0;
    if (host) {
      if (!host.dataset.basePadTop) host.dataset.basePadTop = String(padTop);
      else padTop = parseFloat(host.dataset.basePadTop) || padTop;
    }
    var scrollbarW = host ? 9 : 0;
    if (host) {
      var vp = host.querySelector(".xterm-viewport");
      if (vp) scrollbarW = Math.max(scrollbarW, vp.offsetWidth - vp.clientWidth);
    }
    return {
      host: host,
      basePadTop: padTop,
      w: Math.max(80, node.clientWidth - padX - scrollbarW),
      h: Math.max(60, node.clientHeight - padTop - padBottom)
    };
  }
  function setTermSizes() {
    if (!S.term || !ui.wrap) return;
    var ch = chOf(); if (!ch) return;
    var link = isLink(ch);
    var fs = S.fontSize;
    var cols = 80, rows = 24, rowCap = Infinity;
    for (var pass = 0; pass < 4; pass++) {
      var view = termViewportSize();
      var cell = S.term.getCellSize ? S.term.getCellSize() : { width: Math.max(1, fs * 0.61), height: Math.max(12, fs * 1.35) };
      if (!(cell.width > 0.1)) cell.width = Math.max(1, fs * 0.61);
      if (!(cell.height > 1)) cell.height = Math.max(12, fs * 1.35);
      rows = Math.max(5, Math.min(rowCap, Math.floor(view.h / cell.height)));
      var residual = 0;
      if (view.host) {
        residual = Math.max(0, view.h - rows * cell.height);
        view.host.style.paddingTop = (view.basePadTop + residual) + "px";
      }
      cols = link ? Math.max(20, Math.min(500, Math.floor(view.w / cell.width))) : 80;
      S.term.setSize(cols, rows);
      if (!S.term.isXterm || !view.host) break;
      var screen = view.host.querySelector(".xterm-screen");
      if (!screen) break;
      var cs = window.getComputedStyle(view.host);
      var padBottom = parseFloat(cs.paddingBottom) || 0;
      var hostRect = view.host.getBoundingClientRect();
      var clientBottom = hostRect.top + (view.host.clientTop || 0) + view.host.clientHeight - padBottom;
      var overflow = screen.getBoundingClientRect().bottom > clientBottom + 0.5;
      var fresh = termViewportSize();
      var layoutChanged = Math.abs(fresh.h - view.h) > 0.5 || Math.abs(fresh.w - view.w) > 0.5;
      if (!overflow && !layoutChanged) break;
      if (overflow) {
        if (rows <= 5) break;
        rowCap = rows - 1;
      }
    }
    updateCursor();
    if (link) {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(function () {
        if (!S.current || !chOf() || !isLink(chOf())) return;
        SB.api("/resize", { method: "POST", body: addrBody(S.current, { cols: cols, rows: rows, session_id: S.sid }), headers: lockedHeaders() }).then(function (r) {
          if (r.status !== 200 && r.status !== 503) { /* silent; status bar shows errors */ }
        });
      }, 150);
    }
  }
  function scheduleTermFit(closeMenu) {
    if (fitRaf) return;
    var run = function () {
      fitRaf = 0;
      if (S.term && ui.wrap) setTermSizes();
      if (closeMenu && window.innerWidth > 800) closeMore();
    };
    if (window.requestAnimationFrame) fitRaf = window.requestAnimationFrame(run);
    else fitRaf = setTimeout(run, 0);
  }
  function focusTerm() {
    if (!S.term) return;
    try { S.term.focus(); } catch (e) {}
  }
  function updateCursor() {
    var cur = S.term ? S.term.getCursor() : { row: 1, col: 1 };
    var n = $("sb-cursor"); if (n) n.textContent = cur.row + ":" + cur.col;
  }
  function autoBottomIdleSeconds() {
    var v = S.ui && S.ui.auto_bottom_idle_seconds;
    v = (typeof v === "number") ? v : parseInt(v, 10);
    if (!isFinite(v)) v = AUTO_BOTTOM_IDLE_DEFAULT_SECONDS;
    return Math.max(0, Math.min(3600, Math.round(v)));
  }
  function clearAutoBottomIdle() {
    if (autoBottomIdleTimer) { clearTimeout(autoBottomIdleTimer); autoBottomIdleTimer = 0; }
  }
  function scheduleAutoBottomIdle() {
    clearAutoBottomIdle();
    if (!S.term || S.term.autoScroll) return;
    if (autoBottomPointerHeld) return;
    var sec = autoBottomIdleSeconds();
    if (!(sec > 0)) return;
    autoBottomIdleTimer = setTimeout(function () {
      autoBottomIdleTimer = 0;
      if (!S.term || S.term.autoScroll) return;
      if (autoBottomPointerHeld) return;
      resumeAutoFollow();
    }, sec * 1000);
  }
  function noteAutoBottomUserActivity() {
    if (!S.term || S.term.autoScroll) return;
    scheduleAutoBottomIdle();
  }
  function endAutoBottomPointerHold() {
    if (!autoBottomPointerHeld) return;
    autoBottomPointerHeld = false;
    noteAutoBottomUserActivity();
  }
  function updateAutoScroll(near) {
    if (ui.btnBottom) ui.btnBottom.classList.toggle("hidden", !!near);
    if (near) {
      autoBottomUnlocked = false;
      clearAutoBottomIdle();
    } else if (!autoBottomUnlocked || !autoBottomIdleTimer) {
      autoBottomUnlocked = true;
      scheduleAutoBottomIdle();
    }
  }
  function resumeAutoFollow() {
    if (!S.term) return;
    clearAutoBottomIdle();
    autoBottomUnlocked = false;
    S.term.autoScroll = true;
    if (typeof S.term.resumeAutoScroll === "function") S.term.resumeAutoScroll();
    else S.term.scrollBottom();
    updateAutoScroll(true);
    if (ui.wrap) ui.wrap.scrollTop = ui.wrap.scrollHeight;
  }
  function currentEncoding() {
    var ch = chOf();
    return (ch && ch.encoding) || "utf-8";
  }
  function resetTermDecoder() {
    termDecoder = SB.TextUtil.makeDecoder(currentEncoding());
  }
  function decodeTermBytes(bytes) {
    if (!termDecoder) resetTermDecoder();
    return termDecoder.decode(bytes);
  }
  // ---------- 输入来源着色（人=默认色；Agent 每次输入=轻微随机微调色，仅显示层） ----------
  function b64ToU8(b64) {
    if (!b64) return new Uint8Array(0);
    var bin = atob(String(b64)), u8 = new Uint8Array(bin.length);
    for (var i = 0; i < bin.length; i++) u8[i] = bin.charCodeAt(i);
    return u8;
  }
  function sortInputTags(tags) {
    var list = [];
    (tags || []).forEach(function (t, idx) {
      if (!t || typeof t.offset !== "number" || !isFinite(t.offset)) return;
      list.push({ t: t, idx: idx });
    });
    list.sort(function (a, b) { return (a.t.offset - b.t.offset) || (a.idx - b.idx); });
    return list.map(function (x) { return x.t; });
  }
  function feedTaggedText(text, tag) {
    if (!text || !S.term) return;
    var out = (SB.Term && SB.Term.tintTerminalText) ? SB.Term.tintTerminalText(text, tag) : text;
    S.term.feed(out, false, true);
  }
  // feedTaggedChunked 从 start 偏移起回放历史日志：在标签边界处切换颜色，并分片让出主线程。
  function feedTaggedChunked(u8, start, tags, seq, flush) {
    if (!S.term) return Promise.resolve();
    var total = u8.length;
    var events = sortInputTags(tags).map(function (t) {
      return { pos: Math.max(0, Math.min(total, t.offset - start)), tag: t };
    });
    var ei = 0, pos = 0, active = S.activeTag || null;
    function applyAt(p) {
      while (ei < events.length && events[ei].pos <= p) { active = events[ei].tag; S.activeTag = active; ei++; }
    }
    return new Promise(function (resolve) {
      function step() {
        if (seq !== loadSeq || !S.term) { resolve(); return; }
        if (pos >= total) {
          applyAt(total);
          if (flush && termDecoder) {
            var tail = termDecoder.reset();
            if (tail && S.term) feedTaggedText(tail, active);
          }
          resolve(); return;
        }
        applyAt(pos);
        var nextPos = total;
        if (ei < events.length && events[ei].pos > pos) nextPos = Math.min(nextPos, events[ei].pos);
        var end = Math.min(nextPos, pos + 32768);
        if (end <= pos) { applyAt(total); resolve(); return; }
        var chunk = decodeTermBytes(u8.subarray(pos, end));
        if (chunk) feedTaggedText(chunk, active);
        pos = end;
        if (pos < total) setTimeout(step, 0); else step();
      }
      step();
    });
  }
  // feedTaggedBytesNow 同步追加实时增量（轮询降级路径），按标签边界分段着色。
  function feedTaggedBytesNow(u8, start, tags, flush) {
    if (!S.term) return;
    var total = u8.length;
    var events = sortInputTags(tags).map(function (t) {
      return { pos: Math.max(0, Math.min(total, t.offset - start)), tag: t };
    });
    var ei = 0, pos = 0, active = S.activeTag || null;
    function applyAt(p) {
      while (ei < events.length && events[ei].pos <= p) { active = events[ei].tag; S.activeTag = active; ei++; }
    }
    while (pos < total) {
      applyAt(pos);
      var nextPos = total;
      if (ei < events.length && events[ei].pos > pos) nextPos = Math.min(nextPos, events[ei].pos);
      var end = Math.min(nextPos, pos + 32768);
      if (end <= pos) break;
      var txt = decodeTermBytes(u8.subarray(pos, end));
      if (txt) feedTaggedText(txt, active);
      pos = end;
    }
    applyAt(total);
    if (flush && termDecoder) {
      var tail = termDecoder.reset();
      if (tail && S.term) feedTaggedText(tail, active);
    }
  }
  function loadHistory(full) {
    if (!S.current || !S.term) return Promise.resolve();
    var seq = ++loadSeq;
    var chName = S.current;
    var path = "/log?" + addrQuery(S.current, (full ? "full=1" : "chars=262144") + "&tags=1");
    return SB.api(path).then(function (r) {
      if (seq !== loadSeq || S.current !== chName) return;
      if (r.status !== 200 || !r.data) { SB.toast(SB.jerr(r)); return; }
      var d = r.data || {};
      var ep = parseInt(d.epoch, 10), tot = parseInt(d.total, 10);
      if (!isNaN(ep)) S.epoch = ep;
      if (!isNaN(tot)) S.total = tot;
      resetTermDecoder();
      S.term.reset();
      S.activeTag = null;
      var u8 = b64ToU8(d.bytes || "");
      var start = parseInt(d.start, 10);
      if (isNaN(start)) start = Math.max(0, (S.total || 0) - u8.length);
      return feedTaggedChunked(u8, start, d.tags || [], seq, true).then(function () {
        if (seq === loadSeq) { updateStatusBar(); updateCursor(); resumeAutoFollow(); }
      });
    });
  }
  function closeWS() {
    wsStale++;
    if (S.ws) { try { S.ws.onclose = null; S.ws.onmessage = null; S.ws.onopen = null; S.ws.close(); } catch (e) {} S.ws = null; }
    clearTimeout(S.reconnectTimer); S.reconnectTimer = null;
  }
  function stopPoll() { if (S.pollTimer) { clearInterval(S.pollTimer); S.pollTimer = null; } }
  function closeStream() {
    closeWS(); stopPoll(); clearTimeout(resizeTimer);
    clearTimeout(chunkTimer);
    loadSeq++;
  }
  function cleanup() {
    closeStream(); closeMore(); actionsSeq++; stopPauseTimer(); pauseUntil = 0;
    clearAutoBottomIdle(); autoBottomUnlocked = false; autoBottomPointerHeld = false;
    if (fitRaf) { try { if (window.cancelAnimationFrame) window.cancelAnimationFrame(fitRaf); } catch (e) {} clearTimeout(fitRaf); fitRaf = 0; }
    if (resizeObs) { try { resizeObs.disconnect(); } catch (e) {} resizeObs = null; }
    if (window._sbResize) { try { window.removeEventListener("resize", window._sbResize); } catch (e) {} window._sbResize = null; }
    if (S.term) { try { S.term.dispose(); } catch (e) {} S.term = null; }
    ui.root = null; ui.wrap = null; ui.term = null; ui.moreMenu = null; ui.moreBtn = null; ui.btnFs = null;
    ui.settingsPanel = null; ui.settingsBody = null; ui.settingsSummary = null; ui.settingsStrip = null; ui.settingsForm = null; settingsOpen = false;
    var qc = $("quick-controls"); if (qc) SB.clear(qc);
    document.body.classList.remove("term-focus");
  }
  function pollOnce() {
    if (!S.current || !S.term) return;
    var seq = loadSeq, chName = S.current;
    SB.api("/log?" + addrQuery(S.current, "since=" + S.total + "&epoch=" + S.epoch + "&tags=1")).then(function (r) {
      if (seq !== loadSeq || !S.term || S.current !== chName) return;
      if (r.status === 404) {
        stopPoll();
        SB.toast(SB.jerr(r));
        if (SB.App && SB.App.refreshStatus) SB.App.refreshStatus();
        return;
      }
      if (r.status !== 200 || !r.data) return;
      var d = r.data;
      var ep = parseInt(d.epoch, 10);
      if (d.epoch_ok === false || d.truncated || (!isNaN(ep) && ep !== S.epoch)) { loadHistory(false); return; }
      var u8 = b64ToU8(d.bytes || "");
      var start = parseInt(d.start, 10);
      if (isNaN(start)) start = S.total;
      if (u8.length) {
        noteBoardIo(S.current);
        feedTaggedBytesNow(u8, start, d.tags || [], false);
      }
      var tot = parseInt(d.total, 10);
      if (!isNaN(tot)) S.total = tot;
      updateStatusBar();
    });
  }
  function startPoll() {
    stopPoll();
    S.pollTimer = setInterval(function () { if (!document.hidden) pollOnce(); }, document.hidden ? 3000 : 1000);
  }
  function setWSState(key) {
    S.wsStateKey = key;
    S.wsState = key === "ready" ? t("ws_ready") : key === "connecting" ? t("connecting") : key === "polling" ? t("ws_closed") : t("ws_closed");
    updateStatusBar();
  }
  function openWS() {
    if (!S.current || !S.term) return;
    closeWS(); stopPoll();
    var my = wsStale;
    var proto = location.protocol === "https:" ? "wss:" : "ws:";
    var url = proto + "//" + location.host + "/ws/log?" + addrQuery(S.current, "since=" + S.total + "&epoch=" + S.epoch + "&tags=1");
    var tok = S.token || new URLSearchParams(location.search).get("token");
    if (tok) url += "&token=" + encodeURIComponent(tok);
    var ws;
    try { ws = new WebSocket(url); } catch (e) { startPoll(); scheduleReconnect(); return; }
    ws.binaryType = "arraybuffer"; S.ws = ws; setWSState("connecting");
    var connectTimer = setTimeout(function () {
      if (S.ws !== ws || ws.readyState !== 0) return;
      try { ws.onopen = null; ws.onmessage = null; ws.onclose = null; ws.close(); } catch (e) {}
      S.ws = null;
      setWSState("polling");
      startPoll(); scheduleReconnect();
    }, 4000);
    ws.onopen = function () {
      if (S.ws !== ws) return;
      clearTimeout(connectTimer);
      S.reconnectAttempt = 0; stopPoll(); setWSState("ready");
    };
    ws.onmessage = function (ev) {
      if (S.ws !== ws || !S.term) return;
      if (typeof ev.data === "string") {
        var handledTag = false;
        if (ev.data.charAt(0) === "{") {
          try {
            var msg = JSON.parse(ev.data);
            if (msg && msg.type === "input_tag") { S.activeTag = msg; handledTag = true; }
          } catch (e) {}
        }
        if (handledTag) { updateCursor(); return; }
        if (ev.data.length) noteBoardIo(S.current);
        feedTaggedText(ev.data, S.activeTag);
      } else if (ev.data instanceof ArrayBuffer) {
        if (ev.data.byteLength) noteBoardIo(S.current);
        var txt = decodeTermBytes(new Uint8Array(ev.data));
        if (txt) feedTaggedText(txt, S.activeTag);
        S.total += ev.data.byteLength || 0;
        updateStatusBar();
      }
      updateCursor();
    };
    ws.onclose = function (ev) {
      clearTimeout(connectTimer);
      if (S.ws !== ws) return;
      S.ws = null;
      if (ev.code === 4001) {
        SB.toast(t("log_epoch_reset"));
        loadHistory(false).then(function () { if (S.current) openWS(); });
        return;
      }
      setWSState("polling");
      startPoll(); scheduleReconnect();
    };
  }
  function scheduleReconnect() {
    if (myClosed()) return;
    clearTimeout(S.reconnectTimer);
    var delays = [500, 1000, 2000, 5000];
    var d = delays[Math.min(S.reconnectAttempt, delays.length - 1)]; S.reconnectAttempt++;
    S.reconnectTimer = setTimeout(function () {
      if (!S.current || document.body.dataset.page !== "dashboard" || document.body.dataset.page !== "dashboard") return;
      if (document.hidden) { scheduleReconnect(); return; }
      if (S.ws) return;
      openWS();
    }, d);
  }
  function myClosed() { return !S.current; }
  function onVisibility() {
    if (!S.current) return;
    if (S.ws && S.ws.readyState === 1) return;
    if (S.pollTimer) {
      stopPoll();
      if (document.hidden) startPoll();
      else { pollOnce(); startPoll(); }
    } else if (!document.hidden) {
      openWS();
    }
  }
  function sendBytes(bytes) {
    if (!S.current) return;
    if (S.ws && S.ws.readyState === 1) {
      try { S.ws.send(bytes); return; } catch (e) {}
    }
    var u8 = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
    var b64 = bytesToB64(u8);
    SB.api("/write", { method: "POST", body: addrBody(S.current, { base64: b64 }) }).then(function (r) {
      if (r.status !== 202 && r.status !== 200) SB.toast(SB.jerr(r));
    });
  }
  function bytesToB64(u8) {
    var s = "";
    for (var i = 0; i < u8.length; i += 0x8000) s += String.fromCharCode.apply(null, u8.subarray(i, i + 0x8000));
    return btoa(s);
  }
  function sendText(s) { if (s) sendBytes(new TextEncoder().encode(s)); }
  function handlePasteText(txt) {
    if (!S.current || !txt) return;
    var ch = chOf();
    var go = function () {
      noteUserAction(); noteBoardIo(S.current);
      var norm = txt.replace(/\r\n/g, "\r").replace(/\n/g, "\r");
      var out = (S.term && S.term.bracketedPaste) ? "\x1b[200~" + norm + "\x1b[201~" : norm;
      feedLineBuf(S.current, out);
      resumeAutoFollow();
      for (var i = 0; i < out.length; ) {
        var end = Math.min(i + 65536, out.length);
        if (end < out.length) {
          var c = out.charCodeAt(end - 1);
          if (c >= 0xD800 && c <= 0xDBFF) end--;
        }
        if (end <= i) end = Math.min(i + 1, out.length);
        sendText(out.slice(i, end));
        i = end;
      }
    };
    if (/[\r\n]/.test(txt)) SB.modalConfirm(t("confirm_title"), t("paste_multi_confirm", { n: txt.length }), go);
    else go();
  }
  function pasteFromClipboard() {
    if (navigator.clipboard && navigator.clipboard.readText) {
      navigator.clipboard.readText().then(handlePasteText, function () { SB.toast(t("clipboard_denied")); });
    } else SB.toast(t("clipboard_unsupported"));
  }
  function isDeviceAutoResponse(data) {
    if (!data || isLink(chOf())) return false;
    return /^\x1b\[(?:[?>]?[0-9;]*c|[0-9]+;[0-9]+R)$/.test(data) || data === "\x1b[6n";
  }
  function lineBufState(name) {
    return (name && lineBufByChannel[name]) || { buf: "", uncertain: false };
  }
  function linePending(name) {
    var st = lineBufState(name);
    return !!(st.buf || st.uncertain);
  }
  function feedLineBuf(name, data) {
    if (!name || typeof data !== "string" || !data) return;
    var st = lineBufByChannel[name] || { buf: "", uncertain: false };
    var text = data;
    // xterm 的 bracketed paste 包裹：按内部文本跟踪，末尾带换行才算提交。
    var bm = /^\x1b\[200~([\s\S]*)\x1b\[201~$/.exec(text);
    if (bm) text = bm[1];
    for (var i = 0; i < text.length; i++) {
      var ch = text.charAt(i), code = text.charCodeAt(i);
      if (ch === "\x1b") {
        // 方向键/历史/CSI/SS3/应用键可能改变远端行编辑内容：保守标记为不确定，Enter/Ctrl+C 后解除。
        if (text.charAt(i + 1) === "[") {
          i++;
          while (i + 1 < text.length) {
            var c2 = text.charCodeAt(i + 1); i++;
            if (c2 >= 0x40 && c2 <= 0x7e) break;
          }
        } else if (text.charAt(i + 1) === "O" && i + 2 < text.length) {
          i += 2;
        }
        st.uncertain = true;
        continue;
      }
      if (ch === "\r" || ch === "\n" || code === 0x03 || code === 0x15) { st.buf = ""; st.uncertain = false; continue; }
      if (ch === "\x7f" || ch === "\b") {
        if (st.buf) { var cps = Array.from(st.buf); cps.pop(); st.buf = cps.join(""); }
        continue;
      }
      if (ch === "\t") { st.uncertain = true; continue; }
      if (code < 0x20) continue;
      st.buf += ch;
      if (st.buf.length > 4096) st.buf = st.buf.slice(-4096);
    }
    if (st.buf || st.uncertain) lineBufByChannel[name] = st;
    else delete lineBufByChannel[name];
    updateSyncSizeButton();
  }
  function handleTermInput(data) {
    if (!S.current) return;
    if (isDeviceAutoResponse(data)) return;
    feedLineBuf(S.current, data);
    noteUserAction(); noteBoardIo(S.current);
    resumeAutoFollow();
    // 本地回显默认关闭；开启后仅对单个可打印码点本地写屏，远端回显仍为准。
    if (S.localEcho && S.term && typeof data === "string") {
      var cps = Array.from(data);
      if (cps.length === 1) {
        var cp = cps[0].codePointAt(0);
        if (cp >= 0x20 && cp !== 0x7f) S.term.feed(data);
      }
    }
    sendText(data);
    updateCursor();
  }
  function keydownHandler(ev) {
    if (!S.current || !S.term) return;
    noteAutoBottomUserActivity();
    var ctrl = ev.ctrlKey, shift = ev.shiftKey, k = ev.key;
    // Ctrl+Shift+C / Ctrl+Shift+V 本地动作，任何终端都不发送字节
    if (ctrl && shift && (k === "C" || k === "c")) {
      ev.preventDefault(); ev.stopPropagation();
      var sel = (window.getSelection && window.getSelection().toString()) || (S.term.copyText && S.term.copyText()) || "";
      if (sel) SB.copyText(sel); else SB.copyText("", ""); return;
    }
    if (ctrl && shift && (k === "V" || k === "v")) { ev.preventDefault(); ev.stopPropagation(); resumeAutoFollow(); pasteFromClipboard(); return; }
    // Ctrl+V（无 Shift）是终端引号下一字符 0x16，不触发浏览器粘贴（xterm 由自定义键拦截）
    if (ctrl && !shift && (k === "V" || k === "v")) { ev.preventDefault(); ev.stopPropagation(); resumeAutoFollow(); sendBytes(new Uint8Array([0x16])); return; }
    // Shift+PgUp/PgDn 本地回滚一页
    if (shift && (k === "PageUp" || k === "PageDown")) {
      ev.preventDefault();
      if (k === "PageUp" && S.term.isXterm) {
        // 连续输出时先同步解锁，避免后台 xterm.write 回调/feed 在滚动事件前又把视口拉回底部。
        try {
          var vpUp = S.term._viewportEl;
          if (vpUp && vpUp.scrollHeight - vpUp.clientHeight > 1 && typeof S.term._unlockForUserScroll === "function") S.term._unlockForUserScroll();
        } catch (e) {}
      }
      var page = Math.max(1, (S.term.rows || 24) - 1) * S.fontSize * 1.35;
      ui.wrap.scrollTop += (k === "PageUp" ? -page : page);
      if (S.term.isXterm) { try { S.term.term.scrollLines(k === "PageUp" ? -(S.term.rows - 1) : (S.term.rows - 1)); } catch (e) {} }
      return;
    }
    if (S.term.isXterm) { resumeAutoFollow(); return; } // xterm 自身发送其余键
    var bytes = SB.Term.keyEventToBytes(ev, S.term);
    if (bytes) {
      ev.preventDefault();
      resumeAutoFollow();
      feedLineBuf(S.current, new TextDecoder().decode(new Uint8Array(bytes)));
      sendBytes(new Uint8Array(bytes));
    } else {
      resumeAutoFollow();
    }
  }
  function pasteHandler(ev) {
    if (!S.current || !S.term) return;
    ev.preventDefault();
    if (ev.stopPropagation) ev.stopPropagation();
    var txt = (ev.clipboardData || window.clipboardData).getData("text");
    handlePasteText(txt);
  }
  function attachTerminal(host, preferXterm) {
    var ch = chOf(); if (!ch) return;
    var opts = {
      cols: isLink(ch) ? 80 : 80, rows: 24, fontSize: S.fontSize, mode: S.displayMode, preferXterm: preferXterm !== false,
      highlight: S.ui.log_highlight !== false,
      onInput: handleTermInput, onScroll: updateAutoScroll, onCursor: updateCursor
    };
    if (S.term) { try { S.term.dispose(); } catch (e) {} }
    S.term = SB.Term.create(host, opts);
    S.term.setMode(S.displayMode);
    setTermSizes();
    scheduleTermFit();
  }
  function upgradeToXterm() {
    if (!S.term || S.term.isXterm || document.body.dataset.page !== "dashboard" || !ui.wrap) return;
    var raw = S.term.rawBuf || "";
    var host = ui.wrap;
    if (host.querySelector(".xterm-host")) return;
    var oldMode = S.term.mode;
    try { S.term.dispose(); } catch (e) {}
    S.term = new SB.Term.XtermAdapter(host, {
      cols: 80, rows: 24, fontSize: S.fontSize, mode: S.displayMode, highlight: S.ui.log_highlight !== false,
      onInput: handleTermInput, onScroll: updateAutoScroll, onCursor: updateCursor
    });
    S.term.setMode(oldMode);
    S.term.feed(raw, true, true);
    setTermSizes();
    resumeAutoFollow();
    scheduleTermFit();
  }
  var lastTermTheme = null;
  function applyTermTheme() {
    var themeNow = document.documentElement.getAttribute("data-theme") || "";
    if (S.term && S.term.isXterm) {
      var cs = getComputedStyle(document.documentElement);
      try {
        S.term.term.options.theme = {
          background: cs.getPropertyValue("--bg-term").trim() || "#0a1220",
          foreground: cs.getPropertyValue("--term-fg").trim() || "#d6e6ff",
          cursor: cs.getPropertyValue("--accent").trim() || "#4cc9f0",
          selectionBackground: "rgba(120,180,255,.35)"
        };
      } catch (e) {}
    }
    if (S.term && S.term.refreshHighlightColors) S.term.refreshHighlightColors();
    // 切主题后按新前景色重新回放历史，避免 Agent 微调色仍按旧主题计算而对比度不足。
    if (lastTermTheme !== null && themeNow && themeNow !== lastTermTheme && S.current && S.term) {
      setTimeout(function () { if (S.current && S.term) loadHistory(false); }, 0);
    }
    lastTermTheme = themeNow;
  }
  function applyHighlightSettings() {
    if (!S.term) return;
    var on = S.ui.log_highlight !== false;
    if (S.term.refreshHighlightColors) S.term.refreshHighlightColors();
    if (S.term.setHighlight) S.term.setHighlight(on);
  }

  // ---------- Channel lifecycle ----------
  function channelPath(name) {
    var ch = chOf();
    var key = (ch && isLink(ch)) ? "link" : "board";
    return key + "=" + encodeURIComponent(name);
  }
  function startStream() {
    if (!S.current) return;
    loadHistory(false).then(function () { if (S.current) openWS(); });
  }
  function refreshStats() {
    if (!S.current) return;
    var name = S.current;
    SB.api("/channel/stats?" + channelPath(name)).then(function (r) {
      if (r.status !== 200 || !r.data || S.current !== name) return;
      var c = chOf(); if (!c) return;
      c.rx_bytes = r.data.rx_bytes || 0;
      c.tx_bytes = r.data.tx_bytes || 0;
      updateStatusBar();
    }).catch(function () {});
  }
  function selectChannel(name, opts) {
    opts = opts || {};
    if (SB.App && SB.App.closeDrawer) SB.App.closeDrawer();
    if (name === S.current && S.term && S.ws) return;
    closeStream();
    S.current = name || null;
    pauseUntil = 0; updatePauseButton();
    localStorage.setItem("sb_board", S.current || "");
    if (!opts.auto) { noteUserAction(); followPickAt = Date.now(); }
    S.reconnectAttempt = 0; S.epoch = 0; S.total = 0;
    var title = $("term-ch"); if (title) title.textContent = S.current || t("no_channel");
    updateToolbarState();
    if (S.term) S.term.reset();
    if (!S.current) { updateStatusBar(); buildQuickControls(); loadBoardActions(true); return; }
    SB.App.refreshStatus();
    loadBoardActions(true);
    var ch = chOf();
    if (S.term && ch) S.term.pre && (S.term.pre.className = S.term.className ? S.term.className() : "term");
    S.term && S.term.setMode(S.displayMode);
    setTermSizes();
    startStream();
    syncPauseFromStatus();
    buildQuickControls();
    setTimeout(focusTerm, 0);
  }
  function openOrCloseSerial() {
    if (!S.current) return;
    var ch = chOf(); if (!ch) return;
    if (isLink(ch)) { SB.toast(t("link_use_reconnect")); return; }
    var closing = !!ch.want_open;
    var path = closing ? "/serial/close" : "/serial/open";
    SB.api(path, { method: "POST", body: withSid({ board: S.current }), headers: lockedHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(closing ? t("close_serial_done") : t("open_serial_done")); SB.App.refreshStatus(); }
      else SB.toast(SB.jerr(r));
    });
  }
  function reconnectChannel() {
    if (!S.current) return;
    SB.api("/reconnect", { method: "POST", body: withSid(addrBody(S.current)), headers: lockedHeaders() }).then(function (r) {
      if (r.status === 200) { SB.toast(t("reconnect_done")); SB.App.refreshStatus(); } else SB.toast(SB.jerr(r));
    });
  }
  function deleteChannel() {
    if (!S.current) return;
    var ch = chOf(); if (!ch) return;
    var name = S.current, type = isLink(ch) ? "ssh" : "board";
    SB.modalConfirm(t("confirm_title"), t("confirm_delete_channel", { name: name }), function () {
      return SB.api("/boards", { method: "POST", body: { op: "delete", name: name, type: type } }).then(function (r) {
        if (r.status === 200) {
          SB.toast(t("channel_deleted")); S.current = null; localStorage.removeItem("sb_board");
          return SB.App.refreshStatus().then(function () { var root = ui.root; cleanup(); render(root); });
        }
        SB.toast(SB.jerr(r));
      });
    }, { danger: true, okText: t("delete") });
  }
  function sendSerialBreak(btn, name) {
    var target = name || S.current;
    if (!target) return;
    var ch = chOf(target); if (!ch || isLink(ch)) return;
    return SB.exclusive(btn, function () {
      return SB.api("/serial/break", { method: "POST", body: withSid({ board: target }), headers: lockedHeaders() }).then(function (r) {
        if (r.status === 200) { SB.toast(t("break_sent")); SB.App.refreshStatus(); return; }
        SB.toast(SB.jerr(r));
      });
    });
  }
  function openSerialConfig(targetName) {
    var target = targetName || S.current;
    if (!target) return;
    var ch = chOf(target); if (!ch) return;
    if (isLink(ch)) return openLinkConfig(target);
    var baud = SB.baudSelect(ch.baudrate || 115200);
    var db = SB.select(String(ch.databits || 8), [5, 6, 7, 8].map(function (n) { return { value: String(n), label: t("bits_n", { n: n }) }; }));
    var par = SB.select(ch.parity || "none", SB.parityOptions());
    var stop = SB.select(String(ch.stopbits || 1), SB.stopOptions());
    var flow = SB.select(ch.flowcontrol || "none", SB.flowOptions());
    var dtr = SB.checkbox(ch.dtr !== false, ""), rts = SB.checkbox(ch.rts !== false, ""), ts = SB.checkbox(!!ch.timestamp, "");
    var form = el("div", {}, [el("div", { class: "form-grid" }, [
      SB.field(t("baudrate"), baud, { name: "baudrate" }), SB.field(t("databits"), db, { name: "databits" }),
      SB.field(t("parity"), par, { name: "parity" }), SB.field(t("stopbits"), stop, { name: "stopbits" }),
      SB.field(t("flowcontrol"), flow, { name: "flowcontrol" }), SB.field(t("timestamp"), ts, { name: "timestamp" }),
      SB.field(t("dtr_initial"), dtr, { name: "dtr" }), SB.field(t("rts_initial"), rts, { name: "rts" }), SB.formMsg()
    ])]);
    // 运行期控制线（保持/置位/复位）与 BREAK：调用 /serial/lines 与 /serial/break，不关闭弹窗
    var dtrMode = SB.select("keep", [{ value: "keep", label: t("line_keep") }, { value: "high", label: t("line_set") }, { value: "low", label: t("line_clear") }]);
    var rtsMode = SB.select("keep", [{ value: "keep", label: t("line_keep") }, { value: "high", label: t("line_set") }, { value: "low", label: t("line_clear") }]);
    var ctlMsg = SB.formMsg();
    var btnLines = el("button", { class: "btn", type: "button", text: t("apply_lines"), onclick: function () {
      return SB.exclusive(this, function () {
        ctlMsg.style.display = "none";
        var body = withSid({ board: target });
        if (dtrMode.value !== "keep") body.dtr = dtrMode.value === "high";
        if (rtsMode.value !== "keep") body.rts = rtsMode.value === "high";
        if (body.dtr === undefined && body.rts === undefined) {
          ctlMsg.textContent = t("lines_need_one"); ctlMsg.style.display = "block"; return Promise.resolve();
        }
        return SB.api("/serial/lines", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
          if (r.status === 200) {
            SB.toast(t("lines_sent"));
            dtrMode.value = "keep"; rtsMode.value = "keep";
            SB.App.refreshStatus();
            return;
          }
          ctlMsg.textContent = SB.jerr(r); ctlMsg.style.display = "block";
        });
      });
    } });
    var btnBreak = el("button", { class: "btn", type: "button", text: t("send_break"), onclick: function () { sendSerialBreak(this, target); } });
    form.appendChild(el("div", { class: "card-sub", text: t("serial_runtime_help") }));
    form.appendChild(el("div", { class: "form-grid" }, [SB.field("DTR · " + t("line_runtime"), dtrMode, { name: "dtr_mode" }), SB.field("RTS · " + t("line_runtime"), rtsMode, { name: "rts_mode" })]));
    form.appendChild(el("div", { class: "row" }, [btnLines, btnBreak]));
    form.appendChild(ctlMsg);
    SB.openModal({
      title: t("serial_config") + " · " + target, body: form, okText: t("save"),
      onOk: function () {
        SB.clearFormErrors(form);
        var baudRaw = SB.controlValue(baud), baudNum = parseInt(baudRaw, 10);
        if (!isFinite(baudNum) || String(baudNum) !== String(baudRaw).trim() || baudNum < 50 || baudNum > 10000000) {
          SB.setFormError(form, { status: 400, data: { error: t("baud_invalid"), field: "baudrate" } });
          return false;
        }
        var body = withSid({
          board: target, baudrate: baudNum, databits: parseInt(db.value, 10), parity: par.value,
          stopbits: stop.value, flowcontrol: flow.value, timestamp: ts.querySelector("input").checked,
          dtr: dtr.querySelector("input").checked, rts: rts.querySelector("input").checked, persist: true
        });
        return SB.api("/serial/configure", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
          if (r.status === 200) { SB.toast(t("config_saved")); SB.App.refreshStatus(); return; }
          SB.setFormError(form, r); return true;
        });
      }
    });
  }
  function openLinkConfig(targetName) {
    var target = targetName || S.current;
    if (!target) return;
    var ch = chOf(target); if (!ch) return;
    var host = SB.input(ch.target_host || ""), port = SB.input(ch.target_port || 22, { type: "number" });
    var user = SB.input(ch.target_username || ""), pass = SB.input("", { type: "password", placeholder: t("keep_password_placeholder") });
    var disc = SB.checkbox(!!ch.discoverable, ""), ts = SB.checkbox(!!ch.timestamp, "");
    var form = el("div", { class: "form-grid" }, [
      SB.field(t("target_host"), host, { name: "target_host" }), SB.field(t("target_port"), port, { name: "target_port" }),
      SB.field(t("username"), user, { name: "target_username" }), SB.field(t("password"), pass, { name: "target_password", help: t("keep_password_help") }),
      SB.field(t("scan_discoverable"), disc, { name: "discoverable" }), SB.field(t("timestamp"), ts, { name: "timestamp" }), SB.formMsg()
    ]);
    SB.openModal({
      title: t("link_config") + " · " + target, body: form, okText: t("save"),
      onOk: function () {
        SB.clearFormErrors(form);
        var body = { link: target, target_host: host.value.trim(), target_port: parseInt(port.value, 10), target_username: user.value, discoverable: disc.querySelector("input").checked, timestamp: ts.querySelector("input").checked, session_id: S.sid };
        if (pass.value) body.target_password = pass.value;
        return SB.api("/link/configure", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
          if (r.status === 200) { SB.toast(t("config_saved")); SB.App.refreshStatus(); return; }
          SB.setFormError(form, r); return true;
        });
      }
    });
  }
  function openChannelConfig(name) {
    var target = name || S.current;
    var ch = chOf(target);
    if (!target || !ch) { SB.toast(t("err_channel_not_found")); return; }
    if (isLink(ch)) openLinkConfig(target); else openSerialConfig(target);
  }

  // ---------- Add / scan modals ----------
  function openAddChannelModal(preset) {
    preset = preset || {};
    var typSel = SB.select(preset.type || "board", [{ value: "board", label: t("add_serial") }, { value: "ssh", label: t("add_ssh") }]);
    var nameInp = SB.input(preset.name || "", { placeholder: "my-board" });
    var formBox = el("div", { class: "form-box" });
    var msg = SB.formMsg();
    function renderFields() {
      SB.clear(formBox);
      var typ = typSel.value;
      var fields = {};
      if (typ === "board") {
        fields.device = SB.serialPortSelect(preset.device || "");
        fields.baudrate = SB.baudSelect(preset.baudrate || 115200);
        fields.auto_open = SB.checkbox(preset.auto_open !== false, t("auto_open"));
        formBox.appendChild(el("div", { class: "form-grid" }, [
          SB.field(t("device"), fields.device, { name: "serial_device", help: t("serial_device_help") }),
          SB.field(t("baudrate"), fields.baudrate, { name: "baudrate" }),
          SB.field(t("auto_open"), fields.auto_open, { name: "auto_open" }), msg
        ]));
      } else {
        fields.host = SB.input(preset.target_host || "", { placeholder: "172.16.38.96" });
        fields.port = SB.input(preset.target_port || 22, { type: "number" });
        fields.user = SB.input(preset.target_username || "", {});
        fields.pass = SB.input(preset.target_password || "", { type: "password" });
        fields.auto_open = SB.checkbox(preset.auto_open !== false, t("auto_open"));
        formBox.appendChild(el("div", { class: "form-grid" }, [
          SB.field(t("target_host"), fields.host, { name: "target_host" }), SB.field(t("target_port"), fields.port, { name: "target_port" }),
          SB.field(t("username"), fields.user, { name: "target_username" }), SB.field(t("password"), fields.pass, { name: "target_password" }),
          SB.field(t("auto_open"), fields.auto_open, { name: "auto_open" }), msg
        ]));
      }
      formBox._fields = fields;
    }
    typSel.addEventListener("change", renderFields);
    var wrap = el("div", {}, [
      el("div", { class: "muted", text: t("add_channel_hint") }),
      el("div", { class: "form-grid" }, [SB.field(t("type"), typSel), SB.field(t("name"), nameInp, { name: "name" })]),
      formBox
    ]);
    renderFields();
    var addTitle = preset.type === "ssh" ? t("ctx_add_ssh").replace(/…$/, "") : preset.type === "board" ? t("ctx_add_serial").replace(/…$/, "") : t("add_channel");
    SB.openModal({
      title: addTitle, body: wrap, okText: t("add"),
      onOk: function () {
        SB.clearFormErrors(wrap);
        var typ = typSel.value, name = nameInp.value.trim();
        if (!name) { SB.setFormError(wrap, { data: { error: t("name_required"), field: "name" } }); return false; }
        var f = formBox._fields, body = { op: "add", type: typ, name: name };
        if (typ === "board") {
          var dev = SB.controlValue(f.device).trim();
          var baudRaw = SB.controlValue(f.baudrate), baud = parseInt(baudRaw, 10);
          if (!dev) { SB.setFormError(wrap, { data: { error: t("device_required"), field: "serial_device" } }); return false; }
          if (isNaN(baud) || baud < 50 || baud > 10000000) { SB.setFormError(wrap, { data: { error: t("baud_invalid"), field: "baudrate" } }); return false; }
          body.serial_device = dev;
          body.baudrate = baud;
          body.auto_open = f.auto_open.querySelector("input").checked;
        } else {
          var host = f.host.value.trim();
          var port = parseInt(f.port.value, 10);
          if (!host) { SB.setFormError(wrap, { data: { error: t("host_required"), field: "target_host" } }); return false; }
          if (isNaN(port) || port < 1 || port > 65535) { SB.setFormError(wrap, { data: { error: t("port_invalid"), field: "target_port" } }); return false; }
          body.target_host = host;
          body.target_port = port;
          body.target_username = f.user.value;
          body.target_password = f.pass.value;
          body.auto_open = f.auto_open.querySelector("input").checked;
        }
        return SB.api("/boards", { method: "POST", body: body }).then(function (r) {
          if (r.status === 200) {
            SB.toast(t("created")); S.current = name; localStorage.setItem("sb_board", name);
            if (SB.App && SB.App.closeDrawer) SB.App.closeDrawer();
            return SB.App.refreshStatus().then(function () {
              if (document.body.dataset.page === "dashboard") {
                var root = ui.root;
                cleanup();
                render(root);
                S.epoch = 0; S.total = 0;
                startStream();
                buildQuickControls(); updateToolbarState(); updateStatusBar();
                setTimeout(focusTerm, 0);
              } else if (document.body.dataset.page === "config" && SB.App && SB.App.renderPage) {
                SB.App.renderPage();
              }
            });
          }
          SB.setFormError(wrap, r); return true;
        });
      }
    });
  }
  function openScanSerial() {
    var bodyBox = el("div", { class: "serial-scan" });
    var refreshBtn = el("button", { class: "btn small", type: "button", text: t("refresh"), onclick: function () { load(); } });
    var listBox = el("div", { class: "serial-scan-list" }, [el("div", { class: "muted", text: t("loading") })]);
    bodyBox.appendChild(el("div", { class: "serial-scan-head" }, [
      el("div", { class: "serial-scan-hint", text: t("serial_scan_hint") }),
      refreshBtn
    ]));
    bodyBox.appendChild(listBox);
    SB.openModal({ title: t("serial_ports_title"), body: bodyBox, hideOk: true, okText: t("close") });
    function stateBadge(p) {
      var st = p && p.state;
      if (st !== "free" && st !== "busy" && st !== "unknown") st = "unknown";
      var kids = [el("span", { class: "serial-state-dot" }), el("span", { text: t("serial_state_" + st) })];
      if (st === "busy" && p.channel) kids.push(el("span", { class: "serial-state-owner", text: p.channel }));
      return el("span", {
        class: "serial-state " + st,
        title: (st === "busy" && p.channel) ? t("serial_used_by", { name: p.channel }) : t("serial_state_" + st)
      }, kids);
    }
    function load() {
      refreshBtn.disabled = true;
      SB.clear(listBox);
      listBox.appendChild(el("div", { class: "muted", text: t("loading") }));
      SB.api("/serial/ports?status=1").then(function (r) {
        refreshBtn.disabled = false;
        SB.clear(listBox);
        if (r.status !== 200 || !Array.isArray(r.data)) { listBox.appendChild(el("div", { class: "notice error", text: SB.jerr(r) })); return; }
        if (!r.data.length) { listBox.appendChild(el("div", { class: "muted", text: t("no_serial_ports") })); return; }
        listBox.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table serial-scan-table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("device") }), el("th", { text: "path" }), el("th", { text: t("serial_state") }), el("th", { text: t("actions") })])]),
          el("tbody", {}, r.data.map(function (p) {
            var dev = p.device || p.path || String(p);
            return el("tr", { "data-state": p.state || "unknown" }, [
              el("td", { text: dev }),
              el("td", { class: "serial-scan-path", text: p.path || "" }),
              el("td", {}, [stateBadge(p)]),
              el("td", {}, [
                el("button", { class: "btn small", type: "button", text: t("use_this"), onclick: function () {
                  var m = $("modal"); m.classList.add("hidden");
                  openAddChannelModal({ type: "board", device: p.path || p.device || dev, name: dev.replace(/[^A-Za-z0-9_-]/g, "_") });
                } })
              ])
            ]);
          }))
        ])]));
      }, function () {
        refreshBtn.disabled = false;
        SB.clear(listBox);
        listBox.appendChild(el("div", { class: "notice error", text: t("error") }));
      });
    }
    load();
  }

  // ---------- File / keys / edit actions ----------
  function startSendFile(protoOverride) {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    if (sendBusy) return;
    var ch = chOf();
    var protos = isLink(ch) ? ["raw"] : ["xmodem", "ymodem", "kermit", "srec", "zmodem", "raw"];
    var proto = protoOverride || (ui.protoSel ? ui.protoSel.value : "raw");
    if (protos.indexOf(proto) < 0) proto = "raw";
    if (S.current) protoByChannel[S.current] = proto;
    if (ui.protoSel) { try { ui.protoSel.value = proto; } catch (e) {} }
    var inp = el("input", { type: "file", style: "display:none" });
    document.body.appendChild(inp);
    inp.onchange = function () {
      var f = inp.files && inp.files[0]; if (inp.parentNode) inp.parentNode.removeChild(inp);
      if (!f) return;
      sendBusy = true; updateToolbarState();
      var box = ui.sendStatus; if (box) box.textContent = t("sending") + " " + f.name;
      var fr = new FileReader();
      fr.onload = function () {
        var b64 = bytesToB64(new Uint8Array(fr.result));
        var done = false;
        var poll = setInterval(function () {
          SB.api("/send_file/progress").then(function (r) {
            if (r.status === 200 && r.data && box) {
              var d = r.data;
              if (d.state === 1 || d.filename === f.name) {
                box.textContent = t("sendfile_progress") + ": " + (d.filename || f.name) + " " + SB.fmtBytes(d.sent || 0) + "/" + SB.fmtBytes(d.total || f.size) + " (" + Math.round(d.pct || 0) + "%)";
              }
            }
          });
        }, 400);
        var finish = function (msg, ok) {
          if (done) return; done = true; clearInterval(poll);
          sendBusy = false; updateToolbarState();
          if (box) box.textContent = msg;
          SB.toast(msg);
        };
        SB.api("/send_file", { method: "POST", body: withSid(addrBody(S.current, { base64: b64, filename: f.name, protocol: proto, timeout_ms: 300000 })), headers: lockedHeaders() }).then(function (r) {
          if (r.status === 200) finish(t("send_done") + ": " + f.name + " (" + SB.fmtBytes(f.size) + ")", true);
          else finish(t("send_failed") + ": " + SB.jerr(r), false);
        });
      };
      fr.onerror = function () { sendBusy = false; updateToolbarState(); SB.toast(t("send_failed")); };
      fr.readAsArrayBuffer(f);
    };
    inp.click();
  }
  function openSendKeys() {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    var keys = SB.input("", { placeholder: t("keys_placeholder") }), once = SB.checkbox(true, t("once"));
    var dur = SB.input("7.0", { type: "number" }), iv = SB.input("0.1", { type: "number" });
    var form = el("div", { class: "form-grid" }, [
      SB.field(t("send_keys"), keys, { name: "keys", help: t("keys_help") }),
      SB.field(t("once"), once, { name: "once" }), SB.field(t("duration"), dur, { name: "duration" }), SB.field(t("interval"), iv, { name: "interval" }), SB.formMsg()
    ]);
    SB.openModal({
      title: t("send_keys"), body: form, okText: t("send"),
      onOk: function () {
        SB.clearFormErrors(form);
        if (!keys.value || !keys.value.trim()) { SB.setFormError(form, { status: 400, data: { error: t("keys_required"), field: "keys" } }); return false; }
        var body = withSid(addrBody(S.current, { keys: keys.value, once: once.querySelector("input").checked, duration: parseFloat(dur.value) || 7, interval: parseFloat(iv.value) || 0.1 }));
        return SB.api("/send_keys", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
          if (r.status === 200 || r.status === 202) {
            var st = lineBufByChannel[S.current] || { buf: "", uncertain: false };
            st.uncertain = true;
            lineBufByChannel[S.current] = st;
            updateSyncSizeButton();
            resumeAutoFollow();
            SB.toast(t("keys_sent"));
            return;
          }
          SB.setFormError(form, r); return true;
        });
      }
    });
  }
  function openFind() {
    if (!S.term) { SB.toast(t("select_channel_first")); return; }
    var q = SB.input("", { placeholder: t("find_placeholder") });
    var box = el("div", { class: "form-box" }, [SB.field(t("find"), q, { name: "q" })]);
    SB.openModal({
      title: t("find"), body: box, okText: t("find"),
      onOk: function () {
        var res = S.term.find(q.value);
        if (!res.count) SB.toast(t("find_no_match")); else SB.toast(t("find_matches", { n: res.count }));
      }
    });
  }
  function copyLocal() {
    if (!S.term) { SB.toast(t("select_channel_first")); return; }
    var txt = S.term.copyText ? S.term.copyText() : "";
    if (txt) SB.copyText(txt); else SB.toast(t("nothing_to_copy"));
  }
  function changeFont(delta) {
    S.fontSize = Math.max(9, Math.min(28, S.fontSize + delta));
    localStorage.setItem("sb_font", String(S.fontSize));
    if (S.term) S.term.setFontSize(S.fontSize);
    setTermSizes();
    setTimeout(setTermSizes, 0);
  }
  function setDisplayMode(mode) {
    S.displayMode = mode; localStorage.setItem("sb_mode", mode);
    if (S.term) S.term.setMode(mode);
    updateToolbarState();
  }
  function termFullscreen() {
    if (!ui.wrap) return;
    var on = document.body.classList.toggle("term-focus");
    if (ui.btnFs) ui.btnFs.textContent = on ? t("exit_fullscreen_term") : t("fullscreen_term");
    setTimeout(function () { setTermSizes(); focusTerm(); }, 80);
  }
  function uploadTo(dir) {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    var base = dir === "common" ? "common" : S.current;
    var inp = el("input", { type: "file", style: "display:none" }); document.body.appendChild(inp);
    inp.onchange = function () {
      var f = inp.files && inp.files[0]; if (inp.parentNode) inp.parentNode.removeChild(inp);
      if (!f) return;
      if (SB.Pages && SB.Pages.uploadChunkedModal) SB.Pages.uploadChunkedModal(f, base + "/" + f.name);
    };
    inp.click();
  }
  function uploadBoard() { uploadTo("board"); }
  function uploadCommon() { uploadTo("common"); }
  function termSelectionText() {
    var sel = (window.getSelection && window.getSelection().toString()) || "";
    if (sel) return sel;
    if (S.term && S.term.isXterm && S.term.term) {
      try { return S.term.term.getSelection() || ""; } catch (e) {}
    }
    return "";
  }
  function termAllText() {
    if (!S.term) return "";
    if (S.term.isXterm && S.term.term) {
      try {
        S.term.term.selectAll();
        var all = S.term.term.getSelection() || "";
        S.term.term.clearSelection();
        return all;
      } catch (e) {}
    }
    if (S.term.lines && S.term.lines.join) return S.term.lines.join("\n").replace(/\s+$/gm, "");
    return S.term.copyText ? S.term.copyText() : "";
  }
  function copySelection() {
    var sel = termSelectionText();
    if (sel) SB.copyText(sel); else SB.toast(t("nothing_to_copy"));
  }
  function copyAllText() {
    var all = termAllText();
    if (all) SB.copyText(all); else SB.toast(t("nothing_to_copy"));
  }
  function reconnectAndReload() {
    if (!S.current) return;
    SB.toast(t("connecting"));
    loadHistory(false).then(function () { if (S.current) { openWS(); focusTerm(); } });
    if (SB.App && SB.App.refreshStatus) SB.App.refreshStatus();
  }
  function clearServerLogView() {
    if (!S.current) return;
    SB.modalConfirm(t("confirm_title"), t("confirm_clear_server"), function () {
      return SB.api("/log/clear", { method: "POST", body: withSid(addrBody(S.current)), headers: lockedHeaders() }).then(function (r) {
        if (r.status === 200) { SB.toast(t("saved")); loadHistory(false).then(function () { if (S.current) openWS(); }); }
        else SB.toast(SB.jerr(r));
      });
    }, { danger: true });
  }
  function termLayoutInfo() {
    if (!S.term || !ui.wrap) return { ok: false, cols: 0, rows: 0, w: 0, h: 0 };
    var cols = S.term.isXterm ? (S.term.term && S.term.term.cols) : S.term.cols;
    var rows = S.term.isXterm ? (S.term.term && S.term.term.rows) : S.term.rows;
    cols = cols | 0; rows = rows | 0;
    var box = null;
    if (S.term.isXterm && S.term.term && S.term.term.element) {
      try { box = S.term.term.element.querySelector(".xterm-screen"); } catch (e) {}
    }
    if (!box) box = ui.wrap;
    var w = box ? box.clientWidth : 0, h = box ? box.clientHeight : 0;
    return { ok: !!(w >= 200 && h >= 100 && cols >= 40 && rows >= 5), cols: cols, rows: rows, w: w, h: h };
  }
  function recordSizeDecision(name, rec) {
    var ts = Date.now();
    var out = {
      ts: ts, at: new Date(ts).toISOString(), channel: name,
      entry: rec.entry || "menu", state: rec.state || "unknown",
      sent: !!rec.sent, rows: rec.rows || 0, cols: rec.cols || 0, reason: rec.reason || ""
    };
    if (rec.requested_cols !== undefined) out.requested_cols = rec.requested_cols;
    if (rec.requested_rows !== undefined) out.requested_rows = rec.requested_rows;
    if (rec.error) out.error = rec.error;
    try { localStorage.setItem("sb_size_decision_" + name, JSON.stringify(out)); } catch (e) {}
    try { if (window.console && console.debug) console.debug("size-sync", out); } catch (e) {}
    return out;
  }
  function serialSyncReadiness(name) {
    var ch = chOf(name);
    if (!ch || isLink(ch)) return { ok: true, reason: t("ctx_sync_size") };
    if (!ch.connected) return { ok: false, reason: t("sync_size_offline") };
    var probe = SB.App.probeOf(name);
    var st = (probe && probe.state) || "unknown";
    if (st !== "shell") return { ok: false, reason: t("sync_size_shell_only", { state: st }) };
    if (linePending(name)) return { ok: false, reason: t("sync_size_linebuf") };
    var layout = termLayoutInfo();
    if (!layout.ok) return { ok: false, reason: t("sync_size_not_ready") };
    return { ok: true, reason: t("ctx_sync_size") };
  }
  function updateSyncSizeButton() {
    if (!ui.syncSizeBtn) return;
    var ch = chOf();
    if (!ch) { ui.syncSizeBtn.disabled = true; ui.syncSizeBtn.title = t("select_channel_first"); return; }
    var info = isLink(ch) ? { ok: true, reason: t("ctx_sync_size") } : serialSyncReadiness(S.current);
    ui.syncSizeBtn.disabled = !info.ok;
    ui.syncSizeBtn.title = info.reason;
  }
  function syncLinkSize(name, entry) {
    var layout = termLayoutInfo();
    if (!layout.ok) {
      recordSizeDecision(name, { entry: entry, state: "ssh", sent: false, rows: layout.rows, cols: layout.cols, reason: "notready" });
      SB.toast(t("sync_size_not_ready"));
      return Promise.resolve();
    }
    var cols = layout.cols, rows = layout.rows;
    return SB.api("/resize", { method: "POST", body: withSid(addrBody(name, { cols: cols, rows: rows })), headers: lockedHeaders() }).then(function (r) {
      if (r.status === 200) {
        var aw = (r.data && r.data.width) || cols, ah = (r.data && r.data.height) || rows;
        recordSizeDecision(name, { entry: entry, state: "ssh", sent: true, cols: aw, rows: ah, requested_cols: cols, requested_rows: rows, reason: "ok" });
        SB.toast(t("sync_size_sent", { cols: aw, rows: ah }));
        if (SB.App && SB.App.refreshStatus) SB.App.refreshStatus();
      } else {
        var msg = SB.jerr(r);
        recordSizeDecision(name, { entry: entry, state: "ssh", sent: false, cols: cols, rows: rows, reason: "http_" + r.status, error: msg });
        SB.toast(msg);
      }
    }).catch(function () {
      recordSizeDecision(name, { entry: entry, state: "ssh", sent: false, cols: cols, rows: rows, reason: "network" });
      SB.toast(t("error"));
    });
  }
  function syncSerialSize(name, entry) {
    var ch = chOf(name);
    if (!ch || isLink(ch)) return Promise.resolve();
    var layout = termLayoutInfo();
    var rows = Math.max(5, Math.min(300, layout.rows | 0));
    var probe0 = SB.App.probeOf(name);
    var knownState = (probe0 && probe0.state) || (ch.connected ? "unknown" : "disconnected");
    if (sizeSyncBusy[name]) {
      recordSizeDecision(name, { entry: entry, state: knownState, sent: false, rows: rows, cols: 80, reason: "busy" });
      SB.toast(t("sync_size_throttle"));
      return Promise.resolve();
    }
    if (!ch.connected) {
      recordSizeDecision(name, { entry: entry, state: knownState, sent: false, rows: rows, cols: 80, reason: "offline" });
      SB.toast(t("sync_size_offline"));
      return Promise.resolve();
    }
    if (linePending(name)) {
      recordSizeDecision(name, { entry: entry, state: knownState, sent: false, rows: rows, cols: 80, reason: "linebuf" });
      SB.toast(t("sync_size_linebuf"));
      return Promise.resolve();
    }
    if (!layout.ok) {
      recordSizeDecision(name, { entry: entry, state: knownState, sent: false, rows: rows, cols: 80, reason: "notready" });
      SB.toast(t("sync_size_not_ready"));
      return Promise.resolve();
    }
    if (Date.now() - (sizeSyncLastSent[name] || 0) < 3000) {
      recordSizeDecision(name, { entry: entry, state: knownState, sent: false, rows: rows, cols: 80, reason: "throttle" });
      SB.toast(t("sync_size_throttle"));
      return Promise.resolve();
    }
    sizeSyncBusy[name] = true;
    var cleanup = function () { sizeSyncBusy[name] = false; };
    return SB.api("/agent/probe?" + addrQuery(name)).then(function (r) {
      if (r.status !== 200 || !r.data) {
        var msg = r.status === 200 ? t("error") : SB.jerr(r);
        recordSizeDecision(name, { entry: entry, state: "unknown", sent: false, rows: rows, cols: 80, reason: "probe_" + r.status, error: msg });
        SB.toast(msg);
        return;
      }
      var probe = r.data, st = probe.state || "unknown";
      if (!probe.connected || st !== "shell") {
        recordSizeDecision(name, { entry: entry, state: st, sent: false, rows: rows, cols: 80, reason: "state:" + st });
        SB.toast(t("sync_size_shell_only", { state: st }));
        return;
      }
      if (linePending(name)) {
        recordSizeDecision(name, { entry: entry, state: st, sent: false, rows: rows, cols: 80, reason: "linebuf" });
        SB.toast(t("sync_size_linebuf"));
        return;
      }
      var layout2 = termLayoutInfo();
      if (!layout2.ok) {
        recordSizeDecision(name, { entry: entry, state: st, sent: false, rows: rows, cols: 80, reason: "notready" });
        SB.toast(t("sync_size_not_ready"));
        return;
      }
      if (Date.now() - (sizeSyncLastSent[name] || 0) < 3000) {
        recordSizeDecision(name, { entry: entry, state: st, sent: false, rows: rows, cols: 80, reason: "throttle" });
        SB.toast(t("sync_size_throttle"));
        return;
      }
      rows = Math.max(5, Math.min(300, layout2.rows | 0));
      var cmd = "stty cols 80 rows " + rows + "\r";
      return SB.api("/write", { method: "POST", body: addrBody(name, { data: cmd }) }).then(function (wr) {
        if (wr.status === 200 || wr.status === 202) {
          sizeSyncLastSent[name] = Date.now();
          recordSizeDecision(name, { entry: entry, state: st, sent: true, rows: rows, cols: 80, reason: "ok" });
          SB.toast(t("sync_size_serial_sent", { rows: rows }));
          if (SB.App && SB.App.refreshStatus) SB.App.refreshStatus();
        } else {
          var wmsg = SB.jerr(wr);
          recordSizeDecision(name, { entry: entry, state: st, sent: false, rows: rows, cols: 80, reason: "write_" + wr.status, error: wmsg });
          SB.toast(wmsg);
        }
      });
    }).catch(function () {
      recordSizeDecision(name, { entry: entry, state: "unknown", sent: false, rows: rows, cols: 80, reason: "network" });
      SB.toast(t("error"));
    }).then(cleanup, cleanup);
  }
  function syncTermSize(entry) {
    if (!S.current || !S.term) return Promise.resolve();
    var ch = chOf(); if (!ch) return Promise.resolve();
    entry = entry || "menu";
    if (isLink(ch)) return syncLinkSize(S.current, entry);
    return syncSerialSize(S.current, entry);
  }
  function resetFont() {
    var delta = 14 - S.fontSize;
    if (delta) changeFont(delta); else { if (S.term) S.term.setFontSize(14); setTermSizes(); }
  }
  function showContextMenu(ev) {
    ev.preventDefault();
    if (!S.current) return;
    var cm = $("ctx-menu"); if (!cm || !SB.ctxMenu) return;
    var ch = chOf(), link = isLink(ch);
    var probe = S.current ? SB.App.probeOf(S.current) : null;
    var isShell = !!(probe && probe.state === "shell");
    var M = SB.ctxMenu;
    var add = M.add, sep = M.sep, group = M.group;
    M.open(cm, function (m) {
      var sel = termSelectionText();
      var serialSyncInfo = link ? { ok: true, reason: t("ctx_sync_size") } : serialSyncReadiness(S.current);
      M.hint(m, (S.current || "") + " · " + t("ctx_terminal"));
      add(m, t("ctx_copy_sel") + (sel ? "" : " " + t("ctx_no_sel")), copySelection, { disabled: !sel });
      add(m, t("ctx_copy_all"), copyAllText);
      add(m, t("paste"), pasteFromClipboard);
      add(m, t("ctx_find_ellipsis"), openFind);
      add(m, t("ctx_clear_local"), function () { if (S.term) { S.term.reset(); measureSizes(); focusTerm(); } });
      sep(m);
      add(m, t("ctx_reconnect_log"), reconnectAndReload);
      add(m, t("ctx_sync_size"), function () { syncTermSize("context"); }, { disabled: !serialSyncInfo.ok, title: serialSyncInfo.reason });
      add(m, t("ctx_sub_display"), null, { submenu: function (s) {
        [["raw", t("mode_raw")], ["ascii", t("mode_ascii")], ["hex", t("mode_hex")], ["mixed", t("mode_mixed")]].forEach(function (x) {
          add(s, x[1], function () { setDisplayMode(x[0]); }, { checked: S.displayMode === x[0] });
        });
        sep(s);
        add(s, t("ctx_toggle_ts"), function () { toggleCfg("timestamp"); }, { checked: !!(ch && ch.timestamp) });
        add(s, t("ctx_toggle_disk"), function () { toggleDisk(); }, { checked: !!(ch && ch.log_disk_active) });
        add(s, t("ctx_local_echo"), function () { toggleLocalEcho(); }, { checked: !!S.localEcho });
        sep(s);
        add(s, t("ctx_font_up"), function () { changeFont(1); });
        add(s, t("ctx_font_dn"), function () { changeFont(-1); });
        add(s, t("ctx_font_reset"), resetFont);
        sep(s);
        add(s, t("ctx_fullscreen_toggle") + (document.body.classList.contains("term-focus") ? " · " + t("exit_fullscreen_term") : ""), termFullscreen);
      } });
      add(m, t("ctx_sub_logs"), null, { submenu: function (s) {
        add(s, t("ctx_reload_full"), function () { loadHistory(true); });
        add(s, t("stty"), function () {
          SB.modalConfirm("stty sane", t("stty_confirm"), function () { runCommand("stty sane"); });
        }, { disabled: !isShell, title: isShell ? t("stty_confirm") : t("stty_shell_only_title", { state: (probe && probe.state) || "unknown" }) });
        add(s, t("ctx_clear_server_item"), clearServerLogView);
        sep(s);
        add(s, t("download_log"), function () { if (!S.current) return; SB.downloadAuth("/log/download?" + addrQuery(S.current, "view=1"), S.current + "-view.log"); });
        add(s, t("download_raw"), function () { if (!S.current) return; SB.downloadAuth("/log/download?" + addrQuery(S.current, "raw=1"), S.current + "-raw.log"); });
      } });
      add(m, t("ctx_sub_send"), null, { submenu: function (s) {
        if (link) {
          add(s, t("ctx_send_raw"), function () { startSendFile("raw"); });
        } else {
          [["xmodem", t("ctx_send_xmodem")], ["ymodem", t("ctx_send_ymodem")], ["kermit", t("ctx_send_kermit")],
           ["srec", t("ctx_send_srec")], ["zmodem", t("ctx_send_zmodem")], ["raw", t("ctx_send_raw")]].forEach(function (x) {
            add(s, x[1], function () { startSendFile(x[0]); });
          });
        }
        add(s, t("send_keys"), openSendKeys);
        sep(s);
        add(s, t("upload_board"), uploadBoard);
        add(s, t("upload_common"), uploadCommon);
      } });
      if (!link) {
        add(m, t("ctx_sub_serial"), null, { submenu: function (s) {
          add(s, ch.want_open ? t("ch_close_serial") : t("ch_open_serial"), openOrCloseSerial);
          add(s, t("send_break"), function () { return sendSerialBreak(null, S.current); });
        } });
      }
      add(m, t("ctx_sub_session"), null, { submenu: function (s) {
        add(s, t("ch_edit_channel"), function () { openChannelConfig(S.current); });
        add(s, t("settings_refresh_status"), function () { SB.App.refreshStatus(); });
        add(s, t("ctx_copy_ssh"), function () { if (SB.App && SB.App.copySshCommand) SB.App.copySshCommand(S.current, link, ch); });
        if (ch && ch.agent_lock) {
          sep(s);
          group(s, t("ctx_group_lock"));
          add(s, t("unlock"), function () {
            var lk = ch.agent_lock;
            SB.modalConfirm(t("confirm_title"), t("unlock_confirm"), function () {
              return SB.api("/unlock", { method: "POST", body: addrBody(S.current, { session_id: lk.session_id }), headers: { "X-Agent-Session": lk.session_id } }).then(function (r) {
                if (r.status === 200) { SB.toast(t("unlocked")); SB.App.refreshStatus(); } else SB.toast(SB.jerr(r));
              });
            });
          });
        }
      } });
    }, ev.clientX, ev.clientY);
  }

  // ---------- Render ----------
  function updateToolbarState() {
    var ch = chOf();
    var btnOpen = $("btn-serial-open");
    if (btnOpen) {
      btnOpen.style.display = ch && !isLink(ch) ? "" : "none";
      if (ch) btnOpen.textContent = ch.want_open ? t("close_serial") : t("open_serial");
    }
    var btnCfg = $("btn-channel-config");
    if (btnCfg) {
      btnCfg.textContent = settingsOpen ? t("settings_collapse") + " ▴" : t("settings_expand") + " ▾";
      btnCfg.setAttribute("aria-expanded", settingsOpen ? "true" : "false");
      btnCfg.setAttribute("aria-label", settingsOpen ? t("settings_collapse") : t("settings_expand"));
      btnCfg.title = t("settings_title");
    }
    if (ui.sttyBtn) {
      var probe = S.current ? SB.App.probeOf(S.current) : null;
      var isShell = probe && (probe.state === "shell");
      ui.sttyBtn.disabled = !isShell;
      ui.sttyBtn.title = isShell ? t("stty_confirm") : t("stty_shell_only_title", { state: (probe && probe.state) || "unknown" });
    }
    if (ui.breakBtn) {
      var serialCh = !!(ch && !isLink(ch));
      ui.breakBtn.style.display = serialCh ? "" : "none";
      ui.breakBtn.disabled = !serialCh;
      var sec = ui.breakBtn.closest ? ui.breakBtn.closest(".more-section, .more-fold") : null;
      if (sec) sec.style.display = serialCh ? "" : "none";
    }
    if (ui.syncSizeBtn) updateSyncSizeButton();
    if (ui.sendBtn) ui.sendBtn.disabled = !S.current || sendBusy;
    if (ui.protoSel) {
      var link = isLink(ch);
      var want = link ? ["raw"] : ["xmodem", "ymodem", "kermit", "srec", "zmodem", "raw"];
      var sig = want.join(",");
      var keep = ui.protoSel.value || protoByChannel[S.current] || "raw";
      if (ui.protoSel.dataset.sig !== sig) {
        ui.protoSel.dataset.sig = sig;
        SB.clear(ui.protoSel);
        want.forEach(function (p) { ui.protoSel.appendChild(el("option", { value: p, text: p })); });
      }
      ui.protoSel.value = want.indexOf(keep) >= 0 ? keep : "raw";
      if (link) ui.protoSel.title = t("protocol_only_raw"); else ui.protoSel.title = t("protocol");
    }
    var dot = $("dash-conn-dot"); if (dot) dot.classList.toggle("ok", !!(ch && ch.connected));
    document.querySelectorAll(".dash-bar button, .dash-more-menu button, .dash-bar select, .dash-more-menu select").forEach(function (n) {
      if (n.id === "btn-channel-config" || n.id === "btn-serial-open" || n.id === "btn-delete-channel") {
        if (!ch) n.disabled = true; else n.disabled = false;
      } else if (n.dataset.needChannel === "1") n.disabled = !ch;
    });
  }
  function updateStatusBar() {
    if (!ui.statusBar) return;
    var ch = chOf() || { name: S.current || "-" };
    var probe = S.current ? SB.App.probeOf(S.current) : null;
    var lock = ch.agent_lock ? t("lock_held") + ":" + ch.agent_lock.session_id : t("no_lock");
    var err = ch.last_shell_error || ch.last_serial_error || "";
    SB.clear(ui.statusBar);
    var wsKey = S.wsStateKey || "polling";
    var wsLabel = wsKey === "ready" ? t("ws_ready") : wsKey === "connecting" ? t("connecting") : t("ws_closed");
    var parts = [
      ch.connected ? t("online") : t("offline"),
      "RX " + SB.fmtBytes(ch.rx_bytes || 0), "TX " + SB.fmtBytes(ch.tx_bytes || 0),
      wsLabel
    ];
    parts.forEach(function (p) { ui.statusBar.appendChild(el("span", { text: p })); });
    var cur = S.term ? S.term.getCursor() : { row: 1, col: 1 };
    ui.statusBar.appendChild(el("span", {}, [el("span", { text: "pos\u00a0" }), el("span", { id: "sb-cursor", text: cur.row + ":" + cur.col })]));
    ui.statusBar.appendChild(el("span", { text: lock }));
    if (probe && probe.state) ui.statusBar.appendChild(el("span", { text: "probe:" + probe.state }));
    if (err) ui.statusBar.appendChild(el("span", { class: "status-err", text: err }));
  }
  function onStatus() {
    syncPauseFromStatus();
    buildQuickControls(); updateToolbarState(); updateStatusBar(); refreshStats(); updateSettingsSummary(); syncSettingsForm();
    if ($("term-ch")) $("term-ch").textContent = S.current || t("no_channel");
  }
  function refreshAgentState() {
    return SB.App.loadAgentState().then(function () { updateToolbarState(); updateStatusBar(); });
  }
  function parityShort(v) { return ({ none: "N", even: "E", odd: "O", mark: "M", space: "S" })[v] || "N"; }
  function flowShort(v) {
    if (v === "rtscts") return "RTS/CTS";
    if (v === "xonxoff") return "XON/XOFF";
    if (v === "none" || !v) return t("flow_none");
    return String(v);
  }
  function updateSettingsSummary() {
    if (!ui.settingsSummary) return;
    var ch = chOf();
    if (!ch) { ui.settingsSummary.textContent = t("settings_no_channel"); return; }
    var parts = [];
    if (isLink(ch)) {
      var who = ch.target_username ? ch.target_username + "@" : "";
      parts.push(who + (ch.target_host || "?") + ":" + (ch.target_port || 22));
      if (ch.discoverable) parts.push(t("scan_discoverable"));
    } else {
      parts.push(ch.serial_device || ch.device || "?");
      parts.push(String(ch.baudrate || 115200) + " " + String(ch.databits || 8) + parityShort(ch.parity) + String(ch.stopbits || 1));
      if (ch.flowcontrol && ch.flowcontrol !== "none") parts.push(flowShort(ch.flowcontrol));
    }
    if (ch.timestamp) parts.push(t("timestamp"));
    if (ch.log_disk_active) parts.push(t("disk_log"));
    if (ch.agent_lock) parts.push(t("lock_held") + ":" + ch.agent_lock.session_id);
    if (ch.agent_pause && ch.agent_pause.paused) parts.push(t("pause_agent"));
    ui.settingsSummary.textContent = parts.join(" · ");
    ui.settingsSummary.title = t("settings_summary_prefix") + " · " + parts.join(" · ");
  }
  function cbInput(box) { return box && box.querySelector ? box.querySelector("input") : null; }
  function syncSettingsForm() {
    var f = ui.settingsForm, ch = chOf();
    if (!f || !ch || f.channel !== S.current) return;
    function setVal(el, val) {
      if (!el || el === document.activeElement || el._sbDirty) return;
      el.value = val;
    }
    function setCb(box, val) {
      var inp = cbInput(box);
      if (!inp || inp === document.activeElement || inp._sbDirty) return;
      inp.checked = !!val;
    }
    var link = isLink(ch);
    if (link) {
      setVal(f.host, ch.target_host || "");
      setVal(f.port, ch.target_port || 22);
      setVal(f.user, ch.target_username || "");
      setCb(f.disc, !!ch.discoverable);
      setCb(f.ts, !!ch.timestamp);
    } else {
      var bSel = f.baud && f.baud._select, bCus = f.baud && f.baud._custom;
      if (f.baud && typeof f.baud.setValue === "function" && !(bSel && bSel._sbDirty) && !(bCus && bCus._sbDirty) && bSel !== document.activeElement && bCus !== document.activeElement) {
        f.baud.setValue(ch.baudrate || 115200);
      }
      setVal(f.db, String(ch.databits || 8));
      setVal(f.par, ch.parity || "none");
      setVal(f.stop, String(ch.stopbits || 1));
      setVal(f.flow, ch.flowcontrol || "none");
      setCb(f.sts, !!ch.timestamp);
      setCb(f.dtr, ch.dtr !== false);
      setCb(f.rts, ch.rts !== false);
    }
  }
  function syncDashSettingsUI() {
    if (!ui.settingsPanel) return;
    ui.settingsPanel.classList.toggle("open", settingsOpen);
    if (ui.settingsBody) {
      ui.settingsBody.classList.toggle("hidden", !settingsOpen);
      ui.settingsBody.setAttribute("aria-hidden", settingsOpen ? "false" : "true");
    }
    if (ui.settingsStrip) ui.settingsStrip.setAttribute("aria-expanded", settingsOpen ? "true" : "false");
    if (ui.settingsPanel.querySelector) {
      var caret = ui.settingsPanel.querySelector(".settings-caret");
      if (caret) caret.textContent = settingsOpen ? "▾" : "▸";
    }
    var topBtn = $("btn-channel-config");
    if (topBtn) {
      topBtn.textContent = settingsOpen ? t("settings_collapse") + " ▴" : t("settings_expand") + " ▾";
      topBtn.setAttribute("aria-expanded", settingsOpen ? "true" : "false");
      topBtn.setAttribute("aria-label", settingsOpen ? t("settings_collapse") : t("settings_expand"));
    }
    if (ui.settingsPanel.querySelector) {
      var caret = ui.settingsPanel.querySelector(".settings-caret");
      if (caret) caret.textContent = settingsOpen ? "▾" : "▸";
    }
    if (S.term) setTimeout(setTermSizes, 0);
  }
  function toggleDashSettings(force) {
    if (!S.current && !ui.settingsPanel) return;
    if (!ui.settingsPanel) return;
    settingsOpen = typeof force === "boolean" ? force : !settingsOpen;
    syncDashSettingsUI();
  }
  function buildSettingsPanel(ch) {
    var link = isLink(ch);
    var summary = el("span", { class: "settings-summary", id: "dash-settings-summary" });
    var strip = el("div", {
      class: "settings-strip", role: "button", tabindex: "0", "aria-label": t("settings_title"),
      "aria-expanded": settingsOpen ? "true" : "false", "aria-controls": "dash-settings-body",
      onclick: function () { toggleDashSettings(); },
      onkeydown: function (ev) { if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); toggleDashSettings(); } }
    }, [
      el("span", { class: "settings-caret", text: settingsOpen ? "▾" : "▸", "aria-hidden": "true" }),
      el("span", { class: "settings-title", text: t("settings_title") }),
      summary
    ]);
    var body = el("div", { class: "settings-body" + (settingsOpen ? "" : " hidden"), id: "dash-settings-body", "aria-hidden": settingsOpen ? "false" : "true" });
    ui.settingsForm = { channel: S.current, link: link };
    var markDirty = function (ev) {
      var tg = ev.target;
      if (!tg || !tg.matches || !tg.matches("input,select")) return;
      tg._sbDirty = true;
    };
    body.addEventListener("input", markDirty);
    body.addEventListener("change", markDirty);
    function clearDirty() {
      body.querySelectorAll("input,select").forEach(function (n) { n._sbDirty = false; });
    }
    function sec(title, kids) {
      var nodes = [el("div", { class: "settings-sec-title", text: title })];
      (kids || []).forEach(function (k) { if (k) nodes.push(k); });
      return el("div", { class: "settings-sec" }, nodes);
    }
    function grid(fields) { return el("div", { class: "settings-grid" }, fields); }
    function showMsg(node, msg) { node.textContent = msg; node.style.display = "block"; }
    function hideMsg(node) { node.textContent = ""; node.style.display = "none"; }

    if (!ch) {
      body.appendChild(el("div", { class: "settings-empty muted", text: t("settings_no_channel") }));
    } else if (link) {
      var host = SB.input(ch.target_host || "", { placeholder: "172.16.38.96" });
      var port = SB.input(ch.target_port || 22, { type: "number" });
      var user = SB.input(ch.target_username || "");
      var pass = SB.input("", { type: "password", placeholder: t("keep_password_placeholder") });
      var disc = SB.checkbox(!!ch.discoverable, "");
      var ts = SB.checkbox(!!ch.timestamp, "");
      ui.settingsForm.host = host; ui.settingsForm.port = port; ui.settingsForm.user = user; ui.settingsForm.disc = disc; ui.settingsForm.ts = ts;
      var linkMsg = SB.formMsg();
      var btnLinkSave = el("button", {
        class: "btn small primary", id: "btn-settings-save", type: "button", text: t("settings_save_apply"),
        onclick: function () {
          hideMsg(linkMsg);
          var p = parseInt(port.value, 10);
          if (!host.value.trim()) { showMsg(linkMsg, t("host_required")); host.focus(); return; }
          if (isNaN(p) || p < 1 || p > 65535) { showMsg(linkMsg, t("port_invalid")); port.focus(); return; }
          var payload = { link: S.current, target_host: host.value.trim(), target_port: p, target_username: user.value, discoverable: disc.querySelector("input").checked, timestamp: ts.querySelector("input").checked, session_id: S.sid };
          if (pass.value) payload.target_password = pass.value;
          btnLinkSave.disabled = true;
          SB.api("/link/configure", { method: "POST", body: payload, headers: lockedHeaders() }).then(function (r) {
            if (r.status === 200) {
              SB.toast(t("config_saved")); pass.value = ""; clearDirty(); updateSettingsSummary(); SB.App.refreshStatus(); return;
            }
            showMsg(linkMsg, SB.jerr(r));
          }).catch(function () { showMsg(linkMsg, t("error")); }).then(function () { btnLinkSave.disabled = false; });
        }
      });
      body.appendChild(sec(t("settings_link_section"), [
        grid([
          SB.field(t("target_host"), host, { name: "target_host" }), SB.field(t("target_port"), port, { name: "target_port" }),
          SB.field(t("username"), user, { name: "target_username" }), SB.field(t("password"), pass, { name: "target_password", help: t("keep_password_help") }),
          SB.field(t("scan_discoverable"), disc, { name: "discoverable" }), SB.field(t("timestamp"), ts, { name: "timestamp" })
        ]),
        el("div", { class: "settings-actions" }, [btnLinkSave]),
        linkMsg
      ]));
      body.appendChild(sec(t("settings_runtime_section"), [
        el("div", { class: "settings-actions" }, [
          el("button", { class: "btn small", type: "button", text: t("reconnect"), onclick: function () { reconnectChannel(); } }),
          el("button", { class: "btn small", type: "button", text: t("ctx_sync_size"), onclick: function () { syncTermSize("settings"); } }),
          el("button", { class: "btn small", type: "button", text: t("settings_refresh_status"), onclick: function () { SB.App.refreshStatus(); } }),
          el("button", { class: "btn small", type: "button", text: t("send_keys"), onclick: openSendKeys })
        ]),
        el("div", { class: "settings-hint muted", text: t("settings_hint") })
      ]));
    } else {
      var baud = SB.baudSelect(ch.baudrate || 115200);
      var db = SB.select(String(ch.databits || 8), [5, 6, 7, 8].map(function (n) { return { value: String(n), label: t("bits_n", { n: n }) }; }));
      var par = SB.select(ch.parity || "none", SB.parityOptions());
      var stop = SB.select(String(ch.stopbits || 1), SB.stopOptions());
      var flow = SB.select(ch.flowcontrol || "none", SB.flowOptions());
      var dtr = SB.checkbox(ch.dtr !== false, "");
      var rts = SB.checkbox(ch.rts !== false, "");
      var sts = SB.checkbox(!!ch.timestamp, "");
      ui.settingsForm.baud = baud; ui.settingsForm.db = db; ui.settingsForm.par = par; ui.settingsForm.stop = stop; ui.settingsForm.flow = flow;
      ui.settingsForm.sts = sts; ui.settingsForm.dtr = dtr; ui.settingsForm.rts = rts;
      var serialMsg = SB.formMsg();
      var btnSerialSave = el("button", {
        class: "btn small primary", id: "btn-settings-save", type: "button", text: t("settings_save_apply"),
        onclick: function () {
          hideMsg(serialMsg);
          var raw = SB.controlValue(baud), num = parseInt(raw, 10);
          if (!isFinite(num) || String(num) !== String(raw).trim() || num < 50 || num > 10000000) {
            showMsg(serialMsg, t("baud_invalid")); return;
          }
          var payload = withSid({
            board: S.current, baudrate: num, databits: parseInt(db.value, 10), parity: par.value,
            stopbits: stop.value, flowcontrol: flow.value,
            timestamp: sts.querySelector("input").checked, dtr: dtr.querySelector("input").checked, rts: rts.querySelector("input").checked,
            persist: true
          });
          btnSerialSave.disabled = true;
          SB.api("/serial/configure", { method: "POST", body: payload, headers: lockedHeaders() }).then(function (r) {
            if (r.status === 200) { SB.toast(t("config_saved")); clearDirty(); updateSettingsSummary(); SB.App.refreshStatus(); return; }
            showMsg(serialMsg, SB.jerr(r));
          }).catch(function () { showMsg(serialMsg, t("error")); }).then(function () { btnSerialSave.disabled = false; });
        }
      });
      body.appendChild(sec(t("settings_serial_section"), [
        grid([
          SB.field(t("baudrate"), baud, { name: "baudrate" }), SB.field(t("databits"), db, { name: "databits" }),
          SB.field(t("parity"), par, { name: "parity" }), SB.field(t("stopbits"), stop, { name: "stopbits" }),
          SB.field(t("flowcontrol"), flow, { name: "flowcontrol" }),
          SB.field(t("timestamp"), sts, { name: "timestamp" }),
          SB.field(t("dtr_initial"), dtr, { name: "dtr" }), SB.field(t("rts_initial"), rts, { name: "rts" })
        ]),
        el("div", { class: "settings-actions" }, [btnSerialSave]),
        serialMsg
      ]));
      var dtrMode = SB.select("keep", [{ value: "keep", label: t("line_keep") }, { value: "high", label: t("line_set") }, { value: "low", label: t("line_clear") }]);
      var rtsMode = SB.select("keep", [{ value: "keep", label: t("line_keep") }, { value: "high", label: t("line_set") }, { value: "low", label: t("line_clear") }]);
      var ctlMsg = SB.formMsg();
      var btnLines = el("button", {
        class: "btn small", type: "button", text: t("apply_lines"),
        onclick: function () {
          hideMsg(ctlMsg);
          var payload = withSid({ board: S.current });
          if (dtrMode.value !== "keep") payload.dtr = dtrMode.value === "high";
          if (rtsMode.value !== "keep") payload.rts = rtsMode.value === "high";
          if (payload.dtr === undefined && payload.rts === undefined) { showMsg(ctlMsg, t("lines_need_one")); return; }
          btnLines.disabled = true;
          SB.api("/serial/lines", { method: "POST", body: payload, headers: lockedHeaders() }).then(function (r) {
            if (r.status === 200) { SB.toast(t("lines_sent")); dtrMode.value = "keep"; rtsMode.value = "keep"; SB.App.refreshStatus(); return; }
            showMsg(ctlMsg, SB.jerr(r));
          }).catch(function () { showMsg(ctlMsg, t("error")); }).then(function () { btnLines.disabled = false; });
        }
      });
      var btnBreak = el("button", { class: "btn small", type: "button", text: t("send_break"), title: t("send_break_title"), onclick: function () { sendSerialBreak(this, S.current); } });
      body.appendChild(sec(t("settings_runtime_section"), [
        grid([
          SB.field("DTR · " + t("line_runtime"), dtrMode, { name: "dtr_mode" }),
          SB.field("RTS · " + t("line_runtime"), rtsMode, { name: "rts_mode" })
        ]),
        el("div", { class: "settings-actions" }, [
          btnLines, btnBreak,
          el("button", { class: "btn small", type: "button", text: t("settings_refresh_status"), onclick: function () { SB.App.refreshStatus(); } }),
          el("button", { class: "btn small", type: "button", text: t("send_keys"), onclick: openSendKeys })
        ]),
        ctlMsg,
        el("div", { class: "settings-hint muted", text: t("serial_runtime_help") })
      ]));
    }

    var lockBox = el("div", { id: "lock-panel", class: "lock-panel" });
    var commonActions = el("div", { class: "settings-actions" }, [
      ch ? el("button", { class: "btn small", type: "button", text: t("settings_open_modal"), onclick: function () { openChannelConfig(S.current); } }) : null,
      ch ? el("button", { class: "btn small danger", id: "btn-settings-delete", type: "button", text: t("ch_delete"), onclick: deleteChannel }) : null
    ]);
    body.appendChild(sec(t("settings_lock_section"), [lockBox, commonActions]));
    var panel = el("div", { class: "dash-settings" + (settingsOpen ? " open" : ""), id: "dash-settings" }, [strip, body]);
    ui.settingsSummary = summary; ui.settingsStrip = strip; ui.settingsBody = body; ui.settingsPanel = panel;
    updateSettingsSummary();
    syncSettingsForm();
    return panel;
  }
  function render(root) {
    if (!root) return;
    if (!root.querySelector(".dash")) cleanup();
    ui.root = root;
    startAutoWatch();
    SB.clear(root);
    var ch = chOf();

    var btnOpen = el("button", { class: "btn small primary", id: "btn-serial-open", type: "button", text: t("open_serial"), onclick: openOrCloseSerial });
    var btnReconnect = el("button", { class: "btn small", type: "button", text: t("reconnect"), "data-need-channel": "1", onclick: reconnectChannel });
    var btnCfg = el("button", { class: "btn small", id: "btn-channel-config", type: "button", text: t("settings_title"), title: t("settings_hint"), "aria-expanded": "false", onclick: toggleDashSettings });
    var btnDelete = el("button", { class: "btn small danger", id: "btn-delete-channel", type: "button", text: t("delete"), onclick: deleteChannel });
    var btnReload = el("button", { class: "btn small", type: "button", text: t("reload_history"), onclick: function () { loadHistory(false).then(function () { if (S.current) { openWS(); focusTerm(); } }); } });
    var btnFull = el("button", { class: "btn small", type: "button", text: t("full_history"), onclick: function () { loadHistory(true); } });
    var btnClearLocal = el("button", { class: "btn small", type: "button", text: t("clear_view"), onclick: function () { if (S.term) { S.term.reset(); updateCursor(); focusTerm(); } } });
    var btnClearServer = el("button", { class: "btn small danger", type: "button", text: t("clear_server"), onclick: function () {
      if (!S.current) return;
      SB.modalConfirm(t("confirm_title"), t("confirm_clear_server"), function () {
        return SB.api("/log/clear", { method: "POST", body: withSid(addrBody(S.current)), headers: lockedHeaders() }).then(function (r) {
          if (r.status === 200) { SB.toast(t("saved")); loadHistory(false).then(function () { if (S.current) openWS(); }); }
          else SB.toast(SB.jerr(r));
        });
      }, { danger: true });
    } });
    var btnDl = el("button", { class: "btn small", type: "button", text: t("download_log"), onclick: function () { if (!S.current) return; SB.downloadAuth("/log/download?" + addrQuery(S.current, "view=1"), S.current + "-view.log"); } });
    var btnDlRaw = el("button", { class: "btn small", type: "button", text: t("download_raw"), onclick: function () { if (!S.current) return; SB.downloadAuth("/log/download?" + addrQuery(S.current, "raw=1"), S.current + "-raw.log"); } });

    ui.protoSel = el("select", { class: "input small-input", title: t("protocol"), "aria-label": t("protocol"),
      onchange: function () { if (S.current) protoByChannel[S.current] = ui.protoSel.value; } });
    ui.sendBtn = el("button", { class: "btn small", type: "button", text: t("send_file"), onclick: startSendFile });
    ui.sendStatus = el("div", { id: "send-file-status", class: "send-status muted" });
    var btnKeys = el("button", { class: "btn small", type: "button", text: t("send_keys"), onclick: openSendKeys });
    var btnUpload = el("button", { class: "btn small", type: "button", text: t("upload_common"), onclick: uploadCommon });
    var btnUploadBoard = el("button", { class: "btn small", type: "button", text: t("ctx_upload_board"), onclick: uploadBoard });
    var btnFind = el("button", { class: "btn small", type: "button", text: t("find"), onclick: openFind });
    var btnCopy = el("button", { class: "btn small", type: "button", text: t("copy_local"), onclick: copyLocal });
    var btnFontDec = el("button", { class: "btn small", type: "button", text: "A−", title: t("font_dec"), "aria-label": t("font_dec"), onclick: function () { changeFont(-1); } });
    var btnFontInc = el("button", { class: "btn small", type: "button", text: "A+", title: t("font_inc"), "aria-label": t("font_inc"), onclick: function () { changeFont(1); } });
    var modeSel = SB.select(S.displayMode, [
      { value: "raw", label: t("mode_raw") }, { value: "ascii", label: t("mode_ascii") },
      { value: "hex", label: t("mode_hex") }, { value: "mixed", label: t("mode_mixed") }
    ]);
    modeSel.title = t("display_mode"); modeSel.setAttribute("aria-label", t("display_mode")); modeSel.addEventListener("change", function () { setDisplayMode(modeSel.value); });
    var btnFs = el("button", { class: "btn small", type: "button", text: t("fullscreen_term"), onclick: termFullscreen });
    ui.btnFs = btnFs;
    ui.sttyBtn = el("button", { class: "btn small", type: "button", text: t("stty"), disabled: true, onclick: function () {
      if (!S.current) return;
      var probe = SB.App.probeOf(S.current);
      if (!probe || probe.state !== "shell") { SB.toast(t("stty_shell_only")); return; }
      SB.modalConfirm("stty sane", t("stty_confirm"), function () { runCommand("stty sane"); });
    } });
    var moreBtn = el("button", { class: "btn small dash-more-btn", id: "btn-dash-more", type: "button", text: t("more") + " ▾", title: t("more"), "aria-haspopup": "true", "aria-expanded": "false", onclick: function (ev) { ev.stopPropagation(); toggleMore(); } });
    ui.moreBtn = moreBtn;
    var btnBreakQuick = el("button", { class: "btn small", id: "btn-serial-break", type: "button", text: t("send_break"), title: t("send_break_title"), onclick: function () { sendSerialBreak(this); } });
    ui.breakBtn = btnBreakQuick;
    function moreSec(title, nodes) { return el("div", { class: "more-section" }, [el("div", { class: "more-title", text: title }), el("div", { class: "more-grid" }, nodes)]); }
    function moreFold(title, nodes) { return el("details", { class: "more-fold" }, [el("summary", { class: "more-fold-sum", text: title }), el("div", { class: "more-grid" }, nodes)]); }
    // 会话窗口「更多」参考 V4：最常用的查找/字号/下载/复制/全屏直接平铺，其余按日志、文件、串口、通道收进折叠二级目录
    var btnSyncSize = el("button", { class: "btn small", id: "btn-sync-size", type: "button", text: t("ctx_sync_size"), disabled: true, title: t("ctx_sync_size"), onclick: function () { syncTermSize("more"); } });
    ui.syncSizeBtn = btnSyncSize;
    var moreMenu = el("div", { class: "dash-more-menu hidden", id: "dash-more-menu", role: "menu" }, [
      moreSec(t("tool_view"), [btnFind, btnFontDec, btnFontInc, btnDl, btnFs, btnCopy, el("div", { class: "more-inline" }, [modeSel])]),
      moreFold(t("tool_log"), [btnReload, btnFull, btnClearLocal, btnClearServer, btnDlRaw, ui.sttyBtn]),
      moreFold(t("tool_file"), [el("div", { class: "more-inline" }, [ui.protoSel, ui.sendBtn]), btnKeys, btnUploadBoard, btnUpload]),
      moreFold(t("tool_serial"), [btnBreakQuick]),
      moreFold(t("tool_channel"), [btnSyncSize, btnDelete])
    ]);
    moreMenu.addEventListener("click", function (ev) { var tg = ev.target; if (tg && tg.closest && tg.closest("button")) closeMore(); });
    ui.moreMenu = moreMenu;

    ui.wrap = el("div", { id: "term-wrap", class: "term-wrap", tabindex: "0", title: t("term_wrap_title") }, [el("pre", { class: "term serial" })]);
    ui.btnBottom = el("button", { class: "btn small bottom-btn hidden", type: "button", text: "↓ " + t("bottom"), onclick: function () { resumeAutoFollow(); } });
    ui.wrap.appendChild(ui.btnBottom);

    var quickBox = el("div", { id: "quick-controls", class: "dash-quick" });
    var actionBox = el("div", { id: "dash-actions", class: "dash-actions hidden" });
    var dashMain = el("div", { class: "dash-main" }, [
      el("span", { class: "conn-dot", id: "dash-conn-dot" }),
      el("span", { id: "term-ch", class: "channel-pill", text: S.current || t("no_channel") }),
      el("span", { class: "dash-type", text: ch ? (isLink(ch) ? "SSH Link" : t("serial")) : "" }),
      btnOpen, btnReconnect, btnCfg, actionBox
    ]);
    var dashRight = el("div", { class: "dash-right" }, [quickBox, moreBtn]);
    var bar = el("div", { class: "dash-bar" }, [dashMain, dashRight]);
    var settingsPanel = buildSettingsPanel(ch);

    var termShell = el("div", { class: "term-shell" }, [ui.wrap, ui.sendStatus,
      el("button", { class: "btn small term-exit-fs", type: "button", text: "✕ " + t("exit_fullscreen_term"), onclick: termFullscreen })
    ]);
    var streamHint = el("div", { class: "stream-hint", id: "stream-hint", title: t("term_wrap_title"), onclick: function () { if (S.term) S.term.focus(); } }, [
      el("span", { class: "stream-dot", "aria-hidden": "true" }),
      el("span", { text: t("stream_hint") })
    ]);
    ui.statusBar = el("div", { id: "statusbar", class: "statusbar", text: t("no_channel") });
    var foot = el("div", { class: "term-foot" }, [streamHint, ui.statusBar]);
    var dash = el("div", { class: "dash" }, [bar, settingsPanel, termShell, foot, moreMenu]);
    root.appendChild(dash);
    syncPauseFromStatus();
    buildQuickControls();
    if (SB.App && SB.App.renderLocks) SB.App.renderLocks();

    // Terminal events
    attachTerminal(ui.wrap, true);
    ui.wrap.addEventListener("keydown", keydownHandler, true);
    ui.wrap.addEventListener("paste", pasteHandler, true);
    ui.wrap.addEventListener("mousedown", function () { focusTerm(); });
    ui.wrap.addEventListener("click", function () { setTimeout(focusTerm, 0); });
    ui.wrap.addEventListener("contextmenu", showContextMenu);
    // 用户操作会话窗口（滚轮、拖动滚动条/选中文本、触摸）会重置空闲自动回底倒计时；
    // 按住鼠标/手指期间暂停倒计时，松手后重新计时。输出流本身不得重置该倒计时。
    ui.wrap.addEventListener("wheel", function () { noteAutoBottomUserActivity(); }, { passive: true, capture: true });
    ui.wrap.addEventListener("pointerdown", function () { autoBottomPointerHeld = true; clearAutoBottomIdle(); }, { passive: true, capture: true });
    ui.wrap.addEventListener("mousedown", function () { autoBottomPointerHeld = true; clearAutoBottomIdle(); }, { passive: true, capture: true });
    ui.wrap.addEventListener("touchstart", function () { autoBottomPointerHeld = true; clearAutoBottomIdle(); }, { passive: true, capture: true });
    ui.wrap.addEventListener("touchend", endAutoBottomPointerHold, { passive: true, capture: true });
    ui.wrap.addEventListener("touchcancel", endAutoBottomPointerHold, { passive: true, capture: true });
    ui.wrap.addEventListener("scroll", function () {
      if (S.term && !S.term.isXterm) {
        var near = ui.wrap.scrollHeight - ui.wrap.scrollTop - ui.wrap.clientHeight < 28;
        S.term.autoScroll = near; updateAutoScroll(near);
      }
    }, { passive: true });

    if (window.ResizeObserver) {
      if (resizeObs) try { resizeObs.disconnect(); } catch (e) {}
      resizeObs = new ResizeObserver(function () { scheduleTermFit(); });
      resizeObs.observe(ui.wrap);
    }
    window.addEventListener("resize", window._sbResize = function () { scheduleTermFit(true); });

    updateToolbarState(); updateStatusBar(); buildQuickControls(); loadBoardActions(true);
    if (S.current) {
      var cur = chOf();
      if (cur) {
        updateCursor(); setTermSizes();
        loadHistory(false).then(function () { if (S.current) openWS(); });
      } else {
        loadHistory(false);
      }
    }
    scheduleTermFit();
    setTimeout(function () { if (S.term) S.term.focus(); }, 40);
  }
  function measureSizes() { setTermSizes(); updateStatusBar(); }
  function runCommand(cmd) {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    if (!cmd) { SB.toast(t("cmd_empty")); return; }
    SB.api("/command", { method: "POST", body: withSid(addrBody(S.current, { command: cmd })), headers: lockedHeaders() }).then(function (r) {
      if (r.status === 202) SB.toast(t("success"));
      else if (r.status === 423 && r.data) SB.toast(t("cmd_locked", { sid: r.data.session_id || "", ms: SB.fmtMs(r.data.expires_in_ms || 0) }));
      else SB.toast(t("send_failed") + ": " + SB.jerr(r));
    });
  }
  function reloadForLanguage() {
    if (!ui.root) { SB.App.renderPage(); return; }
    var r = ui.root; cleanup(); SB.App.renderPage();
  }

  window.addEventListener("pointerup", endAutoBottomPointerHold, true);
  window.addEventListener("mouseup", endAutoBottomPointerHold, true);
  window.addEventListener("pointercancel", endAutoBottomPointerHold, true);
  window.addEventListener("blur", function () { endAutoBottomPointerHold(); });
  document.addEventListener("click", function (ev) {
    if (!ui.moreMenu || ui.moreMenu.classList.contains("hidden")) return;
    if (ui.moreBtn && (ev.target === ui.moreBtn || ui.moreBtn.contains(ev.target))) return;
    if (!ui.moreMenu.contains(ev.target)) closeMore();
  });
  document.addEventListener("keydown", function (ev) {
    if (ev.key !== "Escape") return;
    if (ui.moreMenu && !ui.moreMenu.classList.contains("hidden")) { closeMore(); return; }
    if (document.body.classList.contains("term-focus")) termFullscreen();
  });

  SB.Dash = {
    render: render, cleanup: cleanup, selectChannel: selectChannel, onStatus: onStatus, refreshAgentState: refreshAgentState,
    onVisibility: onVisibility, upgradeToXterm: upgradeToXterm, applyTermTheme: applyTermTheme, applyHighlightSettings: applyHighlightSettings, reloadForLanguage: reloadForLanguage,
    openAddChannelModal: openAddChannelModal, openScanSerial: openScanSerial, clearDone: function () {},
    openChannelConfig: openChannelConfig,
    updateCursor: updateCursor
  };
})();
