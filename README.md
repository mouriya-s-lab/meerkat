<img src="apps/console/assets/icon.svg" alt="Meerkat" width="64" align="right" />

# Meerkat

Meerkat 是一套以 GitHub 仓库与 GitHub Project 为唯一状态源的多 Agent 软件项目管理与自动交付系统。本仓库按组件分层收纳 Meerkat 的全局控制台、议会、意图守护群，以及它们共用的 Agent 运行时（`omp`、`agy acp`）客户端与远程认证包，各组件在各自目录下独立构建。

---

## 为什么需要 Meerkat

当多 Agent 协作从“单次写代码”延伸到“需求审议、架构决策、跨仓库检索与持续交付”时，工程实践通常会撞上两个失效极端：

1. **常驻会话的上下文腐化**：传统多 Agent 方案往往让守护进程维持长生命周期会话，靠群聊或消息总线协调所有事务。随着读取的代码、设计文档与历史讨论不断累积，上下文被迫反复压缩（compact），Agent 会逐渐遗忘原始业务约束、偏离角色边界，甚至需要额外部署“巡检 Agent”去监督其他 Agent 是否罢工或越权。
2. **纯无状态查询的读取爆炸**：若为了消除上下文污染而改成彻底的“即用即丢”，每次审议议题或回答编码工人的疑问都要从零扫描代码库与设计书，不仅 Token 成本与首字延迟居高不下，针对代码与文档设计的外部向量记忆库也极难保持行级精确度。

Meerkat 通过重新划分状态归属与会话生命周期来解开这一矛盾：**所有业务状态落盘到 GitHub，所有行动会话用完即毁，唯有代码与设计认知通过“预热基座 + 会话分叉（Fork）”维持半有状态复用。**

---

## 核心机制

```mermaid
flowchart LR
  Human["人类"] -->|"提交人类议题"| GH[("GitHub 仓库群 & Project")]
  Human -->|"观测全局 / 预热基座 / 修改配置"| Dashboard["Meerkat 控制台"]
  GH -->|"议题与依赖事件"| Council["meerkat-council\n无状态议会"]
  GH -->|"实现工单事件"| Dispatch["omp-dispatch\n交付协调与编码工人"]
  Council <-->|"事实代读 (Fork 基座)"| Guardians["meerkat-guardians\n半有状态意图守护群"]
  Dispatch <-->|"决策询问 (中止工人并转交)"| Guardians
  Guardians -->|"直接答复 / 替换工单 / 升级为新议题"| GH
  Council -->|"发布决议 / 拆解实现子 Issue"| GH
  Dashboard -->|"只读聚合状态 / 联合校验并提交配置"| GH
  Dashboard <-->|"健康 / 队列 / 会话日志 / 重建队列 / 重试审议 / 远程登录"| Council
  Dashboard <-->|"健康 / 基座 / 会话日志 / 重新预热 / 远程登录"| Guardians
```

### 1. GitHub 即唯一数据库，行动会话一次性运行

系统不设私有业务数据库。议程议题（Agenda Issue）、多席位表决记录、守护者答复、实现工单（Implementation Issue）以及任务间的阻塞关系，全部以 GitHub Issue、结构化评论标记与 Project 字段的形式持久化。

无论是议会审议还是守护者答复，外部守护进程每次只针对单个任务拉起全新的无头会话：默认运行 `omp --mode rpc`，席位或基座的模型写作 `agy/<modelId>[:<effort>]` 时改由 Antigravity 的 `agy acp` 运行。会话通过配套插件或 MCP 工具锁死完成条件（如提交决策表、投出选票、返回代码事实或答复工单）——未调用目标工具前不允许提前停止，调用成功后进程立即销毁。由于不存在跨任务的常驻对话，角色不会因上下文堆积而失真，也彻底省去了内部治理与巡检席位。

### 2. 半有状态意图守护：预热基座与 `--fork` 缓存复用

议会席位专注方案审议与投票，不直接翻阅庞大的业务代码库；编码工人在执行工单时遇到未决的设计边界，也不自行揣测意图。所有针对代码仓、设计仓与工具链定制仓的深度读取，均收口到独立的**意图守护群（`meerkat-guardians`）**：

- **预热基座（Base Session）**：守护进程按“守护者 × 仓库 × 模型”预先启动无头会话，通读目标仓库的结构、入口与设计规范后挂起就绪。
- **代读分叉（Proxy Read）**：议会席位需要核对某处实现或设计事实时，守护进程从对应模型的就绪基座直接 `--fork` 出子会话。子会话天然继承基座已建立的仓库认知并命中大模型 Prompt Cache，交回带精确文件与行号出处的事实后即刻销毁。
- **缓存命中遥测**：议会与意图守护群随会话列表上报 Token 用量与 Prompt Cache 命中率，控制台在会话表与基座卡片上展示命中率，并提示分叉降级的基座。
- **分级决策询问（Decision Ask）**：编码工人发起询问时，守护进程按问题复杂度（简单或复杂档位）从对应基座分叉出查询会话。属于既有设计边界内的问题由守护者直接回复原工单，或新建工单替换旧工单；涉及跨模块或产品级取舍的问题，则由守护者自动提炼并升级为议会的新议题。

### 3. DAG 议题调度、多席位制衡与人类议题抢占

**议会（`meerkat-council`）** 不设人工优先级字段，而是根据议题间的 `Blocked by` 关系构建有向无环图（DAG），自动找出前置条件已清零的就绪议题并召集临时审议小组：

- **四席位分工**：起草席负责拆解决策表（明确改什么、改哪里、怎么改及取舍）；独立技术审查席投赞成票或附可复现反例投反对票；原始意图守护席专门核对方案是否违背人类意图（拥有引用人类原话的一票否决权）；终局仲裁席对“分歧属于技术问题还是意图偏差”做分类裁决。
- **人类议题抢占**：人类在系统外直接提交的**人类议题（Human Issue）**拥有最高抢占权。一旦人类议题进入队列，议会立即中断所有在审的普通议题，优先审议人类议题；定案后，被人类决议推翻的旧议题直接标记为已取代（`Superseded`），未受波及的议题则从中断处恢复审议。
- **自动拆解交付**：决议通过后，议会自动在对应的目标代码仓库创建实现子 Issue，并在正文中注入指向该仓库工作目录的 `omp-dispatch` 启动链接。

### 4. 询问即中止的编码工人生命周期

**工人群（`omp-dispatch`）** 仅面向目标代码仓中的实现子 Issue 工作，无需阅读冗长的议会辩论过程。当工人在实现途中遇到需求歧义或架构阻塞并发起询问时，交付协调器将问题转交意图守护群，并**当场终止该工人会话**——既避免工人在等待期间空转消耗额度，也防止其带着未经确认的假设继续写代码。待守护者答复或议会决议落回 Issue 后，再按策略唤醒或重建工人完成 PR 交付。

### 5. 远程登录与人工控制

议会与意图守护群通过 `/v1/auth` 提供 `omp` 供应商与 `agy` 账号的远程登录、登出与 API 密钥存储。控制台在运行状况页按凭据库展示登录状态并发起登录与登出；在议题页、概览与命令面板中可请求**重建队列**与**重试审议**。

守护进程的操作员令牌由环境变量 `MEERKAT_AUTH_TOKEN` 配置：macOS 控制台从自身环境读取，Web 端由反向代理注入。

---

## 仓库布局

根目录不放 `go.mod` 或 `Cargo.toml`：每个组件是一个独立的 Go 模块或 Cargo 项目，Go 模块之间由根目录的 `go.work` 组成工作区。

| 路径 | 语言 / 技术栈 | 在系统中的角色 |
|---|---|---|
| [`apps/console`](apps/console/README.md) | TypeScript（TSX）+ Rust（NSH 0.9 `nshm` 模块） | **全局控制台**：TSX 界面配合随应用编译的 Rust 模块 `ext/meerkat-native`，打包为 macOS 原生风格应用与 Web 静态站点；聚合展示 GitHub 与各守护进程状态，提供待办告警、议题 DAG、表决矩阵、实现时间线、精简决策日志与缓存命中率、基座预热、队列重建与审议重试、`omp`/`agy` 远程登录，以及结构化表单形式的多端配置联合校验提交。 |
| [`services/council`](services/council/README.md) | Go + TypeScript | **议会守护进程与 `omp` 插件**：接收 GitHub Webhook，维护议题 DAG 队列，按轮次召集无头 `omp` 或 `agy acp` 席位执行起草、投票、仲裁、修订与实现子 Issue 发布。 |
| [`services/guardians`](services/guardians/README.md) | Go + TypeScript | **意图守护进程与 `omp` 插件**：管理 `omp` 或 `agy acp` 预热基座会话，通过会话分叉服务议会代读请求与工人决策询问。 |
| `packages/agentrpc` | Go | **运行时抽象**：`omprpc` 与 `acprpc` 共同实现的会话运行接口与 MCP 工具集定义。 |
| [`packages/omprpc`](packages/omprpc/README.md) | Go | **`omp` 运行时**：无头 `omp --mode rpc` 客户端与目标守持会话循环（`omprpc`）、确定性假 omp（`fakeomp`）及其测试桩二进制 `fake-omp`。 |
| `packages/acprpc` | Go | **`agy acp` 运行时**：通过 ACP 驱动 Antigravity `agy` 会话，并以 MCP 提供 Meerkat 工具。 |
| `packages/authbridge` | Go | **远程认证桥**：驱动 `omp` 与 `agy` 的登录、登出与 API 密钥存储，为议会与意图守护群提供 `/v1/auth` 路由。 |
| `config.example/` | YAML | 各组件共用的本地运行示例配置：`shared/`、`meerkat/`、`council/`、`guardians/`，对接 `meerkat-e2e-*` 测试仓库。 |
| `scripts/prepare-omp-dir.sh` | sh | 按议会或意图守护群的 `runtime.yaml` 建立 `omp` 运行目录：`scripts/prepare-omp-dir.sh <council\|guardians> <config-root>`；登录凭据（`agent.db`、`models.yml`）取自 `MEERKAT_OMP_CRED_DIR`，默认 `~/.omp/agent`。 |
| `deploy/` | Docker / Compose | 三个公共镜像 `meerkat-council`、`meerkat-guardians`、`meerkat-web` 的 Dockerfile 与入口脚本（`deploy/images/`），以及自托管示例 `deploy/compose.yaml`。 |
| `mise.toml`、`scripts/ci.ts`、`.github/workflows/` | TOML / TypeScript / YAML | 持续集成与镜像发布：PR 门禁、合入后按变更选择的重检套件，以及 GHCR 发布。 |

## 相关仓库

| 仓库 | 语言 / 技术栈 | 在系统中的角色 |
|---|---|---|
| **`omp-dispatch`** | TypeScript | **交付协调与编码工人群**：监听代码仓实现 Issue，驱动工人编写代码与提交 PR，并在工人发起询问时执行登记、转交与中止恢复。 |
| **[`mouriya-s-lab/meerkat-config`](https://github.com/mouriya-s-lab/meerkat-config)** | YAML / Docker | **部署实例配置与镜像构建**：集中存放议会、守护、控制台与交付协调的配置文件、Komodo Stack 定义及镜像发布脚本，镜像从本仓库的 `origin/main` 构建；模板见 [`meerkat-config-template`](https://github.com/mouriya-s-lab/meerkat-config-template)。 |
| **`meerkat-e2e-agenda` / `code` / `design`** | Go / Markdown | **端到端测试仓库群**：供本地开发与全链路验收演练议题审议、基座代读、工单询问与自动交付的测试目标仓库。 |

---

## 开发

在仓库根目录以工作区方式测试全部 Go 模块，或关闭工作区单独测试某个模块：

```sh
go test ./packages/agentrpc/... ./packages/omprpc/... ./packages/acprpc/... ./packages/authbridge/... ./services/council/... ./services/guardians/...
(cd services/council && GOWORK=off go test ./...)
```

议会与意图守护群的本地运行步骤见各自的 README，控制台的构建与运行见 [`apps/console/README.md`](apps/console/README.md)。

---

## 持续集成

工具链由 [`mise`](https://mise.jdx.dev) 提供（`go`、`bun`、`yq`），所有任务都在 GitHub 托管的 runner 上运行：

| 任务 | 内容 | 运行时机 |
|---|---|---|
| `mise run check:pr` | CI 策略自测、Go 工作区 `-race` 测试、两个插件的 `bun test`、脚本语法检查 | 每个 PR 的唯一必过检查 `test`（`.github/workflows/pr.yml`，`ubuntu-24.04`） |
| `mise run check:go` | `check:pr` 加六个 Go 模块各自 `GOWORK=off` 的测试 | 合入后的 `go` 套件 |
| `mise run check:console` | `apps/console` 的 `nsh check` 与 `nsh test`，需要 `nsh` 与 Rust | 合入后的 `console` 套件（`macos-latest`） |
| `mise run check:containers` | 构建三个镜像，以真实容器验证凭据读取、持久认证目录、`/v1/health`、`/v1/auth/status` 与 web 路由，需要 Docker | 合入后的 `containers` 套件 |
| `mise run check` | `check:pr` 加独立模块测试与容器冒烟 | 本地完整重检 |

合入 `main` 或 `tree/**` 后，`.github/workflows/ci.yml` 用 `bun scripts/ci.ts plan` 按变更路径选择套件：只改文档时不跑重型套件，改动共享配置或未登记的路径时全部运行；`gate` 在任一被选套件未成功时失败。容器冒烟默认打包一页占位站点；`MEERKAT_WEB_SITE` 指向 `nsh package --target web` 的输出目录时打包真实站点。

## 容器镜像与自托管

`main` 的每次推送（只改 Markdown 的除外）由 `.github/workflows/release.yml` 构建并推送 `ghcr.io/mouriya-s-lab/meerkat-council`、`ghcr.io/mouriya-s-lab/meerkat-guardians` 与 `ghcr.io/mouriya-s-lab/meerkat-web`，标签为提交的 7 位短 SHA 与 `latest`。三个镜像都推送后，它在环境 `meerkat` 上创建一个 GitHub Deployment，payload 列出三个镜像的短 SHA 引用，部署方订阅仓库的 `deployment` 事件即可跟随发布。

镜像不含凭据。每个凭据依次取自环境变量、`<变量>_FILE` 指向的文件、`/run/secrets` 下的同名 secret（Docker Compose 与 Swarm 的 `secrets` 即挂在这里）；变量与 `_FILE` 同时设置时容器拒绝启动。

| 变量 | 默认 secret | 使用者 |
|---|---|---|
| `GH_TOKEN` | `/run/secrets/meerkat_gh_token` | 议会 `daemon`、意图守护群、web（必需；须能读写议题与代码仓库和议题 Project，`gh` 的 token 用 `gh auth refresh -s project` 加上 Project 权限） |
| `MEERKAT_AUTH_TOKEN` | `/run/secrets/meerkat_auth_token` | 议会 `daemon`、意图守护群、web（操作员令牌，可选） |
| `COUNCIL_WEBHOOK_SECRET` | `/run/secrets/meerkat_council_webhook_secret` | 议会 `app`；写入 `council/runtime.yaml` 的 `app.webhookSecretFile` 所指路径 |

议会 `daemon` 与意图守护群把 `omp` 与 `agy` 的登录状态放在 `MEERKAT_AUTH_DIR`（默认 `/var/lib/meerkat-auth`）下的 `omp/` 与 `agy/`；把它挂成两者共用的持久卷，重建容器后登录仍在。登录、登出与 API 密钥在控制台的运行状况页完成。`runtime.yaml` 启用 `agy` 时，`agy.dataDir` 设为 `/var/lib/meerkat-auth/agy`。

配置目录挂在 `/config`，用 [`meerkat-config-template`](https://github.com/mouriya-s-lab/meerkat-config-template) 生成：模板的 `runtime.yaml` 已是容器内路径；`config.example/` 面向本机运行，不能直接挂进容器。[`deploy/compose.yaml`](deploy/compose.yaml) 在一台 Docker 主机上运行全部组件：`guardians`（7410）、`council-daemon`（7421，网络别名 `daemon`）、`council-app`（7420，GitHub webhook 的 `POST /webhook`）与 `web`（8088）。相对路径以 `deploy/` 为基准：

```sh
git clone https://github.com/<owner>/<config-repo> deploy/meerkat-config
mkdir -p deploy/secrets
gh auth token > deploy/secrets/gh_token
openssl rand -hex 32 > deploy/secrets/auth_token
openssl rand -hex 32 > deploy/secrets/council_webhook_secret
MEERKAT_CONFIG_REPO=<owner>/<config-repo> docker compose -f deploy/compose.yaml up -d
```

`MEERKAT_CONFIG_DIR`、`MEERKAT_SECRETS_DIR` 改配置与凭据目录，`MEERKAT_CONFIG_REPO` 是 web 允许提交配置的仓库，`MEERKAT_DISPATCH_URL` 是 omp-dispatch 配置校验监听器的地址（默认 Docker 主机的 47593 端口）。

在本地构建镜像（构建上下文都是仓库根目录；web 镜像只打包已编译的站点）：

```sh
docker build -f deploy/images/meerkat-council/Dockerfile -t meerkat-council .
docker build -f deploy/images/meerkat-guardians/Dockerfile -t meerkat-guardians .
(cd apps/console && nsh package --target web -o /tmp/meerkat-web)
docker build -f deploy/images/meerkat-web/Dockerfile --build-context site=/tmp/meerkat-web/Meerkat -t meerkat-web .
```
