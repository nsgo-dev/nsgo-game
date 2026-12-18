package social_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

func TestPartyLifecycle(t *testing.T) {
	p := social.NewParties()
	x := p.Create("a", 2, true)
	if _, e := p.Join(x.ID, "b"); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Join(x.ID, "c"); !errors.Is(e, social.ErrPartyFull) {
		t.Fatal(e)
	}
	y := p.Leave(x.ID, "a")
	if y.Leader != "b" {
		t.Fatalf("leader=%s", y.Leader)
	}
}

func TestPartyMembershipChangeCancelsPending(t *testing.T) {
	p := social.NewParties()
	x := p.Create("a", 2, true)
	p.SetPending(x.ID, true)
	y, err := p.Join(x.ID, "b")
	if err != nil || y.Pending {
		t.Fatalf("join kept the party pending: %+v %v", y, err)
	}
	if again, err := p.Join(x.ID, "b"); err != nil || len(again.Members) != 2 {
		t.Fatalf("rejoining a full party = %+v %v", again, err)
	}
	p.SetPending(x.ID, true)
	if z := p.Leave(x.ID, "b"); z.Pending {
		t.Fatal("leave kept the party pending")
	}
}

type notifRecorder struct {
	mu   sync.Mutex
	list []realtime.Notification
}

func (r *notifRecorder) NotifyPartyEvent(_ context.Context, n realtime.Notification) {
	r.mu.Lock()
	r.list = append(r.list, n)
	r.mu.Unlock()
}

func (r *notifRecorder) takeAll() []realtime.Notification {
	r.mu.Lock()
	out := append([]realtime.Notification(nil), r.list...)
	r.list = nil
	r.mu.Unlock()
	return out
}

func TestPartyServiceOpenClosedJoinsLimitsAndAuth(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	rec := &notifRecorder{}
	friends, err := social.New(social.DefaultConfig(), social.Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := friends.Block(ctx, "alice", "eve"); err != nil {
		t.Fatal(err)
	}

	svc, err := social.NewPartyService(social.PartyOptions{
		Notifier:           rec,
		Friends:            friends,
		MaxPartySize:       4,
		MaxPendingRequests: 2,
		MaxPendingInvites:  2,
		InviteTTL:          time.Minute,
		Now:                func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close() }()

	// Open party: direct join up to MaxSize; blocked player refused; duplicate join unchanged.
	openP, err := svc.Create(ctx, "alice", 2, true, "casual")
	if err != nil {
		t.Fatal(err)
	}
	if openP.Leader != "alice" || !openP.Open || openP.MaxSize != 2 || openP.Label != "casual" {
		t.Fatalf("unexpected created party: %+v", openP)
	}
	if _, _, err := svc.Join(ctx, openP.ID, "eve"); !errors.Is(err, social.ErrBlocked) {
		t.Fatalf("blocked join = %v, want ErrBlocked", err)
	}
	joined, res, err := svc.Join(ctx, openP.ID, "bob")
	if err != nil || res != social.PartyJoined || len(joined.Members) != 2 {
		t.Fatalf("open join = (%+v, %q, %v)", joined, res, err)
	}
	if _, res2, err := svc.Join(ctx, openP.ID, "bob"); err != nil || res2 != social.PartyUnchanged {
		t.Fatalf("rejoin = (%q, %v)", res2, err)
	}
	if _, _, err := svc.Join(ctx, openP.ID, "carol"); !errors.Is(err, social.ErrPartyFull) {
		t.Fatalf("full join = %v, want ErrPartyFull", err)
	}

	// Closed party: join records request and notifies leader; non-leader cannot accept.
	closedP, err := svc.Create(ctx, "alice", 2, false, "ranked")
	if err != nil {
		t.Fatal(err)
	}
	rec.takeAll()

	reqP, res, err := svc.Join(ctx, closedP.ID, "bob")
	if err != nil || res != social.PartyRequested || len(reqP.Requests) != 1 {
		t.Fatalf("closed join = (%+v, %q, %v)", reqP, res, err)
	}
	notifs := rec.takeAll()
	if len(notifs) != 1 || notifs[0].To != "alice" || notifs[0].Code != realtime.CodePartyJoinRequest {
		t.Fatalf("join request notifications = %+v", notifs)
	}
	// Self-approval of a join request is refused.
	if _, err := svc.Accept(ctx, closedP.ID, "bob", "bob"); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("self-accept = %v, want ErrPartyPermission", err)
	}
	// Request cap enforced.
	if _, _, err := svc.Join(ctx, closedP.ID, "carol"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Join(ctx, closedP.ID, "dave"); !errors.Is(err, social.ErrPartyFull) {
		t.Fatalf("3rd request = %v, want ErrPartyFull", err)
	}

	// Leader accepts bob, then cannot accept carol because MaxSize=2.
	accP, err := svc.Accept(ctx, closedP.ID, "alice", "bob")
	if err != nil || len(accP.Members) != 2 {
		t.Fatalf("accept bob = (%+v, %v)", accP, err)
	}
	if _, err := svc.Accept(ctx, closedP.ID, "alice", "carol"); !errors.Is(err, social.ErrPartyFull) {
		t.Fatalf("accept over capacity = %v, want ErrPartyFull", err)
	}
	// Leader declines carol's pending request.
	decP, err := svc.Decline(ctx, closedP.ID, "alice", "carol")
	if err != nil || len(decP.Requests) != 0 {
		t.Fatalf("decline carol = (%+v, %v)", decP, err)
	}

	// Non-leader cannot kick, promote, set open/label, or close.
	if _, err := svc.Kick(ctx, closedP.ID, "bob", "alice"); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-leader kick = %v", err)
	}
	if _, err := svc.Promote(ctx, closedP.ID, "bob", "bob"); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-leader promote = %v", err)
	}
	if _, err := svc.SetOpen(ctx, closedP.ID, "bob", true); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-leader setOpen = %v", err)
	}
	if _, err := svc.SetLabel(ctx, closedP.ID, "bob", "x"); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-leader setLabel = %v", err)
	}
	if err := svc.CloseParty(ctx, closedP.ID, "bob"); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-leader close = %v", err)
	}

	// Invalid label refused.
	if _, err := svc.SetLabel(ctx, closedP.ID, "alice", "bad\nlabel"); !errors.Is(err, social.ErrPartyInvalid) {
		t.Fatalf("control label = %v", err)
	}
	if _, err := svc.SetLabel(ctx, closedP.ID, "alice", strings.Repeat("a", social.MaxPartyLabelBytes+1)); !errors.Is(err, social.ErrPartyInvalid) {
		t.Fatalf("oversized label = %v", err)
	}

	// Invite to closed party with TTL expiry.
	closedP2, err := svc.Create(ctx, "alice", 3, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Invite(ctx, closedP2.ID, "alice", "eve"); !errors.Is(err, social.ErrBlocked) {
		t.Fatalf("invite blocked = %v", err)
	}
	if err := svc.Invite(ctx, closedP2.ID, "alice", "bob"); err != nil {
		t.Fatal(err)
	}
	// Invitee joins closed party before TTL expires.
	if _, res, err := svc.Join(ctx, closedP2.ID, "bob"); err != nil || res != social.PartyJoined {
		t.Fatalf("invited join = (%q, %v)", res, err)
	}
	// Non-leader cannot invite to closed party.
	if err := svc.Invite(ctx, closedP2.ID, "bob", "carol"); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-leader closed invite = %v", err)
	}
	// Leader invites carol, then time passes invite TTL -> carol gets a join request instead of direct join.
	if err := svc.Invite(ctx, closedP2.ID, "alice", "carol"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if _, res, err := svc.Join(ctx, closedP2.ID, "carol"); err != nil || res != social.PartyRequested {
		t.Fatalf("expired invite join = (%q, %v), want requested", res, err)
	}
}

func TestPartyServiceLeaderHandoverAndGracePeriod(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	mm := gameserver.NewMatchmaker(4)
	rec := &notifRecorder{}

	svc, err := social.NewPartyService(social.PartyOptions{
		Notifier:          rec,
		Matchmaker:        mm,
		LeaderGracePeriod: 10 * time.Second,
		Now:               func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close() }()

	p, err := svc.Create(ctx, "alice", 4, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Join(ctx, p.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Join(ctx, p.ID, "carol"); err != nil {
		t.Fatal(err)
	}

	// Queue party, then leader disconnects and reconnects within grace period: keeps lead & ticket.
	if _, err := svc.Queue(ctx, p.ID, "alice", "coop", "us", social.QueueProperties{}); err != nil {
		t.Fatal(err)
	}
	svc.HandleDisconnect("alice")
	now = now.Add(5 * time.Second)
	if n := svc.SweepDisconnected(ctx); n != 0 {
		t.Fatalf("swept too early: %d", n)
	}
	svc.HandleReconnect("alice")
	now = now.Add(10 * time.Second)
	if n := svc.SweepDisconnected(ctx); n != 0 {
		t.Fatalf("swept after reconnect: %d", n)
	}
	got, err := svc.Get(ctx, p.ID)
	if err != nil || got.Leader != "alice" || !got.Pending || mm.Len() != 1 {
		t.Fatalf("after reconnect = (%+v, err=%v, mm=%d)", got, err, mm.Len())
	}

	// Leader disconnects past grace period -> removed, oldest member ("bob") takes lead, pending ticket cancelled.
	rec.takeAll()
	svc.HandleDisconnect("alice")
	now = now.Add(11 * time.Second)
	if n := svc.SweepDisconnected(ctx); n != 1 {
		t.Fatalf("SweepDisconnected = %d, want 1", n)
	}
	if mm.Len() != 0 {
		t.Fatalf("pending ticket not cancelled after disconnect handover: mm.Len=%d", mm.Len())
	}
	got, err = svc.Get(ctx, p.ID)
	if err != nil || got.Leader != "bob" || got.Pending || len(got.Members) != 2 {
		t.Fatalf("after disconnect timeout = (%+v, %v)", got, err)
	}

	// Promote carol, then carol leaves -> bob (oldest remaining) becomes leader.
	if _, err := svc.Promote(ctx, p.ID, "bob", "carol"); err != nil {
		t.Fatal(err)
	}
	got, err = svc.Leave(ctx, p.ID, "carol")
	if err != nil || got.Leader != "bob" {
		t.Fatalf("leave after promote = (%+v, %v)", got, err)
	}
	// Last member leaves -> party disbanded.
	last, err := svc.Leave(ctx, p.ID, "bob")
	if err != nil || last != nil {
		t.Fatalf("last leave = (%+v, %v), want nil", last, err)
	}
	if _, err := svc.Get(ctx, p.ID); !errors.Is(err, social.ErrPartyNotFound) {
		t.Fatalf("get disbanded = %v, want ErrPartyNotFound", err)
	}
}

func TestPartyServiceQueueMatchAndReservationsBetweenMatches(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	mm := gameserver.NewMatchmaker(4)
	mm.Now = func() time.Time { return now }
	rec := &notifRecorder{}

	svc, err := social.NewPartyService(social.PartyOptions{
		Notifier:   rec,
		Matchmaker: mm,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close() }()

	// Party 1: alice + bob.
	p1, err := svc.Create(ctx, "alice", 4, true, "squad")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Join(ctx, p1.ID, "bob"); err != nil {
		t.Fatal(err)
	}

	// Non-leader cannot queue.
	if _, err := svc.Queue(ctx, p1.ID, "bob", "coop", "eu", social.QueueProperties{}); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-leader queue = %v", err)
	}

	// Queue with #1689 properties.
	props := social.QueueProperties{
		Rating:  1200,
		Strings: map[string]string{"version": "1.2", "map": "canyon"},
		Numbers: map[string]float64{"ping.eu": 25},
		Query: gameserver.Query{
			{Kind: gameserver.Must, Field: "version", In: []string{"1.2"}},
			{Kind: gameserver.Must, Field: "ping.eu", Range: &gameserver.NumericRange{Min: 0, Max: 80}},
		},
	}
	queued1, err := svc.Queue(ctx, p1.ID, "alice", "coop", "eu", props)
	if err != nil || !queued1.Pending || queued1.TicketID == 0 {
		t.Fatalf("queue = (%+v, %v)", queued1, err)
	}
	// Duplicate queue refused with ErrPartyPending.
	if _, err := svc.Queue(ctx, p1.ID, "alice", "coop", "eu", props); !errors.Is(err, social.ErrPartyPending) {
		t.Fatalf("second queue = %v, want ErrPartyPending", err)
	}

	// Membership changes cancel the pending ticket in Matchmaker: test Join, Leave, Kick, CloseParty.
	if _, _, err := svc.Join(ctx, p1.ID, "carol"); err != nil {
		t.Fatal(err)
	}
	if mm.Len() != 0 {
		t.Fatalf("join did not cancel ticket: mm.Len=%d", mm.Len())
	}
	if _, err := svc.Queue(ctx, p1.ID, "alice", "coop", "eu", props); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Kick(ctx, p1.ID, "alice", "carol"); err != nil {
		t.Fatal(err)
	}
	if mm.Len() != 0 {
		t.Fatalf("kick did not cancel ticket: mm.Len=%d", mm.Len())
	}

	// Re-queue Party 1 and queue Party 2 (dave + eve).
	queued1, err = svc.Queue(ctx, p1.ID, "alice", "coop", "eu", props)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := svc.Create(ctx, "dave", 4, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Join(ctx, p2.ID, "eve"); err != nil {
		t.Fatal(err)
	}
	queued2, err := svc.Queue(ctx, p2.ID, "dave", "coop", "eu", props)
	if err != nil {
		t.Fatal(err)
	}

	matchups := mm.Match()
	if len(matchups) != 1 || len(matchups[0].Players) != 4 {
		t.Fatalf("matchups = %+v", matchups)
	}

	// Reserve seats in a game server room (#1691) and sign them.
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = 9
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	rooms := gameserver.NewRooms()
	rooms.Now = func() time.Time { return now }
	room, err := rooms.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	reservations := make(map[string]gameserver.SignedReservation, 4)
	for _, acct := range matchups[0].Players {
		r, err := rooms.Reserve(room.ID(), acct, 15*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		signed, err := gameserver.SignReservation(r, priv)
		if err != nil {
			t.Fatal(err)
		}
		reservations[acct] = signed
	}

	rec.takeAll()
	m := matchups[0]
	for _, party := range []*social.Party{queued1, queued2} {
		if err := svc.DeliverMatch(ctx, social.PartyMatch{
			PartyID:      party.ID,
			TicketID:     party.TicketID,
			Matchup:      &m,
			Server:       "eu-1.example.com:8443",
			Room:         room.ID(),
			Reservations: reservations,
		}); err != nil {
			t.Fatalf("DeliverMatch(%s): %v", party.ID, err)
		}
	}

	notifs := rec.takeAll()
	if len(notifs) != 4 {
		t.Fatalf("match notifications = %d, want 4", len(notifs))
	}
	seenPlayers := map[string]bool{}
	for _, n := range notifs {
		if n.Code != realtime.CodePartyMatchFound {
			t.Fatalf("unexpected code %d", n.Code)
		}
		var payload social.PartyMatchPayload
		if err := json.Unmarshal(n.Content, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Server != "eu-1.example.com:8443" || payload.Room != room.ID() || payload.Reservation == nil {
			t.Fatalf("bad match payload for %s: %+v", n.To, payload)
		}
		if payload.Reservation.Reservation.Account != n.To {
			t.Fatalf("reservation leaked wrong account %s to %s", payload.Reservation.Reservation.Account, n.To)
		}
		if err := payload.Reservation.Verify(pub, now); err != nil {
			t.Fatalf("verify reservation for %s: %v", n.To, err)
		}
		seenPlayers[n.To] = true
	}
	for _, acct := range []string{"alice", "bob", "dave", "eve"} {
		if !seenPlayers[acct] {
			t.Fatalf("missing match notification for %s", acct)
		}
	}

	// Parties remain intact after the match so they can queue again together!
	after1, err := svc.Get(ctx, p1.ID)
	if err != nil || after1.Pending || len(after1.Members) != 2 {
		t.Fatalf("party 1 after match = (%+v, %v)", after1, err)
	}
	if _, err := svc.Queue(ctx, p1.ID, "alice", "coop", "eu", props); err != nil {
		t.Fatalf("re-queue after match: %v", err)
	}
	// CloseParty cancels the active ticket.
	if err := svc.CloseParty(ctx, p1.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if mm.Len() != 0 {
		t.Fatalf("CloseParty did not cancel ticket: mm.Len=%d", mm.Len())
	}
}

func TestPartyServiceSendDataRateLimitAndSize(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	rec := &notifRecorder{}

	svc, err := social.NewPartyService(social.PartyOptions{
		Notifier:      rec,
		DataRateLimit: social.RateLimitConfig{Limit: 2, Window: social.Duration(5 * time.Second)},
		MaxDataBytes:  16,
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close() }()

	p, err := svc.Create(ctx, "alice", 4, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Join(ctx, p.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	rec.takeAll()

	// Non-member refused.
	if err := svc.SendData(ctx, p.ID, "mallory", 1, []byte("hi")); !errors.Is(err, social.ErrPartyPermission) {
		t.Fatalf("non-member SendData = %v", err)
	}
	// Oversized payload refused without consuming rate-limit quota.
	if err := svc.SendData(ctx, p.ID, "alice", 1, make([]byte, 17)); !errors.Is(err, social.ErrPartyDataTooLarge) {
		t.Fatalf("oversized SendData = %v", err)
	}

	if err := svc.SendData(ctx, p.ID, "alice", 7, []byte("ready")); err != nil {
		t.Fatal(err)
	}
	if err := svc.SendData(ctx, p.ID, "alice", 8, []byte("go")); err != nil {
		t.Fatal(err)
	}
	if err := svc.SendData(ctx, p.ID, "alice", 9, []byte("spam")); !errors.Is(err, social.ErrRateLimited) {
		t.Fatalf("3rd SendData = %v, want ErrRateLimited", err)
	}

	notifs := rec.takeAll()
	if len(notifs) != 2 {
		t.Fatalf("relayed notifications = %d, want 2 (only to other member bob)", len(notifs))
	}
	for _, n := range notifs {
		if n.To != "bob" || n.Code != realtime.CodePartyData || n.Sender != "alice" {
			t.Fatalf("unexpected data notification: %+v", n)
		}
		var dp social.PartyDataPayload
		if err := json.Unmarshal(n.Content, &dp); err != nil {
			t.Fatal(err)
		}
		if dp.PartyID != p.ID || dp.Sender != "alice" {
			t.Fatalf("bad data payload: %+v", dp)
		}
	}

	// Advancing past window allows sending again.
	now = now.Add(6 * time.Second)
	if err := svc.SendData(ctx, p.ID, "alice", 10, []byte("next")); err != nil {
		t.Fatal(err)
	}
}

func TestPartyServiceConcurrentOperationsRace(t *testing.T) {
	ctx := context.Background()
	mm := gameserver.NewMatchmaker(8)
	bus := realtime.NewMemoryBus()
	defer func() { _ = bus.Close() }()

	svc, err := social.NewPartyService(social.PartyOptions{
		Bus:           bus,
		Matchmaker:    mm,
		DataRateLimit: social.RateLimitConfig{Limit: -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close() }()

	p, err := svc.Create(ctx, "leader", 16, true, "race")
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		member := fmt.Sprintf("player-%d", i)
		wg.Add(1)
		go func(m string) {
			defer wg.Done()
			_, _, _ = svc.Join(ctx, p.ID, m)
			_ = svc.SendData(ctx, p.ID, m, 1, []byte("hi"))
			_, _ = svc.Queue(ctx, p.ID, "leader", "coop", "us", social.QueueProperties{})
			_, _ = svc.Leave(ctx, p.ID, m)
		}(member)
	}
	wg.Wait()
}

func TestPartyServiceCloseRaceWithGraceAndBus(t *testing.T) {
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		bus := realtime.NewMemoryBus()
		owner, err := social.NewPartyService(social.PartyOptions{
			Bus:               bus,
			LeaderGracePeriod: time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		caller, err := social.NewPartyService(social.PartyOptions{
			Bus: bus,
		})
		if err != nil {
			t.Fatal(err)
		}
		p, err := owner.Create(ctx, "alice", 4, true, "")
		if err != nil {
			t.Fatal(err)
		}
		owner.HandleDisconnect("alice")

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = caller.Get(ctx, p.ID)
		}()
		go func() {
			defer wg.Done()
			time.Sleep(time.Millisecond)
			_ = owner.Close()
		}()
		wg.Wait()
		_ = caller.Close()
		_ = bus.Close()
	}
}

func TestPartyServiceRemoteCallRacesOwnClose(t *testing.T) {
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		bus := realtime.NewMemoryBus()
		owner, err := social.NewPartyService(social.PartyOptions{Bus: bus})
		if err != nil {
			t.Fatal(err)
		}
		caller, err := social.NewPartyService(social.PartyOptions{Bus: bus})
		if err != nil {
			t.Fatal(err)
		}
		p, err := owner.Create(ctx, "alice", 4, true, "")
		if err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = caller.Get(ctx, p.ID)
		}()
		go func() {
			defer wg.Done()
			_ = caller.Close()
		}()
		wg.Wait()
		if _, err := caller.Get(ctx, p.ID); !errors.Is(err, social.ErrPartyUnavailable) {
			t.Fatalf("Get after Close = %v, want ErrPartyUnavailable", err)
		}
		_ = owner.Close()
		_ = bus.Close()
	}
}

func TestPartyServiceCreateCapsPartiesPerAccount(t *testing.T) {
	ctx := context.Background()
	if _, err := social.NewPartyService(social.PartyOptions{MaxPartiesPerAccount: -1}); !errors.Is(err, social.ErrPartyInvalid) {
		t.Fatalf("negative MaxPartiesPerAccount = %v, want ErrPartyInvalid", err)
	}

	svc, err := social.NewPartyService(social.PartyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close() }()
	var first *social.Party
	for i := 0; i < social.DefaultMaxPartiesPerAccount; i++ {
		p, err := svc.Create(ctx, "spammer", 4, true, "")
		if err != nil {
			t.Fatalf("create %d = %v", i, err)
		}
		if first == nil {
			first = p
		}
	}
	if _, err := svc.Create(ctx, "spammer", 4, true, ""); !errors.Is(err, social.ErrPartyFull) {
		t.Fatalf("create past cap = %v, want ErrPartyFull", err)
	}
	// Other accounts are unaffected.
	if _, err := svc.Create(ctx, "bob", 4, true, ""); err != nil {
		t.Fatalf("other account create = %v", err)
	}
	// Leaving a party frees a slot.
	if _, err := svc.Leave(ctx, first.ID, "spammer"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, "spammer", 4, true, ""); err != nil {
		t.Fatalf("create after leave = %v", err)
	}

	// Memberships gained by joining count toward the cap too.
	small, err := social.NewPartyService(social.PartyOptions{MaxPartiesPerAccount: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = small.Close() }()
	p, err := small.Create(ctx, "alice", 4, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := small.Join(ctx, p.ID, "carol"); err != nil {
		t.Fatal(err)
	}
	if _, err := small.Create(ctx, "carol", 4, true, ""); !errors.Is(err, social.ErrPartyFull) {
		t.Fatalf("create while member at cap = %v, want ErrPartyFull", err)
	}
}
