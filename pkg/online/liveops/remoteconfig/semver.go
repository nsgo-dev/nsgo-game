package remoteconfig

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/internal/semver"
)

// ValidVersion reports whether s is a valid Semantic Version 2.0.0 string (with an optional leading "v", such as "1.2.3" or "v1.2.3-rc.1+build.4").
func ValidVersion(s string) bool {
	_, err := semver.Parse(s)
	return err == nil
}

// CompareVersion compares two Semantic Version 2.0.0 strings and returns -1 if a < b, 0 if a == b, or +1 if a > b. Build metadata (+...) is ignored per SemVer 2.0.0. Returns an error if either string is not a valid semver.
func CompareVersion(a, b string) (int, error) {
	va, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}

func parseVersion(raw string) (semver.Version, error) {
	v, err := semver.Parse(raw)
	if err != nil {
		return semver.Version{}, fmt.Errorf("remoteconfig: invalid version %q: %w", raw, err)
	}
	return v, nil
}
