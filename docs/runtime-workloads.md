# Soli application benchmarks

[简体中文](runtime-workloads.zh-CN.md) · [Execution model](runtime.md) · [Benchmark driver](../bench/runtime/README.md) · [Verification](verification.md)

Measured on 2026-12-15 on Windows x64 with a Ryzen 7 8745H, Go 1.27.0 and Node.js 24.11.1. The experiment targets execution and allocation costs in ordinary programs. The drivers use identical Soli sources for each build and record SHA-256 hashes for the sources, binaries and inputs. Results describe this machine and these inputs.

## Seven real commands

One comparison starts from the previous [cross-definition fusion](runtime.md) build. A separate comparison starts from commit [4bf4905](https://github.com/JDK8u341/soli/commit/4bf4905547b88c7056ae3360d889ac1c00d4cf64). The first 12 SHA-256 digits of the Windows binaries are `0c5e19b809b0` for fusion, `4dfbd112bbfe` for the commit and `2c7ac245170f` for the current build.

Each comparison alternated the two builds for one warmup pair and eight timed pairs per task. The driver checked all 252 outputs including warmups. The millisecond columns show the individual `elapsed` medians from the fusion comparison. Each percentage is the median of the new-to-old time ratios within pairs, minus one, expressed as a percentage. Negative values mean less time. Process measurements include startup, loading, checking, data transfer and exit. All 28 measurements across both comparisons passed the [regression check](../bench/runtime/README.md).

| Task | Fusion ms | Current ms | Execution vs fusion | Process vs fusion | Execution vs commit | Process vs commit |
|---|---:|---:|---:|---:|---:|---:|
| freqcount | 183.4 | 104.6 | -43.3% | -33.7% | -44.3% | -32.9% |
| multisort | 341.3 | 270.0 | -21.1% | -18.3% | -19.4% | -16.2% |
| canonical | 283.0 | 251.0 | -11.3% | -9.8% | -12.6% | -11.1% |
| schema | 547.9 | 432.9 | -20.7% | -17.8% | -24.6% | -21.7% |
| xml-validate | 209.6 | 185.1 | -12.4% | -8.1% | -12.2% | -9.5% |
| xml-query | 222.6 | 202.2 | -9.9% | -9.0% | -11.1% | -7.7% |
| grapheme | 500.9 | 493.2 | -2.4% | -3.0% | -6.0% | -5.4% |

The `--stats` counters identify which paths ran. Frequency counting made 41,120 direct callbacks and scanned 437,765 bytes in batches. Sorting performed 776,355 direct type tests. Schema validation created 222,228 compact records and evaluated 577,088 predicates at their call sites. XML queries executed 680,376 primitives directly. Several optimizations can run together, so the counters cannot isolate the time saved by any one change.

## Allocation costs

Three larger inputs each ran once per version with the same instrumented CLI and Go pprof. We verified identical output bytes. The sampled `alloc_space` totals include startup, loading and memory already reclaimed. Peak resident memory is a separate measurement. Sampling error can be substantial for short runs.

| Input | Fusion MiB | Current MiB | Change |
|---|---:|---:|---:|
| XML | 161.4 | 109.6 | -32.1% |
| JSON | 252.5 | 195.9 | -22.4% |
| freqcount | 2266.6 | 701.0 | -69.1% |

The XML query ran over 100,000 `item` elements. The JSON schema covered 5,000 records. The frequency input had 50 hot keys, 224,975 regular keys and 4,975 tail keys, or 230,000 distinct keys in total. It was generated separately from the 10,000-key timing case above. Sampled allocations for copying list branches fell from about 1,216 MiB to 196 MiB on this input.

For [byte views](../internal/eval/byte_views_bench_test.go), [persistent updates](../internal/eval/list_set_bench_test.go) and [runtime workloads](../internal/eval/runtime_bench_test.go), copy the same three test files to each source tree. We ran fusion first, then the current build. Each value is the median of three readings. Timings are sensitive to changes in clock speed. Allocation figures are usually more stable.

```powershell
go test ./internal/eval -run '^$' -bench '^Benchmark(ListSet|ByteViews|RuntimeWorkloads)$' -benchmem -benchtime=200ms -count=3
```

| Task | ns/op | B/op | allocs/op |
|---|---:|---:|---:|
| `ByteViews/detach` | 38.16 → 27.1 | 72 → 48 | 2 → 1 |
| `ByteViews/append` | 183845 → 96452 | 525954 → 197856 | 7704 → 4207 |
| `ByteViews/suffix` | 182831 → 49.79 | 163872 → 24 | 3 → 2 |
| `ListSet/random` | 787.1 → 674.6 | 1343 → 751 | 5 → 10 |
| `ListSet/groups-of-four` | 860 → 256.9 | 1343 → 272 | 5 → 4 |
| `RuntimeWorkloads/callbacks` | 2957515 → 950574 | 2222285 → 47746 | 47718 → 5911 |
| `RuntimeWorkloads/records` | 4698229 → 1825938 | 4622590 → 895286 | 67721 → 21817 |
| `RuntimeWorkloads/type` | 1688559 → 644441 | 320574 → 494 | 20008 → 8 |
| `RuntimeWorkloads/byte-scan` | 435515 → 40183 | 10770 → 10721 | 9 → 9 |
| `RuntimeWorkloads/byte-search` | 844225 → 584201 | 105236 → 10730 | 11817 → 9 |

The suffix case selects four code points near the end of a 40,960-code-point string. Negative indices let it start at the end. Scattered updates on large lists allocate more objects but fewer bytes. Four consecutive writes to the same location allow just the final edit to enter the tree. Each of the five interpreter benchmarks runs 10,000 steps per operation.

## Resident processes

We reused seven [cross-language kernels](../bench/cross/kernels.soli), kept one process per version and changed the seed each round. Four warmups preceded 21 alternating pairs. All 350 answers matched the independent reference. Times include communication. The `ipc` case measures the round trip itself and is sensitive to scheduling at microsecond scales.

| Task | Fusion ms | Current ms | Paired change | Current faster |
|---|---:|---:|---:|---:|
| ipc | 0.0320 | 0.0388 | 4.4% | 8/21 |
| sum | 7.0362 | 7.0915 | 3.7% | 8/21 |
| mix | 15.5251 | 15.7224 | 0.1% | 10/21 |
| pipeline | 0.5317 | 0.4284 | -0.1% | 11/21 |
| damp | 5.8300 | 5.6772 | -1.2% | 11/21 |
| list | 1.0941 | 1.0281 | -4.8% | 14/21 |
| nats | 0.1086 | 0.0905 | -16.6% | 15/21 |

The sum and communication cases slowed in this sample. A separate 101-pair check of strided list access found 72 faster pairs and a median paired reduction of 10.7%. The full WYPN run checks correctness and stress limits. Its wall time includes hundreds of startups and the runner's own work. Use alternating comparisons for performance decisions.

A 101-pair follow-up against fusion measured 0.7% more time for summation and 3.0% less for communication. Against the published commit, summation took 0.6% less time, integer mixing took 0.4% more and the floating-point recurrence took 1.5% less. Small differences can change direction across batches.

## Full WYPN

Runner `8cd8706` completed all 30 challenges separately for `control` (commit `4bf4905`), `fusion` (previous local build) and `final` (current build). These runs were scheduled separately from compilation, profiling and other tests. There was one complete run per version. The RSS column is the highest reported peak across cases.

| Build | Total s | Calibrated startup ms | Highest RSS MiB | Gate 1 | Gate 2 |
|---|---:|---:|---:|---:|---:|
| control | 232.4 | 14.9 | 80.7 | 487/487 | 59/59 |
| fusion | 266.2 | 23.2 | 81.3 | 487/487 | 59/59 |
| final | 187.6 | 13.4 | 67.9 | 487/487 | 59/59 |

Of 59 stress cases, 58 took less time than fusion and 56 took less time than the published commit. The only slowdown against fusion was grapheme handling in task 18. It disappeared in the eight-pair follow-up above using the same 200,000-cluster input. Deep path normalization in task 7 and deeply nested bracket rejection in task 11 took about 2 and 1 extra milliseconds respectively against the published commit. A separate 31-pair check including startup measured 2.6% and 0.5% less time respectively, with the same output and diagnostics.

## Cross-language comparisons

The [standard suite](../bench/cross/README.md) checked 444 answers on Windows x64. Cells are median resident milliseconds over five rounds after two warmups. `Soli VM` disables the JIT. Clang simplified the C sum. The separate `C loop` variant retained the loop and took 3.280 ms. These runs measured each engine in sequence. For small differences between Soli builds, prefer the alternating measurements above.

| Task | 4bf4905 | Current | Soli VM | Go | C | Node |
|---|---:|---:|---:|---:|---:|---:|
| ipc | 0.023 | 0.053 | 0.025 | 0.039 | 0.017 | 0.136 |
| sum | 7.119 | 6.439 | 403.932 | 3.181 | 0.031 | 10.843 |
| mix | 15.112 | 15.901 | 458.524 | 15.032 | 15.329 | 15.478 |
| pipeline | 6.962 | 0.345 | 0.344 | 0.480 | 0.356 | 1.156 |
| damp | 5.918 | 6.206 | 80.343 | 2.625 | 2.941 | 3.634 |
| list | 8.044 | 0.997 | 1.024 | 0.466 | 0.302 | 0.823 |

Two further comparisons alternated each pair for seven rounds after four warmups, checking 154 answers per comparison. The Windows pair used an SBCL 2.5.11 saved executable image and Soli with JIT. The WSL Linux amd64 pair used GHC 9.6.7 `-O2` and Soli's portable interpreter. Compare times only within each operating system. Units are milliseconds.

| Task | Windows SBCL | Windows Soli | Linux GHC | Linux Soli |
|---|---:|---:|---:|---:|
| ipc | 0.044 | 0.064 | 0.076 | 0.063 |
| sum | 4.207 | 6.735 | 3.401 | 396.079 |
| mix | 16.465 | 15.002 | 15.029 | 426.979 |
| pipeline | 0.401 | 0.443 | 0.434 | 0.369 |
| damp | 2.531 | 5.929 | 2.691 | 76.804 |
| list | 0.504 | 1.086 | 0.348 | 1.172 |
| nats | 2.587 | 0.153 | 0.085 | 0.089 |

Scalar loops remain the main gap for the portable interpreter. `pipeline` fuses into a single loop, while Linux still interprets the batches for `sum` and `mix`. The `list` test includes both construction and strided reads. Persistent lists have different costs from contiguous arrays. Soli fuses the finite prefix and reduction in `nats`. This result only applies to supported stream shapes.
