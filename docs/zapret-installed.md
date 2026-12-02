# Installed Zapret ownership

## Direct outbounds and encrypted DNS

The initial installed Linux systemd Official/Full proof used IPv4/TCP.
Explicit Directs share one queue and one pinned `nfqws2`.
They can use the same strategy or different, mark-isolated strategies. The
Panel and Core remain unprivileged. A shared engine failure denies all admitted
bindings; ordinary outbounds and the management path are independent.

Edit a Direct's binding in its Dial options and manage reusable profiles under
Zapret. Installed managed strategies require explicit administrator delegation
(`allowManagedStrategies` on the root-owned profile). The editor supports
native profiles and managed dependencies, including compatible Lua callbacks
under [separate Host delegation](#managed-lua-execution). Strategies do not
accept arbitrary Host file paths. Catalog text and binding intent are portable;
installed admission, socket grants and network resources are not.

For DoH over HTTPS/TCP or DoT, select the bound Direct as **Transport via**.
Keep certificate verification enabled and provide a nonrecursive bootstrap
resolver for hostname endpoints. Configure the strategy for the destination TCP
port. Before changing or removing a referenced Direct, update its DNS detours.
For UDP, QUIC, IPv6 and provider-specific cases, see
[transport admission](#transport-admission) and the
[compatibility inventory](#compatibility-inventory).

## Transport admission

The Linux systemd broker can stage ordered TCP and UDP profiles against a
single queue and engine. It matches the configured destination ports separately
for IPv4 and IPv6. The root-owned installed profile must opt in with
`"ipv6": true` and have a qualified IPv6 route on the same nominated egress.
An explicitly IPv6-only Strategy is rejected if the profile cannot admit it.

The Direct editor preserves `bind_interface` and explicit IPv4/IPv6 source
addresses. The interface must match the installed egress, and any selected
source must be an assigned unicast address on that interface. OFF leaves
these ordinary Dial settings in place. A mismatch rejects the edit rather
than selecting another source or replacing the live generation.

Plain TCP and UDP DNS can use the same **Transport via** selector. Cover
the resolver port and endpoint family; UDP requires both UDP and TCP on
that port because a truncated reply is retried over TCP. The DNS editor's
applied state describes the selected binding, not a native packet match.

DoQ and DoH3 use the existing DNS **Transport via** setting and require a Core
build with QUIC. Configure a native QUIC action for the DNS port in every
admitted endpoint family. A conditional list match alone is not enough, and an
earlier matching pass-through profile can prevent coverage. Keep authentication
and explicit nonrecursive hostname bootstrap enabled. The broker rejects an
uncovered DNS detour before replacing the current batch.

Resolver endpoints on the same Direct with the same port, address family and
transport coverage share one admission requirement; their DNS settings stay
independent. Coverage checks are bounded by the broker request frame, not a
resolver count. They do not allocate additional rules, queues or descriptors.
A refusal identifies the uncovered port, family and required transport.

Use the existing Strategy editor for ordered profiles and bounded native
filters. Under **Shared native lists**, create a HostList (domains) or an
IPSet (addresses or prefixes). Select lists by ID in a profile's **Native
filters**. Choose either inline entries or shared lists for each inclusion
or exclusion filter. When a filter references several lists, it matches
entries from any of them. These filters apply to the selected Strategy.

Editing a referenced list revalidates all its Strategies in the same catalog
transaction. A changed active Strategy is reapplied as a new revision; an
unused list edit does not restart the engine. Remove the references before
deleting a list. Strategy export includes the referenced lists; import rejects
an existing list ID with different contents rather than overwriting it.
To return to a build that supports one list per filter, use a catalog backup
made before the first multi-list assignment.

The QUIC action defaults to the original engine's pinned blob. An operator
may add `"allowCustomBlobs": true` to the root-owned installed profile to
admit bounded catalog QUIC decoys, in addition to the existing delegation
required for editor-managed strategies. Each managed QUIC asset stores up to
16 KiB under a stable ID, matching the pinned engine's inline hex limit. The
selected path MTU can limit delivery. Active assets count toward the existing
broker frame and engine argument budgets. Asset edits re-seal referencing
strategies. The broker checks Host permission for each new generation. Only the
built-in blob qualifies as QUIC DNS
coverage. Do not put secrets in an asset: these bytes are transmitted as
configured. Host file paths are never admitted. Bounded native
Circular requires the installed selected TCP return-path capability.

### Managed Lua execution

In the Strategy editor, select the exact Lua source revisions in dependency
order and reference a declared callback in the native Strategy. Saving or
importing source never applies it. Imported libraries require a provenance
note and explicit approval for the selected revision. Strategy ZIP/JSON does
not carry that approval to a new import.

The root-owned installed Host profile must separately set
`"allowManagedLua": true` along with its managed-strategy delegation. The
broker seals the selected sources in an inherited descriptor and checks their
initializers using the pinned nfqws2 engine before replacing an active plan.
The input check clears timers from its own process after initialization and
validates the action names. The admitted generation runs its timers normally.
An invalid source or missing dependency is refused without retiring the
active generation. No changes to Panel or Core privileges are required.

Managed callbacks receive selected packet data and private per-flow Lua state.
They can pass, drop or return a validated edit with `VERDICT_MODIFY`. The edit
must preserve the admitted address family, endpoints, transport and fragment
offset. Raw sends require a current TCP or UDP action and preserve its
flow, mark and output device. Each binding has its own native timer names
and callback resolution. File metadata and the shared native conntrack
helpers stay in the trusted engine environment. `require` resolves only
selected dependencies. Authorize reviewed code for this engine context.
Managed Lua shares the engine's CPU and memory.

A paused native profile retains its exact Lua selections in the catalog.
When all callbacks using them are paused, their source stays out of the
active definition. Removing `--skip` requests normal Host admission for the
selected revisions. Exporting a strategy with managed Lua requires an
administrator, including while the profile is paused.

Set `"observeNativeProfiles": true` in the root-owned installed profile to
record native profile matches for the next engine generation. Refresh the
Runtime view to see the profile IDs that ran. The engine reports each
matched profile at most once per binding per generation; a match does not
report a packet verdict or prove that an action changed traffic. No packet
contents, destinations or debug output are logged. This is off by default and
adds no work when there is no active engine.

The systemd profile does not apply to OpenWrt or FriendlyWrt. The standalone
broker uses the existing procd manifest to attest the main Panel process.
Its separate, explicitly provisioned `native-linux-procd-nft-nfqueue/v1`
profile pins the package engine under `/usr/lib/solovey-zapret-engine`.
The broker journals the persistent deny's boot, namespace, kernel handle
and rule digest before it grants any socket. The standalone profile does
not destroy TCP sockets: OFF keeps denial in place until the marked TCP
inventory has drained. An installation without the profile does not start
an engine.

Stock fw4 and the scoped-stop-only r3 package are still refused. For an
explicitly provisioned procd profile the separate [firewall4 overlay](../deploy/openwrt/overlays/firewall4/README.md)
can attest a mark-preserving lifecycle. The broker checks both the packaged
renderer identity and the currently applied policy under fw4's existing
lifecycle lock. This is limited to local sockets. It does not admit TUN,
forwarded flows, offloading or other foreign hooks. SDK and namespace proof
do not establish installed target acceptance.

## Optional scoped TUN ingress

TUN requires separate, administrator-owned provisioning. The normal installed
broker unit does not expose `/dev/net/tun`; the operator must make the device
available to that unit only. Panel and Core still have no network capabilities
or device-node access. Use one Linux TUN inbound named `svzap-tun0` with a
single IPv4 or IPv6 address prefix, an MTU from 1280 to 1500, disabled DNS and
no automatic routes or redirects. Select `gvisor`, `system`, or `mixed`.
The tag, address, MTU and stack must match the root-owned `tun.inbound` profile.
Omitting the stack in an existing operator profile selects `gvisor`. Both
`gvisor` and `mixed` require a Core build with gVisor support.

For `system` and `mixed`, reserve the inbound address and its next usable
address for the kernel TCP stack. The pair must be inside the configured
prefix and outside the client's address, destination scope, Host interface
subnets and existing specific routes. The broker adds a host address for the
listener and a host route for the synthetic peer. It removes both with the
TUN device. The retained INPUT guard admits the synthetic pair during the
live generation. Reserve INPUT priorities -151 to -149 for those checks.
The Host firewall can apply its policy to this traffic before or after that
block.

The profile's `tun.scope` names one stable ingress interface, one client IP,
one destination prefix, a reserved route table, and a rule priority. The
inbound address, client and destination must use the same address family. The
operator provisions the exact ingress/source/destination lookup followed by a
terminal `prohibit`, after the standard `local` rule and before any competing
policy rule. The table must be empty outside an active generation. The Planner
validates the scope and the broker is the only device/route writer. It admits
only its nonpersistent TUN route and rejects conflicting hooks. The
operator must preserve the scope, reservation and terminal rule across restart;
firewall managers or privileged software that can replace them are not a
supported coexistence profile. No service changes the default route or
automatically enables IP forwarding.

Routing still chooses the outbound. A marked Zapret Direct shares the same
engine and queue as other protected flows; ordinary outbounds are not converted
to protected Directs by the TUN. Ingress and established return forwarding use
an exact device/index and endpoint match for TCP/UDP in the admitted family. The retained
deny blocks kernel forwarding or local delivery for the reserved ingress if
admission is lost, even if Core still holds its descriptor. The separate
one-shot descriptor endpoint is bound to the same Panel process and grant; the
framed broker transport still denies generic descriptor transfer. Add, edit,
or remove the managed TUN through a full Core generation. Remove it before the
last Zapret binding is switched OFF. Ordinary Direct remains available after
OFF; the administrator's independently provisioned ingress prohibit remains.

## Lifecycle ownership

The Outbounds owner validates each explicit egress binding and renders the
candidate from one database view. It sends the complete batch to the broker.
The component resolves ordered profiles, the Network Planner allocates marks,
and the broker publishes the batch only after it can serve every member.
Neither the resolver nor the broker chooses a replacement outbound on failure.

There is no fixed binding count. The framed request and root-owned
profile have byte limits. The broker accounts for open descriptors, one
listener and bounded handoff workers per binding against `RLIMIT_NOFILE`.
The Planner allocates one distinct, non-reused mark serial per binding.
The complete nftables transaction must fit one netlink datagram; each
admitted family and port adds selectors to that transaction. The Component
compiles one bounded native argument list and, if enabled, allocates trace
slots only for its compiled profiles. The limiting resource can depend on
the chosen profiles and host. Edit validation previews mark slots and checks
the complete arguments and rule transaction without consuming a mark,
starting an engine, or replacing the live rules. Activation checks again
against its own allocation. Reduce port/profile scope or disable a binding
if the reported budget cannot fit; no partial batch is installed.

Activation preflight also checks available Host memory and the tightest
applicable cgroup v2 hard limit (`memory.max`) in the broker's ancestry.
It separately reports insufficient headroom before throttling (`memory.high`),
which is not a kernel allocation limit. The candidate needs space for its
arguments, selected Lua bundle and loader allowance, the pinned NFQUEUE receive
buffer, and an engine working set. Unselected catalog entries are not charged.
For a replacement, the working-set
estimate incorporates the active engine's observed peak resident memory while
that engine is still running. A replacement that cannot fit even before
accounting for its arguments is rejected before the more expensive profile and
rule validation. A candidate that clears that check is measured again with its
compiled arguments before a configuration save retires the active generation.
Editing an inactive catalog entry does not reserve runtime resources. This snapshot is
not a throughput forecast or a guarantee against memory or CPU contention
after admission. It does not replace the kernel queue limit or the retained
deny and does not route protected traffic through a fallback.

The architecture budget entries for the batch are reviewed individually:

- `resolveZapretStrategies` uses the component's binding resolver for each
  pre-checked Direct. The Direct type is an assertion about the attached
  outbound, not a routing default. The resolver supplies family-specific
  packet scope; the existing Network Planner allocates the resources.
  The blob-aware resolver adds only an aggregate capability requirement from
  the already-verified definitions. The root-owned broker profile authorizes
  that requirement, without changing Direct selection or packet scope.
  Native profile evidence compiles the same verified bindings and marks with
  an optional observation callback. Its private sink belongs to the installed
  engine generation; only the existing verified observation verb reads it.
- `validateDialedDNSDetours` applies the existing explicit detour check to
  all six dialed remote DNS transports. It does not select an outbound or
  provide a fallback resolver; encrypted bootstrap checks remain.
- `NewBox` still registers the pinned Core's existing default Direct. The
  source fingerprint changes because the inbound construction now passes a
  transient device opener to the one prepared TUN; the default outbound and
  Routing decision are unchanged.
- `installedZapret.prepare` owns one batch worker and one watcher, started
  only after all endpoints and the owned table are ready. The watcher exits
  with the batch authority. Each admitted listener is joined; losing any
  listener or the engine cancels the batch. Closing the admission table and
  joining the listeners precede engine retirement. PID 1 retains the deny
  table until the broker can prove all previously marked sockets have drained.
  The worker and watcher use the existing peer liveness check on a
  duplicated close-on-exec pidfd. The batch owns the duplicate and closes it
  only after the watcher and listeners have exited; preparation failure
  closes it before returning. An interrupted poll is retried with the same
  descriptor; an unobservable or dead peer still cancels admission.
  The optional TUN adds at most one joined listener to that same batch. It
  terminates after attempting the single attested handoff, or when the batch
  retires. An unexpected listener failure cancels the batch. After closing the
  admission table, the broker revokes the link before releasing its own FD.
- `startZapretEngine` has one waiter per actual child. It reaps the child and
  reports its result before closing `done`. Failed preparation and normal
  retirement use the same bounded pidfd-backed stop path.

## Compatibility inventory

This inventory uses Product's `core/registry/{outbound,endpoint,dns}.go`
declarations and the actual pinned option/constructor sources: Official
`d127962a18c5a4ad5d56af0f4ed80a71bdb6e55f` and Extended
`93a6b5253918400a6e6bdeaae397a4563144d309`. Ordinary Core availability still
depends on provider, compiled features and platform. Lack of Zapret admission
does not make the corresponding Core feature unavailable.

| Product egress class | Disposition and owner |
| --- | --- |
| Direct, both families | **Qualified** for admitted TCP/UDP, including owned source addresses and compatible explicit interface. ICMP is **not applicable** to this TCP/UDP binder. In both providers, `protocol/direct/outbound.go` rejects a Direct's own Dial detour. |
| Inclusive TCP/UDP port ranges | The editor, native compiler and Host Planner carry positive ranges without enumerating ports. The installed nftables classifier includes both endpoints. For a protected Direct, a marked socket outside all admitted scopes is denied, not sent unprotected. Unselected Outbounds retain their ordinary behavior. |
| Fixed HTTP CONNECT, VLESS native TCP; fixed Hysteria2 and TUIC UDP | **Qualified** on both installed providers (#310, #314). Only the outer transport is visible. No claims for traffic decrypted on the remote proxy. |
| VMess, Trojan, AnyTLS, ShadowTLS, SSH; fixed V2Ray HTTP/WS/gRPC/HTTPUpgrade, and QUIC with the appropriate build | **Source-equivalent** when the variant uses the fixed endpoint and supplied dialer (`protocol/*/outbound.go`, `transport/v2ray*`). `internal/entities/outbounds/zapret_outer.go` classifies TCP vs QUIC and checks port and family. These are not individual installed passes. |
| SOCKS4/4a and SOCKS5 with UoT | **Source-equivalent** with fixed TCP scope. SOCKS5 UDP ASSOCIATE can return a different peer and port. The logical TCP network preference alone does not constrain the native detour caller. |
| Shadowsocks and built-in SIP003 plugins | The native `obfs-local` HTTP/TLS and `v2ray-plugin` WebSocket modes use the shared TCP dialer. `v2ray-plugin` QUIC uses the same fixed port over UDP and requires a QUIC Core build. Without UoT or multiplexing, the native UDP path uses the server UDP port. The selected strategy must cover every projected outer protocol in the server IP family. Plugin options retain their original syntax. |
| Hysteria2 UDP port hopping | **Qualified** on Official and Shtorm Extended for an IPv4 stream observed across two configured hop ports. The original Core options keep their configured ranges and interval. A selected strategy must cover every configured UDP hop in each selected IP family. A coverage gap rejects the replacement and retains the current generation. OFF restores the ordinary path. |
| Hysteria2 Realm | Realm opens rendezvous and dynamically selected peer sockets. These require an admission grant that covers both paths. |
| mKCP and XHTTP | Shtorm Extended loopback tests verify the transport and socket handoff, not an installed NFQUEUE path. mKCP requires UDP coverage for the fixed server port. XHTTP uses TCP for HTTP/1.1 and HTTP/2; it uses UDP for HTTP/3 when the first TLS ALPN is `h3`. An XHTTP download can share the grant when it uses the same server, port and outer transport and its `detour` is empty. Activation rejects a download that would need a separate grant. Official does not provide these transports; saved configuration is preserved. |
| Snell v4 and v6 | **Qualified** for v6 with a fixed IPv4 outer TCP socket on both installed providers ([#318](https://github.com/MalenkiySolovey/solovey-ui/pull/318), tested `f80f955b`). The fixture observed TCP and UDP-over-TCP, wrong-port rejection, denial after engine loss and OFF restoration. v4 is **source-equivalent**: `protocol/snell/outbound.go` gives both clients the shared dialer and the configured server, and `ListenPacket` uses the same outer TCP path. An enabled binding requires a covered server port and family on the owning hop. A detoured Snell remains an intermediate hop; OFF preserves its detour. |
| Hysteria v1 outer UDP | The fixed endpoint and `server_ports` ranges use the shared UDP admission. The strategy must cover the selected IP families and each configured port. XPlus wraps the admitted socket. Use UDP-level profiles for XPlus because its obfuscation masks the QUIC payload. |
| TrustTunnel | **Qualified** on Shtorm Extended with a fixed IPv4 server. The installed client used TCP with HTTP/2 and UDP with HTTP/3 when `quic` was enabled. The strategy must cover the outer transport, server port and address family. An uncovered port preserves the active generation. The installed test verified selected denial after broker loss, recovery and OFF. |
| Mieru | **Qualified** on Shtorm Extended with a fixed IPv4 peer. The client uses the configured TCP or UDP transport. The strategy must cover the fixed port and every configured `server_ports` range for that transport and each selected IP family. The installed TCP test combined a fixed port and a range, and an uncovered range preserved the applied engine and queue. The UDP peer passed the selected path round trip. |
| Sudoku | **Qualified** on Shtorm Extended with a fixed IPv4 peer and WebSocket masking. The pinned client opens the configured outer TCP socket through the native dialer. The installed test verified the selected path, denial after broker loss, management continuity, recovery and OFF. |
| Naive (native Cronet) | An Outbound with a fixed IPv4 proxy address and explicit port can request the installed Linux socket path on a Core built with native Naive. Only IPv4 TCP for HTTP/2 or IPv4 UDP for HTTP/3 is admitted, with matching strategy coverage for the configured port. Cronet's separate IPv6 UDP reachability socket is not included, even if the strategy covers it. Hostnames, loopback, IPv6 proxy addresses and a direct binding on a detoured Naive Outbound are outside this scope; ordinary Naive operation does not require this binding. |
| Tor and Extended Call | **Unqualified**: Tor has an embedded client and a local SOCKS boundary; Call delegates to a separate bridge/client. Neither has the fixed selected-FD contract verified by this integration. |
| MASQUE L4 relay | On Shtorm Extended, a named Direct `detour` can own the outer QUIC/UDP socket when `use_l4_proxy` is enabled. The Zapret binding belongs to that Direct Outbound, and its strategy must cover the actual relay destination and transport. Profile enrollment uses `profile.detour` independently; the relay binding does not cover that path. The controlled relay test verified socket admission and refusal, not interception of an installed MASQUE flow. A direct binding on MASQUE itself and CONNECT-IP remain unqualified. |
| OpenVPN and OpenConnect | The existing named Direct detour owns the outer TCP or UDP socket. A controlled Shtorm Extended test verified the first OpenVPN TCP/UDP exchange and the first OpenConnect HTTPS exchange with `no_udp` enabled, including denial before connect and ordinary exchange with Zapret off. These checks do not establish DTLS, full tunnel setup, handling of inner traffic or installed NFQUEUE. There is no direct Zapret binding on the VPN device. |
| WireGuard, Tailscale and Bridge | **Unqualified** for direct device binding: WireGuard sets up its own device and peer routes, and Tailscale creates additional packet listeners. Bridge is not registered by Product; its direct TUN, nftables and route changes require the existing Planner and broker authority. |
| Block; Selector, URLTest, Extended Bond/Failover/limiters and delegating detours | Block is **not applicable**. Groups and limiters invoke member outbounds: the binding belongs to a compatible member, not its container. Frontend reports a statically unambiguous egress in a supported chain; for dynamic group selection it does not infer current state from default order. Missing or ambiguous references do not create a fallback. |
| Upstream-only registrations | Not promoted to Product support. `core/registry` is the source of Product exposure; upstream-only registrations, build-disabled implementations and old metadata are not evidence of an available egress. |

| Shared inputs | Disposition and reason |
| --- | --- |
| `routing_mark`, `default_mark` and RPDB | A selected outbound can use an explicit routing mark in the spare bits `0xc0000000`. List the exact unsigned values in `routingMarks` in the operator-owned `/etc/solovey-ui/zapret.json`. Use RPDB masks that exclude the Zapret generation and approval bits. The existing broker applies the combined mark before dial or UDP listen. The installed hooks require the approved interface and next hop. A selected outbound inherits `route.default_mark` when `routing_mark` is zero or omitted. The Host must delegate the effective value. The broker writes it during the same socket handoff. Other Core dialers continue to inherit the saved route default, including with Zapret OFF. Their normal sockets require Linux authority for `SO_MARK`. |
| `netns`, `network_namespaces` | An empty selected Dial namespace is supported and preserved. A named namespace has a different socket namespace from the installed admission broker. Namespace holders and `unshare` require separate platform authority. `protect_path` remains runtime-only authority. |
| `default_interface`, auto-detect, network strategy, fallback | A selected outbound can inherit `route.default_interface` when it matches the operator-approved interface. The Core applies the fixed bind and the broker verifies the socket's device index. An explicit device or source retains the Core's normal precedence. With `auto_detect_interface`, the Core keeps its native interface selection. The broker verifies an existing device bind and allows the Core to complete its first UDP bind after handoff. The packet guards require the approved output interface and next hop. If auto-detection chooses a different path, the selected flow is denied. Native `network_strategy` selection requires a platform exposing network interfaces to the dialer. The provider's source, device and TFO conflicts still apply. |
| Timeouts, keepalive, reuse, address ordering, UDP fragmentation, bind-without-port, TFO and MPTCP | No blanket Zapret denial. Both providers retain these native Dial fields and platform checks. Timeout/keepalive/reuse/bind-without-port affect the same socket setup; alternate family/device and kernel-created MPTCP subflows are not new installed guarantees. |
| TCP/UDP DNS, DoT, DoH, DoQ, DoH3 | **Qualified** for explicit admitted Direct given endpoint family, port, same-port TCP retry for UDP, build capability and nonrecursive bootstrap. Over a proxy, only the fixed outer path is protected. Implicit selection isn't marked automatically. Explicit `tls.insecure` is preserved with a DNS editor warning: TLS authentication is not a packet admission requirement. Default verification and ordinary Core TLS validation are unchanged. |
| Extended DNSCrypt (`sdns`) | An explicit admitted Direct can carry certificate discovery and encrypted queries over UDP to the IP and port in the DNSCrypt stamp. There is no TCP retry or independent Zapret switch. The installed generation must cover the stamp's UDP port and address family. Official can preserve an inactive SDNS record but cannot use it as an active resolver. An encrypted query taking this Direct does not imply that the selected strategy modifies it. |
| Hosts, fakeip, local, resolved, DHCP, mDNS, native VPN DNS and Extended fallback | No independent Zapret switch. Hosts/fakeip have no remote socket; local/resolved use resolver-specific ownership; DHCP/mDNS use interface discovery; VPN DNS uses its endpoint. Extended fallback delegates to the already configured DNS transports and does not open a distinct resolver socket. |
| TUN stacks, auto-route, auto-redirect, DNS mode | The prepared gVisor, system and mixed stacks use one operator-approved family and ingress scope. System and mixed use the reserved local TCP addresses. Automatic routes, redirects and system DNS require separate Host authority. |
| Native options and Lua | The Component owns typed profiles, source review and managed dependencies. Combined TCP/UDP profiles retain one name, order and list scope; passive L7 selection and `pass` retain native selectors without transforming traffic. Native `--import` can inherit filters, compatible HTTP transforms and managed Lua callbacks from earlier named `--template` profiles. Nested imports preserve the effective filter scope, action order, payload and outgoing range for each action. An unused template contributes no engine profile or list bytes. Conflicting transforms require an explicit edit. A native filter can reference several managed lists in the same slot. Circular requires its complete return-path action sequence. Selected administrator source and compatible libraries execute through the [managed callback contract](#managed-lua-execution) after Host delegation. Unrestricted native helpers are not exposed to managed scripts: the pinned engine retains network authority after dropping its UID. |
| OpenWrt and FriendlyWrt | The standalone broker can recover its journaled persistent deny without a systemd FD store. Coexistence requires the exact opt-in stock-based firewall4 overlay and a verified installed policy, not a table name. A matching kernel, engine, feed trust and actual platform lifecycle must still be qualified on the installation. |
