#!/usr/bin/env bash
# 构建 HyperV 内网穿透服务端（Linux / Windows）。
# 用法: VERSION=0.1.0 ./tunnelserver/build.sh
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-0.1.0}"
OUT="${OUT:-dist/tunnelserver}"
mkdir -p "$OUT"

build() {
  local goos="$1" goarch="$2" name="$3"
  echo "building $name"
  GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o "$OUT/$name" ./tunnelserver
}

build linux amd64 hv-tunnelserver-linux-amd64
build linux arm64 hv-tunnelserver-linux-arm64
build windows amd64 hv-tunnelserver-windows-amd64.exe
build windows arm64 hv-tunnelserver-windows-arm64.exe

cp tunnelserver/README.md "$OUT/README.md"
echo "输出目录: $OUT"
