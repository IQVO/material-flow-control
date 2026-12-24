package features_test

import (
	"fmt"
	"strings"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

// The steps that look at what the AMR fleet double was asked, and that feed it answers and facts.

// calls are the closure calls to the fleet, in order.
func (w *areaWorld) calls(op string) []memory.Call {
	var out []memory.Call
	for _, c := range w.amr.Calls() {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

func (w *areaWorld) askedToClose(area, key string) error {
	got := w.calls("CloseArea")
	if len(got) != 1 || got[0].TargetID != area || got[0].Key != key || got[0].ClosureID != strings.TrimPrefix(key, "close-area-") {
		return fmt.Errorf("close calls = %+v, want one for %s under %s", got, area, key)
	}
	return nil
}

func (w *areaWorld) askedToReopen(area, key string) error {
	got := w.calls("ReopenArea")
	if len(got) != 1 || got[0].Key != key || got[0].SubsystemID != "AMR1" {
		return fmt.Errorf("reopen calls = %+v, want one under %s", got, key)
	}
	if closed := w.calls("CloseArea"); len(closed) != 1 || closed[0].TargetID != area {
		return fmt.Errorf("the area %s was never closed: %+v", area, closed)
	}
	return nil
}

func (w *areaWorld) askedToReopenClosure(closure string) error {
	got := w.calls("ReopenArea")
	if len(got) != 1 || got[0].ClosureID != closure {
		return fmt.Errorf("reopen calls = %+v, want closure %s", got, closure)
	}
	return nil
}

func (w *areaWorld) fleetAnswers(n int, status int, code string) error {
	answers := make([]error, n)
	for i := range answers {
		answers[i] = &subsystem.Refusal{Status: status, Code: code, Retryable: true}
	}
	w.amr.Answer(answers...)
	return nil
}

// closureAsked is the closure id the fleet double was asked to close: the fact it reports names that closure.
func (w *areaWorld) closureAsked() string {
	if got := w.calls("CloseArea"); len(got) > 0 {
		return got[0].ClosureID
	}
	return "no-closure-was-asked"
}

func (w *areaWorld) noLegRequest() error {
	if got := w.calls("RequestLeg"); len(got) != 0 {
		return fmt.Errorf("the fleet was asked for legs: %+v", got)
	}
	return nil
}

// movedOnce: the fleet was asked exactly once for a leg, and for the leg of the request's container.
func (w *areaWorld) movedOnce(request string) error {
	o, err := w.svc.OrderDetail(areaCtx, request)
	if err != nil {
		return err
	}
	got := w.calls("RequestLeg")
	if len(got) != 1 || got[0].Leg.ContainerID != o.ContainerID {
		return fmt.Errorf("leg requests = %+v, want one for the container of %s (%s)", got, request, o.ContainerID)
	}
	return nil
}

// bound is the fleet's own id of a layout area (the fixture binds each area to the id of the same name).
func (w *areaWorld) fleetReports(area, what string) error {
	id, ev := w.id(), "TrafficArea"+strings.ToUpper(what[:1])+what[1:]
	switch what {
	case "closed":
		return w.svc.OnTrafficAreaClosed(areaCtx, id, ev, facts.TrafficAreaClosed{FleetID: "AMR1", AreaID: area, ClosureID: w.closureAsked(), MapVersion: "v1", At: w.clock.Now()})
	case "reopened":
		return w.svc.OnTrafficAreaReopened(areaCtx, id, ev, facts.TrafficAreaReopened{FleetID: "AMR1", AreaID: area, ClosureID: "someone-else", MapVersion: "v1", At: w.clock.Now()})
	}
	return fmt.Errorf("the fleet does not report %q", what)
}
