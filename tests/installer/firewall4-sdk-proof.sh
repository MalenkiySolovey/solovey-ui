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
overlay=deploy/openwrt/overlays/firewall4
sdk_archive="$work/$OPENWRT_SDK_FILENAME"
source_archive='firewall4-2025.03.17~b6e51575.tar.zst'
package_version='2025.03.17~b6e51575-r4'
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
bash "$product/$overlay/apply.sh" "$upstream/$recipe"

test ! -e "$sdk/$recipe"
mkdir -p "$sdk/$(dirname "$recipe")" "$sdk/dl"
cp -a "$upstream/$recipe" "$sdk/$recipe"
download "https://sources.openwrt.org/$source_archive" "$sdk/dl/$source_archive" fb563b493411922a8fbddf6a5a6766cffa47f87621e056b8dcf38309091835eb

printf 'profile=%s\nopenwrt=%s\nfirewall4=%s\nproduct=%s\nsdk=%s\nsdk_digest=%s\npackage_arch=%s\n' \
  "$OPENWRT_PROFILE_KEY" "$OPENWRT_SOURCE_COMMIT" b6e5157527d361f99ad52eaa6da273cb0f2dfd59 \
  "$(git rev-parse HEAD)" "$OPENWRT_SDK_FILENAME" "$OPENWRT_SDK_SHA256" "$OPENWRT_PACKAGE_ARCH" > "$evidence/inputs.txt"
sha256sum -- "$overlay/"*.patch >> "$evidence/inputs.txt"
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
mkdir -m 0700 "$work/fetched"
mkdir -p "$work/apk-root/etc/apk/keys"
install -m 0644 "$sdk/public-key.pem" "$work/apk-root/etc/apk/keys/public-key.pem"
# This unsigned input came from this run's pinned SDK build. Only the
# signing operation may open it without trust. adbsign can report a per-file
# error without a failed exit status, so verify before indexing as well.
"$apk" --no-network --allow-untrusted adbsign --reset-signatures --sign "$sdk/private-key.pem" "$package"
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --no-network verify "$package"
make -C "$sdk" -j1 V=s package/index
index="$(dirname "$package")/packages.adb"
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --no-network verify "$index"
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --arch "$OPENWRT_PACKAGE_ARCH" --no-network \
  --repositories-file /dev/null --repository "file://$index" --no-cache fetch --output "$work/fetched" firewall4
fetched="$work/fetched/$(basename "$package")"
cmp "$package" "$fetched"
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --no-network verify "$fetched"

# Keep the verified package even when a later, distinct runtime check fails.
cp "$package" "$index" "$work/apk-root/etc/apk/keys/public-key.pem" "$evidence/"
(cd "$evidence" && sha256sum -- ./*.apk ./packages.adb ./public-key.pem > SHA256SUMS)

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
identity=$(bash "$product/$overlay/render-identity.sh" "$work/rootfs")
expected=$(awk -F '"' '$1 ~ /^[[:space:]]*zapretFW4OpenWrtDigest[[:space:]]*=/ { print $2 }' \
  internal/ops/privilegedbroker/zapret_fw4_linux.go)
printf 'fw4_renderer_sha256=%s\nfw4_expected_renderer_sha256=%s\n' "$identity" "$expected" | tee -a "$evidence/inputs.txt"
test -n "$expected"
test "$identity" = "$expected"
install -m 0644 "$init" "$evidence/firewall.init"
(cd "$evidence" && sha256sum -- ./firewall.init >> SHA256SUMS)

if [[ $profile == x86-64 ]]; then
  # Verify the vendor patch composition, not a vendor SDK or kernel ABI.
  vendor_commit=dc0d9dc877638c2107998c180e8741260a352a66
  mkdir "$work/vendor-source"
  download "https://raw.githubusercontent.com/friendlyarm/friendlywrt/$vendor_commit/$recipe/patches/999-01-firewall4-add-fullcone-support.patch" \
    "$work/fullcone.patch" 44d97620d5b39831b3a9c8611bc0158961bce8aca7f597a35dd56272f85e43c2
  tar --zstd -xf "$sdk/dl/$source_archive" -C "$work/vendor-source" --strip-components=1
  git -C "$work/vendor-source" apply "$product/$overlay/900-scope-firewall-service-stop.patch"
  git -C "$work/vendor-source" apply "$work/fullcone.patch"
  git -C "$work/vendor-source" apply "$product/$overlay/999-02-solovey-zapret-coexistence.patch"
  vendor_identity=$(bash "$product/$overlay/render-identity.sh" "$work/vendor-source/root")
  vendor_expected=$(awk -F '"' '$1 ~ /^[[:space:]]*zapretFW4FriendlyDigest[[:space:]]*=/ { print $2 }' \
    internal/ops/privilegedbroker/zapret_fw4_linux.go)
  printf 'friendlywrt_source=%s\nfriendlywrt_renderer_sha256=%s\nfriendlywrt_expected_renderer_sha256=%s\n' \
    "$vendor_commit" "$vendor_identity" "$vendor_expected" | tee -a "$evidence/inputs.txt"
  test -n "$vendor_expected"
  test "$vendor_identity" = "$vendor_expected"

  x86='https://downloads.openwrt.org/releases/25.12.5/targets/x86/64/openwrt-25.12.5-x86-64-rootfs.tar.gz'
  download "$x86" "$work/stock-rootfs.tar.gz" 2dae4250b1b742062ed5787adcdc9dd6d26c7f69f94ced46548eb512d5957e8a
  mkdir "$work/fixture"
  sudo tar -xzf "$work/stock-rootfs.tar.gz" -C "$work/fixture"
  sudo cp -a "$work/rootfs/etc/init.d/firewall" "$work/fixture/etc/init.d/firewall"
  sudo cp -a "$work/rootfs/sbin/fw4" "$work/fixture/sbin/fw4"
  sudo cp -a "$work/rootfs/usr/share/firewall4/." "$work/fixture/usr/share/firewall4/"
  sudo cp -a "$work/rootfs/usr/share/ucode/fw4.uc" "$work/fixture/usr/share/ucode/fw4.uc"
  sudo unshare --net --mount --pid --fork --kill-child --mount-proc --propagation private \
    env SOLOVEY_TEST_PARENT_NETNS="$(readlink /proc/self/ns/net)" SOLOVEY_FW4_REQUIRE_PERSIST=true \
    bash "$product/tests/installer/firewall4-coexistence-proof.sh" "$work/fixture"
fi
echo FIREWALL4_APK_SDK_QUALIFICATION=PASS
