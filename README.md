# Soli

[简体中文](README.zh-CN.md) · [Language specification](SPEC.md) · [Type inference](docs/type-system.md) · [Standard library](docs/library.md) · [Testing and WYPN](docs/verification.md) · [Interpreter and benchmarks](docs/runtime.md)

Soli is a pure, lazy graph language implemented in Go. Its four keywords are `import`, `def`, `using` and `entry`. A program builds immutable nodes. A colon asks a node for its output. The host performs I/O by following commands returned from an entry.

```soli
def Fib(n) {
    using Fib(n - 1) -> left
    using Fib(n - 2) -> right
    n <= 1 ? n : left: + right:
}

entry prod host.write_stdout("{Fib(40):}\n", host.done())
```

This prints `102334155`. The two `using` bindings are lazy, so the base case never requests either predecessor. Soli shares results automatically. See [result sharing](SPEC.md#sharing) for cache limits.

## Try it

Use Go 1.27 or newer. The standard library is embedded during the build. On Windows use `go build -o bin/soli.exe ./cmd/soli` for the executable expected by the WYPN configuration.

```sh
go build -o bin/soli ./cmd/soli
go run ./cmd/soli check --types examples/types.soli
go run ./cmd/soli types examples/types.soli
go run ./cmd/soli run --types examples/types.soli
```

The last command prints `(7, "hi!!", [[7]], [10, 0])`. Try [lazy outputs](examples/outputs.soli), [Fibonacci](examples/fib.soli), [infinite streams](examples/nats.soli), [quicksort](examples/qsort.soli) and [library operations](examples/std_showcase.soli).

## Types without annotations

```soli
def add(x, y) { x + y }
def wrap(x) { [x] }
def twice(f, x) { f(f(x):): }
def choose(n) { n > 0 ? 42 : "negative" }

entry (add(2, 3):, add("so", "li"):, twice(wrap, 7):, choose(0):)
```

`soli types` infers `(Int, Str, List<List<Int>>, Int | Str)` for this entry. A different type in each branch is valid. Adding `1` to the last component would require narrowing it to a number first. In the [complete example](examples/types.soli), a nested `def` captures its parent and a tagged tuple keeps a parse error separate from the numeric payload.

## Command line

```text
soli run [--entry NAME] [--stats] [--types] [--no-jit] FILE [-- ARG...]
soli check [--types] FILE
soli types FILE
soli version
```

* `types` shows open templates, demanded instances and entry types. `check --types` performs the same strict analysis without executing the program. A failure stops `run --types` before any program I/O. All root entries are checked, even when `--entry` selects one.
* Static checking is opt-in in 0.4. Plain `check` checks structure. Plain `run` retains runtime truthiness. `soli FILE` is shorthand for `soli run FILE`. Use `--` to pass arguments to `host.args`.
* The first entry named `prod` or `default` runs unless selected explicitly. If neither exists, the first entry runs. Returning a pure value does not print it. Use `host.write_stdout(value, host.done())` to print.
* `--stats` reports time, caches, node creation, lazy evaluation, Dialogue steps, stack peaks, JIT, cross-definition fusion, eliminated lists, stream iterations, compact records, dynamic callbacks, byte scans and list counters on stderr. See [real workload measurements](docs/runtime-workloads.md).
* `--no-jit` disables native code generation and keeps bytecode and collection optimizations. Windows x64 tries to compile hot numeric loops by default. Other platforms use the portable interpreter. See [execution and cross-language benchmarks](docs/runtime.md).

## Migrating older programs

Replace `memo def` with `def`. Use nested definitions and `obj.child(x):` for named computations, `cond ? a : b` for branching, and a final expression in place of an output block. `fn`, `new`, `if`, `else` and `memo` are ordinary names. Use `list.len(xs):` or `xs |> list.len` for list length.

[Apache License 2.0](LICENSE)
