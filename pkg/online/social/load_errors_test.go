package social_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

func TestParseConfigLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: true\n")
		_, err := social.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("negative maxFriends", func(t *testing.T) {
		data := []byte("version: 1\nmaxFriends: -5\n")
		_, err := social.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "maxFriends")
	})

	t.Run("invalid rate limit window", func(t *testing.T) {
		data := []byte("version: 1\ninviteRateLimit:\n  limit: 10\n  window: 500ms\n")
		_, err := social.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "inviteRateLimit.window")
	})
}
