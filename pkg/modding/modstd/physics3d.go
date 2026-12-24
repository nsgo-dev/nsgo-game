package modstd

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// ModulePhysics3D is the TSX import specifier for the standard 3D physics mod module.
	ModulePhysics3D = "game/physics3d"
	// CapPhysics3DQuery grants 3D physics raycasts and body inspection.
	CapPhysics3DQuery = "physics3d.query"
	// CapPhysics3DForce grants applying impulses and forces to dynamic 3D physics bodies.
	CapPhysics3DForce = "physics3d.force"
)

// Physics3DCapabilities returns the host capabilities declared by [ModulePhysics3D].
func Physics3DCapabilities() []modding.HostCapability {
	return []modding.HostCapability{
		{Name: CapPhysics3DQuery, Doc: "Cast 3D physics rays and inspect rigid bodies."},
		{Name: CapPhysics3DForce, Doc: "Apply linear/angular impulses and forces to dynamic 3D physics bodies."},
	}
}

// PhysicsRaycastOptions configures optional layer filtering for 3D physics raycasts.
type PhysicsRaycastOptions struct {
	LayerMask *float64
}

// PhysicsRayHit describes one 3D physics raycast hit returned to JS.
type PhysicsRayHit struct {
	BodyID     int
	BodyTag    string
	ChildIndex int
	T          float64
	Distance   float64
	Point      Vec3
	Normal     Vec3
}

// PhysicsBodyInfo describes a 3D physics body returned to JS.
type PhysicsBodyInfo struct {
	ID              int
	Tag             string
	Position        Vec3
	Velocity        Vec3
	AngularVelocity Vec3
	Rotation        Quat
	Mass            float64
	Static          bool
	Kinematic       bool
	Sleeping        bool
	IsTrigger       bool
	Layer           uint32
	Mask            uint32
}

// Physics3DBindings configures the [ModulePhysics3D] host module.
type Physics3DBindings struct {
	// World is the 3D physics world exposed to mods.
	World *physics3d.World
}

// Physics3D returns a capability-gated [modding.ModModule] exposing 3D physics
// raycasts and impulse/force application under [ModulePhysics3D].
func Physics3D(b Physics3DBindings) modding.ModModule {
	getWorld := func() (*physics3d.World, error) {
		if b.World == nil {
			return nil, errors.New("modstd: game/physics3d world is not bound")
		}
		return b.World, nil
	}
	resolveDynamicBody := func(w *physics3d.World, bodyID float64) (*physics3d.Body, error) {
		id, err := parsePositiveBodyID(bodyID)
		if err != nil {
			return nil, err
		}
		body := findPhysicsBodyByID(w, id)
		if body == nil {
			return nil, fmt.Errorf("modstd: unknown physics3d body %d", id)
		}
		if body.Static || body.Kinematic || body.InvMass == 0 {
			return nil, fmt.Errorf("modstd: physics3d body %d is not dynamic", id)
		}
		return body, nil
	}

	return modding.ModModule{
		Name:         ModulePhysics3D,
		Capabilities: []string{CapPhysics3DQuery, CapPhysics3DForce},
		Doc:          "3D physics raycasts, body inspection, and impulse/force application.",
		Funcs: map[string]any{
			"raycast": func(cx *core.Scope, from, to Vec3, optsArg ...*PhysicsRaycastOptions) ([]PhysicsRayHit, error) {
				if _, err := requireCap(cx, CapPhysics3DQuery, ModulePhysics3D, "raycast"); err != nil {
					return nil, err
				}
				w, err := getWorld()
				if err != nil {
					return nil, err
				}
				if len(optsArg) > 1 {
					return nil, errors.New("modstd: physics3d.raycast accepts at most 3 arguments (from, to, opts)")
				}
				var opts *PhysicsRaycastOptions
				if len(optsArg) == 1 {
					opts = optsArg[0]
				}
				p0, p1, mask, err := parsePhysicsRay(from, to, opts)
				if err != nil {
					return nil, err
				}
				hits := w.RaycastLayer(p0, p1, mask)
				out := make([]PhysicsRayHit, len(hits))
				for i, h := range hits {
					out[i] = makePhysicsRayHit(h)
				}
				return out, nil
			},
			"raycastFirst": func(cx *core.Scope, from, to Vec3, optsArg ...*PhysicsRaycastOptions) (*PhysicsRayHit, error) {
				if _, err := requireCap(cx, CapPhysics3DQuery, ModulePhysics3D, "raycastFirst"); err != nil {
					return nil, err
				}
				w, err := getWorld()
				if err != nil {
					return nil, err
				}
				if len(optsArg) > 1 {
					return nil, errors.New("modstd: physics3d.raycastFirst accepts at most 3 arguments (from, to, opts)")
				}
				var opts *PhysicsRaycastOptions
				if len(optsArg) == 1 {
					opts = optsArg[0]
				}
				p0, p1, mask, err := parsePhysicsRay(from, to, opts)
				if err != nil {
					return nil, err
				}
				hit, ok := w.RaycastFirstLayer(p0, p1, mask)
				if !ok {
					return nil, nil
				}
				res := makePhysicsRayHit(hit)
				return &res, nil
			},
			"getBody": func(cx *core.Scope, bodyID float64) (*PhysicsBodyInfo, error) {
				if _, err := requireCap(cx, CapPhysics3DQuery, ModulePhysics3D, "getBody"); err != nil {
					return nil, err
				}
				w, err := getWorld()
				if err != nil {
					return nil, err
				}
				id, err := parsePositiveBodyID(bodyID)
				if err != nil {
					return nil, err
				}
				body := findPhysicsBodyByID(w, id)
				if body == nil {
					return nil, nil
				}
				info := makePhysicsBodyInfo(body)
				return &info, nil
			},
			"findBody": func(cx *core.Scope, tag string) (*PhysicsBodyInfo, error) {
				if _, err := requireCap(cx, CapPhysics3DQuery, ModulePhysics3D, "findBody"); err != nil {
					return nil, err
				}
				w, err := getWorld()
				if err != nil {
					return nil, err
				}
				if strings.TrimSpace(tag) == "" {
					return nil, errors.New("modstd: findBody requires a non-empty tag")
				}
				body := findPhysicsBodyByTag(w, tag)
				if body == nil {
					return nil, nil
				}
				info := makePhysicsBodyInfo(body)
				return &info, nil
			},
			"applyImpulse": func(cx *core.Scope, bodyID float64, impulse Vec3) error {
				if _, err := requireCap(cx, CapPhysics3DForce, ModulePhysics3D, "applyImpulse"); err != nil {
					return err
				}
				w, err := getWorld()
				if err != nil {
					return err
				}
				body, err := resolveDynamicBody(w, bodyID)
				if err != nil {
					return err
				}
				imp, err := toPhysicsVec3("impulse", impulse)
				if err != nil {
					return err
				}
				if err := checkLinearImpulse(body, imp); err != nil {
					return err
				}
				body.ApplyImpulse(imp)
				return nil
			},
			"applyImpulseAtPoint": func(cx *core.Scope, bodyID float64, impulse, worldPoint Vec3) error {
				if _, err := requireCap(cx, CapPhysics3DForce, ModulePhysics3D, "applyImpulseAtPoint"); err != nil {
					return err
				}
				w, err := getWorld()
				if err != nil {
					return err
				}
				body, err := resolveDynamicBody(w, bodyID)
				if err != nil {
					return err
				}
				imp, err := toPhysicsVec3("impulse", impulse)
				if err != nil {
					return err
				}
				pt, err := toPhysicsVec3("worldPoint", worldPoint)
				if err != nil {
					return err
				}
				if err := checkImpulseAtPoint(body, imp, pt); err != nil {
					return err
				}
				body.ApplyImpulseAtPoint(imp, pt)
				return nil
			},
			"applyAngularImpulse": func(cx *core.Scope, bodyID float64, impulse Vec3) error {
				if _, err := requireCap(cx, CapPhysics3DForce, ModulePhysics3D, "applyAngularImpulse"); err != nil {
					return err
				}
				w, err := getWorld()
				if err != nil {
					return err
				}
				body, err := resolveDynamicBody(w, bodyID)
				if err != nil {
					return err
				}
				imp, err := toPhysicsVec3("impulse", impulse)
				if err != nil {
					return err
				}
				if err := checkAngularImpulse(body, imp); err != nil {
					return err
				}
				body.ApplyAngularImpulse(imp)
				return nil
			},
			"applyForce": func(cx *core.Scope, bodyID float64, force Vec3, dt float64) error {
				if _, err := requireCap(cx, CapPhysics3DForce, ModulePhysics3D, "applyForce"); err != nil {
					return err
				}
				w, err := getWorld()
				if err != nil {
					return err
				}
				body, err := resolveDynamicBody(w, bodyID)
				if err != nil {
					return err
				}
				imp, err := scaleForceToImpulse(force, dt)
				if err != nil {
					return err
				}
				if err := checkLinearImpulse(body, imp); err != nil {
					return err
				}
				body.ApplyImpulse(imp)
				return nil
			},
			"applyForceAtPoint": func(cx *core.Scope, bodyID float64, force, worldPoint Vec3, dt float64) error {
				if _, err := requireCap(cx, CapPhysics3DForce, ModulePhysics3D, "applyForceAtPoint"); err != nil {
					return err
				}
				w, err := getWorld()
				if err != nil {
					return err
				}
				body, err := resolveDynamicBody(w, bodyID)
				if err != nil {
					return err
				}
				imp, err := scaleForceToImpulse(force, dt)
				if err != nil {
					return err
				}
				pt, err := toPhysicsVec3("worldPoint", worldPoint)
				if err != nil {
					return err
				}
				if err := checkImpulseAtPoint(body, imp, pt); err != nil {
					return err
				}
				body.ApplyImpulseAtPoint(imp, pt)
				return nil
			},
		},
	}
}

func toPhysicsVec3(label string, v Vec3) (physics3d.Vec3, error) {
	mv, err := toMathVec3(label, v)
	if err != nil {
		return physics3d.Vec3{}, err
	}
	return physics3d.Vec3{X: mv.X, Y: mv.Y, Z: mv.Z}, nil
}

func scaleForceToImpulse(force Vec3, dt float64) (physics3d.Vec3, error) {
	if _, err := toMathVec3("force", force); err != nil {
		return physics3d.Vec3{}, err
	}
	if err := checkFinite64("dt", dt); err != nil {
		return physics3d.Vec3{}, err
	}
	if dt <= 0 {
		return physics3d.Vec3{}, errors.New("modstd: dt must be positive")
	}
	return toPhysicsVec3("force*dt", Vec3{
		X: force.X * dt,
		Y: force.Y * dt,
		Z: force.Z * dt,
	})
}

func isFinitePhysicsVec3(v physics3d.Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
}

// physics3d.Body's ApplyImpulse, ApplyAngularImpulse, and ApplyImpulseAtPoint silently skip any part whose float32 velocity change would be non-finite, so the body is never poisoned but the caller cannot tell its call was dropped. The checks below repeat that arithmetic with the same FMA-free physics3d.Vec3 and SymMat3 operations so a mod's overflowing call is refused with an error before the body is touched, instead of half-applying or silently doing nothing.

// checkLinearImpulse refuses imp when its velocity change on b's unlocked linear axes, or the resulting velocity, overflows float32.
func checkLinearImpulse(b *physics3d.Body, imp physics3d.Vec3) error {
	if b.AllowedDOFs&physics3d.LockLinearX != 0 {
		imp.X = 0
	}
	if b.AllowedDOFs&physics3d.LockLinearY != 0 {
		imp.Y = 0
	}
	if b.AllowedDOFs&physics3d.LockLinearZ != 0 {
		imp.Z = 0
	}
	dv := imp.Scale(b.InvMass)
	if !isFinitePhysicsVec3(dv) || !isFinitePhysicsVec3(b.Vel.Add(dv)) {
		return fmt.Errorf("modstd: physics3d body %d impulse/force overflows velocity", b.ID)
	}
	return nil
}

// checkAngularImpulse refuses angImp when b can rotate and angImp, its angular velocity change, or the resulting angular velocity overflows float32. WorldInvInertiaTensor already zeroes locked axes' rows and columns, so a finite angImp needs no separate masking.
func checkAngularImpulse(b *physics3d.Body, angImp physics3d.Vec3) error {
	invT := b.WorldInvInertiaTensor()
	if invT.IsZero() {
		return nil
	}
	if !isFinitePhysicsVec3(angImp) {
		return fmt.Errorf("modstd: physics3d body %d angular impulse/torque overflows float32", b.ID)
	}
	dw := invT.MulVec(angImp)
	if !isFinitePhysicsVec3(dw) || !isFinitePhysicsVec3(b.AngVel.Add(dw)) {
		return fmt.Errorf("modstd: physics3d body %d impulse/force overflows angular velocity", b.ID)
	}
	return nil
}

// checkImpulseAtPoint refuses imp applied at worldPoint when either its linear part or its torque about b's center of mass would overflow, keeping the call all-or-nothing.
func checkImpulseAtPoint(b *physics3d.Body, imp, worldPoint physics3d.Vec3) error {
	if err := checkLinearImpulse(b, imp); err != nil {
		return err
	}
	return checkAngularImpulse(b, worldPoint.Sub(b.WorldCenterOfMass()).Cross(imp))
}

func parsePhysicsRay(from, to Vec3, opts *PhysicsRaycastOptions) (physics3d.Vec3, physics3d.Vec3, physics3d.LayerMask, error) {
	p0, err := toPhysicsVec3("from", from)
	if err != nil {
		return physics3d.Vec3{}, physics3d.Vec3{}, 0, err
	}
	p1, err := toPhysicsVec3("to", to)
	if err != nil {
		return physics3d.Vec3{}, physics3d.Vec3{}, 0, err
	}
	dx := float64(p1.X) - float64(p0.X)
	dy := float64(p1.Y) - float64(p0.Y)
	dz := float64(p1.Z) - float64(p0.Z)
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if math.IsNaN(dist) || math.IsInf(dist, 0) || dist > math.MaxFloat32 {
		return physics3d.Vec3{}, physics3d.Vec3{}, 0, errors.New("modstd: physics3d ray length overflows float32")
	}
	mask := physics3d.LayerAll
	if opts != nil && opts.LayerMask != nil {
		m, err := parseUint32Value("layerMask", *opts.LayerMask)
		if err != nil {
			return physics3d.Vec3{}, physics3d.Vec3{}, 0, err
		}
		mask = physics3d.LayerMask(m)
	}
	return p0, p1, mask, nil
}

func findPhysicsBodyByID(w *physics3d.World, id int) *physics3d.Body {
	for _, b := range w.Bodies() {
		if b != nil && b.ID == id {
			return b
		}
	}
	return nil
}

func findPhysicsBodyByTag(w *physics3d.World, tag string) *physics3d.Body {
	for _, b := range w.Bodies() {
		if b != nil && b.Tag == tag {
			return b
		}
	}
	return nil
}

func makePhysicsRayHit(h physics3d.RaycastHit) PhysicsRayHit {
	var bodyID int
	var bodyTag string
	if h.Body != nil {
		bodyID = h.Body.ID
		bodyTag = h.Body.Tag
	}
	return PhysicsRayHit{
		BodyID:     bodyID,
		BodyTag:    bodyTag,
		ChildIndex: h.ChildIndex,
		T:          float64(h.T),
		Distance:   float64(h.Distance),
		Point:      Vec3{X: float64(h.Point.X), Y: float64(h.Point.Y), Z: float64(h.Point.Z)},
		Normal:     Vec3{X: float64(h.Normal.X), Y: float64(h.Normal.Y), Z: float64(h.Normal.Z)},
	}
}

func makePhysicsBodyInfo(b *physics3d.Body) PhysicsBodyInfo {
	return PhysicsBodyInfo{
		ID:              b.ID,
		Tag:             b.Tag,
		Position:        Vec3{X: float64(b.Pos.X), Y: float64(b.Pos.Y), Z: float64(b.Pos.Z)},
		Velocity:        Vec3{X: float64(b.Vel.X), Y: float64(b.Vel.Y), Z: float64(b.Vel.Z)},
		AngularVelocity: Vec3{X: float64(b.AngVel.X), Y: float64(b.AngVel.Y), Z: float64(b.AngVel.Z)},
		Rotation:        Quat{X: float64(b.Rot.X), Y: float64(b.Rot.Y), Z: float64(b.Rot.Z), W: float64(b.Rot.W)},
		Mass:            float64(b.Mass),
		Static:          b.Static,
		Kinematic:       b.Kinematic,
		Sleeping:        b.Sleeping,
		IsTrigger:       b.IsTrigger,
		Layer:           uint32(b.Layer),
		Mask:            uint32(b.Mask),
	}
}
