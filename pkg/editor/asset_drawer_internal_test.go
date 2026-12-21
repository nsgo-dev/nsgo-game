package editor

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeInternalTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 0x3B, G: 0x7B, B: 0xFF, A: 0xFF})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeInternalTestWAV(sampleRate int, frames int) []byte {
	dataSize := frames * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	for range frames {
		_ = binary.Write(&buf, binary.LittleEndian, int16(8000))
	}
	return buf.Bytes()
}

func TestAssetDrawerDragAndFrameTicksAvoidRemountAndDiskIO(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.yaml", []byte(`version: 2
name: CachePerf
id: dev.nsgo.cacheperf
appVersion: 0.1.0
window:
  width: 640
  height: 360
assets:
  textures:
    - in: art/hero.png
      out: built/hero.ktx2
    - in: art/coin.png
      out: built/coin.ktx2
  audio:
    - in: audio/jump.wav
      out: built/jump.ogg
autoload:
  mainScene: main
  scenes:
    - name: main
      path: scenes/main.scene.yaml
`))
	write("scenes/main.scene.yaml", []byte(`version: 2
layers:
  - name: Actors
    objects: []
`))
	// 32x16 sheet with 16x16 slice sidecar so hero.png has a 2-frame playable clip.
	write("art/hero.png", makeInternalTestPNG(t, 32, 16))
	write("art/hero.png.import.yaml", []byte("version: 1\nimage:\n  filter: nearest\n  slice:\n    width: 16\n    height: 16\n"))
	write("art/coin.png", makeInternalTestPNG(t, 16, 16))
	write("audio/jump.wav", makeInternalTestWAV(22050, 256))

	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SetLeftRailMode(LeftRailAssets)
	ed.SelectAssetPath("art/hero.png")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return EditorView(cx, ed)
	}, nsgotest.Size(1280, 720))
	app.Settle()
	ed.WaitAssetThumbnails()
	app.Settle()

	readsBefore := ed.assetDrawer.importDiskReads
	railBefore := ed.assetDrawerRailKey()
	inspBefore := ed.assetDrawerInspectorKey()
	prevBefore := ed.assetDrawerPreviewKey()
	if readsBefore == 0 {
		t.Fatal("expected initial AssetInspectorView mount to inspect import settings once")
	}

	// Simulate 20 drag-move events (60 Hz drag path): zero extra import disk reads and zero rail/drawer/inspector key changes.
	app.Post(func() {
		if err := ed.BeginAssetDrag("art/coin.png"); err != nil {
			t.Errorf("BeginAssetDrag: %v", err)
			return
		}
		for i := range 20 {
			ed.UpdateAssetDrag(float32(100+i*4), float32(80+i*2))
		}
	})
	app.Settle()
	if ed.assetDrawer.importDiskReads != readsBefore {
		t.Fatalf("drag moves triggered %d extra InspectAssetImport disk reads", ed.assetDrawer.importDiskReads-readsBefore)
	}
	if ed.assetDrawerRailKey() != railBefore || ed.assetDrawerInspectorKey() != inspBefore || ed.assetDrawerPreviewKey() != prevBefore {
		t.Fatal("drag moves invalidated rail/inspector/preview memo keys")
	}
	app.Post(func() { ed.CancelAssetDrag() })
	app.Settle()

	// Simulate 5 clip frame-step ticks (8 Hz playback path): zero extra import disk reads and zero rail/inspector key changes.
	app.Post(func() {
		for range 5 {
			ed.StepAssetPreviewFrame(1)
		}
	})
	app.Settle()
	if ed.assetDrawer.importDiskReads != readsBefore {
		t.Fatalf("frame ticks triggered %d extra InspectAssetImport disk reads", ed.assetDrawer.importDiskReads-readsBefore)
	}
	if ed.assetDrawerRailKey() != railBefore || ed.assetDrawerInspectorKey() != inspBefore {
		t.Fatal("frame ticks invalidated rail or outer inspector memo keys")
	}
	if ed.assetDrawerPreviewKey() == prevBefore {
		t.Fatal("expected frame ticks to advance preview key")
	}

	// Switching selected asset stops active clip preview loop.
	app.Post(func() {
		ed.SetAssetPreviewPlaying(true)
		ed.SelectAssetPath("audio/jump.wav")
	})
	app.Settle()
	if ed.AssetPreviewPlaying() {
		t.Fatal("SelectAssetPath did not stop clip preview playback")
	}

	// Evict removed files from thumbMap and audioCache on refresh.
	if _, ok := ed.assetDrawer.thumbMap["art/coin.png"]; !ok {
		t.Fatal("expected art/coin.png in thumbMap")
	}
	if _, ok := ed.assetDrawer.audioCache["audio/jump.wav"]; !ok {
		t.Fatal("expected audio/jump.wav in audioCache")
	}
	if err := os.Remove(filepath.Join(dir, "art/coin.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "audio/jump.wav")); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { ed.RefreshAssetDrawer() })
	app.Settle()
	_ = ed.AssetDrawerSnapshot()
	if _, ok := ed.assetDrawer.thumbMap["art/coin.png"]; ok {
		t.Fatal("removed art/coin.png was not evicted from thumbMap")
	}
	if _, ok := ed.assetDrawer.audioCache["audio/jump.wav"]; ok {
		t.Fatal("removed audio/jump.wav was not evicted from audioCache")
	}
}

func TestDecodeWAVPreviewRejectsOverflowChunkSize(t *testing.T) {
	// Crafted RIFF/WAVE header with 0xFFFFFFFF chunk size (must not wrap or panic on 32-bit/64-bit).
	data := make([]byte, 64)
	copy(data[0:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], 56)
	copy(data[8:12], "WAVE")
	copy(data[12:16], "fmt ")
	binary.LittleEndian.PutUint32(data[16:20], 0xFFFFFFFF)
	if _, _, _, _, ok := decodeWAVPreview(data, 48); ok {
		t.Fatal("decodeWAVPreview accepted malformed 0xFFFFFFFF chunk size")
	}

	// Also verify activePreviewFrameInterval honors clip.FrameMS.
	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := ed.activePreviewFrameInterval(); got != 120*time.Millisecond {
		t.Fatalf("default activePreviewFrameInterval = %v, want 120ms", got)
	}
}

func TestAssetDrawerThumbCompletionPatchesWithoutRescan(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.yaml", []byte("version: 2\nname: PatchTest\nid: dev.nsgo.patchtest\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"))
	write("art/a.png", makeInternalTestPNG(t, 16, 16))
	write("art/b.png", makeInternalTestPNG(t, 24, 24))
	write("art/c.png", makeInternalTestPNG(t, 32, 32))

	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	// First snapshot triggers 1 catalog scan and queues off-thread thumbnails.
	_ = ed.AssetDrawerSnapshot()
	scansAfterFirst := ed.assetDrawer.catalogScans
	if scansAfterFirst != 1 {
		t.Fatalf("catalogScans after initial snapshot = %d, want 1", scansAfterFirst)
	}

	// Wait for all thumbnails to complete and take another snapshot: must patch in-memory with ZERO extra scans!
	ed.WaitAssetThumbnails()
	snap := ed.AssetDrawerSnapshot()
	if ed.assetDrawer.catalogScans != scansAfterFirst {
		t.Fatalf("thumbnail completions triggered %d extra refs.Scan/WalkDir scans, want 0", ed.assetDrawer.catalogScans-scansAfterFirst)
	}
	if len(snap.AllItems) != 3 {
		t.Fatalf("AllItems = %d, want 3", len(snap.AllItems))
	}
	for _, it := range snap.AllItems {
		if it.Image.Pixels == nil || it.ImageWidth <= 0 {
			t.Errorf("%s not patched with thumbnail pixels/dims after WaitAssetThumbnails", it.Path)
		}
	}
}

// TestAssetDrawerThumbnailsKeepControlsMounted guards presses against thumbnails and live preview frames finishing off the UI goroutine: each event of a press settles what the workers posted, so controls rebuilt in between lose the press.
func TestAssetDrawerThumbnailsKeepControlsMounted(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.yaml", []byte("version: 2\nname: ThumbMount\nid: dev.nsgo.thumbmount\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"))
	write("art/a.png", makeInternalTestPNG(t, 16, 16))
	write("art/b.png", makeInternalTestPNG(t, 24, 24))
	write("audio/c.wav", makeInternalTestWAV(22050, 2205))

	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SetLeftRailMode(LeftRailAssets)
	ed.SelectAssetPath("art/b.png")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return EditorView(cx, ed)
	}, nsgotest.Size(1280, 720))
	app.Settle()

	// Other assets' thumbnails leave the rail and the cards in place.
	selectors := []string{"id:asset-folder-all", "id:asset-filter-unused", "id:asset-card-art-a-png", "id:asset-card-art-b-png"}
	ids := make(map[string]any, len(selectors)+1)
	for _, sel := range selectors {
		ids[sel] = app.Find(sel).ID
	}
	ed.WaitAssetThumbnails()
	app.Settle()

	// The inspector rebuilds for the selected asset's own thumbnail only; report one more finishing as the thumbnail service does, so this runs whether or not the real ones finished during the first Settle.
	selectors = append(selectors, "id:asset-preview-box")
	ids["id:asset-preview-box"] = app.Find("id:asset-preview-box").ID
	app.Post(func() {
		ed.thumbReadyRev.Add(1)
		ed.notify()
	})
	app.Settle()

	for _, sel := range selectors {
		if got := app.Find(sel).ID; got != ids[sel] {
			t.Errorf("%s was rebuilt when thumbnails finished: view %v, was %v", sel, got, ids[sel])
		}
	}
	if got, want := app.Find("id:asset-card-art-a-png").Props.Label, "a.png, 16 × 16"; got != want {
		t.Errorf("card label after its thumbnail finished = %q, want %q", got, want)
	}
	if got, want := app.Find("id:asset-preview-dims").Text, "24 × 24"; got != want {
		t.Errorf("inspector dims after the selected thumbnail finished = %q, want %q", got, want)
	}

	// A finished live preview frame redraws only the preview's image layer, not its play button.
	app.Post(func() { ed.SelectAssetPath("audio/c.wav") })
	app.Settle()
	playID := app.Find("id:asset-preview-play").ID
	app.Post(func() {
		ed.assetDrawer.live.readyRev.Add(1)
		ed.notify()
	})
	app.Settle()
	if got := app.Find("id:asset-preview-play").ID; got != playID {
		t.Errorf("asset-preview-play was rebuilt when a live preview frame finished: view %v, was %v", got, playID)
	}
}

// TestAssetDrawerPlaybackTicksKeepControlsMounted guards presses on the preview's controls during clip playback, particle playback and the turntable: each tick changes the frame, the particle time or the orbit angle, which the controls show in place rather than rebuilding.
func TestAssetDrawerPlaybackTicksKeepControlsMounted(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.yaml", []byte("version: 2\nname: TickMount\nid: dev.nsgo.tickmount\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"))
	// 32x16 sheet with a 16x16 slice sidecar, so hero.png has a 2-frame clip.
	write("art/hero.png", makeInternalTestPNG(t, 32, 16))
	write("art/hero.png.import.yaml", []byte("version: 1\nimage:\n  filter: nearest\n  slice:\n    width: 16\n    height: 16\n"))
	write("vfx/sparks.particles.yaml", []byte("version: 1\nrate: 45\nmaxParticles: 64\nlifetimeMin: 400ms\nlifetimeMax: 800ms\nspeedMin: 25\nspeedMax: 75\n"))
	write("materials/clay.material.yaml", []byte("type: material\nversion: 1\nname: Clay\nbaseColor: \"#c96a42\"\nroughness: 0.85\n"))

	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SetLeftRailMode(LeftRailAssets)
	ed.SelectAssetPath("art/hero.png")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return EditorView(cx, ed)
	}, nsgotest.Size(1280, 720))
	app.Settle()
	ed.WaitAssetThumbnails()
	app.Settle()

	// tick runs step three times, as the playback loop does, and requires the views selectors name to stay mounted and the view text names to change in place.
	tick := func(name, textSel string, selectors []string, step func()) {
		t.Helper()
		ids := make(map[string]any, len(selectors))
		for _, sel := range selectors {
			ids[sel] = app.Find(sel).ID
		}
		before := ""
		if textSel != "" {
			before = app.Find(textSel).Text
		}
		for range 3 {
			app.Post(step)
			app.Settle()
		}
		for _, sel := range selectors {
			if got := app.Find(sel).ID; got != ids[sel] {
				t.Errorf("%s: %s was rebuilt by a tick: view %v, was %v", name, sel, got, ids[sel])
			}
		}
		if textSel != "" {
			if after := app.Find(textSel).Text; after == before {
				t.Errorf("%s: %s stayed %q across ticks", name, textSel, after)
			}
		}
	}

	tick("clip", "id:asset-frame-label", []string{"id:asset-clip-sheet", "id:asset-frame-prev", "id:asset-frame-0", "id:asset-frame-next", "id:asset-preview-play"}, func() {
		ed.StepAssetPreviewFrame(1)
	})

	app.Post(func() { ed.SelectAssetPath("vfx/sparks.particles.yaml") })
	app.Settle()
	tick("particles", "id:asset-particle-time-label", []string{"id:asset-particle-reset", "id:asset-particle-scrub-next", "id:asset-particle-scrub-0", "id:asset-preview-play"}, func() {
		ed.StepAssetParticlePreview(100 * time.Millisecond)
	})

	app.Post(func() {
		ed.SelectAssetPath("materials/clay.material.yaml")
		ed.SetAssetPreviewTurntable(true)
	})
	app.Settle()
	tick("turntable", "", []string{"id:asset-preview-turntable", "id:asset-preview-orbit-reset"}, func() {
		ed.OrbitAssetPreview(0.1, 0)
	})
}
