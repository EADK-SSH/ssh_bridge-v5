/* app_ids.h — 主窗口的「命令 ID / 控件 ID / 定时器 / 布局度量」唯一来源
 *
 * 为什么单独一个头：M1 一开工就要写菜单、工具栏、三个页签、状态栏、右键菜单，
 * 如果这些 ID 边写边散在 ui_main.cpp / panel_*.cpp 里，后面加一项就要全文件搜。
 * 这里一次定完，任何模块只引用符号，不写字面量。
 *
 * 约定：
 *   1) 本文件只放 #define / enum / 小结构，不含任何实现；
 *   2) ID 段按功能分区（1xxx 菜单 / 2xxx 工具栏 / 3xxx 控件 / 4xxx 定时器 / 5xxx 弹出菜单），
 *      段内按声明顺序递增，新增项只在**段尾**追加，绝不插队（保证 M0 之后 ID 稳定）；
 *   3) 菜单命令直接走 WM_COMMAND（wParam=ID），不走自定义消息；后台线程一律用
 *      app_ctx.h 的 SB_WM_* 段（WM_APP+101 起），两者不许交叉；
 *   4) 界面文案不写在这里（走 lang 表），这里只给"哪个控件、哪个命令"。
 */
#ifndef SB_DESKTOP_APP_IDS_H
#define SB_DESKTOP_APP_IDS_H

#include <windows.h>

/* ============ 0. 窗口类名 ============ */
#define SB_CLASS_MAIN       L"SbMainWnd"
#define SB_CLASS_TERM       L"SbTermView"      /* 自绘终端：整块即输入面 */
#define SB_CLASS_PANEL      L"SbPanelHost"     /* TabCtrl 子页宿主 */
#define SB_CLASS_TOAST      L"SbToast"         /* 标题栏锁态/R4 提示 */

/* ============ 1. 菜单命令（4 组，v3 口径） ============ */
/* 1.1 文件 */
#define IDI_APPICON              101   /* desktop.rc 里的应用图标（托盘也用这个） */
#define CMD_FILE_NEW_SERIAL      1001  /* Ctrl+N：新建串口通道 */
#define CMD_FILE_NEW_SSH         1002
#define CMD_FILE_EDIT_CHANNEL    1003
#define CMD_FILE_DEL_CHANNEL     1004
#define CMD_FILE_RELOAD_CFG      1005  /* POST /reload */
#define CMD_FILE_SFTP            1006  /* F7 */
#define CMD_FILE_HIDE_TRAY       1007  /* Esc */
#define CMD_FILE_EXIT            1008  /* Alt+F4 */
#define CMD_FILE_TRAY_TOGGLE     1009  /* S23：关窗时隐藏到托盘（勾选，落 ui_prefs.ini） */

/* 1.2 视图 */
#define CMD_VIEW_REFRESH         1101  /* F5：GET /boards + /status */
#define CMD_VIEW_RECONNECT       1102
#define CMD_VIEW_DISCONNECT      1103
#define CMD_VIEW_SPLIT_1         1104
#define CMD_VIEW_SPLIT_2         1105  /* 上下双窗格 */
#define CMD_VIEW_SPLIT_4         1106
#define CMD_VIEW_SPLIT_2_LR      1142  /* S72：左右双窗格 */
#define CMD_VIEW_SPLIT_3_L2R1    1143  /* S92：左二右一三分屏 */
#define CMD_VIEW_SPLIT_3_L1R2    1144  /* S92：左一右二三分屏 */
#define CMD_VIEW_COPY            1107  /* Ctrl+Shift+C：仅复制选区 */
#define CMD_VIEW_PASTE           1108  /* Ctrl+Shift+V */
#define CMD_VIEW_COPY_ALL        1145  /* 复制整个会话缓冲 */
#define CMD_VIEW_SYNC_SIZE       1146  /* 把当前窗格 cols×rows 反馈给对端 */
#define CMD_VIEW_SIZE_80x24      1147
#define CMD_VIEW_SIZE_100x30     1148
#define CMD_VIEW_SIZE_120x40     1149
#define CMD_VIEW_SIZE_132x43     1150
#define CMD_VIEW_SAVE_BUFFER     1117  /* S21：终端缓冲存盘（exe 同目录 term-<通道>.txt） */
#define CMD_VIEW_LOAD_HISTORY    1109  /* /log?since&epoch 全量回放 */
#define CMD_VIEW_CLEAR           1110  /* 仅 mark 水位，不断磁盘 */
#define CMD_VIEW_FIND            1111  /* Ctrl+F */
#define CMD_VIEW_FIND_NEXT       1112  /* F3 */
#define CMD_VIEW_COLLAPSE_LEFT   1113  /* Ctrl+B */
#define CMD_VIEW_THEME_SYSTEM    1114
#define CMD_VIEW_THEME_LIGHT     1115
#define CMD_VIEW_THEME_DARK      1116
#define CMD_VIEW_FULLSCREEN      1119  /* S31：无边框全屏切换（Ctrl+Shift+F） */
#define CMD_VIEW_FONT_UP         1121  /* S31：终端右键 字号 +/-/复位 */
#define CMD_VIEW_FONT_DN         1122
#define CMD_VIEW_FONT_RESET      1123
#define CMD_VIEW_SEL_BLOCK       1124  /* S31：块选模式开关 */
#define CMD_VIEW_STTY            1125  /* S31：stty sane 一键救回 */
#define CMD_VIEW_TS              1126  /* S31：终端右键切换时间戳 */
#define CMD_VIEW_DISK            1127  /* S31：终端右键切换磁盘日志 */
#define CMD_VIEW_LOG_DOWNLOAD   1128  /* S32：GET /log/download 存盘 */
#define CMD_VIEW_FIND_PREV      1129  /* S32：Shift+F3 上一个命中（S33 修正：原 1113 与展开左栏撞车） */

/* 1.3 服务 */
/* S23：托盘右键菜单（虚拟项 tray.* 直接投 WM_COMMAND，测试可点） */
#define CMD_TRAY_SHOW            1130
#define CMD_TRAY_HIDE            1131
#define CMD_TRAY_EXIT            1132
/* S52：托盘菜单按 v3（C:\code\ssh-bridge）原样对齐，补 6 项 */
#define CMD_TRAY_OPEN_WEB        1133  /* 打开网页 → 浏览器打开 / */
#define CMD_TRAY_OPEN_MGR        1134  /* 打开管理器 → windows_manager.exe */
#define CMD_TRAY_OPEN_AGENT      1135  /* 打开 Agent 接口 → /agent-help */
#define CMD_TRAY_ISSUES          1136  /* Issues → 仓库 issue 新建页 */
#define CMD_TRAY_HOME            1137  /* 主页 → 项目主页 */
#define CMD_TRAY_AUTOSTART       1138  /* 开机自启（勾选项） */
#define CMD_TRAY_UPGRADE         1139  /* 升级 → /config#update */
/* S53：v3 有「显示状态栏」开关，v4 补齐（视图菜单勾选项，落 ui_prefs.ini） */
#define CMD_VIEW_STATUS_TOGGLE   1140
#define CMD_VIEW_CARET_BLINK     1141  /* S63：光标闪烁开关（默认关 = 常亮，界面零闪烁） */

#define CMD_SVC_RELAY            1201  /* 继电器面板 */
#define CMD_SVC_FILE_SERVICE     1202  /* TFTP / NFS / Share */
#define CMD_SVC_BOARD_BUTTONS    1203
#define CMD_SVC_BIND             1211  /* 单路绑定编辑器（继电器按钮） */
#define CMD_SVC_CTL              1212  /* 控制面板：继电器 / 单路绑定 / 脚本按钮 */
#define CMD_SVC_SHARE            1213  /* Share 文件（共享目录浏览） */
#define CMD_SVC_TCP_FORWARD      1204  /* /tcp_forward/... */
#define CMD_SVC_TUNNEL           1205  /* /tunnel/... */
#define CMD_SVC_BTN_EDITOR       1206
#define CMD_SVC_SEND_FILE        1207  /* S35：发文件到设备（xmodem/ymodem/kermit/srec/zmodem/raw） */  /* S34：板卡按钮编辑器（真编辑 /boards?op=set_buttons） */
#define CMD_SVC_GLOBAL_CFG       1214  /* S67c：全局配置（基础表单 + 完整 JSON 原文） */

/* 1.4 帮助 */
#define CMD_HELP_CHECK_UPDATE    1301
#define CMD_HELP_ABOUT           1302

/* 1.4b S48：Alt 助记键打开自绘菜单条（v3 有系统菜单栏，自绘后 Alt+F/V/T/H 需要自己接）
 * 用 TranslateAccelerator 走线程级 ACCEL 表，焦点在子控件上也能触发 */
#define CMD_MNEMONIC_FILE        1311  /* Alt+F */
#define CMD_MNEMONIC_VIEW        1312  /* Alt+V */
#define CMD_MNEMONIC_TOOL        1313  /* Alt+T */
#define CMD_MNEMONIC_HELP        1314  /* Alt+H */

/* 1.5 S39：环境感知（串口热插拔监听 / 自动跟随运行中板卡）+ 发送按键序列
 * 与 1201..1207 的服务面共存，段尾追加不插队 */
#define CMD_TOOL_WATCH_TOGGLE    1208  /* 勾选：串口热插拔监听（3s 轮询 /serial/ports） */
#define CMD_TOOL_FOLLOW_TOGGLE   1209  /* 勾选：自动跟随运行中的板卡（/status 的 running） */
#define CMD_SVC_SEND_KEYS        1210  /* 发送按键序列…（POST /send_keys） */
/* 5.10 S37：自更新对话框（检查 / 二次确认 / 状态轮询）
 * 与 5401..5507 的「文件页」区间、5901..5902 的「上传目录」互不重叠 */
#define CMD_UPD_CHECK            5931
#define CMD_UPD_APPLY            5932
#define CMD_UPD_STOP             5933
#define CMD_UPD_CLOSE            5934
#define CMD_UPD_LAST             5934
#define CMD_UPD_CTX_VER          5941
#define CMD_UPD_CTX_STAT         5942
#define CMD_UPD_CTX_CLEAR        5943
#define CMD_UPD_CTX_LAST         5943
#define IDC_UPD_CUR              3851
#define IDC_UPD_LATEST           3852
#define IDC_UPD_BAR              3855
#define IDC_UPD_STATUS           3856
#define IDC_UPD_LOG              3860
#define IDC_UPD_TIP              3861
#define IDC_UPD_CHECK            3862
#define IDC_UPD_APPLY            3863
#define IDC_UPD_STOP             3864
#define IDC_UPD_CLOSE            3865

/* ============ 2. 工具栏（6 键 + 搜索框 + 提示） ============ */
#define IDC_TB_NEW               2001
#define IDC_TB_REFRESH           2002
#define IDC_TB_RECONNECT         2003
#define IDC_TB_DISCONNECT        2004
#define IDC_TB_CLEAR             2005
#define IDC_TB_COLLAPSE_LEFT     2006
#define IDC_TB_SEARCH            2010  /* 全局通道搜索框（Edit） */
#define IDC_TB_HINT              2011  /* 右端 "Ctrl+B / F5" 提示（静态） */
/* S61：顶栏服务入口 4 键（文件服务 / TCP 转发 / 隧道 / 继电器）—— 独立功能直接上菜单条 */
#define IDC_TB_SVC_FILE          2050
#define IDC_TB_SVC_TCPFWD        2051
#define IDC_TB_SVC_TUNNEL        2052
#define IDC_TB_SVC_RELAY         2053
#define IDC_TB_SVC_CONFIG        2054  /* S67c：全局配置入口（对齐网页顶栏「配置」） */

/* 3.1b S67c：全局配置对话框控件（独立 ID 段，避免和其它对话框撞 id） */
#define IDC_GC_ALIAS             3901
#define IDC_GC_HTTP              3902
#define IDC_GC_WORK              3903
#define IDC_GC_LOG               3904
#define IDC_GC_USER              3905
#define IDC_GC_PASS              3906
#define IDC_GC_BUFFER            3907
#define IDC_GC_LOG_EN            3908
#define IDC_GC_INB_PORT          3909
#define IDC_GC_INB_EN            3910
#define IDC_GC_CIDR              3911
#define IDC_GC_AUTO_DISC         3912
#define IDC_GC_BOARD_IP          3913
#define IDC_GC_AUTO_FOLLOW       3914
#define IDC_GC_AGENT_IP          3915
#define IDC_GC_CRED              3916
#define IDC_GC_RAW               3920
#define IDC_GC_SAVE              3921
#define IDC_GC_SAVE_RAW          3922
#define IDC_GC_REFRESH           3923
#define IDC_GC_CLOSE             3924
#define IDC_GC_HINT              3925
#define IDC_GC_TAB               3926  /* S76：配置中心 基础 / 详细 / 原始 JSON */
#define IDC_GC_DETAIL            3927
#define IDC_GC_D_BASIC           3928
#define IDC_GC_D_RAW             3929
#define IDC_GC_D_FILES           3930
#define IDC_GC_D_NET             3931
#define IDC_GC_D_CTL             3932
#define IDC_GC_REVEAL            3933  /* S90：原始 JSON 显示/隐藏敏感值 */
#define IDC_GC_D_SECTIONS        3934  /* 详细配置左侧分区 LISTBOX */
#define IDC_GC_D_SAVE            3935  /* 保存详细配置（当前分区） */
#define IDC_GC_D_FIELD0          4000  /* 详细分区字段 ID 起；依次占用 */

/* S77：上传到板目录/common 对话框（独立 ID 段） */
#define IDC_SU_DIR               3940
#define IDC_SU_FILE              3941
#define IDC_SU_BROWSE            3942
#define IDC_SU_SEND              3943
#define IDC_SU_CLOSE             3944
#define IDC_SU_STATUS            3945
#define IDC_SU_BAR               3946
#define IDC_SU_LOG               3947

/* ============ 3. 控件 ============ */
/* 3.1 左面板 */
#define IDC_TAB                  3001  /* SysTabControl32，三页 */
#define IDC_TAB_CHANNELS         3002
#define IDC_TAB_FILES            3003
#define IDC_TAB_DEVICES          3004

/* 通道页 */
#define IDC_CH_HOST_COMBO        3010  /* 主机下拉：本机 + 扫描到的远端 */
#define IDC_CH_HOST_DOT          3011  /* 主机 /health 小圆点 */
#define IDC_CH_SEARCH            3012
#define IDC_CH_LIST              3013  /* ListView(report)，按类型分组带计数 */
#define IDC_CH_COUNT             3014  /* 底部 "共 N 个通道" */

/* 文件页 */
#define IDC_FILE_TREE            3020
#define IDC_FILE_LIST            3021
#define IDC_FILE_BREADCRUMB      3022
#define IDC_FILE_PROGRESS        3023
#define IDC_FILE_MKDIR           3024
#define IDC_FILE_DELETE          3025
#define IDC_FILE_UPLOAD          3026
#define IDC_FILE_DOWNLOAD        3027
#define IDC_FILE_REFRESH         3028
#define IDC_FILE_NAME_EDIT       3029  /* S18：新建文件夹的 inline 名字输入（Enter 确定 / Esc 取消） */
#define IDC_FILE_UP              3036  /* S89：文件页路径栏「返回上级」 */

/* 网络设备页 */
#define IDC_DEV_LIST             3030
#define IDC_DEV_SCAN             3031
#define IDC_DEV_RANGE            3032  /* local / 192.168.1.0/24 / 单 IP */
#define IDC_DEV_TIMEOUT          3033  /* 0.5–10 s，默认 1.5 */
#define IDC_DEV_ADD_HOST         3034  /* 加入通道来源 */
#define IDC_DEV_COUNT            3035

/* 3.2 会话框（自上而下：标题行 → 板卡按钮条 → 终端） */
#define IDC_TERM_TITLE_NAME      3100  /* 通道名 · 类型（标题行左段） */
#define IDC_TERM_TITLE_META      3101  /* 设备/端口 · 115200 · shell */
#define IDC_TERM_TITLE_STATE     3102  /* 在线/断开 · WS · agent 锁 */
#define IDC_TERM_FOLLOW          3103  /* 跟随（勾选） */
#define IDC_TERM_COPY            3104
#define IDC_TERM_PASTE           3105
#define IDC_TERM_CLEAR           3106
#define IDC_TERM_FULLSCREEN      3107
#define IDC_TERM_MORE            3108  /* 「更多」弹出菜单锚点 */
#define IDC_TERM_ACTBAR          3110  /* 板卡按钮条容器（顶部，非底部） */
#define IDC_TERM_ACT_FIRST       3111  /* 动态按钮：3111 + i，i < 64 */
#define IDC_TERM_ACT_LAST        (IDC_TERM_ACT_FIRST + 63)
#define IDC_ACT_MORE             3190  /* S64：按钮超过 8 个时的「更多 ▾」 */
#define IDC_ACT_MORE_ITEM        3400  /* S64：更多菜单项 = 3400 + g_act_items 下标 */
#define IDC_TERM_VIEW            3120  /* SB_CLASS_TERM，自绘 */
#define IDC_ENC_COMBO            3191  /* S26：终端解码；禁止与 IDC_ACT_MORE 撞号（撞了点 UTF-8 会开「更多」） */
#define IDC_TERM_SCROLL          3121  /* 竖向滚动条（自绘可省） */
#define IDC_TERM_STATUS_HINT     3122  /* 底部无按钮条：仅一行极薄提示（可隐藏） */

/* 3.3 状态栏（4 段） */
#define IDC_STATUSBAR            3200
#define STAT_PART_SUMMARY        0     /* 通道 5 · 在线 3 · 断开 1 · uboot 1 */
#define STAT_PART_CURRENT        1     /* 当前：ok3568 · COM7 115200 · shell */
#define STAT_PART_ACTION         2     /* 按钮：重启 执行中 1.2s */
#define STAT_PART_LAST           3     /* 最近输出行 / 最近提示 */
#define STAT_PART_COUNT          4

/* 3.4 标题栏右端（版本 / WS / 丢弃行数，不挤状态栏） */
#define IDC_CAPTION_VER          3210
#define IDC_CAPTION_WS           3211
#define IDC_CAPTION_DROP         3212
#define IDC_CAPTION_LOCK         3213  /* agent 占用 · 剩余 Ns（R4） */

/* ============ 4. 定时器（全部 SetTimer 在 UI 线程） ============ */
#define TMR_HEALTH               4001  /* 1000 ms：GET /health 轮询（非阻塞，走 ApiClient） */
#define TMR_BOARDS               4002  /* 1000 ms：GET /boards + /status（窗口可见时） */
#define TMR_AGENT_STATE          4003  /* 1000 ms：GET /agent/state（R4 锁态） */
#define TMR_RENDER               4004  /* 16 ms：合并绘制（SB_FRAME_MS） */
#define TMR_PREFS_SAVE           4005  /* 5000 ms：ui_prefs.ini 落盘（脏才写） */
#define TMR_DEV_TIMEOUT          4006  /* 扫描超时，值来自 IDC_DEV_TIMEOUT */
#define TMR_ACTION_POLL          4007  /* 300 ms：板卡按钮执行态（/actions 回执） */

/* ============ 5. 弹出菜单（终端右键 26 项 + 「更多」+ 通道右键） ============ */
/* 5.1 终端右键（对齐 dashboard.html 2480–2520，共 26 项，顺序即菜单顺序） */
#define CMD_TERM_MENU_FIRST      5001
#define CMD_TERM_CLEAR           5001
#define CMD_TERM_DOWNLOAD        5002  /* GET /log/download */
#define CMD_TERM_LOAD_HISTORY    5003  /* loadHistory */
#define CMD_TERM_RECONNECT_LOG   5004  /* reconnectLog（WS 重连 + /log?since 补洞） */
#define CMD_TERM_DISP_ASCII      5005
#define CMD_TERM_DISP_HEX        5006
#define CMD_TERM_DISP_MIXED      5007
#define CMD_TERM_ECHO            5008  /* 本地回显开关（默认关） */
#define CMD_TERM_STTY_SANE       5009  /* stty sane 一键修复 */
#define CMD_TERM_TIMESTAMP       5010
#define CMD_TERM_DISK_LOG        5011  /* /log/disk */
#define CMD_TERM_FONT_UP         5012
#define CMD_TERM_FONT_DN         5013
#define CMD_TERM_FULLSCREEN      5014
#define CMD_TERM_FIND            5015
#define CMD_TERM_SENDFILE_XMODEM 5016
#define CMD_TERM_SENDFILE_YMODEM 5017
#define CMD_TERM_SENDFILE_KERMIT 5018
#define CMD_TERM_SENDFILE_SREC   5019
#define CMD_TERM_SENDFILE_ZMODEM 5020
#define CMD_TERM_SENDFILE_RAW    5021  /* 直接 /write 十六进制字节流 */
#define CMD_TERM_UPLOAD_BOARD    5022
#define CMD_TERM_UPLOAD_COMMON   5023
#define CMD_TERM_OPEN_CHANNEL    5024
#define CMD_TERM_CLOSE_CHANNEL   5025
#define CMD_TERM_COPY_SSH_CMD    5026
#define CMD_TERM_MENU_LAST       5026

/* 5.2 「更多」菜单（= 网页 term-more + 侧栏串口工具条，全部挂在会话框顶部右侧） */
#define CMD_MORE_FIRST           5101
#define CMD_MORE_SERIAL_APPLY    5101  /* 串口参数：波特率/数据位/校验/停止位/流控 应用保存 */
#define CMD_MORE_BREAK           5102
#define CMD_MORE_DTR_TOGGLE      5103
#define CMD_MORE_RTS_TOGGLE      5104
#define CMD_MORE_EOL_LF          5105  /* 行尾 LF / CR / CRLF 三选一 */
#define CMD_MORE_EOL_CR          5106
#define CMD_MORE_EOL_CRLF        5107
#define CMD_MORE_ENC_UTF8        5108  /* UTF-8 / GBK / Latin-1 */
#define CMD_MORE_ENC_GBK         5109
#define CMD_MORE_ENC_LATIN1      5110
#define CMD_MORE_CONSOLE_USER    5111  /* console 用户切换 */
#define CMD_MORE_MACRO_EDIT      5112  /* 宏指令（A 方案：子菜单，按通道一份） */
#define CMD_MORE_MACRO_FIRST     5120  /* 动态宏项：5120 + i，i < 16 */
#define CMD_MORE_MACRO_LAST      (CMD_MORE_MACRO_FIRST + 15)

/* 5.3 通道列表右键（§4.2 ① 动作列） */
#define CMD_CH_FIRST             5201
#define CMD_CH_OPEN_SERIAL       5201
#define CMD_CH_CLOSE_SERIAL      5202
#define CMD_CH_RECONNECT         5203
#define CMD_CH_SERIAL_PARAMS     5204
#define CMD_CH_TIMESTAMP         5205
#define CMD_CH_DISK_LOG          5206
#define CMD_CH_COPY_SSH          5207
#define CMD_CH_EDIT              5208
#define CMD_CH_DELETE            5209
#define CMD_CH_ACTIVATE          5210  /* S31：在此通道开终端 */
#define CMD_CH_BATCH_OPEN        5211  /* S31：批量全部打开串口 */
#define CMD_CH_BATCH_CLOSE       5212
#define CMD_CH_OPEN_FILES        5213  /* S47：打开 SFTP（切到文件页，对齐 v3 右键「打开 SFTP」） */
#define CMD_CH_RELOAD_CONFIG     5214  /* S47：重新加载配置（对齐 v3 右键「重载配置」） */
/* S63c：会话头第二行开关面撤掉，串口动作搬进通道右键（用户口径：跟通道相关的放通道菜单里） */
#define CMD_CH_DTR               5215
#define CMD_CH_RTS               5216
#define CMD_CH_BREAK             5217
#define CMD_CH_EOL_LF            5218
#define CMD_CH_EOL_CR            5219
#define CMD_CH_EOL_CRLF          5220
#define CMD_CH_SER_OPEN          5221  /* S63c：打开串口（连接设备），原会话头「开/关」按钮 */
#define CMD_CH_SER_CLOSE         5222  /* S63c：关闭串口 */
#define CMD_CH_SER_RECONNECT     5223  /* S63c：重新连串口设备，原会话头「重连」按钮 */
#define CMD_CH_INBOUND           5224  /* 查看入站地址 / 入站 SSH 访问方式 */
#define CMD_CH_LAST              5224

/* 5.4 网络设备列表右键 */
#define CMD_DEV_FIRST            5301
#define CMD_DEV_COPY_SSH         5301
#define CMD_DEV_OPEN_BROWSER     5302
#define CMD_DEV_REMOVE           5303
#define CMD_DEV_SET_SOURCE       5304  /* 设为通道来源（默认本机） */
#define CMD_DEV_COPY_ADDR        5305  /* S31：复制 IP:端口 */
#define CMD_DEV_OPEN_TCPFWD      5306  /* S31：打开 TCP 转发面板 */
#define CMD_DEV_REFRESH          5307  /* S31：刷新网络设备（/tftp/ips + /tcp_forward/status） */
#define CMD_DEV_REMOVE_SOURCE    5308  /* 从通道来源下拉移除该 IP */
#define CMD_DEV_LAST             5308

/* 5.5 文件页右键 */
#define CMD_FILE_CTX_FIRST       5401
#define CMD_FILE_CTX_UPLOAD      5401
#define CMD_FILE_CTX_DOWNLOAD    5402
#define CMD_FILE_CTX_MKDIR       5403
#define CMD_FILE_CTX_DELETE      5404
#define CMD_FILE_CTX_MD5         5405
#define CMD_FILE_CTX_OPEN_EXPL   5406
#define CMD_FILE_CTX_OPEN        5407
#define CMD_FILE_CTX_RENAME      5408
#define CMD_FILE_CTX_LAST        5408
/* S36：上传到「当前通道目录 / common」（不能落进 5401..5507 那段文件页判定） */
#define CMD_FILE_UPLOAD_BOARD    5901
#define CMD_FILE_UPLOAD_COMMON   5902

/* 5.9 S31：编辑器 / 主机下拉 / 服务面板列表右键（只做真能执行的动作）
 * 注意：不能落在 5401..5507 —— 文件页分支用 `CMD_FILE_CTX_LAST + 101` 判定，
 * 曾把 5501/5502 与「文件刷新/返回上级」撞在一起（S31 套件抓到：右键全选/清空无反应）。 */
#define CMD_ED_UNDO              5601
#define CMD_ED_CUT               5602
#define CMD_ED_COPY              5603
#define CMD_ED_PASTE             5604
#define CMD_ED_SELECT_ALL        5605
#define CMD_ED_CLEAR             5606
#define CMD_ED_LAST              5606

#define CMD_HOST_REFRESH         5611  /* 重新探活当前主机来源 */
#define CMD_HOST_COPY            5612  /* 复制当前来源 addr:port */
#define CMD_HOST_CONFIG          5613  /* 打开 hosts.json（可编辑远程工具主机） */
#define CMD_HOST_REMOVE          5614  /* 移除当前通道来源（本机 loopback 不可删） */
#define CMD_HOST_LAST            5614

#define CMD_SVC_CTX_NAME         5621  /* 服务面板：复制服务名 */
#define CMD_SVC_CTX_REFRESH      5622
#define CMD_SVC_CTX_BODY         5623  /* 复制右侧状态文本 */
#define CMD_SVC_CTX_LAST         5623
/* S34：按钮编辑器列表右键（5701..5705） */
#define CMD_BE_UP                5701
#define CMD_BE_DOWN              5702
#define CMD_BE_COPY_ID           5703
#define CMD_BE_COPY_SCRIPT       5704
#define CMD_BE_DEL               5705
#define CMD_BE_LAST              5705
/* S35：发文件到设备按钮/右键（5801..5813） */
#define CMD_SF_SEND              5801
#define CMD_SF_STOP              5802
#define CMD_SF_BROWSE            5803
#define CMD_SF_CLOSE             5804
#define CMD_SF_LAST              5804
#define CMD_SF_CTX_PATH          5811
#define CMD_SF_CTX_BROWSE        5812
#define CMD_SF_CTX_CLEAR         5813
#define CMD_SF_CTX_LAST          5813

/* 5.6 S19 通道参数对话框（模型窗口：桥接可枚举、可驱动） */
#define IDC_CD_TITLE             3501
#define IDC_CD_NAME              3502
#define IDC_CD_TYPE              3503
#define IDC_CD_DEVICE            3504
#define IDC_CD_BAUD              3505
#define IDC_CD_BITS              3506
#define IDC_CD_PARITY            3507
#define IDC_CD_STOP              3508
#define IDC_CD_FLOW              3509
#define IDC_CD_HOST              3510
#define IDC_CD_TPORT             3511
#define IDC_CD_USER              3512
#define IDC_CD_PASS              3513
#define IDC_CD_PORT              3514
#define IDC_CD_ENABLE            3515
#define IDC_CD_DISC              3516
#define IDC_CD_HINT              3517
#define IDC_CD_CHPASS            3522
#define IDC_CD_TIMESTAMP         3523
#define IDC_CD_LINEENDING        3524
#define IDC_CD_ENCODING          3525
#define IDC_CD_DTR               3526
#define IDC_CD_RTS               3527
#define IDC_CD_AUTOOPEN          3528
#define IDC_CD_SAVE              3520
#define IDC_CD_CANCEL            3521

/* 5.7 S20 串口开关面（会话头第二行；子窗口挂在终端上，随终端裁剪） */
#define IDC_SER_LE               3601  /* 行尾 LF / CR / CRLF */
#define IDC_SER_DTR              3602
#define IDC_SER_RTS              3603
#define IDC_SER_BRK              3604
#define IDC_SER_TS               3605
#define IDC_SER_DISK             3606
#define IDC_SER_POWER            3607  /* 打开 / 关闭串口（按 running 反着说） */
#define IDC_SER_RECON            3608

/* 5.8 S22 服务面面板（继电器 / TFTP / NFS / TCP 转发 / 隧道 / 板卡按钮） */
#define IDC_SVC_LIST             3701
#define IDC_SVC_TEXT             3702
#define IDC_SVC_REFRESH          3703
#define IDC_SVC_COPY             3704  /* NFS：复制挂载命令；TFTP：打开共享目录按钮另算 */
#define IDC_SVC_OPEN             3705  /* TFTP：在资源管理器中打开共享目录 */
#define IDC_SVC_CLOSE            3706
#define IDC_SVC_CHK1             3707  /* 按分区变成：TFTP 启用 / NFS 启用 / TCP 转发启用 */
#define IDC_SVC_CHK2             3708  /* 仅 TFTP：允许写入 */
/* S66：继电器配置表单（只写 /relays 配置，不碰继电器输出） */
#define IDC_SVC_R_SEL            3710  /* 已有继电器设备下拉 */
#define IDC_SVC_R_NAME           3711  /* 设备名（新建/改名用） */
#define IDC_SVC_R_PORT           3712  /* Windows 串口，如 COM4 */
#define IDC_SVC_R_CH             3713  /* 通道数 */
#define IDC_SVC_R_BAUD           3714  /* 波特率 */
#define IDC_SVC_R_DELAY          3715  /* 写后延时 ms */
#define IDC_SVC_R_EN             3716  /* 启用 */
#define IDC_SVC_R_SAVE           3717  /* 保存到后端 */
#define IDC_SVC_R_LOAD           3718  /* 从后端读回表单 */
#define IDC_SVC_R_LAB0           3719
#define IDC_SVC_R_TEST           3720  /* 测试通断（真驱动一次脉冲，会弹确认） */
#define IDC_SVC_R_LPORT          3721  /* Linux 串口（下拉，可留空） */
#define IDC_SVC_R_IO             3722  /* io_inverted */
#define IDC_SVC_R_TCH            3723  /* 测试通道 */
#define IDC_SVC_R_ON             3724  /* 测 ON */
#define IDC_SVC_R_OFF            3725  /* 测 OFF */
#define IDC_SVC_R_PULSE          3726  /* 测脉冲 */
#define IDC_SVC_R_DEL            3727  /* 删除设备 */
#define IDC_SVC_R_LAB5           3728
#define IDC_SVC_R_LAB6           3729
/* S68：TFTP/NFS/TCP/隧道详细参数表单（3780..3799） */
#define IDC_SVC_F1               3780
#define IDC_SVC_F2               3781
#define IDC_SVC_F3               3782
#define IDC_SVC_F4               3783
#define IDC_SVC_F5               3784
#define IDC_SVC_F6               3785
#define IDC_SVC_F7               3786
#define IDC_SVC_F8               3787
#define IDC_SVC_FC1              3788
#define IDC_SVC_FC2              3789
#define IDC_SVC_FC3              3790
#define IDC_SVC_FC4              3791
#define IDC_SVC_FSAVE            3792
#define IDC_SVC_FSTART           3793
#define IDC_SVC_FSTOP            3794
#define IDC_SVC_F9               3795
#define IDC_SVC_F10              3796
#define IDC_SVC_F11              3797
/* S33：宏指令面板（pid 3701..3708 已被服务面占用，这里用 3801..3807） */
#define IDC_MACRO_EDIT           3801
#define IDC_MACRO_DELAY          3802
#define IDC_MACRO_RUN            3803
#define IDC_MACRO_STOP           3804
#define IDC_MACRO_TIP            3805
#define IDC_MACRO_STATUS         3806
#define IDC_MACRO_CLOSE          3807
/* S34：板卡按钮编辑器（3811..3822） */
#define IDC_BE_BOARD             3811
#define IDC_BE_LIST              3812
#define IDC_BE_ID                3813
#define IDC_BE_LABEL             3814
#define IDC_BE_EN                3815
#define IDC_BE_SCRIPT            3816
#define IDC_BE_NOTE              3817
#define IDC_BE_REFRESH           3818
#define IDC_BE_NEW               3819
#define IDC_BE_DEL               3820
#define IDC_BE_SAVE              3821
#define IDC_BE_CLOSE             3822
#define IDC_BE_CMDMODE           3823
#define IDC_BE_RUN               3824
#define IDC_BE_DELAY             3825
#define IDC_BE_TEST              3850
#define IDC_BE_PRESET            3851
#define CMD_BE_P_LOGIN           3852
#define CMD_BE_P_UBOOT           3853
#define CMD_BE_P_UPGRADE         3854
#define CMD_BE_P_UPMODE          3855
/* S66：单路绑定编辑器 */
#define IDC_BE2_BOARD            3830
#define IDC_BE2_LIST             3831
#define IDC_BE2_ID               3832
#define IDC_BE2_LABEL            3833
#define IDC_BE2_RELAY            3834
#define IDC_BE2_CH               3835
#define IDC_BE2_MODE             3836
#define IDC_BE2_HOLD             3837
#define IDC_BE2_POL              3838
#define IDC_BE2_EN               3839
#define IDC_BE2_Q_ON             3840
#define IDC_BE2_Q_OFF            3841
#define IDC_BE2_Q_REBOOT         3842
#define IDC_BE2_TEST             3843
#define IDC_BE2_SAVE             3844
#define IDC_BE2_REFRESH          3845
#define IDC_BE2_NOTE             3846
#define IDC_BE2_L1              3848
#define IDC_BE2_L2              3849
#define IDC_BE2_L3              3856
#define IDC_BE2_CTX_EDIT          3860
#define IDC_BE2_CTX_TEST          3861
#define IDC_BE2_CTX_TOGGLE        3862
#define IDC_BE2_CTX_DEL           3863
#define IDC_CTL_TAB              3870
#define IDC_SH_PATH               3880
#define IDC_SH_LIST               3881
#define IDC_SH_NEWDIR             3882
#define IDC_SH_REFRESH            3883
#define IDC_SH_UP                 3884
#define IDC_SH_MKDIR              3885
#define IDC_SH_UPLOAD             3886
#define IDC_SH_DOWNLOAD           3887
#define IDC_SH_DEL                3888
#define IDC_SH_NOTE               3889
#define IDC_SH_OPEN               3890
#define IDC_SH_RENAME             3891
#define IDC_BE2_CLOSE            3847
/* S39：发送按键序列面板（3870..3882） */
#define CMD_SEQ_SEND             5951
#define CMD_SEQ_CLEAR            5952
#define CMD_SEQ_CLOSE            5953
#define CMD_SEQ_LAST             5953
#define CMD_SEQ_CTX_COPY_KEYS    5961  /* 复制序列文本 */
#define CMD_SEQ_CTX_COPY_CMD     5962  /* 复制等价命令说明 */
#define CMD_SEQ_CTX_CLEAR        5963  /* 清空输入 */
#define CMD_SEQ_CTX_LAST         5963
#define IDC_SEQ_KEYS             3870
#define IDC_SEQ_DUR              3871
#define IDC_SEQ_INT              3872
#define IDC_SEQ_TIP              3873
#define IDC_SEQ_STATUS           3874
#define IDC_SEQ_SEND             3875
#define IDC_SEQ_CLEAR            3876
#define IDC_SEQ_CLOSE            3877
#define IDC_SEQ_L1               3880  /* 标签：按键序列 */
#define IDC_SEQ_L2               3881  /* 标签：时长 */
#define IDC_SEQ_L3               3882  /* 标签：间隔 */
#define IDC_SEQ_ONCE             3883  /* 复选：只发一次（S87 默认） */
/* S35：发文件到设备（六协议 + 进度）（3830..3841） */
#define IDC_SF_CHAN              3830
#define IDC_SF_PROTO             3831
#define IDC_SF_FILE              3832
#define IDC_SF_BROWSE            3833
#define IDC_SF_TIMEOUT           3834
#define IDC_SF_BAR               3835
#define IDC_SF_STATUS            3836
#define IDC_SF_SEND              3837
#define IDC_SF_STOP              3838
#define IDC_SF_CLOSE             3839
#define IDC_SF_TIP               3840
#define IDC_SF_LOG               3841

/* ============ 6. 布局度量（96 dpi 基准；DPI 缩放 = MulDiv(v, dpi, 96)） ============ */
#define LAY_TOOLBAR_H            34
#define LAY_TAB_H                26
#define LAY_TITLE_H              26    /* 会话框标题行 */
#define LAY_ACTBAR_H             30    /* 板卡按钮条（顶部） */
#define LAY_STATUSBAR_H          24
#define LAY_LEFT_DEFAULT_W       272
#define LAY_LEFT_MIN_W           200
#define LAY_LEFT_MAX_W           420
#define LAY_LEFT_COLLAPSED_W     0
#define LAY_SPLITTER_W           4
#define LAY_TERM_PAD             6
#define LAY_ACT_BTN_MIN_W        72
#define LAY_ACT_BTN_MAX_W        160
#define LAY_TOOLBTN_W            84
#define LAY_SEARCH_W             220

/* ============ 7. 状态栏第 3 段（按钮执行态）的四值口径 ============ */
typedef enum {
    SB_ACT_IDLE = 0,      /* 未触发 */
    SB_ACT_RUNNING,       /* 按钮：重启 执行中 1.2s */
    SB_ACT_OK,            /* 完成 */
    SB_ACT_FAILED,        /* 失败（附 HTTP 码或错误码） */
} SbActState;

/* ============ 8. 三页签页序号（TabCtrl GetCurSel） ============ */
#define TAB_CHANNELS             0
#define TAB_FILES                1
#define TAB_DEVICES              2
#define TAB_COUNT                3

/* ============ 9. 通道列表列（ListView report，§4.2 ①） ============ */
#define CHCOL_NAME               0
#define CHCOL_KIND               1
#define CHCOL_DEVICE             2
#define CHCOL_BAUD_OR_PORT       3
#define CHCOL_CONNECTED          4
#define CHCOL_TERMINAL           5
#define CHCOL_ENABLED            6
#define CHCOL_COUNT              7

/* ============ 10. 网络设备列 ============ */
#define DEVCOL_IP                0
#define DEVCOL_PORT              1
#define DEVCOL_VERSION           2
#define DEVCOL_BOARDS            3
#define DEVCOL_BOARD_NAMES       4
#define DEVCOL_IS_LOCAL          5
#define DEVCOL_ACTIVE            6
#define DEVCOL_COUNT             7

/* ============ 11. 文件列 ============ */
#define FILECOL_NAME             0
#define FILECOL_SIZE             1
#define FILECOL_MTIME            2
#define FILECOL_COUNT            3

#endif /* SB_DESKTOP_APP_IDS_H */