package liveops_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
)

func TestParseRemindersLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: true\n")
		_, err := liveops.ParseReminders(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\n")
		_, err := liveops.ParseReminders(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
}

func TestParseAdsLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    unitId: u\n    color: red\n")
		_, err := liveops.ParseAds(data)
		loaderrtest.Expect(t, err, "", 6)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\n")
		_, err := liveops.ParseAds(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("invalid interval", func(t *testing.T) {
		data := []byte("version: 1\ninterstitialInterval: soon\n")
		_, err := liveops.ParseAds(data)
		loaderrtest.ExpectField(t, err, "", data, "interstitialInterval")
	})

	t.Run("unknown kind", func(t *testing.T) {
		data := []byte("version: 1\nplacements:\n  - name: revive\n    kind: popup\n    unitId: u\n")
		_, err := liveops.ParseAds(data)
		loaderrtest.ExpectField(t, err, "", data, "placements[0].kind")
	})

	t.Run("duplicate placement", func(t *testing.T) {
		data := []byte("version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    unitId: a\n  - name: revive\n    kind: rewarded\n    unitId: b\n")
		_, err := liveops.ParseAds(data)
		loaderrtest.ExpectField(t, err, "", data, "placements[1].name")
	})
}
