// Package templateart holds the art-directed covers that game editor's Start Screen shows on the built-in templates' cards.
package templateart

import "embed"

// covers are 640x360 WebP images at quality 60, which keeps them small enough for the root module zip's budget on non-Go files; see .agents/notes/implemented/architecture/2026-12-27-launcher-in-its-own-repository.md.
//
//go:embed covers/*.webp
var covers embed.FS

// Cover returns the 16:9 WebP cover of the built-in template called name, such as "starter", and false when it has none.
func Cover(name string) ([]byte, bool) {
	data, err := covers.ReadFile("covers/" + name + ".webp")
	return data, err == nil
}
