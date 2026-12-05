package ports

import (
	"context"

	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

// AsrsClient is asrs-control's subsystem-controller interface (relationship 5). Every POST carries key as its
// Idempotency-Key. Errors: *subsystem.Refusal for a problem answer, subsystem.ErrUnreachable (wrapped) otherwise.
// RecommendedInputPort answers "" when asrs-control has no available aisle.
type AsrsClient interface {
	CreateStorageJob(ctx context.Context, key, asrsID string, r subsystem.StorageJobRequest) (subsystem.Accepted, error)
	CancelStorageJob(ctx context.Context, key, asrsID, jobID string) (subsystem.Accepted, error)
	ConfirmPickup(ctx context.Context, key, asrsID, portID, containerID string) error
	RecommendedInputPort(ctx context.Context, asrsID string) (string, error)
}

// AmrClient is amr-fleet-control's subsystem-controller interface (relationship 4), same error contract.
type AmrClient interface {
	RequestLeg(ctx context.Context, key, fleetID string, r subsystem.LegRequest) (subsystem.Accepted, error)
	CancelLeg(ctx context.Context, key, fleetID, legID string) (subsystem.Accepted, error)
	// CloseArea asks the fleet controller to close one area of its map (a person wants to enter): closureID is this
	// context's restriction id and close episode, areaID an area of the fleet's map.
	// ReopenArea asks it to reopen by the same closure id. Same error contract: *subsystem.Refusal for a problem
	// answer, ErrUnreachable otherwise.
	CloseArea(ctx context.Context, key, fleetID, closureID, areaID, reason string) (subsystem.Accepted, error)
	ReopenArea(ctx context.Context, key, fleetID, closureID string) (subsystem.Accepted, error)
}
