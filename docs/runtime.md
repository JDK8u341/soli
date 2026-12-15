# Soli interpreter and performance

[简体中文](runtime.zh-CN.md) · [Home](../README.md) · [Verification](verification.md) · [Cross-language suite](../bench/cross/README.md)

## Inspect a run

```sh
go run ./cmd/soli run --stats examples/nats.soli
go run ./cmd/soli run --stats --types --no-jit examples/nats.soli
go test ./internal/eval -run '^$' -bench 'Benchmark(Deforestation|ScalarReductions|IntegerMaterializeAndRead|Nats|RangeMapFilterSum|ListConstruction|ListPushLoop|JIT)' -benchmem -benchtime=200ms -count=3
```

`--stats` writes to stderr. The `elapsed` clock starts immediately before runtime construction and includes execution and cleanup. Loading, structural checking and type inference occur earlier. `--no-jit` disables native code generation while retaining bytecode specialization, list optimizations and pipeline fusion.

| Counter | Interpretation |
|---|---|
| `vm_calls`, `ir_calls` | Bytecode calls and calls through the fallback intermediate representation. Native iterations have a separate counter |
| `peak_frames`, `peak_regs`, `peak_host_depth` | Peak VM frames, register slots and depth of host calls into output evaluation. The latter counts only this boundary |
| `specialized`, `inline_calls`, `fast_branches` | Specializations, inlined calls and fast branch executions |
| `jit_compiles`, `jit_iterations` | Native loops installed and native iterations committed |
| `fused_pipelines`, `list_build_steps`, `list_scan_steps` | Fused pipeline executions and elements processed in batched appends and scans |
| `cross_def_fusions`, `elided_lists` | Executions crossing definition boundaries and intermediate lists avoided, counted at stage boundaries |
| `stream_loops`, `stream_steps` | Executions of recognized recurrence loops and their total iterations |
| `scalar_steps` | Input elements processed by finite-difference pipelines |

## Evaluation and memory

The [register VM](../internal/eval/vm.go) saves return points in explicit frames. Tail calls can reuse a frame. Non-tail recursion still needs space for pending work at each level. Defaults, nested definitions, cross-node slot demands, destructuring and guards can suspend and resume. Visible nodes keep their own evaluation state. After a failed guard, the runtime rolls back pending demands and checks the remaining candidates. Two matching guards still produce an error.

[Collection callbacks](../internal/eval/vm_hof.go) keep a cursor, intermediate results and pending callbacks in the caller. Common uses of `map`, `fold`, `filter` and compositions of user definitions can resume in the same VM loop. Unsupported callbacks, complex compositions and other host builtins can still reenter the evaluator through Go. Dialogue I/O continues to run on the host in the order specified by the returned commands.

The current budgets are 131,072 live frames, 4,194,304 register slots and 512 levels of host entry into output evaluation. Exceeding a budget returns an error. An infinite tail loop can still run indefinitely. Returning and unwinding clear stale references. Entry cleanup releases oversized scratch buffers, file descriptors and native code pages. Total process memory depends on the program.

A [List](../internal/eval/plist.go) uses two persistent vectors with a branching factor of 16. Reversing the front segment allows `concat([head], tail)` to share the existing tail. Private builders fill leaves before publication. Existing snapshots retain their values. Eligible counted loops batch integer appends or reads. Unsupported values or indices resume ordinary instructions at the current iteration. `IArray` moves between versions iteratively with constant scratch space.

[Packed integer storage](../internal/eval/packed_list.go) lets ranges and fused loops store up to 4,096 signed 64-bit values per page. Indexed reads go straight to a page and offset. Edits copy the affected path or tail and keep shared pages read-only. Mixed lists and published snapshots retain normal `List` semantics.

## Records, callbacks and byte operations

Use the [real workload suite](../bench/runtime/README.md) with `--stats` to see which paths execute. These counters measure work performed. Adding them does not give an allocation count.

| Counter | Meaning |
|---|---|
| `small_records` | Compact records created with all one to three arguments supplied and no output, slots or nested definitions |
| `direct_callbacks` | Dynamic calls entering bytecode directly, including tail calls reusing a frame |
| `type_tests` | Direct runtime tag tests for comparisons of `type_of(x):` with string literals |
| `inlined_guards` | Hot predicates evaluated at their call site, including type tests and integer classifiers for 0 through 255 |
| `fast_primitives` | Calls to `is`, `is_nil` and selected byte operations using registers directly |
| `byte_scan_steps` | Iterations executed in a batched byte reduction, excluding ordinary bytecode iterations |

A [record](../internal/eval/vm_record.go) can cross VM calls and returns carrying only its definition, parent, identity and fields. Each field read checks the last definition seen at that site before reusing the layout. A different definition requires a fresh lookup. When a record reaches a regular builtin, a collection or the entry result, all aliases share a single published node. Singletons and nodes with lazy slots retain ordinary evaluation.

[Dynamic callbacks](../internal/eval/vm.go) qualify only when a fresh call is triggered immediately. The VM checks the callee and arity after evaluation and keeps the actual captured parent. Named arguments, missing defaults, references to `self` and unsupported calls use normal execution with the evaluated operands. Retained constructors stay lazy.

[Bytes](../internal/eval/handles.go) store an immutable prefix and a contiguous tail. Branching preserves snapshots. Very small slices can share one allocation with their descriptors. [`str.slice`](../internal/eval/methods.go) counts Unicode code points and scans backward for negative indices. [Indexed reductions](../internal/eval/list_scan.go) check bounds before each read. Negative and out-of-range indices resume at the same iteration in bytecode. The original exit expression still runs.

A [persistent list](../internal/eval/plist.go) can defer one update to a scalar cell in a large vector. Repeated writes to that index share the base tree. A write elsewhere or a structural change commits the pending edit, preventing chains. Each level groups 16 children into four sets of four. A path copy duplicates the group index and only the affected group. This reduces the bytes copied on scattered writes at the cost of more small allocations and an extra indirection on reads.

See [real workload measurements](runtime-workloads.md) for the seven timing comparisons, allocation measurements and limitations.

## Combine production and consumption in one loop

```soli
def square(x) { x*x }
def prefix(n) { stream.take(n, stream.nats(1)): }
def total(xs) { list.is_empty(xs): ? 0 : list.head(xs): + total(list.tail(xs):): }
entry host.write_stdout("{prefix(4): |> map(square) |> total}\n", host.done())
```

This prints `30`. With `--stats` you can see one cross-definition fusion, four stream steps and two eliminated lists. Change the interpolation to `{prefix(4):}` and the caller needs all of `[1, 2, 3, 4]`. The loop writes directly to the final list.

1. [Inlining](../internal/eval/fusion_inline.go) follows statically resolved calls within a fixed expansion budget. It preserves strict argument order and rejects substitutions that lose or duplicate computations. Only simple, unguarded, single-rule `using` bindings qualify.
2. [Recurrence recognition](../internal/eval/producer.go) matches a countdown, an empty list and recursive concatenation, or a reduction by integer addition or multiplication. [Streams](../internal/eval/stream_fusion.go) can carry one or two integers and support selected lazy maps. Field names come from the consumer. Each step computes the result and both new values from the old state. The runtime checks the arguments and stream shape before bypassing any intermediate nodes.
3. [Pipeline fusion](../internal/eval/fusion.go) supports integer `range`, `map`, `filter`, `sum`, `product`, `len`, `count`, selected folds and [recursive list consumers](../internal/eval/recursive_fold.go). Accumulator updates retain their original order. On arithmetic progressions, [finite differences](../internal/eval/fusion_scalar.go) can evaluate polynomials up to degree two with the same 64-bit wraparound.

Operations that could fail or diverge keep their original order. Mixed inputs reuse the evaluated source on fallback. Shared prefixes still publish and cache their results. Floating-point recurrences, arbitrary closures, potentially failing callbacks and I/O cannot rely on this optimization. Each `range` remains limited to 16,777,216 elements. Longer recursive prefixes start in the ordinary evaluator and remain subject to the frame budget.

The design draws on GHC's [foldr/build rules](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/exts/rewrite_rules.html) and [worker/wrapper transformation](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/using-optimisation.html#ghc-flag-fworker-wrapper), and SBCL's use of [specialized arrays](https://www.sbcl.org/manual/#Efficiency) and [modular arithmetic](https://www.sbcl.org/manual/index.html#Modular-Arithmetic). Soli matches recurrences in private IR and checks numeric tags at run time. No user-written rules or type annotations are needed.

## Hot numeric loops

The VM uses strict type inference hints or runtime observations to inline short integer expressions and combine comparisons with branches. It still checks actual value tags. On Windows x64, the [native JIT](../internal/eval/jit.go) can compile an eligible loop after 1,024 self-tail calls. It accepts one to four type-stable integer or binary64 arguments, an integer loop condition and selected arithmetic and bitwise operations. Floating-point steps round separately using SSE2. [Integer loops](../internal/eval/fusion_jit.go) can inline total integer helpers and single-use slots. The JIT uses separate bytecode for this expansion and keeps the original program for side exits, tracing and errors. Division, dynamic calls, shared slots and loops requiring a captured node stay in the interpreter.

Each batch runs up to 4,096 iterations. At most 32 native loops are live per entry run. Code pages start writable and switch to read/execute before publication. Generated code works on an isolated copy of numeric values. Type mismatches and unsupported platforms use the VM. A batch returning nonfinite floating-point results is discarded and recomputed in bytecode.

## Reproduction and correctness

[Differential tests](../internal/eval/vm_diff_test.go) compare values or errors across bytecode, intermediate representation and AST evaluation, including 300 seeded random programs. [Depth tests](../internal/eval/activation_test.go) cover 10,000 levels of non-tail recursion, mutual recursion, guards, closures, destructuring and cross-node reads, plus recovery after exceeding a stack budget. [JIT tests](../internal/eval/jit_test.go) check integer wraparound, bitwise floating-point results, batch boundaries, type changes, fallback and resource release.

## Fusion measurements on 2026-12-15

The baseline was built from the source archive at `4bf4905`. Both builds ran the same [Soli program](../bench/cross/kernels.soli) on Windows x64, Ryzen 7 8745H with Go 1.27.0, Clang 22.1.8, Node.js 24.11.1, GHC 9.6.7 and SBCL 2.5.11. The [cross-language suite](../bench/cross/README.md) with `--functional --baseline <old-binary> --runs 5` verified 648 answers. GHC in WSL checked 49 more inputs separately. All timings here are native Windows measurements.

### Resident process medians in milliseconds

Each implementation received two warmups and five measured requests with changing seeds. Timing includes pipe round trips, parsing, computation and formatting. No overhead was subtracted. `Soli VM` disables only the JIT. Type checking ran separately.

| Task · size | 4bf4905 | Soli | Soli VM | Haskell | SBCL | Go | C | Node |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ipc · 1 | 0.035 | 0.134 | 0.071 | 0.074 | 0.048 | 0.053 | 0.060 | 0.139 |
| sum · 15,000,000 | 7.049 | 7.509 | 422.682 | 7.247 | 4.564 | 3.682 | 0.046 | 10.038 |
| mix · 10,000,000 | 16.793 | 16.012 | 454.159 | 15.504 | 16.924 | 14.832 | 15.039 | 15.588 |
| pipeline · 500,000 | 7.847 | 0.414 | 0.404 | 0.392 | 0.527 | 0.488 | 0.370 | 0.910 |
| damp · 2,000,000 | 5.853 | 6.360 | 81.938 | 3.498 | 3.014 | 2.698 | 2.783 | 3.501 |
| list · 131,072 | 8.524 | 1.176 | 1.089 | 0.458 | 0.585 | 0.316 | 0.355 | 1.018 |
| nats · 16 × 4,000 | 74.543 | 0.088 | 0.109 | 0.081 | 2.195 | — | — | — |

The pipeline took about 1/18.9 of its previous time and avoided three lists per request. Materialization and permuted reads took about 1/7.2 of their previous time. The final list is still required and the specialized arrays in GHC and SBCL remain faster. Clang can replace summation with a formula. Keeping its loop measured 3.264 ms.

Each `nats` request sums 16 prefixes of 4,000 elements. With warmups the Soli counters show 448,000 steps and 112 eliminated lists, including with the JIT disabled. Both Soli and GHC are near the communication floor here. Their ratio cannot establish relative compute speed. The SBCL implementation still creates lazy nodes and collects prefixes.

A second comparison alternated the order of two resident Soli processes. Four warmups were followed by 21 pairs with changing seeds per task. The new build won all pairs for the pipeline, list and stream cases. Plain summation moved from 7.41 to 7.02 ms, reversing the direction in the table. The median paired new-to-old ratio for the floating-point loop was 1.006. Neither shows a consistent speedup.

### In-process time and allocations

Copy the [producer and reduction benchmarks](../internal/eval/deforest_bench_test.go) and [list benchmark](../internal/eval/packed_list_bench_test.go) into the baseline source tree under `internal/eval`. Run this command in both trees. The table gives medians of three runs. Each iteration executes the entry again and excludes parsing and compilation. Bytes and allocation counts are per operation.

```sh
go test ./internal/eval -run '^$' -bench '^Benchmark(Deforestation|IntegerMaterializeAndRead)$' -benchmem -benchtime=200ms -count=3
```

| Case | Old µs | New µs | Old B | New B | Old allocs | New allocs |
|---|---:|---:|---:|---:|---:|---:|
| nats/list/4000 | 6,606.35 | 18.76 | 11,110,948 | 33,553 | 52,777 | 12 |
| nats/sum/4000 | 6,892.12 | 2.63 | 11,143,715 | 640 | 52,781 | 9 |
| nats/list/100000 | 116,553.4 | 579.62 | 349,035,332 | 804,203 | 1,614,670 | 71 |
| nats/sum/100000 | 179,541.1 | 46.15 | 350,591,988 | 649 | 1,614,673 | 10 |
| std/nats/4000 | 10,161.16 | 2.97 | 11,143,725 | 640 | 52,781 | 9 |
| std/fib-pair/4000 | 8,897.25 | 59.95 | 11,336,110 | 658 | 64,727 | 9 |
| std/map/4000 | 15,015.91 | 49.95 | 13,294,989 | 954 | 100,529 | 14 |
| recursive/walk/4000 | 5,514.08 | 4.47 | 5,953,404 | 624 | 16,032 | 9 |
| recursive/fold/4000 | 9,635.64 | 35.86 | 9,156,739 | 401 | 39,395 | 5 |
| pipeline/list/100000 | 50,007.8 | 515.14 | 7,817,198 | 334,777 | 407,683 | 32 |
| pipeline/sum/100000 | 50,795.08 | 112.56 | 7,817,566 | 204 | 407,689 | 4 |
| IntegerMaterializeAndRead | 11,279.79 | 1,583.56 | 3,729,174 | 1,052,912 | 139,827 | 87 |

Summing 100,000 stream elements needs only an accumulator and current state. Returning the list still takes about 804 KB. The `pipeline/sum` benchmark splits generation, transformation, filtering and summation into four definitions.

Within the new build, `BenchmarkJIT` measured one million iterations of a helper, a local slot and a chain of calls. Their medians went from 147.58, 68.54 and 365.38 ms with JIT disabled to 1.73, 1.49 and 3.77 ms with it enabled. These measurements include runtime construction.

## Historical measurements from 73292f7 to 4bf4905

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

Soli and GHC samples overlap on `mix`. The `list` case compares persistent lists with unboxed arrays. Each `nats` request sums 16 prefixes of 4,000 items with different starts, including generation and consumption. Optimized Core from `ghc -O2 -ddump-simpl -dsuppress-all` shows GHC fusing `iterate → take → foldl'` into an integer loop. At that revision Soli constructed stream nodes and prefix lists. SBCL allocates successors on demand and collects each prefix. The GHC time is close to `ipc`, making a ratio unreliable for estimating pure computation speed.

### Lazy streams and controls

We reused the definitions in [nats](../examples/nats.soli) with the original `take_stream(k, nats(1)):` expression. Each trial used a new runtime with garbage collection before timing. We timed `RunEntry` and checked every element afterward. Results are medians of seven trials after one warmup. Cumulative allocation includes memory reclaimed during execution.

| Items | Old time | New time | Old allocation | New allocation |
|---:|---:|---:|---:|---:|
| 4,000 | 105.74 ms | 4.46 ms | 274.55 MiB | 10.60 MiB |
| 100,000 | Unmeasured | 109.86 ms | Unmeasured | 332.87 MiB |

The Go benchmarks above also compare execution paths in the current build. For 100,000 elements, `BenchmarkRangeMapFilterSum` went from 34.06 ms and 10.17 MB to 1.13 ms and 245 B. `BenchmarkListPushLoop` went from 13.22 ms and 14.05 MB to 2.43 ms and 2.49 MB. These are medians over three benchmark runs.

We alternated the two versions on the smaller scaling inputs from WYPN 11 and 15, with one warmup and five measurements per version. We compared output hashes and the `elapsed` field from `--stats`. Canonicalizing 5,000 objects took 311.15 ms before and 292.54 ms after. Schema validation of 2,000 records took 577.74 ms before and 560.28 ms after. The slowest new schema run took 927.60 ms. These samples are small. Repeat them on the target hardware.
