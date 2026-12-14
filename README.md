# Soli

Soli is a pure lazy graph language implemented in Go with **4 keywords** (`import`, `def`, `using`, `entry`), zero methods, and Dialogue I/O. Define nodes with `def`, wire lazy dependencies with `using`, navigate members with `.`, branch with right-associative `? :`, and trigger a node's lazy trailing expression with `:`.

```soli
def Fib(n) {
    using Fib(n - 1) -> left
    using Fib(n - 2) -> right
    n <= 1 ? n : left: + right:
}

entry prod host.write_stdout("{Fib(40):}\n", host.done())
```

Every `def`'s optional final expression acts as an anonymous lazy `using` output that preserves its exact returned value (never auto-triggering returned nodes):

```soli
def A(x) { x + 1 }
def B(x) { A(x) }
def C(x) { A(x): }
// B(1):  -> A(1) node
// B(1):: -> 2
// C(1):  -> 2
```

See [examples/outputs.soli](examples/outputs.soli) and [the language specification](SPEC.md).

## Unified Syntax

| Form | Meaning |
|---|---|
| `def scale(k) { width * k }` | Nested definition with lazy trailing output |
| `rect.scale(2):` | Access nested definition with `.` and trigger `:` |
| `B(1):` / `B(1)::` | Preserve returned node / chained trigger |
| `list.len(xs):` / `xs \|> list.len` | Pure built-in primitive module `def` |
| `is(r, result.ok):` | Constructor identity check |
| `bytes.empty:` / `bytes.slice(b, 0, n):` | Persistent `Bytes` rope operations |
| `using a -> cond ? b` | Guarded lazy binding with exclusive Hit Checker |

## Automatic result sharing

Write `def Fib(n)` as above. To migrate older code, replace `memo def` with `def`. The name `memo` is now an ordinary identifier.

For a given node, `g:` evaluates its output once on demand. Across separate calls the Go runtime can also reuse a completed scalar result. It keeps one recent eligible result per definition. If the definition is entered again while still evaluating an eligible call, it switches to a shared FIFO cache of up to 4,096 results per runtime. A tail call inside the same evaluation loop takes no extra cache entry.

Keys include the definition, the lexical parent instance and up to 64 bytes of tagged scalar arguments. A single flat top-level data record with scalar fields also qualifies. The runtime skips complex graphs and NaN, preserves numeric types and signed zero, and stores only successful scalar results with strings limited to 64 bytes. Cache eviction can cause recomputation.

Dialogue programs build command values. The host executes each command it encounters, including repeated reads and writes. The automatic cache never stores commands or their execution.

Use `--stats` to see `auto_hits`, `auto_misses` and `auto_evictions`. A miss counts an eligible lookup even if the eventual result cannot be stored. The aggregate `memo_hits` and `memo_misses` also count singleton lookups.

## Build and run

Use Go 1.27 or later. The standard library is embedded at build time.

```sh
go build -o bin/soli ./cmd/soli
go run ./cmd/soli run examples/outputs.soli --entry prod
go run ./cmd/soli run examples/fib.soli --stats
go run ./cmd/soli check examples/std_showcase.soli
go test -race ./...
```

Other examples cover [infinite streams](examples/nats.soli), [quicksort](examples/qsort.soli), and [the standard library](examples/std_showcase.soli). Dialogue programs return commands built with [host](std/host.soli) and [io](std/io.soli).

Licensed under [Apache 2.0](LICENSE).
