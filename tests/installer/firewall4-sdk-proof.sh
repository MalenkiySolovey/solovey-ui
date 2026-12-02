#!/usr/bin/env bash
set -Eeuo pipefail
trap 'printf "firewall4 SDK proof failed at line %s: %s\n" "$LINENO" "$BASH_COMMAND" >&2' ERR

test "${GITHUB_ACTIONS:-}" = true
profile=${1:?target profile}
evidence=${2:?evidence directory}
product=$PWD
source scripts/openwrt-target-profile.sh
openwrt_target_profile_load "$profile"
work=$(mktemp -d "$RUNNER_TEMP/firewall4-sdk.XXXXXXXX")
recipe=package/network/config/firewall4
overlay=tests/installer/firewall4-scoped-stop.diff
scope_revision=dd3b6e89998bb199c4646f4ef46cb28fb9a9c89a
sdk_archive="$work/$OPENWRT_SDK_FILENAME"
source_archive='firewall4-2025.03.17~b6e51575.tar.zst'
package_version='2025.03.17~b6e51575-r3'
sdk="$work/$OPENWRT_SDK_TOPLEVEL"
upstream="$work/openwrt"
download() {
  curl --fail --location --retry 3 --proto '=https' --tlsv1.2 "$1" -o "$2"
  printf '%s  %s\n' "$3" "$2" | sha256sum --check --strict -
}

# Verify both the immutable SDK archive and the minimal source-owner overlay.
download "$OPENWRT_SDK_DOWNLOAD" "$sdk_archive" "$OPENWRT_SDK_SHA256"
tar --zstd -tf "$sdk_archive" | node scripts/openwrt-sdk-archive.mjs validate-list --expected-top "$OPENWRT_SDK_TOPLEVEL"
tar --zstd -xf "$sdk_archive" -C "$work" --no-same-owner
git init -q "$upstream"
git -C "$upstream" fetch --depth=1 https://git.openwrt.org/openwrt/openwrt.git "$OPENWRT_SOURCE_COMMIT"
test "$(git -C "$upstream" rev-parse FETCH_HEAD)" = "$OPENWRT_SOURCE_COMMIT"
git -C "$upstream" archive FETCH_HEAD "$recipe" | tar -x -C "$upstream"
git -C "$upstream" apply --check "$product/$overlay"
git -C "$upstream" apply "$product/$overlay"
git -C "$upstream" add -- "$recipe"
test "$(git -C "$upstream" write-tree --prefix="$recipe/")" = 5a9a1f596538b15e5eac5fabd153a4f683000ce0

test ! -e "$sdk/$recipe"
mkdir -p "$sdk/$(dirname "$recipe")" "$sdk/dl"
cp -a "$upstream/$recipe" "$sdk/$recipe"
download "https://sources.openwrt.org/$source_archive" "$sdk/dl/$source_archive" fb563b493411922a8fbddf6a5a6766cffa47f87621e056b8dcf38309091835eb

printf 'profile=%s\nopenwrt=%s\nfirewall4=%s\noverlay=%s\nsdk=%s\nsdk_digest=%s\npackage_arch=%s\n' \
  "$OPENWRT_PROFILE_KEY" "$OPENWRT_SOURCE_COMMIT" b6e5157527d361f99ad52eaa6da273cb0f2dfd59 \
  "$scope_revision" "$OPENWRT_SDK_FILENAME" "$OPENWRT_SDK_SHA256" "$OPENWRT_PACKAGE_ARCH" > "$evidence/inputs.txt"
df -h "$work"
make -C "$sdk" -j1 V=s defconfig
sed -i '/^CONFIG_PACKAGE_firewall4=/d; /^# CONFIG_PACKAGE_firewall4 is not set$/d; /^CONFIG_SIGNED_PACKAGES=/d; /^# CONFIG_SIGNED_PACKAGES is not set$/d' "$sdk/.config"
printf 'CONFIG_PACKAGE_firewall4=m\nCONFIG_SIGNED_PACKAGES=y\n' >> "$sdk/.config"
make -C "$sdk" -j1 V=s defconfig
grep -qx "$OPENWRT_CONFIG_TARGET" "$sdk/.config"
grep -qx "$OPENWRT_CONFIG_SUBTARGET" "$sdk/.config"
grep -qx "$OPENWRT_CONFIG_ARCH" "$sdk/.config"
grep -qx 'CONFIG_USE_APK=y' "$sdk/.config"
make -C "$sdk" -j1 V=s package/firewall4/compile

apk="$sdk/staging_dir/host/bin/apk"
mapfile -t packages < <(find "$sdk/bin" -type f -name "firewall4-$package_version.apk" -print)
test "${#packages[@]}" -eq 1
package=${packages[0]}
"$apk" --version
"$apk" adbdump "$package" > "$evidence/firewall4-info.txt"
grep -Eq '^[[:space:]]+name: firewall4$' "$evidence/firewall4-info.txt"
grep -Fx "  version: $package_version" "$evidence/firewall4-info.txt"
grep -Eq "^[[:space:]]+arch: $OPENWRT_PACKAGE_ARCH$" "$evidence/firewall4-info.txt"
grep -F 'kmod-nft-core' "$evidence/firewall4-info.txt"
grep -F 'nftables-json' "$evidence/firewall4-info.txt"

# SDK-generated keys are temporary qualification inputs, not trusted release keys.
grep -qx 'CONFIG_SIGNED_PACKAGES=y' "$sdk/.config"
make -C "$sdk" -j1 V=s package/index
index="$(dirname "$package")/packages.adb"
mkdir -m 0700 "$work/fetched"
mkdir -p "$work/apk-root/etc/apk/keys"
install -m 0644 "$sdk/public-key.pem" "$work/apk-root/etc/apk/keys/public-key.pem"
# An absolute keys directory would make apk read the runner's trust store.
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --no-network verify "$index"
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --arch "$OPENWRT_PACKAGE_ARCH" --no-network \
  --repositories-file /dev/null --repository "file://$index" --no-cache fetch --output "$work/fetched" firewall4
fetched="$work/fetched/$(basename "$package")"
cmp "$package" "$fetched"

# The SDK removes its ipkg staging directory. Inspect the exact APK whose
# bytes were authenticated by the signed index above; extract runs no scripts.
mkdir -m 0700 "$work/rootfs"
"$apk" --no-network --allow-untrusted extract --destination "$work/rootfs" --no-chown "$fetched"
init="$work/rootfs/etc/init.d/firewall"
test -f "$init"
test -x "$init"
test ! -L "$init"
stop_command=$(sed -n '/^stop_service() {$/,/^}$/p' "$init" | sed '1d;$d;s/^[[:space:]]*//')
test "$stop_command" = 'fw4 stop'
install -m 0644 "$init" "$evidence/firewall.init"
cp "$package" "$index" "$work/apk-root/etc/apk/keys/public-key.pem" "$evidence/"
(cd "$evidence" && sha256sum -- ./*.apk ./packages.adb ./public-key.pem ./firewall.init > SHA256SUMS)
echo FIREWALL4_APK_SDK_QUALIFICATION=PASS
