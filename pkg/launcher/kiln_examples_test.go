package launcher

import (
	"bytes"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/launcher/launcherassets"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// useTempKilnCache materializes Kiln examples under a per-test temporary directory instead of the real user cache, and forgets which directories were already synced.
func useTempKilnCache(t *testing.T) {
	t.Helper()
	kilnMaterializeMu.Lock()
	prevBase, prevSynced := kilnExamplesCacheBase, kilnMaterializedDir
	kilnExamplesCacheBase, kilnMaterializedDir = t.TempDir(), map[string]bool{}
	kilnMaterializeMu.Unlock()
	t.Cleanup(func() {
		kilnMaterializeMu.Lock()
		kilnExamplesCacheBase, kilnMaterializedDir = prevBase, prevSynced
		kilnMaterializeMu.Unlock()
	})
}

func TestKilnBuiltInExamplesAssetsAndLoading(t *testing.T) {
	useTempKilnCache(t)
	examples := DefaultKilnExamples()
	if len(examples) != 9 {
		t.Fatalf("expected 9 built-in Kiln examples, got %d", len(examples))
	}

	if mode := os.Getenv("UPDATE_KILN_THUMBS"); mode != "" {
		for _, ex := range examples {
			dst := filepath.Join("launcherassets", "kiln", ex.ID+".jpg")
			if mode == "missing" {
				if _, err := os.Stat(dst); err == nil {
					continue
				}
			} else if mode != "1" && mode != ex.ID {
				continue
			}
			img, err := renderKilnExampleImage(ex.ID, 640, 360)
			if err != nil {
				t.Fatalf("renderKilnExampleImage(%q) failed: %v", ex.ID, err)
			}
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
				t.Fatalf("encode %s jpeg: %v", ex.ID, err)
			}
			if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
				t.Fatalf("write %s: %v", dst, err)
			}
			t.Logf("rendered real 3D thumbnail %s (%d bytes)", dst, buf.Len())
		}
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

		start := time.Now()
		if err := l.OpenKilnExample(ex.ID); err != nil {
			t.Fatalf("OpenKilnExample(%q) failed: %v", ex.ID, err)
		}
		coldDur := time.Since(start)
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
		s3d := l.KilnScene3D()
		if s3d == nil || s3d.built == nil || s3d.triCount == 0 {
			t.Fatalf("example %q did not compile into a real 3D scenemodel.Built (s3d=%v)", ex.ID, s3d)
		}
		if s3d.clayBuilt == nil {
			t.Fatalf("example %q missing clay clone for Clay shading", ex.ID)
		}
		t.Logf("example %q: cold=%v tris=%d meshes=%d", ex.ID, coldDur, s3d.triCount, s3d.meshCount)
		if ex.ID == "lantern-shrine" {
			for _, dr := range s3d.built.Drawables {
				for _, p := range dr.Parts {
					if tx := p.Material.BaseColorTexture; tx != nil {
						if tx.KTX2 != nil {
							t.Fatalf("lantern-shrine texture %q still has KTX2 != nil after decode", tx.Name)
						}
						if tx.Image == nil {
							t.Fatalf("lantern-shrine texture %q has nil Image", tx.Name)
						}
					}
				}
			}
		}
		if _, err := os.Stat(expandHome(ks.ScenePath)); err != nil {
			t.Fatalf("materialized scene file %q missing on disk: %v", ks.ScenePath, err)
		}
		cs := findKilnCutsceneForScene(expandHome(ks.ScenePath))
		if cs == "" {
			t.Fatalf("example %q missing companion .cutscene.yaml beside %s", ex.ID, ks.ScenePath)
		}
		csRaw, rerr := os.ReadFile(cs)
		if rerr != nil {
			t.Fatalf("read cutscene %s: %v", cs, rerr)
		}
		if _, perr := cutscene.Parse(csRaw); perr != nil {
			t.Fatalf("example %q cutscene %s failed cutscene.Parse: %v", ex.ID, cs, perr)
		}
		var framesCmd string
		for _, out := range ks.Outputs {
			if out.ID == "frames" {
				framesCmd = out.Command
				break
			}
		}
		if !bytes.Contains([]byte(framesCmd), []byte("-anim "+ex.ID+".cutscene.yaml")) {
			t.Fatalf("example %q frames command %q missing -anim %s.cutscene.yaml", ex.ID, framesCmd, ex.ID)
		}

		// Re-opening must hit the in-memory scene cache and reuse the same gen.
		warmStart := time.Now()
		if err := l.OpenKilnExample(ex.ID); err != nil {
			t.Fatalf("cached OpenKilnExample(%q) failed: %v", ex.ID, err)
		}
		warmDur := time.Since(warmStart)
		if s3d2 := l.KilnScene3D(); s3d2 != s3d || s3d2.gen != s3d.gen {
			t.Fatalf("example %q did not reuse cached kilnScene3D", ex.ID)
		}
		t.Logf("example %q: warm=%v", ex.ID, warmDur)
	}

	// Verify continuous orbit drag & wheel zoom do not fire global UI notifications after mode switch.
	// The launcher notifies from its loading goroutines too (OpenKilnExampleAsync below), so the count is atomic.
	var notifies atomic.Int32
	unsub := l.Subscribe(func() { notifies.Add(1) })
	defer unsub()
	l.OrbitKilnDrag(12, -4) // transitions camera "scene" -> "orbit" (1 notify)
	if n := notifies.Load(); n != 1 {
		t.Fatalf("expected 1 global notify on initial orbit mode transition, got %d", n)
	}
	l.OrbitKilnDrag(18, 6)
	l.OrbitKilnDrag(-9, 3)
	l.ZoomKiln(120)
	l.ZoomKiln(-80)
	if n := notifies.Load(); n != 1 {
		t.Fatalf("expected continuous OrbitKilnDrag/ZoomKiln to avoid global notifies, got %d", n)
	}

	// Verify async open completes cleanly (both cold after clearing cache and warm).
	kilnSceneCacheMu.Lock()
	clear(kilnSceneCache)
	kilnSceneCacheMu.Unlock()
	l.CloseKilnScene()
	l.OpenKilnExampleAsync("boombox")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ks := l.Kiln()
		if ks.HasScene && !ks.Loading && ks.ExampleID == "boombox" && l.KilnScene3D() != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	ksAsync := l.Kiln()
	if !ksAsync.HasScene || ksAsync.Loading || ksAsync.ExampleID != "boombox" {
		t.Fatalf("OpenKilnExampleAsync did not finish cleanly: %+v", ksAsync)
	}

	l.CloseKilnScene()
	after := l.Kiln()
	if after.HasScene || after.Loading || after.ExampleID != "" || after.ScenePath != "" {
		t.Fatalf("CloseKilnScene did not clear active scene: %+v", after)
	}
}

// TestKilnExampleModelsAreCredited keeps every bundled third-party model shipped with its license: each model directory carries the upstream LICENSE.md, and CREDITS.md names every model directory and file.
func TestKilnExampleModelsAreCredited(t *testing.T) {
	assets := launcherassets.FS()
	credits, err := fs.ReadFile(assets, "CREDITS.md")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(assets, "kiln/models")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := "kiln/models/" + e.Name()
		if !bytes.Contains(credits, []byte("`"+name+"`")) {
			t.Errorf("CREDITS.md does not credit %s", name)
		}
		if !e.IsDir() {
			continue
		}
		if _, err := fs.Stat(assets, name+"/LICENSE.md"); err != nil {
			t.Errorf("%s has no upstream LICENSE.md: %v", name, err)
		}
	}
}

func TestKilnOutputProgressGuardPreviewAndOpen(t *testing.T) {
	useTempKilnCache(t)
	if cur, total, ok := parseKilnFrameProgress("kiln frames: frame-000007.png (7/24) 14 ms"); !ok || cur != 7 || total != 24 {
		t.Fatalf("parseKilnFrameProgress failed: got (%d, %d, %v)", cur, total, ok)
	}

	var revealed string
	var runs int
	started := make(chan struct{})
	release := make(chan struct{})
	l := New(Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: false,
		AsyncHooks:   true,
		Hooks: Hooks{
			RevealPath: func(p string) error {
				revealed = p
				return nil
			},
			RunKiln: func(args []string, logf func(LogLevel, string)) error {
				runs++
				close(started)
				logf(LogError, "kiln frames: frame-000012.png (12/24) 10 ms")
				<-release
				// Write fake output GIF + contact PNG beside the scene so artifact resolution finds them.
				scene := args[len(args)-1]
				outDir := filepath.Join(filepath.Dir(scene), "out", "vintage-lantern-frames")
				_ = os.MkdirAll(outDir, 0o755)
				_ = os.WriteFile(filepath.Join(outDir, "anim.gif"), []byte("GIF89a"), 0o644)
				_ = os.WriteFile(filepath.Join(outDir, "contact.png"), []byte{0x89, 'P', 'N', 'G'}, 0o644)
				return nil
			},
		},
	})
	defer l.Close()

	if err := l.OpenKilnExample("vintage-lantern"); err != nil {
		t.Fatal(err)
	}
	l.RunKilnOutput("frames")
	<-started
	// Second click while running must be ignored (no duplicate spawn).
	l.RunKilnOutput("frames")
	if runs != 1 {
		t.Fatalf("expected duplicate RunKilnOutput click to be ignored, got %d runs", runs)
	}

	// Wait briefly for progress log to be recorded while running.
	deadline := time.Now().Add(2 * time.Second)
	var sawStage string
	for time.Now().Before(deadline) {
		for _, o := range l.Kiln().Outputs {
			if o.ID == "frames" && o.Stage == "12/24" {
				sawStage = o.Stage
				break
			}
		}
		if sawStage != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sawStage != "12/24" {
		t.Fatalf("expected live progress stage 12/24 while running, got %q", sawStage)
	}

	close(release)
	deadline = time.Now().Add(2 * time.Second)
	var doneOut KilnOutput
	for time.Now().Before(deadline) {
		for _, o := range l.Kiln().Outputs {
			if o.ID == "frames" && o.Done {
				doneOut = o
				break
			}
		}
		if doneOut.Done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !doneOut.Done || doneOut.OutputPath == "" || len(doneOut.PreviewData) == 0 {
		t.Fatalf("expected completed KilnOutput with OutputPath and PreviewData, got %+v", doneOut)
	}
	l.OpenKilnOutput("frames")
	if revealed != doneOut.OutputPath {
		t.Fatalf("OpenKilnOutput expected RevealPath(%q), got %q", doneOut.OutputPath, revealed)
	}
}

func TestKilnReal3DViewportVisualAcceptance(t *testing.T) {
	outDir := os.Getenv("KILN_VISUAL_OUT")
	if outDir == "" {
		t.Skip("set KILN_VISUAL_OUT to capture macOS Metal 3D viewport screenshots")
	}
	useTempKilnCache(t)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	l := New(Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: false,
	})
	defer l.Close()
	l.Navigate(ViewKiln)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return LauncherView(cx, l)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	capture := func(name string) {
		app.Settle()
		time.Sleep(350 * time.Millisecond)
		app.Screenshot(filepath.Join(outDir, name))
	}

	capture("01-gallery")
	if err := l.OpenKilnExample("lantern-shrine"); err != nil {
		t.Fatal(err)
	}
	capture("02-lantern-shrine-lit")

	if err := l.OpenKilnExample("boombox"); err != nil {
		t.Fatal(err)
	}
	capture("03-boombox-lit")

	l.SetKilnShading("clay")
	capture("04-boombox-clay")

	l.SetKilnShading("normal")
	capture("05-boombox-normal")

	if err := l.OpenKilnExample("scifi-helmet"); err != nil {
		t.Fatal(err)
	}
	capture("06-scifi-helmet-lit")
}
