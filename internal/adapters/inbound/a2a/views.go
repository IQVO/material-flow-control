package a2a

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ADR 0012: each skill is one goal and its required `view` enum argument picks the read. A view reads through
// the SAME use case, with the SAME reply shape and problems, as the single-purpose skill it replaces. The
// arguments stay strict: an unknown key, a view that is not in the skill's enum, the id argument of another
// view, a missing or blank id are all invalid-argument problems.

// viewReader answers one view for the (trimmed) id of its argument; subsystems takes none.
type viewReader func(d Deps, ctx context.Context, id string) (skillDTO, *problem)

// view is one value of a skill's `view` enum.
type view struct {
	name  string
	idArg string // the one id argument the view requires; "" when it takes none
	read  viewReader
}

// trackViews are the values of track_movement's view enum.
var trackViews = []view{
	{"transport", "transportRequestId", Deps.transportStatus},
	{"container", "containerId", Deps.containerPosition},
}

// capacityViews are the values of capacity_and_queues' view enum.
var capacityViews = []view{
	{"station_queue", "stationId", Deps.stationQueue},
	{"subsystem_capacity", "", Deps.subsystemCapacity},
	{"asrs_units", "asrsId", Deps.equipmentUnits},
}

// trackArgs are the arguments of track_movement; a pointer tells an absent id from an empty one.
type trackArgs struct {
	View               string  `json:"view"`
	TransportRequestID *string `json:"transportRequestId,omitempty"`
	ContainerID        *string `json:"containerId,omitempty"`
}

// capacityArgs are the arguments of capacity_and_queues.
type capacityArgs struct {
	View      string  `json:"view"`
	StationID *string `json:"stationId,omitempty"`
	AsrsID    *string `json:"asrsId,omitempty"`
}

func (d Deps) trackMovement(ctx context.Context, raw json.RawMessage) (skillDTO, *problem) {
	var a trackArgs
	if err := decodeStrict(raw, &a); err != nil {
		return skillDTO{}, problemInvalidArgument(fmt.Sprintf("arguments: %v", err))
	}
	return d.readView(ctx, trackViews, a.View, map[string]*string{"transportRequestId": a.TransportRequestID, "containerId": a.ContainerID})
}

func (d Deps) capacityAndQueues(ctx context.Context, raw json.RawMessage) (skillDTO, *problem) {
	var a capacityArgs
	if err := decodeStrict(raw, &a); err != nil {
		return skillDTO{}, problemInvalidArgument(fmt.Sprintf("arguments: %v", err))
	}
	return d.readView(ctx, capacityViews, a.View, map[string]*string{"stationId": a.StationID, "asrsId": a.AsrsID})
}

// readView validates the view against its enum and the id arguments against the view, then reads.
func (d Deps) readView(ctx context.Context, views []view, name string, given map[string]*string) (skillDTO, *problem) {
	v, p := selectView(views, name)
	if p != nil {
		return skillDTO{}, p
	}
	id, p := viewID(v, given)
	if p != nil {
		return skillDTO{}, p
	}
	return v.read(d, ctx, id)
}

// selectView finds name in the enum. The detail lists the allowed values and never echoes the caller's text.
func selectView(views []view, name string) (view, *problem) {
	allowed := make([]string, len(views))
	for i, v := range views {
		allowed[i] = v.name
		if v.name == name {
			return v, nil
		}
	}
	if name == "" {
		return view{}, problemInvalidArgument("view is required (one of " + strings.Join(allowed, ", ") + ")")
	}
	return view{}, problemInvalidArgument("view must be one of " + strings.Join(allowed, ", "))
}

// viewID returns the trimmed id of the view's one id argument; an id argument that belongs to another view is refused.
func viewID(v view, given map[string]*string) (string, *problem) {
	for arg, val := range given {
		if val != nil && arg != v.idArg {
			return "", problemInvalidArgument(fmt.Sprintf("%s is not an argument of view %s", arg, v.name))
		}
	}
	if v.idArg == "" {
		return "", nil
	}
	val := given[v.idArg]
	if val == nil || strings.TrimSpace(*val) == "" {
		return "", problemInvalidArgument(v.idArg + " is required")
	}
	return strings.TrimSpace(*val), nil
}
