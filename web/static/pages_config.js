/* SSH Bridge v5 管理页面（一）：配置中心、TFTP/Share、NFS、TCP 转发、Tunnel、上传器。 */
(function () {
  "use strict";
  var SB = window.SB, S = SB.state, t = SB.t, el = SB.el, $ = SB.$;
  var timers = [];
  function addTimer(id) { timers.push(id); return id; }
  function clearTimers() { timers.forEach(function (x) { clearTimeout(x); clearInterval(x); }); timers = []; }
  function pageHead(title, rightKids) {
    var r = el("div", { class: "page-head" }, [el("h1", { text: title }), el("span", { class: "spacer" })]);
    (rightKids || []).forEach(function (k) { r.appendChild(k); });
    return r;
  }
  function refreshBtn(fn) { return el("button", { class: "btn", text: t("refresh"), onclick: fn }); }
  function notice(text, kind) { return el("div", { class: "notice " + (kind || ""), text: text }); }
  function channelOptions(includeEmpty) {
    var opts = includeEmpty ? [{ value: "", label: t("all_channels") }] : [];
    ((S.status && S.status.bridges) || []).forEach(function (b) {
      var link = b.channel_type === "link" || b.type === "ssh";
      opts.push({ value: b.name, label: b.name + (link ? " (SSH)" : "") });
    });
    return opts;
  }
  function channelSelect(onChange, includeEmpty) {
    var cur = S.current || "";
    var sel = SB.select(cur, channelOptions(includeEmpty));
    sel.setAttribute("aria-label", t("select_channel"));
    if (onChange) sel.addEventListener("change", function () { onChange(sel.value); });
    return sel;
  }
  function clone(v) { return JSON.parse(JSON.stringify(v)); }
  function schemaEnumLabel(f, actualPath, v) {
    var key = String((f && f.path) || actualPath || "").split(".").pop();
    if (key === "nav_open") return v === "same" ? t("nav_same") : (v === "blank" ? t("nav_blank") : (v === "browser" ? t("nav_browser") : v));
    if (key === "density") return v === "compact" ? t("compact") : (v === "comfortable" ? t("comfortable") : v);
    return SB.enumLabel(key, v);
  }
  function isBaudPath(p) { return p === "baudrate" || /(^|\.)baudrate$/.test(p); }
  function isDatabitsPath(p) { return p === "databits" || /(^|\.)databits$/.test(p); }
  function isRelayChannelsPath(p) { return /(^|\.)relay_channels$/.test(p); }
  function isSerialPortPath(p) {
    return /(^|\.)serial_device$/.test(p) || /^relays\.[^.]+\.(port|linux_port|windows_port)$/.test(p);
  }
  function navOptions() {
    return [{ value: "same", label: t("nav_same") }, { value: "blank", label: t("nav_blank") }, { value: "browser", label: t("nav_browser") }];
  }
  var SCHEMA_GROUP_EN = {
    default: "Basic service", web: "Web page", agent: "Agent access", inbound_ssh: "Shared inbound SSH",
    tftp: "TFTP file service", nfs: "NFS file service", board_net: "Board network", agent_net: "Agent network",
    tcp_forward: "Board TCP forward", tunnel: "Tunnel", share: "Share folder", discovery: "Device discovery",
    relays: "Relays", boards: "Serial channels", ssh: "SSH Link"
  };
  var SCHEMA_FIELD_EN = {
    alias: "Host alias", http_port: "HTTP port", work_dir: "Work dir", log_dir: "Log root",
    buffer_size: "Log ring size", log_enabled: "Disk log", username: "Username", password: "Password",
    login_credentials: "Login candidates", auto_discover_serial: "Auto-discover serial", auto_follow_active: "Auto-follow active",
    discoverable: "Discoverable", serial_device: "Serial device", baudrate: "Baudrate", databits: "Data bits",
    parity: "Parity", stopbits: "Stop bits", flowcontrol: "Flow control", dtr: "DTR", rts: "RTS",
    line_ending: "Line ending", encoding: "Encoding", auto_open: "Auto open", timestamp: "Timestamp",
    connect_timeout: "Connect timeout", keepalive: "Keepalive", enable: "Enable", require_token: "Require token",
    token: "Token", port: "Port", root: "Root", bind_ip: "Bind IP", create_board_dirs: "Create board dirs",
    allow_write: "Allow write", export_alias: "Export alias", uid: "UID", gid: "GID", cidr: "CIDR",
    host_ip: "Host IP", listen_ip: "Listen IP", port_base: "Port base", target_port: "Target port",
    rules: "Rules", board_cidr: "Board CIDR", server_addr: "Server address", server_port: "Server port",
    dashboard_port: "Dashboard port", dashboard_user: "Dashboard user", dashboard_password: "Dashboard password",
    local_host: "Local host", local_port: "Local port", remote_port: "Remote HTTP port", map_http: "Map HTTP",
    map_inbound_ssh: "Map inbound SSH", inbound_ssh_remote_port: "Inbound SSH remote port", proxy_name: "Proxy name",
    exe_path: "Tunnel client path", relay_channels: "Relay channels", io_inverted: "IO inverted",
    post_write_delay_ms: "Post-write delay", polarity_inverted: "Polarity inverted", name: "Name",
    target_host: "Target host", target_username: "Target username", target_password: "Target password",
    term: "Terminal type", width: "PTY width", height: "PTY height", buttons: "Buttons", actions: "Legacy actions",
    relay_actions: "Legacy relay actions", inbound_port: "Inbound compat port", linux_port: "Linux serial path",
    pause_seconds: "Pause Agent countdown"
  };
  function schemaGroupLabel(g) {
    if (S.ui.lang === "en") return SCHEMA_GROUP_EN[g.group] || (g.group || "");
    return g.label || g.group || "";
  }
  function schemaFieldLabel(f, path) {
    if (S.ui.lang !== "en") return f.label || f.path || path;
    var suffix = String(path || f.path || "").split(".").pop();
    if (path && path.indexOf("relays.") === 0 && suffix === "port") return "Serial port name";
    if (path && path.indexOf("boards.") === 0 && suffix === "port") return "Compat port";
    if (path && path.indexOf("default.") === 0 && (suffix === "baudrate" || suffix === "databits" || suffix === "parity" || suffix === "stopbits" || suffix === "flowcontrol" || suffix === "dtr" || suffix === "rts" || suffix === "line_ending" || suffix === "encoding" || suffix === "auto_open" || suffix === "timestamp" || suffix === "connect_timeout" || suffix === "keepalive" || suffix === "serial_device" || suffix === "discoverable")) return "Default " + SCHEMA_FIELD_EN[suffix].toLowerCase();
    if (path && path.indexOf("tunnel.") === 0 && suffix === "port") return "Tunnel port";
    return SCHEMA_FIELD_EN[suffix] || suffix || (f.path || "");
  }
  function schemaHelpText(f) {
    var generic = "default: " + (f.default === undefined ? "" : JSON.stringify(f.default)) + ((f.min != null || f.max != null) ? " · range " + (f.min != null ? f.min : "") + ".." + (f.max != null ? f.max : "") : "");
    if (S.ui.lang === "en") return generic;
    return f.help || generic;
  }
  function makeProgress() {
    var bar = el("div", { class: "progress-bar" });
    var txt = el("div", { class: "muted", text: "" });
    return { wrap: el("div", { class: "progress-wrap" }, [el("div", { class: "progress" }, [bar]), txt]), bar: bar, txt: txt };
  }

  // ---------- Uploaders ----------
  function uploadChunked(file, target, opts) {
    opts = opts || {};
    var CHUNK = 1024 * 1024, offset = 0, retries = 0, zeroSent = false;
    var ctrl = null;
    opts._cancel = function () { opts._cancelled = true; if (ctrl) { try { ctrl.abort(); } catch (e) {} } };
    function aborted() { return !!opts._cancelled; }
    function sendChunk(buf, off) {
      if (aborted()) return Promise.reject(new Error(t("upload_canceled")));
      ctrl = new AbortController();
      retries = 0;
      var attempt = function () {
        if (aborted()) return Promise.reject(new Error(t("upload_canceled")));
        var path = "/tftp/upload?path=" + encodeURIComponent(target) + "&offset=" + off + "&md5=0";
        return SB.api(path, { method: "POST", body: buf, headers: { "Content-Type": "application/octet-stream" }, signal: ctrl.signal }).then(function (r) {
          if (r.status === 200 && r.data && r.data.ok) return r;
          var retryable = !r.status || r.status >= 500 || r.status === 429 || r.networkError;
          if (aborted()) throw new Error(t("upload_canceled"));
          if (retryable && retries < 3) {
            retries++;
            if (opts.onRetry) opts.onRetry(retries);
            return new Promise(function (res) { setTimeout(res, 200 * retries); }).then(attempt);
          }
          throw new Error(SB.jerr(r));
        }, function (e) {
          if (aborted()) throw new Error(t("upload_canceled"));
          if (retries < 3) { retries++; if (opts.onRetry) opts.onRetry(retries); return new Promise(function (res) { setTimeout(res, 200 * retries); }).then(attempt); }
          throw new Error("network error");
        });
      };
      return attempt();
    }
    return new Promise(function (resolve, reject) {
      function next() {
        if (aborted()) { reject(new Error(t("upload_canceled"))); return; }
        if (file.size === 0 && !zeroSent) {
          zeroSent = true;
          sendChunk(new ArrayBuffer(0), 0).then(function () {
            if (opts.onProgress) opts.onProgress(0, 0, 100);
            next();
          }).catch(function (e) { reject(e); });
          return;
        }
        if (offset >= file.size) {
          if (opts.onProgress) opts.onProgress(file.size, file.size, 100);
          // server md5 + optional local verify
          SB.api("/tftp/md5?path=" + encodeURIComponent(target)).then(function (r) {
            var serverMd5 = r.status === 200 && r.data ? r.data.md5 : null;
            if (file.size > 64 * 1024 * 1024) { resolve({ md5: serverMd5, verified: null, size: file.size }); return; }
            file.slice(0, file.size).arrayBuffer().then(function (ab) {
              var local = SB.md5Hex(new Uint8Array(ab));
              resolve({ md5: serverMd5 || local, localMd5: local, verified: serverMd5 ? (local === serverMd5) : null, size: file.size });
            }, function () { resolve({ md5: serverMd5, verified: null, size: file.size }); });
          }, function () { resolve({ md5: null, verified: null, size: file.size }); });
          return;
        }
        var end = Math.min(file.size, offset + CHUNK);
        file.slice(offset, end).arrayBuffer().then(function (buf) {
          return sendChunk(buf, offset).then(function () {
            offset = end;
            if (opts.onProgress) opts.onProgress(offset, file.size, Math.round(offset * 100 / Math.max(1, file.size)));
            next();
          });
        }).catch(function (e) { reject(e); });
      }
      next();
    });
  }
  // 带进度/取消的 TFTP 分片上传弹窗
  function uploadWithModal(file, targetPath, onDone) {
    var pr = makeProgress();
    var opts = {
      onProgress: function (sent, total, pct) {
        pr.bar.style.width = Math.max(0, Math.min(100, pct)) + "%";
        pr.txt.textContent = SB.fmtBytes(sent) + " / " + SB.fmtBytes(total) + " (" + pct + "%)";
      },
      onRetry: function (n) { if (pr.txt) pr.txt.textContent += " · " + t("retry") + " " + n + "/3"; }
    };
    var body = el("div", {}, [el("div", { class: "muted", text: targetPath + " · " + SB.fmtBytes(file.size) }), pr.wrap]);
    SB.openModal({ title: t("upload_title"), body: body, hideOk: true, cancelText: t("cancel_upload"), onCancel: function () { if (opts._cancel) opts._cancel(); } });
    uploadChunked(file, targetPath, opts).then(function (res) {
      if (res.verified === false) SB.toast(t("md5_mismatch"), 4000); else SB.toast(t("upload_done") + (res.md5 ? " · MD5 " + res.md5 : ""));
      SB.modalClose(); if (onDone) onDone(res);
    }).catch(function (e) {
      var msg = String(e && e.message || e);
      SB.toast(opts._cancelled || msg.indexOf("cancel") >= 0 || msg.indexOf("canceled") >= 0 ? t("upload_canceled") : t("upload_failed") + ": " + msg);
      SB.modalClose(); if (onDone) onDone(null);
    });
  }
  function uploadMultipart(files, dir, opts) {
    opts = opts || {};
    return new Promise(function (resolve, reject) {
      var xhr = new XMLHttpRequest();
      opts._cancel = function () { opts._cancelled = true; try { xhr.abort(); } catch (e) {} };
      var fd = new FormData();
      if (dir) fd.append("dir", dir);
      Array.prototype.forEach.call(files, function (f) { fd.append("file", f, f.name); });
      xhr.open("POST", "/share/upload");
      if (S.token) xhr.setRequestHeader("Authorization", "Bearer " + S.token);
      xhr.upload.onprogress = function (ev) {
        if (ev.lengthComputable && opts.onProgress) opts.onProgress(ev.loaded, ev.total, Math.round(ev.loaded * 100 / Math.max(1, ev.total)));
      };
      xhr.onload = function () {
        var data = null; try { data = JSON.parse(xhr.responseText); } catch (e) {}
        if (xhr.status >= 200 && xhr.status < 300) resolve(data || { ok: true });
        else reject(new Error((data && (data.error || data.message)) || ("HTTP " + xhr.status)));
      };
      xhr.onerror = function () { reject(new Error(opts._cancelled ? t("upload_canceled") : "network error")); };
      xhr.onabort = function () { reject(new Error(t("upload_canceled"))); };
      xhr.send(fd);
    });
  }
  function uploadMultipartModal(files, dir, onDone) {
    var pr = makeProgress();
    var opts = {
      onProgress: function (sent, total, pct) {
        pr.bar.style.width = Math.max(0, Math.min(100, pct)) + "%";
        pr.txt.textContent = SB.fmtBytes(sent) + " / " + SB.fmtBytes(total) + " (" + pct + "%)";
      }
    };
    var body = el("div", {}, [el("div", { class: "muted", text: (dir || "/") + " · " + t("upload_files_count", { n: files.length }) }), pr.wrap]);
    SB.openModal({ title: t("upload_title"), body: body, hideOk: true, cancelText: t("cancel_upload"), onCancel: function () { if (opts._cancel) opts._cancel(); } });
    uploadMultipart(files, dir, opts).then(function (res) {
      SB.toast(t("upload_done")); SB.modalClose(); if (onDone) onDone(res);
    }).catch(function (e) {
      var msg = String(e && e.message || e);
      SB.toast(opts._cancelled || msg.indexOf("cancel") >= 0 || msg.indexOf("canceled") >= 0 ? t("upload_canceled") : t("upload_failed") + ": " + msg);
      SB.modalClose(); if (onDone) onDone(null);
    });
  }

// ---------- Config page（选项卡式：一个选项卡=一个配置功能，一屏一个功能） ----------
  var CONFIG_TABS = [
    { id: "overview", icon: "◉", label: "总览", type: "custom" },
    { id: "default", icon: "⚙", label: "基础配置", groups: ["default"] },
    { id: "boards", icon: "▣", label: "串口通道", groups: ["boards"], inst: "boards" },
    { id: "ssh", icon: "⇄", label: "SSH Link", groups: ["ssh"], inst: "ssh" },
    { id: "relays", icon: "⚡", label: "继电器", groups: ["relays"], inst: "relays" },
    { id: "network", icon: "☍", label: "网络转发", groups: ["board_net", "agent_net", "discovery", "tcp_forward"] },
    { id: "files", icon: "📁", label: "文件共享", groups: ["tftp", "nfs", "share"] },
    { id: "access", icon: "⚿", label: "Web/Agent", groups: ["web", "agent", "inbound_ssh"] },
    { id: "tunnel", icon: "☁", label: "Tunnel", groups: ["tunnel"] },
    { id: "ui", icon: "🎨", label: "界面偏好", type: "ui" },
    { id: "raw", icon: "{}", label: "原始 JSON", type: "raw" },
    { id: "feedback", icon: "✉", label: "反馈", type: "feedback" },
    { id: "update", icon: "⬆", label: "系统升级", type: "update" }
  ];
  var lastConfigTab = "overview";
  function configTabLabel(tab) {
    var k = "cfg_tab_" + tab.id;
    var s = t(k);
    return (s && s !== k) ? s : tab.label;
  }
  function schemaGroupOfData(schema, id) {
    var list = (schema && schema.groups) || [];
    for (var i = 0; i < list.length; i++) if (list[i].group === id) return list[i];
    return { group: id, label: id, fields: [] };
  }
  function wildcardSuffix(rawPath, group) {
    if (!rawPath) return "";
    var fp = rawPath.indexOf(group + ".") === 0 ? rawPath : group + "." + rawPath;
    if (fp.indexOf(group + ".*.") === 0) return fp.slice(group.length + 3);
    return fp;
  }
  function renderConfig(root, initialTab) {
    clearTimers();
    SB.clear(root);
    root.appendChild(pageHead(t("nav_config"), [refreshBtn(function () { renderConfig(root, activeTab); })]));
    var tabs = CONFIG_TABS.map(function (x) { return x.id; });
    var activeTab = (initialTab && tabs.indexOf(initialTab) >= 0) ? initialTab : (tabs.indexOf(lastConfigTab) >= 0 ? lastConfigTab : "overview");
    var schema = null, baseSnap = null, schemaErr = null;

    var tabBar = el("div", { class: "config-tabs", role: "tablist", "aria-label": t("nav_config") });
    var panes = el("div", { class: "config-panes" });
    root.appendChild(el("div", { class: "config-shell" }, [tabBar, panes]));

    var tabBtns = {}, paneEls = {}, inits = {};
    CONFIG_TABS.forEach(function (tab) {
      var btn = el("button", { class: "config-tab", type: "button", role: "tab", id: "cfg-tab-" + tab.id, "aria-controls": "cfg-pane-" + tab.id, "aria-selected": "false", title: configTabLabel(tab) },
        [el("span", { class: "cfg-tab-ic", text: tab.icon, "aria-hidden": "true" }), el("span", { text: configTabLabel(tab) })]);
      btn.addEventListener("click", function () { showTab(tab.id); });
      tabBar.appendChild(btn); tabBtns[tab.id] = btn;
      var pane = el("div", { class: "config-pane hidden", role: "tabpanel", id: "cfg-pane-" + tab.id, "aria-labelledby": "cfg-tab-" + tab.id, "data-tab": tab.id });
      panes.appendChild(pane); paneEls[tab.id] = pane;
      var card = el("div", { class: "card config-card" });
      var head = el("div", { class: "card-head" }, [el("h2", {}, [el("span", { class: "cfg-head-ic", text: tab.icon, "aria-hidden": "true" }), el("span", { text: configTabLabel(tab) })]), el("span", { class: "spacer" })]);
      var body = el("div", { class: "config-body" }, [el("div", { class: "muted", text: t("loading") })]);
      card.appendChild(head); card.appendChild(body); pane.appendChild(card);
      tab._head = head; tab._body = body;
    });

    function showTab(id) {
      activeTab = id; lastConfigTab = id;
      CONFIG_TABS.forEach(function (tab) {
        var on = tab.id === id;
        tabBtns[tab.id].classList.toggle("active", on);
        tabBtns[tab.id].setAttribute("aria-selected", on ? "true" : "false");
        tabBtns[tab.id].tabIndex = on ? 0 : -1;
        paneEls[tab.id].classList.toggle("hidden", !on);
      });
      if (inits[id]) { var fn = inits[id]; delete inits[id]; fn(); }
    }
    tabBar.addEventListener("keydown", function (ev) {
      if (ev.key !== "ArrowLeft" && ev.key !== "ArrowRight") return;
      var i = tabs.indexOf(activeTab), n = tabs.length;
      var ni = ev.key === "ArrowRight" ? (i + 1) % n : (i - 1 + n) % n;
      showTab(tabs[ni]); tabBtns[tabs[ni]].focus(); ev.preventDefault();
    });

    // ---------- 自定义选项卡（按需加载） ----------
    var TH = function (tab, right) {
      var h = tab._head; var old = h.querySelector(".cfg-head-extra"); if (old) h.removeChild(old);
      if (right) { var box = el("div", { class: "cfg-head-extra row wrap" }, right); h.appendChild(box); }
    };
    function loadOverview(tab) {
      SB.clear(tab._body);
      renderServiceOverview(tab._body, root);
      var info = el("div", { class: "config-info" });
      SB.api("/config/basic").then(function (r) {
        if (r.status !== 200 || !r.data) return;
        var b = r.data;
        info.appendChild(el("div", { class: "kv-grid" }, [
          el("span", { class: "muted", text: t("config_path") }), el("code", { text: b.config_path || "-" }),
          el("span", { class: "muted", text: t("work_dir") }), el("code", { text: b.work_dir || b.work_dir_cfg || "-" }),
          el("span", { class: "muted", text: t("log_dir") }), el("code", { text: b.log_dir || b.log_dir_cfg || "-" })
        ]));
      });
      tab._body.appendChild(info);
    }
    function loadUI(tab) {
      SB.clear(tab._body); renderUICard(tab._body);
    }
    function loadFeedback(tab) {
      SB.clear(tab._body); renderFeedbackCard(tab._body);
    }
    function loadUpdate(tab) {
      SB.clear(tab._body); renderUpdateCard(tab._body);
    }
    function loadRaw(tab) {
      SB.clear(tab._body);
      var ta = SB.textarea("", { rows: 18, class: "mono config-raw-ta" });
      ta.setAttribute("aria-label", t("raw_config"));
      var msg = SB.formMsg();
      SB.api("/config/full").then(function (rf) {
        if (rf.status === 200) ta.value = JSON.stringify(rf.data, null, 2);
        else { msg.textContent = SB.jerr(rf); msg.style.display = "block"; }
      });
      tab._body.appendChild(ta); tab._body.appendChild(msg);
      tab._body.appendChild(el("div", { class: "row config-actions" }, [
        el("button", { class: "btn primary", text: t("save_full"), onclick: function () {
          return SB.exclusive(this, function () {
            var obj; try { obj = JSON.parse(ta.value); } catch (e) { msg.textContent = t("json_syntax_error", { err: e.message }); msg.style.display = "block"; return; }
            msg.style.display = "none";
            return SB.api("/config/full", { method: "POST", body: obj }).then(function (rr) {
              if (rr.status === 200) { SB.toast(t("config_saved")); renderConfig(root, "raw"); }
              else { msg.textContent = SB.jerr(rr); msg.style.display = "block"; }
            });
          });
        } }),
        el("button", { class: "btn", text: t("load_full"), onclick: function () {
          SB.api("/config/full").then(function (rr) { if (rr.status === 200) { ta.value = JSON.stringify(rr.data, null, 2); msg.style.display = "none"; msg.textContent = ""; } else { msg.textContent = SB.jerr(rr); msg.style.display = "block"; } });
        } }),
        el("button", { class: "btn", text: t("refresh"), onclick: function () { renderConfig(root, "raw"); } })
      ]));
    }
    inits.overview = function () { loadOverview(CONFIG_TABS[0]); };
    inits.ui = function () { loadUI(CONFIG_TABS[9]); };
    inits.raw = function () { loadRaw(CONFIG_TABS[10]); };
    inits.feedback = function () { loadFeedback(CONFIG_TABS[11]); };
    inits.update = function () { loadUpdate(CONFIG_TABS[12]); };
    inits._schemaPending = true;

    // ---------- Schema 字段面板 ----------
    function makeFieldControl(f, actualPath, cur) {
      var typ = String(f.type || "str").toLowerCase();
      var dv = cur !== undefined ? cur : f.default;
      var sensitive = !!f.sensitive;
      var ctx = { kind: "str", inp: null, orig: cur, sensitive: sensitive, def: dv, complex: false };
      var control = null;
      if (f._readonly) {
        ctx.kind = "ro"; control = el("div", { class: "code-preview", text: String(dv != null ? dv : "—") });
      } else if (typ === "bool" || typ === "boolean") {
        ctx.kind = "bool"; var cb = SB.checkbox(!!dv, ""); ctx.inp = cb.querySelector("input"); control = cb;
      } else if (Array.isArray(f.enum) && f.enum.length) {
        ctx.kind = "enum";
        control = SB.select(dv != null ? String(dv) : (f.enum[0] != null ? String(f.enum[0]) : ""), f.enum.map(function (v) { return { value: String(v), label: schemaEnumLabel(f, actualPath, String(v)) }; }));
        ctx.inp = control;
      } else if (isBaudPath(actualPath)) {
        ctx.kind = "num"; control = SB.baudSelect(dv != null ? dv : 115200); ctx.inp = control;
      } else if (isDatabitsPath(actualPath)) {
        ctx.kind = "num"; control = SB.intSelect(dv != null ? dv : 8, 5, 8, function (n) { return t("bits_n", { n: n }); }); ctx.inp = control;
      } else if (isRelayChannelsPath(actualPath)) {
        ctx.kind = "num"; control = SB.intSelect(dv != null ? dv : 1, 1, 16); ctx.inp = control;
      } else if (isSerialPortPath(actualPath) && (typ === "str" || typ === "string")) {
        ctx.kind = "str";
        control = SB.serialPortSelect(dv != null ? String(dv) : "", { optional: /^relays\./.test(actualPath), blankLabel: /(^|\.)(linux_port|windows_port)$/.test(actualPath) ? t("port_fallback") : t("port_optional") });
        ctx.inp = control;
      } else if (typ === "int" || typ === "integer" || typ === "number" || typ === "float" || typ === "double") {
        ctx.kind = "num"; control = SB.input(dv != null ? dv : "", { type: "number", step: (typ === "float" || typ === "double") ? "any" : "1" }); ctx.inp = control;
      } else if (typ === "str" || typ === "string" || typ === "path" || typ === "secret" || typ === "password") {
        ctx.kind = "str"; ctx.inp = SB.input(dv != null ? String(dv) : "", { type: sensitive ? "password" : "text" });
        if (sensitive) {
          var inner = ctx.inp;
          var eye = el("button", { class: "btn small", type: "button", text: t("show"), onclick: function () { var show = inner.type === "password"; inner.type = show ? "text" : "password"; eye.textContent = show ? t("hide") : t("show"); } });
          control = el("div", { class: "inline-control" }, [inner, eye]);
        } else control = ctx.inp;
      } else {
        // 复杂类型（数组/对象/任意 JSON）：直接在本页 JSON 文本框中完整编辑，不要求去原始 JSON 页
        ctx.kind = "json"; ctx.complex = true;
        var txt = (dv === undefined || dv === null) ? "" : JSON.stringify(dv, null, 2);
        ctx.inp = SB.textarea(txt, { rows: txt.length > 120 ? 4 : 2, class: "mono json-field" });
        control = ctx.inp;
      }
      return { control: control, ctx: ctx };
    }
    function drawGroupFields(grid, g, paneCtx, inst) {
      (g.fields || []).forEach(function (f) {
        var rawPath = f.path || f.name || "";
        if (!rawPath) return;
        var suffix = inst ? wildcardSuffix(rawPath, g.group) : null;
        var actualPath;
        if (inst) {
          if (suffix === null) return;
          actualPath = g.group + "." + inst + "." + suffix;
        } else {
          actualPath = rawPath;
          if (getVal(baseSnap, actualPath) === undefined && g.group && getVal(baseSnap, g.group + "." + rawPath) !== undefined) actualPath = g.group + "." + rawPath;
        }
        var ff = f;
        if (inst && suffix === "name") ff = Object.assign({}, f, { _readonly: true });
        var cur = getVal(baseSnap, actualPath);
        if (inst && suffix === "name") cur = inst;
        var made = makeFieldControl(ff, actualPath, cur);
        var fieldLabel = (inst ? schemaFieldLabel(f, actualPath) : schemaFieldLabel(f, actualPath)) + (ff.unit ? " (" + ff.unit + ")" : "");
        var fieldHelp = schemaHelpText(ff) + (made.ctx.complex ? " · JSON" : "");
        // 默认串口参数组里重复的“旧平铺串口参数”前缀去掉，只保留真正有信息量的说明，保证一屏放下。
        fieldHelp = fieldHelp.replace(/^旧平铺串口参数[，,·]?\s*/, "");
        if (fieldHelp === " · JSON") fieldHelp = "JSON";
        var fEl = SB.field(fieldLabel, made.control, { name: actualPath, help: fieldHelp });
        if (made.ctx.complex) fEl.classList.add("wide");
        fEl.dataset.search = ((actualPath || "") + " " + (ff.label || "") + " " + fieldLabel + " " + (ff.help || "") + " " + fieldHelp + " " + (g.group || "") + " " + (g.label || "")).toLowerCase();
        grid.appendChild(fEl);
        if (made.ctx.kind !== "ro") paneCtx.inputs.push(Object.assign({ path: actualPath, fieldEl: fEl }, made.ctx));
      });
    }
    function buildSchemaPane(tab) {
      var groups = (tab.groups || []).map(function (id) { return schemaGroupOfData(schema, id); });
      var body = tab._body;
      var paneCtx = { inputs: [] };
      function renderBody(inst) {
        SB.clear(body); paneCtx.inputs = [];
        groups.forEach(function (g) {
          var gLabel = schemaGroupLabel(g);
          if (tab.groups.length > 1) body.appendChild(el("div", { class: "config-subhead" }, [el("span", { text: gLabel })]));
          if (tab.inst) {
            if (!inst) return;
          }
          var grid = el("div", { class: "form-grid config-grid" });
          drawGroupFields(grid, g, paneCtx, tab.inst ? inst : null);
          if (!grid.children.length) grid.appendChild(el("div", { class: "muted pad", text: t("none") }));
          body.appendChild(grid);
        });
        var msg = SB.formMsg();
        body.appendChild(msg);
        body.appendChild(el("div", { class: "row config-actions" }, [
          el("button", { class: "btn primary", text: t("save_schema"), onclick: function () {
            return SB.exclusive(this, function () {
              SB.clearFormErrors(body);
              msg.style.display = "none";
              var out = clone(baseSnap), changed = 0;
              for (var i = 0; i < paneCtx.inputs.length; i++) {
                var it = paneCtx.inputs[i], val, fail = null;
                if (it.kind === "bool") val = it.inp.checked;
                else if (it.kind === "num") {
                  var rawNum = SB.controlValue(it.inp);
                  if (rawNum === "") continue;
                  val = Number(rawNum);
                  if (isNaN(val)) fail = t("invalid_number") || "invalid number";
                } else if (it.kind === "json") {
                  var rawJson = SB.controlValue(it.inp).trim();
                  if (rawJson === "") val = it.def !== undefined ? it.def : null;
                  else { try { val = JSON.parse(rawJson); } catch (e) { fail = t("json_syntax_error", { err: e.message }); } }
                } else val = SB.controlValue(it.inp);
                if (fail) {
                  it.fieldEl.classList.add("has-error");
                  var inpEl = (it.inp && it.inp.querySelector) ? (it.inp.querySelector("input,textarea,select") || it.inp) : it.inp;
                  try { inpEl.focus(); } catch (e) {}
                  msg.textContent = fail; msg.style.display = "block"; return;
                }
                if (it.sensitive && it.orig !== undefined && val === String(it.orig)) continue;
                var origCmp = it.orig === undefined ? it.def : it.orig;
                if (JSON.stringify(val) !== JSON.stringify(origCmp)) { SB.setPath(out, it.path, val); changed++; }
              }
              if (!changed) { SB.toast(t("no_changes")); return; }
              return SB.api("/config/full", { method: "POST", body: out }).then(function (rr) {
                if (rr.status === 200) {
                  var hint = rr.data && rr.data.reload_hint ? " · " + rr.data.reload_hint : "";
                  SB.toast(t("config_saved") + hint);
                  renderConfig(root, tab.id);
                } else SB.setFormError(body, rr);
              });
            });
          } }),
          el("button", { class: "btn", text: t("refresh"), onclick: function () { renderConfig(root, tab.id); } })
        ]));
      }
      if (tab.inst) {
        var coll = (baseSnap && baseSnap[tab.inst] && typeof baseSnap[tab.inst] === "object" && !Array.isArray(baseSnap[tab.inst])) ? baseSnap[tab.inst] : {};
        var names = Object.keys(coll).sort();
        var sel = SB.select(names.length ? names[0] : "", names.map(function (n) { return { value: n, label: n }; }));
        sel.setAttribute("aria-label", t("instance") || "实例");
        if (!names.length) {
          TH(tab, []);
          SB.clear(body);
          body.appendChild(el("div", { class: "muted pad", text: t("no_instances") || "暂无实例" }));
          body.appendChild(el("div", { class: "row" }, [el("a", { class: "btn small", href: "/", text: t("nav_dashboard") })]));
          return;
        }
        TH(tab, [el("span", { class: "tool-label", text: t("instance") || "实例" }), sel]);
        sel.addEventListener("change", function () { renderBody(sel.value); });
        renderBody(sel.value);
      } else {
        TH(tab, []);
        renderBody(null);
      }
    }

    // 先加载 schema + full，填满所有 schema 选项卡
    Promise.all([SB.api("/config/schema"), SB.api("/config/full")]).then(function (ars) {
      var rs = ars[0], rf = ars[1];
      if (rs.status !== 200 || !rs.data || !rs.data.groups) { schemaErr = t("request_failed") + ": " + SB.jerr(rs); }
      else if (rf.status !== 200 || !rf.data) { schemaErr = t("request_failed") + ": " + SB.jerr(rf); }
      if (!schemaErr) { schema = rs.data; baseSnap = clone(rf.data); S.schema = schema; }
      CONFIG_TABS.forEach(function (tab) {
        if (tab.type) return;
        if (schemaErr) {
          SB.clear(tab._body);
          tab._body.appendChild(notice(schemaErr, "error"));
          tab._body.appendChild(el("div", { class: "row" }, [el("button", { class: "btn small", text: t("retry"), onclick: function () { renderConfig(root, tab.id); } })]));
          return;
        }
        buildSchemaPane(tab);
      });
      delete inits._schemaPending;
    });

    showTab(activeTab);
  }
  function serviceSetEnable(key, enable) {
    var map = { tftp: "/tftp/config", nfs: "/nfs/config", tcp: "/tcp_forward/config", tunnel: "/tunnel/config" };
    return SB.api(map[key], { method: "POST", body: { enable: !!enable } });
  }
  function renderServiceOverview(card, root) {
    var box = el("div", {}, [el("div", { class: "muted", text: t("loading") })]);
    card.appendChild(box);
    var busyBatch = false;
    function load() {
      Promise.all([
        SB.api("/health"), SB.api("/tftp/status"), SB.api("/nfs/status"), SB.api("/tcp_forward/status"), SB.api("/tunnel/status"), SB.api("/tunnel/config")
      ]).then(function (ars) {
        SB.clear(box);
        if (ars[0].status === 200 && ars[0].data) {
          var h = ars[0].data;
          box.appendChild(el("div", { class: "muted", style: "margin-bottom:6px", text: t("product") + ": " + (h.product || "ssh-bridge") + " · " + t("version") + ": " + (h.version || "-") + " · " + t("expired") + ": " + (h.expired ? t("yes") : t("no")) }));
        }
        var defs = [
          { key: "tftp", name: "TFTP", path: "/tftp", r: ars[1], detail: function (d) { return (d.running ? t("tftp_running") : t("tftp_stopped")) + " · " + t("port") + " " + (d.port || 69) + " · " + t("root") + " " + (d.root || "-"); } },
          { key: "nfs", name: "NFS", path: "/nfs", r: ars[2], detail: function (d) { return (d.running ? t("enabled") : t("disabled")) + " · " + (d.export || "-"); } },
          { key: "tcp", name: "TCP", path: "/tcp-forward", r: ars[3], detail: function (d) { return (d.running ? t("enabled") : t("disabled")) + " · " + (d.enabled_rule_count || 0) + "/" + (d.rule_count || 0) + " " + t("rules") + " · " + (d.listen_count || 0) + " " + t("listen_count"); } },
          { key: "tunnel", name: "Tunnel", path: "/tunnel", r: ars[4], detail: function (d) { return (d.running ? t("running") : t("disabled")) + " · frp " + (d.frp_ok ? "OK" : "-") + " · " + (d.url || "-"); } }
        ];
        var tb = el("tbody");
        defs.forEach(function (df) {
          var d = df.r.status === 200 && df.r.data ? df.r.data : {};
          var statusBadge = SB.badge(d.running ? t("running") : t("stopped"), d.running ? "ok" : "");
          var enableVal = d.enable !== undefined ? !!d.enable : !!d.running;
          if (df.key === "tunnel" && ars[5] && ars[5].status === 200 && ars[5].data) enableVal = !!ars[5].data.enable;
          var toggle = el("button", { class: "btn small", text: t("toggle_enable"), onclick: function () {
            var want = !enableVal;
            var go = function () {
              serviceSetEnable(df.key, want).then(function (rr) {
                if (rr.status === 200) { SB.toast(t("saved")); load(); } else SB.toast(SB.jerr(rr));
              });
            };
            if (!want && (d.running || enableVal)) SB.modalConfirm(t("confirm_title"), t("confirm_stop_service", { name: df.name }), go, { danger: true }); else go();
          } });
          tb.appendChild(el("tr", {}, [
            el("td", {}, [el("a", { href: df.path, text: df.name })]),
            el("td", {}, [statusBadge]),
            el("td", { class: "muted", text: df.detail(d) }),
            el("td", {}, [d.error ? el("span", { class: "err-text", text: d.error }) : ""]),
            el("td", {}, [toggle])
          ]));
        });
        box.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("service") }), el("th", { text: t("status") }), el("th", { text: t("details") }), el("th", { text: t("error") }), el("th", { text: t("actions") })])]), tb
        ])]));
        box.appendChild(el("div", { class: "row", style: "margin-top:8px" }, [
          el("button", { class: "btn small primary", text: t("batch_enable"), disabled: busyBatch, onclick: function () { batch(true); } }),
          el("button", { class: "btn small danger", text: t("batch_disable"), disabled: busyBatch, onclick: function () { batch(false); } }),
          el("button", { class: "btn small", text: t("refresh"), onclick: load })
        ]));
        box.appendChild(el("div", { class: "muted", style: "margin-top:4px;font-size:11px", text: t("batch_note") }));
      });
    }
    function batch(enable) {
      if (busyBatch) return;
      var go = function () {
        busyBatch = true;
        var keys = ["tftp", "nfs", "tcp", "tunnel"], failed = [];
        var chain = Promise.resolve();
        keys.forEach(function (k) {
          chain = chain.then(function () {
            return serviceSetEnable(k, enable).then(function (rr) { if (rr.status !== 200) failed.push(k + ": " + SB.jerr(rr)); });
          });
        });
        chain.then(function () {
          busyBatch = false;
          if (failed.length) SB.toast(t("batch_partial") + " " + failed.join("; "), 5000); else SB.toast(t("saved"));
          load();
        });
      };
      if (!enable) SB.modalConfirm(t("confirm_title"), t("confirm_batch_disable"), go, { danger: true }); else go();
    }
    load();
  }
  function getVal(obj, path) { return SB.getPath(obj, path); }

  function renderUICard(card) {
    var themeSel = SB.select(S.ui.theme, S.themes.map(function (x) { return { value: x, label: (S.themeNames && S.themeNames[x]) || x }; }));
    var langSel = SB.select(S.ui.lang === "en" ? "en" : "zh-CN", [{ value: "zh-CN", label: "中文" }, { value: "en", label: "English" }]);
    var navSel = SB.select(S.ui.nav_open || "same", navOptions());
    var denSel = SB.select(S.ui.density || "comfortable", [{ value: "comfortable", label: t("comfortable") }, { value: "compact", label: t("compact") }]);
    var macroTa = SB.textarea(JSON.stringify(S.ui.macros || [], null, 2), { rows: 4, class: "mono" });
    var form = el("div", { class: "form-grid" }, [
      SB.field(t("theme"), themeSel, { name: "theme" }), SB.field(t("language"), langSel, { name: "lang" }),
      SB.field(t("nav_open"), navSel, { name: "nav_open" }), SB.field(t("density"), denSel, { name: "density" }),
      SB.field(t("macros"), macroTa, { name: "macros", help: t("macros_help") }), SB.formMsg()
    ]);
    card.appendChild(form);
    card.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("save_ui"), onclick: function () {
      return SB.exclusive(this, function () {
        SB.clearFormErrors(card);
        var macros; try { macros = JSON.parse(macroTa.value || "[]"); } catch (e) { SB.toast(t("macros_invalid_json")); return; }
        var origTheme = S.ui.theme || "aurora";
        var origLang = S.ui.lang === "en" ? "en" : "zh-CN";
        var origNav = S.ui.nav_open || "same";
        var origDensity = S.ui.density || "comfortable";
        var origMacros = JSON.stringify(S.ui.macros || []);
        if (themeSel.value === origTheme && langSel.value === origLang && navSel.value === origNav && denSel.value === origDensity && JSON.stringify(macros) === origMacros) {
          SB.toast(t("no_changes"));
          return;
        }
        return SB.api("/ui_settings", { method: "POST", body: { theme: themeSel.value, lang: langSel.value, nav_open: navSel.value, density: denSel.value, macros: macros } }).then(function (r) {
          if (r.status !== 200) { SB.setFormError(card, r); return; }
          S.ui = Object.assign(S.ui, r.data || {});
          SB.applyUI();
          SB.toast(t("saved"));
          if (document.body.dataset.page === "config") SB.App.renderPage();
        });
      });
    } })]));
  }
  function renderFeedbackCard(card) {
    var kind = SB.select("消息", [
      { value: "消息", label: t("feedback_kind_msg") }, { value: "建议", label: t("feedback_kind_advice") },
      { value: "问题", label: t("feedback_kind_bug") }, { value: "功能", label: t("feedback_kind_feature") }
    ]);
    var contact = SB.input("", { placeholder: t("feedback_contact") });
    var ta = SB.textarea("", { rows: 4 });
    var msg = SB.formMsg();
    card.appendChild(el("div", { class: "form-grid" }, [SB.field(t("feedback_kind"), kind, { name: "kind" }), SB.field(t("feedback_contact"), contact, { name: "contact" })]));
    card.appendChild(SB.field(t("feedback_text"), ta, { name: "text" }));
    card.appendChild(msg);
    card.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("submit_feedback"), onclick: function () {
      return SB.exclusive(this, function () {
        SB.clearFormErrors(card);
        var text = ta.value.trim();
        var showErr = function (m) { msg.textContent = m; msg.style.display = "block"; try { ta.focus(); } catch (e) {} };
        if (!text) { showErr(t("feedback_required")); return Promise.resolve(); }
        if (new TextEncoder().encode(text).length > 1800) { showErr(t("feedback_too_long")); return Promise.resolve(); }
        return SB.api("/feedback", { method: "POST", body: { text: text, kind: kind.value, contact: contact.value } }).then(function (r) {
          if (r.status === 200) { SB.toast(t("success")); ta.value = ""; } else SB.setFormError(card, r);
        });
      });
    } })]));
  }
  function renderUpdateCard(card) {
    var chInp = SB.input("", { placeholder: t("update_channel"), attrs: { "aria-label": t("update_channel") } }), forceBox = SB.checkbox(false, t("update_force"));
    var msg = el("div", { class: "muted pre-wrap", style: "margin:8px 0;white-space:pre-wrap" });
    var logPre = el("pre", { class: "raw", style: "max-height:180px;overflow:auto;display:none" });
    var timer = null, busy = false;
    var render = function (d) {
      if (!d) return;
      var lines = [
        t("update_phase") + ": " + d.phase + " · " + (d.percent || 0) + "%",
        t("update_current_version") + ": " + (d.version || "") + " · " + t("update_latest_version") + ": " + (d.latest || "")
      ];
      if (d.notes) lines.push(t("update_notes") + ": " + d.notes);
      if (d.message) lines.push(d.message);
      if (d.error) lines.push(t("error") + ": " + d.error);
      msg.textContent = lines.join("\n");
      if (d.log) { logPre.style.display = "block"; logPre.textContent = d.log; } else logPre.style.display = "none";
      if (["done", "error", "latest", "idle"].indexOf(d.phase) >= 0) { if (timer) { clearInterval(timer); timer = null; } busy = false; }
    };
    var refresh = function () { return SB.api("/system/update/status").then(function (r) { if (r.status === 200) render(r.data); }); };
    var start = function (force) {
      if (busy) return;
      var go = function () {
        busy = true;
        SB.api("/system/update", { method: "POST", body: { force: force, channel: chInp.value.trim() } }).then(function (r) {
          if (r.status !== 200) { msg.textContent = SB.jerr(r); busy = false; return; }
          render(r.data);
          if (!timer) timer = addTimer(setInterval(function () { refresh(); }, 900));
        });
      };
      SB.modalConfirm(t("confirm_title"), force ? t("confirm_force_update") : t("confirm_start_update"), go, { danger: true, okText: force ? t("force_update") : t("check_update") });
    };
    card.appendChild(el("div", { class: "row" }, [chInp, forceBox, el("button", { class: "btn primary", text: t("check_update"), onclick: function () { start(false); } }),
      el("button", { class: "btn", text: t("force_update"), onclick: function () { start(true); } }), refreshBtn(refresh)]));
    card.appendChild(msg); card.appendChild(logPre);
    refresh();
  }

  // ---------- File browser (TFTP / Share) ----------
  function renderFileBrowser(container, opts) {
    opts = opts || {};
    var cur = opts.initialPath || "";
    var tableBox = el("div", {}, [el("div", { class: "muted", text: t("loading") })]);
    var pathLabel = el("div", { class: "path-bar" });
    var toolbar = el("div", { class: "row wrap" });
    var dropHint = opts.canUpload ? el("div", { class: "muted drop-hint", text: t("drop_hint") }) : null;
    container.appendChild(toolbar); container.appendChild(pathLabel);
    if (dropHint) container.appendChild(dropHint);
    container.appendChild(tableBox);
    if (opts.canUpload) {
      // 拖拽多文件直接上传到当前目录（与 V4 一致的人工操作入口）
      container.classList.add("file-dropzone");
      var dragDepth = 0;
      container.addEventListener("dragenter", function (ev) { ev.preventDefault(); dragDepth++; container.classList.add("drop-active"); });
      container.addEventListener("dragover", function (ev) { ev.preventDefault(); if (ev.dataTransfer) ev.dataTransfer.dropEffect = "copy"; });
      container.addEventListener("dragleave", function () { dragDepth = Math.max(0, dragDepth - 1); if (!dragDepth) container.classList.remove("drop-active"); });
      container.addEventListener("drop", function (ev) {
        ev.preventDefault(); dragDepth = 0; container.classList.remove("drop-active");
        var fs = ev.dataTransfer && ev.dataTransfer.files;
        if (!fs || !fs.length) return;
        if (fs.length === 1) uploadWithModal(fs[0], joinPath(fs[0].name), load);
        else uploadMultipartModal(fs, cur, load);
      });
    }

    function joinPath(name) { return cur ? cur.replace(/\/+$/, "") + "/" + name : name; }
    function parentPath(p) { var parts = p.split("/").filter(Boolean); parts.pop(); return parts.join("/"); }
    function doUploadChunked() {
      var inp = el("input", { type: "file", style: "display:none" }); document.body.appendChild(inp);
      inp.onchange = function () {
        var f = inp.files && inp.files[0]; if (inp.parentNode) inp.parentNode.removeChild(inp);
        if (!f) return;
        uploadWithModal(f, joinPath(f.name), load);
      };
      inp.click();
    }
    function doUploadMulti() {
      var inp = el("input", { type: "file", multiple: true, style: "display:none" }); document.body.appendChild(inp);
      inp.onchange = function () {
        var fs = inp.files; if (inp.parentNode) inp.parentNode.removeChild(inp);
        if (!fs || !fs.length) return;
        uploadMultipartModal(fs, cur, load);
      };
      inp.click();
    }
    function doMkdir() {
      var name = SB.input("", { placeholder: "folder" });
      var box = el("div", {}, [SB.field(t("mkdir"), name, { name: "path" }), SB.formMsg()]);
      SB.openModal({ title: t("mkdir"), body: box, okText: t("mkdir"), onOk: function () {
        return SB.api("/tftp/mkdir", { method: "POST", body: { path: joinPath(name.value.trim()) } }).then(function (r) {
          if (r.status === 200) { SB.toast(t("saved")); load(); } else { SB.setFormError(box, r); return true; }
        });
      } });
    }
    function doMd5(p, name) {
      SB.api("/tftp/md5?path=" + encodeURIComponent(p)).then(function (r) {
        if (r.status !== 200) { SB.toast(SB.jerr(r)); return; }
        SB.openModal({ title: "MD5 · " + name, body: el("div", { class: "mono", text: r.data.md5 + "\nsize: " + r.data.size }), hideOk: true, okText: t("close") });
      });
    }
    function doAbspath(p) {
      SB.api("/tftp/abspath?path=" + encodeURIComponent(p)).then(function (r) {
        if (r.status === 200) SB.copyText(r.data.abspath); else SB.toast(SB.jerr(r));
      });
    }
    function doRename(p, oldName) {
      var nm = SB.input(oldName);
      var box = el("div", {}, [SB.field(t("rename"), nm, { name: "to" }), SB.formMsg()]);
      SB.openModal({ title: t("rename"), body: box, okText: t("save"), onOk: function () {
        var to = parentPath(p) ? parentPath(p) + "/" + nm.value.trim() : nm.value.trim();
        return SB.api("/tftp/rename", { method: "POST", body: { from: p, to: to } }).then(function (r) {
          if (r.status === 200) { SB.toast(t("saved")); load(); } else { SB.setFormError(box, r); return true; }
        });
      } });
    }
    function doDelete(p, name) {
      SB.modalConfirm(t("confirm_title"), t("confirm_delete_item", { name: name }), function () {
        return SB.api("/tftp/delete", { method: "POST", body: { path: p } }).then(function (r) {
          if (r.status === 200) { SB.toast(t("saved")); load(); } else SB.toast(SB.jerr(r));
        });
      }, { danger: true, okText: t("delete") });
    }
    function load() {
      SB.api("/tftp/files?path=" + encodeURIComponent(cur)).then(function (r) {
        SB.clear(tableBox); SB.clear(pathLabel); SB.clear(toolbar);
        toolbar.appendChild(el("button", { class: "btn small", text: t("refresh"), onclick: load }));
        if (opts.canUpload) {
          toolbar.appendChild(el("button", { class: "btn small primary", text: t("upload_chunked"), onclick: doUploadChunked }));
          toolbar.appendChild(el("button", { class: "btn small", text: t("upload_multipart"), onclick: doUploadMulti }));
        }
        if (opts.canManage) {
          toolbar.appendChild(el("button", { class: "btn small", text: t("mkdir"), onclick: doMkdir }));
        }
        if (r.status !== 200 || !r.data) { tableBox.appendChild(notice(t("request_failed") + ": " + SB.jerr(r), "error")); return; }
        pathLabel.appendChild(el("span", { class: "muted", text: t("path") + ": " }));
        pathLabel.appendChild(el("button", { class: "btn small", text: "/", onclick: function () { cur = ""; load(); } }));
        var segs = cur.split("/").filter(Boolean), acc = "";
        segs.forEach(function (sg, i) {
          acc = acc ? acc + "/" + sg : sg;
          var target = acc;
          pathLabel.appendChild(el("span", { class: "muted", text: " / " }));
          pathLabel.appendChild(el("button", { class: "btn small", text: sg, onclick: function () { cur = target; load(); } }));
        });
        pathLabel.appendChild(el("span", { class: "muted", text: " · root " + (r.data.root || "") + " · " + t("items_count", { n: (r.data.entries || []).length }) }));
        var entries = r.data.entries || [];
        if (cur) entries = [{ name: "..", path: parentPath(cur), is_dir: true, _parent: true }].concat(entries);
        if (!entries.length) { tableBox.appendChild(el("div", { class: "muted pad", text: t("no_files") })); return; }
        var tbody = el("tbody");
        entries.forEach(function (e) {
          var p = e._parent ? parentPath(cur) : joinPath(e.name);
          var openEntry = function () { if (e.is_dir) { cur = p; load(); } else downloadEntry(e); };
          var nameBtn = el("button", { class: "link-btn", text: e._parent ? ".. (" + t("parent_dir") + ")" : (e.is_dir ? "📁 " + e.name : "📄 " + e.name), onclick: openEntry });
          var ops = [];
          if (!e.is_dir && !e._parent) ops.push(el("button", { class: "btn small", text: t("download"), onclick: function () { downloadEntry(e); } }));
          if (!e._parent && !e.is_dir) {
            ops.push(el("button", { class: "btn small", text: t("md5"), onclick: function () { doMd5(p, e.name); } }));
            ops.push(el("button", { class: "btn small", text: t("abspath"), onclick: function () { doAbspath(p); } }));
          }
          if (opts.canManage && !e._parent) {
            ops.push(el("button", { class: "btn small", text: t("rename"), onclick: function () { doRename(p, e.name); } }));
            ops.push(el("button", { class: "btn small danger", text: t("delete"), onclick: function () { doDelete(p, e.name); } }));
          }
          var row = el("tr", {
            oncontextmenu: function (ev) {
              ev.preventDefault(); ev.stopPropagation();
              var cm = document.getElementById("ctx-menu"); if (!cm || !SB.ctxMenu) return;
              var M = SB.ctxMenu;
              M.open(cm, function (m) {
                M.hint(m, e.name);
                M.add(m, t("ctx_file_open"), openEntry);
                if (!e.is_dir && !e._parent) {
                  M.add(m, t("download"), function () { downloadEntry(e); });
                  M.add(m, t("md5"), function () { doMd5(p, e.name); });
                  M.add(m, t("abspath"), function () { doAbspath(p); });
                }
                if (opts.canManage && !e._parent) {
                  M.sep(m);
                  M.add(m, t("rename") + "…", function () { doRename(p, e.name); });
                  M.add(m, t("delete") + "…", function () { doDelete(p, e.name); }, { danger: true });
                }
                M.sep(m);
                if (cur) M.add(m, t("ctx_file_parent"), function () { cur = parentPath(cur); load(); });
                M.add(m, t("ctx_file_refresh"), load);
              }, ev.clientX, ev.clientY);
            }
          }, [
            el("td", { class: "file-name-cell" }, [el("span", { class: "badge " + (e.is_dir ? "warn" : "info"), text: e.is_dir ? t("directory") : t("file") }), " ", nameBtn]),
            el("td", { text: e.is_dir ? "-" : SB.fmtBytes(e.size || 0) }),
            el("td", { class: "muted", text: e.mtime || "" }),
            el("td", {}, [el("div", { class: "row-actions" }, ops)])
          ]);
          tbody.appendChild(row);
        });
        tableBox.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("file_name") }), el("th", { text: t("size") }), el("th", { text: t("mtime") }), el("th", { text: t("actions") })])]),
          tbody
        ])]));
      });
    }
    container.addEventListener("contextmenu", function (ev) {
      if (ev.defaultPrevented) return;
      if (ev.target && ev.target.closest && ev.target.closest("tr, .card-head, button, a, input, textarea, select")) return;
      var cm = document.getElementById("ctx-menu"); if (!cm || !SB.ctxMenu) return;
      ev.preventDefault();
      var M = SB.ctxMenu;
      M.open(cm, function (m) {
        M.hint(m, "/" + (cur || ""));
        M.add(m, t("ctx_file_refresh"), load);
        if (cur) M.add(m, t("ctx_file_parent"), function () { cur = parentPath(cur); load(); });
        M.sep(m);
        if (opts.canUpload) {
          M.add(m, t("upload_chunked") + "…", doUploadChunked);
          M.add(m, t("upload_multipart") + "…", doUploadMulti);
        }
        if (opts.canManage) M.add(m, t("mkdir") + "…", doMkdir);
      }, ev.clientX, ev.clientY);
    });
    function downloadEntry(e) {
      var p = e._parent ? parentPath(cur) : joinPath(e.name);
      var url;
      if (opts.mode === "share") {
        url = "/share/" + p.split("/").map(encodeURIComponent).join("/");
      } else url = "/tftp/download?path=" + encodeURIComponent(p);
      SB.downloadAuth(url, e.name);
    }
    load();
    return { reload: load, getPath: function () { return cur; } };
  }

  function renderTFTP(root) {
    SB.clear(root);
    root.appendChild(pageHead(t("tftp_title"), [refreshBtn(function () { renderTFTP(root); })]));
    var statusCard = SB.card(t("tftp_status"), [el("div", { class: "muted", text: t("loading") })]);
    var cfgCard = SB.card(t("tftp_config"), [el("div", { class: "muted", text: t("loading") })]);
    var filesCard = SB.card(t("tftp_files"), []);
    root.appendChild(statusCard); root.appendChild(cfgCard); root.appendChild(filesCard);
    var browser = renderFileBrowser(filesCard, { mode: "tftp", canUpload: true, canManage: true });
    var reload = function () { renderTFTP(root); };

    SB.api("/tftp/status").then(function (r) {
      SB.clear(statusCard); statusCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("tftp_status") })]));
      if (r.status !== 200 || !r.data) { statusCard.appendChild(notice(SB.jerr(r), "error")); return; }
      var d = r.data;
      statusCard.appendChild(el("div", { class: "kv-grid" }, [
        el("span", { class: "muted", text: t("status") }), SB.badge(d.running ? t("tftp_running") : t("tftp_stopped"), d.running ? "ok" : "err"),
        el("span", { class: "muted", text: t("port") }), el("code", { text: String(d.port || 69) }),
        el("span", { class: "muted", text: t("root") }), el("code", { text: d.root || "-" }),
        el("span", { class: "muted", text: t("bind_ip") }), el("code", { text: d.bind_ip || "0.0.0.0" }),
        el("span", { class: "muted", text: t("blksize") }), el("code", { text: (d.blksize_default || 512) + " / max " + (d.blksize_max || "") }),
        el("span", { class: "muted", text: t("last_xfer") }), el("code", { text: (d.last_xfer_at || "-") + " " + (d.last_xfer_op || "") + " " + (d.last_xfer_path || "") + " " + (d.last_xfer_ok ? "OK" : (d.last_xfer_error || "")) }),
        d.error ? el("span", { class: "muted", text: t("error") }) : null, d.error ? el("code", { class: "err-text", text: d.error }) : null
      ]));
    });
    SB.api("/tftp/ips").then(function (r) {
      if (r.status !== 200 || !r.data) return;
      var d = r.data;
      statusCard.appendChild(el("div", { class: "muted", style: "margin-top:8px", text: t("ips") + ": " + (d.ips || []).join(", ") + " · " + t("recommended_ip") + ": " + (d.recommended || "-") }));
    });
    SB.api("/tftp/config").then(function (r) {
      SB.clear(cfgCard); cfgCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("tftp_config") })]));
      if (r.status !== 200 || !r.data) { cfgCard.appendChild(notice(SB.jerr(r), "error")); return; }
      var c = r.data;
      var en = SB.checkbox(c.enable !== false, t("enable")), port = SB.input(c.port != null ? c.port : 69, { type: "number" });
      var rt = SB.input(c.root || "share"), bind = SB.input(c.bind_ip || ""), aw = SB.checkbox(!!c.allow_write, t("allow_write")), cbd = SB.checkbox(c.create_board_dirs !== false, t("create_board_dirs"));
      var form = el("div", {}, [
        el("div", { class: "form-grid" }, [
          SB.field(t("enable"), en, { name: "enable" }), SB.field(t("port"), port, { name: "port" }),
          SB.field(t("root"), rt, { name: "root" }), SB.field(t("bind_ip"), bind, { name: "bind_ip" }),
          SB.field(t("allow_write"), aw, { name: "allow_write" }), SB.field(t("create_board_dirs"), cbd, { name: "create_board_dirs" })
        ]), SB.formMsg()
      ]);
      cfgCard.appendChild(form);
      cfgCard.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("save"), onclick: function () {
        var btn = this;
        SB.clearFormErrors(form);
        var wantEnable = en.querySelector("input").checked;
        var doSave = function () {
          return SB.exclusive(btn, function () {
            return SB.api("/tftp/config", { method: "POST", body: {
              enable: wantEnable, port: parseInt(port.value, 10), root: rt.value.trim(), bind_ip: bind.value.trim(),
              allow_write: aw.querySelector("input").checked, create_board_dirs: cbd.querySelector("input").checked
            } }).then(function (rr) {
              if (rr.status === 200) { SB.toast(t("config_saved")); reload(); } else SB.setFormError(form, rr);
            });
          });
        };
        if (c.enable !== false && !wantEnable) return SB.modalConfirm(t("confirm_title"), t("confirm_stop_service", { name: "TFTP" }), doSave, { danger: true }); else return doSave();
      } })]));
    });
  }
  function renderShare(root) {
    SB.clear(root);
    root.appendChild(pageHead(t("share_title"), [refreshBtn(function () { renderShare(root); })]));
    root.appendChild(notice(t("download_dir_hint")));
    var toolsCard = SB.card(t("preset_tools"), []);
    var filesCard = SB.card(t("share_title"), []);
    root.appendChild(toolsCard); root.appendChild(filesCard);
    [
      ["eadk_board.py", "/share/tools/eadk_board.py"],
      ["eadk_board.md", "/share/tools/eadk_board.md"],
      ["button_script.md", "/docs/button_script.md"]
    ].forEach(function (x) {
      toolsCard.appendChild(el("button", { class: "btn small", style: "margin:2px 6px 2px 0", text: "⬇ " + x[0], onclick: function () { SB.downloadAuth(x[1], x[0]); } }));
    });
    renderFileBrowser(filesCard, { mode: "share", canUpload: true, canManage: true });
  }

  // ---------- NFS / TCP / Tunnel ----------
  function renderNFS(root) {
    SB.clear(root);
    root.appendChild(pageHead(t("nfs_title"), [refreshBtn(function () { renderNFS(root); })]));
    var stCard = SB.card(t("nfs_status"), [el("div", { class: "muted", text: t("loading") })]), cfgCard = SB.card(t("nfs_config"), [el("div", { class: "muted", text: t("loading") })]);
    root.appendChild(stCard); root.appendChild(cfgCard);
    SB.api("/nfs/status").then(function (r) {
      SB.clear(stCard); stCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("nfs_status") })]));
      if (r.status !== 200 || !r.data) { stCard.appendChild(notice(SB.jerr(r), "error")); return; }
      var d = r.data;
      var kv = el("div", { class: "kv-grid" }, [
        el("span", { class: "muted", text: t("status") }), SB.badge(d.running ? t("enabled") : t("disabled"), d.running ? "ok" : "err"),
        el("span", { class: "muted", text: t("exports") }), el("code", { text: d.export || "-" }),
        el("span", { class: "muted", text: t("root") }), el("code", { text: d.root || "-" }),
        el("span", { class: "muted", text: t("clients") }), el("code", { text: Array.isArray(d.clients) ? d.clients.join(", ") : String(d.clients || "-") }),
        el("span", { class: "muted", text: "UID / GID" }), el("code", { text: (d.uid != null ? d.uid : 0) + " / " + (d.gid != null ? d.gid : 0) }),
        el("span", { class: "muted", text: t("restart_count") }), el("code", { text: String(d.restarts != null ? d.restarts : 0) }),
        d.error ? el("span", { class: "muted", text: t("error") }) : null, d.error ? el("code", { class: "err-text", text: d.error }) : null
      ]);
      stCard.appendChild(kv);
      if (d.note) stCard.appendChild(el("div", { class: "muted", style: "margin-top:6px", text: d.note }));
      if (d.export) {
        var mount = "mount -t nfs -o vers=3,nolock,udp " + d.export + " /mnt/board";
        stCard.appendChild(el("div", { class: "card-sub", text: t("mount_hint") }));
        stCard.appendChild(el("div", { class: "row" }, [el("code", { class: "copy-code", text: mount }), el("button", { class: "btn small", text: t("copy"), onclick: function () { SB.copyText(mount); } })]));
      }
    });
    SB.api("/nfs/config").then(function (r) {
      SB.clear(cfgCard); cfgCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("nfs_config") })]));
      if (r.status !== 200 || !r.data) { cfgCard.appendChild(notice(SB.jerr(r), "error")); return; }
      var c = r.data;
      var en = SB.checkbox(!!c.enable, t("enable")), rt = SB.input(c.root || "share"), alias = SB.input(c.export_alias || "/share"), uid = SB.input(c.uid != null ? c.uid : 0, { type: "number" }), gid = SB.input(c.gid != null ? c.gid : 0, { type: "number" });
      var form = el("div", {}, [el("div", { class: "form-grid" }, [
        SB.field(t("enable"), en, { name: "enable" }), SB.field(t("root"), rt, { name: "root" }), SB.field(t("export_alias"), alias, { name: "export_alias" }),
        SB.field(t("uid"), uid, { name: "uid" }), SB.field(t("gid"), gid, { name: "gid" })
      ]), SB.formMsg()]);
      cfgCard.appendChild(form);
      cfgCard.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("save"), onclick: function () {
        var btn = this;
        SB.clearFormErrors(form);
        var willEnable = en.querySelector("input").checked;
        var doSave = function () {
          return SB.exclusive(btn, function () {
            return SB.api("/nfs/config", { method: "POST", body: { enable: willEnable, root: rt.value.trim(), export_alias: alias.value.trim(), uid: parseInt(uid.value, 10) || 0, gid: parseInt(gid.value, 10) || 0 } }).then(function (rr) {
              if (rr.status === 200) { SB.toast(t("config_saved")); renderNFS(root); } else SB.setFormError(form, rr);
            });
          });
        };
        if (!!c.enable && !willEnable) return SB.modalConfirm(t("confirm_title"), t("confirm_stop"), doSave, { danger: true }); else return doSave();
      } })]));
    });
  }

  function renderTCP(root) {
    SB.clear(root);
    root.appendChild(pageHead(t("tcp_title"), [refreshBtn(function () { renderTCP(root); })]));
    var stCard = SB.card(t("tcp_status"), [el("div", { class: "muted", text: t("loading") })]);
    var mapCard = SB.card(t("map_lookup"), []);
    var cfgCard = SB.card(t("tcp_config"), [el("div", { class: "muted", text: t("loading") })]);
    root.appendChild(stCard); root.appendChild(mapCard); root.appendChild(cfgCard);

    var mapIp = SB.input("", { placeholder: "192.168.1.10", attrs: { "aria-label": t("map_ip") } }), mapOut = el("div", { class: "muted" });
    mapCard.appendChild(el("div", { class: "row" }, [mapIp, el("button", { class: "btn", text: t("lookup"), onclick: function () {
      SB.api("/tcp_forward/map?ip=" + encodeURIComponent(mapIp.value.trim())).then(function (r) {
        if (r.status !== 200 || !r.data) { mapOut.textContent = SB.jerr(r); mapOut.className = "err-text"; return; }
        mapOut.className = "muted"; mapOut.textContent = mapIp.value.trim() + " → " + r.data.listen_port + " → " + r.data.target;
      });
    } })])); mapCard.appendChild(mapOut);

    SB.api("/tcp_forward/status").then(function (r) {
      SB.clear(stCard); stCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("tcp_status") })]));
      if (r.status !== 200 || !r.data) { stCard.appendChild(notice(SB.jerr(r), "error")); return; }
      var d = r.data;
      stCard.appendChild(el("div", { class: "kv-grid" }, [
        el("span", { class: "muted", text: t("status") }), SB.badge(d.running ? t("enabled") : t("disabled"), d.running ? "ok" : "err"),
        el("span", { class: "muted", text: t("listen_count") }), el("code", { text: String(d.listen_count || 0) }),
        el("span", { class: "muted", text: t("active_conns") }), el("code", { text: String(d.active_conns || 0) }),
        el("span", { class: "muted", text: t("rule_count") }), el("code", { text: (d.enabled_rule_count || 0) + " / " + (d.rule_count || 0) }),
        el("span", { class: "muted", text: t("board_net") + " · " + t("host_ip") }), el("code", { text: d.board_host_ip || "-" }),
        el("span", { class: "muted", text: t("listen_ip") }), el("code", { text: d.listen_ip || "-" }),
        d.error ? el("span", { class: "muted", text: t("error") }) : null, d.error ? el("code", { class: "err-text", text: d.error }) : null
      ]));
      var rs = d.rules || [];
      if (rs.length) {
        var tb = el("tbody");
        rs.forEach(function (rr) {
          tb.appendChild(el("tr", {}, [
            el("td", { text: rr.cidr || "" }), el("td", { text: String(rr.port_base || "") + "–" + String(rr.port_end || "") }),
            el("td", { text: String(rr.target_port || "") }), el("td", { text: rr.listen_ip || "" }),
            el("td", {}, [SB.badge(rr.enable ? (rr.listening ? t("listening") : t("enabled")) : t("disabled"), rr.enable ? (rr.listening ? "ok" : "warn") : "")]),
            el("td", { text: (rr.listen_count || 0) + " " + t("ports") })
          ]));
        });
        stCard.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("rule_cidr") }), el("th", { text: t("ports") }), el("th", { text: t("target_port") }), el("th", { text: t("listen_ip") }), el("th", { text: t("enable") }), el("th", { text: t("listen_count") })])]), tb
        ])]));
      }
    });

    SB.api("/tcp_forward/config").then(function (r) {
      SB.clear(cfgCard); cfgCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("tcp_config") })]));
      if (r.status !== 200 || !r.data) { cfgCard.appendChild(notice(SB.jerr(r), "error")); return; }
      var d = r.data, tf = d.tcp_forward || {}, bn = d.board_net || {};
      var bnCidr = SB.input(bn.cidr || ""), bnHost = SB.input(bn.host_ip || "");
      var en = SB.checkbox(!!tf.enable, t("enable")), lip = SB.input(tf.listen_ip || "0.0.0.0"), pb = SB.input(tf.port_base != null ? tf.port_base : 22000, { type: "number" });
      var tp = SB.input(tf.target_port != null ? tf.target_port : 22, { type: "number" }), bc = SB.input(tf.board_cidr || "");
      var rules = clone(tf.rules || []);
      var rulesBox = el("div", { class: "rules-box" });
      function readRules() {
        var out = [];
        rulesBox.querySelectorAll(".rule-row").forEach(function (rw) { out.push(rw._get()); });
        return out;
      }
      function renderRules() {
        SB.clear(rulesBox);
        if (!rules.length) rulesBox.appendChild(el("div", { class: "muted", text: t("none") }));
        rules.forEach(function (rule, idx) {
          var rc = SB.input(rule.cidr || "", { placeholder: "192.168.1.0/24" });
          var rpb = SB.input(rule.port_base != null ? rule.port_base : (tf.port_base || 22000), { type: "number" });
          var rtp = SB.input(rule.target_port != null ? rule.target_port : (tf.target_port || 22), { type: "number" });
          var rip = SB.input(rule.listen_ip != null ? rule.listen_ip : (tf.listen_ip || "0.0.0.0"));
          var ren = SB.checkbox(rule.enable !== false, t("enable"));
          var row = el("div", { class: "rule-row" }, [
            SB.field(t("rule_cidr"), rc, { name: "cidr" }), SB.field(t("port_base"), rpb, { name: "port_base" }),
            SB.field(t("target_port"), rtp, { name: "target_port" }), SB.field(t("listen_ip"), rip, { name: "listen_ip" }),
            SB.field(t("enable"), ren, { name: "enable" }),
            el("button", { class: "btn small danger", text: t("delete"), onclick: function () {
              rules = readRules(); rules.splice(idx, 1); renderRules();
            } })
          ]);
          row._get = function () { return { cidr: rc.value.trim(), port_base: parseInt(rpb.value, 10), target_port: parseInt(rtp.value, 10), listen_ip: rip.value.trim(), enable: ren.querySelector("input").checked }; };
          rulesBox.appendChild(row);
        });
      }
      renderRules();
      var form = el("div", {}, [
        el("div", { class: "form-grid" }, [
          SB.field(t("board_net") + " · " + t("cidr"), bnCidr, { name: "board_net.cidr" }), SB.field(t("board_net") + " · " + t("host_ip"), bnHost, { name: "board_net.host_ip" }),
          SB.field(t("enable"), en, { name: "enable" }), SB.field(t("listen_ip"), lip, { name: "listen_ip" }),
          SB.field(t("port_base"), pb, { name: "port_base" }), SB.field(t("target_port"), tp, { name: "target_port" }), SB.field(t("board_cidr"), bc, { name: "board_cidr" })
        ]),
        el("div", { class: "row" }, [el("div", { class: "card-sub grow", text: t("rules") }), el("button", { class: "btn small", text: t("add_rule"), onclick: function () {
          rules = readRules();
          rules.push({ cidr: bc.value || bnCidr.value || "", port_base: parseInt(pb.value, 10) || 22000, target_port: parseInt(tp.value, 10) || 22, listen_ip: lip.value || "0.0.0.0", enable: true });
          renderRules();
        } })]),
        rulesBox, SB.formMsg()
      ]);
      cfgCard.appendChild(form);
      cfgCard.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("apply_rules"), onclick: function () {
        var btn = this;
        SB.clearFormErrors(form);
        var newRules = [];
        rulesBox.querySelectorAll(".rule-row").forEach(function (rw) { newRules.push(rw._get()); });
        var willEnable = en.querySelector("input").checked;
        var doSave = function () {
          return SB.exclusive(btn, function () {
            return SB.api("/tcp_forward/config", { method: "POST", body: {
              board_net: { cidr: bnCidr.value.trim(), host_ip: bnHost.value.trim() },
              tcp_forward: { enable: willEnable, listen_ip: lip.value.trim(), port_base: parseInt(pb.value, 10), target_port: parseInt(tp.value, 10), board_cidr: bc.value.trim(), rules: newRules }
            } }).then(function (rr) {
              if (rr.status === 200) { SB.toast(t("config_saved")); renderTCP(root); } else SB.setFormError(form, rr);
            });
          });
        };
        if (!!tf.enable && !willEnable) return SB.modalConfirm(t("confirm_title"), t("confirm_stop"), doSave, { danger: true }); else return doSave();
      } })]));
    });
  }

  function renderTunnel(root) {
    SB.clear(root);
    root.appendChild(pageHead(t("tunnel_title"), [refreshBtn(function () { renderTunnel(root); })]));
    root.appendChild(notice(t("tunnel_warning"), "warn"));
    root.appendChild(notice(t("tunnel_manual_note")));
    var stCard = SB.card(t("tunnel_status"), []), cfgCard = SB.card(t("tunnel_config"), [el("div", { class: "muted", text: t("loading") })]);
    root.appendChild(stCard); root.appendChild(cfgCard);
    var statusBox = el("div", {}, [el("div", { class: "muted", text: t("loading") })]);
    var running = false;
    var loadStatus = function () {
      return SB.api("/tunnel/status").then(function (r) {
        SB.clear(statusBox);
        if (r.status !== 200 || !r.data) { statusBox.appendChild(notice(SB.jerr(r), "error")); return; }
        var d = r.data; running = !!d.running;
        var kv = el("div", { class: "kv-grid" }, [
          el("span", { class: "muted", text: t("status") }), SB.badge(d.running ? t("running") : t("stopped"), d.running ? "ok" : ""),
          el("span", { class: "muted", text: t("tunnel_frp") }), SB.badge(d.frp_ok ? t("running") : t("stopped"), d.frp_ok ? "ok" : ""),
          el("span", { class: "muted", text: t("tunnel_url") }), el("code", { text: d.url || "-" }),
          el("span", { class: "muted", text: t("tunnel_inbound_url") }), el("code", { text: d.inbound_ssh_url || "-" }),
          el("span", { class: "muted", text: t("tunnel_remote_ports") }), el("code", { text: (d.remote_port || 0) + " / " + (d.inbound_ssh_remote_port || 0) })
        ]);
        statusBox.appendChild(kv);
        if (d.error) statusBox.appendChild(el("div", { class: "notice error", style: "margin-top:6px", text: d.error }));
        statusBox.appendChild(el("div", { class: "card-sub", text: t("tunnel_log") }));
        statusBox.appendChild(el("pre", { class: "raw", style: "max-height:180px;overflow:auto", text: d.log || "-" }));
      });
    };
    var btnStart = el("button", { class: "btn primary", text: t("start_tunnel"), onclick: function () {
      var btn = this;
      SB.modalConfirm(t("confirm_title"), t("confirm_start_tunnel"), function () {
        return SB.exclusive(btn, function () {
          return SB.api("/tunnel/start", { method: "POST", body: {} }).then(function (r) {
            if (r.status === 200) SB.toast(t("tunnel_started")); else SB.toast(SB.jerr(r));
            loadStatus();
          });
        });
      }, { danger: true });
    } });
    var btnStop = el("button", { class: "btn danger", text: t("stop_tunnel"), onclick: function () {
      var btn = this;
      SB.modalConfirm(t("confirm_title"), t("confirm_stop_tunnel"), function () {
        return SB.exclusive(btn, function () {
          return SB.api("/tunnel/stop", { method: "POST", body: {} }).then(function (r) {
            if (r.status === 200) SB.toast(t("tunnel_stopped")); else SB.toast(SB.jerr(r));
            loadStatus();
          });
        });
      }, { danger: true });
    } });
    stCard.appendChild(el("div", { class: "row" }, [btnStart, btnStop]));
    stCard.appendChild(statusBox);
    loadStatus();
    addTimer(setInterval(function () { if (!document.hidden) loadStatus(); }, 2000));

    SB.api("/tunnel/config").then(function (r) {
      SB.clear(cfgCard); cfgCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("tunnel_config") })]));
      if (r.status !== 200 || !r.data) { cfgCard.appendChild(notice(SB.jerr(r), "error")); return; }
      var c = r.data;
      var fields = [
        ["server_addr", t("server_addr"), "text"], ["server_port", t("server_port"), "number"], ["token", t("token"), "password"],
        ["dashboard_user", t("dashboard_user"), "text"], ["dashboard_password", t("dashboard_password"), "password"], ["dashboard_port", t("dashboard_port"), "number"],
        ["exe_path", t("exe_path"), "text"], ["local_host", t("local_host"), "text"], ["local_port", t("local_port"), "number"],
        ["http_port", t("http_local_port"), "number"], ["remote_port", t("remote_port"), "number"], ["proxy_name", t("proxy_name"), "text"],
        ["inbound_ssh_remote_port", t("inbound_ssh_port"), "number"]
      ];
      var inputs = {};
      var grid = el("div", { class: "form-grid" });
      fields.forEach(function (f) {
        var k = f[0], inp = SB.input(c[k] != null ? c[k] : "", { type: f[2] });
        if (f[2] === "password") {
          var eye = el("button", { class: "btn small", type: "button", text: t("show"), onclick: function () { var show = inp.type === "password"; inp.type = show ? "text" : "password"; eye.textContent = show ? t("hide") : t("show"); } });
          grid.appendChild(SB.field(f[1], el("div", { class: "inline-control" }, [inp, eye]), { name: k }));
        } else grid.appendChild(SB.field(f[1], inp, { name: k }));
        inputs[k] = inp;
      });
      var en = SB.checkbox(!!c.enable, t("enable")), mapHttp = SB.checkbox(c.map_http !== false, t("map_http")), mapSsh = SB.checkbox(!!c.map_inbound_ssh, t("map_inbound_ssh"));
      inputs.enable = en; inputs.map_http = mapHttp; inputs.map_inbound_ssh = mapSsh;
      grid.appendChild(SB.field(t("enable"), en, { name: "enable" }));
      grid.appendChild(SB.field(t("map_http"), mapHttp, { name: "map_http" }));
      grid.appendChild(SB.field(t("map_inbound_ssh"), mapSsh, { name: "map_inbound_ssh" }));
      var form = el("div", {}, [grid, SB.formMsg()]);
      cfgCard.appendChild(form);
      cfgCard.appendChild(el("div", { class: "row" }, [el("button", { class: "btn primary", text: t("save"), onclick: function () {
        return SB.exclusive(this, function () {
          SB.clearFormErrors(form);
          var body = {};
          fields.forEach(function (f) {
            var k = f[0], inp = inputs[k], v = inp.value;
            if (f[2] === "number") { if (v === "") return; v = parseInt(v, 10); }
            if (v !== "" || f[2] === "password") {
              if (String(c[k] != null ? c[k] : "") !== String(v)) body[k] = v;
            }
          });
          ["enable", "map_http", "map_inbound_ssh"].forEach(function (k) { if (inputs[k].querySelector("input").checked !== !!c[k]) body[k] = inputs[k].querySelector("input").checked; });
          return SB.api("/tunnel/config", { method: "POST", body: body }).then(function (rr) {
            if (rr.status === 200) { SB.toast(t("tunnel_config_saved")); renderTunnel(root); } else SB.setFormError(form, rr);
          });
        });
      } })]));
    });
  }

  SB.Pages = SB.Pages || {};
  Object.assign(SB.Pages, {
    renderConfig: renderConfig, renderTFTP: renderTFTP, renderShare: renderShare, renderNFS: renderNFS, renderTCP: renderTCP, renderTunnel: renderTunnel,
    uploadChunked: uploadChunked, uploadChunkedModal: uploadWithModal, uploadMultipart: uploadMultipart, uploadMultipartModal: uploadMultipartModal,
    channelSelect: channelSelect, channelOptions: channelOptions, pageHead: pageHead, refreshBtn: refreshBtn, notice: notice,
    clearPageTimers: clearTimers, addPageTimer: addTimer, clone: clone, makeProgress: makeProgress
  });
})();
