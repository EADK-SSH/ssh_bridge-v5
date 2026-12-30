/* SSH Bridge v5 Web UI 核心：i18n、状态、DOM/API/弹窗/主题。纯展示层，不保存业务真相。 */
(function () {
  "use strict";

  var I18N = {
    "zh-CN": {
      loading: "加载中…", refresh: "刷新", save: "保存", cancel: "取消", confirm: "确认", ok: "确认", close: "关闭",
      add: "添加", delete: "删除", edit: "编辑", test: "测试", run: "运行", back: "返回", copy: "复制", copied: "已复制",
      download: "下载", upload: "上传", rename: "重命名", mkdir: "新建目录", md5: "MD5", abspath: "绝对路径",
      enable: "启用", enabled: "已启用", disabled: "已禁用", online: "在线", offline: "离线", ready: "就绪", connecting: "连接中",
      ws_ready: "WS 已连接", ws_closed: "轮询回退", unlock: "解锁", no_lock: "当前无锁", lock_held: "持锁", lock: "Agent 锁",
      error: "错误", success: "成功", saved: "已保存", retry: "重试", cancel_upload: "取消上传", progress: "进度",
      choose_file: "选择文件", total: "总计", yes: "是", no: "否", none: "无", details: "详情", confirm_title: "确认操作",
      nav_dashboard: "控制台", nav_config: "配置中心", nav_help: "Agent 手册", nav_tftp: "TFTP / Share", nav_share: "Share 浏览",
      nav_nfs: "NFS", nav_tcp: "TCP 转发", nav_tunnel: "Tunnel", nav_relay: "继电器", nav_actions: "板卡按钮", nav_script: "按钮脚本",
      pages_menu: "菜单", channels: "通道", lock_panel: "Agent 锁面板", pages: "页面", theme: "主题", language: "语言", fullscreen: "全屏",
      help_toc: "目录",
      cfg_tab_overview: "总览", cfg_tab_default: "基础配置", cfg_tab_boards: "串口通道", cfg_tab_ssh: "SSH Link", cfg_tab_relays: "继电器",
      cfg_tab_network: "网络转发", cfg_tab_files: "文件共享", cfg_tab_access: "Web/Agent", cfg_tab_tunnel: "Tunnel", cfg_tab_ui: "界面偏好",
      cfg_tab_raw: "原始 JSON", cfg_tab_feedback: "反馈", cfg_tab_update: "系统升级", instance: "实例", no_instances: "暂无实例", retry: "重试", invalid_number: "请输入有效数字",
      settings: "设置", current_channel: "当前通道", bound_current: "已绑定", no_channels: "暂无通道", search_channels: "搜索通道…", no_channel: "请选择左侧通道开始",
      add_channel: "添加通道", scan_serial: "串口扫描", lan_scan: "局域网扫描", collapse_side: "折叠侧栏", serial_group: "串口通道",
      ch_menu: "更多操作", ch_open_session: "打开会话", ch_edit_channel: "编辑通道参数…", ch_download_log: "下载通道日志", ch_delete: "删除通道…",
      ch_open_serial: "打开串口", ch_close_serial: "关闭串口",
      side_menu_title: "通道列表", ctx_add_serial: "新增串口通道…", ctx_add_ssh: "新增 SSH Link…", ctx_reload: "刷新页面",
      ctx_refresh_list: "刷新通道列表", ctx_batch_open_serial: "批量：全部打开串口", ctx_batch_close_serial: "批量：全部关闭串口", ctx_reload_config: "重新加载配置…", ctx_global_config: "全局配置…",
      ctx_group_channel: "通道", ctx_group_serial: "串口控制", ctx_group_log: "日志与文件", ctx_group_lock: "Agent 锁", ctx_group_danger: "危险操作", ctx_group_session: "会话与刷新", ctx_group_display: "显示", ctx_group_font: "字号与全屏", ctx_group_send: "发送文件", ctx_group_upload: "上传到共享目录", ctx_group_ssh: "SSH",
      ctx_enable_channel: "启用通道", ctx_disable_channel: "停用通道", ch_enabled_done: "通道已启用", ch_disabled_done: "通道已停用",
      ctx_open_tftp: "打开 TFTP / Share 页", ctx_open_share: "打开 Share 浏览页", ctx_copy_ssh: "复制 SSH 连接命令", ctx_download_raw: "下载原始日志",
      ctx_flip_dtr: "翻转 DTR", ctx_flip_rts: "翻转 RTS", ctx_toggle_ts: "切换时间戳", ctx_toggle_disk: "切换磁盘日志", ctx_local_echo: "本地回显", echo_on: "本地回显已开启", echo_off: "本地回显已关闭", serial_discovered: "发现新串口：{dev}",
      ctx_line_set: "{line} → {state}", ctx_line_high: "高", ctx_line_low: "低", ctx_line_failed: "控制线切换失败",
      ctx_copy_sel: "复制选中内容", ctx_no_sel: "（无选中内容）", ctx_copy_all: "复制全部终端文本", ctx_clear_local: "清屏（只清本地显示）",
      ctx_reconnect_log: "重连并补日志", ctx_reload_full: "重新载入完整历史", ctx_clear_server_item: "软清服务端日志…", ctx_sync_size: "同步当前窗口大小到对端",
      sync_size_shell_only: "仅 shell 状态可同步尺寸（当前探测状态: {state}）", sync_size_linebuf: "当前输入行有未提交内容，请先回车或清空后再同步", sync_size_not_ready: "终端尚未排版完成，请先调整窗口或稍后重试", sync_size_throttle: "3 秒内已同步过，请稍后再试", sync_size_offline: "通道未连接，无法同步尺寸", sync_size_sent: "已同步终端尺寸 · {cols}×{rows}", sync_size_serial_sent: "已发送串口尺寸同步命令 · 80×{rows}",
      ctx_font_up: "放大字号", ctx_font_dn: "缩小字号", ctx_font_reset: "默认字号", ctx_fullscreen_toggle: "全屏切换",
      ctx_find_ellipsis: "查找…", ctx_send_xmodem: "发送文件 · XMODEM…", ctx_send_ymodem: "发送文件 · YMODEM…", ctx_send_kermit: "发送文件 · Kermit…", ctx_send_srec: "发送文件 · S-Record…", ctx_send_zmodem: "发送文件 · ZMODEM…", ctx_send_raw: "发送文件 · 原始字节…",
      ctx_upload_board: "上传到板目录…", ctx_upload_common: "上传到 common 目录…",
      ctx_ssh_disabled: "未启用共享入站 SSH（配置中心 → 入站 SSH）", ctx_ssh_copied: "已复制 SSH 连接命令",
      ctx_edit_undo: "撤销", ctx_edit_cut: "剪切", ctx_edit_copy: "复制", ctx_edit_paste: "粘贴", ctx_edit_select_all: "全选", ctx_edit_clear: "清空",
      ctx_selected_batch_done: "已完成：{n} 个串口", ctx_batch_none: "没有可操作的串口通道",
      ctx_terminal: "会话窗口", ctx_menu_channel: "通道菜单", ctx_file_open: "打开", ctx_file_refresh: "刷新列表", ctx_file_parent: "返回上级",
      reload_confirm: "热重载将重新读取磁盘配置并应用变更，确认继续？", reloading: "正在重新加载配置…", reload_done: "配置已重新加载", reload_failed: "重新加载配置失败",
      ssh_group: "SSH Link", serial: "串口", add_serial: "串口通道", add_ssh: "SSH Link", name: "名称", device: "设备", target: "目标",
      target_host: "目标主机", target_port: "目标端口", username: "用户名", password: "密码", baudrate: "波特率", databits: "数据位",
      parity: "校验", stopbits: "停止位", flowcontrol: "流控", auto_open: "自动打开", created: "已创建", channel_deleted: "通道已删除", confirm_delete_channel: "确认删除通道 {name}？此操作不可恢复。",
      open_serial: "打开串口", close_serial: "关闭串口", reconnect: "重连", config_channel: "通道配置", serial_config: "串口参数配置",
      dtr_initial: "DTR · 打开初值", rts_initial: "RTS · 打开初值", line_runtime: "运行期控制线", line_keep: "保持当前", line_set: "置为有效 (高)", line_clear: "置为无效 (低)",
      apply_lines: "应用控制线", lines_sent: "控制线已更新", lines_need_one: "请至少选择一项控制线（DTR 或 RTS）再应用",
      send_break: "发送 BREAK", send_break_title: "向当前串口发送 BREAK 信号", break_sent: "BREAK 已发送", serial_runtime_help: "控制线可选保持当前、置位或复位（只修改选择的线）；BREAK 立即发送。",
      tool_serial: "串口信号",
      link_config: "SSH Link 配置", timestamp: "时间戳", disk_log: "磁盘日志", encoding: "编码", reload_history: "重载历史",
      full_history: "加载完整历史", clear_view: "清空显示", clear_server: "软清服务端日志", confirm_clear_server: "确认软清服务端日志视图？epoch 将递增，所有终端会重新加载。",
      download_log: "下载日志", download_raw: "下载原始日志", send_file: "发送文件", protocol: "协议", send_keys: "发送按键",
      upload_common: "上传到 common", find: "查找", copy_local: "复制终端文本", font_inc: "增大字号", font_dec: "减小字号",
      display_mode: "显示模式", mode_raw: "原文", mode_ascii: "ASCII", mode_hex: "HEX", mode_mixed: "混合", fullscreen_term: "终端全屏", exit_fullscreen_term: "退出全屏", fullscreen_failed: "当前环境无法进入全屏",
      more: "更多", tool_file: "文件与按键", action_ran: "已执行：{label}", action_queued: "已入队，等待通道连接", action_failed: "执行失败", queued: "已入队", no_changes: "没有可保存的更改", keys_required: "请填写要发送的字符或按键序列", button_id_required: "请填写按钮 ID", baud_invalid: "波特率必须是 50–10000000 之间的整数", nothing_to_copy: "终端暂无内容可复制",
      close_side: "关闭侧栏", open_side: "打开侧栏",
      err_serial_control_failed: "串口控制失败：设备可能不存在或未打开", err_char_keys_required: "请填写要发送的字符或按键序列", err_ip_required: "请输入板卡 IP", err_channel_not_found: "通道不存在", err_relay_disabled: "继电器 {name} 未启用", err_relay_not_found: "继电器 {name} 不存在", device_required: "请填写串口设备路径", host_required: "请填写目标主机", port_invalid: "端口必须在 1–65535 之间",
      stream_hint: "实时流式：按键即发 · Enter 发送回车", stty: "stty sane",
      stty_confirm: "仅当通道处于 shell 状态时发送 stty sane？", status_bar: "通道名 / 类型 / 在线 / 收发 / WS / 编码 / 链路",
      locks_remaining: "剩余", unlock_confirm: "确认释放该 Agent 锁？", unlocked: "已解锁", keys_placeholder: "按键序列，如 <enter><ctrl-c>hello",
      once: "仅发送一次", duration: "持续秒数", interval: "间隔秒数", send: "发送", keys_sent: "按键序列已提交",
      serial_ports_title: "本机串口列表", no_serial_ports: "未发现串口", use_this: "使用", scan_title: "局域网扫描结果", scan_running: "扫描中…",
      serial_state: "状态", serial_state_free: "空闲", serial_state_busy: "已占用", serial_state_unknown: "未知",
      serial_scan_hint: "空闲：当前无人占用；已占用：本实例通道或其他程序正在使用；未知：暂时无法判断", serial_used_by: "正在被本实例通道 {name} 使用，或其他程序占用该端口",
      expand_side: "展开侧栏", help_content: "手册正文", scan_host_ip: "本机 IP", scan_alias: "别名", scan_http_port: "HTTP 端口", scan_discovery: "发现服务", scan_state_running: "运行中", scan_state_stopped: "未运行", scan_state_disabled: "已关闭", scan_error_label: "错误", scan_candidates: "候选板卡", scan_no_candidates: "未发现候选板卡", scan_channels: "通道摘要", scan_capabilities: "能力摘要", scan_copy_addr: "复制地址", scan_add_channel: "添加 SSH 通道", scan_address: "地址", scan_source: "来源", name_required: "请填写名称", scan_raw: "原始 JSON", scan_source_local: "本机", scan_source_discovered: "发现", scan_discoverable: "可发现", scan_buttons: "按钮", scan_udp_ports: "UDP 端口",
      add_channel_hint: "添加后自动写入配置并热应用。", open_serial_done: "已打开串口", close_serial_done: "已关闭串口", reconnect_done: "已触发重连",
      config_saved: "配置已保存", confirm_stop: "确认停止该服务？", confirm_delete_item: "确认删除 {name}？",
      sendfile_progress: "发送进度", sending: "发送中…", send_done: "发送完成", send_failed: "发送失败", protocol_only_raw: "SSH Link 仅支持 raw",
      find_placeholder: "在当前终端中查找", find_no_match: "未找到匹配", find_matches: "匹配 {n} 处", bottom: "回到底部", select_channel_first: "请先选择通道",
      upload_title: "上传文件", upload_done: "上传完成", upload_failed: "上传失败", upload_canceled: "已取消上传", md5_ok: "MD5 校验通过", md5_mismatch: "MD5 不一致",
      basic_config: "基础配置", ui_prefs: "界面偏好", schema_config: "完整 Schema 配置", raw_config: "原始 JSON 配置", feedback: "问题反馈",
      system_update: "系统升级", reload_config: "重新加载配置", macros: "宏（JSON 数组）", density: "密度", nav_open: "导航打开方式",
      compact: "紧凑", comfortable: "舒适", feedback_kind: "类型", feedback_contact: "联系方式（可选）", feedback_text: "反馈内容", submit_feedback: "提交反馈", feedback_required: "请填写反馈内容", feedback_too_long: "反馈内容不能超过 1800 字节（UTF-8，中文约 600 字）", schema_fields_count: "{n} 个字段",
      check_update: "检查更新", force_update: "强制升级", update_channel: "更新通道（可选）", update_force: "强制重新下载安装", update_status: "升级状态",
      config_path: "配置文件路径", work_dir: "工作目录", log_dir: "日志目录", http_port: "HTTP 端口", alias: "别名",
      inbound_ssh: "共享入站 SSH", board_net: "板卡网段", agent_net: "Agent 网段", cidr: "CIDR", host_ip: "本机 IP",
      auto_discover_serial: "自动发现串口", auto_follow_active: "自动跟随活动通道", save_basic: "保存基础配置", save_ui: "保存界面偏好",
      save_schema: "保存本页配置", load_full: "重新读取完整配置", save_full: "保存完整配置",
      cfg_add_relay: "新建继电器实例", cfg_relay_name: "继电器实例名称", cfg_relay_name_help: "仅支持字母、数字、下划线或连字符，最多 48 个字符；保存后可在本页继续配置串口与通道数。", cfg_relay_invalid_name: "名称只能包含字母、数字、下划线或连字符（1–48 个字符）", cfg_relay_created: "继电器实例已创建", cfg_delete_instance: "删除当前实例", cfg_delete_relay_confirm: "确认删除继电器实例 {name}？此操作会立即保存配置。",
      cfg_empty_boards_title: "还没有串口通道", cfg_empty_boards_desc: "串口通道用于通过本机串口连接开发板或串口设备。可以先扫描本机串口，或直接新增一个通道。", cfg_empty_ssh_title: "还没有 SSH Link", cfg_empty_ssh_desc: "SSH Link 通过 SSH 连接远端主机或开发板，在网页中提供与串口一致的会话体验。", cfg_empty_relays_title: "还没有继电器实例", cfg_empty_relays_desc: "继电器实例对应一块串口继电器板，用于开发板复位、上电与 Maskrom 控制。新建后即可在此配置串口、通道数与电平反相。",
      cfg_scan_serial: "扫描本机串口", cfg_add_board: "新增串口通道", cfg_add_ssh: "新增 SSH Link", cfg_manage_page: "管理页面", cfg_discard: "放弃修改", cfg_dirty: "有未保存的修改", cfg_restart_need: "需重启", cfg_secret_empty: "留空表示未设置", cfg_field_restart_tip: "修改后需重启服务生效",
      cfg_raw_info: "高级编辑：直接修改完整 JSON 后保存。密码与令牌默认以 •••••••• 隐藏，避免在屏幕上明文暴露。", cfg_raw_show_secret: "显示敏感值", cfg_raw_format: "格式化 JSON", cfg_raw_masked: "敏感值已隐藏；未修改的隐藏值在保存时会保留原值。", cfg_raw_visible: "正在显示敏感值，请注意屏幕隐私。", cfg_raw_save_hint: "保存前会按配置规则校验；格式错误会在此处提示。",
      cfg_ui_desc: "主题、语言、页面导航方式与快捷宏设置", cfg_ui_theme_help: "主题只切换独立的样式表 CSS，不会修改配置或数据。", cfg_ui_nav_help: "从菜单或链接打开子页面时的默认打开方式。", cfg_macros_example: "示例：[{\"name\":\"查看版本\",\"text\":\"uname -a\\n\"}]", cfg_macros_help_new: "JSON 数组；每项包含 name（最多 64 字）与 text（最多 4096 字）或 keys（最多 256 字）。", cfg_fill_example: "填入示例",
      cfg_feedback_desc: "请说明操作步骤、看到的现象和预期结果，便于快速定位问题。内容上限 1800 字节（约 600 个汉字）。", cfg_feedback_bytes: "{n} / 1800 字节", cfg_feedback_over: "内容超过 1800 字节上限，请精简后再提交", cfg_feedback_contact_ph: "邮箱、微信或其他联系方式（可选）",
      cfg_update_desc: "检查并安装新版本；升级过程不会清除已保存的配置。", cfg_update_channel_help: "留空使用默认发布源；也可以填写发布分支或标签路径。", cfg_update_force_help: "即使已是最新版本也重新下载并安装，通常用于修复安装。", cfg_update_refresh: "刷新状态", cfg_update_phase_idle: "空闲", cfg_update_phase_checking: "检查中", cfg_update_phase_downloading: "下载中", cfg_update_phase_verifying: "校验中", cfg_update_phase_installing: "安装中", cfg_update_phase_done: "完成", cfg_update_phase_latest: "已是最新", cfg_update_phase_error: "失败",
      cfg_overview_desc: "服务运行状态、启停与关键目录", cfg_overview_toggle_on: "启用", cfg_overview_toggle_off: "停用", cfg_overview_info_title: "关键目录", cfg_overview_health_ok: "服务正常", cfg_overview_batch_note: "批量启停逐项应用到各服务配置；Tunnel 仍需在管理页面手动启动/停止。", cfg_overview_no_error: "无错误",
      cfg_manual_input: "手动输入…", cfg_manual_cidr: "手动输入网段…", cfg_auto_select: "自动选择（推荐）", cfg_auto_select_agent: "自动选择（优先探测）", cfg_all_addresses: "全部地址（自动）", cfg_all_addresses_zero: "全部地址（0.0.0.0）", cfg_blank_cidr: "留空（暂不配置）", cfg_blank_cidr_fallback: "留空（沿用板卡网段）", cfg_not_set: "未设置", cfg_select_placeholder: "请选择…",
      tftp_title: "TFTP / Share 管理", tftp_status: "TFTP 状态", tftp_config: "TFTP 配置", tftp_files: "共享文件",
      tftp_running: "运行中", tftp_stopped: "未运行", port: "端口", root: "共享根目录", bind_ip: "监听地址", allow_write: "允许写入",
      create_board_dirs: "自动创建板卡目录", ips: "本机地址", recommended_ip: "推荐 IP", last_xfer: "最近传输", blksize: "块大小", listening: "监听中", ports: "端口数",
      path: "路径", size: "大小", mtime: "修改时间", actions: "操作", parent_dir: "上级目录", upload_chunked: "分片上传", upload_multipart: "表单上传",
      share_title: "Share 浏览", share_upload: "上传到共享目录", preset_tools: "预置工具下载", download_dir_hint: "点击目录进入，点击文件下载。",
      nfs_title: "NFS 管理", nfs_status: "NFS 状态", nfs_config: "NFS 配置", export_alias: "导出别名", uid: "UID", gid: "GID",
      mount_hint: "挂载命令提示", clients: "客户端", exports: "导出地址", restart_count: "重启次数",
      tcp_title: "TCP 转发管理", tcp_status: "转发状态", tcp_config: "转发配置", rules: "转发规则", active_conns: "活动连接",
      listen_count: "监听端口数", listen_ip: "监听地址", port_base: "基端口", target_port: "目标端口", board_cidr: "板卡网段",
      rule_cidr: "规则网段", add_rule: "添加规则", map_lookup: "映射查询", map_ip: "板卡 IP", lookup: "查询", listen_port: "监听端口",
      mapped_target: "目标地址", rule_count: "规则数", start_service: "启用转发", enabled_rules: "启用规则",
      tunnel_title: "Tunnel 管理", tunnel_warning: "公网暴露风险提示：Tunnel 会把本机 HTTP 服务与可选入站 SSH 映射到公网。启用前请确认已在配置中心开启 web.require_token 并设置访问 Token（或为 Tunnel 配置强密码），避免未授权访问。",
      tunnel_manual_note: "Tunnel 仅手动启动，重启后不会自动恢复。", start_tunnel: "启动 Tunnel", stop_tunnel: "停止 Tunnel",
      tunnel_status: "Tunnel 运行状态", tunnel_config: "Tunnel 配置", server_addr: "服务器地址", server_port: "服务器端口", token: "Token",
      dashboard_user: "Dashboard 用户", dashboard_password: "Dashboard 密码", dashboard_port: "Dashboard 端口", exe_path: "客户端路径",
      local_host: "本地映射主机", local_port: "本地映射端口", http_local_port: "本地健康端口", remote_port: "公网 HTTP 端口",
      proxy_name: "代理名", inbound_ssh_port: "入站 SSH 公网端口", map_http: "映射 Manager HTTP", map_inbound_ssh: "映射共享入站 SSH",
      confirm_start_tunnel: "启动 Tunnel 会把本机服务通过公网隧道暴露到外部，确认继续？", confirm_stop_tunnel: "确认停止 Tunnel？",
      tunnel_started: "Tunnel 已启动", tunnel_stopped: "Tunnel 已停止", tunnel_config_saved: "Tunnel 配置已保存",
      tunnel_frp: "FRP 连接", tunnel_url: "公网 HTTP 地址", tunnel_inbound_url: "入站 SSH 公网地址", tunnel_remote_ports: "公网端口（HTTP / 入站 SSH）", tunnel_log: "运行日志",
      relay_title: "继电器管理", relay_list: "继电器列表", relay_add: "添加继电器", relay_edit: "编辑继电器", relay_name: "继电器名称",
      relay_channels: "通道数", io_inverted: "IO 反相", post_write_delay: "写后延时(ms)", invert_delay: "反相 / 延时", duplicate_id: "ID 重复：{id}", invalid_name: "名称不合法", effective_port: "实际端口", actual_baud: "实际波特率",
      relay_port: "串口设备（port）", relay_linux_port: "Linux 端口", relay_windows_port: "Windows 端口", relay_test: "动作按钮测试",
      relay_test_choose: "选择通道并测试该通道已绑定的继电器按钮", select_channel: "选择通道", no_relay_actions: "该通道暂无继电器按钮",
      relay_test_note: "直接测试（不保存配置，使用当前已保存的继电器参数）", test_channel: "测试通道号",
      relay_channel_range: "通道号必须在 1–{n} 之间", relay_test_ok: "继电器 {name} · 通道 {ch} · {mode} 已输出",
      polarity_inverted: "脉冲极性反相", mode: "模式", mode_pulse: "脉冲", mode_on: "闭合保持", mode_off: "断开保持", hold_seconds: "保持秒数",
      relay_wiring_note: "外部接线语义由用户配置：工具只输出 A0 触点帧，不假设 ON=上电或 pulse=复位。接电源端时 on/off 为上下电；接 RESET 按键时 pulse 为按一下复位；MASKROM 常见序列：MASKROM 按键 on 保持 → RESET 通道 pulse → MASKROM 按键 off。",
      actions_title: "板卡按钮管理", channel_actions: "通道按钮", add_button: "添加按钮", edit_button: "编辑按钮", preset: "快捷预设",
      preset_filled: "已填入预设，请测试后勾选使能再保存", button_id: "按钮 ID", button_label: "显示名", backend: "后端",
      backend_commands: "commands（命令）", backend_relay: "relay（继电器）", backend_script: "script（脚本）", commands_lines: "命令列表（每行一条）",
      run_mode: "执行方式", run_channel: "channel（同步入队）", run_host: "host（本机任务）", delay_ms: "命令间隔(ms)", stop_on_error: "失败停止",
      up: "上移", down: "下移", test_result: "执行结果", no_buttons: "暂无按钮，使用下方按钮或快捷预设添加。", button_saved: "按钮配置已保存",
      script_title: "按钮脚本编辑", script_editor: "脚本编辑器", script_id: "脚本按钮", script_new: "新建脚本按钮", script_lua_hint: "Lua 脚本首行必须为 --lua 或 #!lua；否则按行式 DSL 执行。",
      script_too_long: "脚本长度不能超过 32KiB", script_required: "请填写脚本", script_mode_lua: "Lua", script_mode_dsl: "DSL",
      script_save_test: "保存并测试", script_saved: "脚本已保存", line_numbers: "行号", insert_preset: "插入预设模板", docs: "按钮脚本文档",
      preset_login: "login 登录", preset_enter_uboot: "enter_uboot 进 U-Boot", preset_upgrade: "upgrade 升级", preset_enter_upgrade_mode: "enter_upgrade_mode 进升级模式",
      help_title: "Agent 手册", help_markdown: "Markdown 原文", help_rendered: "渲染 HTML", help_context: "通道上下文", all_channels: "全部通道",
      operations_summary: "全部操作摘要", operation_count: "共 {n} 条操作", operation_filtered: "匹配 {n} / {total} 条", curl_examples: "常用 curl 示例", copy_curl: "复制 curl",
      search_operations: "搜索操作…", operation_name: "操作", method: "方法", api_path: "路径", auth: "鉴权", description: "说明",
      form_has_errors: "请修正表单中的错误", request_failed: "请求失败", global_error: "全局错误", show: "显示", hide: "隐藏",
      confirm_delete_rule: "确认删除该规则？", confirm_delete_relay: "确认删除继电器 {name}？", confirm_delete_button: "确认删除按钮 {id}？",
      apply_rules: "保存转发配置", tunnel_no_auto: "Tunnel 不自动启动", logs_raw: "原始日志", logs_view: "视图日志",
      board_dirs_common: "common", no_files: "目录为空", file_name: "名称", type: "类型", directory: "目录", file: "文件",
      drop_hint: "可将一个或多个文件直接拖拽到此区域上传到当前目录", items_count: "共 {n} 项", complex_edit_raw: "复杂结构请在下方“原始 JSON 配置”中编辑",
      service_overview: "服务总览与批量启停", product: "产品", version: "版本", expired: "已过期", running: "运行中", stopped: "已停止",
      toggle_enable: "切换启停", confirm_stop_service: "确认停止服务 {name}？", service: "服务", status: "状态",
      batch_enable: "全部启用", batch_disable: "全部停用", batch_partial: "部分失败：", confirm_batch_disable: "确认停用全部服务（TFTP / NFS / TCP 转发 / Tunnel）？",
      batch_note: "批量启停逐个调用对应 config 接口；Tunnel 仍需手动启动/停止，enable 仅代表配置意愿。",
      confirm_start_update: "确认开始检查并执行系统升级？升级期间请勿关闭服务。", confirm_force_update: "确认强制重新下载并安装升级包？",
      upload_hint_choose: "请选择文件", modal_loading: "处理中…", legacy: "旧兼容",
      legacy_notice: "检测到旧 actions/relay_actions（兼容只读，执行时优先于 buttons）；新按钮请使用上方统一 buttons 列表。",
      token_prompt: "需要访问令牌 (web.token)", expire_banner: "当前版本（{version}）已超过 {days} 天有效期，业务 API 已停用。请前往配置中心的“系统升级”自助升级，或访问 {releases} 手动下载完整安装包。",
      log_epoch_reset: "日志游标已重置，正在重载当前视图…", paste_multi_confirm: "检测到多行粘贴，确认发送？({n} chars)",
      clipboard_denied: "无法读取剪贴板，请使用 Ctrl+Shift+V / 右键粘贴", clipboard_unsupported: "浏览器不支持读取剪贴板，请使用粘贴快捷键",
      link_use_reconnect: "SSH Link 使用重连接口", keep_password_placeholder: "留空保持不变", keep_password_help: "留空不改动已保存密码",
      serial_device_placeholder: "/dev/ttyUSB0 或 COM3", serial_device_help: "串口设备路径", keys_help: "支持 <enter> <ctrl-c> <up> <tab> <esc> 等 token",
      custom_option: "自定义…", custom_baud: "自定义波特率", manual_device: "手动输入设备路径…", current_value_tag: "当前配置", port_loading: "读取串口中…", port_none: "未发现可用串口，请选择“手动输入设备路径…”", port_optional: "留空（不设置）", port_fallback: "留空（回退 port）", serial_kind_onboard: "板载串口 {n}", serial_kind_usb: "USB 转串口 {n}", serial_kind_acm: "USB 虚拟串口 {n}", serial_kind_pts: "伪终端 PTY {n}", serial_kind_console: "控制台串口 {n}", serial_kind_com: "Windows 串口 {n}",
      parity_none: "无校验", parity_even: "偶校验", parity_odd: "奇校验", parity_mark: "Mark 校验", parity_space: "Space 校验",
      flow_none: "无流控", flow_rtscts: "RTS/CTS 硬件流控", flow_xonxoff: "软件 XON/XOFF",
      stop_1: "1 位", stop_1_5: "1.5 位", stop_2: "2 位", bits_n: "{n} 位",
      nav_same: "当前窗口", nav_blank: "新标签页", nav_browser: "浏览器窗口",
      auto_bottom_idle_seconds: "终端空闲自动回底", auto_bottom_idle_off: "关闭", auto_bottom_idle_15s: "15 秒", auto_bottom_idle_30s: "30 秒", auto_bottom_idle_1m: "1 分钟", auto_bottom_idle_2m: "2 分钟", auto_bottom_idle_5m: "5 分钟",
      log_highlight: "错误/警告日志高亮", log_highlight_help: "开启后，输出中包含 error/fail 的整行标红，包含 warning 的整行标黄；仅影响网页终端显示，不改原始日志", cfg_hl_on: "开启", cfg_hl_off: "关闭",
      no_relays: "未配置继电器，请先到“继电器”页添加",
      paste: "粘贴", stty_shell_only_title: "仅 shell 状态可用（当前探测状态: {state}）", stty_shell_only: "仅 shell 状态可发送 stty sane",
      tool_channel: "通道", tool_log: "日志", tool_view: "视图", term_wrap_title: "终端（流式输入）：键盘按键即时发送，Enter 发送回车",
      cmd_empty: "命令不能为空", cmd_locked: "通道被 Agent 锁占用：{sid}，剩余 {ms}",
      search_fields: "搜索字段…", json_syntax_error: "JSON 语法错误: {err}", macros_help: "JSON 数组", macros_invalid_json: "宏配置不是合法 JSON，需要数组格式",
      feedback_kind_msg: "消息", feedback_kind_advice: "建议", feedback_kind_bug: "问题", feedback_kind_feature: "功能",
      update_phase: "阶段", update_current_version: "当前版本", update_latest_version: "线上版本", update_notes: "更新说明",
      lua_header_required: "Lua 脚本首行必须为 --lua 或 #!lua", menu: "菜单", main_nav: "主导航", conn_status: "连接状态",
      sidebar: "侧栏", close_modal: "关闭", quick_controls: "快捷开关", processing: "处理中…", upload_files_count: "共 {n} 个文件",
      side_sub_add: "新增通道…", side_sub_batch: "批量操作…", ctx_sub_channel: "通道状态…", ctx_sub_serial: "串口控制…", ctx_sub_log: "日志与文件…",
      ctx_sub_more: "锁与危险操作…", ctx_sub_display: "显示与字号…", ctx_sub_logs: "日志与缓存…", ctx_sub_send: "发送与上传…", ctx_sub_session: "会话与通道…",
      settings_title: "主页设置与配置", settings_hint: "常用操作在顶栏直接可用；完整参数、运行控制与锁信息在这里展开配置。",
      settings_serial_section: "串口参数", settings_link_section: "SSH Link 参数", settings_runtime_section: "运行期控制线", settings_lock_section: "Agent 锁与通道",
      settings_open_modal: "完整配置弹窗…", settings_summary_prefix: "当前通道设置", settings_refresh_status: "刷新状态", settings_save_apply: "保存并应用", settings_no_channel: "请选择左侧通道后配置",
      settings_expand: "展开配置", settings_collapse: "收起配置",
      pause_agent: "暂停 Agent", pause_agent_countdown: "暂停 Agent {s}s",
      pause_agent_title: "暂停 Agent 工作：倒计时内 Agent 指令不会下发到板卡，再次点击重新计时",
      agent_paused_toast: "已暂停 Agent，{s} 秒后自动恢复；再次点击可重新计时"
    },
    "zh-TW": {
      "loading": "載入中…", "refresh": "重新整理", "save": "儲存", "cancel": "取消", "confirm": "確認", "ok": "確認", "close": "關閉", "add": "新增", "delete": "刪除", "edit": "編輯", "test": "測試",
      "run": "執行", "back": "返回", "copy": "複製", "copied": "已複製", "download": "下載", "upload": "上傳", "rename": "重新命名", "mkdir": "新建目錄", "md5": "MD5", "abspath": "絕對路徑",
      "enable": "啟用", "enabled": "已啟用", "disabled": "已停用", "online": "線上", "offline": "離線", "ready": "就緒", "connecting": "連線中", "ws_ready": "WS 已連線", "ws_closed": "輪詢回退",
      "unlock": "解鎖", "no_lock": "當前無鎖", "lock_held": "持鎖", "lock": "Agent 鎖", "error": "錯誤", "success": "成功", "saved": "已儲存", "retry": "重試", "cancel_upload": "取消上傳",
      "progress": "進度", "choose_file": "選擇檔案", "total": "總計", "yes": "是", "no": "否", "none": "無", "details": "詳情", "confirm_title": "確認操作", "nav_dashboard": "控制台",
      "nav_config": "配置中心", "nav_help": "Agent 手冊", "nav_tftp": "TFTP / Share", "nav_share": "Share 瀏覽", "nav_nfs": "NFS", "nav_tcp": "TCP 轉發", "nav_tunnel": "Tunnel",
      "nav_relay": "繼電器", "nav_actions": "板卡按鈕", "nav_script": "按鈕指令碼", "pages_menu": "選單", "channels": "通道", "lock_panel": "Agent 鎖面板", "pages": "頁面", "theme": "主題",
      "language": "語言", "fullscreen": "全屏", "help_toc": "目錄", "cfg_tab_overview": "總覽", "cfg_tab_default": "基礎配置", "cfg_tab_boards": "序列埠通道", "cfg_tab_ssh": "SSH Link",
      "cfg_tab_relays": "繼電器", "cfg_tab_network": "網路轉發", "cfg_tab_files": "檔案共享", "cfg_tab_access": "Web/Agent", "cfg_tab_tunnel": "Tunnel", "cfg_tab_ui": "介面偏好",
      "cfg_tab_raw": "原始 JSON", "cfg_tab_feedback": "反饋", "cfg_tab_update": "系統升級", "instance": "例項", "no_instances": "暫無例項", "invalid_number": "請輸入有效數字", "settings": "設定",
      "current_channel": "當前通道", "bound_current": "已繫結", "no_channels": "暫無通道", "search_channels": "搜尋通道…", "no_channel": "請選擇左側通道開始", "add_channel": "新增通道",
      "scan_serial": "序列埠掃描", "lan_scan": "區域網掃描", "collapse_side": "摺疊側欄", "serial_group": "序列埠通道", "ch_menu": "更多操作", "ch_open_session": "開啟會話", "ch_edit_channel": "編輯通道引數…",
      "ch_download_log": "下載通道日誌", "ch_delete": "刪除通道…", "ch_open_serial": "開啟序列埠", "ch_close_serial": "關閉序列埠", "side_menu_title": "通道列表", "ctx_add_serial": "新增序列埠通道…",
      "ctx_add_ssh": "新增 SSH Link…", "ctx_reload": "重新整理頁面", "ctx_refresh_list": "重新整理通道列表", "ctx_batch_open_serial": "批次：全部開啟序列埠", "ctx_batch_close_serial": "批次：全部關閉序列埠",
      "ctx_reload_config": "重新載入配置…", "ctx_global_config": "全域性配置…", "ctx_group_channel": "通道", "ctx_group_serial": "序列埠控制", "ctx_group_log": "日誌與檔案", "ctx_group_lock": "Agent 鎖",
      "ctx_group_danger": "危險操作", "ctx_group_session": "會話與重新整理", "ctx_group_display": "顯示", "ctx_group_font": "字號與全屏", "ctx_group_send": "傳送檔案",
      "ctx_group_upload": "上傳到共享目錄", "ctx_group_ssh": "SSH", "ctx_enable_channel": "啟用通道", "ctx_disable_channel": "停用通道", "ch_enabled_done": "通道已啟用", "ch_disabled_done": "通道已停用",
      "ctx_open_tftp": "開啟 TFTP / Share 頁", "ctx_open_share": "開啟 Share 瀏覽頁", "ctx_copy_ssh": "複製 SSH 連線命令", "ctx_download_raw": "下載原始日誌", "ctx_flip_dtr": "翻轉 DTR",
      "ctx_flip_rts": "翻轉 RTS", "ctx_toggle_ts": "切換時間戳", "ctx_toggle_disk": "切換磁碟日誌", "ctx_local_echo": "本地回顯", "echo_on": "本地回顯已開啟", "echo_off": "本地回顯已關閉",
      "serial_discovered": "發現新序列埠：{dev}", "ctx_line_set": "{line} → {state}", "ctx_line_high": "高", "ctx_line_low": "低", "ctx_line_failed": "控制線切換失敗", "ctx_copy_sel": "複製選中內容",
      "ctx_no_sel": "（無選中內容）", "ctx_copy_all": "複製全部終端文本", "ctx_clear_local": "清屏（只清本地顯示）", "ctx_reconnect_log": "重連並補日誌", "ctx_reload_full": "重新載入完整歷史",
      "ctx_clear_server_item": "軟清服務端日誌…", "ctx_sync_size": "同步目前視窗大小到對端",
      "sync_size_shell_only": "僅 shell 狀態可同步尺寸（目前探測狀態: {state}）", "sync_size_linebuf": "目前輸入行有未提交內容，請先按 Enter 或清空後再同步", "sync_size_not_ready": "終端尚未排版完成，請先調整視窗或稍後重試", "sync_size_throttle": "3 秒內已同步過，請稍後再試", "sync_size_offline": "通道未連線，無法同步尺寸", "sync_size_sent": "已同步終端尺寸 · {cols}×{rows}", "sync_size_serial_sent": "已傳送序列埠尺寸同步命令 · 80×{rows}", "ctx_font_up": "放大字號", "ctx_font_dn": "縮小字號", "ctx_font_reset": "預設字號", "ctx_fullscreen_toggle": "全屏切換",
      "ctx_find_ellipsis": "查詢…", "ctx_send_xmodem": "傳送檔案 · XMODEM…", "ctx_send_ymodem": "傳送檔案 · YMODEM…", "ctx_send_kermit": "傳送檔案 · Kermit…",
      "ctx_send_srec": "傳送檔案 · S-Record…", "ctx_send_zmodem": "傳送檔案 · ZMODEM…", "ctx_send_raw": "傳送檔案 · 原始位元組…", "ctx_upload_board": "上傳到板目錄…",
      "ctx_upload_common": "上傳到 common 目錄…", "ctx_ssh_disabled": "未啟用共享入站 SSH（配置中心 → 入站 SSH）", "ctx_ssh_copied": "已複製 SSH 連線命令", "ctx_edit_undo": "撤銷", "ctx_edit_cut": "剪下",
      "ctx_edit_copy": "複製", "ctx_edit_paste": "貼上", "ctx_edit_select_all": "全選", "ctx_edit_clear": "清空", "ctx_selected_batch_done": "已完成：{n} 個序列埠",
      "ctx_batch_none": "沒有可操作的序列埠通道", "ctx_terminal": "會話視窗", "ctx_menu_channel": "通道選單", "ctx_file_open": "開啟", "ctx_file_refresh": "重新整理列表", "ctx_file_parent": "返回上級",
      "reload_confirm": "熱過載將重新讀取磁碟配置並應用變更，確認繼續？", "reloading": "正在重新載入配置…", "reload_done": "配置已重新載入", "reload_failed": "重新載入配置失敗", "ssh_group": "SSH Link", "serial": "序列埠",
      "add_serial": "序列埠通道", "add_ssh": "SSH Link", "name": "名稱", "device": "裝置", "target": "目標", "target_host": "目標主機", "target_port": "目標埠", "username": "使用者名稱",
      "password": "密碼", "baudrate": "波特率", "databits": "資料位", "parity": "校驗", "stopbits": "停止位", "flowcontrol": "流控", "auto_open": "自動開啟", "created": "已建立",
      "channel_deleted": "通道已刪除", "confirm_delete_channel": "確認刪除通道 {name}？此操作不可恢復。", "open_serial": "開啟序列埠", "close_serial": "關閉序列埠", "reconnect": "重連", "config_channel": "通道配置",
      "serial_config": "序列埠引數配置", "dtr_initial": "DTR · 開啟初值", "rts_initial": "RTS · 開啟初值", "line_runtime": "執行期控制線", "line_keep": "保持當前", "line_set": "置為有效 (高)",
      "line_clear": "置為無效 (低)", "apply_lines": "應用控制線", "lines_sent": "控制線已更新", "lines_need_one": "請至少選擇一項控制線（DTR 或 RTS）再應用", "send_break": "傳送 BREAK",
      "send_break_title": "向當前序列埠傳送 BREAK 訊號", "break_sent": "BREAK 已傳送", "serial_runtime_help": "控制線可選保持當前、置位或復位（只修改選擇的線）；BREAK 立即傳送。", "tool_serial": "序列埠訊號",
      "link_config": "SSH Link 配置", "timestamp": "時間戳", "disk_log": "磁碟日誌", "encoding": "編碼", "reload_history": "過載歷史", "full_history": "載入完整歷史", "clear_view": "清空顯示",
      "clear_server": "軟清服務端日誌", "confirm_clear_server": "確認軟清服務端日誌檢視？epoch 將遞增，所有終端會重新載入。", "download_log": "下載日誌", "download_raw": "下載原始日誌", "send_file": "傳送檔案",
      "protocol": "協議", "send_keys": "傳送按鍵", "upload_common": "上傳到 common", "find": "查詢", "copy_local": "複製終端文本", "font_inc": "增大字號", "font_dec": "減小字號", "display_mode": "顯示模式",
      "mode_raw": "原文", "mode_ascii": "ASCII", "mode_hex": "HEX", "mode_mixed": "混合", "fullscreen_term": "終端全屏", "exit_fullscreen_term": "退出全屏", "fullscreen_failed": "當前環境無法進入全屏",
      "more": "更多", "tool_file": "檔案與按鍵", "action_ran": "已執行：{label}", "action_queued": "已入隊，等待通道連線", "action_failed": "執行失敗", "queued": "已入隊", "no_changes": "沒有可儲存的更改",
      "keys_required": "請填寫要傳送的字元或按鍵序列", "button_id_required": "請填寫按鈕 ID", "baud_invalid": "波特率必須是 50–10000000 之間的整數", "nothing_to_copy": "終端暫無內容可複製", "close_side": "關閉側欄",
      "open_side": "開啟側欄", "err_serial_control_failed": "序列埠控制失敗：裝置可能不存在或未開啟", "err_char_keys_required": "請填寫要傳送的字元或按鍵序列", "err_ip_required": "請輸入板卡 IP",
      "err_channel_not_found": "通道不存在", "err_relay_disabled": "繼電器 {name} 未啟用", "err_relay_not_found": "繼電器 {name} 不存在", "device_required": "請填寫序列埠裝置路徑",
      "host_required": "請填寫目標主機", "port_invalid": "埠必須在 1–65535 之間", "stream_hint": "即時流式：按鍵即發 · Enter 傳送回車", "stty": "stty sane", "stty_confirm": "僅當通道處於 shell 狀態時傳送 stty sane？",
      "status_bar": "通道名 / 型別 / 線上 / 收發 / WS / 編碼 / 鏈路", "locks_remaining": "剩餘", "unlock_confirm": "確認釋放該 Agent 鎖？", "unlocked": "已解鎖",
      "keys_placeholder": "按鍵序列，如 <enter><ctrl-c>hello", "once": "僅傳送一次", "duration": "持續秒數", "interval": "間隔秒數", "send": "傳送", "keys_sent": "按鍵序列已提交",
      "serial_ports_title": "本機序列埠列表", "no_serial_ports": "未發現序列埠", "use_this": "使用", "scan_title": "區域網掃描結果", "scan_running": "掃描中…",
      "serial_state": "狀態", "serial_state_free": "空閒", "serial_state_busy": "已佔用", "serial_state_unknown": "未知",
      "serial_scan_hint": "空閒：目前無人佔用；已佔用：本例項通道或其他程式正在使用；未知：暫時無法判斷", "serial_used_by": "正在被本例項通道 {name} 使用，或其他程式佔用該埠", "expand_side": "展開側欄",
      "help_content": "手冊正文", "scan_host_ip": "本機 IP", "scan_alias": "別名", "scan_http_port": "HTTP 埠", "scan_discovery": "發現服務", "scan_state_running": "執行中",
      "scan_state_stopped": "未執行", "scan_state_disabled": "已關閉", "scan_error_label": "錯誤", "scan_candidates": "候選板卡", "scan_no_candidates": "未發現候選板卡", "scan_channels": "通道摘要",
      "scan_capabilities": "能力摘要", "scan_copy_addr": "複製地址", "scan_add_channel": "新增 SSH 通道", "scan_address": "地址", "scan_source": "來源", "name_required": "請填寫名稱",
      "scan_raw": "原始 JSON", "scan_source_local": "本機", "scan_source_discovered": "發現", "scan_discoverable": "可發現", "scan_buttons": "按鈕", "scan_udp_ports": "UDP 埠",
      "add_channel_hint": "新增後自動寫入配置並熱應用。", "open_serial_done": "已開啟序列埠", "close_serial_done": "已關閉序列埠", "reconnect_done": "已觸發重連", "config_saved": "配置已儲存",
      "confirm_stop": "確認停止該服務？", "confirm_delete_item": "確認刪除 {name}？", "sendfile_progress": "傳送進度", "sending": "傳送中…", "send_done": "傳送完成", "send_failed": "傳送失敗",
      "protocol_only_raw": "SSH Link 僅支援 raw", "find_placeholder": "在當前終端中查詢", "find_no_match": "未找到匹配", "find_matches": "匹配 {n} 處", "bottom": "回到底部",
      "select_channel_first": "請先選擇通道", "upload_title": "上傳檔案", "upload_done": "上傳完成", "upload_failed": "上傳失敗", "upload_canceled": "已取消上傳", "md5_ok": "MD5 校驗通過",
      "md5_mismatch": "MD5 不一致", "basic_config": "基礎配置", "ui_prefs": "介面偏好", "schema_config": "完整 Schema 配置", "raw_config": "原始 JSON 配置", "feedback": "問題反饋",
      "system_update": "系統升級", "reload_config": "重新載入配置", "macros": "宏（JSON 陣列）", "density": "密度", "nav_open": "導航開啟方式", "compact": "緊湊", "comfortable": "舒適",
      "feedback_kind": "型別", "feedback_contact": "聯絡方式（可選）", "feedback_text": "反饋內容", "submit_feedback": "提交反饋", "feedback_required": "請填寫反饋內容",
      "feedback_too_long": "反饋內容不能超過 1800 位元組（UTF-8，中文約 600 字）", "schema_fields_count": "{n} 個欄位", "check_update": "檢查更新", "force_update": "強制升級", "update_channel": "更新通道（可選）",
      "update_force": "強制重新下載安裝", "update_status": "升級狀態", "config_path": "配置檔案路徑", "work_dir": "工作目錄", "log_dir": "日誌目錄", "http_port": "HTTP 埠", "alias": "別名",
      "inbound_ssh": "共享入站 SSH", "board_net": "板卡網段", "agent_net": "Agent 網段", "cidr": "CIDR", "host_ip": "本機 IP", "auto_discover_serial": "自動發現序列埠",
      "auto_follow_active": "自動跟隨活動通道", "save_basic": "儲存基礎配置", "save_ui": "儲存介面偏好", "save_schema": "儲存本頁配置", "load_full": "重新讀取完整配置", "save_full": "儲存完整配置",
      "cfg_add_relay": "新建繼電器例項", "cfg_relay_name": "繼電器例項名稱", "cfg_relay_name_help": "僅支援字母、數字、下劃線或連字元，最多 48 個字元；儲存後可在本頁繼續配置序列埠與通道數。",
      "cfg_relay_invalid_name": "名稱只能包含字母、數字、下劃線或連字元（1–48 個字元）", "cfg_relay_created": "繼電器例項已建立", "cfg_delete_instance": "刪除當前例項",
      "cfg_delete_relay_confirm": "確認刪除繼電器例項 {name}？此操作會立即儲存配置。", "cfg_empty_boards_title": "還沒有序列埠通道", "cfg_empty_boards_desc": "序列埠通道用於通過本機序列埠連線開發板或序列埠裝置。可以先掃描本機序列埠，或直接新增一個通道。",
      "cfg_empty_ssh_title": "還沒有 SSH Link", "cfg_empty_ssh_desc": "SSH Link 通過 SSH 連線遠端主機或開發板，在網頁中提供與序列埠一致的會話體驗。", "cfg_empty_relays_title": "還沒有繼電器例項",
      "cfg_empty_relays_desc": "繼電器例項對應一塊序列埠繼電器板，用於開發板復位、上電與 Maskrom 控制。新建後即可在此配置序列埠、通道數與電平反相。", "cfg_scan_serial": "掃描本機序列埠", "cfg_add_board": "新增序列埠通道",
      "cfg_add_ssh": "新增 SSH Link", "cfg_manage_page": "管理頁面", "cfg_discard": "放棄修改", "cfg_dirty": "有未儲存的修改", "cfg_restart_need": "需重啟", "cfg_secret_empty": "留空表示未設定",
      "cfg_field_restart_tip": "修改後需重啟服務生效", "cfg_raw_info": "高階編輯：直接修改完整 JSON 後儲存。密碼與令牌預設以 •••••••• 隱藏，避免在螢幕上明文暴露。", "cfg_raw_show_secret": "顯示敏感值", "cfg_raw_format": "格式化 JSON",
      "cfg_raw_masked": "敏感值已隱藏；未修改的隱藏值在儲存時會保留原值。", "cfg_raw_visible": "正在顯示敏感值，請注意螢幕隱私。", "cfg_raw_save_hint": "儲存前會按配置規則校驗；格式錯誤會在此處提示。", "cfg_ui_desc": "主題、語言、頁面導航方式與快捷宏設定",
      "cfg_ui_theme_help": "主題只切換獨立的樣式表 CSS，不會修改配置或資料。", "cfg_ui_nav_help": "從選單或連結開啟子頁面時的預設開啟方式。", "cfg_macros_example": "示例：[{\"name\":\"檢視版本\",\"text\":\"uname -a\\n\"}]",
      "cfg_macros_help_new": "JSON 陣列；每項包含 name（最多 64 字）與 text（最多 4096 字）或 keys（最多 256 字）。", "cfg_fill_example": "填入示例",
      "cfg_feedback_desc": "請說明操作步驟、看到的現象和預期結果，便於快速定位問題。內容上限 1800 位元組（約 600 個漢字）。", "cfg_feedback_bytes": "{n} / 1800 位元組", "cfg_feedback_over": "內容超過 1800 位元組上限，請精簡後再提交",
      "cfg_feedback_contact_ph": "郵箱、微信或其他聯絡方式（可選）", "cfg_update_desc": "檢查並安裝新版本；升級過程不會清除已儲存的配置。", "cfg_update_channel_help": "留空使用預設釋出源；也可以填寫釋出分支或標籤路徑。",
      "cfg_update_force_help": "即使已是最新版本也重新下載並安裝，通常用於修復安裝。", "cfg_update_refresh": "重新整理狀態", "cfg_update_phase_idle": "空閒", "cfg_update_phase_checking": "檢查中",
      "cfg_update_phase_downloading": "下載中", "cfg_update_phase_verifying": "校驗中", "cfg_update_phase_installing": "安裝中", "cfg_update_phase_done": "完成",
      "cfg_update_phase_latest": "已是最新", "cfg_update_phase_error": "失敗", "cfg_overview_desc": "服務執行狀態、啟停與關鍵目錄", "cfg_overview_toggle_on": "啟用", "cfg_overview_toggle_off": "停用",
      "cfg_overview_info_title": "關鍵目錄", "cfg_overview_health_ok": "服務正常", "cfg_overview_batch_note": "批次啟停逐項應用到各服務配置；Tunnel 仍需在管理頁面手動啟動/停止。", "cfg_overview_no_error": "無錯誤",
      "cfg_manual_input": "手動輸入…", "cfg_manual_cidr": "手動輸入網段…", "cfg_auto_select": "自動選擇（推薦）", "cfg_auto_select_agent": "自動選擇（優先探測）", "cfg_all_addresses": "全部地址（自動）",
      "cfg_all_addresses_zero": "全部地址（0.0.0.0）", "cfg_blank_cidr": "留空（暫不配置）", "cfg_blank_cidr_fallback": "留空（沿用板卡網段）", "cfg_not_set": "未設定", "cfg_select_placeholder": "請選擇…",
      "tftp_title": "TFTP / Share 管理", "tftp_status": "TFTP 狀態", "tftp_config": "TFTP 配置", "tftp_files": "共享檔案", "tftp_running": "執行中", "tftp_stopped": "未執行", "port": "埠",
      "root": "共享根目錄", "bind_ip": "監聽地址", "allow_write": "允許寫入", "create_board_dirs": "自動建立板卡目錄", "ips": "本機地址", "recommended_ip": "推薦 IP", "last_xfer": "最近傳輸", "blksize": "塊大小",
      "listening": "監聽中", "ports": "埠數", "path": "路徑", "size": "大小", "mtime": "修改時間", "actions": "操作", "parent_dir": "上級目錄", "upload_chunked": "分片上傳", "upload_multipart": "表單上傳",
      "share_title": "Share 瀏覽", "share_upload": "上傳到共享目錄", "preset_tools": "預置工具下載", "download_dir_hint": "點選目錄進入，點選檔案下載。", "nfs_title": "NFS 管理", "nfs_status": "NFS 狀態",
      "nfs_config": "NFS 配置", "export_alias": "匯出別名", "uid": "UID", "gid": "GID", "mount_hint": "掛載命令提示", "clients": "客戶端", "exports": "匯出地址", "restart_count": "重啟次數",
      "tcp_title": "TCP 轉發管理", "tcp_status": "轉發狀態", "tcp_config": "轉發配置", "rules": "轉發規則", "active_conns": "活動連線", "listen_count": "監聽埠數", "listen_ip": "監聽地址", "port_base": "基埠",
      "board_cidr": "板卡網段", "rule_cidr": "規則網段", "add_rule": "新增規則", "map_lookup": "對映查詢", "map_ip": "板卡 IP", "lookup": "查詢", "listen_port": "監聽埠", "mapped_target": "目標地址",
      "rule_count": "規則數", "start_service": "啟用轉發", "enabled_rules": "啟用規則", "tunnel_title": "Tunnel 管理",
      "tunnel_warning": "公網暴露風險提示：Tunnel 會把本機 HTTP 服務與可選入站 SSH 對映到公網。啟用前請確認已在配置中心開啟 web.require_token 並設定訪問 Token（或為 Tunnel 配置強密碼），避免未授權訪問。",
      "tunnel_manual_note": "Tunnel 僅手動啟動，重啟後不會自動恢復。", "start_tunnel": "啟動 Tunnel", "stop_tunnel": "停止 Tunnel", "tunnel_status": "Tunnel 執行狀態", "tunnel_config": "Tunnel 配置",
      "server_addr": "伺服器地址", "server_port": "伺服器埠", "token": "Token", "dashboard_user": "Dashboard 使用者", "dashboard_password": "Dashboard 密碼", "dashboard_port": "Dashboard 埠",
      "exe_path": "客戶端路徑", "local_host": "本地對映主機", "local_port": "本地對映埠", "http_local_port": "本地健康埠", "remote_port": "公網 HTTP 埠", "proxy_name": "代理名",
      "inbound_ssh_port": "入站 SSH 公網埠", "map_http": "對映 Manager HTTP", "map_inbound_ssh": "對映共享入站 SSH", "confirm_start_tunnel": "啟動 Tunnel 會把本機服務通過公網隧道暴露到外部，確認繼續？",
      "confirm_stop_tunnel": "確認停止 Tunnel？", "tunnel_started": "Tunnel 已啟動", "tunnel_stopped": "Tunnel 已停止", "tunnel_config_saved": "Tunnel 配置已儲存", "tunnel_frp": "FRP 連線",
      "tunnel_url": "公網 HTTP 地址", "tunnel_inbound_url": "入站 SSH 公網地址", "tunnel_remote_ports": "公網埠（HTTP / 入站 SSH）", "tunnel_log": "執行日誌", "relay_title": "繼電器管理",
      "relay_list": "繼電器列表", "relay_add": "新增繼電器", "relay_edit": "編輯繼電器", "relay_name": "繼電器名稱", "relay_channels": "通道數", "io_inverted": "IO 反相", "post_write_delay": "寫後延時(ms)",
      "invert_delay": "反相 / 延時", "duplicate_id": "ID 重複：{id}", "invalid_name": "名稱不合法", "effective_port": "實際埠", "actual_baud": "實際波特率", "relay_port": "序列埠裝置（port）",
      "relay_linux_port": "Linux 埠", "relay_windows_port": "Windows 埠", "relay_test": "動作按鈕測試", "relay_test_choose": "選擇通道並測試該通道已繫結的繼電器按鈕", "select_channel": "選擇通道",
      "no_relay_actions": "該通道暫無繼電器按鈕", "relay_test_note": "直接測試（不儲存配置，使用當前已儲存的繼電器引數）", "test_channel": "測試通道號", "relay_channel_range": "通道號必須在 1–{n} 之間",
      "relay_test_ok": "繼電器 {name} · 通道 {ch} · {mode} 已輸出", "polarity_inverted": "脈衝極性反相", "mode": "模式", "mode_pulse": "脈衝", "mode_on": "閉合保持", "mode_off": "斷開保持",
      "hold_seconds": "保持秒數",
      "relay_wiring_note": "外部接線語義由使用者配置：工具只輸出 A0 觸點幀，不假設 ON=上電或 pulse=復位。接電源端時 on/off 為上下電；接 RESET 按鍵時 pulse 為按一下復位；MASKROM 常見序列：MASKROM 按鍵 on 保持 → RESET 通道 pulse → MASKROM 按鍵 off。",
      "actions_title": "板卡按鈕管理", "channel_actions": "通道按鈕", "add_button": "新增按鈕", "edit_button": "編輯按鈕", "preset": "快捷預設", "preset_filled": "已填入預設，請測試後勾選使能再儲存",
      "button_id": "按鈕 ID", "button_label": "顯示名", "backend": "後端", "backend_commands": "commands（命令）", "backend_relay": "relay（繼電器）", "backend_script": "script（指令碼）",
      "commands_lines": "命令列表（每行一條）", "run_mode": "執行方式", "run_channel": "channel（同步入隊）", "run_host": "host（本機任務）", "delay_ms": "命令間隔(ms)", "stop_on_error": "失敗停止", "up": "上移",
      "down": "下移", "test_result": "執行結果", "no_buttons": "暫無按鈕，使用下方按鈕或快捷預設新增。", "button_saved": "按鈕配置已儲存", "script_title": "按鈕指令碼編輯", "script_editor": "指令碼編輯器",
      "script_id": "指令碼按鈕", "script_new": "新建指令碼按鈕", "script_lua_hint": "Lua 指令碼首行必須為 --lua 或 #!lua；否則按行式 DSL 執行。", "script_too_long": "指令碼長度不能超過 32KiB",
      "script_required": "請填寫指令碼", "script_mode_lua": "Lua", "script_mode_dsl": "DSL", "script_save_test": "儲存並測試", "script_saved": "指令碼已儲存", "line_numbers": "行號",
      "insert_preset": "插入預設模板", "docs": "按鈕指令碼文件", "preset_login": "login 登入", "preset_enter_uboot": "enter_uboot 進 U-Boot", "preset_upgrade": "upgrade 升級",
      "preset_enter_upgrade_mode": "enter_upgrade_mode 進升級模式", "help_title": "Agent 手冊", "help_markdown": "Markdown 原文", "help_rendered": "渲染 HTML", "help_context": "通道上下文",
      "all_channels": "全部通道", "operations_summary": "全部操作摘要", "operation_count": "共 {n} 條操作", "operation_filtered": "匹配 {n} / {total} 條", "curl_examples": "常用 curl 示例",
      "copy_curl": "複製 curl", "search_operations": "搜尋操作…", "operation_name": "操作", "method": "方法", "api_path": "路徑", "auth": "鑑權", "description": "說明",
      "form_has_errors": "請修正表單中的錯誤", "request_failed": "請求失敗", "global_error": "全域性錯誤", "show": "顯示", "hide": "隱藏", "confirm_delete_rule": "確認刪除該規則？",
      "confirm_delete_relay": "確認刪除繼電器 {name}？", "confirm_delete_button": "確認刪除按鈕 {id}？", "apply_rules": "儲存轉發配置", "tunnel_no_auto": "Tunnel 不自動啟動", "logs_raw": "原始日誌",
      "logs_view": "檢視日誌", "board_dirs_common": "common", "no_files": "目錄為空", "file_name": "名稱", "type": "型別", "directory": "目錄", "file": "檔案",
      "drop_hint": "可將一個或多個檔案直接拖拽到此區域上傳到當前目錄", "items_count": "共 {n} 項", "complex_edit_raw": "複雜結構請在下方“原始 JSON 配置”中編輯", "service_overview": "服務總覽與批次啟停", "product": "產品",
      "version": "版本", "expired": "已過期", "running": "執行中", "stopped": "已停止", "toggle_enable": "切換啟停", "confirm_stop_service": "確認停止服務 {name}？", "service": "服務", "status": "狀態",
      "batch_enable": "全部啟用", "batch_disable": "全部停用", "batch_partial": "部分失敗：", "confirm_batch_disable": "確認停用全部服務（TFTP / NFS / TCP 轉發 / Tunnel）？",
      "batch_note": "批次啟停逐個呼叫對應 config 介面；Tunnel 仍需手動啟動/停止，enable 僅代表配置意願。", "confirm_start_update": "確認開始檢查並執行系統升級？升級期間請勿關閉服務。", "confirm_force_update": "確認強制重新下載並安裝升級包？",
      "upload_hint_choose": "請選擇檔案", "modal_loading": "處理中…", "legacy": "舊相容", "legacy_notice": "檢測到舊 actions/relay_actions（相容只讀，執行時優先於 buttons）；新按鈕請使用上方統一 buttons 列表。",
      "token_prompt": "需要訪問令牌 (web.token)", "expire_banner": "當前版本（{version}）已超過 {days} 天有效期，業務 API 已停用。請前往配置中心的“系統升級”自助升級，或訪問 {releases} 手動下載完整安裝包。",
      "log_epoch_reset": "日誌游標已重置，正在過載當前檢視…", "paste_multi_confirm": "檢測到多行貼上，確認傳送？({n} chars)", "clipboard_denied": "無法讀取剪貼簿，請使用 Ctrl+Shift+V / 右鍵貼上",
      "clipboard_unsupported": "瀏覽器不支援讀取剪貼簿，請使用貼上快捷鍵", "link_use_reconnect": "SSH Link 使用重連線口", "keep_password_placeholder": "留空保持不變", "keep_password_help": "留空不改動已儲存密碼",
      "serial_device_placeholder": "/dev/ttyUSB0 或 COM3", "serial_device_help": "序列埠裝置路徑", "keys_help": "支援 <enter> <ctrl-c> <up> <tab> <esc> 等 token", "custom_option": "自定義…",
      "custom_baud": "自定義波特率", "manual_device": "手動輸入裝置路徑…", "current_value_tag": "當前配置", "port_loading": "讀取序列埠中…", "port_none": "未發現可用序列埠，請選擇“手動輸入裝置路徑…”",
      "port_optional": "留空（不設定）", "port_fallback": "留空（回退 port）", "serial_kind_onboard": "板載序列埠 {n}", "serial_kind_usb": "USB 轉序列埠 {n}", "serial_kind_acm": "USB 虛擬序列埠 {n}",
      "serial_kind_pts": "偽終端 PTY {n}", "serial_kind_console": "控制台序列埠 {n}", "serial_kind_com": "Windows 序列埠 {n}", "parity_none": "無校驗", "parity_even": "偶校驗", "parity_odd": "奇校驗",
      "parity_mark": "Mark 校驗", "parity_space": "Space 校驗", "flow_none": "無流控", "flow_rtscts": "RTS/CTS 硬體流控", "flow_xonxoff": "軟體 XON/XOFF", "stop_1": "1 位", "stop_1_5": "1.5 位",
      "stop_2": "2 位", "bits_n": "{n} 位", "nav_same": "當前視窗", "nav_blank": "新標籤頁", "nav_browser": "瀏覽器視窗", "auto_bottom_idle_seconds": "終端閒置自動回底", "auto_bottom_idle_off": "關閉", "auto_bottom_idle_15s": "15 秒", "auto_bottom_idle_30s": "30 秒", "auto_bottom_idle_1m": "1 分鐘", "auto_bottom_idle_2m": "2 分鐘", "auto_bottom_idle_5m": "5 分鐘", "log_highlight": "錯誤/警告日誌高亮", "log_highlight_help": "開啟後，輸出中包含 error/fail 的整行標紅，包含 warning 的整行標黃；僅影響網頁終端顯示，不改原始日誌", "cfg_hl_on": "開啟", "cfg_hl_off": "關閉", "no_relays": "未配置繼電器，請先到“繼電器”頁新增", "paste": "貼上",
      "stty_shell_only_title": "僅 shell 狀態可用（當前探測狀態: {state}）", "stty_shell_only": "僅 shell 狀態可傳送 stty sane", "tool_channel": "通道", "tool_log": "日誌", "tool_view": "檢視",
      "term_wrap_title": "終端（流式輸入）：鍵盤按鍵即時傳送，Enter 傳送回車", "cmd_empty": "命令不能為空", "cmd_locked": "通道被 Agent 鎖佔用：{sid}，剩餘 {ms}", "search_fields": "搜尋欄位…",
      "json_syntax_error": "JSON 語法錯誤: {err}", "macros_help": "JSON 陣列", "macros_invalid_json": "宏配置不是合法 JSON，需要陣列格式", "feedback_kind_msg": "訊息", "feedback_kind_advice": "建議",
      "feedback_kind_bug": "問題", "feedback_kind_feature": "功能", "update_phase": "階段", "update_current_version": "當前版本", "update_latest_version": "線上版本", "update_notes": "更新說明",
      "lua_header_required": "Lua 指令碼首行必須為 --lua 或 #!lua", "menu": "選單", "main_nav": "主導航", "conn_status": "連線狀態", "sidebar": "側欄", "close_modal": "關閉", "quick_controls": "快捷開關",
      "processing": "處理中…", "upload_files_count": "共 {n} 個檔案", "side_sub_add": "新增通道…", "side_sub_batch": "批次操作…", "ctx_sub_channel": "通道狀態…", "ctx_sub_serial": "序列埠控制…",
      "ctx_sub_log": "日誌與檔案…", "ctx_sub_more": "鎖與危險操作…", "ctx_sub_display": "顯示與字號…", "ctx_sub_logs": "日誌與快取…", "ctx_sub_send": "傳送與上傳…", "ctx_sub_session": "會話與通道…",
      "settings_title": "主頁設定與配置", "settings_hint": "常用操作在頂欄直接可用；完整引數、執行控制與鎖資訊在這裡展開配置。", "settings_serial_section": "序列埠引數", "settings_link_section": "SSH Link 引數",
      "settings_runtime_section": "執行期控制線", "settings_lock_section": "Agent 鎖與通道", "settings_open_modal": "完整配置彈窗…", "settings_summary_prefix": "當前通道設定",
      "settings_refresh_status": "重新整理狀態", "settings_save_apply": "儲存並應用", "settings_no_channel": "請選擇左側通道後配置", "settings_expand": "展開配置", "settings_collapse": "收起配置",
      "pause_agent": "暫停 Agent", "pause_agent_countdown": "暫停 Agent {s}s",
      "pause_agent_title": "暫停 Agent 工作：倒數期間 Agent 指令不會下發到板卡，再次點擊重新計時",
      "agent_paused_toast": "已暫停 Agent，{s} 秒後自動恢復；再次點擊可重新計時"
    },
    "en": {
      loading: "Loading…", refresh: "Refresh", save: "Save", cancel: "Cancel", confirm: "Confirm", ok: "OK", close: "Close",
      add: "Add", delete: "Delete", edit: "Edit", test: "Test", run: "Run", back: "Back", copy: "Copy", copied: "Copied",
      download: "Download", upload: "Upload", rename: "Rename", mkdir: "New folder", md5: "MD5", abspath: "Abspath",
      enable: "Enabled", enabled: "Enabled", disabled: "Disabled", online: "Online", offline: "Offline", ready: "Ready", connecting: "Connecting",
      ws_ready: "WS connected", ws_closed: "Polling fallback", unlock: "Unlock", no_lock: "No locks", lock_held: "Locked", lock: "Agent lock",
      error: "Error", success: "Success", saved: "Saved", retry: "Retry", cancel_upload: "Cancel upload", progress: "Progress",
      choose_file: "Choose file", total: "Total", yes: "Yes", no: "No", none: "None", details: "Details", confirm_title: "Confirm",
      nav_dashboard: "Dashboard", nav_config: "Config", nav_help: "Agent Help", nav_tftp: "TFTP / Share", nav_share: "Share Browser",
      nav_nfs: "NFS", nav_tcp: "TCP Forward", nav_tunnel: "Tunnel", nav_relay: "Relays", nav_actions: "Board Actions", nav_script: "Button Scripts",
      pages_menu: "Menu", channels: "Channels", lock_panel: "Agent Locks", pages: "Pages", theme: "Theme", language: "Language", fullscreen: "Fullscreen",
      help_toc: "Contents",
      cfg_tab_overview: "Overview", cfg_tab_default: "Basic", cfg_tab_boards: "Serial", cfg_tab_ssh: "SSH Link", cfg_tab_relays: "Relays",
      cfg_tab_network: "Network", cfg_tab_files: "File Sharing", cfg_tab_access: "Web/Agent", cfg_tab_tunnel: "Tunnel", cfg_tab_ui: "UI Prefs",
      cfg_tab_raw: "Raw JSON", cfg_tab_feedback: "Feedback", cfg_tab_update: "System Update", instance: "Instance", no_instances: "No instances", retry: "Retry", invalid_number: "Enter a valid number",
      settings: "Settings", current_channel: "Current channel", bound_current: "Bound", no_channels: "No channels", search_channels: "Search channels…", no_channel: "Select a channel to start",
      add_channel: "Add channel", scan_serial: "Scan serial", lan_scan: "LAN scan", collapse_side: "Collapse sidebar", serial_group: "Serial channels",
      ch_menu: "More actions", ch_open_session: "Open session", ch_edit_channel: "Edit channel settings…", ch_download_log: "Download channel log", ch_delete: "Delete channel…",
      ch_open_serial: "Open serial", ch_close_serial: "Close serial",
      side_menu_title: "Channel list", ctx_add_serial: "Add serial channel…", ctx_add_ssh: "Add SSH Link…", ctx_reload: "Refresh page",
      ctx_refresh_list: "Refresh channel list", ctx_batch_open_serial: "Batch: open all serials", ctx_batch_close_serial: "Batch: close all serials", ctx_reload_config: "Reload config…", ctx_global_config: "Global config…",
      ctx_group_channel: "Channel", ctx_group_serial: "Serial control", ctx_group_log: "Logs & files", ctx_group_lock: "Agent lock", ctx_group_danger: "Danger zone", ctx_group_session: "Session & refresh", ctx_group_display: "Display", ctx_group_font: "Font & fullscreen", ctx_group_send: "Send file", ctx_group_upload: "Upload to share", ctx_group_ssh: "SSH",
      ctx_enable_channel: "Enable channel", ctx_disable_channel: "Disable channel", ch_enabled_done: "Channel enabled", ch_disabled_done: "Channel disabled",
      ctx_open_tftp: "Open TFTP / Share page", ctx_open_share: "Open Share browser page", ctx_copy_ssh: "Copy SSH connection command", ctx_download_raw: "Download raw log",
      ctx_flip_dtr: "Toggle DTR", ctx_flip_rts: "Toggle RTS", ctx_toggle_ts: "Toggle timestamp", ctx_toggle_disk: "Toggle disk log", ctx_local_echo: "Local echo", echo_on: "Local echo on", echo_off: "Local echo off", serial_discovered: "New serial port: {dev}",
      ctx_line_set: "{line} → {state}", ctx_line_high: "High", ctx_line_low: "Low", ctx_line_failed: "Failed to toggle control line",
      ctx_copy_sel: "Copy selection", ctx_no_sel: "(No selection)", ctx_copy_all: "Copy all terminal text", ctx_clear_local: "Clear view (local only)",
      ctx_reconnect_log: "Reconnect and reload log", ctx_reload_full: "Reload full history", ctx_clear_server_item: "Clear server log view…", ctx_sync_size: "Sync current window size to peer",
      sync_size_shell_only: "Size sync is only allowed in shell state (current probe state: {state})", sync_size_linebuf: "There is unsubmitted input on the current line; press Enter or clear it before syncing", sync_size_not_ready: "Terminal is not laid out yet; resize the window or retry later", sync_size_throttle: "Already synced within 3 seconds; please retry later", sync_size_offline: "Channel is offline; cannot sync size", sync_size_sent: "Terminal size synced · {cols}×{rows}", sync_size_serial_sent: "Serial size sync command sent · 80×{rows}",
      ctx_font_up: "Increase font", ctx_font_dn: "Decrease font", ctx_font_reset: "Default font size", ctx_fullscreen_toggle: "Toggle fullscreen",
      ctx_find_ellipsis: "Find…", ctx_send_xmodem: "Send file · XMODEM…", ctx_send_ymodem: "Send file · YMODEM…", ctx_send_kermit: "Send file · Kermit…", ctx_send_srec: "Send file · S-Record…", ctx_send_zmodem: "Send file · ZMODEM…", ctx_send_raw: "Send file · Raw bytes…",
      ctx_upload_board: "Upload to board folder…", ctx_upload_common: "Upload to common folder…",
      ctx_ssh_disabled: "Shared inbound SSH is not enabled (Config Center → Inbound SSH)", ctx_ssh_copied: "SSH command copied",
      ctx_edit_undo: "Undo", ctx_edit_cut: "Cut", ctx_edit_copy: "Copy", ctx_edit_paste: "Paste", ctx_edit_select_all: "Select all", ctx_edit_clear: "Clear",
      ctx_selected_batch_done: "Done: {n} serial channel(s)", ctx_batch_none: "No serial channels to act on",
      ctx_terminal: "Session window", ctx_menu_channel: "Channel menu", ctx_file_open: "Open", ctx_file_refresh: "Refresh list", ctx_file_parent: "Go to parent",
      reload_confirm: "Hot reload will re-read the disk config and apply changes. Continue?", reloading: "Reloading config…", reload_done: "Config reloaded", reload_failed: "Failed to reload config",
      ssh_group: "SSH Link", serial: "Serial", add_serial: "Serial channel", add_ssh: "SSH Link", name: "Name", device: "Device", target: "Target",
      target_host: "Target host", target_port: "Target port", username: "Username", password: "Password", baudrate: "Baudrate", databits: "Data bits",
      parity: "Parity", stopbits: "Stop bits", flowcontrol: "Flow control", auto_open: "Auto open", created: "Created", channel_deleted: "Channel deleted", confirm_delete_channel: "Delete channel {name}? This cannot be undone.",
      open_serial: "Open serial", close_serial: "Close serial", reconnect: "Reconnect", config_channel: "Channel config", serial_config: "Serial parameters",
      dtr_initial: "DTR · initial value", rts_initial: "RTS · initial value", line_runtime: "runtime control line", line_keep: "Keep current", line_set: "Set active (high)", line_clear: "Set inactive (low)",
      apply_lines: "Apply control lines", lines_sent: "Control lines updated", lines_need_one: "Choose at least one control line (DTR or RTS) to apply",
      send_break: "Send BREAK", send_break_title: "Send BREAK on the current serial port", break_sent: "BREAK sent", serial_runtime_help: "Keep, set, or clear a line (only chosen lines change); BREAK is sent immediately.",
      tool_serial: "Serial signals",
      link_config: "SSH Link settings", timestamp: "Timestamp", disk_log: "Disk log", encoding: "Encoding", reload_history: "Reload history",
      full_history: "Load full history", clear_view: "Clear view", clear_server: "Clear server view", confirm_clear_server: "Clear the server log view? Epoch increments and all terminals reload.",
      download_log: "Download log", download_raw: "Download raw log", send_file: "Send file", protocol: "Protocol", send_keys: "Send keys",
      upload_common: "Upload to common", find: "Find", copy_local: "Copy terminal text", font_inc: "Increase font", font_dec: "Decrease font",
      display_mode: "Display mode", mode_raw: "Raw", mode_ascii: "ASCII", mode_hex: "HEX", mode_mixed: "Mixed", fullscreen_term: "Terminal fullscreen", exit_fullscreen_term: "Exit fullscreen", fullscreen_failed: "Fullscreen is not available in this environment",
      more: "More", tool_file: "File & keys", action_ran: "Executed: {label}", action_queued: "Queued until channel connects", action_failed: "Action failed", queued: "Queued", no_changes: "No changes to save", keys_required: "Enter characters or key tokens to send", button_id_required: "Button ID is required", baud_invalid: "Baud rate must be an integer between 50 and 10000000", nothing_to_copy: "Nothing to copy from terminal",
      close_side: "Close sidebar", open_side: "Open sidebar",
      err_serial_control_failed: "Serial control failed: device may be missing or not open", err_char_keys_required: "char/keys is required", err_ip_required: "Enter a board IP", err_channel_not_found: "Channel not found", err_relay_disabled: "Relay {name} is disabled", err_relay_not_found: "Relay {name} not found", device_required: "Serial device path is required", host_required: "Target host is required", port_invalid: "Port must be between 1 and 65535",
      stream_hint: "Live stream: each key sent instantly · Enter sends CR", stty: "stty sane",
      stty_confirm: "Send stty sane only in shell state?", status_bar: "Channel / Type / Online / RX-TX / WS / Encoding / Link",
      locks_remaining: "remaining", unlock_confirm: "Release this Agent lock?", unlocked: "Unlocked", keys_placeholder: "Key tokens, e.g. <enter><ctrl-c>hello",
      once: "Once", duration: "Duration (s)", interval: "Interval (s)", send: "Send", keys_sent: "Key sequence submitted",
      serial_ports_title: "Local serial ports", no_serial_ports: "No serial ports found", use_this: "Use", scan_title: "LAN scan result", scan_running: "Scanning…",
      serial_state: "State", serial_state_free: "Free", serial_state_busy: "In use", serial_state_unknown: "Unknown",
      serial_scan_hint: "Free: not in use; In use: held by a channel of this instance or another program; Unknown: cannot determine now", serial_used_by: "Held by channel {name} of this instance, or occupied by another program",
      expand_side: "Expand sidebar", help_content: "Help content", scan_host_ip: "Host IP", scan_alias: "Alias", scan_http_port: "HTTP port", scan_discovery: "Discovery service", scan_state_running: "Running", scan_state_stopped: "Not running", scan_state_disabled: "Disabled", scan_error_label: "Error", scan_candidates: "Candidate boards", scan_no_candidates: "No candidate boards found", scan_channels: "Channel summary", scan_capabilities: "Capabilities", scan_copy_addr: "Copy address", scan_add_channel: "Add SSH channel", scan_address: "Address", scan_source: "Source", name_required: "Name is required", scan_raw: "Raw JSON", scan_source_local: "Local", scan_source_discovered: "Discovered", scan_discoverable: "Discoverable", scan_buttons: "Buttons", scan_udp_ports: "UDP port",
      add_channel_hint: "Saved to config and hot-applied immediately.", open_serial_done: "Serial opened", close_serial_done: "Serial closed", reconnect_done: "Reconnect triggered",
      config_saved: "Config saved", confirm_stop: "Stop this service?", confirm_delete_item: "Delete {name}?",
      sendfile_progress: "Transfer progress", sending: "Sending…", send_done: "Sent", send_failed: "Send failed", protocol_only_raw: "SSH Link supports raw only",
      find_placeholder: "Find in terminal", find_no_match: "No match", find_matches: "{n} matches", bottom: "Back to bottom", select_channel_first: "Select a channel first",
      upload_title: "Upload file", upload_done: "Upload complete", upload_failed: "Upload failed", upload_canceled: "Upload canceled", md5_ok: "MD5 verified", md5_mismatch: "MD5 mismatch",
      basic_config: "Basic config", ui_prefs: "UI preferences", schema_config: "Full schema config", raw_config: "Raw JSON config", feedback: "Feedback",
      system_update: "System update", reload_config: "Reload config", macros: "Macros (JSON array)", density: "Density", nav_open: "Navigation open mode",
      compact: "Compact", comfortable: "Comfortable", feedback_kind: "Kind", feedback_contact: "Contact (optional)", feedback_text: "Feedback", submit_feedback: "Submit feedback", feedback_required: "Please enter feedback", feedback_too_long: "Feedback must be 1800 bytes or fewer (UTF-8)", schema_fields_count: "{n} fields",
      check_update: "Check update", force_update: "Force update", update_channel: "Update channel (optional)", update_force: "Force re-download/install", update_status: "Update status",
      config_path: "Config file", work_dir: "Work dir", log_dir: "Log dir", http_port: "HTTP port", alias: "Alias",
      inbound_ssh: "Inbound SSH", board_net: "Board network", agent_net: "Agent network", cidr: "CIDR", host_ip: "Host IP",
      auto_discover_serial: "Auto discover serial", auto_follow_active: "Auto follow active", save_basic: "Save basic config", save_ui: "Save UI preferences",
      save_schema: "Save this tab", load_full: "Reload full config", save_full: "Save full config",
      cfg_add_relay: "New relay instance", cfg_relay_name: "Relay instance name", cfg_relay_name_help: "Letters, digits, underscore or hyphen only, up to 48 characters. After creating, configure serial port and channels on this page.", cfg_relay_invalid_name: "Use 1–48 letters, digits, underscores or hyphens", cfg_relay_created: "Relay instance created", cfg_delete_instance: "Delete instance", cfg_delete_relay_confirm: "Delete relay instance {name}? This immediately saves the config.",
      cfg_empty_boards_title: "No serial channels yet", cfg_empty_boards_desc: "Serial channels connect boards or serial devices through this computer. Scan local serial ports or add a channel directly.", cfg_empty_ssh_title: "No SSH Links yet", cfg_empty_ssh_desc: "An SSH Link connects a remote host or board over SSH and provides the same session experience as a serial channel.", cfg_empty_relays_title: "No relay instances yet", cfg_empty_relays_desc: "A relay instance represents a serial relay board for reset, power and Maskrom control. Create one to configure its serial port, channel count and polarity.",
      cfg_scan_serial: "Scan local serial ports", cfg_add_board: "Add serial channel", cfg_add_ssh: "Add SSH Link", cfg_manage_page: "Manage page", cfg_discard: "Discard changes", cfg_dirty: "Unsaved changes", cfg_restart_need: "Restart", cfg_secret_empty: "Leave empty if not set", cfg_field_restart_tip: "Takes effect after service restart",
      cfg_raw_info: "Advanced editor: edit the full JSON and save. Passwords and tokens are hidden as •••••••• by default to avoid exposing secrets on screen.", cfg_raw_show_secret: "Show secrets", cfg_raw_format: "Format JSON", cfg_raw_masked: "Secrets are hidden; untouched hidden values keep their original value when saving.", cfg_raw_visible: "Secrets are visible — watch your screen privacy.", cfg_raw_save_hint: "The config is validated before saving; JSON syntax errors are reported here.",
      cfg_ui_desc: "Theme, language, navigation behavior and quick macros", cfg_ui_theme_help: "A theme only switches its own CSS stylesheet; it never changes configuration or data.", cfg_ui_nav_help: "Default mode when opening sub-pages from menus or links.", cfg_macros_example: "Example: [{\"name\":\"Show kernel\",\"text\":\"uname -a\\n\"}]", cfg_macros_help_new: "JSON array; each item has name (max 64 chars) and either text (max 4096 chars) or keys (max 256 chars).", cfg_fill_example: "Fill example",
      cfg_feedback_desc: "Describe the steps, what you saw and what you expected. Limit: 1800 bytes (UTF-8).", cfg_feedback_bytes: "{n} / 1800 bytes", cfg_feedback_over: "Content exceeds the 1800-byte limit; please shorten it", cfg_feedback_contact_ph: "Email, WeChat or other contact (optional)",
      cfg_update_desc: "Check for and install a newer version; saved configuration is preserved during updates.", cfg_update_channel_help: "Leave empty for the default release source; or enter a release branch/tag path.", cfg_update_force_help: "Re-download and reinstall even if already up to date; useful for repairing an installation.", cfg_update_refresh: "Refresh status", cfg_update_phase_idle: "Idle", cfg_update_phase_checking: "Checking", cfg_update_phase_downloading: "Downloading", cfg_update_phase_verifying: "Verifying", cfg_update_phase_installing: "Installing", cfg_update_phase_done: "Done", cfg_update_phase_latest: "Up to date", cfg_update_phase_error: "Failed",
      cfg_overview_desc: "Service status, quick enable/disable and key directories", cfg_overview_toggle_on: "Enable", cfg_overview_toggle_off: "Disable", cfg_overview_info_title: "Key directories", cfg_overview_health_ok: "Healthy", cfg_overview_batch_note: "Batch actions apply to each service config; Tunnel still needs to be started/stopped manually on its page.", cfg_overview_no_error: "No errors",
      cfg_manual_input: "Enter manually…", cfg_manual_cidr: "Enter CIDR manually…", cfg_auto_select: "Auto select (recommended)", cfg_auto_select_agent: "Auto select (prefer probe)", cfg_all_addresses: "All addresses (auto)", cfg_all_addresses_zero: "All addresses (0.0.0.0)", cfg_blank_cidr: "Leave empty (not configured)", cfg_blank_cidr_fallback: "Leave empty (use board network)", cfg_not_set: "Not set", cfg_select_placeholder: "Select…",
      tftp_title: "TFTP / Share management", tftp_status: "TFTP status", tftp_config: "TFTP config", tftp_files: "Shared files",
      tftp_running: "Running", tftp_stopped: "Stopped", port: "Port", root: "Share root", bind_ip: "Bind IP", allow_write: "Allow write",
      create_board_dirs: "Create board dirs", ips: "Local addresses", recommended_ip: "Recommended IP", last_xfer: "Last transfer", blksize: "Block size", listening: "Listening", ports: "Ports",
      path: "Path", size: "Size", mtime: "Modified", actions: "Actions", parent_dir: "Parent folder", upload_chunked: "Chunked upload", upload_multipart: "Multipart upload",
      share_title: "Share browser", share_upload: "Upload to share", preset_tools: "Preset tools", download_dir_hint: "Click a folder to enter, click a file to download.",
      nfs_title: "NFS management", nfs_status: "NFS status", nfs_config: "NFS config", export_alias: "Export alias", uid: "UID", gid: "GID",
      mount_hint: "Mount command", clients: "Clients", exports: "Export", restart_count: "Restarts",
      tcp_title: "TCP forward management", tcp_status: "Forward status", tcp_config: "Forward config", rules: "Rules", active_conns: "Active connections",
      listen_count: "Listening ports", listen_ip: "Listen IP", port_base: "Port base", target_port: "Target port", board_cidr: "Board CIDR",
      rule_cidr: "Rule CIDR", add_rule: "Add rule", map_lookup: "Map lookup", map_ip: "Board IP", lookup: "Lookup", listen_port: "Listen port",
      mapped_target: "Target", rule_count: "Rules", start_service: "Enable forward", enabled_rules: "Enabled rules",
      tunnel_title: "Tunnel management", tunnel_warning: "Exposure warning: Tunnel exposes the local HTTP service and optional inbound SSH to the public internet. Enable web.require_token with an access token (or set a strong Tunnel password) before enabling.",
      tunnel_manual_note: "Tunnel starts manually only and is never auto-restored after restart.", start_tunnel: "Start Tunnel", stop_tunnel: "Stop Tunnel",
      tunnel_status: "Tunnel status", tunnel_config: "Tunnel config", server_addr: "Server address", server_port: "Server port", token: "Token",
      dashboard_user: "Dashboard user", dashboard_password: "Dashboard password", dashboard_port: "Dashboard port", exe_path: "Client path",
      local_host: "Local host", local_port: "Local port", http_local_port: "Local health port", remote_port: "Public HTTP port",
      proxy_name: "Proxy name", inbound_ssh_port: "Inbound SSH public port", map_http: "Map Manager HTTP", map_inbound_ssh: "Map inbound SSH",
      confirm_start_tunnel: "Starting Tunnel exposes local services to the internet. Continue?", confirm_stop_tunnel: "Stop Tunnel?",
      tunnel_started: "Tunnel started", tunnel_stopped: "Tunnel stopped", tunnel_config_saved: "Tunnel config saved",
      tunnel_frp: "FRP link", tunnel_url: "Public HTTP URL", tunnel_inbound_url: "Inbound SSH public URL", tunnel_remote_ports: "Public ports (HTTP / inbound SSH)", tunnel_log: "Runtime log",
      relay_title: "Relay management", relay_list: "Relays", relay_add: "Add relay", relay_edit: "Edit relay", relay_name: "Relay name",
      relay_channels: "Channels", io_inverted: "IO inverted", post_write_delay: "Post-write delay (ms)", invert_delay: "Inverted / delay", duplicate_id: "Duplicate ID: {id}", invalid_name: "Invalid name", effective_port: "Effective port", actual_baud: "Actual baudrate",
      relay_port: "Serial device (port)", relay_linux_port: "Linux port", relay_windows_port: "Windows port", relay_test: "Action button test",
      relay_test_choose: "Select a channel and test relay buttons bound to it", select_channel: "Select channel", no_relay_actions: "No relay buttons on this channel",
      relay_test_note: "Direct test (does not save; uses the currently saved relay settings)", test_channel: "Test channel",
      relay_channel_range: "Channel must be between 1 and {n}", relay_test_ok: "Relay {name} · channel {ch} · {mode} output",
      polarity_inverted: "Pulse polarity inverted", mode: "Mode", mode_pulse: "Pulse", mode_on: "Hold on", mode_off: "Hold off", hold_seconds: "Hold seconds",
      relay_wiring_note: "External wiring semantics are user-defined: the tool only outputs A0 contact frames and never assumes ON=power or pulse=reset. With power wiring on/off switches power; with RESET wiring pulse presses/releases once; MASKROM example: hold MASKROM button on → pulse RESET → MASKROM off.",
      actions_title: "Board actions", channel_actions: "Channel actions", add_button: "Add button", edit_button: "Edit button", preset: "Presets",
      preset_filled: "Preset filled in. Test it, then tick enable before saving.", button_id: "Button ID", button_label: "Label", backend: "Backend",
      backend_commands: "commands", backend_relay: "relay", backend_script: "script", commands_lines: "Commands (one per line)",
      run_mode: "Run mode", run_channel: "channel (enqueue)", run_host: "host (local task)", delay_ms: "Delay (ms)", stop_on_error: "Stop on error",
      up: "Up", down: "Down", test_result: "Result", no_buttons: "No buttons yet. Add one below or use a preset.", button_saved: "Button config saved",
      script_title: "Button script editor", script_editor: "Script editor", script_id: "Script button", script_new: "New script button", script_lua_hint: "Lua scripts must start with --lua or #!lua on line 1; otherwise line DSL is used.",
      script_too_long: "Script must be ≤ 32KiB", script_required: "Script is required", script_mode_lua: "Lua", script_mode_dsl: "DSL",
      script_save_test: "Save and test", script_saved: "Script saved", line_numbers: "Line numbers", insert_preset: "Insert preset", docs: "Button script docs",
      preset_login: "login", preset_enter_uboot: "enter_uboot", preset_upgrade: "upgrade", preset_enter_upgrade_mode: "enter_upgrade_mode",
      help_title: "Agent help", help_markdown: "Markdown source", help_rendered: "Rendered HTML", help_context: "Channel context", all_channels: "All channels",
      operations_summary: "Operations summary", operation_count: "{n} operations", operation_filtered: "Matching {n} / {total}", curl_examples: "Common curl examples", copy_curl: "Copy curl",
      search_operations: "Search operations…", operation_name: "Operation", method: "Method", api_path: "Path", auth: "Auth", description: "Description",
      form_has_errors: "Fix the form errors", request_failed: "Request failed", global_error: "Global error", show: "Show", hide: "Hide",
      confirm_delete_rule: "Delete this rule?", confirm_delete_relay: "Delete relay {name}?", confirm_delete_button: "Delete button {id}?",
      apply_rules: "Save forward config", tunnel_no_auto: "Tunnel does not auto-start", logs_raw: "Raw log", logs_view: "View log",
      board_dirs_common: "common", no_files: "Folder is empty", file_name: "Name", type: "Type", directory: "Folder", file: "File",
      drop_hint: "Drag one or more files here to upload them into the current folder", items_count: "{n} items", complex_edit_raw: "Edit structured values in Raw JSON below",
      service_overview: "Service overview & batch toggle", product: "Product", version: "Version", expired: "Expired", running: "Running", stopped: "Stopped",
      toggle_enable: "Toggle", confirm_stop_service: "Stop service {name}?", service: "Service", status: "Status",
      batch_enable: "Enable all", batch_disable: "Disable all", batch_partial: "Partial failure: ", confirm_batch_disable: "Disable all services (TFTP / NFS / TCP forward / Tunnel)?",
      batch_note: "Batch toggle calls each config API in turn; Tunnel still starts/stops manually, enable only records intent.",
      confirm_start_update: "Check and start system update now? Keep the service running during update.", confirm_force_update: "Force re-download and install the update package?",
      upload_hint_choose: "Choose a file", modal_loading: "Working…", legacy: "Legacy",
      legacy_notice: "Legacy actions/relay_actions detected (read-only compatibility; lookup takes priority over buttons). Use the unified buttons list for new buttons.",
      token_prompt: "Access token required (web.token)", expire_banner: "This build ({version}) is beyond the {days}-day validity window; business APIs are disabled. Use System update in Config, or download the full package from {releases}.",
      log_epoch_reset: "Log cursor reset; reloading the current view…", paste_multi_confirm: "Multi-line paste detected. Send {n} chars?",
      clipboard_denied: "Clipboard read denied; use Ctrl+Shift+V or right-click paste", clipboard_unsupported: "Browser does not support clipboard read; use paste shortcut",
      link_use_reconnect: "Use Reconnect for SSH Link", keep_password_placeholder: "Leave blank to keep", keep_password_help: "Leave blank to keep the saved password",
      serial_device_placeholder: "/dev/ttyUSB0 or COM3", serial_device_help: "Serial device path", keys_help: "Tokens like <enter> <ctrl-c> <up> <tab> <esc>",
      custom_option: "Custom…", custom_baud: "Custom baudrate", manual_device: "Enter device path manually…", current_value_tag: "current config", port_loading: "Loading serial ports…", port_none: "No serial ports detected; choose Enter device path manually…", port_optional: "Leave empty (unset)", port_fallback: "Leave empty (fallback to port)", serial_kind_onboard: "Onboard serial {n}", serial_kind_usb: "USB serial {n}", serial_kind_acm: "USB ACM serial {n}", serial_kind_pts: "Pseudo terminal PTY {n}", serial_kind_console: "Console serial {n}", serial_kind_com: "Windows COM port {n}",
      parity_none: "None", parity_even: "Even", parity_odd: "Odd", parity_mark: "Mark", parity_space: "Space",
      flow_none: "None", flow_rtscts: "RTS/CTS hardware flow control", flow_xonxoff: "Software XON/XOFF",
      stop_1: "1 bit", stop_1_5: "1.5 bits", stop_2: "2 bits", bits_n: "{n} bits",
      nav_same: "Same window", nav_blank: "New tab", nav_browser: "Browser window",
      auto_bottom_idle_seconds: "Terminal idle auto-bottom", auto_bottom_idle_off: "Off", auto_bottom_idle_15s: "15 seconds", auto_bottom_idle_30s: "30 seconds", auto_bottom_idle_1m: "1 minute", auto_bottom_idle_2m: "2 minutes", auto_bottom_idle_5m: "5 minutes",
      log_highlight: "Highlight error/warning lines", log_highlight_help: "Color entire lines red when they contain error/fail and yellow when they contain warning; affects only the web terminal display, not raw logs", cfg_hl_on: "On", cfg_hl_off: "Off",
      no_relays: "No relays configured. Add one on the Relays page first",
      paste: "Paste", stty_shell_only_title: "Shell state only (current probe state: {state})", stty_shell_only: "stty sane is allowed only in shell state",
      tool_channel: "Channel", tool_log: "Log", tool_view: "View", term_wrap_title: "Terminal (live stream): each key is sent immediately; Enter sends CR",
      cmd_empty: "Command cannot be empty", cmd_locked: "Channel locked by Agent: {sid}, remaining {ms}",
      search_fields: "Search fields…", json_syntax_error: "JSON syntax error: {err}", macros_help: "JSON array", macros_invalid_json: "Macro config is not valid JSON; an array is required",
      feedback_kind_msg: "Message", feedback_kind_advice: "Suggestion", feedback_kind_bug: "Bug", feedback_kind_feature: "Feature",
      update_phase: "Phase", update_current_version: "Current version", update_latest_version: "Latest version", update_notes: "Release notes",
      lua_header_required: "Lua scripts must start with --lua or #!lua", menu: "Menu", main_nav: "Main navigation", conn_status: "Connection status",
      sidebar: "Sidebar", close_modal: "Close", quick_controls: "Quick controls", processing: "Working…", upload_files_count: "{n} file(s)",
      side_sub_add: "Add channel…", side_sub_batch: "Batch actions…", ctx_sub_channel: "Channel state…", ctx_sub_serial: "Serial control…", ctx_sub_log: "Logs & files…",
      ctx_sub_more: "Lock & danger…", ctx_sub_display: "Display & font…", ctx_sub_logs: "Logs & cache…", ctx_sub_send: "Send & upload…", ctx_sub_session: "Session & channel…",
      settings_title: "Home settings & configuration", settings_hint: "Common actions stay on the top bar; expand here for full parameters, runtime controls and lock details.",
      settings_serial_section: "Serial parameters", settings_link_section: "SSH Link parameters", settings_runtime_section: "Runtime control lines", settings_lock_section: "Agent lock & channel",
      settings_open_modal: "Full config dialog…", settings_summary_prefix: "Current channel settings", settings_refresh_status: "Refresh status", settings_save_apply: "Save & apply", settings_no_channel: "Select a channel on the left to configure",
      settings_expand: "Expand settings", settings_collapse: "Collapse settings",
      pause_agent: "Pause Agent", pause_agent_countdown: "Pause Agent {s}s",
      pause_agent_title: "Pause Agent: agent commands are blocked until the countdown ends; click again to restart",
      agent_paused_toast: "Agent paused for {s}s; click again to restart the countdown"
    }
  };

  var state = {
    ui: { theme: "aurora", lang: "zh-CN", nav_open: "same", density: "comfortable", auto_bottom_idle_seconds: 60, log_highlight: true, macros: [] },
    themes: ["aurora"], themeNames: {}, schema: null, status: null, agentState: null, current: null,
    ws: null, wsState: "connecting", wsStateKey: "connecting", epoch: 0, total: 0, activeTag: null,
    pollTimer: null, reconnectTimer: null, reconnectAttempt: 0, term: null, xtermTried: false, xtermReady: false,
    fontSize: parseInt(localStorage.getItem("sb_font") || "14", 10) || 14,
    displayMode: localStorage.getItem("sb_mode") || "raw",
    localEcho: localStorage.getItem("sb_local_echo") === "1",
    token: localStorage.getItem("sb_token") || "",
    sid: sessionStorage.getItem("sb_sid") || ("web-" + Math.random().toString(16).slice(2, 10)),
    uploadJobs: {}, modalOnOk: null, modalBusy: false, refreshTimer: null
  };
  sessionStorage.setItem("sb_sid", state.sid);

  function normLang(raw) {
    var s = String(raw || "").toLowerCase();
    if (!s || s === "auto") return "auto";
    if (s === "en" || s.indexOf("en-") === 0) return "en";
    if (s === "zh-tw" || s === "zh-hk" || s === "zh-mo" || s.indexOf("zh-hant") === 0) return "zh-TW";
    return "zh-CN";
  }
  function effectiveLang() {
    var p = normLang(state.ui.lang);
    if (p !== "auto") return p;
    var n = String(navigator.language || navigator.userLanguage || "zh-CN").toLowerCase();
    if (n.indexOf("zh-tw") === 0 || n.indexOf("zh-hk") === 0 || n.indexOf("zh-mo") === 0 || n.indexOf("zh-hant") === 0) return "zh-TW";
    if (n.indexOf("en") === 0) return "en";
    return "zh-CN";
  }
  function t(k, vars) {
    var lang = effectiveLang();
    var d = I18N[lang] || I18N["zh-CN"];
    var s = d[k] != null ? d[k] : (I18N["zh-CN"][k] != null ? I18N["zh-CN"][k] : k);
    if (vars) Object.keys(vars).forEach(function (v) { s = s.replace(new RegExp("\\{" + v + "\\}", "g"), String(vars[v])); });
    return s;
  }
  function $(id) { return document.getElementById(id); }
  function el(tag, attrs, kids) {
    var n = document.createElement(tag);
    if (attrs) Object.keys(attrs).forEach(function (k) {
      var v = attrs[k];
      if (v == null || v === false) return;
      if (k === "class") n.className = v;
      else if (k === "text") n.textContent = v;
      else if (k === "html") n.innerHTML = v;
      else if (k === "dataset") Object.keys(v).forEach(function (dk) { n.dataset[dk] = v[dk]; });
      else if (k.slice(0, 2) === "on" && typeof v === "function") n.addEventListener(k.slice(2), v);
      else if (k === "style") { if (typeof v === "string") n.style.cssText = v; else Object.assign(n.style, v); }
      else if (k === "value" || k === "checked" || k === "disabled" || k === "selected" || k === "hidden") n[k] = v;
      else n.setAttribute(k, v === true ? "" : v);
    });
    appendKids(n, kids);
    return n;
  }
  function appendKids(n, kids) {
    if (kids == null) return;
    if (!Array.isArray(kids)) kids = [kids];
    kids.forEach(function (c) {
      if (c == null || c === false) return;
      n.appendChild(typeof c === "string" || typeof c === "number" ? document.createTextNode(String(c)) : c);
    });
  }
  function clear(n) { if (n) n.textContent = ""; return n; }
  function toast(msg, ms) {
    var x = $("toast"); if (!x) return;
    x.textContent = msg; x.classList.add("show");
    clearTimeout(x._tm); x._tm = setTimeout(function () { x.classList.remove("show"); }, ms || 2800);
  }
  function modalOpen(opts) {
    opts = opts || {};
    var m = $("modal"), title = $("modal-title"), body = $("modal-body"), actions = $("modal-actions");
    title.textContent = opts.title || t("confirm_title");
    clear(body);
    if (typeof opts.body === "string") body.textContent = opts.body;
    else if (opts.body) body.appendChild(opts.body);
    clear(actions);
    state.modalBusy = false;
    var onOk = opts.onOk || null;
    state.modalOnOk = onOk;
    var prevFocus = document.activeElement;
    var closeFn = function () {
      m.classList.add("hidden"); state.modalOnOk = null; state.modalBusy = false;
      try { if (prevFocus && prevFocus.isConnected && prevFocus.focus && prevFocus.offsetWidth) prevFocus.focus(); } catch (e) {}
    };
    var cancelFn = function () { if (opts.onCancel) { try { opts.onCancel(); } catch (e) {} } closeFn(); };
    var singleClose = !!(opts.hideOk && opts.okText);
    if (!opts.hideCancel && !singleClose) actions.appendChild(el("button", { class: "btn", id: "modal-cancel", text: opts.cancelText || t("cancel"), onclick: cancelFn }));
    if (!opts.hideOk || singleClose) {
      var okBtn = el("button", { class: "btn " + (opts.danger ? "danger" : "primary"), text: opts.okText || t("ok"), id: "modal-ok" });
      okBtn.onclick = function () {
        if (singleClose) { closeFn(); return; }
        if (state.modalBusy) return;
        if (!onOk) { closeFn(); return; }
        var res;
        try { res = onOk(); } catch (e) { toast(String(e.message || e)); return; }
        if (res && typeof res.then === "function") {
          state.modalBusy = true; okBtn.disabled = true;
          res.then(function (keepOpen) { state.modalBusy = false; okBtn.disabled = false; if (keepOpen !== true) closeFn(); })
            .catch(function (e) { state.modalBusy = false; okBtn.disabled = false; toast(String((e && e.message) || e)); });
        } else if (res !== false) closeFn();
      };
      actions.appendChild(okBtn);
    }
    $("modal-x").onclick = function () {
      if (opts.hideOk && !opts.okText && opts.onCancel) cancelFn();
      else closeFn();
    };
    var box = m.querySelector(".modal-box");
    if (box) box.classList.toggle("wide", !!opts.wide);
    m.classList.remove("hidden");
    modalCloseFn = closeFn;
    setTimeout(function () {
      var first = body.querySelector("input,select,textarea,button") || actions.querySelector("button");
      if (first && first.focus) { try { first.focus(); } catch (e) {} }
    }, 30);
  }
  var modalCloseFn = null;
  function modalClose() { if (modalCloseFn) modalCloseFn(); else { var m = $("modal"); if (m) m.classList.add("hidden"); } }
  function modalConfirm(title, body, onOk, opts) {
    opts = opts || {};
    modalOpen({ title: title || t("confirm_title"), body: body, onOk: onOk, danger: !!opts.danger, okText: opts.okText, cancelText: opts.cancelText, wide: opts.wide });
  }
  function openModal(opts) { modalOpen(opts); }

  function authHeaders(extra) {
    var h = extra || {};
    if (state.token) h["Authorization"] = "Bearer " + state.token;
    return h;
  }
  function api(path, opts) {
    opts = opts || {};
    var headers = authHeaders(Object.assign({}, opts.headers || {}));
    // 标记为网页人工操作：暂停 Agent 期间后端据此放行人工请求，只拦 Agent 请求。
    headers["X-Human-UI"] = "1";
    var body = opts.body;
    if (body && typeof body !== "string" && !(body instanceof Blob) && !(body instanceof ArrayBuffer) && !(body instanceof FormData) && !(body instanceof URLSearchParams)) {
      body = JSON.stringify(body);
      headers["Content-Type"] = "application/json";
    }
    return fetch(path, { method: opts.method || (body != null ? "POST" : "GET"), headers: headers, body: body, cache: "no-store", signal: opts.signal })
      .then(function (resp) {
        if (resp.status === 401 && !opts._retried) {
          var tok = window.prompt(t("token_prompt"), state.token || "");
          if (tok) {
            state.token = tok.trim(); localStorage.setItem("sb_token", state.token);
            opts._retried = true; return api(path, opts);
          }
        }
        if (opts.binary && resp.ok) {
          return resp.arrayBuffer().then(function (buf) {
            return { status: resp.status, ok: resp.ok, headers: resp.headers, text: "", bytes: new Uint8Array(buf), data: null };
          });
        }
        return resp.text().then(function (txt) {
          var data = null;
          try { data = txt ? JSON.parse(txt) : null; } catch (e) { data = null; }
          return { status: resp.status, ok: resp.ok, headers: resp.headers, text: txt, data: data };
        });
      }).catch(function (e) {
        return { status: 0, ok: false, headers: new Headers(), text: String(e && e.message || e), data: null, networkError: true };
      });
  }
  var ERR_MAP = {
    "serial control failed": "err_serial_control_failed",
    "char/keys is required": "err_char_keys_required",
    "command is required": "err_char_keys_required",
    "ip required": "err_ip_required",
    "channel not found": "err_channel_not_found"
  };
  function jerr(r) {
    if (!r) return t("error");
    if (r.networkError) return (r.text || "network error");
    var msg = "";
    if (r.data) msg = r.data.error || r.data.message || "";
    if (msg && ERR_MAP[msg]) return t(ERR_MAP[msg]);
    var relayMatch = /^relay '([^']+)' (disabled|not found)$/.exec(msg || "");
    if (relayMatch) return t(relayMatch[2] === "disabled" ? "err_relay_disabled" : "err_relay_not_found", { name: relayMatch[1] });
    if (msg) return msg;
    return "HTTP " + r.status;
  }
  function fieldErrorOf(r) {
    if (!r || !r.data) return null;
    var d = r.data;
    if (typeof d.field === "string") return { field: d.field, message: d.error || d.message || jerr(r) };
    if (Array.isArray(d.errors) && d.errors.length) {
      var e = d.errors[0] || {};
      return { field: e.field || e.path || "", message: e.message || e.error || jerr(r) };
    }
    if (d.field_errors && typeof d.field_errors === "object") {
      var ks = Object.keys(d.field_errors);
      if (ks.length) return { field: ks[0], message: String(d.field_errors[ks[0]]) };
    }
    return null;
  }
  function setFormError(container, r) {
    clearFormErrors(container);
    if (!container) return;
    var fe = fieldErrorOf(r);
    var msg = fe ? (fe.field ? fe.field + ": " + fe.message : fe.message) : jerr(r);
    var top = container.querySelector(".form-msg");
    var matched = false;
    if (fe && fe.field) {
      var fnode = findFieldNode(container, fe.field);
      if (fnode) {
        matched = true;
        fnode.classList.add("has-error");
        var err = fnode.querySelector(".field-err");
        if (err) err.textContent = fe.message;
        var inp = fnode.querySelector("input,select,textarea");
        if (inp) { try { inp.focus(); } catch (e2) {} }
      }
    }
    if (top) {
      if (!matched && msg) { top.textContent = msg; top.style.display = "block"; }
      else { top.textContent = ""; top.style.display = "none"; }
    } else if (!matched && msg) {
      try { toast(msg); } catch (e3) {}
    }
  }
  function findFieldNode(container, field) {
    var list = [field, field.split(".").pop(), field.split(".").slice(1).join(".")];
    for (var i = 0; i < list.length; i++) {
      if (!list[i]) continue;
      var n = container.querySelector('[data-field="' + list[i].replace(/"/g, '\\"') + '"]');
      if (n) return n;
      var n2 = container.querySelector('[data-field$=".' + list[i].replace(/"/g, '\\"') + '"]');
      if (n2) return n2;
    }
    return null;
  }
  function clearFormErrors(container) {
    if (!container) return;
    container.querySelectorAll(".field-err").forEach(function (n) { n.textContent = ""; });
    container.querySelectorAll(".field.has-error").forEach(function (n) { n.classList.remove("has-error"); });
    var top = container.querySelector(".form-msg"); if (top) { top.textContent = ""; top.style.display = "none"; }
  }
  var fieldSeq = 0;
  function field(labelText, control, opts) {
    opts = opts || {};
    var ctrl = control && control._noLabelBind ? null : (control && control.matches && control.matches("input,select,textarea")
      ? control
      : (control && control.querySelector ? control.querySelector("input,select,textarea") : null));
    var lbl = el("label", { text: labelText });
    if (ctrl) {
      if (!ctrl.id) ctrl.id = "sb-f-" + (++fieldSeq);
      lbl.setAttribute("for", ctrl.id);
    }
    var wrap = el("div", { class: "field", "data-field": opts.name || "" }, [
      lbl,
      control,
      opts.help ? el("div", { class: "field-help", text: opts.help }) : null,
      el("div", { class: "field-err" })
    ]);
    return wrap;
  }
  function input(value, opts) {
    opts = opts || {};
    var n = el("input", Object.assign({ class: "input", type: opts.type || "text", placeholder: opts.placeholder || "", autocomplete: "off" }, opts.attrs || {}));
    if (value != null) n.value = value;
    if (opts.disabled) n.disabled = true;
    return n;
  }
  function textarea(value, opts) {
    opts = opts || {};
    var n = el("textarea", Object.assign({ class: "input " + (opts.class || ""), spellcheck: "false" }, opts.attrs || {}));
    if (opts.rows) n.rows = opts.rows;
    if (value != null) n.value = value;
    return n;
  }
  function checkbox(checked, labelText) {
    var c = el("input", { type: "checkbox" });
    c.checked = !!checked;
    return el("label", { class: "check" }, [c, el("span", { text: labelText || "" })]);
  }
  function select(value, options) {
    var s = el("select", { class: "input" });
    (options || []).forEach(function (o) {
      var val = typeof o === "string" ? o : o.value, label = typeof o === "string" ? o : o.label;
      s.appendChild(el("option", { value: val, text: label }));
    });
    if (value != null) s.value = value;
    return s;
  }
  // ---------- 选择优先表单控件（设计文档 §0.2 原则 14 / §8.4 / INV-W7） ----------
  var BAUD_RATES = ["50", "75", "110", "134", "150", "200", "300", "600", "1200", "1800", "2400", "4800", "7200", "9600", "14400", "19200", "28800", "31250", "38400", "57600", "76800", "115200", "128000", "230400", "250000", "256000", "460800", "500000", "576000", "921600", "1000000", "1152000", "1500000", "2000000", "2500000", "3000000", "3500000", "4000000", "5000000", "6000000", "8000000", "10000000"];
  function parityOptions() {
    return [
      { value: "none", label: t("parity_none") }, { value: "even", label: t("parity_even") },
      { value: "odd", label: t("parity_odd") }, { value: "mark", label: t("parity_mark") }, { value: "space", label: t("parity_space") }
    ];
  }
  function stopOptions() {
    return [
      { value: "1", label: t("stop_1") }, { value: "1.5", label: t("stop_1_5") }, { value: "2", label: t("stop_2") }
    ];
  }
  function flowOptions() {
    return [
      { value: "none", label: t("flow_none") }, { value: "rtscts", label: t("flow_rtscts") }, { value: "xonxoff", label: t("flow_xonxoff") }
    ];
  }
  function enumOptions(kind, values) {
    if (kind === "parity") return parityOptions();
    if (kind === "stopbits") return stopOptions();
    if (kind === "flowcontrol") return flowOptions();
    return (values || []).map(function (v) { return { value: String(v), label: String(v) }; });
  }
  function enumLabel(kind, value) {
    var v = String(value);
    if (kind === "parity") return t("parity_" + v);
    if (kind === "flowcontrol") return t("flow_" + v);
    if (kind === "stopbits") return t("stop_" + v.replace(".", "_"));
    if (kind === "encoding") return v === "utf-8" ? "UTF-8" : (v === "gbk" ? "GBK" : (v === "latin1" ? "Latin1" : v));
    if (kind === "line_ending") return v === "lf" ? "LF (\\n)" : (v === "cr" ? "CR (\\r)" : (v === "crlf" ? "CRLF (\\r\\n)" : v));
    return v;
  }
  function comboSelect(value, options, opts) {
    opts = opts || {};
    var CUSTOM = "__custom__";
    var list = (options || []).map(function (o) {
      return { value: String(typeof o === "string" ? o : o.value), label: String(typeof o === "string" ? o : (o.label != null ? o.label : o.value)) };
    });
    var sel = select("", list.concat([{ value: CUSTOM, label: opts.customLabel || t("custom_option") }]));
    var inpAttrs = {};
    if (opts.numeric) {
      inpAttrs.min = String(opts.min != null ? opts.min : 0);
      inpAttrs.max = String(opts.max != null ? opts.max : 10000000);
      inpAttrs.step = String(opts.step || 1);
    }
    var inp = input("", { type: opts.numeric ? "number" : "text", placeholder: opts.placeholder || "", attrs: inpAttrs });
    inp.classList.add("combo-custom");
    if (opts.customAria) inp.setAttribute("aria-label", opts.customAria);
    var vals = list.map(function (o) { return o.value; });
    var v = value == null ? "" : String(value).trim();
    if (v !== "" && vals.indexOf(v) >= 0) sel.value = v;
    else if (v !== "") { sel.value = CUSTOM; inp.value = v; }
    else if (vals.length) sel.value = vals[0];
    else sel.value = CUSTOM;
    function sync() { inp.style.display = sel.value === CUSTOM ? "" : "none"; }
    sel.addEventListener("change", function () { sync(); if (sel.value === CUSTOM) { try { inp.focus(); } catch (e) {} } });
    sync();
    var wrap = el("div", { class: "combo-wrap" }, [el("div", { class: "combo-select" }, [sel]), inp]);
    wrap.getValue = function () { var x = sel.value === CUSTOM ? inp.value.trim() : sel.value; return x; };
    wrap.getVal = wrap.getValue;
    wrap.setValue = function (val) {
      var x = val == null ? "" : String(val).trim();
      if (x !== "" && vals.indexOf(x) >= 0) sel.value = x;
      else if (x !== "") { sel.value = CUSTOM; inp.value = x; } else if (vals.length) sel.value = vals[0]; else sel.value = CUSTOM;
      sync();
    };
    wrap._select = sel; wrap._custom = inp;
    return wrap;
  }
  function baudSelect(value) {
    var list = BAUD_RATES.map(function (v) { return { value: v, label: v }; });
    return comboSelect(value == null || value === "" ? "115200" : String(value), list, {
      numeric: true, min: 50, max: 10000000, step: 1, customLabel: t("custom_option"), customAria: t("custom_baud")
    });
  }
  var segSeq = 0;
  function segmented(options, value, opts) {
    opts = opts || {};
    var name = "sb-seg-" + (++segSeq);
    var wrap = el("div", { class: "segmented", role: "radiogroup" });
    if (opts.ariaLabel) wrap.setAttribute("aria-label", opts.ariaLabel);
    var list = options || [];
    var inputs = [];
    var cur = value == null ? "" : String(value);
    if (list.length && !list.some(function (o) { var v = String(o.value != null ? o.value : o); return v === cur; })) cur = String(list[0].value != null ? list[0].value : list[0]);
    list.forEach(function (o) {
      var v = String(o.value != null ? o.value : o);
      var lab = String(o.label != null ? o.label : v);
      var inp = el("input", { type: "radio", name: name, value: v });
      if (v === cur) inp.checked = true;
      inputs.push(inp);
      wrap.appendChild(el("label", { class: "seg-opt" }, [inp, el("span", { class: "seg-text", text: lab })]));
    });
    wrap.getValue = function () { for (var i = 0; i < inputs.length; i++) if (inputs[i].checked) return inputs[i].value; return ""; };
    wrap.getVal = wrap.getValue;
    wrap.setValue = function (val) { var x = val == null ? "" : String(val); inputs.forEach(function (inp) { inp.checked = inp.value === x; }); };
    wrap._inputs = inputs;
    wrap._noLabelBind = true;
    return wrap;
  }
  function intSelect(value, min, max, labelFn) {
    var opts = [];
    for (var i = min; i <= max; i++) opts.push({ value: String(i), label: labelFn ? labelFn(i) : String(i) });
    return select(value != null ? String(value) : String(min), opts);
  }
  function serialPortLabel(v) {
    var s = String(v || ""), m;
    if ((m = /^\/dev\/ttyS(\d+)$/.exec(s))) return s + " · " + t("serial_kind_onboard", { n: m[1] });
    if ((m = /^\/dev\/ttyUSB(\d+)$/.exec(s))) return s + " · " + t("serial_kind_usb", { n: m[1] });
    if ((m = /^\/dev\/ttyACM(\d+)$/.exec(s))) return s + " · " + t("serial_kind_acm", { n: m[1] });
    if ((m = /^\/dev\/pts\/(\d+)$/.exec(s))) return s + " · " + t("serial_kind_pts", { n: m[1] });
    if ((m = /^\/dev\/tty(\d+)$/.exec(s))) return s + " · " + t("serial_kind_console", { n: m[1] });
    if ((m = /^COM(\d+)$/i.exec(s))) return s + " · " + t("serial_kind_com", { n: m[1] });
    return s;
  }
  var serialPortsCache = { list: null, at: 0, pending: null };
  function fetchSerialPorts(force) {
    if (!force && serialPortsCache.list && Date.now() - serialPortsCache.at < 10000) return Promise.resolve(serialPortsCache.list);
    if (!force && serialPortsCache.pending) return serialPortsCache.pending;
    serialPortsCache.pending = api("/serial/ports").then(function (r) {
      var list = (r && r.status === 200 && Array.isArray(r.data)) ? r.data : [];
      serialPortsCache.list = list; serialPortsCache.at = Date.now(); serialPortsCache.pending = null;
      return list;
    }, function () {
      serialPortsCache.pending = null;
      return serialPortsCache.list || [];
    });
    return serialPortsCache.pending;
  }
  function serialPortOptionValue(p) {
    var dev = p && p.device ? String(p.device) : "";
    if (/^COM\d+$/i.test(dev)) return dev;
    var v = p && (p.path || p.device);
    return v ? String(v) : "";
  }
  function serialPortSelect(value, opts) {
    opts = opts || {};
    var CUSTOM = "__custom__";
    var optional = !!opts.optional;
    var blankLabel = opts.blankLabel || t("port_optional");
    var cur = value == null ? "" : String(value).trim();
    var sel = el("select", { class: "input" });
    var inp = input("", { placeholder: t("serial_device_placeholder") });
    inp.classList.add("combo-custom");
    inp.setAttribute("aria-label", t("serial_device_help"));
    var btn = el("button", { class: "btn small", type: "button", text: t("refresh"), title: t("refresh"), "aria-label": t("refresh") });
    var status = el("div", { class: "muted small combo-status", style: "display:none" });
    var ports = [], initialDone = false;
    function sync() { inp.style.display = sel.value === CUSTOM ? "" : "none"; }
    sel.addEventListener("change", function () { sync(); if (sel.value === CUSTOM) { try { inp.focus(); } catch (e) {} } });
    if (optional) sel.appendChild(el("option", { value: "", text: blankLabel }));
    if (cur) sel.appendChild(el("option", { value: cur, text: cur + " · " + t("current_value_tag") }));
    else if (!optional) sel.appendChild(el("option", { value: "", text: t("port_loading") }));
    sel.appendChild(el("option", { value: CUSTOM, text: t("manual_device") }));
    sel.value = cur || "";
    sync();
    function rebuild(initial) {
      var wasCustom = !initial && sel.value === CUSTOM;
      var typed = wasCustom ? inp.value : "";
      var selected = initial ? cur : (wasCustom ? "" : sel.value);
      clear(sel);
      if (optional) sel.appendChild(el("option", { value: "", text: blankLabel }));
      var found = false;
      ports.forEach(function (p) {
        var v = serialPortOptionValue(p); if (!v) return;
        var lab = (p.device && p.device !== v) ? (String(p.device) + " · " + String(p.path || p.device)) : serialPortLabel(v);
        if (v === selected) found = true;
        sel.appendChild(el("option", { value: v, text: lab }));
      });
      if (selected && !found) { sel.appendChild(el("option", { value: selected, text: selected + " · " + t("current_value_tag") })); found = true; }
      sel.appendChild(el("option", { value: CUSTOM, text: t("manual_device") }));
      if (wasCustom) { sel.value = CUSTOM; inp.value = typed; }
      else if (selected && found) sel.value = selected;
      else if (optional && selected === "") sel.value = "";
      else if (ports.length) { var first = serialPortOptionValue(ports[0]); sel.value = first || CUSTOM; }
      else sel.value = CUSTOM;
      sync();
    }
    function load(force) {
      btn.disabled = true; status.style.display = ""; status.textContent = t("port_loading");
      return fetchSerialPorts(force).then(function (list) {
        ports = Array.isArray(list) ? list : [];
        btn.disabled = false;
        if (!initialDone) { initialDone = true; rebuild(true); } else rebuild(false);
        status.textContent = ports.length ? "" : t("port_none");
        status.style.display = ports.length ? "none" : "";
      });
    }
    btn.addEventListener("click", function () { load(true); });
    load(false);
    var wrap = el("div", { class: "combo-wrap", "data-widget": "serial-port-select" }, [
      el("div", { class: "combo-select" }, [sel, btn]), inp, status
    ]);
    wrap.getValue = function () { return sel.value === CUSTOM ? inp.value.trim() : (sel.value || ""); };
    wrap.getVal = wrap.getValue;
    wrap.setValue = function (val) { cur = val == null ? "" : String(val); initialDone = false; rebuild(true); };
    wrap._select = sel; wrap._custom = inp; wrap._ports = ports;
    return wrap;
  }
  function controlValue(ctrl) {
    if (ctrl && typeof ctrl.getValue === "function") return ctrl.getValue();
    return ctrl && ctrl.value != null ? ctrl.value : "";
  }
  function formMsg() { return el("div", { class: "form-msg", style: "display:none" }); }
  function badge(text, kind) { return el("span", { class: "badge " + (kind || ""), text: text }); }
  function card(title, kids, extraClass) {
    var c = el("section", { class: "card " + (extraClass || "") });
    if (title) c.appendChild(el("div", { class: "card-head" }, [el("h2", { text: title })]));
    appendKids(c, kids);
    return c;
  }
  function fmtBytes(n) {
    n = Number(n || 0);
    if (n < 1024) return n + " B";
    if (n < 1048576) return (n / 1024).toFixed(1) + " KiB";
    if (n < 1073741824) return (n / 1048576).toFixed(2) + " MiB";
    return (n / 1073741824).toFixed(2) + " GiB";
  }
  function fmtMs(ms) { var s = Math.max(0, Math.round((ms || 0) / 1000)); return s + "s"; }
  function debounce(fn, ms) { var tm; return function () { var a = arguments, self = this; clearTimeout(tm); tm = setTimeout(function () { fn.apply(self, a); }, ms); }; }
  function copyText(text, okMsg) {
    if (!text) { toast(t("nothing_to_copy")); return; }
    var done = function () { toast(okMsg || t("copied")); };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done, function () { fallbackCopy(text); done(); });
    } else { fallbackCopy(text); done(); }
  }
  function fallbackCopy(text) {
    var ta = document.createElement("textarea"); ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
    document.body.appendChild(ta); ta.select(); try { document.execCommand("copy"); } catch (e) {} document.body.removeChild(ta);
  }
  function downloadBlob(blob, filename) {
    var url = URL.createObjectURL(blob);
    var a = el("a", { href: url, download: filename || "download" });
    document.body.appendChild(a); a.click(); document.body.removeChild(a);
    setTimeout(function () { URL.revokeObjectURL(url); }, 4000);
  }
  function parseContentDisposition(cd) {
    cd = cd || "";
    var m = /filename\*\s*=\s*(?:UTF-8'')?([^;]+)/i.exec(cd);
    if (m) {
      var star = m[1].trim().replace(/^"|"$/g, "");
      try { return decodeURIComponent(star); } catch (e) { return star; }
    }
    m = /filename\s*=\s*"?([^";]+)"?/i.exec(cd);
    if (!m) return "";
    var raw = m[1].trim();
    try { return decodeURIComponent(raw); } catch (e2) { return raw; }
  }
  function downloadAuth(path, filename) {
    var headers = authHeaders();
    return fetch(path, { headers: headers, cache: "no-store" }).then(function (r) {
      if (!r.ok) return r.text().then(function (tx) { throw new Error("HTTP " + r.status + " " + tx); });
      var cd = r.headers.get("Content-Disposition") || "";
      var name = parseContentDisposition(cd);
      return r.blob().then(function (b) { downloadBlob(b, filename || name || "download"); });
    }).catch(function (e) { toast(e.message || String(e)); });
  }
  function isPlainObject(v) { return v && typeof v === "object" && !Array.isArray(v); }
  function getPath(obj, path) {
    var cur = obj, parts = path.split(".");
    for (var i = 0; i < parts.length; i++) { if (cur == null) return undefined; cur = cur[parts[i]]; }
    return cur;
  }
  function setPath(obj, path, val) {
    var parts = path.split("."), cur = obj;
    for (var i = 0; i < parts.length - 1; i++) {
      if (!isPlainObject(cur[parts[i]])) cur[parts[i]] = {};
      cur = cur[parts[i]];
    }
    cur[parts[parts.length - 1]] = val;
  }

  // ---------- MD5 (for TFTP chunked upload verification) ----------
  function md5Hex(bytes) {
    var s = [], i;
    function add32(a, b) { return (a + b) & 0xFFFFFFFF; }
    function cmn(q, a, b, x, s2, t2) { a = add32(add32(a, q), add32(x, t2)); return add32((a << s2) | (a >>> (32 - s2)), b); }
    function ff(a, b, c, d, x, s2, t2) { return cmn((b & c) | ((~b) & d), a, b, x, s2, t2); }
    function gg(a, b, c, d, x, s2, t2) { return cmn((b & d) | (c & (~d)), a, b, x, s2, t2); }
    function hh(a, b, c, d, x, s2, t2) { return cmn(b ^ c ^ d, a, b, x, s2, t2); }
    function ii(a, b, c, d, x, s2, t2) { return cmn(c ^ (b | (~d)), a, b, x, s2, t2); }
    function core(x, len) {
      x[len >> 5] |= 0x80 << (len % 32);
      x[(((len + 64) >>> 9) << 4) + 14] = len;
      var a = 1732584193, b = -271733879, c = -1732584194, d = 271733878;
      for (var k = 0; k < x.length; k += 16) {
        var oa = a, ob = b, oc = c, od = d;
        a = ff(a, b, c, d, x[k], 7, -680876936); d = ff(d, a, b, c, x[k + 1], 12, -389564586); c = ff(c, d, a, b, x[k + 2], 17, 606105819); b = ff(b, c, d, a, x[k + 3], 22, -1044525330);
        a = ff(a, b, c, d, x[k + 4], 7, -176418897); d = ff(d, a, b, c, x[k + 5], 12, 1200080426); c = ff(c, d, a, b, x[k + 6], 17, -1473231341); b = ff(b, c, d, a, x[k + 7], 22, -45705983);
        a = ff(a, b, c, d, x[k + 8], 7, 1770035416); d = ff(d, a, b, c, x[k + 9], 12, -1958414417); c = ff(c, d, a, b, x[k + 10], 17, -42063); b = ff(b, c, d, a, x[k + 11], 22, -1990404162);
        a = ff(a, b, c, d, x[k + 12], 7, 1804603682); d = ff(d, a, b, c, x[k + 13], 12, -40341101); c = ff(c, d, a, b, x[k + 14], 17, -1502002290); b = ff(b, c, d, a, x[k + 15], 22, 1236535329);
        a = gg(a, b, c, d, x[k + 1], 5, -165796510); d = gg(d, a, b, c, x[k + 6], 9, -1069501632); c = gg(c, d, a, b, x[k + 11], 14, 643717713); b = gg(b, c, d, a, x[k], 20, -373897302);
        a = gg(a, b, c, d, x[k + 5], 5, -701558691); d = gg(d, a, b, c, x[k + 10], 9, 38016083); c = gg(c, d, a, b, x[k + 15], 14, -660478335); b = gg(b, c, d, a, x[k + 4], 20, -405537848);
        a = gg(a, b, c, d, x[k + 9], 5, 568446438); d = gg(d, a, b, c, x[k + 14], 9, -1019803690); c = gg(c, d, a, b, x[k + 3], 14, -187363961); b = gg(b, c, d, a, x[k + 8], 20, 1163531501);
        a = gg(a, b, c, d, x[k + 13], 5, -1444681467); d = gg(d, a, b, c, x[k + 2], 9, -51403784); c = gg(c, d, a, b, x[k + 7], 14, 1735328473); b = gg(b, c, d, a, x[k + 12], 20, -1926607734);
        a = hh(a, b, c, d, x[k + 5], 4, -378558); d = hh(d, a, b, c, x[k + 8], 11, -2022574463); c = hh(c, d, a, b, x[k + 11], 16, 1839030562); b = hh(b, c, d, a, x[k + 14], 23, -35309556);
        a = hh(a, b, c, d, x[k + 1], 4, -1530992060); d = hh(d, a, b, c, x[k + 4], 11, 1272893353); c = hh(c, d, a, b, x[k + 7], 16, -155497632); b = hh(b, c, d, a, x[k + 10], 23, -1094730640);
        a = hh(a, b, c, d, x[k + 13], 4, 681279174); d = hh(d, a, b, c, x[k], 11, -358537222); c = hh(c, d, a, b, x[k + 3], 16, -722521979); b = hh(b, c, d, a, x[k + 6], 23, 76029189);
        a = hh(a, b, c, d, x[k + 9], 4, -640364487); d = hh(d, a, b, c, x[k + 12], 11, -421815835); c = hh(c, d, a, b, x[k + 15], 16, 530742520); b = hh(b, c, d, a, x[k + 2], 23, -995338651);
        a = ii(a, b, c, d, x[k], 6, -198630844); d = ii(d, a, b, c, x[k + 7], 10, 1126891415); c = ii(c, d, a, b, x[k + 14], 15, -1416354905); b = ii(b, c, d, a, x[k + 5], 21, -57434055);
        a = ii(a, b, c, d, x[k + 12], 6, 1700485571); d = ii(d, a, b, c, x[k + 3], 10, -1894986606); c = ii(c, d, a, b, x[k + 10], 15, -1051523); b = ii(b, c, d, a, x[k + 1], 21, -2054922799);
        a = ii(a, b, c, d, x[k + 8], 6, 1873313359); d = ii(d, a, b, c, x[k + 15], 10, -30611744); c = ii(c, d, a, b, x[k + 6], 15, -1560198380); b = ii(b, c, d, a, x[k + 13], 21, 1309151649);
        a = ii(a, b, c, d, x[k + 4], 6, -145523070); d = ii(d, a, b, c, x[k + 11], 10, -1120210379); c = ii(c, d, a, b, x[k + 2], 15, 718787259); b = ii(b, c, d, a, x[k + 9], 21, -343485551);
        a = add32(a, oa); b = add32(b, ob); c = add32(c, oc); d = add32(d, od);
      }
      return [a, b, c, d];
    }
    var n = bytes.length, words = [];
    for (i = 0; i < ((n + 8 >> 6) + 1) * 16; i++) words[i] = 0;
    for (i = 0; i < n; i++) words[i >> 2] |= bytes[i] << ((i % 4) * 8);
    var out = core(words, n * 8);
    var hex = "0123456789abcdef", res = "";
    for (i = 0; i < 4; i++) for (var j = 0; j < 4; j++) res += hex[(out[i] >> (j * 8 + 4)) & 15] + hex[(out[i] >> (j * 8)) & 15];
    return res;
  }

  // ---------- 终端文本解码（utf-8 / gbk / latin1，支持流式与分块） ----------
  function normalizeEncoding(enc) {
    var e = String(enc || "utf-8").trim().toLowerCase();
    if (!e || e === "utf8" || e === "utf-8") return "utf-8";
    if (e === "gbk" || e === "gb2312" || e === "gb18030" || e === "cp936") return "gbk";
    if (e === "latin1" || e === "latin-1" || e === "iso-8859-1" || e === "binary") return "latin1";
    return e;
  }
  function toU8(v) {
    if (!v) return new Uint8Array(0);
    if (v instanceof Uint8Array) return v;
    if (v instanceof ArrayBuffer) return new Uint8Array(v);
    if (v.buffer instanceof ArrayBuffer) return new Uint8Array(v.buffer, v.byteOffset || 0, v.byteLength);
    return new Uint8Array(v);
  }
  function makeDecoder(enc) {
    var e = normalizeEncoding(enc);
    if (e === "latin1") {
      return {
        decode: function (v) {
          var u = toU8(v), out = "";
          for (var i = 0; i < u.length; i++) out += String.fromCharCode(u[i]);
          return out;
        },
        reset: function () { return ""; }
      };
    }
    var td = null;
    var labels = e === "gbk" ? ["gbk", "gb18030"] : [e];
    for (var i = 0; i < labels.length && !td; i++) {
      try { td = new TextDecoder(labels[i], { stream: true }); } catch (err) { td = null; }
    }
    if (!td) td = new TextDecoder("utf-8", { stream: true });
    return {
      decode: function (v) { return td.decode(toU8(v), { stream: true }); },
      reset: function () { return td.decode(); }
    };
  }
  function decodeAll(bytes, enc) {
    var d = makeDecoder(enc);
    return d.decode(bytes) + d.reset();
  }

  function applyTheme(id) {
    // 每个主题对应一份独立 CSS（/webui/themes/<id>.css）：这里只切换 link 的 href，
    // 不改任何内联变量、布局或其他样式；终端配色在主题 CSS 加载完成后重新读取变量。
    id = id || "aurora";
    if (state.themes && state.themes.length && state.themes.indexOf(id) < 0) id = "aurora";
    document.documentElement.setAttribute("data-theme", id);
    var link = document.getElementById("theme-css");
    if (link) {
      var href = "/webui/themes/" + encodeURIComponent(id) + ".css";
      link.onload = function () { if (window.SB && SB.Dash && SB.Dash.applyTermTheme) SB.Dash.applyTermTheme(); };
      if (link.getAttribute("href") !== href) link.setAttribute("href", href);
    }
    if (window.SB && SB.Dash && SB.Dash.applyTermTheme) SB.Dash.applyTermTheme();
  }
  function setBusy(btn, busy) {
    if (!btn) return;
    if (busy) {
      if (btn.dataset.busy === "1") return;
      btn.dataset.busy = "1";
      btn.dataset.oldText = btn.textContent;
      btn.disabled = true;
      btn.classList.add("is-busy");
      btn.textContent = t("processing");
    } else {
      btn.dataset.busy = "0";
      btn.disabled = false;
      btn.classList.remove("is-busy");
      if (btn.dataset.oldText != null) {
        btn.textContent = btn.dataset.oldText;
        delete btn.dataset.oldText;
      }
    }
  }
  function exclusive(btn, fn) {
    if (btn && btn.dataset.busy === "1") return Promise.resolve();
    setBusy(btn, true);
    var done = function () { setBusy(btn, false); };
    try {
      var r = fn();
      if (r && typeof r.then === "function") {
        return r.then(function (v) { done(); return v; }, function (e) { done(); toast(String((e && e.message) || e)); });
      }
      done();
      return Promise.resolve(r);
    } catch (e) {
      done();
      toast(String((e && e.message) || e));
      return Promise.resolve();
    }
  }
  function applyUI() {
    var effLang = effectiveLang();
    document.documentElement.lang = effLang;
    document.documentElement.dataset.density = state.ui.density || "comfortable";
    applyTheme(state.ui.theme || "aurora");
    if (window.SB && SB.Dash && SB.Dash.applyHighlightSettings) SB.Dash.applyHighlightSettings();
    var ts = $("theme-select");
    if (ts && ts.options.length !== state.themes.length) {
      clear(ts);
      state.themes.forEach(function (id) {
        var label = (state.themeNames && state.themeNames[id]) || id;
        ts.appendChild(el("option", { value: id, text: label }));
      });
    } else if (ts) {
      state.themes.forEach(function (id, i) {
        if (!ts.options[i]) return;
        var label = (state.themeNames && state.themeNames[id]) || id;
        if (ts.options[i].textContent !== label) ts.options[i].textContent = label;
      });
    }
    if (ts) ts.value = state.themes.indexOf(state.ui.theme) >= 0 ? state.ui.theme : "aurora";
    var ls = $("lang-select"); if (ls) ls.value = normLang(state.ui.lang);
    document.querySelectorAll("[data-i18n]").forEach(function (n) { n.textContent = t(n.getAttribute("data-i18n")); });
    document.querySelectorAll("a[data-open='nav']").forEach(function (a) {
      if (state.ui.nav_open === "blank") { a.target = "_blank"; a.rel = "noopener"; } else { a.removeAttribute("target"); }
    });
    var cur = document.body.dataset.page || "dashboard";
    var navKey = { dashboard: "nav_dashboard", config: "nav_config", tftp: "nav_tftp", share: "nav_share", nfs: "nav_nfs", "tcp-forward": "nav_tcp", tunnel: "nav_tunnel", relay: "nav_relay", "board-actions": "nav_actions", "button-script": "nav_script", "agent-help": "nav_help" };
    document.querySelectorAll(".pages-menu a").forEach(function (a) { a.classList.toggle("active", a.dataset.page === cur); a.setAttribute("aria-current", a.dataset.page === cur ? "page" : "false"); });
    var pc = $("page-current"); if (pc) pc.textContent = t(navKey[cur] || "nav_dashboard");
    if (t("pages_menu") && $("btn-pages-menu")) { var pms = $("btn-pages-menu").querySelector("[data-i18n='pages_menu']"); if (pms) pms.textContent = t("pages_menu"); }
    document.querySelectorAll("[data-title-i18n]").forEach(function (n) { n.title = t(n.getAttribute("data-title-i18n")); n.setAttribute("aria-label", n.title); });
    document.querySelectorAll("[data-aria-i18n]").forEach(function (n) { n.setAttribute("aria-label", t(n.getAttribute("data-aria-i18n"))); });
    var cq = $("channel-quick"); if (cq) {
      var curName = state.current;
      clear(cq); cq.appendChild(el("option", { value: "", text: t("current_channel") }));
      ((state.status && state.status.bridges) || []).forEach(function (b) { cq.appendChild(el("option", { value: b.name, text: b.name })); });
      cq.value = curName || "";
    }
    var langNow = effLang;
    if (state._appliedLang && state._appliedLang !== langNow && typeof SB.rebuildSidebar === "function") SB.rebuildSidebar();
    state._appliedLang = langNow;
  }
  function saveUI(patch, silent) {
    return api("/ui_settings", { method: "POST", body: patch }).then(function (r) {
      if (r.status !== 200) { toast(jerr(r)); return r; }
      state.ui = Object.assign({}, state.ui, r.data || {});
      applyUI();
      if (!silent) toast(t("saved"));
      return r;
    });
  }
  function setConn(ok, title) {
    var c = $("conn-dot"); if (!c) return;
    c.classList.toggle("ok", !!ok); c.title = title || (ok ? t("ready") : t("offline"));
  }
  function loadBoot() {
    return Promise.all([
      api("/ui_settings").then(function (r) { if (r.status === 200 && r.data) state.ui = Object.assign(state.ui, r.data); }),
      api("/config/schema").then(function (r) { if (r.status === 200 && r.data) { state.schema = r.data; if (Array.isArray(r.data.themes) && r.data.themes.length) state.themes = r.data.themes; if (r.data.theme_names) state.themeNames = r.data.theme_names; } }),
      api("/health").then(function (r) {
        if (r.status === 200 && r.data) {
          var v = $("ver"); if (v) v.textContent = r.data.version || "v5";
          setConn(r.data.ok !== false && !r.data.expired);
          if (r.data.expired) showExpireBanner(r.data);
        } else setConn(false);
      })
    ]).catch(function () { setConn(false); });
  }
  function showExpireBanner(h) {
    var box = $("expire-banner"); if (!box) return;
    clear(box);
    box.appendChild(el("div", { class: "notice error", text: t("expire_banner", { version: h.version || "", days: h.expire_days || 180, releases: h.releases || "" }) }));
  }

  window.SB = {
    I18N: I18N, state: state, t: t, $: $, el: el, appendKids: appendKids, clear: clear, toast: toast,
    modalOpen: modalOpen, modalClose: modalClose, modalConfirm: modalConfirm, openModal: openModal,
    api: api, jerr: jerr, fieldErrorOf: fieldErrorOf, setFormError: setFormError, clearFormErrors: clearFormErrors,
    field: field, input: input, textarea: textarea, checkbox: checkbox, select: select, formMsg: formMsg, badge: badge, card: card,
    comboSelect: comboSelect, baudSelect: baudSelect, serialPortSelect: serialPortSelect, intSelect: intSelect, segmented: segmented, controlValue: controlValue,
    parityOptions: parityOptions, stopOptions: stopOptions, flowOptions: flowOptions, enumOptions: enumOptions, enumLabel: enumLabel,
    fmtBytes: fmtBytes, fmtMs: fmtMs, debounce: debounce, copyText: copyText, downloadBlob: downloadBlob, downloadAuth: downloadAuth,
    getPath: getPath, setPath: setPath, md5Hex: md5Hex, authHeaders: authHeaders,
    parseContentDisposition: parseContentDisposition,
    TextUtil: { normalizeEncoding: normalizeEncoding, toU8: toU8, makeDecoder: makeDecoder, decodeAll: decodeAll },
    applyTheme: applyTheme, applyUI: applyUI, saveUI: saveUI, setConn: setConn, loadBoot: loadBoot, showExpireBanner: showExpireBanner, setBusy: setBusy, exclusive: exclusive
  };
})();