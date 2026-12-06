package kafka

import (
	"context"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/facts"
)

// The four traffic-area payloads of amr-fleet-control (contracts/amr-fleet-control.asyncapi.yaml). The four ids and
// the fact's own time are required; the arrays are decoded and never required (a tolerant reader: this context
// applies none of the handoff points or robots, and the producer sends them as empty arrays, never null).

type trafficAreaClosedData struct {
	FleetID         string    `json:"fleet_id"`
	AreaID          string    `json:"area_id"`
	ClosureID       string    `json:"closure_id"`
	MapVersion      string    `json:"map_version"`
	HandoffPointIDs []string  `json:"handoff_point_ids"`
	ClosedAt        time.Time `json:"closed_at"`
}

func (d trafficAreaClosedData) check() error {
	return required("fleet_id", d.FleetID, "area_id", d.AreaID, "closure_id", d.ClosureID, "map_version", d.MapVersion, "closed_at", d.ClosedAt)
}

type trafficAreaClosureRevertedData struct {
	FleetID         string     `json:"fleet_id"`
	AreaID          string     `json:"area_id"`
	ClosureID       string     `json:"closure_id"`
	MapVersion      string     `json:"map_version"`
	HandoffPointIDs []string   `json:"handoff_point_ids"`
	RobotsInside    []robotRef `json:"robots_inside"`
	RevertedAt      time.Time  `json:"reverted_at"`
}

func (d trafficAreaClosureRevertedData) check() error {
	return required("fleet_id", d.FleetID, "area_id", d.AreaID, "closure_id", d.ClosureID, "map_version", d.MapVersion, "reverted_at", d.RevertedAt)
}

type trafficAreaReopenedData struct {
	FleetID         string    `json:"fleet_id"`
	AreaID          string    `json:"area_id"`
	ClosureID       string    `json:"closure_id"`
	MapVersion      string    `json:"map_version"`
	HandoffPointIDs []string  `json:"handoff_point_ids"`
	ReopenedAt      time.Time `json:"reopened_at"`
}

func (d trafficAreaReopenedData) check() error {
	return required("fleet_id", d.FleetID, "area_id", d.AreaID, "closure_id", d.ClosureID, "map_version", d.MapVersion, "reopened_at", d.ReopenedAt)
}

type trafficAreaClearanceStalledData struct {
	FleetID         string     `json:"fleet_id"`
	AreaID          string     `json:"area_id"`
	ClosureID       string     `json:"closure_id"`
	MapVersion      string     `json:"map_version"`
	HandoffPointIDs []string   `json:"handoff_point_ids"`
	RobotsInside    []robotRef `json:"robots_inside"`
	StalledAt       time.Time  `json:"stalled_at"`
}

func (d trafficAreaClearanceStalledData) check() error {
	return required("fleet_id", d.FleetID, "area_id", d.AreaID, "closure_id", d.ClosureID, "map_version", d.MapVersion, "stalled_at", d.StalledAt)
}

// robotIDs is the manufacturer/serial_number of every robot listed, in order; a robot without a manufacturer
// (a decoded zero value) is listed as the empty string.
func robotIDs(robots []robotRef) []string {
	var out []string
	for i := range robots {
		out = append(out, robots[i].id())
	}
	return out
}

// areaHandlers maps the four consumed traffic-area types to the use cases.
func areaHandlers(f Facts) map[string]HandlerFunc {
	return map[string]HandlerFunc{
		TypeTrafficAreaClosed: handle(func(ctx context.Context, id, typ string, d trafficAreaClosedData) error {
			return f.OnTrafficAreaClosed(ctx, id, typ, facts.TrafficAreaClosed{FleetID: d.FleetID, AreaID: d.AreaID, ClosureID: d.ClosureID,
				MapVersion: d.MapVersion, HandoffPointIDs: d.HandoffPointIDs, At: d.ClosedAt.UTC()})
		}),
		TypeTrafficAreaClosureReverted: handle(func(ctx context.Context, id, typ string, d trafficAreaClosureRevertedData) error {
			return f.OnTrafficAreaClosureReverted(ctx, id, typ, facts.TrafficAreaClosureReverted{FleetID: d.FleetID, AreaID: d.AreaID,
				ClosureID: d.ClosureID, MapVersion: d.MapVersion, HandoffPointIDs: d.HandoffPointIDs, RobotsInside: robotIDs(d.RobotsInside), At: d.RevertedAt.UTC()})
		}),
		TypeTrafficAreaReopened: handle(func(ctx context.Context, id, typ string, d trafficAreaReopenedData) error {
			return f.OnTrafficAreaReopened(ctx, id, typ, facts.TrafficAreaReopened{FleetID: d.FleetID, AreaID: d.AreaID, ClosureID: d.ClosureID,
				MapVersion: d.MapVersion, HandoffPointIDs: d.HandoffPointIDs, At: d.ReopenedAt.UTC()})
		}),
		TypeTrafficAreaClearanceStalled: handle(func(ctx context.Context, id, typ string, d trafficAreaClearanceStalledData) error {
			return f.OnTrafficAreaClearanceStalled(ctx, id, typ, facts.TrafficAreaClearanceStalled{FleetID: d.FleetID, AreaID: d.AreaID,
				ClosureID: d.ClosureID, MapVersion: d.MapVersion, HandoffPointIDs: d.HandoffPointIDs, RobotsInside: robotIDs(d.RobotsInside), At: d.StalledAt.UTC()})
		}),
	}
}
