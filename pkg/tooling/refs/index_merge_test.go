package refs_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

const mergeUIDA = "abcdefghjkmnp"
const mergeUIDB = "bcdefghjkmnpq"

func TestMergeIndexJoinsIndependentAddsAndEdits(t *testing.T) {
	base := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "a.scene.yaml", UID: mergeUIDA}}}
	ours := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "a.scene.yaml", UID: mergeUIDA}, {Path: "b.yaml", SHA256: strings.Repeat("1", 64)}}}
	theirs := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "a.scene.yaml", UID: mergeUIDA}, {Path: "c.yaml", SHA256: strings.Repeat("2", 64)}}}
	got, conflicts, err := refs.MergeIndex(base, ours, theirs)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("MergeIndex = %#v, %v, %v", got, conflicts, err)
	}
	if len(got.Files) != 3 || got.Files[1].Path != "b.yaml" || got.Files[2].Path != "c.yaml" {
		t.Fatalf("merged files = %#v, want sorted union", got.Files)
	}
}

func TestMergeIndexReportsSamePathConflictAndKeepsOurs(t *testing.T) {
	base := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "a.yaml", SHA256: strings.Repeat("0", 64)}}}
	ours := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "a.yaml", SHA256: strings.Repeat("1", 64)}}}
	theirs := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "a.yaml", SHA256: strings.Repeat("2", 64)}}}
	got, conflicts, err := refs.MergeIndex(base, ours, theirs)
	if err != nil || len(conflicts) != 1 || conflicts[0].Path != "a.yaml" {
		t.Fatalf("MergeIndex = %#v, %v, %v", got, conflicts, err)
	}
	if got.Files[0].SHA256 != strings.Repeat("1", 64) {
		t.Fatalf("conflicted value = %#v, want ours", got.Files[0])
	}
}

func TestMergeIndexRejectsInvalidInput(t *testing.T) {
	_, _, err := refs.MergeIndex(&refs.Index{Version: 1}, &refs.Index{Version: 2}, &refs.Index{Version: 1})
	if err == nil || !strings.Contains(err.Error(), "unsupported index version") {
		t.Fatalf("error = %v, want unsupported index version", err)
	}
}

func TestMergeIndexReportsOneUIDMovedToTwoPaths(t *testing.T) {
	base := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "a.scene.yaml", UID: mergeUIDA}}}
	ours := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "levels/a.scene.yaml", UID: mergeUIDA}}}
	theirs := &refs.Index{Version: 1, Files: []refs.IndexEntry{{Path: "maps/a.scene.yaml", UID: mergeUIDA}, {Path: "z.scene.yaml", UID: mergeUIDB}}}
	got, conflicts, err := refs.MergeIndex(base, ours, theirs)
	if err != nil {
		t.Fatalf("MergeIndex error = %v, want the duplicate uid reported as a conflict", err)
	}
	if len(conflicts) != 1 || conflicts[0].Path != "maps/a.scene.yaml" {
		t.Fatalf("conflicts = %#v, want maps/a.scene.yaml", conflicts)
	}
	if len(got.Files) != 2 || got.Files[0].Path != "levels/a.scene.yaml" || got.Files[1].Path != "z.scene.yaml" {
		t.Fatalf("merged files = %#v, want ours' path for the moved uid and theirs' independent add", got.Files)
	}
	again, againConflicts, err := refs.MergeIndex(base, ours, theirs)
	if err != nil || len(again.Files) != len(got.Files) || len(againConflicts) != len(conflicts) || againConflicts[0] != conflicts[0] {
		t.Fatalf("second merge = %#v, %#v, %v, want the same result", again, againConflicts, err)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestResolveIndexMergeNeighboursAndTreeResolution(t *testing.T) {
	mustEncode := func(ix *refs.Index) []byte {
		t.Helper()
		b, err := refs.EncodeIndex(ix)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("neighbouring_adds_union_cleanly", func(t *testing.T) {
		base := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
			{Path: "scenes/z.scene.yaml", UID: mergeUIDB},
		}})
		ours := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
			{Path: "scenes/b.scene.yaml", UID: "cdefghjkmnpqr"},
			{Path: "scenes/z.scene.yaml", UID: mergeUIDB},
		}})
		theirs := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
			{Path: "scenes/c.scene.yaml", UID: "defghjkmnpqrs"},
			{Path: "scenes/z.scene.yaml", UID: mergeUIDB},
		}})

		got := refs.ResolveIndexMerge(base, ours, theirs, nil)
		if err := got.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if len(got.Files) != 4 || got.Files[1].Path != "scenes/b.scene.yaml" || got.Files[2].Path != "scenes/c.scene.yaml" {
			t.Fatalf("merged files = %#v, want sorted union of a, b, c, z", got.Files)
		}
	})

	t.Run("same_path_conflict_picks_entry_matching_merged_tree", func(t *testing.T) {
		theirsBody := "png-theirs"
		theirsSHA := sha256Hex(theirsBody)
		base := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "art/hero.png", SHA256: sha256Hex("png-base")},
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
		}})
		ours := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "art/hero.png", SHA256: sha256Hex("png-ours")},
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
		}})
		theirs := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "art/hero.png", SHA256: theirsSHA},
			{Path: "scenes/a.scene.yaml", UID: mergeUIDB},
		}})
		tree := fstest.MapFS{
			"art/hero.png":        &fstest.MapFile{Data: []byte(theirsBody)},
			"scenes/a.scene.yaml": &fstest.MapFile{Data: []byte("version: 2\nuid: " + mergeUIDB + "\n")},
		}

		got := refs.ResolveIndexMerge(base, ours, theirs, tree)
		if err := got.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if e, ok := got.Lookup("art/hero.png"); !ok || e.SHA256 != theirsSHA {
			t.Errorf("art/hero.png = %+v (ok=%v), want sha %s", e, ok, theirsSHA)
		}
		if e, ok := got.Lookup("scenes/a.scene.yaml"); !ok || e.UID != mergeUIDB {
			t.Errorf("scenes/a.scene.yaml = %+v (ok=%v), want uid %s", e, ok, mergeUIDB)
		}
	})

	t.Run("duplicate_uid_prefers_path_present_in_tree", func(t *testing.T) {
		base := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
		}})
		ours := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "levels/a.scene.yaml", UID: mergeUIDA},
		}})
		theirs := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "maps/a.scene.yaml", UID: mergeUIDA},
		}})
		tree := fstest.MapFS{
			"maps/a.scene.yaml": &fstest.MapFile{Data: []byte("version: 2\nuid: " + mergeUIDA + "\n")},
		}
		got := refs.ResolveIndexMerge(base, ours, theirs, tree)
		if err := got.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if len(got.Files) != 1 || got.Files[0].Path != "maps/a.scene.yaml" {
			t.Fatalf("merged files = %#v, want maps/a.scene.yaml", got.Files)
		}
	})

	t.Run("unparsable_inputs_never_fail", func(t *testing.T) {
		conflicted := []byte("<<<<<<< HEAD\nversion: 1\n=======\nversion: 1\n>>>>>>> main\n")
		theirs := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
		}})
		got := refs.ResolveIndexMerge(conflicted, conflicted, theirs, nil)
		if err := got.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if len(got.Files) != 1 || got.Files[0].Path != "scenes/a.scene.yaml" {
			t.Fatalf("merged files = %#v, want theirs entry", got.Files)
		}
	})

	t.Run("unparsable_one_side_does_not_delete_unchanged_base_entries", func(t *testing.T) {
		conflicted := []byte("<<<<<<< HEAD\nversion: 1\n=======\nversion: 1\n>>>>>>> main\n")
		base := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
		}})
		ours := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
			{Path: "scenes/b.scene.yaml", UID: mergeUIDB},
		}})
		got := refs.ResolveIndexMerge(base, ours, conflicted, nil)
		if err := got.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if len(got.Files) != 2 || got.Files[0].Path != "scenes/a.scene.yaml" || got.Files[1].Path != "scenes/b.scene.yaml" {
			t.Fatalf("merged files = %#v, want both a and b preserved when theirs is conflicted", got.Files)
		}

		// Symmetrically, conflicted ours must not delete unchanged base entries present in theirs.
		gotSym := refs.ResolveIndexMerge(base, conflicted, ours, nil)
		if err := gotSym.Validate(); err != nil {
			t.Fatalf("Validate symmetric: %v", err)
		}
		if len(gotSym.Files) != 2 || gotSym.Files[0].Path != "scenes/a.scene.yaml" || gotSym.Files[1].Path != "scenes/b.scene.yaml" {
			t.Fatalf("merged files symmetric = %#v, want both a and b preserved when ours is conflicted", gotSym.Files)
		}
	})

	t.Run("path_traversal_in_index_input_is_rejected_safely", func(t *testing.T) {
		malicious := []byte("version: 1\nfiles:\n  - path: ../escape.yaml\n    sha256: " + sha256Hex("x") + "\n")
		ours := mustEncode(&refs.Index{Version: 1, Files: []refs.IndexEntry{
			{Path: "scenes/a.scene.yaml", UID: mergeUIDA},
		}})
		got := refs.ResolveIndexMerge(nil, ours, malicious, fstest.MapFS{})
		if err := got.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if len(got.Files) != 1 || got.Files[0].Path != "scenes/a.scene.yaml" {
			t.Fatalf("merged files = %#v, want traversal input ignored", got.Files)
		}
	})
}

func TestPlanIndexRebuildRecoversConflictedIndex(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"game.yaml":              "version: 1\nname: Cave\nid: dev.example.cave\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"scenes/cave.scene.yaml": "version: 2\nuid: " + mergeUIDA + "\nlayers:\n  - name: main\n    objects: []\n",
		"game.index.yaml":        "<<<<<<< HEAD\nversion: 1\nfiles:\n  - path: scenes/a.scene.yaml\n    uid: " + mergeUIDA + "\n=======\nversion: 1\nfiles:\n  - path: scenes/b.scene.yaml\n    uid: " + mergeUIDB + "\n>>>>>>> main\n",
	}
	for rel, body := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Without Rebuild, PlanIndex refuses the conflicted index.
	if _, err := refs.PlanIndex(os.DirFS(dir), refs.IndexOptions{}); err == nil {
		t.Fatal("PlanIndex without Rebuild unexpectedly succeeded on conflicted game.index.yaml")
	}

	// With Rebuild, PlanIndex treats the conflicted index as absent and rebuilds it cleanly.
	plan, err := refs.PlanIndex(os.DirFS(dir), refs.IndexOptions{Rebuild: true})
	if err != nil {
		t.Fatalf("PlanIndex(Rebuild: true): %v", err)
	}
	if err := plan.Apply(dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, refs.IndexFileName))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := refs.ParseIndex(raw)
	if err != nil {
		t.Fatalf("ParseIndex after rebuild: %v\n%s", err, raw)
	}
	if e, ok := ix.Lookup("scenes/cave.scene.yaml"); !ok || e.UID != mergeUIDA {
		t.Fatalf("rebuilt index = %#v, want scenes/cave.scene.yaml -> %s", ix, mergeUIDA)
	}

	// A follow-up normal PlanIndex is now a no-op.
	plan2, err := refs.PlanIndex(os.DirFS(dir), refs.IndexOptions{})
	if err != nil {
		t.Fatalf("follow-up PlanIndex: %v", err)
	}
	if !plan2.Empty() {
		t.Fatalf("follow-up PlanIndex not empty: %+v", plan2.Writes)
	}
}
