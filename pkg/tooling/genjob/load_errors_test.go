package genjob_test

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genjob"
)

func TestParseLoadErrors(t *testing.T) {
	base, err := os.ReadFile("testdata/job.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("unknown field", func(t *testing.T) {
		_, err := genjob.Parse(append(append([]byte(nil), base...), "unknown: true\n"...))
		loaderrtest.Expect(t, err, "", strings.Count(string(base), "\n")+1)
	})
	t.Run("duplicate field", func(t *testing.T) {
		_, err := genjob.Parse(append([]byte("tool: generate\n"), base...))
		loaderrtest.Expect(t, err, "", 5)
	})
	t.Run("unsupported version", func(t *testing.T) {
		data := []byte(strings.Replace(string(base), "version: 1", "version: 3", 1))
		_, err := genjob.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
	t.Run("invalid state", func(t *testing.T) {
		data := []byte(strings.Replace(string(base), "state: completed", "state: paused", 1))
		_, err := genjob.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "state")
	})
	t.Run("candidate hash", func(t *testing.T) {
		data := []byte(strings.Replace(string(base), "sha256: 9f86", "sha256: 9F86", 1))
		_, err := genjob.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "candidates[0].sha256")
	})
}
