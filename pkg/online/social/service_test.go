package social_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/storetest"
)

func TestMemoryStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) social.Store {
		return social.NewMemoryStore()
	})
}

func TestMemoryGroupStoreContract(t *testing.T) {
	storetest.RunGroups(t, func(t *testing.T) social.GroupStore {
		return social.NewMemoryGroupStore()
	})
}

func TestServiceInviteRateLimitAndNotifications(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	rt, err := realtime.NewService(realtime.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	var mu sync.Mutex
	var events []social.Event
	notifier := social.NotifierFunc(func(notifyCtx context.Context, ev social.Event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		code := realtime.CodeFriendRequest
		if ev.Kind == social.EventInviteAccepted {
			code = realtime.CodeFriendAccepted
		}
		payload, _ := json.Marshal(ev)
		if _, err := rt.Notify(notifyCtx, realtime.Notification{
			To:         ev.To,
			Code:       code,
			Subject:    string(ev.Kind),
			Sender:     ev.From,
			Content:    payload,
			Persistent: true,
			Created:    ev.At,
		}); err != nil {
			t.Errorf("rt.Notify(%v): %v", ev.Kind, err)
		}
	})

	cfg := social.DefaultConfig()
	cfg.InviteRateLimit = social.RateLimitConfig{Limit: 2, Window: social.Duration(10 * time.Minute)}
	svc, err := social.New(cfg, social.Options{
		Notifier: notifier,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	// Send 2 invites -> fills the rate-limit window.
	if res, err := svc.AddFriend(ctx, "ana", "ben"); err != nil || res != social.AddInvited {
		t.Fatalf("invite 1 = (%q, %v)", res, err)
	}
	if res, err := svc.AddFriend(ctx, "ana", "cid"); err != nil || res != social.AddInvited {
		t.Fatalf("invite 2 = (%q, %v)", res, err)
	}
	// Duplicate add does not fail rate limit and produces no new event.
	if res, err := svc.AddFriend(ctx, "ana", "ben"); err != nil || res != social.AddUnchanged {
		t.Fatalf("duplicate invite = (%q, %v)", res, err)
	}
	// Third distinct outgoing invite hits ErrRateLimited.
	if _, err := svc.AddFriend(ctx, "ana", "dan"); !errors.Is(err, social.ErrRateLimited) {
		t.Fatalf("invite 3 = %v, want ErrRateLimited", err)
	}

	// Accepting an incoming invite while ana's outgoing rate-limit bucket is full MUST succeed.
	if res, err := svc.AddFriend(ctx, "eve", "ana"); err != nil || res != social.AddInvited {
		t.Fatalf("eve->ana = (%q, %v)", res, err)
	}
	if res, err := svc.AddFriend(ctx, "ana", "eve"); err != nil || res != social.AddAccepted {
		t.Fatalf("ana accept eve while rate-limited = (%q, %v)", res, err)
	}

	// Ben accepts ana's invite -> ana receives EventInviteAccepted via notifier & realtime.
	if res, err := svc.AddFriend(ctx, "ben", "ana"); err != nil || res != social.AddAccepted {
		t.Fatalf("ben accept ana = (%q, %v)", res, err)
	}

	benPage, err := rt.ListNotifications(ctx, "ben", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(benPage.Notifications) != 1 || benPage.Notifications[0].Code != realtime.CodeFriendRequest ||
		benPage.Notifications[0].Subject != string(social.EventInviteReceived) || benPage.Notifications[0].Sender != "ana" {
		t.Fatalf("ben notifications = %+v", benPage.Notifications)
	}

	// Ana got invite_received from eve and invite_accepted from ben (ListNotifications is newest first).
	anaPage, err := rt.ListNotifications(ctx, "ana", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	gotAna := make([]string, 0, len(anaPage.Notifications))
	for _, n := range anaPage.Notifications {
		gotAna = append(gotAna, fmt.Sprintf("%d:%s:%s", n.Code, n.Subject, n.Sender))
	}
	if fmt.Sprint(gotAna) != "[-2:friend_invite_accepted:ben -1:friend_invite_received:eve]" {
		t.Fatalf("ana notifications = %v", gotAna)
	}

	// Advancing past the rate-limit window lets ana send new invites again.
	now = now.Add(11 * time.Minute)
	if res, err := svc.AddFriend(ctx, "ana", "dan"); err != nil || res != social.AddInvited {
		t.Fatalf("invite after window = (%q, %v)", res, err)
	}

	// Blocked target returns ErrBlocked without consuming rate-limit quota.
	if err := svc.Block(ctx, "fox", "ana"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddFriend(ctx, "ana", "fox"); !errors.Is(err, social.ErrBlocked) {
		t.Fatalf("blocked add = %v, want ErrBlocked", err)
	}
	if res, err := svc.AddFriend(ctx, "ana", "gus"); err != nil || res != social.AddInvited {
		t.Fatalf("invite after blocked refund = (%q, %v)", res, err)
	}
}

func TestServiceConcurrentRateLimit(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	cfg := social.DefaultConfig()
	cfg.InviteRateLimit = social.RateLimitConfig{Limit: 3, Window: social.Duration(time.Hour)}
	svc, err := social.New(cfg, social.Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 15
	var okCount, limitedCount atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		target := fmt.Sprintf("target-%02d", i)
		go func() {
			defer wg.Done()
			<-start
			res, err := svc.AddFriend(ctx, "spammer", target)
			switch {
			case err == nil && res == social.AddInvited:
				okCount.Add(1)
			case errors.Is(err, social.ErrRateLimited):
				limitedCount.Add(1)
			default:
				t.Errorf("unexpected (%q, %v)", res, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if okCount.Load() != 3 || limitedCount.Load() != workers-3 {
		t.Fatalf("ok=%d limited=%d, want 3 and %d", okCount.Load(), limitedCount.Load(), workers-3)
	}
}

func TestServiceFriendCodesDeterministicCollisionSafeAndRules(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	store := social.NewMemoryStore()

	svc1, err := social.New(social.DefaultConfig(), social.Options{
		Store:         store,
		FriendCodeKey: []byte("test-secret-key"),
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	// Deterministic across fresh services with the same key.
	codeAna, err := svc1.FriendCode(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	svc2, err := social.New(social.DefaultConfig(), social.Options{
		FriendCodeKey: []byte("test-secret-key"),
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	codeAna2, err := svc2.FriendCode(ctx, "ana")
	if err != nil || codeAna != codeAna2 {
		t.Fatalf("non-deterministic code: %q vs %q (%v)", codeAna, codeAna2, err)
	}

	// Pre-occupy ben's attempt-0 code on another account to verify collision-safe retry.
	benAttempt0, err := svc2.FriendCode(ctx, "ben")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetFriendCode(ctx, "squatter", benAttempt0, now); err != nil {
		t.Fatal(err)
	}
	codeBen, err := svc1.FriendCode(ctx, "ben")
	if err != nil {
		t.Fatalf("collision retry failed: %v", err)
	}
	if codeBen == benAttempt0 {
		t.Fatalf("ben got colliding code %q", codeBen)
	}

	// Normalization (lowercase, no dash, spaces) works on lookup and AddFriendByCode.
	messy := "  " + codeAna[:4] + " " + codeAna[5:] + " "
	target, res, err := svc1.AddFriendByCode(ctx, "ben", messy)
	if err != nil || target != "ana" || res != social.AddInvited {
		t.Fatalf("AddFriendByCode invite = (%q, %q, %v)", target, res, err)
	}
	target, res, err = svc1.AddFriendByCode(ctx, "ana", codeBen)
	if err != nil || target != "ben" || res != social.AddAccepted {
		t.Fatalf("AddFriendByCode accept = (%q, %q, %v)", target, res, err)
	}

	// Adding by friend code respects block rules.
	if err := svc1.Block(ctx, "ana", "ben"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc1.AddFriendByCode(ctx, "ben", codeAna); !errors.Is(err, social.ErrBlocked) {
		t.Fatalf("AddFriendByCode across block = %v, want ErrBlocked", err)
	}

	// Disabled friend codes.
	disCfg := social.DefaultConfig()
	disCfg.DisableFriendCodes = true
	disSvc, err := social.New(disCfg, social.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disSvc.FriendCode(ctx, "ana"); !errors.Is(err, social.ErrFriendCodesDisabled) {
		t.Fatalf("disabled FriendCode = %v, want ErrFriendCodesDisabled", err)
	}
	if _, _, err := disSvc.AddFriendByCode(ctx, "ben", codeAna); !errors.Is(err, social.ErrFriendCodesDisabled) {
		t.Fatalf("disabled AddFriendByCode = %v, want ErrFriendCodesDisabled", err)
	}
}

func TestServiceImportFriendsViaAccountsStore(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

	acctStore := accounts.NewMemoryStore()
	for _, tc := range []struct {
		id, steamID string
	}{
		{"ana", "steam-ana"},
		{"ben", "steam-ben"},
		{"cid", "steam-cid"},
		{"dan", "steam-dan"},
		{"eve", "steam-eve"},
	} {
		if err := acctStore.CreateAccount(ctx, accounts.Account{ID: tc.id, Created: now}, "", accounts.Identity{Provider: "steam", Subject: tc.steamID}); err != nil {
			t.Fatal(err)
		}
	}

	cfg := social.DefaultConfig()
	cfg.MaxPendingInvites = 2
	svc, err := social.New(cfg, social.Options{
		Identities: acctStore,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	// cid already invited ana (so importing cid accepts into mutual friendship); dan blocked ana.
	if _, err := svc.AddFriend(ctx, "cid", "ana"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Block(ctx, "dan", "ana"); err != nil {
		t.Fatal(err)
	}

	res, err := svc.ImportFriends(ctx, "ana", "steam", []string{
		"steam-ana",     // self -> unmatched
		"steam-unknown", // no account -> unmatched
		"steam-dan",     // blocked -> skipped in Blocked
		"steam-cid",     // incoming invite -> accepted (mutual friend)
		"steam-ben",     // invited (pending 1/2)
		"steam-ben",     // duplicate subject -> deduplicated
		"steam-eve",     // invited (pending 2/2)
	})
	if err != nil {
		t.Fatalf("ImportFriends: %v", err)
	}
	if fmt.Sprint(res.Added) != "[cid ben eve]" {
		t.Fatalf("Added = %v, want [cid ben eve]", res.Added)
	}
	if fmt.Sprint(res.Blocked) != "[dan]" {
		t.Fatalf("Blocked = %v, want [dan]", res.Blocked)
	}
	if res.Unmatched != 2 || res.LimitReached {
		t.Fatalf("Unmatched=%d LimitReached=%v, want 2 and false", res.Unmatched, res.LimitReached)
	}

	// Verify cid is mutual friend and ben/eve are pending sent invites.
	friends, err := svc.Friends(ctx, "ana", social.StateFriend, "", 10)
	if err != nil || len(friends.Edges) != 1 || friends.Edges[0].Other != "cid" {
		t.Fatalf("friends = (%+v, %v), want [cid]", friends, err)
	}

	// Re-importing steam-cid reports AlreadyConnected; adding a 3rd pending invite stops with LimitReached.
	if err := acctStore.CreateAccount(ctx, accounts.Account{ID: "fox", Created: now}, "", accounts.Identity{Provider: "steam", Subject: "steam-fox"}); err != nil {
		t.Fatal(err)
	}
	res2, err := svc.ImportFriends(ctx, "ana", "steam", []string{"steam-cid", "steam-fox"})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(res2.AlreadyConnected) != "[cid]" || !res2.LimitReached {
		t.Fatalf("second import = %+v", res2)
	}
	if _, err := svc.ImportFriends(ctx, "ana", "steam", []string{"\xff"}); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("invalid utf8 subject = %v, want ErrInvalidQuery", err)
	}
}
