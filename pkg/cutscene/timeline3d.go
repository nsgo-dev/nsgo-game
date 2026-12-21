package cutscene

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const (
	defaultAspect3D = 16.0 / 9.0
	defaultNear3D   = 0.1
	defaultFar3D    = 1000.0
	defaultFOVDeg3D = 60.0
	// minEasedFOVDeg keeps an overshooting easing on a camera move from driving the field of view to zero or a straight angle.
	minEasedFOVDeg = 1.0
)

// pathProgress clamps eased progress to [0, 1] for a path lookup, so an overshooting easing (back_*, elastic_*) keeps a dolly or move3d between the path's start and end instead of wrapping around a closed path to its far side.
func pathProgress(e float64) float32 {
	return float32(min(max(e, 0), 1))
}

// Scene3DTarget connects a TimelinePlayer to a 3D scene: a built scenemodel scene and/or renderer, node lookup, anim3d state machines or animation graphs, gameplay camera for blendOut, and default projection parameters.
type Scene3DTarget struct {
	// Built, when non-nil, supplies the built 3D scene's node tree (Built.Objects), camera objects (Built.Cameras), and Path3D objects (via each node's *sceneformat.ObjectDoc UserData).
	Built *scenemodel.Built
	// Renderer, when non-nil, names the scenemodel.Renderer associated with Built; Built's nodes are updated in place before the caller runs Prepare/Draw.
	Renderer *scenemodel.Renderer
	// Doc, when non-nil, supplies the source SceneDoc for Path3D curves, 3D cameras and initial 3D transforms when Built is nil or omits an object.
	Doc *sceneformat.SceneDoc
	// Node, when non-nil, resolves a scene object ID to its *scene3d.Node (taking precedence over Built.Objects when both are provided).
	Node func(id string) *scene3d.Node
	// StateMachine, when non-nil, resolves an actor ID to its *anim3d.StateMachine so actor "state" and "move3d" clips call SetState(state, crossfade).
	StateMachine func(actorID string) *anim3d.StateMachine
	// Graph, when non-nil, resolves an actor ID to its *anim3d.Graph so actor "state" and "move3d" clips drive the graph's state machine when StateMachine returns nil.
	Graph func(actorID string) *anim3d.Graph
	// GameplayCamera, when non-nil, returns the gameplay camera that Cutscene.BlendOut blends into with scene3d.Camera.Lerp over the final BlendOut window. When nil, BlendOut blends back to the scene's initial 3D camera.
	GameplayCamera func() scene3d.Camera
	// Aspect is the viewport width/height ratio used for 3D camera clips; defaults to GameplayCamera's aspect, or 16/9 when <= 0.
	Aspect float32
	// Near is the default near clip plane distance for synthesized 3D cameras; defaults to 0.1 when <= 0.
	Near float32
	// Far is the default far clip plane distance for synthesized 3D cameras; defaults to 1000 when <= Near.
	Far float32
	// OnActorPose3D, when non-nil, is called whenever a 3D actor's position or yaw is applied (pos in world/local meters, yaw in radians around +Y where 0 faces -Z).
	OnActorPose3D func(actorID string, pos math3d.Vec3, yaw float32)
	// Physics, when non-nil, is the deterministic 3D rigid-body world replayed by "simulation" tracks from an initial World.Save snapshot taken in NewTimelinePlayer.
	Physics *physics3d.World
	// PhysicsBodies maps scene object IDs to bodies in Physics whose world Pos and Rot are synchronized with their scene3d.Nodes (and scene objects) during "simulation" tracks.
	PhysicsBodies map[string]*physics3d.Body
	// PhysicsSettings, when non-nil, supplies project 3D physics settings (gravity, solver iterations, and collision layer table) for ragdoll tracks. When nil, physics3d defaults apply.
	PhysicsSettings *sceneformat.PhysicsSettings
	// PhysicsAssets optionally resolves glTF models, terrains and physics materials for static 3D colliders in ragdoll tracks (falls back to TimelineTarget.FS when nil).
	PhysicsAssets sceneformat.AssetResolver
}

// actorPose3D is a 3D actor's evaluated transform. rot is the full rotation written to a built node; yaw is the heading move3d clips turn, applied on top of rot around +Y so pitch and roll survive a yaw-only clip. rotKeyed and scaleKeyed record that a clip keyed toRot or toScale, so the doc writes its full rotation or scale rather than only rotY.
type actorPose3D struct {
	pos        math3d.Vec3
	yaw        float32
	rot        math3d.Quat
	scale      math3d.Vec3
	moved      bool
	rotKeyed   bool
	scaleKeyed bool
}

type docPose3D struct {
	x, y, z                float32
	rotX, rotY, rotZ       float32
	scaleX, scaleY, scaleZ *float32
}

func newDocPose3D(o *sceneformat.ObjectDoc) docPose3D {
	return docPose3D{x: o.X, y: o.Y, z: o.PosZ, rotX: o.RotX, rotY: o.RotY, rotZ: o.RotZ, scaleX: o.ScaleX, scaleY: o.ScaleY, scaleZ: o.ScaleZ}
}

func (d docPose3D) restore(o *sceneformat.ObjectDoc) {
	o.X, o.Y, o.PosZ = d.x, d.y, d.z
	o.RotX, o.RotY, o.RotZ = d.rotX, d.rotY, d.rotZ
	o.ScaleX, o.ScaleY, o.ScaleZ = d.scaleX, d.scaleY, d.scaleZ
}

func untrackedActorPose3D() actorPose3D {
	return actorPose3D{rot: math3d.QuatIdentity(), scale: math3d.Vec3{X: 1, Y: 1, Z: 1}}
}

// SceneIs3D reports whether doc is a version 4+ scene using 3D features (environment, 3D camera, 3D light, mesh, model, gridMap, csg, path3d, decal, particles3d, sprite3d, label3d, probes, occluder, or 3D transform fields).
func SceneIs3D(doc *sceneformat.SceneDoc) bool {
	if doc == nil || doc.Version < 4 {
		return false
	}
	if doc.Environment != nil {
		return true
	}
	found := false
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if objectHas3DFeatures(o) {
				found = true
				return false
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

func objectHas3DFeatures(o *sceneformat.ObjectDoc) bool {
	if o == nil {
		return false
	}
	return o.Camera != nil ||
		o.Light != nil ||
		o.Mesh != "" ||
		o.Model != "" ||
		o.GridMap != "" ||
		o.Terrain != "" ||
		o.CSG != nil ||
		o.Lightmap != nil ||
		o.Path3D != nil ||
		o.Decal != nil ||
		o.Particles3D != nil ||
		o.Sprite3D != nil ||
		o.Label3D != nil ||
		o.ReflectionProbe != nil ||
		o.LightProbeGrid != nil ||
		o.Occluder != nil ||
		o.PosZ != 0 ||
		o.RotX != 0 ||
		o.RotY != 0 ||
		o.RotZ != 0 ||
		o.ScaleZ != nil ||
		o.Depth != 0 ||
		o.Components[sceneformat.Body3DComponentName] != nil ||
		o.Components[sceneformat.Collider3DComponentName] != nil ||
		o.Components[sceneformat.Trigger3DComponentName] != nil ||
		o.Components[sceneformat.Joint3DComponentName] != nil ||
		o.Components[sceneformat.CollisionIgnore3DComponentName] != nil
}

// path3DCurve adapts a sceneformat.Path3DDoc transformed into world space to arc-length parameterized Bezier evaluation.
type path3DCurve struct {
	path *camera.Path3D
}

func (c *path3DCurve) Length() float32 {
	if c == nil || c.path == nil {
		return 0
	}
	return c.path.Length()
}

func (c *path3DCurve) PointAtDistance(dist float32) math3d.Vec3 {
	if c == nil || c.path == nil {
		return math3d.Vec3{}
	}
	return c.path.PointAtDistance(dist)
}

func (c *path3DCurve) TangentAtDistance(dist float32) math3d.Vec3 {
	if c == nil || c.path == nil {
		return math3d.Vec3Forward()
	}
	return c.path.TangentAtDistance(dist)
}

func (c *path3DCurve) Closed() bool { return c != nil && c.path != nil && c.path.Closed() }

func newPath3DCurve(doc *sceneformat.Path3DDoc, xform math3d.Mat4) (*path3DCurve, error) {
	if doc == nil || len(doc.Points) < 2 {
		return nil, errors.New("cutscene: Path3D requires at least 2 points")
	}
	pts := make([]camera.PathPoint3D, len(doc.Points))
	for i, pt := range doc.Points {
		pts[i] = camera.PathPoint3D{
			Pos:  xform.TransformPoint(vec3FromArr(pt.P)),
			In:   xform.TransformDir(vec3FromArr(pt.In)),
			Out:  xform.TransformDir(vec3FromArr(pt.Out)),
			Tilt: math3d.DegToRad(pt.Tilt),
		}
	}
	return &path3DCurve{path: camera.NewPath3D(pts, doc.Closed)}, nil
}

func (c *path3DCurve) Point(t float32) math3d.Vec3 {
	if c == nil || c.path == nil {
		return math3d.Vec3{}
	}
	return c.path.Point(t)
}

func (c *path3DCurve) Frame(t float32) math3d.CurveFrame {
	if c == nil || c.path == nil {
		return math3d.CurveFrame{Tangent: math3d.Vec3Forward(), Up: math3d.Vec3Up(), Right: math3d.Vec3Right()}
	}
	return c.path.FrameAt(t, math3d.Vec3Up())
}

func (c *path3DCurve) Tangent(t float32) math3d.Vec3 {
	if c == nil || c.path == nil {
		return math3d.Vec3Forward()
	}
	return c.path.Tangent(t)
}

func vec3FromArr(a [3]float32) math3d.Vec3 {
	return math3d.Vec3{X: a[0], Y: a[1], Z: a[2]}
}

func vec3Opt(p *[3]float32) math3d.Vec3 {
	if p == nil {
		return math3d.Vec3{}
	}
	return vec3FromArr(*p)
}

func eulerDegToQuat(e [3]float32) math3d.Quat {
	return math3d.QuatFromEuler(math3d.DegToRad(e[0]), math3d.DegToRad(e[1]), math3d.DegToRad(e[2]))
}

// sceneRotDegToQuat converts [x, y, z] degrees to a rotation the way sceneformat.ObjectLocalTransform3D reads rotX, rotY and rotZ (the quaternion Rz * Ry * Rx).
func sceneRotDegToQuat(e [3]float32) math3d.Quat {
	rx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, math3d.DegToRad(e[0]))
	ry := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math3d.DegToRad(e[1]))
	rz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math3d.DegToRad(e[2]))
	return rz.Mul(ry).Mul(rx)
}

// sceneRotFromQuat returns rotX, rotY and rotZ in radians such that sceneformat.ObjectLocalTransform3D reproduces q. The conjugate of Rz * Ry * Rx is Rx(-x) * Ry(-y) * Rz(-z), which ToEulerXYZ decomposes.
func sceneRotFromQuat(q math3d.Quat) (x, y, z float32) {
	nx, ny, nz := q.Norm().Conj().ToEulerXYZ()
	return -nx, -ny, -nz
}

func yawFromQuat(q math3d.Quat) float32 {
	fwd := q.Norm().RotateVec3(math3d.Vec3Forward())
	if math.Hypot(float64(fwd.X), float64(fwd.Z)) < 1e-6 {
		return 0
	}
	return float32(math.Atan2(float64(-fwd.X), float64(-fwd.Z)))
}

func yawFromDirXZ(dir math3d.Vec3) (float32, bool) {
	if math.Hypot(float64(dir.X), float64(dir.Z)) < 1e-6 {
		return 0, false
	}
	return float32(math.Atan2(float64(-dir.X), float64(-dir.Z))), true
}

func lerpAngleRad(from, to float32, t float64) float32 {
	if t <= 0 {
		return from
	}
	if t >= 1 {
		return to
	}
	diff := math.Remainder(float64(to-from), 2*math.Pi)
	return float32(float64(from) + diff*t)
}

func cutsceneHasDimensions(c Cutscene) (has2D, has3D bool) {
	for ti := range c.Tracks {
		tr := &c.Tracks[ti]
		if tr.Kind == TrackIK || tr.Kind == TrackAim || tr.Kind == TrackSplineIK || tr.Kind == TrackRagdoll || tr.Kind == TrackCopy || tr.Kind == TrackParent || tr.Kind == TrackSpring || tr.Kind == TrackSimulation || tr.Kind == TrackStretch {
			has3D = true
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			if cl.Action.Is2DOnly() {
				has2D = true
			} else if cl.Action.Is3DOnly() {
				has3D = true
			}
			if cl.Particles3D != "" {
				has3D = true
			}
		}
	}
	return has2D, has3D
}

func (p *TimelinePlayer) init3D(has2D, has3D bool) error {
	s3 := p.target.Scene3D
	doc3D := p.target.Doc
	if s3 != nil && s3.Doc != nil {
		doc3D = s3.Doc
	}

	// Determine whether this timeline runs in 3D mode and validate 2D/3D compatibility.
	if s3 != nil && has2D {
		return firstDimensionMismatchError(p.c, true)
	}
	if p.target.Scene != nil && has3D {
		return firstDimensionMismatchError(p.c, false)
	}
	if doc3D != nil {
		is3DScene := SceneIs3D(doc3D)
		if has3D {
			if doc3D.Version < 4 {
				return first3DVersionError(p.c, doc3D.Version)
			}
			if !is3DScene && s3 == nil {
				return firstDimensionMismatchError(p.c, false)
			}
		}
		if has2D && is3DScene {
			return firstDimensionMismatchError(p.c, true)
		}
	}

	p.mode3D = s3 != nil || has3D || (doc3D != nil && SceneIs3D(doc3D) && !has2D)
	if !p.mode3D {
		return nil
	}

	p.nodes3D = make(map[string]*scene3d.Node)
	p.initNodes3D = make(map[string]math3d.Transform)
	p.initDoc3D = make(map[string]docPose3D)
	p.initActors3D = make(map[string]actorPose3D)
	p.curActors3D = make(map[string]actorPose3D)
	p.initAnimStates = make(map[string]string)
	p.paths3D = make(map[string]*path3DCurve)
	p.cameras3D = make(map[string]*scenemodel.Camera)
	p.lights3D = make(map[string]*scenemodel.Light)
	p.materials3D = make(map[string][]*scenemodel.Material)
	p.initMaterials3D = make(map[string][]scenemodel.Material)
	p.drawables3D = make(map[string][]*scenemodel.Drawable)
	p.docParents = make(map[string]*sceneformat.ObjectDoc)

	// Index SceneDoc objects (for Path3D, Camera3DDoc, and transforms when no Built node exists).
	if doc3D != nil {
		for li := range doc3D.Layers {
			sceneformat.WalkObjects(doc3D.Layers[li].Objects, func(o, parent *sceneformat.ObjectDoc) bool {
				p.docObjects[o.ID] = o
				if parent != nil {
					p.docParents[o.ID] = parent
				}
				p.initDoc3D[o.ID] = newDocPose3D(o)
				tr := sceneformat.ObjectLocalTransform3D(o)
				p.initActors3D[o.ID] = actorPose3D{pos: tr.Pos, yaw: clampLimitFloat(o.Limits, "rotY", o.RotY), rot: tr.Rot, scale: tr.Scale}
				p.curActors3D[o.ID] = p.initActors3D[o.ID]
				return true
			})
		}
	}

	// Index scenemodel.Built objects and cameras.
	if s3 != nil && s3.Built != nil {
		for id, n := range s3.Built.Objects {
			if n == nil {
				continue
			}
			p.registerNode3D(id, n)
		}
		for _, cam := range s3.Built.Cameras {
			if cam != nil && cam.Object != "" {
				p.cameras3D[cam.Object] = cam
			}
		}
		for _, light := range s3.Built.Lights {
			// A light imported from the object's model (ModelNode set) is not the object's own light, which light tracks animate.
			if light != nil && light.Object != "" && light.ModelNode == "" {
				p.lights3D[light.Object] = light
			}
		}
		for _, d := range s3.Built.Drawables {
			if d == nil || d.Object == "" {
				continue
			}
			p.drawables3D[d.Object] = append(p.drawables3D[d.Object], d)
			for pi := range d.Parts {
				part := &d.Parts[pi]
				p.materials3D[d.Object] = append(p.materials3D[d.Object], &part.Material)
				// A coarser level drawn with its own material, such as a billboard card, fades and tints with the part it stands in for.
				for k := 1; k < len(part.LODs); k++ {
					if m := part.LODs[k].Material; m != nil {
						p.materials3D[d.Object] = append(p.materials3D[d.Object], m)
					}
				}
			}
		}
	}

	// Resolve custom Node lookups and default model node paths (<objectID>/<nodeName>, <objectID>/#<nodeIndex>) for referenced IDs.
	if s3 != nil && (s3.Node != nil || s3.Built != nil) {
		resolveID := func(id string) {
			if id == "" {
				return
			}
			if s3.Node != nil {
				if n := s3.Node(id); n != nil {
					p.registerNode3D(id, n)
					return
				}
			}
			if s3.Built != nil && p.nodes3D[id] == nil {
				if n := s3.Built.Node(id); n != nil {
					p.registerNode3D(id, n)
				}
			}
		}
		for ti := range p.c.Tracks {
			tr := &p.c.Tracks[ti]
			switch tr.Kind {
			case TrackActor:
				resolveID(tr.Target)
			case TrackIK:
				resolveID(tr.Upper)
				resolveID(tr.Lower)
				resolveID(tr.End)
				for _, id := range tr.Chain {
					resolveID(id)
				}
			case TrackAim, TrackCopy, TrackRagdoll:
				resolveID(tr.Target)
			case TrackControl:
				resolveID(tr.Target)
			case TrackSplineIK:
				for _, id := range tr.Chain {
					resolveID(id)
				}
			case TrackParent:
				resolveID(tr.Target)
			case TrackSpring:
				resolveID(tr.Root)
				resolveID(tr.Tip)
				// The track names only root and tip, so walk up from tip and resolve the joints between them too; springChain3D needs every joint registered to find the chain through node parents, and evalSpring rotates only registered nodes.
				rootNode := p.nodes3D[tr.Root]
				seenSpring := map[string]bool{tr.Tip: true}
				for cur := tr.Tip; cur != "" && cur != tr.Root; {
					if curNode := p.nodes3D[cur]; curNode != nil && rootNode != nil && curNode == rootNode {
						break
					}
					next := p.springParentID3D(s3.Node, s3.Built, cur)
					if next == "" || seenSpring[next] {
						break
					}
					seenSpring[next] = true
					if nextNode := p.lookupNode3D(next); nextNode != nil && rootNode != nil && nextNode == rootNode {
						break
					}
					resolveID(next)
					cur = next
				}
				if tr.Spring != nil {
					for _, c := range tr.Spring.Colliders {
						resolveID(c.Object)
					}
				}
			case TrackStretch:
				resolveID(tr.Object)
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				resolveID(cl.Target)
				resolveID(cl.Path)
				resolveID(cl.Parent)
			}
		}
		for id := range s3.PhysicsBodies {
			resolveID(id)
		}
	}

	// Configure default projection settings.
	p.aspect3D = defaultAspect3D
	if s3 != nil && s3.Aspect > 0 && !math.IsNaN(float64(s3.Aspect)) && !math.IsInf(float64(s3.Aspect), 0) {
		p.aspect3D = s3.Aspect
	} else if s3 != nil && s3.GameplayCamera != nil {
		if a := s3.GameplayCamera().Projection.Aspect; a > 0 && !math.IsNaN(float64(a)) && !math.IsInf(float64(a), 0) {
			p.aspect3D = a
		}
	}
	p.near3D = defaultNear3D
	if s3 != nil && s3.Near > 0 && !math.IsNaN(float64(s3.Near)) && !math.IsInf(float64(s3.Near), 0) {
		p.near3D = s3.Near
	}
	p.far3D = defaultFar3D
	if s3 != nil && s3.Far > p.near3D && !math.IsNaN(float64(s3.Far)) && !math.IsInf(float64(s3.Far), 0) {
		p.far3D = s3.Far
	}
	if p.far3D <= p.near3D {
		p.far3D = p.near3D + defaultFar3D
	}

	// Snapshot initial 3D camera.
	p.initCam3D = *scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(defaultFOVDeg3D), p.aspect3D, p.near3D, p.far3D)
	if s3 != nil && s3.GameplayCamera != nil {
		p.initCam3D = s3.GameplayCamera()
		p.hadCam3D = true
	} else if s3 != nil && s3.Built != nil {
		if c, ok := s3.Built.ActiveCameraObject(); ok {
			p.initCam3D = *c.SceneCamera(p.aspect3D)
			p.hadCam3D = true
			p.baseCam3DID = c.Object
		}
	} else if doc3D != nil {
		if o := activeDocCameraObject(doc3D); o != nil {
			p.initCam3D = p.camera3DFromDoc(o)
			p.hadCam3D = true
			p.baseCam3DID = o.ID
		}
	}
	p.curCam3D = p.initCam3D

	hasScene3D := doc3D != nil || (s3 != nil && (s3.Built != nil || s3.Node != nil))

	// Validate 3D targets, cameras, paths, and snapshot initial animation states.
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		switch tr.Kind {
		case TrackActor:
			if hasScene3D && !p.hasObject3D(tr.Target) {
				return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d: 3D scene has no actor object %q", ti, tr.Target))
			}
			if _, ok := p.initActors3D[tr.Target]; !ok {
				p.initActors3D[tr.Target] = untrackedActorPose3D()
				p.curActors3D[tr.Target] = untrackedActorPose3D()
			}
			var sm *anim3d.StateMachine
			var g *anim3d.Graph
			if s3 != nil {
				if s3.StateMachine != nil {
					sm = s3.StateMachine(tr.Target)
				}
				if sm == nil && s3.Graph != nil {
					g = s3.Graph(tr.Target)
				}
			}
			switch {
			case sm != nil:
				p.initAnimStates[tr.Target] = sm.CurrentState()
			case g != nil:
				p.initAnimStates[tr.Target] = g.CurrentState()
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				if cl.Action == ActionMove3D && cl.Path != "" {
					if err := p.ensurePath3D(ti, ci, cl.Path); err != nil {
						return err
					}
				}
				if err := p.checkActorState3D(ti, ci, tr.Target, cl, sm, g); err != nil {
					return err
				}
			}
		case TrackCamera:
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				if cl.Target != "" && hasScene3D && !p.hasObject3D(cl.Target) {
					return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d: 3D scene has no camera target %q", ti, ci, cl.Target))
				}
				if cl.Action == ActionUseCamera {
					if hasScene3D && !p.hasCamera3DObject(cl.Target) {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d (%s): scene object %q is not a 3D camera", ti, ci, clipLabelForErr(cl, ci), cl.Target))
					}
				}
				if cl.Action == ActionDolly {
					if err := p.ensurePath3D(ti, ci, cl.Path); err != nil {
						return err
					}
				}
			}
		case TrackIK:
			if err := p.initIKTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		case TrackAim:
			if err := p.initAimTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		case TrackSplineIK:
			if err := p.initSplineIKTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		case TrackRagdoll:
			if err := p.initRagdollTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		case TrackCopy:
			if err := p.initCopyTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		case TrackParent:
			if err := p.initParentTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		case TrackSpring:
			if err := p.initSpringTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		case TrackSimulation:
			if err := p.initSimulationTrack(ti, tr); err != nil {
				return err
			}
		case TrackStretch:
			if err := p.initStretchTrack(ti, tr, hasScene3D); err != nil {
				return err
			}
		}
	}
	return nil
}

func firstDimensionMismatchError(c Cutscene, sceneIs3D bool) error {
	for ti := range c.Tracks {
		tr := &c.Tracks[ti]
		if !sceneIs3D && (tr.Kind == TrackIK || tr.Kind == TrackAim || tr.Kind == TrackSplineIK || tr.Kind == TrackRagdoll || tr.Kind == TrackCopy || tr.Kind == TrackParent || tr.Kind == TrackSpring || tr.Kind == TrackSimulation || tr.Kind == TrackStretch) {
			return timelineFieldError(loaderr.Path("tracks", ti, "kind"), fmt.Sprintf("cutscene: track %d (%s): %s tracks are not valid in a 2D scene", ti, tr.Kind, tr.Kind))
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			if sceneIs3D && cl.Action.Is2DOnly() {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "action"), fmt.Sprintf("cutscene: track %d clip %d (%s): 2D action %q is not valid in a 3D scene", ti, ci, clipLabelForErr(cl, ci), cl.Action))
			}
			if !sceneIs3D && cl.Action.Is3DOnly() {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "action"), fmt.Sprintf("cutscene: track %d clip %d (%s): 3D action %q is not valid in a 2D scene", ti, ci, clipLabelForErr(cl, ci), cl.Action))
			}
			if !sceneIs3D && cl.Particles3D != "" {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "particles3d"), fmt.Sprintf("cutscene: track %d clip %d (%s): particles3d clip is not valid in a 2D scene", ti, ci, clipLabelForErr(cl, ci)))
			}
		}
	}
	return timelineFieldError("tracks", "cutscene: cutscene action dimension does not match scene")
}

func first3DVersionError(c Cutscene, version int) error {
	for ti := range c.Tracks {
		tr := &c.Tracks[ti]
		if tr.Kind == TrackIK || tr.Kind == TrackAim || tr.Kind == TrackSplineIK || tr.Kind == TrackRagdoll || tr.Kind == TrackCopy || tr.Kind == TrackParent || tr.Kind == TrackSpring || tr.Kind == TrackSimulation || tr.Kind == TrackStretch {
			return timelineFieldError(loaderr.Path("tracks", ti, "kind"), fmt.Sprintf("cutscene: track %d (%s): %s tracks require a version 4+ 3D scene, got scene version %d", ti, tr.Kind, tr.Kind, version))
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			if cl.Action.Is3DOnly() {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "action"), fmt.Sprintf("cutscene: track %d clip %d (%s): 3D action %q requires a version 4+ 3D scene, got scene version %d", ti, ci, clipLabelForErr(cl, ci), cl.Action, version))
			}
			if cl.Particles3D != "" {
				return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "particles3d"), fmt.Sprintf("cutscene: track %d clip %d (%s): particles3d clip requires a version 4+ 3D scene, got scene version %d", ti, ci, clipLabelForErr(cl, ci), version))
			}
		}
	}
	return timelineFieldError("tracks", fmt.Sprintf("cutscene: 3D cutscene requires a version 4+ 3D scene, got version %d", version))
}

func (p *TimelinePlayer) registerNode3D(id string, n *scene3d.Node) {
	p.nodes3D[id] = n
	p.initNodes3D[id] = n.Local
	var yaw float32
	if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok && o != nil {
		if _, exists := p.docObjects[id]; !exists {
			p.docObjects[id] = o
			p.initDoc3D[id] = newDocPose3D(o)
		}
		yaw = clampLimitFloat(o.Limits, "rotY", o.RotY)
	} else {
		yaw = yawFromQuat(n.Local.Rot)
	}
	pose := actorPose3D{pos: n.Local.Pos, yaw: yaw, rot: n.Local.Rot, scale: n.Local.Scale}
	p.initActors3D[id] = pose
	p.curActors3D[id] = pose
}

func (p *TimelinePlayer) hasObject3D(id string) bool {
	if p.nodes3D[id] != nil || p.docObjects[id] != nil || p.cameras3D[id] != nil {
		return true
	}
	return false
}

func (p *TimelinePlayer) hasCamera3DObject(id string) bool {
	if p.cameras3D[id] != nil {
		return true
	}
	if o := p.docObjects[id]; o != nil && o.Camera != nil {
		return true
	}
	return false
}

func (p *TimelinePlayer) ensurePath3D(ti, ci int, pathID string) error {
	if _, ok := p.paths3D[pathID]; ok {
		return nil
	}
	var pathDoc *sceneformat.Path3DDoc
	if o := p.docObjects[pathID]; o != nil {
		pathDoc = o.Path3D
	}
	if pathDoc == nil {
		if n := p.nodes3D[pathID]; n != nil {
			if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok && o != nil {
				pathDoc = o.Path3D
			}
		}
	}
	if pathDoc == nil {
		return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "path"), fmt.Sprintf("cutscene: track %d clip %d: scene has no Path3D object %q", ti, ci, pathID))
	}
	xform := p.objectWorldMatrix3D(pathID)
	curve, err := newPath3DCurve(pathDoc, xform)
	if err != nil {
		return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "clips", ci, "path"), fmt.Sprintf("cutscene: track %d clip %d: path %q: %v", ti, ci, pathID, err), err)
	}
	p.paths3D[pathID] = curve
	return nil
}

func (p *TimelinePlayer) objectWorldTransform3D(id string) math3d.Transform {
	if n := p.nodes3D[id]; n != nil {
		return n.WorldTransform()
	}
	return p.docWorldTransform3D(id)
}

func (p *TimelinePlayer) objectWorldMatrix3D(id string) math3d.Mat4 {
	if n := p.nodes3D[id]; n != nil {
		return n.WorldMatrix()
	}
	return p.docWorldTransform3D(id).ToMat4()
}

func (p *TimelinePlayer) docWorldTransform3D(id string) math3d.Transform {
	o := p.docObjects[id]
	if o == nil {
		return math3d.TransformIdentity()
	}
	var chain []*sceneformat.ObjectDoc
	for cur := o; cur != nil; cur = p.docParents[cur.ID] {
		chain = append(chain, cur)
	}
	world := math3d.TransformIdentity()
	for i := len(chain) - 1; i >= 0; i-- {
		world = world.Mul(sceneformat.ObjectLocalTransform3D(chain[i]))
	}
	return world
}

// activeDocCameraObject returns the object whose 3D camera doc is current, or the first camera object when none is current, or nil when doc has no 3D camera.
func activeDocCameraObject(doc *sceneformat.SceneDoc) *sceneformat.ObjectDoc {
	var first *sceneformat.ObjectDoc
	var current *sceneformat.ObjectDoc
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.Camera != nil {
				if o.Camera.Current && current == nil {
					current = o
				}
				if first == nil {
					first = o
				}
			}
			return true
		})
	}
	if current != nil {
		return current
	}
	return first
}

func (p *TimelinePlayer) camera3DFromDoc(o *sceneformat.ObjectDoc) scene3d.Camera {
	doc := o.Camera
	near := doc.EffectiveNear()
	far := doc.EffectiveFar()
	var cam *scene3d.Camera
	if doc.EffectiveProjection() == sceneformat.ProjectionOrthographic {
		cam = scene3d.NewOrthographicCamera(math3d.Vec3Zero(), doc.EffectiveOrthoHeight(), p.aspect3D, near, far)
	} else {
		cam = scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(doc.FOVYDegrees(p.aspect3D)), p.aspect3D, near, far)
	}
	cam.Projection.ShiftX = doc.EffectiveShiftX()
	cam.Projection.ShiftY = doc.EffectiveShiftY()
	if n := p.nodes3D[o.ID]; n != nil {
		cam.SyncFromNode(n)
	} else {
		wt := p.docWorldTransform3D(o.ID)
		cam.Pos = wt.Pos
		cam.Rot = wt.Rot
	}
	return *cam
}

// Camera3D returns the 3D camera at the current timeline position (after applying Cutscene.BlendOut when in the blend-out window) and whether the timeline has a 3D camera pose.
func (p *TimelinePlayer) Camera3D() (scene3d.Camera, bool) {
	if !p.mode3D {
		return scene3d.Camera{}, false
	}
	return p.curCam3D, p.hasCam3DPose || p.hadCam3D
}

// ActorPose3D returns the current 3D position and yaw (radians around +Y, 0 faces -Z) of actorID and whether it is tracked in 3D.
func (p *TimelinePlayer) ActorPose3D(actorID string) (pos math3d.Vec3, yaw float32, ok bool) {
	if !p.mode3D {
		return math3d.Vec3{}, 0, false
	}
	v, ok := p.curActors3D[actorID]
	return v.pos, v.yaw, ok
}

func (p *TimelinePlayer) applyPose3D(at time.Duration, notify bool, gen uint64, fromSeek bool) {
	// 0. Evaluate simulation tracks first so actor, animation, activation, driver, parent, constraint, IK and spring tracks overwrite physics poses on the same object, and camera tracks see live simulated bodies.
	p.evalSimulations(at)

	// 1. Evaluate 3D actors next so animations, aim, ik and camera tracks see live actor poses.
	for _, id := range p.actorOrder {
		pose, state, crossfade := p.evalActor3D(id, at)
		p.curActors3D[id] = pose
		p.writeActor3D(id, pose)
		if prev := p.actorStates[id]; prev != state {
			p.actorStates[id] = state
			p.applyActorAnim3D(id, state, crossfade)
			if notify && p.target.OnActorState != nil {
				p.target.OnActorState(id, state)
				if p.poseGen != gen {
					return
				}
			}
		}
	}

	// 2. Evaluate animation tracks over the actor poses, then lip-sync over morph drawables, then activation tracks, so camera tracks see the animated nodes.
	alphaWritten := p.evalAnimations(at)
	p.evalLipSync(at, p.stepDT, fromSeek, notify)
	if p.poseGen != gen {
		return
	}
	p.evalActivations(at, notify, alphaWritten)
	if p.poseGen != gen {
		return
	}

	// 2a. Driver tracks in dependency order over actors, animations and activations, so parent, constraint, stretch, ik and camera tracks see the driven objects.
	if !p.evalDriverTracks(at) || p.poseGen != gen {
		return
	}

	// 2b. Parent tracks in file order over actors, animations and activations, so ragdoll, copy, aim, stretch, ik, splineik, spring and camera tracks see carried objects.
	p.evalParent(at)

	// 2c. Ragdoll tracks in file order after animations, activations, drivers and parents, before copy, aim, stretch, ik, splineik, spring and camera tracks.
	if !p.evalRagdolls(at, true) || p.poseGen != gen {
		return
	}

	// 2d. Copy and aim tracks in one file-ordered pass, then stretch, ik, splineik and spring tracks in file order, over what actors, animations, activations, parent and ragdoll tracks left, so IK, springs and cameras see the posed and stretched objects.
	p.evalConstraints(at)
	p.evalStretch(at)
	p.evalIK(at)
	p.evalSplineIK(at)
	p.evalSpring()

	// 2e. Enforce per-object transform limits as the final pose step before cameras, then notify OnActorPose3D with the clamped poses.
	p.applyLimits3D()
	if p.target.Scene3D != nil && p.target.Scene3D.OnActorPose3D != nil {
		for _, id := range p.actorOrder {
			pose := p.curActors3D[id]
			p.target.Scene3D.OnActorPose3D(id, pose.pos, pose.yaw)
			if p.poseGen != gen {
				return
			}
		}
	}

	// 3. Evaluate 3D camera tracks and optional BlendOut.
	if len(p.camTracks) > 0 || p.baseCam3DAnimated || (p.c.BlendOut > 0 && p.hadCam3D) {
		cam := p.evalCamera3D(at)
		p.curCam3D = cam
		p.hasCam3DPose = true
	}

	// 4. Evaluate dialogue tracks.
	dl := p.evalDialogue(at)
	if dl != p.dialogue {
		p.dialogue = dl
		if notify && p.target.OnDialogue != nil {
			p.target.OnDialogue(dl)
		}
	}
}

func (p *TimelinePlayer) evalActor3D(id string, at time.Duration) (actorPose3D, string, time.Duration) {
	pose := p.initActors3D[id]
	tr := p.actorTracks[id]
	if tr == nil {
		return pose, "", 0
	}
	activeState := ""
	var activeCrossfade time.Duration
	for i := range tr.Clips {
		cl := &tr.Clips[i]
		start := time.Duration(cl.Start)
		dur := time.Duration(cl.Duration)
		end := start + dur
		if at < start {
			break
		}
		u := 1.0
		if at < end && dur > 0 {
			u = float64(at-start) / float64(dur)
		}
		active := at >= start && (at < end || (at == p.length && end == p.length))
		switch cl.Action {
		case ActionState:
			if active {
				activeState = cl.State
				activeCrossfade = time.Duration(cl.Crossfade)
			}
		case ActionMove3D:
			e := cl.Easing.At(u)
			startPos := pose.pos
			startYaw := pose.yaw
			newPos := startPos
			var autoDir math3d.Vec3
			var curve *path3DCurve
			var pe float32
			if cl.Path != "" {
				curve = p.paths3D[cl.Path]
				pe = pathProgress(e)
				newPos = curve.Point(pe)
				autoDir = curve.Tangent(pe)
			} else if cl.ToPos != nil {
				from := startPos
				if cl.FromPos != nil {
					from = vec3FromArr(*cl.FromPos)
				}
				to := vec3FromArr(*cl.ToPos)
				newPos = from.Lerp(to, float32(e))
				autoDir = to.Sub(from)
			}
			next := pose
			next.pos = newPos
			next.moved = true
			if cl.Orient == "level" || cl.Orient == "tangent" {
				if cl.Orient == "tangent" {
					next.rot = curve.Frame(pe).Rotation()
				} else if autoDir.LenSq() > 1e-8 {
					next.rot = math3d.LookRotation(autoDir, math3d.Vec3Up())
				}
				next.yaw = yawFromQuat(next.rot)
				next.rotKeyed = true
			} else if cl.ToRot != nil {
				from := pose.rot
				if cl.FromRot != nil {
					from = sceneRotDegToQuat(*cl.FromRot)
				}
				next.rot = from.Slerp(sceneRotDegToQuat(*cl.ToRot), float32(e))
				next.yaw = yawFromQuat(next.rot)
				next.rotKeyed = true
			} else {
				newYaw := startYaw
				if cl.ToYaw != nil {
					fromYaw := startYaw
					if cl.FromYaw != nil {
						fromYaw = math3d.DegToRad(*cl.FromYaw)
					}
					toYaw := math3d.DegToRad(*cl.ToYaw)
					newYaw = lerpAngleRad(fromYaw, toYaw, e)
				} else if y, ok := yawFromDirXZ(autoDir); ok {
					newYaw = y
				}
				// Turn the current rotation around +Y by the yaw change instead of replacing it, so authored pitch and roll survive.
				next.rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), newYaw-startYaw).Mul(pose.rot).Norm()
				next.yaw = newYaw
			}
			if cl.ToScale != nil {
				from := pose.scale
				if cl.FromScale != nil {
					from = vec3FromArr(*cl.FromScale)
				}
				to := vec3FromArr(*cl.ToScale)
				next.scale = from.Lerp(to, float32(e))
				if e < 0 || e > 1 {
					// An overshooting easing must not carry a scale through zero and mirror the mesh: floor each component at zero, or at the smaller endpoint when an endpoint is authored negative.
					next.scale = next.scale.Max(from.Min(to).Min(math3d.Vec3{}))
				}
				next.scaleKeyed = true
			}
			pose = next
			if active && cl.State != "" {
				activeState = cl.State
				activeCrossfade = time.Duration(cl.Crossfade)
			}
		}
	}
	return pose, activeState, activeCrossfade
}

func (p *TimelinePlayer) writeActor3D(id string, pose actorPose3D) {
	if !pose.moved {
		if p.sim != nil && p.sim.boundIDs[id] {
			return
		}
		if n := p.nodes3D[id]; n != nil {
			if initTr, ok := p.initNodes3D[id]; ok {
				n.Local = initTr
			}
		}
		if o := p.docObjects[id]; o != nil {
			if initD, ok := p.initDoc3D[id]; ok {
				initD.restore(o)
			}
		}
		return
	}
	if n := p.nodes3D[id]; n != nil {
		n.Local.Pos = pose.pos
		n.Local.Rot = pose.rot
		n.Local.Scale = pose.scale
	}
	if o := p.docObjects[id]; o != nil {
		initD, hasInit := p.initDoc3D[id]
		o.X = pose.pos.X
		o.Y = pose.pos.Y
		o.PosZ = pose.pos.Z
		if pose.rotKeyed {
			o.RotX, o.RotY, o.RotZ = sceneRotFromQuat(pose.rot)
		} else {
			// Only the heading changed: keep the authored rotX and rotZ and write the yaw, as before toRot existed.
			if hasInit {
				o.RotX, o.RotZ = initD.rotX, initD.rotZ
			}
			o.RotY = pose.yaw
		}
		if pose.scaleKeyed {
			sx, sy, sz := pose.scale.X, pose.scale.Y, pose.scale.Z
			o.ScaleX, o.ScaleY, o.ScaleZ = &sx, &sy, &sz
		} else if hasInit {
			o.ScaleX, o.ScaleY, o.ScaleZ = initD.scaleX, initD.scaleY, initD.scaleZ
		}
	}
}

// fixActorState3D is the fix for a 3D actor state clip that no state machine or graph can play.
const fixActorState3D = "pass Scene3DTarget.StateMachine or Scene3DTarget.Graph that resolves this actor, handle the state in TimelineTarget.OnActorState, or play the model's glTF clips with an animation track instead"

// checkActorState3D returns an error for the state an actor "state" clip, or a "move3d" clip's state field, plays when nothing would play it: the actor has no state machine or graph and OnActorState is nil, or its machine or graph has no such state. Without it the clip would do nothing, silently.
func (p *TimelinePlayer) checkActorState3D(ti, ci int, actor string, cl *Clip, sm *anim3d.StateMachine, g *anim3d.Graph) error {
	if (cl.Action != ActionState && cl.Action != ActionMove3D) || cl.State == "" {
		return nil
	}
	field := loaderr.Path("tracks", ti, "clips", ci, "state")
	switch {
	case sm != nil:
		if !sm.HasState(cl.State) {
			return loaderr.Errorf(field, "use a state the actor's state machine defines, or add the state to it", "cutscene: track %d clip %d (%s): the state machine of actor %q has no state %q", ti, ci, clipLabelForErr(cl, ci), actor, cl.State)
		}
	case g != nil:
		if !g.HasState(cl.State) {
			return loaderr.Errorf(field, "use a state one of the actor's animation graph layers defines, or add the state to it", "cutscene: track %d clip %d (%s): the animation graph of actor %q has no state %q", ti, ci, clipLabelForErr(cl, ci), actor, cl.State)
		}
	case p.target.OnActorState == nil:
		return loaderr.Errorf(field, fixActorState3D, "cutscene: track %d clip %d (%s): state %q of 3D actor %q would not play: no StateMachine or Graph resolves the actor and OnActorState is nil", ti, ci, clipLabelForErr(cl, ci), cl.State, actor)
	}
	return nil
}

func (p *TimelinePlayer) applyActorAnim3D(id, state string, crossfade time.Duration) {
	s3 := p.target.Scene3D
	if s3 == nil {
		return
	}
	targetState := state
	blend := crossfade
	if targetState == "" {
		targetState = p.initAnimStates[id]
		blend = 0
	}
	if targetState == "" {
		return
	}
	if s3.StateMachine != nil {
		if sm := s3.StateMachine(id); sm != nil {
			sm.SetState(targetState, blend)
			return
		}
	}
	if s3.Graph != nil {
		if g := s3.Graph(id); g != nil {
			if res := g.Resource(); res != nil {
				for _, layer := range res.Root.Layers {
					if sm := g.Machine(layer.Name); sm != nil && sm.SetState(targetState, blend) {
						return
					}
				}
			}
			g.Travel(targetState)
		}
	}
}

func (p *TimelinePlayer) worldPos3DAt(id string, at, posedAt time.Duration) math3d.Vec3 {
	if at == posedAt && p.hasTransform3D(id) {
		return p.worldMatrix3D(id).TransformPoint(math3d.Vec3Zero())
	}
	if p.isAffectedBySimulationTrack(id) || p.isAffectedByParentTrack(id) || p.isAffectedByRagdollTrack(id) || p.isAffectedByCopyTrack(id) || p.isAffectedByDriverTrack(id) {
		return p.worldPos3DAtTime(id, at)
	}
	if tr := p.actorTracks[id]; tr != nil {
		pose, _, _ := p.evalActor3D(id, at)
		if o := p.docObjects[id]; o != nil && len(o.Limits) > 0 {
			pose.pos = clampVec3Limits(o.Limits, pose.pos)
		}
		if n := p.nodes3D[id]; n != nil && n.Parent() != nil {
			return n.Parent().WorldMatrix().TransformPoint(pose.pos)
		}
		if parent := p.docParents[id]; parent != nil {
			return p.docWorldMatrix3D(parent.ID).TransformPoint(pose.pos)
		}
		return pose.pos
	}
	if p.hasTransform3D(id) {
		return p.worldMatrix3D(id).TransformPoint(math3d.Vec3Zero())
	}
	if pose, ok := p.curActors3D[id]; ok {
		return pose.pos
	}
	return math3d.Vec3Zero()
}

func (p *TimelinePlayer) defaultProjection3D(base scene3d.Projection, fovDeg, focalLength, sensorWidth, sensorHeight *float32, sensorFit scene3d.SensorFit) scene3d.Projection {
	proj := base
	proj.Kind = scene3d.ProjectionPerspective
	if proj.Aspect <= 0 {
		proj.Aspect = p.aspect3D
	}
	if proj.Near <= 0 {
		proj.Near = p.near3D
	}
	if proj.Far <= proj.Near {
		proj.Far = p.far3D
		if proj.Far <= proj.Near {
			proj.Far = proj.Near + defaultFar3D
		}
	}
	if focalLength != nil {
		sw, sh := float32(36), float32(24)
		if sensorWidth != nil {
			sw = *sensorWidth
		}
		if sensorHeight != nil {
			sh = *sensorHeight
		}
		proj.FOVY = scene3d.FOVYFromFocalLength(*focalLength, sw, sh, sensorFit, proj.Aspect)
	} else if fovDeg != nil {
		proj.FOVY = math3d.DegToRad(*fovDeg)
	} else if proj.FOVY <= 0 {
		proj.FOVY = math3d.DegToRad(defaultFOVDeg3D)
	}
	return proj
}

func (p *TimelinePlayer) evalCamera3D(at time.Duration) scene3d.Camera {
	cam := p.initCam3D
	if p.baseCam3DAnimated {
		cam.Projection = p.baseCam3DProjection()
	}
	for _, tr := range p.camTracks {
		for i := range tr.Clips {
			cl := &tr.Clips[i]
			start := time.Duration(cl.Start)
			dur := time.Duration(cl.Duration)
			end := start + dur
			if at < start {
				break
			}
			evalT := min(at, end)
			u := 1.0
			if at < end && dur > 0 {
				u = float64(at-start) / float64(dur)
			}
			e := cl.Easing.At(u)
			switch cl.Action {
			case ActionShot:
				cam.Pos = vec3FromArr(*cl.Pos)
				cam.Projection = p.defaultProjection3D(cam.Projection, cl.FOV, cl.FocalLength, cl.SensorWidth, cl.SensorHeight, cl.SensorFit)
				switch {
				case cl.Euler != nil:
					cam.Rot = eulerDegToQuat(*cl.Euler)
				case cl.LookAt != nil:
					cam.LookAt(vec3FromArr(*cl.LookAt), math3d.Vec3Up())
				case cl.Target != "":
					look := p.worldPos3DAt(cl.Target, evalT, at).Add(vec3Opt(cl.Offset))
					cam.LookAt(look, math3d.Vec3Up())
				}
			case ActionMove:
				startCam := cam
				startCam.Projection = p.defaultProjection3D(cam.Projection, cl.FromFOV, cl.FromFocalLength, cl.SensorWidth, cl.SensorHeight, cl.SensorFit)
				if cl.FromPos != nil {
					startCam.Pos = vec3FromArr(*cl.FromPos)
				}
				switch {
				case cl.FromEuler != nil:
					startCam.Rot = eulerDegToQuat(*cl.FromEuler)
				case cl.FromLookAt != nil:
					startCam.LookAt(vec3FromArr(*cl.FromLookAt), math3d.Vec3Up())
				case cl.Target != "" && cl.FromPos != nil:
					lookStart := p.worldPos3DAt(cl.Target, start, at).Add(vec3Opt(cl.Offset))
					startCam.LookAt(lookStart, math3d.Vec3Up())
				}

				endCam := startCam
				endCam.Projection = p.defaultProjection3D(startCam.Projection, cl.FOV, cl.FocalLength, cl.SensorWidth, cl.SensorHeight, cl.SensorFit)
				if cl.ToPos != nil {
					endCam.Pos = vec3FromArr(*cl.ToPos)
				}
				switch {
				case cl.ToEuler != nil:
					endCam.Rot = eulerDegToQuat(*cl.ToEuler)
				case cl.ToLookAt != nil:
					endCam.LookAt(vec3FromArr(*cl.ToLookAt), math3d.Vec3Up())
				case cl.Target != "":
					lookEnd := p.worldPos3DAt(cl.Target, evalT, at).Add(vec3Opt(cl.Offset))
					endCam.LookAt(lookEnd, math3d.Vec3Up())
				}
				cam = startCam.Lerp(&endCam, float32(e))
				if e < 0 || e > 1 {
					// An overshooting easing must keep the field of view a valid angle: hold it inside (minEasedFOV, 180 degrees - minEasedFOV), widened to the endpoints when they lie outside that range.
					lo := min(startCam.Projection.FOVY, endCam.Projection.FOVY, math3d.DegToRad(minEasedFOVDeg))
					hi := max(startCam.Projection.FOVY, endCam.Projection.FOVY, math3d.DegToRad(180-minEasedFOVDeg))
					cam.Projection.FOVY = math3d.Clamp(cam.Projection.FOVY, lo, hi)
				}
			case ActionOrbit:
				var center math3d.Vec3
				if cl.LookAt != nil {
					center = vec3FromArr(*cl.LookAt)
				} else {
					center = p.worldPos3DAt(cl.Target, evalT, at).Add(vec3Opt(cl.Offset))
				}
				startDeg := float32(0)
				if cl.StartAngle != nil {
					startDeg = *cl.StartAngle
				}
				angleRad := math3d.DegToRad(lerpEased(startDeg, *cl.EndAngle, e))
				height := float32(0)
				if cl.Height != nil {
					height = *cl.Height
				}
				sinA, cosA := math.Sincos(float64(angleRad))
				radius := *cl.Radius
				cam.Pos = center.Add(math3d.Vec3{
					X: radius * float32(sinA),
					Y: height,
					Z: radius * float32(cosA),
				})
				cam.LookAt(center, math3d.Vec3Up())
				cam.Projection = p.defaultProjection3D(cam.Projection, cl.FOV, cl.FocalLength, cl.SensorWidth, cl.SensorHeight, cl.SensorFit)
			case ActionDolly:
				curve := p.paths3D[cl.Path]
				pe := pathProgress(e)
				cam.Pos = curve.Point(pe)
				switch {
				case cl.Orient == "tangent":
					cam.Rot = curve.Frame(pe).Rotation()
				case cl.Target != "":
					look := p.worldPos3DAt(cl.Target, evalT, at).Add(vec3Opt(cl.Offset))
					cam.LookAt(look, math3d.Vec3Up())
				case cl.LookAt != nil:
					cam.LookAt(vec3FromArr(*cl.LookAt), math3d.Vec3Up())
				default:
					if tan := curve.Tangent(pe); tan.LenSq() > 1e-8 {
						cam.Rot = math3d.LookRotation(tan, math3d.Vec3Up())
					}
				}
				cam.Projection = p.defaultProjection3D(cam.Projection, cl.FOV, cl.FocalLength, cl.SensorWidth, cl.SensorHeight, cl.SensorFit)
			case ActionUseCamera:
				if sc := p.cameras3D[cl.Target]; sc != nil {
					if built := sc.SceneCamera(p.aspect3D); built != nil {
						cam = *built
					}
				} else if o := p.docObjects[cl.Target]; o != nil && o.Camera != nil {
					cam = p.camera3DFromDoc(o)
				}
				if cl.FOV != nil && cam.Projection.Kind == scene3d.ProjectionPerspective {
					cam.Projection.FOVY = math3d.DegToRad(*cl.FOV)
				}
				if cl.FocalLength != nil && cam.Projection.Kind == scene3d.ProjectionPerspective {
					sw, sh := float32(36), float32(24)
					if cl.SensorWidth != nil {
						sw = *cl.SensorWidth
					}
					if cl.SensorHeight != nil {
						sh = *cl.SensorHeight
					}
					aspect := cam.Projection.Aspect
					if aspect <= 0 {
						aspect = p.aspect3D
					}
					cam.Projection.FOVY = scene3d.FOVYFromFocalLength(*cl.FocalLength, sw, sh, cl.SensorFit, aspect)
				}
			}
		}
	}

	// Shake clips layer over the resolved camera pose in a second pass so track order cannot replace them.
	shakeScale := 1.0
	if p.target.Director != nil {
		shakeScale = p.target.Director.ImpulseScale()
	}
	for _, tr := range p.camTracks {
		for i := range tr.Clips {
			cl := &tr.Clips[i]
			if cl.Action != ActionShake {
				continue
			}
			start, dur := time.Duration(cl.Start), time.Duration(cl.Duration)
			if at < start || at >= start+dur {
				continue
			}
			pos, rot := sampleShake(cl, at-start, shakeScale)
			cam.Pos = cam.Pos.Add(pos)
			cam.Rot = cam.Rot.Mul(math3d.QuatFromEuler(rot.X, rot.Y, rot.Z)).Norm()
		}
	}

	blendOut := time.Duration(p.c.BlendOut)
	if blendOut > 0 && at > p.length-blendOut {
		alpha := float32(float64(at-(p.length-blendOut)) / float64(blendOut))
		if alpha < 0 {
			alpha = 0
		} else if alpha > 1 {
			alpha = 1
		}
		gameplayCam := p.initCam3D
		if p.target.Scene3D != nil && p.target.Scene3D.GameplayCamera != nil {
			gameplayCam = p.target.Scene3D.GameplayCamera()
		} else if p.target.Director != nil {
			if next := p.target.Director.NextActive(p.dirVCam); next != nil {
				gameplayCam = next.Pose3D()
			}
		}
		cam = cam.Lerp(&gameplayCam, alpha)
	}
	cam.Rot = cam.Rot.Norm()
	return cam
}

// sampleShake returns the world-space position offset and the local pitch, yaw and roll offset (radians) of shake clip cl at local time into the clip. Strength decays linearly with decay per second, and the clip's easing fades the shake out over its duration (1 - easing(u)), so the offset reaches zero at the clip's end. scale multiplies the amplitude, for example a Director's reduced-motion impulse scale.
func sampleShake(cl *Clip, local time.Duration, scale float64) (pos, rot math3d.Vec3) {
	profile := camera.DefaultImpulseProfile()
	if cl.ShakePosAmplitude != nil {
		profile.PositionAmplitude = vec3FromArr(*cl.ShakePosAmplitude)
	}
	if cl.ShakeRotAmplitude != nil {
		a := *cl.ShakeRotAmplitude
		profile.RotationAmplitude = math3d.Vec3{X: math3d.DegToRad(a[0]), Y: math3d.DegToRad(a[1]), Z: math3d.DegToRad(a[2])}
	}
	if cl.ShakeFrequency != nil {
		profile.Frequency = *cl.ShakeFrequency
	}
	strength, decay := 1.0, float64(profile.Decay)
	if cl.ShakeStrength != nil {
		strength = float64(*cl.ShakeStrength)
	}
	if cl.ShakeDecay != nil {
		decay = float64(*cl.ShakeDecay)
	}
	sec := local.Seconds()
	envelope := 1 - cl.Easing.At(float64(local)/float64(time.Duration(cl.Duration)))
	return camera.SampleImpulse(profile, cl.ShakeSeed, sec, strength-decay*sec, scale*envelope)
}

// baseCam3DProjection rebuilds the projection of the scene camera initCam3D was taken from, so camera.* animation curves on that camera reach the timeline's camera while its pose stays at initCam3D.
func (p *TimelinePlayer) baseCam3DProjection() scene3d.Projection {
	if c := p.cameras3D[p.baseCam3DID]; c != nil {
		return c.SceneCamera(p.aspect3D).Projection
	}
	return p.camera3DFromDoc(p.docObjects[p.baseCam3DID]).Projection
}

func (p *TimelinePlayer) reset3D() {
	p.resetRagdolls()
	p.restoreMaterials3D()
	for id, initTr := range p.initNodes3D {
		if n := p.nodes3D[id]; n != nil {
			n.Local = initTr
		}
	}
	for id, initD := range p.initDoc3D {
		if o := p.docObjects[id]; o != nil {
			initD.restore(o)
		}
	}
	p.resetSimulation()
	p.restoreMorphDrawables()
	for _, id := range p.actorOrder {
		initPose := p.initActors3D[id]
		p.curActors3D[id] = initPose
		if p.target.Scene3D != nil && p.target.Scene3D.OnActorPose3D != nil {
			p.target.Scene3D.OnActorPose3D(id, initPose.pos, initPose.yaw)
		}
		if p.actorStates[id] != "" {
			p.actorStates[id] = ""
			p.applyActorAnim3D(id, "", 0)
			if p.target.OnActorState != nil {
				p.target.OnActorState(id, "")
			}
		}
	}
	p.curCam3D = p.initCam3D
	p.hasCam3DPose = false
}

// lookupNode3D resolves id through Scene3DTarget.Node (when set, taking precedence) and then through Scene3DTarget.Built.Node (covering scene objects and "<objectID>/<nodeName>" / "<objectID>/#<nodeIndex>" glTF model node paths).
func (p *TimelinePlayer) lookupNode3D(id string) *scene3d.Node {
	if id == "" {
		return nil
	}
	s3 := p.target.Scene3D
	if s3 == nil {
		return nil
	}
	if s3.Node != nil {
		if n := s3.Node(id); n != nil {
			return n
		}
	}
	if s3.Built != nil {
		return s3.Built.Node(id)
	}
	return nil
}

// trackObject3D prepares id as an animation, activation, driver or custom target in 3D mode. It resolves the node through Scene3DTarget.Node (taking precedence) or Built.Node (including glTF model node paths), gives a node with no scene object a private ObjectDoc built from its local transform so animation and driver tracks see the same properties as on scene objects, and snapshots the object and the node's visibility for Reset.
func (p *TimelinePlayer) trackObject3D(id string) {
	if id == "" {
		return
	}
	if n := p.lookupNode3D(id); n != nil && n != p.nodes3D[id] {
		p.registerNode3D(id, n)
	}
	n := p.nodes3D[id]
	if n != nil {
		if p.initVisible3D == nil {
			p.initVisible3D = make(map[string]bool)
		}
		if _, ok := p.initVisible3D[id]; !ok {
			p.initVisible3D[id] = n.Visible
		}
	}
	o := p.docObjects[id]
	if o == nil && n != nil {
		o = objectDocFromTransform3D(id, p.initNodes3D[id])
		p.docObjects[id] = o
		if _, exists := p.initDoc3D[id]; !exists {
			p.initDoc3D[id] = newDocPose3D(o)
		}
	}
	if o != nil && p.initObjects[id] == nil {
		p.initObjects[id] = snapshotObjectDoc(o)
	}
	if c := p.cameras3D[id]; c != nil {
		snap := p.initObjects[id]
		if snap == nil {
			snap = &objectSnapshot{}
			p.initObjects[id] = snap
		}
		if snap.camera == nil {
			snap.camera = c.Doc.Clone()
		}
	}
}

// objectDocFromTransform3D returns an ObjectDoc whose 3D transform fields reproduce t under sceneformat.ObjectLocalTransform3D.
func objectDocFromTransform3D(id string, t math3d.Transform) *sceneformat.ObjectDoc {
	// ObjectLocalTransform3D builds Rz(z) * Ry(y) * Rx(x); its inverse is Rx(-x) * Ry(-y) * Rz(-z), the intrinsic XYZ rotation of the negated angles, so the conjugate's XYZ angles are the negated fixed-axis angles.
	x, y, z := t.Rot.Conj().ToEulerXYZ()
	sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
	return &sceneformat.ObjectDoc{
		ID:     id,
		X:      t.Pos.X,
		Y:      t.Pos.Y,
		PosZ:   t.Pos.Z,
		RotX:   -x,
		RotY:   -y,
		RotZ:   -z,
		ScaleX: &sx,
		ScaleY: &sy,
		ScaleZ: &sz,
	}
}

// Transform channels of a scene3d.Node that animation track properties write in 3D mode.
const (
	animNodePosX uint8 = 1 << iota
	animNodePosY
	animNodePosZ
	animNodeRot
	animNodeScaleX
	animNodeScaleY
	animNodeScaleZ
)

// snapshotMaterials3D captures the built Material of every 3D part belonging to id, and of each of its coarser LOD levels with a material of its own, on first touch, so Seek, Reset and non-held clips restore the scene's original surface exactly.
func (p *TimelinePlayer) snapshotMaterials3D(id string) []scenemodel.Material {
	if snaps, ok := p.initMaterials3D[id]; ok {
		return snaps
	}
	mats := p.materials3D[id]
	if len(mats) == 0 {
		return nil
	}
	snaps := make([]scenemodel.Material, len(mats))
	for i, m := range mats {
		snaps[i] = *m
	}
	p.initMaterials3D[id] = snaps
	p.materialTouchOrder = append(p.materialTouchOrder, id)
	return snaps
}

// restoreMaterials3D restores every snapshotted 3D object's materials (materials3D) to their built state in deterministic first-touch order.
func (p *TimelinePlayer) restoreMaterials3D() {
	for _, id := range p.materialTouchOrder {
		mats := p.materials3D[id]
		snaps := p.initMaterials3D[id]
		for i := range min(len(mats), len(snaps)) {
			*mats[i] = snaps[i]
		}
	}
}

// animNodeChannel maps an animation property to the node transform channel it drives, or 0 for properties written elsewhere (materials, lights, 2D rotation and origin, flips, components).
func animNodeChannel(property string) uint8 {
	switch property {
	case "x":
		return animNodePosX
	case "y":
		return animNodePosY
	case "posZ":
		return animNodePosZ
	case "rotX", "rotY", "rotZ":
		return animNodeRot
	case "scaleX":
		return animNodeScaleX
	case "scaleY":
		return animNodeScaleY
	case "scaleZ":
		return animNodeScaleZ
	}
	return 0
}

// writeAnimNode3D copies the animated channels of id's ObjectDoc onto its scene3d.Node. Rotation is rebuilt from the object's rotX, rotY and rotZ together, so an axis no clip animates keeps the object's value.
func (p *TimelinePlayer) writeAnimNode3D(id string, channels uint8) {
	n := p.nodes3D[id]
	o := p.docObjects[id]
	if n == nil || o == nil || channels == 0 {
		return
	}
	if channels&animNodePosX != 0 {
		n.Local.Pos.X = o.X
	}
	if channels&animNodePosY != 0 {
		n.Local.Pos.Y = o.Y
	}
	if channels&animNodePosZ != 0 {
		n.Local.Pos.Z = o.PosZ
	}
	if channels&animNodeRot != 0 {
		n.Local.Rot = sceneformat.ObjectLocalTransform3D(o).Rot
	}
	if channels&animNodeScaleX != 0 {
		n.Local.Scale.X = o.EffectiveScaleX()
	}
	if channels&animNodeScaleY != 0 {
		n.Local.Scale.Y = o.EffectiveScaleY()
	}
	if channels&animNodeScaleZ != 0 {
		n.Local.Scale.Z = o.EffectiveScaleZ()
	}
}
