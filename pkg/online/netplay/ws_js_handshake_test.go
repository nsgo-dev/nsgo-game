//go:build js && wasm

package netplay

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestJSDialWebSocketWithSendsClientVersionAndHandlesGate(t *testing.T) {
	made := installFakeWebSocket(t)
	wt, err := DialWebSocketWith("ws://example.test/game", DialOptions{
		Token:         []byte("browser-tok"),
		ClientVersion: "1.4.2",
	})
	if err != nil {
		t.Fatalf("DialWebSocketWith: %v", err)
	}
	defer func() { _ = wt.Close() }()
	if len(*made) != 1 {
		t.Fatalf("opened %d WebSockets, want 1", len(*made))
	}
	sock := (*made)[0]
	sock.value.Call("onopen")
	if len(*sock.sent) != 1 {
		t.Fatalf("sent %d frames on open, want 1 hello", len(*sock.sent))
	}

	h, err := decodeHello((*sock.sent)[0])
	if err != nil {
		t.Fatalf("decodeHello: %v", err)
	}
	if string(h.token) != "browser-tok" || h.clientVersion != "1.4.2" {
		t.Fatalf("browser hello = token %q version %q, want browser-tok / 1.4.2", h.token, h.clientVersion)
	}

	// Verify the server gate rejects an outdated browser hello with RejectUpdateRequired and admits a current one.
	strictTbl := newSessionTable(Auth{MinClientVersion: "2.0.0"}, 1, false)
	if _, code, reason, retryAfter, ok := strictTbl.verify(2, h, netip.AddrPort{}); ok || code != RejectUpdateRequired {
		t.Fatalf("strict gate = (%v, %q, %v, %v), want RejectUpdateRequired", code, reason, retryAfter, ok)
	} else {
		wt.onMessage(sock.value, encodeReject(h.nonce, code, reason, retryAfter, 0))
		if wt.State() != ConnDisconnected {
			t.Fatalf("State = %v, want disconnected", wt.State())
		}
		var rej *RejectError
		if !errors.As(wt.Err(), &rej) || rej.Code != RejectUpdateRequired {
			t.Fatalf("Err = %v, want RejectUpdateRequired", wt.Err())
		}
	}

	// A second dial against a server whose MinClientVersion allows 1.4.2 succeeds.
	wt2, err := DialWebSocketWith("ws://example.test/game", DialOptions{
		Token:         []byte("browser-tok"),
		ClientVersion: "1.4.2",
	})
	if err != nil {
		t.Fatalf("DialWebSocketWith second: %v", err)
	}
	defer func() { _ = wt2.Close() }()
	sock2 := (*made)[1]
	sock2.value.Call("onopen")
	h2, err := decodeHello((*sock2.sent)[0])
	if err != nil {
		t.Fatalf("decodeHello second: %v", err)
	}
	allowTbl := newSessionTable(Auth{
		MinClientVersion: "1.4.0",
		Verify: func(PeerID, []byte) error {
			return nil
		},
	}, 1, false)
	if _, _, _, _, ok := allowTbl.verify(2, h2, netip.AddrPort{}); !ok {
		t.Fatal("allowTbl refused browser client 1.4.2 against MinClientVersion 1.4.0")
	}
	wt2.onMessage(sock2.value, encodeWelcome(welcome{nonce: h2.nonce, peer: 9, server: 1}))
	if wt2.State() != ConnOpen || wt2.LocalID() != 9 {
		t.Fatalf("state=%v id=%d, want open/9", wt2.State(), wt2.LocalID())
	}
}

func TestJSDialWebSocketWithEveryRejectCodeAndRetryAfter(t *testing.T) {
	made := installFakeWebSocket(t)
	cases := []struct {
		name       string
		code       RejectCode
		reason     string
		retryAfter time.Duration
		wantRetry  time.Duration
	}{
		{"unspecified", RejectUnspecified, "custom refusal", 0, 0},
		{"server_full", RejectServerFull, reasonServerFull, 15 * time.Second, 15 * time.Second},
		{"maintenance", RejectMaintenance, "deploying", 90 * time.Second, 90 * time.Second},
		{"update_required", RejectUpdateRequired, "update needed", 0, 0},
		{"banned", RejectBanned, "account suspended", 24 * time.Hour, 24 * time.Hour},
		{"invalid_token", RejectInvalidToken, "expired", 500 * time.Millisecond, time.Second},
		{"handshake_version", RejectHandshakeVersion, hsReasonVersion, 30 * time.Second, 30 * time.Second},
		{"already_signed_in", RejectAlreadySignedIn, reasonAlreadySignedIn, 0, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wt, err := DialWebSocketWith("ws://example.test/game", DialOptions{
				Token:         []byte("t"),
				ClientVersion: "1.2.3",
			})
			if err != nil {
				t.Fatalf("DialWebSocketWith: %v", err)
			}
			defer func() { _ = wt.Close() }()

			sock := (*made)[len(*made)-1]
			wt.mu.Lock()
			nonce := wt.nonce
			wt.mu.Unlock()

			wt.onMessage(sock.value, encodeReject(nonce, tc.code, tc.reason, tc.retryAfter, 0))
			if wt.State() != ConnDisconnected {
				t.Fatalf("State = %v, want disconnected", wt.State())
			}
			var rej *RejectError
			if !errors.As(wt.Err(), &rej) || !errors.Is(wt.Err(), ErrRejected) {
				t.Fatalf("Err = %v, want *RejectError matching ErrRejected", wt.Err())
			}
			if rej.Code != tc.code || rej.Reason != tc.reason || rej.RetryAfter != tc.wantRetry {
				t.Fatalf("RejectError = %+v, want code=%v reason=%q retryAfter=%v", rej, tc.code, tc.reason, tc.wantRetry)
			}
		})
	}
}

func TestJSDialWebSocketWithReadsVersionOneReject(t *testing.T) {
	made := installFakeWebSocket(t)
	wt, err := DialWebSocketWith("ws://example.test/game", DialOptions{
		Token:         []byte("t"),
		ClientVersion: "1.0.0",
	})
	if err != nil {
		t.Fatalf("DialWebSocketWith: %v", err)
	}
	defer func() { _ = wt.Close() }()

	sock := (*made)[0]
	wt.mu.Lock()
	nonce := wt.nonce
	wt.mu.Unlock()

	wt.onMessage(sock.value, encodeRejectV1(nonce, hsReasonVersion, 0))
	if wt.State() != ConnDisconnected {
		t.Fatalf("State = %v, want disconnected", wt.State())
	}
	var rej *RejectError
	if !errors.As(wt.Err(), &rej) || rej.Code != RejectHandshakeVersion || rej.Reason != hsReasonVersion {
		t.Fatalf("Err = %v, want RejectHandshakeVersion with %q", wt.Err(), hsReasonVersion)
	}
}
