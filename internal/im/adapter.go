package im

import (
	"context"
	"io"

	"github.com/gin-gonic/gin"
)

// Platform identifies an IM platform.
type Platform string

const (
	PlatformWeCom  Platform = "wecom"
	PlatformFeishu Platform = "feishu"
	// PlatformLark is Feishu's international edition (open.larksuite.com).
	// It shares the Feishu adapter; only the API host and tenant differ.
	PlatformLark       Platform = "lark"
	PlatformSlack      Platform = "slack"
	PlatformTelegram   Platform = "telegram"
	PlatformDingtalk   Platform = "dingtalk"
	PlatformMattermost Platform = "mattermost"
	PlatformWeChat     Platform = "wechat"
	PlatformQQBot      Platform = "qqbot"
	PlatformYunzhijia  Platform = "yunzhijia"
)

// SessionMode determines how IM sessions are resolved.
type SessionMode string

const (
	// SessionModeUser resolves sessions by (platform, user_id, chat_id, tenant_id).
	SessionModeUser SessionMode = "user"
	// SessionModeThread resolves sessions by (platform, thread_id, chat_id, tenant_id).
	SessionModeThread SessionMode = "thread"
	// SessionModeGroup resolves sessions by (platform, chat_id, tenant_id, agent_id),
	// so every member of the same group chat shares one conversation history.
	// Direct messages (empty chat_id) fall back to user-mode isolation.
	SessionModeGroup SessionMode = "group"
)

// MessageType identifies the kind of IM message.
type MessageType string

const (
	MessageTypeText  MessageType = "text"
	MessageTypeFile  MessageType = "file"
	MessageTypeImage MessageType = "image"
)

// UnionIDExtraKey is the IncomingMessage.Extra key for a stable user identifier
// that spans multiple apps within one platform (Feishu/Lark union_id). It is
// optional: adapters that only receive an app-scoped ID leave it unset, and
// consumers fall back to IncomingMessage.UserID.
const UnionIDExtraKey = "union_id"

// IncomingMessage is the unified message parsed from an IM callback.
type IncomingMessage struct {
	// Platform identifies which IM platform the message comes from.
	Platform Platform
	// MessageType is "text" (default) or "file".
	MessageType MessageType
	// UserID is the IM-platform user identifier.
	UserID string
	// UserName is the display name of the user (optional).
	UserName string
	// ChatID is the group/channel ID (empty for direct messages).
	ChatID string
	// ChatType distinguishes direct message from group chat.
	ChatType ChatType
	// Content is the text content of the message (empty for file messages).
	Content string
	// MessageID is the IM-platform message identifier (for dedup).
	MessageID string
	// FileKey is the platform file identifier (for file messages).
	FileKey string
	// FileName is the original file name (for file messages).
	FileName string
	// FileSize is the file size in bytes (for file messages, optional).
	FileSize int64
	// ThreadID is the platform-specific thread identifier.
	// - Slack: thread_ts (top-level message uses its own timestamp)
	// - Mattermost: root_id, or post_id if top-level
	// - Feishu/Lark (webhook): root_id, or message_id if top-level
	// - Feishu/Lark (long connection): thread_id ("omt_"), or message_id if absent
	// - Telegram: message_thread_id (Forum Topics only)
	// Empty for platforms without thread support (WeCom, DingTalk).
	// In thread mode, top-level messages use their own ID as ThreadID,
	// effectively creating a new session per top-level message.
	ThreadID string
	// Quote is the quoted/replied message, if any.
	// Populated by adapters on platforms that support quote-reply.
	Quote *QuotedMessage
	// Extra holds platform-specific fields (e.g., WeCom stream ID).
	Extra map[string]string
}

// QuotedMessage holds the content and metadata of a quoted/replied message.
// Populated by platform adapters that support quote-reply (e.g. WeCom long-connection).
type QuotedMessage struct {
	// MessageID is the platform message ID of the quoted message.
	MessageID string
	// Content is the text content. Empty for non-text message types.
	Content string
	// SenderID is the platform user ID of the quoted message's author.
	SenderID string
	// IsBotMessage indicates whether the quoted message was from the bot.
	IsBotMessage bool
	// NonTextType records the original message type when the quoted message
	// has no extractable text (e.g. "image", "file", "video").
	// Empty when Content is populated. Used to generate LLM instructions
	// instead of content placeholders that cause hallucination.
	NonTextType string
}

// ChatType represents the IM chat type.
type ChatType string

const (
	ChatTypeDirect ChatType = "direct"
	ChatTypeGroup  ChatType = "group"
)

// ReplyMessage is what WeKnora sends back to the IM platform.
type ReplyMessage struct {
	// Content is the text content (Markdown).
	Content string
	// IsStreaming indicates whether this is a streaming chunk.
	IsStreaming bool
	// IsFinal marks the last chunk of a streaming reply.
	IsFinal bool
	// Extra holds platform-specific fields.
	Extra map[string]string
}

// Adapter is the interface every IM platform must implement.
type Adapter interface {
	// Platform returns the platform identifier.
	Platform() Platform

	// VerifyCallback verifies the signature/token of an incoming callback request.
	// Returns nil if verification passes.
	VerifyCallback(c *gin.Context) error

	// ParseCallback parses the raw IM callback request into a unified IncomingMessage.
	// Returns nil message for non-message events (e.g., URL verification).
	ParseCallback(c *gin.Context) (*IncomingMessage, error)

	// SendReply sends a reply back to the IM platform.
	SendReply(ctx context.Context, incoming *IncomingMessage, reply *ReplyMessage) error

	// HandleURLVerification handles the initial URL verification challenge from the IM platform.
	// Returns true if this request is a verification request and has been handled.
	HandleURLVerification(c *gin.Context) bool
}

// StreamSender is an optional interface that adapters can implement to support streaming replies.
// In stream output mode the IM service pushes answer chunks in real time. In
// full output mode it may use the same replaceable message only as a progress
// placeholder, then replace it once with the completed answer.
type StreamSender interface {
	// StartStream initializes a streaming reply session (e.g., creates a streaming card).
	// Returns a platform-specific stream ID for subsequent chunk/end calls.
	StartStream(ctx context.Context, incoming *IncomingMessage) (string, error)

	// UpdateStreamContent replaces the user-visible stream text with fullContent so far.
	// Platforms with replace semantics (WeCom, Telegram edit, etc.) show this as the entire message.
	UpdateStreamContent(ctx context.Context, incoming *IncomingMessage, streamID string, fullContent string) error

	// FinalizeStream performs the final replace with answer-only content (thinking/tools stripped).
	FinalizeStream(ctx context.Context, incoming *IncomingMessage, streamID string, finalContent string) error

	// EndStream finalizes a streaming reply.
	EndStream(ctx context.Context, incoming *IncomingMessage, streamID string) error
}

// FullOutputProgressSender is an optional capability for adapters whose stream
// starts with a visible placeholder that can safely be replaced once with the
// completed answer. Full output never calls UpdateStreamContent.
type FullOutputProgressSender interface {
	StreamSender
	SupportsFullOutputProgress() bool
}

// IMStreamRender carries the separable card regions of a stream frame.
// Adapters that implement StructuredStreamSender lay these out as distinct card
// elements (a collapsible thinking + tool-detail block, a one-line summary
// pinned outside it, and the answer region) instead of a single streaming
// markdown element.
type IMStreamRender struct {
	// Thinking is the reasoning / retracted-preamble region. It is shown inside a
	// collapsible block so long reasoning does not stretch the card.
	Thinking string
	// Tools is the tool-progress / tool-detail region. It sits in the same
	// collapsible block as Thinking: the running log is diagnostic detail, not
	// something a reader needs above the answer.
	Tools string
	// Summary is the one-line tool summary (count / success / duration). A
	// collapsed collapsible block hides its children entirely, so the summary
	// lives outside the block to stay readable while the details are folded.
	Summary string
	// Answer is the streaming or final answer text (top of the card).
	Answer string
}

// StructuredStreamSender is an optional interface for adapters that render the
// stream reply as separate, independently updatable card elements. It lets the
// IM service push thinking, tools, and answer to their own regions so the card
// stays compact (collapsible thinking) and can show a tool summary at the end.
//
// Adapters that do not implement it keep the original single-element streaming
// behaviour (StreamSender.UpdateStreamContent), so adding this interface never
// changes behaviour for DingTalk, Slack, Telegram, Mattermost, WeCom, etc.
type StructuredStreamSender interface {
	// UpdateStructuredStream pushes an intermediate frame: the three regions are
	// written to their own card elements.
	UpdateStructuredStream(ctx context.Context, incoming *IncomingMessage, streamID string, render IMStreamRender) error
	// FinalizeStructuredStream pushes the final frame: the answer region gets the
	// final answer, the summary region shows the tool totals, and the folded
	// block keeps the full reasoning and tool detail for readers who expand it.
	FinalizeStructuredStream(ctx context.Context, incoming *IncomingMessage, streamID string, render IMStreamRender) error
}

// CardReplySender is an optional capability for adapters that can deliver a
// one-shot reply as a rich card instead of plain text.
//
// SendReply is the universal baseline and is plain text on every platform; on
// Feishu that means Markdown is shown verbatim (no bold, no tables, no code
// blocks) and long answers are split at a byte boundary into several messages.
// Used as a stream-finalize fallback it therefore degrades the very answer the
// card was supposed to show. Adapters that can render a card implement this so
// the fallback keeps the answer's formatting and stays a single message.
type CardReplySender interface {
	// SendCardReply posts content as one rich card message.
	SendCardReply(ctx context.Context, incoming *IncomingMessage, content string) error
}

// FileDownloader is an optional interface that adapters can implement to support
// downloading file attachments from the IM platform. It allows file/image
// messages to be supplied to QA as attachments; when a knowledge_base_id is
// configured, the same capability also enables asynchronous knowledge-base save.
type FileDownloader interface {
	// DownloadFile downloads a file resource from the IM platform.
	// Returns the file content reader, the resolved file name, and any error.
	DownloadFile(ctx context.Context, msg *IncomingMessage) (io.ReadCloser, string, error)
}
