package gamecli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// Test2DTemplatesOpenMainSceneInEditor checks that every scene-backed 2D template created by game new opens in the editor on its main scene with zero build errors, selectable objects, resolved tilemaps where used, and a clean assetcheck report.
func Test2DTemplatesOpenMainSceneInEditor(t *testing.T) {
	cases := []struct {
		template   string
		scenePath  string
		wantObject string
		hasTilemap bool
	}{
		{template: "platformer2d", scenePath: "scenes/level1.scene.yaml", wantObject: "player_spawn", hasTilemap: true},
		{template: "rpg2d", scenePath: "scenes/town.scene.yaml", wantObject: "mira", hasTilemap: true},
		{template: "metroidvania2d", scenePath: "scenes/hollow.scene.yaml", wantObject: "player_spawn", hasTilemap: true},
		{template: "towerdefense2d", scenePath: "scenes/level1.scene.yaml", wantObject: "spawn", hasTilemap: true},
		{template: "rts2d", scenePath: "scenes/skirmish.scene.yaml", wantObject: "player_hq", hasTilemap: true},
		{template: "shmup2d", scenePath: "scenes/stage1.scene.yaml", wantObject: "player_ship", hasTilemap: false},
		{template: "roguelike2d", scenePath: "scenes/vault.scene.yaml", wantObject: "vault_warden", hasTilemap: true},
		{template: "farm2d", scenePath: "scenes/farm.scene.yaml", wantObject: "player_start", hasTilemap: true},
	}

	stubGo(t, nil)
	for _, tc := range cases {
		t.Run(tc.template, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), tc.template)
			a, _, stderr := newTestApp(t)
			if code := run([]string{"new", "-template", tc.template, "-module", "example.com/" + tc.template, dir}, a); code != 0 {
				t.Fatalf("game new -template %s exited %d: %s", tc.template, code, stderr)
			}

			report, err := assetcheck.Check(os.DirFS(dir))
			if err != nil {
				t.Fatalf("assetcheck.Check: %v", err)
			}
			if report.Scenes == 0 {
				t.Fatalf("assetcheck checked 0 scenes for %s", tc.template)
			}
			if tc.hasTilemap && report.Tilesets == 0 {
				t.Fatalf("assetcheck checked 0 tilesets for %s", tc.template)
			}
			for _, p := range report.Problems {
				t.Errorf("assetcheck problem: %v", p)
			}

			ed, err := editor.New(nil, sceneformat.AtlasMap{})
			if err != nil {
				t.Fatalf("editor.New: %v", err)
			}
			ed.ProjectAssets = true
			if err := ed.OpenProject(dir); err != nil {
				t.Fatalf("OpenProject(%s): %v", tc.template, err)
			}
			if ed.ScenePath != tc.scenePath {
				t.Fatalf("ScenePath = %q, want %q", ed.ScenePath, tc.scenePath)
			}
			if ed.BuildErr != nil {
				t.Fatalf("BuildErr = %v, want nil", ed.BuildErr)
			}
			if ed.Doc == nil {
				t.Fatal("editor Doc is nil")
			}

			hasTilemap := false
			foundObj := false
			for _, l := range ed.Doc.Layers {
				if l.Tilemap != nil {
					hasTilemap = true
				}
				for _, o := range l.Objects {
					if o.ID == tc.wantObject {
						foundObj = true
					}
				}
			}
			if hasTilemap != tc.hasTilemap {
				t.Fatalf("hasTilemap = %v, want %v", hasTilemap, tc.hasTilemap)
			}
			if !foundObj {
				t.Fatalf("main scene %s missing expected object %q", tc.scenePath, tc.wantObject)
			}
			if !ed.SelectObject(tc.wantObject) {
				t.Fatalf("editor failed to select %q in %s", tc.wantObject, tc.scenePath)
			}
		})
	}
}
