package events_test

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/events"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

func envelope(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The CloudEvents `time` of every area fact is the event's own At, in UTC (never now, never zero).
func TestTheEnvelopeTimeOfEveryAreaFactIsTheEventsOwnTimeInUTC(t *testing.T) {
	zone := time.FixedZone("BRT", -3*3600)
	at := time.Date(2026, 11, 20, 5, 0, 0, 0, zone) // 08:00:00Z
	for _, c := range areaEvents {
		out := &rows{}
		if err := events.NewSink(out, ids()).Append(context.Background(), withTime(c.ev, at)); err != nil {
			t.Fatal(err)
		}
		for _, m := range out.msgs {
			if got := envelope(t, m.Value)["time"]; got != "2026-11-20T08:00:00Z" {
				t.Errorf("%s on %s: envelope time = %v, want 2026-11-20T08:00:00Z", c.name, m.Topic, got)
			}
		}
	}
}

// Every Cause the aggregate can raise reaches the wire as its own constant; requester and reason are verbatim.
func TestEveryStallCauseAndEveryFreeTextFieldReachTheWireVerbatim(t *testing.T) {
	for _, cause := range []ar.Cause{ar.CauseClearanceStalled, ar.CauseProducerRefused, ar.CauseProducerUnreachable, ar.CauseLiftUnconfirmed} {
		out := &rows{}
		if err := events.NewSink(out, ids()).Append(context.Background(),
			ar.AreaRestrictionStalled{RestrictionID: "ar-1", Area: "A", Cause: cause, LocationCodes: []string{"L"}, At: t0}); err != nil {
			t.Fatal(err)
		}
		if got := data(t, out.msgs[0])["cause"]; got != string(cause) {
			t.Errorf("cause %q encoded as %v", cause, got)
		}
	}
	reason, who := "  Person in the Rack Face (aisle 3)  ", " Supervisor-1 "
	out := &rows{}
	if err := events.NewSink(out, ids()).Append(context.Background(),
		ar.AreaRestricted{RestrictionID: "ar-1", Area: "A", LocationCodes: []string{"L"}, Reason: reason, RequestedBy: who, At: t0},
		ar.AreaRestrictionLifted{RestrictionID: "ar-1", Area: "A", LocationCodes: []string{"L"}, LiftedBy: who, At: t0}); err != nil {
		t.Fatal(err)
	}
	if d := data(t, out.msgs[0]); d["reason"] != reason || d["requested_by"] != who {
		t.Errorf("reason/requested_by changed: %v", d)
	}
	if d := data(t, out.msgs[2]); d["lifted_by"] != who {
		t.Errorf("lifted_by changed: %v", d)
	}
}

// The published schema of each fact says what the encoder writes: required = the keys always written, properties =
// the keys it can write, and the cause enum = the aggregate's constants.
func TestTheAreaRestrictionSchemasDeclareExactlyWhatTheEncoderWrites(t *testing.T) {
	doc := loadAreaSpec(t)
	full := map[string]any{
		"AreaRestricted":         ar.AreaRestricted{RestrictionID: "r", Area: "A", LocationCodes: []string{"L"}, Reason: "x", RequestedBy: "s", At: t0},
		"AreaClearedForEntry":    ar.AreaClearedForEntry{RestrictionID: "r", Area: "A", LocationCodes: []string{"L"}, At: t0},
		"AreaEntryRevoked":       ar.AreaEntryRevoked{RestrictionID: "r", Area: "A", LocationCodes: []string{"L"}, At: t0},
		"AreaRestrictionStalled": ar.AreaRestrictionStalled{RestrictionID: "r", Area: "A", Cause: ar.CauseLiftUnconfirmed, LocationCodes: []string{"L"}, At: t0},
		"AreaRestrictionLifted":  ar.AreaRestrictionLifted{RestrictionID: "r", Area: "A", LocationCodes: []string{"L"}, At: t0},
	}
	optional := map[string][]string{"AreaRestricted": {"initiated_by"}, "AreaRestrictionLifted": {"lifted_by", "initiated_by"}}
	for name, ev := range full {
		out := &rows{}
		if err := events.NewSink(out, ids()).Append(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
		var always []string
		for k := range data(t, out.msgs[0]) {
			always = append(always, k)
		}
		d := doc.Components.Schemas[name+"Event"].AllOf[1].Properties.Data
		req := append([]string(nil), d.Required...)
		sort.Strings(req)
		sort.Strings(always)
		if !equalStrings(req, always) {
			t.Errorf("%sEvent required = %v, the encoder always writes %v", name, req, always)
		}
		var props []string
		for k := range d.Properties {
			props = append(props, k)
		}
		want := append(append([]string(nil), always...), optional[name]...)
		sort.Strings(props)
		sort.Strings(want)
		if !equalStrings(props, want) {
			t.Errorf("%sEvent properties = %v, the encoder can write %v", name, props, want)
		}
	}
	cause := doc.Components.Schemas["AreaRestrictionStalledEvent"].AllOf[1].Properties.Data.Properties["cause"].(map[string]any)["enum"].([]any)
	var enum []string
	for _, c := range cause {
		enum = append(enum, c.(string))
	}
	sort.Strings(enum)
	consts := []string{string(ar.CauseClearanceStalled), string(ar.CauseProducerRefused), string(ar.CauseProducerUnreachable), string(ar.CauseLiftUnconfirmed)}
	sort.Strings(consts)
	if !equalStrings(enum, consts) {
		t.Errorf("cause enum = %v, the aggregate's constants = %v", enum, consts)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
