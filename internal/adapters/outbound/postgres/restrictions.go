package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// Restrictions is the Postgres ports.Restrictions.
type Restrictions struct{ pool *pgxpool.Pool }

func NewRestrictions(pool *pgxpool.Pool) *Restrictions { return &Restrictions{pool: pool} }

var _ ports.Restrictions = (*Restrictions)(nil)

func (r *Restrictions) Get(ctx context.Context, id string) (arearestriction.State, error) {
	var b []byte
	err := queryFor(ctx, r.pool).QueryRow(ctx, `SELECT snapshot FROM area_restrictions WHERE restriction_id = $1`, id).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return arearestriction.State{}, ports.ErrNotFound
	}
	if err != nil {
		return arearestriction.State{}, fmt.Errorf("get area restriction: %w", err)
	}
	return decode[arearestriction.State](b)
}

func (r *Restrictions) Open(ctx context.Context) ([]arearestriction.State, error) {
	rows, err := queryFor(ctx, r.pool).Query(ctx, `SELECT snapshot FROM area_restrictions WHERE status <> 'LIFTED' ORDER BY area_name`)
	if err != nil {
		return nil, fmt.Errorf("list open area restrictions: %w", err)
	}
	defer rows.Close()
	var out []arearestriction.State
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, fmt.Errorf("list open area restrictions: %w", err)
		}
		s, err := decode[arearestriction.State](b)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list open area restrictions: %w", err)
	}
	return out, nil
}

func (r *Restrictions) OpenByArea(ctx context.Context, area string) (arearestriction.State, error) {
	var b []byte
	err := queryFor(ctx, r.pool).QueryRow(ctx, `SELECT snapshot FROM area_restrictions WHERE area_name = $1 AND status <> 'LIFTED'`, area).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return arearestriction.State{}, ports.ErrNotFound
	}
	if err != nil {
		return arearestriction.State{}, fmt.Errorf("get open area restriction: %w", err)
	}
	return decode[arearestriction.State](b)
}

// liftedAt is the lifted_at column: NULL while the restriction was never lifted.
func liftedAt(s arearestriction.State) *time.Time {
	if s.LiftedAt.IsZero() {
		return nil
	}
	t := s.LiftedAt.UTC()
	return &t
}

func (r *Restrictions) Insert(ctx context.Context, state arearestriction.State) error {
	s := state
	s.Version++
	b, err := encode(s)
	if err != nil {
		return err
	}
	tag, err := queryFor(ctx, r.pool).Exec(ctx, `INSERT INTO area_restrictions (restriction_id, area_name, status, requested_at,
		close_episode, episode_at, lifted_at, snapshot, version) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT DO NOTHING`,
		s.RestrictionID, s.Area, string(s.Status), s.RequestedAt.UTC(), s.CloseEpisode, s.EpisodeAt.UTC(), liftedAt(s), b, s.Version)
	if err != nil {
		return fmt.Errorf("insert area restriction: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrDuplicate
	}
	return nil
}

func (r *Restrictions) Save(ctx context.Context, state arearestriction.State) error {
	s := state
	s.Version++
	b, err := encode(s)
	if err != nil {
		return err
	}
	tag, err := queryFor(ctx, r.pool).Exec(ctx, `UPDATE area_restrictions SET area_name = $2, status = $3, close_episode = $4,
		episode_at = $5, lifted_at = $6, snapshot = $7, version = $8, updated_at = now() WHERE restriction_id = $1`,
		s.RestrictionID, s.Area, string(s.Status), s.CloseEpisode, s.EpisodeAt.UTC(), liftedAt(s), b, s.Version)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return fmt.Errorf("save area restriction %s: %w", s.RestrictionID, ports.ErrDuplicate)
	}
	if err != nil {
		return fmt.Errorf("save area restriction: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("save area restriction %s: %w", s.RestrictionID, ports.ErrNotFound)
	}
	return nil
}
