package gameserver_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

func TestParseConfigLoadErrors(t *testing.T) {
	data := []byte("version: 1\nlisten:\n  websocket:\n    addr: localhost\n")
	_, err := gameserver.ParseConfig(data)
	e := loaderrtest.ExpectField(t, err, "", data, "listen.websocket.addr")
	if !strings.Contains(e.Fix, "host:port") {
		t.Errorf("fix = %q, want it to ask for a host:port address", e.Fix)
	}

	data = []byte("version: 1\nlisten:\n  udp:\n    addr: \":8444\"\nlimits:\n  policy: ignore\n")
	_, err = gameserver.ParseConfig(data)
	e = loaderrtest.ExpectField(t, err, "", data, "limits.policy")
	if !strings.Contains(e.Fix, "throttle") {
		t.Errorf("fix = %q, want it to name the policies", e.Fix)
	}

	data = []byte("version: 2\nlisten:\n  udp:\n    addr: \":8444\"\n")
	_, err = gameserver.ParseConfig(data)
	e = loaderrtest.ExpectField(t, err, "", data, "version")
	if !strings.Contains(e.Fix, "1") {
		t.Errorf("fix = %q, want it to name version 1", e.Fix)
	}

	data = []byte("version: 1\nlisten:\n  udp:\n    addr: \":8444\"\nmaxPlayers: 2\n")
	_, err = gameserver.ParseConfig(data)
	e = loaderrtest.Expect(t, err, "", 5)
	if !strings.Contains(e.Problem, "maxPlayers") {
		t.Errorf("problem = %q, want it to name the unknown field", e.Problem)
	}
}
