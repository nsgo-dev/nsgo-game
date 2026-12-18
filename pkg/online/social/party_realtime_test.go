package social_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/backend"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	rtclient "github.com/nsgo-dev/nsgo-game/pkg/online/realtime/client"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

func waitClientEvent(t *testing.T, cli *rtclient.Client, timeout time.Duration, match func(rtclient.Event) bool) rtclient.Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for {
			ev, ok := cli.Poll()
			if !ok {
				break
			}
			if match(ev) {
				return ev
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for client event")
	return rtclient.Event{}
}

func waitCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for condition")
}

func TestPartyCrossReplicaWebSocketFriendsMatchAndReservations(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	// Account service issuing tokens for "social" / realtime.
	accCfg := accounts.DefaultConfig("https://accounts.example.com", "coop-game")
	accCfg.Audiences = append(accCfg.Audiences, social.DefaultAudience)
	accSvc, err := accounts.New(accCfg, accounts.Options{
		Store: accounts.NewMemoryStore(),
		Key:   testSigningKey(11),
	})
	if err != nil {
		t.Fatal(err)
	}
	ksYAML, err := accSvc.KeySet().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	ks, err := authtoken.ParseKeySet(ksYAML)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := authtoken.NewVerifierFor(ks, social.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}

	aliceCreds, _ := accSvc.CreateGuest(ctx)
	bobCreds, _ := accSvc.CreateGuest(ctx)
	carolCreds, _ := accSvc.CreateGuest(ctx)
	daveCreds, _ := accSvc.CreateGuest(ctx)
	aliceID, bobID, carolID, daveID := aliceCreds.AccountID, bobCreds.AccountID, carolCreds.AccountID, daveCreds.AccountID

	tokenFor := func(creds accounts.Credentials) string {
		c, err := accSvc.RefreshFor(ctx, creds.Session, social.DefaultAudience)
		if err != nil {
			t.Fatal(err)
		}
		return c.Token.Reveal()
	}

	// Shared social friend graph (#1677): alice and bob are friends.
	friendSvc, err := social.New(social.DefaultConfig(), social.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := friendSvc.AddFriend(ctx, aliceID, bobID); err != nil {
		t.Fatal(err)
	}
	if _, err := friendSvc.AddFriend(ctx, bobID, aliceID); err != nil {
		t.Fatal(err)
	}

	// Shared matchmaker, notification store, and realtime Bus across two backend replicas.
	mm := gameserver.NewMatchmaker(4)
	bus := realtime.NewMemoryBus()
	defer func() { _ = bus.Close() }()
	notifStore := realtime.NewMemoryStore()

	verifyToken := func(_ context.Context, tok string) (string, error) {
		claims, err := verifier.Verify(tok)
		if err != nil {
			return "", err
		}
		return claims.Subject, nil
	}

	makeReplica := func(requireFriend bool) (*realtime.Service, *social.PartyService, *httptest.Server) {
		rt, err := realtime.NewService(realtime.Config{
			Verify:       verifyToken,
			Store:        notifStore,
			Bus:          bus,
			PingInterval: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		ps, err := social.NewPartyService(social.PartyOptions{
			Realtime:              rt,
			Friends:               friendSvc,
			Matchmaker:            mm,
			RequireFriendToInvite: requireFriend,
			PersistentInvites:     true,
		})
		if err != nil {
			t.Fatal(err)
		}
		b := backend.New(nil)
		if err := b.MountRealtime(rt.Handler()); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(b)
		return rt, ps, srv
	}

	rt1, ps1, srv1 := makeReplica(true)
	defer srv1.Close()
	defer func() { _ = ps1.Close(); _ = rt1.Close() }()

	rt2, ps2, srv2 := makeReplica(false)
	defer srv2.Close()
	defer func() { _ = ps2.Close(); _ = rt2.Close() }()

	connectClient := func(srvURL, tok, dev string) *rtclient.Client {
		cli, err := rtclient.New(rtclient.Options{
			URL:          srvURL,
			Token:        tok,
			Device:       dev,
			PollInterval: 2 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		cli.Start(ctx)
		waitClientEvent(t, cli, 2*time.Second, func(ev rtclient.Event) bool {
			return ev.Kind == rtclient.EventConnected
		})
		return cli
	}

	aliceCli := connectClient(srv1.URL, tokenFor(aliceCreds), "pc")
	defer func() { _ = aliceCli.Close() }()
	bobCli := connectClient(srv2.URL, tokenFor(bobCreds), "pc")
	defer func() { _ = bobCli.Close() }()
	carolCli := connectClient(srv2.URL, tokenFor(carolCreds), "pc")
	defer func() { _ = carolCli.Close() }()
	daveCli := connectClient(srv2.URL, tokenFor(daveCreds), "pc")
	defer func() { _ = daveCli.Close() }()

	// 1. Alice creates a closed party on Replica 1 over WebSocket.
	raw, err := aliceCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "create",
		"maxSize": 3,
		"open":    false,
		"label":   "boss-raid",
	})
	if err != nil {
		t.Fatalf("alice create party: %v", err)
	}
	var party social.Party
	if err := json.Unmarshal(raw, &party); err != nil {
		t.Fatal(err)
	}
	if party.Leader != aliceID || party.Open || party.MaxSize != 3 || party.Label != "boss-raid" {
		t.Fatalf("created party = %+v", party)
	}

	// Non-friend Carol cannot be invited when RequireFriendToInvite is enabled.
	if _, err := aliceCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "invite",
		"partyId": party.ID,
		"account": carolID,
	}); err == nil {
		t.Fatal("expected invite to non-friend carol to fail")
	} else {
		var se *rtclient.ServerError
		if !errors.As(err, &se) || se.Code != "permission_denied" {
			t.Fatalf("unexpected non-friend invite error: %v", err)
		}
	}

	// 2. Alice invites friend Bob -> Bob receives CodePartyInvite on Replica 2.
	if _, err := aliceCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "invite",
		"partyId": party.ID,
		"account": bobID,
	}); err != nil {
		t.Fatalf("invite friend bob: %v", err)
	}
	invEv := waitClientEvent(t, bobCli, 2*time.Second, func(ev rtclient.Event) bool {
		return ev.Kind == rtclient.EventNotification && ev.Notification != nil && ev.Notification.Code == realtime.CodePartyInvite
	})
	var invPayload social.PartyInvitePayload
	if err := json.Unmarshal(invEv.Notification.Content, &invPayload); err != nil || invPayload.PartyID != party.ID || invPayload.Inviter != aliceID {
		t.Fatalf("bad invite notification: %+v (%v)", invEv.Notification, err)
	}

	// 3. Bob joins via Replica 2 WebSocket (routed to Replica 1 over Bus).
	joinRaw, err := bobCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "join",
		"partyId": party.ID,
	})
	if err != nil {
		t.Fatalf("bob join across replicas: %v", err)
	}
	var joinResp social.PartySocketJoinResult
	if err := json.Unmarshal(joinRaw, &joinResp); err != nil || joinResp.Result != social.PartyJoined || len(joinResp.Party.Members) != 2 {
		t.Fatalf("bob join response = %+v (%v)", joinResp, err)
	}

	// 4. Stranger Carol requests to join closed party via Replica 2 -> Alice gets CodePartyJoinRequest -> Alice accepts Carol.
	reqRaw, err := carolCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "join",
		"partyId": party.ID,
	})
	if err != nil {
		t.Fatalf("carol request join: %v", err)
	}
	var reqResp social.PartySocketJoinResult
	if err := json.Unmarshal(reqRaw, &reqResp); err != nil || reqResp.Result != social.PartyRequested || reqResp.Party != nil {
		t.Fatalf("carol join request response = %+v (%v), want requested with nil party", reqResp, err)
	}
	// Non-member Carol cannot read private party state via "get" or "leave".
	if _, err := carolCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "get",
		"partyId": party.ID,
	}); err == nil {
		t.Fatal("expected non-member get to fail")
	} else {
		var se *rtclient.ServerError
		if !errors.As(err, &se) || se.Code != "permission_denied" {
			t.Fatalf("unexpected non-member get error: %v", err)
		}
	}
	leaveRaw, err := carolCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "leave",
		"partyId": party.ID,
	})
	if err != nil {
		t.Fatalf("non-member leave: %v", err)
	}
	var leaveResp social.PartySocketLeaveResult
	if err := json.Unmarshal(leaveRaw, &leaveResp); err != nil || leaveResp.Party != nil {
		t.Fatalf("non-member leave leaked party = %+v (%v)", leaveResp, err)
	}
	// Re-submit Carol's join request for Alice to accept below.
	if _, err := carolCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "join",
		"partyId": party.ID,
	}); err != nil {
		t.Fatalf("carol re-request join: %v", err)
	}
	waitClientEvent(t, aliceCli, 2*time.Second, func(ev rtclient.Event) bool {
		return ev.Kind == rtclient.EventNotification && ev.Notification != nil && ev.Notification.Code == realtime.CodePartyJoinRequest && ev.Notification.Sender == carolID
	})
	if _, err := aliceCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "accept",
		"partyId": party.ID,
		"account": carolID,
	}); err != nil {
		t.Fatalf("alice accept carol: %v", err)
	}
	waitClientEvent(t, carolCli, 2*time.Second, func(ev rtclient.Event) bool {
		return ev.Kind == rtclient.EventNotification && ev.Notification != nil && ev.Notification.Code == realtime.CodePartyJoinAccepted
	})

	// 5. Bob relays small party data from Replica 2 -> Alice (Replica 1) and Carol (Replica 2) receive it.
	if _, err := bobCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "data",
		"partyId": party.ID,
		"opcode":  42,
		"payload": []byte("ready-up"),
	}); err != nil {
		t.Fatalf("bob send data: %v", err)
	}
	for name, cli := range map[string]*rtclient.Client{"alice": aliceCli, "carol": carolCli} {
		ev := waitClientEvent(t, cli, 2*time.Second, func(ev rtclient.Event) bool {
			return ev.Kind == rtclient.EventNotification && ev.Notification != nil && ev.Notification.Code == realtime.CodePartyData
		})
		var dp social.PartyDataPayload
		if err := json.Unmarshal(ev.Notification.Content, &dp); err != nil || dp.Opcode != 42 || string(dp.Payload) != "ready-up" || dp.Sender != bobID {
			t.Fatalf("%s data payload = %+v (%v)", name, dp, err)
		}
	}

	// 6. Alice queues the 3-member party from Replica 1; Dave creates & queues solo party on Replica 2.
	qRaw, err := aliceCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "queue",
		"partyId": party.ID,
		"mode":    "raid",
		"region":  "ap",
		"properties": social.QueueProperties{
			Rating:  1500,
			Strings: map[string]string{"playlist": "hard"},
		},
	})
	if err != nil {
		t.Fatalf("alice queue: %v", err)
	}
	var queuedParty social.Party
	if err := json.Unmarshal(qRaw, &queuedParty); err != nil || !queuedParty.Pending || queuedParty.TicketID == 0 {
		t.Fatalf("queuedParty = %+v (%v)", queuedParty, err)
	}

	daveParty, err := ps2.Create(ctx, daveID, 2, true, "")
	if err != nil {
		t.Fatal(err)
	}
	daveQueued, err := ps2.Queue(ctx, daveParty.ID, daveID, "raid", "ap", social.QueueProperties{Rating: 1500})
	if err != nil {
		t.Fatal(err)
	}

	matchups := mm.Match()
	if len(matchups) != 1 || len(matchups[0].Players) != 4 {
		t.Fatalf("matchups = %+v", matchups)
	}
	rooms := gameserver.NewRooms()
	rooms.Now = func() time.Time { return now }
	room, err := rooms.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	priv := testSigningKey(22)
	pub := priv.Public().(ed25519.PublicKey)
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

	// DeliverMatch invoked on Replica 2 (different replica from Replica 1 owning party.ID!).
	m := matchups[0]
	if err := ps2.DeliverMatch(ctx, social.PartyMatch{
		TicketID:     queuedParty.TicketID,
		Matchup:      &m,
		Server:       "ap-1.example.com:8443",
		Room:         room.ID(),
		Reservations: reservations,
	}); err != nil {
		t.Fatalf("cross-replica DeliverMatch(party1): %v", err)
	}
	if err := ps2.DeliverMatch(ctx, social.PartyMatch{
		PartyID:      daveQueued.ID,
		TicketID:     daveQueued.TicketID,
		Matchup:      &m,
		Server:       "ap-1.example.com:8443",
		Room:         room.ID(),
		Reservations: reservations,
	}); err != nil {
		t.Fatalf("DeliverMatch(dave): %v", err)
	}

	for acct, cli := range map[string]*rtclient.Client{
		aliceID: aliceCli,
		bobID:   bobCli,
		carolID: carolCli,
		daveID:  daveCli,
	} {
		ev := waitClientEvent(t, cli, 2*time.Second, func(ev rtclient.Event) bool {
			return ev.Kind == rtclient.EventNotification && ev.Notification != nil && ev.Notification.Code == realtime.CodePartyMatchFound
		})
		var mp social.PartyMatchPayload
		if err := json.Unmarshal(ev.Notification.Content, &mp); err != nil {
			t.Fatal(err)
		}
		if mp.Reservation == nil || mp.Reservation.Reservation.Account != acct {
			t.Fatalf("bad reservation for %s: %+v", acct, mp)
		}
		if err := mp.Reservation.Verify(pub, now); err != nil {
			t.Fatalf("verify reservation for %s: %v", acct, err)
		}
	}

	// Party still has all 3 members together after the match, checked from Replica 2 via Bus.
	gotAfter, err := ps2.Get(ctx, party.ID)
	if err != nil || gotAfter.Pending || len(gotAfter.Members) != 3 {
		t.Fatalf("party after match via replica 2 = (%+v, %v)", gotAfter, err)
	}

	// Verify persistent invite landed in Bob's HTTP notification inbox too.
	page, err := bobCli.ListNotifications(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	foundInvite := false
	for _, n := range page.Notifications {
		if n.Code == realtime.CodePartyInvite && strings.Contains(n.Subject, party.ID) {
			foundInvite = true
		}
	}
	if !foundInvite {
		t.Fatalf("expected persistent party invite in bob's inbox, got %+v", page.Notifications)
	}
}

func TestPartyCrossReplicaDisconnectGracePeriodAndMultiDevice(t *testing.T) {
	ctx := context.Background()
	bus := realtime.NewMemoryBus()
	defer func() { _ = bus.Close() }()
	mm := gameserver.NewMatchmaker(4)

	verify := func(_ context.Context, tok string) (string, error) {
		acct, ok := strings.CutPrefix(tok, "tok:")
		if !ok || acct == "" {
			return "", errors.New("bad token")
		}
		return acct, nil
	}

	rt1, err := realtime.NewService(realtime.Config{Verify: verify, Bus: bus, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt1.Close() }()
	ps1, err := social.NewPartyService(social.PartyOptions{
		Realtime:          rt1,
		Matchmaker:        mm,
		LeaderGracePeriod: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ps1.Close() }()
	srv1 := httptest.NewServer(rt1.Handler())
	defer srv1.Close()

	rt2, err := realtime.NewService(realtime.Config{Verify: verify, Bus: bus, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt2.Close() }()
	ps2, err := social.NewPartyService(social.PartyOptions{
		Realtime:          rt2,
		Matchmaker:        mm,
		LeaderGracePeriod: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ps2.Close() }()
	srv2 := httptest.NewServer(rt2.Handler())
	defer srv2.Close()

	connect := func(url, acct, dev string) *rtclient.Client {
		cli, err := rtclient.New(rtclient.Options{
			URL:          url,
			Token:        "tok:" + acct,
			Device:       dev,
			PollInterval: 2 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		cli.Start(ctx)
		waitClientEvent(t, cli, 2*time.Second, func(ev rtclient.Event) bool {
			return ev.Kind == rtclient.EventConnected
		})
		return cli
	}

	alicePC := connect(srv1.URL, "alice", "pc")
	alicePhone := connect(srv2.URL, "alice", "phone")
	bobCli := connect(srv2.URL, "bob", "pc")
	defer func() { _ = bobCli.Close() }()

	p, err := ps1.Create(ctx, "alice", 4, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ps2.Join(ctx, p.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := ps1.Queue(ctx, p.ID, "alice", "coop", "us", social.QueueProperties{}); err != nil {
		t.Fatal(err)
	}

	// Closing one of Alice's two devices keeps Alice online -> no grace timeout!
	_ = alicePC.Close()
	time.Sleep(140 * time.Millisecond)
	got, err := ps2.Get(ctx, p.ID)
	if err != nil || got.Leader != "alice" || !got.Pending {
		t.Fatalf("multi-device partial close triggered handover: (%+v, %v)", got, err)
	}

	// Closing Alice's last device starts the 80ms grace period -> Bob takes lead and ticket is cancelled.
	_ = alicePhone.Close()
	waitCondition(t, 2*time.Second, func() bool {
		cur, err := ps2.Get(ctx, p.ID)
		return err == nil && cur.Leader == "bob" && !cur.Pending && len(cur.Members) == 1
	})
	if mm.Len() != 0 {
		t.Fatalf("pending ticket not cancelled after leader disconnect timeout: mm.Len=%d", mm.Len())
	}

	// Non-member invitee declining an invite over WebSocket does not leak private party details.
	if err := ps2.Invite(ctx, p.ID, "bob", "dave"); err != nil {
		t.Fatal(err)
	}
	daveCli := connect(srv1.URL, "tok:dave", "pc")
	defer func() { _ = daveCli.Close() }()
	decRaw, err := daveCli.Request(ctx, realtime.TypeParty, map[string]any{
		"action":  "decline",
		"partyId": p.ID,
	})
	if err != nil {
		t.Fatalf("dave decline invite: %v", err)
	}
	if strings.Contains(string(decRaw), `"members"`) || !strings.Contains(string(decRaw), `"declined":true`) {
		t.Fatalf("decline invite response = %s, want {declined:true} without party members", decRaw)
	}
}
