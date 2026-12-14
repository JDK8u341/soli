# Soli

Soli is a pure lazy graph language implemented in Go with **5 keywords** (`import`, `def`, `memo`, `using`, `entry`), zero methods, and Dialogue I/O. Define nodes with `def`, wire lazy dependencies with `using`, navigate members with `.`, branch with right-associative `? :`, and trigger a node's lazy trailing expression with `:`.

```soli
memo def Fib(n) {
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

## Build and run

Use Go 1.24 or later. The standard library is embedded at build time.

```sh
go build -o bin/soli ./cmd/soli
go run ./cmd/soli run examples/outputs.soli --entry prod
go run ./cmd/soli run examples/fib.soli --stats
go run ./cmd/soli check examples/std_showcase.soli
go test -race ./...
```

Other examples cover [infinite streams](examples/nats.soli), [quicksort](examples/qsort.soli), and [the standard library](examples/std_showcase.soli). Dialogue programs return commands built with [host](std/host.soli) and [io](std/io.soli).

Licensed under [Apache 2.0](LICENSE).
