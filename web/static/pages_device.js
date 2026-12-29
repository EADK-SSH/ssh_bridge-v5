/* SSH Bridge v5 管理页面（二）：继电器、板卡按钮、按钮脚本、Agent 手册与路由。 */
(function () {
  "use strict";
  var SB = window.SB, S = SB.state, t = SB.t, el = SB.el, $ = SB.$;
  function P() { return SB.Pages; }
  function addrBodyFor(name, extra) {
    var ch = SB.App.channelOf(name);
    var b = {};
    if (ch && (ch.channel_type === "link" || ch.type === "ssh")) b.link = name; else b.board = name;
    if (extra) Object.keys(extra).forEach(function (k) { b[k] = extra[k]; });
    return b;
  }
  function addrQueryFor(name, extra) {
    var ch = SB.App.channelOf(name);
    var q = (ch && (ch.channel_type === "link" || ch.type === "ssh")) ? "link=" + encodeURIComponent(name) : "board=" + encodeURIComponent(name);
    if (extra) q += "&" + extra;
    return q;
  }
  function sidHeaders() { var h = {}; if (S.sid) h["X-Agent-Session"] = S.sid; return h; }

  function legacyButtons(data) {
    var out = [], seen = {};
    function add(list, forceRelay) {
      (list || []).forEach(function (m) {
        if (!m || typeof m !== "object") return;
        var id = m.id || m.name || "";
        if (!id || seen[id]) return;
        seen[id] = true;
        var b = { id: id, label: m.label || id, enable: m.enable !== false, _legacy: true };
        if (forceRelay || m.relay !== undefined) {
          b.backend = "relay"; b.relay = m.relay || ""; b.channel = m.channel != null ? m.channel : 1;
          b.mode = (m.mode === "on" || m.mode === "hold_on") ? "on" : (m.mode === "off" || m.mode === "hold_off") ? "off" : "pulse";
          b.hold_seconds = m.hold_seconds != null ? Number(m.hold_seconds) : 1.0;
          b.polarity_inverted = !!m.polarity_inverted;
        } else if ((m.backend || "").toLowerCase() === "script" || m.script !== undefined) {
          b.backend = "script"; b.script = m.script != null ? String(m.script) : "";
        } else {
          b.backend = "commands";
          if (Array.isArray(m.commands)) b.commands = m.commands.map(function (x) { return typeof x === "string" ? x : ""; });
          else if (Array.isArray(m.cmds)) b.commands = m.cmds.map(function (x) { return String(x); });
          else if (typeof m.cmd === "string") b.commands = [m.cmd];
          else if (typeof m.command === "string") b.commands = [m.command];
          else b.commands = [];
          b.run = m.run === "host" ? "host" : "channel";
          b.delay_ms = m.delay_ms != null ? Number(m.delay_ms) : 200;
          b.stop_on_error = !!m.stop_on_error;
        }
        out.push(b);
      });
    }
    add(data.actions, false); add(data.relay_actions, true);
    return out;
  }

  // ---------- Presets & script editor ----------
  var PRESETS = {
    login: {
      id: "login", label: "登录", backend: "script", enable: false,
      script: "--lua\n-- 按 channel 的 target_username/target_password（或 login_credentials）探测提示符并登录\nchannel.login()\nprint(\"login ok\")\n"
    },
    enter_uboot: {
      id: "enter_uboot", label: "进 U-Boot", backend: "script", enable: false,
      script: "--lua\nlocal m = channel.mark()\nfor i = 1, 15 do\n  channel.send(\"<enter>\")\n  msleep(120)\n  channel.send(\"<c-c>\")\n  msleep(120)\n  local out = channel.read_since(m) or \"\"\n  if string.find(out, \"=>\", 1, true) or string.find(out, \"U-Boot>\", 1, true) or string.find(out, \"hisilicon #\", 1, true) then\n    print(\"u-boot prompt detected\")\n    return\n  end\nend\nerror(\"u-boot prompt not found\")\n"
    },
    upgrade: {
      id: "upgrade", label: "升级", backend: "script", enable: false,
      script: "--lua\n-- 请按实际板卡修改网络与内核/设备树/ramdisk 文件名；不需要 ramdisk 时删去对应命令\nlocal ipaddr = \"192.168.1.100\"\nlocal serverip = \"192.168.1.2\"\nlocal kernel = \"uImage\"\nlocal dtb = \"board.dtb\"\nlocal ramdisk = \"rootfs.cpio.gz.u-boot\"\nlocal m = channel.mark()\nchannel.write(\"\\r\")\nmsleep(200)\nlocal out = \"\"\nfor i = 1, 15 do\n  channel.send(\"<c-c>\")\n  msleep(150)\n  out = out .. (channel.read_since(m) or \"\")\n  if string.find(out, \"=>\", 1, true) or string.find(out, \"U-Boot>\", 1, true) then break end\n  if i == 15 then error(\"u-boot prompt not found\") end\nend\nlocal function uboot_cmd(cmd)\n  local mark = channel.mark()\n  channel.write(cmd .. \"\\r\")\n  local text = channel.wait_idle(mark, 500, 8) or \"\"\n  print(cmd)\n  print(text)\n  if string.find(text, \"Error\", 1, true) or string.find(text, \"Unknown command\", 1, true) then\n    error(\"uboot command failed: \" .. cmd)\n  end\n  return text\nend\nuboot_cmd(\"setenv ipaddr \" .. ipaddr)\nuboot_cmd(\"setenv serverip \" .. serverip)\nuboot_cmd(\"tftpboot 0x48000000 \" .. kernel)\nuboot_cmd(\"tftpboot 0x4a000000 \" .. dtb)\nuboot_cmd(\"tftpboot 0x4b000000 \" .. ramdisk)\nuboot_cmd(\"bootm 0x48000000 0x4b000000 0x4a000000\")\nprint(\"upgrade boot commands sent\")\n"
    },
    enter_upgrade_mode: {
      id: "enter_upgrade_mode", label: "进升级模式", backend: "script", enable: false,
      script: "--lua\n-- 进入烧写/升级模式并等待板端提示；不同板卡命令不同，请按实际产品修改命令与提示词\nlocal m = channel.mark()\nchannel.send(\"<enter>\")\nmsleep(200)\nlocal out = channel.read_since(m) or \"\"\nif string.find(out, \"=>\", 1, true) or string.find(out, \"U-Boot>\", 1, true) or string.find(out, \"hisilicon #\", 1, true) then\n  channel.write(\"update\\r\")\n  local m2 = channel.mark()\n  local text = channel.wait_idle(m2, 500, 10) or \"\"\n  print(text)\n  if not string.find(text, \"update\", 1, true) then error(\"upgrade mode prompt not found\") end\nelse\n  error(\"u-boot prompt not found; edit this preset for your board\")\nend\n"
    }
  };
  function presetOptions() {
    return [
      { value: "login", label: t("preset_login") }, { value: "enter_uboot", label: t("preset_enter_uboot") },
      { value: "upgrade", label: t("preset_upgrade") }, { value: "enter_upgrade_mode", label: t("preset_enter_upgrade_mode") }
    ];
  }
  function validateScript(s) {
    if (!s || !s.trim()) return t("script_required");
    if (s.length > 32768) return t("script_too_long");
    var trimmed = s.replace(/^\s+/, "");
    var firstLine = trimmed.split(/\r?\n/)[0].trim();
    var declaredLua = /^(--lua|#!lua)(\s|$)/.test(firstLine);
    if (!declaredLua && /(^|\n)\s*(local\s+[A-Za-z_]|function\s+[A-Za-z_(]|channel\.[A-Za-z_]|if\s+.+\s+then\b|for\s+.+\s+do\b|print\s*\()/m.test(s)) {
      return t("lua_header_required");
    }
    return "";
  }
  function scriptModeLabel(s) {
    return /^\s*(--lua|#!lua)(\s|$)/.test(s || "") ? t("script_mode_lua") : t("script_mode_dsl");
  }
  function makeScriptEditor(value, opts) {
    opts = opts || {};
    var ta = SB.textarea(value || "", { rows: opts.rows || 16, class: "mono code-ta", attrs: { spellcheck: "false", "aria-label": t("script_editor") } });
    var gutter = el("pre", { class: "linenos", "aria-hidden": "true" });
    var wrap = el("div", { class: "code-editor" }, [gutter, ta]);
    function syncLines() {
      var n = Math.max(1, ta.value.split("\n").length);
      var arr = []; for (var i = 1; i <= n; i++) arr.push(String(i));
      gutter.textContent = arr.join("\n");
    }
    var counter = el("span", { class: "muted script-count" });
    var modeBadge = SB.badge(scriptModeLabel(value), "info");
    function syncMeta() {
      modeBadge.textContent = scriptModeLabel(ta.value);
      counter.textContent = ta.value.length + " / 32768";
      counter.style.color = ta.value.length > 32768 ? "var(--err)" : "";
    }
    ta.addEventListener("input", function () { syncLines(); syncMeta(); if (opts.onChange) opts.onChange(ta.value); });
    ta.addEventListener("scroll", function () { gutter.scrollTop = ta.scrollTop; });
    syncLines(); syncMeta();
    return {
      wrap: el("div", {}, [wrap, el("div", { class: "row script-meta" }, [modeBadge, counter, el("span", { class: "muted", text: t("script_lua_hint") })])]),
      textarea: ta, gutter: gutter,
      get: function () { return ta.value; },
      set: function (v) { ta.value = v || ""; syncLines(); syncMeta(); if (opts.onChange) opts.onChange(ta.value); },
      sync: function () { syncLines(); syncMeta(); }
    };
  }

  // ---------- Action result modal / testing ----------
  function showActionResult(channel, id, r) {
    var body = el("div", { class: "result-box" });
    if (r.status !== 200 || !r.data) {
      body.appendChild(P().notice(SB.jerr(r), "error"));
      SB.openModal({ title: t("test_result") + " · " + id, body: body, hideOk: true, okText: t("close") });
      return;
    }
    var d = r.data, results = d.results || [];
    body.appendChild(el("div", { class: "muted", text: channel + " · " + id + (d.truncated ? " · truncated" : "") }));
    if (!results.length) body.appendChild(el("div", { class: "muted", text: t("none") }));
    results.forEach(function (rr, idx) {
      var ok = rr.ok !== false && rr.lineOk !== false;
      if (rr.ok === true && rr.line && /^(error|fail)/i.test(String(rr.line).trim())) ok = false;
      var out = rr.output != null ? rr.output : (rr.line != null ? rr.line : "");
      if (!out && rr.pending === true) out = t("action_queued");
      if (out && String(out).indexOf("\n") < 0) out = SB.jerr({ data: { error: String(out) } });
      body.appendChild(el("div", { class: "result-item" }, [
        el("div", { class: "row" }, [SB.badge("#" + (idx + 1) + " " + (rr.pending === true ? t("queued") : (rr.cmd || "run")), rr.pending === true ? "warn" : (ok ? "ok" : "err")), el("span", { class: "mono", text: String(rr.cmd || "") })]),
        el("pre", { class: "raw", text: out || "(no output)" })
      ]));
    });
    var allOk = results.every(function (rr) {
      if (rr.ok === false) return false;
      if (rr.line && /^(error|fail)/i.test(String(rr.line).trim())) return false;
      return true;
    });
    var anyPending = results.some(function (rr) { return rr.pending === true; });
    SB.openModal({ title: t("test_result") + " · " + id, body: body, hideOk: true, okText: t("close") });
    if (anyPending && allOk) SB.toast(t("action_queued"), 2400);
    else SB.toast(allOk ? t("success") : t("test_result") + ": " + t("error"), 2000);
  }
  function testAction(channel, id) {
    if (!channel) { SB.toast(t("select_channel")); return Promise.resolve(); }
    SB.toast(t("sending"));
    return SB.api("/action", { method: "POST", body: addrBodyFor(channel, { id: id }) }).then(function (r) {
      showActionResult(channel, id, r);
      return r;
    });
  }
  function saveButtons(channel, buttons) {
    return SB.api("/boards", { method: "POST", body: { op: "set_buttons", name: channel, buttons: buttons } }).then(function (r) {
      if (r.status === 200) { SB.toast(t("button_saved")); return true; }
      SB.toast(SB.jerr(r)); return false;
    });
  }
  function openButtonEditor(channel, rawButtons, index, presetKey, onReload) {
    var arr = P().clone(rawButtons || []);
    var existing = index >= 0 && arr[index] ? P().clone(arr[index]) : null;
    var base = existing || (presetKey && PRESETS[presetKey] ? P().clone(PRESETS[presetKey]) : null) || { id: "", label: "", enable: true, backend: "commands", commands: [], run: "channel", delay_ms: 200 };
    var isPreset = !!presetKey && !existing;
    var backendSel = SB.select(base.backend || "commands", [
      { value: "commands", label: t("backend_commands") }, { value: "relay", label: t("backend_relay") }, { value: "script", label: t("backend_script") }
    ]);
    var idInp = SB.input(base.id || "", { placeholder: "login" }), labelInp = SB.input(base.label || base.id || "", { placeholder: t("button_label") });
    var enableCb = SB.checkbox(base.enable !== false, t("enable"));
    var panels = el("div", { class: "backend-panel" });

    // commands
    var cmdTa = SB.textarea(Array.isArray(base.commands) ? base.commands.join("\n") : "", { rows: 4, class: "mono" });
    var runSel = SB.select(base.run || "channel", [{ value: "channel", label: t("run_channel") }, { value: "host", label: t("run_host") }]);
    var delayInp = SB.input(base.delay_ms != null ? base.delay_ms : 200, { type: "number" });
    var stopErr = SB.checkbox(!!base.stop_on_error, t("stop_on_error"));
    var cmdPanel = el("div", {}, [el("div", { class: "form-grid" }, [
      SB.field(t("commands_lines"), cmdTa, { name: "commands" }), SB.field(t("run_mode"), runSel, { name: "run" }),
      SB.field(t("delay_ms"), delayInp, { name: "delay_ms" }), SB.field(t("stop_on_error"), stopErr, { name: "stop_on_error" })
    ])]);

    // relay
    // relay：继电器名与通道号都必须从已配置继电器选择，不让用户手写
    var relaySel = SB.select(base.relay || "", []);
    var relayChSel = SB.select(String(base.channel != null ? base.channel : 1), []);
    var relayMap = {};
    function fillRelayChannels(preserve) {
      var rel = relayMap[relaySel.value] || null;
      var cur = preserve != null ? parseInt(preserve, 10) : (parseInt(relayChSel.value, 10) || 1);
      if (!(cur >= 1)) cur = 1;
      var max = rel ? Math.max(1, parseInt(rel.relay_channels, 10) || 1) : 16;
      if (cur > max) max = cur;
      SB.clear(relayChSel);
      for (var i = 1; i <= max; i++) relayChSel.appendChild(el("option", { value: String(i), text: String(i) }));
      relayChSel.value = String(cur);
    }
    relaySel.addEventListener("change", function () { fillRelayChannels(1); });
    fillRelayChannels(base.channel != null ? base.channel : 1);
    SB.api("/relays").then(function (r) {
      var list = (r && r.status === 200 && r.data && r.data.relays) ? r.data.relays : [];
      SB.clear(relaySel);
      var seen = {};
      list.forEach(function (x) {
        if (!x || !x.name || seen[x.name]) return;
        seen[x.name] = true; relayMap[x.name] = x;
        relaySel.appendChild(el("option", { value: x.name, text: x.name }));
      });
      if (!list.length && !base.relay) relaySel.appendChild(el("option", { value: "", text: t("no_relays") }));
      if (base.relay && !seen[base.relay]) relaySel.appendChild(el("option", { value: base.relay, text: base.relay + " · " + t("current_value_tag") }));
      relaySel.value = base.relay || (list.length && list[0].name) || "";
      fillRelayChannels(base.channel != null ? base.channel : 1);
    });
    var modeSel = SB.segmented([{ value: "pulse", label: t("mode_pulse") }, { value: "on", label: t("mode_on") }, { value: "off", label: t("mode_off") }], base.mode || "pulse", { ariaLabel: t("mode") });
    var holdInp = SB.input(base.hold_seconds != null ? base.hold_seconds : 1.0, { type: "number", attrs: { step: "0.1", min: "0.1", max: "30" } });
    var polCb = SB.checkbox(!!base.polarity_inverted, t("polarity_inverted"));
    var relayPanel = el("div", {}, [el("div", { class: "form-grid" }, [
      SB.field(t("relay_name"), relaySel, { name: "relay" }), SB.field("channel", relayChSel, { name: "channel" }),
      SB.field(t("mode"), modeSel, { name: "mode" }), SB.field(t("hold_seconds"), holdInp, { name: "hold_seconds" }),
      SB.field(t("polarity_inverted"), polCb, { name: "polarity_inverted" })
    ])]);

    // script
    var ed = makeScriptEditor(base.script || "", { rows: 12 });
    var presetSel = SB.select("login", presetOptions()), insertBtn = el("button", { class: "btn small", type: "button", text: t("insert_preset"), onclick: function () { var p = PRESETS[presetSel.value]; if (p) ed.set(p.script); } });
    var scriptPanel = el("div", {}, [
      el("div", { class: "row" }, [presetSel, insertBtn]), ed.wrap
    ]);

    function showPanel() {
      SB.clear(panels);
      var b = backendSel.value;
      panels.appendChild(b === "relay" ? relayPanel : b === "script" ? scriptPanel : cmdPanel);
    }
    backendSel.addEventListener("change", showPanel);
    showPanel();

    var form = el("div", { class: "button-editor" }, [
      isPreset ? P().notice(t("preset_filled"), "warn") : null,
      el("div", { class: "form-grid" }, [
        SB.field(t("button_id"), idInp, { name: "id" }), SB.field(t("button_label"), labelInp, { name: "label" }),
        SB.field(t("backend"), backendSel, { name: "backend" }), SB.field(t("enable"), enableCb, { name: "enable" })
      ]),
      panels,
      el("div", { class: "form-msg", style: "display:none" })
    ]);

    SB.openModal({
      title: index >= 0 ? t("edit_button") + " · " + base.id : t("add_button"), body: form, okText: t("save"), wide: true,
      onOk: function () {
        SB.clearFormErrors(form);
        var id = idInp.value.trim();
        if (!id) { SB.setFormError(form, { data: { error: t("button_id_required"), field: "id" } }); return false; }
        for (var i = 0; i < arr.length; i++) if (i !== index && arr[i].id === id) { SB.setFormError(form, { data: { error: t("duplicate_id", { id: id }), field: "id" } }); return false; }
        var b = backendSel.value;
        if (b === "script") {
          var errS = validateScript(ed.get());
          if (errS) { SB.toast(errS); var fe = form.querySelector(".form-msg"); fe.textContent = errS; fe.style.display = "block"; return false; }
        }
        var nb = existing ? P().clone(existing) : {};
        ["commands", "run", "delay_ms", "stop_on_error", "relay", "channel", "mode", "hold_seconds", "polarity_inverted", "script"].forEach(function (k) { delete nb[k]; });
        nb.id = id; nb.label = labelInp.value || id; nb.enable = enableCb.querySelector("input").checked; nb.backend = b;
        if (b === "commands") {
          nb.commands = cmdTa.value === "" ? [] : cmdTa.value.split(/\r?\n/);
          nb.run = runSel.value; nb.delay_ms = parseInt(delayInp.value, 10) || 0;
          if (stopErr.querySelector("input").checked) nb.stop_on_error = true;
        } else if (b === "relay") {
          nb.relay = relaySel.value; nb.channel = parseInt(relayChSel.value, 10) || 1; nb.mode = SB.controlValue(modeSel);
          nb.hold_seconds = parseFloat(holdInp.value) || 1.0;
          if (polCb.querySelector("input").checked) nb.polarity_inverted = true;
        } else {
          nb.script = ed.get();
        }
        var next = P().clone(arr);
        if (index >= 0) next[index] = nb; else next.push(nb);
        return saveButtons(channel, next).then(function (ok) {
          if (!ok) return true;
          if (onReload) onReload();
          return;
        });
      }
    });
  }

  // ---------- Relays page ----------
  function renderRelay(root) {
    SB.clear(root);
    root.appendChild(P().pageHead(t("relay_title"), [P().refreshBtn(function () { renderRelay(root); })]));
    root.appendChild(P().notice(t("relay_wiring_note")));
    var listCard = SB.card(t("relay_list"), [el("div", { class: "muted", text: t("loading") })]), testCard = SB.card(t("relay_test"), []), presetCard = SB.card(t("preset"), []);
    root.appendChild(listCard); root.appendChild(testCard); root.appendChild(presetCard);

    // 预设（继电器页也提供四个可编辑预设）
    var pChSel = P().channelSelect(null), pSel = SB.select("login", presetOptions()); pSel.setAttribute("aria-label", t("preset"));
    presetCard.appendChild(el("div", { class: "row" }, [pChSel, pSel, el("button", { class: "btn primary", text: t("edit_button"), onclick: function () {
      var ch = pChSel.value; if (!ch) { SB.toast(t("select_channel")); return; }
      SB.api("/boards?name=" + encodeURIComponent(ch)).then(function (r) {
        if (r.status !== 200 || !r.data) { SB.toast(SB.jerr(r)); return; }
        var arr = Array.isArray(r.data.buttons) ? r.data.buttons : [];
        openButtonEditor(ch, arr, -1, pSel.value, function () { renderRelay(root); });
      });
    } })]));

    var relays = [];
    function loadRelays() {
      return SB.api("/relays").then(function (r) {
        SB.clear(listCard); listCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("relay_list") }), el("span", { class: "spacer" }), el("button", { class: "btn small primary", text: t("relay_add"), onclick: function () { openRelayEditor(-1); } })]));
        if (r.status !== 200 || !r.data) { listCard.appendChild(P().notice(SB.jerr(r), "error")); return; }
        relays = r.data.relays || [];
        if (!relays.length) { listCard.appendChild(el("div", { class: "muted pad", text: t("none") })); return; }
        var tbody = el("tbody");
        relays.forEach(function (rel, idx) {
          var enCb = el("input", { type: "checkbox", checked: rel.enable !== false, "aria-label": t("enable"), onchange: function () {
            SB.api("/relays", { method: "POST", body: { op: "enable", name: rel.name, enabled: enCb.checked } }).then(function (rr) {
              if (rr.status === 200) { SB.toast(t("saved")); loadRelays(); } else SB.toast(SB.jerr(rr));
            });
          } });
          tbody.appendChild(el("tr", {}, [
            el("td", {}, [el("strong", { text: rel.name })]),
            el("td", {}, [el("label", { class: "check" }, [enCb])]),
            el("td", { class: "mono", text: rel.effective_port || rel.port || "-" }),
            el("td", { class: "mono", text: String(rel.actual_baudrate || rel.baudrate || "") }),
            el("td", { text: String(rel.relay_channels || 1) }),
            el("td", {}, [String(rel.io_inverted) + " / " + String(rel.post_write_delay_ms != null ? rel.post_write_delay_ms : "")]),
            el("td", {}, [el("div", { class: "row-actions" }, [
              el("button", { class: "btn small", text: t("edit"), onclick: function () { openRelayEditor(idx); } }),
              el("button", { class: "btn small danger", text: t("delete"), onclick: function () {
                SB.modalConfirm(t("confirm_title"), t("confirm_delete_relay", { name: rel.name }), function () {
                  return SB.api("/relays", { method: "POST", body: { op: "delete", name: rel.name } }).then(function (rr) {
                    if (rr.status === 200) { SB.toast(t("saved")); loadRelays(); } else SB.toast(SB.jerr(rr));
                  });
                }, { danger: true, okText: t("delete") });
              } })
            ])])
          ]));
        });
        listCard.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("relay_name") }), el("th", { text: t("enable") }), el("th", { text: t("effective_port") }), el("th", { text: t("actual_baud") }), el("th", { text: t("relay_channels") }), el("th", { text: t("invert_delay") }), el("th", { text: t("actions") })])]),
          tbody
        ])]));
      });
    }
    function openRelayEditor(index) {
      var rel = index >= 0 ? relays[index] : {};
      var nameInp = SB.input(rel.name || "", { placeholder: "relay1", disabled: index >= 0 });
      var en = SB.checkbox(rel.enable !== false, t("enable"));
      var port = SB.serialPortSelect(rel.port || "", { optional: true });
      var lp = SB.serialPortSelect(rel.linux_port || "", { optional: true, blankLabel: t("port_fallback") });
      var wp = SB.serialPortSelect(rel.windows_port || "", { optional: true, blankLabel: t("port_fallback") });
      var chn = SB.intSelect(rel.relay_channels != null ? rel.relay_channels : 1, 1, 16);
      var baud = SB.baudSelect(rel.baudrate != null ? rel.baudrate : 9600);
      var inv = SB.checkbox(!!rel.io_inverted, t("io_inverted"));
      var delay = SB.input(rel.post_write_delay_ms != null ? rel.post_write_delay_ms : 100, { type: "number", attrs: { min: "0", max: "60000", step: "1" } });
      var form = el("div", {}, [el("div", { class: "form-grid" }, [
        SB.field(t("relay_name"), nameInp, { name: "name" }), SB.field(t("enable"), en, { name: "enable" }),
        SB.field(t("relay_port"), port, { name: "port" }), SB.field(t("relay_linux_port"), lp, { name: "linux_port" }),
        SB.field(t("relay_windows_port"), wp, { name: "windows_port" }), SB.field(t("relay_channels"), chn, { name: "relay_channels" }),
        SB.field(t("baudrate"), baud, { name: "baudrate" }), SB.field(t("io_inverted"), inv, { name: "io_inverted" }),
        SB.field(t("post_write_delay"), delay, { name: "post_write_delay_ms" })
      ]), SB.formMsg()]);
      if (index >= 0) {
        // 直接硬件自检：不写盘，按已保存的继电器配置输出 ON/OFF/脉冲（V4 同名功能）
        var testCh = SB.intSelect(1, 1, Math.max(1, parseInt(rel.relay_channels, 10) || 1));
        var testHold = SB.input(1.0, { type: "number", attrs: { min: "0.1", max: "30", step: "0.1" } });
        function relayTest(mode, btn) {
          var cn = parseInt(testCh.value, 10) || 1;
          var maxCh = parseInt(rel.relay_channels, 10) || 1;
          if (cn < 1 || cn > maxCh) { SB.toast(t("relay_channel_range", { n: maxCh })); return; }
          var hd = parseFloat(testHold.value); if (!(hd > 0)) hd = 1.0;
          return SB.exclusive(btn, function () {
            return SB.api("/relays", { method: "POST", body: { op: "test", name: rel.name, channel: cn, mode: mode, hold_seconds: hd } }).then(function (rr) {
              if (rr.status === 200) SB.toast(t("relay_test_ok", { name: rel.name, ch: cn, mode: mode })); else SB.toast(SB.jerr(rr));
            });
          });
        }
        form.appendChild(el("div", { class: "card-sub", text: t("relay_test_note") }));
        form.appendChild(el("div", { class: "form-grid" }, [
          SB.field(t("test_channel"), testCh, { name: "test_channel" }), SB.field(t("hold_seconds"), testHold, { name: "test_hold" })
        ]));
        form.appendChild(el("div", { class: "row" }, [
          el("button", { class: "btn small", type: "button", text: t("mode_on"), onclick: function () { relayTest("on", this); } }),
          el("button", { class: "btn small", type: "button", text: t("mode_off"), onclick: function () { relayTest("off", this); } }),
          el("button", { class: "btn small primary", type: "button", text: t("mode_pulse"), onclick: function () { relayTest("pulse", this); } })
        ]));
      }
      SB.openModal({
        title: index >= 0 ? t("relay_edit") : t("relay_add"), body: form, okText: t("save"),
        onOk: function () {
          SB.clearFormErrors(form);
          var name = nameInp.value.trim();
          if (!/^[A-Za-z0-9_-]+$/.test(name)) { SB.setFormError(form, { data: { error: t("invalid_name"), field: "name" } }); return false; }
          var cfg = {
            enable: en.querySelector("input").checked, port: SB.controlValue(port).trim(), linux_port: SB.controlValue(lp).trim(), windows_port: SB.controlValue(wp).trim(),
            relay_channels: parseInt(chn.value, 10) || 1, baudrate: parseInt(SB.controlValue(baud), 10) || 9600,
            io_inverted: inv.querySelector("input").checked, post_write_delay_ms: parseInt(delay.value, 10) || 0
          };
          return SB.api("/relays", { method: "POST", body: { op: index >= 0 ? "set" : "add", name: name, config: cfg } }).then(function (rr) {
            if (rr.status === 200) { SB.toast(t("saved")); SB.modalClose(); loadRelays(); return; }
            SB.setFormError(form, rr); return true;
          });
        }
      });
    }

    // 动作按钮测试（通道绑定的 relay backend 按钮）
    var tChSel = P().channelSelect(function () { loadTestButtons(); });
    var tBox = el("div", {}, [el("div", { class: "muted", text: t("select_channel") })]);
    testCard.appendChild(el("div", { class: "muted", text: t("relay_test_choose") }));
    testCard.appendChild(el("div", { class: "row" }, [tChSel]));
    testCard.appendChild(tBox);
    function loadTestButtons() {
      var ch = tChSel.value; SB.clear(tBox);
      if (!ch) { tBox.appendChild(el("div", { class: "muted", text: t("select_channel") })); return; }
      SB.api("/actions?" + addrQueryFor(ch)).then(function (r) {
        if (r.status !== 200 || !r.data) { tBox.appendChild(P().notice(SB.jerr(r), "error")); return; }
        var btns = (r.data.buttons || []).filter(function (b) { return b.backend === "relay"; });
        if (!btns.length) {
          btns = legacyButtons(r.data).filter(function (b) { return b.backend === "relay"; });
        }
        if (!btns.length) { tBox.appendChild(el("div", { class: "muted", text: t("no_relay_actions") })); return; }
        var tb = el("tbody");
        btns.forEach(function (b) {
          tb.appendChild(el("tr", {}, [
            el("td", { text: b.id }), el("td", { text: b.label || b.id }),
            el("td", { class: "mono", text: (b.relay || "") + " ch" + (b.channel || 1) }),
            el("td", { text: (b.mode || "pulse") + (b.mode === "pulse" || !b.mode ? " (" + (b.hold_seconds || 1) + "s)" : "") }),
            el("td", {}, [el("button", { class: "btn small primary", text: t("test"), onclick: function () { testAction(ch, b.id); } })])
          ]));
        });
        tBox.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: "id" }), el("th", { text: t("button_label") }), el("th", { text: "relay" }), el("th", { text: t("mode") }), el("th", { text: t("actions") })])]), tb
        ])]));
      });
    }
    loadTestButtons();
    loadRelays();
  }

  // ---------- Board actions page ----------
  function renderActions(root) {
    SB.clear(root);
    root.appendChild(P().pageHead(t("actions_title"), [P().refreshBtn(function () { renderActions(root); })]));
    var chSel = P().channelSelect(function () { load(); });
    if (!chSel.value && (S.status && S.status.bridges && S.status.bridges.length)) chSel.value = S.status.bridges[0].name;
    var addBtn = el("button", { class: "btn primary", text: t("add_button"), onclick: function () { var ch = chSel.value; if (!ch) return; SB.api("/boards?name=" + encodeURIComponent(ch)).then(function (r) { if (r.status !== 200 || !r.data) { SB.toast(SB.jerr(r)); return; } openButtonEditor(ch, (r.data && r.data.buttons) || [], -1, null, load); }); } });
    var presetSel = SB.select("login", presetOptions()); presetSel.setAttribute("aria-label", t("preset"));
    var fillBtn = el("button", { class: "btn", text: t("preset") + " → " + t("edit_button"), onclick: function () {
      var ch = chSel.value; if (!ch) { SB.toast(t("select_channel")); return; }
      SB.api("/boards?name=" + encodeURIComponent(ch)).then(function (r) {
        if (r.status !== 200 || !r.data) { SB.toast(SB.jerr(r)); return; }
        var arr = Array.isArray(r.data.buttons) ? r.data.buttons : [];
        openButtonEditor(ch, arr, -1, presetSel.value, load);
      });
    } });
    root.appendChild(el("div", { class: "toolbar card pad" }, [el("div", { class: "row wrap" }, [
      el("span", { class: "tool-label", text: t("select_channel") }), chSel, addBtn, presetSel, fillBtn
    ])]));
    var listCard = SB.card(t("channel_actions"), [el("div", { class: "muted", text: t("loading") })]);
    root.appendChild(listCard);

    var loadSeq = 0;
    function load() {
      var seq = ++loadSeq;
      var ch = chSel.value; SB.clear(listCard); listCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("channel_actions") + (ch ? " · " + ch : "") })]));
      if (!ch) { listCard.appendChild(el("div", { class: "muted", text: t("select_channel") })); return; }
      Promise.all([SB.api("/boards?name=" + encodeURIComponent(ch)), SB.api("/actions?" + addrQueryFor(ch))]).then(function (ars) {
        if (seq !== loadSeq) return;
        var rb = ars[0], ra = ars[1];
        if (rb.status !== 200 || !rb.data) { listCard.appendChild(P().notice(SB.jerr(rb), "error")); return; }
        if (ra.status !== 200 || !ra.data) { listCard.appendChild(P().notice(SB.jerr(ra), "error")); return; }
        var raw = Array.isArray(rb.data.buttons) ? P().clone(rb.data.buttons) : [];
        var parsed = ra.data.buttons || [];
        var legacy = legacyButtons(ra.data);
        if (legacy.length) {
          var ltb = el("tbody");
          legacy.forEach(function (b) {
            ltb.appendChild(el("tr", {}, [
              el("td", { class: "mono", text: b.id }), el("td", { text: b.label }),
              el("td", {}, [SB.badge(t("legacy"), "warn")]),
              el("td", {}, [SB.badge(b.backend, b.backend === "relay" ? "warn" : b.backend === "script" ? "info" : "")]),
              el("td", { class: "muted", text: b.backend === "relay" ? ("relay=" + b.relay + " ch=" + b.channel + " " + b.mode) : (b.backend === "script" ? ((b.script || "").length + " chars · " + scriptModeLabel(b.script || "")) : ((b.commands || []).length + " cmd · " + b.run)) }),
              el("td", {}, [el("button", { class: "btn small primary", text: t("test"), onclick: function () { testAction(ch, b.id); } })])
            ]));
          });
          listCard.appendChild(P().notice(t("legacy_notice"), "warn"));
          listCard.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
            el("thead", {}, [el("tr", {}, [el("th", { text: "id" }), el("th", { text: t("button_label") }), el("th", { text: t("type") }), el("th", { text: t("backend") }), el("th", { text: t("details") }), el("th", { text: t("actions") })])]), ltb
          ])]));
        }
        if (!raw.length && !legacy.length) { listCard.appendChild(el("div", { class: "muted pad", text: t("no_buttons") })); return; }
        if (!raw.length) return;
        var byId = {}; parsed.forEach(function (p) { byId[p.id] = p; });
        var tbody = el("tbody");
        raw.forEach(function (btn, idx) {
          var p = byId[btn.id] || btn;
          var backend = p.backend || (btn.relay ? "relay" : "commands");
          var summary = "";
          if (backend === "relay") summary = "relay=" + (p.relay || "") + " ch=" + (p.channel != null ? p.channel : 1) + " " + (p.mode || "pulse");
          else if (backend === "script") summary = (p.script || "").length + " chars · " + scriptModeLabel(p.script || "");
          else summary = (p.commands || []).length + " cmd · " + (p.run || "channel");
          tbody.appendChild(el("tr", {}, [
            el("td", { class: "mono", text: btn.id || p.id || "" }),
            el("td", { text: btn.label || p.label || btn.id || "" }),
            el("td", {}, [SB.badge(p.enable !== false ? t("enabled") : t("disabled"), p.enable !== false ? "ok" : "")]),
            el("td", {}, [SB.badge(backend, backend === "relay" ? "warn" : backend === "script" ? "info" : "")]),
            el("td", { class: "muted", text: summary }),
            el("td", {}, [el("div", { class: "row-actions" }, [
              el("button", { class: "btn small primary", text: t("test"), onclick: function () { testAction(ch, btn.id || p.id); } }),
              el("button", { class: "btn small", text: t("edit"), onclick: function () { openButtonEditor(ch, raw, idx, null, load); } }),
              el("button", { class: "btn small", text: t("up"), disabled: idx === 0, onclick: function () { var n = P().clone(raw); var tmp = n[idx - 1]; n[idx - 1] = n[idx]; n[idx] = tmp; saveButtons(ch, n).then(function (ok) { if (ok) load(); }); } }),
              el("button", { class: "btn small", text: t("down"), disabled: idx === raw.length - 1, onclick: function () { var n = P().clone(raw); var tmp = n[idx + 1]; n[idx + 1] = n[idx]; n[idx] = tmp; saveButtons(ch, n).then(function (ok) { if (ok) load(); }); } }),
              el("button", { class: "btn small danger", text: t("delete"), onclick: function () {
                SB.modalConfirm(t("confirm_title"), t("confirm_delete_button", { id: btn.id || p.id }), function () {
                  var n = P().clone(raw); n.splice(idx, 1);
                  return saveButtons(ch, n).then(function (ok) { if (ok) load(); });
                }, { danger: true, okText: t("delete") });
              } })
            ])])
          ]));
        });
        listCard.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: "id" }), el("th", { text: t("button_label") }), el("th", { text: t("enable") }), el("th", { text: t("backend") }), el("th", { text: t("details") }), el("th", { text: t("actions") })])]), tbody
        ])]));
      });
    }
    load();
  }

  // ---------- Button script page ----------
  function renderScript(root) {
    SB.clear(root);
    root.appendChild(P().pageHead(t("script_title"), [
      el("button", { class: "btn", text: t("docs"), onclick: function () { SB.downloadAuth("/docs/button_script.md", "button_script.md"); } }),
      P().refreshBtn(function () { renderScript(root); })
    ]));
    var chSel = P().channelSelect(function () { state.selected = null; loadData(); });
    if (!chSel.value && S.status && S.status.bridges && S.status.bridges.length) chSel.value = S.status.bridges[0].name;
    root.appendChild(el("div", { class: "toolbar card pad" }, [el("div", { class: "row wrap" }, [el("span", { class: "tool-label", text: t("select_channel") }), chSel])]));

    var listCard = SB.card(t("script_id"), []), editCard = SB.card(t("script_editor"), []);
    root.appendChild(listCard); root.appendChild(editCard);

    var state = { channel: chSel.value, raw: [], parsed: [], legacyScripts: [], selected: null };
    var idInp = SB.input(""), labelInp = SB.input("");
    var enableCb = SB.checkbox(false, t("enable"));
    var ed = makeScriptEditor("", { rows: 18 });
    var pSel = SB.select("login", presetOptions()); pSel.setAttribute("aria-label", t("insert_preset"));
    var formMsg = SB.formMsg();
    var form = el("div", {}, [
      el("div", { class: "form-grid" }, [
        SB.field(t("button_id"), idInp, { name: "id" }), SB.field(t("button_label"), labelInp, { name: "label" }),
        SB.field(t("enable"), enableCb, { name: "enable" })
      ]),
      el("div", { class: "row" }, [pSel, el("button", { class: "btn small", type: "button", text: t("insert_preset"), onclick: function () {
        var p = PRESETS[pSel.value]; if (!p) return;
        if (!idInp.value) idInp.value = p.id;
        if (!labelInp.value) labelInp.value = p.label;
        enableCb.querySelector("input").checked = false;
        ed.set(p.script);
        SB.toast(t("preset_filled"));
      } })]),
      ed.wrap, formMsg
    ]);
    editCard.appendChild(form);
    editCard.appendChild(el("div", { class: "row" }, [
      el("button", { class: "btn primary", text: t("save"), onclick: function () { return SB.exclusive(this, function () { return saveScript(false); }); } }),
      el("button", { class: "btn", text: t("script_save_test"), onclick: function () { return SB.exclusive(this, function () { return saveScript(true); }); } }),
      el("button", { class: "btn", text: t("script_new"), onclick: function () { selectScript(null); } })
    ]));

    function selectScript(btn) {
      state.selected = btn ? btn.id : null;
      if (btn) {
        idInp.value = btn.id || ""; idInp.disabled = true;
        labelInp.value = btn.label || ""; enableCb.querySelector("input").checked = btn.enable !== false;
        ed.set(btn.script || "");
      } else {
        idInp.value = ""; idInp.disabled = false; labelInp.value = ""; enableCb.querySelector("input").checked = false; ed.set("");
      }
      renderList();
    }
    function renderList() {
      SB.clear(listCard); listCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("script_id") + (state.channel ? " · " + state.channel : "") })]));
      var scripts = state.parsed.filter(function (b) { return (b.backend || "commands") === "script"; });
      var legacy = state.legacyScripts || [];
      if (!scripts.length && !legacy.length) { listCard.appendChild(el("div", { class: "muted pad", text: t("no_buttons") })); return; }
      var tbody = el("tbody");
      legacy.forEach(function (b) {
        tbody.appendChild(el("tr", {}, [
          el("td", { class: "mono", text: b.id }), el("td", { text: b.label || b.id }),
          el("td", {}, [SB.badge(t("legacy"), "warn")]),
          el("td", { text: String((b.script || "").length) + " chars · " + scriptModeLabel(b.script || "") }),
          el("td", {}, [el("div", { class: "row-actions" }, [
            el("button", { class: "btn small primary", text: t("test"), onclick: function () { testAction(state.channel, b.id); } })
          ])])
        ]));
      });
      scripts.forEach(function (b) {
        tbody.appendChild(el("tr", {}, [
          el("td", { class: "mono", text: b.id }), el("td", { text: b.label || b.id }),
          el("td", {}, [SB.badge(b.enable !== false ? t("enabled") : t("disabled"), b.enable !== false ? "ok" : "")]),
          el("td", { text: String((b.script || "").length) + " chars · " + scriptModeLabel(b.script || "") }),
          el("td", {}, [el("div", { class: "row-actions" }, [
            el("button", { class: "btn small", text: t("edit"), onclick: function () { selectScript(b); } }),
            el("button", { class: "btn small primary", text: t("test"), onclick: function () { testAction(state.channel, b.id); } })
          ])])
        ]));
      });
      listCard.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "table" }, [
        el("thead", {}, [el("tr", {}, [el("th", { text: "id" }), el("th", { text: t("button_label") }), el("th", { text: t("enable") }), el("th", { text: t("details") }), el("th", { text: t("actions") })])]), tbody
      ])]));
    }
    function saveScript(thenTest) {
      SB.clearFormErrors(editCard);
      var ch = state.channel;
      if (!ch) { SB.toast(t("select_channel")); return Promise.resolve(false); }
      var id = idInp.value.trim();
      if (!id) { SB.setFormError(form, { data: { error: t("button_id_required"), field: "id" } }); return Promise.resolve(false); }
      var errS = validateScript(ed.get());
      if (errS) { formMsg.textContent = errS; formMsg.style.display = "block"; return Promise.resolve(false); }
      var nb = { id: id, label: labelInp.value || id, enable: enableCb.querySelector("input").checked, backend: "script", script: ed.get() };
      var next = P().clone(state.raw);
      var idx = -1; for (var i = 0; i < next.length; i++) if (next[i].id === id) { idx = i; break; }
      if (idx >= 0) { var orig = next[idx]; Object.keys(orig).forEach(function (k) { if (["commands", "run", "delay_ms", "stop_on_error", "relay", "channel", "mode", "hold_seconds", "polarity_inverted"].indexOf(k) >= 0) delete orig[k]; }); next[idx] = Object.assign(orig, nb); }
      else next.push(nb);
      return saveButtons(ch, next).then(function (ok) {
        if (!ok) return false;
        SB.toast(t("script_saved"));
        return loadData().then(function () {
          state.selected = id; renderList();
          if (thenTest) testAction(ch, id);
          return true;
        });
      });
    }
    function loadData() {
      state.channel = chSel.value;
      if (!state.channel) { state.raw = []; state.parsed = []; renderList(); return Promise.resolve(); }
      return Promise.all([SB.api("/boards?name=" + encodeURIComponent(state.channel)), SB.api("/actions?" + addrQueryFor(state.channel))]).then(function (ars) {
        var rb = ars[0], ra = ars[1];
        if (rb.status !== 200 || !rb.data) { SB.toast(SB.jerr(rb)); state.raw = []; } else state.raw = Array.isArray(rb.data.buttons) ? P().clone(rb.data.buttons) : [];
        state.parsed = (ra.status === 200 && ra.data && ra.data.buttons) ? ra.data.buttons : [];
        state.legacyScripts = legacyButtons(ra.status === 200 && ra.data ? ra.data : {}).filter(function (b) { return b.backend === "script"; });
        if (!state.raw.length && state.parsed.length) state.raw = P().clone(state.parsed);
        var cur = state.selected ? state.parsed.filter(function (b) { return b.id === state.selected; })[0] : null;
        if (cur) selectScript(cur); else { selectScript(null); loadFirstScript(); }
      });
    }
    function loadFirstScript() {
      var scripts = state.parsed.filter(function (b) { return (b.backend || "commands") === "script"; });
      if (scripts.length) selectScript(scripts[0]); else renderList();
    }
    loadData();
  }

  // ---------- Agent help page ----------
  function renderHelp(root) {
    SB.clear(root);
    root.appendChild(P().pageHead(t("help_title"), [P().refreshBtn(function () { renderHelp(root); })]));
    var chSel = P().channelSelect(function () { loadHelp(); }, true);
    var viewMode = "html";
    var rawMd = "";
    var helpBox = el("div", { class: "help-content" }, [el("div", { class: "muted", text: t("loading") })]);
    var btnHtml = el("button", { class: "btn small primary", text: t("help_rendered"), onclick: function () { viewMode = "html"; renderHelpView(); } });
    var btnMd = el("button", { class: "btn small", text: t("help_markdown"), onclick: function () { viewMode = "md"; renderHelpView(); } });
    root.appendChild(el("div", { class: "toolbar card pad" }, [el("div", { class: "row wrap" }, [
      el("span", { class: "tool-label", text: t("help_context") }), chSel, btnHtml, btnMd,
      el("button", { class: "btn small", text: t("copy"), onclick: function () { SB.copyText(rawMd); } })
    ])]));
    var helpCard = SB.card(t("help_content"), [helpBox]);
    var opsCard = SB.card(t("operations_summary"), [el("div", { class: "muted", text: t("loading") })]);
    var curlCard = SB.card(t("curl_examples"), [el("div", { class: "muted", text: t("loading") })]);
    root.appendChild(helpCard); root.appendChild(opsCard); root.appendChild(curlCard);

    var renderedHtml = "";
    function loadHelp() {
      function helpUrl(fmt) {
        var extra = fmt === "html" ? "&fragment=1" : "";
        extra += "&noops=1";
        if (chSel.value) return "/agent-help/" + encodeURIComponent(chSel.value) + "?format=" + fmt + extra;
        return "/agent-help?format=" + fmt + extra;
      }
      SB.api(helpUrl("html")).then(function (r) {
        if (r.status === 200) renderedHtml = r.text || ""; else renderedHtml = "<pre>" + SB.jerr(r).replace(/[<>&]/g, function (c) { return { "<": "&lt;", ">": "&gt;", "&": "&amp;" }[c]; }) + "</pre>";
        if (viewMode === "html") renderHelpView();
      });
      SB.api(helpUrl("markdown")).then(function (r) { rawMd = r.status === 200 ? (r.text || "") : SB.jerr(r); if (viewMode === "md") renderHelpView(); else if (!renderedHtml) renderHelpView(); });
    }
    function renderHelpView() {
      SB.clear(helpBox);
      if (viewMode === "md") helpBox.appendChild(el("pre", { class: "help-md", text: rawMd || t("loading") }));
      else {
        var hd = el("div", { class: "help-html", html: renderedHtml || ("<div class='muted'>" + t("loading") + "</div>") });
        [].forEach.call(hd.querySelectorAll("table"), function (tb) {
          if (tb.parentNode && tb.parentNode.classList && tb.parentNode.classList.contains("table-wrap")) return;
          var tw = el("div", { class: "table-wrap" });
          tb.parentNode.insertBefore(tw, tb); tw.appendChild(tb);
        });
        var heads = [].slice.call(hd.querySelectorAll("h2"));
        if (heads.length) {
          var toc = el("div", { class: "help-toc", "aria-label": t("help_toc") || "目录" });
          heads.forEach(function (h, i) {
            h.id = "help-sec-" + i;
            var txt = (h.textContent || "").trim();
            toc.appendChild(el("a", { href: "#help-sec-" + i, text: txt.length > 34 ? txt.slice(0, 33) + "…" : txt, onclick: function (ev) { ev.preventDefault(); try { h.scrollIntoView({ block: "start" }); } catch (e) { h.scrollIntoView(); } } }));
          });
          helpBox.appendChild(toc);
        }
        helpBox.appendChild(hd);
      }
      btnHtml.className = "btn small " + (viewMode === "html" ? "primary" : "");
      btnMd.className = "btn small " + (viewMode === "md" ? "primary" : "");
    }

    // operations table
    var opsData = [];
    var searchOps = SB.input("", { placeholder: t("search_operations"), attrs: { "aria-label": t("search_operations") } });
    var opsBox = el("div");
    SB.api("/operations").then(function (r) {
      SB.clear(opsCard); opsCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("operations_summary") }), el("span", { class: "spacer" }), el("span", { class: "muted", id: "ops-count" })]));
      if (r.status !== 200 || !r.data) { opsCard.appendChild(P().notice(SB.jerr(r), "error")); return; }
      opsData = r.data.operations || [];
      var countEl = opsCard.querySelector("#ops-count");
      if (countEl) countEl.textContent = t("operation_count", { n: opsData.length });
      opsCard.appendChild(searchOps); opsCard.appendChild(opsBox);
      var renderOps = function () {
        SB.clear(opsBox);
        var q = searchOps.value.trim().toLowerCase();
        var list = opsData.filter(function (o) { return !q || JSON.stringify(o).toLowerCase().indexOf(q) >= 0; });
        if (countEl) countEl.textContent = q ? t("operation_filtered", { n: list.length, total: opsData.length }) : t("operation_count", { n: opsData.length });
        if (!list.length) { opsBox.appendChild(el("div", { class: "muted pad", text: t("none") })); return; }
        var tb = el("tbody");
        list.forEach(function (o) {
          tb.appendChild(el("tr", {}, [
            el("td", { class: "mono", text: o.name || "" }), el("td", { class: "mono", text: o.method || "" }),
            el("td", { class: "mono", text: o.path || "" }), el("td", { text: o.auth || "" }),
            el("td", { text: o.description || "" })
          ]));
        });
        opsBox.appendChild(el("div", { class: "table-wrap ops-table" }, [el("table", { class: "table" }, [
          el("thead", {}, [el("tr", {}, [el("th", { text: t("operation_name") }), el("th", { text: t("method") }), el("th", { text: t("api_path") }), el("th", { text: t("auth") }), el("th", { text: t("description") })])]),
          tb
        ])]));
      };
      searchOps.addEventListener("input", renderOps); renderOps();
    });
    SB.api("/api/help").then(function (r) {
      SB.clear(curlCard); curlCard.appendChild(el("div", { class: "card-head" }, [el("h2", { text: t("curl_examples") })]));
      if (r.status !== 200 || !r.data) { curlCard.appendChild(P().notice(SB.jerr(r), "error")); return; }
      var ex = r.data.examples || [];
      var preferred = ["status", "command", "wait", "agent_log", "actions", "boards", "tftp_files", "send_file", "log", "config_basic"];
      var chosen = [];
      preferred.forEach(function (n) { var hit = ex.filter(function (x) { return x.title === n; })[0]; if (hit) chosen.push(hit); });
      ex.forEach(function (x) { if (chosen.length < 12 && chosen.indexOf(x) < 0) chosen.push(x); });
      chosen.forEach(function (x) {
        var code = el("code", { class: "copy-code", text: x.curl });
        curlCard.appendChild(el("div", { class: "curl-row" }, [
          el("div", { class: "row" }, [SB.badge(x.title, "info"), el("span", { class: "spacer" }), el("button", { class: "btn small", text: t("copy_curl"), onclick: function () { SB.copyText(x.curl, t("copied")); } })]),
          el("pre", { class: "raw", text: x.curl })
        ]));
      });
    });
    loadHelp();
  }

  // ---------- Router ----------
  function render(root, page) {
    if (P().clearPageTimers) P().clearPageTimers();
    if (page === "config") P().renderConfig(root);
    else if (page === "tftp") P().renderTFTP(root);
    else if (page === "share") P().renderShare(root);
    else if (page === "nfs") P().renderNFS(root);
    else if (page === "tcp-forward") P().renderTCP(root);
    else if (page === "tunnel") P().renderTunnel(root);
    else if (page === "relay") renderRelay(root);
    else if (page === "board-actions") renderActions(root);
    else if (page === "button-script") renderScript(root);
    else if (page === "agent-help") renderHelp(root);
    else SB.App.renderPage();
  }
  Object.assign(SB.Pages, {
    render: render, renderRelay: renderRelay, renderActions: renderActions, renderScript: renderScript, renderHelp: renderHelp,
    makeScriptEditor: makeScriptEditor, PRESETS: PRESETS, testAction: testAction, showActionResult: showActionResult, validateScript: validateScript
  });
})();