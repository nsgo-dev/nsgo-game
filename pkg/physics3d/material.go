package physics3d

// PhysicsMaterial holds surface and damping properties for 3D physics bodies.
// Assign a *PhysicsMaterial to Body.Material to share properties across bodies,
// or copy it onto one body with Body.ApplyMaterial.
type PhysicsMaterial struct {
	// Friction is the Coulomb friction coefficient (>= 0).
	Friction float32 `json:"friction"`
	// Restitution is the bounciness in [0, 1].
	Restitution float32 `json:"restitution"`
	// LinearDamping reduces linear velocity smoothly over time (>= 0).
	LinearDamping float32 `json:"linearDamping"`
	// AngularDamping reduces angular velocity smoothly over time (>= 0).
	AngularDamping float32 `json:"angularDamping"`
	// Name optionally names the surface (for example "ice" or "metal") for gameplay lookups such as footstep or impact sounds through RaycastHit.Material. The solver ignores it.
	Name string `json:"name,omitempty"`
	// StaticFriction is the friction coefficient that keeps a resting contact from starting to slide (>= 0). A value below Friction acts as Friction, so 0 keeps one coefficient for both.
	StaticFriction float32 `json:"staticFriction,omitempty"`
	// FrictionCombine selects how Friction and StaticFriction combine with the other surface's at a contact.
	FrictionCombine CombineMode `json:"frictionCombine,omitempty"`
	// RestitutionCombine selects how Restitution combines with the other surface's at a contact.
	RestitutionCombine CombineMode `json:"restitutionCombine,omitempty"`
}

// CombineMode selects how the friction or restitution coefficients of two touching surfaces combine into the coefficient of their contact. When the two surfaces ask for different modes the larger mode wins, in the order CombineDefault < CombineAverage < CombineMin < CombineMultiply < CombineMax, as in PhysX and Unity.
type CombineMode uint8

const (
	// CombineDefault keeps the engine's own rule: the geometric mean sqrt(a*b) for friction and the larger value for restitution.
	CombineDefault CombineMode = iota
	// CombineAverage uses (a+b)/2.
	CombineAverage
	// CombineMin uses the smaller coefficient.
	CombineMin
	// CombineMultiply uses a*b.
	CombineMultiply
	// CombineMax uses the larger coefficient.
	CombineMax
)

// String returns the mode's name as written in YAML: "", "average", "min", "multiply" or "max".
func (m CombineMode) String() string {
	switch m {
	case CombineAverage:
		return "average"
	case CombineMin:
		return "min"
	case CombineMultiply:
		return "multiply"
	case CombineMax:
		return "max"
	default:
		return ""
	}
}

// ParseCombineMode returns the mode named s: "" for CombineDefault, or "average", "min", "multiply" or "max". It reports false for any other name.
func ParseCombineMode(s string) (CombineMode, bool) {
	switch s {
	case "":
		return CombineDefault, true
	case "average":
		return CombineAverage, true
	case "min":
		return CombineMin, true
	case "multiply":
		return CombineMultiply, true
	case "max":
		return CombineMax, true
	default:
		return CombineDefault, false
	}
}

func (m CombineMode) valid() CombineMode {
	if m > CombineMax {
		return CombineDefault
	}
	return m
}

// surfaceProps holds one side of a contact's clamped surface coefficients.
type surfaceProps struct {
	friction           float32
	staticFriction     float32
	restitution        float32
	frictionCombine    CombineMode
	restitutionCombine CombineMode
}

func makeSurface(friction, staticFriction, restitution float32, frictionCombine, restitutionCombine CombineMode) surfaceProps {
	f := clampNonNegative32(friction)
	return surfaceProps{
		friction:           f,
		staticFriction:     max(f, clampNonNegative32(staticFriction)),
		restitution:        clampUnit32(restitution),
		frictionCombine:    frictionCombine.valid(),
		restitutionCombine: restitutionCombine.valid(),
	}
}

// combineSurfaces returns the dynamic friction, static friction and restitution of a contact between surfaces a and b.
func combineSurfaces(a, b surfaceProps) (friction, staticFriction, restitution float32) {
	fm := max(a.frictionCombine, b.frictionCombine)
	friction = combineCoefficient(fm, a.friction, b.friction, false)
	staticFriction = max(friction, combineCoefficient(fm, a.staticFriction, b.staticFriction, false))
	restitution = clampUnit32(combineCoefficient(max(a.restitutionCombine, b.restitutionCombine), a.restitution, b.restitution, true))
	return friction, staticFriction, restitution
}

func combineCoefficient(m CombineMode, a, b float32, restitution bool) float32 {
	switch m {
	case CombineAverage:
		return (a + b) * 0.5
	case CombineMin:
		return min(a, b)
	case CombineMultiply:
		return a * b
	case CombineMax:
		return max(a, b)
	default:
		if restitution {
			return max(a, b)
		}
		return sqrt32(a * b)
	}
}

func (m *PhysicsMaterial) surface() surfaceProps {
	return makeSurface(m.Friction, m.StaticFriction, m.Restitution, m.FrictionCombine, m.RestitutionCombine)
}

func (b *Body) surface() surfaceProps {
	if b == nil {
		return surfaceProps{}
	}
	if m := b.Material; m != nil {
		return m.surface()
	}
	return makeSurface(b.Friction, b.StaticFriction, b.Restitution, b.FrictionCombine, b.RestitutionCombine)
}

func (vc *VoxelCollider) surface() surfaceProps {
	return makeSurface(vc.Friction, vc.StaticFriction, vc.Restitution, vc.FrictionCombine, vc.RestitutionCombine)
}

// ApplyMaterial copies m's surface and damping properties onto b, clamping them
// to valid ranges, and clears b.Material so the copied values take effect directly.
func (b *Body) ApplyMaterial(m PhysicsMaterial) {
	if b == nil {
		return
	}
	b.Material = nil
	b.Friction = clampNonNegative32(m.Friction)
	b.Restitution = clampUnit32(m.Restitution)
	b.LinearDamping = clampNonNegative32(m.LinearDamping)
	b.AngularDamping = clampNonNegative32(m.AngularDamping)
	b.StaticFriction = clampNonNegative32(m.StaticFriction)
	b.FrictionCombine = m.FrictionCombine.valid()
	b.RestitutionCombine = m.RestitutionCombine.valid()
}

func (b *Body) effectiveFriction() float32 {
	if b == nil {
		return 0
	}
	if b.Material != nil {
		return clampNonNegative32(b.Material.Friction)
	}
	return clampNonNegative32(b.Friction)
}

func (b *Body) effectiveRestitution() float32 {
	if b == nil {
		return 0
	}
	if b.Material != nil {
		return clampUnit32(b.Material.Restitution)
	}
	return clampUnit32(b.Restitution)
}

func (b *Body) effectiveLinearDamping() float32 {
	if b == nil {
		return 0
	}
	if b.Material != nil {
		return clampNonNegative32(b.Material.LinearDamping)
	}
	return clampNonNegative32(b.LinearDamping)
}

func (b *Body) effectiveAngularDamping() float32 {
	if b == nil {
		return 0
	}
	if b.Material != nil {
		return clampNonNegative32(b.Material.AngularDamping)
	}
	return clampNonNegative32(b.AngularDamping)
}

// ChildMaterial returns the Material of b's top-level compound child childIndex, or nil when b is not a compound, childIndex is out of range (such as the -1 ContactEvent and RaycastHit report for a non-compound body), or the child has none.
func (b *Body) ChildMaterial(childIndex int) *PhysicsMaterial {
	if b == nil || b.Shape.Kind != ShapeCompound || childIndex < 0 || childIndex >= len(b.Shape.Children) {
		return nil
	}
	return b.Shape.Children[childIndex].Material
}

// childSurface returns the clamped friction and restitution of contacts on b's top-level compound child childIndex: the child's Material when it has one, and b's effective material otherwise.
func (b *Body) childSurface(childIndex int) (friction, restitution float32) {
	s := b.childSurfaceProps(childIndex)
	return s.friction, s.restitution
}

// childSurfaceProps returns the full surface of contacts on b's top-level compound child childIndex, chosen as childSurface chooses it.
func (b *Body) childSurfaceProps(childIndex int) surfaceProps {
	if m := b.ChildMaterial(childIndex); m != nil {
		return m.surface()
	}
	return b.surface()
}

func clampNonNegative32(v float32) float32 {
	if !isFinite32(v) || v < 0 {
		return 0
	}
	return v
}

func clampUnit32(v float32) float32 {
	if !isFinite32(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
