package ports

import (
	"context"

	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// Restrictions persists the area restrictions (arearestriction.State). Open lists the ones that are not LIFTED in
// area-name order; OpenByArea answers the open restriction of one automation area (ErrNotFound when there is none).
// Insert answers ErrDuplicate for an existing id and for an open restriction of the same area. Insert and Save store
// the state with Version one higher than the one given; Save of an unknown id answers ErrNotFound.
type Restrictions interface {
	Get(ctx context.Context, id string) (arearestriction.State, error)
	Open(ctx context.Context) ([]arearestriction.State, error)
	OpenByArea(ctx context.Context, area string) (arearestriction.State, error)
	Insert(ctx context.Context, s arearestriction.State) error
	Save(ctx context.Context, s arearestriction.State) error
}
