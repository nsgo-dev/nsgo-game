package gameserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type kickCall struct {
	peer   netplay.PeerID
	reason string
}

// TestAdminKickRejectsPeerIDsOutsideUint32 guards the fix for the CodeQL alert where "kick" parsed the peer id as a 64-bit integer and truncated it to the uint32 netplay.PeerID, so "kick 4294967297" kicked peer 1.
func TestAdminKickRejectsPeerIDsOutsideUint32(t *testing.T) {
	var calls []kickCall
	reg := admin.NewRegistry()
	if err := gameserver.RegisterAdminCommands(reg, gameserver.AdminCommands{
		Kick: func(_ context.Context, peer netplay.PeerID, reason string) error {
			calls = append(calls, kickCall{peer: peer, reason: reason})
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	run := func(line string) (string, error) {
		fields := strings.Fields(line)
		return reg.Run(context.Background(), fields[0], fields[1:])
	}

	for _, line := range []string{
		"kick 4294967297",
		"kick 18446744073709551615",
		"kick 0",
		"kick -1",
		"kick abc",
	} {
		out, err := run(line)
		if err == nil || !strings.Contains(err.Error(), "invalid peer id") {
			t.Errorf("%q = %q, %v; want an invalid peer id error", line, out, err)
		}
		if len(calls) != 0 {
			t.Fatalf("%q called kick with %+v; want no call", line, calls)
		}
	}

	out, err := run("kick 4294967295 bye")
	if err != nil {
		t.Fatalf("kick 4294967295 bye: %v", err)
	}
	if want := []kickCall{{peer: 4294967295, reason: "bye"}}; len(calls) != 1 || calls[0] != want[0] {
		t.Fatalf("kick calls = %+v; want %+v", calls, want)
	}
	if want := "kicked peer 4294967295 (bye)"; out != want {
		t.Fatalf("kick output = %q; want %q", out, want)
	}
}
