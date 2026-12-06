package kafka

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/facts"
)

var areaTypes = map[string]string{TypeTrafficAreaClosed: "TrafficAreaClosedEvent", TypeTrafficAreaClosureReverted: "TrafficAreaClosureRevertedEvent",
	TypeTrafficAreaReopened: "TrafficAreaReopenedEvent", TypeTrafficAreaClearanceStalled: "TrafficAreaClearanceStalledEvent"}

// areaTimeKey is the name of each type's own time field.
var areaTimeKey = map[string]string{TypeTrafficAreaClosed: "closed_at", TypeTrafficAreaClosureReverted: "reverted_at",
	TypeTrafficAreaReopened: "reopened_at", TypeTrafficAreaClearanceStalled: "stalled_at"}

// areaData is a complete payload of the type: the pin's example fields.
func areaData(typ string, offset string) map[string]any {
	d := map[string]any{"fleet_id": "AMR1", "area_id": "hall-a", "closure_id": "cl-1c2d", "map_version": "v1", "handoff_point_ids": []string{"H1", "H2"},
		areaTimeKey[typ]: "2026-11-20T08:07:00" + offset}
	if typ == TypeTrafficAreaClosureReverted || typ == TypeTrafficAreaClearanceStalled {
		d["robots_inside"] = []map[string]string{{"manufacturer": "EMU", "serial_number": "R1"}, {"manufacturer": "EMU", "serial_number": "R2"}}
	}
	return d
}

var areaAt = time.Date(2026, 11, 20, 8, 7, 0, 0, time.UTC)

func wantArea(typ string) any {
	h, robots := []string{"H1", "H2"}, []string{"EMU/R1", "EMU/R2"}
	switch typ {
	case TypeTrafficAreaClosed:
		return facts.TrafficAreaClosed{FleetID: "AMR1", AreaID: "hall-a", ClosureID: "cl-1c2d", MapVersion: "v1", HandoffPointIDs: h, At: areaAt}
	case TypeTrafficAreaClosureReverted:
		return facts.TrafficAreaClosureReverted{FleetID: "AMR1", AreaID: "hall-a", ClosureID: "cl-1c2d", MapVersion: "v1", HandoffPointIDs: h, RobotsInside: robots, At: areaAt}
	case TypeTrafficAreaReopened:
		return facts.TrafficAreaReopened{FleetID: "AMR1", AreaID: "hall-a", ClosureID: "cl-1c2d", MapVersion: "v1", HandoffPointIDs: h, At: areaAt}
	}
	return facts.TrafficAreaClearanceStalled{FleetID: "AMR1", AreaID: "hall-a", ClosureID: "cl-1c2d", MapVersion: "v1", HandoffPointIDs: h, RobotsInside: robots, At: areaAt}
}

func sortedAreaTypes() []string { return slices.Sorted(maps.Keys(areaTypes)) }

func TestEveryTrafficAreaFactDecodesToItsExactValueWithTheTimeInUTC(t *testing.T) {
	for _, typ := range sortedAreaTypes() {
		for _, offset := range []string{"Z", "+00:00"} {
			r := &recorder{}
			if err := testConsumer(AmrHandlers(r)).HandleMessage(context.Background(), event("ev-1", typ, areaData(typ, offset))); err != nil {
				t.Fatalf("%s: %v", typ, err)
			}
			if r.count() != 1 || !reflect.DeepEqual(r.calls[0], wantArea(typ)) || r.ids[0] != "ev-1" {
				t.Fatalf("%s: calls %+v ids %v, want %+v", typ, r.calls, r.ids, wantArea(typ))
			}
		}
	}
}

func TestATrafficAreaTimeInAnotherOffsetIsKeptAsTheSameInstantInUTC(t *testing.T) {
	for _, typ := range sortedAreaTypes() {
		d := areaData(typ, "+02:00") // 08:07 at +02:00 is 06:07 UTC
		r := &recorder{}
		if err := testConsumer(AmrHandlers(r)).HandleMessage(context.Background(), event("ev-1", typ, d)); err != nil || r.count() != 1 {
			t.Fatalf("%s: err %v applied %d", typ, err, r.count())
		}
		want := time.Date(2026, 11, 20, 6, 7, 0, 0, time.UTC)
		var got time.Time
		switch f := r.calls[0].(type) {
		case facts.TrafficAreaClosed:
			got = f.At
		case facts.TrafficAreaClosureReverted:
			got = f.At
		case facts.TrafficAreaReopened:
			got = f.At
		case facts.TrafficAreaClearanceStalled:
			got = f.At
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: At = %#v, want %#v", typ, got, want)
		}
	}
}

func TestATrafficAreaFactMissingARequiredFieldIsPoisonNamingIt(t *testing.T) {
	for _, typ := range sortedAreaTypes() {
		for _, f := range []string{"fleet_id", "area_id", "closure_id", "map_version", areaTimeKey[typ]} {
			d := areaData(typ, "Z")
			delete(d, f)
			r := &recorder{}
			err := testConsumer(AmrHandlers(r)).HandleMessage(context.Background(), event("ev-1", typ, d))
			want := "malformed event payload: missing " + f
			if !errors.Is(err, errPoison) || !errors.Is(err, errBadPayload) || r.count() != 0 || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s without %s: err = %v applied %d", typ, f, err, r.count())
			}
		}
	}
}

func TestATrafficAreaFactWithAnEmptyRequiredStringIsPoison(t *testing.T) {
	for _, typ := range sortedAreaTypes() {
		for _, f := range []string{"fleet_id", "area_id", "closure_id", "map_version"} {
			d := areaData(typ, "Z")
			d[f] = ""
			assertPoison(t, AmrHandlers, event("ev-1", typ, d), typ+" with empty "+f)
		}
	}
}

func TestATrafficAreaFactWithoutItsArraysIsStillApplied(t *testing.T) {
	for _, typ := range sortedAreaTypes() {
		d := areaData(typ, "Z")
		delete(d, "robots_inside")
		delete(d, "handoff_point_ids")
		r := &recorder{}
		if err := testConsumer(AmrHandlers(r)).HandleMessage(context.Background(), event("ev-1", typ, d)); err != nil || r.count() != 1 {
			t.Fatalf("%s: err %v applied %d", typ, err, r.count())
		}
		b, _ := json.Marshal(r.calls[0])
		var got map[string]any
		_ = json.Unmarshal(b, &got)
		for _, k := range []string{"HandoffPointIDs", "RobotsInside"} {
			if v, ok := got[k]; ok && v != nil {
				t.Fatalf("%s: %s = %v, want empty", typ, k, v)
			}
		}
	}
}

func TestATrafficAreaFactWithEmptyArraysDecodesEmptyAndNeverFails(t *testing.T) {
	for _, typ := range sortedAreaTypes() {
		d := areaData(typ, "Z")
		d["handoff_point_ids"] = []string{}
		if _, ok := d["robots_inside"]; ok {
			d["robots_inside"] = []map[string]string{}
		}
		r := &recorder{}
		if err := testConsumer(AmrHandlers(r)).HandleMessage(context.Background(), event("ev-1", typ, d)); err != nil || r.count() != 1 {
			t.Fatalf("%s: err %v applied %d", typ, err, r.count())
		}
	}
}

func TestATrafficAreaRobotListIsReadForTheLogsAndNeverRequired(t *testing.T) {
	for _, typ := range []string{TypeTrafficAreaClosureReverted, TypeTrafficAreaClearanceStalled} {
		d := areaData(typ, "Z")
		d["robots_inside"] = []map[string]string{{"manufacturer": "EMU", "serial_number": "R9"}, {"manufacturer": "EMU"}}
		r := &recorder{}
		if err := testConsumer(AmrHandlers(r)).HandleMessage(context.Background(), event("ev-1", typ, d)); err != nil || r.count() != 1 {
			t.Fatalf("%s: err %v applied %d", typ, err, r.count())
		}
		var got []string
		switch f := r.calls[0].(type) {
		case facts.TrafficAreaClosureReverted:
			got = f.RobotsInside
		case facts.TrafficAreaClearanceStalled:
			got = f.RobotsInside
		}
		if !reflect.DeepEqual(got, []string{"EMU/R9", "EMU/"}) {
			t.Fatalf("%s: robots %v", typ, got)
		}
	}
}

func TestATrafficAreaFactThatIsNotACloudEventIsSkippedWithAWarning(t *testing.T) {
	for _, typ := range sortedAreaTypes() {
		r := &recorder{}
		c, logs := testConsumerLogging(AmrHandlers(r))
		raw, _ := json.Marshal(map[string]any{"type": typ, "data": areaData(typ, "Z")})
		if err := c.HandleMessage(context.Background(), raw); err != nil || r.count() != 0 {
			t.Fatalf("%s: err %v applied %d", typ, err, r.count())
		}
		if got := logs.String(); !strings.Contains(got, "level=WARN") {
			t.Fatalf("%s: log %q has no WARN", typ, got)
		}
	}
}

// testConsumerLogging is testConsumer with a logger whose output the test reads.
func testConsumerLogging(handlers map[string]HandlerFunc) (*Consumer, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	c := testConsumer(handlers)
	c.Logger = slog.New(slog.NewTextHandler(buf, nil))
	return c, buf
}

// The pin requires the two arrays; this reader does not (it applies none of their items), and requires every other
// field the pin requires.
func TestEveryFieldThePinnedTrafficAreaSchemasRequireIsRequiredExceptTheArrays(t *testing.T) {
	doc := amrPin(t)
	checked, tolerated := 0, 0
	for _, p := range examples(doc) {
		typ, _ := p["type"].(string)
		schema, ok := areaTypes[typ]
		if !ok {
			continue
		}
		for _, f := range requiredData(t, doc, schema) {
			if f == "handoff_point_ids" || f == "robots_inside" {
				r := &recorder{}
				if err := testConsumer(AmrHandlers(r)).HandleMessage(context.Background(), withoutField(t, p, f)); err != nil || r.count() != 1 {
					t.Fatalf("%s without %s: err %v applied %d", typ, f, err, r.count())
				}
				tolerated++
				continue
			}
			assertPoison(t, AmrHandlers, withoutField(t, p, f), typ+" without "+f)
			checked++
		}
	}
	if checked != 20 || tolerated != 6 {
		t.Fatalf("checked %d required fields and %d arrays, want 20 and 6", checked, tolerated)
	}
}
