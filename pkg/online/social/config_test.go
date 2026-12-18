package social_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

func TestConfigParseValidateAndRoundTrip(t *testing.T) {
	raw := []byte("version: 1\naudience: social\nmaxFriends: 250\nmaxPendingInvites: 40\ninviteRateLimit:\n  limit: 15\n  window: 10m\nallowedOrigins:\n  - https://play.example.com\n")
	cfg, err := social.ParseConfig(raw)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.EffectiveMaxFriends() != 250 || cfg.EffectiveMaxPendingInvites() != 40 || cfg.TokenAudience() != "social" {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if cfg.InviteRateLimit.Limit != 15 || time.Duration(cfg.InviteRateLimit.Window) != 10*time.Minute {
		t.Fatalf("unexpected rate limit: %+v", cfg.InviteRateLimit)
	}
	out, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Equal(out, raw) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, raw)
	}

	// Minimal config defaults.
	minimal, err := social.ParseConfig([]byte("version: 1\n"))
	if err != nil {
		t.Fatalf("minimal ParseConfig: %v", err)
	}
	if minimal.EffectiveMaxFriends() != social.DefaultMaxFriends || minimal.EffectiveMaxPendingInvites() != social.DefaultMaxPendingInvites || minimal.TokenAudience() != social.DefaultAudience {
		t.Fatalf("unexpected defaults: %+v", minimal)
	}
	if lo, hi := minimal.GroupNameLengths(); minimal.EffectiveMaxGroupsPerAccount() != social.DefaultMaxGroupsPerAccount || minimal.EffectiveDefaultMaxMembers() != social.DefaultGroupMaxMembers || lo != social.DefaultGroupNameMinLength || hi != social.DefaultGroupNameMaxLength {
		t.Fatalf("unexpected group defaults: %+v", minimal)
	}
	groups, err := social.ParseConfig([]byte("version: 1\nmaxGroupsPerAccount: 3\ndefaultMaxMembers: 20\ngroupNameMinLength: 2\ngroupNameMaxLength: 12\n"))
	if err != nil {
		t.Fatal(err)
	}
	if lo, hi := groups.GroupNameLengths(); groups.EffectiveMaxGroupsPerAccount() != 3 || groups.EffectiveDefaultMaxMembers() != 20 || lo != 2 || hi != 12 {
		t.Fatalf("unexpected group limits: %+v", groups)
	}
}

func TestConfigRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"empty", ""},
		{"wrong version", "version: 2\n"},
		{"unknown field", "version: 1\nunknown: 1\n"},
		{"duplicate key", "version: 1\nmaxFriends: 10\nmaxFriends: 20\n"},
		{"trailing doc", "version: 1\n---\nversion: 1\n"},
		{"reserved accounts audience", "version: 1\naudience: accounts\n"},
		{"reserved admin audience", "version: 1\naudience: admin\n"},
		{"negative maxFriends", "version: 1\nmaxFriends: -1\n"},
		{"negative maxPendingInvites", "version: 1\nmaxPendingInvites: -1\n"},
		{"rate limit missing window", "version: 1\ninviteRateLimit:\n  limit: 10\n"},
		{"rate limit missing limit", "version: 1\ninviteRateLimit:\n  window: 1m\n"},
		{"rate limit sub-second window", "version: 1\ninviteRateLimit:\n  limit: 10\n  window: 500ms\n"},
		{"rate limit huge window", "version: 1\ninviteRateLimit:\n  limit: 10\n  window: 48h\n"},
		{"rate limit bad duration type", "version: 1\ninviteRateLimit:\n  limit: 10\n  window: 60\n"},
		{"negative maxGroupsPerAccount", "version: 1\nmaxGroupsPerAccount: -1\n"},
		{"negative defaultMaxMembers", "version: 1\ndefaultMaxMembers: -1\n"},
		{"negative groupNameMinLength", "version: 1\ngroupNameMinLength: -1\n"},
		{"groupNameMaxLength above the ceiling", "version: 1\ngroupNameMaxLength: 65\n"},
		{"groupNameMinLength above groupNameMaxLength", "version: 1\ngroupNameMinLength: 10\ngroupNameMaxLength: 5\n"},
		{"groupNameMinLength above the default maximum", "version: 1\ngroupNameMinLength: 40\n"},
		{"invalid origin", "version: 1\nallowedOrigins:\n  - https://play.example.com/path\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := social.ParseConfig([]byte(tc.yaml)); err == nil {
				t.Fatalf("ParseConfig(%s) succeeded, want error", tc.name)
			}
		})
	}
}
