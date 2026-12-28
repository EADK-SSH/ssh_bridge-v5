#!/bin/sh
# EADK SSH Bridge v5 构建脚本（Linux / macOS / Git Bash）
# 用法: sh build/build.sh [all|win|linux|test|clean]   默认 all = 两个平台都编
# 产物默认输出到源码仓库之外：<repo>/../ssh-bridge-v5_work/output（可用 SBV5_OUT 覆盖）。
# 固定 CGO_ENABLED=0：Linux 产物纯静态（无 glibc / 无 .so），Windows 产物不依赖任何 DLL。
# 每次构建产出 Manager/Updater/Tunnel/NFSD 四个同版本二进制，并打包发布 zip（设计文档 §12.1）。
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
GO="${GO:-go}"
TARGET="${1:-all}"
OUT="${SBV5_OUT:-$ROOT/../ssh-bridge-v5_work/output}"

case "$TARGET" in
  clean)
    rm -rf "$OUT"
    exit 0
    ;;
  test)
    CGO_ENABLED=0 "$GO" test ./...
    exit $?
    ;;
esac

VER="$(date -u +%Y%m%d-%H%M%S)"
EPOCH="$(date -u +%s)"
BUILDU="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X ssh-bridge-v5/core/version.Version=$VER -X ssh-bridge-v5/core/version.BuildUTC=$BUILDU -X ssh-bridge-v5/core/version.BuildEpochRaw=$EPOCH"
export CGO_ENABLED=0
mkdir -p "$OUT"

build_win() {
  ARCH="${GOARCH:-amd64}"
  case "$ARCH" in amd64) ALABEL=x64 ;; *) ALABEL="$ARCH" ;; esac
  echo "[build] windows/$ARCH 版本 $VER"
  GOOS=windows GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/ssh_bridge_manager.exe" ./cmd/ssh_bridge_manager
  GOOS=windows GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/ssh_bridge_updater.exe" ./cmd/ssh_bridge_updater
  GOOS=windows GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/eadk-tunnel.exe" ./cmd/eadk-tunnel
  GOOS=windows GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/eadk-nfsd.exe" ./cmd/eadk-nfsd
  # Windows 原生桌面端（MinGW Win32，全静态）；Windows 发布 zip 必须包含同版本 ssh_bridge_desktop.exe。
  MINGW="${MINGW:-C:/msys64/mingw64}"
  if [ -x "$MINGW/bin/mingw32-make.exe" ]; then
    DESK_MAKE="$MINGW/bin/mingw32-make.exe"
  elif command -v mingw32-make >/dev/null 2>&1; then
    DESK_MAKE="$(command -v mingw32-make)"
  elif command -v x86_64-w64-mingw32-g++ >/dev/null 2>&1; then
    DESK_MAKE="$(command -v make)"
    [ -d /usr/x86_64-w64-mingw32/include ] && MINGW=/usr/x86_64-w64-mingw32
  else
    echo "[build] 缺少 MinGW 桌面端工具链（需要 mingw32-make 与 Win32 C++ 编译器）；Windows 完整发布请在 Windows 上运行 build\\build.bat win" >&2
    exit 1
  fi
  if [ -x "$MINGW/bin/mingw32-make.exe" ]; then
    export PATH="$MINGW/bin:/c/msys64/usr/bin:$PATH"
  fi
  if [ -f "C:/msys64/usr/bin/sh.exe" ]; then DESK_SHELL="C:/msys64/usr/bin/sh.exe"; else DESK_SHELL="sh"; fi
  OUT_MAKE="$OUT"
  if command -v cygpath >/dev/null 2>&1; then OUT_MAKE="$(cygpath -m "$OUT")"; fi
  rm -f "$OUT/.desktop-build/desktop_version.h"
  echo "[build] windows desktop $VER"
  "$GO" run ./tools/genschema
  "$DESK_MAKE" -C desktop -j2 SHELL="$DESK_SHELL" OUTDIR="$OUT_MAKE" SB_DESKTOP_VERSION="$VER" \
    MINGW="$MINGW"
  STAGE="$OUT/.stage-windows-$ALABEL"
  rm -rf "$STAGE"; mkdir -p "$STAGE"
  cp "$OUT/ssh_bridge_manager.exe" "$OUT/ssh_bridge_updater.exe" "$OUT/eadk-tunnel.exe" "$OUT/eadk-nfsd.exe" \
     "$OUT/ssh_bridge_desktop.exe" "$STAGE/"
  "$GO" run ./tools/packrelease -dir "$STAGE" -platform windows -arch "$ALABEL" -version "$VER" \
    -out "$OUT/ssh_bridge_manager-windows-$ALABEL-$VER.zip"
  rm -rf "$STAGE"
}

build_linux() {
  ARCH="${GOARCH:-amd64}"
  case "$ARCH" in amd64) ALABEL=x64 ;; *) ALABEL="$ARCH" ;; esac
  echo "[build] linux/$ARCH 版本 $VER"
  mkdir -p "$OUT/linux"
  GOOS=linux GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/linux/ssh_bridge_manager" ./cmd/ssh_bridge_manager
  GOOS=linux GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/linux/ssh_bridge_updater" ./cmd/ssh_bridge_updater
  GOOS=linux GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/linux/eadk-tunnel" ./cmd/eadk-tunnel
  GOOS=linux GOARCH="$ARCH" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/linux/eadk-nfsd" ./cmd/eadk-nfsd
  for b in ssh_bridge_manager ssh_bridge_updater eadk-tunnel eadk-nfsd; do
    "$GO" run ./tools/checkstatic "$OUT/linux/$b"
  done
  STAGE="$OUT/.stage-linux-$ALABEL"
  rm -rf "$STAGE"; mkdir -p "$STAGE"
  cp "$OUT/linux/ssh_bridge_manager" "$OUT/linux/ssh_bridge_updater" "$OUT/linux/eadk-tunnel" "$OUT/linux/eadk-nfsd" "$STAGE/"
  "$GO" run ./tools/packrelease -dir "$STAGE" -platform linux -arch "$ALABEL" -version "$VER" \
    -out "$OUT/ssh_bridge_manager-linux-$ALABEL-$VER.zip"
  rm -rf "$STAGE"
}

case "$TARGET" in
  win) build_win ;;
  linux) build_linux ;;
  all)
    build_win
    build_linux
    ;;
  *)
    echo "未知目标: $TARGET （可用: all|win|linux|test|clean）" >&2
    exit 2
    ;;
esac
echo "[build] 完成：版本 $VER  out=$OUT"