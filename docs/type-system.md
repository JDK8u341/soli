# Zero-annotation type inference

[简体中文](type-system.zh-CN.md) · [Specification](../SPEC.md) · [Library](library.md) · [Validation](verification.md)

## What strict mode checks

Run `soli types examples/types.soli` for a report, `soli check --types FILE` to validate or `soli run --types FILE` to check before execution. Both strict commands use the same analysis. Type expressions in this document are diagnostic notation only. Source code needs no annotations, generics syntax, casts or additional keywords.

Loading resolves imports. Structural checking precedes inference. The solver starts with **every root entry**, follows the demanded outputs and slots, and checks the possible host continuations. A separate pass describes open definitions, including unused ones. The analysis reads source files and never runs the program, performs a described write or calls a host callback at runtime.

Selected lines from [the example](../examples/types.soli) are shown below.

```text
instance offset(Int).apply(Int) → Int
instance offset(Str).apply(Str) → Str
instance parse_count(Str) → (False, Str) | (True, Int)
instance twice(Def<wrap>, Int) → List<List<Int>>
entry prod : Node<host.write_stdout(Str, Node<host.done(Nil)>)>
```

* `template` describes symbolic parameters and obligations such as `Add(a, b)`, `HasField(p, x)` and `Output(f(x))`. These lines omit path conditions. They describe open code and do not certify that every unused template has a satisfying substitution.
* `instance` reports a demanded output with concrete abstract inputs. The checker re-analyzes the original declaration under its parent and inputs. A constructed node's unrequested output remains lazy. An entryless library therefore offers less evidence than a program that actually uses it.
* `entry` reports the value before Dialogue runs. Continuations are checked separately. Literal tags, long symbolic terms and deep or wide shapes may be abbreviated for display. `…` and `…#n` are rendering limits only.

After strict checking, `run --types` gives the [interpreter](runtime.md) a hint about definitions observed with numeric arguments. Execution still checks live value tags. These hints leave inference, union types and runtime errors unchanged.

## Type vocabulary

| Type | Meaning |
|---|---|
| `Int`, `Float`, `Bool`, `Str`, `Nil`, `Bytes`, `IArray` | Runtime value families. True and False can refine Bool. |
| `Never` | No known normal result. The initial lower bound of a recursive equation and the output of panic. |
| `A \| B` | Either result. Each feasible alternative must support the next operation. |
| `List<T>` | Element type T. An empty list begins at `List<Never>`. Pushing a value joins its type with T. |
| `(T, U)` | Tuple with two positions. A constant index selects a position. A dynamic index joins possible positions. |
| `Def<F>` | Callable blueprint, including its lexical parent. |
| `Node<F(T)>` | Constructed instance with bound input T. Its output is a distinct equation. |

There is **no Any fallback**. A missing contract, unsupported operation, unresolved concrete requirement or exceeded inference budget fails checking. The native contract word `Value` means a particular primitive accepts every input, as `type_of` does. It never becomes a result type. For example, `id(v):` preserves v's actual type. A symbolic type cannot be created during closed inference.

`+` admits two strings or two numeric inputs. Numeric operations promote mixed inputs to Float. Integer division returns Int. Bitwise operators and remainder require Int. Ordered comparisons check feasible pairs, including components of lists and tuples. Repeated uses of the same identifier in a binary operation can refer to the same alternative. Predicates, guards, negation, Boolean operators, `assert` and filtering callbacks require Bool. A node yielding Bool still needs a colon.

This program is deliberately rejected.

```soli
def choose(x) { x > 0 ? 42 : "negative" }
entry choose(1): + 1
```

The conditional is valid. The error occurs at `+` because `Int | Str` includes Str. The solver does not evaluate `x > 0` at compile time. Test `type_of(v): == "Int"` before arithmetic or handle both branches explicitly.

## Calls and higher-order definitions

Bind positional and named arguments, then fill defaults in the environment of earlier parameters. Copy-update replaces named parameter types. A field request checks each receiver. Construction, field lookup and requesting an output are different operations. A definition with no final expression has no output, even when it has fields. An output of Nil is a valid output. `x |> f(a)` invokes `f(x, a):` and requests exactly one layer.

```soli
def twice(f, x) { f(f(x):): }
def wrap(x) { [x] }
def offset(k) {
    def apply(x) { x + k }
    apply
}

entry (twice(wrap, 7):, twice(offset("!"):, "hi"):)
```

For `twice`, solve `f(X): → Y` and `f(Y): → Z` independently. The first call to `wrap` takes Int. Its next call takes `List<Int>`. The entry has type `(List<List<Int>>, Str)`. Substituting `int.is_even` for `wrap` fails the second application because the first result is Bool. A union of callbacks must work for every alternative. Escaping nested blueprints retain the lexical parent's input types and branch facts. A closure over an Int and one over a Str have distinct identities.

`map` checks one callback application per abstract element type. `flat_map` requires a list output. `filter` and `partition` require Bool, and `sort_by` requires comparable keys. For `fold`, start at `A₀ = init` and iterate `Aᵢ₊₁ = Aᵢ | step(Aᵢ, element):` until stable. This includes the empty input case. `fold_right` reverses callback argument order. `compose` applies the last blueprint first, then each preceding blueprint to the previous output. An outputless record constructor cannot serve directly as an output-producing callback.

## Recursion and regular data

```soli
def run(f, n) { f(n): }
def loop(n) { n == 0 ? 0 : run(loop, n - 1): }
entry run(loop, 4):
```

1. An equation is indexed by declaration identity, captured parent, bound argument types, requested member and relevant branch facts. Slots and outputs have separate equations. This cache belongs to the checker and has no connection to runtime result sharing.
2. Install Never before visiting a new body. A back edge reads the current approximation. The integer base of `loop` reaches `run` through a callback. Revisit the reachable graph until no equation grows. This also handles mutual recursion and dependencies that appear in later passes.
3. Recheck consumers after growth. If a later path adds Str to a previously numeric result, the numeric consumer must fail. Pure recursion without a productive base can remain Never. This makes no claim about termination.
4. A lazy stream can reference the same interned node type through its tail. Recursive data built with lists, tuples and nested commands may instead need a finite graph of product equations. The solver groups sufficiently deep products by construction site, caller context, shallow shape and discriminator. Each field joins **all** incoming alternatives. A field can refer back to its own product. Growing fields force another pass. The shallow shape selects the equation only.
5. The solver may widen Boolean flags to Bool and integer literals to Int. It joins compatible data records and tuples fieldwise while retaining distinct leading Boolean and known integer tags. This controls state explosion but may lose correlations. Unbounded changes such as recursively calling `f([x])` from `f(x)` can still exceed the budget and produce an error.

## Flow-sensitive checking

```soli
def parse(s) {
    using parse_int(s): -> r
    is(r, result.ok): ? (true, r.value) : (false, r.error)
}
def plus_one(s) {
    using parse(s): -> (ok, value)
    ok ? value + 1 : 0
}
entry ["3", "bad"] |> map(plus_one)
```

The two possible outputs are `(True, Int)` and `(False, Str)`. The shared destructuring gives `value` type Int on the true arm. Without the guard, addition is rejected.

* Facts follow ternary arms, short-circuit operands, guarded targets, stable field paths, selected repeated pure calls and simple single-parameter predicate definitions. A repeated call must have the same recognizable expression and arguments. A check on `parse_int(a):` cannot justify `parse_int(b):.value`.
* `is_nil`, constructor identity, comparisons of `type_of` to literal names, tuple length and known first-position integer tags can narrow alternatives. Constructor checks resolve the actual declaration. Shadowing a predicate does not grant the original predicate's authority.
* A delayed slot can be safe only where it is demanded. The checker distinguishes reads made under different facts. When `flag && !ok` has failed, a later true test of `flag` can establish `ok`.
* Standard Result and Option observers require a member of the corresponding constructor family. Guard before selecting `.value` or `.error`. Use `result.unwrap` for a deliberate fail-fast invariant and `result.unwrap_or` for an explicit fallback.

## Boundaries and diagnostics

The [native contracts](../internal/infer/native.go) specify inputs, arities and dependent results. Ordinary Soli library definitions are analyzed as source. [Dialogue analysis](../internal/infer/dialogue.go) supplies each continuation an abstract input such as `List<Str>` for `host.args` or a Result of Bytes for `host.read_file`. A visited set closes command cycles. Only canonical host constructors start effects.

A diagnostic includes the source position, lexical definition and incompatible operation or missing member. Loaded library definitions retain their source path. A short caller trace is included when available. The [solver](../internal/infer/infer.go) currently bounds a run to 128 passes, 120,000 interned types, structural depth 48, 512 union alternatives, expression depth 1,024, 18 million expression visits, guard depth 512, 64 fold iterations and 16,384 distinct command shapes per entry and pass.

Strict mode is opt-in. This is a bounded whole-program analysis, with no general inference of higher-rank polymorphism, standalone proof of unused templates or guarantee of a principal type. It does not generally prove ranges, index parity, dictionary membership, guard uniqueness, progress or data validity. For instance, a flat list alternating keys and values loses their positional relationship. Use a pair representation or an explicit key discriminator. Conservative rejection of a safe program is possible. Passing a check cannot rule out value errors, nontermination, I/O failure or an explicit panic.
