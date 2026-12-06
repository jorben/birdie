#!/bin/sh
# 为桌面端的安装包编纯净版 birdied（docs/m2/01-plan.md §8）：
#
#	sh scripts/bundle-birdied.sh <version> <platform>...
#	sh scripts/bundle-birdied.sh v0.2.0 darwin/arm64 windows/amd64
#
# 每个平台写到 resources/<os>-<arch>/bin/：birdied，Windows 上是 birdied.exe（控制台程序，给终端用）
# 和 birdiedw.exe（-H windowsgui，本地 Daemon 的任务计划运行它，见 docs/subsystems/daemon-server.md）。
# mygo build 只把目标平台的那一份装进包里，和应用一起签名。<version> 写进 buildinfo.Version，
# 和 tag 一致（带 v）；平台也可以用逗号分开写成一个参数，和 mygo build -platform 一样。
# 这些文件不进仓库（.gitignore）。
set -eu

if [ $# -lt 2 ]; then
	echo "usage: sh scripts/bundle-birdied.sh <version> <os/arch>..." >&2
	exit 2
fi
version=$1
shift
cd "$(dirname "$0")/.."

ldflags="-s -w -X github.com/jorben/birdie/internal/daemon/buildinfo.Version=$version"
for arg in "$@"; do
	for platform in $(printf '%s\n' "$arg" | tr ',' ' '); do
		os=${platform%/*}
		arch=${platform#*/}
		case "$os/$arch" in
		darwin/amd64 | darwin/arm64 | linux/amd64 | linux/arm64 | windows/amd64 | windows/arm64) ;;
		*)
			echo "bundle-birdied: unsupported platform $platform" >&2
			exit 2
			;;
		esac
		out="resources/$os-$arch/bin"
		rm -rf "$out"
		mkdir -p "$out"
		if [ "$os" = windows ]; then
			CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$ldflags" -o "$out/birdied.exe" ./cmd/birdied
			CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$ldflags -H windowsgui" -o "$out/birdiedw.exe" ./cmd/birdied
		else
			CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$ldflags" -o "$out/birdied" ./cmd/birdied
		fi
		echo "$out: birdied $version"
	done
done
