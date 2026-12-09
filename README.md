# Soli

**Soli** (`.soli`) is a minimalist **Lazy Parameterized Singleton Graph** programming language, implemented in zero-dependency Go.

- **Everything is a `def`**: modules, services, closures, and cached computations share one primitive.
- **Lazy by default, memoized by identity**: `using fib(n - 1)` automatically yields $O(n)$ dynamic programming; `using new` opts out of global caching for call-by-need locals and infinite streams.
- **One trigger operator (`:`)**: pass unforced blueprints as first-class values (`x`), or pull the trigger (`x:`, `x:method()`).
- **Explicit effect membrane & zero-framework DI**: host capabilities (`io`, `clock`, `env`, `fs`) and mutable `state` live behind `effect def` (statically enforced before execution) and are wired/mocked at `entry`.
- **Batteries-included embedded stdlib**: ships with immutable methods across all primitive/collection types, 46 pure builtins, and 7 embedded Soli standard library modules (`math`, `list`, `str`, `stream`, `option`, `result`, `testing`).

## Quick Taste

```soli
// Automatic O(n) memoized Fibonacci via parameterized singletons
def fib(n)(
    using fib(n - 1) -> left;
    using fib(n - 2) -> right;
) {
    fn : {
        if n <= 1 { return n }
        left: + right:
    }
}

effect def main(
    using io;
    using fib(40) -> ans;
) {
    fn : {
        io:println("fib(40) = {ans:}"):
    }
}

entry prod main(io = io):
```

## Build & Run

Targets **Go 1.27** (`go.mod` specifies `go 1.27.0`, zero third-party dependencies):

```bash
# Build single binary
go build -o bin/soli ./cmd/soli

# Run examples (with --stats to inspect singleton memoization hits)
go run ./cmd/soli run examples/fib.soli --stats
go run ./cmd/soli run examples/qsort.soli --stats
go run ./cmd/soli run examples/nats.soli
go run ./cmd/soli run examples/hello_cnt.soli
go run ./cmd/soli run examples/std_showcase.soli --stats

# Switch entry wiring between prod and mock test
go run ./cmd/soli run examples/di_mock.soli --entry prod
go run ./cmd/soli run examples/di_mock.soli --entry test

# Pass CLI arguments to a script (read via `env:args():`)
go run ./cmd/soli run script.soli -- arg1 arg2

# Static parse + explicit effect boundary check only
go run ./cmd/soli check examples/std_showcase.soli

# Run full test suite
go test -v ./...
```

## Standard Library & Host Effects

- **Embedded Standard Library (`std/*.soli`)** — automatically available without imports (and shadowable by user `def`s):
  - Pure modules: `math` (`pi`/`e`/`tau`, `gcd`, `lcm`, `fact`, `fib`, `is_prime`, `sign`, `lerp`, `sum_to`), `list` (`qsort`, `unique`, `flatten`, `intersperse`, `range_step`, `zip_index`, `frequencies`), `str` (`join`, `lines`, `words`, `is_blank`, `pad_left`, `pad_right`, `reverse`, `capitalize`), `stream` (`nats`, `const_stream`, `fibs`, `take`, `drop`, `map`, `filter`), `option`, `result`.
  - Effect module: `testing` (`effect def` assertion collector with `check`, `eq`, `passed`, `failed`, `failures`, `summary`).
- **Host Effects (`effect def`, mockable via `entry`)**:
  - `io` (`print`, `println`, `eprintln`, `read_line`, `read_all`), `clock` (`now_ms`, `now_sec`, `iso`), `env` (`get`, `get_or`, `args`), `fs` (`read_text`, `write_text`, `exists`).

## Documentation & Examples

- Language Specification: [SPEC.md](./SPEC.md)
- Example Programs: [`examples/`](./examples/)
  - `hello_cnt.soli` — Stateful counter singleton & `entry` wiring
  - `fib.soli` — Automatic $O(n)$ memoized DP via parameterized singletons
  - `qsort.soli` — Immutable lazy quicksort with tuple destructuring
  - `nats.soli` — Infinite lazy stream in 6 lines
  - `di_mock.soli` — Transitive zero-framework DI mocking via `entry`
  - `std_showcase.soli` — End-to-end showcase of all 7 embedded standard library modules

## License

Licensed under the [Apache License, Version 2.0](./LICENSE).
