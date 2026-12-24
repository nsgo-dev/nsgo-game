package gltf

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf/internal/meshopt"
)

// MeshoptOptions configures [CompressGLB]. A zero bit count takes its default.
type MeshoptOptions struct {
	// KHR writes KHR_meshopt_compression with version 1 of the attribute codec, which compresses better, instead of EXT_meshopt_compression with version 0, which more viewers read.
	KHR bool
	// PositionBits is the mantissa precision, 1 to 24, of POSITION attributes stored with the EXPONENTIAL filter and one exponent per component of each accessor (default 16).
	PositionBits int
	// NormalBits is the octahedral precision, 2 to 16, of NORMAL attributes, stored as normalized bytes up to 8 bits and normalized shorts above (default 8).
	NormalBits int
	// TangentBits is the octahedral precision, 2 to 16, of TANGENT attributes, stored like normals with the handedness kept exact (default 8).
	TangentBits int
	// RotationBits is the precision, 4 to 16, of LINEAR and STEP rotation keyframes stored with the QUATERNION filter as normalized shorts (default 12).
	RotationBits int
	// Lossless keeps every accessor's bytes: float accessors use the attribute codec without a filter, nothing adds KHR_mesh_quantization, and the bit counts are unused. A view takes OCTAHEDRAL (normalized-integer normals and tangents), QUATERNION (normalized-short rotation keyframes), COLOR (normalized-integer COLOR_n under KHR) or the TRIANGLES codec only when its stream decodes back to the same bytes; otherwise it gets the attribute codec or INDICES.
	Lossless bool
}

func (o MeshoptOptions) withDefaults() (MeshoptOptions, error) {
	for _, f := range []struct {
		name          string
		v             *int
		def, min, max int
	}{
		{"PositionBits", &o.PositionBits, 16, 1, 24},
		{"NormalBits", &o.NormalBits, 8, 2, 16},
		{"TangentBits", &o.TangentBits, 8, 2, 16},
		{"RotationBits", &o.RotationBits, 12, 4, 16},
	} {
		if *f.v == 0 {
			*f.v = f.def
		}
		if *f.v < f.min || *f.v > f.max {
			return o, fmt.Errorf("gltf: MeshoptOptions.%s %d is not between %d and %d", f.name, *f.v, f.min, f.max)
		}
	}
	return o, nil
}

// Accessor roles that pick a meshopt mode and filter for the bufferView behind them.
const (
	roleOther = iota + 1
	rolePosition
	roleNormal
	roleTangent
	roleRotation
	roleTriangles
	roleIndices
	roleColor
)

const extMeshQuantization = "KHR_mesh_quantization"

// CompressGLB returns a binary glTF 2.0 (.glb) document data with its accessor bufferViews compressed by meshopt, as gltfpack does: triangle lists with the TRIANGLES codec and other index lists with INDICES, POSITION with the EXPONENTIAL filter, NORMAL and TANGENT with OCTAHEDRAL as normalized integers (adding KHR_mesh_quantization), LINEAR and STEP rotation keyframes with QUATERNION, and every other bufferView whose elements are a multiple of 4 bytes with the lossless attribute codec.
//
// The decoded bufferViews move to a fallback buffer without data, so the extension is required. data must keep all its binary data in the GLB's BIN chunk and must not already use meshopt. BufferViews that images, sparse accessors or extensions read, and those holding non-finite values for a lossy filter, are kept uncompressed. POSITION accessors get the bounds of their decoded values, and the min and max of re-encoded normals, tangents, rotations and colors are dropped. Normalized-integer COLOR_n accessors use the COLOR filter under KHR. With [MeshoptOptions.Lossless], every accessor and its JSON stay exact instead. The output is deterministic, and data is returned unchanged when nothing can be compressed.
func CompressGLB(data []byte, opts MeshoptOptions) ([]byte, error) {
	opts, err := opts.withDefaults()
	if err != nil {
		return nil, err
	}
	jsonChunk, bin, err := parseGLB(data)
	if err != nil {
		return nil, err
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(jsonChunk, &root); err != nil {
		return nil, fmt.Errorf("gltf: CompressGLB: parse JSON: %w", err)
	}
	var doc struct {
		ExtensionsUsed []string        `json:"extensionsUsed"`
		Buffers        []rawBuffer     `json:"buffers"`
		BufferViews    []rawBufferView `json:"bufferViews"`
		Accessors      []rawAccessor   `json:"accessors"`
		Meshes         []struct {
			Primitives []struct {
				Attributes map[string]int   `json:"attributes"`
				Indices    *int             `json:"indices"`
				Mode       *int             `json:"mode"`
				Targets    []map[string]int `json:"targets"`
			} `json:"primitives"`
		} `json:"meshes"`
		Animations []struct {
			Channels []struct {
				Sampler int `json:"sampler"`
				Target  struct {
					Path string `json:"path"`
				} `json:"target"`
			} `json:"channels"`
			Samplers []struct {
				Input         int    `json:"input"`
				Output        int    `json:"output"`
				Interpolation string `json:"interpolation"`
			} `json:"samplers"`
		} `json:"animations"`
	}
	if err := json.Unmarshal(jsonChunk, &doc); err != nil {
		return nil, fmt.Errorf("gltf: CompressGLB: parse JSON: %w", err)
	}
	if slices.Contains(doc.ExtensionsUsed, extMeshoptEXT) || slices.Contains(doc.ExtensionsUsed, extMeshoptKHR) {
		return nil, errors.New("gltf: CompressGLB: the document already uses meshopt compression")
	}
	if len(doc.Buffers) == 0 {
		return data, nil
	}
	if len(doc.Buffers) > 1 || doc.Buffers[0].URI != "" {
		return nil, errors.New("gltf: CompressGLB needs a GLB whose only buffer is its BIN chunk")
	}
	if doc.Buffers[0].ByteLength > len(bin) {
		return nil, fmt.Errorf("gltf: CompressGLB: buffer 0 byteLength %d exceeds the BIN chunk's %d bytes", doc.Buffers[0].ByteLength, len(bin))
	}

	roles := make([]int, len(doc.Accessors))
	assign := func(acc, role int) {
		if acc < 0 || acc >= len(roles) {
			return
		}
		switch prev := roles[acc]; {
		case prev == 0 || prev == role:
			roles[acc] = role
		case (prev == roleTriangles || prev == roleIndices) && (role == roleTriangles || role == roleIndices):
			roles[acc] = roleIndices
		default:
			roles[acc] = roleOther
		}
	}
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			for name, acc := range p.Attributes {
				switch name {
				case "POSITION":
					assign(acc, rolePosition)
				case "NORMAL":
					assign(acc, roleNormal)
				case "TANGENT":
					assign(acc, roleTangent)
				default:
					if strings.HasPrefix(name, "COLOR_") {
						assign(acc, roleColor)
						break
					}
					assign(acc, roleOther)
				}
			}
			for _, t := range p.Targets {
				for _, acc := range t {
					assign(acc, roleOther)
				}
			}
			if p.Indices != nil {
				if p.Mode == nil || *p.Mode == 4 {
					assign(*p.Indices, roleTriangles)
				} else {
					assign(*p.Indices, roleIndices)
				}
			}
		}
	}
	for _, a := range doc.Animations {
		for _, s := range a.Samplers {
			assign(s.Input, roleOther)
		}
		for _, ch := range a.Channels {
			if ch.Sampler < 0 || ch.Sampler >= len(a.Samplers) {
				continue
			}
			s := a.Samplers[ch.Sampler]
			if ch.Target.Path == "rotation" && s.Interpolation != "CUBICSPLINE" {
				assign(s.Output, roleRotation)
			} else {
				assign(s.Output, roleOther)
			}
		}
	}

	// Only bufferViews read through accessors' own bufferView field may change; any other reference (images, sparse data, extensions) keeps its view as is.
	var tree any
	if err := json.Unmarshal(jsonChunk, &tree); err != nil {
		return nil, fmt.Errorf("gltf: CompressGLB: parse JSON: %w", err)
	}
	pinned := make(map[int]bool)
	if obj, ok := tree.(map[string]any); ok {
		for key, v := range obj {
			if key == "accessors" {
				if list, ok := v.([]any); ok {
					for _, acc := range list {
						if a, ok := acc.(map[string]any); ok {
							for k, field := range a {
								if k != "bufferView" {
									collectBufferViewRefs(field, pinned)
								}
							}
						}
					}
				}
				continue
			}
			collectBufferViewRefs(v, pinned)
		}
	}
	viewAccessors := make([][]int, len(doc.BufferViews))
	for i, a := range doc.Accessors {
		if a.BufferView != nil && *a.BufferView >= 0 && *a.BufferView < len(viewAccessors) {
			viewAccessors[*a.BufferView] = append(viewAccessors[*a.BufferView], i)
		}
	}

	ext := extMeshoptEXT
	version := 0
	if opts.KHR {
		ext, version = extMeshoptKHR, 1
	}
	plans := make([]*meshoptPlan, len(doc.BufferViews))
	quantized := false
	srcBin := bin[:doc.Buffers[0].ByteLength]
	for i, v := range doc.BufferViews {
		if pinned[i] || len(viewAccessors[i]) == 0 || v.Buffer != 0 || v.ByteLength <= 0 || v.ByteOffset < 0 || v.ByteOffset > len(srcBin)-v.ByteLength {
			continue
		}
		raw := srcBin[v.ByteOffset : v.ByteOffset+v.ByteLength]
		plan, err := planMeshoptView(v, raw, doc.Accessors, viewAccessors[i], roles, opts)
		if err != nil {
			return nil, fmt.Errorf("gltf: CompressGLB: bufferView %d: %w", i, err)
		}
		if plan == nil {
			continue
		}
		err = plan.encode(version)
		if err == nil && opts.Lossless && (plan.filter != "" || plan.mode == "TRIANGLES") {
			decoded := make([]byte, len(raw))
			view := meshoptView{ext: ext, source: plan.encoded, stride: plan.stride, count: plan.count, mode: plan.mode, filter: plan.filter}
			if view.decode(decoded) != nil || !bytes.Equal(decoded, raw) {
				// The filter or the triangle rotation changed the bytes: keep them with the lossless codec of the same layout.
				mode := "ATTRIBUTES"
				if plan.mode == "TRIANGLES" {
					mode = "INDICES"
				}
				plan = &meshoptPlan{mode: mode, data: raw, stride: plan.stride, count: plan.count}
				err = plan.encode(version)
			}
		}
		if errors.Is(err, meshopt.ErrLayout) && plan.mode == "INDICES" {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("gltf: CompressGLB: bufferView %d: %w", i, err)
		}
		quantized = quantized || plan.quantized
		plans[i] = plan
	}
	if !slices.ContainsFunc(plans, func(p *meshoptPlan) bool { return p != nil }) {
		return data, nil
	}

	var viewMaps, accessorMaps, bufferMaps []map[string]json.RawMessage
	if err := unmarshalField(root, "bufferViews", &viewMaps); err != nil {
		return nil, err
	}
	if err := unmarshalField(root, "accessors", &accessorMaps); err != nil {
		return nil, err
	}
	if err := unmarshalField(root, "buffers", &bufferMaps); err != nil {
		return nil, err
	}
	var out []byte
	fallbackLen := 0
	align := func(n int) int { return (n + 3) &^ 3 }
	for i, v := range doc.BufferViews {
		p := plans[i]
		if p == nil {
			if v.Buffer == 0 && v.ByteOffset >= 0 && v.ByteLength >= 0 && v.ByteOffset <= len(srcBin)-v.ByteLength {
				out = append(out, make([]byte, align(len(out))-len(out))...)
				if err := setJSON(viewMaps[i], "byteOffset", len(out)); err != nil {
					return nil, err
				}
				out = append(out, srcBin[v.ByteOffset:v.ByteOffset+v.ByteLength]...)
			}
			continue
		}
		out = append(out, make([]byte, align(len(out))-len(out))...)
		vm := viewMaps[i]
		payload := map[string]any{
			"buffer":     0,
			"byteOffset": len(out),
			"byteLength": len(p.encoded),
			"byteStride": p.stride,
			"count":      p.count,
			"mode":       p.mode,
		}
		if p.filter != "" {
			payload["filter"] = p.filter
		}
		out = append(out, p.encoded...)
		exts := map[string]json.RawMessage{}
		if raw, ok := vm["extensions"]; ok {
			if err := json.Unmarshal(raw, &exts); err != nil {
				return nil, fmt.Errorf("gltf: CompressGLB: bufferView %d extensions: %w", i, err)
			}
		}
		encodedPayload, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		exts[ext] = encodedPayload
		for key, val := range map[string]any{"buffer": 1, "byteOffset": fallbackLen, "byteLength": len(p.data), "extensions": exts} {
			if err := setJSON(vm, key, val); err != nil {
				return nil, err
			}
		}
		if p.viewStride > 0 {
			if err := setJSON(vm, "byteStride", p.viewStride); err != nil {
				return nil, err
			}
		} else if p.filter == "QUATERNION" {
			delete(vm, "byteStride")
		}
		fallbackLen = align(fallbackLen + len(p.data))
		for acc, edit := range p.accessors {
			am := accessorMaps[acc]
			for key, val := range edit {
				if val == nil {
					delete(am, key)
				} else if err := setJSON(am, key, val); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := setJSON(bufferMaps[0], "byteLength", len(out)); err != nil {
		return nil, err
	}
	fallbackExt, err := json.Marshal(map[string]any{ext: map[string]bool{"fallback": true}})
	if err != nil {
		return nil, err
	}
	bufferMaps = append(bufferMaps, map[string]json.RawMessage{})
	if err := setJSON(bufferMaps[1], "byteLength", fallbackLen); err != nil {
		return nil, err
	}
	bufferMaps[1]["extensions"] = fallbackExt
	required := []string{ext}
	if quantized {
		required = append(required, extMeshQuantization)
	}
	for _, list := range []string{"extensionsUsed", "extensionsRequired"} {
		var names []string
		if err := unmarshalField(root, list, &names); err != nil {
			return nil, err
		}
		for _, name := range required {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		if err := setJSON(root, list, names); err != nil {
			return nil, err
		}
	}
	for key, val := range map[string]any{"bufferViews": viewMaps, "accessors": accessorMaps, "buffers": bufferMaps} {
		if err := setJSON(root, key, val); err != nil {
			return nil, err
		}
	}
	newJSON, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	return glb.Encode(newJSON, out)
}

// collectBufferViewRefs records every integer "bufferView" field under v.
func collectBufferViewRefs(v any, refs map[int]bool) {
	switch t := v.(type) {
	case map[string]any:
		for k, field := range t {
			if n, ok := field.(float64); ok && k == "bufferView" {
				refs[int(n)] = true
				continue
			}
			collectBufferViewRefs(field, refs)
		}
	case []any:
		for _, e := range t {
			collectBufferViewRefs(e, refs)
		}
	}
}

func unmarshalField(root map[string]json.RawMessage, key string, v any) error {
	raw, ok := root[key]
	if !ok {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("gltf: CompressGLB: parse %s: %w", key, err)
	}
	return nil
}

func setJSON(m map[string]json.RawMessage, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m[key] = raw
	return nil
}

// meshoptPlan is how one bufferView is compressed: the decoded bytes it will hold, the stream that encodes them, and the accessor fields a filter changes (nil deletes a field).
type meshoptPlan struct {
	mode, filter  string
	data, encoded []byte
	stride, count int
	viewStride    int
	quantized     bool
	accessors     map[int]map[string]any
}

// encode sets p.encoded to p.data encoded in p.mode, with version of the attribute codec.
func (p *meshoptPlan) encode(version int) error {
	var err error
	switch p.mode {
	case "TRIANGLES":
		p.encoded, err = meshopt.EncodeIndexBuffer(p.data, p.count, p.stride)
	case "INDICES":
		p.encoded, err = meshopt.EncodeIndexSequence(p.data, p.count, p.stride)
	default:
		p.encoded, err = meshopt.EncodeVertexBuffer(p.data, p.count, p.stride, version)
	}
	return err
}

func componentSize(componentType int) int {
	switch componentType {
	case 5120, 5121:
		return 1
	case 5122, 5123:
		return 2
	case 5125, 5126:
		return 4
	}
	return 0
}

func typeComponents(typ string) (columns, rows int) {
	switch typ {
	case "SCALAR":
		return 1, 1
	case "VEC2":
		return 1, 2
	case "VEC3":
		return 1, 3
	case "VEC4":
		return 1, 4
	case "MAT2":
		return 2, 2
	case "MAT3":
		return 3, 3
	case "MAT4":
		return 4, 4
	}
	return 0, 0
}

// elementSize returns an accessor element's size in bytes, with matrix columns padded to 4 bytes as glTF lays them out, or 0 for an unknown layout.
func elementSize(a rawAccessor) int {
	cs := componentSize(a.ComponentType)
	columns, rows := typeComponents(a.Type)
	if columns == 1 {
		return cs * rows
	}
	return columns * ((cs*rows + 3) &^ 3)
}

// planMeshoptView picks the mode and filter for a bufferView from the accessors that read it, or returns nil to keep it uncompressed.
func planMeshoptView(v rawBufferView, raw []byte, accessors []rawAccessor, accs []int, roles []int, opts MeshoptOptions) (*meshoptPlan, error) {
	if len(accs) == 1 {
		a := accessors[accs[0]]
		if p := planNormalizedView(v, raw, accs[0], a, roles[accs[0]], opts); p != nil {
			return p, nil
		}
		es := elementSize(a)
		tight := es > 0 && a.ByteOffset == 0 && a.Sparse == nil && a.Count*es == len(raw) && (v.ByteStride == 0 || v.ByteStride == es)
		if tight && !opts.Lossless {
			if p := planFilteredView(raw, accs[0], a, roles[accs[0]], opts); p != nil {
				return p, nil
			}
		}
		if role := roles[accs[0]]; (role == roleTriangles || role == roleIndices) && tight && (es == 2 || es == 4) && a.ComponentType != 5126 {
			mode := "INDICES"
			if role == roleTriangles && a.Count%3 == 0 {
				mode = "TRIANGLES"
			}
			return &meshoptPlan{mode: mode, data: raw, stride: es, count: a.Count}, nil
		}
	}
	stride := v.ByteStride
	if stride == 0 {
		for _, i := range accs {
			es := elementSize(accessors[i])
			if stride != 0 && es != stride {
				return nil, nil
			}
			stride = es
		}
	}
	if stride <= 0 || stride%4 != 0 || stride > 256 || len(raw)%stride != 0 {
		return nil, nil
	}
	return &meshoptPlan{mode: "ATTRIBUTES", data: raw, stride: stride, count: len(raw) / stride}, nil
}

func readFloats(raw []byte) ([]float32, bool) {
	out := make([]float32, len(raw)/4)
	for i := range out {
		f := math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return nil, false
		}
		out[i] = f
	}
	return out, true
}

// planFilteredView returns the lossy plan for a float accessor that fills its bufferView alone, or nil when its role has no filter.
func planFilteredView(raw []byte, acc int, a rawAccessor, role int, opts MeshoptOptions) *meshoptPlan {
	if a.ComponentType != 5126 {
		return nil
	}
	floats, ok := readFloats(raw)
	if !ok {
		return nil
	}
	n := a.Count
	switch {
	case role == rolePosition && a.Type == "VEC3":
		data := make([]byte, len(raw))
		if meshopt.EncodeFilterExp(data, n, 12, opts.PositionBits, floats, meshopt.ExpSharedComponent) != nil {
			return nil
		}
		decoded := append([]byte(nil), data...)
		if meshopt.DecodeFilterExp(decoded, n, 12) != nil {
			return nil
		}
		values, _ := readFloats(decoded)
		lo := []float32{values[0], values[1], values[2]}
		hi := slices.Clone(lo)
		for i := 3; i < len(values); i++ {
			lo[i%3] = min(lo[i%3], values[i])
			hi[i%3] = max(hi[i%3], values[i])
		}
		return &meshoptPlan{mode: "ATTRIBUTES", filter: "EXPONENTIAL", data: data, stride: 12, count: n,
			accessors: map[int]map[string]any{acc: {"min": lo, "max": hi}}}
	case (role == roleNormal && a.Type == "VEC3") || (role == roleTangent && a.Type == "VEC4"):
		bits := opts.NormalBits
		vec4 := floats
		if role == roleTangent {
			bits = opts.TangentBits
		} else {
			vec4 = make([]float32, 4*n)
			for i := 0; i < n; i++ {
				copy(vec4[4*i:4*i+3], floats[3*i:3*i+3])
			}
		}
		stride, componentType := 4, 5120
		if bits > 8 {
			stride, componentType = 8, 5122
		}
		data := make([]byte, n*stride)
		if meshopt.EncodeFilterOct(data, n, stride, bits, vec4) != nil {
			return nil
		}
		return &meshoptPlan{mode: "ATTRIBUTES", filter: "OCTAHEDRAL", data: data, stride: stride, count: n, viewStride: stride, quantized: true,
			accessors: map[int]map[string]any{acc: {"componentType": componentType, "normalized": true, "min": nil, "max": nil}}}
	case role == roleRotation && a.Type == "VEC4":
		data := make([]byte, n*8)
		if meshopt.EncodeFilterQuat(data, n, 8, opts.RotationBits, floats) != nil {
			return nil
		}
		return &meshoptPlan{mode: "ATTRIBUTES", filter: "QUATERNION", data: data, stride: 8, count: n,
			accessors: map[int]map[string]any{acc: {"componentType": 5122, "normalized": true, "min": nil, "max": nil}}}
	}
	return nil
}

// planNormalizedView returns the filtered plan for a normalized-integer VEC3 or VEC4 accessor that fills its bufferView alone in elements of 4 components: COLOR for COLOR_n under KHR, and in lossless mode also OCTAHEDRAL for normals and tangents and QUATERNION for rotation keyframes in shorts. Each filter runs at the full precision of the component. A lossy COLOR plan drops the accessor's min and max, which the filter's rounding may cross; CompressGLB checks lossless plans against the source bytes after encoding. It returns nil for any other accessor.
func planNormalizedView(v rawBufferView, raw []byte, acc int, a rawAccessor, role int, opts MeshoptOptions) *meshoptPlan {
	cs := componentSize(a.ComponentType)
	columns, rows := typeComponents(a.Type)
	if !a.Normalized || (cs != 1 && cs != 2) || columns != 1 || (rows != 3 && rows != 4) || a.ByteOffset != 0 || a.Sparse != nil {
		return nil
	}
	// A VEC3 needs a byteStride that pads it to 4 components, which the filters read as a fourth value.
	stride := 4 * cs
	if v.ByteStride != stride && (v.ByteStride != 0 || rows != 4) || len(raw) != a.Count*stride {
		return nil
	}
	signed := a.ComponentType == 5120 || a.ComponentType == 5122
	bits := 8 * cs
	scale := float32(int32(1)<<bits - 1)
	if signed {
		scale = float32(int32(1)<<(bits-1) - 1)
	}
	n := a.Count
	values := make([]float32, 4*n)
	for i := range values {
		var c int32
		switch {
		case cs == 1 && signed:
			c = int32(int8(raw[i]))
		case cs == 1:
			c = int32(raw[i])
		case signed:
			c = int32(int16(binary.LittleEndian.Uint16(raw[2*i:])))
		default:
			c = int32(binary.LittleEndian.Uint16(raw[2*i:]))
		}
		values[i] = float32(c) / scale
	}
	data := make([]byte, len(raw))
	var filter string
	var err error
	switch {
	case role == roleColor && !signed && opts.KHR:
		filter, err = "COLOR", meshopt.EncodeFilterColor(data, n, stride, bits, values)
	case !opts.Lossless || !signed:
		return nil
	case (role == roleNormal && rows == 3) || (role == roleTangent && rows == 4):
		filter, err = "OCTAHEDRAL", meshopt.EncodeFilterOct(data, n, stride, bits, values)
	case role == roleRotation && rows == 4 && stride == 8:
		filter, err = "QUATERNION", meshopt.EncodeFilterQuat(data, n, stride, bits, values)
	default:
		return nil
	}
	if err != nil {
		return nil
	}
	// viewStride rewrites byteStride with its own value, so a QUATERNION view keeps it.
	p := &meshoptPlan{mode: "ATTRIBUTES", filter: filter, data: data, stride: stride, count: n, viewStride: v.ByteStride}
	if !opts.Lossless {
		p.accessors = map[int]map[string]any{acc: {"min": nil, "max": nil}}
	}
	return p
}
