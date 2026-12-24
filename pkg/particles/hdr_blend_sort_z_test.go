package particles_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func decodeInstanceQuad(buf []byte, stride, index int) (center, right, up math3d.Vec3, col core.Color) {
	s := buf[index*stride:]
	f := func(off int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(s[off:])) }
	center = math3d.Vec3{X: f(0), Y: f(4), Z: f(8)}
	right = math3d.Vec3{X: f(12), Y: f(16), Z: f(20)}
	up = math3d.Vec3{X: f(24), Y: f(28), Z: f(32)}
	col = core.Color(uint32(s[36])<<24 | uint32(s[37])<<16 | uint32(s[38])<<8 | uint32(s[39]))
	return
}

func TestBillboardHorizontalFixedVelocityAndStretchClamps(t *testing.T) {
	t.Run("horizontal normal stays parallel to axis for any camera angle", func(t *testing.T) {
		axis := math3d.Vec3{X: 0, Y: 1, Z: 0}
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Billboard:   particles.BillboardHorizontal,
			Axis:        axis,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			SizeMin:     2,
			SizeMax:     2,
			Seed:        7,
		})
		e.Burst(1)

		cameras := [][2]math3d.Vec3{
			{{X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
			{{X: 0, Y: 0, Z: 1}, {X: 0, Y: 1, Z: 0}},
			{{X: 0.707, Y: 0.5, Z: 0.5}, {X: -0.5, Y: 0.866, Z: 0}},
		}
		for i, cam := range cameras {
			raw := e.AppendInstances(nil, cam[0], cam[1])
			_, right, up, _ := decodeInstanceQuad(raw, particles.ParticleInstanceStride, 0)
			n := right.Cross(up).Norm()
			dot := math.Abs(float64(n.Dot(axis)))
			if !(math.Abs(dot-1.0) <= 1e-4) {
				t.Fatalf("camera %d: horizontal quad normal %v not parallel to axis %v (|dot|=%v)", i, n, axis, dot)
			}
		}
	})

	t.Run("fixed rotates with emitter in local space", func(t *testing.T) {
		rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Billboard:   particles.BillboardFixed,
			Axis:        math3d.Vec3{X: 0, Y: 0, Z: 1},
			Space:       particles.SpaceLocal,
			Rotation:    rot,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			SizeMin:     1,
			SizeMax:     1,
			Seed:        11,
		})
		e.Burst(1)
		raw := e.AppendInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
		_, right, up, _ := decodeInstanceQuad(raw, particles.ParticleInstanceStride, 0)
		n := right.Cross(up).Norm()
		want := math3d.Vec3{X: 1, Y: 0, Z: 0}
		if !(math.Abs(float64(n.Dot(want))-1.0) <= 1e-4) {
			t.Fatalf("fixed local quad normal = %v, want parallel to %v", n, want)
		}
	})

	t.Run("velocity aligns with velocity without stretching", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Billboard:     particles.BillboardVelocity,
			StretchFactor: 5, // must be ignored by BillboardVelocity
			LifetimeMin:   time.Second,
			LifetimeMax:   time.Second,
			SizeMin:       1.5,
			SizeMax:       1.5,
			Seed:          13,
		})
		e.Emit(1, particles.EmitParams3D{
			HasPosition: true,
			Position:    math3d.Vec3{},
			HasVelocity: true,
			Velocity:    math3d.Vec3{X: 30, Y: 40, Z: 0},
		})
		raw := e.AppendInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
		_, right, up, _ := decodeInstanceQuad(raw, particles.ParticleInstanceStride, 0)
		wantDir := math3d.Vec3{X: 0.6, Y: 0.8, Z: 0}
		if gotDir := up.Norm(); !(math.Abs(float64(gotDir.Dot(wantDir))-1.0) <= 1e-4) {
			t.Fatalf("velocity billboard up dir = %v, want %v", gotDir, wantDir)
		}
		if !(math.Abs(float64(up.Len()-1.5)) <= 1e-4) {
			t.Fatalf("velocity billboard length = %v, want size 1.5 (no stretch)", up.Len())
		}
		if !(math.Abs(float64(right.Len()-1.5)) <= 1e-4) {
			t.Fatalf("velocity billboard width = %v, want size 1.5", right.Len())
		}
	})

	t.Run("stretched respects stretchMin and stretchMax clamps", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Billboard:     particles.BillboardStretched,
			StretchFactor: 1.0,
			StretchMin:    2.0,
			StretchMax:    4.0,
			LifetimeMin:   time.Second,
			LifetimeMax:   time.Second,
			SizeMin:       0.5,
			SizeMax:       0.5,
			Seed:          17,
		})
		// Slow particle: raw length = 0.5 + 0.1*1.0 = 0.6 -> clamped up to 0.5*2.0 = 1.0.
		e.Emit(1, particles.EmitParams3D{
			HasVelocity: true,
			Velocity:    math3d.Vec3{X: 0.1, Y: 0, Z: 0},
		})
		// Fast particle: raw length = 0.5 + 100*1.0 = 100.5 -> clamped down to 0.5*4.0 = 2.0.
		e.Emit(1, particles.EmitParams3D{
			HasVelocity: true,
			Velocity:    math3d.Vec3{X: 100, Y: 0, Z: 0},
		})
		raw := e.AppendInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
		_, _, upSlow, _ := decodeInstanceQuad(raw, particles.ParticleInstanceStride, 0)
		_, _, upFast, _ := decodeInstanceQuad(raw, particles.ParticleInstanceStride, 1)
		if !(math.Abs(float64(upSlow.Len()-1.0)) <= 1e-4) {
			t.Fatalf("slow stretched length = %v, want 1.0 (size 0.5 * stretchMin 2.0)", upSlow.Len())
		}
		if !(math.Abs(float64(upFast.Len()-2.0)) <= 1e-4) {
			t.Fatalf("fast stretched length = %v, want 2.0 (size 0.5 * stretchMax 4.0)", upFast.Len())
		}

		// Verify Bounds() respects StretchMin and StretchMax.
		eSlow := particles.NewEmitter3D(particles.Emitter3DConfig{
			Billboard:     particles.BillboardStretched,
			StretchFactor: 0.01,
			StretchMin:    10.0,
			LifetimeMin:   time.Second,
			LifetimeMax:   time.Second,
			SizeMin:       1,
			SizeMax:       1,
			Seed:          19,
		})
		eSlow.Emit(1, particles.EmitParams3D{
			HasPosition: true,
			Position:    math3d.Vec3{},
			HasVelocity: true,
			Velocity:    math3d.Vec3{X: 0.1, Y: 0, Z: 0},
		})
		bSlow, ok := eSlow.Bounds()
		if !ok {
			t.Fatal("eSlow.Bounds() returned false")
		}
		// Unclamped radius would be ~0.5*(1+1.001)=1.0; StretchMin=10 gives 0.5*(1+10)=5.5.
		if !(bSlow.Max.X >= 5.0) {
			t.Fatalf("eSlow.Bounds().Max.X = %v, want >= 5.0 with StretchMin=10", bSlow.Max.X)
		}

		eFast := particles.NewEmitter3D(particles.Emitter3DConfig{
			Billboard:     particles.BillboardStretched,
			StretchFactor: 1.0,
			StretchMax:    2.0,
			LifetimeMin:   time.Second,
			LifetimeMax:   time.Second,
			SizeMin:       1,
			SizeMax:       1,
			Seed:          21,
		})
		eFast.Emit(1, particles.EmitParams3D{
			HasPosition: true,
			Position:    math3d.Vec3{},
			HasVelocity: true,
			Velocity:    math3d.Vec3{X: 1000, Y: 0, Z: 0},
		})
		bFast, ok := eFast.Bounds()
		if !ok {
			t.Fatal("eFast.Bounds() returned false")
		}
		// Unclamped radius would be ~500; StretchMax=2 clamps radius to 0.5*(1+2)=1.5.
		if !(bFast.Max.X <= 2.0) {
			t.Fatalf("eFast.Bounds().Max.X = %v, want <= 2.0 with StretchMax=2", bFast.Max.X)
		}
	})
}

func TestSortOldestAndYoungestFirstAcrossSwapRemovals(t *testing.T) {
	// Spawn 4 particles at distinct X coordinates (1, 2, 3, 4) with lifetimes such that
	// particle #2 (index 1) expires first and gets swap-removed with particle #4 (index 3),
	// scrambling storage order to [1, 4, 3].
	makeEmitter := func(mode particles.ParticleSortMode) *particles.Emitter3D {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Sort:        mode,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			Seed:        23,
		})
		e.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 1}, Lifetime: 2 * time.Second})
		e.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 2}, Lifetime: 100 * time.Millisecond})
		e.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 3}, Lifetime: 2 * time.Second})
		e.Emit(1, particles.EmitParams3D{HasPosition: true, Position: math3d.Vec3{X: 4}, Lifetime: 2 * time.Second})
		e.Step(200 * time.Millisecond) // expires X=2, swap-removes X=4 into slot 1
		if e.Count() != 3 {
			t.Fatalf("count after expiry = %d, want 3", e.Count())
		}
		return e
	}

	eOld := makeEmitter(particles.SortOldestFirst)
	eOld.SortParticles(math3d.Vec3{Z: 5}, math3d.Vec3{Z: -1})
	rawOld := eOld.AppendInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
	var xsOld []float32
	for i := range 3 {
		c, _, _, _ := decodeInstanceQuad(rawOld, particles.ParticleInstanceStride, i)
		xsOld = append(xsOld, c.X)
	}
	if xsOld[0] != 1 || xsOld[1] != 3 || xsOld[2] != 4 {
		t.Fatalf("oldestFirst X order = %v, want [1 3 4]", xsOld)
	}

	eYoung := makeEmitter(particles.SortYoungestFirst)
	eYoung.SortParticles(math3d.Vec3{Z: 5}, math3d.Vec3{Z: -1})
	rawYoung := eYoung.AppendInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
	var xsYoung []float32
	for i := range 3 {
		c, _, _, _ := decodeInstanceQuad(rawYoung, particles.ParticleInstanceStride, i)
		xsYoung = append(xsYoung, c.X)
	}
	if xsYoung[0] != 4 || xsYoung[1] != 3 || xsYoung[2] != 1 {
		t.Fatalf("youngestFirst X order = %v, want [4 3 1]", xsYoung)
	}
}

func TestHDRIntensityCurveAndTrail3DIntensity(t *testing.T) {
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Color:     core.RGB(0xff8000),
		Intensity: 4,
		IntensityCurve: particles.FloatCurve{
			{T: 0, Value: 1},
			{T: 1, Value: 0.25},
		},
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		Trail: &particles.Trail3DConfig{
			Mode:      particles.Trail3DRibbon,
			Lifetime:  time.Second,
			Width:     0.2,
			Color:     core.RGB(0x00ffff),
			Intensity: 3,
			IntensityCurve: particles.FloatCurve{
				{T: 0, Value: 1},
				{T: 1, Value: 0.5},
			},
		},
		Seed: 31,
	})
	e.Emit(1, particles.EmitParams3D{
		HasPosition: true,
		Position:    math3d.Vec3{X: 0, Y: 0, Z: 0},
		HasVelocity: true,
		Velocity:    math3d.Vec3{X: 2, Y: 0, Z: 0},
	})
	e.Step(500 * time.Millisecond)

	// At t=0.5, intensity = 4 * lerp(1, 0.25, 0.5) = 2.5.
	p := e.Particle(0)
	if !(math.Abs(float64(p.Intensity-2.5)) <= 1e-4) {
		t.Fatalf("Particle.Intensity at t=0.5 = %v, want 2.5", p.Intensity)
	}
	raw := e.AppendHDRInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
	if len(raw) != particles.ParticleHDRInstanceStride {
		t.Fatalf("HDR instance len = %d, want %d", len(raw), particles.ParticleHDRInstanceStride)
	}
	gotInten := math.Float32frombits(binary.LittleEndian.Uint32(raw[particles.ParticleInstanceIntensityOffset:]))
	if !(math.Abs(float64(gotInten-2.5)) <= 1e-4) {
		t.Fatalf("packed HDR intensity = %v, want 2.5", gotInten)
	}

	trailRaw := e.AppendTrailHDRVertices(nil, math3d.Vec3{Z: 5}, math3d.Vec3Right(), math3d.Vec3Up())
	if len(trailRaw) == 0 || len(trailRaw)%particles.Trail3DHDRVertexStride != 0 {
		t.Fatalf("HDR trail bytes = %d, want non-zero multiple of %d", len(trailRaw), particles.Trail3DHDRVertexStride)
	}
	maxTrailInten := float32(0)
	for off := 0; off < len(trailRaw); off += particles.Trail3DHDRVertexStride {
		v := math.Float32frombits(binary.LittleEndian.Uint32(trailRaw[off+36:]))
		maxTrailInten = max(maxTrailInten, v)
	}
	if !(maxTrailInten >= 2.0) {
		t.Fatalf("max trail HDR intensity = %v, want >= 2.0", maxTrailInten)
	}
}

func TestBlendStatesAndPipelineCompilation(t *testing.T) {
	if got := particles.BlendMultiply.BlendState(); got == nil || *got != *gpu.BlendMultiply() {
		t.Fatalf("BlendMultiply.BlendState() = %+v, want gpu.BlendMultiply()", got)
	}
	if got := particles.BlendOpaque.BlendState(); got == nil || *got != *gpu.BlendOpaque() {
		t.Fatalf("BlendOpaque.BlendState() = %+v, want gpu.BlendOpaque()", got)
	}

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	camLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "test camera layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex | gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
	})
	if err != nil {
		t.Fatalf("camLayout: %v", err)
	}
	t.Cleanup(func() { _ = camLayout.Close() })

	for _, blend := range []particles.ParticleBlendMode{
		particles.BlendAlpha, particles.BlendAdditive, particles.BlendPremultiplied, particles.BlendMultiply, particles.BlendOpaque,
	} {
		pipe, err := particles.NewParticlePipeline(nil, dev, particles.ParticlePipelineOptions{
			CameraLayout: camLayout,
			DepthFormat:  gpu.FormatDepth24Plus,
			DepthWrite:   blend == particles.BlendOpaque,
			Blend:        blend,
			AlphaCutoff:  0.5,
			HDR:          true,
		})
		if err != nil {
			t.Fatalf("NewParticlePipeline(%s, HDR, AlphaCutoff): %v", blend, err)
		}
		_ = pipe.Close()
	}

	meshPipe, err := particles.NewMeshParticlePipeline(nil, dev, particles.MeshParticlePipelineOptions{
		CameraLayout: camLayout,
		DepthFormat:  gpu.FormatDepth24Plus,
		DepthWrite:   true,
		Blend:        particles.BlendOpaque,
		AlphaCutoff:  0.5,
		HDR:          true,
	})
	if err != nil {
		t.Fatalf("NewMeshParticlePipeline(HDR, AlphaCutoff): %v", err)
	}
	_ = meshPipe.Close()

	trailPipe, err := particles.NewTrail3DPipeline(nil, dev, particles.Trail3DPipelineOptions{
		CameraLayout: camLayout,
		DepthFormat:  gpu.FormatDepth24Plus,
		Blend:        particles.BlendAdditive,
		AlphaCutoff:  0.25,
		HDR:          true,
	})
	if err != nil {
		t.Fatalf("NewTrail3DPipeline(HDR, AlphaCutoff): %v", err)
	}
	_ = trailPipe.Close()
}

func TestConfig3DAnd2DFormatRoundTripAndValidation(t *testing.T) {
	dwTrue := true
	cfg3d := particles.Emitter3DConfig{
		Billboard:     particles.BillboardHorizontal,
		Blend:         particles.BlendMultiply,
		AlphaCutoff:   0.5,
		DepthWrite:    &dwTrue,
		Sort:          particles.SortOldestFirst,
		SortPriority:  7,
		StretchFactor: 0.2,
		StretchMin:    1.2,
		StretchMax:    3.5,
		Axis:          math3d.Vec3{X: 0, Y: 1, Z: 0},
		Color:         core.RGB(0xff8000),
		Intensity:     4,
		IntensityCurve: particles.FloatCurve{
			{T: 0, Value: 1},
			{T: 1, Value: 0.5},
		},
		Trail: &particles.Trail3DConfig{
			Mode:      particles.Trail3DRibbon,
			Intensity: 2.5,
			IntensityCurve: particles.FloatCurve{
				{T: 0, Value: 1},
				{T: 1, Value: 0},
			},
		},
	}

	y1, err := particles.MarshalConfig3DYAML(cfg3d)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	parsed3d, err := particles.UnmarshalConfig3DYAML(y1)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v\n%s", err, y1)
	}
	y2, err := particles.MarshalConfig3DYAML(parsed3d)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML 2: %v", err)
	}
	if !bytes.Equal(y1, y2) {
		t.Fatalf("3D YAML round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", y1, y2)
	}
	if parsed3d.DepthWrite == nil || !*parsed3d.DepthWrite || parsed3d.SortPriority != 7 || parsed3d.Intensity != 4 || parsed3d.Trail == nil || parsed3d.Trail.Intensity != 2.5 {
		t.Fatalf("parsed 3D fields mismatch: %+v", parsed3d)
	}

	// Test invalid 3D enum/range values are rejected with a field error.
	bad3D := []struct {
		yaml  string
		field string
	}{
		{"version: 1\nbillboard: bogus\n", "billboard"},
		{"version: 1\nblend: bogus\n", "blend"},
		{"version: 1\nsort: bogus\n", "sort"},
		{"version: 1\nalphaCutoff: 1.5\n", "alphaCutoff"},
		{"version: 1\nintensity: -1\n", "intensity"},
		{"version: 1\nstretchMin: 3\nstretchMax: 1\n", "stretchMax"},
	}
	for _, tc := range bad3D {
		if _, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Fatalf("UnmarshalConfig3DYAML(%q) = %v, want error mentioning %q", tc.yaml, err, tc.field)
		}
	}

	// Test 2D drawOrder round-trip and rejection.
	cfg2d := particles.Config{
		Z:         10,
		DrawOrder: particles.DrawOrderYoungestFirst,
	}
	y2d1, err := particles.MarshalConfigYAML(cfg2d)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	parsed2d, err := particles.UnmarshalConfigYAML(y2d1)
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v\n%s", err, y2d1)
	}
	if parsed2d.DrawOrder != particles.DrawOrderYoungestFirst {
		t.Fatalf("parsed 2D DrawOrder = %v, want youngestFirst", parsed2d.DrawOrder)
	}
	y2d2, err := particles.MarshalConfigYAML(parsed2d)
	if err != nil || !bytes.Equal(y2d1, y2d2) {
		t.Fatalf("2D YAML round-trip mismatch (%v):\n%s\n---\n%s", err, y2d1, y2d2)
	}
	if _, err := particles.UnmarshalConfigYAML([]byte("version: 1\ndrawOrder: bogus\n")); err == nil || !strings.Contains(err.Error(), "drawOrder") {
		t.Fatalf("invalid drawOrder err = %v, want field error", err)
	}
}

func makeWhiteTestAtlas() *sprite.Atlas {
	return &sprite.Atlas{
		Image: core.ImageSource{URI: "test-white"},
		Frames: map[string]sprite.Frame{
			"dot": {Name: "dot", W: 8, H: 8, Width: 8, Height: 8},
		},
	}
}

func collectVertexColors(d *core.Drawing) []core.Color {
	var cols []core.Color
	for i := range d.Ops {
		if d.Ops[i].Kind == core.DrawVertices {
			verts := d.MeshVertices(&d.Ops[i])
			for j := 0; j+6 <= len(verts); j += 6 {
				cols = append(cols, verts[j].Color)
			}
		}
	}
	return cols
}

func TestSystemDrawAndEffectPlayerDrawSortByAscendingZ(t *testing.T) {
	atlas := makeWhiteTestAtlas()
	frame := atlas.Frames["dot"]
	red := core.Color(0xff0000ff)
	blue := core.Color(0x0000ffff)

	// Exact reproduction from #4575: red (Z: 10) registered before blue (Z: 0) -> red must draw last (on top).
	a := particles.NewEmitter(particles.Config{
		Z:           10,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		ColorCurve:  particles.ColorCurve{{T: 0, Color: red}},
		Seed:        1,
	})
	a.Atlas = atlas
	a.Frames = []sprite.Frame{frame}

	b := particles.NewEmitter(particles.Config{
		Z:           0,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		ColorCurve:  particles.ColorCurve{{T: 0, Color: blue}},
		Seed:        2,
	})
	b.Atlas = atlas
	b.Frames = []sprite.Frame{frame}

	var sys particles.System
	sys.Add(a)
	sys.Add(b)
	a.Burst(1)
	b.Burst(1)

	d := &core.Drawing{}
	sys.Draw(d)
	cols := collectVertexColors(d)
	if len(cols) != 2 || cols[0] != blue || cols[1] != red {
		t.Fatalf("System.Draw color order = %#x, want [blue(%#x), red(%#x)]", cols, blue, red)
	}

	// EffectPlayer.Draw with slot 0 at z: 10 (red) and slot 1 at z: 0 (blue) must draw blue first, red last.
	eff := &particles.Effect{
		Emitters: []particles.EffectEmitter{
			{Config: &particles.Config{
				Z:           10,
				Bursts:      []particles.Burst{{Time: 0, Count: 1}},
				LifetimeMin: time.Second,
				LifetimeMax: time.Second,
				ColorCurve:  particles.ColorCurve{{T: 0, Color: red}},
				FrameNames:  []string{"dot"},
				Seed:        1,
			}},
			{Config: &particles.Config{
				Z:           0,
				Bursts:      []particles.Burst{{Time: 0, Count: 1}},
				LifetimeMin: time.Second,
				LifetimeMax: time.Second,
				ColorCurve:  particles.ColorCurve{{T: 0, Color: blue}},
				FrameNames:  []string{"dot"},
				Seed:        2,
			}},
		},
	}
	player, err := particles.NewEffectPlayer(eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	if err := player.SetAtlas(atlas); err != nil {
		t.Fatalf("SetAtlas: %v", err)
	}
	player.Play(0, 0)
	player.Update(16 * time.Millisecond)

	de := &core.Drawing{}
	player.Draw(de)
	ecols := collectVertexColors(de)
	if len(ecols) != 2 || ecols[0] != blue || ecols[1] != red {
		t.Fatalf("EffectPlayer.Draw color order = %#x, want [blue(%#x), red(%#x)]", ecols, blue, red)
	}
}

func TestEmitter2DDrawOrderYoungestFirst(t *testing.T) {
	atlas := makeWhiteTestAtlas()
	frame := atlas.Frames["dot"]
	red := core.Color(0xff0000ff)
	green := core.Color(0x00ff00ff)

	e := particles.NewEmitter(particles.Config{
		DrawOrder:   particles.DrawOrderYoungestFirst,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		Seed:        5,
	})
	e.Atlas = atlas
	e.Frames = []sprite.Frame{frame}

	// Emit oldest (red), then youngest (green).
	e.Emit(1, particles.EmitParams{Color: red})
	e.Emit(1, particles.EmitParams{Color: green})

	d := &core.Drawing{}
	e.Draw(d)
	cols := collectVertexColors(d)
	if len(cols) != 2 || cols[0] != green || cols[1] != red {
		t.Fatalf("DrawOrderYoungestFirst order = %#x, want [green(%#x), red(%#x)]", cols, green, red)
	}
}
