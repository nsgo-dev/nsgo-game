//go:build !js

package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/client"
)

func testVerify(_ context.Context, tok string) (string, error) {
	acct, ok := strings.CutPrefix(tok, "tok:")
	if !ok || acct == "" {
		return "", errors.New("bad token")
	}
	return acct, nil
}

func TestClientNativeLoopbackEndToEnd(t *testing.T) {
	svc, err := realtime.NewService(realtime.Config{Verify: testVerify})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)

	alice, err := client.New(client.Options{
		URL:            srv.URL,
		Token:          "tok:alice",
		Device:         "dev-a",
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.Close() })

	bob, err := client.New(client.Options{
		URL:            srv.URL,
		Token:          "tok:bob",
		Device:         "dev-b",
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bob.Close() })

	ctx := context.Background()
	alice.Start(ctx)
	waitEvent(t, alice, client.EventConnected, 2*time.Second)

	if err := alice.Follow("bob"); err != nil {
		t.Fatal(err)
	}
	stOff := waitEvent(t, alice, client.EventStatus, 2*time.Second)
	if stOff.Status == nil || stOff.Status.Account != "bob" || stOff.Status.Online {
		t.Fatalf("initial bob status = %+v", stOff)
	}

	// Bob connects and sets status -> Alice receives online and status events on her game loop.
	bob.Start(ctx)
	waitEvent(t, bob, client.EventConnected, 2*time.Second)

	stOn := waitEvent(t, alice, client.EventStatus, 2*time.Second)
	if stOn.Status == nil || stOn.Status.Account != "bob" || !stOn.Status.Online {
		t.Fatalf("bob online event = %+v", stOn)
	}

	if err := bob.SetStatus("Playing Ranked"); err != nil {
		t.Fatal(err)
	}
	stTxt := waitEvent(t, alice, client.EventStatus, 2*time.Second)
	if stTxt.Status == nil || stTxt.Status.Status != "Playing Ranked" {
		t.Fatalf("bob status text = %+v", stTxt)
	}

	// Server pushes persistent notification -> Alice gets live EventNotification AND can list/delete via HTTP.
	sent, err := svc.Notify(ctx, realtime.Notification{
		To:         "alice",
		Code:       realtime.CodeTournamentRoundEnd,
		Subject:    "Round over",
		Content:    json.RawMessage(`{"rank":1}`),
		Persistent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	nEv := waitEvent(t, alice, client.EventNotification, 2*time.Second)
	if nEv.Notification == nil || nEv.Notification.ID != sent.ID || nEv.Notification.Code != realtime.CodeTournamentRoundEnd {
		t.Fatalf("live notification = %+v", nEv)
	}

	page, err := alice.ListNotifications(ctx, "", 10)
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	if len(page.Notifications) != 1 || page.Notifications[0].ID != sent.ID {
		t.Fatalf("page = %+v", page)
	}
	if err := alice.DeleteNotification(ctx, sent.ID); err != nil {
		t.Fatalf("DeleteNotification: %v", err)
	}
	if err := alice.DeleteNotification(ctx, sent.ID); !errors.Is(err, realtime.ErrNotFound) {
		t.Fatalf("repeat DeleteNotification = %v, want ErrNotFound", err)
	}

	// Drain clears any remaining events cleanly.
	_ = alice.Drain(func(client.Event) {})
	if alice.Buffered() != 0 {
		t.Fatalf("Buffered after Drain = %d", alice.Buffered())
	}
}

func TestClientDuplicateSessionStopsReconnect(t *testing.T) {
	svc, err := realtime.NewService(realtime.Config{Verify: testVerify})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)

	first, err := client.New(client.Options{
		URL:            srv.URL,
		Token:          "tok:alice",
		Device:         "same-device",
		InitialBackoff: 15 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })

	second, err := client.New(client.Options{
		URL:            srv.URL,
		Token:          "tok:alice",
		Device:         "same-device",
		InitialBackoff: 15 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })

	first.Start(context.Background())
	waitEvent(t, first, client.EventConnected, 2*time.Second)

	second.Start(context.Background())
	waitEvent(t, second, client.EventConnected, 2*time.Second)

	disc := waitEvent(t, first, client.EventDisconnected, 2*time.Second)
	if disc.CloseCode != realtime.CloseReplaced {
		t.Fatalf("first close code = %d, want %d", disc.CloseCode, realtime.CloseReplaced)
	}
	// The client settles its state before queuing the event, so no wait is needed.
	if first.State() != client.StateClosed {
		t.Fatalf("first state = %v, want StateClosed", first.State())
	}
}
