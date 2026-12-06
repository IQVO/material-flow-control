package arearestriction

import "testing"

// The closure id names the producer's closure of one close episode: a closure the producer saw reopened can never
// be requested again under its id, so every episode has its own.
func TestTheClosureIDOfEveryCloseEpisodeIsTheRestrictionIDAndTheEpisode(t *testing.T) {
	cases := []struct {
		id      string
		episode int
		want    string
	}{
		{"ar-1", 1, "ar-1-1"},
		{"ar-1", 2, "ar-1-2"},
		{"r-7", 3, "r-7-3"},
		{"r-7", 12, "r-7-12"},
	}
	for _, c := range cases {
		s := State{RestrictionID: c.id, CloseEpisode: c.episode}
		if got := s.ClosureID(); got != c.want {
			t.Fatalf("closure id of %s episode %d = %q, want %q", c.id, c.episode, got, c.want)
		}
	}
}

func TestAClosureIDIsNeverTheRestrictionIDItselfNorTheIDOfAnotherEpisode(t *testing.T) {
	first := State{RestrictionID: "ar-1", CloseEpisode: 1}
	second := State{RestrictionID: "ar-1", CloseEpisode: 2}
	if first.ClosureID() == first.RestrictionID || first.ClosureID() == second.ClosureID() {
		t.Fatalf("closure ids %q and %q must differ from each other and from the restriction id", first.ClosureID(), second.ClosureID())
	}
}

// A retried close of one episode keeps its key and its closure id; a new episode changes both.
func TestTheKeyAndTheClosureIDOfARetriedCloseDoNotChangeAndANewEpisodeChangesBoth(t *testing.T) {
	r := Rehydrate(base(Requested))
	before := r.State()
	r.CloseAnswer(before.CloseEpisode, at(1), AnswerRetryable, "area-not-found")
	retried := r.State()
	if retried.CloseKey() != before.CloseKey() || retried.ClosureID() != before.ClosureID() {
		t.Fatalf("a retried close changed %q/%q to %q/%q", before.CloseKey(), before.ClosureID(), retried.CloseKey(), retried.ClosureID())
	}
	next := retried
	next.CloseEpisode++
	if next.CloseKey() == before.CloseKey() || next.ClosureID() == before.ClosureID() {
		t.Fatalf("a new episode kept %q/%q", next.CloseKey(), next.ClosureID())
	}
}
