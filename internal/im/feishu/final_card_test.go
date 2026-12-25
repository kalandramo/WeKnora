package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
)

// recordedFinalCard captures the authoritative full-card replacement that
// EndStream issues after closing streaming_mode.
type recordedFinalCard struct {
	sequence int
	card     struct {
		Type string `json:"type"`
		Data string `json:"data"`
	}
}

// When a structured stream has a real answer, EndStream must replace the whole
// card entity with a static snapshot carrying the final answer inline. Streaming
// element writes are asynchronous and can be lost when streaming_mode is turned
// off, which otherwise freezes the card on the "正在思考..." placeholder even
// though every CardKit call returned code=0.
func TestEndStreamReplacesCardWithFinalAnswer(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-final-replace"

	var mu sync.Mutex
	var sequences []int
	var replacement recordedFinalCard
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
			return
		}
		var body struct {
			Sequence int    `json:"sequence"`
			Settings string `json:"settings"`
			Card     *struct {
				Type string `json:"type"`
				Data string `json:"data"`
			} `json:"card"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode %s: %v", r.URL.Path, err)
		}
		mu.Lock()
		sequences = append(sequences, body.Sequence)
		if r.Method == http.MethodPut && r.URL.Path == "/open-apis/cardkit/v1/cards/"+cardID && body.Card != nil {
			replacement.sequence = body.Sequence
			replacement.card.Type = body.Card.Type
			replacement.card.Data = body.Card.Data
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	newPlaceholderTestState(cardID, streamAnswerPlaceholder(adapter.region))
	clearPlaceholderTestState(t, cardID)

	ctx := context.Background()
	const answer = "抱歉，这边暂时查不到你之前问过的内容。"
	const summary = "思考 2 轮 · 调用 1 次工具 · 耗时 6s"
	const thinking = "💭 思考 · 检索长期记忆"
	if err := adapter.FinalizeStructuredStream(ctx, nil, cardID, im.IMStreamRender{
		Answer:  answer,
		Summary: summary,
		Thinking: thinking,
	}); err != nil {
		t.Fatalf("FinalizeStructuredStream: %v", err)
	}
	if err := adapter.EndStream(ctx, nil, cardID); err != nil {
		t.Fatalf("EndStream: %v", err)
	}

	if replacement.card.Type != "card_json" {
		t.Fatalf("full-card replacement type = %q, want card_json", replacement.card.Type)
	}
	var decoded struct {
		Schema string `json:"schema"`
		Config struct {
			StreamingMode bool `json:"streaming_mode"`
			Summary       struct {
				Content string `json:"content"`
			} `json:"summary"`
		} `json:"config"`
		Body struct {
			Elements []struct {
				ElementID string `json:"element_id"`
				Content   string `json:"content"`
			} `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(replacement.card.Data), &decoded); err != nil {
		t.Fatalf("decode final card JSON: %v", err)
	}
	if decoded.Schema != "2.0" || decoded.Config.StreamingMode {
		t.Fatalf("final card must be static schema 2.0: schema=%q streaming_mode=%t",
			decoded.Schema, decoded.Config.StreamingMode)
	}
	if want := cardSummaryPreview(answer); decoded.Config.Summary.Content != want {
		t.Errorf("final card config.summary.content = %q, want %q", decoded.Config.Summary.Content, want)
	}
	got := map[string]string{}
	for _, el := range decoded.Body.Elements {
		got[el.ElementID] = el.Content
	}
	if got[streamAnswerElemID] != answer {
		t.Errorf("final answer region = %q, want %q", got[streamAnswerElemID], answer)
	}
	if got[streamSummaryElemID] != summary {
		t.Errorf("final summary region = %q, want %q", got[streamSummaryElemID], summary)
	}
	if strings.Contains(got[streamThinkingElemID], adapter.region.ThinkingText) {
		t.Errorf("final thinking region still holds the create-time placeholder: %q", got[streamThinkingElemID])
	}
	// The replacement must be the last operation, ordered strictly after
	// streaming_mode=false via a strictly increasing sequence.
	mu.Lock()
	defer mu.Unlock()
	if len(sequences) < 2 {
		t.Fatalf("expected settings + full-card replacement, got sequences %v", sequences)
	}
	for i := 1; i < len(sequences); i++ {
		if sequences[i] <= sequences[i-1] {
			t.Errorf("CardKit sequences not strictly increasing: %v", sequences)
		}
	}
	if replacement.sequence != sequences[len(sequences)-1] {
		t.Errorf("replacement sequence %d is not the last operation in %v", replacement.sequence, sequences)
	}
}

// A stream that never produced an answer must not issue a full-card replacement:
// replacing the card would overwrite the "正在思考..." placeholder that the
// chat-list summary logic deliberately leaves alone.
func TestEndStreamSkipsReplacementWithoutAnswer(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-no-replace"

	var mu sync.Mutex
	replacements := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
			return
		}
		if r.Method == http.MethodPut && r.URL.Path == "/open-apis/cardkit/v1/cards/"+cardID {
			mu.Lock()
			replacements++
			mu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	newPlaceholderTestState(cardID, streamAnswerPlaceholder(adapter.region))
	clearPlaceholderTestState(t, cardID)

	if err := adapter.EndStream(context.Background(), nil, cardID); err != nil {
		t.Fatalf("EndStream: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if replacements != 0 {
		t.Fatalf("full-card replacements = %d, want 0 when no answer was produced", replacements)
	}
}

// Legacy single-element streams fill state.content and leave the structured
// answer region on its placeholder. EndStream must not replace the whole card
// with an empty static snapshot in that case; the settings summary still comes
// from state.content.
func TestEndStreamSkipsReplacementForLegacyPath(t *testing.T) {
	useTestHTTPClient(t)
	const cardID = "card-legacy-path"

	var mu sync.Mutex
	replacements := 0
	var settingsRaw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "test-token", "expire": 7200,
			})
			return
		}
		if r.Method == http.MethodPut && r.URL.Path == "/open-apis/cardkit/v1/cards/"+cardID {
			mu.Lock()
			replacements++
			mu.Unlock()
		}
		if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/settings") {
			var body struct {
				Settings string `json:"settings"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			settingsRaw = body.Settings
			mu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
	}))
	defer srv.Close()

	adapter, _ := NewAdapter(testRegion(srv.URL), "app", "secret", "", "", "")
	state := &feishuStreamState{
		regionContent: map[string]string{streamAnswerElemID: streamAnswerPlaceholder(adapter.region)},
	}
	state.content.WriteString("旧路径最终答案")
	registerTestStream(t, cardID, state)

	if err := adapter.EndStream(context.Background(), nil, cardID); err != nil {
		t.Fatalf("EndStream: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if replacements != 0 {
		t.Fatalf("full-card replacements = %d, want 0 for legacy single-element path", replacements)
	}
	if settingsRaw == "" {
		t.Fatal("settings call missing for legacy path")
	}
	var settings struct {
		Config struct {
			Summary struct {
				Content string `json:"content"`
			} `json:"summary"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(settingsRaw), &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if settings.Config.Summary.Content != "旧路径最终答案" {
		t.Errorf("legacy summary = %q, want %q", settings.Config.Summary.Content, "旧路径最终答案")
	}
}

// An empty listSummary (e.g. image-only answer whose preview is blank) must
// omit config.summary rather than write an empty content that blanks the
// chat-list preview, matching cardkitSetStreaming's semantics.
func TestBuildCardJSONOmitsEmptySummary(t *testing.T) {
	static := buildCardJSON(RegionLark, false, "thinking", "summary", "answer", "")
	var decoded struct {
		Config map[string]json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal([]byte(static), &decoded); err != nil {
		t.Fatalf("decode static card: %v", err)
	}
	if _, ok := decoded.Config["summary"]; ok {
		t.Errorf("static card with empty listSummary must omit config.summary: %s", static)
	}
	if _, ok := decoded.Config["streaming_mode"]; !ok {
		t.Errorf("static card must still carry streaming_mode: %s", static)
	}

	streaming := buildStreamingCardJSON(RegionLark)
	decoded.Config = nil
	if err := json.Unmarshal([]byte(streaming), &decoded); err != nil {
		t.Fatalf("decode streaming card: %v", err)
	}
	if _, ok := decoded.Config["summary"]; !ok {
		t.Errorf("initial streaming card must keep its thinking preview in config.summary: %s", streaming)
	}
}
