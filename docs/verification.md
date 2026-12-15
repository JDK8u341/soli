# Testing Soli and reproducing WYPN

[简体中文](verification.zh-CN.md) · [Home](../README.md) · [Type inference](type-system.md)

## What passed

Snapshot on 2026-12-15 with Soli 0.4.0-pure, Go 1.27.0 on Windows amd64 and WhatYourPLNeeds runner `8cd8706`. The [configuration](../wypn/wypn.toml) uses ordinary `run`. Validate types separately before running both gates so the stress cases measure execution without repeated inference.

| Check | Result | What it covers |
|---|---:|---|
| `check --types` | 30/30 | All challenge roots, their imports and reachable continuations |
| Deliberate errors | 8/8 rejected | Errors accepted by structural checking in temporary copies |
| WYPN Gate 1 | 487/487 | Smoke, conformance and adversarial cases |
| WYPN Gate 2 | 59/59 | Stress and scaling cases |
| WYPN total | 546/546 | Both gates passed for all 30 challenges |

[Interpreter and benchmarks](runtime.md) covers deep recursion, error recovery, immutable snapshots, JIT comparisons, and the environment, timings and limitations of the [cross-language suite](../bench/cross/README.md).

[Fusion tests](../internal/eval/deforest_test.go) compare VM, IR and AST results or errors for shared prefixes, renamed fields, empty prefixes, errors on tail demand, argument order and 48 randomized recurrences. A million-element reduction checks frame depth and allocations. [List tests](../internal/eval/packed_list_test.go) verify cross-page reads, persistent edits and snapshots. [Native loop tests](../internal/eval/fusion_jit_test.go) cover helpers, slot references, fallback and tracing.

[Callback tests](../internal/eval/vm_callback_test.go) check stack depth for 150,000 dynamic tail calls, captured variables and retained nodes. [Record tests](../internal/eval/vm_record_test.go) cover aliases, type changes and byte primitive fallback. [Byte](../internal/eval/byte_views_test.go) and [list](../internal/eval/list_set_test.go) tests read older snapshots after branching. The [Node.js regression check](../bench/runtime/README.md) alternates two builds and verifies every output. See [workload results](runtime-workloads.md).

## Build and test

Run from the repository root. The examples use PowerShell. The race detector needs cgo and a compatible C toolchain. The Windows run used Clang. The linker emitted `LNK4217` for `_errno` and the race tests passed.

```powershell
go build -o bin/soli.exe ./cmd/soli
go vet ./...
node --test bench/runtime/run.test.mjs
go test -count=1 -timeout 300s ./...
go test -count=1 -run '^TestWYPN$' -v ./internal/infer
$env:CGO_ENABLED = '1'
$env:CC = 'clang'
go test -race -count=1 -timeout 480s ./...
```

[The workload test](../internal/infer/workload_test.go) requires exactly one file per number, loads the real import graph and calls the structural checker and solver. Each command must have at least one entry and the report for each entry must contain a host node. A missing entry or an output of only `Never` fails. The test runs in the normal Go suite without an external runner.

To exercise the installed CLI on the same programs, run the loop below. Use `./bin/soli.exe types wypn/cmd/11-jsoncodec.soli` to inspect a particular result.

```powershell
foreach ($id in 1..30) {
    $pattern = 'wypn/cmd/{0:D2}-*.soli' -f $id
    $files = @(Get-ChildItem -File -Path $pattern)
    if ($files.Count -ne 1) { throw "Expected one command for $id" }
    & ./bin/soli.exe check --types $files[0].FullName
    if ($LASTEXITCODE -ne 0) { throw "Strict check failed for $id" }
}
```

## Falsification checks

[Negative tests](../internal/infer/workload_test.go) cover unrelated guards, recursive unions, invalid callback paths and exhausted budgets. [Contract tests](../internal/infer/contracts_test.go) check native coverage and [CLI tests](../cmd/soli/types_test.go) cover strict command behavior.

For a manual check, copy the entire [wypn directory](../wypn) to a temporary location so relative imports stay intact. Apply one change at a time to a clean copy. Compare `check` and `check --types` on the corresponding file under `cmd`. Expect exit codes 0 and 1 respectively. The following mutations were tested.

| ID | File inside the copy | Original | Replacement |
|---|---|---|---|
| 06 | `lib/sortx.soli` | `a < b ? -1` | `str.len(a): < b ? -1` |
| 11 | `lib/jsonx.soli` | `list.push(top.items, cur_val):` | `list.push(top.obj, cur_val):` |
| 13 | `lib/tomlx.soli` | `bytes.from_str(p2):` | `bytes.len(p2):` |
| 15 | `cmd/15-json-schema.soli` | `ls * bytes.cmp(ld, rd):` | `ls * str.len(rd):` |
| 17 | `lib/xmlx.soli` | `bytes.len(top_qb):` | `str.len(top_qb):` |
| 20 | `cmd/20-structlog.soli` | `host.write_fd(out_fd, data, on_w)` | `host.write_fd("bad", data, on_w)` |
| 25 | `cmd/25-tar-arch.soli` | `host.same_file(path, out_p, on_identity)` | `host.same_file(path, 7, on_identity)` |
| 30 | `lib/aeadx.soli` | `tuple.second(result.unwrap(r):):` | `tuple.second(r.value):` |

## Runtime gates

Set `WYPN_ROOT` to a separate WhatYourPLNeeds checkout. For the snapshot above, use revision `8cd87064511451645f60fe5b67a4596952ad6f78`. Run the following in PowerShell from the Soli root with a fresh build. The configuration expects `bin/soli.exe`. Run on an otherwise idle machine for comparable timing.

```powershell
$runner = Join-Path $env:TEMP 'wypn.exe'
Push-Location (Join-Path $env:WYPN_ROOT 'runner')
try {
    go build -o $runner ./cmd/wypn
    if ($LASTEXITCODE -ne 0) { throw 'Runner build failed' }
} finally {
    Pop-Location
}
& $runner run --config wypn/wypn.toml --only 1-30 --report "$env:TEMP/w30.json" --repro-dir "$env:TEMP/w30-repro" --no-color --verbose
if ($LASTEXITCODE -ne 0) { throw 'WYPN failed' }
```

Keep the JSON report and failure reproductions. Re-run one challenge with `--only 25`. Using `--skip-stress` omits Gate 2. A different runner revision may change the number of cases.

## Interpreting the results

* The tests exercise concrete uses. Open templates are obligations for callers. A successful check cannot prove termination, data validity or I/O success. An inference limit is an error. Reduce the recursive state or isolate a smaller reproducer when reporting one.
* [Challenge 15](../wypn/cmd/15-json-schema.soli) compares decimal bounds using signs, significant digits and arbitrary-precision exponents. The separate `multipleOf` path still has a floating-point fallback.
* [Challenge 25](../wypn/cmd/25-tar-arch.soli) checks input identity and header feasibility before opening a truncating writer. Full extraction validates the archive before creating the destination. Regular files are reopened. Full extraction from stdin retains chunks for replay, so memory grows with input size. Validation cannot prevent a file from changing between passes and does not roll back a later write failure.
