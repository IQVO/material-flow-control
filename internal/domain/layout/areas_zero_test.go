package layout_test

import (
	"testing"

	"github.com/IQVO/material-flow-control/internal/domain/layout"
)

// A Place is zero when it has no Kind, whatever its Code says: the zero marker
// of this package is the Kind, not the Code. No area contains a zero place and
// AreaOf answers none for it, so a place built by hand from a code alone is
// never taken for one the layout resolved. Resolve places through the layout;
// never build one from a code.
func TestAKindlessPlaceWithAKnownCodeIsNeitherContainedNorAnswered(t *testing.T) {
	l := mustNew(t, withAreas(gtp()))
	kindless := layout.Place{Code: "ST1"}
	if !kindless.IsZero() {
		t.Fatal("Place{Code} without a Kind must be zero by the package's IsZero")
	}
	a, _ := l.Area("GTP")
	if a.Contains(kindless) {
		t.Fatal("a kind-less place with a known code is contained")
	}
	if _, ok := l.AreaOf(kindless); ok {
		t.Fatal("AreaOf answered a kind-less place with a known code")
	}
}
