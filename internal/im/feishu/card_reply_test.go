package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
)

// A short answer must stay one element: splitting it would render as several
// blocks with visible gaps between them.
func TestSplitCardReply_ShortContentIsSingleChunk(t *testing.T) {
	chunks := splitCardReply("IP 归属 CMDB 资产。")
	if len(chunks) != 1 || chunks[0] != "IP 归属 CMDB 资产。" {
		t.Fatalf("chunks = %#v, want one chunk", chunks)
	}
}

// Long content is chunked, and the cut lands on a paragraph boundary so a table
// or list is not sliced in half.
func TestSplitCardReply_CutsOnParagraphBoundary(t *testing.T) {
	para := strings.Repeat("资产台账显示该 IP 归属业务系统。", 60) // ~1.4 KB
	content := strings.Join([]string{para, para, para, para, para, para, para, para}, "\n\n")

	chunks := splitCardReply(content)
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d, want more than one for %d bytes", len(chunks), len(content))
	}
	for i, chunk := range chunks {
		if len(chunk) > cardReplyChunkBytes {
			t.Fatalf("chunk %d is %d bytes, over the %d limit", i, len(chunk), cardReplyChunkBytes)
		}
	}
	// No paragraph may be cut in half except at a chunk tail that ends on "\n\n".
	for i := 0; i < len(chunks)-1; i++ {
		if !strings.HasSuffix(chunks[i], "\n\n") && !strings.HasSuffix(chunks[i], "\n") {
			t.Fatalf("chunk %d does not end on a line boundary: %q", i, tail(chunks[i]))
		}
	}
	if strings.Join(chunks, "") != content {
		t.Fatal("chunks do not reassemble into the original content")
	}
}

func tail(s string) string {
	if len(s) <= 20 {
		return s
	}
	return s[len(s)-20:]
}

// The card carries one markdown element per chunk, so the answer keeps its
// formatting instead of arriving as literal Markdown source.
func TestBuildReplyCardJSON_OneMarkdownElementPerChunk(t *testing.T) {
	raw := buildReplyCardJSON([]string{"## 查询概览", "| 数据源 | 结果 |"})

	var card struct {
		Schema string `json:"schema"`
		Config struct {
			StreamingMode bool `json:"streaming_mode"`
		} `json:"config"`
		Body struct {
			Elements []struct {
				Tag     string `json:"tag"`
				Content string `json:"content"`
			} `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatalf("card JSON does not decode: %v", err)
	}
	if card.Schema != "2.0" {
		t.Errorf("schema = %q, want 2.0", card.Schema)
	}
	if card.Config.StreamingMode {
		t.Error("fallback card must not enable streaming_mode")
	}
	if len(card.Body.Elements) != 2 {
		t.Fatalf("elements = %d, want 2", len(card.Body.Elements))
	}
	for i, el := range card.Body.Elements {
		if el.Tag != "markdown" {
			t.Errorf("element %d tag = %q, want markdown", i, el.Tag)
		}
	}
	if card.Body.Elements[0].Content != "## 查询概览" {
		t.Errorf("first element = %q, want the answer head", card.Body.Elements[0].Content)
	}
}

// The fallback path must deliver an interactive card, not a text message: a
// text reply shows Markdown verbatim and splits the answer across messages.
func TestSendCardReply_PostsInteractiveCard(t *testing.T) {
	useTestHTTPClient(t)

	var mu sync.Mutex
	var msgType string
	var replyContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "t-xyz", "expire": 7200,
			})
		case r.URL.Path == "/open-apis/cardkit/v1/cards":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "msg": "ok",
				"data": map[string]any{"card_id": "card-fallback-1"},
			})
		case strings.HasSuffix(r.URL.Path, "/reply"):
			var body struct {
				MsgType string `json:"msg_type"`
				Content string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			msgType, replyContent = body.MsgType, body.Content
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
		}
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	incoming := &im.IncomingMessage{
		Platform: im.PlatformLark, UserID: "ou_user1",
		ChatType: im.ChatTypeDirect, MessageID: "om_msg1",
	}

	if err := adapter.SendCardReply(context.Background(), incoming, "## 查询概览\n\n| 数据源 | 结果 |"); err != nil {
		t.Fatalf("SendCardReply: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if msgType != "interactive" {
		t.Fatalf("msg_type = %q, want interactive", msgType)
	}
	if !strings.Contains(replyContent, "card-fallback-1") {
		t.Errorf("content does not reference the created card: %s", replyContent)
	}
}

// A rejected card must not lose the answer: it degrades to plain text.
func TestSendCardReply_FallsBackToTextWhenCardRejected(t *testing.T) {
	useTestHTTPClient(t)

	var msgTypes []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "t-xyz", "expire": 7200,
			})
		case r.URL.Path == "/open-apis/cardkit/v1/cards":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200220, "msg": "invalid card"})
		case strings.HasSuffix(r.URL.Path, "/reply"):
			var body struct {
				MsgType string `json:"msg_type"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			msgTypes = append(msgTypes, body.MsgType)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
		}
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	incoming := &im.IncomingMessage{
		Platform: im.PlatformLark, UserID: "ou_user1",
		ChatType: im.ChatTypeDirect, MessageID: "om_msg1",
	}

	if err := adapter.SendCardReply(context.Background(), incoming, "answer body"); err != nil {
		t.Fatalf("SendCardReply: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(msgTypes) != 1 || msgTypes[0] != "text" {
		t.Fatalf("msg_types = %v, want a single text reply", msgTypes)
	}
}

// finalizeAnswerPuts returns a fake Open Platform that rejects the first
// `failures` writes to the answer element with a rate-limit code, then accepts.
func finalizeAnswerPuts(t *testing.T, failures int32) (*httptest.Server, *int32) {
	t.Helper()
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "t-xyz", "expire": 7200,
			})
			return
		}
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/elements/"+streamAnswerElemID+"/content") {
			n := atomic.AddInt32(&attempts, 1)
			if n <= failures {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 99991400, "msg": "rate limited",
				})
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	t.Cleanup(srv.Close)
	return srv, &attempts
}

// A rate-limited answer write must be retried instead of aborting finalize: an
// abort is what sent a second, plain-text copy of the answer while the card
// already showed it.
func TestFinalizeStructuredStream_RetriesAnswerElement(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-finalize-retry"
	srv, attempts := finalizeAnswerPuts(t, 1)

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	newPlaceholderTestState(cardID, streamAnswerPlaceholder(adapter.region))
	clearPlaceholderTestState(t, cardID)

	err := adapter.FinalizeStructuredStream(context.Background(), nil, cardID,
		im.IMStreamRender{Answer: "IP 归属 CMDB 资产。"})
	if err != nil {
		t.Fatalf("FinalizeStructuredStream: %v", err)
	}
	if got := atomic.LoadInt32(attempts); got != 2 {
		t.Fatalf("answer writes = %d, want 2 (one rejected, one retried)", got)
	}
}

// When every attempt is rejected the error must surface, so the caller can fall
// back instead of leaving the placeholder on screen forever.
func TestFinalizeStructuredStream_SurfacesPersistentFailure(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-finalize-fail"
	srv, attempts := finalizeAnswerPuts(t, finalizeElementAttempts)

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	newPlaceholderTestState(cardID, streamAnswerPlaceholder(adapter.region))
	clearPlaceholderTestState(t, cardID)

	err := adapter.FinalizeStructuredStream(context.Background(), nil, cardID,
		im.IMStreamRender{Answer: "IP 归属 CMDB 资产。"})
	if err == nil {
		t.Fatal("FinalizeStructuredStream returned nil after every attempt failed")
	}
	if got := atomic.LoadInt32(attempts); got != finalizeElementAttempts {
		t.Fatalf("answer writes = %d, want %d", got, finalizeElementAttempts)
	}
}
