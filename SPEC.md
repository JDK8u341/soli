# Soli Language Specification (v0.1)

> **Soli** (`.soli`) — *A Lazy Parameterized Singleton Graph Language*  
> Everything is a `def`. `using` wires a lazy dependency graph. `:` pulls the trigger.

---

## 1. Design Philosophy

Soli collapses modules, objects, dependency injection, lazy thunks, and memoized dynamic programming into **one core primitive: the parameterized singleton (`def`)**.

Instead of writing imperative sequences of instructions against hidden global state, a Soli program defines a **demand-driven graph of singleton nodes**:

1. **Pure nodes are lazy, globally memoized singletons** — calling `fib(40)` computes in $O(n)$ automatically without manual cache tables, and independent branches are safely parallelizable with zero locks.
2. **Side effects are explicit and isolated** — mutable `state` and external capabilities (`io`, `clock`, `env`, `fs`, etc.) live behind a one-way `effect` boundary and are wired at top-level `entry` points for zero-framework testing.
3. **Minimal surface area** — 10 keywords, 1 trigger operator (`:`), and a 13-rule grammar.

---

## 2. Lexical Structure & Keywords

### Keywords (10)
`def` · `effect` · `using` · `new` · `fn` · `state` · `if` · `else` · `return` · `entry`

### Reserved Literals & Special Identifiers
- **Literals**: `true` · `false` · `nil`
- **`self`**: Inside any `def`, `self` resolves to the enclosing `NodeInstance` (unless shadowed by a parameter, slot, or state), allowing methods to invoke sibling methods or nested `def`s via `self:helper(...)`.

### Numeric & String Literals
- **Integers**: Decimal (`42`, `1_000_000`), hexadecimal (`0xFF`, `0X1a_2b`), binary (`0b1010_0101`), and octal (`0o755`) literals with optional `_` digit separators.
- **Floats**: Decimal (`3.14`) and scientific notation (`1e5`, `2.5e-3`, `1E+2`), with optional `_` separators.
- **Strings**: UTF-8 double-quoted strings with interpolation (`"x={expr}"`) and escape sequences `\n`, `\t`, `\r`, `\\`, `\"`, `\{`, `\}`, `\0`, and `\u{XXXX}` (Unicode scalar values).

### Comments
- Line comment: `// ...`
- Block comment: `/* ... */`

### The Unambiguous `:` Rule
The colon `:` has **exactly one meaning** across the entire language: **triggering or accessing a node**.  
To keep `:` 100% unambiguous, Soli intentionally omits ternary `a ? b : c` (use `if/else` expressions) and uses `=` inside records (`#{ k = v }`).

| Syntax | Meaning |
| :--- | :--- |
| `x` | Node blueprint/reference itself (unforced, first-class value) |
| `x:` | Trigger `x`'s default behavior `fn :` with 0 arguments |
| `x:(a, b)` | Trigger `x`'s default behavior `fn :` with arguments `(a, b)` |
| `x:m(a, b)` | If `m` is a `fn`, invoke it immediately; if `m` is a nested `def`, instantiate & return the unforced node |
| `io:print("hi"):` | Left-associative chaining: instantiate `print("hi")` under `io`, then `:` triggers its `fn :` |

---

## 3. Data Types

All values in Soli are **immutable**, except private `state` slots encapsulated inside `effect def`.

- **Primitives**: `Int` (64-bit signed), `Float` (IEEE-754 64-bit; exact cross-type equality/ordering with `Int` including values $> 2^{53}$, normalized `-0.0`/`+0.0`, and IEEE `NaN`/`±Inf` handling), `Bool`, `Str` (UTF-8, rune-indexed methods), `Nil`
- **Collections**:
  - **List**: `[1, 2, 3]` (lexicographical ordering; all methods return new immutable lists)
  - **Tuple**: `(a, b)` (supports destructuring in `using` via `-> (a, b)`)
  - **Record**: `#{ name = "Soli", ver = 1 }` (read `r.name`, immutable update `r#{ ver = 2 }` or `r:set(k, v)`)
- **Node References**: Any `def(...)` instance is a first-class value (eliminating the need for separate lambda syntax; e.g., `lt(pivot:)` is directly passable to `filter`/`partition`).

---

## 4. `def`, `using`, and Laziness Semantics

### 4.1 Node Definitions
```soli
def Name(param1, param2)(
    using expr1 -> slot1;
    using new expr2 -> slot2;
    using expr3 -> (a, b);
) {
    fn : { ... }
    fn helper(x) { ... }
}
```
Both `(params)` and `(using ...)` headers are optional.

### 4.2 Unified Lazy `using` Rules
Every declaration inside the `using` header creates **lazy slot(s)** that are never evaluated when the node is constructed — they are only forced when triggered via `:`.

1. **Same-name shorthand**: `using io;` is equivalent to `using io -> io;`.
2. **Global parameterized singleton (`using Foo(args) -> x`)**:
   - For a pure `def`, the global identity key is `(Foo, value_hash(args))`.
   - First time `x:` is evaluated, `Foo`'s `fn :` runs and the result is latched globally. Subsequent `using Foo(args)` with equal arguments hit the cache in $O(1)$.
3. **Local call-by-need (`using new Foo(args) -> x` / `using new mod:member(args) -> x`)**:
   - Evaluated lazily on first `x:` and cached **only within this enclosing `def` instance** (never stored in the global memo table).
   - Works for both top-level/lexical `def`s and nested member `def`s (e.g., `using new stream:nats(1) -> s;`, `using new stream:fibs() -> f;`).
   - Ideal for cold/transient intermediates and infinite streams.
4. **Expression & Pipeline thunks (`using expr -> x`)**:
   - `expr` is wrapped in a local lazy slot `x` (evaluated once on first `x:`).
   - **Pipe operator `|>`**: `x |> expr` universally desugars to `(expr):(x)`.
     - `v |> to_str` → `to_str:(v)`
     - `5 |> add(3)` → `(add(3)):(5)`
5. **Lazy tuple destructuring (`using expr -> (a, b)`)**:
   - `a` and `b` are both lazy slots sharing a single underlying thunk for `expr`.
   - Neither `a` nor `b` forces `expr` until `a:` or `b:` is first evaluated; once forced, the unpacked tuple is cached so the remaining slot resolves in $O(1)$.

### 4.3 Cycle Detection
Every lazy node/thunk transitions through three states:
`Unforced` → `Evaluating` → `Done(value)`

If forcing a node encounters `Evaluating`, the runtime immediately raises a `CycleError` with the full dependency cycle trace rather than overflowing the stack.

---

## 5. Effects, `state`, and `entry` Wiring

Soli enforces an **explicit one-way effect membrane**: host capabilities (`io`, `clock`, `env`, `fs`) and stateful stdlib modules (`testing`) are `effect def`s, and any `def` that declares `state` or depends on an `effect def` must itself be marked `effect def`. This is checked statically before execution so pure nodes can never silently lose memoization or referential transparency.

1. **Pure `def` (default)**:
   - Cannot declare `state`, cannot contain nested `effect def`s, cannot perform assignments, and cannot `using` or reference any `effect def`.
   - A pure `def` nested inside an `effect def` cannot read outer `state`, invoke outer nested `effect def`s, or reference outer effect-/state-derived `using` slots.
   - Referentially transparent, lazily memoized by `(Def, args)`, and safe for lock-free parallel evaluation.
2. **`effect def`**:
   - May declare private mutable `state name = expr` (only readable/writable by its own `fn` members and nested `effect def`s).
   - **Not globally memoized**; statements inside `fn` execute strictly in source order.
   - May freely depend on both pure `def`s and other `effect def`s.
3. **Nested `def` vs `fn` members**:
   - `x:sub(args)` where `sub` is a nested `def` returns an **unforced node** bound to `x` (triggered later with `:`).
   - `x:method(args)` where `method` is a `fn` executes immediately and returns its result.
4. **Top-level `entry` assembly**:
   - External `effect` dependencies (`io`, `clock`, `env`, `fs`, `testing`, user `effect def`s) are wired at `entry` and propagated automatically through the dependency graph (including through pure higher-order functions like `map`/`filter`/`fold`, with zero pass-through boilerplate):
   ```soli
   entry prod main(io = io, clock = clock, cnt = cnt):
   entry test main(io = mock_io, clock = fake_clock, cnt = new cnt, testing = new testing):
   ```
   - The static checker rejects wiring any `effect def` into a pure target `def` or non-effect wiring slot.

---

## 6. Formal Grammar (EBNF)

```ebnf
program    := (def_decl | entry_decl)*
def_decl   := "effect"? "def" IDENT params? using_hdr? "{" member* "}"
params     := "(" (IDENT ("," IDENT)*)? ")"
using_hdr  := "(" using_item* ")"
using_item := "using" "new"? expr ("->" pattern)? ";"?
pattern    := IDENT | "(" IDENT ("," IDENT)* ")"
member     := def_decl | fn_decl | state_decl
state_decl := "state" IDENT "=" expr ";"?          /* effect def only */
fn_decl    := "fn" (IDENT | ":") params? "{" stmt* "}"
stmt       := "if" expr block ("else" block)?
            | "return" expr?
            | IDENT "=" expr                       /* state mutation only */
            | expr
expr       := pipe_expr                            /* a |> b, binary/unary ops, literals, trigger chains x:m() / x: */
entry_decl := "entry" IDENT? IDENT "(" (IDENT "=" expr ","?)* ")" ":"
```

---

## 7. Built-in Primitives, Host Effects & Embedded Standard Library

### 7.1 Immutable Value Methods

Every value type supports universal fallback methods `v:type_name()`, `v:is_nil()`, and `v:to_str()`, plus type-specific immutable methods (no method mutates its receiver):

| Type | Methods |
| :--- | :--- |
| **`Int`** | `abs()`, `neg()`, `sign()`, `is_even()`, `is_odd()`, `pow(e)`, `clamp(lo, hi)`, `min(o)`, `max(o)`, `to_float()`, `to_int()`, `to_str()` |
| **`Float`** | `abs()`, `neg()`, `sign()`, `floor()`, `ceil()`, `round()`, `sqrt()`, `pow(e)`, `clamp(lo, hi)`, `min(o)`, `max(o)`, `is_nan()`, `is_inf()`, `to_int()`, `to_float()`, `to_str()` |
| **`Bool`** | `not()`, `to_int()`, `to_str()` |
| **`Str`** | `len()` (runes), `byte_len()`, `is_empty()`, `upper()`, `lower()`, `trim()`, `trim_prefix(p)`, `trim_suffix(s)`, `contains(sub)`, `starts_with(p)`, `ends_with(s)`, `split(sep)`, `replace(old, new)`, `slice(start, end)` (rune-safe, negative indices), `chars()`, `index_of(sub)` (rune index), `repeat(n)`, `to_int()`, `to_float()`, `to_str()` |
| **`List`** | `len()`, `is_empty()`, `head()`, `tail()`, `uncons()`, `last()`, `init()`, `get(i)` (supports negative index), `get_or(i, def)`, `push(v)`, `prepend(v)`, `slice(start, end)`, `reverse()`, `contains(v)`, `index_of(v)`, `take(n)`, `drop(n)`, `flatten()`, `join(sep)`, `zip(other)`, `enumerate()`, `distinct()` |
| **`Tuple`** | `len()`, `get(i)`, `first()`, `second()`, `to_list()` |
| **`Record`** | `keys()`, `values()`, `entries()` (sorted `(k, v)` tuples), `len()`, `is_empty()`, `has(k)`, `get(k)`, `get_or(k, def)`, `set(k, v)`, `delete(k)`, `merge(other)` |
| **`Nil`** | `is_nil()`, `to_str()` |

### 7.2 Built-in Pure `def`s (46)

Higher-order collection builtins support **both** curried pipe form (`xs |> map(f)`) and direct form (`map:(xs, f)`):

- **Conversions & introspection (6)**: `to_str`, `to_int`, `to_float`, `to_bool`, `type_of`, `is_nil`
- **Collections & HOFs (26)**: `concat`, `len`, `range`, `repeat`, `map`, `filter`, `flat_map`, `fold`, `fold_right`, `partition`, `zip`, `zip_with`, `any`, `all`, `find`, `count`, `take`, `drop`, `take_while`, `drop_while`, `reverse`, `sort_by`, `group_by`, `chunk`, `sum`, `product`
- **Math primitives (9)**: `abs`, `min`, `max`, `clamp`, `pow`, `sqrt`, `floor`, `ceil`, `round`
- **Functional & assertions (5)**: `id`, `const`, `compose` (`compose(f, g):(x)` → `f:(g:(x))`), `assert` (`assert:(cond)` / `assert:(cond, msg)`), `panic` (`panic:(msg)`)

### 7.3 Host Built-in `effect def`s

All host capabilities are built-in `effect def`s (`IsEffect: true`) and can be mocked via `entry` wiring:

- **`io`**: `io:print(v):`, `io:println(v):`, `io:eprintln(v):`, `io:read_line():` (returns `nil` on EOF), `io:read_all():`
- **`clock`**: `clock:now_ms():`, `clock:now_sec():`, `clock:iso():` (UTC RFC3339)
- **`env`**: `env:get(key):` (returns `nil` if unset), `env:get_or(key, fallback):`, `env:args():` (CLI arguments passed after `--`)
- **`fs`**: `fs:read_text(path):`, `fs:write_text(path, content):`, `fs:exists(path):`

### 7.4 Embedded Standard Library (`std/`)

Soli embeds a pure-Soli standard library (`std/*.soli`), preloaded automatically before user declarations (user `def`s may shadow stdlib modules if desired, while purity and effect boundaries remain statically enforced):

| Module | Kind | Exports |
| :--- | :--- | :--- |
| **`math`** | pure `def` | `pi()`, `e()`, `tau()`, `gcd(a, b)`, `lcm(a, b)`, `fact(n)`, `fib(n)`, `is_prime(n)`, `sign(x)`, `lerp(a, b, t)`, `sum_to(n)` |
| **`list`** | pure `def` | `qsort(xs)`, `unique(xs)`, `flatten(xs)`, `intersperse(sep, xs)`, `range_step(start, end, step)`, `zip_index(xs)`, `frequencies(xs)` |
| **`str`** | pure `def` | `join(sep, xs)`, `lines(s)`, `words(s)`, `is_blank(s)`, `pad_left(s, width, ch)`, `pad_right(s, width, ch)`, `reverse(s)`, `capitalize(s)` |
| **`stream`** | pure `def` | Infinite `using new` lazy streams (`head()`/`tail()`): `nats(start)`, `const_stream(val)`, `fibs()`, `take(k, s)`, `drop(k, s)`, `map(f, s)`, `filter(pred, s)` |
| **`option`** | pure `def` | Tagged records (`some`/`none`): `some(v)`, `none()`, `is_some(o)`, `is_none(o)`, `unwrap_or(o, fallback)`, `map(o, f)`, `and_then(o, f)` |
| **`result`** | pure `def` | Tagged records (`ok`/`err`): `ok(v)`, `err(e)`, `is_ok(r)`, `is_err(r)`, `unwrap_or(r, fallback)`, `map(r, f)`, `map_err(r, f)`, `and_then(r, f)` |
| **`testing`** | `effect def` | Stateful test collector: `check(cond, label)`, `eq(got, want, label)`, `passed()`, `failed()`, `failures()`, `summary()` |
