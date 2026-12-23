package gltf

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestLoadOBJTopologyQuadsPentagonGroupsAndAlternatingMaterials(t *testing.T) {
	// Acceptance: quads, a pentagon, two g groups inside one o, and alternating
	// usemtl round-trip with exact face sizes, v order, and file face order.
	src := `# test mesh
o Hull
v 10 0 0
v 0 20 0
v 0 0 30
v 1 1 0
v 2 2 0
v 3 0 0
v 4 1 0
v 5 2 0
v 6 1 0
vt 0.1 0.9
vt 0.2 0.8
vt 0.3 0.7
vn 0 0 1
vn 0 1 0

g front_panel
usemtl metal
s 1
f 4/1/1 1/2/1 2/3/1 3/1/1
usemtl trim
s 2
f 5/1/2 6/2/2 7/3/2 8/1/2 9/2/2

g back_panel side_strip
usemtl metal
s off
f 1/1/1 3/2/1 5/3/1 2/1/1
usemtl trim
s 0
f 9/1/2 8/2/2 7/3/2
`
	topo, err := LoadOBJTopology([]byte(src))
	if err != nil {
		t.Fatalf("LoadOBJTopology: %v", err)
	}

	// Vertices must stay in exact v statement order (not first-face-use order).
	wantPos := []math3d.Vec3{
		{X: 10, Y: 0, Z: 0},
		{X: 0, Y: 20, Z: 0},
		{X: 0, Y: 0, Z: 30},
		{X: 1, Y: 1, Z: 0},
		{X: 2, Y: 2, Z: 0},
		{X: 3, Y: 0, Z: 0},
		{X: 4, Y: 1, Z: 0},
		{X: 5, Y: 2, Z: 0},
		{X: 6, Y: 1, Z: 0},
	}
	if !slices.Equal(topo.Positions, wantPos) {
		t.Fatalf("Positions = %v, want %v", topo.Positions, wantPos)
	}

	// Raw OBJ UVs without V-flipping.
	wantUV := []math3d.Vec2{
		{X: 0.1, Y: 0.9},
		{X: 0.2, Y: 0.8},
		{X: 0.3, Y: 0.7},
	}
	if !slices.Equal(topo.TexCoords, wantUV) {
		t.Fatalf("TexCoords = %v, want %v", topo.TexCoords, wantUV)
	}

	wantNorm := []math3d.Vec3{
		{X: 0, Y: 0, Z: 1},
		{X: 0, Y: 1, Z: 0},
	}
	if !slices.Equal(topo.Normals, wantNorm) {
		t.Fatalf("Normals = %v, want %v", topo.Normals, wantNorm)
	}

	// Two g statements inside one o must stay one object.
	if len(topo.Objects) != 1 {
		t.Fatalf("len(Objects) = %d, want 1", len(topo.Objects))
	}
	obj := topo.Objects[0]
	if obj.Name != "Hull" {
		t.Fatalf("Objects[0].Name = %q, want %q", obj.Name, "Hull")
	}

	if !slices.Equal(topo.MaterialNames, []string{"metal", "trim"}) {
		t.Fatalf("MaterialNames = %v, want [metal trim]", topo.MaterialNames)
	}
	if topo.Materials != nil {
		t.Fatalf("Materials = %v, want nil when loaded without FS", topo.Materials)
	}

	// Four faces in exact file order (no regrouping by usemtl).
	if len(obj.Faces) != 4 {
		t.Fatalf("len(Faces) = %d, want 4", len(obj.Faces))
	}

	type faceWant struct {
		posIdx     []int
		tcIdx      []int
		normIdx    []int
		matName    string
		matIdx     int
		smooth     int
		smoothName string
		groups     []string
	}
	wants := []faceWant{
		{
			posIdx: []int{3, 0, 1, 2}, tcIdx: []int{0, 1, 2, 0}, normIdx: []int{0, 0, 0, 0},
			matName: "metal", matIdx: 0, smooth: 1, smoothName: "1", groups: []string{"front_panel"},
		},
		{
			posIdx: []int{4, 5, 6, 7, 8}, tcIdx: []int{0, 1, 2, 0, 1}, normIdx: []int{1, 1, 1, 1, 1},
			matName: "trim", matIdx: 1, smooth: 2, smoothName: "2", groups: []string{"front_panel"},
		},
		{
			posIdx: []int{0, 2, 4, 1}, tcIdx: []int{0, 1, 2, 0}, normIdx: []int{0, 0, 0, 0},
			matName: "metal", matIdx: 0, smooth: 0, smoothName: "", groups: []string{"back_panel", "side_strip"},
		},
		{
			posIdx: []int{8, 7, 6}, tcIdx: []int{0, 1, 2}, normIdx: []int{1, 1, 1},
			matName: "trim", matIdx: 1, smooth: 0, smoothName: "", groups: []string{"back_panel", "side_strip"},
		},
	}
	for fi, want := range wants {
		got := obj.Faces[fi]
		if len(got.Corners) != len(want.posIdx) {
			t.Fatalf("face %d: len(Corners) = %d, want %d", fi, len(got.Corners), len(want.posIdx))
		}
		for ci, c := range got.Corners {
			if c.Position != want.posIdx[ci] || c.TexCoord != want.tcIdx[ci] || c.Normal != want.normIdx[ci] {
				t.Fatalf("face %d corner %d = %+v, want {%d %d %d}", fi, ci, c, want.posIdx[ci], want.tcIdx[ci], want.normIdx[ci])
			}
		}
		if got.MaterialName != want.matName || got.Material != want.matIdx {
			t.Fatalf("face %d material = (%q, %d), want (%q, %d)", fi, got.MaterialName, got.Material, want.matName, want.matIdx)
		}
		if got.SmoothingGroup != want.smooth || got.SmoothingGroupName != want.smoothName {
			t.Fatalf("face %d smooth = (%d, %q), want (%d, %q)", fi, got.SmoothingGroup, got.SmoothingGroupName, want.smooth, want.smoothName)
		}
		if !slices.Equal(got.Groups, want.groups) {
			t.Fatalf("face %d groups = %v, want %v", fi, got.Groups, want.groups)
		}
	}
}

func TestLoadOBJTopologySmoothingGroups(t *testing.T) {
	src := `v 0 0 0
v 1 0 0
v 0 1 0
f 1 2 3
s 1
f 1 2 3
s on
f 1 2 3
s 2
f 1 2 3
s custom_a
f 1 2 3
s custom_b
f 1 2 3
s off
f 1 2 3
s 0
f 1 2 3
s custom_a
f 1 2 3
`
	topo, err := LoadOBJTopology([]byte(src))
	if err != nil {
		t.Fatalf("LoadOBJTopology: %v", err)
	}
	if len(topo.Objects) != 1 || topo.Objects[0].Name != "" {
		t.Fatalf("Objects = %+v, want single default object", topo.Objects)
	}
	faces := topo.Objects[0].Faces
	if len(faces) != 9 {
		t.Fatalf("len(Faces) = %d, want 9", len(faces))
	}
	wantID := []int{0, 1, 1, 2, 3, 4, 0, 0, 3}
	wantName := []string{"", "1", "1", "2", "custom_a", "custom_b", "", "", "custom_a"}
	for i := range faces {
		if faces[i].SmoothingGroup != wantID[i] || faces[i].SmoothingGroupName != wantName[i] {
			t.Fatalf("face %d smooth = (%d, %q), want (%d, %q)", i, faces[i].SmoothingGroup, faces[i].SmoothingGroupName, wantID[i], wantName[i])
		}
	}
}

func TestLoadOBJTopologyNegativeIndicesOmittedAttrsAndMultipleObjects(t *testing.T) {
	src := "\xEF\xBB\xBF" + `
v 0 0 0
v 1 0 0
v 1 1 0
v 0 1 0
vt 0 0
vt 1 0
vt 1 1
vt 0 1
vn 0 0 1
vn 0 0 -1
# Default object before any o
f -4/-4/-2 -3/-3/-2 -2/-2/-2 -1/-1/-2

o Second
v 2 0 0
v 3 0 0
v 3 1 0
f 5//1 6//1 7//1
f 5/1 6/2 7/3
f -3 -2 \
  -1 # inline comment
`
	topo, err := LoadOBJTopology([]byte(src))
	if err != nil {
		t.Fatalf("LoadOBJTopology: %v", err)
	}
	if len(topo.Objects) != 2 {
		t.Fatalf("len(Objects) = %d, want 2", len(topo.Objects))
	}
	if topo.Objects[0].Name != "" || topo.Objects[1].Name != "Second" {
		t.Fatalf("object names = (%q, %q), want (\"\", \"Second\")", topo.Objects[0].Name, topo.Objects[1].Name)
	}

	// First face: negative relative indices resolved against the 4 v, 4 vt, 2 vn defined so far.
	wantF0 := []OBJCorner{
		{Position: 0, TexCoord: 0, Normal: 0},
		{Position: 1, TexCoord: 1, Normal: 0},
		{Position: 2, TexCoord: 2, Normal: 0},
		{Position: 3, TexCoord: 3, Normal: 0},
	}
	if !slices.Equal(topo.Objects[0].Faces[0].Corners, wantF0) {
		t.Fatalf("obj0 face0 = %+v, want %+v", topo.Objects[0].Faces[0].Corners, wantF0)
	}
	if topo.Objects[0].Faces[0].Material != -1 {
		t.Fatalf("obj0 face0 material = %d, want -1", topo.Objects[0].Faces[0].Material)
	}

	// Second object faces: mixed v//vn, v/vt, and v-only with negative indices and line continuation.
	obj1Faces := topo.Objects[1].Faces
	if len(obj1Faces) != 3 {
		t.Fatalf("len(obj1.Faces) = %d, want 3", len(obj1Faces))
	}
	wantF1 := []OBJCorner{
		{Position: 4, TexCoord: -1, Normal: 0},
		{Position: 5, TexCoord: -1, Normal: 0},
		{Position: 6, TexCoord: -1, Normal: 0},
	}
	wantF2 := []OBJCorner{
		{Position: 4, TexCoord: 0, Normal: -1},
		{Position: 5, TexCoord: 1, Normal: -1},
		{Position: 6, TexCoord: 2, Normal: -1},
	}
	wantF3 := []OBJCorner{
		{Position: 4, TexCoord: -1, Normal: -1},
		{Position: 5, TexCoord: -1, Normal: -1},
		{Position: 6, TexCoord: -1, Normal: -1},
	}
	if !slices.Equal(obj1Faces[0].Corners, wantF1) {
		t.Fatalf("obj1 face0 = %+v, want %+v", obj1Faces[0].Corners, wantF1)
	}
	if !slices.Equal(obj1Faces[1].Corners, wantF2) {
		t.Fatalf("obj1 face1 = %+v, want %+v", obj1Faces[1].Corners, wantF2)
	}
	if !slices.Equal(obj1Faces[2].Corners, wantF3) {
		t.Fatalf("obj1 face2 = %+v, want %+v", obj1Faces[2].Corners, wantF3)
	}
}

func TestLoadOBJTopologyVertexColors(t *testing.T) {
	src := `v 0 0 0
v 1 0 0 0.25 0.5 0.75
v 0 1 0 1 0 0 0.5
v 0 0 1
f 1 2 3
`
	topo, err := LoadOBJTopology([]byte(src))
	if err != nil {
		t.Fatalf("LoadOBJTopology: %v", err)
	}
	wantColors := []math3d.Vec4{
		{X: 1, Y: 1, Z: 1, W: 1},
		{X: 0.25, Y: 0.5, Z: 0.75, W: 1},
		{X: 1, Y: 0, Z: 0, W: 0.5},
		{X: 1, Y: 1, Z: 1, W: 1},
	}
	if !slices.Equal(topo.Colors, wantColors) {
		t.Fatalf("Colors = %v, want %v", topo.Colors, wantColors)
	}
}

func TestLoadOBJTopologyFSMTLResolution(t *testing.T) {
	fsys := fstest.MapFS{
		"assets/crate.obj": {Data: []byte(`mtllib crate.mtl
o Crate
v 0 0 0
v 1 0 0
v 1 1 0
v 0 1 0
usemtl wood
f 1 2 3 4
usemtl undefined_mat
f 4 3 2 1
usemtl
f 1 2 3
`)},
		"assets/crate.mtl": {Data: []byte(`newmtl wood
Kd 0.8 0.4 0.2
d 0.75
Ke 0.1 0.2 0.3
Pr 0.6
Pm 0.2
map_Kd tex/wood.png
map_Bump -bm 0.5 tex/wood_n.png
`)},
	}
	topo, err := LoadOBJTopologyFS(fsys, "assets/crate.obj")
	if err != nil {
		t.Fatalf("LoadOBJTopologyFS: %v", err)
	}
	if !slices.Equal(topo.MTLLibs, []string{"crate.mtl"}) {
		t.Fatalf("MTLLibs = %v, want [crate.mtl]", topo.MTLLibs)
	}
	if !slices.Equal(topo.MaterialNames, []string{"wood", "undefined_mat"}) {
		t.Fatalf("MaterialNames = %v, want [wood undefined_mat]", topo.MaterialNames)
	}
	if len(topo.Materials) != 2 {
		t.Fatalf("len(Materials) = %d, want 2", len(topo.Materials))
	}
	wood := topo.Materials[0]
	if !wood.Defined || wood.Name != "wood" {
		t.Fatalf("wood = %+v", wood)
	}
	if wood.BaseColor != (math3d.Vec4{X: 0.8, Y: 0.4, Z: 0.2, W: 0.75}) {
		t.Fatalf("wood.BaseColor = %+v", wood.BaseColor)
	}
	if wood.Emissive != (math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.3}) {
		t.Fatalf("wood.Emissive = %+v", wood.Emissive)
	}
	if wood.Roughness != 0.6 || wood.Metallic != 0.2 || wood.BumpScale != 0.5 {
		t.Fatalf("wood PBR = roughness %v metallic %v bumpScale %v", wood.Roughness, wood.Metallic, wood.BumpScale)
	}
	if wood.DiffuseMap != "assets/tex/wood.png" || wood.NormalMap != "assets/tex/wood_n.png" {
		t.Fatalf("wood maps = (%q, %q)", wood.DiffuseMap, wood.NormalMap)
	}
	undef := topo.Materials[1]
	if undef.Defined || undef.Name != "undefined_mat" {
		t.Fatalf("undef = %+v, want Defined=false", undef)
	}
	faces := topo.Objects[0].Faces
	if faces[0].Material != 0 || faces[1].Material != 1 || faces[2].Material != -1 || faces[2].MaterialName != "" {
		t.Fatalf("face materials = (%d, %d, %d/%q)", faces[0].Material, faces[1].Material, faces[2].Material, faces[2].MaterialName)
	}
}

func TestLoadOBJTopologyErrors(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"zero position index", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 0 2 3\n", "index 0"},
		{"positive out of range position", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 4\n", "out of range"},
		{"negative out of range position", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf -4 2 3\n", "out of range"},
		{"out of range texcoord", "v 0 0 0\nv 1 0 0\nv 0 1 0\nvt 0 0\nf 1/2 2/1 3/1\n", "texcoord index 2 out of range"},
		{"out of range normal", "v 0 0 0\nv 1 0 0\nv 0 1 0\nvn 0 0 1\nf 1//1 2//-2 3//1\n", "normal index -2 out of range"},
		{"face too few vertices", "v 0 0 0\nv 1 0 0\nf 1 2\n", "at least 3 vertices"},
		{"invalid corner slashes", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1/1/1/1 2 3\n", "invalid face vertex"},
		{"missing position index", "v 0 0 0\nv 1 0 0\nv 0 1 0\nf /1/1 2 3\n", "missing position index"},
		{"non-numeric vertex", "v 0 nan 0\n", "not a finite number"},
		{"wrong v count", "v 1 2\n", "expects 3, 4, 6, or 7"},
		{"wrong vn count", "vn 1 2\n", "expects 3 numbers"},
		{"negative smoothing group", "s -1\n", "must be non-negative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadOBJTopology([]byte(tc.src))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	if _, err := LoadOBJTopologyFS(nil, "a.obj"); err == nil {
		t.Fatal("expected error for nil fs.FS")
	}
	missingMTLFsys := fstest.MapFS{
		"a.obj": {Data: []byte("mtllib missing.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")},
	}
	if _, err := LoadOBJTopologyFS(missingMTLFsys, "a.obj"); err == nil || !strings.Contains(err.Error(), "missing.mtl") {
		t.Fatalf("expected missing.mtl error, got %v", err)
	}
}

func TestLoadModelFSUnchangedWithOBJTopology(t *testing.T) {
	// Verify LoadModelFS keeps its glTF contract (triangulated quads/pentagons,
	// regrouped by material, V-flipped UVs) while LoadOBJTopologyFS preserves
	// source topology on the exact same file.
	fsys := fstest.MapFS{
		"mesh.obj": {Data: []byte(`mtllib mesh.mtl
o Body
v 0 0 0
v 1 0 0
v 1 1 0
v 0 1 0
v 0.5 1.5 0
vt 0 0
vt 1 0
vt 1 1
vt 0 1
vt 0.5 1
usemtl a
s 1
f 1/1 2/2 3/3 4/4
usemtl b
f 1/1 2/2 3/3 5/5 4/4
usemtl a
f 1/1 2/2 3/3
`)},
		"mesh.mtl": {Data: []byte("newmtl a\nKd 1 0 0\nnewmtl b\nKd 0 0 1\n")},
	}

	doc, err := LoadModelFS(fsys, "mesh.obj")
	if err != nil {
		t.Fatalf("LoadModelFS: %v", err)
	}
	if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives) != 2 {
		t.Fatalf("LoadModelFS meshes = %+v, want 1 mesh with 2 material primitives", doc.Meshes)
	}
	// Material a: 1 quad (2 tris = 6 indices) + 1 tri (3 indices) = 9 indices.
	if got := len(doc.Meshes[0].Primitives[0].Indices); got != 9 {
		t.Fatalf("LoadModelFS prim[0] indices = %d, want 9", got)
	}
	// Material b: 1 pentagon (3 tris = 9 indices).
	if got := len(doc.Meshes[0].Primitives[1].Indices); got != 9 {
		t.Fatalf("LoadModelFS prim[1] indices = %d, want 9", got)
	}

	topo, err := LoadOBJTopologyFS(fsys, "mesh.obj")
	if err != nil {
		t.Fatalf("LoadOBJTopologyFS: %v", err)
	}
	if len(topo.Objects) != 1 || len(topo.Objects[0].Faces) != 3 {
		t.Fatalf("LoadOBJTopologyFS objects = %+v, want 1 object with 3 faces", topo.Objects)
	}
	if len(topo.Objects[0].Faces[0].Corners) != 4 || len(topo.Objects[0].Faces[1].Corners) != 5 || len(topo.Objects[0].Faces[2].Corners) != 3 {
		t.Fatalf("face sizes = (%d, %d, %d), want (4, 5, 3)",
			len(topo.Objects[0].Faces[0].Corners),
			len(topo.Objects[0].Faces[1].Corners),
			len(topo.Objects[0].Faces[2].Corners))
	}
}

func TestLoadOBJTopologyCommentTrailingBackslashAndCRLF(t *testing.T) {
	// Comments ending with '\' (such as Windows paths) must not swallow the
	// next statement, and CRLF line endings must parse cleanly.
	src := strings.Join([]string{
		`# Exported from C:\Users\artist\`,
		`mtllib props.mtl`,
		`  # Another comment ending in \`,
		`o Crate`,
		`v 0 0 0 1 # homogeneous w with trailing \`,
		`v 1 0 0 2`,
		`v 0 1 0`,
		`vt 0.25`,
		`vt 0.5 0.75 0.125`,
		`f 1/1 2/2 3/1 # inline comment \`,
		`f 3/1 2/2 1/1`,
	}, "\r\n") + "\r\n"

	topo, err := LoadOBJTopology([]byte(src))
	if err != nil {
		t.Fatalf("LoadOBJTopology: %v", err)
	}
	if !slices.Equal(topo.MTLLibs, []string{"props.mtl"}) {
		t.Fatalf("MTLLibs = %v, want [props.mtl]", topo.MTLLibs)
	}
	if len(topo.Objects) != 1 || topo.Objects[0].Name != "Crate" {
		t.Fatalf("Objects = %+v, want single object Crate", topo.Objects)
	}
	wantPos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
	if !slices.Equal(topo.Positions, wantPos) {
		t.Fatalf("Positions = %v, want %v", topo.Positions, wantPos)
	}
	if topo.Colors != nil {
		t.Fatalf("Colors = %v, want nil for 4-float homogeneous v", topo.Colors)
	}
	wantUV := []math3d.Vec2{{X: 0.25, Y: 0}, {X: 0.5, Y: 0.75}}
	if !slices.Equal(topo.TexCoords, wantUV) {
		t.Fatalf("TexCoords = %v, want %v", topo.TexCoords, wantUV)
	}
	if len(topo.Objects[0].Faces) != 2 {
		t.Fatalf("len(Faces) = %d, want 2", len(topo.Objects[0].Faces))
	}
}

func TestLoadOBJTopologyNamedSmoothingOrderingAndMaxInt(t *testing.T) {
	// Named smoothing group before numeric s 2, plus s <math.MaxInt> must not
	// overflow or collide when allocating IDs for named groups.
	src := fmt.Sprintf(`v 0 0 0
v 1 0 0
v 0 1 0
s early_named
f 1 2 3
s 2
f 1 2 3
s %d
f 1 2 3
s late_named
f 1 2 3
`, math.MaxInt)

	topo, err := LoadOBJTopology([]byte(src))
	if err != nil {
		t.Fatalf("LoadOBJTopology: %v", err)
	}
	faces := topo.Objects[0].Faces
	if len(faces) != 4 {
		t.Fatalf("len(Faces) = %d, want 4", len(faces))
	}
	// Numeric IDs 2 and math.MaxInt are reserved, so early_named gets 1 and late_named gets 3.
	wantID := []int{1, 2, math.MaxInt, 3}
	wantName := []string{"early_named", "2", fmt.Sprintf("%d", math.MaxInt), "late_named"}
	for i := range faces {
		if faces[i].SmoothingGroup != wantID[i] || faces[i].SmoothingGroupName != wantName[i] {
			t.Fatalf("face %d smooth = (%d, %q), want (%d, %q)",
				i, faces[i].SmoothingGroup, faces[i].SmoothingGroupName, wantID[i], wantName[i])
		}
		if faces[i].SmoothingGroup <= 0 {
			t.Fatalf("face %d SmoothingGroup = %d, must be positive", i, faces[i].SmoothingGroup)
		}
	}
}
