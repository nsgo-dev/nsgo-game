package render3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestLTCTableAllTexelsPositiveDefiniteAndUBOBudget(t *testing.T) {
	if ClusterParamsUniformSize > 16384 {
		t.Fatalf("ClusterParamsUniformSize = %d exceeds WebGL2 16384-byte UBO limit", ClusterParamsUniformSize)
	}
	if ClusteredFallbackUniformSize > 16384 {
		t.Fatalf("ClusteredFallbackUniformSize = %d exceeds WebGL2 16384-byte UBO limit", ClusteredFallbackUniformSize)
	}
	tab := ltcTables()
	for y := range ltcLUTSize {
		for x := range ltcLUTSize {
			idx := y*ltcLUTSize + x
			c := tab.ltc1F32[idx]
			m00, m02, m20, m22 := c[0], c[1], c[2], c[3]
			if !(m00 > 0) || math.IsNaN(float64(m00)) || math.IsInf(float64(m00), 0) {
				t.Errorf("texel (%d,%d) invalid m00=%v", x, y, m00)
			}
			if !(m22 > 0) || math.IsNaN(float64(m22)) || math.IsInf(float64(m22), 0) {
				t.Errorf("texel (%d,%d) invalid m22=%v", x, y, m22)
			}
			det := m00*m22 - m02*m20
			if !(det > 0) || math.IsNaN(float64(det)) || math.IsInf(float64(det), 0) {
				t.Errorf("texel (%d,%d) non-positive det(Minv)=%v (m00=%v m02=%v m20=%v m22=%v)", x, y, det, m00, m02, m20, m22)
			}
			a, b := tab.ltc2F32[idx][0], tab.ltc2F32[idx][1]
			if !(a >= 0) || !(a <= 1) || !(b >= 0) || !(b <= 1) {
				t.Errorf("texel (%d,%d) out-of-range Fresnel amplitude (%v, %v)", x, y, a, b)
			}
		}
	}
}

func TestLTCEvaluateDiskVeryCloseLargeDisk(t *testing.T) {
	// Shading point very close to a huge overhead disk (d = 0.001, R = 10 -> d/R = 1e-4):
	// irradiance must approach the full-hemisphere limit 1.0, never drop to 0.
	got := ltcEvaluateDisk(math3d.Vec3{Z: 0.001}, math3d.Vec3{X: 10}, math3d.Vec3{Y: 10})
	if !(got >= 0.99) || !(got <= 1.001) {
		t.Errorf("ltcEvaluateDisk(d=0.001, R=10) = %v, want ~1.0", got)
	}
	// Even closer (d = 1e-6, R = 10 -> d/R = 1e-7, lamMax <= 1e-12): hits wide-angle fallback cleanly.
	gotUltra := ltcEvaluateDisk(math3d.Vec3{Z: 1e-6}, math3d.Vec3{X: 10}, math3d.Vec3{Y: 10})
	if !(gotUltra >= 0.99) || !(gotUltra <= 1.001) {
		t.Errorf("ltcEvaluateDisk(d=1e-6, R=10) = %v, want ~1.0", gotUltra)
	}
	// Very close large vertical disk (fills half of upper hemisphere) -> ~0.5.
	gotWall := ltcEvaluateDisk(math3d.Vec3{X: 1e-6}, math3d.Vec3{Y: 10}, math3d.Vec3{Z: 10})
	if !(math.Abs(float64(gotWall-0.5)) <= 0.02) {
		t.Errorf("ltcEvaluateDisk(vertical wall d=1e-6, R=10) = %v, want ~0.5", gotWall)
	}
}

func TestSpotCookieAtlasMipmappedByteAccounting(t *testing.T) {
	single := cookieAtlasTotalBytes(128, 64, 1)
	if want := uint64(128 * 64 * 4); single != want {
		t.Errorf("single mip bytes = %d, want %d", single, want)
	}
	mipLevels := tileMipLevels(32) // 6 levels: 32, 16, 8, 4, 2, 1
	mipped := cookieAtlasTotalBytes(128, 64, mipLevels)
	var want uint64
	for m := range mipLevels {
		want += uint64(max(uint32(128)>>m, 1)) * uint64(max(uint32(64)>>m, 1)) * 4
	}
	if mipped != want || mipped <= single {
		t.Errorf("mipmapped bytes = %d, want %d (> %d)", mipped, want, single)
	}
}
