package a2a

import (
	"bytes"
	"encoding/json"
	"testing"
)

// FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted
// document is one JSON value (trailing data, including a stray closing bracket, is never accepted),
// or empty (documented: an absent document decodes as the empty object). An accepted document carries
// no key but the destination's exact json names.
func FuzzDecodeStrictAcceptsOnlyOneJSONValue(f *testing.F) {
	for _, s := range []string{``, `{}`, `{"a":1}`, `{} {}`, `{}}`, `{}]`, `[1]`, `null`, `{"a":`, " \f", `{"transportRequestId":"x"}`, `{"TransportRequestID":"x"}`, `{"transportrequestid":"x"}`, `{"view":"container","containerId":"x"}`, `{"View":"container"}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var dst trackArgs // a struct, as every caller passes: exactKeys reflects over the destination's fields
		if err := decodeStrict(raw, &dst); err != nil {
			return
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			return
		}
		if !json.Valid(raw) {
			t.Fatalf("decodeStrict accepted invalid JSON %q", raw)
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &keys); err != nil { // an accepted non-object (null) has no keys to check
			return
		}
		for k := range keys {
			if k != "view" && k != "transportRequestId" && k != "containerId" {
				t.Fatalf("decodeStrict accepted the key %q, which is not a json name of the destination: %q", k, raw)
			}
		}
	})
}
