#!/usr/bin/env bash
set -Eeuo pipefail
trap 'printf "Zapret engine SDK proof failed at line %s: %s\n" "$LINENO" "$BASH_COMMAND" >&2' ERR

test "${GITHUB_ACTIONS:-}" = true
profile=${1:?target profile}
evidence=${2:?evidence directory}
product=$PWD
source scripts/openwrt-target-profile.sh
source scripts/openwrt-package-process.sh
openwrt_target_profile_load "$profile"
work=$(mktemp -d "$RUNNER_TEMP/zapret-engine-sdk.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -m 0700 "$work/home" "$work/config" "$work/cache" "$work/tmp" "$work/extracted"
sdk_archive="$work/$OPENWRT_SDK_FILENAME"
sdk="$work/extracted/$OPENWRT_SDK_TOPLEVEL"
engine_input="$product/.component-sources/zapret"
feed_commit=5caa62e0bc9f7fb9b0c12a23267bceb7724214dd

node scripts/component-source-inputs.mjs prepare
read -r engine_tag engine_commit engine_sha < <(node --input-type=module - "$engine_input/upstream/zapret2.json" <<'JS'
import assert from 'node:assert/strict'
import fs from 'node:fs'
const pin = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'))
assert.equal(pin.engine, 'nfqws2')
assert.match(pin.tag, /^v\d+\.\d+\.\d+$/)
assert.match(pin.commit, /^[a-f0-9]{40}$/)
assert.match(pin.archiveSHA256, /^[a-f0-9]{64}$/)
process.stdout.write(`${pin.tag} ${pin.commit} ${pin.archiveSHA256}\n`)
JS
)

download() {
  curl --fail --location --retry 2 --proto '=https' --proto-redir '=https' --max-time 180 "$1" -o "$2"
  printf '%s  %s\n' "$3" "$2" | sha256sum --check --strict -
}

archive_paths() {
  local repository=$1 origin=$2 commit=$3
  shift 3
  git init -q "$repository"
  git -C "$repository" fetch --depth=1 "$origin" "$commit"
  test "$(git -C "$repository" rev-parse FETCH_HEAD)" = "$commit"
  git -C "$repository" archive FETCH_HEAD "$@" | tar -x -C "$repository"
}

download "$OPENWRT_SDK_DOWNLOAD" "$sdk_archive" "$OPENWRT_SDK_SHA256"
tar --zstd -tf "$sdk_archive" | node scripts/openwrt-sdk-archive.mjs validate-list --expected-top "$OPENWRT_SDK_TOPLEVEL"
tar --zstd -xf "$sdk_archive" -C "$work/extracted" --no-same-owner
node scripts/openwrt-sdk-archive.mjs verify-extracted --root "$work/extracted" --expected-top "$OPENWRT_SDK_TOPLEVEL" \
  --archive-filename "$OPENWRT_SDK_FILENAME" --archive-sha256 "$OPENWRT_SDK_SHA256" --out "$evidence/SDK_EXTRACTED_AUTHORITY.json"

base_paths=(package/libs/libcap package/libs/libmnl package/libs/libnfnetlink package/libs/zlib)
feed_paths=(lang/lua/lua5.4 libs/libnetfilter-queue)
archive_paths "$work/base" https://git.openwrt.org/openwrt/openwrt.git "$OPENWRT_SOURCE_COMMIT" "${base_paths[@]}"
archive_paths "$work/feed" https://github.com/openwrt/packages.git "$feed_commit" "${feed_paths[@]}"
for recipe in "${base_paths[@]}"; do
  if [[ -e "$sdk/$recipe" ]]; then
    diff -qr -- "$work/base/$recipe" "$sdk/$recipe"
  else
    mkdir -p "$sdk/$(dirname "$recipe")"
    cp -a "$work/base/$recipe" "$sdk/$recipe"
  fi
done
for recipe in "${feed_paths[@]}"; do
  target="$sdk/package/libs/${recipe##*/}"
  test ! -e "$target"
  cp -a "$work/feed/$recipe" "$target"
done
cp -a deploy/openwrt/package/solovey-zapret-engine "$sdk/package/"
mkdir -p "$sdk/dl"
engine_archive="$sdk/dl/zapret2-$engine_commit.tar.gz"
download "https://codeload.github.com/bol-van/zapret2/tar.gz/$engine_commit" "$engine_archive" "$engine_sha"

sdk_make() {
  openwrt_package_make /usr/bin/make /usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    "$work/home" "$work/config" "$work/cache" "$work/tmp" -C "$sdk" -j2 V=s \
    SOLOVEY_ZAPRET_INPUT="$engine_input" SOLOVEY_ZAPRET_TAG="$engine_tag" \
    SOLOVEY_ZAPRET_COMMIT="$engine_commit" SOLOVEY_ZAPRET_ARCHIVE_SHA256="$engine_sha" "$@"
}

umask 022
sdk_make defconfig
sed -i -E '/^(# )?CONFIG_(PACKAGE_solovey-zapret-engine|SIGNED_PACKAGES|NO_STRIP|USE_STRIP|USE_SSTRIP)(=| is not set)/d' "$sdk/.config"
printf 'CONFIG_PACKAGE_solovey-zapret-engine=m\nCONFIG_SIGNED_PACKAGES=y\nCONFIG_NO_STRIP=y\n' >> "$sdk/.config"
sdk_make defconfig
for fact in "$OPENWRT_CONFIG_TARGET" "$OPENWRT_CONFIG_SUBTARGET" "$OPENWRT_CONFIG_ARCH" \
  CONFIG_PACKAGE_solovey-zapret-engine=m CONFIG_USE_APK=y CONFIG_SIGNED_PACKAGES=y CONFIG_NO_STRIP=y; do
  rg -Fx -- "$fact" "$sdk/.config"
done
printf 'profile=%s\nopenwrt=%s\nfeed=%s\nsdk=%s\nsdk_digest=%s\npackage_arch=%s\nengine=%s\nengine_digest=%s\n' \
  "$OPENWRT_PROFILE_KEY" "$OPENWRT_SOURCE_COMMIT" "$feed_commit" "$OPENWRT_SDK_FILENAME" "$OPENWRT_SDK_SHA256" \
  "$OPENWRT_PACKAGE_ARCH" "$engine_commit" "$engine_sha" > "$evidence/inputs.txt"
sdk_make package/solovey-zapret-engine/compile
sdk_make package/index

apk="$sdk/staging_dir/host/bin/apk"
package_release=$(sed -n 's/^PKG_RELEASE:=\([0-9][0-9]*\)$/\1/p' deploy/openwrt/package/solovey-zapret-engine/Makefile)
[[ $package_release =~ ^[0-9]+$ ]]
package_version="${engine_tag#v}-r$package_release"
mapfile -t packages < <(find "$sdk/bin" -type f -name "solovey-zapret-engine-$package_version.apk" -print)
test "${#packages[@]}" -eq 1
package=${packages[0]}
index="$(dirname "$package")/packages.adb"
"$apk" adbdump "$package" > "$evidence/engine-info.txt"
rg -x '\s+name: solovey-zapret-engine' "$evidence/engine-info.txt"
rg -Fx "  version: $package_version" "$evidence/engine-info.txt"
rg -Fx "  arch: $OPENWRT_PACKAGE_ARCH" "$evidence/engine-info.txt"
for library in libnetfilter-queue libnfnetlink libmnl liblua5.4 zlib; do
  rg -F -- "$library" "$evidence/engine-info.txt"
done
if rg -n 'init\.d|security\.capability|kmod-|/etc/|^\s+name: .*\.(ubus|uci)$' "$evidence/engine-info.txt"; then
  echo 'unexpected service, configuration, permission or module activation input' >&2
  exit 1
fi

# Verify this offline package against the disposable SDK index before extracting it.
mkdir -p "$work/apk-root/etc/apk/keys" "$work/fetched" "$work/rootfs"
install -m 0644 "$sdk/public-key.pem" "$work/apk-root/etc/apk/keys/public-key.pem"
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --no-network verify "$index"
"$apk" --root "$work/apk-root" --keys-dir etc/apk/keys --arch "$OPENWRT_PACKAGE_ARCH" --no-network \
  --repositories-file /dev/null --repository "file://$index" --no-cache fetch --output "$work/fetched" solovey-zapret-engine
fetched="$work/fetched/$(basename "$package")"
cmp "$package" "$fetched"
"$apk" --no-network --allow-untrusted extract --destination "$work/rootfs" --no-chown "$fetched"
root="$work/rootfs/usr/lib/solovey-zapret-engine"
readelf -hlWd "$root/nfqws2" > "$evidence/engine-elf.txt"
readelf -W -n "$root/nfqws2" | tee "$evidence/engine-elf-notes.txt" | grep -E '[[:space:]]Solovey[[:space:]]+0x00000004[[:space:]]'
rg -F -- "$OPENWRT_ELF_MACHINE_PATTERN" "$evidence/engine-elf.txt"
rg -F 'ld-musl-' "$evidence/engine-elf.txt"
rg -F 'liblua5.4.so' "$evidence/engine-elf.txt"
rg -F 'libnetfilter_queue.so' "$evidence/engine-elf.txt"
test "$(stat -c '%a' "$root/nfqws2")" = 755
test -z "$(find "$work/rootfs" ! -type d ! -type f -print)"

files=(LICENSE.upstream lua/zapret-antidpi.lua lua/zapret-auto.lua lua/zapret-lib.lua nfqueue-policy.c nfqws2 source.json)
list=lib/apk/packages/solovey-zapret-engine.list
diff -u <(printf '/usr/lib/solovey-zapret-engine/%s\n' "${files[@]}") "$work/rootfs/$list"
diff -u <(printf '%s\n' "$list"; printf 'usr/lib/solovey-zapret-engine/%s\n' "${files[@]}") \
  <(cd "$work/rootfs" && find . -type f -printf '%P\n' | LC_ALL=C sort)
cmp "$root/source.json" "$engine_input/upstream/zapret2.json"
cmp "$root/nfqueue-policy.c" "$engine_input/packaging/nfqueue-policy.c"
cmp "$root/LICENSE.upstream" <(tar -xOzf "$engine_archive" "zapret2-$engine_commit/docs/LICENSE.txt")
for lua in zapret-lib zapret-antidpi zapret-auto; do
  cmp "$root/lua/$lua.lua" <(tar -xOzf "$engine_archive" "zapret2-$engine_commit/lua/$lua.lua")
done
for file in "${files[@]}"; do
  if [[ $file != nfqws2 ]]; then test "$(stat -c '%a' "$root/$file")" = 644; fi
done
(cd "$root" && sha256sum -- "${files[@]}") > "$evidence/ENGINE_SHA256SUMS"
cp "$package" "$index" "$work/apk-root/etc/apk/keys/public-key.pem" "$evidence/"
(cd "$evidence" && sha256sum -- ./*.apk ./packages.adb ./public-key.pem ./ENGINE_SHA256SUMS > SHA256SUMS)
echo ZAPRET_ENGINE_APK_SDK_QUALIFICATION=PASS
