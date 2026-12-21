package modding_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modsurface"
	"github.com/nsgo-dev/nsgo/core"
)

func init() {
	modding.RegisterModule(modding.ModModule{
		Name:       "dungeon/inventory",
		Capability: "inventory.read",
		Doc:        "Inventory queries.",
		Funcs: map[string]any{
			"countItem": func(_ *core.Scope, item string) int { return len(item) },
		},
	})
}

func testGameSurface() modding.Surface {
	return modding.Surface{
		Version:      modding.SurfaceVersion,
		Game:         "Dungeon Sample",
		GameID:       "com.example.dungeon",
		GameVersion:  "0.2.0",
		Capabilities: modding.CapReadState | modding.CapWriteState | modding.CapSpawnEntity | modding.CapEmitEvent | modding.CapUI | modding.CapAudio,
		HostCapabilities: []modding.HostCapability{
			{Name: "inventory.read", Doc: "Read player inventory counts."},
		},
		Events: []modding.EventSpec{
			{
				Name: "boss_defeated",
				Doc:  "Fired when a boss dies.",
				Payload: []modding.FieldSpec{
					{Name: "name", Type: "string"},
					{Name: "bonus", Type: "number", Optional: true},
				},
			},
		},
		Prefabs: []modding.PrefabSpec{
			{
				Name: "slime",
				Doc:  "Bouncing slime enemy.",
				Props: []modding.FieldSpec{
					{Name: "hp", Type: "number", Optional: true},
				},
			},
		},
		State: []modding.StateKeySpec{
			{Key: "score", Type: "number", Writable: true, Default: 0, Doc: "Current score."},
			{Key: "level", Type: "number", Writable: false, Default: 1, Doc: "Current dungeon floor."},
		},
		Sounds: []modding.SoundSpec{
			{Name: "chime", Doc: "Pickup chime."},
		},
		Slots: []modding.SlotSpec{
			{Name: "hud", Doc: "HUD overlay."},
		},
		Modules: []modding.ModuleSpec{
			{
				Name:       "dungeon/inventory",
				Capability: "inventory.read",
				Doc:        "Inventory queries.",
				Exports:    []string{"countItem"},
			},
		},
	}
}

func TestSurfaceRoundTripAndStrictness(t *testing.T) {
	s := testGameSurface()
	encoded, err := modding.EncodeSurface(s)
	if err != nil {
		t.Fatalf("EncodeSurface: %v", err)
	}
	parsed, err := modding.ParseSurface(encoded)
	if err != nil {
		t.Fatalf("ParseSurface: %v", err)
	}
	reencoded, err := modding.EncodeSurface(parsed)
	if err != nil {
		t.Fatalf("re-EncodeSurface: %v", err)
	}
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("surface round-trip mismatch:\nfirst:\n%s\nsecond:\n%s", encoded, reencoded)
	}

	// Reject unknown fields, non-literal version, duplicate keys, and trailing docs.
	badCases := map[string]string{
		"empty":           "",
		"unknown field":   "version: 1\ngame: Test\nextra: true\n",
		"wrong version":   "version: 2\ngame: Test\n",
		"hex version":     "version: 0x1\ngame: Test\n",
		"trailing doc":    "version: 1\ngame: Test\n---\nversion: 1\ngame: Other\n",
		"missing game":    "version: 1\ngame: \"\"\n",
		"undeclared cap":  "version: 1\ngame: Test\nmodules:\n  - name: foo/bar\n    capability: missing.cap\n",
		"duplicate event": "version: 1\ngame: Test\nevents:\n  - name: hit\n  - name: hit\n",
		"newline type":    "version: 1\ngame: Test\nstate:\n  - key: score\n    type: \"number\\nexport const pwn = 1\"\n",
	}
	for name, raw := range badCases {
		t.Run(name, func(t *testing.T) {
			if _, err := modding.ParseSurface([]byte(raw)); !errors.Is(err, modding.ErrInvalidSurface) {
				t.Fatalf("ParseSurface(%s) = %v, want ErrInvalidSurface", name, err)
			}
		})
	}
}

func TestWriteSDKDeterministicAndTailored(t *testing.T) {
	s := testGameSurface()
	s.HostModules = []modding.ModModule{
		{
			Name:       "dungeon/inventory",
			Capability: "inventory.read",
			Doc:        "Inventory queries.",
			Funcs: map[string]any{
				"countItem": func(_ *core.Scope, item string) int { return len(item) },
			},
		},
	}

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	if err := modding.WriteSDK(dir1, s); err != nil {
		t.Fatalf("WriteSDK(1): %v", err)
	}
	if err := modding.WriteSDK(dir2, s); err != nil {
		t.Fatalf("WriteSDK(2): %v", err)
	}

	expectedFiles := []string{
		"modkit.yaml",
		"game.d.ts",
		"dungeon/inventory.d.ts",
		"mod.schema.json",
		"README.md",
		"sample-mod/mod.yaml",
		"sample-mod/mod.tsx",
		"sample-mod/mod.test.yaml",
	}
	for _, rel := range expectedFiles {
		b1, err := os.ReadFile(filepath.Join(dir1, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("missing %s in dir1: %v", rel, err)
		}
		b2, err := os.ReadFile(filepath.Join(dir2, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("missing %s in dir2: %v", rel, err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("%s is not deterministic across WriteSDK calls", rel)
		}
	}

	dts, err := os.ReadFile(filepath.Join(dir1, "game.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`interface GameEventMap`,
		`"boss_defeated": { "bonus"?: number; "name": string };`,
		`interface GamePrefabPropsMap`,
		`"slime": { "hp"?: number };`,
		`interface GameStateMap`,
		`"score": number;`,
		`interface WritableGameStateMap`,
		`type HostCapabilityName`,
		`"inventory.read"`,
		`type SoundName`,
		`"chime"`,
		`type SlotName`,
		`"hud"`,
	} {
		if !strings.Contains(string(dts), want) {
			t.Errorf("game.d.ts missing %q:\n%s", want, dts)
		}
	}

	schemaRaw, err := os.ReadFile(filepath.Join(dir1, "mod.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(schemaRaw, &schema); err != nil {
		t.Fatalf("mod.schema.json is invalid JSON: %v", err)
	}

	// The generated sample mod must pass CheckModDir against the generated kit.
	rep, err := modding.CheckModDir(filepath.Join(dir1, "sample-mod"), modding.CheckOptions{
		Surface: &s,
	})
	if err != nil {
		t.Fatalf("CheckModDir(sample-mod): %v", err)
	}
	if !rep.OK() {
		t.Fatalf("sample-mod failed CheckModDir: %+v", rep.Diagnostics)
	}
}

func TestCheckModDirDetectsErrorsAndWarnings(t *testing.T) {
	s := testGameSurface()

	t.Run("missing capability for imported game function", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.bad-cap\nname: Bad Cap\nversion: 0.1.0\nentry: mod.tsx\ncapabilities: []\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "mod.tsx"), []byte(`import { spawn } from "game"; spawn("slime", 0, 0);`), 0o644)
		rep, err := modding.CheckModDir(dir, modding.CheckOptions{Surface: &s})
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() {
			t.Fatalf("expected error for calling spawn without spawnEntity")
		}
	})

	t.Run("syntax error in tsx", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.syntax\nname: Syntax\nversion: 0.1.0\nentry: mod.tsx\ncapabilities: []\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "mod.tsx"), []byte(`import { log } from "game"; const x = (;`), 0o644)
		rep, err := modding.CheckModDir(dir, modding.CheckOptions{Surface: &s})
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK() {
			t.Fatalf("expected compile error for invalid TSX")
		}
	})

	t.Run("disallowed capability and unknown host capability", func(t *testing.T) {
		dir := t.TempDir()
		// s does not grant storage, and foo.bar is undeclared.
		_ = os.WriteFile(filepath.Join(dir, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.denied\nname: Denied\nversion: 0.1.0\nentry: mod.tsx\ncapabilities: [storage, foo.bar]\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "mod.tsx"), []byte(`import { log } from "game"; log("hi");`), 0o644)
		rep, err := modding.CheckModDir(dir, modding.CheckOptions{Surface: &s})
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Errors()) < 2 {
			t.Fatalf("expected >= 2 errors, got %+v", rep.Errors())
		}
	})

	t.Run("unknown prefab and readonly state warnings", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.warn\nname: Warn\nversion: 0.1.0\nentry: mod.tsx\ncapabilities: [spawnEntity, writeState]\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "mod.tsx"), []byte(`import { spawn, setState } from "game"; spawn("dragon", 0, 0); setState("level", 99);`), 0o644)
		rep, err := modding.CheckModDir(dir, modding.CheckOptions{Surface: &s})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.OK() {
			t.Fatalf("warnings should not fail check: %+v", rep.Errors())
		}
		if len(rep.Warnings()) < 2 {
			t.Fatalf("expected >= 2 warnings (unknown prefab + readonly state), got %+v", rep.Warnings())
		}
	})

	t.Run("boss-rush sample passes check", func(t *testing.T) {
		rep, err := modding.CheckModDir(filepath.Join("testdata", "mods", "boss-rush"), modding.CheckOptions{Surface: &s})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.OK() {
			t.Fatalf("boss-rush failed check: %+v", rep.Errors())
		}
	})
}

func TestPackDirRejectsOutputInsideSource(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "mod.yaml"), []byte("manifestVersion: 2\nid: test-pack\nname: Test\nversion: 1.0.0\nentry: mod.tsx\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "mod.tsx"), []byte(`export const x = 1;`), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "assets", ".DS_Store"), []byte("hidden"), 0o644)
	if err := modding.PackDir(dir, filepath.Join(dir, "out.zip")); !errors.Is(err, modding.ErrUnsafePath) {
		t.Fatalf("PackDir inside src = %v, want ErrUnsafePath", err)
	}
	out := filepath.Join(t.TempDir(), "nested", "mod.zip")
	if err := modding.PackDir(dir, out); err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 2 || zr.File[0].Name != "mod.tsx" || zr.File[1].Name != "mod.yaml" {
		t.Fatalf("unexpected zip entries: %+v", zr.File)
	}
}

func TestSurfaceStageModContributionsAndNames(t *testing.T) {
	s := testGameSurface()
	names := s.ModSurfaceNames()
	if len(names.HostCapabilities) != 1 || names.HostCapabilities[0] != "inventory.read" {
		t.Fatalf("HostCapabilities names = %v", names.HostCapabilities)
	}
	// The declarative dungeon/inventory spec has no live binding yet, so it is not a taken module name.
	if len(names.Modules) != 0 {
		t.Fatalf("Modules names = %v, want none before a binding exists", names.Modules)
	}

	// Staging the live binding of a declared ModuleSpec pairs with it, as setting HostModules directly does.
	binding := modding.ModModule{
		Name:       "dungeon/inventory",
		Capability: "inventory.read",
		Funcs:      map[string]any{"countItem": func() int { return 0 }},
	}
	paired := testGameSurface()
	commitBinding, err := paired.StageModContributions(modsurface.Contributions{HostModules: []modding.ModModule{binding}})
	if err != nil {
		t.Fatalf("StageModContributions(binding for declared module): %v", err)
	}
	commitBinding()
	if got := paired.ModSurfaceNames().Modules; len(got) != 1 || got[0] != "dungeon/inventory" {
		t.Fatalf("Modules names after binding = %v", got)
	}

	// Staging a second binding of a module that already has one must fail without mutating the surface.
	if _, err := paired.StageModContributions(modsurface.Contributions{HostModules: []modding.ModModule{binding}}); !errors.Is(err, modding.ErrInvalidSurface) {
		t.Fatalf("StageModContributions(dup binding) = %v, want ErrInvalidSurface", err)
	}
	if len(paired.HostModules) != 1 {
		t.Fatalf("Surface mutated after failed staging: %+v", paired.HostModules)
	}

	// A binding that disagrees with the declared spec it pairs with must fail without mutating the surface, whether staged or set directly.
	mismatched := map[string]modding.ModModule{
		"other capability": {Name: "dungeon/inventory", Capability: "inventory.write", Funcs: map[string]any{"countItem": func() int { return 0 }}},
		"extra capability": {Name: "dungeon/inventory", Capabilities: []string{"inventory.read", "inventory.write"}, Funcs: map[string]any{"countItem": func() int { return 0 }}},
		"missing export":   {Name: "dungeon/inventory", Capability: "inventory.read", Funcs: map[string]any{"cnt": func() int { return 0 }}},
	}
	for name, bad := range mismatched {
		t.Run(name, func(t *testing.T) {
			surf := testGameSurface()
			surf.HostCapabilities = append(surf.HostCapabilities, modding.HostCapability{Name: "inventory.write"})
			if _, err := surf.StageModContributions(modsurface.Contributions{HostModules: []modding.ModModule{bad}}); !errors.Is(err, modding.ErrInvalidSurface) {
				t.Fatalf("StageModContributions(%s) = %v, want ErrInvalidSurface", name, err)
			}
			if len(surf.HostModules) != 0 {
				t.Fatalf("Surface mutated after failed staging: %+v", surf.HostModules)
			}
			surf.HostModules = []modding.ModModule{bad}
			if err := surf.Validate(); !errors.Is(err, modding.ErrInvalidSurface) {
				t.Fatalf("Validate(%s) = %v, want ErrInvalidSurface", name, err)
			}
		})
	}

	// Staging a typed-nil function export must fail without mutating s.
	var typedNilFn func() int
	_, err = s.StageModContributions(modsurface.Contributions{
		HostModules: []modding.ModModule{{
			Name:       "dungeon/typednil",
			Capability: "inventory.read",
			Funcs:      map[string]any{"bad": typedNilFn},
		}},
	})
	if !errors.Is(err, modding.ErrInvalidSurface) {
		t.Fatalf("StageModContributions(typed-nil func) = %v, want ErrInvalidSurface", err)
	}
	if len(s.HostModules) != 0 {
		t.Fatalf("Surface mutated after typed-nil func failure: %+v", s.HostModules)
	}

	// Staging valid contributions does not mutate s until commit is called.
	commit, err := s.StageModContributions(modsurface.Contributions{
		HostCapabilities: []modding.HostCapability{{Name: "quests.read"}},
		Events:           []modding.EventSpec{{Name: "quest_done"}},
		Prefabs:          []modding.PrefabSpec{{Name: "quest_board"}},
		State:            []modding.StateKeySpec{{Key: "quests.count", Type: "number"}},
	})
	if err != nil {
		t.Fatalf("StageModContributions(valid): %v", err)
	}
	if len(s.HostCapabilities) != 1 || len(s.Events) != 1 {
		t.Fatalf("Surface mutated before commit")
	}
	commit()
	if len(s.HostCapabilities) != 2 || len(s.Events) != 2 || len(s.Prefabs) != 2 || len(s.State) != 3 {
		t.Fatalf("Surface did not receive committed contributions: caps=%d events=%d prefabs=%d state=%d",
			len(s.HostCapabilities), len(s.Events), len(s.Prefabs), len(s.State))
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate after commit: %v", err)
	}
}
