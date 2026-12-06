package amr

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	closuresPath = "/fleets/{fleetId}/area-closures"
	reopenPath   = "/fleets/{fleetId}/area-closures/{closureId}/reopening"
)

func jsonFields(v any) []string {
	var out []string
	rt := reflect.TypeOf(v)
	for i := 0; i < rt.NumField(); i++ {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		out = append(out, name)
	}
	return out
}

func TestTheAreaClosureRequestMatchesThePinnedOpenAPI(t *testing.T) {
	doc := pinnedOpenAPI(t)
	if id := get(doc, "paths", closuresPath, "post", "operationId"); id != "requestAreaClosure" {
		t.Fatalf("POST %s is %v, want requestAreaClosure", closuresPath, id)
	}
	if ref := get(doc, "paths", closuresPath, "post", "requestBody", "content", "application/json", "schema", "$ref"); ref != "#/components/schemas/AreaClosureRequest" {
		t.Fatalf("POST %s takes %v, want an AreaClosureRequest", closuresPath, ref)
	}
	schema, _ := get(doc, "components", "schemas", "AreaClosureRequest").(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	ours := jsonFields(areaClosureRequest{})
	for _, name := range ours {
		if _, ok := props[name]; !ok {
			t.Fatalf("we send %q, AreaClosureRequest has no such property", name)
		}
	}
	required, _ := schema["required"].([]any)
	if len(required) == 0 {
		t.Fatal("AreaClosureRequest names no required property: the pin changed shape")
	}
	for _, r := range required {
		if !slices.Contains(ours, r.(string)) {
			t.Fatalf("AreaClosureRequest requires %v, we never send it", r)
		}
	}
}

func TestTheAreaClosureAnswerWeDecodeMatchesThePinnedOpenAPI(t *testing.T) {
	doc := pinnedOpenAPI(t)
	if id := get(doc, "paths", reopenPath, "post", "operationId"); id != "reopenAreaClosure" {
		t.Fatalf("POST %s is %v, want reopenAreaClosure", reopenPath, id)
	}
	schema, _ := get(doc, "components", "schemas", "AreaClosure").(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	for _, name := range jsonFields(areaClosure{}) {
		if _, ok := props[name]; !ok {
			t.Fatalf("we decode %q, AreaClosure has no such property", name)
		}
	}
	if required, _ := schema["required"].([]any); !slices.Contains(required, any("closure_id")) {
		t.Fatalf("AreaClosure.required = %v: acceptedClosure treats a 2xx without closure_id as unreachable", required)
	}
	for _, c := range []struct{ path, status string }{{closuresPath, "202"}, {reopenPath, "200"}} {
		ref := get(doc, "paths", c.path, "post", "responses", c.status, "content", "application/json", "schema", "$ref")
		if ref != "#/components/schemas/AreaClosure" {
			t.Fatalf("POST %s %s answers %v, want an AreaClosure", c.path, c.status, ref)
		}
	}
}
