package outbox

import (
	"strings"

	"github.com/IQVO/material-flow-control/internal/application/errdesc"
)

// Event-derived values (CloudEvent ids, types, subjects, payload fields, decode
// and use-case errors) are external input: strip CR and LF before they reach a
// log attribute so a crafted event cannot forge a log line.

// sanitizeLog strips CR and LF from s before it is logged.
func sanitizeLog(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "")
}

// sanitizeErr is err's telemetry-safe text ("" for a nil error): errors quote
// payload and row values, so errdesc describes those.
func sanitizeErr(err error) string {
	return errdesc.Text(err)
}
