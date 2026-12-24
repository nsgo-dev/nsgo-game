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
		if !(hierA[i].Radius <= hierOpts.MaxClusterRadius+1e-4) {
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
		if !(uv.X >= 0) || !(uv.X <= 1) || !(uv.Y >= 0) || !(uv.Y <= 1) {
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
	if !(math.Abs(float64(proxy.EmissiveStrength-2.5)) <= 0.05) {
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
	if !(math.Abs(float64(es-2.5)) <= 0.05) {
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
	if !(reconWorldN.Dot(wantWorldN) >= 0.98) {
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
		if !(centroid.Dot(fn) > 0) {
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

func TestHLODSmallAndLargeScaleTransformsAndCharts(t *testing.T) {
	// 1. Small-scale (0.001) box preserves exact outward normals rather than collapsing to (0, 1, 0).
	box := hlodMakeBox(t, 0.5)
	tiny := render3d.DefaultHLODBakePart(box)
	tiny.BaseColor = [4]float32{0.8, 0.3, 0.2, 1}
	tiny.Transform = math3d.TRS(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.QuatIdentity(), math3d.Vec3{X: 0.001, Y: 0.001, Z: 0.001})

	tinyProxy, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{tiny}, render3d.HLODBakeOptions{
		ReductionRatio: 1,
		AtlasSize:      64,
		GutterPixels:   2,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster tiny scale=0.001: %v", err)
	}
	var hasPosX, hasNegX, hasPosZ bool
	for _, n := range tinyProxy.Mesh.Normals {
		if n.X > 0.9 {
			hasPosX = true
		}
		if n.X < -0.9 {
			hasNegX = true
		}
		if n.Z > 0.9 {
			hasPosZ = true
		}
	}
	if !hasPosX || !hasNegX || !hasPosZ {
		t.Fatalf("tiny scale=0.001 normals collapsed (hasPosX=%v hasNegX=%v hasPosZ=%v)", hasPosX, hasNegX, hasPosZ)
	}

	// 2. Coplanar subdivided grid at 500-unit scale and 0.01-unit scale each merge into 1 planar UV chart.
	grid, err := mesh3d.PlaneMesh(1, 1, 4, 4)
	if err != nil {
		t.Fatalf("PlaneMesh: %v", err)
	}
	for _, scale := range []float32{500, 0.01} {
		p := render3d.DefaultHLODBakePart(grid)
		p.Transform = math3d.TRS(math3d.Vec3Zero(), math3d.QuatIdentity(), math3d.Vec3{X: scale, Y: scale, Z: scale})
		pr, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{p}, render3d.HLODBakeOptions{
			ReductionRatio: 1,
			AtlasSize:      64,
			GutterPixels:   2,
		})
		if err != nil {
			t.Fatalf("BakeHLODCluster scale=%v: %v", scale, err)
		}
		if len(pr.Charts) != 1 {
			t.Fatalf("scale=%v coplanar 4x4 plane shattered into %d charts, want 1", scale, len(pr.Charts))
		}
	}
}

func TestHLODMirroredAndUVTransformNormalMaps(t *testing.T) {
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
	// Source tangent-space normal tilted toward +U (+X in normal map): (0.6, 0, 0.8).
	tiltedX := hlodMakeSolidTex(8, color.NRGBA{204, 128, 230, 255})

	evalBakedWorldNormal := func(t *testing.T, pr *render3d.HLODProxy) math3d.Vec3 {
		t.Helper()
		i0, i1, i2 := pr.Mesh.Indices[0], pr.Mesh.Indices[1], pr.Mesh.Indices[2]
		uvC := pr.Mesh.UVs[i0].Add(pr.Mesh.UVs[i1]).Add(pr.Mesh.UVs[i2]).Scale(1.0 / 3.0)
		px := int(uvC.X * float32(pr.AtlasSize))
		py := int(uvC.Y * float32(pr.AtlasSize))
		nc := pr.Normal.NRGBAAt(px, py)
		ts := math3d.Vec3{
			X: float32(nc.R)*(2.0/255.0) - 1,
			Y: float32(nc.G)*(2.0/255.0) - 1,
			Z: float32(nc.B)*(2.0/255.0) - 1,
		}.Norm()
		pN := pr.Mesh.Normals[i0].Norm()
		pT4 := pr.Mesh.Tangents[i0]
		pT := math3d.Vec3{X: pT4.X, Y: pT4.Y, Z: pT4.Z}.Norm()
		pB := pN.Cross(pT).Scale(pT4.W).Norm()
		return pT.Scale(ts.X).Add(pB.Scale(ts.Y)).Add(pN.Scale(ts.Z)).Norm()
	}

	// Case 1: Mirrored X transform (-1, 1, 1) flips +U tangent from +X to -X while keeping outward normal +Z.
	mirroredPart := render3d.DefaultHLODBakePart(quad)
	mirroredPart.Transform = math3d.TRS(math3d.Vec3Zero(), math3d.QuatIdentity(), math3d.Vec3{X: -1, Y: 1, Z: 1})
	mirroredPart.NormalTexture = tiltedX
	prMirror, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{mirroredPart}, render3d.HLODBakeOptions{
		ReductionRatio: 1,
		AtlasSize:      64,
		GutterPixels:   2,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster mirrored normal map: %v", err)
	}
	gotMirror := evalBakedWorldNormal(t, prMirror)
	wantMirror := math3d.Vec3{X: -0.6, Y: 0, Z: 0.8}.Norm()
	if !(gotMirror.Dot(wantMirror) >= 0.98) {
		t.Fatalf("mirrored normal map world normal = %v, want ~%v", gotMirror, wantMirror)
	}

	// Case 2: UVTransform negative U scale (-1, 1) flips +U tangent from +X to -X on unmirrored geometry.
	flipUVPart := render3d.DefaultHLODBakePart(quad)
	flipUVPart.NormalTexture = tiltedX
	flipUVPart.UVTransform = render3d.UVTransform{Scale: [2]float32{-1, 1}, Offset: [2]float32{1, 0}}
	prFlipUV, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{flipUVPart}, render3d.HLODBakeOptions{
		ReductionRatio: 1,
		AtlasSize:      64,
		GutterPixels:   2,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster flipped-U normal map: %v", err)
	}
	gotFlipUV := evalBakedWorldNormal(t, prFlipUV)
	if !(gotFlipUV.Dot(wantMirror) >= 0.98) {
		t.Fatalf("UVTransform(-1,1) normal map world normal = %v, want ~%v", gotFlipUV, wantMirror)
	}

	// Case 3: UVRotation pi/2 rotates +U tangent from +X to -Y (glTF KHR_texture_transform CCW in top-left UV).
	rotUVPart := render3d.DefaultHLODBakePart(quad)
	rotUVPart.NormalTexture = tiltedX
	rotUVPart.UVRotation = float32(math.Pi / 2)
	prRotUV, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{rotUVPart}, render3d.HLODBakeOptions{
		ReductionRatio: 1,
		AtlasSize:      64,
		GutterPixels:   2,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster rotated-UV normal map: %v", err)
	}
	gotRotUV := evalBakedWorldNormal(t, prRotUV)
	// Under +pi/2 KHR_texture_transform, increasing transformed U moves along -Y in world space on this quad.
	wantRot := math3d.Vec3{X: 0, Y: -0.6, Z: 0.8}.Norm()
	if !(gotRotUV.Dot(wantRot) >= 0.98) {
		t.Fatalf("UVRotation(pi/2) normal map world normal = %v, want ~%v", gotRotUV, wantRot)
	}
}

func TestHLODAxisAlignedBVHAndAlphaMaskFallback(t *testing.T) {
	// 1. Flat axis-aligned quad at z=0: rays parallel to Z hitting exact X/Y boundaries must still sample the quad.
	flatQuad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 2, Y: 0, Z: 0},
			{X: 2, Y: 2, Z: 0},
			{X: 0, Y: 2, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	part := render3d.DefaultHLODBakePart(flatQuad)
	part.BaseColor = [4]float32{0.1, 0.85, 0.2, 1}
	pr, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{part}, render3d.HLODBakeOptions{
		ReductionRatio:        1,
		AtlasSize:             64,
		GutterPixels:          2,
		ProjectionRayDistance: 0.25,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster flat axis-aligned quad: %v", err)
	}
	ch := pr.Charts[0]
	for y := ch.Y; y < ch.Y+ch.H; y++ {
		for x := ch.X; x < ch.X+ch.W; x++ {
			c := pr.Albedo.NRGBAAt(x, y)
			if c.G < 200 || c.R > 120 {
				t.Fatalf("flat quad texel (%d,%d) = %v, expected baked green", x, y, c)
			}
		}
	}

	// 2. AlphaMask cutout quad (fully transparent red) in front of an opaque blue quad:
	// proxy must skip discarded cutout texels in both raycast and closest-point fallback.
	cutoutTex := hlodMakeSolidTex(8, color.NRGBA{240, 20, 20, 0})
	cutoutPart := render3d.DefaultHLODBakePart(flatQuad)
	cutoutPart.Transform = math3d.Translate(math3d.Vec3{Z: 0.05})
	cutoutPart.AlbedoTexture = cutoutTex
	cutoutPart.AlphaMode = render3d.AlphaMask
	cutoutPart.AlphaCutoff = 0.5

	backdropPart := render3d.DefaultHLODBakePart(flatQuad)
	backdropPart.BaseColor = [4]float32{0.05, 0.2, 0.9, 1}

	prMask, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{cutoutPart, backdropPart}, render3d.HLODBakeOptions{
		ReductionRatio:        1,
		AtlasSize:             64,
		GutterPixels:          2,
		ProjectionRayDistance: 0.02, // forces closest-point fallback between Z=0.05 and Z=0
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster AlphaMask fallback: %v", err)
	}
	var bluePx, redPx int
	for y := range prMask.AtlasSize {
		for x := range prMask.AtlasSize {
			c := prMask.Albedo.NRGBAAt(x, y)
			if c.B > 180 && c.R < 100 {
				bluePx++
			}
			if c.R > 180 && c.B < 100 {
				redPx++
			}
		}
	}
	if bluePx == 0 || redPx != 0 {
		t.Fatalf("AlphaMask fallback baked bluePx=%d redPx=%d, want bluePx>0 and redPx==0", bluePx, redPx)
	}
}

func TestHLODClusterOverflowEmptyIDCollisionBalancedSplitAndSubUnitEmissive(t *testing.T) {
	unitBox := math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}

	// 1. Huge coordinate / tiny CellSize grid overflow returns ErrInvalidHLOD.
	if _, err := render3d.ClusterHLODObjects([]render3d.HLODSourceObject{
		{ID: "huge_a", Bounds: math3d.AABB{Min: math3d.Vec3{X: 1e12}, Max: math3d.Vec3{X: 1e12 + 1, Y: 1, Z: 1}}},
		{ID: "huge_b", Bounds: math3d.AABB{Min: math3d.Vec3{X: 1e12 + 2}, Max: math3d.Vec3{X: 1e12 + 3, Y: 1, Z: 1}}},
	}, render3d.HLODClusterOptions{Mode: render3d.HLODClusterGrid, CellSize: 1}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("grid overflow err = %v, want ErrInvalidHLOD", err)
	}

	// 2. Non-finite inverted Bounds returns ErrInvalidHLOD instead of being skipped as empty.
	if _, err := render3d.ClusterHLODObjects([]render3d.HLODSourceObject{
		{ID: "inv_inf", Bounds: math3d.AABB{Min: math3d.Vec3{X: float32(math.Inf(1))}, Max: math3d.Vec3Zero()}},
	}, render3d.HLODClusterOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("non-finite inverted bounds err = %v, want ErrInvalidHLOD", err)
	}

	// 3. Synthesized empty IDs never collide with caller-provided "object_0000".
	clusters, err := render3d.ClusterHLODObjects([]render3d.HLODSourceObject{
		{ID: "object_0000", Bounds: unitBox},
		{ID: "", Bounds: unitBox},
		{ID: "", Bounds: unitBox},
	}, render3d.HLODClusterOptions{CellSize: 10, MinClusterObjects: 2})
	if err != nil {
		t.Fatalf("synthesized ID collision test: %v", err)
	}
	if len(clusters) != 1 || len(clusters[0].ObjectIDs) != 3 {
		t.Fatalf("got clusters %+v, want 1 cluster with 3 distinct IDs", clusters)
	}
	if clusters[0].ObjectIDs[0] == clusters[0].ObjectIDs[1] || clusters[0].ObjectIDs[1] == clusters[0].ObjectIDs[2] {
		t.Fatalf("duplicate synthesized ObjectIDs: %v", clusters[0].ObjectIDs)
	}

	// 4. Balanced spatial chunking: 5 items with MaxClusterObjects=4, MinClusterObjects=2 -> [3, 2], keeping all 5.
	five := make([]render3d.HLODSourceObject, 5)
	for i := range five {
		x := float32(i) * 1.5
		five[i] = render3d.HLODSourceObject{
			ID:     "item_" + string(rune('a'+i)),
			Bounds: math3d.AABB{Min: math3d.Vec3{X: x}, Max: math3d.Vec3{X: x + 1, Y: 1, Z: 1}},
		}
	}
	splitClusters, err := render3d.ClusterHLODObjects(five, render3d.HLODClusterOptions{
		Mode:              render3d.HLODClusterGrid,
		CellSize:          30,
		MinClusterObjects: 2,
		MaxClusterObjects: 4,
	})
	if err != nil {
		t.Fatalf("balanced split: %v", err)
	}
	if len(splitClusters) != 2 || len(splitClusters[0].ObjectIDs)+len(splitClusters[1].ObjectIDs) != 5 {
		t.Fatalf("balanced split got %+v, want 2 clusters covering all 5 objects [3, 2]", splitClusters)
	}

	// 5. Sub-unit EmissiveStrength (0.5) writes scaled EmissiveFactor without KHR_materials_emissive_strength.
	box := hlodMakeBox(t, 0.5)
	p := render3d.DefaultHLODBakePart(box)
	p.Emissive = [3]float32{0.5, 0.5, 0.5}
	pr, err := render3d.BakeHLODCluster([]render3d.HLODBakePart{p}, render3d.HLODBakeOptions{
		ReductionRatio: 1,
		AtlasSize:      64,
		GutterPixels:   2,
	})
	if err != nil {
		t.Fatalf("BakeHLODCluster emissive: %v", err)
	}
	pr.EmissiveStrength = 0.5
	glbBytes, err := pr.EncodeGLB()
	if err != nil {
		t.Fatalf("EncodeGLB sub-unit emissive: %v", err)
	}
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load sub-unit emissive: %v", err)
	}
	ef := doc.Materials[0].EmissiveFactor
	if !(math.Abs(float64(ef.X-0.5)) <= 1e-4) || !(math.Abs(float64(ef.Y-0.5)) <= 1e-4) || !(math.Abs(float64(ef.Z-0.5)) <= 1e-4) {
		t.Fatalf("GLB sub-unit EmissiveFactor = %v, want (0.5, 0.5, 0.5)", ef)
	}

	// 6. Hierarchical clustering on 64 objects stays fast and permutation-deterministic.
	many := make([]render3d.HLODSourceObject, 64)
	for i := range many {
		gx := float32((i / 8) * 20)
		gz := float32((i % 8) * 2)
		many[i] = render3d.HLODSourceObject{
			ID:     "h_" + string(rune('a'+i/26)) + string(rune('a'+i%26)),
			Bounds: math3d.AABB{Min: math3d.Vec3{X: gx, Z: gz}, Max: math3d.Vec3{X: gx + 1, Y: 1, Z: gz + 1}},
		}
	}
	hA, err := render3d.ClusterHLODObjects(many, render3d.HLODClusterOptions{
		Mode:              render3d.HLODClusterHierarchical,
		MaxClusterRadius:  6,
		MinClusterObjects: 2,
	})
	if err != nil {
		t.Fatalf("hierarchical 64: %v", err)
	}
	revMany := slices.Clone(many)
	slices.Reverse(revMany)
	hB, err := render3d.ClusterHLODObjects(revMany, render3d.HLODClusterOptions{
		Mode:              render3d.HLODClusterHierarchical,
		MaxClusterRadius:  6,
		MinClusterObjects: 2,
	})
	if err != nil {
		t.Fatalf("hierarchical 64 reversed: %v", err)
	}
	if len(hA) != len(hB) || len(hA) == 0 {
		t.Fatalf("hierarchical 64 clusters = %d vs %d", len(hA), len(hB))
	}
	for i := range hA {
		if !slices.Equal(hA[i].ObjectIDs, hB[i].ObjectIDs) {
			t.Fatalf("hierarchical 64 cluster %d differs under reverse order", i)
		}
	}
}
