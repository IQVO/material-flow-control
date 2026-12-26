// Package errdesc renders an error for telemetry: logs and spans. Error texts of
// Postgres, the decoders and the subsystem controllers quote the values they
// choked on (payload fields, row values, upstream response bodies), so those are
// described by their kind only. Callers, clients and dead-letter headers keep
// their own error.
package errdesc

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

// Text is err's telemetry-safe, single-line text ("" for a nil error).
func Text(err error) string {
	var (
		pg      interface{ SQLState() string }
		refusal *subsystem.Refusal
		syntax  *json.SyntaxError
		typed   *json.UnmarshalTypeError
		parsed  *time.ParseError
	)
	switch {
	case err == nil:
		return ""
	case errors.As(err, &pg):
		return "database error (SQLSTATE " + pg.SQLState() + ")"
	case errors.As(err, &refusal):
		return fmt.Sprintf("subsystem refused %d %s", refusal.Status, oneLine(refusal.Code))
	case errors.As(err, &syntax):
		return "invalid JSON"
	case errors.As(err, &typed):
		return fmt.Sprintf("field %q has the wrong JSON type, want %s", typed.Field, typed.Type)
	case errors.As(err, &parsed):
		return "invalid time value"
	}
	return oneLine(scrub(err.Error(), err))
}

func oneLine(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "")
}
