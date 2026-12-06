package events_test

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var areaFactReasons = map[string]string{
	"AreaRestricted":         "fulfillment-execution",
	"AreaClearedForEntry":    "fulfillment-execution",
	"AreaRestrictionLifted":  "fulfillment-execution",
	"AreaEntryRevoked":       "exception-management",
	"AreaRestrictionStalled": "exception-management",
}

type areaSpec struct {
	Channels map[string]struct {
		Messages map[string]any `yaml:"messages"`
	} `yaml:"channels"`
	Operations map[string]struct {
		Action  string `yaml:"action"`
		Channel struct {
			Ref string `yaml:"$ref"`
		} `yaml:"channel"`
	} `yaml:"operations"`
	Components struct {
		Messages map[string]struct {
			ContentType string `yaml:"contentType"`
			Reason      string `yaml:"x-no-consumer-reason"`
			Description string `yaml:"description"`
		} `yaml:"messages"`
		Schemas map[string]struct {
			AllOf []struct {
				Properties struct {
					Data struct {
						Required   []string       `yaml:"required"`
						Properties map[string]any `yaml:"properties"`
					} `yaml:"data"`
				} `yaml:"properties"`
			} `yaml:"allOf"`
		} `yaml:"schemas"`
	} `yaml:"components"`
}

func loadAreaSpec(t *testing.T) areaSpec {
	t.Helper()
	b, err := os.ReadFile("../../../../apis/asyncapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc areaSpec
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// Every published message without a consumer says so natively and names the consumer that is intended: the
// ecosystem's orphan-events sensor reads this extension.
func TestEveryAreaRestrictionMessageNamesItsIntendedConsumer(t *testing.T) {
	doc := loadAreaSpec(t)
	for name, consumer := range areaFactReasons {
		m, ok := doc.Components.Messages[name]
		if !ok || !strings.HasPrefix(m.Reason, "pending: "+consumer) || m.ContentType != "application/cloudevents+json" {
			t.Errorf("%s: contentType %q x-no-consumer-reason %q, want one starting %q", name, m.ContentType, m.Reason, "pending: "+consumer)
		}
	}
}

func TestTheAreaRestrictionMessagesAreOnBothChannelsAndSentByAnOperation(t *testing.T) {
	doc := loadAreaSpec(t)
	for name := range areaFactReasons {
		for _, ch := range []string{"materialFlowControlEvents", "materialFlowControlAnalytics"} {
			if _, ok := doc.Channels[ch].Messages[name]; !ok {
				t.Errorf("%s is not on channel %s", name, ch)
			}
		}
		op, ok := doc.Operations["publish"+name]
		if !ok || op.Action != "send" || op.Channel.Ref != "#/channels/materialFlowControlEvents" {
			t.Errorf("operation publish%s = %+v", name, op)
		}
	}
}

// The wire schema of each fact declares exactly the keys the encoder writes, and the location list is required.
func TestTheAreaRestrictionSchemasRequireTheLocationCodesAndNameTheAreaFields(t *testing.T) {
	doc := loadAreaSpec(t)
	for name := range areaFactReasons {
		s := doc.Components.Schemas[name+"Event"]
		if len(s.AllOf) != 2 {
			t.Fatalf("%sEvent: allOf = %d entries", name, len(s.AllOf))
		}
		d := s.AllOf[1].Properties.Data
		for _, k := range []string{"restriction_id", "area", "location_codes"} {
			if _, ok := d.Properties[k]; !ok || !contains(d.Required, k) {
				t.Errorf("%sEvent: %s is not declared and required", name, k)
			}
		}
	}
	if !strings.Contains(doc.Components.Messages["AreaClearedForEntry"].Description, "a person is protected by the robot's own safety-rated scanner and stop circuit") {
		t.Error("AreaClearedForEntry lacks the non-safety wording")
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
