package http

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
)

// unnamedRequester is who a lift is attributed to when the caller names nobody: the domain refuses a lift without
// a requester, and the optional body may leave it out.
const unnamedRequester = "unspecified"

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
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	by := strings.TrimSpace(body.RequestedBy)
	if by == "" {
		by = unnamedRequester
	}
	view, err := s.Service.LiftRestriction(r.Context(), id, by, nil)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toRestriction(view))
}

// decodeOptionalJSON decodes a body that may be absent: an empty body leaves dest as it is; anything else is
// decoded strictly, as decodeJSON does.
func decodeOptionalJSON(r *http.Request, dest any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		return errMalformedRequest
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil || !atEOF(dec) {
		return errMalformedRequest
	}
	return nil
}
