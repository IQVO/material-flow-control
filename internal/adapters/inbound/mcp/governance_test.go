package mcp_test

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// update regenerates testdata/tool_registry.golden.json:
//
//	go test ./internal/adapters/inbound/mcp -run TestToolRegistryGolden -update
var update = flag.Bool("update", false, "rewrite the MCP tool registry golden file")

// wantTools is the curated tool set: the five read tools (ADR 0007) and the two authority L3 restriction tools (ADR 0010),
// alphabetical like the SDK lists them.
var wantTools = []string{"get_container_track", "get_station", "get_transport", "lift_area_restriction", "list_equipment_units",
	"list_subsystems", "request_area_restriction"}

func listTools(t *testing.T, h *harness) []*sdk.Tool {
	t.Helper()
	listed, err := h.session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	return listed.Tools
}

func TestToolSurface(t *testing.T) {
	var names []string
	for _, tool := range listTools(t, newHarness(t)) {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != strings.Join(wantTools, ",") {
		t.Fatalf("advertised tools %v, want exactly %v", names, wantTools)
	}
}

// writeVerbViolations is the write-verb sensor: no tool name may start with a write verb of this
// context (request, cancel, resolve, clarify, dispatch, move, store, retrieve, confirm) or a generic mutator.
func writeVerbViolations(names []string) []string {
	verbs := []string{"request", "cancel", "resolve", "clarify", "dispatch", "move", "store", "retrieve", "confirm",
		"create", "delete", "update", "set", "post", "send"}
	var out []string
	for _, n := range names {
		for _, v := range verbs {
			if strings.HasPrefix(n, v+"_") || n == v {
				out = append(out, n)
				break
			}
		}
	}
	return out
}

// authorityOf is the level a tool declares in its Meta.
func authorityOf(tool *sdk.Tool) string {
	level, _ := tool.Meta["com.warehouse/authority"].(string)
	return level
}

// toolsAt are the listed tools whose authority level is one of levels.
func toolsAt(tools []*sdk.Tool, levels ...string) []*sdk.Tool {
	var out []*sdk.Tool
	for _, tool := range tools {
		if slices.Contains(levels, authorityOf(tool)) {
			out = append(out, tool)
		}
	}
	return out
}

func namesOf(tools []*sdk.Tool) []string {
	var out []string
	for _, tool := range tools {
		out = append(out, tool.Name)
	}
	return out
}

// TestWriteVerbSensorFailsOnWriteNames applies the write-verb sensor to the READ tools (authority L1 or L2): none may
// start with a write verb. A write verb on an L1 tool is flagged.
func TestWriteVerbSensorFailsOnWriteNames(t *testing.T) {
	reads := namesOf(toolsAt(listTools(t, newHarness(t)), "L1", "L2"))
	if len(reads) != 5 {
		t.Fatalf("read tools = %v, want the five", reads)
	}
	if got := writeVerbViolations(reads); len(got) != 0 {
		t.Fatalf("write verbs on the read tools: %v", got)
	}
	if got := writeVerbViolations([]string{"get_x", "cancel_transport", "resolve_clarification"}); len(got) != 2 {
		t.Fatalf("sensor missed a write verb: %v", got)
	}
}

// toolsWithWriteVerbNotL3 names the tools whose name starts with a write verb and that do not declare L3.
func toolsWithWriteVerbNotL3(tools []*sdk.Tool) []string {
	var out []string
	for _, tool := range tools {
		if len(writeVerbViolations([]string{tool.Name})) == 1 && authorityOf(tool) != "L3" {
			out = append(out, tool.Name)
		}
	}
	return out
}

func TestEveryWriteVerbToolIsL3(t *testing.T) {
	tools := listTools(t, newHarness(t))
	if got := toolsWithWriteVerbNotL3(tools); len(got) != 0 {
		t.Fatalf("tools with a write verb that are not L3: %v", got)
	}
	if got := namesOf(toolsAt(tools, "L3")); !slices.Equal(got, []string{"lift_area_restriction", "request_area_restriction"}) {
		t.Fatalf("L3 tools = %v, want the two restriction tools", got)
	}
	l1 := &sdk.Tool{Name: "cancel_transport", Meta: sdk.Meta{"com.warehouse/authority": "L1"}}
	l3 := &sdk.Tool{Name: "request_area_restriction", Meta: sdk.Meta{"com.warehouse/authority": "L3"}}
	if got := toolsWithWriteVerbNotL3([]*sdk.Tool{l1, l3}); !slices.Equal(got, []string{"cancel_transport"}) {
		t.Fatalf("the sensor reported %v, want exactly cancel_transport", got)
	}
}

func TestEveryReadToolIsReadOnlyClosedWorldAndL1(t *testing.T) {
	reads := toolsAt(listTools(t, newHarness(t)), "L1")
	if len(reads) != 5 {
		t.Fatalf("L1 tools = %v, want five", namesOf(reads))
	}
	for _, tool := range reads {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Errorf("tool %s is not annotated read-only and idempotent", tool.Name)
			continue
		}
		if tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Errorf("tool %s is not closed-world", tool.Name)
		}
	}
}

func TestEveryWriteToolIsL3IdempotentAndNotDestructive(t *testing.T) {
	tools := listTools(t, newHarness(t))
	var writes []*sdk.Tool
	for _, tool := range tools {
		if tool.Annotations != nil && !tool.Annotations.ReadOnlyHint {
			writes = append(writes, tool)
		}
	}
	if got := namesOf(writes); !slices.Equal(got, []string{"lift_area_restriction", "request_area_restriction"}) {
		t.Fatalf("tools that are not read-only = %v, want the two restriction tools", got)
	}
	for _, tool := range writes {
		a := tool.Annotations
		if authorityOf(tool) != "L3" || a.ReadOnlyHint || !a.IdempotentHint || a.DestructiveHint == nil || *a.DestructiveHint ||
			a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("write tool %s: authority %q, annotations %+v", tool.Name, authorityOf(tool), a)
		}
	}
}

// TestToolRegistryGolden pins the whole advertised registry (names, descriptions, annotations,
// input and output schemas) byte for byte, so any change an MCP client would see is a reviewed diff.
func TestToolRegistryGolden(t *testing.T) {
	tools := listTools(t, newHarness(t))
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	got, err := json.MarshalIndent(tools, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "tool_registry.golden.json")
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("the MCP tool registry drifted from %s; review the change and re-run with -update.\ngot:\n%s", path, got)
	}
}

func TestOptionalInputsAreNotRequired(t *testing.T) {
	for _, tool := range listTools(t, newHarness(t)) {
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Required []string `json:"required"`
		}
		_ = json.Unmarshal(raw, &schema)
		for _, req := range schema.Required {
			if req == "cursor" || req == "limit" || req == "status" {
				t.Errorf("tool %s requires optional input %s", tool.Name, req)
			}
		}
	}
}
