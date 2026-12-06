package http

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
)

func (s *Server) handleRequestRestriction(w http.ResponseWriter, r *http.Request) {
	var body areaRestrictionRequestBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	view, err := s.Service.RequestRestriction(r.Context(), usecases.RestrictionRequest{ID: body.RestrictionID, Area: body.Area,
		Reason: body.Reason, RequestedBy: body.RequestedBy})
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Location", "/area-restrictions/"+url.PathEscape(view.RestrictionID))
	writeJSON(w, http.StatusAccepted, toRestriction(view))
}

func (s *Server) handleGetRestriction(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "restrictionId")
	if err != nil {
		writeError(w, r, err)
		return
	}
	view, err := s.Service.Restriction(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toRestriction(view))
}

// handleListRestrictions lists the open restrictions in area-name order; open may be absent or true.
func (s *Server) handleListRestrictions(w http.ResponseWriter, r *http.Request) {
	if v := r.URL.Query()["open"]; len(v) > 1 || len(v) == 1 && v[0] != "true" {
		writeError(w, r, fmt.Errorf("%w: open may only be true", errInvalidParameter))
		return
	}
	views, err := s.Service.OpenRestrictions(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toRestrictions(views))
}

func (s *Server) handleLiftRestriction(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "restrictionId")
	if err != nil {
		writeError(w, r, err)
		return
	}
	var body liftingRequestBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	view, err := s.Service.LiftRestriction(r.Context(), id, body.RequestedBy, nil)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toRestriction(view))
}
