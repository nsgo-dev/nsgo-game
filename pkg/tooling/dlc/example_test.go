package dlc_test

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/dlc"
)

// Build packs the files a definition includes into a deterministic ZIP, signs its manifest entry and lets Verify check the archive before a game mounts it.
func ExampleBuild() {
	root, err := os.MkdirTemp("", "dlc-root")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(root)
	if err := os.MkdirAll(filepath.Join(root, "levels"), 0o755); err != nil {
		fmt.Println(err)
		return
	}
	if err := os.WriteFile(filepath.Join(root, "levels", "map.txt"), []byte("map"), 0o644); err != nil {
		fmt.Println(err)
		return
	}
	out, err := os.MkdirTemp("", "dlc-packs")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(out)

	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	definition := &dlc.Definition{Version: 1, ID: "forest", PackVersion: "1.2.0", Include: []string{"levels/**"}}
	result, err := dlc.Build(definition, dlc.BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    "https://cdn.example.com/packs",
		PrivateKey: private,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(filepath.Base(result.PackPath), dlc.Verify(result.ManifestPath, private.Public().(ed25519.PublicKey)))
	// Output: forest-1.2.0.zip <nil>
}
