package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

// qualified lists the package-qualified identifiers ("postgres.NewPool") a function of main.go selects.
func qualified(t *testing.T, fn string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == fn {
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					if pkg, ok := sel.X.(*ast.Ident); ok {
						out = append(out, pkg.Name+"."+sel.Sel.Name)
					}
				}
				return true
			})
		}
	}
	if len(out) == 0 {
		t.Fatalf("no function %s in main.go", fn)
	}
	return out
}

// The read tools read through the READ ONLY pool and the two restriction tools write through the read-write one: the
// agent sensor allows both constructors in this directory, so this test is what keeps them apart.
func TestTheReadsUseTheReadOnlyPoolAndTheWritesTheReadWritePool(t *testing.T) {
	reads, writes := qualified(t, "buildReads"), qualified(t, "buildWrites")
	if !slices.Contains(reads, "postgres.NewReadOnlyPool") || slices.Contains(reads, "postgres.NewPool") {
		t.Errorf("buildReads selects %v, want the READ ONLY pool and not the read-write one", reads)
	}
	if !slices.Contains(writes, "postgres.NewPool") || slices.Contains(writes, "postgres.NewReadOnlyPool") {
		t.Errorf("buildWrites selects %v, want the read-write pool and not the READ ONLY one", writes)
	}
}

// Both sides take the default tunables (the cancellation deadline equals cmd/api's default).
func TestBothSidesTakeTheDefaultTunables(t *testing.T) {
	for _, fn := range []string{"buildReads", "buildWrites"} {
		if got := qualified(t, fn); !slices.Contains(got, "usecases.DefaultConfig") || slices.Contains(got, "usecases.Config") {
			t.Errorf("%s selects %v, want usecases.DefaultConfig and no Config literal", fn, got)
		}
	}
}
