package scenemodel

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func (e *glbExporter) nodeHasGeometry(n *scene3d.Node) bool {
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
		return true
	}
	return len(e.pointCloudsByNode[n]) > 0 || len(e.linesByNode[n]) > 0
}

// exportExtraPrimitivesMesh writes a glTF mesh containing only point cloud and
// line primitives for node n, sharing one mesh across placements with identical
// geometry and materials.
func (e *glbExporter) exportExtraPrimitivesMesh(n *scene3d.Node, pointClouds []*PointCloudDrawable, lines []*LineDrawable) (int, error) {
	prims := make([]exportGLTFPrimitive, 0, len(pointClouds)+len(lines))
	var sig strings.Builder
	sig.WriteString("extra|")
	for i, pd := range pointClouds {
		prim, primSig, err := e.exportPointCloudPrimitive(pd)
		if err != nil {
			return -1, err
		}
		if i > 0 {
			sig.WriteByte(';')
		}
		sig.WriteString(primSig)
		prims = append(prims, prim)
	}
	for i, ld := range lines {
		prim, primSig, err := e.exportLinePrimitive(ld)
		if err != nil {
			return -1, err
		}
		if len(pointClouds) > 0 || i > 0 {
			sig.WriteByte(';')
		}
		sig.WriteString(primSig)
		prims = append(prims, prim)
	}

	key := sig.String()
	if idx, ok := e.meshCache[key]; ok {
		return idx, nil
	}
	meshIdx := len(e.meshes)
	name := ""
	if n != nil {
		name = n.Name
	}
	if name == "" && len(pointClouds) > 0 {
		name = pointClouds[0].Object
	}
	if name == "" && len(lines) > 0 {
		name = lines[0].Object
	}
	if name == "" {
		name = fmt.Sprintf("mesh_%d", meshIdx)
	}
	e.meshes = append(e.meshes, exportGLTFMesh{
		Name:       name,
		Primitives: prims,
	})
	e.meshCache[key] = meshIdx
	return meshIdx, nil
}

func (e *glbExporter) exportPointCloudPrimitive(pd *PointCloudDrawable) (exportGLTFPrimitive, string, error) {
	if err := pd.Cloud.Validate(); err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q point cloud: %w", pd.Object, err)
	}
	n := len(pd.Cloud.Positions)
	colors, err := extraPrimitiveColor0(pd.Cloud.LinearColors, pd.Cloud.Colors, n)
	if err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q point cloud: %w", pd.Object, err)
	}
	custom, err := pointCloudExportCustom(pd, n)
	if err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q point cloud: %w", pd.Object, err)
	}
	matIdx, err := e.exportExtraMaterial(pd.HasMaterialID, pd.MaterialID, pd.Material, pd.materialKey, pd.materialName)
	if err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q point cloud: %w", pd.Object, err)
	}

	geomHash, acc := e.exportExtraGeometry(gltf.ModePoints, pd.Cloud.Positions, nil, colors, custom)
	e.exportedPointClouds[pd] = true

	attrs := make(map[string]int, len(acc.attrs))
	maps.Copy(attrs, acc.attrs)
	prim := exportGLTFPrimitive{
		Attributes: attrs,
		Material:   matIdx,
		Mode:       int(gltf.ModePoints),
	}
	sig := "pt:" + hex.EncodeToString(geomHash[:]) + ":" + strconv.Itoa(matIdx)
	return prim, sig, nil
}

func (e *glbExporter) exportLinePrimitive(ld *LineDrawable) (exportGLTFPrimitive, string, error) {
	if err := ld.Mesh.Validate(); err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q line: %w", ld.Object, err)
	}
	mode, err := gltfLineMode(ld.Mesh.Mode)
	if err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q line: %w", ld.Object, err)
	}
	n := len(ld.Mesh.Positions)
	colors, err := extraPrimitiveColor0(ld.Mesh.LinearColors, ld.Mesh.Colors, n)
	if err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q line: %w", ld.Object, err)
	}
	if err := validateExtraCustomAttributes(ld.Custom, n); err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q line: %w", ld.Object, err)
	}
	matIdx, err := e.exportExtraMaterial(ld.HasMaterialID, ld.MaterialID, ld.Material, ld.materialKey, ld.materialName)
	if err != nil {
		return exportGLTFPrimitive{}, "", fmt.Errorf("scenemodel: object %q line: %w", ld.Object, err)
	}

	geomHash, acc := e.exportExtraGeometry(mode, ld.Mesh.Positions, ld.Mesh.Indices, colors, ld.Custom)
	e.exportedLines[ld] = true

	attrs := make(map[string]int, len(acc.attrs))
	maps.Copy(attrs, acc.attrs)
	prim := exportGLTFPrimitive{
		Attributes: attrs,
		Indices:    acc.indices,
		Material:   matIdx,
		Mode:       int(mode),
	}
	sig := "ln:" + strconv.Itoa(int(mode)) + ":" + hex.EncodeToString(geomHash[:]) + ":" + strconv.Itoa(matIdx)
	return prim, sig, nil
}

func (e *glbExporter) exportExtraMaterial(hasID bool, id uint32, m Material, key materialKey, gltfName string) (int, error) {
	if hasID {
		return e.exportMaterial(id, m, materialExportName(&m, key, gltfName, id))
	}
	baseName := cmp.Or(m.Name, fmt.Sprintf("material_%d", len(e.materials)))
	return e.writeMaterial(m, baseName)
}

func gltfLineMode(mode render3d.LineMode) (gltf.PrimitiveMode, error) {
	switch mode {
	case render3d.LineModeSegments:
		return gltf.ModeLines, nil
	case render3d.LineModeStrip:
		return gltf.ModeLineStrip, nil
	case render3d.LineModeLoop:
		return gltf.ModeLineLoop, nil
	default:
		return 0, fmt.Errorf("unsupported line mode %d", mode)
	}
}

func extraPrimitiveColor0(linearCols [][4]float32, srgbCols []color.RGBA, n int) ([][4]float32, error) {
	if len(linearCols) > 0 {
		if len(linearCols) != n {
			return nil, fmt.Errorf("linear colors length %d does not match %d positions", len(linearCols), n)
		}
		for i, c := range linearCols {
			if !isFinite(c[0]) || !isFinite(c[1]) || !isFinite(c[2]) || !isFinite(c[3]) {
				return nil, fmt.Errorf("linear color %d is not finite", i)
			}
			if c[0] < 0 || c[1] < 0 || c[2] < 0 || c[3] < 0 {
				return nil, fmt.Errorf("linear color %d has negative component", i)
			}
		}
		return linearCols, nil
	}
	if len(srgbCols) > 0 {
		if len(srgbCols) != n {
			return nil, fmt.Errorf("colors length %d does not match %d positions", len(srgbCols), n)
		}
		out := make([][4]float32, n)
		for i, c := range srgbCols {
			out[i] = [4]float32{
				srgbToLinear(float64(c.R) / 255.0),
				srgbToLinear(float64(c.G) / 255.0),
				srgbToLinear(float64(c.B) / 255.0),
				float32(c.A) / 255.0,
			}
		}
		return out, nil
	}
	return nil, nil
}

// pointCloudExportCustom builds the custom attribute map to write for pd,
// encoding Cloud.Sizes as _RADIUS (world-space radius = 0.5 * effSize * size)
// when SizeAttenuation is true and as _SIZE otherwise, alongside any additional
// attributes in pd.Custom.
func pointCloudExportCustom(pd *PointCloudDrawable, n int) (map[string]render3d.VertexAttribute, error) {
	if err := validateExtraCustomAttributes(pd.Custom, n); err != nil {
		return nil, err
	}
	hasSizes := len(pd.Cloud.Sizes) > 0
	if !hasSizes && len(pd.Custom) == 0 {
		return nil, nil
	}
	out := make(map[string]render3d.VertexAttribute, len(pd.Custom)+1)
	maps.Copy(out, pd.Custom)
	if hasSizes {
		if pd.SizeAttenuation {
			effSize := pd.Size
			if !isFinite(effSize) || effSize <= 0 {
				effSize = render3d.DefaultPointSize
			}
			radii := make([]float32, n)
			for i, s := range pd.Cloud.Sizes {
				radii[i] = cleanFloat32(0.5 * effSize * s)
			}
			out[gltfPointRadiusAttr] = render3d.VertexAttribute{
				Format:     render3d.VertexAttributeFloat,
				Components: 1,
				Data:       radii,
			}
		} else {
			sizes := make([]float32, n)
			for i, s := range pd.Cloud.Sizes {
				sizes[i] = cleanFloat32(s)
			}
			out[gltfPointSizeAttr] = render3d.VertexAttribute{
				Format:     render3d.VertexAttributeFloat,
				Components: 1,
				Data:       sizes,
			}
		}
	}
	return out, nil
}

func validateExtraCustomAttributes(custom map[string]render3d.VertexAttribute, n int) error {
	for _, name := range slices.Sorted(maps.Keys(custom)) {
		if !strings.HasPrefix(name, "_") || len(name) < 2 {
			return fmt.Errorf("custom attribute %q must start with '_'", name)
		}
		if err := custom[name].Validate(n); err != nil {
			return fmt.Errorf("custom attribute %q: %w", name, err)
		}
	}
	return nil
}

func (e *glbExporter) exportExtraGeometry(mode gltf.PrimitiveMode, positions []math3d.Vec3, indices []uint32, colors [][4]float32, custom map[string]render3d.VertexAttribute) ([32]byte, exportGeomAccessors) {
	key := hashExtraGeometry(mode, positions, indices, colors, custom)
	if acc, ok := e.extraGeomCache[key]; ok {
		return key, acc
	}

	n := len(positions)
	posBuf := make([]byte, n*12)
	minP := [3]float32{cleanFloat32(positions[0].X), cleanFloat32(positions[0].Y), cleanFloat32(positions[0].Z)}
	maxP := minP
	for i, pt := range positions {
		x, y, z := cleanFloat32(pt.X), cleanFloat32(pt.Y), cleanFloat32(pt.Z)
		if x < minP[0] {
			minP[0] = x
		}
		if y < minP[1] {
			minP[1] = y
		}
		if z < minP[2] {
			minP[2] = z
		}
		if x > maxP[0] {
			maxP[0] = x
		}
		if y > maxP[1] {
			maxP[1] = y
		}
		if z > maxP[2] {
			maxP[2] = z
		}
		binary.LittleEndian.PutUint32(posBuf[i*12+0:], math.Float32bits(x))
		binary.LittleEndian.PutUint32(posBuf[i*12+4:], math.Float32bits(y))
		binary.LittleEndian.PutUint32(posBuf[i*12+8:], math.Float32bits(z))
	}
	posBV := e.addBufferView(posBuf, 34962) // ARRAY_BUFFER
	posAcc := e.addAccessor(exportGLTFAccessor{
		BufferView:    posBV,
		ComponentType: int(gltf.ComponentFloat),
		Count:         n,
		Type:          string(gltf.AccessorVec3),
		Min:           []float32{minP[0], minP[1], minP[2]},
		Max:           []float32{maxP[0], maxP[1], maxP[2]},
	})

	attrs := map[string]int{"POSITION": posAcc}

	if len(colors) == n {
		colBuf := make([]byte, n*16)
		for i, c := range colors {
			binary.LittleEndian.PutUint32(colBuf[i*16+0:], math.Float32bits(cleanFloat32(c[0])))
			binary.LittleEndian.PutUint32(colBuf[i*16+4:], math.Float32bits(cleanFloat32(c[1])))
			binary.LittleEndian.PutUint32(colBuf[i*16+8:], math.Float32bits(cleanFloat32(c[2])))
			binary.LittleEndian.PutUint32(colBuf[i*16+12:], math.Float32bits(cleanFloat32(c[3])))
		}
		colBV := e.addBufferView(colBuf, 34962)
		attrs["COLOR_0"] = e.addAccessor(exportGLTFAccessor{
			BufferView:    colBV,
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec4),
		})
	}

	if len(custom) > 0 {
		e.writeCustomAttributes(custom, n, true, attrs)
	}

	var idxAccPtr *int
	if len(indices) > 0 {
		var idxBuf []byte
		idxCompType := int(gltf.ComponentUnsignedInt)
		// Keep index 0xFFFF unused per glTF 2.0 / WebGL 2 primitive restart rule.
		if n <= math.MaxUint16 {
			idxCompType = int(gltf.ComponentUnsignedShort)
			idxBuf = make([]byte, len(indices)*2)
			for i, idx := range indices {
				binary.LittleEndian.PutUint16(idxBuf[i*2:], uint16(idx))
			}
		} else {
			idxBuf = make([]byte, len(indices)*4)
			for i, idx := range indices {
				binary.LittleEndian.PutUint32(idxBuf[i*4:], idx)
			}
		}
		idxBV := e.addBufferView(idxBuf, 34963) // ELEMENT_ARRAY_BUFFER
		idxAcc := e.addAccessor(exportGLTFAccessor{
			BufferView:    idxBV,
			ComponentType: idxCompType,
			Count:         len(indices),
			Type:          string(gltf.AccessorScalar),
		})
		idxAccPtr = &idxAcc
	}

	acc := exportGeomAccessors{attrs: attrs, indices: idxAccPtr}
	e.extraGeomCache[key] = acc
	return key, acc
}

func hashExtraGeometry(mode gltf.PrimitiveMode, positions []math3d.Vec3, indices []uint32, colors [][4]float32, custom map[string]render3d.VertexAttribute) [32]byte {
	h := sha256.New()
	var buf [16]byte
	binary.LittleEndian.PutUint32(buf[0:4], uint32(mode))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(positions)))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(len(indices)))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(len(colors)))
	_, _ = h.Write(buf[:])
	for _, p := range positions {
		binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(p.X)))
		binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(cleanFloat32(p.Y)))
		binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(cleanFloat32(p.Z)))
		_, _ = h.Write(buf[:12])
	}
	for _, idx := range indices {
		binary.LittleEndian.PutUint32(buf[0:4], idx)
		_, _ = h.Write(buf[:4])
	}
	for _, c := range colors {
		binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(c[0])))
		binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(cleanFloat32(c[1])))
		binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(cleanFloat32(c[2])))
		binary.LittleEndian.PutUint32(buf[12:16], math.Float32bits(cleanFloat32(c[3])))
		_, _ = h.Write(buf[:])
	}
	if len(custom) > 0 {
		ch := hashCustom(custom)
		_, _ = h.Write(ch[:])
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func (e *glbExporter) recordSkippedPointsAndLines() {
	for _, pd := range e.built.PointClouds {
		if pd == nil {
			continue
		}
		target := pd.Object
		if target == "" && pd.Node != nil {
			target = pd.Node.Name
		}
		switch {
		case pd.Node == nil:
			e.addSkip("point_cloud", target, "point cloud has no node")
		case !e.nodeIncluded(pd.Node):
			e.addSkip("point_cloud", target, "point cloud node is hidden or disabled")
		case len(pd.Cloud.Positions) == 0:
			e.addSkip("point_cloud", target, "point cloud has no points")
		case !e.exportedPointClouds[pd]:
			e.addSkip("point_cloud", target, "point cloud node is outside exported scene roots")
		}
	}
	for _, ld := range e.built.Lines {
		if ld == nil {
			continue
		}
		target := ld.Object
		if target == "" && ld.Node != nil {
			target = ld.Node.Name
		}
		switch {
		case ld.Node == nil:
			e.addSkip("line", target, "line has no node")
		case !e.nodeIncluded(ld.Node):
			e.addSkip("line", target, "line node is hidden or disabled")
		case len(ld.Mesh.Positions) == 0:
			e.addSkip("line", target, "line has no vertices")
		case !e.exportedLines[ld]:
			e.addSkip("line", target, "line node is outside exported scene roots")
		}
	}
}
