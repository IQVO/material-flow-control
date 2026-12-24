package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/facts"
)

// fuzzedEventTypes are the 14 CloudEvents types the two consumers dispatch on, plus one they must ignore. The
// fuzzer picks one by index so a mutated payload reaches every decode path, not just the "unknown type" return.
var fuzzedEventTypes = []string{
	TypeContainerStored, TypeContainerPresented, TypeStorageJobFailed, TypeEquipmentStateChanged, TypeAsrsCapacityChanged,
	TypeLegAssigned, TypeContainerPickedUp, TypeLegCompleted, TypeLegFailed, TypeFleetCapacityChanged,
	TypeTrafficAreaClosed, TypeTrafficAreaClosureReverted, TypeTrafficAreaReopened, TypeTrafficAreaClearanceStalled,
	"com.warehouse.wes.somebody-else.thing.Unrelated",
}

// fuzzedConsumers are the two consumers over one never-failing Facts double (the package's recorder with
// failures = 0), each with the dead-letter writer wired (a poison message surfaces as errPoison) and without it (a
// poison message is logged and skipped).
func fuzzedConsumers(r *recorder) []*Consumer {
	mk := func(name string, h map[string]HandlerFunc, withDLQ bool) *Consumer {
		c := &Consumer{Name: name, Topic: "t", Handlers: h, Logger: quiet()}
		if withDLQ {
			c.DLQ = &dlq{}
		}
		return c
	}
	return []*Consumer{
		mk("asrs", AsrsHandlers(r), true), mk("asrs-nodlq", AsrsHandlers(r), false),
		mk("amr", AmrHandlers(r), true), mk("amr-nodlq", AmrHandlers(r), false),
	}
}

// fuzzCloudEvent is a valid CloudEvents 1.0 structured-mode envelope around data (a JSON document, or a string when
// data is not JSON).
func fuzzCloudEvent(id, typ string, data []byte) []byte {
	env := map[string]any{"specversion": "1.0", "id": id, "source": "/fuzz", "type": typ,
		"time": "2026-11-20T08:00:00Z", "datacontenttype": "application/json"}
	if json.Valid(data) {
		env["data"] = json.RawMessage(data)
	} else {
		env["data"] = string(data)
	}
	b, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	return b
}

// checkOutcome is the consumer contract with never-failing use cases: no outcome is retryable. A message is
// either skipped or applied exactly once (nil), or it is poison (errPoison, only with a dead-letter writer) and
// then NOTHING was applied; a consumer without a writer never returns an error at all.
func checkOutcome(t *testing.T, c *Consumer, r *recorder, before int, err error, what string, input []byte) {
	t.Helper()
	applied := r.count() - before
	switch {
	case err == nil && applied > 1, errors.Is(err, errPoison) && applied != 0:
		t.Fatalf("%s consumer applied %d facts (err %v) for %s %q", c.Name, applied, err, what, input)
	case err != nil && (c.DLQ == nil || !errors.Is(err, errPoison)):
		t.Fatalf("%s consumer returned %v for a never-failing use case (%s %q)", c.Name, err, what, input)
	}
}

// FuzzConsumersHandleEventData: a well-formed CloudEvent envelope around ANY data payload never panics a consumer;
// the outcome is nil or a classified poison message (errPoison), never a retryable error; an applied fact carries
// every field the pinned contract requires.
func FuzzConsumersHandleEventData(f *testing.F) {
	f.Add(uint8(0), "ev-1", []byte(`{"storage_job_id":"j1","asrs_id":"ASRS1","container_id":"TOTE-1","port_id":"IN1","stored_at":"2026-11-20T08:00:00Z"}`))
	f.Add(uint8(1), "ev-2", []byte(`{"storage_job_id":"j1","asrs_id":"ASRS1","container_id":"TOTE-1","port_id":"OUT1","scan_result":"MISMATCH","scanned_container_id":"X","presented_at":"2026-11-20T08:00:00Z"}`))
	f.Add(uint8(5), "ev-3", []byte(`{"leg_id":"l1","fleet_id":"AMR1","container_id":"TOTE-1","from_handoff_point_id":"A","to_handoff_point_id":"B","map_version":"v1","assigned_at":"2026-11-20T08:00:00Z","robot":{"manufacturer":"EMU","serial_number":"R1"}}`))
	f.Add(uint8(8), "ev-4", []byte(`{"leg_id":"l1","fleet_id":"AMR1","container_id":"T","from_handoff_point_id":"A","to_handoff_point_id":"B","reason":"ROBOT_FAULT","container_on_robot":true,"failed_at":"2026-11-20T08:00:00Z"}`))
	f.Add(uint8(9), "ev-5", []byte(`{"fleet_id":"AMR1","robots_total":-1,"robots_online":0,"robots_available":0,"robots_charging":0,"robots_held":0,"legs_queued":0,"legs_active":0,"changed_at":"2026-11-20T08:00:00Z"}`))
	f.Add(uint8(10), "ev-6", []byte(`{"fleet_id":"AMR1","area_id":"A","closure_id":"c","map_version":"v","closed_at":"2026-11-20T08:00:00Z"}`))
	f.Add(uint8(3), "ev-7", []byte(`null`))
	f.Add(uint8(6), "ev-8", []byte(`[]`))
	f.Add(uint8(11), "", []byte(`{"robots_inside":[{}]}`))
	r := &recorder{}
	consumers := fuzzedConsumers(r)
	f.Fuzz(func(t *testing.T, typeIdx uint8, id string, data []byte) {
		typ := fuzzedEventTypes[int(typeIdx)%len(fuzzedEventTypes)]
		raw := fuzzCloudEvent(id, typ, data)
		if raw == nil {
			t.Skip()
		}
		for _, c := range consumers {
			before := r.count()
			err := c.HandleMessage(context.Background(), raw)
			checkOutcome(t, c, r, before, err, "data", data)
			for _, fact := range r.calls[before:] {
				if !factComplete(fact) {
					t.Fatalf("%s consumer applied an incomplete fact %+v for data %q", c.Name, fact, data)
				}
			}
		}
	})
}

// FuzzConsumersHandleRawMessage: any bytes at all on the topic never panic a consumer; they are skipped, applied or
// classified poison, never a retryable error.
func FuzzConsumersHandleRawMessage(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(`{"specversion":"1.0","id":"1","source":"/s","type":"` + TypeLegCompleted + `"}`))
	f.Add([]byte(`{"specversion":"0.3","id":"1","source":"/s","type":"` + TypeContainerStored + `","data":{}}`))
	f.Add([]byte{0x00, 0xff, '{'})
	r := &recorder{}
	consumers := fuzzedConsumers(r)
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, c := range consumers {
			before := r.count()
			err := c.HandleMessage(context.Background(), raw)
			checkOutcome(t, c, r, before, err, "raw", raw)
		}
	})
}

// factComplete restates the pinned contracts' required fields (contracts/*.asyncapi.yaml): an applied fact names
// its ids and carries the fact's own time, and the enums hold. Counts are not checked here (an absent one is poison,
// a negative one is clamped later, D17).
func factComplete(fact any) bool {
	at, ids, known := asrsFactIDs(fact)
	if !known {
		at, ids, known = amrFactIDs(fact)
	}
	return known && !at.IsZero() && !slices.Contains(ids, "") && factEnumsHold(fact)
}

func asrsFactIDs(fact any) (time.Time, []string, bool) {
	switch f := fact.(type) {
	case facts.ContainerStored:
		return f.At, []string{f.JobID, f.AsrsID, f.ContainerID, f.PortID}, true
	case facts.ContainerPresented:
		return f.At, []string{f.JobID, f.AsrsID, f.ContainerID, f.PortID}, true
	case facts.StorageJobFailed:
		return f.At, []string{f.JobID, f.AsrsID, f.ContainerID, f.PortID, f.Reason}, true
	case facts.EquipmentState:
		return f.At, []string{f.AsrsID, f.UnitID}, true
	case facts.AsrsCapacity:
		return f.At, []string{f.AsrsID}, true
	}
	return time.Time{}, nil, false
}

func amrFactIDs(fact any) (time.Time, []string, bool) {
	switch f := fact.(type) {
	case facts.LegAssigned:
		return f.At, []string{f.LegID, f.FleetID, f.ContainerID, f.From, f.To, f.Robot}, true
	case facts.ContainerPickedUp:
		return f.At, []string{f.LegID, f.FleetID, f.ContainerID, f.From, f.Robot}, true
	case facts.LegCompleted:
		return f.At, []string{f.LegID, f.FleetID, f.ContainerID, f.To, f.Robot}, true
	case facts.LegFailed:
		return f.At, []string{f.LegID, f.FleetID, f.ContainerID, f.From, f.To}, true
	case facts.FleetCapacity:
		return f.At, []string{f.FleetID}, true
	}
	return areaFactIDs(fact)
}

func areaFactIDs(fact any) (time.Time, []string, bool) {
	switch f := fact.(type) {
	case facts.TrafficAreaClosed:
		return f.At, []string{f.FleetID, f.AreaID, f.ClosureID, f.MapVersion}, true
	case facts.TrafficAreaClosureReverted:
		return f.At, []string{f.FleetID, f.AreaID, f.ClosureID, f.MapVersion}, true
	case facts.TrafficAreaReopened:
		return f.At, []string{f.FleetID, f.AreaID, f.ClosureID, f.MapVersion}, true
	case facts.TrafficAreaClearanceStalled:
		return f.At, []string{f.FleetID, f.AreaID, f.ClosureID, f.MapVersion}, true
	}
	return time.Time{}, nil, false
}

// factEnumsHold: the enum-typed fields of an applied fact are in the pinned enums.
func factEnumsHold(fact any) bool {
	switch f := fact.(type) {
	case facts.ContainerPresented:
		return slices.Contains([]string{"READ", "NO_READ", "MISMATCH"}, f.ScanResult)
	case facts.StorageJobFailed:
		return slices.Contains([]string{"STORE", "RETRIEVE"}, f.Kind)
	case facts.EquipmentState:
		return slices.Contains(equipmentStates, f.State) && slices.Contains(equipmentStates, f.PreviousState)
	case facts.LegFailed:
		return slices.Contains(legFailedReasons, f.Reason)
	}
	return true
}
