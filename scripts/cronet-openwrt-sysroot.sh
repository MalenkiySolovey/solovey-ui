#!/usr/bin/env bash
# Stage the pinned Cronet sysroot from the OpenWrt release archive before
# Cronet's downloader tries the live endpoint, which can refuse old releases.
set -euo pipefail

cronet=${1:?Cronet source directory}
case "${2:?Go architecture}" in
  amd64) target=x86 subtarget=64 arch=x86_64 sha256=f1122c80bbfb791e9347aa87c3e9643f260357ab8e30e8082b79990f968c2c73 ;;
  arm64) target=armsr subtarget=armv8 arch=aarch64 sha256=917bc1d5f86edb58b4044826f5de68983e7f6f7c81dbbe2c73066e4c90db14e9 ;;
  386) target=x86 subtarget=generic arch=i386_pentium4 sha256=47cd7ee901481d50ab1c99530fa8eea95b2c261354f3a8077534615f6c786ca6 ;;
  *) printf 'No pinned Cronet musl sysroot for %s\n' "$2" >&2; exit 1 ;;
esac
release=23.05.5
gcc=12.3.0
src="$cronet/naiveproxy/src"
sysroot="$src/out/sysroot-build/openwrt/$release/$arch"
if [[ $(git hash-object "$src/get-openwrt.sh") != ceed17dbc29bc1e8faac132e254688048f7216cd || -e "$sysroot" ]]; then
  printf 'Expected the pinned Cronet extractor and a fresh %s sysroot\n' "$arch" >&2
  exit 1
fi

# The digests come from the exact OpenWrt 23.05.5 target checksum indexes.
path="releases/$release/targets/$target/$subtarget/openwrt-toolchain-$release-$target-${subtarget}_gcc-${gcc}_musl.Linux-x86_64.tar.xz"
download=$(mktemp)
trap 'rm -f -- "$download"' EXIT
curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 \
  --connect-timeout 15 --max-time 180 --retry 2 "https://archive.openwrt.org/$path" -o "$download"
printf '%s  %s\n' "$sha256" "$download" | sha256sum --check --strict -

# Run the pinned extractor with exactly one allowed, already-verified input.
# The function is local to this shell; neither dependency checkout is patched.
(
  cd -- "$src"
  printf -v OPENWRT_FLAGS 'target="%s" subtarget="%s" arch="%s" release="%s" gcc_ver="%s"' \
    "$target" "$subtarget" "$arch" "$release" "$gcc"
  curl() {
    [[ $# == 1 && $1 == "https://downloads.openwrt.org/$path" ]] || return 1
    command cat -- "$download"
  }
  source ./get-openwrt.sh
)
test -f "$sysroot/lib/libc.a"
test -d "$sysroot/include"
printf 'Verified Cronet sysroot %s: %s\n' "$arch" "$sha256"
