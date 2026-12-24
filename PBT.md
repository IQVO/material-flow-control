# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzParseLayout` | `internal/config` | FuzzParseLayout: any bytes either parse to a layout or are refused, never a panic; an accepted layout is internally consistent: every AS/RS, station and port the accessors list resolves to a place, the stations are listed in ascen |
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted document is one JSON value (trailing data, including a stray closing bracket, is never accepted), or empty (documented: an absent docume |
| `FuzzParseSkillRequest` | `internal/adapters/inbound/a2a` | FuzzParseSkillRequest: any text part either becomes a request that names a skill or a 400 malformed-skill-request problem; never a panic, never a request without a skill. |
| `FuzzSkillArguments` | `internal/adapters/inbound/a2a` | FuzzSkillArguments: whatever the arguments document, a skill answers either data (valid JSON and a summary) or a 400 problem (404 for an id the reads do not know); never the 500 internal-error fallback, never a panic. |
| `FuzzViewEnum` | `internal/adapters/inbound/a2a` | FuzzViewEnum: a view outside the skill's enum is always a 400 invalid-argument problem that lists the allowed values and never echoes the caller's text; an enum value never answers a 500. |
| `FuzzAreaToolArguments` | `internal/adapters/inbound/mcp` | FuzzAreaToolArguments: for any arguments of the two authority L3 tools, with never-failing use cases: - the only refusal is an invalid-argument tool error (never a panic, never another slug); - a call that is not an explicit dryRu |
| `FuzzDecodeJSONAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/http` | FuzzDecodeJSONAcceptsOnlyOneJSONValue: any request body either decodes or is rejected; an accepted body is exactly one JSON value (trailing data, including a stray closing bracket, is never accepted). |
| `FuzzValidKeyIsTheFleetKeyRule` | `internal/adapters/inbound/http` | FuzzValidKeyIsTheFleetKeyRule: a key is accepted exactly when it is at most 128 bytes of printable ASCII (0x21 to 0x7E, no space). The empty key passes validKey on purpose: the middleware answers it earlier as "required". |
| `FuzzRejectNULIsTheIdentifierRule` | `internal/adapters/inbound/http` | FuzzRejectNULIsTheIdentifierRule: an identifier is accepted exactly when it has 1 to 128 characters and no control character; a refusal is an invalid-parameter error. |
| `FuzzTransportRequestBody` | `internal/adapters/inbound/http` | FuzzTransportRequestBody: any body either is refused or decodes to a request whose due time is UTC and whose fields are the body's own, with Validate (the domain's rule) as the only further judge; nothing panics. |
| `FuzzConsumersHandleEventData` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleEventData: a well-formed CloudEvent envelope around ANY data payload never panics a consumer; the outcome is nil or a classified poison message (errPoison), never a retryable error; an applied fact carries every |
| `FuzzConsumersHandleRawMessage` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleRawMessage: any bytes at all on the topic never panic a consumer; they are skipped, applied or classified poison, never a retryable error. |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestStationQueueModelProp` (+`Coverage`) | `internal/domain/stationqueue` | Join, Admit, Leave, Drop, SetBufferLimit and the reads against a model of waiting entries, holders and the admission counter: slots only below the limit (a lowered limit never evicts), D11 admission order, exact admitted occupants (seq, time), refused commands change nothing, positions, Snapshot/Restore round trip (wave 2). |
| `TestContainerTrackModelProp` (+`Coverage`) | `internal/domain/containertrack` | Every command against a model of the reservation, hold, position, last update and move log: one active order, a held container takes only the internal move, refusals (`errors.Is`) change nothing, the first hold is kept and raises the one event (compared field by field), every move logged once, the whole snapshot and Restore(Snapshot()) (wave 2). |
| `TestTransportOrderModelProp` (+`Coverage`) | `internal/domain/transportorder` | Every command of the order (facts on known, unknown and wrong-kind legs, retries, re-plans, D15 cancellation predicted by the model, CancelForArea, RestartClock, completion, failure) against a model that keeps its own copy of every leg: every return, error and event field by field, the whole snapshot after every step, legs in order one at a time, Restore round trip (wave 2). |
| `TestValidateMatchesTheContractProp` | `internal/domain/transportrequest` | TestValidateMatchesTheContractProp: a request is valid exactly when the relationship-1 contract says so (ids of 1 to 128 characters without control characters, a container id matching ^[A-Za-z0-9._-]{1,64}$, a known purpose and pr |
| `TestFingerprintIsTheContentOfARequestProp` | `internal/domain/transportrequest` | TestFingerprintIsTheContentOfARequestProp: for valid requests the fingerprint ignores the id, the time zone and sub-microsecond time (what Postgres keeps), and differs whenever any other content differs; Normalized is idempotent a |
| `TestPriorityRankServesUrgentFirstProp` | `internal/domain/transportrequest` | TestPriorityRankServesUrgentFirstProp: URGENT ranks strictly before every other priority. |
| `TestAsrsSnapshotMathProp` | `internal/domain/capacity` | TestAsrsSnapshotMathProp: whatever counts asrs-control sends, the snapshot has no negative count, capacity per hour is units available times the per-unit rate, and the status is UNAVAILABLE without an available unit, DEGRADED with |
| `TestFleetSnapshotMathProp` | `internal/domain/capacity` | TestFleetSnapshotMathProp: the fleet is UNAVAILABLE exactly when no robot is online (whatever is available), DEGRADED with fewer robots available than exist, else AVAILABLE; open work is queued plus active legs, each clamped. |
| `TestStationSnapshotMathProp` | `internal/domain/capacity` | TestStationSnapshotMathProp: a station is DEGRADED exactly while arrivals wait upstream; free slots never go below 0 (a lowered limit with more occupants than slots reads 0 free); open work is occupants plus waiting. |
| `TestChangedPublishesExactlyWhenAPublishedFieldChangedProp` | `internal/domain/capacity` | TestChangedPublishesExactlyWhenAPublishedFieldChangedProp: the first snapshot is always published; a later one only when a published field differs (the measurement time alone never republishes); SameFacts is an equivalence that ig |
| `TestRequestValidationProp` | `internal/domain/arearestriction` | TestRequestValidationProp: Request accepts exactly the arguments the contract allows (an id of at most 100 runes, an area and a requester of at most 128 runes without control characters, a reason of at most 200 runes, a bound flee |
| `TestAreaRestrictionModelProp` (+`Coverage`) | `internal/domain/arearestriction` | Every command (the producer's facts, close/reopen answers, the deadline check, the lift) against a model of status, episode, stall, lift and both call ledgers: exact events, stall causes, stale episodes and unknown outcomes change nothing, invalid lifts refused unchanged, `Due`, keys, Rehydrate(State()) round trip (wave 2; replaces wave 1's `TestAreaRestrictionLifecycleProp`). |
| `TestPlanShapesEveryRouteProp` | `internal/domain/routing` | TestPlanShapesEveryRouteProp: for any two places of the floor the route is the one ADR 0002 prescribes. Nothing moves between one place and itself; nothing is routed TO a port (the leg chooses its input port when dispatched); an A |
| `TestAreaLookupsMatchALinearScanProp` | `internal/domain/layout` | New accepts exactly the automation areas a naive reading of the rules accepts (refusals are ErrInvalid); Areas, Area, AreaOf, Contains and AreaByBinding answer what a linear scan over the configured areas answers (wave 2, reference oracle). |
| `TestServiceModelProp` (+`Coverage`) | `internal/application/usecases` | RequestTransport, CancelTransport and Transport over the in-memory adapters against a model of request records and busy containers; replay of an id = same answer, no new event or command; reused id = conflict; committed events through the production CloudEvents encoder carry the model's type and subject on both streams (wave 2). |

## Model-based coverage (wave 2)

Fleet rule `property-and-fuzz-testing.md` section 1 classes. Every class-A package has a model-based rapid test with an
independent model, illegal commands (`errors.Is` plus an unchanged snapshot and no event), postconditions on every return,
error and event, an invariant action (`Restore(Snapshot())` / `Rehydrate(State())` round trip) and a generator-coverage
twin (`TestXxxPropCoverage`: every action ran and every non-initial state was reached at rapid's default 100 checks, which
is what gremlins runs). Each twin was run 200 to 1500 times with `-count` with no miss. Helper: `model_coverage_test.go` in
each package.

| Package | Class | Tests |
|---|---|---|
| `internal/domain/transportorder` | A: `Order` (legs PLANNED -> WAITING_STATION -> PENDING -> REQUESTED -> ASSIGNED -> PICKED_UP -> DONE / FAILED / CANCELLED; order IN_PROGRESS -> COMPLETED / FAILED) | `TestTransportOrderModelProp` (+`Coverage`), upgraded |
| `internal/domain/containertrack` | A: `Track` (reservation, clarification hold, position, move log) | `TestContainerTrackModelProp` (+`Coverage`), upgraded |
| `internal/domain/stationqueue` | A: `Queue` (waiting line, slot holders, buffer limit) | `TestStationQueueModelProp` (+`Coverage`), upgraded |
| `internal/domain/arearestriction` | A: `AreaRestriction` (REQUESTED -> CLEARED -> LIFTING -> LIFTED, revert, re-close, stalls, call ledgers); B: `Request` validation | `TestAreaRestrictionModelProp` (+`Coverage`), new (replaces the wave-1 lifecycle test); `TestRequestValidationProp` |
| `internal/domain/capacity` | B: `Asrs`, `Fleet`, `Station`, `Changed` (pure snapshot math) | the four wave-1 properties (unchanged) |
| `internal/domain/routing` | B: `Plan`, `StoreViaOtherInput` (pure route policy) | `TestPlanShapesEveryRouteProp` (unchanged) |
| `internal/domain/transportrequest` | B: `Validate`, `Normalized`, `Fingerprint`, `Rank`, `Accept` / `Reject` (value object, immutable records) | the three wave-1 properties (unchanged) |
| `internal/domain/layout` | B: the immutable validated layout and its lookups; D: the YAML spec (`FuzzParseLayout` in `internal/config`) | `TestAreaLookupsMatchALinearScanProp`, new |
| `internal/application/usecases` (`Service`) | application layer | `TestServiceModelProp` (+`Coverage`), new |

No class C: the read side (`queries.go`) builds its views from the repositories on every read and no projector consumes
events, so there is no replay to test. No class E package.

What wave 2 added to the wave-1 model tests:
- `transportorder`: the model keeps its own copy of every leg (From / To filled from the previous DONE leg, the presented
  output port, the resolved input port, robot, subsystem id, UpdatedAt / EndedAt) and the whole snapshot is compared after every
  step, so a refused command provably changes nothing (wave 1 compared ref, kind, status and seq only); every event is
  compared field by field (wave 1 counted types); `RequestCancel` is predicted from the model (wave 1 accepted the
  aggregate's answer and checked it was "explained"); new actions `CancelForArea`, `RestartClock`, `observe` (`Current`,
  `Previous`, `LegByRef`); the empty-plan refusal of both constructors; a replenish scenario (a MOVE starting on an output
  port, ruling P4-R6). The harness is an explicit 5-80 step loop over a weighted menu with an `advance` command that runs the
  real next happy-path command (and lets a STORE or MOVE in flight fail so the next advance re-plans or retries it): with 21
  uniform `t.Repeat` actions a two-leg order almost never completed. The coverage twin pools three rapid runs (one run missed
  the rarest state about once in 1500).
- `containertrack`: the model keeps `UpdatedAt` and the whole snapshot is compared (wave 1 compared five fields); refusals
  assert the unchanged snapshot; the hold event is compared field by field; Restore round trip; all six clarification reasons.
- `stationqueue`: the admitted occupants are compared exactly (seq from the model's own counter, admission time, ids);
  `Waiting()` is compared entry by entry with the model's order (wave 1 checked length and sortedness); refused Join / Leave /
  Drop assert the unchanged snapshot; `observe` action.
- `arearestriction`: a new model; wave 1 had no `CloseAnswer`, `ReopenAnswer` or `CheckDeadline`, never accepted a close (so
  the re-close of an accepted close the producer reopened was unreachable), and compared event types only.

## Not covered, and why

- The use cases beyond `TestServiceModelProp` (the AMR / AS/RS fact paths, the dispatcher, the restriction tick): example, BDD and
  integration tests only. The service model drives the request, replay and cancel paths; the fact paths need subsystem fakes.
- The subsystem dispatcher, outbox relay and tick: need clocks and fake subsystem servers; integration tests cover them.
- Postgres-backed behaviour and the real consumer run loop: integration tests (testcontainers, `make integration`).
- The MCP read tools and A2A read skills share their decoders with the covered ones; only the A2A skills and the two L3 MCP tools are fuzzed.

## Findings

- None. The targets above ran clean in the first fuzz sessions. The `dec.More()` bug the fleet kit fixes elsewhere is already fixed in this repo (`decodeJSON` and `handleResolve` use `atEOF`, `decodeStrict` uses `dec.Token()`), so `kit.py` changed no production code here and this PR has no production-code change.

## Observations (for the owner; no behaviour changed here)

1. Fixed in IQVO/material-flow-control#52: `transportorder.Order.RetryLeg(ref)` and `Replan(ref, ...)` did not guard against being called twice for the same failed attempt: a second `RetryLeg("to-1.1.1")` added a second leg with the same ref `to-1.1.2` (two PENDING legs, duplicate subsystem reference and idempotency-key base), and a second `Replan` appended a second set of legs. Not reachable (`usecases/amr_facts.go` and `asrs_facts.go` call them once, right after `LegFailed`, under the flow lock), so no API behaviour changes. Both now refuse with `ErrNotRetryable` when the failed leg is already superseded (the rule `Next` already used: a later attempt of the same seq exists, or a STORE that was re-planned has legs after it). The model dropped both restrictions (it retries and re-plans any ref and expects `ErrNotRetryable` for a superseded one). Regressions: `TestAFailedMoveIsNotRetriedTwiceForTheSameAttempt`, `TestAFailedStoreIsNotReplannedTwiceForTheSameAttempt`.
2. `a2a.decodeStrict(raw, dst)` panics (`reflect: NumField of non-struct type`) when `dst` is a pointer to a map and `raw` is a JSON object, because `exactKeys` reflects over struct fields. Every caller passes a struct, so it is unreachable; the fleet kit's generic fuzz template uses a map destination, so the generated test was changed here to pass a struct (`transportArgs`) and to assert the accepted keys are exactly the destination's json names.
3. `http.validKey("")` is true; the idempotency middleware answers an empty header earlier as `idempotency-key-required`, so the empty key never reaches it. `FuzzValidKeyIsTheFleetKeyRule` pins that.
4. The consumers return `errPoison` (never a retryable error) for every deterministic problem when a dead-letter writer is wired, and nil without one. With never-failing use cases no input produced a retryable error, so the oracle allows no error besides `errPoison`.
5. `transportorder.Order.CancelRefused` has no ended-order guard: called on a COMPLETED or FAILED order it still sets
   `CancelRefused` (and clears `CancelRequested`). Unreachable today (the use case calls it only for an order in flight, on the
   subsystem's refusal); the model pins the current behaviour.
6. `containertrack.Track.Release("")` on a track with no reservation matches (`"" == ""`) and re-stamps `UpdatedAt`; `Requested`
   records a subsystem id on a leg that already ended. Both are harmless (no state changes besides the stamp / an id nobody
   reads) and pinned by the models as they are.

## Mutation checks

Each property was checked by breaking the code under test (37 mutants: guards dropped, limits shifted, clamps removed, events or keys changed); all were caught, and the mutants that were not (a guard that is redundant, `inFlight`'s `o.Ended()` check, because an ended order has no leg in flight) were replaced by ones that matter.

Wave 2 (the model-based tests above) was checked the same way: 25 hand mutants applied through `go test -overlay`
(`material-flow-control-handmut.py` in the wave's scratch dir), each killed by the named property at 1000 checks with a
shrunk counterexample: the admission bound off by one, a known order joining twice, the admission counter skipping, a held
container reserved, a move logged without its request, the hold event without its request id, Resolve not stamping the
update, re-closing a REQUESTED restriction whose close was never accepted, the close ledger forgetting its count, an answer of
a later episode recorded, the deadline cause read from the wrong outcome, the lift dropping its attribution, the P4-R6 port
rule on the wrong port kind, CancelForArea ignoring ASSIGNED, RestartClock touching every leg, a retry keeping the robot,
TransportFailed without the subsystem reason, a leg starting where the previous one started, the D7 conflict check skipped,
a rejection published twice, a repeated cancellation queuing a second CANCEL_LEG, a floor container accepted while inside the
AS/RS, the area fleet check, AreaByBinding ignoring the fleet, an area naming one place twice refused.

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.
