# Mutation testing

Gate: `.gremlins.yaml` (`efficacy: 99`, `mutant-coverage: 99`, plain numbers; gremlins fails when the measured value is
<= the threshold, so every package must measure above 99.00%). The `mutation-fast` CI job runs `gremlins unleash` once per
domain package (`for pkg in ./internal/domain/*/`, under `ulimit -v 4000000`, timeout 30 minutes); `make mutation` runs the
same per-package loop (`MUTATION_FAST_PKG := ./internal/domain/*/`); `make mutation-full` and the scheduled `mutation` job
run the aggregate `./internal/domain`. Every class-A package (arearestriction, containertrack, stationqueue,
transportorder; see PBT.md "Model-based coverage") and every class-B one is therefore mutated on every PR, and a new
domain package joins the loop automatically. Wave 2 left ci.yml and the Makefile as they were: they already loop over
every package, keep the gremlins v0.6.0 pin and the action pins. Every package declares the package name of its directory,
so gremlins runs each package's own tests (no dir/name mismatch).

## Wave 2 (model-based tests of every aggregate), measured 2026-12-19

gremlins v0.6.0, `workers: 1`, `timeout-coefficient: 30`, `go clean -testcache` first, one run per package, on macOS with
an RSS watchdog standing in for CI's `ulimit -v` (it never fired). Before = origin/develop at `65daf05`; after = the
wave-2 branch.

| Package | Class | Before (killed / lived / not covered, efficacy, coverage) | After |
|---|---|---|---|
| arearestriction | A | 46 / 0 / 0, 100.00%, 100.00% | 46 / 0 / 0, 100.00%, 100.00% |
| capacity | B | 16 / 0 / 0, 100.00%, 100.00% | 16 / 0 / 0, 100.00%, 100.00% |
| containertrack | A | 16 / 0 / 0, 100.00%, 100.00% | 16 / 0 / 0, 100.00%, 100.00% |
| layout | B | 54 / 0 / 0, 100.00%, 100.00% | 54 / 0 / 0, 100.00%, 100.00% |
| routing | B | 6 / 0 / 0, 100.00%, 100.00% | 6 / 0 / 0, 100.00%, 100.00% |
| stationqueue | A | 15 / 0 / 0, 100.00%, 100.00% | 15 / 0 / 0, 100.00%, 100.00% |
| transportorder | A | 69 / 0 / 0, 100.00%, 100.00% | 69 / 0 / 0, 100.00%, 100.00% |
| transportrequest | B | 29 / 0 / 0, 100.00%, 100.00% | 29 / 0 / 0, 100.00%, 100.00% |

No mutant timed out, none lived, none was left uncovered, before or after. The scores were already at the gate, so wave 2
adds no gremlins kill; what it adds is the 25 hand mutants of PBT.md ("Mutation checks"), which gremlins v0.6 does not
generate (plain-boolean guards, removed statements, swapped or dropped fields, the application wiring), each killed by a
model-based property. No package is left out of the PR loop, and no mutant is equivalent.

The `.gremlins.yaml` comment carries the earlier per-package measurements (2026-11-22 and 2026-12-04); arearestriction
(38 -> 46) and transportorder (67 -> 69) grew with the area-restriction work since, all killed.
