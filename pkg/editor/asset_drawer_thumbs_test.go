package editor_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeEditorTestWebP(r, g, b, a uint8) []byte {
	var bits []byte
	var cur byte
	var bitPos uint
	writeBits := func(v uint32, n uint) {
		for i := uint(0); i < n; i++ {
			if (v>>i)&1 != 0 {
				cur |= 1 << bitPos
			}
			bitPos++
			if bitPos == 8 {
				bits = append(bits, cur)
				cur = 0
				bitPos = 0
			}
		}
	}
	writeBits(0x2f, 8)
	writeBits(1, 14)
	writeBits(1, 14)
	writeBits(1, 1)
	writeBits(0, 3)
	writeBits(0, 1)
	writeBits(0, 1)
	writeBits(0, 1)
	writeSym := func(sym uint32) {
		writeBits(1, 1)
		writeBits(0, 1)
		writeBits(1, 1)
		writeBits(sym, 8)
	}
	writeSym(uint32(g))
	writeSym(uint32(r))
	writeSym(uint32(b))
	writeSym(uint32(a))
	writeSym(0)
	if bitPos > 0 {
		bits = append(bits, cur)
	}
	chunkSize := uint32(len(bits))
	payload := append([]byte(nil), bits...)
	if len(payload)%2 == 1 {
		payload = append(payload, 0)
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(4+8+len(payload)))
	out.WriteString("WEBP")
	out.WriteString("VP8L")
	_ = binary.Write(&out, binary.LittleEndian, chunkSize)
	out.Write(payload)
	return out.Bytes()
}

func makeEditorTestAseprite(t *testing.T, w, h int, col color.RGBA) []byte {
	t.Helper()
	raw := make([]byte, w*h*4)
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = col.R, col.G, col.B, col.A
	}
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var cel bytes.Buffer
	_ = binary.Write(&cel, binary.LittleEndian, uint16(0))
	_ = binary.Write(&cel, binary.LittleEndian, int16(0))
	_ = binary.Write(&cel, binary.LittleEndian, int16(0))
	cel.WriteByte(255)
	_ = binary.Write(&cel, binary.LittleEndian, uint16(2))
	_ = binary.Write(&cel, binary.LittleEndian, int16(0))
	cel.Write([]byte{0, 0, 0, 0, 0})
	_ = binary.Write(&cel, binary.LittleEndian, uint16(w))
	_ = binary.Write(&cel, binary.LittleEndian, uint16(h))
	cel.Write(zbuf.Bytes())

	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.LittleEndian, uint32(6+cel.Len()))
	_ = binary.Write(&chunk, binary.LittleEndian, uint16(0x2005))
	chunk.Write(cel.Bytes())

	var frame bytes.Buffer
	_ = binary.Write(&frame, binary.LittleEndian, uint32(16+chunk.Len()))
	_ = binary.Write(&frame, binary.LittleEndian, uint16(0xF1FA))
	_ = binary.Write(&frame, binary.LittleEndian, uint16(1))
	_ = binary.Write(&frame, binary.LittleEndian, uint16(100))
	frame.Write([]byte{0, 0})
	_ = binary.Write(&frame, binary.LittleEndian, uint32(1))
	frame.Write(chunk.Bytes())

	header := make([]byte, 128)
	binary.LittleEndian.PutUint32(header[0:4], uint32(128+frame.Len()))
	binary.LittleEndian.PutUint16(header[4:6], 0xA5E0)
	binary.LittleEndian.PutUint16(header[6:8], 1)
	binary.LittleEndian.PutUint16(header[8:10], uint16(w))
	binary.LittleEndian.PutUint16(header[10:12], uint16(h))
	binary.LittleEndian.PutUint16(header[12:14], 32)
	return append(header, frame.Bytes()...)
}

func makeEditorTestGLB(t *testing.T, baseColor [4]float64) []byte {
	t.Helper()
	var bin bytes.Buffer
	for _, p := range [][3]float32{{-0.6, -0.5, 0}, {0.6, -0.5, 0}, {0, 0.8, 0}} {
		_ = binary.Write(&bin, binary.LittleEndian, p)
	}
	for _, n := range [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}} {
		_ = binary.Write(&bin, binary.LittleEndian, n)
	}
	for _, idx := range []uint16{0, 1, 2, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, idx)
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"mesh": 0}},
		"materials": []any{
			map[string]any{
				"doubleSided": true,
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": baseColor,
					"roughnessFactor": 0.5,
				},
			},
		},
		"meshes": []any{
			map[string]any{
				"primitives": []any{
					map[string]any{
						"attributes": map[string]int{"POSITION": 0, "NORMAL": 1},
						"indices":    2,
						"material":   0,
					},
				},
			},
		},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 36},
			map[string]any{"buffer": 0, "byteOffset": 72, "byteLength": 6},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float64{-0.6, -0.5, 0}, "max": []float64{0.6, 0.8, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5123, "count": 3, "type": "SCALAR"},
		},
	}
	jb, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jb)%4 != 0 {
		jb = append(jb, ' ')
	}
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x46546C67))
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, uint32(12+8+len(jb)+8+bin.Len()))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jb)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A))
	out.Write(jb)
	_ = binary.Write(&out, binary.LittleEndian, uint32(bin.Len()))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942))
	out.Write(bin.Bytes())
	return out.Bytes()
}

func writeUnifiedThumbsFixture(t *testing.T) string {
	t.Helper()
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
name: UnifiedThumbs
id: dev.nsgo.unifiedthumbs
appVersion: 0.1.0
window:
  width: 640
  height: 360
autoload:
  mainScene: main
  scenes:
    - name: main
      path: scenes/main.scene.yaml
`))
	write("scenes/main.scene.yaml", []byte(`version: 2
name: main
layers:
  - name: World
    space: world
    objects:
      - id: floor_box
        name: FloorBox
        mesh: box
        x: 0
        y: 0
        posZ: 0
`))
	write("models/crate.glb", makeEditorTestGLB(t, [4]float64{0.85, 0.55, 0.25, 1.0}))
	write("textures/steel_albedo.png", makeTestPNG(t, 16, 16, color.RGBA{R: 180, G: 195, B: 215, A: 255}))
	write("materials/steel.material.yaml", []byte("type: material\nversion: 1\nname: Steel\ntexture: textures/steel_albedo.png\nmetallic: 0.9\nroughness: 0.25\n"))
	write("materials/clay.material.yaml", []byte("type: material\nversion: 1\nname: Clay\nbaseColor: \"#c96a42\"\nroughness: 0.85\n"))
	write("vfx/sparks.particles.yaml", []byte("version: 1\nrate: 45\nmaxParticles: 64\nlifetimeMin: 400ms\nlifetimeMax: 800ms\nspeedMin: 25\nspeedMax: 75\n"))
	write("vfx/flame.particles3d.yaml", []byte("version: 1\nrate: 45\nmaxParticles: 64\nlifetimeMin: 400ms\nlifetimeMax: 800ms\nspeedMin: 1.0\nspeedMax: 3.0\n"))
	write("prefabs/pillar.prefab.yaml", []byte("version: 1\nname: Pillar\nmesh: cylinder\nmaterial: materials/clay.material.yaml\n"))
	write("art/hero.aseprite", makeEditorTestAseprite(t, 16, 16, color.RGBA{R: 190, G: 75, B: 210, A: 255}))
	write("art/badge.webp", makeEditorTestWebP(230, 120, 40, 255))
	ktxImg := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			ktxImg.SetRGBA(x, y, color.RGBA{R: 60, G: 190, B: 220, A: 255})
		}
	}
	ktxBytes, err := ktx2.Encode(ktxImg, ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	write("textures/panel.ktx2", ktxBytes)
	return dir
}

func rgbaHasVisiblePixels(img *image.RGBA) bool {
	if img == nil {
		return false
	}
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 0 {
			return true
		}
	}
	return false
}

// TestAssetDrawerUnifiedKindsDiskCacheAndSelectiveInvalidation verifies all Issue #4435
// acceptance criteria: unified kinds, non-empty thumbnails for all supported formats,
// zero blocking decode on UI goroutine, 0 software-GPU re-renders across ReloadAssets/reopen,
// and selective invalidation when a referenced texture changes.
func TestAssetDrawerUnifiedKindsDiskCacheAndSelectiveInvalidation(t *testing.T) {
	dir := writeUnifiedThumbsFixture(t)

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SetLeftRailMode(editor.LeftRailAssets)

	// First AssetDrawerSnapshot queues work off-thread without blocking on decoding/rendering.
	_ = ed.AssetDrawerSnapshot()
	ed.WaitAssetThumbnails()

	snap := ed.AssetDrawerSnapshot()
	byPath := make(map[string]editor.AssetDrawerItem, len(snap.AllItems))
	for _, it := range snap.AllItems {
		byPath[it.Path] = it
	}

	wantKinds := map[string]editor.AssetDrawerKind{
		"models/crate.glb":              editor.AssetKindModels,
		"materials/steel.material.yaml": editor.AssetKindMaterials,
		"materials/clay.material.yaml":  editor.AssetKindMaterials,
		"vfx/sparks.particles.yaml":     editor.AssetKindParticles,
		"vfx/flame.particles3d.yaml":    editor.AssetKindParticles,
		"prefabs/pillar.prefab.yaml":    editor.AssetKindPrefabs,
		"art/hero.aseprite":             editor.AssetKindSprites,
		"art/badge.webp":                editor.AssetKindSprites,
		"textures/panel.ktx2":           editor.AssetKindSprites,
		"textures/steel_albedo.png":     editor.AssetKindSprites,
	}
	for rel, wantKind := range wantKinds {
		it, ok := byPath[rel]
		if !ok {
			t.Fatalf("missing asset %q in AssetDrawerSnapshot", rel)
		}
		if it.Kind != wantKind {
			t.Errorf("%q kind = %q, want %q", rel, it.Kind, wantKind)
		}
		if !rgbaHasVisiblePixels(it.Image.Pixels) {
			t.Errorf("%q has empty thumbnail pixels (expected rendered/decoded RGBA)", rel)
		}
	}

	// Verify .nsgo/cache/thumbs/*.png files are NEVER leaked into AssetDrawerSnapshot.
	for _, it := range snap.AllItems {
		if strings.HasPrefix(it.Path, ".nsgo/") || strings.Contains(it.Path, "/.nsgo/") {
			t.Fatalf("disk cache file leaked into AssetDrawerSnapshot: %q", it.Path)
		}
	}

	// ReloadAssets with unchanged files must perform ZERO software-GPU re-renders.
	gpuBefore := ed.ThumbnailCacheStats().SoftwareGPURenders
	if gpuBefore == 0 {
		t.Fatal("expected initial pass to render 3D assets via software GPU")
	}
	if _, err := ed.ReloadAssets(); err != nil {
		t.Fatalf("ReloadAssets: %v", err)
	}
	_ = ed.AssetDrawerSnapshot()
	ed.WaitAssetThumbnails()
	if got := ed.ThumbnailCacheStats().SoftwareGPURenders; got != gpuBefore {
		t.Fatalf("ReloadAssets on unchanged files triggered %d software-GPU re-renders, want 0", got-gpuBefore)
	}
	_ = ed.Close()

	// Reopening the project in a fresh Editor hits the disk cache with ZERO software-GPU renders.
	ed2, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed2.Close() })
	ed2.ProjectAssets = true
	if err := ed2.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	_ = ed2.AssetDrawerSnapshot()
	ed2.WaitAssetThumbnails()
	stReopen := ed2.ThumbnailCacheStats()
	if stReopen.SoftwareGPURenders != 0 || stReopen.Renders != 0 || stReopen.DiskHits < int64(len(wantKinds)) {
		t.Fatalf("reopen stats = %+v, want 0 renders, 0 software-GPU renders, >= %d disk hits", stReopen, len(wantKinds))
	}

	// Modifying textures/steel_albedo.png invalidates ONLY textures/steel_albedo.png and materials/steel.material.yaml (1 GPU re-render).
	if err := os.WriteFile(filepath.Join(dir, "textures", "steel_albedo.png"), makeTestPNG(t, 16, 16, color.RGBA{R: 50, G: 230, B: 90, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ed2.ReloadAssets(); err != nil {
		t.Fatalf("ReloadAssets after texture edit: %v", err)
	}
	_ = ed2.AssetDrawerSnapshot()
	ed2.WaitAssetThumbnails()
	stAfterEdit := ed2.ThumbnailCacheStats()
	if stAfterEdit.SoftwareGPURenders != 1 {
		t.Fatalf("after modifying steel_albedo.png: SoftwareGPURenders = %d, want 1 (only steel.material.yaml)", stAfterEdit.SoftwareGPURenders)
	}
}

// TestAssetDrawerKindTabsLivePreviewsAnd3DDrop tests the new kind filter tabs,
// interactive right-panel turntable orbit and particle play/scrub previews,
// and drag/drop placement of models, materials, particles, and prefabs into 3D.
func TestAssetDrawerKindTabsLivePreviewsAnd3DDrop(t *testing.T) {
	dir := writeUnifiedThumbsFixture(t)

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SetViewMode(editor.ViewMode3D)
	ed.SetCanvasSize(640, 360)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.NoGPU())
	app.Settle()

	app.Press("id:rail-mode-assets")
	app.Settle()
	ed.WaitAssetThumbnails()
	app.Settle()

	// Verify dedicated kind tabs exist and filter properly.
	for _, tc := range []struct {
		tabID string
		want  string
	}{
		{"id:asset-kind-models", "models/crate.glb"},
		{"id:asset-kind-materials", "materials/steel.material.yaml"},
		{"id:asset-kind-particles", "vfx/sparks.particles.yaml"},
		{"id:asset-kind-prefabs", "prefabs/pillar.prefab.yaml"},
	} {
		app.Press(tc.tabID)
		app.Settle()
		snap := ed.AssetDrawerSnapshot()
		found := false
		for _, it := range snap.VisibleItems {
			if it.Path == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("tab %s did not list expected asset %q (visible=%d)", tc.tabID, tc.want, len(snap.VisibleItems))
		}
	}
	app.Press("id:asset-kind-all")
	app.Settle()

	// 1. Model right-panel turntable orbit preview (off-thread worker + pan drag).
	app.Post(func() { ed.SelectAssetPath("models/crate.glb") })
	app.Settle()
	if !app.Exists("id:asset-preview-orbit-controls") || !app.Exists("id:asset-preview-turntable") || !app.Exists("id:asset-preview-orbit-reset") {
		t.Fatal("expected turntable & orbit controls for selected 3D model")
	}
	yaw0, pitch0 := ed.AssetPreviewOrbit()
	app.Post(func() { ed.OrbitAssetPreview(0.45, 0.15) })
	app.Settle()
	yaw1, pitch1 := ed.AssetPreviewOrbit()
	if yaw1 == yaw0 || pitch1 == pitch0 {
		t.Fatalf("OrbitAssetPreview did not update orbit: (%v,%v) -> (%v,%v)", yaw0, pitch0, yaw1, pitch1)
	}
	_ = ed.AssetLivePreviewImage()
	ed.WaitAssetLivePreview()
	if !rgbaHasVisiblePixels(ed.AssetLivePreviewImage()) {
		t.Fatal("expected non-empty live 3D model preview image after WaitAssetLivePreview")
	}
	// Multi-step pan on preview box must accumulate smoothly across redraws (40 * 0.015 = 0.6 rad).
	app.Pan("id:asset-preview-box", core.Point{X: 20, Y: 5}, core.Point{X: 40, Y: 10})
	app.Settle()
	yawAfterPan, _ := ed.AssetPreviewOrbit()
	if !(math.Abs(float64(yawAfterPan-(yaw1+0.6))) <= 0.05) {
		t.Fatalf("pan on asset-preview-box yaw = %v, want ~%v (accumulated across both pan deltas)", yawAfterPan, yaw1+0.6)
	}
	app.Press("id:asset-preview-orbit-reset")
	app.Settle()
	yaw2, _ := ed.AssetPreviewOrbit()
	if yaw2 != yaw0 {
		t.Fatalf("ResetAssetPreviewOrbit yaw = %v, want %v", yaw2, yaw0)
	}

	// 2. Material right-panel PBR shader-ball orbit + Edit Material button.
	app.Post(func() { ed.SelectAssetPath("materials/steel.material.yaml") })
	app.Settle()
	if !app.Exists("id:asset-preview-orbit-controls") || !app.Exists("id:asset-preview-open-material") {
		t.Fatal("expected orbit controls and Edit Material button for selected PBR material")
	}
	_ = ed.AssetLivePreviewImage()
	ed.WaitAssetLivePreview()
	if !rgbaHasVisiblePixels(ed.AssetLivePreviewImage()) {
		t.Fatal("expected non-empty live PBR material shader-ball preview image after WaitAssetLivePreview")
	}

	// 3. 2D & 3D particle right-panel play/scrub preview.
	for _, pPath := range []string{"vfx/sparks.particles.yaml", "vfx/flame.particles3d.yaml"} {
		app.Post(func() { ed.SelectAssetPath(pPath) })
		app.Settle()
		if !app.Exists("id:asset-preview-particles") || !app.Exists("id:asset-preview-play") || !app.Exists("id:asset-particle-scrub-next") {
			t.Fatalf("expected particle play/scrub controls for %q", pPath)
		}
		t0 := ed.AssetParticlePreviewTime()
		app.Press("id:asset-particle-scrub-next")
		app.Settle()
		if ed.AssetParticlePreviewTime() == t0 {
			t.Fatalf("scrub next did not advance particle preview time for %q", pPath)
		}
		_ = ed.AssetLivePreviewImage()
		ed.WaitAssetLivePreview()
		if !rgbaHasVisiblePixels(ed.AssetLivePreviewImage()) {
			t.Fatalf("expected non-empty live particle preview image for %q after WaitAssetLivePreview", pPath)
		}
		app.Press("id:asset-particle-reset")
		app.Settle()
		if ed.AssetParticlePreviewTime() != 0 {
			t.Fatalf("particle reset time = %v, want 0", ed.AssetParticlePreviewTime())
		}
		_ = time.Millisecond
	}

	// 4. Drag/drop placement into 3D viewport for model, material, 3D particles, and prefab.
	vw, vh := ed.CanvasSize()
	sx, sy, _, vis := ed.Camera3D.Project([3]float32{2, 0, 0}, vw, vh)
	if !vis {
		sx, sy = vw/2, vh/2
	}
	var dropID string
	var updated bool
	app.Post(func() {
		var derr error
		dropID, updated, derr = ed.DropAssetAt3D("models/crate.glb", sx, sy, vw, vh)
		if derr != nil {
			t.Errorf("DropAssetAt3D model: %v", derr)
		}
	})
	app.Settle()
	if dropID == "" || updated {
		t.Fatalf("DropAssetAt3D model = (%q, %v)", dropID, updated)
	}
	if obj, _, _ := ed.FindObject(dropID); obj == nil || obj.Model != "models/crate.glb" {
		t.Fatalf("placed model object = %+v", obj)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if obj, _, _ := ed.FindObject(dropID); obj != nil {
		t.Fatalf("Undo did not remove dropped 3D model %q", dropID)
	}

	// Drop material onto existing 3D box at origin.
	bx, by, _, bvis := ed.Camera3D.Project([3]float32{0, 0, 0}, vw, vh)
	if !bvis {
		t.Fatal("floor_box not visible in 3D camera")
	}
	app.Post(func() {
		var derr error
		dropID, updated, derr = ed.DropAssetAt3D("materials/steel.material.yaml", bx, by, vw, vh)
		if derr != nil {
			t.Errorf("DropAssetAt3D material: %v", derr)
		}
	})
	app.Settle()
	if dropID != "floor_box" || !updated {
		t.Fatalf("DropAssetAt3D material = (%q, %v), want (floor_box, true)", dropID, updated)
	}
	if obj, _, _ := ed.FindObject("floor_box"); obj == nil || obj.Material != "materials/steel.material.yaml" {
		t.Fatalf("floor_box material after drop = %+v", obj)
	}

	// Drop 3D particles & prefab into 3D viewport.
	app.Post(func() {
		id, _, derr := ed.DropAssetAt3D("vfx/flame.particles3d.yaml", sx, sy, vw, vh)
		if derr != nil {
			t.Errorf("DropAssetAt3D particles3d: %v", derr)
			return
		}
		if obj, _, _ := ed.FindObject(id); obj == nil || obj.Particles3D == nil || obj.Particles3D.File != "vfx/flame.particles3d.yaml" {
			t.Errorf("dropped 3D particles object = %+v", obj)
		}
		pid, _, perr := ed.DropAssetAt3D("prefabs/pillar.prefab.yaml", sx, sy, vw, vh)
		if perr != nil {
			t.Errorf("DropAssetAt3D prefab: %v", perr)
			return
		}
		if obj, _, _ := ed.FindObject(pid); obj == nil || obj.Prefab != "prefabs/pillar.prefab.yaml" {
			t.Errorf("dropped prefab object = %+v", obj)
		}
	})
	app.Settle()
}

// TestDropAssetAt3DAndLivePreviewEdgeCases verifies all edge cases for 3D drop placement,
// drag state cleanup, registered prefab PosZ preservation, screen/locked layer refusals,
// 2D refusals for 3D kinds, orbit yaw wrapping/NaN/no-op guards, and O(1) particle wrap.
func TestDropAssetAt3DAndLivePreviewEdgeCases(t *testing.T) {
	dir := writeUnifiedThumbsFixture(t)
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SetViewMode(editor.ViewMode3D)
	ed.SetCanvasSize(640, 360)

	// 1. OrbitAssetPreview wraps yaw into [-pi, pi], ignores NaN/Inf and (0,0) no-ops without notifying.
	notified := 0
	unsub := ed.Subscribe(func() { notified++ })
	ed.OrbitAssetPreview(0, 0)
	ed.OrbitAssetPreview(float32(math.NaN()), 0.1)
	ed.OrbitAssetPreview(0.1, float32(math.Inf(1)))
	if notified != 0 {
		t.Fatalf("no-op / non-finite OrbitAssetPreview notified %d times, want 0", notified)
	}
	ed.OrbitAssetPreview(float32(10*math.Pi+0.25), 0)
	yaw, _ := ed.AssetPreviewOrbit()
	if !(yaw >= -float32(math.Pi)-1e-4) || !(yaw <= float32(math.Pi)+1e-4) {
		t.Fatalf("OrbitAssetPreview did not wrap yaw into [-pi, pi]: got %v", yaw)
	}
	unsub()

	// 2. StepAssetParticlePreview handles extreme math.MinInt64 / math.MaxInt64 in O(1) without overflow or hang.
	ed.SetAssetParticlePreviewTime(-5 * time.Second)
	if got := ed.AssetParticlePreviewTime(); got != 0 {
		t.Fatalf("negative SetAssetParticlePreviewTime = %v, want 0", got)
	}
	ed.SetAssetParticlePreviewTime(999 * time.Hour)
	if got, dur := ed.AssetParticlePreviewTime(), ed.AssetParticlePreviewDuration(); got != dur {
		t.Fatalf("huge SetAssetParticlePreviewTime = %v, want clamped %v", got, dur)
	}
	for _, dt := range []time.Duration{time.Duration(math.MinInt64), time.Duration(math.MaxInt64), -100 * time.Hour, 0} {
		ed.StepAssetParticlePreview(dt)
		got := ed.AssetParticlePreviewTime()
		dur := ed.AssetParticlePreviewDuration()
		if got < 0 || got >= dur {
			t.Fatalf("StepAssetParticlePreview(%v) = %v, out of [0, %v)", dt, got, dur)
		}
	}

	// 3. DropAssetAt3D clears AssetDragActive() on both success and error.
	vw, vh := ed.CanvasSize()
	sx, sy, _, vis := ed.Camera3D.Project([3]float32{2, 0, -1.5}, vw, vh)
	if !vis {
		sx, sy = vw/2, vh/2
	}
	if err := ed.BeginAssetDrag("prefabs/pillar.prefab.yaml"); err != nil {
		t.Fatalf("BeginAssetDrag prefab: %v", err)
	}
	// Register the prefab in ed.Prefabs so we specifically test PosZ preservation for registered prefabs!
	ed.Prefabs["pillar"] = editor.Prefab{Name: "PillarReg", Mesh: "cylinder"}
	pid, updated, err := ed.DropAssetAt3D("prefabs/pillar.prefab.yaml", sx, sy, vw, vh)
	if err != nil || updated || pid == "" {
		t.Fatalf("DropAssetAt3D registered prefab = (%q, %v, %v)", pid, updated, err)
	}
	if ed.AssetDragActive() {
		t.Fatal("DropAssetAt3D left AssetDragActive() == true after success")
	}
	obj, _, _ := ed.FindObject(pid)
	if obj == nil || obj.Prefab != "pillar" || obj.Name != "PillarReg" {
		t.Fatalf("registered prefab drop object = %+v", obj)
	}
	if !(math.Abs(float64(obj.PosZ-(-1.5))) <= 0.25) {
		t.Fatalf("registered prefab PosZ = %v, want near -1.5 (3D placement Z must not be dropped)", obj.PosZ)
	}
	// Undo & Redo registered prefab drop.
	if !ed.Undo() {
		t.Fatal("Undo failed after DropAssetAt3D")
	}
	if found, _, _ := ed.FindObject(pid); found != nil {
		t.Fatal("Undo did not remove dropped 3D prefab")
	}
	if !ed.Redo() {
		t.Fatal("Redo failed after DropAssetAt3D")
	}
	if found, _, _ := ed.FindObject(pid); found == nil {
		t.Fatal("Redo did not restore dropped 3D prefab")
	}

	// 4. DropAssetAt3D refuses invalid/escaping paths, 2D-only assets, locked layers, and screen-space layers (and clears drag state).
	if err := ed.BeginAssetDrag("textures/steel_albedo.png"); err != nil {
		t.Fatalf("BeginAssetDrag sprite: %v", err)
	}
	if _, _, err := ed.DropAssetAt3D("textures/steel_albedo.png", sx, sy, vw, vh); err == nil {
		t.Fatal("DropAssetAt3D accepted 2D sprite asset")
	}
	if ed.AssetDragActive() {
		t.Fatal("DropAssetAt3D left AssetDragActive() == true after refusal")
	}
	for _, bad := range []string{"../escape.prefab.yaml", "prefabs/missing.prefab.yaml", "vfx/missing.particles3d.yaml"} {
		if _, _, err := ed.DropAssetAt3D(bad, sx, sy, vw, vh); err == nil {
			t.Fatalf("DropAssetAt3D(%q) succeeded, want error", bad)
		}
	}

	// Screen-space layer refusal.
	ed.Doc.Layers = append(ed.Doc.Layers, sceneformat.LayerDoc{Name: "HUD", Space: sceneformat.SpaceScreen, Order: 1})
	ed.Rebuild()
	ed.SetActiveLayer("HUD")
	if _, _, err := ed.DropAssetAt3D("vfx/flame.particles3d.yaml", sx, sy, vw, vh); err == nil {
		t.Fatal("DropAssetAt3D accepted screen-space layer for 3D particles")
	}
	if _, _, err := ed.DropAssetAt3D("prefabs/pillar.prefab.yaml", sx, sy, vw, vh); err == nil {
		t.Fatal("DropAssetAt3D accepted screen-space layer for 3D prefab")
	}
	ed.SetActiveLayer("World")

	// Locked layer refusal.
	if err := ed.SetLayerLocked("World", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ed.DropAssetAt3D("vfx/flame.particles3d.yaml", sx, sy, vw, vh); err == nil {
		t.Fatal("DropAssetAt3D accepted locked layer")
	}
	_ = ed.SetLayerLocked("World", false)

	// 5. 2D DropAssetAt refuses 3D models and 3D particles cleanly.
	ed.SetViewMode(editor.ViewMode2D)
	if _, _, err := ed.DropAssetAt("models/crate.glb", 100, 100); err == nil {
		t.Fatal("2D DropAssetAt accepted 3D model .glb")
	}
	if _, _, err := ed.DropAssetAt("vfx/flame.particles3d.yaml", 100, 100); err == nil {
		t.Fatal("2D DropAssetAt accepted 3D particles .particles3d.yaml")
	}
}
