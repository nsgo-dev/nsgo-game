package gamecli

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	spriteKey  = color.NRGBA{G: 255, A: 255}
	spriteBody = color.NRGBA{R: 200, G: 30, B: 30, A: 255}
)

// spriteFrame is a 24x24 green-screen frame with a 4x6 subject whose top-left corner is at (x, y).
func spriteFrame(x, y int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for py := range 24 {
		for px := range 24 {
			c := spriteKey
			if px >= x && px < x+4 && py >= y && py < y+6 {
				c = spriteBody
			}
			img.SetNRGBA(px, py, c)
		}
	}
	return img
}

// spriteFixturePositions drift the subject around the canvas; the last repeats the first, as a loop rendered one frame too long does.
var spriteFixturePositions = []image.Point{{2, 3}, {9, 5}, {14, 12}, {6, 15}, {2, 3}}

func writeSpriteFrameDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for i, p := range spriteFixturePositions {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("walk_%02d.png", i)))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, spriteFrame(p.X, p.Y)); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// writeSpriteGIF writes the fixture as a GIF whose later frames are only the changed sub-rectangle, so reading it right needs compositing.
func writeSpriteGIF(t *testing.T) string {
	t.Helper()
	g := &gif.GIF{Config: image.Config{Width: 24, Height: 24, ColorModel: color.Palette{spriteKey, spriteBody}}}
	prev := spriteFrame(spriteFixturePositions[0].X, spriteFixturePositions[0].Y)
	for i, p := range spriteFixturePositions {
		full := spriteFrame(p.X, p.Y)
		r := full.Bounds()
		if i > 0 {
			r = changed(prev, full)
		}
		pal := image.NewPaletted(r, []color.Color{spriteKey, spriteBody})
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				pal.Set(x, y, full.At(x, y))
			}
		}
		g.Image = append(g.Image, pal)
		g.Delay = append(g.Delay, 8)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
		prev = full
	}
	path := filepath.Join(t.TempDir(), "walk.gif")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f, g); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// changed is the smallest rectangle holding every pixel that differs between a and b.
func changed(a, b *image.NRGBA) image.Rectangle {
	var r image.Rectangle
	for y := range 24 {
		for x := range 24 {
			if a.NRGBAAt(x, y) != b.NRGBAAt(x, y) {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

// runSpriteFrames runs game sprite frames on in with the fixture's flags and returns the output directory.
func runSpriteFrames(t *testing.T, in string) string {
	t.Helper()
	out := t.TempDir()
	a, _, stderr := newTestApp(t)
	args := []string{"sprite", "frames", "-in", in, "-out", out, "-name", "walk", "-key", "#00ff00", "-despill", "1", "-seam", "-fps", "8"}
	if code := run(args, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	return out
}

func TestSpriteFramesWritesLoadableDeterministicOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   func(*testing.T) string
	}{
		{"directory", writeSpriteFrameDir},
		{"gif", writeSpriteGIF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in(t)
			first, second := runSpriteFrames(t, in), runSpriteFrames(t, in)
			for _, file := range []string{"walk.png", "walk.json", "walk.animation.yaml"} {
				a, err := os.ReadFile(filepath.Join(first, file))
				if err != nil {
					t.Fatal(err)
				}
				b, err := os.ReadFile(filepath.Join(second, file))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(a, b) {
					t.Errorf("%s differs between two runs", file)
				}
			}

			data, err := os.ReadFile(filepath.Join(first, "walk.json"))
			if err != nil {
				t.Fatal(err)
			}
			atlas, err := sprite.LoadAtlas(core.ImageSource{URI: "asset:walk.png"}, data)
			if err != nil {
				t.Fatal(err)
			}
			clipData, err := os.ReadFile(filepath.Join(first, "walk.animation.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			clip, err := resource.ParseAs[*resource.Animation](clipData)
			if err != nil {
				t.Fatal(err)
			}
			if !clip.Loop || len(clip.Tracks) != 1 {
				t.Fatalf("clip = %+v, want one looping frame track", clip)
			}
			keys := clip.Tracks[0].Frames
			// -seam drops the duplicate last frame.
			if len(keys) != len(spriteFixturePositions)-1 || len(atlas.Frames) != len(keys) {
				t.Fatalf("clip has %d frames and atlas %d, want %d", len(keys), len(atlas.Frames), len(spriteFixturePositions)-1)
			}
			for _, k := range keys {
				f, ok := atlas.Frames[k.Frame]
				if !ok {
					t.Fatalf("clip frame %q is not in the atlas", k.Frame)
				}
				if f.Width != 4 || f.Height != 6 || f.PivotX != 2 || f.PivotY != 6 {
					t.Errorf("frame %s = %vx%v pivot (%v, %v), want 4x6 cells with a bottom-center pivot", k.Frame, f.Width, f.Height, f.PivotX, f.PivotY)
				}
			}

			pf, err := os.Open(filepath.Join(first, "walk.png"))
			if err != nil {
				t.Fatal(err)
			}
			defer pf.Close()
			page, err := png.Decode(pf)
			if err != nil {
				t.Fatal(err)
			}
			for name, f := range atlas.Frames {
				for y := int(f.Y); y < int(f.Y+f.H); y++ {
					for x := int(f.X); x < int(f.X+f.W); x++ {
						if c := color.NRGBAModel.Convert(page.At(x, y)).(color.NRGBA); c != spriteBody {
							t.Fatalf("frame %s pixel (%d, %d) = %v, want only the subject with the key removed", name, x, y, c)
						}
					}
				}
			}
		})
	}
}

func TestSpriteFramesUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"sprite"}, "expected the frames verb"},
		{[]string{"sprite", "cut", "-in", "x"}, "expected the frames verb"},
		{[]string{"sprite", "frames"}, "-in is required"},
		{[]string{"sprite", "frames", "-in", "x", "-anchor", "top"}, "-anchor"},
		{[]string{"sprite", "frames", "-in", "x", "-width", "8"}, "-width and -height"},
		{[]string{"sprite", "frames", "-in", "x", "-key", "green"}, "-key"},
		{[]string{"sprite", "frames", "-in", "x", "extra"}, "unexpected arguments"},
	} {
		a, _, stderr := newTestApp(t)
		if code := run(tc.args, a); code != 2 {
			t.Errorf("%q exit %d, want 2 (stderr: %s)", tc.args, code, stderr)
		}
		if !strings.Contains(stderr.String(), tc.want) {
			t.Errorf("%q stderr = %q, want %q", tc.args, stderr, tc.want)
		}
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"sprite", "frames", "-in", filepath.Join(t.TempDir(), "missing")}, a); code != 1 {
		t.Fatalf("missing input exit %d, want 1 (stderr: %s)", code, stderr)
	}
}
