package architecture

// Agent surface fitness (ADR 0007, amended by ADR 0010): the A2A agent is a READ-ONLY adapter, and the MCP server is
// read-only except for one write seam, the RestrictionWrites interface of its two authority L3 restriction tools.
//
//   - TestA2AAdapterDependencyRule: the A2A adapter depends only on the application and domain
//     layers, and nothing in internal/ depends on it (the MCP twin is TestMCPAdapterDependencyRule).
//   - TestAgentSurfacesExposeOnlyTheirApprovedWrites: an ALLOWLIST sensor over each adapter and its cmd/ composition
//     root, with one allowlist per surface AND per directory. The adapter's `Reads` seam holds exactly the listed read
//     methods, and where a surface declares writes its `RestrictionWrites` seam holds exactly the listed methods; the only
//     usecases/ports/postgres/events identifiers the sources of a directory may reference are the ones its allowlist names
//     (a qualifier is resolved through the file's imports to its import path, so an alias cannot launder a write seam, and
//     a dot or aliased import of a guarded package is itself refused); and no write-side adapter (Kafka, the Kafka
//     consumers, outbox, the asrs-control and amr-fleet-control clients, the memory doubles), no sibling inbound adapter
//     and no outbound A2A client is imported. The MCP adapter directory names value types and the seam only; the MCP cmd
//     directory alone may construct the write side. Allowlist, not denylist: a new write use case is refused without
//     having to be named here first. Both surfaces are built (no "not built yet" branch), so a missing adapter or cmd/
//     directory fails instead of passing vacuously.
//   - TestAgentReadOnlySensorBites proves each rule fires on code fixtures, so the sensor cannot
//     pass vacuously.
//   - No write METHOD (agentWriteVerbs) is selected on any value, and no raw driver (pgx, database/sql) is imported;
//     TestAgentReadOnlySensorRefusesWriteMethodsAndRawDrivers bites. That sensor cannot refuse an unapproved use-case
//     method selected on the seam's value: the per-directory allowlist is the guard (ADR 0010).

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	archgo "github.com/arch-go/arch-go/api"
	"github.com/arch-go/arch-go/api/configuration"
)

func TestA2AAdapterDependencyRule(t *testing.T) {
	moduleInfo := configuration.Load(modulePath)
	t.Run("a2a adapter depends only on application and domain", func(t *testing.T) {
		assertArchGoPasses(t, archgo.CheckArchitecture(moduleInfo, configuration.Config{DependenciesRules: []*configuration.DependenciesRule{{
			Package: "**.internal.adapters.inbound.a2a.**",
			ShouldOnlyDependsOn: &configuration.Dependencies{Internal: []string{"**.internal.adapters.inbound.a2a.**",
				"**.internal.application.**", "**.internal.domain.**"}},
		}}}))
	})
	t.Run("nothing else depends on the a2a adapter", func(t *testing.T) {
		assertArchGoPasses(t, archgo.CheckArchitecture(moduleInfo, configuration.Config{DependenciesRules: []*configuration.DependenciesRule{{
			Package:            "**.internal.**",
			ShouldNotDependsOn: &configuration.Dependencies{Internal: []string{"**.internal.adapters.inbound.a2a.**"}},
		}}}))
	})
}

// agentSurface is one read-only agent adapter and its composition root.
type agentSurface struct {
	name, adapterDir, cmdDir string
	reads                    []string                       // the exact method set of the adapter's Reads seam, sorted
	writes                   []string                       // the exact method set of the adapter's RestrictionWrites seam, sorted; nil: no write seam
	allowed                  map[string]map[string][]string // per directory (agentAdapter, agentCmd): qualifier -> identifiers
	forbidSibling            string                         // the other agent adapter, never imported
	charter                  string                         // what the violation says the surface may do
}

// The two directories of a surface.
const (
	agentAdapter = "adapter"
	agentCmd     = "cmd"
)

// agentReads is the read method set of both Reads seams (*usecases.Reader implements it).
var agentReads = []string{"EquipmentUnits", "OrderDetail", "Station", "Subsystems", "Track", "Transport"}

// agentWrites is the method set of the MCP adapter's RestrictionWrites seam (*usecases.Service implements it).
var agentWrites = []string{"LiftRestriction", "PreviewRestriction", "RequestRestriction", "Restriction"}

// withIdents is base with extra identifiers added per qualifier (base is not modified).
func withIdents(base map[string][]string, extra map[string][]string) map[string][]string {
	out := map[string][]string{}
	for k, v := range base {
		out[k] = slices.Clone(v)
	}
	for k, v := range extra {
		out[k] = append(out[k], v...)
	}
	return out
}

var agentSurfaces = []agentSurface{
	{"mcp", "../adapters/inbound/mcp", "../../cmd/mcp", agentReads, agentWrites, map[string]map[string][]string{
		// the adapter names value types, the seam and the errors of the two restriction tools: no constructor
		agentAdapter: withIdents(agentReadAllowed, map[string][]string{"usecases": {"RestrictionRequest", "RestrictionView", "RestrictionPreview",
			"ErrInvalidRestriction", "ErrUnknownArea", "ErrAreaAlreadyRestricted", "ErrRestrictionConflict", "ErrRestrictionNotFound"}}),
		// the composition root alone builds the write side: a second pool, the unit of work, the lock, the repositories, the sink
		agentCmd: withIdents(agentReadAllowed, map[string][]string{"usecases": {"NewService", "Deps"}, "postgres": {"NewPool", "NewUnitOfWork",
			"NewFlowLock", "NewCommands", "NewProcessedEvents", "NewOutboxRepo", "NewRestrictions"}, "events": {"NewSink"}}),
	}, "/internal/adapters/inbound/a2a", "the mcp surface exposes only the L1 reads and the RestrictionWrites seam (ADR 0010)"},
	{"a2a", "../adapters/inbound/a2a", "../../cmd/a2a", agentReads, nil, map[string]map[string][]string{
		agentAdapter: agentReadAllowed, agentCmd: agentReadAllowed,
	}, "/internal/adapters/inbound/mcp", "the a2a surface is read-only (ADR 0007)"},
}

// agentReadAllowed maps a package qualifier to the identifiers a READ-ONLY agent source may reference through it.
// Anything else (a write use case, the unit of work, the outbox, the event sink) is a violation. Every guarded package
// has a key, so a package a surface may not use at all has an empty list.
var agentReadAllowed = map[string][]string{
	"ports": {},
	"usecases": {"NewReader", "ReadDeps", "Reader", "DefaultConfig", "Config", "TransportView", "TrackView",
		"ErrRequestNotFound", "ErrTrackNotFound", "ErrStationNotFound", "ErrInvalidRequest",
		"ErrAsrsNotFound",      // carry (Task 20 review): the read-only AS/RS lookup refusal
		"ErrTransportExpired"}, // ruling P4-R22: the read of a request whose order the retention purged
	// ruling P4-R17: the read pool is NewReadOnlyPool (every transaction READ ONLY); NewPool is cmd/api's.
	"postgres": {"MigrationsURL", "RunMigrations", "NewReadOnlyPool", "NewRequests", "NewOrders", "NewTracks",
		"NewStations", "NewCapacities", "NewUnits"},
	"events": {},
}

// agentForbiddenImports are import-path fragments no agent source may use, and why.
var agentForbiddenImports = map[string]string{
	"a2a-go/v2/a2aclient":                       "an outbound A2A client (the agent only answers)",
	"github.com/segmentio/kafka-go":             "Kafka: a read-only surface never dials Kafka",
	"/internal/adapters/outbound/kafka":         "Kafka: a read-only surface publishes no fact",
	"/internal/adapters/inbound/kafka":          "the subsystem fact consumers: only cmd/api consumes",
	"/internal/adapters/outbound/outbox":        "the outbox relay: a read-only surface never publishes",
	"/internal/adapters/outbound/asrs":          "the asrs-control client: only cmd/api calls a subsystem (its dispatcher and its restriction tick)",
	"/internal/adapters/outbound/amr":           "the amr-fleet-control client: only cmd/api calls a subsystem (its dispatcher and its restriction tick)",
	"/internal/adapters/outbound/subsystemhttp": "the subsystem REST transport: only cmd/api calls a subsystem (its dispatcher and its restriction tick)",
	"/internal/adapters/outbound/memory":        "the in-memory test doubles (real Postgres only at runtime)",
	"/internal/adapters/inbound/http":           "the REST adapter (the inbound adapters are siblings)",
}

// agentSourceViolations judges a source of the surface's adapter directory.
func agentSourceViolations(s agentSurface, filename string, src any) ([]string, error) {
	return agentSourceViolationsIn(s, agentAdapter, filename, src)
}

// agentSourceViolationsIn judges a source of one directory (agentAdapter or agentCmd) of the surface.
func agentSourceViolationsIn(s agentSurface, dir, filename string, src any) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), filename, src, 0)
	if err != nil {
		return nil, err
	}
	allowed := s.allowed[dir]
	out := agentImportViolations(s, allowed, f)
	out = append(out, agentSelectorViolations(allowed, f)...)
	names, _ := agentQualifiers(f)
	out = append(out, agentWriteMethodViolations(f, names)...) // carry (Task 21 review)
	return append(out, agentReadsViolations(s, f)...), nil
}

func agentImportViolations(s agentSurface, allowed map[string][]string, f *ast.File) []string {
	var out []string
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		for fragment, why := range agentForbiddenImports {
			if strings.Contains(path, fragment) {
				out = append(out, "imports "+path+": "+why)
			}
		}
		if key := guardedKey(path); key != "" && len(allowed[key]) == 0 {
			out = append(out, "imports "+path+": no identifier of "+key+" is on the allowlist of this directory")
		}
		if strings.Contains(path, s.forbidSibling) {
			out = append(out, "imports "+path+": the agent adapters are siblings")
		}
	}
	return out
}

// agentGuardedPackages maps the import-path suffix of each guarded package to its allowlist key. carry (Task 20
// review): the allowlist applies by IMPORT PATH, whatever local name a file binds the package to.
var agentGuardedPackages = map[string]string{
	"/internal/application/usecases":       "usecases",
	"/internal/application/ports":          "ports",
	"/internal/adapters/outbound/postgres": "postgres",
	"/internal/adapters/outbound/events":   "events",
}

// guardedKey is the allowlist key of an import path, "" when the path is not a guarded package.
func guardedKey(path string) string {
	for suffix, key := range agentGuardedPackages {
		if strings.HasSuffix(path, suffix) {
			return key
		}
	}
	return ""
}

// agentQualifiers resolves every local package name of f to its import path (the alias, or the last path
// element), and refuses a dot or aliased import of a guarded package: a dot import hides every selector the
// allowlist reads, and an alias only obscures which package a reader sees.
func agentQualifiers(f *ast.File) (map[string]string, []string) {
	names, out := map[string]string{}, []string(nil)
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		local := path[strings.LastIndex(path, "/")+1:]
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if key := guardedKey(path); key != "" && imp.Name != nil && local != "_" {
			if local == "." {
				out = append(out, "dot-imports "+path+": a guarded package must be referenced as "+key+".<Name>")
				continue
			}
			if local != key {
				out = append(out, "imports "+path+" as "+local+": a guarded package must keep its name "+key)
			}
		}
		names[local] = path
	}
	return names, out
}

func agentSelectorViolations(allowedFor map[string][]string, f *ast.File) []string {
	names, out := agentQualifiers(f)
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Obj != nil { // not a qualifier, or a variable declared in this file
			return true
		}
		key := pkg.Name // a qualifier no import binds (fixtures): judged by its name
		if path, imported := names[pkg.Name]; imported {
			key = guardedKey(path)
		}
		if allowed, guarded := allowedFor[key]; guarded && !slices.Contains(allowed, sel.Sel.Name) {
			out = append(out, "references "+pkg.Name+"."+sel.Sel.Name+" ("+key+"), which is not on the allowlist of this directory")
		}
		return true
	})
	return out
}

// agentReadsViolations pins the method set of the Reads seam and, where the surface has one, of the RestrictionWrites seam.
func agentReadsViolations(s agentSurface, f *ast.File) []string {
	out := seamViolations(f, "Reads", s.reads)
	if s.writes != nil {
		out = append(out, seamViolations(f, "RestrictionWrites", s.writes)...)
	}
	return out
}

// seamViolations compares the method set of the interface type named seam in f with want (sorted); a file without the
// type has no violation.
func seamViolations(f *ast.File, seam string, want []string) []string {
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != seam {
			return true
		}
		iface, ok := spec.Type.(*ast.InterfaceType)
		if !ok {
			return true
		}
		var got []string
		for _, m := range iface.Methods.List {
			for _, name := range m.Names {
				got = append(got, name.Name)
			}
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			out = append(out, seam+" declares "+strings.Join(got, ",")+", want exactly "+strings.Join(want, ","))
		}
		return false
	})
	return out
}

// agentDirs are the two directories of a surface, keyed by their role.
func agentDirs(s agentSurface) map[string]string {
	return map[string]string{agentAdapter: s.adapterDir, agentCmd: s.cmdDir}
}

func TestAgentSurfacesExposeOnlyTheirApprovedWrites(t *testing.T) {
	for _, s := range agentSurfaces {
		for dir, root := range agentDirs(s) {
			files := goFilesUnder(t, root, false)
			if len(files) == 0 {
				t.Fatalf("no %s sources under %s; the sensor is looking in the wrong place", s.name, root)
			}
			t.Logf("checking %d %s sources under %s", len(files), s.name, root)
			for _, path := range files {
				for _, v := range agentFileViolations(t, s, dir, path) {
					t.Errorf("%s %s (%s)", path, v, s.charter)
				}
			}
		}
	}
}

func agentFileViolations(t *testing.T, s agentSurface, dir, path string) []string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	violations, err := agentSourceViolationsIn(s, dir, path, src)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return violations
}

func TestAgentReadOnlySensorBites(t *testing.T) {
	a2aSurface, mcpSurface := agentSurfaces[1], agentSurfaces[0]
	bad := map[string]string{
		"a write use case":        "package x\nvar _ = usecases.NewService\n",
		"the unit of work":        "package x\nvar _ = postgres.NewUnitOfWork\n",
		"the flow lock":           "package x\nvar _ = postgres.NewFlowLock\n",
		"the outbox repo":         "package x\nvar _ = postgres.NewOutboxRepo\n",
		"the command outbox":      "package x\nvar _ = postgres.NewCommands\n",
		"a port":                  "package x\nvar _ = ports.UnitOfWork\n",
		"a Kafka import":          "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/outbound/kafka\"\n",
		"kafka-go":                "package x\nimport _ \"github.com/segmentio/kafka-go\"\n",
		"the fact consumers":      "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/inbound/kafka\"\n",
		"the outbox relay":        "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/outbound/outbox\"\n",
		"the event sink":          "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/outbound/events\"\n",
		"the asrs-control client": "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/outbound/asrs\"\n",
		"the amr client":          "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/outbound/amr\"\n",
		"the subsystem transport": "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/outbound/subsystemhttp\"\n",
		"an A2A client":           "package x\nimport _ \"github.com/a2aproject/a2a-go/v2/a2aclient\"\n",
		"a memory double":         "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory\"\n",
		"the REST adapter":        "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/inbound/http\"\n",
		"the sibling MCP adapter": "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/inbound/mcp\"\n",
		"a write method on Reads": "package x\ntype Reads interface{ EquipmentUnits(); OrderDetail(); Station(); Subsystems(); Track(); Transport(); Cancel() }\n",
		"a missing read method":   "package x\ntype Reads interface{ Transport() }\n",
		// carry (Task 20 review): the allowlist resolves a qualifier through the file's imports, so a local
		// alias or a dot import of a guarded package cannot launder a write seam past it.
		"an aliased write use case": "package x\nimport uc \"" + modulePath + "/internal/application/usecases\"\nvar _ = uc.NewService\n",
		"an aliased unit of work":   "package x\nimport pg \"" + modulePath + "/internal/adapters/outbound/postgres\"\nvar _ = pg.NewUnitOfWork\n",
		"an aliased port":           "package x\nimport p \"" + modulePath + "/internal/application/ports\"\nvar _ = p.UnitOfWork\n",
		"an aliased guarded import": "package x\nimport uc \"" + modulePath + "/internal/application/usecases\"\nvar _ = uc.NewReader\n",
		"a dot import":              "package x\nimport . \"" + modulePath + "/internal/application/usecases\"\nvar _ = NewService\n",
		// ruling P4-R17: an agent's pool is read-only; cmd/api's read-write NewPool is refused.
		"a read-write pool": "package x\nvar _ = postgres.NewPool\n",
	}
	for name, src := range bad {
		if got, err := agentSourceViolations(a2aSurface, "fixture.go", src); err != nil || len(got) == 0 {
			t.Errorf("the sensor does not flag %s (violations=%v, err=%v)", name, got, err)
		}
	}
	good := "package x\n// usecases.NewService and postgres.NewUnitOfWork are only named in this comment\n" +
		"import _ \"github.com/a2aproject/a2a-go/v2/a2asrv\"\n" +
		"var _ = usecases.NewReader\nvar _ = postgres.NewOrders\n" +
		"type Reads interface{ Transport(); OrderDetail(); Track(); Station(); Subsystems(); EquipmentUnits() }\n"
	if got, err := agentSourceViolations(a2aSurface, "fixture.go", good); err != nil || len(got) != 0 {
		t.Errorf("false positive on the read wiring: %v (err=%v)", got, err)
	}
	// carry (Task 20 review): cmd/mcp's own aliases name packages the allowlist does not guard, and a guarded
	// local NAME bound to another import path is not that package.
	mcpWiring := "package x\nimport inboundmcp \"" + modulePath + "/internal/adapters/inbound/mcp\"\n" +
		"import layoutconfig \"" + modulePath + "/internal/config\"\nimport usecases \"example.com/elsewhere/usecases\"\n" +
		"var _ = inboundmcp.NewServer\nvar _ = layoutconfig.LoadLayout\nvar _ = usecases.NewService\n"
	if got, err := agentSourceViolations(mcpSurface, "fixture.go", mcpWiring); err != nil || len(got) != 0 {
		t.Errorf("false positive on cmd/mcp's aliased wiring: %v (err=%v)", got, err)
	}
	if got, _ := agentSourceViolations(mcpSurface, "fixture.go", "package x\nimport _ \"github.com/IQVO/material-flow-control/internal/adapters/inbound/a2a\"\n"); len(got) == 0 {
		t.Error("the sensor does not flag the MCP sources importing the A2A adapter")
	}
}

// TestAgentSurfaceAllowlistsArePerDirectory proves ADR 0010's seam and nothing more: the MCP adapter names value types, the
// errors and the RestrictionWrites interface (no constructor, no pool, no sink); the MCP cmd directory alone builds the
// write side, with exactly the identifiers named; the A2A surface stays read-only in both directories.
func TestAgentSurfaceAllowlistsArePerDirectory(t *testing.T) {
	mcpSurface, a2aSurface := agentSurfaces[0], agentSurfaces[1]
	use := func(qualifier, name string) string { return "package x\nvar _ = " + qualifier + "." + name + "\n" }
	type fixture struct {
		surface agentSurface
		dir     string
		src     string
		flagged bool
	}
	cases := map[string]fixture{}
	for _, q := range [][2]string{{"usecases", "NewService"}, {"postgres", "NewPool"}, {"postgres", "NewUnitOfWork"}, {"events", "NewSink"},
		{"events", "NewSinkX"}, {"usecases", "Deps"}} {
		cases["the mcp adapter names "+q[0]+"."+q[1]] = fixture{mcpSurface, agentAdapter, use(q[0], q[1]), true}
	}
	for _, name := range []string{"RestrictionRequest", "RestrictionView", "RestrictionPreview", "ErrInvalidRestriction", "ErrUnknownArea",
		"ErrAreaAlreadyRestricted", "ErrRestrictionConflict", "ErrRestrictionNotFound"} {
		cases["the mcp adapter may name usecases."+name] = fixture{mcpSurface, agentAdapter, use("usecases", name), false}
		cases["a2a adapter names usecases."+name] = fixture{a2aSurface, agentAdapter, use("usecases", name), true}
		cases["a2a cmd names usecases."+name] = fixture{a2aSurface, agentCmd, use("usecases", name), true}
	}
	for _, q := range [][2]string{{"usecases", "NewService"}, {"usecases", "Deps"}, {"postgres", "NewPool"}, {"postgres", "NewUnitOfWork"},
		{"postgres", "NewFlowLock"}, {"postgres", "NewCommands"}, {"postgres", "NewProcessedEvents"}, {"postgres", "NewOutboxRepo"},
		{"postgres", "NewRestrictions"}, {"events", "NewSink"}} {
		cases["the mcp cmd may name "+q[0]+"."+q[1]] = fixture{mcpSurface, agentCmd, use(q[0], q[1]), false}
		cases["a2a cmd names "+q[0]+"."+q[1]] = fixture{a2aSurface, agentCmd, use(q[0], q[1]), true}
		cases["a2a adapter names "+q[0]+"."+q[1]] = fixture{a2aSurface, agentAdapter, use(q[0], q[1]), true}
	}
	for _, q := range [][2]string{{"postgres", "NewCommandsX"}, {"events", "NewSinkX"}, {"usecases", "NewServiceX"}, {"usecases", "RestrictionRequest"},
		{"postgres", "NewAgent"}} {
		cases["the mcp cmd names "+q[0]+"."+q[1]] = fixture{mcpSurface, agentCmd, use(q[0], q[1]), true}
	}
	ev := "import _ \"" + modulePath + "/internal/adapters/outbound/events\"\n"
	cases["the mcp adapter imports the event sink"] = fixture{mcpSurface, agentAdapter, "package x\n" + ev, true}
	cases["the mcp cmd imports the event sink"] = fixture{mcpSurface, agentCmd, "package x\n" + ev + "var _ = events.NewSink\n", false}
	cases["a2a cmd imports the event sink"] = fixture{a2aSurface, agentCmd, "package x\n" + ev, true}
	cases["an aliased sink in the mcp cmd"] = fixture{mcpSurface, agentCmd, "package x\nimport ev \"" + modulePath + "/internal/adapters/outbound/events\"\nvar _ = ev.NewSink\n", true}
	seam := func(extra string) string {
		return "package x\ntype RestrictionWrites interface{ LiftRestriction(); PreviewRestriction(); RequestRestriction(); Restriction()" + extra + " }\n"
	}
	cases["the exact write seam"] = fixture{mcpSurface, agentAdapter, seam(""), false}
	cases["a write seam with CancelTransport"] = fixture{mcpSurface, agentAdapter, seam("; CancelTransport()"), true}
	cases["a write seam without PreviewRestriction"] = fixture{mcpSurface, agentAdapter,
		"package x\ntype RestrictionWrites interface{ LiftRestriction(); RequestRestriction(); Restriction() }\n", true}
	for name, c := range cases {
		got, err := agentSourceViolationsIn(c.surface, c.dir, "fixture.go", c.src)
		if err != nil || (len(got) != 0) != c.flagged {
			t.Errorf("%s: flagged=%v want %v (violations %v, err %v)", name, len(got) != 0, c.flagged, got, err)
		}
	}
}

// TestTheApprovedIdentifiersAreExactlyTheListedOnes pins every allowlist of ADR 0010 identifier by identifier: a widened
// list is a reviewed change of this test, never a silent one.
func TestTheApprovedIdentifiersAreExactlyTheListedOnes(t *testing.T) {
	readOnly := map[string][]string{"ports": {}, "usecases": {"NewReader", "ReadDeps", "Reader", "DefaultConfig", "Config", "TransportView", "TrackView",
		"ErrRequestNotFound", "ErrTrackNotFound", "ErrStationNotFound", "ErrInvalidRequest", "ErrAsrsNotFound", "ErrTransportExpired"},
		"postgres": {"MigrationsURL", "RunMigrations", "NewReadOnlyPool", "NewRequests", "NewOrders", "NewTracks", "NewStations", "NewCapacities", "NewUnits"},
		"events":   {}}
	mcpAdapter := map[string][]string{"ports": {}, "events": {}, "postgres": readOnly["postgres"], "usecases": append(slices.Clone(readOnly["usecases"]),
		"RestrictionRequest", "RestrictionView", "RestrictionPreview", "ErrInvalidRestriction", "ErrUnknownArea", "ErrAreaAlreadyRestricted",
		"ErrRestrictionConflict", "ErrRestrictionNotFound")}
	mcpCmd := map[string][]string{"ports": {}, "events": {"NewSink"}, "usecases": append(slices.Clone(readOnly["usecases"]), "NewService", "Deps"),
		"postgres": append(slices.Clone(readOnly["postgres"]), "NewPool", "NewUnitOfWork", "NewFlowLock", "NewCommands", "NewProcessedEvents",
			"NewOutboxRepo", "NewRestrictions")}
	want := map[string]map[string]map[string][]string{
		"mcp": {agentAdapter: mcpAdapter, agentCmd: mcpCmd},
		"a2a": {agentAdapter: readOnly, agentCmd: readOnly},
	}
	charters := map[string]string{"mcp": "the mcp surface exposes only the L1 reads and the RestrictionWrites seam (ADR 0010)", "a2a": "the a2a surface is read-only (ADR 0007)"}
	for _, s := range agentSurfaces {
		if s.charter != charters[s.name] {
			t.Errorf("%s: charter %q, want %q", s.name, s.charter, charters[s.name])
		}
		for dir, lists := range want[s.name] {
			for key, wantIdents := range lists {
				got := slices.Clone(s.allowed[dir][key])
				slices.Sort(got)
				wantSorted := slices.Clone(wantIdents)
				slices.Sort(wantSorted)
				if !slices.Equal(got, wantSorted) {
					t.Errorf("%s %s %s: allowed %v, want exactly %v", s.name, dir, key, got, wantSorted)
				}
			}
			if len(s.allowed[dir]) != len(lists) {
				t.Errorf("%s %s guards %d packages, want %d", s.name, dir, len(s.allowed[dir]), len(lists))
			}
		}
		if dirs := agentDirs(s); len(dirs) != 2 || dirs[agentAdapter] == "" || dirs[agentCmd] == "" || dirs[agentAdapter] == dirs[agentCmd] {
			t.Errorf("%s: directories %v, want an adapter directory and a cmd directory", s.name, dirs)
		}
	}
}
