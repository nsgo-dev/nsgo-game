package modstd

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// ModuleScene3D is the TSX import specifier for the standard 3D scene and camera mod module.
	ModuleScene3D = "game/scene3d"
	// CapScene3DRead grants 3D node lookups, transform reads, and BVH spatial queries.
	CapScene3DRead = "scene3d.read"
	// CapScene3DWrite grants 3D prefab spawning and node transform, visibility, enabled, and layer mutations.
	CapScene3DWrite = "scene3d.write"
	// CapCamera3DControl grants 3D camera inspection, positioning, lookAt, screenRay, and worldToScreen.
	CapCamera3DControl = "camera3d.control"
)

// Scene3DCapabilities returns the host capabilities declared by [ModuleScene3D].
func Scene3DCapabilities() []modding.HostCapability {
	return []modding.HostCapability{
		{Name: CapScene3DRead, Doc: "Look up 3D scene nodes, read transforms, and run BVH spatial queries."},
		{Name: CapScene3DWrite, Doc: "Spawn 3D prefabs and modify 3D node transforms, visibility, and layers."},
		{Name: CapCamera3DControl, Doc: "Inspect, position, aim, and project through the 3D scene camera."},
	}
}

// Spawn3DRequest describes a 3D prefab spawn requested by a mod via "game/scene3d".
type Spawn3DRequest struct {
	ModID    string
	Prefab   string
	Position math3d.Vec3
	Rotation math3d.Quat
	Scale    math3d.Vec3
	Parent   *scene3d.Node
	ParentID string
	Socket   string
	Props    map[string]any
}

// Spawn3DOptions configures a spawn3d call from JS.
// At most one of Rotation or Euler may be set; omitted Scale defaults to (1, 1, 1).
type Spawn3DOptions struct {
	Position *Vec3
	Rotation *Quat
	Euler    *EulerAngles
	Scale    *Vec3
	Parent   string
	Socket   string
	Props    map[string]any
}

// SceneNodeInfo summarizes a 3D scene node returned to JS.
type SceneNodeInfo struct {
	ID       string
	Name     string
	ParentID string
	Visible  bool
	Enabled  bool
	Layer    uint32
	Local    Transform3D
	World    Transform3D
	Tags     []string
}

// SceneRaycastOptions configures optional filtering for 3D scene BVH raycasts.
type SceneRaycastOptions struct {
	LayerMask   *float64
	MaxDistance *float64
}

// SceneRayHit describes one 3D scene BVH raycast hit returned to JS.
type SceneRayHit struct {
	NodeID        string
	NodeName      string
	Distance      float64
	Point         Vec3
	Normal        Vec3
	TriangleIndex int
}

// CameraInfo describes the current 3D camera pose returned to JS.
type CameraInfo struct {
	Position Vec3
	Rotation Quat
	Forward  Vec3
	Right    Vec3
	Up       Vec3
}

// Scene3DBindings configures the [ModuleScene3D] host module.
type Scene3DBindings struct {
	// Scene is the 3D scene exposed to mods.
	Scene *scene3d.Scene
	// Camera is the default 3D camera exposed under [CapCamera3DControl].
	Camera *scene3d.Camera
	// ActiveCamera, when non-nil, overrides Camera dynamically per call.
	ActiveCamera func() *scene3d.Camera
	// OnSpawn handles spawn3d requests from mods holding [CapScene3DWrite].
	// When nil, a default scene3d.Node named after the prefab is created, transformed,
	// attached to Parent/Socket (or Scene.Root()), and tagged with mod metadata attachments.
	// If OnSpawn returns a detached *scene3d.Node, it is automatically attached to Parent/Socket or Scene.Root().
	OnSpawn func(req Spawn3DRequest) (*scene3d.Node, error)
}

// Scene3D returns a capability-gated [modding.ModModule] exposing 3D scene graph,
// spawning, BVH query, and camera APIs under [ModuleScene3D].
func Scene3D(b Scene3DBindings) modding.ModModule {
	getScene := func() (*scene3d.Scene, error) {
		if b.Scene == nil {
			return nil, errors.New("modstd: game/scene3d scene is not bound")
		}
		return b.Scene, nil
	}
	getCamera := func() (*scene3d.Camera, error) {
		var cam *scene3d.Camera
		if b.ActiveCamera != nil {
			cam = b.ActiveCamera()
		} else {
			cam = b.Camera
		}
		if cam == nil {
			return nil, errors.New("modstd: game/scene3d camera is not bound")
		}
		return cam, nil
	}

	return modding.ModModule{
		Name:         ModuleScene3D,
		Capabilities: []string{CapScene3DRead, CapScene3DWrite, CapCamera3DControl},
		Doc:          "3D scene graph spawning, node lookup, local/world TRS transforms, visibility/layer toggles, BVH spatial queries, and camera control.",
		Funcs: map[string]any{
			"spawn3d": func(cx *core.Scope, prefab string, optsArg ...*Spawn3DOptions) (string, error) {
				api, err := requireCap(cx, CapScene3DWrite, ModuleScene3D, "spawn3d")
				if err != nil {
					return "", err
				}
				scene, err := getScene()
				if err != nil {
					return "", err
				}
				if len(optsArg) > 1 {
					return "", errors.New("modstd: scene3d.spawn3d accepts at most 2 arguments (prefab, opts)")
				}
				var opts *Spawn3DOptions
				if len(optsArg) == 1 {
					opts = optsArg[0]
				}
				if strings.TrimSpace(prefab) == "" {
					return "", errors.New("modstd: spawn3d requires a non-empty prefab name")
				}
				if len(prefab) > maxStringBytes {
					return "", fmt.Errorf("modstd: prefab name exceeds maximum length (%d bytes)", maxStringBytes)
				}
				pos := math3d.Vec3{}
				rot := math3d.QuatIdentity()
				scale := math3d.Vec3{X: 1, Y: 1, Z: 1}
				var parent *scene3d.Node
				var parentID, socket string
				var props map[string]any

				if opts != nil {
					if opts.Position != nil {
						pos, err = toMathVec3("position", *opts.Position)
						if err != nil {
							return "", err
						}
					}
					if opts.Rotation != nil && opts.Euler != nil {
						return "", errors.New("modstd: spawn3d accepts either rotation or euler, not both")
					}
					if opts.Rotation != nil {
						rot, err = toMathQuat("rotation", *opts.Rotation)
						if err != nil {
							return "", err
						}
					} else if opts.Euler != nil {
						rot, err = toMathEuler("euler", *opts.Euler)
						if err != nil {
							return "", err
						}
					}
					if opts.Scale != nil {
						scale, err = toMathVec3("scale", *opts.Scale)
						if err != nil {
							return "", err
						}
					}
					parentID = opts.Parent
					socket = opts.Socket
					if socket != "" {
						if strings.TrimSpace(socket) == "" {
							return "", errors.New("modstd: spawn3d socket must not be whitespace-only")
						}
						if len(socket) > maxStringBytes {
							return "", fmt.Errorf("modstd: spawn3d socket exceeds maximum length (%d bytes)", maxStringBytes)
						}
						if strings.TrimSpace(parentID) == "" {
							return "", errors.New("modstd: spawn3d socket requires a parent node")
						}
					}
					if parentID != "" {
						parent, err = resolveSceneNodeStrict(scene, parentID)
						if err != nil {
							return "", err
						}
					}
					if opts.Props != nil {
						props, err = sanitizeJSMap(opts.Props)
						if err != nil {
							return "", err
						}
					}
				}

				req := Spawn3DRequest{
					ModID:    api.Manifest().ID,
					Prefab:   prefab,
					Position: pos,
					Rotation: rot,
					Scale:    scale,
					Parent:   parent,
					ParentID: parentID,
					Socket:   socket,
					Props:    props,
				}
				var node *scene3d.Node
				if b.OnSpawn != nil {
					node, err = b.OnSpawn(req)
					if err != nil {
						return "", err
					}
					if node == nil {
						return "", errors.New("modstd: spawn3d handler returned nil node")
					}
					if node.Parent() == nil && node != scene.Root() {
						if err := attachSpawnedNode(scene, parent, socket, node); err != nil {
							return "", err
						}
					}
				} else {
					node = scene3d.NewNode(prefab)
					node.SetLocal(math3d.Transform{Pos: pos, Rot: rot, Scale: scale})
					node.SetAttachment("mod_id", req.ModID)
					node.SetAttachment("mod_prefab", req.Prefab)
					if len(props) > 0 {
						node.SetAttachment("mod_props", props)
					}
					if err := attachSpawnedNode(scene, parent, socket, node); err != nil {
						return "", err
					}
				}
				return FormatNodeID(node), nil
			},
			"findNode": func(cx *core.Scope, name string) (*SceneNodeInfo, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "findNode"); err != nil {
					return nil, err
				}
				scene, err := getScene()
				if err != nil {
					return nil, err
				}
				if strings.TrimSpace(name) == "" {
					return nil, errors.New("modstd: findNode requires a non-empty name")
				}
				n := scene.FindByName(name)
				if n == nil {
					return nil, nil
				}
				info := makeSceneNodeInfo(n)
				return &info, nil
			},
			"getNode": func(cx *core.Scope, nodeRef string) (*SceneNodeInfo, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "getNode"); err != nil {
					return nil, err
				}
				scene, err := getScene()
				if err != nil {
					return nil, err
				}
				n, err := resolveSceneNodeLookup(scene, nodeRef)
				if err != nil || n == nil {
					return nil, err
				}
				info := makeSceneNodeInfo(n)
				return &info, nil
			},
			"findNodesByTag": func(cx *core.Scope, tag string) ([]SceneNodeInfo, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "findNodesByTag"); err != nil {
					return nil, err
				}
				scene, err := getScene()
				if err != nil {
					return nil, err
				}
				if strings.TrimSpace(tag) == "" {
					return nil, errors.New("modstd: findNodesByTag requires a non-empty tag")
				}
				nodes := scene.Root().FindByTag(tag)
				out := make([]SceneNodeInfo, len(nodes))
				for i, n := range nodes {
					out[i] = makeSceneNodeInfo(n)
				}
				return out, nil
			},
			"getLocalTransform": func(cx *core.Scope, nodeRef string) (Transform3D, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "getLocalTransform"); err != nil {
					return Transform3D{}, err
				}
				scene, err := getScene()
				if err != nil {
					return Transform3D{}, err
				}
				n, err := resolveSceneNodeStrict(scene, nodeRef)
				if err != nil {
					return Transform3D{}, err
				}
				return fromMathTransform(n.Local), nil
			},
			"getWorldTransform": func(cx *core.Scope, nodeRef string) (Transform3D, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "getWorldTransform"); err != nil {
					return Transform3D{}, err
				}
				scene, err := getScene()
				if err != nil {
					return Transform3D{}, err
				}
				n, err := resolveSceneNodeStrict(scene, nodeRef)
				if err != nil {
					return Transform3D{}, err
				}
				return fromMathTransform(n.WorldTransform()), nil
			},
			"setLocalTransform": func(cx *core.Scope, nodeRef string, update Transform3DUpdate) error {
				if _, err := requireCap(cx, CapScene3DWrite, ModuleScene3D, "setLocalTransform"); err != nil {
					return err
				}
				scene, err := getScene()
				if err != nil {
					return err
				}
				n, err := resolveSceneNodeStrict(scene, nodeRef)
				if err != nil {
					return err
				}
				next, err := applyTransformUpdate(n.Local, update)
				if err != nil {
					return err
				}
				n.SetLocal(next)
				return nil
			},
			"setWorldTransform": func(cx *core.Scope, nodeRef string, update Transform3DUpdate) error {
				if _, err := requireCap(cx, CapScene3DWrite, ModuleScene3D, "setWorldTransform"); err != nil {
					return err
				}
				scene, err := getScene()
				if err != nil {
					return err
				}
				n, err := resolveSceneNodeStrict(scene, nodeRef)
				if err != nil {
					return err
				}
				desiredWorld, err := applyTransformUpdate(n.WorldTransform(), update)
				if err != nil {
					return err
				}
				if p := n.Parent(); p != nil {
					parentInv, ok := p.WorldMatrix().Inverse()
					if !ok || !isFiniteMat4_32(parentInv) {
						return errors.New("modstd: parent world matrix is singular")
					}
					desiredMat := desiredWorld.ToMat4()
					if !isFiniteMat4_32(desiredMat) {
						return errors.New("modstd: desired world transform overflows float32")
					}
					localMat := parentInv.Mul(desiredMat)
					if !isFiniteMat4_32(localMat) {
						return errors.New("modstd: desired world transform overflows local matrix")
					}
					pos, rot, scale, ok := localMat.Decompose()
					if !ok || !isFiniteVec3_32(pos) || !isFiniteQuat32(rot) || !isFiniteVec3_32(scale) {
						return errors.New("modstd: desired world transform is not decomposable to finite local TRS")
					}
					rotLenSq := float64(rot.X)*float64(rot.X) + float64(rot.Y)*float64(rot.Y) + float64(rot.Z)*float64(rot.Z) + float64(rot.W)*float64(rot.W)
					if math.IsNaN(rotLenSq) || math.IsInf(rotLenSq, 0) || rotLenSq < 1e-12 {
						return errors.New("modstd: desired world transform produced degenerate local rotation")
					}
					n.SetLocal(math3d.Transform{Pos: pos, Rot: rot, Scale: scale})
					return nil
				}
				n.SetLocal(desiredWorld)
				return nil
			},
			"setVisible": func(cx *core.Scope, nodeRef string, visible bool) error {
				if _, err := requireCap(cx, CapScene3DWrite, ModuleScene3D, "setVisible"); err != nil {
					return err
				}
				scene, err := getScene()
				if err != nil {
					return err
				}
				n, err := resolveSceneNodeStrict(scene, nodeRef)
				if err != nil {
					return err
				}
				n.SetVisible(visible)
				return nil
			},
			"setEnabled": func(cx *core.Scope, nodeRef string, enabled bool) error {
				if _, err := requireCap(cx, CapScene3DWrite, ModuleScene3D, "setEnabled"); err != nil {
					return err
				}
				scene, err := getScene()
				if err != nil {
					return err
				}
				n, err := resolveSceneNodeStrict(scene, nodeRef)
				if err != nil {
					return err
				}
				n.SetEnabled(enabled)
				return nil
			},
			"setLayer": func(cx *core.Scope, nodeRef string, layer float64) error {
				if _, err := requireCap(cx, CapScene3DWrite, ModuleScene3D, "setLayer"); err != nil {
					return err
				}
				scene, err := getScene()
				if err != nil {
					return err
				}
				n, err := resolveSceneNodeStrict(scene, nodeRef)
				if err != nil {
					return err
				}
				mask, err := parseUint32Value("layer", layer)
				if err != nil {
					return err
				}
				n.Layer = mask
				return nil
			},
			"raycast": func(cx *core.Scope, origin, dir Vec3, optsArg ...*SceneRaycastOptions) ([]SceneRayHit, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "raycast"); err != nil {
					return nil, err
				}
				scene, err := getScene()
				if err != nil {
					return nil, err
				}
				if len(optsArg) > 1 {
					return nil, errors.New("modstd: scene3d.raycast accepts at most 3 arguments (origin, dir, opts)")
				}
				var opts *SceneRaycastOptions
				if len(optsArg) == 1 {
					opts = optsArg[0]
				}
				ray, mask, maxDist, hasMax, err := parseSceneRay(origin, dir, opts)
				if err != nil {
					return nil, err
				}
				hits := scene.Raycast(ray, mask)
				out := make([]SceneRayHit, 0, len(hits))
				for _, h := range hits {
					if hasMax && h.T > maxDist {
						break
					}
					out = append(out, makeSceneRayHit(h))
				}
				return out, nil
			},
			"raycastFirst": func(cx *core.Scope, origin, dir Vec3, optsArg ...*SceneRaycastOptions) (*SceneRayHit, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "raycastFirst"); err != nil {
					return nil, err
				}
				scene, err := getScene()
				if err != nil {
					return nil, err
				}
				if len(optsArg) > 1 {
					return nil, errors.New("modstd: scene3d.raycastFirst accepts at most 3 arguments (origin, dir, opts)")
				}
				var opts *SceneRaycastOptions
				if len(optsArg) == 1 {
					opts = optsArg[0]
				}
				ray, mask, maxDist, hasMax, err := parseSceneRay(origin, dir, opts)
				if err != nil {
					return nil, err
				}
				hit, ok := scene.RaycastFirst(ray, mask)
				if !ok || (hasMax && hit.T > maxDist) {
					return nil, nil
				}
				res := makeSceneRayHit(hit)
				return &res, nil
			},
			"querySphere": func(cx *core.Scope, center Vec3, radius float64) ([]SceneNodeInfo, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "querySphere"); err != nil {
					return nil, err
				}
				scene, err := getScene()
				if err != nil {
					return nil, err
				}
				c, err := toMathVec3("center", center)
				if err != nil {
					return nil, err
				}
				r, err := checkFinite32("radius", radius)
				if err != nil {
					return nil, err
				}
				if r < 0 {
					return nil, errors.New("modstd: querySphere radius must be non-negative")
				}
				nodes := scene.QuerySphere(math3d.Sphere{Center: c, Radius: r})
				out := make([]SceneNodeInfo, len(nodes))
				for i, n := range nodes {
					out[i] = makeSceneNodeInfo(n)
				}
				return out, nil
			},
			"queryAABB": func(cx *core.Scope, minPt, maxPt Vec3) ([]SceneNodeInfo, error) {
				if _, err := requireCap(cx, CapScene3DRead, ModuleScene3D, "queryAABB"); err != nil {
					return nil, err
				}
				scene, err := getScene()
				if err != nil {
					return nil, err
				}
				mn, err := toMathVec3("min", minPt)
				if err != nil {
					return nil, err
				}
				mx, err := toMathVec3("max", maxPt)
				if err != nil {
					return nil, err
				}
				if mn.X > mx.X || mn.Y > mx.Y || mn.Z > mx.Z {
					return nil, errors.New("modstd: queryAABB min must be <= max on every axis")
				}
				nodes := scene.QueryAABB(math3d.AABB{Min: mn, Max: mx})
				out := make([]SceneNodeInfo, len(nodes))
				for i, n := range nodes {
					out[i] = makeSceneNodeInfo(n)
				}
				return out, nil
			},
			"cameraGet": func(cx *core.Scope) (CameraInfo, error) {
				if _, err := requireCap(cx, CapCamera3DControl, ModuleScene3D, "cameraGet"); err != nil {
					return CameraInfo{}, err
				}
				cam, err := getCamera()
				if err != nil {
					return CameraInfo{}, err
				}
				return CameraInfo{
					Position: fromMathVec3(cam.Pos),
					Rotation: fromMathQuat(cam.Rot),
					Forward:  fromMathVec3(cam.Forward()),
					Right:    fromMathVec3(cam.Right()),
					Up:       fromMathVec3(cam.Up()),
				}, nil
			},
			"cameraSetPosition": func(cx *core.Scope, pos Vec3) error {
				if _, err := requireCap(cx, CapCamera3DControl, ModuleScene3D, "cameraSetPosition"); err != nil {
					return err
				}
				cam, err := getCamera()
				if err != nil {
					return err
				}
				p, err := toMathVec3("position", pos)
				if err != nil {
					return err
				}
				cam.Pos = p
				return nil
			},
			"cameraLookAt": func(cx *core.Scope, target Vec3, upArg ...*Vec3) error {
				if _, err := requireCap(cx, CapCamera3DControl, ModuleScene3D, "cameraLookAt"); err != nil {
					return err
				}
				cam, err := getCamera()
				if err != nil {
					return err
				}
				if len(upArg) > 1 {
					return errors.New("modstd: scene3d.cameraLookAt accepts at most 2 arguments (target, up)")
				}
				tgt, err := toMathVec3("target", target)
				if err != nil {
					return err
				}
				upUnit := math3d.Vec3Up()
				if len(upArg) == 1 && upArg[0] != nil {
					upUnit, err = normalizeVec3Float64("up", *upArg[0])
					if err != nil {
						return err
					}
				}
				fwdUnit, err := normalizeFloat64XYZ(
					"cameraLookAt target-pos",
					float64(tgt.X)-float64(cam.Pos.X),
					float64(tgt.Y)-float64(cam.Pos.Y),
					float64(tgt.Z)-float64(cam.Pos.Z),
				)
				if err != nil {
					return errors.New("modstd: cameraLookAt target must differ from camera position")
				}
				cxCross := float64(fwdUnit.Y)*float64(upUnit.Z) - float64(fwdUnit.Z)*float64(upUnit.Y)
				cyCross := float64(fwdUnit.Z)*float64(upUnit.X) - float64(fwdUnit.X)*float64(upUnit.Z)
				czCross := float64(fwdUnit.X)*float64(upUnit.Y) - float64(fwdUnit.Y)*float64(upUnit.X)
				crossSq := cxCross*cxCross + cyCross*cyCross + czCross*czCross
				if math.IsNaN(crossSq) || math.IsInf(crossSq, 0) || crossSq < 1e-12 {
					return errors.New("modstd: cameraLookAt forward direction cannot be parallel to up vector")
				}
				q := math3d.LookRotation(fwdUnit, upUnit)
				qLenSq := float64(q.X)*float64(q.X) + float64(q.Y)*float64(q.Y) + float64(q.Z)*float64(q.Z) + float64(q.W)*float64(q.W)
				if !isFiniteQuat32(q) || math.IsNaN(qLenSq) || math.IsInf(qLenSq, 0) || qLenSq < 1e-12 {
					return errors.New("modstd: cameraLookAt produced non-finite camera rotation")
				}
				cam.Rot = q
				return nil
			},
			"cameraScreenRay": func(cx *core.Scope, screenX, screenY, viewW, viewH float64) (Ray3D, error) {
				if _, err := requireCap(cx, CapCamera3DControl, ModuleScene3D, "cameraScreenRay"); err != nil {
					return Ray3D{}, err
				}
				cam, err := getCamera()
				if err != nil {
					return Ray3D{}, err
				}
				sx, err := checkFinite32("screenX", screenX)
				if err != nil {
					return Ray3D{}, err
				}
				sy, err := checkFinite32("screenY", screenY)
				if err != nil {
					return Ray3D{}, err
				}
				vw, err := checkFinite32("viewW", viewW)
				if err != nil {
					return Ray3D{}, err
				}
				vh, err := checkFinite32("viewH", viewH)
				if err != nil {
					return Ray3D{}, err
				}
				if vw <= 0 || vh <= 0 {
					return Ray3D{}, errors.New("modstd: cameraScreenRay viewport dimensions must be positive")
				}
				r := cam.ScreenRay(sx, sy, vw, vh)
				if !isFiniteVec3_32(r.Origin) || !isFiniteVec3_32(r.Dir) {
					return Ray3D{}, errors.New("modstd: cameraScreenRay produced non-finite ray")
				}
				return Ray3D{
					Origin:    fromMathVec3(r.Origin),
					Direction: fromMathVec3(r.Dir),
				}, nil
			},
			"cameraWorldToScreen": func(cx *core.Scope, worldPos Vec3, viewW, viewH float64) (ScreenPoint, error) {
				if _, err := requireCap(cx, CapCamera3DControl, ModuleScene3D, "cameraWorldToScreen"); err != nil {
					return ScreenPoint{}, err
				}
				cam, err := getCamera()
				if err != nil {
					return ScreenPoint{}, err
				}
				wp, err := toMathVec3("worldPos", worldPos)
				if err != nil {
					return ScreenPoint{}, err
				}
				vw, err := checkFinite32("viewW", viewW)
				if err != nil {
					return ScreenPoint{}, err
				}
				vh, err := checkFinite32("viewH", viewH)
				if err != nil {
					return ScreenPoint{}, err
				}
				if vw <= 0 || vh <= 0 {
					return ScreenPoint{}, errors.New("modstd: cameraWorldToScreen viewport dimensions must be positive")
				}
				pt, depth, vis := cam.WorldToScreen(wp, vw, vh)
				if !isFinite32(pt.X) || !isFinite32(pt.Y) || !isFinite32(depth) {
					return ScreenPoint{}, errors.New("modstd: cameraWorldToScreen produced non-finite coordinates")
				}
				return ScreenPoint{
					X:       float64(pt.X),
					Y:       float64(pt.Y),
					Depth:   float64(depth),
					Visible: vis,
				}, nil
			},
		},
	}
}

func attachSpawnedNode(scene *scene3d.Scene, parent *scene3d.Node, socket string, node *scene3d.Node) error {
	if parent != nil {
		if socket != "" {
			return parent.Attach(socket, node)
		}
		return parent.AddChild(node)
	}
	return scene.Add(node)
}

func findSceneNodeByID(scene *scene3d.Scene, id uint64) *scene3d.Node {
	var found *scene3d.Node
	scene.Walk(func(n *scene3d.Node) bool {
		if n.ID() == id {
			found = n
			return false
		}
		return true
	})
	return found
}

func resolveSceneNodeLookup(scene *scene3d.Scene, ref string) (*scene3d.Node, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, errors.New("modstd: node reference is required")
	}
	if strings.HasPrefix(ref, nodeRefPrefix) {
		id, err := ParseNodeID(ref)
		if err != nil {
			return nil, err
		}
		return findSceneNodeByID(scene, id), nil
	}
	return scene.FindByName(ref), nil
}

func resolveSceneNodeStrict(scene *scene3d.Scene, ref string) (*scene3d.Node, error) {
	n, err := resolveSceneNodeLookup(scene, ref)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, fmt.Errorf("modstd: unknown 3D scene node %q", ref)
	}
	return n, nil
}

func applyTransformUpdate(cur math3d.Transform, u Transform3DUpdate) (math3d.Transform, error) {
	if u.Rotation != nil && u.Euler != nil {
		return math3d.Transform{}, errors.New("modstd: specify either rotation or euler, not both")
	}
	out := cur
	var err error
	if u.Position != nil {
		out.Pos, err = toMathVec3("position", *u.Position)
		if err != nil {
			return math3d.Transform{}, err
		}
	}
	if u.Rotation != nil {
		out.Rot, err = toMathQuat("rotation", *u.Rotation)
		if err != nil {
			return math3d.Transform{}, err
		}
	} else if u.Euler != nil {
		out.Rot, err = toMathEuler("euler", *u.Euler)
		if err != nil {
			return math3d.Transform{}, err
		}
	}
	if u.Scale != nil {
		out.Scale, err = toMathVec3("scale", *u.Scale)
		if err != nil {
			return math3d.Transform{}, err
		}
	}
	return out, nil
}

func makeSceneNodeInfo(n *scene3d.Node) SceneNodeInfo {
	tags := slices.Clone(n.Tags)
	if tags == nil {
		tags = []string{}
	}
	return SceneNodeInfo{
		ID:       FormatNodeID(n),
		Name:     n.Name,
		ParentID: FormatNodeID(n.Parent()),
		Visible:  n.Visible,
		Enabled:  n.Enabled,
		Layer:    n.Layer,
		Local:    fromMathTransform(n.Local),
		World:    fromMathTransform(n.WorldTransform()),
		Tags:     tags,
	}
}

func parseSceneRay(origin, dir Vec3, opts *SceneRaycastOptions) (math3d.Ray, uint32, float32, bool, error) {
	orig, err := toMathVec3("origin", origin)
	if err != nil {
		return math3d.Ray{}, 0, 0, false, err
	}
	unitDir, err := normalizeVec3Float64("direction", dir)
	if err != nil {
		return math3d.Ray{}, 0, 0, false, err
	}
	mask := scene3d.LayerAll
	var maxDist float32
	hasMax := false
	if opts != nil {
		if opts.LayerMask != nil {
			mask, err = parseUint32Value("layerMask", *opts.LayerMask)
			if err != nil {
				return math3d.Ray{}, 0, 0, false, err
			}
		}
		if opts.MaxDistance != nil {
			maxDist, err = checkFinite32("maxDistance", *opts.MaxDistance)
			if err != nil {
				return math3d.Ray{}, 0, 0, false, err
			}
			if maxDist <= 0 {
				return math3d.Ray{}, 0, 0, false, errors.New("modstd: maxDistance must be positive")
			}
			hasMax = true
		}
	}
	return math3d.Ray{Origin: orig, Dir: unitDir}, mask, maxDist, hasMax, nil
}

func makeSceneRayHit(h scene3d.RayHit) SceneRayHit {
	var id, name string
	if h.Node != nil {
		id = FormatNodeID(h.Node)
		name = h.Node.Name
	}
	return SceneRayHit{
		NodeID:        id,
		NodeName:      name,
		Distance:      float64(h.T),
		Point:         fromMathVec3(h.Point),
		Normal:        fromMathVec3(h.Normal),
		TriangleIndex: h.TriangleIndex,
	}
}
