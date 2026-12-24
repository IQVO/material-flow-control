package http_test

import (
	"os"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// What the contract says the area restriction bodies must hold is what the handlers refuse to go without: a lift
// names who asks, and a restriction id is capped at 100 characters (the path id keeps the 128 of the Id schema).
func TestTheOpenAPIRequiresTheLiftBodyAndItsRequester(t *testing.T) {
	raw, err := os.ReadFile("../../../../apis/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Required bool `yaml:"required"`
			} `yaml:"requestBody"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]struct {
				Required   []string `yaml:"required"`
				Properties map[string]struct {
					MaxLength int `yaml:"maxLength"`
				} `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if !spec.Paths["/area-restrictions/{restrictionId}/lifting"]["post"].RequestBody.Required || !spec.Paths["/area-restrictions"]["post"].RequestBody.Required {
		t.Fatal("the request bodies of the restriction and of the lift must be required")
	}
	if got := spec.Components.Schemas["LiftingRequest"].Required; !reflect.DeepEqual(got, []string{"requested_by"}) {
		t.Fatalf("LiftingRequest requires %v, want [requested_by]", got)
	}
	if got := spec.Components.Schemas["AreaRestrictionRequest"].Properties["restriction_id"].MaxLength; got != 100 {
		t.Fatalf("restriction_id maxLength = %d, want 100", got)
	}
}
