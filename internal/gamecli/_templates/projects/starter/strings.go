package main

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

var starterLocales = []string{"en", "zh-Hans"}

func loadStarterCatalog() *l10n.Catalog {
	catalog := l10n.NewCatalog("en")
	for _, locale := range starterLocales {
		data, err := starterStrings.ReadFile("strings/" + locale + ".yaml")
		if err != nil {
			panic(fmt.Sprintf("starter strings %s: %v", locale, err))
		}
		if err := catalog.LoadYAML(data); err != nil {
			panic(fmt.Sprintf("starter strings %s: %v", locale, err))
		}
	}
	return catalog
}

func starterLocale(device string) string {
	want, _, _ := strings.Cut(l10n.NormalizeLocale(device), "-")
	for _, locale := range starterLocales {
		primary, _, _ := strings.Cut(locale, "-")
		if primary == want {
			return locale
		}
	}
	return starterLocales[0]
}
