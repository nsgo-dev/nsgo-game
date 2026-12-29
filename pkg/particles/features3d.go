package particles

import (
	"math"
	"math/rand/v2"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxSubEmitterDepth3D         = 4
	defaultSubEmitterTotalBudget = 16384
)

// SubEmitterMode3D selects when a [SubEmitterRule3D] spawns child particles.
type SubEmitterMode3D uint8

const (
	// SubEmitterAtStart fires when a parent particle is spawned ("atStart").
	SubEmitterAtStart SubEmitterMode3D = iota
	// SubEmitterAtEnd fires when a parent particle expires or is killed by collision ("atEnd").
	SubEmitterAtEnd
	// SubEmitterAtCollision fires when a parent particle enters contact with a [Collider3D] ("atCollision").
	SubEmitterAtCollision
	// SubEmitterConstant emits continuously from live parent particles at Frequency Hz ("constant").
	SubEmitterConstant
)

// String returns the canonical string name of the 3D sub-emitter mode.
func (m SubEmitterMode3D) String() string {
	switch m {
	case SubEmitterAtEnd:
		return "atEnd"
	case SubEmitterAtCollision:
		return "atCollision"
	case SubEmitterConstant:
		return "constant"
	default:
		return "atStart"
	}
}

// SubEmitterRule3D configures a child [Emitter3D] triggered by parent particle events.
//
// The child emitter emits only what its parent triggers: its Config's Rate and Bursts are ignored.
type SubEmitterRule3D struct {
	// Mode selects when child particles are emitted: SubEmitterAtStart, SubEmitterAtEnd, SubEmitterAtCollision, or SubEmitterConstant.
	Mode SubEmitterMode3D
	// Config configures the child emitter spawned by this rule.
	Config Emitter3DConfig
	// Amount is how many child particles emit per trigger (or per constant tick); defaults to 1 when <= 0.
	Amount int
	// Frequency is the emission rate in Hz per live parent particle when Mode is SubEmitterConstant; defaults to 1 when <= 0.
	Frequency float32
	// InheritVelocity adds InheritVelocity * parentWorldVelocity to each spawned child particle's initial velocity.
	InheritVelocity float32
}

func (r SubEmitterRule3D) amount() int {
	if r.Amount > 0 {
		return r.Amount
	}
	return 1
}

func (r SubEmitterRule3D) frequency() float32 {
	if r.Frequency > 0 && !isBadFloat(r.Frequency) {
		return r.Frequency
	}
	return 1
}

func (r SubEmitterRule3D) clone() SubEmitterRule3D {
	return r.cloneWithDepth(0)
}

func (r SubEmitterRule3D) cloneWithDepth(depth int) SubEmitterRule3D {
	return SubEmitterRule3D{
		Mode:            r.Mode,
		Config:          r.Config.cloneWithDepth(depth),
		Amount:          r.Amount,
		Frequency:       r.Frequency,
		InheritVelocity: r.InheritVelocity,
	}
}

// subEmitterBudget tracks the shared total live particle count across a 3D emitter hierarchy.
type subEmitterBudget struct {
	limit int
	total int
}

// Collider3DKind selects the geometry type of a [Collider3D].
type Collider3DKind uint8

const (
	// Collider3DPlane is an infinite half-space defined by Position (a point on the plane) and Normal ("plane").
	Collider3DPlane Collider3DKind = iota
	// Collider3DBox is an oriented box centered at Position with full extents Size and optional Rotation ("box").
	Collider3DBox
	// Collider3DSphere is a sphere centered at Position with Radius ("sphere").
	Collider3DSphere
	// Collider3DSDF is a signed distance field backed by SDF (grid) or SDFFunc (callback) ("sdf").
	Collider3DSDF
	// Collider3DHeightField is a height field backed by HeightGrid or HeightField (e.g. *world3d.Heightmap) ("heightfield").
	Collider3DHeightField
	// Collider3DRaycast delegates swept particle collision to Raycast (e.g. physics3d raycasts) ("raycast").
	Collider3DRaycast
)

// String returns the canonical string name of the 3D collider kind.
func (k Collider3DKind) String() string {
	switch k {
	case Collider3DBox:
		return "box"
	case Collider3DSphere:
		return "sphere"
	case Collider3DSDF:
		return "sdf"
	case Collider3DHeightField:
		return "heightfield"
	case Collider3DRaycast:
		return "raycast"
	default:
		return "plane"
	}
}

// HeightField3D queries world-space terrain elevation and surface normal at (x, z).
// *world3d.Heightmap satisfies this interface directly.
type HeightField3D interface {
	HeightAt(x, z float32) (float32, bool)
	NormalAt(x, z float32) math3d.Vec3
}

// HeightGrid3D is a serializable regular-grid height field implementing [HeightField3D].
type HeightGrid3D struct {
	Origin      math3d.Vec3
	CellSize    float32
	HeightScale float32
	Cols        int
	Rows        int
	Heights     []float32
}

func (h *HeightGrid3D) clone() *HeightGrid3D {
	if h == nil {
		return nil
	}
	out := *h
	if len(h.Heights) > 0 {
		out.Heights = append([]float32(nil), h.Heights...)
	}
	return &out
}

func (h *HeightGrid3D) valid() bool {
	return h != nil && h.Cols >= 2 && h.Rows >= 2 &&
		h.CellSize > 0 && !isBadFloat(h.CellSize) &&
		!isBadFloat(h.HeightScale) &&
		h.Origin.IsFinite() &&
		h.Rows <= len(h.Heights)/h.Cols
}

func (h *HeightGrid3D) scale() float32 {
	if h.HeightScale == 0 {
		return 1
	}
	return h.HeightScale
}

func (h *HeightGrid3D) sample(col, row int) float32 {
	if col < 0 {
		col = 0
	} else if col >= h.Cols {
		col = h.Cols - 1
	}
	if row < 0 {
		row = 0
	} else if row >= h.Rows {
		row = h.Rows - 1
	}
	v := h.Heights[row*h.Cols+col]
	if isBadFloat(v) {
		return h.Origin.Y
	}
	return h.Origin.Y + v*h.scale()
}

func (h *HeightGrid3D) cellCoords(x, z float32) (cx, cz int, fx, fz float32, ok bool) {
	if isBadFloat(x) || isBadFloat(z) {
		return 0, 0, 0, 0, false
	}
	gx := (x - h.Origin.X) / h.CellSize
	gz := (z - h.Origin.Z) / h.CellSize
	maxC := float32(h.Cols - 1)
	maxR := float32(h.Rows - 1)
	if gx < 0 || gz < 0 || gx > maxC || gz > maxR || isBadFloat(gx) || isBadFloat(gz) {
		return 0, 0, 0, 0, false
	}
	cx = int(math.Floor(float64(gx)))
	cz = int(math.Floor(float64(gz)))
	if cx >= h.Cols-1 {
		cx = h.Cols - 2
	}
	if cz >= h.Rows-1 {
		cz = h.Rows - 2
	}
	fx = clamp01(gx - float32(cx))
	fz = clamp01(gz - float32(cz))
	return cx, cz, fx, fz, true
}

// HeightAt returns the barycentric triangle-interpolated world Y height at (x, z).
func (h *HeightGrid3D) HeightAt(x, z float32) (float32, bool) {
	if !h.valid() {
		return 0, false
	}
	cx, cz, fx, fz, ok := h.cellCoords(x, z)
	if !ok {
		return 0, false
	}
	h00 := h.sample(cx, cz)
	h10 := h.sample(cx+1, cz)
	h01 := h.sample(cx, cz+1)
	h11 := h.sample(cx+1, cz+1)
	if fx+fz <= 1 {
		return (1-fx-fz)*h00 + fx*h10 + fz*h01, true
	}
	return (1-fz)*h10 + (1-fx)*h01 + (fx+fz-1)*h11, true
}

// NormalAt returns the unit upward surface normal at (x, z).
func (h *HeightGrid3D) NormalAt(x, z float32) math3d.Vec3 {
	if !h.valid() {
		return math3d.Vec3Up()
	}
	cx, cz, fx, fz, ok := h.cellCoords(x, z)
	if !ok {
		return math3d.Vec3Up()
	}
	h00 := h.sample(cx, cz)
	h10 := h.sample(cx+1, cz)
	h01 := h.sample(cx, cz+1)
	h11 := h.sample(cx+1, cz+1)
	invS := 1 / h.CellSize
	var n math3d.Vec3
	if fx+fz <= 1 {
		n = math3d.Vec3{X: -(h10 - h00) * invS, Y: 1, Z: -(h01 - h00) * invS}
	} else {
		n = math3d.Vec3{X: -(h11 - h01) * invS, Y: 1, Z: -(h11 - h10) * invS}
	}
	if u, ok := unitVec3(n); ok {
		return u
	}
	return math3d.Vec3Up()
}

// SDFGrid3D is a serializable 3D signed distance field over [Min, Max].
// Negative values lie inside solid geometry, positive values outside.
// Samples are laid out in X-major order: index = (z*SizeY + y)*SizeX + x.
type SDFGrid3D struct {
	Min   math3d.Vec3
	Max   math3d.Vec3
	SizeX int
	SizeY int
	SizeZ int
	// File, when set, is the slash-separated path from the project root of a binary file holding Distances in Encoding (see [SDFGrid3D.UnmarshalBinary]); the YAML then names the file instead of listing the distances, and [LoadFieldFiles3D] fills Distances from it.
	File string
	// Encoding is the number format of File's samples.
	Encoding  FieldEncoding3D
	Distances []float32
}

func (g *SDFGrid3D) clone() *SDFGrid3D {
	if g == nil {
		return nil
	}
	out := *g
	if len(g.Distances) > 0 {
		out.Distances = append([]float32(nil), g.Distances...)
	}
	return &out
}

func (g *SDFGrid3D) valid() bool {
	if g == nil || g.SizeX < 2 || g.SizeY < 2 || g.SizeZ < 2 {
		return false
	}
	if !g.Min.IsFinite() || !g.Max.IsFinite() {
		return false
	}
	if !(g.Max.X > g.Min.X) || !(g.Max.Y > g.Min.Y) || !(g.Max.Z > g.Min.Z) {
		return false
	}
	maxN := len(g.Distances)
	return g.SizeX <= maxN/g.SizeY && g.SizeX*g.SizeY <= maxN/g.SizeZ
}

func (g *SDFGrid3D) at(x, y, z int) float32 {
	v := g.Distances[(z*g.SizeY+y)*g.SizeX+x]
	if isBadFloat(v) {
		return 1
	}
	return v
}

// Sample trilinearly interpolates the signed distance at p.
// It returns (0, false) when p is outside [Min, Max] or g is invalid.
func (g *SDFGrid3D) Sample(p math3d.Vec3) (float32, bool) {
	if !g.valid() || !p.IsFinite() {
		return 0, false
	}
	if p.X < g.Min.X || p.X > g.Max.X || p.Y < g.Min.Y || p.Y > g.Max.Y || p.Z < g.Min.Z || p.Z > g.Max.Z {
		return 0, false
	}
	return g.sampleClamped(p), true
}

func (g *SDFGrid3D) sampleClamped(p math3d.Vec3) float32 {
	ux := clamp01((p.X-g.Min.X)/(g.Max.X-g.Min.X)) * float32(g.SizeX-1)
	uy := clamp01((p.Y-g.Min.Y)/(g.Max.Y-g.Min.Y)) * float32(g.SizeY-1)
	uz := clamp01((p.Z-g.Min.Z)/(g.Max.Z-g.Min.Z)) * float32(g.SizeZ-1)

	x0 := min(int(ux), g.SizeX-2)
	y0 := min(int(uy), g.SizeY-2)
	z0 := min(int(uz), g.SizeZ-2)
	tx := ux - float32(x0)
	ty := uy - float32(y0)
	tz := uz - float32(z0)

	c000 := g.at(x0, y0, z0)
	c100 := g.at(x0+1, y0, z0)
	c010 := g.at(x0, y0+1, z0)
	c110 := g.at(x0+1, y0+1, z0)
	c001 := g.at(x0, y0, z0+1)
	c101 := g.at(x0+1, y0, z0+1)
	c011 := g.at(x0, y0+1, z0+1)
	c111 := g.at(x0+1, y0+1, z0+1)

	c00 := c000 + (c100-c000)*tx
	c10 := c010 + (c110-c010)*tx
	c01 := c001 + (c101-c001)*tx
	c11 := c011 + (c111-c011)*tx
	c0 := c00 + (c10-c00)*ty
	c1 := c01 + (c11-c01)*ty
	return c0 + (c1-c0)*tz
}

// Normal estimates the outward unit surface gradient at p via central finite differences.
func (g *SDFGrid3D) Normal(p math3d.Vec3) math3d.Vec3 {
	if !g.valid() || !p.IsFinite() {
		return math3d.Vec3Up()
	}
	ex := (g.Max.X - g.Min.X) / float32(g.SizeX-1) * 0.5
	ey := (g.Max.Y - g.Min.Y) / float32(g.SizeY-1) * 0.5
	ez := (g.Max.Z - g.Min.Z) / float32(g.SizeZ-1) * 0.5
	if !(ex > 0) || !(ey > 0) || !(ez > 0) || isBadFloat(ex) || isBadFloat(ey) || isBadFloat(ez) {
		return math3d.Vec3Up()
	}
	dx := (g.sampleClamped(math3d.Vec3{X: p.X + ex, Y: p.Y, Z: p.Z}) - g.sampleClamped(math3d.Vec3{X: p.X - ex, Y: p.Y, Z: p.Z})) / ex
	dy := (g.sampleClamped(math3d.Vec3{X: p.X, Y: p.Y + ey, Z: p.Z}) - g.sampleClamped(math3d.Vec3{X: p.X, Y: p.Y - ey, Z: p.Z})) / ey
	dz := (g.sampleClamped(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z + ez}) - g.sampleClamped(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z - ez})) / ez
	if n, ok := unitVec3(math3d.Vec3{X: dx, Y: dy, Z: dz}); ok {
		return n
	}
	return math3d.Vec3Up()
}

// Collider3D describes one 3D obstacle that particles collide against during [Emitter3D.Step].
// For Collider3DSDF, Position, Rotation and Scale place the SDF's own space in the world: a world point p is looked up at Rotation⁻¹·(p - Position)/Scale and the distance read there is multiplied by Scale, so a mesh SDF baked in object space follows its object.
type Collider3D struct {
	Kind     Collider3DKind
	Position math3d.Vec3
	Normal   math3d.Vec3
	Size     math3d.Vec3
	Radius   float32
	Rotation math3d.Quat
	// Scale is the uniform scale of a Collider3DSDF's grid or function; 0 means 1. Other kinds ignore it.
	Scale float32
	// Mode selects how particles respond on impact: CollideBounce (default when zero and Kill is false),
	// CollideStop, CollideStick, or CollideKill. Setting Kill: true with zero Mode is equivalent to CollideKill.
	Mode     CollisionMode
	Bounce   float32
	Friction float32
	// Kill is the legacy boolean shorthand for Mode: CollideKill.
	Kill bool
	// LifetimeLoss is the fraction of a particle's total lifetime in [0, 1] removed on each collision.
	LifetimeLoss float32
	// MinKillSpeed removes a particle on collision when its post-response speed is below this threshold (>= 0; 0 disables).
	MinKillSpeed float32

	// SDF is an optional serializable 3D signed distance grid for Collider3DSDF.
	SDF *SDFGrid3D
	// SDFFunc is an optional runtime signed distance function for Collider3DSDF (negative = inside). Not serialized.
	SDFFunc func(p math3d.Vec3) float32
	// HeightGrid is an optional serializable height field for Collider3DHeightField.
	HeightGrid *HeightGrid3D
	// HeightField is an optional runtime height field for Collider3DHeightField (e.g. *world3d.Heightmap). Not serialized.
	HeightField HeightField3D
	// Raycast is an optional runtime swept collision callback for Collider3DRaycast (e.g. physics3d raycasts). Not serialized.
	Raycast func(from, to math3d.Vec3, radius float32) (hit bool, hitPos, normal math3d.Vec3)
}

func (c Collider3D) clone() Collider3D {
	out := c
	out.SDF = c.SDF.clone()
	out.HeightGrid = c.HeightGrid.clone()
	return out
}

func (c *Collider3D) effectiveMode() CollisionMode {
	if c.Mode != CollideNone {
		return c.Mode
	}
	if c.Kill {
		return CollideKill
	}
	return CollideBounce
}

// PlaneCollider3D returns an infinite plane collider through point with outward normal.
func PlaneCollider3D(point, normal math3d.Vec3, bounce, friction float32) Collider3D {
	return Collider3D{
		Kind:     Collider3DPlane,
		Position: point,
		Normal:   normal,
		Bounce:   bounce,
		Friction: friction,
	}
}

// BoxCollider3D returns a box collider centered at center with full extents size.
func BoxCollider3D(center, size math3d.Vec3, bounce, friction float32) Collider3D {
	return Collider3D{
		Kind:     Collider3DBox,
		Position: center,
		Size:     size,
		Bounce:   bounce,
		Friction: friction,
	}
}

// SphereCollider3D returns a sphere collider centered at center with radius.
func SphereCollider3D(center math3d.Vec3, radius, bounce, friction float32) Collider3D {
	return Collider3D{
		Kind:     Collider3DSphere,
		Position: center,
		Radius:   radius,
		Bounce:   bounce,
		Friction: friction,
	}
}

// SDFCollider3D returns a collider backed by a runtime signed distance function (negative = inside).
func SDFCollider3D(fn func(math3d.Vec3) float32, bounce, friction float32) Collider3D {
	return Collider3D{
		Kind:     Collider3DSDF,
		SDFFunc:  fn,
		Bounce:   bounce,
		Friction: friction,
	}
}

// SDFGridCollider3D returns a collider backed by a 3D signed distance grid.
func SDFGridCollider3D(grid *SDFGrid3D, bounce, friction float32) Collider3D {
	return Collider3D{
		Kind:     Collider3DSDF,
		SDF:      grid,
		Bounce:   bounce,
		Friction: friction,
	}
}

// HeightFieldCollider3D returns a collider backed by a [HeightField3D] (such as *world3d.Heightmap or *HeightGrid3D).
func HeightFieldCollider3D(hf HeightField3D, bounce, friction float32) Collider3D {
	c := Collider3D{
		Kind:     Collider3DHeightField,
		Bounce:   bounce,
		Friction: friction,
	}
	if hg, ok := hf.(*HeightGrid3D); ok {
		c.HeightGrid = hg
	} else {
		c.HeightField = hf
	}
	return c
}

// RaycastCollider3D returns a collider backed by a custom swept raycast callback (such as physics3d.World.Raycast).
func RaycastCollider3D(fn func(from, to math3d.Vec3, radius float32) (hit bool, hitPos, normal math3d.Vec3), bounce, friction float32) Collider3D {
	return Collider3D{
		Kind:     Collider3DRaycast,
		Raycast:  fn,
		Bounce:   bounce,
		Friction: friction,
	}
}

// preppedCollider3D caches frame-invariant collider parameters (normalized plane normal,
// pre-validated sphere radius^2, box rotation/inverse matrices) across all particles in one Step.
type preppedCollider3D struct {
	orig    *Collider3D
	kind    Collider3DKind
	valid   bool
	pos     math3d.Vec3
	normal  math3d.Vec3
	radius  float32
	rSum    float32
	rSumSq  float32
	hx      float32
	hy      float32
	hz      float32
	rotM    math3d.Mat3
	invRotM math3d.Mat3
	hasRot  bool
}

func prepCollider3D(c *Collider3D, radius float32) preppedCollider3D {
	p := preppedCollider3D{orig: c, kind: c.Kind}
	if isBadFloat(radius) {
		return p
	}
	if radius < 0 {
		radius = 0
	}
	p.radius = radius
	switch c.Kind {
	case Collider3DPlane:
		if !c.Position.IsFinite() {
			return p
		}
		n, ok := unitVec3(c.Normal)
		if !ok {
			n = math3d.Vec3Up()
		}
		p.pos = c.Position
		p.normal = n
		p.valid = true
	case Collider3DSphere:
		if !c.Position.IsFinite() || !(c.Radius > 0) || isBadFloat(c.Radius) {
			return p
		}
		r := c.Radius + radius
		rSq := r * r
		if isBadFloat(rSq) {
			return p
		}
		p.pos = c.Position
		p.rSum = r
		p.rSumSq = rSq
		p.valid = true
	case Collider3DBox:
		if !c.Position.IsFinite() || !c.Size.IsFinite() {
			return p
		}
		hx, hy, hz := c.Size.X*0.5, c.Size.Y*0.5, c.Size.Z*0.5
		if !(hx > 0 && hy > 0 && hz > 0) {
			return p
		}
		p.pos = c.Position
		p.hx, p.hy, p.hz = hx, hy, hz
		p.rotM, p.hasRot = quatRotationMatrix(c.Rotation)
		if p.hasRot {
			p.invRotM = p.rotM.Transpose()
		}
		p.valid = true
	default:
		p.valid = true
	}
	return p
}

func (p *preppedCollider3D) resolve(prev, cur math3d.Vec3) (bool, math3d.Vec3, math3d.Vec3) {
	if !p.valid || !prev.IsFinite() || !cur.IsFinite() {
		return false, cur, math3d.Vec3{}
	}
	switch p.kind {
	case Collider3DPlane:
		n := p.normal
		dCur := (cur.X-p.pos.X)*n.X + (cur.Y-p.pos.Y)*n.Y + (cur.Z-p.pos.Z)*n.Z - p.radius
		if dCur > 0 {
			return false, cur, math3d.Vec3{}
		}
		dPrev := (prev.X-p.pos.X)*n.X + (prev.Y-p.pos.Y)*n.Y + (prev.Z-p.pos.Z)*n.Z - p.radius
		if dPrev >= 0 && dPrev > dCur {
			denom := dPrev - dCur
			t := float32(0)
			if denom > 1e-12 {
				t = clamp01(dPrev / denom)
			}
			hp := math3d.Vec3{
				X: prev.X + (cur.X-prev.X)*t,
				Y: prev.Y + (cur.Y-prev.Y)*t,
				Z: prev.Z + (cur.Z-prev.Z)*t,
			}
			corr := p.radius - ((hp.X-p.pos.X)*n.X + (hp.Y-p.pos.Y)*n.Y + (hp.Z-p.pos.Z)*n.Z)
			hp.X += n.X * corr
			hp.Y += n.Y * corr
			hp.Z += n.Z * corr
			return true, hp, n
		}
		return true, math3d.Vec3{X: cur.X - n.X*dCur, Y: cur.Y - n.Y*dCur, Z: cur.Z - n.Z*dCur}, n
	case Collider3DSphere:
		dx, dy, dz := cur.X-p.pos.X, cur.Y-p.pos.Y, cur.Z-p.pos.Z
		distSq := dx*dx + dy*dy + dz*dz
		if distSq <= p.rSumSq {
			if n, ok := unitVec3(math3d.Vec3{X: dx, Y: dy, Z: dz}); ok {
				return true, p.pos.Add(n.Scale(p.rSum)), n
			}
			if n, ok := unitVec3(prev.Sub(cur)); ok {
				return true, p.pos.Add(n.Scale(p.rSum)), n
			}
			n := math3d.Vec3Up()
			return true, p.pos.Add(n.Scale(p.rSum)), n
		}
		seg := cur.Sub(prev)
		a := seg.LenSq()
		if a > degenerateVec3LenSq {
			f := prev.Sub(p.pos)
			cc := f.LenSq() - p.rSumSq
			if cc > 0 {
				b := 2 * f.Dot(seg)
				disc := b*b - 4*a*cc
				if disc >= 0 {
					t := (-b - float32(math.Sqrt(float64(disc)))) / (2 * a)
					if t >= 0 && t <= 1 {
						hp := prev.Add(seg.Scale(t))
						n, ok := unitVec3(hp.Sub(p.pos))
						if !ok {
							n = math3d.Vec3Up()
						}
						return true, p.pos.Add(n.Scale(p.rSum)), n
					}
				}
			}
		}
		return false, cur, math3d.Vec3{}
	case Collider3DBox:
		lPrev := prev.Sub(p.pos)
		lCur := cur.Sub(p.pos)
		if p.hasRot {
			lPrev = p.invRotM.MulVec3(lPrev)
			lCur = p.invRotM.MulVec3(lCur)
		}
		hit, lHit, lNorm := resolveAABB3D(p.hx, p.hy, p.hz, lPrev, lCur, p.radius)
		if !hit {
			return false, cur, math3d.Vec3{}
		}
		if p.hasRot {
			lHit = p.rotM.MulVec3(lHit)
			lNorm = p.rotM.MulVec3(lNorm)
		}
		if u, ok := unitVec3(lNorm); ok {
			lNorm = u
		} else {
			lNorm = math3d.Vec3Up()
		}
		return true, p.pos.Add(lHit), lNorm
	default:
		return p.orig.resolve(prev, cur, p.radius)
	}
}

// resolve tests and resolves a particle moving from prev to cur with particle radius.
func (c *Collider3D) resolve(prev, cur math3d.Vec3, radius float32) (hit bool, hitPos, normal math3d.Vec3) {
	if !prev.IsFinite() || !cur.IsFinite() || isBadFloat(radius) {
		return false, cur, math3d.Vec3{}
	}
	if radius < 0 {
		radius = 0
	}
	switch c.Kind {
	case Collider3DPlane:
		return c.resolvePlane(prev, cur, radius)
	case Collider3DBox:
		return c.resolveBox(prev, cur, radius)
	case Collider3DSphere:
		return c.resolveSphere(prev, cur, radius)
	case Collider3DSDF:
		return c.resolveSDF(prev, cur, radius)
	case Collider3DHeightField:
		return c.resolveHeightField(prev, cur, radius)
	case Collider3DRaycast:
		if c.Raycast == nil {
			return false, cur, math3d.Vec3{}
		}
		h, hp, hn := c.Raycast(prev, cur, radius)
		if !h || !hp.IsFinite() {
			return false, cur, math3d.Vec3{}
		}
		un, ok := unitVec3(hn)
		if !ok {
			un = math3d.Vec3Up()
		}
		return true, hp, un
	default:
		return false, cur, math3d.Vec3{}
	}
}

func (c *Collider3D) resolvePlane(prev, cur math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
	if !c.Position.IsFinite() {
		return false, cur, math3d.Vec3{}
	}
	n, ok := unitVec3(c.Normal)
	if !ok {
		n = math3d.Vec3Up()
	}
	dPrev := prev.Sub(c.Position).Dot(n) - radius
	dCur := cur.Sub(c.Position).Dot(n) - radius
	if dCur > 0 {
		return false, cur, math3d.Vec3{}
	}
	if dPrev >= 0 && dPrev > dCur {
		denom := dPrev - dCur
		t := float32(0)
		if denom > 1e-12 {
			t = clamp01(dPrev / denom)
		}
		hp := prev.Add(cur.Sub(prev).Scale(t))
		// Snap cleanly onto the plane offset by radius to avoid float drift.
		corr := radius - hp.Sub(c.Position).Dot(n)
		hp = hp.Add(n.Scale(corr))
		return true, hp, n
	}
	// Already below or on plane: push out along normal.
	return true, cur.Add(n.Scale(-dCur)), n
}

func (c *Collider3D) resolveSphere(prev, cur math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
	if !c.Position.IsFinite() || !(c.Radius > 0) || isBadFloat(c.Radius) {
		return false, cur, math3d.Vec3{}
	}
	r := c.Radius + radius
	rSq := r * r
	if isBadFloat(rSq) {
		return false, cur, math3d.Vec3{}
	}
	delta := cur.Sub(c.Position)
	distSq := delta.LenSq()
	if distSq <= rSq {
		if n, ok := unitVec3(delta); ok {
			return true, c.Position.Add(n.Scale(r)), n
		}
		if n, ok := unitVec3(prev.Sub(cur)); ok {
			return true, c.Position.Add(n.Scale(r)), n
		}
		n := math3d.Vec3Up()
		return true, c.Position.Add(n.Scale(r)), n
	}

	// Swept segment vs sphere to avoid tunneling.
	seg := cur.Sub(prev)
	a := seg.LenSq()
	if a > degenerateVec3LenSq {
		f := prev.Sub(c.Position)
		cc := f.LenSq() - rSq
		if cc > 0 {
			b := 2 * f.Dot(seg)
			disc := b*b - 4*a*cc
			if disc >= 0 {
				t := (-b - float32(math.Sqrt(float64(disc)))) / (2 * a)
				if t >= 0 && t <= 1 {
					hp := prev.Add(seg.Scale(t))
					n, ok := unitVec3(hp.Sub(c.Position))
					if !ok {
						n = math3d.Vec3Up()
					}
					return true, c.Position.Add(n.Scale(r)), n
				}
			}
		}
	}
	return false, cur, math3d.Vec3{}
}

func (c *Collider3D) resolveBox(prev, cur math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
	if !c.Position.IsFinite() || !c.Size.IsFinite() {
		return false, cur, math3d.Vec3{}
	}
	hx, hy, hz := c.Size.X*0.5, c.Size.Y*0.5, c.Size.Z*0.5
	if !(hx > 0 && hy > 0 && hz > 0) {
		return false, cur, math3d.Vec3{}
	}

	rotM, hasRot := quatRotationMatrix(c.Rotation)
	lPrev := prev.Sub(c.Position)
	lCur := cur.Sub(c.Position)
	if hasRot {
		invM := rotM.Transpose()
		lPrev = invM.MulVec3(lPrev)
		lCur = invM.MulVec3(lCur)
	}

	hit, lHit, lNorm := resolveAABB3D(hx, hy, hz, lPrev, lCur, radius)
	if !hit {
		return false, cur, math3d.Vec3{}
	}
	if hasRot {
		lHit = rotM.MulVec3(lHit)
		lNorm = rotM.MulVec3(lNorm)
	}
	if u, ok := unitVec3(lNorm); ok {
		lNorm = u
	} else {
		lNorm = math3d.Vec3Up()
	}
	return true, c.Position.Add(lHit), lNorm
}

func resolveAABB3D(hx, hy, hz float32, prev, cur math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
	ex, ey, ez := hx+radius, hy+radius, hz+radius

	clamped := math3d.Vec3{
		X: clampRange(cur.X, -hx, hx),
		Y: clampRange(cur.Y, -hy, hy),
		Z: clampRange(cur.Z, -hz, hz),
	}
	delta := cur.Sub(clamped)
	distSq := delta.LenSq()
	insideCore := cur.X > -hx && cur.X < hx && cur.Y > -hy && cur.Y < hy && cur.Z > -hz && cur.Z < hz

	if !insideCore && distSq <= radius*radius {
		if distSq > degenerateVec3LenSq {
			n, _ := unitVec3(delta)
			return true, clamped.Add(n.Scale(radius)), n
		}
		if h, hp, hn := slabIntersect3D(ex, ey, ez, prev, cur); h {
			return true, hp, hn
		}
		return pushOutAABB3D(ex, ey, ez, cur)
	}

	if insideCore {
		if h, hp, hn := slabIntersect3D(ex, ey, ez, prev, cur); h {
			return true, hp, hn
		}
		return pushOutAABB3D(ex, ey, ez, cur)
	}

	// Swept test to prevent tunneling through thin boxes.
	if prev != cur {
		if h, hp, hn := slabIntersect3D(ex, ey, ez, prev, cur); h {
			return true, hp, hn
		}
	}
	return false, cur, math3d.Vec3{}
}

func slabIntersect3D(ex, ey, ez float32, prev, cur math3d.Vec3) (bool, math3d.Vec3, math3d.Vec3) {
	if prev.X > -ex && prev.X < ex && prev.Y > -ey && prev.Y < ey && prev.Z > -ez && prev.Z < ez {
		return false, cur, math3d.Vec3{}
	}
	d := cur.Sub(prev)
	tMin := float32(0)
	tMax := float32(1)
	var hitN math3d.Vec3

	checkAxis := func(p, dp, ext float32, axis int) bool {
		if dp == 0 {
			return p >= -ext && p <= ext
		}
		invD := 1 / dp
		t1 := (-ext - p) * invD
		t2 := (ext - p) * invD
		sign := float32(-1)
		if t1 > t2 {
			t1, t2 = t2, t1
			sign = 1
		}
		if t1 > tMin {
			tMin = t1
			switch axis {
			case 0:
				hitN = math3d.Vec3{X: sign}
			case 1:
				hitN = math3d.Vec3{Y: sign}
			default:
				hitN = math3d.Vec3{Z: sign}
			}
		}
		if t2 < tMax {
			tMax = t2
		}
		return tMin <= tMax
	}

	if !checkAxis(prev.X, d.X, ex, 0) || !checkAxis(prev.Y, d.Y, ey, 1) || !checkAxis(prev.Z, d.Z, ez, 2) {
		return false, cur, math3d.Vec3{}
	}
	if hitN == (math3d.Vec3{}) {
		switch {
		case prev.X <= -ex && d.X > 0:
			hitN = math3d.Vec3{X: -1}
		case prev.X >= ex && d.X < 0:
			hitN = math3d.Vec3{X: 1}
		case prev.Y <= -ey && d.Y > 0:
			hitN = math3d.Vec3{Y: -1}
		case prev.Y >= ey && d.Y < 0:
			hitN = math3d.Vec3{Y: 1}
		case prev.Z <= -ez && d.Z > 0:
			hitN = math3d.Vec3{Z: -1}
		case prev.Z >= ez && d.Z < 0:
			hitN = math3d.Vec3{Z: 1}
		default:
			return false, cur, math3d.Vec3{}
		}
	}
	return true, prev.Add(d.Scale(tMin)), hitN
}

func pushOutAABB3D(ex, ey, ez float32, p math3d.Vec3) (bool, math3d.Vec3, math3d.Vec3) {
	dNegX := p.X + ex
	dPosX := ex - p.X
	dNegY := p.Y + ey
	dPosY := ey - p.Y
	dNegZ := p.Z + ez
	dPosZ := ez - p.Z

	best := dNegX
	hp := math3d.Vec3{X: -ex, Y: p.Y, Z: p.Z}
	hn := math3d.Vec3{X: -1}

	if dPosX < best {
		best = dPosX
		hp = math3d.Vec3{X: ex, Y: p.Y, Z: p.Z}
		hn = math3d.Vec3{X: 1}
	}
	if dNegY < best {
		best = dNegY
		hp = math3d.Vec3{X: p.X, Y: -ey, Z: p.Z}
		hn = math3d.Vec3{Y: -1}
	}
	if dPosY < best {
		best = dPosY
		hp = math3d.Vec3{X: p.X, Y: ey, Z: p.Z}
		hn = math3d.Vec3{Y: 1}
	}
	if dNegZ < best {
		best = dNegZ
		hp = math3d.Vec3{X: p.X, Y: p.Y, Z: -ez}
		hn = math3d.Vec3{Z: -1}
	}
	if dPosZ < best {
		hp = math3d.Vec3{X: p.X, Y: p.Y, Z: ez}
		hn = math3d.Vec3{Z: 1}
	}
	return true, hp, hn
}

// resolveSDF moves prev and cur into the SDF's own space (see [Collider3D]), resolves the contact there and maps the result back to world space.
func (c *Collider3D) resolveSDF(prev, cur math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
	if !c.Position.IsFinite() || c.Scale < 0 || isBadFloat(c.Scale) {
		return false, cur, math3d.Vec3{}
	}
	scale := c.Scale
	if scale == 0 {
		scale = 1
	}
	rotM, hasRot := quatRotationMatrix(c.Rotation)
	if !hasRot && scale == 1 && c.Position == (math3d.Vec3{}) {
		return c.resolveSDFLocal(prev, cur, radius)
	}
	invScale := 1 / scale
	toLocal := func(p math3d.Vec3) math3d.Vec3 {
		rel := p.Sub(c.Position)
		if hasRot {
			rel = rotM.Transpose().MulVec3(rel)
		}
		return rel.Scale(invScale)
	}
	hit, lHit, lNorm := c.resolveSDFLocal(toLocal(prev), toLocal(cur), radius*invScale)
	if !hit {
		return false, cur, math3d.Vec3{}
	}
	wHit := lHit.Scale(scale)
	if hasRot {
		wHit = rotM.MulVec3(wHit)
		lNorm = rotM.MulVec3(lNorm)
	}
	wHit = c.Position.Add(wHit)
	n, ok := unitVec3(lNorm)
	if !ok {
		n = math3d.Vec3Up()
	}
	if !wHit.IsFinite() {
		return false, cur, math3d.Vec3{}
	}
	return true, wHit, n
}

// resolveSDFLocal resolves a contact against the SDF grid or function with prev, cur and radius already in the SDF's own space.
func (c *Collider3D) resolveSDFLocal(prev, cur math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
	if c.SDFFunc != nil {
		dCur := c.SDFFunc(cur)
		if isBadFloat(dCur) {
			return false, cur, math3d.Vec3{}
		}
		if dCur <= radius {
			// Refine contact via bisection when prev was outside.
			hp := cur
			dPrev := c.SDFFunc(prev)
			if !isBadFloat(dPrev) && dPrev > radius {
				lo, hi := float32(0), float32(1)
				seg := cur.Sub(prev)
				for range 6 {
					mid := 0.5 * (lo + hi)
					dm := c.SDFFunc(prev.Add(seg.Scale(mid)))
					if isBadFloat(dm) {
						break
					}
					if dm > radius {
						lo = mid
					} else {
						hi = mid
					}
				}
				hp = prev.Add(seg.Scale(lo))
			}
			n := sdfFuncNormal(c.SDFFunc, hp)
			dh := c.SDFFunc(hp)
			if !isBadFloat(dh) && dh < radius {
				hp = hp.Add(n.Scale(radius - dh))
			}
			return true, hp, n
		}
		return false, cur, math3d.Vec3{}
	}

	if c.SDF != nil && c.SDF.valid() {
		dCur, ok := c.SDF.Sample(cur)
		if !ok || isBadFloat(dCur) || dCur > radius {
			return false, cur, math3d.Vec3{}
		}
		hp := cur
		if dPrev, okP := c.SDF.Sample(prev); okP && !isBadFloat(dPrev) && dPrev > radius {
			lo, hi := float32(0), float32(1)
			seg := cur.Sub(prev)
			for range 6 {
				mid := 0.5 * (lo + hi)
				dm, okM := c.SDF.Sample(prev.Add(seg.Scale(mid)))
				if !okM || isBadFloat(dm) {
					break
				}
				if dm > radius {
					lo = mid
				} else {
					hi = mid
				}
			}
			hp = prev.Add(seg.Scale(lo))
		}
		n := c.SDF.Normal(hp)
		if dh, okH := c.SDF.Sample(hp); okH && !isBadFloat(dh) && dh < radius {
			hp = hp.Add(n.Scale(radius - dh))
		}
		return true, hp, n
	}

	return false, cur, math3d.Vec3{}
}

func sdfFuncNormal(fn func(math3d.Vec3) float32, p math3d.Vec3) math3d.Vec3 {
	const eps = float32(1e-3)
	dx := fn(math3d.Vec3{X: p.X + eps, Y: p.Y, Z: p.Z}) - fn(math3d.Vec3{X: p.X - eps, Y: p.Y, Z: p.Z})
	dy := fn(math3d.Vec3{X: p.X, Y: p.Y + eps, Z: p.Z}) - fn(math3d.Vec3{X: p.X, Y: p.Y - eps, Z: p.Z})
	dz := fn(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z + eps}) - fn(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z - eps})
	if n, ok := unitVec3(math3d.Vec3{X: dx, Y: dy, Z: dz}); ok {
		return n
	}
	return math3d.Vec3Up()
}

func (c *Collider3D) resolveHeightField(prev, cur math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
	hf := c.HeightField
	if hf == nil && c.HeightGrid != nil {
		hf = c.HeightGrid
	}
	if hf == nil {
		return false, cur, math3d.Vec3{}
	}
	hCur, ok := hf.HeightAt(cur.X, cur.Z)
	if !ok || isBadFloat(hCur) {
		return false, cur, math3d.Vec3{}
	}
	if cur.Y-radius > hCur {
		return false, cur, math3d.Vec3{}
	}
	hp := math3d.Vec3{X: cur.X, Y: hCur + radius, Z: cur.Z}
	if hPrev, okP := hf.HeightAt(prev.X, prev.Z); okP && !isBadFloat(hPrev) && prev.Y-radius > hPrev {
		lo, hi := float32(0), float32(1)
		seg := cur.Sub(prev)
		for range 6 {
			mid := 0.5 * (lo + hi)
			mp := prev.Add(seg.Scale(mid))
			hm, okM := hf.HeightAt(mp.X, mp.Z)
			if !okM || isBadFloat(hm) {
				break
			}
			if mp.Y-radius > hm {
				lo = mid
			} else {
				hi = mid
			}
		}
		hp = prev.Add(seg.Scale(lo))
		if hh, okH := hf.HeightAt(hp.X, hp.Z); okH && !isBadFloat(hh) && hp.Y < hh+radius {
			hp.Y = hh + radius
		}
	}
	n, okN := unitVec3(hf.NormalAt(hp.X, hp.Z))
	if !okN {
		n = math3d.Vec3Up()
	}
	return true, hp, n
}

// Attractor3DKind selects the influence volume and force field of an [Attractor3D].
type Attractor3DKind uint8

const (
	// Attractor3DSphere attracts particles within Radius of Position ("sphere").
	Attractor3DSphere Attractor3DKind = iota
	// Attractor3DBox attracts particles inside an oriented box of full extents Size centered at Position ("box").
	Attractor3DBox
	// Attractor3DVectorField accelerates particles using a 3D vector field grid or callback ("vectorField").
	Attractor3DVectorField
)

// String returns the canonical string name of the 3D attractor kind.
func (k Attractor3DKind) String() string {
	switch k {
	case Attractor3DBox:
		return "box"
	case Attractor3DVectorField:
		return "vectorField"
	default:
		return "sphere"
	}
}

// VectorField3D is a serializable regular 3D vector grid sampled trilinearly over [Min, Max].
// Vectors are laid out in X-major order: index = (z*SizeY + y)*SizeX + x.
type VectorField3D struct {
	Min   math3d.Vec3
	Max   math3d.Vec3
	SizeX int
	SizeY int
	SizeZ int
	// File, when set, is the slash-separated path from the project root of a binary file holding Vectors in Encoding (see [VectorField3D.UnmarshalBinary]); the YAML then names the file instead of listing the vectors, and [LoadFieldFiles3D] fills Vectors from it.
	File string
	// Encoding is the number format of File's samples.
	Encoding FieldEncoding3D
	Vectors  []math3d.Vec3
}

func (f *VectorField3D) clone() *VectorField3D {
	if f == nil {
		return nil
	}
	out := *f
	if len(f.Vectors) > 0 {
		out.Vectors = append([]math3d.Vec3(nil), f.Vectors...)
	}
	return &out
}

func (f *VectorField3D) valid() bool {
	if f == nil || f.SizeX < 2 || f.SizeY < 2 || f.SizeZ < 2 {
		return false
	}
	if !f.Min.IsFinite() || !f.Max.IsFinite() {
		return false
	}
	if !(f.Max.X > f.Min.X) || !(f.Max.Y > f.Min.Y) || !(f.Max.Z > f.Min.Z) {
		return false
	}
	maxN := len(f.Vectors)
	return f.SizeX <= maxN/f.SizeY && f.SizeX*f.SizeY <= maxN/f.SizeZ
}

func (f *VectorField3D) at(x, y, z int) math3d.Vec3 {
	v := f.Vectors[(z*f.SizeY+y)*f.SizeX+x]
	if !v.IsFinite() {
		return math3d.Vec3{}
	}
	return v
}

// Sample trilinearly interpolates the vector field at p.
func (f *VectorField3D) Sample(p math3d.Vec3) (math3d.Vec3, bool) {
	if !f.valid() || !p.IsFinite() {
		return math3d.Vec3{}, false
	}
	if p.X < f.Min.X || p.X > f.Max.X || p.Y < f.Min.Y || p.Y > f.Max.Y || p.Z < f.Min.Z || p.Z > f.Max.Z {
		return math3d.Vec3{}, false
	}
	ux := clamp01((p.X-f.Min.X)/(f.Max.X-f.Min.X)) * float32(f.SizeX-1)
	uy := clamp01((p.Y-f.Min.Y)/(f.Max.Y-f.Min.Y)) * float32(f.SizeY-1)
	uz := clamp01((p.Z-f.Min.Z)/(f.Max.Z-f.Min.Z)) * float32(f.SizeZ-1)

	x0 := min(int(ux), f.SizeX-2)
	y0 := min(int(uy), f.SizeY-2)
	z0 := min(int(uz), f.SizeZ-2)
	tx := ux - float32(x0)
	ty := uy - float32(y0)
	tz := uz - float32(z0)

	lerp3 := func(a, b math3d.Vec3, t float32) math3d.Vec3 {
		return math3d.Vec3{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t, Z: a.Z + (b.Z-a.Z)*t}
	}
	c00 := lerp3(f.at(x0, y0, z0), f.at(x0+1, y0, z0), tx)
	c10 := lerp3(f.at(x0, y0+1, z0), f.at(x0+1, y0+1, z0), tx)
	c01 := lerp3(f.at(x0, y0, z0+1), f.at(x0+1, y0, z0+1), tx)
	c11 := lerp3(f.at(x0, y0+1, z0+1), f.at(x0+1, y0+1, z0+1), tx)
	c0 := lerp3(c00, c10, ty)
	c1 := lerp3(c01, c11, ty)
	return lerp3(c0, c1, tz), true
}

// Attractor3D applies an attraction, repulsion, or vector-field acceleration to 3D particles inside its volume.
type Attractor3D struct {
	Kind           Attractor3DKind
	Position       math3d.Vec3
	Rotation       math3d.Quat
	Radius         float32
	Size           math3d.Vec3
	Strength       float32
	Attenuation    float32
	Directionality float32
	Direction      math3d.Vec3
	// Tightness, in [0, 1], makes an Attractor3DVectorField set velocity instead of adding acceleration: each particle inside the field closes this fraction of the gap between its velocity and the field velocity (the sample times Strength, in world units per second) every 1/60 s, so 1 locks particles to the field in one step and 0 keeps the acceleration behavior. Other kinds ignore it.
	Tightness   float32
	VectorField *VectorField3D
	// VectorFieldFn is an optional runtime vector field callback for Attractor3DVectorField, called with the sample position in the field's unrotated frame; its result is rotated by Rotation like a grid sample. Not serialized. Step may call it from several goroutines at once on an emitter with many live particles, so it must be safe for concurrent use.
	VectorFieldFn func(p math3d.Vec3) math3d.Vec3
}

func (a Attractor3D) clone() Attractor3D {
	out := a
	out.VectorField = a.VectorField.clone()
	return out
}

// SphereAttractor3D returns a spherical attractor centered at pos with influence radius, strength, and falloff attenuation.
func SphereAttractor3D(pos math3d.Vec3, radius, strength, attenuation float32) Attractor3D {
	return Attractor3D{
		Kind:        Attractor3DSphere,
		Position:    pos,
		Radius:      radius,
		Strength:    strength,
		Attenuation: attenuation,
	}
}

// BoxAttractor3D returns a box attractor centered at pos with full extents size, strength, and falloff attenuation.
func BoxAttractor3D(pos, size math3d.Vec3, strength, attenuation float32) Attractor3D {
	return Attractor3D{
		Kind:        Attractor3DBox,
		Position:    pos,
		Size:        size,
		Strength:    strength,
		Attenuation: attenuation,
	}
}

// VectorFieldAttractor3D returns a vector-field attractor backed by field.
func VectorFieldAttractor3D(pos, size math3d.Vec3, field *VectorField3D, strength float32) Attractor3D {
	return Attractor3D{
		Kind:        Attractor3DVectorField,
		Position:    pos,
		Size:        size,
		VectorField: field,
		Strength:    strength,
	}
}

// preppedAttractor3D caches frame-invariant attractor state across all particles in one Step.
type preppedAttractor3D struct {
	orig       *Attractor3D
	kind       Attractor3DKind
	active     bool
	pos        math3d.Vec3
	strength   float32
	attExp     float32
	dirWeight  float32
	oneMinusDW float32
	dirAxis    math3d.Vec3
	rotM       math3d.Mat3
	invRotM    math3d.Mat3
	hasRot     bool
	radiusSq   float32
	invRadius  float32
	hx, hy, hz float32
	invHX      float32
	invHY      float32
	invHZ      float32
}

func prepAttractor3D(a *Attractor3D) preppedAttractor3D {
	p := preppedAttractor3D{orig: a, kind: a.Kind}
	if a.Strength == 0 || isBadFloat(a.Strength) || !a.Position.IsFinite() {
		return p
	}
	attExp := a.Attenuation
	if isBadFloat(attExp) || attExp < 0 {
		attExp = 0
	}
	dirWeight := clamp01(a.Directionality)
	if isBadFloat(a.Directionality) {
		dirWeight = 0
	}
	rotM, hasRot := quatRotationMatrix(a.Rotation)
	dirAxis, okDir := unitVec3(a.Direction)
	if !okDir {
		dirAxis = math3d.Vec3Forward()
	}
	if hasRot {
		dirAxis = rotM.MulVec3(dirAxis)
	}
	p.pos = a.Position
	p.strength = a.Strength
	p.attExp = attExp
	p.dirWeight = dirWeight
	p.oneMinusDW = 1 - dirWeight
	p.dirAxis = dirAxis
	p.rotM = rotM
	p.hasRot = hasRot
	if hasRot {
		p.invRotM = rotM.Transpose()
	}

	switch a.Kind {
	case Attractor3DSphere:
		if !(a.Radius > 0) || isBadFloat(a.Radius) {
			return p
		}
		p.radiusSq = a.Radius * a.Radius
		p.invRadius = 1 / a.Radius
		p.active = true
	case Attractor3DBox:
		if !a.Size.IsFinite() {
			return p
		}
		hx, hy, hz := a.Size.X*0.5, a.Size.Y*0.5, a.Size.Z*0.5
		if !(hx > 0 && hy > 0 && hz > 0) {
			return p
		}
		p.hx, p.hy, p.hz = hx, hy, hz
		p.invHX, p.invHY, p.invHZ = 1/hx, 1/hy, 1/hz
		p.active = true
	case Attractor3DVectorField:
		if !a.tight() {
			p.active = true
		}
	}
	return p
}

func (p *preppedAttractor3D) accel(worldPos math3d.Vec3) math3d.Vec3 {
	if !p.active || !worldPos.IsFinite() {
		return math3d.Vec3{}
	}
	switch p.kind {
	case Attractor3DSphere:
		dx := p.pos.X - worldPos.X
		dy := p.pos.Y - worldPos.Y
		dz := p.pos.Z - worldPos.Z
		distSq := dx*dx + dy*dy + dz*dz
		if distSq >= p.radiusSq {
			return math3d.Vec3{}
		}
		dist := float32(math.Sqrt(float64(distSq)))
		var rx, ry, rz float32
		if dist > 1e-6 {
			invD := 1 / dist
			rx, ry, rz = dx*invD, dy*invD, dz*invD
		}
		s := p.strength * attractorFalloff(dist*p.invRadius, p.attExp)
		if p.dirWeight == 0 {
			return math3d.Vec3{X: rx * s, Y: ry * s, Z: rz * s}
		}
		return math3d.Vec3{
			X: (rx*p.oneMinusDW + p.dirAxis.X*p.dirWeight) * s,
			Y: (ry*p.oneMinusDW + p.dirAxis.Y*p.dirWeight) * s,
			Z: (rz*p.oneMinusDW + p.dirAxis.Z*p.dirWeight) * s,
		}
	case Attractor3DBox:
		rel := worldPos.Sub(p.pos)
		local := rel
		if p.hasRot {
			local = p.invRotM.MulVec3(rel)
		}
		ax := float32(math.Abs(float64(local.X)))
		ay := float32(math.Abs(float64(local.Y)))
		az := float32(math.Abs(float64(local.Z)))
		if ax > p.hx || ay > p.hy || az > p.hz {
			return math3d.Vec3{}
		}
		normDist := max(ax*p.invHX, max(ay*p.invHY, az*p.invHZ))
		var rDir math3d.Vec3
		if u, ok := unitVec3(math3d.Vec3{X: -rel.X, Y: -rel.Y, Z: -rel.Z}); ok {
			rDir = u
		}
		s := p.strength * attractorFalloff(normDist, p.attExp)
		if p.dirWeight == 0 {
			return math3d.Vec3{X: rDir.X * s, Y: rDir.Y * s, Z: rDir.Z * s}
		}
		return math3d.Vec3{
			X: (rDir.X*p.oneMinusDW + p.dirAxis.X*p.dirWeight) * s,
			Y: (rDir.Y*p.oneMinusDW + p.dirAxis.Y*p.dirWeight) * s,
			Z: (rDir.Z*p.oneMinusDW + p.dirAxis.Z*p.dirWeight) * s,
		}
	case Attractor3DVectorField:
		fv, att, ok := p.orig.sampleField(worldPos, p.rotM, p.hasRot, p.attExp)
		if !ok {
			return math3d.Vec3{}
		}
		return fv.Scale(p.strength * att)
	default:
		return math3d.Vec3{}
	}
}

func (a *Attractor3D) accel(worldPos math3d.Vec3) math3d.Vec3 {
	if a.Strength == 0 || isBadFloat(a.Strength) || !worldPos.IsFinite() || !a.Position.IsFinite() {
		return math3d.Vec3{}
	}
	attExp := a.Attenuation
	if isBadFloat(attExp) || attExp < 0 {
		attExp = 0
	}
	dirWeight := clamp01(a.Directionality)
	if isBadFloat(a.Directionality) {
		dirWeight = 0
	}
	rotM, hasRot := quatRotationMatrix(a.Rotation)
	dirAxis, okDir := unitVec3(a.Direction)
	if !okDir {
		dirAxis = math3d.Vec3Forward() // -Z default, matching Godot GPUParticlesAttractor3D
	}
	if hasRot {
		dirAxis = rotM.MulVec3(dirAxis)
	}

	attFactor := func(normDist float32) float32 { return attractorFalloff(normDist, attExp) }

	switch a.Kind {
	case Attractor3DSphere:
		if !(a.Radius > 0) || isBadFloat(a.Radius) {
			return math3d.Vec3{}
		}
		delta := a.Position.Sub(worldPos)
		distSq := delta.LenSq()
		if distSq >= a.Radius*a.Radius {
			return math3d.Vec3{}
		}
		dist := float32(math.Sqrt(float64(distSq)))
		var rDir math3d.Vec3
		if dist > 1e-6 {
			rDir = delta.Scale(1 / dist)
		}
		s := a.Strength * attFactor(dist/a.Radius)
		fDir := rDir.Scale(1 - dirWeight).Add(dirAxis.Scale(dirWeight))
		return fDir.Scale(s)

	case Attractor3DBox:
		if !a.Size.IsFinite() {
			return math3d.Vec3{}
		}
		hx, hy, hz := a.Size.X*0.5, a.Size.Y*0.5, a.Size.Z*0.5
		if !(hx > 0 && hy > 0 && hz > 0) {
			return math3d.Vec3{}
		}
		rel := worldPos.Sub(a.Position)
		local := rel
		if hasRot {
			local = rotM.Transpose().MulVec3(rel)
		}
		ax := float32(math.Abs(float64(local.X)))
		ay := float32(math.Abs(float64(local.Y)))
		az := float32(math.Abs(float64(local.Z)))
		if ax > hx || ay > hy || az > hz {
			return math3d.Vec3{}
		}
		normDist := max(ax/hx, max(ay/hy, az/hz))
		var rDir math3d.Vec3
		if u, ok := unitVec3(rel.Scale(-1)); ok {
			rDir = u
		}
		s := a.Strength * attFactor(normDist)
		fDir := rDir.Scale(1 - dirWeight).Add(dirAxis.Scale(dirWeight))
		return fDir.Scale(s)

	case Attractor3DVectorField:
		if a.tight() {
			// A tight field sets velocity in Emitter3D.Step through fieldVelocity instead of accelerating.
			return math3d.Vec3{}
		}
		fv, att, ok := a.sampleField(worldPos, rotM, hasRot, attExp)
		if !ok {
			return math3d.Vec3{}
		}
		return fv.Scale(a.Strength * att)

	default:
		return math3d.Vec3{}
	}
}

// attractorFalloff returns the attenuation weight at normDist (0 at the center, 1 at the boundary) for falloff exponent attExp; 0 means no falloff.
func attractorFalloff(normDist, attExp float32) float32 {
	rem := clamp01(1 - normDist)
	if attExp == 0 {
		return 1
	}
	if attExp == 1 {
		return rem
	}
	return float32(math.Pow(float64(rem), float64(attExp)))
}

// tight reports whether a is a vector-field attractor that blends velocity toward the field instead of accelerating.
func (a *Attractor3D) tight() bool {
	return a.Kind == Attractor3DVectorField && a.Tightness > 0 && !isBadFloat(a.Tightness)
}

// tightBlend returns the fraction of the gap to the field velocity that a tight attractor closes over dtSec: 1-(1-Tightness)^(dtSec*60), so the result does not depend on the step size and Tightness 1 always gives 1.
func (a *Attractor3D) tightBlend(dtSec float32) float32 {
	if !a.tight() || a.Strength == 0 || isBadFloat(a.Strength) || !(dtSec > 0) {
		return 0
	}
	t := clamp01(a.Tightness)
	if t >= 1 {
		return 1
	}
	return clamp01(1 - float32(math.Pow(float64(1-t), float64(dtSec)*60)))
}

// fieldVelocity returns the world-space velocity a tight vector-field attractor pulls a particle at worldPos toward, and the weight of that pull (the attenuation toward the field's sized bounds). ok is false outside the field.
func (a *Attractor3D) fieldVelocity(worldPos math3d.Vec3) (target math3d.Vec3, weight float32, ok bool) {
	if !worldPos.IsFinite() || !a.Position.IsFinite() {
		return math3d.Vec3{}, 0, false
	}
	attExp := a.Attenuation
	if isBadFloat(attExp) || attExp < 0 {
		attExp = 0
	}
	rotM, hasRot := quatRotationMatrix(a.Rotation)
	fv, att, ok := a.sampleField(worldPos, rotM, hasRot, attExp)
	if !ok {
		return math3d.Vec3{}, 0, false
	}
	target = fv.Scale(a.Strength)
	if !target.IsFinite() {
		return math3d.Vec3{}, 0, false
	}
	return target, att, true
}

// sampleField samples a vector-field attractor at worldPos and returns the world-space field vector and the attenuation weight.
// The sample position is always moved into the attractor's frame, Position + Rotation⁻¹·(worldPos - Position), so a rotated field reads the cell that lies under worldPos; the sampled vector is then rotated back into world space. A positive Size only adds oriented bounds centered at Position and the Attenuation falloff toward them.
func (a *Attractor3D) sampleField(worldPos math3d.Vec3, rotM math3d.Mat3, hasRot bool, attExp float32) (math3d.Vec3, float32, bool) {
	if a.VectorFieldFn == nil && a.VectorField == nil {
		return math3d.Vec3{}, 0, false
	}
	local := worldPos
	rel := worldPos.Sub(a.Position)
	if hasRot {
		rel = rotM.Transpose().MulVec3(rel)
		local = rel.Add(a.Position)
	}
	att := float32(1)
	if a.Size.IsFinite() && a.Size.X > 0 && a.Size.Y > 0 && a.Size.Z > 0 {
		hx, hy, hz := a.Size.X*0.5, a.Size.Y*0.5, a.Size.Z*0.5
		ax := float32(math.Abs(float64(rel.X)))
		ay := float32(math.Abs(float64(rel.Y)))
		az := float32(math.Abs(float64(rel.Z)))
		if ax > hx || ay > hy || az > hz {
			return math3d.Vec3{}, 0, false
		}
		att = attractorFalloff(max(ax/hx, max(ay/hy, az/hz)), attExp)
	}
	var fv math3d.Vec3
	if a.VectorFieldFn != nil {
		fv = a.VectorFieldFn(local)
		if !fv.IsFinite() {
			return math3d.Vec3{}, 0, false
		}
	} else {
		v, ok := a.VectorField.Sample(local)
		if !ok {
			return math3d.Vec3{}, 0, false
		}
		fv = v
	}
	if hasRot {
		fv = rotM.MulVec3(fv)
	}
	return fv, att, true
}

// VelocityOverLifetime3D adds a per-axis velocity offset evaluated over normalized particle lifetime [0, 1].
type VelocityOverLifetime3D struct {
	// X is the X velocity offset in world units per second over normalized age [0, 1].
	X FloatCurve
	// Y is the Y velocity offset in world units per second over normalized age [0, 1].
	Y FloatCurve
	// Z is the Z velocity offset in world units per second over normalized age [0, 1].
	Z FloatCurve
	// Space selects whether the velocity offset is in world coordinates (SpaceWorld, default) or emitter-local coordinates (SpaceLocal).
	Space SimulationSpace
}

func (v VelocityOverLifetime3D) active() bool {
	return len(v.X) > 0 || len(v.Y) > 0 || len(v.Z) > 0
}

func (v VelocityOverLifetime3D) clone() VelocityOverLifetime3D {
	out := v
	if len(v.X) > 0 {
		out.X = append(FloatCurve(nil), v.X...)
	}
	if len(v.Y) > 0 {
		out.Y = append(FloatCurve(nil), v.Y...)
	}
	if len(v.Z) > 0 {
		out.Z = append(FloatCurve(nil), v.Z...)
	}
	return out
}

// Turbulence3D applies deterministic seeded 3D curl-of-value-noise turbulence to live particles.
type Turbulence3D struct {
	// Strength scales the turbulence acceleration in world units per second squared; <= 0 disables turbulence.
	Strength float32
	// Scale controls spatial frequency in inverse world units; <= 0 defaults to 1.
	Scale float32
	// Speed shifts the noise field over elapsed time; 0 produces a static deterministic field.
	Speed float32
	// Seed mixes into Emitter3D.Seed for deterministic field variation.
	Seed uint64
	// Octaves is the number of fractal noise octaves summed (1..8; 0 or 1 uses a single octave).
	Octaves int
	// OctaveScale multiplies the spatial frequency of each successive octave; <= 0 defaults to 2.
	OctaveScale float32
	// OctaveMultiplier multiplies the amplitude of each successive octave; <= 0 defaults to 0.5.
	OctaveMultiplier float32
	// Scroll drifts the noise field in world units per second along (X, Y, Z), replacing the fixed phase direction when non-zero.
	Scroll math3d.Vec3
}

func (t Turbulence3D) active() bool {
	return t.Strength > 0 && !isBadFloat(t.Strength) && !isBadFloat(t.Scale) && !isBadFloat(t.Speed) &&
		!isBadFloat(t.OctaveScale) && !isBadFloat(t.OctaveMultiplier) && t.Scroll.IsFinite()
}

func (t Turbulence3D) accel(p math3d.Vec3, elapsed float32, emitterSeed uint64) math3d.Vec3 {
	if !t.active() || !p.IsFinite() || isBadFloat(elapsed) {
		return math3d.Vec3{}
	}
	scale := t.Scale
	if !(scale > 0) {
		scale = 1
	}
	octaves := t.Octaves
	if octaves <= 1 {
		octaves = 1
	} else if octaves > 8 {
		octaves = 8
	}
	hasScroll := t.Scroll != (math3d.Vec3{})
	seed := emitterSeed ^ t.Seed ^ 0x9e3779b97f4a7c15

	if octaves == 1 && !hasScroll {
		phase := elapsed * t.Speed
		x := p.X*scale + phase
		y := p.Y*scale + phase*0.73
		z := p.Z*scale - phase*0.59
		if isBadFloat(x) || isBadFloat(y) || isBadFloat(z) {
			return math3d.Vec3{}
		}
		return curlValueNoise3D(x, y, z, seed).Scale(t.Strength)
	}

	var x, y, z float32
	if hasScroll {
		x = (p.X + t.Scroll.X*elapsed) * scale
		y = (p.Y + t.Scroll.Y*elapsed) * scale
		z = (p.Z + t.Scroll.Z*elapsed) * scale
	} else {
		phase := elapsed * t.Speed
		x = p.X*scale + phase
		y = p.Y*scale + phase*0.73
		z = p.Z*scale - phase*0.59
	}
	if isBadFloat(x) || isBadFloat(y) || isBadFloat(z) {
		return math3d.Vec3{}
	}
	octScale := t.OctaveScale
	if !(octScale > 0) {
		octScale = 2
	}
	octMult := t.OctaveMultiplier
	if !(octMult > 0) {
		octMult = 0.5
	}
	var sum math3d.Vec3
	freq := float32(1)
	amp := float32(1)
	for o := range octaves {
		octSeed := seed
		if o > 0 {
			octSeed = seed ^ (uint64(o) * 0x9e3779b97f4a7c15)
		}
		sum = sum.Add(curlValueNoise3D(x*freq, y*freq, z*freq, octSeed).Scale(amp))
		freq *= octScale
		amp *= octMult
	}
	return sum.Scale(t.Strength)
}

type preppedTurbulence3D struct {
	active     bool
	singleOct  bool
	hasScroll  bool
	strength   float32
	scale      float32
	octaves    int
	octScale   float32
	octMult    float32
	phaseX     float32
	phaseY     float32
	phaseZ     float32
	scrollOffX float32
	scrollOffY float32
	scrollOffZ float32
	seed       uint64
}

func prepTurbulence3D(t Turbulence3D, elapsed float32, emitterSeed uint64) preppedTurbulence3D {
	if !t.active() || isBadFloat(elapsed) {
		return preppedTurbulence3D{}
	}
	scale := t.Scale
	if !(scale > 0) {
		scale = 1
	}
	octaves := t.Octaves
	if octaves <= 1 {
		octaves = 1
	} else if octaves > 8 {
		octaves = 8
	}
	hasScroll := t.Scroll != (math3d.Vec3{})
	octScale := t.OctaveScale
	if !(octScale > 0) {
		octScale = 2
	}
	octMult := t.OctaveMultiplier
	if !(octMult > 0) {
		octMult = 0.5
	}
	phase := elapsed * t.Speed
	return preppedTurbulence3D{
		active:     true,
		singleOct:  octaves == 1 && !hasScroll,
		hasScroll:  hasScroll,
		strength:   t.Strength,
		scale:      scale,
		octaves:    octaves,
		octScale:   octScale,
		octMult:    octMult,
		phaseX:     phase,
		phaseY:     phase * 0.73,
		phaseZ:     -phase * 0.59,
		scrollOffX: t.Scroll.X * elapsed,
		scrollOffY: t.Scroll.Y * elapsed,
		scrollOffZ: t.Scroll.Z * elapsed,
		seed:       emitterSeed ^ t.Seed ^ 0x9e3779b97f4a7c15,
	}
}

func (pt *preppedTurbulence3D) accel(p math3d.Vec3) math3d.Vec3 {
	if !pt.active || !p.IsFinite() {
		return math3d.Vec3{}
	}
	if pt.singleOct {
		x := p.X*pt.scale + pt.phaseX
		y := p.Y*pt.scale + pt.phaseY
		z := p.Z*pt.scale + pt.phaseZ
		if isBadFloat(x) || isBadFloat(y) || isBadFloat(z) {
			return math3d.Vec3{}
		}
		c := curlValueNoise3D(x, y, z, pt.seed)
		return math3d.Vec3{X: c.X * pt.strength, Y: c.Y * pt.strength, Z: c.Z * pt.strength}
	}
	var x, y, z float32
	if pt.hasScroll {
		x = (p.X + pt.scrollOffX) * pt.scale
		y = (p.Y + pt.scrollOffY) * pt.scale
		z = (p.Z + pt.scrollOffZ) * pt.scale
	} else {
		x = p.X*pt.scale + pt.phaseX
		y = p.Y*pt.scale + pt.phaseY
		z = p.Z*pt.scale + pt.phaseZ
	}
	if isBadFloat(x) || isBadFloat(y) || isBadFloat(z) {
		return math3d.Vec3{}
	}
	var sum math3d.Vec3
	freq := float32(1)
	amp := float32(1)
	for o := range pt.octaves {
		octSeed := pt.seed
		if o > 0 {
			octSeed = pt.seed ^ (uint64(o) * 0x9e3779b97f4a7c15)
		}
		c := curlValueNoise3D(x*freq, y*freq, z*freq, octSeed)
		sum.X += c.X * amp
		sum.Y += c.Y * amp
		sum.Z += c.Z * amp
		freq *= pt.octScale
		amp *= pt.octMult
	}
	return math3d.Vec3{X: sum.X * pt.strength, Y: sum.Y * pt.strength, Z: sum.Z * pt.strength}
}

// curlValueNoise3D computes a divergence-free 3D curl vector field from three seeded quintic value-noise potentials.
// Each potential evaluates only the two exact analytical gradient components needed by the curl.
func curlValueNoise3D(x, y, z float32, seed uint64) math3d.Vec3 {
	dXdy, dXdz := valueNoise3DGradYZ(x, y, z, seed)
	dYdx, dYdz := valueNoise3DGradXZ(x+31.416, y-47.853, z+12.793, seed^0xbf58476d1ce4e5b9)
	dZdx, dZdy := valueNoise3DGradXY(x-23.191, y+19.627, z-37.319, seed^0x94d049bb133111eb)
	return math3d.Vec3{
		X: dZdy - dYdz,
		Y: dXdz - dZdx,
		Z: dYdx - dXdy,
	}
}

func valueNoise3DGradYZ(x, y, z float32, seed uint64) (gy, gz float32) {
	ix, fx := noiseFloor(x)
	iy, fy := noiseFloor(y)
	iz, fz := noiseFloor(z)

	u := fx * fx * fx * (fx*(fx*6-15) + 10)
	v := fy * fy * fy * (fy*(fy*6-15) + 10)
	w := fz * fz * fz * (fz*(fz*6-15) + 10)
	dv := 30 * fy * fy * (fy - 1) * (fy - 1)
	dw := 30 * fz * fz * (fz - 1) * (fz - 1)

	a := hashLattice3D(ix, iy, iz, seed)
	b := hashLattice3D(ix+1, iy, iz, seed)
	c := hashLattice3D(ix, iy+1, iz, seed)
	d := hashLattice3D(ix+1, iy+1, iz, seed)
	e := hashLattice3D(ix, iy, iz+1, seed)
	f := hashLattice3D(ix+1, iy, iz+1, seed)
	g := hashLattice3D(ix, iy+1, iz+1, seed)
	h := hashLattice3D(ix+1, iy+1, iz+1, seed)

	k2 := c - a
	k3 := e - a
	k4 := a - b - c + d
	k5 := a - c - e + g
	k6 := a - b - e + f
	k7 := -a + b + c - d + e - f - g + h

	gy = dv * (k2 + k5*w + k4*u + k7*w*u)
	gz = dw * (k3 + k6*u + k5*v + k7*u*v)
	return gy, gz
}

func valueNoise3DGradXZ(x, y, z float32, seed uint64) (gx, gz float32) {
	ix, fx := noiseFloor(x)
	iy, fy := noiseFloor(y)
	iz, fz := noiseFloor(z)

	u := fx * fx * fx * (fx*(fx*6-15) + 10)
	v := fy * fy * fy * (fy*(fy*6-15) + 10)
	w := fz * fz * fz * (fz*(fz*6-15) + 10)
	du := 30 * fx * fx * (fx - 1) * (fx - 1)
	dw := 30 * fz * fz * (fz - 1) * (fz - 1)

	a := hashLattice3D(ix, iy, iz, seed)
	b := hashLattice3D(ix+1, iy, iz, seed)
	c := hashLattice3D(ix, iy+1, iz, seed)
	d := hashLattice3D(ix+1, iy+1, iz, seed)
	e := hashLattice3D(ix, iy, iz+1, seed)
	f := hashLattice3D(ix+1, iy, iz+1, seed)
	g := hashLattice3D(ix, iy+1, iz+1, seed)
	h := hashLattice3D(ix+1, iy+1, iz+1, seed)

	k1 := b - a
	k3 := e - a
	k4 := a - b - c + d
	k5 := a - c - e + g
	k6 := a - b - e + f
	k7 := -a + b + c - d + e - f - g + h

	gx = du * (k1 + k4*v + k6*w + k7*v*w)
	gz = dw * (k3 + k6*u + k5*v + k7*u*v)
	return gx, gz
}

func valueNoise3DGradXY(x, y, z float32, seed uint64) (gx, gy float32) {
	ix, fx := noiseFloor(x)
	iy, fy := noiseFloor(y)
	iz, fz := noiseFloor(z)

	u := fx * fx * fx * (fx*(fx*6-15) + 10)
	v := fy * fy * fy * (fy*(fy*6-15) + 10)
	w := fz * fz * fz * (fz*(fz*6-15) + 10)
	du := 30 * fx * fx * (fx - 1) * (fx - 1)
	dv := 30 * fy * fy * (fy - 1) * (fy - 1)

	a := hashLattice3D(ix, iy, iz, seed)
	b := hashLattice3D(ix+1, iy, iz, seed)
	c := hashLattice3D(ix, iy+1, iz, seed)
	d := hashLattice3D(ix+1, iy+1, iz, seed)
	e := hashLattice3D(ix, iy, iz+1, seed)
	f := hashLattice3D(ix+1, iy, iz+1, seed)
	g := hashLattice3D(ix, iy+1, iz+1, seed)
	h := hashLattice3D(ix+1, iy+1, iz+1, seed)

	k1 := b - a
	k2 := c - a
	k4 := a - b - c + d
	k5 := a - c - e + g
	k6 := a - b - e + f
	k7 := -a + b + c - d + e - f - g + h

	gx = du * (k1 + k4*v + k6*w + k7*v*w)
	gy = dv * (k2 + k5*w + k4*u + k7*w*u)
	return gx, gy
}

func noiseFloor(v float32) (int, float32) {
	if !(v > -8388608 && v < 8388608) {
		if isBadFloat(v) {
			return 0, 0
		}
		return int(math.Mod(math.Floor(float64(v)), 1048576)), 0
	}
	i := fastFloor(v)
	return i, v - float32(i)
}

func valueNoise3DGrad(x, y, z float32, seed uint64) (val, gx, gy, gz float32) {
	ix, fx := noiseFloor(x)
	iy, fy := noiseFloor(y)
	iz, fz := noiseFloor(z)

	// Quintic Hermite fade f(t) = t^3(t(6t - 15) + 10) and exact derivative f'(t) = 30 t^2 (t - 1)^2.
	u := fx * fx * fx * (fx*(fx*6-15) + 10)
	v := fy * fy * fy * (fy*(fy*6-15) + 10)
	w := fz * fz * fz * (fz*(fz*6-15) + 10)
	du := 30 * fx * fx * (fx - 1) * (fx - 1)
	dv := 30 * fy * fy * (fy - 1) * (fy - 1)
	dw := 30 * fz * fz * (fz - 1) * (fz - 1)

	a := hashLattice3D(ix, iy, iz, seed)
	b := hashLattice3D(ix+1, iy, iz, seed)
	c := hashLattice3D(ix, iy+1, iz, seed)
	d := hashLattice3D(ix+1, iy+1, iz, seed)
	e := hashLattice3D(ix, iy, iz+1, seed)
	f := hashLattice3D(ix+1, iy, iz+1, seed)
	g := hashLattice3D(ix, iy+1, iz+1, seed)
	h := hashLattice3D(ix+1, iy+1, iz+1, seed)

	k0 := a
	k1 := b - a
	k2 := c - a
	k3 := e - a
	k4 := a - b - c + d
	k5 := a - c - e + g
	k6 := a - b - e + f
	k7 := -a + b + c - d + e - f - g + h

	val = k0 + k1*u + k2*v + k3*w + k4*u*v + k5*v*w + k6*w*u + k7*u*v*w
	gx = du * (k1 + k4*v + k6*w + k7*v*w)
	gy = dv * (k2 + k5*w + k4*u + k7*w*u)
	gz = dw * (k3 + k6*u + k5*v + k7*u*v)
	return val, gx, gy, gz
}

// hashLattice3D deterministically maps integer lattice coordinates and a seed to [-1, 1].
func hashLattice3D(x, y, z int, seed uint64) float32 {
	h := seed ^ uint64(int64(x))*0x9e3779b185ebca87 ^ uint64(int64(y))*0xc2b2ae3d27d4eb4f ^ uint64(int64(z))*0x165667b19e3779f9
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	// Top 24 bits mapped linearly to [-1, 1].
	return float32(h>>40)*(2.0/16777215.0) - 1.0
}

// Flipbook3D configures animated grid-atlas UV playback for 3D particles.
type Flipbook3D struct {
	// Columns is the horizontal frame count (HFrames); <= 1 means 1 column.
	Columns int
	// Rows is the vertical frame count (VFrames); <= 1 means 1 row.
	Rows int
	// FPS is the playback frame rate in frames per second. When <= 0, frames play linearly across each particle's lifetime [0, 1].
	FPS float32
	// Offset is the starting frame index offset (>= 0).
	Offset float32
	// Loop wraps frame indices modulo Columns*Rows instead of clamping at the last frame.
	Loop bool
	// RandomStart picks a deterministic random starting frame per particle from the emitter's PRNG.
	RandomStart bool
}

// Active reports whether f subdivides the texture into more than one frame.
func (f Flipbook3D) Active() bool {
	return f.Columns > 1 || f.Rows > 1
}

func (f Flipbook3D) cols() int {
	if f.Columns > 1 {
		return f.Columns
	}
	return 1
}

func (f Flipbook3D) rows() int {
	if f.Rows > 1 {
		return f.Rows
	}
	return 1
}

// TotalFrames returns Columns * Rows (at least 1).
func (f Flipbook3D) TotalFrames() int {
	c, r := f.cols(), f.rows()
	if c > math.MaxInt/r {
		return math.MaxInt
	}
	return c * r
}

// FrameIndex computes the frame index in [0, TotalFrames()-1] for a particle at ageSec and normalized age t in [0, 1].
func (f Flipbook3D) FrameIndex(ageSec, normT float32, startFrame int) int {
	total := f.TotalFrames()
	if total <= 1 {
		return 0
	}
	if isBadFloat(ageSec) || ageSec < 0 {
		ageSec = 0
	}
	offset := f.Offset
	if isBadFloat(offset) || offset < 0 {
		offset = 0
	}
	var raw float64
	if f.FPS > 0 && !isBadFloat(f.FPS) {
		raw = float64(startFrame) + float64(offset) + float64(ageSec)*float64(f.FPS)
	} else {
		// Lifetime mode: span [0, total) across normalized age [0, 1].
		raw = float64(startFrame) + float64(offset) + float64(clamp01(normT))*float64(total)
	}
	if math.IsNaN(raw) || math.IsInf(raw, 0) {
		if f.Loop {
			return 0
		}
		if math.IsInf(raw, 1) {
			return total - 1
		}
		return 0
	}
	fl := math.Floor(raw)
	if f.Loop {
		rem := math.Mod(fl, float64(total))
		idx := int(rem)
		if idx < 0 {
			idx += total
		}
		if idx >= total {
			idx %= total
		}
		return idx
	}
	if fl <= 0 {
		return 0
	}
	if fl >= float64(total-1) {
		return total - 1
	}
	return int(fl)
}

// UVRect returns (u0, v0, uScale, vScale) for frame index idx in row-major order (left-to-right, top-to-bottom).
func (f Flipbook3D) UVRect(idx int) [4]float32 {
	cols := f.cols()
	rows := f.rows()
	total := f.TotalFrames()
	if total <= 1 {
		return [4]float32{0, 0, 1, 1}
	}
	if idx < 0 {
		idx = 0
	} else if idx >= total {
		idx = total - 1
	}
	col := idx % cols
	row := idx / cols
	uScale := 1 / float32(cols)
	vScale := 1 / float32(rows)
	return [4]float32{float32(col) * uScale, float32(row) * vScale, uScale, vScale}
}

// DrawPass3DKind selects how one draw pass of an [Emitter3D] renders particles.
type DrawPass3DKind uint8

const (
	// DrawPass3DQuad draws particles as camera-facing or stretched billboard quads ("quad").
	DrawPass3DQuad DrawPass3DKind = iota
	// DrawPass3DMesh draws each particle as an instanced 3D mesh ("mesh").
	DrawPass3DMesh
	// DrawPass3DTrail draws each particle's ribbon or tube trail ("trail").
	DrawPass3DTrail
)

// String returns the canonical string name of the 3D draw pass kind.
func (k DrawPass3DKind) String() string {
	switch k {
	case DrawPass3DMesh:
		return "mesh"
	case DrawPass3DTrail:
		return "trail"
	default:
		return "quad"
	}
}

// DrawPass3D describes one rendering pass declared on an [Emitter3DConfig].
type DrawPass3D struct {
	Kind        DrawPass3DKind
	MeshPath    string
	MeshPaths   []string
	MeshWeights []float32
	Material    string
}

// EffectiveMeshPaths returns the ordered mesh asset paths for a mesh draw pass:
// MeshPaths when non-empty, otherwise a single-element slice holding MeshPath when non-empty.
func (d DrawPass3D) EffectiveMeshPaths() []string {
	if len(d.MeshPaths) > 0 {
		return d.MeshPaths
	}
	if d.MeshPath != "" {
		return []string{d.MeshPath}
	}
	return nil
}

// SelectMeshIndex maps a uniform random roll in [0, 1) to a mesh variant index in [0, len(EffectiveMeshPaths())-1],
// honoring MeshWeights when provided with the same length as EffectiveMeshPaths.
func (d DrawPass3D) SelectMeshIndex(roll float32) int {
	paths := d.EffectiveMeshPaths()
	n := len(paths)
	if n <= 1 {
		return 0
	}
	if isBadFloat(roll) || roll <= 0 {
		roll = 0
	} else if roll >= 1 {
		roll = math.Nextafter32(1, 0)
	}
	if len(d.MeshWeights) == n {
		var total float64
		for _, w := range d.MeshWeights {
			if w > 0 && !isBadFloat(w) {
				total += float64(w)
			}
		}
		if total > 0 {
			target := float64(roll) * total
			var acc float64
			lastPos := 0
			for i, w := range d.MeshWeights {
				if w > 0 && !isBadFloat(w) {
					lastPos = i
					acc += float64(w)
					if target < acc {
						return i
					}
				}
			}
			return lastPos
		}
	}
	idx := int(roll * float32(n))
	if idx >= n {
		idx = n - 1
	}
	if idx < 0 {
		idx = 0
	}
	return idx
}

// shape3DPointsData is stored behind a pointer on Shape3D so Shape3D stays comparable. normals, colors and uvs are each empty or as long as points; cachePath names the point cache the points came from, if any.
type shape3DPointsData struct {
	points    []math3d.Vec3
	normals   []math3d.Vec3
	colors    []core.Color
	uvs       [][2]float32
	cachePath string
}

func (d *shape3DPointsData) clone() *shape3DPointsData {
	if d == nil {
		return nil
	}
	out := &shape3DPointsData{cachePath: d.cachePath}
	if len(d.points) > 0 {
		out.points = append([]math3d.Vec3(nil), d.points...)
	}
	if len(d.normals) > 0 {
		out.normals = append([]math3d.Vec3(nil), d.normals...)
	}
	if len(d.colors) > 0 {
		out.colors = append([]core.Color(nil), d.colors...)
	}
	if len(d.uvs) > 0 {
		out.uvs = append([][2]float32(nil), d.uvs...)
	}
	return out
}

// MeshSurface3D is a precomputed area-weighted triangle surface for deterministic O(log T) particle emission.
// Construct one with [NewMeshSurface3D] or [EmitFromTriangles].
type MeshSurface3D struct {
	sampler *mesh3d.MeshSurfaceSampler
}

// NewMeshSurface3D builds an area-weighted triangle sampler from vertex positions and optional triangle indices.
// When indices is empty, every three consecutive positions form a triangle.
// Degenerate (zero-area), non-finite, and out-of-range triangles are safely skipped.
func NewMeshSurface3D(positions []math3d.Vec3, indices []uint32) *MeshSurface3D {
	return &MeshSurface3D{
		sampler: mesh3d.NewMeshSurfaceSamplerFromTriangles(positions, indices),
	}
}

// NewMeshSurface3DWithNormals builds a sampler like [NewMeshSurface3D] whose particles emit along the vertex normals interpolated at the sampled point rather than the flat face normal, so a smooth-shaded mesh emits smoothly; wherever the interpolated normal is zero, emission uses the face normal.
// It falls back to NewMeshSurface3D's face normals when normals is not as long as positions or the mesh fails [mesh3d.Mesh.Validate] (non-finite values, out-of-range indices or a partial triangle). Sampling draws the same random numbers as NewMeshSurface3D, so the two place particles identically for the same seed.
func NewMeshSurface3DWithNormals(positions, normals []math3d.Vec3, indices []uint32) *MeshSurface3D {
	if len(normals) > 0 && len(normals) == len(positions) {
		if sampler, err := mesh3d.NewMeshSurfaceSampler(mesh3d.Mesh{Positions: positions, Normals: normals, Indices: indices}); err == nil {
			return &MeshSurface3D{sampler: sampler}
		}
	}
	return NewMeshSurface3D(positions, indices)
}

// TriangleCount returns the number of valid non-degenerate triangles in s.
func (s *MeshSurface3D) TriangleCount() int {
	if s == nil {
		return 0
	}
	return s.sampler.TriangleCount()
}

// TotalArea returns the total surface area of all valid triangles in s.
func (s *MeshSurface3D) TotalArea() float64 {
	if s == nil {
		return 0
	}
	return s.sampler.TotalArea()
}

func (s *MeshSurface3D) sample(rng *rand.Rand) (pos, normal math3d.Vec3, ok bool) {
	if s == nil || s.sampler == nil {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	sample, ok := s.sampler.Sample(rng)
	if !ok {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	return sample.Pos, sample.SmoothNormal, true
}

// shape3DMeshData is stored behind a pointer on Shape3D so Shape3D stays comparable.
type shape3DMeshData struct {
	meshPath string
	surface  *MeshSurface3D
}

func (d *shape3DMeshData) clone() *shape3DMeshData {
	if d == nil {
		return nil
	}
	return &shape3DMeshData{
		meshPath: d.meshPath,
		surface:  d.surface,
	}
}

// Points3D returns a 3D emission shape that picks uniformly from an explicit set of local positions.
// Empty or all-non-finite point slices safely emit at the emitter origin.
func Points3D(points []math3d.Vec3) Shape3D {
	pts := make([]math3d.Vec3, 0, len(points))
	for _, p := range points {
		if p.IsFinite() {
			pts = append(pts, p)
		}
	}
	return Shape3D{
		kind:   Shape3DPoints,
		points: &shape3DPointsData{points: pts},
	}
}

// PointsWithNormals3D returns a 3D emission shape that picks uniformly from an explicit set of local positions and emits along their corresponding normals.
// If len(normals) != len(points), normals are omitted and emission falls back to the emitter Direction.
func PointsWithNormals3D(points, normals []math3d.Vec3) Shape3D {
	useNormals := len(normals) == len(points) && len(normals) > 0
	pts := make([]math3d.Vec3, 0, len(points))
	var norms []math3d.Vec3
	if useNormals {
		norms = make([]math3d.Vec3, 0, len(normals))
	}
	for i, p := range points {
		if !p.IsFinite() {
			continue
		}
		pts = append(pts, p)
		if useNormals {
			if n, ok := unitVec3(normals[i]); ok {
				norms = append(norms, n)
			} else {
				norms = append(norms, math3d.Vec3{})
			}
		}
	}
	return Shape3D{
		kind:   Shape3DPoints,
		points: &shape3DPointsData{points: pts, normals: norms},
	}
}

// PointCloud3D returns a 3D emission shape that picks uniformly from pc's positions, emits along each point's normal, multiplies the spawned particle's color and alpha by the point's color for its whole life (as a [Emitter3DConfig.StartColor] sample does, and combined with one; an [EmitParams3D] color override replaces it), and gives the particle the point's UV ([Particle3D.PointUV]).
// Non-finite positions are dropped; a Normals, Colors or UVs slice whose length differs from Positions is ignored, and non-finite UVs become zero. Empty or all-non-finite positions safely emit at the emitter origin.
func PointCloud3D(pc PointCache) Shape3D {
	n := len(pc.Positions)
	useNormals := len(pc.Normals) == n && n > 0
	useColors := len(pc.Colors) == n && n > 0
	useUVs := len(pc.UVs) == n && n > 0
	d := &shape3DPointsData{points: make([]math3d.Vec3, 0, n)}
	for i, p := range pc.Positions {
		if !p.IsFinite() {
			continue
		}
		d.points = append(d.points, p)
		if useNormals {
			nrm, ok := unitVec3(pc.Normals[i])
			if !ok {
				nrm = math3d.Vec3{}
			}
			d.normals = append(d.normals, nrm)
		}
		if useColors {
			d.colors = append(d.colors, pc.Colors[i])
		}
		if useUVs {
			uv := pc.UVs[i]
			if isBadFloat(uv[0]) || isBadFloat(uv[1]) {
				uv = [2]float32{}
			}
			d.uvs = append(d.uvs, uv)
		}
	}
	return Shape3D{kind: Shape3DPoints, points: d}
}

// PointCacheShape3D returns [PointCloud3D] of pc that also carries path, the slash-separated asset path of the .pcache file pc was read from, so the shape saves as a pointCache reference rather than inline points.
// A zero pc gives a shape that [ResolvePointCaches3D] fills in from path.
func PointCacheShape3D(path string, pc PointCache) Shape3D {
	s := PointCloud3D(pc)
	s.points.cachePath = path
	return s
}

// MeshSurface returns a 3D emission shape that emits uniformly (area-weighted) across surf's triangles along their outward face normals, or their interpolated vertex normals for a surface from [NewMeshSurface3DWithNormals].
func MeshSurface(surf *MeshSurface3D) Shape3D {
	return Shape3D{
		kind: Shape3DMesh,
		mesh: &shape3DMeshData{surface: surf},
	}
}

// EmitFromTriangles returns a 3D emission shape that emits uniformly (area-weighted) across the triangles defined by positions and optional indices.
func EmitFromTriangles(positions []math3d.Vec3, indices []uint32) Shape3D {
	return MeshSurface(NewMeshSurface3D(positions, indices))
}

// MeshShape3D returns a 3D mesh emission shape carrying an optional serializable meshPath alongside a runtime surface sampler.
func MeshShape3D(meshPath string, surf *MeshSurface3D) Shape3D {
	return Shape3D{
		kind: Shape3DMesh,
		mesh: &shape3DMeshData{meshPath: meshPath, surface: surf},
	}
}

// Points returns a copy of the point set if s is a points shape, or nil otherwise.
func (s Shape3D) Points() []math3d.Vec3 {
	if s.kind != Shape3DPoints || s.points == nil || len(s.points.points) == 0 {
		return nil
	}
	return append([]math3d.Vec3(nil), s.points.points...)
}

// PointNormals returns a copy of the point normals if s is a points shape with normals, or nil otherwise.
func (s Shape3D) PointNormals() []math3d.Vec3 {
	if s.kind != Shape3DPoints || s.points == nil || len(s.points.normals) == 0 {
		return nil
	}
	return append([]math3d.Vec3(nil), s.points.normals...)
}

// PointColors returns a copy of the per-point colors if s is a points shape with colors, or nil otherwise.
func (s Shape3D) PointColors() []core.Color {
	if s.kind != Shape3DPoints || s.points == nil || len(s.points.colors) == 0 {
		return nil
	}
	return append([]core.Color(nil), s.points.colors...)
}

// PointUVs returns a copy of the per-point UVs if s is a points shape with UVs, or nil otherwise.
func (s Shape3D) PointUVs() [][2]float32 {
	if s.kind != Shape3DPoints || s.points == nil || len(s.points.uvs) == 0 {
		return nil
	}
	return append([][2]float32(nil), s.points.uvs...)
}

// pointColors returns the per-point colors of a points shape that has one for every point, without copying, or nil.
func (s Shape3D) pointColors() []core.Color {
	if s.kind != Shape3DPoints || s.points == nil || len(s.points.colors) == 0 || len(s.points.colors) != len(s.points.points) {
		return nil
	}
	return s.points.colors
}

// pointUVs returns the per-point UVs of a points shape that has one for every point, without copying, or nil.
func (s Shape3D) pointUVs() [][2]float32 {
	if s.kind != Shape3DPoints || s.points == nil || len(s.points.uvs) == 0 || len(s.points.uvs) != len(s.points.points) {
		return nil
	}
	return s.points.uvs
}

// PointCachePath returns the asset path of the point cache s was built from by [PointCacheShape3D], or "" otherwise.
func (s Shape3D) PointCachePath() string {
	if s.kind != Shape3DPoints || s.points == nil {
		return ""
	}
	return s.points.cachePath
}

// MeshPath returns the serialized mesh path if s is a mesh shape, or "" otherwise.
func (s Shape3D) MeshPath() string {
	if s.kind != Shape3DMesh || s.mesh == nil {
		return ""
	}
	return s.mesh.meshPath
}

// Surface returns the precomputed [MeshSurface3D] if s is a mesh shape, or nil otherwise.
func (s Shape3D) Surface() *MeshSurface3D {
	if s.kind != Shape3DMesh || s.mesh == nil {
		return nil
	}
	return s.mesh.surface
}

func (s Shape3D) clone() Shape3D {
	out := s
	if s.points != nil {
		out.points = s.points.clone()
	}
	if s.mesh != nil {
		out.mesh = s.mesh.clone()
	}
	return out
}
