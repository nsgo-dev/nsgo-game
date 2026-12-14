package cycles3d

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/oneo-dev/nsgo-cycles/pkg/bake"
	"github.com/oneo-dev/nsgo-cycles/pkg/pathtrace"
	"github.com/oneo-dev/nsgo-cycles/pkg/scene"
)

// Lightmap file formats ([BakeOptions].Format).
const (
	// FormatRGBM stores lightmaps as 8-bit RGBM PNG files (render3d.LightmapRGBM), small and fast to load, holding values up to the RGBM range.
	FormatRGBM = "rgbm"
	// FormatHDR stores lightmaps as Radiance .hdr files, larger and holding any value.
	FormatHDR = "hdr"
)

// Bake defaults.
const (
	// DefaultLightmapSize is the width and height of a lightmap in texels when [BakeOptions].Size is 0.
	DefaultLightmapSize = 512
	// DefaultMargin is how many texels a lightmap spreads past its UV islands when [BakeOptions].Margin is 0.
	DefaultMargin = 16
)

// BakeOptions configure the lightmaps [Convert] bakes. The path tracer takes its bounce limits, seed, adaptive sampling and time limit from the scene's render settings.
type BakeOptions struct {
	// Size is the width and height of each object's lightmap in texels; 0 means DefaultLightmapSize.
	Size int
	// Samples is the number of paths per texel; 0 takes the scene's render samples.
	Samples int
	// Threads limits the goroutines that trace; 0 uses every core.
	Threads int
	// Denoise filters each lightmap with the path tracer's denoiser, guided by albedo and normal.
	Denoise bool
	// UVMap names the UV map lightmaps follow. Empty takes, for each object, its second UV map in export order (glTF's TEXCOORD_1), or its only one. The map must export as TEXCOORD_0 or TEXCOORD_1: its object's active map, or the first other one.
	UVMap string
	// Margin is how many texels a lightmap spreads past its UV islands, so filtering and mipmaps never read the black around them; 0 means DefaultMargin.
	Margin int
	// Format is FormatRGBM or FormatHDR; empty means FormatRGBM.
	Format string
	// RGBMMaxRange is the largest value an RGBM lightmap holds; 0 means render3d.DefaultRGBMMaxRange. Brighter texels clip, with a warning.
	RGBMMaxRange float32
}

func (b *BakeOptions) normalize() error {
	if b.Size == 0 {
		b.Size = DefaultLightmapSize
	}
	if b.Margin == 0 {
		b.Margin = DefaultMargin
	}
	if b.Format == "" {
		b.Format = FormatRGBM
	}
	switch {
	case b.Size < 1 || b.Size > 16384:
		return fmt.Errorf("cycles3d: lightmap size must be 1 to 16384 texels, got %d", b.Size)
	case b.Samples < 0:
		return fmt.Errorf("cycles3d: samples must not be negative, got %d", b.Samples)
	case b.Threads < 0:
		return fmt.Errorf("cycles3d: threads must not be negative, got %d", b.Threads)
	case b.Format != FormatRGBM && b.Format != FormatHDR:
		return fmt.Errorf("cycles3d: unknown lightmap format %q; use %q or %q", b.Format, FormatRGBM, FormatHDR)
	case !(b.RGBMMaxRange >= 0) || math.IsInf(float64(b.RGBMMaxRange), 0):
		return fmt.Errorf("cycles3d: the RGBM range must be a positive number or 0, got %g", b.RGBMMaxRange)
	}
	return nil
}

// lightmapUV returns the name of the UV map the object's lightmap follows and the glTF TEXCOORD set nsgo-cycles' export writes it to: the active map first, then the others in order.
func (c *converter) lightmapUV(name, want string) (string, int, error) {
	sm, err := c.s.EvaluatedMesh(name, scene.RenderMode)
	if err != nil {
		return "", 0, err
	}
	g, err := sm.Geometry()
	if err != nil {
		return "", 0, err
	}
	names := g.UVMapNames()
	active := g.ActiveUVIndex()
	order := make([]int, 0, len(names))
	if active >= 0 {
		order = append(order, active)
	}
	for i := range names {
		if i != active {
			order = append(order, i)
		}
	}
	if len(order) == 0 {
		return "", 0, errors.New("it has no UV map")
	}
	k := min(1, len(order)-1)
	if want != "" {
		i := g.UVMapIndex(want)
		if i < 0 {
			return "", 0, fmt.Errorf("it has no UV map %q; its maps: %s", want, strings.Join(names, ", "))
		}
		k = slices.Index(order, i)
		if k > 1 {
			return "", 0, fmt.Errorf("its UV map %q exports as TEXCOORD_%d; make it the active map or the first other one", want, k)
		}
	}
	return names[order[k]], k, nil
}

// bake bakes the lightmaps of the mesh objects, binds them in a sidecar and marks the baked objects and the lights in doc.
func (c *converter) bake(ctx context.Context, doc *sceneformat.SceneDoc, glb []byte) error {
	bo := *c.opts.Bake
	if err := bo.normalize(); err != nil {
		return err
	}
	model, err := gltf.Load(glb, nil)
	if err != nil {
		return fmt.Errorf("cycles3d: read back the model: %w", err)
	}
	data, err := pathtrace.Compile(c.s)
	if err != nil {
		return fmt.Errorf("cycles3d: compile the scene for baking: %w", err)
	}
	sidecar := &render3d.LightmapSidecarDoc{Version: render3d.LightmapSidecarVersion}
	uv2Path := c.file(c.opts.Name + ".uv2.bin")
	var uv2 []byte
	stems := map[string]bool{}
	baked := map[string]bool{}
	for _, name := range c.meshes {
		uvName, k, err := c.lightmapUV(name, bo.UVMap)
		if err != nil {
			c.warn("object %s: no lightmap: %v", name, err)
			continue
		}
		prims := modelPrimitives(model, name)
		if len(prims) == 0 {
			continue
		}
		o := bake.Options{Options: pathtrace.SceneOptions(c.s), Type: bake.Diffuse, Object: name, UVMap: uvName, Margin: bo.Margin, NoColor: true}
		o.Width, o.Height = bo.Size, bo.Size
		if bo.Samples > 0 {
			o.Samples = bo.Samples
		}
		o.Threads, o.Denoise = bo.Threads, bo.Denoise
		m, err := bake.Bake(ctx, c.s, data, o, nil)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("cycles3d: bake object %q: %w", name, err)
		}
		c.res.Bakes = append(c.res.Bakes, m.Report)
		if m.Report.Overlaps > 0 {
			c.warn("object %s: %d lightmap texels lie under more than one face of UV map %q; give it a map without overlaps", name, m.Report.Overlaps, uvName)
		}
		atlas := render3d.LightmapAtlasDoc{ID: name, Width: m.Width, Height: m.Height, Encoding: bo.Format}
		file, err := c.encodeLightmap(m, &bo, name)
		if err != nil {
			return err
		}
		stem := uniqueStem(stems, fileStem(name))
		if bo.Format == FormatHDR {
			atlas.Path = c.file(fmt.Sprintf("%s.%s.lightmap.hdr", c.opts.Name, stem))
		} else {
			atlas.Path = c.file(fmt.Sprintf("%s.%s.lightmap.png", c.opts.Name, stem))
			if bo.RGBMMaxRange > 0 {
				atlas.RGBMMaxRange = bo.RGBMMaxRange
			}
		}
		c.res.Files[atlas.Path] = file
		sidecar.Atlases = append(sidecar.Atlases, atlas)

		// Every primitive of the object's mesh shares one vertex array, so one UV2 slice serves all its parts.
		src := render3d.LightmapUV2Doc{Source: render3d.LightmapUV2TexCoord1}
		if k == 0 {
			buf, err := render3d.EncodeUV2Buffer(prims[0].TexCoords0)
			if err != nil {
				return fmt.Errorf("cycles3d: object %q UV2: %w", name, err)
			}
			src = render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: uv2Path, ByteOffset: len(uv2), VertexCount: len(prims[0].TexCoords0)}
			uv2 = append(uv2, buf...)
		}
		for part := range prims {
			sidecar.Objects = append(sidecar.Objects, render3d.LightmapObjectDoc{
				Object: name, Part: part, Atlas: name, Intensity: 1,
				Scale: render3d.LightmapVec2{1, 1}, UV2: src,
			})
		}
		baked[name] = true
	}
	if len(baked) == 0 {
		c.warn("no object has a UV map to bake a lightmap in; the lights stay real-time")
		return nil
	}
	sidecarPath := c.file(c.opts.Name + render3d.LightmapSidecarSuffix)
	doc.Lightmaps = sidecarPath
	for i := range doc.Layers {
		for j := range doc.Layers[i].Objects {
			o := &doc.Layers[i].Objects[j]
			switch {
			case baked[o.ID]:
				o.Lightmap = &sceneformat.LightmapDoc{Static: true}
			case o.Light != nil:
				o.Light.Bake = "static"
			}
		}
	}
	if len(uv2) > 0 {
		c.res.Files[uv2Path] = uv2
	}
	sidecar.SceneHash = sceneformat.LightmapSceneHash(doc)
	if err := render3d.ValidateLightmapSidecarDoc(sidecar); err != nil {
		return fmt.Errorf("cycles3d: the lightmap sidecar does not validate: %w", err)
	}
	enc, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		return fmt.Errorf("cycles3d: encode the lightmap sidecar: %w", err)
	}
	c.res.Files[sidecarPath] = enc
	c.res.SidecarPath = sidecarPath
	c.res.Sidecar = sidecar
	return nil
}

// modelPrimitives returns the primitives of the mesh of the model's node named name.
func modelPrimitives(model *gltf.Document, name string) []gltf.Primitive {
	for _, n := range model.Nodes {
		if n.Name == name && n.Mesh >= 0 && n.Mesh < len(model.Meshes) {
			return model.Meshes[n.Mesh].Primitives
		}
	}
	return nil
}

// encodeLightmap encodes a baked map as the lightmap file of its format.
func (c *converter) encodeLightmap(m *bake.Map, bo *BakeOptions, name string) ([]byte, error) {
	n := m.Width * m.Height
	var buf bytes.Buffer
	if bo.Format == FormatHDR {
		img := &render3d.HDRImage{Width: m.Width, Height: m.Height, RGB: make([][3]float32, n)}
		for i := range n {
			img.RGB[i] = [3]float32{texel(m.Pix[3*i]), texel(m.Pix[3*i+1]), texel(m.Pix[3*i+2])}
		}
		if err := render3d.EncodeHDR(&buf, img); err != nil {
			return nil, fmt.Errorf("cycles3d: encode the lightmap of %q: %w", name, err)
		}
		return buf.Bytes(), nil
	}
	limit := bo.RGBMMaxRange
	if limit == 0 {
		limit = render3d.DefaultRGBMMaxRange
	}
	pix := make([]math3d.Vec3, n)
	clipped := 0
	for i := range n {
		v := math3d.Vec3{X: texel(m.Pix[3*i]), Y: texel(m.Pix[3*i+1]), Z: texel(m.Pix[3*i+2])}
		if max(v.X, v.Y, v.Z) > limit {
			clipped++
		}
		pix[i] = v
	}
	if clipped > 0 {
		c.warn("object %s: %d lightmap texels are brighter than the RGBM range %g and clip; raise the range or bake to %q", name, clipped, limit, FormatHDR)
	}
	img, err := render3d.EncodeRGBMImage(pix, m.Width, m.Height, limit)
	if err != nil {
		return nil, fmt.Errorf("cycles3d: encode the lightmap of %q: %w", name, err)
	}
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("cycles3d: encode the lightmap of %q: %w", name, err)
	}
	return buf.Bytes(), nil
}

// texel returns a baked value as a lightmap holds it: finite and not negative.
func texel(v float32) float32 {
	if !(v > 0) || math.IsInf(float64(v), 1) {
		return 0
	}
	return v
}

// fileStem returns name with every character outside ASCII letters, digits, '-' and '_' replaced by '_', for use in a file name.
func fileStem(name string) string {
	b := []byte(name)
	for i, ch := range b {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			b[i] = '_'
		}
	}
	return string(b)
}

// uniqueStem returns stem, or stem with a number added when an earlier object took it.
func uniqueStem(taken map[string]bool, stem string) string {
	s := stem
	for i := 2; taken[strings.ToLower(s)]; i++ {
		s = fmt.Sprintf("%s-%d", stem, i)
	}
	taken[strings.ToLower(s)] = true
	return s
}
