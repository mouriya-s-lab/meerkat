# meerkat-qa

`meerkat-qa` 是 [Meerkat](../../README.md) 多 Agent 软件项目管理与自动交付系统中的**半有状态仓库问答服务**（Go 守护进程 + TypeScript `omp` 插件）。它集中承载对业务代码库、设计文档与 `omp` 工具链定制仓的深度只读理解，对外服务议会席位的**仓库检索（Lookup）**与实现 Agent 的**澄清提问（Question）**。

---

## 为什么采用“半有状态”架构

在多 Agent 自治研发闭环中，议会（[`meerkat-council`](../council/README.md)）在评审议题时需要核对现有代码实现与设计规范，实现 Agent（由 `omp-dispatch` 调度）在执行工单遇到歧义时需要请求架构或需求澄清。围绕“如何让 Agent 读懂仓库并回答问题”，常规做法面临两难：

1. **全有状态长会话的上下文退化**：若让一个常驻会话持续接收所有查询，随着翻阅的文件与问答轮次增加，上下文很快触发压缩（compact），早期建立的模块边界与代码行号认知随之模糊，后续回答的质量不可逆转地滑坡。
2. **纯无状态即读即丢的成本爆炸**：若每次查询都拉起空白会话从头搜索仓库，相同的主干代码与设计文档会被反复读取成百上千次，Token 消耗与响应延迟均无法承受；而外挂向量检索库难以满足代码调用链与结构化契约的行级核对要求。

`meerkat-qa` 以**预热会话（Prewarm Session）+ 预热会话分叉（`omp --fork`）**实现半有状态复用：把高成本的“通读仓库、建立全局索引认知”收敛到一次性的预热会话中；此后每一次外部查询都直接从就绪预热会话分叉出一次性子会话——既原样继承预热上下文并命中大模型 Prompt Cache，又确保每次查询用完即毁、彼此严格隔离。

---

## 核心机制与会话生命周期

```mermaid
flowchart LR
  subgraph Prewarms["预热会话 (按 问答角色 × 仓库 × 模型)"]
    Prewarm["Prewarm Session\n通读仓库后挂起就绪"]
  end

  Council["meerkat-council\n议会评审席位"] -->|"发起仓库检索 (POST /v1/lookups)"| Lookup["仓库检索会话 (Lookup Fork)\n继承预热会话 Prompt Cache"]
  Dispatch["omp-dispatch\n交付协调器 (已中止提问的实现 Agent)"] -->|"转交澄清提问 (simple / complex)"| Question["澄清提问会话 (Question Fork)\n按仓库与复杂度分档路由"]

  Prewarm -.->|"omp --fork"| Lookup
  Prewarm -.->|"omp --fork"| Question

  Lookup -->|"返回带文件与行号出处的事实"| Council
  Question -->|"1. 直接回复原实现 Issue"| GH[("GitHub 仓库群 & Project")]
  Question -->|"2. 新建替代工单并标记旧工单 Superseded"| GH
  Question -->|"3. 升级为议会方案议题 (Proposal)"| GH
```

### 1. 预热会话与增量同步（Prewarm Sessions）

服务按配置中的“问答角色 × 目标仓库 × 模型”维护独立的预热会话。预热会话在首次启动（尚无就绪会话文件）或操作员通过 [Meerkat 控制台](../../apps/console/README.md) 手动发起**重新预热（Rewarm）**时运行，通读目标分支后落盘就绪。

- 当远端分支出现新提交时，分叉出的子会话会基于最新工作目录与增量变更文件清单作答；服务持续观测分叉补读比例、变更文件数与分支是否分叉，并据此评估新鲜度（`fresh` / `incremental` / `rewarm_recommended` / `stale`），支持手动或按策略冷却后自动重新预热。
- 当问答角色的系统提示词、工具集、模型或运行时配置发生变更时，对应预热会话会标记为 `stale` 并给出原因。
- 若一次重新预热中途失败或超时，之前已就绪的旧预热会话继续保留并正常服务后续分叉请求，不会造成仓库问答能力中断。

### 2. 面向议会席位的仓库检索（Lookups）

议会席位自身只读议程仓库，不直接接触业务代码。当席位在起草决策表、寻找反对票反例或仲裁分类争议需要核对代码与设计事实时，通过 `POST /v1/lookups` 向仓库问答服务发起仓库检索请求。

服务根据请求仓库与模型定位对应问答角色的就绪预热会话，分叉出一次性仓库检索会话。该会话仅负责检索并交回带精确文件路径与行号出处的客观事实，不做主观方案表决，完成后立即销毁。

### 3. 面向实现 Agent 的分级澄清提问（Questions）

实现 Agent 在执行工单途中遇到未决问题并发起澄清提问后，会被交付协调器当场终止，提问经 `POST /v1/questions` 交由仓库问答服务按目标仓库路由给对应的问答角色，并根据提问档位（`simple` 或 `complex`）选择对应模型的预热会话分叉出提问会话。提问会话审阅问题与仓库现状后，通过以下三种动作之一将结论直接写回 GitHub：

1. **直接回复（Reply）**：问题在现有设计文档或代码边界内已有明确答案，直接在原实现 Issue 下追加结构化回复评论。
2. **新建工单取代（Replace）**：原实现 Issue 的前提假设有误或范围需要拆改，在同一代码仓库创建附带 `omp-dispatch` 启动链接的新实现子 Issue，并将原工单关闭、状态置为已取代（`Superseded`）。
3. **升级为议会方案议题（Escalate）**：问题超出局部实现范畴、涉及跨模块架构或需求取舍，在议程仓库创建方案议题（`Kind=Proposal`、`Proposer=QA`）并登记至 GitHub Project，交由 [`meerkat-council`](../council/README.md) 召集多席位评审表决。

### 4. 完成工具门禁与 Prompt Cache 一致性

所有预热、仓库检索与澄清提问会话均在无头 RPC 模式下运行同一个 TypeScript 插件（`plugin/index.ts`），并使用同一个命名 `omp` profile。模型与系统提示词只在启动预热会话时指定，分叉会话直接继承；工具由 profile 配置 `qa/omp/config.yml` 统一限制为只读，`qa.yaml` 的 `tools` 只作用于 `agy` 会话。会话之间仅通过环境变量（`MEERKAT_KIND`、`MEERKAT_COMPLETION_TOOLS`、`MEERKAT_META` 等）区分类型与完成条件，因此分叉与预热会话的提示词和工具保持一致，可以复用大模型的 Prompt Cache。在会话成功调用当前类型的完成工具之前，插件与服务端通过**完成工具门禁**拦截结束事件并提示继续执行，直至完成或达到会话超时上限。

---

## 组成

本目录提供 `meerkat-qa` 守护进程与 `omp` 插件；与议会共用的 `agentrpc`、`omprpc`、`acprpc`、`authbridge` 客户端包位于 [`packages/`](../../packages/)。

| 路径 | 说明 |
|---|---|
| `cmd/meerkat-qa/`、`internal/` | 仓库问答 HTTP 服务：管理预热会话生命周期、预热会话分叉调度、GitHub 未决澄清提问恢复、配置预校验与运行器鉴权接口。 |
| `plugin/` | 无头 `omp` 扩展插件：注册 `meerkat_prewarm_ready`、`meerkat_return_facts`、`meerkat_reply`、`meerkat_replace`、`meerkat_escalate` 完成工具，并执行完成工具门禁与 GitHub 幂等写入。 |
| 仓库根目录的 `config.example/qa/`、`scripts/prepare-omp-dir.sh` | 与议会、控制台共用的本地运行示例配置（对接 `meerkat-e2e-*` 测试仓库）与 `omp` profile 初始化脚本。 |

---

## 本地运行与测试

运行依赖 Go、`omp`、`gh`（需已登录，通过 `GH_TOKEN` 向服务与插件提供 GitHub 读写权限）、`yq`（v4）以及 `~/.omp/agent/` 下已配置的模型凭据。

以下命令在仓库根目录执行：

```sh
export GH_TOKEN=$(gh auth token)
mkdir -p /Users/mouriya/Ext/work/meerkat-qa-local
cp -R config.example /Users/mouriya/Ext/work/meerkat-qa-local/config
scripts/prepare-omp-dir.sh qa /Users/mouriya/Ext/work/meerkat-qa-local/config
cd services/qa
go run ./cmd/meerkat-qa --config-root /Users/mouriya/Ext/work/meerkat-qa-local/config
```

`scripts/prepare-omp-dir.sh qa <config-root>` 会将配置中的 `qa/omp/config.yml` 写入 `omp.profile` 指定的命名 profile（`~/.omp/profiles/meerkat-qa/agent`），并软链本机 `~/.omp/agent/` 的模型凭据库与自定义提供商定义。

在本目录（`services/qa`）运行单测与构建：

```sh
GOWORK=off go test -race -count=1 ./...
GOWORK=off go build ./cmd/meerkat-qa
(cd plugin && bun test)
```
