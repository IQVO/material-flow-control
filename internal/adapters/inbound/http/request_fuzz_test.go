package http

import (
	"bytes"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// FuzzValidKeyIsTheFleetKeyRule: a key is accepted exactly when it is at most 128 bytes of printable ASCII (0x21 to
// 0x7E, no space). The empty key passes validKey on purpose: the middleware answers it earlier as "required".
func FuzzValidKeyIsTheFleetKeyRule(f *testing.F) {
	for _, s := range []string{"", "k-1", "a b", "é", "\x7f", "~", "!", strings.Repeat("a", 128), strings.Repeat("a", 129)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, key string) {
		want := len(key) <= 128
		for _, r := range []byte(key) {
			want = want && r >= 0x21 && r <= 0x7e
		}
		if got := validKey(key); got != want {
			t.Fatalf("validKey(%q) = %v, want %v", key, got, want)
		}
	})
}

// FuzzRejectNULIsTheIdentifierRule: an identifier is accepted exactly when it has 1 to 128 characters and no
// control character; a refusal is an invalid-parameter error.
func FuzzRejectNULIsTheIdentifierRule(f *testing.F) {
	for _, s := range []string{"", "TOTE-1", "a\x00b", "a\nb", "é", "\u0085", strings.Repeat("é", 128), strings.Repeat("é", 129), "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		want := v != "" && utf8.RuneCountInString(v) <= 128 && !strings.ContainsFunc(v, unicode.IsControl)
		err := rejectNUL("id", v)
		if (err == nil) != want || (err != nil && !errors.Is(err, errInvalidParameter)) {
			t.Fatalf("rejectNUL(%q) = %v, want accepted = %v", v, err, want)
		}
	})
}

// FuzzTransportRequestBody: any body either is refused or decodes to a request whose due time is UTC and whose
// fields are the body's own, with Validate (the domain's rule) as the only further judge; nothing panics.
func FuzzTransportRequestBody(f *testing.F) {
	f.Add([]byte(`{"transport_request_id":"task-1.1","container_id":"TOTE-1","source":"WH1-AUTO-ASRS-ASRS1-00-00-S","destination":"ST1","purpose":"PICK","priority":"URGENT","due_by":"2026-11-20T09:00:00Z"}`))
	f.Add([]byte(`{"due_by":"2026-11-20T09:00:00+02:00"}`))
	f.Add([]byte(`{"due_by":"nope"}`))
	f.Add([]byte(`{"transport_request_id":1}`))
	f.Add([]byte(`{} {}`))
	f.Fuzz(func(t *testing.T, body []byte) {
		var b transportRequestBody
		if err := decodeJSON(httptest.NewRequest("POST", "/", bytes.NewReader(body)), &b); err != nil {
			if !errors.Is(err, errMalformedRequest) {
				t.Fatalf("decodeJSON(%q) = %v, want errMalformedRequest", body, err)
			}
			return
		}
		r, err := b.request()
		if err != nil {
			if !errors.Is(err, errInvalidParameter) {
				t.Fatalf("request() = %v, want errInvalidParameter", err)
			}
			return
		}
		if r.DueBy.Location().String() != "UTC" || r.ID != b.TransportRequestID || r.ContainerID != b.ContainerID || r.Source != b.Source ||
			r.Destination != b.Destination || string(r.Purpose) != b.Purpose || string(r.Priority) != b.Priority {
			t.Fatalf("request() = %+v from %+v", r, b)
		}
		if err := r.Validate(); err != nil && !errors.Is(err, transportrequest.ErrInvalid) {
			t.Fatalf("Validate() = %v, want a wrapped ErrInvalid", err)
		}
	})
}
