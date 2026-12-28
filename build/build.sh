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
  STAGE="$OUT/.stage-windows-$ALABEL"
  rm -rf "$STAGE"; mkdir -p "$STAGE"
  cp "$OUT/ssh_bridge_manager.exe" "$OUT/ssh_bridge_updater.exe" "$OUT/eadk-tunnel.exe" "$OUT/eadk-nfsd.exe" "$STAGE/"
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