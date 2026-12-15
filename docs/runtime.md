# Soli interpreter and performance

[简体中文](runtime.zh-CN.md) · [Home](../README.md) · [Verification](verification.md) · [Cross-language suite](../bench/cross/README.md)

## Inspect a run

```sh
go run ./cmd/soli run --stats examples/nats.soli
go run ./cmd/soli run --stats --types --no-jit examples/nats.soli
go test ./internal/eval -run '^$' -bench 'Benchmark(Nats|RangeMapFilterSum|ListConstruction|ListPushLoop|JIT)' -benchmem -benchtime=200ms -count=3
```

`--stats` writes to stderr. The `elapsed` clock starts immediately before runtime construction and includes execution and cleanup. Loading, structural checking and type inference occur earlier. `--no-jit` disables native code generation while retaining bytecode specialization, list optimizations and pipeline fusion.

| Counter | Interpretation |
|---|---|
| `vm_calls`, `ir_calls` | Bytecode calls and calls through the fallback intermediate representation. Native iterations have a separate counter |
| `peak_frames`, `peak_regs`, `peak_host_depth` | Peak VM frames, register slots and depth of host calls into output evaluation. The latter counts only this boundary |
| `specialized`, `inline_calls`, `fast_branches` | Specializations, inlined calls and fast branch executions |
| `jit_compiles`, `jit_iterations` | Native loops installed and native iterations committed |
| `fused_pipelines`, `list_build_steps`, `list_scan_steps` | Fused pipeline executions and elements processed in batched appends and scans |

## Evaluation and memory

The [register VM](../internal/eval/vm.go) saves return points in explicit frames. Tail calls can reuse a frame. Non-tail recursion still needs space for pending work at each level. Defaults, nested definitions, cross-node slot demands, destructuring and guards can suspend and resume. Visible nodes keep their own evaluation state. After a failed guard, the runtime rolls back pending demands and checks the remaining candidates. Two matching guards still produce an error.

[Collection callbacks](../internal/eval/vm_hof.go) keep a cursor, intermediate results and pending callbacks in the caller. Common uses of `map`, `fold`, `filter` and compositions of user definitions can resume in the same VM loop. Unsupported callbacks, complex compositions and other host builtins can still reenter the evaluator through Go. Dialogue I/O continues to run on the host in the order specified by the returned commands.

The current budgets are 131,072 live frames, 4,194,304 register slots and 512 levels of host entry into output evaluation. Exceeding a budget returns an error. An infinite tail loop can still run indefinitely. Returning and unwinding clear stale references. Entry cleanup releases oversized scratch buffers, file descriptors and native code pages. Total process memory depends on the program.

A [List](../internal/eval/plist.go) uses two persistent vectors with a branching factor of 16. Reversing the front segment allows `concat([head], tail)` to share the existing tail. Private builders fill leaves before publication. Existing snapshots retain their values. Eligible counted loops batch integer appends or reads. Unsupported values or indices resume ordinary instructions at the current iteration. `IArray` moves between versions iteratively with constant scratch space.

[Pipeline fusion](../internal/eval/fusion.go) only combines integer operations proven to terminate without errors. Eligible pipelines include `range`, `map` and `filter` followed by `sum`, `product` or a supported `fold`. Mixed inputs reuse the evaluated source and execute the original stages in order. Both paths enforce a limit of 16,777,216 elements per `range` to guard against extreme allocations and integer overflow.

## Hot numeric loops

The VM uses strict type inference hints or runtime observations to inline short integer expressions and combine comparisons with branches. It still checks actual value tags. On Windows x64, the [native JIT](../internal/eval/jit.go) can compile an eligible loop after 1,024 self-tail calls. It accepts one to four type-stable integer or binary64 arguments, an integer loop condition and selected arithmetic and bitwise operations. Floating-point steps round separately using SSE2. Division, arbitrary calls, lazy slots and loops requiring a captured node stay in the interpreter.

Each batch runs up to 4,096 iterations. At most 32 native loops are live per entry run. Code pages start writable and switch to read/execute before publication. Generated code works on an isolated copy of numeric values. Type mismatches and unsupported platforms use the VM. A batch returning nonfinite floating-point results is discarded and recomputed in bytecode.

## Reproduction and correctness

[Differential tests](../internal/eval/vm_diff_test.go) compare values or errors across bytecode, intermediate representation and AST evaluation, including 300 seeded random programs. [Depth tests](../internal/eval/activation_test.go) cover 10,000 levels of non-tail recursion, mutual recursion, guards, closures, destructuring and cross-node reads, plus recovery after exceeding a stack budget. [JIT tests](../internal/eval/jit_test.go) check integer wraparound, bitwise floating-point results, batch boundaries, type changes, fallback and resource release.

## Measurements on 2026-12-15

Windows x64 on a Ryzen 7 8745H, Go 1.27.0, Clang 22.1.8 and Node.js 24.11.1. The baseline was built from a source archive of commit `73292f7`. The [driver](../bench/cross/run.mjs) used `--baseline`, `--runs 5` and `--out`. Resident workers received two warmups. All implementations received the same sequence of varying seeds. All 444 answers across 37 combinations were verified, including warmups.

Each cell shows **resident / fresh process** median milliseconds. Resident timing includes pipes, parsing and output formatting. Fresh process timing also includes startup, compilation and teardown. The `ipc` control shows the communication floor. No overhead was subtracted. `Soli VM` disables only the JIT. Type checking ran separately.

| Workload · size | Old Soli | Soli | Soli VM | Go | C | Node.js |
|---|---:|---:|---:|---:|---:|---:|
| ipc · 1 | 0.050 / 100.90 | 0.105 / 94.46 | 0.053 / 102.82 | 0.053 / 82.82 | 0.059 / 73.01 | 0.126 / 156.57 |
| sum · 15,000,000 | 446.670 / 508.32 | 6.765 / 108.90 | 417.294 / 507.02 | 3.491 / 87.28 | 0.032 / 74.94 | 9.959 / 178.36 |
| mix · 10,000,000 | 449.770 / 525.67 | 15.344 / 92.66 | 446.482 / 531.90 | 15.287 / 81.91 | 14.382 / 71.78 | 15.307 / 153.15 |
| pipeline · 500,000 | 120.876 / 206.28 | 7.665 / 88.66 | 7.540 / 88.92 | 0.425 / 77.81 | 0.232 / 69.27 | 1.116 / 136.39 |
| damp · 2,000,000 | 146.064 / 213.91 | 6.408 / 82.25 | 83.957 / 155.39 | 2.520 / 77.60 | 2.506 / 63.61 | 2.953 / 152.53 |
| list · 131,072 | 50.862 / 130.60 | 7.590 / 87.43 | 8.385 / 89.04 | 0.390 / 72.10 | 0.445 / 62.59 | 1.182 / 141.82 |

Clang can reduce the summation to a formula. With a barrier keeping the loop, the C `sum` measured 3.548 / 72.46 ms. Integer `mix` is close across the current implementations. Binary64 `damp`, list traversal and pipeline processing still show significant gaps. The `list` case includes materialization and permuted reads. Soli uses a persistent list and the other implementations use contiguous numeric arrays. The other languages use a single loop for `pipeline`. See the [methodology](../bench/cross/README.md). These kernels cannot predict an application-wide speedup.

### Haskell and Common Lisp

A separate run of the [extended suite](../bench/cross/README.md) used `--functional --runs 5` with two resident warmups on the same machine. Windows x64 native GHC 9.6.7 (`-O2`) and SBCL 2.5.11 (saved executable image) joined the run. All 564 answers across implementations matched. GHC 9.6.7 on WSL Ubuntu 22.04 also reproduced all 84 quick and full inputs outside timing. Cells show median resident / fresh process milliseconds.

| Task | Soli | Soli VM | Haskell | SBCL |
|---|---:|---:|---:|---:|
| ipc | 0.080 / 100.00 | 0.035 / 98.51 | 0.079 / 127.49 | 0.038 / 116.13 |
| sum | 9.543 / 102.77 | 446.868 / 544.68 | 7.264 / 139.11 | 4.490 / 112.97 |
| mix | 15.162 / 113.52 | 480.510 / 579.69 | 15.680 / 145.65 | 17.142 / 125.09 |
| pipeline | 7.614 / 98.28 | 7.521 / 99.93 | 0.716 / 131.57 | 0.357 / 113.53 |
| damp | 5.804 / 104.20 | 92.124 / 187.72 | 3.709 / 136.89 | 3.178 / 114.87 |
| list | 8.655 / 100.79 | 9.616 / 116.99 | 0.401 / 123.05 | 0.952 / 106.62 |
| nats | 75.635 / 184.86 | 77.600 / 176.42 | 0.101 / 132.60 | 2.244 / 115.20 |

Soli and GHC samples overlap on `mix`. The `list` case compares persistent lists with unboxed arrays. Each `nats` request sums 16 prefixes of 4,000 items with different starts, including generation and consumption. Optimized Core from `ghc -O2 -ddump-simpl -dsuppress-all` shows GHC fusing `iterate → take → foldl'` into an integer loop. Soli constructs stream nodes and prefix lists. SBCL allocates successors on demand and collects each prefix. The GHC time is close to `ipc`, making a ratio unreliable for estimating pure computation speed.

### Lazy streams and controls

We reused the definitions in [nats](../examples/nats.soli) with the original `take_stream(k, nats(1)):` expression. Each trial used a new runtime with garbage collection before timing. We timed `RunEntry` and checked every element afterward. Results are medians of seven trials after one warmup. Cumulative allocation includes memory reclaimed during execution.

| Items | Old time | New time | Old allocation | New allocation |
|---:|---:|---:|---:|---:|
| 4,000 | 105.74 ms | 4.46 ms | 274.55 MiB | 10.60 MiB |
| 100,000 | Unmeasured | 109.86 ms | Unmeasured | 332.87 MiB |

The Go benchmarks above also compare execution paths in the current build. For 100,000 elements, `BenchmarkRangeMapFilterSum` went from 34.06 ms and 10.17 MB to 1.13 ms and 245 B. `BenchmarkListPushLoop` went from 13.22 ms and 14.05 MB to 2.43 ms and 2.49 MB. These are medians over three benchmark runs.

We alternated the two versions on the smaller scaling inputs from WYPN 11 and 15, with one warmup and five measurements per version. We compared output hashes and the `elapsed` field from `--stats`. Canonicalizing 5,000 objects took 311.15 ms before and 292.54 ms after. Schema validation of 2,000 records took 577.74 ms before and 560.28 ms after. The slowest new schema run took 927.60 ms. These samples are small. Repeat them on the target hardware.
