package usecases_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
)

// previewRefusals are the requests the use case refuses: a dry run refuses each with the error of the execution.
func previewRefusals() map[string]usecases.RestrictionRequest {
	with := func(f func(r *usecases.RestrictionRequest)) usecases.RestrictionRequest {
		r := restrictionRequest("r-1", "PACK-ZONE")
		f(&r)
		return r
	}
	return map[string]usecases.RestrictionRequest{
		"blank reason":            with(func(r *usecases.RestrictionRequest) { r.Reason = " \t " }),
		"201-character reason":    with(func(r *usecases.RestrictionRequest) { r.Reason = strings.Repeat("r", 201) }),
		"blank requester":         with(func(r *usecases.RestrictionRequest) { r.RequestedBy = "  " }),
		"control in requester":    with(func(r *usecases.RestrictionRequest) { r.RequestedBy = "a\nb" }),
		"129-character requester": with(func(r *usecases.RestrictionRequest) { r.RequestedBy = strings.Repeat("s", 129) }),
		"101-character id":        with(func(r *usecases.RestrictionRequest) { r.ID = strings.Repeat("😀", 101) }),
		"control in id":           with(func(r *usecases.RestrictionRequest) { r.ID = "r\t1" }),
		"blank area":              with(func(r *usecases.RestrictionRequest) { r.Area = " " }),
		"control in area":         with(func(r *usecases.RestrictionRequest) { r.Area = "PACK\x00ZONE" }),
	}
}

func TestAPreviewRefusesWhatARequestRefusesWithTheSameErrorAndWritesNothing(t *testing.T) {
	for name, req := range previewRefusals() {
		e := decantAreaEnv(t)
		_, perr := e.svc.PreviewRestriction(ctx, req)
		_, rerr := e.svc.RequestRestriction(ctx, req)
		if !errors.Is(perr, usecases.ErrInvalidRestriction) || !errors.Is(rerr, usecases.ErrInvalidRestriction) || perr.Error() != rerr.Error() {
			t.Errorf("%s: preview %v, request %v, want the same invalid area restriction", name, perr, rerr)
		}
		if e.openRows() != 0 || len(areaRestricted(e)) != 0 {
			t.Errorf("%s: wrote something", name)
		}
	}
}

// The request is refused as invalid before its area is looked up, and a preview keeps that order.
func TestAPreviewValidatesBeforeItLooksTheAreaUp(t *testing.T) {
	e := decantAreaEnv(t)
	req := restrictionRequest("r-1", "NOWHERE")
	req.Reason = ""
	for name, call := range map[string]func() error{
		"preview": func() error { _, err := e.svc.PreviewRestriction(ctx, req); return err },
		"request": func() error { _, err := e.svc.RequestRestriction(ctx, req); return err },
	} {
		if err := call(); !errors.Is(err, usecases.ErrInvalidRestriction) || errors.Is(err, usecases.ErrUnknownArea) {
			t.Errorf("%s of an unknown area with a blank reason = %v, want invalid area restriction", name, err)
		}
	}
	req.Reason = "jam"
	if _, err := e.svc.PreviewRestriction(ctx, req); !errors.Is(err, usecases.ErrUnknownArea) {
		t.Errorf("a valid preview of an unknown area = %v, want unknown area", err)
	}
}

// The id is checked only when one is given, and every string is trimmed as the request trims it.
func TestAPreviewChecksTheIDOnlyWhenOneIsGivenAndTrimsEveryString(t *testing.T) {
	e := decantAreaEnv(t)
	for _, id := range []string{"", "   ", " r-1 ", strings.Repeat("a", 100)} {
		req := restrictionRequest(id, " PACK-ZONE ")
		req.Reason, req.RequestedBy = "  jam  ", " supervisor-1 "
		p, err := e.svc.PreviewRestriction(ctx, req)
		if err != nil || p.Area != "PACK-ZONE" {
			t.Errorf("preview with id %q = %+v, %v, want the proposal of PACK-ZONE", id, p, err)
		}
	}
	if _, err := e.svc.RequestRestriction(ctx, restrictionRequest("", "PACK-ZONE")); !errors.Is(err, usecases.ErrInvalidRestriction) {
		t.Errorf("a request without an id = %v, want invalid area restriction", err)
	}
}
