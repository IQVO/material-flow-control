# ADR 0009: Area restrictions

## Status

Accepted

## Context

A person sometimes has to enter a part of the warehouse where robots work: to clear a jam, to recover a container, to
maintain a rack. amr-fleet-control can close an area of its map to its robots (its ADR on traffic area closures) and
reports when the closure is in force and when it ends. material-flow-control knows which places of its layout lie in
such an automation area, decides which transport legs may run, and is the context a supervisor talks to. Nothing yet
lets a supervisor say "keep automation out of this area", and nothing keeps this context from sending new work to a
place a person is about to enter.

## Decision

1. An area restriction is a supervisor's request to keep automation out of an automation area so a person may enter.
   It is identified by `restriction_id`, minted by the caller (at most 100 characters: the closure id sent to the
   producer is the id, a dash and the episode, and the producer refuses one over 128 characters), and there is at most one open restriction per
   automation area. Its record is kept after it is lifted, so the id never becomes new again (a retry answers the same
   restriction, as a `transport_request_id` does).
2. Status `REQUESTED -> CLEARED -> LIFTING -> LIFTED`. `CLEARED` only when the bound fleet area reported closed; the
   facts are correlated by AREA, never by closure id. `CLEARED` reverts to `REQUESTED` when the bound area is no
   longer closed (a robot inside again, or a reopening by command), published as `AreaEntryRevoked`: a person who was
   told the area is clear must be told it no longer is. `LIFTED` only after amr-fleet-control confirmed reopening;
   the lift command itself publishes nothing.
3. Flow policy from `REQUESTED` on: no transport request to or from a place of the area is accepted, refused with the
   existing reason `DESTINATION_UNREACHABLE`, never a new one. No leg to or from one is dispatched: a leg not yet
   handed to a subsystem is held (its request is deferred, no call is made) and resumes when the restriction is
   lifted. A leg the subsystem accepted and that has not picked up is asked to cancel through the same path as a WES
   cancellation (`CancelRequested` and a `CANCEL_LEG` command, so its transport ends `CANCELLED`). A leg that picked up
   runs to completion. amr-fleet-control decides nothing about containers.
4. The close and the reopen are sent by the tick, not through the command outbox: every outbox command is keyed by an
   order and a leg, and an area command has neither. The producer dedupes by closure id, and the `closure_id` of a
   close is `<restriction_id>-<close episode>` (`ar-1-1` for the first episode of `ar-1`), under a stable
   `Idempotency-Key`: `close-area-<restriction_id>-<close episode>` and `reopen-area-<restriction_id>`. A closure
   the producer saw reopened cannot be requested again under its id (it answers `400 invalid-parameter`, final), so
   every episode asks for its own closure; a retry within one episode keeps its key and its closure id, and the reopen
   names the closure id of the episode that was accepted. A crash between the decision and the call loses nothing
   (the next tick sends it) and every
   attempt is recorded on the restriction. The flow lock is never held across the HTTP call. This is the one
   deliberate exception to "no subsystem call outside the dispatcher", and these are its reasons.
5. The close episode starts at 1. Every return from `CLEARED` to `REQUESTED` (the bound area reverted, or it was
   reopened by someone else's command) starts a new episode: the close attempt is reset (accepted time, final refusal,
   last error and last outcome cleared; the count keeps counting) and the next tick sends a close under the new key,
   one the producer has never seen, so the area really closes again. A restriction is lifted once, so the reopen key
   carries no episode. A supervisor never has to lift and request again to recover from a reversion. The last call of
   the previous episode is forgotten with the rest of the attempt, so the new close is due at once and not after the
   spacing that belonged to the old key. Every recorded answer names the episode of the key its call was made under:
   an answer for another episode (the call was in flight while the area was bound and then reverted) belongs to a key
   the producer has replaced and changes nothing. The keys are built in one place, from the restriction's state.
   A reopening of the area while the restriction is `REQUESTED` and a close of it was accepted (its own, or another
   caller's closure that answered `area-already-closing`) starts a new episode in the same way, publishes nothing
   (entry was never cleared) and ends a stall of the earlier period, so the restriction can stall again; a reopening
   while no close was accepted changes nothing.
6. The producer's `area-already-closing` counts as closing (another caller's closure of the same area serves the
   person's intent). On a close, `area-not-found`, `closure-not-found` and `area-closed` are retryable refusals. On a
   reopen, `closure-not-found` means the closure is no longer the area's current one (it was reopened, or replaced):
   it counts as accepted and the restriction is treated as reopened in the same write. A final refusal stalls the
   restriction and stops the close; an unreachable producer or a retryable refusal is retried at an interval
   (`AREA_COMMAND_RETRY_SECONDS`); a `REQUESTED` restriction with no accepted close past a deadline
   (`AREA_CLOSE_DEADLINE_SECONDS`) is stalled.
7. `STALLED` is a published condition of `REQUESTED` and of `LIFTING`, raised once per period (a `REQUESTED` period,
   or a lift), with four causes: `CLEARANCE_STALLED` (the producer's clearance stalled), `PRODUCER_REFUSED` (a final
   refusal, or a retryable one that persisted past the deadline), `PRODUCER_UNREACHABLE` (no accepted close past the
   deadline) and `LIFT_UNCONFIRMED` (a restriction `LIFTING` for the deadline without a confirmed reopening). A stall
   resets when the restriction is `CLEARED` and when a lift starts. Software does not solve a stall. A stalled
   `REQUESTED` restriction is lifted by a supervisor, who requests again once the cause is fixed. A stalled `LIFTING`
   restriction is not lifted again: the reopen key is stable (a restriction is lifted once), so a second send would
   only replay the producer's answer. It ends when the area is reopened on the producer's side (its operator, or a
   repaired link): the fact arrives and the restriction is `LIFTED`. The requester of a lift is a name, like the
   requester of the restriction.
8. `SubsystemCapacityChanged` does not change: no consumer reads it today; a future consumer reads `AreaRestricted`.
9. Non-goal, in these words: none of this is a safety function. A person is protected by the robot's own
   safety-rated scanner and stop circuit. "Area cleared" means "the fleet controller holds no reservation there and
   sends no robot there".
10. Storage: one `area_restrictions` row per `restriction_id` (a JSONB snapshot), a partial unique index that keeps one
    open restriction per area, and no purge policy: the record is the tombstone of a caller-minted id and there are a
    handful per day; the facts on Kafka are the audit trail.

## Consequences

- The domain gains the `AreaRestriction` aggregate (`internal/domain/arearestriction`), with five events:
  `AreaRestricted`, `AreaClearedForEntry`, `AreaEntryRevoked`, `AreaRestrictionStalled` and `AreaRestrictionLifted`.
- Operations that wait on a person's entry see a restriction's attempts and last error on the record, and a stalled
  restriction as a fact.
- A lift the producer never confirms is not silent: it is published as a stall with cause `LIFT_UNCONFIRMED`.
- A reopen the producer answers `closure-not-found` ends a `LIFTING` restriction in one of two cases: our own close
  was answered (it saw the request, so the closure is gone), or the clock is at or past the lift request plus
  `AREA_CLOSE_DEADLINE_SECONDS`. Before that, a restriction whose close was never answered keeps being reopened at
  `AREA_COMMAND_RETRY_SECONDS`: a close that reached the producer but whose answer was lost (or is still in flight) may
  yet land, and the next reopen then answers `200`. The tick never lifts a restriction without a producer answer or
  fact. After the deadline every close that was going to be applied has been, because a call ends within
  `SUBSYSTEM_TIMEOUT_MS`, so the 404 proves the producer holds no closure of ours; the configuration therefore
  refuses to start with a deadline that is not longer than that timeout. The remaining risk is a request the producer
  holds back for longer than the deadline.
- The routes, the facts on the wire, the persistence and the agent tools are recorded by the changes that add them.
- A `MOVE` into an AS/RS is held while the input port asrs-control recommends lies in the restricted area, even when
  another input port is free: the leg keeps no port, the dispatcher asks for the recommendation again every
  `AREA_COMMAND_RETRY_SECONDS` and sends the leg once the recommended port is outside the area or the restriction is
  lifted. While asrs-control keeps recommending the restricted port the leg waits for the lift. The dispatcher does
  not choose another input port itself: the recommendation is asrs-control's.
