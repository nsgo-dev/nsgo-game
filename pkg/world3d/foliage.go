package world3d

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"math/bits"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/quality/qualitylevel"
)

// QualityLevel selects a built-in foliage density and draw-distance tier.
type QualityLevel uint8

const (
	QualityLow QualityLevel = iota
	QualityMedium
	QualityHigh
	QualityUltra
)

// QualityProfile controls runtime foliage density scaling, maximum visibility
// distance, and smooth distance fade-out.
type QualityProfile struct {
	// DensityScale scales the fraction of scattered instances emitted, in [0, 1].
	DensityScale float32
	// MaxDistance caps the maximum visible distance in world units (meters).
	// If <= 0, the layer's BaseMaxDistance is used.
	MaxDistance float32
	// FadeStartRatio is the fraction of effective MaxDistance in [0, 1] at which
	// instances begin fading smoothly from 1.0 down to 0.0 at MaxDistance.
	FadeStartRatio float32
}

// DefaultQualityProfile returns recommended foliage settings for level.
func DefaultQualityProfile(level QualityLevel) QualityProfile {
	switch level {
	case QualityLow:
		return QualityProfile{DensityScale: 0.25, MaxDistance: 40, FadeStartRatio: 0.60}
	case QualityMedium:
		return QualityProfile{DensityScale: 0.50, MaxDistance: 75, FadeStartRatio: 0.70}
	case QualityHigh:
		return QualityProfile{DensityScale: 0.75, MaxDistance: 120, FadeStartRatio: 0.75}
	default:
		return QualityProfile{DensityScale: 1.00, MaxDistance: 200, FadeStartRatio: 0.80}
	}
}

// QualityLevelFor returns the foliage tier for a game-wide quality level: QualityLow for qualitylevel.Low, QualityMedium for qualitylevel.Medium and QualityHigh for qualitylevel.High. QualityUltra stays an explicit choice above every preset. An invalid level maps to QualityMedium, as quality.DefaultPreset does.
func QualityLevelFor(l qualitylevel.Level) QualityLevel {
	switch l {
	case qualitylevel.Low:
		return QualityLow
	case qualitylevel.High:
		return QualityHigh
	default:
		return QualityMedium
	}
}

// DensityMap stores normalized [0, 1] 2D scatter density weights in row-major order.
type DensityMap struct {
	Width  int
	Height int
	Data   []float32
}

// NewDensityMap allocates a zero-initialized DensityMap of width x height samples.
func NewDensityMap(width, height int) *DensityMap {
	if width <= 0 || height <= 0 {
		return &DensityMap{}
	}
	return &DensityMap{
		Width:  width,
		Height: height,
		Data:   make([]float32, width*height),
	}
}

// LoadDensityMapGray constructs a DensityMap from a grayscale (or color,
// converted to 16-bit luminance) image with pixel intensities normalized to [0, 1].
func LoadDensityMapGray(img image.Image) *DensityMap {
	if img == nil {
		return &DensityMap{}
	}
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	data := make([]float32, w*h)
	switch g := img.(type) {
	case *image.Gray16:
		const inv65535 = float32(1.0 / 65535.0)
		for y := range h {
			off := g.PixOffset(b.Min.X, b.Min.Y+y)
			rowBase := y * w
			for x := range w {
				p := off + x*2
				v := uint16(g.Pix[p])<<8 | uint16(g.Pix[p+1])
				data[rowBase+x] = float32(v) * inv65535
			}
		}
	case *image.Gray:
		const inv255 = float32(1.0 / 255.0)
		for y := range h {
			off := g.PixOffset(b.Min.X, b.Min.Y+y)
			rowBase := y * w
			for x := range w {
				data[rowBase+x] = float32(g.Pix[off+x]) * inv255
			}
		}
	default:
		const inv65535 = float32(1.0 / 65535.0)
		for y := range h {
			rowBase := y * w
			for x := range w {
				c := color.Gray16Model.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray16)
				data[rowBase+x] = float32(c.Y) * inv65535
			}
		}
	}
	return &DensityMap{
		Width:  w,
		Height: h,
		Data:   data,
	}
}

// At returns the density sample at texel (x, y), or 0 if out of range.
func (d *DensityMap) At(x, y int) float32 {
	if d == nil || x < 0 || y < 0 || x >= d.Width || y >= d.Height || len(d.Data) < d.Width*d.Height {
		return 0
	}
	return d.Data[y*d.Width+x]
}

// Set writes a clamped [0, 1] density value at texel (x, y); out-of-range coordinates are ignored.
func (d *DensityMap) Set(x, y int, v float32) {
	if d == nil || x < 0 || y < 0 || x >= d.Width || y >= d.Height || len(d.Data) < d.Width*d.Height {
		return
	}
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	d.Data[y*d.Width+x] = v
}

// Clone returns a deep copy of d, or nil if d is nil.
func (d *DensityMap) Clone() *DensityMap {
	if d == nil {
		return nil
	}
	cp := make([]float32, len(d.Data))
	copy(cp, d.Data)
	return &DensityMap{
		Width:  d.Width,
		Height: d.Height,
		Data:   cp,
	}
}

// ToGray converts d into an 8-bit grayscale image with values in [0, 255].
func (d *DensityMap) ToGray() *image.Gray {
	if d == nil || d.Width <= 0 || d.Height <= 0 || len(d.Data) < d.Width*d.Height {
		return nil
	}
	img := image.NewGray(image.Rect(0, 0, d.Width, d.Height))
	for y := range d.Height {
		rowBase := y * d.Width
		off := img.PixOffset(0, y)
		for x := range d.Width {
			v := d.Data[rowBase+x]
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
				v = 0
			} else if v > 1 {
				v = 1
			}
			img.Pix[off+x] = uint8(math.Round(float64(v) * 255.0))
		}
	}
	return img
}

// ToGray16 converts d into a 16-bit grayscale image with values in [0, 65535].
func (d *DensityMap) ToGray16() *image.Gray16 {
	if d == nil || d.Width <= 0 || d.Height <= 0 || len(d.Data) < d.Width*d.Height {
		return nil
	}
	img := image.NewGray16(image.Rect(0, 0, d.Width, d.Height))
	for y := range d.Height {
		rowBase := y * d.Width
		off := img.PixOffset(0, y)
		for x := range d.Width {
			v := d.Data[rowBase+x]
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
				v = 0
			} else if v > 1 {
				v = 1
			}
			u := uint16(math.Round(float64(v) * 65535.0))
			p := off + x*2
			img.Pix[p] = uint8(u >> 8)
			img.Pix[p+1] = uint8(u)
		}
	}
	return img
}

// EncodePNG encodes d as an 8-bit grayscale PNG image into w.
func (d *DensityMap) EncodePNG(w io.Writer) error {
	if w == nil {
		return errors.New("world3d: nil writer")
	}
	img := d.ToGray()
	if img == nil {
		return errors.New("world3d: invalid density map for PNG encoding")
	}
	return png.Encode(w, img)
}

// EncodeDensityMapPNG encodes d as an 8-bit grayscale PNG byte slice.
func EncodeDensityMapPNG(d *DensityMap) ([]byte, error) {
	var buf bytes.Buffer
	if err := d.EncodePNG(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Sample returns the bilinearly interpolated density weight in [0, 1] at
// normalized UV coordinates (u, v) in [0, 1]. If d is nil or empty, 1.0 is returned.
//
// Each product is rounded before the add or subtract that follows it so arm64 does not fuse them, which keeps FoliageCandidates identical across architectures.
func (d *DensityMap) Sample(u, v float32) float32 {
	if d == nil || d.Width <= 0 || d.Height <= 0 || len(d.Data) < d.Width*d.Height {
		return 1
	}
	u = math3d.Clamp(u, 0, 1)
	v = math3d.Clamp(v, 0, 1)

	fx := float32(u * float32(d.Width-1))
	fy := float32(v * float32(d.Height-1))
	x0 := int(fx)
	y0 := int(fy)
	x1 := min(x0+1, d.Width-1)
	y1 := min(y0+1, d.Height-1)
	tx := fx - float32(x0)
	ty := fy - float32(y0)

	v00 := d.Data[y0*d.Width+x0]
	v10 := d.Data[y0*d.Width+x1]
	v01 := d.Data[y1*d.Width+x0]
	v11 := d.Data[y1*d.Width+x1]

	top := v00 + float32((v10-v00)*tx)
	bot := v01 + float32((v11-v01)*tx)
	return math3d.Clamp(top+float32((bot-top)*ty), 0, 1)
}

// FoliageWind configures GPU vertex wind sway and travelling gust waves for a
// foliage layer. Zero values disable layer-specific wind displacement unless
// overridden at runtime on scenemodel.Renderer.
type FoliageWind struct {
	// Direction is the horizontal XZ wind direction vector; zero defaults to (1, 0).
	Direction math3d.Vec2
	// Speed is the angular wind sway rate in radians per second.
	Speed float32
	// Strength is the peak horizontal sway displacement in world units at full blade height.
	Strength float32
	// GustFrequency is the temporal frequency of travelling gust waves in radians per second.
	GustFrequency float32
	// GustScale is the world-space spatial frequency of travelling gust waves in radians per world unit.
	GustScale float32
	// GustStrength is the additional horizontal sway amplitude from travelling gust peaks in world units.
	GustStrength float32
	// HeightExponent shapes the vertical stiffness curve pow(clamp(localY / MaxHeight, 0, 1), HeightExponent); zero defaults to 2.
	HeightExponent float32
	// MaxHeight is the local +Y reference height where wind bend reaches full amplitude; zero derives it from mesh bounds.
	MaxHeight float32
}

// FoliageBend configures per-layer interactive radial actor bending and trampling.
type FoliageBend struct {
	// Radius is the foliage canopy interaction radius in world units added to each runtime interactor's radius.
	Radius float32
	// Stiffness controls resistance to interactive bending in [0, 1]: 0 bends freely, 1 is completely rigid.
	Stiffness float32
	// Strength scales bend displacement in world units; zero defaults to 1.
	Strength float32
}

// FoliageLayer configures deterministic procedural scattering of a foliage or
// prop mesh across a Heightmap.
type FoliageLayer struct {
	Name            string
	MeshID          uint32
	MaterialID      uint32
	Density         float32     // target candidate instances per square meter
	MinScale        float32     // minimum uniform instance scale (defaults to 1 if both <= 0)
	MaxScale        float32     // maximum uniform instance scale
	AlignToNormal   float32     // 0 = upright (+Y), 1 = fully aligned to terrain normal
	MinSlopeDeg     *float32    // minimum terrain slope in degrees [0, 90]; nil means 0
	MaxSlopeDeg     *float32    // maximum terrain slope in degrees [0, 90]; nil means 90, and 0 keeps only flat ground
	MinHeight       *float32    // minimum world Y height; nil means no lower limit
	MaxHeight       *float32    // maximum world Y height; nil means no upper limit, and 0 keeps only ground at or below 0
	DensityMap      *DensityMap // optional normalized density mask across terrain bounds
	BaseMaxDistance float32     // default maximum draw distance in world units
	Seed            uint64      // deterministic PRNG seed
	// BoundingRadius is the radius, at scale 1, of a sphere around the mesh pivot that encloses the mesh. When > 0, frustum culling uses each instance's scaled sphere and the draw distance and fade are measured from the sphere's nearest point, so a large tree is kept while any part of it is within range (#546). When <= 0, culling assumes a unit-radius mesh and distances are measured from the pivot.
	BoundingRadius float32
	// Wind configures procedural GPU vertex wind sway and travelling gusts for this layer.
	Wind FoliageWind
	// InteractiveBend configures interactive radial actor bending and trampling for this layer.
	InteractiveBend FoliageBend
	// CastShadows controls whether instances in this layer cast shadows; nil defaults to true.
	CastShadows *bool
	// Instances are the layer's hand-placed instances, which ExplicitInstances resolves; Scatter does not include them.
	Instances []FoliageInstanceDoc
	// ImpostorEnabled enables the distant octahedral impostor tier beyond full-3D foliage draw distance.
	ImpostorEnabled bool
	// ImpostorStartDistance is the optional world-unit distance where full-3D foliage transitions to impostors.
	// When <= 0, the effective full-3D max distance (from QualityProfile and BaseMaxDistance) is used.
	ImpostorStartDistance float32
	// ImpostorMaxDistance is the maximum world-unit distance at which impostor instances remain visible.
	ImpostorMaxDistance float32
	// ImpostorCrossFadeWidth is the optional world-unit transition band width ending at the full-3D cutoff
	// over which full-3D instances fade out while impostors fade in with complementary Bayer dithering (#4290).
	ImpostorCrossFadeWidth float32
	// ImpostorFadeStartRatio is the fraction of ImpostorMaxDistance in [0, 1] where distant impostors begin
	// fading out to 0; zero defaults to QualityProfile.FadeStartRatio (or 0.85 when zero).
	ImpostorFadeStartRatio float32
}

// HasImpostor reports whether l configures an active distant octahedral impostor tier.
func (l FoliageLayer) HasImpostor() bool {
	return l.ImpostorEnabled && l.ImpostorMaxDistance > 0
}

// CastsShadows reports whether instances in l cast shadows (true when CastShadows is nil or *CastShadows is true).
func (l FoliageLayer) CastsShadows() bool {
	return l.CastShadows == nil || *l.CastShadows
}

// ExplicitInstances returns l.Instances as transforms standing on hm, in their listed order, with Fade 1 and a deterministic Phase derived from position. It depends only on the records and the heightmap, never on Seed or the procedural settings. An instance outside hm is skipped, and hm nil returns nil.
func (l FoliageLayer) ExplicitInstances(hm *Heightmap) []FoliageInstance {
	if hm == nil || len(l.Instances) == 0 {
		return nil
	}
	out := make([]FoliageInstance, 0, len(l.Instances))
	for _, p := range l.Instances {
		y, ok := hm.HeightAt(p.Position[0], p.Position[1])
		if !ok {
			continue
		}
		s := p.Scale
		if s <= 0 {
			s = 1
		}
		tr := math3d.Transform{Pos: math3d.Vec3{X: p.Position[0], Y: y, Z: p.Position[1]}, Rot: math3d.QuatFromEuler(0, p.Yaw, 0), Scale: math3d.Vec3{X: s, Y: s, Z: s}}
		out = append(out, FoliageInstance{
			Transform: tr.ToMat4(),
			Fade:      1,
			Phase:     foliageInstancePhase(p.Position[0], p.Position[1]),
		})
	}
	return out
}

// FoliageInstance is a visible scattered instance ready for instanced rendering.
type FoliageInstance struct {
	Transform math3d.Mat4
	Fade      float32 // 1.0 inside fade start distance, smoothly transitioning to 0.0 at MaxDistance
	Phase     float32 // deterministic per-instance wind phase offset in [0, 2*pi)
}

// FoliageImpostorInstance is a visible distant foliage instance routed to an octahedral impostor batch.
type FoliageImpostorInstance struct {
	Transform math3d.Mat4
	// Fade is the visibility / Bayer-dither fade factor in (0, 1].
	Fade float32
	// CrossFadeIn is true while this instance is cross-fading in against a fading-out full-3D instance,
	// signaling renderers to invert the Bayer dither pattern for hole-free transitions (#4290).
	CrossFadeIn bool
}

type foliageChunk struct {
	bounds math3d.AABB
	start  int
	count  int
}

type foliagePosRadius struct {
	x, y, z, r float32
}

// FoliageField holds deterministically scattered, spatially chunked foliage
// instances for fast frustum and distance culling.
type FoliageField struct {
	Layer      FoliageLayer
	chunks     []foliageChunk
	transforms []math3d.Mat4
	posRadius  []foliagePosRadius // compact 16B world position + bounding radius for cache-dense culling
	phases     []float32          // deterministic per-instance wind phase in [0, 2*pi), parallel to transforms
	sphereDist bool               // measure draw distance from the bounding sphere (Layer.BoundingRadius > 0)
	bounds     math3d.AABB
}

const defaultFoliageChunkSize float32 = 16.0

// Scatter deterministically generates a chunked FoliageField across region on hm.
// If region is empty or zero, the full Heightmap bounds are used.
//
// Instances within each spatial chunk are stored in deterministic pseudo-random
// order so runtime QualityProfile.DensityScale sub-sampling is spatially uniform,
// strictly nested across quality levels, and branch-free.
func Scatter(hm *Heightmap, layer FoliageLayer, region math3d.AABB) *FoliageField {
	field := &FoliageField{
		Layer:  layer,
		bounds: math3d.AABBEmpty(),
	}
	g, ok := newFoliageGrid(hm, layer, region)
	if !ok {
		return field
	}
	align := math3d.Clamp(layer.AlignToNormal, 0, 1)

	// Slope filter: normal.Y == cos(slopeAngle), with the same 1e-6 tolerance as procgen's slope filter so both keep the same ground.
	hasSlopeFilter := layer.MinSlopeDeg != nil || layer.MaxSlopeDeg != nil
	var minNormalY, maxNormalY float32 = -1, 1
	if hasSlopeFilter {
		var loDeg, hiDeg float32 = 0, 90
		if layer.MinSlopeDeg != nil {
			loDeg = math3d.Clamp(*layer.MinSlopeDeg, 0, 90)
		}
		if layer.MaxSlopeDeg != nil {
			hiDeg = math3d.Clamp(*layer.MaxSlopeDeg, 0, 90)
		}
		if loDeg > hiDeg {
			return field
		}
		minNormalY = float32(math.Cos(float64(math3d.DegToRad(hiDeg)))) - 1e-6
		maxNormalY = float32(math.Cos(float64(math3d.DegToRad(loDeg)))) + 1e-6
	}

	minHeight, maxHeight := float32(math.Inf(-1)), float32(math.Inf(1))
	if layer.MinHeight != nil {
		minHeight = *layer.MinHeight
	}
	if layer.MaxHeight != nil {
		maxHeight = *layer.MaxHeight
	}
	if minHeight > maxHeight {
		return field
	}

	estTotal := int(float64(g.maxX-g.minX)*float64(g.maxZ-g.minZ)*float64(layer.Density)) + 16
	if estTotal > 2_000_000 {
		estTotal = 2_000_000
	}
	field.transforms = make([]math3d.Mat4, 0, estTotal)
	field.posRadius = make([]foliagePosRadius, 0, estTotal)
	field.phases = make([]float32, 0, estTotal)
	meshRadius := layer.BoundingRadius
	field.sphereDist = meshRadius > 0
	if meshRadius <= 0 {
		meshRadius = 1
	}
	field.chunks = make([]foliageChunk, 0, g.nx*g.nz)

	up := math3d.Vec3Up()
	for cz := range g.nz {
		for cx := range g.nx {
			start := len(field.transforms)
			cBounds := math3d.AABBEmpty()

			g.drawChunk(cx, cz, func(c FoliageCandidate, y float32) {
				if y < minHeight || y > maxHeight {
					return
				}

				normal := hm.NormalAt(c.X, c.Z)
				if hasSlopeFilter && (normal.Y < minNormalY || normal.Y > maxNormalY) {
					return
				}

				rot := math3d.QuatFromAxisAngle(up, c.Yaw)
				if align > 0 {
					tilt := shortestArcQuat(up, normal)
					if align < 1 {
						tilt = math3d.QuatIdentity().Slerp(tilt, align)
					}
					rot = tilt.Mul(rot).Norm()
				}

				p := math3d.Vec3{X: c.X, Y: y, Z: c.Z}
				mat := math3d.TRS(p, rot, math3d.Vec3{X: c.Scale, Y: c.Scale, Z: c.Scale})
				field.transforms = append(field.transforms, mat)
				r := c.Scale * meshRadius
				field.posRadius = append(field.posRadius, foliagePosRadius{x: p.X, y: p.Y, z: p.Z, r: r})
				field.phases = append(field.phases, foliageInstancePhase(c.X, c.Z))

				pad := math3d.Vec3{X: r, Y: r, Z: r}
				cBounds = cBounds.ExpandPoint(p.Sub(pad)).ExpandPoint(p.Add(pad))
			})

			count := len(field.transforms) - start
			if count > 0 {
				field.chunks = append(field.chunks, foliageChunk{
					bounds: cBounds,
					start:  start,
					count:  count,
				})
				field.bounds = field.bounds.Union(cBounds)
			}
		}
	}

	return field
}

// FoliageCandidate is an instance Scatter draws for a layer, before the layer's height and slope limits and normal alignment.
type FoliageCandidate struct {
	// X and Z are the instance's world position; its Y is the terrain height there.
	X, Z float32
	// Yaw is the rotation about +Y in radians, in [0, 2π).
	Yaw float32
	// Scale is the uniform instance scale, drawn from the layer's scale range.
	Scale float32
}

// FoliageCandidates returns the candidates Scatter(hm, layer, math3d.AABB{}) draws in the chunks that overlap clip's X and Z range, or in every chunk when clip is empty or zero, in Scatter's order: those that lie on hm and that the layer's DensityMap keeps, before its height and slope limits. A caller that applies the same limits gets Scatter's instances, which is how procgen's foliage surface sampler places what the scene renderer draws. It is computed without fused multiply-add, so a layer gives bit-identical candidates on amd64 and arm64.
func FoliageCandidates(hm *Heightmap, layer FoliageLayer, clip math3d.AABB) []FoliageCandidate {
	g, ok := newFoliageGrid(hm, layer, math3d.AABB{})
	if !ok {
		return nil
	}
	cx0, cx1, cz0, cz1 := 0, g.nx-1, 0, g.nz-1
	if !clip.Empty() && clip != (math3d.AABB{}) {
		cx0, cx1 = foliageChunkRange(clip.Min.X, clip.Max.X, g.minX, g.nx)
		cz0, cz1 = foliageChunkRange(clip.Min.Z, clip.Max.Z, g.minZ, g.nz)
	}
	var out []FoliageCandidate
	for cz := cz0; cz <= cz1; cz++ {
		for cx := cx0; cx <= cx1; cx++ {
			g.drawChunk(cx, cz, func(c FoliageCandidate, _ float32) {
				out = append(out, c)
			})
		}
	}
	return out
}

// foliageChunkRange returns the first and last of n chunks starting at origin that cover [lo, hi], widened by one chunk on each side so a candidate that rounds onto a chunk edge is not missed. A NaN bound selects every chunk.
func foliageChunkRange(lo, hi, origin float32, n int) (int, int) {
	first := math.Floor(float64(lo-origin)/float64(defaultFoliageChunkSize)) - 1
	last := math.Floor(float64(hi-origin)/float64(defaultFoliageChunkSize)) + 1
	if !(first >= 0) {
		first = 0
	}
	if !(last <= float64(n-1)) {
		last = float64(n - 1)
	}
	return int(first), int(last)
}

// foliageGrid is the chunk grid a layer's candidates are drawn on: chunks of defaultFoliageChunkSize from the scattered region's minimum corner, each drawn from its own SplitMix64 stream seeded by the layer's Seed and the chunk's indices.
type foliageGrid struct {
	hm                     *Heightmap
	seed                   uint64
	density                float32
	densityMap             *DensityMap
	minScale, maxScale     float32
	minX, minZ, maxX, maxZ float32
	nx, nz                 int
	// hmMinX, hmMinZ, invSpanX and invSpanZ map world X and Z to density map UV over the whole heightmap.
	hmMinX, hmMinZ, invSpanX, invSpanZ float32
}

func newFoliageGrid(hm *Heightmap, layer FoliageLayer, region math3d.AABB) (foliageGrid, bool) {
	if hm == nil || !hm.valid() || layer.Density <= 0 {
		return foliageGrid{}, false
	}
	// The far corner's product is rounded before the add so arm64 does not fuse them.
	hmMinX, hmMinZ := hm.Origin.X, hm.Origin.Z
	hmMaxX := hmMinX + float32(float32(hm.Cols-1)*hm.CellSize)
	hmMaxZ := hmMinZ + float32(float32(hm.Rows-1)*hm.CellSize)
	g := foliageGrid{
		hm:         hm,
		seed:       layer.Seed,
		density:    layer.Density,
		densityMap: layer.DensityMap,
		minX:       hmMinX,
		minZ:       hmMinZ,
		maxX:       hmMaxX,
		maxZ:       hmMaxZ,
		hmMinX:     hmMinX,
		hmMinZ:     hmMinZ,
	}
	if !region.Empty() && region != (math3d.AABB{}) {
		g.minX = max(g.minX, region.Min.X)
		g.maxX = min(g.maxX, region.Max.X)
		g.minZ = max(g.minZ, region.Min.Z)
		g.maxZ = min(g.maxZ, region.Max.Z)
	}
	if g.minX >= g.maxX || g.minZ >= g.maxZ {
		return foliageGrid{}, false
	}

	g.minScale, g.maxScale = layer.MinScale, layer.MaxScale
	if g.minScale <= 0 && g.maxScale <= 0 {
		g.minScale, g.maxScale = 1, 1
	} else {
		if g.minScale <= 0 {
			g.minScale = g.maxScale
		}
		if g.maxScale < g.minScale {
			g.maxScale = g.minScale
		}
	}

	if span := hmMaxX - hmMinX; span > 0 {
		g.invSpanX = 1 / span
	}
	if span := hmMaxZ - hmMinZ; span > 0 {
		g.invSpanZ = 1 / span
	}
	g.nx = max(1, int(math.Ceil(float64((g.maxX-g.minX)/defaultFoliageChunkSize))))
	g.nz = max(1, int(math.Ceil(float64((g.maxZ-g.minZ)/defaultFoliageChunkSize))))
	return g, true
}

// drawChunk draws chunk (cx, cz)'s candidates in order and calls keep with each one that the density map keeps and that lies on the heightmap, along with the terrain height there. Every candidate draws its position, density sample, yaw and scale whether it is kept or not, so a chunk's stream does not depend on the map or the terrain. Each product is rounded before its add so arm64 does not fuse them.
func (g *foliageGrid) drawChunk(cx, cz int, keep func(c FoliageCandidate, y float32)) {
	z0 := g.minZ + float32(float32(cz)*defaultFoliageChunkSize)
	z1 := min(z0+defaultFoliageChunkSize, g.maxZ)
	dz := z1 - z0
	x0 := g.minX + float32(float32(cx)*defaultFoliageChunkSize)
	x1 := min(x0+defaultFoliageChunkSize, g.maxX)
	dx := x1 - x0
	if dx <= 0 || dz <= 0 {
		return
	}

	rng := newFoliageRNG(g.seed, cx, cz)
	expected := float64(float64(dx) * float64(dz) * float64(g.density))
	candidates := int(math.Floor(expected))
	if float64(rng.float32()) < expected-float64(candidates) {
		candidates++
	}

	for range candidates {
		x := x0 + float32(rng.float32()*dx)
		z := z0 + float32(rng.float32()*dz)
		densitySample := rng.float32()
		yaw := rng.float32() * (2 * math.Pi)
		scale := g.minScale + float32((g.maxScale-g.minScale)*rng.float32())

		if g.densityMap != nil {
			u := (x - g.hmMinX) * g.invSpanX
			v := (z - g.hmMinZ) * g.invSpanZ
			w := g.densityMap.Sample(u, v)
			if w <= 0 || densitySample >= w {
				continue
			}
		}

		y, ok := g.hm.HeightAt(x, z)
		if !ok {
			continue
		}
		keep(FoliageCandidate{X: x, Z: z, Yaw: yaw, Scale: scale}, y)
	}
}

// TotalCount returns the total number of scattered instances stored in f.
func (f *FoliageField) TotalCount() int {
	if f == nil {
		return 0
	}
	return len(f.transforms)
}

// ChunkCount returns the number of non-empty spatial chunks in f.
func (f *FoliageField) ChunkCount() int {
	if f == nil {
		return 0
	}
	return len(f.chunks)
}

// Bounds returns the world-space AABB enclosing all scattered instances in f.
func (f *FoliageField) Bounds() math3d.AABB {
	if f == nil {
		return math3d.AABBEmpty()
	}
	return f.bounds
}

// CollectVisible culls f against frustum and effective draw distance from
// camPos, applies quality.DensityScale, computes smooth per-instance Fade
// factors (1.0 inside fade start -> 0.0 at MaxDistance), and appends visible
// instances into out[:0].
//
// Passing back the slice returned on the previous frame avoids heap allocations
// in steady state.
func (f *FoliageField) CollectVisible(
	camPos math3d.Vec3,
	frustum math3d.Frustum,
	quality QualityProfile,
	out []FoliageInstance,
) []FoliageInstance {
	out = out[:0]
	if f == nil || len(f.chunks) == 0 {
		return out
	}

	densityScale := math3d.Clamp(quality.DensityScale, 0, 1)
	if densityScale <= 0 {
		return out
	}

	maxDist := effectiveMaxDistance(quality.MaxDistance, f.Layer.BaseMaxDistance)
	hasMaxDist := maxDist > 0
	maxDistSq := maxDist * maxDist

	fadeRatio := math3d.Clamp(quality.FadeStartRatio, 0, 1)
	fadeStart := maxDist * fadeRatio
	fadeStartSq := fadeStart * fadeStart
	fadeSpan := maxDist - fadeStart
	invFadeSpan := float32(0)
	if fadeSpan > 1e-6 {
		invFadeSpan = 1 / fadeSpan
	}

	ff := makeFastFrustumPlanes(&frustum.Planes)
	planes := frustum.Planes
	transforms := f.transforms
	posRadii := f.posRadius
	phases := f.phases
	camX, camY, camZ := camPos.X, camPos.Y, camPos.Z
	sphereDist := f.sphereDist

	for i := range f.chunks {
		ch := &f.chunks[i]

		var fullyInsideFade bool
		if hasMaxDist {
			minD2, maxD2 := aabbMinMaxDistSq(ch.bounds, camPos)
			if minD2 > maxDistSq {
				continue
			}
			fullyInsideFade = maxD2 <= fadeStartSq
		} else {
			fullyInsideFade = true
		}

		outside, planeMask := ff.classifyBoxMask(ch.bounds)
		if outside {
			continue
		}

		limit := ch.count
		if densityScale < 1 {
			limit = int(float32(ch.count)*densityScale + 0.5)
			if limit <= 0 {
				continue
			}
			if limit > ch.count {
				limit = ch.count
			}
		}

		start := ch.start
		end := start + limit
		chunkSlice := transforms[start:end]
		chunkPR := posRadii[start:end]
		chunkPhases := phases[start:end]

		// Fast path: entire chunk is inside frustum and inside fade start distance.
		if planeMask == 0 && fullyInsideFade {
			base := len(out)
			if cap(out) < base+limit {
				grown := make([]FoliageInstance, base+limit, max(cap(out)*2, base+limit))
				copy(grown, out)
				out = grown
			} else {
				out = out[:base+limit]
			}
			dst := out[base : base+limit]
			for j := range chunkSlice {
				dst[j] = FoliageInstance{
					Transform: chunkSlice[j],
					Fade:      1,
					Phase:     chunkPhases[j],
				}
			}
			continue
		}

		// Distance and fade use the nearest point of each instance's bounding sphere
		// when the layer has a BoundingRadius, otherwise its pivot.
		if !sphereDist && hasMaxDist {
			for j := range chunkPR {
				pr := chunkPR[j]
				dx := pr.x - camX
				dy := pr.y - camY
				dz := pr.z - camZ
				d2 := dx*dx + dy*dy + dz*dz
				if d2 >= maxDistSq {
					continue
				}
				if planeMask != 0 && !sphereInFrustumMask(&planes, planeMask, pr.x, pr.y, pr.z, -pr.r) {
					continue
				}
				fade := float32(1)
				if d2 > fadeStartSq {
					if invFadeSpan == 0 {
						continue
					}
					t := (float32(math.Sqrt(float64(d2))) - fadeStart) * invFadeSpan
					if t < 0 {
						t = 0
					} else if t > 1 {
						t = 1
					}
					fade = 1 - t*t*(3-2*t)
				}
				out = append(out, FoliageInstance{
					Transform: chunkSlice[j],
					Fade:      fade,
					Phase:     chunkPhases[j],
				})
			}
			continue
		}

		for j := range chunkPR {
			pr := chunkPR[j]
			fade := float32(1)
			if hasMaxDist {
				dx := pr.x - camX
				dy := pr.y - camY
				dz := pr.z - camZ
				reach := float32(0)
				if sphereDist {
					reach = pr.r
				}
				var ok bool
				fade, ok = instanceFade(dx*dx+dy*dy+dz*dz, reach, maxDist, fadeStart, invFadeSpan)
				if !ok {
					continue
				}
			}

			if planeMask != 0 && !sphereInFrustumMask(&planes, planeMask, pr.x, pr.y, pr.z, -pr.r) {
				continue
			}
			out = append(out, FoliageInstance{
				Transform: chunkSlice[j],
				Fade:      fade,
				Phase:     chunkPhases[j],
			})
		}
	}

	return out
}

// CollectVisibleTiers culls f against frustum and splits visible instances into near
// full-3D mesh instances (meshOut) and distant octahedral impostor instances (impostorOut)
// in a single chunked traversal.
//
// When the layer does not configure an active impostor tier extending beyond the effective
// full-3D draw distance, CollectVisibleTiers delegates to [FoliageField.CollectVisible] and
// returns an empty impostorOut. Passing back slices from the previous frame avoids heap
// allocations in steady state.
func (f *FoliageField) CollectVisibleTiers(
	camPos math3d.Vec3,
	frustum math3d.Frustum,
	quality QualityProfile,
	meshOut []FoliageInstance,
	impostorOut []FoliageImpostorInstance,
) ([]FoliageInstance, []FoliageImpostorInstance) {
	impostorOut = impostorOut[:0]
	if f == nil || len(f.chunks) == 0 {
		return meshOut[:0], impostorOut
	}
	if !f.Layer.HasImpostor() {
		return f.CollectVisible(camPos, frustum, quality, meshOut), impostorOut
	}

	fullEnd := effectiveMaxDistance(quality.MaxDistance, f.Layer.BaseMaxDistance)
	if f.Layer.ImpostorStartDistance > 0 {
		if fullEnd <= 0 || f.Layer.ImpostorStartDistance < fullEnd {
			fullEnd = f.Layer.ImpostorStartDistance
		}
	}
	impMax := f.Layer.ImpostorMaxDistance
	if impMax <= 0 || (fullEnd > 0 && impMax <= fullEnd) {
		return f.CollectVisible(camPos, frustum, quality, meshOut), impostorOut
	}

	meshOut = meshOut[:0]
	densityScale := math3d.Clamp(quality.DensityScale, 0, 1)
	if densityScale <= 0 {
		return meshOut, impostorOut
	}

	// Determine mesh fade-out / impostor cross-fade band [meshFadeStart, fullEnd].
	var meshFadeStart float32
	if fullEnd > 0 {
		if f.Layer.ImpostorCrossFadeWidth > 0 {
			meshFadeStart = max(0, fullEnd-f.Layer.ImpostorCrossFadeWidth)
		} else {
			meshFadeStart = fullEnd * math3d.Clamp(quality.FadeStartRatio, 0, 1)
		}
	}
	meshFadeSpan := fullEnd - meshFadeStart
	invMeshFadeSpan := float32(0)
	if meshFadeSpan > 1e-6 {
		invMeshFadeSpan = 1 / meshFadeSpan
	}

	// Determine far fade-out tail [impFadeStart, impMax] for distant impostors.
	impFadeRatio := f.Layer.ImpostorFadeStartRatio
	if impFadeRatio <= 0 {
		impFadeRatio = quality.FadeStartRatio
	}
	if impFadeRatio <= 0 {
		impFadeRatio = 0.85
	}
	impFadeRatio = math3d.Clamp(impFadeRatio, 0, 1)
	impFadeStart := impMax * impFadeRatio
	if impFadeStart < fullEnd {
		impFadeStart = fullEnd
	}
	impFadeSpan := impMax - impFadeStart
	invImpFadeSpan := float32(0)
	if impFadeSpan > 1e-6 {
		invImpFadeSpan = 1 / impFadeSpan
	}

	impMaxSq := impMax * impMax
	meshFadeStartSq := meshFadeStart * meshFadeStart
	ff := makeFastFrustumPlanes(&frustum.Planes)
	planes := frustum.Planes
	transforms := f.transforms
	posRadii := f.posRadius

	for i := range f.chunks {
		ch := &f.chunks[i]
		minD2, maxD2 := aabbMinMaxDistSq(ch.bounds, camPos)
		if minD2 > impMaxSq {
			continue
		}

		outside, planeMask := ff.classifyBoxMask(ch.bounds)
		if outside {
			continue
		}

		limit := ch.count
		if densityScale < 1 {
			limit = int(float32(ch.count)*densityScale + 0.5)
			if limit <= 0 {
				continue
			}
			if limit > ch.count {
				limit = ch.count
			}
		}

		chunkSlice := transforms[ch.start : ch.start+limit]
		chunkPR := posRadii[ch.start : ch.start+limit]
		chunkPhases := f.phases[ch.start : ch.start+limit]

		// Fast path: entire chunk is inside frustum and strictly within full-3D near range.
		if planeMask == 0 && fullEnd > 0 && maxD2 <= meshFadeStartSq {
			base := len(meshOut)
			if cap(meshOut) < base+limit {
				grown := make([]FoliageInstance, base+limit, max(cap(meshOut)*2, base+limit))
				copy(grown, meshOut)
				meshOut = grown
			} else {
				meshOut = meshOut[:base+limit]
			}
			dst := meshOut[base : base+limit]
			for j := range chunkSlice {
				dst[j] = FoliageInstance{
					Transform: chunkSlice[j],
					Fade:      1,
					Phase:     chunkPhases[j],
				}
			}
			continue
		}

		for j := range chunkPR {
			pr := chunkPR[j]
			dx := pr.x - camPos.X
			dy := pr.y - camPos.Y
			dz := pr.z - camPos.Z
			d2 := dx*dx + dy*dy + dz*dz

			reach := float32(0)
			if f.sphereDist {
				reach = pr.r
			}
			farLimit := impMax + reach
			if d2 >= farLimit*farLimit {
				continue
			}

			if planeMask != 0 && !sphereInFrustumMask(&planes, planeMask, pr.x, pr.y, pr.z, -pr.r) {
				continue
			}

			m := &chunkSlice[j]
			dist := float32(math.Sqrt(float64(d2))) - reach
			if dist < 0 {
				dist = 0
			}

			// Pure near 3D mesh range.
			if fullEnd > 0 && dist <= meshFadeStart {
				meshOut = append(meshOut, FoliageInstance{
					Transform: *m,
					Fade:      1,
					Phase:     chunkPhases[j],
				})
				continue
			}

			// Compute far fade for impostor tier.
			farFade := float32(1)
			if dist > impFadeStart {
				if invImpFadeSpan == 0 {
					continue
				}
				t := math3d.Clamp((dist-impFadeStart)*invImpFadeSpan, 0, 1)
				farFade = 1 - t*t*(3-2*t)
				if farFade <= 0 {
					continue
				}
			}

			// Cross-fade band: emit fading-out full-3D mesh + fading-in complementary impostor.
			if fullEnd > 0 && dist < fullEnd && invMeshFadeSpan > 0 {
				t := math3d.Clamp((dist-meshFadeStart)*invMeshFadeSpan, 0, 1)
				s := t * t * (3 - 2*t)
				meshFade := 1 - s
				if meshFade > 0 {
					meshOut = append(meshOut, FoliageInstance{
						Transform: *m,
						Fade:      meshFade,
						Phase:     chunkPhases[j],
					})
				}
				impFade := s * farFade
				if impFade > 0 {
					impostorOut = append(impostorOut, FoliageImpostorInstance{
						Transform:   *m,
						Fade:        impFade,
						CrossFadeIn: true,
					})
				}
				continue
			}

			// Pure distant impostor range.
			impostorOut = append(impostorOut, FoliageImpostorInstance{
				Transform:   *m,
				Fade:        farFade,
				CrossFadeIn: false,
			})
		}
	}

	return meshOut, impostorOut
}

// CollectOutsideFrustum appends scattered instances within effective draw
// distance of camPos (honoring quality.DensityScale and Fade) that lie outside
// frustum into out, preserving existing elements already in out.
//
// Callers rendering shadows can call CollectVisible followed by
// CollectOutsideFrustum into the same slice so main-pass draws consume
// out[:visibleCount] and shadow passes consume out[:len(out)] from one
// InstanceBuffer without duplicating any in-frustum instance.
func (f *FoliageField) CollectOutsideFrustum(
	camPos math3d.Vec3,
	frustum math3d.Frustum,
	quality QualityProfile,
	out []FoliageInstance,
) []FoliageInstance {
	if f == nil || len(f.chunks) == 0 {
		return out
	}

	densityScale := math3d.Clamp(quality.DensityScale, 0, 1)
	if densityScale <= 0 {
		return out
	}

	maxDist := effectiveMaxDistance(quality.MaxDistance, f.Layer.BaseMaxDistance)
	hasMaxDist := maxDist > 0
	maxDistSq := maxDist * maxDist

	fadeRatio := math3d.Clamp(quality.FadeStartRatio, 0, 1)
	fadeStart := maxDist * fadeRatio
	fadeStartSq := fadeStart * fadeStart
	fadeSpan := maxDist - fadeStart
	invFadeSpan := float32(0)
	if fadeSpan > 1e-6 {
		invFadeSpan = 1 / fadeSpan
	}

	ff := makeFastFrustumPlanes(&frustum.Planes)
	planes := frustum.Planes
	transforms := f.transforms
	posRadii := f.posRadius

	for i := range f.chunks {
		ch := &f.chunks[i]

		var fullyInsideFade bool
		if hasMaxDist {
			minD2, maxD2 := aabbMinMaxDistSq(ch.bounds, camPos)
			if minD2 > maxDistSq {
				continue
			}
			fullyInsideFade = maxD2 <= fadeStartSq
		} else {
			fullyInsideFade = true
		}

		outside, planeMask := ff.classifyBoxMask(ch.bounds)
		if !outside && planeMask == 0 {
			// Every instance in this chunk was already emitted by CollectVisible.
			continue
		}

		limit := ch.count
		if densityScale < 1 {
			limit = int(float32(ch.count)*densityScale + 0.5)
			if limit <= 0 {
				continue
			}
			if limit > ch.count {
				limit = ch.count
			}
		}

		chunkSlice := transforms[ch.start : ch.start+limit]
		chunkPR := posRadii[ch.start : ch.start+limit]
		chunkPhases := f.phases[ch.start : ch.start+limit]

		// Fast path: entire chunk is outside the frustum and inside fade start distance.
		if outside && fullyInsideFade {
			base := len(out)
			if cap(out) < base+limit {
				grown := make([]FoliageInstance, base+limit, max(cap(out)*2, base+limit))
				copy(grown, out)
				out = grown
			} else {
				out = out[:base+limit]
			}
			dst := out[base : base+limit]
			for j := range chunkSlice {
				dst[j] = FoliageInstance{
					Transform: chunkSlice[j],
					Fade:      1,
					Phase:     chunkPhases[j],
				}
			}
			continue
		}

		for j := range chunkPR {
			pr := chunkPR[j]

			fade := float32(1)
			if hasMaxDist {
				dx := pr.x - camPos.X
				dy := pr.y - camPos.Y
				dz := pr.z - camPos.Z
				reach := float32(0)
				if f.sphereDist {
					reach = pr.r
				}
				var ok bool
				fade, ok = instanceFade(dx*dx+dy*dy+dz*dz, reach, maxDist, fadeStart, invFadeSpan)
				if !ok {
					continue
				}
			}

			if !outside && sphereInFrustumMask(&planes, planeMask, pr.x, pr.y, pr.z, -pr.r) {
				// Already emitted by CollectVisible.
				continue
			}
			out = append(out, FoliageInstance{
				Transform: chunkSlice[j],
				Fade:      fade,
				Phase:     chunkPhases[j],
			})
		}
	}

	return out
}

// instanceFade returns the fade of an instance whose pivot is sqrt(d2) from the camera and whose bounding sphere has radius r, measuring from the sphere's nearest point, and whether it is within maxDist at all.
func instanceFade(d2, r, maxDist, fadeStart, invFadeSpan float32) (float32, bool) {
	reach := maxDist + r
	if d2 >= reach*reach {
		return 0, false
	}
	start := fadeStart + r
	if d2 <= start*start {
		return 1, true
	}
	if invFadeSpan == 0 {
		return 0, false
	}
	t := (float32(math.Sqrt(float64(d2))) - r - fadeStart) * invFadeSpan
	t = math3d.Clamp(t, 0, 1)
	return 1 - t*t*(3-2*t), true
}

func effectiveMaxDistance(qualityMax, baseMax float32) float32 {
	switch {
	case qualityMax > 0 && baseMax > 0:
		return min(qualityMax, baseMax)
	case qualityMax > 0:
		return qualityMax
	case baseMax > 0:
		return baseMax
	default:
		return 0
	}
}

type frustumRelation uint8

const (
	frustumOutside frustumRelation = iota
	frustumIntersect
	frustumInside
)

func classifyAABBFrustum(planes [6]math3d.Plane, b math3d.AABB) frustumRelation {
	intersect := false
	for i := range planes {
		pl := planes[i]
		nx, ny, nz, d := pl.Normal.X, pl.Normal.Y, pl.Normal.Z, pl.D

		var px, py, pz float32
		var qx, qy, qz float32
		if nx >= 0 {
			px, qx = b.Max.X, b.Min.X
		} else {
			px, qx = b.Min.X, b.Max.X
		}
		if ny >= 0 {
			py, qy = b.Max.Y, b.Min.Y
		} else {
			py, qy = b.Min.Y, b.Max.Y
		}
		if nz >= 0 {
			pz, qz = b.Max.Z, b.Min.Z
		} else {
			pz, qz = b.Min.Z, b.Max.Z
		}

		if nx*px+ny*py+nz*pz+d < 0 {
			return frustumOutside
		}
		if nx*qx+ny*qy+nz*qz+d < 0 {
			intersect = true
		}
	}
	if intersect {
		return frustumIntersect
	}
	return frustumInside
}

func sphereInFrustumMask(planes *[6]math3d.Plane, mask uint8, x, y, z, negR float32) bool {
	for m := mask; m != 0; m &= m - 1 {
		pl := &planes[bits.TrailingZeros8(m)]
		if pl.Normal.X*x+pl.Normal.Y*y+pl.Normal.Z*z+pl.D < negR {
			return false
		}
	}
	return true
}

func sphereInFrustumPlanes(planes [6]math3d.Plane, x, y, z, negR float32) bool {
	for i := range planes {
		pl := planes[i]
		if pl.Normal.X*x+pl.Normal.Y*y+pl.Normal.Z*z+pl.D < negR {
			return false
		}
	}
	return true
}

func aabbMinMaxDistSq(b math3d.AABB, p math3d.Vec3) (minD2, maxD2 float32) {
	var dxMin, dyMin, dzMin float32
	if p.X < b.Min.X {
		dxMin = b.Min.X - p.X
	} else if p.X > b.Max.X {
		dxMin = p.X - b.Max.X
	}
	if p.Y < b.Min.Y {
		dyMin = b.Min.Y - p.Y
	} else if p.Y > b.Max.Y {
		dyMin = p.Y - b.Max.Y
	}
	if p.Z < b.Min.Z {
		dzMin = b.Min.Z - p.Z
	} else if p.Z > b.Max.Z {
		dzMin = p.Z - b.Max.Z
	}
	minD2 = dxMin*dxMin + dyMin*dyMin + dzMin*dzMin

	dxMax := max(float32(math.Abs(float64(p.X-b.Min.X))), float32(math.Abs(float64(p.X-b.Max.X))))
	dyMax := max(float32(math.Abs(float64(p.Y-b.Min.Y))), float32(math.Abs(float64(p.Y-b.Max.Y))))
	dzMax := max(float32(math.Abs(float64(p.Z-b.Min.Z))), float32(math.Abs(float64(p.Z-b.Max.Z))))
	maxD2 = dxMax*dxMax + dyMax*dyMax + dzMax*dzMax
	return minD2, maxD2
}

// shortestArcQuat returns a unit quaternion rotating unit vector from onto to.
func shortestArcQuat(from, to math3d.Vec3) math3d.Quat {
	dot := from.Dot(to)
	if dot <= -1+1e-6 {
		axis := math3d.Vec3UnitX().Cross(from)
		if axis.LenSq() < 1e-6 {
			axis = math3d.Vec3UnitZ().Cross(from)
		}
		return math3d.QuatFromAxisAngle(axis.Norm(), math.Pi)
	}
	c := from.Cross(to)
	if c.LenSq() < 1e-12 {
		return math3d.QuatIdentity()
	}
	return math3d.Quat{X: c.X, Y: c.Y, Z: c.Z, W: 1 + dot}.Norm()
}

// foliageRNG is a fast, deterministic SplitMix64 PRNG for repeatable scattering.
type foliageRNG struct {
	state uint64
}

func newFoliageRNG(seed uint64, cx, cz int) foliageRNG {
	s := seed ^ (uint64(uint32(cx)) * 0x9e3779b97f4a7c15) ^ (uint64(uint32(cz)) * 0xbf58476d1ce4e5b9)
	if s == 0 {
		s = 0x2545f4914f6cdd1d
	}
	return foliageRNG{state: s}
}

func (r *foliageRNG) nextUint64() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// float32 returns a uniform value in [0, 1).
func (r *foliageRNG) float32() float32 {
	return float32(r.nextUint64()>>40) * (1.0 / (1 << 24))
}

// foliageInstancePhase derives a deterministic per-instance wind phase offset
// in [0, 2*pi) from world XZ coordinates without perturbing Scatter's RNG stream.
func foliageInstancePhase(x, z float32) float32 {
	var hx, hz uint64
	if x != 0 {
		hx = uint64(math.Float32bits(x))
	}
	if z != 0 {
		hz = uint64(math.Float32bits(z))
	}
	h := hx*0x9e3779b97f4a7c15 ^ (hz+0xbf58476d1ce4e5b9)*0x94d049bb133111eb
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	u := float32(h>>40) * (1.0 / (1 << 24))
	return u * (2 * math.Pi)
}
