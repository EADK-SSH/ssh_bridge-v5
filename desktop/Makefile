# desktop — ssh_bridge_desktop.exe（原生 Win32 桌面 IDE / UI Bridge）
# Build: mingw32-make -C desktop
# 与 Manager/Updater/Tunnel/NFSD 共享构建版本；输出到 <work>/output（SBV5_OUT 可覆盖）。

CXX ?= g++
CC ?= gcc
WINDRES ?= windres
MINGW ?= C:/msys64/mingw64
ROOT := ..
OUTDIR ?= $(ROOT)/../ssh-bridge-v5_work/output
BUILDDIR := $(OUTDIR)/.desktop-build
APP := $(OUTDIR)/ssh_bridge_desktop.exe
RES := $(BUILDDIR)/desktop_res.o
BRIDGE_DEF := -DUI_BRIDGE_ENABLE
SB_DESKTOP_VERSION ?= dev

CXXFLAGS ?= -O2 -Wall -Wextra -std=c++17 -D_WIN32_WINNT=0x0A00 -DUNICODE -D_UNICODE $(BRIDGE_DEF) \
	-finput-charset=UTF-8 -fexec-charset=UTF-8 \
	-I. -Inative -Iinclude -I$(BUILDDIR) -I$(MINGW)/include/cjson

# 桥接层是 C：不要用 C++ 规则编（mongoose 4 万行，C++ 化会炸）
CFLAGS ?= -O2 -Wall -Wno-unused-variable -Wno-cpp -Wno-unknown-pragmas \
	-D_WIN32_WINNT=0x0A00 -DUNICODE -D_UNICODE $(BRIDGE_DEF) \
	-finput-charset=UTF-8 -fexec-charset=UTF-8 \
	-Iinclude -Ithird_party/mongoose -I$(MINGW)/include -I$(MINGW)/include/cjson

LIBS := -mwindows -municode -static \
	-lwinhttp -lcomctl32 -lcomdlg32 -lshlwapi -lwinmm \
	-lgdiplus -lgdi32 -luser32 -lversion -ladvapi32 -lshell32 \
	-lole32 -loleaut32 -lws2_32 -liphlpapi -lcjson -lm

CPP_OBJ := $(BUILDDIR)/app_main.o $(BUILDDIR)/config.o $(BUILDDIR)/supervisor.o \
	$(BUILDDIR)/main_window.o $(BUILDDIR)/sb_theme.o $(BUILDDIR)/ws_log.o \
	$(BUILDDIR)/lan_scan.o
C_OBJ := $(BUILDDIR)/win_ui_bridge.o $(BUILDDIR)/mongoose.o $(BUILDDIR)/config_schema.o
OBJ := $(CPP_OBJ) $(C_OBJ)

.PHONY: all clean dirs

all: dirs $(APP)

dirs:
	@mkdir -p $(BUILDDIR) $(dir $(APP))

$(BUILDDIR)/desktop_version.h: | dirs
	@printf '#ifndef SB_DESKTOP_VERSION\n#define SB_DESKTOP_VERSION L"%s"\n#endif\n' "$(SB_DESKTOP_VERSION)" > $@

$(BUILDDIR)/app_main.o: native/app/app_main.cpp $(BUILDDIR)/desktop_version.h | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(BUILDDIR)/config.o: native/app/config.cpp | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(BUILDDIR)/supervisor.o: native/app/supervisor.cpp | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(BUILDDIR)/main_window.o: native/ui/main_window.cpp $(BUILDDIR)/desktop_version.h native/ui/global_cfg.inc $(wildcard native/ui/parts/*.inc) | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(BUILDDIR)/sb_theme.o: native/ui/sb_theme.cpp | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(BUILDDIR)/ws_log.o: native/net/ws_log.cpp | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(BUILDDIR)/lan_scan.o: native/net/lan_scan.cpp native/net/lan_scan.h | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(BUILDDIR)/win_ui_bridge.o: native/bridge/win_ui_bridge.c | dirs
	$(CC) $(CFLAGS) -c -o $@ $<

$(BUILDDIR)/mongoose.o: third_party/mongoose/mongoose.c | dirs
	$(CC) $(CFLAGS) -c -o $@ $<

$(BUILDDIR)/config_schema.o: schema/config_schema.c include/config_schema.h | dirs
	$(CC) $(CFLAGS) -c -o $@ $<

$(RES): desktop.rc ssh_bridge_desktop.ico desktop_res.h | dirs
	$(WINDRES) -I. -O coff -o $(RES) desktop.rc

$(APP): $(OBJ) $(RES) | dirs
	$(CXX) $(OBJ) $(RES) -o $@ $(LIBS)

clean:
	-rm -rf $(BUILDDIR)
	-rm -f $(APP)
