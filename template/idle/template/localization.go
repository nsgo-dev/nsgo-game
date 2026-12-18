package main

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

// The idle template starts with English and Simplified Chinese so a copied project has a complete example of device-locale selection and string-table interpolation.
var (
	//go:embed strings/en.yaml
	enStrings []byte
	//go:embed strings/zh-Hans.yaml
	zhStrings []byte
)

var idleCatalog = func() *l10n.Catalog {
	c := l10n.NewCatalog("en")
	if err := c.LoadYAML(enStrings); err != nil {
		panic(fmt.Sprintf("idle: English strings: %v", err))
	}
	if err := c.LoadYAML(zhStrings); err != nil {
		panic(fmt.Sprintf("idle: Chinese strings: %v", err))
	}
	return c
}()

// idleLocale picks the string table for a device tag. Simplified Chinese covers bare zh, the zh-Hans script with or without a region (Apple platforms report zh-Hans-CN), and the regions that write Simplified Chinese; Traditional Chinese and every other language fall back to English.
func idleLocale(device string) string {
	locale := l10n.NormalizeLocale(device)
	switch {
	case locale == "zh", locale == "zh-Hans", strings.HasPrefix(locale, "zh-Hans-"), locale == "zh-CN", locale == "zh-SG", locale == "zh-MY":
		return "zh-Hans"
	}
	return "en"
}
