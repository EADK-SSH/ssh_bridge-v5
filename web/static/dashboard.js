/* SSH Bridge v5 Dashboard：通道选择、终端流、快捷控制、通道管理与文件/按键操作。 */
(function () {
  "use strict";
  var SB = window.SB, S = SB.state, t = SB.t, el = SB.el, $ = SB.$;
  var uid = 0, loadSeq = 0, wsStale = 0, resizeTimer = null, resizeObs = null, chunkTimer = null;
  var ui = { root: null, wrap: null, sendStatus: null, statusBar: null, sttyBtn: null, sendBtn: null, protoSel: null, btnBottom: null, btnFs: null, moreBtn: null, moreMenu: null, breakBtn: null };
  var actionsSeq = 0;
  var sendBusy = false, termDecoder = null, protoByChannel = {};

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
    if (document.body.dataset.page !== "dashboard") { SB.clear(box); box.dataset.sig = ""; return; }
    var ch = chOf();
    var sig = [S.ui ? S.ui.lang : "", S.current || "", ch && ch.timestamp ? 1 : 0, ch && ch.log_disk_active ? 1 : 0,
      (ch && ch.encoding) || "utf-8", ch && ch.channel_type || (ch && ch.type) || ""].join("|");
    if (box.dataset.sig === sig && box.children.length) return;
    box.dataset.sig = sig;
    SB.clear(box);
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
    box.appendChild(tsBtn); box.appendChild(diskBtn); box.appendChild(encSel);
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

  // ---------- Terminal stream ----------
  function setTermSizes() {
    if (!S.term || !ui.wrap) return;
    var ch = chOf(); if (!ch) return;
    var link = isLink(ch);
    var fs = S.fontSize;
    var lineH = Math.max(12, fs * 1.35);
    var w = ui.wrap.clientWidth, h = ui.wrap.clientHeight;
    var rows = Math.max(5, Math.floor(Math.max(120, h - 8) / lineH));
    var cols = link ? Math.max(20, Math.min(500, Math.floor(Math.max(200, w - 12) / (fs * 0.61)))) : 80;
    if (S.term.isXterm) S.term.setSize(cols, rows);
    else { S.term.setSize(cols, rows); }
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
  function focusTerm() {
    if (!S.term) return;
    try { S.term.focus(); } catch (e) {}
  }
  function updateCursor() {
    var cur = S.term ? S.term.getCursor() : { row: 1, col: 1 };
    var n = $("sb-cursor"); if (n) n.textContent = cur.row + ":" + cur.col;
  }
  function updateAutoScroll(near) {
    if (ui.btnBottom) ui.btnBottom.classList.toggle("hidden", !!near);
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
  function feedChunked(data, seq, flush) {
    if (!S.term) return Promise.resolve();
    var isBytes = data && (data instanceof Uint8Array || data instanceof ArrayBuffer);
    var u8 = isBytes ? SB.TextUtil.toU8(data) : null;
    var text = u8 ? "" : String(data || "");
    var total = u8 ? u8.length : text.length;
    var size = 32768, i = 0;
    return new Promise(function (resolve) {
      function step() {
        if (seq !== loadSeq || !S.term) { resolve(); return; }
        var end = Math.min(total, i + size);
        var chunk = u8 ? decodeTermBytes(u8.subarray(i, end)) : text.slice(i, end);
        if (chunk) S.term.feed(chunk);
        i = end;
        if (i < total) { setTimeout(step, 0); } else {
          if (flush && u8 && termDecoder) {
            var tail = termDecoder.reset();
            if (tail && S.term) S.term.feed(tail);
          }
          resolve();
        }
      }
      step();
    });
  }
  function loadHistory(full) {
    if (!S.current || !S.term) return Promise.resolve();
    var seq = ++loadSeq;
    var chName = S.current;
    var path = "/log?" + addrQuery(S.current, full ? "full=1" : "chars=262144");
    return SB.api(path, { binary: true }).then(function (r) {
      if (seq !== loadSeq || S.current !== chName) return;
      if (r.status !== 200) { SB.toast(SB.jerr(r)); return; }
      var ep = parseInt(r.headers.get("X-Log-Epoch") || "0", 10);
      var tot = parseInt(r.headers.get("X-Log-Total") || "0", 10);
      if (!isNaN(ep)) S.epoch = ep;
      if (!isNaN(tot)) S.total = tot;
      resetTermDecoder();
      S.term.reset();
      return feedChunked(r.bytes || new Uint8Array(0), seq, true).then(function () {
        if (seq === loadSeq) { updateStatusBar(); updateCursor(); S.term.scrollBottom(); S.term.autoScroll = true; updateAutoScroll(true); }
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
    if (resizeObs) { try { resizeObs.disconnect(); } catch (e) {} resizeObs = null; }
    if (window._sbResize) { try { window.removeEventListener("resize", window._sbResize); } catch (e) {} window._sbResize = null; }
    loadSeq++;
  }
  function cleanup() {
    closeStream(); closeMore(); actionsSeq++;
    if (S.term) { try { S.term.dispose(); } catch (e) {} S.term = null; }
    ui.root = null; ui.wrap = null; ui.term = null; ui.moreMenu = null; ui.moreBtn = null; ui.btnFs = null;
    var qc = $("quick-controls"); if (qc) SB.clear(qc);
    document.body.classList.remove("term-focus");
  }
  function pollOnce() {
    if (!S.current || !S.term) return;
    var seq = loadSeq, chName = S.current;
    SB.api("/log?" + addrQuery(S.current, "since=" + S.total + "&epoch=" + S.epoch), { binary: true }).then(function (r) {
      if (seq !== loadSeq || !S.term || S.current !== chName) return;
      if (r.status === 404) {
        stopPoll();
        SB.toast(SB.jerr(r));
        if (SB.App && SB.App.refreshStatus) SB.App.refreshStatus();
        return;
      }
      if (r.status !== 200) return;
      var te = r.headers.get("X-Log-Truncated");
      var ep = parseInt(r.headers.get("X-Log-Epoch") || String(S.epoch), 10);
      if (te === "1" || (!isNaN(ep) && ep !== S.epoch)) { loadHistory(false); return; }
      if (r.bytes && r.bytes.length) {
        var txt = decodeTermBytes(r.bytes);
        if (txt) S.term.feed(txt);
      }
      var tot = parseInt(r.headers.get("X-Log-Total") || "", 10);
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
    var url = proto + "//" + location.host + "/ws/log?" + addrQuery(S.current, "since=" + S.total + "&epoch=" + S.epoch);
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
      if (typeof ev.data === "string") { S.term.feed(ev.data); }
      else if (ev.data instanceof ArrayBuffer) {
        var txt = decodeTermBytes(new Uint8Array(ev.data));
        if (txt) S.term.feed(txt);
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
      var norm = txt.replace(/\r\n/g, "\r").replace(/\n/g, "\r");
      var out = (S.term && S.term.bracketedPaste) ? "\x1b[200~" + norm + "\x1b[201~" : norm;
      S.term && (S.term.autoScroll = true);
      S.term && S.term.scrollBottom();
      for (var i = 0; i < out.length; i += 65536) sendText(out.slice(i, i + 65536));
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
  function handleTermInput(data) {
    if (!S.current) return;
    if (isDeviceAutoResponse(data)) return;
    if (S.term) { S.term.autoScroll = true; }
    sendText(data);
    updateCursor();
  }
  function keydownHandler(ev) {
    if (!S.current || !S.term) return;
    var ctrl = ev.ctrlKey, shift = ev.shiftKey, k = ev.key;
    // Ctrl+Shift+C / Ctrl+Shift+V 本地动作，任何终端都不发送字节
    if (ctrl && shift && (k === "C" || k === "c")) {
      ev.preventDefault(); ev.stopPropagation();
      var sel = (window.getSelection && window.getSelection().toString()) || (S.term.copyText && S.term.copyText()) || "";
      if (sel) SB.copyText(sel); else SB.copyText("", ""); return;
    }
    if (ctrl && shift && (k === "V" || k === "v")) { ev.preventDefault(); ev.stopPropagation(); pasteFromClipboard(); return; }
    // Ctrl+V（无 Shift）是终端引号下一字符 0x16，不触发浏览器粘贴（xterm 由自定义键拦截）
    if (ctrl && !shift && (k === "V" || k === "v")) { ev.preventDefault(); ev.stopPropagation(); sendBytes(new Uint8Array([0x16])); return; }
    // Shift+PgUp/PgDn 本地回滚一页
    if (shift && (k === "PageUp" || k === "PageDown")) {
      ev.preventDefault();
      var page = Math.max(1, (S.term.rows || 24) - 1) * S.fontSize * 1.35;
      ui.wrap.scrollTop += (k === "PageUp" ? -page : page);
      if (S.term.isXterm) { try { S.term.term.scrollLines(k === "PageUp" ? -(S.term.rows - 1) : (S.term.rows - 1)); } catch (e) {} }
      return;
    }
    if (S.term.isXterm) return; // xterm 自身发送其余键
    var bytes = SB.Term.keyEventToBytes(ev, S.term);
    if (bytes) {
      ev.preventDefault();
      if (S.term) { S.term.autoScroll = true; S.term.scrollBottom(); }
      sendBytes(new Uint8Array(bytes));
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
      onInput: handleTermInput, onScroll: updateAutoScroll, onCursor: updateCursor
    };
    if (S.term) { try { S.term.dispose(); } catch (e) {} }
    S.term = SB.Term.create(host, opts);
    S.term.setMode(S.displayMode);
    setTermSizes();
  }
  function upgradeToXterm() {
    if (!S.term || S.term.isXterm || document.body.dataset.page !== "dashboard" || !ui.wrap) return;
    var raw = S.term.rawBuf || "";
    var host = ui.wrap;
    if (host.querySelector(".xterm-host")) return;
    var oldMode = S.term.mode;
    try { S.term.dispose(); } catch (e) {}
    S.term = new SB.Term.XtermAdapter(host, {
      cols: 80, rows: 24, fontSize: S.fontSize, mode: S.displayMode, onInput: handleTermInput, onScroll: updateAutoScroll, onCursor: updateCursor
    });
    S.term.setMode(oldMode);
    S.term.feed(raw, true);
    setTermSizes();
    S.term.scrollBottom();
  }
  function applyTermTheme() {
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
  function selectChannel(name) {
    if (SB.App && SB.App.closeDrawer) SB.App.closeDrawer();
    if (name === S.current && S.term && S.ws) return;
    closeStream();
    S.current = name || null;
    localStorage.setItem("sb_board", S.current || "");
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
  function sendSerialBreak(btn) {
    if (!S.current) return;
    var ch = chOf(); if (!ch || isLink(ch)) return;
    return SB.exclusive(btn, function () {
      return SB.api("/serial/break", { method: "POST", body: withSid({ board: S.current }), headers: lockedHeaders() }).then(function (r) {
        if (r.status === 200) { SB.toast(t("break_sent")); SB.App.refreshStatus(); return; }
        SB.toast(SB.jerr(r));
      });
    });
  }
  function openSerialConfig() {
    if (!S.current) return;
    var ch = chOf(); if (!ch) return;
    if (isLink(ch)) return openLinkConfig();
    var baud = SB.baudSelect(ch.baudrate || 115200);
    var db = SB.select(String(ch.databits || 8), [5, 6, 7, 8].map(function (n) { return { value: String(n), label: t("bits_n", { n: n }) }; }));
    var par = SB.select(ch.parity || "none", SB.parityOptions());
    var stop = SB.select(String(ch.stopbits || 1), SB.stopOptions());
    var flow = SB.select(ch.flowcontrol || "none", SB.flowOptions());
    var dtr = SB.checkbox(ch.dtr !== false, "DTR"), rts = SB.checkbox(ch.rts !== false, "RTS"), ts = SB.checkbox(!!ch.timestamp, t("timestamp"));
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
        var body = withSid({ board: S.current });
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
    var btnBreak = el("button", { class: "btn", type: "button", text: t("send_break"), onclick: function () { sendSerialBreak(this); } });
    form.appendChild(el("div", { class: "card-sub", text: t("serial_runtime_help") }));
    form.appendChild(el("div", { class: "form-grid" }, [SB.field("DTR · " + t("line_runtime"), dtrMode, { name: "dtr_mode" }), SB.field("RTS · " + t("line_runtime"), rtsMode, { name: "rts_mode" })]));
    form.appendChild(el("div", { class: "row" }, [btnLines, btnBreak]));
    form.appendChild(ctlMsg);
    SB.openModal({
      title: t("serial_config"), body: form, okText: t("save"),
      onOk: function () {
        SB.clearFormErrors(form);
        var baudRaw = SB.controlValue(baud), baudNum = parseInt(baudRaw, 10);
        if (!isFinite(baudNum) || String(baudNum) !== String(baudRaw).trim() || baudNum < 300 || baudNum > 4000000) {
          SB.setFormError(form, { status: 400, data: { error: t("baud_invalid"), field: "baudrate" } });
          return false;
        }
        var body = withSid({
          board: S.current, baudrate: baudNum, databits: parseInt(db.value, 10), parity: par.value,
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
  function openLinkConfig() {
    if (!S.current) return;
    var ch = chOf(); if (!ch) return;
    var host = SB.input(ch.target_host || ""), port = SB.input(ch.target_port || 22, { type: "number" });
    var user = SB.input(ch.target_username || ""), pass = SB.input("", { type: "password", placeholder: t("keep_password_placeholder") });
    var disc = SB.checkbox(!!ch.discoverable, "discoverable"), ts = SB.checkbox(!!ch.timestamp, t("timestamp"));
    var form = el("div", { class: "form-grid" }, [
      SB.field(t("target_host"), host, { name: "target_host" }), SB.field(t("target_port"), port, { name: "target_port" }),
      SB.field(t("username"), user, { name: "target_username" }), SB.field(t("password"), pass, { name: "target_password", help: t("keep_password_help") }),
      SB.field("discoverable", disc, { name: "discoverable" }), SB.field(t("timestamp"), ts, { name: "timestamp" }), SB.formMsg()
    ]);
    SB.openModal({
      title: t("link_config") + " · " + S.current, body: form, okText: t("save"),
      onOk: function () {
        SB.clearFormErrors(form);
        var body = { link: S.current, target_host: host.value.trim(), target_port: parseInt(port.value, 10), target_username: user.value, discoverable: disc.querySelector("input").checked, timestamp: ts.querySelector("input").checked, session_id: S.sid };
        if (pass.value) body.target_password = pass.value;
        return SB.api("/link/configure", { method: "POST", body: body, headers: lockedHeaders() }).then(function (r) {
          if (r.status === 200) { SB.toast(t("config_saved")); SB.App.refreshStatus(); return; }
          SB.setFormError(form, r); return true;
        });
      }
    });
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
    SB.openModal({
      title: t("add_channel"), body: wrap, okText: t("add"),
      onOk: function () {
        SB.clearFormErrors(wrap);
        var typ = typSel.value, name = nameInp.value.trim();
        if (!name) { SB.setFormError(wrap, { data: { error: t("name_required"), field: "name" } }); return false; }
        var f = formBox._fields, body = { op: "add", type: typ, name: name };
        if (typ === "board") {
          var dev = SB.controlValue(f.device).trim();
          var baudRaw = SB.controlValue(f.baudrate), baud = parseInt(baudRaw, 10);
          if (!dev) { SB.setFormError(wrap, { data: { error: t("device_required"), field: "serial_device" } }); return false; }
          if (isNaN(baud) || baud < 300 || baud > 4000000) { SB.setFormError(wrap, { data: { error: t("baud_invalid"), field: "baudrate" } }); return false; }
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
              }
            });
          }
          SB.setFormError(wrap, r); return true;
        });
      }
    });
  }
  function openScanSerial() {
    var bodyBox = el("div", { class: "form-box" }, [el("div", { class: "muted", text: t("loading") })]);
    SB.openModal({ title: t("serial_ports_title"), body: bodyBox, hideOk: true, okText: t("close") });
    SB.api("/serial/ports").then(function (r) {
      SB.clear(bodyBox);
      if (r.status !== 200 || !Array.isArray(r.data)) { bodyBox.appendChild(el("div", { class: "notice error", text: SB.jerr(r) })); return; }
      if (!r.data.length) { bodyBox.appendChild(el("div", { class: "muted", text: t("no_serial_ports") })); return; }
      bodyBox.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
        el("thead", {}, [el("tr", {}, [el("th", { text: t("device") }), el("th", { text: "path" }), el("th", { text: t("actions") })])]),
        el("tbody", {}, r.data.map(function (p) {
          var dev = p.device || p.path || String(p);
          return el("tr", {}, [el("td", { text: dev }), el("td", { text: p.path || "" }), el("td", {}, [
            el("button", { class: "btn small", text: t("use_this"), onclick: function () {
              var m = $("modal"); m.classList.add("hidden");
              openAddChannelModal({ type: "board", device: p.path || p.device || dev, name: dev.replace(/[^A-Za-z0-9_-]/g, "_") });
            } })
          ])]);
        }))
      ])]));
    });
  }
  function openLanScan() {
    var bodyBox = el("div", { class: "form-box" }, [el("div", { class: "muted", text: t("scan_running") })]);
    SB.openModal({ title: t("scan_title"), body: bodyBox, hideOk: true, okText: t("close"), wide: true });
    SB.api("/agent/scan").then(function (r) {
      SB.clear(bodyBox);
      if (r.status !== 200 || !r.data) { bodyBox.appendChild(el("div", { class: "notice error", text: SB.jerr(r) })); return; }
      var d = r.data;
      var disc = d.discovery || {};
      var discText;
      if (disc.enable === false) discText = t("scan_state_disabled");
      else if (disc.running) discText = t("scan_state_running") + (disc.port ? " · " + t("scan_udp_ports") + " " + disc.port + (disc.sshbm_port ? " / " + disc.sshbm_port : "") : "");
      else discText = t("scan_state_stopped");
      bodyBox.appendChild(el("div", { class: "kv-grid" }, [
        el("span", { class: "muted", text: t("scan_host_ip") }), el("code", { text: String(d.host_ip || "-") }),
        el("span", { class: "muted", text: t("scan_alias") }), el("span", { text: String(d.alias || "-") }),
        el("span", { class: "muted", text: t("scan_http_port") }), el("span", { class: "mono", text: String(d.http_port || "-") }),
        el("span", { class: "muted", text: t("scan_discovery") }), el("span", { text: discText })
      ]));
      if (disc.error) bodyBox.appendChild(el("div", { class: "notice error", text: t("scan_error_label") + ": " + disc.error }));
      var caps = d.capabilities || {};
      var capBadges = Object.keys(caps).filter(function (k) { return caps[k]; }).map(function (k) { return SB.badge(k, "info"); });
      bodyBox.appendChild(el("div", { class: "row wrap scan-cap-row" }, [el("span", { class: "muted", text: t("scan_capabilities") + ":" })].concat(capBadges)));

      var cands = Array.isArray(d.candidates) ? d.candidates : [];
      var candWrap = el("div", { class: "scan-section" }, [el("div", { class: "card-sub", text: t("scan_candidates") + " (" + cands.length + ")" })]);
      if (!cands.length) candWrap.appendChild(el("div", { class: "muted", text: t("scan_no_candidates") }));
      else {
        var tb = el("tbody");
        cands.forEach(function (c) {
          var addr = c.host_ip ? (c.host_ip + (c.http_port ? ":" + c.http_port : "")) : "-";
          var source = c.source === "local" ? t("scan_source_local") : (c.source === "discovered" ? t("scan_source_discovered") : (c.source || "-"));
          var acts = [el("button", { class: "btn small", text: t("scan_copy_addr"), onclick: function () { SB.copyText(addr); } })];
          if (c.host_ip) acts.push(el("button", {
            class: "btn small", text: t("scan_add_channel"), onclick: function () {
              $("modal").classList.add("hidden");
              var baseName = String(c.name || c.host_ip || "ssh").replace(/[^A-Za-z0-9_-]/g, "_") + "_ssh";
              openAddChannelModal({ type: "ssh", name: baseName, target_host: c.host_ip, target_port: 22, auto_open: false });
            }
          }));
          tb.appendChild(el("tr", {}, [
            el("td", { text: c.name || "-" }), el("td", { text: source }), el("td", { text: c.type || "-" }),
            el("td", { class: "mono", text: addr }),
            el("td", {}, [el("div", { class: "row-actions" }, acts)])
          ]));
        });
        candWrap.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("name") }), el("th", { text: t("scan_source") }), el("th", { text: t("type") }), el("th", { text: t("scan_address") }), el("th", { text: t("actions") })])]),
          tb
        ])]));
      }
      bodyBox.appendChild(candWrap);

      var chs = Array.isArray(d.channels) ? d.channels : [];
      var chWrap = el("div", { class: "scan-section" }, [el("div", { class: "card-sub", text: t("scan_channels") + " (" + chs.length + ")" })]);
      if (!chs.length) chWrap.appendChild(el("div", { class: "muted", text: t("none") }));
      else {
        var ctb = el("tbody");
        chs.forEach(function (ch) {
          var btns = Array.isArray(ch.buttons) ? ch.buttons : [];
          ctb.appendChild(el("tr", {}, [
            el("td", { text: ch.name || "-" }), el("td", { text: ch.type || "-" }),
            el("td", {}, [SB.badge(ch.discoverable === false ? t("disabled") : t("scan_discoverable"), ch.discoverable === false ? "info" : "ok")]),
            el("td", {}, [btns.length ? el("div", { class: "row wrap" }, btns.map(function (b) {
              return SB.badge((b.label || b.id || "") + (b.enable === false ? " (" + t("disabled") + ")" : ""), b.enable === false ? "info" : "ok");
            })) : el("span", { class: "muted", text: t("none") })])
          ]));
        });
        chWrap.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("tool_channel") }), el("th", { text: t("type") }), el("th", { text: t("scan_discoverable") }), el("th", { text: t("scan_buttons") })])]),
          ctb
        ])]));
      }
      bodyBox.appendChild(chWrap);
      bodyBox.appendChild(el("details", { class: "raw-details" }, [
        el("summary", { text: t("scan_raw") }),
        el("pre", { class: "raw", text: JSON.stringify(d, null, 2) })
      ]));
    });
  }

  // ---------- File / keys / edit actions ----------
  function startSendFile() {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    if (sendBusy) return;
    var ch = chOf();
    var protos = isLink(ch) ? ["raw"] : ["xmodem", "ymodem", "kermit", "srec", "zmodem", "raw"];
    var proto = ui.protoSel ? ui.protoSel.value : "raw";
    if (protos.indexOf(proto) < 0) proto = "raw";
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
          if (r.status === 200 || r.status === 202) { SB.toast(t("keys_sent")); return; }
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
    if (S.term && S.term.isXterm) S.term.setFontSize(S.fontSize);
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
  function uploadCommon() {
    if (!S.current) { SB.toast(t("select_channel_first")); return; }
    var inp = el("input", { type: "file", style: "display:none" }); document.body.appendChild(inp);
    inp.onchange = function () {
      var f = inp.files && inp.files[0]; if (inp.parentNode) inp.parentNode.removeChild(inp);
      if (!f) return;
      if (SB.Pages && SB.Pages.uploadChunkedModal) SB.Pages.uploadChunkedModal(f, "common/" + f.name);
    };
    inp.click();
  }
  function showContextMenu(ev) {
    ev.preventDefault();
    if (!S.current) return;
    var cm = $("ctx-menu"); if (!cm) return;
    SB.clear(cm);
    var items = [
      [t("copy_local"), copyLocal], [t("paste"), pasteFromClipboard], [t("find"), openFind],
      [t("clear_view"), function () { if (S.term) { S.term.reset(); measureSizes(); } }],
      [t("send_file"), startSendFile], [t("send_keys"), openSendKeys], [t("fullscreen_term"), termFullscreen]
    ];
    items.forEach(function (it) {
      cm.appendChild(el("button", { class: "ctx-item", role: "menuitem", text: it[0], onclick: function () { cm.classList.add("hidden"); it[1](); } }));
    });
    cm.style.left = Math.min(window.innerWidth - 210, ev.clientX) + "px";
    cm.style.top = Math.min(window.innerHeight - 240, ev.clientY) + "px";
    cm.classList.remove("hidden");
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
    if (btnCfg) btnCfg.textContent = ch ? (isLink(ch) ? t("link_config") : t("config_channel")) : t("config_channel");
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
      var sec = ui.breakBtn.closest ? ui.breakBtn.closest(".more-section") : null;
      if (sec) sec.style.display = serialCh ? "" : "none";
    }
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
    buildQuickControls(); updateToolbarState(); updateStatusBar(); refreshStats();
    if ($("term-ch")) $("term-ch").textContent = S.current || t("no_channel");
  }
  function refreshAgentState() {
    return SB.App.loadAgentState().then(function () { updateToolbarState(); updateStatusBar(); });
  }
  function render(root) {
    if (!root) return;
    if (!root.querySelector(".dash")) cleanup();
    ui.root = root;
    SB.clear(root);
    var ch = chOf();

    var btnOpen = el("button", { class: "btn small primary", id: "btn-serial-open", type: "button", text: t("open_serial"), onclick: openOrCloseSerial });
    var btnReconnect = el("button", { class: "btn small", type: "button", text: t("reconnect"), "data-need-channel": "1", onclick: reconnectChannel });
    var btnCfg = el("button", { class: "btn small", id: "btn-channel-config", type: "button", text: t("config_channel"), onclick: openSerialConfig });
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
    var moreMenu = el("div", { class: "dash-more-menu hidden", id: "dash-more-menu", role: "menu" }, [
      moreSec(t("tool_log"), [btnReload, btnFull, btnClearLocal, btnClearServer, btnDl, btnDlRaw]),
      moreSec(t("tool_file"), [el("div", { class: "more-inline" }, [ui.protoSel, ui.sendBtn]), btnKeys, btnUpload]),
      moreSec(t("tool_view"), [btnFind, btnCopy, btnFontDec, btnFontInc, el("div", { class: "more-inline" }, [modeSel]), btnFs, ui.sttyBtn]),
      moreSec(t("tool_serial"), [btnBreakQuick]),
      moreSec(t("tool_channel"), [btnDelete])
    ]);
    moreMenu.addEventListener("click", function (ev) { var tg = ev.target; if (tg && tg.closest && tg.closest("button")) closeMore(); });
    ui.moreMenu = moreMenu;

    ui.wrap = el("div", { id: "term-wrap", class: "term-wrap", tabindex: "0", title: t("term_wrap_title") }, [el("pre", { class: "term serial" })]);
    ui.btnBottom = el("button", { class: "btn small bottom-btn hidden", type: "button", text: "↓ " + t("bottom"), onclick: function () { if (S.term) { S.term.autoScroll = true; S.term.scrollBottom(); updateAutoScroll(true); ui.wrap.scrollTop = ui.wrap.scrollHeight; } } });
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

    var termShell = el("div", { class: "term-shell" }, [ui.wrap, ui.sendStatus,
      el("button", { class: "btn small term-exit-fs", type: "button", text: "✕ " + t("exit_fullscreen_term"), onclick: termFullscreen })
    ]);
    var streamHint = el("div", { class: "stream-hint", id: "stream-hint", title: t("term_wrap_title"), onclick: function () { if (S.term) S.term.focus(); } }, [
      el("span", { class: "stream-dot", "aria-hidden": "true" }),
      el("span", { text: t("stream_hint") })
    ]);
    ui.statusBar = el("div", { id: "statusbar", class: "statusbar", text: t("no_channel") });
    var foot = el("div", { class: "term-foot" }, [streamHint, ui.statusBar]);
    var dash = el("div", { class: "dash" }, [bar, termShell, foot, moreMenu]);
    root.appendChild(dash);
    buildQuickControls();

    // Terminal events
    attachTerminal(ui.wrap, true);
    ui.wrap.addEventListener("keydown", keydownHandler, true);
    ui.wrap.addEventListener("paste", pasteHandler, true);
    ui.wrap.addEventListener("mousedown", function () { focusTerm(); });
    ui.wrap.addEventListener("click", function () { setTimeout(focusTerm, 0); });
    ui.wrap.addEventListener("contextmenu", showContextMenu);
    ui.wrap.addEventListener("scroll", function () {
      if (S.term && !S.term.isXterm) {
        var near = ui.wrap.scrollHeight - ui.wrap.scrollTop - ui.wrap.clientHeight < 28;
        S.term.autoScroll = near; updateAutoScroll(near);
      }
    }, { passive: true });

    if (window.ResizeObserver) {
      if (resizeObs) try { resizeObs.disconnect(); } catch (e) {}
      resizeObs = new ResizeObserver(SB.debounce(setTermSizes, 80));
      resizeObs.observe(ui.wrap);
    }
    window.addEventListener("resize", window._sbResize = SB.debounce(function () { setTermSizes(); if (window.innerWidth > 800) closeMore(); }, 120));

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
    onVisibility: onVisibility, upgradeToXterm: upgradeToXterm, applyTermTheme: applyTermTheme, reloadForLanguage: reloadForLanguage,
    openAddChannelModal: openAddChannelModal, openScanSerial: openScanSerial, openLanScan: openLanScan, clearDone: function () {},
    updateCursor: updateCursor
  };
})();