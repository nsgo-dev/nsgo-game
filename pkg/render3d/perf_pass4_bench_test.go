package render3d

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

func makePass4QueueItems(n int, withLOD bool) ([]DrawItem, math3d.Mat4, math3d.Vec3) {
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 300).Mul(
		math3d.LookAt(math3d.Vec3{X: 0, Y: 12, Z: 48}, math3d.Vec3{X: 0, Y: 2, Z: -20}, math3d.Vec3Up()),
	)
	camPos := math3d.Vec3{X: 0, Y: 12, Z: 48}
	items := make([]DrawItem, n)
	lods := []LODLevel{
		{MeshID: 1, MaxDistance: 30, MinScreenRatio: 0.08, Triangles: 400, Vertices: 240},
		{MeshID: 2, MaxDistance: 80, MinScreenRatio: 0.02, Triangles: 160, Vertices: 110},
		{MeshID: 3, Triangles: 48, Vertices: 36},
	}
	for i := range n {
		gx := float32((i%40)-20) * 3.0
		gy := float32(((i/40)%10)-2) * 2.2
		gz := float32(-(i/400))*4.5 + 15.0
		blend := BlendOpaque
		switch i % 20 {
		case 0, 1, 2:
			blend = BlendAlphaBlend
		case 3, 4:
			blend = BlendAlphaMask
		}
		var itemLODs []LODLevel
		if withLOD && i%3 != 0 {
			itemLODs = lods
		}
		items[i] = DrawItem{
			ID:          uint64(i + 1),
			MeshID:      uint32((i * 7) % 48),
			MaterialID:  uint32((i * 13) % 96),
			PipelineID:  uint32((i * 3) % 6),
			Blend:       blend,
			Transform:   math3d.Translate(math3d.Vec3{X: gx, Y: gy, Z: gz}),
			WorldBounds: math3d.AABB{Min: math3d.Vec3{X: gx - 0.8, Y: gy - 0.8, Z: gz - 0.8}, Max: math3d.Vec3{X: gx + 0.8, Y: gy + 0.8, Z: gz + 0.8}},
			Triangles:   180,
			Vertices:    120,
			LODs:        itemLODs,
		}
	}
	return items, vp, camPos
}

func makePass4ClusterLights(n int, spotRatio int) []ClusterLight {
	lights := make([]ClusterLight, n)
	for i := range n {
		x := float32((i%16)-8) * 3.2
		y := float32(((i/16)%4)+1) * 2.5
		z := float32(-(i/64))*4.0 + 6.0
		col := math3d.Vec3{
			X: 0.4 + 0.6*float32((i*3)%7)/6.0,
			Y: 0.4 + 0.6*float32((i*5)%7)/6.0,
			Z: 0.4 + 0.6*float32((i*7)%7)/6.0,
		}
		if spotRatio > 0 && i%spotRatio == 0 {
			dir := math3d.Vec3{X: float32((i%5)-2) * 0.15, Y: -1, Z: float32(((i/5)%5)-2) * 0.15}.Norm()
			lights[i] = NewSpotClusterLight(
				math3d.Vec3{X: x, Y: y, Z: z},
				dir,
				col,
				4.0,
				10.0+float32(i%5)*2.0,
				math3d.DegToRad(18),
				math3d.DegToRad(34),
			)
		} else {
			lights[i] = NewPointClusterLight(
				math3d.Vec3{X: x, Y: y, Z: z},
				col,
				3.0,
				8.0+float32(i%6)*1.5,
			)
		}
	}
	return lights
}

func makePass4SyntheticEXR(width, height int, compression byte) []byte {
	var buf bytes.Buffer
	buf.Write(exrMagic)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(2)) // version 2, scanline

	writeAttr := func(name, typ string, val []byte) {
		buf.WriteString(name)
		buf.WriteByte(0)
		buf.WriteString(typ)
		buf.WriteByte(0)
		_ = binary.Write(&buf, binary.LittleEndian, int32(len(val)))
		buf.Write(val)
	}

	// channels: B, G, R (alphabetical, HALF)
	var chBuf bytes.Buffer
	for _, ch := range []string{"B", "G", "R"} {
		chBuf.WriteString(ch)
		chBuf.WriteByte(0)
		_ = binary.Write(&chBuf, binary.LittleEndian, int32(exrHalf))
		chBuf.Write([]byte{0, 0, 0, 0}) // pLinear + reserved
		_ = binary.Write(&chBuf, binary.LittleEndian, int32(1))
		_ = binary.Write(&chBuf, binary.LittleEndian, int32(1))
	}
	chBuf.WriteByte(0)
	writeAttr("channels", "chlist", chBuf.Bytes())
	writeAttr("compression", "compression", []byte{compression})
	var dw [16]byte
	binary.LittleEndian.PutUint32(dw[0:], 0)
	binary.LittleEndian.PutUint32(dw[4:], 0)
	binary.LittleEndian.PutUint32(dw[8:], uint32(width-1))
	binary.LittleEndian.PutUint32(dw[12:], uint32(height-1))
	writeAttr("dataWindow", "box2i", dw[:])
	buf.WriteByte(0) // end header

	linesPerChunk := 1
	if compression == exrZIP {
		linesPerChunk = 16
	}
	chunks := (height + linesPerChunk - 1) / linesPerChunk
	lineBytes := width * 3 * 2

	offsetPos := buf.Len()
	buf.Write(make([]byte, chunks*8))

	chunkOffsets := make([]uint64, chunks)
	raw := make([]byte, lineBytes*linesPerChunk)
	pred := make([]byte, lineBytes*linesPerChunk)

	for ci := range chunks {
		chunkOffsets[ci] = uint64(buf.Len())
		row0 := ci * linesPerChunk
		lines := min(linesPerChunk, height-row0)
		nBytes := lineBytes * lines
		cur := raw[:nBytes]
		for l := range lines {
			y := row0 + l
			line := cur[l*lineBytes:]
			for chIdx := range 3 {
				chOff := chIdx * width * 2
				for x := range width {
					v := float32(0.05) + float32(x)/float32(width)*1.5 + float32(y)/float32(height)*0.5 + float32(chIdx)*0.2
					h := float32ToHalfFinite(v)
					binary.LittleEndian.PutUint16(line[chOff+x*2:], h)
				}
			}
		}

		var payload []byte
		if compression == exrNone {
			payload = cur
		} else {
			// Split even/odd bytes and apply delta predictor.
			half := (nBytes + 1) / 2
			p := pred[:nBytes]
			for i := range nBytes {
				if i&1 == 0 {
					p[i/2] = cur[i]
				} else {
					p[half+i/2] = cur[i]
				}
			}
			for i := nBytes - 1; i >= 1; i-- {
				p[i] = p[i] - p[i-1] + 128
			}
			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			_, _ = zw.Write(p)
			_ = zw.Close()
			if zbuf.Len() < nBytes {
				payload = zbuf.Bytes()
			} else {
				payload = cur
			}
		}

		_ = binary.Write(&buf, binary.LittleEndian, int32(row0))
		_ = binary.Write(&buf, binary.LittleEndian, int32(len(payload)))
		buf.Write(payload)
	}

	out := buf.Bytes()
	for ci, off := range chunkOffsets {
		binary.LittleEndian.PutUint64(out[offsetPos+ci*8:], off)
	}
	return out
}

func makePass4HDRImage(w, h int) *HDRImage {
	img, _ := NewHDRImage(w, h)
	for y := range h {
		v := float32(y) / float32(h)
		row := img.RGB[y*w : (y+1)*w]
		for x := range w {
			u := float32(x) / float32(w)
			r := 0.2 + 2.5*u*v
			g := 0.3 + 1.8*(1-v)
			bl := 0.5 + 3.0*(1-u)*(1-v)
			if x >= w/4 && x < w/4+8 && y >= h/5 && y < h/5+8 {
				r, g, bl = 25.0, 22.0, 18.0
			}
			row[x] = [3]float32{r, g, bl}
		}
	}
	return img
}

func BenchmarkPass4_QueueBuild_12k(b *testing.B) {
	items, vp, camPos := makePass4QueueItems(11799, false)
	var q Queue
	q.BuildWithLODViewProj(vp, vp, camPos, items, nil)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		q.BuildWithLODViewProj(vp, vp, camPos, items, nil)
	}
}

func BenchmarkPass4_QueueBuild_12k_LODAndOcclusion(b *testing.B) {
	items, vp, camPos := makePass4QueueItems(11799, true)
	occ := NewOcclusionBuffer(128, 72)
	occ.Clear()
	wall := NewBoxOccluder(
		math3d.AABB{Min: math3d.Vec3{X: -12, Y: -4, Z: -10}, Max: math3d.Vec3{X: 12, Y: 12, Z: -9}},
		math3d.Mat4Identity(),
	)
	occ.Rasterize(vp, wall)
	occ.BuildPyramid()
	var q Queue
	q.LODHysteresis = 0.05
	q.BuildWithLODViewProj(vp, vp, camPos, items, occ)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		q.BuildWithLODViewProj(vp, vp, camPos, items, occ)
	}
}

func BenchmarkPass4_QueueBuildShadowCasters_12k(b *testing.B) {
	items, _, _ := makePass4QueueItems(11799, false)
	lightVP := math3d.Ortho(-60, 60, -40, 40, 0.1, 200).Mul(
		math3d.LookAt(math3d.Vec3{X: 30, Y: 60, Z: 40}, math3d.Vec3{X: 0, Y: 0, Z: -20}, math3d.Vec3Up()),
	)
	var q Queue
	q.BuildShadowCasters(lightVP, 0, items)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		q.BuildShadowCasters(lightVP, 0, items)
	}
}

func BenchmarkPass4_ClusterAssign_256Point(b *testing.B) {
	grid, err := NewClusterGrid(DefaultClusterConfig())
	if err != nil {
		b.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 14, Z: 22}, math3d.DegToRad(55), 16.0/9.0, 0.5, 80)
	cam.LookAt(math3d.Vec3{X: 0, Y: 2, Z: -10}, math3d.Vec3Up())
	view, proj := cam.ViewMatrix(), cam.ProjMatrix()
	lights := makePass4ClusterLights(256, 0)
	grid.AssignLights(view, proj, 0.5, 80, lights)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		grid.AssignLights(view, proj, 0.5, 80, lights)
	}
}

func BenchmarkPass4_ClusterAssign_256Spot(b *testing.B) {
	grid, err := NewClusterGrid(DefaultClusterConfig())
	if err != nil {
		b.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 14, Z: 22}, math3d.DegToRad(55), 16.0/9.0, 0.5, 80)
	cam.LookAt(math3d.Vec3{X: 0, Y: 2, Z: -10}, math3d.Vec3Up())
	view, proj := cam.ViewMatrix(), cam.ProjMatrix()
	lights := makePass4ClusterLights(256, 1)
	grid.AssignLights(view, proj, 0.5, 80, lights)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		grid.AssignLights(view, proj, 0.5, 80, lights)
	}
}

func BenchmarkPass4_ClusterAssign_512Mixed(b *testing.B) {
	grid, err := NewClusterGrid(DefaultClusterConfig())
	if err != nil {
		b.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 14, Z: 22}, math3d.DegToRad(55), 16.0/9.0, 0.5, 80)
	cam.LookAt(math3d.Vec3{X: 0, Y: 2, Z: -10}, math3d.Vec3Up())
	view, proj := cam.ViewMatrix(), cam.ProjMatrix()
	lights := makePass4ClusterLights(512, 2)
	grid.AssignLights(view, proj, 0.5, 80, lights)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		grid.AssignLights(view, proj, 0.5, 80, lights)
	}
}

func BenchmarkPass4_PrefilterEnvironmentHDR_64(b *testing.B) {
	cm, err := StudioEnvironmentHDRCubemap(64)
	if err != nil {
		b.Fatal(err)
	}
	opts := PrefilterOptions{BaseSize: 64, MipLevels: 5, SampleCount: 64}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PrefilterEnvironmentHDR(cm, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_ComputeIrradianceSHHDR_128(b *testing.B) {
	cm, err := StudioEnvironmentHDRCubemap(128)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := ComputeIrradianceSHHDR(cm); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_DecodeHDR_1024x512(b *testing.B) {
	img := makePass4HDRImage(1024, 512)
	var encoded bytes.Buffer
	if err := EncodeHDR(&encoded, img); err != nil {
		b.Fatal(err)
	}
	raw := encoded.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := DecodeHDR(bytes.NewReader(raw)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_DecodeEXR_ZIPS_512x256(b *testing.B) {
	raw := makePass4SyntheticEXR(512, 256, exrZIPS)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := DecodeEXR(bytes.NewReader(raw)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_DecodeEXR_ZIP_512x256(b *testing.B) {
	raw := makePass4SyntheticEXR(512, 256, exrZIP)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := DecodeEXR(bytes.NewReader(raw)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_CubemapFromHDREquirect_1024x512_To128(b *testing.B) {
	img := makePass4HDRImage(1024, 512)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := CubemapFromHDREquirectangular(img, 128); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_ProceduralSkyHDR_128(b *testing.B) {
	sky := ProceduralSky{
		Top:              [3]float32{0.15, 0.4, 1.2},
		Horizon:          [3]float32{0.8, 0.85, 0.95},
		Ground:           [3]float32{0.12, 0.10, 0.08},
		Curve:            0.15,
		SunDir:           math3d.Vec3{X: 0.4, Y: -0.6, Z: -0.7}.Norm(),
		SunColor:         [3]float32{30, 28, 22},
		SunAngularRadius: 0.05,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := ProceduralSkyHDRCubemap(sky, 128); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_PhysicalSkyHDR_128(b *testing.B) {
	sky := PhysicalSky{
		SunDirection: math3d.Vec3{X: 0.3, Y: 0.45, Z: -0.84},
		SunColor:     [3]float32{22, 21, 20},
		SunDiskScale: 1.0,
		GroundColor:  [3]float32{0.18, 0.16, 0.14},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PhysicalSkyHDRCubemap(sky, 128); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_StudioEnvHDR_128(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := StudioEnvironmentHDRCubemap(128); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass4_AppendInstanceData_4096(b *testing.B) {
	const n = 4096
	transforms := make([]math3d.Mat4, n)
	colors := make([]core.Color, n)
	custom := make([]math3d.Vec4, n)
	for i := range n {
		transforms[i] = math3d.Translate(math3d.Vec3{X: float32(i % 64), Y: 0, Z: float32(i / 64)})
		colors[i] = core.Color(0xff0000ff | uint32(i&0xff)<<8)
		custom[i] = math3d.Vec4{X: float32(i), Y: 1, Z: 2, W: 3}
	}
	dst := make([]byte, 0, n*InstanceStride)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dst = AppendInstanceData(dst[:0], transforms, colors, custom)
	}
}

func BenchmarkPass4_MultiMeshCullFrustum_4096(b *testing.B) {
	const n = 4096
	transforms := make([]math3d.Mat4, n)
	for i := range n {
		transforms[i] = math3d.Translate(math3d.Vec3{
			X: float32((i%64)-32) * 2.5,
			Y: float32(((i/64)%8)-4) * 2.0,
			Z: float32(-(i / 512)) * 8.0,
		})
	}
	mm := MultiMesh{Transforms: transforms}
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 200).Mul(
		math3d.LookAt(math3d.Vec3{Y: 5, Z: 25}, math3d.Vec3{Z: -20}, math3d.Vec3Up()),
	)
	frustum := math3d.FrustumFromMat4(vp)
	localBounds := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}
	out := make([]int, 0, n)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out = mm.CullFrustum(frustum, localBounds, out)
	}
}

func BenchmarkPass4_StaticMegaBatchFilterVisible_4096(b *testing.B) {
	const n = 4096
	draws := make([]StaticBatchDraw, n)
	for i := range n {
		x := float32((i%64)-32) * 3.0
		y := float32(((i/64)%8)-2) * 2.5
		z := float32(-(i / 512)) * 8.0
		bmin := math3d.Vec3{X: x - 1, Y: y - 1, Z: z - 1}
		bmax := math3d.Vec3{X: x + 1, Y: y + 1, Z: z + 1}
		draws[i] = StaticBatchDraw{
			Bounds:   math3d.AABB{Min: bmin, Max: bmax},
			Center:   math3d.Vec3{X: x, Y: y, Z: z},
			Radius:   float32(math.Sqrt(3)),
			Pipeline: StaticPipelineKind(i % 4),
			Category: uint16(i % 4),
			TriCount: 64,
		}
	}
	mega := &StaticMegaBatch{draws: draws}
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 200).Mul(
		math3d.LookAt(math3d.Vec3{Y: 5, Z: 25}, math3d.Vec3{Z: -20}, math3d.Vec3Up()),
	)
	params := StaticCullParams{
		ViewProj:            vp,
		Eye:                 math3d.Vec3{Y: 5, Z: 25},
		CategoryMaxDist:     []float32{180, 120, 90, 60},
		MinScreenRatio:      0.005,
		MinScreenDist:       20,
		MaxScreenCullRadius: 5,
	}
	var vis StaticVisibleSet
	mega.FilterVisible(params, &vis)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		mega.FilterVisible(params, &vis)
	}
}

func BenchmarkPass4_OcclusionTestAABB_4096(b *testing.B) {
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 200).Mul(
		math3d.LookAt(math3d.Vec3{Y: 5, Z: 25}, math3d.Vec3{Z: -20}, math3d.Vec3Up()),
	)
	occ := NewOcclusionBuffer(128, 72)
	occ.Clear()
	occ.Rasterize(vp, NewBoxOccluder(
		math3d.AABB{Min: math3d.Vec3{X: -15, Y: -2, Z: 0}, Max: math3d.Vec3{X: 15, Y: 12, Z: 1}},
		math3d.Mat4Identity(),
	))
	occ.BuildPyramid()
	boxes := make([]math3d.AABB, 4096)
	for i := range boxes {
		x := float32((i%64)-32) * 1.5
		y := float32(((i/64)%8)-1) * 1.5
		z := float32(-(i/512))*6.0 - 2.0
		boxes[i] = math3d.AABB{Min: math3d.Vec3{X: x - 0.5, Y: y - 0.5, Z: z - 0.5}, Max: math3d.Vec3{X: x + 0.5, Y: y + 0.5, Z: z + 0.5}}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for b.Loop() {
		vis := 0
		for i := range boxes {
			if occ.TestAABB(boxes[i], vp) {
				vis++
			}
		}
		sink = vis
	}
	_ = sink
}

func BenchmarkPass4_PBRDrawUniformEncode_1000(b *testing.B) {
	u := NewPBRDrawUniform(math3d.Translate(math3d.Vec3{X: 3, Y: 4, Z: 5}), PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.8, Y: 0.4, Z: 0.2},
		Alpha:     1,
		Metallic:  0.5,
		Roughness: 0.35,
	})
	var dst [PBRDrawUniformSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for range 1000 {
			u.Encode(dst[:])
		}
	}
}
