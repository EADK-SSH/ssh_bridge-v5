# EADK SSH Bridge v5 便捷入口（Linux / macOS；Windows 请用 build\build.bat）
# 产物输出到源码仓库之外：$(OUT)，默认 ../ssh-bridge-v5_work/output
OUT ?= $(abspath ../ssh-bridge-v5_work/output)

.PHONY: all build test linux win clean

all: build

build:
	SBV5_OUT="$(OUT)" sh build/build.sh all

linux:
	SBV5_OUT="$(OUT)" sh build/build.sh linux

win:
	SBV5_OUT="$(OUT)" sh build/build.sh win

test:
	CGO_ENABLED=0 go test ./...

clean:
	rm -rf "$(OUT)"