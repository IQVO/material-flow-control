package layout_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/IQVO/material-flow-control/internal/domain/layout"
)

// lapRefs are the references an area may name on the example floor, with the canonical place code each resolves
// to (a station is named by its station id and by its location code: one place), plus one that is no place.
var lapRefs = map[string]string{out1: out1, out2: out2, "ST1": "ST1", gtpCode: "ST1", "WH1-PCK-PK1": "WH1-PCK-PK1",
	"WH1-RCV-DEC1": "WH1-RCV-DEC1", "WH1-NOWHERE": ""}

func lapRefPool() []string {
	refs := make([]string, 0, len(lapRefs))
	for r := range lapRefs {
		refs = append(refs, r)
	}
	slices.Sort(refs)
	return refs
}

func lapDrawAreas(t *rapid.T) []layout.Area {
	refs := lapRefPool()
	n := rapid.IntRange(0, 3).Draw(t, "areas")
	out := make([]layout.Area, n)
	for i := range out {
		out[i] = layout.Area{Name: rapid.SampledFrom([]string{"A", "B", "C", "A", " "}).Draw(t, "name"),
			LocationCodes: rapid.SliceOfN(rapid.SampledFrom(refs), 0, 3).Draw(t, "codes"),
			Amr: layout.AreaBinding{FleetID: rapid.SampledFrom([]string{"AMR1", "AMR1", "AMR1", "OTHER"}).Draw(t, "fleet"),
				AreaID: rapid.SampledFrom([]string{"Z1", "Z2", "Z3", ""}).Draw(t, "areaId")}}
	}
	return out
}

// lapAccepts is a naive reading of the area rules: a non-blank unique name, at least one code, every code a place,
// a place in one area only (the same area may name it twice), a non-blank binding bound once, the layout's fleet.
func lapAccepts(areas []layout.Area) bool {
	names, owner, bound := map[string]bool{}, map[string]string{}, map[string]bool{}
	for _, a := range areas {
		if strings.TrimSpace(a.Name) == "" || names[a.Name] || len(a.LocationCodes) == 0 {
			return false
		}
		names[a.Name] = true
		for _, c := range a.LocationCodes {
			canon := lapRefs[c]
			if canon == "" || owner[canon] != "" && owner[canon] != a.Name {
				return false
			}
			owner[canon] = a.Name
		}
		if a.Amr.AreaID == "" || bound[a.Amr.AreaID] || a.Amr.FleetID != "AMR1" {
			return false
		}
		bound[a.Amr.AreaID] = true
	}
	return true
}

// lapDistinct is the canonical codes an area names, first mention first.
func lapDistinct(a layout.Area) []string {
	var out []string
	for _, c := range a.LocationCodes {
		if !slices.Contains(out, lapRefs[c]) {
			out = append(out, lapRefs[c])
		}
	}
	return out
}

func lapCodes(ps []layout.Place) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Code)
	}
	return out
}

// TestAreaLookupsMatchALinearScanProp: New accepts exactly the automation areas the rules allow (every refusal is
// ErrInvalid); for an accepted layout Areas lists them by name, Area(name) keeps the configured codes and binding with
// the distinct places in configured order, and AreaOf, Contains and AreaByBinding answer what a linear scan over the
// configured areas answers.
func TestAreaLookupsMatchALinearScanProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		areas := lapDrawAreas(t)
		l, err := layout.New(withAreas(areas...))
		if lapAccepts(areas) != (err == nil) {
			t.Fatalf("New(areas %+v) error = %v, the rules accept = %v", areas, err, lapAccepts(areas))
		}
		if err != nil {
			if !errors.Is(err, layout.ErrInvalid) || l != nil {
				t.Fatalf("a refused layout answered %v, %v", l, err)
			}
			return
		}
		lapCheckListing(t, l, areas)
		lapCheckLookups(t, l, areas)
	})
}

func lapCheckListing(t *rapid.T, l *layout.Layout, areas []layout.Area) {
	var names []string
	for _, a := range areas {
		names = append(names, a.Name)
		got, ok := l.Area(a.Name)
		if !ok || got.Name != a.Name || !reflect.DeepEqual(got.LocationCodes, a.LocationCodes) || got.Amr != a.Amr ||
			!reflect.DeepEqual(lapCodes(got.Places()), lapDistinct(a)) {
			t.Fatalf("Area(%s) = %+v %v places %v, configured %+v", a.Name, got, ok, lapCodes(got.Places()), a)
		}
	}
	slices.Sort(names)
	var listed []string
	for _, a := range l.Areas() {
		listed = append(listed, a.Name)
	}
	if !slices.Equal(listed, names) {
		t.Fatalf("Areas() = %v, want %v in name order", listed, names)
	}
	if a, ok := l.Area("NOT_AN_AREA"); ok || a.Name != "" {
		t.Fatalf("Area of an unknown name = %+v", a)
	}
}

func lapCheckLookups(t *rapid.T, l *layout.Layout, areas []layout.Area) {
	for _, ref := range lapRefPool() {
		if p, ok := l.Resolve(ref); ok {
			lapCheckPlace(t, l, areas, ref, p)
		}
	}
	lapCheckBindings(t, l, areas)
}

// lapCheckPlace: the area of a place is the one configured area that names it (a linear scan), and only that area
// contains it.
func lapCheckPlace(t *rapid.T, l *layout.Layout, areas []layout.Area, ref string, p layout.Place) {
	want := ""
	for _, a := range areas {
		if slices.Contains(lapDistinct(a), lapRefs[ref]) {
			want = a.Name
		}
	}
	for _, a := range areas {
		if got, _ := l.Area(a.Name); got.Contains(p) != (want == a.Name) {
			t.Fatalf("Area %s Contains(%s) = %v", a.Name, ref, got.Contains(p))
		}
	}
	if got, ok := l.AreaOf(p); got.Name != want || ok != (want != "") {
		t.Fatalf("AreaOf(%s) = %q %v, want %q", ref, got.Name, ok, want)
	}
}

func lapCheckBindings(t *rapid.T, l *layout.Layout, areas []layout.Area) {
	for _, fleet := range []string{"AMR1", "OTHER"} {
		for _, id := range []string{"Z1", "Z2", "Z3", ""} {
			want := ""
			for _, a := range areas {
				if a.Amr == (layout.AreaBinding{FleetID: fleet, AreaID: id}) {
					want = a.Name
				}
			}
			if got, ok := l.AreaByBinding(fleet, id); got.Name != want || ok != (want != "") {
				t.Fatalf("AreaByBinding(%s, %q) = %q %v, want %q", fleet, id, got.Name, ok, want)
			}
		}
	}
}
