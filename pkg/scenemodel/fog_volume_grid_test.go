package scenemodel_test

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"math"
	"math/bits"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func encodeRawFloat32(vals []float32) []byte {
	out := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}

func encodeGzip(raw []byte) []byte {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	_, _ = gw.Write(raw)
	_ = gw.Close()
	return buf.Bytes()
}

func encodeZlib(raw []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	return buf.Bytes()
}

// buildMinimalTestVDB constructs a valid uncompressed OpenVDB v224 file holding
// one or more scalar float32 grids (each with a single 8x8x8 leaf at origin (0,0,0)).
// Each grid's values map specifies active voxel coordinates within [0..7]^3.
func buildMinimalTestVDB(grids []struct {
	name   string
	values map[[3]int]float32
	vec3   bool
}) []byte {
	var buf bytes.Buffer
	u8 := func(v uint8) { buf.WriteByte(v) }
	u32 := func(v uint32) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	i32 := func(v int32) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	i64 := func(v int64) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	u64 := func(v uint64) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	f64 := func(v float64) { u64(math.Float64bits(v)) }
	str := func(s string) { u32(uint32(len(s))); buf.WriteString(s) }

	// Header: magic, fileVersion 224, libMajor 10, libMinor 0, hasGridOffsets=0, uuid, fileMeta=0, gridCount
	u64(0x0000000056444220)
	u32(224)
	u32(10)
	u32(0)
	u8(0)
	buf.WriteString("00000000-0000-0000-0000-000000000000")
	u32(0)
	u32(uint32(len(grids)))

	for _, g := range grids {
		str(g.name) // uniqueName
		if g.vec3 {
			str("Tree_vec3s_5_4_3")
		} else {
			str("Tree_float_5_4_3")
		}
		str("") // instanceParent
		i64(0)  // gridPos
		i64(0)  // blockPos
		i64(0)  // endPos

		u32(0) // compression = none
		u32(0) // metadata count = 0

		// Transform: UniformScaleTranslateMap (6 Vec3d: translation, scale, voxelSize, invScale, invScaleSqr, invTwiceScale)
		str("UniformScaleTranslateMap")
		f64(0)
		f64(0)
		f64(0)
		for range 12 {
			f64(1)
		}
		f64(0.5)
		f64(0.5)
		f64(0.5)

		elemSize := 4
		if g.vec3 {
			elemSize = 12
		}

		// Tree topology: bufferCount=1, background=0, rootTiles=0, rootChildren=1
		u32(1)
		buf.Write(make([]byte, elemSize))
		u32(0)
		u32(1)

		// InternalNode2 at (0,0,0)
		i32(0)
		i32(0)
		i32(0)
		var i2Child [512]uint64
		i2Child[0] = 1
		var i2Val [512]uint64
		for _, w := range i2Child {
			u64(w)
		}
		for _, w := range i2Val {
			u64(w)
		}
		u8(6) // NO_MASK_AND_ALL_VALS
		buf.Write(make([]byte, 32768*elemSize))

		// InternalNode1 at child 0
		var i1Child [64]uint64
		i1Child[0] = 1
		var i1Val [64]uint64
		for _, w := range i1Child {
			u64(w)
		}
		for _, w := range i1Val {
			u64(w)
		}
		u8(6)
		buf.Write(make([]byte, 4096*elemSize))

		// Leaf topology: 1 leaf at (0,0,0)
		var leafMask [8]uint64
		leafRaw := make([]byte, 512*elemSize)
		for c, val := range g.values {
			off := (c[0] << 6) | (c[1] << 3) | c[2]
			leafMask[off>>6] |= 1 << (off & 63)
			binary.LittleEndian.PutUint32(leafRaw[off*elemSize:], math.Float32bits(val))
		}
		for _, w := range leafMask {
			u64(w)
		}

		// Leaf buffer data: valueMask again, maskMeta=6, 512 values
		for _, w := range leafMask {
			u64(w)
		}
		u8(6)
		buf.Write(leafRaw)
	}
	return buf.Bytes()
}

func TestFogVolumeDensityGridLoadFormatsAndErrors(t *testing.T) {
	// 2x2x2 raw float32 + raw uint8 + raw uint16 + gzip + zlib
	densVals := []float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8}
	u8Vals := []byte{0, 51, 102, 153, 204, 255, 128, 64}
	u16Bytes := make([]byte, 16)
	for i := range 8 {
		binary.LittleEndian.PutUint16(u16Bytes[i*2:], uint16(i*8191))
	}

	vdbMulti := buildMinimalTestVDB([]struct {
		name   string
		values map[[3]int]float32
		vec3   bool
	}{
		{
			name: "density",
			values: map[[3]int]float32{
				{0, 0, 0}: 0.4,
				{3, 3, 3}: 0.9,
			},
		},
		{
			name: "flame",
			values: map[[3]int]float32{
				{1, 1, 1}: 0.85,
			},
		},
		{
			name:   "vel",
			values: map[[3]int]float32{{0, 0, 0}: 1.0},
			vec3:   true,
		},
	})

	fsys := fstest.MapFS{
		"volumes/d.f32":       {Data: encodeRawFloat32(densVals)},
		"volumes/d.f32.gz":    {Data: encodeGzip(encodeRawFloat32(densVals))},
		"volumes/d.f32.zlib":  {Data: encodeZlib(encodeRawFloat32(densVals))},
		"volumes/t.u8":        {Data: u8Vals},
		"volumes/f.u16":       {Data: u16Bytes},
		"volumes/fire.vdb":    {Data: vdbMulti},
		"volumes/short.raw":   {Data: []byte{1, 2, 3}},
		"volumes/bad.vdb":     {Data: []byte("not a vdb")},
		"volumes/bad.raw.gz":  {Data: []byte("not gzip")},
		"volumes/nan.f32":     {Data: encodeRawFloat32([]float32{float32(math.NaN()), 0, 0, 0, 0, 0, 0, 0})},
		"volumes/oversize.gz": {Data: encodeGzip(make([]byte, 64))},
	}
	assets := scenemodel.NewAssets(fsys)

	// 1. Raw gzip float32 + uint8 temp + uint16 flame (combined via max).
	yamlRaw := `version: 4
name: raw-grids
layers:
  - name: world
    objects:
      - id: cloud
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        fogVolume:
          density: 1.0
          densityGrid:
            path: volumes/d.f32.gz
            resolution: [2, 2, 2]
          temperatureGrid:
            path: volumes/t.u8
            format: raw_u8
            resolution: [2, 2, 2]
          flameGrid:
            path: volumes/f.u16
            format: raw_u16
            resolution: [2, 2, 2]
`
	doc, err := sceneformat.Parse([]byte(yamlRaw))
	if err != nil {
		t.Fatalf("Parse raw: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build raw: %v", err)
	}
	if len(built.FogVolumes) != 1 || built.FogVolumes[0].DensityGrid == nil || built.FogVolumes[0].Fire == nil {
		t.Fatalf("expected loaded DensityGrid and default Fire, got %+v", built.FogVolumes)
	}
	g := built.FogVolumes[0].DensityGrid
	if g.NX != 2 || g.NY != 2 || g.NZ != 2 || len(g.Density) != 8 || len(g.Temperature) != 8 {
		t.Fatalf("unexpected grid dims/len: %dx%dx%d d=%d t=%d", g.NX, g.NY, g.NZ, len(g.Density), len(g.Temperature))
	}
	if !(math.Abs(float64(g.Density[7]-0.8)) <= 1e-6) {
		t.Fatalf("g.Density[7] = %v, want 0.8", g.Density[7])
	}
	// Voxel 7: u8=64/255 (~0.251), u16=(7*8191)/65535 (~0.875) -> max should be ~0.875.
	if !(g.Temperature[7] >= 0.85) {
		t.Fatalf("g.Temperature[7] = %v, want max(temp, flame) ~0.875", g.Temperature[7])
	}

	// 2. Zlib-compressed raw grid.
	yamlZlib := `version: 4
name: zlib-grid
layers:
  - name: world
    objects:
      - id: zcloud
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        fogVolume:
          densityGrid:
            path: volumes/d.f32.zlib
            resolution: [2, 2, 2]
`
	docZ, err := sceneformat.Parse([]byte(yamlZlib))
	if err != nil {
		t.Fatalf("Parse zlib: %v", err)
	}
	builtZ, err := scenemodel.Build(docZ, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build zlib: %v", err)
	}
	if !(math.Abs(float64(builtZ.FogVolumes[0].DensityGrid.Density[3]-0.4)) <= 1e-6) {
		t.Fatalf("zlib Density[3] = %v, want 0.4", builtZ.FogVolumes[0].DensityGrid.Density[3])
	}

	// 3. OpenVDB multi-grid with smaller active flame bounds aligned to density bounds [0..3]^3.
	yamlVDB := `version: 4
name: vdb-grid
layers:
  - name: world
    objects:
      - id: vdb-fire
        scaleX: 4
        scaleY: 4
        scaleZ: 4
        fogVolume:
          density: 1.2
          densityGrid:
            path: volumes/fire.vdb
          flameGrid:
            path: volumes/fire.vdb
          fire:
            ignition: 0.1
            intensity: 2.0
`
	docV, err := sceneformat.Parse([]byte(yamlVDB))
	if err != nil {
		t.Fatalf("Parse vdb: %v", err)
	}
	builtV, err := scenemodel.Build(docV, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build vdb: %v", err)
	}
	vg := builtV.FogVolumes[0].DensityGrid
	if vg.NX != 4 || vg.NY != 4 || vg.NZ != 4 {
		t.Fatalf("VDB dims = %dx%dx%d, want 4x4x4", vg.NX, vg.NY, vg.NZ)
	}
	// Voxel (1,1,1) -> index 1 + 4*(1 + 4*1) = 21 should hold flame=0.85.
	if !(math.Abs(float64(vg.Temperature[21]-0.85)) <= 1e-5) {
		t.Fatalf("VDB flame at (1,1,1) = %v, want 0.85", vg.Temperature[21])
	}
	// Voxel (3,3,3) -> index 63 should hold density=0.9 and flame=0.
	if !(math.Abs(float64(vg.Density[63]-0.9)) <= 1e-5) || vg.Temperature[63] != 0 {
		t.Fatalf("VDB at (3,3,3): d=%v t=%v, want 0.9 and 0", vg.Density[63], vg.Temperature[63])
	}

	// 4. Error cases.
	errCases := []struct {
		name     string
		fv       *sceneformat.FogVolumeDoc
		resolver scenemodel.ModelResolver
		wantSub  string
	}{
		{
			name:     "nil resolver",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/fire.vdb"}},
			resolver: nil,
			wantSub:  "BytesResolver",
		},
		{
			name:     "missing file",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/missing.vdb"}},
			resolver: assets,
			wantSub:  "missing.vdb",
		},
		{
			name:     "truncated raw payload",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/short.raw", Resolution: [3]int{2, 2, 2}}},
			resolver: assets,
			wantSub:  "want 32",
		},
		{
			name:     "corrupt vdb",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/bad.vdb"}},
			resolver: assets,
			wantSub:  "OpenVDB",
		},
		{
			name:     "corrupt gzip",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/bad.raw.gz", Resolution: [3]int{2, 2, 2}}},
			resolver: assets,
			wantSub:  "gzip",
		},
		{
			name:     "oversized gzip stream",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/oversize.gz", Resolution: [3]int{2, 2, 2}}},
			resolver: assets,
			wantSub:  "exceeds expected",
		},
		{
			name:     "NaN in raw_f32",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/nan.f32", Resolution: [3]int{2, 2, 2}}},
			resolver: assets,
			wantSub:  "non-finite",
		},
		{
			name:     "unknown vdb grid name",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/fire.vdb", Grid: "no_such_grid"}},
			resolver: assets,
			wantSub:  "not found",
		},
		{
			name:     "vector vdb grid rejected",
			fv:       &sceneformat.FogVolumeDoc{DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/fire.vdb", Grid: "vel"}},
			resolver: assets,
			wantSub:  "vector type",
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			d := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "vol", FogVolume: tc.fv}},
				}},
			}
			_, err := scenemodel.Build(d, scene3d.NewNode("root"), tc.resolver)
			if err == nil {
				t.Fatalf("Build succeeded, want error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Build error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestRendererFogVolumeDensityGridMatchesCodeBuiltGrid(t *testing.T) {
	const (
		w  = 64
		h  = 48
		nx = 8
		ny = 8
		nz = 8
	)

	// Build a non-uniform 8x8x8 density + temperature grid.
	dens := make([]float32, nx*ny*nz)
	temp := make([]float32, nx*ny*nz)
	vdbDens := make(map[[3]int]float32)
	vdbTemp := make(map[[3]int]float32)
	for z := range nz {
		for y := range ny {
			for x := range nx {
				dx := (float32(x)+0.5)/float32(nx) - 0.5
				dy := (float32(y)+0.5)/float32(ny) - 0.5
				dz := (float32(z)+0.5)/float32(nz) - 0.5
				r2 := dx*dx + dy*dy + dz*dz
				idx := x + nx*(y+ny*z)
				d := float32(0)
				if r2 < 0.22 {
					d = (0.22 - r2) * 4.0
				}
				tm := float32(0)
				if r2 < 0.08 {
					tm = (0.08 - r2) * 12.0
				}
				dens[idx] = d
				temp[idx] = tm
				if d > 0 || (x == 0 && y == 0 && z == 0) || (x == nx-1 && y == ny-1 && z == nz-1) {
					vdbDens[[3]int{x, y, z}] = d
				}
				if tm > 0 {
					vdbTemp[[3]int{x, y, z}] = tm
				}
			}
		}
	}

	vdbBytes := buildMinimalTestVDB([]struct {
		name   string
		values map[[3]int]float32
		vec3   bool
	}{
		{name: "density", values: vdbDens},
		{name: "temperature", values: vdbTemp},
	})

	fsys := fstest.MapFS{
		"volumes/cloud.raw.gz": {Data: encodeGzip(encodeRawFloat32(dens))},
		"volumes/temp.raw.gz":  {Data: encodeGzip(encodeRawFloat32(temp))},
		"volumes/cloud.vdb":    {Data: vdbBytes},
	}

	renderFromYAML := func(gridYAML string) *image.RGBA {
		yamlSrc := `version: 4
name: density-parity
environment:
  ambientColor: '#ffffff'
  ambientIntensity: 0.6
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera:
          fov: 50
          near: 0.1
          far: 50
          current: true
      - id: sun
        rotX: -0.5
        rotY: -0.4
        light:
          kind: directional
          color: '#ffffff'
          intensity: 1.5
      - id: vol
        posZ: 0
        scaleX: 2.5
        scaleY: 2.5
        scaleZ: 2.5
        fogVolume:
          density: 1.4
          color: '#aabbcc'
          anisotropy: 0.2
` + gridYAML
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, ok := built.ActiveCamera(float32(w) / float32(h))
		if !ok {
			t.Fatal("missing active camera")
		}
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()
		hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
			Label:       "parity.hdr",
			Width:       w,
			Height:      h,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("NewHDRTarget: %v", err)
		}
		defer hdr.Close()
		renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:        "parity",
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth32Float,
			LinearOutput: true,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		renderer.SetViewport(float32(w), float32(h))
		tmPass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{
			Label:        "parity.tm",
			TargetFormat: dev.SurfaceFormat(),
		})
		if err != nil {
			t.Fatalf("NewToneMapPass: %v", err)
		}
		defer tmPass.Close()

		if _, err := renderer.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		if !renderer.HasDensityFogPipeline() {
			t.Fatal("expected HasDensityFogPipeline() == true")
		}
		enc := dev.BeginEncoder()
		renderer.RecordScene(enc, hdr.RenderPassDesc(core.RGB(0x000000), 1))
		p := enc.BeginRenderPass(gpu.RenderPassDesc{Label: "parity.display"})
		p.ClearColor(core.RGB(0x000000))
		if err := tmPass.DrawTarget(p, dev, hdr, render3d.ToneMapOptions{Operator: render3d.ToneMapNone, Exposure: 1}); err != nil {
			t.Fatalf("ToneMapPass: %v", err)
		}
		p.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		if err := renderer.Close(); err != nil {
			t.Fatalf("Close 1: %v", err)
		}
		if err := renderer.Close(); err != nil {
			t.Fatalf("Close 2: %v", err)
		}
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out
	}

	// Render code-built FogVolumeDensityGrid directly through render3d.FogVolumePass with identical camera, lights, and volume.
	renderCodeBuilt := func() *image.RGBA {
		yamlBase := `version: 4
name: code-ref
environment:
  ambientColor: '#ffffff'
  ambientIntensity: 0.6
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera:
          fov: 50
          near: 0.1
          far: 50
          current: true
      - id: sun
        rotX: -0.5
        rotY: -0.4
        light:
          kind: directional
          color: '#ffffff'
          intensity: 1.5
      - id: vol
        posZ: 0
        scaleX: 2.5
        scaleY: 2.5
        scaleZ: 2.5
        fogVolume:
          density: 1.4
          color: '#aabbcc'
          anisotropy: 0.2
`
		doc, err := sceneformat.Parse([]byte(yamlBase))
		if err != nil {
			t.Fatalf("Parse base: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build base: %v", err)
		}
		cam, _ := built.ActiveCamera(float32(w) / float32(h))
		lights := built.LightRig()
		rvBase, _ := built.FogVolumes[0].RuntimeVolume()

		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()
		hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
			Label:       "code.hdr",
			Width:       w,
			Height:      h,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("NewHDRTarget: %v", err)
		}
		defer hdr.Close()
		codeGrid := &render3d.FogVolumeDensityGrid{
			NX:          nx,
			NY:          ny,
			NZ:          nz,
			Density:     dens,
			Temperature: temp,
		}
		tex, err := render3d.UploadFogVolumeDensityTexture(nil, dev, "code.tex", codeGrid, false)
		if err != nil {
			t.Fatalf("UploadFogVolumeDensityTexture: %v", err)
		}
		defer render3d.CloseFogVolumeDensityTexture(tex)

		// Match sceneformat default ramp ["#000000", "#ff5a10", "#ffd27a"] converted to linear sRGB.
		srgbToLin := func(u uint8) float32 {
			c := float64(u) / 255.0
			if c <= 0.04045 {
				return float32(c / 12.92)
			}
			return float32(math.Pow((c+0.055)/1.055, 2.4))
		}
		fire := &render3d.FogVolumeFire{
			Ignition:  0.15,
			Intensity: 2.2,
			EmissionRamp: [][3]float32{
				{0, 0, 0},
				{srgbToLin(0xff), srgbToLin(0x5a), srgbToLin(0x10)},
				{srgbToLin(0xff), srgbToLin(0xd2), srgbToLin(0x7a)},
			},
		}
		rvBase.DensityVolume = &render3d.FogVolumeDensity{
			Texture: tex,
			Grid:    codeGrid,
			Fire:    fire,
		}
		pass, err := render3d.NewFogVolumePass(nil, dev, render3d.FogVolumePassOptions{
			Label:        "code.fv",
			ColorFormat:  gpu.FormatRGBA16Float,
			LinearOutput: true,
		})
		if err != nil {
			t.Fatalf("NewFogVolumePass: %v", err)
		}
		defer pass.Close()
		tmPass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{
			Label:        "code.tm",
			TargetFormat: dev.SurfaceFormat(),
		})
		if err != nil {
			t.Fatalf("NewToneMapPass: %v", err)
		}
		defer tmPass.Close()

		if _, err := pass.PrepareSlots(dev, cam, float32(w), float32(h), lights, nil, []render3d.FogVolume{rvBase}); err != nil {
			t.Fatalf("PrepareSlots: %v", err)
		}
		enc := dev.BeginEncoder()
		// Clear HDR target to black just like scenemodel.Renderer's opaque pass.
		p0 := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0x000000), 1))
		p0.End()
		if err := pass.Apply(dev, enc, hdr.ColorTexture(), hdr.DepthTexture()); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		p1 := enc.BeginRenderPass(gpu.RenderPassDesc{Label: "code.display"})
		p1.ClearColor(core.RGB(0x000000))
		if err := tmPass.DrawTarget(p1, dev, hdr, render3d.ToneMapOptions{Operator: render3d.ToneMapNone, Exposure: 1}); err != nil {
			t.Fatalf("ToneMapPass: %v", err)
		}
		p1.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		out := image.NewRGBA(sr.Image().Bounds())
		copy(out.Pix, sr.Image().Pix)
		return out
	}

	baseTex, baseBuf := render3d.ResourceTotals()
	rawImg := renderFromYAML(`          densityGrid:
            path: volumes/cloud.raw.gz
            resolution: [8, 8, 8]
          temperatureGrid:
            path: volumes/temp.raw.gz
            resolution: [8, 8, 8]
          fire:
            ignition: 0.15
            intensity: 2.2
`)
	vdbImg := renderFromYAML(`          densityGrid:
            path: volumes/cloud.vdb
          temperatureGrid:
            path: volumes/cloud.vdb
          fire:
            ignition: 0.15
            intensity: 2.2
`)
	codeImg := renderCodeBuilt()
	// Closing the renderers and the code-built texture must untrack their 3D density textures.
	if tex, buf := render3d.ResourceTotals(); tex != baseTex || buf != baseBuf {
		t.Fatalf("live GPU resources after closing = (%d tex, %d buf) bytes, want the baseline (%d, %d)", tex, buf, baseTex, baseBuf)
	}

	nonBlack := 0
	rawDiffs := 0
	vdbDiffs := 0
	for y := range h {
		for x := range w {
			c := codeImg.RGBAAt(x, y)
			if c.R > 0 || c.G > 0 || c.B > 0 {
				nonBlack++
			}
			if rawImg.RGBAAt(x, y) != c {
				rawDiffs++
			}
			if vdbImg.RGBAAt(x, y) != c {
				vdbDiffs++
			}
		}
	}
	if nonBlack < 50 {
		t.Fatalf("expected visible density volume pixels, got only %d non-black pixels", nonBlack)
	}
	if rawDiffs != 0 {
		t.Fatalf("scene raw densityGrid differed from code-built FogVolumeDensityGrid at %d pixels", rawDiffs)
	}
	if vdbDiffs != 0 {
		t.Fatalf("scene VDB densityGrid differed from code-built FogVolumeDensityGrid at %d pixels", vdbDiffs)
	}
}

func TestRendererFogVolumeDensityGridErrorWithoutTexture3D(t *testing.T) {
	fsys := fstest.MapFS{
		"volumes/d.f32": {Data: encodeRawFloat32(make([]float32, 8))},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "vol",
				FogVolume: &sceneformat.FogVolumeDoc{
					DensityGrid: &sceneformat.FogVolumeGridDoc{
						Path:       "volumes/d.f32",
						Resolution: [3]int{2, 2, 2},
					},
				},
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	no3D := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{Features: &gpu.Features{Depth32Float: true}})
	defer no3D.Close()
	r, err := scenemodel.NewRenderer(nil, no3D.Device(), built, scenemodel.RendererOptions{})
	if err == nil {
		_ = r.Close()
		t.Fatal("NewRenderer with densityGrid and no Texture3D succeeded, want error")
	}
	if !strings.Contains(err.Error(), "3D texture") {
		t.Fatalf("expected 3D texture error, got: %v", err)
	}
}

func TestLoadFogVolumeDensityGridOverflowEmptyNegativeAndFieldAttribution(t *testing.T) {
	// 1. 64-bit integer overflow: [1<<32, 1<<32, 1] overflows uint64(nx)*uint64(ny) to 0 on 64-bit platforms.
	t.Run("resolution overflow rejected", func(t *testing.T) {
		big := int(1) << (bits.UintSize / 2)
		fv := &sceneformat.FogVolumeDoc{
			DensityGrid: &sceneformat.FogVolumeGridDoc{
				Path:       "volumes/overflow.raw",
				Format:     sceneformat.FogVolumeGridRawFloat32,
				Resolution: [3]int{big, big, 1},
			},
		}
		_, err := scenemodel.LoadFogVolumeDensityGrid(fv, func(string) ([]byte, error) {
			return nil, nil
		})
		if err == nil {
			t.Fatal("LoadFogVolumeDensityGrid succeeded for overflowing resolution, want error")
		}
		if !strings.Contains(err.Error(), "exceeds max") {
			t.Fatalf("error = %q, want exceeds max", err.Error())
		}
		var gridErr *scenemodel.FogVolumeGridError
		if !errors.As(err, &gridErr) || gridErr.Field != "densityGrid" {
			t.Fatalf("expected FogVolumeGridError{Field: densityGrid}, got %#v", err)
		}
	})

	// 2. Empty/zero-active-voxel VDB fails cleanly.
	t.Run("empty VDB rejected", func(t *testing.T) {
		emptyVDB := buildMinimalTestVDB([]struct {
			name   string
			values map[[3]int]float32
			vec3   bool
		}{
			{name: "density", values: map[[3]int]float32{}},
		})
		fv := &sceneformat.FogVolumeDoc{
			DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/empty.vdb"},
		}
		_, err := scenemodel.LoadFogVolumeDensityGrid(fv, func(string) ([]byte, error) {
			return emptyVDB, nil
		})
		if err == nil {
			t.Fatal("LoadFogVolumeDensityGrid succeeded for empty VDB, want error")
		}
		if !strings.Contains(err.Error(), "empty") {
			t.Fatalf("error = %q, want empty bounds error", err.Error())
		}
	})

	// 3. Negative voxels in raw_f32 and VDB are clamped to 0 while positive voxels are preserved.
	t.Run("negative voxel clamping", func(t *testing.T) {
		rawVals := []float32{-1.5, 0.25, -0.01, 0.75, 0, -100, 1.2, 0.5}
		fvRaw := &sceneformat.FogVolumeDoc{
			DensityGrid: &sceneformat.FogVolumeGridDoc{
				Path:       "volumes/neg.f32",
				Resolution: [3]int{2, 2, 2},
			},
		}
		gRaw, err := scenemodel.LoadFogVolumeDensityGrid(fvRaw, func(string) ([]byte, error) {
			return encodeRawFloat32(rawVals), nil
		})
		if err != nil {
			t.Fatalf("LoadFogVolumeDensityGrid raw: %v", err)
		}
		wantRaw := []float32{0, 0.25, 0, 0.75, 0, 0, 1.2, 0.5}
		for i, want := range wantRaw {
			if gRaw.Density[i] != want {
				t.Fatalf("raw Density[%d] = %v, want %v", i, gRaw.Density[i], want)
			}
		}

		negVDB := buildMinimalTestVDB([]struct {
			name   string
			values map[[3]int]float32
			vec3   bool
		}{
			{
				name: "density",
				values: map[[3]int]float32{
					{0, 0, 0}: -2.0,
					{1, 0, 0}: 0.6,
				},
			},
		})
		fvVDB := &sceneformat.FogVolumeDoc{
			DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/neg.vdb"},
		}
		gVDB, err := scenemodel.LoadFogVolumeDensityGrid(fvVDB, func(string) ([]byte, error) {
			return negVDB, nil
		})
		if err != nil {
			t.Fatalf("LoadFogVolumeDensityGrid vdb: %v", err)
		}
		if gVDB.Density[0] != 0 || !(math.Abs(float64(gVDB.Density[1]-0.6)) <= 1e-6) {
			t.Fatalf("vdb Density = %v, want [0, 0.6]", gVDB.Density)
		}
	})

	// 4. Error field attribution points to temperatureGrid / flameGrid when those fail.
	t.Run("temperatureGrid and flameGrid error field attribution", func(t *testing.T) {
		validRaw := encodeRawFloat32(make([]float32, 8))
		fsys := fstest.MapFS{
			"volumes/d.f32":   {Data: validRaw},
			"volumes/bad.f32": {Data: []byte{1, 2, 3}},
		}
		assets := scenemodel.NewAssets(fsys)

		for _, tc := range []struct {
			field string
			fv    *sceneformat.FogVolumeDoc
		}{
			{
				field: "temperatureGrid",
				fv: &sceneformat.FogVolumeDoc{
					DensityGrid:     &sceneformat.FogVolumeGridDoc{Path: "volumes/d.f32", Resolution: [3]int{2, 2, 2}},
					TemperatureGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/bad.f32", Resolution: [3]int{2, 2, 2}},
				},
			},
			{
				field: "flameGrid",
				fv: &sceneformat.FogVolumeDoc{
					DensityGrid: &sceneformat.FogVolumeGridDoc{Path: "volumes/d.f32", Resolution: [3]int{2, 2, 2}},
					FlameGrid:   &sceneformat.FogVolumeGridDoc{Path: "volumes/bad.f32", Resolution: [3]int{2, 2, 2}},
				},
			},
		} {
			_, err := scenemodel.LoadFogVolumeDensityGrid(tc.fv, assets.Bytes)
			var gridErr *scenemodel.FogVolumeGridError
			if !errors.As(err, &gridErr) || gridErr.Field != tc.field {
				t.Fatalf("%s: LoadFogVolumeDensityGrid err = %#v, want FogVolumeGridError{Field: %q}", tc.field, err, tc.field)
			}

			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "vol", FogVolume: tc.fv}},
				}},
			}
			_, buildErr := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
			var fe *sceneformat.FieldError
			if !errors.As(buildErr, &fe) {
				t.Fatalf("%s: Build err = %T (%v), want *sceneformat.FieldError", tc.field, buildErr, buildErr)
			}
			if len(fe.Path) == 0 || fe.Path[len(fe.Path)-1] != tc.field {
				t.Fatalf("%s: FieldError.Path = %v, want trailing element %q", tc.field, fe.Path, tc.field)
			}
		}
	})
}
