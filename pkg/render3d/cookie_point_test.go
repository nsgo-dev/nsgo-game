package render3d_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// makeFaceCodedCubemap builds a 6-face sRGB cubemap where each face has a distinct base color
// and a bright marker in its top-left (u < 0.5, v < 0.5) corner so both face selection and
// per-face orientation (such as 3x4 vertical cross's 180-deg rotated -Z face) are testable.
func makeFaceCodedCubemap(faceSize int) *render3d.Cubemap {
	faceColors := [6]color.RGBA{
		{R: 240, G: 30, B: 30, A: 255},  // +X: red
		{R: 30, G: 220, B: 230, A: 255}, // -X: cyan
		{R: 30, G: 235, B: 40, A: 255},  // +Y: green
		{R: 230, G: 40, B: 220, A: 255}, // -Y: magenta
		{R: 40, G: 70, B: 245, A: 255},  // +Z: blue
		{R: 245, G: 220, B: 35, A: 255}, // -Z: yellow
	}
	cm := &render3d.Cubemap{SRGB: true}
	half := faceSize / 2
	for f := range 6 {
		img := image.NewRGBA(image.Rect(0, 0, faceSize, faceSize))
		base := faceColors[f]
		for y := range faceSize {
			for x := range faceSize {
				c := base
				if x < half && y < half {
					c = color.RGBA{
						R: uint8(min(int(base.R)+15, 255)),
						G: uint8(min(int(base.G)+15, 255)),
						B: uint8(min(int(base.B)+15, 255)),
						A: 255,
					}
					if x < half/2 && y < half/2 {
						c = color.RGBA{R: 255, G: 255, B: 255, A: 255}
					}
				}
				img.SetRGBA(x, y, c)
			}
		}
		cm.Faces[f] = img
	}
	return cm
}

// makeSingleFaceWhiteStrip builds a 6x1 cubemap strip where only the specified face is bright white and the other 5 faces are black.
func makeSingleFaceWhiteStrip(faceSize int, whiteFace gpu.CubeFace) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, faceSize*6, faceSize))
	for y := range faceSize {
		for x := range faceSize * 6 {
			img.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 255})
		}
	}
	ox := int(whiteFace) * faceSize
	for y := range faceSize {
		for x := range faceSize {
			img.SetRGBA(ox+x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	return img
}

func packCubemapVerticalStrip(cm *render3d.Cubemap) *image.RGBA {
	s := cm.Size()
	out := image.NewRGBA(image.Rect(0, 0, s, s*6))
	for f := range 6 {
		src := cm.Faces[f]
		for y := range s {
			for x := range s {
				out.SetRGBA(x, f*s+y, src.RGBAAt(x, y))
			}
		}
	}
	return out
}

func packCubemapHorizontalCross(cm *render3d.Cubemap) *image.RGBA {
	s := cm.Size()
	out := image.NewRGBA(image.Rect(0, 0, s*4, s*3))
	placements := [6][2]int{
		gpu.CubeFacePosX: {2, 1},
		gpu.CubeFaceNegX: {0, 1},
		gpu.CubeFacePosY: {1, 0},
		gpu.CubeFaceNegY: {1, 2},
		gpu.CubeFacePosZ: {1, 1},
		gpu.CubeFaceNegZ: {3, 1},
	}
	for f := range 6 {
		src := cm.Faces[f]
		ox, oy := placements[f][0]*s, placements[f][1]*s
		for y := range s {
			for x := range s {
				out.SetRGBA(ox+x, oy+y, src.RGBAAt(x, y))
			}
		}
	}
	return out
}

func packCubemapVerticalCross(cm *render3d.Cubemap) *image.RGBA {
	s := cm.Size()
	out := image.NewRGBA(image.Rect(0, 0, s*3, s*4))
	placements := [6][2]int{
		gpu.CubeFacePosX: {2, 1},
		gpu.CubeFaceNegX: {0, 1},
		gpu.CubeFacePosY: {1, 0},
		gpu.CubeFaceNegY: {1, 2},
		gpu.CubeFacePosZ: {1, 1},
		gpu.CubeFaceNegZ: {1, 3},
	}
	for f := range 6 {
		src := cm.Faces[f]
		ox, oy := placements[f][0]*s, placements[f][1]*s
		rot180 := gpu.CubeFace(f) == gpu.CubeFaceNegZ
		for y := range s {
			for x := range s {
				sx, sy := x, y
				if rot180 {
					sx, sy = s-1-x, s-1-y
				}
				out.SetRGBA(ox+x, oy+y, src.RGBAAt(sx, sy))
			}
		}
	}
	return out
}

func makeWallQuadMesh(normal math3d.Vec3, dist, size float32) render3d.Mesh {
	// Build a quad centered at -normal*dist facing along normal (inward toward the origin).
	center := normal.Scale(-dist)
	up := math3d.Vec3Up()
	if math.Abs(float64(normal.Y)) > 0.9 {
		up = math3d.Vec3{Z: 1}
	}
	right := up.Cross(normal).Norm()
	up = normal.Cross(right).Norm()
	hr := right.Scale(size * 0.5)
	hu := up.Scale(size * 0.5)
	p0 := center.Sub(hr).Sub(hu)
	p1 := center.Add(hr).Sub(hu)
	p2 := center.Add(hr).Add(hu)
	p3 := center.Sub(hr).Add(hu)
	return render3d.Mesh{
		Positions: []math3d.Vec3{p0, p1, p2, p3},
		Normals:   []math3d.Vec3{normal, normal, normal, normal},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestPointCookieLayoutsAndExplicitFaces(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cm := makeFaceCodedCubemap(16)
	stripH, err := render3d.PointCookieStripFromCubemap(cm)
	if err != nil {
		t.Fatalf("PointCookieStripFromCubemap: %v", err)
	}
	stripV := packCubemapVerticalStrip(cm)
	crossH := packCubemapHorizontalCross(cm)
	crossV := packCubemapVerticalCross(cm)

	var faceImgs [6]image.Image
	for i := range 6 {
		faceImgs[i] = cm.Faces[i]
	}

	texStripH, err := render3d.UploadTexture(nil, dev, stripH, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture stripH: %v", err)
	}
	defer texStripH.Close()
	texStripV, err := render3d.UploadTexture(nil, dev, stripV, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture stripV: %v", err)
	}
	defer texStripV.Close()
	texCrossH, err := render3d.UploadTexture(nil, dev, crossH, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture crossH: %v", err)
	}
	defer texCrossH.Close()
	texCrossV, err := render3d.UploadTexture(nil, dev, crossV, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture crossV: %v", err)
	}
	defer texCrossV.Close()
	texCube, err := render3d.UploadPointCookieCubemap(nil, dev, cm, render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadPointCookieCubemap: %v", err)
	}
	defer texCube.Close()
	texFaces, err := render3d.UploadPointCookieFaces(nil, dev, faceImgs, render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadPointCookieFaces: %v", err)
	}
	defer texFaces.Close()

	// Verify CubemapFromPointCookieImage decodes all 4 layouts equivalently.
	for name, img := range map[string]image.Image{
		"stripH": stripH,
		"stripV": stripV,
		"crossH": crossH,
		"crossV": crossV,
	} {
		decoded, err := render3d.CubemapFromPointCookieImage(img, true)
		if err != nil {
			t.Fatalf("CubemapFromPointCookieImage(%s): %v", name, err)
		}
		for f := range 6 {
			if !bytes.Equal(decoded.Faces[f].Pix, cm.Faces[f].Pix) {
				t.Errorf("CubemapFromPointCookieImage(%s) face %d pixels mismatch", name, f)
			}
		}
	}

	// Probe all 6 face centers, off-center asymmetric corners (detects 180-deg flip bugs on -Z!), and near-edge directions.
	probes := []math3d.Vec3{
		{X: 2, Y: 0, Z: 0},        // +X center
		{X: -2, Y: 0, Z: 0},       // -X center
		{X: 0, Y: 2, Z: 0},        // +Y center
		{X: 0, Y: -2, Z: 0},       // -Y center
		{X: 0, Y: 0, Z: 2},        // +Z center
		{X: 0, Y: 0, Z: -2},       // -Z center
		{X: 2, Y: 1.5, Z: 1.5},    // +X top-left white marker
		{X: 1.5, Y: 1.5, Z: -2},   // -Z top-left white marker (u < 0.25, v < 0.25)
		{X: -1.5, Y: -1.5, Z: -2}, // -Z bottom-right yellow
		{X: 2, Y: 1.99, Z: -1.99}, // +X corner edge
	}

	variants := []struct {
		name string
		tex  *render3d.GPUTexture
	}{
		{"stripV", texStripV},
		{"crossH", texCrossH},
		{"crossV", texCrossV},
		{"cubemap", texCube},
		{"faces", texFaces},
	}

	basePt := render3d.PointLight{Position: math3d.Vec3Zero(), Color: math3d.Vec3One(), Intensity: 1, Range: 10, Projector: texStripH}
	for _, p := range probes {
		want := render3d.EvaluatePointCookie(basePt, p)
		for _, v := range variants {
			pt := basePt
			pt.Projector = v.tex
			got := render3d.EvaluatePointCookie(pt, p)
			if !(math.Abs(float64(got.X-want.X)) <= 1e-5) || !(math.Abs(float64(got.Y-want.Y)) <= 1e-5) || !(math.Abs(float64(got.Z-want.Z)) <= 1e-5) {
				t.Errorf("layout %s probe %v: got %v, want %v", v.name, p, got, want)
			}
		}
	}

	// Nil projector and coincident position both return (1, 1, 1).
	plain := basePt
	plain.Projector = nil
	if got := render3d.EvaluatePointCookie(plain, math3d.Vec3{X: 1}); got != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Errorf("EvaluatePointCookie(nil) = %v, want (1,1,1)", got)
	}
	if got := render3d.EvaluatePointCookie(basePt, basePt.Position); got != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Errorf("EvaluatePointCookie(coincident) = %v, want (1,1,1)", got)
	}
}

func TestPointCookieValidationAndResourceCleanup(t *testing.T) {
	before := len(render3d.Resources())

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	strip := makeSingleFaceWhiteStrip(8, gpu.CubeFacePosX)

	closedTex, err := render3d.UploadTexture(nil, dev, strip, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	if err := closedTex.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	noCPUTex, err := render3d.UploadTexture(nil, dev, strip, render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexture noCPU: %v", err)
	}
	defer noCPUTex.Close()

	badDimsTex, err := render3d.UploadTexture(nil, dev, makeQuadrantCookieImage(16), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture square: %v", err)
	}
	defer badDimsTex.Close()

	validTex, err := render3d.UploadTexture(nil, dev, strip, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture valid: %v", err)
	}
	defer validTex.Close()

	badPoints := []struct {
		name string
		pt   render3d.PointLight
	}{
		{"closed", render3d.PointLight{Color: math3d.Vec3One(), Intensity: 1, Range: 10, Projector: closedTex}},
		{"no-cpu-pixels", render3d.PointLight{Color: math3d.Vec3One(), Intensity: 1, Range: 10, Projector: noCPUTex}},
		{"square-non-cubemap", render3d.PointLight{Color: math3d.Vec3One(), Intensity: 1, Range: 10, Projector: badDimsTex}},
		{"nan-rotation", render3d.PointLight{Color: math3d.Vec3One(), Intensity: 1, Range: 10, Rotation: math3d.Quat{X: float32(math.NaN()), W: 1}, Projector: validTex}},
		{"degenerate-rotation", render3d.PointLight{Color: math3d.Vec3One(), Intensity: 1, Range: 10, Rotation: math3d.Quat{W: 1e-10}, Projector: validTex}},
	}
	for _, tc := range badPoints {
		if err := tc.pt.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
			t.Errorf("PointLight.Validate(%s) = %v, want ErrInvalidLight", tc.name, err)
		}
		cl := render3d.NewPointClusterLight(math3d.Vec3Zero(), math3d.Vec3One(), 1, 10)
		cl.Rotation = tc.pt.Rotation
		cl.Projector = tc.pt.Projector
		if err := cl.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
			t.Errorf("ClusterLight.Validate(%s) = %v, want ErrInvalidClusterLight", tc.name, err)
		}
	}

	// Non-unit finite rotation is accepted and normalized consistently.
	rotY := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)
	scaledRot := math3d.Quat{X: rotY.X * 3, Y: rotY.Y * 3, Z: rotY.Z * 3, W: rotY.W * 3}
	validPt := render3d.PointLight{Color: math3d.Vec3One(), Intensity: 2, Range: 10, Rotation: scaledRot, Projector: validTex}
	if err := validPt.Validate(); err != nil {
		t.Fatalf("PointLight.Validate(valid scaled rot): %v", err)
	}
	cl, err := render3d.ClusterLightFromPoint(validPt)
	if err != nil {
		t.Fatalf("ClusterLightFromPoint: %v", err)
	}
	if cl.Projector != validTex || cl.Rotation != scaledRot {
		t.Fatalf("ClusterLightFromPoint did not preserve Projector/Rotation")
	}

	// Error path in NewLightBuffer leaves zero tracked resource leaks.
	_, err = render3d.NewLightBuffer(nil, dev, render3d.LightRig{
		Point: []render3d.PointLight{{Color: math3d.Vec3One(), Intensity: 1, Range: 10, Projector: badDimsTex}},
	}, render3d.LightBufferOptions{})
	if !errors.Is(err, render3d.ErrInvalidLight) {
		t.Fatalf("NewLightBuffer(bad point cookie) = %v, want ErrInvalidLight", err)
	}

	// Verify explicit cleanup of textures + light buffer leaks zero resources.
	lb, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{Point: []render3d.PointLight{validPt}}, render3d.LightBufferOptions{CookieTileSize: 16})
	if err != nil {
		t.Fatalf("NewLightBuffer(valid point cookie): %v", err)
	}
	if err := lb.Close(); err != nil {
		t.Fatalf("lb.Close: %v", err)
	}
	_ = noCPUTex.Close()
	_ = badDimsTex.Close()
	_ = validTex.Close()
	if after := len(render3d.Resources()); after != before {
		t.Errorf("render3d.Resources() leaked: before=%d after=%d", before, after)
	}
}

func TestPointCookieAtlasOverflowCoexistenceAndZeroAllocs(t *testing.T) {
	before := len(render3d.Resources())

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cfg := render3d.DefaultClusterConfig()
	cfg.CookieTileSize = 16
	sys, err := render3d.NewClusteredLightSystem(nil, dev, cfg)
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	defer func() {
		_ = sys.Close()
		if after := len(render3d.Resources()); after != before {
			t.Errorf("render3d.Resources() leaked after sys.Close: before=%d after=%d", before, after)
		}
	}()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 16, 1, 0.1, 30)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})

	pointTextures := make([]*render3d.GPUTexture, render3d.MaxPointCookieSlots+1)
	pointLights := make([]render3d.ClusterLight, 0, render3d.MaxPointCookieSlots+1)
	for i := range render3d.MaxPointCookieSlots + 1 {
		tex, err := render3d.UploadTexture(nil, dev, makeSingleFaceWhiteStrip(8, gpu.CubeFace(i%6)), render3d.TextureUpload{SRGB: true, Projector: true})
		if err != nil {
			t.Fatalf("UploadTexture point %d: %v", i, err)
		}
		pointTextures[i] = tex
		l := render3d.NewPointClusterLight(math3d.Vec3{X: float32(i) - 4, Y: 1}, math3d.Vec3One(), 4, 10)
		l.Projector = tex
		pointLights = append(pointLights, l)
	}
	defer func() {
		for _, tex := range pointTextures {
			_ = tex.Close()
		}
	}()

	spotTextures := make([]*render3d.GPUTexture, render3d.MaxSpotLights)
	spotLights := make([]render3d.ClusterLight, 0, render3d.MaxSpotLights)
	for i := range render3d.MaxSpotLights {
		tex, err := render3d.UploadTexture(nil, dev, makeQuadrantCookieImage(8), render3d.TextureUpload{SRGB: true, Projector: true})
		if err != nil {
			t.Fatalf("UploadTexture spot %d: %v", i, err)
		}
		spotTextures[i] = tex
		l := render3d.NewSpotClusterLight(math3d.Vec3{X: float32(i) - 4, Y: 3}, math3d.Vec3{Y: -1}, math3d.Vec3One(), 4, 10, 0.2, 0.6)
		l.Projector = tex
		spotLights = append(spotLights, l)
	}
	defer func() {
		for _, tex := range spotTextures {
			_ = tex.Close()
		}
	}()

	// Coexistence: 8 distinct spot cookies + 8 distinct point cookies succeed simultaneously.
	combined := append(append([]render3d.ClusterLight(nil), spotLights...), pointLights[:render3d.MaxPointCookieSlots]...)
	if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, combined); err != nil {
		t.Fatalf("UpdateCamera(8 spot + 8 point distinct cookies) = %v, want nil", err)
	}
	uploadsAfterFirst := sys.CookieAtlasUploads()
	if uploadsAfterFirst != uint64(render3d.MaxSpotLights+render3d.MaxPointCookieSlots) {
		t.Fatalf("CookieAtlasUploads = %d, want %d", uploadsAfterFirst, render3d.MaxSpotLights+render3d.MaxPointCookieSlots)
	}

	// Steady-state updates reuse all tiles with zero uploads and zero allocations.
	for range 4 {
		if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, combined); err != nil {
			t.Fatalf("repeated UpdateCamera: %v", err)
		}
	}
	if sys.CookieAtlasUploads() != uploadsAfterFirst {
		t.Errorf("CookieAtlasUploads grew on steady state: %d -> %d", uploadsAfterFirst, sys.CookieAtlasUploads())
	}
	allocs := testing.AllocsPerRun(20, func() {
		_, _ = sys.UpdateCamera(nil, cam, 16, 16, render3d.LightRig{}, combined)
	})
	if allocs != 0 {
		t.Errorf("steady-state UpdateCamera(nil) with point+spot cookies allocs = %v, want 0", allocs)
	}
	// Also verify spotCookieAtlas.pack adds zero allocations on the live GPU path:
	// steady-state UpdateCamera(dev) with 8 spot + 8 point cookies must allocate no more
	// than the exact same lights without projectors (which only allocate the copies queued by dev.WriteBuffer).
	plain := make([]render3d.ClusterLight, len(combined))
	copy(plain, combined)
	for i := range plain {
		plain[i].Projector = nil
	}
	if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, plain); err != nil {
		t.Fatalf("warm plain UpdateCamera(dev): %v", err)
	}
	plainAllocs := testing.AllocsPerRun(20, func() {
		if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, plain); err != nil {
			t.Fatalf("steady-state plain UpdateCamera(dev): %v", err)
		}
	})
	if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, combined); err != nil {
		t.Fatalf("warm cookie UpdateCamera(dev): %v", err)
	}
	cookieAllocs := testing.AllocsPerRun(20, func() {
		if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, combined); err != nil {
			t.Fatalf("steady-state cookie UpdateCamera(dev): %v", err)
		}
	})
	if !(cookieAllocs <= plainAllocs) {
		t.Errorf("steady-state UpdateCamera(dev) with point+spot cookies allocs = %v, plain = %v (want 0 extra allocs)", cookieAllocs, plainAllocs)
	}

	// Updating one point cookie's pixels refreshes only that slot.
	if err := pointTextures[0].UpdateImage(dev, makeSingleFaceWhiteStrip(8, gpu.CubeFaceNegY)); err != nil {
		t.Fatalf("UpdateImage: %v", err)
	}
	if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, combined); err != nil {
		t.Fatalf("UpdateCamera after UpdateImage: %v", err)
	}
	if sys.CookieAtlasUploads() != uploadsAfterFirst+1 {
		t.Errorf("CookieAtlasUploads after UpdateImage = %d, want %d", sys.CookieAtlasUploads(), uploadsAfterFirst+1)
	}

	// 9th distinct point cookie returns ErrInvalidLight.
	if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, pointLights); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Fatalf("UpdateCamera(%d distinct point cookies) = %v, want ErrInvalidLight", len(pointLights), err)
	}
}

func TestPointCookieGPUMatchesCPUAllSixFacesAndRotation(t *testing.T) {
	// Test both GPULightBuffer (LightRig) and ClusteredLightSystem (full + NoGPUCompute fallback)
	// across all 6 cubemap faces, face corners/edges, and 90-degree Y rotation.
	const w, h = 64, 64
	cm := makeFaceCodedCubemap(32)
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 0, Roughness: 1}

	type wallSpec struct {
		name   string
		normal math3d.Vec3 // inward normal pointing toward origin (light)
	}
	walls := []wallSpec{
		{"+X", math3d.Vec3{X: -1}},
		{"-X", math3d.Vec3{X: 1}},
		{"+Y", math3d.Vec3{Y: -1}},
		{"-Y", math3d.Vec3{Y: 1}},
		{"+Z", math3d.Vec3{Z: -1}},
		{"-Z", math3d.Vec3{Z: 1}},
	}

	rotations := []struct {
		name string
		rot  math3d.Quat
	}{
		{"identity", math3d.QuatIdentity()},
		{"rotY+90", math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)},
		{"rotX-45_rotY+30", math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(30)).Mul(math3d.QuatFromAxisAngle(math3d.Vec3Right(), math3d.DegToRad(-45)))},
	}

	absDiff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}

	// 1. GPULightBuffer (LightRig.Point) parity across all 6 faces, corners, and rotations.
	t.Run("LightRig", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		cookie, err := render3d.UploadPointCookieCubemap(nil, dev, cm, render3d.TextureUpload{Label: "faces", SRGB: true})
		if err != nil {
			t.Fatalf("UploadPointCookieCubemap: %v", err)
		}
		defer cookie.Close()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		defer drawBuf.Close()
		lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{CookieTileSize: 32})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer lightBuf.Close()
		pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
		if err != nil {
			t.Fatalf("NewLitPBRPipeline: %v", err)
		}
		defer pipe.Close()

		for _, rotCase := range rotations {
			rig := render3d.LightRig{
				Point: []render3d.PointLight{{
					Position:  math3d.Vec3Zero(),
					Color:     math3d.Vec3One(),
					Intensity: 10,
					Range:     12,
					Rotation:  rotCase.rot,
					Projector: cookie,
				}},
			}
			if err := lightBuf.Update(dev, rig); err != nil {
				t.Fatalf("lightBuf.Update(%s): %v", rotCase.name, err)
			}

			for _, wall := range walls {
				mesh, err := render3d.UploadMesh(nil, dev, makeWallQuadMesh(wall.normal, 2, 4), render3d.MeshUpload{})
				if err != nil {
					t.Fatalf("UploadMesh(%s): %v", wall.name, err)
				}
				up := math3d.Vec3Up()
				if math.Abs(float64(wall.normal.Y)) > 0.9 {
					up = math3d.Vec3{Z: 1}
				}
				eye := math3d.Vec3Zero()
				target := wall.normal.Scale(-2)
				cam := scene3d.NewOrthographicCamera(eye, 3.6, 1, 0.1, 10)
				cam.LookAt(target, up)
				camBuf.WriteCamera(cam)

				enc := dev.BeginEncoder()
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
				})
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				lightBuf.Bind(pass)
				pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
				mesh.Draw(pass)
				pass.End()
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				_ = mesh.Close()
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer(%s/%s): %v", rotCase.name, wall.name, err)
				}
				img := sr.Image()

				// Probe face center and 4 interior/near-edge quadrants.
				right := up.Cross(wall.normal).Norm()
				orthUp := wall.normal.Cross(right).Norm()
				viewDir := wall.normal // orthographic camera looks along -wall.normal, so viewDir toward eye is +wall.normal
				vp := cam.ViewProj()
				for _, off := range [][2]float32{{0, 0}, {-1.1, -1.1}, {1.1, -1.1}, {-1.1, 1.1}, {1.1, 1.1}} {
					wp := target.Add(right.Scale(off[0])).Add(orthUp.Scale(off[1]))
					clip := vp.MulVec4(wp.Vec4(1))
					px := int(math.Floor(float64((clip.X/clip.W + 1) * 0.5 * w)))
					py := int(math.Floor(float64((1 - clip.Y/clip.W) * 0.5 * h)))
					got := img.RGBAAt(px, py)
					ndcX := (float32(px)+0.5)/w*2 - 1
					ndcY := 1 - (float32(py)+0.5)/h*2
					// Reconstruct exact world point at pixel center on the wall plane.
					invVP, _ := vp.Inverse()
					rayP := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 0.5, W: 1})
					worldCenter := math3d.Vec3{X: rayP.X / rayP.W, Y: rayP.Y / rayP.W, Z: rayP.Z / rayP.W}
					// Project onto plane dot(p - target, wall.normal) == 0 along wall.normal.
					worldCenter = worldCenter.Sub(wall.normal.Scale(worldCenter.Sub(target).Dot(wall.normal)))

					wantLin := render3d.ShadePoint(worldCenter, wall.normal, viewDir, mat, rig)
					wantSRGB := render3d.LinearToSRGB(wantLin)
					wantR := uint8(math.Round(float64(wantSRGB.X) * 255))
					wantG := uint8(math.Round(float64(wantSRGB.Y) * 255))
					wantB := uint8(math.Round(float64(wantSRGB.Z) * 255))
					if absDiff(got.R, wantR) > 3 || absDiff(got.G, wantG) > 3 || absDiff(got.B, wantB) > 3 {
						t.Errorf("LightRig %s wall %s off %v px(%d,%d): GPU=(%d,%d,%d), CPU=(%d,%d,%d)",
							rotCase.name, wall.name, off, px, py, got.R, got.G, got.B, wantR, wantG, wantB)
					}
				}
			}
		}
	})

	// 2. ClusteredLightSystem (both full storage-buffer and NoGPUCompute fallback) parity with +X-only cookie & 90-deg Y rotation.
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"clustered-full", nil},
		{"clustered-fallback", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(prof.name, func(t *testing.T) {
			var (
				sys       *render3d.ClusteredLightSystem
				camBuf    *render3d.CameraBuffer
				drawBuf   *render3d.PBRDrawBuffer
				pipe      *gpu.Pipeline
				cookie    *render3d.GPUTexture
				wallPosX  *render3d.GPUMesh
				wallNegZ  *render3d.GPUMesh
				wallPosZ  *render3d.GPUMesh
				activeCam *scene3d.Camera
				activeW   *render3d.GPUMesh
				curLights []render3d.ClusterLight
			)

			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "point-cookie-clustered",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						var err error
						if cookie, err = render3d.UploadTexture(cx, d, makeSingleFaceWhiteStrip(32, gpu.CubeFacePosX), render3d.TextureUpload{SRGB: true, Projector: true}); err != nil {
							t.Fatalf("UploadTexture: %v", err)
						}
						cfg := render3d.DefaultClusterConfig()
						cfg.CookieTileSize = 32
						if sys, err = render3d.NewClusteredLightSystem(cx, d, cfg); err != nil {
							t.Fatalf("NewClusteredLightSystem: %v", err)
						}
						if wallPosX, err = render3d.UploadMesh(cx, d, makeWallQuadMesh(math3d.Vec3{X: -1}, 2, 4), render3d.MeshUpload{}); err != nil {
							t.Fatalf("UploadMesh +X: %v", err)
						}
						if wallNegZ, err = render3d.UploadMesh(cx, d, makeWallQuadMesh(math3d.Vec3{Z: 1}, 2, 4), render3d.MeshUpload{}); err != nil {
							t.Fatalf("UploadMesh -Z: %v", err)
						}
						if wallPosZ, err = render3d.UploadMesh(cx, d, makeWallQuadMesh(math3d.Vec3{Z: -1}, 2, 4), render3d.MeshUpload{}); err != nil {
							t.Fatalf("UploadMesh +Z: %v", err)
						}
						if camBuf, err = render3d.NewCameraBuffer(cx, d); err != nil {
							t.Fatalf("NewCameraBuffer: %v", err)
						}
						if drawBuf, err = render3d.NewPBRDrawBuffer(cx, d, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false); err != nil {
							t.Fatalf("NewPBRDrawBuffer: %v", err)
						}
						if pipe, err = render3d.NewClusteredLitPBRPipeline(cx, d, camBuf.Layout(), sys, drawBuf.Layout(), gpu.FormatDepth24Plus); err != nil {
							t.Fatalf("NewClusteredLitPBRPipeline: %v", err)
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						if activeCam == nil || activeW == nil {
							return
						}
						d := frame.Device()
						camBuf.WriteCamera(activeCam)
						if _, err := sys.UpdateCamera(d, activeCam, w, h, render3d.LightRig{}, curLights); err != nil {
							t.Fatalf("UpdateCamera: %v", err)
						}
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
							DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
						})
						pass.SetPipeline(pipe)
						pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
						sys.Bind(pass)
						pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
						activeW.Draw(pass)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)

			renderWall := func(normal math3d.Vec3, wallMesh *render3d.GPUMesh, rot math3d.Quat) color.RGBA {
				cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 3.0, 1, 0.1, 10)
				cam.LookAt(normal.Scale(-2), math3d.Vec3Up())
				activeCam = cam
				activeW = wallMesh
				cl, err := render3d.ClusterLightFromPoint(render3d.PointLight{
					Position:  math3d.Vec3Zero(),
					Color:     math3d.Vec3One(),
					Intensity: 10,
					Range:     12,
					Rotation:  rot,
					Projector: cookie,
				})
				if err != nil {
					t.Fatalf("ClusterLightFromPoint: %v", err)
				}
				curLights = []render3d.ClusterLight{cl}
				app.Advance(16 * time.Millisecond)
				shot, err := app.GPUReadPixels("id:point-cookie-clustered")
				if err != nil {
					t.Fatalf("GPUReadPixels: %v", err)
				}
				got := shot.RGBAAt(w/2, h/2)
				wantLin := render3d.ShadeClusteredPoint(normal.Scale(-2), normal, normal, mat, render3d.LightRig{}, curLights)
				wantSRGB := render3d.LinearToSRGB(wantLin)
				wantR := uint8(math.Round(float64(wantSRGB.X) * 255))
				if absDiff(got.R, wantR) > 3 {
					t.Errorf("%s normal=%v rot=%v: GPU R=%d, CPU R=%d", prof.name, normal, rot, got.R, wantR)
				}
				return got
			}

			// Identity rotation: +X wall lit, -Z and +Z walls dark.
			id := math3d.QuatIdentity()
			cPosX := renderWall(math3d.Vec3{X: -1}, wallPosX, id)
			cNegZ := renderWall(math3d.Vec3{Z: 1}, wallNegZ, id)
			cPosZ := renderWall(math3d.Vec3{Z: -1}, wallPosZ, id)
			if cPosX.R < 200 || cNegZ.R > 2 || cPosZ.R > 2 {
				t.Errorf("%s identity: +X=%v -Z=%v +Z=%v (want +X bright, -Z/+Z dark)", prof.name, cPosX, cNegZ, cPosZ)
			}

			// +90 deg around Y rotates local +X to world -Z: -Z wall lit, +X and +Z walls dark.
			rotPos90 := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)
			cPosX = renderWall(math3d.Vec3{X: -1}, wallPosX, rotPos90)
			cNegZ = renderWall(math3d.Vec3{Z: 1}, wallNegZ, rotPos90)
			cPosZ = renderWall(math3d.Vec3{Z: -1}, wallPosZ, rotPos90)
			if cNegZ.R < 200 || cPosX.R > 2 || cPosZ.R > 2 {
				t.Errorf("%s rotY+90: +X=%v -Z=%v +Z=%v (want -Z bright, +X/+Z dark)", prof.name, cPosX, cNegZ, cPosZ)
			}

			// -90 deg around Y rotates local +X to world +Z: +Z wall lit, +X and -Z walls dark.
			rotNeg90 := math3d.QuatFromAxisAngle(math3d.Vec3Up(), -math.Pi/2)
			cPosX = renderWall(math3d.Vec3{X: -1}, wallPosX, rotNeg90)
			cNegZ = renderWall(math3d.Vec3{Z: 1}, wallNegZ, rotNeg90)
			cPosZ = renderWall(math3d.Vec3{Z: -1}, wallPosZ, rotNeg90)
			if cPosZ.R < 200 || cPosX.R > 2 || cNegZ.R > 2 {
				t.Errorf("%s rotY-90: +X=%v -Z=%v +Z=%v (want +Z bright, +X/-Z dark)", prof.name, cPosX, cNegZ, cPosZ)
			}
		})
	}
}

func TestPointLightWithoutProjectorBitForBitIdentical(t *testing.T) {
	const w, h = 64, 64
	renderOnce := func(withClustered, forceFallback bool) []byte {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		mesh, err := render3d.UploadMesh(nil, dev, makeCookiePlaneMesh(8, 8), render3d.MeshUpload{})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		defer mesh.Close()
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 6, 1, 0.1, 20)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		camBuf.WriteCamera(cam)

		mat := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.7, Z: 0.6}, Metallic: 0.1, Roughness: 0.6}
		drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		defer drawBuf.Close()

		pt := render3d.PointLight{
			Position:  math3d.Vec3{X: 0.5, Y: 2.5, Z: -0.5},
			Color:     math3d.Vec3{X: 1, Y: 0.9, Z: 0.8},
			Intensity: 12,
			Range:     12,
		}

		var pipe *gpu.Pipeline
		var bindLights func(*gpu.RenderPass)
		if withClustered {
			cfg := render3d.DefaultClusterConfig()
			cfg.ForceFallback = forceFallback
			sys, err := render3d.NewClusteredLightSystem(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewClusteredLightSystem: %v", err)
			}
			defer sys.Close()
			cl, err := render3d.ClusterLightFromPoint(pt)
			if err != nil {
				t.Fatalf("ClusterLightFromPoint: %v", err)
			}
			if _, err := sys.UpdateCamera(dev, cam, w, h, render3d.LightRig{}, []render3d.ClusterLight{cl}); err != nil {
				t.Fatalf("UpdateCamera: %v", err)
			}
			pipe, err = render3d.NewClusteredLitPBRPipeline(nil, dev, camBuf.Layout(), sys, drawBuf.Layout(), gpu.FormatDepth24Plus)
			if err != nil {
				t.Fatalf("NewClusteredLitPBRPipeline: %v", err)
			}
			defer pipe.Close()
			bindLights = sys.Bind
		} else {
			lb, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{Point: []render3d.PointLight{pt}}, render3d.LightBufferOptions{})
			if err != nil {
				t.Fatalf("NewLightBuffer: %v", err)
			}
			defer lb.Close()
			pipe, err = render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lb.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
			if err != nil {
				t.Fatalf("NewLitPBRPipeline: %v", err)
			}
			defer pipe.Close()
			bindLights = lb.Bind
		}

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		bindLights(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		mesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		out := make([]byte, len(sr.Image().Pix))
		copy(out, sr.Image().Pix)
		return out
	}

	rigA := renderOnce(false, false)
	rigB := renderOnce(false, false)
	if !bytes.Equal(rigA, rigB) {
		t.Fatal("LightRig unprojected point light is not bit-for-bit deterministic")
	}
	clFull := renderOnce(true, false)
	clFall := renderOnce(true, true)
	if !bytes.Equal(clFull, clFall) {
		t.Fatal("Clustered full vs fallback unprojected point light differ")
	}
	if !bytes.Equal(rigA, clFull) {
		t.Fatal("LightRig vs Clustered unprojected point light differ")
	}
}

const sampleSymmetricDownlightIES = `IESNA:LM-63-2002
[TEST] NSGO_UNIT_TEST
[MANUFAC] NSGO
TILT=NONE
1 1000 1.0 4 1 1 2 0.1 0.1 0.1
1.0 1.0 12.0
0 30 60 90
0
1000 700 200 0
`

const sampleBilateralIES = `IESNA:LM-63-2002
TILT=NONE
1 1000 1.0 3 3 1 2 0 0 0
1.0 1.0 10.0
0 45 90
0 90 180
1000 1000 0
1000 500 0
1000 100 0
`

const sampleTiltIncludeIES = `IESNA:LM-63-1995
TILT=INCLUDE
1
2
0 90
1.0 1.0
1 500 1.0 2 1 1 2 0 0 0
1.0 1.0 5.0
0 90
0
500 0
`

func TestPointCookieIESParseBakeAndRender(t *testing.T) {
	prof, err := render3d.ParseIES([]byte(sampleSymmetricDownlightIES))
	if err != nil {
		t.Fatalf("ParseIES(downlight): %v", err)
	}
	// Nadir (-Y) is 0 deg -> 1.0; 30 deg -> 0.7; horizon (90 deg) and zenith (+Y) -> 0.0.
	if got := prof.Evaluate(math3d.Vec3{Y: -1}); !(math.Abs(float64(got-1.0)) <= 1e-4) {
		t.Errorf("IES Evaluate(-Y) = %v, want 1.0", got)
	}
	dir30 := math3d.Vec3{X: float32(math.Sin(math.Pi / 6)), Y: -float32(math.Cos(math.Pi / 6))}
	if got := prof.Evaluate(dir30); !(math.Abs(float64(got-0.7)) <= 1e-3) {
		t.Errorf("IES Evaluate(30 deg) = %v, want 0.7", got)
	}
	if got := prof.Evaluate(math3d.Vec3{X: 1}); got != 0 {
		t.Errorf("IES Evaluate(horizon +X) = %v, want 0", got)
	}
	if got := prof.Evaluate(math3d.Vec3{Y: 1}); got != 0 {
		t.Errorf("IES Evaluate(zenith +Y) = %v, want 0", got)
	}

	// Bilateral symmetry (0..180 deg): +X (phi=0) -> 1.0, +Z/-Z (phi=90/270) -> 0.5, -X (phi=180) -> 0.1 at theta=45 deg.
	bi, err := render3d.ParseIES([]byte(sampleBilateralIES))
	if err != nil {
		t.Fatalf("ParseIES(bilateral): %v", err)
	}
	c45 := float32(math.Sqrt2 * 0.5)
	if got := bi.Evaluate(math3d.Vec3{X: c45, Y: -c45, Z: 0}); !(math.Abs(float64(got-1.0)) <= 1e-3) {
		t.Errorf("bilateral phi=0 = %v, want 1.0", got)
	}
	if got := bi.Evaluate(math3d.Vec3{X: 0, Y: -c45, Z: c45}); !(math.Abs(float64(got-0.5)) <= 1e-3) {
		t.Errorf("bilateral phi=90 = %v, want 0.5", got)
	}
	if got := bi.Evaluate(math3d.Vec3{X: 0, Y: -c45, Z: -c45}); !(math.Abs(float64(got-0.5)) <= 1e-3) {
		t.Errorf("bilateral phi=270 (mirrored to 90) = %v, want 0.5", got)
	}
	if got := bi.Evaluate(math3d.Vec3{X: -c45, Y: -c45, Z: 0}); !(math.Abs(float64(got-0.1)) <= 1e-3) {
		t.Errorf("bilateral phi=180 = %v, want 0.1", got)
	}

	if _, err := render3d.ParseIES([]byte(sampleTiltIncludeIES)); err != nil {
		t.Fatalf("ParseIES(TILT=INCLUDE): %v", err)
	}

	for name, bad := range map[string]string{
		"empty":          "",
		"missing-tilt":   "IESNA:LM-63-2002\n1 100 1 1 1 1 1 0 0 0 1 1 1 0 0 100\n",
		"truncated":      "TILT=NONE\n1 1000 1 2 1\n",
		"negative-cd":    "TILT=NONE\n1 1000 1 2 1 1 2 0 0 0 1 1 10\n0 90\n0\n-5 100\n",
		"unsorted-angle": "TILT=NONE\n1 1000 1 2 1 1 2 0 0 0 1 1 10\n90 0\n0\n100 0\n",
	} {
		if _, err := render3d.ParseIES([]byte(bad)); !errors.Is(err, render3d.ErrInvalidLight) {
			t.Errorf("ParseIES(%s) = %v, want ErrInvalidLight", name, err)
		}
	}

	// Upload baked IES cubemap cookie and render floor (-Y) vs ceiling (+Y).
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	iesTex, err := render3d.UploadPointCookieIES(nil, dev, []byte(sampleSymmetricDownlightIES), 32, render3d.TextureUpload{Label: "ies"})
	if err != nil {
		t.Fatalf("UploadPointCookieIES: %v", err)
	}
	defer iesTex.Close()

	pt := render3d.PointLight{
		Position:  math3d.Vec3Zero(),
		Color:     math3d.Vec3One(),
		Intensity: 10,
		Range:     12,
		Projector: iesTex,
	}
	if cFloor := render3d.EvaluatePointCookie(pt, math3d.Vec3{Y: -2}); !(cFloor.X >= 0.95) {
		t.Errorf("IES cookie at floor (-Y) = %v, want near 1", cFloor)
	}
	if cCeil := render3d.EvaluatePointCookie(pt, math3d.Vec3{Y: 2}); !(cCeil.X <= 0.01) {
		t.Errorf("IES cookie at ceiling (+Y) = %v, want 0", cCeil)
	}

	lb, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{Point: []render3d.PointLight{pt}}, render3d.LightBufferOptions{CookieTileSize: 32})
	if err != nil {
		t.Fatalf("NewLightBuffer(IES): %v", err)
	}
	defer lb.Close()
	camBuf, _ := render3d.NewCameraBuffer(nil, dev)
	defer camBuf.Close()
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Roughness: 1}
	drawBuf, _ := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
	defer drawBuf.Close()
	pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lb.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
	if err != nil {
		t.Fatalf("NewLitPBRPipeline: %v", err)
	}
	defer pipe.Close()

	renderSurface := func(normal math3d.Vec3) color.RGBA {
		m, _ := render3d.UploadMesh(nil, dev, makeWallQuadMesh(normal, 2, 4), render3d.MeshUpload{})
		defer m.Close()
		cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 3, 1, 0.1, 10)
		cam.LookAt(normal.Scale(-2), math3d.Vec3{Z: 1})
		camBuf.WriteCamera(cam)
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lb.Bind(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		m.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return sr.Image().RGBAAt(16, 16)
	}

	floorPx := renderSurface(math3d.Vec3{Y: 1}) // floor at y=-2, normal +Y
	ceilPx := renderSurface(math3d.Vec3{Y: -1}) // ceiling at y=+2, normal -Y
	if floorPx.R < 200 || ceilPx.R > 2 {
		t.Errorf("IES GPU render: floor=%v ceiling=%v (want floor bright, ceiling dark)", floorPx, ceilPx)
	}
}

func TestParseIESHardeningSymmetryAndBOM(t *testing.T) {
	// 1. OOM / huge counts with truncated input must fail cleanly before allocation.
	hugeTruncated := "IESNA:LM-63-2002\nTILT=NONE\n1 1000 1.0 1000000 1000000 1 2 0 0 0\n1.0 1.0 10.0\n0\n0\n100\n"
	if _, err := render3d.ParseIES([]byte(hugeTruncated)); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Errorf("huge truncated IES = %v, want ErrInvalidLight", err)
	}

	// 2. +Inf overflow via multiplier * ballastFactor or candela * scale must be rejected (no NaN/panic).
	infScale := "IESNA:LM-63-2002\nTILT=NONE\n1 1000 1e308 2 1 1 2 0 0 0\n1e308 1.0 10.0\n0 90\n0\n100 0\n"
	if _, err := render3d.ParseIES([]byte(infScale)); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Errorf("+Inf scale IES = %v, want ErrInvalidLight", err)
	}
	infCandela := "IESNA:LM-63-2002\nTILT=NONE\n1 1000 10.0 2 1 1 2 0 0 0\n1.0 1.0 10.0\n0 90\n0\n1e308 0\n"
	if _, err := render3d.ParseIES([]byte(infCandela)); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Errorf("+Inf candela IES = %v, want ErrInvalidLight", err)
	}

	// 3. Evaluate guards against short Candela, non-finite MaxCandela, and non-finite candela values.
	badProfiles := []struct {
		name string
		prof render3d.IESProfile
	}{
		{"short-candela", render3d.IESProfile{VertAngles: []float64{0, 90}, HorizAngles: []float64{0, 180}, Candela: []float64{100}, MaxCandela: 100}},
		{"inf-max", render3d.IESProfile{VertAngles: []float64{0, 90}, HorizAngles: []float64{0}, Candela: []float64{100, 0}, MaxCandela: math.Inf(1)}},
		{"nan-max", render3d.IESProfile{VertAngles: []float64{0, 90}, HorizAngles: []float64{0}, Candela: []float64{100, 0}, MaxCandela: math.NaN()}},
		{"nan-value", render3d.IESProfile{VertAngles: []float64{0, 90}, HorizAngles: []float64{0}, Candela: []float64{math.NaN(), 0}, MaxCandela: 100}},
	}
	for _, tc := range badProfiles {
		if got := tc.prof.Evaluate(math3d.Vec3{Y: -1}); got != 0 {
			t.Errorf("%s Evaluate(-Y) = %v, want 0", tc.name, got)
		}
		// Must not panic when baking.
		if _, err := tc.prof.ToCubemap(4); err != nil {
			t.Errorf("%s ToCubemap(4) = %v", tc.name, err)
		}
	}

	// 4. PhotometricType != 1 (Type B = 2, Type A = 3) rejected with ErrInvalidLight.
	for _, ptype := range []string{"2", "3"} {
		src := "IESNA:LM-63-2002\nTILT=NONE\n1 1000 1.0 2 1 " + ptype + " 2 0 0 0\n1.0 1.0 10.0\n0 90\n0\n100 0\n"
		if _, err := render3d.ParseIES([]byte(src)); !errors.Is(err, render3d.ErrInvalidLight) {
			t.Errorf("PhotometricType %s = %v, want ErrInvalidLight", ptype, err)
		}
	}

	// 5. Negative Type C angles rejected.
	negAngle := "IESNA:LM-63-2002\nTILT=NONE\n1 1000 1.0 2 1 1 2 0 0 0\n1.0 1.0 10.0\n-10 90\n0\n100 0\n"
	if _, err := render3d.ParseIES([]byte(negAngle)); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Errorf("negative vertical angle = %v, want ErrInvalidLight", err)
	}

	// 6. Type C 90..270 bilateral symmetry folding across the 90-270 plane.
	bilateral90270 := `IESNA:LM-63-2002
TILT=NONE
1 1000 1.0 3 3 1 2 0 0 0
1.0 1.0 10.0
0 90 180
90 180 270
1000 1000 0
1000 500 0
1000 0 0
`
	prof90, err := render3d.ParseIES([]byte(bilateral90270))
	if err != nil {
		t.Fatalf("ParseIES(90..270): %v", err)
	}
	dirForPhi := func(deg float64) math3d.Vec3 {
		rad := math3d.DegToRad(float32(deg))
		return math3d.Vec3{X: float32(math.Cos(float64(rad))), Z: float32(math.Sin(float64(rad)))}
	}
	if a, b := prof90.Evaluate(dirForPhi(30)), prof90.Evaluate(dirForPhi(150)); !(math.Abs(float64(a-b)) <= 1e-4) {
		t.Errorf("90-270 bilateral symmetry: phi=30 (%v) != phi=150 (%v)", a, b)
	}
	if a, b := prof90.Evaluate(dirForPhi(330)), prof90.Evaluate(dirForPhi(210)); !(math.Abs(float64(a-b)) <= 1e-4) {
		t.Errorf("90-270 bilateral symmetry: phi=330 (%v) != phi=210 (%v)", a, b)
	}
	if got := prof90.Evaluate(dirForPhi(90)); !(math.Abs(float64(got-1.0)) <= 1e-4) {
		t.Errorf("90-270 phi=90 = %v, want 1.0", got)
	}
	if got := prof90.Evaluate(dirForPhi(270)); !(got <= 1e-4) {
		t.Errorf("90-270 phi=270 = %v, want 0.0", got)
	}

	// 7. UTF-8 BOM stripped cleanly + ToCubemap(1) samples face center (0.5, 0.5).
	bomSrc := append([]byte{0xEF, 0xBB, 0xBF}, []byte(sampleSymmetricDownlightIES)...)
	profBOM, err := render3d.ParseIES(bomSrc)
	if err != nil {
		t.Fatalf("ParseIES(UTF-8 BOM): %v", err)
	}
	cm1, err := profBOM.ToCubemap(1)
	if err != nil {
		t.Fatalf("ToCubemap(1): %v", err)
	}
	negY := cm1.Faces[gpu.CubeFaceNegY].RGBAAt(0, 0)
	posY := cm1.Faces[gpu.CubeFacePosY].RGBAAt(0, 0)
	if negY.R < 250 || posY.R > 2 {
		t.Errorf("ToCubemap(1) center samples: -Y=%v +Y=%v (want -Y ~255, +Y 0)", negY, posY)
	}
}

func TestPointCookieBoxDownsampling(t *testing.T) {
	// 3x4 vertical cross with 64px faces packed into a 16px atlas (4x downsample per axis):
	// +X face is a 1px checkerboard (0 and 255 alternating) so box filtering yields ~0.5 linear
	// (~186 sRGB) instead of 0 or 1 from point sampling; -Z face (which uses rot180 in 3x4 cross)
	// has bright top-half / dark bottom-half in final cubemap space.
	const srcFace = 64
	makeCross := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, srcFace*3, srcFace*4))
		// +X is at cell (2, 1)
		for y := range srcFace {
			for x := range srcFace {
				v := uint8(0)
				if (x+y)%2 == 0 {
					v = 255
				}
				img.SetRGBA(2*srcFace+x, srcFace+y, color.RGBA{R: v, G: v, B: v, A: 255})
			}
		}
		// -Z is at cell (1, 3) with rot180: top of cubemap -Z (v < 0.5) lives at bottom of cell (y >= srcFace/2).
		for y := range srcFace {
			for x := range srcFace {
				v := uint8(0)
				if y >= srcFace/2 {
					v = 255
				}
				img.SetRGBA(srcFace+x, 3*srcFace+y, color.RGBA{R: v, G: v, B: v, A: 255})
			}
		}
		return img
	}

	for _, srgb := range []bool{true, false} {
		name := "srgb"
		if !srgb {
			name = "linear"
		}
		t.Run(name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			tex, err := render3d.UploadTexture(nil, dev, makeCross(), render3d.TextureUpload{SRGB: srgb, Projector: true})
			if err != nil {
				t.Fatalf("UploadTexture: %v", err)
			}
			defer tex.Close()

			pt := render3d.PointLight{
				Position:  math3d.Vec3Zero(),
				Color:     math3d.Vec3One(),
				Intensity: 10,
				Range:     12,
				Projector: tex,
			}
			lb, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{Point: []render3d.PointLight{pt}}, render3d.LightBufferOptions{CookieTileSize: 16})
			if err != nil {
				t.Fatalf("NewLightBuffer: %v", err)
			}
			defer lb.Close()
			camBuf, _ := render3d.NewCameraBuffer(nil, dev)
			defer camBuf.Close()
			mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Roughness: 1}
			drawBuf, _ := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
			defer drawBuf.Close()
			pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lb.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
			if err != nil {
				t.Fatalf("NewLitPBRPipeline: %v", err)
			}
			defer pipe.Close()

			renderWall := func(normal math3d.Vec3) *image.RGBA {
				m, _ := render3d.UploadMesh(nil, dev, makeWallQuadMesh(normal, 2, 4), render3d.MeshUpload{})
				defer m.Close()
				cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 3.6, 1, 0.1, 10)
				cam.LookAt(normal.Scale(-2), math3d.Vec3Up())
				camBuf.WriteCamera(cam)
				enc := dev.BeginEncoder()
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
				})
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				lb.Bind(pass)
				pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
				m.Draw(pass)
				pass.End()
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				return sr.Image()
			}

			// +X checkerboard downsampled 4x must average to ~0.5 linear radiance (not 0 or full 255).
			posXImg := renderWall(math3d.Vec3{X: -1})
			px := posXImg.RGBAAt(16, 16)
			if px.R < 90 || px.R > 210 {
				t.Errorf("%s +X box-downsampled checkerboard pixel = %v, want mid-gray (90..210)", name, px)
			}

			// -Z wall (normal +Z, camera looking along -Z): upper half (y=8) must be bright, lower half (y=24) dark.
			negZImg := renderWall(math3d.Vec3{Z: 1})
			topPx := negZImg.RGBAAt(16, 8)
			botPx := negZImg.RGBAAt(16, 24)
			if topPx.R < 150 || botPx.R > 10 {
				t.Errorf("%s -Z rot180+box-downsampled wall: top=%v bottom=%v (want top bright, bottom dark)", name, topPx, botPx)
			}
		})
	}
}

func TestPointCookieReactiveScopeAndDeferredRetirement(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	before := len(render3d.Resources())

	ownerScope := core.NewRoot(core.RootOptions{})
	cookie, err := render3d.UploadTexture(ownerScope, dev, makeSingleFaceWhiteStrip(16, gpu.CubeFacePosX), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	// Create both LightBuffer and ClusteredLightSystem without cookies so Update triggers lazy atlas promotion.
	lb, err := render3d.NewLightBuffer(ownerScope, dev, render3d.LightRig{}, render3d.LightBufferOptions{CookieTileSize: 16})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	sys, err := render3d.NewClusteredLightSystem(ownerScope, dev, render3d.ClusterConfig{CookieTileSize: 16})
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	camBuf, err := render3d.NewCameraBuffer(ownerScope, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Roughness: 1}
	drawBuf, err := render3d.NewPBRDrawBuffer(ownerScope, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	pipe, err := render3d.NewLitPBRPipeline(ownerScope, dev, camBuf.Layout(), lb.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
	if err != nil {
		t.Fatalf("NewLitPBRPipeline: %v", err)
	}
	wallPosX, err := render3d.UploadMesh(ownerScope, dev, makeWallQuadMesh(math3d.Vec3{X: -1}, 2, 4), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh(+X): %v", err)
	}
	wallNegX, err := render3d.UploadMesh(ownerScope, dev, makeWallQuadMesh(math3d.Vec3{X: 1}, 2, 4), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh(-X): %v", err)
	}

	pt := render3d.PointLight{Position: math3d.Vec3Zero(), Color: math3d.Vec3One(), Intensity: 12, Range: 12, Projector: cookie}
	cl := render3d.NewPointClusterLight(math3d.Vec3Zero(), math3d.Vec3One(), 12, 12)
	cl.Projector = cookie
	cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 3.6, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{X: 2}, math3d.Vec3Up())

	// 1. Trigger lazy atlas promotion inside a transient reactive core.Effect that re-runs and disposes its previous scope.
	tick := core.NewSignal(ownerScope, 0)
	var effErr error
	ownerScope.Effect(func() {
		if tick.Get() == 0 {
			if err := lb.Update(dev, render3d.LightRig{Point: []render3d.PointLight{pt}}); err != nil {
				effErr = err
				return
			}
			if _, err := sys.UpdateCamera(dev, cam, 32, 32, render3d.LightRig{}, []render3d.ClusterLight{cl}); err != nil {
				effErr = err
				return
			}
		}
	})
	if effErr != nil {
		t.Fatalf("Effect promotion: %v", effErr)
	}
	// Re-run effect so the first iteration's child scope is disposed.
	tick.Set(1)

	// Render after transient effect scope disposal: both atlas & bind groups must still be alive.
	camBuf.WriteCamera(cam)
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	lb.Bind(pass)
	pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
	wallPosX.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("render after effect rerun: %v", err)
	}
	if px := sr.Image().RGBAAt(16, 16); px.R < 150 {
		t.Errorf("post-effect +X wall pixel = %v, want bright (>150)", px)
	}

	// 2. Multi-pass same-encoder deferred retirement: pass 1 uses placeholder atlas, Update promotes mid-encoder, pass 2 uses promoted atlas.
	lb2, err := render3d.NewLightBuffer(ownerScope, dev, render3d.LightRig{
		Point: []render3d.PointLight{{Position: math3d.Vec3Zero(), Color: math3d.Vec3One(), Intensity: 12, Range: 12}},
	}, render3d.LightBufferOptions{CookieTileSize: 16})
	if err != nil {
		t.Fatalf("NewLightBuffer(lb2): %v", err)
	}
	enc2 := dev.BeginEncoder()
	pass1 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass1.SetPipeline(pipe)
	pass1.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	lb2.Bind(pass1)
	pass1.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
	wallPosX.Draw(pass1)
	pass1.End()

	// Promote lb2's atlas from 1x1 placeholder to cubemap atlas before enc2 is submitted.
	if err := lb2.Update(dev, render3d.LightRig{Point: []render3d.PointLight{pt}}); err != nil {
		t.Fatalf("lb2.Update mid-encoder: %v", err)
	}
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass2.SetPipeline(pipe)
	pass2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	lb2.Bind(pass2)
	pass2.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
	wallNegX.Draw(pass2)
	wallPosX.Draw(pass2)
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("same-encoder multi-pass submit: %v", err)
	}
	if px := sr.Image().RGBAAt(16, 16); px.R < 150 {
		t.Errorf("same-encoder pass2 +X pixel = %v, want bright (>150)", px)
	}
	lb.BeginFrame()
	lb2.BeginFrame()
	sys.BeginFrame()

	ownerScope.Dispose()
	if after := len(render3d.Resources()); after != before {
		t.Errorf("render3d.Resources() leaked: before=%d after=%d", before, after)
	}
}

func TestPointCookieAllLitShadersParity(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cookie, err := render3d.UploadTexture(nil, dev, makeSingleFaceWhiteStrip(16, gpu.CubeFacePosX), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer cookie.Close()

	pt := render3d.PointLight{Position: math3d.Vec3Zero(), Color: math3d.Vec3One(), Intensity: 12, Range: 12, Projector: cookie}
	lb, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{Point: []render3d.PointLight{pt}}, render3d.LightBufferOptions{CookieTileSize: 16})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer lb.Close()
	camBuf, _ := render3d.NewCameraBuffer(nil, dev)
	defer camBuf.Close()

	// 1. ExtendedMaterialLitWGSL (NewExtendedMaterialPipeline with LightLayout).
	t.Run("ExtendedMaterialLit", func(t *testing.T) {
		extDefs, err := render3d.NewExtendedMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
		if err != nil {
			t.Fatalf("NewExtendedMaterialDefaults: %v", err)
		}
		defer extDefs.Close()
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{1, 1, 1, 1}
		m.MetallicFactor = 0
		m.RoughnessFactor = 1
		m.ClearcoatFactor = 0.2
		extMat, err := render3d.NewGPUExtendedMaterial(nil, dev, extDefs, m, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUExtendedMaterial: %v", err)
		}
		defer extMat.Close()
		pipe, err := render3d.NewExtendedMaterialPipeline(nil, dev, camBuf.Layout(), extDefs.Layout(), render3d.ExtendedMaterialPipelineOptions{
			LightLayout: lb.Layout(),
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewExtendedMaterialPipeline: %v", err)
		}
		defer pipe.Close()

		sample := func(normal math3d.Vec3) color.RGBA {
			wm, _ := render3d.UploadMesh(nil, dev, makeWallQuadMesh(normal, 2, 4), render3d.MeshUpload{})
			defer wm.Close()
			cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 3.6, 1, 0.1, 10)
			cam.LookAt(normal.Scale(-2), math3d.Vec3Up())
			camBuf.WriteCamera(cam)
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			pass.SetBindGroup(render3d.MaterialGroup, extMat.BindGroup())
			pass.SetBindGroup(render3d.ExtendedLightGroup, lb.BindGroup())
			wm.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return sr.Image().RGBAAt(w/2, h/2)
		}
		posX := sample(math3d.Vec3{X: -1})
		negX := sample(math3d.Vec3{X: 1})
		if posX.R < 150 || negX.R > 2 {
			t.Errorf("ExtendedMaterialLit: +X=%v -X=%v (want +X bright, -X dark)", posX, negX)
		}
	})

	// 2. PBRLightmapWGSL (NewPBRLightmapPipeline with dynamic LightRig point projector).
	t.Run("PBRLightmap", func(t *testing.T) {
		matDefs, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
		if err != nil {
			t.Fatalf("NewMaterialDefaults: %v", err)
		}
		defer matDefs.Close()
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{1, 1, 1, 1}
		m.MetallicFactor = 0
		m.RoughnessFactor = 1
		mat, err := render3d.NewGPUMaterial(nil, dev, matDefs, m, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUMaterial: %v", err)
		}
		defer mat.Close()
		blackLM := image.NewRGBA(image.Rect(0, 0, 2, 2))
		for i := 3; i < len(blackLM.Pix); i += 4 {
			blackLM.Pix[i] = 255
		}
		lmTex, err := render3d.UploadTexture(nil, dev, blackLM, render3d.TextureUpload{})
		if err != nil {
			t.Fatalf("UploadTexture(lm): %v", err)
		}
		defer lmTex.Close()
		lmCfg := render3d.DefaultPBRLightmap()
		lmCfg.Lightmap = lmTex
		lmCfg.LightmapSampler = matDefs.Sampler()
		gpuLM, err := render3d.NewGPUPBRLightmap(nil, dev, lmCfg, render3d.PBRLightmapOptions{})
		if err != nil {
			t.Fatalf("NewGPUPBRLightmap: %v", err)
		}
		defer gpuLM.Close()
		pipe, err := render3d.NewPBRLightmapPipeline(nil, dev, camBuf.Layout(), lb.Layout(), matDefs.Layout(), gpuLM.Layout(), render3d.PBRLightmapPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewPBRLightmapPipeline: %v", err)
		}
		defer pipe.Close()

		sample := func(normal math3d.Vec3) color.RGBA {
			wm := makeWallQuadMesh(normal, 2, 4)
			lmMesh := render3d.LightmapMesh{
				Positions: wm.Positions,
				Normals:   wm.Normals,
				UV0:       wm.UVs,
				UV1:       wm.UVs,
				Indices:   wm.Indices,
			}
			gm, err := render3d.UploadLightmapMesh(nil, dev, lmMesh, render3d.MeshUpload{})
			if err != nil {
				t.Fatalf("UploadLightmapMesh: %v", err)
			}
			defer gm.Close()
			cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 3.6, 1, 0.1, 10)
			cam.LookAt(normal.Scale(-2), math3d.Vec3Up())
			camBuf.WriteCamera(cam)
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			lb.Bind(pass)
			pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, mat.BindGroup())
			gpuLM.Bind(pass)
			gm.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return sr.Image().RGBAAt(w/2, h/2)
		}
		posX := sample(math3d.Vec3{X: -1})
		negX := sample(math3d.Vec3{X: 1})
		if posX.R < 150 || negX.R > 2 {
			t.Errorf("PBRLightmap: +X=%v -X=%v (want +X bright, -X dark)", posX, negX)
		}
	})

	// 3. MaterialFeaturesWGSL (rig) & ClusteredFeaturesWGSL (clustered).
	t.Run("MaterialFeaturesRigAndClustered", func(t *testing.T) {
		sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.ClusterConfig{CookieTileSize: 16})
		if err != nil {
			t.Fatalf("NewClusteredLightSystem: %v", err)
		}
		defer sys.Close()
		cl := render3d.NewPointClusterLight(math3d.Vec3Zero(), math3d.Vec3One(), 12, 12)
		cl.Projector = cookie

		drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
			BaseColor: math3d.Vec3One(),
			Roughness: 1,
		}), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		defer drawBuf.Close()

		const sharedHead = `
struct PBRDrawU {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}
@group(2) @binding(0) var<uniform> draw_u: PBRDrawU;
struct VIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
struct VOut { @builtin(position) clip: vec4<f32>, @location(0) world_pos: vec3<f32>, @location(1) world_normal: vec3<f32> }
@vertex fn vs_main(in: VIn) -> VOut {
	var out: VOut;
	let wp = draw_u.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * wp;
	out.world_pos = wp.xyz;
	out.world_normal = (draw_u.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	return out;
}
`
		const rigFeatFrag = sharedHead + `
@fragment fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	let view_dir = camera.eye.xyz - in.world_pos;
	let col = shade_pbr_features_layered_spots_ao(in.world_pos, in.world_normal, material_fallback_tangent(normalize(in.world_normal)), view_dir, vec3<f32>(1.0, 1.0, 1.0), 0.0, 1.0, 1.0, 1.0, vec4<f32>(1.0, 1.0, 1.0, 1.0), 1u, 1.0, vec4<f32>(0.0, 0.0, 0.0, 0.0), vec3<f32>(0.0, 0.0, 0.0));
	return vec4<f32>(linear_to_srgb(col), 1.0);
}
`
		const clFeatFrag = sharedHead + `
@fragment fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	let view_dir = camera.eye.xyz - in.world_pos;
	let col = shade_pbr_clustered_features_layered_spots_ao(in.world_pos, in.world_normal, material_fallback_tangent(normalize(in.world_normal)), view_dir, vec3<f32>(1.0, 1.0, 1.0), 0.0, 1.0, 1.0, 1.0, vec4<f32>(1.0, 1.0, 1.0, 1.0), in.clip, 1u, 1.0, vec4<f32>(0.0, 0.0, 0.0, 0.0), vec3<f32>(0.0, 0.0, 0.0));
	return vec4<f32>(linear_to_srgb(col), 1.0);
}
`
		buildPipe := func(label, src string, layouts []*gpu.BindGroupLayout) *gpu.Pipeline {
			mod, err := gpu.CompileWGSL(src)
			if err != nil {
				t.Fatalf("CompileWGSL(%s): %v", label, err)
			}
			pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:         label,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
				Layouts:       layouts,
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
				Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
				DepthStencil:  render3d.DepthStencilState(gpu.FormatDepth24Plus, true, false),
			})
			if err != nil {
				t.Fatalf("CreatePipeline(%s): %v", label, err)
			}
			return pipe
		}

		rigSrc := render3d.CameraWGSL + render3d.LightWGSL + render3d.MaterialFeaturesWGSL + rigFeatFrag
		rigPipe := buildPipe("rig-features", rigSrc, []*gpu.BindGroupLayout{camBuf.Layout(), lb.Layout(), drawBuf.Layout()})
		defer rigPipe.Close()

		clSrc := render3d.CameraWGSL + sys.BindingsWGSL() + render3d.MaterialFeaturesWGSL + render3d.ClusteredFeaturesWGSL(sys.IsFallback()) + clFeatFrag
		clPipe := buildPipe("clustered-features", clSrc, []*gpu.BindGroupLayout{camBuf.Layout(), sys.Layout(), drawBuf.Layout()})
		defer clPipe.Close()

		sampleFeat := func(clustered bool, normal math3d.Vec3) color.RGBA {
			m, _ := render3d.UploadMesh(nil, dev, makeWallQuadMesh(normal, 2, 4), render3d.MeshUpload{})
			defer m.Close()
			cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 3.6, 1, 0.1, 10)
			cam.LookAt(normal.Scale(-2), math3d.Vec3Up())
			camBuf.WriteCamera(cam)
			if clustered {
				if _, err := sys.UpdateCamera(dev, cam, w, h, render3d.LightRig{}, []render3d.ClusterLight{cl}); err != nil {
					t.Fatalf("sys.UpdateCamera: %v", err)
				}
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			if clustered {
				pass.SetPipeline(clPipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				sys.Bind(pass)
				pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
			} else {
				pass.SetPipeline(rigPipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				lb.Bind(pass)
				pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
			}
			m.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("MaterialFeatures(clustered=%v): %v", clustered, err)
			}
			return sr.Image().RGBAAt(w/2, h/2)
		}

		for _, clustered := range []bool{false, true} {
			posX := sampleFeat(clustered, math3d.Vec3{X: -1})
			negX := sampleFeat(clustered, math3d.Vec3{X: 1})
			if posX.R < 150 || negX.R > 2 {
				t.Errorf("MaterialFeatures(clustered=%v): +X=%v -X=%v (want +X bright, -X dark)", clustered, posX, negX)
			}
		}
	})
}
