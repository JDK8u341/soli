# Soli Language Specification (v0.1)

> **Soli** (`.soli`) — *A Lazy Parameterized Singleton Graph Language*  
> Everything is a `def`. `using` wires a lazy dependency graph. `:` pulls the trigger.

---

## 1. Design Philosophy

Soli collapses modules, objects, dependency injection, lazy thunks, and memoized dynamic programming into **one core primitive: the parameterized singleton (`def`)**.

Instead of writing imperative sequences of instructions against hidden global state, a Soli program defines a **demand-driven graph of singleton nodes**:

1. **Pure nodes are lazy, globally memoized singletons** — calling `fib(40)` computes in $O(n)$ automatically without manual cache tables, and independent branches are safely parallelizable with zero locks.
2. **Side effects are explicit and isolated** — mutable `state` and external capabilities (`io`, `clock`, etc.) live behind a one-way `effect` boundary and are wired at top-level `entry` points for zero-framework testing.
3. **Minimal surface area** — 10 keywords, 1 trigger operator (`:`), and a 13-rule grammar.

---

## 2. Lexical Structure & Keywords

### Keywords (10)
`def` · `effect` · `using` · `new` · `fn` · `state` · `if` · `else` · `return` · `entry`

### Reserved Literals
`true` · `false` · `nil`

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

- **Primitives**: `Int`, `Float`, `Bool`, `Str` (UTF-8, supports interpolation `"x={expr}"`), `Nil`
- **Collections**:
  - **List**: `[1, 2, 3]`
  - **Tuple**: `(a, b)` (supports destructuring in `using` via `-> (a, b)`)
  - **Record**: `#{ name = "Soli", ver = 1 }` (read `r.name`, immutable update `r#{ ver = 2 }`)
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
3. **Local call-by-need (`using new Foo(args) -> x`)**:
   - Evaluated lazily on first `x:` and cached **only within this enclosing `def` instance** (never stored in the global memo table).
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

Soli enforces an **explicit one-way effect membrane**: host capabilities like `io` are built-in `effect def`s, and any `def` that declares `state` or depends on an `effect def` must itself be marked `effect def`. This is checked statically before execution so pure nodes can never silently lose memoization or referential transparency.

1. **Pure `def` (default)**:
   - Cannot declare `state`, cannot contain nested `effect def`s, cannot perform assignments, and cannot `using` or reference any `effect def`.
   - Referentially transparent, lazily memoized by `(Def, args)`, and safe for lock-free parallel evaluation.
2. **`effect def`**:
   - May declare private mutable `state name = expr` (only readable/writable by its own `fn` members and nested `effect def`s).
   - **Not globally memoized**; statements inside `fn` execute strictly in source order.
   - May freely depend on both pure `def`s and other `effect def`s.
3. **Nested `def` vs `fn` members**:
   - `x:sub(args)` where `sub` is a nested `def` returns an **unforced node** bound to `x` (triggered later with `:`).
   - `x:method(args)` where `method` is a `fn` executes immediately and returns its result.
4. **Top-level `entry` assembly**:
   - External `effect` dependencies (`io`, `cnt`, etc.) are wired at `entry` and propagated automatically through the dependency graph (zero pass-through boilerplate in intermediate layers):
   ```soli
   entry prod main(io = io, cnt = cnt):
   entry test main(io = mock_io, cnt = new cnt):
   ```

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

## 7. Built-in Pure & Effect Primitives (v0.1 Minimum Core)

- **List methods**: `xs:len()`, `xs:uncons()` (returns `(head, tail)`), `xs:is_empty()`
- **Pure helpers**: `concat:(a, b, ...)`, `filter(pred):(xs)`, `map(f):(xs)`, `partition(pred):(xs)`, `to_str:(v)`
- **Host `io`**: `io:print(v):`, `io:println(v):`
