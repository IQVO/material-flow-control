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
	openListsTheOpenOnesByArea(t, r)
	liftOneAndSeeItSaved(t, r, func(dest ...any) error {
		return pool.QueryRow(context.Background(), `SELECT lifted_at FROM area_restrictions WHERE restriction_id = 'r-b'`).Scan(dest...)
	})
	theFreedAreaTakesANewRestriction(t, r)
}

func openListsTheOpenOnesByArea(t *testing.T, r *postgres.Restrictions) {
	t.Helper()
	ctx := context.Background()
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
}

// liftOneAndSeeItSaved lifts r-b; liftedAt scans the lifted_at column of its row.
func liftOneAndSeeItSaved(t *testing.T, r *postgres.Restrictions, liftedAt func(dest ...any) error) {
	t.Helper()
	ctx := context.Background()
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
	if err := liftedAt(&lifted); err != nil || lifted == nil || !lifted.Equal(t0.Add(time.Hour)) {
		t.Fatalf("lifted_at = %v (%v)", lifted, err)
	}
}

func theFreedAreaTakesANewRestriction(t *testing.T, r *postgres.Restrictions) {
	t.Helper()
	ctx := context.Background()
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

// The columns the table keeps next to the snapshot follow every write, not only the first.
func TestTheColumnsFollowEveryWrite(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	r := postgres.NewRestrictions(pool)
	lifted := restrictionIn("r-1", "pick", ar.Lifted)
	lifted.LiftedAt = t0.Add(2 * time.Hour)
	if err := r.Insert(ctx, lifted); err != nil {
		t.Fatal(err)
	}
	columns := func() (episode int, episodeAt, liftedAt *time.Time) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT close_episode, episode_at, lifted_at FROM area_restrictions WHERE restriction_id = 'r-1'`).
			Scan(&episode, &episodeAt, &liftedAt); err != nil {
			t.Fatal(err)
		}
		return
	}
	if ep, at, l := columns(); ep != 2 || !at.Equal(lifted.EpisodeAt) || l == nil || !l.Equal(lifted.LiftedAt) {
		t.Fatalf("after Insert: episode %d at %v lifted %v", ep, at, l)
	}
	lifted.CloseEpisode, lifted.EpisodeAt = 5, t0.Add(3*time.Hour)
	if err := r.Save(ctx, lifted); err != nil {
		t.Fatal(err)
	}
	if ep, at, _ := columns(); ep != 5 || !at.Equal(t0.Add(3*time.Hour)) {
		t.Fatalf("after Save: episode %d at %v", ep, at)
	}
}

// The listing is in byte order of the area name whatever the collation of the database: the test image sorts
// bytewise anyway, so the column itself is checked.
func TestTheAreaNameIsComparedBytewise(t *testing.T) {
	pool := pgtest.Pool(t)
	var collation *string
	if err := pool.QueryRow(context.Background(), `SELECT collation_name FROM information_schema.columns
		WHERE table_name = 'area_restrictions' AND column_name = 'area_name'`).Scan(&collation); err != nil {
		t.Fatal(err)
	}
	if collation == nil || *collation != "C" {
		t.Fatalf("collation of area_name = %v, want C", collation)
	}
}

func TestSaveRefusesToMoveARestrictionOntoAnOpenArea(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	r := postgres.NewRestrictions(pool)
	for _, s := range []ar.State{restrictionIn("r-1", "pick", ar.Requested), restrictionIn("r-2", "pack", ar.Requested)} {
		if err := r.Insert(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	moved, _ := r.Get(ctx, "r-2")
	moved.Area = "pick"
	if err := r.Save(ctx, moved); !errors.Is(err, ports.ErrDuplicate) {
		t.Fatalf("Save onto an open area = %v, want ErrDuplicate", err)
	}
	if got, _ := r.Get(ctx, "r-2"); got.Area != "pack" {
		t.Fatalf("a refused Save changed the row: %+v", got)
	}
}

// An empty list and an absent one come back from the table as they went in, like from the double.
func TestAnEmptyAndAnAbsentListComeBackAsTheyWentIn(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	r := postgres.NewRestrictions(pool)
	empty, absent := restrictionIn("r-e", "a", ar.Requested), restrictionIn("r-n", "b", ar.Requested)
	empty.LocationCodes, absent.LocationCodes = []string{}, nil
	for _, s := range []ar.State{empty, absent} {
		if err := r.Insert(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := r.Get(ctx, "r-e"); got.LocationCodes == nil || len(got.LocationCodes) != 0 {
		t.Fatalf("an empty list came back %#v", got.LocationCodes)
	}
	if got, _ := r.Get(ctx, "r-n"); got.LocationCodes != nil {
		t.Fatalf("an absent list came back %#v", got.LocationCodes)
	}
}

// Inside a unit of work every read goes through its transaction: it sees the unit's own writes, and a unit that
// fails leaves nothing behind.
func TestTheReadsOfAUnitOfWorkSeeItsOwnWrites(t *testing.T) {
	pool := pgtest.Pool(t)
	ctx := context.Background()
	r := postgres.NewRestrictions(pool)
	boom := errors.New("rolled back")
	err := postgres.NewUnitOfWork(pool).Do(ctx, func(ctx context.Context) error {
		if err := r.Insert(ctx, restrictionIn("r-1", "pick", ar.Requested)); err != nil {
			return err
		}
		if _, err := r.Get(ctx, "r-1"); err != nil {
			return err
		}
		if open, err := r.Open(ctx); err != nil || len(open) != 1 {
			return errors.Join(err, errors.New("Open does not see the unit's write"))
		}
		if _, err := r.OpenByArea(ctx, "pick"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("the unit's reads failed: %v", err)
	}
	if _, err := r.Get(ctx, "r-1"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("a rolled-back unit left the row: %v", err)
	}
}

// A close episode starts at 1: the table refuses a row without one, whatever wrote it.
func TestTheEpisodeColumnRefusesZero(t *testing.T) {
	pool := pgtest.Pool(t)
	_, err := pool.Exec(context.Background(), `INSERT INTO area_restrictions (restriction_id, area_name, status, requested_at, close_episode,
		episode_at, snapshot, version) VALUES ('r-x', 'a', 'REQUESTED', now(), 0, now(), '{}', 1)`)
	var pgErr interface{ SQLState() string }
	if !errors.As(err, &pgErr) || pgErr.SQLState() != "23514" {
		t.Fatalf("a close episode of 0 = %v, want SQLSTATE 23514 (check_violation)", err)
	}
}
