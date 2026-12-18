package config_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/config"
	"github.com/IQVO/material-flow-control/internal/domain/layout"
)

// FuzzParseLayout: any bytes either parse to a layout or are refused, never a panic; an accepted layout is
// internally consistent: every AS/RS, station and port the accessors list resolves to a place, the stations are
// listed in ascending id order, every robot place is found again by its handoff point, and the clarification point
// exists (routing relies on it).
func FuzzParseLayout(f *testing.F) {
	example, err := os.ReadFile("../../config/flow-layout.example.yaml")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(example)
	f.Add([]byte(""))
	// several stations, declared out of order: Stations() must list them by id
	f.Add([]byte(strings.Replace(string(example), "stations:\n", "stations:\n"+
		"  - {stationId: ST9, locationCode: S9, handoffPointId: H9, bufferLimit: 1}\n"+
		"  - {stationId: ST3, locationCode: S3, handoffPointId: H3, bufferLimit: 1}\n"+
		"  - {stationId: ST7, locationCode: S7, handoffPointId: H7, bufferLimit: 1}\n"+
		"  - {stationId: ST5, locationCode: S5, handoffPointId: H5, bufferLimit: 1}\n", 1)))
	f.Add([]byte("siteId: X\n"))
	f.Add([]byte("siteId: WH1\nfleet: {fleetId: AMR1}\nclarificationPoints:\n  - {locationCode: C, handoffPointId: C1}\n"))
	f.Add([]byte("- a\n- b\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		l, err := config.ParseLayout(b)
		if err != nil {
			if l != nil {
				t.Fatalf("ParseLayout answered a layout and %v", err)
			}
			return
		}
		checkLayout(t, l, b)
	})
}

func checkLayout(t *testing.T, l *layout.Layout, b []byte) {
	t.Helper()
	if l.ClarificationPoint().IsZero() {
		t.Fatalf("an accepted layout has no clarification point: %q", b)
	}
	var ids []string
	for _, st := range l.Stations() {
		ids = append(ids, st.StationID)
		p, ok := l.Resolve(st.StationID)
		if !ok || p.StationID != st.StationID || !p.AMR() {
			t.Fatalf("station %s does not resolve to a robot place: %+v %v", st.StationID, p, ok)
		}
		if back, ok := l.ByHandoffPoint(p.HandoffPointID); !ok || back.Code != p.Code {
			t.Fatalf("handoff point %s of station %s does not lead back to it", p.HandoffPointID, st.StationID)
		}
	}
	if !slices.IsSorted(ids) {
		t.Fatalf("Stations() = %v is not in ascending id order", ids)
	}
	for _, id := range l.AsrsIDs() {
		a, _ := l.Asrs(id)
		if p, ok := l.AsrsPlace(id); !ok || p.AsrsID != id {
			t.Fatalf("AS/RS %s has no logical place", id)
		}
		for _, port := range a.Ports {
			if p, ok := l.Port(id, port.PortID); !ok || p.PortID != port.PortID {
				t.Fatalf("port %s/%s does not resolve", id, port.PortID)
			}
		}
	}
}
