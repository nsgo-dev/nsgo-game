package mcp3d

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// This file holds the scene serialization behind game3d_nodes_list, game3d_node_inspect and game3d_camera. It has no build tag, so headless tools get the same nodes, paths and camera values under -tags release, where Attach is a no-op.

// Nodes returns every node of sc in pre-order as game3d_nodes_list reports it, with the same stable paths. built supplies camera and light kinds and may be nil. Nodes calls sc.UpdateTransforms first, so world transforms and bounds are current. It returns nil when sc is nil.
func Nodes(sc *scene3d.Scene, built *scenemodel.Built) []Node {
	if sc == nil {
		return nil
	}
	out, _ := sceneNodes(sc, built)
	return out
}

// NodePaths returns the path game3d_nodes_list assigns to each node of sc: the root's name (or "root"), then "/"-separated child names (or "node" for an unnamed child), with "#N" appended to siblings sharing a name and to any path that would otherwise collide. It returns nil when sc is nil.
func NodePaths(sc *scene3d.Scene) map[*scene3d.Node]string {
	if sc == nil {
		return nil
	}
	_, paths := walkNodePaths(sc)
	return paths
}

// NodeFromScene3D reports one node as game3d_node_inspect does. paths maps nodes to their paths, as NodePaths returns them, and resolves the node's own path and those of its parent, children and sockets. built may be nil. The caller must have updated sc's transforms (scene3d.Scene.UpdateTransforms) for world values to be current.
func NodeFromScene3D(n *scene3d.Node, paths map[*scene3d.Node]string, built *scenemodel.Built) Node {
	wt := n.WorldTransform()
	lt := n.Local
	wb := n.WorldBounds()
	hasBounds := validAABB(wb)

	rec := Node{
		ID:       n.ID(),
		Path:     paths[n],
		Name:     n.Name,
		Kind:     "node",
		Position: vec3FromMath(wt.Pos),
		Scale:    vec3FromMath(wt.Scale),
		Visible:  n.Visible,
		Enabled:  n.Enabled,
		Layer:    n.Layer,
		Local: &Transform{
			Position: vec3FromMath(lt.Pos),
			Rotation: quatFromMath(lt.Rot),
			Scale:    vec3FromMath(lt.Scale),
		},
		World: &Transform{
			Position: vec3FromMath(wt.Pos),
			Rotation: quatFromMath(wt.Rot),
			Scale:    vec3FromMath(wt.Scale),
		},
		HasBounds: hasBounds,
	}
	if hasBounds {
		rec.BoundsMin = vec3FromMath(wb.Min)
		rec.BoundsMax = vec3FromMath(wb.Max)
	}
	if p := n.Parent(); p != nil {
		rec.Parent = paths[p]
	}
	if children := n.Children(); len(children) > 0 {
		rec.Children = make([]string, 0, len(children))
		for _, ch := range children {
			rec.Children = append(rec.Children, paths[ch])
		}
	}
	if len(n.Tags) > 0 {
		rec.Tags = slices.Clone(n.Tags)
	}

	if sockNames := n.SocketNames(); len(sockNames) > 0 {
		rec.Sockets = make([]Socket, 0, len(sockNames))
		for _, sName := range sockNames {
			sockNode := n.Socket(sName)
			if sockNode == nil {
				continue
			}
			s := Socket{
				Name:          sName,
				Path:          paths[sockNode],
				LocalPosition: vec3FromMath(sockNode.Local.Pos),
				WorldPosition: vec3FromMath(sockNode.WorldTransform().Pos),
			}
			for _, att := range sockNode.Children() {
				s.Attached = append(s.Attached, paths[att])
			}
			rec.Sockets = append(rec.Sockets, s)
		}
	}

	if obj, ok := n.UserData.(*sceneformat.ObjectDoc); ok && obj != nil {
		if obj.Model != "" {
			rec.Model = obj.Model
		} else if obj.Mesh != "" {
			rec.Model = obj.Mesh
		} else if obj.GridMap != "" {
			rec.Model = obj.GridMap
			rec.Kind = "gridmap"
		}
		if obj.Material != "" {
			rec.Material = obj.Material
		}
	}

	if drawable, ok := scene3d.AttachmentAs[*scenemodel.Drawable](n, scenemodel.AttachmentKey); ok && drawable != nil {
		rec.Kind = "mesh"
		rec.MeshCount = len(drawable.Parts)
		matIDs := make(map[uint32]struct{}, len(drawable.Parts))
		for _, part := range drawable.Parts {
			matIDs[part.MaterialID] = struct{}{}
			if len(part.Mesh.Indices) > 0 {
				rec.TriangleCount += len(part.Mesh.Indices) / 3
			} else {
				rec.TriangleCount += len(part.Mesh.Positions) / 3
			}
		}
		if len(drawable.Parts) > 0 {
			m := drawable.Parts[0].Material
			summary := &MaterialSummary{
				Name:              rec.Material,
				BaseColor:         [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W},
				Metallic:          m.Metallic,
				Roughness:         m.Roughness,
				Emissive:          vec3FromMath(m.Emissive),
				AlphaMode:         alphaModeName(m.AlphaMode),
				DoubleSided:       m.DoubleSided,
				DistinctMaterials: len(matIDs),
			}
			if m.BaseColorTexture != nil {
				summary.BaseColorTexture = m.BaseColorTexture.Name
				if rec.Material == "" {
					rec.Material = m.BaseColorTexture.Name
				}
			}
			rec.MaterialInfo = summary
		}
	}

	if built != nil {
		for _, cam := range built.Cameras {
			if cam != nil && cam.Node == n {
				rec.Kind = "camera"
				break
			}
		}
		for _, light := range built.Lights {
			if light != nil && light.Node == n {
				rec.Kind = "light"
				break
			}
		}
	}

	return rec
}

func cameraFromSanitized(cam *scene3d.Camera) Camera {
	proj := cam.Projection
	kind := "perspective"
	var fovDeg, orthoH float32
	if proj.Kind == scene3d.ProjectionOrthographic {
		kind = "orthographic"
		orthoH = proj.OrthoHeight
		if orthoH <= 0 {
			orthoH = 2
		}
	} else {
		fovRad := proj.FOVY
		if fovRad <= 0 {
			fovRad = math3d.DegToRad(60)
		}
		fovDeg = math3d.RadToDeg(fovRad)
	}
	aspect := proj.Aspect
	if aspect <= 0 {
		aspect = 1
	}
	near := proj.Near
	far := proj.Far
	if proj.Kind == scene3d.ProjectionOrthographic {
		if near == 0 && far == 0 {
			near, far = 0.1, 1000
		} else if far <= near {
			far = near + 1000
		}
	} else {
		if near <= 0 {
			near = 0.1
		}
		if far <= near {
			far = near + 1000
		}
	}

	fr := cam.Frustum()
	planeNames := [6]string{
		math3d.FrustumLeft:   "left",
		math3d.FrustumRight:  "right",
		math3d.FrustumBottom: "bottom",
		math3d.FrustumTop:    "top",
		math3d.FrustumNear:   "near",
		math3d.FrustumFar:    "far",
	}
	planes := make([]Plane, 6)
	for i, p := range fr.Planes {
		planes[i] = Plane{
			Name:     planeNames[i],
			Normal:   vec3FromMath(p.Normal),
			Distance: p.D,
		}
	}

	shiftX := proj.ShiftX
	if !isFiniteFloat32(shiftX) {
		shiftX = 0
	}
	shiftY := proj.ShiftY
	if !isFiniteFloat32(shiftY) {
		shiftY = 0
	}

	return Camera{
		Position:    vec3FromMath(cam.Pos),
		Forward:     vec3FromMath(cam.Forward()),
		Up:          vec3FromMath(cam.Up()),
		Right:       vec3FromMath(cam.Right()),
		Rotation:    quatFromMath(cam.Rot.Norm()),
		Projection:  kind,
		FOV:         fovDeg,
		OrthoHeight: orthoH,
		Aspect:      aspect,
		Near:        near,
		Far:         far,
		ShiftX:      shiftX,
		ShiftY:      shiftY,
		Frustum:     planes,
	}
}

// CameraFromScene3D reports cam as game3d_camera does: pose, projection, field of view in degrees, clip planes and the six inward-pointing frustum planes. Non-finite or degenerate rotation and projection values are replaced with the same defaults the tool uses. It returns an error when cam is nil or its position is not finite.
func CameraFromScene3D(cam *scene3d.Camera) (Camera, error) {
	safe, err := sanitizeCamera(cam)
	if err != nil {
		return Camera{}, err
	}
	return cameraFromSanitized(&safe), nil
}

func sceneNodes(sc *scene3d.Scene, built *scenemodel.Built) ([]Node, map[*scene3d.Node]string) {
	sc.UpdateTransforms()
	ordered, paths := walkNodePaths(sc)
	out := make([]Node, 0, len(ordered))
	for _, n := range ordered {
		out = append(out, NodeFromScene3D(n, paths, built))
	}
	return out, paths
}

// walkNodePaths assigns unique deterministic paths to every node of sc in pre-order and returns the nodes in that order.
func walkNodePaths(sc *scene3d.Scene) ([]*scene3d.Node, map[*scene3d.Node]string) {
	pathByNode := make(map[*scene3d.Node]string)
	usedPaths := make(map[string]struct{})
	var ordered []*scene3d.Node
	var visit func(n *scene3d.Node, parentPath, seg string)
	visit = func(n *scene3d.Node, parentPath, seg string) {
		if n == nil {
			return
		}
		if _, visited := pathByNode[n]; visited {
			return
		}
		full := seg
		if parentPath != "" {
			full = parentPath + "/" + seg
		}
		if _, dup := usedPaths[full]; dup {
			for suffix := 2; ; suffix++ {
				cand := fmt.Sprintf("%s#%d", full, suffix)
				if _, exists := usedPaths[cand]; !exists {
					full = cand
					break
				}
			}
		}
		usedPaths[full] = struct{}{}
		pathByNode[n] = full
		ordered = append(ordered, n)

		children := n.Children()
		counts := make(map[string]int, len(children))
		for _, ch := range children {
			if ch == nil {
				continue
			}
			name := ch.Name
			if name == "" {
				name = "node"
			}
			counts[name]++
		}
		seen := make(map[string]int, len(children))
		for _, ch := range children {
			if ch == nil {
				continue
			}
			name := ch.Name
			if name == "" {
				name = "node"
			}
			seen[name]++
			childSeg := name
			if counts[name] > 1 {
				childSeg = fmt.Sprintf("%s#%d", name, seen[name])
			}
			visit(ch, full, childSeg)
		}
	}
	if root := sc.Root(); root != nil {
		rootSeg := root.Name
		if rootSeg == "" {
			rootSeg = "root"
		}
		visit(root, "", rootSeg)
	}
	return ordered, pathByNode
}

func alphaModeName(mode render3d.AlphaMode) string {
	switch mode {
	case render3d.AlphaMask:
		return "mask"
	case render3d.AlphaBlend:
		return "blend"
	default:
		return "opaque"
	}
}

func vec3FromMath(v math3d.Vec3) Vec3 {
	return Vec3{X: v.X, Y: v.Y, Z: v.Z}
}

func quatFromMath(q math3d.Quat) Quat {
	return Quat{X: q.X, Y: q.Y, Z: q.Z, W: q.W}
}

func isFiniteFloat32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func isFiniteVec3(v math3d.Vec3) bool {
	return isFiniteFloat32(v.X) && isFiniteFloat32(v.Y) && isFiniteFloat32(v.Z)
}

func isFiniteQuat(q math3d.Quat) bool {
	return isFiniteFloat32(q.X) && isFiniteFloat32(q.Y) && isFiniteFloat32(q.Z) && isFiniteFloat32(q.W)
}

func validAABB(box math3d.AABB) bool {
	return isFiniteVec3(box.Min) && isFiniteVec3(box.Max) && !box.Empty()
}

// sanitizeCamera validates that cam has a finite pose and replaces non-finite or degenerate projection/rotation parameters with safe defaults so frustum extraction, screen raycasts, and wireframe projection never produce NaN/Inf.
func sanitizeCamera(cam *scene3d.Camera) (scene3d.Camera, error) {
	if cam == nil {
		return scene3d.Camera{}, errors.New("no 3D camera configured")
	}
	if !isFiniteVec3(cam.Pos) {
		return scene3d.Camera{}, errors.New("active 3D camera has non-finite position")
	}
	out := *cam
	if !isFiniteQuat(out.Rot) || (out.Rot.X == 0 && out.Rot.Y == 0 && out.Rot.Z == 0 && out.Rot.W == 0) {
		out.Rot = math3d.QuatIdentity()
	} else {
		out.Rot = out.Rot.Norm()
		if !isFiniteQuat(out.Rot) {
			out.Rot = math3d.QuatIdentity()
		}
	}
	p := &out.Projection
	if !isFiniteFloat32(p.Aspect) || p.Aspect <= 0 {
		p.Aspect = 1
	}
	if !isFiniteFloat32(p.ShiftX) {
		p.ShiftX = 0
	}
	if !isFiniteFloat32(p.ShiftY) {
		p.ShiftY = 0
	}
	if p.Kind == scene3d.ProjectionOrthographic {
		if !isFiniteFloat32(p.OrthoHeight) || p.OrthoHeight <= 0 {
			p.OrthoHeight = 2
		}
		if !isFiniteFloat32(p.Near) || !isFiniteFloat32(p.Far) || (p.Near == 0 && p.Far == 0) {
			p.Near, p.Far = 0.1, 1000
		} else if p.Far <= p.Near {
			p.Far = p.Near + 1000
		}
	} else {
		if !isFiniteFloat32(p.FOVY) || p.FOVY <= 0 || p.FOVY >= math.Pi {
			p.FOVY = math3d.DegToRad(60)
		}
		if !isFiniteFloat32(p.Near) || p.Near <= 0 {
			p.Near = 0.1
		}
		if !isFiniteFloat32(p.Far) || p.Far <= p.Near {
			p.Far = p.Near + 1000
		}
	}
	return out, nil
}
