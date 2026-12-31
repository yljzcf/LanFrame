#!/bin/sh
# 编译到 dist/：
#   lan-video-review-版本号-windows.exe  没有命令行窗口的 Windows 版
#   局域网审片.app                 Mac 版，Apple 芯片和 Intel 芯片通用。访达里显示“资产与审片”
#   lan-video-review-版本号-mac.zip      打包好的 Mac 版，给下载页用（保留可执行权限）
# 可选：VERSION=0.3.0 ./build.sh 指定版本号，写进程序和 Mac 版的 Info.plist；不给的话沿用 packaging/Info.plist 里的
# 可选：MAC_SIGN_IDENTITY=证书的 SHA-1 用固定的证书给 Mac 版签名（发布时 CI 会设，见 release.yml），
#       证书不在默认钥匙串里时再用 MAC_SIGN_KEYCHAIN 指定钥匙串。不设就是临时签名
set -e
cd "$(dirname "$0")"
VERSION="${VERSION:-$(plutil -extract CFBundleShortVersionString raw packaging/Info.plist)}"
if ! printf '%s\n' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
    echo "版本号应为三段数字，例如 0.7.4" >&2
    exit 1
fi
PACKAGE="lan-video-review-$VERSION"
LDFLAGS="-s -w -X main.version=$VERSION"
rm -rf dist
mkdir -p dist

# 程序图标（见 tools/appicon）：Mac 版的 iconset，和 Windows 版的资源（图标，以及显示名称和版本号，
# 防火墙的列表里靠它显示“资产与审片”）。资源放在 app/ 里，编译 Windows 版时 Go 会自动把它链接进去，打包完就删掉
trap 'rm -f app/rsrc_windows_amd64.syso' EXIT
go run ./tools/appicon -version "$VERSION" -iconset dist/AppIcon.iconset -syso app/rsrc_windows_amd64.syso

GOOS=windows GOARCH=amd64 go build -ldflags "$LDFLAGS -H=windowsgui" -o "dist/$PACKAGE-windows.exe" ./app

APP="dist/局域网审片.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
# Mac 的托盘要用 cgo。分别指定 C 编译器的目标芯片；最低系统版本和 Info.plist 一致（macOS 13，Go 1.26 起的最低要求），
# 否则 C 编译器会默认用本机的系统版本，旧系统打不开
export CGO_ENABLED=1 CGO_CFLAGS="-mmacosx-version-min=13.0" CGO_LDFLAGS="-mmacosx-version-min=13.0"
GOOS=darwin GOARCH=arm64 CC="clang -arch arm64" go build -ldflags "$LDFLAGS" -o dist/mac-arm64 ./app
GOOS=darwin GOARCH=amd64 CC="clang -arch x86_64" go build -ldflags "$LDFLAGS" -o dist/mac-amd64 ./app
lipo -create -output "$APP/Contents/MacOS/lan-video-review" dist/mac-arm64 dist/mac-amd64
rm dist/mac-arm64 dist/mac-amd64
# 看图写标签的小程序，见 app/describe.go。旧系统上不会运行它。要 macOS 27 的开发工具才编译得了，所以用预先编好的，见 tools/describe/make.sh
if [ "$(shasum -a 256 tools/describe/describe.swift | cut -d' ' -f1)" != "$(cat tools/describe/lan-describe.source)" ]; then
    echo "describe.swift 改过，请先运行 tools/describe/make.sh" >&2
    exit 1
fi
cp tools/describe/lan-describe "$APP/Contents/MacOS/"
cp packaging/Info.plist "$APP/Contents/"
plutil -replace CFBundleShortVersionString -string "$VERSION" "$APP/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$VERSION" "$APP/Contents/Info.plist"
# 看到的名字：每种系统语言都叫“资产与审片”，见 Info.plist 里的说明
for lang in zh-Hans zh-Hant en; do
    mkdir "$APP/Contents/Resources/$lang.lproj"
    cp packaging/InfoPlist.strings "$APP/Contents/Resources/$lang.lproj/"
done
iconutil -c icns dist/AppIcon.iconset -o "$APP/Contents/Resources/AppIcon.icns"
rm -r dist/AppIcon.iconset
# 临时签名每次编译都不一样，系统会当成新程序，重新询问本地网络、桌面文件夹等权限；固定证书签的才能保留
codesign --force ${MAC_SIGN_KEYCHAIN:+--keychain "$MAC_SIGN_KEYCHAIN"} -s "${MAC_SIGN_IDENTITY:--}" -i local.lan-video-review.describe "$APP/Contents/MacOS/lan-describe"
codesign --force --deep ${MAC_SIGN_KEYCHAIN:+--keychain "$MAC_SIGN_KEYCHAIN"} -s "${MAC_SIGN_IDENTITY:--}" "$APP"
(cd dist && ditto -c -k --keepParent "局域网审片.app" "$PACKAGE-mac.zip")
# 同时校验应用和最终交付的压缩包，避免误发旧版本。
codesign --verify --deep --strict "$APP"
test -s "dist/$PACKAGE-windows.exe"
for key in CFBundleShortVersionString CFBundleVersion; do
    test "$(plutil -extract "$key" raw "$APP/Contents/Info.plist")" = "$VERSION"
    test "$(unzip -p "dist/$PACKAGE-mac.zip" '*/Contents/Info.plist' | plutil -extract "$key" raw -)" = "$VERSION"
done
ls -lh dist
