// Package storetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storetest checks a social.Store implementation against the full friend, invite, block, pagination, concurrency and friend-code contract with Run, and a social.GroupStore against the group role, limit, ban, search and concurrency contract with RunGroups. Every store backend (MemoryStore and MemoryGroupStore, sqlitestore, pgstore) calls them from its own tests.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

// Run runs the social.Store contract test suite against stores returned by open.
// Each subtest calls open to get a fresh, empty Store.
func Run(t *testing.T, open func(t *testing.T) social.Store) {
	t.Helper()
	t.Run("InviteAndMutualAccept", func(t *testing.T) { testInviteAndMutualAccept(t, open(t)) })
	t.Run("CancelDeclineAndRemove", func(t *testing.T) { testCancelDeclineAndRemove(t, open(t)) })
	t.Run("BlockOverridesFriendshipAndInvites", func(t *testing.T) { testBlockOverridesFriendshipAndInvites(t, open(t)) })
	t.Run("Limits", func(t *testing.T) { testLimits(t, open(t)) })
	t.Run("CursorPagination", func(t *testing.T) { testCursorPagination(t, open(t)) })
	t.Run("ConcurrentMutualAdds", func(t *testing.T) { testConcurrentMutualAdds(t, open(t)) })
	t.Run("ConcurrentLimits", func(t *testing.T) { testConcurrentLimits(t, open(t)) })
	t.Run("ConcurrentBlockVsAdd", func(t *testing.T) { testConcurrentBlockVsAdd(t, open(t)) })
	t.Run("FriendCodes", func(t *testing.T) { testFriendCodes(t, open(t)) })
	t.Run("InvalidInputs", func(t *testing.T) { testInvalidInputs(t, open(t)) })
}

func testInviteAndMutualAccept(t *testing.T, s social.Store) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 123456789, time.UTC)
	t1 := t0.Add(time.Minute)
	lim := social.AddLimits{MaxFriends: 100, MaxPendingInvites: 50}

	res, err := s.AddFriend(ctx, "ana", "ben", lim, t0)
	if err != nil || res != social.AddInvited {
		t.Fatalf("AddFriend invite = (%q, %v), want (invited, nil)", res, err)
	}
	eAB, ok, err := s.Edge(ctx, "ana", "ben")
	if err != nil || !ok || eAB.State != social.StateInviteSent || !eAB.Updated.Equal(t0.Truncate(time.Millisecond)) {
		t.Fatalf("edge a->b = (%+v, %v, %v)", eAB, ok, err)
	}
	eBA, ok, err := s.Edge(ctx, "ben", "ana")
	if err != nil || !ok || eBA.State != social.StateInviteReceived {
		t.Fatalf("edge b->a = (%+v, %v, %v)", eBA, ok, err)
	}

	// Re-sending an already pending invite is idempotent.
	res, err = s.AddFriend(ctx, "ana", "ben", lim, t1)
	if err != nil || res != social.AddUnchanged {
		t.Fatalf("repeat invite = (%q, %v), want (unchanged, nil)", res, err)
	}

	// Reciprocal add promotes both sides atomically to StateFriend.
	res, err = s.AddFriend(ctx, "ben", "ana", lim, t1)
	if err != nil || res != social.AddAccepted {
		t.Fatalf("mutual accept = (%q, %v), want (accepted, nil)", res, err)
	}
	for _, pair := range [][2]string{{"ana", "ben"}, {"ben", "ana"}} {
		e, ok, err := s.Edge(ctx, pair[0], pair[1])
		if err != nil || !ok || e.State != social.StateFriend || !e.Updated.Equal(t1.Truncate(time.Millisecond)) {
			t.Fatalf("edge %s->%s = (%+v, %v, %v), want friend", pair[0], pair[1], e, ok, err)
		}
	}

	// Adding an existing friend is idempotent and preserves StateFriend.
	res, err = s.AddFriend(ctx, "ana", "ben", lim, t1.Add(time.Minute))
	if err != nil || res != social.AddUnchanged {
		t.Fatalf("re-add friend = (%q, %v), want (unchanged, nil)", res, err)
	}
	e, ok, err := s.Edge(ctx, "ana", "ben")
	if err != nil || !ok || e.State != social.StateFriend {
		t.Fatalf("edge after re-add = (%+v, %v, %v)", e, ok, err)
	}
}

func testCancelDeclineAndRemove(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lim := social.AddLimits{MaxFriends: 100, MaxPendingInvites: 50}

	// Cancel outgoing invite.
	if _, err := s.AddFriend(ctx, "ana", "ben", lim, now); err != nil {
		t.Fatal(err)
	}
	removed, err := s.RemoveFriend(ctx, "ana", "ben")
	if err != nil || !removed {
		t.Fatalf("cancel invite = (%v, %v), want (true, nil)", removed, err)
	}
	if _, ok, _ := s.Edge(ctx, "ana", "ben"); ok {
		t.Fatal("ana->ben still present after cancel")
	}
	if _, ok, _ := s.Edge(ctx, "ben", "ana"); ok {
		t.Fatal("ben->ana still present after cancel")
	}
	if removed, err := s.RemoveFriend(ctx, "ana", "ben"); err != nil || removed {
		t.Fatalf("second cancel = (%v, %v), want (false, nil)", removed, err)
	}

	// Decline incoming invite.
	if _, err := s.AddFriend(ctx, "ana", "ben", lim, now); err != nil {
		t.Fatal(err)
	}
	removed, err = s.RemoveFriend(ctx, "ben", "ana")
	if err != nil || !removed {
		t.Fatalf("decline invite = (%v, %v), want (true, nil)", removed, err)
	}
	if _, ok, _ := s.Edge(ctx, "ana", "ben"); ok {
		t.Fatal("ana->ben still present after decline")
	}

	// Remove mutual friendship.
	_, _ = s.AddFriend(ctx, "ana", "ben", lim, now)
	_, _ = s.AddFriend(ctx, "ben", "ana", lim, now)
	removed, err = s.RemoveFriend(ctx, "ana", "ben")
	if err != nil || !removed {
		t.Fatalf("unfriend = (%v, %v), want (true, nil)", removed, err)
	}
	for _, pair := range [][2]string{{"ana", "ben"}, {"ben", "ana"}} {
		if _, ok, _ := s.Edge(ctx, pair[0], pair[1]); ok {
			t.Fatalf("edge %s->%s still present after unfriend", pair[0], pair[1])
		}
	}
}

func testBlockOverridesFriendshipAndInvites(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lim := social.AddLimits{MaxFriends: 100, MaxPendingInvites: 50}

	// Establish mutual friendship, then block.
	_, _ = s.AddFriend(ctx, "ana", "ben", lim, now)
	_, _ = s.AddFriend(ctx, "ben", "ana", lim, now)
	if err := s.Block(ctx, "ana", "ben", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	// Both directions report blocked, reverse friend edge is gone.
	if blocked, err := s.Blocked(ctx, "ana", "ben"); err != nil || !blocked {
		t.Fatalf("Blocked(ana, ben) = (%v, %v)", blocked, err)
	}
	if blocked, err := s.Blocked(ctx, "ben", "ana"); err != nil || !blocked {
		t.Fatalf("Blocked(ben, ana) = (%v, %v)", blocked, err)
	}
	if _, ok, _ := s.Edge(ctx, "ben", "ana"); ok {
		t.Fatal("block left friendship on blocked side")
	}
	if _, err := s.AddFriend(ctx, "ana", "ben", lim, now); !errors.Is(err, social.ErrBlocked) {
		t.Fatalf("AddFriend(ana, ben) = %v, want ErrBlocked", err)
	}
	if _, err := s.AddFriend(ctx, "ben", "ana", lim, now); !errors.Is(err, social.ErrBlocked) {
		t.Fatalf("AddFriend(ben, ana) = %v, want ErrBlocked", err)
	}

	// RemoveFriend and Unblock by the blocked side cannot lift the block.
	if removed, err := s.RemoveFriend(ctx, "ben", "ana"); err != nil || removed {
		t.Fatalf("RemoveFriend(ben, ana) = (%v, %v), want (false, nil)", removed, err)
	}
	if removed, err := s.RemoveFriend(ctx, "ana", "ben"); err != nil || removed {
		t.Fatalf("RemoveFriend(ana, ben) = (%v, %v), want (false, nil)", removed, err)
	}
	if unblocked, err := s.Unblock(ctx, "ben", "ana"); err != nil || unblocked {
		t.Fatalf("Unblock(ben, ana) = (%v, %v), want (false, nil)", unblocked, err)
	}

	// Mutual blocks stay independent: ben blocking ana keeps ana's block intact.
	if err := s.Block(ctx, "ben", "ana", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if unblocked, err := s.Unblock(ctx, "ana", "ben"); err != nil || !unblocked {
		t.Fatalf("Unblock(ana, ben) = (%v, %v), want (true, nil)", unblocked, err)
	}
	if blocked, err := s.Blocked(ctx, "ana", "ben"); err != nil || !blocked {
		t.Fatalf("Blocked after one side unblocked = (%v, %v), want true", blocked, err)
	}
	if unblocked, err := s.Unblock(ctx, "ben", "ana"); err != nil || !unblocked {
		t.Fatalf("Unblock(ben, ana) = (%v, %v), want (true, nil)", unblocked, err)
	}
	if blocked, err := s.Blocked(ctx, "ana", "ben"); err != nil || blocked {
		t.Fatalf("Blocked after both unblocked = (%v, %v), want false", blocked, err)
	}

	// Block also overrides a pending invite.
	if _, err := s.AddFriend(ctx, "cid", "dan", lim, now); err != nil {
		t.Fatal(err)
	}
	if err := s.Block(ctx, "dan", "cid", now); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Edge(ctx, "cid", "dan"); ok {
		t.Fatal("block did not clear pending invite on inviter side")
	}
}

func testLimits(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	// MaxPendingInvites cap.
	lim := social.AddLimits{MaxFriends: 2, MaxPendingInvites: 1}
	if _, err := s.AddFriend(ctx, "ana", "b1", lim, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFriend(ctx, "ana", "b2", lim, now); !errors.Is(err, social.ErrLimit) {
		t.Fatalf("second pending invite = %v, want ErrLimit", err)
	}
	if _, err := s.RemoveFriend(ctx, "ana", "b1"); err != nil {
		t.Fatal(err)
	}

	// MaxFriends cap on new invite AND on accept (both sides).
	lim = social.AddLimits{MaxFriends: 1, MaxPendingInvites: 5}
	if _, err := s.AddFriend(ctx, "ana", "b1", lim, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFriend(ctx, "b1", "ana", lim, now); err != nil {
		t.Fatal(err)
	}
	// ana is at MaxFriends=1, so she cannot send a new invite.
	if _, err := s.AddFriend(ctx, "ana", "b2", lim, now); !errors.Is(err, social.ErrLimit) {
		t.Fatalf("invite past MaxFriends = %v, want ErrLimit", err)
	}
	// b2 has 0 friends, so b2 CAN invite ana, but ana cannot accept while at MaxFriends=1.
	if _, err := s.AddFriend(ctx, "b2", "ana", lim, now); err != nil {
		t.Fatalf("b2 inviting full ana = %v", err)
	}
	if _, err := s.AddFriend(ctx, "ana", "b2", lim, now); !errors.Is(err, social.ErrLimit) {
		t.Fatalf("accept past acceptor MaxFriends = %v, want ErrLimit", err)
	}
	// Similarly, if inviter hits MaxFriends before acceptor accepts, accept fails with ErrLimit.
	if _, err := s.AddFriend(ctx, "c1", "c2", lim, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFriend(ctx, "c1", "c3", lim, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFriend(ctx, "c3", "c1", lim, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFriend(ctx, "c2", "c1", lim, now); !errors.Is(err, social.ErrLimit) {
		t.Fatalf("accept past inviter MaxFriends = %v, want ErrLimit", err)
	}
}

func testCursorPagination(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lim := social.AddLimits{MaxFriends: 100, MaxPendingInvites: 100}

	// Create mixed edge types for "ana".
	for _, friend := range []string{"u05", "u01", "u03", "u04", "u02"} {
		_, _ = s.AddFriend(ctx, "ana", friend, lim, now)
		_, _ = s.AddFriend(ctx, friend, "ana", lim, now)
	}
	_, _ = s.AddFriend(ctx, "ana", "sent1", lim, now)
	_, _ = s.AddFriend(ctx, "recv1", "ana", lim, now)
	_ = s.Block(ctx, "ana", "blk1", now)

	// Paginate friends 2 at a time.
	var got []string
	cursor := ""
	for {
		page, err := s.Friends(ctx, "ana", social.StateFriend, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range page.Edges {
			if e.State != social.StateFriend || e.Account != "ana" {
				t.Fatalf("unexpected edge %+v", e)
			}
			got = append(got, e.Other)
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	want := []string{"u01", "u02", "u03", "u04", "u05"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("paginated friends = %v, want %v", got, want)
	}

	// Filter each other state.
	for _, tc := range []struct {
		state social.EdgeState
		want  string
	}{
		{social.StateInviteSent, "sent1"},
		{social.StateInviteReceived, "recv1"},
		{social.StateBlocked, "blk1"},
	} {
		page, err := s.Friends(ctx, "ana", tc.state, "", 10)
		if err != nil || len(page.Edges) != 1 || page.Edges[0].Other != tc.want || page.Next != "" {
			t.Fatalf("Friends(%s) = (%+v, %v), want [%s]", tc.state, page, err, tc.want)
		}
	}

	// Empty state lists all 8 edges in deterministic ascending Other order.
	all, err := s.Friends(ctx, "ana", "", "", 50)
	if err != nil || len(all.Edges) != 8 {
		t.Fatalf("all edges = (%d, %v), want 8", len(all.Edges), err)
	}
	for i := 1; i < len(all.Edges); i++ {
		if all.Edges[i-1].Other >= all.Edges[i].Other {
			t.Fatalf("edges not strictly ascending: %v", all.Edges)
		}
	}
}

func testConcurrentMutualAdds(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lim := social.AddLimits{MaxFriends: 100, MaxPendingInvites: 100}

	for round := 0; round < 20; round++ {
		a := fmt.Sprintf("acct-a-%02d", round)
		b := fmt.Sprintf("acct-b-%02d", round)
		var wg sync.WaitGroup
		var invited, accepted atomic.Int32
		errs := make(chan error, 2)
		start := make(chan struct{})

		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			res, err := s.AddFriend(ctx, a, b, lim, now)
			if err != nil {
				errs <- err
				return
			}
			if res == social.AddInvited {
				invited.Add(1)
			} else if res == social.AddAccepted {
				accepted.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			res, err := s.AddFriend(ctx, b, a, lim, now)
			if err != nil {
				errs <- err
				return
			}
			if res == social.AddInvited {
				invited.Add(1)
			} else if res == social.AddAccepted {
				accepted.Add(1)
			}
		}()
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d error: %v", round, err)
		}
		if invited.Load() != 1 || accepted.Load() != 1 {
			t.Fatalf("round %d: invited=%d accepted=%d, want 1 and 1", round, invited.Load(), accepted.Load())
		}
		eAB, okAB, err := s.Edge(ctx, a, b)
		if err != nil || !okAB || eAB.State != social.StateFriend {
			t.Fatalf("round %d a->b = (%+v, %v, %v), want friend", round, eAB, okAB, err)
		}
		eBA, okBA, err := s.Edge(ctx, b, a)
		if err != nil || !okBA || eBA.State != social.StateFriend {
			t.Fatalf("round %d b->a = (%+v, %v, %v), want friend", round, eBA, okBA, err)
		}
	}
}

func testConcurrentLimits(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lim := social.AddLimits{MaxFriends: 100, MaxPendingInvites: 3}

	const workers = 12
	var wg sync.WaitGroup
	var okCount, limitCount atomic.Int32
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		target := fmt.Sprintf("peer-%02d", i)
		go func() {
			defer wg.Done()
			<-start
			res, err := s.AddFriend(ctx, "sender", target, lim, now)
			switch {
			case err == nil && res == social.AddInvited:
				okCount.Add(1)
			case errors.Is(err, social.ErrLimit):
				limitCount.Add(1)
			default:
				t.Errorf("unexpected result (%q, %v)", res, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if okCount.Load() != 3 || limitCount.Load() != workers-3 {
		t.Fatalf("ok=%d limit=%d, want 3 and %d", okCount.Load(), limitCount.Load(), workers-3)
	}
	page, err := s.Friends(ctx, "sender", social.StateInviteSent, "", 50)
	if err != nil || len(page.Edges) != 3 {
		t.Fatalf("stored invites = (%d, %v), want 3", len(page.Edges), err)
	}
}

func testConcurrentBlockVsAdd(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	lim := social.AddLimits{MaxFriends: 100, MaxPendingInvites: 100}

	for round := 0; round < 15; round++ {
		a := fmt.Sprintf("blk-a-%02d", round)
		b := fmt.Sprintf("blk-b-%02d", round)
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			if err := s.Block(ctx, a, b, now); err != nil {
				t.Errorf("block err: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			_, err := s.AddFriend(ctx, b, a, lim, now)
			if err != nil && !errors.Is(err, social.ErrBlocked) {
				t.Errorf("add err: %v", err)
			}
		}()
		close(start)
		wg.Wait()

		// Regardless of serialization order, after both finish a blocks b and b has no non-block edge to a.
		eAB, okAB, err := s.Edge(ctx, a, b)
		if err != nil || !okAB || eAB.State != social.StateBlocked {
			t.Fatalf("round %d a->b = (%+v, %v, %v), want blocked", round, eAB, okAB, err)
		}
		if eBA, okBA, err := s.Edge(ctx, b, a); err != nil || okBA {
			t.Fatalf("round %d b->a = (%+v, %v, %v), want absent", round, eBA, okBA, err)
		}
	}
}

func testFriendCodes(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	if _, err := s.FriendCode(ctx, "ana"); !errors.Is(err, social.ErrNotFound) {
		t.Fatalf("initial FriendCode = %v, want ErrNotFound", err)
	}
	if _, err := s.AccountByFriendCode(ctx, "ABCD-2345"); !errors.Is(err, social.ErrNotFound) {
		t.Fatalf("missing AccountByFriendCode = %v, want ErrNotFound", err)
	}

	code, err := s.SetFriendCode(ctx, "ana", "ABCD-2345", now)
	if err != nil || code != "ABCD-2345" {
		t.Fatalf("SetFriendCode = (%q, %v)", code, err)
	}
	// Setting again for the same account returns the existing code idempotently.
	code, err = s.SetFriendCode(ctx, "ana", "ZZZZ-9999", now)
	if err != nil || code != "ABCD-2345" {
		t.Fatalf("second SetFriendCode = (%q, %v), want existing ABCD-2345", code, err)
	}
	// Another account claiming the same code gets ErrTaken.
	if _, err := s.SetFriendCode(ctx, "ben", "ABCD-2345", now); !errors.Is(err, social.ErrTaken) {
		t.Fatalf("collision SetFriendCode = %v, want ErrTaken", err)
	}
	gotCode, err := s.FriendCode(ctx, "ana")
	if err != nil || gotCode != "ABCD-2345" {
		t.Fatalf("FriendCode = (%q, %v)", gotCode, err)
	}
	owner, err := s.AccountByFriendCode(ctx, "ABCD-2345")
	if err != nil || owner != "ana" {
		t.Fatalf("AccountByFriendCode = (%q, %v)", owner, err)
	}
}

func testInvalidInputs(t *testing.T, s social.Store) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	if _, err := s.AddFriend(ctx, "ana", "ana", social.AddLimits{}, now); !errors.Is(err, social.ErrInvalidAccount) {
		t.Fatalf("self AddFriend = %v, want ErrInvalidAccount", err)
	}
	if _, err := s.AddFriend(ctx, "", "ben", social.AddLimits{}, now); !errors.Is(err, social.ErrInvalidAccount) {
		t.Fatalf("empty AddFriend = %v, want ErrInvalidAccount", err)
	}
	if err := s.Block(ctx, "ana", "ana", now); !errors.Is(err, social.ErrInvalidAccount) {
		t.Fatalf("self Block = %v, want ErrInvalidAccount", err)
	}
	// Account IDs follow the token subject rule every online service shares, authtoken.ValidSubject.
	longest := strings.Repeat("a", authtoken.MaxSubjectBytes)
	if _, err := s.Friends(ctx, longest, "", "", 10); err != nil {
		t.Fatalf("Friends of a %d-byte account = %v", len(longest), err)
	}
	for _, bad := range []string{longest + "a", "\xff", "a\x01b", "a\u0085b"} {
		if _, err := s.Friends(ctx, bad, "", "", 10); !errors.Is(err, social.ErrInvalidAccount) {
			t.Fatalf("Friends of account %q = %v, want ErrInvalidAccount", bad, err)
		}
	}
	if _, err := s.Friends(ctx, "ana", social.EdgeState("bogus"), "", 10); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("bogus state = %v, want ErrInvalidQuery", err)
	}
	if _, err := s.Friends(ctx, "ana", "", "", 0); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("zero limit = %v, want ErrInvalidQuery", err)
	}
	if _, err := s.Friends(ctx, "ana", "", "", social.MaxFriendsPageLimit+1); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("huge limit = %v, want ErrInvalidQuery", err)
	}
	if _, err := s.Friends(ctx, "ana", "", "\xff", 10); !errors.Is(err, social.ErrInvalidQuery) {
		t.Fatalf("invalid utf8 cursor = %v, want ErrInvalidQuery", err)
	}
}
