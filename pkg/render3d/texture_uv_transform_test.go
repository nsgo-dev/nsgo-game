package render3d_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func readVec4(t *testing.T, b []byte, off int) [4]float32 {
	t.Helper()
	var v [4]float32
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[off+4*i:]))
	}
	return v
}

// TestPBRDrawUniformEncodesUVTransform checks the per-draw texture UV transform is written after the visibility block, a zero transform as identity.
func TestPBRDrawUniformEncodesUVTransform(t *testing.T) {
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3One()})
	var buf [render3d.PBRDrawUniformSize]byte
	if got := readVec4(t, u.Encode(buf[:]), 192); got != [4]float32{1, 1, 0, 0} {
		t.Errorf("zero UVTransform encodes as %v, want identity [1 1 0 0]", got)
	}
	u.UVTransform = render3d.UVTransform{Scale: [2]float32{10, 4}, Offset: [2]float32{0.25, -0.5}}
	if got := readVec4(t, u.Encode(buf[:]), 192); got != [4]float32{10, 4, 0.25, -0.5} {
		t.Errorf("UVTransform encodes as %v, want [10 4 0.25 -0.5]", got)
	}
	if got := binary.LittleEndian.Uint32(u.Encode(buf[:])[180:]) & (1 << 17); got != 0 {
		t.Errorf("default Triplanar bit in visibility.y = %#x, want 0", got)
	}
	u.Fade = 0.5
	u.AlphaHash = true
	u.ObjectID = 0x123456
	u.Triplanar = true
	out := u.Encode(buf[:])
	visY := binary.LittleEndian.Uint32(out[180:])
	if visY&(1<<17) == 0 {
		t.Errorf("Triplanar=true visibility.y = %#x, want bit 17 (0x20000) set", visY)
	}
	if visY&(1<<16) == 0 {
		t.Errorf("AlphaHash=true visibility.y = %#x, want bit 16 (0x10000) preserved", visY)
	}
	if visY&0xffff == 0 {
		t.Errorf("Fade=0.5 visibility.y = %#x, want low 16 dissolve bits preserved", visY)
	}
	if got := binary.LittleEndian.Uint32(out[184:]); got != u.ObjectID {
		t.Errorf("ObjectID in visibility.z = %#x, want %#x", got, u.ObjectID)
	}
	if got := binary.LittleEndian.Uint32(out[188:]); got != 0 {
		t.Errorf("visibility.w (DepthLayer f32 bits) = %#x, want 0 when DepthLayer is unset", got)
	}
	if got := readVec4(t, out, 192); got != [4]float32{10, 4, 0.25, -0.5} {
		t.Errorf("UVTransform with Triplanar=true encodes as %v, want [10 4 0.25 -0.5]", got)
	}
}

// TestPBRLightmapEncodesTextureUVTransform checks the material texture UV transform is written after the ambient fallback, a zero transform as identity, apart from the lightmap atlas transform.
func TestPBRLightmapEncodesTextureUVTransform(t *testing.T) {
	m := render3d.DefaultPBRLightmap()
	var buf [render3d.PBRLightmapUniformSize]byte
	if got := readVec4(t, m.EncodeUniform(buf[:]), 176); got != [4]float32{1, 1, 0, 0} {
		t.Errorf("zero TextureUVTransform encodes as %v, want identity [1 1 0 0]", got)
	}
	m.UVTransform = render3d.UVTransform{Scale: [2]float32{0.5, 0.5}, Offset: [2]float32{0.5, 0}}
	m.TextureUVTransform = render3d.UVTransform{Scale: [2]float32{10, 10}, Offset: [2]float32{0.25, 0}}
	out := m.EncodeUniform(buf[:])
	if got := readVec4(t, out, 128); got != [4]float32{0.5, 0.5, 0.5, 0} {
		t.Errorf("lightmap atlas transform encodes as %v, want [0.5 0.5 0.5 0]", got)
	}
	if got := readVec4(t, out, 176); got != [4]float32{10, 10, 0.25, 0} {
		t.Errorf("TextureUVTransform encodes as %v, want [10 10 0.25 0]", got)
	}
}
