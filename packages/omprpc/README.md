# omprpc

`github.com/mouriya-s-lab/meerkat/packages/omprpc` 是 [Meerkat](../../README.md) 议会（[`services/council`](../../services/council/README.md)）与意图守护群（[`services/guardians`](../../services/guardians/README.md)）共用的 Go 模块：以无头 `omp --mode rpc` 子进程运行一次性会话，并在会话调用目标工具之前持续督促它继续执行。

| 路径 | 说明 |
|---|---|
| 模块根目录（包 `omprpc`） | 无头 `omp` 进程通信与目标守持会话循环。 |
| `fakeomp/` | 按环境变量剧本说 `omp` RPC 协议的确定性假 omp；本包的测试与 `cmd/fake-omp` 共用它。 |
| `cmd/fake-omp/` | **确定性测试桩**：无需调用真实大模型即可模拟目标工具调用、纯文本回复、可重试/致命错误、死循环、挂起与异常退出；议会与意图守护群的单仓验收把 `runtime.yaml` 中的 `omp` 可执行文件指向它。 |

在本目录运行测试并构建测试桩：

```sh
go test ./...
go build -o /tmp/fake-omp ./cmd/fake-omp
```
