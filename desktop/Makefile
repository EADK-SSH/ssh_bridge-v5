# desktop — ssh_bridge_desktop.exe（Windows 托盘启动器，纯 Win32，零运行时依赖）
# 仅提供：启动打开工具主页、常驻托盘、托盘菜单（打开主页 / 打开 Agent 接口 / 开机自启 / 退出）。
# Build: mingw32-make -C desktop

CXX ?= g++
WINDRES ?= windres
MINGW ?= C:/msys64/mingw64
ROOT := ..
OUTDIR ?= $(ROOT)/../ssh-bridge-v5_work/output
BUILDDIR := $(OUTDIR)/.desktop-build
APP := $(OUTDIR)/ssh_bridge_desktop.exe
RES := $(BUILDDIR)/desktop_res.o
SB_DESKTOP_VERSION ?= dev

CXXFLAGS ?= -O2 -Wall -Wextra -std=c++17 -D_WIN32_WINNT=0x0A00 -DUNICODE -D_UNICODE \
	-finput-charset=UTF-8 -fexec-charset=UTF-8 -I. -I$(BUILDDIR)

LIBS := -mwindows -municode -static -lwinhttp -ladvapi32 -lshell32 -luser32 -lgdi32 -lole32

.PHONY: all clean dirs

all: dirs $(APP)

dirs:
	@mkdir -p $(BUILDDIR) $(dir $(APP))

$(BUILDDIR)/desktop_version.h: | dirs
	@printf '#ifndef SB_DESKTOP_VERSION\n#define SB_DESKTOP_VERSION L"%s"\n#endif\n' "$(SB_DESKTOP_VERSION)" > $@

$(BUILDDIR)/main.o: src/main.cpp desktop_res.h $(BUILDDIR)/desktop_version.h | dirs
	$(CXX) $(CXXFLAGS) -c -o $@ $<

$(RES): desktop.rc ssh_bridge_desktop.ico desktop_res.h sb_desktop.manifest | dirs
	$(WINDRES) -I. -O coff -o $(RES) desktop.rc

$(APP): $(BUILDDIR)/main.o $(RES) | dirs
	$(CXX) $(BUILDDIR)/main.o $(RES) -o $@ $(LIBS)

clean:
	-rm -rf $(BUILDDIR)
	-rm -f $(APP)