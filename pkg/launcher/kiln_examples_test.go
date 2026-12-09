package launcher

import (
	"bytes"
	"os"
	"testing"
)

func TestKilnBuiltInExamplesAssetsAndLoading(t *testing.T) {
	examples := DefaultKilnExamples()
	if len(examples) != 4 {
		t.Fatalf("expected 4 built-in Kiln examples, got %d", len(examples))
	}

	l := New(Options{
		ConfigPath:   t.TempDir() + "/launcher.yaml",
		SeedDefaults: false,
	})
	defer l.Close()
	if l.Kiln().HasScene {
		t.Fatalf("expected real-mode Kiln workspace to start at example gallery (HasScene=false)")
	}

	for _, ex := range examples {
		img, ok := kilnExampleImage(ex.ID)
		if !ok || len(img) == 0 {
			t.Fatalf("example %q missing embedded preview image", ex.ID)
		}
		if !bytes.HasPrefix(img, []byte{0xFF, 0xD8, 0xFF}) {
			t.Fatalf("example %q preview image is not valid JPEG", ex.ID)
		}

		if err := l.OpenKilnExample(ex.ID); err != nil {
			t.Fatalf("OpenKilnExample(%q) failed: %v", ex.ID, err)
		}
		ks := l.Kiln()
		if !ks.HasScene {
			t.Fatalf("example %q did not load into Kiln workspace", ex.ID)
		}
		if ks.ExampleID != ex.ID {
			t.Fatalf("expected ExampleID=%q, got %q", ex.ID, ks.ExampleID)
		}
		if len(ks.Nodes) == 0 {
			t.Fatalf("example %q parsed 0 nodes", ex.ID)
		}
		if len(ks.Materials) == 0 {
			t.Fatalf("example %q parsed 0 materials", ex.ID)
		}
		if len(ks.CheckIssues) != 0 {
			t.Fatalf("example %q has unexpected check issues: %v", ex.ID, ks.CheckIssues)
		}
		if _, err := os.Stat(expandHome(ks.ScenePath)); err != nil {
			t.Fatalf("materialized scene file %q missing on disk: %v", ks.ScenePath, err)
		}
	}

	l.CloseKilnScene()
	after := l.Kiln()
	if after.HasScene || after.ExampleID != "" || after.ScenePath != "" {
		t.Fatalf("CloseKilnScene did not clear active scene: %+v", after)
	}
}
