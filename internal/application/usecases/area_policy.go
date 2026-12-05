package usecases

import (
	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/domain/layout"
	"github.com/IQVO/material-flow-control/internal/domain/routing"
)

// restrictedAreas names the layout areas with an open restriction (one small query; called under the flow lock).
func (f *flow) restrictedAreas() (map[string]bool, error) {
	open, err := f.s.d.Restrictions.Open(f.ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(open))
	for _, st := range open {
		names[st.Area] = true
	}
	return names, nil
}

// areaRefusal answers the name of a restricted area that src, dst or a planned leg's non-zero ends belong to, with
// the offending place code; "" when the route touches none. A RETRIEVE whose AS/RS has EVERY output port in a
// restricted area cannot avoid it (the port is chosen at presentation): it is refused too, naming the AS/RS.
func (f *flow) areaRefusal(src, dst layout.Place, plan []routing.LegPlan) (area, code string, err error) {
	restricted, err := f.restrictedAreas()
	if err != nil || len(restricted) == 0 {
		return "", "", err
	}
	in := func(p layout.Place) string {
		if a, ok := f.s.l.AreaOf(p); ok && restricted[a.Name] {
			return a.Name
		}
		return ""
	}
	places := []layout.Place{src, dst}
	for _, leg := range plan {
		places = append(places, leg.From, leg.To)
	}
	for _, p := range places {
		if name := in(p); name != "" {
			return name, p.Code, nil
		}
	}
	for _, leg := range plan {
		if leg.Kind == routing.KindRetrieve && leg.From.Kind == layout.PlaceAsrs {
			if name := f.outputsInArea(leg.From.AsrsID, in); name != "" {
				return name, leg.From.Code, nil
			}
		}
	}
	return "", "", nil
}

// outputsInArea answers the restricted area of the AS/RS's first output port when EVERY output port lies in a
// restricted area; "" when one is free (or the AS/RS has none).
func (f *flow) outputsInArea(asrsID string, in func(layout.Place) string) string {
	asrs, _ := f.s.l.Asrs(asrsID)
	first := ""
	for _, p := range asrs.Ports {
		if p.Kind != layout.PortOutput {
			continue
		}
		place, _ := f.s.l.Resolve(p.LocationCode)
		name := in(place)
		if name == "" {
			return ""
		}
		if first == "" {
			first = name
		}
	}
	return first
}

// legEndsInArea reports whether one of the leg's ends is a place of a (a zero end is never a member).
func legEndsInArea(a layout.Area, from, to layout.Place) bool {
	return a.Contains(from) || a.Contains(to)
}

// restrictArea applies the policy of ADR 0009 decision 3 to the open orders: every current leg the subsystem
// accepted (REQUESTED or ASSIGNED) with an end in the area is asked to cancel (CancelForArea + a CANCEL_LEG
// command). Legs not yet handed over are held by the dispatcher. It answers how many legs were asked.
func (f *flow) restrictArea(a layout.Area) (int, error) {
	open, err := f.s.d.Orders.Open(f.ctx)
	if err != nil {
		return 0, err
	}
	asked := 0
	for _, o := range open {
		cur, ok := o.Current()
		if !ok || !legEndsInArea(a, cur.From, cur.To) {
			continue
		}
		leg, ok := o.CancelForArea(f.now)
		if !ok {
			continue
		}
		f.keep(o)
		f.enqueue(o.ID(), leg.Ref, command.CancelLeg)
		asked++
	}
	return asked, nil
}
