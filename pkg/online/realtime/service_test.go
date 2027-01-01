//go:build !js

package realtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/backend"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

func testVerifier(_ context.Context, tok string) (string, error) {
	acct, ok := strings.CutPrefix(tok, "tok:")
	if !ok || acct == "" {
		return "", errors.New("invalid token")
	}
	return acct, nil
}

func dialRealtime(t *testing.T, baseURL, token, device string, useSubproto bool) *wsclient.Client {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + "/v1/socket"
	if device != "" {
		wsURL += "?device=" + device
	}
	var opts wsclient.Options
	if useSubproto {
		opts.Protocols = []string{realtime.Subprotocol, realtime.EncodeAuthSubprotocol(token)}
	} else {
		opts.Header = http.Header{"Authorization": []string{"Bearer " + token}}
		opts.Protocols = []string{realtime.Subprotocol}
	}
	c, err := wsclient.Dial(context.Background(), wsURL, opts)
	if err != nil {
		t.Fatalf("dial %s: %v", wsURL, err)
	}
	t.Cleanup(func() { _ = c.Close(wsclient.CloseNormal, "") })
	return c
}

func recvEnvelope(t *testing.T, c *wsclient.Client, timeout time.Duration) realtime.Envelope {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if msg, ok := c.Recv(); ok {
			if !msg.Text {
				t.Fatalf("expected text frame, got binary")
			}
			env, err := realtime.DecodeEnvelope(msg.Data)
			if err != nil {
				t.Fatalf("DecodeEnvelope(%s): %v", msg.Data, err)
			}
			return env
		}
		if c.State() == wsclient.Closed {
			code, reason := c.CloseStatus()
			t.Fatalf("socket closed while waiting for frame (code=%d reason=%q err=%v)", code, reason, c.Err())
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for envelope")
	return realtime.Envelope{}
}

func sendEnvelope(t *testing.T, c *wsclient.Client, msgType, id string, body any) {
	t.Helper()
	raw, err := realtime.EncodeEnvelope(msgType, id, body)
	if err != nil {
		t.Fatalf("EncodeEnvelope: %v", err)
	}
	if err := c.SendText(string(raw)); err != nil {
		t.Fatalf("SendText: %v", err)
	}
}

func TestOfflinePersistentAndEphemeralNotificationsAndHTTPInbox(t *testing.T) {
	svc, err := realtime.NewService(realtime.Config{Verify: testVerifier})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)

	ctx := context.Background()
	// Alice is offline: non-persistent notification is dropped; persistent ones are stored.
	if _, err := svc.Notify(ctx, realtime.Notification{
		To:         "alice",
		Code:       100,
		Subject:    "ephemeral while offline",
		Persistent: false,
	}); err != nil {
		t.Fatalf("Notify ephemeral: %v", err)
	}
	p1, err := svc.Notify(ctx, realtime.Notification{
		To:         "alice",
		Code:       realtime.CodeFriendRequest,
		Subject:    "Friend request",
		Sender:     "bob",
		Content:    json.RawMessage(`{"from":"bob"}`),
		Persistent: true,
	})
	if err != nil {
		t.Fatalf("Notify p1: %v", err)
	}
	p2, err := svc.Notify(ctx, realtime.Notification{
		To:         "alice",
		Code:       realtime.CodeGroupJoinRequest,
		Subject:    "Guild request",
		Sender:     "carol",
		Persistent: true,
	})
	if err != nil {
		t.Fatalf("Notify p2: %v", err)
	}
	p3, err := svc.Notify(ctx, realtime.Notification{
		To:         "alice",
		Code:       realtime.CodeTournamentRoundEnd,
		Subject:    "Round 1 complete",
		Persistent: true,
	})
	if err != nil {
		t.Fatalf("Notify p3: %v", err)
	}

	// Unauthenticated HTTP request returns 401.
	resp, err := http.Get(srv.URL + "/v1/notifications")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", resp.StatusCode)
	}

	// Cursor pagination over GET /v1/notifications?limit=2 returns p3, p2 then p1 (ephemeral absent).
	getPage := func(rawQuery, token string) (int, realtime.Page) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/notifications"+rawQuery, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		var page realtime.Page
		if r.StatusCode == http.StatusOK {
			if err := json.NewDecoder(r.Body).Decode(&page); err != nil {
				t.Fatal(err)
			}
		}
		return r.StatusCode, page
	}

	status, page1 := getPage("?limit=2", "tok:alice")
	if status != http.StatusOK || len(page1.Notifications) != 2 || page1.NextCursor == "" {
		t.Fatalf("page1 = (%d, %+v)", status, page1)
	}
	if page1.Notifications[0].ID != p3.ID || page1.Notifications[1].ID != p2.ID {
		t.Fatalf("page1 IDs = [%d, %d], want [%d, %d]", page1.Notifications[0].ID, page1.Notifications[1].ID, p3.ID, p2.ID)
	}

	status, page2 := getPage("?limit=2&cursor="+page1.NextCursor, "tok:alice")
	if status != http.StatusOK || len(page2.Notifications) != 1 || page2.NextCursor != "" {
		t.Fatalf("page2 = (%d, %+v)", status, page2)
	}
	if page2.Notifications[0].ID != p1.ID || page2.Notifications[0].Code != realtime.CodeFriendRequest {
		t.Fatalf("page2[0] = %+v, want p1", page2.Notifications[0])
	}

	// Invalid cursor or limit returns 400.
	if code, _ := getPage("?cursor=bad", "tok:alice"); code != http.StatusBadRequest {
		t.Fatalf("bad cursor status = %d, want 400", code)
	}
	if code, _ := getPage("?limit=0", "tok:alice"); code != http.StatusBadRequest {
		t.Fatalf("limit=0 status = %d, want 400", code)
	}

	// Bob cannot delete Alice's notification (404).
	deleteNotif := func(id uint64, token string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/v1/notifications/"+strconv.FormatUint(id, 10), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		return r.StatusCode
	}
	if code := deleteNotif(p1.ID, "tok:bob"); code != http.StatusNotFound {
		t.Fatalf("bob delete alice notif status = %d, want 404", code)
	}
	if code := deleteNotif(p1.ID, "tok:alice"); code != http.StatusNoContent {
		t.Fatalf("alice delete status = %d, want 204", code)
	}
	if code := deleteNotif(p1.ID, "tok:alice"); code != http.StatusNotFound {
		t.Fatalf("alice repeat delete status = %d, want 404", code)
	}

	// Now Alice connects online via browser-style subprotocol auth and receives live ephemeral notification.
	ws := dialRealtime(t, srv.URL, "tok:alice", "phone", true)
	if ws.Protocol() != realtime.Subprotocol {
		t.Fatalf("negotiated subprotocol = %q, want %q", ws.Protocol(), realtime.Subprotocol)
	}
	welcome := recvEnvelope(t, ws, 2*time.Second)
	if welcome.Type != realtime.TypeWelcome {
		t.Fatalf("first frame = %q, want welcome", welcome.Type)
	}

	if _, err := svc.Notify(ctx, realtime.Notification{
		To:         "alice",
		Code:       7,
		Subject:    "Match found",
		Content:    json.RawMessage(`{"match":"m1"}`),
		Persistent: false,
	}); err != nil {
		t.Fatalf("Notify live: %v", err)
	}
	live := recvEnvelope(t, ws, 2*time.Second)
	if live.Type != realtime.TypeNotification {
		t.Fatalf("got frame %q, want notification", live.Type)
	}
	var got realtime.Notification
	if err := realtime.DecodeBody(live.Body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Code != 7 || got.Subject != "Match found" || string(got.Content) != `{"match":"m1"}` {
		t.Fatalf("live notification = %+v", got)
	}
}

func TestStatusFanOutFollowCapAndAutoFollowFriends(t *testing.T) {
	graph := social.NewGraph()
	if err := graph.AddFriend("alice", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := graph.AddFriend("bob", "alice"); err != nil {
		t.Fatal(err)
	}

	svc, err := realtime.NewService(realtime.Config{
		Verify:    testVerifier,
		MaxFollow: 2,
		Friends: realtime.FriendListerFunc(func(_ context.Context, account string) ([]string, error) {
			edges := graph.Friends(account, social.StateFriend)
			out := make([]string, 0, len(edges))
			for _, e := range edges {
				out = append(out, e.Other)
			}
			return out, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)

	// Bob connects first and sets a status.
	bobWS := dialRealtime(t, srv.URL, "tok:bob", "pc", false)
	_ = recvEnvelope(t, bobWS, 2*time.Second) // welcome
	_ = recvEnvelope(t, bobWS, 2*time.Second) // initial auto-follow status for alice (offline)

	sendEnvelope(t, bobWS, realtime.TypeStatus, "st-1", realtime.SetStatusBody{Status: "In lobby"})
	ack := recvEnvelope(t, bobWS, 2*time.Second)
	if ack.Type != realtime.TypeAck || ack.ID != "st-1" {
		t.Fatalf("status ack = %+v", ack)
	}

	// Alice connects: auto-follows friend Bob and immediately receives Bob's online + "In lobby" status.
	aliceWS := dialRealtime(t, srv.URL, "tok:alice", "pc", false)
	_ = recvEnvelope(t, aliceWS, 2*time.Second) // welcome
	bobInit := recvEnvelope(t, aliceWS, 2*time.Second)
	if bobInit.Type != realtime.TypeStatus {
		t.Fatalf("expected initial friend status, got %+v", bobInit)
	}
	var st realtime.StatusEvent
	if err := realtime.DecodeBody(bobInit.Body, &st); err != nil {
		t.Fatal(err)
	}
	if st.Account != "bob" || !st.Online || st.Status != "In lobby" {
		t.Fatalf("initial bob status = %+v", st)
	}

	// Bob also receives Alice's online transition (since Bob auto-followed Alice).
	aliceOn := recvEnvelope(t, bobWS, 2*time.Second)
	if aliceOn.Type != realtime.TypeStatus {
		t.Fatalf("bob expected alice online status, got %+v", aliceOn)
	}
	var aliceSt realtime.StatusEvent
	_ = realtime.DecodeBody(aliceOn.Body, &aliceSt)
	if aliceSt.Account != "alice" || !aliceSt.Online {
		t.Fatalf("alice online status = %+v", aliceSt)
	}

	// Alice follows carol (now 2/2 follows), then tries to follow dave -> follow_limit error!
	sendEnvelope(t, aliceWS, realtime.TypeFollow, "f-1", realtime.FollowBody{Accounts: []string{"carol"}})
	carolSnap := recvEnvelope(t, aliceWS, 2*time.Second)
	if carolSnap.Type != realtime.TypeStatus {
		t.Fatalf("expected carol status snapshot, got %+v", carolSnap)
	}
	fAck := recvEnvelope(t, aliceWS, 2*time.Second)
	if fAck.Type != realtime.TypeAck || fAck.ID != "f-1" {
		t.Fatalf("follow ack = %+v", fAck)
	}

	sendEnvelope(t, aliceWS, realtime.TypeFollow, "f-2", realtime.FollowBody{Accounts: []string{"dave"}})
	fErr := recvEnvelope(t, aliceWS, 2*time.Second)
	if fErr.Type != realtime.TypeError || fErr.ID != "f-2" {
		t.Fatalf("expected follow_limit error, got %+v", fErr)
	}
	var eb realtime.ErrorBody
	_ = realtime.DecodeBody(fErr.Body, &eb)
	if eb.Code != "follow_limit" {
		t.Fatalf("error code = %q, want follow_limit", eb.Code)
	}

	// Status > 128 bytes is refused with invalid_status.
	sendEnvelope(t, bobWS, realtime.TypeStatus, "st-bad", realtime.SetStatusBody{Status: strings.Repeat("x", 129)})
	stErr := recvEnvelope(t, bobWS, 2*time.Second)
	if stErr.Type != realtime.TypeError || stErr.ID != "st-bad" {
		t.Fatalf("expected invalid_status error, got %+v", stErr)
	}

	// Bob disconnects -> Alice receives Bob's offline status event.
	_ = bobWS.Close(wsclient.CloseNormal, "")
	bobOff := recvEnvelope(t, aliceWS, 2*time.Second)
	if bobOff.Type != realtime.TypeStatus {
		t.Fatalf("expected bob offline status, got %+v", bobOff)
	}
	var offSt realtime.StatusEvent
	_ = realtime.DecodeBody(bobOff.Body, &offSt)
	if offSt.Account != "bob" || offSt.Online {
		t.Fatalf("bob offline status = %+v", offSt)
	}
}

func TestDuplicateSessionPoliciesAndMultiDevice(t *testing.T) {
	t.Run("ReplaceOld", func(t *testing.T) {
		svc, err := realtime.NewService(realtime.Config{Verify: testVerifier})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = svc.Close() })
		srv := httptest.NewServer(svc.Handler())
		t.Cleanup(srv.Close)

		ws1 := dialRealtime(t, srv.URL, "tok:alice", "dev-1", false)
		_ = recvEnvelope(t, ws1, 2*time.Second)

		// Second device for Alice stays online alongside dev-1.
		wsOtherDev := dialRealtime(t, srv.URL, "tok:alice", "dev-2", false)
		_ = recvEnvelope(t, wsOtherDev, 2*time.Second)

		// Second socket for same (alice, dev-1) replaces ws1 with CloseReplaced (4000).
		ws2 := dialRealtime(t, srv.URL, "tok:alice", "dev-1", false)
		_ = recvEnvelope(t, ws2, 2*time.Second)

		deadline := time.Now().Add(2 * time.Second)
		for ws1.State() != wsclient.Closed && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if ws1.State() != wsclient.Closed {
			t.Fatal("ws1 was not closed when replaced")
		}
		if code, _ := ws1.CloseStatus(); code != realtime.CloseReplaced {
			t.Fatalf("ws1 close code = %d, want %d", code, realtime.CloseReplaced)
		}
		// Both dev-1 (ws2) and dev-2 (wsOtherDev) receive a notification.
		if _, err := svc.Notify(context.Background(), realtime.Notification{To: "alice", Code: 5, Subject: "ping"}); err != nil {
			t.Fatal(err)
		}
		if env := recvEnvelope(t, ws2, 2*time.Second); env.Type != realtime.TypeNotification {
			t.Fatalf("ws2 got %+v", env)
		}
		if env := recvEnvelope(t, wsOtherDev, 2*time.Second); env.Type != realtime.TypeNotification {
			t.Fatalf("wsOtherDev got %+v", env)
		}
	})

	t.Run("RejectNew", func(t *testing.T) {
		svc, err := realtime.NewService(realtime.Config{
			Verify:          testVerifier,
			DuplicatePolicy: realtime.DuplicateRejectNew,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = svc.Close() })
		srv := httptest.NewServer(svc.Handler())
		t.Cleanup(srv.Close)

		ws1 := dialRealtime(t, srv.URL, "tok:alice", "dev-1", false)
		_ = recvEnvelope(t, ws1, 2*time.Second)

		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/socket?device=dev-1"
		_, err = wsclient.Dial(context.Background(), wsURL, wsclient.Options{
			Header:    http.Header{"Authorization": []string{"Bearer tok:alice"}},
			Protocols: []string{realtime.Subprotocol},
		})
		if err == nil || !strings.Contains(err.Error(), "409") {
			t.Fatalf("duplicate dial err = %v, want 409", err)
		}
	})
}

// closeAnswerListener runs onAnswer each time the server is about to write a close frame to a connection it accepted.
type closeAnswerListener struct {
	net.Listener
	onAnswer func()
}

func (l *closeAnswerListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &closeAnswerConn{Conn: conn, onAnswer: l.onAnswer}, nil
}

type closeAnswerConn struct {
	net.Conn
	onAnswer func()
}

func (c *closeAnswerConn) Write(p []byte) (int, error) {
	if len(p) > 0 && p[0] == 0x88 {
		c.onAnswer()
	}
	return c.Conn.Write(p)
}

// A client whose Close has returned may connect again at once, so DuplicateRejectNew must not refuse it for the session it has just ended.
func TestSessionEndsBeforeCloseFrameIsAnswered(t *testing.T) {
	svc, err := realtime.NewService(realtime.Config{Verify: testVerifier, DuplicatePolicy: realtime.DuplicateRejectNew})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	active := make(chan int, 4)
	srv := httptest.NewUnstartedServer(svc.Handler())
	srv.Listener = &closeAnswerListener{Listener: srv.Listener, onAnswer: func() { active <- svc.ActiveSessions() }}
	srv.Start()
	t.Cleanup(srv.Close)

	ws := dialRealtime(t, srv.URL, "tok:alice", "dev-1", false)
	_ = recvEnvelope(t, ws, 2*time.Second)
	if err := ws.Close(wsclient.CloseNormal, ""); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case n := <-active:
		if n != 0 {
			t.Fatalf("sessions while the server answers the close frame = %d, want 0", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server never answered the close frame")
	}
	again := dialRealtime(t, srv.URL, "tok:alice", "dev-1", false)
	if env := recvEnvelope(t, again, 2*time.Second); env.Type != realtime.TypeWelcome {
		t.Fatalf("second connection got %+v, want the welcome", env)
	}
}

func TestTwoServicesOverSharedBusIncludingLargeRefAndBackendMount(t *testing.T) {
	sharedStore := realtime.NewMemoryStore()
	sharedBus := realtime.NewMemoryBus()
	t.Cleanup(func() { _ = sharedBus.Close() })

	svcA, err := realtime.NewService(realtime.Config{
		Verify: testVerifier,
		Store:  sharedStore,
		Bus:    sharedBus,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcA.Close() })

	svcB, err := realtime.NewService(realtime.Config{
		Verify: testVerifier,
		Store:  sharedStore,
		Bus:    sharedBus,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcB.Close() })

	// Mount svcB onto backend.Backend via MountRealtime to verify combined server wiring.
	b := backend.New(func(r *http.Request) (backend.Caller, error) {
		return backend.Caller{AccountID: "alice"}, nil
	})
	if err := b.MountRealtime(svcB.Handler()); err != nil {
		t.Fatalf("MountRealtime: %v", err)
	}
	srvB := httptest.NewServer(b)
	t.Cleanup(srvB.Close)

	aliceWS := dialRealtime(t, srvB.URL, "tok:alice", "dev-1", false)
	_ = recvEnvelope(t, aliceWS, 2*time.Second) // welcome

	// Follow Bob on replica B; Bob connects to replica A -> Alice receives Bob's status over Bus!
	sendEnvelope(t, aliceWS, realtime.TypeFollow, "f-bob", realtime.FollowBody{Accounts: []string{"bob"}})
	_ = recvEnvelope(t, aliceWS, 2*time.Second) // initial bob offline
	_ = recvEnvelope(t, aliceWS, 2*time.Second) // ack

	srvA := httptest.NewServer(svcA.Handler())
	t.Cleanup(srvA.Close)
	bobWS := dialRealtime(t, srvA.URL, "tok:bob", "dev-1", false)
	_ = recvEnvelope(t, bobWS, 2*time.Second) // welcome

	bobOnline := recvEnvelope(t, aliceWS, 2*time.Second)
	var st realtime.StatusEvent
	_ = realtime.DecodeBody(bobOnline.Body, &st)
	if !st.Online || st.Account != "bob" {
		t.Fatalf("cross-replica status = %+v, want bob online", st)
	}

	// Send an oversized persistent notification (> MaxBusPayloadBytes) from replica A:
	// Bus sends a compact notification_ref and replica B loads it from sharedStore!
	bigPayload := json.RawMessage(`{"blob":"` + strings.Repeat("Z", realtime.MaxBusPayloadBytes+500) + `"}`)
	sent, err := svcA.Notify(context.Background(), realtime.Notification{
		To:         "alice",
		Code:       realtime.CodeReward,
		Subject:    "Big reward bundle",
		Content:    bigPayload,
		Persistent: true,
	})
	if err != nil {
		t.Fatalf("Notify big: %v", err)
	}
	gotEnv := recvEnvelope(t, aliceWS, 2*time.Second)
	if gotEnv.Type != realtime.TypeNotification {
		t.Fatalf("expected notification, got %+v", gotEnv)
	}
	var got realtime.Notification
	if err := realtime.DecodeBody(gotEnv.Body, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != sent.ID || len(got.Content) != len(bigPayload) {
		t.Fatalf("got ID=%d contentLen=%d, want ID=%d contentLen=%d", got.ID, len(got.Content), sent.ID, len(bigPayload))
	}
}

func TestMultiReplicaMultiDeviceAndCrossReplicaKickPresence(t *testing.T) {
	sharedBus := realtime.NewMemoryBus()
	t.Cleanup(func() { _ = sharedBus.Close() })

	svcA, err := realtime.NewService(realtime.Config{Verify: testVerifier, Bus: sharedBus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcA.Close() })

	svcB, err := realtime.NewService(realtime.Config{Verify: testVerifier, Bus: sharedBus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcB.Close() })

	srvA := httptest.NewServer(svcA.Handler())
	t.Cleanup(srvA.Close)
	srvB := httptest.NewServer(svcB.Handler())
	t.Cleanup(srvB.Close)

	// Observer Carol connects to replica B and follows Alice.
	carolWS := dialRealtime(t, srvB.URL, "tok:carol", "obs", false)
	_ = recvEnvelope(t, carolWS, 2*time.Second) // welcome
	sendEnvelope(t, carolWS, realtime.TypeFollow, "f-alice", realtime.FollowBody{Accounts: []string{"alice"}})
	_ = recvEnvelope(t, carolWS, 2*time.Second) // initial alice offline
	_ = recvEnvelope(t, carolWS, 2*time.Second) // ack

	// Alice connects dev-1 on replica A and dev-2 on replica B.
	aliceA := dialRealtime(t, srvA.URL, "tok:alice", "dev-1", false)
	_ = recvEnvelope(t, aliceA, 2*time.Second)
	onEv := recvEnvelope(t, carolWS, 2*time.Second)
	var st realtime.StatusEvent
	_ = realtime.DecodeBody(onEv.Body, &st)
	if !st.Online || st.Account != "alice" {
		t.Fatalf("expected alice online, got %+v", st)
	}

	aliceB := dialRealtime(t, srvB.URL, "tok:alice", "dev-2", false)
	_ = recvEnvelope(t, aliceB, 2*time.Second)

	// Disconnect dev-1 on replica A -> Alice is still on replica B, so both replicas stay online.
	_ = aliceA.Close(wsclient.CloseNormal, "")
	deadline := time.Now().Add(2 * time.Second)
	for svcA.ActiveSessions() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := svcA.Online("alice"); !ok {
		t.Fatal("svcA reported alice offline while dev-2 still connected on svcB")
	}
	if _, ok := svcB.Online("alice"); !ok {
		t.Fatal("svcB reported alice offline while dev-2 still connected on svcB")
	}

	// Disconnect dev-2 on replica B -> Alice is now offline everywhere and Carol gets offline status.
	_ = aliceB.Close(wsclient.CloseNormal, "")
	offEv := recvEnvelope(t, carolWS, 2*time.Second)
	st = realtime.StatusEvent{}
	_ = realtime.DecodeBody(offEv.Body, &st)
	if st.Online || st.Account != "alice" {
		t.Fatalf("expected alice offline after last device closed, got %+v", st)
	}
	if _, ok := svcA.Online("alice"); ok {
		t.Fatal("svcA still reports alice online after all devices disconnected")
	}
	if _, ok := svcB.Online("alice"); ok {
		t.Fatal("svcB still reports alice online after all devices disconnected")
	}

	// Cross-replica kick: Alice connects dev-1 on replica A, then reconnects dev-1 on replica B.
	aliceKickA := dialRealtime(t, srvA.URL, "tok:alice", "dev-1", false)
	_ = recvEnvelope(t, aliceKickA, 2*time.Second)
	_ = recvEnvelope(t, carolWS, 2*time.Second) // alice online

	aliceKickB := dialRealtime(t, srvB.URL, "tok:alice", "dev-1", false)
	_ = recvEnvelope(t, aliceKickB, 2*time.Second)

	deadline = time.Now().Add(2 * time.Second)
	for aliceKickA.State() != wsclient.Closed && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if code, _ := aliceKickA.CloseStatus(); code != realtime.CloseReplaced {
		t.Fatalf("kicked cross-replica close code = %d, want %d", code, realtime.CloseReplaced)
	}
	// Closing aliceKickB must now cleanly mark Alice offline on both replicas.
	_ = aliceKickB.Close(wsclient.CloseNormal, "")
	offEv2 := recvEnvelope(t, carolWS, 2*time.Second)
	st = realtime.StatusEvent{}
	_ = realtime.DecodeBody(offEv2.Body, &st)
	if st.Online || st.Account != "alice" {
		t.Fatalf("expected alice offline after kicked session closed, got %+v", st)
	}
	if _, ok := svcA.Online("alice"); ok {
		t.Fatal("svcA still reports alice online after cross-replica kick session closed")
	}
	if _, ok := svcB.Online("alice"); ok {
		t.Fatal("svcB still reports alice online after cross-replica kick session closed")
	}
}

func TestHandshakeOriginAndCredentialValidation(t *testing.T) {
	svc, err := realtime.NewService(realtime.Config{
		Verify:         testVerifier,
		AllowedOrigins: []string{"https://play.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/socket"

	// Malformed Origin with path or wrong scheme is rejected with 403.
	for _, badOrigin := range []string{"https://play.example.com/evil", "javascript://play.example.com", "https://evil.example.com"} {
		_, err := wsclient.Dial(context.Background(), wsURL, wsclient.Options{
			Header: http.Header{
				"Authorization": []string{"Bearer tok:alice"},
				"Origin":        []string{badOrigin},
			},
			Protocols: []string{realtime.Subprotocol},
		})
		if err == nil || !strings.Contains(err.Error(), "403") {
			t.Errorf("Origin %q dial err = %v, want 403", badOrigin, err)
		}
	}

	// Explicit bad Authorization header must not fall back to subprotocol token.
	_, err = wsclient.Dial(context.Background(), wsURL, wsclient.Options{
		Header: http.Header{
			"Authorization": []string{"Bearer bad-token"},
		},
		Protocols: []string{realtime.Subprotocol, realtime.EncodeAuthSubprotocol("tok:alice")},
	})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("bad Authorization with valid subprotocol err = %v, want 401", err)
	}

	// Offering only the auth subprotocol (without nsgo-realtime.v1) must never echo the auth token back.
	ws, err := wsclient.Dial(context.Background(), wsURL, wsclient.Options{
		Protocols: []string{realtime.EncodeAuthSubprotocol("tok:alice")},
	})
	if err != nil {
		t.Fatalf("subprotocol-only dial: %v", err)
	}
	t.Cleanup(func() { _ = ws.Close(wsclient.CloseNormal, "") })
	if proto := ws.Protocol(); proto != "" {
		t.Fatalf("server echoed protocol %q when only auth subprotocol was offered, want empty", proto)
	}
}

func TestRegisterHandlerAndStatusListener(t *testing.T) {
	svc, err := realtime.NewService(realtime.Config{Verify: testVerifier, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	// Built-in types cannot be overridden.
	if _, err := svc.RegisterHandler(realtime.TypePing, func(context.Context, string, realtime.Envelope) (any, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("expected built-in handler registration to fail")
	}

	unreg, err := svc.RegisterHandler(realtime.TypeParty, func(_ context.Context, account string, env realtime.Envelope) (any, error) {
		var body struct {
			Echo string `json:"echo"`
		}
		if err := realtime.DecodeBody(env.Body, &body); err != nil {
			return nil, realtime.ErrorBody{Code: "bad_echo", Message: err.Error()}
		}
		return map[string]string{"account": account, "echo": body.Echo}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var statusMu sync.Mutex
	var transitions []realtime.StatusEvent
	cancelStatus := svc.AddStatusListener(func(ev realtime.StatusEvent) {
		statusMu.Lock()
		transitions = append(transitions, ev)
		statusMu.Unlock()
	})
	defer cancelStatus()

	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)

	ws := dialRealtime(t, srv.URL, "tok:alice", "pc", false)
	_ = recvEnvelope(t, ws, 2*time.Second) // welcome

	sendEnvelope(t, ws, realtime.TypeParty, "p-1", map[string]string{"echo": "hi"})
	ack := recvEnvelope(t, ws, 2*time.Second)
	if ack.Type != realtime.TypeAck || ack.ID != "p-1" {
		t.Fatalf("ack = %+v", ack)
	}
	var ab realtime.AckBody
	if err := realtime.DecodeBody(ack.Body, &ab); err != nil || !ab.OK || !strings.Contains(string(ab.Data), `"echo":"hi"`) {
		t.Fatalf("ack body = %+v (%v)", ab, err)
	}

	sendEnvelope(t, ws, realtime.TypeParty, "p-2", map[string]string{"wrong": "field"})
	errEnv := recvEnvelope(t, ws, 2*time.Second)
	if errEnv.Type != realtime.TypeError || errEnv.ID != "p-2" {
		t.Fatalf("errEnv = %+v", errEnv)
	}
	var eb realtime.ErrorBody
	if err := realtime.DecodeBody(errEnv.Body, &eb); err != nil || eb.Code != "bad_echo" {
		t.Fatalf("eb = %+v (%v)", eb, err)
	}

	unreg()
	sendEnvelope(t, ws, realtime.TypeParty, "p-3", map[string]string{"echo": "after"})
	errEnv2 := recvEnvelope(t, ws, 2*time.Second)
	if errEnv2.Type != realtime.TypeError {
		t.Fatalf("expected error after unregister, got %+v", errEnv2)
	}

	_ = ws.Close(wsclient.CloseNormal, "")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		statusMu.Lock()
		n := len(transitions)
		statusMu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	statusMu.Lock()
	defer statusMu.Unlock()
	if len(transitions) != 2 || !transitions[0].Online || transitions[1].Online || transitions[0].Account != "alice" {
		t.Fatalf("transitions = %+v", transitions)
	}
}
