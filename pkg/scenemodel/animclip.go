package scenemodel

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

const minAnimOuterCone float32 = 0.001

type boundRotState struct {
	rotX, rotY, rotZ float32
}

type boundPartMatState struct {
	part             *Part
	init             Material
	baseRGB          math3d.Vec3
	baseColorAlpha   float32
	opacity          float32
	alpha            float32
	emissiveRGB      math3d.Vec3
	emissiveStrength float32
	uvScale          [2]float32
	uvOffset         [2]float32
	uvRotation       float32
	baseColorSet     bool
	opacitySet       bool
	alphaSet         bool
	emissiveSet      bool
	emissiveStrSet   bool
}

type boundLightState struct {
	light    *Light
	docObj   *sceneformat.ObjectDoc
	innerDeg float32
	outerDeg float32
}

type boundCameraState struct {
	cam    *Camera
	docObj *sceneformat.ObjectDoc
	near   float32
	far    float32
}

// BindAnimClip returns an animclip.Binder that drives a built 3D scene's live
// nodes, materials (including UV transforms), lights, cameras, morph targets,
// and object components.
//
// A track's target may be any scene object ID in built.Objects, a model camera
// ID in built.Cameras, or a glTF model node path ("<objectID>/<nodeName>" or
// "<objectID>/#<nodeIndex>" resolved by Built.Node); an empty target addresses
// self.
//
// Supported properties match cutscene.TimelinePlayer:
//   - 3D transforms and visibility: x, y, posZ, rotX, rotY, rotZ, rotation,
//     scaleX, scaleY, scaleZ, visible, tint, alpha
//   - 3D materials: material.baseColor, material.opacity, material.metallic,
//     material.roughness, material.emissive, material.emissiveStrength,
//     material.uvOffsetX, material.uvOffsetY, material.uvScaleX,
//     material.uvScaleY, material.uvRotation
//   - 3D lights: light.color, light.intensity, light.range, light.innerCone,
//     light.outerCone
//   - 3D cameras: camera.fov, camera.orthoHeight, camera.near, camera.far
//   - 3D morph targets: morph.<targetName> (or morph.<index>)
//   - Registered component fields on objects carrying a *sceneformat.ObjectDoc
//
// Binding fails up front for a missing target, a material/light/camera/morph
// track whose target lacks that capability or projection/light kind, or an
// unsupported 2D-only property such as sprite.frame.
func BindAnimClip(built *Built, self string) animclip.Binder {
	rotStates := make(map[*scene3d.Node]*boundRotState)
	matStates := make(map[string][]*boundPartMatState)
	lightStates := make(map[string]*boundLightState)
	camStates := make(map[string]*boundCameraState)

	getRotState := func(n *scene3d.Node, docObj *sceneformat.ObjectDoc) *boundRotState {
		if st, ok := rotStates[n]; ok {
			return st
		}
		var rx, ry, rz float32
		if docObj != nil {
			rx, ry, rz = docObj.RotX, docObj.RotY, docObj.RotZ
		} else {
			rx, ry, rz = eulerFromQuatZYX(n.Local.Rot)
		}
		st := &boundRotState{rotX: rx, rotY: ry, rotZ: rz}
		rotStates[n] = st
		return st
	}

	getMatStates := func(id string, n *scene3d.Node) []*boundPartMatState {
		if states, ok := matStates[id]; ok {
			return states
		}
		parts := collectPartsForTarget(built, id, n)
		if len(parts) == 0 {
			return nil
		}
		states := make([]*boundPartMatState, len(parts))
		for i, p := range parts {
			uvt := p.Material.UVTransform.Normalized()
			states[i] = &boundPartMatState{
				part:             p,
				init:             p.Material,
				baseRGB:          p.Material.BaseColor.XYZ(),
				baseColorAlpha:   1,
				opacity:          1,
				alpha:            1,
				emissiveRGB:      p.Material.Emissive,
				emissiveStrength: 1,
				uvScale:          uvt.Scale,
				uvOffset:         uvt.Offset,
				uvRotation:       p.Material.UVRotation,
			}
		}
		matStates[id] = states
		return states
	}

	getLightState := func(id string, l *Light, docObj *sceneformat.ObjectDoc) *boundLightState {
		if st, ok := lightStates[id]; ok {
			return st
		}
		st := &boundLightState{
			light:    l,
			docObj:   docObj,
			innerDeg: l.Doc.InnerCone,
			outerDeg: l.Doc.EffectiveOuterCone(),
		}
		lightStates[id] = st
		return st
	}

	getCameraState := func(id string, c *Camera, docObj *sceneformat.ObjectDoc) *boundCameraState {
		if st, ok := camStates[id]; ok {
			return st
		}
		st := &boundCameraState{
			cam:    c,
			docObj: docObj,
			near:   c.Doc.EffectiveNear(),
			far:    c.Doc.EffectiveFar(),
		}
		camStates[id] = st
		return st
	}

	return func(target string, p animclip.Property) (func(float64), error) {
		if built == nil {
			return nil, errors.New("scenemodel: nil built scene")
		}
		id := target
		if id == "" {
			id = self
		}
		if id == "" {
			return nil, errors.New("scenemodel: animation track requires a target object ID")
		}

		node := built.Node(id)
		cam := findBuiltCamera(built, id, node)
		light := findBuiltLight(built, id, node)
		if node == nil && cam != nil {
			node = cam.Node
		}
		if node == nil && light != nil {
			node = light.Node
		}
		if node == nil && cam == nil && light == nil {
			return nil, fmt.Errorf("scenemodel: 3D scene has no object %q", id)
		}

		var docObj *sceneformat.ObjectDoc
		if node != nil {
			if o, ok := node.UserData.(*sceneformat.ObjectDoc); ok {
				docObj = o
			}
		}

		// Component fields write into the underlying ObjectDoc.
		if p.IsComponent() {
			if docObj == nil {
				return nil, fmt.Errorf("scenemodel: target %q has no scene object document for component property %q", id, p.Name)
			}
			prop := p
			return func(v float64) { prop.Set(docObj, v) }, nil
		}

		// Morph targets: morph.<targetName> or morph.<index>.
		if p.IsMorph() {
			targetName := strings.TrimPrefix(p.Name, animclip.PropertyMorphPrefix)
			drawables := collectDrawablesForTarget(built, id, node)
			type morphBinding struct {
				drawable *Drawable
				index    int
			}
			var bindings []morphBinding
			var avail []string
			seenAvail := make(map[string]bool)
			for _, d := range drawables {
				for _, name := range d.MorphTargetNames() {
					if !seenAvail[name] {
						seenAvail[name] = true
						avail = append(avail, name)
					}
				}
				if idx := d.MorphTargetIndex(targetName); idx >= 0 {
					bindings = append(bindings, morphBinding{drawable: d, index: idx})
				}
			}
			if len(bindings) == 0 {
				if len(avail) == 0 {
					return nil, fmt.Errorf("scenemodel: object %q has no morph targets", id)
				}
				return nil, fmt.Errorf("scenemodel: object %q has no morph target %q (available: %s)", id, targetName, strings.Join(avail, ", "))
			}
			return func(v float64) {
				fv := float32(v)
				for _, b := range bindings {
					w := b.drawable.MorphWeights()
					if b.index < len(w) {
						w[b.index] = fv
						_ = b.drawable.SetMorphWeights(w)
					}
				}
				if docObj != nil {
					if docObj.MorphWeights == nil {
						docObj.MorphWeights = make(map[string]float32)
					}
					docObj.MorphWeights[targetName] = fv
				}
			}, nil
		}

		// Light properties: light.*
		if p.IsLight() {
			if light == nil {
				return nil, fmt.Errorf("scenemodel: object %q has no 3D light", id)
			}
			switch p.Name {
			case animclip.PropertyLightRange:
				if light.Doc.Kind == sceneformat.LightDirectional {
					return nil, fmt.Errorf("scenemodel: directional light %q has no range", id)
				}
			case animclip.PropertyLightInnerCone, animclip.PropertyLightOuterCone:
				if light.Doc.Kind != sceneformat.LightSpot {
					return nil, fmt.Errorf("scenemodel: %s light %q has no cone angles; only spot lights do", light.Doc.Kind, id)
				}
			}
			st := getLightState(id, light, docObj)
			prop := p
			return func(v float64) {
				applyBoundLight(st, prop, v)
			}, nil
		}

		// Camera properties: camera.*
		if p.IsCamera() {
			if cam == nil {
				return nil, fmt.Errorf("scenemodel: object %q has no 3D camera", id)
			}
			ortho := cam.Doc.EffectiveProjection() == sceneformat.ProjectionOrthographic
			if p.Name == animclip.PropertyCameraFOV && ortho {
				return nil, fmt.Errorf("scenemodel: camera.fov cannot bind to orthographic camera %q", id)
			}
			if p.Name == animclip.PropertyCameraOrthoHeight && !ortho {
				return nil, fmt.Errorf("scenemodel: camera.orthoHeight cannot bind to perspective camera %q", id)
			}
			st := getCameraState(id, cam, docObj)
			prop := p
			return func(v float64) {
				applyBoundCamera(st, prop, v)
			}, nil
		}

		// Material properties: material.*
		if p.IsMaterial() {
			states := getMatStates(id, node)
			if len(states) == 0 {
				return nil, fmt.Errorf("scenemodel: object %q has no mesh parts for %q", id, p.Name)
			}
			prop := p
			return func(v float64) {
				applyBoundMaterial(states, prop, v)
			}, nil
		}

		if node == nil {
			return nil, fmt.Errorf("scenemodel: target %q has no 3D node for %q", id, p.Name)
		}

		// 3D node transform, visibility, tint, and alpha.
		switch p.Name {
		case "x":
			return func(v float64) {
				fv := float32(v)
				tr := node.Local
				tr.Pos.X = fv
				node.SetLocal(tr)
				if docObj != nil {
					docObj.X = fv
				}
			}, nil
		case "y":
			return func(v float64) {
				fv := float32(v)
				tr := node.Local
				tr.Pos.Y = fv
				node.SetLocal(tr)
				if docObj != nil {
					docObj.Y = fv
				}
			}, nil
		case "posZ":
			return func(v float64) {
				fv := float32(v)
				tr := node.Local
				tr.Pos.Z = fv
				node.SetLocal(tr)
				if docObj != nil {
					docObj.PosZ = fv
				}
			}, nil
		case "rotX":
			rst := getRotState(node, docObj)
			return func(v float64) {
				rst.rotX = float32(v)
				applyBoundRotation(node, docObj, rst)
			}, nil
		case "rotY":
			rst := getRotState(node, docObj)
			return func(v float64) {
				rst.rotY = float32(v)
				applyBoundRotation(node, docObj, rst)
			}, nil
		case "rotZ", "rotation":
			rst := getRotState(node, docObj)
			return func(v float64) {
				rst.rotZ = float32(v)
				applyBoundRotation(node, docObj, rst)
			}, nil
		case "scaleX":
			return func(v float64) {
				fv := float32(v)
				tr := node.Local
				tr.Scale.X = fv
				node.SetLocal(tr)
				if docObj != nil {
					val := fv
					docObj.ScaleX = &val
				}
			}, nil
		case "scaleY":
			return func(v float64) {
				fv := float32(v)
				tr := node.Local
				tr.Scale.Y = fv
				node.SetLocal(tr)
				if docObj != nil {
					val := fv
					docObj.ScaleY = &val
				}
			}, nil
		case "scaleZ":
			return func(v float64) {
				fv := float32(v)
				tr := node.Local
				tr.Scale.Z = fv
				node.SetLocal(tr)
				if docObj != nil {
					val := fv
					docObj.ScaleZ = &val
				}
			}, nil
		case animclip.PropertyVisible:
			return func(v float64) {
				vis := v >= 0.5
				node.Visible = vis
				if docObj != nil {
					docObj.Visible = sceneformat.Bool(vis)
				}
			}, nil
		case animclip.PropertyTint:
			prop := p
			return func(v float64) {
				if docObj != nil {
					docObj.Tint = animclip.FormatColor(prop.Color(v))
				}
			}, nil
		case "alpha":
			states := getMatStates(id, node)
			return func(v float64) {
				fv := clampUnitF32(float32(v))
				if docObj != nil {
					val := fv
					docObj.Alpha = &val
				}
				for _, st := range states {
					st.alpha = fv
					st.alphaSet = true
					flushBoundPartAlpha(st)
				}
			}, nil
		default:
			return nil, fmt.Errorf("scenemodel: property %q is not supported by BindAnimClip", p.Name)
		}
	}
}

func applyBoundRotation(node *scene3d.Node, docObj *sceneformat.ObjectDoc, rst *boundRotState) {
	rx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rst.rotX)
	ry := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, rst.rotY)
	rz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, rst.rotZ)
	tr := node.Local
	tr.Rot = rz.Mul(ry).Mul(rx).Norm()
	node.SetLocal(tr)
	if docObj != nil {
		docObj.RotX = rst.rotX
		docObj.RotY = rst.rotY
		docObj.RotZ = rst.rotZ
	}
}

func eulerFromQuatZYX(q math3d.Quat) (x, y, z float32) {
	nx, ny, nz := q.Norm().Conj().ToEulerXYZ()
	return -nx, -ny, -nz
}

func applyBoundMaterial(states []*boundPartMatState, p animclip.Property, v float64) {
	switch p.Name {
	case animclip.PropertyMaterialBaseColor:
		rgb, a := colorToLinearRGBAlpha(p.Color(v))
		for _, st := range states {
			st.baseRGB = rgb
			st.baseColorAlpha = float32(a)
			st.baseColorSet = true
			st.part.Material.BaseColor.X = clampUnitF32(rgb.X)
			st.part.Material.BaseColor.Y = clampUnitF32(rgb.Y)
			st.part.Material.BaseColor.Z = clampUnitF32(rgb.Z)
			flushBoundPartAlpha(st)
		}
	case animclip.PropertyMaterialOpacity:
		op := clampUnitF32(float32(v))
		for _, st := range states {
			st.opacity = op
			st.opacitySet = true
			flushBoundPartAlpha(st)
		}
	case animclip.PropertyMaterialMetallic:
		f := clampUnitF32(float32(v))
		for _, st := range states {
			st.part.Material.Metallic = f
		}
	case animclip.PropertyMaterialRoughness:
		f := clampUnitF32(float32(v))
		for _, st := range states {
			st.part.Material.Roughness = f
		}
	case animclip.PropertyMaterialEmissive:
		rgb, _ := colorToLinearRGBAlpha(p.Color(v))
		for _, st := range states {
			st.emissiveRGB = rgb
			st.emissiveSet = true
			flushBoundPartEmissive(st)
		}
	case animclip.PropertyMaterialEmissiveStrength:
		s := max(float32(v), 0)
		for _, st := range states {
			st.emissiveStrength = s
			st.emissiveStrSet = true
			flushBoundPartEmissive(st)
		}
	case animclip.PropertyMaterialUVOffsetX:
		f := float32(v)
		for _, st := range states {
			st.uvOffset[0] = f
			st.part.Material.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVOffsetY:
		f := float32(v)
		for _, st := range states {
			st.uvOffset[1] = f
			st.part.Material.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVScaleX:
		f := float32(v)
		for _, st := range states {
			st.uvScale[0] = f
			st.part.Material.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVScaleY:
		f := float32(v)
		for _, st := range states {
			st.uvScale[1] = f
			st.part.Material.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		}
	case animclip.PropertyMaterialUVRotation:
		f := float32(v)
		for _, st := range states {
			st.uvRotation = f
			st.part.Material.UVRotation = f
		}
	}
}

func flushBoundPartAlpha(st *boundPartMatState) {
	w := clampUnitF32(st.init.BaseColor.W * clampUnitF32(st.baseColorAlpha) * clampUnitF32(st.opacity) * clampUnitF32(st.alpha))
	st.part.Material.BaseColor.W = w
	if w < 1 {
		st.part.Material.AlphaMode = render3d.AlphaBlend
	} else {
		st.part.Material.AlphaMode = st.init.AlphaMode
	}
}

func flushBoundPartEmissive(st *boundPartMatState) {
	str := max(st.emissiveStrength, 0)
	st.part.Material.Emissive = math3d.Vec3{
		X: max(st.emissiveRGB.X, 0) * str,
		Y: max(st.emissiveRGB.Y, 0) * str,
		Z: max(st.emissiveRGB.Z, 0) * str,
	}
}

func colorToLinearRGBAlpha(c core.Color) (math3d.Vec3, float64) {
	r, g, b, a := c.Components()
	return math3d.Vec3{
		X: render3d.SRGBToLinearChannel(float32(r)),
		Y: render3d.SRGBToLinearChannel(float32(g)),
		Z: render3d.SRGBToLinearChannel(float32(b)),
	}, a
}

func applyBoundLight(st *boundLightState, p animclip.Property, v float64) {
	l := st.light
	switch p.Name {
	case animclip.PropertyLightColor:
		l.Doc.Color = animclip.FormatColor(p.Color(v))
	case animclip.PropertyLightIntensity:
		val := max(float32(v), 0)
		l.Doc.Intensity = &val
	case animclip.PropertyLightRange:
		l.Doc.Range = max(float32(v), 0)
	case animclip.PropertyLightInnerCone:
		st.innerDeg = float32(v)
		flushBoundSpotCones(st)
	case animclip.PropertyLightOuterCone:
		st.outerDeg = float32(v)
		flushBoundSpotCones(st)
	}
	if st.docObj != nil && st.docObj.Light != nil {
		*st.docObj.Light = *l.Doc.Clone()
	}
}

func flushBoundSpotCones(st *boundLightState) {
	if st.light.Doc.Kind != sceneformat.LightSpot {
		return
	}
	outer := min(max(st.outerDeg, minAnimOuterCone), 90)
	inner := max(st.innerDeg, 0)
	if inner >= outer {
		inner = math.Nextafter32(outer, 0)
	}
	o := outer
	st.light.Doc.OuterCone = &o
	st.light.Doc.InnerCone = inner
}

func applyBoundCamera(st *boundCameraState, p animclip.Property, v float64) {
	c := st.cam
	switch p.Name {
	case animclip.PropertyCameraFOV:
		fv := min(max(float32(v), 0.001), 179.999)
		c.Doc.FOV = &fv
		c.Doc.FocalLength = nil
		c.Doc.SensorWidth = nil
		c.Doc.SensorHeight = nil
		c.Doc.SensorFit = ""
	case animclip.PropertyCameraOrthoHeight:
		fv := max(float32(v), 0.001)
		c.Doc.OrthoHeight = &fv
	case animclip.PropertyCameraNear:
		st.near = float32(v)
		flushBoundCameraPlanes(st)
	case animclip.PropertyCameraFar:
		st.far = float32(v)
		flushBoundCameraPlanes(st)
	}
	if st.docObj != nil && st.docObj.Camera != nil {
		*st.docObj.Camera = *c.Doc.Clone()
	}
}

func flushBoundCameraPlanes(st *boundCameraState) {
	near := st.near
	if st.cam.Doc.EffectiveProjection() == sceneformat.ProjectionPerspective {
		near = max(near, 0.001)
	}
	far := max(st.far, near+0.001)
	nCopy, fCopy := near, far
	st.cam.Doc.Near = &nCopy
	st.cam.Doc.Far = &fCopy
}

func findBuiltLight(built *Built, id string, node *scene3d.Node) *Light {
	for _, l := range built.Lights {
		if l != nil && l.Object == id && l.ModelNode == "" {
			return l
		}
	}
	if node != nil {
		for _, l := range built.Lights {
			if l != nil && l.Node == node {
				return l
			}
		}
	}
	return nil
}

func findBuiltCamera(built *Built, id string, node *scene3d.Node) *Camera {
	for _, c := range built.Cameras {
		if c != nil && c.Object == id {
			return c
		}
	}
	if node != nil {
		for _, c := range built.Cameras {
			if c != nil && c.Node == node {
				return c
			}
		}
	}
	return nil
}

func collectDrawablesForTarget(built *Built, id string, node *scene3d.Node) []*Drawable {
	if built.Objects[id] != nil {
		var out []*Drawable
		for _, d := range built.Drawables {
			if d != nil && d.Object == id {
				out = append(out, d)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if node == nil {
		return nil
	}
	var out []*Drawable
	var walk func(cur *scene3d.Node)
	walk = func(cur *scene3d.Node) {
		if d, ok := scene3d.AttachmentAs[*Drawable](cur, AttachmentKey); ok && d != nil {
			out = append(out, d)
		}
		for _, ch := range cur.Children() {
			walk(ch)
		}
	}
	walk(node)
	return out
}

func collectPartsForTarget(built *Built, id string, node *scene3d.Node) []*Part {
	drawables := collectDrawablesForTarget(built, id, node)
	if len(drawables) == 0 {
		return nil
	}
	var out []*Part
	for _, d := range drawables {
		for pi := range d.Parts {
			out = append(out, &d.Parts[pi])
		}
	}
	return out
}
