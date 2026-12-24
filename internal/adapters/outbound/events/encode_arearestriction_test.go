package events_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/events"
	"github.com/IQVO/material-flow-control/internal/application/outbox"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

const arType = "com.warehouse.wes.material-flow-control.arearestriction."

var areaEvents = []struct {
	name string
	ev   any
	at   string
}{
	{"AreaRestricted", ar.AreaRestricted{RestrictionID: "ar-1", Area: "RACK_FACE", At: t0}, "restricted_at"},
	{"AreaClearedForEntry", ar.AreaClearedForEntry{RestrictionID: "ar-1", Area: "RACK_FACE", At: t0}, "cleared_at"},
	{"AreaEntryRevoked", ar.AreaEntryRevoked{RestrictionID: "ar-1", Area: "RACK_FACE", At: t0}, "revoked_at"},
	{"AreaRestrictionStalled", ar.AreaRestrictionStalled{RestrictionID: "ar-1", Area: "RACK_FACE", Cause: ar.CauseProducerUnreachable, At: t0}, "stalled_at"},
	{"AreaRestrictionLifted", ar.AreaRestrictionLifted{RestrictionID: "ar-1", Area: "RACK_FACE", At: t0}, "lifted_at"},
}

// Every area restriction fact is written twice (events and analytics) under one id, keyed by the area's name,
// stamped with the event's own time in UTC, and an empty location list is [] never null.
func TestTheAreaRestrictionFactsAreWrittenOnBothTopicsKeyedByTheAreaName(t *testing.T) {
	zone := time.FixedZone("BRT", -3*3600)
	for _, c := range areaEvents {
		out := &rows{}
		if err := events.NewSink(out, ids()).Append(context.Background(), withTime(c.ev, t0.In(zone))); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(out.msgs) != 2 || out.msgs[0].Topic != events.TopicEvents || out.msgs[1].Topic != events.TopicAnalytics ||
			out.msgs[0].EventID == "" || out.msgs[0].EventID != out.msgs[1].EventID {
			t.Fatalf("%s: rows = %+v", c.name, out.msgs)
		}
		for _, m := range out.msgs {
			checkAreaRow(t, c.name, c.at, m)
		}
	}
}

func checkAreaRow(t *testing.T, name, atKey string, m outbox.Message) {
	t.Helper()
	d := data(t, m)
	if m.EventType != arType+name || m.Subject != "RACK_FACE" || string(m.Key) != "RACK_FACE" {
		t.Fatalf("%s: type %s subject %s key %s", name, m.EventType, m.Subject, m.Key)
	}
	if d["restriction_id"] != "ar-1" || d["area"] != "RACK_FACE" || d[atKey] != "2026-11-20T08:00:00Z" {
		t.Fatalf("%s: data = %v", name, d)
	}
	if codes, ok := d["location_codes"].([]any); !ok || len(codes) != 0 {
		t.Fatalf("%s: location_codes = %#v, want []", name, d["location_codes"])
	}
}

func withTime(ev any, at time.Time) any {
	switch e := ev.(type) {
	case ar.AreaRestricted:
		e.At = at
		return e
	case ar.AreaClearedForEntry:
		e.At = at
		return e
	case ar.AreaEntryRevoked:
		e.At = at
		return e
	case ar.AreaRestrictionStalled:
		e.At = at
		return e
	case ar.AreaRestrictionLifted:
		e.At = at
		return e
	}
	return ev
}

func TestTheOptionalAttributionAndRequesterAreAbsentWhenNotGiven(t *testing.T) {
	out := &rows{}
	err := events.NewSink(out, ids()).Append(context.Background(),
		ar.AreaRestricted{RestrictionID: "ar-1", Area: "A", Reason: "r", RequestedBy: "s", At: t0},
		ar.AreaRestrictionLifted{RestrictionID: "ar-1", Area: "A", At: t0})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range out.msgs {
		d := data(t, m)
		for _, k := range []string{"initiated_by", "lifted_by"} {
			if _, there := d[k]; there {
				t.Fatalf("%s carries %s: %v", m.EventType, k, d)
			}
		}
	}
}

func TestThePartialAttributionEncodesOnlyTheFieldsItHas(t *testing.T) {
	out := &rows{}
	via := &ar.InitiatedBy{Via: "a2a", AgentID: "agent-1"}
	if err := events.NewSink(out, ids()).Append(context.Background(),
		ar.AreaRestricted{RestrictionID: "ar-1", Area: "A", InitiatedBy: via, At: t0}); err != nil {
		t.Fatal(err)
	}
	got := data(t, out.msgs[0])["initiated_by"].(map[string]any)
	if len(got) != 2 || got["via"] != "a2a" || got["agent_id"] != "agent-1" {
		t.Fatalf("initiated_by = %v", got)
	}
}

// The default branch still refuses what it does not know, with the same text, and writes nothing.
func TestAnAreaFactNextToAnUnknownTypeWritesNothing(t *testing.T) {
	out := &rows{}
	err := events.NewSink(out, ids()).Append(context.Background(), ar.AreaRestricted{RestrictionID: "ar-1", Area: "A", At: t0}, struct{ X int }{1})
	if err == nil || !strings.Contains(err.Error(), "events: no CloudEvents encoder for struct") || len(out.msgs) != 0 {
		t.Fatalf("err = %v, rows %d", err, len(out.msgs))
	}
}
