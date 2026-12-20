package realtime_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/storetest"
)

func TestMemoryStoreContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) realtime.Store {
		return realtime.NewMemoryStore()
	})
}

func TestEnvelopeStrictCodec(t *testing.T) {
	raw, err := realtime.EncodeEnvelope(realtime.TypeFollow, "req-1", realtime.FollowBody{Accounts: []string{"bob"}})
	if err != nil {
		t.Fatalf("EncodeEnvelope: %v", err)
	}
	env, err := realtime.DecodeEnvelope(raw)
	if err != nil {
		t.Fatalf("DecodeEnvelope: %v", err)
	}
	if env.V != realtime.ProtocolVersion || env.Type != realtime.TypeFollow || env.ID != "req-1" {
		t.Fatalf("envelope = %+v", env)
	}
	var body realtime.FollowBody
	if err := realtime.DecodeBody(env.Body, &body); err != nil {
		t.Fatalf("DecodeBody: %v", err)
	}
	if len(body.Accounts) != 1 || body.Accounts[0] != "bob" {
		t.Fatalf("body = %+v", body)
	}

	// Refuse wrong version, unknown envelope fields, unknown body fields, and trailing JSON.
	for _, bad := range []string{
		`{"v":2,"type":"ping"}`,
		`{"v":1,"type":"ping","extra":true}`,
		`{"v":1,"type":""}`,
		`{"v":1,"type":"ping"} {"v":1,"type":"ping"}`,
	} {
		if _, err := realtime.DecodeEnvelope([]byte(bad)); err == nil {
			t.Errorf("DecodeEnvelope(%s) succeeded, want error", bad)
		}
	}
	if err := realtime.DecodeBody(json.RawMessage(`{"accounts":["bob"],"unknown":1}`), &body); err == nil {
		t.Fatal("DecodeBody accepted unknown field")
	}
}

// TestValidateAccountFollowsTheTokenSubjectRule checks that ValidateAccount takes the account IDs authtoken.ValidSubject takes, as every online service does.
func TestValidateAccountFollowsTheTokenSubjectRule(t *testing.T) {
	longest := strings.Repeat("a", authtoken.MaxSubjectBytes)
	if err := realtime.ValidateAccount(longest); err != nil {
		t.Fatalf("ValidateAccount(%d-byte account) = %v", len(longest), err)
	}
	for _, bad := range []string{longest + "a", "\xff", "a\x01b", "a\u0085b"} {
		if err := realtime.ValidateAccount(bad); !errors.Is(err, realtime.ErrInvalidAccount) {
			t.Errorf("ValidateAccount(%q) = %v, want ErrInvalidAccount", bad, err)
		}
	}
}

func TestReservedCodesAndValidation(t *testing.T) {
	for _, code := range []int{
		realtime.CodeFriendRequest,
		realtime.CodeFriendAccepted,
		realtime.CodeGroupJoinRequest,
		realtime.CodeGroupJoinAccepted,
		realtime.CodeTournamentRoundEnd,
		realtime.CodeReward,
		realtime.CodePartyInvite,
		realtime.CodePartyJoinRequest,
		realtime.CodePartyJoinAccepted,
		realtime.CodePartyUpdated,
		realtime.CodePartyClosed,
		realtime.CodePartyMatchFound,
		realtime.CodePartyData,
	} {
		if !realtime.IsReservedCode(code) {
			t.Errorf("IsReservedCode(%d) = false, want true", code)
		}
	}
	for _, code := range []int{0, 1, 100} {
		if realtime.IsReservedCode(code) {
			t.Errorf("IsReservedCode(%d) = true, want false", code)
		}
	}

	if err := realtime.ValidateStatus(strings.Repeat("a", realtime.MaxStatusBytes)); err != nil {
		t.Fatalf("128-byte status rejected: %v", err)
	}
	if err := realtime.ValidateStatus(strings.Repeat("a", realtime.MaxStatusBytes+1)); err == nil {
		t.Fatal("129-byte status accepted")
	}
	if err := realtime.ValidateStatus("hello\nworld"); err == nil {
		t.Fatal("status with newline accepted")
	}
	if err := realtime.ValidateStatus(string([]byte{0xff, 0xfe})); err == nil {
		t.Fatal("invalid UTF-8 status accepted")
	}

	// Auth subprotocol round-trip for both token-safe JWTs and tokens needing base64url.
	for _, tok := range []string{
		"eyJhbGciOiJFZERTQSJ9.eyJzdWIiOiJhbGljZSJ9.sig_123-abc",
		"acct:alice/dev+1==",
	} {
		encoded := realtime.EncodeAuthSubprotocol(tok)
		got, ok := realtime.ParseAuthSubprotocol(encoded)
		if !ok || got != tok {
			t.Fatalf("auth subprotocol round-trip(%q) -> %q -> (%q, %v)", tok, encoded, got, ok)
		}
	}
}
