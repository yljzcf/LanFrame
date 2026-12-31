#!/bin/sh
# 编译看图写标签的小程序，放进仓库。改了 describe.swift 就运行一次，要 macOS 27 的开发工具。
# GitHub 上带这套工具的机器（xcode-27）常常排不上（actions/runner-images 上有人报过），所以预先编好，发布时直接用，见 build.sh。
# lan-describe.source 是编译时源码的 SHA-256，对不上就不让发布，免得改了源码忘了重新编
set -e
cd "$(dirname "$0")"
xcrun swiftc -parse-as-library -O -target arm64-apple-macos27.0 -file-prefix-map "$PWD=." describe.swift -o lan-describe
strip -x lan-describe
codesign --force -s - lan-describe # 打包时会换成正式的签名
shasum -a 256 describe.swift | cut -d' ' -f1 > lan-describe.source
