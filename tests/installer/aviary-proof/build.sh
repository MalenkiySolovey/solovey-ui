#!/usr/bin/env bash
set -euo pipefail
umask 022
fixture=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
out=${RUNNER_TEMP:?}/aviary-fixture-assets
root_file="$RUNNER_TEMP/aviary-fixture-roots.b64"
case "$FIXTURE_PHASE:$FIXTURE_VERSION" in
  stock:2026.5.1|bridge:2026.5.2-aviary.1|repaired-bridge:2026.5.2-aviary.1.1|canonical:2026.5.2-aviary.2) ;;
  repaired-bridge:2026.5.2-aviary.1.2|repaired-bridge:2026.5.2-aviary.1.3|repaired-bridge:2026.5.2-aviary.1.4|rollback-candidate:2026.5.2-aviary.4) ;;
  repaired-bridge:2026.5.2-aviary.1.5|repaired-bridge:2026.5.2-aviary.1.6|rollback-candidate:2026.5.2-aviary.5) ;;
  *) exit 2 ;;
esac
test "$(git rev-parse HEAD)" = "$PRODUCT_SHA"
test -z "$(git status --porcelain=v1)"
test "$(tr -d '\r\n' < config/identity/version)" = 2026.5.1
base64 -w0 "$fixture/fixture-roots.json" > "$root_file"
mkdir -- "$out"
printf 'phase=%s\nversion=%s\ncommit=%s\ntree=%s\npublic_roots_sha256=%s\n' \
  "$FIXTURE_PHASE" "$FIXTURE_VERSION" "$PRODUCT_SHA" "$(git rev-parse 'HEAD^{tree}')" \
  "$(sha256sum "$root_file" | cut -d' ' -f1)" > "$out/FIXTURE_ONLY.txt"

if [[ "$FIXTURE_PHASE" != stock ]]; then
  printf '%s\n' "$FIXTURE_VERSION" > config/identity/version
  node --input-type=module -e '
    import fs from "node:fs";
    const file = "scripts/release-compatibility.json";
    const contract = JSON.parse(fs.readFileSync(file));
    if (contract.version !== "2026.5.1") throw new Error("unexpected release contract version");
    contract.version = process.env.FIXTURE_VERSION;
    fs.writeFileSync(file, JSON.stringify(contract, null, 2) + "\n");
  '
fi

export GOWORK=off GOFLAGS='' GOOS=linux GOARCH=amd64 CGO_ENABLED=1 CXX="${CXX:-${CC:?}}"
go version
if [[ -f scripts/frontend.mjs ]]; then
  dist=.artifacts/frontend-dist
else
  npm --prefix frontend ci
  dist=frontend/dist
fi
for profile in full core; do
  if [[ -f scripts/frontend.mjs ]]; then
    SOLOVEY_UI_PROFILE="$profile" node scripts/frontend.mjs build
  else
    SOLOVEY_UI_PROFILE="$profile" npm --prefix frontend run build
  fi
  node scripts/check-frontend-profile.mjs --profile "$profile" --dist "$dist"
  component_args=()
  panel=solovey-ui
  if [[ "$profile" == full ]]; then
    node scripts/extract-component-frontend.mjs --dist "$dist" --components-dir components --out-dir .release/components --prune-dist
    node scripts/write-component-installed-metadata.mjs --components-dir .release/components --out .release/components/installed.json --profile full --binary full
    bash scripts/release-package-components.sh --components-dir .release/components --out-dir "$out"
    component_args=(--components-dir .release/components)
  else
    panel=solovey-ui-core
  fi
  node scripts/frontend-assets.mjs publish --dist "$dist" --destination web/html "${component_args[@]}"
  node scripts/generate-component-imports.mjs --profile full --out app/components_generated.go

  for provider in sing-box shtorm-extended; do
    build="$RUNNER_TEMP/aviary-$provider-$profile"
    helpers="$RUNNER_TEMP/aviary-$provider-full"
    bash scripts/build-linux-target.sh --mode release --profile "$profile" --core-provider "$provider" \
      --out "$build" --platform amd64 --trust-roots-file "$root_file" --naive
    core_version=$(node scripts/core-provider-build.mjs plan --provider "$provider" |
      node -e 'const data = JSON.parse(require("node:fs").readFileSync(0, "utf8")); process.stdout.write(data.source.runtimeSemanticVersion)')
    meta="$RUNNER_TEMP/aviary-$provider-$profile.build-info"
    printf 'app=solovey-ui\nprofile=%s\nversion=v%s\ncommit=%s\nplatform=linux/amd64\ngo=%s\nsing_box=v%s\ncore_provider=%s\nfixture_only=%s\n' \
      "$profile" "$FIXTURE_VERSION" "$PRODUCT_SHA" "$(go version)" "$core_version" "$provider" "$FIXTURE_PHASE" > "$meta"
    bash scripts/release-package-linux.sh --target linux-amd64 --profile "$profile" --core-provider "$provider" \
      --binary "$build/$panel" --broker "$build/solovey-privileged-broker" --proof "$helpers/solovey-ssh-proof" \
      --manifest-writer "$helpers/solovey-broker-manifest" --owner-manifest-writer "$helpers/solovey-owner-manifest" \
      --build-info "$meta" --out-dir "$out"
    "$build/$panel" core-info | node -e '
      const actual = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
      if (actual.state !== "VERIFIED" || actual.id !== process.argv[1]) process.exit(1);
    ' "$provider"
  done
done
install -m 0755 install.sh "$out/install-fixture.sh"
(cd "$out" && sha256sum -c --strict -- ./*.tar.gz.sha256)
