package render3d

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestEncodeClusterLightGPUPointSpotUnchangedAndAreaLayout(t *testing.T) {
	if ClusterLightGPUSize != 160 {
		t.Fatalf("ClusterLightGPUSize = %d, want 160", ClusterLightGPUSize)
	}
	readF32 := func(b []byte, off int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(b[off:]))
	}
	readU32 := func(b []byte, off int) uint32 {
		return binary.LittleEndian.Uint32(b[off:])
	}

	// Point light keeps exact legacy encoding: kind=0, scale=0, offset=1, outer=0, inner=0, mask_pad.yzw=0.
	pt := NewPointClusterLight(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.Vec3{X: 0.4, Y: 0.5, Z: 0.6}, 7, 12)
	pt.LightMask = 0x5
	var buf [ClusterLightGPUSize]byte
	encodeClusterLightGPU(buf[:], pt, nil)
	if readF32(buf[:], 44) != 0 || readF32(buf[:], 48) != 0 || readF32(buf[:], 52) != 1 || readF32(buf[:], 56) != 0 || readF32(buf[:], 60) != 0 {
		t.Fatalf("point encoding changed: dir_kind.w=%v spot_params=(%v,%v,%v,%v)",
			readF32(buf[:], 44), readF32(buf[:], 48), readF32(buf[:], 52), readF32(buf[:], 56), readF32(buf[:], 60))
	}
	if readU32(buf[:], 64) != 0x5 || readU32(buf[:], 68) != 0 || readU32(buf[:], 72) != 0 || readU32(buf[:], 76) != 0 {
		t.Fatalf("point mask_pad changed: (%x,%x,%x,%x)", readU32(buf[:], 64), readU32(buf[:], 68), readU32(buf[:], 72), readU32(buf[:], 76))
	}

	// Spot light keeps exact legacy encoding including cone cosines in spot_params.zw.
	sp := NewSpotClusterLight(math3d.Vec3{X: -1, Y: 4, Z: 2}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1, Y: 0.8, Z: 0.2}, 9, 15, math3d.DegToRad(15), math3d.DegToRad(30))
	sp.LightMask = 0xa
	wantScale, wantOffset := sp.spotScaleOffset()
	encodeClusterLightGPU(buf[:], sp, nil)
	if readF32(buf[:], 44) != 1 || readF32(buf[:], 48) != wantScale || readF32(buf[:], 52) != wantOffset ||
		readF32(buf[:], 56) != sp.OuterConeCos || readF32(buf[:], 60) != sp.InnerConeCos {
		t.Fatalf("spot encoding changed: kind=%v spot_params=(%v,%v,%v,%v), want scale=%v offset=%v outer=%v inner=%v",
			readF32(buf[:], 44), readF32(buf[:], 48), readF32(buf[:], 52), readF32(buf[:], 56), readF32(buf[:], 60),
			wantScale, wantOffset, sp.OuterConeCos, sp.InnerConeCos)
	}
	if readU32(buf[:], 64) != 0xa || readU32(buf[:], 68) != 0 || readU32(buf[:], 72) != 0 || readU32(buf[:], 76) != 0 {
		t.Fatalf("spot mask_pad changed")
	}

	// Area light packs kind=2, right.xyz + halfWidth in spot_params, and halfHeight bits in mask_pad.y.
	al := NewAreaClusterLight(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3{X: 1, Y: 0.9, Z: 0.8}, 20, 14, 3.0, 1.5)
	al.LightMask = 0x3
	encodeClusterLightGPU(buf[:], al, nil)
	if readF32(buf[:], 44) != 2 {
		t.Fatalf("area kind = %v, want 2", readF32(buf[:], 44))
	}
	if readF32(buf[:], 48) != 1 || readF32(buf[:], 52) != 0 || readF32(buf[:], 56) != 0 || readF32(buf[:], 60) != 1.5 {
		t.Fatalf("area spot_params = (%v,%v,%v,%v), want (1,0,0,1.5)",
			readF32(buf[:], 48), readF32(buf[:], 52), readF32(buf[:], 56), readF32(buf[:], 60))
	}
	if readU32(buf[:], 64) != 0x3 || readF32(buf[:], 68) != 0.75 || readU32(buf[:], 72) != 0 || readU32(buf[:], 76) != 0 {
		t.Fatalf("area mask_pad = (%x, halfH=%v, %x, %x), want (3, 0.75, 0, 0)",
			readU32(buf[:], 64), readF32(buf[:], 68), readU32(buf[:], 72), readU32(buf[:], 76))
	}
}
