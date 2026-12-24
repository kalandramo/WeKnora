package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// userNameFakePlatform serves the token and contact-user endpoints used by
// FetchUserName.
type userNameFakePlatform struct {
	name    string
	code    int
	msg     string
	paths   []string
	queries []string
	calls   int
}

func (f *userNameFakePlatform) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.paths = append(f.paths, r.URL.Path)
		f.queries = append(f.queries, r.URL.RawQuery)
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "tenant_access_token": "t-username", "expire": 7200,
			})
		case strings.HasPrefix(r.URL.Path, "/open-apis/contact/v3/users/"):
			f.calls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": f.code, "msg": f.msg,
				"data": map[string]any{"user": map[string]any{"name": f.name}},
			})
		default:
			http.NotFound(w, r)
		}
	})
}

func TestFetchUserName_EndToEndAndCache(t *testing.T) {
	useTestHTTPClient(t)
	fake := &userNameFakePlatform{name: "Fengjin Zeng"}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	a, _ := NewAdapter(testRegion(srv.URL), "cli_app", "secret", "", "", "")
	name := a.FetchUserName(context.Background(), "ou_fengjin", "user")
	if name != "Fengjin Zeng" {
		t.Fatalf("FetchUserName = %q, want %q", name, "Fengjin Zeng")
	}
	wantPath := "/open-apis/contact/v3/users/ou_fengjin"
	found := false
	for _, p := range fake.paths {
		if p == wantPath {
			found = true
		}
	}
	if !found {
		t.Errorf("did not call %q; paths = %v", wantPath, fake.paths)
	}
	if len(fake.queries) < 2 || fake.queries[len(fake.queries)-1] != "user_id_type=open_id" {
		t.Errorf("expected user_id_type=open_id query; queries = %v", fake.queries)
	}

	// Second call must be served from the in-process cache (no extra API call).
	callsBefore := fake.calls
	if got := a.FetchUserName(context.Background(), "ou_fengjin", "user"); got != "Fengjin Zeng" {
		t.Fatalf("cached FetchUserName = %q", got)
	}
	if fake.calls != callsBefore {
		t.Fatalf("cache miss: contact API called %d extra time(s)", fake.calls-callsBefore)
	}
}

func TestFetchUserName_DegradesOnFailure(t *testing.T) {
	cases := []struct {
		name       string
		openID     string
		senderType string
		code       int
		contact    string
	}{
		{name: "empty open_id", openID: "", senderType: "user"},
		{name: "bot sender", openID: "ou_bot", senderType: "bot"},
		{name: "app sender", openID: "cli_app", senderType: "app"},
		{name: "invalid open_id", openID: "ou/../evil", senderType: "user"},
		{name: "api code", openID: "ou_ryan", senderType: "user", code: 99991672},
		{name: "empty name", openID: "ou_ryan", senderType: "user", code: 0, contact: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTestHTTPClient(t)
			fake := &userNameFakePlatform{name: tc.contact, code: tc.code}
			srv := httptest.NewServer(fake.handler())
			defer srv.Close()
			a, _ := NewAdapter(testRegion(srv.URL), "cli_app", "secret", "", "", "")
			if got := a.FetchUserName(context.Background(), tc.openID, tc.senderType); got != "" {
				t.Fatalf("FetchUserName(%q, %q) = %q, want empty", tc.openID, tc.senderType, got)
			}
		})
	}
}

func TestParseCallback_AttachesUserName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useTestHTTPClient(t)
	fake := &userNameFakePlatform{name: "Fengjin Zeng"}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	a, _ := NewAdapter(testRegion(srv.URL), "cli_app", "secret", "", "", "")
	body, _ := json.Marshal(map[string]any{
		"header": map[string]any{"event_type": "im.message.receive_v1"},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id":   map[string]string{"open_id": "ou_fengjin"},
				"sender_type": "user",
			},
			"message": map[string]any{
				"message_id":   "om_child",
				"root_id":      "om_root",
				"message_type": "text",
				"chat_type":    "p2p",
				"content":      `{"text":"SCAI 系统 owner 是谁"}`,
			},
		},
	})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))

	incoming, err := a.ParseCallback(c)
	if err != nil || incoming == nil {
		t.Fatalf("ParseCallback: %+v, %v", incoming, err)
	}
	if incoming.UserName != "Fengjin Zeng" {
		t.Fatalf("incoming.UserName = %q, want %q", incoming.UserName, "Fengjin Zeng")
	}
}

func TestAsUserNameFetcher(t *testing.T) {
	a, _ := NewAdapter(RegionFeishu, "id", "secret", "", "", "")
	if uf := asUserNameFetcher(a); uf == nil {
		t.Fatal("asUserNameFetcher(*Adapter) = nil")
	}
	if uf := asUserNameFetcher(nil); uf != nil {
		t.Fatalf("asUserNameFetcher(nil) = %v, want nil", uf)
	}
}
