package feishu

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/logger"
)

const (
	userNameLookupTimeout = 3 * time.Second
	userNameCacheTTL      = 30 * time.Minute
	userNameCacheMax      = 4096
)

type cachedUserName struct {
	name string
	exp  time.Time
}

// userNameFetcher resolves a Feishu sender's display name from its open_id.
// Implemented by Adapter and consumed by LongConnClient so both webhook and
// WebSocket paths populate IncomingMessage.UserName identically. Test doubles
// that only implement botOpenIDProvider remain network-free.
type userNameFetcher interface {
	FetchUserName(ctx context.Context, openID, senderType string) string
}

var _ userNameFetcher = (*Adapter)(nil)

// FetchUserName resolves a Feishu sender's display name via the contact API
// (GET /open-apis/contact/v3/users/:user_id?user_id_type=open_id) and caches
// successful results in-process for userNameCacheTTL. The resolved name feeds
// group-mode speaker attribution in internal/im/service.go
// (applyGroupSpeakerLabel -> groupSpeakerLabel); when unavailable, the caller
// falls back to the short open_id suffix.
//
// Required app scope: contact:user.base:readonly (or contact:user.employee:readonly).
// Bot/app senders are skipped (no human display name), and any failure — token
// error, missing permission, non-zero code, empty name — degrades to "" and
// never blocks the incoming message pipeline.
func (a *Adapter) FetchUserName(ctx context.Context, openID, senderType string) string {
	openID = strings.TrimSpace(openID)
	if openID == "" || senderType == "bot" || senderType == "app" {
		return ""
	}
	if name, ok := a.getCachedUserName(openID); ok {
		return name
	}
	if !feishuSafePathParam(openID) {
		logger.Warnf(ctx, "[%s] invalid open_id for user name lookup: %q", a.region.Label, openID)
		return ""
	}

	lookupCtx, cancel := context.WithTimeout(ctx, userNameLookupTimeout)
	defer cancel()

	accessToken, err := a.getTenantAccessToken(lookupCtx)
	if err != nil {
		logger.Warnf(ctx, "[%s] user name lookup: get access token failed: open_id=%s err=%v",
			a.region.Label, openID, err)
		return ""
	}

	apiURL := a.api("/open-apis/contact/v3/users/%s?user_id_type=open_id", openID)
	req, err := http.NewRequestWithContext(lookupCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		logger.Warnf(ctx, "[%s] user name lookup: create request failed: open_id=%s err=%v",
			a.region.Label, openID, err)
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := httpClient.Do(req)
	if err != nil {
		logger.Warnf(ctx, "[%s] user name lookup: request failed: open_id=%s err=%v",
			a.region.Label, openID, err)
		return ""
	}
	defer func() { _ = resp.Body.Close() }()

	var result struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			User struct {
				Name string `json:"name"`
			} `json:"user"`
		} `json:"data"`
	}
	if err := im.DecodeIMResponse(resp.Body, &result); err != nil {
		logger.Warnf(ctx, "[%s] user name lookup: decode response failed: open_id=%s err=%v",
			a.region.Label, openID, err)
		return ""
	}
	if result.Code != 0 {
		logger.Warnf(ctx, "[%s] user name lookup: API error: open_id=%s code=%d msg=%s",
			a.region.Label, openID, result.Code, result.Msg)
		return ""
	}
	name := strings.TrimSpace(result.Data.User.Name)
	if name == "" {
		return ""
	}
	a.setCachedUserName(openID, name)
	return name
}

func (a *Adapter) getCachedUserName(openID string) (string, bool) {
	a.userNameMu.RLock()
	entry, ok := a.userNameCache[openID]
	a.userNameMu.RUnlock()
	if ok && time.Now().Before(entry.exp) {
		return entry.name, true
	}
	return "", false
}

func (a *Adapter) setCachedUserName(openID, name string) {
	a.userNameMu.Lock()
	defer a.userNameMu.Unlock()
	if a.userNameCache == nil {
		a.userNameCache = make(map[string]cachedUserName)
	}
	now := time.Now()
	if len(a.userNameCache) >= userNameCacheMax {
		for k, v := range a.userNameCache {
			if now.After(v.exp) {
				delete(a.userNameCache, k)
			}
		}
		if len(a.userNameCache) >= userNameCacheMax {
			a.userNameCache = make(map[string]cachedUserName)
		}
	}
	a.userNameCache[openID] = cachedUserName{name: name, exp: now.Add(userNameCacheTTL)}
}
