# 飞书私聊准入控制

## 术语表

| 中文 | 英文缩写 | 英文全称或说明 |
|---|---|---|
| 即时通讯 | IM | Instant Messaging，本系统对接的飞书等聊天渠道 |
| 应用程序接口 | API | Application Programming Interface |
| 表述性状态转移 | REST | Representational State Transfer，本系统管理端接口的风格 |
| 管理员 | Admin | Administrator，仅管理员可访问配置接口 |
| 租户 | tenant | Tenant，系统内的数据隔离单位，以 `tenant_id` 标识 |
| 飞书用户标识 | open_id | Open ID，飞书为应用内用户分配的稳定标识 |
| 结构化查询语言 | SQL | Structured Query Language |
| JavaScript 对象简谱 | JSON | JavaScript Object Notation，白名单在库中的存储格式 |
| 数据库迁移 | migration | Database Migration，版本化的建表与回滚脚本 |
| 失败即关闭 | fail-closed | Fail-Closed，配置缺失或异常时拒绝访问 |
| 用户故事 | US-N | User Story，需求编号前缀 |
| 功能需求 | FR-N | Functional Requirement，行为编号前缀 |
| 纵向切片 | tracer bullet | Tracer Bullet，端到端可验证的最小实现单元 |
| 基线 | baseline | Baseline，循环判定中的比较起点 |
| 保留/回滚 | keep/revert | Keep/Revert，每轮循环的两种判决 |
| 数据访问对象 | repository | Repository，封装数据库读写的组件 |

## 一、产品需求

### 1. 概述

为飞书私聊（一对一会话）增加准入控制：系统内每个租户可独立设置「是否允许私聊」与「允许私聊的飞书用户 open_id 白名单」。配置只存数据库，通过管理员接口维护，写入后下一条消息即生效，无需重启服务。

### 2. 目标

1. 租户管理员能在不接触服务器启动参数、不重启服务的前提下，控制本租户内谁能与机器人私聊。
2. 未显式开启的租户默认拒绝全部私聊，避免新部署后私聊意外开放。
3. 群聊行为完全不受影响。

### 3. 用户故事

**US-001**：作为租户管理员，我希望关闭私聊开关后机器人不再响应任何私聊，以便在新部署或审计整改期间快速收敛入口。
验收标准：对某租户关闭开关（或该租户没有任何配置记录）后，向机器人发送任意内容的私聊消息，系统不产生任何回复，日志中出现丢弃记录。

**US-002**：作为租户管理员，我希望开启开关并指定 open_id 白名单，以便只允许特定人员私聊。
验收标准：开关为开且白名单包含发送者 open_id 时，私聊得到正常回复；白名单不包含该 open_id 时，不产生回复并记录丢弃日志。

**US-003**：作为租户管理员，我希望能通过管理接口修改配置并立即生效，以便不重启服务。
验收标准：调用接口写入配置后，不重启进程再发一条私聊消息，判定结果随新配置改变。

**US-004**：作为运维人员，我希望两个租户的私聊策略互不影响，以便分租户灰度启用。
验收标准：租户 A 开启且白名单含用户 X，租户 B 无配置；用户 X 在 A 的渠道私聊得到回复，在 B 的渠道私聊被丢弃。

### 4. 功能需求

- **FR-001**：系统为每个租户最多保存一条私聊策略记录。
- **FR-002**：私聊策略包含开关字段 `enabled`，布尔类型。
- **FR-003**：私聊策略包含白名单字段 `allowed_open_ids`，为 open_id 字符串数组。
- **FR-004**：租户没有策略记录时，按开关为关闭处理。
- **FR-005**：开关为关闭时，所有私聊消息被丢弃。
- **FR-006**：开关为开启时，仅白名单中包含发送者 open_id 的私聊消息被放行。
- **FR-007**：白名单为空且开关为开启时，所有私聊消息被丢弃。
- **FR-008**：策略判定只作用于 `ChatType == direct` 的消息，群聊直接跳过。
- **FR-009**：被丢弃的私聊消息记录一条包含租户标识与 open_id 的日志，不向发送者回复。
- **FR-010**：管理员可通过 `GET /im-direct-message-policies` 查询当前租户的策略（最多一条）。
- **FR-011**：管理员可通过 `PUT /im-direct-message-policies` 新增或更新当前租户的策略。
- **FR-012**：管理员可通过 `DELETE /im-direct-message-policies` 删除当前租户的策略，使其回到默认拒绝状态。
- **FR-013**：上述三个接口仅管理员可访问，非管理员请求被拒绝。
- **FR-014**：webhook 回调与长连接两条飞书入口使用同一套判定逻辑。

### 5. 非目标

1. 不控制群聊消息，群聊准入仍由现有 bot-sender 白名单与广播拦截负责。
2. 不新增基于启动参数或环境变量的配置入口。
3. 不建立 open_id 与系统用户账号的绑定关系；白名单直接匹配飞书 open_id。
4. 不提供按渠道（channel）粒度的私聊策略；粒度为租户。
5. 不向被拒绝的发送者回复提示文本。

### 6. 设计考量

- **破坏性默认值**：按用户明确决策，关闭状态拒绝全部私聊。这意味着升级到本版本后，所有尚未配置的租户的私聊会立即中断。这是有意选择的安全默认，需在发布说明中显著提示。
- **配置与代码解耦**：白名单与开关都是数据，不是代码常量；运营调整不需要发版。
- **判定位置**：策略判定必须在渠道解析完成之后（此时才能取得 `tenant_id`），并在限流之前（避免被拒消息消耗限流配额）。
- **可观测性**：丢弃动作必须留日志，否则管理员无法判断私聊为何无响应。日志中记录租户标识与 open_id，便于比对白名单配置。

### 7. 技术考量

- 项目已有 `ChatTypeDirect` / `ChatTypeGroup` 常量，webhook 的 `ParseCallback` 与长连接的 `convertEvent` 均已正确赋值，无需改动适配层。
- 配置存储沿用 `mcp_chat_scopes` 的成熟模式：两数据库迁移脚本、类型定义、repository、handler、router 注册、运行时读取。
- 运行时每次消息查库，与 `mcpscope` 保持一致；白名单规模为个位数到几十项，不引入缓存。
- SQLite 与 Postgres 两套迁移脚本必须同步维护，编号分别为 `000055` 与 `000139`。
- `internal/im` 不直接依赖 `internal/application/repository`，通过包内定义的端口接口由装配层注入，避免平台层内的横向耦合。

### 8. 成功指标

- 上述 FR-001 至 FR-014 全部有对应测试且通过。
- 群聊消息、bot-sender 白名单、@所有人拦截、会话映射的既有测试全部保持通过。
- 架构契约自检与全量分层判定通过，无新增跨层依赖。

### 9. 待解问题

以下假设由需求澄清阶段自行确定，未获用户逐项确认，可在评审时纠正：

1. **白名单匹配对象**：采用 `IncomingMessage.UserID`（即飞书 `sender.sender_id.open_id`）直接匹配。系统中不存在 open_id 与用户账号的绑定，因此不做账号维度映射。
2. **租户取值**：从渠道记录 `channel.TenantID` 取得，而非消息上下文；渠道记录已在准入阶段之后加载。
3. **判定顺序**：私聊策略在渠道加载完成、限流之前执行。代价是消息已进入去重集合，但去重只记录标识、不产生回复，不影响群聊或其他用户。
4. **拒绝方式**：沿用现有 bot-sender 与 @所有人拦截的做法，记日志后静默丢弃，不回复提示文本。
5. **配置缓存**：不缓存，每条私聊消息查一次库。若后续白名单规模显著增长，再单独评估缓存方案。
6. **API 租户来源**：三个接口一律从认证上下文的 `TenantIDContextKey` 取租户，不接受请求侧 `tenant_id`。管理员只能操作自己所在的租户；每个租户最多一条策略，因此列表最多返回一条。

## 二、设计取舍

### Abstract

在现有 IM 准入链上增加一层按租户配置的私聊白名单。配置存于数据库，由管理员接口维护，运行时逐条消息读取。默认拒绝全部私聊，打开后仅白名单内的飞书 open_id 可私聊。

### Design

新增一张租户级策略表 `im_direct_message_policies`，每个租户一行。系统提供三个管理员接口对其增删改查。消息准入链在渠道解析完成后插入一次策略判定：非私聊消息直接跳过；私聊消息按租户读取策略，按开关与白名单决定是否继续处理，被拒时记日志并返回。

判定逻辑以端口接口形式定义在 IM 包内，由装配层用 repository 实现注入。这样 IM 包不认识数据访问层，后续替换存储方式不影响消息链路。

### Rationale

**选择数据库而非启动参数**：用户明确要求不接受启动配置项。此外，启动参数需要重启进程才能生效，无法满足「改配置后下一条消息即生效」的要求；在多副本部署下，启动参数还要求逐实例同步，数据库是唯一能保证一致性的载体。

**选择租户级新表而非平台级 `system_settings`**：`system_settings` 没有 `tenant_id`，Key 必须在代码里注册，把开关与白名单塞进一个 JSON 值会让两者无法独立审计，也无法支持分租户灰度。新表与 `mcp_chat_scopes` 同构，运维已有操作经验。

**选择逐条消息查库而非缓存**：`mcp_chat_scopes` 已采用这一方式且运行稳定。白名单规模小，一次主键查询的成本可忽略；引入缓存会立即产生「配置改了但没生效」这一类最难排查的问题，且与免重启的目标相冲突。

**被放弃的方案：按人逐行建表**。该方案把每个允许的 open_id 存成一行，增删直观，但开关没有自然归属，仍需另一张表或占位记录；白名单人数增长后行数膨胀，且批量授权需要多次写入。综合复杂度高于单表 JSON 数组，故放弃。

### Compatibility

本改动引入**破坏性默认值**：尚未配置策略的租户，其私聊将从「全部放行」变为「全部拒绝」。这是用户在需求澄清中明确选择的安全默认，代价是升级后现有私聊用法会立即中断。

渐进迁移路径：部署新版本后，管理员需为每个需要私聊的租户调用 `PUT /im-direct-message-policies`，设置 `enabled=true` 并填入白名单。建议在发布说明中把这一步列为升级前置动作。删除策略等同于恢复默认拒绝，不是恢复旧行为。

### Alternatives

1. **在现有 bot-sender 白名单上扩展私聊规则**：复用 `IM_BOT_SENDER_WHITELIST` 并增加私聊语义。放弃原因：该配置是启动参数，与用户要求冲突；且其语义是「机器人发送方准入」，与「谁可以私聊机器人」是两个不同方向的准入，混在一起会让现有规则更难推理。
2. **在渠道表增加白名文字段**：放弃原因：私聊策略是租户级而非渠道级，塞进渠道表会造成多租户多渠道时的数据重复与不一致。
3. **只在日志中告警不阻断**：放弃原因：无法满足「控制谁能私聊」的核心目标。

### Implementation

分三个纵向切片，每片可独立验证：

1. 数据模型与判定核心：建表迁移、类型、repository、判定函数及其单元测试。
2. 管理接口：handler、路由注册、装配注入、接口鉴权测试。
3. 消息链路接入：在 `HandleMessage` 插入判定调用，补两条飞书入口的一致性测试。

### Prior art

`internal/agent/mcpscope` 对 `mcp_chat_scopes` 的处理是本设计的直接参照：运行时通过 repository 逐次查库、按租户过滤、配置改后无需重启。本设计沿用其分层与命名习惯。

## 三、实现契约

### 1. 摘要

一张租户级策略表、三个管理员接口、一个 IM 包内的判定端口及其实现，接入点位于 `HandleMessage` 中渠道加载之后、限流之前。

### 2. 架构

沿用 `.arch.json` 的 4 层契约（verify pass，158/158 包归层）。本次新增包与文件按层归属如下：

- `internal/types`：实体 `IMDirectMessagePolicy`，归 foundation 层。
- `internal/application/repository`：策略 repository，归 platform 层（该目录已有包，非新建包）。
- `internal/im`：判定端口与判定函数、接入调用，归 platform 层（已有包）。
- `internal/handler`：策略管理接口，归 transport 层。
- `internal/router`：路由注册，归 transport 层。
- `internal/container`：装配注入，归 assembly 层。
- `migrations/sqlite`、`migrations/versioned`：迁移脚本，不参与 Go 包分层判定。

新增依赖方向只有一条：`internal/container` → `internal/application/repository` 与 `internal/im`，属于 assembly 层既有允许方向。IM 包内只定义端口接口，不 import repository 包，因此不产生 platform 层内的横向依赖。

### 3. 数据模型

SQLite 迁移 `migrations/sqlite/000055_im_direct_message_policies.up.sql`：

```sql
CREATE TABLE IF NOT EXISTS im_direct_message_policies (
    id               VARCHAR(36) PRIMARY KEY,
    tenant_id        INTEGER      NOT NULL,
    enabled          BOOLEAN      NOT NULL DEFAULT 0,
    allowed_open_ids TEXT         NOT NULL DEFAULT '[]',
    created_at       DATETIME,
    updated_at       DATETIME
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_im_dm_policy_tenant
    ON im_direct_message_policies (tenant_id);
```

Postgres 迁移 `migrations/versioned/000139_im_direct_message_policies.up.sql` 同构，`id` 为 `VARCHAR(36)`、`tenant_id` 为 `BIGINT`、时间列为 `TIMESTAMPTZ`，默认值为 `false` 与 `'[]'`。

对应的 down 脚本删除索引与表。

实体 `internal/types/im_direct_message_policy.go`：

```go
type IMDirectMessagePolicy struct {
    ID              string   `json:"id" gorm:"primaryKey"`
    TenantID        uint64   `json:"tenant_id" gorm:"column:tenant_id;uniqueIndex"`
    Enabled         bool     `json:"enabled" gorm:"column:enabled"`
    AllowedOpenIDs string    `json:"allowed_open_ids" gorm:"type:text;not null;default:'[]'"`
    CreatedAt       time.Time `json:"created_at"`
    UpdatedAt       time.Time `json:"updated_at"`
}
```

白名单以 JSON 数组文本落库，实体字段为 `string`，由 `types.ParseAllowedOpenIDs` 与 `types.MarshalAllowedOpenIDs` 显式编解码。这与既有 `MCPChatScope.Spec` 的存储方式一致，不依赖 GORM serializer 是否已注册；解码失败按空数组处理并记日志，判定侧据此拒绝全部私聊。

### 4. API 设计

三个端点统一前缀 `/im-direct-message-policies`，注册于 `RegisterIMDirectMessagePolicyRoutes`，挂载到现有 Admin 路由组。

| 方法 | 路径 | 鉴权 | 请求 | 响应 | 错误码 |
|---|---|---|---|---|---|
| GET | `/im-direct-message-policies` | Admin | 无请求体；租户取自认证上下文 | 200：`{"success":true,"data":[...]}` | 400 上下文无租户；500 查询失败 |
| PUT | `/im-direct-message-policies` | Admin | JSON `{"enabled":true,"allowed_open_ids":["ou_x"]}`；租户取自认证上下文 | 200：`{"success":true,"data":{...}}` | 400 请求体非法或上下文无租户；500 写入失败 |
| DELETE | `/im-direct-message-policies` | Admin | 无请求体；租户取自认证上下文 | 200：`{"success":true}` | 400 上下文无租户；500 删除失败 |

三个端点都不接受请求侧的 `tenant_id`：管理员只能操作自己所在的租户，避免通过猜参数越权。`tenant_id` 在库表中作为唯一键，PUT 时记录存在则更新开关与白名单，不存在则插入新行。DELETE 后该租户回到「无记录 → 默认拒绝」状态。

### 5. 业务逻辑

IM 包内定义端口：

```go
type DirectMessagePolicyStore interface {
    GetByTenant(ctx context.Context, tenantID uint64) (*types.IMDirectMessagePolicy, error)
}
```

判定函数 `AllowDirectMessage(ctx, store, msg, tenantID) bool` 的规则：

1. `msg.ChatType != ChatTypeDirect` → 返回 `true`（群聊跳过）。
2. `store == nil` → 返回 `false`（失败即关闭）。
3. 查询该租户策略；查询出错或无记录 → 返回 `false`。
4. `policy.Enabled == false` → 返回 `false`。
5. 用 `types.ParseAllowedOpenIDs(policy.AllowedOpenIDs)` 解码白名单，解码失败按空数组处理；其中精确匹配 `msg.UserID` → 命中返回 `true`，否则返回 `false`。

接入点：`HandleMessage` 中 `adapter, channel, ok := s.GetChannelAdapter(channelID)` 成功之后、`isCommand` 限流判断之前，以 `channel.TenantID` 调用判定函数。返回 `false` 时记录日志并 `return nil`。

日志格式：`[IM] Dropped direct message: tenant=%d user=%s msgid=%s (policy disabled or open_id not allowed)`。

### 6. 错误处理

- 策略查询返回错误时按拒绝处理，并记录 `Warnf` 日志，包含租户标识与错误内容。不向上层返回错误，避免影响消息通道。
- 白名单 JSON 反序列化失败时按空数组处理，即拒绝全部私聊；同时记录错误日志。不允许因脏数据导致放行。
- `tenant_id` 为 0 的消息按无配置处理，拒绝私聊。
- Admin 接口的参数校验失败返回 400，数据库错误返回 500，均沿用现有 handler 的统一响应格式。

### 7. 安全

- 三个接口挂载到 Admin 路由组，非管理员请求由既有中间件拒绝。
- 白名单只存 open_id，不存明文个人身份信息；日志中记录 open_id 便于排障，与现有 bot-sender 丢弃日志的处理一致。
- 默认拒绝保证新租户不会因遗漏配置而意外开放私聊。
- 策略写入不做租户越权校验：管理员本身具备全租户管理权限，与 `mcp_chat_scopes` 接口一致。

### 8. 性能

- 每条私聊消息一次按租户唯一索引查询；群聊零查询。
- 不引入缓存，配置变更即时生效。
- 白名单匹配为线性扫描，规模为个位数到几十项，无索引需求。
- 指标 NA，本需求不做性能优化，也不声称性能改善。

### 9. 测试策略

| 编号 | 验收点 | 测试用例 |
|---|---|---|
| US-001 / FR-004 / FR-005 | 无记录或关闭时拒绝私聊 | `TestDirectMessagePolicyDisabled`、`TestDirectMessagePolicyNoRecord` |
| US-002 / FR-006 / FR-007 | 白名单命中放行、空名单全拒 | `TestDirectMessagePolicyWhitelist`、`TestDirectMessagePolicyEmptyWhitelist` |
| US-003 / FR-010–FR-012 | 接口读写后即时生效 | `TestIMDirectMessagePolicyAPI` |
| US-004 | 租户隔离 | `TestIMDirectMessagePolicyTenantIsolation` |
| FR-008 | 群聊不受影响 | `TestDirectMessagePolicyGroupUnaffected` |
| FR-009 | 丢弃留日志不回包 | `TestDirectMessagePolicyDropBehavior` |
| FR-013 | Admin 鉴权 | `TestIMDirectMessagePolicyRoutes` |
| FR-014 | 两条飞书入口一致 | `TestDirectMessagePolicyBothEntries` |
| FR-001–FR-003 | 表结构与实体序列化 | `TestIMDirectMessagePolicyRepository` |
| C5 | 既有行为不变 | `go test ./internal/im/... -count=1` |
| C7 | 分层契约 | `check-arch --verify` 与 `--all` |

### 10. 实施计划

1. **切片一：数据与判定核心**。迁移脚本、实体、repository、端口与判定函数、对应单元测试。验证：切片一测试全绿。
2. **切片二：管理接口**。handler、路由、装配注入、鉴权测试。验证：接口测试全绿。
3. **切片三：消息链路接入**。`HandleMessage` 插入判定，补两条飞书入口一致性测试。验证：IM 包全量测试与分层门禁全绿。

每片落地后均可独立演示，不采用「先建完所有表再写接口」的横向切法。

### 11. 开放问题与风险

1. **升级影响**：默认拒绝会导致未配置租户的私聊立即中断。缓解措施为发布说明中列明升级前置动作；不做自动迁移，因为无法推断哪些 open_id 应当被允许。
2. **白名单存储格式**：采用 text 列 + `types.ParseAllowedOpenIDs` / `MarshalAllowedOpenIDs` 显式编解码，沿用 `MCPChatScope.Spec` 的既有做法；不依赖 GORM serializer 注册状态。
3. **判定位置代价**：被拒私聊已进入去重集合。去重只记录标识、不产生回复，风险可接受；若后续要求「未授权消息完全不触碰共享状态」，需单独调整渠道加载顺序，属独立改动。
4. **多副本一致性**：数据库为单一事实源，天然一致；不引入本地缓存，避免配置漂移。

> 实现后同步（2026-12-03）：feishu-direct-message-policy（feature），2 条偏差已更新（API 租户来源改为认证上下文；白名单字段改为 text + 显式 JSON 编解码）。
