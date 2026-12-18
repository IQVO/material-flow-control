package a2a

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

// FuzzParseSkillRequest: any text part either becomes a request that names a skill or a 400
// malformed-skill-request problem; never a panic, never a request without a skill.
func FuzzParseSkillRequest(f *testing.F) {
	for _, s := range []string{``, `{}`, `{"skill":"transport_status","arguments":{"transportRequestId":"task-1.1"}}`, `{"skill":""}`,
		`{"skill":"x"} {}`, `{"skill":"x","extra":1}`, `{"Skill":"x"}`, `[]`, `null`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		ec := &a2asrv.ExecutorContext{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(raw))}
		req, prob := parseSkillRequest(ec)
		switch {
		case prob == nil && req.Skill == "":
			t.Fatalf("parseSkillRequest(%q) accepted a request without a skill", raw)
		case prob != nil && (prob.Status != 400 || prob.Code != "malformed-skill-request"):
			t.Fatalf("parseSkillRequest(%q) problem %d %s, want 400 malformed-skill-request", raw, prob.Status, prob.Code)
		}
	})
}

var fuzzedSkills = []string{skillTransportStatus, skillContainerPosition, skillStationQueue, skillSubsystemCapacity, skillEquipmentUnits, "not_a_skill"}

// FuzzSkillArguments: whatever the arguments document, a skill answers either data (valid JSON and a summary) or a
// 400 problem (404 for an id the reads do not know); never the 500 internal-error fallback, never a panic.
func FuzzSkillArguments(f *testing.F) {
	for i, s := range []string{``, `{}`, `{"transportRequestId":"task-1.1"}`, `{"containerId":" TOTE-1 "}`, `{"stationId":"ST1"}`, `{"asrsId":"ASRS1"}`,
		`{"stationId":"ST1","extra":true}`, `{"StationID":"ST1"}`, `[]`, `null`, `{"stationId":["ST1"]}`} {
		f.Add(uint8(i), []byte(s))
	}
	deps := Deps{Reads: fakeReads{}}
	f.Fuzz(func(t *testing.T, skillIdx uint8, args []byte) {
		skill := fuzzedSkills[int(skillIdx)%len(fuzzedSkills)]
		dto, prob := run(context.Background(), deps, skillRequest{Skill: skill, Arguments: json.RawMessage(args)})
		if prob != nil {
			if prob.Status != 400 && prob.Status != 404 {
				t.Fatalf("%s(%q) problem %d %s: %s, want 400 or 404", skill, args, prob.Status, prob.Code, prob.Detail)
			}
			return
		}
		if b, err := json.Marshal(dto); err != nil || !json.Valid(b) || dto.summary == "" {
			t.Fatalf("%s(%q) answered data %v that does not marshal (%v) or has no summary %q", skill, args, dto.value, err, dto.summary)
		}
	})
}
