# MORNING REPORT — PCAS 具名子角色、岗位说明书、现场锚点、订单物流与六要素案卷

> **历史交付快照（2026-12-09，`f7692d97` 已合入 `main` 并上线）**
> 本报告保留 `feat/named-roles-orders-dossier-ux` 当次交付的实测与验收记录。后续版本已在此基础上完成全站 UI/UX 动线重构（`11689b2f`，将 `OrderTrackerStrip` / `ShopDirectory` / 页面展开式 `TaskDossierCard` 演进为 `TeamActivity`、统一项目墙、页头 `OriginLine` 与按需 `DossierSheet`）、预算精确拆分与 5 层 429 限流加固（`0b444fd1`）、统一模型与多联网搜索供应商池及实时连通测试（`a92f854b`–`aba09487` 及后续），以及 UX 控件与知识库人物画像摘要恢复（`7b33dfce`）。最新线上状态请以 [docs/status.md](docs/status.md) 为准。

原始分支：`feat/named-roles-orders-dossier-ux`（基于 `main` `06e55020`，现已合入 `main`）

---

## 一、已完成的核心需求与实测验收数据

### 1. 具名内化子角色 + 可读可改的《岗位说明书》（唯一前台总入口 + 可随时推门巡视）
- **核心架构**：新建领域包 `internal/workspace/roles` 与存储适配 `internal/postgres/statestore/roles_situation.go`，将「算力（Model Provider）」与「角色身份（Subagent Profile）」彻底解耦。
- **具名班子（6 位常驻核心角色 + 动态项目门店掌门人 + 区域态势经理）**：
  - `阿序 · 前台总管`（唯一总入口 `/`）、`执笔 · 方案与文档`、`司卷 · 档案与本体`（`/library`）、`驿使 · 情报与外联`（`/inputs`）、`度支 · 习惯与账房`（`/inputs?tab=sensors`）、`明察 · 质检与审计`（`/observe`），以及自动生成的 `<项目名> 掌门`（`/t/:id`）与 `<区域名> 经理`。
- **《岗位说明书》面板（`RolePlaybookSheet.tsx`）**：
  - 实时读取 `internal/prompts` 中的生产级底层系统 Prompt 原文与 SHA-256 哈希（零拷贝、零漂移）；
  - 展示职责、三层上下文配方、行为红线、近 7 天调用/缓存命中率/省钱统计；
  - 支持一键**自定义改名、改称呼、换工牌色标、设算力档位、增删“主人便签（Standing Rules）”**，并一键**推门进入对应角色工作区**。
- **单网关具名角色路由与 Prompt 缓存粘性（`internal/ai/router.go` + `internal/modelcall/gateway.go` + `internal/postgres/callstore/role_routing.go`）**：
  - 所有调用仍严格收敛于单一 `modelcall.Gateway`，不破坏 `interactiveBinding` 幂等哈希与 `workspace_agents` 权限隔离；
  - 支持按具名角色与单个项目门店掌门人（`shop:<uuid>`）配置的 `preferred_tier` / `preferred_provider` 自动路由，并按角色近 24 小时成功记录自动启用**同角色缓存粘性**以持续吃满 Prompt 缓存前缀折扣；
  - 当日预算撞红线（默认 80%）时无条件降级至最低成本/本地模型；每次路由档位、是否缓存粘性与中文决策理由均写入 `model_calls.actual_mode` 并透传至观察面板「订单物流」节点。
- **HTTP 接口**：`GET /v1/workspace/roles`、`GET /v1/workspace/roles/{key}`、`PUT /v1/workspace/roles/{key}`。

### 2. 「我是谁 · 我在哪 · 我在干什么」现场锚点 + 三层 Prompt 缓存架构与真实缓存省钱计量
- **数据库迁移 `069_roles_situation_and_cache_metrics.sql`**：新增 `role_profiles`、`owner_situation` 表，并在 `model_usage` 新增 `cached_input_tokens`、`cache_write_tokens`、`cache_savings`（带 savepoint 向后兼容旧版测试夹具）。
- **全协议真实缓存 Token 计量**：在 `internal/ai/provider.go` & `codex.go` 解析 OpenAI Chat (`prompt_tokens_details.cached_tokens`)、OpenAI Responses (`input_tokens_details.cached_tokens`)、Anthropic (`cache_read_input_tokens` / `cache_creation_input_tokens` 并对长系统提示词自动启用 `ephemeral` cache control) 与 Codex (`cachedInputTokens`)，精确计算缓存折扣与已省费用，一路透传至 `modelcall`、`callstore`、`usagelog`、`activitystore` 和前端。
- **三问现场锚点（`GET/PUT /v1/workspace/situation` + `SituationSheet.tsx`）**：
  - 自动融合 `me/` 画像、`assistant_requirements`、0-LLM 地理围栏信号、时区、全局交接单、活跃待办与主人手动锚定；
  - **L1（我是谁+全局守则）+ L2（门店/角色冻结快照）+ L3（此刻位置与焦点短尾）** 确定性分层；
  - 已接入 **前台秘书（`secretary/compose.go`）与副手/门店掌门（`deputy/request.go`）** 的真实模型上下文注入。

### 3. 快递/外卖式「订单物流追踪」+「区域经理与门店街」
- **后端领域与只读聚合**：`internal/workspace/orders` + `internal/postgres/activitystore/orders.go`，新增 `GET /v1/workspace/orders` 与 `GET /v1/workspace/shops`。
- **首页 (`/`)**：顶部「此刻现场条」+ 唯一总入口前台秘书 + 下方「实时订单追踪卡（4 段物流进度条 + 经手具名角色徽章 + 缓存命中省钱标签 + 一键进店/查物流/退单撤销）」+ 右侧「区域经理与项目门店街（0-LLM 确定性健康度与工作量简报）」。
- **观察面板 (`/observe?tab=orders`)**：全新「订单物流」主视角，提供垂直快递轨迹、**结算小票（未缓存原价 / Prompt 缓存减免 / 实付）**，并无缝打通你刚上线的 `068_model_call_payloads`（点击任意节点「查看完整包裹」直开 `CallPayloadSheet`）。

### 4. 每个任务的「六要素案卷」（时间 · 地点 · 人物 · 起因 · 经过 · 结果）
- **后端与前端**：`internal/workspace/dossier` + `GET /v1/workspace/items/{id}/dossier` + `TaskDossierCard.tsx`（嵌入 `/t/:id`）。
- 完整呈现 ⏰时间、📍地点（门店+关联地点+围栏）、👥人物（现实相关人 + 经手 AI 团队）、💡起因（触发原话/来源）、🚚经过（操作/副手/模型步骤/文档版本轨迹，支持一键看包裹 Payload）、🎯结果（交付文档、进度、卡点与一键撤销）。

### 实测验收结果（全部真实运行通过）
| 检查项 | 实测结果 |
|---|---|
| Go 静态检查 & 构建 | `make fmt-check` + `go vet ./cmd/... ./internal/...` + `make build`（`bin/pcas`）**100% 通过** |
| Go 全仓库非 Postgres 单元测试（`-race`） | **50+ 包全部通过**，包括 `internal/app` 全部架构边界护栏测试（无存储层中文、无存储层 Prompt 导入、无越权写表）与 `internal/ai` 缓存边界/溢出钳制测试 |
| 缓存稳定性属性测试（100 轮乱序+变时间） | `TestCachePrefixLayersStayByteStableAcrossShufflesAndTime` **100/100 轮 L1/L2 哈希字节级完全一致** |
| 500 笔订单压力测试 & 并发写测试 | `TestBuildOrdersHandles500OrderStressAndFiltering` + 12 并发 `UpsertRoleProfile` (`-race`) **通过** |
| 真实 pgvector PostgreSQL 集成测试（`-race`） | `TestRolesAndSituation`, `TestOrdersShopsAndSixElementDossier`, `TestModelCallPayloadInspection`, `TestSecretaryBehavior`, `TestDayActivity`, `TestUsage`, `TestPhase4Observe`, `TestPhase5Inputs`, `TestOntologyGovernance` **全部通过（11.0s）**，端到端实测 80% 缓存命中与真实付费省钱透传、跨 Owner 404 隔离、秘书与副手均收到现场锚点与门店便签 |
| 前端 Lint / TypeCheck / Build (Node 22) | `npm run lint`（0 error, 0 warning）+ `npm run type-check` + `vite build` **100% 通过** |
| Playwright 端到端 & 回归测试 | **39 / 39 全部通过（43.2s）**，覆盖新增 `team-roles-orders-dossier.spec.ts`（含 390px 移动端零横向溢出校验）以及 `observation-panel` / `phase5` / `settings-things-ux` 全量回归 |

---

## 二、自我对抗审查中主动发现并修复的坑

1. **真实 Postgres 捕获的 3 个 SQL 隐患**：
   - `project_handovers` 正文列名为 `body` 而非 `document`；`project_files` 外键列为 `project_id`；`expressed_at` 位于 `record_versions` 而非 `source_versions`；同一 SQL 中把 `$2` 同时作 `uuid` 与 `text` 比较会触发 PostgreSQL 类型推断报错。已全部修复并补充实库集成测试。
2. **副手/门店掌门人漏接现场锚点**：
   - 首轮实现只把「我是谁/我在哪/我在干什么 + 便签」接进了前台秘书；对抗审查发现副手（`deputy/request.go`）未接，已抽离共享事务函数 `statestore.ReadContextAnchorTx` 同步接入副手并加了真实集成测试证明。
3. **逆序撤销动作挑选漏洞**：
   - `dossier.BuildDossier` 原本取第一个可撤销动作；如果调用方按时间升序传参会错选最旧动作，触发 PCAS 逆序撤销冲突（`ErrNewerAction`）。已改为按最大 `CreatedAt` 选取最新可撤销动作并补了反例单测。
4. **订单查询全表扫描 `work_items` 性能隐患**：
   - `OrdersData` 原本拉取 Owner 全量 `work_items`，已优化为只拉取 `kind='project'` 与本批订单引用的 `id = ANY($2::uuid[])`，并放宽带筛选时的扫描窗口。
5. **移动端 390px 横向溢出 & 降级空响应崩溃**：
   - Playwright 回归抓到两处真实前端问题：① 顶栏新增「团队」按钮导致 390px 手机端略微溢出；② 旧测试对未 mock 的新接口返回 `{}` 导致 `situation.who.summary` 抛空指针。已收紧移动端顶栏尺寸、为 `.obs-tabs` 加上平滑横向滚动，并对所有新接口做了严格结构校验，39/39 E2E 全部转绿。

---

## 三、未验证项与待你拍板的决策点

1. **未运行的项**：
   - `internal/postgres` 全量 ~400 个历史集成测试单线程跑会超过 30 分钟默认超时（CI 平时用 `scripts/test-slices-local.sh` 拆 12 片并行）；本次已在独立 `pgvector:0.8.2-pg16-bookworm` 容器跑通了全部受影响与新增集成套件（11s 全绿），合并前建议跑一次 CI 的 12 分片全量集成校验。
   - 真实线上模型通道（Codex / 真实 Anthropic/OpenAI API）的实测缓存命中率需在合并部署后通过 `/observe?tab=orders` 观察真实流量验证。
2. **待你拍板的 1 个小决策**：
   - **默认团队中文名录**：当前默认名为 `阿序（前台总管）`、`执笔（方案与文档）`、`司卷（档案与本体）`、`驿使（情报与外联）`、`度支（习惯与账房）`、`明察（质检与审计）`——你随时可以在右上角「团队」里一键改成你顺口的名字，也可以直接调整默认常量。
