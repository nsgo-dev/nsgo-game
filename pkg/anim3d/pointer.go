package anim3d

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// PointerPose holds the evaluated values of one KHR_animation_pointer track
// (for example "/materials/0/pbrMetallicRoughness/baseColorFactor"). Values
// holds Stride components: 1 for a scalar, 2 for a VEC2, 3 for a VEC3/RGB, or
// 4 for a VEC4/RGBA/quaternion.
type PointerPose struct {
	Values []float32
	rest   []float32
}

// PointerSamples returns the pose's evaluated KHR_animation_pointer tracks in
// deterministic sorted pointer order, ready to pass to scenemodel.Model.ApplyPointers
// or scenemodel.Built.ApplyPointers.
func (p Pose) PointerSamples() []gltf.PointerSample {
	if len(p.Pointers) == 0 {
		return nil
	}
	keys := slices.Sorted(maps.Keys(p.Pointers))
	out := make([]gltf.PointerSample, len(keys))
	for i, k := range keys {
		out[i] = gltf.PointerSample{
			Pointer: k,
			Values:  slices.Clone(p.Pointers[k].Values),
		}
	}
	return out
}

func (p *Pose) setPointer(pointer string, values, rest []float32) {
	if p.Pointers == nil {
		p.Pointers = make(map[string]PointerPose)
	}
	p.Pointers[pointer] = PointerPose{Values: values, rest: rest}
}

func (p *Pose) copyPointers(src Pose) {
	p.Pointers = nil
	if len(src.Pointers) == 0 {
		return
	}
	p.Pointers = make(map[string]PointerPose, len(src.Pointers))
	for k, v := range src.Pointers {
		p.Pointers[k] = PointerPose{Values: slices.Clone(v.Values), rest: v.rest}
	}
}

func pointerValAt(vals []float32, i int) float32 {
	if i < len(vals) {
		return vals[i]
	}
	return 0
}

func isNodeRotationPointer(pointer string) bool {
	_, prop, ok := parseNodePointer(pointer)
	return ok && prop == "rotation"
}

func isNodeScalePointer(pointer string) bool {
	_, prop, ok := parseNodePointer(pointer)
	return ok && prop == "scale"
}

func parseNodePointer(pointer string) (nodeIdx int, prop string, ok bool) {
	if !strings.HasPrefix(pointer, "/nodes/") {
		return -1, "", false
	}
	seg, valid := splitGLTFJSONPointer(pointer)
	if !valid || len(seg) != 3 || seg[0] != "nodes" {
		return -1, "", false
	}
	idx, err := strconv.Atoi(seg[1])
	if err != nil || idx < 0 || strconv.Itoa(idx) != seg[1] {
		return -1, "", false
	}
	return idx, seg[2], true
}

var gltfPointerUnescaper = strings.NewReplacer("~1", "/", "~0", "~")

func splitGLTFJSONPointer(pointer string) ([]string, bool) {
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	seg := strings.Split(pointer[1:], "/")
	for i, s := range seg {
		for j := 0; j < len(s); j++ {
			if s[j] == '~' && (j+1 == len(s) || (s[j+1] != '0' && s[j+1] != '1')) {
				return nil, false
			}
		}
		seg[i] = gltfPointerUnescaper.Replace(s)
	}
	return seg, true
}

func pointerIndex(s string, n int) (int, bool) {
	i, err := strconv.Atoi(s)
	if err != nil || i < 0 || i >= n || strconv.Itoa(i) != s {
		return 0, false
	}
	return i, true
}

// defaultRestForPointer returns a fallback rest value of length stride when the
// document cannot supply one (e.g., for custom or synthetic pointer channels).
func defaultRestForPointer(pointer string, stride int) []float32 {
	if stride <= 0 {
		return nil
	}
	out := make([]float32, stride)
	switch {
	case stride == 4 && isNodeRotationPointer(pointer):
		out[3] = 1
	case stride == 3 && isNodeScalePointer(pointer):
		out[0], out[1], out[2] = 1, 1, 1
	case stride == 2 && strings.HasSuffix(pointer, "/extensions/KHR_texture_transform/scale"):
		out[0], out[1] = 1, 1
	case stride == 1 && gltf.IsNodeVisibilityPointer(pointer):
		// KHR_node_visibility visible defaults to true.
		out[0] = 1
	}
	return out
}

// readDocumentPointer extracts the rest/initial value of pointer from doc
// without mutating doc. When pointer cannot be resolved or doc is nil, it falls
// back to defaultRestForPointer(pointer, stride).
func readDocumentPointer(doc *gltf.Document, pointer string, stride int) []float32 {
	if doc == nil || stride <= 0 {
		return defaultRestForPointer(pointer, stride)
	}
	seg, ok := splitGLTFJSONPointer(pointer)
	if !ok || len(seg) < 3 {
		return defaultRestForPointer(pointer, stride)
	}
	switch seg[0] {
	case "nodes":
		i, ok := pointerIndex(seg[1], len(doc.Nodes))
		if ok && stride == 1 && gltf.IsNodeVisibilityPointer(pointer) {
			if doc.Nodes[i].Hidden {
				return []float32{0}
			}
			return []float32{1}
		}
		if !ok || len(seg) != 3 {
			break
		}
		n := &doc.Nodes[i]
		tr := math3d.Transform{Pos: n.Translation, Rot: n.Rotation.Norm(), Scale: n.Scale}
		if n.HasMatrix {
			if pos, rot, scale, ok := n.LocalMatrix.Decompose(); ok {
				tr = math3d.Transform{Pos: pos, Rot: rot, Scale: scale}
			}
		}
		switch seg[2] {
		case "translation":
			if stride == 3 {
				return []float32{tr.Pos.X, tr.Pos.Y, tr.Pos.Z}
			}
		case "rotation":
			if stride == 4 {
				q := tr.Rot.Norm()
				return []float32{q.X, q.Y, q.Z, q.W}
			}
		case "scale":
			if stride == 3 {
				return []float32{tr.Scale.X, tr.Scale.Y, tr.Scale.Z}
			}
		case "weights":
			w := gltf.ResolveWeights(doc, i)
			if len(w) == stride {
				return slices.Clone(w)
			}
			out := make([]float32, stride)
			copy(out, w)
			return out
		}
	case "materials":
		i, ok := pointerIndex(seg[1], len(doc.Materials))
		if !ok {
			break
		}
		if v := readMaterialPointer(&doc.Materials[i], seg[2:], stride); v != nil {
			return v
		}
	case "cameras":
		i, ok := pointerIndex(seg[1], len(doc.Cameras))
		if !ok || len(seg) != 4 || stride != 1 {
			break
		}
		c := &doc.Cameras[i]
		if string(c.Type) != seg[2] {
			break
		}
		switch seg[2] + "/" + seg[3] {
		case "perspective/yfov":
			return []float32{c.YFOV}
		case "perspective/aspectRatio":
			return []float32{c.AspectRatio}
		case "orthographic/xmag":
			return []float32{c.XMag}
		case "orthographic/ymag":
			return []float32{c.YMag}
		case "perspective/znear", "orthographic/znear":
			return []float32{c.ZNear}
		case "perspective/zfar", "orthographic/zfar":
			return []float32{c.ZFar}
		}
	case "extensions":
		if len(seg) < 5 || seg[1] != "KHR_lights_punctual" || seg[2] != "lights" {
			break
		}
		i, ok := pointerIndex(seg[3], len(doc.Lights))
		if !ok {
			break
		}
		l := &doc.Lights[i]
		switch key := strings.Join(seg[4:], "/"); {
		case key == "color" && stride == 3:
			return []float32{l.Color[0], l.Color[1], l.Color[2]}
		case key == "intensity" && stride == 1:
			return []float32{l.Intensity}
		case key == "range" && stride == 1:
			return []float32{l.Range}
		case key == "spot/innerConeAngle" && stride == 1:
			return []float32{l.InnerCone}
		case key == "spot/outerConeAngle" && stride == 1:
			return []float32{l.OuterCone}
		}
	}
	return defaultRestForPointer(pointer, stride)
}

func readMaterialPointer(m *gltf.Material, seg []string, stride int) []float32 {
	key := strings.Join(seg, "/")
	switch {
	case key == "pbrMetallicRoughness/baseColorFactor" && stride == 4:
		return []float32{m.BaseColorFactor.X, m.BaseColorFactor.Y, m.BaseColorFactor.Z, m.BaseColorFactor.W}
	case key == "pbrMetallicRoughness/metallicFactor" && stride == 1:
		return []float32{m.MetallicFactor}
	case key == "pbrMetallicRoughness/roughnessFactor" && stride == 1:
		return []float32{m.RoughnessFactor}
	case key == "emissiveFactor" && stride == 3:
		return []float32{m.EmissiveFactor.X, m.EmissiveFactor.Y, m.EmissiveFactor.Z}
	case key == "alphaCutoff" && stride == 1:
		return []float32{m.AlphaCutoff}
	case key == "normalTexture/scale" && stride == 1:
		if m.NormalTexture != nil {
			return []float32{m.NormalTexture.Scale}
		}
		return []float32{1}
	case key == "occlusionTexture/strength" && stride == 1:
		if m.OcclusionTexture != nil {
			return []float32{m.OcclusionTexture.Strength}
		}
		return []float32{1}
	case key == "extensions/KHR_materials_emissive_strength/emissiveStrength" && stride == 1:
		s, err := m.EmissiveStrength()
		if err != nil {
			return []float32{1}
		}
		return []float32{s}
	case key == "extensions/KHR_materials_ior/ior" && stride == 1:
		ior, err := m.IOR()
		if err != nil {
			return []float32{1.5}
		}
		return []float32{ior}
	case key == "extensions/KHR_materials_transmission/transmissionFactor" && stride == 1:
		if m.Transmission != nil {
			return []float32{m.Transmission.Factor}
		}
		return []float32{0}
	case key == "extensions/KHR_materials_clearcoat/clearcoatFactor" && stride == 1:
		if m.Clearcoat != nil {
			return []float32{m.Clearcoat.Factor}
		}
		return []float32{0}
	case key == "extensions/KHR_materials_clearcoat/clearcoatRoughnessFactor" && stride == 1:
		if m.Clearcoat != nil {
			return []float32{m.Clearcoat.RoughnessFactor}
		}
		return []float32{0}
	case strings.HasPrefix(key, "extensions/KHR_materials_"):
		return readMaterialLobePointer(m, key, stride)
	}
	slot, prop, ok := strings.Cut(key, "/extensions/KHR_texture_transform/")
	if !ok {
		return nil
	}
	var ref *gltf.TextureRef
	switch slot {
	case "pbrMetallicRoughness/baseColorTexture":
		ref = m.BaseColorTexture
	case "pbrMetallicRoughness/metallicRoughnessTexture":
		ref = m.MetallicRoughnessTexture
	case "normalTexture":
		ref = m.NormalTexture
	case "occlusionTexture":
		ref = m.OcclusionTexture
	case "emissiveTexture":
		ref = m.EmissiveTexture
	default:
		return nil
	}
	tr := gltf.DefaultTextureTransform()
	if ref != nil && ref.Transform != nil {
		tr = *ref.Transform
	}
	switch {
	case prop == "offset" && stride == 2:
		return []float32{tr.Offset[0], tr.Offset[1]}
	case prop == "scale" && stride == 2:
		return []float32{tr.Scale[0], tr.Scale[1]}
	case prop == "rotation" && stride == 1:
		return []float32{tr.Rotation}
	}
	return nil
}

// readMaterialLobePointer returns the rest value of a KHR_materials_sheen, KHR_materials_specular, KHR_materials_anisotropy or KHR_materials_iridescence property key names, or the extension's default for it when m does not carry the extension, so a material without one blends from what glTF draws it with. It returns nil for any other key or a stride the property does not have.
func readMaterialLobePointer(m *gltf.Material, key string, stride int) []float32 {
	vec3 := func(v math3d.Vec3) []float32 { return []float32{v.X, v.Y, v.Z} }
	sheen := gltf.Sheen{}
	if m.Sheen != nil {
		sheen = *m.Sheen
	}
	specular := gltf.Specular{Factor: 1, ColorFactor: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	if m.Specular != nil {
		specular = *m.Specular
	}
	anisotropy := gltf.Anisotropy{}
	if m.Anisotropy != nil {
		anisotropy = *m.Anisotropy
	}
	iridescence := gltf.Iridescence{IOR: 1.3, ThicknessMinimum: 100, ThicknessMaximum: 400}
	if m.Iridescence != nil {
		iridescence = *m.Iridescence
	}
	switch {
	case key == "extensions/KHR_materials_sheen/sheenColorFactor" && stride == 3:
		return vec3(sheen.ColorFactor)
	case key == "extensions/KHR_materials_sheen/sheenRoughnessFactor" && stride == 1:
		return []float32{sheen.RoughnessFactor}
	case key == "extensions/KHR_materials_specular/specularFactor" && stride == 1:
		return []float32{specular.Factor}
	case key == "extensions/KHR_materials_specular/specularColorFactor" && stride == 3:
		return vec3(specular.ColorFactor)
	case key == "extensions/KHR_materials_anisotropy/anisotropyStrength" && stride == 1:
		return []float32{anisotropy.Strength}
	case key == "extensions/KHR_materials_anisotropy/anisotropyRotation" && stride == 1:
		return []float32{anisotropy.Rotation}
	case key == "extensions/KHR_materials_iridescence/iridescenceFactor" && stride == 1:
		return []float32{iridescence.Factor}
	case key == "extensions/KHR_materials_iridescence/iridescenceIor" && stride == 1:
		return []float32{iridescence.IOR}
	case key == "extensions/KHR_materials_iridescence/iridescenceThicknessMinimum" && stride == 1:
		return []float32{iridescence.ThicknessMinimum}
	case key == "extensions/KHR_materials_iridescence/iridescenceThicknessMaximum" && stride == 1:
		return []float32{iridescence.ThicknessMaximum}
	}
	return nil
}

// samplePointerChannelInto evaluates ch at tSec (in seconds) using STEP,
// LINEAR (slerp for node rotations), or CUBICSPLINE (Hermite spline, normalized
// for node rotations), writing Stride floats into *dst without reallocating
// when capacity suffices.
func samplePointerChannelInto(ch *gltf.PointerChannel, tSec float64, cursor *int, dst *[]float32) bool {
	n := len(ch.Times)
	stride := ch.Stride
	if n == 0 || stride <= 0 {
		return false
	}
	isCubic := ch.Interpolation == gltf.InterpolationCubicSpline
	keyMult := 1
	if isCubic {
		keyMult = 3
	}
	if len(ch.Values) < n*keyMult*stride {
		return false
	}
	isQuat := stride == 4 && isNodeRotationPointer(ch.Pointer)

	writeRaw := func(vals []float32) bool {
		out := growFloat32(*dst, stride)
		if isQuat {
			q := math3d.Quat{X: vals[0], Y: vals[1], Z: vals[2], W: vals[3]}.Norm()
			out[0], out[1], out[2], out[3] = q.X, q.Y, q.Z, q.W
		} else {
			copy(out, vals[:stride])
		}
		*dst = out
		return true
	}

	if math.IsNaN(tSec) || math.IsInf(tSec, 0) || tSec <= float64(ch.Times[0]) || n == 1 {
		off := keyValOffset(0, stride, isCubic)
		return writeRaw(ch.Values[off : off+stride])
	}
	if tSec >= float64(ch.Times[n-1]) {
		off := keyValOffset(n-1, stride, isCubic)
		return writeRaw(ch.Values[off : off+stride])
	}

	i := findKeyframeIndex(ch.Times, tSec, cursor)

	// A bool such as a node's KHR_node_visibility visible steps whatever the sampler says, as KHR_animation_pointer requires; keyValOffset skips a CUBICSPLINE key's in-tangent.
	if ch.Interpolation == gltf.InterpolationStep || gltf.IsNodeVisibilityPointer(ch.Pointer) {
		off := keyValOffset(i, stride, isCubic)
		return writeRaw(ch.Values[off : off+stride])
	}

	t0 := float64(ch.Times[i])
	t1 := float64(ch.Times[i+1])
	dt := t1 - t0
	if dt <= 0 {
		off := keyValOffset(i, stride, isCubic)
		return writeRaw(ch.Values[off : off+stride])
	}
	s := math3d.Clamp(float32((tSec-t0)/dt), 0, 1)

	out := growFloat32(*dst, stride)
	if isCubic {
		dt32 := float32(dt)
		v0Off := (i*3 + 1) * stride
		b0Off := (i*3 + 2) * stride
		a1Off := ((i+1)*3 + 0) * stride
		v1Off := ((i+1)*3 + 1) * stride
		s2 := s * s
		s3 := s2 * s
		h00 := 2*s3 - 3*s2 + 1
		h10 := (s3 - 2*s2 + s) * dt32
		h01 := -2*s3 + 3*s2
		h11 := (s3 - s2) * dt32
		vals := ch.Values
		for k := range stride {
			out[k] = h00*vals[v0Off+k] + h10*vals[b0Off+k] + h01*vals[v1Off+k] + h11*vals[a1Off+k]
		}
		if isQuat {
			q := math3d.Quat{X: out[0], Y: out[1], Z: out[2], W: out[3]}.Norm()
			out[0], out[1], out[2], out[3] = q.X, q.Y, q.Z, q.W
		}
		*dst = out
		return true
	}

	// LINEAR interpolation.
	off0 := i * stride
	off1 := (i + 1) * stride
	v0 := ch.Values[off0 : off0+stride]
	v1 := ch.Values[off1 : off1+stride]
	if isQuat {
		a := math3d.Quat{X: v0[0], Y: v0[1], Z: v0[2], W: v0[3]}
		b := math3d.Quat{X: v1[0], Y: v1[1], Z: v1[2], W: v1[3]}
		q := a.Slerp(b, s)
		out[0], out[1], out[2], out[3] = q.X, q.Y, q.Z, q.W
	} else {
		for k := range stride {
			out[k] = math3d.Lerp(v0[k], v1[k], s)
		}
	}
	*dst = out
	return true
}

func (c *Clip) samplePointers(p *Pose, tSec float64) {
	if len(c.Pointers) == 0 {
		return
	}
	for i := range c.Pointers {
		ch := &c.Pointers[i]
		cursor := 0
		var vals []float32
		if !samplePointerChannelInto(ch, tSec, &cursor, &vals) {
			continue
		}
		var rest []float32
		if c.pointerRest != nil {
			rest = c.pointerRest[ch.Pointer]
		}
		if len(rest) == 0 {
			rest = defaultRestForPointer(ch.Pointer, ch.Stride)
		}
		p.setPointer(ch.Pointer, vals, rest)
	}
}

// blendPointerSlices blends prev and curr by alpha in [0, 1] into *dst.
func blendPointerSlices(pointer string, prev, curr []float32, alpha float32, dst *[]float32) {
	n := max(len(prev), len(curr))
	if n == 0 {
		*dst = (*dst)[:0]
		return
	}
	out := growFloat32(*dst, n)
	if n == 4 && isNodeRotationPointer(pointer) {
		qa := math3d.QuatIdentity()
		if len(prev) == 4 {
			qa = math3d.Quat{X: prev[0], Y: prev[1], Z: prev[2], W: prev[3]}
		}
		qb := math3d.QuatIdentity()
		if len(curr) == 4 {
			qb = math3d.Quat{X: curr[0], Y: curr[1], Z: curr[2], W: curr[3]}
		}
		q := qa.Slerp(qb, alpha)
		out[0], out[1], out[2], out[3] = q.X, q.Y, q.Z, q.W
		*dst = out
		return
	}
	for k := range n {
		out[k] = math3d.Lerp(pointerValAt(prev, k), pointerValAt(curr, k), alpha)
	}
	*dst = out
}

// blendPointers blends Pose.Pointers across weighted poses. A pose missing a
// pointer contributes that pointer's rest value (matching blendMorphs).
func blendPointers(poses []Pose, weights []float32, invTotal float32) map[string]PointerPose {
	var out Pose
	for i, p := range poses {
		if weights[i] <= 0 {
			continue
		}
		for ptr, m := range p.Pointers {
			if _, ok := out.Pointers[ptr]; ok {
				continue
			}
			n := len(m.Values)
			if n == 0 {
				continue
			}
			if n == 4 && isNodeRotationPointer(ptr) {
				var qSum math3d.Quat
				var ref math3d.Quat
				hasRef := false
				for k, q := range poses {
					if weights[k] <= 0 {
						continue
					}
					src := m.rest
					if other, ok := q.Pointers[ptr]; ok {
						src = other.Values
					}
					qq := math3d.QuatIdentity()
					if len(src) == 4 {
						qq = math3d.Quat{X: src[0], Y: src[1], Z: src[2], W: src[3]}.Norm()
					}
					if !hasRef {
						ref = qq
						hasRef = true
					} else if qq.Dot(ref) < 0 {
						qq = math3d.Quat{X: -qq.X, Y: -qq.Y, Z: -qq.Z, W: -qq.W}
					}
					w := weights[k] * invTotal
					qSum.X += qq.X * w
					qSum.Y += qq.Y * w
					qSum.Z += qq.Z * w
					qSum.W += qq.W * w
				}
				qn := qSum.Norm()
				out.setPointer(ptr, []float32{qn.X, qn.Y, qn.Z, qn.W}, m.rest)
				continue
			}
			values := make([]float32, n)
			for k, q := range poses {
				if weights[k] <= 0 {
					continue
				}
				src := m.rest
				if other, ok := q.Pointers[ptr]; ok {
					src = other.Values
				}
				w := weights[k] * invTotal
				for j := range values {
					values[j] += pointerValAt(src, j) * w
				}
			}
			out.setPointer(ptr, values, m.rest)
		}
	}
	return out.Pointers
}

func pointerDelta(target, ref Pose) map[string]PointerPose {
	var out Pose
	for ptr, m := range target.Pointers {
		origin := m.rest
		if r, ok := ref.Pointers[ptr]; ok {
			origin = r.Values
		}
		n := len(m.Values)
		if n == 0 {
			continue
		}
		if n == 4 && isNodeRotationPointer(ptr) {
			tRot := math3d.Quat{X: m.Values[0], Y: m.Values[1], Z: m.Values[2], W: m.Values[3]}.Norm()
			rRot := math3d.QuatIdentity()
			if len(origin) == 4 {
				rRot = math3d.Quat{X: origin[0], Y: origin[1], Z: origin[2], W: origin[3]}.Norm()
			}
			d := tRot.Mul(rRot.Conj()).Norm()
			if d.W < 0 {
				d = math3d.Quat{X: -d.X, Y: -d.Y, Z: -d.Z, W: -d.W}
			}
			out.setPointer(ptr, []float32{d.X, d.Y, d.Z, d.W}, m.rest)
			continue
		}
		if n == 3 && isNodeScalePointer(ptr) {
			delta := make([]float32, 3)
			for i := range 3 {
				r := float32(1)
				if i < len(origin) {
					r = origin[i]
				}
				delta[i] = safeDivOne(m.Values[i], r)
			}
			out.setPointer(ptr, delta, m.rest)
			continue
		}
		delta := slices.Clone(m.Values)
		for i := range delta {
			delta[i] -= pointerValAt(origin, i)
		}
		out.setPointer(ptr, delta, m.rest)
	}
	return out.Pointers
}

func layerPointers(base, overlay Pose, strength float32, mask *BoneMask, add bool) map[string]PointerPose {
	var out Pose
	out.copyPointers(base)
	for ptr, m := range overlay.Pointers {
		w := strength
		if mask != nil {
			if nodeIdx, _, ok := parseNodePointer(ptr); ok {
				w *= mask.Weight(nodeIdx)
			}
		}
		if w <= 0 || len(m.Values) == 0 {
			continue
		}
		below, ok := out.Pointers[ptr]
		if !ok {
			initVals := make([]float32, len(m.Values))
			if len(m.rest) > 0 {
				copy(initVals, m.rest)
			} else {
				copy(initVals, defaultRestForPointer(ptr, len(m.Values)))
			}
			below = PointerPose{Values: initVals, rest: m.rest}
			out.setPointer(ptr, below.Values, m.rest)
		}
		n := min(len(below.Values), len(m.Values))
		if n == 4 && isNodeRotationPointer(ptr) {
			bRot := math3d.Quat{X: below.Values[0], Y: below.Values[1], Z: below.Values[2], W: below.Values[3]}.Norm()
			oRot := math3d.Quat{X: m.Values[0], Y: m.Values[1], Z: m.Values[2], W: m.Values[3]}.Norm()
			var res math3d.Quat
			if add {
				scaled := math3d.QuatIdentity().Slerp(oRot, w)
				res = scaled.Mul(bRot).Norm()
			} else {
				res = bRot.Slerp(oRot, w)
			}
			below.Values[0], below.Values[1], below.Values[2], below.Values[3] = res.X, res.Y, res.Z, res.W
			continue
		}
		if n == 3 && isNodeScalePointer(ptr) && add {
			for i := range 3 {
				below.Values[i] *= math3d.Lerp(1, m.Values[i], w)
			}
			continue
		}
		for i := range n {
			if add {
				below.Values[i] += w * m.Values[i]
			} else {
				below.Values[i] = math3d.Lerp(below.Values[i], m.Values[i], w)
			}
		}
	}
	return out.Pointers
}
