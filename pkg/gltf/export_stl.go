package gltf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// STLFormat selects binary or ASCII encoding for [ExportSTL].
type STLFormat int

const (
	// STLBinary writes compact 50-byte-per-triangle little-endian binary STL (default).
	STLBinary STLFormat = iota
	// STLASCII writes human-readable ASCII STL.
	STLASCII
)

// STLExportOptions configures [ExportSTL].
type STLExportOptions struct {
	// Format selects binary (default) or ASCII STL output.
	Format STLFormat
	// Name sets the solid name in ASCII STL or the binary 80-byte header text.
	Name string
}

type stlTriangle struct {
	normal [3]float32
	verts  [3][3]float32
}

// ExportSTL exports all triangle primitives of doc as binary or ASCII STL.
// Node world transforms are baked into vertex positions and facet normals.
// Non-triangle primitives (such as points or lines) are skipped; if doc has no
// triangles to export, an error is returned.
func ExportSTL(doc *Document, opts ...STLExportOptions) ([]byte, error) {
	var opt STLExportOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Format != STLBinary && opt.Format != STLASCII {
		return nil, fmt.Errorf("gltf: unsupported STL format %d", opt.Format)
	}

	instances, err := collectExportInstances(doc)
	if err != nil {
		return nil, err
	}

	var tris []stlTriangle
	skippedNonTri := false
	solidName := opt.Name

	for _, inst := range instances {
		if solidName == "" && inst.name != "" {
			solidName = inst.name
		}
		mesh := doc.Meshes[inst.meshIdx]
		for pi, prim := range mesh.Primitives {
			if err := validateExportPrimitive(doc, inst.meshIdx, pi, prim); err != nil {
				return nil, err
			}
			if len(prim.Positions) == 0 {
				continue
			}
			if !isTriangleMode(prim.Mode) {
				skippedNonTri = true
				continue
			}
			tPos := make([]math3d.Vec3, len(prim.Positions))
			for i, p := range prim.Positions {
				tp, err := transformExportPoint(inst.worldMat, p)
				if err != nil {
					return nil, err
				}
				tPos[i] = tp
			}
			for _, tri := range primitiveTriangles(prim, inst.flipWinding) {
				a, b, c := tPos[tri[0]], tPos[tri[1]], tPos[tri[2]]
				v0 := [3]float32{a.X, a.Y, a.Z}
				v1 := [3]float32{b.X, b.Y, b.Z}
				v2 := [3]float32{c.X, c.Y, c.Z}
				tris = append(tris, stlTriangle{
					normal: faceNormal(v0, v1, v2),
					verts:  [3][3]float32{v0, v1, v2},
				})
			}
		}
	}

	if len(tris) == 0 {
		if skippedNonTri {
			return nil, errors.New("gltf: STL export requires triangle primitives (document contains only non-triangle primitives)")
		}
		return nil, errors.New("gltf: STL export has no triangles")
	}

	solidName = sanitizeExportName(solidName, "model")

	if opt.Format == STLASCII {
		var buf bytes.Buffer
		fmt.Fprintf(&buf, "solid %s\n", solidName)
		for _, t := range tris {
			fmt.Fprintf(&buf, "  facet normal %s %s %s\n",
				formatFloat32(t.normal[0]), formatFloat32(t.normal[1]), formatFloat32(t.normal[2]))
			buf.WriteString("    outer loop\n")
			for _, v := range t.verts {
				fmt.Fprintf(&buf, "      vertex %s %s %s\n",
					formatFloat32(v[0]), formatFloat32(v[1]), formatFloat32(v[2]))
			}
			buf.WriteString("    endloop\n")
			buf.WriteString("  endfacet\n")
		}
		fmt.Fprintf(&buf, "endsolid %s\n", solidName)
		return buf.Bytes(), nil
	}

	if uint64(len(tris)) > math.MaxUint32 {
		return nil, fmt.Errorf("gltf: binary STL triangle count %d exceeds uint32 maximum", len(tris))
	}

	out := make([]byte, 84+len(tris)*50)
	// Binary STL headers must never begin with "solid" so parsers do not mistake them for ASCII STL.
	headerText := "nsgo-gltf binary STL: " + strings.TrimPrefix(solidName, "solid")
	copy(out[:80], headerText)
	binary.LittleEndian.PutUint32(out[80:84], uint32(len(tris)))

	off := 84
	for _, t := range tris {
		for k := range 3 {
			binary.LittleEndian.PutUint32(out[off:off+4], math.Float32bits(t.normal[k]))
			off += 4
		}
		for _, v := range t.verts {
			for k := range 3 {
				binary.LittleEndian.PutUint32(out[off:off+4], math.Float32bits(v[k]))
				off += 4
			}
		}
		// Attribute byte count = 0.
		out[off] = 0
		out[off+1] = 0
		off += 2
	}
	return out, nil
}
