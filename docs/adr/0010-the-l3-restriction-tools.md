# ADR 0010: The L3 restriction tools

## Status

Accepted. Amends ADR 0007 decision 3 for two tools only.

## Context

ADR 0007 made `cmd/mcp` and `cmd/a2a` read-only at authority L1, and four fitness tests keep them so: an allowlist of
the identifiers their sources may reference, a method-set pin on the `Reads` seam, a write-verb test over tool names,
and a test that every tool is read-only and L1. ADR 0009 added area restrictions: a supervisor keeps automation out of
an area so a person may enter. The operations agent that talks to supervisors can propose that restriction, and the
agent-authority rule of the fleet says what such a tool must look like: authority L3, a dry run that previews and
changes nothing, the human's confirmation in the caller, and an attributable write. The repository has no L3 tool yet,
and the sensors refuse one by construction. Widening the charter needs its own decision, and this is it.

## Decision

1. `cmd/mcp` offers two authority L3 tools, `request_area_restriction` and `lift_area_restriction`. L3 means: the tool
   changes state, and a human confirmation sits between the proposal and the call. The confirmation lives in the
   CALLER (the ops agent's approval), never in this context: the endpoint is unauthenticated and cannot verify a human.
   The tool's `dryRun` (absent or true) answers the proposal and writes nothing; `dryRun: false` executes. A dry run
   validates what an execution validates (the same checks, in the same order, with the same error), so a human is never
   shown a proposal the execution would refuse. A zero value is never an execution: only an explicit `false` executes.
2. Every other tool stays L1, and the A2A agent stays read-only (every skill L1). The charter of ADR 0007 decision 3
   is amended for these two tools only.
3. The write seam is the application `Service` behind a four-method interface, `RestrictionWrites` (request, lift,
   read one, preview). The adapter names only value types and that interface: it never names `usecases.NewService`, a
   repository or the event sink. Only `cmd/mcp` constructs the write side: a second pool (`postgres.NewPool`), the
   unit of work, the flow lock, the repositories, the command outbox, the inbox and the event sink. It starts no
   dispatcher, relay or tick: the rows it commits (the restriction, its events, the leg cancellations) are executed
   and published by `cmd/api`, the one replica that runs them. The read tools keep their READ ONLY pool.
4. An agent-initiated write is attributable: the events carry `initiated_by` `{via: "mcp", proposal_id, approved_by,
   agent_id}` as data, never as a CloudEvents extension; a REST write carries none.
5. Idempotency: the caller mints `restriction_id` (1 to 100 characters, counted as characters), and a retry of the same
   id with the same request answers the same restriction; lifting is idempotent by state. The tools declare
   `IdempotentHint: true`, `ReadOnlyHint: false` and `DestructiveHint: false`. An execution without a restriction id
   is refused, and a lift names who asks, as the REST lift does.
6. Non-goal, in the shared words: none of this is a safety function. A person is protected by the robot's own
   safety-rated scanner and stop circuit. "Area cleared" means "the fleet controller holds no reservation there and
   sends no robot there".
7. The sensors are extended and none is deleted. `TestAgentSurfacesAreReadOnly` becomes
   `TestAgentSurfacesExposeOnlyTheirApprovedWrites`, with an allowlist per surface and per directory (the A2A surface is
   unchanged); the write-verb test applies to the read tools and a new test requires every tool with a write verb to
   be L3; the read-only test covers the read tools and a new one covers the write tools. The rule "allowlist, not
   denylist" is kept: a new write use case is refused without having to be named first.

## Consequences

- `cmd/mcp` holds two pools: the READ ONLY one for the read tools and the read-write one that the two use cases
  write through. Its write wiring has no subsystem client, no kicker and no metrics. The only tunable the two use
  cases read is the deadline of the cancellation command, and `cmd/mcp` takes the default
  (`usecases.DefaultConfig`), which equals `cmd/api`'s `LEG_REQUEST_DEADLINE_SECONDS` default. A deployment that
  sets that variable for `cmd/api` gives the cancellations of an agent-initiated request the default deadline, because
  `cmd/mcp` does not read it.
- The method-set sensor cannot refuse an unapproved use-case METHOD selected on the seam's value: its verb list is
  about repositories and pools. The guard is the per-directory allowlist (the adapter names value types and the seam
  only, so a method outside the interface cannot be selected on anything) and the pin of the interface's exact method
  set.
- The A2A agent offers no way to request or lift a restriction; an A2A skill that wrote would need its own decision.
- The error vocabulary of the MCP surface gains `unknown-area`, `area-already-restricted`,
  `area-restriction-conflict` and `area-restriction-not-found`, the slugs of REST, and `invalid-argument` for a bad
  argument. They are tool errors: nothing is stored and no replay class applies.
- The tool counts are stated by class: five L1 tools and two L3 tools on `cmd/mcp`, five L1 skills on `cmd/a2a`, and a
  fitness test compares each sentence with the registry.
