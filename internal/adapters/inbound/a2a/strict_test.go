package a2a

import (
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// carry (Task 21 review): decodeStrict accepted a stray closing delimiter after the document (dec.More is false
// on `}` and `]`) and encoding/json's case-insensitive key match (`StationID` filled stationId). Both are refused.
func TestStrictDecodingRefusesTrailingDelimitersAndCaseFoldedKeys(t *testing.T) {
	client := agent(t, fakeReads{})
	for name, c := range map[string]struct {
		part *a2a.Part
		want string
	}{
		"a trailing }":              {a2a.NewTextPart(`{"skill":"capacity_and_queues","arguments":{"view":"station_queue","stationId":"ST1"}}}`), "malformed-skill-request"},
		"a trailing ]":              {a2a.NewTextPart(`{"skill":"capacity_and_queues","arguments":{"view":"station_queue","stationId":"ST1"}}]`), "malformed-skill-request"},
		"a case-folded argument":    {skill("capacity_and_queues", map[string]any{"view": "station_queue", "StationID": "ST1"}), "invalid-argument"},
		"a case-folded request key": {a2a.NewDataPart(map[string]any{"Skill": "capacity_and_queues", "arguments": map[string]any{"view": "station_queue", "stationId": "ST1"}}), "malformed-skill-request"},
		"case-folded arguments key": {a2a.NewDataPart(map[string]any{"skill": "capacity_and_queues", "Arguments": map[string]any{"view": "station_queue", "stationId": "ST1"}}), "malformed-skill-request"},
	} {
		if env, _ := send(t, client, c.part); problemCode(env) != c.want || env["data"] != nil {
			t.Errorf("%s: envelope %v, want only the %s problem", name, env, c.want)
		}
	}
}

func TestStrictDecodingStillAcceptsTheExactKeys(t *testing.T) {
	for name, raw := range map[string]string{
		"exact keys":         `{"view":"station_queue","stationId":"ST1"}`,
		"trailing blanks":    "{\"view\":\"station_queue\",\"stationId\":\"ST1\"} \n\t",
		"empty arguments":    ``,
		"null arguments":     `null`,
		"an empty object":    `{}`,
		"insignificant keys": `{ "view" : "station_queue", "stationId" : "ST1" }`,
	} {
		var args capacityArgs
		if err := decodeStrict([]byte(raw), &args); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
