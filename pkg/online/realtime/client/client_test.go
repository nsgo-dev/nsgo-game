package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/client"
	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

// loopbackSocket is a target-neutral in-memory Socket so the client's
// reconnect, replay, envelope decoding, and game-loop Poll/Drain behavior are
// tested on both native and GOOS=js builds.
type loopbackSocket struct {
	mu          sync.Mutex
	inbox       []wsclient.Message
	sent        []string
	state       wsclient.State
	closeCode   int
	closeReason string
	err         error
	onSend      func(text string)
}

func newLoopbackSocket(onSend func(text string)) *loopbackSocket {
	return &loopbackSocket{state: wsclient.Open, onSend: onSend}
}

func (s *loopbackSocket) pushText(text string) {
	s.mu.Lock()
	if s.state == wsclient.Open {
		s.inbox = append(s.inbox, wsclient.Message{Text: true, Data: []byte(text)})
	}
	s.mu.Unlock()
}

func (s *loopbackSocket) drop(code int, reason string) {
	s.mu.Lock()
	if s.state == wsclient.Open {
		s.state = wsclient.Closed
		s.closeCode = code
		s.closeReason = reason
	}
	s.mu.Unlock()
}

func (s *loopbackSocket) SendText(text string) error {
	s.mu.Lock()
	if s.state != wsclient.Open {
		s.mu.Unlock()
		return wsclient.ErrClosed
	}
	s.sent = append(s.sent, text)
	fn := s.onSend
	s.mu.Unlock()
	if fn != nil {
		fn(text)
	}
	return nil
}

func (s *loopbackSocket) Recv() (wsclient.Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.inbox) == 0 {
		return wsclient.Message{}, false
	}
	msg := s.inbox[0]
	s.inbox = s.inbox[1:]
	return msg, true
}

func (s *loopbackSocket) State() wsclient.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *loopbackSocket) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *loopbackSocket) CloseStatus() (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeCode, s.closeReason
}

func (s *loopbackSocket) Close(code int, reason string) error {
	s.drop(code, reason)
	return nil
}

func waitEvent(t *testing.T, cli *client.Client, kind client.EventKind, timeout time.Duration) client.Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ev, ok := cli.Poll(); ok {
			if ev.Kind == kind {
				return ev
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for event kind %d", kind)
	return client.Event{}
}

func TestClientLoopbackReconnectAndReplay(t *testing.T) {
	var mu sync.Mutex
	var dialCount int
	var socks []*loopbackSocket
	var replayedFollow, replayedStatus bool

	dialFn := func(_ context.Context, _ string, _ wsclient.Options) (client.Socket, error) {
		mu.Lock()
		dialCount++
		attempt := dialCount
		mu.Unlock()

		var sock *loopbackSocket
		sock = newLoopbackSocket(func(text string) {
			env, err := realtime.DecodeEnvelope([]byte(text))
			if err != nil {
				return
			}
			mu.Lock()
			if attempt == 2 && env.Type == realtime.TypeFollow {
				replayedFollow = true
			}
			if attempt == 2 && env.Type == realtime.TypeStatus {
				replayedStatus = true
			}
			mu.Unlock()
			ack, _ := realtime.EncodeEnvelope(realtime.TypeAck, env.ID, realtime.AckBody{OK: true})
			sock.pushText(string(ack))
		})
		welcome, _ := realtime.EncodeEnvelope(realtime.TypeWelcome, "", realtime.WelcomeBody{
			Account:   "alice",
			Device:    "web-1",
			Session:   "s-" + string(rune('0'+attempt)),
			MaxFollow: 200,
		})
		sock.pushText(string(welcome))
		if attempt == 2 {
			notif, _ := realtime.EncodeEnvelope(realtime.TypeNotification, "9", realtime.Notification{
				ID:         9,
				To:         "alice",
				Code:       realtime.CodeFriendRequest,
				Subject:    "After reconnect",
				Sender:     "bob",
				Content:    json.RawMessage(`{"ok":true}`),
				Persistent: true,
			})
			sock.pushText(string(notif))
		}
		mu.Lock()
		socks = append(socks, sock)
		mu.Unlock()
		return sock, nil
	}

	cli, err := client.New(client.Options{
		URL:            "ws://127.0.0.1:9999/v1/socket",
		Token:          "tok:alice",
		Device:         "web-1",
		InitialBackoff: 15 * time.Millisecond,
		MaxBackoff:     50 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
		Dial:           dialFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cli.Close() })

	if err := cli.Follow("bob"); err != nil {
		t.Fatal(err)
	}
	if err := cli.SetStatus("In menu"); err != nil {
		t.Fatal(err)
	}

	cli.Start(context.Background())
	ev1 := waitEvent(t, cli, client.EventConnected, 2*time.Second)
	if ev1.Account != "alice" || ev1.Session != "s-1" {
		t.Fatalf("first connected event = %+v", ev1)
	}

	// Simulate abnormal disconnect -> client reconnects, replays Follow + SetStatus, receives notification.
	mu.Lock()
	socks[0].drop(wsclient.CloseAbnormal, "")
	mu.Unlock()

	ev2 := waitEvent(t, cli, client.EventConnected, 2*time.Second)
	if ev2.Session != "s-2" {
		t.Fatalf("second connected event = %+v", ev2)
	}
	nEv := waitEvent(t, cli, client.EventNotification, 2*time.Second)
	if nEv.Notification == nil || nEv.Notification.ID != 9 || nEv.Notification.Code != realtime.CodeFriendRequest {
		t.Fatalf("notification event = %+v", nEv)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := replayedFollow && replayedStatus
		mu.Unlock()
		if ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if !replayedFollow || !replayedStatus {
		t.Fatalf("reconnect replay follow=%v status=%v, want both true", replayedFollow, replayedStatus)
	}
	mu.Unlock()
}

func TestClientBoundedQueueAndContextCancelState(t *testing.T) {
	sock := newLoopbackSocket(nil)
	welcome, _ := realtime.EncodeEnvelope(realtime.TypeWelcome, "", realtime.WelcomeBody{
		Account:   "alice",
		Session:   "s-1",
		MaxFollow: 200,
	})
	sock.pushText(string(welcome))
	for i := uint64(1); i <= 5; i++ {
		notif, _ := realtime.EncodeEnvelope(realtime.TypeNotification, "", realtime.Notification{
			ID:      i,
			To:      "alice",
			Code:    int(i),
			Subject: "msg",
		})
		sock.pushText(string(notif))
	}

	cli, err := client.New(client.Options{
		URL:            "https://api.example.com#ignored",
		Token:          "tok:alice",
		MaxEvents:      2,
		InitialBackoff: 10 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
		Dial: func(_ context.Context, _ string, _ wsclient.Options) (client.Socket, error) {
			return sock, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cli.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	cli.Start(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for cli.Dropped() < 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if cli.Buffered() != 2 || cli.Dropped() < 4 {
		t.Fatalf("Buffered=%d Dropped=%d, want Buffered=2 Dropped>=4", cli.Buffered(), cli.Dropped())
	}
	var ids []uint64
	cli.Drain(func(ev client.Event) {
		if ev.Notification != nil {
			ids = append(ids, ev.Notification.ID)
		}
	})
	if len(ids) != 2 || ids[0] != 4 || ids[1] != 5 {
		t.Fatalf("retained notification IDs = %v, want [4 5]", ids)
	}

	// Cancelling Start's context cleanly transitions State() to StateClosed.
	cancel()
	deadline = time.Now().Add(2 * time.Second)
	for cli.State() != client.StateClosed && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if cli.State() != client.StateClosed {
		t.Fatalf("state after ctx cancel = %v, want StateClosed", cli.State())
	}
}

func TestClientRequestResponseAndServerError(t *testing.T) {
	var sock *loopbackSocket
	sock = newLoopbackSocket(func(text string) {
		env, err := realtime.DecodeEnvelope([]byte(text))
		if err != nil {
			return
		}
		var req map[string]string
		_ = realtime.DecodeBody(env.Body, &req)
		if req["fail"] == "yes" {
			frame, _ := realtime.EncodeEnvelope(realtime.TypeError, env.ID, realtime.ErrorBody{
				Code:    "party_full",
				Message: "full",
			})
			sock.pushText(string(frame))
			return
		}
		frame, _ := realtime.EncodeEnvelope(realtime.TypeAck, env.ID, realtime.AckBody{
			OK:   true,
			Data: json.RawMessage(`{"id":"p1"}`),
		})
		sock.pushText(string(frame))
	})
	welcome, _ := realtime.EncodeEnvelope(realtime.TypeWelcome, "", realtime.WelcomeBody{
		Account:   "alice",
		Session:   "s-1",
		MaxFollow: 200,
	})
	sock.pushText(string(welcome))

	cli, err := client.New(client.Options{
		URL:            "https://api.example.com",
		Token:          "tok:alice",
		InitialBackoff: 10 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
		Dial: func(_ context.Context, _ string, _ wsclient.Options) (client.Socket, error) {
			return sock, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cli.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cli.Start(ctx)
	_ = waitEvent(t, cli, client.EventConnected, 2*time.Second)

	data, err := cli.Request(ctx, realtime.TypeParty, map[string]string{"action": "create"})
	if err != nil || string(data) != `{"id":"p1"}` {
		t.Fatalf("Request = (%s, %v)", data, err)
	}

	_, err = cli.Request(ctx, realtime.TypeParty, map[string]string{"fail": "yes"})
	var se *client.ServerError
	if !errors.As(err, &se) || se.Code != "party_full" {
		t.Fatalf("expected ServerError(party_full), got %v", err)
	}
}
