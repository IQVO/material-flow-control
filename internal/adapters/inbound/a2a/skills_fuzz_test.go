package a2a

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

// FuzzParseSkillRequest: any text part either becomes a request that names a skill or a 400
// malformed-skill-request problem; never a panic, never a request without a skill.
func FuzzParseSkillRequest(f *testing.F) {
	for _, s := range []string{``, `{}`, `{"skill":"track_movement","arguments":{"view":"transport","transportRequestId":"task-1.1"}}`, `{"skill":""}`,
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

var fuzzedSkills = []string{skillTrackMovement, skillCapacityAndQueues, "not_a_skill"}

// FuzzSkillArguments: whatever the arguments document, a skill answers either data (valid JSON and a summary) or a
// 400 problem (404 for an id the reads do not know); never the 500 internal-error fallback, never a panic.
func FuzzSkillArguments(f *testing.F) {
	for i, s := range []string{``, `{}`, `{"view":"transport","transportRequestId":"task-1.1"}`, `{"view":"container","containerId":" TOTE-1 "}`,
		`{"view":"station_queue","stationId":"ST1"}`, `{"view":"asrs_units","asrsId":"ASRS1"}`, `{"view":"subsystem_capacity"}`,
		`{"view":"station_queue","stationId":"ST1","extra":true}`, `{"view":"station_queue","StationID":"ST1"}`, `{"view":"Station_Queue","stationId":"ST1"}`,
		`{"view":"container","stationId":"ST1"}`, `{"view":"subsystem_capacity","asrsId":"ASRS1"}`, `{"view":7}`, `[]`, `null`, `{"view":"station_queue","stationId":["ST1"]}`} {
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

// FuzzViewEnum: a view outside the skill's enum is always a 400 invalid-argument problem that lists the allowed
// values and never echoes the caller's text; an enum value never answers a 500.
func FuzzViewEnum(f *testing.F) {
	for _, v := range []string{"", "transport", "container", "station_queue", "subsystem_capacity", "asrs_units", "TRANSPORT", " transport", "transport\x00"} {
		f.Add(v)
	}
	deps := Deps{Reads: fakeReads{}}
	enums := map[string][]string{skillTrackMovement: {"transport", "container"}, skillCapacityAndQueues: {"station_queue", "subsystem_capacity", "asrs_units"}}
	f.Fuzz(func(t *testing.T, view string) {
		args, _ := json.Marshal(map[string]string{"view": view})
		for skill, allowed := range enums {
			_, prob := run(context.Background(), deps, skillRequest{Skill: skill, Arguments: args})
			if prob != nil && prob.Status == 500 {
				t.Fatalf("%s view %q answered a 500: %s", skill, view, prob.Detail)
			}
			if slices.Contains(allowed, view) {
				continue
			}
			want := "view must be one of " + strings.Join(allowed, ", ")
			if view == "" {
				want = "view is required (one of " + strings.Join(allowed, ", ") + ")"
			}
			if prob == nil || prob.Code != "invalid-argument" || prob.Status != 400 || prob.Detail != want {
				t.Fatalf("%s view %q = %+v, want an invalid-argument problem without the echoed view", skill, view, prob)
			}
		}
	})
}
