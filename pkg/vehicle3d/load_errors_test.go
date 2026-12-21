package vehicle3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
)

func TestParseLoadErrors(t *testing.T) {
	t.Run("config unknown field", func(t *testing.T) {
		data := []byte("version: 1\nengineForce: 1000\nturbo: true\n")
		_, err := vehicle3d.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 3)
	})

	t.Run("config bad version", func(t *testing.T) {
		data := []byte("version: 2\n")
		_, err := vehicle3d.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("ghost bad version", func(t *testing.T) {
		data := []byte("version: 2\nrate: 60\nframes: []\n")
		_, err := vehicle3d.ParseGhost(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("track unknown field", func(t *testing.T) {
		data := []byte("version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\nweather: rain\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.Expect(t, err, "", 7)
	})

	t.Run("track bad version", func(t *testing.T) {
		data := []byte("version: 2\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("track zero laps", func(t *testing.T) {
		data := []byte("version: 1\nlaps: 0\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "laps")
	})

	t.Run("track bad halfExtents", func(t *testing.T) {
		data := []byte("version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 0, 0.5]\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "checkpoints[1].halfExtents[1]")
	})

	t.Run("track explicit zero rotation", func(t *testing.T) {
		data := []byte("version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n    rotation: [0, 0, 0, 0]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "checkpoints[0].rotation")
	})

	t.Run("track negative targetSpeed", func(t *testing.T) {
		data := []byte("version: 1\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\nracingLine:\n  - position: [0, 0, 0]\n    targetSpeed: -5\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "racingLine[0].targetSpeed")
	})

	t.Run("track fractional version", func(t *testing.T) {
		data := []byte("version: 1.5\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("track fractional laps", func(t *testing.T) {
		data := []byte("version: 1\nlaps: 2.7\ncheckpoints:\n  - center: [0, 1, 0]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "laps")
	})

	t.Run("track short center", func(t *testing.T) {
		data := []byte("version: 1\ncheckpoints:\n  - center: [0, 1]\n    halfExtents: [5, 2, 0.5]\n  - center: [0, 1, -20]\n    halfExtents: [5, 2, 0.5]\n")
		_, err := vehicle3d.ParseTrack(data)
		loaderrtest.ExpectField(t, err, "", data, "checkpoints[0].center")
	})
}
