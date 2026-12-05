//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/postgres"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/testing/pgtest"
)

func restrictionIn(id, area string, status ar.Status) ar.State {
	return ar.State{RestrictionID: id, Area: area, LocationCodes: []string{"A-01", "A-02"}, Binding: ar.Binding{FleetID: "f-1", AreaID: "z-1"},
		Status: status, Reason: "jam", RequestedBy: "alice", RequestedAt: t0, CloseEpisode: 2, EpisodeAt: t0.Add(time.Minute),
		InitiatedBy: &ar.InitiatedBy{Via: "mcp", ProposalID: "p-1", ApprovedBy: "bob", AgentID: "agent-7"},
		Close:       ar.Attempt{Count: 3, LastAt: t0, LastOutcome: ar.AnswerAccepted, AcceptedAt: t0}}
}

func restrictionIDs(states []ar.State) []string {
	out := []string{}
	for _, s := range states {
		out = append(out, s.RestrictionID)
	}
	return out
}

func TestARestrictionRoundTripsAndTheOpenAreaIsUnique(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	r := postgres.NewRestrictions(pool)
	in := restrictionIn("r-1", "pick", ar.Requested)
	if err := r.Insert(ctx, in); err != nil {
		t.Fatal(err)
	}
	want := in
	want.Version = 1
	if got, err := r.Get(ctx, "r-1"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Get = %+v %v\nwant %+v", got, err, want)
	}
	if err := r.Insert(ctx, in); !errors.Is(err, ports.ErrDuplicate) {
		t.Fatalf("same id = %v", err)
	}
	if err := r.Insert(ctx, restrictionIn("r-2", "pick", ar.Cleared)); !errors.Is(err, ports.ErrDuplicate) {
		t.Fatalf("second open restriction of the area = %v", err)
	}
	if _, err := r.Get(ctx, "nope"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("unknown id = %v", err)
	}
	var episode int
	var episodeAt, liftedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT close_episode, episode_at, lifted_at FROM area_restrictions WHERE restriction_id = 'r-1'`).
		Scan(&episode, &episodeAt, &liftedAt); err != nil || episode != 2 || !episodeAt.Equal(in.EpisodeAt) || liftedAt != nil {
		t.Fatalf("columns = %d %v %v (%v)", episode, episodeAt, liftedAt, err)
	}
}

func TestOpenListsByAreaAndALiftedRestrictionFreesItsArea(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	r := postgres.NewRestrictions(pool)
	for _, s := range []ar.State{restrictionIn("r-b", "b-area", ar.Requested), restrictionIn("r-l", "c-area", ar.Lifted),
		restrictionIn("r-a", "a-area", ar.Lifting), restrictionIn("r-c", "C-area", ar.Cleared)} {
		if err := r.Insert(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if open, err := r.Open(ctx); err != nil || !reflect.DeepEqual(restrictionIDs(open), []string{"r-c", "r-a", "r-b"}) {
		t.Fatalf("Open = %v %v", restrictionIDs(open), err)
	}
	if got, err := r.OpenByArea(ctx, "b-area"); err != nil || got.RestrictionID != "r-b" {
		t.Fatalf("OpenByArea = %+v %v", got, err)
	}
	for _, area := range []string{"c-area", "nowhere"} {
		if _, err := r.OpenByArea(ctx, area); !errors.Is(err, ports.ErrNotFound) {
			t.Fatalf("OpenByArea(%s) = %v", area, err)
		}
	}
	cur, _ := r.Get(ctx, "r-b")
	cur.Status, cur.LiftedAt = ar.Lifted, t0.Add(time.Hour)
	if err := r.Save(ctx, cur); err != nil {
		t.Fatal(err)
	}
	saved, _ := r.Get(ctx, "r-b")
	if saved.Version != 2 || saved.Status != ar.Lifted || !saved.LiftedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("saved = %+v", saved)
	}
	var lifted *time.Time
	if err := pool.QueryRow(ctx, `SELECT lifted_at FROM area_restrictions WHERE restriction_id = 'r-b'`).Scan(&lifted); err != nil || lifted == nil || !lifted.Equal(t0.Add(time.Hour)) {
		t.Fatalf("lifted_at = %v (%v)", lifted, err)
	}
	if err := r.Insert(ctx, restrictionIn("r-b2", "b-area", ar.Requested)); err != nil {
		t.Fatalf("a new open restriction after the lift = %v", err)
	}
	if open, _ := r.Open(ctx); !reflect.DeepEqual(restrictionIDs(open), []string{"r-c", "r-a", "r-b2"}) {
		t.Fatalf("Open after the lift = %v", restrictionIDs(open))
	}
	if err := r.Save(ctx, restrictionIn("ghost", "g", ar.Requested)); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("Save of an unknown id = %v", err)
	}
}

func TestTheStatusColumnRefusesAnUnknownStatus(t *testing.T) {
	pool := pgtest.Pool(t)
	_, err := pool.Exec(context.Background(), `INSERT INTO area_restrictions (restriction_id, area_name, status, requested_at, close_episode,
		episode_at, snapshot, version) VALUES ('r-x', 'a', 'BOGUS', now(), 1, now(), '{}', 1)`)
	var pgErr interface{ SQLState() string }
	if !errors.As(err, &pgErr) || pgErr.SQLState() != "23514" {
		t.Fatalf("a BOGUS status = %v, want SQLSTATE 23514 (check_violation)", err)
	}
}

func TestTheReadOnlyPoolReadsRestrictionsAndRefusesToWrite(t *testing.T) {
	ctx := context.Background()
	rw, ro := readOnlyPools(t)
	if err := postgres.NewRestrictions(rw).Insert(ctx, restrictionIn("r-1", "pick", ar.Requested)); err != nil {
		t.Fatal(err)
	}
	reader := postgres.NewRestrictions(ro)
	if got, err := reader.Get(ctx, "r-1"); err != nil || got.RestrictionID != "r-1" {
		t.Fatalf("Get through the read-only pool = %+v %v", got, err)
	}
	if open, err := reader.Open(ctx); err != nil || len(open) != 1 {
		t.Fatalf("Open through the read-only pool = %v %v", open, err)
	}
	assertReadOnlyRefusal(t, "Restrictions.Insert", reader.Insert(ctx, restrictionIn("r-2", "other", ar.Requested)))
	cur, _ := reader.Get(ctx, "r-1")
	cur.Status = ar.Cleared
	assertReadOnlyRefusal(t, "Restrictions.Save", reader.Save(ctx, cur))
	if got, _ := postgres.NewRestrictions(rw).Get(ctx, "r-1"); got.Status != ar.Requested {
		t.Fatalf("a refused Save changed the row: %+v", got)
	}
}
