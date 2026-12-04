# Release Policy

Version source of truth:

- `config/identity/version` contains the application release version.
- The value must be SemVer-shaped as `YYYY.RELEASE.PATCH[-PRERELEASE]`.
- Solovey UI release numbers are independent from upstream S-UI/S-UI-X
  versions. Use year-based SemVer: `YYYY.RELEASE.PATCH[-PRERELEASE]`.
- The value must not include a leading `v`.
- The value must not include build metadata.
- Prerelease identifiers must be lowercase SemVer identifiers.

Git release tags:

- Git tag names use `v` plus the exact `config/identity/version` value.
- Example: `config/identity/version` = `2026.2.0`, Git tag = `v2026.2.0`.

Database version policy:

- `settings.version` records the newest application version that successfully
  migrated or adapted the database.
- `settings.version` must never be downgraded by an older binary.
- Legacy database values with only `MAJOR.MINOR` are accepted for comparison
  and treated as `MAJOR.MINOR.0`.

Release checklist:

- Update `config/identity/version`.
- Add `Unreleased` changelog entries before cutting the tag, then move them
  under the release heading.
- Add or update migrations when the schema changes.
- Confirm that every target profile has one coherent artifact role set and
  compatible panel, core-schema, broker, and component ranges.
- Generate `solovey-ui-release.json` with the immutable release artifacts.
  The canonical envelope binds the `main` or `beta` channel, monotonic
  sequence, validity window, restart/reboot/rollback classes, artifact names,
  roles, media types, sizes, SHA-256 digests, and provenance.
- Sign only in the release workflow with the configured Ed25519 private-key
  secret and key ID. Never put a private key in source, an image, a panel
  setting, logs, or release notes.
- Publish the same signed release set to the version tag and the matching
  `channel-main-v2` or `channel-beta-v2` pointer. The exact source's
  `config/identity/update-channel-generation` selects the transport for both
  the embedded updater and publication. The channel tag is a transport
  pointer, not a trust root; `solovey-ui-release.json` is the signed authority.
  Subsequent [main-channel renewal](../docs/release-policy.md#main-channel-renewal)
  can replace that envelope and checksum on the mutable pointer only. All
  payload fields and versioned release assets remain unchanged.
- Older binaries still fetch `channel-main` or `channel-beta`, even after a
  repository transfer redirects their request. Keep those paths reserved for
  their compatible signed release sets. A publisher must not place a manifest
  with the new binary/provider source identities on the original paths.
- Verify the public-root set embedded into the production build. An empty or
  unusable root set must remain fail-closed as `SIGNING_UNAVAILABLE`.
- Run `go test ./config/... ./database/... ./service ./internal/release`.
- Run the full validation gate before publishing artifacts.

## Complete release transaction

`scripts/release-targets.json` records the supported release inventory. Generic
Linux has full and core archives for amd64, arm64, armv7, armv6, armv5, 386 and
s390x, plus one component bundle. Every archive has an exact SHA-256 sidecar.
The explicit Shtorm Extended flavor adds full/core archives for all seven Linux
architectures in the same transaction. Its platform policy is `extended` in
that file. Official remains the default. Both providers also ship Windows
amd64/arm64 full/core packages, Docker amd64/arm64 images and OpenWrt
x86-64/rockchip-armv8 full APKs. FriendlyWrt shares the ARM64 APK and one storage
descriptor. `release-providers.mjs` derives the complete public file inventory;
do not reuse a previous release's asset count.
`solovey-ui-release.json` and its checksum bind the complete Linux update set.
Windows ships amd64 and arm64 full/core ZIP packages with checksums; the operator-managed
Docker output covers amd64 and arm64. RISC-V is not a current release target.

`release.yml` coordinates the transaction. Its Windows reusable build never
publishes independently. Linux assembly and signature/complete-set verification
also run in preflight-only mode, retaining the candidate as an Actions artifact.
Publication verifies the immutable tag against the tested source before any
registry write. Release runs are serialized so channel updates have one writer.
After every package and disclosure gate is ready, the Docker owner builds both
architecture targets for each provider;
only publication mode pushes their digests and complete multi-platform manifest.
Preflight retains private OCI archives, SBOM and build provenance for both
Docker architectures.
The OCI producer binds the exact version tag, product revision and source URL
in image config labels, platform manifest/index annotations and the final
multiarch index. Missing, malformed or mismatching version/revision input fails
before image production. Existing SBOM and provenance attestations remain enabled.

A manual preflight can select one exact forty-character
`source_commit` before a tag exists. That input is rejected in publication or
recovery mode; publication still requires the immutable version tag and the
unchanged pre-registry publication gate.
The version Release is uploaded as a draft with both Linux and Windows files and
becomes public only after upload succeeds. The signed channel transport is
updated afterwards. A transport failure requires bounded recovery of the same
candidate, not substituting an older version or silently accepting partial assets.
Preflight defaults to no publication. A stored Actions candidate is qualification
evidence, never a substitute for an official release in the normal installer.

Interrupted-publication recovery uses `resume_run_id` only for a completed,
failed canonical publication whose exact product tag/source, successful target
producers, disclosure/package admission and completed Docker push are proven.
Both canonical tag-push and manual publication runs are eligible; successful or
non-publishing preflights, incomplete producer runs and unrelated events are not.
The recovery orchestrator may be newer than the product tag, but must descend
from the original run. It retains the original complete Linux, Windows, metadata
and OpenWrt candidates, their signature/issuance and every payload/checksum byte.
It never rebuilds targets, rewrites checksums, re-signs or republishes OCI.
Fresh producers are skipped only in recovery; their successful original jobs
and actual registry publication are checked before recovery admission.

Download candidates outside the immutable checkout, under runner temporary
storage. Source fingerprinting continues to include unknown nonignored source
files; candidate staging must not pollute that authority. The publication gate
rechecks all immutable product verifiers, archive BUILD_INFO identities and all
candidate bytes against the recovery receipt. It also requires the existing
version/latest OCI digests for every declared provider to remain unchanged. Missing/expired/ambiguous retained
artifacts, changed source/bytes, invalid trust or an already public version fail
closed. Recovery intermediates retain one day; its small receipt retains seven.

Use `node scripts/release-verify.mjs <linux-assets> <tag>` with the configured
public roots before publication and after downloading the remote Linux set.
Use `node scripts/release-verify.mjs <windows-assets> <tag> --windows` for the
Windows inventory/checksum gate. Production signing keys remain workflow-only.
Local signature fixtures demonstrate cryptographic behavior without establishing
production trust. Real candidates embed the configured public roots.

Current Linux assembly explicitly produces release v2. Each Panel entry binds
its provider and exact source pin. The producer statically verifies the packaged
executable's source, architecture and profile, then signs bytes canonicalized
by `internal/release`. The publication verifier independently uses that same
runtime owner for signature/contract verification and inspects every Panel
archive. Observation adds no installation authority. Legacy v1 remains
Official-only and cannot silently omit Extended packages; recovery of an old
product uses its immutable product contract without requiring newer modules.

`scripts/release-compatibility.json` owns the reviewed update range and target
schema for the exact source version. The reviewed 2026.5.1 metadata covers
incoming panel 2026.4.1/schema 1.13, with target and component packs at schema 1.13.
Signed self-update requires the target schema to match the running binary's
compiled schema. Therefore v2026.4.0/schema 1.12 to v2026.4.1/schema 1.13 uses
the normal operator-managed installer/package/container path; the old runtime
rejects in-app activation across that boundary. Published v2026.3.3 likewise
retains its exact 1.11 admission guard. Do not weaken these guards for an upgrade.
The signed envelope declares manual recovery. Keep a protected pre-upgrade
backup; an older binary must not open migrated state.

The frozen 2026.5.0 ordinary updater rejects signed v2 and cannot bootstrap its
own correction. 2026.4.1 also predates v2. Both use the version-pinned canonical
installer/package/container upgrade to 2026.5.1, preserving provider and state.
The corrected binary consumes v2 through ordinary Update. Never replace the
signed channel with v1/unsigned fallback or lower its sequence to repair an old
binary. The corrective release notes document the manual native upgrade.

`scripts/release-metadata.mjs` produces the canonical source archive, dependency
notice archive, CycloneDX SBOM and provenance assets listed in
`scripts/release-targets.json`. The source archive contains the exact Git tree
and immutable source archives for both resolved Go graphs and the complete npm
lockfile, including build tools and platform alternatives. Each npm archive is
verified against SHA512 SRI; Go sources use authenticated module sums. License
and copyright files retain their original bytes. The SBOM identifies the actual
Official and Extended engine versions and their maintained patches separately.
Each build flavor has its exact resolved module dependency edges; shared sources
remain attributable to both. Lock digests and the resolved coordinate digest
identify each graph, while component checksums authenticate individual source
contents. This is a complete source inventory, including unused platform and
tool dependencies, rather than a linked-module claim for every executable.
The native libcronet source lock additionally includes the exact C++ source
snapshot with a pinned archive SHA256 and size, and original Chromium/Naive and
third-party license files. README.chromium license references are preserved with
their original metadata. Native source and build-source commits remain distinct
from the Go wrapper and prebuilt library module versions.
The producer never edits frozen module files and normalizes archive metadata.
All four assets and their checksums are verified before publication. They are
outside the generic Linux/component update envelope's signature scope.

The Linux/component packagers normalize ownership, modes, ordering, timestamps
and gzip headers. Rebuilding identical inputs from independent roots must yield
identical archives and sidecars. A signed envelope additionally binds its chosen
sequence and validity window; signatures with different issuance inputs are not
required to match. Windows ZIP container metadata and OCI provenance may carry
creation metadata; compare their unpacked payloads and platform/config identity
when proving semantic reproducibility.

`scripts/release-source.mjs` records a new SHA-256 fingerprint over the canonical
LF source inventory (including installer, release scripts and workflows) and Git
file modes. Linux `BUILD_INFO.txt` records this fingerprint. Generated output,
private keys and temporary qualification files are outside that inventory.

The standalone native installer uses only its existing Bash/awk/base-system
prerequisites to validate GitHub JSON and read top-level string identities. JSON
layout is irrelevant; malformed/missing/duplicate identities and HTTP failures
fail closed. Archive checksums must authorize exactly the requested filename.
The initial HTTPS/checksum bootstrap remains distinct from the installed panel's
signed-manifest updater, whose embedded public roots authorize update manifests.

## Release trust and rotation

Production builds accept at most eight Ed25519 public roots. Each root has a
stable key ID, an `ACTIVE`, `NEXT`, or `RETIRED` state, a validity interval,
and an allowed release-sequence interval. `RETIRED` roots do not authorize new
releases. Test fixture keys never establish production trust.

A safe rotation is:

1. ship the new public root as `NEXT` while the old root remains `ACTIVE`;
2. verify that deployed versions observe the new root;
3. activate the new signer for a later sequence and ship the old root as
   bounded `RETIRED`;
4. remove the retired root only after its supported release and rollback
   horizon ends.

Never rotate by replacing the only active public root and signer in one step.
Never reuse or decrease a release sequence. Reissuing the same version still
requires a higher sequence and a newly signed envelope.

## Fetch and artifact policy

The panel fetches only a typed HTTPS source with a pinned origin, manifest
path, allowed redirect origins, and expected provenance. Response headers,
body size, read-idle time, redirect count, artifact count, artifact size, and
whole release-set size are bounded. A wrong channel, expired envelope,
unknown/retired signer, signature failure, rollback sequence, compatibility
miss, duplicate/missing role, provenance mismatch, or digest mismatch rejects
the entire release set.

Self-managed activation is performed only by the semantic privileged broker
and uses immutable release directories plus a managed current-release
reference. Operator-managed deployments, including Docker, do not grant the
panel staging, activation, rollback, host package-update, or reboot authority.
See the [deployment documentation in the README](../README.md) for supported
deployment profiles and operator entrypoints.

Broker-side update operation IDs are closed to the typed
`update-operation:` namespace and safe bounded characters. Artifact and
manifest identities are lowercase SHA-256 values. Semantic stage/apply/
rollback references bind the verb, typed operation ID and manifest digest, so
an exact replay is distinguishable from a conflicting operation.
