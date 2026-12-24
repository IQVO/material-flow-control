package mcp

import (
	"context"
	"sort"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// noWrites is a write seam no read test ever reaches.
type noWrites struct{ RestrictionWrites }

func session(t *testing.T, d Deps) *mcp.ClientSession {
	t.Helper()
	if d.Writes == nil {
		d.Writes = noWrites{}
	}
	server, err := NewServer(d)
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// TestToolSurfaceIsTheFiveReadOnlyL1ToolsAndTheTwoL3Tools lists the surface: the five read tools are read-only, idempotent,
// closed-world and L1, and the only other tools are the two authority L3 restriction tools.
func TestToolSurfaceIsTheFiveReadOnlyL1ToolsAndTheTwoL3Tools(t *testing.T) {
	cs := session(t, Deps{Reads: &fakeReads{}})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names, l3 := readOnlyL1Names(t, res)
	sort.Strings(names)
	want := []string{"get_container_track", "get_station", "get_transport", "list_equipment_units", "list_subsystems"}
	assertToolNames(t, names, want)
	sort.Strings(l3)
	assertToolNames(t, l3, []string{"lift_area_restriction", "request_area_restriction"})
	assertThePromptAndTheTemplate(t, cs)
}

// readOnlyL1Names checks every tool that is not authority L3 and returns the read tools' names and the L3 tools' names.
func readOnlyL1Names(t *testing.T, res *mcp.ListToolsResult) (names, l3 []string) {
	t.Helper()
	for _, tool := range res.Tools {
		if tool.Meta[authorityMetaKey] == "L3" {
			l3 = append(l3, tool.Name)
			continue
		}
		names = append(names, tool.Name)
		a := tool.Annotations
		if a == nil || !a.ReadOnlyHint || !a.IdempotentHint || a.OpenWorldHint == nil || *a.OpenWorldHint || tool.Meta[authorityMetaKey] != "L1" {
			t.Fatalf("%s: annotations %+v meta %v", tool.Name, a, tool.Meta)
		}
	}
	return names, l3
}

func assertToolNames(t *testing.T, names, want []string) {
	t.Helper()
	if len(names) != len(want) {
		t.Fatalf("tools = %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("tools = %v, want %v", names, want)
		}
	}
}

func assertThePromptAndTheTemplate(t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	if p, err := cs.ListPrompts(context.Background(), nil); err != nil || len(p.Prompts) != 1 || p.Prompts[0].Name != "review_transport" {
		t.Fatalf("prompts = %+v %v", p, err)
	}
	if r, err := cs.ListResourceTemplates(context.Background(), nil); err != nil || len(r.ResourceTemplates) != 1 ||
		r.ResourceTemplates[0].URITemplate != "warehouse://material-flow-control/stations/{stationId}" {
		t.Fatalf("templates = %+v %v", r, err)
	}
}
