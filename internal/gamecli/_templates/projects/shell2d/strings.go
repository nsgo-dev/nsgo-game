package main

import (
	"embed"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

//go:embed strings/*.yaml
var stringFiles embed.FS

// locales are the languages the app's string tables hold, English first as the fallback, with each one's name in itself for the Language tab.
var locales = []struct{ tag, name string }{
	{"en", "English"},
	{"zh", "简体中文"},
}

// catalog is every page's and the game's text, from strings/<locale>.yaml.
var catalog = func() *l10n.Catalog {
	c := l10n.NewCatalog("en")
	for _, loc := range locales {
		name := "strings/" + loc.tag + ".yaml"
		data, err := stringFiles.ReadFile(name)
		if err != nil {
			panic(err)
		}
		if err := c.LoadYAML(data); err != nil {
			panic(fmt.Errorf("%s: %w", name, err))
		}
	}
	return c
}()

// formatPlayTime writes d as minutes and seconds, or hours and minutes from an hour on.
func formatPlayTime(d time.Duration) string {
	d = d.Round(time.Second)
	h, m, s := int(d/time.Hour), int(d%time.Hour/time.Minute), int(d%time.Minute/time.Second)
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}
