package editor_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// repeatEnterCase is one list of items whose row holds a button that takes the item out of it.
type repeatEnterCase struct {
	name string
	// button matches the TestIDs of the rows' buttons.
	button string
	// start opens the list and returns how many items it holds.
	start func(t *testing.T) (*nsgotest.App, func() int)
}

// must fails the test on a setup step's error.
func must(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func startRepeatEnter(t *testing.T, ed *editor.Editor, press ...string) *nsgotest.App {
	t.Helper()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 1400), focusDesktopEnv)
	app.Settle()
	for _, id := range press {
		app.Press("id:" + id)
		app.Settle()
	}
	return app
}

// buttonIDs lists the TestIDs of the mounted buttons pattern matches, in order.
func buttonIDs(app *nsgotest.App, pattern string) []string {
	re := regexp.MustCompile("^(?:" + pattern + ")$")
	var ids []string
	for _, v := range app.QueryMounted("role:button") {
		if re.MatchString(v.Props.TestID) {
			ids = append(ids, v.Props.TestID)
		}
	}
	return ids
}

func focusedButtonID(app *nsgotest.App) string {
	for _, v := range app.QueryMounted("role:button") {
		if v.Focused {
			return v.Props.TestID
		}
	}
	return ""
}

// A Dynamic that runs again hands its views, and the keyboard focus on them, to the ones that take their places, so a second Enter on a removed row's button must not reach the next row's.
func TestRepeatedEnterActsOnOneItem(t *testing.T) {
	for _, tc := range repeatEnterCases() {
		t.Run(tc.name, func(t *testing.T) {
			app, count := tc.start(t)
			ids := buttonIDs(app, tc.button)
			before := count()
			if len(ids) == 0 || before < 2 {
				t.Fatalf("setup shows buttons %q for %d items, want a button and more than one item", ids, before)
			}
			app.Focus("id:" + ids[0])
			if got := focusedButtonID(app); got != ids[0] {
				t.Fatalf("focus is on %q, want %q", got, ids[0])
			}
			for press := 1; press <= 2; press++ {
				app.Key("enter")
				app.Settle()
				if press == 1 {
					// Some lists change off the UI goroutine.
					app.WaitUntil(5*time.Second, func() bool { return count() != before })
				}
				app.Settle()
				if got := count(); got != before-1 {
					t.Fatalf("after Enter #%d on %q: %d items of %d left, want %d; focus on %q", press, ids[0], got, before, before-1, focusedButtonID(app))
				}
			}
		})
	}
}

func repeatEnterCases() []repeatEnterCase {
	var cases []repeatEnterCase
	add := func(name, button string, start func(t *testing.T) (*nsgotest.App, func() int)) {
		cases = append(cases, repeatEnterCase{name, button, start})
	}

	// Agent panel.
	agentEditor := func(t *testing.T) *editor.Editor {
		ed := newTestEditor(t)
		ed.SetRightRailTab(editor.RightTabAgent)
		ed.NotifyAgentMCPConnected(editor.AgentClientInfo{ID: "c1", Name: "claude-code", Transport: "stdio"})
		ed.AgentRunner = editor.AgentRunnerFunc(func(_ context.Context, _ editor.AgentRequest, emit func(editor.AgentEvent)) error {
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
			return nil
		})
		return ed
	}
	add("agent image", `agent-image-remove-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed := agentEditor(t)
		for range 3 {
			// The same file attached three times shares its name.
			_, err := ed.AttachAgentReferenceBytes("ref.png", encodeTestPNG(t, 8, 8))
			must(t, err)
		}
		return startRepeatEnter(t, ed), func() int { return len(ed.AgentAttachedImages()) }
	})
	for _, action := range []string{"remove", "send"} {
		add("agent offline queue "+action, `agent-queue-`+action+`-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
			ed := agentEditor(t)
			app := startRepeatEnter(t, ed)
			ed.SetAgentOffline(true)
			for range 3 {
				must(t, ed.SubmitAgentPrompt("Make the coins spin"))
			}
			ed.SetAgentOffline(false)
			app.Settle()
			return app, func() int { return len(ed.AgentQueuedRequests()) }
		})
		add("agent queue "+action, `agent-queued-`+action+`-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
			ed := agentEditor(t)
			app := startRepeatEnter(t, ed)
			must(t, ed.SetWeeklyRequestLimit(1), ed.SubmitAgentPrompt("Place a coin"))
			app.WaitUntil(5*time.Second, func() bool { return !ed.AgentWorking() })
			for range 3 {
				must(t, ed.SubmitAgentPrompt("Make the coins spin"))
			}
			must(t, ed.SetWeeklyRequestLimit(100))
			app.Settle()
			return app, func() int { return len(ed.AgentQueuedRequests()) }
		})
	}

	// Animation tracks: numeric, sprite frame and colour rows are built apart.
	trackCase := func(name string, key func(ed *editor.Editor) []error) {
		add("animation "+name+" track", `anim-track-.*-remove.*`, func(t *testing.T) (*nsgotest.App, func() int) {
			ed := newTestEditor(t)
			must(t, ed.SetComponentRegistry(physicsComponents(t)))
			ed.SelectObject("hero")
			must(t, ed.NewClip("hero", "walk", time.Second))
			must(t, key(ed)...)
			return startRepeatEnter(t, ed), func() int { return len(ed.Clip().Tracks) }
		})
	}
	keyed := func(_, _ int, err error) error { return err }
	trackCase("numeric", func(ed *editor.Editor) []error {
		return []error{keyed(ed.KeyProperty("hero", "x", 0)), keyed(ed.KeyProperty("hero", "y", 0)), keyed(ed.KeyProperty("hero", "rotation", 0))}
	})
	trackCase("frame", func(ed *editor.Editor) []error {
		return []error{keyed(ed.KeySpriteFrame("hero", "hero", 0)), keyed(ed.KeyProperty("hero", "x", 0)), keyed(ed.KeyProperty("hero", "y", 0))}
	})
	trackCase("color", func(ed *editor.Editor) []error {
		return []error{keyed(ed.KeyColor("hero", "tint", "#ff0000", 0)), keyed(ed.KeyProperty("hero", "x", 0)), keyed(ed.KeyProperty("hero", "y", 0))}
	})

	// Project files.
	projectCase := func(name, button string, page editor.SettingsPage, fill func(t *testing.T, ed *editor.Editor), count func(p *project.File) int, press ...string) {
		add(name, button, func(t *testing.T) (*nsgotest.App, func() int) {
			ed, _ := openTestProject(t)
			fill(t, ed)
			app := startRepeatEnter(t, ed)
			app.Post(func() { ed.OpenSettingsPage(page) })
			app.Settle()
			for _, id := range press {
				app.Press("id:" + id)
				app.Settle()
			}
			return app, func() int { return count(ed.Project) }
		})
	}
	names := []string{"alpha", "beta", "gamma"}
	projectCase("audio bus", `mixer-bus-.*-delete`, editor.SettingsPageAudio, func(t *testing.T, ed *editor.Editor) {
		for _, n := range names {
			must(t, ed.AddAudioBus(n))
		}
	}, func(p *project.File) int { return len(p.Audio.Buses) })
	projectCase("audio effect", `mixer-effect-.*-remove.*`, editor.SettingsPageAudio, func(t *testing.T, ed *editor.Editor) {
		must(t, ed.AddAudioBus("alpha"))
		for range 3 {
			_, err := ed.AddAudioBusEffect("alpha", project.Effect{LowPass: &project.Filter{CutoffHz: 800}})
			must(t, err)
		}
	}, func(p *project.File) int { return len(p.Audio.Buses[0].Effects) })
	projectCase("input action", `input-action-.*-delete`, editor.SettingsPageInput, func(t *testing.T, ed *editor.Editor) {
		for _, n := range names {
			must(t, ed.AddInputAction(n))
		}
	}, func(p *project.File) int { return len(p.Input.Actions) })
	projectCase("input binding", `input-binding-.*-remove.*`, editor.SettingsPageInput, func(t *testing.T, ed *editor.Editor) {
		must(t, ed.AddInputAction("alpha"))
		for _, k := range []string{"a", "b", "c"} {
			_, err := ed.AddInputBinding("alpha", project.Binding{Kind: project.KindKey, Key: k})
			must(t, err)
		}
	}, func(p *project.File) int { return len(p.Input.Actions[0].Bindings) })
	projectCase("input axis", `input-axis-.*-delete`, editor.SettingsPageInput, func(t *testing.T, ed *editor.Editor) {
		must(t, ed.AddInputAction("left"), ed.AddInputAction("right"))
		for _, n := range names {
			must(t, ed.AddInputAxis(project.Axis{Name: n, Negative: "left", Positive: "right"}))
		}
	}, func(p *project.File) int { return len(p.Input.Axes) }, "input-tab-axes")
	projectCase("input motion axis", `input-motion-.*-delete`, editor.SettingsPageInput, func(t *testing.T, ed *editor.Editor) {
		for _, n := range names {
			must(t, ed.AddInputMotionAxis(project.MotionAxis{Name: n, Axis: "tiltX"}))
		}
	}, func(p *project.File) int { return len(p.Input.MotionAxes) }, "input-tab-axes")
	projectCase("input gamepad axis", `input-gamepad-axis-.*-delete`, editor.SettingsPageInput, func(t *testing.T, ed *editor.Editor) {
		for _, n := range names {
			must(t, ed.AddInputGamepadAxis(project.GamepadAxis{Name: n, Axis: "leftX"}))
		}
	}, func(p *project.File) int { return len(p.Input.GamepadAxes) }, "input-tab-axes")
	projectCase("input context", `input-context-.*-delete`, editor.SettingsPageInput, func(t *testing.T, ed *editor.Editor) {
		must(t, ed.AddInputAction("jump"))
		for _, n := range names {
			must(t, ed.AddInputContext(project.InputContext{Name: n, Actions: []project.Action{{Name: "jump"}}}))
		}
	}, func(p *project.File) int { return len(p.Input.Contexts) }, "input-tab-contexts")
	projectCase("autoload scene", `project-settings-scene-.*-remove.*`, editor.SettingsPageProject, func(t *testing.T, ed *editor.Editor) {
		for _, n := range names {
			must(t, ed.AddProjectAutoloadScene(n, "scenes/other.scene.yaml"))
		}
	}, func(p *project.File) int { return len(p.Autoload.Scenes) }, "project-settings-tab-autoload")
	projectCase("autoload resource", `project-settings-resource-.*-remove.*`, editor.SettingsPageProject, func(t *testing.T, ed *editor.Editor) {
		for _, n := range names {
			must(t, ed.AddProjectAutoloadResource(n, "scenes/other.scene.yaml"))
		}
	}, func(p *project.File) int { return len(p.Autoload.Resources) }, "project-settings-tab-autoload")
	projectCase("physics layer", `project-settings-physics-layer-remove-.*`, editor.SettingsPageProject, func(t *testing.T, ed *editor.Editor) {
		for i, n := range names {
			must(t, ed.AddProjectPhysicsLayer(n, i))
		}
	}, func(p *project.File) int { return len(p.Physics.Layers) }, "project-settings-tab-physics")

	// Brief.
	briefCase := func(name, button string, fill func(ed *editor.Editor) []error, count func(b *project.Brief) int) {
		add("brief "+name, button, func(t *testing.T) (*nsgotest.App, func() int) {
			ed, _ := openTestProject(t)
			must(t, fill(ed)...)
			app := startRepeatEnter(t, ed)
			app.Post(ed.OpenBriefSettings)
			app.Settle()
			return app, func() int { return count(ed.Brief()) }
		})
	}
	briefCase("genre", `brief-genre-remove-.*`, func(ed *editor.Editor) []error {
		return []error{ed.AddBriefGenre("puzzle"), ed.AddBriefGenre("2D platformer"), ed.AddBriefGenre("idle")}
	}, func(b *project.Brief) int { return len(b.Genre) })
	briefCase("platform", `brief-platform-remove-.*`, func(ed *editor.Editor) []error {
		return []error{ed.AddBriefPlatform("desktop"), ed.AddBriefPlatform("mobile"), ed.AddBriefPlatform("web")}
	}, func(b *project.Brief) int { return len(b.Platforms) })
	briefCase("playtest target", `brief-target-remove-.*`, func(ed *editor.Editor) []error {
		var errs []error
		for i := range 3 {
			lo := float64(i)
			// One metric in three scenes.
			errs = append(errs, ed.AddBriefPlaytestTarget(project.BriefPlaytestTarget{Metric: "deaths", Scene: fmt.Sprintf("floor_%d", i), Min: &lo}))
		}
		return errs
	}, func(b *project.Brief) int { return len(b.Feel.Targets) })

	add("behavior tree blackboard key", `bt-bb-del-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed := newTestEditor(t)
		must(t, ed.OpenBehaviorTreeYAML([]byte("version: 1\nname: T\nroot:\n  type: wait\n  duration: 1s\n")))
		for _, n := range names {
			must(t, ed.AddBTBlackboardKey(ai.BTBlackboardKeyDoc{Key: n, Type: ai.BBTypeBool}))
		}
		return startRepeatEnter(t, ed), func() int { return len(ed.BehaviorTree().Blackboard) }
	})
	add("data table row", `datatable-row-.*-delete.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		dir := writeEditorProject(t)
		must(t, os.MkdirAll(filepath.Join(dir, "data"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "data", "enemies.yaml"), []byte("version: 1\nrows: []\n"), 0o644))
		ed, err := editor.New(nil, testResolver())
		must(t, err)
		t.Cleanup(ed.WaitForProblems)
		must(t, editor.RegisterDataTableType[testEnemyRow](ed, "data/*.yaml"), ed.OpenProject(dir), ed.OpenDataTableProjectFile("data/enemies.yaml"))
		for range 3 {
			_, err := ed.AddDataTableRow([]datatable.Cell(nil)...)
			must(t, err)
		}
		return startRepeatEnter(t, ed), func() int { return ed.DataTable().RowCount() }
	})

	// Particles: every item of a list is equal, so nothing but its place tells it apart.
	particleCase := func(name, button string, fill func(ed *editor.Editor) error, count func(ed *editor.Editor) int) {
		add("particles "+name, button, func(t *testing.T) (*nsgotest.App, func() int) {
			ed, err := editor.New(nil, sceneformat.AtlasMap{"fx": testParticleAtlas()})
			must(t, err, ed.NewParticleEmitter())
			for range 3 {
				must(t, fill(ed))
			}
			return startRepeatEnter(t, ed), func() int { return count(ed) }
		})
	}
	particleCase("burst", `particles-burst-remove-.*`, func(ed *editor.Editor) error {
		return ed.AddParticleBurst(particles.Burst{Count: 4, Cycles: 1})
	}, func(ed *editor.Editor) int { return len(ed.ParticleActiveConfig().Bursts) })
	particleCase("collider", `particles-collider-remove-.*`, func(ed *editor.Editor) error {
		return ed.AddParticleCollider(&particles.CircleCollider{Radius: 8})
	}, func(ed *editor.Editor) int {
		switch c := ed.ParticleActiveConfig().Collision.Collider.(type) {
		case nil:
			return 0
		case particles.MultiCollider:
			return len(c)
		}
		return 1
	})
	particleCase("sub-emitter", `particles-sub-remove-.*`, func(ed *editor.Editor) error {
		return ed.AddParticleSubEmitter(particles.SubEmitterRule{Trigger: particles.TriggerOnDeath, BurstCount: 2, Config: particles.Config{LifetimeMin: time.Second, LifetimeMax: time.Second, MaxParticles: 8}})
	}, func(ed *editor.Editor) int { return len(ed.ParticleActiveConfig().SubEmitters) })

	particle3DCase := func(name, button, tab string, fill func(ed *editor.Editor) error, count func(ed *editor.Editor) int) {
		add("particles3d "+name, button, func(t *testing.T) (*nsgotest.App, func() int) {
			ed := newTestEditor(t)
			must(t, ed.NewParticles3D())
			for range 3 {
				must(t, fill(ed))
			}
			return startRepeatEnter(t, ed, "particles3d-tab-"+tab), func() int { return count(ed) }
		})
	}
	particle3DCase("burst", `particles3d-burst-remove-.*`, "bursts", func(ed *editor.Editor) error {
		return ed.AddParticles3DBurst(particles.Burst{Count: 4, Cycles: 1})
	}, func(ed *editor.Editor) int { return len(ed.Particles3DBursts()) })
	particle3DCase("attractor", `particles3d-att-remove-.*`, "forces", func(ed *editor.Editor) error {
		return ed.AddParticles3DAttractor(particles.SphereAttractor3D(math3d.Vec3{Y: 1.5}, 2.5, 4, 1))
	}, func(ed *editor.Editor) int { return len(ed.Particles3DActiveConfig().Attractors) })
	particle3DCase("collider", `particles3d-col-remove-.*`, "forces", func(ed *editor.Editor) error {
		return ed.AddParticles3DCollider(particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3{Y: 1}, 0.5, 0.2))
	}, func(ed *editor.Editor) int { return len(ed.Particles3DActiveConfig().Colliders) })
	particle3DCase("draw pass", `particles3d-dp-remove-.*`, "render", func(ed *editor.Editor) error {
		return ed.AddParticles3DDrawPass(particles.DrawPass3D{Kind: particles.DrawPass3DQuad})
	}, func(ed *editor.Editor) int { return len(ed.Particles3DActiveConfig().DrawPasses) })
	particle3DCase("sub-emitter", `particles3d-sub-remove-.*`, "subs", func(ed *editor.Editor) error {
		return ed.AddParticles3DSubEmitter(particles.SubEmitterRule3D{Mode: particles.SubEmitterAtEnd, Amount: 4})
	}, func(ed *editor.Editor) int { return len(ed.Particles3DActiveConfig().SubEmitters) })

	// Permissions.
	add("permission rule", `perm-rule-.*-remove.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, _ := openTestProject(t)
		ed.OpenPermissionsSettings(-1)
		return startRepeatEnter(t, ed), func() int { return len(ed.Permissions().Rules) }
	})
	for _, action := range []string{"reject", "confirm"} {
		add("held permission "+action, `perm-held-`+action+`-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
			ed, dir := openTestProject(t)
			strict := editor.DefaultPermissions()
			for i := range strict.Rules {
				strict.Rules[i].Decision = editor.PermissionDeny
			}
			must(t, ed.SetPermissions(strict))
			pulled := strict.Clone()
			for i := range 3 {
				pulled.Rules[i].Decision = editor.PermissionAllow
			}
			must(t, editor.SavePermissions(editor.PermissionsFilePath(dir), &pulled))
			ed.PollDiskChanges()
			ed.OpenPermissionsSettings(-1)
			return startRepeatEnter(t, ed), func() int { return len(ed.HeldPermissionLoosenings()) }
		})
	}

	// Problems.
	problemEditor := func(t *testing.T) (*editor.Editor, *nsgotest.App) {
		dir := t.TempDir()
		// One problem in each scene: applying a fix makes the other fixes of its file stale.
		writeFixtureFiles(t, dir, map[string]string{
			project.FileName:         fixtureProjectYAML,
			project.NSGoFileName:     fixtureNSGoYAML,
			"art/actors.json":        fixtureAtlasJSON,
			"scenes/room.scene.yaml": fixtureBrokenFrameScene,
			"scenes/hall.scene.yaml": fixtureBrokenFrameScene,
			"scenes/yard.scene.yaml": fixtureBrokenFrameScene,
		}, map[string][]byte{"art/actors.png": encodeTestPNG(t, 32, 16)})
		ed, err := editor.New(nil, testResolver())
		must(t, err)
		t.Cleanup(ed.WaitForProblems)
		app := startRepeatEnter(t, ed)
		app.Post(func() {
			if err := ed.OpenProject(dir); err != nil {
				t.Error(err)
			}
		})
		app.WaitUntil(10*time.Second, func() bool { return !ed.CheckingProblems() && ed.ProblemCount() >= 3 })
		app.Settle()
		return ed, app
	}
	add("ignore problem", `problems-row-ignore-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, app := problemEditor(t)
		return app, func() int { return ed.ProblemCount() }
	})
	add("ignore problem with a proposed fix", `problem-fix-ignore`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, app := problemEditor(t)
		proposeFrameFixes(t, ed, app)
		return app, func() int { return ed.ProblemCount() }
	})
	add("apply proposed fix", `problem-fix-apply`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, app := problemEditor(t)
		proposeFrameFixes(t, ed, app)
		return app, func() int { return len(ed.ProposedFixes()) }
	})

	add("remote live change", `remote-change-revert-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		fg, doc := newFixtureRemoteGame(t)
		ed, err := editor.New(doc, testResolver())
		must(t, err)
		ed.RemoteRefreshInterval = time.Hour
		t.Cleanup(func() { _ = ed.Close() })
		app := startRepeatEnter(t, ed)
		must(t, ed.ConnectRemote(context.Background(), fg.startInMemoryServer(t)))
		knight := gamemcp.FormatEntityRef(fg.knight)
		must(t,
			ed.SetRemoteComponentValue(knight, "motion", map[string]any{"speed": 25.0}, false),
			ed.SetRemoteComponentValue(knight, "jump", map[string]any{"jump_speed": 460.0}, false),
			ed.SetRemoteComponentValue(knight, "transform2d", map[string]any{"x": 5.0}, false),
		)
		app.Settle()
		return app, func() int { return len(ed.RemoteLiveChanges()) }
	})

	add("missing recent project", `start-recent-remove-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, err := editor.NewDemo()
		must(t, err, ed.SetRecentProjectsPath(filepath.Join(t.TempDir(), "recent.yaml")))
		for i := range 3 {
			// One name in three folders.
			must(t, ed.RecordRecentProject("Demo", filepath.Join(t.TempDir(), fmt.Sprint(i))))
		}
		ed.SetStartScreenOpen(true)
		return startRepeatEnter(t, ed), func() int { return len(ed.RecentProjects()) }
	})

	// Tileset.
	tilesetCase := func(name, button string, tab editor.TilesetEditorTab, fill func(ed *editor.Editor) error, count func(ed *editor.Editor) int) {
		add("tileset "+name, button, func(t *testing.T) (*nsgotest.App, func() int) {
			ed := newTestEditor(t)
			ed.SetActiveLayer("floor")
			ed.SetTool(editor.ToolPaintTile)
			must(t, ed.OpenTilesetYAML("tiles", []byte("version: 1\nname: tiles\ntileWidth: 16\ntileHeight: 16\nimage: tiles.png\ncolumns: 4\ntileCount: 4\n")))
			ed.SetTilesetTab(tab)
			ed.SetTilesetSelectedTile(0)
			for range 3 {
				must(t, fill(ed))
			}
			return startRepeatEnter(t, ed), func() int { return count(ed) }
		})
	}
	tilesetCase("collision shape", `tileset-shape-remove-.*`, editor.TilesetTabCollision, func(ed *editor.Editor) error {
		return ed.AddTilesetTileShape(0, tilemap.TileShapeDoc{Kind: "rect", Width: 8, Height: 8})
	}, func(ed *editor.Editor) int { info, _ := ed.TilesetTileInfo(0); return len(info.Shapes) })
	tilesetCase("animation frame", `tileset-anim-remove-.*`, editor.TilesetTabAnimation, func(ed *editor.Editor) error {
		return ed.AddTilesetTileAnimFrame(0, tilemap.TileFrameDoc{Tile: 1, Duration: 100 * time.Millisecond})
	}, func(ed *editor.Editor) int { info, _ := ed.TilesetTileInfo(0); return len(info.Animation) })

	add("scene tab", `scene-tab-close-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, dir := openTestProject(t)
		must(t, os.WriteFile(filepath.Join(dir, "scenes", "third.scene.yaml"), []byte("version: 1\nname: Third\nvirtualWidth: 320\nvirtualHeight: 180\nlayers:\n  - name: main\n"), 0o644))
		must(t, ed.OpenScene("scenes/other.scene.yaml"), ed.OpenScene("scenes/third.scene.yaml"))
		return startRepeatEnter(t, ed), ed.TabCount
	})

	// Found beside the reported places.
	add("connection", `inspector-conn-out-.*-remove.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed := newTestEditor(t)
		conn := sceneformat.ConnectionDoc{From: "hero", Event: "pressed", To: "hero", Handler: "open"}
		ed.Doc.Connections = []sceneformat.ConnectionDoc{conn, conn, conn}
		ed.SelectObject("hero")
		return startRepeatEnter(t, ed), func() int { return len(ed.Doc.Connections) }
	})
	add("path point", `inspector-path3d-remove-pt.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, id := newPath3DTestEditor(t, false)
		_, err := ed.AddPath3DPoint(id)
		must(t, err)
		ed.SetViewMode(editor.ViewMode2D)
		ed.SelectObject(id)
		return startRepeatEnter(t, ed), func() int { o, _ := ed.FindResolvedObject(id); return len(o.Path3D.Points) }
	})
	for selected := 1; selected <= 3; selected += 2 {
		add(fmt.Sprintf("sketch mark %d", selected), `sketch-mark-delete.*`, func(t *testing.T) (*nsgotest.App, func() int) {
			ed := newSketchTestEditor(t)
			ed.SetSketchActive(true)
			for i := range 3 {
				ed.AddSketchBox(float32(40+60*i), 40, 30, 30, "box")
			}
			ed.SelectSketchMark(selected)
			return startRepeatEnter(t, ed), func() int { return len(ed.SketchMarks()) }
		})
	}
	for _, tk := range []struct {
		action string
		state  editor.TaskState
	}{{"dismiss", editor.TaskFailed}, {"cancel", editor.TaskQueued}} {
		add("task "+tk.action, `tasks-detail-`+tk.action, func(t *testing.T) (*nsgotest.App, func() int) {
			ed, err := editor.New(newTasksTestScene(), nil)
			must(t, err)
			for i := range 3 {
				_, err := ed.SubmitTask(editor.TaskRequest{ID: fmt.Sprintf("t%d", i), Title: "Fix the door", StartMode: editor.TaskStartParallel, InitialState: tk.state})
				must(t, err)
			}
			ed.SetTasksPanelOpen(true)
			return startRepeatEnter(t, ed), func() int {
				n := 0
				for _, task := range ed.Tasks() {
					if !task.Dismissed && (task.State == editor.TaskFailed || task.State == editor.TaskQueued || task.State == editor.TaskRunning) {
						n++
					}
				}
				return n
			}
		})
	}
	add("disk conflict", `disk-conflict-keep`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed, dir := openTestProject(t)
		ed.AutoSaveDelay = time.Hour
		must(t, ed.MoveObject("hero", 55, 66), ed.EditProject("rename", func(f *project.File) { f.Name = "Mine" }))
		theirs := ed.Project.Clone()
		theirs.Name = "Theirs"
		projectBytes, err := project.Encode(theirs)
		must(t, err)
		scene := testSceneDoc()
		scene.Layers[1].Objects[0].X = 222
		sceneBytes, err := sceneformat.Encode(scene)
		must(t, err,
			os.WriteFile(filepath.Join(dir, project.FileName), projectBytes, 0o644),
			os.WriteFile(filepath.Join(dir, "scenes", "room.yaml"), sceneBytes, 0o644))
		ed.PollDiskChanges()
		return startRepeatEnter(t, ed), func() int { return len(ed.DiskConflicts()) }
	})
	add("composer chip", `agent-chip-remove-.*`, func(t *testing.T) (*nsgotest.App, func() int) {
		ed := agentEditor(t)
		app := startRepeatEnter(t, ed)
		for _, id := range names {
			ed.Doc.Layers[0].Objects = append(ed.Doc.Layers[0].Objects, sceneformat.ObjectDoc{ID: id})
			_, err := ed.AttachObjectChip(id)
			must(t, err)
		}
		app.Settle()
		return app, func() int { return len(ed.ComposerChips()) }
	})
	return cases
}

// proposeFrameFixes stages a fix for each of the editor's problems.
func proposeFrameFixes(t *testing.T, ed *editor.Editor, app *nsgotest.App) {
	t.Helper()
	app.Post(func() {
		for _, prob := range ed.Problems() {
			if _, err := ed.ProposeProblemFix(prob, "The frame was renamed.", editor.ProblemFixEdit{Kind: editor.FixKindSetSprite, ObjectID: prob.Object, Atlas: "actors", Frame: "slime"}); err != nil {
				t.Error(err)
			}
		}
	})
	app.Settle()
}
