package gamecli

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/atlaspack"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/spriteframes"
)

// spriteCommand turns raw frames into an atlas and a flipbook clip through pkg/tooling/spriteframes.
var spriteCommand = &command{
	name:    "sprite",
	args:    "frames",
	summary: "Turn a directory of PNG frames or a GIF into a keyed, looped and anchored sprite atlas with an animation clip",
	define:  defineSprite,
	complete: map[string]completion{
		"anchor": oneOf(string(spriteframes.AnchorBottomCenter), string(spriteframes.AnchorCenter)),
		"":       oneOf("frames"),
	},
}

func defineSprite(a *app, fs *flag.FlagSet) func() error {
	in := inFlag(fs, "", "directory of PNG frames, read in name order, or an animated GIF (required)")
	out := outFlag(fs, ".", "output directory for the atlas PNG and JSON and the animation clip")
	name := fs.String("name", "animation", "base name of the atlas, its frames (<name>_000, ...) and the clip")
	fps := fs.Float64("fps", 12, "clip frame rate")
	loop := fs.Bool("loop", true, "make the clip loop")
	key := fs.String("key", "", "chroma key colour as #rrggbb; empty keeps the frames' own alpha")
	tolerance := fs.Int("tolerance", 32, "RGB distance from -key at or below which a pixel becomes transparent")
	softness := fs.Int("softness", 16, "width of the alpha ramp above -tolerance")
	despill := fs.Float64("despill", 0, "strength from 0 to 1 of removing the key colour's tint from edge pixels")
	seam := fs.Bool("seam", false, "keep only the run of frames whose end best matches its start, dropping a duplicate end frame")
	minFrames := fs.Int("min-frames", 2, "fewest frames -seam keeps")
	maxFrames := fs.Int("max-frames", 0, "most frames -seam keeps (0 for no limit)")
	anchor := fs.String("anchor", string(spriteframes.AnchorBottomCenter), "where each frame's subject sits in the shared cell: bottom-center or center")
	width := fs.Int("width", 0, "nearest-neighbor output width, with -height (0 keeps the source size)")
	height := fs.Int("height", 0, "nearest-neighbor output height, with -width (0 keeps the source size)")
	padding := fs.Int("padding", 1, "transparent pixels between atlas frames")

	return func() error {
		if fs.NArg() == 0 || fs.Arg(0) != "frames" {
			return usagef("expected the frames verb, as in game sprite frames -in <dir | file.gif>")
		}
		// Flags may also follow the verb: game sprite frames -in frames -key '#00ff00'.
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return err
			}
			return errUsageReported
		}
		if fs.NArg() > 0 {
			return usagef("unexpected arguments %q", fs.Args())
		}
		if *in == "" {
			return usagef("-in is required")
		}
		if *tolerance < 0 || *tolerance > 255 || *softness < 0 || *softness > 255 {
			return usagef("-tolerance and -softness must be between 0 and 255")
		}
		if (*width == 0) != (*height == 0) || *width < 0 || *height < 0 {
			return usagef("-width and -height must both be positive, or both 0")
		}
		pivot := &atlaspack.Pivot{X: 0.5, Y: 1}
		switch spriteframes.AnchorMode(*anchor) {
		case spriteframes.AnchorBottomCenter:
		case spriteframes.AnchorCenter:
			pivot.Y = 0.5
		default:
			return usagef("-anchor %q must be bottom-center or center", *anchor)
		}
		var keyColor color.NRGBA
		if *key != "" {
			c, err := parseHexColor(*key)
			if err != nil {
				return usagef("-key: %v", err)
			}
			keyColor = c
		}

		frames, err := readSpriteFrames(*in)
		if err != nil {
			return err
		}
		if *key != "" {
			if frames, err = spriteframes.ChromaKey(frames, spriteframes.KeyOptions{Color: keyColor, Tolerance: uint8(*tolerance), Softness: uint8(*softness), Despill: *despill}); err != nil {
				return err
			}
		}
		if *width > 0 {
			if frames, err = spriteframes.ResizeNearest(frames, *width, *height); err != nil {
				return err
			}
		}
		if *seam {
			if _, _, frames, err = spriteframes.LoopSeam(frames, spriteframes.SeamOptions{MinFrames: *minFrames, MaxFrames: *maxFrames}); err != nil {
				return err
			}
		}
		if frames, err = spriteframes.Anchor(frames, spriteframes.AnchorMode(*anchor)); err != nil {
			return err
		}

		inputs := make([]atlaspack.Input, len(frames))
		names := make([]string, len(frames))
		for i, f := range frames {
			names[i] = fmt.Sprintf("%s_%03d", *name, i)
			inputs[i] = atlaspack.Input{Name: names[i], Image: f, Pivot: pivot}
		}
		opts := atlaspack.DefaultOptions()
		opts.Name, opts.Padding, opts.Trim = *name, *padding, false
		packed, err := atlaspack.PackImages(inputs, opts)
		if err != nil {
			return err
		}
		clip, err := animclip.FromFrames(*name, names, *fps, *loop)
		if err != nil {
			return err
		}
		encoded, err := resource.Encode(clip)
		if err != nil {
			return err
		}
		written, err := packed.Write(*out)
		if err != nil {
			return err
		}
		clipPath := filepath.Join(*out, *name+".animation.yaml")
		if err := os.WriteFile(clipPath, encoded, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "wrote %s and %s (%d frames at %g fps)\n", strings.Join(written, ", "), clipPath, len(names), *fps)
		return nil
	}
}

// readSpriteFrames reads the PNG files of a directory in name order, or every frame of a GIF composited as a player shows it.
func readSpriteFrames(input string) ([]*image.NRGBA, error) {
	info, err := os.Stat(input)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return readGIFFrames(input)
	}
	ents, err := os.ReadDir(input)
	if err != nil {
		return nil, err
	}
	var out []*image.NRGBA
	for _, ent := range ents {
		if ent.IsDir() || !strings.EqualFold(filepath.Ext(ent.Name()), ".png") {
			continue
		}
		f, err := os.Open(filepath.Join(input, ent.Name()))
		if err != nil {
			return nil, err
		}
		img, err := png.Decode(f)
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", ent.Name(), err)
		}
		out = append(out, toNRGBA(img))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no PNG files in %s", input)
	}
	return out, nil
}

// readGIFFrames composites every frame of the GIF at path onto its logical screen, honouring each frame's disposal, since a GIF stores most frames as changed sub-rectangles.
func readGIFFrames(path string) ([]*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	g, err := gif.DecodeAll(f)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if len(g.Image) == 0 {
		return nil, fmt.Errorf("%s has no frames", path)
	}
	screen := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	if screen.Empty() {
		for _, img := range g.Image {
			screen = screen.Union(img.Bounds())
		}
	}
	canvas := image.NewNRGBA(screen)
	out := make([]*image.NRGBA, len(g.Image))
	for i, img := range g.Image {
		var disposal byte
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		var saved *image.NRGBA
		if disposal == gif.DisposalPrevious {
			saved = cloneNRGBA(canvas)
		}
		draw.Draw(canvas, img.Bounds(), img, img.Bounds().Min, draw.Over)
		out[i] = cloneNRGBA(canvas)
		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, img.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = saved
		}
	}
	return out, nil
}

func cloneNRGBA(src *image.NRGBA) *image.NRGBA {
	dst := image.NewNRGBA(src.Rect)
	dst.Pix = slices.Clone(src.Pix)
	return dst
}

func toNRGBA(src image.Image) *image.NRGBA {
	dst := image.NewNRGBA(src.Bounds())
	draw.Draw(dst, dst.Rect, src, src.Bounds().Min, draw.Src)
	return dst
}

// parseHexColor parses #rrggbb, with or without the #.
func parseHexColor(s string) (color.NRGBA, error) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return color.NRGBA{}, fmt.Errorf("%q is not #rrggbb", s)
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("%q is not #rrggbb", s)
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, nil
}
