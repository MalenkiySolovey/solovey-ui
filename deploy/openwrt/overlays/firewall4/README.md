# Optional OpenWrt firewall4 coexistence overlay

This patch series extends firewall4's own package (`2025.03.17~b6e51575-r4`)
on the frozen OpenWrt 25.12.5 base. It adds no service, automatic installation,
default dependency, or separate firewall owner. It does not change the
explicit administrative `fw4 flush` command. That command can still remove
foreign and retained tables and must not be used with protected sockets alive.

Build from the exact OpenWrt 25.12.5 package tree at
`f0a60eee2fe051741c643ea6118718aae1ef17fb` or the frozen FriendlyWrt tree at
`dc0d9dc877638c2107998c180e8741260a352a66`. Both pin firewall4
`b6e5157527d361f99ad52eaa6da273cb0f2dfd59`. `apply.sh` stages the two patches
into the existing recipe: scoped stop first, any vendor fullcone patch next,
coexistence last. It creates no key or release. Build with the appropriate
target SDK and verify the exact renderer digest with `render-identity.sh`.
The Product's `Zapret namespace qualification` workflow can build and
authenticate official SDK candidates for x86/64 and rockchip/armv8. Its keys
are only for that fixture. The FriendlyWrt patch composition is distinct from
a FriendlyWrt binary or kernel ABI witness.

## Lifecycle and scope

Once the operator has approved a trusted package feed, target preflight and
rollback, they may explicitly provision a root-owned, non-symlink file
`/etc/solovey-ui/fw4-coexistence` with the single line
`solovey-zapret-fw4/v1` and a trailing newline. An administrator-approved
`fw4 restart` then validates and replaces the old fw4 table in a single
transaction. Ordinary reload validates the exact fresh UCI/ubus snapshot
before applying it and publishes `fw4.state` after the kernel accepts it. A
rejected render or transaction leaves previous rules and state in place. The
regular marker chain is rendered in the same transaction, and Product also
verifies the packaged renderer and hook shapes. Restart never stops the
previous verified policy as a prerequisite to validating its replacement.

Normal zones, filters, typed UCI/ubus rules, and typed ipset files continue to
use the stock renderer. MARK rules must leave bits `0x3fffffff` unchanged.
Policy affecting routing, matching, or accessibility still has its ordinary
effect within this scope; preserving marks does not authorize an otherwise
blocked connection. Comment-only nftables includes (including the stock sample)
are accepted but not reopened by nft. Executable nft or shell includes,
including automatically found fragments, cannot be proven to preserve the
reserved bits or independent table ownership in this profile and are refused.
Use typed UCI rules and data sets where applicable. The overlay does not
qualify TUN/forwarding or flow offloading. Other applications with relevant
foreign hooks remain outside the broker exception.

Scoped service stop removes `inet fw4` only; ordinary fw4 filtering is absent
until start, while the independent retained deny stays in force. Do not stop
the firewall as a routine way to change policies. Direct root nft edits,
external writers and replacement or rollback of installed firewall scripts
are outside the lifecycle contract. To remove the opt-in or roll back the
package, first turn Zapret OFF, drain/recover any old marked sockets and
verify retained-deny retirement. Back up the policy and have console and
trusted rollback access before any package change. Never switch a live
protected generation to an unverified renderer.
