package gameplugin_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/pixelfx"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Pre-register the host module signatures used by the live TSX mod test before any TSX runtime starts.
func init() {
	modding.RegisterModule(modding.ModModule{
		Name:       "plugtest/inventory",
		Capability: "inventory.read",
		Doc:        "Inventory queries provided by the inventory plugin.",
		Funcs: map[string]any{
			"countItem": func(_ *core.Scope, item string) (int, error) { return 0, nil },
		},
	})
	modding.RegisterModule(modding.ModModule{
		Name:       "plugtest/quests",
		Capability: "quests.read",
		Doc:        "Quest status queries provided by the quests plugin.",
		Funcs: map[string]any{
			"isComplete": func(_ *core.Scope, questID string) (bool, error) { return false, nil },
		},
	})
}

func TestMain(m *testing.M) { nsgotest.Main(m) }

type noopModFXInstance struct{}

func (noopModFXInstance) Update(float64)                     {}
func (noopModFXInstance) Draw(*pixelfx.Painter, float64)     {}
func (noopModFXInstance) DrawBack(*pixelfx.Painter, float64) {}

func testModFX(name string) *pixelfx.Effect {
	return &pixelfx.Effect{
		Meta: pixelfx.Meta{Name: name, Size: [2]int{8, 8}, Duration: 0.5, FPS: 12},
		New:  func(*pixelfx.Options) pixelfx.Instance { return noopModFXInstance{} },
	}
}

func TestInstallModdingDisjointPluginsEndToEnd(t *testing.T) {
	items := map[string]int{"potion": 5, "arrow": 12}
	completed := map[string]bool{"intro": true}

	invPlugin := gameplugin.Plugin{
		Name:   "inventory",
		Module: "example.com/inventory",
		API:    gameplugin.APIVersion,
		ModCapabilities: []modding.HostCapability{
			{Name: "inventory.read", Doc: "Read item counts from the player inventory."},
		},
		ModModules: []modding.ModModule{{
			Name:       "plugtest/inventory",
			Capability: "inventory.read",
			Doc:        "Inventory queries provided by the inventory plugin.",
			Funcs: map[string]any{
				"countItem": func(cx *core.Scope, item string) (int, error) {
					if _, err := modding.Caller(cx); err != nil {
						return 0, err
					}
					return items[item], nil
				},
			},
		}},
		ModEvents: []modding.EventSpec{{
			Name: "inventory.changed",
			Doc:  "Fired when an item stack changes.",
			Payload: []modding.FieldSpec{
				{Name: "item", Type: "string"},
				{Name: "count", Type: "number"},
			},
		}},
		ModPrefabs: []modding.PrefabSpec{{
			Name: "loot_chest",
			Doc:  "Spawnable loot chest.",
			Props: []modding.FieldSpec{
				{Name: "tier", Type: "number", Optional: true},
			},
		}},
		ModState: []modding.StateKeySpec{{
			Key:      "inventory.gold",
			Type:     "number",
			Writable: true,
			Default:  0,
			Doc:      "Current gold balance.",
		}},
	}

	var sawMergedInHook bool
	questPlugin := gameplugin.Plugin{
		Name:   "quests",
		Module: "example.com/quests",
		API:    gameplugin.APIVersion,
		ModCapabilities: []modding.HostCapability{
			{Name: "quests.read", Doc: "Inspect quest completion status."},
		},
		ModModules: []modding.ModModule{{
			Name:       "plugtest/quests",
			Capability: "quests.read",
			Doc:        "Quest status queries provided by the quests plugin.",
			Funcs: map[string]any{
				"isComplete": func(cx *core.Scope, questID string) (bool, error) {
					if _, err := modding.Caller(cx); err != nil {
						return false, err
					}
					return completed[questID], nil
				},
			},
		}},
		ModEvents: []modding.EventSpec{{
			Name: "quests.completed",
			Doc:  "Fired when a quest finishes.",
			Payload: []modding.FieldSpec{
				{Name: "questId", Type: "string"},
			},
		}},
		ModPrefabs: []modding.PrefabSpec{{
			Name: "quest_npc",
			Doc:  "Quest giver NPC.",
		}},
		ModState: []modding.StateKeySpec{{
			Key:      "quests.activeCount",
			Type:     "number",
			Writable: false,
			Default:  0,
			Doc:      "Number of active quests.",
		}},
		Install: func(h *gameplugin.Host) error {
			names := h.ModSurface.ModSurfaceNames()
			sawMergedInHook = len(names.HostCapabilities) == 3 && len(names.Modules) == 2
			return nil
		},
	}

	surface := modding.DefaultSurface("Plugin RPG", "0.1.0")
	surface.HostCapabilities = []modding.HostCapability{
		{Name: "core.debug", Doc: "Core host debug capability."},
	}
	surface.Events = []modding.EventSpec{{Name: "core.tick"}}

	host := &gameplugin.Host{
		Components: sceneformat.NewComponentRegistry(),
		Scheduler:  entities.NewScheduler(),
		ModSurface: &surface,
	}
	if err := gameplugin.Install(host, invPlugin, questPlugin); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !sawMergedInHook {
		t.Fatal("escape-hatch Install hook did not see merged ModSurface")
	}

	// Verify deterministic merge order preserves pre-existing entries then plugin/slice order.
	wantCaps := []string{"core.debug", "inventory.read", "quests.read"}
	var gotCaps []string
	for _, c := range surface.HostCapabilities {
		gotCaps = append(gotCaps, c.Name)
	}
	if !reflect.DeepEqual(gotCaps, wantCaps) {
		t.Fatalf("HostCapabilities = %v, want %v", gotCaps, wantCaps)
	}
	wantEvents := []string{"core.tick", "inventory.changed", "quests.completed"}
	var gotEvents []string
	for _, ev := range surface.Events {
		gotEvents = append(gotEvents, ev.Name)
	}
	if !reflect.DeepEqual(gotEvents, wantEvents) {
		t.Fatalf("Events = %v, want %v", gotEvents, wantEvents)
	}
	if err := surface.Validate(); err != nil {
		t.Fatalf("surface.Validate(): %v", err)
	}

	// Verify mutating plugin input slices/maps after Install does not corrupt surface.
	invPlugin.ModEvents[0].Payload[0].Name = "mutated"
	invPlugin.ModModules[0].Funcs["extra"] = func() {}
	if surface.Events[1].Payload[0].Name != "item" {
		t.Fatalf("surface event payload mutated via plugin slice")
	}
	if _, leaked := surface.HostModules[0].Funcs["extra"]; leaked {
		t.Fatalf("surface host module funcs mutated via plugin map")
	}

	// Verify WriteSDK produces deterministic modkit.yaml, game.d.ts, and per-plugin module .d.ts files.
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	if err := modding.WriteSDK(dir1, surface); err != nil {
		t.Fatalf("WriteSDK(1): %v", err)
	}
	if err := modding.WriteSDK(dir2, surface); err != nil {
		t.Fatalf("WriteSDK(2): %v", err)
	}
	for _, rel := range []string{
		"modkit.yaml",
		"game.d.ts",
		"plugtest/inventory.d.ts",
		"plugtest/quests.d.ts",
		"mod.schema.json",
	} {
		b1, err := os.ReadFile(filepath.Join(dir1, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("missing %s: %v", rel, err)
		}
		b2, err := os.ReadFile(filepath.Join(dir2, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("missing %s (2): %v", rel, err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("%s differs across WriteSDK calls", rel)
		}
	}

	gameDTS, err := os.ReadFile(filepath.Join(dir1, "game.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"inventory.read"`,
		`"quests.read"`,
		`"inventory.changed"`,
		`"quests.completed"`,
		`"loot_chest"`,
		`"quest_npc"`,
		`"inventory.gold": number;`,
		`"quests.activeCount": number;`,
	} {
		if !strings.Contains(string(gameDTS), want) {
			t.Errorf("game.d.ts missing %q:\n%s", want, gameDTS)
		}
	}
	invDTS, err := os.ReadFile(filepath.Join(dir1, "plugtest", "inventory.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(invDTS), "countItem") {
		t.Errorf("plugtest/inventory.d.ts missing countItem:\n%s", invDTS)
	}
	questsDTS, err := os.ReadFile(filepath.Join(dir1, "plugtest", "quests.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(questsDTS), "isComplete") {
		t.Errorf("plugtest/quests.d.ts missing isComplete:\n%s", questsDTS)
	}

	// Verify runtime mod execution via Surface.ManagerOptions binds both plugins' host modules.
	modsFS := fstest.MapFS{
		"combined/mod.yaml": &fstest.MapFile{Data: []byte(`manifestVersion: 2
id: com.example.combined
name: Combined Mod
version: 1.0.0
entry: mod.ts
capabilities: [inventory.read, quests.read]
`)},
		"combined/mod.ts": &fstest.MapFile{Data: []byte(`import { countItem } from "plugtest/inventory";
import { isComplete } from "plugtest/quests";

export function summary() {
	return {
		potions: countItem("potion"),
		introDone: isComplete("intro"),
	};
}
`)},
		"denied/mod.yaml": &fstest.MapFile{Data: []byte(`manifestVersion: 2
id: com.example.denied
name: Denied Mod
version: 1.0.0
entry: mod.ts
capabilities: [inventory.read]
`)},
		"denied/mod.ts": &fstest.MapFile{Data: []byte(`import { isComplete } from "plugtest/quests";
export function probe() {
	return isComplete("intro");
}
`)},
	}

	var mgr *modding.Manager
	var combinedErr, deniedErr error
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, surface.ManagerOptions(modding.GameBridge{}))
		if _, err := mgr.DiscoverFS(modsFS); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		combinedErr = mgr.Load("com.example.combined")
		deniedErr = mgr.Load("com.example.denied")
		return core.View{}
	})
	defer app.Post(func() { mgr.Close() })

	if combinedErr != nil {
		t.Fatalf("Load(combined): %v", combinedErr)
	}
	// Mod without quests.read must not be allowed to import plugtest/quests.
	if deniedErr == nil {
		t.Fatal("Load(denied) succeeded without quests.read capability")
	}

	var res any
	var callErr error
	app.Post(func() {
		mgr.Call("com.example.combined", "summary", nil, func(v any, err error) {
			res, callErr = v, err
		})
	})
	app.Settle()

	if callErr != nil {
		t.Fatalf("Call(summary): %v", callErr)
	}
	got, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("summary returned %T (%v), want map", res, res)
	}
	if got["potions"] != int64(5) && got["potions"] != float64(5) {
		t.Fatalf("potions = %#v, want 5", got["potions"])
	}
	if got["introDone"] != true {
		t.Fatalf("introDone = %#v, want true", got["introDone"])
	}
}

// TestInstallModModuleBindsDeclaredModuleSpec checks that a plugin ModModule supplies the live binding of a module the host declares only as a ModuleSpec, the pairing Surface.Modules and Surface.HostModules already allow.
func TestInstallModModuleBindsDeclaredModuleSpec(t *testing.T) {
	surf := modding.DefaultSurface("Pairing Test", "0.1.0")
	surf.HostCapabilities = []modding.HostCapability{{Name: "host.cap"}}
	surf.Modules = []modding.ModuleSpec{{
		Name:       "host/specOnly",
		Capability: "host.cap",
		Doc:        "Declared by the host.",
		Exports:    []string{"ping"},
	}}
	h := &gameplugin.Host{ModSurface: &surf}
	p := gameplugin.Plugin{
		Name: "binder",
		API:  gameplugin.APIVersion,
		ModModules: []modding.ModModule{{
			Name:       "host/specOnly",
			Capability: "host.cap",
			Funcs:      map[string]any{"ping": func() int { return 1 }},
		}},
	}
	if err := gameplugin.Install(h, p); err != nil {
		t.Fatalf("Install(binding for declared module) = %v", err)
	}
	if len(surf.HostModules) != 1 || surf.HostModules[0].Name != "host/specOnly" {
		t.Fatalf("HostModules = %+v, want the plugin's binding", surf.HostModules)
	}
	if len(surf.Modules) != 1 || surf.Modules[0].Doc != "Declared by the host." {
		t.Fatalf("Modules = %+v, want the host's spec unchanged", surf.Modules)
	}
	if err := surf.Validate(); err != nil {
		t.Fatalf("Validate after Install: %v", err)
	}

	second := p
	second.Name = "binder2"
	if err := gameplugin.Install(h, second); !errors.Is(err, gameplugin.ErrConflict) {
		t.Fatalf("Install(second binding) = %v, want ErrConflict", err)
	}
}

// TestInstallModModuleRefusesBindingThatDisagreesWithSpec checks that a plugin ModModule binding a declared ModuleSpec must require the spec's capabilities and register its exports, so the published modkit matches what the Manager enforces.
func TestInstallModModuleRefusesBindingThatDisagreesWithSpec(t *testing.T) {
	cases := map[string]modding.ModModule{
		"other capability": {Name: "game/inv", Capability: "inventory.write", Funcs: map[string]any{"count": func() int { return 1 }}},
		"missing export":   {Name: "game/inv", Capability: "inventory.read", Funcs: map[string]any{"cnt": func() int { return 1 }}},
	}
	for name, binding := range cases {
		t.Run(name, func(t *testing.T) {
			surf := modding.DefaultSurface("Mismatch Test", "0.1.0")
			surf.HostCapabilities = []modding.HostCapability{{Name: "inventory.read"}, {Name: "inventory.write"}}
			surf.Modules = []modding.ModuleSpec{{Name: "game/inv", Capability: "inventory.read", Exports: []string{"count"}}}
			h := &gameplugin.Host{ModSurface: &surf}
			p := gameplugin.Plugin{Name: "binder", API: gameplugin.APIVersion, ModModules: []modding.ModModule{binding}}
			err := gameplugin.Install(h, p)
			if !errors.Is(err, gameplugin.ErrInvalidPlugin) || !errors.Is(err, modding.ErrInvalidSurface) {
				t.Fatalf("Install(%s) = %v, want ErrInvalidPlugin wrapping ErrInvalidSurface", name, err)
			}
			if len(surf.HostModules) != 0 || h.Has("binder") {
				t.Fatalf("Install(%s) mutated the host: HostModules = %+v", name, surf.HostModules)
			}
		})
	}
}

func TestInstallModdingConflictsAreAtomic(t *testing.T) {
	itemRT, err := datatable.RowTypeFor[struct {
		ID string `yaml:"id"`
	}]()
	if err != nil {
		t.Fatal(err)
	}
	noopFn := func() int { return 1 }

	makeBaseHost := func() (*gameplugin.Host, *modding.Surface) {
		surf := modding.DefaultSurface("Conflict Test", "0.1.0")
		surf.HostCapabilities = []modding.HostCapability{{Name: "host.cap"}}
		surf.HostModules = []modding.ModModule{{
			Name:       "host/mod",
			Capability: "host.cap",
			Funcs:      map[string]any{"ping": noopFn},
		}}
		surf.Modules = []modding.ModuleSpec{{
			Name:       "host/specOnly",
			Capability: "host.cap",
		}}
		surf.Events = []modding.EventSpec{{Name: "host.event"}}
		surf.Prefabs = []modding.PrefabSpec{{Name: "host_prefab"}}
		surf.State = []modding.StateKeySpec{{Key: "host.state", Type: "number"}}
		h := &gameplugin.Host{
			Components: sceneformat.NewComponentRegistry(),
			Scheduler:  entities.NewScheduler(),
			DataTables: datatable.NewRegistry(),
			Console:    gamedebug.NewConsole(),
			ModSurface: &surf,
		}
		return h, &surf
	}

	pClean := func(fxID string) gameplugin.Plugin {
		return gameplugin.Plugin{
			Name:       "clean",
			API:        gameplugin.APIVersion,
			Components: []sceneformat.ComponentType{{Name: "clean_comp"}},
			Systems:    []gameplugin.System{{Name: "clean_sys", Stage: gameplugin.StageUpdate, Fn: func(*entities.World, time.Duration) {}}},
			PixelFX:    map[string]*pixelfx.Effect{fxID: testModFX("fx")},
			RowTypes:   map[string]*datatable.RowType{"clean.yaml": itemRT},
			Console:    []gameplugin.ConsoleCommand{{Name: "clean_cmd", Fn: func([]string) (string, error) { return "ok", nil }}},
			ModCapabilities: []modding.HostCapability{
				{Name: "clean.read"},
			},
			ModModules: []modding.ModModule{{
				Name:       "clean/api",
				Capability: "clean.read",
				Funcs:      map[string]any{"get": noopFn},
			}},
			ModEvents:  []modding.EventSpec{{Name: "clean.ev"}},
			ModPrefabs: []modding.PrefabSpec{{Name: "clean_pf"}},
			ModState:   []modding.StateKeySpec{{Key: "clean.st", Type: "boolean"}},
		}
	}

	cases := []struct {
		name    string
		fxID    string
		plugins []gameplugin.Plugin
	}{
		{
			name: "duplicate capability with host",
			fxID: "testmodcol1/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol1/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "host.cap"}}},
			},
		},
		{
			name: "duplicate capability across plugins",
			fxID: "testmodcol2/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol2/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "clean.read"}}},
			},
		},
		{
			name: "duplicate capability within plugin",
			fxID: "testmodcol3/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol3/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "dup.a"}, {Name: "dup.a"}}},
			},
		},
		{
			name: "duplicate module with host HostModules",
			fxID: "testmodcol4/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol4/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModModules: []modding.ModModule{{Name: "host/mod", Capability: "host.cap", Funcs: map[string]any{"f": noopFn}}}},
			},
		},
		{
			name: "duplicate module across plugins",
			fxID: "testmodcol6/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol6/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModModules: []modding.ModModule{{Name: "clean/api", Capability: "clean.read", Funcs: map[string]any{"f": noopFn}}}},
			},
		},
		{
			name: "duplicate event with host",
			fxID: "testmodcol7/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol7/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModEvents: []modding.EventSpec{{Name: "host.event"}}},
			},
		},
		{
			name: "duplicate event across plugins",
			fxID: "testmodcol8/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol8/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModEvents: []modding.EventSpec{{Name: "clean.ev"}}},
			},
		},
		{
			name: "duplicate prefab with host",
			fxID: "testmodcol9/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol9/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModPrefabs: []modding.PrefabSpec{{Name: "host_prefab"}}},
			},
		},
		{
			name: "duplicate prefab across plugins",
			fxID: "testmodcol10/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol10/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModPrefabs: []modding.PrefabSpec{{Name: "clean_pf"}}},
			},
		},
		{
			name: "duplicate state key with host",
			fxID: "testmodcol11/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol11/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModState: []modding.StateKeySpec{{Key: "host.state", Type: "number"}}},
			},
		},
		{
			name: "duplicate state key across plugins",
			fxID: "testmodcol12/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol12/fx"),
				{Name: "dup", API: gameplugin.APIVersion, ModState: []modding.StateKeySpec{{Key: "clean.st", Type: "boolean"}}},
			},
		},
		{
			name: "component conflict in sibling plugin leaves ModSurface untouched",
			fxID: "testmodcol13/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol13/fx"),
				{Name: "dup", API: gameplugin.APIVersion, Components: []sceneformat.ComponentType{{Name: "clean_comp"}}},
			},
		},
		{
			name: "phase 2 global pixelfx conflict leaves staged ModSurface untouched",
			fxID: "testmodcol14/fx",
			plugins: []gameplugin.Plugin{
				pClean("testmodcol14/fx"),
				{
					Name:    "globalcol",
					API:     gameplugin.APIVersion,
					PixelFX: map[string]*pixelfx.Effect{"testmodphase2/existing": testModFX("override")},
				},
			},
		},
	}

	if _, exists := pixelfx.Lookup("testmodphase2/existing"); !exists {
		pixelfx.Register("testmodphase2/existing", testModFX("existing"))
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, surf := makeBaseHost()
			beforeNames := surf.ModSurfaceNames()
			beforeCmds := h.Console.(*gamedebug.Console).Commands()

			err := gameplugin.Install(h, tc.plugins...)
			if !errors.Is(err, gameplugin.ErrConflict) {
				t.Fatalf("Install = %v, want ErrConflict", err)
			}
			if !reflect.DeepEqual(surf.ModSurfaceNames(), beforeNames) {
				t.Fatalf("ModSurface mutated: got %+v, want %+v", surf.ModSurfaceNames(), beforeNames)
			}
			if len(h.Components.Names()) != 0 {
				t.Fatalf("Components mutated: %v", h.Components.Names())
			}
			if len(h.Scheduler.Order()) != 0 {
				t.Fatalf("Scheduler mutated: %v", h.Scheduler.Order())
			}
			if _, ok := h.DataTables.Lookup("clean.yaml"); ok {
				t.Fatal("DataTables mutated")
			}
			if !reflect.DeepEqual(h.Console.(*gamedebug.Console).Commands(), beforeCmds) {
				t.Fatal("Console mutated")
			}
			if len(h.Plugins()) != 0 {
				t.Fatalf("Plugins mutated: %+v", h.Plugins())
			}
			if _, ok := pixelfx.Lookup(tc.fxID); ok {
				t.Fatalf("pixelfx %q registered despite conflict", tc.fxID)
			}
		})
	}
}

func TestInstallModdingValidationErrorsAndCrossPluginCaps(t *testing.T) {
	noopFn := func() {}
	var typedNilFn func()

	cases := []struct {
		name string
		p    gameplugin.Plugin
	}{
		{"invalid capability", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "NoDot"}}}},
		{"reserved module name", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "ok.read"}}, ModModules: []modding.ModModule{{Name: "game", Capability: "ok.read", Funcs: map[string]any{"f": noopFn}}}}},
		{"empty module funcs", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "ok.read"}}, ModModules: []modding.ModModule{{Name: "ok/api", Capability: "ok.read"}}}},
		{"non-func module export", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "ok.read"}}, ModModules: []modding.ModModule{{Name: "ok/api", Capability: "ok.read", Funcs: map[string]any{"x": 123}}}}},
		{"typed-nil func module export", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "ok.read"}}, ModModules: []modding.ModModule{{Name: "ok/api", Capability: "ok.read", Funcs: map[string]any{"x": typedNilFn}}}}},
		{"missing module capability", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModModules: []modding.ModModule{{Name: "ok/api", Funcs: map[string]any{"f": noopFn}}}}},
		{"both capability and capabilities", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModCapabilities: []modding.HostCapability{{Name: "ok.a"}, {Name: "ok.b"}}, ModModules: []modding.ModModule{{Name: "ok/api", Capability: "ok.a", Capabilities: []string{"ok.b"}, Funcs: map[string]any{"f": noopFn}}}}},
		{"undeclared module capability", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModModules: []modding.ModModule{{Name: "ok/api", Capability: "missing.cap", Funcs: map[string]any{"f": noopFn}}}}},
		{"empty event name", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModEvents: []modding.EventSpec{{Name: ""}}}},
		{"bad event payload field", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModEvents: []modding.EventSpec{{Name: "ok.ev", Payload: []modding.FieldSpec{{Name: "x", Type: "number\nbad"}}}}}},
		{"empty prefab name", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModPrefabs: []modding.PrefabSpec{{Name: ""}}}},
		{"empty state key", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModState: []modding.StateKeySpec{{Key: "", Type: "number"}}}},
		{"newline state type", gameplugin.Plugin{Name: "ok", API: gameplugin.APIVersion, ModState: []modding.StateKeySpec{{Key: "ok.st", Type: "number\nevil"}}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			surf := modding.DefaultSurface("Val Test", "0.1.0")
			h := &gameplugin.Host{
				Components: sceneformat.NewComponentRegistry(),
				ModSurface: &surf,
			}
			err := gameplugin.Install(h, tc.p)
			if !errors.Is(err, gameplugin.ErrInvalidPlugin) {
				t.Fatalf("Install = %v, want ErrInvalidPlugin", err)
			}
			if len(surf.HostCapabilities) != 0 || len(surf.HostModules) != 0 || len(surf.Events) != 0 || len(surf.Prefabs) != 0 || len(surf.State) != 0 {
				t.Fatalf("ModSurface mutated on invalid plugin: %+v", surf)
			}
			if len(h.Plugins()) != 0 {
				t.Fatalf("Plugins mutated on invalid plugin: %+v", h.Plugins())
			}
		})
	}

	t.Run("cross-plugin and host-owned capability references succeed", func(t *testing.T) {
		surf := modding.DefaultSurface("Cross Cap", "0.1.0")
		surf.HostCapabilities = []modding.HostCapability{{Name: "core.host"}}
		h := &gameplugin.Host{ModSurface: &surf}
		pConsumer := gameplugin.Plugin{
			Name: "consumer",
			API:  gameplugin.APIVersion,
			ModModules: []modding.ModModule{{
				Name:         "consumer/api",
				Capabilities: []string{"provider.cap", "core.host"},
				Funcs:        map[string]any{"ping": noopFn},
			}},
		}
		pProvider := gameplugin.Plugin{
			Name:            "provider",
			API:             gameplugin.APIVersion,
			ModCapabilities: []modding.HostCapability{{Name: "provider.cap"}},
		}
		if err := gameplugin.Install(h, pConsumer, pProvider); err != nil {
			t.Fatalf("Install cross-plugin caps: %v", err)
		}
		if err := surf.Validate(); err != nil {
			t.Fatalf("surf.Validate(): %v", err)
		}
	})
}

func TestInstallNilModSurfaceSkipsModdingContributions(t *testing.T) {
	p := gameplugin.Plugin{
		Name: "economy",
		API:  gameplugin.APIVersion,
		ModCapabilities: []modding.HostCapability{
			{Name: "economy.read"},
		},
		ModModules: []modding.ModModule{{
			Name: "economy/api",
			// References a host-owned capability not declared by this plugin;
			// games without modding must still install this plugin cleanly.
			Capability: "core.host",
			Funcs:      map[string]any{"balance": func() int { return 0 }},
		}},
		ModEvents:  []modding.EventSpec{{Name: "economy.paid"}},
		ModPrefabs: []modding.PrefabSpec{{Name: "shop_keeper"}},
		ModState:   []modding.StateKeySpec{{Key: "economy.tax", Type: "number"}},
	}

	t.Run("nil interface", func(t *testing.T) {
		h := &gameplugin.Host{}
		if err := gameplugin.Install(h, p); err != nil {
			t.Fatalf("Install with nil ModSurface: %v", err)
		}
		if !h.Has("economy") {
			t.Fatal("plugin not recorded on host")
		}
	})

	t.Run("typed nil surface pointer", func(t *testing.T) {
		var nilSurf *modding.Surface
		h := &gameplugin.Host{ModSurface: nilSurf}
		if err := gameplugin.Install(h, p); err != nil {
			t.Fatalf("Install with typed-nil ModSurface: %v", err)
		}
		if !h.Has("economy") {
			t.Fatal("plugin not recorded on host")
		}
	})
}
