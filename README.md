# Soli

**Soli** (`.soli`) is a minimalist **Lazy Parameterized Singleton Graph** programming language, implemented in zero-dependency Go.

- **Everything is a `def`**: modules, services, closures, and cached computations share one primitive.
- **Lazy by default, memoized by identity**: `using fib(n - 1)` automatically yields $O(n)$ dynamic programming; `using new` opts out of global caching for call-by-need locals and infinite streams.
- **One trigger operator (`:`)**: pass unforced blueprints as first-class values (`x`), or pull the trigger (`x:`, `x:method()`).
- **Explicit effect membrane & zero-framework DI**: host capabilities (`io`) and mutable `state` live behind `effect def` (statically enforced before execution) and are wired at `entry`.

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

Requires **Go 1.22+** (zero third-party dependencies):

```bash
# Build single binary
go build -o bin/soli ./cmd/soli

# Run examples (with --stats to inspect singleton memoization hits)
go run ./cmd/soli run examples/fib.soli --stats
go run ./cmd/soli run examples/qsort.soli --stats
go run ./cmd/soli run examples/nats.soli
go run ./cmd/soli run examples/hello_cnt.soli

# Switch entry wiring between prod and mock test
go run ./cmd/soli run examples/di_mock.soli --entry prod
go run ./cmd/soli run examples/di_mock.soli --entry test

# Static parse + explicit effect boundary check only
go run ./cmd/soli check examples/fib.soli

# Run test suite
go test -v ./...
```

## Documentation & Examples

- Language Specification: [SPEC.md](./SPEC.md)
- Example Programs: [`examples/`](./examples/)
  - `hello_cnt.soli` — Stateful counter singleton & `entry` wiring
  - `fib.soli` — Automatic $O(n)$ memoized DP via parameterized singletons
  - `qsort.soli` — Immutable lazy quicksort with tuple destructuring
  - `nats.soli` — Infinite lazy stream in 6 lines
  - `di_mock.soli` — Transitive zero-framework DI mocking via `entry`

## License

Licensed under the [Apache License, Version 2.0](./LICENSE).
