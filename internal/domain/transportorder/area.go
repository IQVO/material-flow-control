package transportorder

import "time"

// CancelForArea asks the subsystem to cancel the current leg because automation must leave an area (an area
// restriction): only a leg the subsystem accepted (REQUESTED or ASSIGNED) that has not picked up. RequestCancel's
// AS/RS output-port rule does not apply: the leg is cancelled for the area, and the container may already stand
// inside it, or be left AT_PORT on a free output port when the leg leaves that port into the area. It reports the leg to
// cancel; false when there is nothing to cancel (ended, already asked, or the leg is in another state). The
// leg's UpdatedAt is not touched: the leg-timeout clock is not restarted. The time is part of the signature every
// order command has; nothing of it is stored.
func (o *Order) CancelForArea(_ time.Time) (Leg, bool) {
	if o.Ended() || o.s.CancelRequested {
		return Leg{}, false
	}
	cur, _ := o.Current()
	if cur.Status != LegRequested && cur.Status != LegAssigned {
		return Leg{}, false
	}
	o.s.CancelRequested = true
	return cur, true
}

// RestartClock restarts the leg-timeout clock of the current leg: its UpdatedAt becomes at. It is the one write the
// end of an area restriction makes to an order whose leg waited in the area, so that the wait is not counted
// against the leg. An order with no leg left to run (an ended one) is left as it is.
func (o *Order) RestartClock(at time.Time) {
	for i := range o.s.Legs {
		if !o.s.Legs[i].Ended() {
			o.s.Legs[i].UpdatedAt = at
			return
		}
	}
}
