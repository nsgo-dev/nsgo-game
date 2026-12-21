package gltf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// PLYFormat selects the encoding written by [ExportPLY].
type PLYFormat int

const (
	// PLYBinaryLittleEndian writes binary_little_endian 1.0 (default).
	PLYBinaryLittleEndian PLYFormat = iota
	// PLYBinaryBigEndian writes binary_big_endian 1.0.
	PLYBinaryBigEndian
	// PLYASCII writes human-readable ascii 1.0.
	PLYASCII
)

// PLYExportOptions configures [ExportPLY].
type PLYExportOptions struct {
	// Format selects binary little-endian (default), binary big-endian, or ASCII output.
	Format PLYFormat
	// FloatColors writes COLOR_0 channels as float32 instead of normalized uchar 0..255.
	FloatColors bool
}

var reservedPLYVertexNames = map[string]bool{
	"x": true, "y": true, "z": true,
	"nx": true, "ny": true, "nz": true,
	"red": true, "green": true, "blue": true, "alpha": true,
	"r": true, "g": true, "b": true, "a": true,
	"diffuse_red": true, "diffuse_green": true, "diffuse_blue": true, "diffuse_alpha": true,
	"s": true, "t": true, "u": true, "v": true, "texture_u": true, "texture_v": true,
}

type plyCustomColumn struct {
	sourceAttr string
	compIndex  int
	propName   string
}

// ExportPLY exports doc (triangle meshes, point clouds, or line primitives) as
// an ASCII or binary (little- or big-endian) PLY file. Node world transforms
// are baked into vertex positions and normals. POSITION, NORMAL, COLOR_0,
// TEXCOORD_0, and custom scalar/vector attributes are preserved.
func ExportPLY(doc *Document, opts ...PLYExportOptions) ([]byte, error) {
	var opt PLYExportOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Format != PLYBinaryLittleEndian && opt.Format != PLYBinaryBigEndian && opt.Format != PLYASCII {
		return nil, fmt.Errorf("gltf: unsupported PLY format %d", opt.Format)
	}

	instances, err := collectExportInstances(doc)
	if err != nil {
		return nil, err
	}

	hasNormals := false
	hasColors := false
	hasUVs := false
	customComp := map[string]int{}

	for _, inst := range instances {
		mesh := doc.Meshes[inst.meshIdx]
		for pi, prim := range mesh.Primitives {
			if err := validateExportPrimitive(doc, inst.meshIdx, pi, prim); err != nil {
				return nil, err
			}
			if len(prim.Positions) == 0 {
				continue
			}
			if len(prim.Normals) > 0 {
				hasNormals = true
			}
			if len(prim.Colors0) > 0 {
				hasColors = true
			}
			if len(prim.TexCoords0) > 0 {
				hasUVs = true
			}
			for attrName, ca := range prim.Custom {
				if prev, ok := customComp[attrName]; ok && prev != ca.Components {
					return nil, fmt.Errorf("gltf: custom attribute %q has conflicting component counts (%d vs %d)", attrName, prev, ca.Components)
				}
				customComp[attrName] = ca.Components
			}
		}
	}

	// Build deterministic custom scalar columns.
	var customCols []plyCustomColumn
	takenProp := map[string]bool{}
	for k := range reservedPLYVertexNames {
		takenProp[k] = true
	}
	for _, attrName := range slices.Sorted(maps.Keys(customComp)) {
		comps := customComp[attrName]
		base := sanitizeExportName(strings.TrimPrefix(attrName, "_"), fmt.Sprintf("attr_%d", len(customCols)))
		if comps == 1 {
			propName := base
			if takenProp[propName] {
				propName = "_" + base
			}
			for suffix := 1; takenProp[propName]; suffix++ {
				propName = fmt.Sprintf("%s_%d", base, suffix)
			}
			takenProp[propName] = true
			customCols = append(customCols, plyCustomColumn{sourceAttr: attrName, compIndex: 0, propName: propName})
		} else {
			for c := range comps {
				propName := fmt.Sprintf("%s_%d", base, c)
				for suffix := 1; takenProp[propName]; suffix++ {
					propName = fmt.Sprintf("%s_%d_%d", base, c, suffix)
				}
				takenProp[propName] = true
				customCols = append(customCols, plyCustomColumn{sourceAttr: attrName, compIndex: c, propName: propName})
			}
		}
	}

	var positions [][3]float32
	var normals [][3]float32
	var colors [][4]float32
	var uvs [][2]float32
	customVals := make([][]float32, len(customCols))
	var faces [][3]uint32
	var edges [][2]uint32

	for _, inst := range instances {
		mesh := doc.Meshes[inst.meshIdx]
		for _, prim := range mesh.Primitives {
			if len(prim.Positions) == 0 {
				continue
			}
			emitVertex := func(i int) error {
				tp, err := transformExportPoint(inst.worldMat, prim.Positions[i])
				if err != nil {
					return err
				}
				positions = append(positions, [3]float32{tp.X, tp.Y, tp.Z})
				if hasNormals {
					n := math3d.Vec3{Y: 1}
					if len(prim.Normals) > 0 {
						tn, err := transformExportNormal(inst.normalMat, prim.Normals[i])
						if err != nil {
							return err
						}
						n = tn
					}
					normals = append(normals, [3]float32{n.X, n.Y, n.Z})
				}
				if hasColors {
					c := [4]float32{1, 1, 1, 1}
					if len(prim.Colors0) > 0 {
						vc := prim.Colors0[i]
						c = [4]float32{vc.X, vc.Y, vc.Z, vc.W}
					}
					colors = append(colors, c)
				}
				if hasUVs {
					uv := [2]float32{}
					if len(prim.TexCoords0) > 0 {
						uv = [2]float32{prim.TexCoords0[i].X, prim.TexCoords0[i].Y}
					}
					uvs = append(uvs, uv)
				}
				for ci, col := range customCols {
					var val float32
					if ca, ok := prim.Custom[col.sourceAttr]; ok {
						val = ca.Data[i*ca.Components+col.compIndex]
					}
					customVals[ci] = append(customVals[ci], val)
				}
				return nil
			}

			if prim.Mode == ModePoints && len(prim.Indices) > 0 {
				if uint64(len(positions))+uint64(len(prim.Indices)) > math.MaxUint32 {
					return nil, errors.New("gltf: PLY vertex count exceeds uint32 maximum")
				}
				for _, idx := range prim.Indices {
					if err := emitVertex(int(idx)); err != nil {
						return nil, err
					}
				}
				continue
			}

			if uint64(len(positions))+uint64(len(prim.Positions)) > math.MaxUint32 {
				return nil, errors.New("gltf: PLY vertex count exceeds uint32 maximum")
			}
			baseVert := uint32(len(positions))
			for i := range prim.Positions {
				if err := emitVertex(i); err != nil {
					return nil, err
				}
			}

			switch {
			case isTriangleMode(prim.Mode):
				for _, tri := range primitiveTriangles(prim, inst.flipWinding) {
					faces = append(faces, [3]uint32{baseVert + tri[0], baseVert + tri[1], baseVert + tri[2]})
				}
			case isLineMode(prim.Mode):
				for _, edge := range primitiveEdges(prim) {
					edges = append(edges, [2]uint32{baseVert + edge[0], baseVert + edge[1]})
				}
			case prim.Mode == ModePoints:
				// Points are represented directly by the vertex element (0 faces).
			}
		}
	}

	if len(positions) == 0 {
		return nil, errors.New("gltf: cannot export empty document")
	}

	var buf bytes.Buffer
	buf.WriteString("ply\n")
	switch opt.Format {
	case PLYASCII:
		buf.WriteString("format ascii 1.0\n")
	case PLYBinaryLittleEndian:
		buf.WriteString("format binary_little_endian 1.0\n")
	case PLYBinaryBigEndian:
		buf.WriteString("format binary_big_endian 1.0\n")
	}
	buf.WriteString("comment exported by nsgo-dev/nsgo-game pkg/gltf\n")
	fmt.Fprintf(&buf, "element vertex %d\n", len(positions))
	buf.WriteString("property float x\n")
	buf.WriteString("property float y\n")
	buf.WriteString("property float z\n")
	if hasNormals {
		buf.WriteString("property float nx\n")
		buf.WriteString("property float ny\n")
		buf.WriteString("property float nz\n")
	}
	if hasColors {
		if opt.FloatColors {
			buf.WriteString("property float red\n")
			buf.WriteString("property float green\n")
			buf.WriteString("property float blue\n")
			buf.WriteString("property float alpha\n")
		} else {
			buf.WriteString("property uchar red\n")
			buf.WriteString("property uchar green\n")
			buf.WriteString("property uchar blue\n")
			buf.WriteString("property uchar alpha\n")
		}
	}
	if hasUVs {
		buf.WriteString("property float s\n")
		buf.WriteString("property float t\n")
	}
	for _, col := range customCols {
		fmt.Fprintf(&buf, "property float %s\n", col.propName)
	}
	if len(faces) > 0 {
		fmt.Fprintf(&buf, "element face %d\n", len(faces))
		buf.WriteString("property list uchar uint vertex_indices\n")
	}
	if len(edges) > 0 {
		fmt.Fprintf(&buf, "element edge %d\n", len(edges))
		buf.WriteString("property uint vertex1\n")
		buf.WriteString("property uint vertex2\n")
	}
	buf.WriteString("end_header\n")

	toByte := func(c float32) uint8 {
		return uint8(math.Round(float64(clamp01(c)) * 255.0))
	}

	if opt.Format == PLYASCII {
		for i, p := range positions {
			fmt.Fprintf(&buf, "%s %s %s", formatFloat32(p[0]), formatFloat32(p[1]), formatFloat32(p[2]))
			if hasNormals {
				n := normals[i]
				fmt.Fprintf(&buf, " %s %s %s", formatFloat32(n[0]), formatFloat32(n[1]), formatFloat32(n[2]))
			}
			if hasColors {
				c := colors[i]
				if opt.FloatColors {
					fmt.Fprintf(&buf, " %s %s %s %s", formatFloat32(c[0]), formatFloat32(c[1]), formatFloat32(c[2]), formatFloat32(c[3]))
				} else {
					fmt.Fprintf(&buf, " %d %d %d %d", toByte(c[0]), toByte(c[1]), toByte(c[2]), toByte(c[3]))
				}
			}
			if hasUVs {
				uv := uvs[i]
				fmt.Fprintf(&buf, " %s %s", formatFloat32(uv[0]), formatFloat32(uv[1]))
			}
			for ci := range customCols {
				fmt.Fprintf(&buf, " %s", formatFloat32(customVals[ci][i]))
			}
			buf.WriteByte('\n')
		}
		for _, f := range faces {
			fmt.Fprintf(&buf, "3 %d %d %d\n", f[0], f[1], f[2])
		}
		for _, e := range edges {
			fmt.Fprintf(&buf, "%d %d\n", e[0], e[1])
		}
		return buf.Bytes(), nil
	}

	var order binary.ByteOrder = binary.LittleEndian
	if opt.Format == PLYBinaryBigEndian {
		order = binary.BigEndian
	}
	var b4 [4]byte
	putF32 := func(v float32) {
		order.PutUint32(b4[:], math.Float32bits(v))
		buf.Write(b4[:])
	}
	putU32 := func(v uint32) {
		order.PutUint32(b4[:], v)
		buf.Write(b4[:])
	}

	for i, p := range positions {
		putF32(p[0])
		putF32(p[1])
		putF32(p[2])
		if hasNormals {
			n := normals[i]
			putF32(n[0])
			putF32(n[1])
			putF32(n[2])
		}
		if hasColors {
			c := colors[i]
			if opt.FloatColors {
				putF32(c[0])
				putF32(c[1])
				putF32(c[2])
				putF32(c[3])
			} else {
				buf.WriteByte(toByte(c[0]))
				buf.WriteByte(toByte(c[1]))
				buf.WriteByte(toByte(c[2]))
				buf.WriteByte(toByte(c[3]))
			}
		}
		if hasUVs {
			uv := uvs[i]
			putF32(uv[0])
			putF32(uv[1])
		}
		for ci := range customCols {
			putF32(customVals[ci][i])
		}
	}
	for _, f := range faces {
		buf.WriteByte(3)
		putU32(f[0])
		putU32(f[1])
		putU32(f[2])
	}
	for _, e := range edges {
		putU32(e[0])
		putU32(e[1])
	}
	return buf.Bytes(), nil
}
