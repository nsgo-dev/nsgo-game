package render3d

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func BenchmarkPass8_ProbeIBLUniformEncode_1000(b *testing.B) {
	u := ProbeIBLUniform{
		Intensity:           1.0,
		SkyWeight:           0.8,
		SkyMaxLOD:           5.0,
		SkyRotation:         math3d.QuatFromAxisAngle(math3d.Vec3{X: 0, Y: 1, Z: 0}, 0.5),
		Probe0Weight:        0.5,
		Probe0BoxProjection: true,
		Probe0Shape:         ReflectionProbeBox,
		Probe1Weight:        0.3,
		Probe1BoxProjection: true,
		Probe1Shape:         ReflectionProbeSphere,
	}
	var dst [ProbeIBLUniformSize]byte
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for range 1000 {
			_ = u.Encode(dst[:])
		}
	}
}
