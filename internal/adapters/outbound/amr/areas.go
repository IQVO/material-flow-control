package amr

import (
	"context"
	"fmt"
	"net/http"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/subsystemhttp"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

type areaClosureRequest struct {
	ClosureID string `json:"closure_id"`
	AreaID    string `json:"area_id"`
	Reason    string `json:"reason"`
}

type areaClosure struct {
	ClosureID string `json:"closure_id"`
	AreaID    string `json:"area_id"`
	Status    string `json:"status"`
}

// CloseArea asks the fleet to close one area of its map under closureID; the answer is the closure (CLEARING).
func (a *Client) CloseArea(ctx context.Context, key, fleetID, closureID, areaID, reason string) (subsystem.Accepted, error) {
	var out areaClosure
	path := subsystemhttp.Path("fleets", fleetID, "area-closures")
	err := a.c.Do(ctx, http.MethodPost, path, key,
		areaClosureRequest{ClosureID: closureID, AreaID: areaID, Reason: reason}, &out)
	return acceptedClosure(path, out, err)
}

// ReopenArea asks the fleet to reopen the area of closureID; it sends no body and the answer is the closure (OPEN).
func (a *Client) ReopenArea(ctx context.Context, key, fleetID, closureID string) (subsystem.Accepted, error) {
	var out areaClosure
	path := subsystemhttp.Path("fleets", fleetID, "area-closures", closureID, "reopening")
	err := a.c.Do(ctx, http.MethodPost, path, key, nil, &out)
	return acceptedClosure(path, out, err)
}

// acceptedClosure requires the closure_id every AreaClosure answer carries: a 2xx without it is ErrUnreachable,
// never an acceptance with an empty id.
func acceptedClosure(path string, out areaClosure, err error) (subsystem.Accepted, error) {
	if err != nil {
		return subsystem.Accepted{}, err
	}
	if out.ClosureID == "" {
		return subsystem.Accepted{}, fmt.Errorf("%w: %s answered no id", subsystem.ErrUnreachable, path)
	}
	return subsystem.Accepted{ID: out.ClosureID, Status: out.Status}, nil
}
