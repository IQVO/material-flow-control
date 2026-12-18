# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzParseLayout` | `internal/config` | FuzzParseLayout: any bytes either parse to a layout or are refused, never a panic; an accepted layout is internally consistent: every AS/RS, station and port the accessors list resolves to a place, the stations are listed in ascen |
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted document is one JSON value (trailing data, including a stray closing bracket, is never accepted), or empty (documented: an absent docume |
| `FuzzParseSkillRequest` | `internal/adapters/inbound/a2a` | FuzzParseSkillRequest: any text part either becomes a request that names a skill or a 400 malformed-skill-request problem; never a panic, never a request without a skill. |
| `FuzzSkillArguments` | `internal/adapters/inbound/a2a` | FuzzSkillArguments: whatever the arguments document, a skill answers either data (valid JSON and a summary) or a 400 problem (404 for an id the reads do not know); never the 500 internal-error fallback, never a panic. |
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
| `TestStationQueueModelProp` | `internal/domain/stationqueue` | TestStationQueueModelProp: Join, Admit, Leave, Drop and SetBufferLimit in any order keep the queue equal to a model: a slot is granted only while occupants are below the limit (a lowered limit never evicts), the best waiting entri |
| `TestContainerTrackModelProp` | `internal/domain/containertrack` | TestContainerTrackModelProp: a container has at most one active order, a held container accepts no new transport (but takes the internal clarification move), releasing another order's reservation changes nothing, the first hold is |
| `TestTransportOrderModelProp` | `internal/domain/transportorder` | TestTransportOrderModelProp: a random sequence of the aggregate's commands (facts on known and unknown legs, retries, re-plans, cancellation, completion, failure) behaves as the model predicts, and after every step the order keeps |
| `TestValidateMatchesTheContractProp` | `internal/domain/transportrequest` | TestValidateMatchesTheContractProp: a request is valid exactly when the relationship-1 contract says so (ids of 1 to 128 characters without control characters, a container id matching ^[A-Za-z0-9._-]{1,64}$, a known purpose and pr |
| `TestFingerprintIsTheContentOfARequestProp` | `internal/domain/transportrequest` | TestFingerprintIsTheContentOfARequestProp: for valid requests the fingerprint ignores the id, the time zone and sub-microsecond time (what Postgres keeps), and differs whenever any other content differs; Normalized is idempotent a |
| `TestPriorityRankServesUrgentFirstProp` | `internal/domain/transportrequest` | TestPriorityRankServesUrgentFirstProp: URGENT ranks strictly before every other priority. |
| `TestAsrsSnapshotMathProp` | `internal/domain/capacity` | TestAsrsSnapshotMathProp: whatever counts asrs-control sends, the snapshot has no negative count, capacity per hour is units available times the per-unit rate, and the status is UNAVAILABLE without an available unit, DEGRADED with |
| `TestFleetSnapshotMathProp` | `internal/domain/capacity` | TestFleetSnapshotMathProp: the fleet is UNAVAILABLE exactly when no robot is online (whatever is available), DEGRADED with fewer robots available than exist, else AVAILABLE; open work is queued plus active legs, each clamped. |
| `TestStationSnapshotMathProp` | `internal/domain/capacity` | TestStationSnapshotMathProp: a station is DEGRADED exactly while arrivals wait upstream; free slots never go below 0 (a lowered limit with more occupants than slots reads 0 free); open work is occupants plus waiting. |
| `TestChangedPublishesExactlyWhenAPublishedFieldChangedProp` | `internal/domain/capacity` | TestChangedPublishesExactlyWhenAPublishedFieldChangedProp: the first snapshot is always published; a later one only when a published field differs (the measurement time alone never republishes); SameFacts is an equivalence that ig |
| `TestRequestValidationProp` | `internal/domain/arearestriction` | TestRequestValidationProp: Request accepts exactly the arguments the contract allows (an id of at most 100 runes, an area and a requester of at most 128 runes without control characters, a reason of at most 200 runes, a bound flee |
| `TestAreaRestrictionLifecycleProp` | `internal/domain/arearestriction` | TestAreaRestrictionLifecycleProp: any order of the producer's facts and the supervisor's lift moves a restriction only along REQUESTED -> CLEARED -> LIFTING -> LIFTED (CLEARED reverts to REQUESTED), raising each event once and onl |
| `TestPlanShapesEveryRouteProp` | `internal/domain/routing` | TestPlanShapesEveryRouteProp: for any two places of the floor the route is the one ADR 0002 prescribes. Nothing moves between one place and itself; nothing is routed TO a port (the leg chooses its input port when dispatched); an A |

## Not covered, and why

- `layout` (beyond `FuzzParseLayout`'s consistency check) and the use cases (`internal/application/usecases`): example, BDD and integration tests only; they are the next targets (a use-case model over the in-memory adapters would be the natural one).
- The subsystem dispatcher, outbox relay and tick: need clocks and fake subsystem servers; integration tests cover them.
- Postgres-backed behaviour and the real consumer run loop: integration tests (testcontainers, `make integration`).
- The MCP read tools and A2A read skills share their decoders with the covered ones; only the A2A skills and the two L3 MCP tools are fuzzed.

## Findings

- None. The targets above ran clean in the first fuzz sessions. The `dec.More()` bug the fleet kit fixes elsewhere is already fixed in this repo (`decodeJSON` and `handleResolve` use `atEOF`, `decodeStrict` uses `dec.Token()`), so `kit.py` changed no production code here and this PR has no production-code change.

## Observations (for the owner; no behaviour changed here)

1. `transportorder.Order.RetryLeg(ref)` and `Replan(ref, ...)` do not guard against being called twice for the same failed attempt: a second `RetryLeg("to-1.1.1")` adds a second leg with the same ref `to-1.1.2` (two PENDING legs, duplicate subsystem reference and idempotency-key base), and a second `Replan` appends a second set of legs. Not reachable today: `usecases/amr_facts.go` and `asrs_facts.go` call them once, right after `LegFailed`, under the flow lock. The model test therefore only retries the latest attempt and re-plans a failed STORE once; a domain guard (`ErrNotRetryable` when a later attempt of the seq exists) would let the model drop that restriction.
2. `a2a.decodeStrict(raw, dst)` panics (`reflect: NumField of non-struct type`) when `dst` is a pointer to a map and `raw` is a JSON object, because `exactKeys` reflects over struct fields. Every caller passes a struct, so it is unreachable; the fleet kit's generic fuzz template uses a map destination, so the generated test was changed here to pass a struct (`transportArgs`) and to assert the accepted keys are exactly the destination's json names.
3. `http.validKey("")` is true; the idempotency middleware answers an empty header earlier as `idempotency-key-required`, so the empty key never reaches it. `FuzzValidKeyIsTheFleetKeyRule` pins that.
4. The consumers return `errPoison` (never a retryable error) for every deterministic problem when a dead-letter writer is wired, and nil without one. With never-failing use cases no input produced a retryable error, so the oracle allows no error besides `errPoison`.

## Mutation checks

Each property was checked by breaking the code under test (37 mutants: guards dropped, limits shifted, clamps removed, events or keys changed); all were caught, and the mutants that were not (a guard that is redundant, `inFlight`'s `o.Ended()` check, because an ended order has no leg in flight) were replaced by ones that matter.
