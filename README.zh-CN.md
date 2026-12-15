# Soli

[English](README.md) · [语言规范](SPEC.zh-CN.md) · [类型推导](docs/type-system.zh-CN.md) · [标准库](docs/library.zh-CN.md) · [测试与 WYPN](docs/verification.zh-CN.md) · [解释器与性能](docs/runtime.zh-CN.md)

Soli 是用 Go 实现的纯惰性图语言，只有 `import`、`def`、`using`、`entry` 四个关键字。程序构造不可变节点，冒号请求节点的输出。入口返回一条命令时，宿主会执行它，再沿着后续命令完成 I/O。

```soli
def Fib(n) {
    using Fib(n - 1) -> left
    using Fib(n - 2) -> right
    n <= 1 ? n : left: + right:
}

entry prod host.write_stdout("{Fib(40):}\n", host.done())
```

程序输出 `102334155`。两个 `using` 绑定按需求值，所以递归到基例时不会再请求前两项。Soli 自动共享计算结果，缓存范围见[结果共享](SPEC.zh-CN.md#sharing)。

## 快速上手

使用 Go 1.27 或更高版本。构建时会嵌入标准库。在 Windows 上用 `go build -o bin/soli.exe ./cmd/soli` 构建 WYPN 配置所用的可执行文件。

```sh
go build -o bin/soli ./cmd/soli
go run ./cmd/soli check --types examples/types.soli
go run ./cmd/soli types examples/types.soli
go run ./cmd/soli run --types examples/types.soli
```

最后一条命令输出 `(7, "hi!!", [[7]], [10, 0])`。还可以试试[惰性输出](examples/outputs.soli)、[斐波那契数列](examples/fib.soli)、[无限流](examples/nats.soli)、[快速排序](examples/qsort.soli)和[标准库示例](examples/std_showcase.soli)。

## 零标注类型推导

```soli
def add(x, y) { x + y }
def wrap(x) { [x] }
def twice(f, x) { f(f(x):): }
def choose(n) { n > 0 ? 42 : "negative" }

entry (add(2, 3):, add("so", "li"):, twice(wrap, 7):, choose(0):)
```

`soli types` 会为入口推导出 `(Int, Str, List<List<Int>>, Int | Str)`。分支可以返回不同类型。要给最后一项加 `1`，需要先把它收窄到数值类型。[完整示例](examples/types.soli)还展示了嵌套 `def` 如何捕获外层参数，以及如何用带标签元组区分解析成功的值和错误信息。

## 命令行

```text
soli run [--entry NAME] [--stats] [--types] [--no-jit] FILE [-- ARG...]
soli check [--types] FILE
soli types FILE
soli version
```

* `types` 显示开放模板、实际请求的实例和入口类型。`check --types` 执行同样的严格检查，不运行程序。`run --types` 会在程序发生任何 I/O 之前拦截类型错误。即使用 `--entry` 指定入口，也会检查根文件中的全部入口。
* 0.4 需要显式开启静态检查。普通 `check` 检查结构，普通 `run` 保留运行时真值规则。`soli FILE` 等价于 `soli run FILE`。用 `--` 把后面的参数传给 `host.args`。
* 未指定入口时，按声明顺序选择首个名为 `prod` 或 `default` 的入口。两者都没有就用第一个入口。返回纯值不会自动打印，可用 `host.write_stdout(value, host.done())` 输出。
* `--stats` 向标准错误输出耗时、缓存、节点创建、惰性求值、Dialogue、执行栈峰值、JIT、跨定义融合、省下的中间列表数、流迭代、紧凑记录、动态回调、字节扫描和列表优化计数。详见[实际程序对测](docs/runtime-workloads.zh-CN.md)。
* `--no-jit` 关闭原生代码生成，保留字节码和列表优化。Windows x64 默认尝试编译热点数值循环。其他平台使用可移植解释器。详见[执行机制和跨语言基准](docs/runtime.zh-CN.md)。

## 旧代码迁移

把 `memo def` 改为 `def`。用嵌套定义和 `obj.child(x):` 表达命名计算，用 `cond ? a : b` 表达分支，把旧输出块改为末尾表达式。`fn`、`new`、`if`、`else`、`memo` 都是普通名字。列表长度可以写 `list.len(xs):` 或 `xs |> list.len`。

[Apache 2.0 许可证](LICENSE)
