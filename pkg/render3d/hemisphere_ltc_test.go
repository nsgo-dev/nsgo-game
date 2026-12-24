package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestHemisphereLightValidationAndEvaluation(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	h := render3d.HemisphereLight{
		SkyColor:    math3d.Vec3{X: 0.2, Y: 0.5, Z: 1.0},
		GroundColor: math3d.Vec3{X: 0.6, Y: 0.3, Z: 0.1},
		Intensity:   0.8,
	}
	if err := h.Validate(); err != nil {
		t.Fatalf("valid HemisphereLight failed: %v", err)
	}
	if up := h.EffectiveUp(); !up.ApproxEqual(math3d.Vec3{Y: 1}, 1e-6) {
		t.Fatalf("zero Up defaulted to %v, want (0, 1, 0)", up)
	}

	// +Up -> SkyColor * Intensity, -Up -> GroundColor * Intensity, horizon -> exact average.
	gotSky := h.Evaluate(math3d.Vec3{Y: 1})
	wantSky := h.SkyColor.Scale(h.Intensity)
	if !gotSky.ApproxEqual(wantSky, 1e-5) {
		t.Errorf("Evaluate(+Up) = %v, want %v", gotSky, wantSky)
	}
	gotGround := h.Evaluate(math3d.Vec3{Y: -1})
	wantGround := h.GroundColor.Scale(h.Intensity)
	if !gotGround.ApproxEqual(wantGround, 1e-5) {
		t.Errorf("Evaluate(-Up) = %v, want %v", gotGround, wantGround)
	}
	gotHorizon := h.Evaluate(math3d.Vec3{X: 1})
	wantHorizon := h.SkyColor.Add(h.GroundColor).Scale(0.5 * h.Intensity)
	if !gotHorizon.ApproxEqual(wantHorizon, 1e-5) {
		t.Errorf("Evaluate(horizon) = %v, want %v", gotHorizon, wantHorizon)
	}

	// Custom tilted Up axis.
	tilted := h
	tilted.Up = math3d.Vec3{X: 3, Y: 4, Z: 0}
	if !tilted.Evaluate(math3d.Vec3{X: 0.6, Y: 0.8, Z: 0}).ApproxEqual(wantSky, 1e-5) {
		t.Errorf("tilted Evaluate(+Up) mismatch")
	}
	if !tilted.Evaluate(math3d.Vec3{X: -0.6, Y: -0.8, Z: 0}).ApproxEqual(wantGround, 1e-5) {
		t.Errorf("tilted Evaluate(-Up) mismatch")
	}

	// Zero intensity and zero normal guards.
	zeroH := h
	zeroH.Intensity = 0
	if got := zeroH.Evaluate(math3d.Vec3{Y: 1}); got != (math3d.Vec3{}) {
		t.Errorf("zero intensity Evaluate = %v, want 0", got)
	}
	if got := h.Evaluate(math3d.Vec3{}); !got.ApproxEqual(wantHorizon, 1e-5) {
		t.Errorf("zero normal Evaluate = %v, want horizon %v", got, wantHorizon)
	}

	// Validation rejects NaN, Inf, negative colors, negative intensity.
	bad := []struct {
		name string
		edit func(*render3d.HemisphereLight)
	}{
		{"neg_sky", func(l *render3d.HemisphereLight) { l.SkyColor.X = -0.1 }},
		{"nan_sky", func(l *render3d.HemisphereLight) { l.SkyColor.Y = nan }},
		{"neg_ground", func(l *render3d.HemisphereLight) { l.GroundColor.Z = -0.01 }},
		{"inf_up", func(l *render3d.HemisphereLight) { l.Up.X = inf }},
		{"neg_intensity", func(l *render3d.HemisphereLight) { l.Intensity = -0.5 }},
		{"nan_intensity", func(l *render3d.HemisphereLight) { l.Intensity = nan }},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			l := h
			tc.edit(&l)
			if err := l.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
				t.Fatalf("Validate = %v, want ErrInvalidLight", err)
			}
			rig := render3d.LightRig{Hemisphere: l}
			if err := rig.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
				t.Fatalf("LightRig.Validate = %v, want ErrInvalidLight", err)
			}
		})
	}
}

func TestHemisphereLightGPUAndCPUParity(t *testing.T) {
	const (
		viewW = 64
		viewH = 64
		near  = float32(0.1)
		far   = float32(40)
	)
	mat := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.85, Y: 0.8, Z: 0.75},
		Metallic:  0.1,
		Roughness: 0.6,
	}
	rigs := []struct {
		name string
		rig  render3d.LightRig
	}{
		{
			name: "default_up",
			rig: render3d.LightRig{
				Hemisphere: render3d.HemisphereLight{
					SkyColor:    math3d.Vec3{X: 0.15, Y: 0.45, Z: 0.95},
					GroundColor: math3d.Vec3{X: 0.8, Y: 0.35, Z: 0.08},
					Intensity:   0.9,
				},
			},
		},
		{
			name: "tilted_up",
			rig: render3d.LightRig{
				Hemisphere: render3d.HemisphereLight{
					SkyColor:    math3d.Vec3{X: 0.2, Y: 0.9, Z: 0.3},
					GroundColor: math3d.Vec3{X: 0.9, Y: 0.15, Z: 0.5},
					Up:          math3d.Vec3{X: 1, Y: 1, Z: 0},
					Intensity:   0.75,
				},
			},
		},
	}
	normals := []struct {
		name string
		n    math3d.Vec3
	}{
		{"plus_y", math3d.Vec3{Y: 1}},
		{"minus_y", math3d.Vec3{Y: -1}},
		{"horizon_x", math3d.Vec3{X: 1}},
		{"tilted_45", math3d.Vec3{X: 1, Y: 1, Z: 0}.Norm()},
	}

	for _, fallback := range []bool{false, true} {
		mode := "clustered"
		if fallback {
			mode = "fallback"
		}
		t.Run(mode, func(t *testing.T) {
			cfg := render3d.DefaultClusterConfig()
			cfg.ForceFallback = fallback
			sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()
			sys, err := render3d.NewClusteredLightSystem(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewClusteredLightSystem: %v", err)
			}
			t.Cleanup(func() { _ = sys.Close() })
			g := newClusterTestGPU(t, nil, dev, sys)

			for _, rc := range rigs {
				for _, nc := range normals {
					n := nc.n.Norm()
					ref := math3d.Vec3{Z: 1}
					if math.Abs(float64(n.Z)) > 0.9 {
						ref = math3d.Vec3{X: 1}
					}
					tangent := ref.Cross(n).Norm()
					eye := n.Scale(1.6).Add(tangent.Scale(0.3))
					camUp := tangent.Cross(eye).Norm()
					cam := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(35), 1, near, far)
					cam.LookAt(math3d.Vec3Zero(), camUp)

					mesh, err := render3d.UploadMesh(nil, dev, areaTestQuadMesh(math3d.Vec3Zero(), n, 0.35), render3d.MeshUpload{})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
					clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rc.rig, nil)
					g.cam.WriteCamera(cam)
					g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
					img := clusterTestRenderSoftware(t, sr, g, sys, mesh)
					_ = mesh.Close()

					wantLin := render3d.ShadePoint(math3d.Vec3Zero(), n, eye, mat, rc.rig)
					wantCluster := render3d.ShadeClusteredPoint(math3d.Vec3Zero(), n, eye, mat, rc.rig, nil)
					if !wantLin.ApproxEqual(wantCluster, 1e-6) {
						t.Fatalf("%s/%s: ShadePoint %v != ShadeClusteredPoint %v", rc.name, nc.name, wantLin, wantCluster)
					}
					want := clusterTestSRGB(wantLin)
					clusterTestAssertPixelNear(t, img, viewW/2, viewH/2, want, 2, rc.name+"/"+nc.name)
				}
			}
		})
	}
}

// mcRectGGXReference evaluates the exact reference GGX specular + Lambertian diffuse integral
// over a one-sided rectangular emitter using Heitz VNDF importance sampling (16,384 deterministic
// Halton samples) for specular and analytical solid-angle form factor for diffuse.
func mcRectGGXReference(worldPos, normal, viewDir math3d.Vec3, mat render3d.PBRMaterial, l render3d.ClusterLight) math3d.Vec3 {
	n := normal.Norm()
	v := viewDir.Norm()
	ndotv := float64(n.Dot(v))
	if ndotv <= 1e-5 {
		return math3d.Vec3{}
	}
	dir := l.Direction.Norm()
	right := l.Right.Norm()
	up := right.Cross(dir).Norm()
	if worldPos.Sub(l.Position).Dot(dir) <= 0 {
		return math3d.Vec3{}
	}
	area := float64(4 * l.HalfWidth * l.HalfHeight)
	radiance := float64(l.Intensity) / area
	if l.Range > 0 {
		// Match area light distance attenuation at closest point on rectangle.
		rel := worldPos.Sub(l.Position)
		cu := math.Max(float64(-l.HalfWidth), math.Min(float64(l.HalfWidth), float64(rel.Dot(right))))
		cv := math.Max(float64(-l.HalfHeight), math.Min(float64(l.HalfHeight), float64(rel.Dot(up))))
		closest := l.Position.Add(right.Scale(float32(cu))).Add(up.Scale(float32(cv)))
		d := closest.Sub(worldPos)
		dSq := d.Dot(d)
		ratio := dSq / (l.Range * l.Range)
		win := float32(math.Max(0, 1-float64(ratio*ratio)))
		radiance *= float64(win * win)
	}
	if radiance <= 0 {
		return math3d.Vec3{}
	}

	// Build shading tangent basis aligned with V projection onto tangent plane.
	t1 := v.Sub(n.Scale(float32(ndotv)))
	if t1.LenSq() > 1e-12 {
		t1 = t1.Norm()
	} else {
		ref := math3d.Vec3{X: 1}
		if math.Abs(float64(n.X)) > 0.9 {
			ref = math3d.Vec3{Z: 1}
		}
		t1 = ref.Cross(n).Norm()
	}
	t2 := n.Cross(t1)

	r := math.Max(0.045, math.Min(1.0, float64(mat.Roughness)))
	alpha := r * r
	a2 := alpha * alpha
	vlx := float64(v.Dot(t1))
	vly := float64(v.Dot(t2))
	vlz := ndotv

	// Specular VNDF integration.
	halton := func(i, base int) float64 {
		f, res := 1.0, 0.0
		for i > 0 {
			f /= float64(base)
			res += f * float64(i%base)
			i /= base
		}
		return res
	}
	// Stretch V for VNDF sampling.
	vhx, vhy, vhz := alpha*vlx, alpha*vly, vlz
	vhLen := math.Sqrt(vhx*vhx + vhy*vhy + vhz*vhz)
	vhx /= vhLen
	vhy /= vhLen
	vhz /= vhLen
	lensq := vhx*vhx + vhy*vhy
	t1x, t1y := 1.0, 0.0
	if lensq > 1e-12 {
		inv := 1.0 / math.Sqrt(lensq)
		t1x, t1y = -vhy*inv, vhx*inv
	}
	t2x, t2y, t2z := -vhz*t1y, vhz*t1x, vhx*t1y-vhy*t1x

	const samples = 16384
	var specSumA, specSumB float64
	for i := 1; i <= samples; i++ {
		u1 := math.Max(1e-7, math.Min(1-1e-7, halton(i, 2)))
		u2 := math.Max(1e-7, math.Min(1-1e-7, halton(i, 3)))
		rad := math.Sqrt(u1)
		phi := 2 * math.Pi * u2
		px := rad * math.Cos(phi)
		py := rad * math.Sin(phi)
		s := 0.5 * (1 + vhz)
		py = (1-s)*math.Sqrt(math.Max(0, 1-px*px)) + s*py
		pz := math.Sqrt(math.Max(0, 1-px*px-py*py))
		nhx := px*t1x + py*t2x + pz*vhx
		nhy := px*t1y + py*t2y + pz*vhy
		nhz := py*t2z + pz*vhz
		hx, hy, hz := alpha*nhx, alpha*nhy, math.Max(0, nhz)
		hLen := math.Sqrt(hx*hx + hy*hy + hz*hz)
		if hLen <= 1e-12 {
			continue
		}
		hx /= hLen
		hy /= hLen
		hz /= hLen
		vdoth := vlx*hx + vly*hy + vlz*hz
		if vdoth <= 0 {
			continue
		}
		lx := 2*vdoth*hx - vlx
		ly := 2*vdoth*hy - vly
		lz := 2*vdoth*hz - vlz
		if lz <= 1e-7 {
			continue
		}
		// Ray-plane intersection with rectangle in world space.
		lWorld := t1.Scale(float32(lx)).Add(t2.Scale(float32(ly))).Add(n.Scale(float32(lz)))
		denom := float64(lWorld.Dot(dir))
		if denom >= -1e-6 {
			continue
		}
		tHit := float64(l.Position.Sub(worldPos).Dot(dir)) / denom
		if tHit <= 0 {
			continue
		}
		hit := worldPos.Add(lWorld.Scale(float32(tHit))).Sub(l.Position)
		if math.Abs(float64(hit.Dot(right))) > float64(l.HalfWidth) || math.Abs(float64(hit.Dot(up))) > float64(l.HalfHeight) {
			continue
		}
		// Weight = G2 / G1_V for height-correlated Smith-GGX.
		lamV := 0.5 * (-1 + math.Sqrt(1+a2*(1-vlz*vlz)/(vlz*vlz)))
		lamL := 0.5 * (-1 + math.Sqrt(1+a2*(1-lz*lz)/(lz*lz)))
		w := (1 + lamV) / (1 + lamV + lamL)
		fc := math.Pow(1-math.Min(1, math.Max(0, vdoth)), 5)
		specSumA += w * (1 - fc)
		specSumB += w * fc
	}
	specA := specSumA / samples
	specB := specSumB / samples

	// Diffuse reference via 32x32 stratified area quadrature over the rectangle, matching
	// EvaluatePBR's energy-conserving (1 - F(V, H)) * (1 - metallic) * baseColor / pi term.
	f0 := math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.04}.Lerp(mat.BaseColor, mat.Metallic)
	kd := mat.BaseColor.Scale(1 - mat.Metallic)
	const gridQ = 32
	dA := area / float64(gridQ*gridQ)
	var diffSum math3d.Vec3
	for iy := range gridQ {
		fv := (float64(iy)+0.5)/float64(gridQ)*2 - 1
		for ix := range gridQ {
			fu := (float64(ix)+0.5)/float64(gridQ)*2 - 1
			pt := l.Position.Add(right.Scale(float32(fu) * l.HalfWidth)).Add(up.Scale(float32(fv) * l.HalfHeight))
			toPt := pt.Sub(worldPos)
			d2 := float64(toPt.LenSq())
			if d2 <= 1e-10 {
				continue
			}
			dLen := math.Sqrt(d2)
			lDir := toPt.Scale(float32(1.0 / dLen))
			ndotl := float64(n.Dot(lDir))
			edotl := float64(-lDir.Dot(dir))
			if ndotl <= 0 || edotl <= 0 {
				continue
			}
			hVec := v.Add(lDir)
			var vdoth float64
			if hl2 := hVec.LenSq(); hl2 > 1e-10 {
				vdoth = math.Max(0, float64(v.Dot(hVec))/math.Sqrt(float64(hl2)))
			}
			fc := math.Pow(math.Max(0, 1-vdoth), 5)
			w := (ndotl * edotl / d2) * dA / math.Pi
			diffSum.X += float32((1 - (float64(f0.X) + (1-float64(f0.X))*fc)) * float64(kd.X) * w)
			diffSum.Y += float32((1 - (float64(f0.Y) + (1-float64(f0.Y))*fc)) * float64(kd.Y) * w)
			diffSum.Z += float32((1 - (float64(f0.Z) + (1-float64(f0.Z))*fc)) * float64(kd.Z) * w)
		}
	}
	diff := diffSum
	spec := math3d.Vec3{
		X: float32(float64(f0.X)*specA + specB),
		Y: float32(float64(f0.Y)*specA + specB),
		Z: float32(float64(f0.Z)*specA + specB),
	}
	total := diff.Add(spec).Scale(float32(radiance))
	return math3d.Vec3{
		X: total.X * l.Color.X,
		Y: total.Y * l.Color.Y,
		Z: total.Z * l.Color.Z,
	}
}

func TestLTCRectAreaLightMatchesMonteCarloGGXAndGPU(t *testing.T) {
	const (
		viewW = 64
		viewH = 64
		near  = float32(0.1)
		far   = float32(40)
	)
	// Overhead 2.4 x 1.2 rectangular area light emitting downward (-Y).
	area := render3d.NewAreaClusterLight(
		math3d.Vec3{X: 0, Y: 2.0, Z: 0},
		math3d.Vec3{Y: -1},
		math3d.Vec3{X: 1},
		math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.9},
		12, 30, 2.4, 1.2,
	)
	lights := []render3d.ClusterLight{area}
	rig := render3d.LightRig{}

	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.DefaultClusterConfig())
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	t.Cleanup(func() { _ = sys.Close() })
	g := newClusterTestGPU(t, nil, dev, sys)

	cases := []struct {
		name      string
		pos       math3d.Vec3
		eye       math3d.Vec3
		roughness float32
		metallic  float32
		maxRelErr float64
	}{
		{"r0045_metal_center", math3d.Vec3{X: 0, Y: 0, Z: 0.2}, math3d.Vec3{X: 0, Y: 1.8, Z: 0.4}, 0.045, 1.0, 0.06},
		{"r025_metal_angle", math3d.Vec3{X: 0.3, Y: 0, Z: 0.5}, math3d.Vec3{X: 0.3, Y: 1.2, Z: 1.7}, 0.25, 1.0, 0.06},
		{"r050_dielectric", math3d.Vec3{X: -0.2, Y: 0, Z: 0.4}, math3d.Vec3{X: -0.2, Y: 1.4, Z: 1.8}, 0.5, 0.0, 0.06},
		{"r090_metal_broad", math3d.Vec3{X: 0, Y: 0, Z: 0.3}, math3d.Vec3{X: 0.2, Y: 1.5, Z: 1.5}, 0.9, 1.0, 0.08},
		{"grazing_72deg_r025", math3d.Vec3{X: 0, Y: 0, Z: 6.0}, math3d.Vec3{X: 0, Y: 0.9, Z: 8.7}, 0.25, 1.0, 0.08},
		{"grazing_72deg_r050", math3d.Vec3{X: 0, Y: 0, Z: 6.0}, math3d.Vec3{X: 0, Y: 0.9, Z: 8.7}, 0.5, 1.0, 0.08},
	}

	n := math3d.Vec3Up()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mat := render3d.PBRMaterial{
				BaseColor: math3d.Vec3{X: 0.85, Y: 0.82, Z: 0.78},
				Metallic:  tc.metallic,
				Roughness: tc.roughness,
			}
			viewDir := tc.eye.Sub(tc.pos)
			mc := mcRectGGXReference(tc.pos, n, viewDir, mat, area)
			cpu := render3d.ShadeClusteredPoint(tc.pos, n, viewDir, mat, rig, lights)

			mcLuma := float64(0.2126*mc.X + 0.7152*mc.Y + 0.0722*mc.Z)
			cpuLuma := float64(0.2126*cpu.X + 0.7152*cpu.Y + 0.0722*cpu.Z)
			if !(mcLuma >= 0.01) {
				t.Fatalf("reference radiance too dim (%v) for meaningful comparison", mc)
			}
			relErr := math.Abs(cpuLuma-mcLuma) / mcLuma
			if !(relErr <= tc.maxRelErr) {
				t.Errorf("LTC CPU luma=%.4f vs MC GGX ref=%.4f (relErr=%.3f > %.3f)", cpuLuma, mcLuma, relErr, tc.maxRelErr)
			}

			// Verify live GPU matches CPU LTC shading at the exact center-pixel (32.5, 32.5) world point.
			cam := scene3d.NewPerspectiveCamera(tc.eye, math3d.DegToRad(35), 1, near, far)
			cam.LookAt(tc.pos, math3d.Vec3Up())
			mesh, err := render3d.UploadMesh(nil, dev, areaTestQuadMesh(tc.pos, n, 0.4), render3d.MeshUpload{})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, lights)
			g.cam.WriteCamera(cam)
			g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
			img := clusterTestRenderSoftware(t, sr, g, sys, mesh)
			_ = mesh.Close()

			samplePos := tc.pos
			if exact, ok := clusterTestWorldPointAtPixel(cam, float32(viewW/2), float32(viewH/2), viewW, viewH); ok {
				samplePos = exact
			}
			want := clusterTestSRGB(render3d.ShadeClusteredPoint(samplePos, n, tc.eye.Sub(samplePos), mat, rig, lights))
			clusterTestAssertPixelNear(t, img, viewW/2, viewH/2, want, 3, tc.name)
		})
	}
}

func TestAreaLightDiskCircularSymmetryAndGPUParity(t *testing.T) {
	const (
		viewW = 96
		viewH = 96
		near  = float32(0.1)
		far   = float32(40)
	)
	// Overhead circular disk (diameter 2.4) vs square rect (2.4 x 2.4) viewed straight down on a glossy metal floor.
	glossyMetal := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9},
		Metallic:  1.0,
		Roughness: 0.12,
	}
	diskArea, err := render3d.ClusterLightFromArea(render3d.AreaLight{
		Position:  math3d.Vec3{X: 0, Y: 1.2, Z: 0},
		Direction: math3d.Vec3{Y: -1},
		Right:     math3d.Vec3{X: 1},
		Width:     2.4,
		Height:    2.4,
		Shape:     render3d.AreaShapeDisk,
		Color:     math3d.Vec3One(),
		Intensity: 8,
		Range:     20,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromArea(disk): %v", err)
	}
	rectArea := render3d.NewAreaClusterLight(
		math3d.Vec3{X: 0, Y: 1.2, Z: 0},
		math3d.Vec3{Y: -1},
		math3d.Vec3{X: 1},
		math3d.Vec3One(),
		8, 20, 2.4, 2.4,
	)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4.5, Z: 0.001}, math3d.DegToRad(45), 1, near, far)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	rig := render3d.LightRig{}

	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.DefaultClusterConfig())
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	t.Cleanup(func() { _ = sys.Close() })
	floor, err := render3d.UploadMesh(nil, dev, clusterTestFloorMesh(8), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = floor.Close() })
	g := newClusterTestGPU(t, nil, dev, sys)
	g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), glossyMetal))
	g.cam.WriteCamera(cam)

	renderLights := func(lights []render3d.ClusterLight) *image.RGBA {
		clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, lights)
		return clusterTestRenderSoftware(t, sr, g, sys, floor)
	}

	diskImg := renderLights([]render3d.ClusterLight{diskArea})
	rectImg := renderLights([]render3d.ClusterLight{rectArea})

	// Probe ring at radius r = 1.08 on the floor (just near disk rim R=1.2, well inside rect corner sqrt(2)*1.2=1.70).
	// On a circular disk, axis points (+r,0) and (0,+r) must match diagonal (+r/sqrt2, +r/sqrt2) within tight tolerance.
	// On a square rect, the diagonal extends toward the corner and is visibly brighter than the axis edge.
	probePixel := func(img *image.RGBA, world math3d.Vec3) uint8 {
		scr, _, vis := cam.WorldToScreen(world, viewW, viewH)
		if !vis {
			t.Fatalf("probe %v off-screen", world)
		}
		return img.RGBAAt(int(scr.X), int(scr.Y)).R
	}
	const ringR = float32(1.05)
	diag := ringR / float32(math.Sqrt2)
	diskAxis := probePixel(diskImg, math3d.Vec3{X: ringR})
	diskAxisZ := probePixel(diskImg, math3d.Vec3{Z: ringR})
	diskDiag := probePixel(diskImg, math3d.Vec3{X: diag, Z: diag})
	rectAxis := probePixel(rectImg, math3d.Vec3{X: ringR})
	rectDiag := probePixel(rectImg, math3d.Vec3{X: diag, Z: diag})

	if diff := math.Abs(float64(diskAxis) - float64(diskDiag)); !(diff <= 8) {
		t.Errorf("disk highlight not rotationally symmetric at r=%v: axisX=%d axisZ=%d diag=%d", ringR, diskAxis, diskAxisZ, diskDiag)
	}
	if diff := math.Abs(float64(diskAxis) - float64(diskAxisZ)); !(diff <= 6) {
		t.Errorf("disk highlight X vs Z asymmetry: axisX=%d axisZ=%d", diskAxis, diskAxisZ)
	}
	// Rect corner is significantly brighter along the diagonal than the circular disk at the same radius.
	if int(rectDiag)-int(rectAxis) <= 12 {
		t.Errorf("expected square rect diagonal (%d) > axis (%d) by >12 (disk axis=%d diag=%d)", rectDiag, rectAxis, diskAxis, diskDiag)
	}

	// Verify GPU vs CPU parity for elliptical disk (including grazing/horizon-clipped normal).
	ellipseArea, err := render3d.ClusterLightFromArea(render3d.AreaLight{
		Position:  math3d.Vec3{X: 0, Y: 1.5, Z: 0},
		Direction: math3d.Vec3{Y: -1},
		Right:     math3d.Vec3{X: 1},
		Width:     3.0,
		Height:    1.0,
		Shape:     render3d.AreaShapeDisk,
		Color:     math3d.Vec3{X: 1.0, Y: 0.85, Z: 0.6},
		Intensity: 14,
		Range:     20,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromArea(ellipse): %v", err)
	}
	for _, tc := range []struct {
		name string
		pos  math3d.Vec3
		n    math3d.Vec3
		mat  render3d.PBRMaterial
	}{
		{"ellipse_facing", math3d.Vec3{X: 0.3, Y: 0, Z: 0.2}, math3d.Vec3Up(), render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Metallic: 0.5, Roughness: 0.3}},
		{"ellipse_clipped", math3d.Vec3{X: 0.2, Y: 1.2, Z: 0.1}, math3d.Vec3{X: 0.7, Y: 0.3, Z: 0.64}.Norm(), render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Metallic: 0, Roughness: 0.5}},
	} {
		n := tc.n.Norm()
		ref := math3d.Vec3{Z: 1}
		if math.Abs(float64(n.Z)) > 0.9 {
			ref = math3d.Vec3{X: 1}
		}
		tangent := ref.Cross(n).Norm()
		eye := tc.pos.Add(n.Scale(1.6)).Add(tangent.Scale(0.5))
		camUp := tangent.Cross(eye.Sub(tc.pos)).Norm()
		c := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(35), 1, near, far)
		c.LookAt(tc.pos, camUp)
		mesh, err := render3d.UploadMesh(nil, dev, areaTestQuadMesh(tc.pos, n, 0.25), render3d.MeshUpload{})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		clusterTestUpdate(t, sys, dev, c, viewW, viewH, rig, []render3d.ClusterLight{ellipseArea})
		g.cam.WriteCamera(c)
		g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), tc.mat))
		img := clusterTestRenderSoftware(t, sr, g, sys, mesh)
		_ = mesh.Close()
		want := clusterTestSRGB(render3d.ShadeClusteredPoint(tc.pos, n, eye.Sub(tc.pos), tc.mat, rig, []render3d.ClusterLight{ellipseArea}))
		clusterTestAssertPixelNear(t, img, viewW/2, viewH/2, want, 3, tc.name)
	}
}

func TestAreaLightTubeAndSphereGPUParityAndShapes(t *testing.T) {
	const (
		viewW = 96
		viewH = 96
		near  = float32(0.1)
		far   = float32(40)
	)
	// Far-field energy sanity check: tiny sphere matches PointLight isotropically from +Y, -Y, +X.
	tinySphere, err := render3d.ClusterLightFromArea(render3d.AreaLight{
		Position:  math3d.Vec3{Y: 5},
		Width:     0.02,
		Shape:     render3d.AreaShapeSphere,
		Color:     math3d.Vec3{X: 1, Y: 0.9, Z: 0.8},
		Intensity: 20,
		Range:     40,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromArea(tinySphere): %v", err)
	}
	pt := render3d.NewPointClusterLight(math3d.Vec3{Y: 5}, math3d.Vec3{X: 1, Y: 0.9, Z: 0.8}, 20, 40)
	diffMat := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1.0}
	for _, probe := range []struct {
		name string
		pos  math3d.Vec3
		n    math3d.Vec3
	}{
		{"below", math3d.Vec3{Y: 0}, math3d.Vec3{Y: 1}},
		{"above", math3d.Vec3{Y: 10}, math3d.Vec3{Y: -1}},
		{"side", math3d.Vec3{X: 5, Y: 5}, math3d.Vec3{X: -1}},
	} {
		got := render3d.ShadeClusteredPoint(probe.pos, probe.n, probe.n, diffMat, render3d.LightRig{}, []render3d.ClusterLight{tinySphere})
		want := render3d.ShadeClusteredPoint(probe.pos, probe.n, probe.n, diffMat, render3d.LightRig{}, []render3d.ClusterLight{pt})
		if rel := math.Abs(float64(got.X-want.X)) / math.Max(float64(want.X), 1e-6); !(rel <= 0.02) {
			t.Errorf("tinySphere %s: got=%v want=%v (relErr=%.4f)", probe.name, got, want, rel)
		}
	}

	// Render a long tube (3.0 x 0.2 along X) and a sphere (diameter 0.8) onto a glossy floor.
	tubeLight, err := render3d.ClusterLightFromArea(render3d.AreaLight{
		Position:  math3d.Vec3{X: 0, Y: 1.5, Z: 0},
		Right:     math3d.Vec3{X: 1},
		Width:     3.0,
		Height:    0.2,
		Shape:     render3d.AreaShapeTube,
		Color:     math3d.Vec3{X: 0.9, Y: 0.95, Z: 1.0},
		Intensity: 18,
		Range:     25,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromArea(tube): %v", err)
	}
	sphereLight, err := render3d.ClusterLightFromArea(render3d.AreaLight{
		Position:  math3d.Vec3{X: 0, Y: 1.5, Z: 0},
		Width:     0.8,
		Height:    0.8,
		Shape:     render3d.AreaShapeSphere,
		Color:     math3d.Vec3{X: 1.0, Y: 0.85, Z: 0.7},
		Intensity: 18,
		Range:     25,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromArea(sphere): %v", err)
	}

	glossyMat := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1},
		Metallic:  0.2,
		Roughness: 0.18,
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4.5, Z: 0.001}, math3d.DegToRad(50), 1, near, far)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	rig := render3d.LightRig{}

	for _, fallback := range []bool{false, true} {
		cfg := render3d.DefaultClusterConfig()
		cfg.ForceFallback = fallback
		sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
		dev := sr.Device()
		sys, err := render3d.NewClusteredLightSystem(nil, dev, cfg)
		if err != nil {
			sr.Close()
			t.Fatalf("NewClusteredLightSystem: %v", err)
		}
		floor, err := render3d.UploadMesh(nil, dev, clusterTestFloorMesh(8), render3d.MeshUpload{})
		if err != nil {
			_ = sys.Close()
			sr.Close()
			t.Fatalf("UploadMesh: %v", err)
		}
		g := newClusterTestGPU(t, nil, dev, sys)
		g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), glossyMat))
		g.cam.WriteCamera(cam)

		for _, lc := range []struct {
			name  string
			light render3d.ClusterLight
		}{
			{"tube", tubeLight},
			{"sphere", sphereLight},
		} {
			lights := []render3d.ClusterLight{lc.light}
			clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, lights)
			img := clusterTestRenderSoftware(t, sr, g, sys, floor)

			// Check CPU vs GPU parity at center and off-center floor pixels.
			for _, ptWorld := range []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0.8, Y: 0, Z: 0.3}} {
				scr, _, vis := cam.WorldToScreen(ptWorld, viewW, viewH)
				if !vis {
					t.Fatalf("point %v off-screen", ptWorld)
				}
				px, py := int(scr.X), int(scr.Y)
				exact, ok := clusterTestWorldPointAtPixel(cam, float32(px), float32(py), viewW, viewH)
				if !ok {
					t.Fatal("raycast failed")
				}
				want := clusterTestSRGB(render3d.ShadeClusteredPoint(exact, math3d.Vec3Up(), cam.Pos.Sub(exact), glossyMat, rig, lights))
				clusterTestAssertPixelNear(t, img, px, py, want, 3, lc.name)
			}

			// Verify elongated highlight for tube vs isotropic highlight for sphere.
			if !fallback {
				var maxR uint8
				for y := range viewH {
					for x := range viewW {
						if r := img.RGBAAt(x, y).R; r > maxR {
							maxR = r
						}
					}
				}
				thresh := maxR / 2
				minX, maxX, minY, maxY := viewW, -1, viewH, -1
				for y := range viewH {
					for x := range viewW {
						if img.RGBAAt(x, y).R >= thresh {
							minX, maxX = min(minX, x), max(maxX, x)
							minY, maxY = min(minY, y), max(maxY, y)
						}
					}
				}
				aspect := float64(maxX-minX+1) / float64(max(1, maxY-minY+1))
				if lc.name == "tube" && !(aspect >= 1.8) {
					t.Errorf("tube highlight aspect = %.2f (span %dx%d), want >= 1.8", aspect, maxX-minX+1, maxY-minY+1)
				}
				if lc.name == "sphere" && (!(aspect >= 0.8) || !(aspect <= 1.25)) {
					t.Errorf("sphere highlight aspect = %.2f (span %dx%d), want near 1.0", aspect, maxX-minX+1, maxY-minY+1)
				}
			}
		}
		_ = floor.Close()
		_ = sys.Close()
		sr.Close()
	}
}

func TestAreaLightTwoSidedGPUAndCPU(t *testing.T) {
	const (
		viewW = 64
		viewH = 64
		near  = float32(0.1)
		far   = float32(40)
	)
	mat := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
		Metallic:  0.2,
		Roughness: 0.35,
	}
	// Quad positioned BEHIND an emitter centered at Y=2 facing -Y: quad is at Y=4 facing -Y toward the emitter's back.
	backPos := math3d.Vec3{X: 0, Y: 4, Z: 0}
	backN := math3d.Vec3{Y: -1}
	eye := math3d.Vec3{X: 0.4, Y: 2.5, Z: 0.4}
	cam := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(40), 1, near, far)
	cam.LookAt(backPos, math3d.Vec3{Z: 1})
	rig := render3d.LightRig{}

	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.DefaultClusterConfig())
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	t.Cleanup(func() { _ = sys.Close() })
	quad, err := render3d.UploadMesh(nil, dev, areaTestQuadMesh(backPos, backN, 0.4), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })
	g := newClusterTestGPU(t, nil, dev, sys)
	g.cam.WriteCamera(cam)
	g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))

	for _, shape := range []render3d.AreaShape{render3d.AreaShapeRect, render3d.AreaShapeDisk} {
		oneSided, err := render3d.ClusterLightFromArea(render3d.AreaLight{
			Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1},
			Width: 2, Height: 1.5, Shape: shape, TwoSided: false,
			Color: math3d.Vec3{X: 1, Y: 0.9, Z: 0.7}, Intensity: 20, Range: 15,
		})
		if err != nil {
			t.Fatalf("oneSided shape %d: %v", shape, err)
		}
		twoSided, err := render3d.ClusterLightFromArea(render3d.AreaLight{
			Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1},
			Width: 2, Height: 1.5, Shape: shape, TwoSided: true,
			Color: math3d.Vec3{X: 1, Y: 0.9, Z: 0.7}, Intensity: 20, Range: 15,
		})
		if err != nil {
			t.Fatalf("twoSided shape %d: %v", shape, err)
		}

		// One-sided: exact zero behind emitter on CPU and GPU.
		if got := render3d.ShadeClusteredPoint(backPos, backN, eye.Sub(backPos), mat, rig, []render3d.ClusterLight{oneSided}); got != (math3d.Vec3{}) {
			t.Errorf("shape %d one-sided back CPU = %v, want 0", shape, got)
		}
		clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, []render3d.ClusterLight{oneSided})
		imgOff := clusterTestRenderSoftware(t, sr, g, sys, quad)
		clusterTestAssertPixelNear(t, imgOff, viewW/2, viewH/2, color.RGBA{A: 255}, 0, "one-sided-back")

		// Two-sided: brightly lit behind emitter, matching CPU parity.
		wantBack := render3d.ShadeClusteredPoint(backPos, backN, eye.Sub(backPos), mat, rig, []render3d.ClusterLight{twoSided})
		if !(wantBack.X >= 0.05) {
			t.Fatalf("shape %d two-sided back CPU too dim: %v", shape, wantBack)
		}
		clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, []render3d.ClusterLight{twoSided})
		imgOn := clusterTestRenderSoftware(t, sr, g, sys, quad)
		clusterTestAssertPixelNear(t, imgOn, viewW/2, viewH/2, clusterTestSRGB(wantBack), 3, "two-sided-back")
	}
}

func TestAreaLightProjectorTexturedGPU(t *testing.T) {
	const (
		viewW = 96
		viewH = 96
		near  = float32(0.1)
		far   = float32(40)
	)
	// Build a 64x64 split projector texture: pure red on left half (u < 0.5), pure green on right half (u >= 0.5).
	splitImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			if x < 32 {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 16, B: 16, A: 255})
			} else {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 16, G: 255, B: 16, A: 255})
			}
		}
	}
	// Build a 64x64 high-frequency checkerboard projector to verify roughness-driven mip blur.
	checkImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			if ((x / 4) + (y / 4))%2 == 0 {
				checkImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				checkImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			}
		}
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4.0, Z: 0.001}, math3d.DegToRad(50), 1, near, far)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	rig := render3d.LightRig{}

	for _, fallback := range []bool{false, true} {
		mode := "clustered"
		if fallback {
			mode = "fallback"
		}
		t.Run(mode, func(t *testing.T) {
			cfg := render3d.DefaultClusterConfig()
			cfg.ForceFallback = fallback
			sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()
			sys, err := render3d.NewClusteredLightSystem(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewClusteredLightSystem: %v", err)
			}
			t.Cleanup(func() { _ = sys.Close() })
			splitTex, err := render3d.UploadTexture(nil, dev, splitImg, render3d.TextureUpload{SRGB: true, Projector: true})
			if err != nil {
				t.Fatalf("UploadTexture(split): %v", err)
			}
			t.Cleanup(func() { _ = splitTex.Close() })
			checkTex, err := render3d.UploadTexture(nil, dev, checkImg, render3d.TextureUpload{SRGB: true, Projector: true})
			if err != nil {
				t.Fatalf("UploadTexture(check): %v", err)
			}
			t.Cleanup(func() { _ = checkTex.Close() })
			floor, err := render3d.UploadMesh(nil, dev, clusterTestFloorMesh(8), render3d.MeshUpload{})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			t.Cleanup(func() { _ = floor.Close() })
			g := newClusterTestGPU(t, nil, dev, sys)
			g.cam.WriteCamera(cam)

			// Smooth metal floor under split red/green projector rect light: left side reflects red, right reflects green.
			smoothMat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 1.0, Roughness: 0.08}
			areaSplit, err := render3d.ClusterLightFromArea(render3d.AreaLight{
				Position:  math3d.Vec3{X: 0, Y: 1.5, Z: 0},
				Direction: math3d.Vec3{Y: -1},
				Right:     math3d.Vec3{X: 1},
				Width:     3.0,
				Height:    2.0,
				Shape:     render3d.AreaShapeRect,
				Color:     math3d.Vec3One(),
				Intensity: 18,
				Range:     20,
				Projector: splitTex,
			})
			if err != nil {
				t.Fatalf("ClusterLightFromArea(split): %v", err)
			}
			g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), smoothMat))
			clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, []render3d.ClusterLight{areaSplit})
			img := clusterTestRenderSoftware(t, sr, g, sys, floor)

			leftScr, _, _ := cam.WorldToScreen(math3d.Vec3{X: -0.7, Y: 0, Z: 0}, viewW, viewH)
			rightScr, _, _ := cam.WorldToScreen(math3d.Vec3{X: 0.7, Y: 0, Z: 0}, viewW, viewH)
			leftPx := img.RGBAAt(int(leftScr.X), int(leftScr.Y))
			rightPx := img.RGBAAt(int(rightScr.X), int(rightScr.Y))
			if int(leftPx.R) < int(leftPx.G)+60 {
				t.Errorf("left pixel %v not red-dominated under split projector", leftPx)
			}
			if int(rightPx.G) < int(rightPx.R)+60 {
				t.Errorf("right pixel %v not green-dominated under split projector", rightPx)
			}

			// Verify roughness-driven mip blurring on the checkerboard projector:
			// smooth floor preserves higher spatial contrast than very rough floor.
			areaCheck, err := render3d.ClusterLightFromArea(render3d.AreaLight{
				Position:  math3d.Vec3{X: 0, Y: 1.2, Z: 0},
				Direction: math3d.Vec3{Y: -1},
				Right:     math3d.Vec3{X: 1},
				Width:     3.0,
				Height:    3.0,
				Shape:     render3d.AreaShapeRect,
				Color:     math3d.Vec3One(),
				Intensity: 18,
				Range:     20,
				Projector: checkTex,
			})
			if err != nil {
				t.Fatalf("ClusterLightFromArea(check): %v", err)
			}
			measureContrast := func(roughness float32) int {
				m := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 1.0, Roughness: roughness}
				g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), m))
				clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, []render3d.ClusterLight{areaCheck})
				out := clusterTestRenderSoftware(t, sr, g, sys, floor)
				lo, hi := 255, 0
				for y := viewH/2 - 12; y <= viewH/2+12; y++ {
					for x := viewW/2 - 12; x <= viewW/2+12; x++ {
						v := int(out.RGBAAt(x, y).R)
						lo = min(lo, v)
						hi = max(hi, v)
					}
				}
				return hi - lo
			}
			sharpContrast := measureContrast(0.06)
			roughContrast := measureContrast(0.85)
			if sharpContrast <= roughContrast+20 {
				t.Errorf("expected checkerboard projector contrast to blur with roughness: sharp=%d rough=%d", sharpContrast, roughContrast)
			}
		})
	}
}

func TestClusteredLightSystemZeroExtraLTCBindings(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	countLightingTextures := func() int {
		var n int
		for _, r := range render3d.Resources() {
			if r.Owner == "lighting" && r.Kind == render3d.GPUResourceTexture {
				n++
			}
		}
		return n
	}

	for _, tc := range []struct {
		name           string
		fallback       bool
		wantLocalCount int
	}{
		{"clustered", false, 4},
		{"fallback", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := countLightingTextures()
			cfg := render3d.DefaultClusterConfig()
			cfg.ForceFallback = tc.fallback
			cfg.Retained = true
			sys, err := render3d.NewClusteredLightSystem(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewClusteredLightSystem: %v", err)
			}
			// Only the 1x1 placeholder spot cookie atlas texture should be tracked (zero extra LTC textures).
			if delta := countLightingTextures() - before; delta != 1 {
				t.Errorf("expected exactly +1 lighting texture (cookie placeholder only), got +%d", delta)
			}
			entries := sys.AppendLocalLayoutEntries(nil, 16)
			if len(entries) != tc.wantLocalCount {
				t.Errorf("AppendLocalLayoutEntries len = %d, want %d", len(entries), tc.wantLocalCount)
			}
			for _, e := range entries {
				if e.Type == gpu.BindingTexture {
					t.Errorf("unexpected extra texture binding in AppendLocalLayoutEntries: %+v", e)
				}
			}
			if err := sys.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if sys.Valid() {
				t.Error("expected Valid() == false after Close()")
			}
		})
	}
}

func TestAreaLightSphereProjectorInteriorAndPolesFinite(t *testing.T) {
	const (
		viewW = 64
		viewH = 64
		near  = float32(0.1)
		far   = float32(40)
	)
	texImg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			texImg.SetNRGBA(x, y, color.NRGBA{R: uint8(120 + x*8), G: uint8(80 + y*10), B: 200, A: 255})
		}
	}
	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.DefaultClusterConfig())
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	t.Cleanup(func() { _ = sys.Close() })
	projTex, err := render3d.UploadTexture(nil, dev, texImg, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	t.Cleanup(func() { _ = projTex.Close() })

	// Sphere centered at origin with radius 2.0, local axes right=(1,0,0), lightN=(0,0,-1), up=(0,1,0).
	sph, err := render3d.ClusterLightFromArea(render3d.AreaLight{
		Position:  math3d.Vec3Zero(),
		Direction: math3d.Vec3{Z: -1},
		Right:     math3d.Vec3{X: 1},
		Width:     4.0,
		Height:    4.0,
		Shape:     render3d.AreaShapeSphere,
		Color:     math3d.Vec3One(),
		Intensity: 16,
		Range:     20,
		Projector: projTex,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromArea: %v", err)
	}
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Metallic: 0.5, Roughness: 0.25}
	rig := render3d.LightRig{}
	lights := []render3d.ClusterLight{sph}
	g := newClusterTestGPU(t, nil, dev, sys)

	// Cases trigger: (1) interior point with dot(to_center, r_dir) == 0 -> to_rep == 0,
	// (2) exact north pole (+Y) where lx == 0 && lz == 0 -> atan2(0, 0),
	// (3) exact south pole (-Y) where lx == 0 && lz == 0 -> atan2(0, 0).
	cases := []struct {
		name string
		pos  math3d.Vec3
		n    math3d.Vec3
		eye  math3d.Vec3
	}{
		// toCenter = (0, -0.5, 0), n = (0, 1, 0), eye = (0, 1.5, 0) -> v = (0, 1, 0), rDir = (0, 1, 0);
		// inside sphere (dist=0.5 < radius=2), c2r = -toCenter - toCenter = 0 -> toRep == 0!
		{"interior_zero_rep", math3d.Vec3{Y: 0.5}, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1.5}},
		// Interior point with dot(toCenter, rDir) == 0: pos = (0.5, 0, 0), n = (0, 1, 0), v = (0, 1, 0) -> rDir = (0, 1, 0), toCenter = (-0.5, 0, 0), dot = 0, c2r = -toCenter, |c2r| = 0.5 < radius=2 -> clamp=1 -> toRep = toCenter + (-toCenter) = 0!
		{"interior_perp_zero_rep", math3d.Vec3{X: 0.5}, math3d.Vec3{Y: 1}, math3d.Vec3{X: 0.5, Y: 1.5}},
		// Exact poles (+Y and -Y outside sphere) where lx == 0 and lz == 0 in atan2(lx, lz).
		{"north_pole", math3d.Vec3{Y: 3.0}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 0.2, Y: 1.8, Z: 0.2}},
		{"south_pole", math3d.Vec3{Y: -3.0}, math3d.Vec3{Y: 1}, math3d.Vec3{X: 0.2, Y: -1.8, Z: 0.2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cpu := render3d.ShadeClusteredPoint(tc.pos, tc.n, tc.eye.Sub(tc.pos), mat, rig, lights)
			for _, ch := range []float32{cpu.X, cpu.Y, cpu.Z} {
				if math.IsNaN(float64(ch)) || math.IsInf(float64(ch), 0) || !(ch >= 0) {
					t.Fatalf("CPU produced non-finite/negative radiance: %v", cpu)
				}
			}
			n := tc.n.Norm()
			camUp := math3d.Vec3{Z: 1}
			if math.Abs(float64(tc.eye.Sub(tc.pos).Norm().Z)) > 0.9 {
				camUp = math3d.Vec3{X: 1}
			}
			cam := scene3d.NewPerspectiveCamera(tc.eye, math3d.DegToRad(40), 1, near, far)
			cam.LookAt(tc.pos, camUp)
			mesh, err := render3d.UploadMesh(nil, dev, areaTestQuadMesh(tc.pos, n, 0.3), render3d.MeshUpload{})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, lights)
			g.cam.WriteCamera(cam)
			g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
			img := clusterTestRenderSoftware(t, sr, g, sys, mesh)
			_ = mesh.Close()
			// Verify GPU pixel is finite (non-black/non-NaN) and matches CPU at the exact center-pixel world position.
			ndcX := (float32(viewW/2)+0.5)/float32(viewW)*2 - 1
			ndcY := 1 - (float32(viewH/2)+0.5)/float32(viewH)*2
			samplePos := tc.pos
			if invVP, okInv := cam.ViewProj().Inverse(); okInv {
				unproj := func(z float32) math3d.Vec3 {
					h := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: z, W: 1})
					return math3d.Vec3{X: h.X / h.W, Y: h.Y / h.W, Z: h.Z / h.W}
				}
				pNear, pFar := unproj(0), unproj(1)
				rayDir := pFar.Sub(pNear)
				if denom := rayDir.Dot(n); math.Abs(float64(denom)) > 1e-6 {
					tHit := tc.pos.Sub(pNear).Dot(n) / denom
					samplePos = pNear.Add(rayDir.Scale(tHit))
				}
			}
			want := clusterTestSRGB(render3d.ShadeClusteredPoint(samplePos, n, tc.eye.Sub(samplePos), mat, rig, lights))
			clusterTestAssertPixelNear(t, img, viewW/2, viewH/2, want, 6, tc.name)
		})
	}
}

func TestAreaLightGrazingAwaySpecularCookieNoCornerBias(t *testing.T) {
	// Projector with pure red 2-pixel rim (~23% area) and pure green interior (~77% area).
	// When a grazing reflection ray points away from the emitter plane (-dot(rDir, lightN) <= 0),
	// specular cookie sampling falls back to (du, dv) at max mip blur (green-dominated average)
	// rather than clamping a huge tPlane to the red corner texel.
	texImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			if x < 2 || x >= 30 || y < 2 || y >= 30 {
				texImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
			} else {
				texImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
			}
		}
	}
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	projTex, err := render3d.UploadTexture(nil, dev, texImg, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	t.Cleanup(func() { _ = projTex.Close() })

	area, err := render3d.ClusterLightFromArea(render3d.AreaLight{
		Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1},
		Width: 4, Height: 4, Shape: render3d.AreaShapeRect,
		Color: math3d.Vec3One(), Intensity: 20, Range: 20, Projector: projTex,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromArea: %v", err)
	}
	// Vertical quad beneath center of light facing +X, viewed from above (+Y, +X):
	// reflection rDir points DOWN (-Y, +X), so -dot(rDir, lightN) = dot(rDir, +Y) < 0 (points away from emitter plane!).
	pos := math3d.Vec3{X: 0, Y: 0.5, Z: 0}
	n := math3d.Vec3{X: 1}
	v := math3d.Vec3{X: 0.4, Y: 0.9, Z: 0}.Norm()
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 1.0, Roughness: 0.7}
	got := render3d.ShadeClusteredPoint(pos, n, v, mat, render3d.LightRig{}, []render3d.ClusterLight{area})
	if !(got.Y > got.X*2.0) {
		t.Errorf("expected green-dominated blurred fallback (G > 2*R) when reflection points away from emitter plane, got %v (corner red bias)", got)
	}
}
