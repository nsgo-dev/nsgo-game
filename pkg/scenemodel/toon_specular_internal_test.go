package scenemodel

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	specWidth  = 128
	specHeight = 96
	// specClear is the clear color of the specular renders.
	specClear = 0x10141c
)

// specCamera is a camera placement for the specular sphere scene, as the camera object's keys.
type specCamera string

const (
	specFront specCamera = "posZ: 3"
	// specSide looks at the sphere from 42 degrees to its right.
	specSide specCamera = "\"x\": 2\n        posZ: 2.2\n        rotY: 0.7378"
)

// buildToonSpecularSphere builds a three-band toon sphere with the toon block toon (indented for the block's keys) seen from cam.
func buildToonSpecularSphere(t *testing.T, toon string, cam specCamera) *Built {
	t.Helper()
	scene := fmt.Sprintf(`version: 4
name: ToonSpecular
environment:
  ambientColor: '#243040'
  ambientIntensity: 0.35
  iblIntensity: 0
  tonemapping: none
  exposure: 1
layers:
  - name: main
    objects:
      - id: cam
        %s
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
      - id: ball
        mesh: sphere
        material: materials/cel.material.yaml
`, cam)
	doc, err := sceneformat.Parse([]byte(scene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	fsys := fstest.MapFS{"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n  " + toon)}}
	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// renderToonSpecular draws built lit on the software GPU.
func renderToonSpecular(t *testing.T, built *Built) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(specWidth, specHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := NewRenderer(nil, dev, built, RendererOptions{Label: "toon-specular"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam, ok := built.ActiveCamera(float32(specWidth) / float32(specHeight))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(specClear)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

// specHit is the sphere surface a pixel of a specular render shows.
type specHit struct {
	x, y    int
	n, v    math3d.Vec3
	visible bool
}

// toonSpecularHits casts a ray through the center of every pixel of built's camera view and returns the sphere surface each hits, interpolating the vertex normals the rasterizer does.
func toonSpecularHits(t *testing.T, built *Built) []specHit {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(specWidth) / float32(specHeight))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	d := built.Drawables[0]
	mesh, world := d.Parts[0].Mesh, d.Node.WorldMatrix()
	invVP, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("singular ViewProj")
	}
	var hits []specHit
	for y := range specHeight {
		for x := range specWidth {
			ndcX := (float32(x)+0.5)/specWidth*2 - 1
			ndcY := 1 - (float32(y)+0.5)/specHeight*2
			nearH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 0, W: 1})
			farH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 1, W: 1})
			orig := nearH.XYZ().Scale(1 / nearH.W)
			dir := farH.XYZ().Scale(1 / farH.W).Sub(orig).Norm()
			best := float32(math.MaxFloat32)
			hit := specHit{x: x, y: y}
			for i := 0; i+2 < len(mesh.Indices); i += 3 {
				i0, i1, i2 := mesh.Indices[i], mesh.Indices[i+1], mesh.Indices[i+2]
				p0 := world.TransformPoint(mesh.Positions[i0])
				e1, e2 := world.TransformPoint(mesh.Positions[i1]).Sub(p0), world.TransformPoint(mesh.Positions[i2]).Sub(p0)
				h := dir.Cross(e2)
				a := e1.Dot(h)
				if a > -1e-7 && a < 1e-7 {
					continue
				}
				s := orig.Sub(p0)
				u := s.Dot(h) / a
				q := s.Cross(e1)
				v := dir.Dot(q) / a
				if u < 0 || u > 1 || v < 0 || u+v > 1 {
					continue
				}
				if th := e2.Dot(q) / a; th > 1e-4 && th < best {
					best = th
					pos := orig.Add(dir.Scale(th))
					hit.n = mesh.Normals[i0].Scale(1 - u - v).Add(mesh.Normals[i1].Scale(u)).Add(mesh.Normals[i2].Scale(v)).Norm()
					hit.v = cam.Pos.Sub(pos).Norm()
					hit.visible = true
				}
			}
			if hit.visible {
				hits = append(hits, hit)
			}
		}
	}
	return hits
}

// specLight returns the sun's unit direction toward the surface's light, its color times intensity, and the ambient light of built.
func specLight(built *Built) (toLight, light, ambient math3d.Vec3) {
	rig, _ := built.SceneLights()
	dl := rig.Directional[0]
	return dl.Direction.Norm().Scale(-1), dl.Color.Scale(dl.Intensity), rig.Ambient.Color.Scale(rig.Ambient.Intensity)
}

// specAxis returns the sphere's local Y axis in world space, the strand axis the toon shader reads from its model matrix.
func specAxis(built *Built) math3d.Vec3 {
	return built.Drawables[0].Node.WorldMatrix().TransformDir(math3d.Vec3{Y: 1}).Norm()
}

// checkToonSpecularParity compares every pixel of img that shows the sphere away from a band edge, a specular edge and the silhouette with the CPU reference, toonBand for the diffuse bands and toonSpecular for the highlight, and returns the hits whose reference highlight is full.
func checkToonSpecularParity(t *testing.T, built *Built, img *image.RGBA) []specHit {
	t.Helper()
	m := built.Drawables[0].Parts[0].Material
	toLight, light, ambient := specLight(built)
	axis := specAxis(built)
	bands, _ := toonEdges(m.Toon)
	var full []specHit
	compared, mismatches := 0, 0
	for _, h := range toonSpecularHits(t, built) {
		ndl := h.n.Dot(toLight)
		if h.n.Dot(h.v) < 0.12 {
			continue
		}
		if scaled := ndl * float32(bands); ndl > 0 && math.Abs(float64(scaled)-math.Round(float64(scaled))) < 0.08 {
			continue
		}
		f := toonSpecular(m.Toon, h.n, toLight, h.v, axis, 1)
		if f > 0 && f < 1 {
			continue
		}
		if f == 1 {
			full = append(full, h)
		}
		band := toonBand(m.Toon, ndl, 1)
		var want [3]uint8
		for c, base := range [3]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z} {
			l := [3]float32{light.X, light.Y, light.Z}[c]
			lin := base*(l*band+[3]float32{ambient.X, ambient.Y, ambient.Z}[c]) + [3]float32{m.Toon.Specular.X, m.Toon.Specular.Y, m.Toon.Specular.Z}[c]*l*f
			want[c] = uint8(math.Round(float64(render3d.LinearToSRGBChannel(lin)) * 255))
		}
		got := img.RGBAAt(h.x, h.y)
		compared++
		if specAbs(int(got.R)-int(want[0])) > 3 || specAbs(int(got.G)-int(want[1])) > 3 || specAbs(int(got.B)-int(want[2])) > 3 {
			if mismatches < 5 {
				t.Errorf("pixel (%d,%d) N·L %.3f specular %.0f: got %v, want %v", h.x, h.y, ndl, f, got, want)
			}
			mismatches++
		}
	}
	if mismatches > 0 {
		t.Fatalf("%d of %d sampled pixels diverged from the CPU reference beyond 3", mismatches, compared)
	}
	if len(full) < 20 {
		t.Fatalf("only %d sampled pixels lie in the full highlight, want at least 20", len(full))
	}
	return full
}

// meanNormal returns the normalized mean normal of hits.
func meanNormal(hits []specHit) math3d.Vec3 {
	var sum math3d.Vec3
	for _, h := range hits {
		sum = sum.Add(h.n)
	}
	return sum.Norm()
}

// highlightPixels returns the pixels where spec is brighter in red than plain by more than lo and at most hi of the largest such difference, which plain and spec, renders of one view without and with a highlight, reach.
func highlightPixels(spec, plain *image.RGBA, lo, hi float64) (pts []image.Point) {
	maxDiff := 0
	for i := 0; i < len(spec.Pix); i += 4 {
		maxDiff = max(maxDiff, int(spec.Pix[i])-int(plain.Pix[i]))
	}
	for y := range specHeight {
		for x := range specWidth {
			d := float64(int(spec.RGBAAt(x, y).R)-int(plain.RGBAAt(x, y).R)) / float64(max(maxDiff, 1))
			if d > lo && d <= hi {
				pts = append(pts, image.Pt(x, y))
			}
		}
	}
	return pts
}

// TestToonSpecularGolden renders a toon sphere with a cel highlight from the front and from the side, checks the front view against testdata/golden/toon_specular.png, checks both views against the CPU reference toonSpecular, and checks the highlight follows the view: its surface moves toward the camera's side as the camera does. UPDATE_GOLDEN=1 rewrites the reference.
func TestToonSpecularGolden(t *testing.T) {
	const toon = "specular: '#808080'\n  specularSize: 0.6\n  specularSmoothness: 0.05\n"
	front := buildToonSpecularSphere(t, toon, specFront)
	img := renderToonSpecular(t, front)
	gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "toon_specular"), img, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
	frontSpot := meanNormal(checkToonSpecularParity(t, front, img))

	side := buildToonSpecularSphere(t, toon, specSide)
	sideSpot := meanNormal(checkToonSpecularParity(t, side, renderToonSpecular(t, side)))
	if angle := math.Acos(float64(min(frontSpot.Dot(sideSpot), 1))) * 180 / math.Pi; !(angle >= 10) || !(sideSpot.X > frontSpot.X) {
		t.Fatalf("highlight normal from the front %v, from the side %v (%.1f° apart); want it to move at least 10° toward +X with the camera", frontSpot, sideSpot, angle)
	}
}

// TestToonSpecularStrandsGolden renders the sphere with the strand highlight against testdata/golden/toon_specular_strands.png, checks the front and side views against toonSpecular, and checks the highlight is a band across the strands, which run along the sphere's Y axis: at least twice as wide as it is tall and as the spot highlight, which is about as wide as tall.
func TestToonSpecularStrandsGolden(t *testing.T) {
	const strands = "specular: '#808080'\n  specularSize: 0.6\n  specularSmoothness: 0.05\n  specularStrands: true\n"
	front := buildToonSpecularSphere(t, strands, specFront)
	img := renderToonSpecular(t, front)
	gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "toon_specular_strands"), img, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
	checkToonSpecularParity(t, front, img)
	side := buildToonSpecularSphere(t, strands, specSide)
	checkToonSpecularParity(t, side, renderToonSpecular(t, side))

	plain := renderToonSpecular(t, buildToonSpecularSphere(t, "rim: 0\n", specFront))
	spot := renderToonSpecular(t, buildToonSpecularSphere(t, "specular: '#808080'\n  specularSize: 0.6\n  specularSmoothness: 0.05\n", specFront))
	extent := func(pts []image.Point) (w, h int) {
		r := image.Rectangle{Min: pts[0], Max: pts[0].Add(image.Pt(1, 1))}
		for _, p := range pts {
			r = r.Union(image.Rectangle{Min: p, Max: p.Add(image.Pt(1, 1))})
		}
		return r.Dx(), r.Dy()
	}
	bw, bh := extent(highlightPixels(img, plain, 0.5, 1))
	sw, sh := extent(highlightPixels(spot, plain, 0.5, 1))
	if bw < 2*bh || bw < 2*sw {
		t.Fatalf("strand highlight spans %dx%d pixels, spot %dx%d; want a band at least twice as wide as tall and as the spot", bw, bh, sw, sh)
	}
	if sw*2 > sh*3 || sh*2 > sw*3 {
		t.Fatalf("spot highlight spans %dx%d pixels, want about as wide as tall", sw, sh)
	}
}

// TestToonSpecularSmoothnessSoftensTheEdge checks that specularSmoothness 0 draws the highlight as a hard step and 0.3 blends its edge across many pixels, and that a toon material without specular draws exactly as one with a black specular.
func TestToonSpecularSmoothnessSoftensTheEdge(t *testing.T) {
	plain := renderToonSpecular(t, buildToonSpecularSphere(t, "rim: 0\n", specFront))
	hard := renderToonSpecular(t, buildToonSpecularSphere(t, "specular: '#808080'\n  specularSize: 0.6\n", specFront))
	soft := renderToonSpecular(t, buildToonSpecularSphere(t, "specular: '#808080'\n  specularSize: 0.6\n  specularSmoothness: 0.3\n", specFront))
	if n := len(highlightPixels(hard, plain, 0.15, 0.85)); n > 2 {
		t.Fatalf("hard highlight has %d partly lit pixels, want at most 2", n)
	}
	if n := len(highlightPixels(soft, plain, 0.15, 0.85)); n < 30 {
		t.Fatalf("soft highlight has %d partly lit pixels, want at least 30", n)
	}
	black := renderToonSpecular(t, buildToonSpecularSphere(t, "specular: '#000000'\n  specularSize: 0.6\n  specularStrands: true\n", specFront))
	for i := range plain.Pix {
		if plain.Pix[i] != black.Pix[i] {
			t.Fatalf("black specular changed byte %d: %d, want %d", i, black.Pix[i], plain.Pix[i])
		}
	}
}

// TestToonSpecular pins the CPU reference: the spot mode equals render3d.EvaluateToon's specular with SpecularPower 32 and SpecularThreshold 1 - size, the strand mode keeps a full highlight wherever the half vector is perpendicular to the strand and is the same around the strand axis, and both vanish where the light does not reach the surface or a cast shadow covers it.
func TestToonSpecular(t *testing.T) {
	ts := ToonShading{Specular: math3d.Vec3{X: 1, Y: 1, Z: 1}, SpecularSize: 0.4, SpecularSmoothness: 0.1}
	size, smooth, _ := toonSpecularShape(ts)
	ref := render3d.ToonMaterial{SpecularColor: [3]float32{1, 1, 1}, SpecularPower: 32, SpecularThreshold: 1 - size, SpecularSmoothness: smooth}
	dir := func(yaw, pitch float64) math3d.Vec3 {
		return math3d.Vec3{X: float32(math.Cos(pitch) * math.Sin(yaw)), Y: float32(math.Sin(pitch)), Z: float32(math.Cos(pitch) * math.Cos(yaw))}
	}
	up := math3d.Vec3{Y: 1}
	for i := range 400 {
		n := dir(float64(i%20)*0.11-1, float64(i/20)*0.08-0.8)
		l := dir(0.3, 0.4)
		v := dir(-0.2, 0.1)
		want := render3d.EvaluateToon(ref, render3d.ToonEvalInput{Normal: n, ToLight: l, ViewDir: v, LightColor: math3d.Vec3{X: 1, Y: 1, Z: 1}})[0]
		if got := toonSpecular(ts, n, l, v, up, 1); !(math.Abs(float64(got-want)) <= 1e-4) {
			t.Fatalf("toonSpecular(n %v) = %v, want render3d.EvaluateToon's %v", n, got, want)
		}
	}

	strands := ts
	strands.SpecularStrands = true
	front := math3d.Vec3{Z: 1}
	for _, yaw := range []float64{-0.6, 0, 0.6} {
		// The half vector turns across the strand, which stays perpendicular to it: the spot fades, the strand highlight does not.
		l := dir(yaw, 0)
		if got := toonSpecular(strands, front, l, l, up, 1); got != 1 {
			t.Fatalf("strand highlight with H %v perpendicular to the strand = %v, want 1", l, got)
		}
		if spot := toonSpecular(ts, front, l, l, up, 1); yaw != 0 && spot != 0 {
			t.Fatalf("spot highlight with H %.1f rad from N = %v, want 0", yaw, spot)
		}
	}
	for _, pitch := range []float64{0.1, 0.2, 0.4} {
		// Along the strand the band fades as H tilts toward it, the same around the axis.
		l := dir(0, pitch)
		at := toonSpecular(strands, front, l, l, up, 1)
		rot := func(p math3d.Vec3) math3d.Vec3 { return math3d.RotateY(1.1).TransformDir(p) }
		if got := toonSpecular(strands, rot(front), rot(l), rot(l), up, 1); !(math.Abs(float64(got-at)) <= 1e-5) {
			t.Fatalf("strand highlight turned about its axis = %v, want %v", got, at)
		}
		if pitch == 0.4 && at != 0 {
			t.Fatalf("strand highlight with H 0.4 rad along the strand = %v, want 0", at)
		}
	}
	if got := toonSpecular(strands, up, up, up, up, 1); got != 0 {
		t.Fatalf("strand highlight where the surface faces along the strand = %v, want 0", got)
	}
	back := front.Scale(-1)
	for _, tc := range []ToonShading{ts, strands} {
		if got := toonSpecular(tc, front, back, front, up, 1); got != 0 {
			t.Fatalf("highlight lit from behind = %v, want 0", got)
		}
		if got := toonSpecular(tc, front, front, front, up, 0); got != 0 {
			t.Fatalf("highlight in a cast shadow = %v, want 0", got)
		}
	}
}

// TestToonSpecularParams pins the packing of toonSpecularParams and that encodePartDrawUniform writes it into normal_matrix's fourth column only for a toon part with a specular color.
func TestToonSpecularParams(t *testing.T) {
	for _, tc := range []struct {
		in    ToonShading
		color [3]float32
		bits  uint32
	}{
		{ToonShading{}, [3]float32{}, 2048},
		{ToonShading{Specular: math3d.Vec3{X: 0.5, Y: float32(math.NaN()), Z: -1}, SpecularSize: 1, SpecularSmoothness: 0.5}, [3]float32{0.5, 0, 0}, 4095 | 2047<<12},
		{ToonShading{Specular: math3d.Vec3{X: 2, Y: 2, Z: 2}, SpecularSize: float32(math.NaN()), SpecularSmoothness: 0.9, SpecularStrands: true}, [3]float32{2, 2, 2}, 2048 | 2047<<12 | 1<<23},
		{ToonShading{SpecularSize: 0.25, SpecularSmoothness: 0.1}, [3]float32{}, 1024 | 409<<12},
	} {
		got := toonSpecularParams(tc.in)
		if [3]float32(got[:3]) != tc.color || uint32(got[3]) != tc.bits || float32(uint32(got[3])) != got[3] {
			t.Fatalf("toonSpecularParams(%+v) = %v (bits %#x), want color %v and bits %#x", tc.in, got, uint32(got[3]), tc.color, tc.bits)
		}
	}

	model := math3d.Translate(math3d.Vec3{X: 1, Y: 2, Z: 3})
	u := render3d.NewPBRDrawUniform(model, render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	var plain, dst [sceneDrawUniformSize]byte
	u.Encode(plain[:])
	m := Material{Shading: MaterialToon, Toon: ToonShading{Bands: 3}}
	out := encodePartDrawUniform(&u, &m, nil, dst[:])
	if string(out[drawToonSpecularOffset:drawToonSpecularOffset+16]) != string(plain[drawToonSpecularOffset:drawToonSpecularOffset+16]) {
		t.Fatal("a toon part without specular changed normal_matrix's fourth column")
	}
	m.Toon.Specular = math3d.Vec3{X: 1, Y: 0.5, Z: 0.25}
	out = encodePartDrawUniform(&u, &m, nil, dst[:])
	for i, want := range toonSpecularParams(m.Toon) {
		if got := math.Float32frombits(binary.LittleEndian.Uint32(out[drawToonSpecularOffset+4*i:])); got != want {
			t.Fatalf("normal_matrix[3][%d] = %v, want %v", i, got, want)
		}
	}
	m.Shading = MaterialPBR
	out = encodePartDrawUniform(&u, &m, nil, dst[:])
	if string(out[drawToonSpecularOffset:drawToonSpecularOffset+16]) != string(plain[drawToonSpecularOffset:drawToonSpecularOffset+16]) {
		t.Fatal("a PBR part with toon specular changed normal_matrix's fourth column")
	}
}

// TestDrawNormalMatrixFourthColumnIsUnread guards drawToonSpecularOffset and drawToonFaceOffsets: every shader of this package and render3d multiplies pbr_draw.normal_matrix by a direction whose w is 0 and keeps xyz, so a toon part's specular in the matrix's fourth column and its face shadow in the w of the other three never reach a normal; only the toon shader indexes them.
func TestDrawNormalMatrixFourthColumnIsUnread(t *testing.T) {
	allowed := regexp.MustCompile(`pbr_draw\.normal_matrix \* vec4<f32>\([^;]*, 0\.0\)\)\.xyz`)
	toonReads := regexp.MustCompile(`pbr_draw\.normal_matrix\[3\]|pbr_draw\.normal_matrix\[[012]\]\.w\b`)
	found := 0
	for _, dir := range []string{".", "../render3d"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(src), "\n") {
				if !strings.Contains(line, "pbr_draw.normal_matrix") {
					continue
				}
				found++
				rest := allowed.ReplaceAllString(line, "")
				if filepath.Base(f) == "toon.go" {
					rest = toonReads.ReplaceAllString(rest, "")
				}
				if strings.Contains(rest, "pbr_draw.normal_matrix") {
					t.Errorf("%s:%d reads pbr_draw.normal_matrix other than as a direction with w 0: %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
	if found < 5 {
		t.Fatalf("found %d uses of pbr_draw.normal_matrix, want the vertex stages' at least", found)
	}
}

func specAbs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
