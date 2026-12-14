package netplay

import (
	"errors"
	"math"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestVersionOneHelloAndRejectStayReadable(t *testing.T) {
	// A version-1 client's hello is refused by version, and the nonce comes back so the server can answer it.
	var nonce [hsNonceSize]byte
	for i := range nonce {
		nonce[i] = byte(i)
	}
	v1 := make([]byte, hsHelloHeader)
	v1[0], v1[1] = hsHello, 1
	copy(v1[2:18], nonce[:])
	if _, err := decodeHello(v1); !errors.Is(err, errHandshakeVersion) {
		t.Fatalf("a version-1 hello = %v, want errHandshakeVersion", err)
	}

	reply := encodeRejectV1(nonce, hsReasonVersion, 0)
	w, err := acceptServerHandshake(reply, nonce)
	var rejected *RejectError
	if !errors.As(err, &rejected) || rejected.Code != RejectHandshakeVersion || rejected.Reason != hsReasonVersion {
		t.Fatalf("the version-1 reject = %+v, %v, want RejectHandshakeVersion", rejected, err)
	}
	if w.nonce != nonce {
		t.Fatalf("the version-1 reject nonce = %x, want %x", w.nonce, nonce)
	}
}

func TestClientVersionComparison(t *testing.T) {
	for _, tc := range []struct {
		got, min string
		old      bool
	}{
		{"1.0.0", "1.0.0", false},
		{"1.0.1", "1.0.0", false},
		{"1.8.9", "1.9.0", true},
		{"1.9", "1.9.0", false},
		{"2", "1.9.9", false},
		{"1.9.9.9", "1.9.9", true},
		{"dev", "1.0.0", true},
	} {
		got, ok1 := parseClientVersion(tc.got)
		min, ok2 := parseClientVersion(tc.min)
		if !ok1 || !ok2 {
			if !tc.old {
				t.Errorf("parse %q or %q failed", tc.got, tc.min)
			}
			continue
		}
		if lessVersion(got, min) != tc.old {
			t.Errorf("lessVersion(%q, %q) = %v, want %v", tc.got, tc.min, lessVersion(got, min), tc.old)
		}
	}
}

func TestRejectCodeStringsAndRoundTrip(t *testing.T) {
	var nonce [hsNonceSize]byte
	for i := range nonce {
		nonce[i] = byte(0x30 + i)
	}
	cases := []struct {
		code       RejectCode
		name       string
		reason     string
		retryAfter time.Duration
		wantRetry  time.Duration
	}{
		{RejectUnspecified, "unspecified", "no details", 0, 0},
		{RejectServerFull, "server full", reasonServerFull, 500 * time.Millisecond, time.Second},
		{RejectMaintenance, "maintenance", "deploying, back soon", 10 * time.Minute, 10 * time.Minute},
		{RejectUpdateRequired, "update required", "please update", 0, 0},
		{RejectBanned, "banned", "account suspended", 24 * time.Hour, 24 * time.Hour},
		{RejectInvalidToken, "invalid token", "expired token", 5 * time.Second, 5 * time.Second},
		{RejectHandshakeVersion, "handshake version", hsReasonVersion, 0, 0},
		{RejectAlreadySignedIn, "already signed in", reasonAlreadySignedIn, 0, 0},
	}
	for _, tc := range cases {
		if got := tc.code.String(); got != tc.name {
			t.Errorf("RejectCode(%d).String() = %q, want %q", tc.code, got, tc.name)
		}
		wire := encodeReject(nonce, tc.code, tc.reason, tc.retryAfter, 0)
		w, err := acceptServerHandshake(wire, nonce)
		var rej *RejectError
		if !errors.As(err, &rej) || !errors.Is(err, ErrRejected) {
			t.Fatalf("code %v: acceptServerHandshake = %v, want *RejectError matching ErrRejected", tc.code, err)
		}
		if w.nonce != nonce {
			t.Fatalf("code %v: nonce = %x, want %x", tc.code, w.nonce, nonce)
		}
		if rej.Code != tc.code || rej.Reason != tc.reason || rej.RetryAfter != tc.wantRetry {
			t.Errorf("code %v: got %+v, want code=%v reason=%q retryAfter=%v", tc.code, rej, tc.code, tc.reason, tc.wantRetry)
		}
		if !strings.Contains(rej.Error(), tc.reason) {
			t.Errorf("code %v: Error() = %q, want reason %q", tc.code, rej.Error(), tc.reason)
		}
		if tc.code != RejectUnspecified && !strings.Contains(rej.Error(), tc.name) {
			t.Errorf("code %v: Error() = %q, want code name %q", tc.code, rej.Error(), tc.name)
		}
	}
	if got := RejectCode(99).String(); got != "unknown" {
		t.Errorf("unknown RejectCode.String() = %q, want unknown", got)
	}
	if got := retryAfterSeconds(-time.Second); got != 0 {
		t.Errorf("retryAfterSeconds(-1s) = %d, want 0", got)
	}
	if got := retryAfterSeconds(time.Duration(math.MaxInt64)); got != math.MaxUint32 {
		t.Errorf("retryAfterSeconds(MaxInt64) = %d, want %d", got, uint32(math.MaxUint32))
	}
}

func TestSessionTableVerifyMappingAndInvalidMinVersion(t *testing.T) {
	t.Run("legacy Verify plain error maps to RejectInvalidToken", func(t *testing.T) {
		tbl := newSessionTable(Auth{
			Verify: func(PeerID, []byte) error { return errors.New("expired credential") },
		}, 1, false)
		_, code, reason, retryAfter, ok := tbl.verify(2, hello{token: []byte("t")}, netip.AddrPort{})
		if ok || code != RejectInvalidToken || reason != "expired credential" || retryAfter != 0 {
			t.Fatalf("verify = (%v, %q, %v, %v), want (invalid token, expired credential, 0, false)", code, reason, retryAfter, ok)
		}
	})

	t.Run("legacy Verify RejectError preserves code and RetryAfter", func(t *testing.T) {
		tbl := newSessionTable(Auth{
			Verify: func(PeerID, []byte) error {
				return &RejectError{Code: RejectBanned, Reason: "cheating", RetryAfter: 30 * time.Second}
			},
		}, 1, false)
		_, code, reason, retryAfter, ok := tbl.verify(2, hello{token: []byte("t")}, netip.AddrPort{})
		if ok || code != RejectBanned || reason != "cheating" || retryAfter != 30*time.Second {
			t.Fatalf("verify = (%v, %q, %v, %v), want (banned, cheating, 30s, false)", code, reason, retryAfter, ok)
		}
	})

	t.Run("unparsable MinClientVersion leaves gate off", func(t *testing.T) {
		tbl := newSessionTable(Auth{MinClientVersion: "not-a-version"}, 1, false)
		if _, _, _, _, ok := tbl.verify(2, hello{clientVersion: "0.0.1"}, netip.AddrPort{}); !ok {
			t.Fatal("unparsable MinClientVersion locked out a client instead of leaving the gate off")
		}
	})

	t.Run("empty RejectError reason defaults to code name", func(t *testing.T) {
		tbl := newSessionTable(Auth{
			VerifyHello: func(Hello) error {
				return &RejectError{Code: RejectMaintenance, RetryAfter: 2 * time.Minute}
			},
		}, 1, false)
		_, code, reason, retryAfter, ok := tbl.verify(2, hello{clientVersion: "1.0.0"}, netip.AddrPort{})
		if ok || code != RejectMaintenance || reason != "maintenance" || retryAfter != 2*time.Minute {
			t.Fatalf("verify = (%v, %q, %v, %v), want (maintenance, maintenance, 2m, false)", code, reason, retryAfter, ok)
		}
	})
}
