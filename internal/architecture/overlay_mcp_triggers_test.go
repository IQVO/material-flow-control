package architecture

// The interaction map names the MCP tools that raise a published fact. Its triggers must be the tool names of the registry
// golden, so a renamed tool or a trigger that names a tool that does not exist fails here, before a release does.

import (
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// wantMCPTriggers are the interaction rows that carry an MCP trigger, and the tool each one names.
var wantMCPTriggers = map[string]string{
	"service-publish-area-restricted":                   "request_area_restriction",
	"service-publish-area-restricted-analytics":         "request_area_restriction",
	"service-publish-area-restriction-lifted":           "lift_area_restriction",
	"service-publish-area-restriction-lifted-analytics": "lift_area_restriction",
}

func TestTheOverlayMCPTriggersNameTheL3ToolsOfTheRegistry(t *testing.T) {
	var doc struct {
		Interactions []struct {
			ID       string `yaml:"id"`
			Business struct {
				Triggers []struct {
					Kind, Via, Ref string
				} `yaml:"triggers"`
			} `yaml:"business"`
		} `yaml:"interactions"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, "system/interactions.overlay.yaml")), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, i := range doc.Interactions {
		for _, tr := range i.Business.Triggers {
			if tr.Via == "mcp" {
				got[i.ID] = tr.Ref
			}
		}
	}
	if !reflect.DeepEqual(got, wantMCPTriggers) {
		t.Fatalf("MCP triggers = %v, want %v", got, wantMCPTriggers)
	}
	var tools []struct {
		Name string            `yaml:"name"`
		Meta map[string]string `yaml:"_meta"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, "internal/adapters/inbound/mcp/testdata/tool_registry.golden.json")), &tools); err != nil {
		t.Fatal(err)
	}
	l3 := map[string]bool{}
	for _, tool := range tools {
		if tool.Meta["com.warehouse/authority"] == "L3" {
			l3[tool.Name] = true
		}
	}
	named := map[string]bool{}
	for _, ref := range got {
		named[ref] = true
	}
	if !reflect.DeepEqual(named, l3) {
		t.Fatalf("the triggers name the tools %v, the registry's L3 tools are %v", named, l3)
	}
}
