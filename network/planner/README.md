# Local Network Planner

The Host module owns the shared intent and planning contracts. This package
implements the local Planner used by the Product: `Compile` coordinates the
managed protection table, and `CompileZapret` coordinates the owned packet path
from a typed binding and fresh host facts. Neither interprets Routing or DNS
policy, probes a host, executes a command or persists desired state. The existing
broker uses the platform adapter to materialize an accepted plan.

Identity binds Local HostRef, semantic owner, ResourceRef, desired/input revision,
canonical resource/effective endpoint revisions, observed-input and adapter
revisions, current allocation facts and owner-supplied management continuity.
Equivalent input ordering has the same identity; changed observed inputs require
a new plan even when generated configuration bytes would be unchanged.

The existing owner operation fence must surround candidate acceptance and the
immediate pre-mutation `CheckAccepted`. The candidate receipt binds exact
validated artifact bytes. Typed conflicts precede mutation. Candidate validation
is configuration proof, never data-plane or end-to-end evidence. Only the narrow
network platform adapter may materialize the plan through the existing broker.

`Compare` describes bounded owned drift. Late observations cannot authorize a
repair. A managed-looking name never proves ownership, and foreign allocations
cannot be adopted or cleaned up. Repairs and rollback must use the same existing
Change/resource fence and authenticate the current owned before-image.

Desired state, operations, recovery checkpoints, Jobs and Health remain with
their respective owners. The Planner has no database schema, global reconciler,
global last-known-good store or generic resource administration.
