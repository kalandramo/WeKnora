# 飞书流式输出结构化改造（折叠思考 + 工具汇总）

> 状态：代码已实现并通过构建 / vet / 纯逻辑测试，尚未 `git commit`。
> 范围：`internal/im/`（飞书专属路径），非飞书平台行为零改动。

---

## 一、背景与痛点

飞书流式卡片当前把**思考过程铺平展示、默认不折叠**，导致：

1. 思考过程较长时卡片被拉得很长，阅读体验差；
2. 最终回答阶段**看不到工具调用次数与调用详情**，用户无法判断"AI 到底调了哪些工具、花了多久"。

参考对象：**明堂（mingtang，`D:\code\tj\cmd\mingtang`）** 在飞书流式展示上的做法——思考折叠、工具调用汇总清晰。

目标：参考明堂设计，优化 WeKnora 在飞书的流输出体验，增强可读性；尽量**小改动、低影响面**。

---

## 二、方案设计

### 2.1 三区域卡片（核心）

把原来"单元素流式 markdown"的卡片，拆成三个由 `element_id` 独立寻址的区域，复用飞书 CardKit 的 `streaming_mode` 按 `element_id` 增量更新：

| element_id         | 类型        | 作用                                   | 默认状态        |
| ------------------ | ----------- | -------------------------------------- | --------------- |
| `stream_thinking_panel` → `stream_thinking` | `collapsible_panel` + 内嵌 `markdown` | 思考过程，可折叠，避免卡片过长 | `expanded: false`（默认收起） |
| `stream_tools`     | `markdown`  | 工具进度（流式）+ 末尾汇总（收尾）      | 空              |
| `stream_answer`    | `markdown`  | 流式 / 最终回答，置顶展示               | 空              |

`streamingElementID` 保留为 `streamAnswerElemID`，以兼容老的 `UpdateStreamContent` 单元素路径。

### 2.2 可选接口隔离（影响面圈死在飞书）

- 新增可选接口 `StructuredStreamSender`（`internal/im/adapter.go`）：
  - `UpdateStructuredStream(ctx, incoming, streamID, render)` —— 推送中间帧（三区域分别写各自元素）；
  - `FinalizeStructuredStream(ctx, incoming, streamID, render)` —— 推送收尾帧（答案 + 工具汇总，思考区保持已推送内容）。
- 仅飞书 adapter 实现该接口。
- `service.go` 通过类型断言分流：

  ```go
  if ss, ok := streamer.(StructuredStreamSender); ok {
      // 结构化三区域路径（飞书）
      ...
      return
  }
  // 其余平台继续走老的 UpdateStreamContent 单元素路径
  ```

- **未实现该接口的钉钉 / Slack / Telegram / Mattermost / WeCom / Web 等**：完全走原有逻辑，**零改动、行为不变**。

### 2.3 工具调用可观测性

- `IMToolStep` 新增字段 `DurationMs int64`；在 `service.go` 两处 `EventAgentToolResult` 回调里从事件层 `AgentToolResultData.Duration` 落库（`step.DurationMs = data.Duration`）。
- `FormatIMToolLine` 改造：
  - 完成后带状态前缀：`[完成] ` / `[失败] `（执行中无前缀）；
  - 末尾追加耗时：`imToolDurationLabel` —— `<1000ms` 显示 `xxxms`，否则 `x.xxs`。
  - 示例：`[完成] 搜索关键词：「文明、策略」 · 找到 5 个匹配片段，来自 2 个文档 · 1.20s`
- 新增 `FormatIMToolSummary(steps)`：统计可见工具步骤的总数、成功 / 失败、累计耗时，输出一行汇总：
  - 有失败时：`共调用 3 个工具 · 成功 2 · 失败 1 · 耗时 2.30s`
  - 全成功时：`共调用 3 个工具 · 全部成功 · 耗时 2.30s`
  - 无可见步骤时返回 `""`。

### 2.4 兼容性：静默思考策略

`IM_STREAM_HIDE_THINKING` 开启时走 quiet-thinking：`BuildIMStructuredRender` 直接返回仅含 `Answer` 的 `IMStreamRender`，thinking / tools 区域被抑制——结构化路径与老路径表现一致。

---

## 三、改动清单

| 文件 | 改动说明 |
| ---- | -------- |
| `internal/im/adapter.go` | 新增 `IMStreamRender` 结构体与可选接口 `StructuredStreamSender`。 |
| `internal/im/think.go` | 新增 `BuildIMStructuredRender`（三区域拆分，兼容 hideThinking）、`formatAgentRenderThinking`、`formatQARenderThinking`。 |
| `internal/im/tool_display.go` | `IMToolStep` 加 `DurationMs`；`FormatIMToolLine` 加状态前缀 + 耗时后缀；新增 `imToolDurationLabel`、`FormatIMToolSummary`。 |
| `internal/im/service.go` | ① 两处 `EventAgentToolResult` 回调落 `DurationMs`；② `flush()` 内接入 `StructuredStreamSender` 分支（含 `cleanIMContent` 清洗）；③ 收尾 `FinalizeStream` 改为按是否实现接口分流。 |
| `internal/im/feishu/adapter.go` | 常量改为三元素 ID；`feishuStreamState` 加 `regionContent` 幂等缓存；`buildStreamingCardJSON` 重写为三区域（`collapsible_panel` + 顶层 `expanded: false`）；新增 `UpdateStructuredStream` / `FinalizeStructuredStream` / `updateStreamElement`（内容未变则跳过 CardKit 请求）；`SendStreamChunk` 保留为 `UpdateStreamContent` 别名。 |
| `internal/im/feishu/longconn_test.go` | **修复仓库既有 bug**：`convertEvent(RegionFeishu, event)` 补第三参。 |
| `internal/im/tool_display_test.go` | 更新 `TestFormatIMToolLine_grepPatterns` 断言以适配新的 `[完成]` 前缀。 |
| `internal/im/feishu/region_test.go` | 适配三区域卡片结构（原断言期望 1 个 element）；修正 `Summary.Content` 的 JSON tag（`summary` → `content`，此前该断言长期"假通过"）；新增 `collapsible_panel` 与 `expanded:false` 断言。 |
| `internal/im/feishu/stream_summary_test.go`（新增） | 收尾摘要取自答案区域（结构化路径）与回退旧内容缓冲（旧路径）两条路径的覆盖。 |
| `internal/im/structured_stream_test.go`（新增） | 4 个纯函数测试：`TestBuildIMStructuredRenderAgent`、`TestBuildIMStructuredRenderHideThinking`、`TestFormatIMToolLineStatusAndDuration`、`TestFormatIMToolSummary`。 |

> 注：`helm/templates/app.yaml`、`helm/values.yaml` 的未提交变更属于仓库既有状态，与本次 IM 改动无关。

改动规模：`internal/im/` 下 7 个文件 **+310 / −22** 行，新增 1 个测试文件。

---

## 四、影响面与兼容性

- **非飞书平台**：类型断言不命中，行为与改造前完全一致，无回归风险。
- **飞书老路径**：`UpdateStreamContent` / `SendStreamChunk` 保留为兼容入口，未删除。
- **飞书新卡片**：基于既有 CardKit 2.0 + `streaming_mode`，复用已有的 `cardkitUpdateElement` 与 `nextSeq()`；单卡 `seq` 共享单调自增，通过 `regionContent` 缓存做幂等跳过，降低无谓的 CardKit 往返。

---

## 五、风险点

1. **`collapsible_panel` 在 `streaming_mode` 下的兼容性**：飞书官方对 "streaming_mode + collapsible_panel 折叠块按 `element_id` 增量更新" 这一组合的支持度需实卡确认。用户已拍板"直接全量实施"并承担该风险；**需在飞书真实卡片上验证**：折叠块默认是否收起、能否按 `element_id` 正常更新、收尾后是否保持折叠。
2. **多区域共享 `seq`**：单卡所有区域共用一个单调递增 `seq`，`updateStreamElement` 已通过 `state.mu` 保护 + `nextSeq()` 保证顺序；逻辑自洽，但实卡确认一次更稳妥。
3. **整仓构建环境**：整仓 `go build ./...` 受本机 CGO 工具链缺失影响（`sqlite-vec` 缺 `sqlite3.h`、`duckdb` 链接缺 `pthread`）无法跑通，**与本次改动无关**；`internal/im/...` 单独构建已证明改动自洽。

### 代码评审遗留项（不阻断，但需部署时确认）

以下为评审中确认存在、当前**未修复**的行为差异，建议部署后重点验证：

1. **收尾时 thinking 区域不刷新**：`FinalizeStructuredStream` 有意不更新 thinking 区域（内容已在流式期间推送）。若整轮思考为空，卡片中该折叠块会保留初始占位文案 "💭 正在思考..."，不会被清空。
2. **`flush()` 结构化分支提前 `return`，跳过了 `holdbackCutoff` 截断与 `ShouldPushStreamFrame` 节流**：思考/工具区域不含未闭合的 markdown 引用，实际影响很小；但答案区域未做"半截引用"保护，极端情况下可能渲染出未闭合的图片/链接标记（`resolveMarkdownImages` 会做二次校验，实际风险低）。

### 已在评审阶段修复

1. **收尾摘要取不到答案文本**（原遗留项 1）：`EndStream` 原先用 `state.content` 生成聊天列表摘要，而该字段仅由旧路径 `UpdateStreamContent` 写入；结构化路径走 `updateStreamElement`，只更新 `state.regionContent`，导致飞书会话列表摘要停留在 "正在思考..."。已修复为**优先取答案区域内容（`regionContent[stream_answer]`），回退旧的 `state.content`**，旧路径行为不变。新增 `internal/im/feishu/stream_summary_test.go` 覆盖两条路径。

---

## 六、验证结论

| 验证项 | 命令 / 范围 | 结果 |
| ------ | ----------- | ---- |
| 编译 | `go build ./internal/im/...` | ✅ exit 0 |
| 静态检查 | `go vet ./internal/im/...` | ✅ exit 0 |
| IM 包测试 | `go test ./internal/im/` | ✅ ok |
| 飞书子包测试 | `go test ./internal/im/feishu/` | ✅ ok |
| 受影响纯逻辑测试 | `go test ./internal/im -run 'TestBuildIMStructuredRender\|TestFormatIMToolSummary\|TestFormatIMToolLine\|...'` | ✅ 12 项全 PASS |

测试覆盖：新增 `BuildIMStructuredRender`（agent / hideThinking 两态）、`FormatIMToolLine` 状态与耗时、`FormatIMToolSummary`；`region_test.go` 覆盖三区域结构与 collapsible 默认折叠。

### 代码评审发现并已修复

评审阶段发现 `internal/im/feishu` 子包存在 2 个测试失败（此前只验证了 `internal/im` 包，未覆盖子包），均已修复：

1. **`TestBuildStreamingCardJSON_PlaceholderFollowsRegion`** —— 卡片由 1 个 element 改为 3 个，原断言 `len(elements) != 1` 失败。已重写为校验三区域结构，并顺带修正 `Summary.Content` 的 JSON tag（`json:"summary"` → `json:"content"`，此前该断言长期取不到值而"假通过"），新增 collapsible `folded:true` 断言。
2. **`TestConvertEventKeepsAtAllAlongsideSenderType`** —— `convertEvent` 第三参为 `botOpenID`，原补参 `""` 导致群聊消息被"未 @ 机器人"校验丢弃、返回 nil。已按 `longconn_test.go` 既有写法补入 `MentionedType:"bot"` 的 mention 并传 `ou_bot`。

> 关于 `convertEvent`：HEAD 版本的该测试文件**无法编译**（`not enough arguments in call to convertEvent`），属仓库既有缺陷；本次一并修复至可编译且语义正确。

---

## 七、待办 / 后续

- [ ] `git commit`（用户当前选择暂不提交，保持本地未提交状态）。
- [ ] 部署后在飞书实卡验证：折叠块默认折叠、按 `element_id` 增量更新、工具汇总行位置与文案、会话列表摘要是否显示最终答案。
- [ ] 若实卡发现 `collapsible_panel` + `streaming_mode` 不兼容，需回退思考区为普通 markdown 或调整折叠策略。


---

## 八、部署后故障定位与修复（2026-11-04）

### 现象

飞书侧收到的回答**完全不是卡片**：无卡片标题栏、无折叠块，正文里 `**粗体**`、反引号、`| 表格 |`、`- 列表` 全部原样显示，段落之间间距异常放大。

### 根因

`buildStreamingCardJSON` 用了不存在的组件 tag 与折叠字段：

| 字段 | 错误写法 | 正确写法 |
| --- | --- | --- |
| 折叠容器 tag | `"tag": "collapsible"` | `"tag": "collapsible_panel"` |
| 默认折叠状态 | `header.folded: true` | 顶层 `expanded: false` |

卡片 JSON 校验不通过 → `POST /cardkit/v1/cards` 返回 `200220 Failed to generate card content` → `StartStream` 失败 → `service.go` 走「非流式降级」：**重新跑一遍 QA**，再用 `msg_type=text` 把答案当纯文本发出去。纯文本消息不解析 Markdown，所以看到的是源码形态；也正因为重跑了一次 QA，该轮模型的 token 消耗翻倍。

### 修复

1. `internal/im/feishu/adapter.go`
   - 折叠容器改为 `collapsible_panel`，折叠状态改为顶层 `expanded: false`，并为容器本身补 `element_id`（`stream_thinking_panel`）。
   - 卡片创建失败时把卡片 JSON 打进 Warn 日志，避免同类问题再次只剩一句 `falling back to non-streaming`。
   - 容器 `element_id` 由 `stream_thinking_panel`（21 字符）改为 `stream_think_panel`（18 字符）：飞书限制 element_id ≤20 字符且须以字母开头，超长返回 `300301 / code 1002`，同样会导致整卡创建失败。新增 `TestBuildStreamingCardJSON_ElementIDsAreValid` 遍历整个卡片 JSON 树校验格式与唯一性，杜绝同类问题。
2. `internal/im/think.go`
   - 新增 `CollapsibleThinkStyle`：思考区正文不再输出 `> ` 引用前缀与重复的 `**思考过程**` 标题（折叠面板 header 已有标题）。
3. 测试：`region_test.go` 改断 `collapsible_panel` / `expanded` / 面板标题；`structured_stream_test.go` 改为断言思考区为纯段落、不含 `> `。
4. 思考区增量阈值节流（`streamRegionThrottle`）：思考区仅在**增量 ≥200 字符**或**距上次推送 ≥1s** 时重推；内容变短（撤回前言）与收尾帧**不受节流**，前者避免卡片残留已撤回文本，后者保证被节流的尾段不会丢。答案区与工具区仍即时推送。
   - 单卡出站峰值由约 10 次/秒（正好顶到飞书上限）降到约 4.5 次/秒。

验证：`go vet ./internal/im/...` 与 `go test ./internal/im/ ./internal/im/feishu/` 均通过。

### 仍未处理（建议纳入下次迭代）

1. `collapsible_panel` 需要飞书客户端 **V7.9+**，低版本客户端会显示"请升级客户端查看内容"的占位图（按用户决定暂不处理）。
2. `flush()` 结构化分支绕过了 `holdbackCutoff`，答案区可能短暂出现未闭合的链接/图片标记。
3. 思考区内容参与单卡 30KB 体积上限，长推理需截断或摘要。

---

## 九、对齐 Web 端执行时间线（2026-11-04）

### 目标

飞书卡片的折叠区与摘要行，对齐 Web 端 `AgentStreamDisplay.vue` 的呈现：

```
💭 执行详情                                    ⌄
思考 8 轮 · 调用 10 次工具 · 耗时 2m 33s
─────────────────────────────────────────
（展开后）按发生顺序交错的思考与工具调用
```

### 三项口径对齐

| 项 | 旧实现 | 新实现（对齐 Web） |
| --- | --- | --- |
| 摘要文案 | `共调用 N 个工具 · 全部成功 · 耗时 2.50s` | `思考 R 轮 · 调用 N 次工具 · 耗时 2m 33s` |
| 思考轮数 | 无 | 每个工具调用前的思考段算一轮，尾部收尾思考再加一轮（与 Web 合并连续 thinking 事件的口径一致） |
| 耗时 | 各工具 `DurationMs` 求和 | 墙钟 `total_duration_ms`（完成事件下发）；流式期间用 `time.Since(streamStart)` 实时走字 |

**耗时口径是这次的关键修正**：工具耗时之和只覆盖工具自身执行时间，漏掉了模型思考、工具之间的调度间隙与最终答案生成——多轮 agent 单轮里这部分往往是主要耗时。`FormatIMExecutionSummary(rounds, toolCalls, elapsedMs)` 的 `elapsedMs` 语义明确为墙钟。

`FormatIMDuration` 与前端 `formatDuration` 完全一致：`820ms` / `45s` / `2m 33s`（整数秒，无小数）。

### 时间线交错

`IMToolStep` 新增 `Thought` 字段：记录该次调用**之前**刚结束的那轮思考。`IMStreamParts` 新增 `TrailingThought`（最后一次工具调用之后的收尾思考）。

渲染由 `renderIMAgentTimeline` 完成，按 `思考 → 工具 → 思考 → 工具 → 尾部思考` 输出：

```
💡 这是一个按网段批量盘点资产 owner 的需求…
🛠 [完成] Cmdb Asset Search · 命中 3 条 · 1.20s
💡 该网段在 CMDB 缓存中未命中，我核对下 ip 字段…
🛠 [完成] Cmdb Asset Fields · 2.05s
```

卡片 markdown 区没有逐行图标能力，用 💡 / 🛠 两个 emoji 承载 Web 端「思考 vs 动作」的区分。

### 卡片结构收敛

时间线合一后，`stream_tools` 元素被移除（工具行已在时间线内，再单独占一区就是同一批行的两份拷贝）：

| 元素 | 位置 | 内容 |
| --- | --- | --- |
| `stream_think_panel` | 顶层 | `collapsible_panel`，`expanded: false`，标题「💭 执行详情」 |
| `stream_thinking` | 面板内 | 交错时间线 |
| `stream_summary` | 顶层 | 一行摘要（折叠态唯一可见的过程信息） |
| `stream_answer` | 顶层 | 答案 |

推送顺序改为 **答案优先 → 摘要 → 时间线（受节流）**：卡的每秒预算用尽时，被牺牲的是折叠区而不是答案。

### 验证

```
go vet ./internal/im/...                        ✅
go test ./internal/im/ ./internal/im/feishu/    ✅ ok / ok
```

新增/改写断言：时间线的交错顺序（思考在前、工具紧随、尾部思考收尾）、摘要文案逐字匹配 Web 头、`FormatIMDuration` 六档边界、`IMThinkingRounds` 的零值与空白处理、摘要区不受折叠节流影响。

---

## 十、执行详情改为紧凑行（2026-11-04）

### 现象

实卡展开后，折叠区是一整段原始思考：模型内部推理（多为英文）按原段落铺开，`**粗体**`、`#`、反引号原样出现在正文里，段落之间还被空行拉开。Web 端的同一轮次是一行一条的紧凑流水，观感差距明显。

根因是 `renderIMAgentTimeline` 把 `step.Thought` 整段写入并留空行，而 Web 端折叠行只显示 **50 字摘要**（`AgentStreamDisplay.vue` 的 `getThinkingSummary`，超出截断加省略号），全文靠行级展开器按需看。卡片 markdown 没有行级展开能力，所以摘要就是全部。

### 改动

| 项 | 旧 | 新 |
| --- | --- | --- |
| 思考行 | 整段推理原文，保留段落与 markdown 标记 | `💡 思考 · ` + 单行摘要（去 `**`/`#`/反引号，多行合并，超 50 字截断加 `…`） |
| 工具行 | 查询词原样全引，行被撑得很长 | 查询词截断到 24 字，结果数与耗时留在同一行 |
| 行间距 | `\n\n`（段落间隔，视觉上散） | `\n`（卡片渲染为换行，行距接近 Web） |
| 行数上限 | 无（MaxIterations=40 时可到 80 行） | 24 行，超出时首行提示「… 前面 N 行已省略」 |
| 摘要区字号 | `normal`(14px)，读起来像答案第一段 | `notation`(12px 辅助信息)，与答案形成层级 |
| 无内容时 | 停留创建期占位「💭 正在思考...」 | `本轮未调用工具` / `本轮未返回思考过程` |

对齐后的折叠区：

```
💡 思考 · The user is asking to 开通查看 oc 日志的权限 — meaning they want…
🛠 检索知识库：「如何申请开通查看日志的权限…」 · 找到 5 个结果 · 1.14s
💡 思考 · 知识库有现成流程文档《日志中心权限开通》，按其步骤说明即可…
```

### 验证

`go test ./internal/im/ ./internal/im/feishu/` 通过。新增断言：行内不含空行、思考行以「💡 思考 · 」开头且摘要 ≤50 字并带省略号、markdown 标记被剥离、工具行 ≤80 字、40 轮时行数封顶 24+1、摘要元素 `text_size=notation`、空详情用替代文案。

## 十一、正文在答案出现前保持「正在思考...」（2026-11-04）

### 现象

卡片一发出，正文区就是空白：只有折叠的「💭 执行详情」和一行摘要，下面什么都没有；等模型开始输出中间稿时，那段被工具调用丢弃的文本又挂到正文里，看起来像「思考、调用」下面续了一段思考内容。

两个独立成因：

1. `buildStreamingCardJSON` 把 answer 元素建成 `content: ""`，而 `updateStreamElement` 对空内容直接跳过 —— 首个工具轮次往往要几十秒，这段时间正文既没有内容也不会被刷新，视觉上就是一张没加载完的卡。
2. `BuildIMStructuredRender` 的 agent 分支把 `parts.LiveAnswer` 当作正文。`LiveAnswer` 是乐观流式：模型在 run 结束前吐出的文本，只要下一轮工具调用出现就会被 `retractAgentLiveAnswer` 搬进思考区。它被当正文渲染，等于把一段已撤回的推理残句停在摘要下面 —— 同一段文字在折叠区里是「思考」，在正文区里却像答案。

### 改动

| 位置 | 改动 |
| --- | --- |
| `feishu/adapter.go` `buildStreamingCardJSON` | answer 元素初始内容 = `streamAnswerPlaceholder(region)`（`💭 ` + `ThinkingText`），创建即有正文占位 |
| `feishu/adapter.go` `StartStream` | 初始化 `regionContent[stream_answer]` 为同一占位，避免空答案帧反复重推相同文本 |
| `feishu/adapter.go` `UpdateStructuredStream` | `Answer` 为空时改推占位：答案被撤回后正文回到「正在思考...」，不残留半句 |
| `feishu/adapter.go` `EndStream` | 摘要来源忽略占位值 —— 否则没产出答案的卡会把「正在思考...」钉在会话列表 |
| `im/think.go` `BuildIMStructuredRender` | agent 与 hideThinking 两个分支的正文只取 `parts.Answer`，不再回退 `LiveAnswer` |
| `feishu/adapter.go` `ThinkingPlaceholder` | 复用 `streamAnswerPlaceholder`，创建期占位与静默思考恢复文案永不漂移 |

`IMStreamRender.Tools` 仍无消费者；`IMAnswerText` / `ShouldPushStreamFrame`（非结构化单元素路径，DingTalk/Slack/Telegram 等）继续把 `LiveAnswer` 算作答，本次只收紧结构化卡片。

### 行为

```
创建        💭 执行详情（折叠） | 思考 0 轮… | 💭 正在思考...
工具轮次中  💭 执行详情（折叠） | 思考 3 轮 · 调用 4 次工具 · 耗时 52s | 💭 正在思考...
答案到达    💭 执行详情（折叠） | 思考 5 轮 · 调用 4 次工具 · 耗时 1m 24s | 查询完成。这个 IP 在 CMDB…
```

代价：agent 模式下最后一段答案在 `EventAgentComplete` 之前只进 `LiveAnswer`，因此正文会从占位直接跳到最终答案，失去这段的逐字流式。这与「回复未返回前保持正在思考」的要求一致，且 `LiveAnswer` 本来就可能被撤回，不能作为正文。

### 验证

`go test ./internal/im/...` 全绿。新增：
- `TestBuildIMStructuredRenderIgnoresLiveAnswer` —— `LiveAnswer` 非空但 `Answer` 为空时正文为空，同一文本仍出现在折叠时间线；`Answer` 到达后正文替换。
- `TestUpdateStructuredStream_AnswerRegionHoldsPlaceholder` —— 空答案不重画正文、真答案覆盖、撤回后占位回填。
- `TestEndStreamSummarySkipsAnswerPlaceholder` —— 会话列表摘要不继承占位。
- `region_test.go` 断言创建期 answer 内容等于占位，且占位与 `ThinkingText` 一致。

---

## 十二、话题内「卡片 + 多条纯文本」且正文混入旁白（2026-12-01）

### 现象

话题群里提问后（用户 11:46 发问，11:48 收到补充消息）：

1. 卡片创建正常（标题「Infra 智能助手」、折叠块「💭 执行详情」），但正文停在 `💭 正在思考...`；
2. **约 2 分钟后又出现一条独立消息**，是纯文本：反引号原样显示（`` `10.82.138.191` ``）、Markdown 未渲染；
3. 卡片正文里混入 agent 中间旁白与内部哈希：`先探索可用的 MCP 工具。`、`工具已就绪…先加载这些工具的完整定义。`、`四个工具定义已加载（tool_ref: mcp_8e8f…=资产台账、…）`。

### 归属判定

| 缺陷 | 引入方 |
| --- | --- |
| `SendReply` 固定 `msg_type=text` + `splitTextReply` 按 2KB 硬切 | 上游（`acse-bq23`，2026-09-14） |
| `pickIMStoredAnswer` 把 `agentLiveAnswer` 排在 `agentCompleteFinalAnswer` 之前 | 上游（`wizardchen`，2026-06-24） |
| `retractAgentLiveAnswer` 只挂 `EventAgentToolCall` | 上游（`wizardchen`，2026-06-23） |
| `AgentFinalAnswerData.Replace` 未处理 | 上游 |
| 收尾三区域串行更新、answer 失败即返回 | **本定制**（结构化卡片改造） |

结论：**根因全部在上游，触发路径由定制打开**。上游收尾只更新一个元素，几乎不会撞卡片 QPS；结构化卡片收尾连发三次 CardKit，撞限流后落到上游那条「再发一条纯文本」的兜底，于是同一答案出现两份且格式退化。

另一处是第十一节修复的**绕过**：`BuildIMStructuredRender` 已改成「正文只取 `parts.Answer`」，但调用前 `if parts.Answer == "" { parts.Answer = resolvedAnswer }` 会把 `agentLiveAnswer` 灌进 `parts.Answer`，那道保护被上游填值逻辑绕过了。

### 改动

| 文件 | 改动 |
| --- | --- |
| `internal/im/service.go` | ① `pickIMStoredAnswer` 首选 `agentCompleteFinalAnswer`；② `mergeIMAgentAnswerBuffers` 优先级改为 complete → outer → live，并覆盖而非追加；③ `EventAgentToolResult` 也调用 `retractAgentLiveAnswer()`；④ `EventAgentFinalAnswer` 处理 `data.Replace`（清空对应缓冲）；⑤ 新增 `stripIMToolRefs` 并接入 `cleanIMContent`；⑥ 新增 `sendIMFallbackReply`，兜底优先走卡片 |
| `internal/im/adapter.go` | 新增可选接口 `CardReplySender`（`SendCardReply`） |
| `internal/im/feishu/adapter.go` | ① `updateStreamElementWithRetry` + `finalizeElementAttempts=3`、退避 300ms 递增；② `FinalizeStructuredStream` 答案元素走重试；③ `FinalizeStream`（全量输出模式）同样重试；④ 新增 `SendCardReply` / `splitCardReply` / `buildReplyCardJSON` |
| `internal/im/session_test.go` | `TestMergeIMAgentAnswerBuffersUsesLiveThenComplete` → `...PrefersCompleteFinal`，断言新优先级 |
| `internal/im/tool_ref_test.go`（新增） | `stripIMToolRefs` 五种形态 + `cleanIMContent` 接入断言 |
| `internal/im/feishu/card_reply_test.go`（新增） | 切块边界、卡片 JSON 结构、兜底走 `interactive`、卡片被拒后回退纯文本、收尾重试成功 / 全失败上抛 |

规模：4 个文件 **+297 / −34**，新增 2 个测试文件。

### 行为变化

| 场景 | 改前 | 改后 |
| --- | --- | --- |
| agent 跑完但撤回未生效 | 正文 = 旁白链 + 答案 | 正文 = 合成的最终答案；旁白仍在折叠区 |
| 收尾撞限流 | 立即返回错误 → 再发一条纯文本（内容重复、格式丢失） | 重试 3 次；仍失败才兜底 |
| 兜底通道 | `msg_type=text`，2KB 硬切成多条 | `msg_type=interactive` 单张卡片，按段落切 element |
| 卡片本身被拒 | 纯文本 | 回退纯文本（与改前一致） |
| 上下文压缩重放 | `Replace` 被忽略，内容重复 | 清空后重写 |
| 正文含 `tool_ref: mcp_<hex>` | 原样发给用户 | 整段括号枚举被剥离 |

### 验证

```
go build ./internal/im/...    ✅
go vet   ./internal/im/...    ✅
go test  ./internal/im/ ./internal/im/feishu/   ✅ ok / ok
```

新增断言：卡片兜底必须发 `interactive`、卡片创建失败必须回退单条 `text`、答案区首次被限流后第二次成功且 `FinalizeStructuredStream` 返回 nil、连续失败 3 次后返回错误、切块不跨段落且可无损重组、`tool_ref` 五种形态。

### 线上观察要点

1. 日志出现 `fallback card rejected` → 卡片 JSON 又被拒，需看打印的 card JSON；
2. 日志出现 `finalize answer element failed after 3 attempts` → 收尾限流严重，需考虑降低流式推送频率；
3. 话题内应只剩**一张卡片**，不再出现补充的纯文本消息；
4. 卡片正文不应再出现 `tool_ref`、`先探索可用的 MCP 工具`、`工具已就绪`。

### 未覆盖

- `EndStream` 仍是单次调用，失败只记 warn：卡片会停在 `streaming_mode`，会话列表缩略图可能仍是占位。属既有行为，未在本次调整。
- 重试只覆盖「明确返回错误码」；若飞书侧实际写入成功但响应超时，仍可能出现卡片与兜底各一份。概率低，未加幂等探测。

