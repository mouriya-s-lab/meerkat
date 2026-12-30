<img src="apps/console/assets/icon.svg" alt="Meerkat" width="64" align="right" />

# Meerkat

Meerkat 是一套以 GitHub 仓库与 GitHub Project 为唯一状态源的多 Agent 软件项目管理与自动交付系统。本仓库按组件分层收纳 Meerkat 的全局控制台、议会、仓库问答，以及它们共用的 Agent 运行时（`omp`、`agy acp`）客户端与远程认证包，各组件在各自目录下独立构建。

---

## 为什么需要 Meerkat

当多 Agent 协作从“单次写代码”延伸到“需求评审、架构决策、跨仓库检索与持续交付”时，工程实践通常会撞上两个失效极端：

1. **常驻会话的上下文腐化**：传统多 Agent 方案往往让后台进程维持长生命周期会话，靠群聊或消息总线协调所有事务。随着读取的代码、设计文档与历史讨论不断累积，上下文被迫反复压缩（compact），Agent 会逐渐遗忘原始需求约束、偏离角色边界，甚至需要额外部署“巡检 Agent”去监督其他 Agent 是否罢工或越权。
2. **纯无状态查询的读取爆炸**：若为了消除上下文污染而改成彻底的“即用即丢”，每次评审议题或回答实现 Agent 的疑问都要从零扫描代码库与设计文档，不仅 Token 成本与首字延迟居高不下，外部向量检索库也难以满足代码调用链与结构化契约的行级核对要求。

Meerkat 通过重新划分状态归属与会话生命周期来解开这一矛盾：**所有业务状态落盘到 GitHub，所有行动会话用完即毁，唯有代码与设计认知通过“预热会话 + 预热会话分叉（Fork）”维持半有状态复用。**

---

## 核心机制

```mermaid
flowchart LR
  User["用户"] -->|"提交用户议题"| GH[("GitHub 仓库群 & Project")]
  User -->|"观测全局 / 重新预热 / 修改配置"| Console["Meerkat 控制台"]
  GH -->|"议题与依赖事件"| Council["meerkat-council\n无状态议会"]
  GH -->|"实现工单事件"| Dispatch["omp-dispatch\n交付协调与实现 Agent"]
  Council <-->|"仓库检索 (预热会话分叉)"| QA["meerkat-qa\n半有状态仓库问答"]
  Dispatch <-->|"澄清提问 (中止实现 Agent 并转交)"| QA
  QA -->|"直接回复 / 取代工单 / 升级为方案议题"| GH
  Council -->|"发布定案 / 拆解实现子 Issue"| GH
  Console -->|"只读聚合状态 / 联合校验并提交配置"| GH
  Console <-->|"健康 / 队列 / 会话日志 / 重建队列 / 重试评审 / 远程登录"| Council
  Console <-->|"健康 / 预热会话 / 会话日志 / 重新预热 / 远程登录"| QA
```

### 1. GitHub 即唯一数据库，行动会话一次性运行

系统不设私有业务数据库。议程议题、多席位表决记录、仓库问答回复、实现工单（Implementation Issue）以及任务间的阻塞关系，全部以 GitHub Issue、结构化评论标记与 Project 字段的形式持久化。

无论是议会评审还是仓库问答，后台进程每次只针对单个任务拉起全新的无头会话：默认运行 `omp --mode rpc`，席位或预热会话的模型写作 `agy/<modelId>[:<effort>]` 时改由 Antigravity 的 `agy acp` 运行。会话通过配套插件或 MCP 工具施加**完成工具门禁**（如提交决策表、投出选票、返回代码事实或回复工单）——未成功调用目标完成工具前不允许提前停止，调用成功后进程立即销毁。由于不存在跨任务的常驻对话，角色不会因上下文堆积而失真，也省去了内部治理与巡检角色。

### 2. 半有状态仓库问答：预热会话与 `--fork` 缓存复用

议会席位专注方案评审与投票，不直接翻阅庞大的业务代码库；实现 Agent 在执行工单时遇到未决边界，也不自行揣测需求。所有针对代码仓、设计仓与工具链定制仓的深度只读理解，均收口到独立的**仓库问答（`meerkat-qa`）**：

- **预热会话（Prewarm Session）**：服务按“问答角色 × 仓库 × 模型”预先启动无头会话，通读目标仓库的结构、入口与设计规范后挂起就绪。
- **仓库检索（Lookup）**：议会席位需要核对实现或设计事实时，服务从对应模型的就绪预热会话直接 `--fork` 出子会话。子会话继承预热会话已建立的仓库认知并命中大模型 Prompt Cache，交回带精确文件与行号出处的客观事实后即刻销毁。
- **增量同步与新鲜度观测**：议会与仓库问答随会话列表上报 Token 用量与 Prompt Cache 命中率；仓库问答持续跟踪远端提交变化与分叉补读比例并评估预热会话新鲜度，控制台在会话表与预热会话卡片上展示命中率与新鲜度状态，支持手动或按策略触发重新预热。
- **分级澄清提问（Question）**：实现 Agent 发起澄清提问时，服务按目标仓库路由给对应的问答角色，并按问题复杂度（`simple` 或 `complex`）从对应预热会话分叉出提问会话。属于既有设计边界内的问题由问答角色直接回复原工单，或新建工单取代旧工单；涉及跨模块架构或产品级取舍的问题，则自动提炼并升级为议会的方案议题（`Proposal`）。

### 3. DAG 议题调度、多席位制衡与用户议题抢占

**议会（`meerkat-council`）** 不设人工优先级字段，而是根据议题间的 `Blocked by` 关系构建有向无环图（DAG），自动找出前置条件已清零的就绪议题并启动评审轮次：

- **四类席位分工**：起草席负责拆解决策表（明确改什么、改哪里、怎么改、取舍及所属分类）；技术审查席投赞成票或附可复现反例投反对票；**需求审查席**对照用户议题核查方案是否违背用户明确需求，拥有引用用户议题的一票否决权（**需求否决**）；仲裁席在发生分类争议时对“属于需求还是技术”作出裁决。
- **用户议题抢占**：用户直接提交的**用户议题（User Issue）**拥有最高抢占权。一旦用户议题进入队列，议会立即暂停所有在跑的方案议题评审，优先评审用户议题；定案后，被用户决议推翻的旧方案议题标记为已取代（`Superseded`），未受波及的议题则从暂停处恢复评审。
- **自动拆解交付**：定案通过后，议会自动在目标代码仓库创建实现子 Issue，并在正文中注入指向该仓库工作目录的 `omp-dispatch` 启动链接。

### 4. 提问即中止的实现 Agent 生命周期

**交付协调与实现 Agent（`omp-dispatch`）** 仅面向目标代码仓中的实现子 Issue 工作，无需阅读冗长的议会辩论过程。当实现 Agent 在编码途中遇到需求歧义或架构阻塞并发起澄清提问时，交付协调器将问题转交仓库问答，并**当场终止该实现 Agent 会话**——既避免等待期间空转消耗额度，也防止其带着未经确认的假设继续改代码。待仓库问答回复或议会定案落回 Issue 后，再按策略唤醒或重建实现 Agent 完成 PR 交付。

### 5. 远程登录与人工控制

议会与仓库问答通过 `/v1/auth` 提供 `omp` 供应商与 `agy` 账号的远程登录、登出与 API 密钥存储。控制台在运行状况页按凭据库展示登录状态并发起登录与登出；在议题页、概览与命令面板中可请求**重建队列**与**重试评审**。

后台服务的操作员令牌由环境变量 `MEERKAT_AUTH_TOKEN` 配置：macOS 控制台从自身环境读取，Web 端由反向代理注入。

---

## 仓库布局

根目录不放 `go.mod` 或 `Cargo.toml`：每个组件是一个独立的 Go 模块或 Cargo 项目，Go 模块之间由根目录的 `go.work` 组成工作区。

| 路径 | 语言 / 技术栈 | 在系统中的角色 |
|---|---|---|
| [`apps/console`](apps/console/README.md) | TypeScript（TSX）+ Rust（NSH `nshm` 模块） | **全局控制台**：打包为 macOS 原生风格应用与 Web 静态站点；聚合展示 GitHub、议会与仓库问答状态，提供待办告警、议题 DAG、表决矩阵、实现时间线、会话记录与缓存命中率、预热会话状态与重新预热、队列重建与评审重试、`omp`/`agy` 远程登录，以及结构化表单形式的多端配置联合校验提交。 |
| [`services/council`](services/council/README.md) | Go + TypeScript | **议会服务与 `omp` 插件**：接收 GitHub Webhook，维护议题 DAG 队列，按轮次拉起无头 `omp` 或 `agy acp` 席位执行起草、投票、仲裁、修订与实现子 Issue 发布。 |
| [`services/qa`](services/qa/README.md) | Go + TypeScript | **仓库问答服务与 `omp` 插件**：管理 `omp` 或 `agy acp` 预热会话，通过预热会话分叉服务议会仓库检索与实现 Agent 澄清提问。 |
| `packages/agentrpc` | Go | **运行时抽象**：`omprpc` 与 `acprpc` 共同实现的会话运行接口与 MCP 工具集定义。 |
| [`packages/omprpc`](packages/omprpc/README.md) | Go | **`omp` 运行时**：无头 `omp --mode rpc` 客户端与完成工具门禁循环、确定性假 `omp`（`fakeomp`）及其测试桩。 |
| `packages/acprpc` | Go | **`agy acp` 运行时**：通过 ACP 驱动 Antigravity `agy` 会话，并以 MCP 提供 Meerkat 工具。 |
| `packages/authbridge` | Go | **远程认证桥**：驱动 `omp` 与 `agy` 的登录、登出与 API 密钥存储，为议会与仓库问答提供 `/v1/auth` 路由。 |
| `config.example/` | YAML | 各组件共用的本地运行示例配置：`shared/`、`meerkat/`、`council/`、`qa/`，对接 `meerkat-e2e-*` 测试仓库。 |
| `scripts/prepare-omp-dir.sh` | sh | 按议会或仓库问答 `runtime.yaml` 的 `omp.profile` 建立命名 `omp` profile（`~/.omp/profiles/<名称>/agent`）：`scripts/prepare-omp-dir.sh <council\|qa> <config-root>`；登录凭据取自 `MEERKAT_OMP_CRED_DIR`，默认 `~/.omp/agent`。 |
| `deploy/` | Docker / Compose | 三个公共镜像 `meerkat-council`、`meerkat-qa`、`meerkat-web` 的 Dockerfile 与入口脚本（`deploy/images/`），以及自托管示例 `deploy/compose.yaml`。 |
| `mise.toml`、`scripts/ci.ts`、`.github/workflows/` | TOML / TypeScript / YAML | 持续集成与镜像发布：PR 门禁、合入后按变更选择的重检套件，以及 GHCR 发布。 |

## 相关仓库

| 仓库 | 语言 / 技术栈 | 在系统中的角色 |
|---|---|---|
| **`omp-dispatch`** | TypeScript | **交付协调与实现 Agent**：监听代码仓实现 Issue，驱动实现 Agent 编写代码与提交 PR，并在发起澄清提问时执行登记、转交与中止恢复。 |
| **[`mouriya-s-lab/meerkat-config`](https://github.com/mouriya-s-lab/meerkat-config)** | YAML / Docker | **部署实例配置**：集中存放议会、仓库问答、控制台与交付协调的实例配置文件与部署编排；模板见 [`meerkat-config-template`](https://github.com/mouriya-s-lab/meerkat-config-template)。 |
| **`komodo-apps`** | TOML / YAML | **线上编排部署**：订阅本仓库发布事件并将最新镜像部署到托管环境。 |
| **`meerkat-e2e-agenda` / `code` / `design`** | Go / Markdown | **端到端测试仓库群**：供本地开发与全链路验收演练议题评审、仓库检索、澄清提问与自动交付的测试目标仓库。 |

---

## 开发

在仓库根目录以工作区方式测试全部 Go 模块，或关闭工作区单独测试某个模块：

```sh
go test ./packages/agentrpc/... ./packages/omprpc/... ./packages/acprpc/... ./packages/authbridge/... ./services/council/... ./services/qa/...
(cd services/council && GOWORK=off go test ./...)
```

议会与仓库问答的本地运行步骤见各自的 README，控制台的构建与运行见 [`apps/console/README.md`](apps/console/README.md)。

---

## 持续集成

工具链由 [`mise`](https://mise.jdx.dev) 提供（`go`、`bun`、`yq`），所有任务都在 GitHub 托管的 runner 上运行：

| 任务 | 内容 | 运行时机 |
|---|---|---|
| `mise run check:pr` | CI 策略自测、Go 工作区 `-race` 测试、两个插件的 `bun test`、脚本语法检查 | 每个 PR 的唯一必过检查 `test`（`.github/workflows/pr.yml`，`ubuntu-24.04`） |
| `mise run check:go` | `check:pr` 加六个 Go 模块各自 `GOWORK=off` 的测试 | 合入后的 `go` 套件 |
| `mise run check:console` | `apps/console` 的 `nsh check` 与 `nsh test`，需要 `nsh` 与 Rust | 合入后的 `console` 套件（`macos-latest`） |
| `mise run check:containers` | 构建三个镜像，以真实容器验证凭据读取、持久认证目录、`/v1/health`、`/v1/auth/status`、`/v1/prewarms/{id}/rewarm` 与 web 代理路由，需要 Docker | 合入后的 `containers` 套件 |
| `mise run check` | `check:pr` 加独立模块测试与容器冒烟 | 本地完整重检 |

合入 `main` 或 `tree/**` 后，`.github/workflows/ci.yml` 用 `bun scripts/ci.ts plan` 按变更路径选择套件：只改文档时不跑重型套件，改动共享配置或未登记的路径时全部运行；`gate` 在任一被选套件未成功时失败。容器冒烟默认打包一页占位站点；`MEERKAT_WEB_SITE` 指向 `nsh package --target web` 的输出目录时打包真实站点。

## 容器镜像与自托管

`main` 的每次推送（只改 Markdown 的除外）由 `.github/workflows/release.yml` 构建并推送 `ghcr.io/mouriya-s-lab/meerkat-council`、`ghcr.io/mouriya-s-lab/meerkat-qa` 与 `ghcr.io/mouriya-s-lab/meerkat-web`，标签为提交的 7 位短 SHA 与 `latest`。三个镜像都推送后，它在环境 `meerkat` 上创建一个 GitHub Deployment，payload 列出三个镜像的短 SHA 引用，部署方订阅仓库的 `deployment` 事件即可跟随发布。

镜像不含凭据。每个凭据依次取自环境变量、`<变量>_FILE` 指向的文件、`/run/secrets` 下的同名 secret（Docker Compose 与 Swarm 的 `secrets` 即挂在这里）；变量与 `_FILE` 同时设置时容器拒绝启动。

| 变量 | 默认 secret | 使用者 |
|---|---|---|
| `GH_TOKEN` | `/run/secrets/meerkat_gh_token` | 议会 `daemon`、仓库问答、web（必需；须能读写议题与代码仓库和议题 Project，`gh` 的 token 用 `gh auth refresh -s project` 加上 Project 权限） |
| `MEERKAT_AUTH_TOKEN` | `/run/secrets/meerkat_auth_token` | 议会 `daemon`、仓库问答、web（操作员令牌，可选） |
| `COUNCIL_WEBHOOK_SECRET` | `/run/secrets/meerkat_council_webhook_secret` | 议会 `app`；写入 `council/runtime.yaml` 的 `app.webhookSecretFile` 所指路径 |

议会 `daemon` 与仓库问答把 `omp` 与 `agy` 的登录状态放在 `MEERKAT_AUTH_DIR`（默认 `/var/lib/meerkat-auth`）下的 `omp/` 与 `agy/`；把它挂成两者共用的持久卷，重建容器后登录仍在。登录、登出与 API 密钥在控制台的运行状况页完成。`runtime.yaml` 启用 `agy` 时，`agy.dataDir` 设为 `/var/lib/meerkat-auth/agy`。

配置目录挂在 `/config`，用 [`meerkat-config-template`](https://github.com/mouriya-s-lab/meerkat-config-template) 生成：模板的 `runtime.yaml` 已是容器内路径；`config.example/` 面向本机运行，不能直接挂进容器。[`deploy/compose.yaml`](deploy/compose.yaml) 在一台 Docker 主机上运行全部组件：`qa`（7410）、`council-daemon`（7421，网络别名 `daemon`）、`council-app`（7420，GitHub webhook 的 `POST /webhook`）与 `web`（8088）。相对路径以 `deploy/` 为基准：

```sh
git clone https://github.com/<owner>/<config-repo> deploy/meerkat-config
mkdir -p deploy/secrets
gh auth token > deploy/secrets/gh_token
openssl rand -hex 32 > deploy/secrets/auth_token
openssl rand -hex 32 > deploy/secrets/council_webhook_secret
MEERKAT_CONFIG_REPO=<owner>/<config-repo> docker compose -f deploy/compose.yaml up -d
```

`MEERKAT_CONFIG_DIR`、`MEERKAT_SECRETS_DIR` 改配置与凭据目录，`MEERKAT_CONFIG_REPO` 是 web 允许提交配置的仓库，`MEERKAT_DISPATCH_URL` 是 `omp-dispatch` 配置校验监听器的地址（默认 Docker 主机的 47593 端口）。

在本地构建镜像（构建上下文都是仓库根目录；web 镜像只打包已编译的站点）：

```sh
docker build -f deploy/images/meerkat-council/Dockerfile -t meerkat-council .
docker build -f deploy/images/meerkat-qa/Dockerfile -t meerkat-qa .
(cd apps/console && nsh package --target web -o /tmp/meerkat-web)
docker build -f deploy/images/meerkat-web/Dockerfile --build-context site=/tmp/meerkat-web/Meerkat -t meerkat-web .
```
