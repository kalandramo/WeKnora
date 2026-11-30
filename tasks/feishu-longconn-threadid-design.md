# 飞书长连接话题会话隔离修复 · 设计文档

> 代码基线：`watsons-rebase@08261ab53`。本文件是活文档，代码引用只留路径与符号，不写行号。

## 术语表

| 中文 | 英文缩写 | 英文全称或说明 |
|---|---|---|
| 产品需求文档 | PRD | Product Requirements Document；本需求不单独产出 PRD |
| 用户故事 | US | User Story |
| 功能需求 | FR | Functional Requirement |
| 应用程序接口 | API | Application Programming Interface |
| 软件开发工具包 | SDK | Software Development Kit |
| 长连接 | Longconn | 飞书长连接收消息通道，基于 WebSocket |
| 回调通道 | Webhook | 飞书 HTTP 事件推送通道 |
| 话题标识符 | ThreadID | 平台侧话题标识；本方案取飞书 `omt_` 话题 ID |
| 根消息标识符 | RootID | 飞书 `root_id`，话题首条消息的消息 ID |
| 消息标识符 | MessageID | 飞书 `message_id`，单条消息的 ID |
| 入站消息 | IncomingMessage | WeKnora IM 统一入站消息结构 |
| 渠道会话映射 | ChannelSession | IM 消息到 WeKnora 会话的映射实体 |
| 会话模式 | SessionMode | `user` / `thread` 两种会话键策略 |
| 访问控制列表 | ACL | Access Control List；此处指机器人发送方白名单 |
| 基础层 | foundation | `.arch.json` 四层中的最内层 |
| 平台层 | platform | `.arch.json` 四层中的业务能力层，`internal/im` 归此层 |
| 传输层 | transport | `.arch.json` 四层中的接入层 |
| 装配层 | assembly | `.arch.json` 四层中的启动装配层 |
| 门禁 | gate | go-gate，构建、静态检查、测试与分层判定的统称 |
| 标识符 | ID | Identifier |
| 即时通讯 | IM | Instant Messaging |
| 超文本传输协议 | HTTP | Hypertext Transfer Protocol |
| 分布式版本控制系统 | Git | 版本控制工具 |
| 变基 | rebase | Git rebase，将本分支提交重放到上游基线之上的操作 |
| 验收标准 | C-N | Criteria，阶段 0 定义的可执行验证条目 |
| JavaScript 对象简谱 | JSON | JavaScript Object Notation |
| 模板引擎 | Helm | Kubernetes 包管理器，用于渲染部署清单 |
| Slack 协作平台 | Slack | 海外企业级团队沟通平台（产品名） |
| Mattermost 协作平台 | Mattermost | 开源团队消息平台（产品名） |

---

# 第一部分：产品需求（做什么 / 为什么）

## 1. 概述

修复飞书长连接渠道在话题群中两个独立话题上下文串线的问题：长连接路径收到飞书事件后构造 `IncomingMessage` 时从未设置 `ThreadID`，导致渠道即使切到 `thread` 会话模式，会话解析也会因 `ThreadID` 为空而回退到 `user` 模式，同一群同一人的所有话题共用同一个会话。

## 2. 目标

- 长连接路径全部四种消息类型（文本、文件、图片、帖子）构造的 `IncomingMessage.ThreadID` 非空比例达到 100%。
- `thread` 模式下，两个不同话题 ID 的消息解析出两个不同的 `ChannelSession`；同一话题 ID 的消息复用同一个 `ChannelSession`。
- `user` 模式的会话键与行为保持不变，既有测试全部通过。
- 定制能力清单新增「簇 J」，记录本次改动与升级注意事项。

## 3. 用户故事

**US-001**：作为运维人员，我希望飞书长连接渠道切到 `thread` 模式后，话题群里两个独立话题的上下文互不干扰。
验收标准：构造两条 `ChatID` 相同、`ThreadID` 分别为 `omt_A` 与 `omt_B` 的入站消息，会话解析返回两个不同的 `ChannelSession.ID`；**在浏览器中验证**渠道配置页可将 `session_mode` 设为 `thread`，保存后回读值仍为 `thread`。

**US-002**：作为群内用户，我希望同一话题内连续提问能共享上下文。
验收标准：两条 `ThreadID` 均为 `omt_A` 的消息解析出同一个 `ChannelSession.ID`，第二条消息不新建映射记录。

**US-003**：作为存量渠道使用者，我希望未切到 `thread` 模式的渠道行为完全不变。
验收标准：`user` 模式下传入带 `ThreadID` 的消息，会话键仍由平台、用户、群、租户、智能体构成，不含话题维度；`internal/im` 既有测试全部通过。

**US-004**：作为升级维护者，我希望在升级指南里能看到本次定制，避免 rebase 时丢失或被重复应用。
验收标准：`watsons定制能力清单-升级指南.md` 中存在「簇 J」章节，含改动文件、提交哈希占位说明与升级检查项。

## 4. 功能需求

**FR-001**：`convertEvent` 在 `incoming` 非空时统一写入 `ThreadID`。

**FR-002**：长连接 `ThreadID` 优先取飞书事件的 `thread_id`（`omt_` 格式）。

**FR-003**：当 `thread_id` 为空时，`ThreadID` 回退为 `message_id`，保证非空。

**FR-004**：上述赋值覆盖 `text`、`file`、`image`、`post` 四种消息类型。

**FR-005**：`IncomingMessage.ThreadID` 的飞书字段说明更新为 `thread_id` 优先、`message_id` 回退，并注明与webhook回调通道的口径差异。

**FR-006**：webhook 回调通道的 `ThreadID` 口径保持 `root_id` 优先、`message_id` 回退，不做同步修改。

**FR-007**：`watsons定制能力清单-升级指南.md` 新增簇 J 章节。

**FR-008**：新增长连接转换测试，覆盖四种消息类型的 `ThreadID` 取值与回退分支。

**FR-009**：新增会话解析测试，覆盖话题隔离与 `user` 模式不回归。

## 5. 非目标

- 不修改 webhook 回调通道的话题 ID 口径。
- 不改变新建飞书渠道的默认会话模式，仍为 `user`。
- 不迁移已存在的 `ChannelSession` 记录与历史上下文。
- 不改动机器人发送方白名单（`IM_BOT_SENDER_WHITELIST`）与 @所有人拦截逻辑。
- 不改动MCP群聊授权机制。

## 6. 设计考量

- 用户已确认话题 ID 采用飞书原生 `omt_`，而非与 webhook 一致的 `root_id`。该选择与飞书话题语义一致，但两条接入通道对同一话题会生成不同会话键。
- 同一渠道不会同时启用长连接与webhook回调通道，因此口径差异在单渠道内可控；切换接入通道时会话连续性会中断，该代价写入兼容性章节与待解问题。
- 默认会话模式保持 `user`，修复只提供「可正确隔离」的能力，不强制改变存量渠道行为；需要隔离的渠道由运维手动切换。

## 7. 技术考量

- `IncomingMessage` 已定义 `ThreadID` 字段，无需新增结构或数据库字段。
- `resolveThreadSession` 遇到空 `ThreadID` 会打印告警并回退到 `resolveUserSession`，这是本次串线的直接触发点，不做修改。
- `convertEvent` 是四种消息类型的统一收口，且已持有飞书原始消息与构造后的 `incoming`，适合单点赋值。
- 飞书长连接 SDK 的消息结构已包含 `ThreadId` 字段，历史日志也确认事件携带 `thread_id`，无需升级依赖。
- 会话解析在 `thread` 模式下把 `ThreadID` 纳入限流与在途键，取值变化会同时影响这两类键，但不影响 `user` 模式。

## 8. 成功指标

- 阶段 0 定义的 C1–C5 全部通过验证。
- 生产日志不再出现 `Thread mode but ThreadID is empty` 告警。
- 话题群内两个话题的回复内容互不引用对方历史消息。

## 9. 待解问题

- **假设 A（用户已确认）**：采用 `omt_` 话题 ID；webhook 回调通道保持 `root_id`，因此同一话题跨接入通道会产生两个会话。是否后续统一 webhook 口径，本需求不决定。
- **假设 B**：`thread_id` 为空时回退 `message_id`。若飞书话题首条消息本身带 `thread_id`，回退只作用于非话题消息，此时每条消息独立成会话，符合现有 `thread` 模式语义。
- **假设 C**：新建渠道默认 `user`，需在部署说明中明确写出「切 `thread` 才生效」，否则用户会误以为修复自动生效。
- **假设 D**：簇 J 的实现与提交哈希在实现阶段回填，设计阶段只列计划。
- **待定**：已存在的 `user` 模式会话不迁移；历史上下文无法按话题拆分，若需要保留应另立需求。

---

# 第二部分：设计取舍（为什么选这条）

## Abstract

在飞书长连接的 `convertEvent` 单点补写 `ThreadID`：优先取事件的 `thread_id`（`omt_`），为空时回退 `message_id`；四种消息类型一次覆盖，webhook 回调通道不动。

## Design

1. `convertEvent` 现有的 `if incoming != nil` 分支已统一处理机器人发送方标记，在同一分支内追加 `ThreadID` 赋值。
2. 取值顺序：`ptrStr(msg.ThreadId)` → 为空则 `messageID`。`messageID` 已在函数上方求得，无需重复解析。
3. 四个 `convert*Event` 子函数签名与内部实现保持不变，避免把平台字段层层透传。
4. 更新 `internal/im/adapter.go` 中 `IncomingMessage.ThreadID` 的飞书字段注释，使说明与实现一致。
5. 新增两类测试：长连接转换测试断言 `ThreadID` 取值与回退；会话解析测试断言话题隔离与 `user` 模式不回归。
6. 在定制能力清单中新增簇 J，说明改动文件、与簇 G/上游的冲突关系、升级检查项。

## Rationale

**为什么在 `convertEvent` 单点赋值，而不是改四个子函数**：四个 `convert*Event` 各自返回 `IncomingMessage`，逐个加参数或逐个赋值需要改四处签名、四处调用，且未来新增消息类型时容易再次遗漏。`convertEvent` 已经是对所有消息类型的唯一收口，单点赋值的遗漏面为零。

**为什么选 `omt_` 而不是 `root_id`**：用户明确选择飞书原生话题 ID。`root_id` 是话题首条消息的消息 ID（`om_`），语义上是「回复链的根消息」而非「话题实体」；`omt_` 是平台分配给话题的标识，与飞书话题群的一对一关系更稳定。

**被放弃的方案：`root_id` 优先、回退 `message_id`**。它能让长连接与webhook回调通道对同一话题生成相同会话，兼容性最好；但用户已明确选择 `omt_`，且 `root_id` 在非话题消息上为空、回退后仍与webhook口径不一致——兼容性收益只在话题内成立。该方案记录在此，避免后来者重复争论。

**被放弃的方案：给四个 `convert*Event` 增加 `threadID` 参数**。改动文件面更大，且每新增一种消息类型都要改签名；与「单点收口」的现有结构相反。

## Compatibility

- **会话键变化**：从本改动生效起，长连接 `thread` 模式下的会话键由 `omt_` 构成。此前因 `ThreadID` 为空而回退到 `user` 模式生成的会话映射不会被删除，也不会自动迁移；切换模式后同一话题会新建会话，历史上下文不再可见。
- **接入通道差异**：webhook回调通道仍用 `root_id`，长连接用 `omt_`。同一渠道从webhook切到长连接（或反向）后，同一话题的会话不连续。建议在切换接入通道前完成当前话题的关键问答，或接受上下文重置。
- **`user` 模式不受影响**：`resolveSession` 只在 `thread` 模式读取 `ThreadID`，限流与在途键同样只在 `thread` 模式纳入话题维度。
- **渐进迁移路径**：先在需要话题隔离的渠道上切换 `session_mode=thread` 并观察；确认会话按话题分裂后，再推广到其他渠道。需要回退时移除单点赋值即可恢复原有 fallback 行为，已产生的会话映射可保留或由运维清理。

## Alternatives

| 方案 | 做法 | 取舍 |
|---|---|---|
| A：`root_id` 优先（已放弃） | 与webhook回调通道同口径 | 跨通道会话连续，但话题标识是消息 ID，用户已否决 |
| B：`thread_id`（`omt_`）优先（选用） | 事件字段直接映射 | 贴合飞书话题语义；与webhook口径不同，跨通道会话断裂 |
| C：双字段并存（已放弃） | 新增字段分别保存两种 ID | 需要改会话键与结构，超出本次修复范围，收益不明确 |

## Implementation

1. 修改 `internal/im/feishu/longconn.go` 的 `convertEvent`，在 `incoming != nil` 分支追加 `ThreadID` 赋值。
2. 更新 `internal/im/adapter.go` 的 `IncomingMessage.ThreadID` 注释。
3. 在 `internal/im/feishu/longconn_test.go` 增加转换测试；在 `internal/im/session_resolution_test.go` 增加会话解析测试。
4. 运行 `go test ./internal/im/... -count=1` 与 go-gate 门禁（含 `--require-arch`）。
5. 更新 `watsons定制能力清单-升级指南.md` 新增簇 J；实现阶段回填提交哈希。

## Prior art

- webhook回调通道在 `internal/im/feishu/adapter.go` 已有 `root_id` 优先、`message_id` 回退的实现，本次沿用其「保证非空」的处理思路，只替换取值来源。
- Slack 与 Mattermost 适配器已在 `IncomingMessage.ThreadID` 注释中记录各自话题标识口径，本次按同样方式补充飞书说明。

---

# 第三部分：实现契约（怎么建）

## 摘要

单点修改长连接事件转换，补写已有字段；无新增 API、无新增数据表、无新增依赖。实施分支已确认为 `watsons-rebase`，与本文档核对基线一致。

## 架构

本次新建全局契约 `.arch.json`：四层（foundation / platform / transport / assembly），50 条包前缀，`verify` 通过，158/158 个包归层。本次改动涉及 `internal/im` 与 `internal/im/feishu`，均归 platform 层；不新增包，不新增跨层依赖边。`internal/im` 层内方向基线存于 `.dev/intra-before.txt`，结论为无双向依赖、无需细分。

## 数据模型

无新表、无迁移。`IncomingMessage.ThreadID` 保持现有字段，飞书取值语义调整为 `thread_id` 优先、`message_id` 回退。`ChannelSession.ThreadID` 保持现有列，写入值来源改变；不清理历史记录。

## API 要点

无新增端点，无请求响应字段或错误码变化。渠道配置 `session_mode` 端点保持接受 `user` / `thread`；本修复不改变默认值，只让 `thread` 模式在长连接下真正生效。

## 业务逻辑

`convertEvent` 构造出 `incoming` 后：

```
threadID = ptrStr(msg.ThreadId)
if threadID == "":
    threadID = messageID
incoming.ThreadID = threadID
```

`resolveSession` 的分派、`resolveThreadSession` 的空值回退、`resolveUserSession` 的键构造均保持不变。

## 错误处理

`thread_id` 与 `message_id` 同时为空时 `ThreadID` 仍为空，由 `resolveThreadSession` 既有告警和回退路径处理，本改动不新增错误码或静默降级分支。单测覆盖 `thread_id` 为空、`message_id` 存在的回退场景。

## 安全

不改动发送方 ACL 与 @所有人拦截；`ThreadID` 只参与会话键、限流键和在途键，不参与任何授权判定，因此不放宽也不收紧现有权限。

## 性能

无性能诉求，流程指标为空，全程不作「性能提升」表述。改动只增加一次字符串指针读取与一次空值判断。

## 测试策略

| 需求 | 覆盖方式 | 验证命令 |
|---|---|---|
| US-001 / FR-002 / FR-004 | `internal/im/feishu/longconn_test.go` 断言四种消息类型的 `ThreadID` 等于事件 `thread_id` | `go test ./internal/im/feishu/... -run 'TestConvertEventThreadID' -count=1` |
| US-001 / FR-003 | 同一测试文件中的回退用例，断言 `thread_id` 为空时取 `message_id` | 同上 |
| US-001 / FR-009 | `internal/im/session_resolution_test.go` 的 `TestResolveThreadSessionFeishuTopicIDs` 断言不同 `ThreadID` 解析出不同 `ChannelSession.ID` | `go test ./internal/im/... -run 'TestResolveThreadSession' -count=1` |
| US-002 / FR-009 | 同一测试文件断言相同 `ThreadID` 复用同一映射 | 同上 |
| US-003 / FR-009 | `internal/im/session_resolution_test.go` 断言 `user` 模式键不含话题维度 | `go test ./internal/im/... -count=1` |
| FR-005 / FR-006 | 代码评审核对字段注释与webhook回调通道实现未被改动 | `git diff -- internal/im/adapter.go internal/im/feishu/adapter.go` |
| FR-007 | 核对升级指南簇 J 存在且含冲突与升级检查项 | `grep -n '簇 J' watsons定制能力清单-升级指南.md` |
| C4 / C5 | 架构自检与可执行范围门禁 | `python <skills_root>/go-gate/scripts/check-arch.py --root . --verify --all`；`go vet ./internal/im/...`。全量 `go build ./...` / `go vet ./...` 在 Windows 因 duckdb cgo 缺 pthread 与 `sqlite3.h` 缺失不可执行，按用户决定不跑完整测试，留 Linux CI 补验 |

## 实施计划

1. 前置：修复基线遗留测试问题——`longconn_test.go` 中 4 处旧签名调用补 `botOpenID`；`session_resolution_test.go` 的 `file://` URI 改用 `filepath.ToSlash`。不修则包无法编译或测试无法运行。
2. 单点写入 `ThreadID` 与字段注释更新（同一提交）。
3. 增加长连接转换测试与会话解析测试（同一提交或紧随其后）。
4. 运行定向单测、IM 包静态检查与架构门禁，确认 C1–C5；全量构建交 Linux CI。
5. 更新升级指南簇 J，提交哈希见 `.dev/results.tsv` 的 keep 行。
6. 按 dev 流程阶段 7 对账本文档与实现；不推送、不合并。

## 开放问题与风险

- 飞书话题首条事件是否始终携带 `thread_id` 需在实现阶段用真实事件验证；若不携带，回退规则会使首条消息与后续回复落入不同会话。该风险通过回退用例与现网日志观察兜底。
- 长连接 SDK 的消息字段为指针类型，必须使用已有 `ptrStr` 辅助函数读取，避免解引用空指针。
- 切换接入通道造成的会话断裂无法在数据层自动修复，需在部署说明中明确告知运维。

> 实现后同步（2026-11-30）：feishu-longconn-threadid（feature），3 条偏差已更新。
