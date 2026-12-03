package im

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type fakeDirectPolicyStore struct {
	policy *types.IMDirectMessagePolicy
	err    error
	calls  int
}

func (f *fakeDirectPolicyStore) GetByTenant(
	_ context.Context, _ uint64,
) (*types.IMDirectMessagePolicy, error) {
	f.calls++
	return f.policy, f.err
}

func directMessage(userID string, chatType ChatType) *IncomingMessage {
	return &IncomingMessage{UserID: userID, ChatType: chatType}
}

func TestDirectMessagePolicyGroupUnaffected(t *testing.T) {
	store := &fakeDirectPolicyStore{err: errors.New("must not be called")}
	if !AllowDirectMessage(context.Background(), store, directMessage("ou_x", ChatTypeGroup), 1) {
		t.Fatal("group message must bypass the direct-message policy")
	}
	if store.calls != 0 {
		t.Fatalf("group message queried the policy store %d times", store.calls)
	}
}

func TestDirectMessagePolicyNoStoreOrTenant(t *testing.T) {
	msg := directMessage("ou_x", ChatTypeDirect)
	if AllowDirectMessage(context.Background(), nil, msg, 1) {
		t.Fatal("missing store must deny direct messages")
	}
	store := &fakeDirectPolicyStore{policy: &types.IMDirectMessagePolicy{
		Enabled: true, AllowedOpenIDs: `["ou_x"]`,
	}}
	if AllowDirectMessage(context.Background(), store, msg, 0) {
		t.Fatal("zero tenant must deny direct messages")
	}
	if store.calls != 0 {
		t.Fatalf("zero tenant queried the policy store %d times", store.calls)
	}
}

func TestDirectMessagePolicyNoRecord(t *testing.T) {
	store := &fakeDirectPolicyStore{policy: nil}
	if AllowDirectMessage(context.Background(), store, directMessage("ou_x", ChatTypeDirect), 1) {
		t.Fatal("tenant without a policy row must deny direct messages")
	}
}

func TestDirectMessagePolicyReadError(t *testing.T) {
	store := &fakeDirectPolicyStore{err: errors.New("db down")}
	if AllowDirectMessage(context.Background(), store, directMessage("ou_x", ChatTypeDirect), 1) {
		t.Fatal("policy read error must deny direct messages")
	}
}

func TestDirectMessagePolicyDisabled(t *testing.T) {
	store := &fakeDirectPolicyStore{policy: &types.IMDirectMessagePolicy{
		Enabled: false, AllowedOpenIDs: `["ou_x"]`,
	}}
	if AllowDirectMessage(context.Background(), store, directMessage("ou_x", ChatTypeDirect), 1) {
		t.Fatal("disabled switch must deny every direct message")
	}
}

func TestDirectMessagePolicyWhitelist(t *testing.T) {
	store := &fakeDirectPolicyStore{policy: &types.IMDirectMessagePolicy{
		Enabled: true, AllowedOpenIDs: `["ou_a", "ou_x"]`,
	}}
	if !AllowDirectMessage(context.Background(), store, directMessage("ou_x", ChatTypeDirect), 1) {
		t.Fatal("allowlisted open_id must pass")
	}
	if AllowDirectMessage(context.Background(), store, directMessage("ou_y", ChatTypeDirect), 1) {
		t.Fatal("open_id outside the allowlist must be denied")
	}
}

func TestDirectMessagePolicyEmptyWhitelist(t *testing.T) {
	store := &fakeDirectPolicyStore{policy: &types.IMDirectMessagePolicy{
		Enabled: true, AllowedOpenIDs: `[]`,
	}}
	if AllowDirectMessage(context.Background(), store, directMessage("ou_x", ChatTypeDirect), 1) {
		t.Fatal("empty allowlist must deny every direct message")
	}
}

func TestDirectMessagePolicyUnreadableAllowlist(t *testing.T) {
	store := &fakeDirectPolicyStore{policy: &types.IMDirectMessagePolicy{
		Enabled: true, AllowedOpenIDs: `not-json`,
	}}
	if AllowDirectMessage(context.Background(), store, directMessage("ou_x", ChatTypeDirect), 1) {
		t.Fatal("unreadable allowlist must deny every direct message")
	}
}
