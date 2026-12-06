---
paths:
  - "internal/adapters/inbound/http/**"
  - "apis/openapi*.yaml"
  - "apis/openapi/**"
---

# REST API rules (relationship 1, the Open Host Service)

- Routes: `POST /transport-requests`, `GET /transport-requests/{transportRequestId}`,
  `POST /transport-requests/{transportRequestId}/cancellation`, `GET /container-tracks/{containerId}`,
  `POST /container-tracks/{containerId}/clarification-resolution`, `GET /stations/{stationId}`, `GET /subsystems`,
  `POST /area-restrictions`, `GET /area-restrictions` (`?open=true` only), `GET /area-restrictions/{restrictionId}`,
  `POST /area-restrictions/{restrictionId}/lifting`, `GET /healthz`, `GET /readyz`. No other route without an ADR;
  never a colon verb. A test pins the router's routes to the operations of `apis/openapi.yaml`.
- Every POST: `Idempotency-Key` (1-128), the fleet middleware with replay classes; the four 422 rejections are
  OUTCOME (KeepWrites), field errors FINAL, state-dependent refusals RETRYABLE. A problem without a class fails
  `errors_test.go`.
- Bodies snake_case; `application/problem+json` with `code` (and `reason` + `transport_request_id` on a rejection 422).
- An area restriction body names the area and its location codes only: no fleet id, fleet area id or handoff point.
- No robot, node, shuttle, aisle, rack position, storage job or leg in a relationship-1 body.
- `apis/openapi.yaml` is the contract: Spectral (`.spectral.yaml`) and the docs site's API pages read it.
