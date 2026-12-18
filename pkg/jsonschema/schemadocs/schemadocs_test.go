package schemadocs_test

import (
	"maps"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs"
)

// TestDocsMatchSources checks that the embedded doc comments are the ones sourcedocs reads from each package's sources, so a stale docs.json fails here as well as in gameschema -check.
func TestDocsMatchSources(t *testing.T) {
	pkgs := schemadocs.Packages()
	if len(pkgs) == 0 {
		t.Fatal("no packages")
	}
	for _, pkg := range pkgs {
		want, err := sourcedocs.PackageDocs(filepath.Join("..", "..", filepath.FromSlash(pkg)))
		if err != nil {
			t.Fatal(err)
		}
		if got := schemadocs.Docs(pkg); !maps.Equal(got, want) {
			t.Errorf("Docs(%q) differs from the package sources; run go run ./tools/gameschema", pkg)
		}
	}
}

// TestDocsReturnsNewMaps checks that a caller changing a returned map does not change the next call's, and that a package without a published schema has none.
func TestDocsReturnsNewMaps(t *testing.T) {
	first := schemadocs.Docs("cutscene")
	if first["Cutscene"] == "" || first["Clip.Action"] == "" {
		t.Fatalf("Docs(cutscene) lacks Cutscene or Clip.Action: %d entries", len(first))
	}
	first["Cutscene"] = "changed"
	if schemadocs.Docs("cutscene")["Cutscene"] == "changed" {
		t.Fatal("Docs returned a shared map")
	}
	if got := schemadocs.Docs("no/such/package"); got != nil {
		t.Fatalf("Docs of an unknown package = %d entries, want nil", len(got))
	}
}
