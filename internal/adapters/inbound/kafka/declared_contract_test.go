package kafka

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func ourAsyncAPI(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile("../../../../apis/asyncapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// consumedSources is each source the consumers read: its topic, its dispatch table, its pinned contract and the
// operation id the pin gives the receiving operation.
var consumedSources = []struct {
	name, topic, pin, operation string
	handlers                    func(Facts) map[string]HandlerFunc
}{
	{"asrs-control", AsrsTopic, "asrs-control.asyncapi.yaml", "receiveAsrsControlEvents", AsrsHandlers},
	{"amr-fleet-control", AmrTopic, "amr-fleet-control.asyncapi.yaml", "receiveAmrFleetControlEvents", AmrHandlers},
}

// A receiving operation lists exactly the messages of its channel: a message left out of the list is a type the
// catalog does not see us consume.
func TestEveryReceivingOperationListsExactlyTheMessagesOfItsChannel(t *testing.T) {
	doc := ourAsyncAPI(t)
	for _, src := range consumedSources {
		key, _ := declaredTypes(t, doc, src.topic)
		channel, _ := get(doc, "channels", key, "messages").(map[string]any)
		var want []string
		for name := range channel {
			want = append(want, "#/channels/"+key+"/messages/"+name)
		}
		ops, _ := doc["operations"].(map[string]any)
		op, _ := ops[src.operation].(map[string]any)
		var got []string
		for _, m := range op["messages"].([]any) {
			ref, _ := m.(map[string]any)["$ref"].(string)
			got = append(got, ref)
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s lists %v, its channel %s holds %v", src.operation, got, key, want)
		}
	}
}

// restatedRequired is the data.required list our contract restates for the consumed type.
func restatedRequired(t *testing.T, doc map[string]any, topic, typ string) []string {
	t.Helper()
	key, _ := declaredTypes(t, doc, topic)
	msgs, _ := get(doc, "channels", key, "messages").(map[string]any)
	for _, m := range msgs {
		msg := refd(doc, m)
		if payloadTypeConst(doc, msg) != typ {
			continue
		}
		for _, part := range refd(doc, msg["payload"])["allOf"].([]any) {
			if req, ok := get(part, "properties", "data", "required").([]any); ok {
				out := make([]string, len(req))
				for i, r := range req {
					out[i], _ = r.(string)
				}
				slices.Sort(out)
				return out
			}
		}
	}
	t.Fatalf("our contract restates no data.required for %s", typ)
	return nil
}

// A field the decoder needs is a field the list we restate requires, and no other: the list is derived from the
// decoder by taking each field of the producer's own example away.
func TestTheRequiredListsWeRestateAreTheFieldsTheDecoderRequires(t *testing.T) {
	ours := ourAsyncAPI(t)
	for _, src := range consumedSources {
		seen := map[string]bool{}
		for _, p := range examples(pinned(t, src.pin)) {
			typ, _ := p["type"].(string)
			if _, handled := src.handlers(&recorder{})[typ]; !handled || seen[typ] {
				continue
			}
			seen[typ] = true
			var needed []string
			for _, f := range slices.Sorted(maps.Keys(p["data"].(map[string]any))) {
				r := &recorder{}
				err := testConsumer(src.handlers(r)).HandleMessage(context.Background(), withoutField(t, p, f))
				if errors.Is(err, errPoison) && r.count() == 0 {
					needed = append(needed, f)
				}
			}
			if want := restatedRequired(t, ours, src.topic, typ); !slices.Equal(needed, want) {
				t.Errorf("%s: the decoder requires %v, apis/asyncapi.yaml restates %v", typ, needed, want)
			}
		}
		if len(seen) != len(src.handlers(&recorder{})) {
			t.Errorf("%s: the pinned examples cover %d of %d consumed types", src.name, len(seen), len(src.handlers(&recorder{})))
		}
	}
}

type overlayRow struct {
	ID        string `yaml:"id"`
	Operation struct {
		Asset             string `yaml:"asset"`
		ID                string `yaml:"id"`
		ConsumerOperation string `yaml:"consumerOperation"`
		Event             struct {
			Channel string   `yaml:"channel"`
			Types   []string `yaml:"types"`
		} `yaml:"event"`
	} `yaml:"operation"`
	Business struct {
		Capability string `yaml:"capability"`
	} `yaml:"business"`
}

// The consumption rows of the interaction map are the consumed types, one for one, each naming the operation of the
// producer's pin and the topic its type is on, so a typo in a row is a failing test and not a failed release.
func TestTheConsumptionRowsOfTheInteractionMapAreTheConsumedTypes(t *testing.T) {
	b, err := os.ReadFile("../../../../system/interactions.overlay.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Subscriptions []overlayRow `yaml:"subscriptions"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]overlayRow{}
	for _, r := range doc.Subscriptions {
		if len(r.Operation.Event.Types) != 1 {
			t.Fatalf("%s: %d types, want one", r.ID, len(r.Operation.Event.Types))
		}
		got[r.Operation.Event.Types[0]] = r
	}
	total := 0
	for _, src := range consumedSources {
		for typ := range src.handlers(&recorder{}) {
			total++
			r, ok := got[typ]
			switch {
			case !ok:
				t.Errorf("no consumption row for %s", typ)
			case r.Operation.Asset != src.name+"/asyncapi" || r.Operation.ID != src.operation || r.Operation.ConsumerOperation != src.operation:
				t.Errorf("%s: row names %s %s %s, want %s/asyncapi %s", typ, r.Operation.Asset, r.Operation.ID, r.Operation.ConsumerOperation, src.name, src.operation)
			case r.Operation.Event.Channel != src.topic:
				t.Errorf("%s: row names the topic %s, want %s", typ, r.Operation.Event.Channel, src.topic)
			case !strings.HasPrefix(r.Business.Capability, "flow."):
				t.Errorf("%s: capability %q", typ, r.Business.Capability)
			}
		}
	}
	if len(doc.Subscriptions) != total {
		t.Errorf("%d consumption rows, %d consumed types", len(doc.Subscriptions), total)
	}
}
