package architecture

// Docs-vs-code counts: every count the documentation states in words (the published and the consumed event types,
// the messages of each consuming operation, the MCP tools and the A2A skills) is the count the contracts and the code
// hold, so a type or a tool added in one place cannot leave the sentences of the others behind.

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var numberWords = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve",
	"thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"}

func word(t *testing.T, n int) string {
	t.Helper()
	if n < 0 || n >= len(numberWords) {
		t.Fatalf("no number word for %d", n)
	}
	return numberWords[n]
}

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile("../../" + rel)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type asyncAPI struct {
	Channels map[string]struct {
		Messages map[string]any `yaml:"messages"`
	} `yaml:"channels"`
	Operations map[string]struct {
		Action      string `yaml:"action"`
		Description string `yaml:"description"`
		Messages    []any  `yaml:"messages"`
	} `yaml:"operations"`
}

func loadAsyncAPI(t *testing.T) asyncAPI {
	t.Helper()
	var spec asyncAPI
	if err := yaml.Unmarshal([]byte(readRepoFile(t, "apis/asyncapi.yaml")), &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

// sentence is one statement of a count: the regular expression finds it in the file and each capture group holds a
// number word that must equal the count of the same position.
type sentence struct {
	file, re string
}

func (s sentence) check(t *testing.T, want ...int) {
	t.Helper()
	m := regexp.MustCompile(`(?i)` + s.re).FindStringSubmatch(readRepoFile(t, s.file))
	if m == nil {
		t.Fatalf("%s: no sentence matches %q", s.file, s.re)
	}
	if len(m)-1 != len(want) {
		t.Fatalf("%s: %q has %d counts, want %d", s.file, s.re, len(m)-1, len(want))
	}
	for i, n := range want {
		if got := strings.ToLower(m[i+1]); got != word(t, n) {
			t.Errorf("%s: %q says %q, the code and the contract hold %s", s.file, m[0], got, word(t, n))
		}
	}
}

// counts is what the contract holds: the types published, the types each source topic delivers that we consume.
func counts(t *testing.T) (published, asrs, amr int) {
	t.Helper()
	spec := loadAsyncAPI(t)
	return len(spec.Channels["materialFlowControlEvents"].Messages), len(spec.Channels["asrsControlEvents"].Messages),
		len(spec.Channels["amrFleetControlEvents"].Messages)
}

func TestTheEventCountsTheDocsStateAreTheContractsCounts(t *testing.T) {
	published, asrs, amr := counts(t)
	consumed := asrs + amr
	for _, c := range []struct {
		s    sentence
		want []int
	}{
		{sentence{"apis/asyncapi.yaml", `It consumes (\w+) facts of the two subsystem controllers`}, []int{consumed}},
		{sentence{"docs/docs/api-reference/overview.md", `(\w+) published CloudEvents types.*; (\w+) consumed`}, []int{published, consumed}},
		{sentence{"docs/docs/ecosystem/events-published.md", `The (\w+) CloudEvents types material-flow-control publishes`}, []int{published}},
		{sentence{"docs/docs/ecosystem/events-published.md", `\n(\w+) CloudEvents 1\.0 types`}, []int{published}},
		{sentence{"docs/docs/ecosystem/events-published.md", `## The (\w+) types`}, []int{published}},
		{sentence{"docs/docs/ecosystem/events-consumed.md", `The (\w+) subsystem facts material-flow-control consumes`}, []int{consumed}},
		{sentence{".claude/rules/integration-events.md", `with the (\w+) published facts`}, []int{published}},
		{sentence{".claude/rules/integration-events.md", `Published: the (\w+) types`}, []int{published}},
		{sentence{"docs/adr/0004-consuming-the-subsystem-facts.md", `so (\w+) types are consumed`}, []int{consumed}},
		{sentence{"internal/adapters/inbound/kafka/topology.go", `The (\w+) consumed CloudEvents types[^:]*: (\w+) from asrs-control, (\w+) from amr-fleet-control`}, []int{consumed, asrs, amr}},
		{sentence{"internal/adapters/inbound/kafka/asrs.go", `maps the (\w+) consumed asrs-control types`}, []int{asrs}},
		{sentence{"internal/adapters/inbound/kafka/amr.go", `maps the (\w+) consumed amr-fleet-control types`}, []int{amr}},
	} {
		c.s.check(t, c.want...)
	}
}

// The text of each receiving operation counts the messages it lists.
func TestTheMessagesEachConsumingOperationStatesAreTheMessagesItLists(t *testing.T) {
	spec := loadAsyncAPI(t)
	for op, re := range map[string]string{"receiveAsrsControlEvents": `^The (\w+) asrs-control facts`, "receiveAmrFleetControlEvents": `^The (\w+) amr-fleet-control facts`} {
		o, ok := spec.Operations[op]
		if !ok || o.Action != "receive" {
			t.Fatalf("operation %s = %+v", op, o)
		}
		m := regexp.MustCompile(re).FindStringSubmatch(o.Description)
		if m == nil || m[1] != word(t, len(o.Messages)) {
			t.Errorf("%s: %q, but it lists %d messages", op, o.Description, len(o.Messages))
		}
	}
}

// The channel of each source topic lists the messages of its operation, and the published channel the send
// operations, one for one.
func TestTheOperationsListTheMessagesOfTheirChannel(t *testing.T) {
	spec := loadAsyncAPI(t)
	published, asrs, amr := counts(t)
	sends := 0
	for _, o := range spec.Operations {
		if o.Action == "send" {
			sends++
		}
	}
	if sends != published {
		t.Errorf("%d send operations, %d published messages", sends, published)
	}
	if got := len(spec.Operations["receiveAsrsControlEvents"].Messages); got != asrs {
		t.Errorf("receiveAsrsControlEvents lists %d messages, its channel %d", got, asrs)
	}
	if got := len(spec.Operations["receiveAmrFleetControlEvents"].Messages); got != amr {
		t.Errorf("receiveAmrFleetControlEvents lists %d messages, its channel %d", got, amr)
	}
}

// toolsByAuthority counts the registry golden's tools per declared authority level.
func toolsByAuthority(t *testing.T) map[string]int {
	t.Helper()
	var tools []struct {
		Meta map[string]string `yaml:"_meta"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, "internal/adapters/inbound/mcp/testdata/tool_registry.golden.json")), &tools); err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, tool := range tools {
		out[tool.Meta["com.warehouse/authority"]]++
	}
	return out
}

func TestTheToolAndSkillCountsTheDocsStateAreTheAgentSurfacesCounts(t *testing.T) {
	levels := toolsByAuthority(t)
	l1 := levels["L1"]
	skills := len(regexp.MustCompile(`(?m)^\tskill\w+\s+= "[a-z_]+"$`).FindAllString(readRepoFile(t, "internal/adapters/inbound/a2a/skills.go"), -1))
	for _, c := range []struct {
		s    sentence
		want []int
	}{
		{sentence{"docs/docs/ecosystem/agents.md", `(\w+) L1 tools and (\w+) L1 skills`}, []int{l1, skills}},
		{sentence{"docs/docs/ecosystem/agents.md", `plus (\w+) authority L3 restriction tools`}, []int{levels["L3"]}},
		{sentence{"docs/adr/0010-the-l3-restriction-tools.md", `(\w+) L1 tools and (\w+) L3 tools on ` + "`cmd/mcp`"}, []int{l1, levels["L3"]}},
		{sentence{"README.md", `MCP server [^|\n]*: (\w+) read tools [^|\n]*\(authority L1\) and (\w+) L3 tools`}, []int{l1, levels["L3"]}},
		{sentence{"docs/docs/overview/architecture.md", `(\w+) L1 tools, (\w+) L3 restriction tools`}, []int{l1, levels["L3"]}},
		{sentence{"internal/adapters/inbound/mcp/tools.go", `adds the (\w+) read-only tools`}, []int{l1}},
		{sentence{"internal/adapters/inbound/mcp/tools_areas.go", `adds the (\w+) authority L3 tools`}, []int{levels["L3"]}},
		{sentence{"internal/adapters/inbound/a2a/server.go", `its\n// (\w+) skills read`}, []int{skills}},
		// ADR 0007 is a record: it states the five skills of its day and ADR 0012 supersedes that count, so only its tools are pinned.
		{sentence{"docs/adr/0007-observability-and-the-read-only-agentic-surfaces.md", `(\w+) L1 tools and \w+ L1 skills`}, []int{l1}},
	} {
		c.s.check(t, c.want...)
	}
}
