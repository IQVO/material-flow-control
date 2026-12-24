package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/config"
	"github.com/IQVO/material-flow-control/internal/domain/layout"
)

const (
	out1 = "WH1-AUTO-ASRS-ASRS1-01-00-OUT1"
	out2 = "WH1-AUTO-ASRS-ASRS1-02-00-OUT2"
)

// areaLayout is the example floor (config/flow-layout.example.yaml, which itself carries no areas) with two
// automation areas: the rack face over the two output ports, and the goods-to-person station named by both its ids.
const areaLayout = `siteId: WH1
fleet:
  fleetId: AMR1
  legsPerRobotHour: 30
asrs:
  - asrsId: ASRS1
    locationCode: WH1-AUTO-ASRS-ASRS1-00-00-S
    retrievalsPerUnitHour: 60
    ports:
      - {portId: IN1, kind: INPUT, locationCode: WH1-AUTO-ASRS-ASRS1-01-00-IN1, handoffPointId: ASRS1-IN1}
      - {portId: OUT1, kind: OUTPUT, locationCode: WH1-AUTO-ASRS-ASRS1-01-00-OUT1, handoffPointId: ASRS1-OUT1}
      - {portId: IN2, kind: INPUT, locationCode: WH1-AUTO-ASRS-ASRS1-02-00-IN2, handoffPointId: ASRS1-IN2}
      - {portId: OUT2, kind: OUTPUT, locationCode: WH1-AUTO-ASRS-ASRS1-02-00-OUT2, handoffPointId: ASRS1-OUT2}
stations:
  - {stationId: ST1, locationCode: WH1-GTP-ST1, handoffPointId: ST1, bufferLimit: 2}
handoffs:
  - {locationCode: WH1-RCV-DEC1, handoffPointId: ST2, kind: DECANT}
  - {locationCode: WH1-PCK-PK1, handoffPointId: PK1, kind: PACK}
  - {locationCode: WH1-FWD-FWD1, handoffPointId: FWD1, kind: FORWARD}
clarificationPoints:
  - {locationCode: WH1-CLR-CLR1, handoffPointId: CLR1}
areas:
  - name: RACK_FACE
    locationCodes: [WH1-AUTO-ASRS-ASRS1-01-00-OUT1, WH1-AUTO-ASRS-ASRS1-02-00-OUT2]
    amr: {fleetId: AMR1, areaId: RACK_FACE}
  - name: GTP
    locationCodes: [ST1, WH1-GTP-ST1]
    amr: {fleetId: AMR1, areaId: STATION_1}
`

func TestTheAreasBlockParsesIntoTheLayoutAreas(t *testing.T) {
	l, err := config.ParseLayout([]byte(areaLayout))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name  string
		codes []string
		amr   layout.AreaBinding
	}{
		{"GTP", []string{"ST1", "WH1-GTP-ST1"}, layout.AreaBinding{FleetID: "AMR1", AreaID: "STATION_1"}},
		{"RACK_FACE", []string{out1, out2}, layout.AreaBinding{FleetID: "AMR1", AreaID: "RACK_FACE"}},
	}
	got := l.Areas()
	if len(got) != len(want) {
		t.Fatalf("Areas = %+v, want %d areas", got, len(want))
	}
	for i, w := range want {
		if a := got[i]; a.Name != w.name || a.Amr != w.amr || !slices.Equal(a.LocationCodes, w.codes) {
			t.Fatalf("Areas[%d] = %+v, want %s %v %+v", i, a, w.name, w.codes, w.amr)
		}
	}
	assertAreaPlaces(t, l, got)
}

// assertAreaPlaces is the rest of TestTheAreasBlockParsesIntoTheLayoutAreas, split for cyclop (max 15): the resolved
// places of each area and the binding lookup.
func assertAreaPlaces(t *testing.T, l *layout.Layout, got []layout.Area) {
	t.Helper()
	if p := got[0].Places(); len(p) != 1 || p[0].Kind != layout.PlaceStation || p[0].Code != "ST1" || p[0].HandoffPointID != "ST1" {
		t.Fatalf("GTP places = %+v, want the one station place", p)
	}
	if p := got[1].Places(); len(p) != 2 || p[0].HandoffPointID != "ASRS1-OUT1" || p[1].HandoffPointID != "ASRS1-OUT2" {
		t.Fatalf("RACK_FACE places = %+v, want the two output ports", p)
	}
	if a, ok := l.AreaByBinding("AMR1", "RACK_FACE"); !ok || a.Name != "RACK_FACE" {
		t.Fatalf("AreaByBinding(AMR1, RACK_FACE) = %+v %v", a, ok)
	}
}

func TestALayoutWithoutAreasLoadsWithNone(t *testing.T) {
	l, err := config.LoadLayout("../../config/flow-layout.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if areas := l.Areas(); len(areas) != 0 {
		t.Fatalf("the example layout carries areas: %+v", areas)
	}
	if _, ok := l.AreaByBinding("AMR1", "RACK_FACE"); ok {
		t.Fatal("a layout without areas answered a binding")
	}
}

// The decoder stays strict inside the block: a misspelt key is a decode error naming the file, never a silent default.
func TestAMisspeltKeyInsideAnAreaNamesTheFile(t *testing.T) {
	for _, c := range []struct{ misspelt, key string }{
		{"locationCodes:", "locationcodes"},
		{"areaId:", "areaid"},
		{"amr:", "amrMap"},
	} {
		t.Run(c.key, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "layout.yaml")
			if err := os.WriteFile(path, []byte(strings.Replace(areaLayout, c.misspelt, c.key+":", 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := config.LoadLayout(path)
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), c.key) {
				t.Fatalf("LoadLayout = %v, want a decode error naming the file and %q", err, c.key)
			}
			if errors.Is(err, layout.ErrInvalid) {
				t.Fatalf("LoadLayout = %v: a misspelt key is a decode error, not a validation error", err)
			}
		})
	}
}

func TestABlankAreaNameIsAnInvalidLayout(t *testing.T) {
	_, err := config.ParseLayout([]byte(strings.Replace(areaLayout, "name: RACK_FACE", "name:", 1)))
	if !errors.Is(err, layout.ErrInvalid) || !strings.Contains(err.Error(), "areas[0]: name is required") {
		t.Fatalf("ParseLayout = %v, want ErrInvalid naming the area entry", err)
	}
}
