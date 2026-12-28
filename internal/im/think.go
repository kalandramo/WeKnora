package im

import (
	"context"
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

// ThinkingPlaceholder returns the initial IM progress text for the channel locale.
func ThinkingPlaceholder(ctx context.Context) string {
	switch types.NormalizeSupportedLocale(types.LanguageFromContextOrDefault(ctx)) {
	case "en-US":
		return "Thinking..."
	case "ja-JP":
		return "考え中..."
	case "ko-KR":
		return "생각 중..."
	case "ru-RU":
		return "Думаю..."
	default:
		return "正在思考..."
	}
}

// StreamDisplayPhase controls how raw IM stream content is rendered.
type StreamDisplayPhase int

const (
	// StreamDisplayIntermediate shows in-progress thinking/tools (Web: expanded progress).
	StreamDisplayIntermediate StreamDisplayPhase = iota
	// StreamDisplayFinal shows answer-only text (Web: collapsed/hidden intermediate steps).
	StreamDisplayFinal
)

// ragPipelineToolNames mirrors frontend RAG_PIPELINE_TOOL_NAMES.
var ragPipelineToolNames = map[string]bool{
	"query_understand": true,
	"knowledge_search": true,
}

// IsRAGPipelineToolName reports whether a tool is part of the quick-QA progress UI.
func IsRAGPipelineToolName(name string) bool {
	return ragPipelineToolNames[name]
}

// StripThinkBlocks removes <think> blocks for final IM display.
//
// It delegates to the agent splitter so Markdown code fences and inline code
// spans that merely show the tag text survive. A bare regex cannot tell a real
// reasoning block from an example in the answer, and deleted the example.
func StripThinkBlocks(content string) string {
	if content == "" {
		return ""
	}
	return strings.TrimSpace(agenttools.StripThinkBlocks(content))
}

// IMStreamMode distinguishes agent reasoning from quick-QA RAG pipeline display.
type IMStreamMode int

const (
	IMStreamModeAgent IMStreamMode = iota
	IMStreamModeQuickQA
)

// IMStreamParts separates stream content for IM display.
type IMStreamParts struct {
	Mode IMStreamMode

	// Quick-QA (RagPipelineProgress on Web):
	PipelineToolSteps []IMToolStep // query_understand / knowledge_search rows
	ReasoningInner    string       // model reasoning_content — separate "思考" section

	// Agent (AgentStreamDisplay on Web):
	AgentInner     string       // retracted preambles + thoughts ("思考过程")
	AgentToolSteps []IMToolStep // tool progress lines (one row per tool_call_id)
	LiveAnswer     string       // optimistic answer stream before tools retract it
	// TrailingThought is the reasoning of the last round, which follows the final
	// tool call instead of preceding one. Without it the timeline would end on a
	// tool line and lose the wrap-up reasoning.
	TrailingThought string

	Answer string // final answer (complete / knowledge QA)

	// ElapsedMs is wall-clock time for the turn, used by the folded block header.
	// Zero means "not finished yet"; callers pass the running elapsed time.
	ElapsedMs int64
}

func agentThinkContent(parts IMStreamParts) string {
	toolLines := renderIMToolSteps(parts.AgentToolSteps, FormatIMToolLine)
	return mergeIMNarrativeAndTools(parts.AgentInner, toolLines)
}

func quickQAPipelineContent(parts IMStreamParts) string {
	return renderIMToolSteps(parts.PipelineToolSteps, FormatIMRagPipelineLine)
}

// RAGThinkingStyle matches Web RagPipelineProgress thinking row (agent.think).
var RAGThinkingStyle = ThinkBlockStyle{
	ThinkingHeader: "> 💭 **思考中...**\n",
	ThoughtHeader:  "> 💭 **思考**\n",
	LinePrefix:     "> ",
	LineSuffix:     "",
	Separator:      "\n---\n\n",
}

// WrapThinkBlock wraps inner content with think tags for formatting.
func WrapThinkBlock(inner string) string {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return ""
	}
	return "<think>\n" + inner + "\n</think>"
}

// BuildIMAgentStreamRaw assembles agent-mode raw content.
func BuildIMAgentStreamRaw(parts IMStreamParts, agentInProgress bool) string {
	thinkTagged := WrapThinkBlock(agentThinkContent(parts))
	if agentInProgress || strings.TrimSpace(parts.Answer) == "" {
		return thinkTagged
	}
	if thinkTagged == "" {
		return parts.Answer
	}
	return thinkTagged + "\n\n" + parts.Answer
}

// formatIMAgentIntermediate mirrors Web AgentStreamDisplay:
// stream answer text first; when tools run, retract into "思考过程";
// once tools exist, keep the think block visible above the streaming answer.
func formatIMAgentIntermediate(parts IMStreamParts) string {
	think := strings.TrimSpace(agentThinkContent(parts))
	live := strings.TrimSpace(parts.LiveAnswer)

	var sections []string
	if think != "" {
		sections = append(sections, FormatIMDisplayContent(WrapThinkBlock(think), StreamDisplayIntermediate))
	}
	if live != "" {
		sections = append(sections, live)
	}
	return strings.Join(sections, MarkdownThinkStyle.Separator)
}

// formatIMQuickQAIntermediate mirrors Web RagPipelineProgress:
// pipeline steps as plain lines, model reasoning in a separate "思考" block,
// and once answer starts streaming the progress collapses to answer-only preview.
func formatIMQuickQAIntermediate(parts IMStreamParts) string {
	if answer := strings.TrimSpace(parts.Answer); answer != "" {
		return answer
	}

	var sections []string
	if p := strings.TrimSpace(quickQAPipelineContent(parts)); p != "" {
		sections = append(sections, p)
	}
	if r := strings.TrimSpace(parts.ReasoningInner); r != "" {
		sections = append(sections, TransformThinkBlocks(WrapThinkBlock(r), RAGThinkingStyle))
	}
	return strings.Join(sections, "\n\n")
}

// FormatIMIntermediateFromParts formats in-progress IM stream display.
func FormatIMIntermediateFromParts(parts IMStreamParts, agentInProgress bool) string {
	if parts.Mode == IMStreamModeQuickQA {
		return formatIMQuickQAIntermediate(parts)
	}
	_ = agentInProgress
	return formatIMAgentIntermediate(parts)
}

// FormatIMFinalFromParts returns the final replace frame (answer-only for all modes).
func FormatIMFinalFromParts(parts IMStreamParts) string {
	answer := strings.TrimSpace(parts.Answer)
	if answer != "" {
		return answer
	}
	// Fallback for embedded think tags in non-agent answers.
	return FormatIMDisplayContent(BuildIMAgentStreamRaw(parts, false), StreamDisplayFinal)
}

const (
	// imEmptyDetailAgent and imEmptyDetailQuickQA stand in for the create-time
	// "正在思考..." placeholder when a run yields no timeline row and no reasoning
	// block. Region updates skip empty content, so without this the folded panel
	// would keep advertising work that had already finished.
	imEmptyDetailAgent   = "本轮未调用工具"
	imEmptyDetailQuickQA = "本轮未返回思考过程"
)

// BuildIMStructuredRender splits stream parts into the card regions for a
// StructuredStreamSender: a folded block holding reasoning and tool detail, a
// one-line tool summary kept outside that block (a folded block hides its
// children, so the summary must not live inside it), and the answer. With
// hideThinking the reasoning, detail and summary regions are all suppressed and
// only the answer is returned (quiet-thinking policy).
//
// Only parts.Answer reaches the answer region in agent mode. parts.LiveAnswer is
// the optimistic stream — text the model emits before the run completes, which
// the next tool call retracts into the thinking region. Rendering it as the
// answer is what put a discarded reasoning fragment in the card body while the
// folded panel correctly showed the same text as a thought. Until a real answer
// exists the region keeps its "正在思考..." placeholder.
func BuildIMStructuredRender(parts IMStreamParts, agentRunning bool, hideThinking bool) IMStreamRender {
	_ = agentRunning
	if hideThinking {
		return IMStreamRender{Answer: strings.TrimSpace(parts.Answer)}
	}

	var thinking, tools, summary, answer string
	if parts.Mode == IMStreamModeQuickQA {
		thinking = formatQARenderThinking(parts.ReasoningInner)
		if thinking == "" {
			thinking = imEmptyDetailQuickQA
		}
		tools = renderIMToolSteps(parts.PipelineToolSteps, FormatIMRagPipelineLine)
		// Quick QA has no agent loop: its rows are pipeline stages, so there are
		// no reasoning rounds to report and only the stage count is meaningful.
		summary = FormatIMExecutionSummary(0, len(visibleIMToolSteps(parts.PipelineToolSteps)), parts.ElapsedMs)
		answer = strings.TrimSpace(parts.Answer)
	} else {
		// The folded region is one interleaved timeline (reasoning, the tool call it
		// led to, the next reasoning …), matching the Web client instead of two
		// separated blocks that lose the causal order.
		thinking = renderIMAgentTimeline(parts.AgentToolSteps, parts.TrailingThought)
		if thinking == "" {
			thinking = imEmptyDetailAgent
		}
		tools = renderIMToolSteps(parts.AgentToolSteps, FormatIMToolLine)
		summary = FormatIMExecutionSummary(
			IMThinkingRounds(parts.AgentToolSteps, parts.TrailingThought),
			len(visibleIMToolSteps(parts.AgentToolSteps)),
			parts.ElapsedMs,
		)
		answer = strings.TrimSpace(parts.Answer)
	}
	return IMStreamRender{
		Thinking: strings.TrimSpace(thinking),
		Tools:    strings.TrimSpace(tools),
		Summary:  strings.TrimSpace(summary),
		Answer:   answer,
	}
}

func formatQARenderThinking(reasoning string) string {
	reasoning = strings.TrimSpace(reasoning)
	if reasoning == "" {
		return ""
	}
	return TransformThinkBlocks(WrapThinkBlock(reasoning), CollapsibleThinkStyle)
}

// CollapsibleThinkStyle renders quick-QA reasoning for a card region that
// already carries its own title (the Feishu collapsible header). Blockquote
// markers and a duplicate "**思考过程**" header are dropped, so the region reads
// as plain paragraphs instead of a quote nested in a titled panel.
//
// The agent path does not use it: its folded region is an interleaved timeline
// (see renderIMAgentTimeline), where reasoning rounds and tool rows alternate.
var CollapsibleThinkStyle = ThinkBlockStyle{
	ThinkingHeader: "💭 正在思考...",
	ThoughtHeader:  "",
	LinePrefix:     "",
	LineSuffix:     "",
	Separator:      "\n\n",
}

// FormatIMDisplayContent formats raw stream content for the given display phase.
func FormatIMDisplayContent(raw string, phase StreamDisplayPhase) string {
	switch phase {
	case StreamDisplayFinal:
		return StripThinkBlocks(raw)
	default:
		return TransformThinkBlocks(raw, MarkdownThinkStyle)
	}
}

// ThinkBlockStyle controls how <think>...</think> blocks are rendered.
type ThinkBlockStyle struct {
	// ThinkingHeader is shown when the think block is still in-progress (no closing tag yet).
	ThinkingHeader string // e.g. "> 💭 **思考中...**\n" or "💭 _思考中..._\n"
	// ThoughtHeader is shown before the think block content.
	ThoughtHeader string // e.g. "> 💭 **思考过程**\n" or "💭 *思考过程*\n"
	// LinePrefix is prepended to each line of think content.
	LinePrefix string // e.g. "> " or "> _"
	// LineSuffix is appended to each line of think content (before newline).
	LineSuffix string // e.g. "" or "_"
	// Separator is inserted between the think block and the rest of the content.
	Separator string // e.g. "\n---\n\n" or "\n"
}

// MarkdownThinkStyle renders think blocks as markdown blockquotes.
// Used by DingTalk and Feishu/Lark.
//
// Known limitation: the headers below are Chinese for every platform, including
// ones whose users are typically not Chinese speakers (Lark, Slack, Telegram,
// Mattermost). Localizing them means threading a locale into
// FormatIMDisplayContent, which is called from the shared streaming path with no
// platform context — a cross-platform change rather than a per-platform patch.
var MarkdownThinkStyle = ThinkBlockStyle{
	ThinkingHeader: "> 💭 **思考中...**\n",
	ThoughtHeader:  "> 💭 **思考过程**\n",
	LinePrefix:     "> ",
	LineSuffix:     "",
	Separator:      "\n---\n\n",
}

// TelegramThinkStyle renders think blocks as blockquotes for Telegram.
// Uses the same blockquote format as other platforms for reliable rendering
// during streaming (where incomplete markdown can cause API failures).
var TelegramThinkStyle = ThinkBlockStyle{
	ThinkingHeader: "> 💭 *思考中...*\n",
	ThoughtHeader:  "> 💭 *思考过程*\n",
	LinePrefix:     "> ",
	LineSuffix:     "",
	Separator:      "\n---\n\n",
}

// TransformThinkBlocks converts <think>...</think> blocks using the given style.
// Handles both complete blocks and in-progress blocks (where </think> has not
// yet arrived during streaming).
func TransformThinkBlocks(content string, style ThinkBlockStyle) string {
	const (
		openTag  = "<think>"
		closeTag = "</think>"
	)

	openIdx := strings.Index(content, openTag)
	if openIdx < 0 {
		return content
	}

	before := content[:openIdx]
	after := content[openIdx+len(openTag):]

	closeIdx := strings.Index(after, closeTag)
	thinkClosed := closeIdx >= 0

	var thinkContent, rest string
	if thinkClosed {
		thinkContent = after[:closeIdx]
		rest = after[closeIdx+len(closeTag):]
	} else {
		thinkContent = after
	}

	thinkContent = strings.TrimSpace(thinkContent)

	var result strings.Builder
	result.WriteString(before)

	if thinkContent == "" {
		if !thinkClosed {
			result.WriteString(style.ThinkingHeader)
			return result.String()
		}
		result.WriteString(strings.TrimLeft(rest, "\n"))
		return result.String()
	}

	result.WriteString(style.ThoughtHeader)
	for _, line := range strings.Split(thinkContent, "\n") {
		result.WriteString(style.LinePrefix)
		result.WriteString(line)
		result.WriteString(style.LineSuffix)
		result.WriteString("\n")
	}

	if thinkClosed {
		rest = strings.TrimLeft(rest, "\n")
		if rest != "" {
			result.WriteString(style.Separator)
			result.WriteString(rest)
		}
	}

	return result.String()
}
