# Cross-language benchmarks

[简体中文](README.zh-CN.md) · [Soli](../../README.md)

[The driver](run.mjs) compares [Soli](kernels.soli), [Go](go/main.go), [Clang C](clang/kernels.c) and [Node.js](kernels.mjs). Run from the repository root with Go 1.27, Node.js 22+ and Clang on PATH. Clang needs a working C11 linker and C runtime. No npm packages are required.

```sh
node bench/cross/run.mjs --quick
node bench/cross/run.mjs --runs 5 --out cross.json
```

The driver builds temporary Soli, Go and C executables and removes them on exit. To reuse an existing build and compare an older Soli, specify both paths. On Windows, for example, run the following command with two compatible binaries.

```powershell
node bench/cross/run.mjs --soli bin/soli.exe --baseline C:/bench/old-soli.exe --warmup 3 --runs 7 --out cross.json
```

* `--runs` accepts odd counts from 3 to 31. The default is 5. `--quick` reduces the input sizes and defaults to 3 samples for a smoke test. `--warmup` accepts 1 to 10 unmeasured requests per resident process and defaults to 2.
* `--out` saves the JSON report after every comparison succeeds. It includes platform, toolchain versions, binary SHA-256 hashes, requests, expected answers, measurements in milliseconds, medians and resident Soli statistics.
* The current Soli build runs `check --types` once, outside timing. The `Soli` row uses `run`. `Soli VM` adds `--no-jit` while keeping other optimizations. `Soli old` requires the same program and Dialogue protocol plus `run --stats`. It does not need the new JIT flag. Check `jit_iterations` and `fused_pipelines` in the report before attributing a change to either optimization. Native execution is optional and platform dependent.

## Including Haskell and Common Lisp

```sh
node bench/cross/run.mjs --functional --runs 5 --out functional.json
```

`--functional` requires native 64-bit GHC and SBCL. Set `GHC` or `SBCL` to override the executable paths. Keep all workers on the same operating system for timing. When using WSL, run the entire suite inside WSL. The default suite needs neither compiler.

- [Haskell](Kernels.hs) uses GHC `-O2`, strict accumulators for numeric loops, `map`, `filter` and `foldl'` for the pipeline, and `UArray Int Int` for random access.
- [Common Lisp](kernels.lisp) uses SBCL native compilation with numeric type declarations and `(speed 3) (safety 1)`. The driver saves an executable image via `save-lisp-and-die` before timing. The pipeline uses one loop and random access uses a signed 64-bit array. Fresh process timing includes image loading.
- Additional job 6, `nats`, compares only Soli, Haskell and SBCL. A request takes 4,000 values (400 with `--quick`) from each of 16 infinite natural-number streams with consecutive starting seeds and sums the prefixes. Soli uses `using` and recursive `concat` as in [nats](../../examples/nats.soli). Haskell uses `iterate`, `take` and `foldl'` with fusion allowed. SBCL uses a structure that caches its successor on demand, `collect` and `reduce`. An arithmetic series formula verifies the sum. The time covers all 16 prefixes. The implementations can allocate different amounts of intermediate data. Each Soli request should contribute 16 stream loops, 16 eliminated lists and 16 times the prefix length in stream steps. Resident counters include warmups. Near the ipc floor, also inspect the [in-process Go benchmarks](../../docs/runtime.md).

## What the two columns mean

| Column | Measurement |
|---|---|
| `resident ms` | One timed request to a warmed process. The parent starts a monotonic clock before writing a line and stops when the answer line arrives. Includes pipe traffic, parsing, execution and formatting. |
| `process ms` | One fresh process per measured input, from launching the command until it exits and the parent has read its output. Includes startup, any runtime compilation and teardown. OS file caches may be warm. |

Both columns report medians. The kernel and all workers use the same single-request protocol. The `ipc` row measures the approximate round-trip floor for each worker. Times close to this floor cannot reliably distinguish arithmetic speed. No overhead is subtracted. The driver's reference calculations, validation, builds and type checking happen outside both timed intervals. Soli's resident `--stats` output covers the entire session including warmup and idle time. Each command and each request has a 120-second timeout.

## Workloads

| Job | Default size | Operation |
|---|---:|---|
| 0 `ipc` | 1 | Return the seed. |
| 1 `sum` | 15,000,000 | Start with the seed and add each integer from n down to 1. |
| 2 `mix` | 10,000,000 | XOR with a logical right shift by 13, multiply by 1,664,525, add 1,013,904,223 and retain the low 31 bits. |
| 3 `pipeline` | 500,000 | For each x in [seed, seed+n), compute `v = (3*x+7) & 0x7fffffff` and sum results where `(v & 7) < 3`. Soli uses range, map, filter and sum. The other workers use one loop. |
| 4 `damp` | 2,000,000 | Apply `x = (x + (i & 255)) * 0.9999997` in binary64 precision for descending i. Return the exact bits as a decimal integer. This tests a mixed integer and binary64 recurrence. |
| 5 `list` | 131,072 | Materialize the mapped values from `pipeline`, then visit every element by a stride-17 permutation and update an order-dependent checksum. Soli uses a persistent List, Go and C use int64 arrays, Node uses Float64Array. |

Clang uses `-std=c11 -O3 -ffp-contract=off`. An optimizer can replace the sum with a formula even when the input is supplied at run time. `C` allows that transformation. A separate `C loop` row for sum adds an empty inline assembly constraint on the accumulator to retain each iteration. Other jobs have no barrier. The list case includes allocation and traversal. Garbage collection can occur during or between samples.

The driver sends `job n seed` as a newline-terminated line, waiting for the integer reply before sending another request. Each trial uses the same inputs across engines but changes the seed to avoid cached whole-result hits. Warmup answers and measured answers must all match the reference. The reference uses a BigInt formula for sum, arithmetic modulus for mix and direct evaluation of permuted values for list. Node's worker uses `Math.imul` for mix. The supplied inputs keep integer calculations within JavaScript's exact range and use BigInt for the binary64 bit pattern. Keep list sizes positive powers of two and stay within Soli's range limit when experimenting with other sizes.

Run on an otherwise idle machine, repeat the suite when differences are small, and keep both time columns with any published numbers. These kernels measure specific workloads and implementations.
