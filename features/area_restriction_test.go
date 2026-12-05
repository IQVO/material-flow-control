package features_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/config"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
)

// areaWorld is the example floor plus one automation area, with the doubles a scenario drives kept: the AMR fleet,
// the clock and the command outbox.
type areaWorld struct {
	world
	amr   *memory.Amr
	clock *memory.Clock
	cmds  *memory.Commands
}

var areaCtx = context.Background()

func (w *areaWorld) layoutWithArea(area string) error {
	l, err := config.LoadLayout("testdata/area-layout.yaml")
	if err != nil {
		return err
	}
	if _, ok := l.Area(area); !ok {
		return fmt.Errorf("the fixture layout has no area %q", area)
	}
	s := memory.NewStore()
	w.events, w.orders, w.errs = memory.NewEvents(s), memory.NewOrders(s), map[string]error{}
	w.amr, w.clock, w.cmds = memory.NewAmr(), memory.NewClock(t0), memory.NewCommands(s)
	w.svc, err = usecases.NewService(l, usecases.DefaultConfig(), usecases.Deps{UoW: memory.NewUnitOfWork(s), Lock: memory.FlowLock{},
		Requests: memory.NewRequests(s), Orders: w.orders, Tracks: memory.NewTracks(s), Stations: memory.NewStations(s),
		Capacities: memory.NewCapacities(s), Units: memory.NewUnits(s), Commands: w.cmds, Restrictions: memory.NewRestrictions(s), Inbox: memory.NewInbox(s),
		Sink: w.events, Asrs: memory.NewAsrs(), Amr: w.amr, Clock: w.clock, IDs: memory.NewIDs("b"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	return err
}

func (w *areaWorld) dispatch() error {
	_, err := w.svc.DispatchDue(areaCtx)
	return err
}

func (w *areaWorld) restrictionTick() error {
	_, err := w.svc.TickRestrictions(areaCtx)
	return err
}

func (w *areaWorld) legTimeoutCheck() error {
	_, err := w.svc.Tick(areaCtx)
	return err
}

func (w *areaWorld) pass(n int, unit string) error {
	d := time.Second
	if strings.HasPrefix(unit, "minute") {
		d = time.Minute
	}
	w.clock.Advance(time.Duration(n) * d)
	return nil
}

func (w *areaWorld) restrict(area, reason, id string) error {
	_, err := w.svc.RequestRestriction(areaCtx, usecases.RestrictionRequest{ID: id, Area: area, Reason: reason, RequestedBy: "supervisor-1"})
	return err
}

func (w *areaWorld) lift(id string) error {
	_, err := w.svc.LiftRestriction(areaCtx, id, "supervisor-1", nil)
	return err
}

// inFlight is the leg of the request's order that is handed to its subsystem and not ended.
func (w *areaWorld) inFlight(request string) (transportorder.Snapshot, transportorder.Leg, error) {
	o, err := w.svc.OrderDetail(areaCtx, request)
	if err != nil {
		return o, transportorder.Leg{}, err
	}
	for _, l := range o.Legs {
		if l.InFlight() {
			return o, l, nil
		}
	}
	return o, transportorder.Leg{}, fmt.Errorf("%s has no leg in flight: %+v", request, o.Legs)
}

// askedToCancel: the order carries the cancellation and a CANCEL_LEG for its leg is pending and due.
func (w *areaWorld) askedToCancel(request string) error {
	o, leg, err := w.inFlight(request)
	if err != nil {
		return err
	}
	if !o.CancelRequested {
		return fmt.Errorf("the order of %s was not asked to cancel: %+v", request, o)
	}
	for _, c := range w.cmds.All() {
		if c.Kind == command.CancelLeg && c.LegRef == leg.Ref && c.Status == command.StatusPending && !c.NextAttemptAt.After(w.clock.Now()) {
			return nil
		}
	}
	return fmt.Errorf("no due CANCEL_LEG for %s in %+v", leg.Ref, w.cmds.All())
}

func (w *areaWorld) fleetCancels(request string) error {
	o, leg, err := w.inFlight(request)
	if err != nil {
		return err
	}
	return w.svc.OnLegFailed(areaCtx, w.id(), "LegFailed", facts.LegFailed{LegID: "leg", FleetID: "AMR1", ContainerID: o.ContainerID,
		Reference: leg.Ref, Robot: "EMU/R1", Reason: "CANCELLED", ContainerOnRobot: false})
}

func (w *areaWorld) pickedUp(container string) error {
	leg, err := w.current(container)
	if err != nil {
		return err
	}
	return w.svc.OnContainerPickedUp(areaCtx, w.id(), "ContainerPickedUp", facts.ContainerPickedUp{FleetID: "AMR1", ContainerID: container,
		From: leg.From.HandoffPointID, Reference: leg.Ref, Robot: "EMU/R1"})
}

func (w *areaWorld) delivered(container, to string) error {
	leg, err := w.current(container)
	if err != nil {
		return err
	}
	return w.svc.OnLegCompleted(areaCtx, w.id(), "LegCompleted", facts.LegCompleted{FleetID: "AMR1", ContainerID: container, To: to,
		Reference: leg.Ref, Robot: "EMU/R1"})
}

// areaOf is the Area an event names, "" for an event without one.
func areaOf(ev any) string {
	f := reflect.ValueOf(ev).FieldByName("Area")
	if !f.IsValid() || f.Kind() != reflect.String {
		return ""
	}
	return f.String()
}

func (w *areaWorld) published(typ, area string) int {
	n := 0
	for _, ev := range w.events.All() {
		if name(ev) == typ && areaOf(ev) == area {
			n++
		}
	}
	return n
}

func (w *areaWorld) isPublished(typ, area string) error {
	if n := w.published(typ, area); n != 1 {
		return fmt.Errorf("%s for %s published %d times, want once: %+v", typ, area, n, w.events.All())
	}
	return nil
}

func (w *areaWorld) isNotPublished(typ, area string) error {
	if n := w.published(typ, area); n != 0 {
		return fmt.Errorf("%s for %s published %d times, want never", typ, area, n)
	}
	return nil
}

func (w *areaWorld) restrictionIs(id, status string) error {
	v, err := w.svc.Restriction(areaCtx, id)
	if err != nil || string(v.Status) != status {
		return fmt.Errorf("restriction %s = %+v %v, want %s", id, v, err, status)
	}
	return nil
}

func areaScenario(sc *godog.ScenarioContext) {
	w := &areaWorld{}
	sc.Step(`^the layout with automation area "([^"]*)"$`, w.layoutWithArea)
	sc.Step(`^container "([^"]*)" is stored in the AS/RS$`, w.stored)
	sc.Step(`^the WES requests "([^"]*)" from "([^"]*)" to "([^"]*)" for "([^"]*)" as "([^"]*)"$`, w.request)
	sc.Step(`^the AS/RS presents "([^"]*)" at port "([^"]*)" with scan "([^"]*)"$`, w.presented)
	sc.Step(`^transport "([^"]*)" is "([^"]*)"$`, w.status)
	sc.Step(`^transport "([^"]*)" failed "([^"]*)"$`, w.failed)
	sc.Step(`^request "([^"]*)" is rejected "([^"]*)"$`, w.rejected)
	sc.Step(`^no event names a robot, a node, a rack position or a leg$`, w.noVocabulary)
	sc.Step(`^the dispatcher runs$`, w.dispatch)
	sc.Step(`^a supervisor requests area "([^"]*)" restricted for "([^"]*)" as "([^"]*)"$`, w.restrict)
	sc.Step(`^a supervisor asks to lift restriction "([^"]*)"$`, w.lift)
	sc.Step(`^the leg of "([^"]*)" is asked to cancel$`, w.askedToCancel)
	sc.Step(`^the fleet cancels the leg of "([^"]*)"$`, w.fleetCancels)
	sc.Step(`^the restriction tick runs$`, w.restrictionTick)
	sc.Step(`^the leg timeout check runs$`, w.legTimeoutCheck)
	sc.Step(`^(\d+) (seconds?|minutes?) pass(?:es)?$`, w.pass)
	sc.Step(`^a robot picks up "([^"]*)"$`, w.pickedUp)
	sc.Step(`^a robot delivers "([^"]*)" to "([^"]*)"$`, w.delivered)
	sc.Step(`^the fleet was asked to close area "([^"]*)" under key "([^"]*)"$`, w.askedToClose)
	sc.Step(`^the fleet was asked to reopen area "([^"]*)" under key "([^"]*)"$`, w.askedToReopen)
	sc.Step(`^the fleet was asked to reopen closure "([^"]*)"$`, w.askedToReopenClosure)
	sc.Step(`^the fleet has received no leg request$`, w.noLegRequest)
	sc.Step(`^the fleet was asked to move the container of "([^"]*)" once$`, w.movedOnce)
	sc.Step(`^the fleet answers the next (\d+) calls (\d+) "([^"]*)"$`, w.fleetAnswers)
	sc.Step(`^the fleet reports area "([^"]*)" (closed|reopened)$`, w.fleetReports)
	sc.Step(`^"([^"]*)" is published for area "([^"]*)"$`, w.isPublished)
	sc.Step(`^"([^"]*)" is not published for area "([^"]*)"$`, w.isNotPublished)
	sc.Step(`^restriction "([^"]*)" is "([^"]*)"$`, w.restrictionIs)
}

func TestFeaturesAreaRestrictions(t *testing.T) {
	suite := godog.TestSuite{ScenarioInitializer: areaScenario,
		Options: &godog.Options{Format: "pretty", Paths: []string{"area_restriction.feature"}, Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("area restriction scenarios failed")
	}
}
