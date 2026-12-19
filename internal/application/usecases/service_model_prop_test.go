package usecases_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/IQVO/material-flow-control/internal/adapters/kafka/cloudevents"
	"github.com/IQVO/material-flow-control/internal/adapters/outbound/events"
	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/application/outbox"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// svmRoute is one way a WES asks for a container to move: a valid route of the example layout, a purpose the route
// does not allow (refused before anything is recorded) or a destination that is not a place (rejected).
type svmRoute struct {
	name     string
	src, dst string
	purpose  tr.Purpose
	legs     int // planned legs of an accepted request
}

var svmRoutes = []svmRoute{
	{"putaway", decant, asrsLoc, tr.PurposePutaway, 2},
	{"outbound", decant, pack, tr.PurposeOutbound, 1},
	{"pick", asrsLoc, "ST1", tr.PurposePick, 2},
	{"wrongPurpose", decant, pack, tr.PurposePick, 0},
	{"nowhere", decant, "WH1-NOWHERE-1", tr.PurposeOutbound, 0},
}

// svmContainers: two floor containers the service has never seen, and S1, which is stored in the AS/RS.
var svmContainers = []string{"C1", "C2", "S1"}

const svmStored = "S1"

// svmRecord is the model's record of one transport_request_id.
type svmRecord struct {
	req      tr.Request
	route    svmRoute
	accepted bool
	reason   tr.Reason
	orderID  string
	asked    bool
	at       time.Time
}

// svmWire is one published CloudEvent as the model predicts it: its type and subject.
type svmWire struct{ typ, subject string }

// svmHarness drives the real Service over the in-memory adapters next to a model of the request records, the busy
// containers, the queued subsystem commands and the CloudEvents published through the real encoder.
type svmHarness struct {
	e        *env
	records  map[string]*svmRecord
	busy     map[string]string // container -> request id of its active order
	orderIDs map[string]bool
	commands map[command.Kind]int
	wire     []svmWire
}

func svmType(entity, name string) string {
	return "com.warehouse.wes.material-flow-control." + entity + "." + name
}

func (h *svmHarness) now() time.Time { return h.e.clock.Now().UTC().Truncate(time.Microsecond) }

func (h *svmHarness) drawRequest(t *rapid.T) (tr.Request, svmRoute) {
	route := rapid.SampledFrom(svmRoutes).Draw(t, "route")
	return tr.Request{ID: rapid.SampledFrom([]string{"rq-1", "rq-2", "rq-3", "rq-4", "rq-5"}).Draw(t, "id"),
		ContainerID: rapid.SampledFrom(svmContainers).Draw(t, "container"), Source: route.src, Destination: route.dst,
		Purpose: route.purpose, Priority: tr.PriorityNormal, DueBy: t0.Add(time.Hour)}, route
}

// predict is the model's outcome of a request id it has never recorded: "" with no record (refused before the
// unit of work), "accept", or the rejection reason.
func (h *svmHarness) predict(req tr.Request, route svmRoute) (string, tr.Reason) {
	switch {
	case route.name == "wrongPurpose":
		return "", ""
	case route.name == "nowhere":
		return "reject", tr.ReasonDestinationUnreachable
	case h.busy[req.ContainerID] != "":
		return "reject", tr.ReasonContainerBusy
	case route.src == asrsLoc && req.ContainerID != svmStored: // taken from the AS/RS: must be tracked there
		return "reject", tr.ReasonUnknownContainer
	case route.src != asrsLoc && req.ContainerID == svmStored: // inside the AS/RS, not at the floor source
		return "reject", tr.ReasonUnknownContainer
	}
	return "accept", ""
}

func (h *svmHarness) request(t *rapid.T) {
	req, route := h.drawRequest(t)
	h.send(t, req, route)
}

// resend repeats a recorded request exactly (the WES retrying after a lost answer).
func (h *svmHarness) resend(t *rapid.T) {
	ids := h.recordedIDs()
	if len(ids) == 0 {
		h.request(t)
		return
	}
	rec := h.records[rapid.SampledFrom(ids).Draw(t, "recorded")]
	h.send(t, rec.req, rec.route)
}

func (h *svmHarness) recordedIDs() []string {
	var ids []string
	for _, id := range []string{"rq-1", "rq-2", "rq-3", "rq-4", "rq-5"} {
		if h.records[id] != nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (h *svmHarness) send(t *rapid.T, req tr.Request, route svmRoute) {
	h.e.clock.Advance(time.Second)
	view, err := h.e.svc.RequestTransport(ctx, req)
	if rec := h.records[req.ID]; rec != nil && route.name != "wrongPurpose" { // the purpose is judged before the record
		h.replayed(t, rec, req, view, err)
		return
	}
	switch outcome, reason := h.predict(req, route); outcome {
	case "":
		if !errors.Is(err, usecases.ErrInvalidRequest) || view != (usecases.TransportView{}) {
			t.Fatalf("%s %s: %+v %v, want ErrInvalidRequest and nothing recorded", req.ID, route.name, view, err)
		}
	case "reject":
		rec := &svmRecord{req: req, route: route, reason: reason, at: h.now()}
		h.wantRejected(t, rec, view, err)
		h.records[req.ID] = rec
		h.wire = append(h.wire, svmWire{svmType("transportrequest", "TransportRejected"), req.ID})
	default:
		h.accepted(t, req, route, view, err)
	}
}

func (h *svmHarness) accepted(t *rapid.T, req tr.Request, route svmRoute, view usecases.TransportView, err error) {
	if err != nil {
		t.Fatalf("%s %s for %s: %v, want accepted", req.ID, route.name, req.ContainerID, err)
	}
	if !strings.HasPrefix(view.OrderID, "to-") || h.orderIDs[view.OrderID] { // a fresh order id, never one used before
		t.Fatalf("order id %q is not fresh", view.OrderID)
	}
	rec := &svmRecord{req: req, route: route, accepted: true, orderID: view.OrderID, at: h.now()}
	h.records[req.ID], h.busy[req.ContainerID], h.orderIDs[view.OrderID] = rec, req.ID, true
	h.commands[command.RequestLeg]++ // the first leg is requested of its subsystem
	h.wire = append(h.wire, svmWire{svmType("transportorder", "TransportAccepted"), view.OrderID})
	h.wantView(t, rec, view)
}

// replayed: the same id with the same content answers the recorded outcome and records and publishes nothing new
// (decision D7); the same id with other content is a conflict.
func (h *svmHarness) replayed(t *rapid.T, rec *svmRecord, req tr.Request, view usecases.TransportView, err error) {
	if !reflect.DeepEqual(req, rec.req) && req.Fingerprint() != rec.req.Fingerprint() {
		if !errors.Is(err, usecases.ErrRequestConflict) {
			t.Fatalf("%s reused with other content: %v, want ErrRequestConflict", req.ID, err)
		}
		return
	}
	if rec.accepted {
		if err != nil {
			t.Fatalf("replay of accepted %s: %v", req.ID, err)
		}
		h.wantView(t, rec, view)
		return
	}
	h.wantRejected(t, rec, view, err)
}

func (h *svmHarness) wantRejected(t *rapid.T, rec *svmRecord, view usecases.TransportView, err error) {
	var rej *usecases.RejectedError
	if !errors.As(err, &rej) || rej.RequestID != rec.req.ID || rej.Reason != rec.reason {
		t.Fatalf("%s %s for %s: %v, want rejected %s", rec.req.ID, rec.route.name, rec.req.ContainerID, err, rec.reason)
	}
	h.wantView(t, rec, view)
}

func (h *svmHarness) wantView(t *rapid.T, rec *svmRecord, view usecases.TransportView) {
	r := rec.req
	want := usecases.TransportView{RequestID: r.ID, ContainerID: r.ContainerID, Source: r.Source, Destination: r.Destination,
		Purpose: r.Purpose, Priority: r.Priority, DueBy: r.DueBy}
	switch {
	case !rec.accepted:
		want.Status, want.Reason, want.RejectedAt = usecases.ViewRejected, string(rec.reason), rec.at
	default:
		want.OrderID, want.AcceptedAt, want.LegsTotal = rec.orderID, rec.at, rec.route.legs
		want.Status, want.ContainerLocation = usecases.ViewInProgress, r.Source // the container stands at its source
		if rec.asked {
			want.Status = usecases.ViewCancelRequested
		}
	}
	if !reflect.DeepEqual(view, want) {
		t.Fatalf("view of %s =\n %+v\nwant\n %+v", r.ID, view, want)
	}
}

// cancel: an unknown id is not found, a rejected request has ended, an accepted one whose leg is with its subsystem
// asks the subsystem once (decision D15); asking again answers the same and queues nothing more.
func (h *svmHarness) cancel(t *rapid.T) {
	id := rapid.SampledFrom([]string{"rq-1", "rq-2", "rq-3", "rq-4", "rq-5"}).Draw(t, "id")
	h.e.clock.Advance(time.Second)
	view, outcome, err := h.e.svc.CancelTransport(ctx, id)
	rec := h.records[id]
	switch {
	case rec == nil:
		if !errors.Is(err, usecases.ErrRequestNotFound) {
			t.Fatalf("cancel of unknown %s: %v", id, err)
		}
	case !rec.accepted:
		if !errors.Is(err, usecases.ErrTransportEnded) {
			t.Fatalf("cancel of rejected %s: %v", id, err)
		}
	default:
		if err != nil || outcome != usecases.CancelAsked {
			t.Fatalf("cancel of %s = %q %v, want %q", id, outcome, err, usecases.CancelAsked)
		}
		if !rec.asked {
			h.commands[command.CancelLeg]++
		}
		rec.asked = true
		h.wantView(t, rec, view)
	}
}

// observe reads every request id back.
func (h *svmHarness) observe(t *rapid.T) {
	for _, id := range []string{"rq-1", "rq-2", "rq-3", "rq-4", "rq-5"} {
		view, err := h.e.svc.Transport(ctx, id)
		if rec := h.records[id]; rec != nil {
			if err != nil {
				t.Fatalf("Transport(%s): %v", id, err)
			}
			h.wantView(t, rec, view)
		} else if !errors.Is(err, usecases.ErrRequestNotFound) {
			t.Fatalf("Transport(%s) of an unrecorded id: %+v %v", id, view, err)
		}
	}
}

// svmOutbox collects the rows the real encoder writes.
type svmOutbox struct{ rows []outbox.Message }

func (o *svmOutbox) Insert(_ context.Context, msgs ...outbox.Message) error {
	o.rows = append(o.rows, msgs...)
	return nil
}

// check is the invariant action: the committed events, encoded by the production sink and decoded as CloudEvents
// 1.0, are exactly the model's (type, subject), once on each of the two streams; the queued commands match.
func (h *svmHarness) check(t *rapid.T) {
	out, n := &svmOutbox{}, 0
	sink := events.NewSink(out, func() string { n++; return fmt.Sprintf("ev-%d", n) })
	if err := sink.Append(ctx, h.e.events.All()...); err != nil {
		t.Fatalf("encoding the committed events: %v", err)
	}
	if len(out.rows) != 2*len(h.wire) {
		t.Fatalf("%d outbox rows, model %d events x 2 streams (%v)", len(out.rows), len(h.wire), h.e.types())
	}
	for i, row := range out.rows {
		ev, err := cloudevents.Decode(row.Value)
		w := h.wire[i/2]
		if err != nil || ev.SpecVersion() != "1.0" || ev.Type() != w.typ || ev.Subject() != w.subject || ev.Source() != "/warehouse/material-flow-control" {
			t.Fatalf("row %d = %s %s %s (%v), model %+v", i, ev.SpecVersion(), ev.Type(), ev.Subject(), err, w)
		}
	}
	got := map[command.Kind]int{}
	for _, c := range h.e.cmds.All() {
		if c.Status == command.StatusPending {
			got[c.Kind]++
		}
	}
	if !reflect.DeepEqual(got, h.commands) && (len(got) > 0 || len(h.commands) > 0) {
		t.Fatalf("pending commands %v, model %v", got, h.commands)
	}
}

func (h *svmHarness) states() []string {
	var out []string
	for _, rec := range h.records {
		switch {
		case rec.accepted && rec.asked:
			out = append(out, "accepted:"+rec.route.name, "cancelAsked")
		case rec.accepted:
			out = append(out, "accepted:"+rec.route.name)
		default:
			out = append(out, "rejected:"+string(rec.reason))
		}
	}
	return out
}

func runServiceModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(rt *rapid.T) {
		e := newEnv(t)
		e.stored(svmStored)
		h := &svmHarness{e: e, records: map[string]*svmRecord{}, busy: map[string]string{}, orderIDs: map[string]bool{},
			commands: map[command.Kind]int{}}
		cov.repeat(rt, map[string]func(*rapid.T){"request": h.request, "resend": h.resend, "cancel": h.cancel, "observe": h.observe},
			h.check, h.states)
	})
}

// TestServiceModelProp: RequestTransport, CancelTransport and Transport over the in-memory adapters behave as a
// model of request records and busy containers predicts: a fresh id is accepted (a fresh order id, one REQUEST_LEG
// command, one TransportAccepted) or rejected with the model's reason (one TransportRejected) or refused before
// anything is recorded (a purpose the route does not allow); the same id with the same content answers the
// recorded outcome and publishes and queues nothing more; the same id with other content is a conflict; a
// cancellation is asked once (one CANCEL_LEG) and answers the same when repeated. The committed events, through the
// production CloudEvents encoder, carry the model's type and subject on both streams.
func TestServiceModelProp(t *testing.T) { runServiceModel(t, nil) }

// TestServiceModelPropCoverage: every action runs and the generator accepts every valid route, rejects with every
// reason the model knows and asks a cancellation.
func TestServiceModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runServiceModel(t, cov)
	cov.require(t, "accepted:putaway", "accepted:outbound", "accepted:pick", "cancelAsked", "rejected:"+string(tr.ReasonContainerBusy),
		"rejected:"+string(tr.ReasonUnknownContainer), "rejected:"+string(tr.ReasonDestinationUnreachable))
}
