package usecases_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

func decantAreaEnv(t *testing.T) *env {
	t.Helper()
	return areaEnv(t, area("DECANT-ZONE", "fa-decant", decant), area("PACK-ZONE", "fa-pack", pack))
}

func areaRestricted(e *env) []arearestriction.AreaRestricted {
	var out []arearestriction.AreaRestricted
	for _, ev := range e.events.All() {
		if r, ok := ev.(arearestriction.AreaRestricted); ok {
			out = append(out, r)
		}
	}
	return out
}

func TestARestrictionIsRecordedRequestedWithTheAreasCodesAndBinding(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.restrict("r-1", "DECANT-ZONE")
	want := usecases.RestrictionView{RestrictionID: "r-1", Area: "DECANT-ZONE", LocationCodes: []string{decant},
		Status: arearestriction.Requested, Reason: "jam at the decant", RequestedBy: "supervisor-1", RequestedAt: t0}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("view = %+v, want %+v", v, want)
	}
	st, err := e.restrictions().Get(ctx, "r-1")
	if err != nil {
		t.Fatal(err)
	}
	if st.Binding != (arearestriction.Binding{FleetID: "AMR1", AreaID: "fa-decant"}) || st.Status != arearestriction.Requested ||
		st.CloseEpisode != 1 || !st.EpisodeAt.Equal(t0) || !st.RequestedAt.Equal(t0) || st.Version != 1 {
		t.Fatalf("stored state = %+v", st)
	}
	got := areaRestricted(e)
	wantEv := arearestriction.AreaRestricted{RestrictionID: "r-1", Area: "DECANT-ZONE", Reason: "jam at the decant", RequestedBy: "supervisor-1",
		LocationCodes: []string{decant}, At: t0}
	if len(got) != 1 || !reflect.DeepEqual(got[0], wantEv) || len(e.events.All()) != 1 {
		t.Fatalf("events = %#v", e.events.All())
	}
}

func TestARetryOfTheSameRequestAnswersTheViewAndChangesNothing(t *testing.T) {
	e := decantAreaEnv(t)
	first := e.restrict("r-1", "DECANT-ZONE")
	e.clock.Advance(time.Hour)
	again, err := e.svc.RequestRestriction(ctx, restrictionRequest("r-1", "DECANT-ZONE"))
	if err != nil || !reflect.DeepEqual(again, first) {
		t.Fatalf("retry = %+v %v, want %+v", again, err, first)
	}
	if n := len(areaRestricted(e)); n != 1 {
		t.Fatalf("%d AreaRestricted events after a retry", n)
	}
	if st, _ := e.restrictions().Get(ctx, "r-1"); st.Version != 1 {
		t.Fatalf("a retry wrote the row: version %d", st.Version)
	}
}

func TestTheSameIdWithAnotherRequestIsAConflict(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	for name, req := range map[string]usecases.RestrictionRequest{
		"reason":      {ID: "r-1", Area: "DECANT-ZONE", Reason: "another reason", RequestedBy: "supervisor-1"},
		"requestedBy": {ID: "r-1", Area: "DECANT-ZONE", Reason: "jam at the decant", RequestedBy: "supervisor-2"},
		"area":        {ID: "r-1", Area: "PACK-ZONE", Reason: "jam at the decant", RequestedBy: "supervisor-1"},
	} {
		if _, err := e.svc.RequestRestriction(ctx, req); !errors.Is(err, usecases.ErrRestrictionConflict) {
			t.Errorf("another %s = %v", name, err)
		}
	}
	if n := len(areaRestricted(e)); n != 1 {
		t.Fatalf("%d AreaRestricted events", n)
	}
}

func TestAnotherIdForAnAreaWithAnOpenRestrictionIsRefusedAndWritesNothing(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	_, err := e.svc.RequestRestriction(ctx, restrictionRequest("r-2", "DECANT-ZONE"))
	if !errors.Is(err, usecases.ErrAreaAlreadyRestricted) {
		t.Fatalf("err = %v", err)
	}
	if _, err := e.restrictions().Get(ctx, "r-2"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("a row was written: %v", err)
	}
	if n := len(areaRestricted(e)); n != 1 {
		t.Fatalf("%d AreaRestricted events", n)
	}
	// The other area is free.
	if v := e.restrict("r-3", "PACK-ZONE"); v.Area != "PACK-ZONE" {
		t.Fatalf("view = %+v", v)
	}
}

func TestAnAreaTheLayoutDoesNotNameIsUnknownAndWritesNothing(t *testing.T) {
	e := decantAreaEnv(t)
	if _, err := e.svc.RequestRestriction(ctx, restrictionRequest("r-1", "NOWHERE")); !errors.Is(err, usecases.ErrUnknownArea) {
		t.Fatalf("err = %v", err)
	}
	if _, err := e.restrictions().Get(ctx, "r-1"); !errors.Is(err, ports.ErrNotFound) || len(e.events.All()) != 0 {
		t.Fatal("something was written")
	}
}

func TestAnInvalidRequestIsRefusedWithItsReason(t *testing.T) {
	e := decantAreaEnv(t)
	ok := restrictionRequest("r-1", "DECANT-ZONE")
	cases := []struct {
		name   string
		mutate func(*usecases.RestrictionRequest)
		want   string
	}{
		{"blank id", func(r *usecases.RestrictionRequest) { r.ID = " \t" }, "invalid area restriction: restriction_id must be 1 to 100 characters"},
		{"101-rune id", func(r *usecases.RestrictionRequest) { r.ID = tooLong(101) }, "invalid area restriction: restriction_id must be 1 to 100 characters"},
		{"128-rune id", func(r *usecases.RestrictionRequest) { r.ID = tooLong(128) }, "invalid area restriction: restriction_id must be 1 to 100 characters"},
		{"control character in the id", func(r *usecases.RestrictionRequest) { r.ID = "r\x01" }, "invalid area restriction: restriction_id must not contain control characters"},
		{"blank area", func(r *usecases.RestrictionRequest) { r.Area = "" }, "invalid area restriction: area must be 1 to 128 characters"},
		{"blank reason", func(r *usecases.RestrictionRequest) { r.Reason = "  " }, "invalid area restriction: reason must be 1 to 200 characters"},
		{"201-rune reason", func(r *usecases.RestrictionRequest) { r.Reason = tooLong(201) }, "invalid area restriction: reason must be 1 to 200 characters"},
		{"blank requester", func(r *usecases.RestrictionRequest) { r.RequestedBy = "" }, "invalid area restriction: requested_by must be 1 to 128 characters"},
		{"control character in the requester", func(r *usecases.RestrictionRequest) { r.RequestedBy = "a\nb" }, "invalid area restriction: requested_by must not contain control characters"},
	}
	for _, c := range cases {
		req := ok
		c.mutate(&req)
		_, err := e.svc.RequestRestriction(ctx, req)
		if !errors.Is(err, usecases.ErrInvalidRestriction) || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if len(e.events.All()) != 0 {
		t.Fatal("an invalid request published")
	}
}

func TestTheLimitsAreInclusiveAndEveryStringIsTrimmed(t *testing.T) {
	e := decantAreaEnv(t)
	req := usecases.RestrictionRequest{ID: " " + tooLong(100) + " ", Area: " DECANT-ZONE ", Reason: " " + tooLong(200) + "\n", RequestedBy: "\t" + tooLong(128)}
	v, err := e.svc.RequestRestriction(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if v.RestrictionID != tooLong(100) || v.Area != "DECANT-ZONE" || v.Reason != tooLong(200) || v.RequestedBy != tooLong(128) {
		t.Fatalf("view = %+v", v)
	}
}

func TestTheAgentAttributionIsCarriedOnTheEventAndAbsentWithoutIt(t *testing.T) {
	e := decantAreaEnv(t)
	via := &arearestriction.InitiatedBy{Via: "agent", ProposalID: "p-1", ApprovedBy: "boss", AgentID: "a-1"}
	req := restrictionRequest("r-1", "DECANT-ZONE")
	req.InitiatedBy = via
	if _, err := e.svc.RequestRestriction(ctx, req); err != nil {
		t.Fatal(err)
	}
	e.restrict("r-2", "PACK-ZONE")
	got := areaRestricted(e)
	if len(got) != 2 || !reflect.DeepEqual(got[0].InitiatedBy, via) || got[1].InitiatedBy != nil {
		t.Fatalf("events = %+v", got)
	}
	if st, _ := e.restrictions().Get(ctx, "r-1"); !reflect.DeepEqual(st.InitiatedBy, via) {
		t.Fatalf("stored = %+v", st.InitiatedBy)
	}
}

func TestALiftMovesTheRestrictionToLiftingAndPublishesNothing(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	e.clock.Advance(time.Minute)
	via := &arearestriction.InitiatedBy{Via: "agent", AgentID: "a-1"}
	v, err := e.svc.LiftRestriction(ctx, " r-1 ", " supervisor-2 ", via)
	if err != nil {
		t.Fatal(err)
	}
	want := usecases.RestrictionView{RestrictionID: "r-1", Area: "DECANT-ZONE", LocationCodes: []string{decant}, Status: arearestriction.Lifting,
		Reason: "jam at the decant", RequestedBy: "supervisor-1", LiftedBy: "supervisor-2", RequestedAt: t0, LiftRequestedAt: t0.Add(time.Minute)}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("view = %+v, want %+v", v, want)
	}
	st, _ := e.restrictions().Get(ctx, "r-1")
	if st.Status != arearestriction.Lifting || !reflect.DeepEqual(st.InitiatedBy, via) || st.Version != 2 || len(e.events.All()) != 1 {
		t.Fatalf("state = %+v, %d events", st, len(e.events.All()))
	}
}

func TestALiftOfALiftingOrLiftedRestrictionChangesNothing(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	first, _ := e.svc.LiftRestriction(ctx, "r-1", "supervisor-2", nil)
	e.clock.Advance(time.Hour)
	again, err := e.svc.LiftRestriction(ctx, "r-1", "someone-else", nil)
	if err != nil || !reflect.DeepEqual(again, first) || again.Status != arearestriction.Lifting || again.LiftedBy != "supervisor-2" {
		t.Fatalf("second lift = %+v %v", again, err)
	}
	if st, _ := e.restrictions().Get(ctx, "r-1"); st.Version != 2 {
		t.Fatalf("a second lift wrote the row: version %d", st.Version)
	}
	e.lifted("r-1")
	lifted, _ := e.restrictions().Get(ctx, "r-1")
	done, err := e.svc.LiftRestriction(ctx, "r-1", "supervisor-3", nil)
	if err != nil || done.Status != arearestriction.Lifted || done.LiftedBy != "supervisor-2" {
		t.Fatalf("lift of a lifted restriction = %+v %v", done, err)
	}
	if st, _ := e.restrictions().Get(ctx, "r-1"); st.Version != lifted.Version {
		t.Fatalf("a lift of a lifted restriction wrote the row: version %d, was %d", st.Version, lifted.Version)
	}
}

func TestALiftOfAnUnknownIdIsRefusedAndAnInvalidRequesterIsRefusedWithoutAChange(t *testing.T) {
	e := decantAreaEnv(t)
	if _, err := e.svc.LiftRestriction(ctx, "ghost", "supervisor-1", nil); !errors.Is(err, usecases.ErrRestrictionNotFound) {
		t.Fatalf("unknown id = %v", err)
	}
	e.restrict("r-1", "DECANT-ZONE")
	for _, by := range []string{"", "  ", "a\x00b", tooLong(129)} {
		_, err := e.svc.LiftRestriction(ctx, "r-1", by, nil)
		if !errors.Is(err, usecases.ErrInvalidRestriction) {
			t.Errorf("requester %q = %v", by, err)
		}
	}
	if st, _ := e.restrictions().Get(ctx, "r-1"); st.Status != arearestriction.Requested {
		t.Fatalf("an invalid lift changed the restriction: %+v", st)
	}
}

func TestABadRequesterIsRefusedBeforeTheStateOfTheRestrictionIsLookedAt(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	e.restrict("r-2", "PACK-ZONE")
	if _, err := e.svc.LiftRestriction(ctx, "r-2", "supervisor-2", nil); err != nil {
		t.Fatal(err)
	}
	e.lifted("r-2")
	if _, err := e.svc.LiftRestriction(ctx, "r-1", "supervisor-2", nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"r-1", "r-2", "ghost"} {
		for _, by := range []string{"", "  ", "a\x00b", tooLong(129)} {
			before, _ := e.restrictions().Get(ctx, id)
			_, err := e.svc.LiftRestriction(ctx, id, by, nil)
			if !errors.Is(err, usecases.ErrInvalidRestriction) || !strings.Contains(err.Error(), "requested_by") {
				t.Errorf("%s by %q = %v, want invalid and naming requested_by", id, by, err)
			}
			if after, _ := e.restrictions().Get(ctx, id); !reflect.DeepEqual(after, before) {
				t.Errorf("%s by %q changed the row: %+v -> %+v", id, by, before, after)
			}
		}
	}
	if _, err := e.svc.LiftRestriction(ctx, "r-1", tooLong(128), nil); err != nil {
		t.Fatalf("a requester of 128 characters = %v", err)
	}
}

func TestALiftOfARowTheDomainCannotUseIsAFaultOfTheStoreNotAnInvalidRequest(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	st, _ := e.restrictions().Get(ctx, "r-1")
	st.Status = "BOGUS"
	if err := e.restrictions().Save(ctx, st); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.LiftRestriction(ctx, "r-1", "supervisor-2", nil)
	if !errors.Is(err, arearestriction.ErrInvalid) || errors.Is(err, usecases.ErrInvalidRestriction) {
		t.Fatalf("lift of an unusable row = %v, want the domain's error and not the caller's invalid request", err)
	}
}

func TestALiftedRestrictionFreesTheAreaAndOnlyTheNewOneIsOpen(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	e.lifted("r-1")
	v := e.restrict("r-2", "DECANT-ZONE")
	open, err := e.svc.OpenRestrictions(ctx)
	if err != nil || len(open) != 1 || !reflect.DeepEqual(open[0], v) {
		t.Fatalf("open = %+v %v", open, err)
	}
	old, err := e.svc.Restriction(ctx, "r-1")
	if err != nil || old.Status != arearestriction.Lifted || old.LiftedAt.IsZero() {
		t.Fatalf("old = %+v %v", old, err)
	}
}

func TestOpenRestrictionsComeInAreaNameOrderAndAnEmptyListIsEmpty(t *testing.T) {
	e := decantAreaEnv(t)
	if open, err := e.svc.OpenRestrictions(ctx); err != nil || open == nil || len(open) != 0 {
		t.Fatalf("empty = %#v %v", open, err)
	}
	e.restrict("r-pack", "PACK-ZONE")
	e.restrict("r-decant", "DECANT-ZONE")
	open, _ := e.svc.OpenRestrictions(ctx)
	if len(open) != 2 || open[0].Area != "DECANT-ZONE" || open[1].Area != "PACK-ZONE" {
		t.Fatalf("open = %+v", open)
	}
}

func TestAnUnknownRestrictionIsNotFound(t *testing.T) {
	e := decantAreaEnv(t)
	if _, err := e.svc.Restriction(ctx, "ghost"); !errors.Is(err, usecases.ErrRestrictionNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestTheViewShowsTheAttemptsAndTheirErrors(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	repo := e.restrictions()
	st, _ := repo.Get(ctx, "r-1")
	r := arearestriction.Rehydrate(st)
	r.CloseAnswer(1, t0, arearestriction.AnswerRetryable, "area-not-found")
	r.CloseAnswer(1, t0, arearestriction.AnswerUnreachable, "unreachable")
	if err := repo.Save(ctx, r.State()); err != nil {
		t.Fatal(err)
	}
	v, _ := e.svc.Restriction(ctx, "r-1")
	if v.CloseAttempts != 2 || v.CloseError != "unreachable" || v.ReopenAttempts != 0 || v.ReopenError != "" {
		t.Fatalf("view = %+v", v)
	}
}

func TestAnEventFailureRollsTheWholeRequestBack(t *testing.T) {
	for _, repo := range []string{"events", "restrictions", "commands"} {
		e := areaEnv(t, area("PACK-ZONE", "fa-pack", pack))
		e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
		e.dispatch()
		before := len(e.cmds.All())
		e.store.FailNext(repo)
		if _, err := e.svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); !errors.Is(err, memory.ErrInjected) {
			t.Fatalf("%s: err = %v", repo, err)
		}
		if _, err := e.restrictions().Get(ctx, "r-1"); !errors.Is(err, ports.ErrNotFound) {
			t.Errorf("%s: the row survived", repo)
		}
		o, _ := e.svc.OrderDetail(ctx, "rq-1")
		if len(e.cmds.All()) != before || len(e.pending(command.CancelLeg)) != 0 || o.CancelRequested || len(areaRestricted(e)) != 0 {
			t.Errorf("%s: a command, a cancellation or an event survived", repo)
		}
	}
}

func TestAPreviewOfAFreeAreaListsItsCodesAndCountsTheLegsTheRestrictionWouldTouch(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.dispatch()                                                    // rq-1's leg is REQUESTED
	e.mustAccept("rq-2", "TOTE-2", "ST1", pack, tr.PurposeOutbound) // rq-2's leg is PENDING
	e.mustAccept("rq-3", "TOTE-3", "ST1", decant, tr.PurposeOutbound)
	p, err := e.svc.PreviewRestriction(ctx, restrictionRequest("", "PACK-ZONE"))
	if err != nil {
		t.Fatal(err)
	}
	want := usecases.RestrictionPreview{Area: "PACK-ZONE", LocationCodes: []string{pack}, LegsToCancel: 1, LegsHeld: 1}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("preview = %+v, want %+v", p, want)
	}
	if e.openRows() != 0 || len(e.pending(command.CancelLeg)) != 0 {
		t.Fatal("a preview wrote")
	}
}

func TestAPreviewOfARestrictedAreaShowsTheOpenRestrictionAndCountsOnlyWhatIsStillToDo(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.mustAccept("rq-2", "TOTE-2", "ST1", pack, tr.PurposeOutbound)
	e.mustAccept("rq-3", "TOTE-3", "ST1", pack, tr.PurposeOutbound)
	picked := e.mustAccept("rq-4", "TOTE-4", "ST1", pack, tr.PurposeOutbound)
	e.dispatch() // four REQUESTED legs
	e.pickedUp(legRef(picked), "TOTE-4", "ST1")
	if _, _, err := e.svc.CancelTransport(ctx, "rq-3"); err != nil { // rq-3 is already asked to cancel
		t.Fatal(err)
	}
	e.mustAccept("rq-5", "TOTE-5", "ST1", pack, tr.PurposeOutbound) // PENDING
	// The restriction is saved through the repository: the policy would have asked rq-1 and rq-2 to cancel.
	r, _, err := arearestriction.Request("r-1", "PACK-ZONE", []string{pack}, arearestriction.Binding{FleetID: "AMR1", AreaID: "fa-pack"}, "jam", "supervisor-1", nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.restrictions().Insert(ctx, r.State()); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.PreviewRestriction(ctx, restrictionRequest("", "PACK-ZONE"))
	if err != nil || p.Open == nil || p.Open.RestrictionID != "r-1" || p.Open.Status != arearestriction.Requested || p.LegsToCancel != 2 || p.LegsHeld != 1 {
		t.Fatalf("preview = %+v %v", p, err)
	}
	if _, err := e.svc.PreviewRestriction(ctx, restrictionRequest("", "NOWHERE")); !errors.Is(err, usecases.ErrUnknownArea) {
		t.Fatalf("unknown area = %v", err)
	}
}

func TestAFleetAreaIdTheAggregateRefusesIsAnInvalidRestriction(t *testing.T) {
	e := areaEnv(t, area("LONG", tooLong(129), pack))
	_, err := e.svc.RequestRestriction(ctx, restrictionRequest("r-1", "LONG"))
	if !errors.Is(err, usecases.ErrInvalidRestriction) {
		t.Fatalf("err = %v", err)
	}
	if e.openRows() != 0 || len(e.events.All()) != 0 {
		t.Fatal("something was written")
	}
}

func TestTheGuardIndexAnswersWhenTheReadMissedAnOpenRestriction(t *testing.T) {
	k := keyedService(t, nil)
	if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
		t.Fatal(err)
	}
	k.spy.blindToTheOpenArea = true
	if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-2", "PACK-ZONE")); !errors.Is(err, usecases.ErrAreaAlreadyRestricted) {
		t.Fatalf("err = %v", err)
	}
	if _, err := memory.NewRestrictions(k.store).Get(ctx, "r-2"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("the second restriction was written: %v", err)
	}
}

func TestAFailedWriteOfALiftLeavesTheRestrictionRequested(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "PACK-ZONE")
	e.store.FailNext("restrictions")
	if _, err := e.svc.LiftRestriction(ctx, "r-1", "supervisor-1", nil); !errors.Is(err, memory.ErrInjected) {
		t.Fatalf("err = %v", err)
	}
	if st, _ := e.restrictions().Get(ctx, "r-1"); st.Status != arearestriction.Requested || st.Version != 1 {
		t.Fatalf("state = %+v", st)
	}
}

func TestAOneCharacterNameIsValid(t *testing.T) {
	e := decantAreaEnv(t)
	v, err := e.svc.RequestRestriction(ctx, usecases.RestrictionRequest{ID: "i", Area: "PACK-ZONE", Reason: "r", RequestedBy: "s"})
	if err != nil || v.RestrictionID != "i" || v.Reason != "r" || v.RequestedBy != "s" {
		t.Fatalf("view = %+v %v", v, err)
	}
}

func TestTheViewCarriesEveryFieldOfTheState(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "PACK-ZONE")
	repo := e.restrictions()
	st, _ := repo.Get(ctx, "r-1")
	r := arearestriction.Rehydrate(st)
	r.BoundStalled(t0.Add(time.Minute))
	if err := repo.Save(ctx, r.State()); err != nil {
		t.Fatal(err)
	}
	v, _ := e.svc.Restriction(ctx, "r-1")
	if !v.Stalled || v.Cause != arearestriction.CauseClearanceStalled || !v.StalledAt.Equal(t0.Add(time.Minute)) || v.Status != arearestriction.Requested {
		t.Fatalf("stalled view = %+v", v)
	}
	r.BoundClosed(t0.Add(2 * time.Minute))
	if _, err := r.Lift("carol", nil, t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	r.ReopenAnswer(t0.Add(4*time.Minute), arearestriction.AnswerRetryable, "area-not-found")
	r.ReopenAnswer(t0.Add(5*time.Minute), arearestriction.AnswerUnreachable, "unreachable")
	r.CloseAnswer(1, t0.Add(30*time.Second), arearestriction.AnswerAccepted, "")
	if err := repo.Save(ctx, r.State()); err != nil {
		t.Fatal(err)
	}
	got, _ := e.svc.Restriction(ctx, "r-1")
	want := usecases.RestrictionView{RestrictionID: "r-1", Area: "PACK-ZONE", LocationCodes: []string{pack}, Status: arearestriction.Lifting,
		Reason: "jam at the decant", RequestedBy: "supervisor-1", LiftedBy: "carol", RequestedAt: t0, ClearedAt: t0.Add(2 * time.Minute),
		LiftRequestedAt: t0.Add(3 * time.Minute), CloseAttempts: 1, ReopenAttempts: 2, ReopenError: "unreachable"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("view = %+v, want %+v", got, want)
	}
}

func TestTheDefaultsOfTheAreaTunablesAreTheDecisionsOfTheADR(t *testing.T) {
	c := usecases.DefaultConfig()
	if c.AreaCommandRetry != 5*time.Second || c.AreaCloseDeadline != 60*time.Second {
		t.Fatalf("config = %+v", c)
	}
}

func TestARequestThatCannotReadTheOpenOrdersIsRolledBack(t *testing.T) {
	k := keyedService(t, nil)
	k.orders.failOpen = true
	if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := memory.NewRestrictions(k.store).Get(ctx, "r-1"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("the restriction was written: %v", err)
	}
	if _, err := k.svc.PreviewRestriction(ctx, restrictionRequest("", "PACK-ZONE")); !errors.Is(err, errBoom) {
		t.Fatalf("preview = %v", err)
	}
}
