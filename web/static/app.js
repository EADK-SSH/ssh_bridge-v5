/* SSH Bridge v5 Web UI：纯显示层，不保存业务状态；所有业务动作调用后端公开接口。 */
(function () {
  "use strict";

  var I18N = {
    "zh-CN": { channels: "通道", lock_panel: "Agent 锁面板", pages: "页面", loading: "加载中…", refresh: "刷新",
      add: "添加通道", scan: "串口扫描", search: "搜索通道…", send_cmd: "发送命令", unlock: "解锁",
      history: "重载历史", full_history: "加载完整历史", clear_view: "清空显示", clear_server: "软清服务端日志",
      timestamp: "时间戳", disk_log: "磁盘日志", encoding: "编码", download: "下载日志", online: "在线", offline: "离线",
      ready: "就绪", connecting: "连接中", ws_closed: "WebSocket 已断开（轮询回退）", lock_held: "持锁",
      no_channel: "选择左侧通道开始", confirm: "确认操作", confirm_clear: "确认软清服务端日志视图？此操作会递增 epoch 并让所有终端重载。",
      save: "保存", reload: "重新加载", cancel: "取消", ok: "确认", bytes: "字节", epoch: "Epoch", lock_none: "当前无锁",
      unavailable: "该服务尚未在当前里程碑启用（接口可能返回 404/501）。", raw_json: "原始 JSON 配置", basic: "基础配置",
      ui_prefs: "界面偏好", macros: "宏（JSON 数组）", feedback: "问题反馈", submit: "提交反馈", feedback_text: "反馈内容",
      help_copy: "复制 curl", cmd_placeholder: "输入命令后回车（/command，带页面 SID，持锁时返回 423）",
      paste_confirm: "检测到多行粘贴，确认发送？", fullscreen: "全屏" }
  };
  I18N.en = { channels: "Channels", lock_panel: "Agent Locks", pages: "Pages", loading: "Loading…", refresh: "Refresh",
    add: "Add channel", scan: "Scan serial", search: "Search channels…", send_cmd: "Send command", unlock: "Unlock",
    history: "Reload history", full_history: "Full history", clear_view: "Clear view", clear_server: "Clear server log",
    timestamp: "Timestamp", disk_log: "Disk log", encoding: "Encoding", download: "Download log", online: "online", offline: "offline",
    ready: "ready", connecting: "connecting", ws_closed: "WebSocket closed (polling fallback)", lock_held: "locked",
    no_channel: "Select a channel", confirm: "Confirm", confirm_clear: "Clear the server log view? Epoch increments and all terminals reload.",
    save: "Save", reload: "Reload", cancel: "Cancel", ok: "OK", bytes: "bytes", epoch: "Epoch", lock_none: "No lock",
    unavailable: "This service is not enabled in the current milestone (404/501).", raw_json: "Raw JSON config", basic: "Basic config",
    ui_prefs: "UI preferences", macros: "Macros (JSON array)", feedback: "Feedback", submit: "Submit", feedback_text: "Feedback text",
    help_copy: "Copy curl", cmd_placeholder: "Command (Enter to send via /command with page SID; 423 when locked)",
    paste_confirm: "Multi-line paste detected. Send?", fullscreen: "Fullscreen" };

  var state = {
    ui: { theme: "aurora", lang: "zh-CN", nav_open: "same", density: "comfortable", macros: [] },
    themes: ["aurora"], schema: null, status: null, current: null, ws: null, wsState: "connecting",
    epoch: 0, total: 0, pollTimer: null, reconnectTimer: null, reconnectAttempt: 0, term: null,
    token: localStorage.getItem("sb_token") || "", sid: sessionStorage.getItem("sb_sid") || ("web-" + Math.random().toString(16).slice(2, 10))
  };
  sessionStorage.setItem("sb_sid", state.sid);

  function t(k) { var d = I18N[state.ui.lang] || I18N["zh-CN"]; return d[k] || I18N["zh-CN"][k] || k; }
  function el(tag, attrs, kids) {
    var n = document.createElement(tag);
    if (attrs) Object.keys(attrs).forEach(function (k) {
      if (k === "class") n.className = attrs[k];
      else if (k === "text") n.textContent = attrs[k];
      else if (k.slice(0, 2) === "on") n.addEventListener(k.slice(2), attrs[k]);
      else if (k === "style") n.style.cssText = attrs[k];
      else if (attrs[k] !== false && attrs[k] != null) n.setAttribute(k, attrs[k]);
    });
    (kids || []).forEach(function (c) { if (c != null) n.appendChild(typeof c === "string" ? document.createTextNode(c) : c); });
    return n;
  }
  function $(id) { return document.getElementById(id); }
  function toast(msg, ms) { var x = $("toast"); x.textContent = msg; x.classList.add("show"); clearTimeout(x._tm); x._tm = setTimeout(function () { x.classList.remove("show"); }, ms || 2600); }
  function modalConfirm(title, body, onOk) {
    $("modal-title").textContent = title || t("confirm"); $("modal-body").textContent = body || "";
    $("modal").classList.remove("hidden");
    $("modal-cancel").onclick = function () { $("modal").classList.add("hidden"); };
    $("modal-ok").onclick = function () { $("modal").classList.add("hidden"); onOk && onOk(); };
  }
  function authHeaders(extra) {
    var h = extra || {};
    if (state.token) h["Authorization"] = "Bearer " + state.token;
    return h;
  }
  function api(path, opts) {
    opts = opts || {};
    var headers = authHeaders(Object.assign({}, opts.headers || {}));
    var body = opts.body;
    if (body && typeof body !== "string" && !(body instanceof Blob) && !(body instanceof FormData)) {
      body = JSON.stringify(body); headers["Content-Type"] = "application/json";
    }
    return fetch(path, { method: opts.method || (body ? "POST" : "GET"), headers: headers, body: body, cache: "no-store" })
      .then(function (resp) {
        if (resp.status === 401) {
          var tok = window.prompt("需要访问令牌 (web.token)", state.token || "");
          if (tok) { state.token = tok.trim(); localStorage.setItem("sb_token", state.token); return api(path, opts); }
        }
        return resp.text().then(function (txt) {
          var data = null; try { data = txt ? JSON.parse(txt) : null; } catch (e) { data = null; }
          return { status: resp.status, headers: resp.headers, text: txt, data: data };
        });
      });
  }
  function jerr(r) { if (!r) return "network error"; if (r.data && (r.data.error || r.data.message)) return r.data.error || r.data.message; return "HTTP " + r.status; }
  function setConn(ok) { $("conn-dot").classList.toggle("ok", !!ok); $("conn-dot").title = ok ? t("ready") : t("offline"); }

  function applyTheme(id) {
    document.documentElement.setAttribute("data-theme", id);
    if (id === "aurora") {
      document.documentElement.style.cssText = "";
      return;
    }
    var h = 0; for (var i = 0; i < id.length; i++) h = (h * 31 + id.charCodeAt(i)) >>> 0;
    var hue = h % 360; var dark = (h % 5) !== 0;
    var root = document.documentElement.style;
    if (dark) {
      root.setProperty("--bg", "hsl(" + hue + ",24%,13%)"); root.setProperty("--bg-panel", "hsl(" + hue + ",22%,18%)");
      root.setProperty("--bg-side", "hsl(" + hue + ",24%,15%)"); root.setProperty("--fg", "hsl(" + hue + ",20%,91%)");
      root.setProperty("--fg-dim", "hsl(" + hue + ",14%,66%)"); root.setProperty("--border", "hsl(" + hue + ",18%,29%)");
      root.setProperty("--term-fg", "hsl(" + ((hue + 160) % 360) + ",70%,85%)"); root.setProperty("--accent", "hsl(" + ((hue + 190) % 360) + ",72%,62%)");
      root.setProperty("--bg-term", "hsl(" + hue + ",35%,7%)");
    } else {
      root.setProperty("--bg", "hsl(" + hue + ",35%,96%)"); root.setProperty("--bg-panel", "#ffffff");
      root.setProperty("--bg-side", "hsl(" + hue + ",35%,92%)"); root.setProperty("--fg", "hsl(" + hue + ",30%,15%)");
      root.setProperty("--fg-dim", "hsl(" + hue + ",16%,42%)"); root.setProperty("--border", "hsl(" + hue + ",22%,82%)");
      root.setProperty("--term-fg", "hsl(" + ((hue + 180) % 360) + ",65%,82%)"); root.setProperty("--accent", "hsl(" + hue + ",70%,40%)");
      root.setProperty("--bg-term", "hsl(" + hue + ",35%,10%)");
    }
  }
  function applyUI() {
    document.documentElement.lang = state.ui.lang === "en" ? "en" : "zh-CN";
    document.documentElement.dataset.density = state.ui.density || "comfortable";
    applyTheme(state.ui.theme || "aurora");
    var ts = $("theme-select");
    if (ts && ts.options.length !== state.themes.length) {
      ts.textContent = "";
      state.themes.forEach(function (id) { ts.appendChild(el("option", { value: id, text: id })); });
    }
    if (ts) ts.value = state.themes.indexOf(state.ui.theme) >= 0 ? state.ui.theme : "aurora";
    var ls = $("lang-select"); if (ls) ls.value = state.ui.lang === "en" ? "en" : "zh-CN";
    document.querySelectorAll("[data-i18n]").forEach(function (n) { n.textContent = t(n.getAttribute("data-i18n")); });
    document.querySelectorAll("a[data-open='nav']").forEach(function (a) {
      if (state.ui.nav_open === "blank") { a.target = "_blank"; a.rel = "noopener"; } else { a.removeAttribute("target"); }
    });
    var cur = document.body.dataset.page || "dashboard";
    document.querySelectorAll(".sidenav a").forEach(function (a) { a.classList.toggle("active", a.dataset.page === cur); });
  }
  function saveUI(patch) {
    return api("/ui_settings", { method: "POST", body: patch }).then(function (r) {
      if (r.status !== 200) { toast(jerr(r)); return; }
      state.ui = Object.assign({}, state.ui, r.data || {});
      applyUI(); toast("已保存");
    });
  }

  function loadBoot() {
    return Promise.all([
      api("/ui_settings").then(function (r) { if (r.status === 200 && r.data) state.ui = Object.assign(state.ui, r.data); }),
      api("/config/schema").then(function (r) { if (r.status === 200 && r.data) { state.schema = r.data; if (Array.isArray(r.data.themes) && r.data.themes.length) state.themes = r.data.themes; } }),
      api("/health").then(function (r) { if (r.status === 200 && r.data) { var v = $("ver"); if (v) v.textContent = r.data.version || "v5"; setConn(!!r.data.ok); } else setConn(false); })
    ]).catch(function () { setConn(false); });
  }

  // ---------------- Terminal engine (built-in fallback, ANSI tolerant, serial 80 cols) ----------------
  function Terminal(container) {
    this.box = container; this.lines = [""]; this.row = 0; this.col = 0; this.cols = 80;
    this.autoScroll = true; this.raf = 0; this.maxLines = 2500; this.byteCount = 0;
  }
  Terminal.prototype.reset = function () { this.lines = [""]; this.row = 0; this.col = 0; this.byteCount = 0; this.render(); };
  Terminal.prototype.scrollBottom = function () { var b = this.box; b.scrollTop = b.scrollHeight; };
  Terminal.prototype.putChar = function (ch, w) {
    var line = this.lines[this.row] || "";
    while (line.length < this.col) line += " ";
    line = line.slice(0, this.col) + ch + line.slice(this.col + (w || 1));
    if (this.col + (w || 1) > this.cols) { this.cols = Math.max(this.cols, this.col + (w || 1)); }
    this.lines[this.row] = line; this.col += (w || 1);
  };
  Terminal.prototype.newline = function () {
    this.row++; this.col = 0;
    if (this.row >= this.lines.length) this.lines.push("");
    if (this.lines.length > this.maxLines) { this.lines.splice(0, this.lines.length - this.maxLines); this.row = this.lines.length - 1; }
  };
  Terminal.prototype.feed = function (text) {
    if (!text) return;
    this.byteCount += text.length;
    for (var i = 0; i < text.length; i++) {
      var c = text.charCodeAt(i), ch = text[i];
      if (c === 0x1b) { // ESC
        var n = text[i + 1];
        if (n === "[") {
          i += 2;
          while (i < text.length && !(text.charCodeAt(i) >= 0x40 && text.charCodeAt(i) <= 0x7e)) i++;
          var seqEnd = i, params = text.slice(i - 2, i - 1);
          if (text[seqEnd] === "J" || text[seqEnd] === "H") { if (text[seqEnd] === "J" && (params === "2" || params === "3")) { this.lines = [""]; this.row = 0; this.col = 0; } }
          else if (text[seqEnd] === "K") {
            var l = this.lines[this.row] || ""; this.lines[this.row] = l.slice(0, Math.max(0, this.col));
          }
          continue;
        } else if (n === "]") { // OSC: skip to BEL or ST
          i += 2;
          while (i < text.length && text.charCodeAt(i) !== 7 && !(text.charCodeAt(i) === 0x1b && text[i + 1] === "\\")) i++;
          if (text[i] === "\u001b") i++;
          continue;
        } else { i++; continue; }
      }
      if (c === 0x0d) { this.col = 0; continue; }
      if (c === 0x0a) { this.newline(); continue; }
      if (c === 0x08) { if (this.col > 0) this.col--; continue; }
      if (c === 0x09) { var next = (Math.floor(this.col / 8) + 1) * 8; while (this.col < next) this.putChar(" ", 1); continue; }
      if (c < 0x20 || c === 0x7f) continue;
      var w = (c >= 0x2e80 && c <= 0xa4cf) || (c >= 0xac00 && c <= 0xd7a3) || (c >= 0xf900 && c <= 0xfaff) ? 2 : 1;
      if (this.col + w > this.cols) {
        // 串口固定 80 列本地折行；SSH 同样按 cols 折行
        this.newline();
      }
      this.putChar(ch, w);
    }
    this.scheduleRender();
  };
  Terminal.prototype.render = function () {
    var out = this.lines.map(function (l) { return l.replace(/\s+$/, ""); }).join("\n");
    this.box.querySelector(".term").textContent = out;
    if (this.autoScroll) this.scrollBottom();
  };
  Terminal.prototype.scheduleRender = function () {
    var self = this; if (this.raf) return;
    this.raf = requestAnimationFrame(function () { self.raf = 0; self.render(); });
  };

  // ---------------- Dashboard ----------------
  function channelEl(ch, locked) {
    var online = !!(ch.connected || ch.running && ch.channel_type === "board" && ch.connected);
    var item = el("button", { class: "ch-item" + (state.current === ch.name ? " active" : ""), title: ch.name }, [
      el("span", { class: "ch-name", text: ch.name }),
      el("span", { class: "badge " + (ch.channel_type === "link" ? "warn" : "on"), text: ch.channel_type === "link" ? "SSH" : "SER" }),
      el("span", { class: "badge " + (ch.connected ? "on" : "err"), text: ch.connected ? t("online") : t("offline") }),
      locked ? el("span", { class: "badge warn", text: "锁" }) : null
    ]);
    item.onclick = function () { selectChannel(ch.name); };
    return item;
  }
  function refreshStatus() {
    return api("/status").then(function (r) {
      if (r.status !== 200 || !r.data) { setConn(false); return; }
      setConn(true); state.status = r.data;
      var list = $("channel-list"); if (!list) return;
      var q = ($("ch-search") && $("ch-search").value || "").toLowerCase();
      list.textContent = "";
      var newest = (r.data.bridges || []).filter(function (b) { return !q || b.name.toLowerCase().indexOf(q) >= 0; });
      newest.forEach(function (b) { list.appendChild(channelEl(b, !!b.agent_lock)); });
      var lp = $("lock-panel"); if (lp) {
        lp.textContent = "";
        var locked = (r.data.bridges || []).filter(function (b) { return b.agent_lock; });
        if (!locked.length) lp.appendChild(el("div", { class: "muted", text: t("lock_none") }));
        locked.forEach(function (b) {
          var sec = Math.max(0, Math.round((b.agent_lock.expires_in_ms || 0) / 1000));
          lp.appendChild(el("div", { class: "row", style: "padding:4px;border:1px solid var(--border);border-radius:6px" }, [
            el("div", { class: "grow" }, [
              el("div", { text: b.name + " · " + b.agent_lock.session_id }),
              el("div", { class: "muted", text: (b.agent_lock.agent_host || "") + " · " + sec + "s" })
            ]),
            el("button", { class: "btn", text: t("unlock"), onclick: function () { unlockLock(b.name, b.agent_lock.session_id); } })
          ]));
        });
      }
      if (state.current) {
        var cur = (r.data.bridges || []).filter(function (b) { return b.name === state.current; })[0];
        var sb = $("statusbar"); if (sb && cur) renderStatusBar(cur);
      }
    }).catch(function () { setConn(false); });
  }
  function unlockLock(board, sid) {
    api("/unlock", { method: "POST", body: { board: board, session_id: sid } }).then(function (r) {
      if (r.status === 200) { toast("已解锁"); refreshStatus(); } else toast(jerr(r));
    });
  }
  function renderStatusBar(ch) {
    var sb = $("statusbar"); if (!sb) return;
    var lock = ch.agent_lock ? t("lock_held") + ":" + ch.agent_lock.session_id : t("lock_none");
    sb.textContent = "";
    [ch.name, ch.channel_type === "link" ? "SSH Link" : "Serial", ch.connected ? t("online") : t("offline"),
      "RX " + (ch.rx_bytes || 0), "TX " + (ch.tx_bytes || 0), t("ws") + ": " + state.wsState,
      t("epoch") + " " + state.epoch, t("bytes") + " " + state.total, "编码 " + (ch.encoding || "utf-8"), lock
    ].forEach(function (s) { sb.appendChild(el("span", { text: s })); });
  }
  function closeStream() {
    if (state.ws) { try { state.ws.onclose = null; state.ws.close(); } catch (e) {} state.ws = null; }
    clearTimeout(state.reconnectTimer); clearInterval(state.pollTimer); state.pollTimer = null; state.reconnectTimer = null;
  }
  function selectChannel(name) {
    if (state.current === name) return;
    closeStream(); state.current = name; state.reconnectAttempt = 0;
    document.querySelectorAll(".ch-item").forEach(function () {});
    refreshStatus();
    var root = $("page-root"); if (!root || document.body.dataset.page !== "dashboard") return;
    var title = $("term-ch"); if (title) title.textContent = name;
    var termBox = $("term-wrap"); if (!termBox) return;
    if (!state.term) state.term = new Terminal(termBox);
    var ch = (state.status && (state.status.bridges || []).filter(function (b) { return b.name === name; })[0]) || { channel_type: "board" };
    state.term.cols = ch.channel_type === "link" ? Math.max(40, Math.floor(termBox.clientWidth / 8)) : 80;
    state.term.box.querySelector(".term").className = "term " + (ch.channel_type === "link" ? "ssh" : "serial");
    state.term.reset();
    loadHistory(false).then(function () { openWS(); });
  }
  function decodeBytes(buf) { try { return new TextDecoder("utf-8", { fatal: false }).decode(buf); } catch (e) { return ""; } }
  function loadHistory(full) {
    if (!state.current || !state.term) return Promise.resolve();
    var path = "/log?board=" + encodeURIComponent(state.current) + (full ? "&full=1" : "&chars=262144");
    return api(path).then(function (r) {
      if (r.status !== 200) { toast("加载日志失败: " + jerr(r)); return; }
      state.epoch = parseInt(r.headers.get("X-Log-Epoch") || "0", 10) || 0;
      var tot = parseInt(r.headers.get("X-Log-Total") || "0", 10) || 0;
      state.total = tot;
      state.term.reset(); state.term.feed(r.text);
      renderStatusBar((state.status && (state.status.bridges || []).filter(function (b) { return b.name === state.current; })[0]) || { name: state.current });
    });
  }
  function pollOnce() {
    if (!state.current) return;
    api("/log?board=" + encodeURIComponent(state.current) + "&since=" + state.total + "&epoch=" + state.epoch).then(function (r) {
      if (r.status === 200) {
        if (r.text) state.term && state.term.feed(r.text);
        var tot = parseInt(r.headers.get("X-Log-Total") || "0", 10); if (!isNaN(tot)) state.total = tot;
        if (r.headers.get("X-Log-Truncated") === "1" || parseInt(r.headers.get("X-Log-Epoch") || String(state.epoch), 10) !== state.epoch) {
          loadHistory(false);
        }
      }
    });
  }
  function startPoll() {
    if (state.pollTimer) return;
    var tick = function () { pollOnce(); };
    state.pollTimer = setInterval(tick, document.hidden ? 3000 : 1000);
  }
  function openWS() {
    if (!state.current) return;
    closeStreamOnlyWS();
    var proto = location.protocol === "https:" ? "wss:" : "ws:";
    var url = proto + "//" + location.host + "/ws/log?board=" + encodeURIComponent(state.current) + "&since=" + state.total + "&epoch=" + state.epoch;
    var tok = state.token || new URLSearchParams(location.search).get("token");
    if (tok) url += "&token=" + encodeURIComponent(tok);
    var ws;
    try { ws = new WebSocket(url); } catch (e) { scheduleReconnect(); return; }
    ws.binaryType = "arraybuffer"; state.ws = ws; state.wsState = t("connecting");
    ws.onopen = function () { state.wsState = t("ready"); state.reconnectAttempt = 0; clearInterval(state.pollTimer); state.pollTimer = null; updateWsStatus(); };
    ws.onmessage = function (ev) {
      if (typeof ev.data === "string") { state.term && state.term.feed(ev.data); }
      else { state.term && state.term.feed(decodeBytes(ev.data)); state.total += ev.data.byteLength || 0; }
    };
    ws.onclose = function (ev) {
      if (state.ws !== ws) return;
      state.ws = null; state.wsState = t("ws_closed") + " (" + ev.code + ")"; updateWsStatus();
      if (ev.code === 4001) { loadHistory(false).then(function () { openWS(); }); return; }
      startPoll(); scheduleReconnect();
    };
  }
  function closeStreamOnlyWS() { if (state.ws) { try { state.ws.onclose = null; state.ws.close(); } catch (e) {} state.ws = null; } clearTimeout(state.reconnectTimer); }
  function scheduleReconnect() {
    clearTimeout(state.reconnectTimer);
    var delays = [500, 1000, 2000, 5000];
    var d = delays[Math.min(state.reconnectAttempt, delays.length - 1)]; state.reconnectAttempt++;
    state.reconnectTimer = setTimeout(function () { if (state.current && document.body.dataset.page === "dashboard") openWS(); }, d);
  }
  function updateWsStatus() {
    var sb = $("statusbar"); if (sb) {
      var ch = (state.status && (state.status.bridges || []).filter(function (b) { return b.name === state.current; })[0]) || { name: state.current };
      renderStatusBar(ch);
    }
  }
  function sendBytes(bytes) {
    if (state.ws && state.ws.readyState === 1) { state.ws.send(bytes); return; }
    // 回退：无 SID 的 /write 永不被 Agent 锁拦截
    var b64 = btoa(String.fromCharCode.apply(null, bytes));
    api("/write", { method: "POST", body: { board: state.current, base64: b64 } });
  }
  function sendText(s) { sendBytes(new TextEncoder().encode(s)); }
  function bytesToB64(u8) {
    var s = "";
    for (var i = 0; i < u8.length; i += 0x8000) s += String.fromCharCode.apply(null, u8.subarray(i, i + 0x8000));
    return btoa(s);
  }
  function startSendFile(proto) {
    if (!state.current) { toast(t("no_channel")); return; }
    var inp = document.createElement("input"); inp.type = "file"; inp.style.display = "none";
    document.body.appendChild(inp);
    inp.onchange = function () {
      var f = inp.files && inp.files[0];
      document.body.removeChild(inp);
      if (!f) return;
      var fr = new FileReader();
      fr.onload = function () {
        var b64 = bytesToB64(new Uint8Array(fr.result));
        var box = $("send-file-status");
        var progTimer = setInterval(function () {
          api("/send_file/progress").then(function (r) {
            if (r.status === 200 && r.data && box) {
              var d = r.data;
              box.textContent = (d.filename || f.name) + " " + (d.sent || 0) + "/" + (d.total || f.size) + " (" + Math.round(d.pct || 0) + "%)";
            }
          });
        }, 400);
        api("/send_file", { method: "POST", body: { board: state.current, base64: b64, filename: f.name, protocol: proto, timeout_ms: 300000 } }).then(function (r) {
          clearInterval(progTimer);
          if (r.status === 200) { if (box) box.textContent = f.name + " " + f.size + "/" + f.size + " (100%) — 发送完成"; toast("文件发送完成"); }
          else { if (box) box.textContent = f.name + " 发送失败: " + jerr(r); toast("发送失败: " + jerr(r)); }
        }).catch(function () { clearInterval(progTimer); toast("发送失败: network error"); });
      };
      fr.readAsArrayBuffer(f);
    };
    inp.click();
  }
  function openSendMenu(ev) {
    ev.preventDefault();
    var old = $("send-file-menu"); if (old) old.parentNode.removeChild(old);
    var ch = (state.status && (state.status.bridges || []).filter(function (b) { return b.name === state.current; })[0]) || {};
    var protos = ch.channel_type === "link" ? ["raw"] : ["xmodem", "ymodem", "kermit", "srec", "raw"];
    var menu = el("div", { id: "send-file-menu", class: "card", style: "position:fixed;z-index:9999;padding:6px;min-width:180px;box-shadow:0 6px 24px rgba(0,0,0,.35);left:" + ev.clientX + "px;top:" + ev.clientY + "px" });
    menu.appendChild(el("div", { class: "muted", style: "padding:4px 8px", text: "发送文件到 " + (state.current || "") + (ch.channel_type === "link" ? "（SSH 仅 raw）" : "") }));
    protos.forEach(function (p) {
      menu.appendChild(el("button", { class: "btn", style: "display:block;width:100%;text-align:left;margin:2px 0", text: "sendFile:" + p, onclick: function () { menu.parentNode.removeChild(menu); startSendFile(p); } }));
    });
    document.body.appendChild(menu);
    var close = function () { if (menu.parentNode) menu.parentNode.removeChild(menu); document.removeEventListener("mousedown", close); };
    setTimeout(function () { document.addEventListener("mousedown", close); }, 0);
  }
  function keyToBytes(ev) {
    var k = ev.key, ctrl = ev.ctrlKey, alt = ev.altKey, shift = ev.shiftKey;
    if (ctrl && !alt && k.length === 1) {
      var u = k.toUpperCase();
      if (u >= "A" && u <= "Z") return [u.charCodeAt(0) & 0x1f];
      if (k === "[") return [0x1b]; if (k === "\\") return [0x1c]; if (k === "]") return [0x1d];
      if (k === "^") return [0x1e]; if (k === "_") return [0x1f]; if (k === "@" || k === " ") return [0x00];
    }
    if (alt && !ctrl && k.length === 1) return [0x1b].concat(Array.from(new TextEncoder().encode(k)));
    var map = { Enter: "\r", Backspace: "\x7f", Tab: shift ? "\x1b[Z" : "\t", Escape: "\x1b",
      ArrowUp: "\x1b[A", ArrowDown: "\x1b[B", ArrowRight: "\x1b[C", ArrowLeft: "\x1b[D",
      Home: "\x1b[H", End: "\x1b[F", Insert: "\x1b[2~", Delete: "\x1b[3~", PageUp: "\x1b[5~", PageDown: "\x1b[6~" };
    if (map[k]) return Array.from(new TextEncoder().encode(map[k]));
    if (/^F([1-9]|1[0-2])$/.test(k)) {
      var n = parseInt(k.slice(1), 10);
      var seq = n <= 4 ? "\x1bO" + "PQRS"[n - 1] : "\x1b[" + [15, 17, 18, 19, 20, 21, 23, 24][n - 5] + "~";
      return Array.from(new TextEncoder().encode(seq));
    }
    if (k.length === 1 && !ctrl) return Array.from(new TextEncoder().encode(k));
    return null;
  }
  function renderDashboard(root) {
    root.textContent = "";
    var dash = el("div", { class: "dash" });
    dash.appendChild(el("div", { class: "page-head" }, [
      el("h1", { text: "Dashboard" }), el("span", { id: "term-ch", class: "muted", text: state.current || t("no_channel") }),
      el("span", { class: "spacer" }),
      el("button", { class: "btn", text: t("history"), onclick: function () { loadHistory(false); } }),
      el("button", { class: "btn", text: t("full_history"), onclick: function () { loadHistory(true); } }),
      el("button", { class: "btn", text: t("clear_view"), onclick: function () { state.term && state.term.reset(); } }),
      el("button", { class: "btn danger", text: t("clear_server"), onclick: function () {
        modalConfirm(t("confirm"), t("confirm_clear"), function () {
          api("/log/clear", { method: "POST", body: { board: state.current, session_id: state.sid }, headers: { "X-Agent-Session": state.sid } }).then(function (r) { if (r.status === 200) { loadHistory(false); toast("已软清"); } else toast(jerr(r)); });
        });
      } }),
      el("a", { class: "btn", href: "/log/download?board=" + encodeURIComponent(state.current || ""), text: t("download") })
    ]));
    var ch = state.status && (state.status.bridges || []).filter(function (b) { return b.name === state.current; })[0];
    var tools = el("div", { class: "dash-tools" }, [
      el("button", { class: "btn", text: t("timestamp"), onclick: function () { toggleCfg("timestamp"); } }),
      el("button", { class: "btn", text: t("disk_log"), onclick: function () { api("/log/disk", { method: "POST", body: { board: state.current, enabled: true } }).then(function (r) { toast(r.status === 200 ? "磁盘日志已开启" : jerr(r)); }); } }),
      el("button", { class: "btn", text: t("reconnect"), onclick: function () { api("/reconnect", { method: "POST", body: { board: state.current, session_id: state.sid }, headers: { "X-Agent-Session": state.sid } }).then(function (r) { toast(r.status === 200 ? "已重连" : jerr(r)); }); } }),
      el("select", { class: "input", style: "width:auto", onchange: function (e) { api("/channel/configure", { method: "POST", body: { board: state.current, encoding: e.target.value, persist: true } }).then(function (r) { toast(r.status === 200 ? "编码已切换" : jerr(r)); }); } }, [
        el("option", { value: "utf-8", text: "UTF-8" }), el("option", { value: "latin1", text: "Latin-1" })
      ]),
      el("button", { class: "btn", text: "stty sane", onclick: function () {
        modalConfirm("stty sane", "仅在 shell 状态且确认后发送 stty sane？", function () { runCommand("stty sane"); });
      } })
    ]);
    dash.appendChild(tools);
    var wrap = el("div", { id: "term-wrap", class: "term-wrap", tabindex: "0", title: "终端：键盘输入直达通道（不受 Agent 锁限制）" }, [el("pre", { class: "term serial" })]);
    dash.appendChild(wrap);
    dash.appendChild(el("div", { id: "send-file-status", class: "muted", style: "min-height:18px" }));
    var cmd = el("input", { class: "input", placeholder: t("cmd_placeholder"), "aria-label": "命令输入" });
    var cmdbar = el("div", { class: "cmdbar" }, [cmd, el("button", { class: "btn primary", text: t("send_cmd"), onclick: function () { runCommand(cmd.value); cmd.value = ""; } })]);
    cmd.addEventListener("keydown", function (e) { if (e.key === "Enter") { runCommand(cmd.value); cmd.value = ""; } });
    dash.appendChild(cmdbar);
    var sb = el("div", { id: "statusbar", class: "statusbar", text: t("no_channel") });
    dash.appendChild(sb);
    root.appendChild(dash);

    state.term = new Terminal(wrap);
    if (state.current) {
      var c0 = state.status && (state.status.bridges || []).filter(function (b) { return b.name === state.current; })[0];
      state.term.cols = c0 && c0.channel_type === "link" ? Math.max(40, Math.floor(wrap.clientWidth / 8)) : 80;
      state.term.box.querySelector(".term").className = "term " + (c0 && c0.channel_type === "link" ? "ssh" : "serial");
      loadHistory(false).then(function () { openWS(); });
    }
    wrap.addEventListener("keydown", function (ev) {
      if (!state.current) return;
      if (ev.key === "c" && ev.ctrlKey && ev.shiftKey) return; // Ctrl+Shift+C 本地复制
      if (ev.key === "v" && ev.ctrlKey && ev.shiftKey) { ev.preventDefault(); return; }
      var bytes = keyToBytes(ev);
      if (bytes) { ev.preventDefault(); state.term.scrollBottom(); state.term.autoScroll = true; sendBytes(new Uint8Array(bytes)); }
    });
    wrap.addEventListener("paste", function (ev) {
      if (!state.current) return;
      ev.preventDefault();
      var txt = (ev.clipboardData || window.clipboardData).getData("text");
      if (!txt) return;
      var go = function () { var norm = txt.replace(/\r\n/g, "\r").replace(/\n/g, "\r"); for (var i = 0; i < norm.length; i += 65536) sendText(norm.slice(i, i + 65536)); };
      if (/[\r\n]/.test(txt)) modalConfirm(t("confirm"), t("paste_confirm") + " (" + txt.length + " chars)", go); else go();
    });
    wrap.addEventListener("scroll", function () {
      var near = wrap.scrollHeight - wrap.scrollTop - wrap.clientHeight < 24;
      state.term.autoScroll = near;
    });
    wrap.addEventListener("mousedown", function () { wrap.focus(); });
    wrap.addEventListener("contextmenu", openSendMenu);
    if (state.current) setTimeout(function () { wrap.focus(); }, 50);
    refreshStatus();
  }
  function toggleCfg(key) {
    if (!state.current) return;
    var ch = state.status && (state.status.bridges || []).filter(function (b) { return b.name === state.current; })[0];
    var cur = ch ? (key === "timestamp" ? ch.timestamp : null) : null;
    var body = { board: state.current, persist: true }; body[key] = !cur;
    api("/channel/configure", { method: "POST", body: body }).then(function (r) { toast(r.status === 200 ? "已切换" : jerr(r)); refreshStatus(); });
  }
  function runCommand(cmd) {
    if (!state.current) { toast(t("no_channel")); return; }
    if (!cmd) { toast("命令不能为空"); return; }
    api("/command", { method: "POST", body: { board: state.current, command: cmd, session_id: state.sid }, headers: { "X-Agent-Session": state.sid } }).then(function (r) {
      if (r.status === 202) toast("已发送");
      else if (r.status === 423 && r.data) toast("通道被 Agent 锁占用：" + r.data.session_id + "，剩余 " + Math.round((r.data.expires_in_ms || 0) / 1000) + "s");
      else toast("发送失败: " + jerr(r));
    });
  }

  // ---------------- Config / generic pages ----------------
  function field(labelText, input) {
    return el("label", { class: "field" }, [el("span", { text: labelText }), input]);
  }
  function renderConfig(root) {
    root.textContent = "";
    root.appendChild(el("div", { class: "page-head" }, [el("h1", { text: "配置中心" }), el("span", { class: "spacer" })]));
    var basicCard = el("div", { class: "card" }, [el("h2", { text: t("basic") }), el("div", { class: "muted", text: t("loading") })]);
    var uiCard = el("div", { class: "card" }, [el("h2", { text: t("ui_prefs") })]);
    var rawCard = el("div", { class: "card" }, [el("h2", { text: t("raw_json") })]);
    var schemaCard = el("div", { class: "card" }, [el("h2", { text: "配置 Schema" })]);
    var fbCard = el("div", { class: "card" }, [el("h2", { text: t("feedback") })]);
    var updateCard = el("div", { class: "card" }, [el("h2", { text: "系统升级" })]);
    root.appendChild(basicCard); root.appendChild(uiCard); root.appendChild(rawCard); root.appendChild(schemaCard); root.appendChild(fbCard); root.appendChild(updateCard);
    renderUpdateCard(updateCard);

    // UI prefs
    var themeSel = el("select", { class: "input", id: "cfg-theme" });
    state.themes.forEach(function (id) { themeSel.appendChild(el("option", { value: id, text: id })); });
    themeSel.value = state.ui.theme;
    var langSel = el("select", { class: "input", id: "cfg-lang" }, [el("option", { value: "zh-CN", text: "中文" }), el("option", { value: "en", text: "English" })]);
    langSel.value = state.ui.lang === "en" ? "en" : "zh-CN";
    var navSel = el("select", { class: "input", id: "cfg-nav" }, ["same", "blank", "browser"].map(function (v) { return el("option", { value: v, text: v }); }));
    navSel.value = state.ui.nav_open || "same";
    var denSel = el("select", { class: "input", id: "cfg-density" }, ["comfortable", "compact"].map(function (v) { return el("option", { value: v, text: v }); }));
    denSel.value = state.ui.density || "comfortable";
    var macroIn = el("textarea", { class: "input", id: "cfg-macros" }); macroIn.value = JSON.stringify(state.ui.macros || [], null, 2);
    var uiMsg = el("div", { class: "err-text" });
    uiCard.appendChild(el("div", { class: "grid2" }, [field("主题 (154)", themeSel), field("语言", langSel), field("导航打开", navSel), field("密度", denSel)]));
    uiCard.appendChild(field(t("macros"), macroIn));
    uiCard.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("save"), onclick: function () {
      var macros; try { macros = JSON.parse(macroIn.value || "[]"); } catch (e) { uiMsg.textContent = "macros 不是合法 JSON"; return; }
      uiMsg.textContent = "";
      api("/ui_settings", { method: "POST", body: { theme: themeSel.value, lang: langSel.value, nav_open: navSel.value, density: denSel.value, macros: macros } }).then(function (r) {
        if (r.status !== 200) { uiMsg.textContent = jerr(r); return; }
        state.ui = Object.assign(state.ui, r.data); applyUI(); toast("界面偏好已保存");
      });
    } }), uiMsg]));

    // Feedback
    var fbText = el("textarea", { class: "input", placeholder: t("feedback_text") });
    var fbKind = el("select", { class: "input", style: "width:auto" }, ["消息", "建议", "问题", "功能"].map(function (k) { return el("option", { value: k, text: k }); }));
    var fbContact = el("input", { class: "input", placeholder: "联系方式（可选）" });
    var fbMsg = el("div", { class: "err-text" });
    fbCard.appendChild(el("div", { class: "row" }, [fbKind, el("div", { class: "grow" }, [fbContact])]));
    fbCard.appendChild(field(t("feedback_text"), fbText));
    fbCard.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("submit"), onclick: function () {
      api("/feedback", { method: "POST", body: { text: fbText.value, kind: fbKind.value, contact: fbContact.value } }).then(function (r) { fbMsg.textContent = r.status === 200 ? "" : jerr(r); if (r.status === 200) toast("反馈已提交"); });
    } }), fbMsg]));

    // Basic config
    api("/config/basic").then(function (r) {
      basicCard.textContent = ""; basicCard.appendChild(el("h2", { text: t("basic") }));
      if (r.status !== 200) { basicCard.appendChild(el("div", { class: "notice", text: jerr(r) })); return; }
      var b = r.data || {}; var inputs = {};
      ["alias", "http_port", "log_dir", "work_dir", "auto_discover_serial", "auto_follow_active"].forEach(function (k) {
        var v = b[k]; var inp;
        if (typeof v === "boolean") { inp = el("input", { type: "checkbox" }); inp.checked = v; }
        else { inp = el("input", { class: "input" }); inp.value = v == null ? "" : v; }
        inputs[k] = inp; basicCard.appendChild(field(k, inp));
      });
      var msg = el("div", { class: "err-text" });
      basicCard.appendChild(el("div", { class: "row" }, [
        el("button", { class: "btn primary", text: t("save"), onclick: function () {
          var body = {};
          Object.keys(inputs).forEach(function (k) {
            var inp = inputs[k]; var v = inp.type === "checkbox" ? inp.checked : inp.value;
            if (k === "http_port" && v !== "") v = parseInt(v, 10);
            if (v !== "" && v !== b[k]) body[k] = v;
          });
          api("/config/basic", { method: "POST", body: body }).then(function (rr) {
            if (rr.status !== 200) { msg.textContent = jerr(rr); } else { msg.textContent = ""; toast("基础配置已保存" + (rr.data && rr.data.reload_hint ? "；" + rr.data.reload_hint : "")); }
          });
        } }), el("button", { class: "btn", text: t("reload"), onclick: function () { api("/reload", { method: "POST", body: {} }).then(function (rr) { toast(rr.status === 200 ? "已重新加载" : jerr(rr)); }); } }), msg
      ]));
    });

    // Full config raw JSON
    var rawTa = el("textarea", { class: "input", spellcheck: "false", style: "min-height:260px" });
    var rawMsg = el("div", { class: "err-text" });
    rawCard.appendChild(rawTa);
    rawCard.appendChild(el("div", { class: "row" }, [
      el("button", { class: "btn primary", text: t("save"), onclick: function () {
        var obj; try { obj = JSON.parse(rawTa.value); } catch (e) { rawMsg.textContent = "JSON 语法错误: " + e.message; return; }
        api("/config/full", { method: "POST", body: obj }).then(function (rr) {
          if (rr.status !== 200) rawMsg.textContent = jerr(rr); else { rawMsg.textContent = ""; toast("完整配置已保存"); }
        });
      } }),
      el("button", { class: "btn", text: t("reload"), onclick: function () {
        api("/config/full").then(function (rr) { if (rr.status === 200) rawTa.value = JSON.stringify(rr.data, null, 2); else rawMsg.textContent = jerr(rr); });
      } }),
      rawMsg
    ]));

    // Schema table
    api("/config/schema").then(function (r) {
      schemaCard.textContent = ""; schemaCard.appendChild(el("h2", { text: "配置 Schema" }));
      if (r.status !== 200 || !r.data || !r.data.groups) { schemaCard.appendChild(el("div", { class: "notice", text: jerr(r) })); return; }
      state.schema = r.data;
      var tbl = el("table", { class: "table" }, [el("thead", {}, [el("tr", {}, ["分组", "字段", "类型", "默认", "范围/枚举", "说明"].map(function (h) { return el("th", { text: h }); }))])]);
      var tb = el("tbody");
      r.data.groups.forEach(function (g) {
        (g.fields || []).forEach(function (f) {
          var rng = f.enum ? (f.enum || []).join("/") : (f.min != null || f.max != null ? (f.min != null ? f.min : "") + ".." + (f.max != null ? f.max : "") : "");
          tb.appendChild(el("tr", {}, [g.group, f.path, f.type, f.sensitive ? "******" : String(f.default == null ? "" : f.default), rng, f.label + (f.help ? " — " + f.help : "")].map(function (c) { return el("td", { text: c }); })));
        });
      });
      tbl.appendChild(tb); schemaCard.appendChild(tbl);
    });
  }
  function renderUpdateCard(card) {
    var chInp = el("input", { class: "input", placeholder: "channel（可选，如 beta）" });
    var forceBox = el("input", { type: "checkbox" });
    var msg = el("div", { class: "muted", style: "white-space:pre-wrap;margin:8px 0" });
    var logPre = el("pre", { class: "raw", style: "max-height:180px;overflow:auto;display:none" });
    var timer = null;
    var render = function (d) {
      if (!d) return;
      msg.textContent = "阶段: " + d.phase + " · " + (d.percent || 0) + "%\n当前版本: " + (d.version || "") + " · 线上版本: " + (d.latest || "") + (d.notes ? "\n更新说明: " + d.notes : "") + (d.message ? "\n" + d.message : "") + (d.error ? "\n错误: " + d.error : "");
      if (d.log) { logPre.style.display = "block"; logPre.textContent = d.log; } else { logPre.style.display = "none"; }
      if (["done", "error", "latest", "idle"].indexOf(d.phase) >= 0 && timer) { clearInterval(timer); timer = null; }
    };
    var refresh = function () { api("/system/update/status").then(function (r) { if (r.status === 200) render(r.data); }); };
    var start = function (force) {
      card._req = true;
      api("/system/update", { method: "POST", body: { force: force, channel: chInp.value.trim() } }).then(function (r) {
        if (r.status !== 200) { msg.textContent = "启动升级失败: " + jerr(r); return; }
        render(r.data);
        if (!timer) timer = setInterval(refresh, 800);
      });
    };
    card.appendChild(el("div", { class: "row" }, [chInp, el("label", { style: "display:flex;gap:4px;align-items:center" }, [forceBox, "强制重新下载安装"]),
      el("button", { class: "btn primary", text: "检查更新", onclick: function () { start(false); } }),
      el("button", { class: "btn", text: "强制升级", onclick: function () { start(true); } }),
      el("button", { class: "btn", text: t("refresh"), onclick: refresh })]));
    card.appendChild(msg); card.appendChild(logPre);
    refresh();
  }
  function renderTunnelPage(root) {
    root.textContent = "";
    root.appendChild(el("div", { class: "page-head" }, [el("h1", { text: "Tunnel 管理（仅手动启动，重启不自动恢复）" }), el("span", { class: "spacer" }),
      el("button", { class: "btn", text: t("refresh"), onclick: function () { renderTunnelPage(root); } })]));
    var warn = el("div", { class: "notice", style: "border-color:#c77;color:var(--fg)", text: "⚠ 公网暴露风险提示：Tunnel 会把本机 HTTP 服务（以及可选的入站 SSH）映射到公网。启用前请确认已设置 web.require_token / web.token 或强 dashboard 密码，避免未授权访问。" });
    root.appendChild(warn);
    var cfgCard = el("div", { class: "card" }, [el("h2", { text: "Tunnel 配置" }), el("div", { class: "muted", text: t("loading") })]);
    var stCard = el("div", { class: "card" }, [el("h2", { text: "Tunnel 运行状态" })]);
    root.appendChild(cfgCard); root.appendChild(stCard);
    var inputs = {};
    var stPre = el("pre", { class: "raw", text: "加载中…" });
    var pollTimer = null;
    var refreshStatus = function () {
      api("/tunnel/status").then(function (r) {
        if (r.status === 200 && r.data) {
          var d = r.data;
          stPre.textContent = "running: " + d.running + "  frp_ok: " + d.frp_ok + "\nurl: " + (d.url || "-") + "\ninbound_ssh_url: " + (d.inbound_ssh_url || "-") +
            "\nremote_port: " + (d.remote_port || 0) + "  inbound_ssh_remote_port: " + (d.inbound_ssh_remote_port || 0) +
            "\nerror: " + (d.error || "") + "\n--- log ---\n" + (d.log || "");
          if (!d.running && pollTimer) { clearInterval(pollTimer); pollTimer = null; }
        }
      });
    };
    var startPoll = function () { if (!pollTimer) pollTimer = setInterval(refreshStatus, 1200); };
    var btnStart = el("button", { class: "btn primary", text: "启动 Tunnel", onclick: function () {
      modalConfirm("公网暴露风险确认", "启动 Tunnel 会把本机服务经公网隧道暴露到外部，存在被未授权访问的风险；请确认已设置访问 Token（web.require_token / web.token），并确认这是你希望开启的映射。", function () {
        toast("正在启动 Tunnel…");
        api("/tunnel/start", { method: "POST", body: {} }).then(function (r) {
          if (r.status !== 200) toast("启动失败: " + jerr(r)); else toast("Tunnel 已启动");
          refreshStatus(); startPoll();
        });
      });
    } });
    var btnStop = el("button", { class: "btn danger", text: "停止 Tunnel", onclick: function () {
      api("/tunnel/stop", { method: "POST", body: {} }).then(function (r) { toast(r.status === 200 ? "Tunnel 已停止" : jerr(r)); refreshStatus(); });
    } });
    stCard.appendChild(el("div", { class: "row" }, [btnStart, btnStop]));
    stCard.appendChild(stPre);
    api("/tunnel/config").then(function (r) {
      cfgCard.textContent = ""; cfgCard.appendChild(el("h2", { text: "Tunnel 配置" }));
      if (r.status !== 200 || !r.data) { cfgCard.appendChild(el("div", { class: "notice", text: jerr(r) })); return; }
      var cfg = r.data;
      var fields = [
        ["server_addr", "服务器地址"], ["server_port", "服务器端口"], ["token", "Token（敏感）", "password"],
        ["dashboard_user", "Dashboard 用户"], ["dashboard_password", "Dashboard 密码（敏感）", "password"], ["dashboard_port", "Dashboard 端口"],
        ["exe_path", "客户端 exe_path（留空=同目录 eadk-tunnel）"], ["local_host", "本地映射主机"], ["local_port", "本地映射端口（0=当前 HTTP 端口）"],
        ["http_port", "本地健康端口（0=默认 18087）"], ["remote_port", "公网 HTTP 端口（0=自动）"], ["proxy_name", "代理名（可选）"],
        ["inbound_ssh_remote_port", "入站 SSH 公网端口（0=自动 28000-28999）"]
      ];
      var grid = el("div", { class: "grid2" });
      fields.forEach(function (f) {
        var k = f[0]; var inp = el("input", { class: "input", type: f[2] || "text", autocomplete: "off" });
        inp.value = cfg[k] == null ? "" : cfg[k];
        inputs[k] = inp; grid.appendChild(field(f[1], inp));
      });
      cfgCard.appendChild(grid);
      var mapHttp = el("input", { type: "checkbox" }); mapHttp.checked = cfg.map_http !== false;
      var mapSSH = el("input", { type: "checkbox" }); mapSSH.checked = !!cfg.map_inbound_ssh;
      inputs.map_http = mapHttp; inputs.map_inbound_ssh = mapSSH;
      cfgCard.appendChild(el("div", { class: "row" }, [el("label", {}, [mapHttp, " map_http（映射 Manager HTTP）"]), el("label", {}, [mapSSH, " map_inbound_ssh（映射共享入站 SSH 2222）"])]));
      var msg = el("div", { class: "err-text" });
      cfgCard.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("save"), onclick: function () {
        var body = {};
        Object.keys(inputs).forEach(function (k) {
          var inp = inputs[k]; var v = inp.type === "checkbox" ? inp.checked : inp.value;
          if (inp.type !== "checkbox" && ["server_port", "dashboard_port", "local_port", "http_port", "remote_port", "inbound_ssh_remote_port"].indexOf(k) >= 0) {
            if (v === "") return; v = parseInt(v, 10);
          }
          if (inp.type === "checkbox") body[k] = v;
          else if (v !== "" && String(cfg[k]) !== String(v)) body[k] = v;
        });
        api("/tunnel/config", { method: "POST", body: body }).then(function (rr) {
          if (rr.status !== 200) msg.textContent = jerr(rr); else { msg.textContent = ""; toast("Tunnel 配置已保存"); }
        });
      } }), msg]));
    });
    refreshStatus();
    document.addEventListener("visibilitychange", function () { if (document.hidden && pollTimer) { clearInterval(pollTimer); pollTimer = null; } });
  }
  function renderServicePage(root, title, endpoints) {
    root.textContent = "";
    root.appendChild(el("div", { class: "page-head" }, [el("h1", { text: title }), el("span", { class: "spacer" }),
      el("button", { class: "btn", text: t("refresh"), onclick: function () { renderServicePage(root, title, endpoints); } })]));
    var card = el("div", { class: "card" }, [el("div", { class: "muted", text: t("loading") })]);
    root.appendChild(card);
    Promise.all(endpoints.map(function (ep) { return api(ep).then(function (r) { return { ep: ep, r: r }; }); })).then(function (list) {
      card.textContent = "";
      list.forEach(function (x) {
        card.appendChild(el("h2", { text: x.ep }));
        if (x.r.status === 200) {
          var pre = el("pre", { class: "raw", text: x.r.text || JSON.stringify(x.r.data, null, 2) });
          card.appendChild(pre);
        } else {
          card.appendChild(el("div", { class: "notice", text: t("unavailable") + " [" + x.ep + " → " + jerr(x.r) + "]" }));
        }
      });
    });
  }

  function renderPage() {
    var page = document.body.dataset.page || "dashboard";
    var root = $("page-root"); if (!root) return;
    applyUI();
    if (page === "dashboard") { refreshStatus().then(function () { renderDashboard(root); }); }
    else if (page === "config") { renderConfig(root); }
    else if (page === "tftp") { renderServicePage(root, "TFTP / Share 管理", ["/tftp/status", "/tftp/files"]); }
    else if (page === "share") { renderServicePage(root, "Share 浏览", ["/share"]); }
    else if (page === "nfs") { renderServicePage(root, "NFS 管理", ["/nfs/status"]); }
    else if (page === "tcp-forward") { renderServicePage(root, "TCP 转发管理", ["/tcp-forward/status"]); }
    else if (page === "tunnel") { renderTunnelPage(root); }
    else if (page === "relay") { renderServicePage(root, "继电器管理", ["/relays"]); }
    else if (page === "board-actions") { renderServicePage(root, "板卡按钮管理", ["/actions", "/boards"]); }
    else if (page === "button-script") { renderServicePage(root, "按钮脚本编辑", ["/actions"]); }
    else { renderDashboard(root); }
  }

  function bindChrome() {
    $("theme-select").addEventListener("change", function (e) { saveUI({ theme: e.target.value }); });
    $("lang-select").addEventListener("change", function (e) { saveUI({ lang: e.target.value }); renderPage(); });
    $("btn-fullscreen").addEventListener("click", function () { if (document.fullscreenElement) document.exitFullscreen(); else document.documentElement.requestFullscreen && document.documentElement.requestFullscreen(); });
    document.addEventListener("visibilitychange", function () {
      if (state.pollTimer) { clearInterval(state.pollTimer); state.pollTimer = null; startPoll(); }
    });
    window.addEventListener("beforeunload", function () { closeStream(); });
  }

  function sidebarControls() {
    var side = $("sidebar"); if (!side) return;
    var box = el("div", { class: "row", style: "margin-bottom:6px" }, [
      el("input", { id: "ch-search", class: "input", placeholder: t("search"), style: "flex:1;min-width:0" }),
      el("button", { class: "btn", text: t("add"), title: "添加串口通道", onclick: function () {
        var name = window.prompt("通道名"); if (!name) return;
        var dev = window.prompt("串口设备（如 COM250 / /dev/ttyUSB0）"); if (!dev) return;
        api("/boards", { method: "POST", body: { op: "add", type: "board", name: name, serial_device: dev, auto_open: false } }).then(function (r) { toast(r.status === 200 ? "已添加" : jerr(r)); refreshStatus(); });
      } }),
      el("button", { class: "btn", text: t("scan"), onclick: function () {
        api("/serial/ports").then(function (r) { if (r.status === 200 && Array.isArray(r.data)) toast(r.data.map(function (p) { return p.device; }).join(", "), 5000); else toast(jerr(r)); });
      } })
    ]);
    side.insertBefore(box, $("channel-list"));
    box.querySelector("#ch-search").addEventListener("input", refreshStatus);
  }

  function boot() {
    bindChrome(); sidebarControls();
    api("/health").then(function (r) {
      if (r.status === 200 && r.data && r.data.expired) {
        var root = document.getElementById("page-root") || document.body;
        var banner = el("div", { class: "notice", style: "border-color:#c77;margin:8px 0;color:var(--fg)" });
        banner.textContent = "当前版本（" + (r.data.version || "") + "）已超过 " + (r.data.expire_days || 180) + " 天有效期，业务 API 已停用。请前往配置中心的“系统升级”自助升级，或访问 " + (r.data.releases || "") + " 手动下载完整安装包。";
        if (root.parentNode) root.parentNode.insertBefore(banner, root);
      }
    });
    loadBoot().then(function () { applyUI(); renderPage(); });
    setInterval(function () { if (document.body.dataset.page !== "dashboard" && !document.hidden) refreshStatus(); }, 5000);
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot); else boot();
})();