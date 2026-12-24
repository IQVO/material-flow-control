package transportrequest_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"pgregory.net/rapid"

	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

var trpContainer = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func trpID() *rapid.Generator[string] {
	return rapid.OneOf(rapid.StringMatching(`[A-Za-z0-9._ -]{1,12}`), rapid.String(),
		rapid.SampledFrom([]string{"", strings.Repeat("a", 128), strings.Repeat("a", 129), strings.Repeat("é", 128), strings.Repeat("é", 129), "a\x00b", "a\tb", " ", "x\u0085"}))
}

func trpContainerID() *rapid.Generator[string] {
	return rapid.OneOf(rapid.StringMatching(`[A-Za-z0-9._-]{1,70}`), rapid.String(),
		rapid.SampledFrom([]string{"", strings.Repeat("a", 64), strings.Repeat("a", 65), "TOTE 1", "TOTE/1", "é", "TOTE-1\n"}))
}

// trpField is mostly a valid value and, one draw in eight, anything at all: most requests are then valid or broken
// in exactly one field, so every rule of Validate is the one deciding often enough.
func trpField(t *rapid.T, label string, valid, anything *rapid.Generator[string]) string {
	if rapid.IntRange(0, 7).Draw(t, label+" quality") == 0 {
		return anything.Draw(t, label)
	}
	return valid.Draw(t, label)
}

func trpRequest() *rapid.Generator[tr.Request] {
	return rapid.Custom(func(t *rapid.T) tr.Request {
		validID := rapid.StringMatching(`[A-Za-z0-9._-]{1,20}`)
		r := tr.Request{ID: trpField(t, "id", validID, trpID()), ContainerID: trpField(t, "container", validID, trpContainerID()),
			Source: trpField(t, "source", validID, trpID()), Destination: trpField(t, "destination", validID, trpID()),
			Purpose:  tr.Purpose(trpField(t, "purpose", rapid.SampledFrom([]string{"PICK", "PUTAWAY", "REPLENISH", "OUTBOUND", "RETURN"}), rapid.SampledFrom([]string{"pick", "", "MOVE", "PICK "}))),
			Priority: tr.Priority(trpField(t, "priority", rapid.SampledFrom([]string{"NORMAL", "URGENT"}), rapid.SampledFrom([]string{"", "urgent", "HIGH"})))}
		if rapid.IntRange(0, 7).Draw(t, "due quality") != 0 {
			r.DueBy = t0.Add(time.Duration(rapid.Int64Range(-1e6, 1e9).Draw(t, "dueNanos")))
		}
		return r
	})
}

func trpValidID(v string) bool {
	return v != "" && utf8.RuneCountInString(v) <= 128 && !strings.ContainsFunc(v, unicode.IsControl)
}

// TestValidateMatchesTheContractProp: a request is valid exactly when the relationship-1 contract says so (ids of 1
// to 128 characters without control characters, a container id matching ^[A-Za-z0-9._-]{1,64}$, a known purpose
// and priority, a due time), and every refusal wraps ErrInvalid.
func TestValidateMatchesTheContractProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		r := trpRequest().Draw(t, "request")
		want := trpValidID(r.ID) && trpValidID(r.Source) && trpValidID(r.Destination) && trpContainer.MatchString(r.ContainerID) &&
			slices.Contains([]tr.Purpose{"PICK", "PUTAWAY", "REPLENISH", "OUTBOUND", "RETURN"}, r.Purpose) &&
			(r.Priority == tr.PriorityNormal || r.Priority == tr.PriorityUrgent) && !r.DueBy.IsZero()
		err := r.Validate()
		if (err == nil) != want || (err != nil && !errors.Is(err, tr.ErrInvalid)) {
			t.Fatalf("Validate(%+v) = %v, want valid = %v", r, err, want)
		}
	})
}

func trpValidRequest() *rapid.Generator[tr.Request] {
	return rapid.Custom(func(t *rapid.T) tr.Request {
		id := rapid.StringMatching(`[A-Za-z0-9._-]{1,12}`)
		return tr.Request{ID: id.Draw(t, "id"), ContainerID: rapid.StringMatching(`[A-Za-z0-9._-]{1,12}`).Draw(t, "container"),
			Source: id.Draw(t, "source"), Destination: id.Draw(t, "destination"),
			Purpose:  rapid.SampledFrom([]tr.Purpose{tr.PurposePick, tr.PurposePutaway, tr.PurposeOutbound}).Draw(t, "purpose"),
			Priority: rapid.SampledFrom([]tr.Priority{tr.PriorityNormal, tr.PriorityUrgent}).Draw(t, "priority"),
			DueBy:    t0.Add(time.Duration(rapid.Int64Range(0, 5000).Draw(t, "dueNanos"))).In(time.FixedZone("x", rapid.IntRange(-7, 7).Draw(t, "zone")*3600))}
	})
}

// trpDerive is a request with the same content as a (another id, the instant in UTC, maybe nanoseconds more than
// the microsecond precision of the store), then with at most one content field replaced.
func trpDerive(t *rapid.T, a tr.Request) (tr.Request, tr.Request) {
	b := a
	b.ID = "another-id" // the id is not content
	b.DueBy = a.DueBy.UTC()
	if rapid.Bool().Draw(t, "subMicro") {
		a.DueBy = a.DueBy.Truncate(time.Microsecond)
		b.DueBy = a.DueBy.Add(time.Duration(rapid.IntRange(0, 999).Draw(t, "nanos")))
	}
	other := trpValidRequest().Draw(t, "other")
	switch rapid.IntRange(0, 6).Draw(t, "changed field") {
	case 0:
		b.ContainerID = other.ContainerID
	case 1:
		b.Source = other.Source
	case 2:
		b.Destination = other.Destination
	case 3:
		b.Purpose = other.Purpose
	case 4:
		b.Priority = other.Priority
	case 5:
		b.DueBy = other.DueBy
	}
	return a, b
}

func trpSameContent(a, b tr.Request) bool {
	return a.ContainerID == b.ContainerID && a.Source == b.Source && a.Destination == b.Destination && a.Purpose == b.Purpose &&
		a.Priority == b.Priority && a.DueBy.UTC().Truncate(time.Microsecond).Equal(b.DueBy.UTC().Truncate(time.Microsecond))
}

// TestFingerprintIsTheContentOfARequestProp: for valid requests the fingerprint ignores the id, the time zone and
// sub-microsecond time (what Postgres keeps), and differs whenever any other content differs; Normalized is
// idempotent and returns UTC at microsecond precision; Record.SameRequest follows the fingerprint.
func TestFingerprintIsTheContentOfARequestProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a, b := trpDerive(t, trpValidRequest().Draw(t, "a"))
		sameContent := trpSameContent(a, b)
		if got := a.Fingerprint() == b.Fingerprint(); got != sameContent {
			t.Fatalf("Fingerprint equal = %v for %+v and %+v, content equal = %v", got, a, b, sameContent)
		}
		if got := tr.Accept(a, "to-1", t0).SameRequest(b); got != sameContent {
			t.Fatalf("SameRequest = %v, want %v", got, sameContent)
		}
		n := a.Normalized()
		if n.Normalized() != n || n.DueBy.Location() != time.UTC || n.DueBy.Nanosecond()%1000 != 0 || !n.DueBy.Equal(a.DueBy.Truncate(time.Microsecond)) {
			t.Fatalf("Normalized(%+v) = %+v", a, n)
		}
	})
}

// TestPriorityRankServesUrgentFirstProp: URGENT ranks strictly before every other priority.
func TestPriorityRankServesUrgentFirstProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p := rapid.SampledFrom([]tr.Priority{tr.PriorityNormal, tr.PriorityUrgent, "", "urgent"}).Draw(t, "priority")
		if (p.Rank() < tr.PriorityNormal.Rank()) != (p == tr.PriorityUrgent) || tr.PriorityUrgent.Rank() != 0 {
			t.Fatalf("Rank(%q) = %d against NORMAL %d", p, p.Rank(), tr.PriorityNormal.Rank())
		}
	})
}
