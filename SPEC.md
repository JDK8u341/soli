# Soli Language Specification (v0.4-pure)

Soli is a pure lazy graph language with Dialogue I/O. The **four keywords** are `import`, `def`, `using`, and `entry`. The literals `true`, `false`, and `nil` are reserved. (`memo`, `fn`, `new`, `if`, and `else` are ordinary identifiers.)

## 1. Nodes, outputs and scope

A `def` declares a node. A node body may contain lazy `using` bindings, nested `def` declarations, and at most one trailing expression. A data constructor may omit its body.

```soli
def A(x) {
    x + 1
}

def B(x) {
    A(x)
}

def C(x) {
    A(x):
}
```

- **Trailing expression = anonymous lazy `using`**: The final expression in any `def` body is evaluated lazily on demand when triggered with `:`. Constructing `A(1)` does not evaluate `x + 1`.
- **Strict value preservation**: Triggering a node with `:` returns the exact value produced by its trailing expression and **never** auto-triggers a returned `Node` or `Def` blueprint:
  - `B(1):` returns the `A(1)` node itself.
  - `B(1)::` triggers `B(1)` to get `A(1)`, then triggers `A(1)` to produce `2`.
  - `C(1):` evaluates `A(1):` directly and returns `2`.
- A `def` with no trailing expression (e.g. a data constructor `def Point(x, y)` or a module `def math { ... }`) has no default `:` output.

### Grammar of a body

```ebnf
defDecl      = "def" IDENT [ "(" paramList ")" ] [ "(" usingList ")" ] [ body ]
body         = "{" { usingBinding | defDecl } [ expression ] "}"
```

- Local `using` and `def` declarations may appear in any order before the optional trailing expression.
- Same-level collisions between parameters, `using` targets, and nested `def` names are rejected statically; inner nested `def` scopes may lexically shadow outer names.
- Multiple sequential expressions or declarations after the trailing expression are invalid. Legacy `: { ... }` blocks are not supported.
- The special receiver `self` denotes the current `def` node unless shadowed. A nested definition can escape as a blueprint and retain its lexical environment.
- Default parameter expressions may reference outer lexical scopes or earlier parameters only; they cannot reference `self`, their own/later parameters, own `using` slots, or own nested `def`s.
- Right-associative ternary `cond ? expr : expr` is the sole conditional expression (evaluating only the chosen branch); multi-way chains, newlines before `?` / `:` (uniformly in both ternary expressions and `using` conditional targets), and parenthesized nesting are supported directly:
  ```soli
  score >= 90 ? "A" :
  score >= 80 ? "B" :
  score >= 70 ? "C" :
  score >= 60 ? "D" :
                "F"
  ```
- Short-circuit logical operators `a && b` and `a || b` evaluate `b` only when needed based on truthiness (only `false` and `nil` are falsy) and always produce a normalized `Bool` (`true` or `false`), regardless of operand types.
- **Exact colon disambiguation (no whitespace/operand guessing)**: Inside the `then` branch of `? :`, `:` followed on the same line by `-` is the only grammatical overlap between postfix `expr:` (followed by binary `-`) and ternary delimiter `:` (followed by unary `-`). Whenever both parses are syntactically valid (e.g. `c?x:-F:-1`, `c?0:-F:-1`, `c ? x : -F: - 1`), the parser rejects the expression as ambiguous and requires explicit parentheses (such as `c ? x : -(F:) - 1` or `c ? (x:) - F : -1`). Unambiguous forms (`c?x:y`, `c ? F: : y`, `p?x:B(1):-1`, `a ? x:\n -F: - 1`) parse uniquely regardless of spacing.
- `=` is used in parameter defaults, named arguments, and immutable copy-updates. There is no assignment.
- **Zero methods & unified `.` access**: Soli has no method syntax (`x:m(...)`). Every member—parameter field, lazy `using` slot, nested `def`, or module primitive—is accessed with `.` (`rect.scale(2):`, `option.some(42)`, `list.len(xs):`, `bytes.slice(b, 0, 4):`). Postfix `:` is strictly 0-arg `__getvalue__` on a `Node` or `Def` blueprint (applying `:` to primitive values such as `Int`, `Str`, `List`, `Bytes`, `Tuple`, `Bool`, or `Nil` is an error) and may be chained (`B(1)::`).

### Binding and evaluation

- `using expr -> target` wires a lazy dependency. It can appear in a definition header or body. The target is mandatory. The expression is evaluated on demand (call-by-need) and the slot shares its result.
- **Same-name `using` lexical binding**: When a `using` rule binds a target name `X` and its right-hand side is directly the identifier `X` (`using X -> X`), a direct call `X(...)` (`using X(a) -> X`), or a direct `:` trigger of either (`using X: -> X`, `using X(a): -> X`), resolving that direct source identifier or call target skips the `using` slot `X` currently being defined on this node and continues normal lexical scope lookup (enclosing lexical scopes, nested/top-level `def`s, built-ins). Only that direct source identifier or call target skips the slot; arguments inside `X(...)` and larger expressions (such as `using S(S) -> S`, `using 1 + x -> x`, or `using true && x -> x`) resolve `X` against the current node's slot as usual (raising `CycleError` when cyclic).
- **Exclusive Hit Checker for guarded targets**: Guarded targets support `using a -> cond ? b`, `using a -> cond ? b : c` (including newlines before `?` and `:`), and multiple guarded rules for the same slot. Duplicate unconditional rules targeting the same slot are rejected statically. At runtime, when a slot is demanded, all candidate guards for that slot are evaluated with order-independent error priority:
  - `>= 2` matching guards: raises an ambiguous multi-branch runtime error (takes priority over errors in other guards of the same slot).
  - Else any guard evaluation error: propagates that error.
  - Else `0` matching guards: raises an uncreated-target runtime error.
  - Else `1` matching guard: lazily evaluates only that single matched rule (order-independent).
- Cyclic lazy slots (including alias cycles `using b -> a; using a -> b`) and cyclic `:` re-entry on both user-defined and built-in nodes raise `CycleError` when demanded; unreferenced cycles remain lazy.
- **Strict left-to-right WHNF evaluation**: Strict expressions—binary operators (`+`, `-`, `*`, `/`, `%`, `&`, `|`, `^`, `<<`, `>>`, `>>>`, `==`, `!=`, `<`, `<=`, `>`, `>=`), user/built-in calls (callee first, then positional arguments, then named arguments), list and tuple literals, string interpolations, and pipe expressions (`left |> callee(rest...)` evaluates `left` first, then `callee`, then remaining arguments)—evaluate their subexpressions strictly from left to right, forcing each operand to weak head normal form before moving to the next operand. Constructing a node, list, or tuple forces parameter fields/elements to weak head normal form; passing `Fib(40)` as a field does not trigger `Fib(40):`. Short-circuit operators (`&&`, `||`, ternary `? :`), local `using` bindings, and the Hit Checker's order-independent guard error priority preserve their lazy/short-circuit semantics. A bare parameterized definition such as `using Fib -> f` passes a blueprint without instantiation.
- Nodes are immutable structural values. Equality compares the definition, lexical parent and fields, including numeric equality such as `1 == 1.0`. Top-level zero-argument nodes are lazy singletons.
- Triggering `g:` on a retained user or built-in node shares its output on that node. Separate calls may reuse completed pure results. Programs cannot rely on this optimization. Reuse must preserve lexical scope, exact observable values (including numeric type and signed zero), laziness and cycle detection.
- Direct tail calls can reuse private transient execution storage. Nodes retained by the graph preserve their original parameter fields.
- All I/O is described by data. The host trampoline recognizes only the canonical `std/host` command constructors returned by `entry` and resumes their continuations. Each encounter executes the command, even when the same command value is returned again.

## 2. Expressions

| Syntax | Meaning |
|---|---|
| `F` | Blueprint or zero-argument reference |
| `F(a, b)` | Construct a node with positional arguments |
| `F(b = 2)` | Construct a node using named arguments and defaults |
| `node:` | Evaluate 0-arg `__getvalue__` output (preserves exact returned value; rejects primitives) |
| `node::` | Chained `:` trigger (e.g. `B(1):` returns `A(1)`, `B(1)::` evaluates `A(1):`) |
| `F(a, b):` | Construct a node and evaluate its output |
| `m.child` | Access a parameter field, lazy slot, or nested `def` |
| `m.child(x)` | Construct a nested node |
| `m.child(x):` | Construct and evaluate a nested node |
| `p(field = val)` | Make an immutable copy with a replaced field |
| `is(x, Def):` | Test constructor identity, e.g. `is(r, result.ok):` |
| `x \|> f` | Evaluate `f(x):` |
| `x \|> f(a, b)` | Evaluate `f(x, a, b):` |
| `x \|> m.child(a)` | Evaluate `m.child(x, a):` |

## 3. Persistent Value Types & Built-in Def Modules

All runtime values are strictly immutable:
- **Primitives**: `Int` (64-bit), `Float` (64-bit), `Bool`, `Str` (UTF-8), `Nil`
- **`Bytes`** (`bytes.*`): Immutable Rope of bytes (`bytes.empty:`, `bytes.from_str`, `bytes.from_list`, `bytes.repeat`, `bytes.concat`, `bytes.len`, `bytes.is_empty`, `bytes.get`, `bytes.slice`, `bytes.index_of`, `bytes.index_of_bytes`, `bytes.index_of_any`, `bytes.push_byte`, `bytes.starts_with`, `bytes.ends_with`, `bytes.to_str`, `bytes.to_list`).
- **`List`** (`list.*`): Persistent 16-way Bit-Partitioned Vector Trie (`list.len`, `list.is_empty`, `list.head`, `list.tail`, `list.uncons`, `list.last`, `list.init`, `list.pop`, `list.get`, `list.get_or`, `list.set`, `list.push`, `list.prepend`, `list.slice`, `list.concat`, `list.reverse`, `list.contains`, `list.index_of`, `list.take`, `list.drop`, `list.join`, `list.zip`, `list.enumerate`, `list.distinct`, `list.filled`, plus stdlib algorithms `list.qsort`, `list.unique`, `list.flatten`, `list.intersperse`, `list.range_step`, `list.zip_index`, `list.frequencies`).
- **`Str`** (`str.*`): Immutable UTF-8 strings (`str.len`, `str.byte_len`, `str.is_empty`, `str.upper`, `str.lower`, `str.trim`, `str.trim_prefix`, `str.trim_suffix`, `str.contains`, `str.starts_with`, `str.ends_with`, `str.split`, `str.replace`, `str.slice`, `str.chars`, `str.index_of`, `str.repeat`, plus stdlib `str.join`, `str.lines`, `str.words`, `str.is_blank`, `str.pad_left`, `str.pad_right`, `str.reverse`, `str.capitalize`).
- **`Tuple`** (`tuple.*`): `tuple.len`, `tuple.get`, `tuple.first`, `tuple.second`, `tuple.to_list`.
- **`Float` / `Int`** (`float.*`, `int.*`): `float.is_nan`, `float.is_inf`, `float.abs`, `float.neg`, `float.sign`, `float.floor`, `float.ceil`, `float.round`, `float.sqrt`, `float.pow`, `float.clamp`, `float.min`, `float.max`; `int.is_even`, `int.is_odd`, `int.abs`, `int.neg`, `int.sign`, `int.pow`, `int.clamp`, `int.min`, `int.max`.
- **Universal built-in defs**: `is`, `is_nil`, `type_of`, `len`, `concat`, `to_str`, `to_int`, `to_float`, `to_bool`, `parse_int`, `parse_float`, `range`, `repeat`, `map`, `filter`, `flat_map`, `fold`, `fold_right`, `partition`, `zip`, `zip_with`, `any`, `all`, `find`, `count`, `take`, `drop`, `take_while`, `drop_while`, `reverse`, `sort_by`, `group_by`, `chunk`, `sum`, `product`, `abs`, `min`, `max`, `clamp`, `pow`, `sqrt`, `floor`, `ceil`, `round`, `id`, `const`, `compose`, `assert`, `panic`.
- **`Node`**: Unified `def` data records, ADTs, lazy graph nodes, and modules.
- Dynamic runtime string-keyed tables live in the pure standard library (`std/dict.soli`).

---

## 4. Dialogue Host Protocol (`std/host.soli` & `std/io.soli`)

Built-in `host` command constructors:
- `host.done(value = nil)` / `host.exit(code)`
- `host.args(then)` / `host.env_get(key, then)`
- `host.clock_ms(then)` / `host.clock_sec(then)` / `host.clock_iso(then)`
- `host.read_stdin(n, then)` / `host.write_stdout(data, then)` / `host.write_stderr(data, then)` / `host.flush(then)`
- `host.open_read(path, then)` / `host.read_fd(fd, n, then)` / `host.close_fd(fd, then)`
- `host.read_file(path, then)` / `host.write_file(path, data, then)` / `host.file_exists(path, then)`

Open file descriptors allocated by `host.open_read` are closed deterministically by `host.close_fd` and automatically cleaned up when `RunEntry` exits.
