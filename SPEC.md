# Soli Language Specification (v0.3)

> **Soli** (`.soli`) — *A Haskell-like Lazy Graph Language with One-Shot Algebraic Effects*  
> Pure by default. `def` + `using` wires lazy graphs. `:` pulls the trigger. Effects are typed, fine-grained, and handled cleanly.

---

## 1. Design Philosophy

Soli combines **Haskell-inspired purity, laziness, and tail-recursive computation** with **declarative dependency graphs (`def` + `using` + `entry`)** and **one-shot algebraic effects (`effect` / `perform` / `handle` / `resume`)**:

1. **Pure by default, zero imperative loops**: There is no `var`, `while`, `break`, or `continue`. Iteration is expressed through **tail-call optimized (TCO)** recursion, higher-order folds, and `using new` lazy streams.
2. **Explicit sharing vs. global memoization**: Zero-argument `def`s and `using` slots are call-by-need lazy singletons with automatic cycle detection. Parameterized pure `def(args)` are lazy and GC-able by default; prefix with `memo def` to opt into global DP memoization (`memo def fib(n)`).
3. **Fine-grained typed effects & algebraic handlers**: Effects are never lumped into one vague flag. Host capabilities (`IO`, `FS`, `Env`, `Clock`, `Sys`), node state (`State`), encapsulated local mutability (`ST`, dischargeable back to pure via `run_st`), and user-defined algebraic effects (`effect Fail`, `effect Yield`, `effect Log`, ...) are explicitly declared, statically subset-checked, and discharged via `handle ... with` or wired at `entry`.

---

## 2. Lexical Structure & Keywords

### Keywords
`def` · `memo` · `effect` · `using` · `new` · `fn` · `state` · `let` · `if` · `else` · `return` · `perform` · `handle` · `with` · `run_st` · `entry` · `import`

### Reserved Literals & Special Identifiers
- **Literals**: `true` · `false` · `nil`
- **`self`**: Resolves to the enclosing `NodeInstance` inside any `def` (unless shadowed).
- **`resume`**: Bound automatically inside `handle ... with` operation arms as a **one-shot continuation**.

### Numeric & String Literals
- **Integers**: Decimal (`42`, `1_000_000`), hex (`0xFF`, `0xcbf29ce484222325` full 64-bit bit-pattern), binary (`0b1010_0101`), octal (`0o755`).
- **Floats**: Decimal (`3.14`) and scientific notation (`1e5`, `2.5e-3`).
- **Strings**: UTF-8 double-quoted strings with interpolation (`"x={expr}"`) and escapes `\n`, `\t`, `\r`, `\\`, `\"`, `\{`, `\}`, `\0`, `\u{XXXX}`.

### The Unambiguous `:` Rule
The colon `:` triggers or accesses a node:

| Syntax | Meaning |
| :--- | :--- |
| `x` | Node reference / blueprint itself (unforced, first-class value) |
| `x:` | Trigger `x`'s default behavior `fn :` with 0 arguments |
| `x:(a, b)` | Trigger `x`'s default behavior `fn :` with arguments `(a, b)` |
| `x:m(a, b)` | Invoke `fn` method `m` (or instantiate nested `def` `m` unforced) |
| `io:print("hi"):` | Left-associative chaining |

---

## 3. Data Types

All standard values in Soli are **immutable**:

- **Primitives**: `Int` (64-bit signed), `Float` (IEEE-754 64-bit), `Bool`, `Str` (UTF-8, rune-indexed), `Bytes` (raw immutable byte sequence, zero-copy `:slice`), `Nil`
- **Collections**: `List`, `Tuple`, `Record` (`#{ k = v }`, immutable update `r#{ k = v2 }`)
- **First-class Nodes & Continuations**: `NodeInstance`, `DefRef`, one-shot `Resume`
- **Encapsulated Effect Handles**:
  - `ST` handles (only constructible under `ST` effect; **cannot escape `run_st`**): `STRef` (`st:ref(v):`), `ByteBuf` (`st:bytes(cap):`), `MutList` (`st:list(cap):`, `st:list_filled(n, v):`)
  - `FS` streaming handle: `FileHandle` (`fs:open_read(path):` returning `Result` record)

---

## 4. `def`, `memo`, `using`, and Tail-Call Optimization

### 4.1 Node Definitions
```soli
// Pure def (default: effect set = {}, parameterized calls are NOT globally cached)
def gcd(a, b) {
    fn : {
        if b == 0 { return a }
        gcd(b, a % b):
    }
}

// Explicitly globally memoized pure DP node
memo def fib(n)(
    using fib(n - 1) -> a;
    using fib(n - 2) -> b;
) {
    fn : {
        if n <= 0 { return 0 }
        if n == 1 { return 1 }
        a: + b:
    }
}

// Typed effectful def
effect[IO, FS, Env, Sys] def main(
    using io;
    using fs;
    using env;
    using sys;
) { ... }
```

### 4.2 Lazy `using` & Sharing Semantics
- **0-arg pure `def` & `using` slots**: Evaluated lazily on first `:`, latched in scope (or globally for 0-arg pure `def`), with automatic `CycleError` detection.
- **Parameterized pure `def(args)`**: Evaluated lazily on `:`, GC-able when unreferenced (zero unbounded cache growth on streams).
- **`memo def(args)`**: Globally memoized by `(Def, value_hash(args))` for $O(n)$ DP graphs. Rejected on effectful `def`s.
- **`using new expr -> x`**: Fresh local lazy slot cached only within the enclosing node instance.
- **Native TCO**: Self tail-calls reuse the active frame in-place (zero stack/heap growth); mutual and `def:` tail-calls execute via an $O(1)$-stack trampoline.

---

## 5. Typed Effect System & One-Shot Algebraic Effects

### 5.1 Built-in Effect Types
| Effect Type | Capability / Purpose | Dischargeable to Pure? |
| :--- | :--- | :--- |
| `IO` | `stdin`/`stdout`/`stderr` (`io`) | No (wired at `entry`) |
| `FS` | Filesystem reads/writes/handles (`fs`) | No (wired at `entry`) |
| `Env` | Environment variables & CLI args (`env`) | No (wired at `entry`) |
| `Clock` | Wall-clock timestamps (`clock`) | No (wired at `entry`) |
| `Sys` | Process exit (`sys`) | No (wired at `entry`) |
| `State` | Private node `state` slots | Via isolated `entry` or algebraic state |
| `ST` | Encapsulated local mutability (`st:ref`, `st:bytes`, `st:list`) | **Yes — via `run_st { ... }` with escape check!** |

### 5.2 User-Defined Algebraic Effects
```soli
effect Fail {
    fn fail(msg)
}

effect Yield {
    fn emit(item)
}
```

### 5.3 Performing & Handling Effects
```soli
effect[Fail] def parse_port(s) {
    fn : {
        let r = parse_int:(s)
        if r.tag == "err" {
            perform Fail:fail("invalid integer")
        }
        let n = r.value
        if n < 0 || n > 65535 {
            perform Fail:fail("port out of range")
        }
        n
    }
}

// Pure def: Fail is discharged completely by `handle`!
def safe_port(s) {
    fn : {
        handle {
            #{ tag = "ok", value = parse_port(s): }
        } with {
            Fail:fail(msg) -> #{ tag = "err", error = msg }
        }
    }
}
```

### 5.4 Static Effect Rules
1. **Subset containment**: If `A` uses or invokes `B`, every effect in `Effects(B)` must be active in `A` (declared on `A` or discharged by an enclosing `handle` / `run_st`).
2. **Operation checking**: `perform E:op(args...)` checks that `E` is declared, `op` exists with matching arity, and `E` is active.
3. **Exhaustive handling**: A `handle { body } with { ... }` that handles effect `E` must cover every operation of `E`. Inside `body`, `E` is added to active effects; handler arms and the optional `return(v) -> expr` clause execute in the **outer** effect set (deep handler semantics).
4. **One-shot + Tail-Resumptive Fast Path**:
   - Calling `resume` at most once is enforced at runtime (second call raises an error).
   - Abort arms (no `resume`) and tail-resumptive arms (`resume(val)` in tail position) execute directly on the call stack with **zero goroutine/continuation overhead**.
   - General one-shot arms (non-tail `resume` or first-class `resume`) execute via a cleanly-cancelled delimited fiber with deterministic cleanup.
5. **`run_st { body }`**:
   - Discharges `ST` locally inside `body` so pure `def`s can use local `STRef` / `ByteBuf` / `MutList` (like Haskell `runST`) and freeze results to immutable `Bytes` / `List` / `Record`.
   - Runtime recursively rejects any escaping `ST` or `FS` handle in `run_st`'s return value.
6. **`entry` Validation**:
   - User-defined algebraic effects must be handled before reaching `entry`; only host effects (`IO`, `FS`, `Env`, `Clock`, `Sys`, `State`, `ST`) may remain unhandled at `entry`.

---

## 6. Formal Grammar (EBNF)

```ebnf
program     := (import_decl | effect_decl | def_decl | entry_decl)*
import_decl := "import" STRING
effect_decl := "effect" IDENT ("{" op_decl* "}")?
op_decl     := "fn" IDENT "(" (IDENT ("," IDENT)*)? ")" ";"?
def_decl    := ("memo" | "effect" "[" IDENT ("," IDENT)* "]")?
               "def" IDENT params? using_hdr? "{" member* "}"
params      := "(" (IDENT ("," IDENT)*)? ")"
using_hdr   := "(" using_item* ")"
using_item  := "using" "new"? expr ("->" pattern)? ";"?
pattern     := IDENT | "(" IDENT ("," IDENT)* ")"
member      := def_decl | fn_decl | state_decl
state_decl  := "state" IDENT "=" expr ";"?          /* requires State effect */
fn_decl     := "fn" (IDENT | ":") params? "{" stmt* "}"
stmt        := "let" IDENT "=" expr
             | "if" expr block ("else" (block | if_expr))?
             | "return" expr?
             | IDENT "=" expr                       /* state mutation only, requires State */
             | expr
expr        := pipe_expr
             | "perform" IDENT ":" IDENT "(" expr_list? ")"
             | "handle" block "with" "{" handle_arm* return_arm? "}"
             | "run_st" block
handle_arm  := IDENT ":" IDENT "(" (IDENT ("," IDENT)*)? ")" "->" (block | expr) ";"?
return_arm  := "return" "(" IDENT ")" "->" (block | expr) ";"?
entry_decl  := "entry" IDENT? IDENT ("(" (IDENT "=" expr ","?)* ")")? ":"
```
