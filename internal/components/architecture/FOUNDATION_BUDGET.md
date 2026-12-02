# Foundation regression budget

The `validateEncryptedDNSDetours` entry is a read-only DNS-owner check:
the pinned Official dialer rejects an empty Direct at first use. Detect this
before committing an edit that would retire the serving generation. A selected
Zapret binding gets its nonempty dialer from actual broker admission at startup;
the dry candidate does not gain a path, grant, or permission from this check.
The Extended pin does not perform Official's empty-Direct rejection.

R7-D12 physical qualification reviews one new owner-local mutation in
`fallback-html/service.(*Service).SaveSite` (`ecd8fd5a...`). The existing Fallback
service owns the `fallbackdomain.Site` row; its existing mutation lock and SQL
transaction enclose both creation and the primary-key-scoped `enabled = false`
update. The update only honors an explicitly disabled new-site request after
GORM reapplies the model's true creation default. Failure rolls back creation;
no foreign table, publication, runtime worker or privilege is acquired.
`TestCreateSiteHonorsExplicitDisabledState` proves returned and stored false,
no active publication, and the unchanged true default when the field is omitted.
The containing Direct-policy digest changes from `d560e9dc...` to `e7ed0bc9...`;
its existing `ExposureMode: "direct"` classifies Fallback site exposure and does
not select an outbound, route, final or fallback. This is one reviewed mutation
addition and one declaration digest replacement. The R1 base, Direct-site count,
worker allowances and all unrelated inventory entries remain unchanged.

R7 inline External Subscriptions adds one reviewed owner-local `tx.Save(&saved)`
site (`e857ad88...`) in `*Service.SaveSubscription`. The existing source owner
first reserves its row identity, then seals the inline source with owner/row/field
AAD and validates it through EndpointIR, before the same transaction saves the
sealed value and records the Change. Invalid content rolls back the reservation;
reads expose only its masked reference. The existing component SQLite backup
contribution retains this column. `TestInlineSourceUsesOwnedContentAndExistingRefreshPipeline`
covers rollback, binding, masking and refresh/materialization. No foreign owner,
worker, new table, Runtime or policy authority is admitted. The R1 base and all
other budget sites remain unchanged.

R7 MASQUE Outbound reviews the existing `core/registry.outboundDeclarations`
site from `ee279e14...` to `aadf4b88...`. The sole declaration adds the native
Extended/QUIC registration and an Official unavailable fact. Direct fallback
selection, ownership and budget count remain unchanged; the old exact digest
is retired without regenerating the legacy inventory.

The immutable baseline source is `bb306959fe17f49bfcb201cb69eb39cf7f7e4030`
with inventory digest `3a366e7ae6c1c04d919988807f07ca9e6b01ac564bd083e5b88d23bde6e01301`.
The 627 lexical candidates from that review are advisory, not budget exceptions.

Run `go test ./internal/components/architecture` and, after `npm ci --prefix frontend`, `node --test scripts/audit/architecture-policy.test.mjs` plus `node scripts/audit/architecture-policy.mjs`. Existing Backend/profile/race CI runs the Go tests; CI Frontend runs the frontend guard.

The Go inventory parses every production Go file (including cronjob, all build targets and untracked new source). Test/fixture/generated dependency trees are excluded. Budgets identify rule, path, containing declaration and a formatted AST digest, with multiplicity. Traversal order, line numbers, comments and formatting do not change identity. Deletions pass. Adding a duplicate site cannot borrow the budget of another declaration or file.

| Guard | Semantic scope / reviewed current cases |
|---|---|
| Broad Runtime | Import-resolved references to the core service.Runtime type, including aliases and local variables. Owner-internal Runtime definitions are distinct. Existing Host/Component adapters are debt to narrow one consumer at a time. Dot importing the owner is prohibited. |
| Component imports | Foreign component implementation imports rejected. Own implementation and app/cmd composition allowed; neutral Host ports remain the path between Components. Existing purity tests also apply. |
| OS exec | Only the six existing semantic execution owner packages allowed. Existing trusted executable mechanism test remains required. |
| Root RPC | Named Request types in ops/Protection helper contracts cannot gain command/argv/shell/env/environment/serviceName fields. Read-only process facts and anonymous procd observation responses are not mutation requests. Existing typed operation schemas remain unchanged. |
| Component model mutations | Exact mutation expressions in adapters importing canonical core models, GORM or SQLite require owner review; raw Table mutation chains are also covered. Existing owner-local repositories, Import destination writes, Remote Outbound materialization, Paid grant/store writes and contribution wiring are retained compatibility seams. This does not assert every matched method is foreign; owner-local SQL is legitimate. A new write must use an owner port, or document and test its ownership explicitly. |
| Worker lifetime | Every goroutine launch and time ticker creation is frozen. Full launch/closure AST is bound. The baseline review covers the existing scheduler, managed notifier/refresh, HTTP serving, cancellation/drain and owner recovery mechanisms. A new worker needs bounded/cancel/join owner evidence before admission. |
| Shadow Node config | Reserved NodeRouting/NodeDNS/NodeInboundConfig/NodeOutboundConfig declarations rejected; existing site artifact/target metadata remains legitimate. This is a bounded schema guard, not a claim to infer arbitrary dataflow. |
| Direct policy | New Go Direct literals/failover constants require policy review of the full containing declaration. Existing explicit selection/defaults/import mappings and unrelated Fallback exposure mode literals are permitted exact sites. Frontend TypeScript/Vue AST guards ||, ?? and conditional Direct fallbacks. Six inspected sites are retained: Failover omitted-final for SEC-2; the existing Rule editor outbound default; Inbound draft transport default (not an egress policy); RegionalPresetDrawer's visible Direct outbound selection; preset direction inversion and read projection of existing rule-set tags. These extra AST candidates are not automatically security findings. |

No automatic budget refresh command is shipped. Do not regenerate or expand the legacy JSON to make a gate pass. New legitimate sites require an explicit semantic owner/lifetime/policy review in the PR and focused behavioral proof; eliminate a dependency or consume an existing narrow port first. Remove retired entries when migrating their owner. Existing entries are compatibility budgets, never security waivers.

F4 retires the eight broad Runtime type sites in Telegram's component and settings-observer composition. Its root production package additionally rejects Runtime selector access (including `host.Runtime` / lifecycle Host access) and core Runtime constructors/default access. The narrow service.RuntimeProvider interface in the child service package remains legitimate. Actual component/API tests supply transport and audit ports with no broad Runtime; other Components retain their exact reviewed legacy budgets.

Limits: these checks establish stated AST/import boundaries, not a general Go/SQL/TypeScript dataflow proof. Wrappers, dynamic SQL, indirect function values, arbitrary Node schema names and runtime effective policy still require owner review and behavioral tests. New Root RPC contracts must retain closed typed verbs; preserving a field list cannot prove their implementation safe. R1 observations remain useful review input outside these reliable bounds.

R3 B3 reviews exactly the existing `componenthost/health.Registry.Check` worker
site, replacing digest `041c73a6Р Р†Р вЂљР’В¦` with `109e493eР Р†Р вЂљР’В¦`; the worker budget count is
unchanged. It retains the five-second caller deadline, buffered result and panic
closure, adds a fixed registry-wide 256-slot admission bound, releases the slot
only when the checker actually exits, and rejects a result after registration
generation replacement or cancellation. An uncooperative checker can retain a
bounded slot but cannot cause unbounded worker creation. Deterministic barriers
cover cancellation, saturation, replacement and late completion. No worker kill,
repair or new owner goroutine is introduced. The old exact digest is retired;
the legacy budget is not regenerated or expanded.

Current B3 CI exposed the existing web serving worker dereferencing a field
cleared by immediate Stop. Its exact `web.Server.Start` worker is reviewed from
`d712a8a6Р Р†Р вЂљР’В¦` to `98ed5edfР Р†Р вЂљР’В¦`: it captures the initialized HTTP server and listener,
closes an owner completion channel on exit, and clears readiness before closing
that channel. Stop joins it within its existing 30-second shutdown context
before clearing/reusing fields. Timeout retains owner state and closes the
listener as before. No worker is added and the budget count stays unchanged.
The real Start/Stop/reuse regression checks worker completion without sleeps.

R5 D7 retires the exact createNewOutbounds raw-save budget site cb4a9b47... in
import-xui/database/routing_apply.go. Import now invokes the existing canonical
Outbounds.Save owner, which validates eligibility, namespace, protocol options
and references in the caller transaction. Its unshadowed package-qualified Save
call is recognized as an owner port, not a raw SQL mutation. The guard is closed
to that exact package/function; arbitrary Save receivers, unrelated imports and
locally shadowed owner names remain gated. Alias/shadow/mixed-call fixtures prove
this distinction. The R1 base identity and all other exact legacy sites remain
unchanged; no new budget allowance or Direct-policy/worker exception is added.

R5 D8 policy review: the existing RenderClash (500091cd... -> 24b0e033...)
and RenderXray (dce4e009... -> 66698f87...) declarations now call the shared
EndpointIR projection before serialization. Both existing Direct-literal sites
per declaration retain their multiplicity and policy: Clash keeps its explicit
reserved/default config groups and skips an explicitly supplied direct resource;
Xray keeps its existing explicit freedom/blackhole shell resources. No routing
default or Failover omitted-final rule changes. Unsupported endpoint semantics
return an error before either shell is emitted; they cannot select Direct.
The new ValidateEndpointProjection site 816b6bbc... only classifies explicitly
supplied selector/urltest/failover/direct/block resources as existing policy
objects for the current serializers. It does not synthesize a policy, outbound,
member, final or fallback. TestEndpointProjectionDoesNotInventPolicy proves this
for every current target, including omitted final, input immutability and denial;
existing custom Clash group and Xray balancer tests remain required. SEC-2 stays
BOUNDED_DEFERRED and no Failover migration/interpretation is introduced.
The exact retired syncSingleConnectionToOutbound raw-save site df8da257... is
removed: materialization uses the canonical Outbounds.Save owner recognized by
the D7 closed port guard. Remote missing metadata retains its existing bounded
ownership. R1 base identity and all unrelated exact sites remain unchanged; the
total inventory allowance count is unchanged. No worker/Runtime admission or
automatic legacy inventory regeneration occurs.

R7 E1 reviews the existing `core/box.NewBox` Direct site from `b2370b22...`
to `581fe87f...`. Its containing declaration now constructs the same managers
through narrow provider ABI adapters and initializes native Scope ownership.
The Direct fallback closure and `route.final` input are unchanged. Both pinned
outbound managers retain the same selection: an explicit final must resolve;
otherwise the first configured outbound is selected, with Direct synthesized
only when there is no configured outbound. A missing explicit final fails startup.
`TestBoxProviderAdaptersPreserveOutboundFinal` proves these cases through the
shared Box for both build flavors, without network traffic. Existing HTTP/DNS
path witnesses also require omitted detours to use an explicit proxy final.
This reviews one exact existing site; no additional Direct site, allowance,
Failover policy or SEC-2 interpretation is introduced.

R7 E3 reviews the existing `core/registry.inboundDeclarations` Direct site from
`6fc6344a...` to `f08e6d44...`. The declaration adds Mieru and TrustTunnel
registrations with compile-time capability facts and authenticated Users
bindings. The existing explicit Direct inbound registration is unchanged; the
table does not select a route, detour, outbound, final or fallback. Native
listeners retain the existing CoreRuntime/Scope lifetime, Inbounds owns their
save/apply and Users owns their credentials. Official build stubs make the new
types unavailable. Existing registry/capability, candidate rollback and real
authenticated runtime tests qualify this seam. This reviews one changed
declaration with the same Direct-literal multiplicity; the R1 base identity,
all other sites and total allowance remain unchanged. SEC-2 stays BOUNDED_DEFERRED.

R7 E3b reviews that same `inboundDeclarations` site from `f08e6d44...` to
`c936c51f...`. Its only production delta is two authenticated declaration rows
for SSH and MTProxy. The explicit Direct registration and every route/final/
detour/fallback decision are unchanged. Existing Inbounds save/apply owns the
listeners, Users owns authentication credentials and the common SecretRef
adapter owns sealed SSH host-key material in the existing Inbound row. Scope
shutdown, final-user revocation, credential rotation, port reuse and runtime
restart are exercised against the selected canonical Extended engine. Official
stubs keep these capabilities unavailable and preserve historical fields.
This updates one exact existing declaration after owner/lifetime review; it adds
no Direct site, worker, privilege, policy choice or inventory allowance. The R1
base and unrelated entries stay fixed; no legacy inventory regeneration occurs.

R7 E3c reviews that same `inboundDeclarations` site from `c936c51f...` to
`56df4379...`. The declaration adds only the Sudoku registration with its
compile-time capability fact. Its existing explicit Direct registration and
all route/final/detour/fallback decisions are unchanged. Inbounds retains
save/apply and serving Scope ownership; the canonical engine queue drains raw
and detached HTTP sessions. SecretRef owns the master and per-user delivery
key bag. Sudoku does not declare authenticated Users: KIP is shared key
material, not a revocable or attributable user principal. The registry tests,
complete-candidate rollback, real TCP/UDP session drain, credential rotation,
private Backup/Restore and Classic/Nexus browser cases qualify that boundary.
Official stubs keep the capability unavailable and preserve historical state.
This replaces one exact existing declaration digest after owner/lifetime review;
Direct-literal multiplicity, the R1 base, unrelated sites and total allowance
stay fixed. SEC-2 remains BOUNDED_DEFERRED.

R7 Bond reviews two existing Direct sites: `core/registry.inboundDeclarations`
changes from `56df4379...` to `0b430995...`, and `core/box.NewBox` changes from
`581fe87f...` to `b387c953...`. The registry adds the Bond serving declaration
with its Extended compile-time fact. NewBox calls the existing inbound identity
owner with the actual decoded protocol options, allowing that owner to derive
member namespaces rather than trusting caller-supplied bindings. Each member
retains its credential identity/epoch; publishing or retiring a group publishes
or retires those epochs together. Bonded traffic has no invented client binding.
Native Scope remains the sole owner of child objects; runtime inspection and
existing parent controls borrow those actual objects through a snapshot.
The explicit Direct registrations and every route/final/fallback decision keep
their existing semantics. These are exact reviewed digest replacements with no
new Direct site, multiplicity or budget allowance. SEC-2 remains BOUNDED_DEFERRED.

R7 Call reviews the existing `core/registry.inboundDeclarations` Direct site
from `c8bb9d8a...` to `7a9e59ce...`. Its only production delta is the native
Call registration with the Extended compile-time capability fact. The explicit
Direct registration and route/final/detour/fallback policy are unchanged.
Inbounds retains candidate validation and save/apply; the existing SecretRef
owner seals platform cookies, account passwords and private room links in the
Inbound row. Call creates no authenticated Users or client principal. The
selected native engine owns creator workers, reconnect/signaling transports,
bridges and relay teardown through its serving Scope. Constructor/private
diagnostic race checks, complete-candidate rollback, private archive restore
and provider registry checks qualify these boundaries; remote platform traffic
remains an open R7 gate. Official retains an unavailable capability and its
existing state-preservation path. This replaces one exact reviewed declaration
digest with unchanged Direct multiplicity, R1 base and total allowance; it does
not regenerate the legacy inventory or admit a new worker.

R7 Call Outbound reviews the existing `core/registry.outboundDeclarations`
Direct site from `7f906ce0...` to `39a2d075...`. The only added declaration is
Call with its Extended capability fact. Outbounds retains candidate validation,
save/apply and the existing row; SecretRef seals its room link and optional
cookie bundle with row/field binding. The selected engine owns joiner,
signaling, peer and relay lifetimes through the same serving Scope, independently
of the inbound creator. Official keeps the capability unavailable and preserves
stored state. Focused candidate rollback, private archive restore and native
worker retirement checks qualify these owners. Remote authenticated traffic
remains an open R7 gate. The Direct registration and route/final/detour/fallback
decisions are unchanged. This replaces one exact reviewed declaration digest
with no new Direct site, worker allowance or R1 inventory regeneration.

R7 native client Outbounds reviews that same `outboundDeclarations` Direct
site from `39a2d075...` to `ee279e14...`. Mieru and TrustTunnel add native
Extended registrations; TrustTunnel retains its actual `with_quic` build
constraint. Outbounds owns rows and candidate save/apply, and the shared
SecretRef owner seals each remote password with row/field binding. The engine
owns native clients and retires their admitted request/health workers through
its serving Scope. Focused candidate rollback, masked edit, private archive
restore and source retirement checks qualify these boundaries. Official
retains unavailable capability facts and lossless stored-state preservation.
The Direct declaration, routing decisions, worker allowance and R1 inventory
remain unchanged; only this exact reviewed digest is replaced.

R7 native Bond/CoreFailover Outbounds reviews the existing declaration site
from `ee279e14...` to `f58fba0d...` and the existing tag reference scanner from
`082a464f...` to `cddcb505...`. The registry adds two native Extended groups;
the scanner protects canonical member references during rename/delete/reload.
Outbounds retains row and credential ownership. Anonymous native selectors
borrow the actual canonical runtime members, including their mutable selection
and existing Panel health policy; the outer native group owns its wire protocol.
The scanner also remains the authority for dependency-cycle interpretation.
Its existing final/Direct policy is unchanged. These replace two exact reviewed
digests without a new Direct site, worker allowance or R1 inventory regeneration.
R7 Sudoku Outbound reviews the same `outboundDeclarations` Direct site from
`ee279e14...` to `4d701dbd...`. The added declaration selects the native Extended
Sudoku client. Outbounds owns its existing row, complete-candidate validation
and save/apply; SecretRef seals the client key with row/field binding and
preserves the selected native key language. The shared Classic/Nexus editor
edits that owner and its nested HTTP-mask/TLS options. The canonical engine
owns dials, handshakes, multiplex callbacks and connections through client
retirement. Focused transactional credential/private archive checks and native
TCP/UDP/restart qualification cover those seams. Official keeps Sudoku
unavailable and preserves stored state. This exact declaration digest review
adds no Direct routing decision, worker allowance or new R1 inventory.

R7 XHTTP and accepted native outbound groups compose at scanOutboundRowsForTag with reviewed digest df09e05a1c7b9d2ea00ba85c908370985714bd2a9dba79b17737ad2c3d4914f6. The existing reference owner protects transport.download.detour and native group membership during rename/delete and eager reload. Its existing Direct/final policy is unchanged; no source inventory or new fallback site is introduced.

R7 native XHTTP EndpointIR reviews the existing `ValidateEndpointProjection`
Direct site from `816b6bbc...` to `ec5f5b74...`. The canonical subscription owner
admits XHTTP only in representations preserving its protocol, path, host and
mode. Standard padding is explicit; custom padding, headers or unknown critical
options require a lossless representation or an explicit rejection. The early
return for explicit Direct/group endpoints and all routing/final decisions are
unchanged. Existing parser, round-trip and actual activation suites cover this
boundary. This replaces one exact declaration digest without a new Direct
site, worker allowance or R1 inventory regeneration.

R7 Mieru share delivery reviews the same existing projection declaration from
`ec5f5b74...` to `8216c1dc...`. The EndpointIR owner permits the native simple URI
only for its explicit credential, endpoint, port-binding and carrier fields;
unknown critical options require JSON. Explicit Direct/group handling and all
routing decisions remain unchanged. The existing URI suite proves semantic
round-trip and refusal to discard a detour. This replaces one exact digest;
there is no new Direct decision or worker.

R7 Sudoku delivery reviews the same projection declaration from `8216c1dc...`
to `b20fd020...`. The compact client adapter admits only its declared typed fields,
standard padding and representable HTTP-mask settings; custom padding, TLS,
host overrides and other critical options require JSON. Users remains the
split-key owner; private serving master material never enters delivery.
Existing URI and subscription suites prove default equivalence, semantic
round-trip and actual private delivery without canonical writes. Explicit
Direct/group treatment and routing policy remain unchanged. Only this existing
digest is replaced; no Direct site or worker allowance is added.

The accepted Sudoku, native outbound groups and MASQUE consumers compose at the existing outbound registry declaration with reviewed digest 368115e9a46640be0a2505510a26b3e33b63cc6db1021f4eb2446ecbec1f9750. Each selected native constructor keeps its availability gate. This composition adds no Direct routing decision or inventory site.

R7 source download detours keep the two existing unsync mutations unchanged in
`unsyncConnectionsForDeletedOutbound`. The exported admission wrapper now checks
canonical source references before delegating. This review moves the two exact
existing digest entries to the private helper; no mutation allowance is added.

R7 automatic source health reviews the changed existing refresh closure and one
bounded worker launch in Service.probeSourceTargets. The Component's existing
Start/Stop owner owns the schedule; each admitted round has a 20-second parent
context, at most 32 sources, 128 targets per source and eight workers joined
before return. Per-probe deadlines are at most 15 seconds. Cancellation stops
admission and waits for workers; restore admission encloses the round. Only
CoreRuntime owns health truth and generation/target fences. Cursors are bounded
bookkeeping, not another scheduler or health authority. These two exact launch
digests are reviewed; ticker and unrelated R1 inventory entries are unchanged.

The reviewed source-health refresh closure retains the Host-owned OutboundHTTP port added by download detours. Its lifetime remains the existing Component worker; the port does not introduce another runtime or download scheduler.

R7 explicit all-down policy reviews `AllDownPolicyDirect` and the changed
`failoverOptions.finalChoice`, `finalTag` and `validateFailoverFinal` sites.
Outbounds remains the sole persisted policy owner and the existing failover
manager consumes that view; there is no second selector, worker or Direct
runtime owner. New UI-created groups explicitly choose hold_current by default.
Block uses the existing reject support, direct is an explicit operator choice,
and omitted policy preserves the accepted legacy contract. Focused owner/cron
and formats suites plus both Classic/Nexus save/edit/generated-policy workflows
prove these choices and recovery. The exact reviewed AST digests and their
actual multiplicities replace the changed sites; the R1 base and unrelated
allowances remain fixed. This admits explicit product policy, not an implicit
fallback or a regenerated legacy inventory. The same slice reviews ValidateEndpointProjection at 996e2d05...: client formats that cannot represent Panel probe/all-down policy reject it explicitly. Existing Direct/group treatment and route selection remain unchanged; subscription delivery does not silently discard this policy.

R7 native group delivery reviews the changed parseSingBoxConfigOutbounds
site at 4ac1f3ad: the existing subscription parser still drops Direct/block/DNS
support rows, then canonical Outbounds composition converts representable
native group members to stable references and rejects inline peers requiring
explicit mapping. It creates no parser, credential or runtime authority.
Existing format/EndpointIR/remote-source suites prove identity, preserved
credentials and explicit unsupported-format diagnostics. Only this changed
AST digest is replaced; unrelated allowances and the R1 base remain fixed.

R7 native limiter registration reviews outboundDeclarations at 47ce0452 and
scanOutboundRowsForTag at 28df95e9. The selected provider registry owns four
available types; Outbounds owns their static policies and existing canonical
route.final/rules/rule-set dependencies. Final references are eager and cycle
checked through the existing owner; these are no hidden Direct fallbacks.
The foreign manager strategy stays unavailable and preserved by capability
value facts. CoreRuntime's existing outbound dial port owns admitted metadata
and the generation context until connection Close; caller cancellation bounds
setup only. Existing runtime TCP/UDP/restart, candidate transactions, IR and
editor suites prove these changes. No new worker, persistent quota owner or
privilege is introduced; only changed exact AST sites are reviewed.

R7 native Parser import reviews parseSingBoxConfigOutbounds at 50df18ce.
The canonical URI parser expands a wrapper before import preview; the tag and
explicit native DialerOptions are retained, while unknown/invalid wrapper fields
require explicit mapping with a private constant diagnostic. The existing
utility Direct/block/DNS filtering remains unchanged. Outbounds/EndpointIR
and SecretRef keep their existing ownership; there is no runtime Parser
resource, raw-link credential owner, additional scheduler or default fallback.
Existing parser/URI/format/source suites cover conversion and rejection. Only
this changed AST digest replaces its predecessor.

Fallback publication serving moves the existing standalone server launch into
backendHTTP.startStandalone with digest f9406e3e891c5b80f409ea1a2f9bbe195d231c095ea90800f97f808b9757124b.
The same Backend owner owns its listener, immutable publication handler and
configured TLS material. Each server has a completion signal; bounded Shutdown
stops admission, drains active standalone and Gin responses and joins serving
before successful Stop. A failed drain retains handles, publication identity
and observation hooks for retry. The detached Runtime.Shutdown goroutine is
retired. No replacement supervisor or ticker is admitted; unrelated budget
entries and the original base identity remain unchanged.

Fallback source extraction retains the existing concrete GORM operations in
backendStore and restore normalization in backend_restore.go. The reviewed
component-model-mutation entries bind only those exact Fallback operations: site,
page, redirect, asset, publication, template, target, safety and event rows. They
retain the existing site/revision predicates, transaction handles and reservation
locks. The portable feature receives typed operations and cannot supply SQL,
table names or database handles. Candidate normalization still changes only the
supplied candidate. The source-derived operation map and affected race suites
qualify this relocation. The standalone worker entry remains exactly
e4feb4ed6901dc796e09034e57d9cca74b767c51cfe4376edabe72a68d30d1cc; no
worker or unrelated budget entry is added or regenerated.

Protection operation heartbeats retain the existing Backend repository,
transaction, row identity and exact operation/revision/instance/PID predicates.
The state predicate now reads the same seven nonterminal states from the single
portable journal vocabulary, which returns a fresh slice on each call. The
feature receives only typed journal operations; it cannot supply a database,
table, transaction or SQL. The heartbeat updates the same three timestamps and
does not rotate the admission revision. Existing heartbeat, expired-prepared,
terminal-state and typed owner-fencing race regressions qualify this boundary.
Only the existing HeartbeatOperationLock mutation digest is replaced with
fcfbce2b6d87d16bf35fbfcfcb3f654038ee0f77612655d8d1de2892e6e04890;
the original budget base, site count and all unrelated entries remain fixed.

Remote source portability reviews the existing subscription/group/connection
mutations relocated into the Backend domain and service stores. Only those
exact typed methods are admitted: membership creation/deletion, source/group/
connection saves, selected group flags, primary-key-scoped refresh metadata,
legacy group projection, and deletion of one source's four-table graph. Their
original predicates and caller-owned transaction handles are retained. No SQL,
table name or database handle crosses the feature Store interfaces. The former
repeated call sites collapse into these finite Backend operations; retired
source-file entries are removed, and unrelated entries and the original base
identity remain fixed. The real SQLite/API/backup and source-binding suites
exercise the portable policies through these adapters.

The existing eight-worker connection check and eight-worker source-health
loops move with their cancellation, per-probe deadlines and joined completion.
The existing single minute ticker and refresh worker move into Scheduler; Start
still requires Component admission, construction does no work, and Stop cancels
and drains while retaining timed-out state for retry. This replaces the exact
four worker sites with four reviewed sites. Deterministic cancellation/barrier,
duplicate Start, parent cancellation and Stop retry tests qualify the lifetime.
No per-source daemon or additional scheduler is introduced. Outbound retagging
now calls the canonical Outbounds writer under the admitted binding lease and
its actual transaction; the former direct Outbound table mutation is retired.
Commit/rollback and source/writer-conflict tests qualify that owner boundary.

Remote subscription source integration retires the four exact portable worker
sites from the Product budget because their only editable implementation now
lives in the selected immutable Component module. The producer architecture
and race suites qualify those same bounded workers and cancellation behavior.
All Backend adapter sites, original base identity and unrelated entries remain
fixed; no new Product worker or database authority is admitted.


## Backend audit queue owner relocation

The existing audit worker moves from `service/audit_writer.go:*auditWriter.Start`
to `backend/audit/store/writer.go:*Writer.Start`. The parsed launch remains
`go w.run()` with digest
`795f4d19d661b1bf77a7da8f85679c6d12813f75cdca8b9eb97fa26d4710e678`.
This is one relocated entry; the reviewed base and total budget are unchanged.

Product Runtime constructs the same single writer and supplies warning logging
and the canonical Panel audit sink. Start is mutex guarded and idempotent;
Stop closes its existing stop channel once and waits on the existing done channel
or caller cancellation. The queue remains bounded at 4096 entries, batches at 64,
and writes use the existing bounded sink. Stop failures retain pending events
for the Product-managed successor. Retry, overflow priority, coverage markers,
and late enqueue rejection remain at this one Backend implementation. No listener,
process, database authority, or independent worker registration is added.


## Backend request limiter owner relocation

The existing request limiter janitor moves from `util/ratelimit/common.go` to
`backend/http/ratelimit/common.go`. The two existing worker-lifetime entries
retain their exact symbols and digests; the reviewed base and budget cardinality
remain unchanged. The launch, interval validation, per-limiter stop channel,
once-only Close and ticker Stop are byte-identical. Fixed key capacities,
window pruning and failure/threshold decisions remain at one canonical owner.
Existing concurrency, eviction, expiry and background-GC tests move with it.
This change introduces no new worker, listener or policy.


Realtime transport source ownership relocates the two existing `startWSHeartbeat`
worker/ticker entries from `api/realtime/handler.go` to
`backend/http/realtime/handler.go`. Their exact digests remain
`51fc4eac1f0de34d579a85df1efcb605ab2a2eb346a05c28ea37dadccec78546` and
`5db1967d4d1b154855eb569b58bee8ecbee60560dfc7a20a5c776887725bad99`. The request-linked cancellation, deferred stop/join,
bounded ping context and connection close behavior are unchanged. No worker is
added; the base, cardinality and every unrelated budget entry remain unchanged.

## Installed Zapret worker lifetimes

The broker resolver's Direct literal labels the one already selected outbound
for the Component's strategy validator; it creates no outbound or fallback.
The existing broker owns at most one admitted generation. Its endpoint worker
drains before retirement completes, joining its cancellation/peer watcher and
stopping that watcher's ticker. The pinned engine has one Wait reaper and a
three-second readiness poll; an error retires the engine before retry. The
one-shot same-UID stop helper only signals the inherited pidfd and is reaped
even if the caller's two-second wait expires. If engine retirement cannot be
confirmed, the generation does not release its independent deny. The PID 1
FD-store retirement poll stops at the broker operation's deadline. None of
these workers starts without an enabled binding. This admits only the eight
exact reviewed sites; the R1 baseline and unrelated entries are unchanged.

## Active Panel ingress diagnostics

One explicitly requested stream probe launches the existing Core ingress on an
in-memory pipe. `PanelDiagnostic.dialStream` registers its worker under the
Core lifecycle lease before launch. The stream inherits the caller deadline and
is canceled when either the request or the admitted generation ends. Cancel
closes both pipe ends; closing the stream also releases its callbacks. Core
retirement closes the provider and joins the registered worker. No listener,
scheduler, or worker is created when there is no probe. The existing routing
guard still rejects an unverified final egress or destination. Admit only the
exact worker-lifetime digest for this site; the R1 base and all other entries
are unchanged.

## Managed list retirement

The single broker reaper moves to `launchZapretEngineProcess`. After waiting
for the engine it closes the broker's lifetime socket, removes only this
generation's staged read-only list files, then closes `engine.done`. Before
launch, errors close both endpoints and clean up the list files synchronously.
The engine alone inherits its endpoint. The broker waits for a bounded ACK
and stops and joins the child if the handshake fails. The readiness ticker
and the one-shot stop helper are unchanged. No new broker worker, listener,
or timer is introduced. Only the reaper budget entry moves.

## OpenWrt firewall4 lock

`lockZapretFW4` uses a 20 ms retry ticker during the existing broker request.
The broker's operation deadline bounds `flock` retries, and every exit stops
the ticker. Verification failure closes the file; successful inspection
releases it after the network observation or at the end of preparation.
The lock serializes inspection and retained-deny setup with firewall4 reload.
This admits one exact timer site. No worker, listener, or persistent process
is added, and systemd requests do not take this lock.

## BlockCheck history storage

`migrateCatalogRows` retains the two reviewed catalog operations under the
same SQLite writer reservation. `migrateHistory` creates the two declared
ComponentHost tables and deletes the exact legacy history setting only after
decoding and inserting its runs within that transaction. Failure rolls back
the migration.

`beginHistory` inserts the pending row for the admitted foreground run.
`writeHistoryGroup` inserts redacted detail under that run and group identity.
`writeHistoryRun` publishes the pending row by ID and pending timestamp, or
inserts a complete run during migration. `pruneHistory` removes matching group
rows and their expired or interrupted run rows in a single transaction.
Startup migration and the next admitted run trigger pruning. The existing
BlockCheck execution owner bounds foreground writes to one active run.
The budget records these eight exact history mutations and relocates the
two catalog entries to match the extracted function.

## Prepared routing marks

`NewBox` uses the admitted outbound's runtime-only handoff path to supply the
provider's network defaults while it constructs that outbound. The constructor
omits the inherited routing mark for this socket because the broker applies the
effective mark together with the admitted generation mark. The adapter restores
the original network manager after construction. The existing `direct` fallback
uses the ordinary context and the same options. Its selection stays with the
outbound manager. Record the new digest for this existing `NewBox` declaration.

## MASQUE profile detour references

The existing outbound reference scanner now reports an explicitly configured
MASQUE `profile.detour` as a separate eager reference. The Outbounds owner
validates it in the existing reference graph during edits. This adds no default
detour and does not change the scanner's treatment of the reserved Failover
`direct` and `reject` finals. Replace only the scanner digest; the number of
policy sites is unchanged.
