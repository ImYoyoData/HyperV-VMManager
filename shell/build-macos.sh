#!/usr/bin/env bash
# 编译 Hyper-V 网页控制台套壳（macOS）。
#
# 在 macOS 上运行，需要 Xcode Command Line Tools（cgo + codesign + hdiutil）。
# 同时产出 x64 和 arm64 两个 DMG，未签名，首次打开需要右键「打开」。
set -euo pipefail

VERSION="${1:-0.0.0}"
VERSION="${VERSION#v}"

SHELL_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SHELL_DIR/.." && pwd)"
OUT="${2:-$SHELL_DIR/dist}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"

if [ "$(uname -s)" != "Darwin" ]; then
  echo "macOS 套壳只能在 macOS 上编译" >&2
  exit 1
fi

ICON_PNG="$SHELL_DIR/build/icon.png"
if [ ! -f "$ICON_PNG" ]; then
  echo "缺少图标：$ICON_PNG" >&2
  exit 1
fi

WORK="$OUT/.shell-build"
rm -rf "$WORK"
mkdir -p "$WORK"

# 从 1024x1024 的 PNG 生成 .icns。
ICONSET="$WORK/icons.iconset"
mkdir -p "$ICONSET"
for size in 16 32 128 256 512; do
  double=$((size * 2))
  sips -z "$size" "$size" "$ICON_PNG" --out "$ICONSET/icon_${size}x${size}.png" >/dev/null
  sips -z "$double" "$double" "$ICON_PNG" --out "$ICONSET/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET" -o "$WORK/icons.icns"

for arch in amd64 arm64; do
  case "$arch" in
    amd64) arch_label="x64" ;;
    arm64) arch_label="arm64" ;;
  esac

  build_dir="$WORK/$arch"
  mkdir -p "$build_dir"

  echo "==> 编译 macOS 套壳 ($arch_label)"
  (
    cd "$PROJECT_ROOT"
    CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" \
      go build -tags production -trimpath -buildvcs=false \
      -ldflags "-w -s -X main.version=$VERSION" \
      -o "$build_dir/HyperV-Console-Shell" ./shell
  )

  app="$build_dir/Hyper-V 控制台.app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  cp "$build_dir/HyperV-Console-Shell" "$app/Contents/MacOS/HyperV-Console-Shell"
  cp "$WORK/icons.icns" "$app/Contents/Resources/icons.icns"
  sed "s/__VERSION__/$VERSION/g" "$SHELL_DIR/build/darwin/Info.plist.template" > "$app/Contents/Info.plist"

  xattr -cr "$app"
  codesign --force --deep --sign - "$app"
  codesign --verify --deep --strict "$app"

  dmg_root="$build_dir/dmg"
  mkdir -p "$dmg_root"
  cp -R "$app" "$dmg_root/"
  ln -s /Applications "$dmg_root/Applications"

  dmg="$OUT/HyperV-Console-Shell-$VERSION-macOS-$arch_label.dmg"
  rm -f "$dmg"
  echo "==> 打包 $dmg"
  hdiutil create -volname "Hyper-V 控制台" -srcfolder "$dmg_root" -ov -format UDZO "$dmg" >/dev/null
  ls -lh "$dmg"
done

rm -rf "$WORK"
