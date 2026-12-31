package mesh3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Marching Cubes limits and defaults.
const (
	// MaxMarchingCubesCells caps the total sample count (nx * ny * nz) accepted by [MarchingCubes] and [MetaballField].
	MaxMarchingCubesCells = 1 << 24
	// DefaultMaxMarchingCubesTriangles is the default triangle cap when [MarchingCubesOptions.MaxTriangles] is zero.
	DefaultMaxMarchingCubesTriangles = 1 << 20
	// MaxMarchingCubesTriangles is the hard upper cap on [MarchingCubesOptions.MaxTriangles].
	MaxMarchingCubesTriangles = 1 << 22
)

// mcEdgeClampEps clamps edge interpolation t to [eps, 1-eps] so grid vertices
// with exact value == IsoLevel never collapse distinct cube edges to the same
// position or create degenerate zero-area triangles while preserving shared-edge
// watertightness.
const mcEdgeClampEps = 1e-4

// MarchingCubesOptions configures isosurface extraction for [MarchingCubes].
type MarchingCubesOptions struct {
	// IsoLevel is the scalar threshold at which the isosurface is extracted.
	IsoLevel float32
	// InsideGreater selects the sign convention:
	// when false (default), values strictly less than IsoLevel are inside (signed-distance
	// field convention, such as |p|-r and fluid3d.LiquidDomain.SurfaceSDF);
	// when true, values strictly greater than IsoLevel are inside (metaball / density convention).
	// Both modes emit counter-clockwise front faces with outward-pointing normals.
	InsideGreater bool
	// FlatNormals emits non-indexed triangles (unshared vertices, len(Indices) == 0) with
	// per-triangle unit geometric face normals instead of smooth gradient normals.
	FlatNormals bool
	// NonIndexed emits unshared vertices per triangle corner (len(Indices) == 0) while
	// keeping smooth gradient normals when FlatNormals is false.
	NonIndexed bool
	// GenerateUVs computes triplanar box-projected 2D UVs in [0, 1] from normalized bounds
	// coordinates using each vertex normal's dominant axis.
	GenerateUVs bool
	// Colors optionally provides per-sample linear RGBA colors in the same i + nx*(j + ny*k)
	// layout as values. When non-empty, len(Colors) must be at least nx*ny*nz and all
	// components must be finite; edge-interpolated colors are written to [Mesh.LinearColors].
	Colors []math3d.Vec4
	// MaxTriangles caps the number of emitted triangles. Zero defaults to
	// [DefaultMaxMarchingCubesTriangles]; values above [MaxMarchingCubesTriangles] are rejected.
	MaxTriangles int
}

// MarchingCubes extracts watertight triangle meshes from 3D scalar grids using
// unambiguous Montani-Scateni-Scopigno (1994) lookup tables and layer-streaming
// edge deduplication.
//
// Its zero value is ready to use. Reusing a MarchingCubes instance with a destination
// [Mesh] via [MarchingCubes.ExtractInto] or [MarchingCubes.ExtractLiquidSurfaceInto]
// runs with zero steady-state heap allocations. A MarchingCubes instance is not safe
// for concurrent use.
type MarchingCubes struct {
	xCur  []uint32
	xNext []uint32
	yCur  []uint32
	yNext []uint32
	zCur  []uint32

	fallbackFlag  []uint8
	fallbackAccum []vec3d

	liquidSDF    []float32
	liquidPadded []float32
	liquidColors []math3d.Vec4
}

// Extract extracts an isosurface [Mesh] from an (nx, ny, nz) scalar grid indexed
// as i + nx*(j + ny*k) over bounds, where sample (0, 0, 0) sits at bounds.Min and
// sample (nx-1, ny-1, nz-1) sits at bounds.Max.
//
// When no cell crosses opts.IsoLevel, Extract returns an empty Mesh and nil error.
// Invalid inputs or exceeding the triangle budget return an error wrapping [ErrInvalidMesh].
func (mc *MarchingCubes) Extract(nx, ny, nz int, values []float32, bounds math3d.AABB, opts MarchingCubesOptions) (Mesh, error) {
	var dst Mesh
	if err := mc.ExtractInto(&dst, nx, ny, nz, values, bounds, opts); err != nil {
		return Mesh{}, err
	}
	return dst, nil
}

// ExtractInto extracts an isosurface into dst, reusing dst's backing slices and mc's
// internal edge-deduplication slabs so steady-state reuse makes zero heap allocations.
func (mc *MarchingCubes) ExtractInto(dst *Mesh, nx, ny, nz int, values []float32, bounds math3d.AABB, opts MarchingCubesOptions) error {
	if mc == nil {
		return fmt.Errorf("%w: nil MarchingCubes", ErrInvalidMesh)
	}
	if dst == nil {
		return fmt.Errorf("%w: nil destination mesh", ErrInvalidMesh)
	}
	total, err := validateGridDims(nx, ny, nz, "marching cubes")
	if err != nil {
		return err
	}
	if len(values) < total {
		return fmt.Errorf("%w: marching cubes values length %d is smaller than %d (%dx%dx%d)", ErrInvalidMesh, len(values), total, nx, ny, nz)
	}
	if err := validateGridBounds(bounds, "marching cubes"); err != nil {
		return err
	}
	if !finite(opts.IsoLevel) {
		return fmt.Errorf("%w: marching cubes isoLevel %v must be finite", ErrInvalidMesh, opts.IsoLevel)
	}
	maxTris := opts.MaxTriangles
	if maxTris == 0 {
		maxTris = DefaultMaxMarchingCubesTriangles
	}
	if maxTris < 0 || maxTris > MaxMarchingCubesTriangles {
		return fmt.Errorf("%w: marching cubes maxTriangles %d must be in [0, %d]", ErrInvalidMesh, opts.MaxTriangles, MaxMarchingCubesTriangles)
	}
	hasColors := len(opts.Colors) > 0
	if hasColors {
		if len(opts.Colors) < total {
			return fmt.Errorf("%w: marching cubes colors length %d is smaller than %d (%dx%dx%d)", ErrInvalidMesh, len(opts.Colors), total, nx, ny, nz)
		}
		for i := range total {
			c := opts.Colors[i]
			if !finite(c.X) || !finite(c.Y) || !finite(c.Z) || !finite(c.W) {
				return fmt.Errorf("%w: marching cubes color %d is not finite", ErrInvalidMesh, i)
			}
		}
	}
	for i := range total {
		if !finite(values[i]) {
			return fmt.Errorf("%w: marching cubes value %d is not finite", ErrInvalidMesh, i)
		}
	}

	resetMeshForReuse(dst)

	g := mcGrid{
		nx:            nx,
		ny:            ny,
		nz:            nz,
		strideZ:       nx * ny,
		values:        values,
		colors:        opts.Colors,
		hasColors:     hasColors,
		generateUVs:   opts.GenerateUVs,
		insideGreater: opts.InsideGreater,
		iso:           opts.IsoLevel,
		iso64:         float64(opts.IsoLevel),
		minX:          float64(bounds.Min.X),
		minY:          float64(bounds.Min.Y),
		minZ:          float64(bounds.Min.Z),
		dx:            (float64(bounds.Max.X) - float64(bounds.Min.X)) / float64(nx-1),
		dy:            (float64(bounds.Max.Y) - float64(bounds.Min.Y)) / float64(ny-1),
		dz:            (float64(bounds.Max.Z) - float64(bounds.Min.Z)) / float64(nz-1),
		invSizeX:      1.0 / (float64(bounds.Max.X) - float64(bounds.Min.X)),
		invSizeY:      1.0 / (float64(bounds.Max.Y) - float64(bounds.Min.Y)),
		invSizeZ:      1.0 / (float64(bounds.Max.Z) - float64(bounds.Min.Z)),
		gradSign:      1.0,
	}
	g.invDx = 1.0 / g.dx
	g.invDy = 1.0 / g.dy
	g.invDz = 1.0 / g.dz
	g.inv2Dx = 0.5 * g.invDx
	g.inv2Dy = 0.5 * g.invDy
	g.inv2Dz = 0.5 * g.invDz
	if opts.InsideGreater {
		g.gradSign = -1.0
	}

	if opts.FlatNormals || opts.NonIndexed {
		return mc.extractNonIndexed(dst, &g, opts.FlatNormals, maxTris)
	}
	return mc.extractIndexed(dst, &g, maxTris)
}

// ExtractLiquidSurface samples d.SurfaceSDF(radius) and extracts a closed, watertight
// triangle mesh enclosing the liquid particles in d's domain-local meter coordinates.
//
// A radius of 0 uses [fluid3d.LiquidDomain.SurfaceSDF]'s default particle radius; negative
// or non-finite radii return an error wrapping [ErrInvalidMesh]. Boundary faces are padded
// by one exterior layer so liquid resting against the domain walls closes cleanly at
// [-Size/2, Size/2].
func (mc *MarchingCubes) ExtractLiquidSurface(d *fluid3d.LiquidDomain, radius float32, opts MarchingCubesOptions) (Mesh, error) {
	var dst Mesh
	if err := mc.ExtractLiquidSurfaceInto(&dst, d, radius, opts); err != nil {
		return Mesh{}, err
	}
	return dst, nil
}

// ExtractLiquidSurfaceInto is the zero-steady-state-allocation variant of
// [MarchingCubes.ExtractLiquidSurface].
func (mc *MarchingCubes) ExtractLiquidSurfaceInto(dst *Mesh, d *fluid3d.LiquidDomain, radius float32, opts MarchingCubesOptions) error {
	if mc == nil {
		return fmt.Errorf("%w: nil MarchingCubes", ErrInvalidMesh)
	}
	if dst == nil {
		return fmt.Errorf("%w: nil destination mesh", ErrInvalidMesh)
	}
	if d == nil {
		return fmt.Errorf("%w: nil liquid domain", ErrInvalidMesh)
	}
	if !finite(radius) || radius < 0 {
		return fmt.Errorf("%w: liquid surface radius %v must be finite and non-negative", ErrInvalidMesh, radius)
	}
	if !finite(opts.IsoLevel) {
		return fmt.Errorf("%w: liquid surface isoLevel %v must be finite", ErrInvalidMesh, opts.IsoLevel)
	}
	if opts.MaxTriangles < 0 || opts.MaxTriangles > MaxMarchingCubesTriangles {
		return fmt.Errorf("%w: liquid surface maxTriangles %d must be in [0, %d]", ErrInvalidMesh, opts.MaxTriangles, MaxMarchingCubesTriangles)
	}

	nx, ny, nz := d.Dims()
	if nx < 1 || ny < 1 || nz < 1 {
		return fmt.Errorf("%w: liquid domain has invalid dimensions (%d, %d, %d)", ErrInvalidMesh, nx, ny, nz)
	}
	pnx, pny, pnz := nx+2, ny+2, nz+2
	pTotal, err := validateGridDims(pnx, pny, pnz, "liquid surface")
	if err != nil {
		return err
	}

	origTotal := nx * ny * nz
	hasColors := len(opts.Colors) > 0
	if hasColors {
		if len(opts.Colors) < origTotal {
			return fmt.Errorf("%w: liquid surface colors length %d is smaller than %d (%dx%dx%d)", ErrInvalidMesh, len(opts.Colors), origTotal, nx, ny, nz)
		}
		for i := range origTotal {
			c := opts.Colors[i]
			if !finite(c.X) || !finite(c.Y) || !finite(c.Z) || !finite(c.W) {
				return fmt.Errorf("%w: liquid surface color %d is not finite", ErrInvalidMesh, i)
			}
		}
	}

	mc.liquidSDF = d.SurfaceSDF(mc.liquidSDF, radius)
	mc.liquidPadded = ensureFloat32Slice(mc.liquidPadded, pTotal)

	const ghostMinMargin float32 = 1e-4
	iso := opts.IsoLevel
	insideGreater := opts.InsideGreater

	for pk := range pnz {
		ck := clampGridIndex(pk-1, nz)
		kGhost := pk == 0 || pk == pnz-1
		pLayer := pk * pnx * pny
		cLayer := ck * nx * ny
		for pj := range pny {
			cj := clampGridIndex(pj-1, ny)
			jGhost := pj == 0 || pj == pny-1
			pRow := pLayer + pj*pnx
			cRow := cLayer + cj*nx
			if !kGhost && !jGhost {
				copy(mc.liquidPadded[pRow+1:pRow+1+nx], mc.liquidSDF[cRow:cRow+nx])
				mc.liquidPadded[pRow] = liquidGhostValue(mc.liquidSDF[cRow], iso, insideGreater, ghostMinMargin)
				mc.liquidPadded[pRow+pnx-1] = liquidGhostValue(mc.liquidSDF[cRow+nx-1], iso, insideGreater, ghostMinMargin)
				continue
			}
			for pi := range pnx {
				ci := clampGridIndex(pi-1, nx)
				mc.liquidPadded[pRow+pi] = liquidGhostValue(mc.liquidSDF[cRow+ci], iso, insideGreater, ghostMinMargin)
			}
		}
	}

	extractOpts := opts
	if hasColors {
		mc.liquidColors = ensureVec4Slice(mc.liquidColors, pTotal)
		for pk := range pnz {
			ck := clampGridIndex(pk-1, nz)
			pLayer := pk * pnx * pny
			cLayer := ck * nx * ny
			for pj := range pny {
				cj := clampGridIndex(pj-1, ny)
				pRow := pLayer + pj*pnx
				cRow := cLayer + cj*nx
				for pi := range pnx {
					ci := clampGridIndex(pi-1, nx)
					mc.liquidColors[pRow+pi] = opts.Colors[cRow+ci]
				}
			}
		}
		extractOpts.Colors = mc.liquidColors
	}

	cfg := d.Config()
	hx := cfg.Size[0] / float32(nx)
	hy := cfg.Size[1] / float32(ny)
	hz := cfg.Size[2] / float32(nz)
	halfX := cfg.Size[0] * 0.5
	halfY := cfg.Size[1] * 0.5
	halfZ := cfg.Size[2] * 0.5
	// Interior samples pi=1..nx sit at exact cell centers -half + (i+0.5)*h,
	// and ghost samples pi=0 and pi=nx+1 sit one cell outside at ±(half + 0.5*h)
	// so mirrored ghost values place wall caps cleanly on ±half.
	paddedBounds := math3d.AABB{
		Min: math3d.Vec3{X: -halfX - 0.5*hx, Y: -halfY - 0.5*hy, Z: -halfZ - 0.5*hz},
		Max: math3d.Vec3{X: halfX + 0.5*hx, Y: halfY + 0.5*hy, Z: halfZ + 0.5*hz},
	}

	return mc.ExtractInto(dst, pnx, pny, pnz, mc.liquidPadded, paddedBounds, extractOpts)
}

func liquidGhostValue(near, iso float32, insideGreater bool, minMargin float32) float32 {
	n64, iso64, m64 := float64(near), float64(iso), float64(minMargin)
	var out float64
	if !insideGreater {
		if n64 < iso64 {
			out = iso64 + max(iso64-n64, m64)
		} else {
			out = max(n64, iso64+m64)
		}
	} else {
		if n64 > iso64 {
			out = iso64 - max(n64-iso64, m64)
		} else {
			out = min(n64, iso64-m64)
		}
	}
	return clampFloat32(out)
}

func clampFloat32(v float64) float32 {
	if v > math.MaxFloat32 {
		return math.MaxFloat32
	}
	if v < -math.MaxFloat32 {
		return -math.MaxFloat32
	}
	return cleanMeshFloat32(float32(v))
}

func clampGridIndex(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

type mcGrid struct {
	nx, ny, nz    int
	strideZ       int
	values        []float32
	colors        []math3d.Vec4
	hasColors     bool
	generateUVs   bool
	insideGreater bool
	iso           float32
	iso64         float64

	minX, minY, minZ       float64
	dx, dy, dz             float64
	invDx, invDy, invDz    float64
	inv2Dx, inv2Dy, inv2Dz float64
	invSizeX               float64
	invSizeY               float64
	invSizeZ               float64
	gradSign               float64
}

// gradient computes the world-space central-difference gradient at grid node (i, j, k),
// falling back to one-sided differences on grid boundaries.
func (g *mcGrid) gradient(i, j, k int) vec3d {
	var gx, gy, gz float64
	base := i + g.nx*j + g.strideZ*k
	switch {
	case i == 0:
		gx = (float64(g.values[base+1]) - float64(g.values[base])) * g.invDx
	case i == g.nx-1:
		gx = (float64(g.values[base]) - float64(g.values[base-1])) * g.invDx
	default:
		gx = (float64(g.values[base+1]) - float64(g.values[base-1])) * g.inv2Dx
	}
	switch {
	case j == 0:
		gy = (float64(g.values[base+g.nx]) - float64(g.values[base])) * g.invDy
	case j == g.ny-1:
		gy = (float64(g.values[base]) - float64(g.values[base-g.nx])) * g.invDy
	default:
		gy = (float64(g.values[base+g.nx]) - float64(g.values[base-g.nx])) * g.inv2Dy
	}
	switch {
	case k == 0:
		gz = (float64(g.values[base+g.strideZ]) - float64(g.values[base])) * g.invDz
	case k == g.nz-1:
		gz = (float64(g.values[base]) - float64(g.values[base-g.strideZ])) * g.invDz
	default:
		gz = (float64(g.values[base+g.strideZ]) - float64(g.values[base-g.strideZ])) * g.inv2Dz
	}
	return vec3d{x: gx, y: gy, z: gz}
}

func (g *mcGrid) edgeVertex(i0, j0, k0, i1, j1, k1 int, v0, v1 float32, computeNormal bool) (pos math3d.Vec3, nrm math3d.Vec3, col math3d.Vec4, normalOK bool) {
	denom := float64(v1) - float64(v0)
	t := 0.5
	if denom != 0 {
		t = (g.iso64 - float64(v0)) / denom
		if t < mcEdgeClampEps {
			t = mcEdgeClampEps
		} else if t > 1.0-mcEdgeClampEps {
			t = 1.0 - mcEdgeClampEps
		}
	}

	px := g.minX + (float64(i0)+float64(i1-i0)*t)*g.dx
	py := g.minY + (float64(j0)+float64(j1-j0)*t)*g.dy
	pz := g.minZ + (float64(k0)+float64(k1-k0)*t)*g.dz
	pos = cleanMeshVec3(math3d.Vec3{X: float32(px), Y: float32(py), Z: float32(pz)})

	if computeNormal {
		g0 := g.gradient(i0, j0, k0)
		g1 := g.gradient(i1, j1, k1)
		grad := vec3d{
			x: (g0.x + (g1.x-g0.x)*t) * g.gradSign,
			y: (g0.y + (g1.y-g0.y)*t) * g.gradSign,
			z: (g0.z + (g1.z-g0.z)*t) * g.gradSign,
		}
		if unit, ok := unitVec3d(grad); ok {
			nrm = unit.toCleanVec3()
			normalOK = true
		}
	}

	if g.hasColors {
		c0 := g.colors[i0+g.nx*j0+g.strideZ*k0]
		c1 := g.colors[i1+g.nx*j1+g.strideZ*k1]
		col = math3d.Vec4{
			X: clampFloat32(float64(c0.X) + (float64(c1.X)-float64(c0.X))*t),
			Y: clampFloat32(float64(c0.Y) + (float64(c1.Y)-float64(c0.Y))*t),
			Z: clampFloat32(float64(c0.Z) + (float64(c1.Z)-float64(c0.Z))*t),
			W: clampFloat32(float64(c0.W) + (float64(c1.W)-float64(c0.W))*t),
		}
	}
	return pos, nrm, col, normalOK
}

func (g *mcGrid) triplanarUV(pos, nrm math3d.Vec3) math3d.Vec2 {
	nx := math.Abs(float64(nrm.X))
	ny := math.Abs(float64(nrm.Y))
	nz := math.Abs(float64(nrm.Z))
	u := (float64(pos.X) - g.minX) * g.invSizeX
	v := (float64(pos.Y) - g.minY) * g.invSizeY
	w := (float64(pos.Z) - g.minZ) * g.invSizeZ
	switch {
	case nx >= ny && nx >= nz:
		return cleanMeshVec2(math3d.Vec2{X: float32(w), Y: float32(v)})
	case ny >= nx && ny >= nz:
		return cleanMeshVec2(math3d.Vec2{X: float32(u), Y: float32(w)})
	default:
		return cleanMeshVec2(math3d.Vec2{X: float32(u), Y: float32(v)})
	}
}

func (mc *MarchingCubes) extractIndexed(dst *Mesh, g *mcGrid, maxTris int) error {
	nx, ny, nz := g.nx, g.ny, g.nz
	xSpan := nx - 1
	xSlabLen := xSpan * ny
	ySlabLen := nx * (ny - 1)
	zSlabLen := nx * ny

	mc.xCur = ensureUint32Slice(mc.xCur, xSlabLen)
	mc.xNext = ensureUint32Slice(mc.xNext, xSlabLen)
	mc.yCur = ensureUint32Slice(mc.yCur, ySlabLen)
	mc.yNext = ensureUint32Slice(mc.yNext, ySlabLen)
	mc.zCur = ensureUint32Slice(mc.zCur, zSlabLen)

	clear(mc.xCur)
	clear(mc.yCur)

	iso := g.iso
	insideGreater := g.insideGreater
	strideZ := g.strideZ
	vals := g.values
	triCount := 0
	needNormalFallback := false

	var cv [8]float32
	var edgeVerts [12]uint32

	for k := range nz - 1 {
		if k > 0 {
			mc.xCur, mc.xNext = mc.xNext, mc.xCur
			mc.yCur, mc.yNext = mc.yNext, mc.yCur
		}
		clear(mc.xNext)
		clear(mc.yNext)
		clear(mc.zCur)

		kBase := k * strideZ
		for j := range ny - 1 {
			jBase := kBase + j*nx
			for i := range nx - 1 {
				b0 := jBase + i
				b1 := b0 + nx
				b2 := b0 + strideZ
				b3 := b1 + strideZ
				cv[0] = vals[b0]
				cv[1] = vals[b0+1]
				cv[2] = vals[b1]
				cv[3] = vals[b1+1]
				cv[4] = vals[b2]
				cv[5] = vals[b2+1]
				cv[6] = vals[b3]
				cv[7] = vals[b3+1]

				var mask uint8
				if !insideGreater {
					if cv[0] < iso {
						mask |= 1 << 0
					}
					if cv[1] < iso {
						mask |= 1 << 1
					}
					if cv[2] < iso {
						mask |= 1 << 2
					}
					if cv[3] < iso {
						mask |= 1 << 3
					}
					if cv[4] < iso {
						mask |= 1 << 4
					}
					if cv[5] < iso {
						mask |= 1 << 5
					}
					if cv[6] < iso {
						mask |= 1 << 6
					}
					if cv[7] < iso {
						mask |= 1 << 7
					}
				} else {
					if cv[0] > iso {
						mask |= 1 << 0
					}
					if cv[1] > iso {
						mask |= 1 << 1
					}
					if cv[2] > iso {
						mask |= 1 << 2
					}
					if cv[3] > iso {
						mask |= 1 << 3
					}
					if cv[4] > iso {
						mask |= 1 << 4
					}
					if cv[5] > iso {
						mask |= 1 << 5
					}
					if cv[6] > iso {
						mask |= 1 << 6
					}
					if cv[7] > iso {
						mask |= 1 << 7
					}
				}

				edgeMask := mcEdgeTable[mask]
				if edgeMask == 0 {
					continue
				}

				for e := range 12 {
					if edgeMask&(1<<e) == 0 {
						continue
					}
					var slot *uint32
					switch e {
					case 0:
						slot = &mc.xCur[j*xSpan+i]
					case 1:
						slot = &mc.xCur[(j+1)*xSpan+i]
					case 2:
						slot = &mc.xNext[j*xSpan+i]
					case 3:
						slot = &mc.xNext[(j+1)*xSpan+i]
					case 4:
						slot = &mc.yCur[j*nx+i]
					case 5:
						slot = &mc.yCur[j*nx+i+1]
					case 6:
						slot = &mc.yNext[j*nx+i]
					case 7:
						slot = &mc.yNext[j*nx+i+1]
					case 8:
						slot = &mc.zCur[j*nx+i]
					case 9:
						slot = &mc.zCur[j*nx+i+1]
					case 10:
						slot = &mc.zCur[(j+1)*nx+i]
					case 11:
						slot = &mc.zCur[(j+1)*nx+i+1]
					}
					if *slot == 0 {
						ep := mcEdgeEndpoints[e]
						c0, c1 := mcCornerOffset[ep[0]], mcCornerOffset[ep[1]]
						pos, nrm, col, ok := g.edgeVertex(
							i+c0[0], j+c0[1], k+c0[2],
							i+c1[0], j+c1[1], k+c1[2],
							cv[ep[0]], cv[ep[1]], true,
						)
						if !ok {
							needNormalFallback = true
						}
						vid := uint32(len(dst.Positions))
						dst.Positions = append(dst.Positions, pos)
						dst.Normals = append(dst.Normals, nrm)
						if g.generateUVs {
							dst.UVs = append(dst.UVs, g.triplanarUV(pos, nrm))
						}
						if g.hasColors {
							dst.LinearColors = append(dst.LinearColors, col)
						}
						*slot = vid + 1
					}
					edgeVerts[e] = *slot - 1
				}

				row := &mcTriTable[mask]
				for t := 0; row[t] >= 0; t += 3 {
					triCount++
					if triCount > maxTris {
						resetMeshForReuse(dst)
						return fmt.Errorf("%w: marching cubes triangle count exceeds limit %d", ErrInvalidMesh, maxTris)
					}
					dst.Indices = append(dst.Indices, edgeVerts[row[t]], edgeVerts[row[t+1]], edgeVerts[row[t+2]])
				}
			}
		}
	}

	if needNormalFallback {
		mc.resolveFallbackNormals(dst, g)
	}
	return nil
}

func (mc *MarchingCubes) resolveFallbackNormals(dst *Mesh, g *mcGrid) {
	nVerts := len(dst.Positions)
	mc.fallbackFlag = ensureUint8Slice(mc.fallbackFlag, nVerts)
	mc.fallbackAccum = ensureVec3dSlice(mc.fallbackAccum, nVerts)
	clear(mc.fallbackFlag)
	clear(mc.fallbackAccum)

	for i, n := range dst.Normals {
		if n == (math3d.Vec3{}) {
			mc.fallbackFlag[i] = 1
		}
	}
	for t := 0; t+2 < len(dst.Indices); t += 3 {
		a, b, c := dst.Indices[t], dst.Indices[t+1], dst.Indices[t+2]
		if mc.fallbackFlag[a]|mc.fallbackFlag[b]|mc.fallbackFlag[c] == 0 {
			continue
		}
		cross, _, ok := faceNormal64(dst.Positions[a], dst.Positions[b], dst.Positions[c])
		if !ok {
			continue
		}
		if mc.fallbackFlag[a] != 0 {
			mc.fallbackAccum[a] = mc.fallbackAccum[a].add(cross)
		}
		if mc.fallbackFlag[b] != 0 {
			mc.fallbackAccum[b] = mc.fallbackAccum[b].add(cross)
		}
		if mc.fallbackFlag[c] != 0 {
			mc.fallbackAccum[c] = mc.fallbackAccum[c].add(cross)
		}
	}
	for i := range nVerts {
		if mc.fallbackFlag[i] == 0 {
			continue
		}
		if unit, ok := unitVec3d(mc.fallbackAccum[i]); ok {
			dst.Normals[i] = unit.toCleanVec3()
		} else {
			dst.Normals[i] = math3d.Vec3{Y: 1}
		}
		if g.generateUVs {
			dst.UVs[i] = g.triplanarUV(dst.Positions[i], dst.Normals[i])
		}
	}
}

func (mc *MarchingCubes) extractNonIndexed(dst *Mesh, g *mcGrid, flatNormals bool, maxTris int) error {
	nx, ny, nz := g.nx, g.ny, g.nz
	iso := g.iso
	insideGreater := g.insideGreater
	strideZ := g.strideZ
	vals := g.values
	triCount := 0

	var cv [8]float32
	var ePos [12]math3d.Vec3
	var eNrm [12]math3d.Vec3
	var eCol [12]math3d.Vec4
	var eNrmOK [12]bool

	for k := range nz - 1 {
		kBase := k * strideZ
		for j := range ny - 1 {
			jBase := kBase + j*nx
			for i := range nx - 1 {
				b0 := jBase + i
				b1 := b0 + nx
				b2 := b0 + strideZ
				b3 := b1 + strideZ
				cv[0] = vals[b0]
				cv[1] = vals[b0+1]
				cv[2] = vals[b1]
				cv[3] = vals[b1+1]
				cv[4] = vals[b2]
				cv[5] = vals[b2+1]
				cv[6] = vals[b3]
				cv[7] = vals[b3+1]

				var mask uint8
				if !insideGreater {
					if cv[0] < iso {
						mask |= 1 << 0
					}
					if cv[1] < iso {
						mask |= 1 << 1
					}
					if cv[2] < iso {
						mask |= 1 << 2
					}
					if cv[3] < iso {
						mask |= 1 << 3
					}
					if cv[4] < iso {
						mask |= 1 << 4
					}
					if cv[5] < iso {
						mask |= 1 << 5
					}
					if cv[6] < iso {
						mask |= 1 << 6
					}
					if cv[7] < iso {
						mask |= 1 << 7
					}
				} else {
					if cv[0] > iso {
						mask |= 1 << 0
					}
					if cv[1] > iso {
						mask |= 1 << 1
					}
					if cv[2] > iso {
						mask |= 1 << 2
					}
					if cv[3] > iso {
						mask |= 1 << 3
					}
					if cv[4] > iso {
						mask |= 1 << 4
					}
					if cv[5] > iso {
						mask |= 1 << 5
					}
					if cv[6] > iso {
						mask |= 1 << 6
					}
					if cv[7] > iso {
						mask |= 1 << 7
					}
				}

				edgeMask := mcEdgeTable[mask]
				if edgeMask == 0 {
					continue
				}

				for e := range 12 {
					if edgeMask&(1<<e) == 0 {
						continue
					}
					ep := mcEdgeEndpoints[e]
					c0, c1 := mcCornerOffset[ep[0]], mcCornerOffset[ep[1]]
					ePos[e], eNrm[e], eCol[e], eNrmOK[e] = g.edgeVertex(
						i+c0[0], j+c0[1], k+c0[2],
						i+c1[0], j+c1[1], k+c1[2],
						cv[ep[0]], cv[ep[1]], !flatNormals,
					)
				}

				row := &mcTriTable[mask]
				for t := 0; row[t] >= 0; t += 3 {
					triCount++
					if triCount > maxTris {
						resetMeshForReuse(dst)
						return fmt.Errorf("%w: marching cubes triangle count exceeds limit %d", ErrInvalidMesh, maxTris)
					}
					e0, e1, e2 := row[t], row[t+1], row[t+2]
					p0, p1, p2 := ePos[e0], ePos[e1], ePos[e2]
					var n0, n1, n2 math3d.Vec3
					if flatNormals {
						fn := math3d.Vec3{Y: 1}
						if _, unit, ok := faceNormal64(p0, p1, p2); ok {
							fn = unit.toCleanVec3()
						}
						n0, n1, n2 = fn, fn, fn
					} else {
						fn := math3d.Vec3{Y: 1}
						needFace := !eNrmOK[e0] || !eNrmOK[e1] || !eNrmOK[e2]
						if needFace {
							if _, unit, ok := faceNormal64(p0, p1, p2); ok {
								fn = unit.toCleanVec3()
							}
						}
						if eNrmOK[e0] {
							n0 = eNrm[e0]
						} else {
							n0 = fn
						}
						if eNrmOK[e1] {
							n1 = eNrm[e1]
						} else {
							n1 = fn
						}
						if eNrmOK[e2] {
							n2 = eNrm[e2]
						} else {
							n2 = fn
						}
					}
					dst.Positions = append(dst.Positions, p0, p1, p2)
					dst.Normals = append(dst.Normals, n0, n1, n2)
					if g.generateUVs {
						dst.UVs = append(dst.UVs, g.triplanarUV(p0, n0), g.triplanarUV(p1, n1), g.triplanarUV(p2, n2))
					}
					if g.hasColors {
						dst.LinearColors = append(dst.LinearColors, eCol[e0], eCol[e1], eCol[e2])
					}
				}
			}
		}
	}
	return nil
}

func validateGridDims(nx, ny, nz int, label string) (int, error) {
	if nx < 2 || ny < 2 || nz < 2 {
		return 0, fmt.Errorf("%w: %s dimensions (%d, %d, %d) must each be at least 2", ErrInvalidMesh, label, nx, ny, nz)
	}
	p1, ok1 := checkedMulU64(uint64(nx), uint64(ny))
	total, ok2 := checkedMulU64(p1, uint64(nz))
	if !ok1 || !ok2 || total > MaxMarchingCubesCells {
		return 0, fmt.Errorf("%w: %s cell count (%d*%d*%d) exceeds limit %d", ErrInvalidMesh, label, nx, ny, nz, MaxMarchingCubesCells)
	}
	return int(total), nil
}

func validateGridBounds(bounds math3d.AABB, label string) error {
	if !bounds.IsFinite() {
		return fmt.Errorf("%w: %s bounds must be finite", ErrInvalidMesh, label)
	}
	if bounds.Min.X >= bounds.Max.X || bounds.Min.Y >= bounds.Max.Y || bounds.Min.Z >= bounds.Max.Z {
		return fmt.Errorf("%w: %s bounds min %v must be strictly less than max %v", ErrInvalidMesh, label, bounds.Min, bounds.Max)
	}
	if !finite3(bounds.Max.Sub(bounds.Min)) {
		return fmt.Errorf("%w: %s bounds extent overflows float32", ErrInvalidMesh, label)
	}
	return nil
}

func resetMeshForReuse(dst *Mesh) {
	dst.Positions = dst.Positions[:0]
	dst.Normals = dst.Normals[:0]
	dst.UVs = dst.UVs[:0]
	dst.Indices = dst.Indices[:0]
	dst.LinearColors = dst.LinearColors[:0]
	dst.Colors = dst.Colors[:0]
	dst.Tangents = dst.Tangents[:0]
	dst.UV2s = dst.UV2s[:0]
	dst.ExtraColors = nil
	dst.Custom = nil
	dst.Faces = nil
}

func ensureUint32Slice(s []uint32, n int) []uint32 {
	if cap(s) < n {
		return make([]uint32, n)
	}
	return s[:n]
}

func ensureUint8Slice(s []uint8, n int) []uint8 {
	if cap(s) < n {
		return make([]uint8, n)
	}
	return s[:n]
}

func ensureFloat32Slice(s []float32, n int) []float32 {
	if cap(s) < n {
		return make([]float32, n)
	}
	return s[:n]
}

func ensureVec3dSlice(s []vec3d, n int) []vec3d {
	if cap(s) < n {
		return make([]vec3d, n)
	}
	return s[:n]
}

func ensureVec4Slice(s []math3d.Vec4, n int) []math3d.Vec4 {
	if cap(s) < n {
		return make([]math3d.Vec4, n)
	}
	return s[:n]
}
