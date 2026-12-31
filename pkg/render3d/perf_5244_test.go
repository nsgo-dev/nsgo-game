package render3d

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func readTexBytesSync5244(t *testing.T, sr *gpu.SoftwareRenderer, dev *gpu.Device, tex *gpu.Texture) []byte {
	t.Helper()
	d := tex.Desc()
	var got []byte
	var readErr error
	done := false
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		got = bytes.Clone(b)
		readErr = err
		done = true
	})
	sr.WaitIdle()
	if !done {
		t.Fatal("ReadTexture callback did not run")
	}
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	return got
}

func makeTestShadowCubeColored5244(t *testing.T) ColoredMesh {
	t.Helper()
	box, err := mesh3d.BoxMesh(1.4, 1.4, 1.4, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	cols := make([]math3d.Vec4, len(box.Positions))
	for i := range cols {
		cols[i] = math3d.Vec4{X: 0.9, Y: 0.3, Z: 0.2, W: 1}
	}
	return ColoredMesh{
		Positions: box.Positions,
		Normals:   box.Normals,
		UVs:       box.UVs,
		Colors:    cols,
		Indices:   box.Indices,
	}
}

func TestShadowMapsDrawColoredCasterMatchesPlain5244(t *testing.T) {
	cm := makeTestShadowCubeColored5244(t)
	plain := cm.Mesh()
	model := math3d.Translate(math3d.Vec3{X: 0.2, Y: 1.5, Z: -0.3})
	mirroredModel := math3d.Translate(math3d.Vec3{X: -0.4, Y: 1.5, Z: 0.2}).Mul(math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1}))

	t.Run("directional", func(t *testing.T) {
		render := func(useColored bool, m math3d.Mat4, mode ShadowMode, mirrored bool) []byte {
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			sm, err := NewDirectionalShadowMap(nil, dev, ShadowMapOptions{Resolution: 64, CullMode: gpu.CullBack})
			if err != nil {
				t.Fatalf("NewDirectionalShadowMap: %v", err)
			}
			defer func() { _ = sm.Close() }()
			cfg := DefaultDirectionalShadowConfig()
			cfg.Direction = math3d.Vec3{Y: -1}
			cfg.OrthoSize = 6
			cfg.DepthRange = 20
			cfg.Resolution = 64
			if _, err := sm.Update(dev, cfg); err != nil {
				t.Fatalf("Update: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := sm.BeginShadowPass(dev, enc)
			if useColored {
				gcm, err := UploadColoredMesh(nil, dev, cm, MeshUpload{Label: "colored"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gcm.Close() }()
				if !sm.DrawColoredCasterWithWinding(pass, gcm, m, mode, mirrored) {
					t.Fatal("DrawColoredCasterWithWinding returned false")
				}
			} else {
				gm, err := UploadMesh(nil, dev, plain, MeshUpload{Label: "plain"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gm.Close() }()
				if !sm.DrawCasterWithWinding(pass, gm, m, mode, mirrored) {
					t.Fatal("DrawCasterWithWinding returned false")
				}
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return readTexBytesSync5244(t, sr, dev, sm.DepthTexture())
		}
		for _, tc := range []struct {
			name     string
			model    math3d.Mat4
			mode     ShadowMode
			mirrored bool
		}{
			{"default", model, ShadowOn, false},
			{"double_sided", model, ShadowDoubleSided, false},
			{"mirrored", mirroredModel, ShadowOn, true},
		} {
			want := render(false, tc.model, tc.mode, tc.mirrored)
			got := render(true, tc.model, tc.mode, tc.mirrored)
			if !bytes.Equal(got, want) {
				t.Fatalf("directional %s: colored shadow depth differs from plain", tc.name)
			}
		}
	})

	t.Run("csm", func(t *testing.T) {
		render := func(useColored bool) []byte {
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			cfg := DefaultCSMConfig()
			cfg.CascadeCount = 2
			cfg.Resolution = 64
			csm, err := NewCascadedShadowMap(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewCascadedShadowMap: %v", err)
			}
			defer func() { _ = csm.Close() }()
			view := math3d.LookAt(math3d.Vec3{Y: 3, Z: 6}, math3d.Vec3Zero(), math3d.Vec3Up())
			proj := math3d.Perspective(math3d.DegToRad(50), 1, 0.5, 40)
			frame := FitCascades(view, proj, 0.5, 40, math3d.Vec3{Y: -1}, cfg)
			if err := csm.Update(dev, frame); err != nil {
				t.Fatalf("Update: %v", err)
			}
			enc := dev.BeginEncoder()
			for ci := range csm.CascadeCount() {
				pass := csm.BeginCascadePass(enc, ci)
				if useColored {
					gcm, err := UploadColoredMesh(nil, dev, cm, MeshUpload{Label: "colored"})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = gcm.Close() }()
					if !csm.DrawColoredCaster(pass, gcm, model) {
						t.Fatal("DrawColoredCaster returned false")
					}
				} else {
					gm, err := UploadMesh(nil, dev, plain, MeshUpload{Label: "plain"})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = gm.Close() }()
					if !csm.DrawCaster(pass, gm, model) {
						t.Fatal("DrawCaster returned false")
					}
				}
				pass.End()
			}
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return readTexBytesSync5244(t, sr, dev, csm.DepthTexture())
		}
		if !bytes.Equal(render(true), render(false)) {
			t.Fatal("CSM colored shadow depth differs from plain")
		}
	})

	t.Run("vsm", func(t *testing.T) {
		render := func(useColored bool) []byte {
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			cfg := DefaultVSMShadowConfig()
			cfg.Resolution = 64
			vsm, err := NewVSMShadowMap(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewVSMShadowMap: %v", err)
			}
			defer func() { _ = vsm.Close() }()
			dCfg := DefaultDirectionalShadowConfig()
			dCfg.Direction = math3d.Vec3{Y: -1}
			dCfg.OrthoSize = 6
			dCfg.DepthRange = 20
			if _, err := vsm.Update(dev, DirectionalLight{Direction: math3d.Vec3{Y: -1}}, dCfg); err != nil {
				t.Fatalf("Update: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := vsm.BeginShadowPass(dev, enc)
			if useColored {
				gcm, err := UploadColoredMesh(nil, dev, cm, MeshUpload{Label: "colored"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gcm.Close() }()
				if !vsm.DrawColoredCaster(pass, gcm, model) {
					t.Fatal("DrawColoredCaster returned false")
				}
			} else {
				gm, err := UploadMesh(nil, dev, plain, MeshUpload{Label: "plain"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gm.Close() }()
				if !vsm.DrawCaster(pass, gm, model) {
					t.Fatal("DrawCaster returned false")
				}
			}
			pass.End()
			vsm.RecordBlur(dev, enc)
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return readTexBytesSync5244(t, sr, dev, vsm.MomentTexture())
		}
		if !bytes.Equal(render(true), render(false)) {
			t.Fatal("VSM colored shadow moments differ from plain")
		}
	})

	t.Run("spot_and_point_atlas", func(t *testing.T) {
		renderSpot := func(useColored bool) []byte {
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			cfg := DefaultSpotShadowConfig()
			cfg.Resolution = 64
			atlas, err := NewSpotShadowAtlas(nil, dev, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = atlas.Close() }()
			spot := SpotLight{
				Position:       math3d.Vec3{Y: 5},
				Direction:      math3d.Vec3{Y: -1},
				Range:          15,
				InnerConeAngle: math3d.DegToRad(20),
				OuterConeAngle: math3d.DegToRad(40),
			}
			if err := atlas.Update(dev, []SpotLight{spot}); err != nil {
				t.Fatal(err)
			}
			enc := dev.BeginEncoder()
			pass := atlas.BeginTilePass(dev, enc, 0)
			if useColored {
				gcm, err := UploadColoredMesh(nil, dev, cm, MeshUpload{Label: "colored"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gcm.Close() }()
				if !atlas.DrawColoredCaster(pass, gcm, model) {
					t.Fatal("SpotShadowAtlas.DrawColoredCaster returned false")
				}
			} else {
				gm, err := UploadMesh(nil, dev, plain, MeshUpload{Label: "plain"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gm.Close() }()
				if !atlas.DrawCaster(pass, gm, model) {
					t.Fatal("SpotShadowAtlas.DrawCaster returned false")
				}
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return readTexBytesSync5244(t, sr, dev, atlas.DepthTexture())
		}
		if !bytes.Equal(renderSpot(true), renderSpot(false)) {
			t.Fatal("SpotShadowAtlas colored shadow depth differs from plain")
		}

		renderPoint := func(useColored bool) []byte {
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			cfg := DefaultPointShadowConfig()
			cfg.FaceResolution = 32
			atlas, err := NewPointShadowAtlas(nil, dev, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = atlas.Close() }()
			pt := PointLight{Position: math3d.Vec3{Y: 5}, Range: 15}
			if err := atlas.Update(dev, []PointLight{pt}); err != nil {
				t.Fatal(err)
			}
			enc := dev.BeginEncoder()
			for face := range gpu.CubeFace(PointShadowFaceCount) {
				pass := atlas.BeginTileFacePass(dev, enc, 0, face)
				if useColored {
					gcm, err := UploadColoredMesh(nil, dev, cm, MeshUpload{Label: "colored"})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = gcm.Close() }()
					if !atlas.DrawColoredCaster(pass, gcm, model) {
						t.Fatal("PointShadowAtlas.DrawColoredCaster returned false")
					}
				} else {
					gm, err := UploadMesh(nil, dev, plain, MeshUpload{Label: "plain"})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = gm.Close() }()
					if !atlas.DrawCaster(pass, gm, model) {
						t.Fatal("PointShadowAtlas.DrawCaster returned false")
					}
				}
				pass.End()
			}
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return readTexBytesSync5244(t, sr, dev, atlas.DepthTexture())
		}
		if !bytes.Equal(renderPoint(true), renderPoint(false)) {
			t.Fatal("PointShadowAtlas colored shadow depth differs from plain")
		}
	})

	t.Run("transmissive", func(t *testing.T) {
		render := func(useColored bool) []byte {
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			cfg := DefaultTransmissiveShadowConfig()
			cfg.Resolution = 64
			tm, err := NewTransmissiveShadowMap(nil, dev, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tm.Close() }()
			dCfg := DefaultDirectionalShadowConfig()
			dCfg.Direction = math3d.Vec3{Y: -1}
			dCfg.OrthoSize = 6
			dCfg.DepthRange = 20
			lvp, err := dCfg.LightViewProj()
			if err != nil {
				t.Fatal(err)
			}
			tm.Update(dev, lvp, 1.0)
			caster := TransmissiveShadowCaster{Color: math3d.Vec3{X: 0.2, Y: 0.8, Z: 0.4}, Alpha: 0.5, Transmission: 0.7}
			enc := dev.BeginEncoder()
			pass := tm.BeginPass(dev, enc, nil)
			if useColored {
				gcm, err := UploadColoredMesh(nil, dev, cm, MeshUpload{Label: "colored"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gcm.Close() }()
				if !tm.DrawColoredCaster(pass, gcm, model, caster, ShadowOn) {
					t.Fatal("TransmissiveShadowMap.DrawColoredCaster returned false")
				}
			} else {
				gm, err := UploadMesh(nil, dev, plain, MeshUpload{Label: "plain"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = gm.Close() }()
				if !tm.DrawCaster(pass, gm, model, caster, ShadowOn) {
					t.Fatal("TransmissiveShadowMap.DrawCaster returned false")
				}
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return readTexBytesSync5244(t, sr, dev, tm.Texture())
		}
		if !bytes.Equal(render(true), render(false)) {
			t.Fatal("TransmissiveShadowMap colored shadow differs from plain")
		}
	})
}

func TestDecodeEXRParallelZIPSAndZIPParity5244(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
		comp byte
	}{
		{"zips_512x256_parallel", 512, 256, exrZIPS},
		{"zip_512x256_parallel", 512, 256, exrZIP},
		{"zips_64x32_sequential", 64, 32, exrZIPS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := makePass4SyntheticEXR(tc.w, tc.h, tc.comp)
			hdr, err := DecodeEXR(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("DecodeEXR: %v", err)
			}
			if hdr.Width != tc.w || hdr.Height != tc.h {
				t.Fatalf("size = %dx%d, want %dx%d", hdr.Width, hdr.Height, tc.w, tc.h)
			}
			for _, pt := range [][2]int{{0, 0}, {tc.w / 2, tc.h / 2}, {tc.w - 1, tc.h - 1}} {
				x, y := pt[0], pt[1]
				got := hdr.At(x, y)
				// makePass4SyntheticEXR writes B=ch0, G=ch1, R=ch2 with HALF precision.
				wantR := float16ToFloat32(float32ToHalfFinite(float32(0.05) + float32(x)/float32(tc.w)*1.5 + float32(y)/float32(tc.h)*0.5 + 0.4))
				wantG := float16ToFloat32(float32ToHalfFinite(float32(0.05) + float32(x)/float32(tc.w)*1.5 + float32(y)/float32(tc.h)*0.5 + 0.2))
				wantB := float16ToFloat32(float32ToHalfFinite(float32(0.05) + float32(x)/float32(tc.w)*1.5 + float32(y)/float32(tc.h)*0.5 + 0.0))
				if got != [3]float32{wantR, wantG, wantB} {
					t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got, [3]float32{wantR, wantG, wantB})
				}
			}
			fimg, err := DecodeEXRImage(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("DecodeEXRImage: %v", err)
			}
			if fimg.Rect.Dx() != tc.w || fimg.Rect.Dy() != tc.h {
				t.Fatalf("FloatImage size = %v, want %dx%d", fimg.Rect, tc.w, tc.h)
			}
		})
	}
}

func TestColoredMeshAppendVertexDataAllCombinations5244(t *testing.T) {
	pos := []math3d.Vec3{{X: 1, Y: 2, Z: 3}, {X: -4, Y: 5, Z: -6}}
	nrm := []math3d.Vec3{{X: 0, Y: 1, Z: 0}, {X: 0, Y: 0, Z: 1}}
	uvs := []math3d.Vec2{{X: 0.25, Y: 0.75}, {X: 0.5, Y: 0.125}}
	cols := []math3d.Vec4{{X: 0.1, Y: 0.2, Z: 0.3, W: 0.4}, {X: 0.9, Y: 0.8, Z: 0.7, W: 1.0}}

	readF32 := func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }

	for mask := range 8 {
		cm := ColoredMesh{Positions: pos}
		if mask&1 != 0 {
			cm.Normals = nrm
		}
		if mask&2 != 0 {
			cm.UVs = uvs
		}
		if mask&4 != 0 {
			cm.Colors = cols
		}
		out := cm.AppendVertexData(nil)
		if len(out) != len(pos)*ColoredVertexStride {
			t.Fatalf("mask=%d: len=%d", mask, len(out))
		}
		for i := range pos {
			v := out[i*ColoredVertexStride : (i+1)*ColoredVertexStride]
			if readF32(v[0:]) != pos[i].X || readF32(v[4:]) != pos[i].Y || readF32(v[8:]) != pos[i].Z {
				t.Fatalf("mask=%d v=%d: pos mismatch", mask, i)
			}
			var wantN math3d.Vec3
			if mask&1 != 0 {
				wantN = nrm[i]
			}
			if readF32(v[12:]) != wantN.X || readF32(v[16:]) != wantN.Y || readF32(v[20:]) != wantN.Z {
				t.Fatalf("mask=%d v=%d: normal mismatch", mask, i)
			}
			var wantUV math3d.Vec2
			if mask&2 != 0 {
				wantUV = uvs[i]
			}
			if readF32(v[24:]) != wantUV.X || readF32(v[28:]) != wantUV.Y {
				t.Fatalf("mask=%d v=%d: uv mismatch", mask, i)
			}
			wantC := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
			if mask&4 != 0 {
				wantC = cols[i]
			}
			if readF32(v[32:]) != wantC.X || readF32(v[36:]) != wantC.Y || readF32(v[40:]) != wantC.Z || readF32(v[44:]) != wantC.W {
				t.Fatalf("mask=%d v=%d: color mismatch", mask, i)
			}
		}
	}
}

func TestSmoothOutlineNormalsParity5244(t *testing.T) {
	box, err := mesh3d.BoxMesh(2, 2, 2, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	sm, err := SmoothOutlineNormals(box)
	if err != nil {
		t.Fatalf("SmoothOutlineNormals: %v", err)
	}
	invSqrt3 := float32(1.0 / math.Sqrt(3))
	for i, p := range sm.Positions {
		want := math3d.Vec3{
			X: float32(math.Copysign(float64(invSqrt3), float64(p.X))),
			Y: float32(math.Copysign(float64(invSqrt3), float64(p.Y))),
			Z: float32(math.Copysign(float64(invSqrt3), float64(p.Z))),
		}
		got := sm.Normals[i]
		if !(math.Abs(float64(got.X-want.X)) <= 1e-4) || !(math.Abs(float64(got.Y-want.Y)) <= 1e-4) || !(math.Abs(float64(got.Z-want.Z)) <= 1e-4) {
			t.Fatalf("vertex %d pos=%v: normal=%v, want %v", i, p, got, want)
		}
	}
	// Also test without vertex normals (uses face normals).
	noNorm := box
	noNorm.Normals = nil
	smNoNorm, err := SmoothOutlineNormals(noNorm)
	if err != nil {
		t.Fatalf("SmoothOutlineNormals(noNormals): %v", err)
	}
	for i := range sm.Normals {
		if !(smNoNorm.Normals[i].Sub(sm.Normals[i]).Len() <= 1e-4) {
			t.Fatalf("vertex %d: no-normal %v != with-normal %v", i, smNoNorm.Normals[i], sm.Normals[i])
		}
	}
}
