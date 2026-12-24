package mcp

import (
	"context"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// fuzzWrites is a never-failing write seam that records the calls that reach it.
type fuzzWrites struct {
	requests []usecases.RestrictionRequest
	lifts    []*arearestriction.InitiatedBy
	liftIDs  []string
}

func (f *fuzzWrites) RequestRestriction(_ context.Context, req usecases.RestrictionRequest) (usecases.RestrictionView, error) {
	f.requests = append(f.requests, req)
	return usecases.RestrictionView{}, nil
}

func (f *fuzzWrites) LiftRestriction(_ context.Context, id, _ string, via *arearestriction.InitiatedBy) (usecases.RestrictionView, error) {
	f.liftIDs, f.lifts = append(f.liftIDs, id), append(f.lifts, via)
	return usecases.RestrictionView{}, nil
}

func (f *fuzzWrites) Restriction(context.Context, string) (usecases.RestrictionView, error) {
	return usecases.RestrictionView{}, nil
}

func (f *fuzzWrites) PreviewRestriction(context.Context, usecases.RestrictionRequest) (usecases.RestrictionPreview, error) {
	return usecases.RestrictionPreview{}, nil
}

// cleanName is the rule every name that becomes event data follows: at most 128 runes, no control character.
func cleanName(s string) bool {
	return utf8.RuneCountInString(s) <= arearestriction.MaxIDLength && !strings.ContainsFunc(s, unicode.IsControl)
}

// FuzzAreaToolArguments: for any arguments of the two authority L3 tools, with never-failing use cases:
//   - the only refusal is an invalid-argument tool error (never a panic, never another slug);
//   - a call that is not an explicit dryRun=false NEVER reaches a write (absent or true only previews);
//   - an executed write carries a trimmed, non-empty restriction id and an attribution that is via "mcp", trimmed,
//     at most 128 runes and free of control characters.
func FuzzAreaToolArguments(f *testing.F) {
	f.Add("RACK_FACE", "maintenance", "sup-1", "r-1", "p-1", "alice", "agent-7", uint8(2), false)
	f.Add("RACK_FACE", "maintenance", "sup-1", "r-1", "", "", "", uint8(0), false)
	f.Add(" GTP ", "", "sup", " r ", "", "", "", uint8(1), false)
	f.Add("", "x", "sup", "", "", "", "", uint8(2), false)
	f.Add("A", "x", "s", "r-1", "p\x00", "a", "b", uint8(2), true)
	f.Add("A", "x", "s\tx", "r-1", "p", strings.Repeat("é", 129), "b", uint8(2), true)
	f.Fuzz(func(t *testing.T, area, reason, by, restrictionID, proposalID, approvedBy, agentID string, dryMode uint8, lift bool) {
		w := &fuzzWrites{}
		d := Deps{Writes: w}
		var dry *bool
		switch dryMode % 3 {
		case 1:
			v := true
			dry = &v
		case 2:
			v := false
			dry = &v
		}
		var err error
		if lift {
			_, err = d.liftAreaRestriction(context.Background(), liftAreaRestrictionInput{RestrictionID: restrictionID, RequestedBy: by,
				DryRun: dry, ProposalID: proposalID, ApprovedBy: approvedBy, AgentID: agentID})
		} else {
			_, err = d.requestAreaRestriction(context.Background(), requestAreaRestrictionInput{Area: area, Reason: reason, RequestedBy: by,
				RestrictionID: restrictionID, DryRun: dry, ProposalID: proposalID, ApprovedBy: approvedBy, AgentID: agentID})
		}
		if err != nil && !strings.HasPrefix(err.Error(), "invalid-argument: ") {
			t.Fatalf("a refusal that is not invalid-argument: %v", err)
		}
		if writes := len(w.requests) + len(w.lifts); writes > 0 && (dry == nil || *dry) {
			t.Fatalf("a dry run (dryRun=%v) reached %d writes", dry, writes)
		}
		checkExecutedWrite(t, w, err)
	})
}

func checkExecutedWrite(t *testing.T, w *fuzzWrites, err error) {
	t.Helper()
	var vias []*arearestriction.InitiatedBy
	var ids []string
	for _, r := range w.requests {
		vias, ids = append(vias, r.InitiatedBy), append(ids, r.ID)
	}
	vias, ids = append(vias, w.lifts...), append(ids, w.liftIDs...)
	if err != nil && len(ids) > 0 {
		t.Fatalf("a refused call still wrote: %v", err)
	}
	for i, via := range vias {
		if ids[i] == "" || ids[i] != strings.TrimSpace(ids[i]) {
			t.Fatalf("an executed write carries the id %q", ids[i])
		}
		if via == nil || via.Via != "mcp" || !cleanName(via.ProposalID) || !cleanName(via.ApprovedBy) || !cleanName(via.AgentID) ||
			via.ProposalID != strings.TrimSpace(via.ProposalID) || via.ApprovedBy != strings.TrimSpace(via.ApprovedBy) || via.AgentID != strings.TrimSpace(via.AgentID) {
			t.Fatalf("an executed write carries the attribution %+v", via)
		}
	}
}
