package input

import (
	"maps"
	"slices"
)

// PromptToken exposes promptToken, the glyph-set token PromptForBindings looks up for a binding.
var PromptToken = promptToken

// DefaultPromptIcons returns every icon DefaultPromptTable names, sorted and without duplicates.
func DefaultPromptIcons() []string {
	icons := make(map[string]struct{})
	for _, byDevice := range DefaultPromptTable().defaults {
		for _, p := range byDevice {
			if p.Icon != "" {
				icons[p.Icon] = struct{}{}
			}
		}
	}
	return slices.Sorted(maps.Keys(icons))
}
