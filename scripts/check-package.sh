#!/bin/sh
# 检查 mygo build 的产物里带着 scripts/bundle-birdied.sh 编的 birdied，版本是给定的那个（docs/m2/01-plan.md
# §8、W11 的验收）：
#
#	sh scripts/check-package.sh <version> <dist 目录> <platform>...
#	sh scripts/check-package.sh v0.2.0 dist darwin/arm64,linux/amd64
#
# mygo build 在缺了某个平台的 resources/<os>-<arch>/ 时只提示一句、照样出包，那样的包装不了本地 Daemon。
# 能在这台机器上运行的直接问它的版本，其余的在二进制里找版本字符串。
set -eu

if [ $# -lt 3 ]; then
	echo "usage: sh scripts/check-package.sh <version> <dist> <os/arch>..." >&2
	exit 2
fi
version=$1
dist=$2
shift 2
host="$(go env GOHOSTOS)/$(go env GOHOSTARCH)"
fail=0

check() { # check <平台> <文件>
	if [ ! -f "$2" ]; then
		echo "check-package: $1: $2 is missing" >&2
		fail=1
		return
	fi
	if [ "$1" = "$host" ] && [ "${2%w.exe}" = "$2" ]; then
		# 没有 Daemon 在运行时 version 的退出码是 2，只看本地这部分
		out=$("$2" version 2>&1 || true)
		if ! printf '%s\n' "$out" | grep -q -F "Version:     $version"; then
			echo "check-package: $1: $2 reports another version:" >&2
			printf '%s\n' "$out" >&2
			fail=1
			return
		fi
	elif ! LC_ALL=C grep -a -q -F -- "$version" "$2"; then
		echo "check-package: $1: $2 does not carry version $version" >&2
		fail=1
		return
	fi
	echo "$1: $2 ($version)"
}

for arg in "$@"; do
	for platform in $(printf '%s\n' "$arg" | tr ',' ' '); do
		os=${platform%/*}
		arch=${platform#*/}
		dir="$dist/$os-$arch"
		case "$os" in
		darwin)
			check "$platform" "$dir/birdie.app/Contents/Resources/bin/birdied"
			;;
		windows)
			check "$platform" "$dir/bin/birdied.exe"
			check "$platform" "$dir/bin/birdiedw.exe"
			;;
		linux)
			check "$platform" "$dir/bin/birdied"
			# install.sh 装的是归档：归档里也要有
			for tgz in "$dir"/birdie-*-linux-"$arch".tar.gz; do
				if ! tar tzf "$tgz" | grep -q '^\(\./\)\{0,1\}bin/birdied$'; then
					echo "check-package: $platform: $tgz has no bin/birdied" >&2
					fail=1
				fi
			done
			;;
		*)
			echo "check-package: unsupported platform $platform" >&2
			exit 2
			;;
		esac
	done
done
exit $fail
