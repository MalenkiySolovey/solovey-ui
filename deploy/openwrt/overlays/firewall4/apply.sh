#!/bin/sh
# Stage into a disposable package tree from the exact OpenWrt/FriendlyWrt pin.
set -eu
dir=${1:?pass the pinned firewall4 package directory}
overlay=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
recipe=$dir/Makefile
test -f "$recipe"
grep -Fxq 'PKG_RELEASE:=2' "$recipe"
grep -Fxq 'PKG_SOURCE_VERSION:=b6e5157527d361f99ad52eaa6da273cb0f2dfd59' "$recipe"
mkdir -p "$dir/patches"
for patch in "$overlay/"*.patch; do
  test ! -e "$dir/patches/${patch##*/}"
done
sed -i 's/^PKG_RELEASE:=2$/PKG_RELEASE:=4/' "$recipe"
install -m 0644 "$overlay/"*.patch "$dir/patches/"
