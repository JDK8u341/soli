# Soli

**Soli** (`.soli`) is a minimalist **Lazy Parameterized Singleton Graph** programming language.

- **Everything is a `def`**: modules, services, closures, and cached computations share one primitive.
- **Lazy by default, memoized by identity**: `using fib(n - 1)` automatically yields $O(n)$ dynamic programming; `using new` opts out of global caching for call-by-need locals and infinite streams.
- **One trigger operator (`:`)**: pass unforced blueprints as first-class values (`x`), or pull the trigger (`x:`, `x:method()`).
- **Zero-framework dependency injection**: external capabilities and stateful `effect def`s are isolated and wired at `entry`.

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

## Documentation & Examples

- Language Specification: [SPEC.md](./SPEC.md)
- Example Programs: [`examples/`](./examples/)
  - `hello_cnt.soli` — Stateful counter singleton & `entry` wiring
  - `fib.soli` — Automatic memoized DP vs `using new`
  - `qsort.soli` — Immutable lazy quicksort with tuple destructuring
  - `nats.soli` — Infinite lazy stream in 6 lines
