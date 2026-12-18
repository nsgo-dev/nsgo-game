package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

func TestIdleLocaleMatchesDeviceLanguage(t *testing.T) {
	for _, tc := range []struct {
		device, want string
	}{
		{"zh-CN", "zh-Hans"},
		{"zh-Hans", "zh-Hans"},
		{"zh-Hans-CN", "zh-Hans"},
		{"zh_Hans_SG", "zh-Hans"},
		{"zh", "zh-Hans"},
		{"zh-Hant-TW", "en"},
		{"zh-TW", "en"},
		{"en-US", "en"},
		{"ja-JP", "en"},
	} {
		if got := idleLocale(tc.device); got != tc.want {
			t.Errorf("idleLocale(%q) = %q, want %q", tc.device, got, tc.want)
		}
	}
}

func TestIdleStringTablesLoadAndInterpolate(t *testing.T) {
	if got := idleCatalog.T("zh-Hans", "overlay.away", l10n.Param("elapsed", "2m"), l10n.Param("embers", "12")); got != "离开 2m：+12 余烬。" {
		t.Fatalf("Chinese away string = %q", got)
	}
	if got := idleCatalog.T("en", "overlay.won.detail", l10n.Param("elapsed", "1h 2m"), l10n.Param("runs", 3)); got != "Lit after 1h 2m and 3 runs. The hearth keeps burning." {
		t.Fatalf("English win string = %q", got)
	}
}
