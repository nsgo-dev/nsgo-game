package assetbuild_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
	"github.com/nsgo-dev/nsgo/core"
)

// textureOf reads the KTX2 texture at rel under root: its format, level count and key/value data.
func textureOf(t *testing.T, root, rel string) (ktx2.Format, uint32, map[string][]byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	h, _, err := ktx2.DecodeHeader(data)
	if err != nil {
		t.Fatal(err)
	}
	format, _, ok := ktx2.FormatFromVk(h.VkFormat)
	if !ok {
		t.Fatalf("unknown vkFormat %d", h.VkFormat)
	}
	kvd, err := ktx2.DecodeKVD(data[h.KVDByteOffset : h.KVDByteOffset+h.KVDByteLength])
	if err != nil {
		t.Fatal(err)
	}
	return format, h.LevelCount, kvd
}

// framesOf returns the sorted frame names of the atlas page JSON at rel under root.
func framesOf(t *testing.T, root, rel string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Frames map[string]struct {
			Frame struct{ W, H int } `json:"frame"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	var names []string
	for name := range page.Frames {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func only(id string, s assetbuild.Status) map[string]assetbuild.Status {
	m := all(assetbuild.UpToDate)
	m[id] = s
	return m
}

// TestEditingASidecarReimportsTheTexture holds issue #487's acceptance: changing a sidecar's setting changes the imported asset on the next run, and only the target that reads the asset is rebuilt.
func TestEditingASidecarReimportsTheTexture(t *testing.T) {
	root := newProject(t)
	build(t, root, assetbuild.Builder{})
	if format, levels, kvd := textureOf(t, root, "assets/albedo.ktx2"); format != ktx2.FormatBC1 || levels != 5 || kvd[importsettings.FilterKey] != nil {
		t.Fatalf("without a sidecar: %s, %d levels, filter %q; want game.yaml's bc1 with mipmaps and no filter", format, levels, kvd[importsettings.FilterKey])
	}

	sidecar := filepath.Join(root, "art/albedo.png.import.yaml")
	writeFile(t, sidecar, []byte("version: 1\nimage:\n  filter: nearest\n  format: rgba8\n  mipmaps: false\n"))
	const id = "texture assets/albedo.ktx2"
	wantBuiltWithManifest := func(target string) map[string]assetbuild.Status {
		m := only(target, assetbuild.Built)
		m["manifest gen/assets_gen.go"] = assetbuild.Built
		return m
	}
	wantStatuses(t, build(t, root, assetbuild.Builder{}), wantBuiltWithManifest(id))
	format, levels, kvd := textureOf(t, root, "assets/albedo.ktx2")
	if format != ktx2.FormatRGBA8 || levels != 1 || string(kvd[importsettings.FilterKey]) != "nearest" {
		t.Fatalf("with the sidecar: %s, %d levels, filter %q; want rgba8, 1 level, nearest", format, levels, kvd[importsettings.FilterKey])
	}

	before := stamp(t, root)
	wantStatuses(t, build(t, root, assetbuild.Builder{}), all(assetbuild.UpToDate))
	if got := touched(t, root, before); len(got) != 0 {
		t.Fatalf("a run with nothing changed wrote %v", got)
	}

	writeFile(t, sidecar, []byte("version: 1\nimage: {filter: linear, format: rgba8, mipmaps: false}\n"))
	wantStatuses(t, build(t, root, assetbuild.Builder{Check: true}), only(id, assetbuild.Stale))
	wantStatuses(t, build(t, root, assetbuild.Builder{}), only(id, assetbuild.Built))
	if _, _, kvd := textureOf(t, root, "assets/albedo.ktx2"); string(kvd[importsettings.FilterKey]) != "linear" {
		t.Fatalf("after editing the filter: %q, want linear", kvd[importsettings.FilterKey])
	}

	if err := os.Remove(sidecar); err != nil {
		t.Fatal(err)
	}
	wantStatuses(t, build(t, root, assetbuild.Builder{}), wantBuiltWithManifest(id))
	if format, levels, kvd := textureOf(t, root, "assets/albedo.ktx2"); format != ktx2.FormatBC1 || levels != 5 || kvd[importsettings.FilterKey] != nil {
		t.Fatalf("after removing the sidecar: %s, %d levels, filter %q; want game.yaml's settings back", format, levels, kvd[importsettings.FilterKey])
	}
}

// TestSidecarArrayWritesATextureArray holds issue #4095's import shape: an image sidecar's array cuts the image into a grid whose cells a texture target writes, row by row, as the layers of one KTX2 texture array.
func TestSidecarArrayWritesATextureArray(t *testing.T) {
	root := newProject(t)
	sheet := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	for y := range 8 {
		for x := range 16 {
			sheet.SetNRGBA(x, y, color.NRGBA{R: uint8(x / 4 * 60), G: uint8(y / 4 * 200), B: 7, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, sheet); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "art/albedo.png"), buf.Bytes())
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte("version: 1\nimage:\n  format: rgba8\n  array: {columns: 4, rows: 2}\n"))
	build(t, root, assetbuild.Builder{})

	data, err := os.ReadFile(filepath.Join(root, "assets/albedo.ktx2"))
	if err != nil {
		t.Fatal(err)
	}
	tex, err := ktx2.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if tex.Layers != 8 || tex.Width != 4 || tex.Height != 4 || len(tex.Levels) != 3 {
		t.Fatalf("texture: %d layers of %dx%d with %d levels; want 8 layers of 4x4 with game.yaml's mipmaps", tex.Layers, tex.Width, tex.Height, len(tex.Levels))
	}
	for layer := range 8 {
		img, err := tex.DecodeLayerRGBA(0, layer)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := img.NRGBAAt(1, 1), sheet.NRGBAAt(layer%4*4+1, layer/4*4+1); got != want {
			t.Errorf("layer %d = %v, want its cell's %v", layer, got, want)
		}
	}

	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte("version: 1\nimage:\n  format: rgba8\n  array: {columns: 2, rows: 2}\n"))
	wantGrid := only("texture assets/albedo.ktx2", assetbuild.Built)
	wantGrid["manifest gen/assets_gen.go"] = assetbuild.Built
	wantStatuses(t, build(t, root, assetbuild.Builder{}), wantGrid)
	if data, err = os.ReadFile(filepath.Join(root, "assets/albedo.ktx2")); err != nil {
		t.Fatal(err)
	}
	if h, _, err := ktx2.DecodeHeader(data); err != nil || h.LayerCount != 4 || h.PixelWidth != 8 {
		t.Fatalf("after editing the grid: %d layers of width %d (%v), want 4 of width 8", h.LayerCount, h.PixelWidth, err)
	}
}

// TestSidecarArrayMaxSizeBoundsEachLayer checks that maxSize scales each cut cell rather than the whole sheet: scaling the 16x8 sheet to 2x1 first would leave no 4x2 grid to cut, and would blend neighboring cells into each other.
func TestSidecarArrayMaxSizeBoundsEachLayer(t *testing.T) {
	root := newProject(t)
	sheet := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	for y := range 8 {
		for x := range 16 {
			sheet.SetNRGBA(x, y, color.NRGBA{R: uint8(x / 4 * 60), G: uint8(y / 4 * 200), B: 7, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, sheet); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "art/albedo.png"), buf.Bytes())
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte("version: 1\nimage:\n  format: rgba8\n  mipmaps: false\n  srgb: false\n  maxSize: 2\n  array: {columns: 4, rows: 2}\n"))
	build(t, root, assetbuild.Builder{})

	data, err := os.ReadFile(filepath.Join(root, "assets/albedo.ktx2"))
	if err != nil {
		t.Fatal(err)
	}
	tex, err := ktx2.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if tex.Layers != 8 || tex.Width != 2 || tex.Height != 2 {
		t.Fatalf("texture: %d layers of %dx%d; want 8 layers of 2x2", tex.Layers, tex.Width, tex.Height)
	}
	for layer := range 8 {
		img, err := tex.DecodeLayerRGBA(0, layer)
		if err != nil {
			t.Fatal(err)
		}
		want := sheet.NRGBAAt(layer%4*4, layer/4*4)
		for _, p := range []image.Point{{0, 0}, {1, 1}} {
			if got := img.NRGBAAt(p.X, p.Y); got != want {
				t.Errorf("layer %d pixel %v = %v, want its cell's %v", layer, p, got, want)
			}
		}
	}
}

func TestSidecarSlicesASpriteSheet(t *testing.T) {
	root := newProject(t)
	// A 34x18 sheet with a margin of 1 and spacing of 0 holds two rows of two 16x8 cells; count takes three of them.
	writePNG(t, filepath.Join(root, "art/hero/run.png"), 34, 18, color.NRGBA{R: 90, B: 90, A: 255})
	build(t, root, assetbuild.Builder{})
	if got, want := framesOf(t, root, "assets/atlases/hero.json"), []string{"idle.png", "run.png"}; !slices.Equal(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}

	writeFile(t, filepath.Join(root, "art/hero/run.png.import.yaml"), []byte("version: 1\nimage:\n  slice: {width: 16, height: 8, margin: 1, count: 3}\n"))
	wantSlice := only("atlas assets/atlases/hero", assetbuild.Built)
	wantSlice["manifest gen/assets_gen.go"] = assetbuild.Built
	wantStatuses(t, build(t, root, assetbuild.Builder{}), wantSlice)
	if got, want := framesOf(t, root, "assets/atlases/hero.json"), []string{"idle.png", "run_0.png", "run_1.png", "run_2.png"}; !slices.Equal(got, want) {
		t.Fatalf("sliced frames = %v, want %v", got, want)
	}

	writeFile(t, filepath.Join(root, "art/hero/run.png.import.yaml"), []byte("version: 1\nimage:\n  slice: {width: 16, height: 16, margin: 1}\n"))
	build(t, root, assetbuild.Builder{})
	if got, want := framesOf(t, root, "assets/atlases/hero.json"), []string{"idle.png", "run_0.png", "run_1.png"}; !slices.Equal(got, want) {
		t.Fatalf("frames after editing the slice = %v, want %v", got, want)
	}
}

func TestSidecarPivotsLoadInSpriteAtlas(t *testing.T) {
	root := newProject(t)
	writePNG(t, filepath.Join(root, "art/hero/run.png"), 32, 16, color.NRGBA{R: 90, B: 90, A: 255})
	writeFile(t, filepath.Join(root, "art/hero/idle.png.import.yaml"), []byte("version: 1\nimage:\n  pivot:\n    default: [0.5, 1]\n"))
	writeFile(t, filepath.Join(root, "art/hero/run.png.import.yaml"), []byte("version: 1\nimage:\n  slice: {width: 16, height: 16}\n  pivot:\n    default: [0.5, 0.5]\n    cells:\n      - cell: 1\n        pivot: [0.25, 0.75]\n"))

	build(t, root, assetbuild.Builder{})
	data, err := os.ReadFile(filepath.Join(root, "assets/atlases/hero.json"))
	if err != nil {
		t.Fatal(err)
	}
	atlas, err := sprite.LoadAtlas(core.ImageSource{URI: "asset:hero.png"}, data)
	if err != nil {
		t.Fatalf("sprite.LoadAtlas: %v", err)
	}
	// idle.png is 16x16 with default pivot [0.5, 1] => (8, 16).
	if fr := atlas.Frames["idle.png"]; fr.PivotX != 8 || fr.PivotY != 16 {
		t.Fatalf("idle.png pivot = (%v, %v), want (8, 16)", fr.PivotX, fr.PivotY)
	}
	// run_0.png is 16x16 using sheet default pivot [0.5, 0.5] => (8, 8).
	if fr := atlas.Frames["run_0.png"]; fr.PivotX != 8 || fr.PivotY != 8 {
		t.Fatalf("run_0.png pivot = (%v, %v), want (8, 8)", fr.PivotX, fr.PivotY)
	}
	// run_1.png is 16x16 using cell 1 override [0.25, 0.75] => (4, 12).
	if fr := atlas.Frames["run_1.png"]; fr.PivotX != 4 || fr.PivotY != 12 {
		t.Fatalf("run_1.png pivot = (%v, %v), want (4, 12)", fr.PivotX, fr.PivotY)
	}

	// Updating the pivot changes hero.json's size, so the atlas and manifest rebuild.
	writeFile(t, filepath.Join(root, "art/hero/run.png.import.yaml"), []byte("version: 1\nimage:\n  slice: {width: 16, height: 16}\n  pivot:\n    default: [0.5, 1]\n"))
	wantPivot := only("atlas assets/atlases/hero", assetbuild.Built)
	wantPivot["manifest gen/assets_gen.go"] = assetbuild.Built
	wantStatuses(t, build(t, root, assetbuild.Builder{}), wantPivot)
	data, err = os.ReadFile(filepath.Join(root, "assets/atlases/hero.json"))
	if err != nil {
		t.Fatal(err)
	}
	atlas, err = sprite.LoadAtlas(core.ImageSource{URI: "asset:hero.png"}, data)
	if err != nil {
		t.Fatal(err)
	}
	if fr := atlas.Frames["run_1.png"]; fr.PivotX != 8 || fr.PivotY != 16 {
		t.Fatalf("run_1.png updated pivot = (%v, %v), want (8, 16)", fr.PivotX, fr.PivotY)
	}
}

func TestSidecarSetsLoopAndRate(t *testing.T) {
	root := newProject(t)
	writeFile(t, filepath.Join(root, "sfx/jump.wav.import.yaml"), []byte("version: 1\naudio:\n  rate: 4000\n  loop: {start: 100, end: 1000}\n"))
	build(t, root, assetbuild.Builder{})
	buf, err := audioconv.ReadWAVFile(filepath.Join(root, "assets/jump.wav"))
	if err != nil {
		t.Fatal(err)
	}
	// The source is 1600 frames at 16 kHz; the sidecar's 4 kHz overrides game.yaml's 8 kHz, and the loop scales with it.
	if buf.SampleRate != 4000 || buf.Frames() != 400 || !reflect.DeepEqual(buf.Loop, &audioconv.Loop{Start: 25, End: 250}) {
		t.Fatalf("converted %d Hz, %d frames, loop %+v; want 4000 Hz, 400 frames, loop 25..250", buf.SampleRate, buf.Frames(), buf.Loop)
	}

	writeFile(t, filepath.Join(root, "sfx/jump.wav.import.yaml"), []byte("version: 1\naudio:\n  loop: {start: 800}\n"))
	wantAudio := only("audio assets/jump.wav", assetbuild.Built)
	wantAudio["manifest gen/assets_gen.go"] = assetbuild.Built
	wantStatuses(t, build(t, root, assetbuild.Builder{}), wantAudio)
	if buf, err = audioconv.ReadWAVFile(filepath.Join(root, "assets/jump.wav")); err != nil {
		t.Fatal(err)
	}
	if buf.SampleRate != 8000 || !reflect.DeepEqual(buf.Loop, &audioconv.Loop{Start: 400, End: 800}) {
		t.Fatalf("converted %d Hz with loop %+v; want game.yaml's 8000 Hz with the loop to the end, 400..800", buf.SampleRate, buf.Loop)
	}
}

func TestSidecarRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, file, sidecar, want string
	}{
		{"invalid", "art/albedo.png", "version: 1\nimage: {filter: cubic}\n", `art/albedo.png.import.yaml:2:9: image.filter: importsettings: image: filter "cubic"`},
		{"audio settings on an image", "art/albedo.png", "version: 1\naudio: {rate: 8000}\n", "holds audio settings"},
		{"image settings on a sound", "sfx/jump.wav", "version: 1\nimage: {}\n", "holds image settings"},
		{"slice on a texture", "art/albedo.png", "version: 1\nimage: {slice: {width: 4, height: 4}}\n", "a texture target encodes the whole image"},
		{"pivot on a texture", "art/albedo.png", "version: 1\nimage: {pivot: {default: [0.5, 0.5]}}\n", "pivot sets an atlas frame's pivot"},
		{"pivot cell beyond fitted cells", "art/ui/button.png", "version: 1\nimage: {slice: {width: 4, height: 6}, pivot: {cells: [{cell: 3, pivot: [0.5, 0.5]}]}}\n", "cell 3 is out of range for the 3 cells"},
		{"texture settings in an atlas", "art/ui/button.png", "version: 1\nimage: {filter: nearest, mipmaps: true}\n", "filter, mipmaps are for a texture target"},
		{"slice that does not fit", "art/ui/button.png", "version: 1\nimage: {slice: {width: 16, height: 4}}\n", "no 16x4 cell fits the 12x6 image"},
		{"slice count", "art/ui/button.png", "version: 1\nimage: {slice: {width: 4, height: 6, count: 4}}\n", "count 4 is more than the 3 cells"},
		{"array in an atlas", "art/ui/button.png", "version: 1\nimage: {array: {columns: 2, rows: 1}}\n", "array is for a texture target"},
		{"array that does not divide the image", "art/albedo.png", "version: 1\nimage:\n  array: {columns: 3, rows: 2}\n", "art/albedo.png.import.yaml:3:3: image.array: importsettings: image: array: a 16x16 image does not divide into 3 columns and 2 rows"},
		{"loop with lossy output", "sfx/jump.wav", "version: 1\naudio: {loop: {start: 0}}\n", ""},
		{"loop past the end", "sfx/jump.wav", "version: 1\naudio: {loop: {start: 0, end: 5000}}\n", "not inside sfx/jump.wav's 1600 frames"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := newProject(t)
			if tc.want == "" {
				// game.yaml converts to mp3, which an external encoder writes, to a folder the manifest does not cover, so the sidecar's loop cannot be kept.
				editProject(t, root, "      out: assets/jump.wav\n", "      out: sounds/jump.mp3\n      format: mp3\n")
				tc.want = "loop points need wav output"
			}
			writeFile(t, filepath.Join(root, tc.file+".import.yaml"), []byte(tc.sidecar))
			_, err := tryBuild(root, assetbuild.Builder{Audio: &audioconv.Encoder{Runner: &fakeEncoder{version: "1"}, GOOS: "linux"}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestSourceLoopOutsideTheManifestNeedsWAVOutput(t *testing.T) {
	for _, format := range []string{"aac", "mp3"} {
		t.Run(format, func(t *testing.T) {
			root := newProject(t)
			out := "sounds/jump." + format
			editProject(t, root, "      out: assets/jump.wav\n", "      out: "+out+"\n      format: "+format+"\n")
			encoder := func() assetbuild.Builder {
				return assetbuild.Builder{Audio: &audioconv.Encoder{Runner: &fakeEncoder{version: "1"}, GOOS: "linux"}}
			}
			// A WAV without a loop converts as it always has.
			build(t, root, encoder())

			src := filepath.Join(root, "sfx/jump.wav")
			buf, err := audioconv.ReadWAVFile(src)
			if err != nil {
				t.Fatal(err)
			}
			buf.Loop = &audioconv.Loop{Start: 4, End: 64}
			if err := audioconv.WriteWAVFile(src, buf); err != nil {
				t.Fatal(err)
			}
			_, err = tryBuild(root, encoder())
			want := "sfx/jump.wav: its smpl loop needs wav output or a manifest that lists " + out + ", but " + out + " converts it to " + format + ", which carries none; set format: wav in sfx/jump.wav.import.yaml, or cover the output with assets.manifest in game.yaml"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Build error = %v, want it to mention %q", err, want)
			}

			loopOf := func(sidecar string) *audioconv.Loop {
				t.Helper()
				writeFile(t, filepath.Join(root, "sfx/jump.wav.import.yaml"), []byte(sidecar))
				build(t, root, encoder())
				buf, err := audioconv.ReadWAVFile(filepath.Join(root, out))
				if err != nil {
					t.Fatal(err)
				}
				return buf.Loop
			}
			// format: wav keeps the source's loop, scaled from 16 kHz to game.yaml's 8 kHz.
			if got := loopOf("version: 1\naudio: {format: wav}\n"); !reflect.DeepEqual(got, &audioconv.Loop{Start: 2, End: 32}) {
				t.Fatalf("loop with format: wav = %+v, want 2..32", got)
			}
			// A sidecar loop replaces the source's.
			if got := loopOf("version: 1\naudio: {format: wav, loop: {start: 100}}\n"); !reflect.DeepEqual(got, &audioconv.Loop{Start: 50, End: 800}) {
				t.Fatalf("loop with a sidecar loop = %+v, want 50..800", got)
			}
		})
	}
}

func TestSlicedFrameNamedAsAnImage(t *testing.T) {
	root := newProject(t)
	writePNG(t, filepath.Join(root, "art/hero/run_0.png"), 8, 8, color.NRGBA{G: 90, A: 255})
	writeFile(t, filepath.Join(root, "art/hero/run.png.import.yaml"), []byte("version: 1\nimage: {slice: {width: 8, height: 8}}\n"))
	_, err := tryBuild(root, assetbuild.Builder{})
	if err == nil || !strings.Contains(err.Error(), "two frames of art/hero are named run_0.png") {
		t.Fatalf("Build error = %v, want a frame name clash", err)
	}
}

func TestSidecarSharedByAnAtlasAndATexture(t *testing.T) {
	root := newProject(t)
	editProject(t, root, "  textures:\n", "  textures:\n    - in: art/hero/run.png\n      out: assets/run.ktx2\n")
	// The atlas reads only the slice and the texture target only the filter and format, so neither refuses the other's settings.
	writeFile(t, filepath.Join(root, "art/hero/run.png.import.yaml"), []byte("version: 1\nimage: {filter: nearest, format: rgba8, slice: {width: 8, height: 8}}\n"))
	build(t, root, assetbuild.Builder{})
	if got, want := framesOf(t, root, "assets/atlases/hero.json"), []string{"idle.png", "run_0.png", "run_1.png", "run_2.png", "run_3.png"}; !slices.Equal(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}
	if format, levels, kvd := textureOf(t, root, "assets/run.ktx2"); format != ktx2.FormatRGBA8 || levels != 1 || string(kvd[importsettings.FilterKey]) != "nearest" {
		t.Fatalf("texture: %s, %d levels, filter %q; want the whole image as rgba8, 1 level, nearest", format, levels, kvd[importsettings.FilterKey])
	}
}

func TestSidecarsNoTargetReads(t *testing.T) {
	for _, tc := range []struct {
		name, asset, sidecar string
	}{
		{"mistyped name", "", "art/hero/runn.png.import.yaml"},
		{"no extension", "", "art/hero/run.import.yaml"},
		{"other case", "", "art/Albedo.png.import.yaml"},
		{"image an atlas skips", "art/ui/photo.jpg", "art/ui/photo.jpg.import.yaml"},
		{"in a subfolder of an atlas", "", "art/ui/icons/moon.png.import.yaml"},
		{"beside a sound", "", "sfx/land.wav.import.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := newProject(t)
			if tc.asset != "" {
				writeFile(t, filepath.Join(root, tc.asset), []byte("not read"))
			}
			writeFile(t, filepath.Join(root, tc.sidecar), []byte("version: 1\nimage: {filter: nearest}\n"))
			for _, check := range []bool{false, true} {
				_, err := tryBuild(root, assetbuild.Builder{Check: check})
				if err == nil || !strings.Contains(err.Error(), tc.sidecar+": no target in game.yaml reads") {
					t.Fatalf("Build (Check %v) error = %v, want %s refused", check, err, tc.sidecar)
				}
			}
		})
	}

	// A sidecar outside every folder a target reads from, or hidden, is not looked at.
	root := newProject(t)
	writeFile(t, filepath.Join(root, "docs/shot.png.import.yaml"), []byte("version: 1\nimage: {filter: nearest}\n"))
	writeFile(t, filepath.Join(root, "art/ui/.draft.png.import.yaml"), []byte("version: 1\nimage: {filter: nearest}\n"))
	build(t, root, assetbuild.Builder{})
}

// TestCreditOnlySidecars checks that a sidecar holding only a credit builds like no sidecar, beside an image or a sound a target reads or beside any other file in a folder a target reads from, and that a credit beside a file that is not there is still refused.
func TestCreditOnlySidecars(t *testing.T) {
	const credit = "version: 1\ncredit: {author: Ana, license: CC0-1.0}\n"
	root := newProject(t)
	build(t, root, assetbuild.Builder{})
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte(credit))
	writeFile(t, filepath.Join(root, "art/hero/run.png.import.yaml"), []byte(credit))
	writeFile(t, filepath.Join(root, "sfx/jump.wav.import.yaml"), []byte(credit))
	writeFile(t, filepath.Join(root, "art/ui/photo.jpg"), []byte("not read"))
	writeFile(t, filepath.Join(root, "art/ui/photo.jpg.import.yaml"), []byte(credit))
	// A credit changes no output, so it leaves every target's key as it was.
	wantStatuses(t, build(t, root, assetbuild.Builder{Check: true}), all(assetbuild.UpToDate))
	build(t, root, assetbuild.Builder{})
	if format, levels, kvd := textureOf(t, root, "assets/albedo.ktx2"); format != ktx2.FormatBC1 || levels != 5 || kvd[importsettings.FilterKey] != nil {
		t.Fatalf("with a credit: %s, %d levels, filter %q; want game.yaml's bc1 with mipmaps and no filter", format, levels, kvd[importsettings.FilterKey])
	}
	if got, want := framesOf(t, root, "assets/atlases/hero.json"), []string{"idle.png", "run.png"}; !slices.Equal(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}
	wantStatuses(t, build(t, root, assetbuild.Builder{Check: true}), all(assetbuild.UpToDate))

	// Beside settings, editing the credit, or a comment, still rebuilds nothing, while editing a setting does.
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte("version: 1\nimage: {filter: nearest}\ncredit: {author: Ana, license: CC0-1.0}\n"))
	build(t, root, assetbuild.Builder{})
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte("# Fixed the author's name.\nversion: 1\nimage: {filter: nearest}\ncredit: {author: Ana Lima, license: CC-BY-4.0, notice: Thanks.}\n"))
	wantStatuses(t, build(t, root, assetbuild.Builder{Check: true}), all(assetbuild.UpToDate))
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte("version: 1\nimage: {filter: linear}\ncredit: {author: Ana Lima, license: CC-BY-4.0}\n"))
	if r := build(t, root, assetbuild.Builder{Check: true}); r.Count(assetbuild.Stale) != 1 {
		t.Fatalf("after a filter edit: %d stale targets, want 1", r.Count(assetbuild.Stale))
	}

	for _, missing := range []string{"art/ui/gone.ttf.import.yaml", "art/Albedo.png.import.yaml"} {
		root := newProject(t)
		writeFile(t, filepath.Join(root, missing), []byte(credit))
		_, err := tryBuild(root, assetbuild.Builder{})
		if err == nil || !strings.Contains(err.Error(), missing+": no target in game.yaml reads") {
			t.Fatalf("Build error = %v, want %s refused", err, missing)
		}
	}

	root = newProject(t)
	writeFile(t, filepath.Join(root, "art/ui/font.ttf"), []byte("not read"))
	writeFile(t, filepath.Join(root, "art/ui/font.ttf.import.yaml"), []byte("version: 1\ncredit: {author: Ana, license: CC BY}\n"))
	if _, err := tryBuild(root, assetbuild.Builder{}); err == nil || !strings.Contains(err.Error(), "art/ui/font.ttf.import.yaml:2:") || !strings.Contains(err.Error(), "importsettings: credit: license") {
		t.Fatalf("Build error = %v, want the invalid credit refused", err)
	}
}

func TestAtlasNineSliceSidecar(t *testing.T) {
	root := newProject(t)
	writePNG(t, filepath.Join(root, "art/ui/panel.png"), 32, 24, color.NRGBA{0x2a, 0x4b, 0x7c, 0xff})
	writeFile(t, filepath.Join(root, "art/ui/panel.png.import.yaml"), []byte("version: 1\nimage:\n  nineSlice: {left: 12, top: 7, right: 12, bottom: 7}\n"))

	build(t, root, assetbuild.Builder{})

	packedData, err := os.ReadFile(filepath.Join(root, "assets/atlases/ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	imgSrc := core.ImageSource{URI: "asset:atlases/ui.png"}
	packed, err := sprite.LoadAtlas(imgSrc, packedData)
	if err != nil {
		t.Fatalf("LoadAtlas(packed): %v\n%s", err, packedData)
	}

	asepriteJSON := []byte(`{
		"frames": {
			"panel.png": {"frame": {"x":0,"y":0,"w":32,"h":24}, "sourceSize": {"w":32,"h":24}, "duration": 100}
		},
		"meta": {
			"scale": "1",
			"slices": [
				{
					"name": "panel.png",
					"keys": [{"frame": 0, "bounds": {"x":0,"y":0,"w":32,"h":24}, "center": {"x":12,"y":7,"w":8,"h":10}}]
				}
			]
		}
	}`)
	aseprite, err := sprite.LoadAtlas(imgSrc, asepriteJSON)
	if err != nil {
		t.Fatalf("LoadAtlas(aseprite): %v", err)
	}
	if !reflect.DeepEqual(packed.Slices, aseprite.Slices) {
		t.Fatalf("packed Slices = %+v, want Aseprite Slices %+v", packed.Slices, aseprite.Slices)
	}

	// Editing nineSlice invalidates the cache and rebuilds only the UI atlas.
	writeFile(t, filepath.Join(root, "art/ui/panel.png.import.yaml"), []byte("version: 1\nimage:\n  nineSlice: {left: 8, top: 5, right: 8, bottom: 5}\n"))
	if r := build(t, root, assetbuild.Builder{Check: true}); r.Count(assetbuild.Stale) != 1 {
		t.Fatalf("after nineSlice edit: %d stale targets, want 1", r.Count(assetbuild.Stale))
	}

	// Overlapping insets against the PNG's 32x24 bounds fail with sidecar file, line, and fix.
	writeFile(t, filepath.Join(root, "art/ui/panel.png.import.yaml"), []byte("version: 1\nimage:\n  nineSlice: {left: 16, top: 7, right: 16, bottom: 7}\n"))
	_, err = tryBuild(root, assetbuild.Builder{})
	if err == nil || !strings.Contains(err.Error(), "overlaps across 32px width") {
		t.Fatalf("overlapping insets error = %v, want width overlap error", err)
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("error %v is not a *loaderr.Error", err)
	}
	if le.File != "art/ui/panel.png.import.yaml" || le.Line != 3 || le.Fix == "" {
		t.Fatalf("loaderr = %+v, want file=art/ui/panel.png.import.yaml, line=3, non-empty Fix", le)
	}

	// nineSlice on a texture-only image is refused.
	root = newProject(t)
	writeFile(t, filepath.Join(root, "art/albedo.png.import.yaml"), []byte("version: 1\nimage:\n  nineSlice: {left: 4, top: 4, right: 4, bottom: 4}\n"))
	if _, err := tryBuild(root, assetbuild.Builder{}); err == nil || !strings.Contains(err.Error(), "nineSlice sets an atlas frame's nine-slice insets") {
		t.Fatalf("texture-only nineSlice error = %v, want atlas refusal", err)
	}
}

func TestBuildLeavesPluginSourcesAloneAndReportsThem(t *testing.T) {
	root := newProject(t)

	// Plugin-owned source inside a folder scanned by an atlas target AND outside any target folder.
	writeFile(t, filepath.Join(root, "art/hero/rig.skel.json"), []byte(`{"bones":[]}`))
	writeFile(t, filepath.Join(root, "art/hero/rig.skel.json.import.yaml"), []byte("version: 2\nplugin:\n  importer: skelkit.skeleton\n  settings:\n    scale: 0.5\n"))
	writeFile(t, filepath.Join(root, "dialogue/intro.ink"), []byte("Hello!\n"))
	writeFile(t, filepath.Join(root, "dialogue/intro.ink.import.yaml"), []byte("version: 2\nplugin:\n  importer: inky.script\n"))

	r := build(t, root, assetbuild.Builder{})
	want := []assetbuild.PluginSource{
		{Path: "art/hero/rig.skel.json", Sidecar: "art/hero/rig.skel.json.import.yaml", Importer: "skelkit.skeleton"},
		{Path: "dialogue/intro.ink", Sidecar: "dialogue/intro.ink.import.yaml", Importer: "inky.script"},
	}
	if !reflect.DeepEqual(r.PluginSources, want) {
		t.Fatalf("PluginSources = %+v, want %+v", r.PluginSources, want)
	}
	// Source files remain untouched.
	got, err := os.ReadFile(filepath.Join(root, "art/hero/rig.skel.json"))
	if err != nil || string(got) != `{"bones":[]}` {
		t.Fatalf("plugin source modified: %q, err=%v", got, err)
	}

	// A dangling plugin sidecar in a target folder (whose source file does not exist) is still refused.
	writeFile(t, filepath.Join(root, "art/hero/missing.skel.json.import.yaml"), []byte("version: 2\nplugin:\n  importer: skelkit.skeleton\n"))
	if _, err := tryBuild(root, assetbuild.Builder{}); err == nil || !strings.Contains(err.Error(), "missing.skel.json") {
		t.Fatalf("dangling plugin sidecar error = %v, want refusal naming missing.skel.json", err)
	}
}
