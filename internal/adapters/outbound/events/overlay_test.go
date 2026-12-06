package events_test

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The interaction map names every published type on both topics (the builder's coverage rule reads it).
func TestTheInteractionMapCoversEveryPublishedTypeOnBothTopics(t *testing.T) {
	b, err := os.ReadFile("../../../../system/interactions.overlay.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Interactions []struct {
			Technology string `yaml:"technology"`
			Operation  struct {
				Event struct {
					Channel string `yaml:"channel"`
					Type    string `yaml:"type"`
				} `yaml:"event"`
			} `yaml:"operation"`
			Business struct {
				Capability string `yaml:"capability"`
			} `yaml:"business"`
		} `yaml:"interactions"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, i := range doc.Interactions {
		if i.Technology == "event.publish" {
			seen[i.Operation.Event.Channel+" "+i.Operation.Event.Type] = i.Business.Capability
		}
	}
	for name := range areaFactReasons {
		for _, ch := range []string{"warehouse.material-flow-control.events", "warehouse.material-flow-control.analytics"} {
			if c := seen[ch+" "+arType+name]; !strings.HasPrefix(c, "flow.area-restriction") {
				t.Errorf("%s on %s: capability %q", name, ch, c)
			}
		}
	}
	if len(seen) != 24 {
		t.Errorf("%d published interactions, want 24 (12 types, 2 topics)", len(seen))
	}
}
