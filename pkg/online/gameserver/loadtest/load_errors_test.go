package loadtest_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
)

func TestLoadErrors(t *testing.T) {
	data := []byte("version: 2\ntarget: ws://127.0.0.1:8443/game\nclients: 4\nduration: 1s\nscript: pingpong\n")
	_, err := loadtest.Load(data)
	e := loaderrtest.ExpectField(t, err, "", data, "version")
	if !strings.Contains(e.Fix, "1") {
		t.Errorf("fix = %q, want version 1 hint", e.Fix)
	}

	data = []byte("version: 1\ntarget: http://127.0.0.1:8443/game\nclients: 4\nduration: 1s\nscript: pingpong\n")
	_, err = loadtest.Load(data)
	e = loaderrtest.ExpectField(t, err, "", data, "target")
	if !strings.Contains(e.Fix, "ws://") {
		t.Errorf("fix = %q, want scheme hint", e.Fix)
	}

	data = []byte("version: 1\ntarget: ws://127.0.0.1:8443/game\nclients: 0\nduration: 1s\nscript: pingpong\n")
	_, err = loadtest.Load(data)
	loaderrtest.ExpectField(t, err, "", data, "clients")

	data = []byte("version: 1\ntarget: ws://127.0.0.1:8443/game\nclients: 4\nduration: 1s\nscript: pingpong\nextraField: true\n")
	_, err = loadtest.Load(data)
	e = loaderrtest.Expect(t, err, "", 6)
	if !strings.Contains(e.Problem, "extraField") {
		t.Errorf("problem = %q, want extraField", e.Problem)
	}

	repData := []byte("version: 2\ntarget: ws://127.0.0.1:8443/game\nscript: pingpong\n")
	_, err = loadtest.ParseReport(repData)
	loaderrtest.ExpectField(t, err, "", repData, "version")

	repData = []byte("version: 1\ntarget: ws://127.0.0.1:8443/game\nscript: pingpong\nunknownKey: 1\n")
	_, err = loadtest.ParseReport(repData)
	e = loaderrtest.Expect(t, err, "", 4)
	if !strings.Contains(e.Problem, "unknownKey") {
		t.Errorf("problem = %q, want unknownKey", e.Problem)
	}
}
