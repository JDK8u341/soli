# Soli 测试与 WYPN 复现指南

[English](verification.md) · [首页](../README.zh-CN.md) · [类型推导](type-system.zh-CN.md)

## 验证结果

2026 年 12 月 15 日在 Windows amd64 上用 Soli 0.4.0-pure、Go 1.27.0 和 WhatYourPLNeeds 运行器 `8cd8706` 验证。[现有配置](../wypn/wypn.toml) 使用普通 `run`。先单独检查类型，再跑两道运行门禁，这样压力测试的计时不包含反复推导的成本。

| 检查 | 结果 | 覆盖范围 |
|---|---:|---|
| `check --types` | 30/30 | 全部题目的根文件、导入依赖和可达的后续命令 |
| 故意引入的类型错误 | 8/8 拒绝 | 在临时副本中能通过结构检查的错误 |
| WYPN 第一道门禁 | 487/487 | 冒烟、一致性及对抗用例 |
| WYPN 第二道门禁 | 59/59 | 压力及规模扩展用例 |
| WYPN 合计 | 546/546 | 30 道题均通过两道门禁 |

[解释器与性能](runtime.zh-CN.md)记录深递归、错误恢复、不可变快照和 JIT 差分验证，以及[跨语言基准](../bench/cross/README.zh-CN.md)的环境、耗时和限制。

[融合回归测试](../internal/eval/deforest_test.go)逐一比较 VM、IR 和 AST 的值或错误，覆盖共享前缀、字段改名、空前缀、尾部求值错误、形参求值顺序、48 组随机递推，以及 100 万项归约的栈深和分配次数。[列表测试](../internal/eval/packed_list_test.go)验证跨页读取、持久化修改和历史快照。[原生循环测试](../internal/eval/fusion_jit_test.go)覆盖辅助定义、槽引用、回退和追踪。

[回调测试](../internal/eval/vm_callback_test.go)检查 15 万次动态尾调用的栈深、闭包捕获和构造后保留的节点。[记录测试](../internal/eval/vm_record_test.go)覆盖别名、类型变化和字节操作的回退。[字节串](../internal/eval/byte_views_test.go)和[列表](../internal/eval/list_set_test.go)测试在分叉后重新读取多份旧快照。用 [Node.js 回归检查](../bench/runtime/README.zh-CN.md)交替运行新旧两版，并核对每次输出。详见[本次实测](runtime-workloads.zh-CN.md)。

## 构建与测试

在仓库根目录运行以下 PowerShell 命令。竞态检测需要 cgo 和兼容的 C 工具链。本次 Windows 环境使用 Clang。链接器针对 `_errno` 给出 `LNK4217` 警告，竞态测试通过。

```powershell
go build -o bin/soli.exe ./cmd/soli
go vet ./...
node --test bench/runtime/run.test.mjs
go test -count=1 -timeout 300s ./...
go test -count=1 -run '^TestWYPN$' -v ./internal/infer
$env:CGO_ENABLED = '1'
$env:CC = 'clang'
go test -race -count=1 -timeout 480s ./...
```

[整套题目的回归测试](../internal/infer/workload_test.go) 要求每个编号恰好对应一个命令文件，加载真实导入图，依次执行结构检查和类型推导。每个命令都必须有入口，每个入口的报告都必须包含宿主节点。缺少入口或只推得 `Never` 会导致测试失败。常规 Go 测试会运行这一项，无需额外安装 WYPN 运行器。

下面的循环用刚构建的命令行工具逐题验证。可用 `./bin/soli.exe types wypn/cmd/11-jsoncodec.soli` 单独查看某道题的推导结果。

```powershell
foreach ($id in 1..30) {
    $pattern = 'wypn/cmd/{0:D2}-*.soli' -f $id
    $files = @(Get-ChildItem -File -Path $pattern)
    if ($files.Count -ne 1) { throw "Expected one command for $id" }
    & ./bin/soli.exe check --types $files[0].FullName
    if ($LASTEXITCODE -ne 0) { throw "Strict check failed for $id" }
}
```

## 反例验证

[反例测试](../internal/infer/workload_test.go) 覆盖无关守卫、递归联合类型、错误的回调路径和推导超限。[契约测试](../internal/infer/contracts_test.go) 检查原语覆盖情况，[命令行测试](../cmd/soli/types_test.go) 检查严格模式的行为。

手动复测时，将整个 [wypn 目录](../wypn) 复制到临时位置，保持相对导入路径。每次从干净副本开始，只改一处。在 `cmd` 中对应的题目上分别运行 `check` 和 `check --types`，预期退出码依次为 0 和 1。下表列出了本次实际验证过的改动。

| 题号 | 副本中的文件 | 原文 | 替换为 |
|---|---|---|---|
| 06 | `lib/sortx.soli` | `a < b ? -1` | `str.len(a): < b ? -1` |
| 11 | `lib/jsonx.soli` | `list.push(top.items, cur_val):` | `list.push(top.obj, cur_val):` |
| 13 | `lib/tomlx.soli` | `bytes.from_str(p2):` | `bytes.len(p2):` |
| 15 | `cmd/15-json-schema.soli` | `ls * bytes.cmp(ld, rd):` | `ls * str.len(rd):` |
| 17 | `lib/xmlx.soli` | `bytes.len(top_qb):` | `str.len(top_qb):` |
| 20 | `cmd/20-structlog.soli` | `host.write_fd(out_fd, data, on_w)` | `host.write_fd("bad", data, on_w)` |
| 25 | `cmd/25-tar-arch.soli` | `host.same_file(path, out_p, on_identity)` | `host.same_file(path, 7, on_identity)` |
| 30 | `lib/aeadx.soli` | `tuple.second(result.unwrap(r):):` | `tuple.second(r.value):` |

## 运行门禁

将 `WYPN_ROOT` 环境变量指向独立的 WhatYourPLNeeds 仓库。复现上述结果时使用版本 `8cd87064511451645f60fe5b67a4596952ad6f78`。重新构建后，从 Soli 根目录运行以下 PowerShell 命令。配置要求可执行文件位于 `bin/soli.exe`。为减少计时波动，尽量在机器空闲时执行。

```powershell
$runner = Join-Path $env:TEMP 'wypn.exe'
Push-Location (Join-Path $env:WYPN_ROOT 'runner')
try {
    go build -o $runner ./cmd/wypn
    if ($LASTEXITCODE -ne 0) { throw 'Runner build failed' }
} finally {
    Pop-Location
}
& $runner run --config wypn/wypn.toml --only 1-30 --report "$env:TEMP/w30.json" --repro-dir "$env:TEMP/w30-repro" --no-color --verbose
if ($LASTEXITCODE -ne 0) { throw 'WYPN failed' }
```

保留 JSON 报告和失败复现文件。单独复测一道题可用 `--only 25`。加上 `--skip-stress` 会跳过第二道门禁。不同版本的运行器可能包含不同数量的用例。

## 如何理解这些结果

* 测试覆盖具体调用。开放模板描述调用方仍需满足的要求。检查成功无法证明程序终止、数据有效或 I/O 成功。推导超限会报错。遇到这种情况时，可先简化递归状态或提取最小复现程序。
* [第 15 题](../wypn/cmd/15-json-schema.soli) 用符号、有效数字和任意精度指数比较十进制上下界。独立的 `multipleOf` 分支仍保留浮点回退路径。
* [第 25 题](../wypn/cmd/25-tar-arch.soli) 在打开会截断文件的输出流之前检查源文件和目标文件是否相同，并预检能否构造归档头。完整解包会先校验归档，再创建目标目录。普通文件会重新打开。从标准输入完整解包时，需要在内存中保留数据块供重放，内存用量随输入增长。两遍处理之间文件仍可能变化，后续写入失败也不会自动回滚。
