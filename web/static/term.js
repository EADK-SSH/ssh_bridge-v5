/* SSE Bridge v5 Web 终端：内置 fallback（VT 子集 + 键表 + 显示模式）与 xterm.js 优先加载。 */
(function () {
  "use strict";
  var SB = window.SB;
  var RAW_LIMIT = 4 * 1024 * 1024;

  function isWide(c) {
    return (c >= 0x2e80 && c <= 0xa4cf) || (c >= 0xac00 && c <= 0xd7a3) || (c >= 0xf900 && c <= 0xfaff) ||
      (c >= 0xff01 && c <= 0xff60) || (c >= 0x1f300 && c <= 0x1faff);
  }

  function normalizeDisplay(text) {
    // 某些板卡 /etc/profile 的 resize 查询只发 ESC7+999;999H+DSR 而漏发 ESC8，
    // 会让光标停在末行末列导致登录后首个提示符首字符被拆到上一行右侧。补上恢复光标。
    return text.replace(/\x1b7\x1b\[r\x1b\[999;999H\x1b\[6n(?!\x1b8)/g, "$&\x1b8");
  }

  function transformText(text, mode) {
    if (!text) return text;
    if (mode === "raw" || !mode) return normalizeDisplay(text);
    if (mode === "ascii") return text.replace(/[^\x09\x0a\x0d\x20-\x7e]/g, ".");
    if (mode === "mixed") {
      return text.replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/g, function (ch) {
        return "<0x" + ch.charCodeAt(0).toString(16).padStart(2, "0") + ">";
      });
    }
    if (mode === "hex") {
      var bytes = [];
      try { bytes = Array.from(new TextEncoder().encode(text)); } catch (e) { bytes = []; }
      var out = [], printable = "";
      for (var i = 0; i < bytes.length; i += 16) {
        var chunk = bytes.slice(i, i + 16), hex = [], asc = "";
        for (var j = 0; j < 16; j++) {
          if (j < chunk.length) {
            var b = chunk[j];
            hex.push(b.toString(16).padStart(2, "0"));
            asc += (b >= 32 && b <= 126) ? String.fromCharCode(b) : ".";
          } else { hex.push("  "); asc += " "; }
          if (j === 7) hex.push("");
        }
        out.push(i.toString(16).padStart(8, "0") + "  " + hex.join(" ") + "  |" + asc + "|");
      }
      return out.join("\n") + "\n";
    }
    return text;
  }

  function FallbackTerminal(host, opts) {
    opts = opts || {};
    this.host = host;
    this.isXterm = false;
    this.opts = opts;
    this.cols = opts.cols || 80;
    this.rows = opts.rows || 24;
    this.fontSize = opts.fontSize || 14;
    this.mode = opts.mode || "raw";
    this.maxLines = 5000;
    this.lines = [""]; this.row = 0; this.col = 0;
    this.autoScroll = true; this.raf = 0;
    this.decCkm = false; this.bracketedPaste = false;
    this.pending = "";
    this.rawBuf = "";
    this.altSaved = null;
    this.onScroll = opts.onScroll || null;
    this.onCursor = opts.onCursor || null;
    var pre = host.querySelector(".term");
    if (!pre) { pre = document.createElement("pre"); pre.className = "term serial"; host.appendChild(pre); }
    this.pre = pre;
    pre.style.fontSize = this.fontSize + "px";
    pre.classList.toggle("ssh", this.cols !== 80);
    var self = this;
    this._scrollBound = function () {
      if (!self.onScroll) return;
      var near = host.scrollHeight - host.scrollTop - host.clientHeight < 28;
      self.autoScroll = near;
      self.onScroll(near);
    };
    host.addEventListener("scroll", this._scrollBound, { passive: true });
  }
  FallbackTerminal.prototype.className = function () { return this.cols === 80 ? "term serial" : "term ssh"; };
  FallbackTerminal.prototype.reset = function () {
    this.lines = [""]; this.row = 0; this.col = 0; this.rawBuf = ""; this.pending = "";
    this.altSaved = null; this.decCkm = false; this.bracketedPaste = false;
    this.autoScroll = true;
    this.render();
  };
  FallbackTerminal.prototype.appendRaw = function (text) {
    this.rawBuf += text;
    if (this.rawBuf.length > RAW_LIMIT) {
      var cut = this.rawBuf.indexOf("\n", this.rawBuf.length - RAW_LIMIT);
      this.rawBuf = this.rawBuf.slice(cut >= 0 ? cut + 1 : this.rawBuf.length - RAW_LIMIT);
    }
  };
  FallbackTerminal.prototype.feed = function (text, noCapture) {
    if (!text) return;
    if (!noCapture) this.appendRaw(text);
    this._feedDisplay(transformText(text, this.mode));
  };
  FallbackTerminal.prototype.setMode = function (mode) {
    if (!mode || mode === this.mode) return;
    this.mode = mode;
    var raw = this.rawBuf;
    this.lines = [""]; this.row = 0; this.col = 0; this.pending = ""; this.altSaved = null; this.decCkm = false; this.bracketedPaste = false;
    this._feedDisplay(transformText(raw, this.mode));
  };
  FallbackTerminal.prototype.setFontSize = function (px) {
    this.fontSize = px;
    this.pre.style.fontSize = px + "px";
    var self = this;
    if (!this.host.classList.contains("term-ssh")) {
      this.rows = Math.max(5, Math.floor(this.host.clientHeight / Math.max(12, px * 1.35)));
    }
    this.render();
  };
  FallbackTerminal.prototype.setSize = function (cols, rows) {
    if (cols) this.cols = cols;
    if (rows) this.rows = rows;
    this.pre.classList.toggle("ssh", this.cols !== 80);
    this.pre.classList.toggle("serial", this.cols === 80);
    this.render();
  };
  FallbackTerminal.prototype.getCellSize = function () {
    return { width: Math.max(1, this.fontSize * 0.61), height: Math.max(12, this.fontSize * 1.35) };
  };
  FallbackTerminal.prototype.collectPendingAt = function (text, i) {
    // text[i] is ESC; determine whether sequence is incomplete
    var n = text.length;
    if (i + 1 >= n) return true;
    var k = text[i + 1];
    if (k === "[") {
      var j = i + 2;
      if (j >= n) return true;
      if (text.charCodeAt(j) >= 0x30 && text.charCodeAt(j) <= 0x3f) {
        while (j < n && text.charCodeAt(j) >= 0x30 && text.charCodeAt(j) <= 0x3f) j++;
      }
      if (j >= n) return true;
      while (j < n && text.charCodeAt(j) >= 0x20 && text.charCodeAt(j) <= 0x2f) j++;
      return j >= n;
    }
    if (k === "]") {
      var p = i + 2;
      while (p < n) {
        if (text.charCodeAt(p) === 7) return false;
        if (text.charCodeAt(p) === 0x1b && p + 1 < n && text[p + 1] === "\\") return false;
        if (text.charCodeAt(p) === 0x1b && p + 1 >= n) return true;
        p++;
      }
      return true;
    }
    return false;
  };
  FallbackTerminal.prototype._feedDisplay = function (text) {
    if (!text) return;
    if (this.pending) { text = this.pending + text; this.pending = ""; }
    for (var i = 0; i < text.length; i++) {
      var c = text.charCodeAt(i), ch = text[i];
      if (c === 0x1b) {
        if (i + 1 >= text.length || this.collectPendingAt(text, i)) { this.pending = text.slice(i); break; }
        var k = text[i + 1];
        if (k === "[") {
          var p = i + 2, start = p;
          while (p < text.length && text.charCodeAt(p) >= 0x30 && text.charCodeAt(p) <= 0x3f) p++;
          var params = text.slice(start, p), priv = "";
          if (params.charAt(0) === "?") { priv = "?"; params = params.slice(1); }
          while (p < text.length && text.charCodeAt(p) >= 0x20 && text.charCodeAt(p) <= 0x2f) p++;
          if (p >= text.length) { this.pending = text.slice(i); break; }
          var finalCh = text[p]; i = p;
          this.csi(finalCh, params.split(";").map(function (x) { return parseInt(x, 10); }), priv);
          continue;
        } else if (k === "]") {
          var p2 = i + 2;
          while (p2 < text.length) {
            if (text.charCodeAt(p2) === 7) { p2++; break; }
            if (text.charCodeAt(p2) === 0x1b && p2 + 1 < text.length && text[p2 + 1] === "\\") { p2 += 2; break; }
            p2++;
          }
          i = p2 - 1; continue;
        } else if (k === "(" || k === ")" || k === "*" || k === "+") {
          i += 2; continue;
        } else if (k === "M") { // reverse index
          if (this.row > 0) this.row--; else this.lines.unshift("");
          i++; continue;
        } else if (k === "D") { this.newline(); i++; continue; }
        else if (k === "E") { this.col = 0; this.newline(); i++; continue; }
        else if (k === "7") { this.saveCursor(); i++; continue; }
        else if (k === "8") { this.restoreCursor(); i++; continue; }
        else { i++; continue; }
      }
      if (c === 0x0d) { this.col = 0; continue; }
      if (c === 0x0a || c === 0x0b || c === 0x0c) { this.newline(); continue; }
      if (c === 0x08) { if (this.col > 0) this.col--; continue; }
      if (c === 0x09) {
        var next = (Math.floor(this.col / 8) + 1) * 8;
        var tabLine = this.lines[this.row] || "";
        while (tabLine.length < next) tabLine += " ";
        this.lines[this.row] = tabLine;
        this.col = next;
        continue;
      }
      if (c < 0x20 || c === 0x7f) continue;
      var w = isWide(c) ? 2 : 1;
      if (this.col + w > this.cols) this.newline();
      this.putAt(this.col, ch, w);
      this.col += w;
    }
    this.scheduleRender();
  };
  FallbackTerminal.prototype.putAt = function (col, ch, w) {
    var line = this.lines[this.row] || "";
    while (line.length < col) line += " ";
    // replace w columns; wide chars simplified as 2 columns with trailing space
    var arr = line.split("");
    arr[col] = ch;
    if (w === 2) arr[col + 1] = "\u200b";
    this.lines[this.row] = arr.join("").replace(/\u0000/g, "");
  };
  FallbackTerminal.prototype.newline = function () {
    this.row++; this.col = 0;
    if (this.row >= this.lines.length) this.lines.push("");
    if (this.lines.length > this.maxLines) {
      var drop = this.lines.length - this.maxLines;
      this.lines.splice(0, drop); this.row = Math.max(0, this.row - drop);
    }
  };
  FallbackTerminal.prototype.eraseLine = function (mode) {
    var line = this.lines[this.row] || "";
    if (mode === 1) this.lines[this.row] = new Array(this.col).fill(" ").join("") + line.slice(this.col);
    else if (mode === 2) this.lines[this.row] = "";
    else this.lines[this.row] = line.slice(0, this.col);
  };
  FallbackTerminal.prototype.saveCursor = function () { this.saved = { row: this.row, col: this.col, lines: this.lines.slice() }; };
  FallbackTerminal.prototype.restoreCursor = function () { if (this.saved) { this.row = Math.min(this.saved.row, this.lines.length - 1); this.col = this.saved.col; } };
  FallbackTerminal.prototype.csi = function (finalCh, p, priv) {
    var a = function (idx, def) { return (p[idx] == null || isNaN(p[idx]) || p[idx] <= 0) ? def : p[idx]; };
    if (priv === "?") {
      var self = this;
      if (finalCh === "h" || finalCh === "l") {
        var on = finalCh === "h";
        p.forEach(function (v) {
          if (v === 1) self.decCkm = on;
          else if (v === 2004) self.bracketedPaste = on;
          else if (v === 1049) {
            if (on) { self.altSaved = { lines: self.lines, row: self.row, col: self.col }; self.lines = [""]; self.row = 0; self.col = 0; }
            else if (self.altSaved) { self.lines = self.altSaved.lines; self.row = self.altSaved.row; self.col = self.altSaved.col; self.altSaved = null; }
          }
        });
      }
      return;
    }
    switch (finalCh) {
      case "A": this.row = Math.max(0, this.row - a(0, 1)); break;
      case "B": this.row = Math.min(this.lines.length - 1, this.row + a(0, 1)); if (this.lines.length === this.row + 1 && this.lines[this.row] === "") {} break;
      case "C": this.col = Math.min(this.cols - 1, this.col + a(0, 1)); break;
      case "D": this.col = Math.max(0, this.col - a(0, 1)); break;
      case "E": this.row = Math.min(this.lines.length - 1, this.row + a(0, 1)); this.col = 0; break;
      case "F": this.row = Math.max(0, this.row - a(0, 1)); this.col = 0; break;
      case "G": this.col = Math.min(this.cols - 1, a(0, 1) - 1); break;
      case "H": case "f": {
        var tr = a(0, 1), tc = a(1, 1);
        if (tr > this.rows || tc > this.cols) break;
        while (this.lines.length < tr) this.lines.push("");
        this.row = tr - 1;
        this.col = tc - 1;
        break;
      }
      case "d": this.row = Math.min(Math.max(0, a(0, 1) - 1), Math.max(this.lines.length - 1, a(0, 1) - 1)); while (this.row >= this.lines.length) this.lines.push(""); break;
      case "J":
        var jm = p[0] || 0;
        if (jm === 2 || jm === 3) { this.lines = [""]; this.row = 0; this.col = 0; }
        else if (jm === 0) { this.eraseLine(0); this.lines = this.lines.slice(0, this.row + 1); }
        else if (jm === 1) { for (var r = 0; r < this.row; r++) this.lines[r] = ""; this.eraseLine(1); }
        break;
      case "K": this.eraseLine(p[0] || 0); break;
      case "L": {
        var n = a(0, 1); while (n-- > 0) this.lines.splice(this.row, 0, "");
        if (this.lines.length > this.maxLines) this.lines.length = this.maxLines;
        break;
      }
      case "M": {
        var m = a(0, 1); while (m-- > 0 && this.row < this.lines.length) this.lines.splice(this.row, 1);
        if (this.row >= this.lines.length) this.lines.push("");
        break;
      }
      case "P": {
        var pn = a(0, 1), l = this.lines[this.row] || "";
        this.lines[this.row] = l.slice(0, this.col) + l.slice(this.col + pn);
        break;
      }
      case "@": {
        var inN = a(0, 1), s = this.lines[this.row] || "";
        while (s.length < this.col) s += " ";
        this.lines[this.row] = s.slice(0, this.col) + new Array(inN + 1).join(" ") + s.slice(this.col);
        break;
      }
      case "X": {
        var xn = a(0, 1), xl = this.lines[this.row] || "";
        while (xl.length < this.col + xn) xl += " ";
        this.lines[this.row] = xl.slice(0, this.col) + new Array(xn + 1).join(" ") + xl.slice(this.col + xn);
        break;
      }
      default: break;
    }
  };
  FallbackTerminal.prototype.render = function () {
    var out = this.lines.map(function (l) { return l.replace(/\s+$/, ""); }).join("\n");
    if (out !== this._lastOut) { this.pre.textContent = out; this._lastOut = out; }
    if (this.autoScroll) this.scrollBottom();
    if (this.onCursor) this.onCursor(this.getCursor());
  };
  FallbackTerminal.prototype.scheduleRender = function () {
    var self = this; if (this.raf) return;
    this.raf = setTimeout(function () { self.raf = 0; self.render(); }, 16);
  };
  FallbackTerminal.prototype.scrollBottom = function () { this.host.scrollTop = this.host.scrollHeight; };
  FallbackTerminal.prototype.resumeAutoScroll = function () {
    this.autoScroll = true;
    this.scrollBottom();
    if (this.onScroll) this.onScroll(true);
  };
  FallbackTerminal.prototype.getCursor = function () { return { row: this.row + 1, col: this.col + 1 }; };
  FallbackTerminal.prototype.focus = function () { try { this.host.focus(); } catch (e) {} };
  FallbackTerminal.prototype.find = function (q) {
    if (!q) return { count: 0, index: -1 };
    var hits = [];
    for (var i = 0; i < this.lines.length; i++) {
      var idx = 0, line = this.lines[i];
      while (true) {
        var p = line.indexOf(q, idx);
        if (p < 0) break;
        hits.push({ row: i, col: p }); idx = p + q.length;
      }
    }
    if (!hits.length) return { count: 0, index: -1 };
    var h = hits[0];
    var lh = this.fontSize * 1.4;
    this.autoScroll = false;
    this.host.scrollTop = Math.max(0, h.row * lh - this.host.clientHeight / 3);
    if (this.onScroll) this.onScroll(false);
    try {
      var node = this.pre.firstChild;
      if (node && node.nodeType === 3) {
        var off = 0; for (var r = 0; r < h.row; r++) off += this.lines[r].replace(/\s+$/, "").length + 1;
        var range = document.createRange(); range.setStart(node, off + h.col); range.setEnd(node, Math.min(node.length, off + h.col + q.length));
        var sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(range);
      }
    } catch (e) {}
    return { count: hits.length, index: 0 };
  };
  FallbackTerminal.prototype.copyText = function () {
    var sel = window.getSelection && window.getSelection().toString();
    if (sel) return sel;
    return this.lines.join("\n").replace(/\s+$/gm, "");
  };
  FallbackTerminal.prototype.dispose = function () {
    clearTimeout(this.raf);
    if (this._scrollBound) this.host.removeEventListener("scroll", this._scrollBound);
  };

  // ---------- xterm.js loader (optional CDN; failure falls back) ----------
  var xtermPromise = null;
  function rafAvailable() {
    return new Promise(function (resolve) {
      var done = false;
      try {
        requestAnimationFrame(function () { done = true; resolve(true); });
      } catch (e) { resolve(false); return; }
      setTimeout(function () { if (!done) resolve(false); }, 180);
    });
  }
  function loadCssOnce(href) {
    return new Promise(function (resolve) {
      var l = document.createElement("link"); l.rel = "stylesheet"; l.href = href;
      l.onload = resolve; l.onerror = resolve; document.head.appendChild(l);
    });
  }
  function loadScriptOnce(src, timeout) {
    return new Promise(function (resolve, reject) {
      var s = document.createElement("script"); s.src = src; s.async = true;
      var done = false;
      var tm = setTimeout(function () { if (!done) { done = true; reject(new Error("timeout")); } }, timeout || 2000);
      s.onload = function () { if (!done) { done = true; clearTimeout(tm); resolve(); } };
      s.onerror = function () { if (!done) { done = true; clearTimeout(tm); reject(new Error("load failed")); } };
      document.head.appendChild(s);
    });
  }
  var rafGuardInstalled = false;
  function installRafGuard() {
    if (rafGuardInstalled) return;
    rafGuardInstalled = true;
    var nativeRaf = window.requestAnimationFrame ? window.requestAnimationFrame.bind(window) : null;
    var seq = 1, pending = {};
    window.requestAnimationFrame = function (cb) {
      var id = seq++, done = false;
      function finish(ts) {
        if (done) return;
        done = true; delete pending[id];
        try { cb(ts); } catch (e) {}
      }
      var timer = setTimeout(function () { finish(Date.now()); }, 34);
      pending[id] = { timer: timer };
      if (nativeRaf) { try { nativeRaf(function (ts) { clearTimeout(timer); finish(ts); }); } catch (e) {} }
      return id;
    };
    window.cancelAnimationFrame = function (id) {
      var p = pending[id];
      if (p) { clearTimeout(p.timer); delete pending[id]; }
    };
  }
  function preloadXterm() {
    if (xtermPromise) return xtermPromise;
    if (window.Terminal) { SB.state.xtermReady = true; SB.state.xtermTried = true; return Promise.resolve(true); }
    // xterm 的 DOM 渲染器依赖 requestAnimationFrame；若页面所在环境 rAF 被暂停/节流，
    // 仅靠 xterm 自身的 rAF 调度会导致缓冲有内容但画面不刷新，因此用定时器兜底 rAF。
    installRafGuard();
    xtermPromise = Promise.all([
      loadCssOnce("/webui/xterm.css"),
      loadScriptOnce("/webui/xterm.js", 10000)
    ]).then(function () {
      if (!window.Terminal) throw new Error("no Terminal");
      SB.state.xtermReady = true; SB.state.xtermTried = true; return true;
    }).catch(function () {
      SB.state.xtermReady = false; SB.state.xtermTried = true; return false;
    });
    return xtermPromise;
  }
  function cssVar(name, fallback) {
    try { return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || fallback; } catch (e) { return fallback; }
  }
  function XtermAdapter(host, opts) {
    opts = opts || {};
    this.host = host; this.isXterm = true; this.opts = opts;
    this.cols = opts.cols || 80; this.rows = opts.rows || 24;
    this.fontSize = opts.fontSize || 14; this.mode = opts.mode || "raw";
    this.autoScroll = true; this.rawBuf = ""; this.onScroll = opts.onScroll || null; this.onCursor = opts.onCursor || null;
    this._resizing = false; this._stickUntil = 0; this._disposed = false;
    this._viewportEl = null; this._viewportBoundEl = null;
    this._viewportScrollBound = null; this._viewportWheelBound = null;
    this._viewportPointerDownBound = null; this._viewportPointerUpBound = null; this._viewportTouchBound = null;
    this._pointerOnScrollbar = false; this._pointerHitBottom = false; this._pointerUpTimer = 0; this._syncingBuffer = false;
    var pre = host.querySelector(".term"); if (pre) pre.style.display = "none";
    var box = document.createElement("div"); box.className = "xterm-host"; host.appendChild(box);
    this.box = box;
    this.term = new window.Terminal({
      fontSize: this.fontSize,
      fontFamily: "ui-monospace, SFMono-Regular, Consolas, 'Liberation Mono', Menlo, monospace",
      theme: { background: cssVar("--bg-term", "#0a1220"), foreground: cssVar("--term-fg", "#d6e6ff"), cursor: cssVar("--accent", "#4cc9f0"), selectionBackground: "rgba(120,180,255,.35)" },
      scrollback: 5000, convertEol: false, cursorBlink: true, allowProposedApi: true, macOptionIsMeta: true
    });
    var self = this;
    this.term.open(box);
    this.term.resize(this.cols, this.rows);
    // 旧版 xterm 的滚轮/滚动条滚动走 Viewport._handleScroll（suppressScrollEvent=true），
    // 不会触发公开的 term.onScroll；必须直接监听 .xterm-viewport 的原生 scroll 事件，
    // 才能在用户主动上拉时及时解锁自动置底。
    this._bindViewportEvents();
    this._rafOk = false; this._forceRefresh = false; this._refreshTimer = 0;
    try {
      requestAnimationFrame(function () { self._rafOk = true; });
      setTimeout(function () { if (!self._rafOk) { self._forceRefresh = true; if (self.rawBuf) self.scheduleForceRefresh(); } }, 150);
    } catch (e) {}
    this._suppressDepth = 0;
    this.dataDisp = this.term.onData(function (data) {
      if (self._suppressDepth > 0) return;
      if (self.opts.onInput) self.opts.onInput(data);
    });
    this.scrollDisp = this.term.onScroll(function () {
      if (self._resizing || self._syncingBuffer) return;
      if (self._stickUntil && Date.now() <= self._stickUntil) return;
      self._syncScrollState();
    });
    if (this.term.onCursorMove) {
      this.cursorDisp = this.term.onCursorMove(function () { if (self.onCursor) self.onCursor(self.getCursor()); });
    }
  }
  XtermAdapter.prototype.appendRaw = function (text) {
    this.rawBuf += text;
    if (this.rawBuf.length > RAW_LIMIT) {
      var cut = this.rawBuf.indexOf("\n", this.rawBuf.length - RAW_LIMIT);
      this.rawBuf = this.rawBuf.slice(cut >= 0 ? cut + 1 : this.rawBuf.length - RAW_LIMIT);
    }
  };
  XtermAdapter.prototype._domNearBottom = function () {
    var vp = this._viewportEl;
    if (!vp) return true;
    return (vp.scrollHeight - vp.scrollTop - vp.clientHeight) < 2;
  };
  XtermAdapter.prototype._unbindViewportEvents = function () {
    var vp = this._viewportBoundEl;
    if (!vp) return;
    if (this._viewportScrollBound) vp.removeEventListener("scroll", this._viewportScrollBound);
    if (this._viewportWheelBound) vp.removeEventListener("wheel", this._viewportWheelBound);
    if (this._viewportPointerDownBound) {
      vp.removeEventListener("pointerdown", this._viewportPointerDownBound);
      vp.removeEventListener("mousedown", this._viewportPointerDownBound);
    }
    if (this._viewportTouchBound) vp.removeEventListener("touchstart", this._viewportTouchBound);
    if (this._viewportPointerUpBound) {
      window.removeEventListener("pointerup", this._viewportPointerUpBound, true);
      window.removeEventListener("mouseup", this._viewportPointerUpBound, true);
      window.removeEventListener("pointercancel", this._viewportPointerUpBound, true);
    }
    this._viewportBoundEl = null;
  };
  XtermAdapter.prototype._bindViewportEvents = function () {
    if (this._disposed) return;
    if (!this._viewportEl) this._viewportEl = this.box ? this.box.querySelector(".xterm-viewport") : null;
    var vp = this._viewportEl;
    if (!vp || this._viewportBoundEl === vp) return;
    if (this._viewportBoundEl) this._unbindViewportEvents();
    this._viewportBoundEl = vp;
    var self = this;
    if (!this._viewportScrollBound) {
      this._viewportScrollBound = function () { self._handleViewportScroll(); };
      this._viewportWheelBound = function (e) { self._handleViewportWheel(e); };
      this._viewportPointerDownBound = function (e) { self._handleViewportPointerDown(e); };
      this._viewportPointerUpBound = function () { self._handleViewportPointerUp(); };
      this._viewportTouchBound = function () {
        self._stickUntil = 0;
        var tvp = self._viewportEl;
        if (tvp && tvp.scrollHeight - tvp.clientHeight > 1) self._unlockForUserScroll();
      };
    }
    vp.addEventListener("scroll", this._viewportScrollBound, { passive: true });
    vp.addEventListener("wheel", this._viewportWheelBound, { passive: true });
    vp.addEventListener("pointerdown", this._viewportPointerDownBound, { passive: true });
    vp.addEventListener("mousedown", this._viewportPointerDownBound, { passive: true });
    vp.addEventListener("touchstart", this._viewportTouchBound, { passive: true });
    window.addEventListener("pointerup", this._viewportPointerUpBound, true);
    window.addEventListener("mouseup", this._viewportPointerUpBound, true);
    window.addEventListener("pointercancel", this._viewportPointerUpBound, true);
  };
  XtermAdapter.prototype._handleViewportWheel = function (e) {
    this._stickUntil = 0;
    if (e && e.deltaY < 0) {
      var vp = this._viewportEl;
      if (vp && vp.scrollHeight - vp.clientHeight > 1) this._unlockForUserScroll();
    }
  };
  // 拖动原生滚动条期间暂停 xterm 自己的 viewport 同步：旧版 xterm 每次输出/滚动都会在 rAF 里
  // 把 scrollTop 写回 ydisp*rowHeight，这在持续输出时会把正在拖动的原生滚动条“抢回去/打断”。
  // 拖动期间改由 _reconcileBufferWithDom 跟随 DOM scrollTop 更新 buffer，松手后恢复并立即同步。
  XtermAdapter.prototype._beginViewportDrag = function () {
    if (this._dragViewport) return;
    var v = this.term && this.term._core && this.term._core.viewport;
    if (!v || typeof v.syncScrollArea !== "function") return;
    this._dragViewport = v;
    this._dragSyncOriginal = v.syncScrollArea;
    try {
      if (v._refreshAnimationFrame) {
        cancelAnimationFrame(v._refreshAnimationFrame);
        v._refreshAnimationFrame = null;
      }
    } catch (e) {}
    v.syncScrollArea = function () {};
  };
  XtermAdapter.prototype._restoreViewportSync = function () {
    var v = this._dragViewport;
    if (!v) return null;
    v.syncScrollArea = this._dragSyncOriginal;
    this._dragViewport = null;
    this._dragSyncOriginal = null;
    return v;
  };
  XtermAdapter.prototype._handleViewportPointerDown = function (e) {
    if (e && e.button !== undefined && e.button !== 0) return;
    this._stickUntil = 0;
    var vp = this._viewportEl;
    if (!vp) return;
    var rect = vp.getBoundingClientRect();
    var sbw = Math.max(0, vp.offsetWidth - vp.clientWidth);
    var clientRight = rect.left + (vp.clientLeft || 0) + vp.clientWidth;
    var inGutter = e && e.clientX >= clientRight - 0.5 && e.clientX <= rect.right + 1 &&
      e.clientY >= rect.top - 1 && e.clientY <= rect.bottom + 1 && sbw > 0;
    if (!inGutter && sbw <= 3 && e && e.target === vp) {
      inGutter = e.clientX >= rect.right - 18 && e.clientY >= rect.top - 1 && e.clientY <= rect.bottom + 1;
    }
    if (inGutter && vp.scrollHeight - vp.clientHeight > 1) {
      this._pointerOnScrollbar = true;
      this._pointerHitBottom = false;
      this._beginViewportDrag();
      this._unlockForUserScroll();
    }
  };
  XtermAdapter.prototype._handleViewportPointerUp = function () {
    if (!this._pointerOnScrollbar) return;
    this._pointerOnScrollbar = false;
    var self = this;
    if (this._pointerUpTimer) clearTimeout(this._pointerUpTimer);
    this._pointerUpTimer = setTimeout(function () {
      self._pointerUpTimer = 0;
      if (self._disposed) return;
      var hitBottom = self._pointerHitBottom;
      self._pointerHitBottom = false;
      try {
        var vp = self._viewportEl;
        var v = self._restoreViewportSync();
        if (hitBottom && vp) {
          // 用户把滚动条拖到过底部：松开时即使持续输出又进了几行，也按“回到底部”恢复自动置底。
          var b = self.term.buffer.active;
          var rowH = self._domRowHeight(vp, b) || 17;
          var gap = vp.scrollHeight - vp.scrollTop - vp.clientHeight;
          if (gap <= rowH * 4 + 2) {
            self.resumeAutoScroll();
            if (v) { try { v.syncScrollArea(true); } catch (e) {} }
            return;
          }
        }
        if (vp && !self._domNearBottom()) self._reconcileBufferWithDom();
        if (v) { try { v.syncScrollArea(true); } catch (e) {} }
      } catch (e) {}
      self._syncScrollState();
    }, 0);
  };
  XtermAdapter.prototype._handleViewportScroll = function () {
    if (this._disposed || this._resizing) return;
    if (this._stickUntil && Date.now() <= this._stickUntil) return;
    // 自动置底状态下，scroll 事件来自 xterm 自己的程序化贴底（输出增长时 buffer 与 DOM 的更新
    // 存在时序差），绝不能把它当成用户上滚去“对账”，否则流式输出会误解锁并停在半路。
    if (this.autoScroll && !this._pointerOnScrollbar) return;
    // 旧版 xterm 的 _handleScroll 使用 suppressScrollEvent=true；在持续输出时它还会用
    // _ignoreNextScrollEvent 吞掉紧随程序化滚动的用户滚动事件。这里以 DOM scrollTop 为准
    // 把 xterm buffer 校正到用户实际位置（并设置 isUserScrolling），避免输出继续把视图拉回底部。
    this._reconcileBufferWithDom();
    if (this._pointerOnScrollbar) {
      var vp = this._viewportEl;
      if (vp) {
        var gap = vp.scrollHeight - vp.scrollTop - vp.clientHeight;
        var b = null;
        try { b = this.term.buffer.active; } catch (e) {}
        var rowH = this._domRowHeight(vp, b);
        if (gap < 2) this._pointerHitBottom = true;
        else if (rowH && gap > rowH * 3) this._pointerHitBottom = false;
      }
    }
    this._syncScrollState();
  };
  XtermAdapter.prototype._domRowHeight = function (vp, b) {
    var rowH = 0;
    try { rowH = this.term._core._renderService.dimensions.css.cell.height; } catch (e) {}
    if (!(rowH > 1)) {
      var rows = (b && b.rows) || this.rows || 24;
      rowH = vp.scrollHeight / Math.max(1, ((b && b.baseY) || 0) + rows);
    }
    return rowH > 1 ? rowH : 0;
  };
  XtermAdapter.prototype._reconcileBufferWithDom = function () {
    if (this._disposed || this._resizing || this._syncingBuffer) return;
    var vp = this._viewportEl;
    if (!vp) return;
    if (vp.scrollHeight - vp.clientHeight <= 1) return;
    var b = null;
    try { b = this.term.buffer.active; } catch (e) {}
    if (!b) return;
    var rowH = this._domRowHeight(vp, b);
    if (!rowH) return;
    var row = Math.round(vp.scrollTop / rowH);
    row = Math.max(0, Math.min(b.baseY, row));
    if (row === b.viewportY) return;
    this._syncingBuffer = true;
    try { this.term.scrollToLine(row); } catch (e) {}
    this._syncingBuffer = false;
  };
  XtermAdapter.prototype._syncBufferToDom = function () {
    this._reconcileBufferWithDom();
  };
  XtermAdapter.prototype._unlockForUserScroll = function () {
    this._stickUntil = 0;
    this.autoScroll = false;
    if (this.onScroll) this.onScroll(false);
  };
  XtermAdapter.prototype._syncScrollState = function () {
    if (this._disposed || this._resizing) return;
    if (this._stickUntil && Date.now() <= this._stickUntil) return;
    var near = true;
    try {
      var b = this.term.buffer.active;
      if (b) {
        near = b.viewportY >= b.baseY;
      } else if (this._viewportEl) {
        var vp = this._viewportEl;
        near = (vp.scrollHeight - vp.scrollTop - vp.clientHeight) < 2;
      }
    } catch (e) {
      if (this._viewportEl) {
        var el = this._viewportEl;
        near = (el.scrollHeight - el.scrollTop - el.clientHeight) < 2;
      }
    }
    // 拖动滚动条期间先不恢复自动置底，等松开时按“是否到达过底部”统一决定，
    // 避免 feed() 的 scrollBottom 在鼠标还没松开时抢滚动条。
    if (this._pointerOnScrollbar) near = false;
    this.autoScroll = near;
    if (this.onScroll) this.onScroll(near);
  };
  XtermAdapter.prototype.resumeAutoScroll = function () {
    this._stickUntil = 0;
    this.autoScroll = true;
    this.scrollBottom();
    if (this.onScroll) this.onScroll(true);
  };
  XtermAdapter.prototype.reset = function () {
    this.rawBuf = ""; this.autoScroll = true; this._stickUntil = 0;
    try { this.term.reset(); this.term.clear(); } catch (e) {}
  };
  XtermAdapter.prototype.feed = function (text, noCapture, suppressInput) {
    if (!text) return;
    if (!noCapture) this.appendRaw(text);
    var out = transformText(text, this.mode);
    var self = this;
    var afterWrite = function () {
      if (self.autoScroll) self.scrollBottom();
    };
    if (suppressInput) {
      this._suppressDepth++;
      try {
        this.term.write(out, function () {
          if (self._suppressDepth > 0) self._suppressDepth--;
          afterWrite();
        });
      } catch (e) {
        if (this._suppressDepth > 0) this._suppressDepth--;
      }
    } else {
      try { this.term.write(out, afterWrite); } catch (e) { afterWrite(); }
    }
    if (this._forceRefresh) this.scheduleForceRefresh();
    if (this.autoScroll) this.scrollBottom();
  };
  XtermAdapter.prototype.scheduleForceRefresh = function () {
    if (this._refreshTimer) return;
    var self = this;
    this._refreshTimer = setTimeout(function () {
      self._refreshTimer = 0;
      if (document.hidden) return;
      try { self.term.refresh(0, Math.max(0, self.rows - 1)); } catch (e) {}
    }, 40);
  };
  XtermAdapter.prototype.setMode = function (mode) {
    if (!mode || mode === this.mode) return;
    this.mode = mode;
    var raw = this.rawBuf;
    var self = this;
    this._suppressDepth++;
    try {
      this.term.reset(); this.term.clear();
      this.term.write(transformText(raw, mode), function () { if (self._suppressDepth > 0) self._suppressDepth--; });
    } catch (e) {
      if (this._suppressDepth > 0) this._suppressDepth--;
    }
  };
  XtermAdapter.prototype.setFontSize = function (px) {
    this.fontSize = px;
    var pre = this.host.querySelector(".term"); if (pre) pre.style.fontSize = px + "px";
    try { this.term.options.fontSize = px; } catch (e) {}
  };
  XtermAdapter.prototype.getCellSize = function () {
    try {
      var rs = this.term._core && this.term._core._renderService;
      var d = rs && rs.dimensions && rs.dimensions.css && rs.dimensions.css.cell;
      if (d && d.width > 0 && d.height > 0) return { width: d.width, height: d.height };
    } catch (e) {}
    try {
      var screen = this.box && this.box.querySelector(".xterm-screen");
      if (screen && this.cols > 0 && this.rows > 0) {
        var r = screen.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) return { width: r.width / this.cols, height: r.height / this.rows };
      }
    } catch (e) {}
    return { width: Math.max(1, this.fontSize * 0.61), height: Math.max(12, this.fontSize * 1.35) };
  };
  XtermAdapter.prototype.setSize = function (cols, rows) {
    var changed = (cols && cols !== this.cols) || (rows && rows !== this.rows);
    if (cols) this.cols = cols;
    if (rows) this.rows = rows;
    var stick = this.autoScroll;
    if (changed) {
      this._resizing = true;
      try { this.term.resize(this.cols, this.rows); } catch (e) {}
      this._resizing = false;
      this._bindViewportEvents();
    }
    if (stick) {
      this.autoScroll = true;
      this.scrollBottom();
      if (changed) {
        var self = this;
        this._stickUntil = Date.now() + 120;
        try {
          requestAnimationFrame(function () {
            if (self._stickUntil && Date.now() <= self._stickUntil) { self.autoScroll = true; self.scrollBottom(); }
          });
        } catch (e) {}
        setTimeout(function () {
          self._stickUntil = 0;
          if (self.autoScroll) self.scrollBottom();
        }, 120);
      }
    }
  };
  XtermAdapter.prototype.scrollBottom = function () { try { this.term.scrollToBottom(); } catch (e) {} };
  XtermAdapter.prototype.focus = function () { try { this.term.focus(); } catch (e) {} };
  XtermAdapter.prototype.getCursor = function () {
    try { var p = this.term.buffer.active; return { row: (p ? p.cursorY : 0) + 1, col: (p ? p.cursorX : 0) + 1 }; }
    catch (e) { return { row: 1, col: 1 }; }
  };
  XtermAdapter.prototype.find = function (q) {
    if (!q) return { count: 0, index: -1 };
    var raw = this.rawBuf.replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, "").replace(/\x1b\][^\x07\x1b]*(\x07|\x1b\\)/g, "");
    var n = raw.split(q).length - 1;
    if (!n) return { count: 0, index: -1 };
    var idx = 0, found = 0, maxIdx = this.rawBuf.length;
    while ((idx = this.rawBuf.indexOf(q, idx)) >= 0 && found < 1) { maxIdx = idx; found++; }
    try { this.term.select(0, 0, q.length); } catch (e) {}
    return { count: n, index: 0 };
  };
  XtermAdapter.prototype.copyText = function () {
    var sel = window.getSelection && window.getSelection().toString();
    if (sel) return sel;
    try { var s = this.term.getSelection(); if (s) return s; } catch (e) {}
    return this.rawBuf;
  };
  XtermAdapter.prototype.paste = function (txt) {
    if (this.opts.onInput) this.opts.onInput(txt);
  };
  XtermAdapter.prototype.dispose = function () {
    this._disposed = true;
    if (this._refreshTimer) { clearTimeout(this._refreshTimer); this._refreshTimer = 0; }
    if (this._pointerUpTimer) { clearTimeout(this._pointerUpTimer); this._pointerUpTimer = 0; }
    try {
      this._restoreViewportSync();
      this._unbindViewportEvents();
      if (this.dataDisp) this.dataDisp.dispose(); if (this.scrollDisp) this.scrollDisp.dispose(); if (this.cursorDisp) this.cursorDisp.dispose();
    } catch (e) {}
    try { this.term.dispose(); } catch (e) {}
    var pre = this.host.querySelector(".term"); if (pre) pre.style.display = "";
    if (this.box && this.box.parentNode) this.box.parentNode.removeChild(this.box);
  };

  function create(host, opts) {
    if (SB.state.xtermReady && window.Terminal && opts.preferXterm !== false) return new XtermAdapter(host, opts);
    return new FallbackTerminal(host, opts);
  }

  // 按 §6.2 键表生成 fallback 发送字节（xterm 自身处理，仅 fallback 使用）
  function keyEventToBytes(ev, term) {
    var k = ev.key, ctrl = ev.ctrlKey, alt = ev.altKey, shift = ev.shiftKey;
    if (ctrl && shift && (k === "C" || k === "c" || k === "V" || k === "v")) return null;
    if (ctrl && !alt && k.length === 1) {
      var u = k.toUpperCase();
      if (u >= "A" && u <= "Z") return [u.charCodeAt(0) & 0x1f];
      if (k === "[") return [0x1b]; if (k === "\\") return [0x1c]; if (k === "]") return [0x1d];
      if (k === "^") return [0x1e]; if (k === "_") return [0x1f]; if (k === "@" || k === " " || k === "2") return [0x00];
      return null;
    }
    var mod = 1 + (shift ? 1 : 0) + (alt ? 2 : 0) + (ctrl ? 4 : 0);
    var arrows = { ArrowUp: "A", ArrowDown: "B", ArrowRight: "C", ArrowLeft: "D", Home: "H", End: "F" };
    if (arrows[k]) {
      var app = term && term.decCkm;
      if (mod === 1) return Array.from(new TextEncoder().encode(app ? "\x1bO" + arrows[k] : "\x1b[" + arrows[k]));
      return Array.from(new TextEncoder().encode("\x1b[1;" + mod + arrows[k]));
    }
    var tilde = { Insert: 2, Delete: 3, PageUp: 5, PageDown: 6, F5: 15, F6: 17, F7: 18, F8: 19, F9: 20, F10: 21, F11: 23, F12: 24 };
    if (tilde[k]) return Array.from(new TextEncoder().encode("\x1b[" + tilde[k] + (mod > 1 ? ";" + mod : "") + "~"));
    var fs = { F1: "P", F2: "Q", F3: "R", F4: "S" };
    if (fs[k]) {
      if (mod === 1) return Array.from(new TextEncoder().encode("\x1bO" + fs[k]));
      return Array.from(new TextEncoder().encode("\x1b[1;" + mod + fs[k]));
    }
    if (k === "Enter") return [0x0d];
    if (k === "Backspace") return [0x7f];
    if (k === "Tab") return shift ? Array.from(new TextEncoder().encode("\x1b[Z")) : [0x09];
    if (k === "Escape") return [0x1b];
    if (alt && !ctrl && k.length === 1) return [0x1b].concat(Array.from(new TextEncoder().encode(k)));
    if (k.length === 1 && !ctrl && !alt) return Array.from(new TextEncoder().encode(k));
    return null;
  }

  SB.Term = {
    FallbackTerminal: FallbackTerminal, XtermAdapter: XtermAdapter, create: create, preloadXterm: preloadXterm,
    keyEventToBytes: keyEventToBytes, transformText: transformText
  };
})();