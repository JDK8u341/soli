# 跨语言性能测试

[English](README.md) · [Soli](../../README.zh-CN.md)

[测试脚本](run.mjs) 对比 [Soli](kernels.soli)、[Go](go/main.go)、[Clang C](clang/kernels.c) 和 [Node.js](kernels.mjs)。从仓库根目录运行，确保 PATH 中能找到 Go 1.27、Node.js 22 或更新版本，以及带链接器和 C 运行库的 Clang。无需安装 npm 包。

```sh
node bench/cross/run.mjs --quick
node bench/cross/run.mjs --runs 5 --out cross.json
```

脚本在临时目录构建 Soli、Go 和 C 可执行文件，退出时清理。也可以指定已有的 Soli 构建并对比旧版本。以下 PowerShell 命令需要两个兼容的可执行文件。

```powershell
node bench/cross/run.mjs --soli bin/soli.exe --baseline C:/bench/old-soli.exe --warmup 3 --runs 7 --out cross.json
```

* `--runs` 接受 3 至 31 之间的奇数，默认 5 次。`--quick` 缩小输入规模，默认测 3 次，适合验证流程。`--warmup` 指定每个常驻进程在正式计时前执行的请求数，范围为 1 至 10，默认 2 次。
* `--out` 在全部对照通过后保存 JSON 报告，记录平台、工具链版本、二进制 SHA-256、输入、预期答案、各轮耗时及中位数（毫秒），以及 Soli 常驻进程的统计信息。
* 当前 Soli 在计时前单独执行一次 `check --types`。`Soli` 行使用 `run`，`Soli VM` 行使用 `--no-jit` 关闭原生编译，保留其他优化。`Soli old` 需要兼容相同程序、Dialogue 协议和 `run --stats`，无需支持新 JIT 开关。判断原生编译和管线融合是否生效时，请核对报告中的 `jit_iterations` 和 `fused_pipelines`。原生代码能否运行取决于平台和环境。

## 加入 Haskell 和 Common Lisp

```sh
node bench/cross/run.mjs --functional --runs 5 --out functional.json
```

`--functional` 需要原生 64 位 GHC 和 SBCL。可以用环境变量 `GHC` 和 `SBCL` 指定可执行文件路径。为保证计时可比，请让所有进程运行在同一操作系统，使用 WSL 时在 WSL 内启动整个测试。默认命令不需要这两套工具链。

- [Haskell](Kernels.hs) 采用 GHC `-O2`。数值循环使用严格累加器，管道使用 `map`、`filter` 和 `foldl'`，随机访问使用 `UArray Int Int`。
- [Common Lisp](kernels.lisp) 使用 SBCL 的原生编译器，声明数值类型和 `(speed 3) (safety 1)`。测试前用 `save-lisp-and-die` 保存可执行映像。管道使用单次循环，随机访问使用 64 位有符号整数数组。新建进程耗时包含映像加载。
- 额外的第 6 号任务 `nats` 只比较 Soli、Haskell 和 SBCL。一次请求从 16 个连续种子分别构造无限自然数流，每个取前 4,000 项（`--quick` 取 400 项），返回所有前缀元素之和。Soli 复用 [nats 示例](../../examples/nats.soli)的 `using` 和递归 `concat` 写法。Haskell 用 `iterate`、`take`、`foldl'`，允许编译器融合。SBCL 用按需缓存后继的结构体、`collect` 和 `reduce`。按等差数列公式校验结果。耗时是整批 16 个前缀的总时间。各实现创建的中间节点数量可能不同。Soli 的每次请求应显示 16 次流循环、16 个省下的列表和 16 × 前缀长度的流迭代。常驻进程的统计合计包含预热请求。若耗时接近 ipc，请同时参考 [Go 进程内基准](../../docs/runtime.zh-CN.md)。

## 两列时间的含义

| 列名 | 计时范围 |
|---|---|
| `resident ms` | 向已预热的常驻进程发送一次请求。父进程在写入请求行前启动单调时钟，收到完整答案行时停止。包含管道往返、解析、计算和格式化。 |
| `process ms` | 每个测量输入启动一个新进程，从发起启动到进程结束且父进程读完输出。包含启动、运行时编译和清理。操作系统文件缓存可能已预热。 |

两列均为中位数。所有程序均采用同一套单请求协议。`ipc` 行给出每种程序的往返开销参考。耗时接近该数值时，无法据此可靠区分计算本身的速度。脚本保留原始耗时，不扣除开销。参考结果计算、答案校验、构建和类型检查均在计时区间外完成。Soli 常驻进程的 `--stats` 包含整个会话的预热和空闲时间。每条命令及每次请求的超时均为 120 秒。

## 工作负载

| 编号与名称 | 默认规模 | 操作 |
|---|---:|---|
| 0 `ipc` | 1 | 原样返回种子。 |
| 1 `sum` | 15,000,000 | 从种子开始累加 n 到 1 的每个整数。 |
| 2 `mix` | 10,000,000 | 与自身逻辑右移 13 位的值异或，乘以 1,664,525，加 1,013,904,223，保留低 31 位。 |
| 3 `pipeline` | 500,000 | 对 [seed, seed+n) 内的每个 x 计算 `v = (3*x+7) & 0x7fffffff`，选出满足 `(v & 7) < 3` 的结果并求和。Soli 使用 range、map、filter 和 sum，其他程序使用单次循环。 |
| 4 `damp` | 2,000,000 | 对递减的 i 进行双精度浮点迭代 `x = (x + (i & 255)) * 0.9999997`，以十进制整数返回精确的 64 位表示。用于测量整数和双精度浮点数混合递推。 |
| 5 `list` | 131,072 | 先将 `pipeline` 中映射后的值写入集合，再按步长 17 的置换访问每个元素，计算与顺序相关的校验值。Soli 用持久化 List，Go 和 C 用 int64 数组，Node 用 Float64Array。 |

Clang 的参数为 `-std=c11 -O3 -ffp-contract=off`。即使在运行时提供输入，优化器仍可能将求和循环化为公式。`C` 行允许这种优化。求和额外提供 `C loop` 行，对累加器添加空内联汇编约束，保留每次循环。其他任务不加此约束。列表测试同时包含分配和遍历，垃圾回收可能在样本内或样本之间发生。

脚本以换行结尾发送 `job n seed`，收到整数答案后才发下一条。不同引擎在同一轮使用相同输入，每轮更换种子，防止直接命中整次计算的缓存。预热和正式测量的结果都必须与参考值一致。求和参考值使用 BigInt 公式，混合位运算使用算术取模，列表校验直接计算置换后的元素。Node 的混合位运算使用 `Math.imul`。预设规模使整数计算保持在 JavaScript 可精确表示的范围内，浮点位模式使用 BigInt。自行修改规模时，列表长度须为 2 的正整数次幂或 1，且不要超过 Soli 的 range 上限。

建议在机器空闲时测量。差异较小时多次复测，发布结果时保留两列耗时。这些数据反映的是特定工作负载和实现的表现。
