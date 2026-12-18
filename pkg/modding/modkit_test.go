package modding_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
)

func TestWriteModKitIsDeterministic(t *testing.T) {
	dir := t.TempDir()
	if err := modding.WriteModKit(dir); err != nil {
		t.Fatal(err)
	}
	first := make(map[string][]byte)
	for _, name := range []string{"game.d.ts", "mod.yaml", "mod.tsx", "README.md"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		first[name] = data
	}
	if err := modding.WriteModKit(dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range first {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s changed on second WriteModKit", name)
		}
	}
	manifest, err := modding.ParseManifest(first["mod.yaml"])
	if err != nil || manifest.Entry != "mod.tsx" {
		t.Fatalf("starter manifest = %+v, err %v", manifest, err)
	}
}
