<img src="assets/icon.svg" alt="Meerkat" width="64" align="right" />

# Meerkat 控制台

Meerkat 控制台是 [Meerkat](../../README.md) 的跨平台全局控制台，基于 [NSH](https://nsh.dev) 构建，同一套 Rust 代码可编译为 macOS 原生应用与 WebAssembly 静态站点。

---

## 功能

因为议会与意图守护群全程在容器内无头运行、不设聊天对话框，Meerkat 控制台承担了人类观测系统全局与执行人工干预的全部入口。界面支持中英文切换（`OMOMP_LANG=zh|en` 或跟随系统与浏览器语言）及浅色/深色主题，包含六个核心页面：

- **概览**：按后果严重度置顶列出需要人工介入的事项（审议失败的议题、不可达的服务、预热失败或过期的基座、异常终止的会话、升级为议题的工人询问、GitHub API 余量告警），并展示议会队列、24 小时会话分布与基座概览。
- **议题与议题详情**：支持以状态分组列表或依赖关系图（DAG）浏览全部人类议题与普通议题。点开任一议题可查看多轮修订轨迹、席位 × 决策行的投票矩阵（赞成、反对反例、意图否决引文、分类裁决）、前置与阻塞链路、派生的实现子 Issue，以及各席位会话的精简决策日志。
- **实现**：按等待状态（等答复、进行中、待办、完成）归组各代码仓库的实现 Issue，展开工人执行记录、每次询问与守护者答复/替换/升级议题的完整时间线及等待时长。
- **会话**：汇总议会与守护群的全部无头 `omp` 会话，按配置规则将原始会话记录提炼为可读的**决策日志**（保留关键插件工具调用与结论、折叠连续文件读取、隐藏内部思考过程、高亮 LLM 报错与自动重试）。
- **运行状况**：按仓库展示所有预热基座的就绪状态、分支或配置过期原因、最近预热结果与 24 小时分叉次数，支持人工一键触发**重新预热（Rewarm）**；同时监控各守护进程版本与 GitHub REST / GraphQL 速率余量。
- **配置**：在线浏览与编辑配置仓库（`meerkat-config`）的配置文件。编辑停顿后，控制台自动将候选内容分发给所有读取该文件的组件（议会、守护、交付协调与控制台自身）执行预校验，在对应行下内联标注错误键路径与原因；仅当全部读取方校验通过时才允许一键提交回配置分支。

---

## 构建与运行

以下命令都在本目录（`apps/console`）执行。控制台在启动时读取与议会、守护共用的配置目录（仓库根目录的 `config.example/` 可直接用于本地运行）：

```text
<config dir>/
  meerkat/meerkat.yaml
  meerkat/theme.json
  shared/repos.yaml
  shared/project.yaml
```

### macOS 原生端

需安装 Rust 工具链与 Xcode Command Line Tools。控制台不保存 GitHub 凭据：每次请求 GitHub 时向本机 `gh` 取当前账号的 token（`gh auth token`），`gh` 切换账号后下一次请求即生效。

开发时用 [Relax](https://github.com/makepad/relax)（Rust JIT）直接从源码运行：函数首次调用时才编译，保存文件后改动的函数体热补丁进运行中的窗口，界面状态保留；改了类型布局、import、trait 或 impl 头时，Relax 提示需要重启。Relax 从构建它的 checkout 读取自带的 std，构建后保持该目录原位。`--allow-c` 让 Relax 用 cargo 构建依赖里编译 C 的构建脚本（`nsh-platform-apple`、`onig_sys`、`ring`）：

```sh
git clone https://github.com/makepad/relax <relax dir>
cargo build --release --manifest-path <relax dir>/Cargo.toml -p relax-runner --bin relax

MEERKAT_CONFIG_DIR=$PWD/../../config.example relax run --allow-c meerkat
relax test --allow-c meerkat -- --precompile --test-threads=1
```

`tests/` 的界面测试会改写进程环境变量，并在 10 秒内等待界面出现：`--test-threads=1` 让它们逐个运行，`--precompile` 让 Relax 在第一个测试开始前编译完测试会调用的函数，避免编译时间占用等待时限。

Relax 生成的代码比 rustc `--release` 慢，只用于编辑与运行循环；发布构建与打包仍由 rustc 完成（`nsh package`）。

打包独立 `Meerkat.app` 并安装到 `~/Applications`（需安装 [`nsh`](https://nsh.dev/docs/installation.md)）。从 Finder 打开的应用拿不到 shell 的环境，脚本把配置目录与 `gh` 所在目录写进应用的 `LSEnvironment`：

```sh
deploy/install-macos.sh <meerkat-config checkout>
```

### Web 端

使用 `nsh` 编译静态站点（需 Homebrew `llvm` 与 `Cargo.lock` 中 `wasm-bindgen` 同版本的 `wasm-bindgen` CLI）后，通过本目录的 `deploy/Caddyfile` 启动同源反向代理（由代理注入 `GH_TOKEN`、提供 `/config/*` 只读挂载，并将写操作严格限制为目标配置仓库的单文件提交）：

```sh
PATH=/opt/homebrew/opt/llvm/bin:$PATH nsh package --target web -o /tmp/meerkat-web

LISTEN=:8088 SITE_DIR=/tmp/meerkat-web/Meerkat CONFIG_DIR=$PWD/../../config.example \
  GH_TOKEN=$(gh auth token) CONFIG_REPO=mouriya-s-lab/meerkat-config \
  COUNCIL_URL=http://127.0.0.1:7421 GUARDIANS_URL=http://127.0.0.1:7410 \
  DISPATCH_URL=http://127.0.0.1:47593 \
  caddy run --config deploy/Caddyfile --adapter caddyfile
```
