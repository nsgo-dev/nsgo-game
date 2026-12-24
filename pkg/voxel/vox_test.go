package voxel_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
	"github.com/nsgo-dev/nsgo/core"
)

// voxBuilder programmatically constructs binary MagicaVoxel .vox fixtures for tests.
type voxBuilder struct {
	version int32
	chunks  bytes.Buffer
}

func newVoxBuilder(version int32) *voxBuilder {
	return &voxBuilder{version: version}
}

func (b *voxBuilder) writeChunk(id string, content, children []byte) {
	b.chunks.WriteString(id)
	_ = binary.Write(&b.chunks, binary.LittleEndian, int32(len(content)))
	_ = binary.Write(&b.chunks, binary.LittleEndian, int32(len(children)))
	b.chunks.Write(content)
	b.chunks.Write(children)
}

func (b *voxBuilder) writeRawChunkHeader(id string, contentSize, childrenSize int32, payload []byte) {
	b.chunks.WriteString(id)
	_ = binary.Write(&b.chunks, binary.LittleEndian, contentSize)
	_ = binary.Write(&b.chunks, binary.LittleEndian, childrenSize)
	b.chunks.Write(payload)
}

func (b *voxBuilder) addPack(numModels int32) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, numModels)
	b.writeChunk("PACK", buf.Bytes(), nil)
}

func (b *voxBuilder) addSize(sx, sy, sz int32) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, sx)
	_ = binary.Write(&buf, binary.LittleEndian, sy)
	_ = binary.Write(&buf, binary.LittleEndian, sz)
	b.writeChunk("SIZE", buf.Bytes(), nil)
}

func (b *voxBuilder) addXYZI(voxels [][4]uint8) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, int32(len(voxels)))
	for _, v := range voxels {
		buf.Write(v[:])
	}
	b.writeChunk("XYZI", buf.Bytes(), nil)
}

func (b *voxBuilder) addRGBA(entries [256][4]uint8) {
	var buf bytes.Buffer
	for _, c := range entries {
		buf.Write(c[:])
	}
	b.writeChunk("RGBA", buf.Bytes(), nil)
}

func appendVoxString(buf *bytes.Buffer, s string) {
	_ = binary.Write(buf, binary.LittleEndian, int32(len(s)))
	buf.WriteString(s)
}

func appendVoxDict(buf *bytes.Buffer, kv [][2]string) {
	_ = binary.Write(buf, binary.LittleEndian, int32(len(kv)))
	for _, pair := range kv {
		appendVoxString(buf, pair[0])
		appendVoxString(buf, pair[1])
	}
}

func (b *voxBuilder) addMATL(id int32, kv [][2]string) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, id)
	appendVoxDict(&buf, kv)
	b.writeChunk("MATL", buf.Bytes(), nil)
}

func (b *voxBuilder) addTRN(nodeID int32, attrs [][2]string, childID, layerID int32, frames [][][2]string) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, nodeID)
	appendVoxDict(&buf, attrs)
	_ = binary.Write(&buf, binary.LittleEndian, childID)
	_ = binary.Write(&buf, binary.LittleEndian, int32(-1))
	_ = binary.Write(&buf, binary.LittleEndian, layerID)
	_ = binary.Write(&buf, binary.LittleEndian, int32(len(frames)))
	for _, f := range frames {
		appendVoxDict(&buf, f)
	}
	b.writeChunk("nTRN", buf.Bytes(), nil)
}

func (b *voxBuilder) addGRP(nodeID int32, attrs [][2]string, children []int32) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, nodeID)
	appendVoxDict(&buf, attrs)
	_ = binary.Write(&buf, binary.LittleEndian, int32(len(children)))
	for _, c := range children {
		_ = binary.Write(&buf, binary.LittleEndian, c)
	}
	b.writeChunk("nGRP", buf.Bytes(), nil)
}

func (b *voxBuilder) addSHP(nodeID int32, attrs [][2]string, models []struct {
	ID    int32
	Attrs [][2]string
}) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, nodeID)
	appendVoxDict(&buf, attrs)
	_ = binary.Write(&buf, binary.LittleEndian, int32(len(models)))
	for _, m := range models {
		_ = binary.Write(&buf, binary.LittleEndian, m.ID)
		appendVoxDict(&buf, m.Attrs)
	}
	b.writeChunk("nSHP", buf.Bytes(), nil)
}

func (b *voxBuilder) addLAYR(layerID int32, attrs [][2]string) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, layerID)
	appendVoxDict(&buf, attrs)
	_ = binary.Write(&buf, binary.LittleEndian, int32(-1))
	b.writeChunk("LAYR", buf.Bytes(), nil)
}

func (b *voxBuilder) build() []byte {
	var out bytes.Buffer
	out.WriteString("VOX ")
	_ = binary.Write(&out, binary.LittleEndian, b.version)
	out.WriteString("MAIN")
	_ = binary.Write(&out, binary.LittleEndian, int32(0))
	_ = binary.Write(&out, binary.LittleEndian, int32(b.chunks.Len()))
	out.Write(b.chunks.Bytes())
	return out.Bytes()
}

func TestParseVoxSingleModelDefaultPalette(t *testing.T) {
	for _, ver := range []int32{150, 200} {
		t.Run(fmt.Sprintf("v%d", ver), func(t *testing.T) {
			b := newVoxBuilder(ver)
			b.addPack(1)
			b.addSize(3, 4, 2)
			b.addXYZI([][4]uint8{
				{0, 0, 0, 1},   // white in default palette
				{2, 3, 1, 36},  // pure red (0xff0000ff -> R=255, G=0, B=0, A=255)
				{1, 1, 0, 0},   // colorIndex 0 (air) must be skipped cleanly
				{1, 2, 1, 255}, // near-black (0xff111111)
			})
			// Unknown chunks must be skipped cleanly by exact size.
			b.writeChunk("rOBJ", []byte{1, 2, 3, 4, 5}, []byte{9, 8, 7})
			b.writeChunk("NOTE", []byte{0, 0, 0, 0}, nil)

			scene, err := voxel.ParseVox(b.build())
			if err != nil {
				t.Fatalf("ParseVox failed: %v", err)
			}
			if scene.Version != int(ver) {
				t.Fatalf("Version = %d, want %d", scene.Version, ver)
			}
			if scene.HasPalette {
				t.Fatal("HasPalette = true, want false when RGBA omitted")
			}
			if scene.HasSceneGraph() || scene.RootNodeID != -1 {
				t.Fatalf("expected no scene graph, got HasSceneGraph=%v RootNodeID=%d", scene.HasSceneGraph(), scene.RootNodeID)
			}
			if len(scene.Models) != 1 {
				t.Fatalf("len(Models) = %d, want 1", len(scene.Models))
			}
			m := scene.Models[0]
			if m.SizeX != 3 || m.SizeY != 4 || m.SizeZ != 2 {
				t.Fatalf("model size = (%d,%d,%d), want (3,4,2)", m.SizeX, m.SizeY, m.SizeZ)
			}
			if len(m.Voxels) != 3 {
				t.Fatalf("len(Voxels) = %d, want 3 (colorIndex 0 skipped)", len(m.Voxels))
			}

			// Verify exact official MagicaVoxel default palette entries.
			palChecks := []struct {
				idx  int
				want [4]uint8
			}{
				{0, [4]uint8{0, 0, 0, 0}},
				{1, [4]uint8{0xff, 0xff, 0xff, 0xff}},
				{2, [4]uint8{0xff, 0xff, 0xcc, 0xff}},
				{6, [4]uint8{0xff, 0xff, 0x00, 0xff}},
				{36, [4]uint8{0xff, 0x00, 0x00, 0xff}},
				{216, [4]uint8{0xee, 0x00, 0x00, 0xff}},
				{226, [4]uint8{0x00, 0xee, 0x00, 0xff}},
				{236, [4]uint8{0x00, 0x00, 0xee, 0xff}},
				{246, [4]uint8{0xee, 0xee, 0xee, 0xff}},
				{255, [4]uint8{0x11, 0x11, 0x11, 0xff}},
			}
			for _, tc := range palChecks {
				if got := scene.Palette[tc.idx]; got != tc.want {
					t.Errorf("Palette[%d] = %v, want %v", tc.idx, got, tc.want)
				}
			}

			// Convert to World and verify right-handed Z-up -> Y-up mapping (x, z, -y).
			w, err := scene.World()
			if err != nil {
				t.Fatalf("World() failed: %v", err)
			}
			if got := w.Block(voxel.BlockCoord{X: 0, Y: 0, Z: 0}); got != 1 {
				t.Errorf("Block(0,0,0) = %d, want 1", got)
			}
			if got := w.Block(voxel.BlockCoord{X: 2, Y: 1, Z: -3}); got != 36 {
				t.Errorf("Block(2,1,-3) = %d, want 36", got)
			}
			if got := w.Block(voxel.BlockCoord{X: 1, Y: 1, Z: -2}); got != 255 {
				t.Errorf("Block(1,1,-2) = %d, want 255", got)
			}
			if got := w.Block(voxel.BlockCoord{X: 1, Y: 0, Z: -1}); got != voxel.Air {
				t.Errorf("skipped colorIndex 0 voxel should be Air, got %d", got)
			}

			// Verify YAML round-trip compatibility of the loaded world.
			yamlBytes, err := voxel.SaveYAML(w, "vox_export")
			if err != nil {
				t.Fatalf("SaveYAML failed: %v", err)
			}
			reloaded, name, err := voxel.LoadYAML(yamlBytes)
			if err != nil {
				t.Fatalf("LoadYAML failed: %v", err)
			}
			if name != "vox_export" || reloaded.Block(voxel.BlockCoord{X: 2, Y: 1, Z: -3}) != 36 {
				t.Fatalf("YAML round-trip mismatch: name=%q block=%d", name, reloaded.Block(voxel.BlockCoord{X: 2, Y: 1, Z: -3}))
			}
		})
	}
}

func TestParseVoxCustomRGBAAndMaterials(t *testing.T) {
	b := newVoxBuilder(150)
	b.addSize(4, 1, 1)
	b.addXYZI([][4]uint8{
		{0, 0, 0, 1},   // diffuse
		{1, 0, 0, 2},   // metal
		{2, 0, 0, 3},   // glass
		{3, 0, 0, 255}, // emit (tests colorIndex 255 -> RGBA[254])
	})

	var rgba [256][4]uint8
	rgba[0] = [4]uint8{100, 150, 200, 255} // index 1
	rgba[1] = [4]uint8{220, 180, 60, 255}  // index 2 (gold)
	rgba[2] = [4]uint8{80, 200, 255, 255}  // index 3 (cyan glass)
	rgba[254] = [4]uint8{255, 64, 16, 255} // index 255 (orange lamp)
	rgba[255] = [4]uint8{99, 99, 99, 99}   // unused 256th entry
	b.addRGBA(rgba)

	b.addMATL(1, [][2]string{{"_type", "_diffuse"}, {"_rough", "0.85"}})
	b.addMATL(2, [][2]string{{"_type", "_metal"}, {"_weight", "0.9"}, {"_metal", "0.95"}, {"_rough", "0.15"}, {"_spec", "0.8"}})
	b.addMATL(3, [][2]string{{"_type", "_glass"}, {"_weight", "0.75"}, {"_alpha", "0.8"}, {"_rough", "0.05"}, {"_ior", "0.52"}, {"_att", "0.1"}})
	b.addMATL(255, [][2]string{{"_type", "_emit"}, {"_emit", "0.8"}, {"_flux", "2.0"}, {"_ldr", "0.25"}})
	// MagicaVoxel exports slot 256 as the unused empty slot; must be ignored cleanly.
	b.addMATL(256, [][2]string{{"_type", "_diffuse"}})

	w, scene, err := voxel.LoadVoxWorld(b.build())
	if err != nil {
		t.Fatalf("LoadVoxWorld failed: %v", err)
	}
	if !scene.HasPalette {
		t.Fatal("HasPalette = false, want true")
	}
	if scene.Palette[0] != ([4]uint8{0, 0, 0, 0}) {
		t.Errorf("Palette[0] = %v, want zero", scene.Palette[0])
	}
	if scene.Palette[1] != rgba[0] || scene.Palette[2] != rgba[1] || scene.Palette[3] != rgba[2] || scene.Palette[255] != rgba[254] {
		t.Errorf("RGBA index shift mismatch: pal[1]=%v pal[255]=%v", scene.Palette[1], scene.Palette[255])
	}

	m1 := scene.Materials[1]
	if !m1.Defined || m1.Kind != voxel.VoxDiffuse || !(math.Abs(float64(m1.EffectiveRoughness()-0.85)) <= 1e-5) {
		t.Errorf("unexpected diffuse material: %+v", m1)
	}
	m2 := scene.Materials[2]
	if m2.Kind != voxel.VoxMetal || !(math.Abs(float64(m2.EffectiveMetallic()-0.95)) <= 1e-5) || !(math.Abs(float64(m2.EffectiveRoughness()-0.15)) <= 1e-5) {
		t.Errorf("unexpected metal material: %+v", m2)
	}
	m3 := scene.Materials[3]
	if m3.Kind != voxel.VoxGlass || !m3.IsTransparent(255) || !(math.Abs(float64(m3.EffectiveTransparency()-0.8)) <= 1e-5) || !(math.Abs(float64(m3.RefractiveIndex-1.52)) <= 1e-4) {
		t.Errorf("unexpected glass material: %+v", m3)
	}
	m255 := scene.Materials[255]
	if m255.Kind != voxel.VoxEmit || !(math.Abs(float64(m255.EffectiveEmission()-2.4)) <= 1e-5) || !(math.Abs(float64(m255.LDR-0.25)) <= 1e-5) {
		t.Errorf("unexpected emit material: %+v", m255)
	}

	// Verify World Registry reflects glass transparency and emissive RGB light.
	reg := w.Registry()
	if !reg.IsTransparent(3) {
		t.Error("glass block ID 3 should be transparent in World Registry")
	}
	if reg.IsTransparent(1) || reg.IsTransparent(2) {
		t.Error("diffuse/metal blocks should be opaque in World Registry")
	}
	emRGB := reg.EmissiveRGB(255)
	if emRGB[0] == 0 || emRGB[0] <= emRGB[1] || emRGB[1] <= emRGB[2] {
		t.Errorf("expected warm red-dominant EmissiveRGB for index 255, got %v", emRGB)
	}
	// Adjacent air voxel beside emitter (3, 0, 0) should receive propagated RGB block light.
	adjRGB := w.BlockLightRGB(voxel.BlockCoord{X: 4, Y: 0, Z: 0})
	if adjRGB[0] == 0 {
		t.Errorf("expected propagated RGB block light next to emissive voxel, got %v", adjRGB)
	}
}

func TestDecodeVoxRotation(t *testing.T) {
	// Identity (_r = 4).
	id, err := voxel.DecodeVoxRotation(4)
	if err != nil {
		t.Fatalf("DecodeVoxRotation(4) failed: %v", err)
	}
	if id != voxel.IdentityVoxRotation() {
		t.Fatalf("DecodeVoxRotation(4) = %v, want identity", id)
	}

	// Official spec example: R = [[0,1,0],[0,0,-1],[-1,0,0]].
	specByte := byte((1 << 0) | (2 << 2) | (0 << 4) | (1 << 5) | (1 << 6))
	got, err := voxel.DecodeVoxRotation(specByte)
	if err != nil {
		t.Fatalf("DecodeVoxRotation(spec) failed: %v", err)
	}
	want := voxel.VoxRotation{
		{0, 1, 0},
		{0, 0, -1},
		{-1, 0, 0},
	}
	if got != want {
		t.Fatalf("DecodeVoxRotation(spec) = %v, want %v", got, want)
	}

	// Exhaustively check all 256 byte values: exactly 48 valid signed permutation
	// matrices (3! * 2^3 = 48), all others rejected with ErrInvalidVox.
	validCount := 0
	for b := range 256 {
		r, err := voxel.DecodeVoxRotation(byte(b))
		if err != nil {
			if !errors.Is(err, voxel.ErrInvalidVox) {
				t.Fatalf("byte 0x%02x error does not wrap ErrInvalidVox: %v", b, err)
			}
			continue
		}
		validCount++
		// Verify R * R^T == I.
		var rt voxel.VoxRotation
		for i := range 3 {
			for j := range 3 {
				rt[i][j] = r[j][i]
			}
		}
		if r.Mul(rt) != voxel.IdentityVoxRotation() {
			t.Fatalf("byte 0x%02x produced non-orthogonal matrix %v", b, r)
		}
	}
	if validCount != 48 {
		t.Fatalf("valid rotation count = %d, want 48", validCount)
	}
}

func TestParseVoxMultiModelSceneGraphTransformsAndLayers(t *testing.T) {
	b := newVoxBuilder(150)

	// Model 0: 4x2x1 asymmetric bar (even X=4, even Y=2, odd Z=1) with marker at (0, 0, 0) color 10
	// and marker at (3, 1, 0) color 20 so 90/180/270 rotations are unambiguous.
	b.addSize(4, 2, 1)
	b.addXYZI([][4]uint8{
		{0, 0, 0, 10},
		{3, 1, 0, 20},
	})

	// Model 1: 3x1x3 odd-sized L-shape placed in a child transform with parent rotation.
	b.addSize(3, 1, 3)
	b.addXYZI([][4]uint8{
		{0, 0, 0, 30},
		{2, 0, 2, 31},
	})

	// Model 2: 1x1x1 marker placed on hidden node & hidden layer.
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{
		{0, 0, 0, 40},
	})

	// Layers: 0 visible, 1 hidden.
	b.addLAYR(0, [][2]string{{"_name", "visible"}, {"_hidden", "0"}})
	b.addLAYR(1, [][2]string{{"_name", "hidden_layer"}, {"_hidden", "1"}})

	// Rotation 90° CCW around MagicaVoxel +Z:
	// R = [[0, -1, 0], [1, 0, 0], [0, 0, 1]]
	// row0Idx=1, row1Idx=0, s0=1 (-), s1=0 (+), s2=0 (+)
	rotZ90 := byte((1 << 0) | (0 << 2) | (1 << 4) | (0 << 5) | (0 << 6))
	// Rotation 180° around MagicaVoxel +Z:
	// R = [[-1, 0, 0], [0, -1, 0], [0, 0, 1]]
	rotZ180 := byte((0 << 0) | (1 << 2) | (1 << 4) | (1 << 5) | (0 << 6))

	// Scene graph:
	// 0: root nTRN (identity) -> 1: root nGRP [2, 4, 6, 8]
	// 2: nTRN (rotZ90, _t="10 0 0", layer 0) -> 3: nSHP(model 0)
	// 4: parent nTRN (rotZ180, _t="0 4 2", layer 0) -> 5: nGRP [10]
	//   10: child nTRN (rotZ90, _t="2 0 1", layer 0) -> 11: nSHP(model 1)
	// 6: hidden node nTRN (_hidden="1", _t="50 0 0", layer 0) -> 7: nSHP(model 2)
	// 8: hidden layer nTRN (_t="60 0 0", layer 1) -> 9: nSHP(model 2)
	b.addTRN(0, [][2]string{{"_name", "root"}}, 1, -1, [][][2]string{nil})
	b.addGRP(1, nil, []int32{2, 4, 6, 8})
	b.addTRN(2, [][2]string{{"_name", "bar_rot90"}}, 3, 0, [][][2]string{
		{{"_r", strconv.Itoa(int(rotZ90))}, {"_t", "10 0 0"}},
	})
	b.addSHP(3, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})

	b.addTRN(4, [][2]string{{"_name", "parent_rot180"}}, 5, 0, [][][2]string{
		{{"_r", strconv.Itoa(int(rotZ180))}, {"_t", "0 4 2"}},
	})
	b.addGRP(5, nil, []int32{10})
	b.addTRN(10, [][2]string{{"_name", "child_rot90"}}, 11, 0, [][][2]string{
		{{"_r", strconv.Itoa(int(rotZ90))}, {"_t", "2 0 1"}},
	})
	b.addSHP(11, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 1}})

	b.addTRN(6, [][2]string{{"_hidden", "1"}}, 7, 0, [][][2]string{
		{{"_t", "50 0 0"}},
	})
	b.addSHP(7, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 2}})

	b.addTRN(8, nil, 9, 1, [][][2]string{
		{{"_t", "60 0 0"}},
	})
	b.addSHP(9, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 2}})

	raw := b.build()
	scene, err := voxel.ParseVox(raw)
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	if !scene.HasSceneGraph() || scene.RootNodeID != 0 {
		t.Fatalf("HasSceneGraph=%v RootNodeID=%d, want true / 0", scene.HasSceneGraph(), scene.RootNodeID)
	}

	// Default World() skips hidden node (6) and hidden layer (8).
	w, err := scene.World()
	if err != nil {
		t.Fatalf("World() failed: %v", err)
	}

	// Trace Model 0 (4x2x1) rotated 90° CCW around Z at T=(10, 0, 0):
	// Rotated size = (2, 4, 1), pivot = floor(rotSize/2) = (1, 2, 0).
	// Voxel (0,0,0) -> doubled offset (-3,-1,0) -> rotZ90 (+1,-3,0) -> u = ((1+2-1)/2, (-3+4-1)/2, 0) = (1, 0, 0)
	//   -> world Z-up w = (1-1+10, 0-2+0, 0) = (10, -2, 0) -> engine Y-up (10, 0, 2).
	// Voxel (3,1,0) -> doubled offset (+3,+1,0) -> rotZ90 (-1,+3,0) -> u = (0, 3, 0)
	//   -> world Z-up w = (0-1+10, 3-2+0, 0) = (9, 1, 0) -> engine Y-up (9, 0, -1).
	if got := w.Block(voxel.BlockCoord{X: 10, Y: 0, Z: 2}); got != 10 {
		t.Errorf("model 0 voxel(0,0,0) rotated: got %d at (10,0,2), want 10", got)
	}
	if got := w.Block(voxel.BlockCoord{X: 9, Y: 0, Z: -1}); got != 20 {
		t.Errorf("model 0 voxel(3,1,0) rotated: got %d at (9,0,-1), want 20", got)
	}

	// Trace Model 1 (3x1x3) under parent (rotZ180, T=(0,4,2)) -> child (rotZ90, T=(2,0,1)):
	// Composed R = rotZ180 * rotZ90 = rotZ270 = [[0, 1, 0], [-1, 0, 0], [0, 0, 1]].
	// Composed T = rotZ180*(2,0,1) + (0,4,2) = (-2,0,1) + (0,4,2) = (-2, 4, 3).
	// Rotated size = (1, 3, 3), pivot = (0, 1, 1).
	// Voxel (0,0,0) -> doubled (-2,0,-2) -> rotZ270 (0,+2,-2) -> u = (0, 2, 0)
	//   -> world Z-up (-2, 2-1+4, 0-1+3) = (-2, 5, 2) -> engine Y-up (-2, 2, -5).
	// Voxel (2,0,2) -> doubled (+2,0,+2) -> rotZ270 (0,-2,+2) -> u = (0, 0, 2)
	//   -> world Z-up (-2, 0-1+4, 2-1+3) = (-2, 3, 4) -> engine Y-up (-2, 4, -3).
	if got := w.Block(voxel.BlockCoord{X: -2, Y: 2, Z: -5}); got != 30 {
		t.Errorf("model 1 voxel(0,0,0) composed: got %d at (-2,2,-5), want 30", got)
	}
	if got := w.Block(voxel.BlockCoord{X: -2, Y: 4, Z: -3}); got != 31 {
		t.Errorf("model 1 voxel(2,0,2) composed: got %d at (-2,4,-3), want 31", got)
	}

	// Hidden node and hidden layer must be absent by default.
	if got := w.Block(voxel.BlockCoord{X: 50, Y: 0, Z: 0}); got != voxel.Air {
		t.Errorf("hidden node should be skipped, got block %d", got)
	}
	if got := w.Block(voxel.BlockCoord{X: 60, Y: 0, Z: 0}); got != voxel.Air {
		t.Errorf("hidden layer should be skipped, got block %d", got)
	}

	// With IncludeHidden: true, both hidden markers appear.
	wAll, err := scene.WorldWithOptions(voxel.VoxWorldOptions{IncludeHidden: true})
	if err != nil {
		t.Fatalf("WorldWithOptions(IncludeHidden) failed: %v", err)
	}
	if got := wAll.Block(voxel.BlockCoord{X: 50, Y: 0, Z: 0}); got != 40 {
		t.Errorf("hidden node with IncludeHidden: got %d, want 40", got)
	}
	if got := wAll.Block(voxel.BlockCoord{X: 60, Y: 0, Z: 0}); got != 40 {
		t.Errorf("hidden layer with IncludeHidden: got %d, want 40", got)
	}
}

func TestVoxMultiFrameAndLoadFS(t *testing.T) {
	b := newVoxBuilder(200)
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 5}})
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 9}})

	b.addTRN(0, nil, 1, -1, [][][2]string{
		{{"_f", "0"}, {"_t", "0 0 0"}},
		{{"_f", "1"}, {"_t", "4 0 2"}},
	})
	b.addSHP(1, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{
		{ID: 0, Attrs: [][2]string{{"_f", "0"}}},
		{ID: 1, Attrs: [][2]string{{"_f", "1"}}},
	})

	fsys := fstest.MapFS{
		"assets/anim.vox": &fstest.MapFile{Data: b.build()},
	}
	w0, scene, err := voxel.LoadVoxWorldFS(fsys, "assets/anim.vox")
	if err != nil {
		t.Fatalf("LoadVoxWorldFS failed: %v", err)
	}
	if got := w0.Block(voxel.BlockCoord{X: 0, Y: 0, Z: 0}); got != 5 {
		t.Errorf("frame 0 block = %d, want 5", got)
	}
	w1, err := scene.WorldWithOptions(voxel.VoxWorldOptions{Frame: 1})
	if err != nil {
		t.Fatalf("WorldWithOptions(Frame: 1) failed: %v", err)
	}
	if got := w1.Block(voxel.BlockCoord{X: 4, Y: 2, Z: 0}); got != 9 {
		t.Errorf("frame 1 block at (4,2,0) = %d, want 9", got)
	}
}

func TestVoxGreedyMeshColorsAndSubMeshes(t *testing.T) {
	b := newVoxBuilder(150)
	// 4x1x1 solid bar of color 1 adjacent to 2x1x1 bar of color 2 along X.
	b.addSize(6, 1, 1)
	b.addXYZI([][4]uint8{
		{0, 0, 0, 1},
		{1, 0, 0, 1},
		{2, 0, 0, 1},
		{3, 0, 0, 1},
		{4, 0, 0, 2},
		{5, 0, 0, 2},
	})
	var rgba [256][4]uint8
	rgba[0] = [4]uint8{255, 0, 0, 255} // index 1 = red
	rgba[1] = [4]uint8{0, 255, 0, 255} // index 2 = green
	b.addRGBA(rgba)
	b.addMATL(2, [][2]string{{"_type", "_metal"}, {"_metal", "1.0"}, {"_rough", "0.2"}})

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}

	vm, err := scene.GreedyMesh(voxel.MeshOptions{})
	if err != nil {
		t.Fatalf("GreedyMesh failed: %v", err)
	}
	if vm.Empty() {
		t.Fatal("expected non-empty VoxMesh")
	}
	if err := vm.Mesh.Validate(); err != nil {
		t.Fatalf("VoxMesh.Mesh.Validate failed: %v", err)
	}
	// Color 1 (4x1x1) touches color 2 on +X face -> 5 visible faces (merged to 5 quads).
	// Color 2 (2x1x1) touches color 1 on -X face -> 5 visible faces (merged to 5 quads).
	// Total greedy quads = 10 (vs 26 unmerged).
	if vm.QuadCount != 10 {
		t.Errorf("QuadCount = %d, want 10", vm.QuadCount)
	}
	if len(vm.SubMeshes) != 2 {
		t.Fatalf("len(SubMeshes) = %d, want 2", len(vm.SubMeshes))
	}
	if vm.SubMeshes[0].MaterialID != 1 || vm.SubMeshes[0].IndexCount != 30 {
		t.Errorf("SubMeshes[0] = %+v, want MaterialID=1 IndexCount=30", vm.SubMeshes[0])
	}
	if vm.SubMeshes[1].MaterialID != 2 || vm.SubMeshes[1].IndexCount != 30 {
		t.Errorf("SubMeshes[1] = %+v, want MaterialID=2 IndexCount=30", vm.SubMeshes[1])
	}
	// Verify bounds span X:[0,6], Y:[0,1], Z:[0,1].
	wantMin := math3d.Vec3{X: 0, Y: 0, Z: 0}
	wantMax := math3d.Vec3{X: 6, Y: 1, Z: 1}
	if vm.Bounds.Min != wantMin || vm.Bounds.Max != wantMax {
		t.Errorf("Bounds = [%v, %v], want [%v, %v]", vm.Bounds.Min, vm.Bounds.Max, wantMin, wantMax)
	}
	// Verify every vertex in SubMeshes[0] has red color and SubMeshes[1] has green color.
	wantRed := core.Color(0xff0000ff)
	wantGreen := core.Color(0x00ff00ff)
	for _, idx := range vm.Mesh.Indices[vm.SubMeshes[0].FirstIndex : vm.SubMeshes[0].FirstIndex+vm.SubMeshes[0].IndexCount] {
		if vm.Mesh.Colors[idx] != wantRed {
			t.Fatalf("submesh 0 vertex %d color = 0x%08x, want 0x%08x", idx, uint32(vm.Mesh.Colors[idx]), uint32(wantRed))
		}
		lin := vm.Mesh.LinearColors[idx]
		if !(lin.X >= 0.99) || !(lin.Y <= 0.01) || !(lin.Z <= 0.01) || !(lin.W >= 0.99) {
			t.Fatalf("submesh 0 vertex %d linear color = %v, want red", idx, lin)
		}
	}
	for _, idx := range vm.Mesh.Indices[vm.SubMeshes[1].FirstIndex : vm.SubMeshes[1].FirstIndex+vm.SubMeshes[1].IndexCount] {
		if vm.Mesh.Colors[idx] != wantGreen {
			t.Fatalf("submesh 1 vertex %d color = 0x%08x, want 0x%08x", idx, uint32(vm.Mesh.Colors[idx]), uint32(wantGreen))
		}
		lin := vm.Mesh.LinearColors[idx]
		if !(lin.X <= 0.01) || !(lin.Y >= 0.99) || !(lin.Z <= 0.01) || !(lin.W >= 0.99) {
			t.Fatalf("submesh 1 vertex %d linear color = %v, want green", idx, lin)
		}
	}

	// Verify AO + Lighting modulation produces a valid mesh.
	vmLit, err := scene.BuildMesh(voxel.VoxMeshOptions{
		World: voxel.VoxWorldOptions{VoxelSize: 0.5},
		Mesh:  voxel.MeshOptions{AmbientOcclusion: true, Lighting: true, SmoothLighting: true},
	})
	if err != nil {
		t.Fatalf("BuildMesh(AO+Lighting) failed: %v", err)
	}
	if err := vmLit.Mesh.Validate(); err != nil {
		t.Fatalf("lit VoxMesh.Mesh.Validate failed: %v", err)
	}
	if vmLit.Bounds.Max.X != 3 {
		t.Errorf("scaled VoxelSize=0.5 Bounds.Max.X = %v, want 3", vmLit.Bounds.Max.X)
	}
}

func TestParseVoxMalformedInputs(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{
			name: "empty",
			data: nil,
		},
		{
			name: "truncated header",
			data: []byte("VOX \x96\x00\x00\x00MAIN"),
		},
		{
			name: "bad magic",
			data: func() []byte {
				d := newVoxBuilder(150).build()
				d[3] = '!'
				return d
			}(),
		},
		{
			name: "unsupported version",
			data: newVoxBuilder(99).build(),
		},
		{
			name: "bad root chunk",
			data: func() []byte {
				d := newVoxBuilder(150).build()
				copy(d[8:12], "NOPE")
				return d
			}(),
		},
		{
			name: "negative MAIN childrenSize",
			data: func() []byte {
				var out bytes.Buffer
				out.WriteString("VOX ")
				_ = binary.Write(&out, binary.LittleEndian, int32(150))
				out.WriteString("MAIN")
				_ = binary.Write(&out, binary.LittleEndian, int32(0))
				_ = binary.Write(&out, binary.LittleEndian, int32(-10))
				return out.Bytes()
			}(),
		},
		{
			name: "MAIN childrenSize exceeds buffer",
			data: func() []byte {
				var out bytes.Buffer
				out.WriteString("VOX ")
				_ = binary.Write(&out, binary.LittleEndian, int32(150))
				out.WriteString("MAIN")
				_ = binary.Write(&out, binary.LittleEndian, int32(0))
				_ = binary.Write(&out, binary.LittleEndian, int32(9999))
				return out.Bytes()
			}(),
		},
		{
			name: "child chunk negative contentSize",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.writeRawChunkHeader("SIZE", -4, 0, nil)
				return b.build()
			}(),
		},
		{
			name: "child chunk size overflow",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.writeRawChunkHeader("SIZE", 0x7fffffff, 0x7fffffff, nil)
				return b.build()
			}(),
		},
		{
			name: "truncated child chunk header",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.chunks.WriteString("SIZE123")
				return b.build()
			}(),
		},
		{
			name: "no models in MAIN",
			data: newVoxBuilder(150).build(),
		},
		{
			name: "SIZE without XYZI",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(2, 2, 2)
				return b.build()
			}(),
		},
		{
			name: "XYZI without SIZE",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				return b.build()
			}(),
		},
		{
			name: "SIZE zero dimension",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(0, 2, 2)
				b.addXYZI(nil)
				return b.build()
			}(),
		},
		{
			name: "SIZE huge dimension",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(100000, 100000, 100000)
				b.addXYZI(nil)
				return b.build()
			}(),
		},
		{
			name: "XYZI huge numVoxels mismatch",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(2, 2, 2)
				var buf bytes.Buffer
				_ = binary.Write(&buf, binary.LittleEndian, int32(0x40000000))
				b.writeChunk("XYZI", buf.Bytes(), nil)
				return b.build()
			}(),
		},
		{
			name: "XYZI voxel out of bounds",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(2, 2, 2)
				b.addXYZI([][4]uint8{{2, 0, 0, 1}})
				return b.build()
			}(),
		},
		{
			name: "RGBA wrong length",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.writeChunk("RGBA", make([]byte, 512), nil)
				return b.build()
			}(),
		},
		{
			name: "MATL huge DICT count",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				var buf bytes.Buffer
				_ = binary.Write(&buf, binary.LittleEndian, int32(1))
				_ = binary.Write(&buf, binary.LittleEndian, int32(0x7fffffff))
				b.writeChunk("MATL", buf.Bytes(), nil)
				return b.build()
			}(),
		},
		{
			name: "MATL id out of range",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addMATL(257, nil)
				return b.build()
			}(),
		},
		{
			name: "MATL NaN float",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addMATL(1, [][2]string{{"_rough", "NaN"}})
				return b.build()
			}(),
		},
		{
			name: "invalid _r rotation byte row0 == row1",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 1, -1, [][][2]string{{{"_r", "0"}}})
				b.addSHP(1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
				return b.build()
			}(),
		},
		{
			name: "invalid _r rotation byte axis 3",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 1, -1, [][][2]string{{{"_r", "3"}}})
				b.addSHP(1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
				return b.build()
			}(),
		},
		{
			name: "cyclic scene graph",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 1, -1, [][][2]string{nil})
				b.addGRP(1, nil, []int32{0})
				return b.build()
			}(),
		},
		{
			name: "dangling nTRN child reference",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 99, -1, [][][2]string{nil})
				return b.build()
			}(),
		},
		{
			name: "nSHP out of range model id",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 1, -1, [][][2]string{nil})
				b.addSHP(1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 5}})
				return b.build()
			}(),
		},
		{
			name: "excessive scene graph depth",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				for i := int32(0); i < 70; i++ {
					b.addTRN(i, nil, i+1, -1, [][][2]string{nil})
				}
				b.addSHP(70, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
				return b.build()
			}(),
		},
		{
			name: "reverse-numbered deep chain exceeds depth",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				for i := int32(70); i >= 1; i-- {
					b.addTRN(i, nil, i-1, -1, [][][2]string{nil})
				}
				b.addSHP(0, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
				return b.build()
			}(),
		},
		{
			name: "MATL id zero",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addMATL(0, [][2]string{{"_type", "_diffuse"}})
				return b.build()
			}(),
		},
		{
			name: "MATL +Inf float",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addMATL(1, [][2]string{{"_rough", "+Inf"}})
				return b.build()
			}(),
		},
		{
			name: "MATL -Inf float",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addMATL(1, [][2]string{{"_emit", "-Inf"}})
				return b.build()
			}(),
		},
		{
			name: "invalid _t two components",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 1, -1, [][][2]string{{{"_t", "1 2"}}})
				b.addSHP(1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
				return b.build()
			}(),
		},
		{
			name: "invalid _t float component",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 1, -1, [][][2]string{{{"_t", "1 2 3.5"}}})
				b.addSHP(1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
				return b.build()
			}(),
		},
		{
			name: "invalid _t int32 overflow",
			data: func() []byte {
				b := newVoxBuilder(150)
				b.addSize(1, 1, 1)
				b.addXYZI([][4]uint8{{0, 0, 0, 1}})
				b.addTRN(0, nil, 1, -1, [][][2]string{{{"_t", "2147483648 0 0"}}})
				b.addSHP(1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
				return b.build()
			}(),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := voxel.ParseVox(tc.data)
			if err == nil {
				t.Fatalf("ParseVox(%s) succeeded, want error", tc.name)
			}
			if !errors.Is(err, voxel.ErrInvalidVox) {
				t.Fatalf("ParseVox(%s) error %v does not wrap ErrInvalidVox", tc.name, err)
			}
		})
	}
}

func TestVoxDAGInstancingBombRejected(t *testing.T) {
	// Build a shallow DAG of 20 nGRP nodes where each group references the next
	// twice: depth is 21 (valid), no cycles, but 2^20 = 1,048,576 instances.
	b := newVoxBuilder(150)
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 1}})
	b.addTRN(0, nil, 1, -1, [][][2]string{nil})
	for i := int32(1); i <= 20; i++ {
		b.addGRP(i, nil, []int32{i + 1, i + 1})
	}
	b.addSHP(21, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	_, err = scene.World()
	if !errors.Is(err, voxel.ErrInvalidVox) {
		t.Fatalf("World() on exponential DAG = %v, want ErrInvalidVox", err)
	}
}

func TestVoxDAGVisitCapEmptyAndHiddenLeaves(t *testing.T) {
	// 50-level binary nGRP DAG has 2^50 paths; even when the leaf is empty or
	// hidden (so shape instances stay 0), total node visits must abort rapidly.
	variants := []struct {
		name      string
		buildLeaf func(b *voxBuilder, leafID int32)
	}{
		{
			name: "empty_nGRP_leaf",
			buildLeaf: func(b *voxBuilder, leafID int32) {
				b.addGRP(leafID, nil, nil)
			},
		},
		{
			name: "hidden_nTRN_leaf",
			buildLeaf: func(b *voxBuilder, leafID int32) {
				b.addTRN(leafID, [][2]string{{"_hidden", "1"}}, leafID+1, -1, [][][2]string{nil})
				b.addSHP(leafID+1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
			},
		},
		{
			name: "hidden_LAYR_leaf",
			buildLeaf: func(b *voxBuilder, leafID int32) {
				b.addLAYR(7, [][2]string{{"_name", "hidden"}, {"_hidden", "1"}})
				b.addTRN(leafID, nil, leafID+1, 7, [][][2]string{nil})
				b.addSHP(leafID+1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})
			},
		},
	}

	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			b := newVoxBuilder(150)
			b.addSize(1, 1, 1)
			b.addXYZI([][4]uint8{{0, 0, 0, 1}})
			b.addTRN(0, nil, 1, -1, [][][2]string{nil})
			for i := int32(1); i <= 50; i++ {
				b.addGRP(i, nil, []int32{i + 1, i + 1})
			}
			tc.buildLeaf(b, 51)

			scene, err := voxel.ParseVox(b.build())
			if err != nil {
				t.Fatalf("ParseVox failed: %v", err)
			}
			_, err = scene.World()
			if !errors.Is(err, voxel.ErrInvalidVox) {
				t.Fatalf("World() on 50-level %s DAG = %v, want ErrInvalidVox", tc.name, err)
			}
		})
	}
}

func TestVoxVerticalSpanLightingDoSRejected(t *testing.T) {
	b := newVoxBuilder(150)
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 1}})
	b.addTRN(0, nil, 1, -1, [][][2]string{nil})
	b.addGRP(1, nil, []int32{2, 4})
	b.addTRN(2, nil, 3, -1, [][][2]string{{{"_t", "0 0 -10000000"}}})
	b.addSHP(3, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})
	b.addTRN(4, nil, 5, -1, [][][2]string{{{"_t", "0 0 10000000"}}})
	b.addSHP(5, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	if _, err := scene.World(); !errors.Is(err, voxel.ErrInvalidVox) {
		t.Fatalf("World() on ±10M vertical span = %v, want ErrInvalidVox", err)
	}
}

func TestVoxLargeChunkSizeAllocationCap(t *testing.T) {
	// 200 distinct chunks spaced by 64 along X exceeds the volume-scaled cap
	// (128 chunks at ChunkSize 64 -> <= 64 MiB dense scratch).
	b := newVoxBuilder(150)
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 1}})
	b.addTRN(0, nil, 1, -1, [][][2]string{nil})
	const numChunks = 200
	children := make([]int32, numChunks)
	for i := range numChunks {
		trnID := int32(2 + i*2)
		shpID := trnID + 1
		children[i] = trnID
		b.addTRN(trnID, nil, shpID, -1, [][][2]string{{{"_t", fmt.Sprintf("%d 0 0", i*64)}}})
		b.addSHP(shpID, nil, []struct {
			ID    int32
			Attrs [][2]string
		}{{ID: 0}})
	}
	b.addGRP(1, nil, children)

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	if _, err := scene.WorldWithOptions(voxel.VoxWorldOptions{ChunkSize: 64, SkipLighting: true}); !errors.Is(err, voxel.ErrInvalidVox) {
		t.Fatalf("WorldWithOptions(ChunkSize=64, 200 chunks) = %v, want ErrInvalidVox", err)
	}
}

func TestVoxSkipLightingInitializesMinChunkY(t *testing.T) {
	b := newVoxBuilder(150)
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 1}})
	// Place a voxel at MagicaVoxel Z=-20 -> engine Y=-20 (chunk Y=-2).
	b.addTRN(0, nil, 1, -1, [][][2]string{{{"_t", "0 0 -20"}}})
	b.addSHP(1, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	wSkip, err := scene.WorldWithOptions(voxel.VoxWorldOptions{SkipLighting: true})
	if err != nil {
		t.Fatalf("WorldWithOptions(SkipLighting: true) failed: %v", err)
	}
	wLit, err := scene.World()
	if err != nil {
		t.Fatalf("World() failed: %v", err)
	}

	// Place an opaque roof directly above (0, -20, 0) at (0, 2, 0) in both worlds
	// and verify SkyLight below matches full recomputation (minChunkY initialized).
	roof := voxel.BlockCoord{X: 0, Y: 2, Z: 0}
	wSkip.SetBlock(roof, 1)
	wLit.SetBlock(roof, 1)

	if got, want := wSkip.SkyLight(voxel.BlockCoord{X: 0, Y: -19, Z: 0}), wLit.SkyLight(voxel.BlockCoord{X: 0, Y: -19, Z: 0}); got != want {
		t.Errorf("SkipLighting SkyLight(0,-19,0) after SetBlock = %d, want %d", got, want)
	}
	// Removing the negative-Y voxel should keep sky light consistent with RecomputeLight.
	wSkip.SetBlock(voxel.BlockCoord{X: 0, Y: -20, Z: 0}, voxel.Air)
	gotAfter := wSkip.SkyLight(voxel.BlockCoord{X: 0, Y: -20, Z: 0})
	wSkip.RecomputeLight()
	wantAfter := wSkip.SkyLight(voxel.BlockCoord{X: 0, Y: -20, Z: 0})
	if gotAfter != wantAfter {
		t.Errorf("SkyLight(0,-20,0) after removing lowest block = %d, want %d", gotAfter, wantAfter)
	}
}

func TestVoxChildNodeZeroSelectsUnreferencedRoot(t *testing.T) {
	b := newVoxBuilder(150)
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 12}})
	// Node 1 is the root nTRN pointing to nSHP with ID 0.
	b.addTRN(1, [][2]string{{"_name", "real_root"}}, 0, -1, [][][2]string{
		{{"_t", "5 -2 3"}},
	})
	b.addSHP(0, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	if scene.RootNodeID != 1 {
		t.Fatalf("RootNodeID = %d, want 1 (node 0 is referenced as child)", scene.RootNodeID)
	}
	w, err := scene.World()
	if err != nil {
		t.Fatalf("World() failed: %v", err)
	}
	// MV (5, -2, 3) -> engine (5, 3, 2).
	if got := w.Block(voxel.BlockCoord{X: 5, Y: 3, Z: 2}); got != 12 {
		t.Errorf("Block(5,3,2) = %d, want 12", got)
	}
	if got := w.Block(voxel.BlockCoord{X: 0, Y: 0, Z: 0}); got != voxel.Air {
		t.Errorf("untransformed origin Block(0,0,0) = %d, want Air", got)
	}
}

func TestVoxPivotRotationsAndReflectionEvenOdd(t *testing.T) {
	rotZ90 := byte((1 << 0) | (0 << 2) | (1 << 4) | (0 << 5) | (0 << 6))
	rotZ180 := byte((0 << 0) | (1 << 2) | (1 << 4) | (1 << 5) | (0 << 6))
	// Reflection across YZ plane (X -> -X, Y -> Y, Z -> Z), det = -1.
	reflectX := byte((0 << 0) | (1 << 2) | (1 << 4) | (0 << 5) | (0 << 6))

	dims := [][3]int{
		{2, 2, 2},
		{3, 3, 3},
		{2, 4, 3},
	}
	rots := []struct {
		name string
		r    byte
	}{
		{"identity", 4},
		{"rotZ90", rotZ90},
		{"rotZ180", rotZ180},
		{"reflectX", reflectX},
	}

	for _, d := range dims {
		for _, rot := range rots {
			t.Run(fmt.Sprintf("%dx%dx%d_%s", d[0], d[1], d[2], rot.name), func(t *testing.T) {
				b := newVoxBuilder(150)
				b.addSize(int32(d[0]), int32(d[1]), int32(d[2]))
				var voxels [][4]uint8
				ci := uint8(1)
				for x := range d[0] {
					for y := range d[1] {
						for z := range d[2] {
							voxels = append(voxels, [4]uint8{uint8(x), uint8(y), uint8(z), ci})
							ci++
						}
					}
				}
				b.addXYZI(voxels)
				b.addTRN(0, nil, 1, -1, [][][2]string{{{"_r", strconv.Itoa(int(rot.r))}, {"_t", "-3 2 1"}}})
				b.addSHP(1, nil, []struct {
					ID    int32
					Attrs [][2]string
				}{{ID: 0}})

				scene, err := voxel.ParseVox(b.build())
				if err != nil {
					t.Fatalf("ParseVox failed: %v", err)
				}
				w, err := scene.WorldWithOptions(voxel.VoxWorldOptions{SkipLighting: true})
				if err != nil {
					t.Fatalf("WorldWithOptions failed: %v", err)
				}

				// Count unique non-air voxels placed across all chunks: bijective
				// pivot mapping must preserve exact total volume with zero overlap.
				totalPlaced := 0
				for _, cc := range w.ChunkCoords() {
					totalPlaced += w.Chunk(cc).NonAirCount()
				}
				wantTotal := d[0] * d[1] * d[2]
				if totalPlaced != wantTotal {
					t.Fatalf("placed voxels = %d, want %d (pivot drift/overlap detected)", totalPlaced, wantTotal)
				}
			})
		}
	}
}

func TestVoxTransparentGlassCullingAndAlphaColors(t *testing.T) {
	b := newVoxBuilder(150)
	// Row along X: [0]=opaque(1), [1]=glassA(2), [2]=glassA(2), [3]=glassB(3), [4]=palAlpha(4).
	b.addSize(5, 1, 1)
	b.addXYZI([][4]uint8{
		{0, 0, 0, 1},
		{1, 0, 0, 2},
		{2, 0, 0, 2},
		{3, 0, 0, 3},
		{4, 0, 0, 4},
	})
	var rgba [256][4]uint8
	rgba[0] = [4]uint8{200, 200, 200, 255} // index 1 opaque
	rgba[1] = [4]uint8{100, 200, 255, 255} // index 2 glass via _alpha=0.5 -> alpha 128
	rgba[2] = [4]uint8{255, 100, 200, 255} // index 3 glass via _trans=0.75 -> alpha 64
	rgba[3] = [4]uint8{120, 255, 120, 128} // index 4 diffuse with palette alpha=128
	b.addRGBA(rgba)
	b.addMATL(1, [][2]string{{"_type", "_diffuse"}})
	b.addMATL(2, [][2]string{{"_type", "_glass"}, {"_alpha", "0.5"}})
	b.addMATL(3, [][2]string{{"_type", "_glass"}, {"_trans", "0.75"}})
	b.addMATL(4, [][2]string{{"_type", "_diffuse"}})

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	// Verify _trans fallback preserved raw Properties and populated Alpha.
	m3 := scene.Materials[3]
	if !m3.HasAlpha || !(math.Abs(float64(m3.EffectiveTransparency()-0.75)) <= 1e-5) || m3.Properties["_trans"] != "0.75" {
		t.Fatalf("_trans fallback mismatch: %+v", m3)
	}

	vm, err := scene.GreedyMesh(voxel.MeshOptions{})
	if err != nil {
		t.Fatalf("GreedyMesh failed: %v", err)
	}
	if err := vm.Mesh.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	subByMat := make(map[uint32]voxel.SubMesh)
	for _, sm := range vm.SubMeshes {
		subByMat[sm.MaterialID] = sm
	}
	// Block 1 (opaque) touches transparent glassA on +X -> all 6 faces visible (36 indices).
	if got := subByMat[1].IndexCount; got != 36 {
		t.Errorf("opaque block next to glass IndexCount = %d, want 36 (6 faces)", got)
	}
	// Two identical glassA blocks at x=1,2: shared face culled, face against opaque x=0 culled,
	// 4 merged side strips (+Y,-Y,+Z,-Z) + 1 face toward glassB (+X) = 5 quads (30 indices).
	if got := subByMat[2].IndexCount; got != 30 {
		t.Errorf("paired glassA IndexCount = %d, want 30 (5 greedy quads)", got)
	}
	// GlassB at x=3 touches different transparent glassA (-X) and palAlpha (+X) -> all 6 faces (36 indices).
	if got := subByMat[3].IndexCount; got != 36 {
		t.Errorf("glassB between different transparent neighbors IndexCount = %d, want 36", got)
	}
	// Verify alpha channels in Mesh.Colors and Mesh.LinearColors.
	checkAlpha := func(matID uint32, wantByte uint8) {
		sm := subByMat[matID]
		idx := vm.Mesh.Indices[sm.FirstIndex]
		gotByte := uint8(vm.Mesh.Colors[idx] & 0xff)
		if gotByte != wantByte {
			t.Errorf("mat %d sRGB alpha = %d, want %d", matID, gotByte, wantByte)
		}
		wantLin := float32(wantByte) / 255.0
		if !(math.Abs(float64(vm.Mesh.LinearColors[idx].W-wantLin)) <= 1e-4) {
			t.Errorf("mat %d LinearColors.W = %v, want %v", matID, vm.Mesh.LinearColors[idx].W, wantLin)
		}
	}
	checkAlpha(1, 255)
	checkAlpha(2, 128)
	checkAlpha(3, 64)
	checkAlpha(4, 128)
}

func TestVoxBlendMediaMaterialsAndOffsetBounds(t *testing.T) {
	b := newVoxBuilder(200)
	b.addSize(2, 1, 1)
	b.addXYZI([][4]uint8{
		{0, 0, 0, 1},
		{1, 0, 0, 2},
	})
	b.addMATL(1, [][2]string{
		{"_type", "_blend"},
		{"_metal", "0.6"},
		{"_emit", "0.5"},
		{"_flux", "1.0"},
		{"_trans", "0.4"},
		{"_rough", "0.3"},
	})
	b.addMATL(2, [][2]string{
		{"_type", "_media"},
		{"_weight", "0.7"},
		{"_att", "0.25"},
	})
	b.addTRN(0, nil, 1, -1, [][][2]string{{{"_t", "-3 -4 -5"}}})
	b.addSHP(1, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})

	scene, err := voxel.ParseVox(b.build())
	if err != nil {
		t.Fatalf("ParseVox failed: %v", err)
	}
	m1 := scene.Materials[1]
	if m1.Kind != voxel.VoxBlend ||
		!(math.Abs(float64(m1.EffectiveMetallic()-0.6)) <= 1e-5) ||
		!(math.Abs(float64(m1.EffectiveEmission()-1.0)) <= 1e-5) ||
		!(math.Abs(float64(m1.EffectiveTransparency()-0.4)) <= 1e-5) ||
		!m1.IsTransparent(255) {
		t.Errorf("unexpected _blend material: %+v", m1)
	}
	m2 := scene.Materials[2]
	if m2.Kind != voxel.VoxMedia ||
		!(math.Abs(float64(m2.EffectiveTransparency()-0.7)) <= 1e-5) ||
		!m2.IsTransparent(255) {
		t.Errorf("unexpected _media material: %+v", m2)
	}

	// Verify negative _t works cleanly.
	w, err := scene.World()
	if err != nil {
		t.Fatalf("World() with negative _t failed: %v", err)
	}
	// Size (2,1,1), pivot (1,0,0), T=(-3,-4,-5):
	// voxel (0,0,0) -> MV (-4,-4,-5) -> engine (-4,-5,4).
	if got := w.Block(voxel.BlockCoord{X: -4, Y: -5, Z: 4}); got != 1 {
		t.Errorf("negative _t block at (-4,-5,4) = %d, want 1", got)
	}

	// Verify extreme Offset values (including math.MinInt / math.MaxInt) fail safely.
	for _, off := range []voxel.BlockCoord{
		{X: math.MaxInt},
		{Y: math.MinInt},
		{Z: 1 << 25},
	} {
		if _, err := scene.WorldWithOptions(voxel.VoxWorldOptions{Offset: off}); !errors.Is(err, voxel.ErrInvalidVox) {
			t.Errorf("WorldWithOptions(Offset=%v) = %v, want ErrInvalidVox", off, err)
		}
	}
}

func TestLoadVoxReaderAndErrors(t *testing.T) {
	b := newVoxBuilder(150)
	b.addSize(1, 1, 1)
	b.addXYZI([][4]uint8{{0, 0, 0, 7}})
	raw := b.build()

	scene, err := voxel.LoadVox(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("LoadVox failed: %v", err)
	}
	if len(scene.Models) != 1 || scene.Models[0].Voxels[0].ColorIndex != 7 {
		t.Fatalf("unexpected model: %+v", scene.Models)
	}

	if _, err := voxel.LoadVox(nil); !errors.Is(err, voxel.ErrInvalidVox) {
		t.Errorf("LoadVox(nil) = %v, want ErrInvalidVox", err)
	}
	if _, err := voxel.LoadVoxFS(nil, "a.vox"); !errors.Is(err, voxel.ErrInvalidVox) {
		t.Errorf("LoadVoxFS(nil) = %v, want ErrInvalidVox", err)
	}
}

func FuzzParseVox(f *testing.F) {
	// Seed 1: minimal single-model v150.
	b1 := newVoxBuilder(150)
	b1.addSize(2, 2, 2)
	b1.addXYZI([][4]uint8{{0, 0, 0, 1}, {1, 1, 1, 2}})
	f.Add(b1.build())

	// Seed 2: multi-model scene graph with RGBA, MATL, LAYR.
	b2 := newVoxBuilder(200)
	b2.addSize(2, 1, 1)
	b2.addXYZI([][4]uint8{{0, 0, 0, 1}, {1, 0, 0, 2}})
	var rgba [256][4]uint8
	rgba[0] = [4]uint8{255, 100, 50, 255}
	rgba[1] = [4]uint8{50, 200, 255, 128}
	b2.addRGBA(rgba)
	b2.addMATL(1, [][2]string{{"_type", "_emit"}, {"_emit", "0.7"}, {"_flux", "1"}})
	b2.addMATL(2, [][2]string{{"_type", "_glass"}, {"_alpha", "0.5"}, {"_ior", "0.5"}})
	b2.addLAYR(0, [][2]string{{"_name", "base"}})
	b2.addTRN(0, nil, 1, -1, [][][2]string{nil})
	b2.addGRP(1, nil, []int32{2})
	b2.addTRN(2, nil, 3, 0, [][][2]string{{{"_r", "4"}, {"_t", "1 2 3"}}})
	b2.addSHP(3, nil, []struct {
		ID    int32
		Attrs [][2]string
	}{{ID: 0}})
	f.Add(b2.build())

	// Seed 3: malformed / truncated snippets.
	f.Add([]byte("VOX \x96\x00\x00\x00MAIN\x00\x00\x00\x00\x00\x00\x00\x00"))
	f.Add([]byte("not a vox file"))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			scene *voxel.VoxScene
			err   error
		)
		fuzztest.CheckAlloc(t, "voxel.ParseVox", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			scene, err = voxel.ParseVox(data)
		})
		if err != nil {
			if !errors.Is(err, voxel.ErrInvalidVox) {
				t.Fatalf("ParseVox error does not wrap ErrInvalidVox: %v", err)
			}
			return
		}
		if scene == nil || len(scene.Models) == 0 {
			t.Fatal("ParseVox returned nil scene or empty models without error")
		}
		// Exercise world conversion on small parsed scenes without panicking.
		if _, werr := scene.WorldWithOptions(voxel.VoxWorldOptions{SkipLighting: true}); werr != nil && !errors.Is(werr, voxel.ErrInvalidVox) {
			t.Fatalf("WorldWithOptions unexpected error: %v", werr)
		}
	})
}
