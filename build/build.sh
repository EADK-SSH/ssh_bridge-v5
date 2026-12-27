#!/bin/sh
# EADK SSH Bridge v5 构建脚本（Linux / macOS / Git Bash）
# 用法: sh build/build.sh [all|win|linux|test|clean]   默认 all = 两个平台都编
# 产物默认输出到源码仓库之外：<repo>/../ssh-bridge-v5_work/output（可用 SBV5_OUT 覆盖）。
# 固定 CGO_ENABLED=0：Linux 产物纯静态（无 glibc / 无 .so），Windows 产物不依赖任何 DLL。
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
  echo "[build] windows/amd64 版本 $VER"
  GOOS=windows GOARCH=amd64 "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/ssh_bridge_manager.exe" ./cmd/ssh_bridge_manager
}

build_linux() {
  echo "[build] linux/${GOARCH:-amd64} 版本 $VER"
  mkdir -p "$OUT/linux"
  GOOS=linux GOARCH="${GOARCH:-amd64}" "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$OUT/linux/ssh_bridge_manager" ./cmd/ssh_bridge_manager
  "$GO" run ./tools/checkstatic "$OUT/linux/ssh_bridge_manager"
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