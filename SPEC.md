# Soli language specification · 0.4-pure

[简体中文](SPEC.zh-CN.md) · [Start here](README.md) · [Static rules](docs/type-system.md) · [Library and Dialogue](docs/library.md)

## 1. Files and declarations

A source file uses UTF-8. Identifiers start with an underscore or a Unicode letter and may also contain digits after the first character. The four keywords are `import`, `def`, `using` and `entry`. The reserved literals are `true`, `false` and `nil`. Line comments start with `//`. Block comments use `/* … */`.

The following outline omits separators, expression precedence and the parser's newline rules. A parameter list starts on the definition name's line. A header beginning with `(using` can also start on the following line.

```ebnf
program  = { import | def | entry }
import   = "import" STRING
entry    = "entry" [ IDENT ] expr
def      = "def" IDENT [ "(" [ params ] ")" ] [ "(" using { using } ")" ] [ body ]
params   = param { "," param }
param    = IDENT [ "=" expr ]
body     = "{" { using | def } [ expr ] "}"
using    = "using" expr "->" target
target   = pattern | expr "?" target [ ":" target ]
pattern  = IDENT | "(" IDENT { "," IDENT } ")"
```

Imports resolve relative to the importing file, unless absolute. Each cleaned file path contributes definitions once. Cycles are errors. Only entries in the root file are active. The default entry name is `default`. With no explicit selection, the first `prod` or `default` in source order wins, falling back to the first entry. A library may contain no entries. Execution requires one.

## 2. Construction, scope and output

```soli
def A(x) { x + 1 }
def B(x) { A(x) }
def C(x) { A(x): }
def Point(x, y = x) {
    using x + y -> sum
    def scale(k) { Point(x * k, y * k) }
    sum
}

entry (B(1)::, C(1):, Point(3).scale(2)::)
```

The entry produces `(2, 2, 12)`. A pure result is available to the embedding runtime. Explicit host commands produce terminal output.

* A parameterized `def` denotes a blueprint. `F(a, b)` constructs a node. Named arguments and defaults are supported. A default may reference outer names and earlier parameters. It cannot depend on itself, later parameters, the new receiver, its slots or its nested definitions.
* `p(y = 4)` creates a copy with a new constructor field. `=` also introduces defaults and named arguments. There is no assignment. Parameter, slot and nested definition names cannot collide at one level. An inner scope can shadow an outer name. `self` denotes the current node unless shadowed.
* `.` selects fields, lazy slots and nested definitions, including module primitives. A nested blueprint retains its lexical parent after escaping. Use `p.scale(2):`. There is no method dispatch.
* A body contains declarations followed by at most one expression. Its final expression acts as an anonymous lazy output. `B(1):` returns an `A` node, `B(1)::` triggers both outputs, and `C(1):` returns `2`. A definition with no trailing expression has no output. An extra expression, a declaration after the output, or the old `: { … }` form is invalid.
* Postfix `:` requests one output from a node or from a blueprint callable with no supplied arguments. Triggering a primitive, a collection or an outputless node is an error. A parameterless module supports direct field selection such as `result.ok`. Top-level parameterless nodes are shared on demand.

## 3. Lazy bindings

```soli
def label(n) {
    using "negative" -> n < 0 ? text
    using "zero" -> n == 0 ? text
    using "positive" -> n > 0 ? text
    text
}
entry label(-1):
```

`using source -> x` creates a shared, delayed slot. `using pair -> (a, b)` destructures a tuple of the same arity. A conditional target may have one arm, both arms or nested targets. The source may itself be a complete conditional. A target name is required. Duplicate unconditional bindings are rejected during structural checking.

When a slot is demanded, all candidate guards for it are tested. Two or more matches raise an ambiguity error, including when another guard fails. Otherwise a guard error propagates. Zero matches raise an uncreated-target error. With exactly one match only that source is evaluated. Declaration order cannot break a tie.

A direct same-name source skips its own slot in `using X -> X`, `using X: -> X`, `using X(a) -> X` and `using X(a): -> X`. Lookup continues in the enclosing scope. This exception applies only to that direct source or callee. The argument in `using X(X) -> X` still sees the current slot. Demanded alias cycles and re-entry into a running output raise `CycleError`. A slot that is never requested stays lazy.

## 4. Expressions and values

Integers are signed 64-bit values. Decimal, `0x`, `0b` and `0o` forms are available. `Float` uses 64-bit floating point. Strings use double quotes and interpolate expressions with `{expr}`. Escapes include `\n`, `\r`, `\t`, `\0`, `\\`, `\"`, `\{`, `\}` and `\u{1F600}`. Write lists as `[x, y]`, tuples as `(x, y)` and a singleton tuple as `(x,)`. `Bytes` holds raw bytes and `IArray` holds integers. Values are immutable.

Precedence increases down the following list. The penultimate row contains prefix operators. The final row contains member access, calls and triggers.

```text
? :
|>
||
&&
|
^
&
== !=
< <= > >=
<< >> >>>
+ -
* / %
! ~ -
. () :
```

* `x |> f` evaluates `f(x):`. `x |> m.f(a)` evaluates `m.f(x, a):`. Pipelines associate to the left. A pipeline evaluates its left side before the callee and remaining arguments.
* Calls evaluate the callee, positional arguments and named arguments in order. Strict operators, collection literals and interpolation evaluate operands left to right to weak head normal form. A constructed node is already a value. Supplying `A(1)` as an argument never requests `A(1):`.
* `cond ? a : b` associates right and requests one arm. `&&` and `||` short-circuit and return Bool. In ordinary execution only `false` and `nil` are falsy. Strict inference requires Bool for predicates, including guards and `!`. Use `to_bool(x):` for explicit truthiness.
* A newline may precede `?` or the delimiter `:`. When postfix `:` before subtraction and a delimiter before unary minus both yield valid parses on the same line, the parser rejects the ambiguity. Write `c ? (x:) - F : -1` or `c ? x : -(F:) - 1` to make the choice explicit. Spacing alone cannot resolve `c?x:-F:-1`.
* Integer division returns an integer. Mixed numeric arithmetic promotes to Float. `+` also concatenates two strings. `>>>` shifts in zeros. Equality of nodes considers declaration identity, lexical parent and fields. Numeric equality includes `1 == 1.0`. `is(x, F):` tests constructor identity. Type checking rejects incompatible comparisons such as a node against a number.

<a id="sharing"></a>
## 5. Result sharing and effects

A retained node shares its completed output. Tail calls may recycle private frames while visible nodes retain their original fields. Repeated eligible calls may reuse successful scalar results. The runtime starts with one recent result per definition and promotes re-entered definitions to a runtime-wide FIFO cache of 4,096 entries. A tail jump consumes no extra entry. Keys include definition identity, lexical parent and at most 64 bytes of tagged arguments. A flat top-level scalar record can qualify. Complex graphs and NaN are excluded. Signed zero and numeric kinds are preserved. Cached string results are limited to 64 bytes. Eviction permits recomputation.

`--stats` reports automatic cache hits, misses and evictions. An eligible lookup may miss even when its result cannot be stored. Aggregate memo counters include singleton lookups.

An entry returning a canonical `host` command starts Dialogue. The host performs one effect and resumes the supplied continuation until it reaches a final value or exits. Each occurrence of a command executes. Reusing a node never caches the effect. An identically named user module has no host privileges. See the [command contracts](docs/library.md#dialogue) for continuation arguments and cleanup.

## 6. Static checking

`check` checks structure and scope rules. `types`, `check --types` and `run --types` additionally apply [bounded type inference](docs/type-system.md) to all root entries before execution. No type syntax is required. Bounds, zero division, guard multiplicity, demanded cycles, termination and host failures remain runtime concerns.

## 7. Current implementation limits

The interpreter permits up to 131,072 concurrent VM frames, 4,194,304 register slots and 512 levels of host evaluation depth. Exceeding a stack budget raises an evaluation error. A single `range` accepts up to 16,777,216 elements, including in fused execution. These are [implementation limits](docs/runtime.md). Tail calls can reuse frames. There is no general step limit.
