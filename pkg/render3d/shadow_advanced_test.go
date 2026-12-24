package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestShadowFilterPCFSoftEliminatesNineTapStepping(t *testing.T) {
	const w, h = 160, 80
	renderEdge := func(filter render3d.ShadowFilter) []uint8 {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		sm, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{
			Resolution: 128,
			PCFKernel:  filter,
			CullMode:   gpu.CullNone,
		})
		if err != nil {
			t.Fatalf("NewDirectionalShadowMap(%v): %v", filter, err)
		}
		defer func() { _ = sm.Close() }()

		cfg := render3d.DefaultDirectionalShadowConfig()
		cfg.Direction = math3d.Vec3{Y: -1}
		cfg.OrthoSize = 8
		cfg.DepthRange = 20
		cfg.Resolution = 128
		cfg.PCFKernel = filter
		cfg.DepthBias = 0.002
		cfg.NormalBias = 0.02
		u, err := sm.Update(dev, cfg)
		if err != nil {
			t.Fatalf("sm.Update(%v): %v", filter, err)
		}
		// Wide softness (> 2 texels) exposes 3-level stair-stepping in 9-tap 3x3 PCF, whereas 16-tap rotated Vogel PCFSoft stays smooth.
		u.TexelSize *= 4.0
		sm.WriteUniforms(dev, u)

		floorMesh := localShadowUpload(t, nil, dev, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 6, 6), false)
		occluderMesh := localShadowUpload(t, nil, dev, "occ", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 2, Y: 0.1, Z: 4}), false)

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer func() { _ = camBuf.Close() }()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 0.01}, math3d.DegToRad(45), float32(w)/float32(h), 0.5, 25)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
		camBuf.WriteCamera(cam)

		rig := render3d.LightRig{
			Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3}},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "pcfsoft-lights"})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer func() { _ = lightBuf.Close() }()

		draws := localShadowDrawBuffers(t, nil, dev, false, []*render3d.GPUMesh{floorMesh}, []render3d.PBRDrawUniform{
			render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat),
		})

		pipe, err := render3d.NewLitPBRShadowPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), draws[0].buf.Layout(), sm.Layout(), gpu.FormatDepth24Plus)
		if err != nil {
			t.Fatalf("NewLitPBRShadowPipeline: %v", err)
		}
		defer func() { _ = pipe.Close() }()

		enc := dev.BeginEncoder()
		sp := sm.BeginShadowPass(dev, enc)
		sm.DrawCaster(sp, occluderMesh, math3d.Translate(math3d.Vec3{X: -2, Y: 2, Z: 0}))
		sp.End()
		mp := localShadowMainPass(enc)
		localShadowDrawReceivers(mp, pipe, camBuf, lightBuf, sm.BindGroup(), draws)
		mp.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}

		img := sr.Image()
		row := make([]uint8, w)
		for x := range w {
			row[x] = img.RGBAAt(x, h/2).R
		}
		return row
	}

	rowPCF3 := renderEdge(render3d.ShadowFilterPCF3x3)
	rowSoft := renderEdge(render3d.ShadowFilterPCFSoft)

	analyze := func(row []uint8) (uniqueMid int, maxJump int) {
		seen := make(map[uint8]bool)
		lo, hi := row[w/6], row[5*w/6]
		for x := 1; x < len(row); x++ {
			diff := int(row[x]) - int(row[x-1])
			if diff < 0 {
				diff = -diff
			}
			if diff > maxJump {
				maxJump = diff
			}
			if row[x] > lo+8 && row[x] < hi-8 {
				seen[row[x]] = true
			}
		}
		return len(seen), maxJump
	}
	u3, j3 := analyze(rowPCF3)
	uSoft, jSoft := analyze(rowSoft)
	if uSoft <= u3 {
		t.Errorf("PCFSoft should produce more smooth intermediate levels than 9-tap PCF3x3 at Softness=4: PCFSoft=%d (maxJump=%d), PCF3x3=%d (maxJump=%d)", uSoft, jSoft, u3, j3)
	}
}

func TestShadowFilterPCSSContactHardeningAndLightAngle(t *testing.T) {
	const w, h = 160, 120
	renderPCSS := func(angleDeg float32) (nearWidth, farWidth int) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		sm, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{
			Resolution: 128,
			PCFKernel:  render3d.ShadowFilterPCSS,
			CullMode:   gpu.CullNone,
		})
		if err != nil {
			t.Fatalf("NewDirectionalShadowMap(PCSS): %v", err)
		}
		defer func() { _ = sm.Close() }()

		cfg := render3d.DefaultDirectionalShadowConfig()
		cfg.Direction = math3d.Vec3{Y: -1}
		cfg.OrthoSize = 10
		cfg.DepthRange = 16
		cfg.Resolution = 128
		cfg.PCFKernel = render3d.ShadowFilterPCSS
		cfg.LightAngle = math3d.DegToRad(angleDeg)
		cfg.DepthBias = 0.002
		cfg.NormalBias = 0.01
		if _, err := sm.Update(dev, cfg); err != nil {
			t.Fatalf("sm.Update: %v", err)
		}

		floorMesh := localShadowUpload(t, nil, dev, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 7, 7), false)
		occMesh := localShadowUpload(t, nil, dev, "occ", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 2, Y: 0.1, Z: 1.5}), false)

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer func() { _ = camBuf.Close() }()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 9, Z: 0.01}, math3d.DegToRad(50), float32(w)/float32(h), 0.5, 25)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
		camBuf.WriteCamera(cam)

		rig := render3d.LightRig{
			Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3, Angle: math3d.DegToRad(angleDeg)}},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "pcss-lights"})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer func() { _ = lightBuf.Close() }()

		draws := localShadowDrawBuffers(t, nil, dev, false, []*render3d.GPUMesh{floorMesh}, []render3d.PBRDrawUniform{
			render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat),
		})

		pipe, err := render3d.NewLitPBRShadowPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), draws[0].buf.Layout(), sm.Layout(), gpu.FormatDepth24Plus)
		if err != nil {
			t.Fatalf("NewLitPBRShadowPipeline: %v", err)
		}
		defer func() { _ = pipe.Close() }()

		enc := dev.BeginEncoder()
		sp := sm.BeginShadowPass(dev, enc)
		// Near occluder at z = -2.2, y = 0.25 (very close to floor -> sharp contact shadow).
		sm.DrawCaster(sp, occMesh, math3d.Translate(math3d.Vec3{X: -2, Y: 0.25, Z: -2.2}))
		// Far occluder at z = +2.2, y = 4.5 (high above floor -> wide soft penumbra).
		sm.DrawCaster(sp, occMesh, math3d.Translate(math3d.Vec3{X: -2, Y: 4.5, Z: 2.2}))
		sp.End()
		mp := localShadowMainPass(enc)
		localShadowDrawReceivers(mp, pipe, camBuf, lightBuf, sm.BindGroup(), draws)
		mp.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}

		img := sr.Image()
		measureRow := func(worldZ float32) int {
			scr, _, ok := cam.WorldToScreen(math3d.Vec3{X: 0, Y: 0, Z: worldZ}, w, h)
			if !ok {
				t.Fatalf("worldZ=%v not visible", worldZ)
			}
			y := int(scr.Y)
			lo, hi := img.RGBAAt(w/6, y).R, img.RGBAAt(5*w/6, y).R
			if hi <= lo+40 {
				t.Fatalf("angle=%v worldZ=%v expected shadow contrast, got lo=%d hi=%d", angleDeg, worldZ, lo, hi)
			}
			first, last := -1, -1
			for x := w / 6; x <= 5*w/6; x++ {
				v := img.RGBAAt(x, y).R
				if v > lo+12 && v < hi-12 {
					if first < 0 {
						first = x
					}
					last = x
				}
			}
			if first < 0 {
				return 0
			}
			return last - first + 1
		}
		return measureRow(-2.2), measureRow(2.2)
	}

	_, farSmall := renderPCSS(3.0)
	nearLarge, farLarge := renderPCSS(15.0)
	if farLarge <= nearLarge {
		t.Errorf("PCSS contact hardening failed at angle=15deg: nearWidth=%d, farWidth=%d (want farWidth > nearWidth)", nearLarge, farLarge)
	}
	if farLarge <= farSmall {
		t.Errorf("PCSS penumbra did not scale with LightAngle: farWidth(3deg)=%d, farWidth(15deg)=%d", farSmall, farLarge)
	}
}

func TestVSMShadowMapBlurChebyshevAndLifecycle(t *testing.T) {
	// Nil-receiver & validation guards.
	var nilVSM *render3d.VSMShadowMap
	if nilVSM.Valid() || nilVSM.Resolution() != 0 || nilVSM.ByteSize() != 0 {
		t.Fatal("nil VSMShadowMap should report zero/invalid")
	}
	if err := nilVSM.Close(); err != nil {
		t.Fatalf("nilVSM.Close(): %v", err)
	}
	if _, err := render3d.NewVSMShadowMap(nil, nil, render3d.DefaultVSMShadowConfig()); err == nil {
		t.Fatal("NewVSMShadowMap(nil dev) succeeded, want error")
	}
	if err := (render3d.VSMShadowConfig{LightBleedReduction: 1.2}).Validate(); err == nil {
		t.Fatal("VSMShadowConfig LightBleedReduction=1.2 should fail validation")
	}

	const w, h = 160, 80
	renderVSM := func(bleed float32) (umbra, lit uint8, midCount int, moments [][2]float32, u render3d.VSMShadowUniforms) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		cfg := render3d.DefaultVSMShadowConfig()
		cfg.Resolution = 128
		cfg.BlurRadius = 2.0
		cfg.LightBleedReduction = bleed
		cfg.CullMode = gpu.CullNone
		m, err := render3d.NewVSMShadowMap(nil, dev, cfg)
		if err != nil {
			t.Fatalf("NewVSMShadowMap: %v", err)
		}
		defer func() { _ = m.Close() }()

		dirLight := render3d.DirectionalLight{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3}
		dCfg := render3d.DefaultDirectionalShadowConfig()
		dCfg.Direction = dirLight.Direction
		dCfg.OrthoSize = 8
		dCfg.DepthRange = 20
		dCfg.Resolution = 128
		u, err = m.Update(dev, dirLight, dCfg)
		if err != nil {
			t.Fatalf("vsm.Update: %v", err)
		}

		floorMesh := localShadowUpload(t, nil, dev, "floor", localShadowTestQuad(math3d.Vec3Zero(), math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3Up(), 6, 6), false)
		occMesh := localShadowUpload(t, nil, dev, "occ", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 2, Y: 0.1, Z: 4}), false)

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer func() { _ = camBuf.Close() }()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 0.01}, math3d.DegToRad(45), float32(w)/float32(h), 0.5, 25)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
		camBuf.WriteCamera(cam)

		lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{Directional: []render3d.DirectionalLight{dirLight}}, render3d.LightBufferOptions{Label: "vsm-lights"})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer func() { _ = lightBuf.Close() }()

		draws := localShadowDrawBuffers(t, nil, dev, false, []*render3d.GPUMesh{floorMesh}, []render3d.PBRDrawUniform{
			render3d.NewPBRDrawUniform(math3d.Mat4Identity(), localShadowFloorMat),
		})

		pipe, err := render3d.NewLitPBRVSMShadowPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), draws[0].buf.Layout(), m.Layout(), gpu.FormatDepth24Plus)
		if err != nil {
			t.Fatalf("NewLitPBRVSMShadowPipeline: %v", err)
		}
		defer func() { _ = pipe.Close() }()

		enc := dev.BeginEncoder()
		sp := m.BeginShadowPass(dev, enc)
		m.DrawCaster(sp, floorMesh, math3d.Mat4Identity())
		m.DrawCaster(sp, occMesh, math3d.Translate(math3d.Vec3{X: -2, Y: 2, Z: 0}))
		sp.End()
		m.RecordBlur(dev, enc)
		mp := localShadowMainPass(enc)
		localShadowDrawReceivers(mp, pipe, camBuf, lightBuf, m.BindGroup(), draws)
		mp.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}

		var rawMom []byte
		var readErr error
		dev.ReadTexture(m.MomentTexture(), gpu.TextureRegion{Width: 128, Height: 128}, func(b []byte, err error) {
			readErr = err
			rawMom = append([]byte(nil), b...)
		})
		sr.WaitIdle()
		if readErr != nil {
			t.Fatalf("ReadTexture VSM moments: %v", readErr)
		}
		moments = render3d.DecodeVSMMoments(rawMom)

		img := sr.Image()
		umbra = img.RGBAAt(w/6, h/2).R
		lit = img.RGBAAt(5*w/6, h/2).R
		for x := w / 6; x <= 5*w/6; x++ {
			v := img.RGBAAt(x, h/2).R
			if v > umbra+10 && v < lit-10 {
				midCount++
			}
		}
		return umbra, lit, midCount, moments, u
	}

	umbra, lit, midCount, moments, u := renderVSM(0.25)
	if lit <= umbra+60 {
		t.Fatalf("VSM shadow missing contrast: umbra=%d lit=%d", umbra, lit)
	}
	if midCount < 4 {
		t.Errorf("VSM blurred shadow edge too narrow: midCount=%d, want >= 4", midCount)
	}
	up := math3d.Vec3Up()
	visUmbra := render3d.EvaluateVSMShadow(u, moments, 128, math3d.Vec3{X: -2, Y: 0, Z: 0}, up)
	visLit := render3d.EvaluateVSMShadow(u, moments, 128, math3d.Vec3{X: 2, Y: 0, Z: 0}, up)
	if !(visUmbra <= 0.1) || !(visLit >= 0.95) {
		t.Errorf("EvaluateVSMShadow umbra=%v lit=%v, want <0.1 and >0.95", visUmbra, visLit)
	}
	uNoBleed := u
	uNoBleed.LightBleedReduction = 0
	uHiBleed := u
	uHiBleed.LightBleedReduction = 0.5
	edgePos := math3d.Vec3{X: -0.05, Y: 0, Z: 0}
	vNoBleed := render3d.EvaluateVSMShadow(uNoBleed, moments, 128, edgePos, up)
	vHiBleed := render3d.EvaluateVSMShadow(uHiBleed, moments, 128, edgePos, up)
	if !(vHiBleed <= vNoBleed+1e-4) {
		t.Errorf("light bleed reduction should not brighten Chebyshev bound: noBleed=%v hiBleed=%v", vNoBleed, vHiBleed)
	}

	// Disposed scope & nil device guards.
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	root := testNewRootScope(t)
	disposed := testChildScope(root)
	disposed.Dispose()
	if _, err := render3d.NewVSMShadowMap(disposed, dev, render3d.DefaultVSMShadowConfig()); err == nil {
		t.Fatal("NewVSMShadowMap(disposed scope) succeeded, want error")
	}
	if _, err := render3d.NewVSMShadowMap(nil, nil, render3d.DefaultVSMShadowConfig()); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewVSMShadowMap(nil dev) = %v, want gpu.ErrDeviceLost", err)
	}
	if _, err := render3d.NewLitPBRVSMShadowPipeline(nil, nil, nil, nil, nil, nil, gpu.FormatDepth24Plus); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewLitPBRVSMShadowPipeline(nil dev) = %v, want gpu.ErrDeviceLost", err)
	}
}

func TestTransmissiveShadowMapColoredGlassAndLifecycle(t *testing.T) {
	// Nil-receiver & validation guards.
	var nilTSM *render3d.TransmissiveShadowMap
	if nilTSM.Valid() || nilTSM.Resolution() != 0 || nilTSM.ByteSize() != 0 {
		t.Fatal("nil TransmissiveShadowMap should report zero/invalid")
	}
	if err := nilTSM.Close(); err != nil {
		t.Fatalf("nilTSM.Close(): %v", err)
	}
	if _, err := render3d.NewTransmissiveShadowMap(nil, nil, render3d.DefaultTransmissiveShadowConfig()); err == nil {
		t.Fatal("NewTransmissiveShadowMap(nil dev) succeeded, want error")
	}

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	root := testNewRootScope(t)
	disposed := testChildScope(root)
	disposed.Dispose()
	if _, err := render3d.NewTransmissiveShadowMap(disposed, dev, render3d.DefaultTransmissiveShadowConfig()); err == nil {
		t.Fatal("NewTransmissiveShadowMap(disposed scope) succeeded, want error")
	}

	cfg := render3d.DefaultTransmissiveShadowConfig()
	cfg.Resolution = 64
	tsm, err := render3d.NewTransmissiveShadowMap(nil, dev, cfg)
	if err != nil {
		t.Fatalf("NewTransmissiveShadowMap: %v", err)
	}
	defer func() { _ = tsm.Close() }()

	dCfg := render3d.DefaultDirectionalShadowConfig()
	dCfg.Direction = math3d.Vec3{Y: -1}
	dCfg.OrthoSize = 8
	dCfg.DepthRange = 16
	dCfg.Resolution = 64
	lvp, err := dCfg.LightViewProj()
	if err != nil {
		t.Fatalf("LightViewProj: %v", err)
	}
	tsm.Update(dev, lvp, 1.0)

	paneMesh := localShadowUpload(t, nil, dev, "pane", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 1, Y: 0.05, Z: 1}), false)

	redGlass := render3d.TransmissiveShadowCaster{
		Color:        math3d.Vec3{X: 1.0, Y: 0.1, Z: 0.1},
		Alpha:        0.9,
		Transmission: 0.85,
	}
	greenGlass := render3d.TransmissiveShadowCaster{
		Color:        math3d.Vec3{X: 0.1, Y: 1.0, Z: 0.1},
		Alpha:        0.9,
		Transmission: 0.85,
	}

	enc := dev.BeginEncoder()
	pass := tsm.BeginPass(dev, enc, nil)
	if pass == nil {
		t.Fatal("tsm.BeginPass returned nil")
	}
	tsm.DrawCaster(pass, paneMesh, math3d.Translate(math3d.Vec3{X: -2, Y: 2, Z: 0}), redGlass, render3d.ShadowOn)
	tsm.DrawCaster(pass, paneMesh, math3d.Translate(math3d.Vec3{X: 2, Y: 2, Z: 0}), greenGlass, render3d.ShadowOn)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	var raw []byte
	var readErr error
	dev.ReadTexture(tsm.Texture(), gpu.TextureRegion{Width: 64, Height: 64}, func(b []byte, err error) {
		readErr = err
		raw = append([]byte(nil), b...)
	})
	sr.WaitIdle()
	if readErr != nil {
		t.Fatalf("ReadTexture transmissive shadow: %v", readErr)
	}
	texels := render3d.DecodeTransmissiveShadowRGBA16F(raw)
	up := math3d.Vec3Up()

	// Receiver floor at y = 0 under red glass: strong red transmittance, suppressed green/blue.
	underRed := render3d.EvaluateTransmissiveShadow(tsm.Uniforms(), texels, 64, math3d.Vec3{X: -2, Y: 0, Z: 0}, up)
	if !(underRed.X >= 0.7) || !(underRed.Y <= 0.3) || !(underRed.Z <= 0.3) {
		t.Errorf("underRed transmittance = %v, want strong red tint (R>0.7, G<0.3, B<0.3)", underRed)
	}
	// Receiver floor at y = 0 under green glass: strong green transmittance, suppressed red/blue.
	underGreen := render3d.EvaluateTransmissiveShadow(tsm.Uniforms(), texels, 64, math3d.Vec3{X: 2, Y: 0, Z: 0}, up)
	if !(underGreen.Y >= 0.7) || !(underGreen.X <= 0.3) || !(underGreen.Z <= 0.3) {
		t.Errorf("underGreen transmittance = %v, want strong green tint (G>0.7, R<0.3, B<0.3)", underGreen)
	}
	// Receiver ABOVE the red glass (y = 4 > glass y = 2): MUST remain untinted white (1, 1, 1)!
	aboveRed := render3d.EvaluateTransmissiveShadow(tsm.Uniforms(), texels, 64, math3d.Vec3{X: -2, Y: 4, Z: 0}, up)
	if !(math.Abs(float64(aboveRed.X-1)) <= 0.01) || !(math.Abs(float64(aboveRed.Y-1)) <= 0.01) || !(math.Abs(float64(aboveRed.Z-1)) <= 0.01) {
		t.Errorf("receiver above glass tinted = %v, want untinted (1, 1, 1)", aboveRed)
	}
	// Receiver outside both panes: untinted white.
	outside := render3d.EvaluateTransmissiveShadow(tsm.Uniforms(), texels, 64, math3d.Vec3{X: 0, Y: 0, Z: 3}, up)
	if !(math.Abs(float64(outside.X-1)) <= 0.01) || !(math.Abs(float64(outside.Y-1)) <= 0.01) || !(math.Abs(float64(outside.Z-1)) <= 0.01) {
		t.Errorf("outside glass tinted = %v, want untinted (1, 1, 1)", outside)
	}

	// Verify Close() idempotence and nil device guard.
	if err := tsm.Close(); err != nil {
		t.Fatalf("tsm.Close(): %v", err)
	}
	if tsm.Valid() {
		t.Fatal("tsm still valid after Close")
	}
	if err := tsm.Close(); err != nil {
		t.Fatalf("second tsm.Close(): %v", err)
	}
	if _, err := render3d.NewTransmissiveShadowMap(nil, nil, render3d.DefaultTransmissiveShadowConfig()); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewTransmissiveShadowMap(nil dev) = %v, want gpu.ErrDeviceLost", err)
	}
}

func TestTransmissiveShadowMapBeginPassRejectsNonDepth32Float(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cfg := render3d.DefaultTransmissiveShadowConfig()
	cfg.Resolution = 64
	tsm, err := render3d.NewTransmissiveShadowMap(nil, dev, cfg)
	if err != nil {
		t.Fatalf("NewTransmissiveShadowMap: %v", err)
	}
	defer func() { _ = tsm.Close() }()

	depth24RT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "depth24",
		Width:       64,
		Height:      64,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(Depth24Plus): %v", err)
	}
	defer func() { _ = depth24RT.Close() }()

	dCfg := render3d.DefaultDirectionalShadowConfig()
	dCfg.Direction = math3d.Vec3{Y: -1}
	lvp, err := dCfg.LightViewProj()
	if err != nil {
		t.Fatalf("LightViewProj: %v", err)
	}
	tsm.Update(dev, lvp, 1.0)
	paneMesh := localShadowUpload(t, nil, dev, "pane", localShadowTestBoxMesh(math3d.Vec3Zero(), math3d.Vec3{X: 1, Y: 0.05, Z: 1}), false)

	// Passing a FormatDepth24Plus texture must fall back to the no-depth pipeline instead of failing render-pass format validation.
	enc := dev.BeginEncoder()
	pass := tsm.BeginPass(dev, enc, depth24RT.Depth)
	if pass == nil {
		t.Fatal("BeginPass returned nil")
	}
	if !tsm.DrawCaster(pass, paneMesh, math3d.Translate(math3d.Vec3{Y: 2}), render3d.TransmissiveShadowCaster{
		Color: math3d.Vec3{X: 1, Y: 0.2, Z: 0.2}, Alpha: 0.9, Transmission: 0.85,
	}, render3d.ShadowOn) {
		t.Fatal("DrawCaster returned false")
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer failed when Depth24Plus passed to TransmissiveShadowMap.BeginPass: %v", err)
	}
}

func TestCSMShadowBorderPadSmallAndLargeSpacing(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5, Z: 10}, math3d.DegToRad(50), 1, 0.5, 40)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	for _, spacing := range []float32{0.25, 1024} {
		cfg := render3d.DefaultCSMConfig()
		cfg.CascadeCount = 2
		cfg.Resolution = 32
		cfg.Filter = render3d.ShadowFilterPCF3x3
		cfg.PCFSpacing = spacing
		frame := render3d.FitCascadesFromCamera(cam, math3d.Vec3{Y: -1}, cfg)

		// Fill cascade 0 (left half of 64x32 atlas) with 1.0 (unoccluded) and cascade 1 (right half) with 0.0 (fully occluded).
		depth := make([]float32, frame.AtlasWidth*frame.AtlasHeight)
		for y := range frame.AtlasHeight {
			for x := range frame.AtlasWidth {
				if x < 32 {
					depth[y*frame.AtlasWidth+x] = 1.0
				} else {
					depth[y*frame.AtlasWidth+x] = 0.0
				}
			}
		}
		atlas := render3d.CSMDepthAtlas{Width: int(frame.AtlasWidth), Height: int(frame.AtlasHeight), Depth: depth}
		// Point inside cascade 0 should stay in [0, 1], finite, and never bleed from cascade 1's 0.0 half.
		pos := math3d.Vec3{X: 0, Y: 0, Z: 6}
		viewDepth := -cam.ViewMatrix().MulVec4(pos.Vec4(1)).Z
		vis := render3d.EvaluateCSMShadow(frame, atlas, pos, math3d.Vec3Up(), viewDepth)
		if math.IsNaN(float64(vis)) || !(vis >= 0) || !(vis <= 1) {
			t.Fatalf("spacing=%v: EvaluateCSMShadow returned invalid %v", spacing, vis)
		}
		if !(vis >= 0.99) {
			t.Errorf("spacing=%v: cascade 0 bled into cascade 1: vis=%v, want ~1.0", spacing, vis)
		}
	}
}
