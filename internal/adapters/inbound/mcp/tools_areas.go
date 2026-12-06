package mcp

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// RestrictionWrites is the write seam of the two authority L3 tools (ADR 0010): the area restriction use cases
// and their dry run. *usecases.Service implements it; the adapter holds nothing else that can write.
type RestrictionWrites interface {
	RequestRestriction(ctx context.Context, req usecases.RestrictionRequest) (usecases.RestrictionView, error)
	LiftRestriction(ctx context.Context, id, requestedBy string, via *arearestriction.InitiatedBy) (usecases.RestrictionView, error)
	Restriction(ctx context.Context, id string) (usecases.RestrictionView, error)
	PreviewRestriction(ctx context.Context, req usecases.RestrictionRequest) (usecases.RestrictionPreview, error)
}

type requestAreaRestrictionInput struct {
	Area          string `json:"area" jsonschema:"the automation area's name in the material-flow layout, e.g. RACK_FACE"`
	Reason        string `json:"reason" jsonschema:"why automation must stay out, 1 to 200 characters"`
	RequestedBy   string `json:"requestedBy" jsonschema:"the supervisor who asked for the restriction"`
	RestrictionID string `json:"restrictionId,omitempty" jsonschema:"required to execute, checked on a dry run when given: the caller-minted restriction id (1 to 100 characters, no control characters); a retry of the same id answers the same restriction"`
	DryRun        *bool  `json:"dryRun,omitempty" jsonschema:"optional: absent or true only previews the proposal (refusing what an execution would refuse) and changes nothing; false executes it after a human approved it"`
	ProposalID    string `json:"proposalId,omitempty" jsonschema:"optional: the proposal the human approved, stamped into the events"`
	ApprovedBy    string `json:"approvedBy,omitempty" jsonschema:"optional: who approved the proposal, stamped into the events"`
	AgentID       string `json:"agentId,omitempty" jsonschema:"optional: the calling agent's id, stamped into the events"`
}

type liftAreaRestrictionInput struct {
	RestrictionID string `json:"restrictionId" jsonschema:"the restriction id to lift"`
	RequestedBy   string `json:"requestedBy" jsonschema:"the supervisor who asks to lift"`
	DryRun        *bool  `json:"dryRun,omitempty" jsonschema:"optional: absent or true only shows the restriction as it is now (refusing what an execution would refuse) and changes nothing; false lifts it after a human approved it"`
	ProposalID    string `json:"proposalId,omitempty" jsonschema:"optional: the proposal the human approved, stamped into the events"`
	ApprovedBy    string `json:"approvedBy,omitempty" jsonschema:"optional: who approved the proposal, stamped into the events"`
	AgentID       string `json:"agentId,omitempty" jsonschema:"optional: the calling agent's id, stamped into the events"`
}

// registerAreaTools adds the two authority L3 tools (ADR 0010), each annotated not read-only, idempotent, not
// destructive and closed-world (the literals inlined per tool so the static authority sensor proves ReadOnlyHint).
func (d Deps) registerAreaTools(server *mcp.Server) {
	closedWorld, no := false, false
	addTool(server, &mcp.Tool{Name: "request_area_restriction",
		Description: "Request that automation stay out of an automation area so a person may enter (closes the bound fleet area " +
			"through amr-fleet-control, refuses new transport requests to or from the area with DESTINATION_UNREACHABLE, holds legs " +
			"not yet handed over and cancels accepted legs that have not picked up). Authority L3: dry_run (default) previews and refuses " +
			"what an execution refuses; dry_run false executes after a human approved the proposal. Not a safety function: a person is protected by the " +
			"robot's own safety-rated scanner and stop circuit.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &closedWorld},
		Meta:        authorityMeta(authorityL3)}, d.requestAreaRestriction)
	addTool(server, &mcp.Tool{Name: "lift_area_restriction",
		Description: "Lift an area restriction: asks amr-fleet-control to reopen the area; automation flows again when it confirmed. " +
			"Authority L3: dry_run (default) shows the restriction as it is now and refuses what an execution refuses; dry_run false lifts it after a human approved. " +
			"Idempotent by state: lifting a restriction that is lifting or lifted answers it unchanged. Not a safety function: a " +
			"person is protected by the robot's own safety-rated scanner and stop circuit.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &closedWorld},
		Meta:        authorityMeta(authorityL3)}, d.liftAreaRestriction)
}

// dryRun is true unless the caller said false: a missing value never executes.
func dryRun(v *bool) bool { return v == nil || *v }

func (d Deps) requestAreaRestriction(ctx context.Context, in requestAreaRestrictionInput) (areaToolOutput, error) {
	area, err := requiredID("area", in.Area)
	if err != nil {
		return areaToolOutput{}, err
	}
	via, err := attribution(in.ProposalID, in.ApprovedBy, in.AgentID)
	if err != nil {
		return areaToolOutput{}, err
	}
	id := strings.TrimSpace(in.RestrictionID)
	if dryRun(in.DryRun) {
		p, err := d.Writes.PreviewRestriction(ctx, usecases.RestrictionRequest{ID: id, Area: area, Reason: in.Reason, RequestedBy: in.RequestedBy})
		if err != nil {
			return areaToolOutput{}, mapError(ctx, err)
		}
		return areaToolOutput{DryRun: true, Proposal: toProposal(p)}, nil
	}
	if id == "" {
		return areaToolOutput{}, toolError("invalid-argument", "restrictionId is required to execute")
	}
	v, err := d.Writes.RequestRestriction(ctx, usecases.RestrictionRequest{ID: id, Area: area, Reason: in.Reason,
		RequestedBy: in.RequestedBy, InitiatedBy: via})
	if err != nil {
		return areaToolOutput{}, mapError(ctx, err)
	}
	return areaToolOutput{Restriction: toRestriction(v)}, nil
}

func (d Deps) liftAreaRestriction(ctx context.Context, in liftAreaRestrictionInput) (areaToolOutput, error) {
	id, err := requiredID("restrictionId", in.RestrictionID)
	if err != nil {
		return areaToolOutput{}, err
	}
	by, err := requiredID("requestedBy", in.RequestedBy)
	if err != nil {
		return areaToolOutput{}, err
	}
	via, err := attribution(in.ProposalID, in.ApprovedBy, in.AgentID)
	if err != nil {
		return areaToolOutput{}, err
	}
	if dryRun(in.DryRun) {
		if err := requesterIsAName(by); err != nil {
			return areaToolOutput{}, mapError(ctx, err)
		}
		v, err := d.Writes.Restriction(ctx, id)
		if err != nil {
			return areaToolOutput{}, mapError(ctx, err)
		}
		return areaToolOutput{DryRun: true, Restriction: toRestriction(v)}, nil
	}
	v, err := d.Writes.LiftRestriction(ctx, id, by, via)
	if err != nil {
		return areaToolOutput{}, mapError(ctx, err)
	}
	return areaToolOutput{Restriction: toRestriction(v)}, nil
}

// requesterIsAName is the check a lift makes of its requester (already trimmed) before anything else: the rule of a
// restriction request (1 to 128 characters, no control character), so that a dry run of a lift refuses the requester an
// execution refuses.
func requesterIsAName(by string) error {
	return usecases.RestrictionRequest{ID: "-", Area: "-", Reason: "-", RequestedBy: by}.Validate()
}

// attribution is the InitiatedBy an agent write is stamped with: always via "mcp", plus the approval the caller names.
// Each name is trimmed, at most 128 characters and free of control characters: it becomes data on the events.
func attribution(proposalID, approvedBy, agentID string) (*arearestriction.InitiatedBy, error) {
	via := &arearestriction.InitiatedBy{Via: "mcp"}
	for _, f := range []struct {
		name string
		in   string
		out  *string
	}{{"proposalId", proposalID, &via.ProposalID}, {"approvedBy", approvedBy, &via.ApprovedBy}, {"agentId", agentID, &via.AgentID}} {
		v := strings.TrimSpace(f.in)
		if utf8.RuneCountInString(v) > arearestriction.MaxIDLength || strings.ContainsFunc(v, unicode.IsControl) {
			return nil, toolError("invalid-argument", f.name+" must be at most 128 characters and hold no control character")
		}
		*f.out = v
	}
	return via, nil
}
