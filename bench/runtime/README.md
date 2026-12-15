# Runtime regression check

[简体中文](README.zh-CN.md) · [Verification](../../docs/verification.md) · [Cross-language benchmarks](../cross/README.md)

[The driver](run.mjs) runs the same Soli sources on two local executables. Use Node.js 22+ and binaries that support `run --stats`. No npm packages or separate WYPN checkout are needed. Build both executables with the same Go version, flags and architecture. Keep the baseline binary under a separate name before building the candidate.

## Run

From the Soli root in PowerShell, with the baseline saved as `bin/soli-old.exe`, run the following commands on an idle machine. Keep builds, race tests, profiling and the full WYPN gates separate from timing.

```powershell
go build -o bin/soli.exe ./cmd/soli
node --test bench/runtime/run.test.mjs
node bench/runtime/run.mjs --baseline bin/soli-old.exe --soli bin/soli.exe --quick
node bench/runtime/run.mjs --baseline bin/soli-old.exe --soli bin/soli.exe --pairs 8 --out "$env:TEMP/soli-runtime.json"
```

`--case NAME` selects one row from the table. `--pairs` accepts 4–100 measured pairs and defaults to 8, or 4 with `--quick`. Use an even count to balance launch order. `--warmup` defaults to 1 pair per case and accepts 0–10. `--threshold` is a positive percentage, default 10. `--out` writes a JSON report after all answers have passed, including when timing exceeds the limit.

## Workloads

[Deterministic generators](cases.mjs) drive real [WYPN commands](../../wypn/cmd). Cases 05, 06, 11 and 15 use the smaller scaling inputs from runner `8cd8706`. Case 17 uses shorter streams in the same format. Case 18 uses the full large stress input. `--quick` divides the size parameter by five. Use it for a smoke test and confirm timing changes at normal size.

| Case | Default size | Expected result |
|---|---:|---|
| `freqcount` | 10,000 unique keys | Top ten counts and keys |
| `multisort` | 15,000 rows | Ascending numeric field, descending tag, input order for ties |
| `canonical` | 5,000 JSON objects | Ordered fields and normalized numbers |
| `schema` | 2,000 records | Valid under [the schema](schema.json), empty error list |
| `xml-validate` | 20,000 items | Element count, maximum depth and namespace count |
| `xml-query` | 20,000 items | Every name at `/items/item/name` in document order |
| `grapheme` | 10,000 lines, 200,000 grapheme clusters | Display width, cluster count, code points and bytes on every line |

## Timing and exit codes

Each invocation starts a fresh process with a 120-second timeout. The first measured pair runs baseline (A) then candidate (B), the next runs B then A, alternating thereafter. Generating inputs and checking stdout against the independently computed SHA-256 of the expected bytes happen outside timing. Warmups must also match.

* `elapsedMs` comes from Soli's `--stats`. It includes runtime construction, execution and cleanup. Source loading and structural checks happen earlier.
* `processMs` measures launching the child through collecting its output and exit status. It includes startup, loading and pipe traffic.

For each clock, the driver divides candidate time by baseline time within each pair. `paired` is the median of these ratios. `old ms` and `new ms` are individual medians. `over` counts pairs exceeding the configured slowdown. A clock fails when **all three** conditions hold.

1. At least 75% of measured pairs exceed the threshold.
2. Both the AB and BA median ratios exceed the threshold.
3. The median paired increase exceeds 2 ms.

For example, at the default threshold, 1.10 is exactly on the limit. Only larger ratios count. The JSON report retains both clocks, the per-pair ratios, launch order, stats, script paths and SHA-256 hashes of inputs and expected outputs. The driver verifies that hashes of the two executables, selected Soli commands, schema and all Soli files in `wypn/lib` match at the start and end of the run.

| Exit | Meaning |
|---:|---|
| 0 | No clock met all three regression conditions |
| 1 | At least one case met all three conditions on either clock |
| 2 | Invalid invocation, missing timing, execution failure, output mismatch or report error |

A pass can miss small or input-specific changes. Repeat borderline results on an idle host and run [both WYPN gates](../../docs/verification.md) for full correctness and stress coverage.
