package gamecli

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/texseam"
)

// texCommand encodes PNG and JPEG textures into KTX2 v2.0 containers, with optional mipmaps, sRGB metadata and BC1, BC3, BC7, ETC2, ETC2 RGBA, ASTC 4x4, UASTC or RGBA8 encoding, taking the settings of the import settings sidecar beside the input under the flags given. It also checks and repairs wrap seams, rescales to a power of two and derives normal and roughness maps and a material draft in deterministic Go.
var texCommand = &command{
	name:    "tex",
	args:    "[input.png|input.jpg]",
	summary: "Encode a PNG or JPEG texture into KTX2 as BC1, BC3, BC7, ETC2, ETC2 RGBA, ASTC 4x4, UASTC or RGBA8 with optional mipmaps, or check seams, rescale to a power of two and derive normal and roughness maps and a material draft",
	define:  defineTex,
	complete: map[string]completion{
		"format": oneOf(string(ktx2.FormatBC1), string(ktx2.FormatBC3), string(ktx2.FormatBC7), string(ktx2.FormatETC2), string(ktx2.FormatETC2RGBA), string(ktx2.FormatASTC4x4), string(ktx2.FormatUASTC), string(ktx2.FormatRGBA8)),
		"o":      filePaths,
		"":       filePaths,
	},
}

func defineTex(a *app, fs *flag.FlagSet) func() error {
	formatFlag := fs.String("format", "rgba8", "output format: bc1, bc3, bc7, etc2, etc2-rgba, astc4x4, uastc, or rgba8")
	mipmaps := fs.Bool("mipmaps", false, "generate full mipmap chain down to 1x1")
	srgb := fs.Bool("srgb", false, "encode as sRGB with linear-light mipmap filtering")
	seamCheck := fs.Bool("seamless-check", false, "check wrap seams and fail when the edge ratio exceeds 1.3")
	seamFix := fs.Bool("seamless-fix", false, "repair wrap seams and write a PNG output")
	pot := fs.Bool("pot", false, "rescale each axis up to the next power of two and write a PNG output")
	sprite := fs.Bool("sprite", false, "treat the input as a sprite that does not repeat: clamp edge sampling and use the screen-down green channel for normals")
	normalOut := fs.Bool("normal", false, "derive a tangent-space normal PNG from the input")
	roughOut := fs.Bool("roughness", false, "derive a roughness PNG from the input")
	material := fs.Bool("material", false, "write a .material.yaml draft naming the texture and its normal and roughness maps")
	inArg := inFlag(fs, "", "input PNG/JPEG file path (alternative to the positional argument)")
	outArg := outFlag(fs, "", "output path of the one PNG or .ktx2 this run writes (defaults to a name beside the input)")
	fs.StringVar(outArg, "o", "", "shorthand for -out")

	return func() error {
		inPath := strings.TrimSpace(*inArg)
		switch {
		case inPath == "" && fs.NArg() != 1:
			return usagef("expected exactly one input image path")
		case inPath == "":
			inPath = fs.Arg(0)
		case fs.NArg() > 0:
			return usagef("specify either -in or a positional input path, not both")
		}
		if *seamCheck || *seamFix || *pot || *normalOut || *roughOut || *material {
			data, err := os.ReadFile(inPath)
			if err != nil {
				return err
			}
			img, _, err := image.Decode(strings.NewReader(string(data)))
			if err != nil {
				return err
			}
			mode, green := texseam.Wrap, texseam.GreenUp
			if *sprite {
				mode, green = texseam.Clamp, texseam.GreenDown
			}
			report := texseam.Check(img)
			if *seamCheck {
				fmt.Fprintf(a.stdout, "seamless: pass=%t x=%.3f y=%.3f threshold=%.3f\n", report.Pass, report.WrapXRatio, report.WrapYRatio, report.Threshold)
				if !report.Pass {
					return fmt.Errorf("texture is not seamless")
				}
			}
			// The image carried through the operations is the texture until a map is derived from it; suffix names the file of whichever stage wrote the final PNG.
			suffix := ""
			if *seamFix {
				img = texseam.Fix(img, texseam.FixOptions{})
				suffix = "seamless"
			}
			if *pot {
				b := img.Bounds()
				img = texseam.Scale(img, texseam.PowerOfTwoSize(b.Dx()), texseam.PowerOfTwoSize(b.Dy()), mode)
				suffix = "pot"
			}
			if *normalOut {
				img = texseam.Normal(texseam.Height(img, 1, mode), 1, mode, green)
				suffix = "normal"
			}
			if *roughOut {
				img = texseam.Roughness(texseam.Height(img, 1, mode), 1)
				suffix = "roughness"
			}
			var wrote string
			if suffix != "" {
				wrote = strings.TrimSpace(*outArg)
				if wrote == "" {
					wrote = texDerivedPath(inPath, suffix)
				}
				f, err := os.Create(wrote)
				if err != nil {
					return err
				}
				defer f.Close()
				if err := png.Encode(f, img); err != nil {
					return err
				}
				fmt.Fprintf(a.stdout, "wrote %s\n", wrote)
			}
			if *material {
				draft := texDerivedPath(inPath, "") + ".material.yaml"
				texture := inPath
				if suffix == "seamless" || suffix == "pot" {
					texture = wrote
				}
				normalMap, roughnessMap := texDerivedPath(inPath, "normal"), texDerivedPath(inPath, "roughness")
				if suffix == "normal" {
					normalMap = wrote
				}
				if suffix == "roughness" {
					roughnessMap = wrote
				}
				if err := writeMaterialDraft(draft, texProjectRoot(inPath), texture, normalMap, roughnessMap); err != nil {
					return err
				}
				fmt.Fprintf(a.stdout, "wrote %s\n", draft)
			}
			return nil
		}

		// The sidecar beside the input sets what the flags given leave alone, as game assets applies it to a texture target, its array cutting the image into a texture array's layers. slice is an atlas's setting, and a texture holds the whole image, so it is not read here.
		side, err := readSidecar(inPath, "image")
		if err != nil {
			return err
		}
		set := setFlags(fs)
		var filter string
		var array *importsettings.TextureArray
		if side != nil {
			im := side.Image
			if im.Format != "" && !set["format"] {
				*formatFlag = im.Format
			}
			if im.Mipmaps != nil && !set["mipmaps"] {
				*mipmaps = *im.Mipmaps
			}
			if im.SRGB != nil && !set["srgb"] {
				*srgb = *im.SRGB
			}
			filter = im.Filter
			array = im.Array
		}
		format, err := ktx2.ParseFormat(*formatFlag)
		if err != nil {
			return usagef("%v", err)
		}

		dest := strings.TrimSpace(*outArg)
		if dest == "" {
			dest = strings.TrimSuffix(inPath, filepath.Ext(inPath)) + ".ktx2"
		}
		opts := ktx2.Options{
			Format:  format,
			Mipmaps: *mipmaps,
			SRGB:    *srgb,
		}
		summary := fmt.Sprintf("format=%s mipmaps=%t srgb=%t", format, *mipmaps, *srgb)
		if filter != "" {
			opts.KVD = map[string]string{importsettings.FilterKey: filter}
			summary += " filter=" + filter
		}
		if array != nil {
			if err := encodeTexArray(inPath, dest, *array, opts); err != nil {
				return err
			}
			summary += fmt.Sprintf(" array=%dx%d", array.Columns, array.Rows)
		} else if err := ktx2.EncodeFile(inPath, dest, opts); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "wrote %s (%s)\n", dest, summary)
		return nil
	}
}

// encodeTexArray cuts the image at inPath into the cells of array and writes them to outPath as the layers of a KTX2 texture array, as game assets writes a texture target whose sidecar sets image.array.
func encodeTexArray(inPath, outPath string, array importsettings.TextureArray, opts ktx2.Options) error {
	f, err := os.Open(inPath)
	if err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("decode image %q: %w", inPath, err)
	}
	layers, err := array.Layers(img)
	if err != nil {
		return fmt.Errorf("%s: %w", importsettings.Path(inPath), err)
	}
	data, err := ktx2.EncodeArray(layers, opts)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(outPath); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(outPath, data, 0o644)
}

// texDerivedPath returns the path game tex writes beside inPath for a derived output with suffix, or the input path itself when suffix is empty.
func texDerivedPath(inPath, suffix string) string {
	base := strings.TrimSuffix(inPath, filepath.Ext(inPath))
	if suffix == "" {
		return base
	}
	return base + "_" + suffix + ".png"
}

// texProjectRoot returns the directory holding the game.yaml of the project the input at path belongs to, or "" when no game.yaml is found at or above it.
func texProjectRoot(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	dir := filepath.Dir(abs)
	for {
		if _, err := os.Stat(filepath.Join(dir, "game.yaml")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// texAssetReference returns the slash-separated path a material in the project at root names for the file at path. Without a project root it returns the file's base name, which is right when the material sits beside it.
func texAssetReference(root, path string) string {
	if root != "" {
		if abs, err := filepath.Abs(path); err == nil {
			if rel, relErr := filepath.Rel(root, abs); relErr == nil {
				if ref := filepath.ToSlash(rel); fs.ValidPath(ref) {
					return ref
				}
			}
		}
	}
	return filepath.ToSlash(filepath.Base(path))
}

// writeMaterialDraft writes a deterministic material resource at path that names texture as its surface and normalMap and roughnessMap as its derived maps, with repeating texture coordinates for a tile.
func writeMaterialDraft(path, root, texture, normalMap, roughnessMap string) error {
	repeat := true
	m := &resource.Material{
		Header:       resource.NewHeader(resource.KindMaterial),
		Texture:      texAssetReference(root, texture),
		NormalMap:    &resource.TextureMap{Texture: texAssetReference(root, normalMap)},
		RoughnessMap: texAssetReference(root, roughnessMap),
		Repeat:       &repeat,
	}
	data, err := resource.Encode(m)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
