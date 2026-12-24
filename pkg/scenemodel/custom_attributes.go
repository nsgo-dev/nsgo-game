package scenemodel

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// customFromGLTF converts a glTF primitive's underscore-prefixed attributes into render3d.Mesh.Custom, or returns nil when it has none. Normalized unsigned bytes and shorts keep their format so ExportGLB writes them back unchanged; every other component type becomes VertexAttributeFloat, holding the values the accessor decodes to.
func customFromGLTF(prim *gltf.Primitive) map[string]render3d.VertexAttribute {
	return customAttributesFromGLTF(prim.Custom)
}

// customAttributesFromGLTF converts decoded glTF application-specific attributes, of a primitive or of a node's instances, as customFromGLTF describes, or returns nil when attrs is empty.
func customAttributesFromGLTF(attrs map[string]gltf.CustomAttribute) map[string]render3d.VertexAttribute {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]render3d.VertexAttribute, len(attrs))
	for name, a := range attrs {
		format := render3d.VertexAttributeFloat
		switch {
		case a.Normalized && a.ComponentType == gltf.ComponentUnsignedByte:
			format = render3d.VertexAttributeUnorm8
		case a.Normalized && a.ComponentType == gltf.ComponentUnsignedShort:
			format = render3d.VertexAttributeUnorm16
		}
		out[name] = render3d.VertexAttribute{Format: format, Components: a.Components, Data: a.Data}
	}
	return out
}

// gatherCustom returns attrs with every attribute gathered from src (see render3d.VertexAttribute.Gather), or nil when attrs is empty.
func gatherCustom(attrs map[string]render3d.VertexAttribute, src []uint32) map[string]render3d.VertexAttribute {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]render3d.VertexAttribute, len(attrs))
	for name, a := range attrs {
		out[name] = a.Gather(src)
	}
	return out
}

// cloneCustom returns a copy of attrs that shares no slice with it, or nil when attrs is empty.
func cloneCustom(attrs map[string]render3d.VertexAttribute) map[string]render3d.VertexAttribute {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]render3d.VertexAttribute, len(attrs))
	for name, a := range attrs {
		a.Data = slices.Clone(a.Data)
		out[name] = a
	}
	return out
}

// hashCustom returns a digest of attrs' names, formats and values that tells apart parts sharing a MeshID but carrying different custom attributes.
func hashCustom(attrs map[string]render3d.VertexAttribute) [32]byte {
	h := sha256.New()
	var buf [4]byte
	for _, name := range slices.Sorted(maps.Keys(attrs)) {
		a := attrs[name]
		_, _ = fmt.Fprintf(h, "%q:%d:%d:%d|", name, a.Format, a.Components, len(a.Data))
		for _, v := range a.Data {
			binary.LittleEndian.PutUint32(buf[:], math.Float32bits(cleanFloat32(v)))
			_, _ = h.Write(buf[:])
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// exportCustomAttributes writes each of m's custom attributes as a vertex accessor named after it into attrs, in name order. Normalized formats are written with each element padded to a 4-byte boundary, as glTF requires of vertex attributes.
func (e *glbExporter) exportCustomAttributes(m *render3d.Mesh, attrs map[string]int) {
	e.writeCustomAttributes(m.Custom, len(m.Positions), true, attrs)
}

// writeCustomAttributes writes each of custom, holding n elements, as an accessor named after it into attrs, in name order. With vertex set the bufferViews target ARRAY_BUFFER and normalized formats pad each element to a 4-byte boundary, as glTF requires of vertex attributes; otherwise, as for EXT_mesh_gpu_instancing attributes, the bufferViews have no target and pack their elements tightly, since only vertex attribute bufferViews may set byteStride.
func (e *glbExporter) writeCustomAttributes(custom map[string]render3d.VertexAttribute, n int, vertex bool, attrs map[string]int) {
	for _, name := range slices.Sorted(maps.Keys(custom)) {
		a := custom[name]
		acc := exportGLTFAccessor{Count: n, Type: string(vecAccessorType(a.Components))}
		var compSize int
		switch a.Format {
		case render3d.VertexAttributeUnorm8:
			acc.ComponentType, acc.Normalized, compSize = int(gltf.ComponentUnsignedByte), true, 1
		case render3d.VertexAttributeUnorm16:
			acc.ComponentType, acc.Normalized, compSize = int(gltf.ComponentUnsignedShort), true, 2
		default:
			acc.ComponentType, compSize = int(gltf.ComponentFloat), 4
		}
		elem := a.Components * compSize
		stride, target := elem, 0
		if vertex {
			stride, target = (elem+3)&^3, 34962
		}
		buf := make([]byte, n*stride)
		for i := range n {
			for c := range a.Components {
				v := a.Data[i*a.Components+c]
				off := i*stride + c*compSize
				switch a.Format {
				case render3d.VertexAttributeUnorm8:
					buf[off] = byte(math.Round(float64(min(max(v, 0), 1)) * 255))
				case render3d.VertexAttributeUnorm16:
					binary.LittleEndian.PutUint16(buf[off:], uint16(math.Round(float64(min(max(v, 0), 1))*65535)))
				default:
					binary.LittleEndian.PutUint32(buf[off:], math.Float32bits(cleanFloat32(v)))
				}
			}
		}
		byteStride := 0
		if stride != elem {
			byteStride = stride
		}
		if vertex {
			attrs[name] = e.addGeometryAccessor(acc, buf, target, byteStride)
			continue
		}
		acc.BufferView = e.addStridedBufferView(buf, target, byteStride)
		attrs[name] = e.addAccessor(acc)
	}
}

// vecAccessorType returns the glTF accessor type of components (1 to 4, or 16 for MAT4) values per element.
func vecAccessorType(components int) gltf.AccessorType {
	switch components {
	case 2:
		return gltf.AccessorVec2
	case 3:
		return gltf.AccessorVec3
	case 4:
		return gltf.AccessorVec4
	case 16:
		return gltf.AccessorMat4
	}
	return gltf.AccessorScalar
}
