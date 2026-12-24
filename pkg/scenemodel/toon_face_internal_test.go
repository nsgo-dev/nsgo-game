package scenemodel

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// The face shadow scene is a head of radius faceRadius at the origin, facing +Z with +Y up (so its right is -X, ToonFaceShadow's default axes), with a nose bump at the front, seen from the front by specCamera's specFront camera and lit by one horizontal directional light.
const (
	faceRadius = 0.5
	// faceNoseHeight and faceNoseWidth are the nose bump's height, as a share of the radius, and its angular width in radians.
	faceNoseHeight = 0.25
	faceNoseWidth  = 0.13
	faceStacks     = 64
	faceSlices     = 128
	// faceMapWidth is the threshold map's width; its value only depends on U.
	faceMapWidth = 512
)

// faceDir returns the unit direction at longitude phi, measured around +Y from the head's forward (+Z) toward its right (-X), and latitude lat.
func faceDir(phi, lat float64) math3d.Vec3 {
	c := math.Cos(lat)
	return math3d.Vec3{X: float32(-c * math.Sin(phi)), Y: float32(math.Sin(lat)), Z: float32(c * math.Cos(phi))}
}

// faceHeadMesh returns the head: a UV sphere whose U is 0.5 + phi / 2π, so mirroring U mirrors the head left to right, and whose V runs from the top (0) to the bottom (1), with a Gaussian nose bump at the front and normals averaged from its faces, so N·L on the nose differs from the sphere around it.
func faceHeadMesh() render3d.Mesh {
	var m render3d.Mesh
	for i := 0; i <= faceStacks; i++ {
		lat := math.Pi/2 - math.Pi*float64(i)/faceStacks
		for j := 0; j <= faceSlices; j++ {
			phi := -math.Pi + 2*math.Pi*float64(j)/faceSlices
			d2 := phi*phi + (lat+0.05)*(lat+0.05)
			r := faceRadius * (1 + faceNoseHeight*math.Exp(-d2/(2*faceNoseWidth*faceNoseWidth)))
			m.Positions = append(m.Positions, faceDir(phi, lat).Scale(float32(r)))
			m.UVs = append(m.UVs, math3d.Vec2{X: float32(j) / faceSlices, Y: float32(i) / faceStacks})
		}
	}
	row := uint32(faceSlices + 1)
	for i := range uint32(faceStacks) {
		for j := range uint32(faceSlices) {
			a, b, c, d := i*row+j, i*row+j+1, (i+1)*row+j, (i+1)*row+j+1
			for _, tri := range [2][3]uint32{{a, c, b}, {b, c, d}} {
				p0, p1, p2 := m.Positions[tri[0]], m.Positions[tri[1]], m.Positions[tri[2]]
				n := p1.Sub(p0).Cross(p2.Sub(p0))
				if n.LenSq() < 1e-14 {
					continue
				}
				if n.Dot(p0.Add(p1).Add(p2)) < 0 {
					tri[1], tri[2] = tri[2], tri[1]
				}
				m.Indices = append(m.Indices, tri[0], tri[1], tri[2])
			}
		}
	}
	m.Normals = make([]math3d.Vec3, len(m.Positions))
	for i := 0; i+2 < len(m.Indices); i += 3 {
		i0, i1, i2 := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		n := m.Positions[i1].Sub(m.Positions[i0]).Cross(m.Positions[i2].Sub(m.Positions[i0]))
		for _, v := range [3]uint32{i0, i1, i2} {
			m.Normals[v] = m.Normals[v].Add(n)
		}
	}
	for i, n := range m.Normals {
		if n.LenSq() < 1e-20 {
			n = m.Positions[i]
		}
		m.Normals[i] = n.Norm()
	}
	return m
}

// faceMapValue is the threshold the face map holds at U: the light angle at which a sphere's terminator crosses the longitude U maps to, for a light on the head's right, so the map draws the shadow of a head without a nose.
func faceMapValue(u float64) float64 {
	return min(max(2*u-0.5, 0), 1)
}

// faceMapPNG encodes the face map, faceMapValue across U, as a grayscale PNG.
func faceMapPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, faceMapWidth, 4))
	for x := range faceMapWidth {
		v := uint8(math.Round(faceMapValue((float64(x)+0.5)/faceMapWidth) * 255))
		for y := range 4 {
			img.SetGray(x, y, color.Gray{Y: v})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildFaceScene builds the head with the face map (or plain toon shading without it), lit from yaw degrees around +Y from the front toward the head's right and pitched down by pitch radians.
func buildFaceScene(t *testing.T, face bool, yaw float64, pitch float64) *Built {
	t.Helper()
	// A directional light shines along its node's -Z, so rotY = -yaw puts the light yaw degrees toward the head's right (-X).
	scene := fmt.Sprintf(`version: 4
name: ToonFace
environment:
  ambientColor: '#405060'
  ambientIntensity: 0.4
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
        rotX: %g
        rotY: %g
        light:
          kind: directional
      - id: head
        mesh: sphere
        material: materials/face.material.yaml
`, specFront, -pitch, -yaw*math.Pi/180)
	doc, err := sceneformat.Parse([]byte(scene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	mat := "type: material\nversion: 1\nbaseColor: '#f0c8a8'\nfilter: linear\nrepeat: false\nshading: toon\ntoon:\n  bands: 2\n  threshold: 0\n  shadowColor: '#503040'\n"
	if face {
		mat += "  faceShadow:\n    texture: textures/face_sdf.png\n"
	}
	fsys := fstest.MapFS{
		"materials/face.material.yaml": {Data: []byte(mat)},
		"textures/face_sdf.png":        {Data: faceMapPNG(t)},
	}
	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Drawables[0].Parts[0].Mesh = faceHeadMesh()
	return built
}

// faceHit is the head surface a pixel of a face render shows: its UV, normal and whether it lies on the face, the front of the head away from the poles.
type faceHit struct {
	x, y    int
	uv      math3d.Vec2
	n       math3d.Vec3
	visible bool
	face    bool
}

// faceHits casts a ray through the center of every pixel of built's camera view and returns what of the head each one hits, indexed by y*specWidth+x.
func faceHits(t *testing.T, built *Built) []faceHit {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(specWidth) / float32(specHeight))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	mesh := built.Drawables[0].Parts[0].Mesh
	invVP, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("singular ViewProj")
	}
	bound := float32(faceRadius * (1 + faceNoseHeight) * 1.01)
	hits := make([]faceHit, specWidth*specHeight)
	for y := range specHeight {
		for x := range specWidth {
			hit := &hits[y*specWidth+x]
			hit.x, hit.y = x, y
			ndcX := (float32(x)+0.5)/specWidth*2 - 1
			ndcY := 1 - (float32(y)+0.5)/specHeight*2
			nearH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 0, W: 1})
			farH := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 1, W: 1})
			orig := nearH.XYZ().Scale(1 / nearH.W)
			dir := farH.XYZ().Scale(1 / farH.W).Sub(orig).Norm()
			if tc := -orig.Dot(dir); orig.Add(dir.Scale(tc)).Len() > bound {
				continue
			}
			best := float32(math.MaxFloat32)
			for i := 0; i+2 < len(mesh.Indices); i += 3 {
				i0, i1, i2 := mesh.Indices[i], mesh.Indices[i+1], mesh.Indices[i+2]
				p0 := mesh.Positions[i0]
				e1, e2 := mesh.Positions[i1].Sub(p0), mesh.Positions[i2].Sub(p0)
				h := dir.Cross(e2)
				a := e1.Dot(h)
				if a > -1e-9 && a < 1e-9 {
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
					w := 1 - u - v
					hit.uv = mesh.UVs[i0].Scale(w).Add(mesh.UVs[i1].Scale(u)).Add(mesh.UVs[i2].Scale(v))
					hit.n = mesh.Normals[i0].Scale(w).Add(mesh.Normals[i1].Scale(u)).Add(mesh.Normals[i2].Scale(v)).Norm()
					hit.visible = true
				}
			}
			phi := (float64(hit.uv.X) - 0.5) * 2 * math.Pi
			lat := (0.5 - float64(hit.uv.Y)) * math.Pi
			hit.face = hit.visible && math.Abs(phi) < 70*math.Pi/180 && math.Abs(lat) < 55*math.Pi/180
		}
	}
	return hits
}

// faceClass classifies each face pixel of img as lit (1) or in shadow (0) by its red channel against the midpoint of the head's lit and shadow colors, -1 off the face.
func faceClass(built *Built, hits []faceHit, img *image.RGBA) []int {
	m := built.Drawables[0].Parts[0].Material
	rig, _ := built.SceneLights()
	dl := rig.Directional[0]
	light := dl.Color.Scale(dl.Intensity).X
	amb := rig.Ambient.Color.Scale(rig.Ambient.Intensity).X
	lit := render3d.LinearToSRGBChannel(m.BaseColor.X * (amb + light))
	dark := render3d.LinearToSRGBChannel(m.BaseColor.X * (amb + m.Toon.ShadowColor.X*light))
	mid := (lit + dark) / 2 * 255
	out := make([]int, len(hits))
	for i, h := range hits {
		out[i] = -1
		if !h.face {
			continue
		}
		out[i] = 0
		if float32(img.RGBAAt(h.x, h.y).R) > mid {
			out[i] = 1
		}
	}
	return out
}

// faceRegions counts the 8-connected regions of equal class on the face, so a strip of shadow one pixel wide running diagonally along the face's edge counts once.
func faceRegions(class []int) int {
	seen := make([]bool, len(class))
	regions := 0
	for start, c := range class {
		if c < 0 || seen[start] {
			continue
		}
		regions++
		stack := []int{start}
		seen[start] = true
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := i%specWidth, i/specWidth
			for _, d := range [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}} {
				nx, ny := x+d[0], y+d[1]
				if nx < 0 || ny < 0 || nx >= specWidth || ny >= specHeight {
					continue
				}
				j := ny*specWidth + nx
				if !seen[j] && class[j] == c {
					seen[j] = true
					stack = append(stack, j)
				}
			}
		}
	}
	return regions
}

// checkFaceParity compares the class of every face pixel of img away from the shadow's edge with the CPU reference, toonFaceLit over the map's value at the pixel's UV, and returns the share of face pixels lit.
func checkFaceParity(t *testing.T, built *Built, hits []faceHit, img *image.RGBA) float64 {
	t.Helper()
	d := built.Drawables[0]
	f := d.Parts[0].Material.Toon.FaceShadow
	fw, rt := toonFaceAxes(f, d.Node.WorldMatrix())
	toLight, _, _ := specLight(built)
	lf, lr := toLight.Dot(fw), toLight.Dot(rt)
	a := math.Acos(float64(lf)/math.Hypot(float64(lf), float64(lr))) / math.Pi
	class := faceClass(built, hits, img)
	litCount, faceCount, mismatches := 0, 0, 0
	for i, h := range hits {
		if class[i] < 0 {
			continue
		}
		faceCount++
		litCount += class[i]
		u := float64(h.uv.X)
		tr, tl := faceMapValue(u), faceMapValue(1-u)
		if tv := map[bool]float64{true: tl, false: tr}[lr < 0]; math.Abs(tv-a) < 0.03 {
			continue
		}
		want := int(toonFaceLit(f, fw, rt, toLight, float32(tr), float32(tl)))
		if class[i] != want {
			if mismatches < 5 {
				t.Errorf("pixel (%d,%d) at U %.3f: lit %d, want %d (light angle %.3f)", h.x, h.y, u, class[i], want, a)
			}
			mismatches++
		}
	}
	if mismatches > 0 {
		t.Fatalf("%d of %d face pixels diverged from toonFaceLit", mismatches, faceCount)
	}
	if faceCount < 500 {
		t.Fatalf("only %d face pixels, want at least 500", faceCount)
	}
	return float64(litCount) / float64(faceCount)
}

// TestToonFaceShadowFollowsTheMap renders the nosed head with a face threshold map for a light at every yaw in 10° steps on the software GPU and checks that the face shows at most two regions, one lit and one in shadow, that each face pixel is lit as toonFaceLit says, and that the shadow sweeps across the face as the light moves from the front to behind on either side, while plain toon shading breaks the shadow around the nose at some yaw. The 60° view is checked against testdata/golden/toon_face_shadow.png; UPDATE_GOLDEN=1 rewrites it.
func TestToonFaceShadowFollowsTheMap(t *testing.T) {
	hits := faceHits(t, buildFaceScene(t, true, 0, 0))
	litShare := map[int]float64{}
	// broken is the first yaw at which plain toon shading breaks the face's shadow around the nose; yaw 0 never does, since the light then lights the whole face.
	broken := 0
	for yaw := -180; yaw < 180; yaw += 10 {
		built := buildFaceScene(t, true, float64(yaw), 0)
		img := renderToonSpecular(t, built)
		if yaw == 60 {
			gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "toon_face_shadow"), img, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
		}
		if n := faceRegions(faceClass(built, hits, img)); n > 2 {
			t.Errorf("yaw %d°: the face shows %d lit and shadowed regions, want at most 2", yaw, n)
		}
		litShare[yaw] = checkFaceParity(t, built, hits, img)

		if broken == 0 {
			plain := buildFaceScene(t, false, float64(yaw), 0)
			if faceRegions(faceClass(plain, hits, renderToonSpecular(t, plain))) > 2 {
				broken = yaw
			}
		}
	}
	if broken == 0 {
		t.Fatal("plain toon shading never broke the face's shadow around the nose; the scene no longer reproduces #3946")
	}
	for _, side := range []int{1, -1} {
		for yaw := 20; yaw < 160; yaw += 10 {
			if a, b := litShare[side*yaw], litShare[side*(yaw+10)]; !(b < a) {
				t.Errorf("lit share of the face at yaw %d° is %.3f, at %d° %.3f; want it to shrink as the light moves behind", side*yaw, a, side*(yaw+10), b)
			}
		}
	}
	if !(litShare[0] >= 0.95) || !(litShare[-180] <= 0.05) {
		t.Errorf("lit share from the front %.3f, from behind %.3f; want the whole face lit and dark", litShare[0], litShare[-180])
	}
}

// TestToonFaceShadowProjectsAPitchedLight checks that a light above the head shades the face by its direction projected onto the head's horizontal plane: pitched 50° down at 60° yaw, the face is lit as toonFaceLit says and as the level light at 60° lights it.
func TestToonFaceShadowProjectsAPitchedLight(t *testing.T) {
	hits := faceHits(t, buildFaceScene(t, true, 0, 0))
	level := buildFaceScene(t, true, 60, 0)
	pitched := buildFaceScene(t, true, 60, 50*math.Pi/180)
	a, b := renderToonSpecular(t, level), renderToonSpecular(t, pitched)
	if la, lb := checkFaceParity(t, level, hits, a), checkFaceParity(t, pitched, hits, b); !(math.Abs(la-lb) <= 0.02) {
		t.Fatalf("lit share of the face %.3f with a level light, %.3f with it pitched down; want the same", la, lb)
	}
}

// TestToonFaceShadowWithoutToonIsIgnored checks that a face shadow map changes nothing on a PBR material and that a toon material only draws differently with one.
func TestToonFaceShadowWithoutToonIsIgnored(t *testing.T) {
	plain := buildFaceScene(t, false, 60, 0)
	face := buildFaceScene(t, true, 60, 0)
	for _, b := range []*Built{plain, face} {
		b.Drawables[0].Parts[0].Material.Shading = MaterialPBR
	}
	a, b := renderToonSpecular(t, plain), renderToonSpecular(t, face)
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			t.Fatalf("a PBR part with a face shadow map differs at byte %d: %d, want %d", i, b.Pix[i], a.Pix[i])
		}
	}
}

// TestToonFaceLit pins the CPU reference of the shader's face shadow: the light's angle around the head's up axis against the map read for the light's side, softened by the smoothness.
func TestToonFaceLit(t *testing.T) {
	fw, rt := math3d.Vec3{Z: 1}, math3d.Vec3{X: -1}
	at := func(deg float64) math3d.Vec3 { return faceDir(deg*math.Pi/180, 0) }
	hard := ToonFaceShadow{}
	for _, tc := range []struct {
		name        string
		l           math3d.Vec3
		right, left float32
		want        float32
	}{
		{"front lights any texel above 0", at(0), 0.01, 0.01, 1},
		{"front leaves a 0 texel dark", at(0), 0, 0, 0},
		{"right side lights the right map above 0.5", at(90), 0.6, 0, 1},
		{"right side darkens the right map below 0.5", at(90), 0.4, 1, 0},
		{"left side reads the mirrored map", at(-90), 0, 0.6, 1},
		{"left side darkens the mirrored map below 0.5", at(-90), 1, 0.4, 0},
		{"behind darkens even 1", at(180), 1, 1, 0},
		{"overhead counts as the front", math3d.Vec3{Y: 1}, 0.01, 0.01, 1},
		{"pitched light uses its horizontal angle", faceDir(45*math.Pi/180, 1.2), 0.3, 0, 1},
		{"pitched light uses its horizontal angle, dark side", faceDir(45*math.Pi/180, 1.2), 0.2, 1, 0},
	} {
		if got := toonFaceLit(hard, fw, rt, tc.l, tc.right, tc.left); got != tc.want {
			t.Errorf("%s: toonFaceLit = %v, want %v", tc.name, got, tc.want)
		}
	}
	soft := ToonFaceShadow{Smoothness: 0.1}
	if got := toonFaceLit(soft, fw, rt, at(90), 0.5, 0); !(math.Abs(float64(got)-0.5) <= 0.01) {
		t.Errorf("soft edge at the threshold = %v, want 0.5", got)
	}
	if got := toonFaceLit(soft, fw, rt, at(90), 0.65, 0); got != 1 {
		t.Errorf("soft edge past its width = %v, want 1", got)
	}
}

// TestToonFaceParams pins the packing of toonFaceParams and the axes toonFaceAxes derives, and that encodePartDrawUniform writes them at drawToonFaceOffsets, zero for a toon part without a map and untouched for a PBR part, reading the axes from the face node's world matrix when given one.
func TestToonFaceParams(t *testing.T) {
	for i := range 2000 {
		z := 1 - 2*(float64(i)+0.5)/2000
		r := math.Sqrt(1 - z*z)
		phi := float64(i) * 2.399963
		v := math3d.Vec3{X: float32(r * math.Cos(phi)), Y: float32(r * math.Sin(phi)), Z: float32(z)}
		if got := octDecode24(octEncode24(v)); !(got.Dot(v) >= 0.99999) {
			t.Fatalf("octDecode24(octEncode24(%v)) = %v, %.4f° off", v, got, math.Acos(float64(min(got.Dot(v), 1)))*180/math.Pi)
		}
		if b := octEncode24(v); float32(uint32(b)) != b || uint32(b) >= 1<<24 {
			t.Fatalf("octEncode24(%v) = %v, want an integer below 2^24", v, b)
		}
	}

	near := func(a, b math3d.Vec3) bool { return a.Sub(b).Len() < 1e-3 }
	id := math3d.Mat4Identity()
	if fw, rt := toonFaceAxes(ToonFaceShadow{}, id); !near(fw, math3d.Vec3{Z: 1}) || !near(rt, math3d.Vec3{X: -1}) {
		t.Fatalf("default axes = %v, %v; want +Z and -X", fw, rt)
	}
	if fw, rt := toonFaceAxes(ToonFaceShadow{Forward: math3d.Vec3{X: 2}, Right: math3d.Vec3{X: 1, Z: 3}}, id); !near(fw, math3d.Vec3{X: 1}) || !near(rt, math3d.Vec3{Z: 1}) {
		t.Fatalf("axes = %v, %v; want +X and right made perpendicular, +Z", fw, rt)
	}
	if fw, rt := toonFaceAxes(ToonFaceShadow{Forward: math3d.Vec3{Y: 1}, Right: math3d.Vec3{Y: -2}}, id); !near(fw, math3d.Vec3{Z: 1}) || !near(rt, math3d.Vec3{X: -1}) {
		t.Fatalf("parallel axes = %v, %v; want the defaults", fw, rt)
	}
	turn := math3d.RotateY(math.Pi / 2)
	if fw, rt := toonFaceAxes(ToonFaceShadow{}, math3d.Scale(math3d.Vec3{X: 3, Y: 3, Z: 3}).Mul(turn)); !near(fw, turn.TransformDir(math3d.Vec3{Z: 1})) || !near(rt, turn.TransformDir(math3d.Vec3{X: -1})) {
		t.Fatalf("turned axes = %v, %v; want the defaults turned and unit length", fw, rt)
	}

	tex := &Texture{Name: "face"}
	m := Material{Shading: MaterialToon, Toon: ToonShading{Bands: 2, FaceShadow: ToonFaceShadow{Map: tex, Smoothness: 0.9}}}
	got := toonFaceParams(&m, id)
	if bits := uint32(got[2]); bits != 1|2047<<1 || float32(bits) != got[2] {
		t.Fatalf("toonFaceParams flags = %#x, want bit 0 and smoothness clamped to 0.5 as 2047 in bits 1-11", bits)
	}
	m.Toon.FaceShadow.Smoothness = 0.25
	if bits := uint32(toonFaceParams(&m, id)[2]); bits != 1|1024<<1 {
		t.Fatalf("toonFaceParams flags = %#x, want smoothness 0.25 as 1024", bits)
	}
	if got := toonFaceParams(&Material{Shading: MaterialToon}, id); got != [3]float32{} {
		t.Fatalf("toonFaceParams without a map = %v, want zeros", got)
	}

	model := math3d.Translate(math3d.Vec3{X: 1, Y: 2, Z: 3}).Mul(math3d.RotateY(0.3))
	u := render3d.NewPBRDrawUniform(model, render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	var plain, dst [sceneDrawUniformSize]byte
	u.Encode(plain[:])
	read := func(out []byte) [3]float32 {
		var r [3]float32
		for i, off := range drawToonFaceOffsets {
			r[i] = math.Float32frombits(binary.LittleEndian.Uint32(out[off:]))
		}
		return r
	}
	if got := read(encodePartDrawUniform(&u, &m, nil, dst[:])); got != toonFaceParams(&m, model) {
		t.Fatalf("encoded face params = %v, want toonFaceParams over the model matrix %v", got, toonFaceParams(&m, model))
	}
	head := scene3d.NewNode("Head")
	head.SetLocal(math3d.Transform{Rot: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, -1.1), Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	if got := read(encodePartDrawUniform(&u, &m, head, dst[:])); got != toonFaceParams(&m, head.WorldMatrix()) {
		t.Fatalf("encoded face params = %v, want toonFaceParams over the head node %v", got, toonFaceParams(&m, head.WorldMatrix()))
	}
	noMap := Material{Shading: MaterialToon, Toon: ToonShading{Bands: 2}}
	if got := read(encodePartDrawUniform(&u, &noMap, head, dst[:])); got != [3]float32{} {
		t.Fatalf("encoded face params of a toon part without a map = %v, want zeros", got)
	}
	m.Shading = MaterialPBR
	if got, want := read(encodePartDrawUniform(&u, &m, head, dst[:])), read(plain[:]); got != want {
		t.Fatalf("a PBR part's normal_matrix w = %v, want %v as PBRDrawUniform.Encode wrote it", got, want)
	}
	if toonFaceMap(&m) != nil {
		t.Fatal("toonFaceMap of a PBR material is not nil")
	}
	if maps := materialMaps(&m); maps[materialMapOcclusion] != nil {
		t.Fatal("a PBR material's face map took the occlusion slot")
	}
	m.Shading = MaterialToon
	m.OcclusionTexture = &Texture{Name: "ao"}
	if maps := materialMaps(&m); maps[materialMapOcclusion] != tex {
		t.Fatalf("a toon material's occlusion slot holds %v, want its face map", maps[materialMapOcclusion])
	}
}

// TestToonFaceNode checks that a face node name resolves to the nearest node of that name: in the part's subtree first, then in each ancestor's, and to the part's node when no node has it.
func TestToonFaceNode(t *testing.T) {
	root := scene3d.NewNode("root")
	a := scene3d.NewNode("a")
	b := scene3d.NewNode("b")
	root.AddChild(a)
	root.AddChild(b)
	mesh := scene3d.NewNode("mesh")
	a.AddChild(mesh)
	inner := scene3d.NewNode("Head")
	mesh.AddChild(inner)
	sibling := scene3d.NewNode("Jaw")
	a.AddChild(sibling)
	far := scene3d.NewNode("Jaw")
	b.AddChild(far)
	for _, tc := range []struct {
		name string
		want *scene3d.Node
	}{
		{"", mesh},
		{"Head", inner},
		{"Jaw", sibling},
		{"b", b},
		{"Missing", mesh},
	} {
		if got := toonFaceNode(mesh, tc.name); got != tc.want {
			t.Errorf("toonFaceNode(mesh, %q) = %v, want %v", tc.name, got.Name, tc.want.Name)
		}
	}
}

// TestMaterialFromFileFaceShadow checks that Build loads a toon material's face shadow map and axes, and ignores the map on a PBR material.
func TestMaterialFromFileFaceShadow(t *testing.T) {
	mustParseMaterial := func(t *testing.T, src string) *resource.Material {
		t.Helper()
		m, err := resource.ParseAs[*resource.Material]([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	built := buildFaceScene(t, true, 0, 0)
	f := built.Drawables[0].Parts[0].Material.Toon.FaceShadow
	if f.Map == nil || f.Map.Name != "textures/face_sdf.png" {
		t.Fatalf("face shadow map = %+v, want textures/face_sdf.png", f.Map)
	}
	rm := MaterialFromFile(mustParseMaterial(t, "type: material\nversion: 1\nshading: toon\ntoon:\n  faceShadow:\n    texture: f.png\n    forward: [1, 0, 0]\n    right: [0, 0, 1]\n    node: Head\n    smoothness: 0.1\n"))
	if got, want := rm.Toon.FaceShadow, (ToonFaceShadow{Forward: math3d.Vec3{X: 1}, Right: math3d.Vec3{Z: 1}, Node: "Head", Smoothness: 0.1}); got != want {
		t.Fatalf("MaterialFromFile face shadow = %+v, want %+v", got, want)
	}
	if pbr := MaterialFromFile(mustParseMaterial(t, "type: material\nversion: 1\ntoon:\n  faceShadow:\n    texture: f.png\n")); pbr.Toon.FaceShadow != (ToonFaceShadow{}) {
		t.Fatalf("PBR material face shadow = %+v, want none", pbr.Toon.FaceShadow)
	}
}
