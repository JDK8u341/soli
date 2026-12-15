# 标准库与 Dialogue

[English](library.md) · [语言规范](../SPEC.zh-CN.md) · [类型推导](type-system.zh-CN.md)

标准库随可执行文件嵌入，使用时无需导入。`list.len(xs)` 构造节点，`list.len(xs):` 取得整数。`xs |> list.len` 也会触发一次。下面的程序读取第一个命令行参数，没有参数时使用 `"21"`。

```soli
def show(args) {
    using list.get_or(args, 0, "21"): -> raw
    using parse_int(raw): -> r
    is(r, result.ok): ? host.write_stdout("{r.value * 2}\n", host.done()) :
    host.write_stderr("invalid integer\n", host.exit(1))
}
entry host.args(show)
```

用 `soli run --types 文件名.soli -- 9` 运行会打印 `18`。传入非法整数时会输出错误并以状态 1 退出。

## 数据与回调

* [`result`](../std/result.soli) 的构造器为 `ok(value)` 和 `err(error)`。使用 `is_ok`、`is_err`、`unwrap_or`、`map`、`map_err`、`and_then`。`result.unwrap(r):` 在成功时返回载荷，在失败时调用 `panic(r.error):`。处理外部输入时优先显式区分成功和失败。
* [`option`](../std/option.soli) 有 `some(value)` 和 `none`，提供 `is_some`、`is_none`、`unwrap_or`、`map` 和 `and_then`。数据构造器没有默认输出。`find(xs, pred):` 未找到时返回 `nil`。
* `map(xs, f):` 为每项请求 `f(x):`。`fold(xs, seed, step):` 调用 `step(acc, x):`。`fold_right` 使用 `step(x, acc):`。`filter` 要求 Bool。`sort_by` 的键必须可以比较。`group_by` 按键的显示文本分组。
* 列表索引从 0 开始，切片不含终点。`list.get` 越界会报错，`list.get_or(xs, i, fallback):` 提供备用值。`list.uncons(xs):` 返回首项和余下列表组成的元组。空列表调用会失败。`dict.get` 缺键时报错。`stream.take(5, stream.nats(0)):` 只展开前五项。
* `str.len` 以 Unicode 码点计数，`str.byte_len` 计算字节数。二进制数据使用 `Bytes`。例如 `bytes.get_u32_be(b, 0):` 从偏移 0 按大端读取 32 位。`IArray` 是持久化整数数组。

## 全局定义

`range(end)` 从 0 开始，`range(start, end, step)` 不含终点。步长默认 1，可以为负，不能为 0。方向不符时结果为空。单次最多 16,777,216 项，超限在分配之前报错。

| 名称 |
|---|
| `type_of`, `is`, `is_nil`, `to_str`, `to_bool`, `to_int`, `to_float`, `parse_int`, `parse_float`, `assert`, `panic` |
| `id`, `const`, `compose`, `map`, `flat_map`, `filter`, `partition`, `any`, `all`, `find`, `count`, `fold`, `fold_right`, `zip_with`, `group_by`, `sort_by`, `take_while`, `drop_while` |
| `len`, `concat`, `reverse`, `range`, `repeat`, `take`, `drop`, `chunk`, `zip`, `sum`, `product` |
| `abs`, `min`, `max`, `clamp`, `pow`, `sqrt`, `floor`, `ceil`, `round` |

## 模块索引

[原语契约表](../internal/infer/native.go)按名称给出实参顺序和返回规则。`?` 表示尾部可选参数，`*` 表示变长尾部。`iarray.to_bytes` 接受一个或三个参数。

| 模块 | 公开操作 |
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
## Dialogue 宿主协议

[`host`](../std/host.soli) 构造命令数据。入口交给宿主后，[执行循环](../internal/eval/dialogue.go)逐条执行。表中的 `Result<T>` 表示 `result.ok(T)` 或 `result.err(Str)`。有结果的操作要求 `then` 为接收一个值的蓝图。`next` 表示可以直接传入下一条命令、无参可触发值或 `nil`。`Value` 是任意可显示输入。Bytes 原样写出，其他值使用显示文本。

| 命令 | 除后续计算外的输入 | 恢复参数或最终结果 |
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

读取块大小须为正，读到空字节串表示到达末尾。`open_write` 会截断原文件。`same_file` 用文件身份识别别名和硬链接。第一条路径必须存在，第二条不存在时成功返回 false，其他查询错误进入 err。比较无法消除检查之后的文件系统变化。用 `close_fd` 刷新并关闭描述符，运行结束还会清理剩余描述符。`close_fd(nil, next)` 直接继续。

`host.read_source` 以 nil 表示标准输入。`host.close_if_open` 在描述符为空时直接返回第二个参数。`host.is_cmd` 检查命令身份，`host.done_val` 包装最终值，`host.fail` 先写错误再退出。

[`io`](../std/io.soli) 提供 `with_args`、`with_input`、`stream_file`、`stream_lines`、`fold_chunks` 和 `write_batches`。`fold_chunks` 的步骤回调接收状态与 Bytes，返回 `io.next(state)`、`io.write(data, state)`、`io.stop(value)` 或 `io.err(code, msg)`。`stream_lines` 的逐行回调直接返回新状态。`io.run_next` 可接命令或惰性节点。`io.fail`、`io.fail_close`、`io.finish`、`io.write_and_done` 用于收尾。
