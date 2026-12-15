# Standard library and Dialogue

[简体中文](library.zh-CN.md) · [Specification](../SPEC.md) · [Type inference](type-system.md)

The library is embedded and available without imports. `list.len(xs)` constructs a node. `list.len(xs):` returns an integer. `xs |> list.len` also triggers once. This example reads the first argument and defaults to `"21"`.

```soli
def show(args) {
    using list.get_or(args, 0, "21"): -> raw
    using parse_int(raw): -> r
    is(r, result.ok): ? host.write_stdout("{r.value * 2}\n", host.done()) :
    host.write_stderr("invalid integer\n", host.exit(1))
}
entry host.args(show)
```

Run `soli run --types file.soli -- 9` to print `18`. Invalid integers produce a diagnostic and exit status 1.

## Data and callbacks

* [`result`](../std/result.soli) defines `ok(value)` and `err(error)`. Use `is_ok`, `is_err`, `unwrap_or`, `map`, `map_err` and `and_then`. `result.unwrap(r):` returns the payload or triggers `panic(r.error):`. Prefer explicit success and failure paths for external input.
* [`option`](../std/option.soli) defines `some(value)` and `none` with `is_some`, `is_none`, `unwrap_or`, `map` and `and_then`. Data constructors have no default output. `find(xs, pred):` returns `nil` on a miss.
* `map(xs, f):` requests `f(x):` per element. `fold(xs, seed, step):` calls `step(acc, x):`. `fold_right` uses `step(x, acc):`. Strict filtering requires Bool. `sort_by` requires comparable keys. `group_by` groups by the key's display text.
* Lists use zero-based indexing and half-open slices. `list.get` fails on an invalid index. `list.get_or(xs, i, fallback):` supplies a fallback. `list.uncons(xs):` returns a head/tail pair and fails on an empty list. `dict.get` fails on missing keys. `stream.take(5, stream.nats(0)):` materializes just five elements.
* `str.len` counts Unicode code points. `str.byte_len` counts bytes. Use `Bytes` for binary data. For example `bytes.get_u32_be(b, 0):` reads 32 bits at offset zero in big-endian order. `IArray` is a persistent integer array.

## Global definitions

`range(end)` starts at zero. `range(start, end, step)` excludes the endpoint. The step defaults to 1 and can be negative. A zero step is an error. A direction mismatch yields an empty list. Counts above 16,777,216 fail before allocation.

| Names |
|---|
| `type_of`, `is`, `is_nil`, `to_str`, `to_bool`, `to_int`, `to_float`, `parse_int`, `parse_float`, `assert`, `panic` |
| `id`, `const`, `compose`, `map`, `flat_map`, `filter`, `partition`, `any`, `all`, `find`, `count`, `fold`, `fold_right`, `zip_with`, `group_by`, `sort_by`, `take_while`, `drop_while` |
| `len`, `concat`, `reverse`, `range`, `repeat`, `take`, `drop`, `chunk`, `zip`, `sum`, `product` |
| `abs`, `min`, `max`, `clamp`, `pow`, `sqrt`, `floor`, `ceil`, `round` |

## Module index

The [native contract table](../internal/infer/native.go) lists argument order and result rules. `?` denotes a trailing optional argument and `*` a variadic tail. `iarray.to_bytes` accepts one or three arguments.

| Module | Public operations |
|---|---|
| [`list`](../std/list.soli) | `len`, `is_empty`, `head`, `tail`, `uncons`, `last`, `init`, `pop`, `get`, `get_or`, `set`, `push`, `prepend`, `slice`, `concat`, `reverse`, `distinct`, `contains`, `index_of`, `take`, `drop`, `join`, `zip`, `enumerate`, `filled`, `qsort`, `unique`, `flatten`, `intersperse`, `range_step`, `zip_index`, `frequencies` |
| [`str`](../std/str.soli) | `len`, `byte_len`, `is_empty`, `not_empty`, `upper`, `lower`, `trim`, `trim_prefix`, `trim_suffix`, `contains`, `starts_with`, `ends_with`, `split`, `replace`, `slice`, `chars`, `index_of`, `repeat`, `join`, `lines`, `words`, `is_blank`, `pad_left`, `pad_right`, `reverse`, `capitalize` |
| `tuple` | `len`, `get`, `first`, `second`, `to_list` |
| `bytes` | `empty`, `from_str`, `from_list`, `repeat`, `concat`, `len`, `is_empty`, `get`, `slice`, `index_of`, `index_of_bytes`, `index_of_any`, `index_of_not_any`, `index_of_non_ascii`, `push_byte`, `push_utf8`, `starts_with`, `starts_with_at`, `ends_with`, `to_str`, `to_list`, `is_valid_utf8`, `utf8_count`, `utf8_decode_at`, `xor`, `cmp`, `const_time_eq`, `u{16,32,64}_{be,le}`, `get_u…`, `push_u…` |
| `iarray` | `empty`, `make`, `len`, `get`, `set`, `push`, `pop`, `slice`, `concat`, `from_list`, `to_list`, `from_bytes`, `to_bytes` |
| `bits` | `clz32`, `clz64`, `ctz64`, `popcnt64`, `rotl32`, `rotl64`, `rotr32`, `rotr64`, `bitrev`, `u64_div`, `u64_mod`, `u64_lt`, `u64_lte`, `u64_to_str`, `u64_to_hex`, `parse_u64`, `mul64`, `mul64_hi`, `div128`, `add64_carry`, `sub64_borrow` |
| `int` | `is_even`, `is_odd`, `abs`, `neg`, `sign`, `pow`, `clamp`, `min`, `max`, `bit_not`, `bit_and`, `bit_or`, `bit_xor`, `shl`, `shr`, `ushr`, `add_wrap`, `mul_wrap`, `parse_radix`, `parse_u64_hex`, `to_hex`, `to_hex_upper` |
| `float` | `is_nan`, `is_inf`, `is_finite`, `abs`, `neg`, `sign`, `floor`, `ceil`, `round`, `sqrt`, `pow`, `clamp`, `min`, `max`, `to_bits`, `to_bits32`, `from_bits`, `from_bits32`, `format_jcs` |
| [`math`](../std/math.soli) | `pi`, `e`, `tau`, `gcd`, `lcm`, `fact`, `fib`, `is_prime`, `sign`, `lerp`, `sum_to` |
| [`dict`](../std/dict.soli) | `table`, `empty`, `from_entries`, `entries`, `len`, `is_empty`, `has`, `get`, `get_or`, `set`, `delete`, `merge`, `keys`, `values` |
| [`stream`](../std/stream.soli) | `nats`, `const_stream`, `fib_pair`, `fibs`, `take`, `drop`, `map`, `filter` |

<a id="dialogue"></a>
## Dialogue host protocol

[`host`](../std/host.soli) constructs data. The [execution loop](../internal/eval/dialogue.go) follows commands from the entry. `Result<T>` denotes `result.ok(T)` or `result.err(Str)`. For a returned argument, `then` must be a blueprint accepting one value. `next` permits a command, a zero-argument triggerable value or `nil`. `Value` accepts any displayable input. Bytes are written directly. Other values use display text.

| Command | Inputs excluding continuation | Resume argument or final value |
|---|---|---|
| `host.done(value = nil)` | — | `value` |
| `host.exit(code)` | Int | — |
| `host.args(then)` | — | `List<Str>` |
| `host.env_get(key, then)` | Str | `Str \| Nil` |
| `host.env_all(then)` | — | `List<(Str, Str)>` |
| `host.clock_ms(then)`, `host.clock_sec(then)` | — | Int |
| `host.clock_iso(then)` | — | Str |
| `host.rand_bytes(n, then)` | Int | Bytes |
| `host.read_stdin(n, then)` | Int | Bytes |
| `host.write_stdout(data, then)`, `host.write_stderr(data, then)` | Value | `next` |
| `host.flush(then)` | — | `next` |
| `host.open_read(path, then)`, `host.open_write(path, then)` | Str | `Result<Int>` |
| `host.read_fd(fd, n, then)` | Int, Int | Bytes |
| `host.write_fd(fd, data, then)` | Int, Value | `Result<Nil>` |
| `host.flush_fd(fd, then)` | Int | `Result<Nil>` |
| `host.close_fd(fd, then)` | `Int \| Nil` | `next` |
| `host.read_file(path, then)` | Str | `Result<Bytes>` |
| `host.write_file(path, data, then)` | Str, Value | `Result<Nil>` |
| `host.rename_file(old_path, new_path, then)` | Str, Str | `Result<Nil>` |
| `host.remove_file(path, then)`, `host.mkdir_all(path, then)` | Str | `Result<Nil>` |
| `host.file_exists(path, then)` | Str | Bool |
| `host.file_size(path, then)` | Str | `Result<Int>` |
| `host.same_file(path, other_path, then)` | Str, Str | `Result<Bool>` |

Reads require a positive chunk size. An empty chunk indicates EOF. `open_write` truncates an existing file. `same_file` compares file identities, including hard links. The first path must exist. A missing second path yields a successful false result. Other lookup errors return err. A comparison cannot prevent subsequent filesystem races. Use `close_fd` to flush and close descriptors. The runtime cleans up remaining descriptors on exit. `close_fd(nil, next)` resumes immediately.

`host.read_source` uses nil for stdin. `host.close_if_open` returns its second argument directly for a nil descriptor. `host.is_cmd` tests command identity, `host.done_val` wraps a final value and `host.fail` writes a diagnostic before exiting.

[`io`](../std/io.soli) provides `with_args`, `with_input`, `stream_file`, `stream_lines`, `fold_chunks` and `write_batches`. A `fold_chunks` step accepts state and Bytes and returns `io.next(state)`, `io.write(data, state)`, `io.stop(value)` or `io.err(code, msg)`. A `stream_lines` callback returns the next state directly. `io.run_next` accepts a command or lazy node. Use `io.fail`, `io.fail_close`, `io.finish` and `io.write_and_done` to finish.
