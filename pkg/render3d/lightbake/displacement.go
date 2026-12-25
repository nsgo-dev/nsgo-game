package lightbake

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

const (
	// DefaultDicePixels is the edge length, in pixels, displaced meshes are diced to when [DisplacementOptions] sets neither PixelEdge nor EdgeLength.
	DefaultDicePixels float32 = 1
	// DefaultOffscreenDicing is how many times longer than PixelEdge the diced edges far outside the view are when [DisplacementOptions].OffscreenScale is 0.
	DefaultOffscreenDicing float32 = 4
	// DefaultDisplacedTriangles is the triangle budget of all displaced meshes together when [DisplacementOptions].MaxTriangles is 0. They fit the tree of a GPU render whatever its shape, with room for the rest of the scene.
	DefaultDisplacedTriangles = 1 << 21
	// MaxDisplacedTriangles is the largest triangle budget [DisplacementOptions] accepts.
	MaxDisplacedTriangles = 1 << 26

	// minDicedEdge is the world length below which an edge is never split: the tracer drops triangles whose doubled area is under 1e-10, and offsets rays by more than this, so finer dicing would open holes without adding detail.
	minDicedEdge = 1e-4
)

// DisplacementOptions sets how [RenderCamera] dices the meshes whose material has a displacement map (see [Material].DisplacementTexture) into the triangles it displaces. The zero value, like a nil pointer, dices adaptively to DefaultDicePixels.
//
// Dicing splits every edge that is too long at its midpoint until none is. Whether an edge is split depends on that edge alone, so neighboring triangles always agree and the diced surface has no cracks.
type DisplacementOptions struct {
	// PixelEdge is the adaptive target edge length in pixels (0 uses DefaultDicePixels): an edge is split while it would look longer than this from the camera if it were seen face on. Foreshortening is ignored, so relief on a surface seen at a grazing angle, where it shows most, keeps its detail.
	PixelEdge float32
	// EdgeLength, when above 0, dices uniformly to this world-space edge length instead, wherever the camera is. Mutually exclusive with PixelEdge and OffscreenScale.
	EdgeLength float32
	// OffscreenScale multiplies PixelEdge for geometry outside the view, which shows only in shadows, reflections and bounced light (at least 1; 0 uses DefaultOffscreenDicing). It fades in over half a view's width beyond the edge of the image. With CameraRenderOptions.Panorama every direction counts as in view and PixelEdge is measured in the panorama's typical pixel, by the distance from the camera.
	OffscreenScale float32
	// SubdivisionLevels smooths each displaced mesh by this many rounds of Loop subdivision ([mesh3d.Mesh.Subdivide]) before dicing it, from 0 (none) to [mesh3d.MaxSubdivideLevels], so a coarse control mesh displaces as a curved surface; without it the relief sits on the mesh's flat triangles, whose edges can show in the shading.
	SubdivisionLevels int
	// MaxTriangles bounds the triangles of all displaced meshes together, and with them the memory dicing takes (0 uses DefaultDisplacedTriangles, at most MaxDisplacedTriangles). CameraRenderOptions.Hardware traces about 2.4 million triangles, scene and all, in the worst case, so a larger budget is for CPU renders. When dicing would exceed it, the edges furthest above their target are split first, and what is left stays coarser; see [DisplacementStats].BudgetLimited. Meshes already over the budget are displaced undiced.
	MaxTriangles int
}

// normalized validates o and fills in its defaults; a nil o is the zero value.
func (o *DisplacementOptions) normalized() (DisplacementOptions, error) {
	var out DisplacementOptions
	if o != nil {
		out = *o
	}
	for _, f := range [...]struct {
		name string
		v    float32
	}{{"PixelEdge", out.PixelEdge}, {"EdgeLength", out.EdgeLength}, {"OffscreenScale", out.OffscreenScale}} {
		if !isFinite32(f.v) || f.v < 0 {
			return out, fmt.Errorf("lightbake: displacement %s %v must be finite and at least 0", f.name, f.v)
		}
	}
	if out.EdgeLength > 0 && (out.PixelEdge > 0 || out.OffscreenScale > 0) {
		return out, errors.New("lightbake: displacement EdgeLength dices uniformly and cannot be combined with PixelEdge or OffscreenScale")
	}
	if out.OffscreenScale > 0 && out.OffscreenScale < 1 {
		return out, fmt.Errorf("lightbake: displacement OffscreenScale %v must be at least 1", out.OffscreenScale)
	}
	if out.SubdivisionLevels < 0 || out.SubdivisionLevels > mesh3d.MaxSubdivideLevels {
		return out, fmt.Errorf("lightbake: displacement SubdivisionLevels %d must be within 0..%d", out.SubdivisionLevels, mesh3d.MaxSubdivideLevels)
	}
	if out.MaxTriangles < 0 || out.MaxTriangles > MaxDisplacedTriangles {
		return out, fmt.Errorf("lightbake: displacement MaxTriangles %d must be within 0..%d (0 uses the default)", out.MaxTriangles, MaxDisplacedTriangles)
	}
	if out.EdgeLength == 0 {
		if out.PixelEdge == 0 {
			out.PixelEdge = DefaultDicePixels
		}
		if out.OffscreenScale == 0 {
			out.OffscreenScale = DefaultOffscreenDicing
		}
	}
	if out.MaxTriangles == 0 {
		out.MaxTriangles = DefaultDisplacedTriangles
	}
	return out, nil
}

// DisplacementStats reports what [RenderCamera] diced and displaced; it is zero when no visible material is displaced.
type DisplacementStats struct {
	// Meshes is the number of displaced mesh parts.
	Meshes int
	// SourceTriangles and Triangles are their triangle counts before subdivision and after dicing.
	SourceTriangles, Triangles int
	// MaxTriangles is the triangle budget in effect.
	MaxTriangles int
	// LongestEdge is the longest diced edge before displacement, in pixels at the edge's place in the view (the offscreen scale divided out) or, when dicing uniformly, in world units. Unless BudgetLimited is set it is above the target only for edges too short to split, under 0.1 mm at one unit to the meter or as fine as coordinates that far from the origin get.
	LongestEdge float32
	// BudgetLimited reports that MaxTriangles, or the size limit of [mesh3d.Mesh.Subdivide], left the surface coarser than asked for.
	BudgetLimited bool
}

// displaces reports whether m moves the surface of the meshes it is on.
func (m *Material) displaces() bool {
	return m.DisplacementTexture != nil && m.Displacement.Scale != 0
}

// displaceScene returns scene with every mesh whose material displaces it diced as opts says and displaced, and what that made. It returns scene itself when nothing is displaced, and never changes scene or its meshes. It draws no random numbers and runs on one goroutine, so its result depends on neither the seed nor the workers.
func displaceScene(scene *Scene, cam *scene3d.Camera, pano *panoramaCamera, width, height int, o *DisplacementOptions) (*Scene, DisplacementStats, error) {
	var stats DisplacementStats
	if !slices.ContainsFunc(scene.Meshes, func(sm StaticMesh) bool { return sm.Material.displaces() }) {
		return scene, stats, nil
	}
	opts, err := o.normalized()
	if err != nil {
		return nil, stats, err
	}
	target, err := newDiceTarget(cam, pano, width, height, opts)
	if err != nil {
		return nil, stats, err
	}
	stats.MaxTriangles = opts.MaxTriangles
	out := *scene
	out.Meshes = slices.Clone(scene.Meshes)
	var displaced []int
	total := 0
	for i := range out.Meshes {
		sm := &out.Meshes[i]
		if !sm.Material.displaces() {
			continue
		}
		if err := validateDisplaced(sm); err != nil {
			return nil, stats, fmt.Errorf("lightbake: object %q part %d: %w", sm.Object, sm.Part, err)
		}
		displaced = append(displaced, i)
		total += meshTriangles(&sm.Mesh)
	}
	stats.Meshes, stats.SourceTriangles = len(displaced), total
	diced := make([]*dicedMesh, len(displaced))
	for k, i := range displaced {
		sm := &out.Meshes[i]
		mesh := sm.Mesh
		n := meshTriangles(&mesh)
		levels := opts.SubdivisionLevels
		for levels > 0 && (n > mesh3d.MaxSubdivideTriangles>>(2*levels) || total-n+n<<(2*levels) > opts.MaxTriangles) {
			levels--
			stats.BudgetLimited = true
		}
		if levels > 0 {
			if mesh, err = mesh.Subdivide(levels); err != nil {
				return nil, stats, fmt.Errorf("lightbake: object %q part %d: %w", sm.Object, sm.Part, err)
			}
			if len(mesh.Tangents) > 0 {
				// Subdivide's tangents have the opposite handedness of the glTF ones maps are read with.
				uvs := mesh.UVs
				if sm.Material.tangentUV().UVSet == 1 && len(mesh.UV2s) == len(mesh.Positions) {
					mesh.UVs = mesh.UV2s
				}
				err := mesh.GenerateMikkTSpaceTangents()
				mesh.UVs = uvs
				if err != nil {
					return nil, stats, fmt.Errorf("lightbake: object %q part %d: %w", sm.Object, sm.Part, err)
				}
			}
			if sm.skinMirrored {
				// Subdivide takes its normals from the winding, which the skin reversed. Turning a normal around turns the bitangent it makes with the tangent around too.
				for j := range mesh.Normals {
					mesh.Normals[j] = mesh.Normals[j].Scale(-1)
				}
				for j := range mesh.Tangents {
					mesh.Tangents[j].W *= -1
				}
			}
			total += meshTriangles(&mesh) - n
		}
		world := sm.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		diced[k] = newDicedMesh(&mesh, world, sm.skinMirrored)
	}
	limited, longest := diceMeshes(diced, target, opts.MaxTriangles)
	stats.BudgetLimited = stats.BudgetLimited || limited
	stats.LongestEdge = longest
	textures := make(map[image.Image]*rgbaTexture)
	for k, i := range displaced {
		sm := &out.Meshes[i]
		img := sm.Material.DisplacementTexture
		tex, ok := textures[img]
		if !ok {
			if tex = decodeLinearTexture(img); tex == nil {
				return nil, stats, fmt.Errorf("lightbake: object %q part %d: displacement map is empty", sm.Object, sm.Part)
			}
			textures[img] = tex
		}
		ct := newCameraTex(tex, sm.Material.Samplers.Displacement)
		ct.uv = newMapUV(sm.Material.textureUV(sm.Material.SlotUVs.Displacement))
		diced[k].displace(&sm.Material, ct)
		sm.Mesh = diced[k].mesh()
		stats.Triangles += len(diced[k].tris)
		diced[k] = nil
		if err := sm.Mesh.Validate(); err != nil {
			return nil, stats, fmt.Errorf("lightbake: object %q part %d displaced: %w", sm.Object, sm.Part, err)
		}
	}
	return &out, stats, nil
}

// validateDisplaced reports why sm, whose material displaces it, cannot be displaced as that material says.
func validateDisplaced(sm *StaticMesh) error {
	if err := sm.Mesh.Validate(); err != nil {
		return fmt.Errorf("invalid mesh: %w", err)
	}
	d := sm.Material.Displacement
	if !isFinite32(d.Scale) || !isFinite32(d.Midlevel) {
		return fmt.Errorf("displacement scale %v and midlevel %v must be finite", d.Scale, d.Midlevel)
	}
	if d.Vector && sm.Material.Triplanar {
		return errors.New("vector displacement needs the tangent space of mesh UVs and cannot be triplanar")
	}
	if !sm.Material.Triplanar && len(sm.Mesh.UVs) == 0 {
		return errors.New("displacement map needs mesh UVs or a triplanar material")
	}
	if d.Vector && len(sm.Mesh.Tangents) == 0 {
		return errors.New("vector displacement needs mesh tangents")
	}
	return nil
}

// meshTriangles returns the number of triangles of m.
func meshTriangles(m *render3d.Mesh) int {
	if len(m.Indices) > 0 {
		return len(m.Indices) / 3
	}
	return len(m.Positions) / 3
}

// decodeLinearTexture decodes a linear data image at its full precision, so a 16-bit height map displaces without the terraces of an 8-bit one; it returns nil for an empty image.
func decodeLinearTexture(img image.Image) *rgbaTexture {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	if src, ok := img.(*image.NRGBA); ok {
		return decodeRGBATexture(src, false)
	}
	pix := make([]math3d.Vec4, w*h)
	for y := range h {
		for x := range w {
			var c color.NRGBA64
			switch src := img.(type) {
			case *image.Gray16:
				v := src.Gray16At(b.Min.X+x, b.Min.Y+y).Y
				c = color.NRGBA64{R: v, G: v, B: v, A: 0xffff}
			default:
				c = color.NRGBA64Model.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
			}
			pix[y*w+x] = math3d.Vec4{X: float32(c.R) / 0xffff, Y: float32(c.G) / 0xffff, Z: float32(c.B) / 0xffff, W: float32(c.A) / 0xffff}
		}
	}
	return &rgbaTexture{w: w, h: h, pix: pix}
}
