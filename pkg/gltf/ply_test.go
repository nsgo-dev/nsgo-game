package gltf

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func buildBinaryPLYMesh(order binary.ByteOrder) []byte {
	var buf bytes.Buffer
	fmtName := "binary_little_endian"
	if order == binary.BigEndian {
		fmtName = "binary_big_endian"
	}
	buf.WriteString("ply\n")
	buf.WriteString("format " + fmtName + " 1.0\n")
	buf.WriteString("comment test binary mesh with unknown element and polygon\n")
	buf.WriteString("element camera 1\n")
	buf.WriteString("property double fov\n")
	buf.WriteString("property list uchar short tags\n")
	buf.WriteString("element vertex 4\n")
	buf.WriteString("property double x\n")
	buf.WriteString("property double y\n")
	buf.WriteString("property double z\n")
	buf.WriteString("property float nx\n")
	buf.WriteString("property float ny\n")
	buf.WriteString("property float nz\n")
	buf.WriteString("property ushort red\n")
	buf.WriteString("property ushort green\n")
	buf.WriteString("property ushort blue\n")
	buf.WriteString("property ushort alpha\n")
	buf.WriteString("property float texture_u\n")
	buf.WriteString("property float texture_v\n")
	buf.WriteString("property int16 intensity\n")
	buf.WriteString("property list uchar uint8 vtags\n")
	buf.WriteString("element face 1\n")
	buf.WriteString("property uint8 flags\n")
	buf.WriteString("property list uchar int32 vertex_index\n")
	buf.WriteString("end_header\n")

	// Unknown element: camera (1 record)
	_ = binary.Write(&buf, order, float64(60.0))
	buf.WriteByte(2)
	_ = binary.Write(&buf, order, int16(7))
	_ = binary.Write(&buf, order, int16(-3))

	// 4 vertices forming a unit quad in XY plane.
	verts := [4]struct {
		x, y, z float64
		r, g, b uint16
		a       uint16
		u, v    float32
		inten   int16
	}{
		{0, 0, 0, 65535, 0, 0, 65535, 0, 0, 10},
		{1, 0, 0, 0, 65535, 0, 32768, 1, 0, 20},
		{1, 1, 0, 0, 0, 65535, 65535, 1, 1, 30},
		{0, 1, 0, 65535, 65535, 0, 0, 0, 1, -5},
	}
	for _, v := range verts {
		_ = binary.Write(&buf, order, v.x)
		_ = binary.Write(&buf, order, v.y)
		_ = binary.Write(&buf, order, v.z)
		_ = binary.Write(&buf, order, float32(0))
		_ = binary.Write(&buf, order, float32(0))
		_ = binary.Write(&buf, order, float32(1))
		_ = binary.Write(&buf, order, v.r)
		_ = binary.Write(&buf, order, v.g)
		_ = binary.Write(&buf, order, v.b)
		_ = binary.Write(&buf, order, v.a)
		_ = binary.Write(&buf, order, v.u)
		_ = binary.Write(&buf, order, v.v)
		_ = binary.Write(&buf, order, v.inten)
		buf.WriteByte(1)
		buf.WriteByte(99)
	}

	// 1 quad face -> fan triangulated into 2 triangles: (0,1,2) and (0,2,3).
	buf.WriteByte(42) // flags
	buf.WriteByte(4)
	for _, idx := range []int32{0, 1, 2, 3} {
		_ = binary.Write(&buf, order, idx)
	}
	return buf.Bytes()
}

func TestLoadPLYBinaryLEAndBEQuadAndAttributes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		order binary.ByteOrder
	}{
		{"little_endian", binary.LittleEndian},
		{"big_endian", binary.BigEndian},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := buildBinaryPLYMesh(tc.order)
			doc, err := LoadPLY(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives) != 1 {
				t.Fatalf("meshes = %+v", doc.Meshes)
			}
			prim := doc.Meshes[0].Primitives[0]
			if prim.Mode != ModeTriangles {
				t.Fatalf("mode = %v, want ModeTriangles", prim.Mode)
			}
			if len(prim.Positions) != 4 || len(prim.Normals) != 4 || len(prim.Colors0) != 4 || len(prim.TexCoords0) != 4 {
				t.Fatalf("vertex attribute counts = pos:%d nrm:%d col:%d uv:%d", len(prim.Positions), len(prim.Normals), len(prim.Colors0), len(prim.TexCoords0))
			}
			wantIdx := []uint32{0, 1, 2, 0, 2, 3}
			if len(prim.Indices) != len(wantIdx) {
				t.Fatalf("indices = %v, want %v", prim.Indices, wantIdx)
			}
			for i, w := range wantIdx {
				if prim.Indices[i] != w {
					t.Fatalf("indices[%d] = %d, want %d", i, prim.Indices[i], w)
				}
			}
			// Check ushort color normalization.
			if got := prim.Colors0[1]; !(math.Abs(float64(got.Y-1)) <= 1e-6) || !(math.Abs(float64(got.W-32768.0/65535.0)) <= 1e-5) {
				t.Fatalf("color[1] = %+v", got)
			}
			if got := prim.TexCoords0[2]; got != (math3d.Vec2{X: 1, Y: 1}) {
				t.Fatalf("uv[2] = %+v, want (1, 1)", got)
			}
			ca, ok := prim.Custom["_intensity"]
			if !ok {
				t.Fatalf("missing custom attribute _intensity: %+v", prim.Custom)
			}
			wantInten := []float32{10, 20, 30, -5}
			if ca.Components != 1 || len(ca.Data) != 4 {
				t.Fatalf("_intensity = %+v", ca)
			}
			for i, w := range wantInten {
				if ca.Data[i] != w {
					t.Fatalf("_intensity[%d] = %v, want %v", i, ca.Data[i], w)
				}
			}
		})
	}
}

func TestLoadPLYASCIIPointCloudAndPolygonViaLoadModelFS(t *testing.T) {
	// Point cloud with r/g/b uchar colors, u/v UVs, custom scalar attributes, and 0 faces.
	pcPLY := strings.Join([]string{
		"ply",
		"format ascii 1.0",
		"element vertex 3",
		"property float x",
		"property float y",
		"property float z",
		"property uchar r",
		"property uchar g",
		"property uchar b",
		"property float u",
		"property float v",
		"property char label",
		"property uint32 scan_id",
		"element face 0",
		"property list uchar int vertex_indices",
		"end_header",
		"0 0 0 255 0 0 0 0 -1 100",
		"1 2 3 0 255 0 0.5 0.5 2 200",
		"-1 0 4 0 0 255 1 1 5 300",
		"",
	}, "\n")

	doc, err := LoadModelFS(fstest.MapFS{"scans/cloud.PLY": {Data: []byte(pcPLY)}}, "scans/cloud.PLY")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Nodes[0].Name != "cloud" {
		t.Fatalf("node name = %q, want cloud", doc.Nodes[0].Name)
	}
	prim := doc.Meshes[0].Primitives[0]
	if prim.Mode != ModePoints {
		t.Fatalf("mode = %v, want ModePoints", prim.Mode)
	}
	if len(prim.Indices) != 0 {
		t.Fatalf("point cloud should have no indices, got %v", prim.Indices)
	}
	if prim.Normals != nil {
		t.Fatalf("point cloud without nx/ny/nz should have nil normals, got %v", prim.Normals)
	}
	if len(prim.Colors0) != 3 || prim.Colors0[0] != (math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}) {
		t.Fatalf("colors = %+v", prim.Colors0)
	}
	if got := prim.Custom["_label"].Data; len(got) != 3 || got[0] != -1 || got[2] != 5 {
		t.Fatalf("_label = %+v", got)
	}
	if got := prim.Custom["_scan_id"].Data; len(got) != 3 || got[1] != 200 {
		t.Fatalf("_scan_id = %+v", got)
	}

	// Pentagon (5-gon) -> 3 fan triangles, plus an unknown element between vertex and face.
	polyPLY := strings.Join([]string{
		"ply",
		"format ascii 1.0",
		"element vertex 5",
		"property float x",
		"property float y",
		"property float z",
		"element edge 2",
		"property int vertex1",
		"property int vertex2",
		"element face 1",
		"property list uchar int vertex_indices",
		"end_header",
		"0 0 0",
		"1 0 0",
		"2 1 0",
		"1 2 0",
		"0 1 0",
		"0 1",
		"1 2",
		"5 0 1 2 3 4",
		"",
	}, "\n")
	polyDoc, err := LoadPLYBytes([]byte(polyPLY))
	if err != nil {
		t.Fatal(err)
	}
	pPrim := polyDoc.Meshes[0].Primitives[0]
	want := []uint32{0, 1, 2, 0, 2, 3, 0, 3, 4}
	if len(pPrim.Indices) != len(want) {
		t.Fatalf("pentagon indices = %v, want %v", pPrim.Indices, want)
	}
	for i, w := range want {
		if pPrim.Indices[i] != w {
			t.Fatalf("pentagon indices[%d] = %d, want %d", i, pPrim.Indices[i], w)
		}
	}
}

func TestLoadPLYErrorsAndGuards(t *testing.T) {
	if _, err := LoadPLY(nil); err == nil {
		t.Fatal("LoadPLY(nil) succeeded")
	}
	if _, err := LoadPLYFS(nil, "a.ply"); err == nil {
		t.Fatal("LoadPLYFS(nil) succeeded")
	}

	validBin := buildBinaryPLYMesh(binary.LittleEndian)

	// Binary PLY with NaN position.
	var nanBin bytes.Buffer
	nanBin.WriteString("ply\nformat binary_little_endian 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nend_header\n")
	_ = binary.Write(&nanBin, binary.LittleEndian, float32(math.NaN()))
	_ = binary.Write(&nanBin, binary.LittleEndian, float32(0))
	_ = binary.Write(&nanBin, binary.LittleEndian, float32(0))

	// Binary PLY with double overflowing float32.
	var ovfBin bytes.Buffer
	ovfBin.WriteString("ply\nformat binary_little_endian 1.0\nelement vertex 1\nproperty double x\nproperty double y\nproperty double z\nend_header\n")
	_ = binary.Write(&ovfBin, binary.LittleEndian, float64(1e300))
	_ = binary.Write(&ovfBin, binary.LittleEndian, float64(0))
	_ = binary.Write(&ovfBin, binary.LittleEndian, float64(0))

	// Binary PLY with negative list count (int8 = -1).
	var negList bytes.Buffer
	negList.WriteString("ply\nformat binary_little_endian 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list char int vertex_indices\nend_header\n")
	for range 9 {
		_ = binary.Write(&negList, binary.LittleEndian, float32(0))
	}
	negList.WriteByte(0xff) // int8(-1)

	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"empty", nil, "empty input"},
		{"bad magic", []byte("notply\n"), "missing \"ply\""},
		{"missing end_header", []byte("ply\nformat ascii 1.0\n"), "missing end_header"},
		{"bad format", []byte("ply\nformat binary_mixed 1.0\nend_header\n"), "unsupported PLY format"},
		{"bad version", []byte("ply\nformat ascii 2.0\nend_header\n"), "unsupported PLY version"},
		{"missing format", []byte("ply\nelement vertex 1\nend_header\n"), "missing format"},
		{"no vertices", []byte("ply\nformat ascii 1.0\nelement vertex 0\nproperty float x\nproperty float y\nproperty float z\nend_header\n"), "no vertices"},
		{"missing z", []byte("ply\nformat ascii 1.0\nelement vertex 1\nproperty float x\nproperty float y\nend_header\n0 0\n"), "x, y, and z"},
		{"float list count type", []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list float int vertex_indices\nend_header\n"), "integer type"},
		{"oversized vertex count", []byte("ply\nformat ascii 1.0\nelement vertex 999999999\nproperty float x\nproperty float y\nproperty float z\nend_header\n"), "exceeds limit"},
		{"truncated ascii precheck", []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nend_header\n0 0 0\n1 0 0\n"), "truncated ASCII"},
		{"truncated ascii eof", []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nend_header\n0.12345 0.12345 0.12345\n1.12345 0.12345 0.12345\n"), "unexpected EOF"},
		{"ascii nan", []byte("ply\nformat ascii 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nend_header\nNaN 0 0\n"), "non-finite"},
		{"ascii inf", []byte("ply\nformat ascii 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nend_header\n+Inf 0 0\n"), "non-finite"},
		{"ascii face oob", []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 9\n"), "out of range"},
		{"ascii face < 3 verts", []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n2 0 1\n"), "at least 3"},
		{"ascii negative list count", []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list int int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n-1\n"), "invalid list count"},
		{"truncated binary mid-face", validBin[:len(validBin)-5], "unexpected EOF"},
		{"truncated binary precheck", validBin[:len(validBin)-100], "truncated binary"},
		{"binary nan", nanBin.Bytes(), "non-finite"},
		{"binary double overflow", ovfBin.Bytes(), "overflows float32"},
		{"binary negative list count", negList.Bytes(), "invalid vertex count"},
		{"duplicate scalar property", []byte("ply\nformat ascii 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nproperty float x\nend_header\n0 0 0 0\n"), "duplicate property"},
		{"duplicate list property", []byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nproperty list uchar int vertex_indices\nend_header\n"), "duplicate property"},
		{"custom attr underscore collision", []byte("ply\nformat ascii 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nproperty float foo\nproperty float _foo\nend_header\n0 0 0 1 2\n"), "duplicate custom vertex attribute"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadPLYBytes(tc.data)
			if err == nil {
				t.Fatalf("LoadPLYBytes(%s) succeeded, want error containing %q", tc.name, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestLoadPLYEdgeCasesCRLFOrderObjInfoSignedColorsAndBudget(t *testing.T) {
	// 1. CRLF (\r\n) header immediately followed by binary payload, with obj_info and face declared before vertex.
	var crlfBuf bytes.Buffer
	crlfBuf.WriteString("ply\r\n")
	crlfBuf.WriteString("format binary_little_endian 1.0\r\n")
	crlfBuf.WriteString("obj_info unit meters\r\n")
	crlfBuf.WriteString("element face 1\r\n")
	crlfBuf.WriteString("property list uchar int vertex_indices\r\n")
	crlfBuf.WriteString("element vertex 3\r\n")
	crlfBuf.WriteString("property float x\r\n")
	crlfBuf.WriteString("property float y\r\n")
	crlfBuf.WriteString("property float z\r\n")
	crlfBuf.WriteString("property int8 red\r\n")
	crlfBuf.WriteString("property int16 green\r\n")
	crlfBuf.WriteString("property int32 blue\r\n")
	crlfBuf.WriteString("end_header\r\n")
	// Face record comes first!
	crlfBuf.WriteByte(3)
	_ = binary.Write(&crlfBuf, binary.LittleEndian, int32(0))
	_ = binary.Write(&crlfBuf, binary.LittleEndian, int32(1))
	_ = binary.Write(&crlfBuf, binary.LittleEndian, int32(2))
	// 3 vertices with signed integer colors (int8=127 -> 1.0, int16=32767 -> 1.0, int32=-100 -> clamped to 0.0).
	pts := [3][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}
	for _, p := range pts {
		_ = binary.Write(&crlfBuf, binary.LittleEndian, p[0])
		_ = binary.Write(&crlfBuf, binary.LittleEndian, p[1])
		_ = binary.Write(&crlfBuf, binary.LittleEndian, p[2])
		_ = binary.Write(&crlfBuf, binary.LittleEndian, int8(127))
		_ = binary.Write(&crlfBuf, binary.LittleEndian, int16(32767))
		_ = binary.Write(&crlfBuf, binary.LittleEndian, int32(-100))
	}

	doc, err := LoadPLYBytes(crlfBuf.Bytes())
	if err != nil {
		t.Fatalf("CRLF face-before-vertex PLY failed: %v", err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if prim.Mode != ModeTriangles || len(prim.Positions) != 3 || len(prim.Indices) != 3 {
		t.Fatalf("prim = mode:%v pos:%d idx:%d", prim.Mode, len(prim.Positions), len(prim.Indices))
	}
	if prim.Positions[1] != (math3d.Vec3{X: 1, Y: 0, Z: 0}) {
		t.Fatalf("pos[1] = %+v, want (1,0,0)", prim.Positions[1])
	}
	if c := prim.Colors0[0]; !(math.Abs(float64(c.X-1)) <= 1e-6) || !(math.Abs(float64(c.Y-1)) <= 1e-6) || c.Z != 0 || c.W != 1 {
		t.Fatalf("signed color normalization = %+v, want (1, 1, 0, 1)", c)
	}

	// 2. Cumulative triangle-index budget DoS guard:
	// Many large fan polygons with 3 vertices stay tiny on disk (~8 MB) if using uint8 indices,
	// but expand to > maxPLYDecodedBytes (64 MiB) of uint32 triangle indices and must be rejected early.
	const polyVerts = 60000
	const faceCount = 100 // 100 * 59998 * 12 bytes ~= 71.9 MiB > 64 MiB
	var dosBuf bytes.Buffer
	dosBuf.WriteString("ply\nformat binary_little_endian 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 100\nproperty list uint16 uint8 vertex_indices\nend_header\n")
	for range 9 {
		_ = binary.Write(&dosBuf, binary.LittleEndian, float32(0))
	}
	faceRecord := make([]byte, 2+polyVerts)
	binary.LittleEndian.PutUint16(faceRecord[0:2], uint16(polyVerts))
	for i := range polyVerts {
		faceRecord[2+i] = byte(i % 3)
	}
	for range faceCount {
		dosBuf.Write(faceRecord)
	}
	if _, err := LoadPLYBytes(dosBuf.Bytes()); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("fan-index DoS PLY err = %v, want decoded budget limit error", err)
	}
}

func FuzzLoadPLY(f *testing.F) {
	f.Add([]byte("ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 2\n"))
	f.Add([]byte("ply\nformat ascii 1.0\nelement vertex 2\nproperty float x\nproperty float y\nproperty float z\nproperty uchar red\nproperty uchar green\nproperty uchar blue\nend_header\n0 0 0 255 128 0\n1 2 3 0 255 128\n"))
	f.Add(buildBinaryPLYMesh(binary.LittleEndian))
	f.Add(buildBinaryPLYMesh(binary.BigEndian))
	f.Add([]byte("ply\nformat binary_little_endian 1.0\nelement vertex 99999999\nproperty float x\nproperty float y\nproperty float z\nend_header\n"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := LoadPLYBytes(data)
		if err != nil || doc == nil {
			return
		}
		_ = doc.ComputeWorldMatrices()
		if len(doc.Meshes) > 0 && len(doc.Meshes[0].Primitives) > 0 && len(doc.Meshes[0].Primitives[0].Positions) <= 1024 {
			_, _ = ExportPLY(doc, PLYExportOptions{Format: PLYBinaryLittleEndian})
		}
	})
}
