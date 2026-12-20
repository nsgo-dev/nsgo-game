package inbox_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
)

func TestNewsLoadErrors(t *testing.T) {
	t.Run("bad version", func(t *testing.T) {
		data := []byte("version: 2\nposts: []\n")
		_, err := inbox.ParseNews(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nunknownField: true\n")
		_, err := inbox.ParseNews(data)
		loaderrtest.Expect(t, err, "", 2)
	})
	t.Run("bad minAppVersion", func(t *testing.T) {
		data := []byte(`version: 1
posts:
  - id: p1
    titleKey: t
    bodyKey: b
    audience:
      minAppVersion: not-a-version
`)
		_, err := inbox.ParseNews(data)
		loaderrtest.ExpectField(t, err, "", data, "posts[0].audience.minAppVersion")
	})
	t.Run("empty prerelease identifier in minAppVersion", func(t *testing.T) {
		data := []byte(`version: 1
posts:
  - id: p1
    titleKey: t
    bodyKey: b
    audience:
      minAppVersion: 1.0.0-rc..1
`)
		_, err := inbox.ParseNews(data)
		loaderrtest.ExpectField(t, err, "", data, "posts[0].audience.minAppVersion")
	})
	t.Run("end before start", func(t *testing.T) {
		data := []byte(`version: 1
posts:
  - id: p1
    titleKey: t
    bodyKey: b
    start: 2026-12-10T00:00:00Z
    end: 2026-12-01T00:00:00Z
`)
		_, err := inbox.ParseNews(data)
		loaderrtest.ExpectField(t, err, "", data, "posts[0].end")
	})
}

func TestCodesLoadErrors(t *testing.T) {
	t.Run("bad version", func(t *testing.T) {
		data := []byte("version: 9\ncampaigns: []\n")
		_, err := inbox.ParseCodes(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: 123\n")
		_, err := inbox.ParseCodes(data)
		loaderrtest.Expect(t, err, "", 2)
	})
	t.Run("bad kind", func(t *testing.T) {
		data := []byte(`version: 1
campaigns:
  - id: c1
    kind: mystery
    currencies:
      - id: coins
        amount: 10
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
`)
		_, err := inbox.ParseCodes(data)
		loaderrtest.ExpectField(t, err, "", data, "campaigns[0].kind")
	})
	t.Run("unique with code", func(t *testing.T) {
		data := []byte(`version: 1
campaigns:
  - id: c1
    kind: unique
    code: BADCODE
    currencies:
      - id: coins
        amount: 10
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
`)
		_, err := inbox.ParseCodes(data)
		loaderrtest.ExpectField(t, err, "", data, "campaigns[0].code")
	})
}
