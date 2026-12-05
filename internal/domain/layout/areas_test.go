package layout_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/domain/layout"
)

const (
	out1    = "WH1-AUTO-ASRS-ASRS1-01-00-OUT1"
	out2    = "WH1-AUTO-ASRS-ASRS1-02-00-OUT2"
	gtpCode = "WH1-GTP-ST1"
)

// rackFace is a valid automation area over the two output ports of the example floor.
func rackFace() layout.Area {
	return layout.Area{Name: "RACK_FACE", LocationCodes: []string{out1, out2},
		Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: "RACK_FACE"}}
}

// gtp is a valid automation area naming station ST1 by both its ids.
func gtp() layout.Area {
	return layout.Area{Name: "GTP", LocationCodes: []string{"ST1", gtpCode},
		Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: "STATION_1"}}
}

// pack is a valid automation area over the pack handoff.
func pack() layout.Area {
	return layout.Area{Name: "PACK", LocationCodes: []string{"WH1-PCK-PK1"},
		Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: "PACK_AREA"}}
}

// changed is rackFace with the mutation applied.
func changed(mutate func(a *layout.Area)) layout.Area {
	a := rackFace()
	mutate(&a)
	return a
}

// withAreas is the example floor with the given automation areas.
func withAreas(areas ...layout.Area) layout.Spec {
	s := floor()
	s.Areas = areas
	return s
}

func resolve(t *testing.T, l *layout.Layout, ref string) layout.Place {
	t.Helper()
	p, ok := l.Resolve(ref)
	if !ok {
		t.Fatalf("Resolve(%q) found no place", ref)
	}
	return p
}

// noArea reports whether a lookup answered nothing: not found and the zero area.
func noArea(a layout.Area, ok bool) bool {
	return !ok && a.Name == "" && a.LocationCodes == nil && a.Amr == (layout.AreaBinding{}) && len(a.Places()) == 0
}

func TestAnAreaGroupsThePlacesItNames(t *testing.T) {
	l := mustNew(t, withAreas(rackFace()))
	a, ok := l.Area("RACK_FACE")
	if !ok {
		t.Fatal("Area(RACK_FACE) found nothing")
	}
	if a.Name != "RACK_FACE" || a.Amr != (layout.AreaBinding{FleetID: "AMR1", AreaID: "RACK_FACE"}) {
		t.Fatalf("area = %+v", a)
	}
	if len(a.LocationCodes) != 2 || a.LocationCodes[0] != out1 || a.LocationCodes[1] != out2 {
		t.Fatalf("LocationCodes = %v, want the configured codes in configured order", a.LocationCodes)
	}
	places := a.Places()
	if len(places) != 2 || places[0] != resolve(t, l, out1) || places[1] != resolve(t, l, out2) {
		t.Fatalf("Places = %+v, want the two port places in LocationCodes order", places)
	}
}

func TestAStationNamedByBothItsIDsIsOnePlaceOfTheArea(t *testing.T) {
	for name, codes := range map[string][]string{"id then location code": {"ST1", gtpCode}, "location code then id": {gtpCode, "ST1"}} {
		t.Run(name, func(t *testing.T) {
			l := mustNew(t, withAreas(layout.Area{Name: "GTP", LocationCodes: codes,
				Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: "STATION_1"}}))
			a, ok := l.Area("GTP")
			if !ok || len(a.LocationCodes) != 2 || a.LocationCodes[0] != codes[0] || a.LocationCodes[1] != codes[1] {
				t.Fatalf("area = %+v %v, want both location codes kept", a, ok)
			}
			places := a.Places()
			if st := resolve(t, l, "ST1"); len(places) != 1 || places[0] != st {
				t.Fatalf("Places = %+v, want the one station place %+v", places, st)
			}
		})
	}
}

func TestAreasAreListedInNameOrder(t *testing.T) {
	l := mustNew(t, withAreas(rackFace(), gtp(), pack()))
	got := l.Areas()
	if len(got) != 3 || got[0].Name != "GTP" || got[1].Name != "PACK" || got[2].Name != "RACK_FACE" {
		t.Fatalf("Areas = %+v, want GTP, PACK, RACK_FACE", got)
	}
	if got[0].Amr.AreaID != "STATION_1" || len(got[2].LocationCodes) != 2 {
		t.Fatalf("Areas = %+v, want each area with its binding and codes", got)
	}
	if empty := mustNew(t, floor()).Areas(); len(empty) != 0 {
		t.Fatalf("Areas of a layout without areas = %+v", empty)
	}
}

func TestAreaIsFoundByName(t *testing.T) {
	l := mustNew(t, withAreas(rackFace()))
	if a, ok := l.Area("RACK_FACE"); !ok || a.Name != "RACK_FACE" {
		t.Fatalf("Area(RACK_FACE) = %+v %v", a, ok)
	}
	for _, name := range []string{"RACKFACE", "", " rack_face"} {
		if !noArea(l.Area(name)) {
			t.Fatalf("Area(%q) answered, want nothing", name)
		}
	}
	if _, ok := mustNew(t, floor()).Area("RACK_FACE"); ok {
		t.Fatal("a layout without areas found an area")
	}
}

func TestAreaOfAnswersByTheCanonicalPlaceCode(t *testing.T) {
	l := mustNew(t, withAreas(rackFace(), gtp()))
	cases := []struct {
		name string
		p    layout.Place
		want string
	}{
		{"a port place", resolve(t, l, out1), "RACK_FACE"},
		{"a station place by its id", resolve(t, l, "ST1"), "GTP"},
		{"a station place by its location code", resolve(t, l, gtpCode), "GTP"},
		{"a place known by its code only", layout.Place{Kind: layout.PlacePort, Code: out2}, "RACK_FACE"},
		{"a place outside every area", resolve(t, l, "WH1-CLR-CLR1"), ""},
		{"an input port beside a grouped output", resolve(t, l, "WH1-AUTO-ASRS-ASRS1-01-00-IN1"), ""},
		{"a zero place", layout.Place{}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, ok := l.AreaOf(c.p)
			if c.want == "" {
				if !noArea(a, ok) {
					t.Fatalf("AreaOf(%+v) = %+v %v, want no area", c.p, a, ok)
				}
				return
			}
			if !ok || a.Name != c.want {
				t.Fatalf("AreaOf(%+v) = %+v %v, want area %s", c.p, a, ok, c.want)
			}
		})
	}
}

func TestAreaByBindingAnswersForTheLayoutFleetOnly(t *testing.T) {
	l := mustNew(t, withAreas(rackFace(), gtp()))
	if a, ok := l.AreaByBinding("AMR1", "RACK_FACE"); !ok || a.Name != "RACK_FACE" {
		t.Fatalf("AreaByBinding(AMR1, RACK_FACE) = %+v %v", a, ok)
	}
	if a, ok := l.AreaByBinding("AMR1", "STATION_1"); !ok || a.Name != "GTP" {
		t.Fatalf("AreaByBinding(AMR1, STATION_1) = %+v %v", a, ok)
	}
	for _, b := range [][2]string{{"AMR2", "RACK_FACE"}, {"", "RACK_FACE"}, {"AMR1", "rack_face"}, {"AMR1", "NOWHERE"}, {"", ""}} {
		if a, ok := l.AreaByBinding(b[0], b[1]); !noArea(a, ok) {
			t.Fatalf("AreaByBinding(%q, %q) = %+v %v, want no area", b[0], b[1], a, ok)
		}
	}
}

func TestAreaContainsAnswersByTheCanonicalPlaceCode(t *testing.T) {
	l := mustNew(t, withAreas(rackFace(), gtp()))
	a, _ := l.Area("RACK_FACE")
	if !a.Contains(resolve(t, l, out1)) || !a.Contains(resolve(t, l, out2)) {
		t.Fatal("a place of the area is not contained")
	}
	if !a.Contains(layout.Place{Kind: layout.PlacePort, Code: out2}) {
		t.Fatal("a place is not contained by its code only")
	}
	if a.Contains(resolve(t, l, "WH1-AUTO-ASRS-ASRS1-01-00-IN1")) || a.Contains(resolve(t, l, "ST1")) {
		t.Fatal("a place outside the area is contained")
	}
	if a.Contains(layout.Place{}) {
		t.Fatal("a zero place is contained")
	}
}

// Every Area the layout hands out carries its own copy of the location codes and of the resolved places.
func TestAnAreaHandsOutCopiesOfItsSlices(t *testing.T) {
	l := mustNew(t, withAreas(rackFace()))
	a, _ := l.Area("RACK_FACE")
	a.LocationCodes[0] = "MUTATED"
	a.Places()[0] = layout.Place{}
	list := l.Areas()
	list[0].LocationCodes[1] = "MUTATED"
	list[0].Places()[1] = layout.Place{}
	byCode, _ := l.AreaOf(resolve(t, l, out1))
	byCode.LocationCodes[0] = "MUTATED"
	byBinding, _ := l.AreaByBinding("AMR1", "RACK_FACE")
	byBinding.Places()[0] = layout.Place{}
	area, okArea := l.Area("RACK_FACE")
	fromList := l.Areas()
	fromCode, okCode := l.AreaOf(resolve(t, l, out1))
	fromBinding, okBinding := l.AreaByBinding("AMR1", "RACK_FACE")
	for via, fresh := range map[string]struct {
		a  layout.Area
		ok bool
	}{
		"Area": {area, okArea}, "Areas": {fromList[0], len(fromList) == 1}, "AreaOf": {fromCode, okCode}, "AreaByBinding": {fromBinding, okBinding},
	} {
		assertAreaIntact(t, via, fresh.a, fresh.ok)
	}
}

func assertAreaIntact(t *testing.T, via string, a layout.Area, ok bool) {
	t.Helper()
	if !ok || a.Name != "RACK_FACE" {
		t.Fatalf("%s: area = %+v %v after the handed-out copies changed", via, a, ok)
	}
	if len(a.LocationCodes) != 2 || a.LocationCodes[0] != out1 || a.LocationCodes[1] != out2 {
		t.Fatalf("%s: LocationCodes = %v after the handed-out copies changed", via, a.LocationCodes)
	}
	if p := a.Places(); len(p) != 2 || p[0].Code != out1 || p[1].Code != out2 {
		t.Fatalf("%s: Places = %+v after the handed-out copies changed", via, p)
	}
}

// padded129 is a name of 129 characters with surrounding whitespace: the trimmed rule names it before the length rule.
var padded129 = " " + strings.Repeat("N", 129)

func TestAnInvalidAreaIsRefusedWithItsReason(t *testing.T) {
	cases := []struct {
		name  string
		areas []layout.Area
		want  string
	}{
		{"no name", []layout.Area{changed(func(a *layout.Area) { a.Name = " " })}, "areas[0]: name is required"},
		{"padded name", []layout.Area{changed(func(a *layout.Area) { a.Name = " RACK_FACE " })},
			`areas[0]: name " RACK_FACE " has surrounding whitespace`},
		{"padded name over 128 characters", []layout.Area{changed(func(a *layout.Area) { a.Name = padded129 })},
			`areas[0]: name "` + padded129 + `" has surrounding whitespace`},
		{"name over 128 characters", []layout.Area{changed(func(a *layout.Area) { a.Name = strings.Repeat("N", 129) })},
			"areas[0]: name must be 1 to 128 characters without control characters"},
		{"control character in the name", []layout.Area{changed(func(a *layout.Area) { a.Name = "RACK\x01FACE" })},
			"areas[0]: name must be 1 to 128 characters without control characters"},
		{"duplicate name", []layout.Area{rackFace(), changed(func(a *layout.Area) { a.Amr.AreaID = "OTHER" })},
			`duplicate area "RACK_FACE"`},
		{"no location code", []layout.Area{changed(func(a *layout.Area) { a.LocationCodes = nil })},
			"area RACK_FACE: at least one locationCode is required"},
		{"unknown location code", []layout.Area{changed(func(a *layout.Area) { a.LocationCodes = []string{out1, "WH1-NOWHERE"} })},
			`area RACK_FACE: locationCode "WH1-NOWHERE" is not a place of this layout`},
		{"blank location code", []layout.Area{changed(func(a *layout.Area) { a.LocationCodes = []string{" "} })},
			`area RACK_FACE: locationCode " " is not a place of this layout`},
		{"a place in two areas", []layout.Area{rackFace(), changed(func(a *layout.Area) { a.Name = "PICK"; a.LocationCodes = []string{out2} })},
			`area PICK: locationCode "WH1-AUTO-ASRS-ASRS1-02-00-OUT2" is a place already in area RACK_FACE`},
		{"a station in two areas under its other id", []layout.Area{gtp(), changed(func(a *layout.Area) { a.Name = "PICK"; a.LocationCodes = []string{"ST1"} })},
			`area PICK: locationCode "ST1" is a place already in area GTP`},
		{"padded location code", []layout.Area{changed(func(a *layout.Area) { a.LocationCodes = []string{out1 + " "} })},
			`area RACK_FACE: locationCode "WH1-AUTO-ASRS-ASRS1-01-00-OUT1 " has surrounding whitespace`},
		{"no areaId", []layout.Area{changed(func(a *layout.Area) { a.Amr.AreaID = "" })},
			"area RACK_FACE: amr.areaId is required"},
		{"padded areaId", []layout.Area{changed(func(a *layout.Area) { a.Amr.AreaID = " RACK_FACE" })},
			`area RACK_FACE: amr.areaId " RACK_FACE" has surrounding whitespace`},
		{"areaId bound by two areas", []layout.Area{rackFace(), changed(func(a *layout.Area) { a.Name = "PICK"; a.LocationCodes = []string{"WH1-PCK-PK1"} })},
			`area PICK: amr.areaId "RACK_FACE" is already bound by area RACK_FACE`},
		{"another fleet", []layout.Area{changed(func(a *layout.Area) { a.Amr.FleetID = "AMR2" })},
			`area RACK_FACE: amr.fleetId "AMR2" is not the layout fleet "AMR1"`},
		{"no fleetId", []layout.Area{changed(func(a *layout.Area) { a.Amr.FleetID = "" })},
			`area RACK_FACE: amr.fleetId "" is not the layout fleet "AMR1"`},
		{"the entry index", []layout.Area{gtp(), changed(func(a *layout.Area) { a.Name = " " })},
			"areas[1]: name is required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := layout.New(withAreas(c.areas...))
			if !errors.Is(err, layout.ErrInvalid) || err.Error() != "invalid material-flow layout: "+c.want {
				t.Fatalf("New = %v, want ErrInvalid with the exact text %q", err, c.want)
			}
		})
	}
}

// The name length is inclusive on both ends and counts characters, not bytes (as every 1-to-128 rule of this repo).
func TestAnAreaNameOfOneTo128CharactersIsAccepted(t *testing.T) {
	for _, name := range []string{"A", strings.Repeat("N", 128), strings.Repeat("é", 128)} {
		l := mustNew(t, withAreas(changed(func(a *layout.Area) { a.Name, a.Amr.AreaID = name, name })))
		if a, ok := l.Area(name); !ok || a.Name != name {
			t.Fatalf("Area(%q) = %+v %v, want the %d-character name accepted", name, a, ok, len([]rune(name)))
		}
	}
}

// The rules apply in the order of the configuration reference: the first broken rule is the one named.
func TestTheAreaRulesApplyInOrder(t *testing.T) {
	cases := []struct {
		name  string
		areas []layout.Area
		want  string
	}{
		{"trimmed before the length", []layout.Area{changed(func(a *layout.Area) { a.Name = padded129 })},
			`areas[0]: name "` + padded129 + `" has surrounding whitespace`},
		{"the name before the duplicate", []layout.Area{rackFace(), changed(func(a *layout.Area) { a.Name = " " })},
			"areas[1]: name is required"},
		{"the duplicate name before the location codes", []layout.Area{rackFace(), changed(func(a *layout.Area) { a.LocationCodes = nil })},
			`duplicate area "RACK_FACE"`},
		{"the location codes before the binding", []layout.Area{changed(func(a *layout.Area) { a.LocationCodes = nil; a.Amr.AreaID = ""; a.Amr.FleetID = "AMR2" })},
			"area RACK_FACE: at least one locationCode is required"},
		{"the trimmed code before its resolution", []layout.Area{changed(func(a *layout.Area) { a.LocationCodes = []string{" WH1-NOWHERE"} })},
			`area RACK_FACE: locationCode " WH1-NOWHERE" has surrounding whitespace`},
		{"a place in two areas before the binding", []layout.Area{rackFace(), changed(func(a *layout.Area) { a.Name = "PICK"; a.LocationCodes = []string{out1}; a.Amr.FleetID = "AMR2" })},
			`area PICK: locationCode "WH1-AUTO-ASRS-ASRS1-01-00-OUT1" is a place already in area RACK_FACE`},
		{"the areaId before the fleet", []layout.Area{changed(func(a *layout.Area) { a.Amr.AreaID = " "; a.Amr.FleetID = "AMR2" })},
			"area RACK_FACE: amr.areaId is required"},
		{"a bound areaId before the fleet", []layout.Area{rackFace(), changed(func(a *layout.Area) {
			a.Name = "PICK"
			a.LocationCodes = []string{"WH1-PCK-PK1"}
			a.Amr.FleetID = "AMR2"
		})},
			`area PICK: amr.areaId "RACK_FACE" is already bound by area RACK_FACE`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := layout.New(withAreas(c.areas...))
			if !errors.Is(err, layout.ErrInvalid) || err.Error() != "invalid material-flow layout: "+c.want {
				t.Fatalf("New = %v, want ErrInvalid with the exact text %q", err, c.want)
			}
		})
	}
}

// A Layout keeps its own copy of the areas: mutating the Spec after New changes nothing the layout answers.
func TestMutatingTheSpecAreasAfterNewChangesNothing(t *testing.T) {
	s := withAreas(rackFace())
	l := mustNew(t, s)
	s.Areas[0].LocationCodes[0] = "MUTATED"
	s.Areas[0].LocationCodes = append(s.Areas[0].LocationCodes, gtpCode)
	s.Areas[0].Name = "MUTATED"
	s.Areas[0].Amr = layout.AreaBinding{FleetID: "AMR9", AreaID: "MUTATED"}
	a, ok := l.Area("RACK_FACE")
	if !ok || a.Name != "RACK_FACE" || a.Amr != (layout.AreaBinding{FleetID: "AMR1", AreaID: "RACK_FACE"}) {
		t.Fatalf("Area(RACK_FACE) = %+v %v after the Spec changed", a, ok)
	}
	if len(a.LocationCodes) != 2 || a.LocationCodes[0] != out1 || a.LocationCodes[1] != out2 {
		t.Fatalf("LocationCodes = %v after the Spec changed", a.LocationCodes)
	}
	if p := a.Places(); len(p) != 2 || p[0] != resolve(t, l, out1) || p[1] != resolve(t, l, out2) {
		t.Fatalf("Places = %+v after the Spec changed", p)
	}
	if _, ok := l.Area("MUTATED"); ok {
		t.Fatal("the renamed Spec area is answered")
	}
	if _, ok := l.AreaOf(resolve(t, l, gtpCode)); ok {
		t.Fatal("the station appended to the Spec area is answered")
	}
	if _, ok := l.AreaByBinding("AMR9", "MUTATED"); ok {
		t.Fatal("the rebound Spec area is answered")
	}
}
