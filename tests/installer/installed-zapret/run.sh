#!/usr/bin/env bash
set -Eeuo pipefail
test "$GITHUB_ACTIONS" = true
test "$RUNNER_OS" = Linux
[[ "$PROVIDER" == sing-box || "$PROVIDER" == shtorm-extended ]]
stage=$(mktemp -d "$RUNNER_TEMP/installed-engine.XXXXXXXX")
guest="$stage/guest"
fixture="$GITHUB_WORKSPACE/tests/installer/installed-zapret"
evidence="$RUNNER_TEMP/installed-engine-evidence"
mkdir -p "$evidence" "$stage/next/product" "$stage/old"
test "$(git -C candidate rev-parse HEAD)" = "$PRODUCT_COMMIT"
test "$(git -C candidate rev-parse HEAD^{tree})" = "$PRODUCT_TREE"
wireguard=${INSTALLED_WIREGUARD:-false}
[[ "$wireguard" == false || "$wireguard" == true ]]
if [[ "$wireguard" == true ]]; then
  ROLLBACK_COMMIT=not-applicable
else
  test "$(git -C previous rev-parse HEAD)" = "$ROLLBACK_COMMIT"
fi
printf 'commit=%s\ntree=%s\nrollback=%s\nprovider=%s\n' "$PRODUCT_COMMIT" "$PRODUCT_TREE" "$ROLLBACK_COMMIT" "$PROVIDER" | tee "$evidence/sources.txt"

sudo apt-get update
sudo apt-get install --no-install-recommends -y debootstrap systemd-container ubuntu-keyring nftables iproute2 ethtool libcap-dev libnetfilter-queue-dev libnfnetlink-dev libmnl-dev liblua5.4-dev zlib1g-dev
for module in nfnetlink_queue nft_queue nft_socket; do sudo modprobe "$module"; done
guest_packages=systemd,systemd-sysv,dbus,python3,curl,openssh-server,iproute2,nftables,procps,ca-certificates,liblua5.4-0,libnetfilter-queue1,libnfnetlink0,libmnl0,libcap2,ethtool
if [[ "$wireguard" == true ]]; then
  sudo modprobe wireguard
  guest_packages+=,wireguard-tools
fi
case "$INSTALLED_USERSPACE" in
  ubuntu-24.04)
    sudo debootstrap --components=main,universe --variant=minbase --include="$guest_packages" noble "$guest" http://archive.ubuntu.com/ubuntu
    ;;
  debian-13)
    # Check the Debian trust anchors even if Noble's archive keyring predates them.
    archive_fpr=04B54C3CDCA79751B16BC6B5225629DF75B188BD
    release_fpr=41587F7DB8C774BCCF131416762F67A0B2C39DE4
    install -d -m 0700 "$stage/keyring"
    for key in archive-key-13 release-13; do
      curl --proto '=https' --proto-redir '=https' -fsSL --retry 2 "https://ftp-master.debian.org/keys/$key.asc" -o "$stage/$key.asc"
      gpg --homedir "$stage/keyring" --batch --import "$stage/$key.asc"
    done
    gpg --homedir "$stage/keyring" --batch --output "$stage/debian-trixie.gpg" --export "$archive_fpr" "$release_fpr"
    printf '%s\n' "$archive_fpr" "$release_fpr" | sort > "$stage/expected-keys"
    gpg --batch --show-keys --with-colons "$stage/debian-trixie.gpg" | awk -F: '$1 == "pub" { primary=1; next } $1 == "fpr" && primary { print $10; primary=0 }' | sort | diff -u "$stage/expected-keys" -
    sudo debootstrap --force-check-gpg --keyring="$stage/debian-trixie.gpg" --components=main --variant=minbase --include="$guest_packages" trixie "$guest" https://deb.debian.org/debian
    sudo grep -qx 'ID=debian' "$guest/etc/os-release"
    sudo grep -qx 'VERSION_ID="13"' "$guest/etc/os-release"
    sudo cat "$guest/etc/debian_version" | tee "$evidence/debian-version.txt"
    ;;
  *) exit 2 ;;
esac
uname -r | tee "$evidence/runner-kernel.txt"
sudo systemd-firstboot --root="$guest" --hostname=solovey-engine-proof --force
test "$(cat "$guest/etc/hostname")" = solovey-engine-proof
sudo chroot "$guest" dpkg --audit

inputs=(candidate)
if [[ "$wireguard" == false ]]; then
  (
    cd "$RUNNER_TEMP/rollback-package"
    sha256sum --check --strict "$PACKAGE.tar.gz.sha256" | tee "$evidence/rollback-archive.txt"
    tar -xzf "$PACKAGE.tar.gz" -C "$stage/old"
  )
  mv "$stage/old/solovey-ui" "$stage/old/product"
  grep -qxF "commit=$ROLLBACK_COMMIT" "$stage/old/product/BUILD_INFO.txt"
  grep -qxF "core_provider=$PROVIDER" "$stage/old/product/BUILD_INFO.txt"
  inputs=(previous candidate)
fi

for input in "${inputs[@]}"; do
  (
    side=old
    [[ "$input" != candidate ]] || side=next
    cd "$input"
    export CGO_ENABLED=1
    node scripts/component-source-inputs.mjs prepare
    bash .component-sources/zapret/scripts/build-nfqws2.sh "$stage/$side/engine"
    install -m 0644 install.sh "$stage/$side/"
    install -Dm 0644 components/zapret/component.json "$stage/$side/packs/zapret/component.json"
    if [[ "$side" == next ]]; then
      node scripts/verify-host-pin.mjs
      node scripts/generate-component-imports.mjs --profile full
      SOLOVEY_UI_PROFILE=full node scripts/frontend.mjs build | tee "$evidence/frontend.log"
      node scripts/frontend-assets.mjs publish --dist .artifacts/frontend-dist --destination web/html
      features=with_quic,with_grpc,with_utls,with_acme,with_gvisor,with_tailscale
      node scripts/core-provider-build.mjs plan --provider "$PROVIDER" --tags "$features" | tee "$evidence/provider.json"
      jq -e --arg provider "$PROVIDER" '.provider == $provider and (.goArgs | length > 0)' "$evidence/provider.json" >/dev/null
      mapfile -t go_args < <(jq -r '.goArgs[]' "$evidence/provider.json")
      tags=$(jq -er '.tags' "$evidence/provider.json")
      out="$stage/next/product"
      go build "${go_args[@]}" -tags "$tags" -trimpath -ldflags '-checklinkname=0 -s -w' -o "$out/solovey-ui" main.go
      for cmd in solovey-privileged-broker solovey-broker-manifest solovey-ssh-proof; do
        go build -trimpath -o "$out/$cmd" "./cmd/$cmd"
      done
      go build -trimpath -o "$out/solovey-owner-manifest" ./components/server-protection/cmd/solovey-owner-manifest
      go build -trimpath -o "$stage/seed-db" "$fixture/seed.go"
      go version -m "$out/solovey-ui" > "$evidence/panel-build-info.txt"
      install -Dm 0644 -t "$out/systemd" deploy/systemd/*
      install -m 0644 solovey-ui.service "$out/"
      install -m 0755 solovey-ui.sh "$out/"
      printf 'commit=%s\ntree=%s\ncore_provider=%s\n' "$PRODUCT_COMMIT" "$PRODUCT_TREE" "$PROVIDER" > "$out/BUILD_INFO.txt"
    fi
    cd "$stage/$side"
    sha256sum product/solovey-ui product/solovey-privileged-broker engine/nfqws2 | tee "$evidence/$side-executables.sha256"
    (cd engine && sha256sum --check --strict SHA256SUMS)
  )
done

sudo install -d -m 0755 "$guest/mnt/solovey-proof" "$guest/var/log/journal" "$guest/etc/systemd/system/multi-user.target.wants"
sudo cp -a "$stage/old" "$stage/next" "$guest/mnt/solovey-proof/"
sudo install -m 0755 "$stage/seed-db" "$guest/mnt/solovey-proof/"
sudo install -m 0644 "$fixture/"{guest.sh,network.sh,panel.py,wire.py} "$guest/mnt/solovey-proof/"
if [[ "$wireguard" == true ]]; then
  sudo install -m 0644 "$fixture/"{wireguard.sh,wireguard.py} "$guest/mnt/solovey-proof/"
fi
sudo install -m 0644 "$fixture/proof.service" "$guest/etc/systemd/system/solovey-engine-proof.service"
sudo ln -s ../solovey-engine-proof.service "$guest/etc/systemd/system/multi-user.target.wants/solovey-engine-proof.service"
printf '%s\n' "$PROVIDER" | sudo tee "$guest/mnt/solovey-proof/provider" >/dev/null

result=0
sudo timeout --kill-after=45s 12m systemd-nspawn --quiet --directory="$guest" --machine=solovey-engine-proof --hostname=solovey-engine-proof --settings=no --register=no --console=pipe --private-network --resolv-conf=off --capability=CAP_NET_ADMIN,CAP_NET_RAW,CAP_SYS_PTRACE --system-call-filter='bpf pidfd_getfd' --boot >"$evidence/console.log" 2>&1 || result=$?
cat "$evidence/console.log"
sudo journalctl --root="$guest" --no-pager -o cat -u solovey-engine-proof.service >"$evidence/proof.log" || true
cat "$evidence/proof.log"
test "$result" -eq 0
grep -Fxq "INSTALLED_ENGINE_RESULT=$PROVIDER:0" "$evidence/proof.log"
if [[ "$wireguard" == true ]]; then
  grep -Fxq 'INSTALLED_WIREGUARD_NAMED_DIRECT=PASS' "$evidence/proof.log"
  exit 0
fi
for marker in PREVIOUS_INSTALLED_PAIR INSTALLED_ENGINE_UPGRADE INSTALLED_RECOVERY_AND_OFF INSTALLED_ENGINE_AND_PROFILE_ROLLBACK; do
  grep -Fxq "${marker}=PASS" "$evidence/proof.log"
done
grep -Eq '^INSTALLED_BROKER_LOSS_AND_RETAINED_DENY=PASS handle=[0-9]+ queue=[0-9]+$' "$evidence/proof.log"
