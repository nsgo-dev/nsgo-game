package remoteconfig_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
)

func TestLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: true\n")
		_, err := remoteconfig.Parse(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("unsupported key type", func(t *testing.T) {
		data := []byte("version: 1\nkeys:\n  - name: flag\n    type: map\n    default: true\n")
		_, err := remoteconfig.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "keys[0].type")
	})

	t.Run("default type mismatch", func(t *testing.T) {
		data := []byte("version: 1\nkeys:\n  - name: price\n    type: int\n    default: \"499\"\n")
		_, err := remoteconfig.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "keys[0].default")
	})

	t.Run("invalid semver range", func(t *testing.T) {
		data := []byte("version: 1\nkeys:\n  - name: flag\n    type: bool\n    default: false\nrules:\n  - id: r1\n    when:\n      minAppVersion: 2.0.0\n      maxAppVersion: 1.0.0\n    values:\n      flag: true\n")
		_, err := remoteconfig.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "rules[0].when.maxAppVersion")
	})

	t.Run("experiment event and start mutually exclusive", func(t *testing.T) {
		data := []byte("version: 1\nkeys:\n  - name: flag\n    type: bool\n    default: false\nexperiments:\n  - id: e1\n    salt: s1\n    event: winter\n    start: \"2026-12-01T00:00:00Z\"\n    variants:\n      - id: a\n        weight: 10000\n")
		_, err := remoteconfig.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "experiments[0].event")
	})

	t.Run("experiment total weight exceeds 10000", func(t *testing.T) {
		data := []byte("version: 1\nkeys:\n  - name: flag\n    type: bool\n    default: false\nexperiments:\n  - id: e1\n    salt: s1\n    variants:\n      - id: a\n        weight: 6000\n      - id: b\n        weight: 5000\n")
		_, err := remoteconfig.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "experiments[0].variants")
	})

	t.Run("duplicate YAML key", func(t *testing.T) {
		data := []byte("version: 1\nserial: 1\nserial: 2\n")
		_, err := remoteconfig.Parse(data)
		loaderrtest.Expect(t, err, "", 3)
	})
}
