package render3d_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func hlodMakeCheckerTex(size int, a, b color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := max(size/2, 1)
	for y := range size {
		for x := range size {
			c := a
			if ((x/half)+(y/half))%2 == 1 {
				c = b
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func hlodMakeSolidTex(size int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func hlodMakeBox(t *testing.T, half float32) render3d.Mesh {
	t.Helper()
	m, err := mesh3d.BoxMesh(half*2, half*2, half*2, 1, 1, 1)
	if err != nil {
		t.Fatalf("BoxMesh: %v", err)
	}
	return m
}

func hlodMakeSphere(t *testing.T, radius float32, segs, rings int) render3d.Mesh {
	t.Helper()
	m, err := mesh3d.SphereMesh(radius, segs, rings, mesh3d.SphereOptions{})
	if err != nil {
		t.Fatalf("SphereMesh: %v", err)
	}
	return m
}

func hlodMakeCylinder(t *testing.T, radius, height float32, segs int) render3d.Mesh {
	t.Helper()
	m, err := mesh3d.CylinderMesh(radius, radius, height, segs, 1, mesh3d.CylinderOptions{})
	if err != nil {
		t.Fatalf("CylinderMesh: %v", err)
	}
	return m
}

func TestHLODClusterGridAndHierarchical(t *testing.T) {
	box := hlodMakeBox(t, 0.5)
	makeObj := func(id string, x, y, z float32) render3d.HLODSourceObject {
		part := render3d.DefaultHLODBakePart(box)
		part.ObjectID = id
		part.Transform = math3d.Translate(math3d.Vec3{X: x, Y: y, Z: z})
		return render3d.HLODSourceObject{
			ID:    id,
			Parts: []render3d.HLODBakePart{part},
		}
	}

	// Cell (0,0,0): 4 objects; Cell (2,0,0): 2 objects; Cell (5,0,0): 1 singleton (skipped).
	// Plus filtered objects: Dynamic, Transparent, Skinned, Hidden, all-AlphaBlend.
	blendPart := render3d.DefaultHLODBakePart(box)
	blendPart.AlphaMode = render3d.AlphaBlend
	blendPart.Transform = math3d.Translate(math3d.Vec3{X: 1, Y: 0, Z: 1})

	objs := []render3d.HLODSourceObject{
		makeObj("prop_d", 3, 0, 2),
		makeObj("prop_a", 1, 0, 1),
		makeObj("prop_c", 2, 0, 3),
		makeObj("prop_b", 4, 0, 1),
		makeObj("east_2", 22, 0, 1),
		makeObj("east_1", 21, 0, 2),
		makeObj("singleton_far", 55, 0, 0),
		{ID: "dyn", Bounds: math3d.AABB{Min: math3d.Vec3{X: 1}, Max: math3d.Vec3{X: 2, Y: 1, Z: 1}}, Dynamic: true},
		{ID: "trans", Bounds: math3d.AABB{Min: math3d.Vec3{X: 1}, Max: math3d.Vec3{X: 2, Y: 1, Z: 1}}, Transparent: true},
		{ID: "skin", Bounds: math3d.AABB{Min: math3d.Vec3{X: 1}, Max: math3d.Vec3{X: 2, Y: 1, Z: 1}}, Skinned: true},
		{ID: "hid", Bounds: math3d.AABB{Min: math3d.Vec3{X: 1}, Max: math3d.Vec3{X: 2, Y: 1, Z: 1}}, Hidden: true},
		{ID: "blend_only", Parts: []render3d.HLODBakePart{blendPart}},
	}

	gridOpts := render3d.HLODClusterOptions{
		Mode:              render3d.HLODClusterGrid,
		CellSize:          10,
		MinClusterObjects: 2,
	}
	clustersA, err := render3d.ClusterHLODObjects(objs, gridOpts)
	if err != nil {
		t.Fatalf("ClusterHLODObjects grid: %v", err)
	}
	if len(clustersA) != 2 {
		t.Fatalf("grid clusters = %d, want 2: %+v", len(clustersA), clustersA)
	}
	if clustersA[0].ID != "hlod_0000" || clustersA[0].Cell != [3]int{0, 0, 0} {
		t.Fatalf("cluster 0 = %+v, want id=hlod_0000 cell=[0 0 0]", clustersA[0])
	}
	wantC0 := []string{"prop_a", "prop_b", "prop_c", "prop_d"}
	if !slices.Equal(clustersA[0].ObjectIDs, wantC0) {
		t.Fatalf("cluster 0 ObjectIDs = %v, want %v", clustersA[0].ObjectIDs, wantC0)
	}
	wantC1 := []string{"east_1", "east_2"}
	if !slices.Equal(clustersA[1].ObjectIDs, wantC1) {
		t.Fatalf("cluster 1 ObjectIDs = %v, want %v", clustersA[1].ObjectIDs, wantC1)
	}

	// Permuted input order must yield identical clusters.
	reversed := slices.Clone(objs)
	slices.Reverse(reversed)
	clustersB, err := render3d.ClusterHLODObjects(reversed, gridOpts)
	if err != nil {
		t.Fatalf("ClusterHLODObjects grid reversed: %v", err)
	}
	if len(clustersB) != len(clustersA) {
		t.Fatalf("reversed cluster count = %d, want %d", len(clustersB), len(clustersA))
	}
	for i := range clustersA {
		if clustersA[i].ID != clustersB[i].ID || !slices.Equal(clustersA[i].ObjectIDs, clustersB[i].ObjectIDs) || clustersA[i].Bounds != clustersB[i].Bounds {
			t.Fatalf("cluster %d not deterministic under input permutation: %+v vs %+v", i, clustersA[i], clustersB[i])
		}
	}

	// MinDrawCalls filters out the 2-object east cluster while keeping the 4-object west cluster.
	highDrawOpts := gridOpts
	highDrawOpts.MinDrawCalls = 3
	filtered, err := render3d.ClusterHLODObjects(objs, highDrawOpts)
	if err != nil {
		t.Fatalf("ClusterHLODObjects MinDrawCalls: %v", err)
	}
	if len(filtered) != 1 || len(filtered[0].ObjectIDs) != 4 {
		t.Fatalf("MinDrawCalls=3 clusters = %+v, want 1 cluster of 4 objects", filtered)
	}

	// MaxClusterObjects subdivides oversized grid cells cleanly.
	capOpts := gridOpts
	capOpts.MaxClusterObjects = 2
	capped, err := render3d.ClusterHLODObjects(objs, capOpts)
	if err != nil {
		t.Fatalf("ClusterHLODObjects MaxClusterObjects: %v", err)
	}
	if len(capped) != 3 {
		t.Fatalf("MaxClusterObjects=2 clusters = %d, want 3", len(capped))
	}
	for _, c := range capped {
		if len(c.ObjectIDs) > 2 {
			t.Fatalf("cluster %s exceeded MaxClusterObjects=2: %v", c.ID, c.ObjectIDs)
		}
	}

	// Hierarchical bounding-volume clustering groups the two tight clusters independently and skips the far singleton.
	hierOpts := render3d.HLODClusterOptions{
		Mode:              render3d.HLODClusterHierarchical,
		MaxClusterRadius:  4.0,
		MinClusterObjects: 2,
	}
	hierA, err := render3d.ClusterHLODObjects(objs, hierOpts)
	if err != nil {
		t.Fatalf("ClusterHLODObjects hierarchical: %v", err)
	}
	hierB, err := render3d.ClusterHLODObjects(reversed, hierOpts)
	if err != nil {
		t.Fatalf("ClusterHLODObjects hierarchical reversed: %v", err)
	}
	if len(hierA) != 2 || len(hierB) != 2 {
		t.Fatalf("hierarchical clusters = %d / %d, want 2", len(hierA), len(hierB))
	}
	for i := range hierA {
		if hierA[i].Radius > hierOpts.MaxClusterRadius+1e-4 {
			t.Errorf("cluster %s radius %v exceeds MaxClusterRadius %v", hierA[i].ID, hierA[i].Radius, hierOpts.MaxClusterRadius)
		}
		if !slices.Equal(hierA[i].ObjectIDs, hierB[i].ObjectIDs) {
			t.Errorf("hierarchical cluster %d differs on permuted input: %v vs %v", i, hierA[i].ObjectIDs, hierB[i].ObjectIDs)
		}
	}
}

func build24MultiMaterialParts(t *testing.T) []render3d.HLODBakePart {
	t.Helper()
	sphere := hlodMakeSphere(t, 0.55, 16, 10)
	cyl := hlodMakeCylinder(t, 0.45, 1.2, 16)
	box := hlodMakeBox(t, 0.5)

	redTex := hlodMakeCheckerTex(16, color.NRGBA{235, 45, 40, 255}, color.NRGBA{210, 65, 55, 255})
	greenTex := hlodMakeCheckerTex(16, color.NRGBA{40, 215, 65, 255}, color.NRGBA{60, 190, 80, 255})
	blueTex := hlodMakeCheckerTex(16, color.NRGBA{45, 95, 235, 255}, color.NRGBA{65, 120, 220, 255})
	goldTex := hlodMakeSolidTex(8, color.NRGBA{240, 195, 55, 255})
	metalMRTex := hlodMakeSolidTex(8, color.NRGBA{255, 64, 240, 255}) // G=0.25 rough, B=0.94 metal
	roughMRTex := hlodMakeSolidTex(8, color.NRGBA{255, 230, 10, 255}) // G=0.90 rough, B=0.04 metal

	parts := make([]render3d.HLODBakePart, 0, 24)
	for i := range 24 {
		row := i / 6
		col := i % 6
		pos := math3d.Vec3{
			X: (float32(col) - 2.5) * 1.6,
			Y: 0.6 + float32(i%3)*0.25,
			Z: (float32(row) - 1.5) * 1.6,
		}
		rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(i)*0.37)
		scale := math3d.Vec3{X: 1, Y: 1, Z: 1}
		if i%5 == 0 {
			// Exercise negative-determinant mirrored transforms.
			scale.X = -1.1
		}
		var m render3d.Mesh
		switch i % 3 {
		case 0:
			m = sphere
		case 1:
			m = cyl
		default:
			m = box
		}
		p := render3d.DefaultHLODBakePart(m)
		p.ObjectID = "prop_" + string(rune('a'+i))
		p.Transform = math3d.TRS(pos, rot, scale)
		switch i % 4 {
		case 0:
			p.BaseColor = [4]float32{1, 1, 1, 1}
			p.AlbedoTexture = redTex
			p.Roughness = 1
			p.Metallic = 1
			p.MaterialTexture = roughMRTex
		case 1:
			p.BaseColor = [4]float32{1, 1, 1, 1}
			p.AlbedoTexture = greenTex
			p.Roughness = 0.75
			p.Metallic = 0.05
		case 2:
			p.BaseColor = [4]float32{1, 1, 1, 1}
			p.AlbedoTexture = blueTex
			p.Roughness = 0.6
			p.Metallic = 0.1
		default:
			p.BaseColor = [4]float32{1, 1, 1, 1}
			p.AlbedoTexture = goldTex
			p.Roughness = 1
			p.Metallic = 1
			p.MaterialTexture = metalMRTex
		}
		parts = append(parts, p)
	}
	return parts
}

func TestHLODBake24MultiMaterialPropsAndGLB(t *testing.T) {
	parts := build24MultiMaterialParts(t)
	opts := render3d.HLODBakeOptions{
		TargetTriangles: 600,
		AtlasSize:       256,
		GutterPixels:    4,
	}
	proxy, err := render3d.BakeHLODCluster(parts, opts)
	if err != nil {
		t.Fatalf("BakeHLODCluster: %v", err)
	}
	if proxy.SourceParts != 24 {
		t.Fatalf("SourceParts = %d, want 24", proxy.SourceParts)
	}
	if proxy.SourceTriangles < 1500 {
		t.Fatalf("SourceTriangles = %d, expected >= 1500 for 24 detailed props", proxy.SourceTriangles)
	}
	if proxy.ProxyTriangles >= proxy.SourceTriangles {
		t.Fatalf("ProxyTriangles = %d not reduced from SourceTriangles = %d", proxy.ProxyTriangles, proxy.SourceTriangles)
	}
	if proxy.ProxyTriangles > 750 {
		t.Fatalf("ProxyTriangles = %d exceeded budget target 600 (+tolerance)", proxy.ProxyTriangles)
	}
	if proxy.Emissive != nil || proxy.EmissiveStrength != 0 {
		t.Fatalf("zero-emission cluster produced Emissive=%v strength=%v, want nil/0", proxy.Emissive != nil, proxy.EmissiveStrength)
	}

	// Verify all proxy UVs stay inside [0, 1]^2 and charts do not overlap.
	for i, uv := range proxy.Mesh.UVs {
		if uv.X < 0 || uv.X > 1 || uv.Y < 0 || uv.Y > 1 {
			t.Fatalf("proxy UV[%d] = %v out of [0, 1]^2", i, uv)
		}
	}
	if len(proxy.Charts) == 0 {
		t.Fatal("proxy.Charts is empty")
	}
	for i := range proxy.Charts {
		a := proxy.Charts[i]
		if a.W <= 0 || a.H <= 0 || a.X < 0 || a.Y < 0 || a.X+a.W > proxy.AtlasSize || a.Y+a.H > proxy.AtlasSize {
			t.Fatalf("chart %d rect (%d,%d,%d,%d) out of bounds for atlas %d", i, a.X, a.Y, a.W, a.H, proxy.AtlasSize)
		}
		for j := i + 1; j < len(proxy.Charts); j++ {
			b := proxy.Charts[j]
			if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
				t.Fatalf("charts %d and %d overlap: %+v vs %+v", i, j, a, b)
			}
		}
	}

	// Verify multi-material colors (red, green, blue, gold) and metallic vs dielectric values were baked into the atlases.
	var redPx, greenPx, bluePx, goldPx, metallicPx, roughPx int
	for y := range proxy.AtlasSize {
		for x := range proxy.AtlasSize {
			c := proxy.Albedo.NRGBAAt(x, y)
			if c.R > 170 && c.G < 100 && c.B < 100 {
				redPx++
			}
			if c.G > 160 && c.R < 100 && c.B < 110 {
				greenPx++
			}
			if c.B > 170 && c.R < 100 && c.G < 140 {
				bluePx++
			}
			if c.R > 190 && c.G > 150 && c.B < 100 {
				goldPx++
			}
			mr := proxy.MetallicRoughness.NRGBAAt(x, y)
			if mr.B > 200 && mr.G < 100 {
				metallicPx++
			}
			if mr.B < 30 && mr.G > 180 {
				roughPx++
			}
		}
	}
	if redPx == 0 || greenPx == 0 || bluePx == 0 || goldPx == 0 {
		t.Fatalf("expected all 4 prop color classes in baked albedo atlas: red=%d green=%d blue=%d gold=%d", redPx, greenPx, bluePx, goldPx)
	}
	if metallicPx == 0 || roughPx == 0 {
		t.Fatalf("expected both metallic and rough dielectric pixels in metallic-roughness atlas: metallic=%d rough=%d", metallicPx, roughPx)
	}

	// Verify exported .glb round-trips cleanly through pkg/gltf with 1 mesh, 1 primitive, 1 material, UVs, tangents, and embedded PNGs.
	glbBytes, err := proxy.EncodeGLB()
	if err != nil {
		t.Fatalf("EncodeGLB: %v", err)
	}
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load(HLOD GLB): %v", err)
	}
	if len(doc.Meshes) != 1 {
		t.Fatalf("GLB meshes = %d, want 1", len(doc.Meshes))
	}
	if len(doc.Meshes[0].Primitives) != 1 {
		t.Fatalf("GLB primitives = %d, want 1", len(doc.Meshes[0].Primitives))
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.Positions) != len(proxy.Mesh.Positions) {
		t.Fatalf("GLB positions = %d, want %d", len(prim.Positions), len(proxy.Mesh.Positions))
	}
	if len(prim.Normals) != len(proxy.Mesh.Normals) {
		t.Fatalf("GLB normals = %d, want %d", len(prim.Normals), len(proxy.Mesh.Normals))
	}
	if len(prim.TexCoords0) != len(proxy.Mesh.UVs) {
		t.Fatalf("GLB TEXCOORD_0 = %d, want %d", len(prim.TexCoords0), len(proxy.Mesh.UVs))
	}
	if len(prim.Tangents) != len(proxy.Mesh.Tangents) {
		t.Fatalf("GLB TANGENT = %d, want %d", len(prim.Tangents), len(proxy.Mesh.Tangents))
	}
	if len(doc.Materials) != 1 {
		t.Fatalf("GLB materials = %d, want 1", len(doc.Materials))
	}
	mat := doc.Materials[0]
	if mat.BaseColorTexture == nil || mat.MetallicRoughnessTexture == nil || mat.NormalTexture == nil || mat.OcclusionTexture == nil {
		t.Fatalf("GLB material missing PBR textures: %+v", mat)
	}
	if mat.EmissiveTexture != nil {
		t.Fatalf("GLB material unexpectedly set EmissiveTexture for zero-emission cluster")
	}
	if len(doc.Images) != 4 {
		t.Fatalf("GLB embedded images = %d, want 4", len(doc.Images))
	}
}

func TestHLODBakeNormalMapEmissiveAndOcclusion(t *testing.T) {
	// Flat +Z quad carrying a tilted tangent-space normal map (+X tilt), HDR emission, and dark occlusion texture.
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	// Tangent-space normal tilted toward +X: (0.6, 0.0, 0.8) -> RGB (204, 128, 230).
	tiltedNormal := hlodMakeSolidTex(8, color.NRGBA{204, 128, 230, 255})
	occTex := hlodMakeSolidTex(8, color.NRGBA{102, 102, 102, 255}) // 0.4 AO

	part := render3d.DefaultHLODBakePart(quad)
	part.BaseColor = [4]float32{0.5, 0.5, 0.5, 1}
	part.NormalTexture = tiltedNormal
	part.NormalScale = 1
	part.Emissive = [3]float32{2.5, 1.0, 0.25}
	part.OcclusionTexture = occTex
	part.OcclusionStrength = 1

	proxy, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{part}, render3d.HLODBakeOptions{
		ReductionRatio: 1,
		AtlasSize:      64,
		GutterPixels:   2,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster: %v", err)
	}

	// Verify HDR emission atlas + strength + GLB KHR_materials_emissive_strength round-trip.
	if proxy.Emissive == nil {
		t.Fatal("expected non-nil Emissive atlas for emissive cluster")
	}
	if math.Abs(float64(proxy.EmissiveStrength-2.5)) > 0.05 {
		t.Fatalf("EmissiveStrength = %v, want ~2.5", proxy.EmissiveStrength)
	}
	glbBytes, err := proxy.EncodeGLB()
	if err != nil {
		t.Fatalf("EncodeGLB emissive: %v", err)
	}
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load emissive GLB: %v", err)
	}
	if doc.Materials[0].EmissiveTexture == nil {
		t.Fatal("GLB missing EmissiveTexture")
	}
	es, err := doc.Materials[0].EmissiveStrength()
	if err != nil {
		t.Fatalf("GLB EmissiveStrength: %v", err)
	}
	if math.Abs(float64(es-2.5)) > 0.05 {
		t.Fatalf("GLB EmissiveStrength = %v, want ~2.5", es)
	}

	// Verify baked tangent-space normal reconstructs world-space normal ~(0.6, 0.0, 0.8) on the proxy mesh!
	i0, i1, i2 := proxy.Mesh.Indices[0], proxy.Mesh.Indices[1], proxy.Mesh.Indices[2]
	uvC := proxy.Mesh.UVs[i0].Add(proxy.Mesh.UVs[i1]).Add(proxy.Mesh.UVs[i2]).Scale(1.0 / 3.0)
	px := int(uvC.X * float32(proxy.AtlasSize))
	py := int(uvC.Y * float32(proxy.AtlasSize))
	nc := proxy.Normal.NRGBAAt(px, py)
	ts := math3d.Vec3{
		X: float32(nc.R)*(2.0/255.0) - 1,
		Y: float32(nc.G)*(2.0/255.0) - 1,
		Z: float32(nc.B)*(2.0/255.0) - 1,
	}.Norm()

	pN := proxy.Mesh.Normals[i0].Norm()
	pT4 := proxy.Mesh.Tangents[i0]
	pT := math3d.Vec3{X: pT4.X, Y: pT4.Y, Z: pT4.Z}.Norm()
	pB := pN.Cross(pT).Scale(pT4.W).Norm()
	reconWorldN := pT.Scale(ts.X).Add(pB.Scale(ts.Y)).Add(pN.Scale(ts.Z)).Norm()
	wantWorldN := math3d.Vec3{X: 0.6, Y: 0, Z: 0.8}.Norm()
	if reconWorldN.Dot(wantWorldN) < 0.98 {
		t.Fatalf("reconstructed baked world normal = %v, want ~%v (dot=%v)", reconWorldN, wantWorldN, reconWorldN.Dot(wantWorldN))
	}

	// Verify source AO (0.4 -> ~102) propagated into Occlusion atlas.
	aoPx := proxy.Occlusion.NRGBAAt(px, py)
	if aoPx.R < 90 || aoPx.R > 115 {
		t.Fatalf("baked occlusion R = %d, want ~102 (0.4)", aoPx.R)
	}

	// Verify SelfOcclusionSamples darkens concave L-corner compared to exposed face.
	wall := render3d.DefaultHLODBakePart(quad)
	wall.Transform = math3d.Translate(math3d.Vec3{Z: 0})
	sideWall := render3d.DefaultHLODBakePart(quad)
	sideWall.Transform = math3d.TRS(math3d.Vec3{X: 0, Y: 0, Z: 1}, math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2), math3d.Vec3One())
	aoProxy, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{wall, sideWall}, render3d.HLODBakeOptions{
		ReductionRatio:       1,
		AtlasSize:            64,
		GutterPixels:         2,
		SelfOcclusionSamples: 12,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster self-AO: %v", err)
	}
	minAO, maxAO := uint8(255), uint8(0)
	for _, ch := range aoProxy.Charts {
		for y := ch.Y; y < ch.Y+ch.H; y++ {
			for x := ch.X; x < ch.X+ch.W; x++ {
				v := aoProxy.Occlusion.NRGBAAt(x, y).R
				if v < minAO {
					minAO = v
				}
				if v > maxAO {
					maxAO = v
				}
			}
		}
	}
	if minAO >= maxAO {
		t.Fatalf("expected self-occlusion variation across L-corner, got minAO=%d maxAO=%d", minAO, maxAO)
	}
}

func TestHLODBakeMirroredTransformWindingAndNormals(t *testing.T) {
	box := hlodMakeBox(t, 0.5)
	part := render3d.DefaultHLODBakePart(box)
	part.BaseColor = [4]float32{0.9, 0.2, 0.1, 1}
	part.Transform = math3d.TRS(math3d.Vec3{X: 2, Y: 1, Z: -3}, math3d.QuatIdentity(), math3d.Vec3{X: -1, Y: 1, Z: 1})

	proxy, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{part}, render3d.HLODBakeOptions{
		ReductionRatio: 1,
		AtlasSize:      64,
		GutterPixels:   2,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster mirrored: %v", err)
	}

	// Every triangle of a box centered at origin must have outward-facing geometric winding: dot(centroid, faceNormal) > 0.
	for ti := 0; ti < len(proxy.Mesh.Indices); ti += 3 {
		p0 := proxy.Mesh.Positions[proxy.Mesh.Indices[ti]]
		p1 := proxy.Mesh.Positions[proxy.Mesh.Indices[ti+1]]
		p2 := proxy.Mesh.Positions[proxy.Mesh.Indices[ti+2]]
		centroid := p0.Add(p1).Add(p2).Scale(1.0 / 3.0)
		fn := p1.Sub(p0).Cross(p2.Sub(p0))
		if centroid.Dot(fn) <= 0 {
			t.Fatalf("mirrored proxy triangle %d has inward winding: centroid=%v faceN=%v", ti/3, centroid, fn)
		}
	}
}

func TestHLODBakeDeterminism(t *testing.T) {
	parts := build24MultiMaterialParts(t)
	opts := render3d.HLODBakeOptions{
		TargetTriangles: 480,
		AtlasSize:       128,
		GutterPixels:    2,
	}
	a, err := render3d.BakeHLODCluster(parts, opts)
	if err != nil {
		t.Fatalf("first BakeHLODCluster: %v", err)
	}
	b, err := render3d.BakeHLODCluster(parts, opts)
	if err != nil {
		t.Fatalf("second BakeHLODCluster: %v", err)
	}
	if !slices.Equal(a.Mesh.Positions, b.Mesh.Positions) || !slices.Equal(a.Mesh.Indices, b.Mesh.Indices) || !slices.Equal(a.Mesh.UVs, b.Mesh.UVs) || !slices.Equal(a.Mesh.Tangents, b.Mesh.Tangents) {
		t.Fatal("BakeHLODCluster mesh buffers are not deterministic")
	}
	if !bytes.Equal(a.Albedo.Pix, b.Albedo.Pix) || !bytes.Equal(a.Normal.Pix, b.Normal.Pix) || !bytes.Equal(a.MetallicRoughness.Pix, b.MetallicRoughness.Pix) || !bytes.Equal(a.Occlusion.Pix, b.Occlusion.Pix) {
		t.Fatal("BakeHLODCluster atlas pixels are not deterministic")
	}
	glbA, err := a.EncodeGLB()
	if err != nil {
		t.Fatalf("EncodeGLB A: %v", err)
	}
	glbB, err := b.EncodeGLB()
	if err != nil {
		t.Fatalf("EncodeGLB B: %v", err)
	}
	if !bytes.Equal(glbA, glbB) {
		t.Fatalf("EncodeGLB is not byte-for-byte deterministic (%d vs %d bytes)", len(glbA), len(glbB))
	}
}

func TestHLODValidationAndEdgeCases(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	box := hlodMakeBox(t, 0.5)

	badClusterOpts := []render3d.HLODClusterOptions{
		{Mode: render3d.HLODClusterMode(99)},
		{CellSize: -1},
		{CellSize: nan},
		{MaxClusterRadius: -2},
		{MaxClusterRadius: inf},
		{MinClusterObjects: -1},
		{MinDrawCalls: -1},
		{MaxClusterObjects: -1},
		{MinClusterObjects: 4, MaxClusterObjects: 2},
	}
	for _, o := range badClusterOpts {
		if _, err := render3d.ClusterHLODObjects(nil, o); !errors.Is(err, render3d.ErrInvalidHLOD) {
			t.Errorf("ClusterHLODObjects(%+v) err = %v, want ErrInvalidHLOD", o, err)
		}
	}

	// Duplicate object IDs and non-finite bounds.
	if _, err := render3d.ClusterHLODObjects([]render3d.HLODSourceObject{
		{ID: "dup", Bounds: math3d.AABB{Max: math3d.Vec3One()}},
		{ID: "dup", Bounds: math3d.AABB{Max: math3d.Vec3One()}},
	}, render3d.HLODClusterOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("duplicate ID err = %v, want ErrInvalidHLOD", err)
	}
	if _, err := render3d.ClusterHLODObjects([]render3d.HLODSourceObject{
		{ID: "bad_bounds", Bounds: math3d.AABB{Min: math3d.Vec3{X: nan}, Max: math3d.Vec3One()}},
	}, render3d.HLODClusterOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("non-finite bounds err = %v, want ErrInvalidHLOD", err)
	}

	// Invalid bake options.
	part := render3d.DefaultHLODBakePart(box)
	badBakeOpts := []render3d.HLODBakeOptions{
		{TargetTriangles: -1},
		{ReductionRatio: -0.1},
		{ReductionRatio: 1.5},
		{ReductionRatio: nan},
		{MaxSimplifyError: -1},
		{AtlasSize: 32},
		{AtlasSize: 300}, // not power of two
		{AtlasSize: 4096},
		{GutterPixels: 100},
		{ChartAngleDegrees: -5},
		{ChartAngleDegrees: 95},
		{ProjectionRayDistance: -1},
		{SelfOcclusionSamples: -1},
		{SelfOcclusionSamples: 100},
	}
	for _, o := range badBakeOpts {
		if _, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{part}, o); !errors.Is(err, render3d.ErrInvalidHLOD) {
			t.Errorf("BakeHLODCluster(%+v) err = %v, want ErrInvalidHLOD", o, err)
		}
	}

	// Empty parts, degenerate mesh, AlphaBlend part, non-finite transform, nil writer.
	if _, err := render3d.BakeHLODCluster(nil, render3d.HLODBakeOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("empty parts err = %v, want ErrInvalidHLOD", err)
	}
	degen := render3d.DefaultHLODBakePart(render3d.Mesh{
		Positions: []math3d.Vec3{{}, {}, {}},
		Indices:   []uint32{0, 1, 2},
	})
	if _, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{degen}, render3d.HLODBakeOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("degenerate mesh err = %v, want ErrInvalidHLOD", err)
	}
	blendPart := render3d.DefaultHLODBakePart(box)
	blendPart.AlphaMode = render3d.AlphaBlend
	if _, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{blendPart}, render3d.HLODBakeOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("AlphaBlend part err = %v, want ErrInvalidHLOD", err)
	}
	badXf := render3d.DefaultHLODBakePart(box)
	badXf.Transform = math3d.Mat4{nan}
	if _, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{badXf}, render3d.HLODBakeOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("non-finite transform err = %v, want ErrInvalidHLOD", err)
	}

	var nilProxy *render3d.HLODProxy
	if _, err := nilProxy.EncodeGLB(); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("nil proxy EncodeGLB err = %v, want ErrInvalidHLOD", err)
	}
	okProxy, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{part}, render3d.HLODBakeOptions{AtlasSize: 64, ReductionRatio: 1})
	if err != nil {
		t.Fatalf("BakeHLODCluster okProxy: %v", err)
	}
	if err := okProxy.WriteGLB(nil); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("WriteGLB(nil) err = %v, want ErrInvalidHLOD", err)
	}
}
