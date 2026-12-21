package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

// billboardSheetColors are the cells of the 2x2 test sprite sheet, left to right and top to bottom.
var billboardSheetColors = [4]color.NRGBA{
	{R: 240, G: 60, B: 50, A: 255},
	{R: 60, G: 220, B: 80, A: 255},
	{R: 60, G: 90, B: 240, A: 255},
	{R: 240, G: 220, B: 50, A: 255},
}

// billboardSheetPNG is a 32x32 sprite sheet of four 16x16 cells, each a solid color inside a 2-pixel transparent border.
func billboardSheetPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			cx, cy := x%16, y%16
			if cx < 2 || cy < 2 || cx >= 14 || cy >= 14 {
				continue
			}
			img.SetNRGBA(x, y, billboardSheetColors[(y/16)*2+x/16])
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func billboardAssets(t *testing.T) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"sprites/sheet.png":                {Data: billboardSheetPNG(t)},
		"materials/wall.material.yaml":     {Data: []byte("type: material\nversion: 1\nname: Wall\nbaseColor: '#8a8f99'\nroughness: 0.8\n")},
		"materials/glass.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Glass\nbaseColor: '#ff0000'\nopacity: 0.5\nunlit: true\n")},
		"materials/backdrop.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Backdrop\nbaseColor: '#3a4150'\nunlit: true\n")},
	}
}

// billboardSceneYAML has a label3d and a sprite3d in front of a backdrop, with an opaque wall covering the sprite's left half.
const billboardSceneYAML = `version: 4
name: Billboards
layers:
  - name: level
    objects:
      - id: sun
        rotX: -0.8
        rotY: 0.4
        light: {kind: directional}
      - id: cam
        posZ: 6
        camera: {current: true, fov: 45}
      - id: backdrop
        posZ: -2
        scaleX: 8
        scaleY: 6
        scaleZ: 0.1
        mesh: box
        material: materials/backdrop.material.yaml
      - id: sprite
        x: -1
        sprite3d: {texture: sprites/sheet.png, frames: [2, 2], fps: 2, pixelSize: 0.1}
      - id: wall
        x: -1.6
        posZ: 1
        scaleX: 0.8
        scaleY: 2
        scaleZ: 0.2
        mesh: box
        material: materials/wall.material.yaml
      - id: label
        x: 1
        "y": 0.2
        label3d: {text: "Hi!", size: 0.9, billboard: true, outline: "#101010"}
        modulate: "#ffd040"
`

func parseBillboardScene(t *testing.T, src string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

// TestLabelSprite3DGoldenRender renders a label3d and a sprite3d through RenderImage, the headless path, and compares the frame with testdata/golden/label3d_sprite3d.png: the yellow "Hi!" label with a dark outline on the right, and the sprite sheet's first (red) cell on the left with its left part hidden behind the grey wall. UPDATE_GOLDEN=1 rewrites the reference.
func TestLabelSprite3DGoldenRender(t *testing.T) {
	doc := parseBillboardScene(t, billboardSceneYAML)
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(billboardAssets(t)), scenemodel.RenderImageOptions{Width: renderWidth, Height: renderHeight})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "label3d_sprite3d"), img)
}

// renderBillboards draws built from a camera at (0, 0, 6) looking down -Z into a renderWidth x renderHeight frame with the renderer's layer mask set to mask.
func renderBillboards(t *testing.T, built *scenemodel.Built, mask uint32) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "billboards"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetLayerMask(mask)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 6}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 30)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.6}}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "billboards",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

func buildBillboardScene(t *testing.T, src string) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(parseBillboardScene(t, src), scene3d.NewScene().Root(), scenemodel.NewAssets(billboardAssets(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// centerPixel returns the pixel at the center of img.
func centerPixel(img *image.RGBA) color.RGBA {
	return img.RGBAAt(renderWidth/2, renderHeight/2)
}

// countChanged returns how many pixels differ between a and b.
func countChanged(a, b *image.RGBA) int {
	n := 0
	for i := 0; i+3 < len(a.Pix); i += 4 {
		if !bytes.Equal(a.Pix[i:i+4], b.Pix[i:i+4]) {
			n++
		}
	}
	return n
}

// TestLabelSprite3DHiddenRenderByteIdentical checks that a scene whose label3d and sprite3d objects are invisible, or on a layer the renderer's mask leaves out, renders byte for byte as the scene without them, and that both draw when shown.
func TestLabelSprite3DHiddenRenderByteIdentical(t *testing.T) {
	const base = `version: 4
name: Hidden
layers:
  - name: level
    objects:
      - id: box
        posZ: -1
        mesh: box
        material: materials/wall.material.yaml
`
	const extra = `      - id: sprite
        x: -0.5
        sprite3d: {texture: sprites/sheet.png, pixelSize: 0.05}
      - id: label
        x: 0.5
        label3d: {text: "AB", size: 0.5, billboard: true}
`
	without := renderBillboards(t, buildBillboardScene(t, base), 0)
	shown := renderBillboards(t, buildBillboardScene(t, base+extra), 0)
	if n := countChanged(without, shown); n < 50 {
		t.Fatalf("label and sprite changed %d pixels, want them drawn", n)
	}

	hidden := buildBillboardScene(t, base+extra)
	for _, id := range []string{"sprite", "label"} {
		hidden.Node(id).Visible = false
	}
	if got := renderBillboards(t, hidden, 0); !bytes.Equal(got.Pix, without.Pix) {
		t.Errorf("invisible label and sprite changed %d pixels", countChanged(got, without))
	}

	layered := strings.ReplaceAll(extra, "        x: ", "        layers: 2\n        x: ")
	if got := renderBillboards(t, buildBillboardScene(t, base+layered), 1); !bytes.Equal(got.Pix, without.Pix) {
		t.Errorf("label and sprite on layer 2 under mask 1 changed %d pixels", countChanged(got, without))
	}
	if got := renderBillboards(t, buildBillboardScene(t, base+layered), 3); countChanged(got, without) < 50 {
		t.Error("label and sprite on layer 2 under mask 3 were not drawn")
	}
}

// TestSprite3DOccludedAndSortedWithTransparentParts checks a sprite against the scene's depth and its transparent parts: an opaque box in front hides it, a half-transparent red pane in front tints it, and the same pane behind it leaves it untouched.
func TestSprite3DOccludedAndSortedWithTransparentParts(t *testing.T) {
	const head = `version: 4
name: Sorting
layers:
  - name: level
    objects:
      - id: sprite
        sprite3d: {texture: sprites/sheet.png, frames: [2, 2], pixelSize: 0.05}
`
	pane := func(z, material string) string {
		return "      - id: pane\n        posZ: " + z + "\n        scaleX: 3\n        scaleY: 3\n        scaleZ: 0.02\n        mesh: box\n        material: materials/" + material + ".material.yaml\n"
	}
	alone := centerPixel(renderBillboards(t, buildBillboardScene(t, head), 0))
	red := billboardSheetColors[0]
	if d := max(absDiff(alone.R, red.R), absDiff(alone.G, red.G), absDiff(alone.B, red.B)); d > 3 {
		t.Fatalf("sprite center = %v, want the first cell %v", alone, red)
	}

	behind := centerPixel(renderBillboards(t, buildBillboardScene(t, head+pane("-0.5", "glass")), 0))
	if behind != alone {
		t.Errorf("sprite center with the pane behind = %v, want %v", behind, alone)
	}
	front := centerPixel(renderBillboards(t, buildBillboardScene(t, head+pane("0.5", "glass")), 0))
	if !(front.G < alone.G-10 && front.R >= alone.R-3) {
		t.Errorf("sprite center behind the red pane = %v, want %v tinted red", front, alone)
	}
	wall := centerPixel(renderBillboards(t, buildBillboardScene(t, head+pane("0.5", "wall")), 0))
	if d := max(absDiff(wall.R, red.R), absDiff(wall.G, red.G), absDiff(wall.B, red.B)); d < 40 {
		t.Errorf("sprite center behind an opaque wall = %v, want the wall rather than the sprite", wall)
	}
}

// TestLabelSprite3DFollowNodesAndDocuments checks that a sprite moves with its node, as a cutscene's transform tracks move it, takes its object's modulate from the live document, and steps through its frame grid with SeekTime.
func TestLabelSprite3DFollowNodesAndDocuments(t *testing.T) {
	const src = `version: 4
name: Follow
layers:
  - name: level
    objects:
      - id: sprite
        sprite3d: {texture: sprites/sheet.png, frames: [2, 2], fps: 4, pixelSize: 0.05}
`
	built := buildBillboardScene(t, src)
	still := renderBillboards(t, built, 0)
	if c := centerPixel(still); absDiff(c.R, billboardSheetColors[0].R) > 3 || absDiff(c.G, billboardSheetColors[0].G) > 3 {
		t.Fatalf("frame 0 center = %v, want %v", c, billboardSheetColors[0])
	}

	built.SeekTime(750 * time.Millisecond)
	if got := built.Sprites3D[0].Frame(); got != 3 {
		t.Fatalf("Frame at 0.75s and 4 fps = %d, want 3", got)
	}
	if c := centerPixel(renderBillboards(t, built, 0)); absDiff(c.R, billboardSheetColors[3].R) > 3 || absDiff(c.G, billboardSheetColors[3].G) > 3 || absDiff(c.B, billboardSheetColors[3].B) > 3 {
		t.Errorf("frame 3 center = %v, want %v", c, billboardSheetColors[3])
	}
	built.SeekTime(time.Second)
	if got := built.Sprites3D[0].Frame(); got != 0 {
		t.Fatalf("Frame at 1s and 4 fps = %d, want 0 after wrapping", got)
	}

	node := built.Node("sprite")
	node.Local.Pos.X = 5
	if c := centerPixel(renderBillboards(t, built, 0)); c == centerPixel(still) {
		t.Errorf("center after moving the sprite away = %v, want the background", c)
	}
	node.Local.Pos.X = 0

	doc := node.UserData.(*sceneformat.ObjectDoc)
	doc.Modulate = "#00ff00"
	if c := centerPixel(renderBillboards(t, built, 0)); c.R > 3 || c.G < 50 {
		t.Errorf("center with modulate #00ff00 = %v, want only green", c)
	}
}

// TestLabel3DFontErrors checks that a label3d naming a font that cannot be loaded fails Build at the label's font field.
func TestLabel3DFontErrors(t *testing.T) {
	src := `version: 4
name: Font
layers:
  - name: level
    objects:
      - id: label
        label3d: {text: "x", font: fonts/missing.ttf}
`
	_, err := scenemodel.Build(parseBillboardScene(t, src), scene3d.NewScene().Root(), scenemodel.NewAssets(billboardAssets(t)))
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "label3d.font") {
		t.Fatalf("Build error = %v, want a FieldError at label3d.font", err)
	}
	src = strings.ReplaceAll(src, "font: fonts/missing.ttf", "font: sprites/sheet.png")
	if _, err := scenemodel.Build(parseBillboardScene(t, src), scene3d.NewScene().Root(), scenemodel.NewAssets(billboardAssets(t))); err == nil {
		t.Fatal("Build with a PNG as the label font succeeded, want an error")
	}

	// Custom TTF file builds cleanly through text.DynamicSDFFont and fails when no rune exists in the font.
	fs := billboardAssets(t)
	fs["fonts/bold.ttf"] = &fstest.MapFile{Data: gobold.TTF}
	customSrc := strings.ReplaceAll(src, "font: sprites/sheet.png", "font: fonts/bold.ttf")
	built, err := scenemodel.Build(parseBillboardScene(t, customSrc), scene3d.NewScene().Root(), scenemodel.NewAssets(fs))
	if err != nil {
		t.Fatalf("Build with custom TTF failed: %v", err)
	}
	if len(built.Labels3D) != 1 || built.Labels3D[0].Font == nil || built.Labels3D[0].Font.PageCount() != 1 {
		t.Fatalf("custom TTF label font state unexpected: %+v", built.Labels3D)
	}
	noGlyphSrc := strings.ReplaceAll(customSrc, `text: "x"`, `text: "★"`)
	if _, err := scenemodel.Build(parseBillboardScene(t, noGlyphSrc), scene3d.NewScene().Root(), scenemodel.NewAssets(fs)); err == nil {
		t.Fatal("Build with character absent from TTF succeeded, want an error")
	}
}

// TestLabel3DFontSizedToText checks that Build sizes a label3d font's atlas to its text: a short label gets one small page, and a label with hundreds of distinct characters keeps every one of them in its atlas, so laying the text out again neither evicts nor redraws a page.
func TestLabel3DFontSizedToText(t *testing.T) {
	const src = `version: 4
name: Sized
layers:
  - name: level
    objects:
      - id: short
        label3d: {text: "Shop"}
      - id: long
        label3d: {text: "x"}
`
	var long strings.Builder
	for _, span := range [][2]rune{{0x21, 0x7e}, {0xa1, 0x24f}, {0x391, 0x3c9}, {0x410, 0x44f}} {
		for r := span[0]; r <= span[1]; r++ {
			long.WriteRune(r)
		}
	}
	doc := parseBillboardScene(t, src)
	doc.Layers[0].Objects[1].Label3D.Text = long.String()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(billboardAssets(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Labels3D) != 2 {
		t.Fatalf("built %d labels, want 2", len(built.Labels3D))
	}

	short := built.Labels3D[0].Font
	if w, h, ok := short.PageSize(0); short.PageCount() != 1 || !ok || w > 256 || h > 256 {
		t.Fatalf("short label atlas: %d pages, page 0 %dx%d, want one page of at most 256x256", short.PageCount(), w, h)
	}

	font := built.Labels3D[1].Font
	probe, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}
	absent := make(map[rune]bool)
	for _, r := range probe.MissingRunes(long.String()) {
		absent[r] = true
	}
	for _, r := range long.String() {
		if _, ok := font.Glyphs[r]; !ok && !absent[r] {
			t.Fatalf("long label atlas lacks %q after Build", r)
		}
	}
	pages := font.PageCount()
	revs := make([]uint64, pages)
	for page := range pages {
		revs[page] = font.PageRevision(page)
	}
	for range 2 {
		font.Layout(long.String(), 0, 0, text.SDFOptions{})
	}
	if font.PageCount() != pages {
		t.Fatalf("PageCount after layout = %d, want %d", font.PageCount(), pages)
	}
	for page := range pages {
		if rev := font.PageRevision(page); rev != revs[page] {
			t.Fatalf("page %d revision changed from %d to %d on layout", page, revs[page], rev)
		}
	}
}

// TestLabel3DFontRoomForEdits checks that a label3d font Build sizes to short text still holds a much longer text set after Build: laying the new text out twice leaves every glyph in the atlas and rewrites no page, as with the 512x512, 8-page atlas a label had before Build sized it.
func TestLabel3DFontRoomForEdits(t *testing.T) {
	const src = `version: 4
name: Edit
layers:
  - name: level
    objects:
      - id: sign
        label3d: {text: "A"}
`
	built, err := scenemodel.Build(parseBillboardScene(t, src), scene3d.NewScene().Root(), scenemodel.NewAssets(billboardAssets(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var edit strings.Builder
	for _, span := range [][2]rune{{0x21, 0x7e}, {0xa1, 0xff}} {
		for r := span[0]; r <= span[1]; r++ {
			edit.WriteRune(r)
		}
	}
	probe, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}
	absent := make(map[rune]bool)
	for _, r := range probe.MissingRunes(edit.String()) {
		absent[r] = true
	}
	font := built.Labels3D[0].Font
	font.Layout(edit.String(), 0, 0, text.SDFOptions{})
	for _, r := range edit.String() {
		if _, ok := font.Glyphs[r]; !ok && !absent[r] {
			t.Fatalf("atlas lacks %q after laying out the edited text", r)
		}
	}
	pages := font.PageCount()
	revs := make([]uint64, pages)
	for page := range pages {
		revs[page] = font.PageRevision(page)
	}
	font.Layout(edit.String(), 0, 0, text.SDFOptions{})
	for page := range pages {
		if rev := font.PageRevision(page); rev != revs[page] {
			t.Fatalf("page %d revision changed from %d to %d on the second layout", page, revs[page], rev)
		}
	}
}

// TestLabelSprite3DBillboardModes checks the orientation each record asks for on an object turned a quarter turn about Y: a camera-facing label or an enabled or axial sprite still faces the camera, while a label with billboard off and a fixed sprite keep the object's rotation and are seen edge-on.
func TestLabelSprite3DBillboardModes(t *testing.T) {
	const head = `version: 4
name: Modes
layers:
  - name: level
    objects:
      - id: thing
        rotY: 1.5707964
`
	empty := renderBillboards(t, buildBillboardScene(t, "version: 4\nname: Empty\nlayers:\n  - name: level\n    objects: []\n"), 0)
	for _, tc := range []struct {
		name   string
		record string
		facing bool
	}{
		{"label_billboard", `label3d: {text: "WW", size: 1, billboard: true}`, true},
		{"label_fixed", `label3d: {text: "WW", size: 1}`, false},
		{"sprite_enabled", `sprite3d: {texture: sprites/sheet.png, frames: [2, 2], pixelSize: 0.1, billboard: enabled}`, true},
		{"sprite_default", `sprite3d: {texture: sprites/sheet.png, frames: [2, 2], pixelSize: 0.1}`, true},
		{"sprite_axial", `sprite3d: {texture: sprites/sheet.png, frames: [2, 2], pixelSize: 0.1, billboard: axial}`, true},
		{"sprite_fixed", `sprite3d: {texture: sprites/sheet.png, frames: [2, 2], pixelSize: 0.1, billboard: fixed}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := countChanged(empty, renderBillboards(t, buildBillboardScene(t, head+"        "+tc.record+"\n"), 0))
			if tc.facing && got < 200 {
				t.Errorf("drew %d pixels, want the record facing the camera", got)
			}
			if !tc.facing && got > 40 {
				t.Errorf("drew %d pixels, want the record seen edge-on", got)
			}
		})
	}
}

// TestLabel3DDynamicTextMutationAndMultiPageSync verifies that mutating a dynamic Label3D's text
// at runtime (including growing onto additional SDF atlas pages) triggers PageRevision-driven
// GPU atlas uploads and renders the updated text cleanly.
func TestLabel3DDynamicTextMutationAndMultiPageSync(t *testing.T) {
	const src = `version: 4
name: DynamicLabel
layers:
  - name: level
    objects:
      - id: label
        label3d: {text: "A", size: 0.7, billboard: true}
`
	built := buildBillboardScene(t, src)
	// Swap in a small-page DynamicSDFFont so adding characters both bumps page 0's revision
	// and grows onto a second atlas page inside the same live Renderer.
	df, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 48,
		Spread:    6,
		PageSize:  128,
		MaxPages:  8,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}
	df.EnsureString("A")
	built.Labels3D[0].Font = df.SDFFont()

	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "dyn_label"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 6}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 30)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.6}}

	renderFrame := func() *image.RGBA {
		t.Helper()
		if _, err := r.Prepare(cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "dyn_label",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out
	}

	frameA := renderFrame()
	if df.PageCount() != 1 {
		t.Fatalf("initial PageCount = %d, want 1", df.PageCount())
	}

	// Mutate label text to many distinct characters that grow past page 0 onto >= 2 pages.
	built.Labels3D[0].Doc.Text = "BCDEFGHIJK"
	frameMulti := renderFrame()
	if df.PageCount() < 2 {
		t.Fatalf("PageCount after growing label text = %d, want >= 2", df.PageCount())
	}
	if changed := countChanged(frameA, frameMulti); changed < 80 {
		t.Fatalf("mutated multi-page label changed only %d pixels, want updated GPU atlas rendering", changed)
	}
}
