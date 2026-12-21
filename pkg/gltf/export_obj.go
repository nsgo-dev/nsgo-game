package gltf

import (
	"bytes"
	"errors"
	"fmt"
	pathpkg "path"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// OBJExportOptions configures [ExportOBJ].
type OBJExportOptions struct {
	// MTLName is the filename emitted in the OBJ `mtllib` directive when the
	// exported geometry references at least one material (defaults to "materials.mtl").
	MTLName string
	// TextureNames optionally maps a glTF image index to the filename written
	// in MTL map_* directives. Missing entries derive a deterministic filename
	// from the image URI, Name, or MimeType.
	TextureNames map[int]string
}

// ExportOBJ exports doc as Wavefront OBJ text and accompanying MTL text.
// Node world transforms are baked into vertex positions and normals.
// Texture V coordinates are flipped from glTF's top-left origin back to OBJ's
// bottom-left origin so round-tripping through [LoadModelFS] preserves UVs.
// mtlBytes is nil when no exported primitive references a material.
func ExportOBJ(doc *Document, opts ...OBJExportOptions) (objBytes, mtlBytes []byte, err error) {
	var opt OBJExportOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	mtlName := strings.TrimSpace(opt.MTLName)
	if mtlName == "" {
		mtlName = "materials.mtl"
	}

	instances, err := collectExportInstances(doc)
	if err != nil {
		return nil, nil, err
	}

	// First pass: validate primitives and determine global attribute layout so
	// every face in the OBJ shares one consistent v/vt/vn layout.
	hasAnyNormals := false
	hasAnyUVs := false
	hasAnyGeometry := false
	usedMatOrder := []int{}
	usedMatSeen := map[int]bool{}

	for _, inst := range instances {
		mesh := doc.Meshes[inst.meshIdx]
		for pi, prim := range mesh.Primitives {
			if err := validateExportPrimitive(doc, inst.meshIdx, pi, prim); err != nil {
				return nil, nil, err
			}
			if len(prim.Positions) == 0 {
				continue
			}
			hasAnyGeometry = true
			if len(prim.Normals) > 0 {
				hasAnyNormals = true
			}
			if len(prim.TexCoords0) > 0 {
				hasAnyUVs = true
			}
			if prim.Material >= 0 && !usedMatSeen[prim.Material] {
				usedMatSeen[prim.Material] = true
				usedMatOrder = append(usedMatOrder, prim.Material)
			}
		}
	}
	if !hasAnyGeometry {
		return nil, nil, errors.New("gltf: cannot export empty document")
	}

	// Assign unique sanitized MTL material names and build MTL bytes.
	matNames := map[int]string{}
	var mtlBuf bytes.Buffer
	if len(usedMatOrder) > 0 {
		taken := map[string]bool{}
		for _, matIdx := range usedMatOrder {
			mat := doc.Materials[matIdx]
			base := sanitizeExportName(mat.Name, fmt.Sprintf("material_%d", matIdx))
			name := base
			for suffix := 1; taken[name]; suffix++ {
				name = fmt.Sprintf("%s_%d", base, suffix)
			}
			taken[name] = true
			matNames[matIdx] = name
			writeOBJMaterial(&mtlBuf, doc, name, mat, opt.TextureNames)
		}
	}

	var objBuf bytes.Buffer
	objBuf.WriteString("# Exported by nsgo-dev/nsgo-game pkg/gltf\n")
	if len(usedMatOrder) > 0 {
		fmt.Fprintf(&objBuf, "mtllib %s\n", mtlName)
	}

	vOffset := uint32(1)
	vtOffset := uint32(1)
	vnOffset := uint32(1)
	usedObjNames := map[string]int{}

	for idx, inst := range instances {
		mesh := doc.Meshes[inst.meshIdx]
		primCount := 0
		for _, prim := range mesh.Primitives {
			if len(prim.Positions) > 0 {
				primCount++
			}
		}
		if primCount == 0 {
			continue
		}
		baseName := sanitizeExportName(inst.name, fmt.Sprintf("mesh_%d", idx))
		objName := baseName
		if c := usedObjNames[baseName]; c > 0 {
			objName = fmt.Sprintf("%s_%d", baseName, c)
		}
		usedObjNames[baseName]++
		fmt.Fprintf(&objBuf, "o %s\n", objName)

		for _, prim := range mesh.Primitives {
			if len(prim.Positions) == 0 {
				continue
			}
			vcount := len(prim.Positions)
			transformedPos := make([]math3d.Vec3, vcount)
			for i, p := range prim.Positions {
				tp, err := transformExportPoint(inst.worldMat, p)
				if err != nil {
					return nil, nil, err
				}
				transformedPos[i] = tp
				fmt.Fprintf(&objBuf, "v %s %s %s\n", formatFloat32(tp.X), formatFloat32(tp.Y), formatFloat32(tp.Z))
			}

			if hasAnyUVs {
				for i := range vcount {
					var u, v float32
					if len(prim.TexCoords0) > 0 {
						u = prim.TexCoords0[i].X
						// Flip V from glTF top-left origin back to OBJ bottom-left origin.
						v = 1 - prim.TexCoords0[i].Y
					}
					fmt.Fprintf(&objBuf, "vt %s %s\n", formatFloat32(u), formatFloat32(v))
				}
			}

			primTris := primitiveTriangles(prim, inst.flipWinding)
			primHasPerVertexNorm := len(prim.Normals) > 0
			if hasAnyNormals {
				if primHasPerVertexNorm {
					for _, n := range prim.Normals {
						tn, err := transformExportNormal(inst.normalMat, n)
						if err != nil {
							return nil, nil, err
						}
						fmt.Fprintf(&objBuf, "vn %s %s %s\n", formatFloat32(tn.X), formatFloat32(tn.Y), formatFloat32(tn.Z))
					}
				} else if isTriangleMode(prim.Mode) && len(primTris) > 0 {
					for _, tri := range primTris {
						pa, pb, pc := transformedPos[tri[0]], transformedPos[tri[1]], transformedPos[tri[2]]
						fn := faceNormal([3]float32{pa.X, pa.Y, pa.Z}, [3]float32{pb.X, pb.Y, pb.Z}, [3]float32{pc.X, pc.Y, pc.Z})
						fmt.Fprintf(&objBuf, "vn %s %s %s\n", formatFloat32(fn[0]), formatFloat32(fn[1]), formatFloat32(fn[2]))
					}
				} else {
					for range vcount {
						objBuf.WriteString("vn 0 1 0\n")
					}
				}
			}

			if prim.Material >= 0 {
				fmt.Fprintf(&objBuf, "usemtl %s\n", matNames[prim.Material])
			}

			switch {
			case isTriangleMode(prim.Mode):
				for ti, tri := range primTris {
					objBuf.WriteByte('f')
					for _, vi := range tri {
						vIdx := vOffset + vi
						if hasAnyUVs && hasAnyNormals {
							nIdx := vnOffset + vi
							if !primHasPerVertexNorm {
								nIdx = vnOffset + uint32(ti)
							}
							fmt.Fprintf(&objBuf, " %d/%d/%d", vIdx, vtOffset+vi, nIdx)
						} else if hasAnyUVs {
							fmt.Fprintf(&objBuf, " %d/%d", vIdx, vtOffset+vi)
						} else if hasAnyNormals {
							nIdx := vnOffset + vi
							if !primHasPerVertexNorm {
								nIdx = vnOffset + uint32(ti)
							}
							fmt.Fprintf(&objBuf, " %d//%d", vIdx, nIdx)
						} else {
							fmt.Fprintf(&objBuf, " %d", vIdx)
						}
					}
					objBuf.WriteByte('\n')
				}
			case prim.Mode == ModePoints:
				n := primitiveIndexCount(prim)
				for i := range n {
					vi := primitiveVertexIndex(prim, i)
					fmt.Fprintf(&objBuf, "p %d\n", vOffset+vi)
				}
			case isLineMode(prim.Mode):
				for _, edge := range primitiveEdges(prim) {
					fmt.Fprintf(&objBuf, "l %d %d\n", vOffset+edge[0], vOffset+edge[1])
				}
			}

			vOffset += uint32(vcount)
			if hasAnyUVs {
				vtOffset += uint32(vcount)
			}
			if hasAnyNormals {
				if primHasPerVertexNorm || !isTriangleMode(prim.Mode) {
					vnOffset += uint32(vcount)
				} else {
					vnOffset += uint32(len(primTris))
				}
			}
		}
	}

	if len(usedMatOrder) > 0 {
		return objBuf.Bytes(), mtlBuf.Bytes(), nil
	}
	return objBuf.Bytes(), nil, nil
}

func writeOBJMaterial(buf *bytes.Buffer, doc *Document, name string, mat Material, texNames map[int]string) {
	if buf.Len() > 0 {
		buf.WriteByte('\n')
	}
	fmt.Fprintf(buf, "newmtl %s\n", name)
	fmt.Fprintf(buf, "Kd %s %s %s\n",
		formatFloat32(clamp01(mat.BaseColorFactor.X)),
		formatFloat32(clamp01(mat.BaseColorFactor.Y)),
		formatFloat32(clamp01(mat.BaseColorFactor.Z)),
	)
	alpha := clamp01(mat.BaseColorFactor.W)
	fmt.Fprintf(buf, "d %s\n", formatFloat32(alpha))
	fmt.Fprintf(buf, "Pr %s\n", formatFloat32(clamp01(mat.RoughnessFactor)))
	fmt.Fprintf(buf, "Pm %s\n", formatFloat32(clamp01(mat.MetallicFactor)))
	if mat.EmissiveFactor.X != 0 || mat.EmissiveFactor.Y != 0 || mat.EmissiveFactor.Z != 0 {
		fmt.Fprintf(buf, "Ke %s %s %s\n",
			formatFloat32(clamp01(mat.EmissiveFactor.X)),
			formatFloat32(clamp01(mat.EmissiveFactor.Y)),
			formatFloat32(clamp01(mat.EmissiveFactor.Z)),
		)
	}
	writeOBJMap(buf, doc, "map_Kd", mat.BaseColorTexture, 1, false, texNames)
	writeOBJMap(buf, doc, "map_Ke", mat.EmissiveTexture, 1, false, texNames)
	if mat.NormalTexture != nil {
		writeOBJMap(buf, doc, "map_Bump", mat.NormalTexture, mat.NormalTexture.Scale, true, texNames)
	}
}

func writeOBJMap(buf *bytes.Buffer, doc *Document, directive string, ref *TextureRef, bumpScale float32, isBump bool, texNames map[int]string) {
	if ref == nil || ref.TextureIndex < 0 || ref.TextureIndex >= len(doc.Textures) {
		return
	}
	imgIdx := doc.Textures[ref.TextureIndex].ImageIndex()
	if imgIdx < 0 || imgIdx >= len(doc.Images) {
		return
	}
	fileName := objTextureFilename(doc.Images[imgIdx], imgIdx, texNames)
	buf.WriteString(directive)
	if isBump && bumpScale != 1 && finite32(bumpScale) {
		fmt.Fprintf(buf, " -bm %s", formatFloat32(bumpScale))
	}
	if ref.Transform != nil && !ref.Transform.IsIdentity() {
		su, sv := ref.Transform.Scale[0], ref.Transform.Scale[1]
		// Inverse of glTF offset_v = 1 - sv - ov -> ov = 1 - sv - offset_v.
		ou := ref.Transform.Offset[0]
		ov := 1 - sv - ref.Transform.Offset[1]
		if su != 1 || sv != 1 {
			fmt.Fprintf(buf, " -s %s %s", formatFloat32(su), formatFloat32(sv))
		}
		if ou != 0 || ov != 0 {
			fmt.Fprintf(buf, " -o %s %s", formatFloat32(ou), formatFloat32(ov))
		}
	}
	fmt.Fprintf(buf, " %s\n", fileName)
}

func objTextureFilename(img Image, imgIdx int, texNames map[int]string) string {
	if texNames != nil {
		if custom := strings.TrimSpace(texNames[imgIdx]); custom != "" {
			return custom
		}
	}
	if img.URI != "" && !strings.HasPrefix(img.URI, "data:") {
		return img.URI
	}
	ext := extForImageMime(img.MimeType)
	if name := sanitizeExportName(img.Name, ""); name != "" {
		if pathpkg.Ext(name) != "" {
			return name
		}
		return name + ext
	}
	return fmt.Sprintf("texture_%d%s", imgIdx, ext)
}

func extForImageMime(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	default:
		return ".png"
	}
}
