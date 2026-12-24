package layout

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxAreaNameLength is the longest automation area name, in characters.
const maxAreaNameLength = 128

// AreaBinding is the fleet area an automation area is bound to: the layout's one AMR fleet and an area of its map.
type AreaBinding struct {
	FleetID string
	AreaID  string
}

// Area is a named group of the layout's places bound to a fleet area. Immutable after New, which resolves every
// LocationCode (a station may be named by its station id and by its location code: one place) and keeps the
// distinct places in configured order.
type Area struct {
	Name          string
	LocationCodes []string
	Amr           AreaBinding
	places        []Place
}

// Contains reports whether p is a place of the area (by Place.Code, the canonical reference); false for a zero place.
func (a Area) Contains(p Place) bool {
	if p.IsZero() {
		return false
	}
	return slices.ContainsFunc(a.places, func(x Place) bool { return x.Code == p.Code })
}

// Places returns a copy of the resolved places, in LocationCodes order.
func (a Area) Places() []Place { return append([]Place(nil), a.places...) }

// snapshot returns the area with its own copy of its location codes and places: never hand out the layout's slices.
func (a Area) snapshot() Area {
	a.LocationCodes = append([]string(nil), a.LocationCodes...)
	a.places = append([]Place(nil), a.places...)
	return a
}

// Area returns the automation area of name, with its own copy of its location codes and places.
func (l *Layout) Area(name string) (Area, bool) {
	a, ok := l.areas[name]
	return a.snapshot(), ok
}

// Areas lists the automation areas in ascending name order, each with its own copy of its slices.
func (l *Layout) Areas() []Area {
	out := make([]Area, 0, len(l.areas))
	for _, a := range l.areas {
		out = append(out, a.snapshot())
	}
	// Unique names: a comparison with no operator to mutate.
	slices.SortFunc(out, func(a, b Area) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// AreaOf returns the automation area p is a place of, by Place.Code; false for a zero place or a place outside
// every area.
func (l *Layout) AreaOf(p Place) (Area, bool) {
	if p.IsZero() {
		return Area{}, false
	}
	name, ok := l.areaOfCode[p.Code]
	if !ok {
		return Area{}, false
	}
	return l.Area(name)
}

// AreaByBinding returns the automation area bound to areaID of fleetID.
func (l *Layout) AreaByBinding(fleetID, areaID string) (Area, bool) {
	name, ok := l.areaByBinding[areaID]
	if !ok {
		return Area{}, false
	}
	if a := l.areas[name]; a.Amr.FleetID == fleetID {
		return a.snapshot(), true
	}
	return Area{}, false
}

// addArea validates the area (the rules of the configuration reference, in that order) and registers it: by name,
// by the canonical code of each of its places, and by the fleet area it is bound to.
func (l *Layout) addArea(i int, a Area) error {
	if err := checkAreaName(i, a.Name); err != nil {
		return err
	}
	if _, dup := l.areas[a.Name]; dup {
		return invalid("duplicate area %q", a.Name)
	}
	if len(a.LocationCodes) == 0 {
		return invalid("area %s: at least one locationCode is required", a.Name)
	}
	places, err := l.areaPlaces(a)
	if err != nil {
		return err
	}
	if err := l.checkAreaBinding(a); err != nil {
		return err
	}
	a.places = places
	l.areas[a.Name] = a
	l.areaByBinding[a.Amr.AreaID] = a.Name
	return nil
}

// checkAreaName applies the name rules in order: present, trimmed, then 1 to maxAreaNameLength characters without
// control characters (counted as characters, not bytes, as every 1-to-128 rule of this repo).
func checkAreaName(i int, name string) error {
	if blank(name) {
		return invalid("areas[%d]: name is required", i)
	}
	if err := checkTrimmed(fmt.Sprintf("areas[%d]", i), "name", name); err != nil {
		return err
	}
	if utf8.RuneCountInString(name) > maxAreaNameLength || strings.ContainsFunc(name, unicode.IsControl) {
		return invalid("areas[%d]: name must be 1 to 128 characters without control characters", i)
	}
	return nil
}

// areaPlaces resolves the area's location codes through byRef (a station is found by its station id and by its
// location code: one place) and keeps the distinct places in configured order. Each place is registered under its
// canonical Place.Code as it is resolved, so a place is in at most one area and the same area may name it twice.
func (l *Layout) areaPlaces(a Area) ([]Place, error) {
	entry := fmt.Sprintf("area %s", a.Name)
	places := make([]Place, 0, len(a.LocationCodes))
	for _, code := range a.LocationCodes {
		if err := checkTrimmed(entry, "locationCode", code); err != nil {
			return nil, err
		}
		p, ok := l.byRef[code]
		if !ok {
			return nil, invalid("area %s: locationCode %q is not a place of this layout", a.Name, code)
		}
		other, dup := l.areaOfCode[p.Code]
		if dup && other != a.Name {
			return nil, invalid("area %s: locationCode %q is a place already in area %s", a.Name, code, other)
		}
		if !dup {
			places = append(places, p)
			l.areaOfCode[p.Code] = a.Name
		}
	}
	return places, nil
}

// checkAreaBinding applies the binding rules in order: areaId present, trimmed, bound by one area, and the
// layout's fleet.
func (l *Layout) checkAreaBinding(a Area) error {
	if blank(a.Amr.AreaID) {
		return invalid("area %s: amr.areaId is required", a.Name)
	}
	if err := checkTrimmed(fmt.Sprintf("area %s", a.Name), "amr.areaId", a.Amr.AreaID); err != nil {
		return err
	}
	if other, dup := l.areaByBinding[a.Amr.AreaID]; dup && other != a.Name {
		return invalid("area %s: amr.areaId %q is already bound by area %s", a.Name, a.Amr.AreaID, other)
	}
	if a.Amr.FleetID != l.spec.Fleet.FleetID {
		return invalid("area %s: amr.fleetId %q is not the layout fleet %q", a.Name, a.Amr.FleetID, l.spec.Fleet.FleetID)
	}
	return nil
}
