package errdesc_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/errdesc"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

type pgErr struct{}

func (pgErr) Error() string    { return `invalid input syntax: "SECRET"` }
func (pgErr) SQLState() string { return "22P02" }

func TestTextNeverQuotesValues(t *testing.T) {
	var n struct{ N int }
	var at time.Time
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{fmt.Errorf("claim: %w", pgErr{}), "database error (SQLSTATE 22P02)"},
		{&subsystem.Refusal{Status: 409, Code: "job-ended", Detail: "SECRET"}, "subsystem refused 409 job-ended"},
		{json.Unmarshal([]byte(`SECRET`), &n), "invalid JSON"},
		{json.Unmarshal([]byte(`{"N":"SECRET"}`), &n), `field "N" has the wrong JSON type, want int`},
		{json.Unmarshal([]byte(`"SECRET"`), &at), "invalid time value"},
		{errors.New("broker\r\ngone"), "brokergone"},
	} {
		if got := errdesc.Text(tc.err); got != tc.want || strings.Contains(got, "SECRET") {
			t.Errorf("Text(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
