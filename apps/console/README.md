<img src="assets/icon.svg" alt="Meerkat" width="64" align="right" />

# Meerkat 控制台

Meerkat 控制台是 [Meerkat](../../README.md) 的跨平台全局控制台，基于 [NSH](https://nsh.dev) 0.9 构建：界面以 TSX 编写，配置读取、GitHub 与各服务的数据获取和推导由随应用编译的 Rust 模块 [`ext/meerkat-native`](ext/meerkat-native) 完成。同一套代码可打包为 macOS 原生应用与 Web 静态站点。

---

## 功能

因为议会与仓库问答全程在容器内无头运行、不设聊天对话框，Meerkat 控制台承担了用户观测系统全局与执行人工干预的全部入口。界面支持中英文切换（`OMOMP_LANG=zh|en`、命令面板，或跟随系统与浏览器语言）及浅色/深色主题，包含六个页面：

- **概览**：按后果严重度置顶列出需要用户介入的事项（评审失败的议题、不可达的服务、未登录或凭据损坏的 `agy` 与 `omp` 供应商、预热失败、过期、建议重新预热或发生摘要回退的预热会话、异常终止的会话、提为议题的实现 Agent 提问、GitHub API 余量告警），评审失败的议题可直接**重试评审**；并展示议会队列、24 小时会话分布与预热会话概览。
- **议题与议题详情**：支持以状态分组列表或依赖关系图（DAG）浏览全部用户议题与方案议题，可请求议会**重建队列**，评审失败的议题可在检查器中**重试评审**。点开任一议题可查看多轮修订轨迹、席位 × 决策行的投票矩阵（赞成、反对反例、需求否决引文、分类裁决）、前置与阻塞链路、派生的实现子 Issue，以及各席位会话的精简会话摘要。
- **实现**：按等待状态（等答复、进行中、待办、完成）归组各代码仓库的实现 Issue，展开实现 Agent 执行记录、每次提问与问答答复/取代/提为议题的完整时间线及等待时长。
- **会话**：汇总议会与仓库问答的全部无头 `omp` 与 `agy` 会话，展示各会话的 Prompt Cache 命中率，按配置规则将原始会话记录提炼为可读的**会话摘要**（保留关键插件工具调用与结论、折叠连续文件读取、隐藏内部思考过程、高亮 LLM 报错、运行器提示与自动重试）。
- **运行状况**：**认证与账号**区按凭据库展示议会与仓库问答的 Antigravity（`agy`）登录状态与 OMP 供应商账号，可登录、切换账号、退出登录、连接新供应商（OAuth、设备码、授权码、风险确认或 API 密钥）；按仓库与问答角色展示所有预热会话的就绪状态、增量同步与代码滞后、分叉补读比例、建议重新预热或过期原因、摘要回退、最近预热结果、24 小时分叉次数与缓存命中率，确认后可触发**重新预热（Rewarm）**；同时监控各服务版本与 GitHub REST / GraphQL 速率余量。
- **设置**：按类别（控制台、仓库与项目、议会、仓库问答、交付、外观、其他文件）编辑配置仓库（`meerkat-config`）中的配置文件，每个文件可在**表单设置**、**变更差异**与**原始源码**之间切换。编辑停顿后，控制台将候选内容分发给所有读取该文件的服务（议会、问答、交付与控制台自身）预校验，错误内联标注在对应键路径下；仅当全部读取方校验通过时才允许一键提交回配置分支。提交冲突时草稿保留，可重新加载远端版本或继续编辑。

macOS 端的菜单与快捷键：⌘1–⌘6 切换页面，⌘, 打开设置，⌘R 刷新数据（在设置页同时重新校验草稿），⌘K 打开命令面板（跳转页面、议题与会话，切换列表或依赖图，刷新，重新预热会话，重建队列，切换语言）。

---

## 构建与运行

以下命令都在本目录（`apps/console`）执行，需安装 [`nsh`](https://nsh.dev/docs/installation.md) 0.9 与 Rust 工具链。控制台在启动时读取与议会、仓库问答共用的配置目录（仓库根目录的 `config.example/` 可直接用于本地运行）：

```text
<config dir>/
  meerkat/meerkat.yaml
  meerkat/theme.json
  shared/repos.yaml
  shared/project.yaml
```

### 开发与测试

```sh
MEERKAT_CONFIG_DIR=$PWD/../../config.example nsh dev
nsh check
nsh test
```

`nsh dev` 在本机原生窗口中运行控制台，保存 TSX 文件后自动重新构建并推送到窗口；`nsh check` 先对 `ext/meerkat-native` 执行 `cargo check`，再做 TypeScript 类型检查；`nsh test` 先运行 `ext/meerkat-native` 的 `cargo test`，再以无头方式逐个运行 `tests/` 与根目录下的 `*.test.tsx`。

### macOS 原生端

需安装 Xcode Command Line Tools 与 Homebrew `llvm`。控制台不保存 GitHub 凭据：每次请求 GitHub 时向本机 `gh` 取当前账号的 token（`gh auth token`），`gh` 切换账号后下一次请求即生效。议会与仓库问答设置了操作员令牌时，以环境变量 `MEERKAT_AUTH_TOKEN` 启动控制台。

打包独立 `Meerkat.app` 并安装到 `~/Applications`。从 Finder 打开的应用拿不到 shell 的环境，脚本把配置目录与 `gh` 所在目录写进应用的 `LSEnvironment`：

```sh
deploy/install-macos.sh <meerkat-config checkout>
```

### Web 端

编译静态站点需 Rust 的 `wasm32-unknown-unknown` target、Homebrew `llvm`，以及与 `ext/meerkat-native/Cargo.lock` 中 `wasm-bindgen` 同版本的 `wasm-bindgen` CLI（`cargo install wasm-bindgen-cli --version <version> --locked`）。之后通过本目录的 `deploy/Caddyfile` 启动同源反向代理（由代理注入 `GH_TOKEN`、提供 `/config/*` 只读挂载，并将写操作严格限制为目标配置仓库的单文件提交）。议会与仓库问答设置了操作员令牌时，在 Caddy 的环境中同样设置 `MEERKAT_AUTH_TOKEN`，由代理注入：

```sh
PATH=/opt/homebrew/opt/llvm/bin:$PATH nsh package --target web -o /tmp/meerkat-web

LISTEN=:8088 SITE_DIR=/tmp/meerkat-web/Meerkat CONFIG_DIR=$PWD/../../config.example \
  GH_TOKEN=$(gh auth token) CONFIG_REPO=mouriya-s-lab/meerkat-config \
  COUNCIL_URL=http://127.0.0.1:7421 QA_URL=http://127.0.0.1:7410 \
  DISPATCH_URL=http://127.0.0.1:47593 \
  caddy run --config deploy/Caddyfile --adapter caddyfile
```
