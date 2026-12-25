# ADR 0013: Observability standard v2

## Status

Accepted (2026-12-25). Refines [ADR 0007](0007-observability-and-the-read-only-agentic-surfaces.md); changes no
business behaviour, API or event contract.

## Context

The fleet observability standard v2 closes gaps ADR 0007 left: pool queries were not traced, decode and database
errors could carry payload and row values into logs, spans and dead-letter headers, `/readyz` was traced and logged,
and dead letters and SDK-refused MCP calls had no span.

## Decision

- Every pgxpool is opened through `adapters/outbound/pgtrace`: otelpgx spans and pool statistics, with error text
  reduced to the SQLSTATE. Query argument values are never recorded.
- `application/errdesc` renders an error for logs and spans: database, decode and subsystem-refusal errors by kind
  and code only. REST, MCP and A2A callers see what they saw before.
- A payload that does not decode is described by field and type; an enum refusal no longer quotes the value. This
  also shortens `x-dlq-error` for those messages.
- `/healthz` and `/readyz` produce no spans, RED metrics or request logs.
- A dead letter is one producer span under the failed consume span, whose context replaces the source
  `traceparent`; the consume loop's failure logs carry that span's trace id.
- Each MCP tool call and A2A skill message has exactly one span, refused ones included. Span errors carry the code
  (and the problem title), never caller-chosen text.

## Consequences

A database or subsystem failure's full text is no longer in the logs: use the SQLSTATE or problem code, and the
outbox `last_error` column or the command's stored error for the detail.
