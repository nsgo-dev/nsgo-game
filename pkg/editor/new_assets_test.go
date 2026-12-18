package editor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestProjectAssetPathStaysInsideProject(t *testing.T) {
	project := filepath.Join(t.TempDir(), "game.yaml")
	if _, err := projectAssetPath(project, "../outside.skel.yaml"); err == nil {
		t.Fatal("path traversal was accepted")
	}
	path, err := projectAssetPath(project, "assets/new.skel.yaml")
	if err != nil || filepath.Base(path) != "new.skel.yaml" {
		t.Fatalf("path = %q, err = %v", path, err)
	}
}

func TestProjectAssetCreationRejectsTraversalBeforeOpeningAsset(t *testing.T) {
	project := filepath.Join(t.TempDir(), "game.yaml")

	rig := &Editor{History: NewHistory(), ProjectPath: project}
	if err := rig.NewRigProjectFile("../outside.skel.yaml", "outside", ""); err == nil {
		t.Fatal("rig traversal was accepted")
	}
	if rig.RigOpen() {
		t.Fatal("rig traversal opened an asset")
	}

	grid := &Editor{History: NewHistory(), ProjectPath: project}
	if err := grid.NewGridMapProjectFile("../outside.gridmap.yaml", "", math3d.Vec3{X: 1, Y: 1, Z: 1}); err == nil {
		t.Fatal("grid map traversal was accepted")
	}
	if grid.GridMap() != nil {
		t.Fatal("grid map traversal opened an asset")
	}
}

func TestProjectAssetCreationWritesLoadableFilesInNewFolders(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "game.yaml")

	rig := &Editor{History: NewHistory(), ProjectPath: project}
	if err := rig.NewRigProjectFile("characters/hero/hero.skel.yaml", "hero", ""); err != nil {
		t.Fatalf("NewRigProjectFile: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "characters", "hero", "hero.skel.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skeletal.Load(data); err != nil {
		t.Fatalf("skeletal.Load: %v", err)
	}

	grid := &Editor{History: NewHistory(), ProjectPath: project}
	if err := grid.NewGridMapProjectFile("levels/maps/floor.gridmap.yaml", "", math3d.Vec3{X: 1, Y: 1, Z: 1}); err != nil {
		t.Fatalf("NewGridMapProjectFile: %v", err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "levels", "maps", "floor.gridmap.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := world3d.ParseGridMap(data); err != nil {
		t.Fatalf("world3d.ParseGridMap: %v", err)
	}
	if got := grid.GridMapPath(); got != "levels/maps/floor.gridmap.yaml" {
		t.Errorf("GridMapPath = %q", got)
	}
}

func TestProjectAssetCreationRefusesToOverwriteAFile(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "game.yaml")
	for _, name := range []string{"hero.skel.yaml", "floor.gridmap.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rig := &Editor{History: NewHistory(), ProjectPath: project}
	if err := rig.NewRigProjectFile("hero.skel.yaml", "hero", ""); err == nil {
		t.Fatal("a new rig overwrote an existing file")
	}
	if rig.RigOpen() {
		t.Fatal("a refused rig was opened")
	}
	grid := &Editor{History: NewHistory(), ProjectPath: project}
	if err := grid.NewGridMapProjectFile("floor.gridmap.yaml", "", math3d.Vec3{X: 1, Y: 1, Z: 1}); err == nil {
		t.Fatal("a new grid map overwrote an existing file")
	}
	if grid.GridMap() != nil {
		t.Fatal("a refused grid map was opened")
	}
	for _, name := range []string{"hero.skel.yaml", "floor.gridmap.yaml"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "keep\n" {
			t.Fatalf("%s = %q, %v; want it untouched", name, data, err)
		}
	}
}
